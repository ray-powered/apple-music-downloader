import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync, symlinkSync, unlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path, { join } from 'node:path';
import test from 'node:test';

import * as gate from './gpu-visual-gate.mjs';
import {
  carryOverMainGpuStatus,
  computeCommitUiGpuFingerprint,
  computeWorkingTreeUiGpuFingerprint,
  findTrustedGpuVisualStatus,
  formatGpuVisualStatusDescription,
  GPU_VISUAL_STATUS_CONTEXT,
  isUiGpuStampFile,
  parseGitHubRepoSlug,
  parseGpuVisualStatusDescription,
  readUiGpuVerificationStamps,
  recordUiGpuVerificationStamp,
  UI_GPU_STAMP_FILENAME,
  verifyPullRequestGpuGate,
} from './gpu-visual-gate.mjs';
import {
  computeVerifyGpuSnapshot,
  resolveVerifyGpuCacheDir,
  VERIFY_GPU_CACHE_SCHEMA,
  writeVerifiedGpuCacheEntry,
} from './verify-gpu-cache.mjs';

const SAMPLE_FP = '0123456789abcdef89abcdef0123456789abcdef0123456789abcdef01234567';
const SAMPLE_FP16 = '0123456789abcdef';

test('isUiGpuStampFile covers desktop UI, golden, motion, theme, preview, and locale inputs while excluding docs and non-UI tests', () => {
  for (const f of [
    'apps/desktop/internal/ui/home.go',
    'apps/desktop/internal/ui/home_test.go',
    'apps/desktop/internal/ui/player/player_motion.go',
    'apps/desktop/internal/ui/wallpaper/wallpaper_test.go',
    'apps/desktop/internal/brand/brand.go',
    'apps/desktop/internal/brand/assets/mark-dark.png',
    'apps/desktop/internal/golden/golden_test.go',
    'apps/desktop/internal/golden/testdata/home_dark.png',
    'apps/desktop/internal/motion/spring.go',
    'apps/desktop/internal/widgets/backdrop.go',
    'apps/desktop/internal/app/preview.go',
    'apps/desktop/internal/app/gpu_motion_test.go',
    'apps/desktop/locales/zh-Hans.json',
    'internal/themes/palette.go',
  ]) {
    assert.equal(isUiGpuStampFile(f), true, f);
  }
  for (const f of [
    'apps/desktop/internal/app/player_test.go',
    'apps/desktop/internal/app/material.go',
    'apps/desktop/internal/app/fonts_pack.go',
    'apps/desktop/internal/shell/shell.go',
    'apps/desktop/internal/ui/AGENTS.md',
    'internal/themes/themes_test.go',
    'internal/demo/api_test.go',
    'internal/api/server.go',
    'apps/console/static/app.js',
    'README.md',
  ]) {
    assert.equal(isUiGpuStampFile(f), false, f);
  }
});

test('formatGpuVisualStatusDescription respects GitHub 140-char limit and round-trips through parser', () => {
  const normal = formatGpuVisualStatusDescription({
    gpu: 'Vulkan (NVIDIA GeForce RTX 5080)',
    fingerprint: SAMPLE_FP,
  });
  assert.equal(normal, 'Verified on Vulkan (NVIDIA GeForce RTX 5080) (ui-tree=0123456789abcdef)');
  assert.ok(normal.length <= 140);
  assert.deepEqual(parseGpuVisualStatusDescription(normal), {
    gpu: 'Vulkan (NVIDIA GeForce RTX 5080)',
    fp16: SAMPLE_FP16,
    prNumber: null,
  });

  const withPr = formatGpuVisualStatusDescription({
    gpu: 'Metal (Apple M4 Max)',
    fingerprint: SAMPLE_FP,
    prNumber: 629,
  });
  assert.equal(withPr, 'Verified on Metal (Apple M4 Max) (ui-tree=0123456789abcdef, PR #629)');
  assert.deepEqual(parseGpuVisualStatusDescription(withPr), {
    gpu: 'Metal (Apple M4 Max)',
    fp16: SAMPLE_FP16,
    prNumber: 629,
  });

  const hugeGpu = 'Vulkan (' + 'VeryLongAdapterName '.repeat(10) + ')';
  const truncated = formatGpuVisualStatusDescription({
    gpu: hugeGpu,
    fingerprint: SAMPLE_FP,
    prNumber: 12345,
  });
  assert.ok(truncated.length <= 140, `length ${truncated.length} exceeded 140`);
  const parsedTrunc = parseGpuVisualStatusDescription(truncated);
  assert.equal(parsedTrunc?.fp16, SAMPLE_FP16);
  assert.equal(parsedTrunc?.prNumber, 12345);
});

test('findTrustedGpuVisualStatus enforces allowed creator, latest state, and exact ui-tree prefix', () => {
  const validDesc = formatGpuVisualStatusDescription({
    gpu: 'Vulkan (NVIDIA GeForce RTX 5080)',
    fingerprint: SAMPLE_FP,
  });

  // Untrusted creator is ignored even with matching fingerprint.
  assert.equal(
    findTrustedGpuVisualStatus(
      [
        {
          id: 1,
          context: GPU_VISUAL_STATUS_CONTEXT,
          state: 'success',
          description: validDesc,
          creator: { login: 'random-fork-user' },
          created_at: '2026-12-21T10:00:00Z',
        },
      ],
      { expectedFp16: SAMPLE_FP16, allowedActors: 'LYJW131' },
    ).ok,
    false,
  );

  // Stale fingerprint fails closed.
  const stale = findTrustedGpuVisualStatus(
    [
      {
        id: 2,
        context: GPU_VISUAL_STATUS_CONTEXT,
        state: 'success',
        description: 'Verified on Vulkan (RTX 5080) (ui-tree=ffffffffffffffff)',
        creator: { login: 'LYJW131' },
        created_at: '2026-12-21T10:00:00Z',
      },
    ],
    { expectedFp16: SAMPLE_FP16, allowedActors: 'LYJW131' },
  );
  assert.equal(stale.ok, false);
  assert.match(stale.reason, /mismatch/);

  // Newer revocation (failure) overrides older success from a trusted maintainer.
  const revoked = findTrustedGpuVisualStatus(
    [
      {
        id: 3,
        context: GPU_VISUAL_STATUS_CONTEXT,
        state: 'success',
        description: validDesc,
        creator: { login: 'LYJW131' },
        created_at: '2026-12-21T10:00:00Z',
      },
      {
        id: 4,
        context: GPU_VISUAL_STATUS_CONTEXT,
        state: 'failure',
        description: 'revoked',
        creator: { login: 'LYJW131' },
        created_at: '2026-12-21T10:05:00Z',
      },
    ],
    { expectedFp16: SAMPLE_FP16, allowedActors: 'LYJW131' },
  );
  assert.equal(revoked.ok, false);
  assert.match(revoked.reason, /failure/);

  // Matching trusted success passes.
  const ok = findTrustedGpuVisualStatus(
    [
      {
        id: 5,
        context: GPU_VISUAL_STATUS_CONTEXT,
        state: 'success',
        description: validDesc,
        creator: { login: 'lyjw131' },
        created_at: '2026-12-21T10:06:00Z',
      },
    ],
    { expectedFp16: SAMPLE_FP16, allowedActors: 'LYJW131' },
  );
  assert.equal(ok.ok, true);
  assert.equal(ok.gpu, 'Vulkan (NVIDIA GeForce RTX 5080)');

  // A failed or malformed status must not inherit the bare-fingerprint fallback.
  for (const desc of [
    `Verified on CPU ui-tree=${SAMPLE_FP16}`,
    `GPU verification skipped (ui-tree=${SAMPLE_FP16})`,
    `ui-tree=${SAMPLE_FP16} ui-tree=ffffffffffffffff`,
  ]) assert.equal(parseGpuVisualStatusDescription(desc), null);

  // Legacy fp-only and generic hardware descriptions remain accepted, while software renderers fail closed.
  for (const desc of [
    `ui-tree=${SAMPLE_FP16}`,
    `Verified on local hardware GPU (ui-tree=${SAMPLE_FP16})`,
  ]) {
    assert.equal(
      findTrustedGpuVisualStatus(
        [{ id: 6, context: GPU_VISUAL_STATUS_CONTEXT, state: 'success', description: desc, creator: { login: 'LYJW131' }, created_at: '2026-12-21T10:07:00Z' }],
        { expectedFp16: SAMPLE_FP16, allowedActors: 'LYJW131' },
      ).ok,
      true,
      desc,
    );
  }
  for (const sw of ['CPU', 'Vulkan (llvmpipe (LLVM 19.1.7, 256 bits))', 'Vulkan (SwiftShader)', 'Direct3D 11 (WARP)']) {
    const res = findTrustedGpuVisualStatus(
      [
        {
          id: 7,
          context: GPU_VISUAL_STATUS_CONTEXT,
          state: 'success',
          description: `Verified on ${sw} (ui-tree=${SAMPLE_FP16})`,
          creator: { login: 'LYJW131' },
          created_at: '2026-12-21T10:08:00Z',
        },
      ],
      { expectedFp16: SAMPLE_FP16, allowedActors: 'LYJW131' },
    );
    assert.equal(res.ok, false, sw);
    assert.match(res.reason, /non-hardware/i, sw);
  }
});

test('verifyPullRequestGpuGate polls until background post-push status lands, and fails with maintainer checkout instructions on timeout', async () => {
  let calls = 0;
  const verdict = await verifyPullRequestGpuGate({
    repo: 'AMDL-Web/apple-music-downloader',
    headSha: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
    prNumber: '629',
    expectedFp16: SAMPLE_FP16,
    allowedActorsRaw: 'LYJW131',
    pollTimeoutMs: 1000,
    pollIntervalMs: 10,
    sleep: async () => {},
    fetchStatuses: async () => {
      calls++;
      if (calls < 3) return [];
      return [
        {
          id: 10,
          context: GPU_VISUAL_STATUS_CONTEXT,
          state: 'success',
          description: formatGpuVisualStatusDescription({
            gpu: 'Vulkan (NVIDIA GeForce RTX 5080)',
            fingerprint: SAMPLE_FP,
          }),
          creator: { login: 'LYJW131' },
          created_at: '2026-12-21T10:00:00Z',
        },
      ];
    },
  });
  assert.equal(verdict.ok, true);
  assert.equal(calls, 3);

  await assert.rejects(
    () =>
      verifyPullRequestGpuGate({
        repo: 'AMDL-Web/apple-music-downloader',
        headSha: 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',
        prNumber: '700',
        expectedFp16: SAMPLE_FP16,
        allowedActorsRaw: 'LYJW131',
        pollTimeoutMs: 0,
        fetchStatuses: async () => [],
      }),
    /gh pr checkout 700 && make verify-gpu-publish/,
  );
});

test('carryOverMainGpuStatus propagates verified PR status onto squash-merged main commits and skips non-UI pushes', async () => {
  const posted = [];
  const skipRes = await carryOverMainGpuStatus({
    repo: 'AMDL-Web/apple-music-downloader',
    headSha: 'main1111',
    changedFiles: ['internal/api/server.go', 'docs/api.md'],
    mainFp16: SAMPLE_FP16,
    fetchStatuses: async () => [],
    fetchPullsForCommit: async () => [],
    postStatus: async (sha, body) => posted.push({ sha, body }),
  });
  assert.equal(skipRes.action, 'skipped');
  assert.equal(posted.length, 0);

  const carryRes = await carryOverMainGpuStatus({
    repo: 'AMDL-Web/apple-music-downloader',
    headSha: 'main2222',
    changedFiles: ['apps/desktop/internal/ui/home.go'],
    mainFp16: SAMPLE_FP16,
    allowedActorsRaw: 'LYJW131',
    fetchStatuses: async (sha) => {
      if (sha === 'main2222') return [];
      if (sha === 'prhead2222') {
        return [
          {
            id: 20,
            context: GPU_VISUAL_STATUS_CONTEXT,
            state: 'success',
            description: formatGpuVisualStatusDescription({
              gpu: 'Vulkan (NVIDIA GeForce RTX 5080)',
              fingerprint: SAMPLE_FP,
            }),
            creator: { login: 'LYJW131' },
            created_at: '2026-12-21T10:00:00Z',
          },
        ];
      }
      return [];
    },
    fetchPullsForCommit: async () => [
      {
        number: 629,
        merged_at: '2026-12-21T10:10:00Z',
        merge_commit_sha: 'main2222',
        html_url: 'https://github.com/AMDL-Web/apple-music-downloader/pull/629',
        head: { sha: 'prhead2222' },
      },
    ],
    postStatus: async (sha, body) => posted.push({ sha, body }),
  });
  assert.equal(carryRes.action, 'carried-over');
  assert.equal(posted.length, 1);
  assert.equal(posted[0].sha, 'main2222');
  assert.equal(posted[0].body.context, GPU_VISUAL_STATUS_CONTEXT);
  assert.equal(posted[0].body.target_url, 'https://github.com/AMDL-Web/apple-music-downloader/pull/629');
  assert.equal(
    posted[0].body.description,
    'Verified on Vulkan (NVIDIA GeForce RTX 5080) (ui-tree=0123456789abcdef, PR #629)',
  );

  // Software-rendered PR status must be rejected cleanly (not carried over and not crashing).
  const swPosted = [];
  const swRes = await carryOverMainGpuStatus({
    repo: 'AMDL-Web/apple-music-downloader',
    headSha: 'main3333',
    changedFiles: ['apps/desktop/internal/ui/home.go'],
    mainFp16: SAMPLE_FP16,
    allowedActorsRaw: 'LYJW131',
    fetchStatuses: async (sha) => sha === 'prhead3333'
      ? [{ id: 21, context: GPU_VISUAL_STATUS_CONTEXT, state: 'success', description: `Verified on Vulkan (llvmpipe) (ui-tree=${SAMPLE_FP16})`, creator: { login: 'LYJW131' }, created_at: '2026-12-21T10:00:00Z' }]
      : [],
    fetchPullsForCommit: async () => [{ number: 630, merged_at: '2026-12-21T10:10:00Z', merge_commit_sha: 'main3333', head: { sha: 'prhead3333' } }],
    postStatus: async (sha, body) => swPosted.push({ sha, body }),
  });
  assert.equal(swRes.action, 'missing-pr-status');
  assert.match(swRes.reason, /non-hardware/i);
  assert.equal(swPosted.length, 0);

  // Intentional cross-tree squash-merge carry-over remains preserved when PR head fingerprint matches PR status.
  const crossPosted = [];
  const crossRes = await carryOverMainGpuStatus({
    repo: 'AMDL-Web/apple-music-downloader',
    headSha: 'main4444',
    changedFiles: ['apps/desktop/internal/ui/home.go'],
    mainFp16: 'fedcba9876543210',
    allowedActorsRaw: 'LYJW131',
    fetchStatuses: async (sha) => sha === 'prhead4444'
      ? [{ id: 22, context: GPU_VISUAL_STATUS_CONTEXT, state: 'success', description: `Verified on Metal (Apple M4 Max) (ui-tree=${SAMPLE_FP16})`, creator: { login: 'LYJW131' }, created_at: '2026-12-21T10:00:00Z' }]
      : [],
    fetchPullsForCommit: async () => [{ number: 631, merged_at: '2026-12-21T10:10:00Z', merge_commit_sha: 'main4444', head: { sha: 'prhead4444' } }],
    computePrHeadFp16: async () => SAMPLE_FP16,
    postStatus: async (sha, body) => crossPosted.push({ sha, body }),
  });
  assert.equal(crossRes.action, 'carried-over');
  assert.equal(crossPosted.length, 1);
  assert.equal(crossPosted[0].body.description, 'Verified on Metal (Apple M4 Max) (ui-tree=fedcba9876543210, PR #631)');
});

test('parseGitHubRepoSlug parses HTTPS and SSH remote URLs', () => {
  assert.equal(parseGitHubRepoSlug('https://github.com/AMDL-Web/apple-music-downloader.git'), 'AMDL-Web/apple-music-downloader');
  assert.equal(parseGitHubRepoSlug('git@github.com:AMDL-Web/apple-music-downloader.git'), 'AMDL-Web/apple-music-downloader');
  assert.equal(parseGitHubRepoSlug('ssh://git@github.com/AMDL-Web/apple-music-downloader'), 'AMDL-Web/apple-music-downloader');
});

function initTempGitRepo(t, files) {
  const root = mkdtempSync(join(tmpdir(), 'amdl-gate-test-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const git = (args) => execFileSync('git', args, { cwd: root, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim();
  git(['init', '-q', '-b', 'main']);
  git(['config', 'user.name', 'Test']);
  git(['config', 'user.email', 'test@example.com']);
  git(['config', 'commit.gpgsign', 'false']);
  for (const [rel, body] of Object.entries(files)) {
    const abs = join(root, rel);
    mkdirSync(path.dirname(abs), { recursive: true });
    writeFileSync(abs, body, 'utf8');
  }
  git(['add', '.']);
  git(['commit', '-q', '-m', 'init']);
  git(['update-ref', 'refs/remotes/origin/main', git(['rev-parse', 'HEAD'])]);
  return { root, git };
}

test('ui-tree fingerprints normalize subdir cwd, fail closed on empty UI trees, and match committed symlinks', {
  skip: process.platform === 'win32',
}, (t) => {
  const { root, git } = initTempGitRepo(t, { 'README.md': '# empty\n' });
  assert.equal(computeWorkingTreeUiGpuFingerprint(root), null);
  assert.equal(computeCommitUiGpuFingerprint('HEAD', root), null);

  mkdirSync(join(root, 'apps/desktop/internal/ui'), { recursive: true });
  writeFileSync(join(root, 'apps/desktop/internal/ui/home.go'), 'package ui\n');
  git(['add', '.']);
  git(['commit', '-q', '-m', 'add ui']);

  const sub = join(root, 'apps/desktop');
  const rootHead = computeCommitUiGpuFingerprint('HEAD', root);
  assert.match(rootHead || '', /^[0-9a-f]{64}$/);
  assert.equal(computeWorkingTreeUiGpuFingerprint(sub), rootHead);
  assert.equal(computeCommitUiGpuFingerprint('HEAD', sub), rootHead);

  writeFileSync(join(root, 'apps/desktop/internal/ui/home.go'), 'package ui // edited\n');
  assert.equal(computeWorkingTreeUiGpuFingerprint(sub), computeWorkingTreeUiGpuFingerprint(root));
  assert.notEqual(computeWorkingTreeUiGpuFingerprint(sub), computeCommitUiGpuFingerprint('HEAD', sub));

  writeFileSync(join(root, 'apps/desktop/internal/ui/home.go'), 'package ui\n');
  symlinkSync('home.go', join(root, 'apps/desktop/internal/ui/link.go'));
  symlinkSync('missing.go', join(root, 'apps/desktop/internal/ui/dangling.go'));
  git(['add', 'apps/desktop/internal/ui/link.go', 'apps/desktop/internal/ui/dangling.go']);
  git(['commit', '-q', '-m', 'add ui symlinks']);
  const symHead = computeCommitUiGpuFingerprint('HEAD', root);
  assert.equal(computeWorkingTreeUiGpuFingerprint(root), symHead);
  assert.equal(computeWorkingTreeUiGpuFingerprint(sub), symHead);

  unlinkSync(join(root, 'apps/desktop/internal/ui/link.go'));
  symlinkSync('other.go', join(root, 'apps/desktop/internal/ui/link.go'));
  assert.notEqual(computeWorkingTreeUiGpuFingerprint(root), symHead);
});

test('isHardwareRenderer, v2 stamps, and publishGpuVisualStatus block software/stale/laundered reuse while preserving matching scoped publish', async (t) => {
  for (const hw of [
    'Vulkan (NVIDIA GeForce RTX 5080)',
    'Vulkan (AMD Ryzen 9 9900X 12-Core Processor (RADV RAPHAEL_MENDOCINO))',
    'Vulkan (Intel(R) Iris(R) Xe Graphics (ADL GT2))',
    'Metal (Apple M4 Max)',
    'Direct3D 11 (NVIDIA GeForce RTX 4070)',
  ]) assert.equal(gate.isHardwareRenderer(hw), true, hw);

  for (const sw of [
    '', '   ', null, 'CPU', 'cpu', 'Vulkan ()', 'Direct3D 11 ()',
    'Vulkan (llvmpipe (LLVM 19.1.7, 256 bits))', 'Vulkan (lavapipe)',
    'Vulkan (SwiftShader Device (Subzero))', 'Vulkan (softpipe)',
    'Direct3D 11 (Microsoft Basic Render Driver)', 'Direct3D 11 (WARP)', 'Mesa Offscreen',
  ]) assert.equal(gate.isHardwareRenderer(sw), false, String(sw));

  assert.throws(() => formatGpuVisualStatusDescription({ gpu: 'CPU', fingerprint: SAMPLE_FP }), /non-hardware/i);
  assert.throws(() => formatGpuVisualStatusDescription({ gpu: 'Vulkan (llvmpipe)', fingerprint: SAMPLE_FP }), /non-hardware/i);
  assert.equal(formatGpuVisualStatusDescription({ gpu: '', fingerprint: SAMPLE_FP }), 'Verified on local hardware GPU (ui-tree=0123456789abcdef)');

  const { root, git } = initTempGitRepo(t, {
    'go.mod': 'module amdl\n\ngo 1.25\n',
    'scripts/ui-preview.sh': '#!/usr/bin/env bash\necho ok\n',
    '.github/scripts/gpu-visual-diff.mjs': '// v1\n',
    'apps/desktop/internal/ui/home.go': 'package ui\n',
  });
  const snapshotOpts = {
    listGoDeps: () => ({
      ok: true,
      goEnv: { GOOS: 'linux', GOARCH: 'amd64', CGO_ENABLED: '1', GOWORK: 'off', GOVERSION: 'go1.27.5', GOMODCACHE: '/x', GOROOT: '/y', GOEXPERIMENT: '', GOTOOLCHAIN: 'local', GOFLAGS: '' },
      packages: [{ ImportPath: 'amdl/apps/desktop/internal/ui', Dir: join(root, 'apps/desktop/internal/ui') }],
    }),
    probeGpuEnv: () => ({ ok: true, fingerprint: 'gpu:rtx5080' }),
    probeTools: () => ({ ok: true, fingerprint: 'tools:v1' }),
    probeFonts: () => ({ ok: true, fingerprint: 'fonts:v1' }),
  };

  assert.equal(recordUiGpuVerificationStamp('verify-gpu', { cwd: root, gpu: 'CPU' }), false);
  assert.equal(recordUiGpuVerificationStamp('verify-gpu', { cwd: root, gpu: 'Vulkan (llvmpipe)' }), false);
  assert.equal(recordUiGpuVerificationStamp('verify-gpu', { cwd: root, gpu: '' }), false);

  const baseEnv = { ...process.env, AMDL_SKIP_GPU_TESTS: '', AMDL_SKIP_GPU_BANDING: '', AMDL_GPU_DIFF_ALLOW: '', AMDL_GPU_DIFF_MIN_COV: '' };
  async function seedValid(env) {
    const snap = await computeVerifyGpuSnapshot({ cwd: root, env, ...snapshotOpts });
    assert.equal(snap.ok, true, snap.reason);
    const at = new Date().toISOString();
    assert.equal(recordUiGpuVerificationStamp('verify-gpu', {
      cwd: root, gpu: 'Vulkan (NVIDIA GeForce RTX 5080)', expectedFingerprint: snap.uiTreeFingerprint,
      snapshotKey: snap.key, baseRef: snap.baseRef, baseSha: snap.baseSha,
      minDiffCoverage: snap.minDiffCoverage, allowDesktopDiff: snap.allowDesktopDiff, at,
    }), true);
    const cacheDir = resolveVerifyGpuCacheDir(root, env);
    assert.equal(writeVerifiedGpuCacheEntry(cacheDir, {
      version: 1, schema: VERIFY_GPU_CACHE_SCHEMA, key: snap.key, status: 'passed', complete: true, degraded: false, skipped: false,
      gpu: 'Vulkan (NVIDIA GeForce RTX 5080)', baseRef: snap.baseRef, baseSha: snap.baseSha, uiTreeFingerprint: snap.uiTreeFingerprint,
      minDiffCoverage: snap.minDiffCoverage, allowDesktopDiff: snap.allowDesktopDiff, verifiedAt: at,
      checks: { gpuMotion: 'passed', gpuBanding: 'passed', gpuBandingScenes: 8, gpuVisualDiff: 'passed', gpuVisualDiffMode: 'base-vs-head', gpuVisualDiffScenes: 20, gpuVisualDiffPass: 20, gpuVisualDiffNew: 0, gpuVisualDiffIgnored: 0, gpuVisualDiffChanged: 0, gpuVisualDiffFail: 0 },
      diffSummary: 'total=20', diffWarnings: [], diffChanged: [],
    }), true);
    return { snap, cacheDir };
  }

  let verifyCalls = 0;
  const posted = [];
  const runPub = (env, extra = {}) => {
    verifyCalls = 0;
    posted.length = 0;
    return gate.publishGpuVisualStatus({
      cwd: root, env, repo: 'example/isolated', snapshotOpts,
      runForcedVerify: async () => { verifyCalls++; return { status: 99 }; },
      postStatus: (repo, sha, payload) => posted.push({ repo, sha, payload }),
      rerunFailedCi: () => {}, log: () => {}, ...extra,
    });
  };

  // Fresh valid v2 stamp + cache is reused directly.
  await seedValid(baseEnv);
  assert.equal((await runPub(baseEnv)).published, true);
  assert.equal(verifyCalls, 0);
  assert.equal(posted.length, 1);

  // Invalid policy env fails before verify or publish.
  for (const extra of [{ AMDL_GPU_DIFF_MIN_COV: '0' }, { AMDL_GPU_DIFF_MIN_COV: 'abc' }, { AMDL_GPU_DIFF_ALLOW: 'desktop' }]) {
    await assert.rejects(() => runPub({ ...baseEnv, ...extra }));
    assert.equal(verifyCalls, 0);
  }

  // Allowlisted stamp cannot be laundered into strict publish, but IS reused on matching scoped publish.
  const allowEnv = { ...baseEnv, AMDL_GPU_DIFF_ALLOW: 'album-detail-1280' };
  await seedValid(allowEnv);
  assert.equal((await runPub(baseEnv)).published, false);
  assert.equal(verifyCalls, 1);
  assert.equal((await runPub(allowEnv)).published, true);
  assert.equal(verifyCalls, 0);

  // Gate script edit, go.mod bump, or origin/main move invalidates stale v2 stamp.
  for (const mutate of [
    () => { writeFileSync(join(root, '.github/scripts/gpu-visual-diff.mjs'), '// v2\n'); git(['add', '.']); git(['commit', '-q', '-m', 'script']); },
    () => { writeFileSync(join(root, 'go.mod'), 'module amdl\n\ngo 1.25\n// bump\n'); git(['add', '.']); git(['commit', '-q', '-m', 'gomod']); },
    () => { git(['commit', '--allow-empty', '-q', '-m', 'base']); git(['update-ref', 'refs/remotes/origin/main', git(['rev-parse', 'HEAD'])]); },
  ]) {
    await seedValid(baseEnv);
    mutate();
    assert.equal((await runPub(baseEnv)).published, false);
    assert.equal(verifyCalls, 1);
  }

  // Missing cache, forged CPU/legacy stamps, and non-HEAD target all fail closed.
  const { snap, cacheDir } = await seedValid(baseEnv);
  rmSync(join(cacheDir, `${snap.key}.json`), { force: true });
  assert.equal((await runPub(baseEnv)).published, false);
  assert.equal(verifyCalls, 1);

  for (const forged of [{ fingerprint: snap.uiTreeFingerprint, gpu: 'CPU' }, { fingerprint: snap.uiTreeFingerprint }, { version: 1, fingerprint: snap.uiTreeFingerprint, gpu: 'Vulkan (RTX 5080)' }]) {
    writeFileSync(join(root, '.git', UI_GPU_STAMP_FILENAME), JSON.stringify({ version: 1, stamps: [forged] }));
    await assert.rejects(() => runPub(baseEnv, { runForcedVerify: async () => { verifyCalls++; return { status: 0 }; } }), /no valid matching stamp/i);
    assert.equal(posted.length, 0);
  }
  await seedValid(baseEnv);
  await assert.rejects(() => runPub(baseEnv, { shaArg: git(['rev-parse', 'HEAD~1']) }), /working tree does not match/i);
});
