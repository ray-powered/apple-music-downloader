package ui

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
)

const priorityKey = "download.quality_priority"

// qualityApp is Settings at Quality over the demo backend, whose codec
// priority is ALAC, then Dolby Atmos.
func qualityApp(t *testing.T) (*App, *ui.Tester, func(until func() bool)) {
	t.Helper()
	a, run := demoApp(t)
	a.GoSettings("quality")
	// The screen asks for the settings as it builds.
	tt := stillTester(a.View, 1280, 900)
	run(func() bool { return a.Store.Config.Values != nil })
	for range 4 {
		tt.Frame()
	}
	return a, tt, run
}

func priority(a *App) []string { return uikit.Strs(a.Store.Config.Value(priorityKey)) }

func center(t *testing.T, tt *ui.Tester, s string) (float32, float32) {
	t.Helper()
	r, ok := tt.Find(s)
	if !ok {
		t.Fatalf("no %q in %q", s, tt.Texts())
	}
	return r.X + r.W/2, r.Y + r.H/2
}

// drag presses from's row and moves the pointer to to's in steps, as a
// hand does, without letting go.
func drag(t *testing.T, tt *ui.Tester, from, to string) (float32, float32) {
	t.Helper()
	x0, y0 := center(t, tt, from)
	x1, y1 := center(t, tt, to)
	tt.Press(ui.Point{X: x0, Y: y0}, 0)
	for i := 1; i <= 4; i++ {
		f := float32(i) / 4
		tt.MoveTo(ui.Point{X: x0 + (x1-x0)*f, Y: y0 + (y1-y0)*f})
		// The row reports its drag in the frame after the move, and its
		// place follows in the next.
		tt.Frame()
	}
	return x1, y1
}

func TestACodecDragsIntoUseAndAppliesOnlyOnceLetGo(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, run := qualityApp(t)
	x, y := drag(t, tt, "AAC binaural", "ALAC (lossless)")
	if got := a.set.order.On; !slices.Equal(got, []string{"aac-binaural", "alac", "ec3"}) {
		t.Errorf("held over the first row, the list shows %v", got)
	}
	if a.Store.Config.Saving[priorityKey] || !slices.Equal(priority(a), []string{"alac", "ec3"}) {
		t.Errorf("the priority changed before the codec was let go: %v", priority(a))
	}
	tt.Release(ui.Point{X: x, Y: y})
	tt.Frame()
	// The list shows the new order while the backend answers.
	if a.set.order.Item != "" || !slices.Equal(priority(a), []string{"aac-binaural", "alac", "ec3"}) {
		t.Errorf("let go, the list shows %v, dragging %q", priority(a), a.set.order.Item)
	}
	run(func() bool { return !a.Store.Config.Saving[priorityKey] })
	tt.Frame()
	if got := priority(a); !slices.Equal(got, []string{"aac-binaural", "alac", "ec3"}) {
		t.Errorf("the backend has %v", got)
	}
}

func TestADragOutOfUseAndEscapeLeaveThePriority(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _ := qualityApp(t)
	// Dolby Atmos dragged into the other block, then given up.
	drag(t, tt, "Dolby Atmos (E-AC-3)", "AAC binaural")
	if !slices.Equal(a.set.order.On, []string{"alac"}) || !slices.Contains(a.set.order.Off, "ec3") {
		t.Errorf("held over the other block, the list shows %v / %v", a.set.order.On, a.set.order.Off)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	x, y := center(t, tt, "AAC binaural")
	tt.Release(ui.Point{X: x, Y: y})
	tt.Frame()
	if a.set.order.Item != "" || a.Store.Config.Saving[priorityKey] || !slices.Equal(priority(a), []string{"alac", "ec3"}) {
		t.Errorf("after Escape: dragging %q, priority %v", a.set.order.Item, priority(a))
	}
}

func TestTheKeyboardMovesACodecAcrossTheBlocks(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, run := qualityApp(t)
	if err := tt.Click("Dolby Digital (AC-3)"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Alt, ui.KeyUp)
	run(func() bool { return !a.Store.Config.Saving[priorityKey] })
	tt.Frame()
	if got := priority(a); !slices.Equal(got, []string{"alac", "ec3", "ac3"}) {
		t.Fatalf("Alt+Up on the first unused codec gave %v", got)
	}
	// It kept the focus as it moved, so the next press moves it on.
	tt.Key(ui.Alt, ui.KeyUp)
	run(func() bool { return !a.Store.Config.Saving[priorityKey] })
	tt.Frame()
	if got := priority(a); !slices.Equal(got, []string{"alac", "ac3", "ec3"}) {
		t.Errorf("a second Alt+Up gave %v", got)
	}
}

func TestCodecDragPreservesGrabShowsGhostAndLandsWithoutJump(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	a.PageMotion = true
	a.GoSettings("quality")
	tt := ui.NewTester(a.View, 1000, 750)
	defer tt.Close()
	run(func() bool { return a.Store.Config.Values != nil })
	a.Store.SetConfig(priorityKey, []string{"alac"})
	a.Sync()
	for range 10 {
		tt.Advance(16 * time.Millisecond)
	}

	rAlac, ok1 := tt.Find("ALAC (lossless)")
	rAtmos, ok2 := tt.Find("Dolby Atmos (E-AC-3)")
	if !ok1 || !ok2 {
		t.Fatalf("missing rows: alac=%v atmos=%v", ok1, ok2)
	}

	// Grab near the right edge of Dolby Atmos (grip area) and drag over ALAC
	// shifted 12 DIPs to the right.
	wantGrabX := rAtmos.W * 0.8
	x0, y0 := rAtmos.X+wantGrabX, rAtmos.Y+rAtmos.H/2
	x1, y1 := rAlac.X+wantGrabX+12, rAlac.Y+rAlac.H/2
	tt.Press(ui.Point{X: x0, Y: y0}, 0)
	tt.Advance(16 * time.Millisecond)

	for i := 1; i <= 5; i++ {
		f := float32(i) / 5
		tt.MoveTo(ui.Point{X: x0 + (x1-x0)*f, Y: y0 + (y1-y0)*f})
		tt.Advance(16 * time.Millisecond)
	}
	if a.set.order.Item != "ec3" {
		t.Fatalf("expected active drag of ec3, got %q", a.set.order.Item)
	}
	if math.Abs(float64(a.set.order.GrabX-wantGrabX)) > 2 {
		t.Errorf("grabX = %.1f, want ~%.1f (PointerCancel clobbered grab point)", a.set.order.GrabX, wantGrabX)
	}
	// Verify the floating lifted copy is visibly painted under the pointer
	// rather than hidden by the stationary row's LiveOpacity(0).
	for range 10 {
		tt.Advance(16 * time.Millisecond)
	}
	t.Run("pixels", func(t *testing.T) {
		img := testImage(t, tt)
		ghostLeft := int(x1 - a.set.order.GrabX)
		ghostTop := int(y1 - a.set.order.GrabY)
		// Sample inside the lifted ghost's text region (where ALAC has slid down to
		// slot 2 and the stationary ec3 row is invisible): there must be bright text
		// pixels from the floating ghost rather than uniform translucent slot fill.
		var bright int
		for y := ghostTop + 8; y < ghostTop+int(orderRow)-8; y++ {
			for x := ghostLeft + 30; x < ghostLeft+160; x++ {
				c := img.RGBAAt(x, y)
				if c.R > 160 && c.G > 160 && c.B > 160 {
					bright++
				}
			}
		}
		if bright < 20 {
			t.Errorf("floating drag ghost appears invisible under pointer (bright text pixels=%d)", bright)
		}

	})

	// Release over ALAC: landing offset must reflect the 12px horizontal shift,
	// not a massive teleport from a clobbered grabX.
	tt.Release(ui.Point{X: x1, Y: y1})
	tt.Frame()
	if math.Abs(float64(a.set.order.Land.X-12)) > 3 {
		t.Errorf("drop land.X = %.1f, want ~12", a.set.order.Land.X)
	}
	if math.Abs(float64(a.set.order.Land.Y)) > 3 {
		t.Errorf("drop land.Y = %.1f, want ~0", a.set.order.Land.Y)
	}
	for range 30 {
		tt.Advance(16 * time.Millisecond)
	}

	// Drag Dolby Atmos down to unused and press Escape: it must not double-offset
	// past the cursor or shoot horizontally off-screen.
	rAtmos2, ok := tt.Find("Dolby Atmos (E-AC-3)")
	rAc3, ac3OK := tt.Find("Dolby Digital (AC-3)")
	if !ok || !ac3OK || !slices.Equal(priority(a), []string{"ec3", "alac"}) {
		t.Fatalf("drop did not move Atmos ahead of ALAC: order=%v, Atmos=%v, AC-3=%v", priority(a), rAtmos2, rAc3)
	}
	sx0, sy0 := rAtmos2.X+rAtmos2.W*0.7, rAtmos2.Y+rAtmos2.H/2
	sx1, sy1 := rAc3.X+rAc3.W*0.7, rAc3.Y+rAc3.H/2
	tt.Press(ui.Point{X: sx0, Y: sy0}, 0)
	for i := 1; i <= 5; i++ {
		f := float32(i) / 5
		tt.MoveTo(ui.Point{X: sx0 + (sx1-sx0)*f, Y: sy0 + (sy1-sy0)*f})
		tt.Advance(16 * time.Millisecond)
	}
	for range 12 {
		tt.Advance(16 * time.Millisecond)
	}
	if a.set.order.Item != "ec3" {
		t.Fatalf("expected an active Atmos drag before Escape, got %q", a.set.order.Item)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	rAfterEsc, ok := tt.Find("Dolby Atmos (E-AC-3)")
	if !ok || a.set.order.Item != "" {
		t.Fatalf("Escape did not restore the dragged row: found=%v, active=%q", ok, a.set.order.Item)
	}
	tt.Release(ui.Point{X: sx1, Y: sy1})
	if math.Abs(float64(rAfterEsc.X-rAtmos2.X)) > 5 {
		t.Errorf("after Escape, row X = %.1f jumped away from %.1f", rAfterEsc.X, rAtmos2.X)
	}
	if rAfterEsc.Y > rAc3.Y+5 || rAfterEsc.Y < rAtmos2.Y-5 {
		t.Errorf("after Escape, row Y = %.1f double-offset outside [%.1f, %.1f]", rAfterEsc.Y, rAtmos2.Y, rAc3.Y)
	}
	for range 30 {
		tt.Advance(16 * time.Millisecond)
	}

	// Drag outside the box to the left and release: changes nothing and tracks
	// the real outside release point (negative land.X).
	rAtmos3, ok := tt.Find("Dolby Atmos (E-AC-3)")
	if !ok || math.Abs(float64(rAtmos3.Y-rAtmos2.Y)) > 2 || !slices.Equal(priority(a), []string{"ec3", "alac"}) {
		t.Fatalf("after Escape, got order=%v and row %v, want Atmos back at %v", priority(a), rAtmos3, rAtmos2)
	}
	ox0, oy0 := rAtmos3.X+rAtmos3.W*0.5, rAtmos3.Y+rAtmos3.H/2
	tt.Press(ui.Point{X: ox0, Y: oy0}, 0)
	tt.MoveTo(ui.Point{X: ox0, Y: oy0 + 16})
	tt.Advance(16 * time.Millisecond)
	tt.MoveTo(ui.Point{X: 250, Y: oy0 + 24})
	tt.Advance(16 * time.Millisecond)
	tt.Release(ui.Point{X: 250, Y: oy0 + 24})
	tt.Frame()
	if !slices.Equal(priority(a), []string{"ec3", "alac"}) {
		t.Errorf("outside release changed priority to %v", priority(a))
	}
	if a.set.order.Land.X >= -100 {
		t.Errorf("outside-left release land.X = %.1f, want < -100 (stale lastAt)", a.set.order.Land.X)
	}
}

func TestUnusedCodecDragReleaseReboundsFromPointer(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	a.PageMotion = true
	a.GoSettings("quality")
	tt := ui.NewTester(a.View, 1000, 900)
	run(func() bool { return a.Store.Config.Values != nil })
	a.Store.SetConfig(priorityKey, []string{"alac", "aac"})
	a.Sync()
	for range 12 {
		tt.Advance(16 * time.Millisecond)
	}

	// Drag an unused codec ("HE-AAC") downward over a lower unused codec
	// ("AAC binaural") and release inside the unused block: the unused list
	// must keep canonical order and the released row must spring smoothly back
	// from the pointer rather than teleporting with land.Y ≈ 0.
	rHE, ok1 := tt.Find("HE-AAC")
	rBin, ok2 := tt.Find("AAC binaural")
	if !ok1 || !ok2 {
		t.Fatalf("missing unused rows: he-aac=%v aac-binaural=%v", ok1, ok2)
	}
	wantDeltaY := rBin.Y - rHE.Y
	if wantDeltaY < orderRow {
		t.Fatalf("expected AAC binaural below HE-AAC, got deltaY=%.1f", wantDeltaY)
	}

	x0, y0 := rHE.X+rHE.W/2, rHE.Y+rHE.H/2
	x1, y1 := rBin.X+rBin.W/2, rBin.Y+rBin.H/2
	tt.Press(ui.Point{X: x0, Y: y0}, 0)
	tt.Advance(16 * time.Millisecond)
	for i := 1; i <= 5; i++ {
		f := float32(i) / 5
		tt.MoveTo(ui.Point{X: x0 + (x1-x0)*f, Y: y0 + (y1-y0)*f})
		tt.Advance(16 * time.Millisecond)
	}
	if a.set.order.Item != "he" {
		t.Fatalf("expected active drag of he, got %q", a.set.order.Item)
	}
	_, savedOff := a.savedCodecLists(a.set.codecField)
	if !slices.Equal(a.set.order.Off, savedOff) {
		t.Errorf("dragging inside unused reordered d.off to %v, want canonical %v", a.set.order.Off, savedOff)
	}

	tt.Release(ui.Point{X: x1, Y: y1})
	tt.Frame()
	if !slices.Equal(priority(a), []string{"alac", "aac"}) {
		t.Errorf("releasing unused codec changed priority to %v", priority(a))
	}
	if math.Abs(float64(a.set.order.Land.Y-wantDeltaY)) > 4 {
		t.Fatalf("unused drop land.Y = %.1f, want ~%.1f (teleported instead of rebounding from pointer)", a.set.order.Land.Y, wantDeltaY)
	}
	// Immediately after release (1 frame), HE-AAC must still be near the
	// release point and then monotonically glide back toward its resting slot.
	rAfter1, _ := tt.Find("HE-AAC")
	if math.Abs(float64(rAfter1.Y-rBin.Y)) > 12 {
		t.Errorf("first frame after release jumped to Y=%.1f, want near release Y=%.1f (rest Y=%.1f)", rAfter1.Y, rBin.Y, rHE.Y)
	}
	for range 40 {
		tt.Advance(16 * time.Millisecond)
	}
	rSettled, _ := tt.Find("HE-AAC")
	if math.Abs(float64(rSettled.Y-rHE.Y)) > 1.5 {
		t.Errorf("settled HE-AAC Y=%.1f, want resting Y=%.1f", rSettled.Y, rHE.Y)
	}
}
