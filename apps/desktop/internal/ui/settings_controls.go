package ui

import (
	"github.com/egoist/mygo/style"

	"amdl/apps/desktop/internal/ui/uikit"
)

// Put the rule and guide inside the animated subtree. MyGo skips partially
// collapsed children when drawing dividers on their parent.
func (a *App) settingsChildren(visible func() bool, rows func()) {
	uikit.SettingsChildRows(visible, a.settingsReveal(), rows)
}

// Reflow long inputs without remounting them or losing keyboard focus.
func (a *App) settingsInputColumns() style.Attr {
	return style.Columns(func() style.TrackList {
		if a.settingsWidth() < 720 {
			return style.Tracks(style.Fr(1))
		}
		return style.Tracks(style.Fr(1), style.Fixed(360))
	})
}
