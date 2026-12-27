import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  formatGitHubOutputs,
  isPrereleaseVersion,
  resolveDesktopReleasePlan,
} from './desktop-release-matrix.mjs';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..', '..');

function readNormalizedUtf8(filePath) {
  return fs.readFileSync(filePath, 'utf8').replace(/\r\n/g, '\n');
}

function resolveBashEnv(env = process.env) {
  if (process.platform !== 'win32') {
    return { bashPath: 'bash', env };
  }
  const candidates = [];
  try {
    const execPath = execFileSync('git', ['--exec-path'], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim();
    if (execPath) {
      // Git for Windows: <git-root>/mingw64/libexec/git-core -> <git-root>/usr/bin/bash.exe
      const gitRoot = path.resolve(execPath, '..', '..', '..');
      candidates.push(path.join(gitRoot, 'usr', 'bin', 'bash.exe'));
      candidates.push(path.join(gitRoot, 'bin', 'bash.exe'));
    }
  } catch {
    // Fall through to standard Git for Windows locations and PATH.
  }
  const programFiles = process.env.ProgramFiles || 'C:\\Program Files';
  const programFilesX86 = process.env['ProgramFiles(x86)'] || 'C:\\Program Files (x86)';
  candidates.push(
    path.join(programFiles, 'Git', 'usr', 'bin', 'bash.exe'),
    path.join(programFiles, 'Git', 'bin', 'bash.exe'),
    path.join(programFilesX86, 'Git', 'usr', 'bin', 'bash.exe'),
    path.join(programFilesX86, 'Git', 'bin', 'bash.exe'),
  );
  for (const dir of (env.PATH || env.Path || '').split(path.delimiter)) {
    if (!dir) continue;
    // Skip Windows System32/SysWOW64 bash.exe (WSL launcher, incompatible with Windows temp paths).
    if (/[/\\]windows[/\\](?:system32|syswow64)[/\\]?$/i.test(dir)) continue;
    candidates.push(path.join(dir, 'bash.exe'));
  }

  for (const candidate of candidates) {
    if (!fs.existsSync(candidate)) continue;
    const bashDir = path.dirname(candidate);
    const usrBinDir =
      path.basename(bashDir).toLowerCase() === 'bin' &&
      fs.existsSync(path.join(path.dirname(bashDir), 'usr', 'bin', 'find.exe'))
        ? path.join(path.dirname(bashDir), 'usr', 'bin')
        : bashDir;
    const nextEnv = { ...env };
    const pathKey = Object.keys(nextEnv).find((k) => k.toLowerCase() === 'path') || 'PATH';
    nextEnv[pathKey] = `${usrBinDir}${path.delimiter}${nextEnv[pathKey] || ''}`;
    return { bashPath: candidate, env: nextEnv };
  }
  return { bashPath: 'bash', env };
}

test('isPrereleaseVersion distinguishes stable and prerelease/RC tags and rejects invalid strings', () => {
  assert.equal(isPrereleaseVersion('v2.5.4'), false);
  assert.equal(isPrereleaseVersion('v2.5.4-rc.1'), true);
  assert.equal(isPrereleaseVersion('v2.5.4-pre.2'), true);

  for (const bad of ['', '2.5.4', 'v2.5', 'v2.5.4 ', 'v2.5.4-rc.1\nfoo']) {
    assert.throws(() => isPrereleaseVersion(bad), /is not vX\.Y\.Z/);
  }
});

test('resolveDesktopReleasePlan keeps full 6-platform matrix for stable releases', () => {
  const plan = resolveDesktopReleasePlan('v2.5.4');
  assert.equal(plan.prerelease, false);
  assert.deepEqual(plan.macosArches, ['arm64', 'amd64']);
  assert.deepEqual(plan.buildMatrix, {
    include: [
      {
        name: 'Windows (amd64)',
        target_os: 'Windows',
        arch: 'amd64',
        os: 'ubuntu-latest',
        platforms: 'windows/amd64',
        files: '*/*-setup-*.exe',
        count: 1,
        artifact_name: 'desktop-Windows-amd64',
        cache_scope: 'desktop-Windows-amd64',
      },
      {
        name: 'Windows (arm64)',
        target_os: 'Windows',
        arch: 'arm64',
        os: 'ubuntu-latest',
        platforms: 'windows/arm64',
        files: '*/*-setup-*.exe',
        count: 1,
        artifact_name: 'desktop-Windows-arm64',
        cache_scope: 'desktop-Windows-arm64',
      },
      {
        name: 'Linux (amd64)',
        target_os: 'Linux',
        arch: 'amd64',
        os: 'ubuntu-latest',
        platforms: 'linux/amd64',
        files: '*/*.tar.gz */*.deb',
        count: 2,
        artifact_name: 'desktop-Linux-amd64',
        cache_scope: 'desktop-Linux-amd64',
      },
      {
        name: 'Linux (arm64)',
        target_os: 'Linux',
        arch: 'arm64',
        os: 'ubuntu-latest',
        platforms: 'linux/arm64',
        files: '*/*.tar.gz */*.deb',
        count: 2,
        artifact_name: 'desktop-Linux-arm64',
        cache_scope: 'desktop-Linux-arm64',
      },
    ],
  });
  assert.deepEqual(plan.artifactDirs, [
    'desktop-macOS-arm64',
    'desktop-macOS-amd64',
    'desktop-Linux-amd64',
    'desktop-Linux-arm64',
    'desktop-Windows-amd64',
    'desktop-Windows-arm64',
  ]);
  assert.deepEqual(plan.updateTargets, [
    'darwin-arm64',
    'darwin-amd64',
    'linux-amd64',
    'linux-arm64',
    'windows-amd64',
    'windows-arm64',
  ]);
  assert.deepEqual(plan.expectedCounts, {
    dmg: 2,
    exe: 2,
    linuxTarGz: 2,
    linuxDeb: 2,
    manifests: 6,
  });
});

test('resolveDesktopReleasePlan narrows RC/prerelease builds to linux/amd64, windows/amd64, darwin/arm64', () => {
  const plan = resolveDesktopReleasePlan('v2.5.4-rc.1');
  assert.equal(plan.prerelease, true);
  assert.deepEqual(plan.macosArches, ['arm64']);
  assert.deepEqual(plan.buildMatrix, {
    include: [
      {
        name: 'Windows (amd64)',
        target_os: 'Windows',
        arch: 'amd64',
        os: 'ubuntu-latest',
        platforms: 'windows/amd64',
        files: '*/*-setup-*.exe',
        count: 1,
        artifact_name: 'desktop-Windows-amd64',
        cache_scope: 'desktop-Windows-amd64',
      },
      {
        name: 'Linux (amd64)',
        target_os: 'Linux',
        arch: 'amd64',
        os: 'ubuntu-latest',
        platforms: 'linux/amd64',
        files: '*/*.tar.gz */*.deb',
        count: 2,
        artifact_name: 'desktop-Linux-amd64',
        cache_scope: 'desktop-Linux-amd64',
      },
    ],
  });
  assert.deepEqual(plan.artifactDirs, [
    'desktop-macOS-arm64',
    'desktop-Linux-amd64',
    'desktop-Windows-amd64',
  ]);
  assert.deepEqual(plan.updateTargets, [
    'darwin-arm64',
    'linux-amd64',
    'windows-amd64',
  ]);
  assert.deepEqual(plan.expectedCounts, {
    dmg: 1,
    exe: 1,
    linuxTarGz: 1,
    linuxDeb: 1,
    manifests: 3,
  });
});

test('resolveDesktopReleasePlan supports opting into the full 6-platform matrix for RC builds', () => {
  const rcFull = resolveDesktopReleasePlan('v2.5.4-rc.1', { fullMatrix: true });
  assert.equal(rcFull.prerelease, true);
  assert.equal(rcFull.fullMatrix, true);
  assert.deepEqual(rcFull.macosArches, ['arm64', 'amd64']);
  assert.deepEqual(rcFull.updateTargets, [
    'darwin-arm64',
    'darwin-amd64',
    'linux-amd64',
    'linux-arm64',
    'windows-amd64',
    'windows-arm64',
  ]);
  assert.deepEqual(rcFull.expectedCounts, {
    dmg: 2,
    exe: 2,
    linuxTarGz: 2,
    linuxDeb: 2,
    manifests: 6,
  });

  // Stable releases always use the full matrix regardless of fullMatrix=false.
  const stable = resolveDesktopReleasePlan('v2.5.4', { fullMatrix: false });
  assert.equal(stable.prerelease, false);
  assert.equal(stable.fullMatrix, true);
  assert.equal(stable.expectedCounts.manifests, 6);
});

test('only an exact numbered RC from the current source uses Linux for macOS', () => {
  for (const fullMatrix of [false, true]) {
    for (const suffix of ['rc', 'rc1', 'RC.1', 'rc.x', 'rc.1.2', 'rc.1-extra', 'beta-rc.1']) {
      const version = `v2.5.4-${suffix}`;
      assert.equal(resolveDesktopReleasePlan(version, { fullMatrix }).macosOnLinux, false, version);
    }

    const version = 'v2.5.4-rc.12';
    const current = resolveDesktopReleasePlan(version, { fullMatrix });
    assert.equal(current.macosOnLinux, true);
    for (const sourceRef of [version, 'a'.repeat(40)]) {
      const rebuild = resolveDesktopReleasePlan(version, { fullMatrix, sourceRef });
      assert.deepEqual(rebuild, { ...current, macosOnLinux: false });
    }
  }
});

test('CLI writes single-line GitHub outputs for RC builds and historical rebuilds', () => {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'amdl-desktop-matrix-'));
  try {
    const outPath = path.join(tmpDir, 'github_output.txt');
    const scriptPath = path.join(__dirname, 'desktop-release-matrix.mjs');

    execFileSync(process.execPath, [scriptPath, '--version', 'v2.5.4-rc.7'], {
      env: { ...process.env, SOURCE_REF: '', FULL_DESKTOP_MATRIX: 'false', GITHUB_OUTPUT: outPath },
      encoding: 'utf8',
    });

    const content = fs.readFileSync(outPath, 'utf8');
    assert.equal(content, formatGitHubOutputs(resolveDesktopReleasePlan('v2.5.4-rc.7')));
    const kv = Object.fromEntries(
      content
        .trim()
        .split('\n')
        .map((line) => {
          const idx = line.indexOf('=');
          return [line.slice(0, idx), line.slice(idx + 1)];
        }),
    );
    assert.equal(kv.prerelease, 'true');
    assert.equal(kv.full_matrix, 'false');
    assert.equal(kv.macos_on_linux, 'true');
    assert.deepEqual(JSON.parse(kv.macos_arches), ['arm64']);
    assert.equal(JSON.parse(kv.build_matrix).include.length, 2);
    assert.equal(kv.artifact_dirs, 'desktop-macOS-arm64 desktop-Linux-amd64 desktop-Windows-amd64');
    assert.equal(kv.update_targets, 'darwin-arm64 linux-amd64 windows-amd64');
    assert.equal(kv.expected_manifests, '3');

    const fullOutPath = path.join(tmpDir, 'github_output_full.txt');
    execFileSync(process.execPath, [scriptPath, '--version', 'v2.5.4-rc.7'], {
      env: { ...process.env, SOURCE_REF: '', FULL_DESKTOP_MATRIX: 'true', GITHUB_OUTPUT: fullOutPath },
      encoding: 'utf8',
    });
    const fullContent = fs.readFileSync(fullOutPath, 'utf8');
    assert.equal(
      fullContent,
      formatGitHubOutputs(resolveDesktopReleasePlan('v2.5.4-rc.7', { fullMatrix: true })),
    );
    assert.match(fullContent, /^full_matrix=true$/m);
    assert.match(fullContent, /^expected_manifests=6$/m);

    const rebuildPath = path.join(tmpDir, 'github_output_rebuild.txt');
    execFileSync(process.execPath, [scriptPath], {
      env: {
        ...process.env, VERSION: 'v2.5.4-rc.7', SOURCE_REF: 'v2.5.4-rc.7',
        FULL_DESKTOP_MATRIX: 'true', GITHUB_OUTPUT: rebuildPath,
      },
    });
    assert.equal(fs.readFileSync(rebuildPath, 'utf8'), fullContent.replace('macos_on_linux=true', 'macos_on_linux=false'));
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});

test('desktop.yml gates the probe and race together and isolates Darwin signing on Linux', () => {
  const desktopYml = readNormalizedUtf8(path.join(repoRoot, '.github/workflows/desktop.yml'));
  const jobs = desktopYml.split('\njobs:\n')[1].split(/(?=^  \w+:$)/m);
  const job = (name) => jobs.find((block) => block.startsWith(`  ${name}:\n`));
  const prepare = job('prepare');
  assert.match(prepare, /SOURCE_REF: \$\{\{ inputs\.source_ref \}\}/);
  assert.match(prepare, /macos_on_linux: \$\{\{ steps\.matrix\.outputs\.macos_on_linux \}\}/);
  assert.match(prepare, /id: pick\s+if: \$\{\{ steps\.matrix\.outputs\.macos_on_linux == 'false' \}\}/);
  assert.match(job('macos'), /^    if: .*needs\.prepare\.outputs\.macos_on_linux == 'false' \}\}$/m);
  assert.match(job('macos'), /uses: \.\/\.github\/workflows\/desktop-macos-race\.yml/);

  const linux = job('macos_linux');
  assert.match(linux, /^    if: .*needs\.prepare\.outputs\.macos_on_linux == 'true' \}\}$/m);
  assert.match(linux, /runs-on: ubuntu-latest/);
  assert.match(linux, /arch: \$\{\{ fromJSON\(needs\.prepare\.outputs\.macos_arches\) \}\}/);
  assert.match(linux, /permissions:\n      contents: read\n    \S/);
  assert.match(linux, /ref: \$\{\{ github\.sha \}\}/);
  assert.match(linux, /persist-credentials: false/);
  assert.match(linux, /uses: \.\/\.github\/actions\/desktop-darwin-linux/);
  assert.doesNotMatch(linux, /github\.token|MACOS_RUNNER_PROBE_TOKEN|inputs\.source_ref/);
  assert.doesNotMatch(job('build'), /secrets\.(?:APPLE_|MACOS_)/);
});

test('desktop.yml and release.yml wire desktop-release-matrix outputs consistently', () => {
  const desktopYml = readNormalizedUtf8(path.join(repoRoot, '.github/workflows/desktop.yml'));
  const releaseYml = readNormalizedUtf8(path.join(repoRoot, '.github/workflows/release.yml'));

  assert.match(desktopYml, /\.github\/scripts\/desktop-release-matrix\.mjs/);
  assert.match(desktopYml, /FULL_DESKTOP_MATRIX:\s+\$\{\{\s*inputs\.full_desktop_matrix\s*\}\}/);
  assert.match(desktopYml, /fromJSON\(needs\.prepare\.outputs\.build_matrix\)/);
  assert.match(desktopYml, /fromJSON\(needs\.prepare\.outputs\.macos_arches\)/);

  assert.match(releaseYml, /\.github\/scripts\/desktop-release-matrix\.mjs/);
  assert.doesNotMatch(releaseYml, /^\s+source_ref:/m);
  assert.match(releaseYml, /FULL_DESKTOP_MATRIX:\s+\$\{\{\s*steps\.meta\.outputs\.full_desktop_matrix\s*\}\}/);
  assert.match(releaseYml, /full_desktop_matrix:\s+\$\{\{\s*needs\.prepare\.outputs\.full_desktop_matrix == 'true'\s*\}\}/);
  assert.match(releaseYml, /DESKTOP_ARTIFACT_DIRS:\s+\$\{\{\s*needs\.prepare\.outputs\.desktop_artifact_dirs\s*\}\}/);
  assert.match(releaseYml, /DESKTOP_UPDATE_TARGETS:\s+\$\{\{\s*needs\.prepare\.outputs\.desktop_update_targets\s*\}\}/);
  assert.doesNotMatch(
    releaseYml,
    /for os_dir in desktop-macOS-arm64 desktop-macOS-amd64/,
    'release.yml publish must not hardcode all 4 desktop artifact dirs',
  );
  assert.doesNotMatch(
    releaseYml,
    /for target in darwin-arm64 darwin-amd64 linux-amd64 linux-arm64 windows-amd64 windows-arm64/,
    'release.yml publish must not hardcode all 6 signed update targets',
  );
});

function extractWorkflowStepScript(relPath, stepName) {
  const yml = readNormalizedUtf8(path.join(repoRoot, relPath));
  const start = yml.indexOf(`- name: ${stepName}`);
  assert.ok(start > 0, `${stepName} step not found in ${relPath}`);
  const runIdx = yml.indexOf('        run: |\n', start);
  assert.ok(runIdx > start, `run block not found in ${stepName}`);
  const bodyStart = runIdx + '        run: |\n'.length;
  const nextStepIdx = yml.indexOf('\n      - name: ', bodyStart);
  const bodyEnd = nextStepIdx > bodyStart ? nextStepIdx : yml.length;
  return yml
    .slice(bodyStart, bodyEnd)
    .split('\n')
    .map((line) => (line.startsWith('          ') ? line.slice(10) : line))
    .join('\n');
}

function extractReleaseScript(stepName) {
  return extractWorkflowStepScript('.github/workflows/release.yml', stepName);
}

test('release.yml publishes Docker by default without expanding the RC desktop matrix', (t) => {
  const script = extractReleaseScript('Resolve version and release track');
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'amdl-release-meta-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const rc = 'v2.6.4-rc.1';
  for (const [version, docker, draft, expected] of [
    [rc, 'auto', false, true],
    [rc, '', false, true],
    [rc, 'false', false, false],
    [rc, 'true', true, false],
    ['v2.6.4', 'false', false, true],
    ['v2.6.4', 'auto', true, false],
  ]) {
    const output = path.join(dir, `${version}-${docker}-${draft}`);
    const { bashPath, env } = resolveBashEnv({
      ...process.env, GITHUB_OUTPUT: output, SOURCE_SHA: 'a'.repeat(40),
      INPUT_VERSION: version, INPUT_PUBLISH_DOCKER: docker,
      INPUT_DRAFT: String(draft), INPUT_FULL_DESKTOP_MATRIX: 'auto',
    });
    execFileSync(bashPath, ['-c', script], { env });
    const meta = readNormalizedUtf8(output).split('\n');
    assert.ok(meta.includes(`publish_docker=${expected}`), path.basename(output));
    assert.ok(meta.includes(`full_desktop_matrix=${version !== rc}`), path.basename(output));
  }
});

function populateStagedAssets(rootDir, version, plan, signedUpdates = true) {
  const ver = version.replace(/^v/, '');
  const debVer = ver.replace('-', '~');
  const repoGithub = path.resolve(__dirname, '..');
  fs.mkdirSync(path.join(rootDir, '.github'), { recursive: true });
  for (const sub of ['scripts', 'release-notes']) {
    const dest = path.join(rootDir, '.github', sub);
    if (!fs.existsSync(dest)) {
      fs.symlinkSync(
        path.join(repoGithub, sub),
        dest,
        process.platform === 'win32' ? 'junction' : 'dir',
      );
    }
  }
  const notesDir = path.join(rootDir, 'staged', 'release-notes');
  fs.mkdirSync(notesDir, { recursive: true });
  fs.writeFileSync(
    path.join(notesDir, 'release-notes.md'),
    `<!-- amdl-release: {"schema":1,"version":"${version}","level":"standard","auto_install":true} -->\n## English\n\n### Fixes\n\n- Test fix.\n`,
  );
  const cliDir = path.join(rootDir, 'staged', 'cli-dist');
  fs.mkdirSync(cliDir, { recursive: true });
  for (const f of [
    `amdl_${version}_linux_amd64.tar.gz`,
    `amdl_${version}_linux_arm64.tar.gz`,
    `amdl_${version}_darwin_amd64.tar.gz`,
    `amdl_${version}_darwin_arm64.tar.gz`,
    `amdl_${version}_windows_amd64.zip`,
    `amdl_${version}_windows_arm64.zip`,
    `amdl-wasm_${version}.tar.gz`,
    `amdl-web_${version}.tar.gz`,
    'SHA256SUMS',
    'amdl.rb',
    'amdl.json',
  ]) {
    fs.writeFileSync(path.join(cliDir, f), 'stub');
  }

  for (const arch of plan.targets.darwin) {
    const dir = path.join(rootDir, 'staged', `desktop-macOS-${arch}`);
    fs.mkdirSync(path.join(dir, 'packages'), { recursive: true });
    const dmg = `amdl-desktop-${ver}-${arch}.dmg`;
    fs.writeFileSync(path.join(dir, 'packages', dmg), 'dmg');
    if (!signedUpdates) continue;
    fs.mkdirSync(path.join(dir, 'manifests'), { recursive: true });
    const arc = `amdl-desktop-${ver}-darwin-${arch}.tar.gz`;
    fs.writeFileSync(path.join(dir, 'packages', arc), 'arc');
    const update = { version: ver, signature: 'sig', url: `https://example.invalid/${arc}` };
    if (!plan.prerelease) {
      const delta = `amdl-desktop-2.5.3-to-${ver}-darwin-${arch}.delta`;
      fs.writeFileSync(path.join(dir, 'packages', delta), 'patch');
      update.deltas = [{ url: `https://example.invalid/${delta}` }];
    }
    fs.writeFileSync(
      path.join(dir, 'manifests', `update-darwin-${arch}.json`),
      JSON.stringify(update),
    );
  }

  for (const arch of plan.targets.windows) {
    const winDir = path.join(rootDir, 'staged', `desktop-Windows-${arch}`);
    fs.mkdirSync(path.join(winDir, 'packages'), { recursive: true });
    const exe = `amdl-desktop-setup-${ver}-${arch}.exe`;
    fs.writeFileSync(path.join(winDir, 'packages', exe), 'exe');
    if (!signedUpdates) continue;
    fs.mkdirSync(path.join(winDir, 'manifests'), { recursive: true });
    const arc = `amdl-desktop-${ver}-windows-${arch}.tar.gz`;
    fs.writeFileSync(path.join(winDir, 'packages', arc), 'arc');
    fs.writeFileSync(
      path.join(winDir, 'manifests', `update-windows-${arch}.json`),
      JSON.stringify({ version: ver, signature: 'sig', url: `https://example.invalid/${arc}` }),
    );
  }

  for (const arch of plan.targets.linux) {
    const linDir = path.join(rootDir, 'staged', `desktop-Linux-${arch}`);
    fs.mkdirSync(path.join(linDir, 'packages'), { recursive: true });
    const tgz = `amdl-desktop-${ver}-linux-${arch}.tar.gz`;
    const deb = `amdl-desktop_${debVer}_${arch}.deb`;
    fs.writeFileSync(path.join(linDir, 'packages', tgz), 'tgz');
    fs.writeFileSync(path.join(linDir, 'packages', deb), 'deb');
    if (!signedUpdates) continue;
    fs.mkdirSync(path.join(linDir, 'manifests'), { recursive: true });
    fs.writeFileSync(
      path.join(linDir, 'manifests', `update-linux-${arch}.json`),
      JSON.stringify({ version: ver, signature: 'sig', url: `https://example.invalid/${tgz}` }),
    );
  }
}

function runStageScript(rootDir, version, plan, signedUpdates = true) {
  const script = extractReleaseScript('Stage and verify all release assets');
  const { bashPath, env } = resolveBashEnv({
    ...process.env,
    VERSION: version,
    SIGNED_UPDATES: String(signedUpdates),
    DESKTOP_ARTIFACT_DIRS: plan.artifactDirs.join(' '),
    DESKTOP_UPDATE_TARGETS: plan.updateTargets.join(' '),
    EXPECTED_DMG: String(plan.expectedCounts.dmg),
    EXPECTED_EXE: String(plan.expectedCounts.exe),
    EXPECTED_LINUX_TGZ: String(plan.expectedCounts.linuxTarGz),
    EXPECTED_LINUX_DEB: String(plan.expectedCounts.linuxDeb),
    EXPECTED_MANIFESTS: String(plan.expectedCounts.manifests),
  });
  execFileSync(bashPath, ['-c', script], {
    cwd: rootDir,
    env,
    stdio: 'pipe',
  });
}

function runDesktopUploadStageScript(rootDir, version, plan, signedUpdates = true) {
  const script = extractWorkflowStepScript('.github/workflows/desktop-upload.yml', 'Stage and verify desktop assets');
  const { bashPath, env } = resolveBashEnv({
    ...process.env,
    VERSION: version,
    SIGNED_UPDATES: String(signedUpdates),
    DESKTOP_ARTIFACT_DIRS: plan.artifactDirs.join(' '),
    DESKTOP_UPDATE_TARGETS: plan.updateTargets.join(' '),
    EXPECTED_DMG: String(plan.expectedCounts.dmg),
    EXPECTED_EXE: String(plan.expectedCounts.exe),
    EXPECTED_LINUX_TGZ: String(plan.expectedCounts.linuxTarGz),
    EXPECTED_LINUX_DEB: String(plan.expectedCounts.linuxDeb),
    EXPECTED_MANIFESTS: String(plan.expectedCounts.manifests),
  });
  execFileSync(bashPath, ['-c', script], {
    cwd: rootDir,
    env,
    stdio: 'pipe',
  });
}

test('without signed updates, staging accepts just the installers and CLI/WASM but rejects an unexpected binary or wrong arch', () => {
  const version = 'v2.5.4-rc.1';
  const plan = resolveDesktopReleasePlan(version);
  for (const variant of ['ok', 'extra-binary', 'wrong-arch']) {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'amdl-stage-unsigned-'));
    try {
      populateStagedAssets(dir, version, plan, false);
      const packages = path.join(dir, 'staged', 'desktop-Windows-amd64', 'packages');
      if (variant === 'ok') {
        runStageScript(dir, version, plan, false);
        const staged = fs.readdirSync(path.join(dir, 'upload', 'packages'));
        assert.equal(staged.length, 15); // 11 CLI/WASM/Web files + DMG, EXE, DEB and Linux tarball
        assert.ok(staged.includes(`amdl-wasm_${version}.tar.gz`));
        assert.ok(staged.includes(`amdl-web_${version}.tar.gz`));
        continue;
      }
      if (variant === 'extra-binary') fs.writeFileSync(path.join(packages, 'extra.exe'), 'extra');
      if (variant === 'wrong-arch') {
        const [exe] = fs.readdirSync(packages);
        fs.renameSync(path.join(packages, exe), path.join(packages, exe.replace('amd64', 'arm64')));
      }
      assert.throws(() => runStageScript(dir, version, plan, false), variant);
    } finally {
      fs.rmSync(dir, { recursive: true, force: true });
    }
  }
});

test('release.yml publish stage step accepts RC 3-platform assets and rejects unexpected extra arch', () => {
  const version = 'v2.5.4-rc.1';
  const plan = resolveDesktopReleasePlan(version);

  const okDir = fs.mkdtempSync(path.join(os.tmpdir(), 'amdl-stage-rc-ok-'));
  try {
    populateStagedAssets(okDir, version, plan);
    runStageScript(okDir, version, plan);
    const manifests = fs.readdirSync(path.join(okDir, 'upload', 'manifests')).sort();
    assert.deepEqual(manifests, [
      'update-darwin-arm64.json',
      'update-linux-amd64.json',
      'update-windows-amd64.json',
    ]);
  } finally {
    fs.rmSync(okDir, { recursive: true, force: true });
  }

  const badDir = fs.mkdtempSync(path.join(os.tmpdir(), 'amdl-stage-rc-extra-'));
  try {
    populateStagedAssets(badDir, version, plan);
    fs.mkdirSync(path.join(badDir, 'staged', 'desktop-macOS-amd64', 'packages'), { recursive: true });
    assert.throws(() => runStageScript(badDir, version, plan));
  } finally {
    fs.rmSync(badDir, { recursive: true, force: true });
  }
});

test('release.yml publish stage step accepts full 6-platform assets for stable and full-matrix RC releases', () => {
  for (const [version, opts] of [
    ['v2.5.4', {}],
    ['v2.5.4-rc.1', { fullMatrix: true }],
  ]) {
    const plan = resolveDesktopReleasePlan(version, opts);
    const okDir = fs.mkdtempSync(path.join(os.tmpdir(), 'amdl-stage-full-ok-'));
    try {
      populateStagedAssets(okDir, version, plan);
      runStageScript(okDir, version, plan);
      if (!plan.prerelease) {
        assert.ok(fs.existsSync(path.join(okDir, 'upload', 'packages', 'amdl-desktop-2.5.3-to-2.5.4-darwin-arm64.delta')));
      }
      const manifests = fs.readdirSync(path.join(okDir, 'upload', 'manifests')).sort();
      assert.deepEqual(manifests, [
        'update-darwin-amd64.json',
        'update-darwin-arm64.json',
        'update-linux-amd64.json',
        'update-linux-arm64.json',
        'update-windows-amd64.json',
        'update-windows-arm64.json',
      ]);
    } finally {
      fs.rmSync(okDir, { recursive: true, force: true });
    }
  }
});

test('Dockerfile.prebuilt runtime stage stays in sync with deploy/server/Dockerfile', () => {
  const full = readNormalizedUtf8(path.join(repoRoot, 'deploy/server/Dockerfile'));
  const prebuilt = readNormalizedUtf8(path.join(repoRoot, 'deploy/server/Dockerfile.prebuilt'));
  const runtimeFrom = full.match(/^FROM\s+alpine:\S+/m);
  assert.ok(runtimeFrom, 'deploy/server/Dockerfile must have alpine runtime stage');
  assert.match(prebuilt, new RegExp(`^${runtimeFrom[0].replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}$`, 'm'));
  for (const directive of [
    'apk add --no-cache ca-certificates tzdata su-exec',
    'addgroup -g 1000 amdl',
    'adduser -D -u 1000 -G amdl amdl',
    'COPY configs/config.example.yaml configs/hooks.example.yaml /opt/amdl/',
    'COPY deploy/server/docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh',
    'EXPOSE 18080',
    'http://127.0.0.1:18080/api/v1/health',
    'ENTRYPOINT ["docker-entrypoint.sh"]',
  ]) {
    assert.ok(full.includes(directive), `Dockerfile missing expected runtime directive: ${directive}`);
    assert.ok(prebuilt.includes(directive), `Dockerfile.prebuilt missing expected runtime directive: ${directive}`);
  }
});

test('desktop and release workflows enforce least-privilege permissions and explicit secret scoping', () => {
  const desktopBuildAction = readNormalizedUtf8(path.join(repoRoot, '.github/actions/desktop-build/action.yml'));
  const desktopYml = readNormalizedUtf8(path.join(repoRoot, '.github/workflows/desktop.yml'));
  const macosRaceYml = readNormalizedUtf8(path.join(repoRoot, '.github/workflows/desktop-macos-race.yml'));
  const macosWorkerYml = readNormalizedUtf8(path.join(repoRoot, '.github/workflows/desktop-macos-worker.yml'));
  const desktopUploadYml = readNormalizedUtf8(path.join(repoRoot, '.github/workflows/desktop-upload.yml'));
  const releaseYml = readNormalizedUtf8(path.join(repoRoot, '.github/workflows/release.yml'));
  const mainYml = readNormalizedUtf8(path.join(repoRoot, '.github/workflows/main.yml'));
  const dockerYml = readNormalizedUtf8(path.join(repoRoot, '.github/workflows/docker-publish.yml'));

  // desktop-build action must not upload to GitHub Releases or expose an upload input,
  // and none of its callers may pass the removed upload input.
  assert.doesNotMatch(desktopBuildAction, /gh release upload/);
  assert.doesNotMatch(desktopBuildAction, /^\s{2}upload:/m);
  for (const [name, content] of [
    ['desktop.yml', desktopYml],
    ['desktop-macos-race.yml', macosRaceYml],
    ['desktop-macos-worker.yml', macosWorkerYml],
  ]) {
    assert.doesNotMatch(content, /^\s+upload:\s/m, `${name} must not pass removed upload input to desktop-build`);
  }

  // Build and automated release workflows must contain zero contents: write and zero secrets: inherit.
  for (const [name, content] of [
    ['desktop.yml', desktopYml],
    ['desktop-macos-race.yml', macosRaceYml],
    ['desktop-macos-worker.yml', macosWorkerYml],
    ['release.yml', releaseYml],
    ['main.yml', mainYml],
  ]) {
    assert.doesNotMatch(content, /^\s+contents:\s*write\b/m, `${name} must not declare contents: write`);
    assert.doesNotMatch(content, /secrets:\s*inherit/, `${name} must not use secrets: inherit`);
  }

  // desktop.yml declares explicit optional secrets for the 9 desktop secrets only.
  const desktopSecrets = [
    'MACOS_RUNNER_PROBE_TOKEN',
    'MYGO_UPDATER_PRIVATE_KEY',
    'MACOS_SIGNING_IDENTITY',
    'MACOS_CERTIFICATE',
    'MACOS_CERTIFICATE_PASSWORD',
    'MACOS_PROVISIONING_PROFILE',
    'APPLE_NOTARY_KEY',
    'APPLE_NOTARY_KEY_ID',
    'APPLE_NOTARY_ISSUER_ID',
  ];
  for (const secret of desktopSecrets) {
    assert.match(desktopYml, new RegExp(`^\\s{6}${secret}:`, 'm'), `desktop.yml missing secret declaration ${secret}`);
    assert.match(releaseYml, new RegExp(`${secret}:\\s*\\$\\{\\{\\s*secrets\\.${secret}\\s*\\}\\}`), `release.yml missing explicit desktop secret ${secret}`);
    assert.match(desktopUploadYml, new RegExp(`${secret}:\\s*\\$\\{\\{\\s*secrets\\.${secret}\\s*\\}\\}`), `desktop-upload.yml missing explicit desktop secret ${secret}`);
  }

  // desktop-upload.yml is workflow_dispatch-only, calls desktop.yml read-only, and isolates contents: write to upload.
  assert.match(desktopUploadYml, /^on:\n  workflow_dispatch:/m);
  assert.doesNotMatch(desktopUploadYml, /workflow_call:|push:|pull_request:/);
  assert.doesNotMatch(desktopUploadYml, /secrets:\s*inherit/);
  const buildIdx = desktopUploadYml.indexOf('\n  build:\n');
  const uploadIdx = desktopUploadYml.indexOf('\n  upload:\n');
  assert.ok(buildIdx > 0 && uploadIdx > buildIdx, 'desktop-upload.yml must define build and upload jobs');
  const buildBlock = desktopUploadYml.slice(buildIdx, uploadIdx);
  const uploadBlock = desktopUploadYml.slice(uploadIdx);
  assert.match(buildBlock, /uses:\s*\.\/\.github\/workflows\/desktop\.yml/);
  assert.match(buildBlock, /source_ref: \$\{\{ inputs\.version \}\}/);
  assert.match(buildBlock, /contents:\s*read/);
  assert.match(buildBlock, /actions:\s*write/);
  assert.doesNotMatch(buildBlock, /contents:\s*write/);
  assert.match(uploadBlock, /needs:\s*build/);
  assert.match(uploadBlock, /contents:\s*write/);
  assert.match(uploadBlock, /GH_TOKEN:\s*\$\{\{\s*github\.token\s*\}\}/);
  assert.doesNotMatch(uploadBlock, /BOT_PRIVATE_KEY/);
  const pkgUploadPos = uploadBlock.indexOf('gh release upload "$VERSION" "${packages[@]}"');
  const manifestUploadPos = uploadBlock.indexOf('gh release upload "$VERSION" "${manifests[@]}"');
  assert.ok(pkgUploadPos > 0 && manifestUploadPos > pkgUploadPos, 'desktop-upload.yml must upload packages before manifests');

  // docker-publish.yml declares contents: read at workflow level and packages: write only on publish.
  const dockerJobsIdx = dockerYml.indexOf('\njobs:\n');
  assert.ok(dockerJobsIdx > 0);
  const dockerTop = dockerYml.slice(0, dockerJobsIdx);
  const dockerPublish = dockerYml.slice(dockerJobsIdx);
  assert.match(dockerTop, /permissions:\n  contents:\s*read\b/);
  assert.doesNotMatch(dockerTop, /packages:\s*write/);
  assert.match(dockerPublish, /packages:\s*write/);
});

test('desktop-upload.yml stage step validates per-platform installers and signed manifests', () => {
  const version = 'v2.5.4-rc.1';
  const plan = resolveDesktopReleasePlan(version);

  for (const variant of ['ok-signed', 'ok-unsigned', 'extra-binary', 'wrong-arch', 'missing-manifest']) {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'amdl-desktop-upload-stage-'));
    try {
      const signed = variant !== 'ok-unsigned';
      populateStagedAssets(dir, version, plan, signed);
      fs.rmSync(path.join(dir, 'staged', 'cli-dist'), { recursive: true, force: true });
      const winPkgs = path.join(dir, 'staged', 'desktop-Windows-amd64', 'packages');
      if (variant === 'ok-signed' || variant === 'ok-unsigned') {
        runDesktopUploadStageScript(dir, version, plan, signed);
        const manifests = fs.readdirSync(path.join(dir, 'upload', 'manifests')).sort();
        assert.deepEqual(
          manifests,
          signed ? ['update-darwin-arm64.json', 'update-linux-amd64.json', 'update-windows-amd64.json'] : [],
        );
        continue;
      }
      if (variant === 'extra-binary') {
        fs.writeFileSync(path.join(winPkgs, 'extra.exe'), 'extra');
      } else if (variant === 'wrong-arch') {
        const exe = fs.readdirSync(winPkgs).find((f) => f.endsWith('.exe'));
        fs.renameSync(path.join(winPkgs, exe), path.join(winPkgs, exe.replace('amd64', 'arm64')));
      } else if (variant === 'missing-manifest') {
        fs.rmSync(path.join(dir, 'staged', 'desktop-Windows-amd64', 'manifests', 'update-windows-amd64.json'));
      }
      assert.throws(() => runDesktopUploadStageScript(dir, version, plan, signed), variant);
    } finally {
      fs.rmSync(dir, { recursive: true, force: true });
    }
  }
});
