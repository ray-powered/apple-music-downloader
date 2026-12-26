package ui

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/ruleshooks"
	"amdl/internal/client"
)

type localExecActions = ruleshooks.LocalExecActions
type hookSheet = ruleshooks.HookSheet
type ruleSnap = ruleshooks.RuleSnap
type ruleMapEntry = ruleshooks.RuleMapEntry
type ruleSheet = ruleshooks.RuleSheet
type hookSnap = ruleshooks.HookSnap

type ruleshooksHost struct{ *App }

func (h ruleshooksHost) Actions() ruleshooks.Actions { return h.App.Act }

func (h ruleshooksHost) BindScrollbar(el ui.Element) { h.App.bindScrollbar(el) }

func (h ruleshooksHost) ConfigVal(key string) any { return h.App.configVal(key) }

func (h ruleshooksHost) DialogBase(open *ui.Signal[bool], fn func(back ui.Element, panel ui.Element)) {
	h.App.dialogBase(open, fn)
}

func (h ruleshooksHost) Editors() *ruleshooks.EditorState { return &h.App.EditorState }

func (h ruleshooksHost) EnsureSignals() { h.App.ensureSignals() }

func (h ruleshooksHost) FadeEdges(sc ui.Element, st *ui.ScrollState) { h.App.fadeEdges(sc, st) }

func (h ruleshooksHost) HookOpen() *ui.Signal[bool] { return h.App.sig.hookOpen }

func (h ruleshooksHost) HooksListStore() *ui.Store[[]hookSnap] { return h.App.hooksListStore() }

func (h ruleshooksHost) IsDesktop() bool { return h.App.isDesktop() }

func (h ruleshooksHost) IsPhone() bool { return h.App.isPhone() }

func (h ruleshooksHost) IsTouch() bool { return h.App.isTouch() }

func (h ruleshooksHost) OpenConfirm(pc *pendingChange) { h.App.openConfirm(pc) }

func (h ruleshooksHost) PageMotion() bool { return h.App.PageMotion }

func (h ruleshooksHost) RevConn() *ui.Signal[uint64] { return h.App.sig.revConn }

func (h ruleshooksHost) RevHookForm() *ui.Signal[uint64] { return h.App.sig.revHookForm }

func (h ruleshooksHost) RevHooks() *ui.Signal[uint64] { return h.App.sig.revHooks }

func (h ruleshooksHost) RevRuleForm() *ui.Signal[uint64] { return h.App.sig.revRuleForm }

func (h ruleshooksHost) RevRules() *ui.Signal[uint64] { return h.App.sig.revRules }

func (h ruleshooksHost) RevServer() *ui.Signal[uint64] { return h.App.sig.revServer }

func (h ruleshooksHost) RevTune() *ui.Signal[uint64] { return h.App.sig.revTune }

func (h ruleshooksHost) RevealMotion() style.Attr { return h.App.revealMotion() }

func (h ruleshooksHost) RuleOpen() *ui.Signal[bool] { return h.App.sig.ruleOpen }

func (h ruleshooksHost) RulesListStore() *ui.Store[[]ruleSnap] { return h.App.rulesListStore() }

func (h ruleshooksHost) ScaledAttr(base style.Attr, tr ui.Transition, prefix ...style.Attr) style.Attr {
	return h.App.scaledAttr(base, tr, prefix...)
}

func (h ruleshooksHost) Settings() mode.Settings { return h.App.Settings }

func (h ruleshooksHost) SettingsWidth() float32 { return h.App.settingsWidth() }

func (h ruleshooksHost) Store() *store.Store { return h.App.Store }

func (h ruleshooksHost) SyncSheetConnGen() (hookChanged bool, ruleChanged bool) {
	return h.App.syncSheetConnGen()
}

func (h ruleshooksHost) UiCtx() *ui.Context { return h.App.uiCtx() }

func (h ruleshooksHost) Waited(active bool, since time.Time) bool { return h.App.waited(active, since) }

func (h ruleshooksHost) WatchScroll(key string, st *ui.ScrollState) { h.App.watchScroll(key, st) }

func (a *App) localCommands() localExecActions {
	return ruleshooks.View{Host: ruleshooksHost{a}}.LocalCommands()
}

func (a *App) toggleCommand(name string, on bool) {
	ruleshooks.View{Host: ruleshooksHost{a}}.ToggleCommand(name, on)
}

func (a *App) hookList() { ruleshooks.View{Host: ruleshooksHost{a}}.HookList() }

func (a *App) findPreset(id string) (client.HookPreset, bool) {
	return ruleshooks.View{Host: ruleshooksHost{a}}.FindPreset(id)
}

func (a *App) OpenHookSheet(preset string) {
	ruleshooks.View{Host: ruleshooksHost{a}}.OpenHookSheet(preset)
}

func (a *App) CloseHookSheet() { ruleshooks.View{Host: ruleshooksHost{a}}.CloseHookSheet() }

func (a *App) openHookSheet(e *client.HookEntry, preset string) {
	ruleshooks.View{Host: ruleshooksHost{a}}.OpenHookEditor(e, preset)
}

func (a *App) hookEntryByName(name string) (client.HookEntry, bool) {
	return ruleshooks.View{Host: ruleshooksHost{a}}.HookEntryByName(name)
}

func (a *App) choosePreset(d *hookSheet, id string) {
	ruleshooks.View{Host: ruleshooksHost{a}}.ChoosePreset(d, id)
}

func (a *App) hookDialog() { ruleshooks.View{Host: ruleshooksHost{a}}.HookDialog() }

func (a *App) hookSheetIsLibrary(d *hookSheet) bool {
	return ruleshooks.View{Host: ruleshooksHost{a}}.HookSheetIsLibrary(d)
}

func (a *App) recreateDeletedHook(d *hookSheet) {
	ruleshooks.View{Host: ruleshooksHost{a}}.RecreateDeletedHook(d)
}

func (a *App) saveHook(d *hookSheet) { ruleshooks.View{Host: ruleshooksHost{a}}.SaveHook(d) }

func (a *App) EditRuleJSON(id string) { ruleshooks.View{Host: ruleshooksHost{a}}.EditRuleJSON(id) }

func (a *App) snapshotRules() []ruleSnap {
	return ruleshooks.View{Host: ruleshooksHost{a}}.SnapshotRules()
}

func (a *App) ruleByID(id string) (client.Rule, bool) {
	return ruleshooks.View{Host: ruleshooksHost{a}}.RuleByID(id)
}

func (a *App) rulesList() { ruleshooks.View{Host: ruleshooksHost{a}}.RulesList() }

func (a *App) ruleRow(item *ui.Store[ruleSnap]) {
	ruleshooks.View{Host: ruleshooksHost{a}}.RuleRow(item)
}

func (a *App) OpenRuleSheet(id string) { ruleshooks.View{Host: ruleshooksHost{a}}.OpenRuleSheet(id) }

func (a *App) EditRule(id string) { ruleshooks.View{Host: ruleshooksHost{a}}.EditRule(id) }

func (a *App) CloseRuleSheet() { ruleshooks.View{Host: ruleshooksHost{a}}.CloseRuleSheet() }

func (a *App) openRuleSheet(existing *client.Rule, id string) {
	ruleshooks.View{Host: ruleshooksHost{a}}.OpenRuleEditor(existing, id)
}

func (a *App) ruleDialog() { ruleshooks.View{Host: ruleshooksHost{a}}.RuleDialog() }

func (a *App) saveRule(d *ruleSheet) { ruleshooks.View{Host: ruleshooksHost{a}}.SaveRule(d) }
