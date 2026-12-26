package ui

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/shell"
	"amdl/apps/desktop/internal/store"
	settingsui "amdl/apps/desktop/internal/ui/settings"
	"amdl/apps/desktop/internal/updater"
	"amdl/internal/client"
	"amdl/internal/themes"
)

type LocalBackendState = settingsui.LocalBackendState
type AccountImportResult = settingsui.AccountImportResult

const fieldSwitch = settingsui.FieldSwitch
const fieldSelect = settingsui.FieldSelect
const fieldTags = settingsui.FieldTags
const fieldALACBroken = settingsui.FieldALACBroken

type configField = settingsui.ConfigField

var configFields = settingsui.ConfigFields

const accountIssueNone = settingsui.AccountIssueNone
const accountIssueNeedsLogin = settingsui.AccountIssueNeedsLogin
const accountIssueDeviceLimit = settingsui.AccountIssueDeviceLimit
const accountIssueLocked = settingsui.AccountIssueLocked

type localAccountStatus = settingsui.LocalAccountStatus

const localAccountAllDisabled = settingsui.LocalAccountAllDisabled

type BrowserDemoVersion = settingsui.BrowserDemoVersion
type BrowserDemoUpdate = settingsui.BrowserDemoUpdate
type BrowserDemo = settingsui.BrowserDemo

const drmOrderRow = settingsui.DrmOrderRow
const alacBrokenTagName = settingsui.AlacBrokenTagName

type settingsForm = settingsui.SettingsForm

const settingsWarmCap = settingsui.SettingsWarmCap

type settingsPage = settingsui.SettingsPage

var settingsNav = settingsui.SettingsNav

const settingsNavWidth = settingsui.SettingsNavWidth
const settingsPinRoom = settingsui.SettingsPinRoom
const settingsHeadingHeight = settingsui.SettingsHeadingHeight
const settingsBodyGap = settingsui.SettingsBodyGap
const settingsSectionGap = settingsui.SettingsSectionGap

var settingsGlide = settingsui.SettingsGlide

type themeEditorState = settingsui.ThemeEditorState

type settingsHost struct{ *App }

func (h settingsHost) AccountsListStore() *ui.Store[[]accountSnap] { return h.App.accountsListStore() }

func (h settingsHost) Actions() settingsui.Actions { return h.App.Act }

func (h settingsHost) ActiveThemeDef() *themes.Theme { return h.App.activeThemeDef() }

func (h settingsHost) ActiveThemeSelection() themes.Selection { return h.App.activeThemeSelection() }

func (h settingsHost) AlreadyOfferedFaststart() bool { return h.App.alreadyOfferedFaststart() }

func (h settingsHost) AutoFocusHome() bool { return h.App.autoFocusHome() }

func (h settingsHost) BackendSection(id string) { h.App.backendSection(id) }

func (h settingsHost) BindReturnFocus(key string, el ui.Element) { h.App.bindReturnFocus(key, el) }

func (h settingsHost) BindScrollbar(el ui.Element) { h.App.bindScrollbar(el) }

func (h settingsHost) BrowserConsole() bool { return h.App.BrowserConsole }

func (h settingsHost) BrowserDemo() *BrowserDemo { return h.App.BrowserDemo }

func (h settingsHost) BrowserFiles() *BrowserFiles { return h.App.BrowserFiles }

func (h settingsHost) CancelPendingRouteJob() { h.App.cancelPendingRouteJob() }

func (h settingsHost) ClassicCapable() *ui.Signal[bool] { return h.App.sig.classicCapable }

func (h settingsHost) ConfigVal(key string) any { return h.App.configVal(key) }

func (h settingsHost) Ctx() *ui.Context { return h.App.sig.ctx }

func (h settingsHost) CurrentMediaCDNValue() string { return h.App.currentMediaCDNValue() }

func (h settingsHost) Demo() bool { return h.App.Demo }

func (h settingsHost) DialogBase(open *ui.Signal[bool], fn func(back ui.Element, panel ui.Element)) {
	h.App.dialogBase(open, fn)
}

func (h settingsHost) DialogWidth(desktop float32) style.Attr { return h.App.dialogWidth(desktop) }

func (h settingsHost) Dirs() mode.Dirs { return h.App.Dirs }

func (h settingsHost) DrmPoolCapable() *ui.Signal[bool] { return h.App.sig.drmPoolCapable }

func (h settingsHost) EffectiveTheme() string { return h.App.effectiveTheme() }

func (h settingsHost) EnsureSignals() { h.App.ensureSignals() }

func (h settingsHost) EnterScreenNow(s Screen, focusHome bool) { h.App.enterScreenNow(s, focusHome) }

func (h settingsHost) FadePresence() style.Attr { return h.App.fadePresence() }

func (h settingsHost) FolderPickSeq() *uint64 { return &h.App.folderPickSeq }

func (h settingsHost) FolderState(key string) { h.App.folderState(key) }

func (h settingsHost) Form() *settingsForm { return &h.App.set }

func (h settingsHost) GoScreenAllowed(s Screen, focusHome bool) { h.App.goScreenAllowed(s, focusHome) }

func (h settingsHost) InputSeq() uint64 { return h.App.inputSeq }

func (h settingsHost) IsDark(c *ui.Context) bool { return h.App.isDark(c) }

func (h settingsHost) IsPhone() bool { return h.App.isPhone() }

func (h settingsHost) IsPhoneNow() bool { return h.App.isPhoneNow() }

func (h settingsHost) IsTouch() bool { return h.App.isTouch() }

func (h settingsHost) LibrarySyncBusySignal() *ui.Signal[bool] { return h.App.sig.librarySyncBusy }

func (h settingsHost) LocalApplied() bool { return h.App.localApplied() }

func (h settingsHost) LocalBackendState() LocalBackendState { return h.App.localBackendState() }

func (h settingsHost) LocalDownloadsDir() string { return h.App.localDownloadsDir() }

func (h settingsHost) MediaCDNAutoStatus() string { return h.App.mediaCDNAutoStatus() }

func (h settingsHost) MediaCDNOptimizerDrawer(off func() bool) { h.App.mediaCDNOptimizerDrawer(off) }

func (h settingsHost) MobileHeaderBar(key string, backLabel string, title string, onBack func(), right func()) {
	h.App.mobileHeaderBar(key, backLabel, title, onBack, right)
}

func (h settingsHost) MobileSettingsPending() *string { return &h.App.mobileSettingsPending }

func (h settingsHost) MobileSettingsSection() string { return h.App.mobileSettingsSection() }

func (h settingsHost) MobileSettingsSectionSignal() *ui.Signal[string] {
	return h.App.sig.mobileSettingsSection
}

func (h settingsHost) MvCapable() *ui.Signal[bool] { return h.App.sig.mvCapable }

func (h settingsHost) NoLocalAccount() *ui.Signal[bool] { return h.App.sig.noLocalAccount }

func (h settingsHost) NotifyPermission() func() shell.NotifyPermission { return h.App.NotifyPermission }

func (h settingsHost) OpenSyncGuide(source syncGuideSource, accountID string) {
	h.App.openSyncGuide(source, accountID)
}

func (h settingsHost) PageBottomInset() float32 { return h.App.pageBottomInset() }

func (h settingsHost) PageMotion() bool { return h.App.PageMotion }

func (h settingsHost) PageWidth() float32 { return h.App.pageWidth() }

func (h settingsHost) PickDRMFile() func(done func(name string, data []byte, err string)) {
	return h.App.PickDRMFile
}

func (h settingsHost) PickImageFile() func(done func(name string, contentType string, data []byte, err string)) {
	return h.App.PickImageFile
}

func (h settingsHost) Player() *Playback { return h.App.Player }

func (h settingsHost) PlayerSettings() { h.App.playerSettings() }

func (h settingsHost) PresenceMotion(phases style.Attr, tr *ui.Transition) style.Attr {
	return h.App.presenceMotion(phases, tr)
}

func (h settingsHost) RememberSetupReturn(key string, keyed bool) {
	h.App.rememberSetupReturn(key, keyed)
}

func (h settingsHost) RequestNotifyPermission() func(done func(shell.NotifyPermission)) {
	return h.App.RequestNotifyPermission
}

func (h settingsHost) RevConfig() *ui.Signal[uint64] { return h.App.sig.revConfig }

func (h settingsHost) RevConn() *ui.Signal[uint64] { return h.App.sig.revConn }

func (h settingsHost) RevDRM() *ui.Signal[uint64] { return h.App.sig.revDRM }

func (h settingsHost) RevDRMDrag() *ui.Signal[uint64] { return h.App.sig.revDRMDrag }

func (h settingsHost) RevJobStatus() *ui.Signal[uint64] { return h.App.sig.revJobStatus }

func (h settingsHost) RevLogin() *ui.Signal[uint64] { return h.App.sig.revLogin }

func (h settingsHost) RevOrderDrag() *ui.Signal[uint64] { return h.App.sig.revOrderDrag }

func (h settingsHost) RevServer() *ui.Signal[uint64] { return h.App.sig.revServer }

func (h settingsHost) RevSettingsForm() *ui.Signal[uint64] { return h.App.sig.revSettingsForm }

func (h settingsHost) RevThemeDraft() *ui.Signal[uint64] { return h.App.sig.revThemeDraft }

func (h settingsHost) RevThemes() *ui.Signal[uint64] { return h.App.sig.revThemes }

func (h settingsHost) RevUpdater() *ui.Signal[uint64] { return h.App.sig.revUpdater }

func (h settingsHost) RevWallpaper() *ui.Signal[uint64] { return h.App.sig.revWallpaper }

func (h settingsHost) RevealDrawer(key string, isOpen func() bool, heightCfg ui.Animation, fadeCfg ui.Animation, innerStyle style.Attr, body func(openProg func() float32)) {
	h.App.revealDrawer(key, isOpen, heightCfg, fadeCfg, innerStyle, body)
}

func (h settingsHost) RevealMotion() style.Attr { return h.App.revealMotion() }

func (h settingsHost) RuntimeSettings() mode.Settings { return h.App.sig.appRuntime.Get().Settings }

func (h settingsHost) Screen() Screen { return h.App.Screen }

func (h settingsHost) ScreenSignal() *ui.Signal[Screen] { return h.App.sig.screen }

func (h settingsHost) ScrollArea(key string, gutter float32, children func()) ui.Element {
	return h.App.scrollArea(key, gutter, children)
}

func (h settingsHost) ScrollGlassEdgeFade(key string, sc ui.Element, st *ui.ScrollState, padTop float32, padBottom float32) {
	h.App.scrollGlassEdgeFade(key, sc, st, padTop, padBottom)
}

func (h settingsHost) ScrollPane(key string, gutter float32, children func(scrollViewport)) ui.Element {
	return h.App.scrollPane(key, gutter, children)
}

func (h settingsHost) ScrollSeen() map[string]float32 { return h.App.scrollSeen }

func (h settingsHost) ScrollState(key string) *ui.ScrollState { return h.App.scrollState(key) }

func (h settingsHost) ScrollbarsAlways() bool { return h.App.ScrollbarsAlways }

func (h settingsHost) Scrolls() map[string]*ui.ScrollState { return h.App.scrolls }

func (h settingsHost) SectionAccountNotice(key string, show func() bool) {
	h.App.sectionAccountNotice(key, show)
}

func (h settingsHost) ServerState() serverStatus { return h.App.serverState() }

func (h settingsHost) SetMobileSettingsSection(sec string) { h.App.setMobileSettingsSection(sec) }

func (h settingsHost) SetThemeEditor(ed *themeEditorState) { h.App.themeEd = ed }

func (h settingsHost) SetWallpaperCache(cache *wallpaperCache) { h.App.wallpapers = cache }

func (h settingsHost) SetWallpaperErr(targetURL string, msg string) {
	h.App.setWallpaperErr(targetURL, msg)
}

func (h settingsHost) Settings() mode.Settings { return h.App.Settings }

func (h settingsHost) SettingsReveal() style.Attr { return h.App.settingsReveal() }

func (h settingsHost) SettingsSkeletonPulse(sectionID string) style.Attr {
	return h.App.settingsSkeletonPulse(sectionID)
}

func (h settingsHost) SetupFolderCard(appliedFn func() bool) { h.App.setupFolderCard(appliedFn) }

func (h settingsHost) ShouldGuideAccountLibrarySync(id string) bool {
	return h.App.shouldGuideAccountLibrarySync(id)
}

func (h settingsHost) Slowed(a ui.Animation) ui.Animation { return h.App.tune.slowed(a) }

func (h settingsHost) StartLocal() { h.App.startLocal() }

func (h settingsHost) StatusBoard(widthFn func() float32) { h.App.statusBoard(widthFn) }

func (h settingsHost) StorageAdviceCard() { h.App.storageAdviceCard() }

func (h settingsHost) Store() *store.Store { return h.App.Store }

func (h settingsHost) Su() setupForm { return h.App.su }

func (h settingsHost) SupportsTagPadding() bool { return h.App.supportsTagPadding() }

func (h settingsHost) SwitchToClassicConsole() func() { return h.App.SwitchToClassicConsole }

func (h settingsHost) SyncGuideDialog() { h.App.syncGuideDialog() }

func (h settingsHost) SyncMasterUnloaded() *ui.Signal[bool] { return h.App.sig.syncMasterUnloaded }

func (h settingsHost) ThemeByID(id string) *themes.Theme { return h.App.themeByID(id) }

func (h settingsHost) ThemeEd() *themeEditorState { return h.App.themeEd }

func (h settingsHost) Tokens() *Tokens { return h.App.tokens() }

func (h settingsHost) ToolStatColor(toolID string) style.Color { return h.App.toolStatColor(toolID) }

func (h settingsHost) ToolStatText(toolID string) string { return h.App.toolStatText(toolID) }

func (h settingsHost) ToolSubText(toolID string) string { return h.App.toolSubText(toolID) }

func (h settingsHost) UiCtx() *ui.Context { return h.App.uiCtx() }

func (h settingsHost) Unreachable() bool { return h.App.unreachable() }

func (h settingsHost) Updater() *updater.Updater { return h.App.Updater }

func (h settingsHost) UpgradeTool(id string) *client.UpgradeTool { return h.App.upgradeTool(id) }

func (h settingsHost) WallpaperBackdropPalette(c *ui.Context) wallpaperBackdropPalette {
	return h.App.wallpaperBackdropPalette(c)
}

func (h settingsHost) WallpaperCanvasContrast(th *themes.Theme, dark bool, osAccent style.Color) float64 {
	return h.App.wallpaperCanvasContrast(th, dark, osAccent)
}

func (h settingsHost) WallpaperErrFor(targetURL string) string {
	return h.App.wallpaperErrFor(targetURL)
}

func (h settingsHost) Wallpapers() *wallpaperCache { return h.App.wallpapers }

func (h settingsHost) WatchScroll(key string, st *ui.ScrollState) { h.App.watchScroll(key, st) }

func (a *App) groupHeading(title string, fields []*configField) {
	settingsui.View{Host: settingsHost{a}}.GroupHeading(title, fields)
}

func (a *App) dependentFields(group string, fields []*configField, firstChild string) {
	settingsui.View{Host: settingsHost{a}}.DependentFields(group, fields, firstChild)
}

func (a *App) lyricsSettings(fields []*configField) {
	settingsui.View{Host: settingsHost{a}}.LyricsSettings(fields)
}

func (a *App) codecSettings(fields []*configField) {
	settingsui.View{Host: settingsHost{a}}.CodecSettings(fields)
}

func (a *App) alacRemoteRepairActive() bool {
	return settingsui.View{Host: settingsHost{a}}.AlacRemoteRepairActive()
}

func (a *App) integritySettings(fields []*configField) {
	settingsui.View{Host: settingsHost{a}}.IntegritySettings(fields)
}

func (a *App) savedCodecLists(f *configField) (on []string, off []string) {
	return settingsui.View{Host: settingsHost{a}}.SavedCodecLists(f)
}

func (a *App) bindOrderRoot(root ui.Element) {
	settingsui.View{Host: settingsHost{a}}.BindOrderRoot(root)
}

func (a *App) codecDragGhost() { settingsui.View{Host: settingsHost{a}}.CodecDragGhost() }

func (a *App) mediaCDNAutoRow(f *configField) {
	settingsui.View{Host: settingsHost{a}}.MediaCDNAutoRow(f)
}

func (a *App) openAccountDevicesForJob(j *store.Job, acctHint string) {
	settingsui.View{Host: settingsHost{a}}.OpenAccountDevicesForJob(j, acctHint)
}

func (a *App) syncAccounts() { settingsui.View{Host: settingsHost{a}}.SyncAccounts() }

func (a *App) openConfirm(pc *pendingChange) { settingsui.View{Host: settingsHost{a}}.OpenConfirm(pc) }

func (a *App) clearFieldDraft(key string) bool {
	return settingsui.View{Host: settingsHost{a}}.ClearFieldDraft(key)
}

func (a *App) confirmMoveTempDir(target string) {
	settingsui.View{Host: settingsHost{a}}.ConfirmMoveTempDir(target)
}

func (a *App) localAccountState() localAccountStatus {
	return settingsui.View{Host: settingsHost{a}}.LocalAccountState()
}

func (a *App) computeLocalAccountMissing() bool {
	return settingsui.View{Host: settingsHost{a}}.ComputeLocalAccountMissing()
}

func (a *App) effectiveDRMCaps() (hasEnabled bool, can4K bool) {
	return settingsui.View{Host: settingsHost{a}}.EffectiveDRMCaps()
}

func (a *App) computeClassicSupported() bool {
	return settingsui.View{Host: settingsHost{a}}.ComputeClassicSupported()
}

func (a *App) computeMVSupported() bool {
	return settingsui.View{Host: settingsHost{a}}.ComputeMVSupported()
}

func (a *App) computeDRMPoolSupported() bool {
	return settingsui.View{Host: settingsHost{a}}.ComputeDRMPoolSupported()
}

func (a *App) localAccountMissing() bool {
	return settingsui.View{Host: settingsHost{a}}.LocalAccountMissing()
}

func (a *App) computeLibrarySyncBusy() bool {
	return settingsui.View{Host: settingsHost{a}}.ComputeLibrarySyncBusy()
}

func (a *App) computeSyncMasterUnloaded() bool {
	return settingsui.View{Host: settingsHost{a}}.ComputeSyncMasterUnloaded()
}

func (a *App) librarySyncBusy() bool { return settingsui.View{Host: settingsHost{a}}.LibrarySyncBusy() }

func (a *App) classicSupported() bool {
	return settingsui.View{Host: settingsHost{a}}.ClassicSupported()
}

func (a *App) mvSupported() bool { return settingsui.View{Host: settingsHost{a}}.MvSupported() }

func (a *App) drmPoolSupported() bool {
	return settingsui.View{Host: settingsHost{a}}.DrmPoolSupported()
}

func (a *App) fieldOff(f *configField) bool {
	return settingsui.View{Host: settingsHost{a}}.FieldOff(f)
}

func (a *App) fieldHidden(f *configField) bool {
	return settingsui.View{Host: settingsHost{a}}.FieldHidden(f)
}

func (a *App) fieldRow(f *configField) { settingsui.View{Host: settingsHost{a}}.FieldRow(f) }

func (a *App) remoteServerMaxRPS() float64 {
	return settingsui.View{Host: settingsHost{a}}.RemoteServerMaxRPS()
}

func (a *App) chooseLocalFolder(key string, start string, apply func(string)) {
	settingsui.View{Host: settingsHost{a}}.ChooseLocalFolder(key, start, apply)
}

func (a *App) browserFilesStatus() *ui.Signal[BrowserFileStatus] {
	return settingsui.View{Host: settingsHost{a}}.BrowserFilesStatus()
}

func (a *App) browserFilesPromptBanner() {
	settingsui.View{Host: settingsHost{a}}.BrowserFilesPromptBanner()
}

func (a *App) browserFilesRow(files *BrowserFiles) {
	settingsui.View{Host: settingsHost{a}}.BrowserFilesRow(files)
}

func (a *App) accountSession() { settingsui.View{Host: settingsHost{a}}.AccountSession() }

func (a *App) loginErrorBlock(fontSize float32, animate bool, read func() (code string, reason string)) {
	settingsui.View{Host: settingsHost{a}}.LoginErrorBlock(fontSize, animate, read)
}

func (a *App) settingsChildren(visible func() bool, rows func()) {
	settingsui.View{Host: settingsHost{a}}.SettingsChildren(visible, rows)
}

func (a *App) runTest(addr string, now time.Time) {
	settingsui.View{Host: settingsHost{a}}.RunTest(addr, now)
}

func (a *App) appearanceSettings() { settingsui.View{Host: settingsHost{a}}.AppearanceSettings() }

func (a *App) appearancePreferences() { settingsui.View{Host: settingsHost{a}}.AppearancePreferences() }

func (a *App) fontSettingRow() { settingsui.View{Host: settingsHost{a}}.FontSettingRow() }

func (a *App) cliSettingRow() { settingsui.View{Host: settingsHost{a}}.CliSettingRow() }

func (a *App) shareExtensionSettingRow() {
	settingsui.View{Host: settingsHost{a}}.ShareExtensionSettingRow()
}

func (a *App) isBrowserHost() bool { return settingsui.View{Host: settingsHost{a}}.IsBrowserHost() }

func (a *App) aboutSettings() { settingsui.View{Host: settingsHost{a}}.AboutSettings() }

func (a *App) editableCombo(spec editableComboSpec) {
	settingsui.View{Host: settingsHost{a}}.EditableCombo(spec)
}

func (a *App) musicVideoSettings() { settingsui.View{Host: settingsHost{a}}.MusicVideoSettings() }

func (a *App) mvEffectiveQuality() string {
	return settingsui.View{Host: settingsHost{a}}.MvEffectiveQuality()
}

func (a *App) mvEffectiveCodec() string {
	return settingsui.View{Host: settingsHost{a}}.MvEffectiveCodec()
}

func (a *App) bindDRMOrderRoot(root ui.Element) {
	settingsui.View{Host: settingsHost{a}}.BindDRMOrderRoot(root)
}

func (a *App) drmDragGhost() { settingsui.View{Host: settingsHost{a}}.DrmDragGhost() }

func (a *App) tagSettings(f *configField) { settingsui.View{Host: settingsHost{a}}.TagSettings(f) }

func (a *App) waited(active bool, since time.Time) bool {
	return settingsui.View{Host: settingsHost{a}}.Waited(active, since)
}

func (a *App) GoSettings(page string) { settingsui.View{Host: settingsHost{a}}.GoSettings(page) }

func (a *App) goSettingsAllowed(page string) {
	settingsui.View{Host: settingsHost{a}}.GoSettingsAllowed(page)
}

func (a *App) showSection(id string) { settingsui.View{Host: settingsHost{a}}.ShowSection(id) }

func (a *App) warmSettings() { settingsui.View{Host: settingsHost{a}}.WarmSettings() }

func (a *App) settingsNeedsWarm() bool {
	return settingsui.View{Host: settingsHost{a}}.SettingsNeedsWarm()
}

func (a *App) beginSettingsWarm() { settingsui.View{Host: settingsHost{a}}.BeginSettingsWarm() }

func (a *App) cancelSettingsWarm() { settingsui.View{Host: settingsHost{a}}.CancelSettingsWarm() }

func (a *App) finishSettingsWarm() { settingsui.View{Host: settingsHost{a}}.FinishSettingsWarm() }

func (a *App) settingsWidth() float32 { return settingsui.View{Host: settingsHost{a}}.SettingsWidth() }

func (a *App) settings() { settingsui.View{Host: settingsHost{a}}.Render() }

func (a *App) showSettingsPage(p settingsPage) bool {
	return settingsui.View{Host: settingsHost{a}}.ShowSettingsPage(p)
}

func (a *App) settingsPageForHost(p settingsPage) settingsPage {
	return settingsui.View{Host: settingsHost{a}}.SettingsPageForHost(p)
}

func (a *App) settingsNavItem(nav ui.Element, navSt *ui.ScrollState, pageSel *ui.Selector[string], navExtent *ui.Memo[float32], idle func() style.Color, bp func() wallpaperBackdropPalette, p settingsPage) {
	settingsui.View{Host: settingsHost{a}}.SettingsNavItem(nav, navSt, pageSel, navExtent, idle, bp, p)
}

func (a *App) navMark(page string) (*ui.SVG, style.Color) {
	return settingsui.View{Host: settingsHost{a}}.NavMark(page)
}

func (a *App) ensureThemeEditor() *themeEditorState {
	return settingsui.View{Host: settingsHost{a}}.EnsureThemeEditor()
}

func (a *App) openThemeEditor(base *themes.Theme, asNew bool, c *ui.Context) {
	settingsui.View{Host: settingsHost{a}}.OpenThemeEditor(base, asNew, c)
}

func (a *App) closeThemeEditor() { settingsui.View{Host: settingsHost{a}}.CloseThemeEditor() }

func (a *App) themePairingRow() { settingsui.View{Host: settingsHost{a}}.ThemePairingRow() }

func (a *App) chooseAndUploadWallpaper(c *ui.Context) {
	settingsui.View{Host: settingsHost{a}}.ChooseAndUploadWallpaper(c)
}

func (a *App) saveThemeEditorDraft() { settingsui.View{Host: settingsHost{a}}.SaveThemeEditorDraft() }
