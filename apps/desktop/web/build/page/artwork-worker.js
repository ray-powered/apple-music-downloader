// An asynchronous decode can still resize on the calling thread. Transfer
// just the sized bitmap (and optional pre-extracted RGBA pixels) back so
// neither step holds up animation frames.
let fullCanvas = null;
let fullCtx = null;
let previewCanvas = null;
let previewCtx = null;

function ensureContext(kind, w, h) {
  let canvas = kind === "preview" ? previewCanvas : fullCanvas;
  let ctx = kind === "preview" ? previewCtx : fullCtx;
  if (!canvas || !ctx || canvas.width < w || canvas.height < h) {
    canvas = new OffscreenCanvas(w, h);
    ctx = canvas.getContext("2d", { willReadFrequently: true });
    if (!ctx) return null;
    ctx.imageSmoothingQuality = "high";
    if (kind === "preview") {
      previewCanvas = canvas;
      previewCtx = ctx;
    } else {
      fullCanvas = canvas;
      fullCtx = ctx;
    }
  } else {
    ctx.clearRect(0, 0, w, h);
  }
  return ctx;
}

function premultiply(rgba) {
  for (let i = 3; i < rgba.length; i += 4) {
    const a = rgba[i];
    if (a !== 255) {
      rgba[i - 3] = (rgba[i - 3] * a + 127) / 255 | 0;
      rgba[i - 2] = (rgba[i - 2] * a + 127) / 255 | 0;
      rgba[i - 1] = (rgba[i - 1] * a + 127) / 255 | 0;
    }
  }
}

function extractRGBA(bitmap, kind, w, h, opaque) {
  const ctx = ensureContext(kind, w, h);
  if (!ctx) return null;
  ctx.drawImage(bitmap, 0, 0, w, h);
  const data = ctx.getImageData(0, 0, w, h).data;
  if (!opaque) premultiply(data);
  return data.buffer;
}

function isOpaqueImageData(rgba) {
  for (let i = 3; i < rgba.length; i += 4) {
    if (rgba[i] !== 255) return false;
  }
  return true;
}

async function compactBlob(id, blob, maxSide, opaque) {
  if (typeof OffscreenCanvas !== "function") {
    self.postMessage({ id, compacted: null });
    return;
  }
  let bitmap = null;
  try {
    bitmap = await createImageBitmap(blob);
    let w = bitmap.width || 0;
    let h = bitmap.height || 0;
    if (w <= 0 || h <= 0) {
      self.postMessage({ id, compacted: null });
      return;
    }
    const side = Math.max(w, h);
    if (maxSide > 0 && side > maxSide) {
      w = Math.max(1, Math.floor(w * maxSide / side));
      h = Math.max(1, Math.floor(h * maxSide / side));
    }
    const canvas = new OffscreenCanvas(w, h);
    const ctx = canvas.getContext("2d", { willReadFrequently: !opaque });
    if (!ctx || typeof canvas.convertToBlob !== "function") {
      self.postMessage({ id, compacted: null });
      return;
    }
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(bitmap, 0, 0, w, h);
    let isOpaque = !!opaque;
    if (!isOpaque) {
      try {
        isOpaque = isOpaqueImageData(ctx.getImageData(0, 0, w, h).data);
      } catch {
        isOpaque = false;
      }
    }
    let outBlob = null;
    if (isOpaque) {
      outBlob = await canvas.convertToBlob({ type: "image/jpeg", quality: 0.88 });
    } else {
      try {
        const webp = await canvas.convertToBlob({ type: "image/webp", quality: 0.9 });
        if (webp && webp.type === "image/webp") outBlob = webp;
      } catch {}
      if (!outBlob) {
        outBlob = await canvas.convertToBlob({ type: "image/png" });
      }
    }
    if (!outBlob) {
      self.postMessage({ id, compacted: null });
      return;
    }
    const buf = await outBlob.arrayBuffer();
    self.postMessage({ id, compacted: buf }, [buf]);
  } catch {
    self.postMessage({ id, compacted: null });
  } finally {
    try { bitmap?.close?.(); } catch {}
  }
}

self.onmessage = async ({ data }) => {
  // The boot loader uses a separate, short-lived worker from this same
  // hashed resource. It receives no Go runtime, app state or shared memory.
  if (globalThis.WebAssembly?.Module && data instanceof WebAssembly.Module) {
    try {
      const gojs = Object.create(null);
      for (const {name} of WebAssembly.Module.imports(data)) {
        gojs[name] = () => { throw new Error("unexpected host call during compilation"); };
      }
      const instance = await WebAssembly.instantiate(data, {gojs});
      instance.exports.__amdlWarm();
      self.postMessage(true);
    } catch {
      self.postMessage(false);
    } finally {
      self.close();
    }
    return;
  }
  const { id, action, blob, options, previewMaxSide, maxSide, opaque } = data || {};
  const hasId = id !== undefined && id !== null;
  if (action === "compact" && hasId) {
    await compactBlob(id, blob, maxSide, opaque);
    return;
  }
  let bitmap = null;
  let preview = null;
  try {
    bitmap = await createImageBitmap(blob, options);
    if (!hasId) {
      self.postMessage(bitmap, [bitmap]);
      return;
    }
    const w = bitmap.width || 0;
    const h = bitmap.height || 0;
    const reply = { id, bitmap, width: w, height: h };
    const transfer = [bitmap];
    const side = Math.max(w, h);
    const wantPreview = previewMaxSide > 0 && side > previewMaxSide;
    const pw = wantPreview ? Math.max(1, Math.floor(w * previewMaxSide / side)) : 0;
    const ph = wantPreview ? Math.max(1, Math.floor(h * previewMaxSide / side)) : 0;
    if (typeof OffscreenCanvas === "function" && w > 0 && h > 0) {
      try {
        const pixels = extractRGBA(bitmap, "full", w, h, !!opaque);
        if (pixels) {
          reply.pixels = pixels;
          reply.premultiplied = true;
          transfer.push(pixels);
        }
        if (wantPreview) {
          const previewPixels = extractRGBA(bitmap, "preview", pw, ph, !!opaque);
          if (previewPixels) {
            reply.previewPixels = previewPixels;
            reply.previewWidth = pw;
            reply.previewHeight = ph;
            reply.premultiplied = true;
            transfer.push(previewPixels);
          }
        }
      } catch {
        // Leave pixel extraction to the main thread fallback.
      }
    }
    if (wantPreview && !reply.previewPixels) {
      try {
        const previewOpts = w >= h
          ? { resizeWidth: previewMaxSide, resizeQuality: "high" }
          : { resizeHeight: previewMaxSide, resizeQuality: "high" };
        preview = await createImageBitmap(bitmap, previewOpts);
        reply.preview = preview;
        reply.previewWidth = preview.width || pw;
        reply.previewHeight = preview.height || ph;
        transfer.push(preview);
      } catch {
        // Main thread Fit will resize from bitmap.
      }
    }
    self.postMessage(reply, transfer);
  } catch {
    try { preview?.close?.(); } catch {}
    try { bitmap?.close?.(); } catch {}
    self.postMessage(hasId ? { id, bitmap: null } : null);
  }
};
