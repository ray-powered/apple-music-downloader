package ui

import (
	"math"
	"runtime"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
)

// artKey normalizes artwork (template, px) to a deduplicated (key, bucket)
// identity for widgets.Cover.
var artKey = artwork.ViewKey

// Keep the browser's visible grid in the decoded cache. A fixed 2x
// request on a 1x display can evict the entire previous page of tiles.
func (a *App) tileArtPixels(c *ui.Context, size float32) int {
	if !a.BrowserConsole && runtime.GOOS != "js" {
		return int(2 * size)
	}
	scale := max(1, min(2, c.Scale().Get()*c.Zoom()))
	return int(math.Ceil(float64(size * scale)))
}

// holdArt retains a cover entry for a mounted widgets.Cover and returns its
// per-entry ImageSource signal and idempotent release callback.
func (a *App) holdArt(template string, px int) (*ui.Signal[ui.ImageSource], func()) {
	if a.Art == nil {
		return nil, nil
	}
	return a.Art.Hold(template, px)
}

// updateArtSource refreshes a mounted cover's live URL template (for example
// after a presigned URL signature rotation) without churning its Hold.
func (a *App) updateArtSource(template string, px int) {
	if a.Art == nil {
		return
	}
	a.Art.UpdateSource(template, px)
}

// peekArt returns an already-decoded cover without starting a fetch or
// mutating cache state (used as a flight fallback while the larger target size
// decodes).
func (a *App) peekArt(template string, px int) ui.ImageSource {
	if a.Art == nil {
		return nil
	}
	return a.Art.Peek(template, px)
}

// motionPlayer is the motion cover whose master playlist is master, or
// nil: before it opens, while the desktop asks for less motion (no player
// opens for a frame that would not move), and in a render without a window,
// since a player shows in one place at a time. Every view asks for it at
// the album page's largest cover, so that a cover has one player wherever
// it shows, which plays on as the cover flies from a hovered recent cover
// or a hero into the page and back, and lights the page with what it shows
// (motionShown).
func (a *App) motionPlayer(master string) *ui.VideoPlayer {
	c := a.uiCtx()
	if a.Motion == nil || a.NoMotion || master == "" || c.Preferences().ReduceMotion {
		return nil
	}
	if sig, rel := a.Motion.Subscribe(master); sig != nil {
		ui.OnCleanup(rel)
		_ = sig.Get()
	}
	return a.Motion.Get(master, 2*pageCover)
}

// motionShown reports whether master's motion cover plays somewhere, for
// a view lit by the palette of what the cover shows.
func (a *App) motionShown(master string) bool {
	c := a.uiCtx()
	if a.Motion == nil || a.NoMotion || master == "" || c.Preferences().ReduceMotion {
		return false
	}
	if sig, rel := a.Motion.Subscribe(master); sig != nil {
		ui.OnCleanup(rel)
		_ = sig.Get()
	}
	return a.Motion.Has(master)
}

// motionActive reports whether master already has a ready motion cover player
// without subscribing or registering an OnCleanup callback (safe in stepFlight).
func (a *App) motionActive(master string) bool {
	c := a.uiCtx()
	if a.Motion == nil || a.NoMotion || master == "" || (c != nil && c.Preferences().ReduceMotion) {
		return false
	}
	return a.Motion.Has(master)
}

// holdMotion keeps an actively displayed VideoPlayer alive past idleClose
// until its ShowCover element unmounts.
func (a *App) holdMotion(p *ui.VideoPlayer) func() {
	if a.Motion == nil {
		return nil
	}
	return a.Motion.Hold(p)
}
