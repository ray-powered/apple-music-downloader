package ui

import (
	"bytes"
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
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/internal/themes"
)

// TestAstraR3_B1_SingleRowSidebarPatchContrast reproduces B1:
// A localized opposing patch sized to a single navigation row (132x34 DIP at
// viewport x=[44,176), y=[116,150)) on wide wallpapers (2048x800 dark and
// 2400x800 light @ 1920x800, Blur 0, Dim 15%, CardOpacity 78%) must never be
// washed out by whole-sidebar percentile filtering and must keep Fg & Muted
// >= 4.5:1 at (150, 130).
func TestAstraR3_B1_SingleRowSidebarPatchContrast(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name      string
		dark      bool
		imgW      int
		imgH      int
		winW      float32
		winH      float32
		cropLeft  int
		patchCol  color.RGBA
		bgCol     color.RGBA
		wallURL   string
		themeID   string
		themeMode string
	}{
		{
			name:      "dark_2048x800_at_1920x800_single_row",
			dark:      true,
			imgW:      2048,
			imgH:      800,
			winW:      1920,
			winH:      800,
			cropLeft:  64, // (2048-1920)/2
			patchCol:  color.RGBA{255, 255, 255, 255},
			bgCol:     color.RGBA{0, 0, 0, 255},
			wallURL:   "https://example.invalid/r3-b1-2048x800-row.png",
			themeID:   "r3-b1-dark-row",
			themeMode: "dark",
		},
		{
			name:      "light_2400x800_at_1920x800_single_row",
			dark:      false,
			imgW:      2400,
			imgH:      800,
			winW:      1920,
			winH:      800,
			cropLeft:  240, // (2400-1920)/2
			patchCol:  color.RGBA{0, 0, 0, 255},
			bgCol:     color.RGBA{255, 255, 255, 255},
			wallURL:   "https://example.invalid/r3-b1-2400x800-row.png",
			themeID:   "r3-b1-light-row",
			themeMode: "light",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := image.NewRGBA(image.Rect(0, 0, tc.imgW, tc.imgH))
			x0, x1 := tc.cropLeft+44, tc.cropLeft+176
			y0, y1 := 116, 150
			for y := range tc.imgH {
				for x := range tc.imgW {
					if x >= x0 && x < x1 && y >= y0 && y < y1 {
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
				t.Fatalf("single-row patch Fg contrast = %.3f < 4.5 (px=%v)", rFg, px)
			}
			if rMuted := Contrast(tok.Muted, bg); rMuted < 4.5 {
				t.Fatalf("single-row patch Muted contrast = %.3f < 4.5 (px=%v)", rMuted, px)
			}
			if len(tt.OwnedWrites()) > 0 || len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
				t.Fatalf("unexpected reactive diagnostics: owned=%v untracked=%v static=%v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects())
			}
		})
	}
}

// TestAstraR3_B2_SharpHoldersDoNotLeakOnBlockedToggle reproduces B2:
// At Blur=0 with B settled and A's fetch blocked, toggling A<->B 32 times must
// keep real artwork cache holders tightly bounded (never leaking to 66) and
// return to baseline (<= 3) once settled.
func TestAstraR3_B2_SharpHoldersDoNotLeakOnBlockedToggle(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	greenPNG := encodeSolidPNG(t, color.RGBA{35, 215, 95, 255})
	bluePNG := encodeSolidPNG(t, color.RGBA{35, 95, 240, 255})
	const (
		urlB = "https://example.test/r3-b2-green-b/{w}x{h}bb.png"
		urlA = "https://example.test/r3-b2-blue-a/{w}x{h}bb.png"
	)

	releaseA := make(chan struct{})
	var released atomic.Bool
	t.Cleanup(func() {
		if released.CompareAndSwap(false, true) {
			close(releaseA)
		}
	})

	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.EdgeFades = false
	sharp := BuiltinThemeByID("album-glass").Clone()
	sharp.ID = "r3-b2-sharp"
	sharp.Background.Blur = ptrFloat32(0)
	a.Store.SaveCustomTheme(sharp, true, nil)

	artPosted := make(chan func(), 128)
	a.Art = artwork.NewWith(func(fn func()) { artPosted <- fn }, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if bytes.Contains([]byte(req.URL.Path), []byte("r3-b2-blue-a")) {
			select {
			case <-releaseA:
			case <-req.Context().Done():
				return nil, req.Context().Err()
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
		}
	}

	tracks := []listening.Track{
		{ID: "t-b", Title: "B", Artist: "A", Album: "B", Cover: urlB, Duration: 180 * time.Second},
		{ID: "t-a", Title: "A", Artist: "A", Album: "A", Cover: urlA, Duration: 180 * time.Second},
	}

	p.Begin(tracks, listening.Start{Index: 0})
	p.Update(listening.Status{ID: "t-b", Index: 0, Playing: true, Duration: 180 * time.Second})
	settle()
	_, baseHolders := activeArtworkHolders(a.Art)

	// Toggle B -> A (blocked) -> B 32 times.
	for i := range 32 {
		p.Update(listening.Status{ID: "t-a", Index: 1, Playing: true, Duration: 180 * time.Second})
		tt.Frame()
		drain()
		_, midHolders := activeArtworkHolders(a.Art)
		if midHolders > baseHolders+4 {
			t.Fatalf("iteration %d (on blocked A): artwork holders leaked to %d (baseline %d)", i, midHolders, baseHolders)
		}
		p.Update(listening.Status{ID: "t-b", Index: 0, Playing: true, Duration: 180 * time.Second})
		tt.Frame()
		drain()
	}

	_, afterToggleHolders := activeArtworkHolders(a.Art)
	if afterToggleHolders > 3 {
		t.Fatalf("after 32 blocked A<->B toggles: artwork holders leaked to %d (want <= 3, baseline %d)", afterToggleHolders, baseHolders)
	}

	// Release A and settle on B -> holders must remain <= 3.
	if released.CompareAndSwap(false, true) {
		close(releaseA)
	}
	settle()
	_, settledHolders := activeArtworkHolders(a.Art)
	if settledHolders > 3 {
		t.Fatalf("after releasing blocked A and settling: artwork holders leaked to %d (want <= 3)", settledHolders)
	}
}

// TestAstraR3_1_RepeatedAlternatingInterruptsZeroJump reproduces R3-1:
// Alternating A <-> B 12 times at 155ms intervals must merge duplicate outgoing
// sources rather than filling and evicting 4 slots, keeping max adjacent channel
// delta <= 2 on both Blur=26 and Blur=0 paths.
func TestAstraR3_1_RepeatedAlternatingInterruptsZeroJump(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	bluePNG := encodeSolidPNG(t, color.RGBA{35, 95, 240, 255})
	greenPNG := encodeSolidPNG(t, color.RGBA{35, 215, 95, 255})
	const (
		urlA = "https://example.test/r3-1-blue-a/{w}x{h}bb.png"
		urlB = "https://example.test/r3-1-green-b/{w}x{h}bb.png"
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
			th.ID = "r3-1-" + name
			th.Background.Blur = ptrFloat32(blur)
			a.Store.SaveCustomTheme(th, true, nil)

			artPosted := make(chan func(), 64)
			a.Art = artwork.NewWith(func(fn func()) { artPosted <- fn }, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				body := bluePNG
				if bytes.Contains([]byte(req.URL.Path), []byte("r3-1-green-b")) {
					body = greenPNG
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
			}{{urlA, bluePNG}, {urlB, greenPNG}} {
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
			}
			// Prime sharp art cache once so every alternation starts immediately.
			if blur == 0 {
				p.Begin(tracks, listening.Start{Index: 0})
				p.Update(listening.Status{ID: "t-a", Index: 0, Playing: true, Duration: 180 * time.Second})
				settle()
				p.Update(listening.Status{ID: "t-b", Index: 1, Playing: true, Duration: 180 * time.Second})
				settle()
			}

			p.Begin(tracks, listening.Start{Index: 0})
			p.Update(listening.Status{ID: "t-a", Index: 0, Playing: true, Duration: 180 * time.Second})
			settle()

			maxJump := 0
			for step := 1; step <= 12; step++ {
				idx := step % 2
				id := "t-a"
				if idx == 1 {
					id = "t-b"
				}
				before := testPixel(t, tt, 620, 380)
				p.Update(listening.Status{ID: id, Index: idx, Playing: true, Duration: 180 * time.Second})
				drain()
				tt.Frame()
				after := testPixel(t, tt, 620, 380)
				if d := maxDiff(before, after); d > maxJump {
					maxJump = d
				}
				if d := maxDiff(before, after); d > 2 {
					t.Fatalf("alternation step %d jumped by %d > 2: before=%v after=%v", step, d, before, after)
				}
				t0 := a.uiCtx().Now()
				advanceToElapsed(t, tt, a.uiCtx(), t0, 155*time.Millisecond)
			}
			t.Logf("%s: max jump across 12 alternating 155ms switches = %d", name, maxJump)
		})
	}
}
