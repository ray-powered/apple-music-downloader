import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

import { parseArgs as parseGpuVisualDiffArgs } from './gpu-visual-diff.mjs';
import * as verifyChanged from './verify-changed.mjs';
import {
  buildGpuVisualDiffArgs,
  buildPackageGraph,
  computeUiGpuFingerprintFromEntries,
  computeWorkingTreeUiGpuFingerprint,
  DEFAULT_GPU_DIFF_MIN_COVERAGE,
  DEFAULT_GPU_DIFF_MIN_STMTS,
  DESKTOP_UI_PKG,
  DESKTOP_UI_TEST_SHARDS,
  gitBlobSha1,
  isUiGpuStampFile,
  needsWaitExample,
  parseGoListJson,
  parseGpuDiffAllowList,
  parseGpuVisualDiffSummary,
  planGoTestInvocations,
  planVerification,
} from './verify-changed.mjs';

test('wait examples target new sleeps, not old calls, comments or virtual clock ticks', () => {
  const sleep = '\ttime.Sleep(10 * time.Millisecond)';
  assert.ok(needsWaitExample(sleep));
  assert.ok(needsWaitExample(`func TestNew() {\n${sleep}\n}`, sleep));
  assert.ok(!needsWaitExample(sleep, 'checkStatus()'));
  assert.ok(!needsWaitExample(`// ${sleep}`));
  assert.ok(!needsWaitExample(`import "testing/synctest"\n${sleep}`, sleep));
});

const SAMPLE_GRAPH = buildPackageGraph([
  { ImportPath: 'amdl/internal/api', TestGoFiles: ['library_test.go'] },
  { ImportPath: 'amdl/internal/jobs', TestGoFiles: ['records_test.go'] },
  { ImportPath: 'amdl/internal/client', TestGoFiles: ['client_test.go'] },
  { ImportPath: 'amdl/internal/media', Imports: [], TestGoFiles: ['enhanced_test.go'] },
  { ImportPath: 'amdl/internal/server', Imports: ['amdl/internal/media'], TestGoFiles: ['server_test.go'] },
  { ImportPath: 'amdl/internal/capability', Imports: [], TestGoFiles: ['capability_test.go'] },
  { ImportPath: 'amdl/internal/themes', Imports: [], TestGoFiles: ['themes_test.go'] },
  { ImportPath: 'amdl/apps/desktop/internal/brand', Imports: [], TestGoFiles: ['brand_test.go'] },
  { ImportPath: 'amdl/apps/desktop/internal/shell', Imports: ['amdl/apps/desktop/internal/brand'], TestGoFiles: ['shell_test.go'] },
  { ImportPath: 'amdl/apps/desktop/internal/updater', Imports: [], TestGoFiles: ['updater_test.go'] },
  { ImportPath: 'amdl/apps/desktop/internal/store', TestImports: ['amdl/internal/api', 'amdl/internal/jobs'], TestGoFiles: ['jobs_test.go'] },
  { ImportPath: 'amdl/apps/desktop/internal/listening', Imports: ['amdl/internal/server'], TestGoFiles: ['listening_test.go'] },
  { ImportPath: 'amdl/apps/desktop/internal/ui', Imports: ['amdl/apps/desktop/internal/brand', 'amdl/apps/desktop/internal/shell', 'amdl/apps/desktop/internal/listening', 'amdl/apps/desktop/internal/updater', 'amdl/apps/desktop/internal/store', 'amdl/internal/themes'], TestGoFiles: ['ui_test.go'] },
  { ImportPath: 'amdl/apps/desktop/internal/golden', Imports: ['amdl/apps/desktop/internal/ui'], TestGoFiles: ['golden_test.go'] },
  { ImportPath: 'amdl/apps/desktop/internal/app', Imports: ['amdl/apps/desktop/internal/ui'], TestGoFiles: ['app_test.go'] },
  { ImportPath: 'amdl/apps/desktop/web/build', Imports: [], TestGoFiles: ['main_test.go'] },
  { ImportPath: 'amdl/apps/desktop', Imports: ['amdl/apps/desktop/internal/app'], TestGoFiles: ['main_test.go'] },
  { ImportPath: 'amdl/apps/desktop/locales', Imports: [], TestGoFiles: ['locales_test.go'] },
  { ImportPath: 'amdl/tools/repocheck', Imports: [], TestGoFiles: ['arch_test.go'] },
]);

const FAKE_GLOBS = {
  '.github/scripts/issue-intake/*.test.mjs': ['.github/scripts/issue-intake/issue-intake.test.mjs'],
  '.github/scripts/*.test.mjs': ['.github/scripts/changed-paths.test.mjs', '.github/scripts/verify-changed.test.mjs'],
  '.claude/hooks/*.test.mjs': ['.claude/hooks/guard-commands.test.mjs'],
  'apps/desktop/*.test.mjs': ['apps/desktop/mygo.config.test.mjs'],
  'apps/desktop/web/build/*.test.mjs': ['apps/desktop/web/build/boot.test.mjs', 'apps/desktop/web/build/browser_fs.test.mjs'],
  'apps/console/jstest/*.test.mjs': ['apps/console/jstest/route.test.mjs'],
  'apps/site/*.test.mjs': ['apps/site/build.test.mjs'],
  'deploy/install/*.test.mjs': ['deploy/install/install.test.mjs'],
  'deploy/packaging/*.test.mjs': ['deploy/packaging/render.test.mjs'],
};

const resolveGlob = (pattern) => FAKE_GLOBS[pattern] || [];

test('parseGoListJson decodes concatenated JSON objects with braces inside strings', () => {
  const raw = '{"ImportPath":"amdl/a","Doc":"a { b }"}\n{"ImportPath":"amdl/b"}\n';
  assert.deepEqual(
    parseGoListJson(raw).map((p) => p.ImportPath),
    ['amdl/a', 'amdl/b'],
  );
});

test('light-only docs or site edits skip Go vet/lint and run only repocheck + matching Node suites', () => {
  const docsPlan = planVerification(['docs/guide.md'], SAMPLE_GRAPH, { resolveGlob });
  assert.equal(docsPlan.mode, 'light');
  assert.deepEqual(docsPlan.testRunPkgs, ['./tools/repocheck']);
  assert.ok(!docsPlan.uiBehaviorTests?.length);
  assert.deepEqual(docsPlan.nodeTestFiles, []);
  assert.equal(docsPlan.vetCrossOS, false);

  const intakePlan = planVerification(['.github/scripts/issue-intake/publish.mjs'], SAMPLE_GRAPH, { resolveGlob });
  assert.equal(intakePlan.mode, 'light');
  assert.deepEqual(intakePlan.nodeTestFiles, ['.github/scripts/issue-intake/issue-intake.test.mjs']);
  assert.equal(intakePlan.nodeTestEnv.AMDL_SANDBOX_BWRAP_TEST, '1');
  assert.equal(intakePlan.lintWorkflows, false);
  assert.deepEqual(intakePlan.lintShellFiles, []);
});

test('workflow and shell script edits trigger workflow and shell linting in light and scoped modes', () => {
  const wfPlan = planVerification(['.github/workflows/issue-intake.yml'], SAMPLE_GRAPH, { resolveGlob });
  assert.equal(wfPlan.mode, 'light');
  assert.equal(wfPlan.lintWorkflows, true);
  assert.equal(wfPlan.lintReleaseNotes, false);
  assert.deepEqual(wfPlan.lintShellFiles, []);

  const notesPlan = planVerification(['.github/release-notes/v2.8.0.md'], SAMPLE_GRAPH, { resolveGlob });
  assert.equal(notesPlan.mode, 'light');
  assert.equal(notesPlan.lintReleaseNotes, true);
  assert.deepEqual(notesPlan.testRunPkgs, ['./tools/repocheck']);

  const lightShellPlan = planVerification(['.claude/hooks/session-start.sh', 'apps/console/e2e/docker.sh'], SAMPLE_GRAPH, { resolveGlob });
  assert.equal(lightShellPlan.mode, 'light');
  assert.equal(lightShellPlan.lintWorkflows, false);
  assert.deepEqual(lightShellPlan.lintShellFiles, ['.claude/hooks/session-start.sh', 'apps/console/e2e/docker.sh']);

  const scopedBothPlan = planVerification([
    'internal/media/enhanced.go',
    '.github/workflows/upstream-watch.yml',
    '.claude/hooks/session-start.sh',
  ], SAMPLE_GRAPH, { resolveGlob });
  assert.equal(scopedBothPlan.mode, 'scoped');
  assert.equal(scopedBothPlan.lintWorkflows, true);
  assert.deepEqual(scopedBothPlan.lintShellFiles, ['.claude/hooks/session-start.sh']);
});

test('business inputs reaching UI replace its compile-only check and keep golden compile-only', () => {
  for (const file of ['internal/api/openapi.yaml', 'internal/api/library.go', 'internal/jobs/records.go',
    'internal/media/enhanced.go', 'apps/desktop/internal/store/jobs.go']) {
    const plan = planVerification([file], SAMPLE_GRAPH, { resolveGlob });
    assert.equal(plan.gpuVisual, false, file);
    assert.deepEqual(plan.testCompileOnlyPkgs, ['./apps/desktop/internal/golden'], file);
    assert.ok(plan.uiBehaviorTests.includes('TestPost28RedownloadPreviewAndExecutionParity'), file);
    assert.ok(!plan.testRunPkgs.includes(DESKTOP_UI_PKG), file);
    assert.ok(!plan.testRunPkgs.includes('./apps/desktop/internal/golden'), file);
  }
  const plan = planVerification(['internal/media/enhanced.go'], SAMPLE_GRAPH, { resolveGlob });
  assert.equal(plan.mode, 'scoped');
  assert.equal(plan.vetCrossOS, true);
  assert.equal(plan.vetWasm, true);
  assert.ok(plan.testRunPkgs.includes('./internal/media'));
  assert.ok(plan.testRunPkgs.includes('./internal/server'));
  assert.ok(plan.testRunPkgs.includes('./tools/repocheck'));
  assert.deepEqual(plan.nodeTestFiles, []);
});

test('test-only and unrelated edits cannot promote UI through another changed package', () => {
  for (const file of ['internal/jobs/records_test.go', 'internal/jobs/testdata/sample.go',
    'apps/desktop/internal/store/jobs_test.go', 'internal/api/README.md', 'internal/api/doc.go', 'internal/client/client.go']) {
    // In this graph the client has no path to UI, but updater does.
    const plan = planVerification([file, 'apps/desktop/internal/updater/github.go'], SAMPLE_GRAPH, { resolveGlob });
    assert.ok(!plan.uiBehaviorTests?.length, file);
    assert.deepEqual(plan.testCompileOnlyPkgs, ['./apps/desktop/internal/golden', DESKTOP_UI_PKG], file);
  }
});

test('runPlan executes one exact UI selection and requires every test to pass without skips', async () => {
  const plan = planVerification(['internal/jobs/records.go', 'internal/api/openapi.yaml'], SAMPLE_GRAPH, { resolveGlob });
  assert.ok(plan.uiBehaviorTests?.length > 1);
  const [first, ...rest] = plan.uiBehaviorTests;
  const event = (Test, Action = 'pass') => JSON.stringify({ Package: 'amdl/apps/desktop/internal/ui', Test, Action });
  const passes = [...plan.uiBehaviorTests.map((name) => event(name)), event(undefined)];
  const calls = [];
  let errors = '';
  const run = (events, code = 0) => verifyChanged.runPlan({
    ...plan, fmtFiles: [], vetHostPkgs: [], vetCrossOS: false, vetWasm: false, mygoVet: false,
    i18nCheck: false, lintPkgs: [], nodeTestFiles: [],
  }, {
    writeErr: (s) => { errors += s; },
    runCmd: async (label, cmd, args, opts) => {
      calls.push({ args, opts });
      return args.includes(DESKTOP_UI_PKG)
        ? { label, code, ms: 1, output: events.join('\n') }
        : { label, code: 0, ms: 1, output: '' };
    },
  });
  assert.equal(await run(passes), 0);
  assert.equal(calls.length, 3);
  assert.deepEqual(calls[0].args.slice(-plan.testRunPkgs.length), plan.testRunPkgs);
  assert.equal(calls[0].opts, undefined);
  const ui = calls.find(({ args }) => args.includes(DESKTOP_UI_PKG));
  assert.equal(ui.opts.capture, true);
  assert.deepEqual(ui.args.slice(-5), ['-count=1', '-json', '-run', `^(${plan.uiBehaviorTests.join('|')})$`, DESKTOP_UI_PKG]);
  assert.deepEqual(calls.find(({ args }) => args.includes('^$')).args.slice(-3), ['-run', '^$', './apps/desktop/internal/golden']);
  assert.equal(await run([event(undefined)]), 1);
  errors = '';
  assert.equal(await run([...rest.map((name) => event(name)), event(`${first}/child`)]), 1);
  assert.match(errors, new RegExp(first));
  assert.equal(await run([...passes, event(`${first}/child`, 'skip')]), 1);
  assert.equal(await run([...passes, '{invalid']), 1);
  assert.equal(await run(['compiler diagnostic'], 2), 2);
  assert.match(errors, /compiler diagnostic/);
});

test('desktop non-UI edits (updater) skip executing ui/golden while keeping desktop vet and compile-only checks', () => {
  const plan = planVerification(['apps/desktop/internal/updater/github.go'], SAMPLE_GRAPH, { resolveGlob });
  assert.equal(plan.mode, 'scoped');
  assert.equal(plan.vetCrossOS, false);
  assert.equal(plan.vetWasm, true);
  assert.equal(plan.mygoVet, true);
  assert.equal(plan.i18nCheck, true);
  assert.ok(plan.testRunPkgs.includes('./apps/desktop/internal/updater'));
  assert.ok(plan.testRunPkgs.includes('./apps/desktop/internal/app'));
  assert.ok(!plan.uiBehaviorTests?.length);
  assert.deepEqual(plan.testCompileOnlyPkgs, ['./apps/desktop/internal/golden', './apps/desktop/internal/ui']);
});

test('desktop UI, brand, theme, and locale edits execute heavy UI/golden tests and skip backend cross-OS vet', () => {
  const mixed = planVerification(['internal/jobs/records.go', 'apps/desktop/internal/ui/home.go'], SAMPLE_GRAPH, { resolveGlob });
  assert.equal(mixed.gpuVisual, true);
  assert.ok(!mixed.uiBehaviorTests?.length);
  assert.ok(mixed.testRunPkgs.includes(DESKTOP_UI_PKG));
  assert.ok(mixed.testRunPkgs.includes('./apps/desktop/internal/golden'));
  for (const file of [
    'apps/desktop/internal/ui/flight_parts.go',
    'apps/desktop/internal/brand/brand.go',
    'apps/desktop/internal/brand/assets/mark-dark.png',
    'apps/desktop/internal/app/gpu_motion_test.go',
    'apps/desktop/internal/app/preview.go',
    'apps/desktop/locales/en.json',
    'internal/themes/palette.go',
  ]) {
    const plan = planVerification([file], SAMPLE_GRAPH, { resolveGlob });
    assert.equal(plan.mode, 'scoped', file);
    assert.equal(plan.gpuVisual, true, file);
    if (file.startsWith('apps/desktop/internal/app/')) {
      assert.ok(plan.testRunPkgs.includes('./apps/desktop/internal/app'), file);
    } else {
      assert.ok(plan.testRunPkgs.includes('./apps/desktop/internal/ui'), file);
      assert.ok(plan.testRunPkgs.includes('./apps/desktop/internal/golden'), file);
    }
    assert.deepEqual(plan.testCompileOnlyPkgs, [], file);
  }
});

test('desktop web build edits run apps/desktop/web/build Node tests in scoped mode', () => {
  for (const file of ['apps/desktop/web/build/main.go', 'apps/desktop/web/build/page/browser-fs.js']) {
    const plan = planVerification([file], SAMPLE_GRAPH, { resolveGlob });
    assert.equal(plan.mode, 'scoped', file);
    assert.deepEqual(plan.nodeTestFiles, ['apps/desktop/web/build/boot.test.mjs', 'apps/desktop/web/build/browser_fs.test.mjs'], file);
  }
});

test('capability edits also run apps/site tests because site validates MCP tools against capability.go', () => {
  const plan = planVerification(['internal/capability/capability.go'], SAMPLE_GRAPH, { resolveGlob });
  assert.equal(plan.mode, 'scoped');
  assert.deepEqual(plan.nodeTestFiles, ['apps/site/build.test.mjs']);
});

test('site checks follow the shared screenshots, downloads and demo origin', () => {
  for (const file of ['docs/assets/desktop-player.webp', 'README.md', 'README.zh-CN.md', 'workers/web/profiles/demo.json']) {
    const plan = planVerification([file], SAMPLE_GRAPH, { resolveGlob });
    assert.ok(plan.mode === 'full' || plan.nodeTestFiles.includes('apps/site/build.test.mjs'), file);
  }
});

test('global build/gate files and unknown change sets fall back to full make verify', () => {
  assert.equal(planVerification(['go.mod'], SAMPLE_GRAPH, { resolveGlob }).mode, 'full');
  assert.equal(planVerification(['Makefile'], SAMPLE_GRAPH, { resolveGlob }).mode, 'full');
  assert.match(planVerification(['scripts/ui-preview.sh'], SAMPLE_GRAPH, { resolveGlob }).reason, /global build\/gate file/);
  for (const file of ['scripts/verify-changed.mjs', 'scripts/ci-gate.mjs', 'scripts/windows-tests.mjs',
    'scripts/resolve-release-gates.mjs', 'workflows/release.yml', 'actions/go/action.yml']) {
    assert.equal(planVerification([`.github/${file}`], SAMPLE_GRAPH, { resolveGlob }).mode, 'full', file);
  }
  assert.equal(planVerification([], SAMPLE_GRAPH, { resolveGlob, unknownChanges: true }).mode, 'full');
  assert.equal(planVerification(['docs/guide.md'], SAMPLE_GRAPH, { resolveGlob, forceFull: true }).mode, 'full');
  assert.equal(planVerification([], SAMPLE_GRAPH, { resolveGlob }).mode, 'noop');
});

test('UI/GPU stamp file filter covers desktop UI/golden/motion/theme/preview inputs and skips docs or non-UI tests', () => {
  for (const f of [
    'apps/desktop/internal/ui/home.go',
    'apps/desktop/internal/ui/home_test.go',
    'apps/desktop/internal/golden/golden_test.go',
    'apps/desktop/internal/motion/spring.go',
    'apps/desktop/internal/widgets/backdrop.go',
    'apps/desktop/internal/app/preview.go',
    'apps/desktop/internal/app/gpu_motion_test.go',
    'apps/desktop/locales/en.json',
    'internal/themes/palette.go',
  ]) {
    assert.equal(isUiGpuStampFile(f), true, f);
  }
  for (const f of [
    'apps/desktop/internal/app/player_test.go',
    'internal/themes/themes_test.go',
    'internal/api/server.go',
    'README.md',
  ]) {
    assert.equal(isUiGpuStampFile(f), false, f);
  }
});

test('working-tree UI/GPU fingerprint matches committed git ls-tree blob hashes identically', () => {
  assert.equal(gitBlobSha1(Buffer.from('hello\n')), 'ce013625030ba8dba906f756967f9e9ca394464a');

  const tmp = mkdtempSync(path.join(os.tmpdir(), 'amdl-ui-fp-test-'));
  try {
    execFileSync('git', ['init', '-q'], { cwd: tmp });
    mkdirSync(path.join(tmp, 'apps/desktop/internal/ui'), { recursive: true });
    mkdirSync(path.join(tmp, 'internal/api'), { recursive: true });
    writeFileSync(path.join(tmp, 'apps/desktop/internal/ui/home.go'), 'package ui\n');
    writeFileSync(path.join(tmp, 'internal/api/server.go'), 'package api\n');

    // Before commit (untracked UI file), working-tree fingerprint already hashes home.go.
    const preCommitFp = computeWorkingTreeUiGpuFingerprint(tmp);
    assert.ok(preCommitFp && /^[a-f0-9]{64}$/.test(preCommitFp));

    execFileSync('git', ['add', '.'], { cwd: tmp });
    execFileSync('git', ['-c', 'user.name=t', '-c', 'user.email=t@e', '-c', 'commit.gpgsign=false', 'commit', '-q', '-m', 'init'], { cwd: tmp });

    const lsTreeFp = () => {
      const raw = execFileSync('git', ['ls-tree', '-r', '-z', 'HEAD'], { cwd: tmp, encoding: 'utf8' });
      const entries = [];
      for (const rec of raw.split('\0')) {
        if (!rec) continue;
        const tab = rec.indexOf('\t');
        const meta = rec.slice(0, tab).split(' ');
        const rel = rec.slice(tab + 1);
        if (meta[1] === 'blob' && isUiGpuStampFile(rel)) {
          entries.push({ path: rel, blobSha: meta[2] });
        }
      }
      return computeUiGpuFingerprintFromEntries(entries);
    };

    // Working-tree fingerprint before commit === committed git ls-tree fingerprint!
    assert.equal(preCommitFp, lsTreeFp());
    assert.equal(computeWorkingTreeUiGpuFingerprint(tmp), lsTreeFp());

    // Uncommitted edit to UI file changes working-tree fingerprint immediately.
    writeFileSync(path.join(tmp, 'apps/desktop/internal/ui/home.go'), 'package ui // edited\n');
    assert.notEqual(computeWorkingTreeUiGpuFingerprint(tmp), lsTreeFp());
  } finally {
    rmSync(tmp, { recursive: true, force: true });
  }
});

test('parseGpuVisualDiffSummary extracts V2/V3 timings, scene counts, warnings, and changed rows', () => {
  const out = [
    'gpu-visual-diff (base-vs-head) · Base: origin/main (50c476d0) · Head: working-tree',
    '  Timings: compile(parallel)=6.10s · GPU head=3200ms base=3150ms · diff=900ms · total=10.40s',
    '  Scenes:  total=116 (PASS=115, NEW=0, IGNORED=0, CHANGED=1, FAIL=0)',
    '  warn: unused --ignore pattern(s) matched 0 scenes: foo',
    '  [CHANGED] home-idle-1280 (desktop) px=0.120% (120)',
  ].join('\n');
  const parsed = parseGpuVisualDiffSummary(out);
  assert.match(parsed.summary, /compile\(parallel\)=6\.10s/);
  assert.match(parsed.summary, /total=116/);
  assert.deepEqual(parsed.warnings, ['warn: unused --ignore pattern(s) matched 0 scenes: foo']);
  assert.deepEqual(parsed.changed, ['[CHANGED] home-idle-1280 (desktop) px=0.120% (120)']);
});

test('buildGpuVisualDiffArgs enforces strict desktop drift and diff coverage on base-vs-head and skips both on self-only', () => {
  assert.deepEqual(
    buildGpuVisualDiffArgs('/tmp/gpu-visual-diff.mjs', { baseRef: 'origin/main' }),
    [
      '/tmp/gpu-visual-diff.mjs',
      '--scenes', 'desktop',
      '--base', 'origin/main',
      '--strict-desktop',
      '--min-diff-coverage', String(DEFAULT_GPU_DIFF_MIN_COVERAGE),
      '--min-diff-stmts', String(DEFAULT_GPU_DIFF_MIN_STMTS),
    ],
  );
  assert.deepEqual(
    buildGpuVisualDiffArgs('/tmp/gpu-visual-diff.mjs', {
      baseRef: 'origin/main',
      minDiffCoverage: 0,
      allowDesktopDiff: ['album-detail-1280', 'settings-cdn-1048'],
    }),
    [
      '/tmp/gpu-visual-diff.mjs',
      '--scenes', 'desktop',
      '--base', 'origin/main',
      '--strict-desktop',
      '--ignore', 'album-detail-1280,settings-cdn-1048',
    ],
  );
  assert.deepEqual(
    buildGpuVisualDiffArgs('/tmp/gpu-visual-diff.mjs', { baseRef: 'origin/main', strictDesktop: false, minDiffCoverage: 0 }),
    ['/tmp/gpu-visual-diff.mjs', '--scenes', 'desktop', '--base', 'origin/main'],
  );
  assert.deepEqual(
    buildGpuVisualDiffArgs('/tmp/gpu-visual-diff.mjs', { baseRef: null }),
    ['/tmp/gpu-visual-diff.mjs', '--scenes', 'desktop', '--self-only'],
  );
});

test('parseGpuDiffAllowList accepts scoped scene IDs/tags and rejects blanket desktop wildcards', () => {
  assert.deepEqual(parseGpuDiffAllowList(''), []);
  assert.deepEqual(parseGpuDiffAllowList(' album-detail-1280 , settings-cdn-1048 '), ['album-detail-1280', 'settings-cdn-1048']);
  for (const bad of ['desktop', 'DESKTOP', 'all', '*', 'screen', 'action', 'settings-auto', 'roundtrip', 'core', 'album-detail-1280,screen']) {
    assert.throws(() => parseGpuDiffAllowList(bad), /blanket pattern/);
  }
});

test('parseGpuDiffMinCoverage and buildGpuVisualDiffArgs enforce valid bounds and real gpu-visual-diff CLI flags', () => {
  const { parseGpuDiffMinCoverage } = verifyChanged;
  assert.equal(typeof parseGpuDiffMinCoverage, 'function');
  assert.deepEqual(parseGpuDiffMinCoverage(undefined), { value: DEFAULT_GPU_DIFF_MIN_COVERAGE, degraded: false });
  assert.deepEqual(parseGpuDiffMinCoverage(' 35 '), { value: 35, degraded: false });
  assert.deepEqual(parseGpuDiffMinCoverage('0', { allowZero: true }), { value: 0, degraded: true });
  assert.throws(() => parseGpuDiffMinCoverage('0', { allowZero: false }), /AMDL_GPU_DIFF_MIN_COV=0/);
  for (const bad of ['abc', '   ', '-5', '0.5', '101', '20%']) {
    assert.throws(() => parseGpuDiffMinCoverage(bad, { allowZero: true }), /Invalid AMDL_GPU_DIFF_MIN_COV/, bad);
  }
  for (const bad of [Number.NaN, -5, 0.5, 101, 'abc']) {
    assert.throws(() => buildGpuVisualDiffArgs('/tmp/gpu-visual-diff.mjs', { baseRef: 'origin/main', minDiffCoverage: bad }), /minDiffCoverage/i);
  }
  const args = buildGpuVisualDiffArgs('/tmp/gpu-visual-diff.mjs', {
    baseRef: 'origin/main', allowDesktopDiff: ['album-detail-1280'], outDir: '/tmp/amdl-diff-receipt',
  });
  const parsed = parseGpuVisualDiffArgs(args.slice(1));
  assert.equal(parsed.scenes, 'desktop');
  assert.equal(parsed.base, 'origin/main');
  assert.equal(parsed.strictDesktop, true);
  assert.deepEqual(parsed.ignore, ['album-detail-1280']);
  assert.equal(parsed.out, path.resolve('/tmp/amdl-diff-receipt'));
});

test('parseCliArgs and runPlan validate and propagate --base across --gpu, --gpu-auto, full, scoped, and Makefile', async () => {
  const { parseCliArgs, runPlan } = verifyChanged;
  assert.equal(typeof parseCliArgs, 'function');
  assert.equal(typeof runPlan, 'function');
  assert.deepEqual(parseCliArgs(['--gpu', '--base', 'feat/base']), { mode: 'gpu', base: 'feat/base', dryRun: false, all: false, files: null });
  assert.deepEqual(parseCliArgs(['--base=main', '--gpu-auto']), { mode: 'gpu-auto', base: 'main', dryRun: false, all: false, files: null });
  for (const bad of [['--base'], ['--base', ''], ['--base', '--dry-run'], ['--gpu', '--unknown'], ['--gpu', '--dry-run'], ['--gpu', '--gpu-auto']]) {
    assert.throws(() => parseCliArgs(bad), JSON.stringify(bad));
  }

  const fullCalls = [];
  assert.equal(await runPlan({ mode: 'full', reason: 'test', files: ['go.mod'] }, {
    baseRef: 'feat/base',
    runCmd: async (label, cmd, args) => { fullCalls.push({ label, cmd, args }); return { label, code: 0, ms: 1, output: '' }; },
  }), 0);
  assert.deepEqual(fullCalls, [{ label: 'make verify', cmd: 'make', args: ['verify', 'VERIFY_BASE=feat/base'] }]);

  const gpuCalls = [];
  const scopedPlan = {
    mode: 'scoped', reason: 'ui', files: [], fmtFiles: [], vetHostPkgs: [], vetCrossOS: false, vetWasm: false,
    mygoVet: false, i18nCheck: false, gpuVisual: true, lintPkgs: [], lintWorkflows: false, lintShellFiles: [],
    lintReleaseNotes: false, testRunPkgs: [], testCompileOnlyPkgs: [], nodeTestFiles: [], nodeTestEnv: {},
  };
  assert.equal(await runPlan(scopedPlan, {
    baseRef: 'feat/base',
    verifyGpu: async (required, { baseRef }) => {
      gpuCalls.push({ required, opts: { baseRef } });
      return 0;
    },
  }), 0);
  assert.deepEqual(gpuCalls, [{ required: false, opts: { baseRef: 'feat/base' } }]);

  const scriptPath = fileURLToPath(new URL('./verify-changed.mjs', import.meta.url));
  assert.notEqual(spawnSync(process.execPath, [scriptPath, '--gpu', '--unknown-flag'], { encoding: 'utf8' }).status, 0);
  if (process.platform !== 'win32') {
    const repoRoot = path.resolve(path.dirname(scriptPath), '../..');
    for (const [target, flag] of [['verify', '--gpu-auto'], ['verify-gpu', '--gpu']]) {
      const dry = spawnSync('make', ['-n', target, 'VERIFY_BASE=feat/custom'], { cwd: repoRoot, encoding: 'utf8' });
      assert.equal(dry.status, 0, dry.stderr);
      assert.match(dry.stdout, new RegExp(`verify-changed\\.mjs ${flag} --base "feat/custom"`));
    }
  }
});

test('runPlan annotates final summary when --gpu-auto skipped or degraded, and stays clean on verified pass', async () => {
  const { runPlan, runVerifyGpu } = verifyChanged;
  const scopedPlan = {
    mode: 'scoped', reason: 'ui', files: [], fmtFiles: [], vetHostPkgs: [], vetCrossOS: false, vetWasm: false,
    mygoVet: false, i18nCheck: false, gpuVisual: true, lintPkgs: [], lintWorkflows: false, lintShellFiles: [],
    lintReleaseNotes: false, testRunPkgs: [], testCompileOnlyPkgs: [], nodeTestFiles: [], nodeTestEnv: {},
  };
  const captureRunPlan = async (verifyGpu) => {
    const lines = [];
    const origLog = console.log;
    console.log = (...a) => lines.push(a.join(' '));
    try {
      const code = await runPlan(scopedPlan, { verifyGpu });
      return { code, lines };
    } finally {
      console.log = origLog;
    }
  };

  // Skipped via AMDL_SKIP_GPU_BANDING=1 keeps exit 0 (intentional policy) but marks the final line unstamped.
  const skipped = await captureRunPlan((req, opts) => runVerifyGpu(req, {
    ...opts,
    env: { ...process.env, AMDL_SKIP_GPU_TESTS: '', AMDL_SKIP_GPU_BANDING: '1' },
    log: () => {},
    error: () => {},
  }));
  assert.equal(skipped.code, 0);
  assert.match(skipped.lines.at(-1) || '', /verify-changed: passed in .*GPU skipped, unstamped/);

  // Normal verified pass keeps clean final summary without degraded/unstamped tag.
  const clean = await captureRunPlan(async () => 0);
  assert.equal(clean.code, 0);
  assert.match(clean.lines.at(-1) || '', /^verify-changed: passed in \d+\.\d{2}s$/);
});

test('a self-only receipt without a base cannot stamp an automatic or strict run', async (t) => {
  const cwd = mkdtempSync(path.join(os.tmpdir(), 'amdl-no-base-'));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  const { runPlan, runVerifyGpu } = verifyChanged;
  const scopedPlan = {
    mode: 'scoped', reason: 'ui', files: [], fmtFiles: [], vetHostPkgs: [], vetCrossOS: false, vetWasm: false,
    mygoVet: false, i18nCheck: false, gpuVisual: true, lintPkgs: [], lintWorkflows: false, lintShellFiles: [],
    lintReleaseNotes: false, testRunPkgs: [], testCompileOnlyPkgs: [], nodeTestFiles: [], nodeTestEnv: {},
  };
  const selfOnlyDoc = {
    mode: 'self-only', baseLabel: 'none (self-only)', baseSha: null, baseFallback: null,
    strictMode: false, scenesFilter: 'desktop',
    counts: { total: 4, pass: 4, new: 0, ignored: 0, changed: 0, fail: 0 },
    scenes: ['screen', 'action', 'roundtrip', 'settings-auto'].map((kind, i) => ({
      id: `s-${i}`, group: 'desktop', kind, status: 'PASS', issues: [],
    })),
    coverage: { totalStmts: 100, coveredStmts: 80, pct: 80, changedLines: null },
    diffCovGate: { failed: false, reason: null }, ignoreBypassError: null, manifestIssues: [],
  };
  const makeSelfOnlyRunner = () => async (label, _cmd, args) => {
    if (label === 'gpu-motion') {
      return {
        label, code: 0, ms: 5,
        output: [
          JSON.stringify({ Action: 'output', Test: 'TestGPUMotion', Output: 'gpu-renderer: Vulkan (NVIDIA GeForce RTX 5080)\n' }),
          JSON.stringify({ Action: 'pass', Test: 'TestGPUMotion' }),
        ].join('\n') + '\n',
      };
    }
    if (label === 'gpu-banding') {
      const outDir = args[args.indexOf('--out') + 1];
      const ids = Array.from({ length: 8 }, (_, i) => `banding-s${i}`);
      mkdirSync(outDir, { recursive: true });
      writeFileSync(path.join(outDir, 'manifest.json'), JSON.stringify({ scenes: ids.map((id) => ({ id })) }));
      for (const id of ids) {
        mkdirSync(path.join(outDir, id, 'lint-artifacts'), { recursive: true });
        writeFileSync(path.join(outDir, id, 'meta.json'), JSON.stringify({ scene_id: id, frames: 1, renderer: 'Vulkan (NVIDIA GeForce RTX 5080)' }));
        writeFileSync(path.join(outDir, id, 'lint-artifacts', 'report.json'), JSON.stringify({ frameCount: 1, status: 'PASS' }));
      }
      return {
        label, code: 0, ms: 5,
        output: [
          ...ids.map((id) => `preview [OK] ${id} | 2560x1600 @2x | 1f @ 60fps | trigger=F0 click=none | Vulkan (NVIDIA GeForce RTX 5080) | 10ms`),
          ...ids.flatMap((id) => [`=== motion-lint: ${id} ===`, 'motion-lint [PASS] PASS: ok']),
          'ui-preview [DONE] total=10ms (lint_failures=0)',
        ].join('\n') + '\n',
      };
    }
    if (label === 'gpu-visual-diff') {
      const outDir = args[args.indexOf('--out') + 1];
      mkdirSync(outDir, { recursive: true });
      writeFileSync(path.join(outDir, 'summary.json'), JSON.stringify(selfOnlyDoc));
      return {
        label, code: 0, ms: 5,
        output: 'gpu-visual-diff (self-only) · Base: none (self-only)\n  Scenes:  total=4 (PASS=4, NEW=0, IGNORED=0, CHANGED=0, FAIL=0)\n',
      };
    }
    throw new Error(`unexpected ${label}`);
  };
  const lines = [];
  const origLog = console.log;
  console.log = (...a) => lines.push(a.join(' '));
  let code;
  try {
    code = await runPlan(scopedPlan, {
      verifyGpu: (req, opts) => runVerifyGpu(req, {
        ...opts,
        cwd, baseRef: null,
        cacheDir: null,
        env: { ...process.env, AMDL_SKIP_GPU_TESTS: '', AMDL_SKIP_GPU_BANDING: '', AMDL_GPU_DIFF_MIN_COV: '' },
        hasLocalGpuEnv: () => ({ ok: true }),
        requireDiffReceipt: true,
        runCmd: makeSelfOnlyRunner(),
        log: () => {},
        error: () => {},
      }),
    });
  } finally {
    console.log = origLog;
  }
  assert.equal(code, 0, 'no-base --gpu-auto self-only with real summary.json must exit 0 unstamped');
  assert.match(lines.at(-1) || '', /verify-changed: passed in .*GPU degraded, unstamped/);

  const strictNoBase = await runVerifyGpu(true, {
    cwd, baseRef: null,
    cacheDir: null,
    env: { ...process.env, AMDL_SKIP_GPU_TESTS: '', AMDL_SKIP_GPU_BANDING: '', AMDL_GPU_DIFF_MIN_COV: '' },
    hasLocalGpuEnv: () => ({ ok: true }),
    requireDiffReceipt: true,
    runCmd: makeSelfOnlyRunner(),
    log: () => {},
    error: () => {},
  });
  assert.equal(strictNoBase, 1);
});

test('desktop UI 4-way test shards are pairwise disjoint, catch-all complete, and synced across scripts', () => {
  assert.equal(DESKTOP_UI_PKG, './apps/desktop/internal/ui');
  assert.equal(DESKTOP_UI_TEST_SHARDS.length, 4);
  const runShards = DESKTOP_UI_TEST_SHARDS.slice(0, 3);
  const skipShard = DESKTOP_UI_TEST_SHARDS[3];
  for (const s of runShards) assert.equal(s.flag, '-run');
  assert.equal(skipShard.flag, '-skip');

  const matchShard = (shard, name) => {
    const re = new RegExp(shard.pattern);
    return shard.flag === '-run' ? re.test(name) : !re.test(name);
  };

  const expectedOwner = new Map([
    // Shard 1: ^Test(GPUDiffSettings|Settings(Narrow|Wheel|Scroll)|Rule|RemoteWrapper)
    ['TestGPUDiffSettings', 'ui-1'],
    ['TestGPUDiffSettingsLayout', 'ui-1'],
    ['TestGPUDiffSettingsThemeAndLocale', 'ui-1'],
    ['TestSettingsNarrowAndTabletRowLayout', 'ui-1'],
    ['TestSettingsWheelTailAndNavTraversal', 'ui-1'],
    ['TestSettingsScrollBurstDuringOpen', 'ui-1'],
    ['TestRulePromptFollowsAppLanguage', 'ui-1'],
    ['TestRemoteWrapperDrawerRevealAndLocales', 'ui-1'],
    // Shard 2: ^TestGPUDiff[^S]
    ['TestGPUDiffInventory', 'ui-2'],
    ['TestGPUDiffDesktopScenes', 'ui-2'],
    ['TestGPUDiff_extra', 'ui-2'],
    // Shard 3: ^Test(GPUVisual|[A-FH-N])
    ['TestGPUVisual', 'ui-3'],
    ['TestGPUVisualHome', 'ui-3'],
    ['TestAlbum', 'ui-3'],
    ['TestDownload', 'ui-3'],
    ['TestHome', 'ui-3'],
    ['TestNew', 'ui-3'],
    // Shard 4: catch-all -skip union of Shards 1-3 (keeps GPU-backed TransitionGate & SettingsNav in GPU shard 4)
    ['TestTransitionGateAlbumOpenMidFlightMatrix', 'ui-4'],
    ['TestSettingsNavEdgeFadeAndTailCue', 'ui-4'],
    ['TestGPUDiff', 'ui-4'],
    ['TestGPUDiffS', 'ui-4'],
    ['TestGPUDiffSomething', 'ui-4'],
    ['TestGPUMotion', 'ui-4'],
    ['TestGrid', 'ui-4'],
    ['TestOpen', 'ui-4'],
    ['TestQueue', 'ui-4'],
    ['TestZebra', 'ui-4'],
    ['Test_under', 'ui-4'],
    ['Test', 'ui-4'],
    ['Example', 'ui-4'],
    ['ExampleApp', 'ui-4'],
    ['FuzzSeed', 'ui-4'],
  ]);

  for (const [name, owner] of expectedOwner.entries()) {
    const matched = DESKTOP_UI_TEST_SHARDS.filter((s) => matchShard(s, name)).map((s) => s.name);
    assert.deepEqual(matched, [owner], `expected ${name} to match only ${owner}, got ${matched.join(', ')}`);
  }

  // Verify test-ui-split.sh and cover-ui.sh stay locked to the exact same 4 patterns.
  for (const rel of ['./test-ui-split.sh', './cover-ui.sh']) {
    const src = readFileSync(fileURLToPath(new URL(rel, import.meta.url)), 'utf8');
    const [s1, s2, s3, s4] = DESKTOP_UI_TEST_SHARDS.map((s) => s.pattern);
    assert.ok(src.includes(`shard1='${s1}'`), `${rel} missing shard1='${s1}'`);
    assert.ok(src.includes(`shard2='${s2}'`), `${rel} missing shard2='${s2}'`);
    assert.ok(src.includes(`shard3='${s3}'`), `${rel} missing shard3='${s3}'`);
    assert.ok(src.includes(`shard4_skip='${s4}'`), `${rel} missing shard4_skip='${s4}'`);
  }
});

test('planGoTestInvocations and runPlan execute 4 UI shards in parallel, replay deterministically, honor TEST_UI_SPLIT=0, and propagate failures', async () => {
  const { runPlan } = verifyChanged;
  const pkgs = ['./apps/desktop/internal/golden', './apps/desktop/internal/ui', './tools/repocheck'];

  // Pure planning helper checks.
  assert.deepEqual(planGoTestInvocations([]), []);
  const unsplitNoUi = planGoTestInvocations(['./internal/api', './tools/repocheck'], { goBin: 'go', buildFlags: ['-trimpath'], splitUi: true });
  assert.deepEqual(unsplitNoUi, [{
    label: 'go test',
    cmd: 'go',
    args: ['test', '-trimpath', './internal/api', './tools/repocheck'],
    capture: false,
  }]);

  const unsplitOptOut = planGoTestInvocations(pkgs, { goBin: 'go', buildFlags: ['-trimpath'], splitUi: false });
  assert.deepEqual(unsplitOptOut, [{
    label: 'go test',
    cmd: 'go',
    args: ['test', '-trimpath', ...pkgs],
    capture: false,
  }]);

  const uiOnlySharded = planGoTestInvocations([DESKTOP_UI_PKG], { goBin: 'go', buildFlags: ['-trimpath'], splitUi: true });
  assert.deepEqual(uiOnlySharded.map((i) => i.label), [
    'go test (ui-1)',
    'go test (ui-2)',
    'go test (ui-3)',
    'go test (ui-4)',
  ]);

  const sharded = planGoTestInvocations(pkgs, { goBin: 'go', buildFlags: ['-trimpath'], splitUi: true });
  assert.equal(sharded.length, 5);
  assert.deepEqual(sharded.map((i) => i.label), [
    'go test (non-ui)',
    'go test (ui-1)',
    'go test (ui-2)',
    'go test (ui-3)',
    'go test (ui-4)',
  ]);
  assert.deepEqual(sharded[0].args, ['test', '-trimpath', './apps/desktop/internal/golden', './tools/repocheck']);
  for (let idx = 0; idx < DESKTOP_UI_TEST_SHARDS.length; idx++) {
    const s = DESKTOP_UI_TEST_SHARDS[idx];
    assert.deepEqual(sharded[idx + 1].args, ['test', '-trimpath', `${s.flag}=${s.pattern}`, DESKTOP_UI_PKG]);
    assert.equal(sharded[idx + 1].capture, true);
  }

  const baseScopedPlan = {
    mode: 'scoped', reason: 'ui', files: [], fmtFiles: [], vetHostPkgs: [], vetCrossOS: false, vetWasm: false,
    mygoVet: false, i18nCheck: false, gpuVisual: false, lintPkgs: [], lintWorkflows: false, lintShellFiles: [],
    lintReleaseNotes: false, testRunPkgs: pkgs, testCompileOnlyPkgs: [], nodeTestFiles: [], nodeTestEnv: {},
  };

  // 1. Parallel execution + out-of-order completion still replays output in deterministic planned order.
  const started = [];
  const resolvers = new Map();
  let inFlight = 0;
  let maxInFlight = 0;
  const outChunks = [];
  const runPromise = runPlan(baseScopedPlan, {
    env: { ...process.env, TEST_UI_SPLIT: '1' },
    writeOut: (s) => outChunks.push(s),
    writeErr: () => {},
    runCmd: (label, cmd, args, opts) => {
      started.push({ label, cmd, args, capture: opts?.capture });
      inFlight++;
      maxInFlight = Math.max(maxInFlight, inFlight);
      return new Promise((resolve) => {
        resolvers.set(label, (code, output) => {
          inFlight--;
          resolve({ label, code, ms: 5, output });
        });
      });
    },
  });

  // Wait one microtask so all Promise.all children start before resolving any.
  await Promise.resolve();
  assert.equal(started.length, 5, 'all 5 go test processes must start in parallel');
  assert.equal(maxInFlight, 5, 'all 5 go test processes must run concurrently');

  // Complete in reverse order to prove replay order is deterministic (non-ui, ui-1..ui-4).
  for (const label of ['go test (ui-4)', 'go test (ui-3)', 'go test (ui-2)', 'go test (ui-1)', 'go test (non-ui)']) {
    resolvers.get(label)(0, `out:${label}`);
  }
  assert.equal(await runPromise, 0);
  assert.deepEqual(outChunks, [
    'out:go test (non-ui)\n',
    'out:go test (ui-1)\n',
    'out:go test (ui-2)\n',
    'out:go test (ui-3)\n',
    'out:go test (ui-4)\n',
  ]);

  // 2. TEST_UI_SPLIT=0 falls back to a single unsplit go test invocation.
  const optOutCalls = [];
  const optOutCode = await runPlan(baseScopedPlan, {
    env: { ...process.env, TEST_UI_SPLIT: '0' },
    runCmd: async (label, cmd, args, opts) => {
      optOutCalls.push({ label, cmd, args, capture: opts?.capture });
      return { label, code: 0, ms: 10, output: '' };
    },
  });
  assert.equal(optOutCode, 0);
  assert.equal(optOutCalls.length, 1);
  assert.equal(optOutCalls[0].label, 'go test');
  assert.deepEqual(optOutCalls[0].args.slice(-pkgs.length), pkgs);
  assert.equal(optOutCalls[0].capture, undefined);

  // 3. Shard failure propagates non-zero exit code after replaying all outputs and skips later steps.
  const failOut = [];
  const failErr = [];
  let gpuRan = false;
  const failCode = await runPlan({ ...baseScopedPlan, gpuVisual: true }, {
    env: { ...process.env, TEST_UI_SPLIT: '1' },
    writeOut: (s) => failOut.push(s),
    writeErr: (s) => failErr.push(s),
    verifyGpu: async () => { gpuRan = true; return 0; },
    runCmd: async (label) => {
      if (label === 'go test (ui-2)') return { label, code: 2, ms: 4, output: '--- FAIL: TestGPUDiffInventory\n' };
      if (label === 'go test (ui-4)') return { label, code: 1, ms: 4, output: '' };
      return { label, code: 0, ms: 4, output: `ok ${label}\n` };
    },
  });
  assert.equal(failCode, 2);
  assert.equal(gpuRan, false, 'failed go test shard must abort before verifyGpu');
  assert.deepEqual(failOut, [
    'ok go test (non-ui)\n',
    'ok go test (ui-1)\n',
    '--- FAIL: TestGPUDiffInventory\n',
    'ok go test (ui-3)\n',
  ]);
  assert.deepEqual(failErr, ['FAIL go test (ui-4) (exit 1)\n']);
});

test('scoped and full plans warn when native Windows validation remains outstanding', async () => {
  for (const [files, opts, expected] of [
    [['internal/media/enhanced.go'], {}, true],
    [['internal/jobs/records.go'], {}, true],
    [['internal/capability/shared.go'], {}, false],
    [['docs/api.md'], {}, false],
    [[], {}, false],
    [[], { unknownChanges: true }, true],
    [['.github/scripts/windows-tests.json'], {}, true],
  ]) {
    const plan = planVerification(files, SAMPLE_GRAPH, { resolveGlob, ...opts });
    assert.equal(plan.windowsOS, expected, String(files));
    let errors = '';
    const code = await verifyChanged.runPlan({
      ...plan, fmtFiles: [], vetHostPkgs: [], vetCrossOS: false, vetWasm: false, mygoVet: false,
      i18nCheck: false, lintPkgs: [], nodeTestFiles: [], uiBehaviorTests: [],
    }, {
      runCmd: async () => ({ code: 0, output: '', ms: 1 }),
      writeErr: (line) => { errors += line; },
    });
    assert.equal(code, 0);
    assert.equal(errors.includes('did not run native Windows tests'), expected, String(files));
    assert.equal(errors.includes('node .github/scripts/windows-tests.mjs'), expected);
  }
});
