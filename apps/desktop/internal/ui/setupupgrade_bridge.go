package ui

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/setup"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/setupupgrade"
	"amdl/apps/desktop/internal/updater"
	"amdl/internal/client"
)

type WrapperConnectRequest = setupupgrade.WrapperConnectRequest
type WrapperRedeemResult = setupupgrade.WrapperRedeemResult
type setupForm = setupupgrade.SetupForm

const serverEvery = setupupgrade.ServerEvery

type setupAccountKind = setupupgrade.SetupAccountKind

const setupAccountUnchecked = setupupgrade.SetupAccountUnchecked
const setupAccountStarting = setupupgrade.SetupAccountStarting
const setupAccountReady = setupupgrade.SetupAccountReady
const setupRemoteWrapperProbeKey = setupupgrade.SetupRemoteWrapperProbeKey

type BrowserFiles = setupupgrade.BrowserFiles
type BrowserFileStatus = setupupgrade.BrowserFileStatus
type loginForm = setupupgrade.LoginForm
type upgradePipelineStage = setupupgrade.UpgradePipelineStage

const upgradeStageWelcome = setupupgrade.UpgradeStageWelcome
const upgradeStageALACInfo = setupupgrade.UpgradeStageALACInfo
const upgradeStageChanges = setupupgrade.UpgradeStageChanges
const upgradeStageWASMWelcome = setupupgrade.UpgradeStageWASMWelcome
const upgradeStageLegacy = setupupgrade.UpgradeStageLegacy
const upgradeStageFaststart = setupupgrade.UpgradeStageFaststart
const upgradeStageALACToFLAC = setupupgrade.UpgradeStageALACToFLAC
const flacReviewTabDamaged = setupupgrade.FlacReviewTabDamaged
const flacReviewTabExisting = setupupgrade.FlacReviewTabExisting
const flacReviewTabSync = setupupgrade.FlacReviewTabSync

type syncGuideSource = setupupgrade.SyncGuideSource

const syncGuideFromMaster = setupupgrade.SyncGuideFromMaster
const syncGuideFromAccount = setupupgrade.SyncGuideFromAccount

type syncGuideState = setupupgrade.SyncGuideState

func notesLocaleLabel(code string) string { return setupupgrade.NotesLocaleLabel(code) }

type wrapperConnectState = setupupgrade.WrapperConnectState

type setupupgradeHost struct{ *App }

func (h setupupgradeHost) Actions() setupupgrade.Actions { return h.App.Act }

func (h setupupgradeHost) AppVersion() string { return h.App.AppVersion }

func (h setupupgradeHost) BindReturnFocus(key string, el ui.Element) { h.App.bindReturnFocus(key, el) }

func (h setupupgradeHost) BindScrollbar(el ui.Element) { h.App.bindScrollbar(el) }

func (h setupupgradeHost) BrowserFiles() *BrowserFiles { return h.App.BrowserFiles }

func (h setupupgradeHost) BrowserMode() bool { return h.App.BrowserDemo != nil }

func (h setupupgradeHost) ChooseLocalFolder(key string, start string, apply func(string)) {
	h.App.chooseLocalFolder(key, start, apply)
}

func (h setupupgradeHost) ClearFieldDraft(key string) bool { return h.App.clearFieldDraft(key) }

func (h setupupgradeHost) ConfigVal(key string) any { return h.App.configVal(key) }

func (h setupupgradeHost) Demo() bool { return h.App.Demo }

func (h setupupgradeHost) DemoActiveScenario() string { return h.App.DemoActiveScenario }

func (h setupupgradeHost) DemoScenario() func(name string) { return h.App.DemoScenario }

func (h setupupgradeHost) DialogBase(open *ui.Signal[bool], fn func(back ui.Element, panel ui.Element)) {
	h.App.dialogBase(open, fn)
}

func (h setupupgradeHost) DialogWidth(desktop float32) style.Attr { return h.App.dialogWidth(desktop) }

func (h setupupgradeHost) Dirs() mode.Dirs { return h.App.Dirs }

func (h setupupgradeHost) EnsureSettingsSignals() { h.App.set.ensureSignals() }

func (h setupupgradeHost) EnsureSignals() { h.App.ensureSignals() }

func (h setupupgradeHost) FadeEdges(sc ui.Element, st *ui.ScrollState) { h.App.fadeEdges(sc, st) }

func (h setupupgradeHost) FlatBackdrop() bool { return h.App.FlatBackdrop }

func (h setupupgradeHost) FolderPickSeq() *uint64 { return &h.App.folderPickSeq }

func (h setupupgradeHost) GoSettingsAllowed(page string) { h.App.goSettingsAllowed(page) }

func (h setupupgradeHost) Guide() *setupupgrade.GuideFields { return &h.App.set.GuideFields }

func (h setupupgradeHost) HasWrapperURL() bool { return h.App.BrowserDemo.HasWrapperURL }

func (h setupupgradeHost) InputSeq() uint64 { return h.App.inputSeq }

func (h setupupgradeHost) IsPhone() bool { return h.App.isPhone() }

func (h setupupgradeHost) LeaveSetup(s Screen) { h.App.leaveSetup(s) }

func (h setupupgradeHost) LibrarySyncBusy() bool { return h.App.librarySyncBusy() }

func (h setupupgradeHost) LocalDownloadsDir() string { return h.App.localDownloadsDir() }

func (h setupupgradeHost) LoginErrorBlock(fontSize float32, animate bool, read func() (code string, reason string)) {
	h.App.loginErrorBlock(fontSize, animate, read)
}

func (h setupupgradeHost) MarkBrowserSetupDone() func() { return h.App.MarkBrowserSetupDone }

func (h setupupgradeHost) MarkWASMWelcomeSeen() func(version string) {
	return h.App.MarkWASMWelcomeSeen
}

func (h setupupgradeHost) NoMotion() bool { return h.App.NoMotion }

func (h setupupgradeHost) NotesVisible() bool { return h.App.updateNotesOpen }

func (h setupupgradeHost) RememberSetupReturn(key string, keyed bool) {
	h.App.rememberSetupReturn(key, keyed)
}

func (h setupupgradeHost) RevConfig() *ui.Signal[uint64] { return h.App.sig.revConfig }

func (h setupupgradeHost) RevConn() *ui.Signal[uint64] { return h.App.sig.revConn }

func (h setupupgradeHost) RevLogin() *ui.Signal[uint64] { return h.App.sig.revLogin }

func (h setupupgradeHost) RevServer() *ui.Signal[uint64] { return h.App.sig.revServer }

func (h setupupgradeHost) RevSettingsForm() *ui.Signal[uint64] { return h.App.sig.revSettingsForm }

func (h setupupgradeHost) RevSetup() *ui.Signal[uint64] { return h.App.sig.revSetup }

func (h setupupgradeHost) RevUpdater() *ui.Signal[uint64] { return h.App.sig.revUpdater }

func (h setupupgradeHost) RevWrapperConnect() *ui.Signal[uint64] { return h.App.sig.revWrapperConnect }

func (h setupupgradeHost) RevealMotion() style.Attr { return h.App.revealMotion() }

func (h setupupgradeHost) RuntimeSettings() mode.Settings { return h.App.sig.appRuntime.Get().Settings }

func (h setupupgradeHost) Screen() Screen { return h.App.Screen }

func (h setupupgradeHost) SetNotesVisible(v bool) { h.App.updateNotesOpen = v }

func (h setupupgradeHost) SetScreen(next Screen) { h.App.setScreen(next) }

func (h setupupgradeHost) SetSettings(next mode.Settings) { h.App.Settings = next }

func (h setupupgradeHost) SetSkippedVersion(version string) { h.App.set.draft.SkippedVersion = version }

func (h setupupgradeHost) Settings() mode.Settings { return h.App.Settings }

func (h setupupgradeHost) SettingsReveal() style.Attr { return h.App.settingsReveal() }

func (h setupupgradeHost) Setup() *setup.Setup { return h.App.Setup }

func (h setupupgradeHost) SetupCloseKeyed() *bool { return &h.App.setupCloseKeyed }

func (h setupupgradeHost) SetupFocusSeq() uint64 { return h.App.setupFocusSeq }

func (h setupupgradeHost) SetupForm() *setupForm { return &h.App.su }

func (h setupupgradeHost) SetupReturnKeyed() bool { return h.App.setupReturnKeyed }

func (h setupupgradeHost) SidebarCardPadding() style.Attr { return h.App.sidebarCardPadding() }

func (h setupupgradeHost) SidebarCompact() bool { return h.App.sidebarCompact() }

func (h setupupgradeHost) Store() *store.Store { return h.App.Store }

func (h setupupgradeHost) SwitchToClassicConsole() func() { return h.App.SwitchToClassicConsole }

func (h setupupgradeHost) SyncConnectionSettings(next mode.Settings) {
	if h.App.set.loaded {
		h.App.set.syncConnectionSettings(next)
	}
}

func (h setupupgradeHost) SyncGuide() *ui.Signal[*syncGuideState] { return h.App.sig.syncGuide }

func (h setupupgradeHost) Theme() string { return h.App.Theme }

func (h setupupgradeHost) UpdateNotesOpen() *ui.Signal[bool] { return h.App.sig.updateNotesOpen }

func (h setupupgradeHost) Updater() *updater.Updater { return h.App.Updater }

func (h setupupgradeHost) Waited(active bool, since time.Time) bool {
	return h.App.waited(active, since)
}

func (h setupupgradeHost) WinHeight() float32 { return h.App.winHeight() }

func (h setupupgradeHost) WrapperConnectOpen() *ui.Signal[bool] { return h.App.sig.wrapperConnectOpen }

func (h setupupgradeHost) WrapperState() **wrapperConnectState { return &h.App.wrapperConnect }

func (a *App) OpenFirstSetup() { setupupgrade.View{Host: setupupgradeHost{a}}.OpenFirstSetup() }

func (a *App) SetupBlocksNavigation() bool {
	return setupupgrade.View{Host: setupupgradeHost{a}}.SetupBlocksNavigation()
}

func (a *App) finishFirstSetup() { setupupgrade.View{Host: setupupgradeHost{a}}.FinishFirstSetup() }

func (a *App) closeSetup() { setupupgrade.View{Host: setupupgradeHost{a}}.CloseSetup() }

func (a *App) setupScreen() { setupupgrade.View{Host: setupupgradeHost{a}}.SetupScreen() }

func (a *App) setupLocalCTA(kind setupAccountKind) {
	setupupgrade.View{Host: setupupgradeHost{a}}.SetupLocalCTA(kind)
}

func (a *App) localApplied() bool { return setupupgrade.View{Host: setupupgradeHost{a}}.LocalApplied() }

func (a *App) startLocal() { setupupgrade.View{Host: setupupgradeHost{a}}.StartLocal() }

func (a *App) setupFolderCard(appliedFn func() bool) {
	setupupgrade.View{Host: setupupgradeHost{a}}.SetupFolderCard(appliedFn)
}

func (a *App) bindBrowserFiles() { setupupgrade.View{Host: setupupgradeHost{a}}.BindBrowserFiles() }

func (a *App) currentUpgradeTitle() string {
	return setupupgrade.View{Host: setupupgradeHost{a}}.CurrentUpgradeTitle()
}

func (a *App) supportsTagPadding() bool {
	return setupupgrade.View{Host: setupupgradeHost{a}}.SupportsTagPadding()
}

func (a *App) alreadyOfferedFaststart() bool {
	return setupupgrade.View{Host: setupupgradeHost{a}}.AlreadyOfferedFaststart()
}

func (a *App) markReleaseWelcomeSeen() {
	setupupgrade.View{Host: setupupgradeHost{a}}.MarkReleaseWelcomeSeen()
}

func (a *App) OpenWASMConsoleWelcome(first bool) {
	setupupgrade.View{Host: setupupgradeHost{a}}.OpenWASMConsoleWelcome(first)
}

func (a *App) OpenUpgradeToolGuide(toolID string, first bool) {
	setupupgrade.View{Host: setupupgradeHost{a}}.OpenUpgradeToolGuide(toolID, first)
}

func (a *App) OpenReleaseUpgrade(includeWelcome bool, legacy *mode.LegacyWrapper, includeFaststart bool, first bool) {
	setupupgrade.View{Host: setupupgradeHost{a}}.OpenReleaseUpgrade(includeWelcome, legacy, includeFaststart, first)
}

func (a *App) OpenReleaseWelcome(includeFaststart bool, first bool) {
	setupupgrade.View{Host: setupupgradeHost{a}}.OpenReleaseWelcome(includeFaststart, first)
}

func (a *App) OpenUpgradePipeline(legacy *mode.LegacyWrapper, includeFaststart bool, first bool) {
	setupupgrade.View{Host: setupupgradeHost{a}}.OpenUpgradePipeline(legacy, includeFaststart, first)
}

func (a *App) OpenUpgrade(legacy *mode.LegacyWrapper) {
	setupupgrade.View{Host: setupupgradeHost{a}}.OpenUpgrade(legacy)
}

func (a *App) OpenUpgradeGuide(first bool) {
	setupupgrade.View{Host: setupupgradeHost{a}}.OpenUpgradeGuide(first)
}

func (a *App) finishWelcomeToSettings(section string) {
	setupupgrade.View{Host: setupupgradeHost{a}}.FinishWelcomeToSettings(section)
}

func (a *App) upgradeTool(id string) *client.UpgradeTool {
	return setupupgrade.View{Host: setupupgradeHost{a}}.UpgradeTool(id)
}

func (a *App) LeaveUpgradeGuide() { setupupgrade.View{Host: setupupgradeHost{a}}.LeaveUpgradeGuide() }

func (a *App) leaveUpgradeGuide() { setupupgrade.View{Host: setupupgradeHost{a}}.ExitUpgradeGuide() }

func (a *App) currentUpgradeOptionsFor(toolID string) client.UpgradeOptions {
	return setupupgrade.View{Host: setupupgradeHost{a}}.CurrentUpgradeOptionsFor(toolID)
}

func (a *App) toolStatText(toolID string) string {
	return setupupgrade.View{Host: setupupgradeHost{a}}.ToolStatText(toolID)
}

func (a *App) toolStatColor(toolID string) style.Color {
	return setupupgrade.View{Host: setupupgradeHost{a}}.ToolStatColor(toolID)
}

func (a *App) toolSubText(toolID string) string {
	return setupupgrade.View{Host: setupupgradeHost{a}}.ToolSubText(toolID)
}

func (a *App) upgradePipelineActive() bool {
	return setupupgrade.View{Host: setupupgradeHost{a}}.UpgradePipelineActive()
}

func (a *App) currentUpgradeStage() upgradePipelineStage {
	return setupupgrade.View{Host: setupupgradeHost{a}}.CurrentUpgradeStage()
}

func (a *App) upgradeWizardLocked() bool {
	return setupupgrade.View{Host: setupupgradeHost{a}}.UpgradeWizardLocked()
}

func (a *App) advanceUpgradeStage() {
	setupupgrade.View{Host: setupupgradeHost{a}}.AdvanceUpgradeStage()
}

func (a *App) upgradeProgressSlot() {
	setupupgrade.View{Host: setupupgradeHost{a}}.UpgradeProgressSlot()
}

func (a *App) shouldGuideAccountLibrarySync(id string) bool {
	return setupupgrade.View{Host: setupupgradeHost{a}}.ShouldGuideAccountLibrarySync(id)
}

func (a *App) openSyncGuide(source syncGuideSource, accountID string) {
	setupupgrade.View{Host: setupupgradeHost{a}}.OpenSyncGuide(source, accountID)
}

func (a *App) syncGuideDialog() { setupupgrade.View{Host: setupupgradeHost{a}}.SyncGuideDialog() }

func (a *App) applySyncGuide(g *syncGuideState) {
	setupupgrade.View{Host: setupupgradeHost{a}}.ApplySyncGuide(g)
}

func (a *App) OpenUpdateNotes() { setupupgrade.View{Host: setupupgradeHost{a}}.OpenUpdateNotes() }

func (a *App) CloseUpdateNotes() { setupupgrade.View{Host: setupupgradeHost{a}}.CloseUpdateNotes() }

func (a *App) updateNotesDialog() { setupupgrade.View{Host: setupupgradeHost{a}}.UpdateNotesDialog() }

func (a *App) OpenWrapperConnect(req WrapperConnectRequest) {
	setupupgrade.View{Host: setupupgradeHost{a}}.OpenWrapperConnect(req)
}

func (a *App) CloseWrapperConnect() {
	setupupgrade.View{Host: setupupgradeHost{a}}.CloseWrapperConnect()
}

func (a *App) confirmWrapperConnect() {
	setupupgrade.View{Host: setupupgradeHost{a}}.ConfirmWrapperConnect()
}

func (a *App) wrapperConnectDialog() {
	setupupgrade.View{Host: setupupgradeHost{a}}.WrapperConnectDialog()
}
