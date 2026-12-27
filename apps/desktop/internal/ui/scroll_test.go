package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"amdl/apps/desktop/internal/mode"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/internal/client"
	"amdl/internal/testwait"
	"amdl/internal/themes"
)

// A view opened before the GPU is ready can switch from the CPU mask
// to the normal compositing shader at any scroll position. Check the
// whole falloff, including a partially revealed edge, on both scales.
func TestScrollFadeDuringGPUPreparation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	const height = 120
	for _, edges := range [][2]float32{{0, scrollFade}, {scrollFade, 0}, {7.25, scrollFade}, {scrollFade, scrollFade}} {
		top, bottom := edges[0], edges[1]
		tt := stillTester(func() {
			ui.Current().Root().Style(s.Background(s.RGB(0, 0, 0)))
			ui.Row().Children(func() {
				stripe := func() ui.Element {
					return ui.Box().Style(s.Width(12), s.Height(height), s.Background(s.RGB(255, 255, 255)))
				}
				stripe().Mask(uikit.ScrollEdgeMask(height, top, bottom))
				v := uikit.EdgeFade.NewValues()
				v.Float(uikit.EdgeFadeTop, top).Float(uikit.EdgeFadeBottom, bottom)
				stripe().Effect(uikit.EdgeFade.Effect(shader.Options{Values: v}))
			})
		}, 24, height)
		t.Cleanup(tt.Close)
		for _, scale := range []float32{1, 2} {
			tt.SetScale(scale)
			tt.Frame()
			img := testImage(t, tt)
			for y := 0; y < img.Bounds().Dy(); y++ {
				a, b := int(img.RGBAAt(int(6*scale), y).R), int(img.RGBAAt(int(18*scale), y).R)
				if d := a - b; d < -4 || d > 4 || (y == int(56*scale) && a != 255) {
					t.Fatalf("edges %v at %gx, row %d: mask %d, shader %d", edges, scale, y, a, b)
				}
			}
		}
	}
}

func TestToolbarGlassStaysAboveList(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	checkToolbarList(t, 0, 0)
}

func TestToolbarGlassRevealsAcrossCoverGap(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	checkToolbarList(t, appleGridTopInset("albums"), 0)
}

func TestQueueGlassRevealsAcrossCoverGap(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	checkToolbarList(t, queueListTopInset, uikit.QueueRowPadY)
}

func checkToolbarList(t *testing.T, inset, rowPad float32) {
	t.Helper()
	a, _ := newTestApp(remoteSettings())
	a.EdgeFades = true
	a.ensureSignals()
	st := ui.NewScrollState()
	var clicked int
	tt := ui.NewTester(func() {
		c := ui.Current()
		a.syncTheme(c)
		ui.OnCleanup(func() { a.forgetTheme(c) })
		c.Root().Style(s.Background(adaptiveInk.Ground))
		rows := ui.NewSignalFunc([]int{1, 2, 3, 4, 5}, nil)
		ui.Box().Style(s.MarginTop(50), s.Height(160), s.Width(160)).Children(func() {
			glass := toolbarGlass{inset: inset}
			l := ui.List(rows, func(v int) int { return v }, func(v int, r ui.ListRow) {
				glass.track(r)
				r.Element().OnClick(func() { clicked = v })
				ui.Box().Style(s.Width(s.Fill), s.MarginTop(rowPad), s.Height(64-rowPad), s.Background(s.RGB(225, 55, 50)))
			}).RowHeight(64)
			sc := l.Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0)).TrackScroll(st)
			a.toolbarListEdges(sc, st, uitheme.ScrollFadeGrid, &glass)
		})
	}, 160, 210)
	defer tt.Close()
	for _, scale := range []int{1, 2} {
		tt.SetScale(float32(scale))
		st.ScrollTo(0, 0)
		tt.Frame()
		tt.Frame()
		start := testImage(t, tt)
		const edge = 50
		x, y := 40*scale, (edge-3)*scale
		ground := start.RGBAAt(x, 5*scale)
		firstY := int(edge+inset+rowPad) * scale
		if start.RGBAAt(x, y) != ground {
			t.Fatalf("%dx glass visible at rest", scale)
		}
		if inset > 0 && (firstY != (edge+tileGap)*scale || start.RGBAAt(x, firstY-1) != ground || start.RGBAAt(x, firstY).R != 225) {
			t.Fatalf("%dx cover did not start one tile gap below the toolbar", scale)
		}
		pt := ui.Point{X: 40, Y: 100}
		var middle int
		for _, offset := range []int{1, tileGap / 2, tileGap, 32} {
			tt.Scroll(pt, 0, float32(offset)-st.Y())
			first := testImage(t, tt)
			tt.Frame()
			settled := testImage(t, tt)
			if st.Y() != float32(offset) || st.MaxY() != 160+inset {
				t.Fatalf("scroll position %g of %g", st.Y(), st.MaxY())
			}
			for py := (edge - 10) * scale; py < firstY+10*scale; py++ {
				if first.RGBAAt(x, py) != settled.RGBAAt(x, py) {
					t.Fatalf("%dx glass lagged a frame at offset %d, y=%d", scale, offset, py)
				}
				if py >= max(edge*scale, firstY-offset*scale) && first.RGBAAt(x, py).R != 225 {
					t.Fatalf("%dx glass softened the cover below the edge at offset %d, y=%d", scale, offset, py)
				}
			}
			ink := colorDeltaMax(first.RGBAAt(x, y), ground)
			switch offset {
			case 1:
				if ink > 2 {
					t.Fatalf("%dx first DIP flashed by %d levels", scale, ink)
				}
			case tileGap / 2:
				middle = int(ink)
			case tileGap:
				if middle == 0 || middle >= int(ink) || ink >= 100 {
					t.Fatalf("%dx expected the glass to build up inside the gap, got %d then %d", scale, middle, ink)
				}
			}
		}
		clicked = 0
		tt.ClickAt(ui.Point{X: 40, Y: 46})
		if clicked != 0 {
			t.Fatalf("pressed a covered row %d", clicked)
		}
		tt.ClickAt(ui.Point{X: 40, Y: 54 + inset + rowPad})
		if clicked != 1 {
			t.Fatalf("visible part of row 1 selected %d", clicked)
		}
		tt.Scroll(pt, 0, -32)
		if got := testImage(t, tt); got.RGBAAt(x, y) != ground || got.RGBAAt(40*scale, firstY-1) != start.RGBAAt(40*scale, firstY-1) {
			t.Fatalf("%dx toolbar or gap changed on return to the top", scale)
		}
		tt.Scroll(pt, 0, 32)
		a.sig.edgeFades.Set(false)
		tt.Frame()
		tt.Frame()
		off := testImage(t, tt)
		if off.RGBAAt(40*scale, 46*scale) != ground || off.RGBAAt(40*scale, 50*scale).R != 225 || st.Y() != 32 {
			t.Fatalf("%dx disabling fades changed scroll position or left rows behind the toolbar", scale)
		}
		a.sig.edgeFades.Set(true)
	}
}

// The track list starts inside the hero shadow. Fading the ink must leave
// the unpainted space beside it continuous with the rest of the panel.
func TestDetailFadePreservesBackdrop(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.EdgeFades = true
	a.ensureSignals()
	st := ui.NewScrollState()
	tt := ui.NewTester(func() {
		ctx := ui.Current()
		a.syncTheme(ctx)
		ui.OnCleanup(func() { a.forgetTheme(ctx) })
		ctx.Root().Style(s.Background(s.RGB(40, 60, 80)))
		ui.Box().Style(s.Width(100), s.Height(200)).Children(func() {
			list := ui.ScrollView().Style(s.Width(100), s.Height(200)).TrackScroll(st)
			list.Children(func() {
				ui.Box().Style(s.Width(50), s.Height(400), s.Background(s.RGB(240, 240, 240)))
			})
			a.fadeEdgesPanel(list, st)
		})
	}, 120, 200)
	defer tt.Close()
	for _, scale := range []int{1, 2} {
		tt.SetScale(float32(scale))
		tt.Frame()
		st.ScrollTo(0, 60)
		tt.Frame()
		tt.Frame()
		im := testImage(t, tt)
		for y := 0; y < im.Bounds().Dy(); y++ {
			gap, outside := im.RGBAAt(70*scale, y), im.RGBAAt(110*scale, y)
			if gap != outside {
				t.Fatalf("%dx row %d: fade painted the gap %v over backdrop %v", scale, y, gap, outside)
			}
		}
		for _, y := range []int{4 * scale, im.Bounds().Dy() - 4*scale} {
			if d := colorDeltaMax(im.RGBAAt(20*scale, y), im.RGBAAt(110*scale, y)); d > 1 {
				t.Fatalf("%dx row %d: ink visible near the clip (delta %d)", scale, y, d)
			}
		}
		if im.RGBAAt(20*scale, 100*scale).R != 240 {
			t.Fatalf("%dx: fade reached the middle of the list", scale)
		}
	}
}

// The queue is still visible when an album starts opening, and the log
// is still visible when it starts closing. Neither list may expose clipped
// text while the cover travels, even if the wallpaper is changing too.
func TestListFadesSurviveAlbumFlight(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.EdgeFades = true
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	a.ensureSignals()
	a.wallpaperPresented.Settled = true
	logScroll := ui.NewScrollState()
	tt := ui.NewTester(func() {
		c := ui.Current()
		a.syncTheme(c)
		ui.OnCleanup(func() { a.forgetTheme(c) })
		c.Root().Style(s.Background(adaptiveInk.Ground))
		ui.Row().Style(s.MarginTop(toolbarGlassHeight)).Children(func() {
			list := func(st *ui.ScrollState) ui.Element {
				sc := ui.ScrollView().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).TrackScroll(st)
				sc.Children(func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(400), s.Background(s.RGB(200, 40, 40)))
				})
				return sc
			}
			ui.Box().Style(s.Width(60), s.Height(200)).Children(func() {
				st := ui.NewScrollState()
				a.toolbarListEdges(list(st), st, uitheme.ScrollFadeRow, &toolbarGlass{})
			})
			ui.Box().Style(s.Width(60), s.Height(200)).Children(func() {
				a.fadeEdgesPanel(list(logScroll), logScroll)
			})
		})
	}, 120, 240)
	defer tt.Close()
	tt.Frame()
	logScroll.ScrollTo(0, 80)
	tt.Frame()
	tt.Frame()
	rest := testImage(t, tt)
	for _, state := range []struct{ moving, settled bool }{
		{true, true}, {true, false}, {false, true},
	} {
		a.fly = flight{moving: state.moving, under: ScreenQueue}
		a.bumpFly()
		a.wallpaperPresented.Settled = state.settled
		bumpSignal(a.sig.revWallpaperPresented)
		tt.Frame()
		im := testImage(t, tt)
		// Include the middle of each fade to catch a mask left on top
		// of the resting shader or strip after landing.
		for _, p := range []image.Point{{30, 237}, {90, 42}, {90, 237}, {30, 216}, {90, 64}, {90, 216}} {
			want := rest.RGBAAt(p.X, p.Y)
			if colorDeltaMax(want, rest.RGBAAt(p.X, 140)) < 60 {
				t.Fatalf("missing fade at rest at %v", p)
			}
			if got := im.RGBAAt(p.X, p.Y); colorDeltaMax(got, want) > 4 {
				t.Errorf("%+v at %v: ink jumped from %v to %v", state, p, want, got)
			}
		}
	}
}

// The hold can sleep. Once the thumb is fading, every display frame
// must be requested, including on displays faster than a 16 ms timer.
func TestScrollbarFadeFollowsFrames(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.ScrollbarsAlways = false
	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		a.scrollbars()
	}, 240, 100)
	defer tt.Close()
	for range 2 {
		a.noteScrolled(c)
		tt.Frame()
		tt.Advance(scrollHold / 2)
		if tt.FrameRequested() || a.sig.scrollAlpha.Peek() == 0 {
			t.Fatal("a scroll should cancel any fade and hold a visible thumb without polling")
		}
		tt.Advance(scrollHold/2 + time.Millisecond)
		if !tt.FrameRequested() || a.sig.scrolling.Peek() {
			t.Fatal("the hold ended without handing the fade to the display clock")
		}
		before := a.sig.scrollAlpha.Peek()
		tt.Frame()
		if v := a.sig.scrollAlpha.Peek(); v <= 0 || v >= before {
			t.Fatalf("thumb did not fade on the next display frame, %g to %g", before, v)
		}
	}
	tt.Advance(scrollFadeOut)
	if tt.FrameRequested() || a.sig.scrollAlpha.Peek() != 0 {
		t.Fatal("thumb did not settle at the end of the fade")
	}
}

// Regression test: on solid themes, album/activity scroll lists must keep using
// lightweight solid scrims during album flights instead of falling back to the
// full-viewport WebGL2 edgeFade ColorEffect FBO when a.fly.moving is true.
func TestSolidDetailScrollEdgeFadeAvoidsEffectDuringFlight(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.EdgeFades = true

	// At rest and during grow flights, solid scrims stay at full opacity.
	if got := a.detailEdgeFadeOpacity(); got != 1 {
		t.Fatalf("rest detailEdgeFadeOpacity = %v, want 1", got)
	}
	a.fly = flight{moving: true, grow: true, under: ScreenQueue, q: 0.4}
	if got := a.detailEdgeFadeOpacity(); got != 1 {
		t.Fatalf("growing detailEdgeFadeOpacity = %v, want 1", got)
	}

	// A short panel lies inside the hero's feather, so the flat strip
	// cannot be drawn there. A tall panel can use its normal bottom
	// strip as soon as the ground covers the queue.
	for _, height := range []int{100, 240} {
		a.fly = flight{moving: true, under: ScreenQueue, q: 0.5}
		st := ui.NewScrollState()
		tt := ui.NewTester(func() {
			ctx := ui.Current()
			a.syncTheme(ctx)
			ui.OnCleanup(func() { a.forgetTheme(ctx) })
			ui.Box().Style(s.Width(200), s.Height(float32(height))).Children(func() {
				sc := ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).TrackScroll(st)
				sc.Children(func() {
					ui.Box().Style(s.Width(200), s.Height(400), s.Background(s.RGB(200, 200, 200)))
				})
				a.fadeEdgesPanel(sc, st)
			})
		}, 200, float32(height))
		defer tt.Close()
		tt.SetDark(true)
		tt.Frame()
		if st.MaxY() <= 1 {
			t.Fatalf("expected scrollable content, got MaxY=%v", st.MaxY())
		}
		mid := testImage(t, tt)
		if n := tt.Stats().Layers; n != 0 {
			t.Fatalf("height %d: solid list repainted %d layers during flight", height, n)
		}
		if height == 100 {
			if px := mid.RGBAAt(100, 98); px.G < 180 {
				t.Fatalf("solid strip painted over the hero feather: %v", px)
			}
			continue
		}
		a.fly = flight{}
		a.bumpFly()
		tt.Frame()
		rest := testImage(t, tt)
		for _, y := range []int{height - 3, height - 24} {
			got, want := mid.RGBAAt(100, y), rest.RGBAAt(100, y)
			if want.G >= 180 || colorDeltaMax(got, want) > 2 {
				t.Errorf("bottom fade lagged visible rows at y=%d: flight %v, rest %v", y, got, want)
			}
		}
		a.sig.edgeFades.Set(false)
		tt.Frame()
		if got := testImage(t, tt).RGBAAt(100, height-1); got.G != 200 {
			t.Errorf("disabled fade still clipped the last pixel: %v", got)
		}
	}
}

// Glass scroll effects round their origin to a device pixel. Let the
// panel settle before the rows sharpen to avoid a final one-pixel step.
func TestWallpaperPanelSettlesBeforeRowRevealEnds(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	a.SyncStore()
	var panel ui.Element
	tt := ui.NewTester(func() {
		panel = ui.Box().Style(s.Width(200), s.Height(240))
		a.flyPanel(panel)
	}, 200, 240)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()
	rest := panel.Bounds().Y
	for _, q := range []float32{0.92, 0.94, 0.96} {
		a.fly = flight{moving: true, under: ScreenQueue, q: q}
		a.bumpFly()
		tt.Frame()
		if y := panel.Bounds().Y; y != rest {
			t.Errorf("panel still moving at q=%v: y=%v, rest=%v", q, y, rest)
		}
	}
}

// Switching dark <-> light theme must repaint solidScrollEdgeFade immediately
// even though adaptiveInk.Ground keeps the same style.Custom token identity.
func TestSolidScrollEdgeFadeUpdatesOnThemeSwitch(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.EdgeFades = true
	a.Theme = "dark"
	st := ui.NewScrollState()
	tt := ui.NewTester(func() {
		c := ui.Current()
		a.ensureSignals()
		ui.Effect(func() {
			_ = a.sig.theme.Get()
			_ = a.sig.revThemes.Get()
			_ = a.sig.revThemeDraft.Get()
			a.syncTheme(c)
		})
		ui.OnCleanup(func() { a.forgetTheme(c) })
		ui.Box().Style(s.Width(100), s.Height(100)).Children(func() {
			listEl := ui.Column().Style(s.Width(100), s.Height(100), s.Overflow(s.Scroll)).TrackScroll(st)
			listEl.Children(func() {
				ui.Box().Style(s.Width(100), s.Height(400), s.Background(s.RGB(255, 0, 0)))
			})
			a.fadeEdgesSolid(listEl, st)
		})
	}, 100, 100)
	defer tt.Close()
	tt.SetScale(1)
	tt.Frame()
	st.ScrollTo(0, scrollFade)
	tt.Frame()
	tt.Frame()
	darkTop := testImage(t, tt).RGBAAt(50, 0)
	if darkTop.R > 40 || darkTop.G > 40 || darkTop.B > 50 {
		t.Fatalf("expected dark ground at top edge, got %v", darkTop)
	}

	a.Theme = "light"
	a.syncAppFields()
	tt.Frame()
	lightTop := testImage(t, tt).RGBAAt(50, 0)
	if lightTop.R < 220 || lightTop.G < 220 || lightTop.B < 220 {
		t.Fatalf("expected light ground after theme switch, got %v (stale dark gradient?)", lightTop)
	}

	a.Theme = "dark"
	a.syncAppFields()
	tt.Frame()
	darkAgain := testImage(t, tt).RGBAAt(50, 0)
	if darkAgain.R > 40 || darkAgain.G > 40 || darkAgain.B > 50 {
		t.Fatalf("expected dark ground after switching back, got %v", darkAgain)
	}
}

// Regression test: on Album Glass / wallpaper themes, scrollPane must use
// zero-FBO 28-DIP wallpaper edge strips instead of wrapping the entire
// ScrollView in wallpaperGlass.Effect, preserving MyGo copyMoved reuse and
// keeping per-scroll offscreen FBO layers at zero.
func TestAlbumGlassScrollRestoresCopyMovedAndZeroFBO(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, act := newTestApp(prefs)
	a.Act = applyingActions{fakeActions: act, app: a}
	a.Theme = "dark"
	a.EdgeFades = true
	a.Store.Conn.Phase = client.Live
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	a.Store.Loaded = true
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetScale(1)
	tt.SetDark(true)
	a.Go(ScreenSettings)
	for range 20 {
		tt.Advance(20 * time.Millisecond)
	}
	// Prime scrolling so top and bottom edge fade bands are active.
	tt.Scroll(ui.Point{X: 800, Y: 450}, 0, 120)
	tt.Frame()
	tt.Frame()

	before := tt.Stats()
	for range 6 {
		tt.Scroll(ui.Point{X: 800, Y: 450}, 0, 20)
		tt.Frame()
	}
	after := tt.Stats()
	if moved := after.Moved - before.Moved; moved <= 0 {
		t.Fatalf("expected Album Glass Settings scroll to hit copyMoved (Moved > 0), got Moved=%d Painted=%d Layers=%d",
			moved, after.Painted-before.Painted, after.Layers-before.Layers)
	}
	if layers := after.Layers - before.Layers; layers != 0 {
		t.Fatalf("expected 0 offscreen scroll FBO layers on Album Glass Settings scroll, got Layers=%d", layers)
	}
}

func solidTestWallpaperPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			im.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func splitTestWallpaperPNG(t *testing.T, left, right color.RGBA) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for y := range 16 {
		for x := range 32 {
			if x < 16 {
				im.SetRGBA(x, y, left)
			} else {
				im.SetRGBA(x, y, right)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func colorDeltaMax(a, b color.RGBA) int {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return max(
		abs(int(a.R)-int(b.R)),
		abs(int(a.G)-int(b.G)),
		abs(int(a.B)-int(b.B)),
	)
}

// Regression test (#1): wallpaperCache.peekBlur must remain race-free while
// ensureFull concurrently rebuilds ent.small and ent.blurred under -race.
func TestWallpaperPeekBlurConcurrentWithEnsureFull(t *testing.T) {
	t.Parallel()
	wc := wallpaperui.NewCache()
	raw := solidTestWallpaperPNG(t, color.RGBA{0, 0, 255, 255})
	const u = "https://example.invalid/race.png"
	for range 120 {
		e := &wallpaperEntry{Small: []float32{1, 0, 0}, Sw: 1, Sh: 1, Loaded: true, Raw: raw}
		wc.Mu.Lock()
		wc.PutLocked(u, e)
		wc.Mu.Unlock()
		done := make(chan struct{})
		wc.EnsureFull(e, func() { close(done) })
		for {
			select {
			case <-done:
				goto next
			default:
				_ = wc.HasSmall(e)
				_ = wc.PeekBlur(e, 12)
				runtime.Gosched()
			}
		}
	next:
	}
}

// Regression tests (#2–#6 + resize): wallpaperLayer publishes the single
// authoritative presentedWallpaper so Album Glass ("album:"+key), crossfades,
// async blurDone, transparent sharp PNGs, video detail ("album" key without
// panel), and window resizes all keep scroll edges and sidebar pixel-matched.
func TestWallpaperPresentedEdgeAndSidebarParity(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	const (
		urlA = "https://example.invalid/pr3b-a.png"
		urlB = "https://example.invalid/pr3b-b.png"
	)

	// 1. Real Album Glass ("album:"+key): presentedWallpaper is ready and
	// scroll edge matches the blurred blue wallpaper during active scrolling.
	t.Run("album-glass-key-parity", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Theme = "dark"
		a.EdgeFades = true
		a.PageMotion = true
		a.ensureSignals()
		ed := a.ensureThemeEditor()
		ed.Open = true
		ed.Draft = BuiltinThemeByID("album-glass").Clone()
		a.Store.Search.Album.Album.ArtworkURL = urlA
		a.sig.screen.Set(ScreenAlbum)
		a.wallpapers = wallpaperui.NewCache()
		norm, _ := artKey(urlA, 600)
		cacheKey := "album:" + urlA
		if norm != "" {
			cacheKey = "album:" + norm
		}
		raw := solidTestWallpaperPNG(t, color.RGBA{0, 0, 255, 255})
		ent, err := wallpaperui.DecodeWallpaperEntry(raw, true)
		if err != nil {
			t.Fatal(err)
		}
		a.wallpapers.PutLocked(cacheKey, ent)
		a.wallpapers.BlurPair(ent, ThemeBackgroundBlur(&ed.Draft))
		a.sig.edgeFades.Set(true)

		tt := ui.NewTester(func() {
			ctx := ui.Current()
			a.syncTheme(ctx)
			a.wallpaperLayer()
			a.scrollbars()
			ui.Box().Style(s.Width(100), s.Height(100)).Children(func() {
				a.scrollPane("settings", 0, func(scrollViewport) {
					ui.Box().Style(s.Width(80), s.Height(500))
				}).Style(s.Width(100), s.Height(100))
			})
			sb := ui.Box().Style(s.Position(s.Absolute), s.Left(120), s.Top(0), s.Width(24), s.Height(100))
			a.glassTintSurface(sb, func() s.Color { return adaptiveInk.SidebarBg })
		}, 160, 120)
		defer tt.Close()
		tt.SetDark(true)
		for range 5 {
			tt.Advance(30 * time.Millisecond)
		}
		if !a.wallpaperPresented.Ready || !a.wallpaperPresented.Settled {
			t.Fatalf("expected authoritative presentedWallpaper ready & settled for Album Glass, got %+v", a.wallpaperPresented)
		}
		// Trigger active scroll so scrollPane hands off to zero-FBO wallpaperEdgeFade strip.
		tt.Scroll(ui.Point{X: 50, Y: 50}, 0, 120)
		tt.Frame()
		tt.Frame()
		im := testImage(t, tt)
		edge, outside := im.RGBAAt(85, 99), im.RGBAAt(105, 99)
		if d := colorDeltaMax(edge, outside); d > 3 {
			t.Fatalf("Album Glass scrolling edge %v diverged from wallpaper %v (delta=%d)", edge, outside, d)
		}
	})

	// 2. Crossfade settle (#3): mid-crossfade (blue -> red) stays on live
	// backdrop blend instead of jumping early to red, then settles cleanly.
	t.Run("crossfade-does-not-switch-early", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Theme = "dark"
		a.EdgeFades = true
		a.PageMotion = true
		a.ensureSignals()
		ed := a.ensureThemeEditor()
		ed.Open = true
		ed.Draft = BuiltinThemeByID("album-glass").Clone()
		ed.Draft.Background = &themes.Background{
			Mode: "image", ImageURL: urlA, Blur: ptrFloat32(0), Dim: ptrFloat32(0),
		}
		a.wallpapers = wallpaperui.NewCache()
		for _, pair := range []struct {
			u string
			c color.RGBA
		}{
			{urlA, color.RGBA{0, 0, 255, 255}},
			{urlB, color.RGBA{255, 0, 0, 255}},
		} {
			ent, err := wallpaperui.DecodeWallpaperEntry(solidTestWallpaperPNG(t, pair.c), true)
			if err != nil {
				t.Fatal(err)
			}
			a.wallpapers.PutLocked(pair.u, ent)
		}
		a.sig.edgeFades.Set(true)

		st := ui.NewScrollState()
		tt := ui.NewTester(func() {
			ctx := ui.Current()
			a.syncTheme(ctx)
			a.wallpaperLayer()
			ui.Box().Style(s.Width(100), s.Height(100)).Children(func() {
				list := ui.ScrollView().Style(s.Width(100), s.Height(100)).TrackScroll(st)
				list.Children(func() { ui.Box().Style(s.Width(80), s.Height(500)) })
				a.fadeEdgesSolid(list, st)
			})
		}, 160, 120)
		defer tt.Close()
		tt.SetDark(true)
		for range 5 {
			tt.Advance(30 * time.Millisecond)
		}
		ed.Draft.Background.ImageURL = urlB
		bumpSignal(a.sig.revThemeDraft)
		tt.Frame()
		tt.Advance(60 * time.Millisecond)
		if a.wallpaperPresented.Settled {
			t.Fatal("expected wallpaperPresented.settled == false mid-crossfade")
		}
		mid := testImage(t, tt)
		edgeMid, outMid := mid.RGBAAt(95, 99), mid.RGBAAt(105, 99)
		if d := colorDeltaMax(edgeMid, outMid); d > 4 {
			t.Fatalf("mid-crossfade edge %v diverged from live blended wallpaper %v (delta=%d)", edgeMid, outMid, d)
		}
		tt.Advance(time.Second)
		if !a.wallpaperPresented.Settled || !a.wallpaperPresented.Ready {
			t.Fatalf("expected settled & ready after crossfade, got %+v", a.wallpaperPresented)
		}
		settled := testImage(t, tt)
		edgeEnd, outEnd := settled.RGBAAt(95, 99), settled.RGBAAt(105, 99)
		if d := colorDeltaMax(edgeEnd, outEnd); d > 3 {
			t.Fatalf("post-crossfade edge %v diverged from red wallpaper %v (delta=%d)", edgeEnd, outEnd, d)
		}
	})

	// 3. Async blurDone (#4): switching blur 0 -> 22 repaints edge strip when
	// background blur finishes and publishes via revWallpaperPresented.
	t.Run("async-blur-updates-edge", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Theme = "dark"
		a.EdgeFades = true
		a.PageMotion = true
		a.ensureSignals()
		ed := a.ensureThemeEditor()
		ed.Open = true
		ed.Draft = BuiltinThemeByID("album-glass").Clone()
		ed.Draft.Background = &themes.Background{
			Mode: "image", ImageURL: urlA, Blur: ptrFloat32(0), Dim: ptrFloat32(0),
		}
		a.wallpapers = wallpaperui.NewCache()
		ent, err := wallpaperui.DecodeWallpaperEntry(splitTestWallpaperPNG(t, color.RGBA{0, 0, 255, 255}, color.RGBA{255, 0, 0, 255}), true)
		if err != nil {
			t.Fatal(err)
		}
		a.wallpapers.PutLocked(urlA, ent)
		a.sig.edgeFades.Set(true)

		st := ui.NewScrollState()
		tt := ui.NewTester(func() {
			ctx := ui.Current()
			a.syncTheme(ctx)
			a.wallpaperLayer()
			ui.Box().Style(s.Width(100), s.Height(100)).Children(func() {
				list := ui.ScrollView().Style(s.Width(100), s.Height(100)).TrackScroll(st)
				list.Children(func() { ui.Box().Style(s.Width(80), s.Height(500)) })
				a.fadeEdgesSolid(list, st)
			})
		}, 160, 120)
		defer tt.Close()
		tt.SetDark(true)
		for range 5 {
			tt.Advance(30 * time.Millisecond)
		}
		ed.Draft.Background.Blur = ptrFloat32(22)
		bumpSignal(a.sig.revThemeDraft)
		testwait.Until(t, 3*time.Second, "presentedWallpaper blurred ready", func() presentedWallpaper {
			tt.Frame()
			tt.Advance(20 * time.Millisecond)
			return a.wallpaperPresented
		}, func(ws presentedWallpaper) bool {
			return ws.Ready && !ws.IsSharp
		})
		im := testImage(t, tt)
		edge, outside := im.RGBAAt(95, 99), im.RGBAAt(105, 99)
		if d := colorDeltaMax(edge, outside); d > 4 {
			t.Fatalf("post-async-blur edge %v diverged from blurred wallpaper %v (delta=%d)", edge, outside, d)
		}
	})

	// 4. Transparent PNG sharp wallpaper (#5): alpha=0 composites over theme
	// Ground rather than black.
	t.Run("transparent-sharp-png-uses-ground", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Theme = "dark"
		a.EdgeFades = true
		a.ensureSignals()
		ed := a.ensureThemeEditor()
		ed.Open = true
		ed.Draft = BuiltinThemeByID("album-glass").Clone()
		ed.Draft.Background = &themes.Background{
			Mode: "image", ImageURL: urlA, Blur: ptrFloat32(0), Dim: ptrFloat32(0),
		}
		a.wallpapers = wallpaperui.NewCache()
		ent, err := wallpaperui.DecodeWallpaperEntry(solidTestWallpaperPNG(t, color.RGBA{}), true)
		if err != nil {
			t.Fatal(err)
		}
		a.wallpapers.PutLocked(urlA, ent)
		a.sig.edgeFades.Set(true)

		st := ui.NewScrollState()
		tt := ui.NewTester(func() {
			ctx := ui.Current()
			a.syncTheme(ctx)
			a.wallpaperLayer()
			ui.Box().Style(s.Width(100), s.Height(100)).Children(func() {
				list := ui.ScrollView().Style(s.Width(100), s.Height(100)).TrackScroll(st)
				list.Children(func() { ui.Box().Style(s.Width(80), s.Height(500)) })
				a.fadeEdgesSolid(list, st)
			})
		}, 160, 120)
		defer tt.Close()
		tt.SetDark(true)
		for range 5 {
			tt.Advance(30 * time.Millisecond)
		}
		im := testImage(t, tt)
		edge, outside := im.RGBAAt(95, 99), im.RGBAAt(105, 99)
		if d := colorDeltaMax(edge, outside); d > 3 {
			t.Fatalf("transparent sharp PNG edge %v diverged from theme ground %v (delta=%d)", edge, outside, d)
		}
	})

	// 5. Video detail has no lower panel. Its edges must leave the wallpaper visible.
	t.Run("video-detail-album-key-has-no-panel-tint", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Theme = "dark"
		a.EdgeFades = true
		a.ensureSignals()
		ed := a.ensureThemeEditor()
		ed.Open = true
		ed.Draft = BuiltinThemeByID("album-glass").Clone()
		ed.Draft.Background = &themes.Background{
			Mode: "image", ImageURL: urlA, Blur: ptrFloat32(0), Dim: ptrFloat32(0),
		}
		a.wallpapers = wallpaperui.NewCache()
		ent, err := wallpaperui.DecodeWallpaperEntry(solidTestWallpaperPNG(t, color.RGBA{0, 0, 255, 255}), true)
		if err != nil {
			t.Fatal(err)
		}
		a.wallpapers.PutLocked(urlA, ent)
		a.sig.edgeFades.Set(true)

		st := ui.NewScrollState()
		tt := ui.NewTester(func() {
			ctx := ui.Current()
			a.syncTheme(ctx)
			a.wallpaperLayer()
			ui.Box().Style(s.Width(100), s.Height(100)).Children(func() {
				list := ui.ScrollView().Style(s.Width(100), s.Height(100)).TrackScroll(st)
				list.Children(func() { ui.Box().Style(s.Width(80), s.Height(500)) })
				a.fadeEdgesSolid(list, st)
			})
		}, 160, 120)
		defer tt.Close()
		tt.SetDark(true)
		for range 5 {
			tt.Advance(30 * time.Millisecond)
		}
		im := testImage(t, tt)
		edge, outside := im.RGBAAt(95, 99), im.RGBAAt(105, 99)
		if d := colorDeltaMax(edge, outside); d > 3 {
			t.Fatalf("video detail edge %v diverged from blue wallpaper %v (delta=%d)", edge, outside, d)
		}
	})

	// 6. Window resize updates TexMap immediately on both scroll edge strips
	// and sidebar glassTintSurface.
	t.Run("window-resize-updates-texmap", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Theme = "dark"
		a.EdgeFades = true
		a.ensureSignals()
		ed := a.ensureThemeEditor()
		ed.Open = true
		ed.Draft = BuiltinThemeByID("album-glass").Clone()
		ed.Draft.Background = &themes.Background{
			Mode: "image", ImageURL: urlA, Blur: ptrFloat32(0), Dim: ptrFloat32(0),
		}
		a.wallpapers = wallpaperui.NewCache()
		ent, err := wallpaperui.DecodeWallpaperEntry(splitTestWallpaperPNG(t, color.RGBA{0, 0, 255, 255}, color.RGBA{255, 0, 0, 255}), true)
		if err != nil {
			t.Fatal(err)
		}
		a.wallpapers.PutLocked(urlA, ent)
		a.sig.edgeFades.Set(true)

		st, st2 := ui.NewScrollState(), ui.NewScrollState()
		tt := ui.NewTester(func() {
			ctx := ui.Current()
			a.syncTheme(ctx)
			a.wallpaperLayer()
			ui.Box().Style(s.Width(100), s.Height(100)).Children(func() {
				list := ui.ScrollView().Style(s.Width(100), s.Height(100)).TrackScroll(st)
				list.Children(func() { ui.Box().Style(s.Width(80), s.Height(500)) })
				a.fadeEdgesSolid(list, st)
			})
			// A fading group gets a local paint origin. Its strip must
			// sample the right (red) half of the window, not the left.
			ui.Box().Style(s.Position(s.Absolute), s.Left(190), s.Top(0), s.Width(100), s.Height(100), s.Opacity(0.8)).Children(func() {
				list := ui.ScrollView().Style(s.Width(100), s.Height(100)).TrackScroll(st2)
				list.Children(func() { ui.Box().Style(s.Width(80), s.Height(500), s.Background(s.RGB(0, 0, 0))) })
				a.fadeEdgesSolid(list, st2)
			})
			sb := ui.Box().Style(s.Position(s.Absolute), s.Left(120), s.Top(0), s.Width(20), s.Height(100))
			a.glassTintSurface(sb, func() s.Color { return adaptiveInk.SidebarBg })
		}, 160, 120)
		defer tt.Close()
		tt.SetDark(true)
		for range 5 {
			tt.Advance(30 * time.Millisecond)
		}
		// Resize horizontally: at width=160 x=130 is in the right (red) half;
		// at width=300 x=130 moves into the left (blue) half!
		tt.Resize(300, 120)
		tt.Frame()
		tt.Frame()
		im := testImage(t, tt)
		edge, outside := im.RGBAAt(95, 99), im.RGBAAt(101, 99)
		if d := colorDeltaMax(edge, outside); d > 3 {
			t.Fatalf("post-resize scroll edge %v diverged from wallpaper %v (delta=%d)", edge, outside, d)
		}
		if edge, outside := im.RGBAAt(285, 99), im.RGBAAt(295, 99); colorDeltaMax(edge, outside) > 3 || outside.R <= outside.B {
			t.Fatalf("opacity layer sampled the wrong part of the wallpaper: edge %v, outside %v", edge, outside)
		}
		sbPx := im.RGBAAt(130, 50)
		if sbPx.B <= sbPx.R {
			t.Fatalf("post-resize sidebar at x=130 still sampled stale right (red) half instead of left (blue) half: %v", sbPx)
		}
	})
}
