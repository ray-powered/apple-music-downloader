package uikit

import (
	"github.com/egoist/mygo/ui"
)

func CtxSlowed(c *ui.Context, anim ui.Animation) ui.Animation {
	return ControlMotion(c, "", anim)
}

// A control can be part of a longer recording (e.g. a search tab also
// moves the results). Never truncate that clip for the shorter gesture.
func ControlMotion(c *ui.Context, label string, anim ui.Animation) ui.Animation {
	if a := WindowApp(c); a != nil {
		return a.ControlMotion(label, anim)
	}
	return anim
}
