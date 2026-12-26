import test from 'node:test';
import assert from 'node:assert/strict';
import { installMiniDom, flush, waitFor, jsonRes } from './fixtures/mini-dom.mjs';

const { doc } = installMiniDom();
const { html, render } = await import('../static/js/ui/preact.js');
const { AppContext } = await import('../static/js/ui/components.js');
const { ShortcutSheet, CommandPalette } = await import('../static/js/views/palette.js');
const { QualityControls, CustomSheet } = await import('../static/js/views/download-preset.js');
const { QualitySheet, PROBES } = await import('../static/js/views/download-quality.js');
const { AppleLibrary } = await import('../static/js/views/library-apple.js');
const { RecordDrawer } = await import('../static/js/views/record-drawer.js');
const { AccountPanel } = await import('../static/js/views/settings-account.js');
const { HookSheet } = await import('../static/js/views/settings-hook-sheet.js');
const { RulesPanel } = await import('../static/js/views/settings-rules.js');
const { SectionBody } = await import('../static/js/views/settings-section.js');
const { CloudTransferDialog, CloudTracksDialog, CloudUploadDialog } = await import('../static/js/views/cloud-library-dialog.js');
const { AskDialog } = await import('../static/js/views/download-ask.js');
const { MigrationsPanel } = await import('../static/js/views/settings-migrations.js');
const { WasmConsoleCompatDialog } = await import('../static/js/ui/wasm-console.js');
const { useResults, ResultsCard } = await import('../static/js/views/download-results.js');
const { useFeed } = await import('../static/js/ui/feed.js');
const { getSystem } = await import('../static/js/api.js');
const { resultRows } = await import('../static/js/lib/submit.js');
const { primeStatus, invalidateDomains } = await import('../static/js/ui/system-status.js');
const { optionDefaults } = await import('../static/js/lib/overrides.js');
const { FIELDS, FIELD_KEYS } = await import('../static/js/lib/settings.js');
const { SETTINGS_SECTIONS } = await import('../static/js/lib/settings-sections.js');

function mount(vnode, extra = {}) {
  const host = doc.createElement('div');
  doc.body.appendChild(host);
  const toasts = [];
  let app = { navigate() {}, toast: (t) => toasts.push(t), announce() {}, subscribeFeed: () => () => {}, epoch: 0, recordsStamp: 0, ...extra };
  const draw = (next, nextExtra) => {
    if (nextExtra) app = { ...app, ...nextExtra };
    render(html`<${AppContext.Provider} value=${app}>${next}</${AppContext.Provider}>`, host);
  };
  draw(vnode);
  return { host, toasts, draw, unmount: () => { render(null, host); host.remove(); } };
}

const sessionAccounts = [
  { id: 'acc-a', name: 'a@example.com', region: 'jp', state: 'active', enabled: true, media_user_token: { source: 'wrapper' } },
  { id: 'acc-b', name: 'b@example.com', region: 'us', state: 'active', enabled: true, media_user_token: { source: 'wrapper' } },
];

function openAccountPanel(t, request, appExtra = {}) {
  t.mock.method(globalThis, 'fetch', async (url, options = {}) => {
    const u = String(url);
    if (u.endsWith('/subscription')) return jsonRes({ state: 'unknown' });
    if (u.endsWith('/devices')) return jsonRes({ error: { code: 'reauth_required', message: 'reauth needed' } }, 401);
    if (u.endsWith('/accounts')) return jsonRes({ accounts: sessionAccounts });
    return request(u, options);
  });
  primeStatus('wrapper', { ready: true, logged_in: true, login_supported: true, regions: ['jp', 'us'] });
  primeStatus('accounts', { accounts: sessionAccounts });
  const m = mount(html`<${AccountPanel} />`, appExtra);
  t.after(() => m.unmount());
  return m;
}

test('ShortcutSheet and CommandPalette open, close on Escape/Cancel, and reset on re-enter', async (t) => {
  t.mock.method(globalThis, 'fetch', async () => jsonRes({ downloads: [] }));
  let closed = 0;
  const m = mount(html`<${ShortcutSheet} onClose=${() => closed++} />`);
  try {
    await flush();
    assert.deepEqual(m.host.querySelectorAll('.shortcut-group-title').map((n) => n.textContent.trim()), ['Global', 'Lists', 'New download', 'Settings']);
    assert.equal(m.host.querySelector('[data-dialog="shortcuts"]')?.getAttribute('aria-labelledby'), 'shortcuts-title');
    m.host.querySelector('[data-dialog="shortcuts"]').fire('keydown', { key: 'Escape' });
    m.host.querySelector('.scrim').click();
    assert.equal(closed, 2);
  } finally { m.unmount(); }

  let pClosed = 0;
  const p = mount(html`<${CommandPalette} onClose=${() => pClosed++} navigate=${() => {}} setTheme=${() => {}} />`);
  try {
    const inp = p.host.querySelector('input');
    inp.value = 'replaygain'; inp.fire('input');
    await flush();
    p.host.querySelector('.palette-close').click();
    assert.equal(pClosed, 1);
  } finally { p.unmount(); }
  const p2 = mount(html`<${CommandPalette} onClose=${() => {}} navigate=${() => {}} setTheme=${() => {}} />`);
  try { assert.equal(p2.host.querySelector('input').value, ''); } finally { p2.unmount(); }
});

test('QualityControls, CustomSheet cancel/re-enter, and QualitySheet cancel-abort & retry', async (t) => {
  const defaults = optionDefaults({ quality_priority: ['alac', 'aac'], codec_alternative: true, alac_max_sample_rate: 192000, alac_max_bit_depth: 24, music_video_quality: '2160p' });
  let openedCustom = 0;
  const qc = mount(html`<${QualityControls} defaults=${defaults} preset="follow" custom=${null} asks="" onPreset=${() => {}} onCustom=${() => openedCustom++} />`);
  try {
    const sel = qc.host.querySelector('#new-quality');
    sel.value = 'custom-edit'; sel.fire('change');
    assert.equal(openedCustom, 1);
    assert.equal(sel.value, 'follow');
  } finally { qc.unmount(); }

  let savedCustom = null; let followed = 0;
  const cs = mount(html`<${CustomSheet} defaults=${defaults} start=${defaults} onDone=${(v) => { savedCustom = v; }} onFollow=${() => followed++} onClose=${() => {}} />`);
  try {
    cs.host.querySelector('.list-remove').click();
    await waitFor(() => cs.host.querySelector('.new-custom-limits select')?.disabled === true, { label: 'custom limits disabled' });
    assert.equal(cs.host.querySelector('.new-custom-limits select').disabled, true);
  } finally { cs.unmount(); }
  assert.equal(savedCustom, null);
  const cs2 = mount(html`<${CustomSheet} defaults=${defaults} start=${defaults} onDone=${(v) => { savedCustom = v; }} onFollow=${() => followed++} onClose=${() => {}} />`);
  try {
    assert.equal(cs2.host.querySelector('.new-custom-limits select').disabled, false);
    cs2.host.querySelector('.new-custom-done').click();
    assert.deepEqual(savedCustom.quality_priority, ['alac', 'aac']);
    cs2.host.querySelector('.new-custom-follow').click();
    assert.equal(followed, 1);
  } finally { cs2.unmount(); }

  const signals = []; let attempt = 0;
  t.mock.method(globalThis, 'fetch', (_url, init) => {
    signals.push(init.signal);
    attempt++;
    if (attempt === 1) return new Promise((_, rej) => init.signal.addEventListener('abort', () => rej(new DOMException('aborted', 'AbortError'))));
    if (attempt === 2) return Promise.resolve(jsonRes({ code: 'upstream_error', message: 'timeout' }, 502));
    return Promise.resolve(jsonRes({ tracks: [{ song: { id: 's1', name: 'Track 1' }, qualities: [{ id: 'alac', label: 'ALAC', available: true, bit_depth: 24, sample_rate: 96000 }] }] }));
  });
  PROBES.clear();
  const qUrl = 'https://music.apple.com/jp/album/test/1';
  const q1 = mount(html`<${QualitySheet} url=${qUrl} title="Test" tracks=${1} video=${false} onClose=${() => {}} />`);
  await waitFor(() => signals.length === 1, { label: 'first quality probe started' });
  q1.unmount();
  assert.equal(signals[0].aborted, true);
  assert.equal(PROBES.has(qUrl), false);

  const q2 = mount(html`<${QualitySheet} url=${qUrl} title="Test" tracks=${1} video=${false} onClose=${() => {}} />`);
  try {
    await waitFor(() => /quality check failed/i.test(q2.host.textContent), { label: 'quality probe error rendered' });
    assert.match(q2.host.textContent, /quality check failed/i);
    q2.host.querySelectorAll('button').find((b) => b.textContent.trim() === 'Retry').click();
    await waitFor(() => PROBES.has(qUrl) && /ALAC/.test(q2.host.textContent), { label: 'quality probe retry succeeded' });
    assert.equal(PROBES.has(qUrl), true);
    assert.match(q2.host.textContent, /ALAC/);
  } finally { q2.unmount(); PROBES.clear(); }
});

test('AppleLibrary fences stale loads and AppleBulkDownloadDialog aborts preview & clears retry error', async (t) => {
  const slowAlbums = Promise.withResolvers();
  const slowPreview = Promise.withResolvers();
  let dlCalls = 0;
  const bulkSignals = [];
  t.mock.method(globalThis, 'fetch', (url, init = {}) => {
    const u = String(url);
    if (u.includes('/api/v1/albums') || u.includes('/api/v1/playlists') || u.includes('/api/v1/music-videos')) return Promise.resolve(jsonRes({ items: [], total: 0 }));
    if (u.includes('/api/v1/apple-library/albums')) {
      init.signal?.addEventListener('abort', () => slowAlbums.reject(new DOMException('aborted', 'AbortError')));
      return slowAlbums.promise;
    }
    if (u.includes('/api/v1/apple-library/songs')) return Promise.resolve(jsonRes({ items: [], total: 0, synced_at: '2026-12-25T00:00:00Z' }));
    if (u.includes('/api/v1/apple-library/download')) {
      dlCalls++;
      bulkSignals.push(init.signal);
      const body = JSON.parse(init.body);
      if (body.preview && dlCalls === 1) {
        init.signal?.addEventListener('abort', () => slowPreview.reject(new DOMException('aborted', 'AbortError')));
        return slowPreview.promise;
      }
      if (body.preview) return Promise.resolve(jsonRes({ kind: body.kind, preview: true, total: 2, eligible: 2, queued: 0, skipped_downloaded: 0, skipped_active: 0, skipped_unavailable: 0, failed: 0 }));
      if (!body.preview && dlCalls === 3) return Promise.resolve(jsonRes({ error: { code: 'upstream_error', message: 'queue busy' } }, 503));
      return Promise.resolve(jsonRes({ kind: body.kind, preview: false, total: 2, eligible: 2, queued: 2, skipped_downloaded: 0, skipped_active: 0, skipped_unavailable: 0, failed: 0 }));
    }
    return Promise.resolve(jsonRes({ items: [{ id: 'a1', name: 'Album One', url: 'https://music.apple.com/jp/album/a/1' }], total: 1 }));
  });

  primeStatus('accounts', { accounts: [] });
  const status = { data: { available: true, account_id: 'jp', region: 'jp' }, error: null };
  const m = mount(html`<${AppleLibrary} filters=${{ kind: 'albums', q: '' }} status=${status} reloadStatus=${() => {}} syncing=${false} />`);
  try {
    await flush();
    m.draw(html`<${AppleLibrary} filters=${{ kind: 'songs', q: '' }} status=${status} reloadStatus=${() => {}} syncing=${false} />`);
    await waitFor(() => m.host.textContent.includes('Nothing here'), { label: 'songs empty rendered' });
    slowAlbums.resolve(jsonRes({ items: [{ id: 'alb1', name: 'Stale Album', url: 'https://music.apple.com/jp/album/s/1' }], total: 1 }));
    await flush();
    assert.equal(m.host.textContent.includes('Stale Album'), false);
    assert.equal(Boolean(m.host.querySelectorAll('button').find((b) => b.textContent.includes('Download all'))), false);

    m.draw(html`<${AppleLibrary} filters=${{ kind: 'playlists', q: '' }} status=${status} reloadStatus=${() => {}} syncing=${false} />`);
    const dlAllBtn = await waitFor(
      () => m.host.querySelectorAll('button').find((b) => b.textContent.includes('Download all playlists')),
      { label: 'Download all playlists button' },
    );
    dlAllBtn.click();
    const cancelBtn = await waitFor(
      () => bulkSignals.length >= 1 && m.host.querySelectorAll('[data-dialog="apple-bulk-download"] button').find((b) => b.textContent.trim() === 'Cancel'),
      { label: 'bulk preview in flight' },
    );
    cancelBtn.click();
    await waitFor(() => Boolean(bulkSignals[0]?.aborted), { label: 'bulk preview aborted' });
    assert.equal(Boolean(bulkSignals[0]?.aborted), true);

    m.host.querySelectorAll('button').find((b) => b.textContent.includes('Download all playlists')).click();
    const queueBtn = () => m.host.querySelectorAll('[data-dialog="apple-bulk-download"] button').find((b) => b.textContent.includes('Queue downloads'));
    await waitFor(() => {
      const btn = queueBtn();
      return btn && !btn.disabled;
    }, { label: 'bulk preview ready' });
    queueBtn().click();
    await waitFor(() => /queue busy/.test(m.host.textContent), { label: 'queue busy error shown' });
    assert.match(m.host.textContent, /queue busy/);
    queueBtn().click();
    await waitFor(() => !m.host.querySelector('[data-dialog="apple-bulk-download"]'), { label: 'bulk dialog closed after retry' });
    assert.equal(Boolean(m.host.querySelector('[data-dialog="apple-bulk-download"]')), false);
    assert.equal(m.toasts.some((x) => /Queued 2 playlists/.test(x.message)), true);
  } finally {
    slowAlbums.resolve(jsonRes({ items: [], total: 0 }));
    slowPreview.resolve(jsonRes({ kind: 'playlists', preview: true, total: 0, eligible: 0, queued: 0, skipped_downloaded: 0, skipped_active: 0, skipped_unavailable: 0, failed: 0 }));
    m.unmount();
  }
});

test('AppleBulkDownloadDialog protects active submit across filter changes and blocks stale or offline confirm', async (t) => {
  const slowConfirm = Promise.withResolvers();
  const slowFilteredPreview = Promise.withResolvers();
  const calls = [];
  t.mock.method(globalThis, 'fetch', (url, init = {}) => {
    const u = String(url);
    if (u.includes('/api/v1/albums') || u.includes('/api/v1/playlists') || u.includes('/api/v1/music-videos')) return Promise.resolve(jsonRes({ items: [], total: 0 }));
    if (u.includes('/api/v1/apple-library/albums')) {
      return Promise.resolve(jsonRes({ items: [{ id: 'a1', name: 'Jazz Album', url: 'https://music.apple.com/jp/album/a/1' }], total: 1 }));
    }
    if (u.includes('/api/v1/apple-library/download')) {
      const body = JSON.parse(init.body);
      calls.push(body);
      if (body.preview && body.q === 'jazz') {
        init.signal?.addEventListener('abort', () => slowFilteredPreview.reject(new DOMException('aborted', 'AbortError')));
        return slowFilteredPreview.promise;
      }
      if (body.preview) return Promise.resolve(jsonRes({ kind: body.kind, preview: true, total: 3, eligible: 3, queued: 0, skipped_downloaded: 0, skipped_active: 0, skipped_unavailable: 0, failed: 0 }));
      return slowConfirm.promise;
    }
    return Promise.resolve(jsonRes({ items: [], total: 0 }));
  });

  primeStatus('accounts', { accounts: [] });
  const status = { data: { available: true, account_id: 'jp', region: 'jp' }, error: null };
  const m = mount(html`<${AppleLibrary} filters=${{ kind: 'albums', q: '' }} status=${status} reloadStatus=${() => {}} syncing=${false} />`);
  try {
    const dlAllBtn = await waitFor(
      () => m.host.querySelectorAll('button').find((b) => b.textContent.includes('Download all albums')),
      { label: 'Download all albums button' },
    );
    // Open bulk dialog for q='' -> preview resolves (eligible: 3) -> start confirm() -> q changes mid-submit.
    dlAllBtn.click();
    const queueBtn = await waitFor(() => {
      const btn = m.host.querySelectorAll('[data-dialog="apple-bulk-download"] button').find((b) => b.textContent.includes('Queue downloads'));
      return btn && !btn.disabled ? btn : null;
    }, { label: 'bulk preview eligible' });
    queueBtn.click();
    await waitFor(
      () => m.host.querySelectorAll('[data-dialog="apple-bulk-download"] button').find((b) => b.textContent.includes('Queueing')),
      { label: 'bulk confirm in flight' },
    );
    m.draw(html`<${AppleLibrary} filters=${{ kind: 'albums', q: 'jazz' }} status=${status} reloadStatus=${() => {}} syncing=${false} />`);
    await flush();
    assert.equal(calls.filter((c) => c.preview && c.q === 'jazz').length, 0, 'filter change during active submit must not restart preview');
    assert.equal(Boolean(m.host.querySelectorAll('[data-dialog="apple-bulk-download"] button').find((b) => b.textContent.includes('Queueing'))), true);
    slowConfirm.resolve(jsonRes({ kind: 'albums', preview: false, total: 3, eligible: 3, queued: 3, skipped_downloaded: 0, skipped_active: 0, skipped_unavailable: 0, failed: 0 }));
    await waitFor(() => !m.host.querySelector('[data-dialog="apple-bulk-download"]'), { label: 'bulk dialog closed after confirm' });
    assert.equal(Boolean(m.host.querySelector('[data-dialog="apple-bulk-download"]')), false);
    assert.equal(m.toasts.some((x) => /Queued 3 albums/.test(x.message)), true);

    // Offline disables Sync now, bulk download, and Add; filter switch clears stale items immediately on render.
    m.draw(html`<${AppleLibrary} filters=${{ kind: 'albums', q: '' }} status=${status} reloadStatus=${() => {}} syncing=${false} />`);
    await waitFor(() => m.host.textContent.includes('Jazz Album'), { label: 'Jazz Album loaded' });
    assert.equal(m.host.textContent.includes('Jazz Album'), true);
    m.draw(html`<${AppleLibrary} filters=${{ kind: 'albums', q: 'other' }} status=${status} reloadStatus=${() => {}} syncing=${false} />`);
    assert.equal(m.host.textContent.includes('Jazz Album'), false, 'stale list items clear immediately on filter change');
    await waitFor(() => m.host.textContent.includes('Jazz Album'), { label: 'filtered Jazz Album loaded' });
    m.draw(html`<${AppleLibrary} filters=${{ kind: 'albums', q: 'other' }} status=${status} reloadStatus=${() => {}} syncing=${false} />`, { conn: { state: 'offline' } });
    await flush();
    assert.equal(m.host.querySelectorAll('button').find((b) => b.textContent.includes('Sync now')).disabled, true);
    assert.equal(m.host.querySelectorAll('button').find((b) => b.textContent.includes('Download filtered')).disabled, true);
  } finally {
    slowConfirm.resolve(jsonRes({ kind: 'albums', preview: false, total: 0, eligible: 0, queued: 0, skipped_downloaded: 0, skipped_active: 0, skipped_unavailable: 0, failed: 0 }));
    slowFilteredPreview.resolve(jsonRes({ kind: 'albums', preview: true, total: 0, eligible: 0, queued: 0, skipped_downloaded: 0, skipped_active: 0, skipped_unavailable: 0, failed: 0 }));
    m.unmount();
  }
});

test('LoginForm re-auth clears prior password/visibility, TokenForm clears error/input on account switch, DevicesDialog fences refresh', async (t) => {
  const slowDev = Promise.withResolvers();
  let devCalls = 0;
  t.mock.method(globalThis, 'fetch', (url, init = {}) => {
    const u = String(url);
    if (u.includes('/subscription')) return Promise.resolve(jsonRes({ state: 'unknown' }));
    if (u.includes('/media-user-token') && (init.method || 'GET') === 'PUT') return Promise.resolve(jsonRes({ error: { code: 'invalid_request', message: 'bad token for A' } }, 400));
    if (u.includes('/media-user-token')) return Promise.resolve(jsonRes({ source: 'none' }));
    if (u.includes('/devices')) {
      devCalls++;
      if (devCalls === 1) return Promise.resolve(jsonRes({ error: { code: 'reauth_required', message: 'reauth needed' } }, 401));
      if (devCalls === 2) {
        init.signal?.addEventListener('abort', () => slowDev.reject(new DOMException('aborted', 'AbortError')));
        return slowDev.promise;
      }
      return Promise.resolve(jsonRes({ total: 1, limit: 10, slots: [{ guid: 'g-fresh', device_name: 'Fresh Mac', removable: true }] }));
    }
    return Promise.resolve(jsonRes({}));
  });

  primeStatus('wrapper', { ready: true, logged_in: true, login_supported: true, regions: ['jp', 'us'] });
  primeStatus('accounts', { accounts: sessionAccounts });
  const m = mount(html`<${AccountPanel} />`);
  try {
    const pass = m.host.querySelector('#login-pass');
    pass.value = 'secret-A'; pass.fire('input');
    m.host.querySelector('.field-secret-toggle').click();
    await waitFor(() => m.host.querySelector('#login-pass')?.type === 'text', { label: 'password revealed' });
    assert.equal(m.host.querySelector('#login-pass').type, 'text');

    m.host.querySelectorAll('.account-devices')[1].click();
    const reauthBtn = await waitFor(
      () => m.host.querySelectorAll('[data-dialog="account-devices"] button').find((b) => b.textContent.trim() === 'Log in again'),
      { label: 'Log in again button' },
    );
    reauthBtn.click();
    await waitFor(() => m.host.querySelector('#login-user')?.value === 'b@example.com', { label: 'reauth switched user' });
    assert.equal(m.host.querySelector('#login-user').value, 'b@example.com');
    assert.equal(m.host.querySelector('#login-pass').value, '');
    assert.equal(m.host.querySelector('#login-pass').type, 'password');

    const tokIn = m.host.querySelector('#token-value');
    tokIn.value = 'tok-A'; tokIn.fire('input');
    await flush();
    m.host.querySelector('.token-form').fire('submit');
    await waitFor(() => /bad token for A/.test(m.host.querySelector('.token-form')?.textContent || ''), { label: 'token error shown' });
    assert.match(m.host.querySelector('.token-form').textContent, /bad token for A/);
    const accSel = m.host.querySelector('#token-account');
    accSel.value = 'acc-b'; accSel.fire('change');
    await waitFor(() => !m.host.querySelector('.token-form').textContent.includes('bad token for A'), { label: 'token error cleared on switch' });
    assert.equal(m.host.querySelector('.token-form').textContent.includes('bad token for A'), false);
    assert.equal(m.host.querySelector('#token-value').value, '');

    m.host.querySelectorAll('.account-devices')[0].click();
    const closeDevBtn = await waitFor(
      () => devCalls >= 2 && m.host.querySelectorAll('[data-dialog="account-devices"] button').find((b) => b.getAttribute('aria-label') === 'Close authorized devices'),
      { label: 'devices dialog open with slow call' },
    );
    closeDevBtn.click();
    await waitFor(() => !m.host.querySelector('[data-dialog="account-devices"]'), { label: 'devices dialog closed' });
    m.host.querySelectorAll('.account-devices')[0].click();
    await waitFor(() => m.host.textContent.includes('Fresh Mac'), { label: 'Fresh Mac rendered' });
    slowDev.resolve(jsonRes({ total: 1, limit: 10, slots: [{ guid: 'g-stale', device_name: 'Stale iPhone', removable: true }] }));
    await flush();
    assert.equal(m.host.textContent.includes('Fresh Mac'), true);
    assert.equal(m.host.textContent.includes('Stale iPhone'), false);
  } finally {
    slowDev.resolve(jsonRes({ total: 0, limit: 10, slots: [] }));
    m.unmount();
  }
});

test('HookSheet locks Back, Replace…, form inputs, and Close while saving or offline', async (t) => {
  const saveDefer = Promise.withResolvers();
  let putCalls = 0;
  t.mock.method(globalThis, 'fetch', (url) => {
    if (String(url).includes('/api/v1/hooks/')) { putCalls++; return saveDefer.promise; }
    return Promise.resolve(jsonRes({}));
  });
  const preset = { id: 'discord', name: 'Discord', kind: 'notify', events: ['job_completed'], fields: [{ key: 'url', label: 'URL', required: true }] };
  const hm = mount(html`<${HookSheet} entries=${[]} preset=${preset} presets=${{ presets: [preset] }} onSaved=${() => {}} onClose=${() => {}} />`);
  try {
    const urlIn = hm.host.querySelector('#hook-discord-url');
    urlIn.value = 'https://discord.com/api/webhooks/1/x'; urlIn.fire('input');
    await flush();
    hm.host.querySelector('.hook-save').click();
    await waitFor(() => hm.host.querySelector('.hook-back')?.disabled === true, { label: 'hook save locked back' });
    assert.equal(hm.host.querySelector('.hook-back').disabled, true);
    assert.equal(hm.host.querySelector('.hook-form').hasAttribute('inert'), true, 'form becomes inert while saving');
    hm.host.querySelector('.hook-back').click();
    await flush();
    assert.equal(Boolean(hm.host.querySelector('.hook-form')), true);
  } finally {
    saveDefer.reject(new Error('failed'));
    await flush();
    hm.unmount();
  }

  // Editing an existing hook: Replace… and Close must lock while saving; offline blocks save.
  const editDefer = Promise.withResolvers();
  t.mock.method(globalThis, 'fetch', () => { putCalls++; return editDefer.promise; });
  const existing = { name: 'discord', type: 'webhook', origin: 'https://discord.com', events: ['job_completed'], job_types: [] };
  const em = mount(html`<${HookSheet} entries=${[existing]} editing=${existing} presets=${{ presets: [preset] }} onSaved=${() => {}} onClose=${() => {}} />`);
  try {
    em.host.querySelector('.hook-save').click();
    await waitFor(() => em.host.querySelector('.hook-replace')?.disabled === true, { label: 'hook edit locked replace' });
    assert.equal(em.host.querySelector('.hook-replace').disabled, true, 'Replace… must be disabled while saving');
    assert.equal(em.host.querySelector('button[aria-label="Close"]').disabled, true, 'Close button must be disabled while saving');
    em.host.querySelector('.hook-replace').click();
    await flush();
    assert.equal(Boolean(em.host.querySelector('.hook-form')), true, 'clicking Replace… mid-save must not jump to PresetGrid');
  } finally {
    editDefer.reject(new Error('failed'));
    await flush();
    em.unmount();
  }

  const beforeOffline = putCalls;
  const om = mount(html`<${HookSheet} entries=${[existing]} editing=${existing} presets=${{ presets: [preset] }} offline=${true} onSaved=${() => {}} onClose=${() => {}} />`);
  try {
    assert.equal(om.host.querySelector('.hook-save').disabled, true, 'Save must be disabled when offline');
    om.host.querySelector('.hook-save').click();
    await flush();
    assert.equal(putCalls, beforeOffline);
  } finally { om.unmount(); }
});

test('RulesPanel duplicates unnamed rules safely', async (t) => {
  t.mock.method(globalThis, 'fetch', (url) => {
    if (String(url).includes('/api/v1/rules/catalog')) return Promise.resolve(jsonRes({ processors: [{ id: 'replace', name: 'Replace', fields: [] }], presets: [], condition_fields: [], template_fields: [] }));
    return Promise.resolve(jsonRes({}));
  });
  const rm = mount(html`<${RulesPanel} rulesData=${{ rules: [{ id: 'rule-1', enabled: true, actions: [{ processor: 'replace', params: { field: 'title', pattern: 'a', replacement: 'b' } }] }] }} offline=${false} />`);
  try {
    const moreBtn = await waitFor(() => rm.host.querySelector('.rule-more'), { label: 'rule more button' });
    moreBtn.click();
    const dupBtn = await waitFor(
      () => rm.host.querySelectorAll('[role="menuitem"]').find((b) => b.textContent.includes('Duplicate')),
      { label: 'Duplicate menuitem' },
    );
    dupBtn.click();
    const nameInput = await waitFor(() => rm.host.querySelector('#rule-name'), { label: 'duplicated rule editor' });
    assert.equal(nameInput.value, 'rule-1 (copy)');
  } finally { rm.unmount(); }
});

test('StorageAdvicePanel blocks moving temp_dir when locked or offline', async (t) => {
  const puts = [];
  t.mock.method(globalThis, 'fetch', (_url, init = {}) => {
    if ((init.method || 'GET') === 'PUT') puts.push(JSON.parse(init.body));
    return Promise.resolve(jsonRes({ config: {}, persisted: true, pending: [], locked: {} }));
  });
  const base = Object.fromEntries(FIELDS.map((f) => [f.key, Array.isArray(f.defaultValue) ? [...f.defaultValue] : f.defaultValue]));
  const sys = {
    storage: [
      { name: 'downloads_dir', path: '/data/downloads', volume_id: 'v1', free_bytes: 1e10, total_bytes: 2e10 },
      { name: 'temp_dir', path: '/tmp/amdl', volume_id: 'v2', free_bytes: 1e10, total_bytes: 2e10 },
    ],
    storage_relation: { same_volume: false, same_physical_disk: true, recommendation: 'move_temp_same_disk', suggested_temp_dir: '/data/downloads/.amdl-tmp' },
  };
  const st = { system: { data: sys }, wrapper: { data: { ready: true, logged_in: true } }, accounts: { data: { accounts: [] } } };
  const makeProps = (lockedKeys, offline = false) => ({
    section: { id: 'files' },
    cfg: { loaded: true, base, persisted: true, lockedKeys },
    form: { valueOf: (k) => base[k], dirtyKeys: [], errors: {}, warnings: {}, lockedKeys, setValue() {}, revert() {}, showKeys: false },
    dirty: false, st, now: 1000, offline,
  });

  // Locked download.temp_dir disables "Use same-volume folder…" and prevents PUT /api/v1/config.
  const m = mount(html`<${SectionBody} ...${makeProps({ 'download.temp_dir': 'file' })} />`);
  try {
    const moveBtn = () => m.host.querySelectorAll('.storage-advice button').find((b) => b.textContent.includes('Use same-volume folder'));
    assert.equal(moveBtn().disabled, true, 'locked temp_dir must disable Use same-volume folder…');
    moveBtn().click();
    await flush();
    assert.equal(Boolean(m.host.querySelector('[data-dialog="confirm"]')), false);

    // Control: unlocked opens ConfirmDialog; locking before confirm blocks PUT; unlocking allows PUT.
    m.draw(html`<${SectionBody} ...${makeProps({})} />`);
    await waitFor(() => moveBtn()?.disabled === false, { label: 'moveBtn enabled' });
    assert.equal(moveBtn().disabled, false);
    moveBtn().click();
    await waitFor(() => m.host.querySelector('[data-dialog="confirm"]'), { label: 'confirm dialog opened' });
    assert.equal(Boolean(m.host.querySelector('[data-dialog="confirm"]')), true);
    m.draw(html`<${SectionBody} ...${makeProps({ 'download.temp_dir': 'env' })} />`);
    await flush();
    const confirmBtn = m.host.querySelector('.dialog-confirm-btn');
    if (confirmBtn) confirmBtn.click();
    await flush();
    assert.equal(puts.length, 0, 'temp_dir locking while dialog is open must block PUT');

    m.draw(html`<${SectionBody} ...${makeProps({})} />`);
    await waitFor(() => moveBtn()?.disabled === false, { label: 'moveBtn re-enabled' });
    moveBtn().click();
    const confirmBtn2 = await waitFor(() => m.host.querySelector('.dialog-confirm-btn'), { label: 'second confirm dialog' });
    confirmBtn2.click();
    await waitFor(() => puts.length === 1, { label: 'temp_dir PUT sent' });
    assert.deepEqual(puts, [{ download: { temp_dir: '/data/downloads/.amdl-tmp' } }]);
  } finally { m.unmount(); }
});

test('Reauth during an outstanding login cannot show a prior account’s challenge or stale toast', async (t) => {
  const req = Promise.withResolvers();
  let sent = 0;
  const m = openAccountPanel(t, (url) => {
    if (url.endsWith('/wrapper/login')) { sent++; return req.promise; }
    return jsonRes({});
  });
  const { host, toasts } = m;
  try {
    for (const [id, value] of [['#login-user', 'a@example.com'], ['#login-pass', 'secret-A']]) {
      const el = host.querySelector(id); el.value = value; el.fire('input');
    }
    await flush();
    host.querySelector('.login-form').fire('submit');
    await waitFor(() => sent === 1, { label: 'login POST sent' });
    assert.equal(sent, 1);
    host.querySelectorAll('.account-devices')[1].click();
    const reauthBtn = await waitFor(
      () => host.querySelectorAll('[data-dialog="account-devices"] button').find((b) => b.textContent.trim() === 'Log in again'),
      { label: 'Log in again button' },
    );
    reauthBtn.click();
    await waitFor(() => host.querySelector('#login-user')?.value === 'b@example.com', { label: 'reauth user b' });
    assert.equal(host.querySelector('#login-user').value, 'b@example.com');
    req.resolve(jsonRes({ status: 'ok' }));
    await flush();
    assert.equal(host.querySelector('.login-form').getAttribute('data-step'), 'credentials');
    assert.equal(host.querySelector('#login-user')?.value, 'b@example.com');
    assert.equal(toasts.some((x) => /Logged in a@example\.com/.test(x.message)), false, 'unmounted login must not toast over re-auth session');
  } finally { req.resolve(jsonRes({})); }
});

test('A late token rejection or success for one account cannot contaminate another draft', async (t) => {
  const oldReject = Promise.withResolvers();
  const oldOk = Promise.withResolvers();
  let puts = 0;
  const m = openAccountPanel(t, (url, init) => {
    if (url.includes('/acc-a/media-user-token') && init.method === 'PUT') return ++puts === 1 ? oldReject.promise : oldOk.promise;
    return jsonRes({});
  });
  const { host, toasts } = m;
  try {
    const fill = (token) => { const input = host.querySelector('#token-value'); input.value = token; input.fire('input'); };
    fill('draft-a');
    await flush();
    host.querySelector('.token-form').fire('submit');
    await waitFor(() => puts === 1, { label: 'first token PUT sent' });
    const select = host.querySelector('#token-account');
    select.value = 'acc-b'; select.fire('change');
    await waitFor(() => host.querySelector('#token-value')?.value === '', { label: 'switched to acc-b' });
    fill('draft-b');
    await flush();
    oldReject.resolve(jsonRes({ error: { code: 'invalid_request', message: 'refused first draft' } }, 400));
    await flush();
    assert.equal(host.querySelector('#token-value').value, 'draft-b');
    assert.doesNotMatch(host.querySelector('.token-form').textContent, /refused first draft/);

    // Switch back to acc-a, submit again, switch to acc-b before 200 OK arrives: must not pop stale toast on acc-b.
    select.value = 'acc-a'; select.fire('change');
    await waitFor(() => host.querySelector('#token-value')?.value === '', { label: 'switched back to acc-a' });
    fill('draft-a2');
    await flush();
    host.querySelector('.token-form').fire('submit');
    await waitFor(() => puts === 2, { label: 'second token PUT sent' });
    select.value = 'acc-b'; select.fire('change');
    await waitFor(() => host.querySelector('#token-value')?.value === '', { label: 'switched to acc-b before 200' });
    oldOk.resolve(jsonRes({ ok: true }));
    await flush();
    assert.equal(toasts.some((x) => /Media-user-token saved/.test(x.message)), false, 'unmounted token write must not toast over another account');
  } finally { oldReject.resolve(jsonRes({})); oldOk.resolve(jsonRes({})); }
});

test('Replacing the list of accounts cannot transfer a token, and upstream loss closes DevicesDialog', async (t) => {
  const m = openAccountPanel(t, () => jsonRes({}));
  const { host } = m;
  const input = host.querySelector('#token-value');
  input.value = 'draft-a'; input.fire('input');
  await flush();
  primeStatus('accounts', { accounts: sessionAccounts.slice(1) });
  await waitFor(() => !host.querySelector('#token-account'), { label: 'account selector hidden' });
  assert.equal(Boolean(host.querySelector('#token-account')), false);
  assert.equal(host.querySelector('#token-value').value, '');

  // Open DevicesDialog on remaining account, then upstream wrapper disables login_supported -> dialog closes cleanly.
  host.querySelector('.account-devices').click();
  await waitFor(() => host.querySelector('[data-dialog="account-devices"]'), { label: 'DevicesDialog opened' });
  assert.equal(Boolean(host.querySelector('[data-dialog="account-devices"]')), true);
  primeStatus('wrapper', { ready: true, logged_in: true, login_supported: false, regions: ['us'] });
  await waitFor(() => !host.querySelector('[data-dialog="account-devices"]'), { label: 'DevicesDialog closed' });
  assert.equal(Boolean(host.querySelector('[data-dialog="account-devices"]')), false, 'DevicesDialog closes when upstream revokes management');
});

test('A rejected bulk submit resumes preview for the new filter after reconnecting', async (t) => {
  const pending = Promise.withResolvers();
  const calls = [];
  t.mock.method(globalThis, 'fetch', async (url, init = {}) => {
    if (String(url).includes('/apple-library/download')) {
      const body = JSON.parse(init.body);
      calls.push([body.preview, body.q]);
      if (!body.preview) return pending.promise;
      return jsonRes({ ...body, eligible: body.q === 'rock' ? 2 : 5 });
    }
    return jsonRes({ items: [{ id: 'r', name: 'Album' }], total: 1 });
  });
  primeStatus('accounts', { accounts: [] });
  const library = (q) => html`<${AppleLibrary} filters=${{ kind: 'albums', q }} status=${{ data: { available: true } }} reloadStatus=${() => {}} />`;
  const m = mount(library('rock'));
  const button = (name) => m.host.querySelectorAll('button').find((b) => b.textContent.includes(name));
  try {
    const dlFiltered = await waitFor(() => button('Download filtered'), { label: 'Download filtered button' });
    dlFiltered.click();
    const queueBtn = await waitFor(() => {
      const btn = button('Queue downloads');
      return btn && !btn.disabled ? btn : null;
    }, { label: 'rock preview ready' });
    queueBtn.click();
    await waitFor(() => calls.length === 2, { label: 'rock submit sent' });
    m.draw(library('jazz'));
    await flush();
    const labelDuringSubmit = m.host.querySelector('.apple-bulk-filter')?.textContent;
    m.draw(library('jazz'), { conn: { state: 'offline' } });
    pending.resolve(jsonRes({ error: { message: 'Not accepted', code: 'rejected' } }, 500));
    await waitFor(
      () => /jazz/.test(m.host.querySelector('.apple-bulk-filter')?.textContent || ''),
      { label: 'bulk dialog switched to jazz filter after rejected submit' },
    );
    await flush();
    assert.deepEqual(calls, [[true, 'rock'], [false, 'rock']]);
    m.draw(library('jazz'), { conn: { state: 'live' } });
    await waitFor(() => calls.length === 3 && button('Queue downloads')?.disabled === false, { label: 'jazz preview resumed' });
    assert.deepEqual(calls, [[true, 'rock'], [false, 'rock'], [true, 'jazz']]);
    assert.match(labelDuringSubmit, /rock/);
    assert.match(m.host.querySelector('.apple-bulk-filter').textContent, /jazz/);
    assert.equal(button('Queue downloads').disabled, false);
  } finally {
    pending.resolve(jsonRes({}));
    m.unmount();
  }
});

test('an upload opened with a file keeps its account when the library target resolves late', async (t) => {
  const [a, b] = sessionAccounts;
  const file = new File(['synthetic'], 'draft.flac');
  const checks = [], uploads = [];
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    const path = new URL(url).pathname;
    if (path.endsWith('/uploads/check')) checks.push(JSON.parse(init.body).account_id);
    if (path.endsWith('/uploads/file')) uploads.push([init.body.get('account_id'), init.body.get('file').name]);
    return jsonRes({ total: 1, duplicates: [] });
  });
  const draft = (initialId) => html`<${CloudUploadDialog} accounts=${sessionAccounts} initialFile=${file}
    initialId=${initialId} onClose=${() => {}} />`;
  const m = mount(draft(''));
  t.after(() => m.unmount());
  await waitFor(() => checks.length);
  m.draw(draft(b.id));
  await flush();
  const submit = await waitFor(() => m.host.querySelector('[data-dialog="cloud-upload"] .btn-primary:not([disabled])'));
  submit.click();
  await waitFor(() => uploads.length);
  assert.deepEqual(uploads, [[a.id, file.name]]);
  assert.deepEqual(checks, [a.id]);
});

for (const { scenario, pickB, removeA, expected } of [
  { scenario: 'keeps the original target after reorder', expected: 'acc-a' },
  { scenario: 'closes when the target disappears', removeA: true },
  { scenario: 'honors a manual switch before the old target disappears', pickB: true, removeA: true, expected: 'acc-b' },
]) {
  test(`RecordDrawer cloud upload ${scenario}`, async (t) => {
    const [a, b] = sessionAccounts.map((account) => ({ ...account, region: 'jp' }));
    let accounts = [a, b];
    const record = { kind: 'albums', id: '42' };
    const checks = [];
    const uploads = [];
    t.mock.method(globalThis, 'fetch', async (url, init) => {
      const path = new URL(url).pathname;
      if (path.endsWith('/accounts')) return jsonRes({ accounts });
      if (path.endsWith('/library/albums/42')) return jsonRes({ id: record.id, name: 'Album', tracks_done: 1 });
      if (path.endsWith('/cloud-library/uploads/check')) {
        checks.push(JSON.parse(init.body).account_id);
        return jsonRes({ total: 1, duplicates: [] });
      }
      if (path.endsWith('/cloud-library/uploads')) uploads.push(JSON.parse(init.body));
      return jsonRes({ downloads: [] });
    });
    primeStatus('accounts', { accounts });
    const m = mount(html`<${RecordDrawer} record=${record} onClose=${() => {}} />`);
    t.after(() => m.unmount());
    const dialog = () => m.host.querySelector('[data-dialog="cloud-upload"]');
    const open = await waitFor(() => m.host.querySelectorAll('.drawer-actions button').find((btn) => btn.textContent.includes('Upload')));
    open.click();
    await waitFor(() => checks.length);
    assert.deepEqual(checks, [a.id]);
    if (pickB) {
      const select = dialog().querySelector('select');
      select.value = b.id;
      select.fire('change');
      await waitFor(() => checks.includes(b.id));
    }

    accounts = removeA ? [b] : [b, a];
    invalidateDomains(['accounts']);
    await waitFor(() => removeA ? !dialog()?.querySelector('select') : dialog()?.querySelector('option')?.value === b.id);
    await flush();
    if (!expected) {
      assert.ok(!dialog());
      primeStatus('accounts', { accounts: [a, b] });
      await flush();
      assert.deepEqual(checks, [a.id]);
      assert.ok(!dialog());
      assert.deepEqual(uploads, []);
      return;
    }
    const submit = await waitFor(() => dialog()?.querySelector('.btn-primary:not([disabled])'));
    submit.click();
    await waitFor(() => uploads.length);
    assert.deepEqual(uploads.map(({ account_id, library }) => [account_id, library]), [[expected, record]]);
    assert.deepEqual(checks, pickB ? [a.id, b.id] : [a.id]);
  });
}

test('CloudTransferDialog warns instead of green-lighting when pure catalog transfer lacks a source account', async (t) => {
  let sourceAccountId = '';
  t.mock.method(globalThis, 'fetch', async () => jsonRes({
    source_account_id: sourceAccountId,
    source_storefront: 'us',
    target_storefront: 'jp',
    summary: { total: 5, catalog_add: 5, upload: 0, reuse_existing: 0, unavailable: 0 },
  }));
  const accounts = [{ id: 'acc-jp', name: 'jp@example.com', region: 'jp', state: 'active', enabled: true }];
  const source = { url: 'https://music.apple.com/us/album/x/1', title: 'US Album', artist: 'Artist', kind: 'albums', storefront: 'us' };

  const m = mount(html`<${CloudTransferDialog} accounts=${accounts} source=${source} onClose=${() => {}} />`);
  try {
    await waitFor(() => m.host.querySelector('.cloud-verdict'), { label: 'missing-source verdict rendered' });
    const verdict = m.host.querySelector('.cloud-verdict')?.textContent || '';
    const submitBtn = m.host.querySelectorAll('.apple-bulk-foot button')[1];
    assert.equal(submitBtn.disabled, true);
    assert.doesNotMatch(verdict, /can be added directly/i, 'disabled button must not be paired with green-light copy');
    assert.match(verdict, /No active US account/i);
  } finally { m.unmount(); }

  sourceAccountId = 'acc-us';
  const mOk = mount(html`<${CloudTransferDialog} accounts=${accounts} source=${source} onClose=${() => {}} />`);
  try {
    await waitFor(() => mOk.host.querySelector('.cloud-verdict'), { label: 'valid-source verdict rendered' });
    const verdict = mOk.host.querySelector('.cloud-verdict')?.textContent || '';
    const submitBtn = mOk.host.querySelectorAll('.apple-bulk-foot button')[1];
    assert.equal(submitBtn.disabled, false);
    assert.match(verdict, /All 5 tracks are in JP and can be added directly/);
  } finally { mOk.unmount(); }
});

test('CloudTracksDialog fences stale track list loads across account switches', async (t) => {
  const slowA = Promise.withResolvers();
  let aRequested = false;
  t.mock.method(globalThis, 'fetch', (url) => {
    const u = String(url);
    if (u.includes('account_id=acc-a')) {
      aRequested = true;
      return slowA.promise;
    }
    return Promise.resolve(jsonRes({ tracks: [{ cloud_id: 2, title: 'Track B', artist: 'Artist B', album: 'Album B' }] }));
  });
  const m = mount(html`<${CloudTracksDialog} accounts=${sessionAccounts} initialId="acc-a" onClose=${() => {}} />`);
  try {
    await waitFor(() => aRequested, { label: 'acc-a fetch in flight' });
    const sel = m.host.querySelector('select');
    sel.value = 'acc-b'; sel.fire('change');
    await waitFor(() => m.host.textContent.includes('Track B'), { label: 'Track B rendered' });
    assert.equal(m.host.textContent.includes('Track B'), true);
    slowA.resolve(jsonRes({ tracks: [{ cloud_id: 1, title: 'Stale Track A', artist: 'Artist A', album: 'Album A' }] }));
    await flush();
    assert.equal(m.host.textContent.includes('Track B'), true);
    assert.equal(m.host.textContent.includes('Stale Track A'), false, 'stale Account A tracks must not overwrite Account B');
  } finally {
    slowA.resolve(jsonRes({ tracks: [] }));
    m.unmount();
  }
});

test('SectionBody renders every setting in FIELD_KEYS across SETTINGS_SECTIONS', () => {
  const base = Object.fromEntries(FIELDS.map((f) => [f.key, Array.isArray(f.defaultValue) ? [...f.defaultValue] : f.defaultValue]));
  const form = { valueOf: (k) => base[k], dirtyKeys: [], errors: {}, warnings: {}, lockedKeys: {}, setValue() {}, revert() {}, showKeys: false };
  const st = {
    system: { data: {} },
    wrapper: { data: { ready: true, logged_in: true, regions: ['jp'] } },
    accounts: { data: { accounts: [{ id: 'a1', state: 'active', enabled: true, region: 'jp' }] } },
    upgrades: { data: { tools: [] } },
    hooks: { data: { enabled: false, entries: [] } },
    rules: { data: { rules: [] } },
    librarySync: { data: { enabled: false, accounts: [] } },
  };
  const rendered = new Set();
  for (const sec of SETTINGS_SECTIONS) {
    const m = mount(html`<${SectionBody} section=${sec} cfg=${{ loaded: true, base, persisted: true, lockedKeys: {} }} form=${form} dirty=${false} st=${st} now=${1000} offline=${false} />`);
    try {
      for (const el of m.host.querySelectorAll('.field[data-key]')) rendered.add(el.getAttribute('data-key'));
    } finally { m.unmount(); }
  }
  // Remote ALAC repair URL/token/mark stay hidden while remote mode is off, and
  // appear once download.alac_repair_remote_enabled is enabled via the combined
  // ALAC frame repair selector.
  for (const nestedKey of ['download.alac_repair_remote_url', 'download.alac_repair_remote_token', 'download.alac_repair_remote_mark']) {
    assert.equal(rendered.has(nestedKey), false, `${nestedKey} should stay hidden while remote ALAC repair is off`);
  }
  const remoteBase = { ...base, 'download.alac_repair_remote_enabled': true };
  const remoteForm = { ...form, valueOf: (k) => remoteBase[k] };
  const qualitySec = SETTINGS_SECTIONS.find((s) => s.id === 'quality');
  const mq = mount(html`<${SectionBody} section=${qualitySec} cfg=${{ loaded: true, base: remoteBase, persisted: true, lockedKeys: {} }} form=${remoteForm} dirty=${false} st=${st} now=${1000} offline=${false} />`);
  try {
    for (const el of mq.host.querySelectorAll('.field[data-key]')) rendered.add(el.getAttribute('data-key'));
    assert.equal(mq.host.textContent.includes('Remote lossless repair'), true);
    rendered.add('download.alac_repair_remote_enabled');
  } finally { mq.unmount(); }
  assert.deepEqual(FIELD_KEYS.filter((k) => !rendered.has(k)), []);
});

test('WasmConsoleCompatDialog, AskDialog, and MigrationGuideDialog open, interact, and close cleanly', async (t) => {
  t.mock.method(globalThis, 'fetch', async () => jsonRes({ ok: true }));

  // 1. WasmConsoleCompatDialog
  let wasmConfirm = 0; let wasmCancel = 0;
  const wm = mount(html`<${WasmConsoleCompatDialog} wasm=${{
    switchDialog: { title: 'Switch to WebAssembly console?', cancelLabel: 'Stay here', confirmLabel: 'Switch now', confirmFocus: true, lines: ['Line one.', 'Line two.'] },
    cancelSwitchDialog: () => wasmCancel++,
    confirmSwitchDialog: () => wasmConfirm++,
  }} />`);
  try {
    await flush();
    assert.match(wm.host.textContent, /Line one\./);
    assert.match(wm.host.textContent, /Line two\./);
    wm.host.querySelector('.dialog-confirm-btn').click();
    wm.host.querySelector('.dialog-cancel').click();
    assert.equal(wasmConfirm, 1);
    assert.equal(wasmCancel, 1);
  } finally { wm.unmount(); }

  // 2. AskDialog (codec + again slot switch + confirm/cancel)
  let answer = null; let askCancel = 0;
  const am = mount(html`<${AskDialog}
    title="Download “Album” again"
    asks=${{ codecs: ['alac', 'ec3'], again: 3, slots: ['ec3'] }}
    onDone=${(a) => { answer = a; }}
    onCancel=${() => askCancel++}
  />`);
  try {
    await flush();
    assert.match(am.host.querySelector('.dialog-confirm-btn').textContent, /Download again/);
    const slotSel = am.host.querySelector('#ask-slot');
    slotSel.value = 'ec3'; slotSel.fire('change');
    await waitFor(() => /Add quality/.test(am.host.querySelector('.dialog-confirm-btn')?.textContent || ''), { label: 'AskDialog updated button' });
    assert.match(am.host.querySelector('.dialog-confirm-btn').textContent, /Add quality/);
    am.host.querySelector('.dialog-confirm-btn').click();
    assert.deepEqual(answer, { codec: 'alac', slot: 'ec3' });
    am.host.querySelector('.dialog-cancel').click();
    assert.equal(askCancel, 1);
  } finally { am.unmount(); }

  // 3. MigrationGuideDialog via MigrationsPanel (open guide, advance step, close)
  const upgradesEntry = {
    data: {
      tools: [{
        id: 'faststart-m4a-v1',
        state: 'idle',
        probe: { scope: 'db', total: 10, needs_work: 2, compliant: 8 },
      }],
    },
  };
  const mm = mount(html`<${MigrationsPanel} upgradesEntry=${upgradesEntry} offline=${false} />`);
  try {
    const openGuideBtn = await waitFor(
      () => mm.host.querySelectorAll('button').find((b) => b.textContent.includes('Open guide')),
      { label: 'Open guide button' },
    );
    openGuideBtn.click();
    await waitFor(() => mm.host.querySelector('[data-dialog="migration-guide"]'), { label: 'migration guide opened' });
    assert.equal(Boolean(mm.host.querySelector('[data-dialog="migration-guide"]')), true);
    assert.match(mm.host.textContent, /Step 1 of 3/);
    mm.host.querySelectorAll('[data-dialog="migration-guide"] button').find((b) => b.textContent.trim() === 'Next').click();
    await waitFor(() => /Step 2 of 3/.test(mm.host.textContent), { label: 'migration guide step 2' });
    assert.match(mm.host.textContent, /Step 2 of 3/);
    mm.host.querySelectorAll('[data-dialog="migration-guide"] button').find((b) => b.getAttribute('aria-label') === 'Close migration guide').click();
    await waitFor(() => !mm.host.querySelector('[data-dialog="migration-guide"]'), { label: 'migration guide closed' });
    assert.equal(Boolean(mm.host.querySelector('[data-dialog="migration-guide"]')), false);
  } finally { mm.unmount(); }
});

test('CloudTransferDialog re-previews quality/local changes, fences out-of-order replies, keeps switch-back on all-reuse ALAC, preserves playlist draft, and Retry uses latest options', async (t) => {
  const previewBodies = [];
  const pAlacTemp = Promise.withResolvers();
  let failNextAacKeep = true;

  t.mock.method(globalThis, 'fetch', (url, init) => {
    const u = String(url);
    if (u.endsWith('/api/v1/cloud-library/transfers/preview')) {
      const body = JSON.parse(init.body);
      previewBodies.push(body);
      if (body.quality === 'lossless_alac' && body.local_copy === 'temp_only') {
        return pAlacTemp.promise;
      }
      if (body.quality === 'lossless_alac' && body.local_copy === 'keep_local') {
        return Promise.resolve(jsonRes({
          account_id: body.account_id,
          source_account_id: 'acc-cn',
          source_storefront: 'cn',
          target_storefront: 'jp',
          quality: body.quality,
          local_copy: body.local_copy,
          summary: { total: 2, catalog_add: 0, upload: 0, reuse_existing: 2, unavailable: 0 },
        }));
      }
      if (body.quality === 'strict_aac' && body.local_copy === 'keep_local' && failNextAacKeep) {
        failNextAacKeep = false;
        return Promise.resolve(jsonRes({ error: { code: 'preview_failed', message: 'Transient preview boom' } }, 500));
      }
      return Promise.resolve(jsonRes({
        account_id: body.account_id,
        source_account_id: 'acc-cn',
        source_storefront: 'cn',
        target_storefront: 'jp',
        quality: body.quality,
        local_copy: body.local_copy,
        summary: { total: 2, catalog_add: 0, upload: 2, reuse_existing: 0, unavailable: 0 },
      }));
    }
    return Promise.resolve(jsonRes({ ok: true }));
  });

  const accounts = [
    { id: 'acc-jp', name: 'jp@example.com', region: 'jp', state: 'active', enabled: true },
    { id: 'acc-us', name: 'us@example.com', region: 'us', state: 'active', enabled: true },
  ];
  const source = {
    url: 'https://music.apple.com/cn/playlist/mix/pl.u-1',
    title: 'CN Mix',
    artist: 'Curator',
    kind: 'playlists',
    storefront: 'cn',
    accountId: 'acc-cn',
  };
  const m = mount(html`<${CloudTransferDialog} accounts=${accounts} source=${source} onClose=${() => {}} />`);
  try {
    const findPlaylistInput = () => m.host.querySelectorAll('input').find((el) => el.getAttribute('aria-label') === 'New playlist name (optional)');
    const plInput = await waitFor(() => previewBodies.length === 1 && findPlaylistInput(), { label: 'initial transfer preview ready' });
    assert.equal(previewBodies.length, 1);
    assert.equal(previewBodies[0].quality, 'strict_aac');
    assert.equal(previewBodies[0].local_copy, 'temp_only');

    // Type playlist draft before toggling quality/localCopy.
    assert.equal(Boolean(plInput), true);
    plInput.value = 'My JP Mix';
    plInput.fire('input');
    await flush();

    // Toggle to ALAC (stays in flight), then immediately to Keep in library (resolves all reuse_existing).
    const findSegBtn = (label) => m.host.querySelectorAll('.seg-btn').find((b) => b.textContent.trim() === label);
    findSegBtn('ALAC').click();
    await waitFor(() => previewBodies.length === 2, { label: 'ALAC preview sent' });
    assert.equal(previewBodies.length, 2, 'switching to ALAC must trigger a new preview');
    assert.equal(previewBodies[1].quality, 'lossless_alac');
    // Submit must be disabled while re-preview is in flight, and upload controls stay mounted.
    assert.equal(m.host.querySelectorAll('.apple-bulk-foot button')[1].disabled, true);
    assert.equal(Boolean(findSegBtn('Keep in library')), true, 'upload controls must stay mounted while checking');

    findSegBtn('Keep in library').click();
    await waitFor(
      () => previewBodies.length === 3 && /already uploaded/i.test(m.host.querySelector('.cloud-verdict')?.textContent || ''),
      { label: 'ALAC+keep_local all-reuse verdict rendered' },
    );
    assert.equal(previewBodies.length, 3, 'switching LocalCopy must trigger a new preview');
    assert.equal(previewBodies[2].quality, 'lossless_alac');
    assert.equal(previewBodies[2].local_copy, 'keep_local');

    // ALAC+keep_local returned reuse_existing=2 -> submit disabled, verdict says already uploaded,
    // AND AAC 256 button MUST remain visible so the user can switch back!
    assert.match(m.host.querySelector('.cloud-verdict')?.textContent || '', /already uploaded/i);
    assert.equal(m.host.querySelectorAll('.apple-bulk-foot button')[1].disabled, true);
    assert.equal(Boolean(findSegBtn('AAC 256')), true, 'must keep quality toggle visible when all tracks are reuse_existing');

    // Late out-of-order ALAC+temp_only reply (upload: 2) must be discarded.
    pAlacTemp.resolve(jsonRes({
      account_id: 'acc-jp',
      source_account_id: 'acc-cn',
      source_storefront: 'cn',
      target_storefront: 'jp',
      quality: 'lossless_alac',
      local_copy: 'temp_only',
      summary: { total: 2, catalog_add: 0, upload: 2, reuse_existing: 0, unavailable: 0 },
    }));
    await flush();
    assert.match(m.host.querySelector('.cloud-verdict')?.textContent || '', /already uploaded/i, 'stale preview must not overwrite newer all-reuse verdict');
    assert.equal(m.host.querySelectorAll('.apple-bulk-foot button')[1].disabled, true, 'stale preview must not re-enable submit');

    // Switch back to AAC 256 -> fails once -> click Retry -> Retry MUST send latest (strict_aac + keep_local).
    findSegBtn('AAC 256').click();
    const retryBtn = await waitFor(
      () => previewBodies.length === 4 && /Transient preview boom/.test(m.host.textContent) && m.host.querySelectorAll('button').find((b) => b.textContent.trim() === 'Retry'),
      { label: 'transient preview failure rendered' },
    );
    assert.equal(previewBodies.length, 4);
    assert.match(m.host.textContent, /Transient preview boom/);
    assert.equal(Boolean(retryBtn), true);
    retryBtn.click();
    await waitFor(
      () => previewBodies.length === 5 && m.host.querySelectorAll('.apple-bulk-foot button')[1]?.disabled === false,
      { label: 'retry preview succeeded' },
    );
    assert.equal(previewBodies.length, 5);
    assert.equal(previewBodies[4].quality, 'strict_aac');
    assert.equal(previewBodies[4].local_copy, 'keep_local', 'Retry must send latest local_copy, not stale closure');
    assert.equal(m.host.querySelectorAll('.apple-bulk-foot button')[1].disabled, false);

    // Playlist draft survived all preview transitions intact.
    const plAfter = findPlaylistInput();
    assert.equal(plAfter?.value, 'My JP Mix');
  } finally {
    pAlacTemp.resolve(jsonRes({ summary: { total: 0 } }));
    m.unmount();
  }
});

test('CloudTransferDialog locks target/options & blocks duplicate submit in flight, and closes with no eligible accounts', async (t) => {
  const previewBodies = [];
  const submitBodies = [];
  const pendingSubmit = Promise.withResolvers();

  t.mock.method(globalThis, 'fetch', (url, init) => {
    const u = String(url);
    if (u.endsWith('/api/v1/cloud-library/transfers/preview')) {
      const body = JSON.parse(init.body);
      previewBodies.push(body);
      return Promise.resolve(jsonRes({
        account_id: body.account_id,
        source_account_id: 'acc-cn',
        source_storefront: 'cn',
        target_storefront: body.account_id === 'acc-us' ? 'us' : 'jp',
        quality: body.quality,
        local_copy: body.local_copy,
        summary: { total: 2, catalog_add: 0, upload: 2, reuse_existing: 0, unavailable: 0 },
      }));
    }
    if (u.endsWith('/api/v1/cloud-library/transfers')) {
      submitBodies.push(JSON.parse(init.body));
      return pendingSubmit.promise;
    }
    return Promise.resolve(jsonRes({ ok: true }));
  });

  const accounts = [
    { id: 'acc-jp', name: 'jp@example.com', region: 'jp', state: 'active', enabled: true },
    { id: 'acc-us', name: 'us@example.com', region: 'us', state: 'active', enabled: true },
  ];
  const source = {
    url: 'https://music.apple.com/cn/album/x/1',
    title: 'CN Album',
    artist: 'Artist',
    kind: 'albums',
    storefront: 'cn',
    accountId: 'acc-cn',
  };
  let closed = 0;
  const m = mount(html`<${CloudTransferDialog} accounts=${accounts} source=${source} onClose=${() => { closed++; }} />`);
  try {
    const submitBtn = await waitFor(() => {
      const btn = m.host.querySelectorAll('.apple-bulk-foot button')[1];
      return btn && !btn.disabled ? btn : null;
    }, { label: 'transfer submit enabled' });
    assert.equal(submitBtn.disabled, false);

    // Same-tick double click must only send ONE transfer submit.
    submitBtn.click();
    submitBtn.click();
    await waitFor(() => submitBodies.length === 1 && m.host.querySelector('select')?.disabled === true, { label: 'transfer submit in flight' });
    await flush();
    assert.equal(submitBodies.length, 1, 'duplicate submit during in-flight transfer must be blocked');
    assert.equal(submitBodies[0].account_id, 'acc-jp');

    // Attempting to switch target account or quality while submitting must be ignored.
    const sel = m.host.querySelector('select');
    assert.equal(sel.disabled, true);
    sel.value = 'acc-us';
    sel.fire('change');
    const alacBtn = m.host.querySelectorAll('.seg-btn').find((b) => b.textContent.trim() === 'ALAC');
    alacBtn.click();
    await flush();
    assert.equal(previewBodies.length, 1, 'target/option changes while submitting must not fire preview');
    assert.equal(submitBodies.length, 1);

    pendingSubmit.resolve(jsonRes({ id: 'tr-1' }));
    await waitFor(() => closed === 1, { label: 'transfer dialog closed' });
    assert.equal(closed, 1);
  } finally {
    pendingSubmit.resolve(jsonRes({ id: 'tr-1' }));
    m.unmount();
  }

  // Remote / no eligible accounts: dialog immediately closes and never previews.
  const beforePreviews = previewBodies.length;
  let remoteClosed = 0;
  const mEmpty = mount(html`<${CloudTransferDialog} accounts=${[]} source=${source} onClose=${() => { remoteClosed++; }} />`);
  try {
    await waitFor(() => remoteClosed === 1, { label: 'empty transfer dialog closed' });
    await flush();
    assert.equal(remoteClosed, 1);
    assert.equal(previewBodies.length, beforePreviews);
    assert.equal(Boolean(mEmpty.host.querySelector('[data-dialog="cloud-transfer"]')), false);
  } finally { mEmpty.unmount(); }
});

test('useResults reconciles restored pending song rows on mount instead of sticking in Adding', async (t) => {
  const SONG_URL = 'https://music.apple.com/us/song/patient-zero/6814997425';
  const stored = JSON.stringify({
    rows: [{
      url: SONG_URL,
      view: { status: 'pending', code: '', role: 'neutral', icon: 'clock', label: 'Adding', message: '', detail: '', retry: false },
      job: null,
      deleted: false,
      preview: { title: 'Patient Zero', artist_name: 'Artist' },
      pending: { kind: 'song', catalogId: '6814997425', albumId: '6814997249', songId: '6814997425', submittedAt: '2026-12-26T10:00:00Z' },
    }],
    overrides: {},
  });
  const store = new Map([['amdl.console.download.results', stored]]);
  const prevStorage = globalThis.window.sessionStorage;
  globalThis.window.sessionStorage = {
    getItem: (k) => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => store.set(k, String(v)),
    removeItem: (k) => store.delete(k),
  };
  t.after(() => { globalThis.window.sessionStorage = prevStorage; });

  t.mock.method(globalThis, 'fetch', async (url) => {
    const u = new URL(url, 'http://local');
    if (u.pathname === '/api/v1/library/pending') return jsonRes({ items: [] });
    if (u.pathname === '/api/v1/downloads/job_reconciled') {
      return jsonRes({
        job: {
          id: 'job_reconciled',
          type: 'album',
          status: 'completed',
          title: 'Resolved Album',
          created_at: '2026-12-26T10:00:01Z',
          updated_at: '2026-12-26T10:00:05Z',
          resource: { kind: 'album', id: '6814997249' },
        },
        items: [{ song_id: '6814997425' }],
      });
    }
    if (u.pathname === '/api/v1/downloads') {
      return jsonRes({
        downloads: [{
          id: 'job_reconciled',
          type: 'album',
          status: 'completed',
          title: 'Resolved Album',
          created_at: '2026-12-26T10:00:01Z',
          updated_at: '2026-12-26T10:00:05Z',
          resource: { kind: 'album', id: '6814997249' },
        }],
      });
    }
    return jsonRes({ error: { code: 'not_found', message: 'missing' } }, 404);
  });

  function Harness() {
    const [results] = useResults();
    if (!results.rows.length) return html`<div class="empty-results">empty</div>`;
    return html`<${ResultsCard} rows=${results.rows} params=${{}} busy=${new Set()} onRetry=${() => {}} onClear=${() => {}} />`;
  }

  const m = mount(html`<${Harness} />`);
  try {
    await waitFor(() => m.host.textContent.includes('Resolved Album'), { label: 'restored pending row promoted to resolved job' });
    assert.equal(m.host.textContent.includes('Adding'), false, 'reconciled row must not remain stuck in Adding');
    assert.equal(m.host.querySelector('.new-result')?.getAttribute('data-status'), 'accepted');
  } finally {
    m.unmount();
  }
});

test('R1/R2/R3: useResults protects new submits from stale mount reconciliation, survives truncated 200 responses, and isolates same-album songs', async (t) => {
  const SONG_A = 'https://music.apple.com/us/album/rec/6814997249?i=6814997425';
  const SONG_B = 'https://music.apple.com/us/album/rec/6814997249?i=6814997499';
  const mountPending = Promise.withResolvers();
  let pendingCall = 0;
  let truncatedMode = false;
  let songADone = false;

  t.mock.method(globalThis, 'fetch', async (url) => {
    const u = new URL(url, 'http://local');
    if (u.pathname === '/api/v1/library/pending') {
      pendingCall++;
      if (pendingCall === 1) return mountPending.promise;
      if (truncatedMode) {
        return {
          ok: true,
          status: 200,
          text: async () => {
            throw new TypeError('connection dropped mid-body');
          },
        };
      }
      return jsonRes({ items: [] });
    }
    if (u.pathname === '/api/v1/downloads') {
      return jsonRes({
        downloads: [{
          id: 'job_other_track',
          type: 'album',
          status: 'running',
          title: 'Other Track Job',
          created_at: '2026-12-26T10:00:01Z',
          updated_at: '2026-12-26T10:00:02Z',
          resource: { kind: 'album', id: '6814997249' },
        }],
      });
    }
    if (u.pathname === '/api/v1/downloads/job_other_track') {
      return jsonRes({
        job: { id: 'job_other_track', type: 'album', status: 'running', resource: { kind: 'album', id: '6814997249' } },
        items: [{ song_id: '6814997499' }],
      });
    }
    if (u.pathname === '/api/v1/library/albums/6814997249') {
      return jsonRes({
        kind: 'album',
        id: '6814997249',
        state: 'partial',
        wanted_all: false,
        tracks: [
          { song_id: '6814997499', wanted: true, availability: 'available', files: [{ slot: 'main', audio_state: 'done' }] },
          { song_id: '6814997425', wanted: true, availability: 'available', files: [{ slot: 'main', audio_state: songADone ? 'done' : 'pending' }] },
        ],
      });
    }
    return jsonRes({ error: { code: 'not_found', message: 'missing' } }, 404);
  });

  let apiSetResults = null;
  let latestRows = [];
  function Harness() {
    const [results, setResults] = useResults();
    apiSetResults = setResults;
    latestRows = results.rows;
    return html`<${ResultsCard} rows=${results.rows} params=${{}} busy=${new Set()} onRetry=${() => {}} onClear=${() => {}} />`;
  }

  // Seed initial restored pending row A before mount via module cache update on first render.
  const m = mount(html`<${Harness} />`);
  try {
    // Prepare restored pending row A, unmount, then remount to exercise mount reconciliation.
    apiSetResults({ rows: resultRows([{ url: SONG_A, result: { url: SONG_A, status: 'pending' } }], () => null, '', Date.parse('2026-12-26T10:00:00Z')), overrides: {} });
    await flush();
    m.unmount();

    // Remount with pending row A restored: mount reconciliation starts and blocks on mountPending.
    pendingCall = 0;
    const m2 = mount(html`<${Harness} />`);
    t.after(() => m2.unmount());
    await waitFor(() => pendingCall === 1, { label: 'mount reconciliation started' });

    // R1: Submit SONG_B while stale mount reconciliation for SONG_A is still in flight.
    const rowB = resultRows([{ url: SONG_B, result: { url: SONG_B, status: 'pending' } }], () => null, '', Date.parse('2026-12-26T10:00:02Z'));
    apiSetResults((cur) => ({ ...cur, rows: [...cur.rows, ...rowB] }));
    await flush();

    // R2: Enable truncated 200 body for any subsequent poll before resolving the stale mount response.
    truncatedMode = true;
    mountPending.resolve(jsonRes({ items: [] }));
    await flush(6);

    // SONG_B must NOT be deleted by stale mount reconciliation; SONG_A stays pending (not bound to job_other_track!).
    assert.equal(latestRows.some((r) => r.url === SONG_B && r.view.status === 'pending'), true, 'R1: new row B survives stale mount response');
    const curA = latestRows.find((r) => r.url === SONG_A);
    assert.ok(curA, 'R3: song A remains tracked while wanted/pending in RecordDetail');
    assert.equal(curA.job, null, 'R3: song A must not bind to same-album job for song B');
    assert.equal(curA.view.status, 'pending');

    // R2 + R3: Trigger epoch reconnect while /library/pending returns a truncated 200 body -> rows must survive.
    m2.draw(html`<${Harness} />`, { epoch: 1 });
    await flush(6);
    assert.equal(latestRows.length, 2, 'R2: interrupted 200 body must never delete or falsely settle pending rows');

    // R3: Once /library/pending recovers and RecordDetail marks SONG_A audio_state='done', SONG_A settles as already_downloaded.
    truncatedMode = false;
    songADone = true;
    m2.draw(html`<${Harness} />`, { epoch: 2 });
    await waitFor(() => latestRows.find((r) => r.url === SONG_A)?.view.status === 'already_downloaded', {
      label: 'R3: song A settled from OpenAPI RecordDetail track audio_state',
    });
    assert.equal(latestRows.find((r) => r.url === SONG_A).view.status, 'already_downloaded');
  } finally {
    mountPending.resolve(jsonRes({ items: [] }));
    apiSetResults?.({ rows: [], overrides: {} });
  }
});

test('R4: useFeed aborts and fences delayed initial boot snapshot across offline -> online without leaking duplicate SSE streams', async (t) => {
  const winListeners = new Map();
  const prevAdd = globalThis.window.addEventListener;
  const prevRemove = globalThis.window.removeEventListener;
  const prevNav = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  let onlineFlag = true;
  Object.defineProperty(globalThis, 'navigator', {
    configurable: true,
    get: () => ({ onLine: onlineFlag }),
  });
  globalThis.window.addEventListener = (type, fn) => {
    const list = winListeners.get(type) || [];
    if (!list.includes(fn)) list.push(fn);
    winListeners.set(type, list);
  };
  globalThis.window.removeEventListener = (type, fn) => {
    const list = winListeners.get(type);
    if (list) {
      const i = list.indexOf(fn);
      if (i >= 0) list.splice(i, 1);
    }
  };
  const fireWin = (type) => {
    for (const fn of [...(winListeners.get(type) || [])]) fn();
  };
  t.after(() => {
    globalThis.window.addEventListener = prevAdd;
    globalThis.window.removeEventListener = prevRemove;
    if (prevNav) Object.defineProperty(globalThis, 'navigator', prevNav);
    else delete globalThis.navigator;
  });

  const bootDeferreds = [];
  const bootSignals = [];
  const sseStreams = [];

  t.mock.method(globalThis, 'fetch', (url, init = {}) => {
    const u = new URL(url, 'http://local');
    if (u.pathname === '/api/v1/downloads') {
      const d = Promise.withResolvers();
      bootDeferreds.push(d);
      bootSignals.push(init.signal);
      return d.promise;
    }
    if (u.pathname === '/api/v1/downloads/events') {
      let ctrl;
      const body = new ReadableStream({ start(c) { ctrl = c; } });
      const rec = { aborted: false, signal: init.signal };
      init.signal?.addEventListener('abort', () => {
        rec.aborted = true;
        try { ctrl.error(new DOMException('aborted', 'AbortError')); } catch {}
      });
      sseStreams.push(rec);
      return Promise.resolve(new Response(body, { status: 200, headers: { 'content-type': 'text/event-stream' } }));
    }
    return Promise.resolve(jsonRes({}));
  });

  let feedState = null;
  function FeedHarness() {
    feedState = useFeed({ toast() {}, route: { page: 'overview' } });
    return html`<div class="feed-state">${feedState.conn.state}</div>`;
  }

  const m = mount(html`<${FeedHarness} />`);
  try {
    await waitFor(() => bootDeferreds.length === 1, { label: 'first boot snapshot in flight' });

    // Trigger offline -> online while the first initial snapshot is still pending.
    onlineFlag = false;
    fireWin('offline');
    await flush();
    assert.equal(bootSignals[0].aborted, true, 'offline aborts in-flight initial boot snapshot');
    assert.equal(feedState.conn.state, 'offline');

    onlineFlag = true;
    fireWin('online');
    await waitFor(() => bootDeferreds.length === 2, { label: 'second boot snapshot started on online' });

    // Even if the superseded first snapshot resolves (ignoring AbortSignal), bootGen must discard it.
    bootDeferreds[0].resolve(jsonRes({ downloads: [], status_counts: { total: 0 }, event_cursor: 1 }));
    bootDeferreds[1].resolve(jsonRes({ downloads: [], status_counts: { total: 0 }, event_cursor: 2 }));
    await waitFor(() => feedState.conn.state === 'live', { label: 'feed live after online recovery' });
    await flush(6);

    assert.equal(sseStreams.length, 1, 'exactly one StreamClient / SSE connection must be opened');
    assert.equal(sseStreams[0].aborted, false);
  } finally {
    for (const d of bootDeferreds) d.resolve(jsonRes({ downloads: [], status_counts: {}, event_cursor: 0 }));
    m.unmount();
  }
  assert.equal(sseStreams[0]?.aborted, true, 'unmount stops the active StreamClient');
});

test('R2/R3 (#3/#4/#6): bare song covers >6 album candidates across passes, prefers fresher job detail, and rejects malformed RecordDetail', async (t) => {
  const BARE_SONG = 'https://music.apple.com/us/song/deep-cut/7770007';
  const KNOWN_ALBUM_SONG = 'https://music.apple.com/us/album/rec/8880001?i=8880002';
  const submittedMs = Date.parse('2026-12-26T10:00:00Z');
  const sevenAlbumJobs = Array.from({ length: 7 }, (_, i) => ({
    id: `alb_job_${i + 1}`,
    type: 'album',
    status: 'queued',
    title: `Album ${i + 1}`,
    created_at: '2026-12-26T10:00:01Z',
    updated_at: '2026-12-26T10:00:01Z',
  }));
  const inspected = [];
  let badRecordPayload = {};

  t.mock.method(globalThis, 'fetch', async (url) => {
    const u = new URL(url, 'http://local');
    if (u.pathname === '/api/v1/library/pending') return jsonRes({ items: [] });
    if (u.pathname === '/api/v1/downloads') return jsonRes({ downloads: sevenAlbumJobs });
    if (u.pathname.startsWith('/api/v1/downloads/alb_job_')) {
      const id = u.pathname.split('/').pop();
      inspected.push(id);
      if (id === 'alb_job_7') {
        // #4: Detail endpoint carries fresher terminal status (`completed`) + adam_id match.
        return jsonRes({
          job: {
            id: 'alb_job_7',
            type: 'album',
            status: 'completed',
            title: 'Album 7',
            created_at: '2026-12-26T10:00:01Z',
            updated_at: '2026-12-26T10:00:09Z',
          },
          items: [{ adam_id: '7770007' }],
        });
      }
      return jsonRes({
        job: sevenAlbumJobs.find((j) => j.id === id),
        items: [{ song_id: `other_${id}` }],
      });
    }
    if (u.pathname === '/api/v1/library/albums/8880001') {
      return jsonRes(badRecordPayload);
    }
    return jsonRes({ error: { code: 'not_found', message: 'missing' } }, 404);
  });

  let setRes = null;
  let latest = [];
  function Harness() {
    const [results, setResults] = useResults();
    setRes = setResults;
    latest = results.rows;
    return html`<${ResultsCard} rows=${results.rows} params=${{}} busy=${new Set()} onRetry=${() => {}} onClear=${() => {}} />`;
  }

  const m = mount(html`<${Harness} />`);
  try {
    // Seed bare song pending row (no albumId) + known-album song whose RecordDetail returns malformed {}.
    setRes({
      rows: [
        ...resultRows([{ url: BARE_SONG, result: { url: BARE_SONG, status: 'pending' } }], () => null, '', submittedMs),
        ...resultRows([{ url: KNOWN_ALBUM_SONG, result: { url: KNOWN_ALBUM_SONG, status: 'pending' } }], () => null, '', submittedMs),
      ],
      overrides: {},
    });
    await flush();

    // Pass 1 (epoch 1) inspects first 6 candidates (alb_job_1..6); #6 malformed {} keeps KNOWN_ALBUM_SONG pending.
    m.draw(html`<${Harness} />`, { epoch: 1 });
    await waitFor(() => inspected.length >= 6, { label: 'first 6 bare album candidates inspected' });
    await flush(4);
    assert.equal(latest.find((r) => r.url === KNOWN_ALBUM_SONG)?.view.status, 'pending', '#6: empty {} RecordDetail must not prune or settle pending row');

    // Also test array [] payload on RecordDetail -> still rejected as invalid.
    badRecordPayload = [];
    // Pass 2 (poll or reconnect) rotates/skips already-cached jobs and reaches alb_job_7!
    // Trigger immediate poll via feedTouchesPendingCandidate without clearing checkedJobs cache.
    const bareRow = () => latest.find((r) => r.url === BARE_SONG);
    // Let the real 800ms initial poll run OR wait up to 3.5s for the 2nd poll pass to inspect alb_job_7.
    await waitFor(() => bareRow()?.job?.id === 'alb_job_7', { timeoutMs: 4000, label: '#3: 7th candidate album inspected and matched' });

    // #4: Promoted job MUST retain the fresher `completed` status from GET /downloads/alb_job_7, not stale `queued`.
    assert.equal(bareRow().job.status, 'completed', '#4: fresher job state from GET /downloads/:id must replace stale list status');
    assert.equal(latest.find((r) => r.url === KNOWN_ALBUM_SONG)?.view.status, 'pending', '#6: array [] RecordDetail must keep pending row intact');
  } finally {
    setRes?.({ rows: [], overrides: {} });
    m.unmount();
  }
});

test('Round-3 (#2/#3): terminal empty items:[] candidates are cached without starving #8, and tracks:[null] preserves pending rows', async (t) => {
  const BARE_SONG = 'https://music.apple.com/us/song/after-cancelled/9990008';
  const BAD_TRACKS_SONG = 'https://music.apple.com/us/album/bad-tracks/9990001?i=9990002';
  const submittedMs = Date.parse('2026-12-26T10:00:00Z');
  const downloads = [
    ...Array.from({ length: 7 }, (_, i) => ({
      id: `alb_cancel_${i + 1}`,
      type: 'album',
      status: 'cancelled',
      title: `Cancelled ${i + 1}`,
      created_at: '2026-12-26T10:00:01Z',
      updated_at: '2026-12-26T10:00:02Z',
    })),
    {
      id: 'alb_hit_8',
      type: 'album',
      status: 'completed',
      title: 'Album Hit 8',
      created_at: '2026-12-26T10:00:01Z',
      updated_at: '2026-12-26T10:00:03Z',
    },
  ];
  const inspectCounts = new Map();

  t.mock.method(globalThis, 'fetch', async (url) => {
    const u = new URL(url, 'http://local');
    if (u.pathname === '/api/v1/library/pending') return jsonRes({ items: [] });
    if (u.pathname === '/api/v1/downloads') return jsonRes({ downloads });
    if (u.pathname.startsWith('/api/v1/downloads/alb_')) {
      const id = u.pathname.split('/').pop();
      inspectCounts.set(id, (inspectCounts.get(id) || 0) + 1);
      if (id === 'alb_hit_8') {
        return jsonRes({ job: downloads[7], items: [{ song_id: '9990008' }] });
      }
      return jsonRes({ job: downloads.find((d) => d.id === id), items: [] });
    }
    if (u.pathname === '/api/v1/library/albums/9990001') {
      // Round-3 #3: tracks contains null element -> invalid RecordDetail, must NOT prune/settle pending.
      return jsonRes({ id: '9990001', state: 'complete', tracks: [null] });
    }
    return jsonRes({ error: { code: 'not_found', message: 'missing' } }, 404);
  });

  let setRes = null;
  let latest = [];
  function Harness() {
    const [results, setResults] = useResults();
    setRes = setResults;
    latest = results.rows;
    return html`<${ResultsCard} rows=${results.rows} params=${{}} busy=${new Set()} onRetry=${() => {}} onClear=${() => {}} />`;
  }

  const m = mount(html`<${Harness} />`);
  try {
    setRes({
      rows: [
        ...resultRows([{ url: BARE_SONG, result: { url: BARE_SONG, status: 'pending' } }], () => null, '', submittedMs),
        ...resultRows([{ url: BAD_TRACKS_SONG, result: { url: BAD_TRACKS_SONG, status: 'pending' } }], () => null, '', submittedMs),
      ],
      overrides: {},
    });
    await flush();

    // Poll pass 1 inspects alb_cancel_1..6 (caching terminal empty items:[]); pass 2 inspects alb_cancel_7 + alb_hit_8.
    await waitFor(() => latest.find((r) => r.url === BARE_SONG)?.job?.id === 'alb_hit_8', {
      timeoutMs: 5000,
      label: 'Round-3 #2: bare song reached 8th album past 7 cancelled empty jobs',
    });
    for (let i = 1; i <= 6; i++) {
      assert.equal(inspectCounts.get(`alb_cancel_${i}`), 1, `cancelled empty alb_cancel_${i} must be cached and not re-fetched`);
    }
    assert.equal(latest.find((r) => r.url === BAD_TRACKS_SONG)?.view.status, 'pending', 'Round-3 #3: tracks:[null] must keep pending row intact');
  } finally {
    setRes?.({ rows: [], overrides: {} });
    m.unmount();
  }
});

test('Round-3 (#5): useFeed fences stale Health probe failures so they cannot flip a newly recovered live stream offline', async (t) => {
  const winListeners = new Map();
  const prevAdd = globalThis.window.addEventListener;
  const prevRemove = globalThis.window.removeEventListener;
  const prevNav = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  let onlineFlag = true;
  Object.defineProperty(globalThis, 'navigator', {
    configurable: true,
    get: () => ({ onLine: onlineFlag }),
  });
  globalThis.window.addEventListener = (type, fn) => {
    const list = winListeners.get(type) || [];
    if (!list.includes(fn)) list.push(fn);
    winListeners.set(type, list);
  };
  globalThis.window.removeEventListener = (type, fn) => {
    const list = winListeners.get(type);
    if (list) {
      const i = list.indexOf(fn);
      if (i >= 0) list.splice(i, 1);
    }
  };
  const fireWin = (type) => {
    for (const fn of [...(winListeners.get(type) || [])]) fn();
  };
  t.after(() => {
    globalThis.window.addEventListener = prevAdd;
    globalThis.window.removeEventListener = prevRemove;
    if (prevNav) Object.defineProperty(globalThis, 'navigator', prevNav);
    else delete globalThis.navigator;
  });

  const staleHealth = Promise.withResolvers();
  let healthCalls = 0;
  const sseStreams = [];

  t.mock.method(globalThis, 'fetch', (url, init = {}) => {
    const u = new URL(url, 'http://local');
    if (u.pathname === '/api/v1/downloads') {
      return Promise.resolve(jsonRes({ downloads: [], status_counts: { total: 0 }, event_cursor: 1 }));
    }
    if (u.pathname === '/api/v1/downloads/events') {
      let ctrl;
      const body = new ReadableStream({ start(c) { ctrl = c; } });
      const rec = { aborted: false };
      init.signal?.addEventListener('abort', () => {
        rec.aborted = true;
        try { ctrl.error(new DOMException('aborted', 'AbortError')); } catch {}
      });
      sseStreams.push(rec);
      return Promise.resolve(new Response(body, { status: 200, headers: { 'content-type': 'text/event-stream' } }));
    }
    if (u.pathname === '/api/v1/system') {
      return Promise.reject(new TypeError('transient api drop'));
    }
    if (u.pathname === '/api/v1/health') {
      healthCalls++;
      return staleHealth.promise;
    }
    return Promise.resolve(jsonRes({}));
  });

  let feedState = null;
  function FeedHarness() {
    feedState = useFeed({ toast() {}, route: { page: 'overview' } });
    return html`<div class="feed-state">${feedState.conn.state}</div>`;
  }

  const m = mount(html`<${FeedHarness} />`);
  try {
    await waitFor(() => feedState.conn.state === 'live', { label: 'initial feed live' });

    // Trigger an API transport error to launch a slow Health probe.
    await assert.rejects(() => getSystem());
    await waitFor(() => healthCalls === 1, { label: 'health probe started' });

    // Meanwhile the browser drops offline and reconnects live on a fresh SSE stream.
    onlineFlag = false;
    fireWin('offline');
    await waitFor(() => feedState.conn.state === 'offline', { label: 'feed went offline' });
    onlineFlag = true;
    fireWin('online');
    await waitFor(() => feedState.conn.state === 'live' && sseStreams.length === 2, { label: 'feed recovered live on stream 2' });

    // Now the stale Health probe from BEFORE reconnect rejects with network error.
    staleHealth.reject(new TypeError('stale health timeout'));
    await flush(6);

    assert.equal(feedState.conn.state, 'live', 'Round-3 #5: stale Health probe failure must not flip live feed offline');
    assert.equal(sseStreams[1].aborted, false, 'Round-3 #5: newly recovered SSE stream must stay open');
  } finally {
    staleHealth.resolve(jsonRes({ status: 'ok' }));
    m.unmount();
  }
});

test('useResults consumes authoritative pending_id status across reload and falls back gracefully on old backends', async (t) => {
  const ARTIST_REMOVED = 'https://music.apple.com/us/artist/removed/1001';
  const ARTIST_FAILED = 'https://music.apple.com/us/artist/failed/1002';
  const LEGACY_SONG = 'https://music.apple.com/us/song/legacy/1003';
  const submittedMs = Date.parse('2026-12-26T10:00:00Z');
  const store = new Map();
  const prevStorage = globalThis.window.sessionStorage;
  globalThis.window.sessionStorage = {
    getItem: (k) => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => store.set(k, String(v)),
    removeItem: (k) => store.delete(k),
  };
  t.after(() => { globalThis.window.sessionStorage = prevStorage; });

  t.mock.method(globalThis, 'fetch', async (url) => {
    const u = new URL(url, 'http://local');
    if (u.pathname === '/api/v1/library/pending/501') {
      return jsonRes({ pending_id: 501, kind: 'artist', catalog_id: '1001', status: 'removed', updated_at: '2026-12-26T10:00:01Z' });
    }
    if (u.pathname === '/api/v1/library/pending/502') {
      return jsonRes({ pending_id: 502, kind: 'artist', catalog_id: '1002', status: 'failed', error: 'artist paused', updated_at: '2026-12-26T10:00:01Z' });
    }
    if (u.pathname === '/api/v1/library/pending/503') {
      // Simulate old backend that only registered DELETE/POST on /library/pending/{id} -> 405 on GET.
      return jsonRes({ error: { code: 'method_not_allowed', message: 'method not allowed' } }, 405);
    }
    if (u.pathname === '/api/v1/library/pending') return jsonRes({ items: [] });
    if (u.pathname === '/api/v1/downloads') return jsonRes({ downloads: [] });
    return jsonRes({ error: { code: 'not_found', message: 'missing' } }, 404);
  });

  let setRes = null;
  let latest = [];
  function Harness() {
    const [results, setResults] = useResults();
    setRes = setResults;
    latest = results.rows;
    return html`<${ResultsCard} rows=${results.rows} params=${{}} busy=${new Set()} onRetry=${() => {}} onClear=${() => {}} />`;
  }

  // Seed pending rows, unmount, and remount (simulating page reload!).
  const m1 = mount(html`<${Harness} />`);
  setRes({
    rows: [
      ...resultRows([{ url: ARTIST_REMOVED, result: { url: ARTIST_REMOVED, status: 'pending', pending_id: 501 } }], () => null, 'all', submittedMs),
      ...resultRows([{ url: ARTIST_FAILED, result: { url: ARTIST_FAILED, status: 'pending', pending_id: 502 } }], () => null, 'all', submittedMs),
      ...resultRows([{ url: LEGACY_SONG, result: { url: LEGACY_SONG, status: 'pending', pending_id: 503 } }], () => null, '', submittedMs),
    ],
    overrides: {},
  });
  await flush();
  m1.unmount();

  const m2 = mount(html`<${Harness} />`);
  try {
    await waitFor(
      () => latest.length === 3 && latest.every((r) => r.view.status !== 'pending'),
      { label: 'all three pending rows settled on mount without being dropped' },
    );
    const rRemoved = latest.find((r) => r.url === ARTIST_REMOVED);
    const rFailed = latest.find((r) => r.url === ARTIST_FAILED);
    const rLegacy = latest.find((r) => r.url === LEGACY_SONG);
    assert.equal(rRemoved.view.status, 'removed');
    assert.equal(rRemoved.view.label, 'Removed');
    assert.equal(rFailed.view.status, 'error');
    assert.equal(rFailed.view.label, 'Failed to add');
    assert.notEqual(rLegacy.view.status, 'accepted', 'old backend 405 disappearance must never infer accepted/Added');
    assert.notEqual(rLegacy.view.label, 'Added');
    assert.doesNotMatch(m2.host.textContent, /Started \d+ download/i);
  } finally {
    setRes?.({ rows: [], overrides: {} });
    m2.unmount();
  }
});

test('useResults coalesces 5 feed bursts across 30 pending songs without fan-out, keeps trailing refresh, and aborts on cancel', async (t) => {
  const submittedMs = Date.parse('2026-12-26T10:00:00Z');
  const songs = Array.from({ length: 30 }, (_, i) => ({
    url: `https://music.apple.com/us/album/rec-${i + 1}/${10000 + i}?i=${20000 + i}`,
    albumId: String(10000 + i),
    songId: String(20000 + i),
  }));

  let feedCb = null;
  let detailStarted = 0;
  let detailActive = 0;
  let detailPeak = 0;
  let abortedCount = 0;
  let pass2Ready = false;
  const pendingDetailGate = [];

  t.mock.method(globalThis, 'fetch', (url, init = {}) => {
    const u = new URL(url, 'http://local');
    if (u.pathname === '/api/v1/library/pending') return Promise.resolve(jsonRes({ items: [] }));
    if (u.pathname === '/api/v1/downloads') return Promise.resolve(jsonRes({ downloads: [] }));
    if (u.pathname.startsWith('/api/v1/library/albums/')) {
      const albumId = u.pathname.split('/').pop();
      const idx = Number(albumId) - 10000;
      detailStarted++;
      detailActive++;
      if (detailActive > detailPeak) detailPeak = detailActive;
      const done = () => { detailActive--; };
      if (init.signal) {
        init.signal.addEventListener('abort', () => { abortedCount++; }, { once: true });
      }
      if (!pass2Ready) {
        const d = Promise.withResolvers();
        pendingDetailGate.push({
          resolve: () => {
            done();
            d.resolve(jsonRes({
              kind: 'album',
              id: albumId,
              state: 'partial',
              wanted_all: false,
              tracks: [{ song_id: String(20000 + idx), wanted: true, availability: 'available', files: [{ slot: 'main', audio_state: 'pending' }] }],
            }));
          },
          abort: () => {
            done();
            d.reject(new DOMException('aborted', 'AbortError'));
          },
          signal: init.signal,
        });
        init.signal?.addEventListener('abort', () => {
          const item = pendingDetailGate.find((x) => x.signal === init.signal);
          item?.abort();
        }, { once: true });
        return d.promise;
      }
      done();
      return Promise.resolve(jsonRes({
        kind: 'album',
        id: albumId,
        state: 'partial',
        wanted_all: false,
        tracks: [{ song_id: String(20000 + idx), wanted: true, availability: 'available', files: [{ slot: 'main', audio_state: 'done' }] }],
      }));
    }
    return Promise.resolve(jsonRes({ error: { code: 'not_found', message: 'missing' } }, 404));
  });

  let setRes = null;
  let latest = [];
  function Harness() {
    const [results, setResults] = useResults();
    setRes = setResults;
    latest = results.rows;
    return html`<${ResultsCard} rows=${results.rows} params=${{}} busy=${new Set()} onRetry=${() => {}} onClear=${() => {}} />`;
  }

  const m = mount(html`<${Harness} />`, {
    subscribeFeed: (cb) => {
      feedCb = cb;
      return () => { feedCb = null; };
    },
  });
  try {
    setRes({
      rows: songs.flatMap((s) => resultRows([{ url: s.url, result: { url: s.url, status: 'pending' } }], () => null, '', submittedMs)),
      overrides: {},
    });
    await flush();

    // Feed burst 1 kicks off Pass 1; detail reads block on pendingDetailGate.
    feedCb([{ type: 'resource_updated', resource_kind: 'album', resource_id: songs[0].albumId }]);
    await waitFor(() => detailStarted > 0, { label: 'pass 1 detail reads started' });

    // Deliver 4 more feed bursts while Pass 1 detail reads are still delayed!
    for (let k = 1; k < 5; k++) {
      feedCb([{ type: 'resource_updated', resource_kind: 'album', resource_id: songs[k].albumId }]);
      await flush(2);
    }

    // Must NOT fan out to 150 concurrent reads; peak concurrency bounded and no duplicate overlapping pass!
    assert.ok(detailPeak <= 8, `peak concurrent detail reads = ${detailPeak}, want <= 8 (not 150)`);
    assert.ok(detailStarted <= 30, `detail reads during pass 1 = ${detailStarted}, want <= 30`);

    // Now mark server ready for the trailing pass and release Pass 1's blocked detail reads.
    pass2Ready = true;
    while (pendingDetailGate.length > 0) {
      const batch = pendingDetailGate.splice(0, pendingDetailGate.length);
      for (const item of batch) item.resolve();
      await flush(2);
    }

    // Trailing pass must run automatically after Pass 1 finishes and settle all 30 songs!
    await waitFor(() => latest.every((r) => r.view.status === 'already_downloaded'), {
      label: 'trailing refresh settled all 30 songs without missing final feed updates',
    });
    // Pass 1 (<=30) + 1 trailing pass (30) = <=60 total, far below 5*30=150!
    assert.ok(detailStarted <= 60, `total detail reads = ${detailStarted}, want <= 60 (1 pass + 1 trailing pass)`);
  } finally {
    setRes?.({ rows: [], overrides: {} });
    m.unmount();
  }

  // Cancellation test: unmount/Clear while detail reads are delayed must abort in-flight requests and stop remaining queue.
  detailStarted = 0;
  abortedCount = 0;
  pass2Ready = false;
  pendingDetailGate.length = 0;
  const mCancel = mount(html`<${Harness} />`, {
    subscribeFeed: (cb) => {
      feedCb = cb;
      return () => { feedCb = null; };
    },
  });
  setRes({
    rows: songs.flatMap((s) => resultRows([{ url: s.url, result: { url: s.url, status: 'pending' } }], () => null, '', submittedMs)),
    overrides: {},
  });
  await flush();
  feedCb([{ type: 'resource_updated', resource_kind: 'album', resource_id: songs[0].albumId }]);
  await waitFor(() => detailStarted > 0, { label: 'cancellation test detail reads started' });
  const startedBeforeCancel = detailStarted;
  setRes({ rows: [], overrides: {} });
  mCancel.unmount();
  await flush(4);
  assert.ok(abortedCount >= 1, `expected in-flight detail reads to be aborted on cancel, got ${abortedCount}`);
  assert.equal(detailStarted, startedBeforeCancel, 'no queued detail reads may launch after cancel');
});

test('useResults replays terminal SSE job updates that arrive while sibling pending job details are still loading', async (t) => {
  const ARTIST_A = 'https://music.apple.com/us/artist/a/601';
  const ARTIST_B = 'https://music.apple.com/us/artist/b/602';
  const submittedMs = Date.parse('2026-12-26T10:00:00Z');
  let feedCb = null;
  let jobADone = false;
  let jobBStarted = false;
  const jobBGate = Promise.withResolvers();

  t.mock.method(globalThis, 'fetch', (url) => {
    const u = new URL(url, 'http://local');
    if (u.pathname === '/api/v1/library/pending/601') {
      return Promise.resolve(jsonRes({ pending_id: 601, kind: 'artist', catalog_id: '601', status: 'job_created', job_ids: ['job_a'], updated_at: '2026-12-26T10:00:01Z' }));
    }
    if (u.pathname === '/api/v1/library/pending/602') {
      return Promise.resolve(jsonRes({ pending_id: 602, kind: 'artist', catalog_id: '602', status: 'job_created', job_ids: ['job_b'], updated_at: '2026-12-26T10:00:01Z' }));
    }
    if (u.pathname === '/api/v1/downloads/job_a') {
      jobADone = true;
      return Promise.resolve(jsonRes({
        job: { id: 'job_a', type: 'album', status: 'running', title: 'Album A', created_at: '2026-12-26T10:00:01Z', updated_at: '2026-12-26T10:00:01Z' },
        items: [],
      }));
    }
    if (u.pathname === '/api/v1/downloads/job_b') {
      jobBStarted = true;
      return jobBGate.promise;
    }
    return Promise.resolve(jsonRes({ error: { code: 'not_found', message: 'missing' } }, 404));
  });

  let setRes = null;
  let latest = [];
  function Harness() {
    const [results, setResults] = useResults();
    setRes = setResults;
    latest = results.rows;
    return html`<${ResultsCard} rows=${results.rows} params=${{}} busy=${new Set()} onRetry=${() => {}} onClear=${() => {}} />`;
  }

  const m = mount(html`<${Harness} />`, {
    subscribeFeed: (cb) => {
      feedCb = cb;
      return () => { feedCb = null; };
    },
  });
  try {
    setRes({
      rows: [
        ...resultRows([{ url: ARTIST_A, result: { url: ARTIST_A, status: 'pending', pending_id: 601 } }], () => null, 'all', submittedMs),
        ...resultRows([{ url: ARTIST_B, result: { url: ARTIST_B, status: 'pending', pending_id: 602 } }], () => null, 'all', submittedMs),
      ],
      overrides: {},
    });
    await flush();
    // Kick off immediate reconcile via epoch resync.
    m.draw(html`<${Harness} />`, { epoch: 1 });
    await waitFor(() => jobADone && jobBStarted, { label: 'job_a fetched and job_b blocked' });

    // While job_b is still blocked, SSE delivers job_a's newer terminal failed state!
    feedCb([{
      type: 'download_upserted',
      job: { id: 'job_a', type: 'album', status: 'failed', title: 'Album A', created_at: '2026-12-26T10:00:01Z', updated_at: '2026-12-26T10:00:05Z' },
    }]);
    await flush(2);

    // Release job_b -> both rows promote, and job_a MUST reflect failed (not stale running).
    jobBGate.resolve(jsonRes({
      job: { id: 'job_b', type: 'album', status: 'queued', title: 'Album B', created_at: '2026-12-26T10:00:01Z', updated_at: '2026-12-26T10:00:02Z' },
      items: [],
    }));
    await waitFor(() => latest.every((r) => Boolean(r.job)), { label: 'both artist rows promoted to jobs' });

    const rowA = latest.find((r) => r.url === ARTIST_A);
    const rowB = latest.find((r) => r.url === ARTIST_B);
    assert.equal(rowA.job.status, 'failed', 'job_a must reflect terminal failed event pushed while job_b was blocked');
    assert.equal(rowB.job.id, 'job_b');
  } finally {
    jobBGate.resolve(jsonRes({ job: { id: 'job_b', status: 'queued' }, items: [] }));
    setRes?.({ rows: [], overrides: {} });
    m.unmount();
  }
});

test('useResults aborts and discards stale pre-epoch pending responses on epoch resync', async (t) => {
  const ARTIST_URL = 'https://music.apple.com/us/artist/resync/701';
  const submittedMs = Date.parse('2026-12-26T10:00:00Z');
  const oldEpochGate = Promise.withResolvers();
  let calls = 0;
  let oldSignalAborted = false;

  t.mock.method(globalThis, 'fetch', (url, init = {}) => {
    const u = new URL(url, 'http://local');
    if (u.pathname === '/api/v1/library/pending/701') {
      calls++;
      if (calls === 1) {
        init.signal?.addEventListener('abort', () => { oldSignalAborted = true; }, { once: true });
        return oldEpochGate.promise;
      }
      return Promise.resolve(jsonRes({
        pending_id: 701,
        kind: 'artist',
        catalog_id: '701',
        status: 'removed',
        updated_at: '2026-12-26T10:00:05Z',
      }));
    }
    return Promise.resolve(jsonRes({ error: { code: 'not_found', message: 'missing' } }, 404));
  });

  let setRes = null;
  let latest = [];
  function Harness() {
    const [results, setResults] = useResults();
    setRes = setResults;
    latest = results.rows;
    return html`<${ResultsCard} rows=${results.rows} params=${{}} busy=${new Set()} onRetry=${() => {}} onClear=${() => {}} />`;
  }

  // Seed pending row, unmount, and remount so mount triggers epoch-0 reconcile immediately.
  const m1 = mount(html`<${Harness} />`);
  setRes({
    rows: resultRows([{ url: ARTIST_URL, result: { url: ARTIST_URL, status: 'pending', pending_id: 701 } }], () => null, 'all', submittedMs),
    overrides: {},
  });
  await flush();
  m1.unmount();

  const m2 = mount(html`<${Harness} />`, { epoch: 0 });
  try {
    await waitFor(() => calls === 1, { label: 'old epoch pending check started' });

    // Resync epoch while old epoch request is still blocked.
    m2.draw(html`<${Harness} />`, { epoch: 1 });
    await waitFor(() => calls === 2, { label: 'new epoch pending check started' });

    // Release old epoch's stale completed+already_downloaded response (even ignoring AbortSignal).
    oldEpochGate.resolve(jsonRes({
      pending_id: 701,
      kind: 'artist',
      catalog_id: '701',
      status: 'completed',
      already_downloaded: true,
      updated_at: '2026-12-26T10:00:01Z',
    }));

    await waitFor(() => latest.length === 1 && latest[0].view.status !== 'pending', { label: 'row settled from new epoch' });
    assert.equal(oldSignalAborted, true, 'epoch resync must abort in-flight pre-epoch pending request');
    assert.equal(latest[0].view.status, 'removed', 'new epoch removed status must win over stale completed+already_downloaded');
    assert.equal(latest[0].view.label, 'Removed');
  } finally {
    oldEpochGate.resolve(jsonRes({ pending_id: 701, status: 'removed' }));
    setRes?.({ rows: [], overrides: {} });
    m2.unmount();
  }
});
