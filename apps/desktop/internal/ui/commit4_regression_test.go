package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/ui/ruleshooks"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/outputrule"
)

func TestRuleEditorConflictGuardDetectsExternalEditAndDelete(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _ := rulesApp(t)

	// Seed a saved rule and open it in the editor.
	r := client.Rule{
		ID:      "r-join",
		Name:    "Join Artists",
		Enabled: true,
		Match:   "all",
		Actions: []outputrule.Action{{Processor: outputrule.ProcessorJoin, Params: map[string]string{"separator": ", ", "apply_to": "both"}}},
	}
	a.Store.Server.Rules = &client.Rules{Rules: []client.Rule{r}}
	a.sig.revRules.Set(a.sig.revRules.Peek() + 1)
	tt.Frame()

	a.EditRule("r-join")
	tt.Frame()
	if a.RuleAsk == nil || a.RuleAsk.ConflictKind != "" {
		t.Fatalf("unexpected initial conflict state: %+v", a.RuleAsk)
	}

	// Simulate an external CLI update arriving via SSE.
	updated := r.Clone()
	updated.Actions[0].Params["separator"] = " / "
	a.Store.Server.Rules = &client.Rules{Rules: []client.Rule{updated}}
	a.sig.revRules.Set(a.sig.revRules.Peek() + 1)
	tt.Frame()

	if a.RuleAsk.ConflictKind != "changed" {
		t.Fatalf("conflictKind = %q, want changed", a.RuleAsk.ConflictKind)
	}
	if !tt.HasText(locales.EditorConflictChanged()) {
		t.Fatalf("missing conflict banner text; texts=%v", tt.Texts())
	}
	// Blind save must be blocked until Reload or Overwrite.
	a.saveRule(a.RuleAsk)
	if a.RuleAsk == nil || !a.RuleAsk.Open || a.RuleAsk.Busy {
		t.Fatal("saveRule should block blind overwrite when externally modified")
	}

	// Clicking Reload pulls the external separator into the editor and clears conflict.
	if err := tt.Click(locales.ActionReload()); err != nil {
		t.Fatalf("click Reload: %v", err)
	}
	tt.Frame()
	if a.RuleAsk.ConflictKind != "" || a.RuleAsk.Actions[0].Params["separator"] != " / " {
		t.Fatalf("after reload: conflict=%q separator=%q, want empty and ' / '", a.RuleAsk.ConflictKind, a.RuleAsk.Actions[0].Params["separator"])
	}

	// Simulate external CLI deletion arriving via SSE.
	a.Store.Server.Rules = &client.Rules{Rules: nil}
	a.sig.revRules.Set(a.sig.revRules.Peek() + 1)
	tt.Frame()
	if a.RuleAsk.ConflictKind != "deleted" {
		t.Fatalf("conflictKind = %q, want deleted", a.RuleAsk.ConflictKind)
	}
	if !tt.HasText(locales.EditorConflictDeleted()) {
		t.Fatalf("missing deleted conflict banner; texts=%v", tt.Texts())
	}
	a.saveRule(a.RuleAsk)
	if a.RuleAsk == nil || !a.RuleAsk.Open || a.RuleAsk.Busy {
		t.Fatal("saveRule should block silent resurrection of deleted rule")
	}
}

func TestHookEditorConflictGuardDetectsExternalEditAndDelete(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _ := hooksApp(t)

	entry, ok := a.hookEntryByName("jellyfin")
	if !ok {
		t.Fatal("missing jellyfin fixture hook")
	}
	a.openHookSheet(&entry, "")
	tt.Frame()
	if a.HookAsk == nil || a.HookAsk.ConflictKind != "" {
		t.Fatalf("unexpected initial hook conflict: %+v", a.HookAsk)
	}

	// External CLI edit adds job_failed to jellyfin hook via SSE.
	next := *a.Store.Server.Hooks
	next.Entries = append([]client.HookEntry(nil), next.Entries...)
	for i := range next.Entries {
		if next.Entries[i].Name == "jellyfin" {
			next.Entries[i].Events = []string{"job_finished", "job_failed"}
		}
	}
	a.Store.Server.Hooks = &next
	a.sig.revHooks.Set(a.sig.revHooks.Peek() + 1)
	tt.Frame()

	if a.HookAsk.ConflictKind != "changed" || !tt.HasText(locales.EditorConflictChanged()) {
		t.Fatalf("hook external edit not surfaced: conflict=%q texts=%v", a.HookAsk.ConflictKind, tt.Texts())
	}
	// Blind save is blocked.
	a.saveHook(a.HookAsk)
	if a.HookAsk == nil || !a.HookAsk.Open || a.HookAsk.Busy {
		t.Fatal("saveHook should block blind overwrite when externally modified")
	}
	// Reload picks up job_failed and clears conflict.
	if err := tt.Click(locales.ActionReload()); err != nil {
		t.Fatalf("click Reload: %v", err)
	}
	tt.Frame()
	if a.HookAsk.ConflictKind != "" || !a.HookAsk.Events["job_failed"] {
		t.Fatalf("reload did not refresh hook events: conflict=%q events=%v", a.HookAsk.ConflictKind, a.HookAsk.Events)
	}

	// External CLI delete sets conflictKind == "deleted".
	empty := *a.Store.Server.Hooks
	empty.Entries = nil
	a.Store.Server.Hooks = &empty
	a.sig.revHooks.Set(a.sig.revHooks.Peek() + 1)
	tt.Frame()
	if a.HookAsk.ConflictKind != "deleted" || !tt.HasText(locales.EditorConflictDeleted()) {
		t.Fatalf("hook external delete not surfaced: conflict=%q", a.HookAsk.ConflictKind)
	}
}

func TestRuleValidationLocalizesErrorsMapsFieldAndDisablesCopyJSON(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Localization + stripping Go/draft internals + pointer mapping + line/col.
	msg, fields := ruleshooks.LocalizeRuleError(errors.New(`rule "draft": /conditions/0/value: enter a value`), "")
	if msg != locales.RuleErrEnterValue() || strings.Contains(msg, "draft") || fields["cond:0:value"] != msg {
		t.Fatalf("enter a value -> (%q, %v)", msg, fields)
	}
	msg, fields = ruleshooks.LocalizeRuleError(errors.New(`rule "draft": /actions/0/params/pattern: error parsing regexp: missing closing ]`), "")
	if msg != locales.RuleErrInvalidRegex() || fields["action:0:pattern"] != msg {
		t.Fatalf("regex -> (%q, %v)", msg, fields)
	}
	msg, _ = ruleshooks.LocalizeRuleError(errors.New(`json: cannot unmarshal JSON object into Go outputrule.Document: unknown object member name "bogus"`), "")
	if msg != locales.RuleErrUnknownKey("bogus") || strings.Contains(msg, "outputrule.Document") {
		t.Fatalf("unknown member -> %q", msg)
	}
	msg, _ = ruleshooks.LocalizeRuleError(errors.New(`jsontext: unexpected EOF after offset 9`), "{\n  \"a\": ")
	if msg != locales.RuleErrSyntaxAt("2", "8") {
		t.Fatalf("syntax offset -> %q, want %q", msg, locales.RuleErrSyntaxAt("2", "8"))
	}

	// 2. Copy JSON button must be disabled when JSON is syntactically invalid.
	_, tt, _ := rulesApp(t)
	clickRule(t, tt, "Add rule", "Import JSON")
	pasteRule(t, tt, "{")
	copyBtn, ok := tt.AccessByRole(ui.RoleButton, locales.RuleCopyJSON())
	if !ok {
		t.Fatal("missing Copy JSON button")
	}
	if !copyBtn.Disabled {
		t.Fatal("Copy JSON button must be disabled when JSON is invalid")
	}
}

func TestHooksMasterSwitchDisabledNoticeShowsBannerAndEnableButton(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(mode.DefaultSettings())
	a.ensureSignals()
	a.Store.Server.HookPresets = []client.HookPreset{{ID: "notify", Name: "Notify"}}
	a.Store.Server.Hooks = &client.Hooks{
		Enabled: false,
		Entries: []client.HookEntry{{Name: "notify", Type: "webhook", Enabled: true}},
	}
	tt := stillTester(func() {
		ui.Column().Style().Children(func() { a.hookList() })
	}, 800, 480)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText(locales.HookMasterDisabledNotice()) {
		t.Fatalf("missing master-disabled warning banner; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find(locales.ActionEnableNow()); !ok {
		t.Fatalf("missing Enable quick button on disabled hooks banner; texts=%v", tt.Texts())
	}
}

func TestWallpaperURLValidationRejectsLocalPathsAndClearsStaleURL(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"", true},
		{"https://example.com/bg.jpg", true},
		{"http://192.168.1.5:8080/wall.png", true},
		{"/api/v1/themes/assets/" + strings.Repeat("a", 64) + ".png", true},
		{"/api/v1/themes/assets/abc", false},
		{"/api/v1/themes/assets/dir/file.png", false},
		{"/home/user/pic.png", false},
		{`C:\Users\me\bg.jpg`, false},
		{"file:///tmp/bg.png", false},
		{"data:image/png;base64,AAAA", false},
		{"not-a-url", false},
	} {
		if got := wallpaperui.IsValidWallpaperURL(tc.raw); got != tc.want {
			t.Fatalf("isValidWallpaperURL(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}

	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, _ := newTestApp(prefs)
	a.Screen = ScreenSettings
	a.Store.Conn.Phase = client.Live
	a.Store.Server.Read = time.Now()
	a.Store.Server.Health = &client.Health{Status: "ok"}
	ed := a.ensureThemeEditor()
	ed.open = true
	ed.bgModeSig.Set(1) // Custom image
	bg := ed.ensureBackground()
	bg.Mode = "image"
	bg.ImageURL = "http://127.0.0.1:1/old.jpg"
	ed.bgURLSig.Set("")

	tt := stillTester(a.View, 1280, 920)
	defer tt.Close()
	a.GoSettings("appearance")
	tt.Frame()

	// Exercise the real URL input OnChange handler with a local file path so
	// stale ImageURL is cleared and validation error renders deterministically
	// without issuing live external network requests.
	if err := tt.Click(locales.SettingsThemeImageURLPlaceholder()); err != nil {
		t.Fatalf("focus wallpaper URL input: %v", err)
	}
	tt.Type("/etc/passwd")
	tt.Frame()
	if got := ed.draft.Background.ImageURL; got != "" {
		t.Fatalf("stale ImageURL was not cleared on invalid input: got %q, want empty", got)
	}
	if !tt.HasText(locales.SettingsThemeInvalidURL()) {
		t.Fatalf("wallpaper URL error not shown in Theme Studio; texts=%v", tt.Texts())
	}
}
