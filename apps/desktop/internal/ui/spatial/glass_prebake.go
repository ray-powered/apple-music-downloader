package spatial

import (
	"math"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"amdl/apps/desktop/internal/widgets"
)

// PlayerLightSnap publishes the live albumLight backdrop state from
// playerBackdrop so Wasm popovers can render zero-FBO Liquid Glass directly
// from the same 4x4 cover aura without capturing or blurring the framebuffer.
type PlayerLightSnap struct {
	Prev, Cur *ui.Canvas
	OldColor  s.Color
	NewColor  s.Color
	Phase     float32
	Blend     float32
	View      ui.Rect
	Moving    bool
	Ready     bool
}

type deckPopoverGlassMode uint8

const (
	DeckPopoverGlassAuto deckPopoverGlassMode = iota // Material on desktop, album-light glass on js/wasm
	DeckPopoverGlassWasm                             // force 0-FBO album-light glass (tests/comparisons)
	DeckPopoverGlassFlat                             // force legacy flat rgba(16,19,28,.88) (comparisons)
)

// Package-internal test switches (zero in production).
var (
	DeckPopoverGlassModeForTest deckPopoverGlassMode
	CoverShadowForceForTest     bool
	SpatialBlurForceForTest     bool
)

// deckAlbumGlassShader reproduces macOS dark-mode Liquid Glass (curved bezel
// lens refraction, dark tone compression, deckPopoverGlass tint, and top/bottom
// hairline specular rim) directly from albumLight's 4x4 cover canvases — zero
// framebuffer copies and zero offscreen blur FBOs.
var deckAlbumGlassShader = widgets.MustPrepareShader(`package main

var Time float
var Blend float
var Old vec4
var New vec4
var ViewRect vec4  // x, y, w, h of backdrop in window DIPs
var PanelPos vec2  // panel origin in window DIPs
var Radius float   // corner radius in DIPs
var Tint vec4      // straight RGBA tint (alpha pre-scaled by 0.88)

func roundedBoxSDF(p, halfSize vec2, r float) float {
	q := abs(p) - halfSize + vec2(r)
	return length(max(q, vec2(0.0))) + min(max(q.x, q.y), 0.0) - r
}

func boxNormal(p, halfSize vec2, r float) vec2 {
	q := abs(p) - halfSize + vec2(r)
	sg := vec2(1.0, 1.0)
	if p.x < 0.0 {
		sg.x = -1.0
	}
	if p.y < 0.0 {
		sg.y = -1.0
	}
	if q.x > 0.0 || q.y > 0.0 {
		g := max(q, vec2(0.0))
		l := max(length(g), 1e-4)
		return sg * (g / l)
	}
	if q.x > q.y {
		return vec2(sg.x, 0.0)
	}
	return vec2(0.0, sg.y)
}

func squircleLens(t, bezel float) float {
	if bezel <= 0.0 || t >= bezel {
		return 0.0
	}
	u := 1.0 - max(t, 0.0)/bezel
	u3 := u * u * u
	v := max(1.0-u3*u, 1e-5)
	a := sqrt(v * sqrt(v))
	b := u3
	n := max(sqrt(a*a+b*b), 1e-5)
	sn := b / n
	cs := a / n
	st := sn / 1.5
	ct := sqrt(max(1.0-st*st, 1e-5))
	return (sn*ct - cs*st) / max(cs*ct+sn*st, 1e-4) / 1.1180340
}

func sampleAlbumLight(uv vec2) vec3 {
	uv = clamp(uv, vec2(0.0), vec2(1.0))
	t := Time * 0.21
	flow := vec2(0.19*sin(uv.y*4.1+t)+0.11*cos(uv.x*2.1-0.57*t),
		0.18*cos(uv.x*3.4-0.79*t)+0.13*sin(uv.y*3.1+0.61*t))
	v := vec2(0.5) + 3.0*clamp(0.1+uv*0.8+flow, vec2(0.0), vec2(1.0))
	f := fract(v - 0.5)
	v += f*f*(3.0-2.0*f) - f
	art := mix(image0Sample(v).rgb, image1Sample(v).rgb, Blend)
	seed := mix(Old.rgb, New.rgb, Blend)
	c := mix(seed, art, 0.65)
	y := dot(c, vec3(0.26, 0.61, 0.13))
	c = max(vec3(0.0), c+(c-vec3(y))*0.55)
	light := 0.252 + 0.117*y + 0.048*sin(uv.y*5.2+flow.x*3.0+0.7*t)
	light += 0.042*cos(uv.x*6.6-uv.y*2.5+0.64*t)
	shade := c / (y + 0.064)
	rgb := mix(vec3(0.85, 0.95, 1.13), shade, 0.75) * light
	rgb = rgb / max(1.0, dot(rgb, vec3(0.26, 0.61, 0.13))/0.41)
	return min(rgb, vec3(1.0))
}

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	halfSz := sz * 0.5
	r := min(Radius, min(halfSz.x, halfSz.y))
	p := pos - halfSz
	d := roundedBoxSDF(p, halfSz, r)
	a := clamp(0.5-d*pixelScale(), 0.0, 1.0)
	if a <= 0.0 {
		return vec4(0.0)
	}
	t := max(-d, 0.0)
	shortSide := min(sz.x, sz.y)
	bezel := min(36.0, shortSide*0.5)
	rimWidth := 1.25
	n := vec2(0.0, 1.0)
	if t < bezel || t < 3.0*rimWidth {
		n = boxNormal(p, halfSz, r)
	}
	q := pos
	if t < bezel {
		refract := min(bezel*1.15, shortSide*0.45)
		q = q - n*(refract*squircleLens(t, bezel))
	}
	viewSize := max(ViewRect.zw, vec2(1.0))
	uv := (PanelPos + q - ViewRect.xy) / viewSize
	bg := sampleAlbumLight(uv)

	// Dark-mode macOS Regular Liquid Glass tone compression (0.15..0.51) + subtle vibrancy.
	luma := dot(bg, vec3(0.26, 0.61, 0.13))
	sat := clamp(vec3(luma)+(bg-vec3(luma))*1.22, vec3(0.0), vec3(1.0))
	toned := vec3(0.15) + sat*0.36

	// Apply deckPopoverGlass tint.
	c := toned + (Tint.rgb-toned)*Tint.a

	// Top/bottom Liquid Glass specular rim sheen.
	if t < 3.0*rimWidth {
		rr := t / rimWidth
		lit := 0.28 * exp(-rr*rr)
		// Subtle diagonal-vertical light direction matching NSGlassEffectView.
		l := 0.28 + 0.72*abs(dot(n, vec2(0.22, 0.975)))
		c = c + (vec3(l)-c)*lit
	}

	// Minimal triangular dither to keep smooth dark glass banding-free.
	h := fract(sin(dot(dst.xy, vec2(12.9898, 78.233))) * 43758.5453)
	c = clamp(c+(h-0.5)/255.0, vec3(0.0), vec3(1.0))
	return vec4(c*a, a)
}
`)

var (
	dagTime     = deckAlbumGlassShader.Uniform("Time")
	dagBlend    = deckAlbumGlassShader.Uniform("Blend")
	dagOld      = deckAlbumGlassShader.Uniform("Old")
	dagNew      = deckAlbumGlassShader.Uniform("New")
	dagViewRect = deckAlbumGlassShader.Uniform("ViewRect")
	dagPanelPos = deckAlbumGlassShader.Uniform("PanelPos")
	dagRadius   = deckAlbumGlassShader.Uniform("Radius")
	dagTint     = deckAlbumGlassShader.Uniform("Tint")
)

type DeckWasmGlass struct {
	P    *GlassState
	vals *shader.Values
}

func (g *DeckWasmGlass) PaintMaterial(paint *ui.Painter, box ui.Rect, radii [4]float32) {
	if box.W <= 0 || box.H <= 0 {
		return
	}
	// When real backdrop blur is unavailable (software / 2D Canvas Wasm
	// fallback, ReduceTransparency, or unready albumLight), paint a high-opacity
	// dark charcoal surface (>= 0.96 alpha) with a crisp hairline rim so album
	// artwork and bright title text never bleed through the menu (w16-web-wasm-deep-09).
	fallback := s.RGBA(16, 19, 28, 0.97)
	if paint.Preferences().ReduceTransparency || g.P == nil || !g.P.Light.Ready ||
		(!paint.Accelerated() && DeckPopoverGlassModeForTest != DeckPopoverGlassWasm) {
		paint.FillRadii(box, radii, fallback)
		rad := max(max(radii[0], radii[1]), max(radii[2], radii[3]))
		paint.Border(box, s.RGBA(255, 255, 255, 0.14), 1, rad)
		return
	}
	light := &g.P.Light
	if light.Moving && !paint.ReduceMotion() {
		paint.AnimationFrameRate(30)
	}
	if g.vals == nil {
		g.vals = deckAlbumGlassShader.NewValues()
	}
	rad := max(max(radii[0], radii[1]), max(radii[2], radii[3]))
	tint := DeckPopoverGlass.Tint
	tintAlpha := float32(tint.A) / 255.0 * 0.88
	g.vals.
		Float(dagTime, light.Phase).
		Float(dagBlend, light.Blend).
		Color(dagOld, light.OldColor).
		Color(dagNew, light.NewColor).
		Vec4(dagViewRect, light.View.X, light.View.Y, light.View.W, light.View.H).
		Vec2(dagPanelPos, box.X, box.Y).
		Float(dagRadius, rad).
		Vec4(dagTint, float32(tint.R)/255.0, float32(tint.G)/255.0, float32(tint.B)/255.0, tintAlpha)
	deckAlbumGlassShader.Draw(paint, box, shader.Options{
		Values: g.vals,
		Images: [4]*ui.Bitmap{light.Prev.Bitmap(), light.Cur.Bitmap()},
	})
}

func UseWasmDeckGlass() bool {
	switch DeckPopoverGlassModeForTest {
	case DeckPopoverGlassWasm:
		return true
	case DeckPopoverGlassFlat:
		return false
	default:
		return runtime.GOOS == "js"
	}
}

// --- Pre-baked Gaussian soft shadow for cover play/pause icon ---

type CoverShadowKey struct {
	icon   *ui.SVG
	size   int
	scaleQ int
}

const (
	coverIconShadowSigma = float32(1.65)
	coverIconShadowAlpha = float32(0.85)
)

func (p *GlassState) PaintCoverIconShadow(paint *ui.Painter, r ui.Rect, icon *ui.SVG, size float32) {
	if icon == nil || size <= 0 {
		return
	}
	if !paint.Accelerated() && !CoverShadowForceForTest {
		iconBox := ui.Rect{
			X: r.X + (r.W-size)/2,
			Y: r.Y + (r.H-size)/2,
			W: size,
			H: size,
		}
		paint.Icon(icon, iconBox, s.RGBA(0, 0, 0, 0.45))
		return
	}
	scaleQ := int(math.Round(float64(Clamp32(paint.Scale(), 1, 2) * 4)))
	if scaleQ < 4 {
		scaleQ = 4
	}
	sizeInt := max(1, int(math.Round(float64(size))))
	key := CoverShadowKey{icon: icon, size: sizeInt, scaleQ: scaleQ}
	pad := float32(math.Ceil(float64(3.2 * coverIconShadowSigma)))
	wDIP := float32(sizeInt) + 2*pad
	hDIP := wDIP

	cv := p.iconShadows[key]
	if cv == nil {
		sc := float32(scaleQ) / 4
		wPx := max(1, int(math.Ceil(float64(wDIP*sc))))
		hPx := max(1, int(math.Ceil(float64(hDIP*sc))))
		sx := float32(wPx) / wDIP
		sy := float32(hPx) / hDIP

		src := ui.NewCanvas(wPx, hPx)
		src.Draw(paint, func(cp *ui.Painter) {
			cp.Transform(ui.Scaling(sx, sy), func() {
				cp.Icon(icon, ui.Rect{X: pad, Y: pad, W: float32(sizeInt), H: float32(sizeInt)}, s.RGBA(0, 0, 0, coverIconShadowAlpha))
			})
		})
		rect := ui.Rect{W: float32(wPx), H: float32(hPx)}
		tmp := ui.NewCanvas(wPx, hPx)
		vH := lyricGaussPassShader.NewValues().Vec2(lgDir, 1, 0).Float(lgSigma, coverIconShadowSigma*sx)
		tmp.Draw(paint, func(cp *ui.Painter) {
			lyricGaussPassShader.Draw(cp, rect, shader.Options{Values: vH, Images: [4]*ui.Bitmap{src.Bitmap()}})
		})
		cv = ui.NewCanvas(wPx, hPx)
		vV := lyricGaussPassShader.NewValues().Vec2(lgDir, 0, 1).Float(lgSigma, coverIconShadowSigma*sy)
		cv.Draw(paint, func(cp *ui.Painter) {
			lyricGaussPassShader.Draw(cp, rect, shader.Options{Values: vV, Images: [4]*ui.Bitmap{tmp.Bitmap()}})
		})
		if p.iconShadows == nil {
			p.iconShadows = make(map[CoverShadowKey]*ui.Canvas, 4)
		}
		p.iconShadows[key] = cv
		p.IconShadowBakes++
	}

	dst := ui.Rect{
		X: r.X + (r.W-wDIP)/2,
		Y: r.Y + (r.H-hDIP)/2,
		W: wDIP,
		H: hDIP,
	}
	paint.Image(cv.Bitmap(), dst, ui.FillBox)
}

// --- Pre-baked 0.5x Gaussian blur for idle 3D Spatial Stage under non-EC-3 prompt ---

type spatialPromptBlurKey struct {
	wDIP, hDIP       int
	firstPerson      bool
	camAz, camPitch  float32
	camDist, fpvZoom float32
	walkX, walkY     float32
	yaw, pitch, roll float64
	focus, height    float64
}

type spatialPromptBlurCache struct {
	key       spatialPromptBlurKey
	canvas    *ui.Canvas
	blendVals *shader.Values
	bakes     int
}

const spatialPromptBlurSigma = float32(4.5)

func (st *SpatialStageState) PaintWithPromptBlur(paint *ui.Painter, r ui.Rect, blurMix float32) {
	if r.W < 4 || r.H < 4 {
		return
	}
	if blurMix <= 0.004 || (!paint.Accelerated() && !SpatialBlurForceForTest) {
		st.Paint(paint, r)
		return
	}

	wDIP := max(1, int(math.Ceil(float64(r.W))))
	hDIP := max(1, int(math.Ceil(float64(r.H))))
	fpv := st.FirstPerson.Peek()
	key := spatialPromptBlurKey{
		wDIP:        wDIP,
		hDIP:        hDIP,
		firstPerson: fpv,
		camAz:       st.CamAz,
		camPitch:    st.CamPitch,
		camDist:     st.CamDist,
		fpvZoom:     st.FpvZoom,
		walkX:       st.WalkX,
		walkY:       st.WalkY,
		focus:       st.Focus.Peek(),
		height:      st.Height.Peek(),
	}
	if fpv {
		key.yaw, key.pitch, key.roll = st.Yaw, st.Pitch, st.Roll
	}

	if st.promptBlur.canvas == nil || st.promptBlur.key != key {
		// Bake the static idle 3D Acoustic Dome once at 1x, then run a 2-pass
		// separable Gaussian blur into a single 0.5x canvas (Nyquist-exact for
		// sigma = 4.5 DIP and 16x fewer pixels than 2x Retina).
		src := ui.NewCanvas(wDIP, hDIP)
		src.Draw(paint, func(cp *ui.Painter) {
			st.Paint(cp, ui.Rect{W: float32(wDIP), H: float32(hDIP)})
		})
		dstW := max(1, (wDIP+1)/2)
		dstH := max(1, (hDIP+1)/2)
		dstRect := ui.Rect{W: float32(dstW), H: float32(dstH)}
		sx := float32(dstW) / float32(wDIP)
		sy := float32(dstH) / float32(hDIP)

		tmp := ui.NewCanvas(dstW, dstH)
		vH := lyricGaussPassShader.NewValues().Vec2(lgDir, 1, 0).Float(lgSigma, spatialPromptBlurSigma*sx)
		tmp.Draw(paint, func(cp *ui.Painter) {
			lyricGaussPassShader.Draw(cp, dstRect, shader.Options{Values: vH, Images: [4]*ui.Bitmap{src.Bitmap()}})
		})
		out := ui.NewCanvas(dstW, dstH)
		vV := lyricGaussPassShader.NewValues().Vec2(lgDir, 0, 1).Float(lgSigma, spatialPromptBlurSigma*sy)
		out.Draw(paint, func(cp *ui.Painter) {
			lyricGaussPassShader.Draw(cp, dstRect, shader.Options{Values: vV, Images: [4]*ui.Bitmap{tmp.Bitmap()}})
		})
		st.promptBlur.canvas = out
		st.promptBlur.key = key
		st.promptBlur.bakes++
	}

	if blurMix >= 0.996 {
		paint.Image(st.promptBlur.canvas.Bitmap(), r, ui.FillBox)
		return
	}
	// Smooth crossfade while switching Atmos <-> non-Atmos: draw sharp dome
	// underneath and blend the pre-baked blurred dome on top.
	st.Paint(paint, r)
	if st.promptBlur.blendVals == nil {
		st.promptBlur.blendVals = lyricBlurBlendShader.NewValues()
	}
	st.promptBlur.blendVals.Float(lbbWeight0, blurMix).Float(lbbWeight1, 0)
	lyricBlurBlendShader.Draw(paint, r, shader.Options{
		Values: st.promptBlur.blendVals,
		Images: [4]*ui.Bitmap{st.promptBlur.canvas.Bitmap()},
	})
}

// GlassState retains the live album light and shadow bakes for one player.
type GlassState struct {
	Light           PlayerLightSnap
	iconShadows     map[CoverShadowKey]*ui.Canvas
	IconShadowBakes int
}

var DeckWhite = s.RGB(255, 255, 255)
