package ui

import (
	"runtime"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"amdl/apps/desktop/internal/widgets"
)

// Scroll bars, in DIPs. MyGo draws the thumbs over the content, in the
// theme's color, at all times; the app hides them at rest where the desktop
// does (ScrollbarsAlways), and keeps lists clear of them.
const (
	// scrollThumb is a thumb's width.
	scrollThumb = 6
	// scrollGutter is the room a list keeps at its trailing edge, so that a
	// thumb never covers its text.
	scrollGutter = 12
	// scrollFade is the most a list's edge fades out over while more is
	// beyond it, instead of showing a line cut in half. The band grows
	// from nothing as the list scrolls (fadeEdges), so it never appears at
	// once.
	scrollFade = 28
	// scrollFadeRamp is how many DIPs of band the edge gains for each DIP
	// scrolled, until scrollFade.
	scrollFadeRamp = 2
	// scrollHold is how long thumbs stay after the content stops moving,
	// and scrollFadeOut how long they take to go, as macOS's overlay
	// scrollers.
	scrollHold    = 700 * time.Millisecond
	scrollFadeOut = 250 * time.Millisecond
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

// edgeFadeSource fades what an element draws to nothing towards its top over
// Top DIPs, and towards its bottom over Bottom, 0 for an edge that stays:
// what goes under the edge thins out over whatever is behind, a backdrop
// lit by an album or a plain ground.
const edgeFadeSource = `package main

var Top float
var Bottom float

func faded(pos vec2, color vec4) vec4 {
	k := 1.0
	if Top > 0 {
		k *= smoothstep(0, Top, pos.y)
	}
	if Bottom > 0 {
		k *= smoothstep(0, Bottom, rectSize().y-pos.y)
	}
	return color * k
}
`

var edgeFade = widgets.MustPrepareShader(edgeFadeSource + `
func ColorEffect(pos vec2, color vec4) vec4 {
	return faded(pos, color)
}
`)

// A fixed-point blend loses the wallpaper's dither behind translucent
// surfaces. Mix the premultiplied layer with the live wallpaper in float,
// after any edge fades, and quantize only the final colour.
// Transpose the noise so it is not correlated with the wallpaper's own.
var wallpaperGlass = widgets.MustCompileBackdrop(edgeFadeSource + `
func ColorEffect(pos vec2, color vec4) vec4 {
	fg := faded(pos, color)
	if fg.a <= 0 || fg.a >= 1 {
		return fg
	}
	bg := backdropAt(pos)
	if bg.a < 1 {
		return fg
	}
	return finishBackdrop(fg + bg * (1 - fg.a), pos.yx * pixelScale())
}
`)

// wallpaperGlassFill composites a uniform translucent surface color directly
// against the live wallpaper in float32 with IGN dithering, matching
// wallpaperGlass bit-for-bit without allocating an offscreen FBO or wrapping
// animated child subtrees (such as the sidebar's downloading StageBar).
var wallpaperGlassFill = widgets.MustCompileBackdrop(`package main

var Tint vec4

func Fragment(dst vec4, pos vec2) vec4 {
	fg := vec4(Tint.rgb * Tint.a, Tint.a)
	if fg.a <= 0 || fg.a >= 1 {
		return fg
	}
	bg := backdropAt(pos)
	if bg.a < 1 {
		return fg
	}
	return finishBackdrop(fg + bg * (1 - fg.a), pos.yx * pixelScale())
}
`)

var wgfTint = wallpaperGlassFill.Uniform("Tint")

// wallpaperEdgeFade paints only the narrow top or bottom edge-fade strip
// (<=28 DIP) over a wallpaper-backed ScrollView by reconstructing the exact
// wallpaper color (+ dim veil + optional translucent panel tint) at
// premultiplied alpha (1 - smoothstep). Because (1-k)*W + k*(fg + W*(1-fg.a))
// == k*fg + W*(1 - k*fg.a), this matches full-viewport edgeFade algebraically
// with zero offscreen FBO and zero readBackdrop, keeping MyGo's copyMoved
// scroll ink reuse active across the entire ScrollView.
var wallpaperEdgeFade = widgets.MustPrepareShader(`package main

var StripOrigin vec2
var TexMap vec4
var Ground vec4
var Veil vec4
var PanelTint vec4
var IsSharp float
var IsBottom float
var Opacity float

func Fragment(dst vec4, pos vec2) vec4 {
	cover := Opacity
	if IsBottom >= -0.5 {
		h := max(rectSize().y, 1.0)
		d := pos.y
		if IsBottom > 0.5 {
			d = h - pos.y
		}
		cover = (1.0 - smoothstep(0.0, h, d)) * Opacity
	}
	if cover <= 0.001 {
		return vec4(0.0)
	}
	u := (StripOrigin + pos) * TexMap.xy + TexMap.zw
	col := vec3(0.0)
	if IsSharp > 0.5 {
		s := image0Sample(u)
		col = s.rgb + Ground.rgb * (1.0 - s.a)
	} else {
		col = (image0Sample(u).rgb * 256.0 + image1Sample(u).rgb) / 257.0
	}
	col = mix(col, Veil.rgb, Veil.a)
	if PanelTint.a > 0.001 {
		col = mix(col, PanelTint.rgb, PanelTint.a)
	}
	n := (fract(52.982919 * fract(dot(dst.xy, vec2(0.06711056, 0.00583715)))) - 0.5) / 255.0
	col = clamp(col + vec3(n), vec3(0.0), vec3(1.0))
	return vec4(col * cover, cover)
}
`)

var (
	wefStripOrigin = wallpaperEdgeFade.Uniform("StripOrigin")
	wefTexMap      = wallpaperEdgeFade.Uniform("TexMap")
	wefGround      = wallpaperEdgeFade.Uniform("Ground")
	wefVeil        = wallpaperEdgeFade.Uniform("Veil")
	wefPanelTint   = wallpaperEdgeFade.Uniform("PanelTint")
	wefIsSharp     = wallpaperEdgeFade.Uniform("IsSharp")
	wefIsBottom    = wallpaperEdgeFade.Uniform("IsBottom")
	wefOpacity     = wallpaperEdgeFade.Uniform("Opacity")
)

// glassTintSurface paints a uniform translucent surface color on el directly
// over the wallpaper in float32 (zero offscreen FBO). When wallpaperLayer has
// a settled presented texture, it composites directly via wallpaperEdgeFade
// (zero readBackdrop / zero Vulkan pass break); during crossfades, async blur
// builds, or synthetic backdrop tests without wallpaperLayer, it falls back
// seamlessly to wallpaperGlassFill (backdropAt).
func (a *App) glassTintSurface(el ui.Element, tint func() s.Color) {
	c := ui.Current()
	rootSize := c.Root().Size()
	fillVals := wallpaperGlassFill.NewValues()
	directVals := wallpaperEdgeFade.NewValues()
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
		fillVals.Color(wgfTint, curTint)
		if !active {
			active = true
			el.Draw(func(p *ui.Painter, r ui.Rect) {
				ws := a.wallpaperPresented
				if ws.ready && ws.settled {
					rootRect := c.Root().LayoutBounds()
					if rootRect.W <= 0 || rootRect.H <= 0 {
						rootRect = r
					}
					texMap := coverTexMap(rootRect, ws.hi)
					panelTint := curTint
					if th := p.Theme(); th != nil {
						panelTint = th.Resolve(curTint)
					}
					isSharp := float32(0)
					imgs := [4]*ui.Bitmap{ws.hi, ws.lo}
					if ws.isSharp {
						isSharp = 1
						imgs = [4]*ui.Bitmap{ws.hi}
					}
					directVals.
						Vec2(wefStripOrigin, r.X-rootRect.X, r.Y-rootRect.Y).
						Vec4(wefTexMap, texMap[0], texMap[1], texMap[2], texMap[3]).
						Color(wefGround, ws.ground).
						Color(wefVeil, ws.veil).
						Color(wefPanelTint, panelTint).
						Float(wefIsSharp, isSharp).
						Float(wefIsBottom, -1).
						Float(wefOpacity, 1)
					wallpaperEdgeFade.Draw(p, r, shader.Options{Values: directVals, Images: imgs})
					return
				}
				wallpaperGlassFill.Draw(p, r, shader.Options{Values: fillVals})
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
			el.Effect(wallpaperGlass.Effect(shader.Options{}))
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
			el.Effect(wallpaperGlass.Effect(shader.Options{}))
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
				return s.Padding(pad+sa.Top, pad+sa.Right, pad+sa.Bottom+bottomExtra, pad+sa.Left)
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

// dialogFocusRingBleed matches MyGo's default outward focus ring extent
// (FocusRingOffset=1 + FocusRingWidth=2 = 3 DIP). dialogScroll expands the
// scroll clip rect by this margin and pads content back by the same amount so
// edge-aligned controls keep their exact layout bounds without clipped rings.
const dialogFocusRingBleed = 3

// dialogScroll creates a vertical ScrollView for dialog, sheet, and popover
// bodies with 3 DIP outward clip bleed so focus rings on edge controls are
// never clipped. Inside a stretched Column, omit style.Width(style.Fill) so
// Margin(-dialogFocusRingBleed) expands symmetrically past both edges.
func dialogScroll(key any, extra ...s.Attr) ui.Element {
	attrs := make([]s.Attr, 0, len(extra)+2)
	attrs = append(attrs, s.Margin(-dialogFocusRingBleed), s.Padding(dialogFocusRingBleed))
	attrs = append(attrs, extra...)
	return withOptionalKey(ui.ScrollView(), key).Style(attrs...)
}

func (a *App) wallpaperCards() bool {
	c := ui.Current()
	_ = a.sig.revThemes.Get()
	_ = a.sig.revThemeDraft.Get()
	dark := a.isDark(c)
	th := a.activeThemeDef()
	return ThemeHasWallpaperFor(th, dark) && ThemeBackgroundCardOpacityFor(th, dark) < 1
}

var (
	edgeFadeTop    = edgeFade.Uniform("Top")
	edgeFadeBottom = edgeFade.Uniform("Bottom")
)

// scrollArea is a vertical scroll container: its children keep gutter
// clear at their trailing edge (scrollGutter for a list that runs to it, 0
// for content with room of its own), and an edge with more beyond it fades
// out (edgeFade, with EdgeFades). Size the area it returns, as by Grow.
func (a *App) scrollArea(key string, gutter float32, children func()) ui.Element {
	return a.scrollPane(key, gutter, func(scrollViewport) { children() })
}

type scrollViewport struct {
	ui.Element
	// ScrollState reports the position after presentation. A view that
	// anchors during layout can also set the edges for this first paint.
	edges func(y, maxY float32)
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
		// The album and activity lists already sit inside one glass panel.
		cards := key != "album" && key != "activity"
		// Settings and Recognize have no radial backdrop on non-wallpaper themes, so solid
		// edge scrims avoid a full-viewport edgeFade FBO on every scroll frame.
		// On wallpaper themes, all scrollPane views use zero-FBO 28-DIP wallpaper edge strips.
		solid := key == "settings" || key == "recognize"
		effectEdges := a.scrollEffectInset(sc, st, cards, solid, true, 0, 0)
		var overlayEdges func(float32, float32)
		edges := func(y, maxY float32) {
			effectEdges(y, maxY)
			if overlayEdges != nil {
				overlayEdges(y, maxY)
			}
		}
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
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, gutter, 0, 0)).Children(func() { children(scrollViewport{sc, edges}) })
		})
		overlayEdges = a.scrollEdgeOverlayInset(key, st, func() s.Color { return adaptiveInk.Ground }, nil, cards, solid, false, 0, 0)
	})
	return area
}

// fadeEdges fades the edges of sc, a scroll container scrolled by st, that
// have more beyond them (edgeFade, with EdgeFades).
func (a *App) fadeEdges(sc ui.Element, st *ui.ScrollState) {
	a.scrollEffectInset(sc, st, false, false, false, 0, 0)
}

// scrollEdgeBands returns top and bottom edge-fade heights, excluding static
// list padding so short lists and scrolled-to-end items stay crisp.
func scrollEdgeBands(y, maxY, padTop, padBottom float32) (top, bottom float32) {
	if rem := y - padTop; rem > 1 {
		top = min(scrollFade, scrollFadeRamp*rem)
	}
	if rem := maxY - y - padBottom; rem > 1 {
		bottom = min(scrollFade, scrollFadeRamp*rem)
	}
	return top, bottom
}

// scrollGlassEdgeFade keeps float32-dithered wallpaperGlass on settled side
// rail lists and hands off to zero-FBO 28-DIP edge strips while scrolling so
// copyMoved scroll reuse stays active without full-viewport scroll FBOs.
func (a *App) scrollGlassEdgeFade(key string, sc ui.Element, st *ui.ScrollState, padTop, padBottom float32) {
	a.scrollEffectInset(sc, st, true, true, true, padTop, padBottom)
	a.scrollEdgeOverlayInset(key, st, func() s.Color { return adaptiveInk.Ground }, nil, true, true, false, padTop, padBottom)
}

// fadeEdgesSolid uses lightweight top/bottom gradient scrims over an opaque
// solid theme ground, and zero-FBO 28-DIP wallpaper edge strips on settled
// wallpaper themes, so scroll lists over the transparent canvas never fall back
// to a full-viewport edgeFade FBO.
func (a *App) fadeEdgesSolid(key string, sc ui.Element, st *ui.ScrollState, ground func() s.Color, opacity func() float32) {
	a.scrollEffectInset(sc, st, false, true, true, 0, 0)
	a.scrollEdgeOverlayInset(key, st, ground, opacity, false, true, false, 0, 0)
}

// fadeEdgesPanel is like fadeEdgesSolid for scroll lists sitting inside a
// translucent glass panel over the wallpaper (such as Album / Detail lower
// panels), tinting the 28-DIP wallpaper edge strip with ground().
func (a *App) fadeEdgesPanel(key string, sc ui.Element, st *ui.ScrollState, ground func() s.Color, opacity func() float32) {
	a.scrollEffectInset(sc, st, false, true, true, 0, 0)
	a.scrollEdgeOverlayInset(key, st, ground, opacity, false, true, true, 0, 0)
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
	return f.groundShown(false) * smoothstep(0.5, 1, f.light())
}

// scrollUsesWallpaperGlass reports whether a card-bearing ScrollView should
// keep float32-dithered wallpaperGlass at rest. While actively scrolling or
// flying, ScrollView drops the full-viewport FBO and hands edge fading to the
// zero-FBO 28-DIP wallpaperEdgeFade strip so MyGo copyMoved reuse stays active.
func (a *App) scrollUsesWallpaperGlass(c *ui.Context, cards bool) bool {
	if !cards {
		return false
	}
	return a.wallpaperCards() && !c.PreparingGPU() && !a.scrolling()
}

// scrollEdgeOverlayInset paints top/bottom edge-fade strips from a single
// persistent pass-through leaf without wrapping the ScrollView in an offscreen
// FBO (preserving MyGo copyMoved scroll reuse). On solid themes it paints a
// solid-ground gradient; on settled wallpaper themes it paints a 28-DIP
// wallpaperEdgeFade strip matching wallpaperLayer's authoritative presented
// texture (+ optional translucent panel tint when inPanel is true).
func (a *App) scrollEdgeOverlayInset(key string, st *ui.ScrollState, ground func() s.Color, opacity func() float32, cards, solidOK, inPanel bool, padTop, padBottom float32) func(float32, float32) {
	c := ui.Current()
	rootSize := c.Root().Size()
	var (
		show          bool
		isWall        bool
		top           float32
		bottom        float32
		bg            s.Color
		lastResolved  s.Color
		lastThemeRev  uint64
		lastDraftRev  uint64
		lastPresRev   uint64
		lastRootSize  ui.Size
		lastDark      bool
		lastPreparing bool
		hasGrad       bool
		topGrad       ui.LinearGradient
		botGrad       ui.LinearGradient
		topVals       *shader.Values
		botVals       *shader.Values
	)
	overlay := ui.Box().PassThrough(true).Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
	)
	if opacity != nil {
		overlay.Style(ui.LiveOpacity(opacity))
	}
	overlay.Draw(func(p *ui.Painter, r ui.Rect) {
		if !show || (top <= 0 && bottom <= 0) {
			return
		}
		if isWall && !ui.Untrack(c.PreparingGPU) {
			ws := a.wallpaperPresented
			if ws.ready && ws.settled {
				rootRect := c.Root().LayoutBounds()
				if rootRect.W <= 0 || rootRect.H <= 0 {
					rootRect = r
				}
				texMap := coverTexMap(rootRect, ws.hi)
				var panelTint s.Color
				if inPanel {
					if th := p.Theme(); th != nil {
						panelTint = th.Resolve(bg)
					} else {
						panelTint = bg
					}
				}
				isSharp := float32(0)
				imgs := [4]*ui.Bitmap{ws.hi, ws.lo}
				if ws.isSharp {
					isSharp = 1
					imgs = [4]*ui.Bitmap{ws.hi}
				}
				drawStrip := func(vals **shader.Values, strip ui.Rect, isBottom float32) {
					if *vals == nil {
						*vals = wallpaperEdgeFade.NewValues()
					}
					(*vals).
						Vec2(wefStripOrigin, strip.X-rootRect.X, strip.Y-rootRect.Y).
						Vec4(wefTexMap, texMap[0], texMap[1], texMap[2], texMap[3]).
						Color(wefGround, ws.ground).
						Color(wefVeil, ws.veil).
						Color(wefPanelTint, panelTint).
						Float(wefIsSharp, isSharp).
						Float(wefIsBottom, isBottom).
						Float(wefOpacity, 1)
					wallpaperEdgeFade.Draw(p, strip, shader.Options{Values: *vals, Images: imgs})
				}
				if top > 0 {
					drawStrip(&topVals, ui.Rect{X: r.X, Y: r.Y, W: r.W, H: top}, 0)
				}
				if bottom > 0 {
					drawStrip(&botVals, ui.Rect{X: r.X, Y: r.Y + r.H - bottom, W: r.W, H: bottom}, 1)
				}
				return
			}
		}
		if top > 0 {
			p.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: top}, topGrad, 0)
		}
		if bottom > 0 {
			p.FillGradient(ui.Rect{X: r.X, Y: r.Y + r.H - bottom, W: r.W, H: bottom}, botGrad, 0)
		}
	})
	update := func(y, maxY float32, canShow, wall bool, nextBG s.Color, themeRev, draftRev, presRev uint64, rsz ui.Size, dark, preparing bool) {
		var nextTop, nextBottom float32
		if canShow && a.sig.edgeFades.Peek() {
			nextTop, nextBottom = scrollEdgeBands(y, maxY, padTop, padBottom)
		}
		bgChanged := canShow && (!hasGrad || nextBG != bg)
		if bgChanged {
			bg = nextBG
			topGrad = scrollFadeGradient(bg, true)
			botGrad = scrollFadeGradient(bg, false)
			hasGrad = true
		}
		resolved := nextBG
		if canShow {
			if th := c.Theme(); th != nil {
				resolved = th.Resolve(nextBG)
			}
		}
		themeChanged := canShow && (themeRev != lastThemeRev || draftRev != lastDraftRev || dark != lastDark || resolved != lastResolved ||
			wall != isWall || preparing != lastPreparing || (wall && (presRev != lastPresRev || rsz != lastRootSize)))
		if canShow == show && wall == isWall && nextTop == top && nextBottom == bottom && !bgChanged && !themeChanged {
			return
		}
		show, isWall, top, bottom = canShow, wall, nextTop, nextBottom
		if canShow {
			lastThemeRev, lastDraftRev, lastPresRev = themeRev, draftRev, presRev
			lastRootSize, lastDark, lastResolved, lastPreparing = rsz, dark, resolved, preparing
		}
		overlay.Repaint()
	}
	ui.Effect(func() {
		themeRev := a.sig.revThemes.Get()
		draftRev := a.sig.revThemeDraft.Get()
		dark := a.isDark(c)
		wall := ThemeHasWallpaperFor(a.activeThemeDef(), dark)
		preparing := c.PreparingGPU()
		var presRev uint64
		var rsz ui.Size
		flying := false
		usingGlass := false
		wallSettled := false
		if wall {
			presRev = a.sig.revWallpaperPresented.Get()
			rsz = rootSize.Get()
			wallSettled = a.wallpaperPresented.settled
			usingGlass = a.scrollUsesWallpaperGlass(c, cards)
			if opacity == nil {
				_ = a.sig.fly.Get()
				flying = a.fly.moving || a.artistFly.moving
			}
		}
		canShow := a.sig.edgeFades.Get() && ((wall && wallSettled && !flying && !usingGlass) || (!wall && solidOK))
		var nextBG s.Color
		if canShow {
			nextBG = ground()
		}
		if canShow {
			update(st.Y(), st.MaxY(), true, wall, nextBG, themeRev, draftRev, presRev, rsz, dark, preparing)
		} else {
			update(0, 0, false, wall, nextBG, themeRev, draftRev, presRev, rsz, dark, preparing)
		}
	})
	return func(y, maxY float32) {
		dark := ui.Untrack(func() bool { return a.isDark(c) })
		wall := ThemeHasWallpaperFor(a.activeThemeDef(), dark)
		flying := wall && opacity == nil && (a.fly.moving || a.artistFly.moving)
		wallSettled := wall && a.wallpaperPresented.settled
		usingGlass := wall && ui.Untrack(func() bool { return a.scrollUsesWallpaperGlass(c, cards) })
		canShow := a.sig.edgeFades.Peek() && ((wall && wallSettled && !flying && !usingGlass) || (!wall && solidOK))
		var nextBG s.Color
		if canShow {
			nextBG = ui.Untrack(ground)
		}
		preparing := ui.Untrack(c.PreparingGPU)
		rsz := ui.Untrack(rootSize.Get)
		update(y, maxY, canShow, wall, nextBG, a.sig.revThemes.Peek(), a.sig.revThemeDraft.Peek(), a.sig.revWallpaperPresented.Peek(), rsz, dark, preparing)
	}
}

func scrollFadeGradient(bg s.Color, top bool) ui.LinearGradient {
	stops := make([]ui.GradientStop, 0, 9)
	for i := 0; i <= 8; i++ {
		t := float32(i) / 8
		k := t * t * (3 - 2*t)
		if top {
			k = 1 - k
		}
		stops = append(stops, ui.GradientStop{At: t, Color: bg.Alpha(k)})
	}
	return ui.LinearGradient{Angle: 180, Stops: stops}
}

func (a *App) scrollEffectInset(sc ui.Element, st *ui.ScrollState, cards, solid, hasOverlay bool, padTop, padBottom float32) func(float32, float32) {
	c := ui.Current()
	var lastHeight float32
	var glass func() bool
	if cards {
		glass = ui.NewMemo(func() bool {
			return a.scrollUsesWallpaperGlass(c, true)
		}).Get
	}
	// Avoid nesting a full-viewport edgeFade FBO inside a fading screen's
	// LiveOpacity group layer during album/artist flights.
	flyingMemo := ui.NewMemo(func() bool {
		_ = a.sig.fly.Get()
		return a.fly.moving || a.artistFly.moving
	}).Get
	var active *shader.Shader
	var values *shader.Values
	var topUniform, bottomUniform shader.Uniform
	var lastTop, lastBottom float32
	paint := func(y, maxY float32) {
		dark := ui.Untrack(func() bool { return a.isDark(c) })
		wall := ThemeHasWallpaperFor(a.activeThemeDef(), dark)
		flying := flyingMemo()
		wallSettled := wall && a.wallpaperPresented.settled
		overlayHandles := hasOverlay && ((wall && wallSettled) || (!wall && solid))
		skipEdgeFade := overlayHandles || ((runtime.GOOS == "js" || wall) && flying)
		var fx *shader.Shader
		var top, bottom float32
		if a.sig.edgeFades.Peek() {
			top, bottom = scrollEdgeBands(y, maxY, padTop, padBottom)
		}
		if glass != nil && glass() {
			fx = wallpaperGlass
		} else if !c.PreparingGPU() && (top > 0 || bottom > 0) && !skipEdgeFade {
			fx = edgeFade
		}
		// Ordinary fades keep child paint reuse.
		var h float32
		if fx == nil && (top > 0 || bottom > 0) {
			h = sc.Size().Get().Height
			if h <= 0 {
				h = sc.LayoutBounds().H
			}
		}
		if fx == active && top == lastTop && bottom == lastBottom && h == lastHeight {
			return
		}
		lastTop, lastBottom, lastHeight = top, bottom, h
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
	ui.Effect(func() {
		if solid || hasOverlay {
			_ = a.sig.revThemes.Get()
			_ = a.sig.revThemeDraft.Get()
			_ = a.sig.revWallpaperPresented.Get()
		}
		_ = flyingMemo()
		if a.sig.edgeFades.Get() {
			paint(st.Y(), st.MaxY())
		} else {
			paint(0, 0)
		}
	})
	return paint
}

// scrollEdgeMask samples the same smoothstep as faded in edgeFadeSource.
// Only the first and last few DIPs fall outside the fully opaque span.
func scrollEdgeMask(height, top, bottom float32) ui.Mask {
	var stops []ui.GradientStop
	add := func(at, t float32) {
		stops = append(stops, ui.GradientStop{At: at, Color: s.RGBA(255, 255, 255, t*t*(3-2*t))})
	}
	span := max(height, top+bottom)
	const steps = 8
	for i := 0; top > 0 && i <= steps; i++ {
		t := float32(i) / steps
		add(t*top/span, t)
	}
	for i := steps; bottom > 0 && i >= 0; i-- {
		t := float32(i) / steps
		add(1-t*bottom/span, t)
	}
	return ui.Mask{Image: ui.LinearGradient{Angle: 180, Stops: stops}}
}

// noteView notes sc, a scroll container of a screen the album page flies
// from or to, for flightClip: the page's own containers are not noted.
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
