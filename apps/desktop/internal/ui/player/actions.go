package player

import (
	"amdl/apps/desktop/internal/mode"
)

// Actions is the subset of desktop actions used by this view.
type Actions interface {
	ApplySettings(s mode.Settings)
	ShowWindow()
}
