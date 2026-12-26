package wallpaper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/internal/themes"
)

const (
	wallpaperMaxSide   = 2560
	wallpaperMaxBytes  = themes.MaxAssetBytes
	WallpaperCacheKeep = 16
	wallpaperFullKeep  = 2
	wallpaperSmallSide = 256
)

type sidebarStripKey struct {
	winW  int
	winH  int
	sideW int
}

type sidebarStripStats struct {
	key    sidebarStripKey
	bright style.Color
	dark   style.Color
}

type Entry struct {
	key                string
	Bmp                *ui.Bitmap
	Small              []float32 // sw * sh * 3 RGB in [0, 1]
	Sw, Sh             int
	AvgColor           style.Color
	TopAvgColor        style.Color // mean tone of the top ~19% strip behind window controls
	BrightColor        style.Color // ~90th percentile bright tone (worst-case for dark theme text)
	DarkColor          style.Color // ~10th percentile dark tone (worst-case for light theme text)
	sidebarBrightColor style.Color // fallback bright tone within the default left sidebar strip
	sidebarDarkColor   style.Color // fallback dark tone within the default left sidebar strip
	sidebarCache       []sidebarStripStats
	HasStats           bool
	Raw                []byte // unused/nil; full-res decode re-fetches on demand instead of pinning raw bytes in RAM
	rawDigest          [sha256.Size]byte
	hasDigest          bool
	fetchURL           string
	fetchFn            func(context.Context, string) ([]byte, error)
	fullInflight       bool
	fullSubs           []func()
	fullErr            string
	fullGen            uint64
	Blurred            map[int]*blur16Pair // keyed by int(math.Round(blur * 2))
	blurKeys           []int
	blurGen            uint64
	blurReady          func() // latest UI invalidation while one radius is being built
	Err                string
	Loaded             bool
}

// IsValidWallpaperURL reports whether raw is a supported wallpaper URL:
// empty (cleared), a server theme-asset path (/api/v1/themes/assets/<id>), or
// an http(s) URL with a non-empty host. Local paths, arbitrary /api/ paths,
// file://, and data: URIs are rejected with an inline error guiding the user
// to Choose image.
func IsValidWallpaperURL(raw string) bool {
	u := strings.TrimSpace(raw)
	if u == "" {
		return true
	}
	if strings.ContainsAny(u, " \t\r\n") {
		return false
	}
	const assetPrefix = "/api/v1/themes/assets/"
	if strings.HasPrefix(u, assetPrefix) {
		rest := strings.TrimPrefix(u, assetPrefix)
		return themes.ValidateAssetID(rest) == nil
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	return strings.TrimSpace(parsed.Hostname()) != ""
}

func (wc *Cache) HasImage(ent *Entry) bool {
	if wc == nil || ent == nil {
		return false
	}
	wc.Mu.Lock()
	ok := wc.hasImageLocked(ent)
	wc.Mu.Unlock()
	return ok
}

func (wc *Cache) HasSmall(ent *Entry) bool {
	if wc == nil || ent == nil {
		return false
	}
	wc.Mu.Lock()
	ok := len(ent.Small) > 0 && ent.Sw > 0 && ent.Sh > 0
	wc.Mu.Unlock()
	return ok
}

func (wc *Cache) EntryFullErr(ent *Entry) string {
	if wc == nil || ent == nil {
		return ""
	}
	wc.Mu.Lock()
	errText := ent.fullErr
	wc.Mu.Unlock()
	return errText
}

func (wc *Cache) EntryStats(ent *Entry) Entry {
	if ent == nil {
		return Entry{}
	}
	if wc != nil {
		wc.Mu.Lock()
		defer wc.Mu.Unlock()
	}
	return Entry{
		AvgColor:           ent.AvgColor,
		TopAvgColor:        ent.TopAvgColor,
		BrightColor:        ent.BrightColor,
		DarkColor:          ent.DarkColor,
		sidebarBrightColor: ent.sidebarBrightColor,
		sidebarDarkColor:   ent.sidebarDarkColor,
		HasStats:           ent.HasStats,
	}
}

// EntrySidebarWorstColor returns the strictest opposing color for text behind
// the sidebar across both whole-image percentiles and the exact Cover-fit
// sidebar viewport region (winW x winH, sidebar width sideW), caching up to 4
// recent viewport geometries on ent.
func (wc *Cache) EntrySidebarWorstColor(ent *Entry, dark bool, winW, winH, sideW float32) (style.Color, bool) {
	if ent == nil {
		return style.Color{}, false
	}
	if wc != nil {
		wc.Mu.Lock()
		defer wc.Mu.Unlock()
	}
	if !ent.HasStats {
		return style.Color{}, false
	}
	worst, ok := entryWorstColor(ent, dark)
	if !ok {
		return style.Color{}, false
	}
	var sbBright, sbDark style.Color
	var sbOK bool
	if len(ent.Small) > 0 && ent.Sw > 0 && ent.Sh > 0 {
		key := sidebarStripKey{
			winW:  int(math.Round(float64(winW))),
			winH:  int(math.Round(float64(winH))),
			sideW: int(math.Round(float64(sideW))),
		}
		for i := range ent.sidebarCache {
			if ent.sidebarCache[i].key == key {
				sbBright = ent.sidebarCache[i].bright
				sbDark = ent.sidebarCache[i].dark
				sbOK = true
				break
			}
		}
		if !sbOK {
			sbBright, sbDark, sbOK = sidebarStripWorstColors(ent.Small, ent.Sw, ent.Sh, winW, winH, sideW)
			if sbOK {
				if len(ent.sidebarCache) >= 4 {
					ent.sidebarCache = ent.sidebarCache[1:]
				}
				ent.sidebarCache = append(ent.sidebarCache, sidebarStripStats{
					key:    key,
					bright: sbBright,
					dark:   sbDark,
				})
			}
		}
	} else {
		sbBright, sbDark = ent.sidebarBrightColor, ent.sidebarDarkColor
		sbOK = sbBright.A != 0 || sbDark.A != 0
	}
	if sbOK {
		if dark {
			if sbBright.A != 0 && uitheme.Luminance(OpaqueColor(sbBright)) > uitheme.Luminance(worst) {
				worst = OpaqueColor(sbBright)
			}
		} else {
			if sbDark.A != 0 && uitheme.Luminance(OpaqueColor(sbDark)) < uitheme.Luminance(worst) {
				worst = OpaqueColor(sbDark)
			}
		}
	}
	return worst, true
}

func (wc *Cache) entryKey(ent *Entry) string {
	if wc == nil || ent == nil {
		return ""
	}
	wc.Mu.Lock()
	k := ent.key
	wc.Mu.Unlock()
	return k
}

// wallpaperInflight tracks a single active fetch/decode attempt per cache key.
// Each attempt owns a unique monotonic request ID, a cancelable context, and
// separates current active subscribers from abandoned subscribers (after
// clearError) so revisiting a URL while a stale attempt is still in flight
// triggers a clean retry if the old attempt fails, while evicting oldest
// abandoned entries to keep inflight strictly bounded (<= wallpaperCacheKeep).
type wallpaperInflight struct {
	id            uint64
	cancel        context.CancelFunc
	abandoned     bool
	reattached    bool
	subs          []func()
	abandonedSubs []func()
	fetchFn       func(context.Context, string) ([]byte, error)
	fetchURL      string
	needFull      bool
}

// Cache asynchronously fetches, decodes, and caches custom background
// images and Album Glass cover bitmaps along with high-precision float32
// thumbnails for zero-banding 16-bit Gaussian blur rendering.
type Cache struct {
	Mu            sync.Mutex
	nextReqID     uint64
	Entries       map[string]*Entry
	order         []string
	fullOrder     []string
	Inflight      map[string]*wallpaperInflight
	inflightOrder []string
	lastErr       map[string]string
	errOrder      []string
	client        *http.Client
}

func NewCache() *Cache {
	return &Cache{
		Entries:  map[string]*Entry{},
		Inflight: map[string]*wallpaperInflight{},
		lastErr:  map[string]string{},
		client:   &http.Client{Timeout: 20 * time.Second},
	}
}

func (wc *Cache) touchErrLocked(key string) {
	if idx := slices.Index(wc.errOrder, key); idx >= 0 {
		if idx == len(wc.errOrder)-1 {
			return
		}
		wc.errOrder = slices.Delete(wc.errOrder, idx, idx+1)
	}
	wc.errOrder = append(wc.errOrder, key)
}

func (wc *Cache) setErrLocked(key, errText string) {
	wc.touchErrLocked(key)
	wc.lastErr[key] = errText
	for len(wc.errOrder) > WallpaperCacheKeep {
		old := wc.errOrder[0]
		wc.errOrder = wc.errOrder[1:]
		delete(wc.lastErr, old)
	}
}

func (wc *Cache) deleteErrLocked(key string) {
	if _, ok := wc.lastErr[key]; !ok {
		return
	}
	delete(wc.lastErr, key)
	if idx := slices.Index(wc.errOrder, key); idx >= 0 {
		wc.errOrder = slices.Delete(wc.errOrder, idx, idx+1)
	}
}

func (wc *Cache) RemoveInflightLocked(key string) {
	delete(wc.Inflight, key)
	if idx := slices.Index(wc.inflightOrder, key); idx >= 0 {
		wc.inflightOrder = slices.Delete(wc.inflightOrder, idx, idx+1)
	}
}

// putInflightLocked registers req for key while keeping len(wc.inflight) <=
// wallpaperCacheKeep by canceling and detaching the oldest abandoned in-flight
// requests first (falling back to oldest in-flight if all are non-abandoned).
func (wc *Cache) putInflightLocked(key string, req *wallpaperInflight) (canceled []context.CancelFunc) {
	if idx := slices.Index(wc.inflightOrder, key); idx >= 0 {
		wc.inflightOrder = slices.Delete(wc.inflightOrder, idx, idx+1)
	}
	wc.Inflight[key] = req
	wc.inflightOrder = append(wc.inflightOrder, key)
	for len(wc.inflightOrder) > WallpaperCacheKeep {
		evictIdx := -1
		for i, k := range wc.inflightOrder {
			if k == key {
				continue
			}
			if r := wc.Inflight[k]; r != nil && r.abandoned && !r.reattached {
				evictIdx = i
				break
			}
		}
		if evictIdx < 0 {
			for i, k := range wc.inflightOrder {
				if k != key {
					evictIdx = i
					break
				}
			}
		}
		if evictIdx < 0 {
			break
		}
		oldKey := wc.inflightOrder[evictIdx]
		wc.inflightOrder = slices.Delete(wc.inflightOrder, evictIdx, evictIdx+1)
		if oldReq := wc.Inflight[oldKey]; oldReq != nil && oldReq.cancel != nil {
			canceled = append(canceled, oldReq.cancel)
		}
		delete(wc.Inflight, oldKey)
	}
	return canceled
}

func (wc *Cache) ClearError(key string) {
	key = strings.TrimSpace(key)
	if wc == nil || key == "" {
		return
	}
	wc.Mu.Lock()
	wc.deleteErrLocked(key)
	if req := wc.Inflight[key]; req != nil {
		req.abandoned = true
		req.reattached = false
		if len(req.subs) > 0 {
			req.abandonedSubs = append(req.abandonedSubs, req.subs...)
			req.subs = nil
		}
	}
	if ent := wc.Entries[key]; ent != nil {
		ent.fullErr = ""
		ent.fullGen++
	}
	wc.Mu.Unlock()
}

func (wc *Cache) GetCached(key string) (*Entry, string) {
	key = strings.TrimSpace(key)
	if wc == nil || key == "" {
		return nil, ""
	}
	wc.Mu.Lock()
	ent := wc.Entries[key]
	errText := wc.lastErr[key]
	if ent == nil && errText != "" {
		wc.touchErrLocked(key)
	}
	wc.Mu.Unlock()
	if ent != nil {
		return ent, ""
	}
	return nil, errText
}

func (wc *Cache) runFetch(key string, req *wallpaperInflight, ctx context.Context, fetchURL string, fetchFn func(context.Context, string) ([]byte, error), needFull bool) {
	ent := wc.fetchWithContext(ctx, fetchURL, fetchFn, needFull)
	if ent != nil {
		ent.fetchURL = fetchURL
		ent.fetchFn = fetchFn
	}
	wc.Mu.Lock()
	active := wc.Inflight[key] == req
	reqCancel := req.cancel
	var (
		notify        []func()
		retryReq      *wallpaperInflight
		retryCtx      context.Context
		retryFetchURL string
		retryFetchFn  func(context.Context, string) ([]byte, error)
		retryNeedFull bool
	)
	if wc.hasImageLocked(ent) {
		if active {
			wc.deleteErrLocked(key)
			wc.PutLocked(key, ent)
			wc.RemoveInflightLocked(key)
		}
		notify = append(notify, req.subs...)
		notify = append(notify, req.abandonedSubs...)
	} else if active && req.reattached {
		// An earlier abandoned attempt returned an error after the caller
		// revisited this key: spawn one clean fresh retry for the active
		// subscribers instead of silently dropping their callbacks or caching
		// the stale error.
		wc.nextReqID++
		retryFetchURL = req.fetchURL
		retryFetchFn = req.fetchFn
		retryNeedFull = req.needFull
		var retryCancel context.CancelFunc
		retryCtx, retryCancel = context.WithCancel(context.Background())
		retryReq = &wallpaperInflight{
			id:       wc.nextReqID,
			cancel:   retryCancel,
			subs:     req.subs,
			fetchFn:  retryFetchFn,
			fetchURL: retryFetchURL,
			needFull: retryNeedFull,
		}
		wc.Inflight[key] = retryReq
		notify = append(notify, req.abandonedSubs...)
	} else {
		if active {
			wc.RemoveInflightLocked(key)
			if !req.abandoned {
				errText := "load failed"
				if ent != nil && ent.Err != "" {
					errText = ent.Err
				}
				wc.setErrLocked(key, errText)
			}
		}
		notify = append(notify, req.subs...)
		notify = append(notify, req.abandonedSubs...)
	}
	wc.Mu.Unlock()
	if reqCancel != nil {
		reqCancel()
	}
	if retryReq != nil {
		go wc.runFetch(key, retryReq, retryCtx, retryFetchURL, retryFetchFn, retryNeedFull)
	}
	for _, cb := range notify {
		if cb != nil {
			cb()
		}
	}
}

func (wc *Cache) GetEntry(key string, fetchFn func(context.Context, string) ([]byte, error), fetchURL string, needFull bool, onReady func()) (*Entry, string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, ""
	}
	if fetchURL == "" {
		fetchURL = key
	}
	wc.Mu.Lock()
	if ent, ok := wc.Entries[key]; ok {
		wc.touchOrderLocked(key)
		if fetchFn != nil && ent.fetchFn == nil {
			ent.fetchFn = fetchFn
		}
		if fetchURL != "" && ent.fetchURL == "" {
			ent.fetchURL = fetchURL
		}
		hasBmp := ent.Bmp != nil
		if needFull && hasBmp {
			wc.touchFullLocked(key, ent)
		}
		wc.Mu.Unlock()
		if needFull && !hasBmp {
			wc.EnsureFull(ent, onReady)
		}
		return ent, ""
	}
	if errText := wc.lastErr[key]; errText != "" {
		wc.touchErrLocked(key)
		wc.Mu.Unlock()
		return nil, errText
	}
	if req, ok := wc.Inflight[key]; ok {
		if req.abandoned {
			req.reattached = true
		}
		if fetchFn != nil {
			req.fetchFn = fetchFn
		}
		if fetchURL != "" {
			req.fetchURL = fetchURL
		}
		if needFull {
			req.needFull = true
		}
		if onReady != nil {
			req.subs = append(req.subs, onReady)
		}
		wc.Mu.Unlock()
		return nil, ""
	}
	wc.nextReqID++
	ctx, cancel := context.WithCancel(context.Background())
	req := &wallpaperInflight{
		id:       wc.nextReqID,
		cancel:   cancel,
		fetchFn:  fetchFn,
		fetchURL: fetchURL,
		needFull: needFull,
	}
	if onReady != nil {
		req.subs = []func(){onReady}
	}
	evictedCancels := wc.putInflightLocked(key, req)
	wc.Mu.Unlock()

	for _, cfn := range evictedCancels {
		cfn()
	}
	go wc.runFetch(key, req, ctx, fetchURL, fetchFn, needFull)
	return nil, ""
}

func (wc *Cache) GetEntryFromBytes(key string, raw []byte, needFull bool, onReady func()) *Entry {
	key = strings.TrimSpace(key)
	if key == "" || len(raw) == 0 {
		return nil
	}
	wc.Mu.Lock()
	if ent, ok := wc.Entries[key]; ok && wc.hasImageLocked(ent) {
		wc.touchOrderLocked(key)
		hasBmp := ent.Bmp != nil
		if needFull && hasBmp {
			wc.touchFullLocked(key, ent)
		}
		wc.Mu.Unlock()
		if needFull && !hasBmp {
			wc.EnsureFull(ent, onReady)
		}
		return ent
	}
	if req, ok := wc.Inflight[key]; ok {
		if req.abandoned {
			req.reattached = true
		}
		if onReady != nil {
			req.subs = append(req.subs, onReady)
		}
		wc.Mu.Unlock()
		return nil
	}
	wc.nextReqID++
	req := &wallpaperInflight{
		id:       wc.nextReqID,
		needFull: needFull,
	}
	if onReady != nil {
		req.subs = []func(){onReady}
	}
	evictedCancels := wc.putInflightLocked(key, req)
	wc.Mu.Unlock()

	for _, cfn := range evictedCancels {
		cfn()
	}
	go func() {
		ent, err := DecodeWallpaperEntry(raw, needFull)
		if err != nil {
			ent = &Entry{Err: err.Error(), Loaded: true}
		} else if strings.HasPrefix(key, "http://") || strings.HasPrefix(key, "https://") {
			ent.fetchURL = key
		}
		wc.Mu.Lock()
		active := wc.Inflight[key] == req
		var notify []func()
		if active {
			wc.RemoveInflightLocked(key)
			if wc.hasImageLocked(ent) {
				wc.deleteErrLocked(key)
				wc.PutLocked(key, ent)
			} else if !req.abandoned || req.reattached {
				errText := "decode failed"
				if ent != nil && ent.Err != "" {
					errText = ent.Err
				}
				wc.setErrLocked(key, errText)
			}
		}
		notify = append(notify, req.subs...)
		notify = append(notify, req.abandonedSubs...)
		wc.Mu.Unlock()
		for _, cb := range notify {
			if cb != nil {
				cb()
			}
		}
	}()
	return nil
}

func (wc *Cache) hasImageLocked(ent *Entry) bool {
	if ent == nil {
		return false
	}
	return (len(ent.Small) > 0 && ent.Sw > 0 && ent.Sh > 0) || ent.Bmp != nil
}

func (wc *Cache) EnsureFull(ent *Entry, onReady func()) {
	if ent == nil {
		return
	}
	wc.Mu.Lock()
	if ent.Bmp != nil {
		if ent.key != "" && wc.Entries[ent.key] == ent {
			wc.touchFullLocked(ent.key, ent)
		}
		wc.Mu.Unlock()
		return
	}
	gen := ent.fullGen
	// Do not auto-retry a same-generation full-load failure (e.g., 404 after
	// revWallpaper bump); explicit clearError/URL change advances ent.fullGen.
	if ent.fullErr != "" {
		wc.Mu.Unlock()
		return
	}
	raw := ent.Raw
	fetchURL := ent.fetchURL
	fetchFn := ent.fetchFn
	prevDigest := ent.rawDigest
	hasPrevDigest := ent.hasDigest
	canFetch := fetchFn != nil || strings.HasPrefix(fetchURL, "http://") || strings.HasPrefix(fetchURL, "https://")
	if len(raw) == 0 && !canFetch {
		wc.Mu.Unlock()
		return
	}
	if ent.fullInflight {
		if onReady != nil {
			ent.fullSubs = append(ent.fullSubs, onReady)
		}
		wc.Mu.Unlock()
		return
	}
	ent.fullInflight = true
	if onReady != nil {
		ent.fullSubs = []func(){onReady}
	}
	wc.Mu.Unlock()

	go func() {
		var err error
		if len(raw) == 0 {
			raw, err = wc.fetchRaw(fetchURL, fetchFn)
		}
		var (
			bmp     *ui.Bitmap
			rebuilt *Entry
			sum     [sha256.Size]byte
			changed bool
		)
		if err == nil {
			sum = sha256.Sum256(raw)
			if !hasPrevDigest || sum != prevDigest {
				changed = true
				rebuilt, err = DecodeWallpaperEntry(raw, true)
				if err == nil && rebuilt != nil {
					bmp = rebuilt.Bmp
				}
			} else {
				bmp, err = decodeWallpaperFull(raw)
			}
		}
		wc.Mu.Lock()
		ent.fullInflight = false
		subs := ent.fullSubs
		ent.fullSubs = nil
		if err == nil && bmp != nil {
			ent.Bmp = bmp
			ent.Raw = nil
			ent.fullErr = ""
			ent.rawDigest = sum
			ent.hasDigest = true
			if changed && rebuilt != nil {
				ent.Small = rebuilt.Small
				ent.Sw = rebuilt.Sw
				ent.Sh = rebuilt.Sh
				ent.AvgColor = rebuilt.AvgColor
				ent.TopAvgColor = rebuilt.TopAvgColor
				ent.BrightColor = rebuilt.BrightColor
				ent.DarkColor = rebuilt.DarkColor
				ent.sidebarBrightColor = rebuilt.sidebarBrightColor
				ent.sidebarDarkColor = rebuilt.sidebarDarkColor
				ent.sidebarCache = nil
				ent.HasStats = rebuilt.HasStats
				ent.Blurred = nil
				ent.blurKeys = nil
				ent.blurGen++
			}
			if ent.key != "" && wc.Entries[ent.key] == ent {
				wc.touchFullLocked(ent.key, ent)
			}
		} else if ent.fullGen == gen {
			errText := "load failed"
			if err != nil && err.Error() != "" {
				errText = err.Error()
			}
			ent.fullErr = errText
		}
		wc.Mu.Unlock()
		for _, cb := range subs {
			if cb != nil {
				cb()
			}
		}
	}()
}

func (wc *Cache) EntryBitmap(ent *Entry) *ui.Bitmap {
	if ent == nil {
		return nil
	}
	wc.Mu.Lock()
	bmp := ent.Bmp
	wc.Mu.Unlock()
	return bmp
}

func (wc *Cache) entryImage(ent *Entry) ui.ImageSource {
	if bmp := wc.EntryBitmap(ent); bmp != nil {
		return bmp
	}
	return nil
}

func (wc *Cache) PutBytes(key string, raw []byte) (*ui.Bitmap, error) {
	ent, err := DecodeWallpaperEntry(raw, true)
	if err != nil {
		return nil, err
	}
	wc.Mu.Lock()
	var staleCancel context.CancelFunc
	if old := wc.Inflight[key]; old != nil {
		staleCancel = old.cancel
		wc.RemoveInflightLocked(key)
	}
	wc.deleteErrLocked(key)
	wc.PutLocked(key, ent)
	wc.Mu.Unlock()
	if staleCancel != nil {
		staleCancel()
	}
	return ent.Bmp, nil
}

func WallpaperBlurKey(blur float32) int {
	if blur <= 0 {
		return 0
	}
	return max(1, int(blur*2+.5))
}

// Presented is the single authoritative snapshot of what
// wallpaperLayer currently presents on screen. Scroll edge strips and sidebar
// glass read this directly instead of guessing cache keys or crossfade timers.
type Presented struct {
	Hi, Lo  *ui.Bitmap
	Veil    style.Color
	Ground  style.Color
	IsSharp bool
	Settled bool
	Ready   bool
}

func (wc *Cache) PeekBlur(ent *Entry, blur float32) *blur16Pair {
	if wc == nil || ent == nil {
		return nil
	}
	wc.Mu.Lock()
	defer wc.Mu.Unlock()
	if len(ent.Small) == 0 || ent.Sw <= 0 || ent.Sh <= 0 {
		return nil
	}
	return ent.Blurred[WallpaperBlurKey(blur)]
}

// Coalesce slider input: one worker per image. Its completion invalidates
// the live layer, which will request only the latest radius if it changed.
func (wc *Cache) requestBlur(ent *Entry, blur float32, onReady func()) *blur16Pair {
	if ent == nil {
		return nil
	}
	wc.Mu.Lock()
	defer wc.Mu.Unlock()
	if len(ent.Small) == 0 || ent.Sw <= 0 || ent.Sh <= 0 {
		return nil
	}
	if p := ent.Blurred[WallpaperBlurKey(blur)]; p != nil {
		return p
	}
	if ent.blurReady == nil {
		go func() {
			wc.BlurPair(ent, blur)
			wc.Mu.Lock()
			done := ent.blurReady
			ent.blurReady = nil
			wc.Mu.Unlock()
			if done != nil {
				done()
			}
		}()
	}
	ent.blurReady = onReady
	return nil
}

func (wc *Cache) BlurPair(ent *Entry, blur float32) *blur16Pair {
	if ent == nil {
		return nil
	}
	bkey := WallpaperBlurKey(blur)
	wc.Mu.Lock()
	if len(ent.Small) == 0 || ent.Sw <= 0 || ent.Sh <= 0 {
		wc.Mu.Unlock()
		return nil
	}
	if p := ent.Blurred[bkey]; p != nil {
		wc.Mu.Unlock()
		return p
	}
	small, sw, sh, bgen := ent.Small, ent.Sw, ent.Sh, ent.blurGen
	wc.Mu.Unlock()

	pair := BuildBlur16(small, sw, sh, float32(bkey)/2)

	wc.Mu.Lock()
	if ent.blurGen != bgen {
		wc.Mu.Unlock()
		return nil
	}
	if ent.Blurred == nil {
		ent.Blurred = map[int]*blur16Pair{}
	}
	if existing := ent.Blurred[bkey]; existing != nil {
		wc.Mu.Unlock()
		return existing
	}
	ent.Blurred[bkey] = pair
	ent.blurKeys = append(ent.blurKeys, bkey)
	for len(ent.blurKeys) > 4 {
		old := ent.blurKeys[0]
		ent.blurKeys = ent.blurKeys[1:]
		delete(ent.Blurred, old)
	}
	wc.Mu.Unlock()
	return pair
}

func (wc *Cache) touchOrderLocked(key string) {
	if idx := slices.Index(wc.order, key); idx >= 0 {
		if idx == len(wc.order)-1 {
			return
		}
		wc.order = slices.Delete(wc.order, idx, idx+1)
	}
	wc.order = append(wc.order, key)
}

func (wc *Cache) removeFullLocked(key string) {
	if idx := slices.Index(wc.fullOrder, key); idx >= 0 {
		wc.fullOrder = slices.Delete(wc.fullOrder, idx, idx+1)
	}
}

func (wc *Cache) touchFullLocked(key string, ent *Entry) {
	if idx := slices.Index(wc.fullOrder, key); idx >= 0 {
		if idx < len(wc.fullOrder)-1 {
			wc.fullOrder = slices.Delete(wc.fullOrder, idx, idx+1)
			wc.fullOrder = append(wc.fullOrder, key)
		}
	} else {
		wc.fullOrder = append(wc.fullOrder, key)
	}
	for len(wc.fullOrder) > wallpaperFullKeep {
		old := wc.fullOrder[0]
		wc.fullOrder = wc.fullOrder[1:]
		if oldEnt := wc.Entries[old]; oldEnt != nil && oldEnt != ent {
			oldEnt.Bmp = nil
		}
	}
}

func (wc *Cache) PutLocked(key string, ent *Entry) {
	ent.key = key
	wc.touchOrderLocked(key)
	wc.Entries[key] = ent
	if ent.Bmp != nil {
		wc.touchFullLocked(key, ent)
	} else {
		wc.removeFullLocked(key)
	}
	for len(wc.order) > WallpaperCacheKeep {
		old := wc.order[0]
		wc.order = wc.order[1:]
		delete(wc.Entries, old)
		wc.removeFullLocked(old)
	}
}

func (wc *Cache) fetchRawWithContext(parent context.Context, rawURL string, fetchFn func(context.Context, string) ([]byte, error)) ([]byte, error) {
	if parent == nil {
		parent = context.Background()
	}
	if fetchFn != nil {
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		raw, err := fetchFn(ctx, rawURL)
		cancel()
		if err != nil {
			return nil, err
		}
		if len(raw) > wallpaperMaxBytes {
			return nil, themes.ErrTooLarge
		}
		return raw, nil
	}
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := wc.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &wallpaperStatusError{status: resp.Status}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, wallpaperMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > wallpaperMaxBytes {
		return nil, themes.ErrTooLarge
	}
	return raw, nil
}

func (wc *Cache) fetchRaw(rawURL string, fetchFn func(context.Context, string) ([]byte, error)) ([]byte, error) {
	return wc.fetchRawWithContext(context.Background(), rawURL, fetchFn)
}

type wallpaperStatusError struct{ status string }

func (e *wallpaperStatusError) Error() string { return e.status }

func (wc *Cache) fetchWithContext(ctx context.Context, url string, fetchFn func(context.Context, string) ([]byte, error), needFull bool) *Entry {
	raw, err := wc.fetchRawWithContext(ctx, url, fetchFn)
	if err != nil {
		return &Entry{Err: err.Error(), Loaded: true}
	}
	ent, err := DecodeWallpaperEntry(raw, needFull)
	if err != nil {
		return &Entry{Err: err.Error(), Loaded: true}
	}
	return ent
}

func validateWallpaperDimensions(raw []byte) error {
	if len(raw) == 0 {
		return themes.ErrInvalid
	}
	if len(raw) > wallpaperMaxBytes {
		return themes.ErrTooLarge
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	return themes.ValidateAssetDimensions(cfg.Width, cfg.Height)
}

func decodeWallpaperEntryGo(raw []byte, needFull bool) (*Entry, error) {
	if err := validateWallpaperDimensions(raw); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	var bmp *ui.Bitmap
	scaleSrc := img
	if needFull {
		full := img
		if w > wallpaperMaxSide || h > wallpaperMaxSide {
			nw, nh := fitInside(w, h, wallpaperMaxSide)
			dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
			draw.BiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
			full = dst
		}
		scaleSrc = full
		bmp = ui.NewBitmap(full)
	}
	sw, sh := fitInside(w, h, wallpaperSmallSide)
	smallRGBA := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.BiLinear.Scale(smallRGBA, smallRGBA.Bounds(), scaleSrc, scaleSrc.Bounds(), draw.Src, nil)
	small := rgbaBytesToFloatRGB(smallRGBA.Pix, sw, sh)
	ent := &Entry{
		Bmp:       bmp,
		Small:     small,
		Sw:        sw,
		Sh:        sh,
		rawDigest: sha256.Sum256(raw),
		hasDigest: true,
		Loaded:    true,
	}
	populateWallpaperStats(ent)
	return ent, nil
}

func decodeWallpaperFullGo(raw []byte) (*ui.Bitmap, error) {
	if err := validateWallpaperDimensions(raw); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	full := img
	if w > wallpaperMaxSide || h > wallpaperMaxSide {
		nw, nh := fitInside(w, h, wallpaperMaxSide)
		dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
		draw.BiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
		full = dst
	}
	return ui.NewBitmap(full), nil
}
