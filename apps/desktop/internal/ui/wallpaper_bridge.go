package ui

import (
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/store"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/internal/themes"
)

const wallpaperCacheKeep = wallpaperui.WallpaperCacheKeep

type wallpaperEntry = wallpaperui.Entry
type wallVisLayer = wallpaperui.WallVisLayer
type wallpaperLiveState = wallpaperui.LiveState
type wallpaperCache = wallpaperui.Cache
type presentedWallpaper = wallpaperui.Presented
type wallpaperBackdropPalette = wallpaperui.WallpaperBackdropPalette

type wallpaperHost struct{ *App }

func (h wallpaperHost) ActiveThemeDef() *themes.Theme { return h.App.activeThemeDef() }

func (h wallpaperHost) Art() *artwork.Cache { return h.App.Art }

func (h wallpaperHost) ArtKey(template string, px int) (string, int) { return artKey(template, px) }

func (h wallpaperHost) BumpSignal(sig *ui.Signal[uint64]) { bumpSignal(sig) }

func (h wallpaperHost) CurrentWallpaperCoverTpl() string { return h.App.currentWallpaperCoverTpl() }

func (h wallpaperHost) HoldArt(template string, px int) (*ui.Signal[ui.ImageSource], func()) {
	return h.App.holdArt(template, px)
}

func (h wallpaperHost) IsDark(c *ui.Context) bool { return h.App.isDark(c) }

func (h wallpaperHost) LiveLayers() *map[*ui.Context]*wallpaperLiveState { return &h.App.wallLive }

func (h wallpaperHost) PageMotion() bool { return h.App.PageMotion }

func (h wallpaperHost) PeekArt(template string, px int) ui.ImageSource {
	return h.App.peekArt(template, px)
}

func (h wallpaperHost) Presented() *presentedWallpaper { return &h.App.wallpaperPresented }

func (h wallpaperHost) RawTokens(c *ui.Context) *Tokens { return h.App.rawTokens(c) }

func (h wallpaperHost) RevThemeDraft() *ui.Signal[uint64] { return h.App.sig.revThemeDraft }

func (h wallpaperHost) RevThemes() *ui.Signal[uint64] { return h.App.sig.revThemes }

func (h wallpaperHost) RevWallpaper() *ui.Signal[uint64] { return h.App.sig.revWallpaper }

func (h wallpaperHost) RevWallpaperPresented() *ui.Signal[uint64] {
	return h.App.sig.revWallpaperPresented
}

func (h wallpaperHost) SetWallpaperErr(targetURL string, msg string) {
	h.App.setWallpaperErr(targetURL, msg)
}

func (h wallpaperHost) SetWallpaperPresented(next presentedWallpaper) {
	h.App.setWallpaperPresented(next)
}

func (h wallpaperHost) Slowed(a ui.Animation) ui.Animation { return h.App.tune.slowed(a) }

func (h wallpaperHost) Store() *store.Store { return h.App.Store }

func (h wallpaperHost) WallpaperCache() *wallpaperCache {
	if h.App.wallpapers == nil {
		h.App.wallpapers = wallpaperui.NewCache()
	}
	return h.App.wallpapers
}

func (h wallpaperHost) WallpaperErrURL() string { return h.App.wallpaperErrURL }

func (h wallpaperHost) WallpaperURLForSide(th *themes.Theme, dark bool) string {
	return h.App.wallpaperURLForSide(th, dark)
}

func (a *App) wallpaperLayer() { wallpaperui.View{Host: wallpaperHost{a}}.Layer() }
