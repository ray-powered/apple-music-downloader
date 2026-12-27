//go:build js && amdl_browser_app

package app

import (
	"syscall/js"
	"testing"
	"time"

	appui "amdl/apps/desktop/internal/ui"
)

func TestBrowserRecognizeFileLimit(t *testing.T) {
	t.Parallel()
	// Web Audio needs the whole file in memory, even for a short excerpt.
	if err := validateRecognizeFile("track.flac", 64<<20); err != "" {
		t.Fatalf("rejected a clip at the browser limit: %s", err)
	}
	if err := validateRecognizeFile("track.flac", (64<<20)+1); err == "" {
		t.Fatal("allowed an oversized clip into the browser decoder")
	}
}

func TestBrowserFileSettings(t *testing.T) {
	global := js.Global()
	prev := global.Get("__amdlFS")
	defer global.Set("__amdlFS", prev)
	host := global.Get("Object").New()
	global.Set("__amdlFS", host)
	snap := map[string]any{
		"dirSupported": true, "dirState": "prompt", "dirName": "music", "musicFileCount": 1,
	}
	var listener js.Value
	stop := js.FuncOf(func(js.Value, []js.Value) any {
		listener = js.Undefined()
		return nil
	})
	defer stop.Release()
	bind := func(name string, f func(js.Value, []js.Value) any) {
		fn := js.FuncOf(f)
		t.Cleanup(fn.Release)
		host.Set(name, fn)
	}
	reads := 0
	bind("getStatus", func(js.Value, []js.Value) any {
		reads++
		return snap
	})
	bind("onChange", func(_ js.Value, args []js.Value) any {
		listener = args[0]
		return stop
	})
	picked := false
	promise := global.Get("Promise")
	bind("pickMusicDirectory", func(js.Value, []js.Value) any {
		picked = true
		return promise.Call("reject", map[string]any{"name": "AbortError"})
	})
	bind("resumeMusicDirectory", func(js.Value, []js.Value) any {
		snap["dirState"], snap["pendingWrites"] = "granted", 2
		listener.Invoke(snap)
		return promise.Call("resolve", snap)
	})
	bind("forgetMusicDirectory", func(js.Value, []js.Value) any {
		snap["dirState"], snap["dirName"], snap["pendingWrites"] = "none", "", 0
		listener.Invoke(snap)
		return promise.Call("resolve", snap)
	})
	bind("hasJobZip", func(_ js.Value, args []js.Value) any { return args[0].String() == "album" })
	bind("downloadJob", func(_ js.Value, args []js.Value) any { host.Set("retry", args[0]); return nil })
	files := browserFileSettings()
	var notified appui.BrowserFileStatus
	status, unwatch := files.Watch(func(s appui.BrowserFileStatus) {
		notified = s
	})
	if status.Name != "music" || status.Count != 1 || !status.Supported {
		t.Fatalf("initial snapshot: %+v", status)
	}
	done := make(chan error, 1)
	finish := func(err error) { done <- err }
	result := func() error {
		select {
		case err := <-done:
			return err
		case <-time.After(time.Second):
			t.Fatal("browser action did not finish")
			return nil
		}
	}
	files.Pick(finish)
	if !picked || result() != nil {
		t.Fatal("picker was deferred or cancellation surfaced an error")
	}
	files.Resume(finish)
	if err := result(); err != nil || notified.Pending != 2 || notified.State != "granted" {
		t.Fatalf("resume: %v, notified=%+v", err, notified)
	}
	files.Forget(finish)
	if err := result(); err != nil || notified.Name != "" || notified.State != "none" {
		t.Fatalf("forget: %v, notified=%+v", err, notified)
	}
	if files.RetryZip("other") != nil || files.RetryZip("album") == nil {
		t.Fatal("retry must be scoped to an exported job")
	}
	files.RetryZip("album")()
	if host.Get("retry").String() != "album" {
		t.Fatal("wrong retry target")
	}
	unwatch()
	if reads != 1 || !listener.IsUndefined() {
		t.Fatalf("status reads=%d listener=%v", reads, listener)
	}
}
