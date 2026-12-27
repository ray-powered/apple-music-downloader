package ui

import (
	"runtime"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"amdl/apps/desktop/internal/ui/textmorph"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/apps/desktop/internal/widgets"
)

// scrollState is the place of the scroll container under key, created once and
// retained across screen switches.
func (a *App) scrollState(key string) *ui.ScrollState {
	if a.scrolls == nil {
		a.scrolls, a.scrollSeen = map[string]*ui.ScrollState{}, map[string]float32{}
	}
	st := a.scrolls[key]
	if st == nil {
		st = ui.NewScrollState()
		a.scrolls[key] = st
	}
	return st
}

// noteScrolled records scroll movement at c.Now(), only notifying reactive
// scrollbar/stillness subscribers on the transition from rest to scrolling.
func (a *App) noteScrolled(c *ui.Context) {
	a.ensureSignals()
	a.scrolledAt = c.Now()
	if !a.sig.scrolling.Peek() {
		a.sig.scrolling.Set(true)
		a.sig.scrollAlpha.Set(a.scrollbarAlpha(c))
		a.bumpScrolled()
	}
}

// bindScrollbar attaches overlay scrollbar thumb styling to el so hold/fade
// opacity updates repaint only el (never invoking window-wide SetTheme).
func (a *App) bindScrollbar(el ui.Element) {
	a.ensureSignals()
	ui.Effect(func() {
		alpha := a.sig.scrollAlpha.Get()
		el.ScrollbarStyle(ui.ScrollbarStyle{
			Thumb:      adaptiveInk.Fg.Alpha(alpha),
			ThumbWidth: scrollThumb,
		})
	})
}

// watchScroll tracks movement on a ScrollState bound inside a retained view,
// updating scrolledAt and scheduling scrollbar fade when it moves.
func (a *App) watchScroll(key string, st *ui.ScrollState) {
	c := ui.Current()
	if a.scrollSeen == nil {
		a.scrollSeen = map[string]float32{}
	}
	if _, ok := a.scrollSeen[key]; !ok {
		a.scrollSeen[key] = ui.Untrack(st.Y)
	}
	ui.Watch(st.Y, func(y, _ float32) {
		if seen, ok := a.scrollSeen[key]; ok && seen != y {
			a.noteScrolled(c)
		}
		a.scrollSeen[key] = y
	})
}

// glassTintSurface paints a uniform translucent surface color on el directly
// over the wallpaper in float32 (zero offscreen FBO). When wallpaperLayer has
// a settled presented texture, it composites directly via wallpaperEdgeFade
// (zero readBackdrop / zero Vulkan pass break); during crossfades, async blur
// builds, or synthetic backdrop tests without wallpaperLayer, it falls back
// seamlessly to wallpaperGlassFill (backdropAt).
func (a *App) glassTintSurface(el ui.Element, tint func() s.Color) {
	c := ui.Current()
	rootSize := c.Root().Size()
	fillVals := uikit.WallpaperGlassFill.NewValues()
	directVals := uikit.WallpaperEdgeFade.NewValues()
	var (
		active  bool
		curTint s.Color
	)
	ui.Effect(func() {
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
		_ = a.sig.revWallpaperPresented.Get()
		_ = rootSize.Get()
		_ = a.isDark(c)
		enabled := a.wallpaperCards() && !c.PreparingGPU()
		if !enabled {
			if active {
				active = false
				el.Draw(nil)
			}
			return
		}
		curTint = tint()
		fillVals.Color(uikit.WgfTint, curTint)
		if !active {
			active = true
			el.Draw(func(p *ui.Painter, r ui.Rect) {
				ws := a.wallpaperPresented
				if ws.Ready && ws.Settled {
					rootRect := c.Root().LayoutBounds()
					if rootRect.W <= 0 || rootRect.H <= 0 {
						rootRect = r
					}
					texMap := wallpaperui.CoverTexMap(rootRect, ws.Hi)
					panelTint := curTint
					if th := p.Theme(); th != nil {
						panelTint = th.Resolve(curTint)
					}
					isSharp := float32(0)
					imgs := [4]*ui.Bitmap{ws.Hi, ws.Lo}
					if ws.IsSharp {
						isSharp = 1
						imgs = [4]*ui.Bitmap{ws.Hi}
					}
					directVals.
						Vec2(uikit.WefStripOrigin, r.X-rootRect.X, r.Y-rootRect.Y).
						Vec4(uikit.WefTexMap, texMap[0], texMap[1], texMap[2], texMap[3]).
						Color(uikit.WefGround, ws.Ground).
						Color(uikit.WefVeil, ws.Veil).
						Color(uikit.WefPanelTint, panelTint).
						Float(uikit.WefIsSharp, isSharp).
						Float(uikit.WefIsBottom, -1)
					uikit.WallpaperEdgeFade.Draw(p, r, shader.Options{Values: directVals, Images: imgs})
					return
				}
				uikit.WallpaperGlassFill.Draw(p, r, shader.Options{Values: fillVals})
			})
		} else {
			el.Repaint()
		}
	})
}

// Use the same composite for broad glass surfaces without scroll fades.
// Leave the ordinary paint path intact for opaque themes and GPU startup.
func (a *App) glassSurface(el ui.Element) {
	c := ui.Current()
	ui.Watch(func() bool {
		return a.wallpaperCards() && !c.PreparingGPU()
	}, func(enabled, prev bool) {
		if enabled {
			el.Effect(uikit.WallpaperGlass.Effect(shader.Options{}))
		} else if prev {
			el.Effect(nil)
		}
	})
}

// wallpaperScrimSurface composites a translucent full-window scrim (such as a
// modal backdrop or drag-drop veil) against any active wallpaper theme in
// float before dithering, even when card opacity is 1.
func (a *App) wallpaperScrimSurface(el ui.Element) {
	c := ui.Current()
	ui.Watch(func() bool {
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
		return a.hasWallpaper(c) && !c.PreparingGPU()
	}, func(enabled, prev bool) {
		if enabled {
			el.Effect(uikit.WallpaperGlass.Effect(shader.Options{}))
		} else if prev {
			el.Effect(nil)
		}
	})
}

// dialogBase wraps ui.DialogBase so every modal scrim, panel shadow, and
// dialog surface shares one canonical shell (opaque adaptiveInk.Dialog over
// wallpaper themes so sharp page content never bleeds through, float32-dithered
// scrim & shadow, and clamped viewport/safe-area margins on narrow screens).
func (a *App) dialogBase(open *ui.Signal[bool], fn func(back, panel ui.Element)) {
	ui.DialogBase(open, func(back, panel ui.Element) {
		bar := ui.Current().TitleBar()
		back.Style(
			s.Background(s.RGBA(0, 0, 0, 0.45)),
			s.Dynamic(func() s.Attr {
				pad := float32(24)
				bottomExtra := float32(0)
				if a.isPhone() {
					pad = 12
					if a.mobileTabBarShown() {
						bottomExtra = mobileTabBarBottom + mobileTabBarHeight
					}
				}
				sa := a.effectiveSafeArea()
				topPad := max(pad+sa.Top, bar.Get().Height)
				return s.Padding(topPad, pad+sa.Right, pad+sa.Bottom+bottomExtra, pad+sa.Left)
			}),
		)
		panel.Style(
			s.MaxWidth(s.Percent(100)),
			s.MaxHeight(s.Percent(92)),
			s.Padding(padCard),
			s.Gap(12),
			s.Radius(radiusCard),
			s.Background(adaptiveInk.Dialog),
			s.BorderWidth(1),
			s.BorderColor(adaptiveInk.Line2),
		)
		a.wallpaperScrimSurface(back)
		widgets.BindSoftShadowFor(back, panel, func() widgets.SoftShadow {
			return widgets.SoftShadow{
				OffsetY: 18,
				Blur:    48,
				Radius:  radiusCard,
				Color:   s.RGBA(0, 0, 0, 0.4),
				Ground:  s.Transparent,
			}
		})
		fn(back, panel)
	})
}

// dialogWidth sizes a modal panel to desktop DIPs on desktop/tablet viewports
// and full available width inside dialogBase's margins on phone viewports.
func (a *App) dialogWidth(desktop float32) s.Attr {
	return s.Dynamic(func() s.Attr {
		if a.isPhone() {
			return s.Width(s.Fill)
		}
		return s.Width(desktop)
	})
}

func (a *App) wallpaperCards() bool {
	c := ui.Current()
	_ = a.sig.revThemes.Get()
	_ = a.sig.revThemeDraft.Get()
	dark := a.isDark(c)
	th := a.activeThemeDef()
	return ThemeHasWallpaperFor(th, dark) && ThemeBackgroundCardOpacityFor(th, dark) < 1
}

// scrollArea is a vertical scroll container: its children keep gutter
// clear at their trailing edge (scrollGutter for a list that runs to it, 0
// for content with room of its own), and an edge with more beyond it fades
// out (edgeFade, with EdgeFades). Size the area it returns, as by Grow.
func (a *App) scrollArea(key string, gutter float32, children func()) ui.Element {
	return a.scrollPane(key, gutter, func(scrollViewport) { children() })
}

// scrollPane also gives children the scroll view itself, for anchoring
// content as it changes size before the frame is presented.
func (a *App) scrollPane(key string, gutter float32, children func(scrollViewport)) ui.Element {
	st := a.scrollState(key)
	area := ui.Box().Key(key + "-area").Style(s.MinHeight(0))
	area.Children(func() {
		sc := ui.ScrollView().Key(key).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).TrackScroll(st)
		a.bindScrollbar(sc)
		a.watchScroll(key, st)
		a.applyPendingScrollEffect(key, st)
		cards := key != "album" && key != "activity"
		opts := scrollEdgeOptions{cards: cards, depth: uitheme.ScrollFadeRow, ground: adaptiveInk.Ground}
		if key == "settings" {
			opts.depth = uitheme.ScrollFade
		} else if key == "recognize" || key == "home-body" || key == "home-artist" {
			opts.ambient = true
		}
		edges := a.bindScrollEdges(sc, st, opts)
		if cards {
			switch key {
			case "settings":
				a.inScreen(ScreenSettings, func() { a.noteView(sc) })
			case "home", "home-body", "search", "artist":
				a.inScreen(ScreenHome, func() { a.noteView(sc) })
			default:
				a.noteView(sc)
			}
		}
		sc.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, gutter, 0, 0)).Children(func() { children(scrollViewport{Element: sc, Edges: edges}) })
		})
	})
	return area
}

// A flat surface can use a narrow inverse gradient. Over a hero's shadow
// or radial light, only the list's premultiplied ink can safely fade.
type scrollEdgeOptions struct {
	depth, padTop, padBottom float32
	cards, ambient, panel    bool
	toolbar                  *toolbarGlass
	ground                   s.Color
}

func (a *App) fadeEdges(sc ui.Element, st *ui.ScrollState) {
	a.bindScrollEdges(sc, st, scrollEdgeOptions{depth: uitheme.ScrollFade})
}

func (a *App) scrollGlassEdgeFade(sc ui.Element, st *ui.ScrollState, padTop, padBottom float32) {
	a.bindScrollEdges(sc, st, scrollEdgeOptions{
		depth: uitheme.ScrollFade, padTop: padTop, padBottom: padBottom,
		cards: true, ground: adaptiveInk.Ground,
	})
}

func (a *App) fadeEdgesSolid(sc ui.Element, st *ui.ScrollState) {
	a.bindScrollEdges(sc, st, scrollEdgeOptions{depth: uitheme.ScrollFadeRow, ground: adaptiveInk.Ground})
}

const toolbarGlassHeight = 40

// The first row moves during layout. ScrollState.Y is published after
// presentation, too late to reveal the glass on the frame that moved it.
type toolbarGlass struct {
	first  ui.Element
	inset  float32
	hidden *ui.Memo[bool]
}

func (g *toolbarGlass) track(row ui.ListRow) {
	ui.Effect(func() {
		if row.Index() == 0 {
			g.first = row.Element()
		} else if g.first == row.Element() {
			g.first = ui.Element{}
		}
	})
}

func (g *toolbarGlass) reveal(sc ui.Element) float32 {
	if !g.first.Valid() {
		// Row zero has scrolled out of the virtualized window.
		return 1
	}
	origin := sc.LayoutBounds().Y + toolbarGlassHeight + g.inset
	return textmorph.Smoothstep(0, tileGap, origin-g.first.LayoutBounds().Y)
}

func (a *App) toolbarListEdges(sc ui.Element, st *ui.ScrollState, depth float32, g *toolbarGlass) {
	// Scroll behind the toolbar without moving the resting content or thumb.
	sc.Style(s.Top(-toolbarGlassHeight), s.PaddingTop(toolbarGlassHeight+g.inset)).
		ScrollbarInsets(s.Pad(toolbarGlassHeight, 0, 0, 0))
	c := ui.Current()
	g.hidden = ui.NewMemo(func() bool {
		if !a.sig.edgeFades.Get() || c.PreparingGPU() || c.Preferences().ReduceTransparency {
			return true
		}
		_ = a.sig.fly.Get()
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
		if a.fly.moving || a.artistFly.moving {
			return true
		}
		if a.hasWallpaper(c) {
			_ = a.sig.revWallpaperPresented.Get()
			return !a.wallpaperPresented.Settled
		}
		return false
	})
	sc.Style(s.ClipInset(func() s.Inset {
		if g.hidden.Get() {
			return s.Inset{Top: toolbarGlassHeight}
		}
		return s.Inset{}
	}))
	// Hit the glass in the gaps between controls, never the hidden rows.
	ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(-toolbarGlassHeight), s.Height(toolbarGlassHeight),
		s.Invisible(g.hidden)).OnHover(func(bool) {})
	a.bindScrollEdges(sc, st, scrollEdgeOptions{toolbar: g, depth: depth, ground: adaptiveInk.Ground})
}

func (a *App) fadeEdgesPanel(sc ui.Element, st *ui.ScrollState) {
	a.bindScrollEdges(sc, st, scrollEdgeOptions{
		depth: uitheme.ScrollFadeRow, panel: true, ground: detailGround(),
	})
}

// detailEdgeFadeOpacity fades solid-theme scroll edge scrims smoothly in step
// with the album lower panel's ground transition so scrims stay offscreen-FBO
// free during flights while never drawing an opaque band over the under-screen.
func (a *App) detailEdgeFadeOpacity() float32 {
	a.ensureSignals()
	_ = a.sig.fly.Get()
	f := &a.fly
	if !f.moving || f.growing() {
		return 1
	}
	// flyRows already fades the list and strip together. Delaying the
	// strip beyond the ground reveals clipped rows in the meantime.
	return f.groundShown(false)
}

// Reuse the edge gradients and uniforms across repaints. A toolbar paints
// with its scrolling list, other views use a pass-through overlay.
func (a *App) scrollEdgeOverlay(sc ui.Element, opts scrollEdgeOptions) func(top, bottom float32, wall bool) {
	c := ui.Current()
	rootSize := c.Root().Size()
	var (
		topBand, bottom  float32
		isWall           bool
		topVals, botVals *shader.Values
	)
	topInk := float32(1)
	gradInk := topInk
	topGrad := uikit.ScrollFadeGradient(opts.ground, true, gradInk)
	botGrad := uikit.ScrollFadeGradient(opts.ground, false, 1)
	var overlay ui.Element
	if opts.toolbar != nil {
		// Paint with the list so the reveal sees this frame's row positions.
		overlay = sc
	} else {
		overlay = ui.Box().PassThrough(true).Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
		)
	}
	if opts.panel {
		overlay.Style(ui.LiveOpacity(a.detailEdgeFadeOpacity))
	}
	overlay.DrawOver(func(p *ui.Painter, r ui.Rect) {
		top := topBand
		if g := opts.toolbar; g != nil && top > 0 {
			reveal := g.reveal(sc)
			if reveal == 0 {
				top = 0
			} else {
				strip := ui.Rect{X: r.X, Y: r.Y, W: r.W, H: top}
				glass.Blur{Radius: 13}.PaintMaterial(p, strip, [4]float32{})
				// Mix the frosted strip back into the original backdrop. At
				// full strength only a third of the color reaches the controls.
				topInk = 0.32 * reveal
			}
		}
		if top <= 0 && bottom <= 0 {
			return
		}
		if isWall && !ui.Untrack(c.PreparingGPU) {
			ws := a.wallpaperPresented
			if ws.Ready && ws.Settled {
				rootRect := c.Root().LayoutBounds()
				if rootRect.W <= 0 || rootRect.H <= 0 {
					rootRect = r
				}
				texMap := wallpaperui.CoverTexMap(rootRect, ws.Hi)
				isSharp := float32(0)
				imgs := [4]*ui.Bitmap{ws.Hi, ws.Lo}
				if ws.IsSharp {
					isSharp = 1
					imgs = [4]*ui.Bitmap{ws.Hi}
				}
				drawStrip := func(vals **shader.Values, strip ui.Rect, isBottom, ink float32) {
					if *vals == nil {
						*vals = uikit.WallpaperEdgeFade.NewValues()
					}
					// A fading screen can paint into an opacity layer with
					// its own origin. Sample the wallpaper in window space.
					x, y := overlay.LocalToWindow(strip.X-r.X, strip.Y-r.Y)
					(*vals).
						Vec2(uikit.WefStripOrigin, x-rootRect.X, y-rootRect.Y).
						Vec4(uikit.WefTexMap, texMap[0], texMap[1], texMap[2], texMap[3]).
						Color(uikit.WefGround, ws.Ground).
						Color(uikit.WefVeil, ws.Veil).
						Float(uikit.WefIsSharp, isSharp).
						Float(uikit.WefIsBottom, isBottom).
						Float(uikit.WefInk, ink)
					uikit.WallpaperEdgeFade.Draw(p, strip, shader.Options{Values: *vals, Images: imgs})
				}
				if top > 0 {
					drawStrip(&topVals, ui.Rect{X: r.X, Y: r.Y, W: r.W, H: top}, 0, topInk)
				}
				if bottom > 0 {
					drawStrip(&botVals, ui.Rect{X: r.X, Y: r.Y + r.H - bottom, W: r.W, H: bottom}, 1, 1)
				}
				return
			}
		}
		if top > 0 {
			if gradInk != topInk {
				gradInk = topInk
				topGrad = uikit.ScrollFadeGradient(opts.ground, true, gradInk)
			}
			p.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: top}, topGrad, 0)
		}
		if bottom > 0 {
			p.FillGradient(ui.Rect{X: r.X, Y: r.Y + r.H - bottom, W: r.W, H: bottom}, botGrad, 0)
		}
	})
	// Theme changes can resolve an unchanged token to a new color.
	ui.Effect(func() {
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
		_ = a.isDark(c)
		_ = a.sig.revWallpaperPresented.Get()
		_ = rootSize.Get()
		overlay.Repaint()
	})
	return func(t, b float32, wall bool) {
		if topBand != t || bottom != b || isWall != wall {
			topBand, bottom, isWall = t, b, wall
			overlay.Repaint()
		}
	}
}

// bindScrollEdges chooses a single owner for both edges. The first layout
// of an anchored list and subsequent ScrollState updates use the same path.
func (a *App) bindScrollEdges(sc ui.Element, st *ui.ScrollState, opts scrollEdgeOptions) func(float32, float32) {
	c := ui.Current()
	size := sc.Size()
	var overlay func(float32, float32, bool)
	if opts.ground.IsSet() {
		overlay = a.scrollEdgeOverlay(sc, opts)
	}
	flying := ui.NewMemo(func() bool {
		_ = a.sig.fly.Get()
		return a.fly.moving || a.artistFly.moving
	})
	var active *shader.Shader
	var values *shader.Values
	var topUniform, bottomUniform shader.Uniform
	var lastTop, lastBottom float32
	type edgePaint struct {
		fx                                 *shader.Shader
		top, bottom, stripTop, stripBottom float32
		wall                               bool
	}
	resolve := func(y, maxY float32) edgePaint {
		var top, bottom, height float32
		if a.sig.edgeFades.Get() {
			depth := opts.depth
			// Even a short viewport retains a fully legible middle.
			height = size.Get().Height
			if height > 0 {
				depth = min(depth, height/4)
			}
			top, bottom = uikit.ScrollEdgeBands(y, maxY, opts.padTop, opts.padBottom, depth)
			if opts.toolbar != nil {
				top = 0
				if !opts.toolbar.hidden.Get() {
					top = toolbarGlassHeight
				}
			}
		}
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
		wall := a.hasWallpaper(c)
		preparing := c.PreparingGPU()
		// Lists can be fully visible while the cover is still moving.
		// The toolbar hides independently of its list's bottom strip.
		// A detail panel needs its own fade over wallpaper or the hero
		// shadow at its top. Flat solid panels keep the light scrim path.
		keepEdges := opts.toolbar != nil || opts.panel && (top > 0 || wall && bottom > 0)
		suspend := !keepEdges && flying.Get()
		glass := opts.panel && !suspend || opts.cards && !a.scrolling()
		var fx *shader.Shader
		var stripTop, stripBottom float32
		if glass && !preparing && a.wallpaperCards() {
			fx = uikit.WallpaperGlass
		} else if top > 0 || bottom > 0 {
			// A short detail list can end inside the hero's shadow too.
			layered := opts.panel && (top > 0 || height-bottom < detailPanelFeather) ||
				opts.ambient && a.backdropLit != nil && a.backdropLit.Get()
			canOverlay := overlay != nil && !layered
			if wall && canOverlay {
				_ = a.sig.revWallpaperPresented.Get()
				// A settled wallpaper without an image is the theme ground.
				canOverlay = a.wallpaperPresented.Settled && (!preparing || !a.wallpaperPresented.Ready)
			}
			if canOverlay && !(wall && suspend) {
				stripTop, stripBottom = top, bottom
			} else if !preparing && !(suspend && (runtime.GOOS == "js" || wall || opts.panel)) {
				fx = uikit.EdgeFade
			}
		}
		return edgePaint{fx, top, bottom, stripTop, stripBottom, wall}
	}
	apply := func(edge edgePaint) {
		if overlay != nil {
			overlay(edge.stripTop, edge.stripBottom, edge.wall)
		}
		fx, top, bottom := edge.fx, edge.top, edge.bottom
		if fx == active && top == lastTop && bottom == lastBottom {
			return
		}
		lastTop, lastBottom = top, bottom
		if fx == nil {
			if active != nil {
				active, values = nil, nil
				sc.Effect(nil)
			}
			return
		}
		switched := fx != active
		if switched {
			active = fx
			values = fx.NewValues()
			topUniform, bottomUniform = fx.Uniform("Top"), fx.Uniform("Bottom")
		}
		values.Float(topUniform, top).Float(bottomUniform, bottom)
		if switched {
			sc.Effect(fx.Effect(shader.Options{Values: values}))
		} else {
			sc.Repaint()
		}
	}
	paint := func(y, maxY float32) { apply(resolve(y, maxY)) }
	if opts.panel {
		// A fractional panel translation can round the scroll clip one
		// pixel past the solid strip. Keep that pixel inside its opaque
		// end without extending the strip into the next section.
		edge := ui.NewMemo(func() edgePaint { return resolve(st.Y(), st.MaxY()) })
		sc.Style(s.ClipInset(func() s.Inset {
			if edge.Get().stripBottom == 0 {
				return s.Inset{}
			}
			return s.Inset{Bottom: 1 / (c.Scale().Get() * c.Zoom())}
		}))
		ui.Effect(func() { apply(edge.Get()) })
	} else {
		ui.Effect(func() { paint(st.Y(), st.MaxY()) })
	}
	return paint
}

// noteView registers the visible viewport for cover flights. A list that
// scrolls behind toolbar glass registers its outer area so the moving cover
// stays clipped at the toolbar's lower edge.
func (a *App) noteView(sc ui.Element) {
	f := &a.fly
	f.viewEls = append(f.viewEls, screenEl{el: sc, screen: f.mountScreen, hasScreen: f.hasMountScreen})
	ui.OnCleanup(func() {
		for i, se := range f.viewEls {
			if se.el == sc {
				f.viewEls = append(f.viewEls[:i], f.viewEls[i+1:]...)
				break
			}
		}
	})
}

// scrollbarAlpha computes the current scrollbar thumb alpha for the overlay
// fade state so theme switches preserve resting overlay scrollbar visibility.
func (a *App) scrollbarAlpha(c *ui.Context) float32 {
	if a.ScrollbarsAlways {
		return 0.34
	}
	if a.scrolledAt.IsZero() {
		return 0
	}
	since := c.Now().Sub(a.scrolledAt)
	switch {
	case since < scrollHold:
		return 0.34
	case since < scrollHold+scrollFadeOut:
		return 0.34 * (1 - float32(since-scrollHold)/float32(scrollFadeOut))
	default:
		return 0
	}
}

// scrollbars installs a watch that updates sig.scrollAlpha as scroll
// containers move and fade out after scrollHold, repainting only scroll
// containers via Element.ScrollbarStyle instead of calling SetTheme.
func (a *App) scrollbars() {
	a.ensureSignals()
	c := ui.Current()
	var cancel func()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	})
	var onTimer func()
	onTimer = func() {
		cancel = nil
		if a.scrolledAt.IsZero() {
			a.sig.scrolling.Set(false)
			a.bumpScrolled()
			return
		}
		since := c.Now().Sub(a.scrolledAt)
		if since < scrollHold {
			cancel = c.After(scrollHold-since, onTimer)
			return
		}
		a.sig.scrolling.Set(false)
		a.bumpScrolled()
	}
	// Sleep through the hold, then let the display pace the fade. A
	// 16 ms timer skips every other refresh on high-rate displays.
	fade := ui.OnFrame(func(ui.Frame) bool {
		alpha := a.scrollbarAlpha(c)
		a.sig.scrollAlpha.Set(alpha)
		return alpha > 0 && !a.ScrollbarsAlways && !a.sig.scrolling.Peek()
	})
	fade.Stop()
	ui.Watch(a.sig.scrolled.Get, func(_, _ uint64) {
		fade.Stop()
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if !a.scrolledAt.IsZero() {
			since := c.Now().Sub(a.scrolledAt)
			switch {
			case since < scrollHold:
				cancel = c.After(scrollHold-since, onTimer)
			case !a.ScrollbarsAlways && since < scrollHold+scrollFadeOut:
				fade.Start()
			case a.sig.scrolling.Peek():
				cancel = c.After(0, onTimer)
			}
		}
		a.sig.scrollAlpha.Set(a.scrollbarAlpha(c))
	})
}

// scrolling reports whether a list moved within scrollHold, or whether the
// album page moves in or out.
func (a *App) scrolling() bool {
	if a.sig.ready {
		if a.sig.scrolling.Get() {
			return true
		}
		_ = a.sig.fly.Get()
		return a.fly.moving
	}
	c := a.uiCtx()
	if a.fly.moving {
		return true
	}
	since := c.Now().Sub(a.scrolledAt)
	return !a.scrolledAt.IsZero() && since < scrollHold
}
