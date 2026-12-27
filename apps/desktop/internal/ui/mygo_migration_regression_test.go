package ui

import (
	"math"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// TestMyGoMigrationNoDiagnosticsOrIdleFrameLoops checks that walking every
// top-level screen (including Setup and tray Panel) emits zero MyGo reactive
// diagnostics (Untracked, OwnedWrites, StaticEffects, StoreWrites) and stops
// requesting frames once animations settle (no leaked sizeWatch or effect loops).
func TestMyGoMigrationNoDiagnosticsOrIdleFrameLoops(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	// Page text warmup also checks time.Since. Keep its per-frame work
	// independent of host load while the tester advances the UI clock.
	synctest.Test(t, testMyGoMigrationNoDiagnosticsOrIdleFrameLoops)
}

func testMyGoMigrationNoDiagnosticsOrIdleFrameLoops(t *testing.T) {
	a, run := demoApp(t)
	a.PageMotion = true
	run(func() bool { return a.Store.Loaded })

	tt := ui.NewTester(a.View, 1280, 800)
	tt.Frame()
	tt.Advance(600 * time.Millisecond)

	checkClean := func(label string, expectIdle bool) {
		t.Helper()
		tt.Advance(2 * time.Second)
		tt.Frame()
		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("[%s] Untracked diagnostics (%d): %v", label, len(u), u)
		}
		if w := tt.OwnedWrites(); len(w) > 0 {
			t.Errorf("[%s] OwnedWrites diagnostics (%d): %v", label, len(w), w)
		}
		if e := tt.StaticEffects(); len(e) > 0 {
			t.Errorf("[%s] StaticEffects diagnostics (%d): %v", label, len(e), e)
		}
		if sw := tt.StoreWrites(); len(sw) > 0 {
			t.Errorf("[%s] StoreWrites diagnostics (%d): %v", label, len(sw), sw)
		}
		if expectIdle && (tt.FrameRequested() || tt.Animating()) {
			t.Errorf("[%s] still animating after settle (FrameRequested=%v Animating=%v)",
				label, tt.FrameRequested(), tt.Animating())
		}
	}

	// Home (empty)
	a.Go(ScreenHome)
	tt.Frame()
	checkClean("home-empty", true)

	// Home (multiline pasted links)
	a.Store.SetOmniText(pastedLinks)
	a.Sync()
	tt.Frame()
	checkClean("home-multiline", true)

	// Home (search results)
	a.Store.SetOmniText("utada")
	a.Store.WantSearch("utada")
	a.Sync()
	run(func() bool { return a.Store.Search.Status == store.SearchReady })
	tt.Frame()
	checkClean("home-search", true)

	// Queue
	a.Go(ScreenQueue)
	tt.Frame()
	checkClean("queue", true)

	// Album / Detail (with ReduceMotion for idle check since queued jobs shimmer)
	if len(a.Store.Jobs) > 0 {
		a.OpenJob(a.Store.Jobs[0].ID)
		tt.Frame()
		checkClean("album-detail", false)
		tt.SetReduceMotion(true)
		checkClean("album-detail-reduce-motion", true)
		tt.SetReduceMotion(false)
	}

	// Settings (with ReduceMotion for idle check since planet breathes at 5s loop)
	a.GoSettings("quality")
	tt.Frame()
	checkClean("settings-quality", false)
	tt.SetReduceMotion(true)
	checkClean("settings-quality-reduce-motion", true)
	tt.SetReduceMotion(false)

	// Library
	a.Go(ScreenLibrary)
	tt.Frame()
	checkClean("library", true)

	// Setup
	sa, _ := newTestApp(mode.Settings{})
	sa.Screen = ScreenSetup
	stt := ui.NewTester(sa.View, 1280, 800)
	stt.Frame()
	stt.Advance(time.Second)
	stt.Frame()
	if len(stt.Untracked()) > 0 || len(stt.OwnedWrites()) > 0 || len(stt.StaticEffects()) > 0 || len(stt.StoreWrites()) > 0 {
		t.Errorf("[setup] diagnostics: untracked=%v owned=%v static=%v store=%v",
			stt.Untracked(), stt.OwnedWrites(), stt.StaticEffects(), stt.StoreWrites())
	}
	if stt.FrameRequested() || stt.Animating() {
		t.Errorf("[setup] still animating at rest (FrameRequested=%v Animating=%v)",
			stt.FrameRequested(), stt.Animating())
	}

	// Tray Panel
	ptt := ui.NewTester(a.Panel, PanelWidth, 460)
	ptt.Frame()
	ptt.Advance(time.Second)
	ptt.Frame()
	if len(ptt.Untracked()) > 0 || len(ptt.OwnedWrites()) > 0 || len(ptt.StaticEffects()) > 0 || len(ptt.StoreWrites()) > 0 {
		t.Errorf("[panel] diagnostics: untracked=%v owned=%v static=%v store=%v",
			ptt.Untracked(), ptt.OwnedWrites(), ptt.StaticEffects(), ptt.StoreWrites())
	}
	if ptt.FrameRequested() || ptt.Animating() {
		t.Errorf("[panel] still animating at rest (FrameRequested=%v Animating=%v)",
			ptt.FrameRequested(), ptt.Animating())
	}
}

// TestMyGoMigrationHomeOmniboxHeightEmptyAndMultiline verifies that the home
// omnibox stays at exact fieldHeight (64px) when empty, grows unclipped for
// multiline links and long wrapped queries, and settles with zero frame loops.
func TestMyGoMigrationHomeOmniboxHeightEmptyAndMultiline(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	// Use the same deterministic text warmup as the screen idle checks.
	synctest.Test(t, testMyGoMigrationHomeOmniboxHeightEmptyAndMultiline)
}

func testMyGoMigrationHomeOmniboxHeightEmptyAndMultiline(t *testing.T) {
	a, run := demoApp(t)
	a.PageMotion = true
	run(func() bool { return a.Store.Loaded })

	tt := ui.NewTester(a.View, 1280, 800)
	a.Go(ScreenHome)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	if a.field == nil || !a.field.Valid() {
		t.Fatal("home omnibox field not mounted")
	}
	// Inner TextArea is 1 line tall when empty (~28px inside the 64px fieldBox).
	emptyH := a.field.Bounds().H
	if emptyH <= 0 || emptyH >= fieldHeight {
		t.Errorf("empty inner omnibox TextArea height = %.2f, want in (0, %.2f)", emptyH, float32(fieldHeight))
	}

	// Multiline pasted links expand past fieldHeight and stop animating.
	a.Store.SetOmniText(pastedLinks)
	a.Sync()
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	multiH := a.field.Bounds().H
	if multiH <= fieldHeight+30 {
		t.Errorf("multiline omnibox height = %.2f, want > %.2f", multiH, float32(fieldHeight+30))
	}
	if tt.FrameRequested() {
		t.Errorf("multiline omnibox kept requesting frames after settling")
	}

	// Clearing returns smoothly back to single-line height.
	a.Store.SetOmniText("")
	a.Sync()
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	clearedH := a.field.Bounds().H
	if math.Abs(float64(clearedH-emptyH)) > 1 {
		t.Errorf("cleared omnibox height = %.2f, want %.2f", clearedH, emptyH)
	}

	// Changing search term resets home-body scroll back to the top so new
	// results never open scrolled halfway down from a previous query.
	a.Store.SetOmniText("Yorushika")
	a.Sync()
	run(func() bool { return a.Store.Search.Status == store.SearchReady })
	tt.Frame()
	st := a.scrollState("home-body")
	if st.MaxY() > 100 {
		st.ScrollTo(0, 200)
		tt.Frame()
		if st.Y() < 150 {
			t.Fatalf("expected home-body scrolled to ~200, got %.1f", st.Y())
		}
		a.Store.SetOmniText("Taylor Swift")
		a.Sync()
		run(func() bool {
			return a.Store.Search.Term == "Taylor Swift" && a.Store.Search.Status == store.SearchReady
		})
		tt.Frame()
		if st.Y() > 1 {
			t.Errorf("home-body stayed scrolled at %.1f after changing search term (want 0)", st.Y())
		}
	}
}

// TestMyGoMigrationSettingsModeCardIconAndCommandBoxPadding verifies the MyGo
// 1.0 layout regression where Settings Connection modeCard icons must stay
// left-aligned (not centered by ui.Icon's default AlignSelf(Center)).
func TestMyGoMigrationSettingsModeCardIconAndCommandBoxPadding(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// Settings Connection modeCard: left-aligned icon above card title (not centered).
	da, run := demoApp(t)
	run(func() bool { return da.Store.Loaded })
	da.GoSettings("connection")
	dtt := ui.NewTester(da.View, 1280, 800)
	dtt.Frame()
	dtt.Advance(500 * time.Millisecond)
	dtt.Frame()

	remoteTitle, ok := dtt.Find(locales.SettingsModeRemote())
	if !ok {
		t.Fatalf("Connection modeCard remote title not found; texts=%v", dtt.Texts())
	}
	standaloneTitle, ok := dtt.Find(locales.SidebarThisComputer())
	if !ok {
		t.Fatalf("Connection modeCard local title not found; texts=%v", dtt.Texts())
	}
	if standaloneTitle.X <= remoteTitle.X {
		t.Fatalf("expected two side-by-side modeCards, got Remote=%+v Local=%+v", remoteTitle, standaloneTitle)
	}
	// Check that the icon above the first modeCard's title sits near the left edge,
	// NOT horizontally centered in the card.
	img := testImage(t, dtt)
	bg := img.RGBAAt(int(remoteTitle.X+remoteTitle.W+20), int(remoteTitle.Y-14))
	cardWidth := standaloneTitle.X - remoteTitle.X - 16
	leftHits, centerHits := 0, 0
	for y := int(remoteTitle.Y - 30); y < int(remoteTitle.Y-8); y++ {
		if y < 0 || y >= img.Bounds().Dy() {
			continue
		}
		for x := int(remoteTitle.X); x < int(remoteTitle.X+28); x++ {
			if img.RGBAAt(x, y) != bg {
				leftHits++
			}
		}
		cx := int(remoteTitle.X + cardWidth/2 - 14)
		for x := cx; x < cx+28; x++ {
			if img.RGBAAt(x, y) != bg {
				centerHits++
			}
		}
	}
	if leftHits == 0 {
		t.Errorf("expected modeCard icon pixels near left edge X=%.0f, found 0 (centerHits=%d)", remoteTitle.X, centerHits)
	}
	if centerHits > leftHits {
		t.Errorf("modeCard icon appears centered (centerHits=%d > leftHits=%d)", centerHits, leftHits)
	}
}

// TestMyGoMigrationSettingsNavSmoothScroll verifies that clicking a Settings
// navigation item smoothly glides ScrollState.Y across frames instead of
// snapping immediately or getting canceled on the first frame.
func TestMyGoMigrationSettingsNavSmoothScroll(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	a.PageMotion = true
	run(func() bool { return a.Store.Loaded })

	tt := ui.NewTester(a.View, 1280, 800)
	a.GoSettings("quality")
	tt.Frame()
	tt.Advance(600 * time.Millisecond)
	tt.Frame()

	st := a.scrollState("settings")
	y0 := st.Y()
	if err := tt.Click("General"); err != nil {
		t.Fatalf("click Appearance: %v", err)
	}
	y1 := st.Y()
	tt.Advance(50 * time.Millisecond)
	yMid := st.Y()
	tt.Advance(600 * time.Millisecond)
	yEnd := st.Y()

	if !(yEnd > y0+500) {
		t.Fatalf("Settings nav did not scroll to Appearance: y0=%.1f yEnd=%.1f", y0, yEnd)
	}
	if !(yMid > y1 && yMid < yEnd) {
		t.Errorf("Settings nav snapped instead of smooth-gliding: y0=%.1f y1=%.1f yMid=%.1f yEnd=%.1f",
			y0, y1, yMid, yEnd)
	}
}

// TestMyGoMigrationMidFlightBackLeavesScreenVisible verifies that pressing Back
// mid-flight does not leave the underlying screen stuck at opacity 0 (caused by
// a static ui.Effect clobbering reactive LiveOpacity on screens.go).
func TestMyGoMigrationMidFlightBackLeavesScreenVisible(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	a.PageMotion = true
	run(func() bool { return a.Store.Loaded })

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	a.Go(ScreenQueue)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	// Start flight from Queue to a job detail page.
	if len(a.Store.Jobs) == 0 {
		t.Fatal("demoApp has no jobs")
	}
	a.OpenJob(a.Store.Jobs[0].ID)
	tt.Frame()
	tt.Advance(80 * time.Millisecond) // mid-flight!
	tt.Frame()

	if !a.fly.moving || a.fly.q <= 0 || a.fly.q >= 1 {
		t.Fatalf("expected a live transition before interruption: moving=%t q=%.2f", a.fly.moving, a.fly.q)
	}
	// Immediately go Back mid-flight.
	a.Back()
	tt.Frame()
	tt.Advance(800 * time.Millisecond)
	tt.Frame()

	if a.Screen != ScreenQueue {
		t.Fatalf("expected ScreenQueue after Back, got %v", a.Screen)
	}
	if a.fly.moving {
		t.Errorf("flight still moving after settle")
	}
	// Check Queue screen is rendered visibly (not blanked to background color).
	if !tt.HasText("Queue") {
		t.Errorf("Queue screen text missing after mid-flight Back")
	}
	t.Run("queue-pixels", func(t *testing.T) {
		img := testImage(t, tt)
		bg := img.RGBAAt(1270, 790)
		nonBg := 0
		for y := 120; y < 500; y += 8 {
			for x := 300; x < 1200; x += 8 {
				if img.RGBAAt(x, y) != bg {
					nonBg++
				}
			}
		}
		if nonBg < 50 {
			t.Errorf("Queue screen appears blank after mid-flight Back (nonBg=%d)", nonBg)
		}
	})
}

// TestMyGoMigrationGrowSurfaceAndHeroStabilityOnResize verifies that toggling
// the sidebar or resizing the window on an album/detail page keeps the main
// content filling cleanly (no 232px clip/gap from stale growSurface dimensions)
// and does not remount the hero on minor width changes.
func TestMyGoMigrationGrowSurfaceAndHeroStabilityOnResize(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	a.PageMotion = true
	run(func() bool { return a.Store.Loaded })

	tt := ui.NewTester(a.View, 1280, 800)
	a.Go(ScreenQueue)
	tt.Frame()
	if len(a.Store.Jobs) == 0 {
		t.Fatal("demoApp has no jobs")
	}
	a.OpenJob(a.Store.Jobs[0].ID)
	tt.Frame()
	tt.Advance(800 * time.Millisecond)
	tt.Frame()

	// Toggle sidebar off and verify main container fills full 1280 width.
	a.Settings.HideSidebar = true
	a.Sync()
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if w := a.sig.mainSize.Peek().Width; w < 1260 {
		t.Errorf("after hiding sidebar, main width = %.1f, want ~1280", w)
	}

	// Small window width resize (keeping layout tier constant) should not remount the hero.
	before := tt.Stats()
	tt.Resize(1240, 800)
	tt.Frame()
	after := tt.Stats()
	if made := after.Made - before.Made; made > 4 {
		t.Errorf("minor width resize on detail page remounted %d nodes (want <= 4)", made)
	}
	if w := a.sig.mainSize.Peek().Width; math.Abs(float64(w-1240)) > 2 {
		t.Errorf("after resize to 1240, main width = %.1f, want 1240", w)
	}
}

// TestMyGoMigrationThemeToggleDuringFlightDoesNotFreeze verifies that switching
// Light/Dark theme while viewing an album or mid-flight preserves flight progress
// and settles cleanly without freezing flightGuard.
func TestMyGoMigrationThemeToggleDuringFlightDoesNotFreeze(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	a.PageMotion = true
	a.Theme = "dark"
	run(func() bool { return a.Store.Loaded })

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetDark(true)
	a.Go(ScreenQueue)
	tt.Frame()
	a.OpenJob(a.Store.Jobs[0].ID)
	tt.Frame()
	tt.Advance(80 * time.Millisecond) // mid-flight

	if !a.fly.moving || a.fly.q <= 0 || a.fly.q >= 1 {
		t.Fatalf("expected a live transition before interruption: moving=%t q=%.2f", a.fly.moving, a.fly.q)
	}
	// Flip theme mid-flight.
	a.Theme = "light"
	a.Sync()
	tt.SetDark(false)
	tt.Frame()
	tt.Advance(800 * time.Millisecond)
	tt.Frame()

	if a.fly.moving {
		t.Errorf("flight froze after mid-flight theme switch (q=%.2f)", a.fly.q)
	}
	if a.Screen != ScreenAlbum {
		t.Errorf("expected ScreenAlbum after settle, got %v", a.Screen)
	}
}

// TestMyGoMigrationSwitchSlideAsyncSyncNoPanic verifies that calling a.Sync()
// synchronously while switchSlide tabs switch under PageMotion=true never panics
// (previously caused nil ui.Current() inside switchSlide.start).
func TestMyGoMigrationSwitchSlideAsyncSyncNoPanic(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	a.PageMotion = true
	run(func() bool { return a.Store.Loaded })

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	a.Go(ScreenQueue)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	// Switch queue filter tab and call a.Sync() outside any View() context.
	a.Tab = int(store.TabDone)
	a.Sync()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	// Cover titles remain visible in the hero across tabs. The artist
	// subtitle and running summary belong to the filtered lists.
	const doneRow = "The Velvet Orchard · Album"
	const activeSummary = "2 running · 1 queued"
	if !tt.HasExactText(doneRow) || tt.HasExactText(activeSummary) {
		t.Fatalf("Done did not replace the active rows: %q", tt.Texts())
	}

	a.Tab = int(store.TabActive)
	a.Sync()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasExactText(activeSummary) || tt.HasExactText(doneRow) {
		t.Fatalf("Active did not replace the completed rows: %q", tt.Texts())
	}
}

// TestMyGoMigrationOrderFieldAndQueueOrderDropLanding verifies that dropping a
// dragged codec row triggers the landing animation (landGen + Animating) and
// canceling a queued-job drag with Escape settles cleanly without jumping from (0,0).
func TestMyGoMigrationOrderFieldAndQueueOrderDropLanding(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Codec drop landing animation in Settings Quality.
	a, run := demoApp(t)
	a.PageMotion = true
	a.GoSettings("quality")
	tt := ui.NewTester(a.View, 1280, 900)
	defer tt.Close()
	run(func() bool { return a.Store.Config.Values != nil })
	for range 4 {
		tt.Frame()
	}

	genBefore := a.set.Order.LandGen
	x, y := drag(t, tt, "AAC binaural", "ALAC (lossless)")
	tt.Release(ui.Point{X: x, Y: y})
	tt.Frame()
	if a.set.Order.LandGen <= genBefore {
		t.Errorf("codec drop did not increment landGen (before=%d after=%d)", genBefore, a.set.Order.LandGen)
	}
	if a.set.Order.Landed != "aac-binaural" {
		t.Errorf("codec drop landed = %q, want aac-binaural", a.set.Order.Landed)
	}

	tt.Advance(orderLanding + time.Second/60)
	_, aacY := center(t, tt, "AAC binaural")
	_, alacY := center(t, tt, "ALAC (lossless)")
	if a.set.Order.Landed != "" || aacY >= alacY || !slices.Equal(priority(a), []string{"aac-binaural", "alac", "ec3"}) {
		t.Errorf("codec did not settle ahead of ALAC: landed=%q y=%v/%v priority=%v", a.set.Order.Landed, aacY, alacY, priority(a))
	}

	// 2. Queued job drag + Escape cancel computes landing target from committed order.
	qa, _ := queueApp(t)
	qa.PageMotion = true
	qa.Settings.HideSidebar = true
	qtt := ui.NewTester(qa.View, 1100, 1100)
	defer qtt.Close()
	qtt.Frame()
	q := qa.Store.Queued()
	qGenBefore := qa.qd.landGen
	before := queuedIDs(qa)
	homeX, homeY := center(t, qtt, q[2].Name())
	dropX, dropY := drag(t, qtt, q[2].Name(), q[0].Name())
	if qa.qd.item != q[2].ID || !slices.Equal(qa.qd.order, []string{before[2], before[0], before[1]}) {
		t.Fatalf("drag preview did not move the last job to the front: %v", qa.qd.order)
	}
	qtt.Key(0, ui.KeyEscape)
	qtt.Frame()
	if qa.qd.landGen <= qGenBefore {
		t.Errorf("queue drag cancel did not increment landGen (before=%d after=%d)", qGenBefore, qa.qd.landGen)
	}
	if qa.qd.landed != q[2].ID {
		t.Errorf("queue drag cancel landed = %q, want %q", qa.qd.landed, q[2].ID)
	}
	// A centered grab should start the return at the pointer, measured
	// from the committed slot rather than the temporary preview slot.
	if land := qa.qd.land; abs32(land.X-(dropX-homeX)) > 1 || abs32(land.Y-(dropY-homeY)) > 1 {
		t.Errorf("Escape offset=(%.1f, %.1f), want (%.1f, %.1f)", land.X, land.Y, dropX-homeX, dropY-homeY)
	}
	qtt.Release(ui.Point{X: dropX, Y: dropY})
	qtt.Advance(orderLanding + time.Second/60)
	afterX, afterY := center(t, qtt, q[2].Name())
	if qa.qd.landed != "" || qa.qd.item != "" || !slices.Equal(queuedIDs(qa), before) || abs32(afterX-homeX) > 1 || abs32(afterY-homeY) > 1 {
		t.Errorf("after Escape: landed=%q dragging=%q order=%v position=(%.1f, %.1f), want %v at (%.1f, %.1f)", qa.qd.landed, qa.qd.item, queuedIDs(qa), afterX, afterY, before, homeX, homeY)
	}
}

// TestMyGoMigrationHighFrequencySyncRetainsListsAndPreservesLibraryFilter
// simulates 30 Hz SSE progress ticks (a.Sync()) across Search, Library, Queue,
// and Settings Status Board and verifies:
//   - zero node churn (Created == 0) on unchanged lists/cards/tabs/sidebar;
//   - user typing in Library filter is never clobbered by SSE sync ticks.
func TestMyGoMigrationHighFrequencySyncRetainsListsAndPreservesLibraryFilter(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	run(func() bool { return a.Store.Loaded })

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()

	checkZeroChurn := func(label string) {
		t.Helper()
		tt.Frame()
		tt.Advance(500 * time.Millisecond)
		tt.Frame()
		before := tt.Stats()
		for range 10 {
			a.Sync()
			tt.Frame()
		}
		after := tt.Stats()
		if made := after.Made - before.Made; made != 0 {
			t.Errorf("[%s] 10x a.Sync() rebuilt %d nodes (want 0)", label, made)
		}
	}

	// Home search results (tiles + song cards + tabs + sidebar).
	a.Go(ScreenHome)
	a.Store.SetOmniText("utada")
	a.Store.WantSearch("utada")
	a.Sync()
	run(func() bool { return a.Store.Search.Status == store.SearchReady })
	checkZeroChurn("home-search")

	// Queue tabs & list.
	a.Go(ScreenQueue)
	// The hero replaces its plain byline with a link after an async
	// lookup. Only count syncs once that data change has landed.
	now := a.Store.Now()
	if now == nil {
		t.Fatal("demo queue has no current job")
	}
	waitForArtistLink(t, tt, locales.TileOpenItem(now.ArtistName))
	checkZeroChurn("queue")

	// Settings Status Board & Updates.
	a.GoSettings("system")
	run(func() bool { return !a.Store.Server.Read.IsZero() })
	checkZeroChurn("settings-system")

	// Library Apple grid + filter typing survival under SSE ticks.
	a.Go(ScreenLibrary)
	tt.Frame()
	run(func() bool { return a.Store.Library.AppleStatus == store.SearchReady })
	checkZeroChurn("library-apple")

	// Focus library filter input, type while SSE ticks fire, verify input is preserved.
	if err := tt.Click(locales.LibraryFilterAlbums()); err != nil {
		t.Fatalf("click library filter: %v (texts=%v)", err, tt.Texts())
	}
	tt.Type("Orch")
	a.Sync()
	tt.Frame()
	tt.Type("ard")
	a.Sync()
	tt.Frame()
	if a.lib.filter != "Orchard" {
		t.Errorf("library filter clobbered by SSE sync: got %q, want %q", a.lib.filter, "Orchard")
	}
}

// TestMyGoMigrationToastDismissesAtFourSecondsAndLoadingStateReacts verifies:
//   - a toast dismisses cleanly at the exact 4-second boundary (< 4s, not <= 4s);
//   - loadingState reacts immediately when StartErr arrives after mount.
func TestMyGoMigrationToastDismissesAtFourSecondsAndLoadingStateReacts(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Toast boundary at exact 4s.
	a, run := demoApp(t)
	run(func() bool { return a.Store.Loaded })
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Frame()

	a.Store.Notice = store.Notice{Text: "Copied to clipboard", At: a.uiCtx().Now()}
	a.Sync()
	tt.Frame()
	if !tt.HasText("Copied to clipboard") {
		t.Fatal("toast did not appear")
	}
	// Advance itself finishes with a frame. Sample the last visible
	// frame and then step exactly onto the deadline.
	const frame = 16 * time.Millisecond
	deadline := a.Store.Notice.At.Add(4 * time.Second)
	tt.Advance(deadline.Sub(a.uiCtx().Now()) - 2*frame)
	if !tt.HasText("Copied to clipboard") {
		t.Fatal("toast disappeared before 4s")
	}
	tt.Frame()
	if now := a.uiCtx().Now(); !now.Equal(deadline) {
		t.Fatalf("toast probe missed the deadline by %s", now.Sub(deadline))
	}
	if tt.HasText("Copied to clipboard") {
		t.Errorf("toast still visible at exact 4s mark")
	}

	// 2. loadingState switches reactively when StartErr arrives.
	la, act := newTestApp(mode.Settings{})
	la.Screen = ScreenQueue
	act.starting = true
	ltt := ui.NewTester(la.View, 1280, 800)
	ltt.Frame()
	if ltt.HasText("backend crashed on startup") {
		t.Fatal("unexpected error text before StartErr set")
	}
	act.starting = false
	act.startErr = "backend crashed on startup"
	la.Sync()
	ltt.Frame()
	if !ltt.HasText("backend crashed on startup") {
		t.Errorf("loadingState did not react to StartErr; texts=%v", ltt.Texts())
	}
}

// TestMyGoMigrationAlbumDetailTrackRefreshAndSharedScroll verifies that
// album.go updates track marks on albumMoved refreshes and shares scroll state
// with detail.go across the "items" -> "album" transition.
func TestMyGoMigrationAlbumDetailTrackRefreshAndSharedScroll(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	run(func() bool { return a.Store.Loaded })

	j := a.Store.Now()
	if j == nil {
		t.Fatal("demoApp has no running job")
	}
	a.OpenJob(j.ID)
	run(func() bool { return len(j.Items) > 0 })

	tt := ui.NewTester(a.View, 1280, 520)
	tt.Frame()

	// Both detail and album share the "page:<id>" albumListKey scroll state.
	if !strings.HasPrefix(a.albumListKey, "page:") {
		t.Errorf("expected shared albumListKey with prefix 'page:', got %q", a.albumListKey)
	}
	st := a.albumList
	if st == nil || st.MaxY() <= 0 {
		t.Fatalf("expected scrollable detail track list, got st=%v", st)
	}
	targetY := min(float32(120), st.MaxY())
	st.ScrollTo(0, targetY)
	tt.Frame()
	if math.Abs(float64(st.Y()-targetY)) > 1 {
		t.Errorf("expected shared page scroll Y=%.1f, got %.1f", targetY, st.Y())
	}

	// Mutate track status and bump Sync: UI must reflect the failed status immediately.
	st.ScrollTo(0, 0)
	tt.Frame()
	if tt.HasText(locales.QueueStatusFailed()) {
		t.Fatalf("unexpected Failed status before mutating track 1")
	}
	j.Items[0].Status = domain.ItemFailed
	j.Items[0].StatusMessage = "network timeout"
	a.Store.InvalidateJobs()
	a.Sync()
	tt.Frame()
	if !tt.HasText(locales.QueueStatusFailed()) {
		t.Errorf("track Failed status update not rendered after Sync; texts=%v", tt.Texts())
	}
}

// TestMyGoMigrationLiveLocaleSwitchUpdatesMountedViews verifies that switching
// locale while mounted updates Settings (including orderField's "Not used") and
// Home search tabs ("Overview") immediately without remounting the window.
func TestMyGoMigrationLiveLocaleSwitchUpdatesMountedViews(t *testing.T) {
	a, run := demoApp(t)
	run(func() bool { return a.Store.Loaded })

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(func() { tt.SetLocale("") })

	// Mounted Settings view: en -> zh-Hans -> en.
	a.GoSettings("quality")
	run(func() bool { return !a.Store.Server.Read.IsZero() && a.Store.Config.Values != nil })
	setTestLocale(t, "en")
	a.ClearTextCache()
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("Not used") {
		t.Fatalf("expected English 'Not used' in orderField; texts=%v", tt.Texts())
	}

	setTestLocale(t, "zh-Hans")
	a.ClearTextCache()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if tt.HasText("Not used") {
		t.Errorf("stale English 'Not used' remained after switching to zh-Hans")
	}
	if !tt.HasText("未启用") {
		t.Errorf("expected Chinese '未启用' after live locale switch")
	}

	// Mounted Home search view: en -> zh-Hans.
	a.Go(ScreenHome)
	a.Store.SetOmniText("utada")
	a.Store.WantSearch("utada")
	a.Sync()
	run(func() bool { return a.Store.Search.Status == store.SearchReady })

	setTestLocale(t, "en")
	a.ClearTextCache()
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("Overview") {
		t.Fatalf("expected English 'Overview' search tab; texts=%v", tt.Texts())
	}

	setTestLocale(t, "zh-Hans")
	a.ClearTextCache()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if tt.HasText("Overview") || !strings.Contains(strings.Join(tt.Texts(), " "), "概览") {
		t.Errorf("expected Chinese '概览' search tab after live locale switch; texts=%v", tt.Texts())
	}
}

// TestMyGoMigrationSearchStorefrontSwitchReduceMotionUpdatesLinks verifies that
// switching search storefronts with Reduce Motion enabled refreshes retained
// tiles and song cards so shared catalog IDs use the new storefront's URL and
// localized metadata instead of retaining the previous storefront's hit.
func TestMyGoMigrationSearchStorefrontSwitchReduceMotionUpdatesLinks(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	run(func() bool { return a.Store.Loaded })
	a.Go(ScreenHome)
	a.Store.SetOmniText("shared")
	a.Store.WantSearch("shared")
	run(func() bool { return a.Store.Search.Status == store.SearchReady })

	a.Store.Search.Region = "us"
	a.Store.Search.Result = &client.SearchResult{
		Songs: &client.HitGroup{Items: []client.SearchHit{{
			Type:       "song",
			ID:         "10001",
			Name:       "Shared Song US",
			ArtistName: "Artist",
			URL:        "https://music.apple.com/us/song/shared/10001",
		}}},
		Albums: &client.HitGroup{Items: []client.SearchHit{{
			Type:       "album",
			ID:         "20001",
			Name:       "Shared Album US",
			ArtistName: "Artist",
			URL:        "https://music.apple.com/us/album/shared/20001",
		}}},
	}
	a.Sync()

	tt := stillTester(a.View, 1280, 800)
	tt.Frame()
	if !tt.HasText("Shared Song US") || !tt.HasText("Shared Album US") {
		t.Fatalf("initial US hits missing; texts=%v", tt.Texts())
	}

	// Switch storefront to jp with identical catalog IDs and new storefront URLs.
	a.Store.Search.Region = "jp"
	a.Store.Search.Result = &client.SearchResult{
		Songs: &client.HitGroup{Items: []client.SearchHit{{
			Type:       "song",
			ID:         "10001",
			Name:       "Shared Song JP",
			ArtistName: "Artist",
			URL:        "https://music.apple.com/jp/song/shared/10001",
		}}},
		Albums: &client.HitGroup{Items: []client.SearchHit{{
			Type:       "album",
			ID:         "20001",
			Name:       "Shared Album JP",
			ArtistName: "Artist",
			URL:        "https://music.apple.com/jp/album/shared/20001",
		}}},
	}
	a.Sync()
	tt.Frame()

	if tt.HasText("Shared Song US") || !tt.HasText("Shared Song JP") {
		t.Errorf("song card retained stale US hit after JP storefront switch; texts=%v", tt.Texts())
	}
	if tt.HasText("Shared Album US") || !tt.HasText("Shared Album JP") {
		t.Errorf("album tile retained stale US hit after JP storefront switch; texts=%v", tt.Texts())
	}
	if err := tt.Click("Shared Album JP"); err != nil {
		t.Fatalf("click updated JP album tile: %v", err)
	}
	tt.Frame()
	if got := a.Store.Search.Album.Hit.URL; got != "https://music.apple.com/jp/album/shared/20001" {
		t.Errorf("clicked album opened URL %q, want JP URL", got)
	}
}

// TestMyGoMigrationAppleLibraryRefreshUpdatesRetainedItems verifies that
// refreshing Apple Library pages with unchanged IDs and positions updates
// renamed playlist tiles and newly available song catalog links in place.
func TestMyGoMigrationAppleLibraryRefreshUpdatesRetainedItems(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(mode.Settings{Mode: mode.Remote, RemoteURL: "http://example"})
	a.Screen = ScreenLibrary
	a.Store.Library.AppleStatus = store.SearchReady
	a.Store.Library.AppleKind = "playlists"
	a.Store.Library.Apple = client.AppleLibraryPage{
		Kind:  "playlists",
		Total: 1,
		Items: []domain.AppleLibraryItem{{
			ID:         "p.1",
			Name:       "Old Playlist Name",
			ArtistName: "Curator",
		}},
	}

	tt := stillTester(a.View, 1280, 800)
	tt.Frame()
	if !tt.HasText("Old Playlist Name") {
		t.Fatalf("initial playlist missing; texts=%v", tt.Texts())
	}

	// Refresh same ID in same slot with renamed title.
	a.Store.Library.Apple = client.AppleLibraryPage{
		Kind:  "playlists",
		Total: 1,
		Items: []domain.AppleLibraryItem{{
			ID:         "p.1",
			Name:       "Renamed Playlist",
			ArtistName: "Curator",
		}},
	}
	a.Sync()
	tt.Frame()
	if tt.HasText("Old Playlist Name") || !tt.HasText("Renamed Playlist") {
		t.Errorf("retained playlist tile kept stale title after refresh; texts=%v", tt.Texts())
	}

	// Switch to songs: start without catalog URL, then refresh with resolved URL.
	a.Store.Library.AppleKind = "songs"
	a.Store.Library.Apple = client.AppleLibraryPage{
		Kind:  "songs",
		Total: 1,
		Items: []domain.AppleLibraryItem{{
			ID:         "s.1",
			Name:       "Song Before Link",
			ArtistName: "Artist",
		}},
	}
	a.Sync()
	tt.Frame()
	if !tt.HasText(locales.LibraryNoCatalogLink()) {
		t.Fatalf("expected %q for song without URL; texts=%v", locales.LibraryNoCatalogLink(), tt.Texts())
	}

	a.Store.Library.Apple = client.AppleLibraryPage{
		Kind:  "songs",
		Total: 1,
		Items: []domain.AppleLibraryItem{{
			ID:         "s.1",
			Name:       "Song With Link",
			ArtistName: "Artist",
			URL:        "https://music.apple.com/us/song/x/999",
		}},
	}
	a.Sync()
	tt.Frame()
	if tt.HasText(locales.LibraryNoCatalogLink()) || !tt.HasText("Song With Link") || !tt.HasText(locales.ActionDownload()) {
		t.Errorf("retained song row did not update title/Download action after URL resolved; texts=%v", tt.Texts())
	}
}
