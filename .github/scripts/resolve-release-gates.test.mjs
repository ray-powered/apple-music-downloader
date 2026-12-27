import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { inspectPush, planRelease, requireRelease, fullChecks } from './resolve-release-gates.mjs';

const sha = 'a'.repeat(40);
const push = { id: 32, event: 'push', head_branch: 'main', head_sha: sha, status: 'completed', conclusion: 'success' };
const success = name => ({ name, run_id: push.id, head_sha: sha, status: 'completed', conclusion: 'success' });
const full = fullChecks.map(success);

function inspect(jobs, run = push, workflow = 'ci.yml') {
  return inspectPush('example/repo', sha, path => {
    if (path.includes('/workflows/main.yml/runs?')) {
      return workflow === 'main.yml' ? { total_count: 1, workflow_runs: [run] } : { total_count: 0, workflow_runs: [] };
    }
    if (path.includes('/workflows/ci.yml/runs?')) {
      return workflow === 'ci.yml' ? { total_count: 1, workflow_runs: [run] } : { total_count: 0, workflow_runs: [] };
    }
    assert.match(path, /\/runs\/32\/jobs\?filter=latest/);
    return { total_count: jobs.length, jobs };
  });
}

test('reuse is scoped to one full main CI push run, not same-named jobs from other events', () => {
  assert.equal(inspect(full).state, 'full');
  for (const delta of [{ head_sha: 'other' }, { event: 'pull_request' }, { head_branch: 'fork' }]) {
    assert.notEqual(inspect(full, { ...push, ...delta }).state, 'full');
  }
  for (const delta of [{ run_id: 31 }, { head_sha: 'other' }, { conclusion: 'skipped' }, { status: 'queued' }]) {
    const jobs = full.map(j => j.name === 'Race detector (other 3/3)' ? { ...j, ...delta } : j);
    assert.notEqual(inspect(jobs).state, 'full');
  }
  assert.notEqual(inspect(full.filter(j => j.name !== 'Cross-platform checks')).state, 'full');
  assert.notEqual(inspect(full.filter(j => j.name !== 'Race detector (desktop UI 1/2)')).state, 'full');
  assert.notEqual(inspect(full.filter(j => j.name !== 'Race detector (desktop UI 2/2)')).state, 'full');
  assert.notEqual(inspect(full.filter(j => j.name !== 'Lint and vulnerability scan')).state, 'full');
  assert.notEqual(inspect(full.filter(j => j.name !== 'Upgrade check')).state, 'full');
  assert.notEqual(inspect(full.filter(j => j.name !== 'Script tests')).state, 'full');
  assert.notEqual(inspect(full.filter(j => j.name !== 'Windows OS tests')).state, 'full');
  assert.notEqual(inspect(full.map(j => j.name === 'Windows OS tests' ? { ...j, conclusion: 'skipped' } : j)).state, 'full');
  assert.equal(inspectPush('example/repo', sha, () => { throw Error('outage'); }).state, 'unknown');
});

test('light or missing CI requires a full independent pass for stable and automatic RC', () => {
  const light = inspect([success('Build and test'), success('Light checks')]);
  const none = inspectPush('example/repo', sha, () => ({ total_count: 0, workflow_runs: [] }));
  for (const ci of [light, none]) {
    for (const prerelease of [false, true]) {
      const opts = { sha, prerelease, mode: 'auto' };
      assert.equal(planRelease(ci, opts), true);
      assert.throws(() => requireRelease(ci, { ...opts, passedSHA: 'wrong' }));
      requireRelease(ci, { ...opts, passedSHA: sha });
    }
  }
});

test('a known block fails preparation before spending the packaging and CI budget', () => {
  for (const state of ['unknown', 'failed', 'infrastructure', 'cancelled']) {
    for (const mode of ['auto', 'true', 'false']) {
      for (const prerelease of [false, true]) {
        const opts = { sha, mode, prerelease, passedSHA: sha };
        assert.throws(() => planRelease({ state }, opts), new RegExp(state));
        assert.throws(() => requireRelease({ state }, opts), new RegExp(state));
      }
    }
  }
});

test('publishing uses fresh evidence even after a green prepare decision', () => {
  const green = inspect(full);
  const pending = inspect(full, { ...push, status: 'in_progress', conclusion: null });
  const failed = inspect(full.map(j => j.name === 'Docker build' ? { ...j, conclusion: 'failure' } : j));
  for (const prerelease of [false, true]) {
    const opts = { sha, prerelease, mode: 'auto' };
    assert.equal(planRelease(green, opts), false);
    requireRelease(green, opts);
    assert.equal(planRelease(green, { ...opts, mode: 'true' }), true);
    assert.throws(() => requireRelease(green, { ...opts, mode: 'true' }));
    for (const ci of [pending, failed, { state: 'unknown' }, { state: 'cancelled' }]) {
      assert.throws(() => requireRelease(ci, { ...opts, passedSHA: sha }));
    }
  }
  const fast = { sha, prerelease: true, mode: 'false' };
  assert.equal(planRelease(pending, fast), false);
  requireRelease(pending, fast);
  assert.throws(() => requireRelease(failed, fast));
  assert.throws(() => requireRelease(pending, { ...fast, prerelease: false }));
  assert.equal(planRelease({ state: 'missing' }, { ...fast, prerelease: false }), true);
});

test('a failed child is not hidden by an in-progress aggregate; bootstrap differs from a failed build', () => {
  const pending = { ...push, status: 'in_progress', conclusion: null };
  const docker = { ...success('Docker build'), conclusion: 'failure' };
  for (const [name, state] of [['Retry Docker Buildx via Docker Hub', 'infrastructure'], ['Build image', 'failed']]) {
    const job = { ...docker, steps: [{ name, conclusion: 'failure' }] };
    const ci = inspect([job], pending);
    assert.equal(ci.state, state);
    assert.throws(() => requireRelease(ci, { sha, mode: 'auto', prerelease: true }));
  }
});

test('even fast RC cannot ignore a known non-pass while push CI is finishing', () => {
  const pending = { ...push, status: 'in_progress', conclusion: null };
  for (const [name, conclusion] of [['Build and test', 'failure'], ['Tests', 'timed_out'], ['Docker build', 'cancelled']]) {
    const ci = inspect([{ ...success(name), conclusion }], pending);
    assert.throws(() => requireRelease(ci, { sha, mode: 'false', prerelease: true }), name);
  }
});

test('main.yml push runs strip the CI / caller prefix and ignore downstream delivery or release jobs', () => {
  const inProgress = { ...push, status: 'in_progress', conclusion: null };
  const mainFull = [
    success('Plan delivery'),
    ...fullChecks.map(name => success(`CI / ${name}`)),
    { ...success('Release / Prepare release'), status: 'in_progress', conclusion: null },
    { ...success('Publish main web demo build'), conclusion: 'failure' },
  ];
  assert.equal(inspect(mainFull, inProgress, 'main.yml').state, 'full');

  const mainLight = [
    success('Plan delivery'),
    success('CI / Build and test'),
    success('CI / Light checks'),
    { ...success('Publish main web demo build'), status: 'in_progress', conclusion: null },
  ];
  assert.equal(inspect(mainLight, inProgress, 'main.yml').state, 'light');

  const mainFailed = [
    success('Plan delivery'),
    { ...success('CI / Tests'), conclusion: 'failure' },
    { ...success('CI / Build and test'), status: 'in_progress', conclusion: null },
  ];
  assert.deepEqual(inspect(mainFailed, inProgress, 'main.yml'), { state: 'failed', jobs: ['Tests'] });

  const mainPlanRunning = [{ ...success('Plan delivery'), status: 'in_progress', conclusion: null }];
  assert.equal(inspect(mainPlanRunning, inProgress, 'main.yml').state, 'pending');
});

test('parallelCI skips redundant inner gates while main.yml push CI is pending, but still gates publication on full pass', () => {
  const inProgress = { ...push, status: 'in_progress', conclusion: null };
  const pending = inspect([{ ...success('Plan delivery') }, { ...success('CI / Tests'), status: 'in_progress', conclusion: null }], inProgress, 'main.yml');
  const fullMain = inspect([success('Plan delivery'), ...fullChecks.map(name => success(`CI / ${name}`))], inProgress, 'main.yml');
  const lightMain = inspect([success('Plan delivery'), success('CI / Build and test'), success('CI / Light checks')], inProgress, 'main.yml');
  const failedMain = inspect([success('Plan delivery'), { ...success('CI / Tests'), conclusion: 'failure' }], inProgress, 'main.yml');

  for (const prerelease of [false, true]) {
    const opts = { sha, prerelease, mode: 'auto', parallelCI: true };
    // Pending parallel push CI skips duplicate inner gates, then publication still requires full CI.
    assert.equal(planRelease(pending, opts), false);
    assert.throws(() => requireRelease(pending, opts), /pending/);
    assert.doesNotThrow(() => requireRelease(fullMain, opts));
    assert.throws(() => requireRelease(failedMain, opts), /failed/);

    // Explicit Release-Gates: true still runs inner gates even in parallel mode.
    assert.equal(planRelease(pending, { ...opts, mode: 'true' }), true);

    // Light or missing push CI falls back to inner gates; failures abort immediately.
    assert.equal(planRelease(lightMain, opts), true);
    assert.equal(planRelease({ state: 'missing' }, opts), true);
    assert.throws(() => planRelease(failedMain, opts), /failed/);
  }
});

test('the reusable gate and push workflow use the same required checks', () => {
  const ci = readFileSync(new URL('../workflows/ci.yml', import.meta.url), 'utf8');
  for (const name of fullChecks) assert.ok(ci.includes('name: ' + name) || ci.includes("name: '" + name + "'"), name);
});
