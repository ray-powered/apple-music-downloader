import assert from 'node:assert/strict';
import test from 'node:test';
import { requireCI } from './ci-gate.mjs';

function results(go, console, windows_os, gpu_visual = false, prGpuRan = gpu_visual) {
  const job = (run) => ({ result: run ? 'success' : 'skipped' });
  return {
    changes: {
      ...job(true),
      outputs: {
        go: String(go),
        console: String(console),
        windows_os: String(windows_os),
        gpu_visual: String(gpu_visual),
      },
    },
    'gpu-gate': job(prGpuRan),
    unit: job(go), cross: job(go), lint: job(go), scripts: job(go), test: job(go), dist: job(go), docker: job(go), upgrade: job(go), light: job(!go),
    'console-e2e': job(console), 'windows-os': job(windows_os),
  };
}

test('only planned skips are accepted; a main push always needs the browser and PR UI edits require gpu-gate', () => {
  requireCI(results(false, false, false), 'pull_request');
  requireCI(results(true, false, false), 'pull_request');
  requireCI(results(true, false, false, true, true), 'pull_request');
  assert.throws(() => requireCI(results(true, false, false, true, false), 'pull_request'), /gpu-gate/);
  requireCI(results(true, true, true, true, false), 'workflow_dispatch');
  requireCI(results(false, true, false, false, false), 'push');
  requireCI(results(true, true, true, true, false), 'push');
  assert.throws(() => requireCI(results(true, true, false), 'push'), /windows-os/);
  assert.throws(() => requireCI(results(false, false, false), 'push'), /console-e2e/);
  assert.throws(() => requireCI(results(true, false, false), 'workflow_dispatch'));
  for (const key of ['changes', 'gpu-gate', 'windows-os', 'console-e2e', 'test', 'unit', 'cross', 'lint', 'scripts', 'dist', 'upgrade', 'docker']) {
    for (const result of ['skipped', 'cancelled', 'failure', undefined]) {
      const needs = results(true, true, true, true, true);
      needs[key].result = result;
      assert.throws(() => requireCI(needs, 'pull_request'), new RegExp(key));
    }
  }
});

test('unknown path outputs and missing dependencies fail closed', () => {
  for (const key of ['go', 'windows_os', 'console', 'gpu_visual']) {
    const needs = results(false, false, false);
    delete needs.changes.outputs[key];
    assert.throws(() => requireCI(needs, 'pull_request'));
  }
  const needs = results(false, true, false);
  delete needs.light;
  assert.throws(() => requireCI(needs, 'pull_request'), /light/);
  assert.throws(() => requireCI({ ...needs, light: { result: 'skipped' } }, 'pull_request'));
});
