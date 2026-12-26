package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/listening"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/internal/themes"
)

// advanceToElapsed steps tt so ctx.Now().Sub(start) equals target exactly
// (accounting for Tester.Advance's trailing 16ms Frame) and fails if drifted.
func advanceToElapsed(t *testing.T, tt *ui.Tester, ctx *ui.Context, start time.Time, target time.Duration) {
	t.Helper()
	const frameStep = 16 * time.Millisecond
	cur := ctx.Now().Sub(start)
	if target < cur {
		t.Fatalf("advanceToElapsed: target %v < current %v", target, cur)
	}
	delta := target - cur
	if delta == 0 {
		return
	}
	if delta < frameStep {
		t.Fatalf("advanceToElapsed: delta %v < frame step %v (cur=%v target=%v)", delta, frameStep, cur, target)
	}
	tt.Advance(delta - frameStep)
	if got := ctx.Now().Sub(start); got != target {
		t.Fatalf("advanceToElapsed: clock landed at %v, want %v", got, target)
	}
}

// TestAstraR2_1_Non16x10CoverCropSidebarContrast reproduces R2-1:
// Non-16:10 viewports (e.g. 1920x800 ultrawide) with wide wallpapers (2048x800
// dark, 2400x800 light) crop different horizontal offsets under Cover fit than
// a fixed 16:10 estimate. Sidebar glass opacity must sample the exact Cover-fit
// sidebar strip for the active viewport so nav contrast stays >= 4.5:1.
func TestAstraR2_1_Non16x10CoverCropSidebarContrast(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name      string
		dark      bool
		imgW      int
		imgH      int
		winW      float32
		winH      float32
		patchX0   int
		patchX1   int
		patchY1   int
		patchCol  color.RGBA
		bgCol     color.RGBA
		wallURL   string
		themeID   string
		themeMode string
	}{
		{
			name: "dark_2048x800_at_1920x800",
			dark: true,
			imgW: 2048,
			imgH: 800,
			winW: 1920,
			winH: 800,
			// Cover crop on 2048x800 -> 1920x800 crops 64px off left/right, so
			// viewport sidebar x=[0,232] sees image x=[64,296].
			patchX0:   64,
			patchX1:   304,
			patchY1:   360,
			patchCol:  color.RGBA{255, 255, 255, 255},
			bgCol:     color.RGBA{0, 0, 0, 255},
			wallURL:   "https://example.invalid/r2-1-2048x800-dark.png",
			themeID:   "r2-1-dark-wide",
			themeMode: "dark",
		},
		{
			name: "light_2400x800_at_1920x800",
			dark: false,
			imgW: 2400,
			imgH: 800,
			winW: 1920,
			winH: 800,
			// Cover crop on 2400x800 -> 1920x800 crops 240px off left/right, so
			// viewport sidebar x=[0,232] sees image x=[240,472].
			patchX0:   240,
			patchX1:   480,
			patchY1:   360,
			patchCol:  color.RGBA{0, 0, 0, 255},
			bgCol:     color.RGBA{255, 255, 255, 255},
			wallURL:   "https://example.invalid/r2-1-2400x800-light.png",
			themeID:   "r2-1-light-wide",
			themeMode: "light",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := image.NewRGBA(image.Rect(0, 0, tc.imgW, tc.imgH))
			for y := range tc.imgH {
				for x := range tc.imgW {
					if x >= tc.patchX0 && x < tc.patchX1 && y < tc.patchY1 {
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

			tt := ui.NewTester(a.View, tc.winW, tc.winH)
			t.Cleanup(tt.Close)
			tt.SetScale(1)
			tt.SetDark(tc.dark)
			tt.Frame()
			tt.Advance(48 * time.Millisecond)

			tok := CompileTokens(&th, tc.dark, s.Color{})
			px := testPixel(t, tt, 150, 130)
			bg := s.RGB(px.R, px.G, px.B)
			if rFg := Contrast(tok.Fg, bg); rFg < 4.5 {
				t.Fatalf("sidebar nav Fg contrast = %.2f < 4.5 (px=%v)", rFg, px)
			}
			if rMuted := Contrast(tok.Muted, bg); rMuted < 4.5 {
				t.Fatalf("sidebar nav Muted contrast = %.2f < 4.5 (px=%v)", rMuted, px)
			}
			if len(tt.OwnedWrites()) > 0 || len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
				t.Fatalf("unexpected reactive diagnostics: owned=%v untracked=%v static=%v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects())
			}
		})
	}
}

// TestAstraR2_2_WallpaperSwitchRetainsSidebarProtection reproduces R2-2:
// Switching from a wallpaper with a localized bright/dark sidebar patch to a
// plain opposing wallpaper must retain sidebar glass opacity protection across
// frame 0, 32ms, 96ms, 200ms, and settled frames while the outgoing patch is
// still visible underneath.
func TestAstraR2_2_WallpaperSwitchRetainsSidebarProtection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name      string
		dark      bool
		patchCol  color.RGBA
		plainCol  color.RGBA
		themeMode string
	}{
		{
			name:      "dark_white_patch_to_black",
			dark:      true,
			patchCol:  color.RGBA{255, 255, 255, 255},
			plainCol:  color.RGBA{0, 0, 0, 255},
			themeMode: "dark",
		},
		{
			name:      "light_black_patch_to_white",
			dark:      false,
			patchCol:  color.RGBA{0, 0, 0, 255},
			plainCol:  color.RGBA{255, 255, 255, 255},
			themeMode: "light",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patchImg := image.NewRGBA(image.Rect(0, 0, 1280, 800))
			plainImg := image.NewRGBA(image.Rect(0, 0, 1280, 800))
			for y := range 800 {
				for x := range 1280 {
					plainImg.SetRGBA(x, y, tc.plainCol)
					if x < 240 && y < 360 {
						patchImg.SetRGBA(x, y, tc.patchCol)
					} else {
						patchImg.SetRGBA(x, y, tc.plainCol)
					}
				}
			}
			var patchBuf, plainBuf bytes.Buffer
			if err := png.Encode(&patchBuf, patchImg); err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(&plainBuf, plainImg); err != nil {
				t.Fatal(err)
			}

			const (
				patchURL = "https://example.invalid/r2-2-patch.png"
				plainURL = "https://example.invalid/r2-2-plain.png"
			)

			a, _ := newTestApp(remoteSettings())
			a.Theme = tc.themeMode
			a.PageMotion = true
			a.FlatBackdrop = true
			a.EdgeFades = false
			a.wallpapers = wallpaperui.NewCache()
			if _, err := a.wallpapers.PutBytes(patchURL, patchBuf.Bytes()); err != nil {
				t.Fatal(err)
			}
			if _, err := a.wallpapers.PutBytes(plainURL, plainBuf.Bytes()); err != nil {
				t.Fatal(err)
			}

			makeTheme := func(id, wallURL string) themes.Theme {
				blur0 := float32(0)
				dim15 := float32(0.15)
				card78 := float32(0.78)
				th := BuiltinThemeByID("default").Clone()
				th.ID = id
				bgCfg := &themes.Background{
					Mode: "image", ImageURL: wallURL, Blur: &blur0, Dim: &dim15, CardOpacity: &card78,
				}
				if tc.dark {
					th.DarkBackground = bgCfg
				} else {
					th.LightBackground = bgCfg
				}
				return th
			}

			thPatch := makeTheme("r2-2-patch-"+tc.name, patchURL)
			thPlain := makeTheme("r2-2-plain-"+tc.name, plainURL)
			a.Store.SaveCustomTheme(thPatch, true, nil)
			a.Store.SaveCustomTheme(thPlain, false, nil)
			a.SyncStore()

			tt := ui.NewTester(a.View, 1280, 800)
			t.Cleanup(tt.Close)
			tt.SetScale(1)
			tt.SetDark(tc.dark)
			tt.Frame()
			tt.Advance(600 * time.Millisecond)

			tok := CompileTokens(&thPlain, tc.dark, s.Color{})

			// Switch patch wallpaper -> plain wallpaper and inspect exact keyframes.
			a.Store.SetActiveTheme(themes.Selection{ThemeID: thPlain.ID})
			a.SyncStore()
			tt.Frame()
			t0 := a.uiCtx().Now()

			for _, target := range []time.Duration{
				0,
				32 * time.Millisecond,
				96 * time.Millisecond,
				200 * time.Millisecond,
				600 * time.Millisecond,
			} {
				advanceToElapsed(t, tt, a.uiCtx(), t0, target)
				px := testPixel(t, tt, 150, 130)
				bg := s.RGB(px.R, px.G, px.B)
				if rFg := Contrast(tok.Fg, bg); rFg < 4.5 {
					t.Fatalf("t=%v: sidebar nav Fg contrast dropped to %.2f < 4.5 (px=%v)", target, rFg, px)
				}
				if rMuted := Contrast(tok.Muted, bg); rMuted < 4.5 {
					t.Fatalf("t=%v: sidebar nav Muted contrast dropped to %.2f < 4.5 (px=%v)", target, rMuted, px)
				}
			}
			if len(tt.OwnedWrites()) > 0 || len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
				t.Fatalf("unexpected reactive diagnostics: owned=%v untracked=%v static=%v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects())
			}
		})
	}
}

// TestAstraR2_3_ThirdCoverInterruptNoColorJump reproduces R2-3:
// Interrupting an A->B crossfade at 230ms with a third distinct cover C, or
// interrupting a dual-layer fade-out (A+B -> Ground) at 32ms with C, must
// preserve the full live blend of both outgoing layers with <= 3 channel delta
// on both Blur=26 and Blur=0 paths.
func TestAstraR2_3_ThirdCoverInterruptNoColorJump(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	blueAPNG := encodeSolidPNG(t, color.RGBA{35, 95, 240, 255})
	greenBPNG := encodeSolidPNG(t, color.RGBA{35, 215, 95, 255})
	blueCPNG := encodeSolidPNG(t, color.RGBA{35, 95, 240, 255})
	const (
		urlA = "https://example.test/r2-3-blue-a/{w}x{h}bb.png"
		urlB = "https://example.test/r2-3-green-b/{w}x{h}bb.png"
		urlC = "https://example.test/r2-3-blue-c/{w}x{h}bb.png"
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
			th.ID = "r2-3-" + name
			th.Background.Blur = ptrFloat32(blur)
			a.Store.SaveCustomTheme(th, true, nil)

			artPosted := make(chan func(), 64)
			a.Art = artwork.NewWith(func(fn func()) { artPosted <- fn }, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				body := blueAPNG
				switch {
				case bytes.Contains([]byte(req.URL.Path), []byte("r2-3-green-b")):
					body = greenBPNG
				case bytes.Contains([]byte(req.URL.Path), []byte("r2-3-blue-c")):
					body = blueCPNG
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"image/png"}},
					Body:       io.NopCloser(bytes.NewReader(body)),
				}, nil
			}))
			a.wallpapers = wallpaperui.NewCache()
			for _, item := range []struct {
				u string
				b []byte
			}{
				{urlA, blueAPNG},
				{urlB, greenBPNG},
				{urlC, blueCPNG},
			} {
				if _, err := a.wallpapers.PutBytes("album:"+item.u, item.b); err != nil {
					t.Fatal(err)
				}
				if blur > 0 {
					if ent, _ := a.wallpapers.GetCached("album:" + item.u); ent != nil {
						a.wallpapers.BlurPair(ent, blur)
					}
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
			maxDiff := func(x, y color.RGBA) int {
				return max(absInt(int(x.R)-int(y.R)), max(absInt(int(x.G)-int(y.G)), absInt(int(x.B)-int(y.B))))
			}

			tracks := []listening.Track{
				{ID: "t-a", Title: "Blue A", Artist: "A", Album: "A", Cover: urlA, Duration: 180 * time.Second},
				{ID: "t-b", Title: "Green B", Artist: "A", Album: "B", Cover: urlB, Duration: 180 * time.Second},
				{ID: "t-c", Title: "Blue C", Artist: "A", Album: "C", Cover: urlC, Duration: 180 * time.Second},
			}
			// Prime sharp art cache once when blur == 0 so transitions start immediately.
			if blur == 0 {
				p.Begin(tracks, listening.Start{Index: 0})
				for idx, id := range []string{"t-a", "t-b", "t-c"} {
					p.Update(listening.Status{ID: id, Index: idx, Playing: true, Duration: 180 * time.Second})
					settle()
				}
				p.Clear()
				settle()
			}

			// Case 1: Blue A settled -> switch to Green B -> at exact 230ms switch to Blue C.
			p.Begin(tracks, listening.Start{Index: 0})
			p.Update(listening.Status{ID: "t-a", Index: 0, Playing: true, Duration: 180 * time.Second})
			settle()

			p.Update(listening.Status{ID: "t-b", Index: 1, Playing: true, Duration: 180 * time.Second})
			drain()
			tt.Frame()
			tStart := a.uiCtx().Now()
			advanceToElapsed(t, tt, a.uiCtx(), tStart, 230*time.Millisecond)
			beforeC := testPixel(t, tt, 620, 380)

			p.Update(listening.Status{ID: "t-c", Index: 2, Playing: true, Duration: 180 * time.Second})
			drain()
			tt.Frame()
			afterC := testPixel(t, tt, 620, 380)
			if d := maxDiff(beforeC, afterC); d > 3 {
				t.Fatalf("case 1 (A->B interrupted at 230ms by C) jumped by %d > 3: before=%v after=%v", d, beforeC, afterC)
			}
			settle()
			settledC := testPixel(t, tt, 620, 380)
			if int(settledC.B)-int(settledC.G) < 8 {
				t.Fatalf("case 1 did not settle to Blue C: got %v", settledC)
			}

			// Case 2: Blue A settled -> switch to Green B -> at 230ms stop (dual-layer fade-out)
			// -> at exact 32ms into dual-layer fade-out start Blue C.
			p.Begin(tracks, listening.Start{Index: 0})
			p.Update(listening.Status{ID: "t-a", Index: 0, Playing: true, Duration: 180 * time.Second})
			settle()

			p.Update(listening.Status{ID: "t-b", Index: 1, Playing: true, Duration: 180 * time.Second})
			drain()
			tt.Frame()
			tCross := a.uiCtx().Now()
			advanceToElapsed(t, tt, a.uiCtx(), tCross, 230*time.Millisecond)

			p.Clear()
			tt.Frame()
			tFade := a.uiCtx().Now()
			advanceToElapsed(t, tt, a.uiCtx(), tFade, 32*time.Millisecond)
			beforeC2 := testPixel(t, tt, 620, 380)

			p.Begin(tracks, listening.Start{Index: 2})
			p.Update(listening.Status{ID: "t-c", Index: 2, Playing: true, Duration: 180 * time.Second})
			drain()
			tt.Frame()
			afterC2 := testPixel(t, tt, 620, 380)
			if d := maxDiff(beforeC2, afterC2); d > 3 {
				t.Fatalf("case 2 (dual-layer fade-out interrupted at 32ms by C) jumped by %d > 3: before=%v after=%v", d, beforeC2, afterC2)
			}
			settle()
			settledC2 := testPixel(t, tt, 620, 380)
			if int(settledC2.B)-int(settledC2.G) < 8 {
				t.Fatalf("case 2 did not settle to Blue C: got %v", settledC2)
			}
			if len(tt.OwnedWrites()) > 0 || len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
				t.Fatalf("unexpected reactive diagnostics: owned=%v untracked=%v static=%v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects())
			}
		})
	}
}

// TestAstraR2_4_RevisitWhileBlocked503DoesNotStickStaleCover reproduces R2-4:
// B (green) visible -> switch to A (first HTTP request blocked) -> switch back
// to B -> switch back to A -> release first request with HTTP 503 while
// subsequent requests return HTTP 200 (blue). Must NOT get stuck on stale green B
// and must load blue A cleanly; also verifies persistent 503 fades to Ground
// with zero redraw retry storm.
func TestAstraR2_4_RevisitWhileBlocked503DoesNotStickStaleCover(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	greenPNG := encodeSolidPNG(t, color.RGBA{35, 215, 95, 255})
	bluePNG := encodeSolidPNG(t, color.RGBA{35, 95, 240, 255})

	for _, tc := range []struct {
		name          string
		retrySucceeds bool
	}{
		{name: "recovers_when_retry_succeeds", retrySucceeds: true},
		{name: "persistent_503_fades_to_ground_no_storm", retrySucceeds: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			urlB := "https://example.test/r2-4-" + tc.name + "-green-b/{w}x{h}bb.png"
			urlA := "https://example.test/r2-4-" + tc.name + "-blue-a/{w}x{h}bb.png"

			firstStarted := make(chan struct{})
			releaseFirst := make(chan struct{})
			var attemptsA atomic.Int32

			a, _ := newTestApp(remoteSettings())
			a.Theme = "dark"
			a.PageMotion = true
			a.FlatBackdrop = true
			a.EdgeFades = false
			a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})

			artPosted := make(chan func(), 64)
			a.Art = artwork.NewWith(func(fn func()) { artPosted <- fn }, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if bytes.Contains([]byte(req.URL.Path), []byte("blue-a")) {
					// Isolate wallpaper's 256px fetch from sidebar mini-player thumbnails
					// so mini-player 64/128px calls never populate PeekBytes early.
					if !bytes.Contains([]byte(req.URL.Path), []byte("256x256")) {
						return &http.Response{
							StatusCode: http.StatusServiceUnavailable,
							Status:     "503 Service Unavailable",
							Body:       io.NopCloser(bytes.NewReader(nil)),
						}, nil
					}
					n := attemptsA.Add(1)
					if n == 1 {
						close(firstStarted)
						<-releaseFirst
						return &http.Response{
							StatusCode: http.StatusServiceUnavailable,
							Status:     "503 Service Unavailable",
							Body:       io.NopCloser(bytes.NewReader(nil)),
						}, nil
					}
					if !tc.retrySucceeds {
						return &http.Response{
							StatusCode: http.StatusServiceUnavailable,
							Status:     "503 Service Unavailable",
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
			if _, err := a.wallpapers.PutBytes("album:"+urlB, greenPNG); err != nil {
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
					time.Sleep(5 * time.Millisecond)
				}
			}

			tracks := []listening.Track{
				{ID: "t-b", Title: "Green B", Artist: "A", Album: "B", Cover: urlB, Duration: 180 * time.Second},
				{ID: "t-a", Title: "Blue A", Artist: "A", Album: "A", Cover: urlA, Duration: 180 * time.Second},
			}

			// 1. Play B (green) and settle.
			p.Begin(tracks, listening.Start{Index: 0})
			p.Update(listening.Status{ID: "t-b", Index: 0, Playing: true, Duration: 180 * time.Second})
			settle()
			greenPx := testPixel(t, tt, 620, 380)
			if int(greenPx.G)-int(greenPx.R) < 12 {
				t.Fatalf("expected green B before race, got %v", greenPx)
			}

			// 2. Switch to A -> wait until attempt #1 is in flight and blocked.
			p.Update(listening.Status{ID: "t-a", Index: 1, Playing: true, Duration: 180 * time.Second})
			tt.Frame()
			select {
			case <-firstStarted:
			case <-time.After(3 * time.Second):
				t.Fatal("first request for A never started")
			}

			// 3. Switch back to B while A's attempt #1 is still blocked.
			p.Update(listening.Status{ID: "t-b", Index: 0, Playing: true, Duration: 180 * time.Second})
			tt.Frame()

			// 4. Switch back to A, then release blocked attempt #1 with HTTP 503.
			p.Update(listening.Status{ID: "t-a", Index: 1, Playing: true, Duration: 180 * time.Second})
			tt.Frame()
			close(releaseFirst)

			// 5. Pump 120 frames + settle.
			for range 120 {
				drain()
				tt.Frame()
				time.Sleep(2 * time.Millisecond)
			}
			settle()
			finalPx := testPixel(t, tt, 620, 380)
			if tc.retrySucceeds {
				if int(finalPx.B)-int(finalPx.G) < 12 {
					ent, errText := a.wallpapers.GetCached("album:" + urlA)
					t.Fatalf("revisited A stuck after blocked 503: px=%v attemptsA=%d hasEnt=%v err=%q", finalPx, attemptsA.Load(), ent != nil, errText)
				}
			} else {
				agDarkGround := CompileTokens(BuiltinThemeByID("album-glass"), true, s.Color{}).Ground
				if absInt(int(finalPx.R)-int(agDarkGround.R)) > 3 ||
					absInt(int(finalPx.G)-int(agDarkGround.G)) > 3 ||
					absInt(int(finalPx.B)-int(agDarkGround.B)) > 3 {
					t.Fatalf("persistent 503 after revisit left stale cover: got %v want Ground %v", finalPx, agDarkGround)
				}
			}
			if got := attemptsA.Load(); got != 2 {
				t.Fatalf("expected exactly 2 attempts for A (initial blocked 503 + single clean retry), got %d", got)
			}
		})
	}
}

// TestAstraR2_5_WallpaperCacheBoundedAuxiliaryMaps reproduces R2-5:
// Visiting 256 distinct successful (or failing) URLs must keep EVERY map field
// inside wallpaperCache strictly bounded (<= wallpaperCacheKeep, or 0 when idle),
// never accumulating per-URL generation tombstones forever.
func TestAstraR2_5_WallpaperCacheBoundedAuxiliaryMaps(t *testing.T) {
	t.Parallel()

	raw := encodeSolidPNG(t, color.RGBA{40, 120, 220, 255})
	wc := wallpaperui.NewCache()

	for i := range 256 {
		key := fmt.Sprintf("album:https://example.invalid/r2-5-ok-%d.png", i)
		wc.ClearError(key)
		done := make(chan struct{}, 1)
		ent, _ := wc.GetEntry(key, func(context.Context, string) ([]byte, error) {
			return raw, nil
		}, key, false, func() {
			select {
			case done <- struct{}{}:
			default:
			}
		})
		if ent == nil {
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatalf("fetch %d timed out", i)
			}
		}
	}

	assertBoundedMaps := func(phase string) {
		t.Helper()
		wc.Mu.Lock()
		defer wc.Mu.Unlock()
		rv := reflect.ValueOf(wc).Elem()
		rt := rv.Type()
		for i := range rt.NumField() {
			f := rv.Field(i)
			if f.Kind() == reflect.Map && f.Len() > wallpaperCacheKeep {
				t.Fatalf("%s: wallpaperCache.%s grew unboundedly to %d > %d", phase, rt.Field(i).Name, f.Len(), wallpaperCacheKeep)
			}
		}
	}
	assertBoundedMaps("after 256 successful URLs")

	// Also verify 256 failing URLs without explicit clearError stay bounded.
	for i := range 256 {
		key := fmt.Sprintf("album:https://example.invalid/r2-5-err-%d.png", i)
		done := make(chan struct{}, 1)
		ent, _ := wc.GetEntry(key, func(context.Context, string) ([]byte, error) {
			return nil, context.DeadlineExceeded
		}, key, false, func() {
			select {
			case done <- struct{}{}:
			default:
			}
		})
		if ent == nil {
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatalf("failing fetch %d timed out", i)
			}
		}
	}
	assertBoundedMaps("after 256 failing URLs")
}
