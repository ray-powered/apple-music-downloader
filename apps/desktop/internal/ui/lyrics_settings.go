package ui

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
)

func (a *App) lyricsSwitch(f *configField, format, title string) {
	read := func() bool {
		return slices.Contains(uikit.Strs(a.configVal(f.key)), format)
	}
	on := ui.NewSignal(ui.Untrack(read))
	ui.Watch(read, func(v, _ bool) { on.Set(v) })
	uikit.Toggle(f.key+format, on, title).Disabled(a.controlOff(f)).OnChange(func() {
		next := f.withOption(uikit.Strs(a.Store.Config.Value(f.key)), format, on.Peek())
		a.Store.SetConfig(f.key, next)
		a.Sync()
	})
}
