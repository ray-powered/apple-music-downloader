//go:build js

package wallpaper

import (
	"crypto/sha256"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/browserimage"
)

const wallpaperMaxSideJS = 1920

// Keep only a thumbnail while blur is on. If the user later lowers blur to 0,
// ensureFull re-fetches the image on demand instead of pinning raw bytes in RAM.
func DecodeWallpaperEntry(raw []byte, needFull bool) (*Entry, error) {
	if err := validateWallpaperDimensions(raw); err != nil {
		return nil, err
	}
	limit := wallpaperSmallSide
	if needFull {
		limit = wallpaperMaxSideJS
	}
	ib, err := browserimage.Decode(raw, limit)
	if err != nil {
		return decodeWallpaperEntryGo(raw, needFull)
	}
	defer ib.Close()
	small, err := ib.Fit(wallpaperSmallSide)
	if err != nil {
		return decodeWallpaperEntryGo(raw, needFull)
	}
	sw, sh := small.Rect.Dx(), small.Rect.Dy()
	entry := &Entry{
		Small:     rgbaBytesToFloatRGB(small.Pix, sw, sh),
		Sw:        sw,
		Sh:        sh,
		rawDigest: sha256.Sum256(raw),
		hasDigest: true,
		Loaded:    true,
	}
	populateWallpaperStats(entry)
	if needFull {
		full, err := ib.Fit(wallpaperMaxSideJS)
		if err != nil {
			return decodeWallpaperEntryGo(raw, true)
		}
		entry.Bmp = ui.NewBitmap(full)
	}
	return entry, nil
}

func decodeWallpaperFull(raw []byte) (*ui.Bitmap, error) {
	if err := validateWallpaperDimensions(raw); err != nil {
		return nil, err
	}
	ib, err := browserimage.Decode(raw, wallpaperMaxSideJS)
	if err != nil {
		return decodeWallpaperFullGo(raw)
	}
	defer ib.Close()
	full, err := ib.Fit(wallpaperMaxSideJS)
	if err != nil {
		return decodeWallpaperFullGo(raw)
	}
	return ui.NewBitmap(full), nil
}
