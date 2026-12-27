import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { parseGoTestJson } from './go-test-rerun.mjs';

test('UI cover splits one real binary 4-way without losing JSON failures, coverage isolation, or retry safety', {
  skip: process.platform === 'win32',
}, t => {
  const root = mkdtempSync(join(tmpdir(), 'cover-ui-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const cwd = join(root, 'apps/desktop/internal/ui');
  mkdirSync(cwd, { recursive: true });
  const data = join(root, 'data');
  mkdirSync(data);
  writeFileSync(join(root, 'go.mod'), 'module fixture\n');
  writeFileSync(join(cwd, 'ui.go'), `package ui
func diffSettings() int { return 1 }
func diffInventory() int { return 2 }
func visual() int { return 3 }
func album() int { return 4 }
func bareDiff() int { return 5 }
func queue() int { return 6 }
`);
  writeFileSync(join(cwd, 'ui_test.go'), `package ui
import ("flag"; "os"; "strings"; "testing")
func probe(t *testing.T) {
    t.Logf("test=%s pid=%d", t.Name(), os.Getpid())
    dir := flag.Lookup("test.gocoverdir").Value.String()
    if err := os.WriteFile(t.Name()+".dir", []byte(dir), 0600); err != nil { t.Fatal(err) }
    if os.Getenv("CRASH") == t.Name() { os.Exit(2) }
    for _, name := range strings.Split(os.Getenv("FAIL_TESTS"), ",") {
        if name != "" && name == t.Name() {
            t.Run("nested", func(t *testing.T) { t.Error("failed") })
        }
    }
}
func TestGPUDiffSettings(t *testing.T) { diffSettings(); probe(t) }
func TestSettingsNarrow(t *testing.T) { diffSettings(); probe(t) }
func TestGPUDiffInventory(t *testing.T) { diffInventory(); probe(t) }
func TestGPUVisual(t *testing.T) { visual(); probe(t) }
func TestAlbum(t *testing.T) { album(); probe(t) }
func TestGPUDiff(t *testing.T) { bareDiff(); probe(t) }
func TestQueue(t *testing.T) { queue(); probe(t) }
`);
  const wrapper = fileURLToPath(new URL('./cover-ui.sh', import.meta.url));
  const baseEnv = { ...process.env, GOWORK: 'off' };
  function run(fail, crash = '', { extraEnv = {}, coverData = data, args = [] } = {}) {
    const r = spawnSync('go', ['test', '-count=1', '-json', '-covermode=set', `-exec=sh "${wrapper}"`,
      ...args, '.', '-args', `-test.gocoverdir=${coverData}`], {
      cwd, encoding: 'utf8', env: { ...baseEnv, FAIL_TESTS: fail, CRASH: crash, ...extraEnv },
    });
    assert.equal(r.status, fail || crash ? 1 : 0, r.stderr || r.stdout);
    const parsed = parseGoTestJson(r.stdout, r.stderr);
    if (!crash) assert.deepEqual(parsed.unrerunnablePackages, [], r.stderr || r.stdout);
    const pidByTest = new Map();
    for (const m of r.stdout.matchAll(/test=([A-Za-z0-9_]+) pid=(\d+)/g)) {
      pidByTest.set(m[1], m[2]);
    }
    return { ...parsed, pidByTest };
  }

  const shardReps = ['TestGPUDiffSettings', 'TestGPUDiffInventory', 'TestAlbum', 'TestQueue'];
  const allNames = ['TestGPUDiffSettings', 'TestSettingsNarrow', 'TestGPUDiffInventory', 'TestGPUVisual', 'TestAlbum', 'TestGPUDiff', 'TestQueue'];

  const clean = run('');
  assert.deepEqual([...clean.pidByTest.keys()].sort(), [...allNames].sort());
  assert.equal(new Set(clean.pidByTest.values()).size, 4, 'expected 4 distinct shard PIDs');
  // Verify intra-shard grouping and inter-shard isolation.
  assert.equal(clean.pidByTest.get('TestSettingsNarrow'), clean.pidByTest.get('TestGPUDiffSettings'));
  assert.equal(clean.pidByTest.get('TestGPUVisual'), clean.pidByTest.get('TestAlbum'));
  assert.equal(clean.pidByTest.get('TestGPUDiff'), clean.pidByTest.get('TestQueue'));
  assert.equal(new Set(shardReps.map((n) => clean.pidByTest.get(n))).size, 4);

  // All 4 shards must write into 4 separate gocoverdir directories and emit 4 covcounters.* files.
  const shardDirs = shardReps.map(name => readFileSync(join(cwd, `${name}.dir`), 'utf8'));
  assert.equal(new Set(shardDirs).size, 4, `UI shards must have 4 separate coverage directories, got: ${shardDirs.join(', ')}`);
  assert.equal(readdirSync(data).filter(name => name.startsWith('covcounters.')).length, 4);

  // Each shard covers a disjoint subset of functions; only merged data reaches 100.0%.
  assert.match(execFileSync('go', ['tool', 'covdata', 'percent', `-i=${data}`], { cwd, env: baseEnv, encoding: 'utf8' }), /100\.0%/);

  // Individual shard failures and multi-shard simultaneous failures map cleanly to rerunPlan.
  for (const failed of [
    ['TestGPUDiffSettings'],
    ['TestGPUDiffInventory'],
    ['TestAlbum'],
    ['TestQueue'],
    [...shardReps].sort(),
  ]) {
    assert.deepEqual(run(failed.join(',')).rerunPlan.map(r => r.tests), [failed]);
  }

  // Targeted retry stays single-process (unsplit).
  const retry = run(shardReps.join(','), '', { args: ['-run', '^TestQueue$'] });
  assert.equal(retry.pidByTest.size, 1);
  assert.deepEqual(retry.rerunPlan[0].tests, ['TestQueue']);

  // A normal assertion failure in one shard must not hide a crash in another shard.
  assert.equal(run('TestGPUDiffSettings', 'TestQueue').unrerunnablePackages.length, 1);
  assert.equal(run('TestAlbum', 'TestGPUDiffInventory').unrerunnablePackages.length, 1);

  // TEST_UI_SPLIT=0 runs single-process and still reaches 100.0% coverage.
  const singleData = join(root, 'data-single');
  mkdirSync(singleData);
  const single = run('', '', { extraEnv: { TEST_UI_SPLIT: '0' }, coverData: singleData });
  assert.deepEqual([...single.pidByTest.keys()].sort(), [...allNames].sort());
  assert.equal(new Set(single.pidByTest.values()).size, 1);
  assert.equal(readdirSync(singleData).filter(name => name.startsWith('covcounters.')).length, 1);
  assert.match(execFileSync('go', ['tool', 'covdata', 'percent', `-i=${singleData}`], { cwd, env: baseEnv, encoding: 'utf8' }), /100\.0%/);

  // UI_SHARD_GROUP=1/2 and 2/2 split the 4 shards into two disjoint halves whose
  // union covers every test and reaches 100.0% merged coverage, while targeted
  // retries still bypass the group filter and invalid specs fail closed.
  const splitData = join(root, 'data-half');
  mkdirSync(splitData);
  const half1 = run('', '', { extraEnv: { UI_SHARD_GROUP: '1/2' }, coverData: splitData });
  const half2 = run('', '', { extraEnv: { UI_SHARD_GROUP: '2/2' }, coverData: splitData });
  const keys1 = new Set(half1.pidByTest.keys());
  const keys2 = new Set(half2.pidByTest.keys());
  assert.equal(new Set(half1.pidByTest.values()).size, 2, 'half 1/2 should run 2 shard PIDs');
  assert.equal(new Set(half2.pidByTest.values()).size, 2, 'half 2/2 should run 2 shard PIDs');
  assert.deepEqual([...keys1].filter(k => keys2.has(k)), [], '1/2 and 2/2 must be disjoint');
  assert.deepEqual([...new Set([...keys1, ...keys2])].sort(), [...allNames].sort(), '1/2 union 2/2 must cover every test');
  assert.match(execFileSync('go', ['tool', 'covdata', 'percent', `-i=${splitData}`], { cwd, env: baseEnv, encoding: 'utf8' }), /100\.0%/);

  const halfRetry = run('TestQueue', '', { extraEnv: { UI_SHARD_GROUP: '1/2' }, args: ['-run', '^TestQueue$'] });
  assert.deepEqual(halfRetry.rerunPlan[0].tests, ['TestQueue']);

  const badGroup = spawnSync('go', ['test', '-count=1', `-exec=sh "${wrapper}"`, '.'], {
    cwd, encoding: 'utf8', env: { ...baseEnv, UI_SHARD_GROUP: '3/2' },
  });
  assert.notEqual(badGroup.status, 0);
});
