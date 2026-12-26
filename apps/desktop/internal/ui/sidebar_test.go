package ui

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/themes"
)

func TestBrowserDemoSidebarKeepsAppSettings(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	a, _ := newTestApp(s)
	a.BrowserDemo = &BrowserDemo{
		Label: "main ca6351cc · Wisp", Current: "build",
		Versions: []BrowserDemoVersion{{ID: "build", Label: "main ca6351cc"}},
		Welcome:  func() {}, Clear: func() {},
	}
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	card, ok := tt.Find(locales.SidebarDemoMode())
	if !ok || !tt.HasText(a.BrowserDemo.Label) || tt.HasText(locales.SidebarThisComputer()) {
		t.Fatalf("unexpected demo footer: %q", tt.Texts())
	}
	a.Store.Conn.Phase = client.Offline
	a.SyncStore()
	tt.Frame()
	if after, ok := tt.Find(locales.SidebarDemoMode()); !ok || after != card {
		t.Fatalf("connection change moved demo card: %v -> %v", card, after)
	}
	if err := tt.Click(locales.SidebarDemoMode()); err != nil {
		t.Fatal(err)
	}
	if a.Screen != ScreenSettings || a.set.Page != "connection" {
		t.Fatalf("demo click: screen=%v page=%s", a.Screen, a.set.Page)
	}
}

func TestBrowserDemoSidebarUpdatePromptOpensSettingsAndInstalls(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	a, _ := newTestApp(s)
	var avail *BrowserDemoUpdate
	installed := false
	a.BrowserDemo = &BrowserDemo{
		Label: "正式版 · v2.6.5", Current: "channel:stable",
		Versions:        []BrowserDemoVersion{{ID: "channel:stable", Label: "正式版 · v2.6.5"}},
		AvailableUpdate: func() *BrowserDemoUpdate { return avail },
		InstallUpdate:   func() bool { installed = true; return true },
		Welcome:         func() {}, Clear: func() {},
	}
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	if tt.HasText(locales.SidebarUpdateAvailable()) {
		t.Fatalf("update card shown before update exists: %q", tt.Texts())
	}

	avail = &BrowserDemoUpdate{ID: "new-id", Version: "v2.6.6", Label: "v2.6.6 · 22.57 MB"}
	a.SyncUpdater()
	tt.Frame()
	if !tt.HasText(locales.SidebarUpdateAvailable()) || !tt.HasText("v2.6.6") {
		t.Fatalf("missing demo sidebar update prompt: %q", tt.Texts())
	}
	if err := tt.Click(locales.SidebarUpdateAvailable()); err != nil {
		t.Fatal(err)
	}
	if a.Screen != ScreenSettings || a.set.Page != "connection" {
		t.Fatalf("update prompt click: screen=%v page=%s", a.Screen, a.set.Page)
	}
	tt.Frame()
	if err := tt.Click(locales.UpdatesInstall()); err != nil {
		t.Fatal(err)
	}
	if !installed {
		t.Fatal("expected InstallUpdate callback to run")
	}
}

func TestBrowserSelfHostedBrandingAndFirstRunSetup(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	a, _ := newTestApp(s)
	setupDone := false
	picked := false
	a.MarkBrowserSetupDone = func() { setupDone = true }
	a.BrowserDemo = &BrowserDemo{
		SelfHosted: true,
		Label:      "Stable · v2.6.5",
		Current:    "channel:stable",
		Versions:   []BrowserDemoVersion{{ID: "channel:stable", Label: "Stable · v2.6.5"}},
		Welcome:    func() {},
		Clear:      func() {},
		Apply:      func(string, string) bool { return true },
	}
	a.BrowserFiles = &BrowserFiles{
		Watch: func(func(BrowserFileStatus)) (BrowserFileStatus, func()) {
			return BrowserFileStatus{Supported: true}, func() {}
		},
		Pick: func(done func(error)) {
			picked = true
			if done != nil {
				done(nil)
			}
		},
	}

	// 1) Self-hosted first-run setup shows Apple ID sign-in and browser downloads folder, without remote AMDL server switch.
	a.OpenFirstSetup()
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	if !tt.HasText(locales.SetupDownloads()) || !tt.HasText(locales.BrowserFilesChoose()) {
		t.Fatalf("expected browser downloads folder picker in setup: %q", tt.Texts())
	}
	if tt.HasText(locales.SetupUseRemoteLink()) {
		t.Fatalf("self-hosted browser setup should hide remote AMDL server link: %q", tt.Texts())
	}
	if err := tt.Click(locales.BrowserFilesChoose()); err != nil {
		t.Fatal(err)
	}
	if !picked {
		t.Fatal("expected BrowserFiles.Pick to run from setup folder card")
	}
	if err := tt.Click(locales.SetupFinishLater()); err != nil {
		t.Fatal(err)
	}
	if !setupDone || a.Screen != ScreenHome {
		t.Fatalf("after Finish later: setupDone=%v screen=%v", setupDone, a.Screen)
	}

	// 2) Sidebar and Settings show production Web App labels instead of Demo Mode.
	tt.Frame()
	if !tt.HasText(locales.SidebarWebApp()) || tt.HasText(locales.SidebarDemoMode()) {
		t.Fatalf("expected Web app sidebar label without Demo mode: %q", tt.Texts())
	}
	if err := tt.Click(locales.SidebarWebApp()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.WebAppLauncher()) || !tt.HasText(locales.WebAppClear()) {
		t.Fatalf("expected self-hosted Web App settings copy: %q", tt.Texts())
	}
	if tt.HasText(locales.DemoWispHelp()) || tt.HasText(locales.WebAppWispHelp()) || tt.HasText(locales.SidebarDemoMode()) {
		t.Fatalf("unexpected demo or wisp help copy in self-hosted settings: %q", tt.Texts())
	}
}

func TestBrowserPresetWrapperFirstSetupAvoidsLoginFlashAndOffersSignIn(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	a, _ := newTestApp(s)
	setupDone := false
	a.MarkBrowserSetupDone = func() { setupDone = true }
	a.BrowserDemo = &BrowserDemo{
		SelfHosted:    false,
		HasWrapperURL: true,
		Label:         "Stable · v2.6.5",
		Current:       "channel:stable",
		Versions:      []BrowserDemoVersion{{ID: "channel:stable", Label: "Stable · v2.6.5"}},
		Welcome:       func() {},
		Clear:         func() {},
	}
	a.BrowserFiles = &BrowserFiles{
		Watch: func(func(BrowserFileStatus)) (BrowserFileStatus, func()) {
			return BrowserFileStatus{Supported: true}, func() {}
		},
	}

	// 1) Before backend reports wrapper readiness, preset wrapperUrl shows checking card (no Apple ID form flash).
	a.OpenFirstSetup()
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	if tt.HasText(locales.ActionLogIn()) {
		t.Fatalf("preset wrapper setup should not flash login form while checking: %q", tt.Texts())
	}

	// 2) Once remote wrapper reports ready, shows Ready summary + big Open AMDL button + quiet own Apple ID link.
	a.Store.Server.Wrapper = &client.WrapperStatus{
		Ready: true, LoggedIn: true, LoginSupported: true, Regions: []string{"us", "jp"},
		Remote: &client.RemoteWrapperStatus{
			Configured: true, Active: true, Address: "https://wrapper-demo.amdl.dev",
			Ready: true, Regions: []string{"us", "jp"},
		},
	}
	a.Sync()
	tt.Frame()
	if !tt.HasText(locales.ActionOpenAMDL()) || !tt.HasText(locales.SetupSignInOwnAppleIDLink()) {
		t.Fatalf("expected Open AMDL CTA and own Apple ID link: %q", tt.Texts())
	}

	// 3) Clicking own Apple ID link reveals Apple ID sign-in form; Finish later still completes setup.
	if err := tt.Click(locales.SetupSignInOwnAppleIDLink()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.ActionLogIn()) {
		t.Fatalf("expected Apple ID sign-in form after clicking own Apple ID link: %q", tt.Texts())
	}
	if err := tt.Click(locales.SetupFinishLater()); err != nil {
		t.Fatal(err)
	}
	if !setupDone || a.Screen != ScreenHome {
		t.Fatalf("expected Finish later to mark setup done and enter Home: setupDone=%v screen=%v", setupDone, a.Screen)
	}
}

func TestBrowserDemoSettingsDatabaseSelectorAppliesChoice(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	a, _ := newTestApp(s)
	var appliedID, appliedWisp, appliedDB string
	a.BrowserDemo = &BrowserDemo{
		Label:    "main · 4d07101c",
		Current:  "channel:main",
		Database: "amdl-demo-shared",
		Versions: []BrowserDemoVersion{
			{ID: "channel:stable", Label: "Stable · v2.6.7"},
			{ID: "channel:main", Label: "main · 4d07101c"},
		},
		Databases: []BrowserDemoVersion{
			{ID: "amdl-demo-shared", Label: "Default database · v17"},
			{ID: "amdl-demo-v15", Label: "Schema v15"},
			{ID: "__new__", Label: "New blank database"},
		},
		ApplyDatabase: func(id, wisp, db string) bool {
			appliedID, appliedWisp, appliedDB = id, wisp, db
			return true
		},
		Welcome: func() {},
		Clear:   func() {},
	}
	a.GoSettings("connection")
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()

	if !tt.HasText(locales.DemoDatabase()) || !tt.HasText("Default database · v17") {
		t.Fatalf("expected local database row in demo settings: %q", tt.Texts())
	}
	a.set.DemoDatabase.Set("__new__")
	tt.Frame()
	if err := tt.Click(locales.DemoApply()); err != nil {
		t.Fatal(err)
	}
	if appliedID != "channel:main" || appliedWisp != "" || appliedDB != "__new__" {
		t.Fatalf("ApplyDatabase(%q, %q, %q), want channel:main / '' / __new__", appliedID, appliedWisp, appliedDB)
	}
}

func TestSidebarBatchKeepsCompletedAlbumsUntilIdle(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen, a.Tab = ScreenSettings, int(store.TabFailed)
	tt := ui.NewTester(a.View, 1280, 800)
	first := domain.Job{ID: "a", Type: "album", Status: domain.JobRunning, TotalItems: 2, CompletedItems: 1}
	next := domain.Job{ID: "b", Type: "album", Status: domain.JobQueued}
	show := func(counts domain.JobStatusCounts, jobs ...domain.Job) {
		a.Store.ApplySnapshot(client.DownloadList{Downloads: jobs, StatusCounts: counts})
		a.SyncStore()
		tt.Frame()
		tt.Advance(sidebarSlide + 100*time.Millisecond)
		tt.Frame()
	}
	show(domain.JobStatusCounts{Running: 1, Queued: 1, Total: 2}, first, next)
	before, ok := tt.Find("25%")
	if !ok || before.X >= sidebarWidth {
		t.Fatal("unresolved queued album did not contribute its share of the sidebar total")
	}
	first.Status, first.CompletedItems = domain.JobCompleted, 2
	next.Status, next.TotalItems, next.CompletedItems = domain.JobRunning, 10, 2
	show(domain.JobStatusCounts{Running: 1, Completed: 1, Total: 2}, first, next)
	if after, ok := tt.Find("60%"); !ok || after.Y != before.Y {
		t.Fatalf("batch changed position or dropped the completed album: %v -> %v", before, after)
	}
	if err := tt.Click("Downloading now"); err != nil {
		t.Fatal(err)
	}
	if a.Screen != ScreenQueue || a.Tab != int(store.TabActive) {
		t.Fatalf("batch opened screen %v tab %d", a.Screen, a.Tab)
	}
	show(domain.JobStatusCounts{})
	tt.Advance(time.Second)
	if tt.HasText("Downloading now") || tt.HasText("60%") {
		t.Fatal("previous batch survived an idle queue")
	}
	single := domain.Job{ID: "c", Type: "album", Status: domain.JobRunning, TotalItems: 3}
	show(domain.JobStatusCounts{Running: 1, Total: 1}, single)
	if err := tt.Click("Downloading now"); err != nil || a.Store.DetailID != single.ID {
		t.Fatalf("fresh single should open its own detail: %q, %v", a.Store.DetailID, err)
	}
}

// A download that starts running on one frame and fails before the next
// (such as an immediate path_taken refusal on retry) must not clear nowShown
// on its opening frame while shown < 0.01 and then crash dereferencing nil on
// the next frame when the opening animation advances above 0.01 before closing.
func TestNowSlotSurvivesImmediateFailureAfterStart(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenQueue
	a.PageMotion = true
	tt := ui.NewTester(a.View, 1280, 800)
	now := time.Now()

	for i := range 3 {
		id := "fast-fail-" + string(rune('a'+i))
		created := now.Add(time.Duration(i) * time.Second)
		started := created
		finished := created.Add(5 * time.Millisecond)

		// Frame 1: job is running, starting nowSlot's 0 -> 1 animation (shown == 0).
		a.Store.ApplySnapshot(client.DownloadList{
			StatusCounts: domain.JobStatusCounts{Running: 1, Total: 1},
			Downloads: []domain.Job{{
				ID: id, Type: "album", Status: domain.JobRunning, Title: "Single",
				TotalItems: 1, CreatedAt: created, StartedAt: &started,
			}},
		})
		if i == 0 {
			a.OpenJob(id)
		} else {
			a.Store.OpenDetail(id)
		}
		a.Sync()
		tt.Frame()
		if a.nowShown == nil || a.nowShown.ID != id {
			t.Fatalf("iteration %d: opening frame cleared nowShown = %v, want %q", i, a.nowShown, id)
		}

		// Frame 2 (one refresh later): job has already failed (Store.Now() == nil),
		// while the animation advances above 0.01 before easing back to 0.
		a.Store.ApplySnapshot(client.DownloadList{
			StatusCounts: domain.JobStatusCounts{Failed: 1, Total: 1},
			Downloads: []domain.Job{{
				ID: id, Type: "album", Status: domain.JobFailed, Title: "Single",
				TotalItems: 1, FailedItems: 1, Error: "path_taken: collision",
				CreatedAt: created, StartedAt: &started, FinishedAt: &finished,
			}},
		})
		a.Sync()
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		if _, ok := tt.Find("Downloading now"); !ok {
			t.Fatalf("iteration %d: closing frame did not render nowCard", i)
		}
		// Let the last cycle settle completely; earlier cycles intentionally
		// re-trigger while still closing to exercise mid-close retries too.
		if i == 2 {
			tt.Advance(sidebarSlide + 50*time.Millisecond)
			tt.Frame()
			if a.nowShown != nil {
				t.Errorf("nowShown = %+v after slot finished closing, want nil", a.nowShown)
			}
			if _, ok := tt.Find("Downloading now"); ok {
				t.Errorf("nowCard stayed visible after slot finished closing")
			}
		}
	}
}

// If nowShown is somehow nil while the slot animation is non-zero, nowSlot
// collapses without panicking.
func TestNowSlotHandlesNilNowShownDefensively(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenQueue
	tt := ui.NewTester(a.View, 1280, 800)
	now := time.Now()
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Running: 1, Total: 1},
		Downloads:    []domain.Job{{ID: "r", Type: "album", Status: domain.JobRunning, Title: "Running Album", TotalItems: 1, CreatedAt: now, StartedAt: &now}},
	})
	a.Sync()
	tt.Frame()
	tt.Advance(sidebarSlide)
	tt.Frame()
	if _, ok := tt.Find("Downloading now"); !ok {
		t.Fatalf("nowCard did not open")
	}

	// Simulate an unexpected nil nowShown while the slot is open and idle.
	a.Store.ApplySnapshot(client.DownloadList{})
	a.nowShown = nil
	a.Sync()
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("Downloading now"); ok {
		t.Errorf("nowCard rendered with nil nowShown")
	}
}

// The Queue item counts what is under way, as the console's badge does: a
// failed run left behind by a deleted record, or finished runs, are not
// rows the queue shows, so they put no count beside it.
func TestTheQueueItemCountsOnlyWhatIsUnderWay(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenSettings
	tt := ui.NewTester(a.View, 1280, 800)
	now := time.Now()
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Completed: 40, Failed: 3, Total: 43},
		Downloads:    []domain.Job{{ID: "f", Type: "album", Status: domain.JobFailed, Title: "Gone Album", CreatedAt: now}},
	})
	a.Sync()
	tt.Frame()
	queue, ok := tt.Find("Queue")
	if !ok {
		t.Fatalf("no Queue item in %q", tt.Texts())
	}
	for _, n := range []string{"43", "3", "40"} {
		if r, ok := tt.Find(n); ok && r.Y < queue.Y+queue.H && r.Y+r.H > queue.Y {
			t.Errorf("the Queue item reads %q with nothing under way", n)
		}
	}
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Queued: 2, Running: 1, Completed: 40, Failed: 3, Total: 46},
	})
	a.Sync()
	tt.Frame()
	if r, ok := tt.Find("3"); !ok || r.Y >= queue.Y+queue.H || r.Y+r.H <= queue.Y {
		t.Errorf("the Queue item does not read 3 with three runs under way: %q", tt.Texts())
	}
}

// The Library shows the Apple Music library amdl copies, so its item is there
// only while an account has that copy on, and the screen gives way to Home
// when the last one is switched off.
func TestTheLibraryItemFollowsTheAppleLibrarySwitch(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	tt := ui.NewTester(a.View, 1280, 800)
	library := func() bool {
		for _, s := range tt.Texts() {
			if s == "Library" {
				return true
			}
		}
		return false
	}
	a.Store.Server.Accounts = []client.Account{{ID: "a1", Region: "cn", Default: true, Enabled: true}, {ID: "a2", Region: "jp", Enabled: true}}
	a.Sync()
	tt.Frame()
	if library() {
		t.Error("a Library item with no account's Apple library on")
	}
	a.Store.Server.Accounts[1].AppleLibrary = true
	a.Sync()
	tt.Frame()
	if !library() {
		t.Fatal("no Library item with an account's Apple library on")
	}
	a.Go(ScreenLibrary)
	tt.Frame()
	a.Store.Server.Accounts[1].AppleLibrary = false
	a.Sync()
	tt.Frame()
	tt.Frame()
	if a.Screen != ScreenHome || library() {
		t.Errorf("screen %v, Library item %v after the last Apple library went off", a.Screen, library())
	}
}

// The window reads the accounts itself: the Library item is there from the
// start for an account with the Apple library on, without a visit to
// Settings; idle live time sends zero extra account polls, and a switch another
// client makes shows immediately on state_invalidated(accounts), taking the
// Library screen away with the item.
func TestTheLibraryItemFollowsTheAccountsWithoutVisitingSettings(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	var mu sync.Mutex
	reads := 0
	list := client.AccountList{Accounts: []client.Account{{ID: "a1", Region: "jp", Default: true, Enabled: true, AppleLibrary: true, State: client.AccountActive}}}
	a, run := demoOver(t, map[string]http.HandlerFunc{"GET /api/v1/accounts": func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		reads++
		testkit.Reply(w, http.StatusOK, list)
	}})
	now := time.Now()
	a.Store.SetClock(func() time.Time { return now })
	tt := ui.NewTester(a.View, 1280, 800)
	until := func(cond func() bool) {
		t.Helper()
		run(func() bool { tt.Frame(); return cond() })
	}
	until(func() bool { return a.Store.Conn.Phase == client.Live && tt.HasText("Library") })
	if !a.Store.Server.Read.IsZero() {
		t.Fatal("the server's state was read: the item must not depend on it")
	}
	a.Go(ScreenLibrary)

	// Idle time while SSE is live must not poll GET /api/v1/accounts.
	mu.Lock()
	readsBeforeIdle := reads
	mu.Unlock()
	now = now.Add(3 * store.ServerEvery)
	tt.Advance(3 * store.ServerEvery)
	mu.Lock()
	readsAfterIdle := reads
	mu.Unlock()
	if readsAfterIdle != readsBeforeIdle {
		t.Fatalf("idle live sidebar polled accounts %d extra times over 3*ServerEvery, want 0", readsAfterIdle-readsBeforeIdle)
	}

	// Another client switches the Apple library off and pushes state_invalidated.
	mu.Lock()
	list.Accounts[0].AppleLibrary = false
	mu.Unlock()
	a.Store.ApplyMessage(domain.DownloadFeedMessage{
		Type:         "state_invalidated",
		Invalidation: &domain.StateInvalidation{Domain: domain.StateAccounts, Rev: 1},
	})
	a.SyncStore()
	until(func() bool { return a.Screen != ScreenLibrary && !tt.HasText("Library") })
}

// Regression test: under Album Glass wallpaper, ticking an active downloading
// StageBar/AlbumBar in the sidebar must not allocate or redraw a full-sidebar
// offscreen FBO (Layers == 0).
func TestAlbumGlassSidebarStageBarAvoidsFullSidebarFBO(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, act := newTestApp(prefs)
	a.Act = applyingActions{fakeActions: act, app: a}
	a.Theme = "dark"
	a.NoMotion = false
	a.PageMotion = true
	a.Store.Conn.Phase = client.Live
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Running: 1, Total: 1},
		Downloads: []domain.Job{{
			ID: "j-resolve", Type: "album", Status: domain.JobRunning,
			Title: "Meisekiha", ArtistName: "MyGO!!!!!",
			TotalItems: 0, CompletedItems: 0, CreatedAt: time.Date(2026, 11, 7, 18, 28, 0, 0, time.UTC),
		}},
	})
	a.Store.Loaded = true
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetScale(1)
	tt.SetDark(true)
	a.Go(ScreenHome)
	for range 8 {
		tt.Advance(20 * time.Millisecond)
	}
	// Unfocus the Home omnibox so only the sidebar resolving StageBar ticks.
	tt.ClickAt(ui.Point{X: 300, Y: 100})
	for range 20 {
		tt.Advance(20 * time.Millisecond)
	}

	before := tt.Stats()
	for range 10 {
		tt.Advance(35 * time.Millisecond)
	}
	after := tt.Stats()
	if painted := after.Painted - before.Painted; painted == 0 {
		t.Fatal("expected live sidebar StageBar to tick and repaint during 350ms")
	}
	if layers := after.Layers - before.Layers; layers != 0 {
		t.Fatalf("expected 0 offscreen FBO layers when sidebar StageBar ticks under Album Glass, got Layers=%d (Painted=%d)",
			layers, after.Painted-before.Painted)
	}
}
