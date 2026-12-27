package uikit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/widgets"
)

// Leave the outer eighth clear so the last sliver of a cover disappears
// before it touches the clip. Smootherstep keeps the same flat-ended
// profile for a composited layer and for the inverse wallpaper overlay.
const edgeProfile = `
func edgeInk(d, span float) float {
	t := clamp((8.0*d/span - 1.0)/7.0, 0.0, 1.0)
	return t*t*t*(10.0 + t*(6.0*t - 15.0))
}
`

// edgeFadeSource fades what an element draws to nothing towards its top over
// Top DIPs, and towards its bottom over Bottom, 0 for an edge that stays:
// what goes under the edge thins out over whatever is behind, a backdrop
// lit by an album or a plain ground.
const edgeFadeSource = `package main

var Top float
var Bottom float
` + edgeProfile + `

func faded(pos vec2, color vec4) vec4 {
	k := 1.0
	if Top > 0 {
		k *= edgeInk(pos.y, Top)
	}
	if Bottom > 0 {
		k *= edgeInk(rectSize().y-pos.y, Bottom)
	}
	return color * k
}
`

var EdgeFade = widgets.MustPrepareShader(edgeFadeSource + `
func ColorEffect(pos vec2, color vec4) vec4 {
	return faded(pos, color)
}
`)

// A fixed-point blend loses the wallpaper's dither behind translucent
// surfaces. Mix the premultiplied layer with the live wallpaper in float,
// after any edge fades, and quantize only the final colour.
// Transpose the noise so it is not correlated with the wallpaper's own.
var WallpaperGlass = widgets.MustCompileBackdrop(edgeFadeSource + `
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

// WallpaperGlassFill composites a uniform translucent surface color directly
// against the live wallpaper in float32 with IGN dithering, matching
// wallpaperGlass bit-for-bit without allocating an offscreen FBO or wrapping
// animated child subtrees (such as the sidebar's downloading StageBar).
var WallpaperGlassFill = widgets.MustCompileBackdrop(`package main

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

var WgfTint = WallpaperGlassFill.Uniform("Tint")

// WallpaperEdgeFade paints only the narrow top or bottom edge-fade strip
// over a wallpaper-backed ScrollView by reconstructing the exact
// wallpaper color (+ dim veil + optional translucent panel tint) at
// premultiplied alpha (1 - edgeInk * Ink). Because (1-k)*W + k*(fg + W*(1-fg.a))
// == k*fg + W*(1 - k*fg.a), this matches full-viewport edgeFade algebraically
// with zero offscreen FBO and zero readBackdrop, keeping MyGo's copyMoved
// scroll ink reuse active across the entire ScrollView.
var WallpaperEdgeFade = widgets.MustPrepareShader(`package main

var StripOrigin vec2
var TexMap vec4
var Ground vec4
var Veil vec4
var PanelTint vec4
var IsSharp float
var IsBottom float
var Ink float
` + edgeProfile + `

func Fragment(dst vec4, pos vec2) vec4 {
	cover := 1.0
	if IsBottom >= -0.5 {
		h := max(rectSize().y, 1.0)
		d := pos.y
		if IsBottom > 0.5 {
			d = h - pos.y
		}
		cover = 1.0 - edgeInk(d, h) * Ink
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
	WefStripOrigin = WallpaperEdgeFade.Uniform("StripOrigin")
	WefTexMap      = WallpaperEdgeFade.Uniform("TexMap")
	WefGround      = WallpaperEdgeFade.Uniform("Ground")
	WefVeil        = WallpaperEdgeFade.Uniform("Veil")
	WefPanelTint   = WallpaperEdgeFade.Uniform("PanelTint")
	WefIsSharp     = WallpaperEdgeFade.Uniform("IsSharp")
	WefIsBottom    = WallpaperEdgeFade.Uniform("IsBottom")
	WefInk         = WallpaperEdgeFade.Uniform("Ink")
)

// DialogFocusRingBleed matches MyGo's default outward focus ring extent
// (FocusRingOffset=1 + FocusRingWidth=2 = 3 DIP). dialogScroll expands the
// scroll clip rect by this margin and pads content back by the same amount so
// edge-aligned controls keep their exact layout bounds without clipped rings.
const DialogFocusRingBleed = 3

// DialogScroll creates a vertical ScrollView for dialog, sheet, and popover
// bodies with 3 DIP outward clip bleed so focus rings on edge controls are
// never clipped. Inside a stretched Column, omit style.Width(style.Fill) so
// Margin(-dialogFocusRingBleed) expands symmetrically past both edges.
func DialogScroll(key any, extra ...s.Attr) ui.Element {
	attrs := make([]s.Attr, 0, len(extra)+2)
	attrs = append(attrs, s.Margin(-DialogFocusRingBleed), s.Padding(DialogFocusRingBleed))
	attrs = append(attrs, extra...)
	return withOptionalKey(ui.ScrollView(), key).Style(attrs...)
}

var (
	EdgeFadeTop    = EdgeFade.Uniform("Top")
	EdgeFadeBottom = EdgeFade.Uniform("Bottom")
)

type ScrollViewport struct {
	ui.Element
	// ScrollState reports the position after presentation. A view that
	// anchors during layout can also set the edges for this first paint.
	Edges func(y, maxY float32)
}

// ScrollEdgeBands returns top and bottom edge-fade heights, excluding static
// list padding so short lists and scrolled-to-end items stay crisp.
func ScrollEdgeBands(y, maxY, padTop, padBottom, depth float32) (top, bottom float32) {
	if rem := y - padTop; rem > 1 {
		top = min(depth, uitheme.ScrollFadeRamp*rem)
	}
	if rem := maxY - y - padBottom; rem > 1 {
		bottom = min(depth, uitheme.ScrollFadeRamp*rem)
	}
	return top, bottom
}

// Sample edgeProfile for MyGo gradients, including the software mask.
const edgeSteps = 16

func edgeInk(t float32) float32 {
	t = max(0, (8*t-1)/7)
	return t * t * t * (10 + t*(6*t-15))
}

func ScrollFadeGradient(bg s.Color, top bool, ink float32) ui.LinearGradient {
	stops := make([]ui.GradientStop, 0, edgeSteps+1)
	for i := 0; i <= edgeSteps; i++ {
		t := float32(i) / edgeSteps
		d := t
		if !top {
			d = 1 - t
		}
		stops = append(stops, ui.GradientStop{At: t, Color: bg.Alpha(1 - edgeInk(d)*ink)})
	}
	return ui.LinearGradient{Angle: 180, Stops: stops}
}

// ScrollEdgeMask samples the same profile as the edge shader.
// Only the first and last few DIPs fall outside the fully opaque span.
func ScrollEdgeMask(height, top, bottom float32) ui.Mask {
	var stops []ui.GradientStop
	add := func(at, t float32) {
		stops = append(stops, ui.GradientStop{At: at, Color: s.RGBA(255, 255, 255, edgeInk(t))})
	}
	span := max(height, top+bottom)
	for i := 0; top > 0 && i <= edgeSteps; i++ {
		t := float32(i) / edgeSteps
		add(t*top/span, t)
	}
	for i := edgeSteps; bottom > 0 && i >= 0; i-- {
		t := float32(i) / edgeSteps
		add(1-t*bottom/span, t)
	}
	return ui.Mask{Image: ui.LinearGradient{Angle: 180, Stops: stops}}
}
