import { fileURLToPath } from 'node:url';

// Reconstruct the plan independently of job-level `if` expressions. A
// missing need is not a skip, and a skipped required job is never a pass.
export function requireCI(needs, event) {
  const outputs = needs.changes?.outputs;
  for (const key of ['go', 'console', 'windows_os', 'gpu_visual']) {
    if (!['true', 'false'].includes(outputs?.[key])) throw new Error(`Missing or invalid changes.${key}`);
  }
  const full = outputs.go === 'true';
  const release = event !== 'pull_request' && event !== 'push';
  const required = {
    changes: true, unit: full, cross: full, lint: full, scripts: full, test: full, dist: full, upgrade: full, docker: full, light: !full,
    'gpu-gate': event === 'pull_request' && outputs.gpu_visual === 'true',
    'console-e2e': event !== 'pull_request' || outputs.console === 'true',
    'windows-os': (event !== 'pull_request' && full) || outputs.windows_os === 'true',
  };
  if (release && !full) throw new Error('Release requires full CI');
  for (const key of new Set([...Object.keys(required), ...Object.keys(needs)])) {
    const result = needs[key]?.result;
    if (result === 'success' || (result === 'skipped' && required[key] === false)) continue;
    throw new Error(`${key}: ${result ?? 'missing'} (required: ${required[key] !== false})`);
  }
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const needs = JSON.parse(process.env.NEEDS);
  for (const [key, job] of Object.entries(needs)) console.log(`${key}: ${job.result}`);
  requireCI(needs, process.env.GITHUB_EVENT_NAME);
}
