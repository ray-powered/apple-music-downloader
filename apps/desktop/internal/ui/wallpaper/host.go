package wallpaper

import (
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/store"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/internal/themes"
)

// Host provides live state and shell operations to the wallpaper view.
type Host interface {
	ActiveThemeDef() *themes.Theme
	Art() *artwork.Cache
	ArtKey(template string, px int) (string, int)
	BumpSignal(sig *ui.Signal[uint64])
	CurrentWallpaperCoverTpl() string
	HoldArt(template string, px int) (*ui.Signal[ui.ImageSource], func())
	IsDark(c *ui.Context) bool
	LiveLayers() *map[*ui.Context]*LiveState
	PageMotion() bool
	PeekArt(template string, px int) ui.ImageSource
	Presented() *Presented
	RawTokens(c *ui.Context) *uitheme.Tokens
	RevThemeDraft() *ui.Signal[uint64]
	RevThemes() *ui.Signal[uint64]
	RevWallpaper() *ui.Signal[uint64]
	RevWallpaperPresented() *ui.Signal[uint64]
	SetWallpaperErr(targetURL string, msg string)
	SetWallpaperPresented(next Presented)
	Slowed(a ui.Animation) ui.Animation
	Store() *store.Store
	WallpaperCache() *Cache
	WallpaperErrURL() string
	WallpaperURLForSide(th *themes.Theme, dark bool) string
}

// View binds the screen to its host without copying application state.
type View struct{ Host }
