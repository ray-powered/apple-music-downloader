//go:build js

package artwork

import (
	"bytes"
	"context"
	"syscall/js"
	"testing"
	"time"
)

// installFakeIDB installs a minimal async IndexedDB implementation on globalThis
// backed by Go maps so browserStore's real syscall/js open/put/get/trim/reload
// paths can be verified under GOOS=js GOARCH=wasm without a full browser.
func installFakeIDB(t *testing.T) (cleanup func(), counts func() (covers, meta int)) {
	t.Helper()
	g := js.Global()
	prev := g.Get("indexedDB")

	type dbState struct {
		stores map[string]map[string]js.Value
	}
	dbs := map[string]*dbState{}
	var funcs []js.Func
	track := func(fn js.Func) js.Func {
		funcs = append(funcs, fn)
		return fn
	}
	asyncCall := func(fn func()) {
		cb := js.FuncOf(func(_ js.Value, _ []js.Value) any {
			fn()
			return nil
		})
		track(cb)
		g.Call("setTimeout", cb, 0)
	}

	makeDBObj := func(st *dbState) js.Value {
		obj := g.Get("Object").New()
		names := g.Get("Object").New()
		names.Set("contains", track(js.FuncOf(func(_ js.Value, args []js.Value) any {
			_, ok := st.stores[args[0].String()]
			return ok
		})))
		obj.Set("objectStoreNames", names)
		obj.Set("createObjectStore", track(js.FuncOf(func(_ js.Value, args []js.Value) any {
			name := args[0].String()
			if _, ok := st.stores[name]; !ok {
				st.stores[name] = map[string]js.Value{}
			}
			return g.Get("Object").New()
		})))
		obj.Set("transaction", track(js.FuncOf(func(_ js.Value, _ []js.Value) any {
			tx := g.Get("Object").New()
			tx.Set("objectStore", track(js.FuncOf(func(_ js.Value, args []js.Value) any {
				storeName := args[0].String()
				storeMap := st.stores[storeName]
				so := g.Get("Object").New()
				so.Set("get", track(js.FuncOf(func(_ js.Value, args []js.Value) any {
					key := args[0].String()
					req := g.Get("Object").New()
					asyncCall(func() {
						if v, ok := storeMap[key]; ok {
							req.Set("result", v)
						} else {
							req.Set("result", js.Undefined())
						}
						if fn := req.Get("onsuccess"); fn.Type() == js.TypeFunction {
							fn.Invoke()
						}
					})
					return req
				})))
				so.Set("getAll", track(js.FuncOf(func(_ js.Value, _ []js.Value) any {
					req := g.Get("Object").New()
					asyncCall(func() {
						arr := g.Get("Array").New()
						idx := 0
						for _, v := range storeMap {
							arr.SetIndex(idx, v)
							idx++
						}
						req.Set("result", arr)
						if fn := req.Get("onsuccess"); fn.Type() == js.TypeFunction {
							fn.Invoke()
						}
					})
					return req
				})))
				so.Set("put", track(js.FuncOf(func(_ js.Value, args []js.Value) any {
					rec := args[0]
					storeMap[rec.Get("key").String()] = rec
					return g.Get("Object").New()
				})))
				so.Set("delete", track(js.FuncOf(func(_ js.Value, args []js.Value) any {
					delete(storeMap, args[0].String())
					return g.Get("Object").New()
				})))
				return so
			})))
			asyncCall(func() {
				if fn := tx.Get("oncomplete"); fn.Type() == js.TypeFunction {
					fn.Invoke()
				}
			})
			return tx
		})))
		return obj
	}

	idb := g.Get("Object").New()
	idb.Set("open", track(js.FuncOf(func(_ js.Value, args []js.Value) any {
		name := args[0].String()
		req := g.Get("Object").New()
		st, existed := dbs[name]
		if !existed {
			st = &dbState{stores: map[string]map[string]js.Value{}}
			dbs[name] = st
		}
		dbObj := makeDBObj(st)
		asyncCall(func() {
			req.Set("result", dbObj)
			if !existed {
				if fn := req.Get("onupgradeneeded"); fn.Type() == js.TypeFunction {
					fn.Invoke()
				}
			}
			if fn := req.Get("onsuccess"); fn.Type() == js.TypeFunction {
				fn.Invoke()
			}
		})
		return req
	})))
	g.Set("indexedDB", idb)

	return func() {
			g.Set("indexedDB", prev)
			for _, f := range funcs {
				f.Release()
			}
		}, func() (int, int) {
			st := dbs["test-artwork-db"]
			if st == nil {
				return 0, 0
			}
			return len(st.stores[browserCoversStore]), len(st.stores[browserMetaStore])
		}
}

func TestBrowserStorePersistsReopensAndProtectsSignedEntriesOnTrim(t *testing.T) {
	cleanup, counts := installFakeIDB(t)
	defer cleanup()

	// Budget holds 2 entries of 100 bytes each (200 bytes total).
	s1 := newBrowserStore("test-artwork-db", 200)
	defer s1.close()
	<-s1.ready

	signedKey := "blobstore:5194ccf7-8d6a-655b-b9e2-00ef5180ed89"
	signedBytes := bytes.Repeat([]byte{0xaa}, 100)
	cdnKey1 := "https://is1-ssl.mzstatic.com/1/256x256bb.jpg"
	cdnKey2 := "https://is1-ssl.mzstatic.com/2/256x256bb.jpg"
	cdnBytes := bytes.Repeat([]byte{0xbb}, 100)

	s1.put(signedKey, cachedBlob{data: signedBytes, etag: `"s1"`, storedAt: time.Now()}, true)
	s1.put(cdnKey1, cachedBlob{data: cdnBytes, storedAt: time.Now()}, false)
	s1.flush()

	// Immediate read hits before reopen.
	if got, ok := s1.get(context.Background(), signedKey); !ok || !bytes.Equal(got.data, signedBytes) || got.etag != `"s1"` {
		t.Fatalf("s1.get(signed) = (ok=%v len=%d etag=%q)", ok, len(got.data), got.etag)
	}

	// Make cdnKey1 strictly older than cdnKey2 deterministically without sleeping,
	// then insert cdnKey2 to exceed the 200-byte cap: must evict cdnKey1 while
	// keeping the protected signed cover.
	s1.mu.Lock()
	m := s1.meta[cdnKey1]
	m.used -= 10_000
	s1.meta[cdnKey1] = m
	s1.mu.Unlock()

	s1.put(cdnKey2, cachedBlob{data: cdnBytes, storedAt: time.Now()}, false)
	s1.flush()

	if !s1.has(signedKey) {
		t.Fatal("trim evicted protected signed cover before ordinary CDN cover")
	}
	if s1.has(cdnKey1) {
		t.Fatal("trim did not evict older ordinary CDN cover")
	}
	cCount, mCount := counts()
	if cCount != 2 || mCount != 2 {
		t.Fatalf("IDB store counts after trim = (%d covers, %d meta), want (2, 2)", cCount, mCount)
	}

	// Simulate page reload with a brand-new browserStore instance.
	s2 := newBrowserStore("test-artwork-db", 200)
	defer s2.close()
	<-s2.ready

	if !s2.has(signedKey) {
		t.Fatal("reopened browserStore did not hydrate signed cover key from IDB meta")
	}
	got, ok := s2.get(context.Background(), signedKey)
	if !ok || !bytes.Equal(got.data, signedBytes) || got.etag != `"s1"` {
		t.Fatalf("reopened s2.get(signed) = (ok=%v len=%d etag=%q)", ok, len(got.data), got.etag)
	}

	// refreshMeta updates expiry/etag in IndexedDB without rewriting cover bytes.
	past := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	s2.refreshMeta(signedKey, cachedBlob{storedAt: past, expiresAt: past, etag: `"s2"`})
	s2.flush()
	s2.refreshMeta(signedKey, cachedBlob{storedAt: time.Now(), expiresAt: time.Time{}, etag: `"s3"`})
	s2.flush()

	s3 := newBrowserStore("test-artwork-db", 200)
	defer s3.close()
	<-s3.ready
	got3, ok3 := s3.get(context.Background(), signedKey)
	if !ok3 || !bytes.Equal(got3.data, signedBytes) || !got3.expiresAt.IsZero() || got3.etag != `"s3"` {
		t.Fatalf("after refreshMeta reopen: ok=%v expiresAt=%v etag=%q", ok3, got3.expiresAt, got3.etag)
	}
}

func TestBrowserStoreDegradesCleanlyWhenIndexedDBMissing(t *testing.T) {
	g := js.Global()
	prev := g.Get("indexedDB")
	g.Set("indexedDB", js.Undefined())
	defer g.Set("indexedDB", prev)

	s := newBrowserStore("missing-idb", 1024)
	defer s.close()
	<-s.ready

	s.put("k", cachedBlob{data: []byte("abc")}, true)
	if s.has("k") {
		t.Fatal("disabled browserStore retained key in memory")
	}
	if _, ok := s.get(context.Background(), "k"); ok {
		t.Fatal("disabled browserStore returned hit")
	}
	// Must never panic or block when IndexedDB is unavailable.
	s.touch("k")
}
