package ui

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
)

func TestSegmentWipeTracksInkAndReverses(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	sel := ui.NewSignal(0)
	var track ui.Element
	tt := ui.NewTester(func() {
		a.ensureSignals()
		c := ui.Current()
		a.syncTheme(c)
		ui.OnCleanup(func() { a.forgetTheme(c) })
		ui.Row().Children(func() {
			track, _ = uikit.Segmented("tabs", sel, []string{"One", "Two", "Six"}, nil)
		})
	}, 260, 42)
	defer tt.Close()
	tt.SetDark(true)
	tt.Frame()
	start := testImage(t, tt)
	mid, ok := tt.Find("Two")
	if !ok {
		t.Fatal("missing middle label")
	}
	sel.Set(2)
	tt.Advance(92 * time.Millisecond)
	// The white capsule crossing an unselected word must contain dark
	// lettering, not the muted gray or an interpolation on a timer.
	img := testImage(t, tt)
	dark, light := 0, 0
	for y := int(mid.Y); y < int(mid.Y+mid.H); y++ {
		for x := int(mid.X); x < int(mid.X+mid.W); x++ {
			r := img.RGBAAt(x, y).R
			if r < 64 {
				dark++
			} else if r > 220 {
				light++
			}
		}
	}
	if dark < 10 || light < int(mid.W*mid.H)/2 {
		t.Fatalf("crossing missed the middle label: %d dark and %d light pixels", dark, light)
	}
	sel.Set(0)
	tt.Frame()
	box := track.LayoutBounds()
	if regionDiffPixels(t, start, testImage(t, tt), box) == 0 {
		t.Fatal("reversal snapped back instead of travelling")
	}
	tt.Advance(time.Second)
	if n := regionDiffPixels(t, start, testImage(t, tt), box); n != 0 {
		t.Fatalf("return left %d changed pixels", n)
	}
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	sel.Set(2)
	tt.Frame()
	first := testImage(t, tt)
	tt.Advance(time.Second)
	if regionDiffPixels(t, first, testImage(t, tt), box) != 0 || regionDiffPixels(t, start, first, box) == 0 {
		t.Fatal("reduced motion should select the final segment immediately")
	}
}

func TestSwitchStretchKeepsTargetOnReversal(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	on := ui.NewSignal(false)
	var sw ui.Element
	tt := ui.NewTester(func() { sw = uikit.Toggle("sync", on, "Sync") }, 60, 40)
	defer tt.Close()
	tt.SetDark(true)
	tt.Frame()
	box := sw.LayoutBounds()
	if box.W <= 0 || box.H <= 0 {
		t.Fatalf("empty switch target: %v", box)
	}
	rest := captureFrameForPixelCheck(t, tt)
	tt.ClickAt(ui.Point{X: box.X + 3, Y: box.Y + box.H/2})
	tt.Advance(85 * time.Millisecond)
	if !on.Peek() || sw.LayoutBounds() != box {
		t.Fatal("left edge did not turn on the switch in its original target")
	}
	mid := captureFrameForPixelCheck(t, tt)
	tt.ClickAt(ui.Point{X: box.X + box.W - 3, Y: box.Y + box.H/2})
	tt.Advance(time.Second)
	if on.Peek() || sw.LayoutBounds() != box {
		t.Fatal("opposite edge did not reverse the switch in its original target")
	}
	t.Run("thumb-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		span := func(img *image.RGBA) (int, int) {
			t.Helper()
			left, width := -1, 0
			for x := int(box.X); x < int(box.X+box.W); x++ {
				if col := img.RGBAAt(x, int(box.Center().Y)); col.R > 240 && col.G > 240 && col.B > 240 {
					if left < 0 {
						left = x
					}
					width++
				}
			}
			if width == 0 {
				t.Fatal("no thumb pixels inside switch target")
			}
			return left, width
		}
		x, w := span(rest)
		_, moving := span(mid)
		endX, endW := span(testImage(t, tt))
		if float32(x)+float32(w)/2 >= box.Center().X || moving <= w || endX != x || endW != w {
			t.Fatalf("thumb should stretch and return to the left: rest x=%d width=%d, moving width=%d, end x=%d width=%d", x, w, moving, endX, endW)
		}
	})
}
