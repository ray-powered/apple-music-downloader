#!/usr/bin/env node
// Fail-closed local cache for automatic hardware-GPU verification (`make verify`
// / `verify-changed.mjs --gpu-auto`).
import { execFile, execFileSync } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import {
  accessSync,
  constants as fsConstants,
  existsSync,
  lstatSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  readlinkSync,
  realpathSync,
  renameSync,
  rmSync,
  statSync,
  writeFileSync,
} from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { promisify } from 'node:util';
import { probePinnedFontEnv } from './gpu-visual-diff.mjs';

import {
  canonicalizeGpuDiffAllowList,
  computeWorkingTreeUiGpuFingerprint,
  DEFAULT_GPU_DIFF_MIN_COVERAGE,
  isHardwareRenderer,
  isUiGpuStampFile,
  isValidMinDiffCoverage,
  normalizeStoredAllowList,
  parseGpuDiffAllowList,
  parseGpuDiffMinCoverage,
  renameReplaceSync,
  sameStringArray,
  stampMatchesVerifySnapshot,
  TRANSIENT_RENAME_ERROR_CODES,
} from './gpu-visual-gate.mjs';

export {
  canonicalizeGpuDiffAllowList,
  DEFAULT_GPU_DIFF_MIN_COVERAGE,
  isHardwareRenderer,
  parseGpuDiffAllowList,
  parseGpuDiffMinCoverage,
};

const execFileAsync = promisify(execFile);

export const VERIFY_GPU_CACHE_SCHEMA = 'amdl-verify-gpu-cache-v2';
export const VERIFY_GPU_CACHE_DIRNAME = 'amdl-verify-gpu-cache';
export const MIN_GPU_BANDING_SCENES = 8;
export const DESKTOP_SCENE_KINDS = ['screen', 'action', 'roundtrip', 'settings-auto'];
const MAX_CACHED_ENTRIES = 32;

const GATE_PROBE_CONFIG_FILES = new Set([
  'go.mod',
  'go.sum',
  'go.work',
  'go.work.sum',
  'Makefile',
  'scripts/ui-preview.sh',
  '.github/scripts/verify-changed.mjs',
  '.github/scripts/verify-gpu-cache.mjs',
  '.github/scripts/gpu-visual-diff.mjs',
  '.github/scripts/gpu-visual-gate.mjs',
  '.github/scripts/changed-paths.mjs',
  '.github/scripts/auto-release.mjs',
]);

export const GPU_CACHE_ENV_KEYS = [
  'AMDL_GPU_DIFF_ALLOW', 'AMDL_GPU_DIFF_LOCALE', 'AMDL_GPU_DIFF_MIN_COV',
  'AMDL_GPU_DIFF_SCALE', 'AMDL_GPU_DIFF_SCENES', 'AMDL_GPU_DIFF_THEME',
  'AMDL_SKIP_GPU_BANDING', 'AMDL_SKIP_GPU_TESTS', 'AMDL_VERIFY_UI_REGIONS',
  'CC', 'CGO_CFLAGS', 'CGO_CPPFLAGS', 'CGO_CXXFLAGS', 'CGO_ENABLED', 'CGO_LDFLAGS',
  'CUDA_VISIBLE_DEVICES', 'CXX', 'DRI_PRIME', 'DYLD_FALLBACK_LIBRARY_PATH', 'DYLD_LIBRARY_PATH',
  'FONTCONFIG_FILE', 'FONTCONFIG_PATH', 'GALLIUM_DRIVER',
  'GOARCH', 'GOEXPERIMENT', 'GOFLAGS', 'GOOS', 'GOTOOLCHAIN', 'GOWORK',
  'LD_LIBRARY_PATH', 'LIBGL_ALWAYS_SOFTWARE', 'MESA_LOADER_DRIVER_OVERRIDE', 'MESA_VK_DEVICE_SELECT',
  'MYGO_GPU', 'MYGO_LOCALE', 'MYGO_RENDERER', 'NVIDIA_DRIVER_CAPABILITIES',
  'VK_ADD_LAYER_PATH', 'VK_DRIVER_FILES', 'VK_ICD_FILENAMES', 'VK_INSTANCE_LAYERS',
  'VK_LAYER_PATH', 'VK_LOADER_DRIVERS_DISABLE', 'VK_LOADER_DRIVERS_SELECT',
  'VK_LOADER_LAYERS_DISABLE', 'VK_LOADER_LAYERS_ENABLE',
  'XDG_DATA_DIRS', 'XDG_DATA_HOME',
  '__NV_PRIME_RENDER_OFFLOAD', '__VK_LAYER_NV_optimus',
];

const GO_ENV_FINGERPRINT_KEYS = [
  'GOOS', 'GOARCH', 'CGO_ENABLED', 'CC', 'CXX', 'CGO_CFLAGS', 'CGO_CPPFLAGS', 'CGO_CXXFLAGS', 'CGO_LDFLAGS',
  'GOWORK', 'GOVERSION', 'GOEXPERIMENT', 'GOTOOLCHAIN', 'GOFLAGS',
];

const LOCAL_PKG_FILE_FIELDS = [
  'GoFiles', 'CgoFiles', 'TestGoFiles', 'XTestGoFiles', 'EmbedFiles',
  'SFiles', 'HFiles', 'CFiles', 'CXXFiles', 'MFiles', 'SwigFiles', 'SwigCXXFiles', 'SysoFiles',
];

const toPosix = (p) => String(p || '').replaceAll('\\', '/').replace(/^\.\//, '').replace(/\/+$/, '');
const sha256Buffer = (buf) => createHash('sha256').update(buf).digest('hex');
const sha256Json = (obj) => createHash('sha256').update(JSON.stringify(obj)).digest('hex');

function isWithinDir(targetAbs, baseAbs) {
  const rel = path.relative(baseAbs, targetAbs);
  return rel === '' || (!rel.startsWith('..') && !path.isAbsolute(rel));
}

function parseConcatenatedJson(text) {
  const objs = [];
  for (let i = 0; i < text.length; ) {
    while (i < text.length && text[i] !== '{') i++;
    if (i >= text.length) break;
    let depth = 0, inStr = false, esc = false;
    const start = i;
    for (; i < text.length; i++) {
      const ch = text[i];
      if (inStr) {
        if (esc) esc = false;
        else if (ch === '\\') esc = true;
        else if (ch === '"') inStr = false;
      } else if (ch === '"') inStr = true;
      else if (ch === '{') depth++;
      else if (ch === '}' && --depth === 0) {
        objs.push(JSON.parse(text.slice(start, i + 1)));
        i++;
        break;
      }
    }
  }
  return objs;
}

export function resolveDefaultBaseRef(cwd = process.cwd()) {
  for (const ref of ['origin/main', 'main', 'HEAD~1']) {
    try {
      execFileSync('git', ['rev-parse', '--verify', '--quiet', `${ref}^{commit}`], { cwd, stdio: 'ignore' });
      return ref;
    } catch {}
  }
  return null;
}

export function resolveVerifyGpuCacheDir(cwd = process.cwd(), env = process.env) {
  const override = String(env?.AMDL_VERIFY_GPU_CACHE_DIR || '').trim();
  if (override) return path.resolve(cwd, override);
  try {
    const commonDir = execFileSync('git', ['rev-parse', '--git-common-dir'], {
      cwd,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim();
    return commonDir ? path.resolve(cwd, commonDir, VERIFY_GPU_CACHE_DIRNAME) : null;
  } catch {
    return null;
  }
}

export function resolveExecutableInPath(cmd, env = process.env, cwd = process.cwd()) {
  const name = String(cmd || '').trim();
  if (!name) return null;
  const check = (candidate) => {
    try {
      const abs = path.resolve(cwd, candidate);
      if (!statSync(abs).isFile()) return null;
      if (process.platform !== 'win32') accessSync(abs, fsConstants.X_OK);
      return { resolvedPath: abs, realPath: realpathSync(abs) };
    } catch {
      return null;
    }
  };
  if (name.includes('/') || (process.platform === 'win32' && name.includes('\\'))) return check(name);
  for (const dir of String(env?.PATH || '').split(path.delimiter)) {
    if (!dir) continue;
    const hit = check(path.join(dir, name));
    if (hit) return hit;
  }
  return null;
}

function hashFileEntry(absPath) {
  let lst;
  try {
    lst = lstatSync(absPath);
  } catch (err) {
    if (err?.code === 'ENOENT') return { ok: true, kind: 'deleted' };
    return { ok: false, reason: `stat failed for ${absPath}: ${err.message}` };
  }
  if (lst.isSymbolicLink()) {
    try {
      const target = readlinkSync(absPath);
      const st = statSync(absPath);
      if (!st.isFile()) return { ok: false, reason: `symlink ${absPath} does not resolve to regular file` };
      return { ok: true, kind: 'symlink', target, exec: (st.mode & 0o111) !== 0, sha256: sha256Buffer(readFileSync(absPath)) };
    } catch (err) {
      return { ok: false, reason: `unreadable symlink ${absPath}: ${err.message}` };
    }
  }
  if (!lst.isFile()) return { ok: false, reason: `unsupported file type for ${absPath}` };
  try {
    return { ok: true, kind: 'file', exec: (lst.mode & 0o111) !== 0, sha256: sha256Buffer(readFileSync(absPath)) };
  } catch (err) {
    return { ok: false, reason: `read failed for ${absPath}: ${err.message}` };
  }
}

function hashDirectoryTree(rootDir, skipDirs = new Set(['.git', 'node_modules'])) {
  const entries = [];
  const walk = (curDir, prefix) => {
    const dirents = readdirSync(curDir, { withFileTypes: true }).sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    for (const d of dirents) {
      if (d.isDirectory() && skipDirs.has(d.name)) continue;
      const abs = path.join(curDir, d.name);
      const rel = prefix ? `${prefix}/${d.name}` : d.name;
      if (d.isDirectory()) {
        const sub = walk(abs, rel);
        if (!sub.ok) return sub;
      } else {
        const hashed = hashFileEntry(abs);
        if (!hashed.ok) return hashed;
        entries.push({ path: rel, ...hashed });
      }
    }
    return { ok: true };
  };
  const res = walk(rootDir, '');
  return res.ok ? { ok: true, entries } : res;
}

function readTrimmedIfExists(absPath) {
  try {
    return existsSync(absPath) ? readFileSync(absPath, 'utf8').trim() : null;
  } catch {
    return null;
  }
}

function extractStableVulkanSummary(stdout) {
  const kept = [];
  let section = '';
  for (const raw of String(stdout || '').split(/\r?\n/)) {
    const line = raw.trim();
    if (!line) continue;
    if (line.startsWith('Vulkan Instance Version:')) kept.push(line);
    else if (line.startsWith('Instance Layers:')) { section = 'layers'; kept.push(line); }
    else if (line === 'Devices:') { section = 'devices'; kept.push(line); }
    else if (/^(?:Instance Extensions|Groups|Presentable Surfaces):/.test(line)) section = 'other';
    else if (/^[-=]+$/.test(line)) continue;
    else if (section === 'layers') kept.push(line);
    else if (
      section === 'devices' &&
      (/^GPU\d+:$/.test(line) ||
        /^(?:apiVersion|driverVersion|vendorID|deviceID|deviceType|deviceName|driverID|driverName|driverInfo|conformanceVersion|deviceUUID|driverUUID)\s*=/.test(line))
    ) {
      kept.push(line);
    }
  }
  return kept;
}

export async function probeLocalGpuDriverEnv({ env = process.env } = {}) {
  const info = { platform: process.platform, arch: process.arch, release: os.release() };

  if (process.platform === 'linux') {
    let renderNodes = [];
    try {
      if (existsSync('/dev/dri')) {
        renderNodes = readdirSync('/dev/dri').filter((n) => /^renderD\d+$/.test(n)).sort();
      }
    } catch (err) {
      return { ok: false, reason: `unable to inspect /dev/dri: ${err.message}` };
    }
    if (renderNodes.length === 0) return { ok: false, reason: 'no /dev/dri/renderD* device' };

    info.drmDevices = renderNodes.map((node) => {
      const fields = {};
      for (const f of ['vendor', 'device', 'subsystem_vendor', 'subsystem_device', 'revision', 'uevent']) {
        const val = readTrimmedIfExists(path.join(`/sys/class/drm/${node}/device`, f));
        if (val !== null) fields[f] = val;
      }
      return { node, fields };
    });

    const driverVersions = {};
    for (const [k, p] of [
      ['nvidiaProc', '/proc/driver/nvidia/version'],
      ['nvidiaMod', '/sys/module/nvidia/version'],
      ['amdgpuMod', '/sys/module/amdgpu/version'],
      ['i915Mod', '/sys/module/i915/version'],
      ['xeMod', '/sys/module/xe/version'],
    ]) {
      const val = readTrimmedIfExists(p);
      if (val !== null) driverVersions[k] = val;
    }
    if (Object.keys(driverVersions).length > 0) info.driverVersions = driverVersions;

    const LINUX_ICD_LIB_DIRS = [
      '/usr/lib', '/usr/lib64', '/usr/lib/x86_64-linux-gnu', '/usr/lib/aarch64-linux-gnu',
      '/lib', '/lib64', '/lib/x86_64-linux-gnu', '/lib/aarch64-linux-gnu',
    ];
    const resolveVulkanIcdLibrary = (icdJsonPath, libPath) => {
      const raw = String(libPath || '').trim();
      if (!raw) return null;
      const candidates = raw.includes('/')
        ? [path.resolve(path.dirname(icdJsonPath), raw)]
        : [
            ...String(env.LD_LIBRARY_PATH || '').split(path.delimiter).filter(Boolean).map((d) => path.resolve(d, raw)),
            ...LINUX_ICD_LIB_DIRS.map((d) => path.join(d, raw)),
          ];
      for (const candidate of candidates) {
        try {
          const st = statSync(candidate, { bigint: true });
          if (!st.isFile()) continue;
          return {
            path: raw,
            realPath: realpathSync(candidate),
            size: Number(st.size),
            mtimeNs: String(st.mtimeNs),
            ino: String(st.ino),
          };
        } catch {}
      }
      return { path: raw, kind: 'unresolved' };
    };

    const icdEntries = [];
    const seenIcd = new Set();
    const recordIcd = (candidate) => {
      const abs = path.resolve(candidate);
      if (seenIcd.has(abs)) return;
      seenIcd.add(abs);
      if (!existsSync(abs)) { icdEntries.push({ path: abs, kind: 'missing' }); return; }
      try {
        const st = statSync(abs);
        if (st.isDirectory()) {
          for (const n of readdirSync(abs).filter((f) => f.endsWith('.json')).sort()) recordIcd(path.join(abs, n));
        } else if (st.isFile()) {
          const buf = readFileSync(abs);
          let library = null;
          try {
            const parsed = JSON.parse(buf.toString('utf8'));
            if (typeof parsed?.ICD?.library_path === 'string' && parsed.ICD.library_path.trim()) {
              library = resolveVulkanIcdLibrary(abs, parsed.ICD.library_path);
            }
          } catch {}
          icdEntries.push({ path: abs, kind: 'file', sha256: sha256Buffer(buf), ...(library ? { library } : {}) });
        }
      } catch (err) {
        icdEntries.push({ path: abs, kind: 'error', message: err.message });
      }
    };
    const xdgDataHome = env.XDG_DATA_HOME || path.join(os.homedir(), '.local/share');
    const xdgDataDirs = String(env.XDG_DATA_DIRS || '').trim().split(path.delimiter).filter(Boolean);
    for (const dir of [
      '/usr/share/vulkan/icd.d',
      '/etc/vulkan/icd.d',
      path.join(xdgDataHome, 'vulkan/icd.d'),
      ...xdgDataDirs.map((d) => path.join(d, 'vulkan/icd.d')),
    ]) {
      if (existsSync(dir)) recordIcd(dir);
    }
    for (const key of ['VK_ICD_FILENAMES', 'VK_DRIVER_FILES']) {
      for (const entry of String(env[key] || '').trim().split(path.delimiter).filter(Boolean)) recordIcd(entry);
    }
    icdEntries.sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
    info.vulkanIcds = icdEntries;

    const vkInfoBin = resolveExecutableInPath('vulkaninfo', env);
    if (vkInfoBin) {
      // `extractStableVulkanSummary` ignores Presentable Surfaces, so probe
      // `vulkaninfo --summary` without display-server variables. A stale
      // DISPLAY or WAYLAND_DISPLAY (common in Wayland/SSH subshells) makes
      // vulkaninfo fail trying to query window-system surfaces even when
      // headless Vulkan rendering succeeds.
      const vkEnv = { ...env };
      delete vkEnv.DISPLAY;
      delete vkEnv.WAYLAND_DISPLAY;
      delete vkEnv.WAYLAND_SOCKET;
      try {
        const { stdout } = await execFileAsync(vkInfoBin.resolvedPath, ['--summary'], {
          env: vkEnv,
          timeout: 5000,
          maxBuffer: 4 * 1024 * 1024,
        });
        const summary = extractStableVulkanSummary(stdout);
        if (!summary.some((line) => /^GPU\d+:$/.test(line))) {
          return { ok: false, reason: 'vulkaninfo --summary reported no GPU devices' };
        }
        info.vulkanSummary = summary;
      } catch (err) {
        return { ok: false, reason: `vulkaninfo --summary failed: ${err.message}` };
      }
    }

    const hasDrmMeta = info.drmDevices.some((d) => Object.keys(d.fields).length > 0);
    if (!hasDrmMeta && !info.vulkanSummary) {
      return { ok: false, reason: 'unable to fingerprint hardware GPU or driver state' };
    }
    return { ok: true, fingerprint: sha256Json(info) };
  }

  if (process.platform === 'darwin') {
    try {
      const [{ stdout: swVers }, { stdout: displays }] = await Promise.all([
        execFileAsync('sw_vers', [], { env, timeout: 5000 }),
        execFileAsync('system_profiler', ['SPDisplaysDataType'], { env, timeout: 10000, maxBuffer: 4 * 1024 * 1024 }),
      ]);
      if (!swVers.trim() || !displays.trim()) return { ok: false, reason: 'empty macOS GPU/OS profile' };
      info.swVers = swVers.trim();
      info.displays = displays.trim();
      return { ok: true, fingerprint: sha256Json(info) };
    } catch (err) {
      return { ok: false, reason: `macOS GPU probe failed: ${err.message}` };
    }
  }

  return { ok: false, reason: `unsupported platform for auto GPU cache: ${process.platform}` };
}

const MAX_WRAPPER_SCRIPT_BYTES = 64 * 1024;
const MAX_WRAPPER_DEPTH = 4;

function tokenizeShellLine(line) {
  const tokens = [];
  for (const m of line.matchAll(/(?:^|\s)(#.*)|((?:[^\s'"\\]|\\.|'[^']*'|"[^"\\]*(?:\\.[^"\\]*)*")+)/g)) {
    if (m[1]) break;
    tokens.push(m[2].replace(/'([^']*)'|"([^"\\]*(?:\\.[^"\\]*)*)"|\\(.)/g, (_, sq, dq, esc) =>
      sq ?? (dq !== undefined ? dq.replace(/\\(["\\$`])/g, '$1') : esc),
    ));
  }
  return tokens;
}

function readSmallShebangScript(absPath) {
  try {
    const st = statSync(absPath);
    if (!st.isFile() || st.size === 0 || st.size > MAX_WRAPPER_SCRIPT_BYTES) return null;
    const buf = readFileSync(absPath);
    return buf.length >= 2 && buf[0] === 0x23 && buf[1] === 0x21 ? buf.toString('utf8') : null;
  } catch {
    return null;
  }
}

function extractWrapperExecTargets(scriptText, scriptDir) {
  const vars = new Map();
  const targets = new Set();
  const expand = (s) => {
    const out = s.replace(/\$(?:\{([A-Za-z_]\w*)\}|([A-Za-z_]\w*))/g, (m, a, b) => vars.get(a || b) ?? m);
    return /[$`]/.test(out) ? null : out;
  };
  const record = (raw) => {
    const p = expand(raw);
    if (p && (p.startsWith('/') || p.startsWith('./') || p.startsWith('../'))) targets.add(path.resolve(scriptDir, p));
  };
  for (const rawLine of scriptText.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith('#')) continue;
    const assign = /^(?:(?:export|local|readonly)\s+)?([A-Za-z_]\w*)=(.+)$/.exec(line);
    if (assign) {
      if (/^["']?\$\(dirname\b/.test(assign[2])) vars.set(assign[1], scriptDir);
      else {
        const toks = tokenizeShellLine(assign[2]);
        const val = toks.length === 1 ? expand(toks[0]) : null;
        if (val !== null) vars.set(assign[1], val);
      }
      continue;
    }
    const toks = tokenizeShellLine(line);
    let cmdIdx = 0;
    while (cmdIdx < toks.length && /^[A-Za-z_]\w*=/.test(toks[cmdIdx])) cmdIdx++;
    const execIdx = toks[cmdIdx] === 'exec'
      ? cmdIdx
      : toks.findIndex((t, i) => t === 'exec' && i > 0 && (toks[i - 1] === 'then' || toks[i - 1] === '&&' || toks[i - 1] === '||' || toks[i - 1].endsWith(';')));
    if (execIdx !== -1) {
      let i = execIdx + 1;
      while (i < toks.length) {
        if (toks[i] === '-c' || toks[i] === '-l') { i++; continue; }
        if (toks[i] === '-a') { i += 2; continue; }
        if (toks[i] === '--') { i++; break; }
        break;
      }
      if (toks[i] === 'env' || toks[i] === '/usr/bin/env') {
        for (i++; i < toks.length && (toks[i].includes('=') || toks[i].startsWith('-')); i++);
      }
      if (i < toks.length) record(toks[i]);
    } else if (cmdIdx < toks.length && toks.some((t) => t === '$@' || t === '$*')) {
      record(toks[cmdIdx]);
    }
  }
  return [...targets].sort();
}

function hashSiblingMotionLintSrc(realPath) {
  const siblingSrc = path.join(path.dirname(realPath), 'motion-lint-src');
  if (!existsSync(siblingSrc)) return { ok: true, srcHash: null };
  try {
    if (!statSync(siblingSrc).isDirectory()) return { ok: true, srcHash: null };
    const tree = hashDirectoryTree(siblingSrc);
    return tree.ok ? { ok: true, srcHash: sha256Json(tree.entries) } : { ok: false, reason: `unable to hash motion-lint-src: ${tree.reason}` };
  } catch (err) {
    return { ok: false, reason: `unable to inspect motion-lint-src: ${err.message}` };
  }
}

function inspectScriptWrapper(startRealPath, { includeSelf = false, hashLargeTargets = false, includeSiblingMotionLintSrc = false } = {}) {
  const startText = readSmallShebangScript(startRealPath);
  if (startText === null) return { ok: true, fingerprint: null };
  const selfEntry = includeSelf ? hashFileEntry(startRealPath) : null;
  if (selfEntry && !selfEntry.ok) return selfEntry;

  const visited = new Set([startRealPath]);
  const targets = [];
  const walk = (scriptPath, scriptText, depth) => {
    if (depth >= MAX_WRAPPER_DEPTH) return { ok: true };
    for (const candidate of extractWrapperExecTargets(scriptText, path.dirname(scriptPath))) {
      let realTarget = candidate;
      let exists = false;
      try { realTarget = realpathSync(candidate); exists = true; } catch {}
      if (visited.has(realTarget)) continue;
      visited.add(realTarget);
      if (!exists) { targets.push({ path: candidate, kind: 'missing' }); continue; }
      let st;
      try { st = statSync(realTarget); } catch { targets.push({ path: candidate, realPath: realTarget, kind: 'unreadable' }); continue; }
      if (!st.isFile()) continue;
      const nestedText = readSmallShebangScript(realTarget);
      const fileInfo = (hashLargeTargets || nestedText !== null || st.size <= MAX_WRAPPER_SCRIPT_BYTES)
        ? hashFileEntry(realTarget)
        : { ok: true, kind: 'binary-stat', size: st.size, mtimeMs: Math.trunc(st.mtimeMs) };
      if (!fileInfo.ok) return fileInfo;
      let srcHash = null;
      if (includeSiblingMotionLintSrc) {
        const src = hashSiblingMotionLintSrc(realTarget);
        if (!src.ok) return src;
        srcHash = src.srcHash;
      }
      targets.push({ path: candidate, realPath: realTarget, file: fileInfo, srcHash });
      if (nestedText !== null) {
        const sub = walk(realTarget, nestedText, depth + 1);
        if (!sub.ok) return sub;
      }
    }
    return { ok: true };
  };
  const walked = walk(startRealPath, startText, 0);
  return walked.ok ? { ok: true, fingerprint: { self: selfEntry, targets } } : walked;
}

export async function probeLocalToolsEnv({ cwd = process.cwd(), goBin = 'go', goBuildFlags = [], env = process.env } = {}) {
  const probeVersion = async (cmd, args, label) => {
    const resolved = resolveExecutableInPath(cmd, env, cwd);
    if (!resolved) return { ok: false, reason: `${label} not found: ${cmd}` };
    try {
      const { stdout } = await execFileAsync(resolved.resolvedPath, args, { cwd, env, timeout: 5000 });
      return { ok: true, resolvedPath: resolved.resolvedPath, realPath: resolved.realPath, version: stdout.split(/\r?\n/)[0]?.trim() || '' };
    } catch (err) {
      return { ok: false, reason: `${label} version failed: ${err.message}` };
    }
  };

  const [goInfo, bashInfo] = await Promise.all([
    probeVersion(goBin, ['version'], 'go'),
    probeVersion('bash', ['--version'], 'bash'),
  ]);
  for (const res of [goInfo, bashInfo]) {
    if (!res.ok) return res;
  }

  const goWrapper = inspectScriptWrapper(goInfo.realPath, { includeSelf: true });
  if (!goWrapper.ok) return { ok: false, reason: `unable to inspect go wrapper: ${goWrapper.reason}` };

  const motionLint = resolveExecutableInPath('motion-lint', env, cwd);
  if (!motionLint) return { ok: false, reason: 'motion-lint not found in PATH' };
  const motionLintFile = hashFileEntry(motionLint.realPath);
  if (!motionLintFile.ok) return { ok: false, reason: `unable to hash motion-lint: ${motionLintFile.reason}` };
  const motionLintSrc = hashSiblingMotionLintSrc(motionLint.realPath);
  if (!motionLintSrc.ok) return motionLintSrc;
  const motionLintWrapper = inspectScriptWrapper(motionLint.realPath, {
    includeSelf: false, hashLargeTargets: true, includeSiblingMotionLintSrc: true,
  });
  if (!motionLintWrapper.ok) return { ok: false, reason: `unable to inspect motion-lint wrapper: ${motionLintWrapper.reason}` };

  let nodeRealPath = process.execPath;
  try { nodeRealPath = realpathSync(process.execPath); } catch {}

  return {
    ok: true,
    fingerprint: sha256Json({
      go: { ...goInfo, buildFlags: goBuildFlags, wrapper: goWrapper.fingerprint },
      node: { realPath: nodeRealPath, version: process.version },
      bash: bashInfo,
      motionLint: { ...motionLint, file: motionLintFile, srcHash: motionLintSrc.srcHash, wrapper: motionLintWrapper.fingerprint },
    }),
  };
}

export async function listVerifyGpuGoDeps({ cwd = process.cwd(), goBin = 'go', goBuildFlags = [], env = process.env } = {}) {
  try {
    const [envRes, listRes] = await Promise.all([
      execFileAsync(
        goBin,
        ['env', '-json', ...GO_ENV_FINGERPRINT_KEYS, 'GOMODCACHE', 'GOROOT'],
        { cwd, env, timeout: 15000, maxBuffer: 4 * 1024 * 1024 },
      ),
      execFileAsync(
        goBin,
        ['list', ...goBuildFlags, '-json', '-deps', '-test', './apps/desktop', './apps/desktop/internal/app', './apps/desktop/internal/ui/...'],
        { cwd, env, timeout: 30000, maxBuffer: 64 * 1024 * 1024 },
      ),
    ]);
    const packages = parseConcatenatedJson(listRes.stdout);
    if (packages.length === 0) return { ok: false, reason: 'go list returned no packages' };
    return { ok: true, goEnv: JSON.parse(envRes.stdout), packages };
  } catch (err) {
    return { ok: false, reason: `go list/env failed: ${err.message}` };
  }
}

function collectExternalDeps(packages, { repoRootReal, goRootReal, goModCacheReal }) {
  const records = [];
  const localModDirs = new Set();
  const seenPkgDirs = new Set();

  for (const pkg of packages) {
    if (!pkg?.ImportPath) continue;
    let dirReal = '';
    if (pkg.Dir) {
      try { dirReal = realpathSync(pkg.Dir); } catch {
        return { ok: false, reason: `dependency package dir unreadable: ${pkg.Dir}` };
      }
    }
    if (dirReal && (isWithinDir(dirReal, repoRootReal) || (goRootReal && isWithinDir(dirReal, goRootReal)))) {
      continue;
    }

    const mod = pkg.Module || null;
    records.push({
      importPath: pkg.ImportPath,
      modulePath: mod?.Path || '',
      moduleVersion: mod?.Version || '',
      replacePath: mod?.Replace?.Path || '',
      replaceVersion: mod?.Replace?.Version || '',
    });

    const inModCache = Boolean(dirReal && goModCacheReal && isWithinDir(dirReal, goModCacheReal));
    if (dirReal && !inModCache && !seenPkgDirs.has(dirReal)) {
      seenPkgDirs.add(dirReal);
      const names = new Set();
      for (const field of LOCAL_PKG_FILE_FIELDS) {
        for (const f of pkg[field] || []) names.add(f);
      }
      const files = [];
      for (const name of [...names].sort()) {
        const hashed = hashFileEntry(path.join(dirReal, name));
        if (!hashed.ok) return hashed;
        files.push({ name, ...hashed });
      }
      records.push({ localPkgDir: dirReal, files });
      if (mod?.Dir) {
        try { localModDirs.add(realpathSync(mod.Dir)); } catch {
          return { ok: false, reason: `local dependency module dir unreadable: ${mod.Dir}` };
        }
      }
    }
  }

  for (const modDir of [...localModDirs].sort()) {
    for (const meta of ['go.mod', 'go.sum']) {
      const abs = path.join(modDir, meta);
      if (existsSync(abs)) {
        const hashed = hashFileEntry(abs);
        if (!hashed.ok) return hashed;
        records.push({ localModFile: abs, ...hashed });
      }
    }
  }

  records.sort((a, b) => {
    const ka = JSON.stringify(a), kb = JSON.stringify(b);
    return ka < kb ? -1 : ka > kb ? 1 : 0;
  });
  return { ok: true, records };
}

export async function computeVerifyGpuSnapshot({
  cwd = process.cwd(),
  goBin = undefined,
  goBuildFlags = undefined,
  env = process.env,
  baseRef = undefined,
  listGoDeps = listVerifyGpuGoDeps,
  probeGpuEnv = probeLocalGpuDriverEnv,
  probeTools = probeLocalToolsEnv,
  probeFonts = probePinnedFontEnv,
} = {}) {
  let allowDesktopDiff;
  let minDiffCoverage;
  try {
    allowDesktopDiff = canonicalizeGpuDiffAllowList(parseGpuDiffAllowList(env.AMDL_GPU_DIFF_ALLOW || ''));
    minDiffCoverage = parseGpuDiffMinCoverage(env.AMDL_GPU_DIFF_MIN_COV, { allowZero: false }).value;
  } catch (err) {
    return { ok: false, reason: err.message };
  }

  const rawGoBin = goBin ?? (env.GO || 'go');
  const resolvedGoBin = rawGoBin.includes('/') || (process.platform === 'win32' && rawGoBin.includes('\\'))
    ? path.resolve(cwd, rawGoBin)
    : rawGoBin;
  const resolvedGoBuildFlags =
    goBuildFlags ?? String(env.GO_BUILD_FLAGS ?? '-trimpath').trim().split(/\s+/).filter(Boolean);

  let repoRootReal;
  try {
    const top = execFileSync('git', ['rev-parse', '--show-toplevel'], { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
    if (!top) return { ok: false, reason: 'git top-level directory unavailable' };
    repoRootReal = realpathSync(top);
  } catch (err) {
    return { ok: false, reason: `git top-level unavailable: ${err.message}` };
  }

  const resolvedBaseRef = baseRef === undefined ? resolveDefaultBaseRef(cwd) : baseRef;
  if (!resolvedBaseRef) return { ok: false, reason: 'no baseline ref available' };
  let baseSha = '';
  try {
    baseSha = execFileSync('git', ['rev-parse', '--verify', `${resolvedBaseRef}^{commit}`], {
      cwd,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim();
  } catch {
    return { ok: false, reason: `unable to resolve baseline ref ${resolvedBaseRef}` };
  }
  if (!/^[0-9a-f]{40}$/i.test(baseSha)) return { ok: false, reason: `invalid baseline SHA for ${resolvedBaseRef}` };

  const uiTreeFingerprint = computeWorkingTreeUiGpuFingerprint(cwd);
  if (!uiTreeFingerprint || !/^[0-9a-f]{64}$/i.test(uiTreeFingerprint)) {
    return { ok: false, reason: 'unable to compute ui-tree fingerprint' };
  }

  const [depsRes, gpuRes, toolsRes, fontsRes] = await Promise.all([
    Promise.resolve(listGoDeps({ cwd: repoRootReal, goBin: resolvedGoBin, goBuildFlags: resolvedGoBuildFlags, env })),
    Promise.resolve(probeGpuEnv({ env })),
    Promise.resolve(probeTools({ cwd: repoRootReal, goBin: resolvedGoBin, goBuildFlags: resolvedGoBuildFlags, env })),
    probeFonts({ repoDir: repoRootReal, locale: 'en', env }),
  ]);
  if (!depsRes?.ok) return { ok: false, reason: depsRes?.reason || 'go dependency probe failed' };
  if (!gpuRes?.ok) return { ok: false, reason: gpuRes?.reason || 'GPU/driver probe failed' };
  if (!toolsRes?.ok) return { ok: false, reason: toolsRes?.reason || 'tool environment probe failed' };
  if (!fontsRes?.ok || !fontsRes.fingerprint) return { ok: false, reason: fontsRes?.reason || 'pinned font environment probe failed' };

  const inRepoPkgDirs = new Set();
  for (const pkg of depsRes.packages || []) {
    if (!pkg?.Dir) continue;
    let dirReal;
    try { dirReal = realpathSync(pkg.Dir); } catch {
      return { ok: false, reason: `package dir unreadable: ${pkg.Dir}` };
    }
    if (isWithinDir(dirReal, repoRootReal)) inRepoPkgDirs.add(toPosix(path.relative(repoRootReal, dirReal)));
  }

  let lsFilesRaw = '';
  try {
    lsFilesRaw = execFileSync('git', ['ls-files', '-z', '--cached', '--others', '--exclude-standard'], {
      cwd: repoRootReal,
      encoding: 'utf8',
      maxBuffer: 32 * 1024 * 1024,
      stdio: ['ignore', 'pipe', 'ignore'],
    });
  } catch (err) {
    return { ok: false, reason: `git ls-files failed: ${err.message}` };
  }

  const selectedFiles = new Set();
  const inPkgDir = (rel) => {
    for (const dir of inRepoPkgDirs) {
      if (dir === '' ? !rel.includes('/') : rel.startsWith(`${dir}/`)) return true;
    }
    return false;
  };
  for (const rawRel of lsFilesRaw.split('\0')) {
    const rel = toPosix(rawRel);
    if (rel && (rel.startsWith('apps/desktop/') || isUiGpuStampFile(rel) || GATE_PROBE_CONFIG_FILES.has(rel) || inPkgDir(rel))) {
      selectedFiles.add(rel);
    }
  }
  for (const extraRel of ['go.work', 'go.work.sum']) {
    if (existsSync(path.join(repoRootReal, extraRel))) selectedFiles.add(extraRel);
  }
  const fontsDir = path.join(repoRootReal, 'apps/desktop/internal/ui/fonts');
  if (existsSync(fontsDir)) {
    try {
      const walkFonts = (dir, prefix) => {
        for (const d of readdirSync(dir, { withFileTypes: true })) {
          const rel = `${prefix}/${d.name}`;
          if (d.isDirectory()) walkFonts(path.join(dir, d.name), rel);
          else selectedFiles.add(rel);
        }
      };
      walkFonts(fontsDir, 'apps/desktop/internal/ui/fonts');
    } catch (err) {
      return { ok: false, reason: `unable to scan UI fonts dir: ${err.message}` };
    }
  }

  const repoFiles = [];
  for (const rel of [...selectedFiles].sort()) {
    const hashed = hashFileEntry(path.join(repoRootReal, rel));
    if (!hashed.ok) return { ok: false, reason: hashed.reason };
    repoFiles.push({ path: rel, ...hashed });
  }

  let externalGoWork = null;
  const goWorkPath = String(depsRes.goEnv?.GOWORK || '').trim();
  if (goWorkPath && goWorkPath !== 'off') {
    const absGoWork = path.resolve(repoRootReal, goWorkPath);
    const hashed = hashFileEntry(absGoWork);
    if (!hashed.ok) return { ok: false, reason: `GOWORK unreadable: ${hashed.reason}` };
    const sumPath = `${absGoWork}.sum`;
    const sumHashed = existsSync(sumPath) ? hashFileEntry(sumPath) : null;
    if (sumHashed && !sumHashed.ok) return { ok: false, reason: sumHashed.reason };
    externalGoWork = { path: absGoWork, file: hashed, sum: sumHashed };
  }

  const safeReal = (p) => {
    if (!p) return '';
    try { return realpathSync(p); } catch { return path.resolve(p); }
  };
  const externalDeps = collectExternalDeps(depsRes.packages || [], {
    repoRootReal,
    goRootReal: safeReal(depsRes.goEnv?.GOROOT),
    goModCacheReal: safeReal(depsRes.goEnv?.GOMODCACHE),
  });
  if (!externalDeps.ok) return { ok: false, reason: externalDeps.reason };

  const goEnv = Object.fromEntries(GO_ENV_FINGERPRINT_KEYS.map((k) => [k, depsRes.goEnv?.[k] ?? '']));
  const envSnapshot = Object.fromEntries(
    GPU_CACHE_ENV_KEYS.map((k) => {
      if (k === 'AMDL_GPU_DIFF_ALLOW') return [k, allowDesktopDiff.join(',')];
      if (k === 'AMDL_GPU_DIFF_MIN_COV') return [k, String(minDiffCoverage)];
      if (k === 'AMDL_SKIP_GPU_TESTS' || k === 'AMDL_SKIP_GPU_BANDING') return [k, String(env[k] || '')];
      return [k, Object.prototype.hasOwnProperty.call(env, k) ? String(env[k]) : null];
    }),
  );

  const key = sha256Json({
    schema: VERIFY_GPU_CACHE_SCHEMA,
    baseRef: resolvedBaseRef,
    baseSha,
    uiTreeFingerprint,
    policy: { minDiffCoverage, allowDesktopDiff },
    goBuildFlags: resolvedGoBuildFlags,
    goEnv,
    env: envSnapshot,
    gpuEnv: gpuRes.fingerprint,
    toolsEnv: toolsRes.fingerprint,
    fontsEnv: fontsRes.fingerprint,
    repoFiles,
    externalGoWork,
    externalDeps: externalDeps.records,
  });

  return {
    ok: true,
    key,
    baseRef: resolvedBaseRef,
    baseSha,
    uiTreeFingerprint,
    minDiffCoverage,
    allowDesktopDiff,
    repoRoot: repoRootReal,
    fontsFingerprint: fontsRes.enabled ? fontsRes.fingerprint : null,
  };
}

export function parseGpuBandingResult(output, outDir = null, { requireArtifacts = false, minScenes = MIN_GPU_BANDING_SCENES } = {}) {
  const text = String(output || '');
  const doneLines = text.split(/\r?\n/).map((l) => l.trim()).filter((l) => l.startsWith('ui-preview [DONE]'));
  if (doneLines.length === 0 || !/\blint_failures=0\b/.test(doneLines.at(-1)) || doneLines.some((l) => /\blint_failures=[1-9]\d*\b/.test(l))) {
    return { ok: false, scenesCount: 0, reason: 'missing ui-preview [DONE] with lint_failures=0' };
  }
  if (/motion-lint \[FAIL\]/.test(text)) {
    return { ok: false, scenesCount: 0, reason: 'motion-lint reported failure' };
  }

  const captured = new Map();
  const lintPassed = new Set();
  let curLintScene = null;
  for (const rawLine of text.split(/\r?\n/)) {
    const line = rawLine.trim();
    const previewMatch = /^preview \[OK\]\s+(banding-\S+)\s*\|.*\|\s*([^|]+?)\s*\|\s*\d+ms$/.exec(line);
    if (previewMatch) {
      const [, id, renderer] = previewMatch;
      if (!isHardwareRenderer(renderer)) {
        return { ok: false, scenesCount: captured.size, reason: `banding scene ${id} did not render on hardware GPU (${renderer})` };
      }
      captured.set(id, renderer.trim());
      continue;
    }
    const lintHeader = /^=== motion-lint:\s+(banding-\S+)\s+===$/.exec(line);
    if (lintHeader) {
      curLintScene = lintHeader[1];
      continue;
    }
    if (curLintScene && /^motion-lint \[(?:PASS|WARN)\]/.test(line)) {
      lintPassed.add(curLintScene);
      curLintScene = null;
    }
  }

  if (captured.size < minScenes) {
    return { ok: false, scenesCount: captured.size, reason: `expected at least ${minScenes} banding scenes, observed ${captured.size}` };
  }
  for (const id of captured.keys()) {
    if (!lintPassed.has(id)) {
      return { ok: false, scenesCount: captured.size, reason: `banding scene ${id} missing motion-lint pass` };
    }
  }

  const manifestPath = outDir ? path.join(outDir, 'manifest.json') : null;
  const hasArtifacts = Boolean(manifestPath && existsSync(manifestPath));
  if (requireArtifacts && !hasArtifacts) {
    return { ok: false, scenesCount: captured.size, reason: 'banding manifest.json artifact missing' };
  }
  if (hasArtifacts) {
    try {
      const manifest = JSON.parse(readFileSync(manifestPath, 'utf8'));
      const scenes = Array.isArray(manifest?.scenes) ? manifest.scenes : [];
      if (scenes.length !== captured.size || new Set(scenes.map((sc) => sc.id)).size !== captured.size) {
        return { ok: false, scenesCount: scenes.length, reason: `manifest scene count mismatch (${scenes.length} vs ${captured.size})` };
      }
      for (const sc of scenes) {
        if (!sc?.id || !captured.has(sc.id)) {
          return { ok: false, scenesCount: scenes.length, reason: `unexpected or missing scene in manifest: ${sc?.id || ''}` };
        }
        const sceneDir = path.join(outDir, sc.id);
        const meta = JSON.parse(readFileSync(path.join(sceneDir, 'meta.json'), 'utf8'));
        if (meta.scene_id !== sc.id || !(Number(meta.frames) >= 1) || !isHardwareRenderer(meta.renderer)) {
          return { ok: false, scenesCount: scenes.length, reason: `invalid banding meta.json for ${sc.id}` };
        }
        const report = JSON.parse(readFileSync(path.join(sceneDir, 'lint-artifacts', 'report.json'), 'utf8'));
        if (!(Number(report.frameCount) >= 1) || !['PASS', 'WARN'].includes(report.status)) {
          return { ok: false, scenesCount: scenes.length, reason: `invalid motion-lint report.json for ${sc.id}` };
        }
      }
    } catch (err) {
      return { ok: false, scenesCount: captured.size, reason: `banding artifacts invalid: ${err.message}` };
    }
  }

  return { ok: true, scenesCount: captured.size };
}

export function isValidVerifiedGpuCacheEntry(entry, expectedSnapshot = null) {
  if (!entry || typeof entry !== 'object') return false;
  if (entry.version !== 1 || entry.schema !== VERIFY_GPU_CACHE_SCHEMA) return false;
  if (typeof entry.key !== 'string' || !/^[0-9a-f]{64}$/.test(entry.key)) return false;
  if (entry.status !== 'passed' || entry.complete !== true || entry.degraded !== false || entry.skipped !== false) return false;
  if (!isHardwareRenderer(entry.gpu)) return false;
  if (typeof entry.baseRef !== 'string' || !entry.baseRef.trim()) return false;
  if (typeof entry.baseSha !== 'string' || !/^[0-9a-f]{40}$/i.test(entry.baseSha)) return false;
  if (typeof entry.uiTreeFingerprint !== 'string' || !/^[0-9a-f]{64}$/i.test(entry.uiTreeFingerprint)) return false;
  if (typeof entry.verifiedAt !== 'string' || !entry.verifiedAt.trim()) return false;

  const c = entry.checks;
  if (!c || c.gpuMotion !== 'passed' || c.gpuBanding !== 'passed' || c.gpuVisualDiff !== 'passed') return false;
  if (c.gpuVisualDiffMode !== 'base-vs-head' || !Number.isInteger(c.gpuVisualDiffScenes) || c.gpuVisualDiffScenes < DESKTOP_SCENE_KINDS.length || c.gpuVisualDiffFail !== 0) {
    return false;
  }
  const { gpuVisualDiffPass: pass, gpuVisualDiffNew: added, gpuVisualDiffIgnored: ignored } = c;
  if (c.gpuVisualDiffChanged !== 0 || ![pass, added, ignored].every((n) => Number.isInteger(n) && n >= 0) ||
      pass < 1 || pass + added + ignored !== c.gpuVisualDiffScenes) return false;
  if (!Number.isInteger(c.gpuBandingScenes) || c.gpuBandingScenes < MIN_GPU_BANDING_SCENES) return false;
  if (entry.minDiffCoverage !== undefined && !isValidMinDiffCoverage(entry.minDiffCoverage)) return false;
  const entryAllow = entry.allowDesktopDiff === undefined ? undefined : normalizeStoredAllowList(entry.allowDesktopDiff);
  if (entryAllow === null || (ignored > 0 && !entryAllow?.length)) return false;
  if (expectedSnapshot) {
    if (!expectedSnapshot.ok || entry.key !== expectedSnapshot.key || entry.baseRef !== expectedSnapshot.baseRef ||
        entry.baseSha !== expectedSnapshot.baseSha || entry.uiTreeFingerprint !== expectedSnapshot.uiTreeFingerprint) {
      return false;
    }
    if (expectedSnapshot.minDiffCoverage !== undefined &&
        (!isValidMinDiffCoverage(expectedSnapshot.minDiffCoverage) ||
         (entry.minDiffCoverage !== undefined && entry.minDiffCoverage !== expectedSnapshot.minDiffCoverage))) {
      return false;
    }
    if (entryAllow !== undefined && Array.isArray(expectedSnapshot.allowDesktopDiff) &&
        !sameStringArray(entryAllow, canonicalizeGpuDiffAllowList(expectedSnapshot.allowDesktopDiff))) {
      return false;
    }
  }
  return true;
}

export function readVerifiedGpuCacheEntry(cacheDir, snapshot, { stamps = null } = {}) {
  if (!cacheDir || !snapshot?.ok || !snapshot.key) return null;
  const entryPath = path.join(cacheDir, `${snapshot.key}.json`);
  if (!existsSync(entryPath)) return null;
  let parsed;
  try { parsed = JSON.parse(readFileSync(entryPath, 'utf8')); } catch { return null; }
  if (!isValidVerifiedGpuCacheEntry(parsed, snapshot)) return null;
  if (Array.isArray(stamps)) {
    if (snapshot.minDiffCoverage !== undefined && parsed.minDiffCoverage !== snapshot.minDiffCoverage) return null;
    if (Array.isArray(snapshot.allowDesktopDiff) && !Array.isArray(parsed.allowDesktopDiff)) return null;
    const matched = stamps.find((s) =>
      stampMatchesVerifySnapshot(s, snapshot, { expectedGpu: parsed.gpu, expectedVerifiedAt: parsed.verifiedAt }),
    );
    if (!matched) return null;
  }
  return parsed;
}

export function invalidateVerifiedGpuCacheEntry(cacheDir, key) {
  if (!cacheDir || typeof key !== 'string' || !/^[0-9a-f]{64}$/.test(key)) return false;
  const entryPath = path.join(cacheDir, `${key}.json`);
  if (!existsSync(entryPath)) return false;
  try {
    rmSync(entryPath, { force: true });
    return true;
  } catch {
    return false;
  }
}

export function invalidateVerifiedGpuCacheByUiFingerprint(cacheDir, uiTreeFingerprint) {
  if (!cacheDir || typeof uiTreeFingerprint !== 'string' || !/^[0-9a-f]{64}$/i.test(uiTreeFingerprint) || !existsSync(cacheDir)) {
    return 0;
  }
  let removed = 0;
  try {
    for (const name of readdirSync(cacheDir)) {
      if (!/^[0-9a-f]{64}\.json$/.test(name)) continue;
      const entryPath = path.join(cacheDir, name);
      try {
        if (JSON.parse(readFileSync(entryPath, 'utf8'))?.uiTreeFingerprint === uiTreeFingerprint) {
          rmSync(entryPath, { force: true });
          removed++;
        }
      } catch {}
    }
  } catch {}
  return removed;
}

const CACHE_READ_WAIT_BUFFER = new Int32Array(new SharedArrayBuffer(4));

function hasValidExistingCacheEntry(finalPath, entry, { sleep = null } = {}) {
  let raw = null;
  for (let attempt = 1; attempt <= 4; attempt++) {
    try {
      raw = readFileSync(finalPath, 'utf8');
      break;
    } catch (err) {
      if (!TRANSIENT_RENAME_ERROR_CODES.has(err?.code) || attempt >= 4) return false;
      if (sleep) sleep(5 * attempt);
      else Atomics.wait(CACHE_READ_WAIT_BUFFER, 0, 0, 5 * attempt);
    }
  }
  if (raw === null) return false;
  let existing;
  try {
    existing = JSON.parse(raw);
  } catch {
    return false;
  }
  if (!isValidVerifiedGpuCacheEntry(existing, {
    ok: true,
    key: entry.key,
    baseRef: entry.baseRef,
    baseSha: entry.baseSha,
    uiTreeFingerprint: entry.uiTreeFingerprint,
    ...(entry.minDiffCoverage !== undefined ? { minDiffCoverage: entry.minDiffCoverage } : {}),
    ...(entry.allowDesktopDiff !== undefined ? { allowDesktopDiff: entry.allowDesktopDiff } : {}),
  })) {
    return false;
  }
  if (entry.minDiffCoverage !== undefined && existing.minDiffCoverage !== entry.minDiffCoverage) return false;
  if (Array.isArray(entry.allowDesktopDiff) && !Array.isArray(existing.allowDesktopDiff)) return false;
  return true;
}

export function writeVerifiedGpuCacheEntry(
  cacheDir,
  entry,
  { rename = renameSync, sleep, maxAttempts, baseDelayMs, maxDelayMs } = {},
) {
  if (!cacheDir || !isValidVerifiedGpuCacheEntry(entry)) return false;
  let tmpPath = null;
  let renamed = false;
  try {
    mkdirSync(cacheDir, { recursive: true });
    const finalPath = path.join(cacheDir, `${entry.key}.json`);
    tmpPath = path.join(cacheDir, `.tmp-${entry.key.slice(0, 16)}-${process.pid}-${randomBytes(6).toString('hex')}.json`);
    writeFileSync(tmpPath, JSON.stringify(entry, null, 2) + '\n', 'utf8');
    try {
      renameReplaceSync(tmpPath, finalPath, {
        rename,
        ...(sleep ? { sleep } : {}),
        ...(maxAttempts !== undefined ? { maxAttempts } : {}),
        ...(baseDelayMs !== undefined ? { baseDelayMs } : {}),
        ...(maxDelayMs !== undefined ? { maxDelayMs } : {}),
      });
      renamed = true;
    } catch (err) {
      if (!TRANSIENT_RENAME_ERROR_CODES.has(err?.code) || !hasValidExistingCacheEntry(finalPath, entry, { sleep })) {
        return false;
      }
    }
    try {
      const files = readdirSync(cacheDir)
        .filter((name) => /^[0-9a-f]{64}\.json$/.test(name))
        .map((name) => {
          const abs = path.join(cacheDir, name);
          try { return { abs, mtimeMs: statSync(abs).mtimeMs }; } catch { return null; }
        })
        .filter(Boolean)
        .sort((a, b) => b.mtimeMs - a.mtimeMs);
      for (const stale of files.slice(MAX_CACHED_ENTRIES)) rmSync(stale.abs, { force: true });
    } catch {}
    return true;
  } catch {
    return false;
  } finally {
    if (tmpPath && !renamed) {
      try { rmSync(tmpPath, { force: true }); } catch {}
    }
  }
}
