package ui

import (
	"cmp"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// RouteKind identifies a shareable, history-addressable screen in the desktop
// and js/wasm UI.
type RouteKind string

const (
	RouteHome          RouteKind = "home"
	RouteQueue         RouteKind = "queue"
	RouteQueueJob      RouteKind = "queue_job"
	RouteLibrary       RouteKind = "library"
	RouteLibraryDetail RouteKind = "library_detail"
	RouteRecognize     RouteKind = "recognize"
	RouteSettings      RouteKind = "settings"
	RouteAlbum         RouteKind = "album"
	RoutePlaylist      RouteKind = "playlist"
	RouteArtist        RouteKind = "artist"
	RouteMusicVideo    RouteKind = "music_video"
)

// Route is the canonical URL-hash representation of the active UI screen and
// entity context, used by js/wasm browser history routing.
type Route struct {
	Kind       RouteKind
	Storefront string
	ID         string
	Section    string
	Query      string
	Include    string
}

// RouteApplyResult describes the immediate outcome of applying a browser route.
type RouteApplyResult int

const (
	// RouteApplied means the UI state now reflects the requested route.
	RouteApplied RouteApplyResult = iota
	// RoutePending means setup or a disconnected client prevented applying the
	// route yet; the caller should retain it and retry once ready.
	RoutePending
	// RouteAsync means an asynchronous lookup (e.g. fetching a job by ID) is in
	// flight and will complete navigation on the UI thread.
	RouteAsync
)

// ParseRouteHash decodes a browser location.hash string into a canonical Route.
// Returns ok=false only for reserved non-route fragments (such as
// "#wrapper-connect?...") so deep-link consumers keep handling them untouched.
// Empty and unrecognized paths fall back cleanly to RouteHome.
func ParseRouteHash(rawHash string) (Route, bool) {
	h := strings.TrimSpace(rawHash)
	h = strings.TrimPrefix(h, "#")
	if h == "" || h == "/" {
		return Route{Kind: RouteHome}, true
	}
	lower := strings.ToLower(h)
	if strings.HasPrefix(lower, "wrapper-connect?") || strings.HasPrefix(lower, "wrapper/connect?") {
		return Route{}, false
	}

	pathPart, rawQuery, _ := strings.Cut(h, "?")
	queryVals, _ := url.ParseQuery(rawQuery)
	trimmedPath := strings.Trim(pathPart, "/")
	if trimmedPath == "" {
		q := strings.TrimSpace(queryVals.Get("q"))
		return Route{Kind: RouteHome, Query: q}, true
	}

	rawSegs := strings.Split(trimmedPath, "/")
	segs := make([]string, 0, len(rawSegs))
	for _, seg := range rawSegs {
		if seg == "" {
			continue
		}
		unescaped, err := url.PathUnescape(seg)
		if err != nil {
			unescaped = seg
		}
		segs = append(segs, unescaped)
	}
	if len(segs) == 0 {
		q := strings.TrimSpace(queryVals.Get("q"))
		return Route{Kind: RouteHome, Query: q}, true
	}

	switch strings.ToLower(segs[0]) {
	case "home":
		q := strings.TrimSpace(queryVals.Get("q"))
		return Route{Kind: RouteHome, Query: q}, true
	case "queue":
		if len(segs) >= 2 && strings.TrimSpace(segs[1]) != "" {
			id := strings.TrimSpace(segs[1])
			if mvID, ok := strings.CutPrefix(id, "preview:music-video:"); ok {
				mvID = strings.TrimSpace(mvID)
				if mvID == "" {
					return Route{Kind: RouteHome}, true
				}
				return Route{Kind: RouteMusicVideo, ID: mvID}, true
			}
			return Route{Kind: RouteQueueJob, ID: id}, true
		}
		return Route{Kind: RouteQueue}, true
	case "library":
		if len(segs) == 2 && segs[1] == "detail" {
			return Route{Kind: RouteLibraryDetail}, true
		}
		return Route{Kind: RouteLibrary}, true
	case "recognize":
		return Route{Kind: RouteRecognize}, true
	case "settings":
		sec := ""
		if len(segs) >= 2 {
			sec = normalizeSettingsRouteSection(segs[1])
		}
		return Route{Kind: RouteSettings, Section: sec}, true
	case "album":
		sf, id, ok := parseStorefrontEntitySegments(segs[1:])
		if !ok {
			return Route{Kind: RouteHome}, true
		}
		return Route{Kind: RouteAlbum, Storefront: sf, ID: id}, true
	case "playlist":
		sf, id, ok := parseStorefrontEntitySegments(segs[1:])
		if !ok {
			return Route{Kind: RouteHome}, true
		}
		return Route{Kind: RoutePlaylist, Storefront: sf, ID: id}, true
	case "artist":
		sf, id, ok := parseStorefrontEntitySegments(segs[1:])
		if !ok {
			return Route{Kind: RouteHome}, true
		}
		inc := strings.ToLower(strings.TrimSpace(queryVals.Get("include")))
		if inc == domain.ArtistIncludeAll || !domain.ValidArtistPageInclude(inc) {
			inc = ""
		}
		return Route{Kind: RouteArtist, Storefront: sf, ID: id, Include: inc}, true
	case "music-video":
		sf, id, ok := parseStorefrontEntitySegments(segs[1:])
		if !ok {
			return Route{Kind: RouteHome}, true
		}
		return Route{Kind: RouteMusicVideo, Storefront: sf, ID: id}, true
	default:
		return Route{Kind: RouteHome}, true
	}
}

func isStorefrontCode(s string) bool {
	if len(s) != 2 {
		return false
	}
	return s[0] >= 'a' && s[0] <= 'z' && s[1] >= 'a' && s[1] <= 'z'
}

func normalizeRouteStorefront(raw string) string {
	sf := strings.ToLower(strings.TrimSpace(raw))
	if isStorefrontCode(sf) {
		return sf
	}
	return ""
}

func parseStorefrontEntitySegments(segs []string) (storefront, id string, ok bool) {
	switch len(segs) {
	case 1:
		id = strings.TrimSpace(segs[0])
		return "", id, id != ""
	case 2:
		sf := strings.ToLower(strings.TrimSpace(segs[0]))
		id = strings.TrimSpace(segs[1])
		if id == "" || !isStorefrontCode(sf) {
			return "", "", false
		}
		return sf, id, true
	default:
		return "", "", false
	}
}

func normalizeSettingsRouteSection(raw string) string {
	sec := strings.ToLower(strings.TrimSpace(raw))
	if sec == "" || sec == "status" {
		return ""
	}
	for _, g := range settingsNav {
		for _, p := range g.Pages {
			if p.Id == sec {
				return sec
			}
		}
	}
	return ""
}

// Hash formats r into its canonical URL hash fragment starting with "#/".
func (r Route) Hash() string {
	switch r.Kind {
	case RouteQueue:
		return "#/queue"
	case RouteQueueJob:
		if id := strings.TrimSpace(r.ID); id != "" {
			return "#/queue/" + url.PathEscape(id)
		}
		return "#/queue"
	case RouteLibrary:
		return "#/library"
	case RouteLibraryDetail:
		return "#/library/detail"
	case RouteRecognize:
		return "#/recognize"
	case RouteSettings:
		if sec := normalizeSettingsRouteSection(r.Section); sec != "" {
			return "#/settings/" + url.PathEscape(sec)
		}
		return "#/settings"
	case RouteAlbum:
		return formatEntityHash("album", r.Storefront, r.ID, "")
	case RoutePlaylist:
		return formatEntityHash("playlist", r.Storefront, r.ID, "")
	case RouteArtist:
		inc := strings.ToLower(strings.TrimSpace(r.Include))
		if inc == domain.ArtistIncludeAll || !domain.ValidArtistPageInclude(inc) {
			inc = ""
		}
		return formatEntityHash("artist", r.Storefront, r.ID, inc)
	case RouteMusicVideo:
		return formatEntityHash("music-video", r.Storefront, r.ID, "")
	default:
		if q := strings.TrimSpace(r.Query); q != "" {
			v := url.Values{}
			v.Set("q", q)
			return "#/?q=" + url.QueryEscape(q)
		}
		return "#/"
	}
}

func formatEntityHash(kind, storefront, id, include string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "#/"
	}
	sf := strings.ToLower(strings.TrimSpace(storefront))
	var base string
	if isStorefrontCode(sf) {
		base = "#/" + kind + "/" + sf + "/" + url.PathEscape(id)
	} else {
		base = "#/" + kind + "/" + url.PathEscape(id)
	}
	if include != "" {
		v := url.Values{}
		v.Set("include", include)
		return base + "?" + v.Encode()
	}
	return base
}

// ShouldReplaceRoute reports whether moving from prev to next should update the
// current browser history entry in place (replaceState) rather than pushing a
// new entry (pushState). Same-screen sub-state updates (typing search text,
// scrolling settings sections, switching artist shelves, or filling in a
// storefront after metadata arrives) use replaceState so browser Back steps
// across pages instead of per-keystroke or per-scroll noise.
func ShouldReplaceRoute(prev, next Route) bool {
	if prev == next {
		return true
	}
	if prev.Kind != next.Kind {
		return false
	}
	switch next.Kind {
	case RouteHome, RouteSettings:
		return true
	case RouteArtist, RouteAlbum, RoutePlaylist, RouteMusicVideo:
		return prev.ID == next.ID
	default:
		return false
	}
}

func catalogEntityURL(kind, storefront, id string) string {
	sf := strings.ToLower(strings.TrimSpace(storefront))
	id = strings.TrimSpace(id)
	if !isStorefrontCode(sf) || id == "" {
		return ""
	}
	return "https://music.apple.com/" + sf + "/" + kind + "/" + id
}

// CurrentRoute computes the canonical Route for the currently active view.
// Returns ok=false while ScreenSetup is active so first-run setup and upgrade
// flows never overwrite a deep-linked browser hash.
func (a *App) CurrentRoute() (Route, bool) {
	a.ensureSignals()
	a.set.EnsureSignals()
	screen := a.sig.screen.Get()
	if screen == ScreenSetup {
		return Route{}, false
	}
	if a.set.Warming {
		sec := normalizeSettingsRouteSection(cmp.Or(a.mobileSettingsPending, a.set.PageSig.Get()))
		return Route{Kind: RouteSettings, Section: sec}, true
	}
	switch screen {
	case ScreenQueue:
		return Route{Kind: RouteQueue}, true
	case ScreenLibrary:
		return Route{Kind: RouteLibrary}, true
	case ScreenRecognize:
		return Route{Kind: RouteRecognize}, true
	case ScreenSettings:
		sec := a.set.PageSig.Get()
		if a.isPhone() {
			sec = a.sig.mobileSettingsSection.Get()
		}
		return Route{Kind: RouteSettings, Section: normalizeSettingsRouteSection(sec)}, true
	case ScreenAlbum:
		_ = a.sig.revAlbum.Get()
		_ = a.sig.revJobStatus.Get()
		s := a.Store
		if s == nil {
			return Route{Kind: RouteQueue}, true
		}
		if (a.openedByJob || s.Search.Album.ID == "") && s.DetailID != "" {
			if j := s.Detail(); j != nil && j.PreviewOnly && j.IsMusicVideo() && j.ResourceID != "" {
				sf := cmp.Or(normalizeRouteStorefront(j.Storefront), normalizeRouteStorefront(store.LinkStorefront(j.Input)), normalizeRouteStorefront(s.SearchRegion()))
				return Route{Kind: RouteMusicVideo, Storefront: sf, ID: j.ResourceID}, true
			}
			return Route{Kind: RouteQueueJob, ID: s.DetailID}, true
		}
		if p := &s.Search.Album; p.ID != "" {
			// A library-only item has no public catalog alias. Only the
			// in-memory entry can identify it, even within the same tab.
			if p.ID == p.From.Playlist || p.ID == p.From.LibraryAlbum {
				return Route{Kind: RouteLibraryDetail}, true
			}
			sf := cmp.Or(p.Storefront, store.LinkStorefront(p.Hit.URL), s.SearchRegion())
			kind := RouteAlbum
			if p.Kind() == domain.ResourcePlaylist {
				kind = RoutePlaylist
			}
			return Route{Kind: kind, Storefront: sf, ID: p.ID}, true
		}
		return Route{Kind: RouteQueue}, true
	default:
		_ = a.sig.revArtist.Get()
		_ = a.sig.artistActive.Get()
		_ = a.sig.revSearch.Get()
		_ = a.sig.revOmni.Get()
		s := a.Store
		if s == nil {
			return Route{Kind: RouteHome}, true
		}
		if ar := &s.Search.Artist; ar.ID != "" {
			sf := cmp.Or(ar.Storefront, store.LinkStorefront(ar.Artist.URL), s.SearchRegion())
			inc := ar.Include
			if inc == domain.ArtistIncludeAll {
				inc = ""
			}
			return Route{Kind: RouteArtist, Storefront: sf, ID: ar.ID, Include: inc}, true
		}
		q := ""
		if len(s.Omni.Links) == 0 {
			q = strings.TrimSpace(s.Search.Term)
		}
		return Route{Kind: RouteHome, Query: q}, true
	}
}

type routeWatchSnapshot struct {
	route           Route
	ok              bool
	connected       bool
	setupBlocked    bool
	routeResolveSeq uint64
	dbEpoch         uint64
}

// WatchRoute observes navigation, entity, connection, and setup state changes
// and invokes fn whenever the browser route or readiness changes.
func (a *App) WatchRoute(fn func(Route, bool)) {
	a.ensureSignals()
	a.set.EnsureSignals()
	ui.Watch(func() routeWatchSnapshot {
		r, ok := a.CurrentRoute()
		_ = a.sig.revConn.Get()
		_ = a.sig.revJobs.Get()
		_ = a.sig.setupBlocks.Get()
		resolveSeq := a.sig.revRoute.Get()
		var dbEpoch uint64
		if a.Store != nil {
			dbEpoch = a.Store.DBEpoch()
		}
		return routeWatchSnapshot{
			route:           r,
			ok:              ok,
			connected:       a.Store != nil && a.Store.Client() != nil,
			setupBlocked:    a.SetupBlocksNavigation(),
			routeResolveSeq: resolveSeq,
			dbEpoch:         dbEpoch,
		}
	}, func(next, _ routeWatchSnapshot) {
		a.settleRouteJobEpoch()
		fn(next.route, next.ok)
	})
}

// VideoReturnRoute exposes only a public artist or the owning tab to
// history.state. Search text, pasted links and library sources stay in memory.
func (a *App) VideoReturnRoute() Route {
	if top, ok := a.peekNavEntry(); ok && top.kind == navEntryArtist {
		return Route{Kind: RouteArtist, Storefront: top.storefront, ID: top.hit.ID, Include: top.include}
	}
	switch a.rootTab() {
	case ScreenLibrary:
		return Route{Kind: RouteLibrary}
	case ScreenQueue:
		return Route{Kind: RouteQueue}
	case ScreenRecognize:
		return Route{Kind: RouteRecognize}
	}
	return Route{Kind: RouteHome}
}

// ApplyRoute opens a public route with no private history attached.
func (a *App) ApplyRoute(r Route, fromBrowser bool) RouteApplyResult {
	return a.ApplyRouteWithState(r, fromBrowser, "")
}

// ApplyRouteWithState restores a browser entry when it belongs to this view.
func (a *App) ApplyRouteWithState(r Route, fromBrowser bool, stateKey string) RouteApplyResult {
	return a.ApplyHistoryRoute(r, fromBrowser, stateKey, Route{})
}

// ApplyHistoryRoute accepts a minimal public return destination for a video
// whose in-memory snapshot was lost on reload. A hash alone never identifies
// a library copy, even when it matches a previous or currently open page.
func (a *App) ApplyHistoryRoute(r Route, fromBrowser bool, stateKey string, videoReturn Route) RouteApplyResult {
	if a.SetupBlocksNavigation() {
		return RoutePending
	}
	a.cancelPendingRouteJob()
	s := a.Store
	if fromBrowser && stateKey != "" {
		if snap := a.routeStates[stateKey]; snap != nil && snap.route == r && a.restoreNavSnapshot(snap) {
			return RouteApplied
		}
	}

	switch r.Kind {
	case RouteQueue, RouteLibrary, RouteLibraryDetail, RouteRecognize:
		target := ScreenQueue
		switch r.Kind {
		case RouteLibrary, RouteLibraryDetail:
			target = ScreenLibrary
		case RouteRecognize:
			target = ScreenRecognize
		}
		if a.Screen == target {
			return RouteApplied
		}
		if fromBrowser && a.backTo() == target {
			if a.Screen == ScreenAlbum {
				a.fly.instant = true
				a.Back()
				return RouteApplied
			}
			if a.Screen == ScreenHome && s != nil && s.Search.Artist.ID != "" {
				a.artistFly.instant = true
				a.closeArtist(false)
				return RouteApplied
			}
		}
		a.goScreen(target, false)
		return RouteApplied

	case RouteSettings:
		sec := normalizeSettingsRouteSection(r.Section)
		a.showSection(sec)
		target := sec
		if target == "" && a.isPhoneNow() && a.Settings.Mode == "" {
			target = "connection"
		}
		a.setMobileSettingsSection(target)
		a.cancelSettingsWarm()
		a.warmSettings()
		if a.Screen != ScreenSettings {
			a.enterScreenNow(ScreenSettings, false)
		} else {
			a.Sync()
		}
		return RouteApplied

	case RouteHome:
		q := strings.TrimSpace(r.Query)
		if q != "" && (s == nil || s.Client() == nil) {
			return RoutePending
		}
		if s == nil {
			a.goHomeRoot(false)
			return RouteApplied
		}
		if a.Screen == ScreenAlbum && fromBrowser {
			if top, ok := a.peekNavEntry(); ok && top.kind == navEntryScreen && top.screen == ScreenHome && strings.TrimSpace(s.Search.Term) == q {
				a.fly.instant = true
				a.Back()
				return RouteApplied
			}
		}
		if a.Screen == ScreenHome && s.Search.Artist.ID != "" {
			top, ok := a.peekNavEntry()
			if (!ok || (top.kind == navEntryScreen && top.screen == ScreenHome)) && strings.TrimSpace(s.Search.Term) == q {
				a.artistFly.instant = true
				a.closeArtist(false)
				return RouteApplied
			}
		}
		a.goHomeRoot(false)
		if q != "" {
			s.SetOmniText(q)
			s.SearchNow(q)
		} else if strings.TrimSpace(s.Search.Term) != "" || len(s.Omni.Links) > 0 {
			s.SetOmniText("")
			s.WantSearch("")
		}
		a.Sync()
		return RouteApplied

	case RouteArtist, RouteAlbum, RoutePlaylist, RouteMusicVideo, RouteQueueJob:
		if s == nil || s.Client() == nil {
			return RoutePending
		}
		if r.ID == "" {
			fallback := RouteHome
			if r.Kind == RouteQueueJob {
				fallback = RouteQueue
			}
			return a.ApplyRoute(Route{Kind: fallback}, fromBrowser)
		}
	default:
		return a.ApplyRoute(Route{Kind: RouteHome}, fromBrowser)
	}

	switch r.Kind {
	case RouteArtist:
		inc := strings.ToLower(strings.TrimSpace(r.Include))
		if inc == "" || !domain.ValidArtistPageInclude(inc) {
			inc = domain.ArtistIncludeAll
		}
		hit := client.SearchHit{
			Type: "artist",
			ID:   r.ID,
			URL:  catalogEntityURL("artist", r.Storefront, r.ID),
		}
		a.searchSel, a.searchReveal, a.searchKeyed = "", false, false
		a.backKeyed, a.focusArtistBack = false, false
		a.artistFly.reset()
		a.artistFly.instant = true
		a.goHomeRoot(false)
		a.pushNavEntry(navEntry{kind: navEntryScreen, screen: ScreenHome})
		s.OpenArtistIn(hit, r.Storefront)
		if inc != domain.ArtistIncludeAll {
			s.SelectArtistInclude(inc)
		}
		a.Sync()
		return RouteApplied

	case RouteAlbum, RoutePlaylist:
		typ := "album"
		if r.Kind == RoutePlaylist {
			typ = "playlist"
		}
		a.prepareCatalogRoute()
		a.OpenAlbum(client.SearchHit{Type: typ, ID: r.ID, URL: catalogEntityURL(typ, r.Storefront, r.ID)})
		a.fly.instant = true
		a.Sync()
		return RouteApplied

	case RouteMusicVideo:
		seq := a.routeJobSeq
		a.routeJobPending = true
		a.routeJobEpoch = s.DBEpoch()
		if !s.LoadVideoPreview(r.Storefront, r.ID, func(hit client.SearchHit, found bool) {
			if a.routeJobSeq != seq || a.SetupBlocksNavigation() {
				return
			}
			a.routeJobPending = false
			a.routeResolveSeq++
			if found {
				a.prepareCatalogRoute()
				a.openVideoPreviewFrom(hit, "", videoReturn)
				a.fly.instant = true
			} else if a.Screen == ScreenAlbum && a.isStandaloneVideoPage() {
				a.goHomeRoot(false)
				return
			}
			a.Sync()
		}) {
			a.routeJobPending = false
			return RoutePending
		}
		return RouteAsync

	default: // RouteQueueJob
		openLoadedJob := func() {
			if a.Screen != ScreenQueue {
				a.enterScreenNow(ScreenQueue, false)
			}
			a.fly.instant = true
			a.OpenJob(r.ID)
			a.fly.instant = true
			a.Sync()
		}
		if s.Job(r.ID) != nil {
			openLoadedJob()
			return RouteApplied
		}
		seq := a.routeJobSeq
		a.routeJobPending = true
		a.routeJobEpoch = s.DBEpoch()
		if !s.LoadJob(r.ID, func(found bool) {
			if a.routeJobSeq != seq || a.SetupBlocksNavigation() {
				return
			}
			a.routeJobPending = false
			a.routeResolveSeq++
			if found {
				openLoadedJob()
				return
			}
			if a.Screen != ScreenQueue {
				a.goScreen(ScreenQueue, false)
				return
			}
			a.Sync()
		}) {
			a.routeJobPending = false
			return RoutePending
		}
		return RouteAsync
	}
}

func (a *App) prepareCatalogRoute() {
	if a.Screen != ScreenHome && a.Screen != ScreenLibrary && a.Screen != ScreenQueue && a.Screen != ScreenAlbum {
		a.goHomeRoot(false)
	}
	if a.Screen == ScreenAlbum && len(a.navStack) == 0 && len(a.trail) == 0 {
		a.pushNavEntry(navEntry{kind: navEntryScreen, screen: ScreenHome})
	}
	a.fly.instant = true
}
