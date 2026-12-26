package ui

import (
	"encoding/json"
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
)

type folderPickActions struct {
	*fakeActions
	onChoose func(start string, pick func(string))
}

func (f *folderPickActions) ChooseFolder(start string, pick func(string)) { f.onChoose(start, pick) }

func editSettingsApp(t *testing.T, section string) (*App, *ui.Tester, func(func() bool), func() []map[string]map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var puts []map[string]map[string]any
	cfg := map[string]any{
		"download": map[string]any{"downloads_dir": "/music", "temp_dir": "/scratch", "max_running_jobs": float64(3), "media_cdn_auto": false, "media_cdn_ip": ""},
		"catalog":  map[string]any{"proxy": ""},
		"wrapper":  map[string]any{"enabled": true, "address": "https://relay.example.com", "token": "tok_123", "max_requests_per_second": float64(5)},
	}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"PUT /api/v1/config": func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			var body map[string]map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			for sec, patch := range body {
				dst, _ := cfg[sec].(map[string]any)
				if dst == nil {
					dst = map[string]any{}
					cfg[sec] = dst
				}
				for k, v := range patch {
					dst[k] = v
				}
			}
			puts = append(puts, body)
			testkit.Reply(w, http.StatusOK, map[string]any{"config": cfg, "persisted": true})
		},
	})
	a.GoSettings(section)
	tt := stillTester(a.View, 1280, 1400)
	t.Cleanup(tt.Close)
	run(func() bool { return a.Store.Config.Values != nil && !a.Store.Server.Read.IsZero() })
	a.Store.Config.Values = map[string]any{
		"download": map[string]any{"downloads_dir": "/music", "temp_dir": "/scratch", "max_running_jobs": float64(3), "media_cdn_auto": false, "media_cdn_ip": ""},
		"catalog":  map[string]any{"proxy": ""},
		"wrapper":  map[string]any{"enabled": true, "address": "https://relay.example.com", "token": "tok_123", "max_requests_per_second": float64(5)},
	}
	a.Store.Server.Wrapper = &client.WrapperStatus{
		Ready: true, LoggedIn: true,
		Remote: &client.RemoteWrapperStatus{
			Configured: true, Active: true, Ready: true, Address: "https://relay.example.com",
			Limits: &client.RemoteLimits{MaxConcurrency: 8, MaxRequestsPerSecond: 0, Tier: "unlimited"},
		},
	}
	a.Sync()
	settleTester(tt)
	return a, tt, run, func() []map[string]map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]map[string]any(nil), puts...)
	}
}

func typeField(t *testing.T, tt *ui.Tester, label, val string) ui.AccessInfo {
	t.Helper()
	in, ok := tt.AccessByRole(ui.RoleTextField, label)
	if !ok {
		t.Fatalf("missing text field %q", label)
	}
	tt.ClickAt(in.Bounds.Center())
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(val)
	tt.Frame()
	in, _ = tt.AccessByRole(ui.RoleTextField, label)
	return in
}

func TestSettingsFieldBlurConfirmAndSecondaryActions(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("confirm-revert-nav-and-normal-blur", func(t *testing.T) {
		a, tt, run, puts := editSettingsApp(t, "files")
		typeField(t, tt, locales.FieldDownloadsDirLabel(), "/unwanted")
		if err := tt.Click(locales.ActionRevert()); err != nil || a.set.edit.confirm != nil || a.set.edit.text["download.downloads_dir"] != "" || len(puts()) != 0 {
			t.Fatalf("focused Revert: err=%v confirm=%v draft=%q puts=%v", err, a.set.edit.confirm, a.set.edit.text["download.downloads_dir"], puts())
		}
		typeField(t, tt, locales.FieldDownloadsDirLabel(), "/draft-leave")
		tt.Key(0, ui.KeyEnter)
		tt.Key(0, ui.KeyEscape)
		_ = tt.Click(locales.NavHome())
		_ = tt.Click(locales.NavSettings())
		tt.Frame()
		if a.set.edit.confirm != nil || a.set.edit.text["download.downloads_dir"] != "/draft-leave" {
			t.Fatalf("nav re-enter: confirm=%v draft=%q", a.set.edit.confirm, a.set.edit.text["download.downloads_dir"])
		}
		_ = tt.Click(locales.ActionApplyEllipsis())
		a.Go(ScreenHome)
		tt.Frame()
		a.GoSettings("files")
		tt.Frame()
		if a.set.edit.confirm != nil || tt.HasText(locales.FieldConfirmFolderTitle()) {
			t.Fatalf("programmatic leave kept ghost confirm dialog")
		}
		typeField(t, tt, locales.FieldTempDirLabel(), "/new-scratch")
		dlIn, _ := tt.AccessByRole(ui.RoleTextField, locales.FieldDownloadsDirLabel())
		tt.ClickAt(dlIn.Bounds.Center())
		run(func() bool { tt.Frame(); return len(puts()) == 1 && !a.Store.Config.Saving["download.temp_dir"] })
		if puts()[0]["download"]["temp_dir"] != "/new-scratch" {
			t.Fatalf("normal blur PUT = %v", puts()[0])
		}
		assertZeroDiagnostics(t, tt, "settings-blur-confirm")
	})

	t.Run("standalone-choose-while-focused", func(t *testing.T) {
		sa, baseAct := newTestApp(mode.Settings{Mode: mode.Standalone})
		var pickedStart string
		var pickFn func(string)
		sa.Act = &folderPickActions{fakeActions: baseAct, onChoose: func(s string, p func(string)) { pickedStart, pickFn = s, p }}
		sa.GoSettings("files")
		sa.Store.Server.Read = time.Now()
		sa.Store.Config.Values = map[string]any{"download": map[string]any{"downloads_dir": "/music", "temp_dir": "/scratch"}}
		sa.Sync()
		stt := stillTester(sa.View, 1280, 1400)
		defer stt.Close()
		stt.Frame()
		typeField(t, stt, locales.FieldDownloadsDirLabel(), "/half")
		if err := stt.Click(locales.ActionChooseEllipsis()); err != nil || sa.set.edit.confirm != nil || pickedStart != "/half" || pickFn == nil {
			t.Fatalf("Choose while focused: err=%v confirm=%v start=%q", err, sa.set.edit.confirm, pickedStart)
		}
		pickFn("/chosen")
		stt.Frame()
		if !stt.HasText(locales.FieldConfirmFolderTitle()) || !stt.HasText("/chosen") {
			t.Fatalf("picked folder did not open confirm dialog")
		}
	})

	for _, tc := range []struct {
		name, section, key string
		field, btn         func() string
		draft              string
	}{
		{"proxy-test", "network", "catalog.proxy", locales.FieldCatalogProxyLabel, locales.ActionTest, "socks5://127.0.0.1:41111"},
		{"cdn-optimize", "network", "download.media_cdn_ip", locales.FieldMediaCDNIPLabel, locales.CdnOptTrigger, "192.0.2.77"},
		{"token-show", "account", "wrapper.token", locales.FieldRemoteWrapperTokenLabel, locales.ActionShow, "tok_half"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt, _, puts := editSettingsApp(t, tc.section)
			in := typeField(t, tt, tc.field(), tc.draft)
			for _, node := range tt.AccessAll() {
				if node.Role == ui.RoleButton && node.Name == tc.btn() && abs32(node.Bounds.Center().Y-in.Bounds.Center().Y) < 40 {
					tt.ClickAt(node.Bounds.Center())
					tt.Frame()
					switch tc.key {
					case "catalog.proxy":
						if a.Store.Config.Probes[tc.key].Value != tc.draft {
							t.Fatal("Test did not probe the edited proxy")
						}
					case "download.media_cdn_ip":
						if !a.set.CdnOptOpen || a.currentMediaCDNValue() != tc.draft {
							t.Fatal("Optimize did not open for the edited address")
						}
					case "wrapper.token":
						if _, ok := tt.AccessByRole(ui.RoleButton, locales.ActionHide()); !ok {
							t.Fatal("Show did not reveal the edited token")
						}
					}
					if a.Store.Config.Saving[tc.key] || len(puts()) != 0 || a.set.edit.text[tc.key] != tc.draft {
						t.Fatalf("%s blur-committed: puts=%v draft=%q", tc.name, puts(), a.set.edit.text[tc.key])
					}
					return
				}
			}
			t.Fatalf("missing button %q near %s", tc.btn(), tc.key)
		})
	}
}

func TestSettingsDisabledTakeoverClearAndNumberRevert(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("rate-limit-takeover-clear-and-lock", func(t *testing.T) {
		a, tt, run, puts := editSettingsApp(t, "account")
		setMaxRPS := func(v float64) {
			a.Store.Server.Wrapper.Remote.Limits.MaxRequestsPerSecond = v
			a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyServer})
			tt.Frame()
		}
		typeField(t, tt, locales.FieldWrapperRateLimitLabel(), "25")
		setMaxRPS(10)
		if in, _ := tt.AccessByRole(ui.RoleTextField, locales.FieldWrapperRateLimitLabel()); !in.Disabled || in.Value != "10" || len(puts()) != 0 || a.set.edit.text["wrapper.max_requests_per_second"] != "" {
			t.Fatalf("focused takeover: dis=%v val=%q puts=%v draft=%q", in.Disabled, in.Value, puts(), a.set.edit.text["wrapper.max_requests_per_second"])
		}
		setMaxRPS(0)
		a.set.edit.text["wrapper.max_requests_per_second"] = "99"
		a.set.edit.errs["wrapper.max_requests_per_second"] = locales.FieldRangeBetween(0, 1000)
		a.Sync()
		setMaxRPS(12)
		if in, _ := tt.AccessByRole(ui.RoleTextField, locales.FieldWrapperRateLimitLabel()); !in.Disabled || in.Value != "12" || a.set.edit.errs["wrapper.max_requests_per_second"] != "" || tt.HasText(locales.FieldRangeBetween(0, 1000)) {
			t.Fatalf("unfocused takeover: val=%q err=%q", in.Value, a.set.edit.errs["wrapper.max_requests_per_second"])
		}
		setMaxRPS(0)
		typeField(t, tt, locales.FieldWrapperRateLimitLabel(), "9999")
		tt.Key(0, ui.KeyEnter)
		typeField(t, tt, locales.FieldWrapperAddressLabel(), "https://unsaved.example.com")
		if err := tt.Click(locales.ActionClear()); err != nil {
			t.Fatalf("click Clear: %v", err)
		}
		run(func() bool { tt.Frame(); return len(puts()) == 1 && !a.Store.Config.Saving["wrapper.address"] })
		if got := puts(); len(got) != 1 || got[0]["wrapper"]["address"] != "" || a.set.edit.errs["wrapper.max_requests_per_second"] != "" {
			t.Fatalf("Clear state: puts=%v err=%q", got, a.set.edit.errs["wrapper.max_requests_per_second"])
		}
		typeField(t, tt, locales.FieldRemoteWrapperTokenLabel(), "tok_locked")
		a.Store.Config.LockedKeys = map[string]string{"wrapper.token": "env"}
		a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyConfig})
		tt.Frame()
		if a.set.edit.text["wrapper.token"] != "" || len(puts()) != 1 {
			t.Fatalf("locked token: draft=%q puts=%v", a.set.edit.text["wrapper.token"], puts())
		}
		assertZeroDiagnostics(t, tt, "settings-takeover-clear")
	})

	t.Run("locked-temp-dir-blocks-storage-move", func(t *testing.T) {
		a, tt := filesApp(t)
		defer tt.Close()
		bFalse := false
		a.Store.Config.LockedKeys = map[string]string{"download.temp_dir": "file"}
		a.Store.Server.System = &client.SystemInfo{
			Storage:         []client.Storage{{Name: "downloads_dir", Path: "/d/m", VolumeID: "v2"}, {Name: "temp_dir", Path: "/t", VolumeID: "v1"}},
			StorageRelation: &client.StorageRelation{SameVolume: &bFalse, SamePhysicalDisk: &bFalse, Recommendation: "cross_volume_untested", SuggestedTempDir: "/d/tmp"},
		}
		a.Sync()
		settleTester(tt)
		if _, ok := tt.AccessByRole(ui.RoleButton, locales.StorageActionMoveTemp()); ok {
			t.Fatalf("move button shown despite locked download.temp_dir")
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, locales.StorageActionTestSpeed()); !ok {
			t.Fatalf("read-only speed test disappeared under lock")
		}
		a.confirmMoveTempDir("/d/tmp")
		if a.set.edit.confirm != nil {
			t.Fatalf("confirmMoveTempDir bypassed lock")
		}
	})

	t.Run("invalid-number-kept-and-revertable", func(t *testing.T) {
		a, tt, run, puts := editSettingsApp(t, "jobs")
		before, _ := tt.AccessByRole(ui.RoleTextField, locales.FieldMaxJobsLabel())
		typeField(t, tt, locales.FieldMaxJobsLabel(), "9999")
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		after, _ := tt.AccessByRole(ui.RoleTextField, locales.FieldMaxJobsLabel())
		if after.Value != "9999" || before.Bounds.X+before.Bounds.W != after.Bounds.X+after.Bounds.W || len(puts()) != 0 {
			t.Fatalf("invalid number: val=%q right=%.1f->%.1f puts=%v", after.Value, before.Bounds.X+before.Bounds.W, after.Bounds.X+after.Bounds.W, puts())
		}
		_ = tt.Click(locales.ActionRevert())
		tt.Frame()
		if cur, _ := tt.AccessByRole(ui.RoleTextField, locales.FieldMaxJobsLabel()); cur.Value != "3" || a.set.edit.errs["download.max_running_jobs"] != "" {
			t.Fatalf("number Revert: val=%q err=%q", cur.Value, a.set.edit.errs["download.max_running_jobs"])
		}
		typeField(t, tt, locales.FieldMaxJobsLabel(), "9999")
		tt.Key(0, ui.KeyEnter)
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if cur, _ := tt.AccessByRole(ui.RoleTextField, locales.FieldMaxJobsLabel()); cur.Value != "3" {
			t.Fatalf("number Escape: val=%q", cur.Value)
		}
		typeField(t, tt, locales.FieldMaxJobsLabel(), "8")
		tt.Key(0, ui.KeyEnter)
		run(func() bool {
			tt.Frame()
			return len(puts()) == 1 && !a.Store.Config.Saving["download.max_running_jobs"]
		})
		if puts()[0]["download"]["max_running_jobs"] != float64(8) {
			t.Fatalf("corrected number PUT = %v", puts()[0])
		}
	})
}

func TestRuleAndHookDialogsBusyLock(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name, extraBtn string
		hasBack        bool
	}{
		{"rule", "", true},
		{"hook", "", true},
		{"hook-edit-replace", locales.ActionReplaceEllipsis(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var a *App
			var tt *ui.Tester
			var setBusy func(bool)
			var stillEditing, backOK func() bool
			if tc.name == "rule" {
				a, tt, _ = rulesApp(t)
				clickRule(t, tt, locales.RuleAddRule(), locales.RulePresetStripAlbumSuffix())
				setBusy = func(b bool) { a.RuleAsk.Busy, a.RuleAsk.Since = b, a.uiCtx().Now(); a.Sync() }
				stillEditing = func() bool { return a.sig.ruleOpen.Peek() && a.RuleAsk != nil && a.RuleAsk.Open && !a.RuleAsk.Picking }
				backOK = func() bool { return a.RuleAsk != nil && a.RuleAsk.Picking }
			} else {
				a, tt, _ = hooksApp(t)
				if tc.hasBack {
					clickRule(t, tt, locales.HookAddHook(), "ntfy")
				} else {
					clickRule(t, tt, "More actions for jellyfin", "Edit…")
				}
				setBusy = func(b bool) { a.HookAsk.Busy, a.HookAsk.Since = b, a.uiCtx().Now(); a.Sync() }
				stillEditing = func() bool {
					return a.sig.hookOpen.Peek() && a.HookAsk != nil && a.HookAsk.Open && !a.HookAsk.Replace && (!tc.hasBack || a.HookAsk.Preset == "ntfy")
				}
				backOK = func() bool { return a.HookAsk != nil && a.HookAsk.Preset == "" }
			}
			defer tt.Close()

			setBusy(true)
			tt.Frame()
			tt.Key(0, ui.KeyEscape)
			tt.ClickAt(ui.Point{X: 12, Y: 12})
			_ = tt.Click(locales.ActionCancel())
			if tc.hasBack {
				_ = tt.Click(locales.ActionBack())
			}
			if tc.extraBtn != "" {
				_ = tt.Click(tc.extraBtn)
			}
			tt.Frame()
			if !stillEditing() {
				t.Fatalf("%s dialog bypassed immediate busy lock", tc.name)
			}

			tt.Advance(statusDelay + 20*time.Millisecond)
			tt.Frame()
			if b, ok := tt.AccessByRole(ui.RoleButton, locales.ActionCancel()); !ok || !b.Disabled {
				t.Fatalf("%s Cancel not disabled after statusDelay", tc.name)
			}
			if tc.hasBack {
				if b, ok := tt.AccessByRole(ui.RoleButton, locales.ActionBack()); !ok || !b.Disabled {
					t.Fatalf("%s Back not disabled after statusDelay", tc.name)
				}
			}

			setBusy(false)
			tt.Frame()
			if tc.hasBack {
				if err := tt.Click(locales.ActionBack()); err != nil || !backOK() {
					t.Fatalf("%s idle Back failed: %v", tc.name, err)
				}
			}
			tt.Key(0, ui.KeyEscape)
			settleTester(tt)
			if a.sig.ruleOpen.Peek() || a.sig.hookOpen.Peek() {
				t.Fatalf("%s idle dialog did not close on Escape", tc.name)
			}
			assertZeroDiagnostics(t, tt, "busy-lock-"+tc.name)
		})
	}
}
