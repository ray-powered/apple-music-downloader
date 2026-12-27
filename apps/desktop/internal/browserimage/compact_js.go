//go:build js

package browserimage

import (
	"bytes"
	"context"
	"errors"
	"image"
	"syscall/js"
	"time"
)

// Compact shrinks an oversized cover image to maxSide pixels off the main
// thread using the pooled artwork worker's OffscreenCanvas. Returns the
// original bytes unchanged (or an error) when worker compaction is unavailable
// or does not reduce byte size.
func Compact(ctx context.Context, raw []byte, maxSide int) (_ []byte, err error) {
	defer catchException(&err)
	if len(raw) == 0 || maxSide <= 0 {
		return nil, errors.New("invalid compact arguments")
	}
	g := js.Global()
	if g.Get("Worker").Type() != js.TypeFunction || g.Get("Blob").Type() != js.TypeFunction || g.Get("document").Type() != js.TypeObject {
		return nil, errors.New("worker compaction unavailable")
	}
	meta := g.Get("document").Call("querySelector", `meta[name="amdl-artwork-worker"]`)
	if !meta.Truthy() || !meta.Get("content").Truthy() {
		return nil, errors.New("worker asset missing")
	}
	cfg, format, _ := image.DecodeConfig(bytes.NewReader(raw))
	if max(cfg.Width, cfg.Height) <= maxSide && format != "png" {
		return raw, nil
	}
	u8 := g.Get("Uint8Array").New(len(raw))
	js.CopyBytesToJS(u8, raw)
	blob := g.Get("Blob").New([]any{u8})

	w, id, done, err := acquirePoolWorker(g.Get("Worker"), meta.Get("content").String())
	if err != nil {
		return nil, err
	}
	msg := map[string]any{
		"id":      id,
		"action":  "compact",
		"blob":    blob,
		"maxSide": maxSide,
		"opaque":  format == "jpeg",
	}
	func() {
		defer func() {
			if v := recover(); v != nil {
				poolMu.Lock()
				if _, ok := w.pending[id]; ok {
					delete(w.pending, id)
					if w.inflight > 0 {
						w.inflight--
					}
				}
				poolMu.Unlock()
				if e, ok := v.(js.Error); ok {
					err = e
					return
				}
				panic(v)
			}
		}()
		w.js.Call("postMessage", msg)
	}()
	if err != nil {
		return nil, err
	}

	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	var res workerResult
	select {
	case res = <-done:
	case <-ctx.Done():
		poolMu.Lock()
		if _, ok := w.pending[id]; ok {
			delete(w.pending, id)
			if w.inflight > 0 {
				w.inflight--
			}
		}
		poolMu.Unlock()
		return nil, ctx.Err()
	case <-timer.C:
		poolMu.Lock()
		if _, ok := w.pending[id]; ok {
			delete(w.pending, id)
			if w.inflight > 0 {
				w.inflight--
			}
		}
		poolMu.Unlock()
		return nil, errors.New("artwork worker compact timed out")
	}
	if res.err != nil {
		return nil, res.err
	}
	buf := res.value.Get("compacted")
	if !buf.Truthy() {
		return nil, errors.New("worker compact returned empty buffer")
	}
	view := g.Get("Uint8Array").New(buf)
	n := view.Get("byteLength").Int()
	if n <= 0 {
		return nil, errors.New("worker compact returned empty bytes")
	}
	out := make([]byte, n)
	js.CopyBytesToGo(out, view)
	return out, nil
}
