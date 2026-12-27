//go:build js

package artwork

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"syscall/js"
	"time"
)

const (
	browserArtworkDBName    = "amdl-artwork-cache"
	browserArtworkDBVer     = 1
	browserCoversStore      = "covers"
	browserMetaStore        = "meta"
	browserCacheLimit       = 128 << 20
	browserMaxPendingWrites = 128
)

type browserMeta struct {
	size         int64
	used         int64
	storedAt     int64
	expiresAt    int64
	signed       bool
	etag         string
	lastModified string
}

type browserPendingPut struct {
	seq  uint64
	data []byte
	meta browserMeta
}

type browserStore struct {
	dbName       string
	limit        int64
	onReady      func()
	ready        chan struct{}
	db           js.Value
	mu           sync.RWMutex
	meta         map[string]browserMeta
	total        int64
	nextSeq      uint64
	pendingPut   map[string]browserPendingPut
	pendingTouch map[string]browserMeta
	flushWaiters []chan struct{}
	wake         chan struct{}
	closed       bool
}

// WithBrowserCache persists fetched covers across browser reloads and session
// restarts in a dedicated lazy IndexedDB store (amdl-artwork-cache). It works
// on both HTTPS origins (demo.amdl.dev) and plain HTTP LAN hosts (/wasm/), and
// degrades cleanly to no-op when IndexedDB is unavailable.
func (c *Cache) WithBrowserCache() *Cache {
	if c == nil {
		return nil
	}
	var onReady func()
	if c.post != nil {
		onReady = func() { c.post(c.next) }
	}
	return c.withStore(newBrowserStoreWithReady(browserArtworkDBName, browserCacheLimit, onReady))
}

func newBrowserStore(dbName string, limit int64) *browserStore {
	return newBrowserStoreWithReady(dbName, limit, nil)
}

func newBrowserStoreWithReady(dbName string, limit int64, onReady func()) *browserStore {
	if dbName == "" {
		dbName = browserArtworkDBName
	}
	if limit <= 0 {
		limit = browserCacheLimit
	}
	s := &browserStore{
		dbName:       dbName,
		limit:        limit,
		onReady:      onReady,
		ready:        make(chan struct{}),
		meta:         make(map[string]browserMeta),
		pendingPut:   make(map[string]browserPendingPut),
		pendingTouch: make(map[string]browserMeta),
		wake:         make(chan struct{}, 1),
	}
	go s.init()
	go s.writeLoop()
	return s
}

func (s *browserStore) flush() {
	if s == nil {
		return
	}
	<-s.ready
	s.mu.Lock()
	if s.closed || !s.db.Truthy() || (len(s.pendingPut) == 0 && len(s.pendingTouch) == 0) {
		s.mu.Unlock()
		return
	}
	done := make(chan struct{})
	s.flushWaiters = append(s.flushWaiters, done)
	s.signalWakeLocked()
	s.mu.Unlock()
	<-done
}

func (s *browserStore) notifyFlushedLocked() {
	if len(s.pendingPut) != 0 || len(s.pendingTouch) != 0 || len(s.flushWaiters) == 0 {
		return
	}
	waiters := s.flushWaiters
	s.flushWaiters = nil
	for _, ch := range waiters {
		close(ch)
	}
}

func (s *browserStore) close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	clear(s.pendingPut)
	clear(s.pendingTouch)
	s.notifyFlushedLocked()
	close(s.wake)
	s.mu.Unlock()
}

func catchJS(err *error) {
	if v := recover(); v != nil {
		if e, ok := v.(js.Error); ok {
			*err = e
			return
		}
		panic(v)
	}
}

func (s *browserStore) init() {
	hydrated := false
	defer func() {
		if hydrated && s.onReady != nil {
			s.onReady()
		}
	}()
	defer close(s.ready)
	db, err := openArtworkIDB(s.dbName)
	if err != nil || !db.Truthy() {
		s.mu.Lock()
		clear(s.meta)
		s.total = 0
		s.mu.Unlock()
		s.close()
		return
	}
	s.db = db
	entries, err := readAllBrowserMeta(db)
	if err == nil && len(entries) > 0 {
		hydrated = true
		s.mu.Lock()
		for k, v := range entries {
			if _, exists := s.meta[k]; !exists {
				s.meta[k] = v
				s.total += v.size
			}
		}
		over := s.total > s.limit
		s.mu.Unlock()
		if over {
			s.trimTo(s.limit)
		}
	}
}

func openArtworkIDB(dbName string) (_ js.Value, err error) {
	defer catchJS(&err)
	idb := js.Global().Get("indexedDB")
	if !idb.Truthy() || idb.Get("open").Type() != js.TypeFunction {
		return js.Undefined(), errors.New("indexedDB unavailable")
	}
	req := idb.Call("open", dbName, browserArtworkDBVer)
	type openRes struct {
		db  js.Value
		err error
	}
	done := make(chan openRes, 1)
	var (
		once      sync.Once
		onUpgrade js.Func
		onSuccess js.Func
		onError   js.Func
		onBlocked js.Func
	)
	finish := func(res openRes) {
		once.Do(func() {
			done <- res
			go func() {
				onUpgrade.Release()
				onSuccess.Release()
				onError.Release()
				onBlocked.Release()
			}()
		})
	}
	onUpgrade = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		defer func() { _ = recover() }()
		db := req.Get("result")
		names := db.Get("objectStoreNames")
		if !names.Call("contains", browserCoversStore).Bool() {
			db.Call("createObjectStore", browserCoversStore, map[string]any{"keyPath": "key"})
		}
		if !names.Call("contains", browserMetaStore).Bool() {
			db.Call("createObjectStore", browserMetaStore, map[string]any{"keyPath": "key"})
		}
		return nil
	})
	onSuccess = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		finish(openRes{db: req.Get("result")})
		return nil
	})
	onError = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		finish(openRes{err: errors.New("open artwork indexedDB failed")})
		return nil
	})
	onBlocked = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		finish(openRes{err: errors.New("open artwork indexedDB blocked")})
		return nil
	})
	req.Set("onupgradeneeded", onUpgrade)
	req.Set("onsuccess", onSuccess)
	req.Set("onerror", onError)
	req.Set("onblocked", onBlocked)
	res := <-done
	return res.db, res.err
}

func readAllBrowserMeta(db js.Value) (_ map[string]browserMeta, err error) {
	defer catchJS(&err)
	tx := db.Call("transaction", browserMetaStore, "readonly")
	req := tx.Call("objectStore", browserMetaStore).Call("getAll")
	type res struct {
		val js.Value
		err error
	}
	done := make(chan res, 1)
	var (
		once      sync.Once
		onSuccess js.Func
		onError   js.Func
	)
	finish := func(r res) {
		once.Do(func() {
			done <- r
			go func() {
				onSuccess.Release()
				onError.Release()
			}()
		})
	}
	onSuccess = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		finish(res{val: req.Get("result")})
		return nil
	})
	onError = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		finish(res{err: errors.New("read artwork meta failed")})
		return nil
	})
	req.Set("onsuccess", onSuccess)
	req.Set("onerror", onError)
	got := <-done
	if got.err != nil || !got.val.Truthy() {
		return nil, got.err
	}
	n := got.val.Length()
	out := make(map[string]browserMeta, n)
	for i := range n {
		rec := got.val.Index(i)
		if !rec.Truthy() || rec.Type() != js.TypeObject {
			continue
		}
		k := jsStr(rec, "key")
		if k == "" {
			continue
		}
		out[k] = browserMeta{
			size:         jsInt64(rec, "size"),
			used:         jsInt64(rec, "used"),
			storedAt:     jsInt64(rec, "storedAt"),
			expiresAt:    jsInt64(rec, "expiresAt"),
			signed:       rec.Get("signed").Truthy(),
			etag:         jsStr(rec, "etag"),
			lastModified: jsStr(rec, "lastModified"),
		}
	}
	return out, nil
}

func jsStr(obj js.Value, prop string) string {
	v := obj.Get(prop)
	if v.Type() == js.TypeString {
		return v.String()
	}
	return ""
}

func jsInt64(obj js.Value, prop string) int64 {
	v := obj.Get(prop)
	if v.Type() == js.TypeNumber {
		return int64(v.Float())
	}
	return 0
}

func (s *browserStore) has(key string) bool {
	if s == nil || key == "" {
		return false
	}
	s.mu.RLock()
	_, ok := s.meta[key]
	s.mu.RUnlock()
	return ok
}

func metaToBlob(data []byte, meta browserMeta) cachedBlob {
	var storedAt, expiresAt time.Time
	if meta.storedAt > 0 {
		storedAt = time.UnixMilli(meta.storedAt)
	}
	if meta.expiresAt > 0 {
		expiresAt = time.UnixMilli(meta.expiresAt)
	}
	return cachedBlob{
		data:         data,
		etag:         meta.etag,
		lastModified: meta.lastModified,
		storedAt:     storedAt,
		expiresAt:    expiresAt,
	}
}

func (s *browserStore) get(ctx context.Context, key string) (cachedBlob, bool) {
	if s == nil || key == "" {
		return cachedBlob{}, false
	}
	// Serve any still-flushing write directly from pendingPut so write-then-read
	// never races with the asynchronous IndexedDB transaction.
	s.mu.RLock()
	if p, ok := s.pendingPut[key]; ok {
		cp := append([]byte(nil), p.data...)
		meta := p.meta
		s.mu.RUnlock()
		return metaToBlob(cp, meta), true
	}
	s.mu.RUnlock()

	select {
	case <-s.ready:
	case <-ctx.Done():
		return cachedBlob{}, false
	}
	if !s.db.Truthy() {
		return cachedBlob{}, false
	}
	s.mu.RLock()
	if p, ok := s.pendingPut[key]; ok {
		cp := append([]byte(nil), p.data...)
		meta := p.meta
		s.mu.RUnlock()
		return metaToBlob(cp, meta), true
	}
	meta, ok := s.meta[key]
	s.mu.RUnlock()
	if !ok {
		return cachedBlob{}, false
	}
	data, err := readBrowserCover(ctx, s.db, key)
	if err != nil || len(data) == 0 {
		if ctx.Err() == nil && err == nil {
			// Meta existed without cover payload (partial cleanup); remove only
			// if no newer put has replaced or queued it.
			s.mu.Lock()
			if _, pending := s.pendingPut[key]; !pending {
				if cur, exists := s.meta[key]; exists && cur.storedAt == meta.storedAt {
					s.total -= cur.size
					delete(s.meta, key)
				}
			}
			s.mu.Unlock()
		}
		return cachedBlob{}, false
	}
	nowMs := time.Now().UnixMilli()
	if nowMs-meta.used >= touchEvery.Milliseconds() {
		s.touch(key)
	}
	return metaToBlob(data, meta), true
}

func readBrowserCover(ctx context.Context, db js.Value, key string) (_ []byte, err error) {
	defer catchJS(&err)
	tx := db.Call("transaction", browserCoversStore, "readonly")
	req := tx.Call("objectStore", browserCoversStore).Call("get", key)
	type res struct {
		val js.Value
		err error
	}
	done := make(chan res, 1)
	var (
		once      sync.Once
		onSuccess js.Func
		onError   js.Func
	)
	finish := func(r res) {
		once.Do(func() {
			done <- r
			go func() {
				onSuccess.Release()
				onError.Release()
			}()
		})
	}
	onSuccess = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		finish(res{val: req.Get("result")})
		return nil
	})
	onError = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		finish(res{err: errors.New("read artwork blob failed")})
		return nil
	})
	req.Set("onsuccess", onSuccess)
	req.Set("onerror", onError)

	var got res
	select {
	case got = <-done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if got.err != nil || !got.val.Truthy() || got.val.Type() != js.TypeObject {
		return nil, got.err
	}
	raw := got.val.Get("data")
	if !raw.Truthy() {
		return nil, nil
	}
	u8Ctor := js.Global().Get("Uint8Array")
	if !raw.InstanceOf(u8Ctor) {
		raw = u8Ctor.New(raw)
	}
	n := raw.Get("byteLength").Int()
	if n <= 0 {
		return nil, nil
	}
	out := make([]byte, n)
	js.CopyBytesToGo(out, raw)
	return out, nil
}

func (s *browserStore) signalWakeLocked() {
	if s.closed {
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *browserStore) put(key string, blob cachedBlob, signed bool) {
	if s == nil || key == "" || len(blob.data) == 0 {
		return
	}
	nowMs := time.Now().UnixMilli()
	storedMs := nowMs
	if !blob.storedAt.IsZero() {
		storedMs = blob.storedAt.UnixMilli()
	}
	var expiresMs int64
	if !blob.expiresAt.IsZero() {
		expiresMs = blob.expiresAt.UnixMilli()
	}
	meta := browserMeta{
		size:         int64(len(blob.data)),
		used:         nowMs,
		storedAt:     storedMs,
		expiresAt:    expiresMs,
		signed:       signed,
		etag:         blob.etag,
		lastModified: blob.lastModified,
	}
	cp := append([]byte(nil), blob.data...)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	// Under extreme burst pressure, prioritize signed covers over ordinary CDN.
	if _, overwriting := s.pendingPut[key]; !overwriting && !signed && len(s.pendingPut) >= browserMaxPendingWrites {
		s.mu.Unlock()
		return
	}
	if prev, exists := s.meta[key]; exists {
		s.total -= prev.size
		if prev.signed {
			meta.signed = true
		}
	}
	s.nextSeq++
	s.meta[key] = meta
	s.total += meta.size
	s.pendingPut[key] = browserPendingPut{seq: s.nextSeq, data: cp, meta: meta}
	delete(s.pendingTouch, key)
	s.signalWakeLocked()
	s.mu.Unlock()
}

func (s *browserStore) touch(key string) {
	if s == nil || key == "" {
		return
	}
	nowMs := time.Now().UnixMilli()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	m, ok := s.meta[key]
	if ok {
		m.used = nowMs
		s.meta[key] = m
		if p, pending := s.pendingPut[key]; pending {
			p.meta.used = nowMs
			s.pendingPut[key] = p
		} else {
			s.pendingTouch[key] = m
		}
		s.signalWakeLocked()
	}
	s.mu.Unlock()
}

func (s *browserStore) refreshMeta(key string, blob cachedBlob) {
	if s == nil || key == "" {
		return
	}
	nowMs := time.Now().UnixMilli()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	m, ok := s.meta[key]
	if ok {
		m.used = nowMs
		if !blob.storedAt.IsZero() {
			m.storedAt = blob.storedAt.UnixMilli()
		}
		if blob.expiresAt.IsZero() {
			m.expiresAt = 0
		} else {
			m.expiresAt = blob.expiresAt.UnixMilli()
		}
		if blob.etag != "" {
			m.etag = blob.etag
		}
		if blob.lastModified != "" {
			m.lastModified = blob.lastModified
		}
		s.meta[key] = m
		if p, pending := s.pendingPut[key]; pending {
			p.meta = m
			s.pendingPut[key] = p
		} else {
			s.pendingTouch[key] = m
		}
		s.signalWakeLocked()
	}
	s.mu.Unlock()
}

func (s *browserStore) writeLoop() {
	<-s.ready
	if !s.db.Truthy() {
		s.mu.Lock()
		clear(s.pendingPut)
		clear(s.pendingTouch)
		s.mu.Unlock()
		return
	}
	for {
		key, putItem, isPut, touchMeta, isTouch := s.nextPending()
		if !isPut && !isTouch {
			s.mu.Lock()
			s.notifyFlushedLocked()
			s.mu.Unlock()
			if _, ok := <-s.wake; !ok {
				return
			}
			continue
		}
		if isPut {
			err := writeBrowserCover(s.db, key, putItem.data, putItem.meta)
			if err != nil && isQuotaError(err) {
				s.trimTo(max(s.limit/2, 16<<20))
				err = writeBrowserCover(s.db, key, putItem.data, putItem.meta)
			}
			s.mu.Lock()
			if cur, ok := s.pendingPut[key]; ok && cur.seq == putItem.seq {
				delete(s.pendingPut, key)
			}
			if err != nil {
				if _, stillPending := s.pendingPut[key]; !stillPending {
					if cur, ok := s.meta[key]; ok && cur.storedAt == putItem.meta.storedAt {
						s.total -= cur.size
						delete(s.meta, key)
					}
				}
			}
			over := s.total > s.limit
			s.mu.Unlock()
			if err == nil && over {
				s.trimTo(s.limit)
			}
			continue
		}
		_ = writeBrowserMeta(s.db, key, touchMeta)
	}
}

func (s *browserStore) nextPending() (key string, putItem browserPendingPut, isPut bool, touchMeta browserMeta, isTouch bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, p := range s.pendingPut {
		return k, p, true, browserMeta{}, false
	}
	for k, m := range s.pendingTouch {
		delete(s.pendingTouch, k)
		return k, browserPendingPut{}, false, m, true
	}
	return "", browserPendingPut{}, false, browserMeta{}, false
}

func isQuotaError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "quota") || strings.Contains(msg, "ns_error_dom_quota")
}

func writeBrowserCover(db js.Value, key string, data []byte, meta browserMeta) (err error) {
	defer catchJS(&err)
	stores := js.Global().Get("Array").New(browserCoversStore, browserMetaStore)
	tx := db.Call("transaction", stores, "readwrite")
	done := make(chan error, 1)
	var (
		once       sync.Once
		onComplete js.Func
		onError    js.Func
		onAbort    js.Func
	)
	finish := func(e error) {
		once.Do(func() {
			done <- e
			go func() {
				onComplete.Release()
				onError.Release()
				onAbort.Release()
			}()
		})
	}
	txErr := func(fallback string) error {
		if e := tx.Get("error"); e.Truthy() {
			if name := jsStr(e, "name"); name != "" {
				return errors.New(name)
			}
			if msg := jsStr(e, "message"); msg != "" {
				return errors.New(msg)
			}
		}
		return errors.New(fallback)
	}
	onComplete = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		finish(nil)
		return nil
	})
	onError = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		finish(txErr("write artwork failed"))
		return nil
	})
	onAbort = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		finish(txErr("write artwork aborted"))
		return nil
	})
	tx.Set("oncomplete", onComplete)
	tx.Set("onerror", onError)
	tx.Set("onabort", onAbort)

	u8 := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(u8, data)
	tx.Call("objectStore", browserCoversStore).Call("put", map[string]any{
		"key":  key,
		"data": u8,
	})
	tx.Call("objectStore", browserMetaStore).Call("put", metaRecord(key, meta))
	return <-done
}

func writeBrowserMeta(db js.Value, key string, meta browserMeta) (err error) {
	defer catchJS(&err)
	tx := db.Call("transaction", browserMetaStore, "readwrite")
	done := make(chan error, 1)
	var (
		once       sync.Once
		onComplete js.Func
		onError    js.Func
		onAbort    js.Func
	)
	finish := func(e error) {
		once.Do(func() {
			done <- e
			go func() {
				onComplete.Release()
				onError.Release()
				onAbort.Release()
			}()
		})
	}
	onComplete = js.FuncOf(func(_ js.Value, _ []js.Value) any { finish(nil); return nil })
	onError = js.FuncOf(func(_ js.Value, _ []js.Value) any { finish(errors.New("touch artwork meta failed")); return nil })
	onAbort = js.FuncOf(func(_ js.Value, _ []js.Value) any { finish(errors.New("touch artwork meta aborted")); return nil })
	tx.Set("oncomplete", onComplete)
	tx.Set("onerror", onError)
	tx.Set("onabort", onAbort)
	tx.Call("objectStore", browserMetaStore).Call("put", metaRecord(key, meta))
	return <-done
}

func metaRecord(key string, meta browserMeta) map[string]any {
	return map[string]any{
		"key":          key,
		"size":         float64(meta.size),
		"used":         float64(meta.used),
		"storedAt":     float64(meta.storedAt),
		"expiresAt":    float64(meta.expiresAt),
		"signed":       meta.signed,
		"etag":         meta.etag,
		"lastModified": meta.lastModified,
	}
}

func (s *browserStore) trimTo(limit int64) {
	type cand struct {
		key    string
		size   int64
		used   int64
		signed bool
	}
	s.mu.RLock()
	if s.total <= limit {
		s.mu.RUnlock()
		return
	}
	cands := make([]cand, 0, len(s.meta))
	total := s.total
	for k, m := range s.meta {
		if _, pending := s.pendingPut[k]; pending {
			continue
		}
		cands = append(cands, cand{key: k, size: m.size, used: m.used, signed: m.signed})
	}
	s.mu.RUnlock()

	// Evict ordinary public CDN covers before slow private/signed covers so
	// browsing large catalogs never displaces user playlist covers.
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].signed != cands[j].signed {
			return !cands[i].signed
		}
		return cands[i].used < cands[j].used
	})
	var victims []string
	for _, c := range cands {
		if total <= limit {
			break
		}
		victims = append(victims, c.key)
		total -= c.size
	}
	if len(victims) == 0 {
		return
	}
	if err := deleteBrowserKeys(s.db, victims); err != nil {
		return
	}
	s.mu.Lock()
	for _, k := range victims {
		if _, pending := s.pendingPut[k]; pending {
			continue
		}
		if m, ok := s.meta[k]; ok {
			s.total -= m.size
			delete(s.meta, k)
		}
	}
	if s.total < 0 {
		s.total = 0
	}
	s.mu.Unlock()
}

func deleteBrowserKeys(db js.Value, keys []string) (err error) {
	defer catchJS(&err)
	stores := js.Global().Get("Array").New(browserCoversStore, browserMetaStore)
	tx := db.Call("transaction", stores, "readwrite")
	done := make(chan error, 1)
	var (
		once       sync.Once
		onComplete js.Func
		onError    js.Func
		onAbort    js.Func
	)
	finish := func(e error) {
		once.Do(func() {
			done <- e
			go func() {
				onComplete.Release()
				onError.Release()
				onAbort.Release()
			}()
		})
	}
	onComplete = js.FuncOf(func(_ js.Value, _ []js.Value) any { finish(nil); return nil })
	onError = js.FuncOf(func(_ js.Value, _ []js.Value) any { finish(errors.New("delete artwork failed")); return nil })
	onAbort = js.FuncOf(func(_ js.Value, _ []js.Value) any { finish(errors.New("delete artwork aborted")); return nil })
	tx.Set("oncomplete", onComplete)
	tx.Set("onerror", onError)
	tx.Set("onabort", onAbort)

	covers := tx.Call("objectStore", browserCoversStore)
	meta := tx.Call("objectStore", browserMetaStore)
	for _, k := range keys {
		covers.Call("delete", k)
		meta.Call("delete", k)
	}
	return <-done
}
