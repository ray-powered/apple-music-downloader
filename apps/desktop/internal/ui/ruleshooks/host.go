package ruleshooks

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
)

// Host provides live state and shell operations to the ruleshooks view.
type Host interface {
	Actions() Actions
	BindScrollbar(el ui.Element)
	ConfigVal(key string) any
	DialogBase(open *ui.Signal[bool], fn func(back ui.Element, panel ui.Element))
	Editors() *EditorState
	EnsureSignals()
	FadeEdges(sc ui.Element, st *ui.ScrollState)
	HookOpen() *ui.Signal[bool]
	HooksListStore() *ui.Store[[]HookSnap]
	IsDesktop() bool
	IsPhone() bool
	IsTouch() bool
	OpenConfirm(pc *uikit.PendingChange)
	PageMotion() bool
	RevConn() *ui.Signal[uint64]
	RevHookForm() *ui.Signal[uint64]
	RevHooks() *ui.Signal[uint64]
	RevRuleForm() *ui.Signal[uint64]
	RevRules() *ui.Signal[uint64]
	RevServer() *ui.Signal[uint64]
	RevTune() *ui.Signal[uint64]
	RevealMotion() style.Attr
	RuleOpen() *ui.Signal[bool]
	RulesListStore() *ui.Store[[]RuleSnap]
	ScaledAttr(base style.Attr, tr ui.Transition, prefix ...style.Attr) style.Attr
	Settings() mode.Settings
	SettingsWidth() float32
	Store() *store.Store
	Sync()
	SyncSheetConnGen() (hookChanged bool, ruleChanged bool)
	UiCtx() *ui.Context
	Waited(active bool, since time.Time) bool
	WatchScroll(key string, st *ui.ScrollState)
}

// View binds the screen to its host without copying application state.
type View struct{ Host }
