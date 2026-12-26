package ui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

const (
	maxNavStackDepth     = 24
	maxRouteStateEntries = 64
)

type navEntryKind int

const (
	navEntryScreen navEntryKind = iota
	navEntryArtist
	navEntryAlbum
)

type navScrollSnap struct {
	albumListY   float32
	albumY       float32
	albumMobileY float32
	artistY      float32
}

type navEntry struct {
	kind             navEntryKind
	screen           Screen
	storefront       string
	include          string
	hit              client.SearchHit
	from             store.PageSource
	detailID         string
	openedByJob      bool
	albumCatalogOnly bool
	fromLibraryAlbum bool
	previewVideo     bool
	previewAccount   string
	entryID          string
	dbEpoch          uint64
	browseOwner      string
	defaultOwner     string
	accountsKnown    bool
	pageKey          string
	title            string
	scroll           navScrollSnap
	returnTarget     detailReturnTarget
}

// Home keepalive and browser history share the same immutable departure
// snapshot. Only the active return stack is mutable.
type navSnapshot struct {
	route   Route
	current navEntry
	stack   []navEntry
}

type pendingScrollTarget struct {
	key string
	y   float32
}

func navEntryBoundAccount(e navEntry) string {
	if acct := strings.TrimSpace(e.previewAccount); acct != "" {
		return acct
	}
	return strings.TrimSpace(e.from.Account)
}

func (a *App) captureScrollSnap() navScrollSnap {
	var snap navScrollSnap
	if a.albumList != nil && (a.albumListKey == "" || a.albumListKey == "page:"+a.pageKey) {
		snap.albumListY = a.albumList.Y()
	}
	if st := a.scrolls["album"]; st != nil {
		snap.albumY = st.Y()
	}
	if st := a.scrolls["album-mobile"]; st != nil {
		snap.albumMobileY = st.Y()
	}
	if st := a.scrolls["home-artist"]; st != nil {
		snap.artistY = st.Y()
	}
	if p, ok := a.pendingScrolls["album"]; ok && p.y > 0 && (p.key == "" || p.key == a.pendingScrollIdentity("album")) {
		snap.albumListY = p.y
		snap.albumY = p.y
	}
	if p, ok := a.pendingScrolls["album-mobile"]; ok && p.y > 0 && (p.key == "" || p.key == a.pendingScrollIdentity("album-mobile")) {
		snap.albumMobileY = p.y
	}
	if p, ok := a.pendingScrolls["home-artist"]; ok && p.y > 0 && (p.key == "" || p.key == a.pendingScrollIdentity("home-artist")) {
		snap.artistY = p.y
	}
	return snap
}

func (a *App) captureCurrentNavEntry() navEntry {
	e := a.currentNavEntry()
	if s := a.Store; s != nil && e.kind != navEntryScreen {
		e.dbEpoch = a.navEpoch
		if e.dbEpoch == 0 {
			e.dbEpoch = s.DBEpoch()
		}
		e.browseOwner = s.BrowseOwner(e.storefront)
		e.defaultOwner = s.BrowseOwner("")
		e.accountsKnown = s.AccountsKnown()
		e.entryID = a.curRouteStateKey
	}
	return e
}

func (a *App) currentNavEntry() navEntry {
	snap := a.captureScrollSnap()
	if a.Screen == ScreenAlbum {
		if a.Store != nil && a.Store.Search.Album.ID == "" {
			if j := a.Store.Detail(); j != nil && j.PreviewOnly && j.IsMusicVideo() {
				pvHit := a.videoPreviewHit(j)
				sf := normalizeRouteStorefront(j.Storefront)
				if sf == "" {
					sf = normalizeRouteStorefront(store.LinkStorefront(j.Input))
				}
				if sf == "" {
					sf = normalizeRouteStorefront(store.LinkStorefront(pvHit.URL))
				}
				return navEntry{
					kind:           navEntryAlbum,
					screen:         ScreenAlbum,
					storefront:     sf,
					detailID:       j.ID,
					openedByJob:    true,
					previewVideo:   true,
					hit:            pvHit,
					previewAccount: j.PreviewAccount,
					pageKey:        a.pageKey,
					title:          j.Name(),
					scroll:         snap,
				}
			}
		}
		var (
			hit        client.SearchHit
			from       store.PageSource
			storefront string
			detailID   string
			title      string
		)
		if a.Store != nil {
			p := &a.Store.Search.Album
			hit = p.Hit
			from = p.From
			detailID = a.Store.DetailID
			if hit.ID == "" && p.ID != "" {
				hit.ID = p.ID
			}
			storefront = normalizeRouteStorefront(p.Storefront)
			if storefront == "" {
				storefront = normalizeRouteStorefront(store.LinkStorefront(hit.URL))
			}
			if hit.URL == "" && storefront != "" && hit.ID != "" && from.Playlist == "" && from.LibraryAlbum == "" {
				kind := "album"
				if p.Kind() == domain.ResourcePlaylist {
					kind = "playlist"
				}
				hit.URL = catalogEntityURL(kind, storefront, hit.ID)
			}
			title = uikit.AlbumOf(p).Title
			if title == "" {
				if j := a.Store.Detail(); j != nil {
					title = j.Name()
				}
			}
			if hit.Name == "" {
				hit.Name = title
			}
		}
		return navEntry{
			kind:             navEntryAlbum,
			screen:           ScreenAlbum,
			storefront:       storefront,
			hit:              hit,
			from:             from,
			detailID:         detailID,
			openedByJob:      a.openedByJob,
			albumCatalogOnly: a.albumCatalogOnly,
			fromLibraryAlbum: a.fromLibraryAlbum,
			pageKey:          a.pageKey,
			title:            title,
			scroll:           snap,
		}
	}
	if a.Screen == ScreenHome && a.Store != nil && a.Store.Search.Artist.ID != "" {
		ar := &a.Store.Search.Artist
		hit := ar.Artist
		if hit.ID == "" {
			hit.ID = ar.ID
		}
		if hit.Type == "" {
			hit.Type = "artist"
		}
		sf := normalizeRouteStorefront(ar.Storefront)
		if sf == "" {
			sf = normalizeRouteStorefront(store.LinkStorefront(hit.URL))
		}
		return navEntry{
			kind:       navEntryArtist,
			screen:     ScreenHome,
			hit:        hit,
			storefront: sf,
			include:    ar.Include,
			title:      hit.Name,
			scroll:     snap,
		}
	}
	return navEntry{
		kind:   navEntryScreen,
		screen: a.Screen,
		scroll: snap,
	}
}

func (a *App) syncTrailFromNavStack() {
	if len(a.navStack) == 0 {
		a.trail = nil
		a.detailReturnStack = nil
		return
	}
	trail := make([]Screen, len(a.navStack))
	rets := make([]detailReturnTarget, len(a.navStack))
	for i, e := range a.navStack {
		rets[i] = e.returnTarget
		switch e.kind {
		case navEntryScreen:
			trail[i] = e.screen
		case navEntryArtist:
			trail[i] = ScreenHome
		case navEntryAlbum:
			trail[i] = ScreenAlbum
		}
	}
	a.trail = trail
	a.detailReturnStack = rets
}

func (a *App) clearNavStack() {
	a.navStack = nil
	a.trail = nil
	a.detailReturnStack = nil
	a.pendingDetailReturn = nil
	a.hasNextDetailReturn = false
	a.focusAlbumBack = false
	a.artistReturn = ScreenHome
	a.artistReturnTrail = nil
	a.artistReturnDetailID = ""
}

func (a *App) pushNavEntry(e navEntry) {
	if e.kind == navEntryScreen && e.screen == ScreenSetup {
		return
	}
	// If pushing an Artist onto an empty stack (e.g. a test that entered
	// Artist via Store.OpenArtistHit directly), anchor ScreenHome at the root
	// so Back eventually lands on Home and sidebar lights Home.
	if len(a.navStack) == 0 && e.kind == navEntryArtist {
		a.navStack = append(a.navStack, navEntry{kind: navEntryScreen, screen: ScreenHome})
	}
	// Avoid duplicating an identical consecutive entry (e.g. refreshing the
	// same album or artist in place).
	if n := len(a.navStack); n > 0 {
		last := a.navStack[n-1]
		if last.kind == e.kind {
			switch e.kind {
			case navEntryScreen:
				if last.screen == e.screen {
					return
				}
			case navEntryArtist:
				if last.hit.ID != "" && last.hit.ID == e.hit.ID && last.storefront == e.storefront {
					a.navStack[n-1] = e
					a.syncTrailFromNavStack()
					return
				}
			case navEntryAlbum:
				if last.pageKey != "" && last.pageKey == e.pageKey {
					a.navStack[n-1] = e
					a.syncTrailFromNavStack()
					return
				}
			}
		}
	}
	a.navStack = append(a.navStack, e)
	if len(a.navStack) > maxNavStackDepth {
		// Keep navStack[0] (the root tab screen) intact while capping depth.
		excess := len(a.navStack) - maxNavStackDepth
		copy(a.navStack[1:], a.navStack[1+excess:])
		a.navStack = a.navStack[:maxNavStackDepth]
	}
	a.syncTrailFromNavStack()
}

func (a *App) popNavEntry() (navEntry, bool) {
	for len(a.navStack) > 0 {
		n := len(a.navStack) - 1
		e := a.navStack[n]
		a.navStack = a.navStack[:n]
		a.syncTrailFromNavStack()
		if a.validNavEntry(e) {
			return e, true
		}
		// An artist can leave the old album mounted in the store. Drop a
		// rejected private source as well as skipping its return entry.
		if e.kind == navEntryAlbum && a.Store != nil && a.Store.Search.Album.From == e.from && e.from != (store.PageSource{}) {
			a.Store.CloseAlbum()
		}
	}
	if n := len(a.trail); n > 0 {
		sc := a.trail[n-1]
		a.trail = a.trail[:n-1]
		var ret detailReturnTarget
		if m := len(a.detailReturnStack); m > 0 {
			ret = a.detailReturnStack[m-1]
			a.detailReturnStack = a.detailReturnStack[:m-1]
		}
		return navEntry{kind: navEntryScreen, screen: sc, returnTarget: ret}, true
	}
	return navEntry{}, false
}

func (a *App) peekNavEntry() (navEntry, bool) {
	if len(a.navStack) > 0 {
		for i := len(a.navStack) - 1; i >= 0; i-- {
			if e := a.navStack[i]; a.validNavEntry(e) {
				return e, true
			}
		}
		return navEntry{}, false
	}
	if n := len(a.trail); n > 0 {
		return navEntry{kind: navEntryScreen, screen: a.trail[n-1]}, true
	}
	return navEntry{}, false
}

// rootTab returns the top-level sidebar/tab destination owning the current
// view (even when drilled multiple levels deep into Album -> Artist -> Album).
func (a *App) rootTab() Screen {
	if len(a.navStack) > 0 && a.navStack[0].kind == navEntryScreen {
		return a.navStack[0].screen
	}
	if a.Screen == ScreenAlbum {
		return a.backTo()
	}
	return a.Screen
}

func (a *App) setPendingScroll(key, identity string, y float32) {
	if y <= 0 {
		delete(a.pendingScrolls, key)
		return
	}
	if a.pendingScrolls == nil {
		a.pendingScrolls = map[string]pendingScrollTarget{}
	}
	a.pendingScrolls[key] = pendingScrollTarget{key: identity, y: y}
}

func (a *App) clearPendingScroll(key string) {
	delete(a.pendingScrolls, key)
}

func (a *App) pendingScrollIdentity(key string) string {
	switch key {
	case "album", "album-mobile":
		return a.pageKey
	case "home-artist":
		if a.Store != nil {
			return a.Store.Search.Artist.ID
		}
	}
	return ""
}

func (a *App) applyPendingScrollEffect(key string, st *ui.ScrollState) {
	if st == nil {
		return
	}
	ui.Effect(func() {
		maxY := st.MaxY()
		if maxY <= 0 {
			return
		}
		pending, ok := a.pendingScrolls[key]
		if !ok || pending.y <= 0 {
			return
		}
		if pending.key != "" && pending.key != a.pendingScrollIdentity(key) {
			return
		}
		target := min(pending.y, maxY)
		delete(a.pendingScrolls, key)
		if a.scrollSeen != nil {
			a.scrollSeen[key] = target
		}
		st.ScrollTo(0, target)
	})
}

func (a *App) restoreAlbumEntry(e navEntry) {
	s := a.Store
	if s == nil {
		return
	}
	a.openedByJob = e.openedByJob
	a.albumCatalogOnly = e.albumCatalogOnly
	a.fromLibraryAlbum = e.fromLibraryAlbum

	albumY := max(e.scroll.albumListY, e.scroll.albumY)
	mobileY := e.scroll.albumMobileY

	var detailID string
	var ref domain.ResourceRef
	if e.previewVideo && e.hit.ID != "" {
		a.openedByJob = true
		a.albumCatalogOnly = false
		a.fromLibraryAlbum = false
		s.CloseAlbum()
		if j := s.OpenVideoPreviewFor(e.hit, e.previewAccount); j != nil {
			detailID = j.ID
		}
	} else {
		if e.detailID != "" && s.Job(e.detailID) != nil {
			detailID = e.detailID
		}
		if e.hit.ID != "" {
			hit := e.hit
			if hit.URL == "" && e.storefront != "" && e.from.Playlist == "" && e.from.LibraryAlbum == "" {
				kind := "album"
				if store.PageKind(hit) == domain.ResourcePlaylist {
					kind = "playlist"
				}
				hit.URL = catalogEntityURL(kind, e.storefront, hit.ID)
			}
			ref = domain.ResourceRef{Kind: store.PageKind(hit), ID: hit.ID}
			s.OpenAlbumFrom(hit, e.from)
			if !e.openedByJob && !e.albumCatalogOnly && detailID == "" {
				job := s.AlbumJob(ref.Kind, ref.ID)
				if j := s.Job(job); j != nil {
					hit := a.albumPageHit(&s.Search.Album)
					if r := s.HitRecord(hit); r != nil && !r.WantedAll {
						rec := s.Queue.Find(ref)
						failedRun := j.Status == domain.JobFailed || (rec != nil && rec.Failed())
						if !failedRun {
							if mark, _ := s.HitMark(hit); mark == store.MarkPartial {
								job = ""
							}
						}
					}
				}
				detailID = job
			}
		} else if detailID != "" {
			s.CloseAlbum()
		}
	}

	pageKey := a.pageIdentityKey(ref, detailID)
	a.pageKey = pageKey
	a.albumSeen = ""
	if ref.ID != "" {
		a.albumSeen = s.AlbumJob(ref.Kind, ref.ID)
	} else if j := s.Job(detailID); j.IsMusicVideo() && j.ResourceID != "" {
		a.albumSeen = s.AlbumJob(domain.ResourceMusicVideo, j.ResourceID)
	}
	if detailID != "" {
		s.OpenDetail(detailID)
	} else {
		s.CloseDetail()
	}

	// Queue deferred scroll restoration so virtualized lists and newly mounted
	// scroll views land back on the exact saved offset once layout measures MaxY.
	a.setPendingScroll("album", pageKey, albumY)
	a.setPendingScroll("album-mobile", pageKey, mobileY)
	if albumY > 0 && a.albumList != nil && a.albumListKey == "page:"+pageKey {
		a.albumList.ScrollTo(0, albumY)
		if a.scrollSeen != nil {
			a.scrollSeen["album"] = albumY
		}
	}
	if mobileY > 0 {
		if st := a.scrolls["album-mobile"]; st != nil {
			st.ScrollTo(0, mobileY)
			if a.scrollSeen != nil {
				a.scrollSeen["album-mobile"] = mobileY
			}
		}
	}

	a.fly.from, a.fly.next, a.fly.closeDetail = "", "", false
	a.fly.instant = true
	a.fly.grow = false
	a.fly.under = a.backTo()
	a.setScreen(ScreenAlbum)
	a.Sync()
}

func (a *App) restoreArtistEntry(e navEntry) {
	s := a.Store
	if s == nil {
		return
	}
	a.artistFly.reset()
	a.artistFly.instant = true
	a.searchSel, a.searchReveal, a.searchKeyed = "", false, false
	a.backKeyed, a.focusArtistBack = false, false
	if e.hit.ID != "" {
		s.OpenArtistIn(e.hit, e.storefront)
		if e.include != "" && s.Search.Artist.Include != e.include {
			s.SelectArtistInclude(e.include)
		}
		a.setPendingScroll("home-artist", e.hit.ID, e.scroll.artistY)
		if e.scroll.artistY > 0 {
			if st := a.scrolls["home-artist"]; st != nil {
				st.ScrollTo(0, e.scroll.artistY)
				if a.scrollSeen != nil {
					a.scrollSeen["home-artist"] = e.scroll.artistY
				}
			}
		}
	}
	a.setScreen(ScreenHome)
	a.Sync()
}

// The same guard applies to Esc, the Home tab, and browser history. DBEpoch
// also advances on disconnect/reconnect. A real job must still exist, while a
// catalog page or synthetic preview can be rebuilt from its hit.
func (a *App) validNavEntry(e navEntry) bool {
	if e.kind == navEntryScreen {
		return true
	}
	s := a.Store
	if s == nil || e.dbEpoch != s.DBEpoch() {
		return false
	}
	if e.openedByJob && !e.previewVideo && s.Job(e.detailID) == nil {
		return false
	}
	if acct := navEntryBoundAccount(e); acct != "" {
		if !s.AccountUsable(acct) || !strings.EqualFold(a.appleLibraryAccount(), acct) {
			return false
		}
	}
	if !e.accountsKnown && e.browseOwner == "" && e.defaultOwner == "" {
		return true
	}
	return e.browseOwner == s.BrowseOwner(e.storefront) && e.defaultOwner == s.BrowseOwner("")
}

// BindRouteState reserves a browser history slot. Capture the live contents
// only when leaving, after scrolling and asynchronous page reads have settled.
func (a *App) BindRouteState(key string) {
	a.curRouteStateKey = ""
	if key == "" {
		return
	}
	r, ok := a.CurrentRoute()
	if !ok || (r.ID == "" && r.Kind != RouteLibraryDetail) {
		return
	}
	if a.routeStates == nil {
		a.routeStates = make(map[string]*navSnapshot)
	}
	if _, exists := a.routeStates[key]; !exists {
		a.routeStateOrder = append(a.routeStateOrder, key)
		if len(a.routeStateOrder) > maxRouteStateEntries {
			delete(a.routeStates, a.routeStateOrder[0])
			a.routeStateOrder = a.routeStateOrder[1:]
		}
	}
	a.curRouteStateKey = key
	a.routeStates[key] = &navSnapshot{route: r}
}

// Consume the binding before a compound transition (e.g. Queue -> job) can
// save an intermediate screen over the departure entry.
func (a *App) leaveRoute(keepHome bool) navEntry {
	cur := a.captureCurrentNavEntry()
	snap := a.routeStates[a.curRouteStateKey]
	a.curRouteStateKey = ""
	if keepHome && snap == nil {
		snap = &navSnapshot{}
	}
	if snap != nil {
		snap.current = cur
		snap.stack = slices.Clone(a.navStack)
	}
	if keepHome {
		a.savedHomeView = snap
	}
	return cur
}

func (a *App) restoreNavSnapshot(snap *navSnapshot) bool {
	if snap == nil || snap.current.kind == navEntryScreen || !a.validNavEntry(snap.current) {
		return false
	}
	for _, e := range snap.stack {
		if !a.validNavEntry(e) {
			return false
		}
	}

	live := a.leaveRoute(false)
	stack := slices.Clone(snap.stack)
	if n := len(stack); n > 0 && live.entryID != "" && stack[n-1].entryID == live.entryID {
		// Back, scroll, Forward, Esc should use the latest offset, including zero.
		stack[n-1].scroll = live.scroll
	}
	a.mobileSettingsPending = ""
	a.closeSidebarDrawer()
	a.cancelSettingsWarm()
	a.navStack = stack
	a.syncTrailFromNavStack()
	if a.savedHomeView == snap {
		a.savedHomeView = nil
	}

	s := a.Store
	if a.rootTab() != ScreenLibrary {
		s.CloseLibrary()
	}
	if snap.current.kind == navEntryArtist {
		s.CloseDetail()
		a.restoreArtistEntry(snap.current)
	} else {
		if id := s.Search.Artist.ID; id != "" {
			top, ok := a.peekNavEntry()
			if !ok || top.kind != navEntryArtist || top.hit.ID != id {
				a.artistFly.reset()
				s.OpenArtist("")
			}
		}
		a.restoreAlbumEntry(snap.current)
	}
	return true
}

// artistBackCopy computes the visible and accessible label of the Artist page's
// Back button from the top of the navigation return stack.
func (a *App) artistBackCopy() artistBackCopy {
	s := a.Store
	if top, ok := a.peekNavEntry(); ok {
		switch top.kind {
		case navEntryAlbum:
			name := top.title
			if name == "" {
				name = top.hit.Name
			}
			if name != "" {
				return artistBackCopy{clip(name, 28), name}
			}
			return artistBackCopy{locales.NavQueue(), locales.NavQueue()}
		case navEntryArtist:
			if name := top.title; name != "" {
				return artistBackCopy{clip(name, 28), name}
			}
		case navEntryScreen:
			switch top.screen {
			case ScreenQueue:
				return artistBackCopy{locales.NavQueue(), locales.NavQueue()}
			case ScreenLibrary:
				return artistBackCopy{locales.NavLibrary(), locales.NavLibrary()}
			case ScreenRecognize:
				return artistBackCopy{locales.NavRecognize(), locales.NavRecognize()}
			case ScreenSettings:
				return artistBackCopy{locales.NavSettings(), locales.NavSettings()}
			}
		}
	}
	if s.Search.Term == "" {
		if len(s.Omni.Links) > 0 {
			return artistBackCopy{locales.NavLinks(), locales.SearchBackToLinks()}
		}
		return artistBackCopy{locales.NavHome(), locales.SearchBackToHome()}
	}
	return artistBackCopy{locales.NavResults(), locales.SearchBackToResults()}
}
