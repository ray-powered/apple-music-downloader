#!/usr/bin/env node
// Single source of truth for the AMDL Desktop release matrix and publish
// verification expectations shared by desktop.yml and release.yml.
//
// Tracks:
//   - Stable releases (vX.Y.Z): full 6-platform matrix
//     (darwin/{arm64,amd64}, windows/{amd64,arm64}, linux/{amd64,arm64}).
//   - Prereleases / RCs (vX.Y.Z-<pre>, e.g. v2.5.4-rc.1): narrowed 3-platform
//     desktop matrix (darwin/arm64, windows/amd64, linux/amd64) by default, or
//     the full 6-platform matrix when opted in via --full-matrix / FULL_DESKTOP_MATRIX=true.
import { appendFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

export const VERSION_RE = /^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$/;

export const DESKTOP_TARGETS_STABLE = Object.freeze({
  darwin: Object.freeze(['arm64', 'amd64']),
  windows: Object.freeze(['amd64', 'arm64']),
  linux: Object.freeze(['amd64', 'arm64']),
});

export const DESKTOP_TARGETS_PRERELEASE = Object.freeze({
  darwin: Object.freeze(['arm64']),
  windows: Object.freeze(['amd64']),
  linux: Object.freeze(['amd64']),
});

export function isPrereleaseVersion(version) {
  if (typeof version !== 'string' || !VERSION_RE.test(version)) {
    throw new Error(
      `Version "${version}" is not vX.Y.Z (an optional suffix like -pre.1 or -rc.1 is allowed).`,
    );
  }
  return version.includes('-');
}

export function resolveDesktopReleasePlan(version, { fullMatrix = false, sourceRef = '' } = {}) {
  const prerelease = isPrereleaseVersion(version);
  const useFullMatrix = !prerelease || Boolean(fullMatrix);
  const targets = useFullMatrix ? DESKTOP_TARGETS_STABLE : DESKTOP_TARGETS_PRERELEASE;
  // Historical sources may predate the Linux packaging tools. Keep those on
  // native macOS regardless of the version or the requested target matrix.
  const macosOnLinux = sourceRef === '' && /^v\d+\.\d+\.\d+-rc\.\d+$/.test(version);

  const buildMatrix = {
    include: [
      ...targets.windows.map((arch) => ({
        name: `Windows (${arch})`,
        target_os: 'Windows',
        arch,
        os: 'ubuntu-latest',
        platforms: `windows/${arch}`,
        files: '*/*-setup-*.exe',
        count: 1,
        artifact_name: `desktop-Windows-${arch}`,
        cache_scope: `desktop-Windows-${arch}`,
      })),
      ...targets.linux.map((arch) => ({
        name: `Linux (${arch})`,
        target_os: 'Linux',
        arch,
        os: 'ubuntu-latest',
        platforms: `linux/${arch}`,
        files: '*/*.tar.gz */*.deb',
        count: 2,
        artifact_name: `desktop-Linux-${arch}`,
        cache_scope: `desktop-Linux-${arch}`,
      })),
    ],
  };

  const macosArches = [...targets.darwin];
  const artifactDirs = [
    ...targets.darwin.map((arch) => `desktop-macOS-${arch}`),
    ...targets.linux.map((arch) => `desktop-Linux-${arch}`),
    ...targets.windows.map((arch) => `desktop-Windows-${arch}`),
  ];
  const updateTargets = [
    ...targets.darwin.map((arch) => `darwin-${arch}`),
    ...targets.linux.map((arch) => `linux-${arch}`),
    ...targets.windows.map((arch) => `windows-${arch}`),
  ];

  const expectedCounts = {
    dmg: targets.darwin.length,
    exe: targets.windows.length,
    linuxTarGz: targets.linux.length,
    linuxDeb: targets.linux.length,
    manifests: updateTargets.length,
  };

  return {
    version,
    prerelease,
    fullMatrix: useFullMatrix,
    targets,
    buildMatrix,
    macosOnLinux,
    macosArches,
    artifactDirs,
    updateTargets,
    expectedCounts,
  };
}

export function formatGitHubOutputs(plan) {
  return (
    [
      `prerelease=${plan.prerelease ? 'true' : 'false'}`,
      `full_matrix=${plan.fullMatrix ? 'true' : 'false'}`,
      `build_matrix=${JSON.stringify(plan.buildMatrix)}`,
      `macos_on_linux=${plan.macosOnLinux ? 'true' : 'false'}`,
      `macos_arches=${JSON.stringify(plan.macosArches)}`,
      `artifact_dirs=${plan.artifactDirs.join(' ')}`,
      `update_targets=${plan.updateTargets.join(' ')}`,
      `expected_dmg=${plan.expectedCounts.dmg}`,
      `expected_exe=${plan.expectedCounts.exe}`,
      `expected_linux_tgz=${plan.expectedCounts.linuxTarGz}`,
      `expected_linux_deb=${plan.expectedCounts.linuxDeb}`,
      `expected_manifests=${plan.expectedCounts.manifests}`,
    ].join('\n') + '\n'
  );
}

function parseBoolFlag(raw, name) {
  if (raw === undefined || raw === '' || raw === 'auto' || raw === 'false' || raw === '0') {
    return false;
  }
  if (raw === 'true' || raw === '1') {
    return true;
  }
  throw new Error(`${name} must be true, false, or auto (got "${raw}")`);
}

function parseCliArgs(argv, env = process.env) {
  let version = env.VERSION || '';
  let fullMatrix = parseBoolFlag(env.FULL_DESKTOP_MATRIX, 'FULL_DESKTOP_MATRIX');

  for (let i = 0; i < argv.length; i++) {
    if (argv[i] === '--version') {
      const value = argv[i + 1];
      if (value === undefined) {
        throw new Error('--version requires a value');
      }
      version = value;
      i++;
    } else if (argv[i] === '--full-matrix') {
      const next = argv[i + 1];
      if (next !== undefined && !next.startsWith('-')) {
        fullMatrix = parseBoolFlag(next, '--full-matrix');
        i++;
      } else {
        fullMatrix = true;
      }
    }
  }
  return { version, fullMatrix, sourceRef: env.SOURCE_REF };
}

if (process.argv[1] && process.argv[1] === fileURLToPath(import.meta.url)) {
  try {
    const { version, ...options } = parseCliArgs(process.argv.slice(2));
    const plan = resolveDesktopReleasePlan(version, options);
    const out = formatGitHubOutputs(plan);
    if (process.env.GITHUB_OUTPUT) {
      appendFileSync(process.env.GITHUB_OUTPUT, out);
    }
    console.log(
      `desktop-release-matrix: version=${plan.version} prerelease=${plan.prerelease} full_matrix=${plan.fullMatrix} targets=${plan.updateTargets.join(',')}`,
    );
  } catch (err) {
    console.error(`::error::${err instanceof Error ? err.message : String(err)}`);
    process.exit(1);
  }
}
