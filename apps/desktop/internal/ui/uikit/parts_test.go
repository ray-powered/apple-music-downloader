package uikit

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestToggleMovesWithoutRelayout(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	on := ui.NewSignal(false)
	tt := ui.NewTester(func() { Toggle("test", on, "Switch") }, 96, 48)
	defer tt.Close()
	tt.Advance(time.Second)
	for _, next := range []bool{true, false} {
		on.Set(next)
		tt.Frame()
		start := tt.Stats()
		tt.Advance(100 * time.Millisecond)
		end := tt.Stats()
		if end.Painted == start.Painted || end.Arranged > start.Arranged {
			t.Fatalf("thumb should move in paint, not snapped layout: %d paints, %d layouts", end.Painted-start.Painted, end.Arranged-start.Arranged)
		}
		tt.Advance(500 * time.Millisecond)
	}
}
