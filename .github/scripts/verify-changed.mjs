#!/usr/bin/env node
// Runs a fast, change-scoped local verification gate before a commit or PR.
//
// Compared to full `make verify`, `make verify-changed` inspects the files
// touched relative to the base branch (default: origin/main) plus working-tree
// changes, reuses changed-paths.mjs for light-only paths, and uses `go list`
// reverse dependencies to run only affected Go vet/staticcheck/test packages
// and relevant Node test suites while keeping cheap repo-wide invariants
// (gofmt on touched files, tools/repocheck, cross-OS/WASM vet, i18n-check,
// and scoped desktop UI checks).
//
// Usage:
//   node .github/scripts/verify-changed.mjs [--base <ref>] [--dry-run] [--all]
//   node .github/scripts/verify-changed.mjs --files a.go,b.md --dry-run
import { execFileSync, spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, globSync, lstatSync, mkdtempSync, readdirSync, readFileSync, rmSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { styleText } from 'node:util';

import { classify } from './changed-paths.mjs';
import { checkGoTests } from './go-test-results.mjs';
import { coveragePct, evaluateDiffCoverageGate, matchSceneIgnore, validateManifestStructure } from './gpu-visual-diff.mjs';
import {
  canonicalizeGpuDiffAllowList,
  computeCommitUiGpuFingerprint,
  computeUiGpuFingerprintFromEntries,
  computeWorkingTreeUiGpuFingerprint,
  DEFAULT_GPU_DIFF_MIN_COVERAGE,
  DEFAULT_GPU_DIFF_MIN_STMTS,
  gitBlobSha1,
  isHardwareRenderer,
  isMainModule,
  isUiGpuStampFile,
  isValidMinDiffCoverage,
  parseGpuDiffAllowList,
  parseGpuDiffMinCoverage,
  readUiGpuVerificationStamps,
  recordUiGpuVerificationStamp,
  removeUiGpuVerificationStamp,
  UI_GPU_STAMP_FILENAME,
  UI_GPU_STAMP_PATTERNS,
} from './gpu-visual-gate.mjs';
import {
  computeVerifyGpuSnapshot,
  DESKTOP_SCENE_KINDS,
  invalidateVerifiedGpuCacheByUiFingerprint,
  invalidateVerifiedGpuCacheEntry,
  parseGpuBandingResult,
  readVerifiedGpuCacheEntry,
  resolveDefaultBaseRef,
  resolveVerifyGpuCacheDir,
  VERIFY_GPU_CACHE_SCHEMA,
  writeVerifiedGpuCacheEntry,
} from './verify-gpu-cache.mjs';

export {
  computeCommitUiGpuFingerprint,
  computeUiGpuFingerprintFromEntries,
  computeWorkingTreeUiGpuFingerprint,
  DEFAULT_GPU_DIFF_MIN_COVERAGE,
  DEFAULT_GPU_DIFF_MIN_STMTS,
  gitBlobSha1,
  isHardwareRenderer,
  isMainModule,
  isUiGpuStampFile,
  parseGpuDiffAllowList,
  parseGpuDiffMinCoverage,
  readUiGpuVerificationStamps,
  recordUiGpuVerificationStamp,
  UI_GPU_STAMP_FILENAME,
  UI_GPU_STAMP_PATTERNS,
};

const MODULE_PATH = 'amdl';
const STATICCHECK_VERSION = process.env.STATICCHECK_VERSION || 'v0.8.2';
const ACTIONLINT_VERSION = process.env.ACTIONLINT_VERSION || 'v1.7.12';
const GO_BIN = process.env.GO || 'go';
const GO_BUILD_FLAGS = (process.env.GO_BUILD_FLAGS ?? '-trimpath').trim().split(/\s+/).filter(Boolean);

// Files whose edits can affect the entire build/test/lint matrix; fall back to
// full `make verify` whenever any of them change.
const FULL_VERIFY_PATTERNS = [
  /^go\.(mod|sum)$/,
  /^Makefile$/,
  /^staticcheck\.conf$/,
  /^\.github\/workflows\/ci\.yml$/,
  /^\.github\/workflows\/main\.yml$/,
  /^\.github\/scripts\/auto-release\.mjs$/,
  /^\.github\/scripts\/changed-paths\.mjs$/,
  /^\.github\/scripts\/windows-tests\.json$/,
  /^\.github\/scripts\/cover-ui\.sh$/,
  /^\.github\/scripts\/gpu-visual-diff\.mjs$/,
  /^\.github\/scripts\/gpu-visual-gate\.mjs$/,
  /^\.github\/scripts\/test-ui-split\.sh$/,
  /^\.github\/scripts\/verify-changed\.mjs$/,
  /^\.github\/scripts\/verify-gpu-cache\.mjs$/,
  /^scripts\/ui-preview\.sh$/,
];

// Only GPU stamp inputs run the full render suites. Other changes reaching
// these packages compile-check them, with a CPU-only UI subset for business inputs.
const DESKTOP_UI_IMPORT = 'amdl/apps/desktop/internal/ui';
export const HEAVY_UI_RENDER_PKGS = new Set([
  DESKTOP_UI_IMPORT,
  'amdl/apps/desktop/internal/golden',
]);

export const DESKTOP_UI_PKG = importPathToRelSpec(DESKTOP_UI_IMPORT);

const UI_BEHAVIOR_TESTS = Object.freeze([
  'TestPost28RedownloadPreviewAndExecutionParity',
  'TestSearchSongOpenButtonActivation',
  'TestTheKeyboardAndMenuMoveAQueuedJob',
  'TestLibrarySameRegionDualAccountMVQuickPlayAndPreviewPlayCarrySelectedAccount',
  'TestMVCardBodyOpensPreviewDetailWhileDownloadButtonQueuesDirectly',
  'TestNavigationMVPreviewEdgeCasesLinksArtistAsyncCancelAndDBReset',
]);

function isUiBehaviorInput(file) {
  if (file === 'internal/api/openapi.yaml') return true;
  if (!file.endsWith('.go') || file.endsWith('_test.go') || file.endsWith('/doc.go')) return false;
  const dir = path.posix.dirname(file);
  return dir === 'apps/desktop/internal/store' ||
    /^internal\/(accounts|api|applelibrary|client|cloudupload|config|db|domain|events|format|jobs|librarysync|media)$/.test(dir);
}

// Balanced 4-way RE2-safe disjoint partition for `apps/desktop/internal/ui`.
// Kept identical across verify-changed.mjs, test-ui-split.sh, and cover-ui.sh.
// Shards 1-2 are pure CPU (`TestGPUDiffSettings*` + pure-CPU
// Settings{Narrow,Wheel,Scroll} / Rule / RemoteWrapper vs other
// `TestGPUDiff*`); Shards 3-4 split the remaining GPU + CPU tests so only 2
// processes touch the hardware GPU. Shard 4 skips the exact union of Shards
// 1-3 so every top-level test, subtest, Example*, and Fuzz* seed runs exactly
// once while preserving Go's native test cache.
export const DESKTOP_UI_TEST_SHARDS = Object.freeze([
  Object.freeze({ name: 'ui-1', flag: '-run', pattern: '^Test(GPUDiffSettings|Settings(Narrow|Wheel|Scroll)|Rule|RemoteWrapper)' }),
  Object.freeze({ name: 'ui-2', flag: '-run', pattern: '^TestGPUDiff[^S]' }),
  Object.freeze({ name: 'ui-3', flag: '-run', pattern: '^Test(GPUVisual|[A-FH-N])' }),
  Object.freeze({ name: 'ui-4', flag: '-skip', pattern: '^Test(GPUDiffSettings|Settings(Narrow|Wheel|Scroll)|Rule|RemoteWrapper|GPUDiff[^S]|GPUVisual|[A-FH-N])' }),
]);

// Plan `go test` invocations for `pkgs`, sharding `apps/desktop/internal/ui`
// into 4 parallel processes alongside any remaining non-UI packages unless
// disabled via `splitUi: false` (`TEST_UI_SPLIT=0`).
export function planGoTestInvocations(pkgs, {
  goBin = GO_BIN,
  buildFlags = GO_BUILD_FLAGS,
  splitUi = process.env.TEST_UI_SPLIT !== '0',
} = {}) {
  const pkgList = Array.isArray(pkgs) ? pkgs.filter(Boolean) : [];
  if (pkgList.length === 0) return [];

  const uiPkg = splitUi
    ? pkgList.find((p) => p === DESKTOP_UI_PKG || p === DESKTOP_UI_IMPORT)
    : null;
  if (!uiPkg) {
    return [{
      label: 'go test',
      cmd: goBin,
      args: ['test', ...buildFlags, ...pkgList],
      capture: false,
    }];
  }

  const otherPkgs = pkgList.filter((p) => p !== uiPkg);
  const invocations = [];
  if (otherPkgs.length > 0) {
    invocations.push({
      label: 'go test (non-ui)',
      cmd: goBin,
      args: ['test', ...buildFlags, ...otherPkgs],
      capture: true,
    });
  }
  for (const shard of DESKTOP_UI_TEST_SHARDS) {
    invocations.push({
      label: `go test (${shard.name})`,
      cmd: goBin,
      args: ['test', ...buildFlags, `${shard.flag}=${shard.pattern}`, uiPkg],
      capture: true,
    });
  }
  return invocations;
}

// Non-Go / cross-package data files mapped directly to the Go packages that
// load or validate them.
const EXTRA_PACKAGE_MAPPINGS = [
  { pattern: /^internal\/api\/openapi\.yaml$/, pkgs: ['amdl/internal/api', 'amdl/internal/capability'] },
  { pattern: /^configs\//, pkgs: ['amdl/internal/config', 'amdl/internal/hooks', 'amdl/tools/repocheck'] },
  { pattern: /^apps\/amdl\/skill\//, pkgs: ['amdl/apps/amdl/skill', 'amdl/apps/amdl'] },
  { pattern: /^apps\/desktop\/locales\//, pkgs: ['amdl/apps/desktop/locales', 'amdl/apps/desktop/internal/ui', 'amdl/apps/desktop/internal/golden'] },
  { pattern: /^apps\/desktop\/web\//, pkgs: ['amdl/apps/desktop/web/build', 'amdl/apps/desktop'] },
];

// Node test suites keyed by the path patterns that affect them.
const NODE_TEST_SUITES = [
  {
    name: 'issue-intake',
    triggers: [
      /^\.github\/scripts\/issue-intake\//,
      /^\.github\/workflows\/issue-intake\.yml$/,
      /^\.github\/workflows\/upstream-watch\.yml$/,
      /^\.github\/workflows\/do-not-merge.*\.yml$/,
      /^\.github\/ISSUE_TEMPLATE\//,
    ],
    glob: '.github/scripts/issue-intake/*.test.mjs',
    env: { AMDL_SANDBOX_BWRAP_TEST: '1' },
  },
  {
    name: 'github-scripts',
    triggers: [
      /^\.github\/scripts\/[^/]+\.(mjs|js|sh)$/,
      /^\.github\/workflows\//,
      /^deploy\/server\/Dockerfile/,
    ],
    glob: '.github/scripts/*.test.mjs',
  },
  {
    name: 'claude-hooks',
    triggers: [/^\.claude\//],
    glob: '.claude/hooks/*.test.mjs',
  },
  {
    name: 'desktop-config',
    triggers: [/^apps\/desktop\/mygo\.config\./],
    glob: 'apps/desktop/*.test.mjs',
  },
  {
    name: 'desktop-web-build',
    triggers: [/^apps\/desktop\/web\//],
    glob: 'apps/desktop/web/build/*.test.mjs',
  },
  {
    name: 'console-js',
    triggers: [/^apps\/console\//],
    glob: 'apps/console/jstest/*.test.mjs',
  },
  {
    name: 'site',
    triggers: [
      /^apps\/site\//, /^internal\/capability\//, /^docs\/assets\/desktop-[^/]+\.webp$/,
      /^README(?:\.zh-CN)?\.md$/, /^workers\/web\/profiles\/demo\.json$/,
    ],
    glob: 'apps/site/*.test.mjs',
  },
  {
    name: 'install',
    triggers: [/^deploy\/install\//],
    glob: 'deploy/install/*.test.mjs',
  },
  {
    name: 'packaging',
    triggers: [/^deploy\/packaging\//],
    glob: 'deploy/packaging/*.test.mjs',
  },
];

function toPosix(p) {
  return String(p || '').replaceAll('\\', '/').replace(/^\.\//, '').trim();
}

export function normalizeFiles(files) {
  return Array.from(new Set(files.map(toPosix).filter(Boolean))).sort();
}

// Parse concatenated JSON objects printed by `go list -json ./...`.
export function parseGoListJson(text) {
  const pkgs = [];
  let i = 0;
  const n = text.length;
  while (i < n) {
    while (i < n && text[i] !== '{') i++;
    if (i >= n) break;
    let depth = 0;
    let inStr = false;
    let esc = false;
    const start = i;
    for (; i < n; i++) {
      const ch = text[i];
      if (inStr) {
        if (esc) esc = false;
        else if (ch === '\\') esc = true;
        else if (ch === '"') inStr = false;
      } else if (ch === '"') {
        inStr = true;
      } else if (ch === '{') {
        depth++;
      } else if (ch === '}') {
        depth--;
        if (depth === 0) {
          pkgs.push(JSON.parse(text.slice(start, i + 1)));
          i++;
          break;
        }
      }
    }
  }
  return pkgs;
}

export function buildPackageGraph(goListEntries, rootDir = '') {
  const normalizedRoot = toPosix(rootDir).replace(/\/$/, '');
  const byImport = new Map();
  const byDir = new Map();

  for (const entry of goListEntries) {
    const importPath = entry.ImportPath;
    if (!importPath) continue;
    let relDir = '';
    if (importPath === MODULE_PATH) {
      relDir = '';
    } else if (importPath.startsWith(`${MODULE_PATH}/`)) {
      relDir = importPath.slice(MODULE_PATH.length + 1);
    } else if (entry.Dir && normalizedRoot) {
      const d = toPosix(entry.Dir);
      relDir = d.startsWith(`${normalizedRoot}/`) ? d.slice(normalizedRoot.length + 1) : '';
    }
    const deps = new Set([
      ...(entry.Imports || []),
      ...(entry.TestImports || []),
      ...(entry.XTestImports || []),
    ]);
    const hasTests = (entry.TestGoFiles?.length || 0) + (entry.XTestGoFiles?.length || 0) > 0;
    const info = { importPath, relDir, deps, hasTests };
    byImport.set(importPath, info);
    byDir.set(relDir, info);
  }

  const reverseDeps = new Map();
  for (const ip of byImport.keys()) reverseDeps.set(ip, new Set());
  for (const [ip, info] of byImport.entries()) {
    for (const dep of info.deps) {
      if (reverseDeps.has(dep)) reverseDeps.get(dep).add(ip);
    }
  }

  return { byImport, byDir, reverseDeps };
}

function importPathToRelSpec(importPath) {
  if (importPath === MODULE_PATH) return '.';
  if (importPath.startsWith(`${MODULE_PATH}/`)) return `./${importPath.slice(MODULE_PATH.length + 1)}`;
  return importPath;
}

function findOwningPackage(file, graph) {
  let dir = path.posix.dirname(file);
  while (true) {
    const key = dir === '.' ? '' : dir;
    if (graph.byDir.has(key)) return graph.byDir.get(key).importPath;
    if (!key) return null;
    const parent = path.posix.dirname(key);
    if (parent === key) return null;
    dir = parent;
  }
}

function computeReverseClosure(seeds, graph) {
  const seen = new Set(seeds);
  const queue = [...seeds];
  while (queue.length > 0) {
    const cur = queue.pop();
    for (const parent of graph.reverseDeps.get(cur) || []) {
      if (!seen.has(parent)) {
        seen.add(parent);
        queue.push(parent);
      }
    }
  }
  return seen;
}

function selectNodeSuites(files, resolveGlob) {
  const testFiles = new Set();
  const env = {};
  for (const f of files) {
    if (f.endsWith('.test.mjs')) testFiles.add(f);
  }
  for (const suite of NODE_TEST_SUITES) {
    if (files.some((f) => suite.triggers.some((re) => re.test(f)))) {
      for (const matched of resolveGlob(suite.glob)) testFiles.add(toPosix(matched));
      if (suite.env) Object.assign(env, suite.env);
    }
  }
  return { files: Array.from(testFiles).sort(), env };
}

function isWorkflowLintFile(f) {
  return /^\.github\/(workflows|actions)\//.test(f) || /^\.github\/actionlint\.ya?ml$/.test(f);
}

function isReleaseNotesLintFile(f) {
  return /^\.github\/release-notes\//.test(f) || /^\.github\/scripts\/(?:lint|render)-release-notes\.mjs$/.test(f);
}

// Pure planning function: returns an explicit verification plan for `files`.
export function planVerification(rawFiles, graph, opts = {}) {
  const files = normalizeFiles(rawFiles);
  const ciClass = classify(files);
  const windowsOS = Boolean(opts.forceFull || opts.unknownChanges || (files.length && ciClass.windows_os));
  const resolveGlob = opts.resolveGlob || ((pattern) => globSync(pattern));

  if (opts.forceFull) {
    return { mode: 'full', windowsOS, reason: '--all requested', files };
  }
  if (opts.unknownChanges) {
    return { mode: 'full', windowsOS, reason: 'changed files could not be determined', files };
  }
  if (files.length === 0) {
    return { mode: 'noop', windowsOS, reason: 'no changed files relative to base', files };
  }

  for (const f of files) {
    if (FULL_VERIFY_PATTERNS.some((re) => re.test(f))) {
      return { mode: 'full', windowsOS, reason: `global build/gate file changed: ${f}`, files };
    }
  }

  const nodeSelection = selectNodeSuites(files, resolveGlob);
  const lintWorkflows = files.some(isWorkflowLintFile);
  const lintShellFiles = files.filter((f) => f.endsWith('.sh'));
  const lintReleaseNotes = files.some(isReleaseNotesLintFile);

  // Pure light-only changes (docs, website, console, issue-intake, .claude).
  if (!ciClass.go) {
    const runRepocheck = files.some((f) =>
      f.endsWith('.md') ||
      f.startsWith('docs/') ||
      f.startsWith('apps/console/') ||
      f.startsWith('.github/') ||
      f === 'LICENSE',
    );
    const goTestPkgs = [];
    if (runRepocheck) goTestPkgs.push('./tools/repocheck');
    if (files.some((f) => f.startsWith('apps/console/'))) goTestPkgs.push('./apps/console/...');

    return {
      mode: 'light',
      windowsOS,
      reason: 'only light paths touched (docs/site/console/scripts)',
      files,
      fmtFiles: [],
      vetHostPkgs: [],
      vetCrossOS: false,
      vetWasm: false,
      mygoVet: false,
      i18nCheck: false,
      gpuVisual: false,
      lintPkgs: [],
      lintWorkflows,
      lintShellFiles,
      lintReleaseNotes,
      testRunPkgs: goTestPkgs,
      testCompileOnlyPkgs: [],
      nodeTestFiles: nodeSelection.files,
      nodeTestEnv: nodeSelection.env,
    };
  }

  // Go-affecting changes: resolve directly touched Go packages.
  const seedPkgs = new Set();
  const uiBehaviorSeeds = new Set();
  const unmappedGoAffecting = [];
  for (const f of files) {
    if (!classify([f]).go) continue; // light file alongside Go changes
    let mapped = false;
    for (const extra of EXTRA_PACKAGE_MAPPINGS) {
      if (extra.pattern.test(f)) {
        for (const p of extra.pkgs) {
          if (graph.byImport.has(p)) seedPkgs.add(p);
        }
        mapped = true;
      }
    }
    const owner = findOwningPackage(f, graph);
    if (owner) {
      seedPkgs.add(owner);
      if (isUiBehaviorInput(f)) uiBehaviorSeeds.add(owner);
      mapped = true;
    }
    if (!mapped) {
      unmappedGoAffecting.push(f);
    }
  }

  if (unmappedGoAffecting.length > 0 || seedPkgs.size === 0) {
    return {
      mode: 'full',
      windowsOS,
      reason: `unmapped non-light file(s): ${unmappedGoAffecting.join(', ') || 'none'}`,
      files,
    };
  }

  const affected = computeReverseClosure(seedPkgs, graph);
  const runHeavyUI = files.some((f) => isUiGpuStampFile(f));

  const affectedList = Array.from(affected).sort();
  const affectedSpecs = affectedList.map(importPathToRelSpec);
  const affectedBackendSpecs = affectedList
    .filter((ip) => ip.startsWith(`${MODULE_PATH}/internal/`) || ip === `${MODULE_PATH}/apps/amdl` || ip.startsWith(`${MODULE_PATH}/apps/amdl/`))
    .map(importPathToRelSpec);
  const affectedDesktopSpecs = affectedList
    .filter((ip) => ip === `${MODULE_PATH}/apps/desktop` || ip.startsWith(`${MODULE_PATH}/apps/desktop/`))
    .map(importPathToRelSpec);

  const testRunSet = new Set();
  const testCompileOnlySet = new Set();
  for (const ip of affectedList) {
    const info = graph.byImport.get(ip);
    if (!info?.hasTests) continue;
    if (HEAVY_UI_RENDER_PKGS.has(ip) && !runHeavyUI) {
      testCompileOnlySet.add(importPathToRelSpec(ip));
    } else {
      testRunSet.add(importPathToRelSpec(ip));
    }
  }
  if (graph.byImport.has(`${MODULE_PATH}/tools/repocheck`)) {
    testRunSet.add('./tools/repocheck');
  }

  // In mixed edits the path to UI must come from a business input itself.
  const runUiBehavior = testCompileOnlySet.has(DESKTOP_UI_PKG) &&
    computeReverseClosure(uiBehaviorSeeds, graph).has(DESKTOP_UI_IMPORT);
  if (runUiBehavior) testCompileOnlySet.delete(DESKTOP_UI_PKG);
  const uiScope = runUiBehavior ? 'CPU UI behavior, compile-only golden' :
    `${runHeavyUI ? 'including' : 'compile-only'} heavy UI render tests`;

  const fmtFiles = files.filter((f) => f.endsWith('.go'));
  const touchesDesktop = affectedDesktopSpecs.length > 0;
  const touchesBackend = affectedBackendSpecs.length > 0;

  return {
    mode: 'scoped',
    windowsOS,
    reason: `scoped to ${seedPkgs.size} touched package(s) -> ${affectedList.length} affected (${uiScope})`,
    files,
    touchedPkgs: Array.from(seedPkgs).map(importPathToRelSpec).sort(),
    fmtFiles,
    vetHostPkgs: affectedSpecs,
    vetCrossOS: touchesBackend,
    vetWasm: touchesDesktop,
    mygoVet: touchesDesktop,
    i18nCheck: touchesDesktop,
    gpuVisual: runHeavyUI,
    lintPkgs: affectedSpecs,
    lintWorkflows,
    lintShellFiles,
    lintReleaseNotes,
    testRunPkgs: Array.from(testRunSet).sort(),
    uiBehaviorTests: runUiBehavior ? UI_BEHAVIOR_TESTS : [],
    testCompileOnlyPkgs: Array.from(testCompileOnlySet).sort(),
    nodeTestFiles: nodeSelection.files,
    nodeTestEnv: nodeSelection.env,
  };
}

function gitLines(args) {
  const out = execFileSync('git', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
  return out.split('\n').map((s) => s.trim()).filter(Boolean);
}

function resolveDefaultBase() {
  for (const ref of ['origin/main', 'main', 'HEAD~1']) {
    try {
      execFileSync('git', ['rev-parse', '--verify', '--quiet', ref], { stdio: 'ignore' });
      return ref;
    } catch {
      // try next candidate
    }
  }
  return null;
}

function collectChangedFiles(baseRef) {
  const base = baseRef || resolveDefaultBase();
  if (!base) return { unknown: true, base: null, files: [] };
  try {
    const committed = gitLines(['diff', '--name-only', `${base}...HEAD`]);
    const unstaged = gitLines(['diff', '--name-only']);
    const staged = gitLines(['diff', '--name-only', '--cached']);
    const untracked = gitLines(['ls-files', '--others', '--exclude-standard']);
    return { unknown: false, base, untracked, files: normalizeFiles([...committed, ...unstaged, ...staged, ...untracked]) };
  } catch {
    return { unknown: true, base, files: [] };
  }
}

// A local hint, not a lint rule. Prefer silence for mixed virtual-clock files.
export function needsWaitExample(source, additions = source) {
  return !/"testing\/synctest"/.test(source) && /^[ \t]*time\.Sleep\s*\(/m.test(additions);
}

function suggestWaitExample({ base, files, untracked }) {
  try {
    for (const file of files) {
      if (!file.endsWith('_test.go') || !lstatSync(file, { throwIfNoEntry: false })?.isFile()) continue;
      const source = readFileSync(file, 'utf8');
      if (!needsWaitExample(source)) continue;
      if (!untracked.includes(file)) {
        const added = gitLines(['diff', '--merge-base', base, '--no-color', '--no-ext-diff', '-U0', '--', file])
          .filter(line => line.startsWith('+')).map(line => line.slice(1)).join('\n');
        if (!needsWaitExample(source, added)) continue;
      }
      console.warn(`Tip: new time.Sleep in ${file}. Waiting for state? See CONTRIBUTING.md#test-examples (channels, virtual time, testwait.Until).`);
      return;
    }
  } catch (err) {
    console.warn(`Test example hint unavailable: ${err.message}`);
  }
}

function loadRepoGraph() {
  const rootDir = execFileSync('git', ['rev-parse', '--show-toplevel'], { encoding: 'utf8' }).trim();
  const out = execFileSync(GO_BIN, ['list', '-json', './...'], { encoding: 'utf8', maxBuffer: 32 * 1024 * 1024 });
  return buildPackageGraph(parseGoListJson(out), rootDir);
}

function runCommand(label, cmd, args, { cwd, env, capture = false } = {}) {
  const t0 = performance.now();
  return new Promise((resolve) => {
    const child = spawn(cmd, args, {
      cwd,
      env: env ? { ...process.env, ...env } : process.env,
      stdio: capture ? ['ignore', 'pipe', 'pipe'] : 'inherit',
    });
    let output = '';
    if (capture) {
      child.stdout.on('data', (d) => { output += d.toString(); });
      child.stderr.on('data', (d) => { output += d.toString(); });
    }
    child.on('error', (err) => {
      resolve({ label, code: 1, ms: performance.now() - t0, output: `${output}\n${err.message}`.trim() });
    });
    child.on('close', (code) => {
      resolve({ label, code: code ?? 1, ms: performance.now() - t0, output });
    });
  });
}

export async function runPlan(plan, opts = {}) {
  try {
    return await executePlan(plan, opts);
  } finally {
    if (plan.windowsOS) {
      const write = opts.writeErr || ((s) => process.stderr.write(s));
      write(styleText('red', 'verify-changed did not run native Windows tests. ', { stream: process.stderr }) +
        'Run node .github/scripts/windows-tests.mjs on Windows before sign-off.\n');
    }
  }
}

async function executePlan(plan, {
  baseRef,
  runCmd = runCommand,
  verifyGpu = verifyGPU,
  env = process.env,
  writeOut = (s) => process.stdout.write(s),
  writeErr = (s) => process.stderr.write(s),
} = {}) {
  const start = performance.now();
  console.log(`verify-changed: mode=${plan.mode} (${plan.reason})`);

  if (plan.mode === 'noop') return 0;
  if (plan.mode === 'full') {
    const makeArgs = baseRef ? ['verify', `VERIFY_BASE=${baseRef}`] : ['verify'];
    const res = await runCmd('make verify', 'make', makeArgs);
    return res.code;
  }

  let failed = false;

  // 1. Format check on existing touched .go files.
  const existingGo = plan.fmtFiles.filter((f) => existsSync(f));
  if (existingGo.length > 0) {
    const r = await runCommand('fmt-check', 'gofmt', ['-l', ...existingGo], { capture: true });
    if (r.code !== 0 || r.output.trim().length > 0) {
      console.error('These files are not gofmt-formatted; run make fmt:');
      console.error(r.output.trim());
      return 1;
    }
    console.log(`  ok fmt-check (${existingGo.length} files, ${(r.ms / 1000).toFixed(2)}s)`);
  }

  // 2. Parallel vet + i18n-check.
  // Cross-OS and js/wasm vets keep the wildcard trees (`./internal/...`,
  // `./apps/desktop/...`) so packages excluded by build constraints under a
  // foreign GOOS/GOARCH are skipped cleanly by `go vet`.
  const vetJobs = [];
  if (plan.vetHostPkgs.length > 0) {
    vetJobs.push(runCommand('vet:host', GO_BIN, ['vet', ...GO_BUILD_FLAGS, ...plan.vetHostPkgs], { capture: true }));
  }
  if (plan.vetCrossOS) {
    vetJobs.push(runCommand('vet:windows', GO_BIN, ['vet', ...GO_BUILD_FLAGS, './internal/...', './apps/amdl/...'], { env: { GOOS: 'windows' }, capture: true }));
    vetJobs.push(runCommand('vet:darwin', GO_BIN, ['vet', ...GO_BUILD_FLAGS, './internal/...', './apps/amdl/...'], { env: { GOOS: 'darwin' }, capture: true }));
  }
  if (plan.vetWasm) {
    vetJobs.push(runCommand('vet:wasm', GO_BIN, ['vet', ...GO_BUILD_FLAGS, './apps/desktop/...'], { env: { GOOS: 'js', GOARCH: 'wasm' }, capture: true }));
  }
  if (plan.mygoVet) {
    vetJobs.push(runCommand('vet:mygo', GO_BIN, ['tool', 'mygo', 'vet', './apps/desktop'], { capture: true }));
  }
  if (plan.i18nCheck) {
    vetJobs.push(runCommand('i18n-check', GO_BIN, ['tool', 'mygo', 'i18n', 'check'], { cwd: 'apps/desktop', capture: true }));
  }
  if (vetJobs.length > 0) {
    const results = await Promise.all(vetJobs);
    for (const r of results) {
      if (r.code !== 0) {
        failed = true;
        console.error(`FAIL ${r.label} (${(r.ms / 1000).toFixed(2)}s):`);
        if (r.output.trim()) console.error(r.output.trim());
      } else {
        console.log(`  ok ${r.label} (${(r.ms / 1000).toFixed(2)}s)`);
      }
    }
    if (failed) return 1;
  }

  // 3. Scoped staticcheck.
  if (plan.lintPkgs.length > 0) {
    const r = await runCommand('lint', GO_BIN, ['run', `honnef.co/go/tools/cmd/staticcheck@${STATICCHECK_VERSION}`, ...plan.lintPkgs], { capture: true });
    if (r.code !== 0) {
      console.error(`FAIL lint (${(r.ms / 1000).toFixed(2)}s):`);
      if (r.output.trim()) console.error(r.output.trim());
      return 1;
    }
    console.log(`  ok lint (${plan.lintPkgs.length} pkgs, ${(r.ms / 1000).toFixed(2)}s)`);
  }

  // 4. Scoped Go tests (+ compile-only check on skipped heavy UI render tests).
  if (plan.testRunPkgs.length > 0) {
    const testStart = performance.now();
    const splitUi = (env.TEST_UI_SPLIT ?? '1') !== '0';
    const invocations = planGoTestInvocations(plan.testRunPkgs, {
      goBin: GO_BIN,
      buildFlags: GO_BUILD_FLAGS,
      splitUi,
    });
    if (invocations.length === 1) {
      const [inv] = invocations;
      const r = await runCmd(inv.label, inv.cmd, inv.args);
      if (r.code !== 0) return r.code;
      console.log(`  ok go test (${plan.testRunPkgs.length} pkgs, ${(r.ms / 1000).toFixed(2)}s)`);
    } else {
      const results = await Promise.all(
        invocations.map((inv) => runCmd(inv.label, inv.cmd, inv.args, { capture: inv.capture })),
      );
      let firstFailureCode = 0;
      for (const r of results) {
        if (r.output && r.output.trim()) {
          const text = r.output.endsWith('\n') ? r.output : `${r.output}\n`;
          writeOut(text);
        } else if (r.code !== 0) {
          writeErr(`FAIL ${r.label} (exit ${r.code})\n`);
        }
        if (r.code !== 0 && firstFailureCode === 0) {
          firstFailureCode = r.code;
        }
      }
      if (firstFailureCode !== 0) return firstFailureCode;
      const wallMs = performance.now() - testStart;
      console.log(`  ok go test (${plan.testRunPkgs.length} pkgs, ${DESKTOP_UI_TEST_SHARDS.length} UI shards, ${(wallMs / 1000).toFixed(2)}s)`);
    }
  }
  if (plan.uiBehaviorTests?.length) {
    const r = await runCmd('go test (UI behavior)', GO_BIN, [
      'test', ...GO_BUILD_FLAGS, '-count=1', '-json', '-run', `^(${plan.uiBehaviorTests.join('|')})$`, DESKTOP_UI_PKG,
    ], { capture: true });
    const { problems } = checkGoTests(r.output, { [DESKTOP_UI_IMPORT]: plan.uiBehaviorTests });
    if (r.code !== 0 || problems.length) {
      writeErr(`FAIL go test (UI behavior, exit ${r.code}) ${problems.join(', ')}\n${r.output}\n`);
      return r.code || 1;
    }
    console.log(`  ok go test UI behavior (${plan.uiBehaviorTests.length} tests, ${(r.ms / 1000).toFixed(2)}s)`);
  }
  if (plan.testCompileOnlyPkgs.length > 0) {
    const r = await runCmd('go test (compile-only)', GO_BIN, ['test', ...GO_BUILD_FLAGS, '-run', '^$', ...plan.testCompileOnlyPkgs], { capture: true });
    if (r.code !== 0) {
      console.error(`FAIL go test compile-only (${(r.ms / 1000).toFixed(2)}s):`);
      if (r.output.trim()) console.error(r.output.trim());
      return 1;
    }
    console.log(`  ok go test compile-only (${plan.testCompileOnlyPkgs.join(' ')}, ${(r.ms / 1000).toFixed(2)}s)`);
  }

  let gpuNote = '';
  if (plan.gpuVisual) {
    const onIncomplete = (status) => {
      gpuNote = status === 'unstamped'
        ? ' (GPU verification unstamped)'
        : ` (GPU ${status}, unstamped)`;
    };
    if (await verifyGpu(false, { ...(baseRef && { baseRef }), onIncomplete })) return 1;
  }

  // 6. Relevant Node tests.
  const existingNode = plan.nodeTestFiles.filter((f) => existsSync(f));
  if (existingNode.length > 0) {
    const r = await runCommand('node-test', 'node', ['--test', ...existingNode], { env: plan.nodeTestEnv });
    if (r.code !== 0) return r.code;
    console.log(`  ok node-test (${existingNode.length} files, ${(r.ms / 1000).toFixed(2)}s)`);
  }

  // 7. Workflow and shell linting.
  const existingShell = (plan.lintShellFiles || []).filter((f) => existsSync(f));
  if (plan.lintWorkflows || existingShell.length > 0) {
    const scCheck = await runCommand('shellcheck-check', 'sh', ['-c', 'command -v shellcheck >/dev/null 2>&1'], { capture: true });
    if (scCheck.code !== 0) {
      console.error('verify-changed: shellcheck is not installed; install shellcheck (e.g. brew install shellcheck or apt-get install shellcheck)');
      return 1;
    }
  }
  if (plan.lintWorkflows) {
    const r = await runCommand('lint-workflows', GO_BIN, ['run', `github.com/rhysd/actionlint/cmd/actionlint@${ACTIONLINT_VERSION}`], { capture: true });
    if (r.code !== 0) {
      console.error(`FAIL lint-workflows (${(r.ms / 1000).toFixed(2)}s):`);
      if (r.output.trim()) console.error(r.output.trim());
      return 1;
    }
    console.log(`  ok lint-workflows (${(r.ms / 1000).toFixed(2)}s)`);
  }
  if (existingShell.length > 0) {
    const r = await runCommand('lint-shell', 'shellcheck', ['--severity=style', ...existingShell], { capture: true });
    if (r.code !== 0) {
      console.error(`FAIL lint-shell (${(r.ms / 1000).toFixed(2)}s):`);
      if (r.output.trim()) console.error(r.output.trim());
      return 1;
    }
    console.log(`  ok lint-shell (${existingShell.length} files, ${(r.ms / 1000).toFixed(2)}s)`);
  }
  if (plan.lintReleaseNotes) {
    const r = await runCommand('lint-release-notes', 'node', ['.github/scripts/lint-release-notes.mjs'], { capture: true });
    if (r.code !== 0) {
      console.error(`FAIL lint-release-notes (${(r.ms / 1000).toFixed(2)}s):`);
      if (r.output.trim()) console.error(r.output.trim());
      return 1;
    }
    console.log(`  ok lint-release-notes (${(r.ms / 1000).toFixed(2)}s)`);
  }

  console.log(`verify-changed: passed in ${((performance.now() - start) / 1000).toFixed(2)}s${gpuNote}`);
  return 0;
}

export function buildGpuVisualDiffArgs(diffScript, {
  baseRef = null,
  minDiffCoverage = DEFAULT_GPU_DIFF_MIN_COVERAGE,
  minDiffStmts = DEFAULT_GPU_DIFF_MIN_STMTS,
  strictDesktop = true,
  allowDesktopDiff = [],
  outDir = null,
} = {}) {
  const diffArgs = [diffScript, '--scenes', 'desktop'];
  if (baseRef) {
    diffArgs.push('--base', baseRef);
    if (strictDesktop) diffArgs.push('--strict-desktop');
    if (Array.isArray(allowDesktopDiff) && allowDesktopDiff.length > 0) {
      diffArgs.push('--ignore', allowDesktopDiff.join(','));
    }
    if (minDiffCoverage !== 0 && !isValidMinDiffCoverage(minDiffCoverage)) {
      throw new Error(`Invalid minDiffCoverage=${JSON.stringify(minDiffCoverage)}; expected 0 or a finite number in [1, 100]`);
    }
    if (minDiffCoverage > 0) {
      diffArgs.push('--min-diff-coverage', String(minDiffCoverage));
      if (Number.isFinite(minDiffStmts) && minDiffStmts > 0) {
        diffArgs.push('--min-diff-stmts', String(minDiffStmts));
      }
    }
  } else {
    diffArgs.push('--self-only');
  }
  if (outDir) diffArgs.push('--out', outDir);
  return diffArgs;
}

export function parseGpuVisualDiffSummary(output) {
  const text = String(output || '');
  const lines = text.split(/\r?\n/);
  const modeMatches = [];
  const timingLines = [];
  const sceneLines = [];
  for (const rawLine of lines) {
    const trimmed = rawLine.trim();
    const m = /^gpu-visual-diff \(([^)]+)\)/.exec(trimmed);
    if (m) modeMatches.push(m[1].trim());
    if (trimmed.includes('Timings:') || trimmed.includes('GPU render:')) timingLines.push(trimmed);
    if (/^Scenes:\s*/.test(trimmed)) sceneLines.push(trimmed);
  }
  const mode = modeMatches.at(-1) || '';
  const timings = timingLines.at(-1) || '';
  const scenes = sceneLines.at(-1) || '';
  const countsMatch = /^Scenes:\s*total=(\d+)\s*\(PASS=(\d+),\s*NEW=(\d+),\s*IGNORED=(\d+),\s*CHANGED=(\d+),\s*FAIL=(\d+)\)$/.exec(scenes);
  const counts = countsMatch
    ? {
        total: Number(countsMatch[1]),
        pass: Number(countsMatch[2]),
        new: Number(countsMatch[3]),
        ignored: Number(countsMatch[4]),
        changed: Number(countsMatch[5]),
        fail: Number(countsMatch[6]),
      }
    : null;
  const warnings = lines.filter((l) => l.trim().startsWith('warn:')).map((l) => l.trim());
  const changed = lines.filter((l) => l.trim().startsWith('[CHANGED]')).map((l) => l.trim());
  const ambiguous = modeMatches.length !== 1 || sceneLines.length !== 1;
  const degraded =
    modeMatches.some((m) => m !== 'base-vs-head') ||
    (Boolean(mode) && mode !== 'base-vs-head') ||
    /degraded to Head-only/i.test(text) ||
    /failed to compile with current GPU probe/i.test(text);
  const summary = [
    timings.replace(/^Timings:\s*/, ''),
    scenes.replace(/^Scenes:\s*/, ''),
  ].filter(Boolean).join(' | ');
  return { summary, timings, scenes, warnings, changed, mode, counts, degraded, ambiguous };
}

function isValidDiffCounts(c) {
  if (!c || typeof c !== 'object') return false;
  for (const k of ['total', 'pass', 'new', 'ignored', 'changed', 'fail']) {
    if (!Number.isInteger(c[k]) || c[k] < 0) return false;
  }
  return c.total > 0 && c.total === c.pass + c.new + c.ignored + c.changed + c.fail;
}

// Count the actual captures rather than accepting a summary of a subset.
// Only the release gate needs the complete desktop matrix. A developer can
// still compare a single scene with gpu-visual-diff --scenes.
function checkDesktopCaptures(outDir, doc, allow) {
  const read = (side) => {
    const manifest = JSON.parse(readFileSync(path.join(outDir, side, 'manifest.json'), 'utf8'));
    const checked = validateManifestStructure(manifest, { side });
    if (!checked.valid) throw new Error(checked.issues[0].message);
    return checked.byId;
  };
  const head = read('head');
  const base = read('base');
  const missingKinds = new Set(DESKTOP_SCENE_KINDS);
  const allowed = new Set(allow);
  if (head.size !== doc.scenes.length) throw new Error('summary omits captured scenes');
  for (const id of base.keys()) {
    if (!head.has(id)) throw new Error(`missing base scene ${id}`);
  }
  for (const row of doc.scenes) {
    const scene = head.get(row.id);
    if (!scene || scene.group !== 'desktop' || scene.kind !== row.kind ||
        (scene.parityPeer || '') !== (row.selfParity?.peer || '') ||
        (row.status === 'NEW') !== !base.has(row.id)) {
      throw new Error(`summary does not describe captured scene ${row.id}`);
    }
    if (row.status === 'IGNORED' && !matchSceneIgnore(scene, allowed, new Set(), { strictDesktop: true })) {
      throw new Error(`no matching exception for ${row.id}`);
    }
    missingKinds.delete(scene.kind);
  }
  if (missingKinds.size) throw new Error(`missing desktop coverage: ${[...missingKinds].join(', ')}`);
}

// Re-evaluate the requested policy from counts. A missing profile and a
// rounded percentage must never stand in for measured coverage.
function checkDiffCoverage(doc, minDiffCoverage) {
  const { totalStmts, coveredStmts, changedLines } = doc.coverage || {};
  const { executableTouched, coveredTouched, pct } = changedLines || {};
  if (![totalStmts, coveredStmts, executableTouched, coveredTouched].every(Number.isSafeInteger) ||
      totalStmts < 1 || coveredStmts < 0 || coveredStmts > totalStmts ||
      executableTouched < 0 || executableTouched > totalStmts ||
      coveredTouched < 0 || coveredTouched > coveredStmts || coveredTouched > executableTouched ||
      executableTouched - coveredTouched > totalStmts - coveredStmts ||
      pct !== coveragePct(coveredTouched, executableTouched) || doc.diffCovGate?.failed !== false) {
    return 'missing or inconsistent GPU coverage counters';
  }
  return evaluateDiffCoverageGate(changedLines, { minDiffCoverage, minDiffStmts: DEFAULT_GPU_DIFF_MIN_STMTS }).reason;
}

export function parseGpuVisualDiffReceipt(output, outDir = null, {
  requireReceipt = false,
  expectedBaseRef = null,
  expectedBaseSha = null,
  expectedFonts = null,
  expectedScenesFilter = 'desktop',
  minDiffCoverage = null,
  allowDesktopDiff = [],
} = {}) {
  const stdoutParsed = parseGpuVisualDiffSummary(output);
  const fail = (reason, parsed = stdoutParsed) => ({ ok: false, parsed, reason });
  const summaryPath = outDir ? path.join(outDir, 'summary.json') : null;
  const hasReceiptFile = Boolean(summaryPath && existsSync(summaryPath));
  if (requireReceipt && !hasReceiptFile) return fail('missing gpu-visual-diff summary.json receipt');

  let { mode, counts, degraded, summary: summaryText, warnings, changed } = stdoutParsed;
  if (hasReceiptFile) {
    let doc;
    try { doc = JSON.parse(readFileSync(summaryPath, 'utf8')); } catch (err) { return fail(`invalid summary.json: ${err.message}`); }
    if (!doc || typeof doc !== 'object') return fail('summary.json is not an object');
    mode = typeof doc.mode === 'string' ? doc.mode.trim() : '';
    counts = doc.counts;
    degraded = Boolean(doc.baseFallback) || (Boolean(mode) && mode !== 'base-vs-head');
    if (!['base-vs-head', 'self-only', 'self-only-fallback'].includes(mode)) return fail('invalid summary.json mode');
    if (expectedScenesFilter && doc.scenesFilter !== expectedScenesFilter) return fail(`unexpected scenesFilter "${doc.scenesFilter}"`);
    if (expectedBaseRef && doc.strictMode !== true) return fail('summary.json missing strictMode=true');
    if (doc.diffCovGate?.failed) return fail(`diff coverage gate failed: ${doc.diffCovGate.reason || 'unknown'}`);
    if (minDiffCoverage > 0 && (expectedBaseRef || mode !== 'self-only')) {
      const reason = checkDiffCoverage(doc, minDiffCoverage);
      if (reason) return fail(reason);
    }
    if (doc.ignoreBypassError) return fail(`strict-desktop ignore bypass: ${doc.ignoreBypassError}`);
    if (Array.isArray(doc.manifestIssues) && doc.manifestIssues.length > 0) return fail(`manifest integrity failure (${doc.manifestIssues.length} issue(s))`);
    for (const key of ['renderer', 'headRenderer', 'baseRenderer']) {
      if (doc[key] != null && !isHardwareRenderer(doc[key])) return fail(`non-hardware ${key}: ${doc[key]}`);
    }
    if (!isValidDiffCounts(counts) || !Array.isArray(doc.scenes) || doc.scenes.length !== counts.total) {
      return fail('summary.json counts or scenes missing/inconsistent');
    }
    const seen = new Set();
    const tallied = { pass: 0, new: 0, ignored: 0, changed: 0, fail: 0 };
    const statusMap = { PASS: 'pass', NEW: 'new', IGNORED: 'ignored', CHANGED: 'changed', FAIL: 'fail' };
    for (const sc of doc.scenes) {
      const k = statusMap[sc?.status];
      if (!sc || typeof sc.id !== 'string' || !sc.id.trim() || seen.has(sc.id) || !k) return fail(`invalid/duplicate scene entry: ${sc?.id || ''}`);
      seen.add(sc.id);
      if (expectedScenesFilter === 'desktop' && sc.group !== 'desktop') return fail(`non-desktop scene in desktop run: ${sc.id}`);
      if (sc.renderer != null && !isHardwareRenderer(sc.renderer)) return fail(`non-hardware scene renderer for ${sc.id}: ${sc.renderer}`);
      if ((Array.isArray(sc.issues) && sc.issues.length > 0) || sc.selfParity?.failed) return fail(`scene ${sc.id} has invariant or self-parity failure`);
      tallied[k]++;
    }
    for (const k of ['pass', 'new', 'ignored', 'changed', 'fail']) {
      if (tallied[k] !== counts[k]) return fail(`summary.json ${k} count mismatch (${tallied[k]} vs ${counts[k]})`);
    }
    if (mode === 'base-vs-head' && expectedScenesFilter === 'desktop') {
      try { checkDesktopCaptures(outDir, doc, allowDesktopDiff); }
      catch (err) { return fail(`invalid desktop capture: ${err.message}`); }
    }
    if (mode === 'base-vs-head' && expectedBaseRef) {
      if (expectedBaseSha && doc.baseSha !== expectedBaseSha) return fail('base SHA differs from verification snapshot');
      if (expectedFonts && doc.fonts?.fingerprint !== expectedFonts) return fail('fonts differ from verification snapshot');
      const baseLabel = typeof doc.baseLabel === 'string' ? doc.baseLabel.trim() : '';
      if (!baseLabel || (baseLabel !== expectedBaseRef && !baseLabel.startsWith(`${expectedBaseRef} (`))) {
        return fail(`summary.json baseLabel "${baseLabel}" does not match "${expectedBaseRef}"`);
      }
    }
    const scenesSummary = `total=${counts.total} (PASS=${counts.pass}, NEW=${counts.new}, IGNORED=${counts.ignored}, CHANGED=${counts.changed}, FAIL=${counts.fail})`;
    summaryText = stdoutParsed.ambiguous
      ? scenesSummary
      : [stdoutParsed.timings.replace(/^Timings:\s*/, ''), scenesSummary].filter(Boolean).join(' | ');
    changed = doc.scenes.filter((sc) => sc.status === 'CHANGED').map((sc) => `[CHANGED] ${sc.id} (${sc.group})`);
    if (warnings.length === 0 && Array.isArray(doc.unusedIgnores) && doc.unusedIgnores.length > 0) {
      warnings = [`warn: unused --ignore pattern(s) matched 0 scenes: ${doc.unusedIgnores.join(', ')}`];
    }
  } else {
    if (stdoutParsed.ambiguous) return fail('ambiguous or duplicate gpu-visual-diff summary lines');
    if (!isValidDiffCounts(counts)) return fail(stdoutParsed.scenes || 'missing summary');
    if (changed.length > 0) return fail(`${changed.length} unexpected changed scene(s)`);
  }

  const parsed = { ...stdoutParsed, mode, counts, degraded, summary: summaryText, warnings, changed };
  if (counts.total < DESKTOP_SCENE_KINDS.length && expectedScenesFilter === 'desktop') return fail('incomplete desktop scene set', parsed);
  if (counts.fail !== 0) return fail(`${counts.fail} scene(s) failed`, parsed);
  if (counts.changed !== 0) return fail(`${counts.changed} unexpected changed scene(s)`, parsed);
  if (counts.ignored > 0 && allowDesktopDiff.length === 0) return fail(`${counts.ignored} ignored scene(s) without AMDL_GPU_DIFF_ALLOW`, parsed);
  if (mode === 'base-vs-head' && !degraded && counts.pass <= 0) {
    return fail(`no unignored base-vs-head scene passed (PASS=0, NEW=${counts.new}, IGNORED=${counts.ignored})`, parsed);
  }
  return { ok: true, parsed, reason: null };
}

// A full local verify and a scoped visual edit use the same strict hardware
// GPU gate (no silent CPU fallback or silent skip). Cloud CI explicitly sets
// AMDL_SKIP_GPU_TESTS=1; local runs fail loudly when no hardware GPU is found.
// Automatic `--gpu-auto` runs may reuse a verified complete hardware-GPU pass
// on the exact same inputs/baseline/GPU/driver/tool environment; explicit
// `--gpu` (`make verify-gpu`) always runs every hardware check in full.
export async function runVerifyGpu(required, opts = {}) {
  const cwd = opts.cwd || process.cwd();
  const env = opts.env || process.env;
  const rawGoBin = opts.goBin || env.GO || GO_BIN;
  const goBin = rawGoBin.includes('/') || (process.platform === 'win32' && rawGoBin.includes('\\'))
    ? path.resolve(cwd, rawGoBin)
    : rawGoBin;
  const goBuildFlags = opts.goBuildFlags || (env.GO_BUILD_FLAGS ?? '-trimpath').trim().split(/\s+/).filter(Boolean);
  const stepEnv = { ...env, GO: goBin, GO_BUILD_FLAGS: goBuildFlags.join(' ') };
  const log = opts.log || console.log;
  const logError = opts.error || console.error;
  const runCmd = opts.runCmd || ((label, cmd, args, cmdOpts = {}) => runCommand(label, cmd, args, { cwd, env: stepEnv, ...cmdOpts }));
  const checkLocalGpuEnv = opts.hasLocalGpuEnv || (() => hasLocalGPUEnv(cwd, env));

  if (!required && (env.AMDL_SKIP_GPU_TESTS === '1' || env.AMDL_SKIP_GPU_BANDING === '1')) {
    const skipVar = env.AMDL_SKIP_GPU_TESTS === '1' ? 'AMDL_SKIP_GPU_TESTS=1' : 'AMDL_SKIP_GPU_BANDING=1';
    log(`  skip verify-gpu (explicitly skipped via ${skipVar})`);
    opts.onIncomplete?.('skipped');
    return 0;
  }

  const cacheDir = opts.cacheDir !== undefined ? opts.cacheDir : resolveVerifyGpuCacheDir(cwd, env);
  const preUiFp = computeWorkingTreeUiGpuFingerprint(cwd);
  const revokePreUiPass = () => {
    if (preUiFp) {
      removeUiGpuVerificationStamp(preUiFp, cwd);
      if (cacheDir) invalidateVerifiedGpuCacheByUiFingerprint(cacheDir, preUiFp);
    }
  };
  if (required) revokePreUiPass();

  let allowDesktopDiff = [];
  let minDiffCoverage;
  let coverageDegraded = false;
  try {
    allowDesktopDiff = parseGpuDiffAllowList(env.AMDL_GPU_DIFF_ALLOW || '');
    const parsedCov = parseGpuDiffMinCoverage(env.AMDL_GPU_DIFF_MIN_COV, { allowZero: !required });
    minDiffCoverage = parsedCov.value;
    coverageDegraded = parsedCov.degraded;
  } catch (err) {
    revokePreUiPass();
    logError(`FAIL verify-gpu: ${err.message}`);
    return 1;
  }
  const canonicalAllowDesktopDiff = canonicalizeGpuDiffAllowList(allowDesktopDiff);

  const canRun = checkLocalGpuEnv();
  if (!canRun.ok) {
    if (!required) revokePreUiPass();
    logError(`FAIL verify-gpu: hardware GPU required (${canRun.reason})`);
    return 1;
  }

  const baseRef = opts.baseRef !== undefined ? opts.baseRef : resolveDefaultBaseRef(cwd);
  const snapshotBaseOpts = { cwd, goBin, goBuildFlags, env, baseRef, ...(opts.snapshotOpts || {}) };
  const preSnap = await computeVerifyGpuSnapshot(snapshotBaseOpts);

  const invalidatePriorPass = () => {
    if (preSnap.ok && cacheDir) invalidateVerifiedGpuCacheEntry(cacheDir, preSnap.key);
    if (preUiFp) {
      removeUiGpuVerificationStamp(preUiFp, cwd);
      if (required && cacheDir) invalidateVerifiedGpuCacheByUiFingerprint(cacheDir, preUiFp);
    }
  };

  if (required && !preSnap.ok) {
    invalidatePriorPass();
    logError(`FAIL verify-gpu: unable to snapshot verification inputs (${preSnap.reason || 'snapshot unavailable'})`);
    return 1;
  }

  if (!required && !coverageDegraded && preSnap.ok && cacheDir) {
    const stamps = readUiGpuVerificationStamps(cwd);
    const cached = readVerifiedGpuCacheEntry(cacheDir, preSnap, { stamps });
    if (cached) {
      log(
        `  ok verify-gpu (cache hit: reused verified hardware GPU pass on ${cached.gpu}, key=${preSnap.key.slice(0, 12)}, base=${preSnap.baseRef}@${preSnap.baseSha.slice(0, 8)}, verified=${cached.verifiedAt})`,
      );
      for (const w of cached.diffWarnings || []) log(`  ${w}`);
      return 0;
    }
  } else if (required && preSnap.ok && cacheDir) {
    invalidateVerifiedGpuCacheEntry(cacheDir, preSnap.key);
  }

  if (!required && preUiFp) {
    removeUiGpuVerificationStamp(preUiFp, cwd);
    if (coverageDegraded && cacheDir) invalidateVerifiedGpuCacheByUiFingerprint(cacheDir, preUiFp);
  }

  const motion = await runCmd('gpu-motion', goBin, [
    'test', ...goBuildFlags, '-count=1', '-json', '-run', '^TestGPUMotion$', './apps/desktop/internal/app',
  ], { capture: true });
  let passed = false;
  let motionSkipped = false;
  let motionFailed = false;
  let gpuRenderer = '';
  let nonHardwareRenderer = false;
  for (const rawLine of motion.output.split('\n')) {
    const line = rawLine.trim();
    if (!line.startsWith('{')) continue;
    let event;
    try { event = JSON.parse(line); } catch { continue; }
    if (event.Action === 'pass' && event.Test === 'TestGPUMotion') passed = true;
    else if (event.Action === 'skip') motionSkipped = true;
    else if (event.Action === 'fail') motionFailed = true;
    else if (event.Action === 'output' && typeof event.Output === 'string') {
      const m = /gpu-renderer:\s*(.+)/.exec(event.Output);
      if (m) {
        gpuRenderer = m[1].trim();
        if (!isHardwareRenderer(gpuRenderer)) nonHardwareRenderer = true;
      }
    }
  }
  if (motion.code !== 0 || !passed || motionSkipped || motionFailed || nonHardwareRenderer || !isHardwareRenderer(gpuRenderer)) {
    invalidatePriorPass();
    logError('FAIL gpu-motion: expected TestGPUMotion to run and pass on a hardware GPU');
    logError(motion.output.trim());
    return 1;
  }
  log(`  ok gpu-motion (8 transitions on ${gpuRenderer}, ${(motion.ms / 1000).toFixed(2)}s)`);

  const outDir = mkdtempSync(path.join(os.tmpdir(), 'amdl-gpu-banding-'));
  const r = await runCmd('gpu-banding', 'bash', [
    'scripts/ui-preview.sh', '--demo', '--data', path.join(outDir, 'data'),
    '--scenes', 'banding', '--frames', '1', '--trigger', '0', '--scale', '2',
    '--renderer', 'auto', '--no-player', '--lint', '--out', outDir,
  ], { capture: true });
  const bandingCheck = parseGpuBandingResult(r.output, outDir, { requireArtifacts: true });
  if (r.code !== 0 || !bandingCheck.ok) {
    invalidatePriorPass();
    logError(`FAIL gpu-banding (${bandingCheck.reason || `exit ${r.code}`}) — artifacts kept at ${outDir}`);
    if (r.output.trim()) logError(r.output.trim());
    return 1;
  }
  rmSync(outDir, { recursive: true, force: true });
  log(`  ok gpu-banding (${bandingCheck.scenesCount} GPU scenes @2x, ${(r.ms / 1000).toFixed(2)}s)`);

  const diffScript = opts.diffScript !== undefined
    ? opts.diffScript
    : fileURLToPath(new URL('./gpu-visual-diff.mjs', import.meta.url));
  let diffComplete = false;
  let diffParsed = null;
  if (diffScript && existsSync(diffScript)) {
    const diffOutDir = mkdtempSync(path.join(os.tmpdir(), 'amdl-gpu-diff-receipt-'));
    const cleanupDiffOutIfEmpty = () => {
      try {
        if (existsSync(diffOutDir) && readdirSync(diffOutDir).length === 0) {
          rmSync(diffOutDir, { recursive: true, force: true });
          return true;
        }
      } catch {}
      return false;
    };
    const diffArgs = buildGpuVisualDiffArgs(diffScript, {
      baseRef,
      minDiffCoverage,
      minDiffStmts: DEFAULT_GPU_DIFF_MIN_STMTS,
      strictDesktop: true,
      allowDesktopDiff,
      outDir: diffOutDir,
    });
    let gd;
    try {
      gd = await runCmd('gpu-visual-diff', process.execPath, diffArgs, { capture: true });
    } catch (err) {
      rmSync(diffOutDir, { recursive: true, force: true });
      throw err;
    }
    diffParsed = parseGpuVisualDiffSummary(gd.output);
    if (gd.code !== 0) {
      cleanupDiffOutIfEmpty();
      invalidatePriorPass();
      logError(`FAIL gpu-visual-diff (${(gd.ms / 1000).toFixed(2)}s):`);
      if (gd.output.trim()) logError(gd.output.trim());
      if (diffParsed.changed.length > 0 && baseRef) {
        logError(
          `Hint: verify-gpu blocks unexpected desktop visual drift against ${baseRef} (${diffParsed.changed.length} changed scene(s)).\n` +
          `  - Inspect report.html or run \`SCENES=<id> SCALE=2 make gpu-diff\` to check for unintended desktop regressions.\n` +
          `  - For intentional, scoped desktop UI changes only, re-run with:\n` +
          `      AMDL_GPU_DIFF_ALLOW=<scene-id-or-tag,...> make verify-gpu`,
        );
      }
      return 1;
    }
    const receipt = parseGpuVisualDiffReceipt(gd.output, diffOutDir, {
      requireReceipt: opts.requireDiffReceipt ?? !opts.runCmd,
      expectedBaseRef: baseRef,
      expectedBaseSha: preSnap.baseSha,
      expectedFonts: preSnap.fontsFingerprint,
      expectedScenesFilter: 'desktop',
      minDiffCoverage,
      allowDesktopDiff: canonicalAllowDesktopDiff,
    });
    diffParsed = receipt.parsed;
    if (!receipt.ok) {
      const removed = cleanupDiffOutIfEmpty();
      invalidatePriorPass();
      logError(`FAIL gpu-visual-diff: incomplete or invalid receipt (${receipt.reason})${removed ? '' : ` — artifacts kept at ${diffOutDir}`}`);
      return 1;
    }
    rmSync(diffOutDir, { recursive: true, force: true });
    log(`  ok gpu-visual-diff (${diffParsed.summary || `${(gd.ms / 1000).toFixed(2)}s`})`);
    for (const w of diffParsed.warnings) log(`  ${w}`);
    diffComplete = Boolean(!coverageDegraded && baseRef && diffParsed.mode === 'base-vs-head' && !diffParsed.degraded);
  } else {
    invalidatePriorPass();
    logError('FAIL gpu-visual-diff: script missing');
    return 1;
  }

  if (!diffComplete) {
    invalidatePriorPass();
    if (required) {
      logError('FAIL verify-gpu: a complete base-vs-head comparison is required. Check the base ref and GPU probe compatibility.');
      return 1;
    }
    log(
      coverageDegraded
        ? '  note verify-gpu: AMDL_GPU_DIFF_MIN_COV=0 disables diff coverage; skipping stamp and cache write'
        : '  note verify-gpu: no complete base-vs-head comparison, skipping stamp and cache write',
    );
    opts.onIncomplete?.('degraded');
    return 0;
  }

  const postUiFp = computeWorkingTreeUiGpuFingerprint(cwd);
  const postBaseRef = opts.baseRef !== undefined ? opts.baseRef : resolveDefaultBaseRef(cwd);
  const postSnap = preSnap.ok
    ? await computeVerifyGpuSnapshot({ ...snapshotBaseOpts, baseRef: postBaseRef })
    : null;
  const uiTreeStable = Boolean(preUiFp && postUiFp && preUiFp === postUiFp);
  const snapshotVerified = Boolean(preSnap.ok && postSnap?.ok && postSnap.key === preSnap.key);
  if (!uiTreeStable || !snapshotVerified) {
    invalidatePriorPass();
    if (postUiFp && postUiFp !== preUiFp) removeUiGpuVerificationStamp(postUiFp, cwd);
    const detail = !preSnap.ok
      ? `unable to fingerprint verification snapshot (${preSnap.reason || 'unknown'})`
      : !postSnap?.ok
        ? `post-run snapshot failed (${postSnap?.reason || 'unknown'})`
        : 'inputs changed during verification';
    if (required) {
      logError(`FAIL verify-gpu: ${detail}; re-run make verify-gpu after inputs settle`);
      return 1;
    }
    log(`  note verify-gpu: ${detail}; skipping stamp and cache write`);
    opts.onIncomplete?.('unstamped');
    return 0;
  }

  const verifiedAt = new Date().toISOString();
  const stampRecorded = recordUiGpuVerificationStamp(required ? 'verify-gpu' : 'verify-auto', {
    cwd,
    gpu: gpuRenderer,
    expectedFingerprint: preUiFp,
    snapshotKey: preSnap.key,
    baseRef: preSnap.baseRef,
    baseSha: preSnap.baseSha,
    minDiffCoverage,
    allowDesktopDiff: canonicalAllowDesktopDiff,
    at: verifiedAt,
  });

  let cacheWritten = !cacheDir;
  if (preSnap.ok && cacheDir && stampRecorded) {
    cacheWritten = writeVerifiedGpuCacheEntry(cacheDir, {
      version: 1,
      schema: VERIFY_GPU_CACHE_SCHEMA,
      key: preSnap.key,
      status: 'passed',
      complete: true,
      degraded: false,
      skipped: false,
      gpu: gpuRenderer,
      baseRef: preSnap.baseRef,
      baseSha: preSnap.baseSha,
      uiTreeFingerprint: preSnap.uiTreeFingerprint,
      minDiffCoverage,
      allowDesktopDiff: canonicalAllowDesktopDiff,
      verifiedAt,
      checks: {
        gpuMotion: 'passed',
        gpuBanding: 'passed',
        gpuBandingScenes: bandingCheck.scenesCount,
        gpuVisualDiff: 'passed',
        gpuVisualDiffMode: diffParsed.mode,
        gpuVisualDiffScenes: diffParsed.counts.total,
        gpuVisualDiffPass: diffParsed.counts.pass,
        gpuVisualDiffNew: diffParsed.counts.new,
        gpuVisualDiffIgnored: diffParsed.counts.ignored,
        gpuVisualDiffChanged: diffParsed.counts.changed,
        gpuVisualDiffFail: diffParsed.counts.fail,
      },
      diffSummary: diffParsed.summary || '',
      diffWarnings: diffParsed.warnings || [],
      diffChanged: diffParsed.changed || [],
    });
  }

  if (!stampRecorded || !cacheWritten) {
    invalidatePriorPass();
    if (required) {
      logError('FAIL verify-gpu: unable to persist verified GPU stamp/cache entry');
      return 1;
    }
    log('  note verify-gpu: unable to persist verified GPU stamp/cache entry');
    opts.onIncomplete?.('unstamped');
    return 0;
  }

  return 0;
}

async function verifyGPU(required, opts = {}) {
  return runVerifyGpu(required, opts);
}

function hasLocalGPUEnv(cwd = process.cwd(), env = process.env) {
  if (!existsSync(path.join(cwd, 'scripts/ui-preview.sh'))) {
    return { ok: false, reason: 'scripts/ui-preview.sh missing' };
  }
  try {
    execFileSync('which', ['motion-lint'], { cwd, env, stdio: 'ignore' });
  } catch {
    return { ok: false, reason: 'motion-lint not in PATH' };
  }
  if (process.platform === 'linux' && globSync('/dev/dri/renderD*').length === 0) {
    return { ok: false, reason: 'no /dev/dri/renderD* GPU device' };
  }
  return { ok: true };
}

export function parseCliArgs(argv) {
  const opts = { mode: 'changed', base: null, dryRun: false, all: false, files: null };
  const requireVal = (flag, idx) => {
    if (idx >= argv.length) throw new Error(`${flag} requires a value`);
    return argv[idx];
  };
  const setBase = (val) => {
    const trimmed = String(val ?? '').trim();
    if (!trimmed || trimmed.startsWith('-')) throw new Error(`--base requires a valid git ref, got "${val ?? ''}"`);
    opts.base = trimmed;
  };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === '--gpu' || a === '--gpu-auto') {
      if (opts.mode !== 'changed') throw new Error(`conflicting mode argument: ${a}`);
      opts.mode = a === '--gpu' ? 'gpu' : 'gpu-auto';
    } else if (a === '--base') setBase(requireVal('--base', ++i));
    else if (a.startsWith('--base=')) setBase(a.slice('--base='.length));
    else if (a === '--dry-run') opts.dryRun = true;
    else if (a === '--all') opts.all = true;
    else if (a === '--files') opts.files = requireVal('--files', ++i).split(',').filter(Boolean);
    else if (a.startsWith('--files=')) opts.files = a.slice('--files='.length).split(',').filter(Boolean);
    else throw new Error(`unknown argument: ${a}`);
  }
  if (opts.mode !== 'changed' && (opts.dryRun || opts.all || opts.files !== null)) {
    throw new Error(`--${opts.mode} only accepts --base <ref>`);
  }
  return opts;
}

if (isMainModule(process.argv[1], import.meta.url)) {
  if (process.argv[2] === '--publish-gpu-status') {
    const gateScript = fileURLToPath(new URL('./gpu-visual-gate.mjs', import.meta.url));
    const res = await runCommand('publish-gpu-status', process.execPath, [gateScript, '--publish', ...(process.argv.slice(3))]);
    process.exit(res.code);
  }
  const cli = parseCliArgs(process.argv.slice(2));
  if (cli.mode === 'gpu' || cli.mode === 'gpu-auto') {
    process.exit(await verifyGPU(cli.mode === 'gpu', cli.base ? { baseRef: cli.base } : {}));
  }
  const graph = loadRepoGraph();
  const changed = cli.files !== null
    ? { unknown: false, base: 'explicit', files: normalizeFiles(cli.files) }
    : collectChangedFiles(cli.base);
  const plan = planVerification(changed.files, graph, {
    forceFull: cli.all,
    unknownChanges: changed.unknown,
  });
  if (cli.dryRun) {
    console.log(JSON.stringify(plan, null, 2));
    process.exit(0);
  }
  if (changed.untracked) suggestWaitExample(changed);
  const code = await runPlan(plan, { baseRef: cli.base || undefined });
  process.exit(code);
}
