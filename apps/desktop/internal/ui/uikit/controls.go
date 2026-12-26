package uikit

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
)

// A settings section can mix ordinary rows, a table or a custom editor.
// Give them the same surface. Keep dividers inside the content inset.
func SettingsCard() ui.Element {
	return Card().Style(style.Radius(uitheme.RadiusTile), style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line))
}

const (
	SettingsRowHeight     = 48
	SettingsHelpHeight    = 58
	SettingsChoiceWidth   = 192
	SettingsStackWidth    = 510
	SettingsWrapHelpWidth = 680
)

func PhoneLayout() bool {
	if c := ui.Current(); c != nil {
		return LayoutModeFor(c.Size().Get().Width) == LayoutPhone
	}
	return false
}
