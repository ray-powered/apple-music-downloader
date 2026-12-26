package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/internal/themes"
)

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

func TestWallpaperEnsureFullFailureDoesNotLoopAndKeepsThumbnail(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var hits atomic.Int32
	var allowSuccess atomic.Bool
	hitCh := make(chan struct{}, 8)
	goodPNG := smallValidWallpaperPNG(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case hitCh <- struct{}{}:
		default:
		}
		if !allowSuccess.Load() {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(goodPNG)
	}))
	t.Cleanup(srv.Close)

	a, _ := newTestApp(mode.DefaultSettings())
	a.ensureSignals()
	a.wallpapers = wallpaperui.NewCache()
	u := srv.URL + "/deleted.png"

	seeded := make(chan struct{})
	a.wallpapers.GetEntryFromBytes(u, goodPNG, false, func() { close(seeded) })
	<-seeded

	ed := a.ensureThemeEditor()
	ed.open = true
	ed.draft = BuiltinThemeByID("default").Clone()
	zero := float32(0)
	ed.draft.Background = &themes.Background{Mode: "image", ImageURL: u, Blur: &zero}

	tt := ui.NewTester(a.wallpaperLayer, 320, 240)
	defer tt.Close()
	tt.Frame()
	select {
	case <-hitCh:
	case <-time.After(3 * time.Second):
		t.Fatal("initial ensureFull HTTP GET never fired")
	}
	deadline := time.After(3 * time.Second)
	for a.wallpaperErrMsg == "" {
		tt.Frame()
		tt.Advance(16 * time.Millisecond)
		select {
		case <-hitCh:
			t.Fatalf("ensureFull failure looped into extra HTTP GET (%d)", hits.Load())
		case <-deadline:
			t.Fatal("timed out waiting for wallpaper error message")
		default:
		}
	}
	// Run extra frames and a short quiet window to confirm no second GET loops.
	for range 10 {
		tt.Frame()
		tt.Advance(16 * time.Millisecond)
	}
	select {
	case <-hitCh:
		t.Fatalf("ensureFull failure triggered extra HTTP GET (%d)", hits.Load())
	case <-time.After(40 * time.Millisecond):
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("ensureFull failure triggered %d HTTP GETs without user interaction, want 1", got)
	}
	if ent, _ := a.wallpapers.GetCached(u); !a.wallpapers.HasSmall(ent) {
		t.Fatal("cached thumbnail was lost after ensureFull 404")
	}

	// Explicit retry via clearError advances errGen and succeeds cleanly.
	allowSuccess.Store(true)
	a.wallpapers.ClearError(u)
	bumpSignal(a.sig.revWallpaper)
	tt.Frame()
	select {
	case <-hitCh:
	case <-time.After(3 * time.Second):
		t.Fatal("explicit retry HTTP GET never fired")
	}
	retryDeadline := time.After(3 * time.Second)
	for {
		tt.Frame()
		tt.Advance(16 * time.Millisecond)
		if ent, _ := a.wallpapers.GetCached(u); a.wallpapers.EntryBitmap(ent) != nil && a.wallpaperErrMsg == "" {
			break
		}
		select {
		case <-retryDeadline:
			t.Fatalf("explicit retry did not converge: bmp=%v err=%q", a.wallpapers.EntryBitmap(func() *wallpaperEntry { e, _ := a.wallpapers.GetCached(u); return e }()) != nil, a.wallpaperErrMsg)
		default:
		}
	}
}

func TestWallpaperBlurToggleMidFlightChangeAndError(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name    string
		success bool
	}{
		{name: "remote image changes while blur moved back >0", success: true},
		{name: "cached fullErr surfaces when blur returns to 0", success: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			portraitImg := image.NewRGBA(image.Rect(0, 0, 200, 320))
			var portraitBuf bytes.Buffer
			if err := png.Encode(&portraitBuf, portraitImg); err != nil {
				t.Fatal(err)
			}
			started := make(chan struct{}, 4)
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				started <- struct{}{}
				<-release
				if tc.success {
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(portraitBuf.Bytes())
				} else {
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()

			a, _ := newTestApp(mode.DefaultSettings())
			a.ensureSignals()
			a.wallpapers = wallpaperui.NewCache()
			wc := a.wallpapers
			u := srv.URL + "/toggle.png"

			seeded := make(chan struct{})
			wc.GetEntryFromBytes(u, smallValidWallpaperPNG(t), false, func() { close(seeded) })
			<-seeded
			ent, _ := wc.GetCached(u)
			wc.BlurPair(ent, 12)
			wc.BlurPair(ent, 0)

			ed := a.ensureThemeEditor()
			ed.open = true
			ed.draft = BuiltinThemeByID("default").Clone()
			blur := float32(12)
			ed.draft.Background = &themes.Background{Mode: "image", ImageURL: u, Blur: &blur}

			tt := ui.NewTester(a.wallpaperLayer, 320, 240)
			defer tt.Close()
			step := func() {
				tt.Frame()
				tt.Advance(16 * time.Millisecond)
			}
			slide := func(b float32) {
				blur = b
				bumpSignal(a.sig.revThemeDraft)
				for range 4 {
					step()
				}
			}

			for range 4 {
				step()
			}
			// Lower blur to 0 to trigger ensureFull, then slide back to 12 mid-flight.
			slide(0)
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("missing ensureFull GET")
			}
			slide(12)
			close(release)

			if tc.success {
				deadline := time.After(3 * time.Second)
				for {
					step()
					wc.Mu.Lock()
					rebuilt := ent.Bmp != nil && ent.Sw < ent.Sh && ent.Blurred[wallpaperui.WallpaperBlurKey(12)] != nil
					wc.Mu.Unlock()
					if rebuilt {
						break
					}
					select {
					case <-deadline:
						wc.Mu.Lock()
						t.Fatalf("mid-flight dynamic change did not rebuild active blur=12: bmp=%v small=%dx%d blur12=%v",
							ent.Bmp != nil, ent.Sw, ent.Sh, ent.Blurred[wallpaperui.WallpaperBlurKey(12)] != nil)
						wc.Mu.Unlock()
					default:
					}
				}
			} else {
				deadline := time.After(3 * time.Second)
				for wc.EntryFullErr(ent) == "" {
					step()
					select {
					case <-deadline:
						t.Fatal("timed out waiting for cached fullErr")
					default:
					}
				}
				// Returning to blur=0 must surface the cached fullErr immediately.
				if a.wallpaperErrFor(u) != "" {
					t.Fatalf("unexpected error while blur=12: %q", a.wallpaperErrFor(u))
				}
				slide(0)
				if a.wallpaperErrFor(u) == "" {
					t.Fatalf("cached fullErr=%q not surfaced when blur returned to 0", wc.EntryFullErr(ent))
				}
				// Moving blur back to >0 must clear the full-only UI error while
				// keeping the cached fullErr so returning to 0 re-surfaces it with 0 GETs.
				slide(12)
				if a.wallpaperErrFor(u) != "" {
					t.Fatalf("stale fullErr remained visible after returning to blur=12: %q", a.wallpaperErrFor(u))
				}
				if wc.EntryFullErr(ent) == "" {
					t.Fatal("cached fullErr should stay recorded across blur>0")
				}
				slide(0)
				if a.wallpaperErrFor(u) == "" {
					t.Fatal("cached fullErr not re-surfaced when blur returned to 0 again")
				}
				if len(started) != 0 {
					t.Fatalf("expected 0 duplicate HTTP GETs across blur toggles, got %d", len(started))
				}
			}
		})
	}
}
