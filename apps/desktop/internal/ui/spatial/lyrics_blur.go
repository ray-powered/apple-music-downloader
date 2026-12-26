package spatial

import (
	"math"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"amdl/apps/desktop/internal/widgets"
)

// LyricForcePrebakedForTest lets deterministic CPU unit tests exercise the
// Wasm pre-baked Gaussian shaders even when paint.Accelerated() is false or on
// non-js hosts. Zero in production.
var LyricForcePrebakedForTest bool

func UsePrebakedLyricBlur() bool {
	return runtime.GOOS == "js" || LyricForcePrebakedForTest
}

func UsePrebakedLyricShader(paint *ui.Painter) bool {
	return paint.Accelerated() || LyricForcePrebakedForTest
}

// lyricGaussPassShader executes one 1D pass (horizontal or vertical) of an
// exact 21-tap separable Gaussian blur over image0. Using normalized UVs lets
// each pass cleanly downsample at <=2x with hardware bilinear filtering.
var lyricGaussPassShader = widgets.MustPrepareShader(`package main

var Dir vec2    // (1, 0) horizontal, (0, 1) vertical
var Sigma float // standard deviation in destination canvas pixels

func Fragment(dst vec4, pos vec2) vec4 {
	srcSize := image0Size()
	dstSize := rectSize()
	uv := pos / dstSize
	if Sigma <= 0.05 {
		in0 := step(vec2(0.0), uv) - step(vec2(1.0), uv)
		return image0Sample(uv*srcSize) * (in0.x * in0.y)
	}
	stepSrc := Dir * (srcSize / dstSize)
	inv2s2 := 0.5 / (Sigma * Sigma)
	sum := vec4(0.0)
	wSum := 0.0
	for i := -10; i <= 10; i++ {
		fi := float(i)
		w := exp(-fi * fi * inv2s2)
		p := uv*srcSize + stepSrc*fi
		in := step(vec2(0.0), p) - step(srcSize, p)
		sum += image0Sample(p) * (w * in.x * in.y)
		wSum += w
	}
	return sum / max(wSum, 1e-5)
}
`)

var (
	lgDir   = lyricGaussPassShader.Uniform("Dir")
	lgSigma = lyricGaussPassShader.Uniform("Sigma")
)

// lyricBlurBlendShader composites up to two pre-baked Gaussian blur tiers
// (image0 = nearer tier, image1 = farther tier) in a single GPU quad pass with
// linear premultiplied weights, requiring zero per-frame blur FBOs.
var lyricBlurBlendShader = widgets.MustPrepareShader(`package main

var Weight0 float
var Weight1 float

func Fragment(dst vec4, pos vec2) vec4 {
	uv := pos / rectSize()
	out := vec4(0.0)
	if Weight0 > 0.001 {
		out += image0Sample(uv*image0Size()) * Weight0
	}
	if Weight1 > 0.001 {
		out += image1Sample(uv*image1Size()) * Weight1
	}
	return out
}
`)

var (
	lbbWeight0 = lyricBlurBlendShader.Uniform("Weight0")
	lbbWeight1 = lyricBlurBlendShader.Uniform("Weight1")
)

// lyricSkeletonBarShader draws a single softly blurred skeleton pill bar
// analytically (zero offscreen blur FBO) for the loading placeholder.
var lyricSkeletonBarShader = widgets.MustPrepareShader(`package main

var BarRect vec4  // x, y, w, h in quad-local DIPs
var Sigma float   // blur sigma in DIPs
var BarColor vec4 // straight sRGB RGBA

func Fragment(dst vec4, pos vec2) vec4 {
	px := 1.0 / max(pixelScale(), 1.0)
	rad := BarRect.w * 0.5
	ax := BarRect.x + rad
	bx := BarRect.x + BarRect.z - rad
	cy := BarRect.y + rad
	cx := clamp(pos.x, ax, bx)
	dist := length(pos-vec2(cx, cy)) - rad
	spread := max(Sigma*1.4142135, px)
	// Fast Abramowitz-Stegun erf approximation (matches widgets/glow.go).
	x := dist / spread
	a := abs(x)
	q := 1.0 + (0.278393+(0.230389+0.078108*a*a)*a)*a
	q *= q
	cov := 0.5 - 0.5*sign(x)*(1.0-1.0/(q*q))
	al := clamp(BarColor.a*cov, 0.0, 1.0)
	return vec4(BarColor.rgb*al, al)
}
`)

var (
	lsbBarRect  = lyricSkeletonBarShader.Uniform("BarRect")
	lsbSigma    = lyricSkeletonBarShader.Uniform("Sigma")
	lsbBarColor = lyricSkeletonBarShader.Uniform("BarColor")
)

type lyricBlurKey struct {
	wDIP, hDIP int
	tag        uint8 // 0 = main line, 1 = pronunciation, 2 = translation
}

// lyricBlurPyramid holds three pre-baked true-Gaussian depth tiers for a single
// text layout (near at native HiDPI scale up to 2x, mid at 1x, far at 0.5x).
type lyricBlurPyramid struct {
	key       lyricBlurKey
	pad       float32
	sigma1    float32
	sigma2    float32
	sigma3    float32
	sharp     *ui.Canvas
	blur1     *ui.Canvas
	blur2     *ui.Canvas
	blur3     *ui.Canvas
	blendVals *shader.Values
	Bakes     int // diagnostic counter for regression tests
}

// LyricRowBlur keeps independent pre-baked Gaussian pyramids for the main lyric
// line and optional secondary line (pronunciation/translation) of inactive rows
// on Wasm. Separating the pyramids ensures toggling translation/pronunciation
// never invalidates the main line cache and lets non-active secondary lines
// fade in smoothly across the 300ms transition with zero per-frame rebakes.
// The single active row's sung-syllable halo stays on native Element.Blur so
// sharp glyphs are clipped before blurring for an exact letter-hugging glow.
type LyricRowBlur struct {
	Main  lyricBlurPyramid
	Extra lyricBlurPyramid
}

func lyricBlurSigmas(font float32) (sigma1, sigma2, sigma3 float32) {
	sigma1 = max(0.36, font*0.011) // ~0.36–0.44 DIP (depth 1, Retina 2x)
	sigma2 = max(1.30, font*0.042) // ~1.30–1.68 DIP (depth 2–3, 1x)
	sigma3 = max(2.60, font*0.088) // ~2.60–3.52 DIP (depth 4–5, 0.5x)
	return sigma1, sigma2, sigma3
}

func (py *lyricBlurPyramid) ensure(paint *ui.Painter, layout *ui.TextLayout, font float32, tag uint8) {
	sigma1, sigma2, sigma3 := lyricBlurSigmas(font)
	pad := float32(math.Ceil(float64(3.2 * sigma3)))
	// Size strictly from the text layout's own intrinsic bounds (never from the
	// animated row container height) so 300ms translation/pronunciation height
	// transitions never invalidate or rebake cached Gaussian canvases.
	wDIP := max(1, int(math.Ceil(float64(layout.Width+2*pad))))
	hDIP := max(1, int(math.Ceil(float64(layout.Height+2*pad))))
	key := lyricBlurKey{wDIP: wDIP, hDIP: hDIP, tag: tag}
	if py.sharp != nil && py.blur1 != nil && py.blur2 != nil && py.blur3 != nil && py.key == key {
		return
	}

	// Render sharp text once into a 1x DIP canvas without Transform(Scaling)
	// (avoids a MyGo Canvas.Draw transformed-glyph drop bug on 2x CJK runs and
	// keeps Wasm VRAM ~4x smaller per row).
	src := ui.NewCanvas(wDIP, hDIP)
	src.Draw(paint, func(cp *ui.Painter) {
		cp.Text(layout, pad, pad, DeckWhite)
	})

	bakeFrom := func(in *ui.Bitmap, dstW, dstH int, sigmaX, sigmaY float32) *ui.Canvas {
		rect := ui.Rect{W: float32(dstW), H: float32(dstH)}
		tmp := ui.NewCanvas(dstW, dstH)
		vH := lyricGaussPassShader.NewValues().Vec2(lgDir, 1, 0).Float(lgSigma, sigmaX)
		tmp.Draw(paint, func(cp *ui.Painter) {
			lyricGaussPassShader.Draw(cp, rect, shader.Options{Values: vH, Images: [4]*ui.Bitmap{in}})
		})
		out := ui.NewCanvas(dstW, dstH)
		vV := lyricGaussPassShader.NewValues().Vec2(lgDir, 0, 1).Float(lgSigma, sigmaY)
		out.Draw(paint, func(cp *ui.Painter) {
			lyricGaussPassShader.Draw(cp, rect, shader.Options{Values: vV, Images: [4]*ui.Bitmap{tmp.Bitmap()}})
		})
		return out
	}

	// Pyramid hops stay <=2x each so hardware bilinear filtering is Nyquist-exact:
	//   sharp: 1x DIP crisp source canvas -> exact 0..sigma1 linear blend (zero alpha dip)
	//   blur1: 1x DIP from src            -> d=1 near focus roll-off
	//   blur2: 0.5x DIP from src          -> d=2..3 mid-field blur (4x fewer pixels)
	//   blur3: 0.5x DIP from blur2 using associative Gaussian delta
	//          sigmaDelta = sqrt(sigma3^2 - sigma2^2) -> d=4..5 far blur
	halfW := max(1, (wDIP+1)/2)
	halfH := max(1, (hDIP+1)/2)
	sx := float32(halfW) / float32(wDIP)
	sy := float32(halfH) / float32(hDIP)
	sigmaDelta := float32(math.Sqrt(float64(max(0, sigma3*sigma3-sigma2*sigma2))))
	py.sharp = src
	py.blur1 = bakeFrom(src.Bitmap(), wDIP, hDIP, sigma1, sigma1)
	py.blur2 = bakeFrom(src.Bitmap(), halfW, halfH, sigma2*sx, sigma2*sy)
	py.blur3 = bakeFrom(py.blur2.Bitmap(), halfW, halfH, sigmaDelta*sx, sigmaDelta*sy)
	py.key = key
	py.pad = pad
	py.sigma1 = sigma1
	py.sigma2 = sigma2
	py.sigma3 = sigma3
	py.Bakes++
}

func (py *lyricBlurPyramid) Paint(paint *ui.Painter, x, y float32, layout *ui.TextLayout, font, sigma, alpha float32, tag uint8) {
	if layout == nil || alpha <= 0.004 {
		return
	}
	py.ensure(paint, layout, font, tag)

	dst := ui.Rect{X: x - py.pad, Y: y - py.pad, W: float32(py.key.wDIP), H: float32(py.key.hDIP)}
	if py.blendVals == nil {
		py.blendVals = lyricBlurBlendShader.NewValues()
	}

	switch {
	case sigma < py.sigma1:
		// Blend retained 2x sharp canvas and near-tier blur in a single linear
		// premultiplied shader pass so combined opacity stays exact (1.0*alpha)
		// across the entire hover/focus transition with zero Porter-Duff dip.
		t := Clamp32(sigma/py.sigma1, 0, 1)
		py.blendVals.Float(lbbWeight0, (1-t)*alpha).Float(lbbWeight1, t*alpha)
		lyricBlurBlendShader.Draw(paint, dst, shader.Options{
			Values: py.blendVals,
			Images: [4]*ui.Bitmap{py.sharp.Bitmap(), py.blur1.Bitmap()},
		})
	case sigma < py.sigma2:
		t := Clamp32((sigma-py.sigma1)/(py.sigma2-py.sigma1), 0, 1)
		py.blendVals.Float(lbbWeight0, (1-t)*alpha).Float(lbbWeight1, t*alpha)
		lyricBlurBlendShader.Draw(paint, dst, shader.Options{
			Values: py.blendVals,
			Images: [4]*ui.Bitmap{py.blur1.Bitmap(), py.blur2.Bitmap()},
		})
	case sigma < py.sigma3:
		t := Clamp32((sigma-py.sigma2)/(py.sigma3-py.sigma2), 0, 1)
		py.blendVals.Float(lbbWeight0, (1-t)*alpha).Float(lbbWeight1, t*alpha)
		lyricBlurBlendShader.Draw(paint, dst, shader.Options{
			Values: py.blendVals,
			Images: [4]*ui.Bitmap{py.blur2.Bitmap(), py.blur3.Bitmap()},
		})
	default:
		py.blendVals.Float(lbbWeight0, 0).Float(lbbWeight1, alpha)
		lyricBlurBlendShader.Draw(paint, dst, shader.Options{
			Values: py.blendVals,
			Images: [4]*ui.Bitmap{nil, py.blur3.Bitmap()},
		})
	}
}

func PaintSoftSkeletonBar(paint *ui.Painter, vals **shader.Values, bar ui.Rect, sigma float32, col s.Color) {
	if sigma <= 0.1 || !UsePrebakedLyricShader(paint) {
		paint.Fill(bar, col, bar.H/2)
		return
	}
	pad := float32(math.Ceil(float64(2.8 * sigma)))
	quad := ui.Rect{
		X: bar.X - pad,
		Y: bar.Y - pad,
		W: bar.W + 2*pad,
		H: bar.H + 2*pad,
	}
	if *vals == nil {
		*vals = lyricSkeletonBarShader.NewValues()
	}
	(*vals).
		Vec4(lsbBarRect, pad, pad, bar.W, bar.H).
		Float(lsbSigma, sigma).
		Color(lsbBarColor, col)
	lyricSkeletonBarShader.Draw(paint, quad, shader.Options{Values: *vals})
}
