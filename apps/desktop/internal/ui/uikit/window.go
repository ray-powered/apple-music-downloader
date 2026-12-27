package uikit

import (
	"runtime"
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

// CaptionGap is the room kept between the title bar's buttons and the window
// buttons at its right. Windows' caption buttons are 46 wide and take
// the hover over their whole box, so a button 8 from them is a slip away
// from Close; the other systems' controls are small and round.
var CaptionGap = captionGapFor(runtime.GOOS)

func captionGapFor(goos string) float32 {
	if goos == "windows" {
		return 16
	}
	return 8
}

// TitleBarInset returns the edge padding needed for controls inside the
// window's title-bar band so they stay clear of platform window buttons
// (macOS traffic lights on the left, Windows/GTK CSD buttons on the right
// or left) while preserving base padding when no controls sit on that side.
func TitleBarInset(inset, base float32) float32 {
	if inset > 0 {
		return max(base, inset+CaptionGap)
	}
	return base
}

// TitleClearance tracks the active album title bar's leading (Back) and
// trailing (actions) widths so the centered title-bar mini player can stay
// fixed at window center whenever space permits and yield cleanly only when
// narrow windows would otherwise collide with the buttons.
type TitleClearance struct {
	LeftOwner, RightOwner ui.Element
	LeftW, RightW         *ui.Signal[float32]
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
