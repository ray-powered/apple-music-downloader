package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/setup"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func TestSidebarRoutingSignedOutAndDisabledAccountConsistency(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("signed-in sidebar card exposes host/status and routes to connection", func(t *testing.T) {
		prefs := mode.DefaultSettings()
		prefs.Mode = mode.Remote
		prefs.RemoteURL = "http://127.0.0.1:18570"
		a, _ := newTestApp(prefs)
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = time.Now()
		a.Store.Server.Health = &client.Health{Status: "ok"}
		a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true}
		a.Store.Server.Accounts = []client.Account{{ID: "a1", Name: "user@test", Region: "jp", Enabled: true, State: client.AccountActive}}

		tt := stillTester(a.View, 1280, 840)
		defer tt.Close()
		tt.Frame()

		node, ok := tt.AccessByRole(ui.RoleButton, locales.SidebarConnectionSettings())
		if !ok {
			t.Fatal("missing sidebar connection button")
		}
		if node.Value == "" || node.Value != "127.0.0.1:18570 · "+locales.SidebarLive() {
			t.Fatalf("sidebar connection value = %q, want host · Live", node.Value)
		}
		if err := tt.Click(locales.SidebarConnectionSettings()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.Screen != ScreenSettings || a.set.Page != "connection" {
			t.Fatalf("sidebar click routed to screen=%v page=%q, want Settings/connection", a.Screen, a.set.Page)
		}
	})

	t.Run("signed-out sidebar warns and routes to account, health card routes to account, empty queue offers Sign in", func(t *testing.T) {
		a, _ := queueRegApp(t, nil)
		a.Settings.Mode = mode.Standalone
		a.Settings.HideSidebar = false
		a.Screen = ScreenQueue
		a.Store.Loaded = true
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = time.Now()
		a.Store.Server.Health = &client.Health{Status: "ok"}
		a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: false, LoginSupported: true}
		a.Store.Server.Accounts = []client.Account{}
		a.Sync()

		tt := stillTester(a.View, 1280, 840)
		defer tt.Close()
		tt.Frame()

		// Empty queue shows Sign in CTA rather than kicking user to failing download screen.
		if _, ok := tt.Find(locales.PlayerVideoPreviewSignIn()); !ok {
			t.Fatalf("signed-out empty queue missing Sign in CTA; texts=%v", tt.Texts())
		}
		// Sidebar warns Signed out (not green Live) and clicking routes to Account.
		node, ok := tt.AccessByRole(ui.RoleButton, locales.SidebarConnectionSettings())
		if !ok || node.Value != locales.SidebarThisComputer()+" · "+locales.StatusSignedOut() {
			t.Fatalf("signed-out sidebar value = %q (ok=%v), want Signed out", node.Value, ok)
		}
		if err := tt.Click(locales.SidebarConnectionSettings()); err != nil {
			t.Fatal(err)
		}
		tt.Advance(200 * time.Millisecond)
		if a.Screen != ScreenSettings || a.set.Page != "account" {
			t.Fatalf("signed-out sidebar click routed to screen=%v page=%q, want Settings/account", a.Screen, a.set.Page)
		}
		if !healthRoutesToAccount(&a.Store.Server) {
			t.Fatal("healthCard should route to account when signed out")
		}
	})

	t.Run("all-disabled local accounts show Disabled headline and Enable account notice", func(t *testing.T) {
		a, _ := queueRegApp(t, nil)
		a.Settings.Mode = mode.Standalone
		a.Settings.HideSidebar = false
		a.Screen = ScreenSettings
		a.Store.Conn.Phase = client.Live
		a.Store.Config.Values = map[string]any{}
		a.Store.Server.Read = time.Now()
		a.Store.Server.Health = &client.Health{Status: "ok"}
		a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true}
		a.Store.Server.Accounts = []client.Account{{ID: "a1", Name: "user@test", Region: "jp", Enabled: false, State: client.AccountActive}}
		a.Sync()

		tt := stillTester(a.View, 1280, 840)
		defer tt.Close()
		tt.Frame()

		if a.localAccountState() != localAccountAllDisabled {
			t.Fatalf("localAccountState = %v, want localAccountAllDisabled", a.localAccountState())
		}
		if !tt.HasText(locales.AccountStatusDisabled()) {
			t.Fatalf("status account card should show Disabled headline when all local accounts disabled; texts=%v", tt.Texts())
		}
		if !tt.HasText(locales.StatusAllAccountsDisabled()) {
			t.Fatalf("status page missing all-accounts-disabled explanation; texts=%v", tt.Texts())
		}
		a.GoSettings("library_sync")
		tt.Frame()
		if !tt.HasText(locales.SettingsAllLocalAccountsDisabled()) || !tt.HasText(locales.ActionManageAccounts()) {
			t.Fatalf("library_sync should show disabled-account notice + Enable account; texts=%v", tt.Texts())
		}
	})
}

func TestStatusBoard502ShowsLoadFailedWithRefreshAndSyncShowsLibrarySynced(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("502 outage shows load failed instead of unsupported and offers Refresh", func(t *testing.T) {
		prefs := mode.DefaultSettings()
		prefs.Mode = mode.Remote
		a, _ := newTestApp(prefs)
		a.Screen = ScreenSettings
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = time.Now()
		a.Store.Server.HealthErr = locales.ErrServerUnreachable()
		a.Store.Server.StatsErr = locales.ErrServerUnreachable()
		a.Store.Server.SyncErr = locales.ErrServerUnreachable()
		a.Store.Server.HooksErr = locales.ErrServerUnreachable()
		a.Store.Server.FailedDomains = store.DomainHealth | store.DomainStats | store.DomainLibrarySync | store.DomainHooks

		tt := stillTester(a.View, 1280, 840)
		defer tt.Close()
		tt.Frame()

		if tt.HasText(locales.StatusNoStats()) || tt.HasText(locales.StatusNoLibrarySync()) || tt.HasText(locales.StatusNoHooks()) {
			t.Fatalf("502 outage falsely claimed unsupported features; texts=%v", tt.Texts())
		}
		if !tt.HasText(locales.StatusLoadFailed()) {
			t.Fatalf("502 outage missing Couldn't load text; texts=%v", tt.Texts())
		}
		if _, ok := tt.Find(locales.ActionRefresh()); !ok {
			t.Fatalf("502 outage missing Refresh button; texts=%v", tt.Texts())
		}
	})

	t.Run("sync card distinguishes Apple Library sync from auto-download off", func(t *testing.T) {
		prefs := mode.DefaultSettings()
		prefs.Mode = mode.Standalone
		a, _ := newTestApp(prefs)
		a.Screen = ScreenSettings
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = time.Now()
		a.Store.Server.Health = &client.Health{Status: "ok"}
		a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true}
		a.Store.Server.Accounts = []client.Account{{ID: "a1", Enabled: true, AppleLibrary: true, State: client.AccountActive}}
		a.Store.Server.Sync = &client.LibrarySync{Enabled: false}

		tt := stillTester(a.View, 1280, 840)
		defer tt.Close()
		tt.Frame()

		if !tt.HasText(locales.StatusLibrarySynced()) || !tt.HasText(locales.StatusLibrarySyncAutoOff()) {
			t.Fatalf("sync card should reflect Apple Library sync on with auto-download off; texts=%v", tt.Texts())
		}
	})
}

func TestSearchFailureTitleDistinguishes429And502FromAppleMusic(t *testing.T) {
	t.Parallel()
	if got := searchFailureTitle(store.ErrKindRateLimit); got != locales.SearchRateLimited() {
		t.Fatalf("rate limit title = %q, want %q", got, locales.SearchRateLimited())
	}
	if got := searchFailureTitle(store.ErrKindUnreachable); got != locales.SearchServerNoAnswer() {
		t.Fatalf("unreachable title = %q, want %q", got, locales.SearchServerNoAnswer())
	}
	if got := searchFailureTitle(store.ErrKindServer); got != locales.SearchServerFailed() {
		t.Fatalf("server title = %q, want %q", got, locales.SearchServerFailed())
	}
	if got := searchFailureTitle(store.ErrKindTimeout); got != locales.SearchTimedOut() {
		t.Fatalf("timeout title = %q, want %q", got, locales.SearchTimedOut())
	}
}

func TestRemoteSetupInvalidURLNoOnTheServerBadgeAndEscBackAndFinishLater(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	prefs := mode.DefaultSettings()
	a, _ := newTestApp(prefs)
	a.OpenFirstSetup()
	a.su.Mode = mode.Remote
	a.su.ServerAddr = "not-a-url"
	a.su.SyncSignals()
	a.Setup.Server = setup.Server{
		Address:    "not-a-url",
		State:      setup.Failed,
		ReachLocal: true,
		Reach:      setup.Line{State: setup.Failed, Text: locales.ConnInvalidAddress()},
	}
	a.Sync()

	tt := stillTester(a.View, 1280, 840)
	defer tt.Close()
	tt.Frame()

	if tt.HasText(locales.SetupOnTheServer()) {
		t.Fatal("local invalid URL must not attach 'On the server' badge")
	}
	if _, ok := tt.Find(locales.SetupUseThisServer()); ok {
		t.Fatal("unreachable remote server must not mount full-width disabled Use this server button")
	}
	if _, ok := tt.Find(locales.SetupFinishLater()); !ok {
		t.Fatalf("first-run remote setup missing Finish later link; texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.su.Mode != mode.Standalone {
		t.Fatalf("Escape on first-run remote setup stayed in mode %v, want Standalone", a.su.Mode)
	}
}

func TestUpgradeDoneStateOffersScanAgainAndIsUnlocked(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, _ := newTestApp(prefs)
	a.Store.Upgrades.Loaded = true
	a.Store.Upgrades.Tools = []client.UpgradeTool{{
		ID:    client.UpgradeToolALACRepair,
		State: client.UpgradeStateDone,
		Probe: &client.UpgradeProbeSummary{Scanned: 10, Actionable: 0, Compliant: 10},
		LastRun: &client.UpgradeRunSummary{
			Migrated: 2,
			Skipped:  8,
		},
	}}
	a.OpenUpgradeToolGuide(client.UpgradeToolALACRepair, false)

	tt := stillTester(a.View, 1280, 840)
	defer tt.Close()
	tt.Frame()

	if a.upgradeWizardLocked() {
		t.Fatal("UpgradeStateDone must not lock the upgrade wizard")
	}
	if _, ok := tt.Find(locales.UpgradeScanAgain()); !ok {
		t.Fatalf("UpgradeStateDone footer missing Scan again button; texts=%v", tt.Texts())
	}
}

func TestRecognizeSourceSwitchClearsErrorAndDropYieldsCloudUpload(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenRecognize
	a.Store.Conn.Phase = client.Live
	a.Store.Server.Accounts = []client.Account{{ID: "a1", Enabled: true, State: client.AccountActive}}
	a.StartAudioCapture = func(AudioCaptureSource, func([]int16, float32), func(string)) (func(), error) {
		return func() {}, nil
	}
	a.CanCaptureSystemAudio = func() bool { return true }
	var droppedRecognize string
	a.ReadRecognizePath = func(path string, _ func(string, []byte, string)) { droppedRecognize = path }
	var droppedCloud bool
	a.ScanAudioPaths = func([]string, func(AudioSelection)) { droppedCloud = true }

	seq := a.Store.BeginRecognizeListen("mic")
	a.Store.FailRecognizeCapture(seq, "connect pulseaudio: connection refused")

	tt := stillTester(a.View, 1280, 840)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText(locales.RecognizeErrAudioService()) {
		t.Fatalf("recognize screen missing localized audio service error; texts=%v", tt.Texts())
	}
	// Switching audio source clears stale capture error.
	if err := tt.Click(locales.RecognizeSourceSystem()); err != nil {
		t.Fatalf("switch recognize source: %v", err)
	}
	tt.Frame()
	if a.Store.Recognize.Err != "" || a.Store.Recognize.ErrKind != "" {
		t.Fatalf("switching source left error: %q / %q", a.Store.Recognize.ErrKind, a.Store.Recognize.Err)
	}
	// Dropping an audio file onto Recognize routes to ReadRecognizePath instead of Cloud Upload.
	tt.DropFiles(ui.Point{X: 640, Y: 400}, "/tmp/sample.m4a")
	tt.Frame()
	if droppedRecognize != "/tmp/sample.m4a" || droppedCloud {
		t.Fatalf("drop on Recognize routed to recognize=%q cloud=%v, want /tmp/sample.m4a and cloud=false", droppedRecognize, droppedCloud)
	}
}
