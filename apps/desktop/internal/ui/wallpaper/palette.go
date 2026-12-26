package wallpaper

import (
	"github.com/egoist/mygo/style"
)

// WallpaperBackdropPalette holds ink and gentle wash colors for bare typography
// sitting directly over the wallpaper canvas (Settings sub-navigation & bare
// section headings). When inverted is false, every field resolves to the
// standard theme token with zero visual difference.
type WallpaperBackdropPalette struct {
	Inverted bool
	Fg       style.Color
	Muted    style.Color
	Accent   style.Color
	Line     style.Color
	ActiveBg style.Color
	HoverBg  style.Color
}
