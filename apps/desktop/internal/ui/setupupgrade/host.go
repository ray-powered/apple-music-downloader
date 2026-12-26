package setupupgrade

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/setup"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/updater"
)

// Host provides live state and shell operations to the setupupgrade view.
type Host interface {
	Actions() Actions
	AppVersion() string
	BindReturnFocus(key string, el ui.Element)
	BindScrollbar(el ui.Element)
	BrowserFiles() *BrowserFiles
	BrowserMode() bool
	ChooseLocalFolder(key string, start string, apply func(string))
	ClearFieldDraft(key string) bool
	ConfigVal(key string) any
	Demo() bool
	DemoActiveScenario() string
	DemoScenario() func(name string)
	DialogBase(open *ui.Signal[bool], fn func(back ui.Element, panel ui.Element))
	DialogWidth(desktop float32) style.Attr
	Dirs() mode.Dirs
	EnsureSettingsSignals()
	EnsureSignals()
	FadeEdges(sc ui.Element, st *ui.ScrollState)
	FlatBackdrop() bool
	FolderPickSeq() *uint64
	GoSettings(page string)
	GoSettingsAllowed(page string)
	Guide() *GuideFields
	HasWrapperURL() bool
	InputSeq() uint64
	IsPhone() bool
	LeaveSetup(s uikit.Screen)
	LibrarySyncBusy() bool
	LocalDownloadsDir() string
	LoginErrorBlock(fontSize float32, animate bool, read func() (code string, reason string))
	MarkBrowserSetupDone() func()
	MarkWASMWelcomeSeen() func(version string)
	NoMotion() bool
	NotesVisible() bool
	OpenSetup(m mode.Kind)
	RememberSetupReturn(key string, keyed bool)
	RevConfig() *ui.Signal[uint64]
	RevConn() *ui.Signal[uint64]
	RevLogin() *ui.Signal[uint64]
	RevServer() *ui.Signal[uint64]
	RevSettingsForm() *ui.Signal[uint64]
	RevSetup() *ui.Signal[uint64]
	RevUpdater() *ui.Signal[uint64]
	RevWrapperConnect() *ui.Signal[uint64]
	RevealMotion() style.Attr
	RuntimeSettings() mode.Settings
	Screen() uikit.Screen
	SetNotesVisible(v bool)
	SetScreen(next uikit.Screen)
	SetSettings(next mode.Settings)
	SetSkippedVersion(version string)
	Settings() mode.Settings
	SettingsReveal() style.Attr
	Setup() *setup.Setup
	SetupCloseKeyed() *bool
	SetupFocusSeq() uint64
	SetupForm() *SetupForm
	SetupReturnKeyed() bool
	SidebarCardPadding() style.Attr
	SidebarCompact() bool
	Store() *store.Store
	SwitchToClassicConsole() func()
	Sync()
	SyncConnectionSettings(next mode.Settings)
	SyncGuide() *ui.Signal[*SyncGuideState]
	Theme() string
	UpdateNotesOpen() *ui.Signal[bool]
	Updater() *updater.Updater
	Waited(active bool, since time.Time) bool
	WinHeight() float32
	WrapperConnectOpen() *ui.Signal[bool]
	WrapperState() **WrapperConnectState
}

// View binds the screen to its host without copying application state.
type View struct{ Host }
