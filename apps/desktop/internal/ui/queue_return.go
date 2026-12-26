package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"amdl/internal/domain"
)

// The queue is unmounted while the page is at rest. Resolve the return
// against its newly laid out covers, not the boxes saved on the way in.
// A reversal partway through opening keeps its existing path and velocity.
func (f *flight) queueReturn() bool {
	return f.closeDetail && !f.still && (strings.HasPrefix(f.from, "now:") ||
		f.under == ScreenQueue && (strings.HasPrefix(f.from, "hero:") ||
			strings.HasPrefix(f.from, "wall:") || strings.HasPrefix(f.from, "row:")))
}

func (f *flight) awaitingQueueReturn() bool {
	return f.q == 1 && !f.animStarted && f.queueReturn()
}

func (f *flight) visibleQueueCover(key string) bool {
	for _, reg := range f.sources {
		if !f.onScreenLayer(reg.hasScreen, reg.screen, f.under) {
			continue
		}
		if reg.part != partCover || reg.from != key || !reg.el.Valid() {
			continue
		}
		box := reg.el.Bounds()
		if box.W <= 0 || box.H <= 0 {
			continue
		}
		if strings.HasPrefix(key, "now:") {
			return true // sidebar cards are outside f.main
		}
		if !f.onScreen(box) {
			continue
		}
		// Virtualized rows may still be mounted behind the queue header.
		if strings.HasPrefix(key, "row:") {
			for _, edge := range f.edges {
				if !f.onScreenLayer(edge.hasScreen, edge.screen, f.under) {
					continue
				}
				if edge.el.Valid() {
					r := edge.el.Bounds()
					if box.Y+box.H <= r.Y+r.H {
						return false
					}
				}
			}
		}
		return true
	}
	return false
}

func (a *App) queueReturnTarget() string {
	f, s := &a.fly, a.Store
	id := s.DetailID
	p := &s.Search.Album
	record := ""
	if p.ID != "" {
		record = a.recordFrom(domain.ResourceRef{Kind: p.Kind(), ID: p.ID})
		if id == "" {
			id = s.AlbumJob(p.Kind(), p.ID)
		}
	}
	// The old completed cover can still exist while the new run is active.
	// Preserve a clicked row/card only if it still represents this detail.
	if f.from == "now:"+id && a.SidebarShown() {
		if j := s.Now(); j != nil && j.ID == id && f.visibleQueueCover(f.from) {
			return f.from
		}
	}
	if f.under != ScreenQueue {
		return ""
	}
	row := "row:" + id
	if (f.from == row || f.from == record) && f.visibleQueueCover(f.from) {
		return f.from
	}
	for _, key := range []string{"hero:" + id, "wall:" + id, row, record} {
		if key != "" && f.visibleQueueCover(key) {
			return key
		}
	}
	return ""
}

// Wait one frame for the newly unhidden queue to refresh its layout bounds
// (in case the window resized or rows changed while hidden), and at most two
// frames if list rows are still laying out. If no cover survived, the unpaired
// page fades out instead of shrinking into an obsolete rectangle.
func (a *App) prepareQueueReturn() bool {
	f := &a.fly
	if f.under == ScreenQueue && f.closeWait == 0 {
		f.closeWait = 1
		return false
	}
	key := a.queueReturnTarget()
	if key == "" && f.closeWait < 2 {
		f.closeWait++
		return false
	}
	if key != f.from {
		f.from, f.grow = key, a.growsFromPage(key)
		f.pick, f.growFrom, f.growRadius = ui.Rect{}, ui.Rect{}, 0
		f.card = flightSrc{}
	}
	return true
}

// A feed update can remove a cover after the spring started. Keep the last
// painted position for the fade, but stop hiding or hit-testing the old slot.
func (f *flight) holdLostQueueCover() {
	if f.queueReturn() && f.animStarted && f.srcWas[partCover].Ok && !f.src[partCover].Ok {
		f.lostAt = f.q
		f.from = ""
	}
	if f.lostAt > 0 {
		f.src[partCover] = f.srcWas[partCover]
	}
}
