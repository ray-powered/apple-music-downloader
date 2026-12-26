package ui

import (
	"encoding/json"
	"image"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// Reactive budget ceilings for the MyGo 1.0 Retained UI refactor.
// Phase 0 pins generous baseline ceilings so every subsequent phase tightens
// the budgets it owns in the same commit/PR.
const (
	// S1/S2/S3: 10× active job progress ticks on Queue, Detail, Settings, Home.
	// Phase 3B tightened S3a/S3b <= 40 via domain-scoped Store.TakeDirty() + SyncStore().
	// Phase 3C tightened S1 <= 300, S2 <= 220 via entity-scoped jobRev/itemRev + Memos.
	budgetS1Bindings  = 300
	budgetS2Bindings  = 220
	budgetS3aBindings = 40
	budgetS3bBindings = 40

	// S4: Dark -> Light live theme switch on Settings, Queue, and Tray Panel.
	// Phase 1B tightened: zero tree teardown (Made == 0) across all three;
	// Queue Restyled reflects heroColorsLive's NonMotion color crossfade.
	budgetS4aMade     = 0
	budgetS4aShaped   = 4
	budgetS4aRestyled = 5
	budgetS4bMade     = 0
	budgetS4bShaped   = 0
	budgetS4bRestyled = 25
	budgetS4cMade     = 0
	budgetS4cShaped   = 0
	budgetS4cRestyled = 15

	// S5: Pointer hover in+out on Ghost button, More icon button, Album track row.
	// Phase 2 tightened: pure engine .Group() + s.GroupHover + s.When (0 bindings).
	budgetS5GhostBindings = 0
	budgetS5MoreBindings  = 0
	budgetS5TrackBindings = 0

	// S6: Settings nav switch (14 items) and Home Search 2× ArrowDown.
	// Phase 2 tightened: O(1) ui.NewSelector across nav items and search cards.
	budgetS6aBindings = 25
	budgetS6bBindings = 20
)

func statsDelta(before, after ui.Stats) ui.Stats {
	return ui.Stats{
		Frames:   after.Frames - before.Frames,
		Made:     after.Made - before.Made,
		Measured: after.Measured - before.Measured,
		Arranged: after.Arranged - before.Arranged,
		Shaped:   after.Shaped - before.Shaped,
		Painted:  after.Painted - before.Painted,
		Reused:   after.Reused - before.Reused,
		Moved:    after.Moved - before.Moved,
		Bindings: after.Bindings - before.Bindings,
		Restyled: after.Restyled - before.Restyled,
		Layers:   after.Layers - before.Layers,
	}
}

func assertZeroDiagnostics(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("[%s] Untracked (%d): %v", label, len(u), u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("[%s] OwnedWrites (%d): %v", label, len(w), w)
	}
	if e := tt.StaticEffects(); len(e) > 0 {
		t.Errorf("[%s] StaticEffects (%d): %v", label, len(e), e)
	}
	if sw := tt.StoreWrites(); len(sw) > 0 {
		t.Errorf("[%s] StoreWrites (%d): %v", label, len(sw), sw)
	}
}

func settleTester(tt *ui.Tester) {
	tt.Frame()
	for range 12 {
		if !tt.Animating() && !tt.FrameRequested() {
			break
		}
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
	}
	// Let any pending overlay scrollbar hold/fade timer settle so screen-switch
	// measurements reflect only the target operation.
	tt.Advance(scrollHold + scrollFadeOut + 50*time.Millisecond)
	tt.Frame()
}

// TestReactiveBudgetsHotPathAndSelection guards S1–S3 (10× progress tick fanout
// across Queue, Detail, Settings, and Home Search) and S6 (Settings nav and
// Home Search keyboard selection) against reactive regressions.
func TestReactiveBudgetsHotPathAndSelection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	a.PageMotion = true
	run(func() bool { return a.Store.Loaded })

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetReduceMotion(true)
	settleTester(tt)

	now := a.Store.Now()
	if now == nil {
		t.Fatal("demoApp has no running job")
	}
	a.Store.WantTracks(now)
	run(func() bool { return len(now.Items) > 0 })

	eventSeq := int64(1_000_000)
	findActiveItemIdx := func() int {
		for i := range now.Items {
			if now.Items[i].Status == domain.ItemDownloading {
				return i
			}
		}
		return 0
	}
	dlFrac := 0.10
	tickActiveJob := func() {
		eventSeq++
		idx := findActiveItemIdx()
		it := now.Items[idx]
		it.Status = domain.ItemDownloading
		dlFrac += 0.05
		if dlFrac > 0.90 {
			dlFrac = 0.15
		}
		it.Progress.Download = dlFrac
		it.Progress.DownloadBytes += 65536
		raw, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		a.Store.ApplyEvent(now.ID, domain.Event{
			ID:      eventSeq,
			Type:    domain.EventItemProgress,
			ItemID:  it.ID,
			Payload: raw,
		})
		a.SyncStore()
		tt.Frame()
	}

	// S1: Queue 10× active job tick.
	a.Go(ScreenQueue)
	settleTester(tt)
	tickActiveJob() // ensure the target item is already in ItemDownloading before measuring pure progress ticks
	before := tt.Stats()
	for range 10 {
		tickActiveJob()
	}
	s1 := statsDelta(before, tt.Stats())
	t.Logf("S1 Queue 10x tick: Made=%d Bindings=%d Restyled=%d Shaped=%d Painted=%d",
		s1.Made, s1.Bindings, s1.Restyled, s1.Shaped, s1.Painted)
	if s1.Made != 0 {
		t.Errorf("S1 Queue 10x tick rebuilt %d nodes (want 0)", s1.Made)
	}
	if s1.Bindings > budgetS1Bindings {
		t.Errorf("S1 Queue 10x tick Bindings=%d > budget %d", s1.Bindings, budgetS1Bindings)
	}
	assertZeroDiagnostics(t, tt, "S1-queue")

	// S2: Detail 10× single track tick.
	a.OpenJob(now.ID)
	run(func() bool { return len(now.Items) > 0 })
	settleTester(tt)
	tickActiveJob()
	before = tt.Stats()
	for range 10 {
		tickActiveJob()
	}
	s2 := statsDelta(before, tt.Stats())
	t.Logf("S2 Detail 10x tick: Made=%d Bindings=%d Restyled=%d Shaped=%d Painted=%d",
		s2.Made, s2.Bindings, s2.Restyled, s2.Shaped, s2.Painted)
	if s2.Made != 0 {
		t.Errorf("S2 Detail 10x tick rebuilt %d nodes (want 0)", s2.Made)
	}
	if s2.Bindings > budgetS2Bindings {
		t.Errorf("S2 Detail 10x tick Bindings=%d > budget %d", s2.Bindings, budgetS2Bindings)
	}
	assertZeroDiagnostics(t, tt, "S2-detail")

	// S3a: Settings (Quality) 10× unrelated active job tick.
	a.GoSettings("quality")
	run(func() bool { return !a.Store.Server.Read.IsZero() && a.Store.Config.Values != nil })
	settleTester(tt)
	tickActiveJob()
	before = tt.Stats()
	for range 10 {
		tickActiveJob()
	}
	s3a := statsDelta(before, tt.Stats())
	t.Logf("S3a Settings 10x unrelated tick: Made=%d Bindings=%d Restyled=%d Painted=%d",
		s3a.Made, s3a.Bindings, s3a.Restyled, s3a.Painted)
	if s3a.Made != 0 {
		t.Errorf("S3a Settings 10x unrelated tick rebuilt %d nodes (want 0)", s3a.Made)
	}
	if s3a.Bindings > budgetS3aBindings {
		t.Errorf("S3a Settings 10x unrelated tick Bindings=%d > budget %d", s3a.Bindings, budgetS3aBindings)
	}

	// S6a: Settings 14-item nav click.
	before = tt.Stats()
	if err := tt.Click(locales.SettingsNavAppearance()); err != nil {
		t.Fatalf("click Settings Appearance nav: %v", err)
	}
	tt.Frame()
	s6a := statsDelta(before, tt.Stats())
	if a.set.Page != "appearance" {
		t.Fatalf("nav click did not select Appearance: %q", a.set.Page)
	}
	t.Logf("S6a Settings nav click: Made=%d Bindings=%d Restyled=%d Painted=%d",
		s6a.Made, s6a.Bindings, s6a.Restyled, s6a.Painted)
	if s6a.Made != 0 {
		t.Errorf("S6a Settings nav click rebuilt %d nodes (want 0)", s6a.Made)
	}
	if s6a.Bindings > budgetS6aBindings {
		t.Errorf("S6a Settings nav click Bindings=%d > budget %d", s6a.Bindings, budgetS6aBindings)
	}
	assertZeroDiagnostics(t, tt, "S6a-settings-nav")

	// S3b: Home Search 10× unrelated active job tick.
	a.Go(ScreenHome)
	a.Store.SetOmniText("utada")
	a.Store.WantSearch("utada")
	a.Sync()
	run(func() bool { return a.Store.Search.Status == store.SearchReady })
	settleTester(tt)
	tickActiveJob()
	before = tt.Stats()
	for range 10 {
		tickActiveJob()
	}
	s3b := statsDelta(before, tt.Stats())
	t.Logf("S3b HomeSearch 10x unrelated tick: Made=%d Bindings=%d Restyled=%d Painted=%d",
		s3b.Made, s3b.Bindings, s3b.Restyled, s3b.Painted)
	if s3b.Made != 0 {
		t.Errorf("S3b HomeSearch 10x unrelated tick rebuilt %d nodes (want 0)", s3b.Made)
	}
	if s3b.Bindings > budgetS3bBindings {
		t.Errorf("S3b HomeSearch 10x unrelated tick Bindings=%d > budget %d", s3b.Bindings, budgetS3bBindings)
	}

	// S6b: Home Search 2× ArrowDown selection move.
	before = tt.Stats()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	firstSel := a.searchSel
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if firstSel == "" || !a.searchKeyed || a.searchSel == "" || firstSel == a.searchSel {
		t.Fatalf("two Down keys did not move the search selection: %q -> %q", firstSel, a.searchSel)
	}
	s6b := statsDelta(before, tt.Stats())
	t.Logf("S6b HomeSearch 2x ArrowDown: Made=%d Bindings=%d Restyled=%d Painted=%d",
		s6b.Made, s6b.Bindings, s6b.Restyled, s6b.Painted)
	if s6b.Made != 0 {
		t.Errorf("S6b HomeSearch 2x ArrowDown rebuilt %d nodes (want 0)", s6b.Made)
	}
	if s6b.Bindings > budgetS6bBindings {
		t.Errorf("S6b HomeSearch 2x ArrowDown Bindings=%d > budget %d", s6b.Bindings, budgetS6bBindings)
	}
	assertZeroDiagnostics(t, tt, "S6b-search-nav")
}

// TestReactiveBudgetsThemeSwitchAndHover guards S4 (in-place Light/Dark theme
// switches on Settings, Queue, and Tray Panel) and S5 (pointer hover sweeps on
// Ghost button, More icon button, and Album track rows).
func TestReactiveBudgetsThemeSwitchAndHover(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	a.PageMotion = true
	run(func() bool { return a.Store.Loaded })

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetDark(true)
	tt.SetReduceMotion(true)
	settleTester(tt)

	checkTheme := func(c *ui.Context, wantDark bool) {
		t.Helper()
		if got := c.Theme().Dark; got != wantDark {
			t.Errorf("window theme dark=%t, want %t", got, wantDark)
		}
	}

	// S4a: Settings Dark -> Light (scroll survival + Made/Shaped/Restyled).
	a.GoSettings("quality")
	run(func() bool { return !a.Store.Server.Read.IsZero() && a.Store.Config.Values != nil })
	settleTester(tt)
	st := a.scrollState("settings")
	checkTheme(a.uiCtx(), true)
	st.ScrollTo(0, 400)
	tt.Frame()
	before := tt.Stats()
	a.Theme = "light"
	a.Sync()
	tt.SetDark(false)
	settleTester(tt)
	s4a := statsDelta(before, tt.Stats())
	checkTheme(a.uiCtx(), false)
	t.Logf("S4a Settings Dark->Light: Made=%d Bindings=%d Restyled=%d Shaped=%d Painted=%d scrollY=%.1f",
		s4a.Made, s4a.Bindings, s4a.Restyled, s4a.Shaped, s4a.Painted, st.Y())
	if s4a.Made > budgetS4aMade || s4a.Shaped > budgetS4aShaped || s4a.Restyled > budgetS4aRestyled {
		t.Errorf("S4a Settings Dark->Light over budget: Made=%d/%d Shaped=%d/%d Restyled=%d/%d",
			s4a.Made, budgetS4aMade, s4a.Shaped, budgetS4aShaped, s4a.Restyled, budgetS4aRestyled)
	}
	if st.Y() < 399 || st.Y() > 401 {
		t.Errorf("S4a Settings scroll Y lost across theme switch: got %.1f want 400", st.Y())
	}
	assertZeroDiagnostics(t, tt, "S4a-settings-theme")

	// S4b: Queue Light -> Dark.
	a.Go(ScreenQueue)
	settleTester(tt)
	before = tt.Stats()
	a.Theme = "dark"
	a.Sync()
	tt.SetDark(true)
	settleTester(tt)
	s4b := statsDelta(before, tt.Stats())
	checkTheme(a.uiCtx(), true)
	t.Logf("S4b Queue Light->Dark: Made=%d Bindings=%d Restyled=%d Shaped=%d Painted=%d",
		s4b.Made, s4b.Bindings, s4b.Restyled, s4b.Shaped, s4b.Painted)
	if s4b.Made > budgetS4bMade || s4b.Shaped > budgetS4bShaped || s4b.Restyled > budgetS4bRestyled {
		t.Errorf("S4b Queue Light->Dark over budget: Made=%d/%d Shaped=%d/%d Restyled=%d/%d",
			s4b.Made, budgetS4bMade, s4b.Shaped, budgetS4bShaped, s4b.Restyled, budgetS4bRestyled)
	}
	assertZeroDiagnostics(t, tt, "S4b-queue-theme")

	// S4c: Tray Panel Dark -> Light.
	var panelCtx *ui.Context
	ptt := ui.NewTester(func() {
		panelCtx = ui.Current()
		a.Panel()
	}, PanelWidth, 460)
	t.Cleanup(ptt.Close)
	ptt.SetReduceMotion(true)
	settleTester(ptt)
	checkTheme(panelCtx, true)
	before = ptt.Stats()
	a.Theme = "light"
	a.Sync()
	ptt.SetDark(false)
	settleTester(ptt)
	s4c := statsDelta(before, ptt.Stats())
	checkTheme(panelCtx, false)
	t.Logf("S4c Panel Dark->Light: Made=%d Bindings=%d Restyled=%d Shaped=%d Painted=%d",
		s4c.Made, s4c.Bindings, s4c.Restyled, s4c.Shaped, s4c.Painted)
	if s4c.Made > budgetS4cMade || s4c.Shaped > budgetS4cShaped || s4c.Restyled > budgetS4cRestyled {
		t.Errorf("S4c Panel Dark->Light over budget: Made=%d/%d Shaped=%d/%d Restyled=%d/%d",
			s4c.Made, budgetS4cMade, s4c.Shaped, budgetS4cShaped, s4c.Restyled, budgetS4cRestyled)
	}
	assertZeroDiagnostics(t, ptt, "S4c-panel-theme")

	// Restore Dark for hover checks.
	a.Theme = "dark"
	a.Sync()
	tt.SetDark(true)
	settleTester(tt)

	// Cap the work only after confirming the target responded to the
	// pointer. A track row changes its background without changing cursor.
	hover := func(name string, r ui.Rect, button bool) ui.Stats {
		t.Helper()
		if r.W <= 0 || r.H <= 0 {
			t.Fatalf("%s has no hover target: %v", name, r)
		}
		away := ui.Point{X: 4, Y: 4}
		tt.MoveTo(away)
		tt.Frame()
		region := image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H))
		rest := captureForPixelCheck(t, tt, region)
		start := tt.Stats()
		tt.MoveTo(r.Center())
		tt.Frame()
		over := tt.Stats()
		if over.Painted == start.Painted || (button && tt.Cursor() != style.CursorPointer) {
			t.Errorf("%s did not respond to pointer entry", name)
		}
		hot := captureForPixelCheck(t, tt, region)
		tt.MoveTo(away)
		tt.Frame()
		end := tt.Stats()
		if end.Painted == over.Painted || (button && tt.Cursor() == style.CursorPointer) {
			t.Errorf("%s did not respond to pointer exit", name)
		}
		t.Run(name+"-pixels", func(t *testing.T) {
			skipHeadlessPixelProbe(t)
			if regionDiffPixels(t, rest, hot, r) == 0 || regionDiffPixels(t, hot, testRegion(t, tt, region), r) == 0 {
				t.Errorf("%s has no visible hover transition", name)
			}
		})
		return statsDelta(start, end)
	}

	// S5b: Queue row "more" icon button hover in+out.
	a.Go(ScreenQueue)
	settleTester(tt)
	moreRect, ok := tt.Find(a.moreActionsLabel())
	if !ok {
		t.Fatalf("Queue more button %q not found", a.moreActionsLabel())
	}
	s5More := hover("More", moreRect, true)
	t.Logf("S5b Queue more btn hover in/out: Made=%d Bindings=%d Restyled=%d Painted=%d",
		s5More.Made, s5More.Bindings, s5More.Restyled, s5More.Painted)
	if s5More.Made != 0 || s5More.Bindings > budgetS5MoreBindings {
		t.Errorf("S5b Queue more btn hover over budget: Made=%d Bindings=%d/%d",
			s5More.Made, s5More.Bindings, budgetS5MoreBindings)
	}

	// Open a catalog album (with sidebar hidden so titleBar Back ghost button
	// is uniquely matched by locales.NavQueue()).
	a.Settings.HideSidebar = true
	a.Sync()
	settleTester(tt)
	// Downloaded tracks suppress the hover background. Open the demo's
	// undownloaded album and use a title distinct from the album header.
	a.OpenAlbum(demoAlbum)
	run(func() bool { return a.Store.Search.Album.Status == store.SearchReady })
	settleTester(tt)

	// S5a: TitleBar ghost Back button hover in+out.
	backRect, ok := tt.Find(locales.NavQueue())
	if !ok {
		t.Fatalf("Album titleBar Back ghost button %q not found; texts=%v", locales.NavQueue(), tt.Texts())
	}
	s5Ghost := hover("Ghost", backRect, true)
	t.Logf("S5a Ghost Back btn hover in/out: Made=%d Bindings=%d Restyled=%d Painted=%d",
		s5Ghost.Made, s5Ghost.Bindings, s5Ghost.Restyled, s5Ghost.Painted)
	if s5Ghost.Made != 0 || s5Ghost.Bindings > budgetS5GhostBindings {
		t.Errorf("S5a Ghost Back btn hover over budget: Made=%d Bindings=%d/%d",
			s5Ghost.Made, s5Ghost.Bindings, budgetS5GhostBindings)
	}

	// S5c: Album catalog trackLine hover in+out.
	tracks := a.Store.Search.Album.Album.Tracks
	if len(tracks) < 2 || tracks[1].Name == demoAlbum.Name {
		t.Fatal("need a catalog track distinct from the album title")
	}
	trackRect, ok := tt.Find(tracks[1].Name)
	if !ok {
		t.Fatalf("Album track %q not found", tracks[1].Name)
	}
	s5Track := hover("Track", trackRect, false)
	t.Logf("S5c Album trackLine hover in/out: Made=%d Bindings=%d Restyled=%d Painted=%d",
		s5Track.Made, s5Track.Bindings, s5Track.Restyled, s5Track.Painted)
	if s5Track.Made != 0 || s5Track.Bindings > budgetS5TrackBindings {
		t.Errorf("S5c Album trackLine hover over budget: Made=%d Bindings=%d/%d",
			s5Track.Made, s5Track.Bindings, budgetS5TrackBindings)
	}
	assertZeroDiagnostics(t, tt, "S5-hover")
}

// TestHiddenWindowDefersStoreTicksUntilVisible verifies that when the main
// window is hidden (and the tray panel is closed), background SSE progress
// ticks wake zero UI bindings and flush cleanly in one batch on restore.
func TestHiddenWindowDefersStoreTicksUntilVisible(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	run(func() bool { return a.Store.Loaded })
	now := a.Store.Now()
	if now == nil {
		t.Fatal("demoApp has no running job")
	}
	a.Store.WantTracks(now)
	run(func() bool { return len(now.Items) > 0 })

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetReduceMotion(true)
	a.Go(ScreenQueue)
	settleTester(tt)

	a.SetWindowHidden(true)
	before := tt.Stats()
	eventSeq := int64(2_000_000)
	for range 10 {
		eventSeq++
		it := now.Items[0]
		it.Status = domain.ItemDownloading
		it.Progress.Download = min(1, it.Progress.Download+0.02)
		it.Progress.DownloadBytes += 65536
		raw, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		a.Store.ApplyEvent(now.ID, domain.Event{
			ID:      eventSeq,
			Type:    domain.EventItemProgress,
			ItemID:  it.ID,
			Payload: raw,
		})
		a.SyncStore()
	}
	hiddenDelta := statsDelta(before, tt.Stats())
	if hiddenDelta.Bindings != 0 {
		t.Errorf("hidden window woke %d bindings across 10 SSE ticks, want 0", hiddenDelta.Bindings)
	}

	// Restoring visibility flushes the deferred mask in one batch.
	beforeRestore := tt.Stats()
	a.SetWindowHidden(false)
	tt.Frame()
	restoreDelta := statsDelta(beforeRestore, tt.Stats())
	if restoreDelta.Bindings == 0 {
		t.Errorf("restoring window visibility did not flush deferred Store updates")
	}
	assertZeroDiagnostics(t, tt, "hidden-window-defer")
}

// TestForStoreSnapshotTypesAreStrictlyFlat guards all 7 bounded ui.ForStore
// snapshot structs against non-flat fields (time.Time, error, pointers, slices,
// maps, interfaces, chans, funcs) so MyGo's Store diffing stays O(1) by ==.
func TestForStoreSnapshotTypesAreStrictlyFlat(t *testing.T) {
	t.Parallel()
	var checkFlat func(path string, rt reflect.Type)
	timeType := reflect.TypeFor[time.Time]()
	checkFlat = func(path string, rt reflect.Type) {
		if rt == timeType {
			t.Errorf("%s has non-flat type time.Time (use int64 UnixNano)", path)
			return
		}
		switch rt.Kind() {
		case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
			reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128, reflect.String:
			return
		case reflect.Array:
			checkFlat(path+"[]", rt.Elem())
		case reflect.Struct:
			for i := range rt.NumField() {
				f := rt.Field(i)
				checkFlat(path+"."+f.Name, f.Type)
			}
		default:
			t.Errorf("%s has non-flat kind %s (%s)", path, rt.Kind(), rt)
		}
	}
	for _, sample := range []any{
		hookSnap{},
		accountSnap{},
		failedAddSnap{},
		omniLinkSnap{},
		panelMiniSnap{},
		wallJobSnap{},
	} {
		rt := reflect.TypeOf(sample)
		checkFlat(rt.Name(), rt)
	}
}

// TestTrackRowAdjacentNextLitBorderUpdatesUnderItemRev verifies that per-item
// entity signals still wake row i's bottom hairline border when adjacent row
// i+1 transitions into and out of the working (trackLit) state.
func TestTrackRowAdjacentNextLitBorderUpdatesUnderItemRev(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Store.ApplySnapshot(client.DownloadList{
		Downloads: []domain.Job{{
			ID:         "job-adj",
			Title:      "Station Mix",
			Type:       "station",
			Status:     domain.JobRunning,
			TotalItems: 2,
		}},
	})
	j := a.Store.Job("job-adj")
	j.Items = []domain.JobItem{
		{ID: "it-1", Index: 1, Title: "Track One", Status: domain.ItemCompleted, DurationMS: 180000},
		{ID: "it-2", Index: 2, Title: "Track Two", Status: domain.ItemQueued, DurationMS: 190000},
	}
	a.OpenJob("job-adj")

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetReduceMotion(true)
	settleTester(tt)

	// Transition track 2 from Queued -> Downloading (lit) via real SSE event.
	sendItem := func(seq int64, status domain.ItemStatus, dl float64) {
		it := j.Items[1]
		it.Status = status
		it.Progress.Download = dl
		raw, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		a.Store.ApplyEvent("job-adj", domain.Event{
			ID:      seq,
			Type:    domain.EventItemProgress,
			ItemID:  it.ID,
			Payload: raw,
		})
		a.SyncStore()
		tt.Frame()
	}

	// Capture Track One's row region before, while Track Two is lit, and after.
	r1, ok := tt.Find("Track One")
	if !ok {
		t.Fatal("Track One not found")
	}
	r2, ok := tt.Find("Track Two")
	if !ok {
		t.Fatal("Track Two not found")
	}
	// Sample the 1px hairline seam between Track One and Track Two.
	seamY := int((r1.Y+r1.H+r2.Y)/2) + 2
	sampleSeam := func() [][3]uint8 {
		img := testImage(t, tt)
		y0 := max(0, int(r1.Y+r1.H))
		y1 := min(img.Bounds().Max.Y-1, int(r2.Y))
		x := int(r1.X + 40)
		var out [][3]uint8
		for y := y0; y <= y1; y++ {
			o := img.PixOffset(x, y)
			out = append(out, [3]uint8{img.Pix[o], img.Pix[o+1], img.Pix[o+2]})
		}
		_ = seamY
		return out
	}
	seamIdle := sampleSeam()

	// Track 2 starts downloading -> Track 1's bottom border must hide (transparent).
	sendItem(100, domain.ItemDownloading, 0.25)
	seamLit := sampleSeam()
	if reflect.DeepEqual(seamIdle, seamLit) {
		t.Errorf("Track One's bottom border did not update when Track Two became lit under itemRev")
	}

	// Track 2 finishes -> Track 1's bottom border must restore to idle hairline.
	sendItem(101, domain.ItemCompleted, 1.0)
	seamDone := sampleSeam()
	if !reflect.DeepEqual(seamIdle, seamDone) {
		t.Errorf("Track One's bottom border did not restore after Track Two completed under itemRev")
	}
	assertZeroDiagnostics(t, tt, "adjacent-next-lit")
}

// BenchmarkSyncProgressTick observes per-tick reactive + frame latency on the
// Queue screen (observational only; not gated on AllocsPerRun).
func BenchmarkSyncProgressTick(b *testing.B) {
	ui.TakeTurn(b)
	backend, cli := testkit.Demo(b, time.Now)
	a, _ := newTestApp(remoteSettings())
	th := testkit.NewThread(b)
	storePost := func(fn func()) {
		th.Post(func() {
			fn()
			a.SyncStore()
		})
	}
	a.Store = store.New(storePost, nil)
	a.Store.SetAfter(testkit.Soon)
	a.Art = artwork.NewWith(th.Post, backend.Transport())
	a.Store.Connect(cli)
	b.Cleanup(a.Store.Close)
	th.Until(func() bool { return a.Store.Loaded })

	tt := ui.NewTester(a.View, 1280, 800)
	b.Cleanup(tt.Close)
	tt.SetReduceMotion(true)
	a.Go(ScreenQueue)
	settleTester(tt)

	now := a.Store.Now()
	if now == nil {
		b.Fatal("demoApp has no running job")
	}
	a.Store.WantTracks(now)
	th.Until(func() bool { return len(now.Items) > 0 })
	seq := int64(3_000_000)
	b.ResetTimer()
	for i := range b.N {
		seq++
		it := now.Items[0]
		it.Status = domain.ItemDownloading
		it.Progress.Download = float64(i%100) / 100
		it.Progress.DownloadBytes += 4096
		raw, _ := json.Marshal(it)
		a.Store.ApplyEvent(now.ID, domain.Event{
			ID:      seq,
			Type:    domain.EventItemProgress,
			ItemID:  it.ID,
			Payload: raw,
		})
		a.SyncStore()
		tt.Frame()
	}
}
