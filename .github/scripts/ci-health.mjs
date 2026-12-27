// Read CI metadata, not PR checkouts or artifacts. Only failed Go steps need logs.
import { appendFileSync } from 'node:fs';
import { setTimeout as delay } from 'node:timers/promises';

const day = 86400000;
const goJob = /^(?:Tests|Race detector(?: \([a-z0-9 /]+\))?)$/i;
const pkg = /^amdl(?:\/[A-Za-z0-9_-]+)+$/;
const test = /^Test[A-Za-z0-9_]{0,180}$/;
const stripCI = name => String(name || '').replace(/^CI \/ /, '');

// First-pass PR timings need only the check metadata, not annotations or logs.
const query = `query($ids: [ID!]!, $warnings: Boolean!) {
  nodes(ids: $ids) { ... on CheckSuite {
    id
    checkRuns(first: 50, filterBy: { checkType: ALL }) {
      totalCount nodes {
        name conclusion startedAt completedAt
        annotations(first: 10) @include(if: $warnings) { totalCount nodes { annotationLevel title message } }
      }
    }
  } }
}`;

export function github(repo, token, request = fetch, pause = delay) {
  const api = { calls: 0, errors: 0, stopped: false, rateRetries: 0 };
  const deadline = Date.now() + 10 * 60000;
  api.read = async (path, ids, retry = true) => {
    if (api.stopped || api.calls >= 300 || Date.now() > deadline) {
      api.stopped = true;
      return null;
    }
    api.calls++;
    const url = ids ? 'https://api.github.com/graphql' : `https://api.github.com/repos/${repo}/${path}`;
    const signal = AbortSignal.timeout(20000);
    try {
      const res = await request(url, {
        headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
        method: ids ? 'POST' : 'GET',
        body: ids ? JSON.stringify({ query, variables: { ids, warnings: path === 'main' } }) : undefined,
        redirect: 'manual', signal,
      });
      const left = res.headers.get('x-ratelimit-remaining');
      if (left !== null && Number(left) < 100) api.stopped = true;
      if ([403, 429].includes(res.status)) {
        const wait = Number(res.headers.get('retry-after') || 60) * 1000;
        if (!api.stopped && retry && api.rateRetries < 2 && wait > 0 && Date.now() + wait < deadline) {
          api.rateRetries++;
          await pause(wait);
          return api.read(path, ids, false);
        }
        api.stopped = true;
      }
      if (path.endsWith('/logs') && res.status === 302) {
        // The signed HTTPS URL comes only from GitHub. Never forward the token.
        const location = res.headers.get('location');
        if (!location?.startsWith('https://')) throw new Error();
        const log = await request(location, { redirect: 'error', signal });
        if (!log.ok) throw new Error();
        const chunks = [];
        let bytes = 0;
        for await (const chunk of log.body) {
          bytes += chunk.length;
          if (bytes > 1024 * 1024) throw new Error();
          chunks.push(chunk);
        }
        return Buffer.concat(chunks).toString();
      }
      if (!res.ok) throw new Error();
      const data = await res.json();
      if (data.errors) throw new Error();
      return data;
    } catch {
      // Errors can contain signed URLs, response bodies or untrusted log text.
      api.errors++;
      return null;
    }
  };
  return api;
}

function readWarnings(run, suite) {
  const checks = suite?.checkRuns;
  if (!checks) return;
  run.suiteRead = checks.totalCount === checks.nodes.length;
  for (const { name, annotations } of checks.nodes) {
    if (!goJob.test(stripCI(name))) continue;
    if (!annotations || annotations.totalCount !== annotations.nodes.length) run.suiteRead = false;
    for (const a of annotations?.nodes ?? []) {
      if (a.annotationLevel !== 'WARNING' || a.title !== 'Flaky test on main') continue;
      const prefix = 'Reran flaky test(s) passed: ';
      if (!a.message.startsWith(prefix)) continue;
      for (const group of a.message.slice(prefix.length).split(', ')) {
        const [path, names, extra] = group.split(':');
        if (!pkg.test(path) || path.length > 180 || !names || extra !== undefined) continue;
        for (const name of names.split(',')) {
          if (test.test(name)) run.recovered.add(`${path}:${name}`);
        }
      }
    }
  }
}

function readLog(run, log) {
  if (!log) return 'missing';
  if (/WARNING:\s*DATA RACE|panic:|fatal error:|SIG(?:QUIT|SEGV|ABRT):/.test(log)) return 'diagnostic';
  // Go emits each package as a block. Ignore subtests, free-form output and
  // incomplete blocks. main's JSON wrapper also marks the package at the start.
  let pending = [];
  let wrapperPackage;
  let found = false;
  for (const raw of log.split(/\r?\n/)) {
    const line = raw.replace(/^\d{4}-\d\d-\d\dT[\d:.]+Z /, '');
    const header = line.match(/^--- initial failure output: (\S+) ---$/);
    if (header) {
      wrapperPackage = header[1];
      pending = [];
    }
    const failure = line.match(/^--- FAIL: (Test\w+) \([\d.]+s\)$/);
    if (failure && test.test(failure[1])) pending.push(failure[1]);
    const path = line === 'FAIL' ? wrapperPackage : line.match(/^FAIL\s+(\S+)(?:\s|$)/)?.[1];
    if (path && pkg.test(path) && path.length <= 180) {
      for (const name of pending) {
        (run.red ? run.unresolved : run.recovered).add(`${path}:${name}`);
        found = true;
      }
    }
    if (path || /^ok\s/.test(line)) {
      pending = [];
      wrapperPackage = undefined;
    }
  }
  return found ? 'named' : 'other';
}

async function readFailures(api, run) {
  const data = await api.read(`actions/runs/${run.id}/jobs?filter=all&per_page=100`);
  if (!data || data.jobs.length !== data.total_count) return;
  run.jobsRead = true;
  for (const job of data.jobs) {
    const ciName = stripCI(job.name);
    if (ciName === 'Build and test' || job.conclusion !== 'failure') continue;
    if (run.main && run.workflow === 'main.yml' && !String(job.name || '').startsWith('CI / ')) continue;
    if (run.red) {
      if (job.run_attempt !== run.run_attempt) continue;
    } else if (!data.jobs.some(j => j.name === job.name && j.run_attempt > job.run_attempt && j.conclusion === 'success')) {
      continue;
    }
    const step = job.steps?.find(s => s.conclusion === 'failure');
    if (goJob.test(ciName) && step?.name === 'Test') {
      const log = await api.read(`actions/jobs/${job.id}/steps/${step.number}/logs`);
      run.failures.push(readLog(run, log));
    } else if (isSetupFailure(step?.name)) {
      run.failures.push('setup');
    } else {
      run.failures.push('other');
    }
  }
}

export function isSetupFailure(name = '') {
  return /^(?:Checkout repository|Set up |Initialize containers|Retry Docker Buildx |Install test-only |Wait for test-only |Install CJK font |Wait for CJK font )/.test(name);
}

const raceGroups = ['desktop UI', 'api', 'other'];
const requiredRaceGroups = ['api', 'other'];
const raceShardName = /^Race detector \((desktop UI|api|other)(?: (\d+)\/(\d+))?\)$/;
const MAX_RED_SCANS = 30;
const MAX_PR_TIMING_SUITES = 200;
const MAIN_GRAPHQL_BATCH = 10; // Main suites fetch nested annotations; >15 hits GitHub RESOURCE_LIMITS_EXCEEDED.
const PR_GRAPHQL_BATCH = 25;
const CACHE_LIMIT_BYTES = 10 * 1024 * 1024 * 1024;
const CACHE_WARN_PCT = 85;

function readRace(run, checks) {
  if (!checks || checks.totalCount !== checks.nodes.length) return;
  const jobs = checks.nodes
    .map(j => ({ ...j, ciName: stripCI(j.name) }))
    .filter(j => j.ciName.startsWith('Race detector'));
  if (jobs.every(j => j.conclusion === 'SKIPPED') &&
      (jobs.length || checks.nodes.some(j => stripCI(j.name) === 'Light checks' && j.conclusion === 'SUCCESS'))) {
    run.race = null; // Light CI; distinguish it from missing or partial data.
    return;
  }
  if (!jobs.length) return;
  const parsed = {};
  for (const group of raceGroups) parsed[group] = { total: 0, shards: new Map() };
  for (const job of jobs) {
    const match = raceShardName.exec(job.ciName);
    if (!match) return;
    const [, group, idxStr, totalStr] = match;
    const idx = idxStr ? Number(idxStr) : 1;
    const total = totalStr ? Number(totalStr) : 1;
    if (!idxStr && group !== 'desktop UI') return;
    const minTotal = group === 'desktop UI' ? 1 : 2;
    if (!Number.isInteger(total) || total < minTotal || idx < 1 || idx > total) return;
    const bucket = parsed[group];
    if (bucket.total && bucket.total !== total) return;
    if (bucket.shards.has(idx)) return;
    if (job.conclusion !== 'SUCCESS') return;
    const seconds = (Date.parse(job.completedAt) - Date.parse(job.startedAt)) / 1000;
    if (!(seconds > 0)) return;
    bucket.total = total;
    bucket.shards.set(idx, seconds);
  }
  const groups = {};
  for (const group of raceGroups) {
    const { total, shards } = parsed[group];
    if (total === 0) {
      if (requiredRaceGroups.includes(group)) return;
      continue;
    }
    const minTotal = group === 'desktop UI' ? 1 : 2;
    if (total < minTotal || shards.size !== total) return;
    groups[group] = Array.from({ length: total }, (_, i) => shards.get(i + 1));
  }
  run.race = groups;
}

function readTimings(run, checks) {
  if (!checks || checks.totalCount !== checks.nodes.length) return;
  const scoped = checks.nodes
    .filter(j => !(run.main && run.workflow === 'main.yml') || String(j.name || '').startsWith('CI / '))
    .map(j => ({ ...j, ciName: stripCI(j.name) }));
  if (!scoped.length) return;
  if (scoped.some(j => j.ciName === 'Light checks' && j.conclusion === 'SUCCESS')) {
    run.timings = null; // Exclude light-only runs from full-CI speed baselines.
    return;
  }
  const jobs = new Map();
  let minStart = Infinity;
  let maxEnd = -Infinity;
  for (const j of scoped) {
    if (j.conclusion !== 'SUCCESS') continue;
    const start = Date.parse(j.startedAt);
    const end = Date.parse(j.completedAt);
    if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) continue;
    if (start < minStart) minStart = start;
    if (end > maxEnd) maxEnd = end;
    const seconds = Math.round((end - start) / 1000);
    if (seconds > 0 && j.ciName !== 'Build and test' && j.ciName !== 'Changed paths' && j.ciName !== 'GPU visual gate') {
      jobs.set(j.ciName, seconds);
    }
  }
  if (!Number.isFinite(minStart) || !Number.isFinite(maxEnd) || maxEnd <= minStart || !jobs.size) return;
  run.timings = { wall: Math.round((maxEnd - minStart) / 1000), jobs };
}

async function readSuites(api, runs, source) {
  const batchSize = source === 'main' ? MAIN_GRAPHQL_BATCH : PR_GRAPHQL_BATCH;
  for (let i = 0; i < runs.length && !api.stopped; i += batchSize) {
    const batch = runs.slice(i, i + batchSize);
    const data = await api.read(source, batch.map(r => r.suite));
    for (const run of batch) {
      run.suiteQueried = true;
      const suite = data?.data.nodes.find(s => s?.id === run.suite);
      if (run.main) readWarnings(run, suite);
      if (run.conclusion === 'success' && run.run_attempt === 1) {
        readRace(run, suite?.checkRuns);
        readTimings(run, suite?.checkRuns);
      }
    }
  }
}

async function mapLimit(items, limit, fn) {
  let cursor = 0;
  const workers = Array.from({ length: Math.min(limit, items.length) }, async () => {
    while (cursor < items.length) {
      const idx = cursor++;
      await fn(items[idx]);
    }
  });
  await Promise.all(workers);
}

export async function collect(api, now = Date.now()) {
  const runs = new Map();
  const coverage = [];
  const created = [now - 30 * day, now].map(t => new Date(t).toISOString().split('.')[0] + 'Z').join('..');
  // GitHub caps filtered workflow searches at 1,000 results. Split by event
  // (combined traffic already exceeds the cap), and expose any remaining gap.
  // Main pushes moved from ci.yml into main.yml; query both so the 30-day
  // rolling window stays continuous across the migration.
  for (const [event, workflows] of [['pull_request', ['ci.yml']], ['push', ['main.yml', 'ci.yml']]]) {
    const params = new URLSearchParams({ event, created, per_page: 100, exclude_pull_requests: true });
    if (event === 'push') params.set('branch', 'main');
    const start = runs.size;
    let total = 0;
    let anyTotal = false;
    let missingTotal = false;
    for (const workflow of workflows) {
      let wfTotal;
      for (let page = 1; page <= 10; page++) {
        const data = await api.read(`actions/workflows/${workflow}/runs?${params}&page=${page}`);
        if (!data) break;
        wfTotal ??= data.total_count;
        for (const r of data.workflow_runs) {
          runs.set(r.id, {
            id: r.id, workflow, time: Date.parse(r.created_at), main: event === 'push', suite: r.check_suite_node_id,
            conclusion: r.conclusion, run_attempt: r.run_attempt, red: r.conclusion === 'failure',
            rerun: event === 'pull_request' && r.conclusion === 'success' && r.run_attempt > 1,
            recovered: new Set(), unresolved: new Set(), failures: [],
          });
        }
        if (page * 100 >= wfTotal) break;
      }
      if (wfTotal === undefined) {
        missingTotal = true;
      } else {
        anyTotal = true;
        total += wfTotal;
      }
    }
    coverage.push({ count: runs.size - start, total: anyTotal && !missingTotal ? total : undefined });
  }
  const all = [...runs.values()].sort((a, b) => b.time - a.time);
  const main = all.filter(r => r.main && (r.red || r.conclusion === 'success'));
  // Interleave REST and GraphQL budgets fairly. A secondary limit near
  // the end of a month of annotations must not erase every PR recovery.
  await mapLimit(all.filter(r => r.rerun), 4, run => readFailures(api, run));
  await readSuites(api, main, 'main');
  // Spend the bounded request budget on recoveries and main suites before
  // unresolved reds; cap unresolved reds and PR timing suites so daily
  // health finishes comfortably under its timeout without tripping rate limits.
  await mapLimit(all.filter(r => r.red).slice(0, MAX_RED_SCANS), 4, run => readFailures(api, run));
  // Optional PR timings must never crowd out the existing failure scan.
  await readSuites(
    api,
    all.filter(r => !r.main && r.conclusion === 'success' && r.run_attempt === 1).slice(0, MAX_PR_TIMING_SUITES),
    'pr',
  );
  const cacheUsage = !api.stopped ? await api.read('actions/cache/usage') : null;
  return { all, now, coverage, api, cacheUsage };
}

function percentiles(values) {
  const sorted = [...values].sort((a, b) => a - b);
  const at = p => Math.round(sorted[Math.ceil(sorted.length * p) - 1]);
  return `${at(0.5)} / ${at(0.95)}`;
}

function speedSummary(runs) {
  const eligible = runs.filter(r => r.conclusion === 'success' && r.run_attempt === 1 && r.timings);
  if (!eligible.length) return [];
  const prFirstGreen = runs.filter(r => !r.main && r.conclusion === 'success' && r.run_attempt === 1);
  const prQueried = prFirstGreen.filter(r => r.suiteQueried).length;
  const prCapNote = prQueried < prFirstGreen.length
    ? ` PR sample capped at newest ${prQueried}/${prFirstGreen.length} green first attempts (limit ${MAX_PR_TIMING_SUITES}).`
    : '';
  const lines = ['', '### CI speed & slowest jobs', '',
    `Green first attempts on full CI (wall and job seconds, nearest-rank P50 / P95; light-only runs excluded).${prCapNote}`,
    '', '| Scope | Runs | Wall P50 / P95 (s) |', '|---|---:|---:|'];
  for (const [label, isMain] of [['PR · full CI', false], ['main · full CI', true]]) {
    const group = eligible.filter(r => r.main === isMain);
    if (!group.length) continue;
    lines.push(`| ${label} | ${group.length} | ${percentiles(group.map(r => r.timings.wall))} |`);
  }
  const byJob = new Map();
  for (const run of eligible) {
    for (const [name, sec] of run.timings.jobs.entries()) {
      if (!byJob.has(name)) byJob.set(name, []);
      byJob.get(name).push(sec);
    }
  }
  const ranked = [...byJob.entries()]
    .map(([name, vals]) => {
      const sorted = [...vals].sort((a, b) => a - b);
      const p50 = sorted[Math.ceil(sorted.length * 0.5) - 1];
      const p95 = sorted[Math.ceil(sorted.length * 0.95) - 1];
      return { name, count: vals.length, p50, p95 };
    })
    .sort((a, b) => b.p50 - a.p50 || b.p95 - a.p95 || a.name.localeCompare(b.name))
    .slice(0, 8);
  if (ranked.length) {
    lines.push('', '| Slowest CI job | Runs | P50 (s) | P95 (s) |', '|---|---:|---:|---:|');
    for (const row of ranked) {
      lines.push(`| ${row.name} | ${row.count} | ${row.p50} | ${row.p95} |`);
    }
  }
  return lines;
}

function raceSummary(runs) {
  const eligible = runs.filter(r => r.conclusion === 'success' && r.run_attempt === 1);
  const incomplete = eligible.filter(r => r.race === undefined).length;
  const lines = ['', '### Race shard balance', '',
    `Green first attempts, job seconds including setup (nearest-rank P50 / P95). ${incomplete} incomplete; skipped matrices excluded.`,
    '', '| Group | Runs | Fastest shard | Slowest shard | Spread | Slowest index (ties excluded) |',
    '|---|---:|---:|---:|---:|---:|'];
  for (const main of [false, true]) {
    for (const group of raceGroups) {
      const complete = eligible.filter(r => r.main === main && r.race?.[group]);
      if (!complete.length) continue;
      const tuples = complete.map(r => r.race[group]);
      const fastest = percentiles(tuples.map(t => Math.min(...t)));
      const slowest = percentiles(tuples.map(t => Math.max(...t)));
      const spread = percentiles(tuples.map(t => Math.max(...t) - Math.min(...t)));
      const maxShards = Math.max(...tuples.map(t => t.length));
      let idxCol = '-';
      if (maxShards >= 2) {
        const counts = Array.from({ length: maxShards }, () => 0);
        for (const t of tuples) {
          if (t.length < 2) continue;
          const hi = Math.max(...t);
          const winners = t.map((v, i) => (v === hi ? i : -1)).filter(i => i >= 0);
          if (winners.length === 1) counts[winners[0]]++;
        }
        idxCol = counts.join(' / ');
      }
      lines.push(`| ${main ? 'main' : 'PR'} · ${group} | ${tuples.length} | ${fastest} | ${slowest} | ${spread} | ${idxCol} |`);
    }
  }
  return lines;
}

export function render({ all, now, coverage, api, cacheUsage }, repo) {
  const [pr, push] = coverage.map(({ count, total }) => `${count}/${total ?? '?'}`);
  const lines = [
    `# CI health · ${new Date(now).toISOString()}`,
    `30-day list coverage: ${pr} PR, ${push} main. ${api.calls}/300 API calls, ${api.errors} errors.`,
    'Windows use run creation time. Counts are unique runs per Go test, not attempts or shards.',
    'Candidates: a failed PR job passed on rerun in the same green run, or a main job emitted the retry warning.',
    'Still-red counts use the final attempt only. Cancelled runs, setup failures and crash/race diagnostics never rank.',
  ];
  if (cacheUsage && Number.isFinite(cacheUsage.active_caches_size_in_bytes)) {
    const gib = cacheUsage.active_caches_size_in_bytes / (1024 * 1024 * 1024);
    const pct = (cacheUsage.active_caches_size_in_bytes / CACHE_LIMIT_BYTES) * 100;
    const count = cacheUsage.active_caches_count ?? '?';
    const warn = pct >= CACHE_WARN_PCT ? ' — **WARNING: near 10 GiB eviction limit**' : '';
    lines.push(`Actions cache: ${gib.toFixed(2)} / 10.00 GiB (${pct.toFixed(1)}%, ${count} caches)${warn}.`);
  }
  if (coverage.some(c => c.count !== c.total) || api.errors || api.stopped) {
    lines.push('', '**Partial data** — missing or truncated API results. Limits: 1,000 runs/event, 50 checks/suite, 10 annotations/check, 100 jobs/run, 1 MiB/log.');
  }
  for (const days of [7, 30]) {
    const runs = all.filter(r => r.time >= now - days * day);
    const main = runs.filter(r => r.main && (r.red || r.conclusion === 'success'));
    const reruns = runs.filter(r => r.rerun);
    const reds = runs.filter(r => r.red);
    const scanned = (list, field = 'jobsRead') => `${list.filter(r => r[field]).length}/${list.length}`;
    const partial = main.some(r => !r.suiteRead) || runs.some(r => (r.rerun || r.red) && !r.jobsRead);
    const cancelled = runs.filter(r => r.conclusion === 'cancelled').length;
    const green = runs.filter(r => r.conclusion === 'success').length;
    lines.push('', `## Last ${days} days`, '',
      `${runs.length} runs: ${green} green, ${reds.length} still red, ${cancelled} cancelled, ${runs.length - green - reds.length - cancelled} other/pending.`,
      `${partial ? '**Partial scan**' : 'Scanned'}: ${scanned(main, 'suiteRead')} main suites, ${scanned(reruns)} PR green reruns, ${scanned(reds)} red job lists.`,
      '', '| Failed jobs | Named Go | Setup/infra | Race/crash | Other | Log missing |',
      '|---|---:|---:|---:|---:|---:|');
    for (const [label, list] of [['PR rerun', reruns], ['Still red', reds]]) {
      const failures = list.flatMap(r => r.failures);
      const counts = ['named', 'setup', 'diagnostic', 'other', 'missing'].map(k => failures.filter(f => f === k).length);
      lines.push(`| ${label} | ${counts.join(' | ')} |`);
    }
    const byTest = new Map();
    for (const run of runs) {
      for (const name of new Set([...run.recovered, ...run.unresolved])) {
        if (!byTest.has(name)) byTest.set(name, { name, pr: 0, main: 0, red: 0 });
        const row = byTest.get(name);
        if (run.unresolved.has(name)) row.red++;
        if (run.recovered.has(name)) {
          row[run.main ? 'main' : 'pr']++;
          row.example ??= run.id;
        }
      }
    }
    const rows = [...byTest.values()].filter(row => row.example)
      .sort((a, b) => b.pr + b.main - a.pr - a.main || a.name.localeCompare(b.name));
    lines.push('', `### Flaky candidates · top ${Math.min(20, rows.length)} of ${rows.length}`, '',
      '| Package:test | PR rerun | Main retry | Still red | Example |', '|---|---:|---:|---:|---|');
    for (const { name, pr, main, red, example } of rows.slice(0, 20)) {
      lines.push(`| \`${name}\` | ${pr} | ${main} | ${red} | [run](https://github.com/${repo}/actions/runs/${example}) |`);
    }
    lines.push(...speedSummary(runs));
    lines.push(...raceSummary(runs));
  }
  return lines.join('\n') + '\n';
}

if (import.meta.main) {
  const { GITHUB_REPOSITORY: repo, GH_TOKEN, GITHUB_STEP_SUMMARY } = process.env;
  const report = await collect(github(repo, GH_TOKEN));
  appendFileSync(GITHUB_STEP_SUMMARY, render(report, repo));
  // Don't silently publish a clean-looking report after a permission failure.
  const main = report.all.filter(r => r.main && (r.red || r.conclusion === 'success'));
  const reruns = report.all.filter(r => r.rerun);
  if (report.coverage.some(c => c.total === undefined) ||
      (main.length && !main.some(r => r.suiteRead)) ||
      (reruns.length && !reruns.some(r => r.jobsRead))) process.exitCode = 1;
}
