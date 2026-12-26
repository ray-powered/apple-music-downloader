package settings

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

func (a View) MediaCDNAutoRow(f *ConfigField) {
	ui.Column().Children(func() {
		a.FieldRow(f)
		a.SettingsChildren(func() bool { return a.ConfigVal(f.Key) == true }, func() {
			ui.Row().Style(style.Gap(12), style.Dynamic(func() style.Attr {
				if a.IsPhone() {
					return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Padding(8, 0), style.Gap(4), style.MinHeight(uikit.SettingsRowHeight))
				}
				return style.Of(style.Direction(style.Horizontal), style.Align(style.Center), style.Height(uikit.SettingsRowHeight))
			})).Children(func() {
				ui.Text(locales.FieldMediaCDNStatus()).Style(uikit.ChildLabel(), style.NoShrink(true))
				uikit.SettingsHelp(a.MediaCDNAutoStatus).Style(style.Dynamic(func() style.Attr {
					if a.IsPhone() {
						return style.Of(style.Width(style.Fill), style.TextAlign(style.Start))
					}
					return style.Of(style.Grow(1), style.MinWidth(0), style.TextAlign(style.End))
				}))
			})
		})
	})
}
