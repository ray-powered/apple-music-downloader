//go:build !js

package artwork

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"

	"golang.org/x/image/draw"
)

// compactForCache shrinks oversized freshly-downloaded covers (> persistCompactThreshold)
// to maxSide pixels before writing to persistent cache and RAM raw cache, so
// multi-megabyte user uploads stay compact and fast to decode on revisit while
// preserving EXIF orientation and transparency.
func compactForCache(_ context.Context, data []byte) []byte {
	if len(data) <= persistCompactThreshold {
		return data
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return data
	}
	oversized := max(cfg.Width, cfg.Height) > maxSide
	if !oversized && format != "png" {
		return data
	}
	img, decFmt, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data
	}
	if decFmt == "jpeg" {
		if o := jpegExifOrientation(data); o > 1 {
			img = orientImageRGBA(img, o)
		}
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if max(w, h) > maxSide {
		f := float64(maxSide) / float64(max(w, h))
		dw, dh := max(1, int(float64(w)*f)), max(1, int(float64(h)*f))
		dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
		img = dst
	}
	opaque := decFmt == "jpeg" || isOpaqueImage(img)
	var out bytes.Buffer
	if opaque {
		if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 88}); err != nil {
			return data
		}
	} else {
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&out, img); err != nil {
			return data
		}
	}
	if out.Len() > 0 && out.Len() < len(data) {
		return trimBytes(out.Bytes())
	}
	return data
}

func isOpaqueImage(img image.Image) bool {
	type opaquer interface {
		Opaque() bool
	}
	if o, ok := img.(opaquer); ok {
		return o.Opaque()
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}
