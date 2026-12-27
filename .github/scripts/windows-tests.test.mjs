import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';

import { classify } from './changed-paths.mjs';
import { checkGoTests } from './go-test-results.mjs';
import { optionalWindowsSkip, windowsBatches, windowsTestEnv, windowsTests } from './windows-tests.mjs';

test('mixed-case Windows environment keys cannot leak vault paths or test filters', () => {
  const env = windowsTestEnv({
    GoFlags: '-skip=.', goos: 'linux', GoCache: 'old', AppData: 'real', LocalAppData: 'real',
    amdl_media_samples: 'real', Path: 'toolchain',
  }, 'build-cache', 'scratch');
  assert.equal(env.Path, 'toolchain');
  for (const [key, value] of Object.entries(env)) {
    assert.doesNotMatch(value, /real|skip|old|linux/);
    assert.ok(key === 'Path' || key === key.toUpperCase());
  }
  assert.equal(env.LOCALAPPDATA, 'scratch');
  assert.equal(env.APPDATA, 'scratch');
  assert.equal(env.GOFLAGS, '');
});

test('every registered package selects the native job and occurs in exactly one test command', () => {
  assert.throws(() => windowsBatches({}), /Empty Windows test plan/);
  assert.throws(() => windowsBatches({ 'internal/db': { run: '^TestOpen' } }), /no required passes/);
  const seen = new Set();
  for (const { args, expected } of windowsBatches()) {
    assert.ok(args.includes('-count=1') && args.includes('-json') && args.includes('-short'));
    for (const spec of args.filter((arg) => arg.startsWith('./'))) {
      const pkg = spec.slice(2);
      assert.ok(!seen.has(pkg), pkg);
      seen.add(pkg);
      assert.deepEqual(expected[`amdl/${pkg}`], windowsTests[pkg].required ?? []);
      assert.equal(classify([`${pkg}/shared.go`]).windows_os, true, pkg);
      assert.equal(classify([`${pkg}/testdata/sub/file`]).windows_os, true, pkg);
      for (const name of expected[`amdl/${pkg}`]) {
        if (args.includes('-run')) assert.match(name.split('/')[0], new RegExp(args[args.indexOf('-run') + 1]), pkg);
      }
    }
  }
  assert.deepEqual(seen, new Set(Object.keys(windowsTests)));
  for (const pkg of ['internal/media', 'internal/credstore', 'internal/local', 'internal/jobs', 'internal/upgrade', 'internal/cloudupload']) {
    const batch = windowsBatches().find(({ args }) => args.includes(`./${pkg}`));
    assert.ok(batch && !batch.args.includes('-run'), `new tests must run automatically in ${pkg}`);
  }
});

test('native test summaries preserve failures and reject missing or skipped required results', (t) => {
  const root = mkdtempSync(join(tmpdir(), 'amdl-win-gate-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  writeFileSync(join(root, 'go.mod'), 'module amdl\n');
  const dir = join(root, 'internal', 'media');
  mkdirSync(dir, { recursive: true });
  writeFileSync(join(dir, 'fixture_test.go'), `package media
import "testing"
func TestPublish(t *testing.T) {
  t.Run("copy", func(t *testing.T) {})
  t.Run("native", func(t *testing.T) { t.Skip("ffmpeg not installed") })
}
func TestUnplanned(t *testing.T) { t.Skip("disabled") }
func TestFailure(t *testing.T) { t.Fatal("artist cover timed out") }
`);
  const pkg = 'amdl/internal/media';
  const run = (pattern, status = 0) => {
    const [{ args }] = windowsBatches({ 'internal/media': { run: pattern, required: ['TestPublish/copy'] } });
    const result = spawnSync('go', args, { cwd: root, encoding: 'utf8', env: { ...process.env, GOWORK: 'off', GOFLAGS: '' } });
    assert.equal(result.status, status, result.error?.message ?? result.stderr);
    return result.stdout;
  };
  const check = (output, required = []) => checkGoTests(output, { [pkg]: required }, optionalWindowsSkip);
  const green = run('^TestPublish$');
  const { problems, results } = check(green, ['TestPublish/copy']);
  assert.deepEqual(problems, []);
  assert.match(results.get(pkg).skipped.get('TestPublish/native'), /ffmpeg/);
  assert.match(check(run('^NoMatch$')).problems.join(), /no passing tests/);
  assert.match(check(run('^Test(Publish|Unplanned)$')).problems.join(), /skipped .*TestUnplanned/);
  assert.match(check(green, ['TestPublish/native']).problems.join(), /skipped .*TestPublish\/native/);
  assert.match(check(green, ['TestPublish/renamed']).problems.join(), /missing pass .*renamed/);
  assert.match(check(green.trim().split('\n').slice(0, -1).join('\n')).problems.join(), /missing package pass/);
  const wrong = checkGoTests(green, { 'amdl/internal/local': [] });
  assert.match(wrong.problems.join(), /no passing tests/);

  // The full JSON stream can be megabytes long. Keep the assertion with
  // the failed test name in the final summary even when CI trims the log.
  assert.match(check(run('^TestFailure$', 1)).problems.join(), /failed .*TestFailure.*fixture_test\.go:\d+: artist cover timed out/);
});
