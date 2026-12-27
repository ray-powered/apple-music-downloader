// Scope reuse to the main push CI gate (running inside main.yml, or legacy
// ci.yml push runs on older commits), never a PR, benchmark, Release or
// third-party status with the same display name. The final check happens after
// staging: prepare's snapshot is not permission to publish.
import { execFileSync } from 'node:child_process';
import { appendFileSync } from 'node:fs';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { isSetupFailure } from './ci-health.mjs';

export const fullChecks = [
  'Build and test', 'Changed paths', 'Build and checks', 'Cross-platform checks', 'Lint and vulnerability scan', 'Script tests', 'Tests',
  'Race detector (desktop UI 1/2)', 'Race detector (desktop UI 2/2)',
  'Race detector (api 1/2)', 'Race detector (api 2/2)',
  'Race detector (other 1/3)', 'Race detector (other 2/3)', 'Race detector (other 3/3)',
  'Release files', 'Upgrade check', 'Docker build', 'Console browser tests', 'Windows OS tests',
];

const ciJobNames = new Set([...fullChecks, 'Light checks', 'GPU visual gate']);
const stripCI = name => String(name || '').replace(/^CI \/ /, '');

function get(path) {
  return JSON.parse(execFileSync('gh', ['api', path], {
    encoding: 'utf8', timeout: 20000, maxBuffer: 4 * 1024 * 1024,
    stdio: ['ignore', 'pipe', 'pipe'],
  }));
}

function findPushRun(api, sha, read) {
  for (const workflow of ['main.yml', 'ci.yml']) {
    let runs;
    try {
      runs = read(`${api}/workflows/${workflow}/runs?branch=main&event=push&head_sha=${sha}&per_page=100`);
    } catch {
      if (workflow === 'main.yml') continue;
      return { state: 'unknown' };
    }
    if (!runs || runs.total_count !== runs.workflow_runs.length) return { state: 'unknown' };
    if (runs.total_count > 0) {
      return { workflow, run: runs.workflow_runs.sort((a, b) => b.id - a.id)[0] };
    }
  }
  return { state: 'missing' };
}

export function inspectPush(repo, sha, read = get) {
  const unknown = { state: 'unknown' };
  if (!repo || !sha) return unknown;
  const api = `repos/${repo}/actions`;
  try {
    const found = findPushRun(api, sha, read);
    if (!found.run) return found;
    const { workflow, run } = found;
    if (run.event !== 'push' || run.head_branch !== 'main' || run.head_sha !== sha) return unknown;
    const data = read(`${api}/runs/${run.id}/jobs?filter=latest&per_page=100`);
    const jobs = data.jobs;
    if (jobs.length !== data.total_count || jobs.some(j => j.run_id !== run.id || j.head_sha !== sha)) return unknown;

    // Inside main.yml, CI jobs live under the `CI / ` caller prefix alongside
    // downstream delivery and release jobs. Scope gate inspection to CI jobs
    // only so an in-progress Release (or a downstream Pages/Web Demo failure)
    // never masks or blocks a verified CI phase.
    const ciJobs = workflow === 'main.yml'
      ? jobs
          .filter(j => String(j.name || '').startsWith('CI / ') && ciJobNames.has(stripCI(j.name)))
          .map(j => ({ ...j, ciName: stripCI(j.name) }))
      : jobs.map(j => ({ ...j, ciName: j.name }));

    // Prefer the underlying failure when the aggregate also failed. A job
    // can already be red while the enclosing run is still in progress.
    const blocked = ciJobs.filter(j => j.conclusion && !['skipped', 'success'].includes(j.conclusion));
    const failures = blocked.filter(j => j.ciName !== 'Build and test');
    if (failures.length) {
      if (failures.every(j => j.conclusion === 'cancelled')) return { state: 'cancelled' };
      const infra = failures.every(j => j.steps?.some(s => s.conclusion === 'failure' && isSetupFailure(s.name)));
      return { state: infra ? 'infrastructure' : 'failed', jobs: failures.map(j => j.ciName) };
    }
    if (blocked.length) return { state: 'failed', jobs: ['Build and test'] };

    const ciComplete = ciJobs.length > 0 &&
      ciJobs.every(j => j.status === 'completed' && ['skipped', 'success'].includes(j.conclusion));
    const passed = name => ciJobs.some(j => j.ciName === name && j.status === 'completed' && j.conclusion === 'success');

    if (workflow === 'main.yml') {
      if (ciComplete && passed('Build and test')) {
        if (passed('Light checks')) return { state: 'light' };
        if (fullChecks.every(passed)) return { state: 'full' };
      }
      if (run.status !== 'completed') return { state: 'pending' };
      if (run.conclusion !== 'success') return { state: run.conclusion === 'cancelled' ? 'cancelled' : 'failed' };
      return unknown;
    }

    if (run.status !== 'completed') return { state: 'pending' };
    if (run.conclusion !== 'success') return { state: run.conclusion === 'cancelled' ? 'cancelled' : 'failed' };
    if (!ciComplete || !passed('Build and test')) return unknown;
    if (passed('Light checks')) return { state: 'light' };
    if (fullChecks.every(passed)) return { state: 'full' };
    return unknown;
  } catch {
    return unknown;
  }
}

const fastRC = opts => opts.prerelease && opts.mode === 'false';

export function planRelease(ci, opts) {
  if (!['full', 'light', 'missing', 'pending'].includes(ci.state)) {
    throw new Error(`Release blocked for ${opts.sha}: push CI ${ci.state} ${ci.jobs?.join(', ') ?? ''}; resolve push CI before packaging`);
  }
  if (fastRC(opts)) return false;
  // When invoked by main.yml in parallel with push CI, skip redundant inner
  // gates while push CI is still running; --publish will wait for and verify
  // the full push CI gate before publishing.
  if (opts.parallelCI && opts.mode !== 'true' && ci.state === 'pending') return false;
  return opts.mode === 'true' || ci.state !== 'full';
}

export function requireRelease(ci, opts) {
  if (!opts.sha) throw new Error('Missing release SHA');
  if (fastRC(opts) && ['full', 'light', 'missing', 'pending'].includes(ci.state)) return;
  if (ci.state === 'full' && opts.mode !== 'true') return;
  if (['full', 'light', 'missing'].includes(ci.state) && opts.passedSHA === opts.sha) return;
  throw new Error(`Release blocked for ${opts.sha}: push CI ${ci.state} ${ci.jobs?.join(', ') ?? ''}; need a completed full gate on this commit`);
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const opts = {
    sha: process.env.GITHUB_SHA,
    prerelease: process.env.PRERELEASE === 'true',
    mode: process.env.INPUT_RUN_GATES || 'auto',
    passedSHA: process.env.PASSED_SHA,
    parallelCI: process.env.PARALLEL_CI === 'true',
  };
  const inspect = () => inspectPush(process.env.GITHUB_REPOSITORY, opts.sha);
  let ci = inspect();
  console.log(`Push CI at ${opts.sha}: ${ci.state}; mode=${opts.mode}, fast RC=${fastRC(opts)}, parallel CI=${opts.parallelCI}`);
  const publish = process.argv[2] === '--publish';
  // Retry transient reads at both checkpoints. Only wait on running jobs
  // at publication; packaging can already start in parallel. Allow longer
  // polling when main.yml runs release packaging in parallel with push CI.
  const maxPolls = publish && opts.parallelCI ? 48 : 12;
  for (let i = 0; i < maxPolls; i++) {
    const waitForPush = publish && ci.state === 'pending' && !fastRC(opts);
    if (!waitForPush && !(ci.state === 'unknown' && i < 2)) break;
    await delay(15000);
    ci = inspect();
    console.log(`Push CI: ${ci.state}`);
  }
  if (publish) {
    requireRelease(ci, opts);
  } else {
    const output = `run_gates=${planRelease(ci, opts)}\n`;
    if (process.env.GITHUB_OUTPUT) appendFileSync(process.env.GITHUB_OUTPUT, output);
    process.stdout.write(output);
  }
}
