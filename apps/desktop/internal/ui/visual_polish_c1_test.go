package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	cloudui "amdl/apps/desktop/internal/ui/cloud"
	"amdl/apps/desktop/internal/ui/ruleshooks"
	settingsui "amdl/apps/desktop/internal/ui/settings"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/hookpreset"
	"amdl/internal/progress"
)

func withTestLocale(t *testing.T, tag string) {
	t.Helper()
	tt := stillTester(func() {}, 10, 10)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale(tag)
}

func TestCommit1HooksLocalizationErrorsAndCheckedA11y(t *testing.T) {
	ui.TakeTurn(t)
	withTestLocale(t, "zh-Hans")

	for _, p := range hookpreset.All {
		cp := client.HookPreset{ID: p.ID, Name: p.Name, Kind: string(p.Kind)}
		for _, f := range p.Fields {
			cp.Fields = append(cp.Fields, client.HookField{
				Key: f.Key, Label: f.Label, Placeholder: f.Placeholder, Default: f.Default,
				Secret: f.Secret, Optional: f.Optional, Multiline: f.Multiline, Choices: f.Choices,
			})
		}
		if p.ID == "custom" && ruleshooks.HookPresetName(cp) != "自定义" {
			t.Fatalf("custom preset name = %q, want 自定义", ruleshooks.HookPresetName(cp))
		}
		for _, f := range cp.Fields {
			lbl := ruleshooks.HookFieldLabel(cp.ID, f)
			if lbl == "" || (p.ID == "custom" && (lbl == "Address" || lbl == "Method" || lbl == "Header" || lbl == "Signing secret" || lbl == "Body")) {
				t.Errorf("preset %s field %s leaked English label %q", p.ID, f.Key, lbl)
			}
		}
	}

	plex, _ := hookpreset.Find("plex")
	cpPlex := client.HookPreset{ID: plex.ID, Name: plex.Name, Kind: string(plex.Kind)}
	for _, f := range plex.Fields {
		cpPlex.Fields = append(cpPlex.Fields, client.HookField{Key: f.Key, Label: f.Label, Placeholder: f.Placeholder})
	}
	if got := ruleshooks.LocalizeHookError(cpPlex, "Server is needed"); got != "请填写服务器地址" {
		t.Errorf("localizeHookError(Server is needed) = %q", got)
	}
	if got := ruleshooks.LocalizeHookError(cpPlex, "Library section ID must be digits only"); got != "资料库分区 ID 只能包含数字" {
		t.Errorf("localizeHookError(plex digits) = %q", got)
	}
	if got := ruleshooks.LocalizeHookTestError("unexpected status 502"); got != "返回状态码 HTTP 502" {
		t.Errorf("localizeHookTestError(502) = %q", got)
	}

	// choiceChip exposes a11y Checked state.
	on := ui.NewSignal(true)
	tt := stillTester(func() {
		ruleshooks.ChoiceChip("chip-a", "完成时", on.Get, func() { on.Set(!on.Peek()) })
	}, 240, 80)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale("zh-Hans")
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleToggleButton, "完成时")
	if !ok || !btn.Checked {
		t.Fatalf("choiceChip a11y Checked = %v (found=%v), want true", btn.Checked, ok)
	}
}

func TestCommit1UnresolvedQueueSubtitleAndZeroProgressFailedBar(t *testing.T) {
	ui.TakeTurn(t)
	withTestLocale(t, "zh-Hans")

	j := &store.Job{Job: domain.Job{Type: "album", Status: domain.JobFailed}}
	if got := j.By(); got != "专辑" {
		t.Errorf("unresolved album By() = %q, want 专辑", got)
	}
	if got := rowSubtitle(j); got != "专辑" {
		t.Errorf("unresolved album rowSubtitle = %q, want 专辑", got)
	}
	jp := &store.Job{Job: domain.Job{Type: "playlist", Status: domain.JobRunning}}
	if got := rowSubtitle(jp); got != "歌单" {
		t.Errorf("unresolved playlist rowSubtitle = %q, want 歌单", got)
	}
	al := outcomeCountsBar(0, 0, 0, 0, 0, true, progress.Album{})
	if len(al.Runs) != 0 || al.Done != 0 {
		t.Errorf("0-track failed job must not paint 100%% full red bar: %+v", al)
	}
}

func TestCommit1ManualZeroTrackMigrationAndRemoteSubtitle(t *testing.T) {
	ui.TakeTurn(t)
	setTestLocale(t, "zh-Hans")

	s := remoteSettings()
	a, act := newTestApp(s)
	act.localCreds = false
	a.Store.Server.Read = time.Now()
	a.Store.Upgrades.Loaded = true
	a.Store.Upgrades.Tools = []client.UpgradeTool{{
		ID:    client.UpgradeToolFaststartM4A,
		State: client.UpgradeStateIdle,
		Probe: &client.UpgradeProbeSummary{Scanned: 0, Actionable: 0, Compliant: 0, Scope: client.UpgradeScopeDB},
	}}

	// Remote/Wasm Settings -> Migrations must not claim local legacy account import.
	a.GoSettings("migrations")
	tt := stillTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if tt.HasText("本地导入旧版账号") {
		t.Fatalf("remote/wasm migrations subtitle leaked local import copy: %q", tt.Texts())
	}
	if !tt.HasText(locales.SettingsMigrationsRemoteSub()) {
		t.Fatalf("missing remote migrations subtitle %q in %q", locales.SettingsMigrationsRemoteSub(), tt.Texts())
	}

	// Manually opened 0-track Faststart guide uses honest title, empty copy, and "完成" (not "欢迎升级" / "黄金格式" / "进入 AMDL").
	a.OpenUpgradeToolGuide(client.UpgradeToolFaststartM4A, false)
	tt.Frame()
	for _, forbidden := range []string{"欢迎升级", "黄金格式", "进入 AMDL"} {
		if tt.HasText(forbidden) {
			t.Errorf("manual 0-track guide must not show %q: %q", forbidden, tt.Texts())
		}
	}
	if !tt.HasText(locales.UpgradeFaststartEmptySub()) || !tt.HasText(locales.ActionDone()) {
		t.Errorf("expected empty-library copy & Done button: %q", tt.Texts())
	}
}

func TestCommit1ThemeColorWellAndVeilCopy(t *testing.T) {
	ui.TakeTurn(t)
	setTestLocale(t, "zh-Hans")

	col := ui.NewSignal(style.Hex("#3d58e0"))
	tt := stillTester(func() {
		settingsui.ThemeColorWell(col, "强调色", nil)
	}, 400, 480)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if err := tt.Click("强调色"); err != nil {
		t.Fatalf("open themeColorWell: %v", err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleSlider, "色相"); !ok {
		t.Errorf("missing localized Hue slider (色相)")
	}
	if _, ok := tt.AccessByRole(ui.RoleSlider, "不透明度"); !ok {
		t.Errorf("missing localized Opacity slider (不透明度)")
	}
	if _, ok := tt.AccessByRole(ui.RoleSlider, "Hue"); ok {
		t.Errorf("color picker leaked English Hue label")
	}
	if _, ok := tt.AccessByRole(ui.RoleSlider, "Opacity"); ok {
		t.Errorf("color picker leaked English Opacity label")
	}
}

func TestCommit1CrossSurfaceFormattingAndLocaleFixes(t *testing.T) {
	ui.TakeTurn(t)

	locTT := stillTester(func() {}, 10, 10)
	t.Cleanup(locTT.Close)
	t.Cleanup(func() { locTT.SetLocale("") })

	locTT.SetLocale("zh-Hant")
	if got := locales.PlayerPronunciation(); got != "音譯" {
		t.Errorf("zh-Hant PlayerPronunciation = %q, want 音譯", got)
	}
	locTT.SetLocale("ja")
	if got := locales.LibrarySyncedAgo("たった今"); got != "たった今に同期" {
		t.Errorf("ja LibrarySyncedAgo = %q, want たった今に同期", got)
	}
	if got := cloudui.CloudAccountLabel(client.Account{ID: "a1", Name: "user@example.com", Region: "jp"}); !strings.Contains(got, "日本") {
		t.Errorf("ja cloudAccountLabel = %q, want localized 日本", got)
	}

	s := mode.DefaultSettings()
	s.Mode = mode.Remote
	a, _ := newTestApp(s)
	a.OpenSetup(mode.Remote)
	a.Sync()
	tt := stillTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale("en")
	tt.Frame()
	if tt.HasText("192.168.3.5") {
		t.Fatalf("setup remote leaked private LAN IP placeholder: %q", tt.Texts())
	}
}
