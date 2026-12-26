package textmorph

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

// A line joining the preceding one must not cut diagonally across its
// letters. Exercise the two-line queue title's measured 2x geometry and
// the inverse path. Both font layers must land on their exact baselines.
// The run that changes line must never travel diagonally through the
// progress column or the ascenders of the lead run, even on a reversal.
func TestTitleReflowStaysOnItsBaseline(t *testing.T) {
	t.Parallel()
	w := &WordFlight{
		Src: []wordAt{{baseline: 40}, {baseline: 97, line: 1}},
		Dst: []wordAt{{baseline: 32}, {X: 274, baseline: 32}},
	}
	src := FlightSrc{Box: ui.Rect{X: 504, Y: 120}, Size: 46}
	dst := FlightText{Box: ui.Rect{X: 548, Y: 130}, Size: 36}
	for i := range 101 {
		progress := float32(i) / 100
		x0, y0, size := w.position(0, src, dst, progress)
		x, y, _ := w.position(1, src, dst, progress)
		dx, dy := float32(0), 57*size/src.Size
		if progress >= .5 {
			dx, dy = 274*size/dst.Size, 0
		}
		if math.Abs(float64(x-x0-dx)) > .01 || math.Abs(float64(y-y0-dy)) > .01 {
			t.Fatalf("at t=%.2f second run offset=(%.2f,%.2f), want (%.2f,%.2f)", progress, x-x0, y-y0, dx, dy)
		}
	}
}
