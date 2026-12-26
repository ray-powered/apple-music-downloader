package settings

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/shell"
	"amdl/apps/desktop/internal/store"
	playerui "amdl/apps/desktop/internal/ui/player"
	"amdl/apps/desktop/internal/ui/setupupgrade"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/apps/desktop/internal/updater"
	"amdl/internal/client"
	"amdl/internal/themes"
)

// Host provides live state and shell operations to the settings view.
type Host interface {
	AccountsListStore() *ui.Store[[]uikit.AccountSnap]
	Actions() Actions
	ActiveThemeDef() *themes.Theme
	ActiveThemeSelection() themes.Selection
	AlreadyOfferedFaststart() bool
	AutoFocusHome() bool
	BackendSection(id string)
	BindReturnFocus(key string, el ui.Element)
	BindScrollbar(el ui.Element)
	BrowserConsole() bool
	BrowserDemo() *BrowserDemo
	BrowserFiles() *setupupgrade.BrowserFiles
	CancelPendingRouteJob()
	ClassicCapable() *ui.Signal[bool]
	ConfigVal(key string) any
	Ctx() *ui.Context
	CurrentMediaCDNValue() string
	Demo() bool
	DialogBase(open *ui.Signal[bool], fn func(back ui.Element, panel ui.Element))
	DialogWidth(desktop float32) style.Attr
	Dirs() mode.Dirs
	DrmPoolCapable() *ui.Signal[bool]
	EffectiveTheme() string
	EnsureSignals()
	EnterScreenNow(s uikit.Screen, focusHome bool)
	FadePresence() style.Attr
	FolderPickSeq() *uint64
	FolderState(key string)
	Form() *SettingsForm
	GoScreenAllowed(s uikit.Screen, focusHome bool)
	InputSeq() uint64
	IsDark(c *ui.Context) bool
	IsPhone() bool
	IsPhoneNow() bool
	IsTouch() bool
	LibrarySyncBusySignal() *ui.Signal[bool]
	LocalApplied() bool
	LocalBackendState() LocalBackendState
	LocalDownloadsDir() string
	MediaCDNAutoStatus() string
	MediaCDNOptimizerDrawer(off func() bool)
	MobileHeaderBar(key string, backLabel string, title string, onBack func(), right func())
	MobileSettingsPending() *string
	MobileSettingsSection() string
	MobileSettingsSectionSignal() *ui.Signal[string]
	MvCapable() *ui.Signal[bool]
	NoLocalAccount() *ui.Signal[bool]
	NotifyPermission() func() shell.NotifyPermission
	OpenSetup(m mode.Kind)
	OpenSyncGuide(source setupupgrade.SyncGuideSource, accountID string)
	OpenUpdateNotes()
	OpenUpgradeToolGuide(toolID string, first bool)
	PageBottomInset() float32
	PageMotion() bool
	PageWidth() float32
	PickDRMFile() func(done func(name string, data []byte, err string))
	PickImageFile() func(done func(name string, contentType string, data []byte, err string))
	Player() *playerui.Playback
	PlayerSettings()
	PresenceMotion(phases style.Attr, tr *ui.Transition) style.Attr
	RememberSetupReturn(key string, keyed bool)
	RequestNotifyPermission() func(done func(shell.NotifyPermission))
	RevConfig() *ui.Signal[uint64]
	RevConn() *ui.Signal[uint64]
	RevDRM() *ui.Signal[uint64]
	RevDRMDrag() *ui.Signal[uint64]
	RevJobStatus() *ui.Signal[uint64]
	RevLogin() *ui.Signal[uint64]
	RevOrderDrag() *ui.Signal[uint64]
	RevServer() *ui.Signal[uint64]
	RevSettingsForm() *ui.Signal[uint64]
	RevThemeDraft() *ui.Signal[uint64]
	RevThemes() *ui.Signal[uint64]
	RevUpdater() *ui.Signal[uint64]
	RevWallpaper() *ui.Signal[uint64]
	RevealDrawer(key string, isOpen func() bool, heightCfg ui.Animation, fadeCfg ui.Animation, innerStyle style.Attr, body func(openProg func() float32))
	RevealMotion() style.Attr
	RuntimeSettings() mode.Settings
	Screen() uikit.Screen
	ScreenSignal() *ui.Signal[uikit.Screen]
	ScrollArea(key string, gutter float32, children func()) ui.Element
	ScrollGlassEdgeFade(key string, sc ui.Element, st *ui.ScrollState, padTop float32, padBottom float32)
	ScrollPane(key string, gutter float32, children func(uikit.ScrollViewport)) ui.Element
	ScrollSeen() map[string]float32
	ScrollState(key string) *ui.ScrollState
	ScrollbarsAlways() bool
	Scrolls() map[string]*ui.ScrollState
	SectionAccountNotice(key string, show func() bool)
	ServerState() uikit.ServerStatus
	SetMobileSettingsSection(sec string)
	SetThemeEditor(ed *ThemeEditorState)
	SetWallpaperCache(cache *wallpaperui.Cache)
	SetWallpaperErr(targetURL string, msg string)
	Settings() mode.Settings
	SettingsReveal() style.Attr
	SettingsSkeletonPulse(sectionID string) style.Attr
	SetupBlocksNavigation() bool
	SetupFolderCard(appliedFn func() bool)
	ShouldGuideAccountLibrarySync(id string) bool
	Slowed(a ui.Animation) ui.Animation
	StartLocal()
	StatusBoard(widthFn func() float32)
	StorageAdviceCard()
	Store() *store.Store
	Su() setupupgrade.SetupForm
	SupportsTagPadding() bool
	SwitchToClassicConsole() func()
	Sync()
	SyncGuideDialog()
	SyncMasterUnloaded() *ui.Signal[bool]
	ThemeByID(id string) *themes.Theme
	ThemeEd() *ThemeEditorState
	Tokens() *uitheme.Tokens
	ToolStatColor(toolID string) style.Color
	ToolStatText(toolID string) string
	ToolSubText(toolID string) string
	UiCtx() *ui.Context
	Unreachable() bool
	Updater() *updater.Updater
	UpgradeTool(id string) *client.UpgradeTool
	WallpaperBackdropPalette(c *ui.Context) wallpaperui.WallpaperBackdropPalette
	WallpaperCanvasContrast(th *themes.Theme, dark bool, osAccent style.Color) float64
	WallpaperErrFor(targetURL string) string
	Wallpapers() *wallpaperui.Cache
	WatchScroll(key string, st *ui.ScrollState)
}

// View binds the screen to its host without copying application state.
type View struct{ Host }
