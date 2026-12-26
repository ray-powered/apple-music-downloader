//go:build !js

package ui

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/cliinstall"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/playerstate"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

type inertWebHostRT struct{}

func (inertWebHostRT) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func TestMobileSettingsUtilityCardBrowserHosts(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name, wantTitle, wantClick string
		forbid                     []string
		settings                   mode.Settings
		wantServer, wantPrompt     bool
		setup                      func(*App, *func(BrowserFileStatus), *int)
	}{
		{
			name: "BrowserFilesNoDemo", settings: mode.Settings{Mode: mode.Standalone},
			forbid: []string{locales.SidebarThisComputer()}, wantPrompt: true,
			setup: func(a *App, push *func(BrowserFileStatus), hits *int) {
				st := BrowserFileStatus{Supported: true, State: "none"}
				a.BrowserFiles = &BrowserFiles{
					Watch:  func(fn func(BrowserFileStatus)) (BrowserFileStatus, func()) { *push = fn; return st, func() {} },
					Resume: func(done func(error)) { *hits++; st.State = "granted"; (*push)(st); done(nil) },
				}
			},
		},
		{
			name: "BrowserDemoPublic", settings: mode.Settings{Mode: mode.Standalone},
			wantTitle: locales.SidebarDemoMode(), wantClick: locales.SidebarDemoMode(),
			forbid: []string{locales.SidebarThisComputer()},
			setup: func(a *App, _ *func(BrowserFileStatus), _ *int) {
				a.BrowserFiles = &BrowserFiles{}
				a.BrowserDemo = &BrowserDemo{Label: "v2.7.3", Current: "stable", Versions: []BrowserDemoVersion{{ID: "stable", Label: "Stable"}}}
			},
		},
		{
			name: "BrowserDemoSelfHosted", settings: mode.Settings{Mode: mode.Standalone},
			wantTitle: locales.SidebarWebApp(), wantClick: locales.SidebarWebApp(),
			forbid: []string{locales.SidebarThisComputer(), locales.SidebarDemoMode()},
			setup: func(a *App, _ *func(BrowserFileStatus), _ *int) {
				a.BrowserFiles = &BrowserFiles{}
				a.BrowserDemo = &BrowserDemo{SelfHosted: true, Label: "v2.7.3", Current: "stable", Versions: []BrowserDemoVersion{{ID: "stable", Label: "Stable"}}}
			},
		},
		{
			name: "BrowserConsoleControl", settings: remoteSettings(),
			wantTitle: locales.SidebarClassicConsole(), wantClick: locales.SidebarConnectionSettings(), wantServer: true,
			setup: func(a *App, _ *func(BrowserFileStatus), hits *int) {
				a.BrowserConsole = true
				a.SwitchToClassicConsole = func() { *hits++ }
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, act := newTestApp(tc.settings)
			a.Act = applyingActions{fakeActions: act, app: a}
			a.Store.Server.Read, a.Store.Config.Values = time.Now(), map[string]any{}
			var push func(BrowserFileStatus)
			hits := 0
			tc.setup(a, &push, &hits)

			a.GoSettings("")
			tt := stillTester(a.View, 390, 844)
			defer tt.Close()
			tt.SetScale(1)
			mobileSettleFrames(tt, 4)

			for _, bad := range tc.forbid {
				if tt.HasText(bad) {
					t.Fatalf("unexpected %q: %q", bad, tt.Texts())
				}
			}
			if _, has := tt.AccessByRole(ui.RoleButton, locales.SidebarConnectionSettings()); has != tc.wantServer {
				t.Fatalf("mobile-util-server present=%v, want %v", has, tc.wantServer)
			}
			if tc.wantTitle != "" && !tt.HasText(tc.wantTitle) {
				t.Fatalf("missing %q: %q", tc.wantTitle, tt.Texts())
			}
			if tc.wantPrompt {
				before, _ := tt.AccessByRole(ui.RoleButton, locales.SettingsNavStatus())
				push(BrowserFileStatus{Supported: true, State: "prompt", Name: "AMDL"})
				mobileSettleFrames(tt, 4)
				want := locales.BrowserFilesPromptBannerTitle("AMDL")
				if err := tt.Click(want); err != nil {
					t.Fatalf("click prompt: %v", err)
				}
				mobileSettleFrames(tt, 4)
				after, _ := tt.AccessByRole(ui.RoleButton, locales.SettingsNavStatus())
				if hits != 1 || tt.HasText(want) || after.Bounds.Y != before.Bounds.Y {
					t.Fatalf("prompt recovery: hits=%d visible=%v statusY %.1f->%.1f", hits, tt.HasText(want), before.Bounds.Y, after.Bounds.Y)
				}
				return
			}
			if tc.wantServer {
				if err := tt.Click(locales.SidebarClassicConsole()); err != nil || hits != 1 {
					t.Fatalf("classic console click: err=%v hits=%d", err, hits)
				}
			}
			var top ui.AccessInfo
			for _, info := range tt.AccessAll() {
				if info.Role == ui.RoleButton && info.Name == tc.wantClick && !info.Offscreen && (top.Bounds.W == 0 || info.Bounds.Y < top.Bounds.Y) {
					top = info
				}
			}
			tt.ClickAt(top.Bounds.Center())
			mobileSettleFrames(tt, 4)
			if got := a.mobileSettingsSection(); got != "connection" {
				t.Fatalf("utility row opened %q, want connection", got)
			}
		})
	}
}

func TestMobileSettingsWarmPendingCleared(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	clickTab := func(t *testing.T, tt *ui.Tester, label string) {
		t.Helper()
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == label && !info.Offscreen && info.Bounds.Y > 422 {
				tt.ClickAt(info.Bounds.Center())
				mobileSettleFrames(tt, 4)
				return
			}
		}
		t.Fatalf("bottom tab %q not found", label)
	}

	for _, tc := range []struct {
		name, want string
		act        func(t *testing.T, a *App, tt *ui.Tester, run func(func() bool))
	}{
		{"ColdDeepLink", "account", func(_ *testing.T, a *App, tt *ui.Tester, _ func(func() bool)) {
			a.GoSettings("account")
			tt.Frame()
		}},
		{"WarmDeepLinkThenColdTab", "", func(t *testing.T, a *App, tt *ui.Tester, run func(func() bool)) {
			a.Store.WatchServer()
			run(func() bool { tt.Frame(); return !a.Store.Server.Read.IsZero() && a.Store.Config.Values != nil })
			a.GoSettings("account")
			mobileSettleFrames(tt, 4)
			clickTab(t, tt, locales.NavHome())
			a.Store.Server.Read, a.Store.Config.Values = time.Time{}, nil
			a.Sync()
			clickTab(t, tt, locales.NavSettings())
		}},
		{"CancelledColdDeepLink", "", func(t *testing.T, a *App, tt *ui.Tester, _ func(func() bool)) {
			a.GoSettings("account")
			tt.Frame()
			clickTab(t, tt, locales.NavQueue())
			clickTab(t, tt, locales.NavSettings())
		}},
		{"BottomTabOverridesInFlight", "", func(t *testing.T, a *App, tt *ui.Tester, _ func(func() bool)) {
			a.GoSettings("account")
			tt.Frame()
			clickTab(t, tt, locales.NavSettings())
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, run := demoApp(t)
			a.Art, a.Screen = nil, ScreenHome
			tt := stillTester(a.View, 390, 844)
			defer tt.Close()
			tt.SetScale(1)
			run(func() bool {
				tt.Frame()
				return a.Store.Conn.Phase == client.Live && a.Store.Config.Values != nil && a.Store.Server.Accounts != nil
			})
			mobileSettleFrames(tt, 4)

			tc.act(t, a, tt, run)
			run(func() bool { tt.Frame(); return !a.Store.Server.Read.IsZero() && a.Screen == ScreenSettings })
			mobileSettleFrames(tt, 4)
			if got := a.mobileSettingsSection(); got != tc.want {
				t.Fatalf("section = %q, want %q", got, tc.want)
			}
			if tc.want != "" {
				if err := tt.Click(locales.NavSettings()); err != nil {
					t.Fatal(err)
				}
				mobileSettleFrames(tt, 4)
				if got := a.mobileSettingsSection(); got != "" {
					t.Fatalf("back left section = %q, want index", got)
				}
			}
		})
	}
}

func TestPlayerLyricSizeDraftSurvivesResize(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, act := newTestApp(mode.Settings{Mode: mode.Standalone})
	a.Act = applyingActions{fakeActions: act, app: a}
	a.Player = NewPlayback()
	a.Store.Server.Read, a.Store.Config.Values = time.Now(), map[string]any{}
	a.GoSettings("playback")

	tt := stillTester(a.View, 1280, 900)
	defer tt.Close()
	tt.SetScale(1)
	mobileSettleFrames(tt, 6)

	findCombo := func() ui.AccessInfo {
		t.Helper()
		if a.isPhoneNow() {
			st := a.scrollState("settings-mobile-detail-playback")
			clearBottom := float32(844) - a.pageBottomInset() - 12
			for range 8 {
				if n, ok := tt.AccessByRole(ui.RoleComboBox, locales.PlayerLyricSize()); ok && !n.Offscreen && n.Bounds.Y >= 56 && n.Bounds.Y+n.Bounds.H <= clearBottom {
					return n
				}
				nextY := min(st.MaxY(), st.Y()+220)
				if nextY == st.Y() {
					break
				}
				st.ScrollTo(0, nextY)
				mobileSettleFrames(tt, 3)
			}
		}
		return comboPart(t, tt, ui.RoleComboBox, locales.PlayerLyricSize())
	}
	setDraft := func(val string, commit bool) {
		tt.ClickAt(findCombo().Bounds.Center())
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Type(val)
		if commit {
			tt.Key(0, ui.KeyEnter)
		}
		mobileSettleFrames(tt, 4)
	}

	setDraft("135", false)
	for _, w := range []float32{390, 1280} {
		tt.Resize(w, 844)
		mobileSettleFrames(tt, 6)
		if got := findCombo().Value; got != "135" {
			t.Fatalf("at %.0f DIP: draft=%q, want 135", w, got)
		}
	}
	tt.ClickAt(findCombo().Bounds.Center())
	tt.Key(0, ui.KeyEnter)
	mobileSettleFrames(tt, 4)
	if a.Settings.LyricSize != "135" {
		t.Fatalf("saved lyric size=%q, want 135", a.Settings.LyricSize)
	}

	setDraft("30", true)
	tt.Resize(390, 844)
	mobileSettleFrames(tt, 6)
	if got := findCombo().Value; got != "30" || !tt.HasText(locales.PlayerLyricSizeHint()) || a.Settings.LyricSize != "135" {
		t.Fatalf("invalid state lost on phone: val=%q hint=%v saved=%q", got, tt.HasText(locales.PlayerLyricSizeHint()), a.Settings.LyricSize)
	}
	setDraft("115", true)
	if tt.HasText(locales.PlayerLyricSizeHint()) || a.Settings.LyricSize != "115" {
		t.Fatalf("phone commit: hint=%v saved=%q", tt.HasText(locales.PlayerLyricSizeHint()), a.Settings.LyricSize)
	}
}

func TestWebHostCapabilityPathsAndOfflineBanner(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name                                                 string
		settings                                             mode.Settings
		baseURL, dataDir, mvPath                             string
		setup                                                func(*App, *int)
		wantPath, wantReveal, wantZip                        bool
		wantData, wantConsole, wantChgSrv, wantDesktopExtras bool
	}{
		{"DesktopStandalone", mode.Settings{Mode: mode.Standalone}, "http://127.0.0.1:18429", "/home/alice/.config/AMDL", "/Users/alice/Music/Artist/MV.mp4", nil, true, true, false, true, true, true, true},
		{"DesktopRemote", remoteSettings(), "https://nas.example", "/home/alice/.config/AMDL", "/srv/music/Artist/MV.mp4", nil, true, false, false, true, true, true, true},
		{"BrowserConsole", mode.Settings{Mode: mode.Remote, RemoteURL: "https://amdl-home-server.internal.example.com"}, "https://amdl-home-server.internal.example.com", "/amdl/data", "/srv/music/Artist/MV.mp4", func(a *App, _ *int) { a.BrowserConsole = true }, true, false, false, false, true, false, false},
		{"BrowserFiles", mode.Settings{Mode: mode.Standalone}, "http://amdl.browser", "/amdl/data", "/amdl/music/Artist/MV.mp4", func(a *App, z *int) {
			a.BrowserFiles = &BrowserFiles{RetryZip: func(string) func() { return func() { *z++ } }}
		}, false, false, true, false, false, false, false},
		{"BrowserFilesWithDemo", mode.Settings{Mode: mode.Standalone}, "http://amdl.browser", "/amdl/data", "/amdl/music/Artist/MV.mp4", func(a *App, z *int) {
			a.BrowserFiles = &BrowserFiles{RetryZip: func(string) func() { return func() { *z++ } }}
			a.BrowserDemo = &BrowserDemo{SelfHosted: true}
		}, false, false, true, false, false, false, false},
		{"Demo", mode.Settings{Mode: mode.Remote, RemoteURL: "http://demo"}, "http://demo", "/amdl/demo", "/music/Artist/MV.mp4", func(a *App, _ *int) { a.Demo = true }, true, false, false, false, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 1. About (uses threadApp + inert client: zero network, proper UI dispatch).
			aboutApp, _ := threadApp(t, tc.settings, testkit.Client(t, tc.baseURL, inertWebHostRT{}), nil)
			aboutApp.Dirs = mode.Dirs{Data: tc.dataDir}
			if tc.setup != nil {
				tc.setup(aboutApp, new(int))
			}
			aboutApp.ensureSignals()
			ttA := stillTester(func() {
				aboutApp.attachCtx(ui.Current())
				ui.Column().Style(style.Width(360), style.Padding(16)).Children(aboutApp.aboutSettings)
			}, 360, 320)
			ttA.Frame()
			consoleTxt := locales.AboutWebConsole(tc.baseURL + "/console/")
			if ttA.HasText(locales.AboutDataDir(tc.dataDir)) != tc.wantData || ttA.HasText(consoleTxt) != tc.wantConsole {
				t.Errorf("About mismatch (data=%v console=%v): %q", tc.wantData, tc.wantConsole, ttA.Texts())
			}
			if tc.wantConsole {
				if r, ok := ttA.Find(consoleTxt); !ok || r.X+r.W > 361 {
					t.Errorf("AboutWebConsole overflowed 360px: ok=%v rect=%+v", ok, r)
				}
			}
			ttA.Close()

			// 2. MV detail virtual path + host actions.
			mvApp, act := newTestApp(tc.settings)
			mvApp.Settings.HideSidebar = true
			zips := 0
			if tc.setup != nil {
				tc.setup(mvApp, &zips)
			}
			job := domain.Job{ID: "mv1", Type: "music-video", ResourceKind: domain.ResourceMusicVideo, ResourceID: "mv-1", Status: domain.JobCompleted, Title: "MV", ArtistName: "Artist", TotalItems: 1, CompletedItems: 1}
			mvApp.Store.ApplySnapshot(client.DownloadList{StatusCounts: domain.JobStatusCounts{Completed: 1, Total: 1}, Downloads: []domain.Job{job}})
			mvApp.Store.Job(job.ID).Items = []domain.JobItem{{ID: "i1", Index: 1, Title: "MV", Status: domain.ItemCompleted, OutputPath: tc.mvPath, Codec: "hevc", FileSize: 42 << 20}}
			mvApp.OpenJob(job.ID)
			ttM := stillTester(mvApp.View, 1280, 800)
			ttM.Frame()
			if !ttM.HasText(locales.TrackStateSaved()) || ttM.HasText(locales.ActionCopyPath()) != tc.wantPath || ttM.HasText("MV.mp4") != tc.wantPath || ttM.HasText(revealLabel()) != tc.wantReveal {
				t.Errorf("MV row mismatch (path=%v reveal=%v): %q", tc.wantPath, tc.wantReveal, ttM.Texts())
			}
			if tc.wantPath {
				if err := ttM.Click(locales.ActionCopyPath()); err != nil || act.copied != tc.mvPath {
					t.Errorf("Copy path: err=%v copied=%q", err, act.copied)
				}
			}
			if tc.wantZip {
				if err := ttM.Click(locales.BrowserFilesZip()); err != nil || zips != 1 {
					t.Errorf("Save ZIP: err=%v clicks=%d", err, zips)
				}
			}
			ttM.Close()

			// 3. Offline banner + desktop-only browser host parity.
			offApp, offAct := newTestApp(tc.settings)
			if tc.setup != nil {
				tc.setup(offApp, new(int))
			}
			offApp.Player = NewPlayback()
			offAct.cliStatus = cliinstall.Status{State: cliinstall.StateNotInstalled}
			offAct.exportDiagFn = func(done func(string, string)) { done("/tmp/amdl-diag.zip", "") }
			offApp.Store.Conn.Phase, offApp.Screen = client.Offline, ScreenQueue
			ttO := stillTester(offApp.View, 1280, 800)
			ttO.Frame()
			offApp.Store.Conn.RetryAt = offApp.uiCtx().Now().Add(5 * time.Second)
			offApp.Sync()
			ttO.Frame()
			if !ttO.HasText(locales.StateTryingAgainIn(5)) || ttO.HasText(locales.StateChangeServer()) != tc.wantChgSrv {
				t.Errorf("offline banner mismatch (wantChange=%v): %q", tc.wantChgSrv, ttO.Texts())
			}
			if tc.wantChgSrv {
				if err := ttO.Click(locales.StateChangeServer()); err != nil || offApp.Screen != ScreenSettings {
					t.Errorf("Change server click: err=%v screen=%v", err, offApp.Screen)
				}
			}
			ttO.Close()

			on, off := offApp.savedQualityMenuLists()
			if (slices.Contains(on, playerstate.SlotLocal) || slices.Contains(off, playerstate.SlotLocal)) != tc.wantDesktopExtras {
				t.Errorf("SlotLocal mismatch: want=%v on=%v off=%v", tc.wantDesktopExtras, on, off)
			}
			if offApp.autoFocusHome() != tc.wantDesktopExtras {
				t.Errorf("autoFocusHome=%v, want %v", offApp.autoFocusHome(), tc.wantDesktopExtras)
			}
			ttP := stillTester(func() {
				offApp.attachCtx(ui.Current())
				ui.Column().Style(style.Width(640), style.Gap(12)).Children(func() {
					offApp.appearancePreferences()
					offApp.logExportRow()
				})
			}, 720, 480)
			ttP.Frame()
			if ttP.HasText(locales.SettingsCLITitle()) != tc.wantDesktopExtras {
				t.Errorf("CLI row shown=%v, want %v", ttP.HasText(locales.SettingsCLITitle()), tc.wantDesktopExtras)
			}
			if err := ttP.Click(locales.ActionExportLogs()); err != nil {
				t.Fatal(err)
			}
			ttP.Frame()
			wantLogCopy := tc.wantDesktopExtras
			if !ttP.HasText(locales.SettingsExportLogsSaved("amdl-diag.zip")) || ttP.HasText(locales.ActionCopyPath()) != wantLogCopy || ttP.HasText(revealLabel()) != (wantLogCopy && !offApp.Demo) {
				t.Errorf("log export mismatch: %q", ttP.Texts())
			}
			ttP.Close()
		})
	}
}
