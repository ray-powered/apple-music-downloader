package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func TestSettingsScrollOffscreenSectionsCulled(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	settingsApp := func() *App {
		a, _ := newTestApp(remoteSettings())
		a.Player = NewPlayback()
		a.Store.Server.Read = time.Now()
		a.Store.Server.Health = &client.Health{Status: "ok"}
		a.Store.Config.Values = map[string]any{}
		a.PageMotion = true
		a.GoSettings("")
		return a
	}
	a := settingsApp()
	tt := ui.NewTester(a.View, 1280, 900)
	defer tt.Close()
	tt.SetScale(1)
	for range 25 {
		tt.Frame()
	}
	st := a.scrollState("settings")
	if maxY := st.MaxY(); maxY < 1000 {
		t.Fatalf("expected tall full settings page, got MaxY=%.1f", maxY)
	}
	// Test continuous fractional scrolling (like 120Hz smooth trackpad/WASM scroll)
	// AND jump/wheel scroll across the full Settings tree.
	var maxScrollPainted, maxScrollReused int
	var worstStep int
	for step := range 20 {
		prev := st.Y()
		before := tt.Stats()
		tt.Wheel(ui.Point{X: 640, Y: 450}, 0, 220, true, 0)
		tt.Advance(16 * time.Millisecond)
		d := statsDelta(before, tt.Stats())
		if st.Y() <= prev {
			t.Fatalf("wheel step %d did not move: %.1f -> %.1f", step, prev, st.Y())
		}
		if d.Painted > maxScrollPainted {
			maxScrollPainted = d.Painted
			maxScrollReused = d.Reused
			worstStep = step
		}
		if step == 0 || step == 5 || step == 10 || step == 19 {
			t.Logf("wheel step %d y=%.0f: painted=%d reused=%d moved=%d (sections=%d maxY=%.0f)",
				step, st.Y(), d.Painted, d.Reused, d.Moved, len(a.set.SecEls), st.MaxY())
		}
	}
	// Jump to middle, then test a fresh scroll AND a post-resize scroll (where
	// off-screen text nodes are unshaped or dirty, which is what defeats MyGo's
	// ink cache when sections do not clip).
	checkScroll := func(want float32) {
		t.Helper()
		if got := st.Y(); abs32(got-want) > 1 {
			t.Fatalf("settings scroll position %.1f, want %.1f", got, want)
		}
	}
	midY := st.MaxY() * 0.5
	// Pre-warm light-theme glyph shades around midY+80 so shaded text engines
	// (macOS Core Text, where font smoothing caches separate bitmaps per
	// luminance shade) grow the tester's initial 256px glyph atlas before the
	// timed theme-switch frame instead of triggering a 2-pass MakeRoom() retry
	// inside MyGo's e.paint() that double-counts Stats.Painted.
	st.ScrollTo(0, midY+80)
	a.Theme = "light"
	a.Sync()
	tt.Frame()
	a.Theme = "dark"
	a.Sync()
	st.ScrollTo(0, midY)
	tt.Frame()
	checkScroll(midY)
	before := tt.Stats()
	st.ScrollTo(0, midY+40.3)
	tt.Frame()
	checkScroll(midY + 40.3)
	d := statsDelta(before, tt.Stats())
	t.Logf("settings scroll midY=%.1f->%.1f: painted=%d reused=%d moved=%d (worst wheel step %d: painted=%d reused=%d)",
		midY, midY+40.3, d.Painted, d.Reused, d.Moved, worstStep, maxScrollPainted, maxScrollReused)
	// Also test scrolling immediately after a theme switch (invalidates paint on
	// every node in the tree, matching live W6_concurrent_settings / N6!).
	a.Theme = "light"
	a.Sync()
	before = tt.Stats()
	st.ScrollTo(0, midY+80)
	tt.Frame()
	checkScroll(midY + 80)
	dl := statsDelta(before, tt.Stats())
	t.Logf("during theme switch scroll: painted=%d reused=%d moved=%d", dl.Painted, dl.Reused, dl.Moved)
	// Also test scrolling on the frame right after clicking a nav section (glide)
	// or while a switch/segmented control inside a section is animating (flagPosed).
	before = tt.Stats()
	a.showSection("appearance")
	tt.Advance(16 * time.Millisecond)
	dg := statsDelta(before, tt.Stats())
	t.Logf("after showSection(appearance): painted=%d reused=%d moved=%d", dg.Painted, dg.Reused, dg.Moved)
	// Also test a fresh Settings mount where every off-screen section's ink is
	// not yet cached (matching W6/N6 scroll immediately after entering Settings).
	// Use an independent App so the fresh mount cannot take over the
	// scroll state of the original window used by the resize probes.
	fresh := settingsApp()
	tt2 := ui.NewTester(fresh.View, 1280, 900)
	defer tt2.Close()
	tt2.SetScale(1)
	tt2.Frame()
	for range 3 {
		tt2.Frame()
	}
	st2 := fresh.scrollState("settings")
	freshStart := st2.Y()
	before2 := tt2.Stats()
	tt2.Wheel(ui.Point{X: 640, Y: 450}, 0, 500, true, 0)
	tt2.Advance(16 * time.Millisecond)
	dw2 := statsDelta(before2, tt2.Stats())
	t.Logf("fresh mount wheel scroll y=%.0f: painted=%d reused=%d moved=%d (sections=%d)",
		st2.Y(), dw2.Painted, dw2.Reused, dw2.Moved, len(fresh.set.SecEls))
	if st2.Y() <= freshStart {
		t.Fatal("fresh Settings did not scroll")
	}
	// And check when all sections are mounted while scrolling with Wheel right after
	// changing a setting (e.g. Store.Config / Theme switch on a fresh frame).
	tt.Advance(time.Second)
	wheelStart := st.Y()
	before = tt.Stats()
	a.Theme = "dark"
	a.Sync()
	tt.Wheel(ui.Point{X: 640, Y: 450}, 0, 100, true, 0)
	tt.Advance(16 * time.Millisecond)
	d2 := statsDelta(before, tt.Stats())
	if st.Y() <= wheelStart {
		t.Fatalf("theme change wheel did not move: %.1f -> %.1f", wheelStart, st.Y())
	}
	t.Logf("theme=dark + wheel scroll: painted=%d reused=%d moved=%d", d2.Painted, d2.Reused, d2.Moved)
	// And check a pure scroll after setting a scroll offset on a freshly resized
	// view WITHOUT an intervening paint frame.
	tt.Resize(1200, 880)
	before = tt.Stats()
	st.ScrollTo(0, midY+160)
	tt.Frame()
	checkScroll(midY + 160)
	dr2 := statsDelta(before, tt.Stats())
	t.Logf("resize + scroll same frame: painted=%d reused=%d moved=%d", dr2.Painted, dr2.Reused, dr2.Moved)
	// And check scrolling while settings is at y=0 with all 18 sections already mounted,
	// immediately after scrolling down from y=0 to midY in ONE step.
	before = tt.Stats()
	st.ScrollTo(0, 0)
	tt.Frame()
	checkScroll(0)
	dTop := statsDelta(before, tt.Stats())
	t.Logf("jump to top y=0: painted=%d reused=%d moved=%d", dTop.Painted, dTop.Reused, dTop.Moved)
	// Also test scrolling with fractional offset immediately after resize.
	tt.Resize(1120, 860)
	tt.Frame()
	before = tt.Stats()
	st.ScrollTo(0, midY+120.4)
	tt.Frame()
	checkScroll(midY + 120.4)
	dr := statsDelta(before, tt.Stats())
	t.Logf("after resize fractional scroll: painted=%d reused=%d moved=%d", dr.Painted, dr.Reused, dr.Moved)
	const maxPainted = 300
	const maxDirtyPainted = 480
	if d.Painted >= maxPainted {
		t.Errorf("scrolled settings frame painted %d nodes (reused=%d), want < %d so off-screen sections are culled",
			d.Painted, d.Reused, maxPainted)
	}
	if dl.Painted >= maxDirtyPainted {
		t.Errorf("theme-switch scrolled settings frame painted %d nodes (reused=%d), want < %d (was 776 unclipped)",
			dl.Painted, dl.Reused, maxDirtyPainted)
	}
	if d2.Painted >= maxDirtyPainted {
		t.Errorf("theme+wheel scrolled settings frame painted %d nodes (reused=%d), want < %d (was 882 unclipped)",
			d2.Painted, d2.Reused, maxDirtyPainted)
	}
	if dr.Painted >= maxPainted {
		t.Errorf("post-resize scrolled settings frame painted %d nodes (reused=%d), want < %d",
			dr.Painted, dr.Reused, maxPainted)
	}

	// Verify section bounds remain tracked cleanly for navigation.
	for id, el := range a.set.SecEls {
		if !el.Valid() {
			t.Errorf("section %q element invalid after scroll", id)
			continue
		}
		if b := el.Bounds(); b.H <= 0 {
			t.Errorf("section %q has non-positive height %.1f", id, b.H)
		}
		if _, ok := a.set.Tops[id]; !ok {
			t.Errorf("section %q missing from navigation tops map", id)
		}
	}
}

func TestSettingsConnectionFocusRingNotClipped(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Store.Server.Health = &client.Health{Status: "ok"}
	a.Store.Config.Values = map[string]any{}
	a.GoSettings("connection")
	tt := stillTester(a.View, 1280, 900)
	defer tt.Close()
	tt.SetScale(1)
	for range 8 {
		tt.Frame()
	}
	label := locales.SettingsSetupChecks()
	btn, ok := tt.AccessByRole(ui.RoleButton, label)
	if !ok || btn.Offscreen || btn.Bounds.W == 0 {
		t.Fatalf("%q button missing or offscreen: %+v", label, btn.Bounds)
	}
	// Drive keyboard focus onto the "Setup checks" button using Shift+Tab then Tab
	// so FocusVisible is active reliably.
	tt.Focus(label)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	btn, ok = tt.AccessByRole(ui.RoleButton, label)
	if !ok || !btn.Focused {
		t.Fatalf("could not keyboard-focus %q button (ok=%v focused=%v)", label, ok, btn.Focused)
	}
	img := testImage(t, tt)
	bg := colorAt(img, int(btn.Bounds.X)-20, int(btn.Bounds.Y)-2)
	// MyGo's default focus ring is 2px wide at 1px offset (outer edge 3px out).
	// Check both the top edge and the right edge of the button (both sit at
	// the outer boundary of the settings section).
	topRing := colorAt(img, int(btn.Bounds.Center().X), int(btn.Bounds.Y)-2)
	rightRing := colorAt(img, int(btn.Bounds.X+btn.Bounds.W)+2, int(btn.Bounds.Center().Y))
	if colorDist(topRing, bg) < 20 {
		t.Errorf("top focus ring pixel clipped or invisible: got %v, bg %v (bounds=%+v)", topRing, bg, btn.Bounds)
	}
	if colorDist(rightRing, bg) < 20 {
		t.Errorf("right focus ring pixel clipped or invisible: got %v, bg %v (bounds=%+v)", rightRing, bg, btn.Bounds)
	}
}
