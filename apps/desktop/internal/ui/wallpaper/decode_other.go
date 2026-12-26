//go:build !js

package wallpaper

import (
	"github.com/egoist/mygo/ui"
)

func DecodeWallpaperEntry(raw []byte, needFull bool) (*Entry, error) {
	return decodeWallpaperEntryGo(raw, needFull)
}

func decodeWallpaperFull(raw []byte) (*ui.Bitmap, error) {
	return decodeWallpaperFullGo(raw)
}
