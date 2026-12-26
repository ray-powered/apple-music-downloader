package uikit

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSelectionEdgesStayInsideUnequalStops(t *testing.T) {
	t.Parallel()
	short := ui.Rect{X: 3, W: 43, H: 24}
	long := ui.Rect{X: 50, W: 127, H: 24}
	for _, pair := range [][2]ui.Rect{{short, long}, {long, short}, {SelectionBox(short, long, .4), short}} {
		from, to := pair[0], pair[1]
		prev := from
		leftMoves, rightMoves := 0, 0
		for i := 1; i <= 60; i++ {
			r := SelectionBox(from, to, SelectionEase(float32(i)/60))
			between := func(v, a, b float32) bool { return min(a, b)-.001 <= v && v <= max(a, b)+.001 }
			if !between(r.X, prev.X, to.X) || !between(r.X+r.W, prev.X+prev.W, to.X+to.W) {
				t.Fatalf("edge crossed or reversed on frame %d: %v -> %v -> %v", i, prev, r, to)
			}
			if abs32(r.X-prev.X) > .001 && abs32(r.X-to.X) > .001 {
				leftMoves++
			}
			if abs32(r.X+r.W-prev.X-prev.W) > .001 && abs32(r.X+r.W-to.X-to.W) > .001 {
				rightMoves++
			}
			prev = r
		}
		if prev != to || leftMoves < 2 || rightMoves < 2 {
			t.Fatalf("selection %v -> %v ended at %v with %d/%d intermediate edge positions", from, to, prev, leftMoves, rightMoves)
		}
	}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
