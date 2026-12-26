import { execFileSync, spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { checkGoTests } from './go-test-results.mjs';

// Shared with changed-paths and tools/repocheck. Only the large mixed
// suites have a run filter. Required passes never limit test discovery.
export const windowsTests = JSON.parse(readFileSync(new URL('./windows-tests.json', import.meta.url), 'utf8'));

export function windowsBatches(plan = windowsTests) {
  const groups = Map.groupBy(Object.entries(plan), ([, spec]) => spec.run ?? '');
  if (!groups.size) throw new Error('Empty Windows test plan');
  return Array.from(groups, ([run, entries]) => ({
    args: ['test', '-short', '-count=1', '-json', ...(run ? ['-run', run] : []), ...entries.map(([pkg]) => `./${pkg}`)],
    expected: Object.fromEntries(entries.map(([pkg, spec]) => [`amdl/${pkg}`, spec.required ?? []])),
  }));
}

// Report even the expected environment skips. Unexpected skips, including
// new ones, fail the job. A required pass always overrides an exception.
export function optionalWindowsSkip(pkg, name, reason) {
  if (/symlinks? (unsupported|unavailable)/i.test(reason)) return true;
  switch (pkg) {
    case 'amdl/apps/desktop': return name === 'TestDesktopBinaryMultiCallCLI' && reason.includes('-short');
    case 'amdl/apps/desktop/internal/artwork': return reason.includes('GPU visual test explicitly skipped');
    case 'amdl/internal/media':
      if (name === 'TestOutputCrashProcess') return reason.includes('subprocess only');
      if (name === 'TestOutputReconciliation/copy') return reason.includes('/dev/stdin');
      return /POSIX 0555|make media-interop|(?:ffmpeg|ffprobe|flac|metaflac) not /.test(reason);
    case 'amdl/internal/upgrade': return /ffmpeg not |ignores 0o555 directory permissions/.test(reason);
    case 'amdl/internal/db':
    case 'amdl/internal/jobs':
    case 'amdl/internal/server':
    case 'amdl/internal/sysproc': return reason.includes('POSIX');
    default: return false;
  }
}

function runWindowsTests() {
  if (process.platform !== 'win32') throw new Error('Run Windows OS tests on native Windows');
  const cache = execFileSync('go', ['env', 'GOCACHE'], { encoding: 'utf8' }).trim();
  const scratch = mkdtempSync(join(tmpdir(), 'amdl-os-'));
  try {
    // Keep shared vault locks out of the real user cache and leave the
    // visual suites to the hardware job. Disallow inherited test filters.
    const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !/^AMDL_/i.test(key)));
    Object.assign(env, {
      GOCACHE: cache, GOFLAGS: '', GOOS: 'windows', APPDATA: scratch, LOCALAPPDATA: scratch,
      AMDL_SKIP_GPU_TESTS: '1',
    });
    for (const { args, expected } of windowsBatches()) {
      const { error, status, stdout } = spawnSync('go', args, {
        env, stdio: ['ignore', 'pipe', 'inherit'], encoding: 'utf8', maxBuffer: 64 * 1024 * 1024,
      });
      if (error) throw error;
      const { problems, results } = checkGoTests(stdout, expected, optionalWindowsSkip);
      for (const [pkg, result] of results) {
        console.log(`${pkg}  ${result.passed.size} passed (including subtests), ${result.skipped.size} skipped`);
        for (const [name, reason] of result.skipped) console.log(`  SKIP ${name}  ${reason}`);
      }
      if (status !== 0 || problems.length) {
        process.stderr.write(stdout);
        console.error(`Windows tests failed (go test exit ${status})\n${problems.join('\n')}`);
        process.exitCode = status || 1;
      }
    }
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
}

if (import.meta.main) runWindowsTests();
