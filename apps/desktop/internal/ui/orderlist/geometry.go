package orderlist

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// SnapAnimatedHeight aligns a height animation's residual offset from target to
// whole physical pixels so sibling elements beneath the container advance in
// pixel lockstep instead of crossing independent sub-pixel rounding thresholds
// (e.g. a field title and its help line twitching 1px on separate tail frames
// at 2x HiDPI).
func SnapAnimatedHeight(c *ui.Context, current, target float32) float32 {
	if current <= 0 {
		return 0
	}
	px := float32(1)
	if c != nil {
		if s := c.Scale().Get() * c.Zoom(); s > 0 {
			px = s
		}
	}
	snappedDelta := float32(math.Round(float64((current-target)*px))) / px
	return max(0, target+snappedDelta)
}
