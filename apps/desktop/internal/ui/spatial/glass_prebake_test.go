package spatial

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSpatialPromptBlurBakesOnceAcrossMixAndReuses(t *testing.T) {
	ui.TakeTurn(t)
	prevForce := SpatialBlurForceForTest
	SpatialBlurForceForTest = true
	t.Cleanup(func() { SpatialBlurForceForTest = prevForce })

	st := NewSpatialStageState(nil)
	mixSig := ui.NewSignal(float32(0))
	const w, h = 420, 280
	tt := ui.NewTester(func() {
		box := ui.Box().Style(s.Width(w), s.Height(h)).Draw(func(paint *ui.Painter, r ui.Rect) {
			paint.Fill(r, s.Hex("#0e101c"), 0)
			st.PaintWithPromptBlur(paint, r, mixSig.Peek())
		})
		ui.Effect(func() {
			_ = mixSig.Get()
			box.Repaint()
		})
	}, w, h)
	defer tt.Close()
	tt.SetScale(1)

	// Sharp idle frame triggers zero prompt blur bakes.
	tt.Frame()
	if st.promptBlur.bakes != 0 {
		t.Fatalf("expected 0 prompt blur bakes at mix=0, got %d", st.promptBlur.bakes)
	}

	// Crossfade + steady blurred prompt bakes the 0.5x canvas exactly once.
	for _, mix := range []float32{0.35, 0.75, 1.0, 1.0} {
		mixSig.Set(mix)
		tt.Frame()
		if st.promptBlur.bakes != 1 {
			t.Fatalf("at mix=%.2f expected exactly 1 prompt blur bake, got %d", mix, st.promptBlur.bakes)
		}
	}

	// Pure CPU production path skips shader baking cleanly.
	SpatialBlurForceForTest = false
	cpuSt := NewSpatialStageState(nil)
	cpuTT := ui.NewTester(func() {
		ui.Box().Style(s.Width(w), s.Height(h)).Draw(func(paint *ui.Painter, r ui.Rect) {
			paint.Fill(r, s.Hex("#0e101c"), 0)
			cpuSt.PaintWithPromptBlur(paint, r, 1.0)
		})
	}, w, h)
	defer cpuTT.Close()
	cpuTT.SetScale(1)
	cpuTT.Frame()
	if cpuSt.promptBlur.bakes != 0 {
		t.Fatalf("expected 0 prompt blur bakes on unaccelerated CPU painter, got %d", cpuSt.promptBlur.bakes)
	}
}
