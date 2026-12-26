import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';

import { fileURLToPath } from 'node:url';

import * as gpuDiff from './gpu-visual-diff.mjs';

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const UI = 'apps/desktop/internal/ui';
const PNG = '[]byte{137,80,78,71,13,10,26,10,0,0,0,13,73,72,68,82,0,0,0,1,0,0,0,1,8,6,0,0,0,31,21,196,137,0,0,0,13,73,68,65,84,120,156,99,248,207,192,240,31,0,5,0,1,255,137,153,61,29,0,0,0,0,73,69,78,68,174,66,96,130}';
const RUN = { scenes: 'all', theme: 'dark', scale: 1, locale: 'en' };
const GO_ENV = { ...process.env, GOWORK: 'off', GOMAXPROCS: '2' };
const hasHostLinuxCjk = () => process.platform === 'linux' && gpuDiff.probePinnedFontEnv({ repoDir: REPO_ROOT, locale: 'en' }).ok;
const goCompile = (cwd, bin) => execFileSync('go', ['test', '-c', '-o', bin, `./${UI}`], { cwd, env: GO_ENV });
const git = (cwd, args) => execFileSync('git', args, { cwd, encoding: 'utf8', env: { ...process.env, GIT_AUTHOR_NAME: 'T', GIT_AUTHOR_EMAIL: 't@e', GIT_COMMITTER_NAME: 'T', GIT_COMMITTER_EMAIL: 't@e' } }).trim();

function writePkg(dir, rev, files) {
  mkdirSync(path.join(dir, UI), { recursive: true });
  writeFileSync(path.join(dir, 'go.mod'), 'module amdl\n\ngo 1.24\n');
  writeFileSync(path.join(dir, UI, 'app.go'), `package ui\nfunc AppRev() string { return ${JSON.stringify(rev)} }\n`);
  for (const [k, v] of Object.entries(files)) writeFileSync(path.join(dir, UI, k), v);
}

const makeProbe = (id = 's1', extra = '') => `package ui
import ("fmt"; "os"; "path/filepath"; "strings"; "testing")
var extraIDs []string
func TestGPUVisualDiffProbe(t *testing.T) {
	if os.Getenv("AMDL_GPU_DIFF_LIST") == "1" { return }
	if os.Getenv("AMDL_SKIP_GPU_TESTS") == "1" { t.Skip("env") }
	${extra}
	m, out := os.Getenv("LC_MODE"), os.Getenv("AMDL_GPU_DIFF_OUT")
	if out == "" || m == "skip" { t.Skip("skip") } else if m == "early" { return } else if m == "fatal" { t.Fatal("boom") }
	var rows []string
	if m != "empty" {
		for _, s := range append([]string{${JSON.stringify(id)}}, extraIDs...) {
			if m != "no-png" { _ = os.WriteFile(filepath.Join(out, s+".png"), ${PNG}, 0o644) }
			rows = append(rows, fmt.Sprintf(\`{"id":%q,"group":"desktop","png":%q,"access":[],"texts":[%q,%q,%q,%q,%q]}\`, s, s+".png", "app="+AppRev(), "s="+os.Getenv("AMDL_GPU_DIFF_SCENES"), "l="+os.Getenv("MYGO_LOCALE"), "t="+os.Getenv("BROWSER_DEFAULT_THEME"), "fc="+os.Getenv("FONTCONFIG_FILE")))
		}
	}
	_ = os.WriteFile(filepath.Join(out, "manifest.json"), []byte(\`{"totalMs":1,"scenes":[\`+strings.Join(rows, ",")+\`]}\`), 0o644)
	if m == "skip-after" { t.Skip("late") } else if m == "subskip" { t.Run("sub", func(t *testing.T) { t.Skip("sub") }) }
}`;

function setWritable(dir, w) {
  if (!existsSync(dir)) return;
  if (w) chmodSync(dir, 0o700);
  for (const e of readdirSync(dir, { withFileTypes: true })) e.isDirectory() ? setWritable(path.join(dir, e.name), w) : chmodSync(path.join(dir, e.name), w ? 0o600 : 0o444);
  if (!w) chmodSync(dir, 0o555);
}

function mkTmp(t) {
  const dir = mkdtempSync(path.join(os.tmpdir(), 'amdl-lc-'));
  t.after(() => { setWritable(dir, true); rmSync(dir, { recursive: true, force: true }); });
  return dir;
}

async function withEnv(ov, fn) {
  const prev = Object.keys(ov).map((k) => [k, Object.hasOwn(process.env, k) ? process.env[k] : undefined]);
  for (const [k, v] of Object.entries(ov)) v === undefined ? delete process.env[k] : (process.env[k] = v);
  try { return await fn(); } finally { for (const [k, v] of prev) v === undefined ? delete process.env[k] : (process.env[k] = v); }
}

test('compileProbeBinary: same-source overlay sync, read-only trees, MV omission, and outer overlay merge', async (t) => {
  const root = mkTmp(t), head = path.join(root, 'head'), mvSrc = { 'video_detail.go': 'package ui\nfunc MVTag() string { return "mv" }\n' };
  writePkg(head, 'head', { ...mvSrc, 'gpu_visual_diff_test.go': makeProbe('v2'), 'gpu_visual_diff_extra_test.go': 'package ui\nfunc init() { extraIDs = append(extraIDs, "extra-v2") }\n', 'gpu_visual_diff_mv_test.go': 'package ui\nfunc init() { _ = MVTag(); extraIDs = append(extraIDs, "mv-v2") }\n' });
  setWritable(head, false);
  for (const [name, sameRoot, hasMV, outer, ids, app] of [
    ['ro-outer-overlay', false, true, true, ['extra-ov', 'mv-v2', 'pinned', 'v2'], 'app=outer'],
    ['pre-mv-base', false, false, false, ['extra-v2', 'v2'], 'app=base'],
    ['same-root', true, true, false, ['extra-v2', 'mv-v2', 'v2'], 'app=head'],
  ]) {
    const dir = path.join(root, name), base = sameRoot ? head : path.join(dir, 'base'), bin = path.join(dir, 'p.test');
    mkdirSync(dir, { recursive: true });
    if (!sameRoot) {
      writePkg(base, 'base', { 'gpu_visual_diff_test.go': makeProbe('v1'), 'gpu_visual_diff_legacy_test.go': 'package ui\nfunc init() { panic("stale") }\n', ...(hasMV ? mvSrc : { 'gpu_visual_diff_mv_test.go': 'package ui\nfunc init() { _ = MissingMV() }\n' }) });
      setWritable(base, false);
    }
    let flags = '-trimpath';
    if (outer) {
      const ov = path.join(dir, 'ov.json'), mk = (f, c) => (writeFileSync(path.join(dir, f), c), path.join(dir, f));
      writeFileSync(ov, JSON.stringify({ Replace: { [path.join(base, UI, 'app.go')]: mk('a.go', 'package ui\nfunc AppRev() string { return "outer" }\n'), [path.join(head, UI, 'gpu_visual_diff_extra_test.go')]: mk('e.go', 'package ui\nfunc init() { extraIDs = append(extraIDs, "extra-ov") }\n'), [`${UI}/gpu_visual_diff_pinned_test.go`]: mk('p.go', 'package ui\nfunc init() { extraIDs = append(extraIDs, "pinned") }\n') } }));
      flags = `-trimpath -overlay=${ov}`;
    }
    const before = readFileSync(path.join(base, UI, 'gpu_visual_diff_test.go'), 'utf8');
    const res = await withEnv({ GOWORK: 'off', GOMAXPROCS: '2', GO_BUILD_FLAGS: flags }, () => gpuDiff.compileProbeBinary(base, bin, { probeSourceRoot: head }));
    assert.equal(res.injected, !sameRoot, name);
    const { manifest } = await gpuDiff.executeProbeBinary(bin, base, path.join(dir, 'out'), RUN);
    assert.deepEqual(manifest.scenes.map((s) => s.id).sort(), ids, name);
    assert.ok(manifest.scenes.find((s) => s.id === 'v2').texts.includes(app), name);
    assert.equal(readFileSync(path.join(base, UI, 'gpu_visual_diff_test.go'), 'utf8'), before, name);
  }
});

test('base compiler can match exported selectors without replacing HEAD assertions or scene data', async (t) => {
  const root = mkTmp(t), head = path.join(root, 'head'), base = path.join(root, 'base');
  const name = 'gpu_visual_diff_test.go', bin = path.join(root, 'base.test');
  const old = makeProbe('old', 'if panel.model.size() != 7 { t.Fatal("old") }');
  const current = makeProbe('current', 'if panel.Model.Size() != 7 || (point{X: 5}).read() != 5 { t.Fatal(".Model.Size()") }');
  writePkg(base, 'base', {
    [name]: old,
    'model.go': `package ui
type point struct{ x int }
func (p point) read() int { return p.x }
func (p point) size() int { return p.x }
var panel = struct{ model point }{point{7}}
`,
  });
  writePkg(head, 'head', { [name]: current });
  const compile = () => withEnv({ GOWORK: 'off', GOMAXPROCS: '2', GO_BUILD_FLAGS: '-trimpath' }, () => gpuDiff.compileProbeBinary(base, bin, { probeSourceRoot: head }));
  await compile();
  const { manifest } = await gpuDiff.executeProbeBinary(bin, base, path.join(root, 'out'), RUN);
  assert.deepEqual(manifest.scenes.map((s) => s.id), ['current']);
  assert.equal(readFileSync(path.join(base, UI, name), 'utf8'), old);
  assert.equal(readFileSync(path.join(head, UI, name), 'utf8'), current);

  writeFileSync(path.join(head, UI, name), current.replace('!= 7', '!= 8'));
  await compile();
  await assert.rejects(gpuDiff.executeProbeBinary(bin, base, path.join(root, 'mismatch'), RUN), /\.Model\.Size\(\)/);
  writeFileSync(path.join(head, UI, name), current.replace('panel.Model.Size()', 'panel.Model.Missing()'));
  await assert.rejects(compile(), /Missing undefined/);
});

test('executeProbeBinary: plain go test -c, env isolation, skip/error/stale rejection, and user-file safety', async (t) => {
  const root = mkTmp(t), okDir = path.join(root, 'ok'), ntDir = path.join(root, 'nt'), okBin = path.join(root, 'ok.test'), ntBin = path.join(root, 'nt.test');
  writePkg(okDir, 'ok', { 'gpu_visual_diff_test.go': makeProbe('fresh') });
  writePkg(ntDir, 'ok', { 'gpu_visual_diff_test.go': 'package ui\nimport "testing"\nfunc TestOther(t *testing.T) {}\n' });
  goCompile(okDir, okBin); goCompile(ntDir, ntBin);

  for (const [name, env, err, opts = {}] of [
    ['poisoned-env', { AMDL_SKIP_GPU_TESTS: '1', AMDL_GPU_DIFF_LIST: '1', AMDL_GPU_DIFF_SCENES: 'x', MYGO_LOCALE: 'fr', BROWSER_DEFAULT_THEME: 'light' }, null],
    ['skip', { LC_MODE: 'skip' }, /skipped/i], ['skip-after', { LC_MODE: 'skip-after' }, /skipped/i], ['subskip', { LC_MODE: 'subskip' }, /skipped/i],
    ['fatal', { LC_MODE: 'fatal' }, /execution failed/i], ['early', { LC_MODE: 'early' }, /manifest\.json/i],
    ['empty', { LC_MODE: 'empty' }, /empty|malformed/i], ['missing-png', { LC_MODE: 'no-png' }, /missing declared PNG/i],
    ['no-tests', {}, /no tests/i, { bin: ntBin, dir: ntDir }], ['symlink-guard', {}, /non-file/i, { sym: true }],
  ]) {
    const out = path.join(root, `out-${name}`), secret = path.join(root, `sec-${name}`), stale = '{"scenes":[{"id":"stale","png":"fresh.png"}]}';
    mkdirSync(out, { recursive: true });
    writeFileSync(path.join(out, 'keep.txt'), 'keep'); writeFileSync(path.join(out, 'fresh.png'), 'stale-png'); writeFileSync(secret, 'untouched');
    opts.sym ? symlinkSync(secret, path.join(out, 'manifest.json')) : writeFileSync(path.join(out, 'manifest.json'), stale);
    const run = () => withEnv(env, () => gpuDiff.executeProbeBinary(opts.bin || okBin, opts.dir || okDir, out, RUN));
    if (!err) {
      const { manifest } = await run();
      assert.deepEqual(manifest.scenes.map((s) => s.id), ['fresh']);
      assert.deepEqual(manifest.scenes[0].texts.slice(0, 4), ['app=ok', 's=', 'l=', 't=']);
    } else {
      await assert.rejects(run, err, name);
      assert.equal(readFileSync(opts.sym ? secret : path.join(out, 'manifest.json'), 'utf8'), opts.sym ? 'untouched' : stale, name);
    }
    assert.equal(readFileSync(path.join(out, 'keep.txt'), 'utf8'), 'keep', name);
  }
});

test('runGpuVisualDiff & resolveCompilePair: single/dual/fallback E2E, preserved --out, and failure classification', async (t) => {
  const root = mkTmp(t), commit = (m) => (git(root, ['add', '-A']), git(root, ['commit', '-m', m]), git(root, ['rev-parse', 'HEAD']));
  writePkg(root, 's', { 'gpu_visual_diff_test.go': makeProbe('old'), 'gpu_visual_diff_suites_test.go': 'package ui\n', 'gpu_visual_diff_stale_test.go': 'package ui\nfunc init() { panic("stale") }\n' });
  git(root, ['init', '-b', 'main']);
  const baseSha = commit('base');
  rmSync(path.join(root, UI, 'gpu_visual_diff_stale_test.go')); writeFileSync(path.join(root, UI, 'gpu_visual_diff_test.go'), makeProbe('v2'));
  const headSha = commit('head'), wtProbe = makeProbe('wt', '_ = NewAPI()');
  writePkg(root, 's', { 'app.go': 'package ui\nfunc AppRev() string { return "s" }\nfunc NewAPI() string { return "ok" }\n', 'gpu_visual_diff_test.go': wtProbe });

  const sharedOut = path.join(root, 'out');
  mkdirSync(path.join(sharedOut, 'head'), { recursive: true }); writeFileSync(path.join(sharedOut, 'head', 'keep.txt'), 'keep-head');
  const realCjk = hasHostLinuxCjk();
  const diffDeps = realCjk ? {} : { createFontconfig: () => null };
  for (const [name, argv, mode, ids, fb] of [
    ['dual-head', ['--head-dir', root, '--base', baseSha, '--head', headSha, '--no-coverage', '--strict-desktop', '--out', sharedOut], 'base-vs-head', ['v2']],
    ['self-only', ['--head-dir', root, '--self-only', '--no-coverage', '--out', path.join(root, 'o-self')], 'self-only', ['wt']],
    ['api-fallback', ['--head-dir', root, '--base', baseSha, '--no-coverage', '--out', path.join(root, 'o-fb')], 'self-only-fallback', ['wt'], /NewAPI/],
  ]) {
    const { summary, exitCode } = await withEnv({ GOWORK: 'off', GOMAXPROCS: '2' }, () => gpuDiff.runGpuVisualDiff(gpuDiff.parseArgs(argv), diffDeps));
    assert.equal(exitCode, 0, name); assert.equal(summary.mode, mode, name);
    assert.deepEqual(summary.scenes.map((s) => s.id), ids, name);
    if (realCjk) assert.ok(summary.fonts?.fingerprint, `${name}: pinned font fingerprint recorded`);
    if (fb) assert.match(summary.baseFallback?.summary || '', fb, name);
  }
  assert.equal(readFileSync(path.join(root, UI, 'gpu_visual_diff_test.go'), 'utf8'), wtProbe);
  assert.equal(readFileSync(path.join(sharedOut, 'head', 'keep.txt'), 'utf8'), 'keep-head');

  const ok = { status: 'fulfilled', value: { compileMs: 10, injected: true } };
  assert.deepEqual(gpuDiff.resolveCompilePair(ok, null), { hasBase: false, baseFallback: null });
  const [enoent] = await Promise.allSettled([withEnv({ GO: path.join(root, 'no-go') }, () => gpuDiff.compileProbeBinary(root, path.join(root, 'x.test')))]);
  assert.throws(() => gpuDiff.resolveCompilePair(ok, enoent), /cannot fall back/);
  for (const [label, allow, detail] of [
    ['undefined', true, `${UI}/gpu_visual_diff_test.go:12:5: undefined: NewWidget`],
    ['internal-pkg', true, `../h/${UI}/gpu_visual_diff_updates_test.go:9:2: package amdl/apps/desktop/internal/updater is not in std\n../h/${UI}/gpu_visual_diff_updates_test.go:20:2: u declared and not used`],
    ['ENOENT', false, 'spawn go ENOENT'], ['SIGKILL', false, 'signal: killed'], ['overlay', false, 'reading overlay /tmp/o.json: invalid'],
    ['ext-pkg', false, `${UI}/gpu_visual_diff_test.go:8:2: no required module provides package github.com/x/y`],
    ['cgo', false, '# cgo pkg-config: gl\npkg-config: not found'], ['non-probe', false, `${UI}/settings.go:42:5: undefined: broken`],
    ['syntax', false, `${UI}/gpu_visual_diff_test.go:10:1: syntax error: unexpected }`], ['empty', false, ''],
  ]) {
    const rej = { status: 'rejected', reason: new Error(`Compile failed:\n${detail}`) };
    allow ? assert.ok(gpuDiff.resolveCompilePair(ok, rej).baseFallback?.summary, label) : assert.throws(() => gpuDiff.resolveCompilePair(ok, rej), /cannot fall back/, label);
  }
});

test('changed-line coverage includes edits and untracked sources with local Git prefixes', async (t) => {
  const root = mkTmp(t);
  writePkg(root, 'base', { 'gpu_visual_diff_test.go': makeProbe() });
  git(root, ['init', '-q', '-b', 'main']);
  git(root, ['config', 'diff.mnemonicPrefix', 'true']);
  git(root, ['add', '.']);
  git(root, ['commit', '-qm', 'base']);
  const base = git(root, ['rev-parse', 'HEAD']);
  const check = () => withEnv({ GOWORK: 'off', GOMAXPROCS: '2' }, () =>
    gpuDiff.runGpuVisualDiff(gpuDiff.parseArgs(['--head-dir', root, '--base', base, '--min-diff-coverage', '100']), {
      createFontconfig: () => null,
    }));
  writeFileSync(path.join(root, UI, 'app.go'), 'package ui\nfunc AppRev() string { return "covered" }\n');
  writeFileSync(path.join(root, UI, 'untracked.go'), 'package ui\nfunc Unseen() string { return "missed" }\n');
  const result = await check();
  const changed = result.summary.coverage.changedLines;
  assert.equal(changed?.executableTouched, 2);
  assert.equal(changed.coveredTouched, 1);
  assert.equal(result.summary.diffCovGate.failed, true);
  assert.notEqual(result.exitCode, 0);
  git(root, ['config', 'diff.noprefix', 'true']);
  writeFileSync(path.join(root, UI, 'app.go'), 'package ui\nfunc AppRev() string { _ = Unseen(); return "covered" }\n');
  const pass = await check();
  assert.equal(pass.summary.coverage.changedLines.pct, 100);
  assert.equal(pass.exitCode, 0);

  // Extracted subpackages under apps/desktop/internal/ui/<subpkg> must also be
  // instrumented (-coverpkg=./apps/desktop/internal/ui/...) and scanned by
  // interactive handler auditing.
  const subDir = path.join(root, UI, 'subpkg');
  mkdirSync(subDir, { recursive: true });
  writeFileSync(path.join(subDir, 'widget.go'), 'package subpkg\ntype Btn struct{}\nfunc (Btn) OnClick(fn func()) { fn() }\nfunc Run() string { var b Btn; b.OnClick(func() {}); return "ok" }\nfunc Dead() string { return "dead" }\n');
  writeFileSync(path.join(root, UI, 'app.go'), 'package ui\nimport "amdl/apps/desktop/internal/ui/subpkg"\nfunc AppRev() string { _ = Unseen(); return subpkg.Run() }\n');
  git(root, ['add', path.join(UI, 'subpkg', 'widget.go')]);
  const subPartial = await check();
  assert.equal(subPartial.summary.diffCovGate.failed, true);
  assert.ok(subPartial.summary.coverage.handlers.total >= 1, 'recursive handler audit must scan subpackages');
  assert.equal(subPartial.summary.coverage.handlers.covered, 1);
  writeFileSync(path.join(root, UI, 'app.go'), 'package ui\nimport "amdl/apps/desktop/internal/ui/subpkg"\nfunc AppRev() string { _ = Unseen(); _ = subpkg.Dead(); return subpkg.Run() }\n');
  const subFull = await check();
  assert.equal(subFull.summary.coverage.changedLines.pct, 100);
  assert.equal(subFull.exitCode, 0);
});

test('list-scenes evaluates the requested scene filter, locale, theme, and scale', async (t) => {
  const root = mkTmp(t);
  const probe = makeProbe().replace('== "1" { return }', `== "1" {
    fmt.Printf("GPU_DIFF_SCENES_JSON:[%q,%q,%q,%q]\\n", os.Getenv("AMDL_GPU_DIFF_SCENES"),
      os.Getenv("AMDL_GPU_DIFF_LOCALE"),os.Getenv("AMDL_GPU_DIFF_THEME"),os.Getenv("AMDL_GPU_DIFF_SCALE"))
    return
  }`);
  writePkg(root, 'base', { 'gpu_visual_diff_test.go': probe });
  const stdout = execFileSync(process.execPath, [path.join(REPO_ROOT, '.github/scripts/gpu-visual-diff.mjs'),
    '--head-dir', root, '--list-scenes', '--scenes', 'roundtrip', '--locale', 'ja', '--theme', 'both', '--scale', '2', '--json'],
    { cwd: root, env: GO_ENV, encoding: 'utf8' });
  assert.deepEqual(JSON.parse(stdout), ['roundtrip', 'ja', 'both', '2']);
});

test('malformed filters and numeric tolerances cannot silently weaken a comparison', () => {
  for (const args of [
    ['--scale', 'NaN'], ['--scale', '0'], ['--pixel-slack', 'oops'], ['--channel-slack', '-3'],
    ['--rect-tol', 'Infinity'], ['--theme', 'dakr'], ['--locale', 'zz'],
    ['--min-diff-coverage', 'oops'], ['--scenes'], ['--scenes', 'all,missing'], ['--base', '--self-only'],
    ['--min-diff-coverage', '50', '--no-coverage'],
  ]) assert.throws(() => gpuDiff.parseArgs(args), /--/, args.join(' '));
});
