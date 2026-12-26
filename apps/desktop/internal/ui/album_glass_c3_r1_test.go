package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/testkit"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/internal/themes"
)

// TestAstraR1_1_LocalizedSidebarBrightSpotContrast reproduces R1-1:
// A 1280x800 black wallpaper with a localized 240x360 pure-white patch in the
// top-left sidebar region (8.4% of total area, below the whole-image 90th
// percentile) under Dark mode, Blur 0, Dim 15%, CardOpacity 78% must lift
// sidebar frosted opacity so navigation text at (150, 130) maintains >= 4.5:1
// contrast for both Fg and Muted.
func TestAstraR1_1_LocalizedSidebarBrightSpotContrast(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name      string
		dark      bool
		patchCol  color.RGBA
		bgCol     color.RGBA
		wallURL   string
		themeID   string
		themeMode string
	}{
		{
			name:      "dark_top_left_white_patch",
			dark:      true,
			patchCol:  color.RGBA{255, 255, 255, 255},
			bgCol:     color.RGBA{0, 0, 0, 255},
			wallURL:   "https://example.invalid/sidebar-patch-dark.png",
			themeID:   "r1-1-sidebar-spot-dark",
			themeMode: "dark",
		},
		{
			name:      "light_top_left_black_patch",
			dark:      false,
			patchCol:  color.RGBA{0, 0, 0, 255},
			bgCol:     color.RGBA{255, 255, 255, 255},
			wallURL:   "https://example.invalid/sidebar-patch-light.png",
			themeID:   "r1-1-sidebar-spot-light",
			themeMode: "light",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := image.NewRGBA(image.Rect(0, 0, 1280, 800))
			for y := range 800 {
				for x := range 1280 {
					if x < 240 && y < 360 {
						img.SetRGBA(x, y, tc.patchCol)
					} else {
						img.SetRGBA(x, y, tc.bgCol)
					}
				}
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				t.Fatal(err)
			}

			a, _ := newTestApp(remoteSettings())
			a.Theme = tc.themeMode
			a.FlatBackdrop = true
			a.EdgeFades = false
			a.wallpapers = wallpaperui.NewCache()
			if _, err := a.wallpapers.PutBytes(tc.wallURL, buf.Bytes()); err != nil {
				t.Fatal(err)
			}
			blur0 := float32(0)
			dim15 := float32(0.15)
			card78 := float32(0.78)
			th := BuiltinThemeByID("default").Clone()
			th.ID = tc.themeID
			bgCfg := &themes.Background{
				Mode: "image", ImageURL: tc.wallURL, Blur: &blur0, Dim: &dim15, CardOpacity: &card78,
			}
			if tc.dark {
				th.DarkBackground = bgCfg
			} else {
				th.LightBackground = bgCfg
			}
			a.Store.SaveCustomTheme(th, true, nil)
			a.SyncStore()

			tt := ui.NewTester(a.View, 1280, 800)
			t.Cleanup(tt.Close)
			tt.SetScale(1)
			tt.SetDark(tc.dark)
			tt.Frame()
			tt.Advance(60 * time.Millisecond)

			tok := CompileTokens(&th, tc.dark, s.Color{})
			px := testPixel(t, tt, 150, 130)
			bg := s.RGB(px.R, px.G, px.B)
			if rFg := Contrast(tok.Fg, bg); rFg < 4.5 {
				t.Fatalf("sidebar nav Fg contrast over localized patch = %.2f < 4.5 (px=%v)", rFg, px)
			}
			if rMuted := Contrast(tok.Muted, bg); rMuted < 4.5 {
				t.Fatalf("sidebar nav Muted contrast over localized patch = %.2f < 4.5 (px=%v)", rMuted, px)
			}
			if len(tt.OwnedWrites()) > 0 || len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
				t.Fatalf("unexpected reactive diagnostics: owned=%v untracked=%v static=%v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects())
			}
		})
	}
}

// TestAstraR1_2_SharpReplayRetainsAdaptiveVeil reproduces R1-2:
// On Dark Album Glass with Blur=0 and a pure-white cover, stopping playback
// and replaying the same cached cover must retain the adaptive veil dim
// (never letting heldSigRef's watcher overwrite pending.ent with nil).
func TestAstraR1_2_SharpReplayRetainsAdaptiveVeil(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	whitePNG := encodeSolidPNG(t, color.RGBA{255, 255, 255, 255})
	const whiteURL = "https://example.test/r1-2-white/{w}x{h}bb.png"

	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.EdgeFades = false

	sharp := BuiltinThemeByID("album-glass").Clone()
	sharp.ID = "r1-2-sharp-album-glass"
	sharp.Background.Blur = ptrFloat32(0)
	a.Store.SaveCustomTheme(sharp, true, nil)

	artPosted := make(chan func(), 64)
	a.Art = artwork.NewWith(func(fn func()) { artPosted <- fn }, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"image/png"}},
			Body:       io.NopCloser(bytes.NewReader(whitePNG)),
		}, nil
	}))
	a.wallpapers = wallpaperui.NewCache()
	if _, err := a.wallpapers.PutBytes("album:"+whiteURL, whitePNG); err != nil {
		t.Fatal(err)
	}

	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	a.SyncStore()

	tt := ui.NewTester(a.View, 640, 400)
	t.Cleanup(tt.Close)
	tt.SetScale(1)
	tt.SetDark(true)
	tt.Frame()

	drainAndSettle := func() {
		for range 12 {
			for {
				select {
				case fn := <-artPosted:
					fn()
				default:
					goto drained
				}
			}
		drained:
			tt.Advance(80 * time.Millisecond)
		}
	}

	tracks := []listening.Track{{
		ID: "t-white", Title: "White", Artist: "Artist", Album: "White", Cover: whiteURL, Duration: 180 * time.Second,
	}}
	tok := CompileTokens(&sharp, true, s.Color{})

	// First play -> settle -> adaptive veil protects Fg and Muted.
	p.Begin(tracks, listening.Start{Index: 0})
	p.Update(listening.Status{ID: "t-white", Index: 0, Playing: true, Duration: 180 * time.Second})
	drainAndSettle()
	firstPx := testPixel(t, tt, 620, 380)
	if r := Contrast(tok.Muted, s.RGB(firstPx.R, firstPx.G, firstPx.B)); r < 4.5 {
		t.Fatalf("first sharp play Muted contrast = %.2f < 4.5 (px=%v)", r, firstPx)
	}

	// Stop playback -> fade back to Ground.
	p.Clear()
	drainAndSettle()

	// Replay the same cached white cover -> adaptive veil MUST stay intact.
	p.Begin(tracks, listening.Start{Index: 0})
	p.Update(listening.Status{ID: "t-white", Index: 0, Playing: true, Duration: 180 * time.Second})
	drainAndSettle()
	replayPx := testPixel(t, tt, 620, 380)
	replayBg := s.RGB(replayPx.R, replayPx.G, replayPx.B)
	if rFg := Contrast(tok.Fg, replayBg); rFg < 4.5 {
		t.Fatalf("replayed sharp white cover Fg contrast dropped to %.2f < 4.5 (first=%v replay=%v)", rFg, firstPx, replayPx)
	}
	if rMuted := Contrast(tok.Muted, replayBg); rMuted < 4.5 {
		t.Fatalf("replayed sharp white cover Muted contrast dropped to %.2f < 4.5 (first=%v replay=%v)", rMuted, firstPx, replayPx)
	}
	if len(tt.OwnedWrites()) > 0 || len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("unexpected reactive diagnostics: owned=%v untracked=%v static=%v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects())
	}
}

// TestAstraR1_3_BrightToDarkCrossfadeNoBrightFlash reproduces R1-3:
// Switching from a pure-white cover to a pure-black cover on Dark Album Glass
// must keep adaptive veil protection synced with the live blend across every
// frame (t=0, 32ms, 96ms, settled) without prematurely dropping the veil.
func TestAstraR1_3_BrightToDarkCrossfadeNoBrightFlash(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	whitePNG := encodeSolidPNG(t, color.RGBA{255, 255, 255, 255})
	blackPNG := encodeSolidPNG(t, color.RGBA{0, 0, 0, 255})
	const (
		whiteURL = "https://example.test/r1-3-white/{w}x{h}bb.png"
		blackURL = "https://example.test/r1-3-black/{w}x{h}bb.png"
	)

	for _, blur := range []float32{26, 0} {
		name := "blur26"
		if blur == 0 {
			name = "blur0"
		}
		t.Run(name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			a.Theme = "dark"
			a.PageMotion = true
			a.FlatBackdrop = true
			a.EdgeFades = false

			th := BuiltinThemeByID("album-glass").Clone()
			th.ID = "r1-3-" + name
			th.Background.Blur = ptrFloat32(blur)
			a.Store.SaveCustomTheme(th, true, nil)

			artPosted := make(chan func(), 64)
			a.Art = artwork.NewWith(func(fn func()) { artPosted <- fn }, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				body := whitePNG
				if bytes.Contains([]byte(req.URL.Path), []byte("r1-3-black")) {
					body = blackPNG
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"image/png"}},
					Body:       io.NopCloser(bytes.NewReader(body)),
				}, nil
			}))
			a.wallpapers = wallpaperui.NewCache()
			if _, err := a.wallpapers.PutBytes("album:"+whiteURL, whitePNG); err != nil {
				t.Fatal(err)
			}
			if _, err := a.wallpapers.PutBytes("album:"+blackURL, blackPNG); err != nil {
				t.Fatal(err)
			}

			p := NewPlayback()
			p.Available.Set(true)
			a.Player = p
			a.SyncStore()

			tt := ui.NewTester(a.View, 640, 400)
			t.Cleanup(tt.Close)
			tt.SetScale(1)
			tt.SetDark(true)
			tt.Frame()

			drain := func() {
				for {
					select {
					case fn := <-artPosted:
						fn()
					default:
						return
					}
				}
			}
			settle := func() {
				for range 12 {
					drain()
					tt.Advance(80 * time.Millisecond)
				}
			}

			tracks := []listening.Track{
				{ID: "t-white", Title: "White", Artist: "A", Album: "W", Cover: whiteURL, Duration: 180 * time.Second},
				{ID: "t-black", Title: "Black", Artist: "A", Album: "B", Cover: blackURL, Duration: 180 * time.Second},
			}
			p.Begin(tracks, listening.Start{Index: 0})
			p.Update(listening.Status{ID: "t-white", Index: 0, Playing: true, Duration: 180 * time.Second})
			settle()

			tok := CompileTokens(&th, true, s.Color{})
			basePx := testPixel(t, tt, 620, 380)

			// Switch White -> Black and inspect exact keyframes t=0, 32ms, 96ms, 200ms, 600ms.
			p.Update(listening.Status{ID: "t-black", Index: 1, Playing: true, Duration: 180 * time.Second})
			drain()
			tt.Frame()
			t0 := a.uiCtx().Now()
			prevR := int(basePx.R)
			targets := []time.Duration{0, 32 * time.Millisecond, 96 * time.Millisecond, 200 * time.Millisecond, 600 * time.Millisecond}
			for i, target := range targets {
				advanceToElapsed(t, tt, a.uiCtx(), t0, target)
				drain()
				px := testPixel(t, tt, 620, 380)
				bg := s.RGB(px.R, px.G, px.B)
				if rFg := Contrast(tok.Fg, bg); rFg < 4.5 {
					t.Fatalf("step %d (t=%v): Fg contrast = %.2f < 4.5 (px=%v, base=%v)", i, target, rFg, px, basePx)
				}
				if rMuted := Contrast(tok.Muted, bg); rMuted < 4.5 {
					t.Fatalf("step %d (t=%v): Muted contrast = %.2f < 4.5 (px=%v, base=%v)", i, target, rMuted, px, basePx)
				}
				if int(px.R) > prevR+3 {
					t.Fatalf("step %d (t=%v): bright flash detected switching white->black (R jumped %d -> %d, px=%v, base=%v)", i, target, prevR, px.R, px, basePx)
				}
				prevR = int(px.R)
			}
			if len(tt.OwnedWrites()) > 0 || len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
				t.Fatalf("unexpected reactive diagnostics: owned=%v untracked=%v static=%v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects())
			}
		})
	}
}

// TestAstraR1_4_InterruptedFadeContinuity reproduces R1-4:
// Interrupting a reveal, a crossfade, or a fade-out must preserve visual
// continuity without jumping back to full strength or snapping out the fading layer
// on both Blur>0 and Blur=0 paths.
func TestAstraR1_4_InterruptedFadeContinuity(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	bluePNG := encodeSolidPNG(t, color.RGBA{35, 95, 240, 255})
	greenPNG := encodeSolidPNG(t, color.RGBA{35, 215, 95, 255})
	const (
		blueURL  = "https://example.test/r1-4-blue/{w}x{h}bb.png"
		greenURL = "https://example.test/r1-4-green/{w}x{h}bb.png"
	)

	for _, blur := range []float32{26, 0} {
		name := "blur26"
		if blur == 0 {
			name = "blur0"
		}
		t.Run(name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			a.Theme = "dark"
			a.PageMotion = true
			a.FlatBackdrop = true
			a.EdgeFades = false

			th := BuiltinThemeByID("album-glass").Clone()
			th.ID = "r1-4-" + name
			th.Background.Blur = ptrFloat32(blur)
			a.Store.SaveCustomTheme(th, true, nil)

			artPosted := make(chan func(), 64)
			a.Art = artwork.NewWith(func(fn func()) { artPosted <- fn }, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				body := bluePNG
				if bytes.Contains([]byte(req.URL.Path), []byte("r1-4-green")) {
					body = greenPNG
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"image/png"}},
					Body:       io.NopCloser(bytes.NewReader(body)),
				}, nil
			}))
			a.wallpapers = wallpaperui.NewCache()
			if _, err := a.wallpapers.PutBytes("album:"+blueURL, bluePNG); err != nil {
				t.Fatal(err)
			}
			if _, err := a.wallpapers.PutBytes("album:"+greenURL, greenPNG); err != nil {
				t.Fatal(err)
			}
			// Pre-warm blur pairs so async blur build never delays reveal/crossfade start.
			if blur > 0 {
				if ent, _ := a.wallpapers.GetCached("album:" + blueURL); ent != nil {
					a.wallpapers.BlurPair(ent, blur)
				}
				if ent, _ := a.wallpapers.GetCached("album:" + greenURL); ent != nil {
					a.wallpapers.BlurPair(ent, blur)
				}
			}

			p := NewPlayback()
			p.Available.Set(true)
			a.Player = p
			a.SyncStore()

			tt := ui.NewTester(a.View, 640, 400)
			t.Cleanup(tt.Close)
			tt.SetScale(1)
			tt.SetDark(true)
			tt.Frame()

			drain := func() {
				for {
					select {
					case fn := <-artPosted:
						fn()
					default:
						return
					}
				}
			}
			settle := func() {
				for range 12 {
					drain()
					tt.Advance(80 * time.Millisecond)
				}
			}
			maxDiff := func(a, b color.RGBA) int {
				return max(absInt(int(a.R)-int(b.R)), max(absInt(int(a.G)-int(b.G)), absInt(int(a.B)-int(b.B))))
			}

			tracks := []listening.Track{
				{ID: "t-blue", Title: "Blue", Artist: "A", Album: "B", Cover: blueURL, Duration: 180 * time.Second},
				{ID: "t-green", Title: "Green", Artist: "A", Album: "G", Cover: greenURL, Duration: 180 * time.Second},
			}
			// Prime sharp art cache once when blur==0 so interrupts start immediately.
			if blur == 0 {
				p.Begin(tracks, listening.Start{Index: 0})
				p.Update(listening.Status{ID: "t-blue", Index: 0, Playing: true, Duration: 180 * time.Second})
				settle()
				p.Update(listening.Status{ID: "t-green", Index: 1, Playing: true, Duration: 180 * time.Second})
				settle()
				p.Clear()
				settle()
			}

			// Case 1: Stop playback 32ms into revealing Green -> must not jump to full Green.
			p.Begin(tracks, listening.Start{Index: 1})
			p.Update(listening.Status{ID: "t-green", Index: 1, Playing: true, Duration: 180 * time.Second})
			drain()
			tt.Frame()
			tRev := a.uiCtx().Now()
			advanceToElapsed(t, tt, a.uiCtx(), tRev, 32*time.Millisecond)
			beforeStopReveal := testPixel(t, tt, 620, 380)
			p.Clear()
			tt.Frame()
			afterStopReveal := testPixel(t, tt, 620, 380)
			if int(afterStopReveal.G) > int(beforeStopReveal.G)+3 || maxDiff(beforeStopReveal, afterStopReveal) > 4 {
				t.Fatalf("stop mid-reveal jumped: before=%v after=%v", beforeStopReveal, afterStopReveal)
			}
			settle()

			// Case 2: Blue settled -> switch to Green -> 64ms into crossfade stop playback.
			// Must fade out smoothly from the live blue/green mix without snapping to full Green.
			p.Begin(tracks, listening.Start{Index: 0})
			p.Update(listening.Status{ID: "t-blue", Index: 0, Playing: true, Duration: 180 * time.Second})
			settle()
			p.Update(listening.Status{ID: "t-green", Index: 1, Playing: true, Duration: 180 * time.Second})
			drain()
			tt.Frame()
			tCross := a.uiCtx().Now()
			advanceToElapsed(t, tt, a.uiCtx(), tCross, 64*time.Millisecond)
			beforeStopCross := testPixel(t, tt, 620, 380)
			p.Clear()
			tt.Frame()
			afterStopCross := testPixel(t, tt, 620, 380)
			if maxDiff(beforeStopCross, afterStopCross) > 5 {
				t.Fatalf("stop mid-crossfade snapped: before=%v after=%v", beforeStopCross, afterStopCross)
			}
			settle()

			// Case 3: Green settled -> stop playback -> 96ms into fade-out start Blue.
			// Must crossfade from the partially-faded Green without dropping Green on frame 0.
			p.Begin(tracks, listening.Start{Index: 1})
			p.Update(listening.Status{ID: "t-green", Index: 1, Playing: true, Duration: 180 * time.Second})
			settle()
			p.Clear()
			tt.Frame()
			tOut := a.uiCtx().Now()
			advanceToElapsed(t, tt, a.uiCtx(), tOut, 96*time.Millisecond)
			beforePlayNew := testPixel(t, tt, 620, 380)
			p.Begin(tracks, listening.Start{Index: 0})
			p.Update(listening.Status{ID: "t-blue", Index: 0, Playing: true, Duration: 180 * time.Second})
			drain()
			tt.Frame()
			afterPlayNew := testPixel(t, tt, 620, 380)
			if maxDiff(beforePlayNew, afterPlayNew) > 5 {
				t.Fatalf("play new track mid-fade-out dropped outgoing cover: before=%v after=%v", beforePlayNew, afterPlayNew)
			}
			settle()
			finalBlue := testPixel(t, tt, 620, 380)
			if int(finalBlue.B)-int(finalBlue.G) < 8 {
				t.Fatalf("expected final settled blue after mid-fade-out switch, got %v", finalBlue)
			}
			if len(tt.OwnedWrites()) > 0 || len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
				t.Fatalf("unexpected reactive diagnostics: owned=%v untracked=%v static=%v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects())
			}
		})
	}
}

// TestAstraR1_5_AlbumCoverFetch404FadesToGroundAndRecovers reproduces R1-5:
// Switching from a loaded green cover to a track whose artwork returns HTTP 404
// must fade out the stale green cover back to Ground rather than sticking on
// green forever, and switching away & back after recovery must load cleanly.
func TestAstraR1_5_AlbumCoverFetch404FadesToGroundAndRecovers(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	greenPNG := encodeSolidPNG(t, color.RGBA{35, 215, 95, 255})
	bluePNG := encodeSolidPNG(t, color.RGBA{35, 95, 240, 255})
	const (
		greenURL = "https://example.test/r1-5-green/{w}x{h}bb.png"
		failURL  = "https://example.test/r1-5-missing/{w}x{h}bb.png"
	)

	var failMissing atomic.Bool
	failMissing.Store(true)

	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.EdgeFades = false
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})

	artPosted := make(chan func(), 64)
	a.Art = artwork.NewWith(func(fn func()) { artPosted <- fn }, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if bytes.Contains([]byte(req.URL.Path), []byte("r1-5-missing")) {
			if failMissing.Load() {
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Status:     "404 Not Found",
					Body:       io.NopCloser(bytes.NewReader(nil)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/png"}},
				Body:       io.NopCloser(bytes.NewReader(bluePNG)),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"image/png"}},
			Body:       io.NopCloser(bytes.NewReader(greenPNG)),
		}, nil
	}))
	a.wallpapers = wallpaperui.NewCache()
	if _, err := a.wallpapers.PutBytes("album:"+greenURL, greenPNG); err != nil {
		t.Fatal(err)
	}

	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	a.SyncStore()

	tt := ui.NewTester(a.View, 640, 400)
	t.Cleanup(tt.Close)
	tt.SetScale(1)
	tt.SetDark(true)
	tt.Frame()

	settle := func() {
		for range 12 {
			for {
				select {
				case fn := <-artPosted:
					fn()
				default:
					goto drained
				}
			}
		drained:
			tt.Advance(80 * time.Millisecond)
			time.Sleep(5 * time.Millisecond)
		}
	}

	tracks := []listening.Track{
		{ID: "t-green", Title: "Green", Artist: "A", Album: "G", Cover: greenURL, Duration: 180 * time.Second},
		{ID: "t-missing", Title: "Missing", Artist: "A", Album: "M", Cover: failURL, Duration: 180 * time.Second},
	}

	// 1. Play Green track -> green wallpaper visible.
	p.Begin(tracks, listening.Start{Index: 0})
	p.Update(listening.Status{ID: "t-green", Index: 0, Playing: true, Duration: 180 * time.Second})
	settle()
	greenPx := testPixel(t, tt, 620, 380)
	if int(greenPx.G)-int(greenPx.R) < 12 {
		t.Fatalf("expected green wallpaper before 404 switch, got %v", greenPx)
	}

	// 2. Switch to Missing track (HTTP 404) -> stale green wallpaper MUST fade to Ground.
	p.Update(listening.Status{ID: "t-missing", Index: 1, Playing: true, Duration: 180 * time.Second})
	settle()
	agDarkGround := CompileTokens(BuiltinThemeByID("album-glass"), true, s.Color{}).Ground
	after404Px := testPixel(t, tt, 620, 380)
	if absInt(int(after404Px.R)-int(agDarkGround.R)) > 3 ||
		absInt(int(after404Px.G)-int(agDarkGround.G)) > 3 ||
		absInt(int(after404Px.B)-int(agDarkGround.B)) > 3 {
		t.Fatalf("after switching to 404 cover, canvas remained stuck on stale cover: got %v want Ground %v", after404Px, agDarkGround)
	}

	// 3. Server recovers -> switching back to Green then returning to Missing retries and loads Blue.
	failMissing.Store(false)
	p.Update(listening.Status{ID: "t-green", Index: 0, Playing: true, Duration: 180 * time.Second})
	settle()
	p.Update(listening.Status{ID: "t-missing", Index: 1, Playing: true, Duration: 180 * time.Second})
	settle()
	recoveredPx := testPixel(t, tt, 620, 380)
	if int(recoveredPx.B)-int(recoveredPx.R) < 12 {
		t.Fatalf("after 404 recovery and track revisit, expected blue wallpaper, got %v", recoveredPx)
	}
	if len(tt.OwnedWrites()) > 0 || len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("unexpected reactive diagnostics: owned=%v untracked=%v static=%v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects())
	}
}

// TestAstraR1_5_AlbumCover503RetryAfterRevisitNoRepaintStorm covers the 503
// transient-failure lifecycle: staying on a 503 album cover across continuous
// repaints must not trigger a retry storm (attempts == 1), while leaving the
// album and revisiting it later must retry and populate the cache cleanly.
func TestAstraR1_5_AlbumCover503RetryAfterRevisitNoRepaintStorm(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var body bytes.Buffer
	if err := png.Encode(&body, image.NewRGBA(image.Rect(0, 0, 48, 48))); err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	rt := testkit.Override(nil, map[string]http.HandlerFunc{"GET /": func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/0.png" && attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(body.Bytes())
	}})

	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenAlbum
	a.Art = artwork.NewWith(func(func()) {}, rt)
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	a.Sync()
	wc := wallpaperui.NewCache()
	a.wallpapers = wc
	tt := ui.NewTester(a.wallpaperLayer, 128, 96)
	t.Cleanup(tt.Close)

	for i := 0; i <= wallpaperCacheKeep+2; i++ {
		url := fmt.Sprintf("https://art.invalid/%d.png", i%(wallpaperCacheKeep+2))
		key := "album:" + url
		a.Store.Search.Album.Album.ArtworkURL = url
		bumpSignal(a.sig.revAlbum)
		tt.Frame()
		var good bool
		for range 500 {
			tt.Frame()
			wc.Mu.Lock()
			ent := wc.Entries[key]
			_, pending := wc.Inflight[key]
			wc.Mu.Unlock()
			good = ent != nil && ent.Err == ""
			if !pending && (good || (i == 0 && attempts.Load() > 0)) {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if i == 0 {
			// Continuous repaints while staying on the failed album must not re-fetch.
			for range 60 {
				tt.Frame()
			}
			if got := attempts.Load(); got != 1 {
				t.Fatalf("continuous redraws on 503 album triggered retry storm: attempts=%d want 1", got)
			}
		} else if !good {
			t.Fatalf("visit %d (%s) unavailable after revisit; first album requests=%d", i, key, attempts.Load())
		}
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected exactly 2 requests to 0.png (initial 503 + single retry on revisit), got %d", got)
	}
}
