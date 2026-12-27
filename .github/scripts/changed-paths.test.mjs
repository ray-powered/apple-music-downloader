import assert from 'node:assert/strict';
import { globSync, readFileSync } from 'node:fs';
import { dirname } from 'node:path';
import { test } from 'node:test';
import { classify } from './changed-paths.mjs';

test('a potentially truncated API response cannot downgrade the gate', () => {
  const files = Array.from({ length: 3000 }, (_, i) => `docs/${i}.md`);
  for (const [event, limit] of [['push', 300], ['pull_request', 3000]]) {
    assert.equal(classify(files.slice(0, limit - 1), event).go, false);
    assert.deepEqual(classify(files.slice(0, limit), event), classify([]));
  }
});

test('Windows-only tests are selected by both the path rule and the native test command', async () => {
  const { windowsTests } = await import('./windows-tests.mjs');
  const cwd = new URL('../../', import.meta.url);
  for (const file of globSync('{apps,internal,tools}/**/*_test.go', { cwd, exclude: ['**/node_modules/**', '**/testdata/**'] })) {
    const path = file.replaceAll('\\', '/');
    const source = readFileSync(new URL(path, cwd), 'utf8');
    if (!/_windows(?:_\w+)?_test\.go$/.test(path) && !/^\/\/go:build windows\b/m.test(source)) continue;
    const pkg = dirname(path);
    assert.equal(classify([path]).windows_os, true, path);
    assert.equal(classify([`${pkg}/shared.go`]).windows_os, true, pkg);
    assert.ok(Object.hasOwn(windowsTests, pkg), `missing Windows package ${pkg}`);
    for (const [, name] of source.matchAll(/^func (Test\w+)\(/gm)) {
      assert.match(name, new RegExp(windowsTests[pkg].run || ''), path);
    }
  }
});

test('the console browser tests run for the console, the API spec and the CI files', () => {
  for (const f of ['apps/console/static/css/queue.css', 'apps/console/e2e/queue.spec.mjs',
    'internal/api/openapi.yaml', '.github/workflows/ci.yml', '.github/scripts/changed-paths.mjs']) {
    assert.equal(classify([f]).console, true, f);
  }
  assert.equal(classify(['README.md', 'docs/api.md', 'apps/site/build.mjs', 'internal/jobs/jobs.go', 'internal/api/events.go']).console, false);
  assert.equal(classify(['internal/jobs/jobs.go', 'apps/console/static/js/api.js']).console, true);
  for (const f of ['internal/demo/api.go', 'internal/domain/event.go', 'go.sum']) {
    assert.equal(classify([f]).console, true, f);
  }
});

test('an unknown change list runs every job', () => {
  assert.deepEqual(classify([]), { go: true, windows_os: true, console: true, pages: true, gpu_visual: true });
  assert.deepEqual(classify(['', '\n']), { go: true, windows_os: true, console: true, pages: true, gpu_visual: true });
});

test('gpu_visual runs only when desktop UI/motion/rendering/theme paths change', () => {
  for (const f of [
    'apps/desktop/internal/ui/home.go',
    'apps/desktop/internal/brand/brand.go',
    'apps/desktop/internal/brand/assets/mark-dark.png',
    'apps/desktop/internal/motion/spring.go',
    'apps/desktop/internal/golden/testdata/home_dark.png',
    'apps/desktop/internal/app/gpu_motion_test.go',
    'apps/desktop/locales/en.json',
    'internal/themes/palette.go',
  ]) {
    assert.equal(classify([f]).gpu_visual, true, f);
  }
  for (const f of [
    'README.md',
    'internal/jobs/jobs.go',
    'apps/console/static/app.js',
    'apps/site/build.mjs',
    'go.mod',
    '.github/workflows/ci.yml',
    'apps/desktop/internal/app/player_test.go',
    'apps/desktop/internal/shell/shell.go',
    'apps/desktop/internal/app/material.go',
    'apps/desktop/internal/app/fonts_pack.go',
  ]) {
    assert.equal(classify([f]).gpu_visual, false, f);
  }
});

test('pages runs only when website, shared screenshots, Makefile, or main.yml changes, even when forceFull is set', () => {
  for (const f of ['apps/site/build.mjs', 'apps/site/content/en.json', 'docs/assets/desktop-player.webp', 'Makefile', '.github/workflows/main.yml']) {
    assert.equal(classify([f]).pages, true, f);
  }
  for (const f of ['README.md', 'docs/assets/architecture.svg', 'internal/jobs/jobs.go', '.github/release-notes/v2.6.7.md', '.github/workflows/ci.yml']) {
    assert.equal(classify([f]).pages, false, f);
  }
  assert.deepEqual(classify(['.github/release-notes/v2.6.7.md'], 'push', { forceFull: true }), {
    go: true,
    windows_os: true,
    console: true,
    pages: false,
    gpu_visual: false,
  });
  assert.deepEqual(classify(['apps/site/build.mjs'], 'push', { forceFull: true }), {
    go: true,
    windows_os: true,
    console: true,
    pages: true,
    gpu_visual: false,
  });
});

test('the windows OS boundary tests run only for Windows/OS-boundary paths', () => {
  for (const f of ['internal/media/rename_windows.go', 'internal/media/rename.go', 'internal/jobs/jobs.go',
    'internal/credstore/credstore.go', 'internal/cloudupload/queue.go', 'internal/upgrade/upgrade.go',
    '.github/scripts/windows-tests.json', '.github/scripts/windows-tests.mjs', '.github/scripts/go-test-results.mjs',
    'tools/repocheck/windows_paths_test.go',
    'internal/sysproc/execfile.go', 'internal/local/lock.go', 'internal/hooks/dispatcher.go',
    'internal/hooks/testdata/input.json', 'apps/amdl/internal/service/testdata/service.conf',
    'internal/api/storage_info.go', 'internal/api/storage_probe.go', 'apps/amdl/internal/service/service.go',
    'go.mod', '.github/workflows/ci.yml', '.github/workflows/main.yml']) {
    assert.equal(classify([f]).windows_os, true, f);
  }
  for (const f of ['README.md', 'apps/desktop/internal/ui/home.go', 'apps/console/static/app.js']) {
    assert.equal(classify([f]).windows_os, false, f);
  }
});

test('documentation, agent rules, the website and the console skip the Go jobs', () => {
  for (const f of ['docs/api.md', 'README.md', 'README.zh-CN.md', 'GLOSSARY.md', 'AGENTS.md', 'CLAUDE.md', 'REVIEW.md',
    'internal/db/AGENTS.md', '.claude/hooks/guard-commands.mjs', 'apps/site/build.mjs', 'apps/console/static/app.js',
    '.github/ISSUE_TEMPLATE/bug_report.yml', '.github/pull_request_template.md',
    '.github/release-notes/v2.0.0.md', '.github/release.yml',
    '.github/scripts/issue-intake/publish.mjs', '.github/workflows/issue-intake.yml',
    '.github/workflows/upstream-watch.yml', 'LICENSE']) {
    assert.equal(classify([f]).go, false, f);
  }
  assert.equal(classify(['docs/api.md', 'apps/console/static/app.js', 'apps/site/content/en.json']).go, false);
  assert.equal(classify(['.github/scripts/issue-intake/publish.mjs', 'internal/api/events.go']).go, true);
});

// Go tests read these light files (tools/repocheck the console's status.js,
// album-progress.js and docs/api.md), so a change to only them skips the Go
// jobs and the light job runs those packages instead; tools/repocheck
// TestLightPathsReadByGoTestsAreCovered checks the packages against ci.yml.
test('light files that Go tests read are light, not Go changes', () => {
  for (const f of ['apps/console/static/js/lib/status.js', 'apps/console/static/js/lib/album-progress.js', 'docs/api.md']) {
    assert.equal(classify([f]).go, false, f);
  }
  assert.equal(classify(['docs/api.md', 'internal/api/events.go']).go, true);
});

test('anything else, embedded Markdown included, runs the Go jobs', () => {
  for (const f of ['internal/jobs/jobs.go', 'apps/amdl/skill/SKILL.md', 'configs/config.example.yaml', 'Makefile', 'go.mod',
    '.github/workflows/ci.yml', '.github/workflows/main.yml', 'deploy/server/Dockerfile', 'tools/upgradecheck/run.sh', 'apps/desktop/internal/ui/x.go']) {
    assert.equal(classify([f]).go, true, f);
  }
  assert.equal(classify(['docs/api.md', 'internal/jobs/jobs.go']).go, true);
});
