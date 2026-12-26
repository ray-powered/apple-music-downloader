#!/usr/bin/env node
// Hardware-GPU Base-vs-Head Visual, Layout, Accessibility & Coverage Diff Gate for AMDL.
//
// Compiles Base and Head test binaries IN PARALLEL, renders the exhaustive
// auto-discovering desktop + interactive-action + responsive-roundtrip matrix
// sequentially on the local hardware GPU (zero GPU contention), and checks:
//   1. Exact GPU pixels (with 3-up Base | Head | Diff PNG generation)
//   2. Every visible control's DIP bounds & key text boxes (0.5 DIP precision)
//   3. Full accessibility tree & rendered text list + separated state-only counts
//   4. Same-revision roundtrip & modal/scroll-return self-parity + geometry invariants
//   5. Real Go compiler statement coverage (-coverprofile) + changed-line coverage
//      audit (proving which touched UI lines actually executed on the GPU!)
//
// Zero checked-in golden PNGs. Zero external npm dependencies.
import { execFileSync, spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import {
  copyFileSync,
  existsSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  realpathSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { deflateSync, inflateSync } from 'node:zlib';

const PROBE_UI_REL_DIR = 'apps/desktop/internal/ui';
const PROBE_ENTRY_REL_PATH = `${PROBE_UI_REL_DIR}/gpu_visual_diff_test.go`;
const PROBE_FILE_RE = /^gpu_visual_diff.*_test\.go$/;
const MV_PROBE_REL_PATH = `${PROBE_UI_REL_DIR}/gpu_visual_diff_mv_test.go`;
const MV_FEATURE_MARKER = `${PROBE_UI_REL_DIR}/video_detail.go`;
const PROBE_TEST_REGEX = '^TestGPUVisualDiffProbe$';
const PROBE_STRIPPED_ENV = [
  'AMDL_SKIP_GPU_TESTS', 'AMDL_SKIP_GPU_BANDING', 'AMDL_VISUAL_PROOF_DIR',
  'MYGO_LOCALE', 'BROWSER_DEFAULT_THEME',
];
const cleanProbeEnv = () => Object.fromEntries(
  [...Object.keys(process.env).filter((k) => k.startsWith('AMDL_GPU_DIFF_')), ...PROBE_STRIPPED_ENV].map((k) => [k, undefined]),
);
const goBin = () => process.env.GO || 'go';
const goBuildFlags = () => (process.env.GO_BUILD_FLAGS ?? '-trimpath').trim().split(/\s+/).filter(Boolean);

// ---------------------------------------------------------------------------
// Zero-dependency 8-bit PNG decoder & encoder (supports RGB & RGBA, all filters)
// ---------------------------------------------------------------------------
const PNG_SIG = Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]);

const CRC_TABLE = (() => {
  const table = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) {
      c = (c & 1) ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1);
    }
    table[n] = c >>> 0;
  }
  return table;
})();

function crc32(buf) {
  let c = 0xffffffff;
  for (let i = 0; i < buf.length; i++) {
    c = CRC_TABLE[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
  }
  return (c ^ 0xffffffff) >>> 0;
}

function paethPredictor(a, b, c) {
  const p = a + b - c;
  const pa = Math.abs(p - a);
  const pb = Math.abs(p - b);
  const pc = Math.abs(p - c);
  if (pa <= pb && pa <= pc) return a;
  if (pb <= pc) return b;
  return c;
}

export function decodePNG(buf) {
  if (buf.length < 8 || !buf.subarray(0, 8).equals(PNG_SIG)) {
    throw new Error('Not a valid PNG buffer');
  }
  let offset = 8;
  let width = 0;
  let height = 0;
  let bitDepth = 0;
  let colorType = 0;
  const idatChunks = [];

  while (offset + 8 <= buf.length) {
    const len = buf.readUInt32BE(offset);
    const type = buf.subarray(offset + 4, offset + 8).toString('ascii');
    const dataStart = offset + 8;
    const dataEnd = dataStart + len;
    if (dataEnd + 4 > buf.length) break;
    if (type === 'IHDR') {
      width = buf.readUInt32BE(dataStart);
      height = buf.readUInt32BE(dataStart + 4);
      bitDepth = buf[dataStart + 8];
      colorType = buf[dataStart + 9];
    } else if (type === 'IDAT') {
      idatChunks.push(buf.subarray(dataStart, dataEnd));
    } else if (type === 'IEND') {
      break;
    }
    offset = dataEnd + 4;
  }
  if (!width || !height || bitDepth !== 8 || (colorType !== 6 && colorType !== 2)) {
    throw new Error(`Unsupported PNG format: ${width}x${height} depth=${bitDepth} colorType=${colorType}`);
  }
  const bpp = colorType === 6 ? 4 : 3;
  const stride = width * bpp;
  const raw = inflateSync(Buffer.concat(idatChunks));
  const recon = Buffer.alloc(height * stride);

  let inPos = 0;
  for (let y = 0; y < height; y++) {
    const filter = raw[inPos++];
    const rowStart = y * stride;
    const prevStart = (y - 1) * stride;
    for (let x = 0; x < stride; x++) {
      const byte = raw[inPos++];
      const a = x >= bpp ? recon[rowStart + x - bpp] : 0;
      const b = y > 0 ? recon[prevStart + x] : 0;
      const c = (x >= bpp && y > 0) ? recon[prevStart + x - bpp] : 0;
      let val = byte;
      if (filter === 1) val = (byte + a) & 0xff;
      else if (filter === 2) val = (byte + b) & 0xff;
      else if (filter === 3) val = (byte + ((a + b) >>> 1)) & 0xff;
      else if (filter === 4) val = (byte + paethPredictor(a, b, c)) & 0xff;
      else if (filter !== 0) throw new Error(`Unsupported PNG filter ${filter}`);
      recon[rowStart + x] = val;
    }
  }

  if (bpp === 4) {
    return { width, height, data: recon };
  }
  const rgba = Buffer.alloc(width * height * 4);
  for (let i = 0, j = 0; i < recon.length; i += 3, j += 4) {
    rgba[j] = recon[i];
    rgba[j + 1] = recon[i + 1];
    rgba[j + 2] = recon[i + 2];
    rgba[j + 3] = 255;
  }
  return { width, height, data: rgba };
}

function pngChunk(type, payload) {
  const head = Buffer.alloc(8);
  head.writeUInt32BE(payload.length, 0);
  head.write(type, 4, 4, 'ascii');
  const crcBuf = Buffer.alloc(4);
  crcBuf.writeUInt32BE(crc32(Buffer.concat([head.subarray(4), payload])), 0);
  return Buffer.concat([head, payload, crcBuf]);
}

export function encodePNG(width, height, rgba) {
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8;
  ihdr[9] = 6;
  ihdr[10] = 0;
  ihdr[11] = 0;
  ihdr[12] = 0;

  const stride = width * 4;
  const raw = Buffer.alloc(height * (stride + 1));
  for (let y = 0; y < height; y++) {
    raw[y * (stride + 1)] = 0;
    rgba.copy(raw, y * (stride + 1) + 1, y * stride, (y + 1) * stride);
  }
  const idat = deflateSync(raw, { level: 6 });
  return Buffer.concat([
    PNG_SIG,
    pngChunk('IHDR', ihdr),
    pngChunk('IDAT', idat),
    pngChunk('IEND', Buffer.alloc(0)),
  ]);
}

export function compareRGBAImages(baseImg, headImg, { channelSlack = 8, pixelSlack = 0.0005, renderDiff = true } = {}) {
  const sameDims = baseImg.width === headImg.width && baseImg.height === headImg.height;
  // Fast path: identical raw RGBA buffers skip per-pixel loop completely!
  if (sameDims && baseImg.data.equals(headImg.data)) {
    return {
      sameDims: true,
      width: baseImg.width,
      height: baseImg.height,
      totalPixels: baseImg.width * baseImg.height,
      diffPixels: 0,
      diffRatio: 0,
      maxChannelDelta: 0,
      diffBBox: null,
      changed: false,
      triptychPNG: null,
    };
  }

  const w = Math.max(baseImg.width, headImg.width);
  const h = Math.max(baseImg.height, headImg.height);
  const total = w * h;
  let diffPixels = 0;
  let maxChannelDelta = 0;
  let minX = w, minY = h, maxX = -1, maxY = -1;
  const diffOverlay = renderDiff ? Buffer.alloc(w * h * 4) : null;

  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      const inB = x < baseImg.width && y < baseImg.height;
      const inH = x < headImg.width && y < headImg.height;
      const bi = inB ? (y * baseImg.width + x) * 4 : -1;
      const hi = inH ? (y * headImg.width + x) * 4 : -1;
      const br = inB ? baseImg.data[bi] : 0;
      const bg = inB ? baseImg.data[bi + 1] : 0;
      const bb = inB ? baseImg.data[bi + 2] : 0;
      const ba = inB ? baseImg.data[bi + 3] : 0;
      const hr = inH ? headImg.data[hi] : 0;
      const hg = inH ? headImg.data[hi + 1] : 0;
      const hb = inH ? headImg.data[hi + 2] : 0;
      const ha = inH ? headImg.data[hi + 3] : 0;

      const delta = !inB || !inH
        ? 255
        : Math.max(Math.abs(br - hr), Math.abs(bg - hg), Math.abs(bb - hb), Math.abs(ba - ha));
      if (delta > maxChannelDelta) maxChannelDelta = delta;

      const outIdx = (y * w + x) * 4;
      if (delta > channelSlack) {
        diffPixels++;
        if (x < minX) minX = x;
        if (y < minY) minY = y;
        if (x > maxX) maxX = x;
        if (y > maxY) maxY = y;
        if (diffOverlay) {
          diffOverlay[outIdx] = 255;
          diffOverlay[outIdx + 1] = 42;
          diffOverlay[outIdx + 2] = 112;
          diffOverlay[outIdx + 3] = 255;
        }
      } else if (diffOverlay) {
        diffOverlay[outIdx] = (hr * 0.32) | 0;
        diffOverlay[outIdx + 1] = (hg * 0.32) | 0;
        diffOverlay[outIdx + 2] = (hb * 0.32) | 0;
        diffOverlay[outIdx + 3] = 255;
      }
    }
  }

  const ratio = total > 0 ? diffPixels / total : 0;
  const changed = !sameDims || ratio > pixelSlack;
  const diffBBox = maxX >= minX ? { x: minX, y: minY, w: maxX - minX + 1, h: maxY - minY + 1 } : null;

  let triptychPNG = null;
  if (renderDiff && changed && diffOverlay) {
    if (diffBBox) {
      const bx0 = Math.max(0, diffBBox.x - 2);
      const by0 = Math.max(0, diffBBox.y - 2);
      const bx1 = Math.min(w - 1, diffBBox.x + diffBBox.w + 1);
      const by1 = Math.min(h - 1, diffBBox.y + diffBBox.h + 1);
      const paintYellow = (px, py) => {
        const i = (py * w + px) * 4;
        diffOverlay[i] = 250;
        diffOverlay[i + 1] = 204;
        diffOverlay[i + 2] = 21;
        diffOverlay[i + 3] = 255;
      };
      for (let x = bx0; x <= bx1; x++) {
        paintYellow(x, by0);
        paintYellow(x, by1);
      }
      for (let y = by0; y <= by1; y++) {
        paintYellow(bx0, y);
        paintYellow(bx1, y);
      }
    }

    const gap = 8;
    const outW = w * 3 + gap * 2;
    const outH = h;
    const out = Buffer.alloc(outW * outH * 4);
    for (let i = 0; i < out.length; i += 4) {
      out[i] = 24;
      out[i + 1] = 24;
      out[i + 2] = 28;
      out[i + 3] = 255;
    }
    const blit = (src, srcW, srcH, dx) => {
      for (let y = 0; y < srcH; y++) {
        const srcRow = y * srcW * 4;
        const dstRow = (y * outW + dx) * 4;
        src.copy(out, dstRow, srcRow, srcRow + srcW * 4);
      }
    };
    blit(baseImg.data, baseImg.width, baseImg.height, 0);
    blit(headImg.data, headImg.width, headImg.height, w + gap);
    blit(diffOverlay, w, h, (w + gap) * 2);
    triptychPNG = encodePNG(outW, outH, out);
  }

  return {
    sameDims,
    width: w,
    height: h,
    totalPixels: total,
    diffPixels,
    diffRatio: ratio,
    maxChannelDelta,
    diffBBox,
    changed,
    triptychPNG,
  };
}

// ---------------------------------------------------------------------------
// Layout & Accessibility Diff Engine
// ---------------------------------------------------------------------------
function accessKey(n) {
  return `${n.role}|${n.name}`;
}

export function diffSceneMetadata(baseRec, headRec, { rectTol = 0.5 } = {}) {
  const baseByKey = new Map();
  for (const n of baseRec.access || []) {
    const k = accessKey(n);
    if (!baseByKey.has(k)) baseByKey.set(k, []);
    baseByKey.get(k).push(n);
  }
  const headByKey = new Map();
  for (const n of headRec.access || []) {
    const k = accessKey(n);
    if (!headByKey.has(k)) headByKey.set(k, []);
    headByKey.get(k).push(n);
  }

  const allKeys = new Set([...baseByKey.keys(), ...headByKey.keys()]);
  const addedNodes = [];
  const removedNodes = [];
  const movedNodes = [];
  const stateChanges = [];
  let maxRectDelta = 0;

  for (const k of allKeys) {
    const bl = baseByKey.get(k) || [];
    const hl = headByKey.get(k) || [];
    const common = Math.min(bl.length, hl.length);
    for (let i = 0; i < common; i++) {
      const b = bl[i];
      const h = hl[i];
      const dx = Number((h.bounds.x - b.bounds.x).toFixed(1));
      const dy = Number((h.bounds.y - b.bounds.y).toFixed(1));
      const dw = Number((h.bounds.w - b.bounds.w).toFixed(1));
      const dh = Number((h.bounds.h - b.bounds.h).toFixed(1));
      const maxD = Math.max(Math.abs(dx), Math.abs(dy), Math.abs(dw), Math.abs(dh));
      if (maxD > maxRectDelta) maxRectDelta = maxD;
      if (maxD > rectTol) {
        movedNodes.push({
          role: h.role,
          name: h.name,
          base: b.bounds,
          head: h.bounds,
          dx, dy, dw, dh,
          maxDelta: Number(maxD.toFixed(1)),
        });
      }
      for (const field of ['checked', 'expanded', 'selected', 'disabled', 'focused', 'value', 'description']) {
        if ((b[field] ?? false) !== (h[field] ?? false)) {
          stateChanges.push({
            role: h.role,
            name: h.name,
            field,
            base: b[field] ?? false,
            head: h[field] ?? false,
          });
        }
      }
    }
    for (let i = common; i < hl.length; i++) {
      addedNodes.push({ role: hl[i].role, name: hl[i].name, bounds: hl[i].bounds });
    }
    for (let i = common; i < bl.length; i++) {
      removedNodes.push({ role: bl[i].role, name: bl[i].name, bounds: bl[i].bounds });
    }
  }

  const textBoxDiffs = [];
  const baseTB = new Map((baseRec.keyTextBoxes || []).map((t) => [t.text, t.bounds]));
  for (const ht of headRec.keyTextBoxes || []) {
    const bt = baseTB.get(ht.text);
    if (!bt) continue;
    const dx = Number((ht.bounds.x - bt.x).toFixed(1));
    const dy = Number((ht.bounds.y - bt.y).toFixed(1));
    const dw = Number((ht.bounds.w - bt.w).toFixed(1));
    const dh = Number((ht.bounds.h - bt.h).toFixed(1));
    const maxD = Math.max(Math.abs(dx), Math.abs(dy), Math.abs(dw), Math.abs(dh));
    if (maxD > maxRectDelta) maxRectDelta = maxD;
    if (maxD > rectTol) {
      textBoxDiffs.push({ text: ht.text, base: bt, head: ht.bounds, dx, dy, dw, dh, maxDelta: Number(maxD.toFixed(1)) });
    }
  }

  const countTexts = (arr) => {
    const m = new Map();
    for (const s of arr || []) m.set(s, (m.get(s) || 0) + 1);
    return m;
  };
  const bTexts = countTexts(baseRec.texts);
  const hTexts = countTexts(headRec.texts);
  const addedTexts = [];
  const removedTexts = [];
  for (const [s, c] of hTexts) {
    const d = c - (bTexts.get(s) || 0);
    if (d > 0) addedTexts.push(d > 1 ? `${s} (×${d})` : s);
  }
  for (const [s, c] of bTexts) {
    const d = c - (hTexts.get(s) || 0);
    if (d > 0) removedTexts.push(d > 1 ? `${s} (×${d})` : s);
  }

  movedNodes.sort((a, b) => b.maxDelta - a.maxDelta);
  const changed =
    movedNodes.length > 0 ||
    textBoxDiffs.length > 0 ||
    addedNodes.length > 0 ||
    removedNodes.length > 0 ||
    stateChanges.length > 0 ||
    addedTexts.length > 0 ||
    removedTexts.length > 0;

  return {
    changed,
    maxRectDelta: Number(maxRectDelta.toFixed(1)),
    movedNodes,
    textBoxDiffs,
    addedNodes,
    removedNodes,
    stateChanges,
    addedTexts,
    removedTexts,
  };
}

// ---------------------------------------------------------------------------
// Go Coverprofile Parser & Changed-Line Coverage Auditor
// ---------------------------------------------------------------------------
export function parseCoverProfile(text) {
  const blocks = [];
  const byFile = new Map();
  let totalStmts = 0;
  let coveredStmts = 0;
  for (const rawLine of String(text || '').split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith('mode:')) continue;
    const m = /^(.+?):(\d+)\.\d+,(\d+)\.\d+\s+(\d+)\s+(\d+)$/.exec(line);
    if (!m) continue;
    const file = m[1].replace(/^amdl\//, '');
    const startLine = Number(m[2]);
    const endLine = Number(m[3]);
    const stmts = Number(m[4]);
    const count = Number(m[5]);
    blocks.push({ file, startLine, endLine, stmts, count });
    totalStmts += stmts;
    if (count > 0) coveredStmts += stmts;
    if (!byFile.has(file)) byFile.set(file, { file, covered: 0, total: 0 });
    const entry = byFile.get(file);
    entry.total += stmts;
    if (count > 0) entry.covered += stmts;
  }
  const files = [...byFile.values()]
    .map((f) => ({ ...f, uncovered: f.total - f.covered, pct: f.total ? Number(((f.covered / f.total) * 100).toFixed(1)) : 100 }))
    .sort((a, b) => b.uncovered - a.uncovered);
  return {
    totalStmts,
    coveredStmts,
    pct: totalStmts ? Number(((coveredStmts / totalStmts) * 100).toFixed(1)) : 0,
    blocks,
    files,
  };
}

function collectChangedUiLines(repoDir, baseRef, headRef) {
  const git = (...args) => execFileSync('git', args, {
    cwd: repoDir, encoding: 'utf8', maxBuffer: 32 * 1024 * 1024, stdio: ['ignore', 'pipe', 'pipe'],
  });
  // Explicit prefixes matter: diff.mnemonicPrefix emits w/ for the working
  // tree, and diff.noPrefix suppresses b/ entirely. Never turn git failure
  // into an empty set of changed lines.
  const raw = git('-c', 'core.quotePath=false', 'diff', '--no-color', '--no-ext-diff', '--no-textconv',
    '--src-prefix=a/', '--dst-prefix=b/', '-U0', headRef ? `${baseRef}...${headRef}` : baseRef, '--', PROBE_UI_REL_DIR);
  const touched = new Map();
  const source = (file) => file.endsWith('.go') && !file.endsWith('_test.go');
  let file;
  for (const line of raw.split(/\r?\n/)) {
    if (line.startsWith('+++ ')) {
      const pathName = line.slice(4).split('\t')[0];
      if (pathName !== '/dev/null' && !pathName.startsWith('b/')) throw new Error(`Unexpected git diff path ${pathName}`);
      file = source(pathName) ? pathName.slice(2) : null;
      continue;
    }
    if (!file) continue;
    const hunk = /^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@/.exec(line);
    if (!hunk) continue;
    const start = Number(hunk[1]), count = Number(hunk[2] ?? 1);
    if (count === 0) continue;
    if (!touched.has(file)) touched.set(file, new Set());
    const set = touched.get(file);
    for (let lineNo = start; lineNo < start + count; lineNo++) set.add(lineNo);
  }
  // New files are already compiled and rendered before their first git add.
  // Mark every block in them, but never include local files for --head <ref>.
  if (!headRef) {
    const others = git('ls-files', '-z', '--others', '--exclude-standard', '--', PROBE_UI_REL_DIR);
    for (const name of others.split('\0')) if (source(name)) touched.set(name, 'all');
  }
  return touched;
}

function auditInteractiveHandlers(repoDir, cov) {
  const uiDir = path.join(repoDir, 'apps/desktop/internal/ui');
  if (!existsSync(uiDir)) return null;
  let files = [];
  try {
    files = execFileSync('git', ['ls-files', `${PROBE_UI_REL_DIR}/`], {
      cwd: repoDir,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).split('\n').map((s) => s.trim()).filter((f) => f && f.endsWith('.go') && !f.endsWith('_test.go'));
  } catch {
    return null;
  }
  const byFileBlocks = new Map();
  for (const blk of cov.blocks) {
    if (!byFileBlocks.has(blk.file)) byFileBlocks.set(blk.file, []);
    byFileBlocks.get(blk.file).push(blk);
  }
  const handlerRe = /\.(?:OnClick|OnChange|OnSubmit|OnKey|OnPointer|OnDrag|OnHover|OnDoubleClick)\s*\(/;
  let total = 0;
  let covered = 0;
  const uncovered = [];
  for (const rel of files) {
    const abs = path.join(repoDir, rel);
    if (!existsSync(abs)) continue;
    const lines = readFileSync(abs, 'utf8').split(/\r?\n/);
    const blocks = byFileBlocks.get(rel) || [];
    for (let i = 0; i < lines.length; i++) {
      if (!handlerRe.test(lines[i])) continue;
      const ln = i + 1;
      // Find the cover block covering the callback body (same line or up to 3 lines below).
      let hit = false;
      let matchedAny = false;
      for (const blk of blocks) {
        if (blk.startLine >= ln && blk.startLine <= ln + 3) {
          matchedAny = true;
          if (blk.count > 0) {
            hit = true;
            break;
          }
        }
      }
      if (!matchedAny) {
        // Fallback: enclosing block containing line ln.
        for (const blk of blocks) {
          if (blk.startLine <= ln && blk.endLine >= ln) {
            matchedAny = true;
            if (blk.count > 0) {
              hit = true;
              break;
            }
          }
        }
      }
      if (!matchedAny) continue;
      total++;
      if (hit) covered++;
      else uncovered.push(`${rel}:${ln}`);
    }
  }
  return {
    total,
    covered,
    pct: total ? Number(((covered / total) * 100).toFixed(1)) : 100,
    uncovered: uncovered.slice(0, 25),
  };
}

export function coveragePct(covered, total) {
  return total ? Number(((covered / total) * 100).toFixed(1)) : 100;
}

function auditChangedLineCoverage(cov, touchedByFile) {
  let executableTouched = 0;
  let coveredTouched = 0;
  const uncoveredBlocks = [];
  for (const blk of cov.blocks) {
    const set = touchedByFile.get(blk.file);
    if (!set) continue;
    let overlaps = set === 'all';
    for (let ln = blk.startLine; !overlaps && ln <= blk.endLine; ln++) {
      if (set.has(ln)) {
        overlaps = true;
        break;
      }
    }
    if (!overlaps) continue;
    executableTouched += blk.stmts;
    if (blk.count > 0) {
      coveredTouched += blk.stmts;
    } else {
      uncoveredBlocks.push(`${blk.file}:${blk.startLine}-${blk.endLine} (${blk.stmts} stmts)`);
    }
  }
  return {
    executableTouched,
    coveredTouched,
    pct: coveragePct(coveredTouched, executableTouched),
    uncoveredBlocks,
  };
}

// ---------------------------------------------------------------------------
// Pinned Linux Fontconfig (Latin + CJK, zero host leakage), compile & GPU runner
// ---------------------------------------------------------------------------
export const PINNED_FONT_SCHEMA = 'amdl-pinned-fonts-v1';

const SCRIPT_REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const REPO_FONTS_REL = `${PROBE_UI_REL_DIR}/fonts`;
const FONT_EXT_RE = /\.(?:ttf|otf|ttc)$/i;
const PINNED_UI_WEIGHTS = new Set([80, 100, 180, 200]);
const SYSTEM_FONT_PREFIXES = ['/usr/share/fonts/', '/usr/local/share/fonts/', '/run/current-system/sw/share/', '/nix/store/'];
const CJK_INSTALL_HINT =
  'Install fontconfig and Noto Sans CJK (Arch: sudo pacman -S fontconfig noto-fonts-cjk; ' +
  'Debian/Ubuntu: sudo apt-get install fontconfig fonts-noto-cjk; ' +
  'Fedora: sudo dnf install fontconfig google-noto-sans-cjk-ttc-fonts).';

// Strict reproducible CJK sans allowlist (ordered); never pulls arbitrary host fonts.
const PINNED_CJK_TIERS = [
  { id: 'noto-sans-cjk', label: 'Noto Sans CJK', prefix: 'Noto Sans CJK ', monoPrefix: 'Noto Sans Mono CJK ' },
  { id: 'source-han-sans', label: 'Source Han Sans', prefix: 'Source Han Sans ', aliases: { SC: 'Source Han Sans CN', TC: 'Source Han Sans TW' } },
  { id: 'noto-sans-regional', label: 'Noto Sans SC/TC/JP', prefix: 'Noto Sans ' },
];

// Verified even in --locale en because en scenes render real CJK labels & lyrics.
const REQUIRED_SCRIPT_PROBES = [
  ['Latin (A)', '41'],
  ['SC (简体)', '7b80 4f53'],
  ['TC (繁體)', '7e41 9ad4'],
  ['JA (あア日)', '3042 30a2 65e5'],
];
const ALL_REQUIRED_CHARSET = REQUIRED_SCRIPT_PROBES.map(([, cp]) => cp).join(' ');

const escapeXml = (s) => String(s ?? '').replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;').replaceAll('"', '&quot;').replaceAll("'", '&apos;');
const sha256 = (data) => createHash('sha256').update(data).digest('hex');

function normalizePinnedLocale(locale) {
  const n = String(locale || 'en').trim().toLowerCase().replaceAll('_', '-');
  if (n === 'ja' || n.startsWith('ja-')) return 'ja';
  if (n === 'zh-hk' || n === 'zh-mo') return 'zh-HK';
  if (n === 'zh-hant' || n === 'zh-tw') return 'zh-Hant';
  if (n === 'ko' || n.startsWith('ko-')) return 'ko';
  if (n === 'zh-hans' || n === 'zh-cn' || n === 'zh-sg' || n === 'zh') return 'zh-Hans';
  return 'en';
}

function localeRegionOrder(locale) {
  return {
    ja: ['JP', 'SC', 'TC', 'HK', 'KR'],
    'zh-HK': ['HK', 'TC', 'SC', 'JP', 'KR'],
    'zh-Hant': ['TC', 'HK', 'SC', 'JP', 'KR'],
    ko: ['KR', 'JP', 'SC', 'TC', 'HK'],
  }[locale] || ['SC', 'JP', 'TC', 'HK', 'KR'];
}

function parseFcWeight(weightRaw, variableRaw) {
  if (/^true$/i.test(String(variableRaw || '').trim())) return 'variable';
  const s = String(weightRaw || '').trim();
  const range = /^\[\s*(\d+(?:\.\d+)?)\s+(\d+(?:\.\d+)?)\s*\]$/.exec(s);
  if (range) return Number(range[1]) <= 200 && Number(range[2]) >= 80 ? 'variable' : null;
  const n = Number(s);
  return Number.isFinite(n) && PINNED_UI_WEIGHTS.has(n) ? String(n) : null;
}

function runFcDefault(cmd, args, env) {
  return execFileSync(cmd, args, { env, encoding: 'utf8', timeout: 15000, maxBuffer: 16 * 1024 * 1024, stdio: ['ignore', 'pipe', 'pipe'] });
}

function runFcChecked(runFc, cmd, args, env) {
  try {
    return String(runFc(cmd, args, env) ?? '');
  } catch (err) {
    const detail = err?.code === 'ENOENT' ? `${cmd} not found in PATH` : (err?.stderr || err?.message || String(err)).trim();
    throw new Error(`Linux GPU visual diff requires fontconfig CLI (${cmd}) for reproducible Latin+CJK fonts (${detail}). ${CJK_INSTALL_HINT}`);
  }
}

function listRepoMonoFonts(repoDir, fallbackRepoDir) {
  for (const base of [repoDir, fallbackRepoDir].filter(Boolean)) {
    const dir = path.resolve(base, REPO_FONTS_REL);
    if (!existsSync(dir)) continue;
    const files = readdirSync(dir, { withFileTypes: true })
      .filter((d) => d.isFile() && FONT_EXT_RE.test(d.name))
      .map((d) => realpathSync(path.join(dir, d.name)))
      .sort();
    if (files.length > 0) return files;
  }
  throw new Error(`Pinned repository monospace fonts missing under ${path.resolve(repoDir || process.cwd(), REPO_FONTS_REL)} (expected JetBrainsMono-*.ttf).`);
}

function discoverTierCandidates(entries, tier, regionOrder) {
  const sansMap = new Map();
  const monoMap = new Map();
  for (const r of regionOrder) {
    sansMap.set(r, [tier.prefix + r, ...(tier.aliases?.[r] ? [tier.aliases[r]] : [])]);
    if (tier.monoPrefix) monoMap.set(r, [tier.monoPrefix + r]);
  }
  const pick = (allowed) => {
    const best = new Map();
    for (const e of entries) {
      for (const fam of e.families) {
        if (!allowed.has(fam)) continue;
        const key = `${fam}\0${e.weight}`;
        const prio = SYSTEM_FONT_PREFIXES.some((p) => e.realPath.startsWith(p)) ? 0 : 1;
        const prev = best.get(key);
        if (!prev || prio < prev.prio || (prio === prev.prio && e.realPath < prev.realPath)) {
          best.set(key, { fam, realPath: e.realPath, prio });
        }
      }
    }
    return [...best.values()];
  };
  const sansPicks = pick(new Set([...sansMap.values()].flat()));
  if (sansPicks.length === 0) return null;
  const monoPicks = monoMap.size ? pick(new Set([...monoMap.values()].flat())) : [];
  const haveSans = new Set(sansPicks.map((p) => p.fam));
  const haveMono = new Set(monoPicks.map((p) => p.fam));
  const sansFamilies = regionOrder.flatMap((r) => sansMap.get(r).filter((f) => haveSans.has(f)));
  const monoCjk = regionOrder.flatMap((r) => (monoMap.get(r) || []).filter((f) => haveMono.has(f)));
  const cjkFiles = [...new Set([...sansPicks, ...monoPicks].map((p) => p.realPath))].sort();
  return {
    tier: tier.id,
    tierLabel: tier.label,
    sansFamilies,
    monoFamilies: ['JetBrains Mono', ...monoCjk, ...sansFamilies],
    cjkFiles,
  };
}

function stageAndVerifyFontconfig(tmpRoot, candidate, repoMonoFiles, { locale, platform, env, runFc }) {
  const fcDir = path.join(tmpRoot, 'fontconfig');
  const stagedDir = path.join(fcDir, 'fonts');
  const cacheDir = path.join(fcDir, 'cache');
  rmSync(fcDir, { recursive: true, force: true });
  mkdirSync(stagedDir, { recursive: true });
  mkdirSync(cacheDir, { recursive: true });

  const [fcDirReal, stagedReal, cacheReal] = [fcDir, stagedDir, cacheDir].map((d) => realpathSync(d));
  const allSources = [
    ...repoMonoFiles.map((realPath) => ({ role: 'repo-mono', realPath })),
    ...candidate.cjkFiles.map((realPath) => ({ role: 'cjk', realPath })),
  ];
  allSources.forEach((f, i) => symlinkSync(f.realPath, path.join(stagedReal, `${String(i).padStart(2, '0')}-${path.basename(f.realPath)}`)));

  const prefXml = (list) => list.map((f) => `<family>${escapeXml(f)}</family>`).join('');
  const sansXml = prefXml(candidate.sansFamilies);
  const monoXml = prefXml(candidate.monoFamilies);
  const confPath = path.join(fcDirReal, 'fonts.conf');
  writeFileSync(
    confPath,
    `<?xml version="1.0"?>\n<!DOCTYPE fontconfig SYSTEM "fonts.dtd">\n<fontconfig>\n` +
      `  <dir>${escapeXml(stagedReal)}</dir>\n` +
      `  <cachedir>${escapeXml(cacheReal)}</cachedir>\n` +
      `  <alias binding="strong"><family>sans-serif</family><prefer>${sansXml}</prefer></alias>\n` +
      `  <alias binding="strong"><family>system-ui</family><prefer>${sansXml}</prefer></alias>\n` +
      `  <alias binding="strong"><family>sans</family><prefer>${sansXml}</prefer></alias>\n` +
      `  <alias binding="strong"><family>monospace</family><prefer>${monoXml}</prefer></alias>\n` +
      `</fontconfig>\n`,
    'utf8',
  );

  // Verify live isolated fontconfig with fontconfig's own queries: zero host leakage,
  // complete Latin+SC+TC+JA glyph coverage, and expected generic family routing.
  const isolatedEnv = { ...env, FONTCONFIG_FILE: confPath, FONTCONFIG_PATH: fcDirReal, LC_ALL: 'C', LANG: 'C' };
  const stagedPrefix = stagedReal + path.sep;
  const listed = runFcChecked(runFc, 'fc-list', ['--format=%{file}\n'], isolatedEnv)
    .split(/\r?\n/).map((l) => l.trim()).filter(Boolean).map((f) => path.resolve(f));
  if (listed.length === 0) return { ok: false, reason: `isolated fontconfig (${confPath}) exposed 0 font faces` };
  const leaked = listed.find((f) => !f.startsWith(stagedPrefix));
  if (leaked) throw new Error(`Pinned fontconfig leaked unpinned host font: ${leaked}`);

  const hasAll = runFcChecked(runFc, 'fc-list', [`:charset=${ALL_REQUIRED_CHARSET}`, '--format=%{file}\n'], isolatedEnv).trim();
  if (!hasAll) {
    const missing = REQUIRED_SCRIPT_PROBES
      .filter(([, cp]) => !runFcChecked(runFc, 'fc-list', [`:charset=${cp}`, '--format=%{file}\n'], isolatedEnv).trim())
      .map(([label]) => label);
    if (missing.length > 0) return { ok: false, reason: `${candidate.tierLabel} missing required glyph coverage: ${missing.join(', ')}` };
  }

  for (const [generic, want] of [['sans-serif', candidate.sansFamilies[0]], ['system-ui', candidate.sansFamilies[0]], ['monospace', 'JetBrains Mono']]) {
    const [famRaw = '', fileRaw = ''] = runFcChecked(runFc, 'fc-match', ['--format=%{family}\t%{file}\n', `:family=${generic}`], isolatedEnv).trim().split('\t');
    const resolvedFile = fileRaw ? path.resolve(fileRaw.trim()) : '';
    const fams = famRaw.split(',').map((f) => f.trim()).filter(Boolean);
    if (!resolvedFile.startsWith(stagedPrefix) || !fams.includes(want)) {
      return { ok: false, reason: `${candidate.tierLabel} resolved ${generic} to "${famRaw}" (${fileRaw}) instead of "${want}"` };
    }
  }

  const files = allSources.map(({ role, realPath }) => ({
    role,
    realPath,
    basename: path.basename(realPath),
    sha256: sha256(readFileSync(realPath)),
  }));
  const fingerprintFiles = files.map(({ role, realPath, basename, sha256: digest }) => (
    role === 'repo-mono'
      ? { role, repoPath: `${REPO_FONTS_REL}/${basename}`, basename, sha256: digest }
      : { role, realPath, basename, sha256: digest }
  ));
  const fingerprint = sha256(JSON.stringify({
    schema: PINNED_FONT_SCHEMA, platform, locale, tier: candidate.tier,
    sansFamilies: candidate.sansFamilies, monoFamilies: candidate.monoFamilies, files: fingerprintFiles,
  }));
  return {
    ok: true,
    result: {
      enabled: true, platform, locale, ...candidate, repoMonoFiles, files, fingerprint,
      confPath, fcDir: fcDirReal, stagedFontsDir: stagedReal, cacheDir: cacheReal,
    },
  };
}

export function createPinnedFontconfig(
  repoDir,
  tmpRoot,
  { fallbackRepoDir = null, locale = 'en', env = process.env, platform = process.platform, runFc = runFcDefault } = {},
) {
  const normLocale = normalizePinnedLocale(locale);
  if (platform !== 'linux') return null;

  const repoMonoFiles = listRepoMonoFonts(repoDir, fallbackRepoDir);
  const entries = runFcChecked(runFc, 'fc-list', [':slant=0', '--format=%{file}\t%{family}\t%{weight}\t%{variable}\n'], env)
    .split(/\r?\n/)
    .map((line) => {
      if (!line.trim()) return null;
      const [fileRaw = '', famRaw = '', weightRaw = '', varRaw = ''] = line.split('\t');
      const file = fileRaw.trim();
      const weight = parseFcWeight(weightRaw, varRaw);
      const families = famRaw.split(',').map((f) => f.trim()).filter(Boolean);
      if (!file || !FONT_EXT_RE.test(file) || !weight || families.length === 0) return null;
      try { return existsSync(file) ? { realPath: realpathSync(file), families, weight } : null; } catch { return null; }
    })
    .filter(Boolean);

  const regionOrder = localeRegionOrder(normLocale);
  const failures = [];
  for (const tier of PINNED_CJK_TIERS) {
    const candidate = discoverTierCandidates(entries, tier, regionOrder);
    if (!candidate) continue;
    const staged = stageAndVerifyFontconfig(tmpRoot, candidate, repoMonoFiles, { locale: normLocale, platform, env, runFc });
    if (staged.ok) return staged.result;
    failures.push(staged.reason);
  }

  const fcHint = env?.FONTCONFIG_FILE ? `; active FONTCONFIG_FILE=${env.FONTCONFIG_FILE}` : '';
  const detail = failures.length > 0
    ? `Found candidate CJK font(s) but ${failures.join('; ')}`
    : `No pinned Linux CJK sans-serif font found (searched ${PINNED_CJK_TIERS.map((t) => t.label).join(', ')}${fcHint})`;
  throw new Error(`${detail}. Refusing to run GPU probe with missing/blank CJK glyphs. ${CJK_INSTALL_HINT}`);
}

export function probePinnedFontEnv({
  repoDir = process.cwd(),
  fallbackRepoDir = SCRIPT_REPO_ROOT,
  locale = 'en',
  env = process.env,
  platform = process.platform,
  runFc = runFcDefault,
} = {}) {
  const normLocale = normalizePinnedLocale(locale);
  if (platform !== 'linux') {
    return {
      ok: true, enabled: false, platform, locale: normLocale, tier: null,
      sansFamilies: [], monoFamilies: [], files: [],
      fingerprint: sha256(JSON.stringify({ schema: PINNED_FONT_SCHEMA, platform, enabled: false })),
    };
  }
  const tmp = mkdtempSync(path.join(os.tmpdir(), 'amdl-pinned-font-probe-'));
  try {
    const res = createPinnedFontconfig(repoDir, tmp, { fallbackRepoDir, locale: normLocale, env, platform, runFc });
    return {
      ok: true, enabled: true, platform: res.platform, locale: res.locale, tier: res.tier,
      sansFamilies: res.sansFamilies, monoFamilies: res.monoFamilies, files: res.files, fingerprint: res.fingerprint,
    };
  } catch (err) {
    return { ok: false, reason: err instanceof Error ? err.message : String(err) };
  } finally {
    rmSync(tmp, { recursive: true, force: true });
  }
}

const cmdStatus = (r) => r.spawnError
  ? `spawn error ${r.spawnError.code || r.spawnError.message}`
  : (r.signal ? `killed by signal ${r.signal}` : `exit code ${r.code}`);

function runCommandAsync(cmd, args, { cwd, env } = {}) {
  return new Promise((resolve) => {
    const start = performance.now();
    const spawnEnv = env
      ? Object.fromEntries(Object.entries({ ...process.env, ...env }).filter(([, v]) => v !== undefined))
      : process.env;
    const child = spawn(cmd, args, { cwd, env: spawnEnv, stdio: ['ignore', 'pipe', 'pipe'] });
    let output = '', settled = false;
    const finish = (r) => { if (!settled) { settled = true; resolve(r); } };
    child.stdout.on('data', (c) => { output += c.toString(); });
    child.stderr.on('data', (c) => { output += c.toString(); });
    child.on('close', (code, signal) => finish({ code: code ?? 1, signal: signal || null, spawnError: null, ms: performance.now() - start, output }));
    child.on('error', (err) => finish({ code: 1, signal: null, spawnError: err, ms: performance.now() - start, output: output ? `${output}\n${err.message}` : err.message }));
  });
}

function canonicalPath(p) {
  for (let cur = path.resolve(p), tail = []; ; tail.push(path.basename(cur)), cur = path.dirname(cur)) {
    try { return path.join(realpathSync(cur), ...tail.reverse()); } catch {}
    if (path.dirname(cur) === cur) return path.resolve(p);
  }
}

function listProbeFiles(rootDir) {
  const uiDir = path.join(rootDir, PROBE_UI_REL_DIR);
  if (!existsSync(uiDir)) return [];
  return readdirSync(uiDir, { withFileTypes: true })
    .filter((e) => (e.isFile() || e.isSymbolicLink()) && PROBE_FILE_RE.test(e.name))
    .map((e) => `${PROBE_UI_REL_DIR}/${e.name}`)
    .sort();
}

function buildProbeOverlay(dir, probeSourceRoot, rawFlags, overlayPath) {
  const flags = [];
  let outerOverlay = null;
  for (let i = 0; i < rawFlags.length; i++) {
    const m = /^--?overlay(?:=(.*))?$/.exec(rawFlags[i]);
    if (!m) { flags.push(rawFlags[i]); continue; }
    if (m[1] === undefined && i + 1 >= rawFlags.length) {
      throw Object.assign(new Error('reading overlay: -overlay flag missing file path'), { isInfraError: true });
    }
    outerOverlay = m[1] ?? rawFlags[++i];
  }

  const realDir = canonicalPath(dir);
  const realSrc = canonicalPath(probeSourceRoot);
  const replace = {};
  if (outerOverlay !== null) {
    const ovFile = existsSync(path.resolve(realDir, outerOverlay)) ? path.resolve(realDir, outerOverlay) : path.resolve(outerOverlay);
    try {
      const parsed = JSON.parse(readFileSync(ovFile, 'utf8'));
      const rawMap = parsed?.Replace ?? {};
      if (!parsed || typeof parsed !== 'object' || !rawMap || typeof rawMap !== 'object' || Array.isArray(rawMap)) {
        throw new Error('invalid overlay JSON structure');
      }
      for (const [k, v] of Object.entries(rawMap)) {
        if (typeof v !== 'string') throw new Error(`invalid overlay target for ${k}`);
        replace[canonicalPath(path.isAbsolute(k) ? k : path.resolve(realDir, k))] = v === '' ? '' : path.resolve(realDir, v);
      }
    } catch (e) {
      throw Object.assign(new Error(`reading overlay ${outerOverlay}: ${e.message}`), { isInfraError: true });
    }
  }

  const srcUiDir = path.join(realSrc, PROBE_UI_REL_DIR);
  const sourceSet = new Set([
    ...listProbeFiles(realSrc),
    ...Object.entries(replace)
      .filter(([k, v]) => v !== '' && path.dirname(k) === srcUiDir && PROBE_FILE_RE.test(path.basename(k)))
      .map(([k]) => `${PROBE_UI_REL_DIR}/${path.basename(k)}`),
  ]);
  const hasMV = existsSync(path.join(realDir, MV_FEATURE_MARKER));
  const desired = new Set([...sourceSet].filter((rel) => (rel !== MV_PROBE_REL_PATH || hasMV) && replace[path.join(realSrc, rel)] !== ''));

  for (const rel of [...desired].sort()) {
    const dst = path.join(realDir, rel), src = path.join(realSrc, rel);
    if (!Object.hasOwn(replace, dst)) replace[dst] = Object.hasOwn(replace, src) ? replace[src] : src;
  }
  for (const rel of listProbeFiles(realDir)) {
    const dst = path.join(realDir, rel);
    if (!desired.has(rel) && !Object.hasOwn(replace, dst)) replace[dst] = '';
  }

  writeFileSync(overlayPath, JSON.stringify({ Replace: replace }, null, 2) + '\n', 'utf8');
  return [...flags, `-overlay=${overlayPath}`];
}

// The same probe must exercise both revisions. Moving UI types into Go
// subpackages can require exporting selectors. On a base compiler diagnostic,
// change just the first ASCII letter at its byte position in a temporary copy
// of the HEAD probe. Require the compiler's proposed spelling. For selectors
// also check the base position. Keyed literals can be new (go vet requires
// keys on imported structs), so check the key delimiter. Never substitute a base
// probe, change the app, or touch an explicit user overlay.
function adaptProbeExports(dir, source, overlayPath, diagnostics) {
  const overlay = JSON.parse(readFileSync(overlayPath, 'utf8'));
  const files = new Map();
  for (const line of diagnostics.split(/\r?\n/)) {
    const selector = /^(.+?\.go):(\d+):(\d+): .*\.([A-Z]\w*) undefined \(.* has no field or method \4, but does have (?:field|method) (\w+)\)$/.exec(line);
    const m = selector ?? /^(.+?\.go):(\d+):(\d+): unknown field ([A-Z]\w*) in struct literal of type [^,]+, but does have (\w+)$/.exec(line);
    if (!m) continue;
    const [, file, row, col, exported, original] = m;
    if (exported[0].toLowerCase() + exported.slice(1) !== original) continue;
    const name = path.basename(file);
    if (!PROBE_FILE_RE.test(name)) continue;
    const base = path.join(canonicalPath(dir), PROBE_UI_REL_DIR, name);
    const src = overlay.Replace[base];
    if (!src || canonicalPath(path.resolve(dir, file)) !== canonicalPath(src) || !existsSync(base)) continue;
    const tmp = path.join(path.dirname(overlayPath), name);
    if (src !== path.join(canonicalPath(source), PROBE_UI_REL_DIR, name) && src !== tmp) continue;
    if (!files.has(base)) files.set(base, {
      tmp, head: readFileSync(src, 'utf8').split('\n'), base: readFileSync(base, 'utf8').split('\n'),
    });
    const probe = files.get(base);
    const i = Number(row) - 1, pos = Number(col) - 1;
    const bytes = Buffer.from(probe.head[i] ?? '');
    const at = (buf, id) => pos > 0 && buf[pos - 1] === 46 &&
      buf.toString('utf8', pos, pos + id.length) === id && !/^[\p{L}\p{Nd}_]/u.test(buf.toString('utf8', pos + id.length));
    if (selector) {
      if (!at(bytes, exported) || !at(Buffer.from(probe.base[i] ?? ''), original)) continue;
    } else if (bytes.toString('utf8', pos, pos + exported.length + 1) !== exported + ':') continue;
    bytes[pos] = original.charCodeAt(0);
    probe.head[i] = bytes.toString();
    probe.changed = true;
  }
  let changed = false;
  for (const [base, probe] of files) {
    if (!probe.changed) continue;
    writeFileSync(probe.tmp, probe.head.join('\n'));
    overlay.Replace[base] = probe.tmp;
    changed = true;
  }
  if (changed) writeFileSync(overlayPath, JSON.stringify(overlay));
  return changed;
}

export async function compileProbeBinary(dir, binPath, { probeSourceRoot = dir, withCover = false } = {}) {
  if (!probeSourceRoot || !existsSync(path.join(probeSourceRoot, PROBE_ENTRY_REL_PATH))) {
    throw Object.assign(new Error(`Probe entry file ${PROBE_ENTRY_REL_PATH} missing in ${probeSourceRoot}`), { isInfraError: true });
  }
  if (!dir || !existsSync(path.join(dir, PROBE_UI_REL_DIR))) {
    throw Object.assign(new Error(`Target UI package directory ${PROBE_UI_REL_DIR} missing in ${dir}`), { isInfraError: true });
  }

  const sameRoot = canonicalPath(dir) === canonicalPath(probeSourceRoot);
  let overlayTmpDir = null;
  try {
    let flags = goBuildFlags();
    if (!sameRoot) {
      overlayTmpDir = mkdtempSync(path.join(os.tmpdir(), 'amdl-gpu-probe-overlay-'));
      flags = buildProbeOverlay(dir, probeSourceRoot, flags, path.join(overlayTmpDir, 'overlay.json'));
    }
    const hasCoverPkg = flags.some((f) => f === '-coverpkg' || f.startsWith('-coverpkg='));
    const coverArgs = withCover
      ? [
        ...(!flags.includes('-cover') ? ['-cover'] : []),
        ...(!hasCoverPkg ? [`-coverpkg=./${PROBE_UI_REL_DIR}/...`] : []),
      ]
      : [];
    const args = ['test', ...flags, '-c', '-o', path.resolve(binPath), ...coverArgs, `./${PROBE_UI_REL_DIR}`];
    let res = await runCommandAsync(goBin(), args, { cwd: dir });
    let compileMs = res.ms;
    // Nested selectors only become diagnosable after their receiver resolves.
    // Bound the number of rounds and request all diagnostics on each retry.
    if (overlayTmpDir && !goBuildFlags().some((f) => /^--?overlay(?:=|$)/.test(f))) {
      for (let i = 0; i < 6 && res.code === 1 && !res.signal && !res.spawnError; i++) {
        if (!adaptProbeExports(dir, probeSourceRoot, path.join(overlayTmpDir, 'overlay.json'), res.output)) break;
        if (i === 0) args.splice(1, 0, `-gcflags=amdl/${PROBE_UI_REL_DIR}=-e`);
        res = await runCommandAsync(goBin(), args, { cwd: dir });
        compileMs += res.ms;
      }
    }
    if (res.spawnError || res.signal || res.code !== 0) {
      throw Object.assign(
        new Error(`Compile GPU probe failed in ${dir} (${cmdStatus(res)}, ${(res.ms / 1000).toFixed(2)}s):\n${res.output.trim()}`),
        { isInfraError: Boolean(res.spawnError || res.signal) },
      );
    }
    return { compileMs, injected: !sameRoot };
  } finally {
    if (overlayTmpDir) rmSync(overlayTmpDir, { recursive: true, force: true });
  }
}

export async function executeProbeBinary(binPath, cwd, outDir, { scenes, theme, scale, locale, fontconfig, coverProfilePath } = {}) {
  const stageRoot = mkdtempSync(path.join(os.tmpdir(), 'amdl-gpu-probe-run-'));
  const stageOut = path.join(stageRoot, 'out');
  mkdirSync(stageOut);
  const stageCover = coverProfilePath ? path.join(stageRoot, 'cover.out') : null;

  try {
    const env = {
      ...cleanProbeEnv(),
      AMDL_GPU_DIFF_OUT: stageOut,
      AMDL_GPU_DIFF_SCALE: String(scale ?? 1),
      AMDL_GPU_DIFF_LOCALE: String(locale || 'en'),
      AMDL_GPU_DIFF_THEME: String(theme || 'dark'),
      TZ: 'UTC',
    };
    if (scenes && scenes !== 'all') env.AMDL_GPU_DIFF_SCENES = String(scenes);
    if (fontconfig) {
      const confPath = typeof fontconfig === 'string' ? fontconfig : fontconfig.confPath;
      const fcDir = typeof fontconfig === 'string' ? path.dirname(fontconfig) : fontconfig.fcDir;
      if (confPath) env.FONTCONFIG_FILE = confPath;
      if (fcDir) env.FONTCONFIG_PATH = fcDir;
    }

    const args = ['-test.v', '-test.count=1', `-test.run=${PROBE_TEST_REGEX}`, ...(stageCover ? [`-test.coverprofile=${stageCover}`] : [])];
    const res = await runCommandAsync(path.resolve(binPath), args, { cwd: path.join(cwd, PROBE_UI_REL_DIR), env });
    const fail = (msg) => { throw new Error(`${msg} in ${cwd}:\n${res.output.trim()}`); };
    if (res.spawnError || res.signal || res.code !== 0) fail(`GPU probe execution failed (${cmdStatus(res)}, ${(res.ms / 1000).toFixed(2)}s)`);
    if (/^testing:\s+warning:\s+no tests to run\b/m.test(res.output)) fail('GPU probe matched no tests');
    const skipMatch = /^\s*---\s+SKIP:\s+(\S+)/m.exec(res.output);
    if (skipMatch) fail(`GPU probe skipped (${skipMatch[1]})`);
    if (!/^\s*---\s+PASS:\s+TestGPUVisualDiffProbe(?:\s|$)/m.test(res.output)) fail('GPU probe exited 0 without PASS');

    const stageManifest = path.join(stageOut, 'manifest.json');
    if (!existsSync(stageManifest)) fail('GPU probe exited 0 but did not write manifest.json');
    const manifest = JSON.parse(readFileSync(stageManifest, 'utf8'));
    if (!Array.isArray(manifest?.scenes) || manifest.scenes.length === 0) throw new Error(`GPU probe wrote empty or malformed manifest.json in ${cwd}`);
    for (const sc of manifest.scenes) {
      if (sc?.png && (path.basename(sc.png) !== sc.png || !existsSync(path.join(stageOut, sc.png)))) {
        throw new Error(`GPU probe missing declared PNG ${sc.png} in ${cwd}`);
      }
    }

    const resolvedOut = path.resolve(outDir);
    const copies = readdirSync(stageOut, { withFileTypes: true })
      .filter((e) => e.isFile())
      .map((e) => [path.join(stageOut, e.name), path.join(resolvedOut, e.name)]);
    if (stageCover) {
      if (!existsSync(stageCover)) fail('GPU probe omitted requested coverage profile');
      copies.push([stageCover, path.resolve(coverProfilePath)]);
    }
    for (const [, dst] of copies) {
      try {
        const st = lstatSync(dst);
        if (st.isSymbolicLink() || st.isDirectory()) throw new Error(`Refusing to overwrite non-file path ${dst}`);
      } catch (e) { if (e.code !== 'ENOENT') throw e; }
    }
    for (const [src, dst] of copies) { mkdirSync(path.dirname(dst), { recursive: true }); copyFileSync(src, dst); }
    return { manifest, wallMs: res.ms };
  } finally {
    rmSync(stageRoot, { recursive: true, force: true });
  }
}

function resolveGitRef(repoDir, ref) {
  return execFileSync('git', ['rev-parse', '--verify', `${ref}^{commit}`], {
    cwd: repoDir,
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  }).trim();
}

function addDetachedWorktree(repoDir, worktreeDir, sha) {
  execFileSync('git', ['worktree', 'add', '--detach', '--quiet', worktreeDir, sha], {
    cwd: repoDir,
    stdio: ['ignore', 'pipe', 'pipe'],
  });
}

function removeWorktreeSafe(repoDir, worktreeDir) {
  if (!worktreeDir || !existsSync(worktreeDir)) return;
  try {
    execFileSync('git', ['worktree', 'remove', '--force', worktreeDir], {
      cwd: repoDir,
      stdio: ['ignore', 'ignore', 'ignore'],
    });
  } catch {
    rmSync(worktreeDir, { recursive: true, force: true });
  }
}

// ---------------------------------------------------------------------------
// HTML visual report generator
// ---------------------------------------------------------------------------
function escapeHTML(s) {
  return String(s ?? '')
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;');
}

export function buildHTMLReport(summary) {
  const fallbackBanner = summary.baseFallback
    ? `<div class="cov-box" style="border-color:#f59e0b;color:#fde68a;">
        <div><b>Base compile fallback (Head-only invariants &amp; self-parity ran):</b> Base <code>${escapeHTML(summary.baseLabel)}</code> could not compile the current GPU probe (likely an API or signature refactor between Base and Head): <code>${escapeHTML(summary.baseFallback.summary)}</code></div>
      </div>`
    : '';
  const manifestBanner = summary.manifestIssues?.length
    ? `<div class="cov-box" style="border-color:#ef4444;color:#fecaca;">
        <div><b>Manifest integrity failures (${summary.manifestIssues.length}):</b></div>
        ${summary.manifestIssues.slice(0, 25).map((iss) => `<div class="detail-item fail-txt">[${escapeHTML(iss.kind)}] (${escapeHTML(formatIssueScope(iss))}) ${escapeHTML(iss.message)}</div>`).join('')}
        ${summary.manifestIssues.length > 25 ? `<div class="detail-item fail-txt">... and ${summary.manifestIssues.length - 25} more (see summary.json)</div>` : ''}
      </div>`
    : '';
  const retiredBanner = summary.retiredScenes?.length
    ? `<div class="cov-box" style="border-color:#64748b;color:#cbd5e1;">
        <div><b>Intentionally retired base scenes (${summary.retiredScenes.length} via <code>--allow-removed</code>):</b> ${summary.retiredScenes.map((s) => `<code>${escapeHTML(s.id)}</code>`).join(', ')}</div>
      </div>`
    : '';
  const covBanner = summary.coverage
    ? `<div class="cov-box">
        <div><b>UI Coverage (Go compiler instrumentation):</b> <code>${summary.coverage.pct}%</code> (${summary.coverage.coveredStmts}/${summary.coverage.totalStmts} statements in <code>apps/desktop/internal/ui</code>)
        ${summary.coverage.changedLines ? ` · <b>Changed UI lines executed on GPU:</b> <code>${summary.coverage.changedLines.pct}%</code> (${summary.coverage.changedLines.coveredTouched}/${summary.coverage.changedLines.executableTouched} touched stmts)` : ''}</div>
      </div>`
    : '';

  const rows = summary.scenes.map((sc) => {
    const statusClass =
      sc.status === 'PASS' ? 'pass' :
      sc.status === 'NEW' ? 'new' :
      sc.status === 'IGNORED' ? 'ignored' :
      sc.status === 'CHANGED' ? 'changed' : 'fail';
    const pxInfo = sc.pixel
      ? `${(sc.pixel.diffRatio * 100).toFixed(3)}% (${sc.pixel.diffPixels} px)`
      : '—';
    const layoutInfo = sc.layout
      ? `max ${sc.layout.maxRectDelta} DIP · moved=${sc.layout.movedNodes.length} state=${sc.layout.stateChanges.length} +${sc.layout.addedNodes.length}/-${sc.layout.removedNodes.length}`
      : '—';
    const details = [];
    for (const iss of sc.issues || []) {
      details.push(`<div class="detail-item fail-txt">[${escapeHTML(iss.kind)}] ${escapeHTML(iss.message)}</div>`);
    }
    if (sc.selfParity && sc.selfParity.failed) {
      details.push(`<div class="detail-item fail-txt">[self-parity vs ${escapeHTML(sc.selfParity.peer)}] px=${(sc.selfParity.pixel.diffRatio * 100).toFixed(3)}% (${sc.selfParity.pixel.diffPixels}px), maxRect=${sc.selfParity.layout.maxRectDelta} DIP, moved=${sc.selfParity.layout.movedNodes.length}, state=${sc.selfParity.layout.stateChanges.length}</div>`);
    }
    for (const m of (sc.layout?.movedNodes || []).slice(0, 6)) {
      details.push(`<div class="detail-item mono">moved ${escapeHTML(m.role)} "${escapeHTML(m.name)}": dx=${m.dx}, dy=${m.dy}, dw=${m.dw}, dh=${m.dh} DIP</div>`);
    }
    for (const tb of (sc.layout?.textBoxDiffs || []).slice(0, 6)) {
      details.push(`<div class="detail-item mono">text "${escapeHTML(tb.text)}": dx=${tb.dx}, dy=${tb.dy}, dw=${tb.dw}, dh=${tb.dh} DIP</div>`);
    }
    for (const s of (sc.layout?.stateChanges || []).slice(0, 5)) {
      details.push(`<div class="detail-item mono">state ${escapeHTML(s.role)} "${escapeHTML(s.name)}" .${escapeHTML(s.field)}: ${escapeHTML(s.base)} → ${escapeHTML(s.head)}</div>`);
    }
    for (const n of (sc.layout?.removedNodes || []).slice(0, 5)) {
      details.push(`<div class="detail-item mono">-a11y ${escapeHTML(n.role)} "${escapeHTML(n.name)}"</div>`);
    }
    for (const n of (sc.layout?.addedNodes || []).slice(0, 5)) {
      details.push(`<div class="detail-item mono">+a11y ${escapeHTML(n.role)} "${escapeHTML(n.name)}"</div>`);
    }

    const diffImgBlock = sc.diffImage
      ? `<div class="diff-img-wrap"><div class="img-cap">Base (left) · Head (middle) · Diff highlight (right)</div><img src="${escapeHTML(sc.diffImage)}" alt="${escapeHTML(sc.id)} diff"/></div>`
      : '';
    const selfImgBlock = sc.selfParity?.diffImage
      ? `<div class="diff-img-wrap"><div class="img-cap">Self-Parity: Fresh Reference (left) · Roundtrip/Return (middle) · Diff (right)</div><img src="${escapeHTML(sc.selfParity.diffImage)}" alt="${escapeHTML(sc.id)} self-parity diff"/></div>`
      : '';

    return `<section class="scene ${statusClass}">
      <div class="scene-head">
        <span class="badge ${statusClass}">${escapeHTML(sc.status)}</span>
        <span class="scene-id">${escapeHTML(sc.id)}</span>
        <span class="group">${escapeHTML(sc.group)}</span>
        ${sc.kind ? `<span class="group">${escapeHTML(sc.kind)}</span>` : ''}
        ${sc.missingFromHead ? '<span class="group">missing-from-head</span>' : ''}
        <span class="metrics">px: ${pxInfo} · layout: ${layoutInfo}</span>
      </div>
      <div class="desc">${escapeHTML(sc.description)}</div>
      ${details.length ? `<div class="details">${details.join('')}</div>` : ''}
      ${diffImgBlock}
      ${selfImgBlock}
    </section>`;
  }).join('\n');

  return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8"/>
<title>AMDL GPU Visual Diff Report</title>
<style>
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; background: #0f1115; color: #e6e8ec; margin: 0; padding: 24px; line-height: 1.5; }
  h1 { font-size: 20px; margin: 0 0 6px; }
  .meta { color: #9aa3b2; font-size: 13px; margin-bottom: 12px; }
  .cov-box { background: #171a21; border: 1px solid #2b3242; border-radius: 8px; padding: 10px 14px; font-size: 12.5px; margin-bottom: 18px; }
  .scene { background: #171a21; border: 1px solid #262b36; border-radius: 10px; padding: 14px 16px; margin-bottom: 14px; }
  .scene.fail { border-color: #ef4444; }
  .scene.changed { border-color: #f59e0b; }
  .scene.new { border-color: #38bdf8; }
  .scene.ignored { opacity: 0.7; }
  .scene-head { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-bottom: 4px; }
  .badge { font-size: 11px; font-weight: 700; padding: 2px 8px; border-radius: 999px; }
  .badge.pass { background: rgba(34,197,94,0.16); color: #4ade80; }
  .badge.new { background: rgba(56,189,248,0.16); color: #38bdf8; }
  .badge.ignored { background: rgba(148,163,184,0.18); color: #94a3b8; }
  .badge.changed { background: rgba(245,158,11,0.18); color: #fbbf24; }
  .badge.fail { background: rgba(239,68,68,0.18); color: #f87171; }
  .scene-id { font-family: ui-monospace, monospace; font-weight: 600; font-size: 14px; }
  .group { font-size: 11px; color: #9aa3b2; background: #232834; padding: 1px 6px; border-radius: 4px; }
  .metrics { margin-left: auto; font-size: 12px; color: #9aa3b2; font-family: ui-monospace, monospace; }
  .desc { font-size: 12.5px; color: #9aa3b2; margin-bottom: 8px; }
  .details { background: #111319; border-radius: 6px; padding: 8px 10px; margin-top: 6px; font-size: 12px; }
  .detail-item { margin: 2px 0; }
  .fail-txt { color: #f87171; }
  .mono { font-family: ui-monospace, monospace; color: #cbd5e1; }
  .diff-img-wrap { margin-top: 10px; }
  .img-cap { font-size: 11.5px; color: #9aa3b2; margin-bottom: 4px; }
  img { max-width: 100%; height: auto; border-radius: 6px; border: 1px solid #2a303d; display: block; }
</style>
</head>
<body>
  <h1>AMDL Hardware GPU Visual, Layout &amp; Coverage Diff Report</h1>
  <div class="meta">
    Mode: <b>${escapeHTML(summary.mode)}</b> · Base: <code>${escapeHTML(summary.baseLabel)}</code> · Head: <code>${escapeHTML(summary.headLabel)}</code> · Theme: ${escapeHTML(summary.theme)} · Scale: ${summary.scale}x ·
    Total: ${summary.counts.total} (PASS: ${summary.counts.pass}, NEW: ${summary.counts.new}, IGNORED: ${summary.counts.ignored}, CHANGED: ${summary.counts.changed}, FAIL: ${summary.counts.fail}) ·
    Compile: ${(summary.timings.compileMs / 1000).toFixed(2)}s · GPU: ${(summary.timings.gpuHeadMs / 1000).toFixed(2)}s+${(summary.timings.gpuBaseMs / 1000).toFixed(2)}s · Diff: ${(summary.timings.diffMs / 1000).toFixed(2)}s · Wall: ${(summary.elapsedMs / 1000).toFixed(2)}s
  </div>
  ${fallbackBanner}
  ${manifestBanner}
  ${retiredBanner}
  ${covBanner}
  ${rows}
</body>
</html>
`;
}

// ---------------------------------------------------------------------------
// Manifest structural integrity & Diff phase engine
// ---------------------------------------------------------------------------
const PROFILE_FIELDS = ['group', 'theme', 'locale', 'scale', 'width', 'height'];
const FORBIDDEN_ALLOW_REMOVED = new Set([
  'all', 'desktop', 'mobile', 'screen', 'action', 'settings-auto', 'roundtrip', 'core',
]);
const ALLOW_REMOVED_WILDCARD_RE = /[*?[\]{}\\/]/;
const PEER_ISSUE_RE = /^(?:parity-peer-|roundtrip-missing-parity-peer)/;

const isValidSceneId = (id) => typeof id === 'string' && id.length > 0 && id === id.trim();
const isPosNum = (v) => typeof v === 'number' && Number.isFinite(v) && v > 0;
const isNonEmptyStr = (v) => typeof v === 'string' && v.trim() !== '';
const formatIssueScope = (iss) => (iss.sceneId ? `${iss.side}:${iss.sceneId}` : (iss.side || 'cli'));

function exactSceneKeys(rec) {
  if (!rec || !isValidSceneId(rec.id)) return [];
  const alias = isNonEmptyStr(rec.baseId) ? rec.baseId : rec.id.replace(/-(?:dark|light)$/, '');
  return alias !== rec.id ? [rec.id, alias] : [rec.id];
}

function diffFields(a, b, fields, skipNullish = false) {
  const changed = [];
  const diffs = [];
  for (const f of fields) {
    if (skipNullish && (a?.[f] == null || b?.[f] == null)) continue;
    if (a?.[f] !== b?.[f]) {
      changed.push(f);
      diffs.push(`${f}: ${JSON.stringify(a?.[f])} -> ${JSON.stringify(b?.[f])}`);
    }
  }
  return { fields: changed, diffs };
}

function parseAllowRemoved(raw) {
  const allowed = new Set();
  const invalid = [];
  for (const part of (Array.isArray(raw) ? raw : [raw]).flatMap((v) => String(v ?? '').split(','))) {
    const token = part.trim();
    if (!token) continue;
    if (ALLOW_REMOVED_WILDCARD_RE.test(token) || FORBIDDEN_ALLOW_REMOVED.has(token.toLowerCase())) {
      invalid.push({
        kind: 'invalid-allow-removed',
        side: 'cli',
        pattern: token,
        message: `--allow-removed pattern "${token}" is forbidden; list exact base scene IDs only`,
      });
    } else {
      allowed.add(token);
    }
  }
  return { allowed, invalid };
}

function resolveScenePNGPath(dir, rec) {
  const rel = isNonEmptyStr(rec?.png) ? rec.png.trim() : `${rec?.id || ''}.png`;
  const root = path.resolve(dir);
  const full = path.resolve(root, rel);
  if (full === root || !full.startsWith(root + path.sep)) throw new Error(`invalid scene PNG path ${JSON.stringify(rel)} outside ${root}`);
  return full;
}

export function validateManifestStructure(manifest, { side = 'head' } = {}) {
  const scenes = Array.isArray(manifest?.scenes) ? manifest.scenes : null;
  const issues = [];
  const byId = new Map();
  const idIndices = new Map();
  const duplicateIds = new Set();
  const issuesByIndex = (scenes || []).map(() => []);
  const push = (kind, message, extra = {}, indices = []) => {
    const iss = { kind, side, ...extra, message };
    issues.push(iss);
    for (const idx of indices) issuesByIndex[idx]?.push(iss);
  };

  if (!scenes || scenes.length === 0) {
    push('manifest-empty', `${side} manifest contains no scenes`);
    return { side, valid: false, byId, duplicateIds, issues, issuesByIndex };
  }

  const manifestThemes = isNonEmptyStr(manifest.theme)
    ? new Set((manifest.theme.trim() === 'both' ? 'dark,light' : manifest.theme).split(',').map((s) => s.trim()).filter(Boolean))
    : null;
  const manifestLocale = isNonEmptyStr(manifest.locale) ? manifest.locale.trim() : null;
  const manifestScale = isPosNum(manifest.scale) ? manifest.scale : null;

  for (let i = 0; i < scenes.length; i++) {
    const rec = scenes[i];
    if (!rec || typeof rec !== 'object' || !isValidSceneId(rec.id)) {
      push('missing-scene-id', `${side} scene #${i} has invalid id ${JSON.stringify(rec?.id)}`, { index: i }, [i]);
      continue;
    }
    if (idIndices.has(rec.id)) {
      idIndices.get(rec.id).push(i);
      duplicateIds.add(rec.id);
    } else {
      idIndices.set(rec.id, [i]);
      byId.set(rec.id, rec);
    }
  }
  for (const id of duplicateIds) {
    const idxs = idIndices.get(id);
    push(
      'duplicate-scene-id',
      `duplicate scene ID "${id}" in ${side} manifest (${idxs.length}x at ${idxs.join(', ')})`,
      { sceneId: id, count: idxs.length, indices: idxs },
      idxs,
    );
  }

  for (let i = 0; i < scenes.length; i++) {
    const rec = scenes[i];
    if (!rec || typeof rec !== 'object' || !isValidSceneId(rec.id)) continue;
    const id = rec.id;

    const bad = [
      ...['width', 'height', 'scale'].filter((f) => rec[f] != null && !isPosNum(rec[f])),
      ...['group', 'theme', 'locale'].filter((f) => rec[f] != null && !isNonEmptyStr(rec[f])),
    ];
    if (bad.length) {
      push('scene-profile-invalid', `${side} scene "${id}" has invalid profile: ${bad.map((f) => `${f}=${JSON.stringify(rec[f])}`).join(', ')}`, { sceneId: id, fields: bad }, [i]);
    }

    const hdrFields = [];
    if (manifestLocale && isNonEmptyStr(rec.locale) && rec.locale !== manifestLocale) hdrFields.push('locale');
    if (manifestScale != null && isPosNum(rec.scale) && rec.scale !== manifestScale) hdrFields.push('scale');
    if (manifestThemes && isNonEmptyStr(rec.theme) && !manifestThemes.has(rec.theme)) hdrFields.push('theme');
    if (hdrFields.length) {
      push('manifest-scene-profile-mismatch', `${side} scene "${id}" contradicts manifest profile (${hdrFields.join(', ')})`, { sceneId: id, fields: hdrFields }, [i]);
    }

    const rawPeer = rec.parityPeer;
    if (rawPeer == null || rawPeer === '') {
      if (rec.kind === 'roundtrip') push('roundtrip-missing-parity-peer', `${side} roundtrip scene "${id}" is missing parityPeer`, { sceneId: id }, [i]);
    } else if (!isValidSceneId(rawPeer)) {
      push('parity-peer-invalid', `${side} scene "${id}" has invalid parityPeer ${JSON.stringify(rawPeer)}`, { sceneId: id, peerId: String(rawPeer) }, [i]);
    } else if (rawPeer === id) {
      push('parity-peer-self', `${side} scene "${id}" references itself as parityPeer`, { sceneId: id, peerId: rawPeer }, [i]);
    } else if (!byId.has(rawPeer)) {
      push('parity-peer-missing', `${side} scene "${id}" references missing parityPeer "${rawPeer}"`, { sceneId: id, peerId: rawPeer }, [i]);
    } else if (duplicateIds.has(rawPeer)) {
      push('parity-peer-ambiguous', `${side} scene "${id}" references duplicated parityPeer "${rawPeer}"`, { sceneId: id, peerId: rawPeer }, [i]);
    } else {
      const seen = new Set([id]);
      let cur = rawPeer;
      while (cur && byId.has(cur) && !duplicateIds.has(cur) && !seen.has(cur)) {
        seen.add(cur);
        const next = byId.get(cur).parityPeer;
        cur = isValidSceneId(next) ? next : null;
      }
      if (cur && seen.has(cur)) {
        push('parity-peer-cycle', `${side} scene "${id}" has cyclic parityPeer chain (${[...seen, cur].join(' -> ')})`, { sceneId: id, peerId: rawPeer }, [i]);
      } else {
        const peerDiff = diffFields(rec, byId.get(rawPeer), PROFILE_FIELDS);
        if (peerDiff.fields.length) {
          push('parity-peer-profile-mismatch', `${side} scene "${id}" parityPeer "${rawPeer}" mismatch: ${peerDiff.diffs.join(', ')}`, { sceneId: id, peerId: rawPeer, fields: peerDiff.fields }, [i]);
        }
      }
    }
  }

  return { side, valid: issues.length === 0, byId, duplicateIds, issues, issuesByIndex };
}

export function evaluateDiffPhase({ headManifest, baseManifest = null, headOut = null, baseOut = null, diffOut = null, opts = {} }) {
  const { channelSlack = 8, pixelSlack = 0.0005, rectTol = 0.5, strict = false, strictDesktop = false } = opts;
  const ignoreSet = new Set(opts.ignore || []);
  const matchedIgnores = new Set();

  const head = validateManifestStructure(headManifest, { side: 'head' });
  const base = baseManifest ? validateManifestStructure(baseManifest, { side: 'base' }) : null;
  const { allowed: allowedRemoved, invalid: invalidAllow } = parseAllowRemoved(opts.allowRemoved || []);
  const manifestIssues = [...head.issues, ...(base?.issues || []), ...invalidAllow];
  const pushIssue = (target, kind, side, message, extra = {}) => {
    const iss = { kind, side, ...extra, message };
    manifestIssues.push(iss);
    target?.push(iss);
    return iss;
  };

  if (base) {
    const hdrDiff = diffFields(baseManifest, headManifest, ['locale', 'scale', 'theme'], true);
    if (hdrDiff.fields.length) {
      pushIssue(null, 'manifest-profile-mismatch', 'pair', `base vs head manifest profile mismatch: ${hdrDiff.diffs.join(', ')}`, { fields: hdrDiff.fields });
    }
  }

  const headCache = new Map();
  const loadHead = (rec, decode = true) => {
    const key = `${rec.id}\0${rec.png || ''}`;
    let entry = headCache.get(key);
    if (!entry) {
      const buf = readFileSync(resolveScenePNGPath(headOut, rec));
      if (buf.length < 8 || !buf.subarray(0, 8).equals(PNG_SIG)) throw new Error('Not a valid PNG buffer');
      entry = { buf, img: null };
      headCache.set(key, entry);
    }
    if (decode && !entry.img) entry.img = decodePNG(entry.buf);
    return entry.img;
  };
  const comparePair = (aRec, aImg, bRec, bImg, diffName) => {
    const px = compareRGBAImages(aImg, bImg, { channelSlack, pixelSlack, renderDiff: Boolean(diffOut) });
    const layout = diffSceneMetadata(aRec, bRec, { rectTol });
    let diffImage = null;
    if (diffOut && px.changed && px.triptychPNG) {
      writeFileSync(path.join(diffOut, diffName), px.triptychPNG);
      diffImage = `diffs/${diffName}`;
    }
    return { px, layout, diffImage };
  };
  const sceneRow = (rec, id, fields) => ({
    id, group: rec.group || 'unknown', kind: rec.kind || 'screen',
    tags: Array.isArray(rec.tags) ? rec.tags : [], description: rec.description || '',
    renderMs: rec.renderMs ?? 0, untracked: rec.untracked ?? 0,
    selfParity: null, pixel: null, layout: null, diffImage: null, ...fields,
  });

  const headScenes = Array.isArray(headManifest?.scenes) ? headManifest.scenes : [];
  const sceneResults = [];
  let anyFail = manifestIssues.length > 0;
  let anyChanged = false;
  let anyDesktopChanged = false;

  for (let i = 0; i < headScenes.length; i++) {
    const hRec = headScenes[i] || {};
    const validId = isValidSceneId(hRec.id);
    const headIssues = head.issuesByIndex[i] || [];
    const issues = [...(Array.isArray(hRec.issues) ? hRec.issues : []), ...headIssues];
    const ignored = validId && matchSceneIgnore(hRec, ignoreSet, matchedIgnores, { strictDesktop });
    const isHeadDup = validId && head.duplicateIds.has(hRec.id);
    const hasPeerErr = headIssues.some((iss) => PEER_ISSUE_RE.test(iss.kind));
    const bRec = validId && base ? base.byId.get(hRec.id) : null;
    const isBaseDup = validId && Boolean(base?.duplicateIds.has(hRec.id));

    if (bRec) {
      if (base.issues.length) issues.push(...base.issues.filter((iss) => iss.sceneId === hRec.id));
      if (!isBaseDup) {
        const profFields = bRec.baseId && hRec.baseId ? [...PROFILE_FIELDS, 'baseId'] : PROFILE_FIELDS;
        const profDiff = diffFields(bRec, hRec, profFields);
        if (profDiff.fields.length) {
          pushIssue(issues, 'scene-profile-changed', 'pair', `scene "${hRec.id}" profile changed vs base: ${profDiff.diffs.join(', ')}`, { sceneId: hRec.id, fields: profDiff.fields });
        }
        const bPeer = typeof bRec.parityPeer === 'string' ? bRec.parityPeer.trim() : '';
        const hPeer = typeof hRec.parityPeer === 'string' ? hRec.parityPeer.trim() : '';
        if (bPeer && bPeer !== hPeer) {
          pushIssue(
            issues,
            hPeer ? 'parity-peer-changed' : 'parity-peer-removed',
            'pair',
            hPeer ? `scene "${hRec.id}" changed parityPeer from "${bPeer}" to "${hPeer}"` : `scene "${hRec.id}" removed parityPeer "${bPeer}" that existed in base`,
            hPeer ? { sceneId: hRec.id, peerId: hPeer, previousPeerId: bPeer } : { sceneId: hRec.id, peerId: bPeer },
          );
        }
      }
    }

    let selfParity = null;
    if (headOut && validId && !isHeadDup && !hasPeerErr && isValidSceneId(hRec.parityPeer) && head.byId.has(hRec.parityPeer)) {
      const peerRec = head.byId.get(hRec.parityPeer);
      try {
        const { px, layout, diffImage } = comparePair(peerRec, loadHead(peerRec), hRec, loadHead(hRec), `${hRec.id}.self-parity.diff.png`);
        selfParity = {
          peer: peerRec.id,
          failed: px.changed || layout.changed,
          diffImage,
          pixel: { diffPixels: px.diffPixels, diffRatio: px.diffRatio, maxChannelDelta: px.maxChannelDelta, diffBBox: px.diffBBox },
          layout,
        };
      } catch (err) {
        pushIssue(issues, 'invalid-scene-png', 'head', `failed to load self-parity PNG for "${hRec.id}" vs "${peerRec.id}": ${err.message}`, { sceneId: hRec.id });
      }
    }

    let pixel = null;
    let layout = null;
    let diffImage = null;
    const isNewScene = Boolean(baseManifest && validId && !bRec);
    if (bRec && headOut && baseOut && !isHeadDup && !isBaseDup) {
      try {
        const bImg = decodePNG(readFileSync(resolveScenePNGPath(baseOut, bRec)));
        const res = comparePair(bRec, bImg, hRec, loadHead(hRec), `${hRec.id}.diff.png`);
        diffImage = res.diffImage;
        layout = res.layout;
        const { sameDims, diffPixels, diffRatio, maxChannelDelta, diffBBox, changed } = res.px;
        pixel = { sameDims, diffPixels, diffRatio, maxChannelDelta, diffBBox, changed };
      } catch (err) {
        pushIssue(issues, 'invalid-scene-png', 'pair', `failed to load base/head PNG for "${hRec.id}": ${err.message}`, { sceneId: hRec.id });
      }
    } else if (headOut && validId && !isHeadDup && !selfParity && !issues.some((iss) => iss.kind === 'invalid-scene-png')) {
      try {
        loadHead(hRec, false);
      } catch (err) {
        pushIssue(issues, 'invalid-scene-png', 'head', `failed to load head PNG for "${hRec.id}": ${err.message}`, { sceneId: hRec.id });
      }
    }

    const hasBaseDiff = Boolean(pixel?.changed || layout?.changed);
    const status = (issues.length > 0 || selfParity?.failed) ? 'FAIL'
      : isNewScene ? 'NEW'
      : hasBaseDiff && ignored ? 'IGNORED'
      : hasBaseDiff ? 'CHANGED'
      : 'PASS';

    if (status === 'FAIL') anyFail = true;
    if (status === 'CHANGED') {
      anyChanged = true;
      if (hRec.group === 'desktop') anyDesktopChanged = true;
    }
    sceneResults.push(sceneRow(hRec, validId ? hRec.id : `<invalid-id#${i}>`, { status, issues, selfParity, pixel, layout, diffImage }));
  }

  const retiredScenes = [];
  const matchedAllow = new Set();
  if (base) {
    for (const [bId, bRec] of base.byId) {
      if (head.byId.has(bId)) continue;
      const hits = exactSceneKeys(bRec).filter((k) => allowedRemoved.has(k));
      if (hits.length) {
        for (const k of hits) matchedAllow.add(k);
        retiredScenes.push({ id: bRec.id, baseId: bRec.baseId || bRec.id });
        continue;
      }
      const iss = pushIssue(null, 'missing-base-scene', 'pair', `scene "${bId}" existed in base manifest but is missing from head (pass --allow-removed ${bId} only for intentional retirement)`, { sceneId: bId });
      anyFail = true;
      sceneResults.push(sceneRow(bRec, bRec.id, {
        status: 'FAIL',
        missingFromHead: true,
        renderMs: 0,
        untracked: 0,
        issues: [iss, ...(base.issues.length ? base.issues.filter((i) => i.sceneId === bId) : [])],
      }));
    }
  }

  const counts = { total: sceneResults.length, pass: 0, new: 0, ignored: 0, changed: 0, fail: 0 };
  for (const s of sceneResults) counts[s.status.toLowerCase()]++;
  const unusedIgnores = [...ignoreSet].filter((k) => !matchedIgnores.has(k));
  const unusedAllowRemoved = [...allowedRemoved].filter((k) => !matchedAllow.has(k));
  const ignoreBypassError = evaluateStrictDesktopIgnoreBypass(
    headScenes.filter((s) => isValidSceneId(s?.id)),
    ignoreSet,
    { strictDesktop },
  );
  const shouldFail = anyFail || Boolean(ignoreBypassError) || (strict && anyChanged) || (strictDesktop && anyDesktopChanged);

  return {
    sceneResults, counts, anyFail, anyChanged, anyDesktopChanged, shouldFail,
    unusedIgnores, ignoreBypassError, manifestIssues, retiredScenes, unusedAllowRemoved,
  };
}

// ---------------------------------------------------------------------------
// CLI argument parser & main driver
// ---------------------------------------------------------------------------
function printHelp() {
  console.log(`AMDL Hardware-GPU Visual, Layout, Accessibility & Coverage Diff Gate
Automatically discovers all Settings sections and interactive controls (tabs,
segments, switches, modals, hover, scroll, drags, focus, roundtrips), compiles
Base & Head in parallel, renders on the local hardware GPU, and measures real
Go compiler UI statement & changed-line coverage.

Usage:
  make gpu-diff [BASE=origin/main] [SCENES=all] [THEME=dark] [SCALE=1] [LOCALE=en]
  node .github/scripts/gpu-visual-diff.mjs [options]

Common workflows:
  make gpu-diff                                    # Full auto-discovered matrix vs origin/main
  STRICT_DESKTOP=1 make gpu-diff                   # Fail on ANY desktop visual/layout/a11y diff
  THEME=both make gpu-diff                         # Exhaustive Dark + Light dual-theme sweep
  SELF_ONLY=1 make gpu-diff                        # Single-branch invariants + roundtrips (~2s)
  SCENES=player THEME=both SCALE=2 make gpu-diff   # Deep @2x dual-theme player audit
  node .github/scripts/gpu-visual-diff.mjs --list-scenes

Options:
  --base <ref>          Git ref to compare against (default: origin/main)
  --head <ref>          Compare a git ref instead of the current working tree
  --head-dir <path>     Run against another AMDL checkout/worktree directory (read-only)
  --self-only           Run single-revision invariants + roundtrip self-parity only
  --scenes <csv>        Scene IDs, groups (desktop, mobile, all), or tags (core, player, settings, settings-auto, modals, actions, tabs, scroll, drag, hover, roundtrip, spatial)
  --ignore <csv>        Comma-separated scene IDs or tags with intentional changes (downgraded to IGNORED)
  --allow-removed <csv> Exact base scene IDs (or baseId) intentionally retired in Head (no tags or wildcards)
  --theme <mode>        Theme to render: dark, light, or both (default: dark)
  --scale <num>         Render scale factor, e.g. 1 or 2 (default: 1)
  --locale <lang>       Locale: en, zh-Hans, zh-Hant, ja (default: en)
  --no-coverage         Disable Go compiler -coverprofile measurement on Head
  --min-diff-coverage <p> Fail if changed UI executable lines covered on GPU < p% (0..100)
  --min-diff-stmts <n>  Minimum touched UI statements before --min-diff-coverage enforces (default: 0)
  --list-scenes         List the matching scenes for this revision and capture profile
  --out <dir>           Directory to keep PNGs, 3-up diffs, summary.json, and report.html
  --strict              Exit 1 if any non-ignored scene differs or fails an invariant
  --strict-desktop      Exit 1 if any non-ignored desktop scene differs or fails an invariant
  --channel-slack <n>   Per-channel RGBA slack 0..255 (default: 8)
  --pixel-slack <f>     Max allowed differing pixel ratio (default: 0.0005)
  --rect-tol <dip>      Max allowed DIP rect delta (default: 0.5)
  --json                Emit machine-readable JSON summary
  --help                Print this help`);
}

export function parseArgs(argv) {
  const opts = {
    base: 'origin/main',
    head: null,
    headDir: null,
    selfOnly: false,
    scenes: 'all',
    ignore: [],
    allowRemoved: [],
    theme: 'dark',
    scale: 1,
    locale: 'en',
    coverage: true,
    minDiffCoverage: null,
    minDiffStmts: 0,
    listScenes: false,
    out: null,
    strict: false,
    strictDesktop: false,
    channelSlack: 8,
    pixelSlack: 0.0005,
    rectTol: 0.5,
    json: false,
    help: false,
  };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (!['--self-only', '--no-coverage', '--list-scenes', '--strict', '--strict-desktop', '--json', '--help', '-h'].includes(a) &&
        (!argv[i + 1]?.trim() || argv[i + 1].startsWith('--'))) throw new Error(`Missing value for ${a}`);
    if (a === '--base') opts.base = argv[++i];
    else if (a === '--head') opts.head = argv[++i];
    else if (a === '--head-dir') opts.headDir = path.resolve(argv[++i]);
    else if (a === '--self-only') opts.selfOnly = true;
    else if (a === '--scenes') opts.scenes = argv[++i];
    else if (a === '--ignore') opts.ignore = String(argv[++i] || '').split(',').map((s) => s.trim()).filter(Boolean);
    else if (a === '--allow-removed') opts.allowRemoved.push(...String(argv[++i] || '').split(',').map((s) => s.trim()).filter(Boolean));
    else if (a === '--theme') opts.theme = argv[++i];
    else if (a === '--scale') opts.scale = Number(argv[++i]);
    else if (a === '--locale') opts.locale = argv[++i];
    else if (a === '--no-coverage') opts.coverage = false;
    else if (a === '--min-diff-coverage') opts.minDiffCoverage = Number(argv[++i]);
    else if (a === '--min-diff-stmts') opts.minDiffStmts = Number(argv[++i]);
    else if (a === '--list-scenes') opts.listScenes = true;
    else if (a === '--out') opts.out = path.resolve(argv[++i]);
    else if (a === '--strict') opts.strict = true;
    else if (a === '--strict-desktop') opts.strictDesktop = true;
    else if (a === '--channel-slack') opts.channelSlack = Number(argv[++i]);
    else if (a === '--pixel-slack') opts.pixelSlack = Number(argv[++i]);
    else if (a === '--rect-tol') opts.rectTol = Number(argv[++i]);
    else if (a === '--json') opts.json = true;
    else if (a === '--help' || a === '-h') opts.help = true;
    else throw new Error(`Unknown option: ${a} (run with --help for usage)`);
  }
  for (const [flag, value, min, max] of [
    ['--scale', opts.scale, 0.5, 3],
    ['--channel-slack', opts.channelSlack, 0, 255],
    ['--pixel-slack', opts.pixelSlack, 0, 1],
    ['--rect-tol', opts.rectTol, 0, Number.MAX_SAFE_INTEGER],
    ['--min-diff-coverage', opts.minDiffCoverage ?? 0, 0, 100],
    ['--min-diff-stmts', opts.minDiffStmts, 0, Number.MAX_SAFE_INTEGER],
  ]) {
    if (!Number.isFinite(value) || value < min || value > max) throw new Error(`Invalid ${flag}: ${value}`);
  }
  if (!['dark', 'light', 'both', 'all'].includes(opts.theme)) throw new Error(`Invalid --theme: ${opts.theme}`);
  if (!['en', 'zh-Hans', 'zh-Hant', 'ja'].includes(opts.locale)) throw new Error(`Invalid --locale: ${opts.locale}`);
  const selectors = opts.scenes.split(',').map((s) => s.trim());
  if (selectors.includes('') || (selectors.includes('all') && selectors.length > 1)) throw new Error('Invalid --scenes filter');
  if (!opts.coverage && opts.minDiffCoverage > 0) throw new Error('--no-coverage conflicts with --min-diff-coverage');
  return opts;
}

export function evaluateDiffCoverageGate(changedLines, { minDiffCoverage = null, minDiffStmts = 0 } = {}) {
  if (minDiffCoverage == null || !Number.isFinite(minDiffCoverage) || minDiffCoverage <= 0) {
    return { failed: false, reason: null };
  }
  if (!changedLines || changedLines.executableTouched <= 0) {
    return { failed: false, reason: null };
  }
  const minStmts = Number.isFinite(minDiffStmts) && minDiffStmts > 0 ? minDiffStmts : 0;
  if (changedLines.executableTouched < minStmts) {
    return { failed: false, reason: null };
  }
  if (changedLines.coveredTouched * 100 >= changedLines.executableTouched * minDiffCoverage) {
    return { failed: false, reason: null };
  }
  const thresholdNote = minStmts > 0 ? ` (min ${minDiffCoverage}% when >= ${minStmts} touched stmts)` : ` (min ${minDiffCoverage}%)`;
  return {
    failed: true,
    reason: `changed UI lines covered on GPU = ${changedLines.pct}% (${changedLines.coveredTouched}/${changedLines.executableTouched} stmts)${thresholdNote} — add or extend scenes in apps/desktop/internal/ui/gpu_visual_diff_suites_test.go so new/changed desktop UI executes on the hardware GPU.`,
  };
}

export function matchSceneIgnore(rec, ignoreSet, matchedIgnores, { strictDesktop = false } = {}) {
  if (ignoreSet.size === 0) return false;
  const keys = strictDesktop
    ? [rec.id, rec.baseId, ...(rec.tags || [])].filter(Boolean)
    : [rec.id, rec.baseId, rec.group, rec.kind, ...(rec.tags || [])].filter(Boolean);
  // Also allow canonical ID stripped of -dark / -light suffix for older manifests.
  const stripped = rec.id.replace(/-(?:dark|light)$/, '');
  if (stripped !== rec.id) keys.push(stripped);
  let hit = false;
  for (const k of keys) {
    if (ignoreSet.has(k)) {
      matchedIgnores.add(k);
      hit = true;
    }
  }
  return hit;
}

export function evaluateStrictDesktopIgnoreBypass(scenes, ignoreSet, { strictDesktop = false } = {}) {
  if (!strictDesktop || !ignoreSet || ignoreSet.size === 0) return null;
  const desktopScenes = (scenes || []).filter((s) => s.group === 'desktop');
  if (desktopScenes.length === 0) return null;
  if (!desktopScenes.every((s) => matchSceneIgnore(s, ignoreSet, new Set(), { strictDesktop: true }))) {
    return null;
  }
  return `strict-desktop --ignore pattern(s) (${[...ignoreSet].join(', ')}) match all ${desktopScenes.length} desktop scene${desktopScenes.length === 1 ? '' : 's'}; list only the specific scenes or feature tags intentionally changed`;
}

const GO_DIAG_RE = /^(.+?\.go):(\d+)(?::\d+)?:\s*(.+)$/;
const PROBE_DIAG_FILE_RE = /(?:^|[\\/])gpu_visual_diff[^\\/]*_test\.go$/;
const INFRA_COMPILE_RE = /spawn error\b|killed by signal\b|signal:\s*killed|\bout of memory\b|cannot allocate memory|internal compiler error|\bfatal error:|(?:reading|parsing|invalid)\s+overlay|(?:^|\s)(?:#\s*)?cgo\b|\bpkg-config\b|\b(?:ENOENT|EACCES|EPERM|ENOSPC|ENOMEM|EROFS|EIO)\b/i;
const PROBE_FATAL_DIAG_RE = /\bsyntax error\b|\bexpected\s|\billegal character\b|\bunterminated\b|requires newer Go version|\b(?:no required module provides package|cannot find module providing package)\s+(?!amdl\/)|\bpackage\s+(?!amdl\/)\S+\s+is not in (?:std|GOROOT)|\bcannot find package "(?!amdl\/)/i;
const PROBE_API_INCOMPAT_RE = /\b(?:undefined|has no field or method|unknown field|cannot (?:use|assign|convert|refer to unexported|call non-function|index|range over|take (?:the )?address of)|too (?:many|few)|not enough|wrong number of|assignment mismatch|does not implement|missing method|mismatched types|invalid (?:operation|composite literal|indirect|type assertion)|impossible type assertion|unexported field|missing type in composite literal|multiple-value\b[^\n]*single-value context|used as value|is not a (?:type|struct type)|redeclared in this block)\b|package amdl\/\S+ is not in (?:std|GOROOT)|cannot find package "amdl\/|no required module provides package amdl\//;
const PROBE_API_CASCADE_RE = /\b(?:declared and not used|imported and not used|cannot infer|not enough type arguments|too many type arguments|invalid type|does not satisfy)\b/i;

function classifyBaseCompileFallback(reason) {
  const raw = reason instanceof Error ? reason.message : String(reason || 'Base GPU probe compile failed');
  if ((reason && typeof reason === 'object' && reason.isInfraError) || INFRA_COMPILE_RE.test(raw)) return null;
  const diags = raw.split(/\r?\n/)
    .filter((l) => l && !/^\s/.test(l) && !l.startsWith('#'))
    .map((l) => { const m = GO_DIAG_RE.exec(l.trimEnd()); return m && { line: l.trim(), file: m[1], msg: m[3].trim() }; })
    .filter(Boolean);
  if (diags.length === 0 || diags.some((d) => !PROBE_DIAG_FILE_RE.test(d.file))) return null;
  const real = diags.filter((d) => !/^too many errors$/i.test(d.msg));
  if (real.length === 0 || real.some((d) => PROBE_FATAL_DIAG_RE.test(d.msg))) return null;
  const firstApi = real.find((d) => PROBE_API_INCOMPAT_RE.test(d.msg));
  if (!firstApi || !real.every((d) => PROBE_API_INCOMPAT_RE.test(d.msg) || PROBE_API_CASCADE_RE.test(d.msg))) return null;
  return { summary: firstApi.line, reason: raw };
}

export function resolveCompilePair(headOutcome, baseOutcome) {
  if (!headOutcome || headOutcome.status === 'rejected') {
    const err = headOutcome?.reason;
    throw err instanceof Error ? err : new Error(String(err || 'Head GPU probe compile failed'));
  }
  if (baseOutcome && baseOutcome.status === 'rejected') {
    const fallback = classifyBaseCompileFallback(baseOutcome.reason);
    if (!fallback) {
      const raw = baseOutcome.reason instanceof Error ? baseOutcome.reason.message : String(baseOutcome.reason || 'Base GPU probe compile failed');
      throw new Error(`Base GPU probe compile failed (cannot fall back to self-only): ${raw}`, { cause: baseOutcome.reason });
    }
    return { hasBase: false, baseFallback: fallback };
  }
  return {
    hasBase: Boolean(baseOutcome && baseOutcome.status === 'fulfilled'),
    baseFallback: null,
  };
}

export async function runGpuVisualDiff(opts, deps = {}) {
  const started = performance.now();
  const scriptDir = path.dirname(fileURLToPath(import.meta.url));
  const scriptRepoRoot = path.resolve(scriptDir, '../..');
  const headRepoDir = opts.headDir || process.cwd();
  const makeFontconfig = deps.createFontconfig ?? createPinnedFontconfig;

  const keepOut = Boolean(opts.out);
  const outRoot = opts.out || mkdtempSync(path.join(os.tmpdir(), 'amdl-gpu-diff-'));
  mkdirSync(outRoot, { recursive: true });
  const tmpWork = mkdtempSync(path.join(os.tmpdir(), 'amdl-gpu-diff-work-'));

  let baseWorktree = null;
  let headWorktree = null;

  try {
    const fontconfig = makeFontconfig(headRepoDir, tmpWork, {
      fallbackRepoDir: scriptRepoRoot,
      locale: opts.locale,
    });

    let headDir = headRepoDir;
    let headLabel = opts.headDir ? `worktree:${path.basename(opts.headDir)}` : 'working-tree';
    if (opts.head) {
      const headSha = resolveGitRef(headRepoDir, opts.head);
      headLabel = `${opts.head} (${headSha.slice(0, 8)})`;
      headWorktree = path.join(tmpWork, 'wt-head');
      addDetachedWorktree(headRepoDir, headWorktree, headSha);
      headDir = headWorktree;
    }

    const probeSourceRoot = [headDir, headRepoDir, scriptRepoRoot].find((r) => r && existsSync(path.join(r, PROBE_ENTRY_REL_PATH)));
    if (!probeSourceRoot) throw new Error(`Probe entry file ${PROBE_ENTRY_REL_PATH} missing in ${headDir}`);

    let baseDir = null;
    let baseLabel = 'none (self-only)';
    let baseSha = null;
    if (!opts.selfOnly) {
      baseSha = resolveGitRef(headRepoDir, opts.base);
      baseLabel = `${opts.base} (${baseSha.slice(0, 8)})`;
      baseWorktree = path.join(tmpWork, 'wt-base');
      addDetachedWorktree(headRepoDir, baseWorktree, baseSha);
      baseDir = baseWorktree;
    }

    const headOut = path.join(outRoot, 'head');
    const baseOut = path.join(outRoot, 'base');
    const diffOut = path.join(outRoot, 'diffs');
    mkdirSync(headOut, { recursive: true });
    mkdirSync(diffOut, { recursive: true });

    // 1. PARALLEL compile of Head (+ optional Base) test binaries!
    // If Head compiles cleanly but an older Base cannot compile the injected
    // probe (e.g. after a UI API refactor), automatically degrade to Head-only
    // invariants & self-parity rather than deadlocking commits/CI.
    const compileStart = performance.now();
    const headBin = path.join(tmpWork, 'ui-head.test');
    const baseBin = path.join(tmpWork, 'ui-base.test');
    const compileJobs = [
      compileProbeBinary(headDir, headBin, { probeSourceRoot, withCover: opts.coverage }),
    ];
    if (baseDir) {
      compileJobs.push(compileProbeBinary(baseDir, baseBin, { probeSourceRoot, withCover: false }));
    }
    const [headCompileOutcome, baseCompileOutcome = null] = await Promise.allSettled(compileJobs);
    const { hasBase, baseFallback } = resolveCompilePair(headCompileOutcome, baseCompileOutcome);
    const compileMs = performance.now() - compileStart;

    // 2. SEQUENTIAL hardware GPU execution (zero Vulkan GPU contention!)
    const coverProfilePath = opts.coverage ? path.join(tmpWork, 'head-ui.cov') : null;
    const headRun = await executeProbeBinary(headBin, headDir, headOut, {
      scenes: opts.scenes,
      theme: opts.theme,
      scale: opts.scale,
      locale: opts.locale,
      fontconfig,
      coverProfilePath,
    });
    const baseRun = hasBase
      ? await executeProbeBinary(baseBin, baseDir, baseOut, {
          scenes: opts.scenes,
          theme: opts.theme,
          scale: opts.scale,
          locale: opts.locale,
          fontconfig,
          coverProfilePath: null,
        })
      : null;

    // 3. Diff phase (fast-path raw buffer identity + pixel/layout/a11y/self-parity)
    const diffStart = performance.now();
    const diff = evaluateDiffPhase({
      headManifest: headRun.manifest,
      baseManifest: baseRun?.manifest || null,
      headOut,
      baseOut: baseRun ? baseOut : null,
      diffOut,
      opts,
    });
    const diffMs = performance.now() - diffStart;

    // 4. Parse real Go compiler coverage + changed-line coverage audit
    let coverage = null;
    if (coverProfilePath) {
      const parsed = parseCoverProfile(readFileSync(coverProfilePath, 'utf8'));
      if (parsed.totalStmts <= 0) throw new Error('GPU probe coverage contains no executable statements');
      let changedLines = null;
      if (!opts.selfOnly) {
        const touched = collectChangedUiLines(headRepoDir, baseSha, opts.head);
        // Explicit zero counts distinguish a clean diff from missing evidence.
        changedLines = auditChangedLineCoverage(parsed, touched);
      }
      const handlers = auditInteractiveHandlers(headDir, parsed);
      coverage = {
        totalStmts: parsed.totalStmts,
        coveredStmts: parsed.coveredStmts,
        pct: parsed.pct,
        handlers,
        topUncoveredFiles: parsed.files.slice(0, 10),
        changedLines,
      };
    }

    const diffCovGate = evaluateDiffCoverageGate(coverage?.changedLines, {
      minDiffCoverage: opts.minDiffCoverage,
      minDiffStmts: opts.minDiffStmts,
    });
    const diffCovFailed = diffCovGate.failed;
    const summary = {
      mode: baseFallback ? 'self-only-fallback' : (opts.selfOnly ? 'self-only' : 'base-vs-head'),
      baseLabel,
      baseSha,
      headLabel,
      baseFallback,
      strictMode: Boolean(opts.strict || opts.strictDesktop),
      scenesFilter: opts.scenes,
      theme: opts.theme,
      scale: opts.scale,
      locale: opts.locale,
      fonts: fontconfig
        ? {
            schema: PINNED_FONT_SCHEMA,
            tier: fontconfig.tier,
            locale: fontconfig.locale,
            sansFamilies: fontconfig.sansFamilies,
            monoFamilies: fontconfig.monoFamilies,
            fingerprint: fontconfig.fingerprint,
            files: fontconfig.files,
          }
        : null,
      unusedIgnores: diff.unusedIgnores,
      unusedAllowRemoved: diff.unusedAllowRemoved,
      retiredScenes: diff.retiredScenes,
      manifestIssues: diff.manifestIssues,
      elapsedMs: Math.round(performance.now() - started),
      timings: {
        compileMs: Math.round(compileMs),
        gpuHeadMs: Math.round(headRun.manifest.totalMs),
        gpuBaseMs: baseRun ? Math.round(baseRun.manifest.totalMs) : 0,
        diffMs: Math.round(diffMs),
      },
      probeMs: {
        head: Math.round(headRun.manifest.totalMs),
        base: baseRun ? Math.round(baseRun.manifest.totalMs) : 0,
      },
      coverage,
      diffCovGate,
      ignoreBypassError: diff.ignoreBypassError,
      outDir: outRoot,
      counts: diff.counts,
      scenes: diff.sceneResults,
    };

    const shouldFail = diff.shouldFail || diffCovFailed;
    const keepArtifacts = keepOut || diff.anyFail || diffCovFailed || Boolean(diff.ignoreBypassError) || diff.anyChanged || diff.counts.new > 0 || diff.retiredScenes.length > 0;
    if (keepArtifacts) {
      writeFileSync(path.join(outRoot, 'summary.json'), JSON.stringify(summary, null, 2) + '\n', 'utf8');
      writeFileSync(path.join(outRoot, 'report.html'), buildHTMLReport(summary), 'utf8');
    } else {
      rmSync(outRoot, { recursive: true, force: true });
      summary.outDir = null;
    }

    return { summary, exitCode: shouldFail ? 1 : 0 };
  } finally {
    removeWorktreeSafe(headRepoDir, baseWorktree);
    removeWorktreeSafe(headRepoDir, headWorktree);
    rmSync(tmpWork, { recursive: true, force: true });
  }
}

export function printHumanSummary(summary) {
  console.log(`\ngpu-visual-diff (${summary.mode}) · Base: ${summary.baseLabel} · Head: ${summary.headLabel} · theme=${summary.theme} scale=${summary.scale}x locale=${summary.locale}`);
  const t = summary.timings;
  console.log(`  Timings: compile(parallel)=${(t.compileMs / 1000).toFixed(2)}s · GPU head=${t.gpuHeadMs}ms${t.gpuBaseMs ? ` base=${t.gpuBaseMs}ms` : ''} · diff=${t.diffMs}ms · total=${(summary.elapsedMs / 1000).toFixed(2)}s`);
  console.log(`  Scenes:  total=${summary.counts.total} (PASS=${summary.counts.pass}, NEW=${summary.counts.new}, IGNORED=${summary.counts.ignored}, CHANGED=${summary.counts.changed}, FAIL=${summary.counts.fail})`);
  if (summary.baseFallback) {
    console.log(`  warn: base ${summary.baseLabel} failed to compile with current GPU probe (likely an API/signature refactor between Base and Head); degraded to Head-only invariants + self-parity.`);
    console.log(`        cause: ${summary.baseFallback.summary}`);
    if (summary.strictMode) {
      console.log(`        note: Base-vs-Head pixel diff was skipped under strict mode due to base compile incompatibility; Head invariants and self-parity are still strictly enforced.`);
    }
  }
  if (summary.unusedIgnores && summary.unusedIgnores.length > 0) {
    console.log(`  warn: unused --ignore pattern(s) matched 0 scenes: ${summary.unusedIgnores.join(', ')}`);
  }
  if (summary.unusedAllowRemoved?.length) {
    console.log(`  warn: unused --allow-removed scene ID(s) matched 0 removed base scenes (exact IDs only): ${summary.unusedAllowRemoved.join(', ')}`);
  }
  if (summary.retiredScenes?.length) {
    console.log(`  note: ${summary.retiredScenes.length} base scene(s) intentionally retired via --allow-removed: ${summary.retiredScenes.map((s) => s.id).join(', ')}`);
  }
  if (summary.coverage) {
    const cl = summary.coverage.changedLines;
    const hd = summary.coverage.handlers;
    const scopeTxt = summary.scenesFilter && summary.scenesFilter !== 'all' ? ` [scope: --scenes=${summary.scenesFilter}]` : '';
    const hdTxt = hd ? ` · interactive handlers: ${hd.pct}% (${hd.covered}/${hd.total})` : '';
    const clTxt = cl ? ` · changed UI lines on GPU: ${cl.pct}% (${cl.coveredTouched}/${cl.executableTouched} stmts)` : '';
    console.log(`  Coverage (Go compiler${scopeTxt}): ${summary.coverage.pct}% (${summary.coverage.coveredStmts}/${summary.coverage.totalStmts} stmts)${hdTxt}${clTxt}`);
    if (cl && cl.uncoveredBlocks.length > 0) {
      console.log(`  Uncovered changed UI blocks (${cl.uncoveredBlocks.length}, showing up to 8):`);
      for (const blk of cl.uncoveredBlocks.slice(0, 8)) {
        console.log(`    - ${blk}`);
      }
    }
  }
  if (summary.manifestIssues?.length) {
    console.log(`  FAIL [manifest] ${summary.manifestIssues.length} manifest integrity issue(s) detected:`);
    for (const iss of summary.manifestIssues.slice(0, 20)) {
      console.log(`    - [${iss.kind}] (${formatIssueScope(iss)}) ${iss.message}`);
    }
    if (summary.manifestIssues.length > 20) {
      console.log(`    ... and ${summary.manifestIssues.length - 20} more (see summary.json / report.html)`);
    }
  }
  if (summary.diffCovGate?.failed) {
    console.log(`  FAIL [diff-coverage] ${summary.diffCovGate.reason}`);
  }
  if (summary.ignoreBypassError) {
    console.log(`  FAIL [strict-desktop] ${summary.ignoreBypassError}`);
  }
  console.log('');
  for (const sc of summary.scenes) {
    if (sc.status === 'PASS' && summary.counts.total > 35) continue; // Keep terminal focused when running exhaustive 90+ matrix; full list in summary.json & report.html
    const tag = sc.status.padEnd(7);
    const px = sc.pixel ? `px=${(sc.pixel.diffRatio * 100).toFixed(3)}% (${sc.pixel.diffPixels})` : 'px=—';
    const lay = sc.layout
      ? `rectMax=${sc.layout.maxRectDelta}DIP moved=${sc.layout.movedNodes.length} state=${sc.layout.stateChanges.length} +${sc.layout.addedNodes.length}/-${sc.layout.removedNodes.length}`
      : 'layout=—';
    console.log(`  [${tag}] ${sc.id.padEnd(42)} (${sc.group.padEnd(7)}) ${px.padEnd(22)} ${lay}`);
    for (const iss of sc.issues || []) {
      console.log(`            ! [${iss.kind}] ${iss.message}`);
    }
    if (sc.selfParity?.failed) {
      const sp = sc.selfParity;
      console.log(`            ! [self-parity vs ${sp.peer}] px=${(sp.pixel.diffRatio * 100).toFixed(3)}% (${sp.pixel.diffPixels}px), rectMax=${sp.layout.maxRectDelta}DIP, moved=${sp.layout.movedNodes.length}, state=${sp.layout.stateChanges.length}, +${sp.layout.addedNodes.length}/-${sp.layout.removedNodes.length}`);
      for (const st of sp.layout.stateChanges.slice(0, 3)) {
        console.log(`              ~ state ${st.role} "${st.name}" .${st.field}: ${st.base} -> ${st.head}`);
      }
    }
    if (sc.layout?.changed && sc.status !== 'IGNORED') {
      for (const m of sc.layout.movedNodes.slice(0, 4)) {
        console.log(`            ~ moved ${m.role} "${m.name}": dx=${m.dx}, dy=${m.dy}, dw=${m.dw}, dh=${m.dh} DIP`);
      }
      for (const tb of sc.layout.textBoxDiffs.slice(0, 4)) {
        console.log(`            ~ text "${tb.text}": dx=${tb.dx}, dy=${tb.dy}, dw=${tb.dw}, dh=${tb.dh} DIP`);
      }
      for (const st of sc.layout.stateChanges.slice(0, 4)) {
        console.log(`            ~ state ${st.role} "${st.name}" .${st.field}: ${st.base} -> ${st.head}`);
      }
      for (const r of sc.layout.removedNodes.slice(0, 3)) {
        console.log(`            - a11y ${r.role} "${r.name}"`);
      }
      for (const a of sc.layout.addedNodes.slice(0, 3)) {
        console.log(`            + a11y ${a.role} "${a.name}"`);
      }
    }
  }
  if (summary.counts.pass > 0 && summary.counts.total > 35) {
    console.log(`  (${summary.counts.pass} PASS scenes omitted from terminal output; full matrix in summary.json & report.html)`);
  }
  if (summary.outDir) {
    console.log(`\nArtifacts kept at: ${summary.outDir}`);
    console.log(`  HTML report:  ${path.join(summary.outDir, 'report.html')}`);
    console.log(`  JSON summary: ${path.join(summary.outDir, 'summary.json')}`);
    const firstIssue = summary.scenes.find((s) => (s.status === 'FAIL' || s.status === 'CHANGED') && !s.missingFromHead);
    if (firstIssue) {
      console.log(`  Next: inspect report.html, or zoom in at @2x with:`);
      console.log(`    SCENES=${firstIssue.id} SCALE=2 THEME=both make gpu-diff`);
    }
  }
}

async function listRegisteredScenes(repoDir, opts) {
  if (opts.head) {
    const tmp = mkdtempSync(path.join(os.tmpdir(), 'amdl-gpu-list-'));
    const dir = path.join(tmp, 'head');
    try {
      addDetachedWorktree(repoDir, dir, resolveGitRef(repoDir, opts.head));
      return await listRegisteredScenes(dir, { ...opts, head: null });
    } finally {
      removeWorktreeSafe(repoDir, dir);
      rmSync(tmp, { recursive: true, force: true });
    }
  }
  const res = await runCommandAsync(
    goBin(),
    ['test', ...goBuildFlags(), '-count=1', '-v', '-run', PROBE_TEST_REGEX, `./${PROBE_UI_REL_DIR}`],
    { cwd: repoDir, env: {
      ...cleanProbeEnv(), AMDL_GPU_DIFF_LIST: '1', AMDL_GPU_DIFF_SCENES: opts.scenes,
      AMDL_GPU_DIFF_THEME: opts.theme, AMDL_GPU_DIFF_SCALE: String(opts.scale), AMDL_GPU_DIFF_LOCALE: opts.locale, TZ: 'UTC',
    } },
  );
  if (res.code !== 0) {
    throw new Error(`Failed to list GPU diff scenes:\n${res.output.trim()}`);
  }
  const line = res.output.split('\n').find((l) => l.includes('GPU_DIFF_SCENES_JSON:'));
  if (!line) throw new Error('GPU probe did not emit scene list JSON');
  const scenes = JSON.parse(line.slice(line.indexOf('GPU_DIFF_SCENES_JSON:') + 'GPU_DIFF_SCENES_JSON:'.length));
  if (!Array.isArray(scenes) || !scenes.length) throw new Error('Empty GPU scene list');
  return scenes;
}

function isMainGpuDiffCli() {
  if (!process.argv[1]) return false;
  const canonical = (p) => {
    const abs = path.resolve(p);
    try { return realpathSync(abs); } catch { return abs; }
  };
  const a = canonical(process.argv[1]);
  const b = canonical(fileURLToPath(import.meta.url));
  return process.platform === 'win32' ? a.toLowerCase() === b.toLowerCase() : a === b;
}

if (isMainGpuDiffCli()) {
  try {
    const opts = parseArgs(process.argv.slice(2));
    if (opts.help) {
      printHelp();
      process.exit(0);
    }
    if (opts.listScenes) {
      const repoDir = opts.headDir || path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
      const scenes = await listRegisteredScenes(repoDir, opts);
      if (opts.json) {
        console.log(JSON.stringify(scenes, null, 2));
      } else {
        console.log(`Registered GPU visual diff suites & auto-discovered settings (${scenes.length}):\n`);
        for (const sc of scenes) {
          const tags = (sc.tags || []).join(',');
          const peer = sc.parityPeer ? ` [peer=${sc.parityPeer}]` : '';
          console.log(`  ${sc.id.padEnd(36)} ${sc.group.padEnd(8)} ${(sc.kind || '').padEnd(14)} ${`${sc.width}x${sc.height}`.padEnd(10)} [${tags}]${peer}`);
          console.log(`    ${sc.description}`);
        }
      }
      process.exit(0);
    }
    const { summary, exitCode } = await runGpuVisualDiff(opts);
    if (opts.json) {
      console.log(JSON.stringify(summary, null, 2));
    } else {
      printHumanSummary(summary);
    }
    process.exit(exitCode);
  } catch (err) {
    console.error(`gpu-visual-diff error: ${err.message}`);
    process.exit(1);
  }
}
