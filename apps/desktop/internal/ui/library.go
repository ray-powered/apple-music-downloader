package ui

import (
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// libraryForm is the Library screen's own state: its Apple list as the
// segmented control holds it.
type libraryForm struct {
	apple            int
	filter           string
	lastSyncedFilter string
	appleSig         *ui.Signal[int]
	filterSig        *ui.Signal[string]
	bulkOpen         *ui.Signal[bool]
	// slideDir and slideAt track the active directional capsule switch for
	// apple-stage's shared blur-out / crisp-slide-in stage transition.
	slideDir int
	slideAt  time.Time
	// appleLists are the scroll states of the Apple lists, by account and kind,
	// and addedAt when each Apple item's Add was clicked, by URL.
	appleLists map[string]*ui.ScrollState
	addedAt    map[string]time.Time
}

func (f *libraryForm) ensureSignals() {
	if f.appleSig == nil {
		f.appleSig = ui.NewSignal(f.apple)
	}
	if f.filterSig == nil {
		f.filterSig = ui.NewSignal(f.filter)
		f.lastSyncedFilter = f.filter
	}
	if f.bulkOpen == nil {
		f.bulkOpen = ui.NewSignal(false)
	}
}

func (f *libraryForm) updateFilter(q string) {
	if q != f.lastSyncedFilter {
		f.slideDir, f.slideAt = 0, time.Time{}
	}
	f.setFilter(q)
}

func (f *libraryForm) setFilter(q string) {
	f.filter = q
	f.lastSyncedFilter = q
	if f.filterSig != nil && f.filterSig.Peek() != q {
		f.filterSig.Set(q)
	}
}

// currentFilter returns the active Apple library filter query, keeping
// external plain-field mutations (including clears) in sync with filterSig.
func (f *libraryForm) currentFilter(track bool) string {
	var sigVal string
	if f.filterSig != nil {
		if track {
			sigVal = f.filterSig.Get()
		} else {
			sigVal = f.filterSig.Peek()
		}
	}
	if f.filter != f.lastSyncedFilter || f.filterSig == nil {
		return f.filter
	}
	return sigVal
}

// libraryScreen shows the signed-in Apple Music account library lists.
func (a *App) libraryScreen(_ bool) {
	a.ensureSignals()
	c := ui.Current()
	s := a.Store
	winSize := c.Size()
	isCompact := func() bool {
		w := winSize.Get().Width
		target := float32(0)
		if a.sidebarPushOpen() {
			target = sidebarWidth
		}
		limit := float32(compactContent)
		if a.canOpenCloud() {
			limit = 920
		}
		return w-target < limit
	}
	if !s.Library.Open() {
		s.OpenLibrary()
	}
	// The header and the list must observe the same signals after remount.
	f := &a.lib
	if idx := slices.Index(libraryKinds, s.Library.Kind()); idx >= 0 {
		f.apple = idx
	}
	f.ensureSignals()
	appleSig, filterSig := f.appleSig, f.filterSig
	ui.OnCleanup(func() {
		if f.appleSig == appleSig {
			f.appleSig = nil
		}
		if f.filterSig == filterSig {
			f.filterSig = nil
			f.lastSyncedFilter = f.filter
		}
	})
	ui.Effect(func() {
		if a.sig.screen.Get() == ScreenLibrary && !s.Library.Open() {
			s.OpenLibrary()
		}
	})
	ui.Show(func() bool {
		_ = a.sig.revConn.Get()
		return s.Conn.Phase == client.Offline
	}, func() {
		a.offlineBanner()
	})
	// The Library paints no ground of its own, the main column's shows: the
	// light of the screen left fades over it as over the title bar, with no
	// edge where the bar ends.
	ui.Row().Style(style.Dynamic(func() style.Attr {
		if a.isPhone() {
			return style.Of(style.Padding(12, 16, 8, 16), style.GapX(8), style.GapY(8))
		}
		return style.Of(style.Padding(14, 18, 10, 18), style.GapX(12), style.GapY(8))
	}), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Wrap(true)).Children(func() {
		uikit.Display(locales.NavLibrary(), 22).Style(style.SingleLine(true), style.NoShrink(true))
		ui.Row().Style(style.Align(style.Center), style.Wrap(true), style.NoShrink(true), style.MaxWidth(style.Percent(100)), style.Dynamic(func() style.Attr {
			if a.isPhone() {
				return style.Of(style.GapX(8), style.GapY(8))
			}
			return style.Of(style.GapX(12), style.GapY(8))
		})).Children(func() {
			a.appleSyncBar(isCompact)
		})
	})
	ui.Show(a.isPhone, func() {
		ui.Box().Style(style.Padding(0, 16, 0, 16)).Children(a.cloudNowSlot)
	})
	a.appleList()
	a.libraryBulkDownloadDialog()
}

func joinParts(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += " · "
		}
		out += p
	}
	return out
}
