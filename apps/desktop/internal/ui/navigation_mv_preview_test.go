package ui

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/demo"
	"amdl/internal/domain"
)

// visitHistory simulates popstate followed by the controller binding the
// accepted entry. An unkeyed ApplyRoute is a public deep link.
func visitHistory(a *App, key string, r Route) RouteApplyResult {
	result := a.ApplyRouteWithState(r, true, key)
	if result == RouteApplied {
		a.BindRouteState(key)
	}
	return result
}

// Bug A: Library playlist with a catalog ID opened -> browser Back to Library ->
// browser Forward must keep the library copy (Account, Playlist, Version, tracks)
// without turning into the catalog playlist or leaking account info into URLs.
func TestLibraryPlaylistCatalogIDBrowserBackForwardPreservesLibraryCopy(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var (
		libCalls     atomic.Int32
		catalogCalls atomic.Int32
	)
	jpAccounts := []client.Account{
		{ID: "jp1", Name: "jp1@example.com", Region: "jp", Default: true, Enabled: true, AppleLibrary: true, State: client.AccountActive},
		{ID: "jp2", Name: "jp2@example.com", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive},
	}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/accounts": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, client.AccountList{Accounts: jpAccounts})
		},
		"GET /api/v1/apple-library/playlists/p.lib-100/tracks": func(w http.ResponseWriter, r *http.Request) {
			if got := r.URL.Query().Get("account"); got != "jp2" {
				http.Error(w, "wrong account: "+got, http.StatusBadRequest)
				return
			}
			libCalls.Add(1)
			testkit.Reply(w, http.StatusOK, client.AppleLibraryTracks{
				Items: []domain.AppleLibraryTrack{
					{SongID: "i.lib-1", CatalogID: "1001", Name: "Library Track 1", ArtistName: "Artist", DurationMS: 200000},
					{SongID: "i.lib-2", CatalogID: "1002", Name: "Library Track 2", ArtistName: "Artist", DurationMS: 210000},
				},
			})
		},
		"GET /api/v1/playlists/pl.u-cat-100": func(w http.ResponseWriter, r *http.Request) {
			catalogCalls.Add(1)
			testkit.Reply(w, http.StatusOK, client.Album{
				ID:         "pl.u-cat-100",
				Title:      "Catalog Version",
				ArtistName: "Apple Music",
				Storefront: "jp",
				Tracks: []client.AlbumTrack{
					{ID: "9001", DiscNumber: 1, TrackNumber: 1, Name: "Catalog Track Only", DurationMS: 180000},
				},
			})
		},
	})
	s := a.Store
	s.WatchAccounts()
	run(func() bool { return s.Loaded && len(s.Server.Accounts) == 2 })

	s.Library.AppleAccount = "jp2"
	s.Library.AppleKind = "playlists"
	a.Go(ScreenLibrary)

	item := domain.AppleLibraryItem{
		Kind:        "playlists",
		ID:          "p.lib-100",
		CatalogID:   "pl.u-cat-100",
		URL:         "https://music.apple.com/jp/playlist/my-mix/pl.u-cat-100",
		Name:        "My Library Mix",
		ArtistName:  "jp2",
		VersionHash: "ver-99",
		TrackCount:  2,
	}
	a.BindRouteState("lib")
	a.openApplePlaylist(item)
	run(func() bool {
		return s.Search.Album.Status == store.SearchReady && len(s.Search.Album.Album.Tracks) == 2
	})

	route, ok := a.CurrentRoute()
	if !ok {
		t.Fatal("CurrentRoute returned ok=false on library playlist")
	}
	hash := route.Hash()
	if hash != "#/playlist/jp/pl.u-cat-100" {
		t.Fatalf("library playlist hash = %q, want #/playlist/jp/pl.u-cat-100", hash)
	}
	if strings.Contains(hash, "jp2") || strings.Contains(hash, "p.lib-100") || strings.Contains(hash, "ver-99") {
		t.Fatalf("shareable playlist URL leaked sensitive account/library state: %q", hash)
	}

	a.BindRouteState("pl")
	// Browser Back -> Library
	if got := visitHistory(a, "lib", Route{Kind: RouteLibrary}); got != RouteApplied {
		t.Fatalf("browser Back to Library = %v, want RouteApplied", got)
	}
	if a.Screen != ScreenLibrary {
		t.Fatalf("after browser Back: screen = %v, want ScreenLibrary", a.Screen)
	}

	// Browser Forward -> Playlist (same account jp2, same DB)
	fwdRoute, ok := ParseRouteHash(hash)
	if !ok {
		t.Fatalf("ParseRouteHash(%q) failed", hash)
	}
	if got := visitHistory(a, "pl", fwdRoute); got != RouteApplied {
		t.Fatalf("browser Forward to playlist = %v, want RouteApplied", got)
	}
	run(func() bool { return s.Search.Album.Status == store.SearchReady })

	p := &s.Search.Album
	if p.From.Account != "jp2" || p.From.Playlist != "p.lib-100" || p.From.Version != "ver-99" {
		t.Fatalf("browser Forward lost library playlist PageSource: got %+v, want Account=jp2 Playlist=p.lib-100 Version=ver-99", p.From)
	}
	if len(p.Album.Tracks) != 2 || p.Album.Tracks[0].Name != "Library Track 1" {
		t.Fatalf("browser Forward turned library playlist into catalog tracks: %+v", p.Album.Tracks)
	}
	if catalogCalls.Load() != 0 {
		t.Fatalf("browser Forward fetched catalog playlist %d times, want 0", catalogCalls.Load())
	}
	if a.backTo() != ScreenLibrary {
		t.Fatalf("browser Forward lost Library return path: backTo=%v", a.backTo())
	}

	// A new navigation to the same public address has no authority to
	// recover the private source. Going back to the original entry still does.
	visitHistory(a, "lib", Route{Kind: RouteLibrary})
	a.ApplyRoute(fwdRoute, true)
	run(func() bool { return s.Search.Album.Status == store.SearchReady })
	if p.From != (store.PageSource{}) || len(p.Album.Tracks) != 1 || p.Album.Tracks[0].Name != "Catalog Track Only" {
		t.Fatalf("manual playlist URL got private tracks: %+v", p.From)
	}
	a.Back()
	visitHistory(a, "pl", fwdRoute)
	if p.From.Account != "jp2" {
		t.Fatal("opening the public route replaced the private entry")
	}

	// Account switch isolation: Back -> switch Library account jp2 -> jp1 -> Forward
	// must NOT reuse jp2's private library playlist state.
	if got := visitHistory(a, "lib", Route{Kind: RouteLibrary}); got != RouteApplied {
		t.Fatalf("second browser Back = %v", got)
	}
	s.Library.AppleAccount = "jp1"
	if got := visitHistory(a, "pl", fwdRoute); got != RouteApplied {
		t.Fatalf("browser Forward after account switch = %v", got)
	}
	run(func() bool { return s.Search.Album.Status == store.SearchReady })
	if s.Search.Album.From.Account == "jp2" || s.Search.Album.From.Playlist == "p.lib-100" {
		t.Fatalf("reused jp2 library playlist state under jp1: %+v", s.Search.Album.From)
	}
}

func TestNavigationHistoryLibraryOnlyPlaylistKeepsPrivateIDOutOfURL(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	s := a.Store
	run(func() bool { return s.Loaded })
	a.Go(ScreenLibrary)
	s.Server.Accounts = []client.Account{{ID: "jp2", Enabled: true, Region: "jp"}}
	s.Library.AppleAccount = "jp2"
	a.openApplePlaylist(domain.AppleLibraryItem{Kind: "playlists", ID: "p.private", VersionHash: "v7"})
	a.BindRouteState("playlist")
	r, _ := a.CurrentRoute()
	if strings.Contains(r.Hash(), "p.private") || r.Hash() == "#/library" {
		t.Fatalf("private playlist needs its own anonymous history entry: %q", r.Hash())
	}
	visitHistory(a, "library", Route{Kind: RouteLibrary})
	visitHistory(a, "playlist", r)
	if a.Screen != ScreenAlbum || s.Search.Album.From.Playlist != "p.private" {
		t.Fatalf("keyed forward lost the private source: %+v", s.Search.Album.From)
	}
	a.Back()
	a.ApplyRoute(r, true)
	if a.Screen != ScreenLibrary {
		t.Fatalf("unkeyed private route reopened a detail: %v", a.Screen)
	}
}

// Bug B: Search -> Album scrolled to 850 -> Artist -> Browser Back -> Browser
// Forward -> Esc must return to the source Album at scroll ~850, not Search.
func TestSearchAlbumScroll850ArtistBrowserBackForwardEscReturnsAlbumAtScroll(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	albumHit := client.SearchHit{
		Type:       "album",
		ID:         "alb-850",
		Name:       "Long Album",
		ArtistName: "Hikaru Utada",
		ArtistID:   "art-utada-850",
		URL:        "https://music.apple.com/jp/album/long-album/alb-850",
		TrackCount: 60,
	}
	artistHit := client.SearchHit{
		Type: "artist",
		ID:   "art-utada-850",
		Name: "Hikaru Utada",
		URL:  "https://music.apple.com/jp/artist/hikaru-utada/art-utada-850",
	}

	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/search": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.SearchResult{
				Term:       r.URL.Query().Get("term"),
				Storefront: "jp",
				Albums:     &client.HitGroup{Items: []client.SearchHit{albumHit}},
			})
		},
		"GET /api/v1/albums/alb-850": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.Album{
				ID:         albumHit.ID,
				Title:      albumHit.Name,
				ArtistName: albumHit.ArtistName,
				ArtistID:   albumHit.ArtistID,
				Storefront: "jp",
				Tracks:     makeNamedTracks("long", 60),
			})
		},
		"GET /api/v1/artists/art-utada-850/albums": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
				Storefront:   "jp",
				Include:      domain.ArtistIncludeAll,
				PrimaryTotal: 1,
				Artist:       artistHit,
				Sections:     []client.ArtistSection{{ID: domain.ArtistIncludeAlbums, Label: "Albums", Count: 1}},
				Albums:       client.HitGroup{Items: []client.SearchHit{albumHit}},
			})
		},
	})
	s := a.Store
	run(func() bool { return s.Loaded })

	tt := stillTester(a.View, 1280, 680)
	defer tt.Close()

	// 1. Search -> open Album -> scroll to 850.
	a.Go(ScreenHome)
	s.SetOmniText("utada")
	s.SearchNow("utada")
	run(func() bool { return s.Search.Status == store.SearchReady })

	a.BindRouteState("search")
	a.OpenAlbum(albumHit)
	run(func() bool {
		return s.Search.Album.ID == albumHit.ID && s.Search.Album.Status == store.SearchReady && len(s.Search.Album.Album.Tracks) == 60
	})
	tt.Frame()
	if a.albumList == nil || a.albumList.MaxY() < 850 {
		t.Fatalf("expected album MaxY >= 850, got albumList=%v maxY=%v", a.albumList, func() float32 {
			if a.albumList == nil {
				return 0
			}
			return a.albumList.MaxY()
		}())
	}
	a.albumList.ScrollTo(0, 850)
	tt.Frame()
	if got := a.albumList.Y(); got < 845 || got > 855 {
		t.Fatalf("album scroll before artist = %v, want 850", got)
	}

	// 2. Album -> Artist.
	a.BindRouteState("album")
	a.openArtistDirect(artistHit, "jp")
	run(func() bool { return s.Search.Artist.ID == artistHit.ID && s.Search.Artist.Status == store.SearchReady })
	tt.Frame()

	a.BindRouteState("artist")
	// 3. Browser Back -> Album.
	if got := visitHistory(a, "album", Route{Kind: RouteAlbum, Storefront: "jp", ID: albumHit.ID}); got != RouteApplied {
		t.Fatalf("browser Back to Album = %v, want RouteApplied", got)
	}
	tt.Frame()
	tt.Frame()
	if a.Screen != ScreenAlbum || s.Search.Album.ID != albumHit.ID {
		t.Fatalf("after browser Back: screen=%v album=%q", a.Screen, s.Search.Album.ID)
	}
	if got := a.albumList.Y(); got < 840 || got > 860 {
		t.Fatalf("after browser Back: album scroll = %v, want ~850", got)
	}

	// 4. Browser Forward -> Artist.
	if got := visitHistory(a, "artist", Route{Kind: RouteArtist, Storefront: "jp", ID: artistHit.ID}); got != RouteApplied {
		t.Fatalf("browser Forward to Artist = %v, want RouteApplied", got)
	}
	tt.Frame()
	if a.Screen != ScreenHome || s.Search.Artist.ID != artistHit.ID {
		t.Fatalf("after browser Forward: screen=%v artist=%q", a.Screen, s.Search.Artist.ID)
	}
	if bc := a.artistBackCopy(); bc.text != albumHit.Name {
		t.Fatalf("after browser Forward: artist Back label = %q, want %q", bc.text, albumHit.Name)
	}

	// 5. Press Esc on Artist -> must return to source Album at scroll ~850, NOT Search!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if a.Screen != ScreenAlbum || s.Search.Album.ID != albumHit.ID {
		t.Fatalf("Esc after browser Back->Forward jumped away from source Album: screen=%v album=%q artist=%q", a.Screen, s.Search.Album.ID, s.Search.Artist.ID)
	}
	if got := a.albumList.Y(); got < 840 || got > 860 {
		t.Fatalf("Esc returned to source Album with lost scroll = %v, want ~850", got)
	}
}

// Bug C: MV preview from multiple entry points must use a recoverable MV preview
// route (never synthetic #/queue/preview:music-video:ID hitting /downloads/ 404),
// preserve origin and return path across browser Back/Forward, recover on cold
// refresh & legacy preview hash, and never leak account info into shareable URLs.
func TestMVPreviewRouteMultiEntryBackForwardColdRefreshAndLegacyHash(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var (
		mu             sync.Mutex
		downloadPaths  []string
		lookupRequests []string
	)
	jpAccounts := []client.Account{
		{ID: "jp1", Region: "jp", Default: true, Enabled: true, AppleLibrary: true, State: client.AccountActive},
		{ID: "jp2", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive},
	}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/accounts": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, client.AccountList{Accounts: jpAccounts})
		},
		"GET /api/v1/downloads/real-mv-job": func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			downloadPaths = append(downloadPaths, r.URL.Path)
			mu.Unlock()
			testkit.Reply(w, http.StatusOK, client.DownloadDetail{
				Job: domain.Job{
					ID: "real-mv-job", Type: "music-video", Status: domain.JobCompleted,
					ResourceKind: domain.ResourceMusicVideo, ResourceID: "910",
					Title: "Real Downloaded MV", ArtistName: "Artist", Storefront: "jp",
				},
			})
		},
		"GET /api/v1/downloads/{id}": func(w http.ResponseWriter, r *http.Request) {
			if r.PathValue("id") == "events" {
				// Let SSE feed stream stay open cleanly.
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				<-r.Context().Done()
				return
			}
			mu.Lock()
			downloadPaths = append(downloadPaths, r.URL.Path)
			mu.Unlock()
			testkit.Fail(w, http.StatusNotFound, "not_found", "job not found")
		},
		"POST /api/v1/lookup": func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				URL string `json:"url"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			lookupRequests = append(lookupRequests, req.URL)
			mu.Unlock()
			switch {
			case strings.Contains(req.URL, "/910"):
				sf := "jp"
				title := "Cold Refresh MV JP"
				if strings.Contains(req.URL, "/us/") {
					sf = "us"
					title = "Cold Refresh MV US"
				}
				testkit.Reply(w, http.StatusOK, client.Lookup{
					Input:      req.URL,
					Type:       "music-video",
					Storefront: sf,
					ID:         "910",
					Title:      title,
					ArtistName: "YOASOBI",
					ArtistID:   "art-yoasobi",
					Genre:      "J-Pop",
					DurationMS: 215000,
				})
			default:
				testkit.Fail(w, http.StatusNotFound, "catalog_not_found", "not found")
			}
		},
	})
	s := a.Store
	s.WatchAccounts()
	run(func() bool { return s.Loaded && len(s.Server.Accounts) == 2 })

	// 1. Entry: Home Search MV grid -> Back -> snapshot wipes synthetic job -> Forward -> Back.
	a.Go(ScreenHome)
	s.SetOmniText("clip")
	s.Search.Term = "clip"
	s.Search.Status = store.SearchReady
	mvSearch := client.SearchHit{
		Type: "music-video", ID: "900", Name: "Search MV",
		URL:        "https://music.apple.com/jp/music-video/search-mv/900",
		ArtistName: "Artist", Genre: "J-Pop", DurationMS: 200000,
	}
	a.BindRouteState("search")
	a.actOnVideo(mvSearch)
	a.BindRouteState("search-mv")
	r1, ok := a.CurrentRoute()
	if !ok {
		t.Fatal("CurrentRoute returned ok=false on MV preview")
	}
	if strings.Contains(r1.Hash(), "preview:music-video") || strings.Contains(r1.Hash(), "preview%3Amusic-video") || r1.Kind == RouteQueueJob {
		t.Fatalf("MV preview emitted synthetic queue job route: %+v (%q)", r1, r1.Hash())
	}
	if r1.Hash() != "#/music-video/jp/900" {
		t.Fatalf("MV preview hash = %q, want #/music-video/jp/900", r1.Hash())
	}
	if got := visitHistory(a, "search", Route{Kind: RouteHome, Query: "clip"}); got != RouteApplied {
		t.Fatalf("browser Back from Search MV = %v", got)
	}
	// Simulate an overview SSE snapshot dropping non-active synthetic preview job from s.byID.
	s.ApplySnapshot(client.DownloadList{EventCursor: 20, Downloads: []domain.Job{}})
	if got := visitHistory(a, "search-mv", r1); got != RouteApplied {
		t.Fatalf("browser Forward to Search MV = %v, want RouteApplied", got)
	}
	if a.Screen != ScreenAlbum || s.Detail() == nil || !s.Detail().PreviewOnly || s.Detail().ResourceID != "900" {
		t.Fatalf("browser Forward lost MV preview: screen=%v detail=%+v", a.Screen, s.Detail())
	}
	if a.backTo() != ScreenHome {
		t.Fatalf("Search MV Forward lost Home origin: backTo=%v", a.backTo())
	}
	a.Back()
	if a.Screen != ScreenHome || s.Search.Term != "clip" {
		t.Fatalf("Back from restored Search MV landed on screen=%v term=%q", a.Screen, s.Search.Term)
	}

	// 2. Entry: Artist MV shelf -> Back -> Forward -> Back returns to Artist.
	artistHit := client.SearchHit{Type: "artist", ID: "art-9", Name: "Shelf Artist", URL: "https://music.apple.com/jp/artist/shelf/art-9"}
	a.openArtistDirect(artistHit, "jp")
	mvArtist := client.SearchHit{
		Type: "music-video", ID: "902", Name: "Artist MV",
		URL: "https://music.apple.com/jp/music-video/artist-mv/902", ArtistName: "Shelf Artist",
	}
	a.BindRouteState("artist")
	a.actOnVideo(mvArtist)
	a.BindRouteState("artist-mv")
	r2, _ := a.CurrentRoute()
	if got := visitHistory(a, "artist", Route{Kind: RouteArtist, Storefront: "jp", ID: "art-9"}); got != RouteApplied {
		t.Fatalf("browser Back to Artist = %v", got)
	}
	s.ApplySnapshot(client.DownloadList{EventCursor: 21, Downloads: []domain.Job{}})
	if got := visitHistory(a, "artist-mv", r2); got != RouteApplied {
		t.Fatalf("browser Forward to Artist MV = %v", got)
	}
	a.Back()
	if a.Screen != ScreenHome || s.Search.Artist.ID != "art-9" {
		t.Fatalf("Back from restored Artist MV lost Artist origin: screen=%v artist=%q", a.Screen, s.Search.Artist.ID)
	}

	// 3. Entry: Library MV (account jp2) -> hash has no jp2 -> Back -> Forward -> Back returns to Library.
	a.Go(ScreenLibrary)
	s.Library.AppleAccount = "jp2"
	mvLib := client.SearchHit{
		Type: "music-video", ID: "903", Name: "Library MV",
		URL: "https://music.apple.com/jp/music-video/lib-mv/903", ArtistName: "Lib Artist",
	}
	a.BindRouteState("lib")
	a.actOnVideo(mvLib)
	a.BindRouteState("lib-mv")
	r3, _ := a.CurrentRoute()
	if strings.Contains(r3.Hash(), "jp2") {
		t.Fatalf("Library MV preview URL leaked account: %q", r3.Hash())
	}
	if got := visitHistory(a, "lib", Route{Kind: RouteLibrary}); got != RouteApplied {
		t.Fatalf("browser Back to Library = %v", got)
	}
	s.ApplySnapshot(client.DownloadList{EventCursor: 22, Downloads: []domain.Job{}})
	if got := visitHistory(a, "lib-mv", r3); got != RouteApplied {
		t.Fatalf("browser Forward to Library MV = %v", got)
	}
	if a.backTo() != ScreenLibrary {
		t.Fatalf("Library MV Forward lost Library origin: backTo=%v", a.backTo())
	}
	a.Back()
	if a.Screen != ScreenLibrary {
		t.Fatalf("Back from restored Library MV landed on %v, want ScreenLibrary", a.Screen)
	}

	// 4. Cold refresh via new route #/music-video/jp/910 -> recovers via POST /api/v1/lookup.
	a.Go(ScreenHome)
	coldRoute, ok := ParseRouteHash("#/music-video/jp/910")
	if !ok || coldRoute.Hash() != "#/music-video/jp/910" {
		t.Fatalf("ParseRouteHash(#/music-video/jp/910) = (%+v, %v, hash=%q)", coldRoute, ok, coldRoute.Hash())
	}
	if got := a.ApplyRoute(coldRoute, true); got != RouteAsync {
		t.Fatalf("cold MV preview ApplyRoute = %v, want RouteAsync", got)
	}
	run(func() bool {
		return a.Screen == ScreenAlbum && s.Detail() != nil && s.Detail().PreviewOnly && s.Detail().ResourceID == "910" && s.Detail().Title == "Cold Refresh MV JP"
	})
	if a.backTo() != ScreenHome {
		t.Fatalf("cold MV preview return path = %v, want ScreenHome", a.backTo())
	}

	// 5. Cross-region #/music-video/us/910 must NOT reuse JP preview.
	usRoute, _ := ParseRouteHash("#/music-video/us/910")
	if got := a.ApplyRoute(usRoute, true); got != RouteAsync {
		t.Fatalf("cross-region US MV ApplyRoute = %v, want RouteAsync", got)
	}
	run(func() bool {
		return s.Detail() != nil && s.Detail().Storefront == "us" && s.Detail().Title == "Cold Refresh MV US"
	})

	// 6. Legacy preview hash #/queue/preview%3Amusic-video%3A910 must recover as MV preview (NOT 404 /downloads/).
	a.Go(ScreenHome)
	legacyRoute, ok := ParseRouteHash("#/queue/preview%3Amusic-video%3A910")
	if !ok || legacyRoute.Kind == RouteQueueJob || legacyRoute.ID != "910" {
		t.Fatalf("legacy preview hash parsed as (%+v, %v), want recoverable MV preview route", legacyRoute, ok)
	}
	if got := a.ApplyRoute(legacyRoute, true); got != RouteAsync {
		t.Fatalf("legacy preview ApplyRoute = %v, want RouteAsync", got)
	}
	run(func() bool {
		return a.Screen == ScreenAlbum && s.Detail() != nil && s.Detail().PreviewOnly && s.Detail().ResourceID == "910"
	})

	// 7. Real download detail #/queue/real-mv-job still works as RouteQueueJob.
	realRoute, ok := ParseRouteHash("#/queue/real-mv-job")
	if !ok || realRoute.Kind != RouteQueueJob {
		t.Fatalf("real job hash parsed as (%+v, %v)", realRoute, ok)
	}
	if got := a.ApplyRoute(realRoute, true); got != RouteAsync {
		t.Fatalf("real job ApplyRoute = %v, want RouteAsync", got)
	}
	run(func() bool {
		return a.Screen == ScreenAlbum && s.Detail() != nil && !s.Detail().PreviewOnly && s.Detail().ID == "real-mv-job"
	})

	// Never hit /api/v1/downloads/preview:...
	mu.Lock()
	defer mu.Unlock()
	for _, p := range downloadPaths {
		if strings.Contains(p, "preview:") {
			t.Fatalf("MV preview queried downloads endpoint: %q", p)
		}
	}
	if len(lookupRequests) < 3 {
		t.Fatalf("expected >=3 lookup requests (jp, us, legacy), got %v", lookupRequests)
	}
}

// Bug D: Library with two accounts in the same storefront (jp1, jp2): MV quick
// play carries jp2, and opening MV preview then playing must also carry jp2
// (and never leak jp2 after switching account or opening from Search).
func TestLibrarySameRegionDualAccountMVQuickPlayAndPreviewPlayCarrySelectedAccount(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	mvs := []domain.AppleLibraryItem{
		{
			ID: "l.mv.2", Kind: "music-videos", CatalogID: "170000222",
			Name: "JP Dual MV", ArtistName: "JP Artist",
			URL: "https://music.apple.com/jp/music-video/demo/170000222", DurationMS: 215000,
		},
	}
	jpAccounts := []client.Account{
		{ID: "jp1", Name: "jp1@example.com", Region: "jp", Default: true, Enabled: true, AppleLibrary: true, State: client.AccountActive},
		{ID: "jp2", Name: "jp2@example.com", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive},
	}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/accounts": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, client.AccountList{Accounts: jpAccounts})
		},
		"GET /api/v1/apple-library/status": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, client.AppleLibraryStatus{Accounts: []client.AppleLibraryAccountStatus{
				{AccountID: "jp1", Name: "jp1@example.com", Region: "jp", Default: true, Enabled: true, Available: true, Counts: map[string]int{"music-videos": len(mvs)}},
				{AccountID: "jp2", Name: "jp2@example.com", Region: "jp", Enabled: true, Available: true, Counts: map[string]int{"music-videos": len(mvs)}},
			}})
		},
		"GET /api/v1/apple-library/music-videos": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, client.AppleLibraryPage{Kind: "music-videos", Items: mvs, Total: len(mvs)})
		},
	})
	a.Art = nil
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	var started []listening.Track
	var start listening.Start
	p.Play = func(q []listening.Track, st listening.Start) { started, start = q, st; p.Begin(q, st) }

	a.Store.WatchAccounts()
	run(func() bool { return a.Store.Loaded && len(a.Store.Server.Accounts) == 2 })
	a.Go(ScreenLibrary)
	a.AppleKind("music-videos")

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool { return a.Store.Library.AppleSync != nil })
	a.Store.SetAppleAccount("jp2")
	run(func() bool {
		return a.Store.Library.AppleStatus == store.SearchReady && len(a.Store.Library.Apple.Items) == 1
	})
	tt.Frame()

	// 1. Quick play from Library carries jp2.
	a.playAppleLibraryVideo(mvs[0])
	if len(started) != 1 || started[0].Account != "jp2" || start.Account != "jp2" || started[0].Storefront != "jp" {
		t.Fatalf("quick play = (%+v, %+v), want Account=jp2 Storefront=jp", started, start)
	}
	p.Clear()
	p.Expanded.Set(false)
	tt.Frame()

	a.BindRouteState("lib")
	// 2. Click MV card body -> preview detail -> Play carries jp2.
	started, start = nil, listening.Start{}
	if err := tt.Click("JP Dual MV"); err != nil {
		t.Fatalf("click Library MV card: %v", err)
	}
	tt.Frame()
	if a.Screen != ScreenAlbum || a.Store.Detail() == nil || !a.Store.Detail().PreviewOnly {
		t.Fatalf("expected MV preview detail: screen=%v detail=%+v", a.Screen, a.Store.Detail())
	}
	if r, ok := a.CurrentRoute(); !ok || strings.Contains(r.Hash(), "jp2") {
		t.Fatalf("preview route leaked account: (%+v, %v, %q)", r, ok, r.Hash())
	}
	if err := tt.Click(locales.PlayerPlay()); err != nil {
		t.Fatalf("click Play on MV preview detail: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if len(started) != 1 || !started[0].IsVideo || started[0].ID != "170000222" ||
		started[0].Account != "jp2" || start.Account != "jp2" || started[0].Storefront != "jp" {
		t.Fatalf("preview play = (%+v, %+v), want Account=jp2 Storefront=jp", started, start)
	}
	p.Expanded.Set(false)
	tt.Frame()

	// 3. Browser Back -> Library -> Browser Forward -> Play STILL carries jp2.
	a.BindRouteState("jp2-mv")
	mvRoute, _ := a.CurrentRoute()
	if got := visitHistory(a, "lib", Route{Kind: RouteLibrary}); got != RouteApplied {
		t.Fatalf("browser Back to Library = %v", got)
	}
	if got := visitHistory(a, "jp2-mv", mvRoute); got != RouteApplied {
		t.Fatalf("browser Forward to Library MV = %v", got)
	}
	tt.Frame()
	started, start = nil, listening.Start{}
	if err := tt.Click(locales.PlayerPlay()); err != nil {
		t.Fatalf("click Play after Back->Forward: %v", err)
	}
	if len(started) != 1 || started[0].Account != "jp2" || start.Account != "jp2" {
		t.Fatalf("preview play after Back->Forward = (%+v, %+v), want Account=jp2", started, start)
	}
	p.Expanded.Set(false)

	// 4. Opening the same MV from Home Search must NOT carry jp2.
	a.Go(ScreenHome)
	a.actOnVideo(client.SearchHit{
		Type: "music-video", ID: "170000222", Name: "JP Dual MV",
		URL: "https://music.apple.com/jp/music-video/demo/170000222", ArtistName: "JP Artist", DurationMS: 215000,
	})
	started, start = nil, listening.Start{}
	a.playVideoJob(a.Store.Detail())
	if len(started) != 1 || started[0].Account != "" || start.Account != "" {
		t.Fatalf("Search MV preview leaked Library account: (%+v, %+v)", started, start)
	}

	// 5. Switch Library account jp2 -> jp1: clicking MV opens preview with jp1,
	// and Back -> switch jp1 -> jp2 -> Forward must NOT reuse jp1 under jp2.
	a.Go(ScreenLibrary)
	a.BindRouteState("lib")
	a.Store.SetAppleAccount("jp1")
	run(func() bool { return a.Store.Library.AppleAccount == "jp1" })
	a.actOnVideo(client.SearchHit{
		Type: "music-video", ID: "170000222", Name: "JP Dual MV",
		URL: "https://music.apple.com/jp/music-video/demo/170000222", ArtistName: "JP Artist", DurationMS: 215000,
	})
	started, start = nil, listening.Start{}
	a.playVideoJob(a.Store.Detail())
	if len(started) != 1 || started[0].Account != "jp1" || start.Account != "jp1" {
		t.Fatalf("jp1 preview play = (%+v, %+v), want Account=jp1", started, start)
	}
	a.BindRouteState("jp1-mv")
	jp1Route, _ := a.CurrentRoute()
	if got := visitHistory(a, "lib", Route{Kind: RouteLibrary}); got != RouteApplied {
		t.Fatalf("Back to Library from jp1 MV = %v", got)
	}
	a.Store.SetAppleAccount("jp2")
	// Forward after switching jp1 -> jp2 must refuse jp1's cached preview snapshot
	// and fall through to async lookup (without reusing jp1).
	if got := visitHistory(a, "jp1-mv", jp1Route); got != RouteAsync {
		t.Fatalf("Forward after account switch = %v, want RouteAsync (no stale jp1 reuse)", got)
	}
	if d := a.Store.Detail(); d != nil && d.PreviewAccount == "jp1" {
		t.Fatalf("Forward after account switch leaked jp1 PreviewAccount: %+v", d)
	}
}

// Covers: pasted link card MV preview Back/Forward preserving links, MV preview
// -> Artist -> Esc returning to MV preview, immediate Back->Forward without
// intermediate layout frame preserving scroll 850, async MV lookup cancellation
// on Library and newer MV navigation, 404 MV fallback, and DB replacement
// invalidating cached Library playlist / MV snapshots.
func TestNavigationMVPreviewEdgeCasesLinksArtistAsyncCancelAndDBReset(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("pasted-link-and-mv-to-artist-return", func(t *testing.T) {
		const mvURL = "https://music.apple.com/jp/music-video/link-clip/904"
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"GET /api/v1/artists/art-mv-904/albums": func(w http.ResponseWriter, r *http.Request) {
				testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
					Storefront: "jp", Include: domain.ArtistIncludeAll, PrimaryTotal: 1,
					Artist:   client.SearchHit{Type: "artist", ID: "art-mv-904", Name: "MV Artist"},
					Sections: []client.ArtistSection{{ID: domain.ArtistIncludeAlbums, Label: "Albums", Count: 1}},
					Albums:   client.HitGroup{Items: []client.SearchHit{{Type: "album", ID: "al-1", Name: "Album"}}},
				})
			},
		})
		s := a.Store
		run(func() bool { return s.Loaded })

		a.Go(ScreenHome)
		s.SetOmniText(mvURL)
		l := s.Omni.Links[0]
		l.State = store.LinkReady
		l.Lookup = client.Lookup{
			Input: mvURL, Type: "music-video", Storefront: "jp", ID: "904",
			Title: "Link Clip", ArtistName: "MV Artist", ArtistID: "art-mv-904", DurationMS: 202000,
		}
		open := a.linkOpenAction(l)
		if open == nil {
			t.Fatal("linkOpenAction returned nil for MV link")
		}
		a.BindRouteState("links")
		open()

		r, ok := a.CurrentRoute()
		if !ok || r != (Route{Kind: RouteMusicVideo, Storefront: "jp", ID: "904"}) {
			t.Fatalf("pasted MV link route = (%+v, %v), want jp/904", r, ok)
		}

		a.BindRouteState("link-mv")
		// Browser Back -> Home keeps pasted link intact; Forward restores MV preview.
		if got := visitHistory(a, "links", Route{Kind: RouteHome}); got != RouteApplied {
			t.Fatalf("Back from link MV = %v", got)
		}
		if a.Screen != ScreenHome || len(s.Omni.Links) != 1 || s.Omni.Text != mvURL {
			t.Fatalf("pasted MV link lost after Back: screen=%v links=%d text=%q", a.Screen, len(s.Omni.Links), s.Omni.Text)
		}
		s.ApplySnapshot(client.DownloadList{EventCursor: 30, Downloads: []domain.Job{}})
		if got := visitHistory(a, "link-mv", r); got != RouteApplied {
			t.Fatalf("Forward to link MV = %v", got)
		}
		if a.Screen != ScreenAlbum || s.Detail() == nil || !s.Detail().PreviewOnly || s.Detail().ResourceID != "904" {
			t.Fatalf("Forward did not restore link MV preview: screen=%v detail=%+v", a.Screen, s.Detail())
		}

		// MV Preview -> click Artist -> snapshot wipes synthetic job -> closeArtist returns to MV preview.
		a.openArtistDirect(client.SearchHit{Type: "artist", ID: "art-mv-904", Name: "MV Artist"}, "jp")
		run(func() bool { return s.Search.Artist.ID == "art-mv-904" && s.Search.Artist.Status == store.SearchReady })
		s.ApplySnapshot(client.DownloadList{EventCursor: 31, Downloads: []domain.Job{}})
		a.closeArtist(false)
		if a.Screen != ScreenAlbum || s.Detail() == nil || !s.Detail().PreviewOnly || s.Detail().ResourceID != "904" {
			t.Fatalf("Back from Artist lost MV preview: screen=%v detail=%+v", a.Screen, s.Detail())
		}
		a.Back()
		if a.Screen != ScreenHome || s.Omni.Text != mvURL {
			t.Fatalf("Back from MV preview lost pasted link: screen=%v text=%q", a.Screen, s.Omni.Text)
		}
	})

	t.Run("rapid-back-forward-without-frame-keeps-scroll-850", func(t *testing.T) {
		albumHit := client.SearchHit{
			Type: "album", ID: "alb-fast-850", Name: "Fast Album", ArtistName: "Artist", ArtistID: "art-fast",
			URL: "https://music.apple.com/jp/album/fast-album/alb-fast-850", TrackCount: 60,
		}
		artistHit := client.SearchHit{
			Type: "artist", ID: "art-fast", Name: "Artist",
			URL: "https://music.apple.com/jp/artist/artist/art-fast",
		}
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"GET /api/v1/albums/alb-fast-850": func(w http.ResponseWriter, r *http.Request) {
				testkit.Reply(w, http.StatusOK, client.Album{
					ID: albumHit.ID, Title: albumHit.Name, ArtistName: albumHit.ArtistName, ArtistID: albumHit.ArtistID,
					Storefront: "jp", Tracks: makeNamedTracks("fast", 60),
				})
			},
			"GET /api/v1/artists/art-fast/albums": func(w http.ResponseWriter, r *http.Request) {
				testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
					Storefront: "jp", Include: domain.ArtistIncludeAll, PrimaryTotal: 1, Artist: artistHit,
					Sections: []client.ArtistSection{{ID: domain.ArtistIncludeAlbums, Label: "Albums", Count: 1}},
					Albums:   client.HitGroup{Items: []client.SearchHit{albumHit}},
				})
			},
		})
		s := a.Store
		run(func() bool { return s.Loaded })
		tt := stillTester(a.View, 1280, 680)
		defer tt.Close()

		a.Go(ScreenHome)
		a.OpenAlbum(albumHit)
		run(func() bool { return s.Search.Album.Status == store.SearchReady })
		tt.Frame()
		a.albumList.ScrollTo(0, 850)
		tt.Frame()

		a.BindRouteState("album")
		a.openArtistDirect(artistHit, "jp")
		run(func() bool { return s.Search.Artist.Status == store.SearchReady })
		tt.Frame()

		a.BindRouteState("artist")
		// Rapid Back -> Forward with ZERO intermediate tt.Frame() calls.
		if got := visitHistory(a, "album", Route{Kind: RouteAlbum, Storefront: "jp", ID: albumHit.ID}); got != RouteApplied {
			t.Fatalf("rapid Back = %v", got)
		}
		if got := visitHistory(a, "artist", Route{Kind: RouteArtist, Storefront: "jp", ID: artistHit.ID}); got != RouteApplied {
			t.Fatalf("rapid Forward = %v", got)
		}
		tt.Frame()
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		tt.Frame()
		if a.Screen != ScreenAlbum || s.Search.Album.ID != albumHit.ID {
			t.Fatalf("Esc after rapid Back->Forward landed on screen=%v album=%q", a.Screen, s.Search.Album.ID)
		}
		if got := a.albumList.Y(); got < 840 || got > 860 {
			t.Fatalf("rapid Back->Forward->Esc lost scroll 850: got %v", got)
		}
	})

	t.Run("async-mv-lookup-cancel-and-404", func(t *testing.T) {
		synctest.Test(t, testMVLookupNavigation)
	})

	t.Run("db-reconnect-invalidates-library-playlist-forward-snapshot", func(t *testing.T) {
		var catCalls atomic.Int32
		jpAccounts := []client.Account{
			{ID: "jp1", Region: "jp", Default: true, Enabled: true, AppleLibrary: true, State: client.AccountActive},
			{ID: "jp2", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive},
		}
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"GET /api/v1/accounts": func(w http.ResponseWriter, _ *http.Request) {
				testkit.Reply(w, http.StatusOK, client.AccountList{Accounts: jpAccounts})
			},
			"GET /api/v1/apple-library/playlists/p.lib-db/tracks": func(w http.ResponseWriter, r *http.Request) {
				testkit.Reply(w, http.StatusOK, client.AppleLibraryTracks{
					Items: []domain.AppleLibraryTrack{{SongID: "i.1", CatalogID: "1", Name: "Old DB Track"}},
				})
			},
			"GET /api/v1/playlists/pl.u-db-1": func(w http.ResponseWriter, r *http.Request) {
				catCalls.Add(1)
				testkit.Reply(w, http.StatusOK, client.Album{
					ID: "pl.u-db-1", Title: "Fresh Catalog", Storefront: "jp",
					Tracks: []client.AlbumTrack{{ID: "99", Name: "Fresh Track"}},
				})
			},
		})
		s := a.Store
		s.WatchAccounts()
		run(func() bool { return s.Loaded && len(s.Server.Accounts) == 2 })
		s.Library.AppleAccount = "jp2"
		a.Go(ScreenLibrary)
		a.openApplePlaylist(domain.AppleLibraryItem{
			Kind: "playlists", ID: "p.lib-db", CatalogID: "pl.u-db-1",
			URL: "https://music.apple.com/jp/playlist/db/pl.u-db-1", Name: "DB Mix", VersionHash: "v1",
		})
		run(func() bool { return s.Search.Album.Status == store.SearchReady })

		a.BindRouteState("pl")
		// Browser Back -> Library, then reconnect (new ConnGen + DBEpoch).
		if got := visitHistory(a, "lib", Route{Kind: RouteLibrary}); got != RouteApplied {
			t.Fatalf("Back = %v", got)
		}
		cl := s.Client()
		s.Connect(cl)
		run(func() bool { return s.Loaded })

		// Forward after DB/connection change must NOT reuse old DB's jp2 PageSource.
		if got := visitHistory(a, "pl", Route{Kind: RoutePlaylist, Storefront: "jp", ID: "pl.u-db-1"}); got != RouteApplied {
			t.Fatalf("Forward after reconnect = %v", got)
		}
		run(func() bool { return s.Search.Album.Status == store.SearchReady })
		if s.Search.Album.From != (store.PageSource{}) || catCalls.Load() == 0 {
			t.Fatalf("Forward after reconnect reused old DB PageSource: from=%+v catCalls=%d", s.Search.Album.From, catCalls.Load())
		}
	})
}

func testMVLookupNavigation(t *testing.T) {
	slow := Route{Kind: RouteMusicVideo, Storefront: "jp", ID: "910"}
	latest := Route{Kind: RouteMusicVideo, Storefront: "us", ID: "911"}
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	rt := testkit.Override(demo.New(time.Now).Transport(), map[string]http.HandlerFunc{
		"POST /api/v1/lookup": func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				URL string `json:"url"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var mv Route
			switch req.URL {
			case "https://music.apple.com/jp/music-video/910":
				mv = slow
				started <- struct{}{}
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			case "https://music.apple.com/us/music-video/911":
				mv = latest
			default:
				testkit.Fail(w, http.StatusNotFound, "catalog_not_found", "not found")
				return
			}
			testkit.Reply(w, http.StatusOK, client.Lookup{
				Input: req.URL, Type: "music-video", Storefront: mv.Storefront, ID: mv.ID, Title: "MV " + mv.ID,
			})
		},
	})
	a, th := threadAppOn(t, remoteSettings(), testkit.Client(t, demo.Address, rt), rt)
	s := a.Store
	th.Until(func() bool { return s.Loaded })
	startSlow := func() {
		t.Helper()
		if got := a.ApplyHistoryRoute(slow, true, "", Route{Kind: RouteLibrary}); got != RouteAsync || !a.RouteAsyncPending() {
			t.Fatalf("slow lookup = %v, pending=%v", got, a.RouteAsyncPending())
		}
		testkit.Await(t, started)
	}
	finishSlow := func() {
		release <- struct{}{}
		// Let LoadVideoPreview post its result, then run the UI callback.
		synctest.Wait()
		th.Drain()
	}

	startSlow()
	a.Go(ScreenLibrary)
	if a.RouteAsyncPending() {
		t.Fatal("lookup stayed pending after navigating to Library")
	}
	finishSlow()
	if r, ok := a.CurrentRoute(); !ok || r.Kind != RouteLibrary || a.Screen != ScreenLibrary || s.DetailID != "" {
		t.Errorf("late MV lookup hijacked Library: route=%+v screen=%v detail=%q", r, a.Screen, s.DetailID)
	}

	// A newer public lookup resolves first and owns the return destination.
	startSlow()
	back := Route{Kind: RouteQueue}
	if got := a.ApplyHistoryRoute(latest, true, "", back); got != RouteAsync {
		t.Fatalf("new lookup = %v, want RouteAsync", got)
	}
	th.Until(func() bool { return !a.RouteAsyncPending() })
	checkLatest := func() {
		t.Helper()
		r, ok := a.CurrentRoute()
		d := s.Detail()
		if !ok || r != latest || a.Screen != ScreenAlbum || a.RouteAsyncPending() || a.VideoReturnRoute() != back ||
			d == nil || !d.PreviewOnly || d.ResourceID != latest.ID || d.Storefront != latest.Storefront || d.PreviewAccount != "" {
			t.Fatalf("want %+v returning to Queue, got route=%+v screen=%v pending=%v back=%+v detail=%q",
				latest, r, a.Screen, a.RouteAsyncPending(), a.VideoReturnRoute(), s.DetailID)
		}
	}
	checkLatest()
	finishSlow()
	checkLatest()
	a.Back()
	if a.Screen != ScreenQueue {
		t.Fatalf("Back from latest MV landed on %v", a.Screen)
	}

	a.Go(ScreenHome)
	if got := a.ApplyRoute(Route{Kind: RouteMusicVideo, Storefront: "jp", ID: "missing-mv"}, true); got != RouteAsync {
		t.Fatalf("ApplyRoute(missing-mv) = %v, want RouteAsync", got)
	}
	th.Until(func() bool { return !a.RouteAsyncPending() })
	if a.Screen != ScreenHome || s.DetailID != "" {
		t.Fatalf("404 MV left broken state: screen=%v detail=%q", a.Screen, s.DetailID)
	}
}

func TestNavigationHistoryRejectsStaleArtistParent(t *testing.T) {
	t.Parallel()
	for _, parent := range []string{"video", "playlist", "switched-account", "deleted-job", "deleted-job-in-history"} {
		t.Run(parent, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			reset := make(chan struct{})
			// Queue pages and counts also read /downloads and can race the
			// first event stream. Only the reset changes the feed cursor.
			a, run := demoOver(t, map[string]http.HandlerFunc{
				"GET /api/v1/downloads": func(w http.ResponseWriter, _ *http.Request) {
					cursor := int64(10)
					select {
					case <-reset:
						cursor = 1
					default:
					}
					testkit.Reply(w, 200, client.DownloadList{EventCursor: cursor})
				},
				"GET /api/v1/downloads/events": func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Query().Get("cursor") == "10" {
						select {
						case <-reset:
							testkit.Fail(w, http.StatusGone, "cursor_reset", "reset")
						case <-r.Context().Done():
						}
						return
					}
					<-r.Context().Done()
				},
			})
			s := a.Store
			run(func() bool { return s.Loaded })
			s.Server.Accounts = []client.Account{{ID: "jp1", Region: "jp", Enabled: true, Default: true}, {ID: "jp2", Region: "jp", Enabled: true}}
			s.Library.AppleAccount = "jp2"
			a.Go(ScreenLibrary)
			switch parent {
			case "playlist":
				a.openApplePlaylist(domain.AppleLibraryItem{Kind: "playlists", ID: "p.private", CatalogID: "pl.u-public", VersionHash: "v7", URL: "https://music.apple.com/jp/playlist/pl.u-public"})
			case "deleted-job", "deleted-job-in-history":
				a.Go(ScreenQueue)
				s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{{ID: "run", Type: "music-video", ResourceKind: domain.ResourceMusicVideo, ResourceID: "910", Status: domain.JobCompleted}}})
				a.OpenJob("run")
			default:
				a.actOnVideo(client.SearchHit{Type: "music-video", ID: "910", URL: "https://music.apple.com/jp/music-video/910", Name: "Private"})
			}
			a.openArtistDirect(client.SearchHit{Type: "artist", ID: "123"}, "jp")
			a.BindRouteState("artist")
			r, _ := a.CurrentRoute()
			switch parent {
			case "deleted-job-in-history":
				a.Go(ScreenLibrary)
				s.ApplySnapshot(client.DownloadList{})
				visitHistory(a, "artist", r)
			case "deleted-job":
				s.ApplySnapshot(client.DownloadList{})
			case "switched-account":
				s.Library.AppleAccount = "jp1"
			default:
				epoch := s.DBEpoch()
				close(reset)
				run(func() bool { return s.DBEpoch() > epoch })
			}
			a.closeArtist(true)
			if a.Screen == ScreenAlbum || s.Detail() != nil || s.Search.Album.From != (store.PageSource{}) {
				t.Fatalf("Esc returned to a stale parent: screen=%v detail=%q source=%+v", a.Screen, s.DetailID, s.Search.Album.From)
			}
		})
	}
}

func TestNavigationHistoryVideoPublicHashAndLoadedJob(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"POST /api/v1/lookup": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, 200, client.Lookup{Type: "music-video", ID: "910", Storefront: "jp", Title: "Public"})
		},
	})
	s := a.Store
	run(func() bool { return s.Loaded })
	s.Server.Accounts = []client.Account{{ID: "jp2", Enabled: true, Region: "jp"}}
	s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{{ID: "run", ResourceKind: domain.ResourceMusicVideo, ResourceID: "900", Type: "music-video", Status: domain.JobQueued}}})
	a.Go(ScreenLibrary)
	s.Library.AppleAccount = "jp2"
	a.actOnVideo(client.SearchHit{Type: "music-video", ID: "910", URL: "https://music.apple.com/jp/music-video/910", Name: "Private"})
	a.BindRouteState("mv")
	r, _ := a.CurrentRoute()
	if got := a.ApplyRoute(Route{Kind: RouteQueueJob, ID: "run"}, true); got != RouteApplied || s.DetailID != "run" {
		t.Fatalf("cached job route = %v, detail = %q", got, s.DetailID)
	}
	if visitHistory(a, "mv", r) != RouteApplied || s.Detail() == nil || s.Detail().PreviewAccount != "jp2" || a.backTo() != ScreenLibrary {
		t.Fatal("opening the cached job overwrote the MV entry")
	}
	s.BeginVideoPreviewDownload("910")
	visitHistory(a, "lib", Route{Kind: RouteLibrary})
	visitHistory(a, "mv", r)
	s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{{ID: "new", ResourceKind: domain.ResourceMusicVideo, ResourceID: "910", Type: "music-video", Status: domain.JobQueued}}})
	a.SyncStore()
	if s.DetailID != "new" || s.Detail() == nil {
		t.Fatalf("snapshot failed to promote the restored preview: %q", s.DetailID)
	}
	a.Back()
	if got := a.ApplyRoute(r, true); got != RouteAsync {
		t.Fatalf("manual URL reused the private preview: %v", got)
	}
	run(func() bool { return !a.RouteAsyncPending() })
	if d := s.Detail(); d == nil || d.PreviewAccount != "" || d.Title != "Public" {
		t.Fatalf("public MV lookup returned %+v", d)
	}
}
