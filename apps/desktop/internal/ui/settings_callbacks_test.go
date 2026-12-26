package ui

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/demo"
)

func settingsConfigClient(t *testing.T, cfg map[string]map[string]any, extra map[string]http.HandlerFunc) (*client.Client, func() []map[string]map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var puts []map[string]map[string]any
	handler := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/config":
			var body map[string]map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("invalid PUT: %v", err)
				return
			}
			for sec, patch := range body {
				if cfg[sec] == nil {
					cfg[sec] = map[string]any{}
				}
				for k, v := range patch {
					cfg[sec][k] = v
				}
			}
			puts = append(puts, body)
			testkit.Reply(w, http.StatusOK, map[string]any{"config": cfg, "persisted": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/config":
			testkit.Reply(w, http.StatusOK, map[string]any{"config": cfg, "persisted": true})
		}
	}
	if extra == nil {
		extra = make(map[string]http.HandlerFunc)
	}
	extra["GET /api/v1/config"] = handler
	extra["PUT /api/v1/config"] = handler
	rt := testkit.Override(demo.New(time.Now).Transport(), extra)
	return testkit.Client(t, demo.Address, rt), func() []map[string]map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]map[string]any(nil), puts...)
	}
}

func TestSettingsConfirmLockAndServerSwitch(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("open-confirm-dismisses-on-concurrent-lock", func(t *testing.T) {
		a, tt, _, puts := editSettingsApp(t, "files")
		typeField(t, tt, locales.FieldDownloadsDirLabel(), "/new-dir")
		if err := tt.Click(locales.ActionApplyEllipsis()); err != nil {
			t.Fatalf("click Apply: %v", err)
		}
		tt.Frame()
		if a.set.edit.confirm == nil || !tt.HasText(locales.FieldConfirmFolderTitle()) {
			t.Fatalf("expected downloads_dir confirm dialog open")
		}

		// External config lock arrives while confirm dialog is already open.
		a.Store.Config.LockedKeys = map[string]string{"download.downloads_dir": "env"}
		a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyConfig})
		tt.Frame()
		if a.set.edit.confirm != nil || tt.HasText(locales.FieldConfirmFolderTitle()) {
			t.Fatalf("confirm dialog stayed open after download.downloads_dir became locked: %+v", a.set.edit.confirm)
		}
		if tt.HasText(locales.ActionApplyEllipsis()) || tt.HasText(locales.ActionRevert()) {
			t.Fatalf("showApply buttons lingered after external lock")
		}

		// Same for storageAdviceCard move-temp-dir confirm dialog.
		bFalse := false
		a.Store.Server.System = &client.SystemInfo{
			Storage:         []client.Storage{{Name: "downloads_dir", Path: "/d/m", VolumeID: "v2"}, {Name: "temp_dir", Path: "/t", VolumeID: "v1"}},
			StorageRelation: &client.StorageRelation{SameVolume: &bFalse, SamePhysicalDisk: &bFalse, Recommendation: "cross_volume_untested", SuggestedTempDir: "/d/tmp"},
		}
		a.Sync()
		settleTester(tt)
		if err := tt.Click(locales.StorageActionMoveTemp()); err != nil {
			t.Fatalf("click move temp: %v", err)
		}
		tt.Frame()
		if a.set.edit.confirm == nil || !tt.HasText(locales.StorageConfirmMoveTitle()) {
			t.Fatalf("expected move temp confirm dialog open")
		}
		a.Store.Config.LockedKeys["download.temp_dir"] = "file"
		a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyConfig})
		tt.Frame()
		if a.set.edit.confirm != nil || tt.HasText(locales.StorageConfirmMoveTitle()) || len(puts()) != 0 {
			t.Fatalf("move confirm lingered or wrote after lock: confirm=%+v puts=%v", a.set.edit.confirm, puts())
		}
		assertZeroDiagnostics(t, tt, "settings-confirm-lock")
	})

	t.Run("server-switch-clears-drafts-errors-and-open-confirm", func(t *testing.T) {
		srvA, putsA := settingsConfigClient(t, map[string]map[string]any{
			"download": {"downloads_dir": "/a-music", "temp_dir": "/a-tmp", "max_running_jobs": float64(3)},
			"catalog":  {"proxy": ""},
		}, nil)
		srvB, putsB := settingsConfigClient(t, map[string]map[string]any{
			"download": {"downloads_dir": "/b-music", "temp_dir": "/b-tmp", "max_running_jobs": float64(4)},
			"catalog":  {"proxy": "socks5://b:1080"},
		}, nil)
		a, run := threadApp(t, remoteSettings(), srvA, demo.New(time.Now).Transport())
		a.GoSettings("files")
		tt := stillTester(a.View, 1280, 1400)
		defer tt.Close()
		run(func() bool { return a.Store.Config.Values != nil })
		a.Store.Server.Read = time.Now()
		a.Sync()
		settleTester(tt)

		// Stage draft + error + open confirm on Server A.
		typeField(t, tt, locales.FieldDownloadsDirLabel(), "/server-a-only")
		a.set.edit.text["catalog.proxy"] = "socks5://server-a:9999"
		a.set.edit.errs["download.max_running_jobs"] = locales.FieldRangeBetween(1, 32)
		if err := tt.Click(locales.ActionApplyEllipsis()); err != nil {
			t.Fatalf("click Apply on Server A: %v", err)
		}
		tt.Frame()
		if a.set.edit.confirm == nil {
			t.Fatalf("expected confirm dialog open on Server A")
		}

		// Switch backend to Server B.
		a.Store.Connect(srvB)
		a.SyncStore()
		tt.Frame()
		run(func() bool { return a.Store.Config.Value("download.downloads_dir") == "/b-music" })
		a.Store.Server.Read = time.Now()
		a.Sync()
		settleTester(tt)

		if a.set.edit.confirm != nil || tt.HasText(locales.FieldConfirmFolderTitle()) {
			t.Fatalf("Server A confirm dialog leaked onto Server B: %+v", a.set.edit.confirm)
		}
		if len(a.set.edit.text) != 0 || len(a.set.edit.errs) != 0 {
			t.Fatalf("Server A drafts/errs leaked onto Server B: text=%v errs=%v", a.set.edit.text, a.set.edit.errs)
		}
		if in, _ := tt.AccessByRole(ui.RoleTextField, locales.FieldDownloadsDirLabel()); in.Value != "/b-music" {
			t.Fatalf("Server B downloads_dir = %q, want /b-music", in.Value)
		}
		if len(putsA()) != 0 || len(putsB()) != 0 {
			t.Fatalf("server switch sent unexpected PUTs: A=%v B=%v", putsA(), putsB())
		}
		assertZeroDiagnostics(t, tt, "settings-server-switch")
	})
}

func TestSettingsLateChooseAndProbeCallbacks(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("choose-folder-late-callbacks-respect-lock-mode-switch-nav-and-seq", func(t *testing.T) {
		srvA, putsA := settingsConfigClient(t, map[string]map[string]any{
			"download": {"downloads_dir": "/music", "temp_dir": "/scratch"},
		}, nil)
		srvB, putsB := settingsConfigClient(t, map[string]map[string]any{
			"download": {"downloads_dir": "/remote-music", "temp_dir": "/remote-tmp"},
		}, nil)
		a, run := threadApp(t, mode.Settings{Mode: mode.Standalone}, srvA, demo.New(time.Now).Transport())
		var picks []func(string)
		a.Act = &folderPickActions{
			fakeActions: a.Act.(*fakeActions),
			onChoose:    func(_ string, pick func(string)) { picks = append(picks, pick) },
		}
		a.GoSettings("files")
		tt := stillTester(a.View, 1280, 1400)
		defer tt.Close()
		run(func() bool { return a.Store.Config.Values != nil })
		a.Store.Server.Read = time.Now()
		a.Sync()
		settleTester(tt)

		clickChooseNear := func(label string) {
			t.Helper()
			before := len(picks)
			in, ok := tt.AccessByRole(ui.RoleTextField, label)
			if !ok {
				t.Fatalf("missing field %q", label)
			}
			for _, n := range tt.AccessAll() {
				if n.Role == ui.RoleButton && n.Name == locales.ActionChooseEllipsis() && abs32(n.Bounds.Center().Y-in.Bounds.Center().Y) < 40 {
					tt.ClickAt(n.Bounds.Center())
					tt.Frame()
					if len(picks) != before+1 {
						t.Fatalf("picker did not open for %q", label)
					}
					return
				}
			}
			t.Fatalf("missing Choose… near %q", label)
		}

		// 1. Locked before callback fires -> must not PUT.
		clickChooseNear(locales.FieldTempDirLabel())
		lateLocked := picks[len(picks)-1]
		a.Store.Config.LockedKeys = map[string]string{"download.temp_dir": "file"}
		a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyConfig})
		tt.Frame()
		lateLocked("/should-not-write-locked")
		tt.Frame()
		if len(putsA()) != 0 || a.Store.Config.Saving["download.temp_dir"] {
			t.Fatalf("late ChooseFolder wrote locked temp_dir: %v", putsA())
		}
		a.Store.Config.LockedKeys = nil
		a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyConfig})
		tt.Frame()

		// 2. Left ScreenSettings before callback fires -> no ghost confirm and no PUT.
		clickChooseNear(locales.FieldDownloadsDirLabel())
		lateNavConfirm := picks[len(picks)-1]
		clickChooseNear(locales.FieldTempDirLabel())
		lateNavTemp := picks[len(picks)-1]
		a.Go(ScreenHome)
		tt.Frame()
		lateNavConfirm("/ghost-dir")
		lateNavTemp("/ghost-tmp")
		tt.Frame()
		a.GoSettings("files")
		tt.Frame()
		if a.set.edit.confirm != nil || tt.HasText(locales.FieldConfirmFolderTitle()) || len(putsA()) != 0 || len(a.Store.Config.Saving) > 0 {
			t.Fatalf("late ChooseFolder after leaving Settings leaked confirm=%+v puts=%v", a.set.edit.confirm, putsA())
		}

		// A picker returning after a round trip must not overwrite a new visit.
		for _, label := range []string{locales.FieldTempDirLabel(), locales.FieldDownloadsDirLabel()} {
			clickChooseNear(label)
			left := picks[len(picks)-1]
			a.Go(ScreenHome)
			tt.Frame()
			a.GoSettings("files")
			settleTester(tt)
			left("/from-previous-visit")
			tt.Frame()
			if a.set.edit.confirm != nil || len(a.Store.Config.Saving) > 0 || len(putsA()) > 0 {
				t.Fatalf("late picker committed on reentry for %q", label)
			}
		}

		// 3. Stale earlier callback superseded by newer Choose… click -> ignored.
		clickChooseNear(locales.FieldTempDirLabel())
		stalePick := picks[len(picks)-1]
		clickChooseNear(locales.FieldTempDirLabel())
		freshPick := picks[len(picks)-1]
		stalePick("/stale-first")
		tt.Frame()
		if len(putsA()) != 0 || a.Store.Config.Saving["download.temp_dir"] {
			t.Fatalf("superseded ChooseFolder callback wrote: %v", putsA())
		}
		freshPick("/fresh-second")
		run(func() bool { tt.Frame(); return len(putsA()) == 1 && !a.Store.Config.Saving["download.temp_dir"] })
		if putsA()[0]["download"]["temp_dir"] != "/fresh-second" {
			t.Fatalf("fresh ChooseFolder PUT = %v, want /fresh-second", putsA()[0])
		}

		// 4. Switched to Remote server before callback fires -> must not write local path to Server B.
		clickChooseNear(locales.FieldTempDirLabel())
		lateCrossServer := picks[len(picks)-1]
		a.Settings.Mode = mode.Remote
		a.Store.Connect(srvB)
		a.Sync()
		tt.Frame()
		lateCrossServer("/local-osx-path")
		tt.Frame()
		if len(putsB()) != 0 || a.Store.Config.Saving["download.temp_dir"] {
			t.Fatalf("late standalone ChooseFolder wrote local path to remote server B: %v", putsB())
		}
	})

	t.Run("late-network-probe-and-cdn-apply-cancelled-on-lock-and-leave", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			probeRelease := make(chan struct{})
			probeHit := make(chan struct{}, 1)
			cdnRelease := make(chan struct{})
			cdnHit := make(chan struct{}, 1)
			unblockProbe := sync.OnceFunc(func() { close(probeRelease) })
			defer unblockProbe()
			unblockCDN := sync.OnceFunc(func() { close(cdnRelease) })
			defer unblockCDN()
			measuredAt := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)

			srv, puts := settingsConfigClient(t, map[string]map[string]any{
				"download": {"media_cdn_auto": false, "media_cdn_ip": ""},
				"catalog":  {"proxy": ""},
			}, map[string]http.HandlerFunc{
				"POST /api/v1/config/test-network": func(w http.ResponseWriter, _ *http.Request) {
					select {
					case probeHit <- struct{}{}:
					default:
					}
					<-probeRelease
					testkit.Reply(w, http.StatusOK, map[string]any{"succeeded": true, "latency_ms": 42})
				},
				"GET /api/v1/config/media-cdn/optimize": func(w http.ResponseWriter, _ *http.Request) {
					select {
					case cdnHit <- struct{}{}:
					default:
					}
					<-cdnRelease
					testkit.Reply(w, http.StatusOK, client.MediaCDNOptimizeSnapshot{
						State: "completed", CurrentValue: "", MeasuredAt: &measuredAt,
					})
				},
			})
			a, th := threadAppOn(t, remoteSettings(), srv, demo.New(time.Now).Transport())
			defer a.Store.Close()
			run := th.Until
			a.GoSettings("network")
			tt := stillTester(a.View, 1280, 1400)
			defer tt.Close()
			run(func() bool { return a.Store.Config.Values != nil })
			a.Store.Server.Read = time.Now()
			a.Sync()
			settleTester(tt)

			// Start proxy probe on draft, then externally lock catalog.proxy before response arrives.
			in := typeField(t, tt, locales.FieldCatalogProxyLabel(), "socks5://127.0.0.1:41111")
			for _, n := range tt.AccessAll() {
				if n.Role == ui.RoleButton && n.Name == locales.ActionTest() && abs32(n.Bounds.Center().Y-in.Bounds.Center().Y) < 40 {
					tt.ClickAt(n.Bounds.Center())
					break
				}
			}
			testkit.Await(t, probeHit)
			a.Store.Config.LockedKeys = map[string]string{"catalog.proxy": "env"}
			a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyConfig})
			tt.Frame()
			unblockProbe()
			synctest.Wait()
			th.Drain()
			tt.Frame()
			if p, ok := a.Store.Config.Probes["catalog.proxy"]; ok && (p.Testing || p.Done) {
				t.Fatalf("late probe survived external lock clear: %+v", p)
			}

			// Start applyMediaCDNValue, leave ScreenSettings before GET finishes -> must not PUT.
			a.set.CdnOptOpen = true
			a.Store.Config.MediaCDNOptimize = store.MediaCDNOptimizeState{
				Loaded:   true,
				Snapshot: client.MediaCDNOptimizeSnapshot{State: "completed", CurrentValue: "", MeasuredAt: &measuredAt},
			}
			a.applyMediaCDNValue("192.0.2.88")
			testkit.Await(t, cdnHit)
			a.Go(ScreenHome)
			tt.Frame()
			a.GoSettings("network")
			tt.Frame()
			unblockCDN()
			synctest.Wait()
			th.Drain()
			tt.Frame()
			if a.Store.Config.MediaCDNOptimize.Loading || len(a.Store.Config.Saving) > 0 {
				t.Fatalf("retired apply survived settings round trip, saving=%v", a.Store.Config.Saving)
			}
			if len(puts()) != 0 {
				t.Fatalf("late applyMediaCDNValue wrote after leaving ScreenSettings: %v", puts())
			}
		})
	})
}

func TestSettingsDraftAndTokenAcrossPhoneBreakpoint(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, tt, _, puts := editSettingsApp(t, "account")
	typeField(t, tt, locales.FieldRemoteWrapperTokenLabel(), "tok_secret_draft")
	if err := tt.Click(locales.ActionShow()); err != nil {
		t.Fatalf("click Show: %v", err)
	}
	tt.Frame()
	if in, _ := tt.AccessByRole(ui.RoleTextField, locales.FieldRemoteWrapperTokenLabel()); in.Password {
		t.Fatalf("expected token revealed after Show")
	}

	// Resizing within desktop/tablet (>=640 DIP) keeps focus, draft, and revealed state without PUT.
	for _, w := range []float32{1048, 768, 1280} {
		tt.Resize(w, 1400)
		settleTester(tt)
		in, ok := tt.AccessByRole(ui.RoleTextField, locales.FieldRemoteWrapperTokenLabel())
		if !ok || in.Password || in.Value != "tok_secret_draft" || !in.Focused {
			t.Fatalf("width %.0f disturbed token state: ok=%v masked=%v val=%q focused=%v", w, ok, in.Password, in.Value, in.Focused)
		}
	}

	// Crossing the 640 DIP breakpoint preserves unsaved drafts with zero PUT,
	// while fail-safe re-masking the secret token (AccessInfo omits Password values).
	a.set.edit.text["catalog.proxy"] = "socks5://draft:1080"
	a.Sync()
	tt.Resize(390, 844)
	a.setMobileSettingsSection("account")
	settleTester(tt)
	if in, ok := tt.AccessByRole(ui.RoleTextField, locales.FieldRemoteWrapperTokenLabel()); !ok || !in.Password || a.set.edit.text["wrapper.token"] != "tok_secret_draft" || a.set.edit.text["catalog.proxy"] != "socks5://draft:1080" {
		t.Fatalf("phone 390 token/draft state: ok=%v masked=%v tokDraft=%q proxyDraft=%q", ok, in.Password, a.set.edit.text["wrapper.token"], a.set.edit.text["catalog.proxy"])
	}
	tt.Resize(1280, 1400)
	settleTester(tt)
	if in, ok := tt.AccessByRole(ui.RoleTextField, locales.FieldRemoteWrapperTokenLabel()); !ok || !in.Password || a.set.edit.text["wrapper.token"] != "tok_secret_draft" {
		t.Fatalf("return 1280 token state: ok=%v masked=%v tokDraft=%q", ok, in.Password, a.set.edit.text["wrapper.token"])
	}
	if err := tt.Click(locales.ActionShow()); err != nil {
		t.Fatalf("click Show after return to 1280: %v", err)
	}
	tt.Frame()
	if in, _ := tt.AccessByRole(ui.RoleTextField, locales.FieldRemoteWrapperTokenLabel()); in.Password || in.Value != "tok_secret_draft" {
		t.Fatalf("revealed token after return to 1280: masked=%v val=%q", in.Password, in.Value)
	}
	if len(puts()) != 0 {
		t.Fatalf("resizing across 640 DIP committed draft: %v", puts())
	}
}

func TestSetupFolderPickerOwnership(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, step := range []string{"lock", "reconnect", "remote", "superseded", "current"} {
		t.Run(step, func(t *testing.T) {
			next, put := settingsConfigClient(t, map[string]map[string]any{"download": {"downloads_dir": "/initial"}}, nil)
			a, run := threadApp(t, mode.Settings{Mode: mode.Standalone}, next, demo.New(time.Now).Transport())
			var picks []func(string)
			a.Act = &folderPickActions{fakeActions: a.Act.(*fakeActions), onChoose: func(_ string, pick func(string)) { picks = append(picks, pick) }}
			a.OpenSetup(mode.Standalone)
			tt := stillTester(a.View, 1280, 1200)
			defer tt.Close()
			a.Store.Server.Read = time.Now()
			a.Store.Server.System = &client.SystemInfo{Storage: []client.Storage{{Name: "downloads_dir", Path: "/initial"}}}
			a.Sync()
			settleTester(tt)
			click := func() {
				t.Helper()
				n := len(picks)
				if err := tt.Click(locales.ActionChangeEllipsis()); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if len(picks) != n+1 {
					t.Fatal("did not request folder")
				}
			}
			click()
			switch step {
			case "lock":
				a.Store.Config.LockedKeys = map[string]string{"download.downloads_dir": "file"}
			case "reconnect":
				a.Store.Connect(next)
			case "remote":
				if err := tt.Click(locales.SetupUseRemoteLink()); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if err := tt.Click(locales.SetupUseLocalLink()); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			case "superseded":
				click()
			}
			picks[0]("/picked")
			if step == "current" {
				run(func() bool { return !a.Store.Config.Saving["download.downloads_dir"] && len(put()) > 0 })
				if got := put(); len(got) != 1 || got[0]["download"]["downloads_dir"] != "/picked" {
					t.Fatalf("folder change=%v", got)
				}
			} else if a.Store.Config.Saving["download.downloads_dir"] || len(put()) > 0 {
				t.Fatal("stale setup picker submitted a config write")
			}
		})
	}
}
