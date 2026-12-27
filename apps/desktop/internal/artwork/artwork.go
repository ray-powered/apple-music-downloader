// Package artwork fetches and decodes album covers for the views: off the UI
// thread, a few at a time, the ones the window shows now before any it showed
// before, sized for where they show, and kept decoded until they take more
// memory than keepBytes, the least lately shown released first.
package artwork

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/egoist/mygo/netproxy"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// keepBytes bounds decoded covers. Evict the least recently shown
// first, allowing a grace period of shownLately when possible. Protect
// the last frame's covers even on an idle window that draws no frames.
// failedRelease is how long to remember an unused failed request and
// sweepEvery bounds how often to check outside memory pressure. maxSide
// limits large uploads served at a fixed URL, such as playlist covers.
const (
	keepBytes           = 128 << 20
	keepBytesJS         = 64 << 20
	rawKeepBytes        = 8 << 20
	rawMaxBytes         = 512 << 10
	maxReleasedEntries  = 512
	downloadPreallocMax = 1 << 20
	shownLately         = 5 * time.Second
	idleSweepGrace      = 100 * time.Millisecond
	lastFrame           = 250 * time.Millisecond
	failedRelease       = 2 * time.Minute
	sweepEvery          = time.Minute
	maxSide             = 1200
)

// retryFirst is how long a cover that failed to load waits before it is
// tried again, doubling with each failure up to retryMost: a view asks for
// it every frame, so without a retry one dropped request would leave its
// placeholder for as long as it shows.
const (
	retryFirst = 5 * time.Second
	retryMost  = 5 * time.Minute
)

// userAgent and referer make a cover request look like the web player's.
// Apple's image CDN answers 403 to Go's default User-Agent for a size it has
// not rendered before, so without them some covers never load.
const (
	userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15"
	referer   = "https://music.apple.com/"
)

// slots is how many covers load at once. Past it, a cover waits in the
// queue: the one asked for last goes first, those one frame asked for
// within sameFrame of each other in the order asked, which is the screen's
// from the top; one not asked for in the window's last frame (lastFrame)
// leaves the queue, and one loading that the window no longer shows gives
// its slot to one waiting (pump). A frame slower than lastFrame takes the
// covers it asked for first as no longer shown: they lose a load or their
// place, and are asked for again the next frame.
const (
	slots           = 6
	signedNetCap    = 4
	revalidateSlots = 2
	sameFrame       = 4 * time.Millisecond
)

// A download gives up once no byte came for stallAfter, response headers
// included, and once it took downloadMost in all. Not a deadline on the
// whole picture: a private playlist's presigned picture, served from
// Apple's blobstore at its uploaded size and no other, takes 25 to 35 s on
// a slow link, more with others loading beside it. What a download that
// gave up had received stays, up to partsMost in all, and its next try asks
// for the rest (download).
const (
	stallAfter   = 15 * time.Second
	downloadMost = 5 * time.Minute
	partsMost    = 64 << 20
	pictureMost  = 16 << 20
)

// errStalled ends a download that received nothing for stallAfter.
var errStalled = errors.New("artwork download stalled")

// fallbackPx are the smaller sizes a cover is asked for when its size is
// refused: an Apple-generated playlist cover serves 512 pixels to nobody.
var fallbackPx = []int{256, 128}

// Cache holds decoded covers. Use Get on the UI thread.
type Cache struct {
	post func(func())
	http *http.Client
	// disk, when set, keeps fetched covers across launches on native OSes.
	// persist, when set, backs cross-session persistence on platforms without
	// direct filesystem caching (such as browser IndexedDB on js/wasm).
	disk       *diskCache
	persist    persistentStore
	staleAfter time.Duration
	revalSem   chan struct{}
	entries    map[coverKey]*entry
	uploads    uploads
	previews   previews
	refs       map[*ui.Bitmap]int
	// releasedSet tracks bitmaps whose CPU pixels were released via
	// ReleasePixelsWith without preventing GC, so an in-flight upload dedup
	// join cannot publish a pixel-released bitmap.
	releasedSet map[weak.Pointer[ui.Bitmap]]struct{}
	// queue are the covers waiting for a slot, in the order asked for;
	// running counts the ones loading (localRunning + netRunning);
	// signedNetRunning tracks active network slots occupied by signed covers
	// so slow blobstore uploads never starve public CDN covers. pumpQueued
	// says a pump waits for the end of the frame, and waiting that a loading
	// Get-only cover is to be no longer shown (pump). paused suspends new
	// fetches while the window is hidden without losing active holds.
	queue               []coverKey
	running             int
	localRunning        int
	netRunning          int
	signedNetRunning    int
	pumpQueued, waiting bool
	paused              bool
	// parts are the downloads that gave up, by the picture's key (keyOf),
	// partBytes what they hold; fetches running beside each other share
	// them under partMu.
	partMu    sync.Mutex
	parts     map[string]part
	partBytes int
	// raw retains recently fetched compressed cover bytes in RAM keyed by
	// normalized template key. Wallpapers and evicted tiles can reuse them
	// without hitting disk or re-downloading from the CDN.
	rawMu    sync.Mutex
	raw      map[string]rawCover
	rawIndex map[rawDigest][]*original
	rawHead  string
	rawTail  string
	rawBytes int
	// bytes is what the decoded covers of entries take, and keep its bound:
	// keepBytes but in tests. maxReleased caps unheld released ghost entries.
	bytes, keep int
	maxReleased int
	// lastGet is the last Get, in the window's last frame; sweepQueued
	// says a sweep waits for the end of the frame. stopIdleSweep cancels
	// the one-shot post-scroll sweep scheduled after holds release.
	lastGet       time.Time
	sweepQueued   bool
	swept         time.Time
	stopIdleSweep func()
	// now is time.Now and after wraps time.AfterFunc, overridable in tests.
	now   func() time.Time
	after func(time.Duration, func()) func()
}

// coverKey names a cover by its URL template's key (keyOf) and size: Get,
// which runs for each cover every frame, fills the URL only to fetch it.
type coverKey struct {
	template string
	px       int
}

type rawDigest struct {
	sum [sha256.Size]byte
	len int
}

type rawCover struct {
	*original
	px       int
	signed   bool
	fallback []int // larger buckets the CDN refused, scoped to this cache entry
	prev     string
	next     string
}

type original struct {
	data    []byte
	digest  rawDigest
	indexed bool
	refs    int // under rawMu, one per normalized template
}

type entry struct {
	// src is the URL template last asked for under the entry's key, which
	// a fetch reads (keyOf).
	src string
	img ui.ImageSource
	// A fixed URL has a single entry even if its signed query changes.
	// A browser can show a small rendition until a larger holder arrives.
	// holdWants counts active Hold callers per coverSizes bucket (key.px == 0);
	// getWant tracks the largest bucket asked for by Get in the active frame.
	want, loaded int
	holdWants    [len(coverSizes)]int32
	getWant      int
	// fit is the display size requested for this decode. A native upload
	// keeps its full pixels even when the first view only uses a thumbnail.
	fit int
	// sig notifies retained Hold subscribers when img changes, created
	// lazily on Hold so Get-only callers do not touch the reactive graph.
	sig *ui.Signal[ui.ImageSource]
	// holders counts mounted views currently retaining this entry via Hold.
	holders int
	// bytes is what img takes decoded.
	bytes int
	// used is LRU recency (updated by Get, Hold, and release). lastGet is
	// updated only by frame-polling Get so released holds immediately stop
	// counting as shown while keeping LRU recency for sweep.
	used    time.Time
	lastGet time.Time
	// loading is set while the cover waits in the queue or loads; running
	// while it loads, which cancel stops. runningLocal and runningSigned track
	// which concurrency lane the active load holds. revalidating tracks a
	// background stale-while-revalidate refresh that keeps img visible until
	// a new bitmap decodes cleanly. gen distinguishes in-flight fetches across
	// Pause/ReleaseDecoded/Resume cycles. pixelsReleased is set once the
	// offscreen bitmap dropped its CPU RGBA buffer via ReleasePixels while
	// keeping its compressed backing bytes and GPU texture.
	loading, running            bool
	runningLocal, runningSigned bool
	revalidating                bool
	pixelsReleased              bool
	gen                         uint64
	cancel                      context.CancelFunc
	revalCancel                 context.CancelFunc
	// failures counts the loads that failed in a row, the last at failedAt.
	// stopRetry cancels a pending retained-mode retry timer; retryGen guards
	// stale timer callbacks.
	failures  int
	failedAt  time.Time
	retryGen  uint64
	stopRetry func()
}

func (e *entry) ready() bool {
	return e.img != nil && e.loaded >= e.want
}

func (e *entry) maxHoldWant() int {
	for i := len(coverSizes) - 1; i >= 0; i-- {
		if e.holdWants[i] > 0 {
			return coverSizes[i]
		}
	}
	return 0
}

func (e *entry) setImage(img ui.ImageSource) {
	e.img = img
	if e.sig != nil {
		e.sig.Set(img)
	}
}

func (e *entry) clearRetry() {
	e.retryGen++
	if e.stopRetry != nil {
		e.stopRetry()
		e.stopRetry = nil
	}
}

func defaultAfter(d time.Duration, fn func()) func() {
	t := time.AfterFunc(d, fn)
	return func() { _ = t.Stop() }
}

// New returns a cache that hands decoded covers to the UI thread with post,
// which redraws.
func New(post func(func())) *Cache {
	// Covers come from Apple's CDN on the internet, so they go through the
	// system's proxy settings as a browser's requests would.
	return NewWith(post, netproxy.Transport())
}

// NewWith is New with covers fetched through rt, such as the demo's
// backend.
func NewWith(post func(func()), rt http.RoundTripper) *Cache {
	// No client timeout: download bounds each request (stallAfter).
	limit := keepBytes
	if runtime.GOOS == "js" {
		limit = keepBytesJS
	}
	return &Cache{
		post:        post,
		http:        &http.Client{Transport: rt},
		revalSem:    make(chan struct{}, revalidateSlots),
		entries:     map[coverKey]*entry{},
		keep:        limit,
		maxReleased: maxReleasedEntries,
		now:         time.Now,
		after:       defaultAfter,
	}
}

// SetAfter replaces the timer scheduler (default time.AfterFunc), for tests.
func (c *Cache) SetAfter(fn func(time.Duration, func()) func()) {
	if fn == nil {
		c.after = defaultAfter
		return
	}
	c.after = fn
}

// Key returns the deduplicated cache identity (normalized URL key and rounded
// pixel bucket) for template at px pixels. Presigned URLs with rotating
// signatures map to the same key; templates without {w} use bucket 0.
func Key(template string, px int) (string, int) {
	if template == "" {
		return "", 0
	}
	if strings.Contains(template, "{w}") {
		return keyOf(template), bucket(px)
	}
	return keyOf(template), 0
}

// ViewKey is the identity watched by a mounted cover. A resize or detail
// transition may need a larger decode of a single fixed URL. Watch its size
// bucket without treating a renewed signature as new artwork.
func ViewKey(template string, px int) (string, int) {
	k, b := Key(template, px)
	if k != "" && b == 0 {
		return k, bucket(px)
	}
	return k, b
}

// URL fills an artwork URL template, whose {w}x{h} and {f} placeholders the
// catalog leaves for the client, for a square of px pixels. A URL without
// placeholders, as a private playlist's, is returned as it is.
func URL(template string, px int) string {
	n := strconv.Itoa(px)
	return strings.NewReplacer("{w}", n, "{h}", n, "{f}", "jpg").Replace(template)
}

// Peek returns the already-decoded cover for template at px pixels, or nil
// when not decoded in RAM or when its CPU pixels were released by a sweep.
// It never starts a fetch or mutates cache state.
func (c *Cache) Peek(template string, px int) ui.ImageSource {
	k, b := Key(template, px)
	if k == "" {
		return nil
	}
	if e := c.entries[coverKey{k, b}]; e != nil && !e.pixelsReleased {
		return e.img
	}
	return nil
}

// Preview returns the largest already decoded version of the same artwork.
// A new detail view can keep a thumbnail on screen while it holds a larger
// size. Neither start a fetch nor sync-decode pixels released by a sweep.
func (c *Cache) Preview(template string) ui.ImageSource {
	if c == nil || template == "" {
		return nil
	}
	key, b := Key(template, 1)
	// Fixed URLs already share one entry at every size.
	if b == 0 {
		return nil
	}
	for i := len(coverSizes) - 1; i >= 0; i-- {
		if e := c.entries[coverKey{key, coverSizes[i]}]; e != nil && e.img != nil && !e.pixelsReleased {
			return e.img
		}
	}
	return nil
}

func (c *Cache) request(key coverKey, px int, now time.Time) *entry {
	e := c.entries[key]
	if e == nil {
		e = &entry{}
		c.entries[key] = e
		if img, loaded := c.previews.ready(key.template, px); img != nil && !c.isBitmapReleased(img) {
			e.img, e.bytes, e.loaded = img, decodedBytes(img), loaded
			c.retainCover(img)
			c.PeekBytes(key.template)
		}
	} else {
		// Offscreen entries whose CPU pixels were released (> shownLately) have
		// typically also been evicted from the GPU texture cache (240 frames),
		// and in diskless mode their raw bytes may have been evicted. Reload
		// asynchronously via both Get and Hold rather than exposing a pixel-less
		// bitmap or triggering a sync UI-thread Restore().
		if e.holders == 0 && e.pixelsReleased {
			c.forgetCover(e)
			e.img = nil
			e.bytes = 0
			e.loaded = 0
			e.want = 0
			e.getWant = 0
			e.pixelsReleased = false
			e.sig = nil
		}
		if runtime.GOOS == "js" && e.img != nil && e.holders == 0 && now.Sub(e.lastGet) > lastFrame {
			// Returning to a decoded tile bypasses both smaller caches. Keep
			// them in display order too, or the next eviction can leave this
			// page without even a thumbnail. Don't reorder on every Get frame.
			c.previews.get(key.template)
			c.PeekBytes(key.template)
		}
	}
	e.fit = px
	return e
}

// Hold retains the cover for template at px pixels for a mounted retained view,
// returning a per-entry Signal that receives the decoded ImageSource without a
// global UI redraw and an idempotent release function to call on unmount.
func (c *Cache) Hold(template string, px int) (*ui.Signal[ui.ImageSource], func()) {
	k, b := Key(template, px)
	if k == "" {
		return nil, nil
	}
	key := coverKey{k, b}
	now := c.now()
	e := c.request(key, px, now)
	e.holders++
	var wantIdx int
	if key.px == 0 {
		wantIdx = bucketIndex(px)
		e.holdWants[wantIdx]++
		c.recomputeWant(e)
	}
	srcChanged := e.src != "" && e.src != template
	if srcChanged && e.failures > 0 && !e.loading {
		e.failures = 0
		e.failedAt = time.Time{}
		e.clearRetry()
	}
	e.used, e.src, e.pixelsReleased = now, template, false
	if e.sig == nil {
		img := e.img
		// The mounted tile is usually sharper than its small eviction
		// preview. Keep those pixels through the flight into detail.
		if img == nil && runtime.GOOS == "js" && b > previewSide {
			img = c.Preview(template)
		}
		if img == nil {
			img = c.previews.get(k)
		}
		e.sig = ui.NewSignal(img)
	}
	sig := e.sig
	if !c.paused {
		c.ensureLoaded(key, e, now)
	}
	c.maybeScheduleSweep(now)

	released := false
	return sig, func() {
		if released {
			return
		}
		released = true
		if e.holders > 0 {
			e.holders--
		}
		if key.px == 0 {
			if e.holdWants[wantIdx] > 0 {
				e.holdWants[wantIdx]--
			}
			c.recomputeWant(e)
		}
		t := c.now()
		e.used = t
		if e.holders == 0 {
			// A pending request may have lent this view a thumbnail.
			if e.img == nil {
				e.sig = nil
			}
			e.clearRetry()
			if e.img == nil && e.failures == 0 && !e.loading && !c.shown(e) && c.entries[key] == e {
				delete(c.entries, key)
				return
			}
			if len(c.queue) > 0 && (e.running || e.loading) {
				c.schedulePump()
			}
			if e.img != nil && !e.pixelsReleased && !c.paused {
				c.scheduleIdleSweep(shownLately + idleSweepGrace)
			}
		}
		c.maybeScheduleSweep(t)
	}
}

// UpdateSource refreshes the live URL template for an existing cover entry
// without churning its Hold registration. If a previously expired presigned
// URL failed and is now in retry backoff, supplying a fresh signature clears
// the backoff and retries immediately.
func (c *Cache) UpdateSource(template string, px int) {
	if c == nil || template == "" {
		return
	}
	k, b := Key(template, px)
	if k == "" {
		return
	}
	key := coverKey{k, b}
	e := c.entries[key]
	if e == nil || e.src == template {
		return
	}
	e.src = template
	if e.failures > 0 && !e.loading && !c.paused && c.shown(e) {
		e.failures = 0
		e.failedAt = time.Time{}
		e.clearRetry()
		e.used = c.now()
		c.startOrQueue(key, e)
	}
}

// Revalidate refreshes a cached cover in the background while keeping its
// current decoded image visible on screen until the replacement finishes
// decoding. Network or decode failures leave the existing image intact.
func (c *Cache) Revalidate(template string, px int) {
	if c == nil || template == "" || c.paused {
		return
	}
	k, b := Key(template, px)
	if k == "" {
		return
	}
	key := coverKey{k, b}
	e := c.entries[key]
	if e == nil || e.img == nil || e.pixelsReleased || e.loading || e.revalidating {
		return
	}
	e.src = template
	want := c.wantFor(key, e)
	if want == 0 {
		want = bucket(px)
	}
	want = max(want, e.loaded)
	var prev cachedBlob
	if raw := c.cachedOriginal(template, want); len(raw) > 0 {
		prev.data = raw
	}
	c.startRevalidate(key, e, want, prev)
}

// Get returns the cover at template sized to px pixels, or nil while it
// loads or when it cannot be had; the view redraws once it arrives. Sizes
// round up to a few steps so one cover is not fetched at every size a
// layout passes through.
func (c *Cache) Get(template string, px int) ui.ImageSource {
	k, b := Key(template, px)
	if k == "" {
		return nil
	}
	key := coverKey{k, b}
	now := c.now()
	e := c.request(key, px, now)
	first := e.lastGet.IsZero()
	if key.px == 0 {
		if e.lastGet.IsZero() || now.Sub(e.lastGet) > lastFrame {
			e.getWant = bucket(px)
		} else {
			e.getWant = max(e.getWant, bucket(px))
		}
	}
	srcChanged := e.src != "" && e.src != template
	if srcChanged && e.failures > 0 && !e.loading {
		e.failures = 0
		e.failedAt = time.Time{}
		e.clearRetry()
	}
	e.used, e.lastGet, e.src, e.pixelsReleased, c.lastGet = now, now, template, false, now
	if key.px == 0 {
		c.recomputeWant(e)
	}
	if !c.paused {
		c.ensureLoaded(key, e, now)
	}
	// Polling a large visible set on every frame must not itself trigger
	// another frame. Recheck the budget when a cover joins it.
	if first || now.Sub(c.swept) > sweepEvery {
		c.maybeScheduleSweep(now)
	}
	if e.img == nil {
		return c.previews.get(k)
	}
	return e.img
}

func (c *Cache) ensureLoaded(key coverKey, e *entry, now time.Time) {
	if e.ready() || e.loading {
		return
	}
	if e.failures == 0 || now.Sub(e.failedAt) >= retryWait(e.failures) {
		c.startOrQueue(key, e)
		return
	}
	if e.holders > 0 && e.stopRetry == nil {
		c.scheduleRetry(key, e, retryWait(e.failures)-now.Sub(e.failedAt))
	}
}

func (c *Cache) wantFor(key coverKey, e *entry) int {
	if key.px > 0 {
		return key.px
	}
	c.recomputeWant(e)
	return e.want
}

func (c *Cache) isLocallyCached(key coverKey, e *entry) bool {
	if e == nil || e.src == "" {
		return false
	}
	want := c.wantFor(key, e)
	if c.hasCachedOriginal(e.src, want) {
		return true
	}
	return c.diskHas(keyOf(URL(e.src, want)))
}

func (c *Cache) hasQueuedNonSigned() bool {
	for _, k := range c.queue {
		e := c.entries[k]
		if e != nil && !c.isLocallyCached(k, e) && !isSignedURL(e.src) {
			return true
		}
	}
	return false
}

func (c *Cache) startOrQueue(key coverKey, e *entry) {
	if c.paused || e.ready() || e.loading {
		return
	}
	e.clearRetry()
	e.loading = true
	if c.isLocallyCached(key, e) {
		if c.localRunning < slots {
			c.start(key, e, true)
			return
		}
	} else {
		signed := isSignedURL(e.src)
		if c.netRunning < slots && (!signed || c.signedNetRunning < signedNetCap || !c.hasQueuedNonSigned()) {
			c.start(key, e, false)
			return
		}
	}
	c.queue = append(c.queue, key)
	c.schedulePump()
}

func (c *Cache) schedulePump() {
	if c.pumpQueued || c.paused {
		return
	}
	c.pumpQueued = true
	c.post(c.pump)
}

func (c *Cache) scheduleRetry(key coverKey, e *entry, d time.Duration) {
	e.clearRetry()
	rgen := e.retryGen
	e.stopRetry = c.after(d, func() {
		c.post(func() {
			if c.entries[key] != e || e.retryGen != rgen {
				return
			}
			e.stopRetry = nil
			if c.paused || e.holders == 0 || e.ready() || e.loading {
				return
			}
			e.used = c.now()
			c.startOrQueue(key, e)
		})
	})
}

func (c *Cache) cancelIdleSweep() {
	if c.stopIdleSweep != nil {
		c.stopIdleSweep()
		c.stopIdleSweep = nil
	}
}

// scheduleIdleSweep arms a single one-shot timer to reclaim offscreen RGBA
// buffers once scrolling settles and shownLately elapses, instead of waiting
// for sweepEvery (60s) plus a subsequent interaction.
func (c *Cache) scheduleIdleSweep(d time.Duration) {
	if c.paused || c.post == nil || c.stopIdleSweep != nil {
		return
	}
	if d < idleSweepGrace {
		d = idleSweepGrace
	}
	c.stopIdleSweep = c.after(d, func() {
		c.post(func() {
			c.stopIdleSweep = nil
			if c.paused {
				return
			}
			c.sweep(c.now())
		})
	})
}

func (c *Cache) maybeScheduleSweep(now time.Time) {
	if c.swept.IsZero() {
		c.swept = now
	}
	// Reusing a live bitmap bypasses fetch's budget check. Coalesce those
	// hits, and trim again when a held set larger than the budget unmounts.
	if (c.bytes > c.keep || now.Sub(c.swept) > sweepEvery) && !c.sweepQueued {
		c.sweepQueued = true
		c.post(func() {
			c.sweepQueued = false
			c.sweep(c.now())
		})
	}
}

// retryWait is how long a cover waits after its nth failure in a row.
func retryWait(n int) time.Duration {
	return min(retryFirst<<min(n-1, 10), retryMost)
}

var coverSizes = [...]int{64, 128, 256, 384, 512, 768, 1200}

func bucketIndex(px int) int {
	for i, b := range coverSizes {
		if px <= b {
			return i
		}
	}
	return len(coverSizes) - 1
}

func bucket(px int) int {
	return coverSizes[bucketIndex(px)]
}

func (c *Cache) getShown(e *entry) bool {
	return !e.lastGet.IsZero() && !e.lastGet.Before(c.lastGet.Add(-lastFrame))
}

func (c *Cache) recomputeWant(e *entry) {
	w := e.maxHoldWant()
	if c.getShown(e) {
		w = max(w, e.getWant)
	}
	e.want = w
}

// shown reports whether e is currently retained via Hold or was asked for by
// the window's last Get frame.
func (c *Cache) shown(e *entry) bool {
	return e.holders > 0 || c.getShown(e)
}

// coverLoad snapshots the preview and UI clock on the UI thread. A worker
// decoding the same original can skip a second canvas readback without touching
// the LRU or racing with test clocks.
type coverLoad struct {
	*Cache
	fit       int
	thumb     *ui.Bitmap
	startedAt time.Time
}

func (c coverLoad) currentTime() time.Time {
	if !c.startedAt.IsZero() {
		return c.startedAt
	}
	return time.Now()
}

// start loads the cover of e in either the fast local-cache lane or the
// network lane.
func (c *Cache) start(key coverKey, e *entry, local bool) {
	ctx, cancel := context.WithCancel(context.Background())
	signed := !local && isSignedURL(e.src)
	if local {
		c.localRunning++
	} else {
		c.netRunning++
		if signed {
			c.signedNetRunning++
		}
	}
	c.running = c.localRunning + c.netRunning
	e.gen++
	gen := e.gen
	e.running, e.runningLocal, e.runningSigned, e.cancel = true, local, signed, cancel
	if key.px == 0 {
		c.recomputeWant(e)
	}
	load := coverLoad{Cache: c, fit: e.fit, thumb: c.previews.reusable(key.template), startedAt: c.now()}
	go load.fetch(ctx, cancel, key, e, e.src, gen, max(key.px, e.want), local, signed)
}

// pump runs after covers are queued or released: unshown covers leave the
// queue, and each loading cover no longer shown, the one shown longest ago
// first, gives its slot to one that is, as long as one waits. For frame-polled
// Get covers (holders == 0), a loading cover becomes unshown lastFrame after
// its last Get and pump looks again then.
func (c *Cache) pump() {
	c.pumpQueued = false
	if c.paused {
		return
	}
	c.dropUnshown()
	var stale []*entry
	for _, e := range c.entries {
		if e.running && e.cancel != nil && !c.shown(e) {
			stale = append(stale, e)
		}
	}
	slices.SortFunc(stale, func(a, b *entry) int { return a.used.Compare(b.used) })
	for _, e := range stale[:min(len(stale), len(c.queue))] {
		e.cancel()
		// Its slot frees as its fetch returns (fetch).
		e.cancel = nil
	}
	if len(c.queue) == 0 || c.waiting {
		return
	}
	var last, soonest time.Time
	for _, k := range c.queue {
		if u := c.entries[k].used; u.After(last) {
			last = u
		}
	}
	for _, e := range c.entries {
		if e.holders == 0 && e.running && e.cancel != nil && !e.lastGet.IsZero() && e.lastGet.Before(last.Add(-sameFrame)) && (soonest.IsZero() || e.lastGet.Before(soonest)) {
			soonest = e.lastGet
		}
	}
	if !soonest.IsZero() {
		c.waiting = true
		c.after(max(soonest.Add(lastFrame).Sub(c.lastGet), 0)+time.Millisecond, func() {
			c.post(func() {
				c.waiting = false
				c.pump()
			})
		})
	}
}

// dropUnshown takes out of the queue the covers no longer retained or asked
// for; a view showing one again asks for it again.
func (c *Cache) dropUnshown() {
	c.queue = slices.DeleteFunc(c.queue, func(k coverKey) bool {
		e := c.entries[k]
		if e == nil || !e.loading || e.running {
			return true
		}
		if k.px == 0 {
			c.recomputeWant(e)
			if e.ready() {
				e.loading = false
				return true
			}
		}
		if !c.shown(e) {
			e.loading = false
			if e.img == nil && e.failures == 0 && e.holders == 0 {
				e.clearRetry()
				delete(c.entries, k)
			}
			return true
		}
		return false
	})
}

// next starts queued covers while lane slots are free: locally cached covers
// launch first on the local lane so slow remote downloads never stall local
// hits; network fetches run latest-frame-first while reserving capacity for
// public CDN covers when slow signed downloads are queued alongside them.
func (c *Cache) next() {
	if c.paused {
		return
	}
	c.dropUnshown()
	// Fast local-cache lane: never blocked behind slow remote fetches.
	for c.localRunning < slots && len(c.queue) > 0 {
		var last time.Time
		found := false
		for _, k := range c.queue {
			e := c.entries[k]
			if !c.isLocallyCached(k, e) {
				continue
			}
			if !found || e.used.After(last) {
				last = e.used
				found = true
			}
		}
		if !found {
			break
		}
		i := slices.IndexFunc(c.queue, func(k coverKey) bool {
			e := c.entries[k]
			return c.isLocallyCached(k, e) && !e.used.Before(last.Add(-sameFrame))
		})
		k := c.queue[i]
		c.queue = slices.Delete(c.queue, i, i+1)
		c.start(k, c.entries[k], true)
	}
	// Network lane.
	for c.netRunning < slots && len(c.queue) > 0 {
		var last time.Time
		hasNet := false
		hasNonSigned := false
		for _, k := range c.queue {
			e := c.entries[k]
			if c.isLocallyCached(k, e) {
				continue
			}
			if !hasNet || e.used.After(last) {
				last = e.used
				hasNet = true
			}
			if !isSignedURL(e.src) {
				hasNonSigned = true
			}
		}
		if !hasNet {
			break
		}
		preferNonSigned := c.signedNetRunning >= signedNetCap && hasNonSigned
		i := -1
		if preferNonSigned {
			var lastUnsigned time.Time
			foundUnsigned := false
			for _, k := range c.queue {
				e := c.entries[k]
				if c.isLocallyCached(k, e) || isSignedURL(e.src) {
					continue
				}
				if !foundUnsigned || e.used.After(lastUnsigned) {
					lastUnsigned = e.used
					foundUnsigned = true
				}
			}
			i = slices.IndexFunc(c.queue, func(k coverKey) bool {
				e := c.entries[k]
				return !c.isLocallyCached(k, e) && !isSignedURL(e.src) && !e.used.Before(lastUnsigned.Add(-sameFrame))
			})
		} else {
			i = slices.IndexFunc(c.queue, func(k coverKey) bool {
				e := c.entries[k]
				return !c.isLocallyCached(k, e) && !e.used.Before(last.Add(-sameFrame))
			})
		}
		if i < 0 {
			break
		}
		k := c.queue[i]
		c.queue = slices.Delete(c.queue, i, i+1)
		c.start(k, c.entries[k], false)
	}
}

func (c coverLoad) fetch(ctx context.Context, cancel context.CancelFunc, key coverKey, origin *entry, template string, gen uint64, want int, local, signed bool) {
	url := URL(template, want)
	pic, status, err := c.loadSized(ctx, template, want)
	cancel()
	c.post(func() {
		if local {
			c.localRunning--
		} else {
			c.netRunning--
			if signed {
				c.signedNetRunning--
			}
		}
		c.running = c.localRunning + c.netRunning
		defer c.next()
		e := c.entries[key]
		if e == nil || e != origin || e.gen != gen {
			return
		}
		e.loading, e.running, e.runningLocal, e.runningSigned, e.cancel = false, false, false, false, nil
		if errors.Is(err, context.Canceled) {
			// If a retained view is still holding this cover and the cache is
			// active, re-enqueue immediately rather than waiting for a frame Get.
			if e.holders > 0 && !c.paused && !e.ready() {
				e.loading = true
				c.queue = append(c.queue, key)
			} else if e.holders == 0 && e.img == nil && e.failures == 0 {
				e.clearRetry()
				delete(c.entries, key)
			}
			return
		}
		if err != nil {
			e.failures++
			e.failedAt = c.now()
			if e.failures == 1 {
				slog.Warn("artwork fetch failed", "url", url, "status", status, "err", err)
			} else {
				slog.Debug("artwork fetch failed again", "url", url, "status", status, "failures", e.failures, "err", err)
			}
			if e.holders > 0 {
				if !c.paused {
					c.scheduleRetry(key, e, retryWait(e.failures))
				}
			} else {
				// Legacy Get caller: wake the UI thread when retry is due.
				c.after(retryWait(e.failures), func() { c.post(func() {}) })
			}
			return
		}
		// Guard against an in-flight upload dedup join racing with ReleasePixelsWith
		// on the UI thread: never publish a bitmap whose pixels were released.
		if bm, ok := pic.img.(*ui.Bitmap); ok && c.isBitmapReleased(bm) {
			if c.shown(e) && !c.paused && !e.ready() {
				e.loading = true
				c.queue = append(c.queue, key)
			} else if e.holders == 0 && e.img == nil && e.failures == 0 {
				e.clearRetry()
				delete(c.entries, key)
			}
			return
		}
		if e.img != nil {
			c.forgetCover(e)
		}
		loaded := want
		if key.px == 0 && pic.full {
			loaded = max(want, maxSide)
		}
		e.failures, e.bytes, e.pixelsReleased, e.loaded = 0, decodedBytes(pic.img), false, loaded
		if pic.thumb != nil && !c.isBitmapReleased(pic.thumb) {
			c.previews.putSigned(key.template, pic.thumb, isSignedURL(template))
		}
		e.setImage(pic.img)
		c.retainCover(pic.img)
		now := c.now()
		// A larger view can have joined the same upload during decode.
		if key.px == 0 {
			c.recomputeWant(e)
		}
		if !e.ready() && c.shown(e) {
			c.ensureLoaded(key, e, now)
		} else if pic.revalidate != nil && !e.revalidating && !c.paused && c.shown(e) {
			c.startRevalidate(key, e, want, *pic.revalidate)
		}
		if e.holders == 0 && !c.shown(e) && !c.paused {
			c.scheduleIdleSweep(shownLately + idleSweepGrace)
		}
		if c.bytes > c.keep {
			c.sweep(now)
		} else {
			c.maybeScheduleSweep(now)
		}
	})
}

// startRevalidate fetches a fresh copy of a stale cached cover off the UI
// thread while leaving e.img displayed without any blank gap. The on-screen
// bitmap and persistent cache are swapped atomically only after a newer valid
// image finishes decoding.
func (c *Cache) startRevalidate(key coverKey, e *entry, want int, prev cachedBlob) {
	if c.paused || e == nil || e.revalidating || e.src == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.revalidating = true
	e.revalCancel = cancel
	gen := e.gen
	template := e.src
	startedAt := c.now()
	load := coverLoad{Cache: c, fit: e.fit, startedAt: startedAt}
	go func() {
		defer cancel()
		clearReval := func() {
			c.post(func() {
				if c.entries[key] == e && e.gen == gen {
					e.revalidating = false
					e.revalCancel = nil
				}
			})
		}
		if c.revalSem != nil {
			select {
			case c.revalSem <- struct{}{}:
				defer func() { <-c.revalSem }()
			case <-ctx.Done():
				clearReval()
				return
			}
		}
		u := URL(template, want)
		res, err := c.downloadWithMeta(ctx, u, prev.etag, prev.lastModified)
		if err != nil {
			clearReval()
			return
		}
		diskKey := keyOf(u)
		if res.notModified || strongETagMatch(res.etag, prev.etag) || (len(prev.data) > 0 && bytes.Equal(res.data, prev.data)) {
			c.diskRefreshMeta(diskKey, cachedBlob{
				etag:         res.etag,
				lastModified: res.lastModified,
				storedAt:     startedAt,
				expiresAt:    parseResponseExpiry(u, res.header, startedAt),
			})
			clearReval()
			return
		}
		pic, err := load.decodeCover(ctx, u, res.data, want)
		if err != nil || ctx.Err() != nil {
			clearReval()
			return
		}
		stored := res.data
		if c.hasDisk() && len(stored) > persistCompactThreshold {
			stored = compactForCache(ctx, stored)
		}
		c.diskPut(diskKey, cachedBlob{
			data:         stored,
			etag:         res.etag,
			lastModified: res.lastModified,
			storedAt:     startedAt,
			expiresAt:    parseResponseExpiry(u, res.header, startedAt),
		}, isSignedURL(u))
		c.putRawMode(template, want, stored, true)
		c.post(func() {
			if c.entries[key] != e || e.gen != gen {
				return
			}
			e.revalidating = false
			e.revalCancel = nil
			if e.pixelsReleased || e.img == nil {
				return
			}
			if bm, ok := pic.img.(*ui.Bitmap); ok && c.isBitmapReleased(bm) {
				return
			}
			c.forgetCover(e)
			loaded := want
			if key.px == 0 && pic.full {
				loaded = max(want, maxSide)
			}
			e.bytes, e.loaded = decodedBytes(pic.img), max(e.loaded, loaded)
			if pic.thumb != nil && !c.isBitmapReleased(pic.thumb) {
				c.previews.putSigned(key.template, pic.thumb, isSignedURL(template))
			}
			e.setImage(pic.img)
			c.retainCover(pic.img)
			if c.bytes > c.keep {
				c.sweep(c.now())
			}
		})
	}()
}

// PeekBytes returns already-fetched compressed cover bytes in RAM for template
// (at any previously loaded size bucket) without touching disk or the network.
// Safe to call from any goroutine or the UI thread.
func (c *Cache) PeekBytes(template string) ([]byte, bool) {
	if c == nil || template == "" {
		return nil, false
	}
	k, _ := Key(template, 256)
	if k == "" {
		return nil, false
	}
	c.rawMu.Lock()
	rc, ok := c.raw[k]
	if ok {
		c.touchRawOrderLocked(k)
	}
	c.rawMu.Unlock()
	if !ok || len(rc.data) == 0 {
		return nil, false
	}
	return rc.data, true
}

const rawMaxEntries = 512

func rawLimits() (budget, largest int) {
	if runtime.GOOS == "js" {
		// No artwork directory in the browser. Keep room for large
		// uploaded JPEGs alongside the much smaller catalog covers.
		return 24 << 20, 2 << 20
	}
	return rawKeepBytes, rawMaxBytes
}

func (c *Cache) appendRawOrderLocked(key string, r *rawCover) {
	r.prev = c.rawTail
	r.next = ""
	if c.rawTail != "" {
		tail := c.raw[c.rawTail]
		tail.next = key
		c.raw[c.rawTail] = tail
	} else {
		c.rawHead = key
	}
	c.rawTail = key
}

func (c *Cache) unlinkRawOrderLocked(key string, r rawCover) {
	if r.prev != "" {
		p := c.raw[r.prev]
		p.next = r.next
		c.raw[r.prev] = p
	} else {
		c.rawHead = r.next
	}
	if r.next != "" {
		n := c.raw[r.next]
		n.prev = r.prev
		c.raw[r.next] = n
	} else {
		c.rawTail = r.prev
	}
}

func (c *Cache) touchRawOrderLocked(key string) {
	if c.rawTail == key {
		return
	}
	r := c.raw[key]
	c.unlinkRawOrderLocked(key, r)
	c.appendRawOrderLocked(key, &r)
	c.raw[key] = r
}

func (c *Cache) dropRaw(key string) {
	r, ok := c.raw[key]
	if !ok {
		return
	}
	c.unlinkRawOrderLocked(key, r)
	delete(c.raw, key)
	r.refs--
	if r.refs == 0 {
		c.rawBytes -= cap(r.data)
		if r.indexed {
			bucket := c.rawIndex[r.digest]
			if idx := slices.Index(bucket, r.original); idx >= 0 {
				bucket = slices.Delete(bucket, idx, idx+1)
				if len(bucket) == 0 {
					delete(c.rawIndex, r.digest)
				} else {
					c.rawIndex[r.digest] = bucket
				}
			}
		}
	}
}

func (c *Cache) withStore(s persistentStore) *Cache {
	c.persist = s
	return c
}

func (c *Cache) hasDisk() bool {
	return c != nil && (c.disk != nil || c.persist != nil)
}

func (c *Cache) diskHas(key string) bool {
	if c == nil || key == "" {
		return false
	}
	if c.disk != nil && c.disk.has(key) {
		return true
	}
	return c.persist != nil && c.persist.has(key)
}

func (c *Cache) diskGet(ctx context.Context, key string) (cachedBlob, bool) {
	if c == nil || key == "" {
		return cachedBlob{}, false
	}
	if c.disk != nil {
		if b, ok := c.disk.getBlob(key); ok {
			return b, true
		}
	}
	if c.persist != nil {
		if b, ok := c.persist.get(ctx, key); ok {
			return b, true
		}
	}
	return cachedBlob{}, false
}

func (c *Cache) diskPut(key string, blob cachedBlob, signed bool) {
	if c == nil || key == "" || len(blob.data) == 0 {
		return
	}
	if c.disk != nil {
		c.disk.put(key, blob.data)
	}
	if c.persist != nil {
		c.persist.put(key, blob, signed)
	}
}

func (c *Cache) diskRefreshMeta(key string, blob cachedBlob) {
	if c == nil || key == "" {
		return
	}
	if c.disk != nil {
		c.disk.touch(key)
	}
	if c.persist != nil {
		c.persist.refreshMeta(key, blob)
	}
}

func (c *Cache) putRaw(template string, px int, data []byte) {
	c.putRawMode(template, px, data, false)
}

func (c *Cache) putRawMode(template string, px int, data []byte, replace bool) {
	budget, largest := rawLimits()
	if c == nil || template == "" || len(data) == 0 || len(data) > largest {
		return
	}
	k, size := Key(template, px)
	// A single uploaded picture can have a signed URL for each song.
	// Hash outside rawMu and confirm exact body equality only on digest hits.
	var digest rawDigest
	indexed := k != template
	if indexed {
		if !replace {
			c.rawMu.Lock()
			if prev, ok := c.raw[k]; ok && prev.px >= size {
				c.touchRawOrderLocked(k)
				c.rawMu.Unlock()
				return
			}
			c.rawMu.Unlock()
		}
		digest = rawDigest{sum: sha256.Sum256(data), len: len(data)}
	}
	c.rawMu.Lock()
	defer c.rawMu.Unlock()
	if c.raw == nil {
		c.raw = map[string]rawCover{}
	}
	prev, ok := c.raw[k]
	if ok {
		if !replace && prev.px >= size {
			c.touchRawOrderLocked(k)
			return
		}
		c.dropRaw(k)
	}
	var src *original
	if indexed {
		for _, cand := range c.rawIndex[digest] {
			if bytes.Equal(cand.data, data) {
				src = cand
				break
			}
		}
	}
	if src == nil {
		src = &original{data: data, digest: digest, indexed: indexed}
		c.rawBytes += cap(data)
		if indexed {
			if c.rawIndex == nil {
				c.rawIndex = map[rawDigest][]*original{}
			}
			c.rawIndex[digest] = append(c.rawIndex[digest], src)
		}
	}
	src.refs++
	rc := rawCover{original: src, px: size, signed: isSignedURL(template), fallback: prev.fallback}
	c.appendRawOrderLocked(k, &rc)
	c.raw[k] = rc
	for c.rawBytes > budget || len(c.raw) > rawMaxEntries {
		c.dropRaw(c.rawHead)
	}
}

// The disk cache aliases a refused URL to a successful smaller response.
// Keep the same association in RAM, without mislabelling the original's
// resolution or suppressing an untried size.
func (c *Cache) rememberFallback(template string, want, served int) {
	k := keyOf(template)
	c.rawMu.Lock()
	defer c.rawMu.Unlock()
	if r, ok := c.raw[k]; ok && r.px >= served && r.px < want && !slices.Contains(r.fallback, want) {
		r.fallback = append(r.fallback, want)
		c.raw[k] = r
	}
}

// FetchBytes returns raw encoded image bytes for template at px pixels,
// checking the in-memory raw cache first, then the persistent cache, and
// falling back to c.download through the cache's HTTP transport. Safe to call
// from background goroutines.
func (c *Cache) FetchBytes(ctx context.Context, template string, px int) ([]byte, error) {
	if c == nil || template == "" {
		return nil, fmt.Errorf("artwork: empty template")
	}
	if data, ok := c.PeekBytes(template); ok {
		return data, nil
	}
	want := bucket(px)
	u := URL(template, want)
	if blob, ok := c.diskGet(ctx, keyOf(u)); ok && len(blob.data) > 0 {
		c.putRaw(template, want, blob.data)
		return blob.data, nil
	}
	if strings.Contains(template, "{w}") {
		for _, alt := range []int{256, 384, 512, 128, 768, 1200, 64} {
			if blob, ok := c.diskGet(ctx, keyOf(URL(template, alt))); ok && len(blob.data) > 0 {
				c.putRaw(template, alt, blob.data)
				return blob.data, nil
			}
		}
	}
	res, err := c.downloadWithMeta(ctx, u, "", "")
	if err != nil {
		if refused(res.status) && strings.Contains(template, "{w}") {
			for _, alt := range fallbackPx {
				if alt >= want {
					continue
				}
				if altRes, ferr := c.downloadWithMeta(ctx, URL(template, alt), "", ""); ferr == nil && len(altRes.data) > 0 {
					now := time.Now()
					c.diskPut(keyOf(u), cachedBlob{
						data:         altRes.data,
						etag:         altRes.etag,
						lastModified: altRes.lastModified,
						storedAt:     now,
						expiresAt:    parseResponseExpiry(u, altRes.header, now),
					}, isSignedURL(u))
					c.putRaw(template, alt, altRes.data)
					c.rememberFallback(template, want, alt)
					return altRes.data, nil
				}
			}
		}
		return nil, err
	}
	stored := res.data
	if c.hasDisk() && len(stored) > persistCompactThreshold {
		stored = compactForCache(ctx, stored)
	}
	now := time.Now()
	c.diskPut(keyOf(u), cachedBlob{
		data:         stored,
		etag:         res.etag,
		lastModified: res.lastModified,
		storedAt:     now,
		expiresAt:    parseResponseExpiry(u, res.header, now),
	}, isSignedURL(u))
	c.putRaw(template, want, stored)
	return stored, nil
}

// loadSized loads the cover at its size, or, when the CDN refuses that size,
// at the next smaller one that it serves.
func (c coverLoad) loadSized(ctx context.Context, template string, want int) (picture, int, error) {
	pic, status, err := c.load(ctx, template, want, URL(template, want))
	if err == nil || !refused(status) || !strings.Contains(template, "{w}") {
		return pic, status, err
	}
	for _, px := range fallbackPx {
		if px >= want {
			continue
		}
		if smaller, _, ferr := c.load(ctx, template, px, URL(template, px)); ferr == nil {
			c.rememberFallback(template, want, px)
			// The persistent cache keeps it under the refused size's URL too, so
			// a later load of that size finds it without asking the CDN again.
			if blob, ok := c.diskGet(ctx, keyOf(URL(template, px))); ok {
				c.diskPut(keyOf(URL(template, want)), blob, isSignedURL(template))
			}
			return smaller, http.StatusOK, nil
		}
	}
	return pic, status, err
}

// refused reports a status that another size of the same cover may not get.
func refused(status int) bool { return status == http.StatusForbidden || status == http.StatusNotFound }

// cachedOriginal returns a suitable response or a known fallback for
// this bucket. At a fixed URL every size comes from the same bytes.
func (c *Cache) cachedOriginal(template string, px int) []byte {
	k, b := Key(template, px)
	c.rawMu.Lock()
	defer c.rawMu.Unlock()
	r, ok := c.raw[k]
	if ok && (b == 0 || r.px == b || runtime.GOOS == "js" && r.px >= b || slices.Contains(r.fallback, b)) {
		c.touchRawOrderLocked(k)
		return r.data
	}
	return nil
}

// load tries the encoded bytes already in this session before opening
// the persistent cache or a new HTTP request. Invalid cached bytes fall through.
func (c coverLoad) load(ctx context.Context, template string, px int, url string) (picture, int, error) {
	if data := c.cachedOriginal(template, px); data != nil {
		if pic, err := c.decodeCover(ctx, url, data, px); err == nil {
			return pic, http.StatusOK, nil
		}
		if err := ctx.Err(); err != nil {
			return picture{}, 0, err
		}
		// FetchBytes can cache a response before its first decode.
		// Drop only that body: another request may have replaced it.
		k := keyOf(template)
		c.rawMu.Lock()
		if cur, ok := c.raw[k]; ok && &cur.data[0] == &data[0] {
			c.dropRaw(k)
		}
		c.rawMu.Unlock()
	}
	// A newly fetched body can differ from the one behind the old preview.
	c.thumb = nil
	if blob, ok := c.diskGet(ctx, keyOf(url)); ok && len(blob.data) > 0 {
		if pic, err := c.decodeCover(ctx, url, blob.data, px); err == nil {
			c.putRaw(template, px, blob.data)
			now := c.currentTime()
			stale := blob.stale ||
				(!blob.expiresAt.IsZero() && !now.Before(blob.expiresAt)) ||
				(c.staleAfter > 0 && !blob.storedAt.IsZero() && now.Sub(blob.storedAt) >= c.staleAfter)
			if stale {
				reval := blob
				pic.revalidate = &reval
			}
			return pic, http.StatusOK, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return picture{}, 0, err
	}
	res, err := c.downloadWithMeta(ctx, url, "", "")
	if err != nil {
		return picture{}, res.status, err
	}
	if err := ctx.Err(); err != nil {
		return picture{}, res.status, err
	}
	pic, err := c.decodeCover(ctx, url, res.data, px)
	if err != nil {
		return picture{}, res.status, err
	}
	stored := res.data
	if c.hasDisk() && len(stored) > persistCompactThreshold {
		stored = compactForCache(ctx, stored)
	}
	now := c.currentTime()
	c.diskPut(keyOf(url), cachedBlob{
		data:         stored,
		etag:         res.etag,
		lastModified: res.lastModified,
		storedAt:     now,
		expiresAt:    parseResponseExpiry(url, res.header, now),
	}, isSignedURL(url))
	c.putRaw(template, px, stored)
	return pic, res.status, nil
}

type picture struct {
	img   ui.ImageSource
	thumb *ui.Bitmap
	// full is true when the decoded bitmap already matches the original's
	// natural dimensions (not shrunk to a smaller requested bucket).
	full bool
	// revalidate, when non-nil, schedules a background stale-while-revalidate
	// fetch after img is displayed, swapping only once a new image decodes.
	revalidate *cachedBlob
}

// decodeAndFitGo decodes a cover once, bounding raster output to limit pixels
// (capped at maxSide). Non-EXIF oversized JPEGs scale directly from YCbCr into
// a target-sized RGBA bitmap with no intermediate full-res RGBA copy and no
// redundant JPEG re-encode/re-decode pass.
func decodeAndFitGo(data []byte, limit int) (ui.ImageSource, bool, error) {
	if limit <= 0 || limit > maxSide {
		limit = maxSide
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	w, h := cfg.Width, cfg.Height
	if err != nil {
		// Could be an SVG or unrecognized format.
		img, derr := ui.DecodeImage(data)
		return img, true, derr
	}
	if max(w, h) <= limit {
		// DecodeBitmapScaled keeps upright EXIF orientation without pinning
		// the compressed bytes slice inside Bitmap.remake.
		if img, derr := ui.DecodeBitmapScaled(data, limit); derr == nil {
			return img, true, nil
		}
		img, derr := ui.DecodeImage(data)
		return img, true, derr
	}
	if format != "jpeg" || bytes.Contains(data, []byte("Exif\x00\x00")) {
		// Let MyGo handle streaming PNG shrink, EXIF orientation, and alpha.
		img, derr := ui.DecodeBitmapScaled(data, limit)
		if derr != nil {
			return nil, false, derr
		}
		return img, false, nil
	}
	src, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, false, err
	}
	f := float64(limit) / float64(max(w, h))
	dst := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(w)*f)), max(1, int(float64(h)*f))))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	return ui.NewBitmap(dst), false, nil
}

func decodeRestoredImage(data []byte, w, h int) (image.Image, error) {
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if format == "jpeg" {
		if o := jpegExifOrientation(data); o > 1 {
			img = orientImageRGBA(img, o)
		}
	}
	b := img.Bounds()
	if b.Dx() == w && b.Dy() == h {
		return img, nil
	}
	if b.Dx() >= w && b.Dy() >= h {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
		return dst, nil
	}
	return img, nil
}

func jpegExifOrientation(jpg []byte) int {
	if len(jpg) < 4 || jpg[0] != 0xff || jpg[1] != 0xd8 {
		return 0
	}
	for i := 2; i+4 <= len(jpg); {
		if jpg[i] != 0xff {
			return 0
		}
		marker, size := jpg[i+1], int(binary.BigEndian.Uint16(jpg[i+2:]))
		if marker == 0xda || size < 2 || i+2+size > len(jpg) {
			return 0
		}
		seg := jpg[i+4 : i+2+size]
		if marker == 0xe1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			t := seg[6:]
			var bo binary.ByteOrder
			switch string(t[:2]) {
			case "II":
				bo = binary.LittleEndian
			case "MM":
				bo = binary.BigEndian
			default:
				return 0
			}
			ifd := int(bo.Uint32(t[4:]))
			if ifd < 8 || ifd+2 > len(t) {
				return 0
			}
			n := int(bo.Uint16(t[ifd:]))
			for e := ifd + 2; e+12 <= len(t) && n > 0; e, n = e+12, n-1 {
				if bo.Uint16(t[e:]) == 0x0112 && bo.Uint16(t[e+2:]) == 3 {
					if o := int(bo.Uint16(t[e+8:])); o >= 1 && o <= 8 {
						return o
					}
					return 0
				}
			}
			return 0
		}
		i += 2 + size
	}
	return 0
}

func orientImageRGBA(img image.Image, o int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	src, ok := img.(*image.RGBA)
	if !ok || b.Min != (image.Point{}) || src.Stride != 4*w {
		src = image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(src, src.Bounds(), img, b.Min, draw.Src)
	}
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			var sx, sy int
			switch o {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			default:
				sx, sy = x, y
			}
			copy(out.Pix[4*(y*dw+x):4*(y*dw+x)+4], src.Pix[4*(sy*w+sx):4*(sy*w+sx)+4])
		}
	}
	return out
}

var downloadBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 32<<10)
		return &b
	},
}

// part is what a download that gave up had received of a picture, and the
// validator (ETag or Last-Modified) it came with, which the rest must match.
type part struct {
	data      []byte
	validator string
}

func (c *Cache) takePart(key string) part {
	c.partMu.Lock()
	defer c.partMu.Unlock()
	p := c.parts[key]
	delete(c.parts, key)
	c.partBytes -= len(p.data)
	return p
}

func (c *Cache) keepPart(key string, p part) {
	if len(p.data) == 0 || len(p.data) > partsMost {
		return
	}
	c.partMu.Lock()
	defer c.partMu.Unlock()
	if c.parts == nil || c.partBytes+len(p.data) > partsMost {
		// The ones kept are dropped, not trimmed: past the bound a slow
		// link is the least of the trouble.
		c.parts, c.partBytes = map[string]part{}, 0
	}
	c.parts[key] = p
	c.partBytes += len(p.data)
}

type downloadResult struct {
	data         []byte
	etag         string
	lastModified string
	header       http.Header
	status       int
	notModified  bool
}

// download reads the picture at url, going on from what an earlier
// download of it received when the server takes a Range and the picture
// is the same (If-Range).
func (c *Cache) download(ctx context.Context, url string) ([]byte, int, error) {
	res, err := c.downloadWithMeta(ctx, url, "", "")
	return res.data, res.status, err
}

func (c *Cache) downloadWithMeta(ctx context.Context, url, ifNoneMatch, ifModifiedSince string) (downloadResult, error) {
	key := keyOf(url)
	conditional := ifNoneMatch != "" || ifModifiedSince != ""
	var have part
	if !conditional {
		have = c.takePart(key)
	}
	ctx, cancel := context.WithTimeout(ctx, downloadMost)
	defer cancel()
	ctx, stall := context.WithCancelCause(ctx)
	idle := time.AfterFunc(stallAfter, func() { stall(errStalled) })
	defer idle.Stop()
	// The cause: errStalled, the deadline, or a fetch given up (pump).
	why := func(err error) error {
		if cause := context.Cause(ctx); cause != nil {
			return fmt.Errorf("artwork %s: %w", url, cause)
		}
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return downloadResult{}, err
	}
	if runtime.GOOS != "js" {
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Referer", referer)
		if conditional {
			if ifNoneMatch != "" {
				req.Header.Set("If-None-Match", ifNoneMatch)
			}
			if ifModifiedSince != "" {
				req.Header.Set("If-Modified-Since", ifModifiedSince)
			}
		} else if len(have.data) > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", len(have.data)))
			if have.validator != "" {
				req.Header.Set("If-Range", have.validator)
			}
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if !conditional {
			c.keepPart(key, have)
		}
		return downloadResult{}, why(err)
	}
	defer resp.Body.Close()
	etag := resp.Header.Get("ETag")
	lastMod := resp.Header.Get("Last-Modified")
	validator := etag
	if validator == "" {
		validator = lastMod
	}
	var data []byte
	switch {
	case resp.StatusCode == http.StatusNotModified:
		return downloadResult{
			etag:         etag,
			lastModified: lastMod,
			header:       resp.Header.Clone(),
			status:       http.StatusNotModified,
			notModified:  true,
		}, nil
	case resp.StatusCode == http.StatusPartialContent && len(have.data) > 0 &&
		strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", len(have.data))):
		data, validator = have.data, have.validator
		if resp.ContentLength > 0 {
			if total := int64(len(data)) + resp.ContentLength; total <= int64(downloadPreallocMax) && int(total) > cap(data) {
				grown := make([]byte, len(data), int(total))
				copy(grown, data)
				data = grown
			}
		}
	case resp.StatusCode == http.StatusOK:
		// The whole picture: the server took no Range, or it changed.
		// Preallocate safely bounded against oversized/lying Content-Length headers.
		if resp.ContentLength > 0 {
			pre := min(resp.ContentLength, int64(downloadPreallocMax))
			data = make([]byte, 0, int(pre))
		}
	default:
		return downloadResult{status: resp.StatusCode, header: resp.Header.Clone()}, fmt.Errorf("artwork %s: %s", url, resp.Status)
	}
	bufPtr := downloadBufPool.Get().(*[]byte)
	defer downloadBufPool.Put(bufPtr)
	buf := *bufPtr
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			idle.Reset(stallAfter)
			data = append(data, buf[:n]...)
			if len(data) > pictureMost {
				return downloadResult{status: resp.StatusCode}, errors.New("artwork larger than 16 MiB")
			}
		}
		if err == io.EOF {
			return downloadResult{
				data:         trimBytes(data),
				etag:         etag,
				lastModified: lastMod,
				header:       resp.Header.Clone(),
				status:       http.StatusOK,
			}, nil
		}
		if err != nil {
			if !conditional {
				if cap(data) > len(data)*2 {
					data = trimBytes(data)
				}
				c.keepPart(key, part{data, validator})
			}
			return downloadResult{status: resp.StatusCode}, why(err)
		}
	}
}

func trimBytes(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	if cap(b) == len(b) {
		return b
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

const sweepBatchLimit = 8

func (c *Cache) hasCachedOriginal(template string, px int) bool {
	if template == "" {
		return false
	}
	k, b := Key(template, px)
	c.rawMu.Lock()
	r, ok := c.raw[k]
	matched := ok && (b == 0 || r.px == b || runtime.GOOS == "js" && r.px >= b || slices.Contains(r.fallback, b))
	c.rawMu.Unlock()
	return matched
}

func (c *Cache) isBitmapReleased(bm *ui.Bitmap) bool {
	if bm == nil || len(c.releasedSet) == 0 {
		return false
	}
	_, ok := c.releasedSet[weak.Make(bm)]
	return ok
}

func (c *Cache) releaseBitmapPixels(bm *ui.Bitmap, k coverKey, e *entry) bool {
	template := e.src
	if template == "" {
		return false
	}
	diskKey := keyOf(URL(template, k.px))
	if c.disk == nil && !c.hasCachedOriginal(template, k.px) {
		return false
	}
	c.uploads.dropBitmap(bm, true)
	if c.releasedSet == nil {
		c.releasedSet = map[weak.Pointer[ui.Bitmap]]struct{}{}
	}
	c.releasedSet[weak.Make(bm)] = struct{}{}
	w, h := bm.Size()
	px := k.px
	bm.ReleasePixelsWith(func() (image.Image, error) {
		data := c.cachedOriginal(template, px)
		if len(data) == 0 && c.disk != nil {
			data, _ = c.disk.get(diskKey)
		}
		if len(data) == 0 {
			return nil, errors.New("artwork: backing bytes evicted")
		}
		return decodeRestoredImage(data, w, h)
	})
	return true
}

// sweep forgets covers that failed and are not held or asked for, evicts
// unheld covers under memory pressure (bypassing shownLately so fast scrolling
// cannot exceed keepBytes), releases CPU RGBA buffers on offscreen bitmaps via
// ReleasePixelsWith (or evicts if no backing store exists), and bounds released
// ghost entries. Work is batched per UI turn so large sweeps never spike frames.
func (c *Cache) sweep(now time.Time) {
	c.swept = now
	var evictCand []coverKey
	var releaseCand []coverKey
	var releasedUnheld []coverKey
	var earliestGrace time.Time
	hasMore := false

	for k, e := range c.entries {
		switch {
		case e.loading || e.revalidating || e.holders > 0:
		case e.img == nil:
			// Unheld canceled/unshown empty entries carry no failure backoff;
			// drop them immediately instead of waiting failedRelease (2m).
			if e.failures == 0 && !c.shown(e) {
				e.clearRetry()
				delete(c.entries, k)
			} else if now.Sub(e.used) > failedRelease {
				e.clearRetry()
				delete(c.entries, k)
			}
		case e.img != nil && !c.shown(e):
			if now.Sub(e.used) <= shownLately {
				// Under memory pressure, evict unheld covers regardless of
				// shownLately (even on native where previews.thumb is nil) so
				// fast scrolling stays bounded by keepBytes.
				if c.bytes > c.keep {
					evictCand = append(evictCand, k)
				} else if !e.pixelsReleased && (earliestGrace.IsZero() || e.used.Before(earliestGrace)) {
					earliestGrace = e.used
				}
				continue
			}
			evictCand = append(evictCand, k)
			if !e.pixelsReleased {
				releaseCand = append(releaseCand, k)
			} else {
				releasedUnheld = append(releasedUnheld, k)
			}
		}
	}

	evicted := 0
	if c.bytes > c.keep && len(evictCand) > 0 {
		slices.SortFunc(evictCand, func(a, b coverKey) int { return c.entries[a].used.Compare(c.entries[b].used) })
		for i, k := range evictCand {
			if c.bytes <= c.keep {
				break
			}
			e := c.entries[k]
			if e == nil {
				continue
			}
			c.previews.remember(k.template, e)
			c.forgetCover(e)
			e.clearRetry()
			delete(c.entries, k)
			evicted++
			if c.bytes > c.keep && evicted >= sweepBatchLimit && i < len(evictCand)-1 {
				hasMore = true
				break
			}
		}
	}

	for wp := range c.releasedSet {
		if wp.Value() == nil {
			delete(c.releasedSet, wp)
		}
	}

	// Drop CPU-side RGBA pixels for remaining offscreen bitmaps (> shownLately)
	// via ReleasePixelsWith so DecodeBitmapScaled/NewBitmap pixels are truly
	// freed and DecodeBitmap drops pinned raw bytes. Keep tiny bitmaps aliased
	// by previews intact so first-frame return thumbnails never render blank.
	// If no backing store exists, evict the entry so its pixels are reclaimed.
	released := 0
	for _, k := range releaseCand {
		e := c.entries[k]
		if e == nil || e.pixelsReleased {
			continue
		}
		bm, ok := e.img.(*ui.Bitmap)
		if !ok || c.refs[bm] > 1 || c.previews.aliases(bm) {
			continue
		}
		if released >= sweepBatchLimit {
			hasMore = true
			break
		}
		if c.releaseBitmapPixels(bm, k, e) {
			e.pixelsReleased = true
			e.sig = nil
			releasedUnheld = append(releasedUnheld, k)
			released++
		} else if evicted < sweepBatchLimit {
			c.previews.remember(k.template, e)
			c.forgetCover(e)
			e.clearRetry()
			delete(c.entries, k)
			evicted++
		} else {
			hasMore = true
		}
	}

	// Cap retained released ghost entries so long browsing sessions cannot grow
	// c.entries without bound.
	capReleased := c.maxReleased
	if capReleased <= 0 {
		capReleased = maxReleasedEntries
	}
	// Filter out any released entries already deleted during budget eviction.
	releasedUnheld = slices.DeleteFunc(releasedUnheld, func(k coverKey) bool {
		return c.entries[k] == nil
	})
	if len(releasedUnheld) > capReleased {
		slices.SortFunc(releasedUnheld, func(a, b coverKey) int { return c.entries[a].used.Compare(c.entries[b].used) })
		excess := len(releasedUnheld) - capReleased
		for i := range excess {
			if evicted >= sweepBatchLimit {
				hasMore = true
				break
			}
			k := releasedUnheld[i]
			e := c.entries[k]
			if e == nil {
				continue
			}
			c.forgetCover(e)
			e.clearRetry()
			delete(c.entries, k)
			evicted++
		}
	}

	if hasMore && !c.sweepQueued && !c.paused && c.post != nil {
		c.sweepQueued = true
		c.post(func() {
			c.sweepQueued = false
			c.sweep(c.now())
		})
	} else if !earliestGrace.IsZero() && !c.paused && c.post != nil {
		// Re-arm one-shot idle sweep for covers released near the end of a scroll.
		wait := earliestGrace.Add(shownLately + idleSweepGrace).Sub(now)
		c.scheduleIdleSweep(wait)
	}
}

// Pause stops in-flight and queued artwork fetches and prevents new fetches
// from starting while the window is hidden. Active holds stay registered so
// Resume can reload visible covers into their existing Signals.
func (c *Cache) Pause() {
	c.paused = true
	c.cancelIdleSweep()
	c.queue = nil
	for _, e := range c.entries {
		e.clearRetry()
		if e.cancel != nil {
			e.cancel()
			e.cancel = nil
		}
		if e.revalCancel != nil {
			e.revalCancel()
			e.revalCancel = nil
		}
		if e.loading || e.running || e.revalidating {
			e.gen++
			e.loading = false
			e.running = false
			e.runningLocal = false
			e.runningSigned = false
			e.revalidating = false
		}
	}
}

// Resume lifts Pause and re-enqueues all actively held covers whose decoded
// image is missing. Call on the UI thread when a hidden window becomes visible.
func (c *Cache) Resume() {
	c.paused = false
	now := c.now()
	for k, e := range c.entries {
		if e.holders == 0 || e.ready() || e.loading {
			continue
		}
		if e.failures == 0 || now.Sub(e.failedAt) >= retryWait(e.failures) {
			e.used = now
			c.startOrQueue(k, e)
		} else if e.stopRetry == nil {
			c.scheduleRetry(k, e, retryWait(e.failures)-now.Sub(e.failedAt))
		}
	}
	c.maybeScheduleSweep(now)
}

// ReleaseDecoded drops all decoded covers from RAM and cancels queued or
// in-flight fetches, keeping the disk cache intact so reopening a hidden window
// decodes from disk. Held entries keep their entry and reactive Signal (reset
// to nil) so Resume delivers reloaded covers directly to mounted views.
// Call on the UI thread (for example when hiding to tray).
func (c *Cache) ReleaseDecoded() {
	c.cancelIdleSweep()
	c.queue = nil
	for k, e := range c.entries {
		e.clearRetry()
		if e.cancel != nil {
			e.cancel()
			e.cancel = nil
		}
		if e.revalCancel != nil {
			e.revalCancel()
			e.revalCancel = nil
		}
		if e.holders > 0 {
			e.gen++
			e.loading = false
			e.running = false
			e.runningLocal = false
			e.runningSigned = false
			e.revalidating = false
			e.failures = 0
			e.failedAt = time.Time{}
			e.bytes = 0
			e.loaded = 0
			e.getWant = 0
			e.lastGet = time.Time{}
			if k.px == 0 {
				e.want = e.maxHoldWant()
			}
			e.pixelsReleased = false
			e.setImage(nil)
			continue
		}
		delete(c.entries, k)
	}
	c.bytes = 0
	clear(c.refs)
	clear(c.releasedSet)
	c.uploads.reset()
	c.previews = previews{}
	c.rawMu.Lock()
	clear(c.raw)
	clear(c.rawIndex)
	c.rawHead, c.rawTail = "", ""
	c.rawBytes = 0
	c.rawMu.Unlock()
}

// decodedBytes is what img takes decoded: four bytes a pixel, and a third
// more for the smaller copies drawn as it shows small.
func decodedBytes(img ui.ImageSource) int {
	if b, ok := img.(*ui.Bitmap); ok {
		w, h := b.Size()
		return w * h * 4 * 4 / 3
	}
	return 0
}
