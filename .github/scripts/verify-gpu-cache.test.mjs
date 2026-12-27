import assert from 'node:assert/strict';
import { execFile, execFileSync, spawn, spawnSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, renameSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';

import {
  computeCommitUiGpuFingerprint,
  readUiGpuVerificationStamps,
  recordUiGpuVerificationStamp,
  UI_GPU_STAMP_FILENAME,
} from './gpu-visual-gate.mjs';
import {
  computeVerifyGpuSnapshot,
  parseGpuBandingResult,
  probeLocalGpuDriverEnv,
  probeLocalToolsEnv,
  readVerifiedGpuCacheEntry,
  resolveVerifyGpuCacheDir,
  VERIFY_GPU_CACHE_SCHEMA,
  writeVerifiedGpuCacheEntry,
} from './verify-gpu-cache.mjs';
import { runVerifyGpu } from './verify-changed.mjs';

const BANDING_SCENE_IDS = [
  'banding-home',
  'banding-settings',
  'banding-modal',
  'banding-light',
  'banding-queue-solid',
  'banding-queue-wall',
  'banding-album-solid',
  'banding-home-solid',
];

function git(cwd, args) {
  return execFileSync('git', args, { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim();
}

function makeBandingOutput(sceneIds = BANDING_SCENE_IDS, { renderer = 'Vulkan (NVIDIA GeForce RTX 5080)', lintIds = sceneIds, lintFailures = 0 } = {}) {
  const lines = [];
  for (const id of sceneIds) {
    lines.push(`preview [OK] ${id.padEnd(22)} | 2560x1600 @2x | 1f @ 60fps | trigger=F0 click=none | ${renderer} | 200ms`);
  }
  for (const id of lintIds) {
    lines.push(`=== motion-lint: ${id} ===`);
    lines.push('motion-lint [PASS] PASS: 1 static frame analyzed, 0 failures, 0 warnings.');
  }
  lines.push(`ui-preview [DONE] total=100ms (build=10ms, capture=80ms, player=0ms, lint=10ms, lint_failures=${lintFailures})`);
  return lines.join('\n') + '\n';
}

function writeBandingArtifacts(outDir, sceneIds = BANDING_SCENE_IDS, { renderer = 'Vulkan (NVIDIA GeForce RTX 5080)', reportStatus = 'PASS' } = {}) {
  mkdirSync(outDir, { recursive: true });
  const scenes = sceneIds.map((id) => ({ id, after: join(outDir, id), triggerFrame: 0, fps: 60 }));
  writeFileSync(join(outDir, 'manifest.json'), JSON.stringify({ scenes }));
  for (const id of sceneIds) {
    const dir = join(outDir, id);
    mkdirSync(join(dir, 'lint-artifacts'), { recursive: true });
    writeFileSync(join(dir, 'meta.json'), JSON.stringify({ scene_id: id, frames: 1, renderer }));
    writeFileSync(join(dir, 'lint-artifacts/report.json'), JSON.stringify({ frameCount: 1, status: reportStatus }));
  }
}

function createFakeRepo(t) {
  const root = mkdtempSync(join(tmpdir(), 'amdl-gpu-cache-repo-'));
  const externalDir = mkdtempSync(join(tmpdir(), 'amdl-gpu-cache-ext-'));
  const binDir = mkdtempSync(join(tmpdir(), 'amdl-gpu-cache-bin-'));
  t.after(() => {
    rmSync(root, { recursive: true, force: true });
    rmSync(externalDir, { recursive: true, force: true });
    rmSync(binDir, { recursive: true, force: true });
  });

  git(root, ['init', '-q', '-b', 'main']);
  git(root, ['config', 'user.name', 'Test']);
  git(root, ['config', 'user.email', 'test@example.com']);
  git(root, ['config', 'commit.gpgsign', 'false']);

  const files = {
    'go.mod': 'module amdl\n\ngo 1.25\n',
    'go.sum': 'example.com/dep v1.0.0 h1:abc=\n',
    'Makefile': 'verify:\n\t@true\n',
    'README.md': '# AMDL\n',
    'scripts/ui-preview.sh': '#!/usr/bin/env bash\necho ok\n',
    '.github/scripts/verify-changed.mjs': '// verify-changed\n',
    '.github/scripts/verify-gpu-cache.mjs': '// verify-gpu-cache\n',
    '.github/scripts/gpu-visual-diff.mjs': '// gpu-visual-diff\n',
    '.github/scripts/gpu-visual-gate.mjs': '// gpu-visual-gate\n',
    '.github/scripts/changed-paths.mjs': '// changed-paths\n',
    '.github/scripts/auto-release.mjs': '// auto-release\n',
    'apps/desktop/mygo.config.ts': 'export default {}\n',
    'apps/desktop/main.go': 'package main\n',
    'apps/desktop/internal/app/gpu_motion_test.go': 'package app\n',
    'apps/desktop/internal/ui/home.go': 'package ui\n',
    'apps/desktop/internal/ui/gpu_visual_diff_test.go': 'package ui\n',
    'apps/desktop/locales/en.json': '{"ok":"OK"}\n',
    'internal/themes/palette.go': 'package themes\n',
    'internal/dep/dep.go': 'package dep\n',
  };
  for (const [rel, content] of Object.entries(files)) {
    const abs = join(root, rel);
    mkdirSync(join(abs, '..'), { recursive: true });
    writeFileSync(abs, content, 'utf8');
  }
  git(root, ['add', '.']);
  git(root, ['commit', '-q', '-m', 'base commit']);
  git(root, ['update-ref', 'refs/remotes/origin/main', git(root, ['rev-parse', 'HEAD'])]);

  writeFileSync(join(externalDir, 'go.mod'), 'module example.com/localmygo\n\ngo 1.25\n');
  writeFileSync(join(externalDir, 'render.go'), 'package localmygo\nconst V = 1\n');

  const motionLintSrc = join(binDir, 'motion-lint-src');
  mkdirSync(motionLintSrc, { recursive: true });
  writeFileSync(join(motionLintSrc, 'main.go'), 'package main\nconst ver = 1\n');
  const motionLintBin = join(binDir, 'motion-lint');
  writeFileSync(motionLintBin, '#!/bin/sh\nexit 0\n');
  chmodSync(motionLintBin, 0o755);

  const defaultProbes = {
    listGoDeps: () => ({
      ok: true,
      goEnv: {
        GOOS: 'linux', GOARCH: 'amd64', CGO_ENABLED: '1', GOWORK: 'off', GOVERSION: 'go1.27.5',
        GOMODCACHE: '/nonexistent/gomodcache', GOROOT: '/nonexistent/goroot', GOEXPERIMENT: '', GOTOOLCHAIN: 'local', GOFLAGS: '',
      },
      packages: [
        { ImportPath: 'amdl/apps/desktop', Dir: join(root, 'apps/desktop') },
        { ImportPath: 'amdl/apps/desktop/internal/app', Dir: join(root, 'apps/desktop/internal/app') },
        { ImportPath: 'amdl/apps/desktop/internal/ui', Dir: join(root, 'apps/desktop/internal/ui') },
        { ImportPath: 'amdl/internal/themes', Dir: join(root, 'internal/themes') },
        { ImportPath: 'amdl/internal/dep', Dir: join(root, 'internal/dep') },
        {
          ImportPath: 'example.com/localmygo',
          Dir: externalDir,
          GoFiles: ['render.go'],
          Module: { Path: 'example.com/localmygo', Dir: externalDir, Replace: { Path: externalDir, Dir: externalDir } },
        },
      ],
    }),
    probeGpuEnv: () => ({ ok: true, fingerprint: 'gpu:nvidia-rtx-5080:driver-615.78.08:vk-1.4.351' }),
    probeTools: ({ env }) => ({
      ok: true,
      fingerprint: `go=1.27.5|node=v26|flags=${env.GO_BUILD_FLAGS || '-trimpath'}|ml=${readFileSync(motionLintBin, 'utf8').length}:${readFileSync(join(motionLintSrc, 'main.go'), 'utf8')}`,
    }),
    probeFonts: () => ({ ok: true, fingerprint: 'fonts:pinned-test' }),
  };

  return { root, externalDir, binDir, motionLintSrc, motionLintBin, defaultProbes };
}

function makeStubRunners({
  motionOk = true,
  motionGpu = 'Vulkan (NVIDIA GeForce RTX 5080)',
  motionSkipped = false,
  motionExtraEvents = [],
  bandingOk = true,
  bandingOutRenderer = motionGpu,
  bandingMetaRenderer = motionGpu,
  bandingOutput = null,
  bandingArtifacts = true,
  diffOk = true,
  diffMode = 'base-vs-head',
  diffDegraded = false,
  diffFailCount = 0,
  diffTotal = 20,
  diffCounts = null,
  diffOutputOverride = null,
  diffSummaryDoc = undefined,
  onStep = null,
} = {}) {
  const calls = [];
  const runCmd = async (label, cmd, args) => {
    calls.push({ label, cmd, args });
    if (onStep) await onStep(label, cmd, args);
    if (label === 'gpu-motion') {
      if (!motionOk) return { label, code: 1, ms: 10, output: 'FAIL TestGPUMotion' };
      const events = motionSkipped
        ? [{ Action: 'skip', Test: 'TestGPUMotion' }]
        : [
            { Action: 'output', Test: 'TestGPUMotion', Output: `    gpu_motion_test.go:38: gpu-renderer: ${motionGpu}\n` },
            ...motionExtraEvents,
            { Action: 'pass', Test: 'TestGPUMotion' },
          ];
      return { label, code: 0, ms: 15, output: events.map((e) => JSON.stringify(e)).join('\n') + '\n' };
    }
    if (label === 'gpu-banding') {
      const outDir = args[args.indexOf('--out') + 1];
      if (bandingOk && bandingArtifacts) writeBandingArtifacts(outDir, BANDING_SCENE_IDS, { renderer: bandingMetaRenderer });
      return { label, code: bandingOk ? 0 : 1, ms: 20, output: bandingOutput ?? makeBandingOutput(BANDING_SCENE_IDS, { renderer: bandingOutRenderer }) };
    }
    if (label === 'gpu-visual-diff') {
      const outIdx = args.indexOf('--out');
      if (outIdx !== -1 && diffSummaryDoc !== undefined) {
        mkdirSync(args[outIdx + 1], { recursive: true });
        if (Array.isArray(diffSummaryDoc?.scenes)) {
          const scenes = diffSummaryDoc.scenes.map(({ id, group, kind, selfParity }) =>
            ({ id, group, kind, parityPeer: selfParity?.peer }));
          for (const side of ['base', 'head']) {
            const dir = join(args[outIdx + 1], side);
            mkdirSync(dir);
            writeFileSync(join(dir, 'manifest.json'), JSON.stringify({ scenes }));
          }
        }
        writeFileSync(join(args[outIdx + 1], 'summary.json'), typeof diffSummaryDoc === 'string' ? diffSummaryDoc : JSON.stringify(diffSummaryDoc));
      }
      if (diffOutputOverride !== null) return { label, code: diffOk ? 0 : 1, ms: 25, output: diffOutputOverride };
      const c = diffCounts ?? { total: diffTotal, pass: diffTotal - diffFailCount, new: 0, ignored: 0, changed: 0, fail: diffFailCount };
      const lines = [
        `gpu-visual-diff (${diffMode}) · Base: origin/main (deadbeef) · Head: working-tree · theme=dark scale=1x locale=en`,
        '  Timings: compile(parallel)=1.00s · GPU head=100ms base=100ms · diff=20ms · total=1.20s',
        `  Scenes:  total=${c.total} (PASS=${c.pass}, NEW=${c.new}, IGNORED=${c.ignored}, CHANGED=${c.changed}, FAIL=${c.fail})`,
      ];
      if (diffDegraded) {
        lines.push('  warn: base origin/main failed to compile with current GPU probe; degraded to Head-only invariants + self-parity.');
      }
      return { label, code: diffOk ? 0 : 1, ms: 25, output: lines.join('\n') + '\n' };
    }
    throw new Error(`unexpected command label: ${label}`);
  };
  return { calls, runCmd };
}

function makeVerifyOpts(root, defaultProbes, stubs, overrides = {}) {
  const logs = [];
  return {
    logs,
    opts: {
      cwd: root,
      env: { ...process.env, AMDL_SKIP_GPU_TESTS: '', AMDL_SKIP_GPU_BANDING: '' },
      hasLocalGpuEnv: () => ({ ok: true }),
      runCmd: stubs.runCmd,
      snapshotOpts: defaultProbes,
      log: (msg) => logs.push(msg),
      error: (msg) => logs.push(`ERR: ${msg}`),
      ...overrides,
    },
  };
}

test('auto GPU verification reuses exact verified pass while explicit --gpu forces full hardware run', async (t) => {
  const { root, defaultProbes } = createFakeRepo(t);
  const stubs = makeStubRunners();
  const { logs, opts } = makeVerifyOpts(root, defaultProbes, stubs);

  assert.equal(await runVerifyGpu(false, opts), 0);
  assert.deepEqual(stubs.calls.map((c) => c.label), ['gpu-motion', 'gpu-banding', 'gpu-visual-diff']);

  stubs.calls.length = 0;
  logs.length = 0;
  assert.equal(await runVerifyGpu(false, opts), 0);
  assert.deepEqual(stubs.calls, []);
  assert.doesNotMatch(logs.join('\n'), /ok (gpu-motion|gpu-banding|gpu-visual-diff) \(/);
  assert.match(logs.join('\n').toLowerCase(), /reus|cache|hit|unchanged/);

  stubs.calls.length = 0;
  logs.length = 0;
  assert.equal(await runVerifyGpu(true, opts), 0);
  assert.deepEqual(stubs.calls.map((c) => c.label), ['gpu-motion', 'gpu-banding', 'gpu-visual-diff']);
  for (const step of ['gpu-motion', 'gpu-banding', 'gpu-visual-diff']) {
    assert.match(logs.join('\n'), new RegExp(`ok ${step} \\(`));
  }
});

test('automatic GPU cache misses revoke the previous UI stamp even when only a dependency changed', async (t) => {
  for (const [label, failures, expectedExit] of [
    ['failed', { motionOk: false }, 1],
    ['degraded', { diffMode: 'self-only-fallback', diffDegraded: true }, 0],
    ['interrupted', { onStep() { throw new Error('interrupted'); } }, null],
  ]) {
    const { root, defaultProbes } = createFakeRepo(t);
    const seed = makeVerifyOpts(root, defaultProbes, makeStubRunners());
    assert.equal(await runVerifyGpu(false, seed.opts), 0);
    const [old] = readUiGpuVerificationStamps(root);
    writeFileSync(join(root, 'internal/dep/dep.go'), 'package dep // changed\n');
    const snap = await computeVerifyGpuSnapshot({ cwd: root, env: seed.opts.env, ...defaultProbes });
    assert.equal(snap.uiTreeFingerprint, old.fingerprint);
    const stubs = makeStubRunners(failures);
    const run = runVerifyGpu(false, makeVerifyOpts(root, defaultProbes, stubs).opts);
    if (expectedExit === null) await assert.rejects(run, /interrupted/);
    else assert.equal(await run, expectedExit, label);
    assert.equal(stubs.calls[0]?.label, 'gpu-motion', label);
    assert.deepEqual(readUiGpuVerificationStamps(root), [], label);
  }
});

test('malformed motion output preserves the diagnostic and cannot pass without a test result', async (t) => {
  const { root, defaultProbes } = createFakeRepo(t);
  const diagnostic = '{driver diagnostic';
  const { opts, logs } = makeVerifyOpts(root, defaultProbes, {
    runCmd: async () => ({ code: 1, output: diagnostic, ms: 1 }),
  });
  assert.equal(await runVerifyGpu(false, opts), 1);
  assert.ok(logs.some((line) => line.includes(diagnostic)));
  assert.deepEqual(readUiGpuVerificationStamps(root), []);
});

test('publishing without a stamp runs hardware verification just once and propagates failure', (t) => {
  const { root, binDir } = createFakeRepo(t);
  for (const file of ['gpu-visual-gate.mjs', 'auto-release.mjs', 'lint-release-notes.mjs', 'render-release-notes.mjs', 'generate-changelog.js']) {
    writeFileSync(join(binDir, file), readFileSync(new URL(file, import.meta.url)));
  }
  writeFileSync(join(binDir, 'verify-changed.mjs'), `
    import { appendFileSync } from 'node:fs';
    appendFileSync('attempts', JSON.stringify(process.argv.slice(2)) + '\\n');
    if (process.argv.includes('--gpu')) process.exit(17);
  `);
  const result = spawnSync(process.execPath, [join(binDir, 'gpu-visual-gate.mjs'), '--publish'], {
    cwd: root, encoding: 'utf8',
  });
  assert.equal(result.status, 17, result.stderr);
  assert.equal(readFileSync(join(root, 'attempts'), 'utf8'), '["--gpu"]\n');
  assert.deepEqual(readUiGpuVerificationStamps(root), []);
});

test('gpu-visual-gate.mjs CLI entrypoint executes when invoked through a symlinked directory or file path', (t) => {
  const { root, binDir } = createFakeRepo(t);
  for (const file of ['gpu-visual-gate.mjs', 'auto-release.mjs', 'lint-release-notes.mjs', 'render-release-notes.mjs', 'generate-changelog.js']) {
    writeFileSync(join(binDir, file), readFileSync(new URL(file, import.meta.url)));
  }
  writeFileSync(join(binDir, 'verify-changed.mjs'), `
    import { appendFileSync } from 'node:fs';
    appendFileSync('attempts', JSON.stringify(process.argv.slice(2)) + '\\n');
    if (process.argv.includes('--gpu')) process.exit(17);
  `);

  // Directory symlink reproduces macOS /var/folders -> /private/var/folders on Linux and Windows.
  const aliasRoot = mkdtempSync(join(tmpdir(), 'amdl-gate-symlink-'));
  t.after(() => rmSync(aliasRoot, { recursive: true, force: true }));
  const linkedBinDir = join(aliasRoot, 'bin-link');
  symlinkSync(binDir, linkedBinDir, process.platform === 'win32' ? 'junction' : 'dir');

  const dirLinkRes = spawnSync(process.execPath, [join(linkedBinDir, 'gpu-visual-gate.mjs'), '--publish'], {
    cwd: root, encoding: 'utf8',
  });
  assert.equal(dirLinkRes.status, 17, `symlinked directory invocation must not exit 0 silently: ${dirLinkRes.stderr}`);
  assert.equal(readFileSync(join(root, 'attempts'), 'utf8'), '["--gpu"]\n');

  if (process.platform !== 'win32') {
    const linkedScript = join(aliasRoot, 'gpu-visual-gate-link.mjs');
    symlinkSync(join(binDir, 'gpu-visual-gate.mjs'), linkedScript);
    const fileLinkRes = spawnSync(process.execPath, [linkedScript, '--publish'], {
      cwd: root, encoding: 'utf8',
    });
    assert.equal(fileLinkRes.status, 17, `direct file symlink invocation must not exit 0 silently: ${fileLinkRes.stderr}`);
    assert.equal(readFileSync(join(root, 'attempts'), 'utf8'), '["--gpu"]\n["--gpu"]\n');
  }
});

test('failed, degraded, or incomplete forced --gpu re-verification invalidates prior cache hit and prevents stale success stamps', async (t) => {
  for (const [label, forcedStubCfg, expectedExit] of [
    ['forced gpu-motion failure', { motionOk: false }, 1],
    ['forced gpu-banding failure', { bandingOk: false }, 1],
    ['forced gpu-visual-diff failure', { diffOk: false }, 1],
    ['forced degraded self-only-fallback', { diffMode: 'self-only-fallback', diffDegraded: true }, 1],
    ['forced incomplete CPU motion renderer', { motionGpu: 'CPU' }, 1],
    ['forced incomplete banding (<8 scenes)', { bandingOutput: makeBandingOutput(['banding-home', 'banding-settings']) }, 1],
    ['missing banding artifacts', { bandingArtifacts: false }, 1],
    ['nonzero failed scene count despite exit 0', { diffFailCount: 1 }, 1],
  ]) {
    const { root, defaultProbes } = createFakeRepo(t);
    const passStubs = makeStubRunners();
    const { opts: passOpts } = makeVerifyOpts(root, defaultProbes, passStubs);

    // 1. Seed a valid cached pass and stamp.
    assert.equal(await runVerifyGpu(false, passOpts), 0, `${label}: seed pass`);
    assert.equal(readUiGpuVerificationStamps(root).length, 1);

    // 2. Forced --gpu re-verification fails, degrades, or is incomplete on the same key.
    const badStubs = makeStubRunners(forcedStubCfg);
    const { opts: badOpts } = makeVerifyOpts(root, defaultProbes, badStubs);
    assert.equal(await runVerifyGpu(true, badOpts), expectedExit, `${label}: forced exit`);
    assert.equal(readUiGpuVerificationStamps(root).length, 0, `${label}: stale stamp must be revoked`);

    // 3. Subsequent --gpu-auto must NOT return a stale cache hit.
    passStubs.calls.length = 0;
    assert.equal(await runVerifyGpu(false, passOpts), 0, `${label}: recovery run`);
    assert.deepEqual(
      passStubs.calls.map((c) => c.label),
      ['gpu-motion', 'gpu-banding', 'gpu-visual-diff'],
      `${label}: next --gpu-auto must re-verify on hardware`,
    );
  }
});

test('parseGpuBandingResult requires all 8 hardware-rendered scenes with motion-lint pass and validates real artifacts', (t) => {
  assert.equal(parseGpuBandingResult('ui-preview [DONE] total=10ms (lint_failures=0)\n').ok, false);
  assert.equal(parseGpuBandingResult(makeBandingOutput(BANDING_SCENE_IDS.slice(0, 7))).ok, false);
  assert.equal(parseGpuBandingResult(makeBandingOutput(BANDING_SCENE_IDS, { renderer: 'CPU' })).ok, false);
  assert.equal(parseGpuBandingResult(makeBandingOutput(BANDING_SCENE_IDS, { lintIds: BANDING_SCENE_IDS.slice(0, 7) })).ok, false);

  const okOut = makeBandingOutput();
  const parsed = parseGpuBandingResult(okOut);
  assert.equal(parsed.ok, true);
  assert.equal(parsed.scenesCount, 8);

  const outDir = mkdtempSync(join(tmpdir(), 'amdl-banding-art-'));
  t.after(() => rmSync(outDir, { recursive: true, force: true }));
  assert.equal(parseGpuBandingResult(okOut, outDir, { requireArtifacts: true }).ok, false);

  writeBandingArtifacts(outDir);
  assert.equal(parseGpuBandingResult(okOut, outDir, { requireArtifacts: true }).ok, true);

  const manifest = join(outDir, 'manifest.json');
  const duplicate = JSON.parse(readFileSync(manifest, 'utf8'));
  duplicate.scenes[0] = duplicate.scenes[1];
  writeFileSync(manifest, JSON.stringify(duplicate));
  assert.equal(parseGpuBandingResult(okOut, outDir, { requireArtifacts: true }).ok, false);

  writeBandingArtifacts(outDir, BANDING_SCENE_IDS, { reportStatus: 'UNKNOWN' });
  assert.equal(parseGpuBandingResult(okOut, outDir, { requireArtifacts: true }).ok, false);
  writeBandingArtifacts(outDir, BANDING_SCENE_IDS, { reportStatus: 'FAIL' });
  assert.equal(parseGpuBandingResult(okOut, outDir, { requireArtifacts: true }).ok, false);

  writeBandingArtifacts(outDir, BANDING_SCENE_IDS, { renderer: 'CPU' });
  assert.equal(parseGpuBandingResult(okOut, outDir, { requireArtifacts: true }).ok, false);
});

test('cache key invalidates on source, untracked, dependency, gate/probe/config, baseline, GPU/driver, and tool env changes', async (t) => {
  const { root, externalDir, motionLintSrc, defaultProbes } = createFakeRepo(t);
  const env = { ...process.env, GO_BUILD_FLAGS: '-trimpath' };
  const snap = async (overrides = {}) => {
    const res = await computeVerifyGpuSnapshot({ cwd: root, env, ...defaultProbes, ...overrides });
    assert.equal(res.ok, true, res.reason);
    return res.key;
  };

  const k0 = await snap();
  writeFileSync(join(root, 'README.md'), '# AMDL updated docs\n');
  assert.equal(await snap(), k0);

  // Explicit default GO/GO_BUILD_FLAGS matches unset defaults.
  const unsetEnv = { ...env };
  delete unsetEnv.GO;
  delete unsetEnv.GO_BUILD_FLAGS;
  assert.equal(await snap({ env: { ...unsetEnv, GO: 'go', GO_BUILD_FLAGS: '-trimpath' } }), await snap({ env: unsetEnv }));

  const edits = [
    ['tracked UI source', () => writeFileSync(join(root, 'apps/desktop/internal/ui/home.go'), 'package ui // changed\n')],
    ['untracked UI file', () => writeFileSync(join(root, 'apps/desktop/internal/ui/untracked_test.go'), 'package ui\n')],
    ['untracked dep file', () => writeFileSync(join(root, 'internal/dep/untracked.go'), 'package dep\n')],
    ['go.mod dependency', () => writeFileSync(join(root, 'go.mod'), 'module amdl\n\ngo 1.25\n// bump\n')],
    ['local external module', () => writeFileSync(join(externalDir, 'render.go'), 'package localmygo\nconst V = 2\n')],
    ['Makefile', () => writeFileSync(join(root, 'Makefile'), 'verify:\n\t@true\n# touch\n')],
    ['scripts/ui-preview.sh', () => writeFileSync(join(root, 'scripts/ui-preview.sh'), '#!/usr/bin/env bash\necho ok2\n')],
    ['gpu-visual-diff.mjs', () => writeFileSync(join(root, '.github/scripts/gpu-visual-diff.mjs'), '// changed\n')],
    ['verify-changed.mjs', () => writeFileSync(join(root, '.github/scripts/verify-changed.mjs'), '// changed\n')],
    ['gpu-visual-gate.mjs', () => writeFileSync(join(root, '.github/scripts/gpu-visual-gate.mjs'), '// changed\n')],
    ['mygo.config.ts', () => writeFileSync(join(root, 'apps/desktop/mygo.config.ts'), 'export default { x: 1 }\n')],
    ['origin/main ref', () => {
      git(root, ['commit', '--allow-empty', '-q', '-m', 'new origin/main']);
      git(root, ['update-ref', 'refs/remotes/origin/main', git(root, ['rev-parse', 'HEAD'])]);
    }],
    ['motion-lint-src', () => writeFileSync(join(motionLintSrc, 'main.go'), 'package main\nconst ver = 2\n')],
  ];
  let prev = k0;
  for (const [label, mutate] of edits) {
    mutate();
    const next = await snap();
    assert.notEqual(next, prev, `${label} must invalidate cache key`);
    prev = next;
  }

  assert.notEqual(await snap({ probeGpuEnv: () => ({ ok: true, fingerprint: 'gpu:driver-620' }) }), prev);
  assert.notEqual(await snap({ env: { ...env, VK_ICD_FILENAMES: '/etc/vulkan/icd.d/custom.json' } }), prev);
  assert.notEqual(await snap({ env: { ...env, GO_BUILD_FLAGS: '-trimpath -tags=foo' } }), prev);
});

test('skipped, failed, degraded, corrupt, unknown-input, or missing-stamp states never count as a full cached pass', async (t) => {
  const { root, defaultProbes } = createFakeRepo(t);
  const env = { ...process.env, AMDL_SKIP_GPU_TESTS: '', AMDL_SKIP_GPU_BANDING: '' };

  // Skipped runs (AMDL_SKIP_GPU_TESTS=1 and legacy alias AMDL_SKIP_GPU_BANDING=1) write neither stamp nor cache in --gpu-auto,
  // log the accurate env var, and AMDL_SKIP_GPU_BANDING=1 is ignored in forced --gpu mode.
  for (const skipKey of ['AMDL_SKIP_GPU_TESTS', 'AMDL_SKIP_GPU_BANDING']) {
    const stubs = makeStubRunners();
    const { logs, opts } = makeVerifyOpts(root, defaultProbes, stubs, { env: { ...env, [skipKey]: '1' } });
    assert.equal(await runVerifyGpu(false, opts), 0, skipKey);
    assert.equal(stubs.calls.length, 0, skipKey);
    assert.match(logs.join('\n'), new RegExp(`explicitly skipped via ${skipKey}=1`));
    assert.equal(readUiGpuVerificationStamps(root).length, 0, skipKey);
    assert.equal(existsSync(resolveVerifyGpuCacheDir(root, env)), false, skipKey);
  }
  {
    const stubs = makeStubRunners();
    const { opts } = makeVerifyOpts(root, defaultProbes, stubs, { env: { ...env, AMDL_SKIP_GPU_BANDING: '1' } });
    assert.equal(await runVerifyGpu(true, opts), 0);
    assert.deepEqual(stubs.calls.map((c) => c.label), ['gpu-motion', 'gpu-banding', 'gpu-visual-diff']);
    assert.equal(readUiGpuVerificationStamps(root).length, 1);
    rmSync(join(root, '.git', UI_GPU_STAMP_FILENAME), { force: true });
    rmSync(resolveVerifyGpuCacheDir(root, env), { recursive: true, force: true });
  }

  // Degraded run does not write stamp or cache.
  {
    const stubs = makeStubRunners({ diffMode: 'self-only-fallback', diffDegraded: true });
    const { opts } = makeVerifyOpts(root, defaultProbes, stubs);
    assert.equal(await runVerifyGpu(false, opts), 0);
    assert.equal(readUiGpuVerificationStamps(root).length, 0);
    const snap = await computeVerifyGpuSnapshot({ cwd: root, env, ...defaultProbes });
    assert.equal(readVerifiedGpuCacheEntry(resolveVerifyGpuCacheDir(root, env), snap), null);
  }

  // Corrupt or non-complete cache files fail closed.
  {
    const snap = await computeVerifyGpuSnapshot({ cwd: root, env, ...defaultProbes });
    const cacheDir = resolveVerifyGpuCacheDir(root, env);
    mkdirSync(cacheDir, { recursive: true });
    const entryPath = join(cacheDir, `${snap.key}.json`);
    const validBase = {
      version: 1, schema: VERIFY_GPU_CACHE_SCHEMA, key: snap.key, status: 'passed', complete: true,
      degraded: false, skipped: false, gpu: 'Vulkan (NVIDIA GeForce RTX 5080)', baseRef: snap.baseRef,
      baseSha: snap.baseSha, uiTreeFingerprint: snap.uiTreeFingerprint, verifiedAt: new Date().toISOString(),
      checks: { gpuMotion: 'passed', gpuBanding: 'passed', gpuBandingScenes: 8, gpuVisualDiff: 'passed', gpuVisualDiffMode: 'base-vs-head', gpuVisualDiffScenes: 20, gpuVisualDiffPass: 20, gpuVisualDiffNew: 0, gpuVisualDiffIgnored: 0, gpuVisualDiffChanged: 0, gpuVisualDiffFail: 0 },
    };
    writeFileSync(entryPath, '{broken json', 'utf8');
    assert.equal(readVerifiedGpuCacheEntry(cacheDir, snap), null);
    for (const patch of [
      { status: 'failed' },
      { complete: false },
      { degraded: true },
      { skipped: true },
      { gpu: 'CPU' },
      { checks: { ...validBase.checks, gpuVisualDiffMode: 'self-only' } },
      { checks: { ...validBase.checks, gpuVisualDiffPass: 0, gpuVisualDiffNew: 20 } },
      { checks: { ...validBase.checks, gpuVisualDiffChanged: undefined } },
      { checks: { ...validBase.checks, gpuVisualDiffScenes: 1, gpuVisualDiffPass: 1 } },
      { checks: { ...validBase.checks, gpuVisualDiffPass: 19, gpuVisualDiffIgnored: 1 } },
      { checks: { ...validBase.checks, gpuBandingScenes: 4 } },
      { checks: { ...validBase.checks, gpuBandingScenes: undefined } },
    ]) {
      writeFileSync(entryPath, JSON.stringify({ ...validBase, ...patch }), 'utf8');
      assert.equal(readVerifiedGpuCacheEntry(cacheDir, snap), null);
    }
    rmSync(entryPath, { force: true });
  }

  // Missing ui-tree stamp forces re-verification; unknown GPU env fails closed.
  {
    const stubs = makeStubRunners();
    const { opts } = makeVerifyOpts(root, defaultProbes, stubs);
    assert.equal(await runVerifyGpu(false, opts), 0);
    rmSync(join(root, '.git', UI_GPU_STAMP_FILENAME), { force: true });
    stubs.calls.length = 0;
    assert.equal(await runVerifyGpu(false, opts), 0);
    assert.deepEqual(stubs.calls.map((c) => c.label), ['gpu-motion', 'gpu-banding', 'gpu-visual-diff']);

    stubs.calls.length = 0;
    const { opts: unknownOpts } = makeVerifyOpts(root, { ...defaultProbes, probeGpuEnv: () => ({ ok: false, reason: 'probe failed' }) }, stubs);
    assert.equal(await runVerifyGpu(false, unknownOpts), 0);
    assert.deepEqual(stubs.calls.map((c) => c.label), ['gpu-motion', 'gpu-banding', 'gpu-visual-diff']);
  }

  // Missing baseline ref fails closed.
  assert.equal((await computeVerifyGpuSnapshot({ cwd: root, env, baseRef: null, ...defaultProbes })).ok, false);
});

test('pre/post snapshot comparison runs before writing stamp and blocks mid-run UI or baseline mutations', async (t) => {
  // 1. Mid-run UI edit prevents stamp & cache write.
  {
    const { root, defaultProbes } = createFakeRepo(t);
    const stubs = makeStubRunners({
      onStep: (label) => {
        if (label === 'gpu-banding') writeFileSync(join(root, 'apps/desktop/internal/ui/home.go'), 'package ui // mid-run\n');
      },
    });
    const { opts } = makeVerifyOpts(root, defaultProbes, stubs);
    assert.equal(await runVerifyGpu(false, opts), 0);
    assert.equal(readUiGpuVerificationStamps(root).length, 0);
  }

  // 2. Mid-run baseline ref move (UI tree untouched) is caught BEFORE writing a new stamp.
  {
    const { root, defaultProbes } = createFakeRepo(t);
    let stampPresentDuringPostProbe = null;
    let probeCalls = 0;
    const probes = {
      ...defaultProbes,
      probeGpuEnv: () => {
        probeCalls++;
        if (probeCalls === 2) stampPresentDuringPostProbe = readUiGpuVerificationStamps(root).length > 0;
        return defaultProbes.probeGpuEnv();
      },
    };
    const stubs = makeStubRunners({
      onStep: (label) => {
        if (label === 'gpu-visual-diff') {
          git(root, ['commit', '--allow-empty', '-q', '-m', 'moved base mid-run']);
          git(root, ['update-ref', 'refs/remotes/origin/main', git(root, ['rev-parse', 'HEAD'])]);
        }
      },
    });
    const { opts } = makeVerifyOpts(root, probes, stubs);
    assert.equal(await runVerifyGpu(false, opts), 0);
    assert.equal(stampPresentDuringPostProbe, false, 'post-run snapshot must run before writing new stamp');
    assert.equal(readUiGpuVerificationStamps(root).length, 0, 'mid-run baseline drift must block stamp write');
  }
});

test('probeLocalToolsEnv tracks motion-lint wrapper and motion-lint-src and fails closed when missing', {
  skip: process.platform === 'win32',
}, async (t) => {
  const { binDir, motionLintBin, motionLintSrc } = createFakeRepo(t);
  const env = { ...process.env, PATH: `${binDir}:${process.env.PATH}` };

  const t1 = await probeLocalToolsEnv({ goBin: 'go', goBuildFlags: ['-trimpath'], env });
  assert.equal(t1.ok, true, t1.reason);
  assert.equal((await probeLocalToolsEnv({ goBin: 'go', goBuildFlags: ['-trimpath'], env })).fingerprint, t1.fingerprint);

  writeFileSync(join(motionLintSrc, 'main.go'), 'package main\nconst ver = 99\n');
  const t2 = await probeLocalToolsEnv({ goBin: 'go', goBuildFlags: ['-trimpath'], env });
  assert.notEqual(t2.fingerprint, t1.fingerprint);

  writeFileSync(motionLintBin, '#!/bin/sh\n# changed\nexit 0\n');
  chmodSync(motionLintBin, 0o755);
  assert.notEqual((await probeLocalToolsEnv({ goBin: 'go', goBuildFlags: ['-trimpath'], env })).fingerprint, t2.fingerprint);

  assert.equal((await probeLocalToolsEnv({ goBin: 'go', goBuildFlags: ['-trimpath'], env: { PATH: '/nonexistent' } })).ok, false);
});

const hasLinuxDrmSysfs = (() => {
  if (process.platform !== 'linux' || !existsSync('/dev/dri')) return false;
  try {
    return readdirSync('/dev/dri')
      .filter((n) => /^renderD\d+$/.test(n))
      .some((n) => existsSync(`/sys/class/drm/${n}/device/uevent`));
  } catch {
    return false;
  }
})();

test('probeLocalGpuDriverEnv works on Linux hosts with /dev/dri even without vulkaninfo, and reacts to vulkaninfo/ICD changes', {
  skip: !hasLinuxDrmSysfs,
}, async (t) => {
  // 1. Works deterministically WITHOUT vulkaninfo in PATH (using /sys/class/drm + ICDs).
  const noVkEnv = { ...process.env, PATH: '' };
  const g1 = await probeLocalGpuDriverEnv({ env: noVkEnv });
  const g2 = await probeLocalGpuDriverEnv({ env: noVkEnv });
  assert.equal(g1.ok, true, g1.reason);
  assert.equal(g1.fingerprint, g2.fingerprint);

  const gIcd = await probeLocalGpuDriverEnv({ env: { ...noVkEnv, VK_ICD_FILENAMES: '/nonexistent/custom_icd.json' } });
  assert.equal(gIcd.ok, true);
  assert.notEqual(gIcd.fingerprint, g1.fingerprint);

  // 2. When vulkaninfo IS present, tracks driverVersion changes and fails closed on non-zero exit.
  const vkBinDir = mkdtempSync(join(tmpdir(), 'amdl-fake-vkinfo-'));
  t.after(() => rmSync(vkBinDir, { recursive: true, force: true }));
  const vkBin = join(vkBinDir, 'vulkaninfo');
  const writeFakeVk = (driverVer, exitCode = 0) => {
    writeFileSync(
      vkBin,
      `#!/bin/sh\n${exitCode !== 0 ? `exit ${exitCode}\n` : `printf '%s\\n' 'Vulkan Instance Version: 1.4.363' 'Devices:' '========' 'GPU0:' '\tdriverVersion = ${driverVer}' '\tdeviceName = Fake GPU'\n`}`,
    );
    chmodSync(vkBin, 0o755);
  };

  writeFakeVk('615.78.8.0');
  const vk1 = await probeLocalGpuDriverEnv({ env: { ...process.env, PATH: vkBinDir } });
  assert.equal(vk1.ok, true, vk1.reason);

  writeFakeVk('620.0.0.0');
  const vk2 = await probeLocalGpuDriverEnv({ env: { ...process.env, PATH: vkBinDir } });
  assert.equal(vk2.ok, true, vk2.reason);
  assert.notEqual(vk2.fingerprint, vk1.fingerprint);

  writeFakeVk('620.0.0.0', 1);
  assert.equal((await probeLocalGpuDriverEnv({ env: { ...process.env, PATH: vkBinDir } })).ok, false);

  // Stale display-server variables must be stripped before calling vulkaninfo --summary so
  // Wayland/SSH subshells with a dead DISPLAY do not fail GPU fingerprinting.
  writeFileSync(
    vkBin,
    `#!/bin/sh\nif [ -n "$DISPLAY" ] || [ -n "$WAYLAND_DISPLAY" ] || [ -n "$WAYLAND_SOCKET" ]; then\n  echo "unexpected display env" >&2\n  exit 1\nfi\nprintf '%s\\n' 'Vulkan Instance Version: 1.4.363' 'Devices:' '========' 'GPU0:' '\tdriverVersion = 620.0.0.0' '\tdeviceName = Fake GPU'\n`,
  );
  chmodSync(vkBin, 0o755);
  const vkDisplay = await probeLocalGpuDriverEnv({
    env: { ...process.env, PATH: vkBinDir, DISPLAY: ':99', WAYLAND_DISPLAY: 'wayland-stale', WAYLAND_SOCKET: '99' },
  });
  assert.equal(vkDisplay.ok, true, vkDisplay.reason);
  assert.equal(vkDisplay.fingerprint, vk2.fingerprint);

  // 3. Even without vulkaninfo, Mesa/driver ICD .so binary upgrades and symlink version bumps invalidate the fingerprint.
  const icdDir = mkdtempSync(join(tmpdir(), 'amdl-fake-icd-'));
  const libDir = join(icdDir, 'lib');
  mkdirSync(libDir, { recursive: true });
  t.after(() => rmSync(icdDir, { recursive: true, force: true }));

  const bareSo = join(libDir, 'libvulkan_fake_mesa.so');
  writeFileSync(bareSo, 'mesa-radv-25.1.1');
  const bareIcd = join(icdDir, 'radv_icd.json');
  writeFileSync(bareIcd, JSON.stringify({ file_format_version: '1.0.1', ICD: { api_version: '1.4.354', library_path: 'libvulkan_fake_mesa.so' } }));
  const bareEnv = { ...noVkEnv, VK_ICD_FILENAMES: bareIcd, LD_LIBRARY_PATH: libDir };
  const m1 = await probeLocalGpuDriverEnv({ env: bareEnv });
  const m2 = await probeLocalGpuDriverEnv({ env: bareEnv });
  assert.equal(m1.ok, true, m1.reason);
  assert.equal(m1.fingerprint, m2.fingerprint);

  // Upgrade the .so binary without changing ICD JSON bytes.
  writeFileSync(bareSo, 'mesa-radv-25.1.2-upgraded-binary');
  const m3 = await probeLocalGpuDriverEnv({ env: bareEnv });
  assert.equal(m3.ok, true, m3.reason);
  assert.notEqual(m3.fingerprint, m1.fingerprint, 'upgrading ICD .so without vulkaninfo must invalidate cache');

  // Symlink version bump (same bytes, new target filename) also invalidates.
  const v1 = join(libDir, 'libGLX_fake.so.570.10');
  const v2 = join(libDir, 'libGLX_fake.so.575.20');
  writeFileSync(v1, 'same-bytes');
  writeFileSync(v2, 'same-bytes');
  const sym = join(libDir, 'libGLX_fake.so.0');
  symlinkSync(v1, sym);
  const symIcd = join(icdDir, 'nv_icd.json');
  writeFileSync(symIcd, JSON.stringify({ file_format_version: '1.0.1', ICD: { api_version: '1.4.351', library_path: 'libGLX_fake.so.0' } }));
  const symEnv = { ...noVkEnv, VK_ICD_FILENAMES: symIcd, LD_LIBRARY_PATH: libDir };
  const s1 = await probeLocalGpuDriverEnv({ env: symEnv });
  rmSync(sym);
  symlinkSync(v2, sym);
  const s2 = await probeLocalGpuDriverEnv({ env: symEnv });
  assert.equal(s1.ok, true);
  assert.equal(s2.ok, true);
  assert.notEqual(s2.fingerprint, s1.fingerprint, 'retargeting ICD .so symlink without vulkaninfo must invalidate cache');

  // Relative library_path in ICD JSON tracks its target; unresolved foreign-arch library_path does not disable caching.
  const relSo = join(icdDir, 'libvulkan_rel.so');
  writeFileSync(relSo, 'rel-v1');
  const relIcd = join(icdDir, 'rel_icd.json');
  writeFileSync(relIcd, JSON.stringify({ file_format_version: '1.0.1', ICD: { api_version: '1.4.354', library_path: './libvulkan_rel.so' } }));
  const r1 = await probeLocalGpuDriverEnv({ env: { ...noVkEnv, VK_ICD_FILENAMES: relIcd } });
  writeFileSync(relSo, 'rel-v2-longer');
  const r2 = await probeLocalGpuDriverEnv({ env: { ...noVkEnv, VK_ICD_FILENAMES: relIcd } });
  assert.equal(r1.ok, true);
  assert.equal(r2.ok, true);
  assert.notEqual(r2.fingerprint, r1.fingerprint, 'relative ICD library_path binary update must invalidate cache');

  const unresIcd = join(icdDir, 'other_arch_icd.json');
  writeFileSync(unresIcd, JSON.stringify({ file_format_version: '1.0.1', ICD: { api_version: '1.4.354', library_path: 'libvulkan_nonexistent_arch.so' } }));
  assert.equal((await probeLocalGpuDriverEnv({ env: { ...noVkEnv, VK_ICD_FILENAMES: unresIcd } })).ok, true);
});

test('concurrent processes writing the same GPU key leave one complete entry', async (t) => {
  const { root, defaultProbes } = createFakeRepo(t);
  const snap = await computeVerifyGpuSnapshot({ cwd: root, env: process.env, ...defaultProbes });
  assert.equal(snap.ok, true);
  assert.equal(recordUiGpuVerificationStamp('verify-auto', { cwd: root, gpu: 'Vulkan (NVIDIA GeForce RTX 5080)' }), true);
  const cacheDir = resolveVerifyGpuCacheDir(root, process.env);

  const entry = {
    version: 1, schema: VERIFY_GPU_CACHE_SCHEMA, key: snap.key, status: 'passed', complete: true,
    degraded: false, skipped: false, gpu: 'Vulkan (NVIDIA GeForce RTX 5080)', baseRef: snap.baseRef,
    baseSha: snap.baseSha, uiTreeFingerprint: snap.uiTreeFingerprint, verifiedAt: new Date().toISOString(),
    checks: { gpuMotion: 'passed', gpuBanding: 'passed', gpuBandingScenes: 8, gpuVisualDiff: 'passed', gpuVisualDiffMode: 'base-vs-head', gpuVisualDiffScenes: 20, gpuVisualDiffPass: 20, gpuVisualDiffNew: 0, gpuVisualDiffIgnored: 0, gpuVisualDiffChanged: 0, gpuVisualDiffFail: 0 },
    diffSummary: 'total=20', diffWarnings: [], diffChanged: [],
  };
  // Calling a synchronous writer inside Promise.resolve serializes the writes.
  const moduleURL = new URL('./verify-gpu-cache.mjs', import.meta.url).href;
  const writer = `
    import { writeVerifiedGpuCacheEntry } from ${JSON.stringify(moduleURL)};
    const [dir, json, id] = process.argv.slice(1);
    const entry = JSON.parse(json);
    for (let i = 0; i < 8; i++) {
      if (!writeVerifiedGpuCacheEntry(dir, { ...entry, diffSummary: id.repeat(2048) })) process.exit(1);
    }
  `;
  const ids = ['a', 'b', 'c'];
  const run = promisify(execFile);
  await Promise.all(ids.map((id) => run(process.execPath, [
    '--input-type=module', '-e', writer, cacheDir, JSON.stringify(entry), id,
  ])));
  const loaded = readVerifiedGpuCacheEntry(cacheDir, snap);
  assert.equal(loaded?.key, snap.key);
  assert.ok(ids.some((id) => loaded.diffSummary === id.repeat(2048)));
  assert.deepEqual(readdirSync(cacheDir), [`${snap.key}.json`]);
});

test('writeVerifiedGpuCacheEntry retries transient Windows EPERM/EACCES/EBUSY rename contention and cleans up temp files', async (t) => {
  const { root, defaultProbes } = createFakeRepo(t);
  const snap = await computeVerifyGpuSnapshot({ cwd: root, env: process.env, ...defaultProbes });
  assert.equal(snap.ok, true);
  const cacheDir = resolveVerifyGpuCacheDir(root, process.env);

  const baseEntry = {
    version: 1, schema: VERIFY_GPU_CACHE_SCHEMA, key: snap.key, status: 'passed', complete: true,
    degraded: false, skipped: false, gpu: 'Vulkan (NVIDIA GeForce RTX 5080)', baseRef: snap.baseRef,
    baseSha: snap.baseSha, uiTreeFingerprint: snap.uiTreeFingerprint, verifiedAt: new Date().toISOString(),
    checks: {
      gpuMotion: 'passed', gpuBanding: 'passed', gpuBandingScenes: 8,
      gpuVisualDiff: 'passed', gpuVisualDiffMode: 'base-vs-head',
      gpuVisualDiffScenes: 20, gpuVisualDiffPass: 20, gpuVisualDiffNew: 0,
      gpuVisualDiffIgnored: 0, gpuVisualDiffChanged: 0, gpuVisualDiffFail: 0,
    },
    minDiffCoverage: snap.minDiffCoverage,
    allowDesktopDiff: snap.allowDesktopDiff,
    diffSummary: 'total=20', diffWarnings: [], diffChanged: [],
  };
  const makeErr = (code) => Object.assign(new Error(`simulated ${code}`), { code });

  // 1. Transient EPERM -> EACCES -> EBUSY followed by success retries with backoff and leaves zero .tmp-* files.
  {
    const transientCodes = ['EPERM', 'EACCES', 'EBUSY'];
    const sleeps = [];
    let calls = 0;
    const ok = writeVerifiedGpuCacheEntry(cacheDir, baseEntry, {
      rename(src, dst) {
        calls++;
        if (calls <= transientCodes.length) throw makeErr(transientCodes[calls - 1]);
        renameSync(src, dst);
      },
      sleep(ms) { sleeps.push(ms); },
    });
    assert.equal(ok, true);
    assert.equal(calls, 4);
    assert.equal(sleeps.length, 3);
    assert.ok(sleeps.every((ms) => ms > 0));
    assert.equal(readVerifiedGpuCacheEntry(cacheDir, snap)?.key, snap.key);
    assert.deepEqual(readdirSync(cacheDir), [`${snap.key}.json`]);
  }

  // 2. Retry exhaustion on EPERM/EACCES succeeds only when destination already holds a valid same-key entry,
  //    and always deletes the temporary file.
  {
    let calls = 0;
    const ok = writeVerifiedGpuCacheEntry(cacheDir, { ...baseEntry, diffSummary: 'challenger' }, {
      maxAttempts: 4,
      rename() { calls++; throw makeErr('EPERM'); },
      sleep() {},
    });
    assert.equal(ok, true);
    assert.equal(calls, 4);
    assert.equal(readVerifiedGpuCacheEntry(cacheDir, snap)?.diffSummary, 'total=20');
    assert.deepEqual(readdirSync(cacheDir), [`${snap.key}.json`]);
  }

  // 3. Retry exhaustion fails closed on corrupt/partial JSON, mismatched key, or missing destination, and removes .tmp-*.
  {
    const finalPath = join(cacheDir, `${snap.key}.json`);
    writeFileSync(finalPath, '{partial json', 'utf8');
    let calls = 0;
    assert.equal(writeVerifiedGpuCacheEntry(cacheDir, baseEntry, {
      maxAttempts: 3,
      rename() { calls++; throw makeErr('EACCES'); },
      sleep() {},
    }), false);
    assert.equal(calls, 3);
    assert.deepEqual(readdirSync(cacheDir), [`${snap.key}.json`]);

    writeFileSync(finalPath, JSON.stringify({ ...baseEntry, key: 'b'.repeat(64) }), 'utf8');
    calls = 0;
    assert.equal(writeVerifiedGpuCacheEntry(cacheDir, baseEntry, {
      maxAttempts: 3,
      rename() { calls++; throw makeErr('EPERM'); },
      sleep() {},
    }), false);
    assert.equal(calls, 3);
    assert.deepEqual(readdirSync(cacheDir), [`${snap.key}.json`]);

    rmSync(finalPath, { force: true });
    calls = 0;
    assert.equal(writeVerifiedGpuCacheEntry(cacheDir, baseEntry, {
      maxAttempts: 3,
      rename() { calls++; throw makeErr('EPERM'); },
      sleep() {},
    }), false);
    assert.equal(calls, 3);
    assert.deepEqual(readdirSync(cacheDir), []);
  }

  // 4. Non-transient error (e.g. ENOSPC) fails closed immediately without retry even if a valid file exists.
  {
    assert.equal(writeVerifiedGpuCacheEntry(cacheDir, baseEntry), true);
    let calls = 0;
    assert.equal(writeVerifiedGpuCacheEntry(cacheDir, baseEntry, {
      maxAttempts: 5,
      rename() { calls++; throw makeErr('ENOSPC'); },
      sleep() {},
    }), false);
    assert.equal(calls, 1);
    assert.deepEqual(readdirSync(cacheDir), [`${snap.key}.json`]);
  }

  // 5. Real fs.renameSync failure (destination occupied by a directory) fails closed and never leaks .tmp-* files.
  {
    const finalPath = join(cacheDir, `${snap.key}.json`);
    rmSync(finalPath, { recursive: true, force: true });
    mkdirSync(finalPath);
    assert.equal(writeVerifiedGpuCacheEntry(cacheDir, baseEntry, { maxAttempts: 2, sleep() {} }), false);
    assert.deepEqual(readdirSync(cacheDir), [`${snap.key}.json`]);
    rmSync(finalPath, { recursive: true, force: true });
  }

  // 6. Shared renameReplaceSync helper used by gpu-visual-gate.mjs stamp updates retries transient errors and rethrows on exhaustion.
  {
    const gateMod = await import('./gpu-visual-gate.mjs');
    assert.equal(typeof gateMod.renameReplaceSync, 'function');
    let calls = 0;
    const sleeps = [];
    gateMod.renameReplaceSync('src', 'dst', {
      maxAttempts: 4,
      rename() {
        calls++;
        if (calls < 3) throw makeErr(calls === 1 ? 'EPERM' : 'EACCES');
      },
      sleep(ms) { sleeps.push(ms); },
    });
    assert.equal(calls, 3);
    assert.equal(sleeps.length, 2);
    assert.throws(
      () => gateMod.renameReplaceSync('src', 'dst', { maxAttempts: 2, rename() { throw makeErr('EBUSY'); }, sleep() {} }),
      { code: 'EBUSY' },
    );
  }
});

test('concurrent stamp removals cannot restore a revoked UI result', async (t) => {
  const { root } = createFakeRepo(t);
  const fingerprints = Array.from({ length: 24 }, (_, i) => i.toString(16).padStart(64, '0'));
  const stamps = [...fingerprints, 'untouched'].map((fingerprint) => ({ fingerprint }));
  writeFileSync(join(root, '.git', UI_GPU_STAMP_FILENAME), JSON.stringify({ version: 1, stamps }));
  const gate = new URL('./gpu-visual-gate.mjs', import.meta.url).href;
  const script = `
    import { removeUiGpuVerificationStamp } from ${JSON.stringify(gate)};
    for (const fp of process.argv.slice(1)) {
      if (!removeUiGpuVerificationStamp(fp)) process.exit(1);
    }
  `;
  const run = promisify(execFile);
  await Promise.all([0, 1, 2].map((offset) => run(process.execPath, [
    '--input-type=module', '-e', script, ...fingerprints.filter((_, i) => i % 3 === offset),
  ], { cwd: root })));
  assert.deepEqual(readUiGpuVerificationStamps(root), [{ fingerprint: 'untouched' }]);
});

test('runVerifyGpu blocks unexpected desktop drift with scoped allowlist hint and rejects blanket wildcards', async (t) => {
  const { root, defaultProbes } = createFakeRepo(t);

  // 1. Unexpected desktop [CHANGED] scene causes hard fail + actionable hint.
  const driftStubs = {
    calls: [],
    runCmd: async (label, cmd, args) => {
      driftStubs.calls.push({ label, cmd, args });
      if (label === 'gpu-motion') {
        return {
          label,
          code: 0,
          ms: 15,
          output: [
            JSON.stringify({ Action: 'output', Test: 'TestGPUMotion', Output: 'gpu-renderer: Vulkan (RTX 5080)\n' }),
            JSON.stringify({ Action: 'pass', Test: 'TestGPUMotion' }),
          ].join('\n') + '\n',
        };
      }
      if (label === 'gpu-banding') {
        writeBandingArtifacts(args[args.indexOf('--out') + 1]);
        return { label, code: 0, ms: 20, output: makeBandingOutput() };
      }
      if (label === 'gpu-visual-diff') {
        assert.ok(args.includes('--strict-desktop'), 'verify-gpu must enforce --strict-desktop by default');
        return {
          label,
          code: 1,
          ms: 25,
          output: [
            'gpu-visual-diff (base-vs-head) · Base: origin/main (deadbeef) · Head: working-tree',
            '  Scenes:  total=20 (PASS=19, NEW=0, IGNORED=0, CHANGED=1, FAIL=0)',
            '  [CHANGED] player-deck-1280 (desktop) px=0.812% (840) rectMax=16DIP moved=1',
          ].join('\n') + '\n',
        };
      }
      throw new Error(`unexpected command: ${label}`);
    },
  };
  const driftRun = makeVerifyOpts(root, defaultProbes, driftStubs);
  assert.equal(await runVerifyGpu(true, driftRun.opts), 1);
  assert.match(driftRun.logs.join('\n'), /AMDL_GPU_DIFF_ALLOW=/);

  // 2. Blanket wildcard AMDL_GPU_DIFF_ALLOW=desktop fails immediately before running probes.
  const wildStubs = makeStubRunners();
  const wildRun = makeVerifyOpts(root, defaultProbes, wildStubs, {
    env: { ...process.env, AMDL_SKIP_GPU_TESTS: '', AMDL_SKIP_GPU_BANDING: '', AMDL_GPU_DIFF_ALLOW: 'desktop' },
  });
  assert.equal(await runVerifyGpu(true, wildRun.opts), 1);
  assert.deepEqual(wildStubs.calls, []);
  assert.match(wildRun.logs.join('\n'), /blanket pattern/);

  // 3. Changing AMDL_GPU_DIFF_ALLOW changes the GPU cache snapshot key.
  const snapStrict = await computeVerifyGpuSnapshot({ cwd: root, env: { ...process.env, AMDL_GPU_DIFF_ALLOW: '' }, ...defaultProbes });
  const snapScoped = await computeVerifyGpuSnapshot({ cwd: root, env: { ...process.env, AMDL_GPU_DIFF_ALLOW: 'album-detail-1280' }, ...defaultProbes });
  assert.equal(snapStrict.ok, true);
  assert.equal(snapScoped.ok, true);
  assert.notEqual(snapStrict.key, snapScoped.key);
});

test('AMDL_GPU_DIFF_MIN_COV, mid-run mutations, broken snapshots, early failure cache cleanup, and CLI --publish fail closed', async (t) => {
  const { root, binDir, defaultProbes } = createFakeRepo(t);
  const cleanEnv = { ...process.env, AMDL_SKIP_GPU_TESTS: '', AMDL_SKIP_GPU_BANDING: '', AMDL_GPU_DIFF_ALLOW: '', AMDL_GPU_DIFF_MIN_COV: '' };

  // Policy normalization: unset/empty/20 and reordered allowlist share identical snapshot keys.
  const kDefault = await computeVerifyGpuSnapshot({ cwd: root, env: { ...cleanEnv, AMDL_GPU_DIFF_MIN_COV: '20' }, ...defaultProbes });
  assert.equal(kDefault.key, (await computeVerifyGpuSnapshot({ cwd: root, env: cleanEnv, ...defaultProbes })).key);
  assert.equal(
    (await computeVerifyGpuSnapshot({ cwd: root, env: { ...cleanEnv, AMDL_GPU_DIFF_ALLOW: 'b, a' }, ...defaultProbes })).key,
    (await computeVerifyGpuSnapshot({ cwd: root, env: { ...cleanEnv, AMDL_GPU_DIFF_ALLOW: 'a,b,a' }, ...defaultProbes })).key,
  );

  // Invalid coverage fails closed in strict and auto modes; 0 fails strict and runs unstamped in auto.
  for (const bad of ['abc', '   ', '-5', '101', '0.5']) {
    const stubs = makeStubRunners();
    assert.equal(await runVerifyGpu(true, makeVerifyOpts(root, defaultProbes, stubs, { env: { ...cleanEnv, AMDL_GPU_DIFF_MIN_COV: bad } }).opts), 1, bad);
    assert.deepEqual(stubs.calls, []);
  }
  assert.equal(await runVerifyGpu(true, makeVerifyOpts(root, defaultProbes, makeStubRunners(), { env: { ...cleanEnv, AMDL_GPU_DIFF_MIN_COV: '0' } }).opts), 1);
  assert.equal(await runVerifyGpu(false, makeVerifyOpts(root, defaultProbes, makeStubRunners(), { env: { ...cleanEnv, AMDL_GPU_DIFF_MIN_COV: '0' } }).opts), 0);
  assert.deepEqual(readUiGpuVerificationStamps(root), []);

  // Mid-run UI/dep/base mutations & broken preSnap/postSnap fail forced --gpu with zero stamp.
  for (const mutate of [
    () => writeFileSync(join(root, 'apps/desktop/internal/ui/home.go'), 'package ui // mid\n'),
    () => { git(root, ['commit', '--allow-empty', '-q', '-m', 'moved']); git(root, ['update-ref', 'refs/remotes/origin/main', git(root, ['rev-parse', 'HEAD'])]); },
  ]) {
    const stubs = makeStubRunners({ onStep: (s) => { if (s === 'gpu-banding') mutate(); } });
    assert.equal(await runVerifyGpu(true, makeVerifyOpts(root, defaultProbes, stubs, { env: cleanEnv }).opts), 1);
    assert.deepEqual(readUiGpuVerificationStamps(root), []);
  }
  const broken = { ...defaultProbes, probeGpuEnv: () => ({ ok: false, reason: 'vulkaninfo failed' }) };
  assert.equal(await runVerifyGpu(true, makeVerifyOpts(root, broken, makeStubRunners(), { env: cleanEnv }).opts), 1);
  assert.equal(await runVerifyGpu(false, makeVerifyOpts(root, broken, makeStubRunners(), { env: cleanEnv }).opts), 0);
  assert.deepEqual(readUiGpuVerificationStamps(root), []);

  // Early forced failure removes stale disk cache entry; mismatched stamp cannot revive cache.
  assert.equal(await runVerifyGpu(false, makeVerifyOpts(root, defaultProbes, makeStubRunners(), { env: cleanEnv }).opts), 0);
  const snap = await computeVerifyGpuSnapshot({ cwd: root, env: cleanEnv, ...defaultProbes });
  const cacheDir = resolveVerifyGpuCacheDir(root, cleanEnv);
  const entryPath = join(cacheDir, `${snap.key}.json`);
  const [stamp] = readUiGpuVerificationStamps(root);
  assert.equal(readVerifiedGpuCacheEntry(cacheDir, snap, { stamps: [{ ...stamp, snapshotKey: 'f'.repeat(64) }] }), null);
  assert.equal(await runVerifyGpu(true, makeVerifyOpts(root, defaultProbes, makeStubRunners(), { env: cleanEnv, hasLocalGpuEnv: () => ({ ok: false, reason: 'no gpu' }) }).opts), 1);
  assert.equal(existsSync(entryPath), false);

  // CLI --publish exercises dynamic verify-gpu-cache import (no TLA exit 13) and never calls gh on stale/CPU stamps.
  rmSync(join(root, 'scripts/ui-preview.sh'), { force: true });
  git(root, ['add', '-A']);
  git(root, ['commit', '-q', '-m', 'cli-publish-check']);
  const ghLog = join(binDir, 'gh-cli.log');
  writeFileSync(join(binDir, 'gh'), `#!/usr/bin/env node\nimport { writeFileSync } from 'node:fs'; writeFileSync(${JSON.stringify(ghLog)}, 'called');\n`);
  chmodSync(join(binDir, 'gh'), 0o755);
  const fp = computeCommitUiGpuFingerprint('HEAD', root);
  const staleV2 = { version: 2, fingerprint: fp, snapshotKey: 'a'.repeat(64), baseRef: 'origin/main', baseSha: git(root, ['rev-parse', 'HEAD']), gpu: 'Vulkan (RTX 5080)', mode: 'verify-gpu', minDiffCoverage: 20, allowDesktopDiff: [], at: '2026-12-25T00:00:00.000Z' };
  writeFileSync(join(root, '.git', UI_GPU_STAMP_FILENAME), JSON.stringify({ version: 1, stamps: [staleV2] }));
  const loaderArgs = [];
  for (let i = 0; i < process.execArgv.length; i++) if (process.execArgv[i] === '--import' && process.execArgv[i + 1]) loaderArgs.push('--import', process.execArgv[++i]);
  const res = spawnSync(process.execPath, [...loaderArgs, fileURLToPath(new URL('./gpu-visual-gate.mjs', import.meta.url)), '--publish'], {
    cwd: root, env: { ...cleanEnv, PATH: `${binDir}:${process.env.PATH}`, REPO: 'example/cli' }, encoding: 'utf8',
  });
  assert.equal(res.status, 1, `expected exit 1 (not 0 or TLA 13): ${res.stderr}`);
  assert.equal(existsSync(ghLog), false);
});

test('software renderers, --renderer auto, motion subtest skips, and structured gpu-visual-diff receipts are enforced', async (t) => {
  const { root, defaultProbes } = createFakeRepo(t);
  const cleanEnv = { ...process.env, AMDL_SKIP_GPU_TESTS: '', AMDL_SKIP_GPU_BANDING: '', AMDL_GPU_DIFF_ALLOW: '', AMDL_GPU_DIFF_MIN_COV: '' };
  const coverage = {
    totalStmts: 200, coveredStmts: 100,
    changedLines: { executableTouched: 100, coveredTouched: 28, pct: 28 },
  };
  const makeDoc = (overrides = {}) => {
    const counts = overrides.counts ?? { total: 4, pass: 4, new: 0, ignored: 0, changed: 0, fail: 0 };
    const scenes = overrides.scenes ?? [
      ...Array.from({ length: counts.pass }, (_, i) => ({ id: `p-${i}`, group: 'desktop', status: 'PASS', issues: [] })),
      ...Array.from({ length: counts.new }, (_, i) => ({ id: `n-${i}`, group: 'desktop', status: 'NEW', issues: [] })),
      ...Array.from({ length: counts.ignored }, (_, i) => ({ id: `i-${i}`, group: 'desktop', status: 'IGNORED', issues: [] })),
      ...Array.from({ length: counts.changed }, (_, i) => ({ id: `c-${i}`, group: 'desktop', status: 'CHANGED', issues: [] })),
    ];
    for (const [i, row] of scenes.entries()) row.kind = ['screen', 'action', 'roundtrip', 'settings-auto'][i % 4];
    if (scenes.length > 2) scenes[2].selfParity = { peer: scenes[0].id, failed: false };
    const baseSha = git(root, ['rev-parse', 'origin/main']);
    return { mode: 'base-vs-head', baseSha, baseLabel: `origin/main (${baseSha.slice(0, 8)})`, baseFallback: null, strictMode: true, scenesFilter: 'desktop', counts, scenes, coverage, diffCovGate: { failed: false }, ignoreBypassError: null, manifestIssues: [], ...overrides };
  };

  // Real AMDL GPU (including integrated AMD RADV) passes with --renderer auto, structured receipt, and cleans temp --out.
  const okDoc = makeDoc({ counts: { total: 4, pass: 3, new: 0, ignored: 1, changed: 0, fail: 0 } });
  const okStubs = makeStubRunners({
    motionGpu: 'Vulkan (AMD Ryzen 9 9900X 12-Core Processor (RADV RAPHAEL_MENDOCINO))',
    diffCounts: okDoc.counts, diffSummaryDoc: okDoc,
  });
  assert.equal(await runVerifyGpu(true, makeVerifyOpts(root, defaultProbes, okStubs, { requireDiffReceipt: true, env: { ...cleanEnv, AMDL_GPU_DIFF_ALLOW: 'i-0' } }).opts), 0);
  const bandingCall = okStubs.calls.find((c) => c.label === 'gpu-banding');
  assert.equal(bandingCall.args[bandingCall.args.indexOf('--renderer') + 1], 'auto');
  const diffOut = okStubs.calls.find((c) => c.label === 'gpu-visual-diff').args.at(-1);
  assert.equal(existsSync(diffOut), false, 'temporary receipt dir must be removed on pass');

  // Negative matrix: software renderers, subtest skip, bad receipts, spoofed stdout, manifestIssues.
  const badCases = [
    ['llvmpipe motion', { motionGpu: 'Vulkan (llvmpipe (LLVM 19.1.7, 256 bits))' }],
    ['WARP banding meta', { bandingMetaRenderer: 'Direct3D 11 (Microsoft Basic Render Driver)' }],
    ['SwiftShader summary', { diffSummaryDoc: makeDoc({ renderer: 'Vulkan (SwiftShader)' }) }],
    ['motion subtest skip', { motionExtraEvents: [{ Action: 'skip', Test: 'TestGPUMotion/theme-switch' }] }],
    ['100% NEW (0 base cmp)', { diffCounts: { total: 20, pass: 0, new: 20, ignored: 0, changed: 0, fail: 0 } }],
    ['100% IGNORED', { diffCounts: { total: 1, pass: 0, new: 0, ignored: 1, changed: 0, fail: 0 }, allow: 'x' }],
    ['unauthorized IGNORED', { diffCounts: { total: 20, pass: 19, new: 0, ignored: 1, changed: 0, fail: 0 } }],
    ['CHANGED>0 exit 0', { diffCounts: { total: 20, pass: 18, new: 0, ignored: 0, changed: 2, fail: 0 } }],
    ['spoofed multi-summary stdout', { diffOutputOverride: 'gpu-visual-diff (base-vs-head)\n  Scenes: total=20 (PASS=20, NEW=0, IGNORED=0, CHANGED=0, FAIL=0)\ngpu-visual-diff (self-only-fallback)\n  Scenes: total=1 (PASS=0, NEW=0, IGNORED=0, CHANGED=0, FAIL=1)\n' }],
    ['single passing scene', { diffSummaryDoc: makeDoc({ counts: { total: 1, pass: 1, new: 0, ignored: 0, changed: 0, fail: 0 } }) }],
    ['exception for another ID', { diffSummaryDoc: okDoc, allow: 'p-0' }],
    ['missing scene kind', { diffSummaryDoc: { ...okDoc, scenes: okDoc.scenes.map((s) => ({...s, kind:'screen'})) }, allow: 'i-0' }],
    ['missing coverage', { diffSummaryDoc: makeDoc({ coverage: null }) }],
    ['missing coverage gate', { diffSummaryDoc: makeDoc({ diffCovGate: null }) }],
    ['missing changed counters', { diffSummaryDoc: makeDoc({ coverage: { ...coverage, changedLines: null } }) }],
    ['spoofed self-only with baseRef', { diffSummaryDoc: makeDoc({ mode: 'self-only', coverage: { ...coverage, changedLines: null } }) }],
    ['impossible coverage', { diffSummaryDoc: makeDoc({ coverage: { ...coverage, coveredStmts: 201 } }) }],
    ['false coverage percentage', { diffSummaryDoc: makeDoc({ coverage: { ...coverage, changedLines: { executableTouched: 100, coveredTouched: 9, pct: 100 } } }) }],
    ['coverage below policy', { diffSummaryDoc: makeDoc({ coverage: { ...coverage, changedLines: { executableTouched: 100, coveredTouched: 9, pct: 9 } } }) }],
    ['wrong base commit', { diffSummaryDoc: makeDoc({ baseSha: 'b'.repeat(40) }) }],
    ['wrong scenesFilter', { diffSummaryDoc: makeDoc({ scenesFilter: 'home-idle-1280' }) }],
    ['manifestIssues non-empty', { diffSummaryDoc: makeDoc({ manifestIssues: [{ kind: 'missing-base-scene' }] }) }],
    ['missing required summary.json', { requireDiffReceipt: true }],
  ];
  for (const [label, cfg] of badCases) {
    const stubs = makeStubRunners(cfg);
    assert.equal(await runVerifyGpu(true, makeVerifyOpts(root, defaultProbes, stubs, {
      requireDiffReceipt: cfg.requireDiffReceipt, env: { ...cleanEnv, AMDL_GPU_DIFF_ALLOW: cfg.allow || '' },
    }).opts), 1, label);
    assert.deepEqual(readUiGpuVerificationStamps(root), [], label);
  }
  assert.equal(parseGpuBandingResult(`${makeBandingOutput()}ui-preview [DONE] total=1ms (lint_failures=1)\n`).ok, false);
});

test('ui-preview.sh isolates per-run builds/GO flags; probes handle shims, wrappers, CGO/XDG env, fonts, custom GOWORK, and build tags', {
  skip: process.platform === 'win32',
}, async (t) => {
  const { root, binDir, defaultProbes } = createFakeRepo(t);

  // 1. ui-preview.sh honors GO + GO_BUILD_FLAGS and avoids shared XDG_CACHE_HOME/amdl-preview.
  const pathGo = join(binDir, 'pgo'), customGo = join(binDir, 'cgo'), xdg = join(binDir, 'xdg'), logF = join(binDir, 'go.jsonl');
  mkdirSync(pathGo, { recursive: true }); mkdirSync(customGo, { recursive: true }); mkdirSync(xdg, { recursive: true });
  const fakeGo = (tag) => `#!/usr/bin/env node\nimport { appendFileSync, chmodSync, writeFileSync } from 'node:fs';\nconst a = process.argv.slice(2); appendFileSync(${JSON.stringify(logF)}, JSON.stringify({ tag: ${JSON.stringify(tag)}, a }) + '\\n');\nconst o = a.indexOf('-o'); if (o !== -1) { writeFileSync(a[o + 1], '#!/bin/sh\\necho ok\\n'); chmodSync(a[o + 1], 0o755); }\n`;
  writeFileSync(join(pathGo, 'go'), fakeGo('old')); chmodSync(join(pathGo, 'go'), 0o755);
  writeFileSync(join(customGo, 'go'), fakeGo('new')); chmodSync(join(customGo, 'go'), 0o755);
  const preview = fileURLToPath(new URL('../../scripts/ui-preview.sh', import.meta.url));
  const runPrev = (args, extra = {}) => new Promise((res, rej) => {
    const ch = spawn('bash', [preview, ...args], {
      cwd: root, env: { ...process.env, PATH: `${pathGo}:${process.env.PATH}`, GO: join(customGo, 'go'), GO_BUILD_FLAGS: '-trimpath -tags=t1', XDG_CACHE_HOME: xdg, ...extra }, stdio: ['ignore', 'pipe', 'pipe'],
    });
    let err = ''; ch.stderr.on('data', (d) => { err += d; }); ch.on('error', rej); ch.on('close', (code) => res({ code, err }));
  });
  const [p1, p2] = await Promise.all([
    runPrev(['--demo', '--scenes', 'list', '--out', join(binDir, 'o1')]),
    runPrev(['--demo', '--base', 'HEAD', '--scenes', 'list', '--out', join(binDir, 'o2')]),
  ]);
  assert.equal(p1.code, 0, p1.err); assert.equal(p2.code, 0, p2.err);
  assert.equal(existsSync(join(xdg, 'amdl-preview')), false);
  const calls = readFileSync(logF, 'utf8').trim().split('\n').map((l) => JSON.parse(l));
  assert.ok(calls.every((c) => c.tag === 'new' && c.a.includes('-tags=t1')));
  assert.equal(git(root, ['worktree', 'list', '--porcelain']).split('\n').filter((l) => l.startsWith('worktree ')).length, 1);

  // 2. argv0 symlink shim & thin wrapper tracking in probeLocalToolsEnv.
  const shimDir = join(binDir, 'shim'), extDir = join(binDir, 'ext');
  mkdirSync(shimDir, { recursive: true }); mkdirSync(extDir, { recursive: true });
  const multi = join(shimDir, 'multi'), realMl = join(extDir, 'ml-real');
  writeFileSync(multi, '#!/bin/sh\n[ "$(basename "$0")" = "go" ] && echo "go version go1.27.5 linux/amd64" || exit 1\n');
  chmodSync(multi, 0o755); symlinkSync(multi, join(shimDir, 'go'));
  writeFileSync(realMl, '#!/bin/sh\n# v1\nexit 0\n'); chmodSync(realMl, 0o755);
  writeFileSync(join(shimDir, 'motion-lint'), `#!/bin/sh\nexec ${JSON.stringify(realMl)} "$@"\n`); chmodSync(join(shimDir, 'motion-lint'), 0o755);
  const shimEnv = { ...process.env, PATH: `${shimDir}:${process.env.PATH}` };
  const t1 = await probeLocalToolsEnv({ goBin: 'go', goBuildFlags: ['-trimpath'], env: shimEnv });
  assert.equal(t1.ok, true, t1.reason);
  writeFileSync(realMl, '#!/bin/sh\n# v2\nexit 0\n');
  assert.notEqual((await probeLocalToolsEnv({ goBin: 'go', goBuildFlags: ['-trimpath'], env: shimEnv })).fingerprint, t1.fingerprint);

  // 3. CGO/loader/XDG env, probeFonts, custom gitignored GOWORK, and build-tag deps invalidate snapshot key.
  const baseSnap = await computeVerifyGpuSnapshot({ cwd: root, env: process.env, ...defaultProbes });
  for (const [k, v] of [['CC', 'clang'], ['LD_LIBRARY_PATH', '/opt/l'], ['XDG_DATA_DIRS', '/opt/d']]) {
    assert.notEqual((await computeVerifyGpuSnapshot({ cwd: root, env: { ...process.env, [k]: v }, ...defaultProbes })).key, baseSnap.key, k);
  }
  assert.notEqual((await computeVerifyGpuSnapshot({ cwd: root, env: process.env, ...defaultProbes, probeFonts: () => ({ ok: true, fingerprint: 'fonts:v2' }) })).key, baseSnap.key);
  assert.equal((await computeVerifyGpuSnapshot({ cwd: root, env: process.env, ...defaultProbes, probeFonts: () => ({ ok: false, reason: 'missing Noto CJK' }) })).ok, false);

  writeFileSync(join(root, '.gitignore'), '.local.work\n');
  const cw = join(root, '.local.work');
  writeFileSync(cw, 'go 1.25\nuse .\n');
  const wp = { ...defaultProbes, listGoDeps: () => ({ ...defaultProbes.listGoDeps(), goEnv: { ...defaultProbes.listGoDeps().goEnv, GOWORK: cw } }) };
  const w1 = (await computeVerifyGpuSnapshot({ cwd: root, env: process.env, ...wp })).key;
  writeFileSync(cw, 'go 1.25\nuse (\n\t.\n\t../x\n)\n');
  assert.notEqual((await computeVerifyGpuSnapshot({ cwd: root, env: process.env, ...wp })).key, w1);

  const tagRepo = mkdtempSync(join(tmpdir(), 'amdl-tags-'));
  t.after(() => rmSync(tagRepo, { recursive: true, force: true }));
  git(tagRepo, ['init', '-q', '-b', 'main']); git(tagRepo, ['config', 'user.name', 'T']); git(tagRepo, ['config', 'user.email', 't@e']); git(tagRepo, ['config', 'commit.gpgsign', 'false']);
  for (const [rel, body] of Object.entries({
    'go.mod': 'module amdl\n\ngo 1.25\n', 'apps/desktop/main.go': 'package main\nfunc main(){}\n',
    'apps/desktop/internal/app/a.go': 'package app\n', 'apps/desktop/internal/ui/u.go': 'package ui\n',
    'apps/desktop/internal/ui/t.go': '//go:build mytag\n\npackage ui\nimport _ "amdl/internal/td"\n', 'internal/td/d.go': 'package td\nconst V = 1\n',
  })) { const a = join(tagRepo, rel); mkdirSync(join(a, '..'), { recursive: true }); writeFileSync(a, body); }
  git(tagRepo, ['add', '.']); git(tagRepo, ['commit', '-q', '-m', 'init']); git(tagRepo, ['update-ref', 'refs/remotes/origin/main', git(tagRepo, ['rev-parse', 'HEAD'])]);
  const tp = { probeGpuEnv: () => ({ ok: true, fingerprint: 'g' }), probeTools: () => ({ ok: true, fingerprint: 't' }), probeFonts: () => ({ ok: true, fingerprint: 'f' }) };
  const te = { ...process.env, GOWORK: 'off', GO_BUILD_FLAGS: '-trimpath -tags=mytag' };
  const tk1 = (await computeVerifyGpuSnapshot({ cwd: tagRepo, env: te, ...tp })).key;
  writeFileSync(join(tagRepo, 'internal/td/d.go'), 'package td\nconst V = 2\n');
  assert.notEqual((await computeVerifyGpuSnapshot({ cwd: tagRepo, env: te, ...tp })).key, tk1);
});
