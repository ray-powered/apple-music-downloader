package ui

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/internal/ui/ruleshooks"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/outputrule"
)

func rulesApp(t *testing.T) (*App, *ui.Tester, func(until func() bool)) {
	t.Helper()
	a, run := demoApp(t)
	a.GoSettings("rules")
	tt := stillTester(a.View, 1280, 900)
	run(func() bool { return a.Store.Server.Rules != nil && len(a.Store.Server.RuleCatalog) > 0 })
	for range 4 {
		tt.Frame()
	}
	return a, tt, run
}

func ruleByIDInStore(a *App, id string) (client.Rule, bool) {
	rs := a.Store.Server.Rules
	if rs == nil {
		return client.Rule{}, false
	}
	i := slices.IndexFunc(rs.Rules, func(r client.Rule) bool { return r.ID == id })
	if i < 0 {
		return client.Rule{}, false
	}
	return rs.Rules[i], true
}

func TestProcessingRulesAddPreviewReorderAndToggle(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, run := rulesApp(t)

	// The same add button owns creation with zero or more saved rules.
	// Scope the check to the rules section (before the next section, Jobs) because
	// Appearance further down the Settings page has its own "Import JSON" button.
	checkList := func() {
		t.Helper()
		nextSection, ok := tt.Find("Active jobs")
		if !ok {
			t.Fatal(`missing following section anchor "Active jobs"`)
		}
		for _, label := range []string{"Custom rule", "Import JSON", "Copy AI prompt", "AI guide"} {
			if r, found := tt.Find(label); found && r.Y < nextSection.Y {
				t.Fatalf("creation shortcut %q leaked onto the rules list (y=%.1f < jobs y=%.1f)", label, r.Y, nextSection.Y)
			}
		}
	}
	checkList()
	clickRule(t, tt, "Add rule", "Remove - Single / - EP from albums")
	if !tt.HasText("Artist Name/Midnight") || !tt.HasText("Artist Name/Midnight [1440857781]") {
		t.Fatalf("live preview missing stripped folder or collision folder: %q", tt.Texts())
	}
	if err := tt.Click("Add"); err != nil {
		t.Fatalf("click Add: %v", err)
	}
	run(func() bool { _, ok := ruleByIDInStore(a, "strip-album-suffix"); return ok })
	tt.Frame()

	// Section now displays the saved rule and the inline collision hint.
	const collisionHint = "Same-name albums auto-append [AlbumId] to avoid folder collisions."
	if !tt.HasText(collisionHint) {
		t.Errorf("missing collision hint after adding path-modifying rule: %q", tt.Texts())
	}

	// Reorder the date rule above the album rule.
	checkList()
	clickRule(t, tt, "Add rule", "Keep only the year in DATE")
	if tt.HasText("Artist Name/Midnight [1440857781]") {
		t.Fatal("saved rule unexpectedly included by default")
	}
	clickRule(t, tt, "All rules")
	if !tt.HasText("Artist Name/Midnight [1440857781]") {
		t.Fatal("combined preview omitted saved cleanup")
	}
	clickRule(t, tt, "This rule")
	if tt.HasText("Artist Name/Midnight [1440857781]") {
		t.Fatal("isolated preview retained saved cleanup")
	}
	if !tt.HasText("2026") {
		t.Errorf("live preview missing YYYY date output: %q", tt.Texts())
	}
	if err := tt.Click("Add"); err != nil {
		t.Fatalf("click Add second rule: %v", err)
	}
	run(func() bool { _, ok := ruleByIDInStore(a, "format-date-tag"); return ok })
	tt.Frame()

	// Move second rule up.
	if err := tt.Click("Move Keep only the year in DATE up"); err != nil {
		t.Fatalf("move rule up: %v in %q", err, tt.Texts())
	}
	run(func() bool {
		rs := a.Store.Server.Rules
		return rs != nil && len(rs.Rules) == 2 && rs.Rules[0].ID == "format-date-tag"
	})
	tt.Frame()

	// Disabling the album rule clears the collision hint.
	clickRule(t, tt, "Remove - Single / - EP from albums on")
	run(func() bool {
		r, ok := ruleByIDInStore(a, "strip-album-suffix")
		return ok && !r.Enabled
	})
	a.Sync()
	tt.Frame()
	if tt.HasText(collisionHint) {
		t.Error("collision hint stayed visible after disabling album rule")
	}
	r, _ := ruleByIDInStore(a, "strip-album-suffix")
	if len(r.Actions) != 1 || r.Actions[0].Processor != outputrule.ProcessorTextReplace || r.Enabled {
		t.Fatalf("expected strip-album-suffix disabled, got %+v", r)
	}
}

func TestRuleFilenamePresetKeepsTagScopeOptIn(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, run := rulesApp(t)
	clickRule(t, tt, "Add rule", "Remove (feat. …) from filenames")
	// The settings behind the sheet also contain TITLE in the tag grid.
	previewRows := func() []string {
		t.Helper()
		texts := tt.Texts()
		start := slices.IndexFunc(texts, func(s string) bool {
			return strings.EqualFold(s, locales.RulePreviewHeading())
		})
		if start < 0 {
			t.Fatal("missing live preview")
		}
		return texts[start+1:]
	}
	rows := previewRows()
	if !slices.Contains(rows, "01. Midnight (feat. Luna).m4a") || !slices.Contains(rows, "01. Midnight.m4a") || slices.Contains(rows, "TITLE") {
		t.Fatalf("expected only a filename change: %q", rows)
	}
	clickRule(t, tt, "Tags only")
	rows = previewRows()
	if !slices.Contains(rows, "TITLE") || slices.Contains(rows, "01. Midnight.m4a") {
		t.Fatalf("editing scope did not update the preview: %q", rows)
	}
	clickRule(t, tt, "Back", "Remove (feat. …) from filenames", "Add")
	run(func() bool { _, ok := ruleByIDInStore(a, "hide-featured-artist"); return ok })
	saved, _ := ruleByIDInStore(a, "hide-featured-artist")
	if len(saved.Actions) != 1 || saved.Actions[0].Params["apply_to"] != outputrule.ApplyPaths {
		t.Fatalf("an abandoned edit changed the preset: %+v", saved)
	}
}

func TestProcessingRulesSmallWindowZeroJitterAndRenameLabels(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	a.GoSettings("rules")
	tt := stillTester(a.View, 1280, 560)
	run(func() bool { return a.Store.Server.Rules != nil && len(a.Store.Server.RuleCatalog) > 0 })
	for range 4 {
		tt.Frame()
	}

	// Open Text replace in a compact 1280x560 window: Add button must remain inside
	// the viewport and clickable, and changing pattern text must not vertically jump it.
	for _, label := range []string{"Add rule", "Custom rule", "Add action", "Text replace"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
	}
	tt.Frame()
	addBefore, ok := tt.Find("Add")
	if !ok {
		t.Fatalf("Add button not found in 1280x560 sheet")
	}
	if addBefore.Y+addBefore.H > 560 {
		t.Fatalf("Add button clipped outside 1280x560 viewport: rect=%+v", addBefore)
	}

	// Mutate pattern from non-matching to matching; fixed-height preview keeps Add Y steady.
	a.RuleAsk.Actions[0].Params["pattern"] = " - Single"
	a.Sync()
	tt.Frame()
	addAfter, ok := tt.Find("Add")
	if !ok {
		t.Fatalf("Add button missing after preview update")
	}
	if addAfter.Y != addBefore.Y {
		t.Fatalf("Add button jumped vertically on preview change: before=%.1f after=%.1f", addBefore.Y, addAfter.Y)
	}

	// Click Add cleanly in 1280x560.
	if err := tt.Click("Add"); err != nil {
		t.Fatalf("click Add in 1280x560: %v", err)
	}
	run(func() bool { _, ok := ruleByIDInStore(a, "rule"); return ok })
	tt.Frame()

	// Rename the rule and verify accessibility labels update to the new name.
	newName := "Clean Single"
	a.Store.PutRule("rule", client.RuleWrite{Name: &newName}, func(string) {})
	run(func() bool {
		r, ok := ruleByIDInStore(a, "rule")
		return ok && r.Name == newName
	})
	a.Sync()
	tt.Frame()
	if _, ok := tt.Find("Clean Single on"); !ok {
		t.Errorf("switch accessibility label did not update after rename")
	}
	if _, ok := tt.Find("More actions for Clean Single"); !ok {
		t.Errorf("more-actions accessibility label did not update after rename")
	}
}

func TestRuleEditorCustomRoundtrip(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, run := rulesApp(t)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v, menu %v, text %v", label, err, tt.Menu(), tt.Texts())
		}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
	}
	click("Add rule")
	click("Custom rule")
	click("Add condition")
	click("Value")
	tt.Type("Single")
	tt.Frame()
	click("Add action")
	click("Join list")
	click("Add action")
	click("Set value")
	click("Template")
	tt.Type("{album} [{release_year}]")
	tt.Frame()
	click("Move Set value up")
	click("Add")
	run(func() bool { _, ok := ruleByIDInStore(a, "rule"); return ok })
	r, _ := ruleByIDInStore(a, "rule")
	if len(r.Conditions) != 1 || r.Conditions[0].Value != "Single" || len(r.Actions) != 2 || r.Actions[0].Processor != outputrule.ProcessorSet || r.Actions[1].Params["separator"] != "; " {
		t.Fatalf("saved custom rule lost order or whitespace: %+v", r)
	}
	tt.Frame()
	a.EditRule(r.ID)
	tt.Frame()
	click("Remove · Conditions 1")
	click("Remove · Join list")
	if len(r.Actions) != 2 || r.Actions[0].Processor != outputrule.ProcessorSet || r.Actions[1].Params["separator"] != "; " || r.Conditions[0].Value != "Single" {
		t.Fatal("editing draft mutated saved rule")
	}
	click("Save")
	run(func() bool {
		r, ok := ruleByIDInStore(a, "rule")
		return ok && len(r.Conditions) == 0 && len(r.Actions) == 1
	})
}

func TestRuleSwitchTargetAndStage(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _ := rulesApp(t)
	clickRule(t, tt, "Add rule", "Multi-artist separator", "Add action", "Text replace", "Pattern")
	tt.Type(" - EP")
	tt.Frame()
	clickRule(t, tt, "Named tag")
	// The tag step is now last. Reveal its final input above the sheet footer.
	tt.Scroll(ui.Point{X: 480, Y: 520}, 0, 150)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	clickRule(t, tt, "Tag key")
	tt.Type("CREDITS")
	tt.Frame()
	check, err := a.RuleAsk.Check()
	if err != nil {
		t.Fatal(err)
	}
	joins := check.Document.Actions[1]
	if joins.Processor != "join" || joins.Params["source"] != "artist" || joins.Params["tag_key"] != "CREDITS" || joins.Params["apply_to"] != "" {
		t.Fatalf("wrong tag action after switching targets: %+v", check.Document.Actions)
	}
	clickRule(t, tt, "In place")
	check, err = a.RuleAsk.Check()
	if err != nil || check.Document.Actions[1].Params["tag_key"] != "" || check.Document.Actions[1].Params["targets"] != "artist,album_artist" {
		t.Fatalf("switching back left inactive parameters: %+v %v", check.Document.Actions, err)
	}
	clickRule(t, tt, "Named tag")
	check, err = a.RuleAsk.Check()
	if err != nil || check.Document.Actions[1].Params["tag_key"] != "CREDITS" {
		t.Fatalf("switching targets lost the tag draft: %+v %v", check.Document.Actions, err)
	}
}

func TestRuleTargetKeepsSeparatorAndIncompleteDraftLocal(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _ := rulesApp(t)
	clickRule(t, tt, "Add rule", "Multi-artist separator")
	before, ok := tt.Find("Separator")
	if !ok {
		t.Fatal("separator not found")
	}
	clickRule(t, tt, "Named tag")
	if after, ok := tt.Find("Separator"); !ok || before != after {
		t.Fatalf("separator moved when switching destinations: %v -> %v", before, after)
	}
	v := a.RuleAsk.Validate()
	if !v.Empty || v.Summary.Detail != "" || v.Result.Verified {
		t.Fatalf("unfinished form was submitted for checking: %+v", v.Summary)
	}
	clickRule(t, tt, "JSON")
	v = a.RuleAsk.Validate()
	if !v.Summary.Invalid || !strings.Contains(v.Summary.Detail, "/actions/0/params/tag_key") {
		t.Fatalf("JSON editor lost the error position: %+v", v.Summary)
	}
}

func TestRuleTemplateInsertionAndPreview(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _ := rulesApp(t)
	a.Store.Config.Values["download"].(map[string]any)["library_path_format"] = "my library/{AlbumName}/{SongName}"
	a.Sync()
	tt.Frame()
	clickRule(t, tt, "Add rule", "Custom rule", "Add action", "Set value", "Template")
	tt.Type("{album} - ")
	tt.Frame()
	clickRule(t, tt, "Insert variable", "{release_year}")
	pattern := a.RuleAsk.Actions[0].Params["template"]
	if pattern != "{album} - {release_year}" {
		t.Fatalf("insertion lost existing pattern: %q", pattern)
	}
	if !tt.HasText("my library/Midnight - Single - 2026") {
		t.Fatalf("preview did not use saved path format and current template: %v", tt.Texts())
	}
}

func clickRule(t *testing.T, tt *ui.Tester, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q failed, menu %v: %.200v", label, tt.Menu(), err)
		}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
	}
}

func pasteRule(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	clickRule(t, tt, "Paste one rule or a JSON code block")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.SetClipboard(text)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
}

const duoRuleJSON = `{
  "version":1,
  "name":"Duo",
  "actions":[{"processor":"join","params":{"field":"source","separator":"; ","targets":"artist,album_artist","apply_to":"both"}}],
  "tests":[{"name":"Duo","input":{"artist":"A & B","artists":["A","B"]},"expect":{"tags":{"ARTIST":"A; B"}}}]
}`

func TestRuleJSONImportAndCheck(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, run := rulesApp(t)
	clickRule(t, tt, "Add rule", "Import JSON")
	pasteRule(t, tt, "{")
	clickRule(t, tt, "Visual", "Add")
	if d := a.RuleAsk; d == nil || d.Busy || !d.JsonMode || d.Text.Peek() != "{" || d.Err == "" {
		t.Fatalf("invalid document lost on visual switch: %+v", d)
	}
	pasteRule(t, tt, strings.Replace(duoRuleJSON, "A; B", "A | B", 1))
	if !tt.HasText("Tests failed · 0/1") {
		t.Fatalf("missing failed result, text %q, summary %+v", a.RuleAsk.Text.Peek(), ruleshooks.SummarizeRuleCheck(a.RuleAsk.Check()))
	}
	clickRule(t, tt, "Copy differences", "Add")
	if d := a.RuleAsk; d == nil || d.Busy || len(a.Store.Server.Rules.Rules) != 0 || !strings.Contains(tt.Clipboard(), "A; B") || !strings.Contains(tt.Clipboard(), "A | B") {
		t.Fatalf("failed test submitted or incomplete diff: %q", tt.Clipboard())
	}
	fenced := "```json\n" + duoRuleJSON + "\n```"
	pasteRule(t, tt, fenced)
	if !tt.HasText("Tests passed · 1/1") {
		t.Fatalf("missing verified result: %+v", ruleshooks.SummarizeRuleCheck(a.RuleAsk.Check()))
	}
	tt.FailClipboard(errors.New("clipboard blocked"))
	clickRule(t, tt, "Copy JSON")
	if d := a.RuleAsk; d.Err != "clipboard blocked" || d.Text.Peek() != fenced {
		t.Fatalf("clipboard error did not preserve source: %+v", d)
	}
	tt.FailClipboard(nil)
	clickRule(t, tt, "Copy JSON")
	if !strings.HasPrefix(tt.Clipboard(), "{") || !strings.Contains(tt.Clipboard(), `"tests"`) {
		t.Fatalf("copy from JSON draft retained code fence or dropped tests: %q", tt.Clipboard())
	}
	clickRule(t, tt, "Visual", "JSON")
	if d := a.RuleAsk; !d.JsonMode || len(d.Tests) != 1 || len(d.Actions) != 1 || d.Actions[0].Params["separator"] != "; " || !strings.Contains(d.Text.Peek(), `"tests"`) {
		t.Fatalf("lost test or separator on roundtrip: %+v", d)
	}
	clickRule(t, tt, "Add")
	run(func() bool { _, ok := ruleByIDInStore(a, "rule"); return ok })
	r, _ := ruleByIDInStore(a, "rule")
	if len(r.Tests) != 1 || r.Actions[0].Params["separator"] != "; " {
		t.Fatalf("wrong saved rule: %+v", r)
	}
}

func TestRulePromptFollowsAppLanguage(t *testing.T) {
	// SetLocale changes MyGo's process-wide tester locale.
	ui.TakeTurn(t)
	_, tt, _ := rulesApp(t)
	defer tt.SetLocale("")
	seen := make(map[string]string)
	for _, tag := range locales.Supported {
		tt.SetLocale(tag)
		msg := locales.In(tag)
		clickRule(t, tt, msg.RuleAddRule(), msg.RuleAICopy())
		prompt := tt.Clipboard()
		if prompt != outputrule.AgentPrompt(tag) || !strings.HasSuffix(prompt, outputrule.GuideURL) || strings.Count(prompt, "https://") != 1 || !strings.Contains(prompt, "JSON") {
			t.Fatalf("wrong clipboard prompt for %s: %q", tag, prompt)
		}
		if other, ok := seen[prompt]; ok {
			t.Fatalf("%s reused the %s clipboard prompt", tag, other)
		}
		seen[prompt] = tag
		clickRule(t, tt, msg.RuleImport())
		tt.SetClipboard("")
		clickRule(t, tt, msg.RuleAICopy())
		if tt.Clipboard() != prompt {
			t.Fatalf("editor and picker used different languages for %s", tag)
		}
		clickRule(t, tt, msg.ActionCancel())
	}
}

func TestRuleShareAndDuplicate(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, run := rulesApp(t)
	clickRule(t, tt, "Add rule", "Copy AI prompt")
	prompt := tt.Clipboard()
	if !strings.HasSuffix(prompt, outputrule.GuideURL) || strings.Count(prompt, "https://") != 1 || !strings.Contains(prompt, "JSON") || strings.Contains(prompt, "```") {
		t.Fatalf("expected a prompt with one guide link: %.150q", prompt)
	}
	clickRule(t, tt, "Import JSON")
	pasteRule(t, tt, duoRuleJSON)
	tt.SetClipboard("")
	clickRule(t, tt, "Copy AI prompt")
	if tt.Clipboard() != prompt || a.RuleAsk.Text.Peek() != duoRuleJSON {
		t.Fatal("copying the prompt in the editor changed the draft or clipboard content")
	}
	clickRule(t, tt, "Cancel")
	disabled := false
	txt := duoRuleJSON
	a.Store.PutRule("rule", client.RuleWrite{Enabled: &disabled, Document: &txt}, func(reason string) {
		if reason != "" {
			t.Error(reason)
		}
	})
	run(func() bool { _, ok := ruleByIDInStore(a, "rule"); return ok })
	tt.Frame()
	src, _ := ruleByIDInStore(a, "rule")
	clickRule(t, tt, "More actions for Duo", "Copy JSON")
	if tt.Clipboard() != src.Document().JSON() {
		t.Fatalf("unexpected clipboard: %q", tt.Clipboard())
	}
	var filename, data string
	a.Act.(*fakeActions).exportRuleFn = func(n, s string, done func(bool, error)) { filename, data = n, s; done(true, nil) }
	clickRule(t, tt, "More actions for Duo", "Export JSON")
	if filename != "amdl-rule.json" || data != tt.Clipboard() {
		t.Fatalf("unexpected export: %q, %q", filename, data)
	}
	clickRule(t, tt, "More actions for Duo", "Duplicate rule")
	if d := a.RuleAsk; d.Editing != "" || len(d.Tests) != 1 || len(a.Store.Server.Rules.Rules) != 1 {
		t.Fatal("duplicate saved prematurely or lost tests")
	}
	clickRule(t, tt, "Add")
	run(func() bool { _, ok := ruleByIDInStore(a, "rule-2"); return ok })
	tt.Frame()
	if cloned, _ := ruleByIDInStore(a, "rule-2"); cloned.Enabled {
		t.Error("duplicating a disabled rule must keep it disabled")
	}
	a.EditRuleJSON("rule")
	tt.Frame()
	clickRule(t, tt, "Visual")
	if a.RuleAsk.JsonMode {
		t.Fatal("opening JSON directly left the wrong segment selected")
	}
	clickRule(t, tt, "JSON")
	pasteRule(t, tt, strings.Replace(duoRuleJSON, "Duo", "Edited", 1))
	clickRule(t, tt, "Save")
	run(func() bool { r, ok := ruleByIDInStore(a, "rule"); return ok && r.Name == "Edited" })
	r, _ := ruleByIDInStore(a, "rule")
	if r.Enabled || len(r.Tests) != 1 {
		t.Fatalf("editing changed enabled flag or lost tests: %+v", r)
	}
}

func TestRuleImportCompactPaste(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _ := rulesApp(t)
	tt.Resize(1024, 570)
	tt.Frame()
	clickRule(t, tt, "Add rule", "Import JSON")
	before, found := tt.Find("Add")
	if !found {
		t.Fatal("missing add button")
	}
	text := outputrule.Presets()[0].Document.JSON() + strings.Repeat("\n", 32)
	tt.SetClipboard(text)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	after, found := tt.Find("Add")
	if !found || after.Y != before.Y || after.Y+after.H > 570 {
		t.Fatalf("paste moved or clipped save button: %+v -> %+v", before, after)
	}
	if a.RuleAsk.Text.Peek() != text || !tt.HasText("Valid format · No tests") || tt.HasText("Tests passed") {
		t.Fatalf("import focus or no-test status lost: %+v", a.RuleAsk)
	}
	box, found := tt.Find("Paste one rule or a JSON code block")
	end, active := tt.TextCaret()
	if !found || !active || end.Y < box.Y-1 || end.Y+end.H > box.Y+box.H+1 {
		t.Fatalf("editor did not reveal pasted text caret: box=%+v caret=%+v active=%t", box, end, active)
	}
	tt.Scroll(ui.Point{X: box.X + 20, Y: box.Y + 20}, 0, -128)
	if caret, _ := tt.TextCaret(); caret.Y == end.Y {
		t.Fatalf("multiline document did not scroll: %+v -> %+v", end, caret)
	}
	clickRule(t, tt, "Cancel")
	if len(a.Store.Server.Rules.Rules) != 0 {
		t.Fatal("cancelled draft was saved")
	}
}

func TestRuleTypedConditionOperatorsAndListSerialization(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _ := rulesApp(t)

	clickRule(t, tt, "Add rule", "Custom rule", "Add condition", "Add action", "Set value", "Tags only", "Template")
	tt.Type("{album} · OK")
	tt.Frame()

	// Switch condition field from album (text/contains) to Compilation (bool):
	// operator must reset to first bool op ("not_empty") and only expose bool ops.
	clickRule(t, tt, "Field", "Compilation")
	if got := a.RuleAsk.Conditions[0]; got.Field != "is_compilation" || got.Op != "not_empty" || got.Value != "" || len(got.Values) != 0 {
		t.Fatalf("unexpected bool condition reset: %+v", got)
	}
	// Open Match mode popup and verify non-bool operators are absent.
	clickRule(t, tt, "Match mode")
	if tt.HasText("Contains") || tt.HasText("Greater than") || tt.HasText("Is one of") {
		t.Fatalf("bool field leaked non-bool operators: %q", tt.Texts())
	}
	// Choosing Equals on a bool field locks Value to read-only "true".
	clickRule(t, tt, "Equals")
	if got := a.RuleAsk.Conditions[0]; got.Op != "eq" || got.Value != "true" {
		t.Fatalf("bool eq did not lock true: %+v", got)
	}
	clickRule(t, tt, "Value")
	tt.Type("false")
	tt.Frame()
	if got := a.RuleAsk.Draft().Conditions[0]; got.Op != "eq" || got.Value != "true" {
		t.Fatalf("read-only bool value was mutated: %+v", got)
	}

	// Switch to list field (Genres): op resets to "in", value clears, and
	// semicolon-separated input trims/deduplicates while preserving trailing text.
	clickRule(t, tt, "Field", "Genres")
	if got := a.RuleAsk.Conditions[0]; got.Field != "genres" || got.Op != "in" || got.Value != "" {
		t.Fatalf("list field did not reset to in: %+v", got)
	}
	clickRule(t, tt, "Value")
	tt.Type("Pop; J-Pop; Pop; ")
	tt.Frame()
	if raw := a.RuleAsk.CondListText[0]; raw != "Pop; J-Pop; Pop; " {
		t.Fatalf("raw list input lost trailing separator/space: %q", raw)
	}
	if got := a.RuleAsk.Draft().Conditions[0]; got.Value != "" || !slices.Equal(got.Values, []string{"Pop", "J-Pop"}) {
		t.Fatalf("list condition serialized wrong values: %+v", got)
	}

	// Switch to number field (Track number): supports ge ("At least") / le ("At most")
	// and clears Values when leaving in/not_in.
	clickRule(t, tt, "Field", "Track number")
	if got := a.RuleAsk.Conditions[0]; got.Field != "track_number" || got.Op != "in" || got.Value != "" {
		t.Fatalf("number field should keep in op when valid: %+v", got)
	}
	clickRule(t, tt, "Match mode", "At least")
	if got := a.RuleAsk.Conditions[0]; got.Op != "ge" || len(got.Values) != 0 {
		t.Fatalf("leaving in did not clear Values: %+v", got)
	}
	clickRule(t, tt, "Value")
	tt.Type("1")
	tt.Frame()
	check, err := a.RuleAsk.Check()
	if err != nil {
		t.Fatalf("number ge condition failed check: %v", err)
	}
	if got := check.Document.Conditions[0]; got.Field != "track_number" || got.Op != "ge" || got.Value != "1" || len(got.Values) != 0 {
		t.Fatalf("unexpected checked number condition: %+v", got)
	}
	clickRule(t, tt, "Match mode", "At most")
	if got := a.RuleAsk.Draft().Conditions[0]; got.Op != "le" || got.Value != "1" {
		t.Fatalf("switching ge -> le did not preserve value: %+v", got)
	}
}

func TestRuleMapJoinLimitExtractNormalize(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, run := rulesApp(t)

	// 1. Join starts with max_items / overflow collapsed behind "Limit items".
	clickRule(t, tt, "Add rule", "Multi-artist separator")
	if !tt.HasText("Limit items") || tt.HasText("Max items") || tt.HasText("Overflow suffix") {
		t.Fatalf("join limit controls should be collapsed by default: %q", tt.Texts())
	}
	if params := a.RuleAsk.Draft().Actions[0].Params; params["max_items"] != "" || params["overflow"] != "" {
		t.Fatalf("draft leaked empty join limit params: %+v", params)
	}
	clickRule(t, tt, "Limit items")
	if tt.HasText("Limit items") || !tt.HasText("Max items") || !tt.HasText("Overflow suffix") {
		t.Fatalf("clicking Limit items did not expand inputs in place: %q", tt.Texts())
	}
	clickRule(t, tt, "Max items")
	tt.Type("1")
	tt.Frame()
	clickRule(t, tt, "Overflow suffix")
	tt.Type(" et al.")
	tt.Frame()
	if !tt.HasText("Calvin Harris et al.") {
		t.Fatalf("preview did not apply join max_items/overflow: %q", tt.Texts())
	}
	clickRule(t, tt, "Add")
	run(func() bool { _, ok := ruleByIDInStore(a, "artist-separator"); return ok })
	tt.Frame()
	if !tt.HasText("max 1") {
		t.Fatalf("join summary missing max_items: %q", tt.Texts())
	}
	// Re-opening a join rule with max_items set starts expanded.
	a.EditRule("artist-separator")
	tt.Frame()
	if !tt.HasText("Max items") || !tt.HasText("Overflow suffix") {
		t.Fatalf("existing join rule with max_items did not open expanded: %q", tt.Texts())
	}
	clickRule(t, tt, "Cancel")

	// 2. Map values inline editor: empty/half-filled validation, live preview, save & draft isolation.
	clickRule(t, tt, "Add rule", "Custom rule", "Add action", "Map values")
	if v := a.RuleAsk.Validate(); !v.Empty || v.Summary.Detail != "" {
		t.Fatalf("empty map should stay local incomplete, got %+v", v.Summary)
	}
	clickRule(t, tt, "From")
	tt.Type("Pop")
	tt.Frame()
	if v := a.RuleAsk.Validate(); !v.Empty || v.Summary.Detail != "" {
		t.Fatalf("half-filled map entry should stay local incomplete, got %+v", v.Summary)
	}
	clickRule(t, tt, "To")
	tt.Type("Synthpop")
	tt.Frame()
	if !tt.HasText("Synthpop") {
		t.Fatalf("map preview missing mapped value: %q", tt.Texts())
	}
	clickRule(t, tt, "Add entry")
	if len(a.RuleAsk.ActionMeta[0].Entries) != 2 {
		t.Fatalf("Add entry did not append a row: %+v", a.RuleAsk.ActionMeta[0].Entries)
	}
	clickRule(t, tt, "Add")
	run(func() bool { _, ok := ruleByIDInStore(a, "rule"); return ok })
	savedMap, _ := ruleByIDInStore(a, "rule")
	if len(savedMap.Actions) != 1 || savedMap.Actions[0].Entries["Pop"] != "Synthpop" || len(savedMap.Actions[0].Entries) != 1 {
		t.Fatalf("saved map action lost entries or kept blank row: %+v", savedMap)
	}
	tt.Frame()
	if !tt.HasText("1 entry") {
		t.Fatalf("map summary missing entry count: %q", tt.Texts())
	}
	// Editing a saved map rule must not mutate savedMap.Actions[0].Entries.
	a.EditRule("rule")
	tt.Frame()
	a.RuleAsk.ActionMeta[0].Entries[0].To = "Dance"
	_ = a.RuleAsk.Draft()
	if savedMap.Actions[0].Entries["Pop"] != "Synthpop" {
		t.Fatal("editing map draft mutated saved rule")
	}
	clickRule(t, tt, "Cancel")

	// 3. Extract text and Normalize text visual forms & summaries.
	clickRule(t, tt, "Add rule", "Custom rule", "Add action", "Extract text")
	clickRule(t, tt, "Tag key")
	tt.Type("FEATURED")
	tt.Frame()
	clickRule(t, tt, "Source")
	tt.Type("title")
	tt.Frame()
	clickRule(t, tt, "Pattern")
	tt.Type(`\(feat\. ([^)]+)\)`)
	tt.Frame()
	if !tt.HasText("FEATURED") || !tt.HasText("Luna") {
		t.Fatalf("extract preview missing extracted tag: %q", tt.Texts())
	}
	clickRule(t, tt, "Add")
	run(func() bool { _, ok := ruleByIDInStore(a, "rule-2"); return ok })
	tt.Frame()
	if !tt.HasText("title → FEATURED") {
		t.Fatalf("extract summary missing source → target: %q", tt.Texts())
	}

	clickRule(t, tt, "Add rule", "Custom rule", "Add action", "Normalize text")
	if !tt.HasText("Unicode NFC") || !tt.HasText("Half-width") || !tt.HasText("Collapse spaces") {
		t.Fatalf("normalize choices missing localized labels: %q", tt.Texts())
	}
	clickRule(t, tt, "Add")
	run(func() bool { _, ok := ruleByIDInStore(a, "rule-3"); return ok })
	tt.Frame()
	if !tt.HasText("Unicode NFC, Half-width, Collapse spaces") {
		t.Fatalf("normalize summary missing steps: %q", tt.Texts())
	}
}

func TestRulePreviewLibrarySampleSwitcher(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, run := rulesApp(t)

	clickRule(t, tt, "Add rule", "Remove - Single / - EP from albums")
	run(func() bool { return a.RuleAsk != nil && len(a.RuleAsk.Samples) > 0 })
	tt.Frame()

	// Default sample is still the built-in example track.
	if !tt.HasText("Artist Name/Midnight") || !tt.HasText("Sample track") {
		t.Fatalf("default sample preview or selector missing: %q", tt.Texts())
	}
	firstLabel := a.RuleAsk.Samples[0].Label
	clickRule(t, tt, "Preview sample", firstLabel)
	if !tt.HasText("Haruka/東の空") || !tt.HasText("Haruka/東の空 [81001]") {
		t.Fatalf("preview did not update for library sample %q: %q", firstLabel, tt.Texts())
	}
	clickRule(t, tt, "Preview sample", "Sample track")
	if !tt.HasText("Artist Name/Midnight") {
		t.Fatalf("switching back to Sample track did not restore built-in preview: %q", tt.Texts())
	}
}

const sampleBundleJSON = `{
  "version": 1,
  "rules": [
    {
      "version": 1,
      "name": "Strip Single",
      "actions": [{"processor": "text_replace", "params": {"field": "album", "match_mode": "suffix", "pattern": " - Single", "replacement": "", "apply_to": "both"}}],
      "tests": [{"name": "Single", "input": {"album": "Glow - Single"}, "expect": {"tags": {"ALBUM": "Glow"}}}]
    },
    {
      "version": 1,
      "name": "Join Artists",
      "actions": [{"processor": "join", "params": {"field": "source", "separator": "; ", "targets": "artist,album_artist", "apply_to": "both"}}],
      "tests": [{"name": "Artists", "input": {"artist": "A & B", "artists": ["A", "B"]}, "expect": {"tags": {"ARTIST": "A; B"}}}]
    }
  ],
  "tests": [
    {
      "name": "Combined chain",
      "input": {"album": "Glow - Single", "artist": "A & B", "artists": ["A", "B"]},
      "expect": {"tags": {"ALBUM": "Glow", "ARTIST": "A; B"}}
    }
  ]
}`

func TestRuleBundleImportAndExportAll(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, run := rulesApp(t)

	// Export all stays hidden while there are no saved rules.
	if _, found := tt.Find("Export all"); found {
		t.Fatal("Export all should stay hidden when rule list is empty")
	}

	clickRule(t, tt, "Add rule", "Import JSON")
	run(func() bool { return a.RuleAsk != nil && len(a.RuleAsk.Samples) > 0 })
	tt.Frame()

	pasteRule(t, tt, sampleBundleJSON)
	if !tt.HasText("2 rules · Tests passed · 3/3") || !tt.HasText("Strip Single") || !tt.HasText("Join Artists") || !tt.HasText("Chain tests") || !tt.HasText("Combined chain") {
		t.Fatalf("bundle preview summary incomplete: %q", tt.Texts())
	}
	if tt.HasText("This rule") || tt.HasText("Preview sample") {
		t.Fatalf("bundle mode should hide single-track scope and sample selector: %q", tt.Texts())
	}

	// Visual mode is blocked for bundles with a concise single-line message.
	clickRule(t, tt, "Visual")
	if d := a.RuleAsk; d == nil || !d.JsonMode || d.Err != locales.RuleBundleJSONOnly() {
		t.Fatalf("bundle switch to visual was not blocked cleanly: %+v", d)
	}

	// Copy JSON copies the normalized bundle JSON.
	clickRule(t, tt, "Copy JSON")
	if !strings.Contains(tt.Clipboard(), `"rules"`) || !strings.Contains(tt.Clipboard(), `"Strip Single"`) {
		t.Fatalf("Copy JSON did not copy bundle: %q", tt.Clipboard())
	}

	// Add imports both rules via POST /api/v1/rules/import.
	clickRule(t, tt, "Add")
	run(func() bool {
		rs := a.Store.Server.Rules
		return rs != nil && len(rs.Rules) == 2
	})
	tt.Frame()
	if a.RuleAsk != nil {
		t.Fatal("rule sheet did not close after bundle import")
	}
	if a.Store.Notice.Text != "Imported 2 rules" || a.Store.Notice.Error {
		t.Fatalf("unexpected import notice: %+v", a.Store.Notice)
	}

	// Export all now appears and exports the ordered bundle JSON.
	var exportedName, exportedData string
	a.Act.(*fakeActions).exportRuleFn = func(name, data string, done func(bool, error)) {
		exportedName, exportedData = name, data
		done(true, nil)
	}
	clickRule(t, tt, "Export all")
	if exportedName != "amdl-rules-bundle.json" || exportedData != outputrule.ExportBundle(a.Store.Server.Rules.Rules).JSON() {
		t.Fatalf("Export all produced wrong file or payload: %q, %q", exportedName, exportedData)
	}

	// Editing an existing single rule blocks saving a pasted bundle.
	a.EditRuleJSON(a.Store.Server.Rules.Rules[0].ID)
	tt.Frame()
	pasteRule(t, tt, sampleBundleJSON)
	if v := a.RuleAsk.Validate(); !v.Summary.Failed || v.Summary.Status != locales.RuleBundleEditBlocked() {
		t.Fatalf("editing an existing rule did not block bundle save: %+v", v.Summary)
	}
	clickRule(t, tt, "Save")
	if len(a.Store.Server.Rules.Rules) != 2 || a.RuleAsk == nil {
		t.Fatal("editing an existing rule unexpectedly saved a bundle")
	}
	clickRule(t, tt, "Cancel")
}
func TestRuleCopyErrorsIncludesAIFixPrompt(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _ := rulesApp(t)

	// JSON mode: Copy differences includes AI fix prompt, verbatim diff, and JSON block.
	clickRule(t, tt, "Add rule", "Import JSON")
	failing := strings.Replace(duoRuleJSON, "A; B", "A | B", 1)
	pasteRule(t, tt, failing)
	clickRule(t, tt, "Copy differences")
	clip := tt.Clipboard()
	if !strings.Contains(clip, "Errors:") || !strings.Contains(clip, "A; B") || !strings.Contains(clip, "A | B") || !strings.Contains(clip, "Current JSON:\n```json\n") || !strings.Contains(clip, `"processor":"join"`) {
		t.Fatalf("Copy differences missing AI fix prompt context: %q", clip)
	}

	// JSON mode: Copy error on malformed JSON includes parse error + current source.
	pasteRule(t, tt, "{")
	clickRule(t, tt, "Copy error")
	clip = tt.Clipboard()
	if !strings.Contains(clip, "Errors:") || !strings.Contains(clip, "Current JSON:\n```json\n{\n```") {
		t.Fatalf("Copy error missing AI fix prompt context: %q", clip)
	}

	// Visual mode: Copy error on invalid regex includes serialized draft JSON.
	clickRule(t, tt, "Back", "Custom rule", "Add action", "Text replace", "Regex", "Pattern")
	tt.Type("[unclosed")
	tt.Frame()
	clickRule(t, tt, "Copy error")
	clip = tt.Clipboard()
	if !strings.Contains(clip, "Errors:") || !strings.Contains(clip, "Current JSON:\n```json\n") || !strings.Contains(clip, `"[unclosed"`) {
		t.Fatalf("visual Copy error missing serialized draft JSON: %q", clip)
	}
	_ = a
}

func TestRuleVisualLosslessListsAndDuplicateMapKeys(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _ := rulesApp(t)

	// Opening a rule with semicolons/edge-spaced condition values in Visual mode must keep them verbatim.
	lossy := client.Rule{
		ID:      "lossy",
		Name:    "Lossy list",
		Enabled: true,
		Match:   "all",
		Conditions: []outputrule.Condition{
			{Field: "genre", Op: "in", Values: []string{"A;B", "  C "}},
		},
		Actions: []outputrule.Action{
			{
				Processor: outputrule.ProcessorMap,
				Params:    map[string]string{"field": "genre", "apply_to": outputrule.ApplyTags, "case_sensitive": "false"},
				Entries:   map[string]string{"Pop": "流行"},
			},
		},
	}
	a.openRuleSheet(&lossy, "")
	tt.Frame()
	if got := a.RuleAsk.Draft().Conditions[0].Values; !slices.Equal(got, []string{"A;B", "  C "}) {
		t.Fatalf("visual roundtrip corrupted condition values: %q", got)
	}
	// Unmatched conditional preview must not repeat "No changes on sample track".
	if !tt.HasText("No match on sample") || tt.HasText("No changes on sample track") {
		t.Fatalf("unmatched preview should omit redundant no-change line: %q", tt.Texts())
	}

	// Duplicate case-insensitive map keys must be caught locally before submit.
	a.RuleAsk.ActionMeta[0].Entries = []ruleMapEntry{
		{From: "Pop", To: "流行"},
		{From: "pop", To: "流行2"},
	}
	a.Sync()
	tt.Frame()
	if v := a.RuleAsk.Validate(); !v.Empty || v.Summary.Status != locales.RuleDuplicateEntry("1", "pop") {
		t.Fatalf("duplicate map key was not blocked locally: %+v", v.Summary)
	}
	// Switching to JSON while duplicate keys exist must be blocked so row 1 is never dropped.
	clickRule(t, tt, "JSON")
	if a.RuleAsk.JsonMode || a.RuleAsk.Err != locales.RuleDuplicateEntry("1", "pop") || len(a.RuleAsk.ActionMeta[0].Entries) != 2 {
		t.Fatalf("duplicate map key bypassed via JSON switch: json=%v err=%q rows=%+v", a.RuleAsk.JsonMode, a.RuleAsk.Err, a.RuleAsk.ActionMeta[0].Entries)
	}
	clickRule(t, tt, "Cancel")
}

func TestRuleSheetOfflineSaveDisconnectAndStaleReply(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("offline_forbids_put_and_import_preserves_draft_and_exits", func(t *testing.T) {
		a, tt, _ := rulesApp(t)
		defer tt.Close()

		a.openRuleSheet(nil, ruleshooks.RulePresets()[0].ID)
		a.RuleAsk.Name = "Keep My Draft"
		a.RuleAsk.NameSig.Set("Keep My Draft")
		a.Sync()
		tt.Frame()

		a.Store.Connect(nil)
		a.SyncStore()
		a.Sync()
		tt.Frame()

		// Clicking Save button must be disabled offline, and programmatic saveRule must not enter busy.
		a.saveRule(a.RuleAsk)
		tt.Frame()
		if a.RuleAsk == nil || a.RuleAsk.Busy {
			t.Fatalf("offline saveRule entered busy state: %+v", a.RuleAsk)
		}
		if a.RuleAsk.Err != locales.StoreNotConnected() {
			t.Fatalf("offline saveRule err = %q, want %q", a.RuleAsk.Err, locales.StoreNotConnected())
		}
		if a.RuleAsk.Name != "Keep My Draft" {
			t.Fatalf("offline saveRule lost draft name = %q", a.RuleAsk.Name)
		}

		// Bundle import offline must likewise fail cleanly without trapping busy.
		a.RuleAsk.JsonMode = true
		a.RuleAsk.Text.Set(`{"version":1,"rules":[{"version":1,"name":"B1","actions":[{"processor":"remove_tag","params":{"tag_key":"COMPOSER"}}]}]}`)
		a.saveRule(a.RuleAsk)
		tt.Frame()
		if a.RuleAsk.Busy || a.RuleAsk.Err != locales.StoreNotConnected() {
			t.Fatalf("offline bundle saveRule = (busy=%v err=%q), want (false, %q)", a.RuleAsk.Busy, a.RuleAsk.Err, locales.StoreNotConnected())
		}

		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if a.sig.ruleOpen.Peek() {
			t.Fatal("rule sheet stayed open on Escape after offline save attempt")
		}
	})

	t.Run("in_flight_dedup_disconnect_release_and_stale_reply_isolation", func(t *testing.T) {
		var putCalls atomic.Int32
		putStarted := make(chan struct{}, 4)
		releasePut := make(chan struct{})
		var releaseOnce sync.Once
		t.Cleanup(func() { releaseOnce.Do(func() { close(releasePut) }) })

		a, run := demoOver(t, map[string]http.HandlerFunc{
			"PUT /api/v1/rules/{id}": func(w http.ResponseWriter, r *http.Request) {
				putCalls.Add(1)
				select {
				case putStarted <- struct{}{}:
				default:
				}
				select {
				case <-releasePut:
				case <-r.Context().Done():
					return
				}
				testkit.Reply(w, http.StatusOK, client.Rule{ID: "r1", Name: "Saved", Enabled: true})
			},
		})
		a.GoSettings("rules")
		tt := stillTester(a.View, 1280, 900)
		defer tt.Close()
		run(func() bool { return a.Store.Server.Rules != nil })
		for range 4 {
			tt.Frame()
		}

		a.openRuleSheet(nil, ruleshooks.RulePresets()[0].ID)
		a.RuleAsk.Name = "Unsaved Rule Draft"
		a.RuleAsk.NameSig.Set("Unsaved Rule Draft")
		a.Sync()
		tt.Frame()

		// Duplicate save attempts must send only 1 PUT.
		a.saveRule(a.RuleAsk)
		a.saveRule(a.RuleAsk)
		testkit.Await(t, putStarted)
		tt.Frame()
		if got := putCalls.Load(); got != 1 {
			t.Fatalf("duplicate saveRule sent %d PUTs, want 1", got)
		}

		// Disconnect mid-flight must release busy, keep draft, and allow CloseRuleSheet / Escape.
		a.Store.Connect(nil)
		a.SyncStore()
		tt.Frame()
		if a.RuleAsk == nil || a.RuleAsk.Busy {
			t.Fatalf("disconnect did not release busy rule sheet: %+v", a.RuleAsk)
		}
		if a.RuleAsk.Err != locales.StoreNotConnected() {
			t.Fatalf("disconnect err = %q, want %q", a.RuleAsk.Err, locales.StoreNotConnected())
		}
		if a.RuleAsk.Name != "Unsaved Rule Draft" {
			t.Fatalf("disconnect lost draft name = %q", a.RuleAsk.Name)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if a.sig.ruleOpen.Peek() {
			t.Fatal("rule sheet remained trapped after disconnect + Escape")
		}

		// Reconnect and open a new rule sheet; releasing old request must not disturb it.
		_, freshClient := testkit.Demo(t, time.Now)
		a.Store.Connect(freshClient)
		a.SyncStore()
		a.openRuleSheet(nil, ruleshooks.RulePresets()[0].ID)
		newSheet := a.RuleAsk
		newSheet.Name = "New Rule Sheet"
		newSheet.NameSig.Set("New Rule Sheet")
		a.Sync()
		tt.Frame()

		releaseOnce.Do(func() { close(releasePut) })
		tt.Frame()
		if a.RuleAsk != newSheet || !a.sig.ruleOpen.Peek() || newSheet.Name != "New Rule Sheet" || newSheet.Err != "" {
			t.Fatalf("stale reply mutated new rule sheet: open=%v sheet=%+v", a.sig.ruleOpen.Peek(), newSheet)
		}
	})
}
