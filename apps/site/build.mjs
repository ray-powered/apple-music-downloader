#!/usr/bin/env node
// Builds the AMDL website: one page per language from content/<lang>.json,
// with the stylesheet and static/site.js inlined, into a directory that any
// static host can serve at its root or under a subpath.
import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

import { ICON, NOSCRIPT_TABS, codeBlock, esc, sized, tabs } from './blocks.mjs';
import { MCP_CONFIG, MCP_TOOLS } from './capabilities.mjs';
import { features } from './features.mjs';
import { serve } from './serve.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));

export const REPO = 'https://github.com/AMDL-Web/apple-music-downloader';
// Links into the repository, the install scripts and the Compose file follow the
// branch the published site describes, so a visitor reads and installs what the
// page shows.
export const REF = 'main';
const BLOB = `${REPO}/blob/${REF}`;
const RAW = `https://raw.githubusercontent.com/AMDL-Web/apple-music-downloader/${REF}`;

export const LANGS = [
  { code: 'en', og: 'en_US' },
  { code: 'zh-CN', og: 'zh_CN' },
];

const THEME_KEY = 'amdl-site-theme';
const LANG_KEY = 'amdl-site-lang';

const USAGE = `usage: node apps/site/build.mjs [--out <dir>] [--base <url>] [--serve <port>]

  --out <dir>      where to write the site (default: apps/site/dist)
  --base <url>     absolute URL the site is served from, such as https://example.org/;
                   adds canonical, hreflang and Open Graph URLs (og.mjs draws og.png)
  --serve <port>   after building, serve the output on 127.0.0.1:<port>`;

export class UsageError extends Error {}

export function parseArgs(argv) {
  const opts = { out: path.join(here, 'dist'), base: '', serve: 0 };
  for (let i = 0; i < argv.length; i++) {
    const flag = argv[i];
    if (!['--out', '--base', '--serve'].includes(flag)) throw new UsageError(`unknown argument: ${flag}`);
    const value = argv[++i];
    if (value === undefined || value.startsWith('--')) throw new UsageError(`${flag} needs a value`);
    if (flag === '--out') opts.out = path.resolve(value);
    if (flag === '--base') {
      let url;
      try {
        url = new URL(value);
      } catch {
        throw new UsageError(`--base is not an absolute URL: ${value}`);
      }
      if (url.protocol !== 'https:' && url.protocol !== 'http:') throw new UsageError(`--base must be http or https: ${value}`);
      opts.base = url.href.endsWith('/') ? url.href : `${url.href}/`;
    }
    if (flag === '--serve') {
      const port = Number(value);
      if (!Number.isInteger(port) || port < 1 || port > 65535) throw new UsageError(`--serve needs a port number: ${value}`);
      opts.serve = port;
    }
  }
  return opts;
}

// ---- text ------------------------------------------------------------------

const expand = (href) => href.replace('{blob}', BLOB).replace('{repo}', REPO);

// Content strings carry three marks: `code`, **strong** and [text](href),
// where href may start with {blob} or {repo}.
export function inline(s) {
  const parts = String(s).split(/(`[^`]+`)/);
  return parts
    .map((part) => {
      if (part.startsWith('`') && part.endsWith('`') && part.length > 1) return `<code>${esc(part.slice(1, -1))}</code>`;
      return esc(part)
        .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
        .replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, (_, text, href) => `<a href="${expand(href)}">${text}</a>`);
    })
    .join('');
}

// ---- code ------------------------------------------------------------------

const CODE = {
  cli: [
    {step: 0, label: 'macOS · Linux', lines: [`$ curl -fsSL ${RAW}/deploy/install/install.sh | sh`]},
    {step: 0, label: 'Windows · PowerShell', lines: [`PS> [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm ${RAW}/deploy/install/install.ps1 | iex`]},
    {step: 1, lines: ['$ amdl service install', '$ amdl service status']},
    {step: 2, lines: ['$ amdl wrapper login']},
    {step: 3, lines: ['$ amdl doctor']},
  ],
  docker: [
    {step: 0, lines: ['$ mkdir amdl && cd amdl', '$ mkdir -p data/downloads', `$ curl -fsSLO ${RAW}/deploy/docker-compose.yml`]},
    {step: 1, lines: ['$ docker compose up -d']},
  ],
};

// Verified benchmark figures and proportional bar widths (docs/benchmarks.md, docs/hiro-benchmarks.md).
export const BENCHMARKS = [
  {
    id: 'mux',
    fig: '8.6×',
    bars: [
      { key: 'old', val: '24.09 ms', pct: 100, kind: 'old' },
      { key: 'new', val: '2.81 ms (8.6×)', pct: 11.7, kind: 'new' },
    ],
  },
  {
    id: 'native',
    fig: '49.7 ms',
    bars: [
      { key: 'bootOld', val: '4,867 ms', pct: 100, kind: 'old' },
      { key: 'bootNew', val: '49.7 ms (98×)', pct: 2.0, kind: 'new' },
      { key: 'rssOld', val: '564 MiB', pct: 100, kind: 'old' },
      { key: 'rssNew', val: '308 MiB (-45%)', pct: 54.6, kind: 'new' },
    ],
  },
  {
    id: 'cdn',
    fig: '3.38×',
    bars: [
      { key: 'trackOld', val: '35.6 s', pct: 100, kind: 'old' },
      { key: 'trackNew', val: '10.5 s (3.38×)', pct: 29.5, kind: 'new' },
      { key: 'albumOld', val: '20.58 s', pct: 57.8, kind: 'old' },
      { key: 'albumNew', val: '7.82 s (2.63×)', pct: 22.0, kind: 'new' },
    ],
  },
  {
    id: 'sqlite',
    fig: '85.3×',
    bars: [
      { key: 'keyOld', val: '58.00 ms', pct: 100, kind: 'old' },
      { key: 'keyNew', val: '0.68 ms (85.3×)', pct: 3.0, kind: 'new' },
      { key: 'jobsOld', val: '479 µs', pct: 100, kind: 'old' },
      { key: 'jobsNew', val: '17.5 µs (27.4×)', pct: 3.7, kind: 'new' },
    ],
  },
];

// Loopback and LAN addresses: the pages must not show one.
export const PRIVATE_ADDRESS = /\b(?:127\.0\.0\.1|192\.168\.\d+\.\d+|10\.\d+\.\d+\.\d+)\b/;

// ---- content security policy -----------------------------------------------

// Every inline script and stylesheet is pinned by hash; Cloudflare Web
// Analytics (RUM) beacon is explicitly allowed without adding any third-party
// tag to the static HTML itself.
const CF_RUM_SCRIPT = 'https://static.cloudflareinsights.com';
const CF_RUM_CONNECT = 'https://cloudflareinsights.com';
const sha = (text) => `'sha256-${crypto.createHash('sha256').update(text, 'utf8').digest('base64')}'`;
export function csp({ scripts, styles }) {
  return [
    "default-src 'none'",
    `script-src ${[...scripts.map(sha), CF_RUM_SCRIPT].join(' ')}`,
    `style-src ${styles.map(sha).join(' ')}`,
    "img-src 'self'",
    `connect-src 'self' ${CF_RUM_CONNECT}`,
    "base-uri 'none'",
    "form-action 'none'",
  ].join('; ');
}

// ---- page ------------------------------------------------------------------

const icon = (name, size, stroke) => sized(ICON[name], size, stroke);
// The AMDL mark: five tapered slanted exclamation marks (MyGO!!!!!) on an
// adaptive ceramic-light / anodized-dark squircle (matching static/favicon.svg).
const MARK = `<svg class="mark" viewBox="0 0 256 256" width="22" height="22" aria-hidden="true" focusable="false"><path class="mark-bg" d="M128 0 L176 0 C214 0 229.5 3.8 240.8 15.2 C252.2 26.5 256 42 256 80 L256 176 C256 214 252.2 229.5 240.8 240.8 C229.5 252.2 214 256 176 256 L80 256 C42 256 26.5 252.2 15.2 240.8 C3.8 229.5 0 214 0 176 L0 80 C0 42 3.8 26.5 15.2 15.2 C26.5 3.8 42 0 80 0 Z"/><g transform="translate(-2 0)"><g class="mark-b1" transform="rotate(6 48 205)"><path d="M36.85 128.98A11.20 11.20 0 1 1 59.15 128.98L54.77 172.62A6.80 6.80 0 0 1 41.23 172.62Z"/><circle cx="48" cy="205" r="10.2"/></g><g class="mark-b2" transform="rotate(10 85 191)"><path d="M73.42 88.55A11.60 11.60 0 1 1 96.58 88.55L91.99 158.03A7.00 7.00 0 0 1 78.01 158.03Z"/><circle cx="85" cy="191" r="10.4"/></g><g class="mark-b3" transform="rotate(7 124 183)"><path d="M112.02 69.42A12.00 12.00 0 1 1 135.98 69.42L131.19 149.60A7.20 7.20 0 0 1 116.81 149.60Z"/><circle cx="124" cy="183" r="10.6"/></g><g class="mark-b4" transform="rotate(12 162 197)"><path d="M151.02 103.64A11.00 11.00 0 1 1 172.98 103.64L168.79 164.53A6.80 6.80 0 0 1 155.21 164.53Z"/><circle cx="162" cy="197" r="10.1"/></g><g class="mark-b5" transform="rotate(9 197 181)"><path d="M185.63 95.53A11.40 11.40 0 1 1 208.37 95.53L203.98 148.23A7.00 7.00 0 0 1 190.02 148.23Z"/><circle cx="197" cy="181" r="10.3"/></g></g><path class="mark-ring" d="M128 3 L176 3 C212.5 3 227.6 6.6 238.5 17.5 C249.4 28.4 253 43.5 253 80 L253 176 C253 212.5 249.4 227.6 238.5 238.5 C227.6 249.4 212.5 253 176 253 L80 253 C43.5 253 28.4 249.4 17.5 238.5 C6.6 227.6 3 212.5 3 176 L3 80 C3 43.5 6.6 28.4 17.5 17.5 C28.4 6.6 43.5 3 80 3 Z" fill="none" stroke-width="6"/></svg>`;

function themeSwitch(ui, where) {
  const item = (value, glyph) =>
    `<button type="button" role="radio" aria-checked="${value === 'system'}" data-theme-set="${value}" title="${esc(ui.themes[value])}" aria-label="${esc(ui.themes[value])}">${icon(glyph, 16)}</button>`;
  return `<div class="theme theme-${where}" role="radiogroup" aria-label="${esc(ui.theme)}">${item('light', 'sun')}${item('dark', 'moon')}${item('system', 'monitor')}</div>`;
}

const DEMO = 'https://demo.amdl.dev/';
const langLink = (ui, other) =>
  `<a class="language" href="../${other.code}/" hreflang="${other.code}" lang="${other.code}" title="${esc(ui.otherLangLabel)}">${icon('globe', 16)}${esc(ui.otherLang)}</a>`;

function header({ ui, nav }, other) {
  const links = ['tour', 'formats', 'install']
    .map((id) => `<a href="#${id}">${esc(nav[id])}</a>`).join('') +
    `<a href="${BLOB}/docs/README.md">${esc(nav.docs)}</a>`;
  return `<header class="top">
  <div class="wrap top-in">
    <a class="brand" href="#main" aria-label="${esc(ui.home)}">${MARK}AMDL</a>
    <nav class="top-nav" aria-label="${esc(ui.nav)}">${links}</nav>
    <div class="utilities">
      ${langLink(ui, other)}
      ${themeSwitch(ui, 'head')}
      <a class="github" href="${REPO}" aria-label="${esc(ui.github)}">${icon('github', 21)}</a>
      <details class="sections">
        <summary aria-label="${esc(ui.sections)}">${icon('menu', 22)}</summary>
        <nav aria-label="${esc(ui.nav)}">${links}${themeSwitch(ui, 'menu')}</nav>
      </details>
    </div>
  </div>
</header>`;
}

const demoLink = (h) => `<a class="btn primary" href="${DEMO}">${icon('play', 16)}${esc(h.demo)}</a>`;

// Four sleeves from the same storefront, in the order shown in the search capture.
export function record(art) {
  return `<div class="art" aria-hidden="true">
    ${['dive', 'awake', 'weather', 'simulcast'].map((id, i) =>
      `<div class="origin ${id}"><div class="flight"><div class="sleeve">
        ${i ? '' : '<div class="vinyl"><div class="label">AMDL</div></div>'}
        <img src="${art}/${id}.webp" alt="" width="${i ? 480 : 800}" height="${i ? 480 : 800}" draggable="false">
      </div></div></div>`).join('')}
  </div>`;
}

export const headline = (text) => text.split('\n').map(esc).join('<br>') + '<span class="stop">.</span>';

function hero(h) {
  return `<section class="wrap hero" aria-labelledby="hero-title">
    <div class="intro">
      <h1 id="hero-title">${headline(h.title)}</h1>
      <p>${esc(h.lead)}</p>
      <div class="actions">${demoLink(h)}<a class="btn secondary" href="#install" data-download-auto>${icon('download', 18)}${esc(h.download)}</a></div>
      <small>${esc(h.note)}</small>
    </div>
    ${record('../art')}
  </section>`;
}

const SCREENS = [
  ['search', 'search'], ['hero', 'disc'], ['queue', 'queue'], ['recognize', 'recognize'],
  ['player', 'lyrics'], ['player-spatial', 'spatial'], ['mv-detail', 'video'],
];

function tour(s, lang) {
  const items = SCREENS.map(([id, glyph], index) => {
    const shot = s.shots[index];
    const file = index ? `../art/desktop-${id}` : `../art/search-${lang}`;
    const themed = !id.startsWith('player');
    const src = file + (themed ? '-light' : '') + '.webp';
    const source = themed ? `<source media="(prefers-color-scheme: dark)" srcset="${file}-dark.webp">` : '';
    return {
      id: `view-${id}`,
      labelHtml: `${icon(glyph, 18)}<span>${esc(shot.tab)}</span>`,
      html: `<figure><picture>${source}<img width="1920" height="1200" src="${src}" alt="${esc(shot.alt)}" loading="lazy"${index ? '' : ' fetchpriority="high"'}></picture>
        <figcaption>${esc(shot.caption)}</figcaption></figure>`,
    };
  });
  return `<section class="wrap tour" id="tour" aria-label="${esc(s.title)}">
    ${tabs(s.title, items, { cls: 'screens', listCls: 'seg' })}
    ${link(DEMO, s.try)}
  </section>`;
}

const link = (url, text) => `<a class="text-link" href="${url}">${esc(text)}${icon('chevronRight', 15)}</a>`;

function packages(s) {
  const dl = (slug, label) => `<a href="https://amdl.dev/dl/${slug}" aria-label="${esc(label)} · ${slug}">${esc(label)}${icon('download', 15)}</a>`;
  const row = (label, ...links) => `<div class="package"><span>${label}</span>${links.join('')}</div>`;
  const group = (name, rows) => `<div class="platform"><h3>${name}</h3>${rows.join('')}</div>`;
  const arch = ['x64', 'arm64'];
  return `<div class="platforms">
    ${group('macOS', [row('Apple Silicon', dl('mac-arm64', '.dmg')), row('Intel', dl('mac-intel', '.dmg'))])}
    ${group('Windows', arch.map((a) => row(a, dl('win-' + a, s.installer), dl('win-' + a + '-portable', s.portable))))}
    ${group('Linux', arch.map((a) => row(a, dl('deb-' + a, '.deb'), dl('linux-' + a, '.tar.gz'))))}
  </div>
  <p>${esc(s.desktop)}</p><small>${esc(s.notes)}</small>`;
}

function install(s, h, ui) {
  const steps = (key) => CODE[key].map(({lines, label, step}) =>
    codeBlock(ui, lines, label ? `${s[key][step]} · ${label}` : s[key][step])).join('');
  const items = [
    { id: 'desktop', html: packages(s) },
    { id: 'cli', html: steps('cli') },
    { id: 'docker', html: steps('docker') + `<p>${inline(s.console)}</p>` },
    { id: 'web', html: `<p>${esc(s.web)}</p><div class="actions">${demoLink(h)}${link(BLOB + '/workers/web/README.md', s.host)}</div>` },
  ];
  return `<section id="install" class="wrap install" aria-labelledby="install-title">
    <h2 id="install-title">${esc(s.title)}</h2>
    ${tabs(s.tabsLabel, items.map(it => ({...it, label:s.tabs[it.id]})), { listCls:'seg' })}
    <div class="guides">${link(BLOB + '/docs/install.md', s.guide)}${link(REPO + '/releases', s.releases)}</div>
  </section>`;
}

function apps(s, ui) {
  const a = s.agents;
  return `<section id="apps" class="wrap resources" aria-labelledby="apps-title">
    <h2 id="apps-title">${esc(s.title)}</h2>
    <div class="guides">
      ${link(BLOB + '/docs/deployment.md', s.console)}
      ${link(BLOB + '/docs/cli.md#terminal-interface', s.terminal)}
      ${link(BLOB + '/docs/api.md', 'HTTP API')}
      ${link(BLOB + '/docs/automation.md#job-hooks', s.hooks)}
      ${link(BLOB + '/docs/alac-repair-protocol.md', s.alacRepair)}
    </div>
    <details>
      <summary>${esc(a.tools)}${icon('chevronDown', 18)}</summary>
      ${codeBlock(ui, MCP_CONFIG, a.config)}
      ${Object.entries(MCP_TOOLS).map(([group, list]) => `<h3>${esc(a.groups[group])}</h3><p class="tools">${list.map(name => `<code>${name}</code>`).join(' ')}</p>`).join('')}
      ${link(BLOB + '/docs/cli.md#mcp-server', a.doc)}
    </details>
  </section>`;
}

function benchmarks(s) {
  const items = BENCHMARKS.map(({id, fig, bars}) => {
    const c = s.items[id];
    const graph = bars.map(bar =>
      `<div class="bar"><span>${esc(c.bars[bar.key])}</span><b>${esc(bar.val)}</b>
        <svg viewBox="0 0 100 6" preserveAspectRatio="none" aria-hidden="true"><rect class="${bar.kind}" width="${bar.pct}" height="6"/></svg></div>`).join('');
    return {
      id: 'bench-' + id,
      labelHtml: `<b>${fig}</b>${esc(c.title)}`,
      html: `<h3>${esc(c.title)}</h3><p>${esc(c.meta)}</p>${graph}
        ${link(BLOB + (id === 'native' ? '/docs/hiro-benchmarks.md' : '/docs/benchmarks.md'), s.more)}`,
    };
  });
  return `<details id="benchmarks" class="wrap benchmarks">
    <summary>${esc(s.title)}${icon('chevronDown', 18)}</summary>
    ${tabs(s.title, items, {listCls:'metrics'})}
  </details>`;
}

function footer(c, other) {
  const f = c.footer;
  const col = (title, links) =>
    `<div><h3>${esc(title)}</h3>${links.map(([text, url]) => `<a href="${url}">${esc(text)}</a>`).join('')}</div>`;
  return `<footer class="wrap">
    <div class="columns">
      <div><a class="brand" href="#main">${MARK}AMDL</a>${langLink(c.ui, other)}</div>
      ${col(f.docs.title, [
        [f.project.docs, BLOB + '/docs/README.md'], [f.docs.install, BLOB + '/docs/install.md'],
        [f.docs.deployment, BLOB + '/docs/deployment.md'], [f.docs.upgrade, BLOB + '/docs/upgrading-to-2.0.md'],
      ])}
      ${col(f.project.title, [
        [f.project.github, REPO], [f.project.releases, REPO + '/releases'],
        [f.project.license, BLOB + '/LICENSE'], [c.hero.demo, DEMO],
      ])}
    </div>
    <small>${esc(f.legal)}</small>
  </footer>`;
}

// The script in <head>: the stored theme and language, before the first paint.
const HEAD_SCRIPT = `try{var d=document.documentElement,t=localStorage.getItem(${JSON.stringify(THEME_KEY)});if(t==="light"||t==="dark")d.setAttribute("data-theme",t);localStorage.setItem(${JSON.stringify(LANG_KEY)},d.lang)}catch(e){}`;

export function renderPage(c, ctx) {
  const { lang, other, base } = ctx;
  const url = (code) => `${base}${code}/`;
  const head = [
    `<meta charset="utf-8">`,
    `<meta http-equiv="Content-Security-Policy" content="${csp({ scripts: [HEAD_SCRIPT, ctx.js], styles: [ctx.css, NOSCRIPT_TABS.style] })}">`,
    `<meta name="viewport" content="width=device-width, initial-scale=1">`,
    `<title>${esc(c.meta.title)}</title>`,
    `<meta name="description" content="${esc(c.meta.description)}">`,
    `<meta name="color-scheme" content="light dark">`,
    `<meta name="theme-color" media="(prefers-color-scheme: light)" content="#faf9f6">`,
    `<meta name="theme-color" media="(prefers-color-scheme: dark)" content="#101112">`,
    `<link rel="icon" href="../favicon.svg" type="image/svg+xml">`,
    `<meta property="og:type" content="website">`,
    `<meta property="og:site_name" content="AMDL">`,
    `<meta property="og:title" content="${esc(c.meta.title)}">`,
    `<meta property="og:description" content="${esc(c.meta.description)}">`,
    `<meta property="og:locale" content="${lang.og}">`,
    `<meta property="og:locale:alternate" content="${other.og}">`,
    `<meta name="twitter:card" content="summary_large_image">`,
    `<meta name="twitter:title" content="${esc(c.meta.title)}">`,
    `<meta name="twitter:description" content="${esc(c.meta.description)}">`,
  ];
  if (base) {
    head.push(
      `<link rel="canonical" href="${url(lang.code)}">`,
      ...LANGS.map((l) => `<link rel="alternate" hreflang="${l.code}" href="${url(l.code)}">`),
      `<link rel="alternate" hreflang="x-default" href="${base}">`,
      `<meta property="og:url" content="${url(lang.code)}">`,
      `<meta property="og:image" content="${base}og.png">`,
      `<meta property="og:image:type" content="image/png">`,
      `<meta property="og:image:width" content="1200">`,
      `<meta property="og:image:height" content="630">`,
      `<meta property="og:image:alt" content="${esc(c.meta.ogAlt)}">`,
      `<meta name="twitter:image" content="${base}og.png">`,
      `<meta name="twitter:image:alt" content="${esc(c.meta.ogAlt)}">`,
    );
  }
  head.push(`<script>${HEAD_SCRIPT}</script>`, `<style>${ctx.css}</style>`, NOSCRIPT_TABS.html);

  return `<!doctype html>
<html lang="${lang.code}">
<head>
${head.join('\n')}
</head>
<body>
<a class="skip" href="#main">${esc(c.ui.skip)}</a>
${header(c, other)}
<main id="main">
<div class="showcase">
${hero(c.hero)}
${tour(c.tour, lang.code)}
</div>
${features(c.formats, { docs: BLOB + '/docs/', demo: DEMO, mark: MARK, link })}
${install(c.install, c.hero, c.ui)}
${apps(c.apps, c.ui)}
${benchmarks(c.benchmarks)}
</main>
${footer(c, other)}
<script>${ctx.js}</script>
</body>
</html>
`;
}

// The root page sends a visitor to their language: the one they picked last,
// else the first Chinese or English entry in navigator.languages, else English.
const ROOT_SCRIPT = `(function(){var l;try{l=localStorage.getItem(${JSON.stringify(LANG_KEY)})}catch(e){}if(l!=="en"&&l!=="zh-CN"){l="en";var a=navigator.languages||[navigator.language||""];for(var i=0;i<a.length;i++){var s=String(a[i]).toLowerCase();if(s.indexOf("zh")===0){l="zh-CN";break}if(s.indexOf("en")===0)break}}location.replace(l+"/"+location.search+location.hash)})()`;
const ROOT_STYLE = 'body{font:16px/1.6 system-ui,sans-serif;margin:0;display:grid;place-items:center;min-height:100vh;background:#faf9f6;color:#18191a}@media(prefers-color-scheme:dark){body{background:#101112;color:#e6ece8}}a{color:inherit;margin:0 .75em}';

export function renderRoot(base, c = loadContent('en')) {
  const head = [
    `<meta charset="utf-8">`,
    `<meta http-equiv="Content-Security-Policy" content="${csp({ scripts: [ROOT_SCRIPT], styles: [ROOT_STYLE] })}">`,
    `<meta name="viewport" content="width=device-width, initial-scale=1">`,
    `<title>${esc(c.meta.title)}</title>`,
    `<meta name="description" content="${esc(c.meta.description)}">`,
    `<meta name="color-scheme" content="light dark">`,
    `<meta name="theme-color" media="(prefers-color-scheme: light)" content="#faf9f6">`,
    `<meta name="theme-color" media="(prefers-color-scheme: dark)" content="#101112">`,
    `<link rel="icon" href="favicon.svg" type="image/svg+xml">`,
    `<meta property="og:type" content="website">`,
    `<meta property="og:site_name" content="AMDL">`,
    `<meta property="og:title" content="${esc(c.meta.title)}">`,
    `<meta property="og:description" content="${esc(c.meta.description)}">`,
    `<meta property="og:locale" content="en_US">`,
    `<meta property="og:locale:alternate" content="zh_CN">`,
    `<meta name="twitter:card" content="summary_large_image">`,
    `<meta name="twitter:title" content="${esc(c.meta.title)}">`,
    `<meta name="twitter:description" content="${esc(c.meta.description)}">`,
  ];
  if (base) {
    head.push(
      `<link rel="canonical" href="${base}">`,
      ...LANGS.map((l) => `<link rel="alternate" hreflang="${l.code}" href="${base}${l.code}/">`),
      `<link rel="alternate" hreflang="x-default" href="${base}">`,
      `<meta property="og:url" content="${base}">`,
      `<meta property="og:image" content="${base}og.png">`,
      `<meta property="og:image:type" content="image/png">`,
      `<meta property="og:image:width" content="1200">`,
      `<meta property="og:image:height" content="630">`,
      `<meta property="og:image:alt" content="${esc(c.meta.ogAlt)}">`,
      `<meta name="twitter:image" content="${base}og.png">`,
      `<meta name="twitter:image:alt" content="${esc(c.meta.ogAlt)}">`,
    );
  }
  head.push(`<script>${ROOT_SCRIPT}</script>`, `<style>${ROOT_STYLE}</style>`);
  return `<!doctype html>
<html lang="en">
<head>
${head.join('\n')}
</head>
<body>
<p><a href="en/" hreflang="en">English</a><a href="zh-CN/" hreflang="zh-CN" lang="zh-CN">简体中文</a></p>
</body>
</html>
`;
}

// Drops comments and the whitespace around punctuation. Safe for site.css,
// which has no strings that contain these characters and no selector where a
// colon or comma is followed by a space that matters.
const squeeze = (css) =>
  css
    .replace(/\/\*[\s\S]*?\*\//g, '')
    .replace(/\s*([{};])\s*/g, '$1')
    .replace(/([,:])\s+/g, '$1')
    .replace(/;}/g, '}')
    .trim();

export function loadContent(code) {
  return JSON.parse(fs.readFileSync(path.join(here, 'content', `${code}.json`), 'utf8'));
}

export function build({ out, base = '' }) {
  const staticDir = path.join(here, 'static');
  const read = (rel) => fs.readFileSync(path.join(staticDir, rel), 'utf8').replace(/\r\n/g, '\n');
  const shared = {
    css: squeeze(read('record.css') + read('site.css') + read('features.css')),
    js: read('site.js').trim(),
    base,
  };

  fs.rmSync(out, { recursive: true, force: true });
  fs.mkdirSync(out, { recursive: true });
  fs.copyFileSync(path.join(staticDir, 'favicon.svg'), path.join(out, 'favicon.svg'));

  const art = path.join(out, 'art');
  fs.cpSync(path.join(staticDir, 'art'), art, { recursive: true });
  const assets = path.join(here, '../../docs/assets');
  for (const name of fs.globSync('desktop-*.webp', { cwd: assets })) {
    fs.copyFileSync(path.join(assets, name), path.join(art, name));
  }

  const pages = [];
  for (const lang of LANGS) {
    const other = LANGS.find((l) => l !== lang);
    const html = renderPage(loadContent(lang.code), { ...shared, lang, other });
    const leak = PRIVATE_ADDRESS.exec(html);
    if (leak) throw new Error(`${lang.code}/index.html shows the private address ${leak[0]}`);
    fs.mkdirSync(path.join(out, lang.code), { recursive: true });
    fs.writeFileSync(path.join(out, lang.code, 'index.html'), html);
    pages.push(`${lang.code}/index.html`);
  }
  fs.writeFileSync(path.join(out, 'index.html'), renderRoot(base));
  pages.push('index.html');
  return pages;
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  let opts;
  try {
    opts = parseArgs(process.argv.slice(2));
  } catch (err) {
    if (!(err instanceof UsageError)) throw err;
    console.error(`${err.message}\n\n${USAGE}`);
    process.exit(2);
  }
  const pages = build(opts);
  console.log(`wrote ${pages.join(', ')} to ${opts.out}`);
  if (opts.serve) serve(opts.out, opts.serve);
}
