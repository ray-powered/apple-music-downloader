import assert from 'node:assert/strict';
import test from 'node:test';
import { collect, github, render } from './ci-health.mjs';

const now = Date.parse('2026-12-19T00:00:00Z');
const repo = 'owner/repo';
const run = (id, conclusion, run_attempt = 1, days = 1) => ({
  id, conclusion, run_attempt, created_at: new Date(now - days * 86400000).toISOString(),
  check_suite_node_id: `suite-${id}`,
});
const job = (id, conclusion, run_attempt, name = 'Tests', step = 'Test') => ({
  id, conclusion, run_attempt, name, steps: [{ name: step, number: 7, conclusion }],
});
const logs = `2026-12-17T15:01:02.0000000Z --- FAIL: TestQueue (10.01s)
    --- FAIL: TestQueue/secret (1.00s)
FAIL
FAIL\tamdl/internal/api\t10.032s
--- FAIL: TestTwo (0.01s)
FAIL\tamdl/apps/amdl\t0.02s
::warning::secret
--- FAIL: TestBad|secret (0.01s)
FAIL\tamdl/apps/amdl\t0.03s`;

function fixture({ pr = [], main = [], mainUnified = [], jobs = {}, suites = [], log = logs, cacheUsage = { active_caches_size_in_bytes: 0, active_caches_count: 0 } }) {
  const requests = [];
  const api = github(repo, 'test-token', async (url, options) => {
    requests.push(url);
    const { pathname, searchParams } = new URL(url);
    if (pathname.endsWith('/actions/cache/usage')) {
      return Response.json(cacheUsage);
    }
    if (pathname.endsWith('/main.yml/runs')) {
      const offset = (Number(searchParams.get('page')) - 1) * 100;
      return Response.json({ total_count: mainUnified.length, workflow_runs: mainUnified.slice(offset, offset + 100) });
    }
    if (pathname.endsWith('/ci.yml/runs')) {
      const list = searchParams.get('event') === 'push' ? main : pr;
      const offset = (Number(searchParams.get('page')) - 1) * 100;
      return Response.json({ total_count: list.length, workflow_runs: list.slice(offset, offset + 100) });
    }
    if (pathname === '/graphql') return Response.json({ data: { nodes: suites } });
    const id = pathname.match(/\/runs\/(\d+)\/jobs$/)?.[1];
    if (id && jobs[id]) return Response.json({ total_count: jobs[id].length, jobs: jobs[id] });
    if (pathname.endsWith('/steps/7/logs')) {
      return Response.redirect('https://example.com/signed-url');
    }
    if (url === 'https://example.com/signed-url' && !options.headers?.Authorization) {
      return new Response(log);
    }
    return new Response('secret', { status: 404 });
  });
  return { api, requests };
}

test('rank only failed Go jobs that later passed in the same green PR run', async () => {
  const { api, requests } = fixture({
    pr: [run(1, 'success', 3), run(2, 'failure', 2), run(3, 'cancelled', 2),
      run(4, 'success', 2), run(5, 'success', 2), run(6, 'success', 2)],
    jobs: {
      1: [job(11, 'failure', 1), job(12, 'failure', 2), job(13, 'success', 3)],
      2: [job(21, 'success', 1), job(22, 'failure', 2)],
      4: [job(41, 'failure', 1), job(42, 'success', 2, 'Different job')],
      5: [job(51, 'failure', 1, 'Tests', 'Set up Go'), job(52, 'success', 2)],
      6: [job(61, 'cancelled', 1), job(62, 'success', 2)],
    },
  });
  const result = await collect(api, now);
  const summary = render(result, repo);
  assert.match(summary, /`amdl\/internal\/api:TestQueue` \| 1 \| 0 \| 1 /);
  assert.match(summary, /`amdl\/apps\/amdl:TestTwo`/);
  assert.doesNotMatch(summary, /secret|TestBad|::warning/);
  assert.equal(requests.filter(url => url.endsWith('/logs')).length, 3);
  assert.equal(requests.some(url => url.includes('/runs/3/')), false);
  assert.match(summary, /PR rerun \| 2 \| 1 \| 0 \| 0 /);
  assert.match(summary, /Still red \| 1 \| 0 \| 0 \| 0 /);
});

test('main warnings: parse package groups, deduplicate matrix jobs per run, split rolling windows', async () => {
  const annotation = {
    annotationLevel: 'WARNING', title: 'Flaky test on main',
    message: 'Reran flaky test(s) passed: amdl/internal/api:TestQueue,TestTwo, amdl/apps/amdl:TestScript',
  };
  const nodes = [annotation, { ...annotation, title: 'secret' }, { ...annotation, message: 'secret' }];
  const check = { name: 'Race detector (api 2/2)', annotations: { totalCount: 3, nodes } };
  const { api, requests } = fixture({
    main: [run(7, 'success'), run(8, 'success', 1, 8)],
    suites: [7, 8].map(id => ({ id: `suite-${id}`, checkRuns: { totalCount: 2, nodes: [check, check] } })),
  });
  const summary = render(await collect(api, now), repo);
  for (const name of ['TestQueue', 'TestTwo', 'TestScript']) {
    assert.ok(summary.includes(`${name}\` | 0 | 1 | 0 `));
    assert.ok(summary.includes(`${name}\` | 0 | 2 | 0 `));
  }
  assert.doesNotMatch(summary, /secret/);
  assert.equal(requests.filter(url => url.endsWith('/graphql')).length, 1);
});

test('a main retry can recover while another job stays red; incomplete annotation lists are partial', async () => {
  const nodes = [{
    annotationLevel: 'WARNING', title: 'Flaky test on main',
    message: 'Reran flaky test(s) passed: amdl/internal/api:TestQueue',
  }];
  const check = { name: 'Tests', annotations: { totalCount: 11, nodes } };
  const { api } = fixture({
    main: [run(7, 'failure')],
    suites: [{ id: 'suite-7', checkRuns: { totalCount: 1, nodes: [check] } }],
    jobs: { 7: [job(71, 'failure', 1, 'Race detector (api 1/2)')] },
    log: `--- initial failure output: amdl/internal/api ---
--- FAIL: TestQueue (1.00s)
FAIL
[go-test-rerun] rerun still failed in amdl/internal/api: TestQueue`,
  });
  const summary = render(await collect(api, now), repo);
  assert.match(summary, /`amdl\/internal\/api:TestQueue` \| 0 \| 1 \| 1 /);
  assert.match(summary, /partial/i);
});

test('race timings compare complete first attempts (2-way and 3-way), by event and window, without job or log requests', async () => {
  function suite(id, apiSeconds, otherSeconds) {
    const mk = (group, arr) => arr.map((s, i) => ({
      name: `Race detector (${group} ${i + 1}/${arr.length})`,
      startedAt: new Date(now - s * 1000).toISOString(), completedAt: new Date(now).toISOString(),
      conclusion: 'SUCCESS', annotations: { totalCount: 0, nodes: [] },
    }));
    const nodes = [...mk('api', apiSeconds), ...mk('other', otherSeconds)];
    return { id: `suite-${id}`, checkRuns: { totalCount: nodes.length, nodes } };
  }
  const skipped = suite(3, [0, 0], [0, 0, 0]);
  for (const node of skipped.checkRuns.nodes) node.conclusion = 'SKIPPED';
  const duplicate = suite(4, [1, 2], [3, 4]);
  duplicate.checkRuns.nodes[3].name = duplicate.checkRuns.nodes[2].name;
  const { api, requests } = fixture({
    pr: [run(1, 'success'), run(2, 'success', 1, 9), run(3, 'success'), run(4, 'success'),
      run(5, 'success'), run(6, 'success'), run(7, 'success', 2), run(9, 'success')],
    main: [run(8, 'success')],
    suites: [suite(1, [20, 10], [90, 150, 120]), suite(2, [10, 40], [200, 110]), skipped, duplicate,
      suite(5, [10, 20], [30]), suite(6, [10, 20], [30, -1]), suite(7, [999, 999], [999, 999]),
      suite(8, [50, 50], [100, 101, 100]), suite(9, [], [])],
    jobs: { 7: [] },
  });
  const summary = render(await collect(api, now), repo);
  const [, week, month] = summary.split(/## Last \d+ days/);
  assert.match(week, /PR · other \| 1 \| 90 \/ 90 \| 150 \/ 150 \| 60 \/ 60 \| 0 \/ 1 \/ 0/);
  assert.match(month, /PR · other \| 2 \| 90 \/ 110 \| 150 \/ 200 \| 60 \/ 90 \| 1 \/ 1 \/ 0/);
  assert.match(week, /main · api \| 1 \| 50 \/ 50 \| 50 \/ 50 \| 0 \/ 0 \| 0 \/ 0/);
  assert.match(week, /4 incomplete/);
  assert.equal(requests.filter(url => url.includes('/jobs')).length, 1); // Existing PR rerun only.
  assert.equal(requests.filter(url => url.endsWith('/graphql')).length, 2);
});

test('main.yml runs strip CI / prefixes for warnings, race timings, and failures while ignoring non-CI jobs', async () => {
  const annotation = {
    annotationLevel: 'WARNING', title: 'Flaky test on main',
    message: 'Reran flaky test(s) passed: amdl/internal/api:TestQueue',
  };
  const nodes = [
    { name: 'Plan delivery', conclusion: 'SUCCESS', startedAt: new Date(now - 5000).toISOString(), completedAt: new Date(now).toISOString(), annotations: { totalCount: 0, nodes: [] } },
    ...[40, 60, 80, 100].map((s, i) => ({
      name: `CI / Race detector (${i < 2 ? 'api' : 'other'} ${1 + i % 2}/2)`,
      startedAt: new Date(now - s * 1000).toISOString(), completedAt: new Date(now).toISOString(),
      conclusion: 'SUCCESS', annotations: { totalCount: i === 0 ? 1 : 0, nodes: i === 0 ? [annotation] : [] },
    })),
  ];
  const { api } = fixture({
    mainUnified: [run(21, 'success'), run(22, 'failure')],
    suites: [{ id: 'suite-21', checkRuns: { totalCount: nodes.length, nodes } }],
    jobs: {
      22: [
        job(221, 'failure', 1, 'Publish main web demo build', 'Run demo archive action'),
        job(222, 'failure', 1, 'CI / Tests', 'Test'),
      ],
    },
  });
  const summary = render(await collect(api, now), repo);
  assert.match(summary, /`amdl\/internal\/api:TestQueue` \| 0 \| 1 \| 1 /);
  assert.match(summary, /main · api \| 1 \| 40 \/ 40 \| 60 \/ 60 \| 20 \/ 20 \| 0 \/ 1/);
  assert.match(summary, /Still red \| 1 \| 0 \| 0 \| 0 /);
});

test('desktop UI race jobs (legacy single and 2-way shards), CI wall speed, and cache usage warning render cleanly', async () => {
  const mk = (name, s) => ({
    name,
    startedAt: new Date(now - s * 1000).toISOString(),
    completedAt: new Date(now).toISOString(),
    conclusion: 'SUCCESS',
    annotations: { totalCount: 0, nodes: [] },
  });
  const legacyMain = {
    id: 'suite-31',
    checkRuns: {
      totalCount: 8,
      nodes: [
        mk('CI / Tests', 250),
        mk('CI / Race detector (desktop UI)', 420),
        mk('CI / Race detector (api 1/2)', 50),
        mk('CI / Race detector (api 2/2)', 55),
        mk('CI / Race detector (other 1/3)', 180),
        mk('CI / Race detector (other 2/3)', 160),
        mk('CI / Race detector (other 3/3)', 190),
        mk('Build main web demo', 110),
      ],
    },
  };
  const splitMain = {
    id: 'suite-32',
    checkRuns: {
      totalCount: 8,
      nodes: [
        mk('CI / Tests', 160),
        mk('CI / Race detector (desktop UI 1/2)', 140),
        mk('CI / Race detector (desktop UI 2/2)', 155),
        mk('CI / Race detector (api 1/2)', 52),
        mk('CI / Race detector (api 2/2)', 48),
        mk('CI / Race detector (other 1/3)', 175),
        mk('CI / Race detector (other 2/3)', 150),
        mk('CI / Race detector (other 3/3)', 185),
      ],
    },
  };
  const { api } = fixture({
    mainUnified: [run(31, 'success'), run(32, 'success')],
    suites: [legacyMain, splitMain],
    cacheUsage: { active_caches_size_in_bytes: Math.round(9.2 * 1024 * 1024 * 1024), active_caches_count: 60 },
  });
  const summary = render(await collect(api, now), repo);
  assert.match(summary, /Actions cache: 9\.20 \/ 10\.00 GiB \(92\.0%, 60 caches\) — \*\*WARNING: near 10 GiB eviction limit\*\*/);
  assert.match(summary, /main · desktop UI \| 2 \| 140 \/ 420 \| 155 \/ 420 \| 0 \/ 15 \| 0 \/ 1/);
  assert.match(summary, /main · api \| 2 \|/);
  assert.match(summary, /main · full CI \| 2 \| 185 \/ 420/);
  assert.match(summary, /\| Race detector \(desktop UI\) \| 1 \| 420 \| 420 \|/);
  assert.doesNotMatch(summary, /Build main web demo/);
});

test('leave a rate-limit reserve and do not leak API errors', async () => {
  const api = github(repo, 'test-token', async () =>
    new Response('secret', { status: 500, headers: { 'x-ratelimit-remaining': '95' } }));
  const summary = render(await collect(api, now), repo);
  assert.equal(api.calls, 1);
  assert.match(summary, /partial/i);
  assert.doesNotMatch(summary, /secret|test-token/);
});

test('a secondary limit honors Retry-After once and stops on a second refusal', async () => {
  const waits = [];
  const api = github(repo, 'test-token', async () =>
    new Response('', { status: 429, headers: { 'retry-after': '17' } }), ms => waits.push(ms));
  await collect(api, now);
  assert.deepEqual(waits, [17000]);
  assert.equal(api.calls, 2);
  assert.equal(api.stopped, true);
});

test('main GraphQL queries chunk at <=10 suites (avoiding RESOURCE_LIMITS_EXCEEDED) and speed summary discloses PR timing cap', async () => {
  const gqlBatchSizes = [];
  const prRuns = Array.from({ length: 205 }, (_, i) => run(1000 + i, 'success', 1, 1 + (i % 5)));
  const mainRuns = Array.from({ length: 15 }, (_, i) => run(2000 + i, 'success', 1, 1));
  const suites = [
    ...prRuns.map(r => ({
      id: r.check_suite_node_id,
      checkRuns: {
        totalCount: 1,
        nodes: [{ name: 'Tests', conclusion: 'SUCCESS', startedAt: new Date(now - 120000).toISOString(), completedAt: new Date(now).toISOString() }],
      },
    })),
    ...mainRuns.map(r => ({
      id: r.check_suite_node_id,
      checkRuns: {
        totalCount: 1,
        nodes: [{ name: 'CI / Tests', conclusion: 'SUCCESS', startedAt: new Date(now - 150000).toISOString(), completedAt: new Date(now).toISOString(), annotations: { totalCount: 0, nodes: [] } }],
      },
    })),
  ];
  const byId = new Map(suites.map(s => [s.id, s]));
  const api = github(repo, 'test-token', async (url, options) => {
    const { pathname, searchParams } = new URL(url);
    if (pathname.endsWith('/actions/cache/usage')) {
      return Response.json({ active_caches_size_in_bytes: 0, active_caches_count: 0 });
    }
    if (pathname.endsWith('/main.yml/runs')) {
      const offset = (Number(searchParams.get('page')) - 1) * 100;
      return Response.json({ total_count: mainRuns.length, workflow_runs: mainRuns.slice(offset, offset + 100) });
    }
    if (pathname.endsWith('/ci.yml/runs')) {
      const list = searchParams.get('event') === 'push' ? [] : prRuns;
      const offset = (Number(searchParams.get('page')) - 1) * 100;
      return Response.json({ total_count: list.length, workflow_runs: list.slice(offset, offset + 100) });
    }
    if (pathname === '/graphql') {
      const body = JSON.parse(options.body);
      gqlBatchSizes.push({ warnings: body.variables.warnings, len: body.variables.ids.length });
      return Response.json({ data: { nodes: body.variables.ids.map(id => byId.get(id) ?? null) } });
    }
    return new Response('', { status: 404 });
  });
  const summary = render(await collect(api, now), repo);
  const mainBatches = gqlBatchSizes.filter(b => b.warnings);
  const prBatches = gqlBatchSizes.filter(b => !b.warnings);
  assert.ok(mainBatches.length === 2 && mainBatches.every(b => b.len <= 10));
  assert.ok(prBatches.length === 8 && prBatches.every(b => b.len <= 25));
  assert.match(summary, /PR sample capped at newest 200\/205 green first attempts \(limit 200\)/);
});

test('bound the run list, surface missing data, never rank diagnostics or truncated logs', async () => {
  for (const log of [logs + '\nWARNING: DATA RACE', logs + 'x'.repeat(1024 * 1024)]) {
    const { api, requests } = fixture({
      pr: [run(1, 'success', 2), ...Array.from({ length: 1000 }, (_, i) => run(i + 2, 'success'))],
      main: [run(1002, 'success')], suites: [null],
      jobs: { 1: [job(11, 'failure', 1), job(12, 'success', 2)] }, log,
    });
    const summary = render(await collect(api, now), repo);
    assert.doesNotMatch(summary, /TestQueue|secret/);
    assert.match(summary, /1000\/1001/);
    assert.match(summary, /0\/1 main/);
    assert.match(summary, /partial/i);
    assert.equal(requests.filter(url => url.includes('event=pull_request')).length, 10);
  }
});
