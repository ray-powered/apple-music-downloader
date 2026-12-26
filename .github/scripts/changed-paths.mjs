// Tells ci.yml which optional jobs a change needs. It reads the paths a push or
// pull request touched, one per line, from standard input, and writes one
// `<job>=true|false` line per job to the file named by $GITHUB_OUTPUT (standard
// output without it). An empty list means the changed files are unknown (a
// scheduled or manual run, a comparison GitHub could not make), so every job
// runs: a job is skipped only when the paths show it cannot be affected.
//
//   gh api ... --jq '.files[].filename' | node .github/scripts/changed-paths.mjs
import { appendFileSync, realpathSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { isUiGpuStampFile } from './gpu-visual-gate.mjs';
import { windowsTests } from './windows-tests.mjs';

// What a change to only these needs no Go build, vet, test, race, release build,
// image or upgrade check: documentation and agent rules (the repository checks in
// tools/repocheck still run), the website (its Node tests run) and the web
// console (its Go and Node tests run). Markdown is code only where it is
// embedded (apps/amdl/skill), so the list names the documents, not *.md.
export const light = [
  /^docs\//,
  /^\.github\/ISSUE_TEMPLATE\//,
  /^\.github\/pull_request_template\.md$/,
  /^\.github\/release-notes\//,
  /^\.github\/release\.yml$/,
  /^\.github\/scripts\/issue-intake\//,
  /^\.github\/workflows\/issue-intake\.yml$/,
  /^\.github\/workflows\/upstream-watch\.yml$/,
  /^\.claude\//,
  /^apps\/(site|console)\//,
  /^(README|README\.zh-CN|CONTRIBUTING|GLOSSARY)\.md$/,
  /^LICENSE$/,
  /(^|\/)(AGENTS|CLAUDE|REVIEW)\.md$/,
];

// The jobs. `any` runs a job when a changed path matches one of its patterns;
// `unless` when a changed path matches none (so a change to only light files
// skips it). Windows covers shared code in native test packages as well as
// Windows-specific files. The console's browser tests
// run for the console (apps/console includes them and their server), the API
// spec, the demo backend they run against and the packages it is built on,
// and the CI files.
export const rules = {
  go: { unless: light },
  windows_os: {
    any: [
      /(^|\/).*_windows(_\w+)?\.go$/,
      // A package owns its files and fixtures, not nested Go packages.
      ...Object.keys(windowsTests).map((pkg) => new RegExp(`^${pkg}/(?:[^/]+$|testdata/)`)),
      /^tools\/repocheck\/windows.*\.go$/,
      /^go\.(mod|sum)$/,
      /^\.github\/workflows\/(ci|main)\.yml$/,
      /^\.github\/scripts\/changed-paths\./,
      /^\.github\/scripts\/(windows-tests|go-test-results)\./,
    ],
  },
  console: {
    any: [
      /^apps\/console\//,
      /^internal\/api\/openapi\.yaml$/,
      /^internal\/(buildinfo|client|config|demo|domain|drm|fontpack|hookpreset|mvstream|outputrule|pathformat|playerrpc|progress|sysproc|themes)\//,
      /^go\.(mod|sum)$/,
      /^\.github\/workflows\/(ci|main)\.yml$/,
      /^\.github\/scripts\/changed-paths\./,
    ],
  },
  pages: {
    any: [
      /^apps\/site\//,
      /^docs\/assets\/desktop-[^/]+\.webp$/,
      /^Makefile$/,
      /^\.github\/workflows\/main\.yml$/,
    ],
  },
  gpu_visual: {
    match: isUiGpuStampFile,
  },
};

// classify returns, per job, whether any of files matches its rules.
// When forceFull is true (e.g. a release commit), go/windows_os/console are
// forced on while pages and gpu_visual still reflect whether their paths
// actually changed.
export function classify(files, event, { forceFull = false } = {}) {
  // Compare only returns files on page 1 (300 max); PR files page to 3000.
  // Renames may count twice, which can only cause extra checks.
  const limit = event === 'push' ? 300 : 3000;
  const known = files.map((f) => f.trim()).filter(Boolean);
  if (known.length >= limit) known.length = 0;
  const hit = (res) => (f) => res.some((re) => re.test(f));
  const result = Object.fromEntries(Object.entries(rules).map(([job, rule]) => [job,
    known.length === 0 || (
      rule.match ? known.some(rule.match) :
      rule.any ? known.some(hit(rule.any)) :
      known.some((f) => !hit(rule.unless)(f))
    )]));
  if (forceFull) {
    result.go = true;
    result.windows_os = true;
    result.console = true;
  }
  return result;
}

function isMainModule(metaUrl) {
  if (!process.argv[1]) return false;
  const normalize = (p) => (process.platform === 'win32' ? p.toLowerCase() : p);
  try {
    return normalize(realpathSync(process.argv[1])) === normalize(realpathSync(fileURLToPath(metaUrl)));
  } catch {
    return normalize(path.resolve(process.argv[1])) === normalize(fileURLToPath(metaUrl));
  }
}

if (isMainModule(import.meta.url)) {
  let input = '';
  for await (const chunk of process.stdin) input += chunk;
  const forceFull = process.env.FORCE_FULL === 'true';
  const out = Object.entries(classify(input.split('\n'), process.env.GITHUB_EVENT_NAME, { forceFull }))
    .map(([job, on]) => `${job}=${on}`).join('\n') + '\n';
  if (process.env.GITHUB_OUTPUT) appendFileSync(process.env.GITHUB_OUTPUT, out);
  process.stdout.write(out);
}
