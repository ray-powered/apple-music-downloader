package ui

// titleAlbumChromeVisible reports whether the album title-bar controls (Back
// and page actions) are still visible and need clearance from the centered
// title-bar mini player.
func (a *App) titleAlbumChromeVisible() bool {
	_ = a.sig.fly.Get()
	if a.sig.screen.Get() == ScreenAlbum {
		return true
	}
	f := &a.fly
	if !f.moving {
		return false
	}
	if f.growing() {
		return a.lateShown() > 0
	}
	return f.q > f.partsFrom()
}
