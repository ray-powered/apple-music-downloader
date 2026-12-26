package wallpaper

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"amdl/internal/themes"
)

func syntheticWallpaperPNGHeader(width, height uint32) []byte {
	var buf bytes.Buffer
	buf.WriteString("\x89PNG\r\n\x1a\n")
	writeChunk := func(typ string, data []byte) {
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(data)))
		buf.Write(lenBuf[:])
		buf.WriteString(typ)
		buf.Write(data)
		crc := crc32.NewIEEE()
		_, _ = crc.Write([]byte(typ))
		_, _ = crc.Write(data)
		var crcBuf [4]byte
		binary.BigEndian.PutUint32(crcBuf[:], crc.Sum32())
		buf.Write(crcBuf[:])
	}
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8
	ihdr[9] = 2
	writeChunk("IHDR", ihdr[:])
	writeChunk("IEND", nil)
	return buf.Bytes()
}

func TestDecodeWallpaperRejectsExcessiveDimensionsBeforeDecode(t *testing.T) {
	t.Parallel()

	var wideBuf bytes.Buffer
	if err := png.Encode(&wideBuf, image.NewRGBA(image.Rect(0, 0, 8500, 16))); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		raw  []byte
	}{
		{name: "real 8500x16 PNG", raw: wideBuf.Bytes()},
		{name: "synthetic 20000x20000 bomb", raw: syntheticWallpaperPNGHeader(20000, 20000)},
		{name: "synthetic 7000x7000 exceeds total pixels", raw: syntheticWallpaperPNGHeader(7000, 7000)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if ent, err := decodeWallpaperEntryGo(tc.raw, true); !errors.Is(err, themes.ErrTooLarge) {
				t.Fatalf("decodeWallpaperEntryGo(%s) = (%+v, %v), want themes.ErrTooLarge", tc.name, ent, err)
			}
			if bmp, err := decodeWallpaperFullGo(tc.raw); !errors.Is(err, themes.ErrTooLarge) {
				t.Fatalf("decodeWallpaperFullGo(%s) = (%+v, %v), want themes.ErrTooLarge", tc.name, bmp, err)
			}
		})
	}
}

func TestWallpaperCacheFullBitmapCapAndRawRelease(t *testing.T) {
	t.Parallel()

	raw := smallValidWallpaperPNG(t)
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(raw)
	}))
	t.Cleanup(srv.Close)

	wc := NewCache()
	const count = wallpaperFullKeep + 3
	urls := make([]string, count)
	for i := range count {
		urls[i] = fmt.Sprintf("%s/sharp-%d.png", srv.URL, i)
		done := make(chan struct{}, 1)
		wc.GetEntry(urls[i], nil, urls[i], true, func() { done <- struct{}{} })
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out loading wallpaper %d", i)
		}
	}

	wc.Mu.Lock()
	fullCount := 0
	for i, u := range urls {
		ent := wc.Entries[u]
		if ent == nil || len(ent.Small) == 0 {
			wc.Mu.Unlock()
			t.Fatalf("wallpaper %d missing lightweight small thumbnail", i)
		}
		if len(ent.Raw) != 0 {
			wc.Mu.Unlock()
			t.Fatalf("wallpaper %d retained %d raw bytes in RAM", i, len(ent.Raw))
		}
		if ent.Bmp != nil {
			fullCount++
		}
	}
	wc.Mu.Unlock()
	if fullCount != wallpaperFullKeep {
		t.Fatalf("retained full bitmaps = %d, want %d", fullCount, wallpaperFullKeep)
	}

	// Returning to an evicted sharp wallpaper re-decodes its full bitmap on demand
	// while keeping total full bitmaps capped at wallpaperFullKeep.
	reloaded := make(chan struct{}, 1)
	ent0, errText := wc.GetEntry(urls[0], nil, urls[0], true, func() { reloaded <- struct{}{} })
	if errText != "" || !wc.HasImage(ent0) {
		t.Fatalf("evicted sharp wallpaper lost thumbnail entry: ent=%v err=%q", ent0, errText)
	}
	select {
	case <-reloaded:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out reloading full-res bitmap for evicted wallpaper")
	}
	if wc.EntryBitmap(ent0) == nil {
		t.Fatal("expected reloaded full-res bitmap for urls[0]")
	}
	wc.Mu.Lock()
	fullAfter := 0
	for _, u := range urls {
		if wc.Entries[u].Bmp != nil {
			fullAfter++
		}
	}
	wc.Mu.Unlock()
	if fullAfter != wallpaperFullKeep {
		t.Fatalf("full bitmaps after reload = %d, want %d", fullAfter, wallpaperFullKeep)
	}

	// Blurred mode (needFull=false) must never retain raw bytes in RAM and still
	// support lazy ensureFull re-fetch when the user later lowers blur to 0.
	blurURL := srv.URL + "/blurred.png"
	blurDone := make(chan struct{}, 1)
	wc.GetEntry(blurURL, nil, blurURL, false, func() { blurDone <- struct{}{} })
	select {
	case <-blurDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out loading blurred wallpaper")
	}
	blurEnt, _ := wc.GetCached(blurURL)
	if blurEnt == nil || wc.EntryBitmap(blurEnt) != nil {
		t.Fatalf("blurred wallpaper unexpectedly decoded full bmp: %+v", blurEnt)
	}
	wc.Mu.Lock()
	blurRawLen := len(blurEnt.Raw)
	wc.Mu.Unlock()
	if blurRawLen != 0 {
		t.Fatalf("blurred wallpaper retained %d raw bytes in RAM, want 0", blurRawLen)
	}

	fullDone := make(chan struct{}, 1)
	wc.EnsureFull(blurEnt, func() { fullDone <- struct{}{} })
	select {
	case <-fullDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out decoding full-res bitmap on blur->0 transition")
	}
	if wc.EntryBitmap(blurEnt) == nil {
		t.Fatal("ensureFull did not populate full-res bitmap")
	}
}

func TestWallpaperCachePreservesErrGenRetryWithCap(t *testing.T) {
	t.Parallel()

	raw := smallValidWallpaperPNG(t)
	wc := NewCache()
	key := "https://example.invalid/retry-cap.png"
	release := make(chan struct{})
	firstDone := make(chan struct{}, 1)

	wc.GetEntry(key, func(context.Context, string) ([]byte, error) {
		<-release
		return nil, context.DeadlineExceeded
	}, key, true, func() { firstDone <- struct{}{} })

	// Abandon in-flight failure via clearError -> errGen advances so stale error is ignored.
	wc.ClearError(key)
	close(release)
	<-firstDone

	retryDone := make(chan struct{}, 1)
	_, errText := wc.GetEntry(key, func(context.Context, string) ([]byte, error) {
		return raw, nil
	}, key, true, func() { retryDone <- struct{}{} })
	if errText != "" {
		t.Fatalf("abandoned error blocked retry: %q", errText)
	}
	select {
	case <-retryDone:
	case <-time.After(5 * time.Second):
		t.Fatal("retry fetch timed out")
	}
	if ent, errText := wc.GetCached(key); !wc.HasImage(ent) || wc.EntryBitmap(ent) == nil || errText != "" {
		t.Fatalf("retry did not populate full wallpaper cleanly: hasImage=%v bmp=%v err=%q", wc.HasImage(ent), wc.EntryBitmap(ent) != nil, errText)
	}
}

func TestWallpaperEnsureFullRebuildsSmallAndBlurWhenRemoteChanges(t *testing.T) {
	t.Parallel()

	landscape := smallValidWallpaperPNG(t) // 320x200
	portraitImg := image.NewRGBA(image.Rect(0, 0, 200, 320))
	for y := range 320 {
		for x := range 200 {
			portraitImg.SetRGBA(x, y, color.RGBA{R: 220, G: 60, B: 40, A: 255})
		}
	}
	var portraitBuf bytes.Buffer
	if err := png.Encode(&portraitBuf, portraitImg); err != nil {
		t.Fatal(err)
	}

	var body atomic.Value
	body.Store(landscape)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(body.Load().([]byte))
	}))
	t.Cleanup(srv.Close)

	wc := NewCache()
	u := srv.URL + "/dynamic.png"
	done := make(chan struct{}, 2)
	wc.GetEntry(u, nil, u, false, func() { done <- struct{}{} })
	<-done

	ent, _ := wc.GetCached(u)
	oldPair := wc.BlurPair(ent, 12)
	if oldPair == nil {
		t.Fatal("expected initial blur pair")
	}
	oldW, oldH := oldPair.Hi.Size()
	if oldW <= oldH {
		t.Fatalf("expected landscape initial blur pair, got %dx%d", oldW, oldH)
	}

	// Remote URL changes to portrait image before blur->0 ensureFull runs.
	body.Store(portraitBuf.Bytes())
	wc.EnsureFull(ent, func() { done <- struct{}{} })
	<-done

	bmp := wc.EntryBitmap(ent)
	if bmp == nil {
		t.Fatal("expected full bitmap after ensureFull")
	}
	bw, bh := bmp.Size()
	wc.Mu.Lock()
	sw, sh := ent.Sw, ent.Sh
	staleCached := len(ent.Blurred)
	wc.Mu.Unlock()
	if (sw > sh) != (bw > bh) {
		t.Fatalf("stale small thumbnail aspect %dx%d does not match rebuilt sharp %dx%d", sw, sh, bw, bh)
	}
	if staleCached != 0 {
		t.Fatalf("stale blurred cache entries = %d, want 0 after remote image change", staleCached)
	}
	newPair := wc.BlurPair(ent, 12)
	if newPair == nil || newPair == oldPair {
		t.Fatal("expected rebuilt blur pair after remote image change")
	}
	nw, nh := newPair.Hi.Size()
	if (nw > nh) != (bw > bh) {
		t.Fatalf("rebuilt blur pair aspect %dx%d does not match sharp %dx%d", nw, nh, bw, bh)
	}
}

func smallValidWallpaperPNG(t *testing.T) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 320, 200))
	for y := range 200 {
		for x := range 320 {
			im.SetRGBA(x, y, color.RGBA{R: byte(x), G: byte(y), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
