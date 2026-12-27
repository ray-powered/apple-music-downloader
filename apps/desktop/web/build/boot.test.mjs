import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";
import { setImmediate } from "node:timers/promises";

function source(file) {
  return readFileSync(new URL("./page/" + file, import.meta.url), "utf8");
}

test("media reads expose only scalars and release the Fetch chunk on drain and cancel", async () => {
  const page = {};
  vm.runInNewContext(source("media-reader.js"), page);
  const stream = new ReadableStream({
    start(controller) {
      controller.enqueue(new Uint8Array());
      controller.enqueue(Uint8Array.of(1, 2, 3));
      controller.enqueue(Uint8Array.of(4, 5));
    },
  });
  const reader = new page.AMDLMediaReader(stream);
  const dst = new Uint8Array(2);
  assert.equal(await reader.fill(), true);
  assert.equal(reader.copy(dst, 1), 1);
  assert.equal(dst[0], 1);
  assert.equal(reader.copy(dst, 10), 2);
  assert.deepEqual([...dst], [2, 3]);
  assert.equal(reader.chunk, null);
  assert.equal(await reader.fill(), true);
  assert.equal(reader.copy(dst, 1), 1);
  assert.equal(dst[0], 4);
  await reader.cancel();
  assert.equal(reader.chunk, null);
  assert.equal(reader.copy(dst, 1), 0);
  assert.equal(await reader.fill(), false);
});

// A compressed response yields uncompressed bytes. Stream a valid empty
// module in tiny chunks, with just one opportunity to paint halfway through.
for (const entry of ["boot.js", "app-boot.js"]) {
  test(entry + " updates progress once per frame and never after startup", async () => {
    const wasm = Uint8Array.of(0, 97, 115, 109, 1, 0, 0, 0);
    const { readable, writable } = new TransformStream();
    const writer = writable.getWriter();
    const response = new Response(readable, {
      headers: { "Content-Encoding": "gzip", "Content-Length": "28", "Content-Type": "application/wasm" },
    });
    const ready = Promise.withResolvers();
    const updates = [];
    const fill = { style: {} };
    const elements = {
      "boot-fill": fill,
      "boot-detail": { set textContent(value) { updates.push(value); } },
      "boot-error": { set textContent(value) { ready.reject(new Error(value)); } },
    };
    const frames = new Map();
    let serial = 0;
    const isApp = entry === "app-boot.js";
    class FakePort {
      start() {}
      close() {}
      postMessage(msg) { this._peer?.onmessage?.({ data: msg }); }
    }
    class FakeChannel {
      constructor() {
        this.port1 = new FakePort();
        this.port2 = new FakePort();
        this.port1._peer = this.port2;
        this.port2._peer = this.port1;
      }
    }
    class FakeWorker {
      constructor(url) { this.url = url; }
      postMessage(msg) {
        if (msg.type === "connect" && msg.port) {
          msg.port.postMessage({ type: "backend-progress", loaded: 8, total: 8, done: true });
          msg.port.postMessage({ type: "backend-ready" });
        }
      }
      terminate() {}
    }
    const page = {
      Go: class { run(instance) { ready.resolve(instance); } },
      fetch: async () => response,
      window: {},
      document: {
        getElementById: (id) => elements[id],
        querySelector: (s) => {
          if (s.includes("amdl-backend-wasm-size")) return isApp ? { getAttribute: () => "8" } : null;
          if (s.includes("amdl-backend-worker")) return isApp ? { getAttribute: () => "backend-worker.js" } : null;
          if (s.includes("amdl-wasm-size")) return { getAttribute: () => String(wasm.length) };
          if (s.includes("amdl-wasm")) return { getAttribute: () => "bundle.wasm" };
          return null;
        },
      },
      Worker: isApp ? FakeWorker : undefined,
      MessageChannel: isApp ? FakeChannel : undefined,
      requestAnimationFrame: (fn) => { frames.set(++serial, fn); return serial; },
      cancelAnimationFrame: (id) => frames.delete(id),
      ReadableStream, TransformStream, WebAssembly, Response, Headers, URL,
    };
    // The build prepends the shared stream reader to each entry point.
    vm.runInNewContext(source("load-wasm.js") + "\n" + source(entry), page);
    for (const byte of wasm.slice(0, 4)) await writer.write(Uint8Array.of(byte));
    await setImmediate();
    if (!isApp) {
      assert.equal(updates.length, 0);
      assert.equal(frames.size, 1);
    }
    for (const [id, fn] of frames) {
      frames.delete(id);
      fn();
    }
    assert.ok(updates.length >= 1);
    assert.equal(fill.style.transform, isApp ? "scaleX(0.75)" : "scaleX(0.5)");
    await writer.write(wasm.slice(4));
    await writer.close();
    assert.ok((await ready.promise) instanceof WebAssembly.Instance);
    assert.equal(frames.size, 0);
    assert.equal(fill.style.transform, "scaleX(1)");
  });
}

test("app-boot.js reports an explicit error when Dedicated Workers are unavailable", () => {
  let errorText = "";
  const page = {
    window: {},
    document: {
      getElementById: (id) => id === "boot-error" ? { set textContent(v) { errorText = v; } } : null,
      querySelector: (s) => {
        if (s.includes("amdl-backend-worker")) return { getAttribute: () => "backend-worker.js" };
        if (s.includes("amdl-wasm")) return { getAttribute: () => "bundle.wasm" };
        return null;
      },
    },
  };
  vm.runInNewContext(source("load-wasm.js") + "\n" + source("app-boot.js"), page);
  assert.match(errorText, /Dedicated Workers/i);
  assert.equal(page.window.__amdlBackendBridge, undefined);
});

// Startup must hand the live instance straight to Go, even if posting the
// module is unsupported, blocked by policy or the worker never replies.
for (const mode of ["stream", "buffer", "blocked", "no-clone", "small-device", "low-memory", "no-memory-hint", "no-core-count", "plain"]) {
  test("background compilation keeps startup independent / " + mode, async () => {
    const module = await WebAssembly.compile(Uint8Array.of(0, 97, 115, 109, 1, 0, 0, 0));
    const instance = { exports: mode === "plain" ? {} : { __amdlWarm: () => assert.fail("ran on live instance") } };
    const sent = [];
    let worker, timer, animation, ended = 0;
    const page = {
      WebAssembly: {
        instantiateStreaming: mode !== "buffer" ? async () => ({module, instance}) : undefined,
        instantiate: async () => ({module, instance}),
      },
      fetch: async () => new Response(null),
      document: {
        getElementById: () => null,
        querySelector: s => s.includes("amdl-artwork-worker") ? {content: "worker.js"} : null,
      },
      navigator: {
        hardwareConcurrency: mode === "no-core-count" ? undefined : mode === "small-device" ? 2 : 8,
        deviceMemory: mode === "no-memory-hint" ? undefined : mode === "low-memory" ? 2 : 8,
      },
      Worker: class {
        constructor(url) {
          if (mode === "blocked") throw new Error("unavailable");
          assert.equal(url, "worker.js");
          worker = this;
        }
        postMessage(value) {
          if (mode === "no-clone") throw new Error("cannot clone");
          sent.push(value);
        }
        terminate() { ended++; }
      },
      requestAnimationFrame(f) { animation = f; },
      setTimeout(f) { timer = f; return 1; },
      clearTimeout() { timer = undefined; },
      performance, Response, Headers,
    };
    const {loadAMDLWasm, runAMDL} = vm.runInNewContext(source("load-wasm.js") + "\n({loadAMDLWasm, runAMDL})", page);
    const running = Promise.withResolvers();
    const go = {run(live) { assert.equal(live, instance); return running.promise; }};
    assert.equal(runAMDL(go, await loadAMDLWasm(go, "bundle.wasm", 8)), running.promise);
    assert.equal(worker, undefined, "Go gets the startup frame to itself");
    if (animation) animation();
    if (mode === "stream" || mode === "buffer") {
      assert.equal(sent.length, 1);
      assert.equal(sent[0], module);
      if (mode === "stream") worker.onmessage({data: true});
      else timer();
    } else {
      assert.equal(sent.length, 0);
    }
    assert.equal(ended, worker ? 1 : 0);
    assert.equal(timer, undefined);
  });
}

test("the artwork worker still decodes without WebAssembly in its own realm", async () => {
  const blob = new Blob(["test"]), options = {resizeWidth: 96}, bitmap = {};
  let reply;
  const self = {postMessage(value, transfer) { reply = {value, transfer}; }};
  vm.runInNewContext(source("artwork-worker.js"), {
    self, WebAssembly: undefined,
    async createImageBitmap(input, resize) {
      assert.equal(input, blob);
      assert.equal(resize, options);
      return bitmap;
    },
  });
  await self.onmessage({data: {blob, options}});
  assert.equal(reply.value, bitmap);
  assert.equal(reply.transfer[0], bitmap);
});

test("artwork worker multiplexes pooled requests with transferable RGBA pixels and preview", async () => {
  const blob = new Blob(["test"]), options = { resizeWidth: 256 }, bitmap = { width: 256, height: 128 };
  const replies = [];
  class FakeOffscreenCanvas {
    constructor(w, h) { this.width = w; this.height = h; }
    getContext() {
      return {
        imageSmoothingQuality: "",
        clearRect() {},
        drawImage(_src, _x, _y, w, h) { this._w = w; this._h = h; },
        getImageData(_x, _y, w, h) {
          const data = new Uint8ClampedArray(w * h * 4);
          data.fill(128);
          return { data };
        },
      };
    }
  }
  const self = { postMessage(value, transfer) { replies.push({ value, transfer }); } };
  vm.runInNewContext(source("artwork-worker.js"), {
    self, WebAssembly: undefined, OffscreenCanvas: FakeOffscreenCanvas,
    Uint8ClampedArray,
    async createImageBitmap(input) {
      if (input === blob) return bitmap;
      throw new Error("unexpected preview decode");
    },
  });
  await self.onmessage({ data: { id: 7, blob, options, previewMaxSide: 128, opaque: false } });
  assert.equal(replies.length, 1);
  const { value, transfer } = replies[0];
  assert.equal(value.id, 7);
  assert.equal(value.bitmap, bitmap);
  assert.equal(value.width, 256);
  assert.equal(value.height, 128);
  assert.equal(value.premultiplied, true);
  assert.equal(value.pixels.byteLength, 256 * 128 * 4);
  assert.equal(value.previewWidth, 128);
  assert.equal(value.previewHeight, 64);
  assert.equal(value.previewPixels.byteLength, 128 * 64 * 4);
  assert.equal(transfer.length, 3);
  const px = new Uint8ClampedArray(value.pixels);
  assert.equal(px[3], 128);
  assert.ok(px[0] >= 63 && px[0] <= 65, "expected premultiplied channel");
});

test("artwork worker closes bitmap and preview when postMessage transfer throws", async () => {
  const blob = new Blob(["test"]);
  let bitmapClosed = 0;
  let previewClosed = 0;
  const bitmap = { width: 256, height: 256, close() { bitmapClosed++; } };
  const preview = { width: 128, height: 128, close() { previewClosed++; } };
  const replies = [];
  let first = true;
  const self = {
    postMessage(value, transfer) {
      if (first) {
        first = false;
        throw new Error("DataCloneError");
      }
      replies.push({ value, transfer });
    },
  };
  vm.runInNewContext(source("artwork-worker.js"), {
    self, WebAssembly: undefined, OffscreenCanvas: undefined,
    async createImageBitmap(input) {
      if (input === blob) return bitmap;
      if (input === bitmap) return preview;
      throw new Error("unexpected input");
    },
  });
  await self.onmessage({ data: { id: 9, blob, options: {}, previewMaxSide: 128, opaque: false } });
  assert.equal(bitmapClosed, 1);
  assert.equal(previewClosed, 1);
  assert.equal(replies.length, 1);
  assert.equal(replies[0].value.id, 9);
  assert.equal(replies[0].value.bitmap, null);
  assert.equal(replies[0].transfer, undefined);
});

test("artwork worker compacts oversized opaque and transparent uploads off main thread", async () => {
  const blob = new Blob(["raw"]);
  let closed = 0;
  let lastConvertType = "";
  let alphaFill = 255;
  class FakeOffscreenCanvas {
    constructor(w, h) { this.width = w; this.height = h; }
    getContext() {
      return {
        imageSmoothingQuality: "",
        drawImage() {},
        getImageData(_x, _y, w, h) {
          const data = new Uint8ClampedArray(w * h * 4);
          data.fill(alphaFill);
          return { data };
        },
      };
    }
    async convertToBlob(opts) {
      lastConvertType = opts.type;
      const bytes = new Uint8Array([1, 2, 3, 4]);
      return { type: opts.type, async arrayBuffer() { return bytes.buffer; } };
    }
  }
  const replies = [];
  const self = { postMessage(value, transfer) { replies.push({ value, transfer }); } };
  vm.runInNewContext(source("artwork-worker.js"), {
    self, WebAssembly: undefined, OffscreenCanvas: FakeOffscreenCanvas,
    Uint8ClampedArray,
    async createImageBitmap() {
      return { width: 2400, height: 1800, close() { closed++; } };
    },
  });

  // Opaque PNG shrinks to JPEG <= 1200px.
  alphaFill = 255;
  await self.onmessage({ data: { id: 11, action: "compact", blob, maxSide: 1200, opaque: false } });
  assert.equal(lastConvertType, "image/jpeg");
  assert.equal(closed, 1);
  assert.equal(replies[0].value.id, 11);
  assert.equal(replies[0].value.compacted.byteLength, 4);
  assert.equal(replies[0].transfer.length, 1);

  // Transparent PNG preserves alpha using WebP.
  alphaFill = 128;
  await self.onmessage({ data: { id: 12, action: "compact", blob, maxSide: 1200, opaque: false } });
  assert.equal(lastConvertType, "image/webp");
  assert.equal(closed, 2);
  assert.equal(replies[1].value.id, 12);
  assert.equal(replies[1].value.compacted.byteLength, 4);
});

test("app-boot.js transfers binary request bodies without base64 JSON encoding", async () => {
  const posted = [];
  class FakePort {
    start() {}
    close() {}
    postMessage(msg, transfer) { posted.push({ msg, transfer }); }
  }
  class FakeChannel {
    constructor() {
      this.port1 = new FakePort();
      this.port2 = new FakePort();
    }
  }
  class FakeWorker {
    postMessage() {}
    terminate() {}
  }
  const page = {
    Go: class { run() { return Promise.resolve(); } },
    fetch: async () => new Response(Uint8Array.of(0, 97, 115, 109, 1, 0, 0, 0)),
    window: {},
    document: {
      getElementById: () => null,
      querySelector: (s) => {
        if (s.includes("amdl-backend-wasm-size")) return { getAttribute: () => "8" };
        if (s.includes("amdl-backend-worker")) return { getAttribute: () => "backend-worker.js" };
        if (s.includes("amdl-wasm-size")) return { getAttribute: () => "8" };
        if (s.includes("amdl-wasm")) return { getAttribute: () => "bundle.wasm" };
        return null;
      },
    },
    Worker: FakeWorker,
    MessageChannel: FakeChannel,
    Uint8Array, ReadableStream, TransformStream, WebAssembly, Response, Headers, URL,
  };
  vm.runInNewContext(source("load-wasm.js") + "\n" + source("app-boot.js"), page);
  await setImmediate();
  const payload = Uint8Array.of(10, 20, 30, 40);
  page.window.__amdlBackendBridge.request(
    JSON.stringify({ method: "POST", url: "http://amdl.browser/api", path: "/api", headers: {} }),
    () => {}, () => {}, () => {}, () => {},
    payload,
  );
  const reqMsg = posted.find((p) => p.msg.type === "request");
  assert.ok(reqMsg);
  assert.equal(reqMsg.msg.body, payload);
  assert.equal(reqMsg.transfer.length, 1);
  assert.equal(reqMsg.transfer[0], payload.buffer);
});

test("app-boot.js forwards defaultTheme and defaultAtmos from __amdlDemo into UI Go env", async () => {
  let capturedEnv;
  class FakePort {
    start() {}
    close() {}
    postMessage() {}
  }
  class FakeChannel {
    constructor() {
      this.port1 = new FakePort();
      this.port2 = new FakePort();
    }
  }
  class FakeWorker {
    postMessage() {}
    terminate() {}
  }
  const page = {
    Go: class {
      constructor() {
        this.env = {};
        capturedEnv = this;
      }
      run() { return Promise.resolve(); }
    },
    fetch: async () => new Response(Uint8Array.of(0, 97, 115, 109, 1, 0, 0, 0)),
    window: {
      __amdlDemo: {
        wisp: "wss://demo.amdl.dev/wisp/",
        defaultTheme: "album-glass",
        defaultAtmos: "ec3",
        loadWasm: async () => new Response(Uint8Array.of(0, 97, 115, 109, 1, 0, 0, 0)),
      },
    },
    document: {
      getElementById: () => null,
      querySelector: (s) => {
        if (s.includes("amdl-backend-wasm-size")) return { getAttribute: () => "8" };
        if (s.includes("amdl-backend-worker")) return { getAttribute: () => "backend-worker.js" };
        if (s.includes("amdl-wasm-size")) return { getAttribute: () => "8" };
        if (s.includes("amdl-wasm")) return { getAttribute: () => "bundle.wasm" };
        return null;
      },
    },
    Worker: FakeWorker,
    MessageChannel: FakeChannel,
    Uint8Array, ReadableStream, TransformStream, WebAssembly, Response, Headers, URL,
  };
  vm.runInNewContext(source("load-wasm.js") + "\n" + source("app-boot.js"), page);
  await setImmediate();
  assert.equal(capturedEnv.env.BROWSER_DEFAULT_THEME, "album-glass");
  assert.equal(capturedEnv.env.BROWSER_DEFAULT_ATMOS, "ec3");
});

function createAppBootHarness({ showDirectoryPicker, navigator } = {}) {
  const posted = [];
  const docListeners = new Map();
  class FakePort {
    start() {}
    close() {}
    postMessage(msg, transfer) { posted.push({ msg, transfer }); }
  }
  class FakeChannel {
    constructor() {
      this.port1 = new FakePort();
      this.port2 = new FakePort();
    }
  }
  class FakeWorker {
    postMessage(msg) { posted.push({ msg }); }
    terminate() {}
  }
  const page = {
    navigator,
    Go: class { run() { return Promise.resolve(); } },
    fetch: async () => new Response(Uint8Array.of(0, 97, 115, 109, 1, 0, 0, 0)),
    window: {
      showDirectoryPicker,
      addEventListener() {},
    },
    document: {
      visibilityState: "visible",
      addEventListener(type, fn) { docListeners.set(type, fn); },
      getElementById: () => null,
      querySelector: (s) => {
        if (s.includes("amdl-backend-wasm-size")) return { getAttribute: () => "8" };
        if (s.includes("amdl-backend-worker")) return { getAttribute: () => "backend-worker.js" };
        if (s.includes("amdl-wasm-size")) return { getAttribute: () => "8" };
        if (s.includes("amdl-wasm")) return { getAttribute: () => "bundle.wasm" };
        return null;
      },
    },
    Worker: FakeWorker,
    MessageChannel: FakeChannel,
    Uint8Array, ReadableStream, TransformStream, WebAssembly, Response, Headers, URL,
  };
  vm.runInNewContext(source("load-wasm.js") + "\n" + source("app-boot.js"), page);
  return { page, posted, docListeners };
}

test("ZIP preparation distinguishes desktop-mode iOS from macOS before worker startup", async () => {
  const mac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15) AppleWebKit/605.1.15 Safari/605.1.15";
  for (const [userAgent, maxTouchPoints, expected] of [
    ["Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) Mobile/15E148", 5, true],
    [mac, 5, true],
    [mac, 0, false],
  ]) {
    const { posted } = createAppBootHarness({ navigator: { userAgent, maxTouchPoints } });
    await setImmediate();
    assert.equal(posted.find(({ msg }) => msg.type === "connect").msg.deferZipBlobs, expected);
  }
});

test("app-boot.js re-queries folder permission on foreground return and falls back on denied/stale handles", async () => {
  let perm = "granted";
  let reqBehavior = "prompt";
  let pickCount = 0;
  const freshHandle = {
    name: "AMDL-New",
    async queryPermission() { return "granted"; },
    async requestPermission() { return "granted"; },
  };
  const initialHandle = {
    name: "AMDL",
    async queryPermission() { return perm; },
    async requestPermission() {
      if (reqBehavior === "throw") throw new Error("stale SAF handle");
      if (reqBehavior === "abort") {
        const err = new Error("cancelled");
        err.name = "AbortError";
        throw err;
      }
      return reqBehavior;
    },
  };
  const { page, posted, docListeners } = createAppBootHarness({
    showDirectoryPicker: async () => {
      pickCount++;
      return pickCount === 1 ? initialHandle : freshHandle;
    },
  });
  await setImmediate();

  await page.window.__amdlFS.pickMusicDirectory();
  assert.equal(page.window.__amdlFS.getStatus().dirState, "granted");
  assert.equal(page.window.__amdlFS.getStatus().dirName, "AMDL");

  // Simulate Android Chromium revoking active grants while backgrounded.
  perm = "prompt";
  page.document.visibilityState = "visible";
  docListeners.get("visibilitychange")();
  await setImmediate();
  await setImmediate();
  assert.equal(page.window.__amdlFS.getStatus().dirState, "prompt");
  assert.equal(posted.at(-1).msg.type, "fs-set-dir");
  assert.equal(posted.at(-1).msg.state, "prompt");

  // User dismissing the permission dialog must not auto-open the folder picker.
  reqBehavior = "prompt";
  await page.window.__amdlFS.resumeMusicDirectory();
  assert.equal(pickCount, 1);
  assert.equal(page.window.__amdlFS.getStatus().dirState, "prompt");

  // AbortError must propagate without auto-opening the picker.
  reqBehavior = "abort";
  await assert.rejects(() => page.window.__amdlFS.resumeMusicDirectory(), { name: "AbortError" });
  assert.equal(pickCount, 1);

  // Stale handle error falls back to showDirectoryPicker within the same gesture.
  reqBehavior = "throw";
  await page.window.__amdlFS.resumeMusicDirectory();
  assert.equal(pickCount, 2);
  assert.equal(page.window.__amdlFS.getStatus().dirState, "granted");
  assert.equal(page.window.__amdlFS.getStatus().dirName, "AMDL-New");

  // Pre-existing denied state falls back directly to showDirectoryPicker.
  let deniedPickCount = 0;
  const deniedHandle = {
    name: "Denied",
    async queryPermission() { return "denied"; },
    async requestPermission() { assert.fail("should not call requestPermission when already denied"); },
  };
  const h2 = createAppBootHarness({
    showDirectoryPicker: async () => {
      deniedPickCount++;
      return deniedPickCount === 1 ? deniedHandle : freshHandle;
    },
  });
  await setImmediate();
  await h2.page.window.__amdlFS.pickMusicDirectory();
  await h2.page.window.__amdlFS.resumeMusicDirectory();
  assert.equal(deniedPickCount, 2);
  assert.equal(h2.page.window.__amdlFS.getStatus().dirName, "AMDL-New");
});
