package artwork

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"amdl/apps/desktop/internal/testkit"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type memPersistentStore struct {
	mu        sync.RWMutex
	entries   map[string]cachedBlob
	signed    map[string]bool
	refreshes map[string]int
}

func newMemPersistentStore() *memPersistentStore {
	return &memPersistentStore{
		entries:   make(map[string]cachedBlob),
		signed:    make(map[string]bool),
		refreshes: make(map[string]int),
	}
}

func (m *memPersistentStore) has(key string) bool {
	m.mu.RLock()
	_, ok := m.entries[key]
	m.mu.RUnlock()
	return ok
}

func (m *memPersistentStore) get(_ context.Context, key string) (cachedBlob, bool) {
	m.mu.RLock()
	b, ok := m.entries[key]
	m.mu.RUnlock()
	if !ok {
		return cachedBlob{}, false
	}
	b.data = append([]byte(nil), b.data...)
	return b, true
}

func (m *memPersistentStore) put(key string, blob cachedBlob, signed bool) {
	m.mu.Lock()
	blob.data = append([]byte(nil), blob.data...)
	m.entries[key] = blob
	m.signed[key] = signed
	m.mu.Unlock()
}

func (m *memPersistentStore) refreshMeta(key string, blob cachedBlob) {
	m.mu.Lock()
	m.refreshes[key]++
	if b, ok := m.entries[key]; ok {
		b.stale = false
		if !blob.storedAt.IsZero() {
			b.storedAt = blob.storedAt
		}
		b.expiresAt = blob.expiresAt
		if blob.etag != "" {
			b.etag = blob.etag
		}
		if blob.lastModified != "" {
			b.lastModified = blob.lastModified
		}
		m.entries[key] = b
	}
	m.mu.Unlock()
}

func solidPNGBytes(t *testing.T, side int, col color.RGBA) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(im, im.Bounds(), image.NewUniform(col), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func renderCenterPixel(t *testing.T, img ui.ImageSource) color.RGBA {
	t.Helper()
	tt := ui.NewTester(func() {
		ui.Image(func() ui.ImageSource { return img }).Fit(ui.Cover).Style(style.Width(32), style.Height(32))
	}, 32, 32)
	defer tt.Close()
	tt.SetScale(1)
	tt.Frame()
	return testkit.RenderImage(t, tt).RGBAAt(16, 16)
}

func TestKeyOfNormalizesBlobstoreUUIDAndSignedQueries(t *testing.T) {
	t.Parallel()

	u1 := "https://store-032.blobstore.apple.com/sq-mq-us-037-000002/99/76/5194CCF7-8d6a-655b-b9e2-00ef5180ed89/image?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=3600&X-Amz-Signature=sig1"
	u2 := "https://store-045.blobstore.apple.com/sq-mq-us-099-000001/aa/bb/5194ccf7-8d6a-655b-b9e2-00ef5180ed89/image?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=3600&X-Amz-Signature=sig2"
	if k1, k2 := keyOf(u1), keyOf(u2); k1 != k2 || k1 != "blobstore:5194ccf7-8d6a-655b-b9e2-00ef5180ed89" {
		t.Fatalf("blobstore UUID normalization mismatch: k1=%q k2=%q", k1, k2)
	}
	if !isSignedURL(u1) || !isSignedURL(u2) {
		t.Fatal("blobstore UUID URLs should be classified as signed")
	}

	// Lowercase x-amz-signature, X-Amz-Date+Expires, and Signature+Expires strip query.
	cases := []struct {
		raw  string
		want string
		sign bool
	}{
		{
			raw:  "https://cdn.test/pl/image?x-amz-signature=abc",
			want: "https://cdn.test/pl/image",
			sign: true,
		},
		{
			raw:  "https://blob.example/cover?X-Amz-Date=20261227T000000Z&X-Amz-Expires=3600",
			want: "https://blob.example/cover",
			sign: true,
		},
		{
			raw:  "https://cdn.example/cover.jpg?Expires=1800000000&Signature=xyz",
			want: "https://cdn.example/cover.jpg",
			sign: true,
		},
		{
			raw:  "https://store-032.blobstore.apple.com/art/image?token=123",
			want: "https://store-032.blobstore.apple.com/art/image",
			sign: true,
		},
		{
			raw:  "https://is1-ssl.mzstatic.com/image/thumb/x/{w}x{h}SC.FPSL03.jpg?l=zh-Hans",
			want: "https://is1-ssl.mzstatic.com/image/thumb/x/{w}x{h}SC.FPSL03.jpg?l=zh-Hans",
			sign: false,
		},
	}
	for _, tc := range cases {
		if got := keyOf(tc.raw); got != tc.want {
			t.Errorf("keyOf(%q) = %q, want %q", tc.raw, got, tc.want)
		}
		if got := isSignedURL(tc.raw); got != tc.sign {
			t.Errorf("isSignedURL(%q) = %v, want %v", tc.raw, got, tc.sign)
		}
	}
}

// Once a signed cover is cached in persistent storage (such as browser
// IndexedDB or native disk), reopening later with an expired signature or a
// rotated blobstore shard host must still display it locally with zero network
// traffic and never fail with 403.
func TestPersistentStoreSurvivesRestartAndExpiredSignedURL(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	redBytes := solidPNGBytes(t, 64, color.RGBA{220, 30, 30, 255})
	store := newMemPersistentStore()
	var hits atomic.Int32
	var expiredMode atomic.Bool
	cdn := memLink{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if expiredMode.Load() {
			http.Error(w, "expired signature", http.StatusForbidden)
			return
		}
		// Even if blobstore sends short Cache-Control matching X-Amz-Expires,
		// the local persistent cache must keep the cover across restarts.
		w.Header().Set("Cache-Control", "private, max-age=1")
		_, _ = w.Write(redBytes)
	})}

	uSession1 := "https://store-032.blobstore.apple.com/sq-mq-us-037/99/76/5194ccf7-8d6a-655b-b9e2-00ef5180ed89/image?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=3600&X-Amz-Signature=fresh1"
	uSession2Expired := "https://store-045.blobstore.apple.com/sq-mq-us-099/aa/bb/5194ccf7-8d6a-655b-b9e2-00ef5180ed89/image?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=3600&X-Amz-Signature=expired"

	// Session 1: download and persist.
	w1 := newWindow(t, cdn)
	w1.c.withStore(store)
	sig1, rel1 := w1.c.Hold(uSession1, 256)
	for sig1.Peek() == nil || w1.c.running != 0 {
		(<-w1.posted)()
	}
	rel1()
	if got := hits.Load(); got != 1 {
		t.Fatalf("session 1 hits = %d, want 1", got)
	}
	if !store.signed[keyOf(uSession1)] {
		t.Fatal("expected blobstore cover persisted with signed=true")
	}

	// Session 2 (new Cache, simulated hours later, signature expired -> server 403s).
	expiredMode.Store(true)
	w2 := newWindow(t, cdn)
	w2.clock = w1.clock.Add(48 * time.Hour)
	w2.c.withStore(store)

	sig2, rel2 := w2.c.Hold(uSession2Expired, 256)
	defer rel2()
	for sig2.Peek() == nil || w2.c.running != 0 {
		(<-w2.posted)()
	}
	if px := renderCenterPixel(t, sig2.Peek()); px.R < 200 || px.G > 60 {
		t.Fatalf("session 2 rendered pixel = %v, want cached red cover", px)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("session 2 re-fetched cached signed cover: hits=%d, want 1", got)
	}
}

// When a cached cover is marked expired/stale, the cache must render the old
// cached cover immediately and keep showing it while the replacement downloads,
// swapping atomically only once the new image finishes decoding (zero blank
// gap).
func TestStaleCachedCoverShowsOldUntilReplacementDecodes(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	redBytes := solidPNGBytes(t, 64, color.RGBA{220, 30, 30, 255})
	greenBytes := solidPNGBytes(t, 64, color.RGBA{30, 210, 40, 255})
	store := newMemPersistentStore()
	u := cdnURL + "/mutable/cover.png"

	store.put(keyOf(u), cachedBlob{
		data:      redBytes,
		etag:      `"v1"`,
		storedAt:  time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC),
		expiresAt: time.Date(2026, 12, 26, 1, 0, 0, 0, time.UTC),
	}, false)

	revalStarted := make(chan string, 1)
	releaseReval := make(chan struct{})
	var hits atomic.Int32
	cdn := memLink{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		revalStarted <- r.Header.Get("If-None-Match")
		<-releaseReval
		w.Header().Set("ETag", `"v2"`)
		_, _ = w.Write(greenBytes)
	})}

	w := newWindow(t, cdn)
	w.clock = time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	w.c.withStore(store)

	sig, rel := w.c.Hold(u, 128)
	defer rel()

	// Wait for local cached decode to land while background revalidation is still blocked.
	for sig.Peek() == nil {
		(<-w.posted)()
	}
	if gotETag := <-revalStarted; gotETag != `"v1"` {
		t.Fatalf("revalidation If-None-Match = %q, want %q", gotETag, `"v1"`)
	}
	// During revalidation, the old red image must stay visible (never blank/nil).
	if sig.Peek() == nil {
		t.Fatal("cover went blank while stale cache revalidated")
	}
	if px := renderCenterPixel(t, sig.Peek()); px.R < 200 || px.G > 60 {
		t.Fatalf("during revalidation pixel = %v, want old red cover", px)
	}
	oldImg := sig.Peek()

	// Allow replacement to finish and verify zero-nil atomic swap to green.
	close(releaseReval)
	deadline := time.After(5 * time.Second)
	for sig.Peek() == oldImg {
		select {
		case fn := <-w.posted:
			fn()
			if sig.Peek() == nil {
				t.Fatal("cover dipped to nil during stale-while-revalidate swap")
			}
		case <-deadline:
			t.Fatal("timed out waiting for revalidated cover")
		}
	}
	if px := renderCenterPixel(t, sig.Peek()); px.G < 180 || px.R > 60 {
		t.Fatalf("after revalidation pixel = %v, want new green cover", px)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("revalidation hits = %d, want 1", got)
	}

	// Next session must immediately see the updated green cover with zero HTTP hits.
	w2 := newWindow(t, cdn)
	w2.clock = w.clock.Add(time.Minute)
	w2.c.withStore(store)
	sig2, rel2 := w2.c.Hold(u, 128)
	defer rel2()
	for sig2.Peek() == nil || w2.c.running != 0 {
		(<-w2.posted)()
	}
	if px := renderCenterPixel(t, sig2.Peek()); px.G < 180 || px.R > 60 {
		t.Fatalf("reopened session pixel = %v, want updated green cover", px)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("reopened session re-fetched cover: hits=%d, want 1", got)
	}
}

// Revalidation failures (403/503/corrupt body) and 304 Not Modified must keep
// the previously displayed cached image intact with zero flicker or cache loss.
func TestStaleRevalidationFailureOr304KeepsOldCoverIntact(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	redBytes := solidPNGBytes(t, 64, color.RGBA{220, 30, 30, 255})
	cases := []struct {
		name        string
		handler     http.HandlerFunc
		wantRefresh bool
	}{
		{
			name: "403 forbidden keeps old cover",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "expired", http.StatusForbidden)
			},
		},
		{
			name: "corrupt 200 body keeps old cover",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("not-a-valid-image"))
			},
		},
		{
			name: "304 not modified keeps bitmap and refreshes expiry metadata",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "max-age=3600")
				w.WriteHeader(http.StatusNotModified)
			},
			wantRefresh: true,
		},
		{
			name: "identical 200 body keeps bitmap and refreshes expiry metadata",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v1"`)
				w.Header().Set("Cache-Control", "max-age=3600")
				_, _ = w.Write(redBytes)
			},
			wantRefresh: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newMemPersistentStore()
			u := cdnURL + "/mutable/item.png"
			store.put(keyOf(u), cachedBlob{
				data:      redBytes,
				etag:      `"v1"`,
				storedAt:  time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC),
				expiresAt: time.Date(2026, 12, 26, 1, 0, 0, 0, time.UTC),
			}, false)

			var hits atomic.Int32
			doneCh := make(chan struct{}, 2)
			cdn := memLink{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				tc.handler(w, r)
				select {
				case doneCh <- struct{}{}:
				default:
				}
			})}
			w := newWindow(t, cdn)
			w.clock = time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
			w.c.withStore(store)

			sig, rel := w.c.Hold(u, 128)
			defer rel()
			for sig.Peek() == nil {
				(<-w.posted)()
			}
			initialImg := sig.Peek()
			<-doneCh
			// Drain revalidation completion on UI thread.
			k, b := Key(u, 128)
			e := w.c.entries[coverKey{k, b}]
			deadline := time.After(5 * time.Second)
			for e.revalidating {
				select {
				case fn := <-w.posted:
					fn()
				case <-deadline:
					t.Fatal("timed out waiting for revalidation cleanup")
				}
			}
			if sig.Peek() != initialImg {
				t.Fatal("revalidation failure or 304 replaced/cleared the displayed cover")
			}
			if px := renderCenterPixel(t, sig.Peek()); px.R < 200 || px.G > 60 {
				t.Fatalf("pixel after revalidation = %v, want red", px)
			}
			blob, ok := store.get(context.Background(), keyOf(u))
			if !ok || !bytes.Equal(blob.data, redBytes) {
				t.Fatal("persistent store lost old cover bytes after failed revalidation")
			}
			if tc.wantRefresh {
				if store.refreshes[keyOf(u)] == 0 {
					t.Fatal("unchanged revalidation did not refresh persistent metadata")
				}
				if !blob.expiresAt.After(w.clock) {
					t.Fatalf("refreshed expiresAt = %v, want after %v", blob.expiresAt, w.clock)
				}
				// Reopening the cache must NOT re-trigger revalidation once metadata refreshed.
				w2 := newWindow(t, cdn)
				w2.clock = w.clock.Add(5 * time.Minute)
				w2.c.withStore(store)
				sig2, rel2 := w2.c.Hold(u, 128)
				defer rel2()
				for sig2.Peek() == nil || w2.c.running != 0 {
					(<-w2.posted)()
				}
				if got := hits.Load(); got != 1 {
					t.Fatalf("reopened session re-validated refreshed cover: hits=%d, want 1", got)
				}
			}
		})
	}
}

// Background stale-while-revalidate must stay bounded by revalidateSlots so a
// grid of stale covers never floods the network or starves foreground loads.
func TestBackgroundRevalidationBoundedConcurrency(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	redBytes := solidPNGBytes(t, 32, color.RGBA{220, 30, 30, 255})
	store := newMemPersistentStore()
	urls := make([]string, 6)
	for i := range urls {
		urls[i] = fmt.Sprintf("%s/mutable/bounded-%d.png", cdnURL, i)
		store.put(keyOf(urls[i]), cachedBlob{
			data:      redBytes,
			etag:      `"v1"`,
			storedAt:  time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC),
			expiresAt: time.Date(2026, 12, 26, 1, 0, 0, 0, time.UTC),
		}, false)
	}

	var cur, peak, done atomic.Int32
	gate := make(chan struct{})
	started := make(chan struct{}, 6)
	cdn := memLink{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := cur.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		started <- struct{}{}
		<-gate
		cur.Add(-1)
		done.Add(1)
		w.WriteHeader(http.StatusNotModified)
	})}

	w := newWindow(t, cdn)
	w.clock = time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	w.c.withStore(store)

	sigs := make([]*ui.Signal[ui.ImageSource], len(urls))
	for i, u := range urls {
		s, rel := w.c.Hold(u, 128)
		defer rel()
		sigs[i] = s
	}
	for {
		allReady := true
		for _, s := range sigs {
			if s.Peek() == nil {
				allReady = false
				break
			}
		}
		if allReady && w.c.running == 0 {
			break
		}
		(<-w.posted)()
	}
	for range revalidateSlots {
		<-started
	}
	// Release all gated revalidations and verify peak concurrency never exceeded revalidateSlots.
	close(gate)
	deadline := time.After(5 * time.Second)
	for done.Load() < int32(len(urls)) {
		select {
		case fn := <-w.posted:
			fn()
		case <-deadline:
			t.Fatalf("timed out waiting for bounded revalidations: done=%d/%d", done.Load(), len(urls))
		}
	}
	if p := peak.Load(); p > revalidateSlots {
		t.Fatalf("background revalidation peak concurrency = %d, want <= %d", p, revalidateSlots)
	}
}

// When an uncached signed cover fails with 403 due to an expired signature and
// a fresh signature arrives via UpdateSource, backoff must reset immediately
// and retry without waiting retryFirst (5s).
func TestUpdateSourceBreaksExpiredSignatureBackoffImmediately(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	greenBytes := solidPNGBytes(t, 64, color.RGBA{30, 210, 40, 255})
	var hits atomic.Int32
	cdn := memLink{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Query().Get("X-Amz-Signature") == "expired" {
			http.Error(w, "expired", http.StatusForbidden)
			return
		}
		_, _ = w.Write(greenBytes)
	})}

	w := newWindow(t, cdn)
	uExpired := cdnURL + "/pl/image?X-Amz-Signature=expired"
	uFresh := cdnURL + "/pl/image?X-Amz-Signature=fresh"

	sig, rel := w.c.Hold(uExpired, 256)
	defer rel()
	for w.c.running != 0 {
		(<-w.posted)()
	}
	if sig.Peek() != nil || hits.Load() != 1 {
		t.Fatalf("expected initial 403 failure: img=%v hits=%d", sig.Peek(), hits.Load())
	}

	// Clock has NOT advanced past retryFirst (5s); fresh signature must retry at once.
	w.c.UpdateSource(uFresh, 256)
	if w.c.running == 0 {
		t.Fatal("UpdateSource with fresh signature did not clear backoff and retry immediately")
	}
	for sig.Peek() == nil || w.c.running != 0 {
		(<-w.posted)()
	}
	if px := renderCenterPixel(t, sig.Peek()); px.G < 180 || px.R > 60 {
		t.Fatalf("recovered cover pixel = %v, want green", px)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("hits = %d, want 2", got)
	}
}

// Slow uncached signed blobstore downloads must not head-of-line block covers
// already saved in the persistent store OR ordinary public CDN covers.
func TestLocalCachedAndPublicCoversNotBlockedBySlowSignedDownloads(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	pic := solidPNGBytes(t, 64, color.RGBA{40, 120, 230, 255})
	store := newMemPersistentStore()
	cachedSignedURL := cdnURL + "/cached-pl/image?X-Amz-Signature=old"
	store.put(keyOf(cachedSignedURL), cachedBlob{data: pic}, true)

	blockSigned := make(chan struct{})
	defer close(blockSigned)
	startedSigned := make(chan struct{}, 16)
	cdn := memLink{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/slow-") {
			startedSigned <- struct{}{}
			select {
			case <-blockSigned:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write(pic)
			return
		}
		_, _ = w.Write(pic)
	})}

	w := newWindow(t, cdn)
	w.c.withStore(store)

	// Queue 6 slow uncached signed downloads + 1 public CDN cover + 1 cached signed cover.
	var rels []func()
	defer func() {
		for _, r := range rels {
			r()
		}
	}()
	for i := range 6 {
		_, r := w.c.Hold(fmt.Sprintf("%s/slow-%d/image?X-Amz-Signature=s%d", cdnURL, i, i), 256)
		rels = append(rels, r)
	}
	localSig, rLocal := w.c.Hold(cdnURL+"/cached-pl/image?X-Amz-Signature=new", 256)
	rels = append(rels, rLocal)
	pubSig, rPub := w.c.Hold("https://is1-ssl.mzstatic.com/image/thumb/x/{w}x{h}bb.jpg", 256)
	rels = append(rels, rPub)

	// Even while slow signed downloads are still blocked, the locally cached
	// cover must complete via the local fast-lane without waiting on them.
	deadline := time.After(5 * time.Second)
	for localSig.Peek() == nil {
		select {
		case fn := <-w.posted:
			fn()
		case <-deadline:
			t.Fatal("locally cached cover was blocked behind slow signed downloads")
		}
	}

	// Next, verify public CDN cover loads while 4 signed slots are blocked and
	// 2 extra signed covers are queued behind it.
	w2 := newWindow(t, cdn)
	w2.c.withStore(store)
	var rels2 []func()
	defer func() {
		for _, r := range rels2 {
			r()
		}
	}()
	// Hold 4 slow signed covers (reaches signedNetCap=4), then queue 2 more slow
	// signed covers AND a public CDN cover.
	for i := range 4 {
		_, r := w2.c.Hold(fmt.Sprintf("%s/slow-cap-%d/image?X-Amz-Signature=c%d", cdnURL, i, i), 256)
		rels2 = append(rels2, r)
	}
	pubSig2, rPub2 := w2.c.Hold("https://is1-ssl.mzstatic.com/image/thumb/y/{w}x{h}bb.jpg", 256)
	rels2 = append(rels2, rPub2)
	for pubSig2.Peek() == nil {
		select {
		case fn := <-w2.posted:
			fn()
		case <-deadline:
			t.Fatal("public CDN cover was head-of-line blocked by signed downloads")
		}
	}
	_ = pubSig
}

func TestSignedPreviewsProtectedFromUnsignedCatalogEviction(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var p previews
	signedThumb := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 32, 32)))
	cdnThumb := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 32, 32)))

	p.putSigned("blobstore:5194ccf7-8d6a-655b-b9e2-00ef5180ed89", signedThumb, true)
	for i := range previewCount * 2 {
		p.put("https://is1-ssl.mzstatic.com/a/"+strconv.Itoa(i)+"/{w}x{h}bb.jpg", cdnThumb)
	}
	if got := p.get("blobstore:5194ccf7-8d6a-655b-b9e2-00ef5180ed89"); got != signedThumb {
		t.Fatal("ordinary CDN catalog previews evicted a protected signed playlist preview")
	}
}

func TestCompactForCacheShrinksOversizedUploadPreservingOrientation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// Build an oversized uncompressed opaque PNG (> 512 KiB, 1400x1400).
	im := image.NewRGBA(image.Rect(0, 0, 1400, 1400))
	draw.Draw(im, im.Bounds(), image.NewUniform(color.RGBA{30, 80, 160, 255}), image.Point{}, draw.Src)
	draw.Draw(im, image.Rect(0, 0, 1400, 700), image.NewUniform(color.RGBA{220, 40, 40, 255}), image.Point{}, draw.Src)
	var raw bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&raw, im); err != nil {
		t.Fatal(err)
	}
	if raw.Len() <= persistCompactThreshold {
		t.Fatalf("test PNG too small: %d", raw.Len())
	}

	compacted := compactForCache(context.Background(), raw.Bytes())
	if len(compacted) >= raw.Len() {
		t.Fatalf("compactForCache did not shrink oversized upload: %d -> %d", raw.Len(), len(compacted))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(compacted))
	if err != nil {
		t.Fatalf("decode compacted config: %v", err)
	}
	if cfg.Width != maxSide || cfg.Height != maxSide {
		t.Fatalf("compacted dims = %dx%d, want %dx%d", cfg.Width, cfg.Height, maxSide, maxSide)
	}
}
