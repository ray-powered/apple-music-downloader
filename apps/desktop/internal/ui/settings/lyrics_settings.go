package settings

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
)

func (a View) lyricsSwitch(f *ConfigField, format, title string) {
	read := func() bool {
		return slices.Contains(uikit.Strs(a.ConfigVal(f.Key)), format)
	}
	on := ui.NewSignal(ui.Untrack(read))
	ui.Watch(read, func(v, _ bool) { on.Set(v) })
	uikit.Toggle(f.Key+format, on, title).Disabled(a.controlOff(f)).OnChange(func() {
		next := f.withOption(uikit.Strs(a.Store().Config.Value(f.Key)), format, on.Peek())
		a.Store().SetConfig(f.Key, next)
		a.Sync()
	})
}
