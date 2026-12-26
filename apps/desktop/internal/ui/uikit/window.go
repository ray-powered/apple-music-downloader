package uikit

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

var appsByContext sync.Map // map[*ui.Context]Window

func BindWindowApp(c *ui.Context, a Window) {
	if c == nil || a == nil {
		return
	}
	appsByContext.Store(c, a)
	ui.OnCleanup(func() {
		appsByContext.Delete(c)
	})
}

// windowApp resolves the main window for shared controls. Standalone
// widgets and secondary panels need not have an App.
func windowApp(c *ui.Context) Window {
	v, _ := appsByContext.Load(c)
	a, _ := v.(Window)
	return a
}

// Window supplies window-specific behavior to shared controls.
type Window interface {
	SettingsContentWidth() float32
	ObserveUserInput(ev ui.InputEvent)
	InputSeq() uint64
	TabSeq() uint64
	LastInputKey() ui.Key
	LastInputMods() ui.Modifiers
	ControlMotion(label string, anim ui.Animation) ui.Animation
}
