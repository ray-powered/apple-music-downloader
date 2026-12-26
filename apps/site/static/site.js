(() => {
  const root = document.documentElement;
  const reduced = matchMedia('(prefers-reduced-motion: reduce)');
  const store = (key, value) => {
    try {
      if (value) localStorage.setItem(key, value);
      else localStorage.removeItem(key);
    } catch {}
  };

  // Light, dark or the system's: both theme switches (header and menu) show
  // the choice.
  const switches = [...document.querySelectorAll('[data-theme-set]')];
  // Keep each original media query so returning to System follows OS
  // changes for the screenshots and for browser chrome together.
  const themeMedia = ['light', 'dark'].map(theme => {
    const query = '(prefers-color-scheme: ' + theme + ')';
    const nodes = document.querySelectorAll('picture source[media="' + query + '"], meta[name="theme-color"][media="' + query + '"]');
    return { theme, query, nodes };
  });
  const showTheme = () => {
    const current = root.getAttribute('data-theme') || 'system';
    for (const { theme, query, nodes } of themeMedia) {
      const media = current === 'system' ? query : current === theme ? 'all' : 'not all';
      for (const node of nodes) if (node.media !== media) node.media = media;
    }
    for (const b of switches) {
      const on = b.dataset.themeSet === current;
      b.setAttribute('aria-checked', String(on));
      b.tabIndex = on ? 0 : -1;
    }
  };
  showTheme();
  // The preload scanner only knows the system theme. Start the high-priority
  // request once the saved override has selected the right picture source.
  document.querySelector('#panel-view-search img').loading = 'eager';
  for (const b of switches) {
    b.addEventListener('click', () => {
      const value = b.dataset.themeSet;
      if (value === 'system') root.removeAttribute('data-theme');
      else root.setAttribute('data-theme', value);
      store('amdl-site-theme', value === 'system' ? '' : value);
      showTheme();
    });
  }
  // Arrow keys move within the radio group that has focus, as in a native one.
  for (const group of document.querySelectorAll('[role="radiogroup"]')) {
    const items = [...group.querySelectorAll('[role="radio"]')];
    group.addEventListener('keydown', (event) => {
      const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[event.key];
      if (!step) return;
      event.preventDefault();
      const next = items[(items.indexOf(document.activeElement) + step + items.length) % items.length];
      next.click();
      next.focus();
    });
  }

  for (const button of document.querySelectorAll('[data-copy]')) {
    const label = button.getAttribute('aria-label');
    let timer;
    button.addEventListener('click', async () => {
      try {
        await navigator.clipboard.writeText(button.dataset.copy);
        button.classList.remove('is-error');
        button.classList.add('is-done');
        button.setAttribute('aria-label', button.dataset.copied);
      } catch {
        button.classList.remove('is-done');
        button.classList.add('is-error');
        button.setAttribute('aria-label', button.dataset.error);
      }
      clearTimeout(timer);
      timer = setTimeout(() => {
        button.classList.remove('is-done', 'is-error');
        button.setAttribute('aria-label', label);
      }, 1600);
    });
  }

  // Point the hero download button straight to the matching macOS or Windows
  // installer when the browser identifies a desktop OS and CPU architecture,
  // falling back to #install on Linux, mobile devices, or unknown setups.
  function resolveDesktopDownload({ uaPlatform = '', navPlatform = '', userAgent = '', architecture = '', mobile = false, maxTouchPoints = 0, renderer = '' }) {
    const uap = String(uaPlatform).trim().toLowerCase();
    const np = String(navPlatform).trim().toLowerCase();
    const ua = String(userAgent).toLowerCase();
    const arch = String(architecture).trim().toLowerCase();
    const gpu = String(renderer).toLowerCase();
    if (mobile || /android|iphone|ipad|ipod|mobile/.test(ua) || /iphone|ipad|ipod/.test(uap) || /iphone|ipad|ipod/.test(np)) {
      return null;
    }
    if (np === 'macintel' && maxTouchPoints > 1) return null;

    const isMac = uap ? uap === 'macos' || uap.startsWith('mac') : np ? np.startsWith('mac') : /macintosh|mac os x/.test(ua);
    if (isMac) {
      if (arch === 'arm' || arch === 'arm64' || arch === 'aarch64') return { slug: 'mac-arm64', label: 'macOS (Apple Silicon)' };
      if (arch === 'x86' || arch === 'x64' || arch === 'amd64') return { slug: 'mac-intel', label: 'macOS (Intel)' };
      if (/apple/.test(gpu)) return { slug: 'mac-arm64', label: 'macOS (Apple Silicon)' };
      if (/intel|amd|radeon|nvidia|geforce/.test(gpu)) return { slug: 'mac-intel', label: 'macOS (Intel)' };
      return { slug: 'mac-arm64', label: 'macOS (Apple Silicon)' };
    }

    const isWin = uap ? uap === 'windows' || uap.startsWith('win') : np ? np.startsWith('win') : /windows/.test(ua);
    if (isWin) {
      if (arch === 'arm' || arch === 'arm64' || arch === 'aarch64') return { slug: 'win-arm64', label: 'Windows (ARM64)' };
      if (arch === 'x86' || arch === 'x64' || arch === 'amd64') return { slug: 'win-x64', label: 'Windows (x64)' };
      if (/arm64|aarch64|woa/.test(ua) || /qualcomm|adreno|snapdragon|oryon|microsoft sq/.test(gpu)) {
        return { slug: 'win-arm64', label: 'Windows (ARM64)' };
      }
      return { slug: 'win-x64', label: 'Windows (x64)' };
    }

    return null;
  }

  const readWebGLRenderer = () => {
    try {
      const canvas = document.createElement('canvas');
      const gl = canvas.getContext('webgl') || canvas.getContext('experimental-webgl');
      if (!gl) return '';
      const ext = gl.getExtension('WEBGL_debug_renderer_info');
      const value = ext ? gl.getParameter(ext.UNMASKED_RENDERER_WEBGL) : gl.getParameter(gl.RENDERER);
      gl.getExtension('WEBGL_lose_context')?.loseContext();
      return typeof value === 'string' ? value : '';
    } catch {
      return '';
    }
  };

  const heroDownload = document.querySelector('[data-download-auto]');
  if (heroDownload) {
    const baseHref = heroDownload.getAttribute('href') || '#install';
    const baseLabel = heroDownload.textContent.trim();
    const applyDownloadTarget = (target) => {
      const link = target && document.querySelector('#install a[href$="/dl/' + target.slug + '"]');
      if (link) {
        heroDownload.href = link.href;
        heroDownload.title = baseLabel + ' · ' + target.label;
        heroDownload.setAttribute('aria-label', baseLabel + ' · ' + target.label);
      } else {
        heroDownload.setAttribute('href', baseHref);
        heroDownload.removeAttribute('title');
        heroDownload.removeAttribute('aria-label');
      }
    };
    const uad = navigator.userAgentData;
    const hasHighEntropy = Boolean(uad && typeof uad.getHighEntropyValues === 'function');
    const baseEnv = {
      uaPlatform: uad?.platform || '',
      navPlatform: navigator.platform || '',
      userAgent: navigator.userAgent || '',
      mobile: Boolean(uad?.mobile),
      maxTouchPoints: navigator.maxTouchPoints || 0,
    };
    const initialTarget = resolveDesktopDownload(baseEnv);
    if (initialTarget && !hasHighEntropy) {
      baseEnv.renderer = readWebGLRenderer();
      applyDownloadTarget(resolveDesktopDownload(baseEnv));
    } else {
      applyDownloadTarget(initialTarget);
    }
    if (hasHighEntropy) {
      uad.getHighEntropyValues(['architecture', 'platform']).then((hints) => {
        const nextEnv = {
          ...baseEnv,
          uaPlatform: hints?.platform || baseEnv.uaPlatform,
          architecture: hints?.architecture || '',
        };
        if (!nextEnv.architecture && resolveDesktopDownload(nextEnv)) {
          nextEnv.renderer = readWebGLRenderer();
        }
        applyDownloadTarget(resolveDesktopDownload(nextEnv));
      }).catch(() => {
        if (initialTarget) {
          baseEnv.renderer = readWebGLRenderer();
          applyDownloadTarget(resolveDesktopDownload(baseEnv));
        }
      });
    }
  }

  // Use document scroll throughout. The spacer only exists while the complete
  // stage fits, so even a short window can reach the last line of each panel.
  const feature = document.querySelector('.feature');
  const stage = feature.querySelector('.stage');
  const steps = [...feature.querySelectorAll('[role=tab]')];
  const panels = [...feature.querySelectorAll('[role=tabpanel]')];
  const last = steps.length - 1;
  let boundary, stride, phaseBeforeUnpin, current = 0, previousScroll, selectStep;
  function measureFeatures() {
    const oldStride = stride;
    const oldBoundary = boundary;
    const space = innerHeight - stage.offsetHeight;
    const pin = Math.max(0, Math.floor(space / 2));
    // Let the browser anchor ordinary content reflow. Only compensate for
    // the change in the sticky spacer that this function makes itself.
    const top = feature.getBoundingClientRect().top;
    const y = scrollY;
    const interval = innerWidth <= 760 ? 600 : Math.round(Math.max(400, Math.min(800, innerHeight * .8)));
    stride = reduced.matches || space < 0 ? 0 : interval;
    feature.classList.toggle('pinned', !!stride);
    feature.style.setProperty('--pin', (stride ? pin : 0) + 'px');
    feature.style.setProperty('--travel', stride * steps.length + 'px');
    boundary = top + y - pin;
    previousScroll = undefined;
    if (!stride) {
      for (const step of steps) step.style.removeProperty('--progress');
      for (const panel of panels) panel.style.removeProperty('--phase');
    }

    if (oldStride === undefined || (oldStride === stride && oldBoundary === boundary)) return;
    let target;
    if (oldStride && y >= oldBoundary && y <= oldBoundary + oldStride * steps.length) {
      // Retain the fractional chapter, including small scroll reversals.
      const cursor = (y - oldBoundary) / oldStride;
      if (!stride) phaseBeforeUnpin = clamp(cursor - current);
      target = boundary + cursor * stride;
    } else if (
      oldStride !== stride &&
      (oldStride
        ? y > oldBoundary + oldStride * steps.length
        : top + stage.offsetHeight <= 0 || (top < 0 && phaseBeforeUnpin === undefined && top + stage.offsetHeight <= pin + stage.offsetHeight / 2))
    ) {
      target = y + (stride - oldStride) * steps.length;
    } else if (!oldStride && stride && top <= pin) {
      target = boundary + stride * (current + (phaseBeforeUnpin ?? (current ? .5 : 0)));
    }
    if (stride) phaseBeforeUnpin = undefined;
    if (target !== undefined && Math.abs(target - scrollY) >= 1) scrollTo({ top: target, behavior: 'instant' });
  }

  function updateFeatures() {
    if (!stride) return;
    const cursor = Math.max(0, Math.min(last + 1, (scrollY - boundary) / stride));
    if (cursor === previousScroll) return;
    previousScroll = cursor;
    // Keep the current chapter through small trackpad reversals. A fast
    // scroll picks its destination directly, with no queue of transitions.
    const margin = .06;
    const index = cursor >= current - margin && cursor < current + 1 + margin
      ? current : Math.min(last, Math.floor(cursor));
    if (index !== current) selectStep(steps[index], false, true);
    const phase = clamp(cursor - index);
    steps[index].style.setProperty('--progress', .1 + .9 * phase);
    panels[index].style.setProperty('--phase', smooth(phase));
  }

  // The page draws each tab list with its first tab open (blocks.mjs#tabs).
  for (const list of document.querySelectorAll('[role="tablist"]')) {
    const tabs = [...list.querySelectorAll('[role="tab"]')];
    const gallery = list.closest('.screens');
    const chapters = list.closest('.chapters');
    const select = (tab, focus, scrolling = false) => {
      const previous = tabs.findIndex(t => t.getAttribute('aria-selected') === 'true');
      for (const t of tabs) {
        const on = t === tab;
        t.setAttribute('aria-selected', String(on));
        t.tabIndex = on ? 0 : -1;
        document.getElementById(t.getAttribute('aria-controls')).hidden = !on;
      }
      if (chapters) {
        current = tabs.indexOf(tab);
        if (!stride) phaseBeforeUnpin = undefined;
        chapters.classList.toggle('back', previous > current);
        if (stride && !scrolling && previous !== current) {
          // Jump directly to the requested chapter without playing the ones in between.
          scrollTo({ top: boundary + stride * (current + .5), behavior: 'instant' });
          updateFeatures();
        }
      }
      if (focus || (scrolling && list.contains(document.activeElement))) tab.focus({ preventScroll: true });
      if (gallery && tabs[previous] !== tab) {
        gallery.classList.toggle('back', previous > tabs.indexOf(tab));
        position = undefined;
        draw();
      }
      if (gallery && ((!search.hidden && search.classList.contains('flying')) || tour.getBoundingClientRect().top > innerHeight * .26)) {
        tour.scrollIntoView({ block: 'start' });
      }
    };
    if (chapters) selectStep = select;
    tabs.forEach((tab, i) => {
      tab.addEventListener('click', () => select(tab));
      tab.addEventListener('keydown', (event) => {
        const step = { ArrowRight: 1, ArrowLeft: -1, ArrowDown: 1, ArrowUp: -1 }[event.key];
        const to = { Home: 0, End: tabs.length - 1 }[event.key];
        if (!step && to === undefined) return;
        event.preventDefault();
        select(tabs[to ?? (i + step + tabs.length) % tabs.length], true);
      });
    });
  }

  // The Sections menu: Escape closes it and returns focus to its button; a
  // link or a click elsewhere closes it too.
  for (const menu of document.querySelectorAll('details.sections')) {
    const summary = menu.querySelector('summary');
    menu.addEventListener('keydown', (event) => {
      if (event.key !== 'Escape' || !menu.open) return;
      menu.open = false;
      summary.focus();
    });
    for (const link of menu.querySelectorAll('a[href^="#"]')) link.addEventListener('click', () => (menu.open = false));
    document.addEventListener('click', (event) => {
      if (menu.open && !menu.contains(event.target)) menu.open = false;
    });
  }

  // The native search view was captured at 1152 × 720 DIP. Measure the two
  // layouts independently so zoom, a narrow window or a font swap can't move
  // the landing points. Read geometry only on layout changes.
  const art = document.querySelector('.art');
  const tour = document.querySelector('.tour');
  const search = document.querySelector('#panel-view-search');
  const sleeves = [...art.querySelectorAll('.origin')].map(origin => ({
    origin, flight: origin.querySelector('.flight'), sleeve: origin.querySelector('.sleeve'),
  }));
  const clamp = (n) => Math.max(0, Math.min(1, n));
  const smooth = (n) => n * n * (3 - 2 * n);
  let start, end, frame, position;
  function measure() {
    const rect = tour.getBoundingClientRect();
    const screenTop = search.getBoundingClientRect().top + scrollY;
    const scale = rect.width / 1152;
    for (const [i, item] of sleeves.entries()) {
      const from = item.origin.getBoundingClientRect();
      item.dx = rect.left + (264 + i * 218) * scale - from.left;
      item.dy = screenTop + 262 * scale - from.top - scrollY;
      item.zoom = 202 * scale / from.width;
    }
    start = Math.max(0, art.getBoundingClientRect().top + scrollY - innerHeight * .32);
    const controls = rect.top + scrollY;
    const row = screenTop + 363 * scale;
    // Keep enough scroll distance to assemble the row on portrait displays.
    end = Math.max(start + (controls - start) * .45, Math.min(controls - 55, row - innerHeight * .58));
    measureFeatures();
    position = undefined;
    draw();
  }
  function draw() {
    frame = 0;
    const p = reduced.matches ? 0 : clamp((scrollY - start) / (end - start));
    updateFeatures();
    if (position === p) return;
    position = p;
    const landing = !search.hidden;
    if (p || reduced.matches) depth(0, 0);
    const progress = smooth(clamp(p / .91));
    const spread = 1 - smooth(clamp(p * 1.95));
    art.classList.toggle('draggable', !reduced.matches && !p);
    art.style.setProperty('--spread', spread);
    art.style.opacity = 1 - smooth(clamp(landing ? (p - .91) / .09 : p * 2));
    // Reveal the real badges and album labels only once the sleeves are in place.
    const reveal = reduced.matches ? 1 : smooth(clamp((p - .78) / .22));
    search.classList.toggle('flying', reveal < 1);
    search.style.setProperty('--reveal', reveal);
    // The wide sleeve leads horizontally, clearing the way for Awake.
    const t = landing ? progress : 0;
    for (const [i, {flight, dx, dy, zoom}] of sleeves.entries()) {
      const horizontal = i === 0 ? 1 - (1 - t) ** 2.6 : t;
      const vertical = i === 0 ? t * (1.26 - .26 * t) : t;
      flight.style.transform = `translate3d(${dx * horizontal}px, ${dy * vertical}px, 0) scale(${1 + (zoom - 1) * t})`;
    }
  }

  function schedule() {
    if (!frame) frame = requestAnimationFrame(draw);
  }
  const layout = new ResizeObserver(measure);
  layout.observe(document.querySelector('.showcase'));
  layout.observe(stage);
  addEventListener('resize', measure);
  addEventListener('scroll', schedule, {passive: true});
  reduced.addEventListener('change', measure);
  measure();

  // Pointer depth falls away as soon as the covers start lining up.
  const hero = document.querySelector('.hero');
  function depth(x, y) {
    art.style.setProperty('--x', x + 'px');
    art.style.setProperty('--y', y + 'px');
  }
  hero.addEventListener('pointermove', (event) => {
    if (reduced.matches || position || event.buttons || event.pointerType !== 'mouse') return;
    depth(38 * (event.clientX / innerWidth - .5), 30 * (event.clientY / innerHeight - .5));
  });
  hero.addEventListener('pointerleave', () => depth(0, 0));

  // Let visitors pull on a sleeve. Pan-y stays native on touch screens.
  for (const { sleeve } of sleeves) {
    let drag;
    sleeve.addEventListener('pointerdown', (event) => {
      if (position || reduced.matches || event.button !== 0 || !event.isPrimary) return;
      drag = {x:event.clientX, y:event.clientY};
      sleeve.setPointerCapture(event.pointerId);
      sleeve.classList.add('held');
    });
    sleeve.addEventListener('pointermove', (event) => {
      if (!drag || !sleeve.hasPointerCapture(event.pointerId)) return;
      const x = (event.clientX - drag.x) * .8;
      const y = (event.clientY - drag.y) * .8;
      sleeve.style.translate = `${x}px ${y}px`;
      sleeve.style.rotate = `${Math.max(-18, Math.min(18, x * .085))}deg`;
    });
    sleeve.addEventListener('lostpointercapture', () => {
      drag = null;
      sleeve.classList.remove('held');
      sleeve.style.translate = '';
      sleeve.style.rotate = '';
    });
  }
})();
