package ui

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func TestRemoteSwitchToInitializedLocalSkipsWizard(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	s := remoteSettings()
	s.RemoteURL = "http://127.0.0.1:19175"
	a, act := newTestApp(s)
	defaultMusic := filepath.Join(t.TempDir(), "Music")
	a.Dirs.Music = defaultMusic
	// Seed a stale remote downloads_dir to prove direct switch drops it on frame 0
	// and shows the persisted local downloads_dir while connecting.
	a.Store.Server.System = &client.SystemInfo{
		Storage: []client.Storage{{Name: "downloads_dir", Path: "/remote/stale-downloads"}},
	}
	a.Store.Conn.Phase = client.Connecting
	a.InspectLocalBackend = func() LocalBackendState {
		return LocalBackendState{
			Initialized:  true,
			DownloadsDir: "/data/amdl-downloads",
		}
	}
	a.GoSettings("connection")

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click(locales.SidebarThisComputer()); err != nil {
		t.Fatalf("click This computer: %v", err)
	}
	tt.Frame()

	if a.Screen != ScreenSettings {
		t.Fatalf("initialized local switch entered %v, want ScreenSettings (skip wizard)", a.Screen)
	}
	if act.applied == nil || act.applied.Mode != mode.Standalone {
		t.Fatalf("ApplySettings not called with Standalone: %+v", act.applied)
	}
	if a.set.Draft.Mode != mode.Standalone {
		t.Fatalf("settings draft mode = %v, want Standalone", a.set.Draft.Mode)
	}
	if tt.HasText(locales.SetupWelcomeTitle()) {
		t.Fatalf("welcome wizard flashed on initialized local switch: %q", tt.Texts())
	}
	if !tt.HasText("/data/amdl-downloads") {
		t.Fatalf("frame 0 after direct Remote->Local switch missing persisted downloads_dir /data/amdl-downloads: %q", tt.Texts())
	}
	if tt.HasText("/remote/stale-downloads") || tt.HasText(filepath.Join(defaultMusic, "AMDL")) {
		t.Fatalf("frame 0 after direct Remote->Local switch flashed stale/default path: %q", tt.Texts())
	}
}

func TestRemoteSwitchToUninitializedLocalOpensSetupWithoutSidebarSplit(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	s := remoteSettings()
	s.RemoteURL = "http://127.0.0.1:19175"
	a, act := newTestApp(s)
	a.PageMotion = true
	a.Dirs.Music = filepath.Join(t.TempDir(), "Music")
	a.InspectLocalBackend = func() LocalBackendState {
		return LocalBackendState{Initialized: false}
	}
	a.GoSettings("connection")

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	// Sidebar shows the remote host while on Settings.
	if !tt.HasText("127.0.0.1:19175") {
		t.Fatalf("expected remote host in sidebar before switch: %q", tt.Texts())
	}

	if err := tt.Click(locales.SidebarThisComputer()); err != nil {
		t.Fatalf("click This computer: %v", err)
	}
	// Frame 0 right after entering ScreenSetup (no time advanced): sidebar must
	// disappear synchronously without a split-pane remote sidebar frame.
	tt.Frame()

	if a.Screen != ScreenSetup {
		t.Fatalf("uninitialized local switch landed on %v, want ScreenSetup", a.Screen)
	}
	if act.applied != nil {
		t.Fatalf("uninitialized switch applied settings before Start: %+v", act.applied)
	}
	if !tt.HasText(locales.SetupWelcomeTitle()) {
		t.Fatalf("expected Welcome setup title: %q", tt.Texts())
	}
	if tt.HasText("127.0.0.1:19175") {
		t.Fatalf("frame 0 split-pane regression: remote sidebar still visible beside Setup: %q", tt.Texts())
	}

	// Clicking Start applies Standalone; when non-first setup reaches sign-in,
	// top-right Close is shown without a duplicate bottom Finish later link.
	if err := tt.Click(locales.ActionStart()); err != nil {
		t.Fatalf("click Start: %v", err)
	}
	a.Settings.Mode = mode.Standalone
	a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: false, LoginSupported: true}
	a.Sync()
	tt.Frame()
	if !tt.HasText(locales.ActionClose()) {
		t.Fatalf("expected top-right Close on non-first setup: %q", tt.Texts())
	}
	if tt.HasText(locales.SetupFinishLater()) {
		t.Fatalf("duplicate Finish later shown alongside Close on non-first setup: %q", tt.Texts())
	}
}

func TestLocalSetupFolderRowShowsPersistedDownloadsDirOnFrameZero(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	s := remoteSettings()
	a, _ := newTestApp(s)
	defaultMusic := filepath.Join(t.TempDir(), "Music")
	a.Dirs.Music = defaultMusic
	persistedDir := "/mnt/archive/custom-downloads"
	a.InspectLocalBackend = func() LocalBackendState {
		return LocalBackendState{
			Initialized:  true,
			DownloadsDir: persistedDir,
		}
	}
	a.OpenSetup(mode.Standalone)

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText(persistedDir) {
		t.Fatalf("setup folder row missing persisted downloads_dir %q: %q", persistedDir, tt.Texts())
	}
	if tt.HasText(filepath.Join(defaultMusic, "AMDL")) {
		t.Fatalf("setup folder row flashed stale default path %q: %q", filepath.Join(defaultMusic, "AMDL"), tt.Texts())
	}
}
