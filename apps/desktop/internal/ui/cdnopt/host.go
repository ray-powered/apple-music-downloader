package cdnopt

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
)

// Host provides live state and shell operations to the cdnopt view.
type Host interface {
	CDNState() *State
	ConfigVal(key string) any
	Drafts() map[string]string
	Errors() map[string]string
	FadePresence() style.Attr
	IsPhone() bool
	OnSettingsScreen() bool
	PageMotion() bool
	RevConfig() *ui.Signal[uint64]
	RevSettingsForm() *ui.Signal[uint64]
	RevTune() *ui.Signal[uint64]
	RevealDrawer(key string, isOpen func() bool, heightCfg ui.Animation, fadeCfg ui.Animation, innerStyle style.Attr, body func(openProg func() float32))
	RevealMotion() style.Attr
	SettingsWidth() float32
	Slowed(a ui.Animation) ui.Animation
	Store() *store.Store
	Sync()
}

// View binds the screen to its host without copying application state.
type View struct{ Host }
