package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

func (a *App) mediaCDNAutoRow(f *configField) {
	ui.Column().Children(func() {
		a.fieldRow(f)
		a.settingsChildren(func() bool { return a.configVal(f.key) == true }, func() {
			ui.Row().Style(style.Gap(12), style.Dynamic(func() style.Attr {
				if a.isPhone() {
					return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Padding(8, 0), style.Gap(4), style.MinHeight(settingsRowHeight))
				}
				return style.Of(style.Direction(style.Horizontal), style.Align(style.Center), style.Height(settingsRowHeight))
			})).Children(func() {
				ui.Text(locales.FieldMediaCDNStatus()).Style(uikit.ChildLabel(), style.NoShrink(true))
				uikit.SettingsHelp(a.mediaCDNAutoStatus).Style(style.Dynamic(func() style.Attr {
					if a.isPhone() {
						return style.Of(style.Width(style.Fill), style.TextAlign(style.Start))
					}
					return style.Of(style.Grow(1), style.MinWidth(0), style.TextAlign(style.End))
				}))
			})
		})
	})
}
