package uikit

import (
	s "github.com/egoist/mygo/style"

	uitheme "amdl/apps/desktop/internal/ui/theme"
)

// LightCoverBorder returns the subtle 1 DIP hairline outline for covers on
// light surfaces, resolving to transparent in dark mode at paint time.
func LightCoverBorder() s.Color {
	return uitheme.AdaptiveInk.CoverBorder
}
