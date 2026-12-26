package wallpaper

import (
	"image"
	"math"

	"github.com/egoist/mygo/ui"
)

type blur16Pair struct {
	Hi  *ui.Bitmap
	Lo  *ui.Bitmap
	w   int
	h   int
	q16 []uint16 // w * h * 3 packed 16-bit RGB channels for zero-FBO composite snapshots
}

func rgbaBytesToFloatRGB(pix []byte, w, h int) []float32 {
	small := make([]float32, w*h*3)
	for i := range w * h {
		p := i * 4
		o := i * 3
		small[o] = float32(pix[p]) / 255
		small[o+1] = float32(pix[p+1]) / 255
		small[o+2] = float32(pix[p+2]) / 255
	}
	return small
}

func fitInside(w, h, maxSide int) (int, int) {
	if w <= maxSide && h <= maxSide {
		return max(1, w), max(1, h)
	}
	if w >= h {
		return maxSide, max(1, h*maxSide/w)
	}
	return max(1, w*maxSide/h), maxSide
}

// CoverTexMap computes the Cover-fit affine map from rect DIP pos to texel
// coordinates for imageNSample: u = pos*xy + zw.
func CoverTexMap(r ui.Rect, bmp *ui.Bitmap) [4]float32 {
	if bmp == nil || r.W <= 0 || r.H <= 0 {
		return [4]float32{1, 1, 0, 0}
	}
	sw, sh := bmp.Size()
	if sw <= 0 || sh <= 0 {
		return [4]float32{1, 1, 0, 0}
	}
	fsw, fsh := float32(sw), float32(sh)
	scale := max(r.W/fsw, r.H/fsh)
	if scale <= 0 {
		return [4]float32{1, 1, 0, 0}
	}
	inv := 1 / scale
	offX := (fsw*scale - r.W) * 0.5 * inv
	offY := (fsh*scale - r.H) * 0.5 * inv
	return [4]float32{inv, inv, offX, offY}
}

// BuildBlur16 computes a true floating-point separable Gaussian blur on src
// and packs each RGB channel at 16-bit precision (65,536 levels) into hi/lo
// byte bitmaps for zero-banding reconstruction in wallpaperBlur16Shader.
func BuildBlur16(src []float32, w, h int, blurDIP float32) *blur16Pair {
	quant := func(v float32) uint16 {
		if v <= 0 {
			return 0
		}
		if v >= 1 {
			return 65535
		}
		return uint16(float64(v)*65535.0 + .5)
	}
	if blurDIP <= 0.05 {
		hiImg := image.NewRGBA(image.Rect(0, 0, w, h))
		loImg := image.NewRGBA(image.Rect(0, 0, w, h))
		q16 := make([]uint16, w*h*3)
		for y := range h {
			for x := range w {
				o := (y*w + x) * 3
				rq, gq, bq := quant(src[o]), quant(src[o+1]), quant(src[o+2])
				q16[o], q16[o+1], q16[o+2] = rq, gq, bq
				i := (y*w + x) * 4
				hi, lo := hiImg.Pix[i:i+4], loImg.Pix[i:i+4]
				hi[0], hi[1], hi[2], hi[3] = uint8(rq>>8), uint8(gq>>8), uint8(bq>>8), 255
				lo[0], lo[1], lo[2], lo[3] = uint8(rq&0xff), uint8(gq&0xff), uint8(bq&0xff), 255
			}
		}
		return &blur16Pair{Hi: ui.NewBitmap(hiImg), Lo: ui.NewBitmap(loImg), w: w, h: h, q16: q16}
	}
	work, gw, gh := src, w, h
	// For medium/large blur radii (>= 6 DIPs), downsample 2× in float32 once so
	// Gaussian convolution stays sub-millisecond even in single-threaded WASM.
	if blurDIP >= 6 && max(gw, gh) > 128 {
		nw, nh := max(1, gw/2), max(1, gh/2)
		down := make([]float32, nw*nh*3)
		for y := range nh {
			y0 := y * 2
			y1 := min(gh-1, y0+1)
			for x := range nw {
				x0 := x * 2
				x1 := min(gw-1, x0+1)
				i00 := (y0*gw + x0) * 3
				i10 := (y0*gw + x1) * 3
				i01 := (y1*gw + x0) * 3
				i11 := (y1*gw + x1) * 3
				o := (y*nw + x) * 3
				down[o] = 0.25 * (work[i00] + work[i10] + work[i01] + work[i11])
				down[o+1] = 0.25 * (work[i00+1] + work[i10+1] + work[i01+1] + work[i11+1])
				down[o+2] = 0.25 * (work[i00+2] + work[i10+2] + work[i01+2] + work[i11+2])
			}
		}
		work, gw, gh = down, nw, nh
	}

	sigma := float64(blurDIP) * float64(max(gw, gh)) / 1280.0
	if sigma < 0.35 {
		sigma = 0.35
	}
	rad := int(math.Ceil(3.0 * sigma))
	if rad < 1 {
		rad = 1
	}
	if rad > 48 {
		rad = 48
	}
	kernel := make([]float32, 2*rad+1)
	var ksum float64
	inv2s2 := 1.0 / (2.0 * sigma * sigma)
	for i := -rad; i <= rad; i++ {
		v := math.Exp(-float64(i*i) * inv2s2)
		kernel[i+rad] = float32(v)
		ksum += v
	}
	invSum := float32(1.0 / ksum)
	for i := range kernel {
		kernel[i] *= invSum
	}

	// Horizontal separable pass (edge-clamped).
	tmp := make([]float32, gw*gh*3)
	for y := range gh {
		rowOff := y * gw * 3
		for x := range gw {
			var r, g, b float32
			for k := -rad; k <= rad; k++ {
				sx := x + k
				if sx < 0 {
					sx = 0
				} else if sx >= gw {
					sx = gw - 1
				}
				wgt := kernel[k+rad]
				o := rowOff + sx*3
				r += work[o] * wgt
				g += work[o+1] * wgt
				b += work[o+2] * wgt
			}
			o := rowOff + x*3
			tmp[o], tmp[o+1], tmp[o+2] = r, g, b
		}
	}

	// Vertical separable pass (edge-clamped) + 16-bit packing into hi/lo bitmaps.
	hiImg := image.NewRGBA(image.Rect(0, 0, gw, gh))
	loImg := image.NewRGBA(image.Rect(0, 0, gw, gh))
	q16 := make([]uint16, gw*gh*3)
	for y := range gh {
		for x := range gw {
			var r, g, b float32
			for k := -rad; k <= rad; k++ {
				sy := y + k
				if sy < 0 {
					sy = 0
				} else if sy >= gh {
					sy = gh - 1
				}
				wgt := kernel[k+rad]
				o := (sy*gw + x) * 3
				r += tmp[o] * wgt
				g += tmp[o+1] * wgt
				b += tmp[o+2] * wgt
			}
			o := (y*gw + x) * 3
			rq, gq, bq := quant(r), quant(g), quant(b)
			q16[o], q16[o+1], q16[o+2] = rq, gq, bq
			i := (y*gw + x) * 4
			hi, lo := hiImg.Pix[i:i+4], loImg.Pix[i:i+4]
			hi[0], hi[1], hi[2], hi[3] = uint8(rq>>8), uint8(gq>>8), uint8(bq>>8), 255
			lo[0], lo[1], lo[2], lo[3] = uint8(rq&0xff), uint8(gq&0xff), uint8(bq&0xff), 255
		}
	}
	return &blur16Pair{
		Hi:  ui.NewBitmap(hiImg),
		Lo:  ui.NewBitmap(loImg),
		w:   gw,
		h:   gh,
		q16: q16,
	}
}

// sampleBlur16Bilinear samples a 16-bit packed RGB blur pair at fractional
// texel coordinates (ux, uy) matching imageNSample's clamped bilinear filter.
func sampleBlur16Bilinear(p *blur16Pair, ux, uy float32) (r, g, b float32) {
	if p == nil || p.w <= 0 || p.h <= 0 || len(p.q16) < p.w*p.h*3 {
		return 0, 0, 0
	}
	fx := max(float32(0), min(float32(p.w-1), ux-0.5))
	fy := max(float32(0), min(float32(p.h-1), uy-0.5))
	x0 := int(math.Floor(float64(fx)))
	y0 := int(math.Floor(float64(fy)))
	x1 := min(p.w-1, x0+1)
	y1 := min(p.h-1, y0+1)
	tx := fx - float32(x0)
	ty := fy - float32(y0)
	w00 := (1 - tx) * (1 - ty)
	w10 := tx * (1 - ty)
	w01 := (1 - tx) * ty
	w11 := tx * ty
	i00 := (y0*p.w + x0) * 3
	i10 := (y0*p.w + x1) * 3
	i01 := (y1*p.w + x0) * 3
	i11 := (y1*p.w + x1) * 3
	r = float32(p.q16[i00])*w00 + float32(p.q16[i10])*w10 + float32(p.q16[i01])*w01 + float32(p.q16[i11])*w11
	g = float32(p.q16[i00+1])*w00 + float32(p.q16[i10+1])*w10 + float32(p.q16[i01+1])*w01 + float32(p.q16[i11+1])*w11
	b = float32(p.q16[i00+2])*w00 + float32(p.q16[i10+2])*w10 + float32(p.q16[i01+2])*w01 + float32(p.q16[i11+2])*w11
	return r, g, b
}

// compositeBlur16Pair blends two live 16-bit blur pairs weighted by (w1, w2)
// into a single normalized 16-bit pair so interrupting a crossfade or dual
// fade-out with a third cover preserves both outgoing layers with zero jump
// and zero additional FBOs.
func compositeBlur16Pair(p1 *blur16Pair, w1 float32, p2 *blur16Pair, w2 float32, winW, winH float32) *blur16Pair {
	if p1 == nil || w1 <= 0.0005 {
		return p2
	}
	if p2 == nil || w2 <= 0.0005 {
		return p1
	}
	sum := w1 + w2
	a, b := w1/sum, w2/sum
	clamp16 := func(v float32) uint16 {
		if v <= 0 {
			return 0
		}
		if v >= 65535 {
			return 65535
		}
		return uint16(v + 0.5)
	}
	if p1.w == p2.w && p1.h == p2.h && len(p1.q16) == len(p2.q16) && p1.w > 0 && p1.h > 0 {
		gw, gh := p1.w, p1.h
		hiImg := image.NewRGBA(image.Rect(0, 0, gw, gh))
		loImg := image.NewRGBA(image.Rect(0, 0, gw, gh))
		q16 := make([]uint16, gw*gh*3)
		for idx := range gw * gh {
			o := idx * 3
			rq := clamp16(float32(p1.q16[o])*a + float32(p2.q16[o])*b)
			gq := clamp16(float32(p1.q16[o+1])*a + float32(p2.q16[o+1])*b)
			bq := clamp16(float32(p1.q16[o+2])*a + float32(p2.q16[o+2])*b)
			q16[o], q16[o+1], q16[o+2] = rq, gq, bq
			i := idx * 4
			hi, lo := hiImg.Pix[i:i+4], loImg.Pix[i:i+4]
			hi[0], hi[1], hi[2], hi[3] = uint8(rq>>8), uint8(gq>>8), uint8(bq>>8), 255
			lo[0], lo[1], lo[2], lo[3] = uint8(rq&0xff), uint8(gq&0xff), uint8(bq&0xff), 255
		}
		return &blur16Pair{Hi: ui.NewBitmap(hiImg), Lo: ui.NewBitmap(loImg), w: gw, h: gh, q16: q16}
	}
	// Aspect-mismatch path: resample both pairs under the exact Cover-fit map
	// for the current viewport aspect ratio so composite geometry aligns 1:1.
	if winW <= 0 || winH <= 0 {
		winW, winH = 1280, 800
	}
	maxSide := max(128, max(max(p1.w, p1.h), max(p2.w, p2.h)))
	gw, gh := fitInside(int(math.Round(float64(winW))), int(math.Round(float64(winH))), min(maxSide, wallpaperSmallSide))
	dstRect := ui.Rect{W: float32(gw), H: float32(gh)}
	m1 := CoverTexMap(dstRect, p1.Hi)
	m2 := CoverTexMap(dstRect, p2.Hi)
	hiImg := image.NewRGBA(image.Rect(0, 0, gw, gh))
	loImg := image.NewRGBA(image.Rect(0, 0, gw, gh))
	q16 := make([]uint16, gw*gh*3)
	for y := range gh {
		py := float32(y) + 0.5
		for x := range gw {
			px := float32(x) + 0.5
			r1, g1, b1 := sampleBlur16Bilinear(p1, px*m1[0]+m1[2], py*m1[1]+m1[3])
			r2, g2, b2 := sampleBlur16Bilinear(p2, px*m2[0]+m2[2], py*m2[1]+m2[3])
			rq := clamp16(r1*a + r2*b)
			gq := clamp16(g1*a + g2*b)
			bq := clamp16(b1*a + b2*b)
			o := (y*gw + x) * 3
			q16[o], q16[o+1], q16[o+2] = rq, gq, bq
			i := (y*gw + x) * 4
			hi, lo := hiImg.Pix[i:i+4], loImg.Pix[i:i+4]
			hi[0], hi[1], hi[2], hi[3] = uint8(rq>>8), uint8(gq>>8), uint8(bq>>8), 255
			lo[0], lo[1], lo[2], lo[3] = uint8(rq&0xff), uint8(gq&0xff), uint8(bq&0xff), 255
		}
	}
	return &blur16Pair{Hi: ui.NewBitmap(hiImg), Lo: ui.NewBitmap(loImg), w: gw, h: gh, q16: q16}
}
