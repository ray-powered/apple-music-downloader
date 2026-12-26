import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { after, before, describe, test } from 'node:test';
import { fileURLToPath, pathToFileURL } from 'node:url';
import vm from 'node:vm';

import { LANGS, PRIVATE_ADDRESS, build, inline, loadContent } from './build.mjs';
import { MCP_TOOLS } from './capabilities.mjs';
import { OG_SIZE, findChrome, pngSize, renderOg } from './og.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = (...p) => fs.readFileSync(path.join(here, '..', '..', ...p), 'utf8');

describe('content', () => {
  // Both languages render from one template, so they need the same shape.
  const shape = (value, at) => {
    if (Array.isArray(value)) return value.map((v, i) => shape(v, `${at}[${i}]`));
    if (value && typeof value === 'object') return Object.fromEntries(Object.entries(value).map(([k, v]) => [k, shape(v, `${at}.${k}`)]));
    assert.equal(typeof value, 'string', `${at} is not a string`);
    assert.notEqual(value.trim(), '', `${at} is empty`);
    return typeof value;
  };

  test('every language has the same keys and list lengths, and no empty strings', () => {
    const [first, ...rest] = LANGS.map((l) => shape(loadContent(l.code), l.code));
    for (const other of rest) assert.deepEqual(other, first);
  });

  // The page lists the MCP server's tools; capability.go is where they are
  // declared, so a tool added or renamed there shows up here.
  test('the page lists exactly the MCP tools capability.go declares', () => {
    const src = repo('internal', 'capability', 'capability.go');
    const declared = [...new Set([...src.matchAll(/Tool: "([a-z_]+)"/g)].map((m) => m[1]))].sort();
    assert.deepEqual(Object.values(MCP_TOOLS).flat().sort(), declared);
    for (const lang of LANGS) {
      const { tools } = loadContent(lang.code).apps.agents;
      assert.ok(tools.match(/\d+/g)?.includes(String(declared.length)), `${lang.code} has an outdated capability count`);
    }
  });
});

let chrome = '';
try {
  chrome = findChrome();
} catch {}

function chromeDumpArgs(profileDir, file, windowSize) {
  return [
    '--headless',
    '--no-sandbox',
    '--disable-gpu',
    '--hide-scrollbars',
    '--force-device-scale-factor=1',
    `--window-size=${windowSize}`,
    `--user-data-dir=${profileDir}`,
    '--dump-dom',
    pathToFileURL(file).href,
  ];
}

describe('Open Graph card', () => {
  test('findChrome honors CHROME override and detects Linux, macOS, and Windows browsers', () => {
    assert.equal(findChrome({ CHROME: '/custom/chrome' }, { platform: 'win32', existsSync: () => false }), '/custom/chrome');

    const withFiles = (files) => {
      const known = new Set(files);
      return (p) => known.has(p);
    };

    assert.equal(
      findChrome({ PATH: '/usr/local/bin:/usr/bin' }, { platform: 'linux', existsSync: withFiles(['/usr/bin/chromium']) }),
      '/usr/bin/chromium',
    );
    assert.equal(
      findChrome(
        { PATH: '' },
        { platform: 'darwin', existsSync: withFiles(['/Applications/Google Chrome.app/Contents/MacOS/Google Chrome']) },
      ),
      '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    );

    const winEnv = {
      Path: 'C:\\Windows\\System32;"C:\\Tools\\Browser"',
      ProgramFiles: 'C:\\Program Files',
      'ProgramFiles(x86)': 'C:\\Program Files (x86)',
      LocalAppData: 'C:\\Users\\dev\\AppData\\Local',
    };
    assert.equal(
      findChrome(winEnv, {
        platform: 'win32',
        existsSync: withFiles([
          'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe',
          'C:\\Users\\dev\\AppData\\Local\\Google\\Chrome\\Application\\chrome.exe',
        ]),
      }),
      'C:\\Users\\dev\\AppData\\Local\\Google\\Chrome\\Application\\chrome.exe',
      'user-installed Chrome takes priority over preinstalled Edge',
    );
    assert.equal(
      findChrome(winEnv, {
        platform: 'win32',
        existsSync: withFiles(['C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe']),
      }),
      'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe',
    );
    assert.equal(
      findChrome(winEnv, {
        platform: 'win32',
        existsSync: withFiles(['C:\\Program Files (x86)\\Chromium\\Application\\chrome.exe']),
      }),
      'C:\\Program Files (x86)\\Chromium\\Application\\chrome.exe',
    );
    assert.equal(
      findChrome(winEnv, {
        platform: 'win32',
        existsSync: withFiles(['C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe']),
      }),
      'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe',
    );
    assert.equal(
      findChrome(winEnv, {
        platform: 'win32',
        existsSync: withFiles(['C:\\Tools\\Browser\\chrome.exe']),
      }),
      'C:\\Tools\\Browser\\chrome.exe',
    );
    assert.throws(() => findChrome({}, { platform: 'win32', existsSync: () => false }), /no Chrome found/);
  });

  test('pngSize reads a PNG header and rejects other files', () => {
    const head = Buffer.alloc(24);
    head.write('\x89PNG\r\n\x1a\n', 0, 'latin1');
    head.write('IHDR', 12, 'ascii');
    head.writeUInt32BE(1200, 16);
    head.writeUInt32BE(630, 20);
    assert.deepEqual(pngSize(head), { width: 1200, height: 630 });
    assert.throws(() => pngSize(Buffer.from('not an image at all, honestly')), /not a PNG/);
  });

  test('Chrome draws it at its size', { skip: !chrome && 'no Chrome here' }, () => {
    const out = fs.mkdtempSync(path.join(os.tmpdir(), 'amdl-og-'));
    try {
      assert.deepEqual(pngSize(fs.readFileSync(renderOg(out, { chrome }))), OG_SIZE);
    } finally {
      fs.rmSync(out, { recursive: true, force: true });
    }
  });
});

describe('built site', () => {
  let out;
  let pages;
  before(() => {
    out = fs.mkdtempSync(path.join(os.tmpdir(), 'amdl-site-'));
    build({ out, base: 'https://example.org/amdl/' });
    pages = Object.fromEntries([...LANGS.map((l) => `${l.code}/index.html`), 'index.html'].map((p) => [p, fs.readFileSync(path.join(out, p), 'utf8')]));
  });
  after(() => fs.rmSync(out, { recursive: true, force: true }));

  test('both languages use the official live demo and all stable README downloads', () => {
    const { origin } = JSON.parse(repo('workers', 'web', 'profiles', 'demo.json'));
    for (const lang of LANGS) {
      const html = pages[`${lang.code}/index.html`];
      const readme = repo(lang.code === 'en' ? 'README.md' : 'README.zh-CN.md');
      const packages = (text) => [...new Set(text.match(/https:\/\/amdl\.dev\/dl\/[a-z0-9-]+/g))].sort();
      assert.deepEqual(packages(html), packages(readme));
      assert.ok(html.slice(html.indexOf('<h1'), html.indexOf('class="art"')).includes(`href="${origin}/"`));
      assert.doesNotMatch(html, /<iframe|\.wasm\b/);
    }
  });

  test('screens and record sleeves are local WebPs, including dark source variants', () => {
    for (const lang of LANGS) {
      const html = pages[`${lang.code}/index.html`];
      const images = [...html.matchAll(/<(?:source|img) [^>]*?src(?:set)?="([^"]+)"/g)];
      assert.ok(images.length > loadContent(lang.code).tour.shots.length);
      for (const [, ref] of images) {
        assert.match(ref, /^\.\.\/art\/[\w-]+\.webp$/);
        const data = fs.readFileSync(path.join(out, lang.code, ref));
        assert.equal(data.toString('ascii', 8, 12), 'WEBP', ref);
      }
    }
  });

  // Run in a throwaway copy. Keep the production CSP intact and allow exactly
  // one additional probe script on the copy.
  test('desktop layout, sleeve landing positions and code copy payloads', { skip: !chrome && 'no Chrome here' }, () => {
    const probe = `addEventListener('load', () => {
      const failures = [];
      const all = selector => [...document.querySelectorAll(selector)];
      const bounds = el => el.getBoundingClientRect();
      for (const block of all('.code')) {
        const expected = block.querySelector('code').textContent.replace(/^(?:[$]|PS>) /gm, '');
        if (block.querySelector('.copy')?.dataset.copy !== expected) failures.push('copy mismatch: ' + expected);
      }
      for (const el of all('.intro p, .intro small, figcaption, dd, .install .panel p')) {
        if (bounds(el).height > parseFloat(getComputedStyle(el).lineHeight) + 1) failures.push(el.textContent);
      }
      for (const bar of all('.seg, .theme-head')) {
        const group = bounds(bar);
        const first = bounds(bar.firstElementChild);
        const last = bounds(bar.lastElementChild);
        const gaps = [first.top - group.top, group.bottom - first.bottom, first.left - group.left, group.right - last.right];
        if (Math.max(...gaps) - Math.min(...gaps) > .1) failures.push('uneven control padding: ' + gaps);
      }
      // While the sleeves are still flying, switching back to Search must
      // finish their landing even when the tabs are already near the top.
      const tour = document.getElementById('tour');
      const search = document.getElementById('panel-view-search');
      document.documentElement.style.scrollBehavior = 'auto';
      scrollTo({ top: bounds(tour).top + scrollY - innerHeight / 4, behavior: 'instant' });
      dispatchEvent(new Event('resize'));
      document.getElementById('tab-view-hero').click();
      document.getElementById('tab-view-search').click();
      dispatchEvent(new Event('resize'));
      if (search.hidden || search.classList.contains('flying')) failures.push('Search screenshot still masked');

      // A manually selected theme may differ from the system setting.
      for (const theme of ['light', 'dark', 'system']) {
        document.querySelector('.theme-head [data-theme-set="' + theme + '"]').click();
        const dark = theme === 'system' ? matchMedia('(prefers-color-scheme: dark)').matches : theme === 'dark';
        const colors = all('meta[name="theme-color"]').filter(m => matchMedia(m.media).matches);
        if (colors.length !== 1 || colors[0].content !== (dark ? '#101112' : '#faf9f6')) failures.push('theme-color: ' + theme);
        if (all('picture source').some(s => matchMedia(s.media).matches !== dark)) failures.push('artwork: ' + theme);
      }
      tour.scrollIntoView({ behavior: 'instant' });
      dispatchEvent(new Event('resize'));
      const screen = bounds(tour.querySelector('picture'));
      const scale = screen.width / 1152;
      const covers = all('.sleeve img');
      if (covers.length !== 4) failures.push('missing sleeves');
      covers.forEach((cover, i) => {
        const r = bounds(cover);
        const left = (r.left - screen.left) / scale;
        const top = (r.top - screen.top) / scale;
        if (Math.abs(left - 264 - i * 218) > .1 || Math.abs(top - 262) > .1 ||
            Math.abs(r.width / scale - 202) > .1) failures.push([cover.src, left, top, r.width / scale, scrollY].join(' '));
      });
      const feature = document.getElementById('formats');
      const stage = feature.querySelector('.stage');
      const tabs = all('.rail [role=tab]');
      const distance = (bounds(feature).height - bounds(stage).height) / tabs.length;
      if (!matchMedia('(prefers-reduced-motion: reduce)').matches && innerHeight >= bounds(stage).height) {
        if (!(distance > 0)) failures.push('no scroll travel');
        const start = bounds(feature).top + scrollY - parseFloat(getComputedStyle(stage).top);
        let anchor;
        const checkPosition = (offset, i) => {
          scrollTo({ top: start + offset, behavior: 'instant' });
          // A resize runs the site's layout pass synchronously in --dump-dom.
          dispatchEvent(new Event('resize'));
          const panel = document.getElementById(tabs[i].getAttribute('aria-controls'));
          if (panel.hidden || tabs[i].getAttribute('aria-selected') !== 'true') failures.push(tabs[i].id);
          // Don't wait for transitions. A continuous scroll must always paint
          // exactly one complete chapter, including its file names and output.
          const visible = all('.chapters .panel').filter(el => getComputedStyle(el).visibility === 'visible');
          if (visible.length !== 1 || visible[0] !== panel) failures.push('overlap or blank: ' + panel.id);
          for (const el of [panel, ...panel.querySelectorAll('.story, h2, dd, .directory div, .response')]) {
            const css = getComputedStyle(el);
            if (css.filter !== 'none' || css.opacity !== '1') failures.push('unreadable: ' + panel.id);
          }
          const heading = bounds(panel.querySelector('h2'));
          const ink = getComputedStyle(panel.querySelector('h2')).color;
          if (getComputedStyle(tabs[i]).color !== ink) failures.push('late tab highlight: ' + tabs[i].id);
          const points = [bounds(stage).top, heading.top, heading.left];
          anchor ??= points;
          if (points.some((p, j) => Math.abs(p - anchor[j]) > .1)) failures.push('stage moved at ' + tabs[i].id);
        };
        checkPosition(1, 0);
        for (let i = 1; i < tabs.length; i++) {
          checkPosition(i * distance - 4, i - 1);
          checkPosition((i + .1) * distance, i);
          checkPosition(i * distance - 3, i); // a small scroll reversal
        }
        checkPosition(distance * 1.5, 1);
        checkPosition(distance * .5, 0);
      }
      // Apply the fallback stylesheet and hit-test the links in the panels
      // it reveals. A visible link can still inherit pointer-events: none.
      feature.classList.remove('pinned');
      document.head.insertAdjacentHTML('beforeend', document.querySelector('noscript').textContent);
      for (const panel of all('.panel[hidden]')) {
        const css = getComputedStyle(panel);
        if (css.display === 'none' || css.pointerEvents === 'none') failures.push('inert fallback: ' + panel.id);
      }
      for (const link of all('.chapters .panel a')) {
        link.scrollIntoView({ block: 'center', behavior: 'instant' });
        const rect = bounds(link);
        const hit = document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2);
        if (hit?.closest('a') !== link) failures.push('unreachable fallback link: ' + link.href);
      }
      document.body.textContent = failures.length ? failures.join(', ') : 'layout passed';
    })`;
    const hash = crypto.createHash('sha256').update(probe).digest('base64');
    for (const { code } of LANGS) {
      const html = pages[`${code}/index.html`].replace('script-src ', `script-src 'sha256-${hash}' `)
        .replace('</body>', `<script>${probe}</script></body>`);
      const file = path.join(out, code, 'check.html');
      fs.writeFileSync(file, html);
      const result = execFileSync(
        chrome,
        chromeDumpArgs(path.join(out, `profile-${code}`), file, '1280,800'),
        { encoding: 'utf8', timeout: 30_000, stdio: ['ignore', 'pipe', 'pipe'] },
      );
      assert.equal(result.match(/<body>([\s\S]*?)<\/body>/)?.[1].slice(0, 500), 'layout passed', code);
    }
  });

  test('mobile browser chrome can expand and retract during a chapter', { skip: !chrome && 'no Chrome here' }, () => {
    // Use a same-origin frame so the viewport can change mid-scroll in --dump-dom.
    const file = path.join(out, 'en', 'resize.html');
    const src = JSON.stringify(pages['en/index.html']).replaceAll('<', '\\u003c');
    fs.writeFileSync(file, `<iframe width="390" height="664"></iframe><script>
      const frame = document.querySelector('iframe');
      frame.onload = () => {
        const w = frame.contentWindow;
        const doc = w.document;
        const stage = doc.querySelector('.stage');
        const files = doc.getElementById('tab-feature-files');
        const errors = [];
        files.click();
        w.scrollBy({ top: 90, behavior: 'instant' });
        const position = w.scrollY;
        files.click();
        if (w.scrollY !== position) errors.push('reselect moved the page');
        for (const height of [710, 720, 750, 805, 720, 664]) {
          frame.height = height;
          frame.getBoundingClientRect();
          w.dispatchEvent(new w.Event('resize'));
          const rect = stage.getBoundingClientRect();
          if (rect.top < 0 || rect.bottom > height + 1 || files.getAttribute('aria-selected') !== 'true') {
            errors.push('lost chapter at ' + height);
          }
        }
        // A change of width can alter both the chapter stride and whether
        // the stage fits. Cross the breakpoint and both pinning thresholds.
        function resize(width, height) {
          frame.width = width;
          frame.height = height;
          frame.getBoundingClientRect();
          w.dispatchEvent(new w.Event('resize'));
        }
        for (const [width,height] of [[1152,1000],[1152,420],[1152,840],[960,800],[761,600],[320,568],[390,760]]) {
          resize(width, height);
          if (doc.documentElement.scrollWidth > w.innerWidth + 1) errors.push('page overflow at ' + width);
          const r = stage.getBoundingClientRect();
          if (files.getAttribute('aria-selected') !== 'true' || r.top >= height || r.bottom <= 0) {
            errors.push('chapter lost at ' + width + 'x' + height);
          }
        }
        const feature = doc.getElementById('formats');
        w.scrollBy({ top: feature.getBoundingClientRect().bottom + 80, behavior: 'instant' });
        for (const height of [400, 760]) {
          resize(390, height);
          if (Math.abs(feature.getBoundingClientRect().bottom + 80) > 1) errors.push('reading position lost at ' + height);
        }
        // In the transition band where the last chapter is scrolling out and
        // Downloads sits in the lower viewport, height changes must still
        // compensate for the sticky spacer instead of jumping past Downloads.
        const scrollToTransition = (width, height, bottom) => {
          resize(width, height);
          w.scrollBy({ top: feature.getBoundingClientRect().bottom - bottom, behavior: 'instant' });
          w.dispatchEvent(new w.Event('scroll'));
        };
        scrollToTransition(390, 760, 240);
        for (const height of [400, 760]) {
          resize(390, height);
          const bottom = feature.getBoundingClientRect().bottom;
          if (bottom <= 0 || bottom >= height) errors.push('transition band lost at 390x' + height + ' (' + Math.round(bottom) + ')');
        }
        scrollToTransition(1152, 840, 260);
        resize(1152, 1000);
        if (Math.abs(feature.getBoundingClientRect().bottom - 260) > 1) {
          errors.push('transition band drifted at 1152x1000 (' + Math.round(feature.getBoundingClientRect().bottom) + ')');
        }
        for (const height of [420, 840]) {
          resize(1152, height);
          const bottom = feature.getBoundingClientRect().bottom;
          if (bottom <= 0 || bottom >= height) errors.push('transition band lost at 1152x' + height + ' (' + Math.round(bottom) + ')');
        }
        document.body.textContent = errors.join(', ') || 'resize passed';
      };
      frame.srcdoc = ${src};
    </script>`);
    const result = execFileSync(
      chrome,
      chromeDumpArgs(path.join(out, 'profile-mobile'), file, '1280,1080'),
      { encoding: 'utf8', timeout: 30_000, stdio: ['ignore', 'pipe', 'pipe'] },
    );
    assert.equal(result.match(/<body>([\s\S]*?)<\/body>/)?.[1].slice(0, 200), 'resize passed');
  });

  test('each tab labels a panel and images declare alternatives without scripts', () => {
    for (const { code } of LANGS) {
      const html = pages[`${code}/index.html`];
      assert.equal([...html.matchAll(/<h1\b/g)].length, 1);
      assert.match(html, /<a class="skip" href="#main">/);
      assert.match(html, /<main id="main">/);
      for (const [img] of html.matchAll(/<img\b[^>]*>/g)) assert.match(img, /\salt="/);
      const tabs = [...html.matchAll(/<button\b[^>]*role="tab"[^>]*>/g)].map(([tag]) => tag);
      assert.ok(tabs.length > 0);
      const panels = [...html.matchAll(/<div\b[^>]*role="tabpanel"[^>]*>/g)].map(([tag]) => tag);
      assert.equal(panels.length, tabs.length);
      for (const tab of tabs) {
        const id = /\sid="([^"]+)"/.exec(tab)?.[1];
        const target = /\saria-controls="([^"]+)"/.exec(tab)?.[1];
        assert.ok(panels.some(tag => tag.includes(' id="' + target + '"') && tag.includes(' aria-labelledby="' + id + '"')), tab);
      }
    }
  });

  test('each language page declares its language and links the other', () => {
    for (const lang of LANGS) {
      const html = pages[`${lang.code}/index.html`];
      assert.match(html, new RegExp(`<html lang="${lang.code}">`));
      assert.match(html, new RegExp(`<link rel="canonical" href="https://example.org/amdl/${lang.code}/">`));
      assert.match(html, /<link rel="alternate" hreflang="x-default" href="https:\/\/example.org\/amdl\/">/);
      for (const other of LANGS) {
        assert.match(html, new RegExp(`<link rel="alternate" hreflang="${other.code}" href="https://example.org/amdl/${other.code}/">`));
      }
    }
  });

  test('the root page offers every language and carries Open Graph & Twitter card metadata', () => {
    const root = pages['index.html'];
    for (const lang of LANGS) assert.match(root, new RegExp(`href="${lang.code}/"`));
    assert.ok(root.includes(`<meta property="og:title" content="${loadContent('en').meta.title}">`));
    assert.match(root, /<meta property="og:description" content="[^"]+">/);
    assert.match(root, /<meta property="og:url" content="https:\/\/example\.org\/amdl\/">/);
    assert.match(root, /<meta property="og:image" content="https:\/\/example\.org\/amdl\/og\.png">/);
    assert.match(root, /<meta property="og:image:width" content="1200">/);
    assert.match(root, /<meta property="og:image:height" content="630">/);
    assert.match(root, /<meta name="twitter:card" content="summary_large_image">/);
    assert.match(root, /<meta name="twitter:image" content="https:\/\/example\.org\/amdl\/og\.png">/);
  });

  test('preserve query parameters in Markdown links and on language redirects', () => {
    assert.equal(inline('[go](/?a=1&b=2)'), '<a href="/?a=1&amp;b=2">go</a>');
    const open = '<script>';
    const start = pages['index.html'].indexOf(open);
    const end = pages['index.html'].indexOf('</script>', start + open.length);
    assert.ok(start !== -1 && end !== -1, 'root page should contain an inline redirect script');
    const script = pages['index.html'].slice(start + open.length, end);
    for (const { code } of LANGS) {
      let url;
      vm.runInNewContext(script, {
        localStorage: { getItem: () => code },
        location: { search: '?a=1&b=2', hash: '#install', replace: (to) => { url = to; } },
      });
      assert.equal(url, code + '/?a=1&b=2#install');
    }
  });

  test('every local link and anchor resolves', () => {
    for (const [page, html] of Object.entries(pages)) {
      const ids = new Set([...html.matchAll(/\sid="([^"]+)"/g)].map((m) => m[1]));
      for (const [, ref] of html.matchAll(/\s(?:href|src|srcset)="([^"]+)"/g)) {
        if (/^https?:/.test(ref)) continue;
        if (ref.startsWith('#')) {
          assert.ok(ids.has(ref.slice(1)), `${page}: no element with id ${ref}`);
          continue;
        }
        const target = path.join(out, path.dirname(page), ref);
        const file = ref.endsWith('/') ? path.join(target, 'index.html') : target;
        assert.ok(fs.existsSync(file), `${page}: ${ref} does not exist`);
      }
      for (const [, id] of html.matchAll(/url\(#([^)]+)\)/g)) assert.ok(ids.has(id), `${page}: no element with id ${id}`);
      for (const [, id] of html.matchAll(/aria-(?:controls|labelledby)="([^"]+)"/g)) assert.ok(ids.has(id), `${page}: no element with id ${id}`);
    }
  });

  test('pages load nothing from another host', () => {
    for (const [page, html] of Object.entries(pages)) {
      assert.doesNotMatch(html, /<script[^>]+src=/, `${page} loads a script`);
      assert.doesNotMatch(html, /<link[^>]+rel="(?:stylesheet|preload|preconnect|dns-prefetch)"/, `${page} links a resource`);
      assert.doesNotMatch(html, /@import|url\((?!#|\.\.\/art\/grain\.svg\))/, `${page} pulls in CSS or images`);
    }
  });

  // The policy allows the page's own inline scripts and styles by hash plus
  // Cloudflare Web Analytics (RUM), and nothing else: no unsafe-*, no wildcards.
  test('the Content-Security-Policy covers exactly the inline scripts, styles, and Cloudflare RUM', () => {
    const hash = (t) => `'sha256-${crypto.createHash('sha256').update(t, 'utf8').digest('base64')}'`;
    for (const [page, html] of Object.entries(pages)) {
      const policy = /<meta http-equiv="Content-Security-Policy" content="([^"]+)">/.exec(html)?.[1];
      assert.ok(policy, `${page} has no policy`);
      const rules = Object.fromEntries(policy.split('; ').map((r) => [r.split(' ')[0], r.split(' ').slice(1)]));
      assert.deepEqual(rules['default-src'], ["'none'"]);
      assert.doesNotMatch(policy, /unsafe-|\*/);
      const scripts = [...html.matchAll(/<script>([\s\S]*?)<\/script>/g)].map((m) => hash(m[1]));
      const styles = [...html.matchAll(/<style>([\s\S]*?)<\/style>/g)].map((m) => hash(m[1]));
      assert.ok(scripts.length && styles.length);
      assert.deepEqual(rules['script-src'].sort(), [...scripts, 'https://static.cloudflareinsights.com'].sort(), `${page}: script hashes + RUM`);
      assert.deepEqual(rules['style-src'].sort(), [...new Set(styles)].sort(), `${page}: style hashes`);
      assert.deepEqual(rules['connect-src'], ["'self'", 'https://cloudflareinsights.com'], `${page}: connect-src`);
      assert.doesNotMatch(html, /\sstyle="/, `${page} has a style attribute`);
      assert.doesNotMatch(html, /\son[a-z]+="/, `${page} has an inline handler`);
      assert.doesNotMatch(html, /javascript:/, `${page} has a javascript: URL`);
    }
  });

  test('hero download button resolves direct macOS/Windows installer slugs and falls back elsewhere', () => {
    for (const lang of LANGS) {
      const html = pages[`${lang.code}/index.html`];
      assert.match(html, /<a class="btn secondary" href="#install" data-download-auto>/);
    }
    const siteJs = fs.readFileSync(path.join(here, 'static', 'site.js'), 'utf8');
    const match = siteJs.match(/function resolveDesktopDownload\([\s\S]*?\n  \}/);
    assert.ok(match, 'resolveDesktopDownload helper should exist in site.js');
    const resolve = vm.runInNewContext(`(${match[0]})`);
    const cases = [
      [{ uaPlatform: 'macOS', architecture: 'arm', navPlatform: 'MacIntel' }, 'mac-arm64'],
      [{ uaPlatform: 'macOS', architecture: 'x86', navPlatform: 'MacIntel' }, 'mac-intel'],
      [{ navPlatform: 'MacIntel', renderer: 'Apple GPU' }, 'mac-arm64'],
      [{ navPlatform: 'MacIntel', renderer: 'ANGLE (Apple, ANGLE Metal Renderer: Apple M4 Pro)' }, 'mac-arm64'],
      [{ navPlatform: 'MacIntel', renderer: 'Intel(R) Iris(TM) Plus Graphics 645' }, 'mac-intel'],
      [{ uaPlatform: 'Windows', architecture: 'x86', navPlatform: 'Win32' }, 'win-x64'],
      [{ uaPlatform: 'Windows', architecture: 'arm', navPlatform: 'Win32' }, 'win-arm64'],
      [{ navPlatform: 'Win32', userAgent: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64)', renderer: 'Qualcomm Adreno X1-85' }, 'win-arm64'],
      [{ navPlatform: 'Win32', userAgent: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64)', renderer: 'NVIDIA GeForce RTX 5080' }, 'win-x64'],
      [{ uaPlatform: 'Linux', architecture: 'x86', navPlatform: 'Linux x86_64' }, null],
      [{ navPlatform: 'MacIntel', maxTouchPoints: 5, renderer: 'Apple GPU' }, null],
      [{ uaPlatform: 'Android', mobile: true, userAgent: 'Mozilla/5.0 (Linux; Android 14)' }, null],
      [{ navPlatform: 'iPhone', userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)' }, null],
    ];
    for (const [env, want] of cases) {
      assert.equal(resolve(env)?.slug ?? null, want, JSON.stringify(env));
    }
  });

  test('no private addresses leak into the pages', () => {
    for (const [page, html] of Object.entries(pages)) {
      assert.doesNotMatch(html, PRIVATE_ADDRESS, page);
    }
  });
});
