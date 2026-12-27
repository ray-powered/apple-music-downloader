package ui

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/widgets"
)

// flyEdge marks el, the top of the list of the screen under the page,
// which the page's lower panel flies from and back to.
func (a *App) flyEdge(el ui.Element) {
	f := &a.fly
	se := screenEl{el: el, screen: f.mountScreen, hasScreen: f.hasMountScreen}
	f.edges = append(f.edges, se)
	if f.onScreenLayer(se.hasScreen, se.screen, a.activeUnderScreen()) && f.moving && !f.still && el.Valid() {
		if r := el.Bounds(); r.H > 0 {
			f.edge, f.edgeOK = r.Y, true
		}
	}
	ui.OnCleanup(func() {
		for i, x := range f.edges {
			if x.el == el {
				f.edges = append(f.edges[:i], f.edges[i+1:]...)
				break
			}
		}
	})
}

// detailPanelFeather is the vertical band at the top of the album lower panel
// over which the hero ambient glow dissolves into detailGround with zero hard
// horizontal seam on classic non-wallpaper themes.
const detailPanelFeather float32 = 120

// flyPanel shows the album page's lower panel as this frame of a flight has it:
// on classic themes its top feathers smoothly into detailGround so the ambient
// hero glow dissolves naturally without a hard y=350px cut; on wallpaper themes
// detailGround is transparent so the single full-window wallpaper layer stays
// continuous across hero and tracks. Each list composites its own glass
// and fades together, so wrapping the panel would add a second pass.
func (a *App) flyPanel(el ui.Element) {
	a.ensureSignals()
	c := ui.Current()
	f := &a.fly
	var (
		drawCol   style.Color
		drawAlpha float32
		hasFill   bool
	)
	featherDraw := widgets.GroundFeatherAlpha(detailGround(), func() float32 { return drawAlpha })
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		if !hasFill || drawAlpha <= 0.001 || r.W <= 0 || r.H <= 0 {
			return
		}
		fh := min(detailPanelFeather, r.H)
		if fh > 0 {
			topRect := ui.Rect{X: r.X, Y: r.Y, W: r.W, H: fh}
			if !f.moving || f.growing() {
				featherDraw(p, topRect)
			} else {
				// During flight, interpolate color and alpha smoothly with
				// zero hard top edge so landing matches the resting feather 1:1.
				stops := make([]ui.GradientStop, 0, 9)
				for i := 0; i <= 8; i++ {
					t := float32(i) / 8
					k := t * t * t * (t*(6*t-15) + 10)
					stops = append(stops, ui.GradientStop{At: t, Color: drawCol.Alpha(drawAlpha * k)})
				}
				p.FillGradient(topRect, ui.LinearGradient{Angle: 180, Stops: stops}, 0)
			}
		}
		if r.H > fh {
			p.Fill(ui.Rect{X: r.X, Y: r.Y + fh, W: r.W, H: r.H - fh}, drawCol.Alpha(drawAlpha), 0)
		}
	})
	ui.Effect(func() {
		_ = a.sig.fly.Get()
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
		dark := a.isDark(c)
		if ThemeHasWallpaperFor(a.activeThemeDef(), dark) {
			hasFill = false
			drawAlpha = 0
			el.Repaint()
			return
		}
		hasFill = true
		if !f.moving || f.growing() {
			drawCol = resolveColorFor(c, detailGround(), dark)
			drawAlpha = 1
		} else {
			drawCol = mixResolvedFor(c, adaptiveInk.Ground, detailGround(), f.light(), dark)
			drawAlpha = f.groundShown(false)
		}
		el.Repaint()
	})
	el.Style(
		ui.LivePose(func() style.Transform {
			_ = a.sig.fly.Get()
			_ = a.sig.revThemes.Get()
			_ = a.sig.revThemeDraft.Get()
			if !f.moving || f.growing() || f.still {
				return style.Transform{}
			}
			t := f.travel()
			wallpaper := a.hasWallpaper(c)
			// Glass lists composite at whole device pixels. Finish their
			// rise with the panel, before the rows are fully sharp.
			if wallpaper {
				t = f.wallpaperPanelShown()
			}
			y := flightRise * (1 - t)
			if dst := el.LayoutBounds(); dst.H > 0 && f.tracksEdge(dst.Y, wallpaper) {
				y = textmorph.Lerp(f.edge, dst.Y, t) - dst.Y
			}
			return style.Transform{Y: y}
		}),
	)
}

// The queue's filters can sit above the moving edge for part of the
// flight. Keep them hidden until the edge passes, then reveal them once.
// Otherwise a sliver of the selected tab flashes above the track list.
func (a *App) flyQueueToolbar(el ui.Element) {
	c := ui.Current()
	f := &a.fly
	el.Style(ui.LiveOpacity(func() float32 {
		_ = a.sig.fly.Get()
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
		if f.moving && f.blendQueue(a.hasWallpaper(c)) {
			return 1 - f.queueToolbarHidden()
		}
		return 1
	}))
}

// queueToolbarHidden returns how much the Queue toolbar has yielded to the
// album lower panel (0 when the toolbar is fully visible, 1 when hidden).
func (f *flight) queueToolbarHidden() float32 {
	if f.out {
		return textmorph.Smoothstep(0.24, 0.50, f.q)
	}
	return textmorph.Smoothstep(0.10, 0.30, f.q)
}

// queueToolbarShadowHandoff reports whether a Queue hero flight has no
// recentWall row buffering queue-toolbar below the hero cover, so ScreenAlbum's
// flying cover drop shadow would otherwise paint over the toolbar (darkening
// the bright active tab pill until ScreenAlbum unmounts on the final frame).
// When active, over is the share of the cover shadow owned by ScreenAlbum's
// flying cover (0 while queue-toolbar is visible, 1 once it has faded away),
// while 1-over is painted by the resting hero cover's shadow proxy behind
// queue-toolbar.
func (f *flight) queueToolbarShadowHandoff(wallpaper bool) (active bool, over float32) {
	if !f.moving || f.still || f.grow || f.under != ScreenQueue || !strings.HasPrefix(f.from, "hero:") || len(f.wall) > 0 {
		return false, 1
	}
	if wallpaper {
		return true, textmorph.Smoothstep(0, 0.5, f.cross())
	}
	return true, f.queueToolbarHidden()
}

// tracksEdge reports whether the lower panel should slide from f.edge instead
// of settling gently with flightRise. Wallpaper themes render Queue's list
// transparent over the full-window backdrop (no opaque seam to connect to), so
// lifting the translucent lower panel up to a higher Queue toolbar would both
// collide with the album hero progress bar and expose a horizontal cutoff band
// at the bottom of the window.
func (f *flight) tracksEdge(dstY float32, wallpaper bool) bool {
	if wallpaper || f.under != ScreenQueue || !f.edgeOK {
		return false
	}
	return strings.HasPrefix(f.from, "hero:") || f.edge >= dstY-48
}

func (f *flight) blendQueue(wallpaper bool) bool {
	return !wallpaper && f.under == ScreenQueue && !f.still && !f.grow
}

func easeOutCubic(e0, e1, x float32) float32 {
	t := textmorph.Unit((x - e0) / (e1 - e0))
	u := 1 - t
	return 1 - u*u*u
}

func easeInQuart(e0, e1, x float32) float32 {
	t := textmorph.Unit((x - e0) / (e1 - e0))
	t2 := t * t
	return t2 * t2
}

// Let the ground cover most of the queue before the tracks and log enter, and
// dissolve smoothly across f.q instead of squeezing both lists into a 1-2 frame
// slice of f.cross(). Perceptual eases on close keep detail dissolving
// smoothly over ~6 frames and queue returning over ~5 frames while keeping
// max(min(queue, detail)) <= 0.18 (no legible read-through on web) and visible
// ink on every frame (no blank panel dip).
func (f *flight) groundShown(wallpaper bool) float32 {
	if f.blendQueue(wallpaper) {
		if f.out {
			return easeInQuart(0.19, 0.41, f.q)
		}
		return textmorph.Smoothstep(0.05, 0.38, f.q)
	}
	return textmorph.Unit(2 * f.cross())
}

// wallpaperPanelShown eases the album lower glass panel cohesively with the
// album hero over a shared wallpaper stage:
//   - Opening: blooms across q in [0.24, 0.92] (~175 ms, strictly after the
//     outgoing screen clears at cross=0.5 / q=0.225) instead of slamming in
//     while the cover is still crossing the seam.
//   - Closing: dissolves immediately from q=0.98 alongside the hero and
//     finishes by q=0.42 (before the returning screen fades in at q=0.41)
//     instead of hanging frozen after the hero disappears.
func (f *flight) wallpaperPanelShown() float32 {
	if f.out {
		return textmorph.Smoothstep(0.42, 0.98, f.q)
	}
	return textmorph.Smoothstep(0.24, 0.92, f.q)
}

func (f *flight) rowsShown(wallpaper bool) float32 {
	if wallpaper {
		if f.out {
			return textmorph.Smoothstep(0.56, 0.98, f.q)
		}
		return textmorph.Smoothstep(0.32, 0.95, f.q)
	}
	if f.blendQueue(wallpaper) {
		if f.out {
			return easeOutCubic(0.375, 0.72, f.q)
		}
		return textmorph.Smoothstep(0.14, 0.82, f.q)
	}
	return textmorph.Smoothstep(.5, 1, f.cross())
}

// flightBlurRadius returns the blur radius for a fading flight element at
// opacity op, collapsing sub-0.05 DIP tails to 0 so landing frames avoid an
// unnecessary offscreen blur pass before settlement. On js/wasm, dynamic
// per-frame blur radii trigger WebGL2 offscreen FBO reallocations and
// synchronous checkFramebufferStatus stalls across the browser GPU IPC
// boundary, so flights fade via LiveOpacity without per-frame blur.
func flightBlurRadius(op float32) float64 {
	if runtime.GOOS == "js" || op <= 0 || op >= 1 {
		return 0
	}
	r := flightBlur * (1 - op)
	if r < 0.05 {
		return 0
	}
	return float64(r)
}

// flyRows keeps the blur and opacity of the track list in step.
func (a *App) flyRows(el ui.Element) {
	a.ensureSignals()
	f := &a.fly
	el.Style(ui.LiveOpacity(func() float32 {
		_ = a.sig.fly.Get()
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
		if f.growing() {
			return a.lateShown()
		}
		if f.moving {
			return f.rowsShown(a.hasWallpaper(a.uiCtx()))
		}
		return 1
	}))
	if runtime.GOOS != "js" {
		el.Blur(func() float64 {
			_ = a.sig.fly.Get()
			_ = a.sig.revThemes.Get()
			_ = a.sig.revThemeDraft.Get()
			if f.moving && !f.growing() && !f.still && !f.grow {
				return flightBlurRadius(f.rowsShown(a.hasWallpaper(a.uiCtx())))
			}
			return 0
		})
	}
}

// bandRise is how far the hero's figures and bar rise as they come in and
// sink as they go: further than flightRise, as they come in all at once.
const bandRise = 30

// flyBand shows el, the head's figures and bar, as this frame of a flight
// has it: fading in with the page's parts (flyFade) as it rises bandRise
// into place, and the same way back, sinking as far as it has faded, so
// it moves for as long as it shows.
func (a *App) flyBand(el ui.Element) {
	a.ensureSignals()
	f := &a.fly
	el.Style(
		ui.LiveOpacity(func() float32 {
			_ = a.sig.fly.Get()
			if f.growing() {
				return a.lateShown()
			}
			if f.moving {
				from := f.partsFrom()
				return textmorph.Unit((f.q - from) / (1 - from))
			}
			return 1
		}),
		ui.LivePose(func() style.Transform {
			_ = a.sig.fly.Get()
			if f.moving && !f.growing() && !f.still {
				from := f.partsFrom()
				op := textmorph.Unit((f.q - from) / (1 - from))
				return style.Transform{Y: bandRise * (1 - op)}
			}
			return style.Transform{}
		}),
	)
	if runtime.GOOS != "js" {
		el.Blur(func() float64 {
			_ = a.sig.fly.Get()
			if f.moving && !f.growing() && !f.still && !f.grow {
				from := f.partsFrom()
				return flightBlurRadius(textmorph.Unit((f.q - from) / (1 - from)))
			}
			return 0
		})
	}
}

// flyFade fades el in with the album page, in place, once the screen under
// it is gone.
func (a *App) flyFade(el ui.Element) {
	a.ensureSignals()
	f := &a.fly
	el.Style(ui.LiveOpacity(func() float32 {
		_ = a.sig.fly.Get()
		if f.growing() {
			return a.lateShown()
		}
		if f.moving {
			from := f.partsFrom()
			return textmorph.Unit((f.q - from) / (1 - from))
		}
		return 1
	}))
	if runtime.GOOS != "js" {
		el.Blur(func() float64 {
			_ = a.sig.fly.Get()
			if f.moving && !f.growing() && !f.still && !f.grow {
				from := f.partsFrom()
				return flightBlurRadius(textmorph.Unit((f.q - from) / (1 - from)))
			}
			return 0
		})
	}
}

// flyFadeClear fades el in with the album page as flyFade does, but not
// before the screen under the page is gone (cross): el is a control that
// screen shows too, as the page's Pause is the queue hero's, which would
// otherwise show twice as the two cross. Going out the page's parts are
// gone before the screen under shows again (outParts).
func (a *App) flyFadeClear(el ui.Element) {
	a.ensureSignals()
	f := &a.fly
	el.Style(ui.LiveOpacity(func() float32 {
		_ = a.sig.fly.Get()
		if f.growing() {
			return a.lateShown()
		}
		if f.moving {
			from := f.partsFrom()
			if !f.out {
				from = max(from, inCross)
			}
			return textmorph.Unit((f.q - from) / (1 - from))
		}
		return 1
	}))
	if runtime.GOOS != "js" {
		el.Blur(func() float64 {
			_ = a.sig.fly.Get()
			if f.moving && !f.growing() && !f.still && !f.grow {
				from := f.partsFrom()
				if !f.out {
					from = max(from, inCross)
				}
				return flightBlurRadius(textmorph.Unit((f.q - from) / (1 - from)))
			}
			return 0
		})
	}
}
