package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/region"
	"amdl/apps/desktop/internal/ui/ruleshooks"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/outputrule"
)

func resetTestLocale() {
	rst := stillTester(func() {}, 10, 10)
	rst.SetLocale("")
	rst.Close()
}

func setTestLocale(t *testing.T, tag string) {
	t.Helper()
	resetTestLocale()
	t.Setenv("MYGO_LOCALE", tag)
	t.Cleanup(resetTestLocale)
}

func TestLocaleHotSwitchUpdatesScreens(t *testing.T) {
	a, _ := newTestApp(mode.Settings{Mode: mode.Remote, RemoteURL: "http://nas:18570"})
	a.Screen = ScreenQueue
	tt := stillTester(a.View, 1280, 800)
	t.Cleanup(func() { tt.SetLocale("") })

	check := func(tag, wantNavHome, wantNavSettings, wantConnecting string) {
		t.Helper()
		setTestLocale(t, tag)
		a.ClearTextCache()
		tt.SetLocale(tag)
		tt.Frame()
		if !tt.HasText(wantNavHome) || !tt.HasText(wantNavSettings) || !tt.HasText(wantConnecting) {
			t.Fatalf("locale %q: expected %q, %q, %q in %q", tag, wantNavHome, wantNavSettings, wantConnecting, tt.Texts())
		}
	}

	check("en", "Home", "Settings", "Connecting…")
	check("zh-Hans", "主页", "设置", "连接中…")
	check("zh-Hant", "首頁", "設定", "連線中…")
	check("ja", "ホーム", "設定", "接続中…")

	// Switch to Settings -> Quality/Appearance and verify dynamic nav & fields update live.
	a.GoSettings("appearance")
	setTestLocale(t, "zh-Hans")
	a.ClearTextCache()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText("通用") || !tt.HasText("语言") || !tt.HasText("跟随系统") {
		t.Fatalf("zh-Hans appearance missing expected strings: %q", tt.Texts())
	}

	setTestLocale(t, "ja")
	a.ClearTextCache()
	tt.SetLocale("ja")
	tt.Frame()
	if !tt.HasText("一般") || !tt.HasText("言語") || !tt.HasText("システムに従う") {
		t.Fatalf("ja appearance missing expected strings: %q", tt.Texts())
	}

	// Verify pseudo-locale transforms UI copy via MyGo's built-in en-XA.
	setTestLocale(t, "en-XA")
	a.ClearTextCache()
	tt.SetLocale("en-XA")
	tt.Frame()
	if !i18n.IsPseudo(locales.Current()) {
		t.Fatalf("expected pseudo locale active, got %q", locales.Current())
	}
	foundPseudo := false
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
			foundPseudo = true
			break
		}
	}
	if !foundPseudo {
		t.Fatalf("en-XA produced no pseudo-localized text: %q", tt.Texts())
	}

	// Restore source English.
	setTestLocale(t, "en")
	a.ClearTextCache()
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("General") || !tt.HasText("Language") || !tt.HasText("Follow system") {
		t.Fatalf("en appearance missing expected strings after restore: %q", tt.Texts())
	}
}

func TestLanguageSelectorUpdatesLocale(t *testing.T) {
	a, act := newTestApp(remoteSettings())
	a.GoSettings("appearance")
	tt := stillTester(a.View, 1280, 800)
	tt.Frame()

	if !tt.HasText("Language") || !tt.HasText("Follow system") {
		t.Fatalf("appearance missing Language selector: %q", tt.Texts())
	}
	if err := tt.Click("Follow system"); err != nil {
		t.Fatalf("could not open Language select: %v; texts=%q", err, tt.Texts())
	}
	if !tt.HasText("简体中文") || !tt.HasText("繁體中文") || !tt.HasText("日本語") || !tt.HasText("English") {
		t.Fatalf("language popup missing autonyms: %q", tt.Texts())
	}
	if err := tt.Click("日本語"); err != nil {
		t.Fatalf("could not pick 日本語 from Language select: %v", err)
	}
	if act.chosenLocale != "ja" {
		t.Fatalf("chosenLocale = %q, want %q", act.chosenLocale, "ja")
	}

	// Regional variants reported by MyGo (e.g. zh-CN, zh-TW, ja-JP, en-US) and
	// pseudo-locales should resolve to their matching option instead of showing
	// "Follow system".
	for _, tc := range []struct {
		chosen string
		want   string
	}{
		{chosen: "zh-CN", want: "简体中文"},
		{chosen: "zh-Hans-CN", want: "简体中文"},
		{chosen: "zh-TW", want: "繁體中文"},
		{chosen: "zh-Hant-HK", want: "繁體中文"},
		{chosen: "ja-JP", want: "日本語"},
		{chosen: "en-US", want: "English"},
		{chosen: "en-XA", want: "en-XA"},
	} {
		act.chosenLocale = tc.chosen
		a.Sync()
		tt.Frame()
		if !tt.HasText(tc.want) {
			t.Fatalf("chosenLocale %q: expected %q in %q", tc.chosen, tc.want, tt.Texts())
		}
		if tt.HasText("Follow system") {
			t.Fatalf("chosenLocale %q unexpectedly showed Follow system in %q", tc.chosen, tt.Texts())
		}
	}
}

func TestRegionNameLocalized(t *testing.T) {
	setTestLocale(t, "en")
	if got := region.Name("us"); got != "United States" {
		t.Fatalf("en region.Name(us) = %q, want United States", got)
	}
	setTestLocale(t, "zh-Hans")
	if got := region.Name("jp"); got == "Japan" || got == "" {
		t.Fatalf("zh-Hans region.Name(jp) = %q, want localized Chinese name", got)
	}
	setTestLocale(t, "ja")
	if got := region.Name("us"); got == "United States" || got == "" {
		t.Fatalf("ja region.Name(us) = %q, want localized Japanese name", got)
	}
	setTestLocale(t, "en")
}

func TestRuleConditionLabelFollowsEditorLocale(t *testing.T) {
	ui.TakeTurn(t)
	for _, loc := range locales.Supported {
		t.Run(loc, func(t *testing.T) {
			setTestLocale(t, loc)
			got := ruleshooks.RuleConditionLabel("album_id")
			if (loc == "en" && got != "Album ID") || (loc != "en" && (got == "" || got == "Album ID")) {
				t.Errorf("[%s] ruleConditionLabel(album_id) = %q", loc, got)
			}
			a, _ := newTestApp(remoteSettings())
			a.GoSettings("rules")
			a.openRuleSheet(&client.Rule{
				ID: "r-album-id", Name: "Album ID check",
				Conditions: []outputrule.Condition{{Field: "album_id", Op: "eq", Value: "1440857781"}},
			}, "")
			tt := stillTester(a.View, 1280, 800)
			defer func() { tt.SetLocale(""); tt.Close() }()
			tt.SetLocale(loc)
			tt.Frame()
			if !tt.HasText(got) {
				t.Errorf("[%s] rule editor missing condition label %q", loc, got)
			}
		})
	}
}

func TestLocaleCleanupOrderIndependence(t *testing.T) {
	ui.TakeTurn(t)
	// Subtest 1 simulates a test that switches UI locale via Tester.SetLocale
	// alongside setTestLocale without calling SetLocale("") itself.
	t.Run("set-test-locale-cleans-tester-override", func(t *testing.T) {
		setTestLocale(t, "ja")
		tt := stillTester(func() { ui.Text(locales.NavHome()) }, 200, 40)
		tt.SetLocale("ja")
		tt.Frame()
		tt.Close()
		if got := locales.Current(); got != "ja" {
			t.Fatalf("inside subtest locales.Current() = %q, want ja", got)
		}
	})
	// After subtest cleanup, process-wide locale must follow MYGO_LOCALE again
	// instead of remaining stuck on "ja" or "en".
	t.Run("subsequent-test-sees-MYGO_LOCALE", func(t *testing.T) {
		t.Setenv("MYGO_LOCALE", "zh-Hans")
		if got := locales.Current(); got != "zh-Hans" {
			t.Fatalf("leaked locale override after setTestLocale cleanup: got %q, want zh-Hans", got)
		}
		if got := region.Name("jp"); got == "Japan" || got == "" {
			t.Fatalf("zh-Hans region.Name(jp) = %q, want localized Chinese name", got)
		}
	})
}
