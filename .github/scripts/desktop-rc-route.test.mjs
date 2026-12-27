import test from 'node:test';
import assert from 'node:assert/strict';
import { formatGitHubOutputs, resolveDesktopReleasePlan } from './desktop-release-matrix.mjs';

test('RC Darwin runs on Linux without changing the publish contract', () => {
  for (const fullMatrix of [false, true]) {
    const plan = resolveDesktopReleasePlan('v2.8.1-rc.2', { fullMatrix });
    const outputs = new Map(formatGitHubOutputs(plan).trim().split('\n').map(line => {
      const i = line.indexOf('=');
      return [line.slice(0, i), line.slice(i + 1)];
    }));
    assert.equal(outputs.get('macos_on_linux'), 'true');
    const arches = fullMatrix ? ['arm64', 'amd64'] : ['arm64'];
    assert.deepEqual(JSON.parse(outputs.get('macos_arches')), arches);
    for (const arch of arches) {
      assert.ok(plan.artifactDirs.includes('desktop-macOS-' + arch));
      assert.ok(plan.updateTargets.includes('darwin-' + arch));
    }
    assert.equal(plan.expectedCounts.dmg, arches.length);
  }
});

test('stable and non-RC prereleases retain native macOS packaging', () => {
  for (const version of ['v2.8.1', 'v2.8.1-beta.2']) {
    assert.match(formatGitHubOutputs(resolveDesktopReleasePlan(version)), /^macos_on_linux=false$/m);
  }
});
