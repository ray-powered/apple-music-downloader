package textmorph

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SpanSize extracts the resolved font size from a MyGo 1.0 ui.Span's style.
func SpanSize(span ui.Span) float32 {
	return style.Resolve(span.Style).FontSize()
}

// TextFlightPose builds the LivePose transform for a flying/morphing text at
// offset (dx, dy) and scale sc over a box of width span. Once sc enters MyGo's
// rasterscale unscaled() slack (~0.43%) and contributes less than half a
// physical pixel, align the residual translation to the device grid. Rounding
// whole DIPs instead makes slow landing frames jump two pixels at 2x.
func TextFlightPose(c *ui.Context, dx, dy, sc, span float32) style.Transform {
	if sc == 0 {
		sc = 1
	}
	ds := math.Abs(float64(sc - 1))
	if ds < 0.0043 {
		px := float32(1)
		if c != nil {
			px = c.Scale().Get() * c.Zoom()
		}
		if ds*float64(max(span, 1)*px) < 0.5 {
			return style.Transform{
				X: float32(math.Round(float64(dx*px))) / px,
				Y: float32(math.Round(float64(dy*px))) / px,
			}
		}
	}
	return style.Transform{
		X:       dx,
		Y:       dy,
		Scale:   sc,
		OriginX: style.Frac(0),
		OriginY: style.Frac(0),
	}
}
