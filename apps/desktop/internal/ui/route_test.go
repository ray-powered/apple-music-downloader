package ui

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func TestParseAndFormatRouteHash(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		raw      string
		want     Route
		wantOK   bool
		wantHash string
	}{
		{"empty", "", Route{Kind: RouteHome}, true, "#/"},
		{"bare-hash", "#", Route{Kind: RouteHome}, true, "#/"},
		{"root", "#/", Route{Kind: RouteHome}, true, "#/"},
		{"home-query", "#/?q=YOASOBI+%E5%A4%9C%E3%81%AB%E9%A7%86%E3%81%91%E3%82%8B", Route{Kind: RouteHome, Query: "YOASOBI 夜に駆ける"}, true, "#/?q=YOASOBI+%E5%A4%9C%E3%81%AB%E9%A7%86%E3%81%91%E3%82%8B"},
		{"queue", "#/queue", Route{Kind: RouteQueue}, true, "#/queue"},
		{"queue-job", "#/queue/job_abc123", Route{Kind: RouteQueueJob, ID: "job_abc123"}, true, "#/queue/job_abc123"},
		{"library", "#/library", Route{Kind: RouteLibrary}, true, "#/library"},
		{"recognize", "#/recognize", Route{Kind: RouteRecognize}, true, "#/recognize"},
		{"settings", "#/settings", Route{Kind: RouteSettings}, true, "#/settings"},
		{"settings-status-alias", "#/settings/status", Route{Kind: RouteSettings}, true, "#/settings"},
		{"settings-section", "#/settings/quality", Route{Kind: RouteSettings, Section: "quality"}, true, "#/settings/quality"},
		{"settings-unknown-section", "#/settings/does-not-exist", Route{Kind: RouteSettings}, true, "#/settings"},
		{"album-sf", "#/album/jp/1547281498", Route{Kind: RouteAlbum, Storefront: "jp", ID: "1547281498"}, true, "#/album/jp/1547281498"},
		{"album-no-sf", "#/album/1547281498", Route{Kind: RouteAlbum, ID: "1547281498"}, true, "#/album/1547281498"},
		{"playlist-sf", "#/playlist/us/pl.u-abc123", Route{Kind: RoutePlaylist, Storefront: "us", ID: "pl.u-abc123"}, true, "#/playlist/us/pl.u-abc123"},
		{"artist-sf", "#/artist/jp/1490256993", Route{Kind: RouteArtist, Storefront: "jp", ID: "1490256993"}, true, "#/artist/jp/1490256993"},
		{"artist-shelf", "#/artist/jp/1490256993?include=singles", Route{Kind: RouteArtist, Storefront: "jp", ID: "1490256993", Include: "singles"}, true, "#/artist/jp/1490256993?include=singles"},
		{"artist-default-include-elided", "#/artist/jp/1490256993?include=all", Route{Kind: RouteArtist, Storefront: "jp", ID: "1490256993"}, true, "#/artist/jp/1490256993"},
		{"artist-multi-shelf-normalized", "#/artist/us/123?include=albums,singles", Route{Kind: RouteArtist, Storefront: "us", ID: "123"}, true, "#/artist/us/123"},
		{"artist-raw-normalized", "#/artist/us/123?include=raw", Route{Kind: RouteArtist, Storefront: "us", ID: "123"}, true, "#/artist/us/123"},
		{"music-video-sf", "#/music-video/jp/1558533900", Route{Kind: RouteMusicVideo, Storefront: "jp", ID: "1558533900"}, true, "#/music-video/jp/1558533900"},
		{"music-video-no-sf", "#/music-video/1558533900", Route{Kind: RouteMusicVideo, ID: "1558533900"}, true, "#/music-video/1558533900"},
		{"music-video-invalid", "#/music-video/bad-sf/1558533900", Route{Kind: RouteHome}, true, "#/"},
		{"legacy-mv-preview-escaped", "#/queue/preview%3Amusic-video%3A1558533900", Route{Kind: RouteMusicVideo, ID: "1558533900"}, true, "#/music-video/1558533900"},
		{"legacy-mv-preview-raw", "#/queue/preview:music-video:1558533900", Route{Kind: RouteMusicVideo, ID: "1558533900"}, true, "#/music-video/1558533900"},
		{"legacy-mv-preview-empty", "#/queue/preview%3Amusic-video%3A", Route{Kind: RouteHome}, true, "#/"},
		{"unknown-fallback", "#/not-a-route/123", Route{Kind: RouteHome}, true, "#/"},
		{"deep-link-ignored-dash", "#wrapper-connect?server=https://hm.amdl.dev&ticket=t1", Route{}, false, ""},
		{"deep-link-ignored-slash", "#wrapper/connect?server=https://hm.amdl.dev&ticket=t1", Route{}, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseRouteHash(tc.raw)
			if ok != tc.wantOK {
				t.Fatalf("ParseRouteHash(%q) ok = %v, want %v", tc.raw, ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if got != tc.want {
				t.Fatalf("ParseRouteHash(%q) = %+v, want %+v", tc.raw, got, tc.want)
			}
			if hash := got.Hash(); hash != tc.wantHash {
				t.Fatalf("Route.Hash() = %q, want %q", hash, tc.wantHash)
			}
			// Canonical hash must round-trip cleanly.
			round, rok := ParseRouteHash(tc.wantHash)
			if !rok || round != got {
				t.Fatalf("round-trip ParseRouteHash(%q) = (%+v, %v), want (%+v, true)", tc.wantHash, round, rok, got)
			}
		})
	}
}

func TestShouldReplaceRoute(t *testing.T) {
	t.Parallel()
	if !ShouldReplaceRoute(Route{Kind: RouteHome}, Route{Kind: RouteHome, Query: "ado"}) {
		t.Fatal("search query update on Home should replaceState")
	}
	if !ShouldReplaceRoute(Route{Kind: RouteSettings}, Route{Kind: RouteSettings, Section: "files"}) {
		t.Fatal("settings section change should replaceState")
	}
	if !ShouldReplaceRoute(Route{Kind: RouteArtist, Storefront: "jp", ID: "1"}, Route{Kind: RouteArtist, Storefront: "jp", ID: "1", Include: "singles"}) {
		t.Fatal("same artist shelf change should replaceState")
	}
	if !ShouldReplaceRoute(Route{Kind: RouteAlbum, ID: "10"}, Route{Kind: RouteAlbum, Storefront: "jp", ID: "10"}) {
		t.Fatal("same album storefront fill-in should replaceState")
	}
	if !ShouldReplaceRoute(Route{Kind: RouteMusicVideo, ID: "900"}, Route{Kind: RouteMusicVideo, Storefront: "jp", ID: "900"}) {
		t.Fatal("same music video storefront fill-in should replaceState")
	}
	if ShouldReplaceRoute(Route{Kind: RouteMusicVideo, Storefront: "jp", ID: "900"}, Route{Kind: RouteMusicVideo, Storefront: "jp", ID: "901"}) {
		t.Fatal("different music video IDs should pushState")
	}
	if ShouldReplaceRoute(Route{Kind: RouteHome}, Route{Kind: RouteQueue}) {
		t.Fatal("Home -> Queue should pushState")
	}
	if ShouldReplaceRoute(Route{Kind: RouteAlbum, Storefront: "jp", ID: "10"}, Route{Kind: RouteAlbum, Storefront: "jp", ID: "20"}) {
		t.Fatal("different album IDs should pushState")
	}
	if ShouldReplaceRoute(Route{Kind: RouteQueue}, Route{Kind: RouteQueueJob, ID: "j1"}) {
		t.Fatal("Queue -> QueueJob should pushState")
	}
}

func TestApplyRouteColdStartFetchesDataAfterConnect(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// job_cold_42 is older than the first page. A complete empty snapshot
	// would instead tell the store to discard its in-flight detail as deleted.
	page := make([]domain.Job, client.SnapshotLimit)
	for i := range page {
		page[i] = domain.Job{ID: "recent_" + strconv.Itoa(i), Status: domain.JobCompleted}
	}
	releaseSnapshot, releaseDetail := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/downloads":
			select {
			case <-releaseSnapshot:
			case <-r.Context().Done():
				return
			}
			total := len(page) + 1
			testkit.Reply(w, http.StatusOK, client.DownloadList{
				Downloads: page, Total: total, Limit: len(page), EventCursor: 10,
				StatusCounts: domain.JobStatusCounts{Total: total, Completed: total},
			})
		case "/api/v1/downloads/events":
			<-r.Context().Done()
		case "/api/v1/downloads/job_cold_42":
			select {
			case <-releaseDetail:
			case <-r.Context().Done():
				return
			}
			testkit.Reply(w, http.StatusOK, client.DownloadDetail{
				EventCursor: 10,
				Job: domain.Job{
					ID:     "job_cold_42",
					Type:   "song",
					Status: domain.JobCompleted,
					Title:  "Idol",
					Input:  "https://music.apple.com/jp/song/1680896261",
				},
			})
		case "/api/v1/albums/1547281498":
			testkit.Reply(w, http.StatusOK, client.Album{
				ID:         "1547281498",
				Title:      "THE BOOK",
				ArtistName: "YOASOBI",
				Storefront: "jp",
				Tracks:     []client.AlbumTrack{{ID: "t1", TrackNumber: 1, DiscNumber: 1, Name: "Epilogue"}},
			})
		case "/api/v1/artists/1490256993/albums":
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
				Storefront:   "jp",
				Include:      r.URL.Query().Get("include"),
				PrimaryTotal: 2,
				Artist:       client.SearchHit{Type: "artist", ID: "1490256993", Name: "YOASOBI"},
				Sections: []client.ArtistSection{
					{ID: domain.ArtistIncludeAlbums, Label: "Albums", Count: 1},
					{ID: domain.ArtistIncludeSingles, Label: "Singles & EPs", Count: 1},
				},
				Albums: client.HitGroup{
					Items: []client.SearchHit{{Type: "album", ID: "1547281498", Name: "THE BOOK"}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	th := testkit.NewThread(t)
	s := store.New(th.Post, nil)
	defer s.Close()
	a := &App{
		Store:        s,
		Art:          artwork.New(th.Post),
		Settings:     remoteSettings(),
		Act:          &fakeActions{},
		Theme:        "dark",
		FlatBackdrop: true,
	}

	// Before Connect, album/artist/job routes defer cleanly.
	if got := a.ApplyRoute(Route{Kind: RouteAlbum, Storefront: "jp", ID: "1547281498"}, true); got != RoutePending {
		t.Fatalf("disconnected album ApplyRoute = %v, want RoutePending", got)
	}
	if got := a.ApplyRoute(Route{Kind: RouteQueueJob, ID: "job_cold_42"}, true); got != RoutePending {
		t.Fatalf("disconnected job ApplyRoute = %v, want RoutePending", got)
	}
	// Static screen route works even before Connect.
	if got := a.ApplyRoute(Route{Kind: RouteSettings, Section: "quality"}, true); got != RouteApplied {
		t.Fatalf("settings ApplyRoute = %v, want RouteApplied", got)
	}
	if cur, ok := a.CurrentRoute(); !ok || cur != (Route{Kind: RouteSettings, Section: "quality"}) {
		t.Fatalf("CurrentRoute after settings = (%+v, %v)", cur, ok)
	}

	// Setup blocks navigation until dismissed.
	a.OpenFirstSetup()
	if got := a.ApplyRoute(Route{Kind: RouteQueue}, true); got != RoutePending {
		t.Fatalf("setup-blocked ApplyRoute = %v, want RoutePending", got)
	}
	if _, ok := a.CurrentRoute(); ok {
		t.Fatal("CurrentRoute should return ok=false while ScreenSetup is active")
	}
	a.finishFirstSetup()

	// Connect client and restore album, artist, and job detail routes.
	cl, err := client.New(srv.URL)
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	s.Connect(cl)

	if got := a.ApplyRoute(Route{Kind: RouteAlbum, Storefront: "jp", ID: "1547281498"}, true); got != RouteApplied {
		t.Fatalf("connected album ApplyRoute = %v, want RouteApplied", got)
	}
	th.Until(func() bool {
		return s.Search.Album.Status == store.SearchReady && s.Search.Album.Album.Title == "THE BOOK"
	})
	if cur, ok := a.CurrentRoute(); !ok || cur != (Route{Kind: RouteAlbum, Storefront: "jp", ID: "1547281498"}) {
		t.Fatalf("CurrentRoute on album = (%+v, %v)", cur, ok)
	}

	if got := a.ApplyRoute(Route{Kind: RouteArtist, Storefront: "jp", ID: "1490256993", Include: "singles"}, true); got != RouteApplied {
		t.Fatalf("connected artist ApplyRoute = %v, want RouteApplied", got)
	}
	th.Until(func() bool {
		return s.Search.Artist.Status == store.SearchReady && s.Search.Artist.Artist.Name == "YOASOBI"
	})
	if cur, ok := a.CurrentRoute(); !ok || cur != (Route{Kind: RouteArtist, Storefront: "jp", ID: "1490256993", Include: "singles"}) {
		t.Fatalf("CurrentRoute on artist = (%+v, %v)", cur, ok)
	}

	// Deliver the first snapshot between starting and resolving the route.
	if got := a.ApplyRoute(Route{Kind: RouteQueueJob, ID: "job_cold_42"}, true); got != RouteAsync {
		t.Fatalf("cold job ApplyRoute = %v, want RouteAsync", got)
	}
	close(releaseSnapshot)
	th.Until(func() bool { return s.Loaded })
	if !a.RouteAsyncPending() || s.Job("job_cold_42") != nil {
		t.Fatal("first page unexpectedly resolved the out-of-window route")
	}
	close(releaseDetail)
	th.Until(func() bool { return !a.RouteAsyncPending() })
	if a.Screen != ScreenAlbum || s.DetailID != "job_cold_42" || s.Detail() == nil || s.Detail().Title != "Idol" {
		t.Fatalf("cold job route settled on screen %v with detail %q, want job_cold_42 (Idol)", a.Screen, s.DetailID)
	}
	if cur, ok := a.CurrentRoute(); !ok || cur != (Route{Kind: RouteQueueJob, ID: "job_cold_42"}) {
		t.Fatalf("CurrentRoute on job = (%+v, %v)", cur, ok)
	}
}

func TestApplyRouteHonorsSetupBlocksNavigation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	s := mode.DefaultSettings()
	a, _ := newTestApp(s)
	a.OpenSetup("")
	if got := a.ApplyRoute(Route{Kind: RouteQueue}, true); got != RoutePending {
		t.Fatalf("ApplyRoute during first-run setup = %v, want RoutePending", got)
	}
	if a.Screen != ScreenSetup {
		t.Fatalf("screen escaped setup: %v", a.Screen)
	}
}

func TestApplyRouteAsyncJobCancelledBySubsequentNavigation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	jobReqStarted := make(chan struct{}, 1)
	releaseJob := make(chan struct{})
	var closeRelease sync.Once
	t.Cleanup(func() { closeRelease.Do(func() { close(releaseJob) }) })

	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/downloads/job_late": func(w http.ResponseWriter, r *http.Request) {
			select {
			case jobReqStarted <- struct{}{}:
			default:
			}
			<-releaseJob
			testkit.Reply(w, http.StatusOK, client.DownloadDetail{
				Job: domain.Job{
					ID:     "job_late",
					Type:   "song",
					Status: domain.JobCompleted,
					Title:  "Late Song",
					Input:  "https://music.apple.com/us/song/999",
				},
			})
		},
	})
	run(func() bool { return a.Store.Loaded })

	// Open #/queue/job_late asynchronously while its GET is blocked.
	if got := a.ApplyRoute(Route{Kind: RouteQueueJob, ID: "job_late"}, true); got != RouteAsync {
		t.Fatalf("ApplyRoute(job_late) = %v, want RouteAsync", got)
	}
	if !a.RouteAsyncPending() {
		t.Fatal("RouteAsyncPending() = false while job_late is in flight")
	}
	testkit.Await(t, jobReqStarted)

	// User navigates to Library before job_late responds.
	a.Go(ScreenLibrary)
	if a.Screen != ScreenLibrary {
		t.Fatalf("screen = %v, want ScreenLibrary", a.Screen)
	}
	if a.RouteAsyncPending() {
		t.Fatal("RouteAsyncPending() stayed true after navigating to Library")
	}

	// Release the delayed GET response: it must NOT override Library.
	closeRelease.Do(func() { close(releaseJob) })
	run(func() bool { return a.Store.Job("job_late") != nil })
	if a.Screen != ScreenLibrary || a.Store.DetailID != "" {
		t.Fatalf("late job response hijacked navigation: screen=%v detail=%q", a.Screen, a.Store.DetailID)
	}
}

func TestBrowserBackToSavedHomeAlbumRestoresHomeReturnStack(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	const albumID = "1234"
	albumHit := client.SearchHit{
		Type: "album", ID: albumID, Name: "Saved Album",
		URL: "https://music.apple.com/jp/album/saved-album/" + albumID,
	}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/albums/" + albumID: func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.Album{
				ID: albumID, Title: "Saved Album", ArtistName: "Ado", Storefront: "jp",
				Tracks: []client.AlbumTrack{{ID: "t1", TrackNumber: 1, DiscNumber: 1, Name: "Track 1"}},
			})
		},
	})
	run(func() bool { return a.Store.Loaded })

	// 1. Home -> Album -> Queue (saves Home album + stack into savedHomeView).
	a.Go(ScreenHome)
	a.OpenAlbum(albumHit)
	run(func() bool {
		return a.Store.Search.Album.ID == albumID && a.Store.Search.Album.Status == store.SearchReady
	})
	a.BindRouteState("album")
	a.Go(ScreenQueue)
	if a.Screen != ScreenQueue || a.savedHomeView == nil {
		t.Fatalf("after Queue switch: screen=%v savedHomeView=%v", a.Screen, a.savedHomeView)
	}

	// 2. Browser Back restores the album: must consume savedHomeView and keep
	// Home (NOT Queue) on the return stack.
	if got := visitHistory(a, "album", Route{Kind: RouteAlbum, Storefront: "jp", ID: albumID}); got != RouteApplied {
		t.Fatalf("browser Back ApplyRoute = %v, want RouteApplied", got)
	}
	if a.Screen != ScreenAlbum || a.savedHomeView != nil {
		t.Fatalf("browser Back did not consume savedHomeView: screen=%v savedHomeView=%v", a.Screen, a.savedHomeView)
	}
	if a.backTo() != ScreenHome {
		t.Fatalf("backTo after browser Back = %v, want ScreenHome (not Queue)", a.backTo())
	}

	// 3. In-app Back lands on Home (not Queue), and Queue -> Home does not
	// resurrect the exited album.
	a.Back()
	if a.Screen != ScreenHome {
		t.Fatalf("in-app Back landed on %v, want ScreenHome", a.Screen)
	}
	a.Go(ScreenQueue)
	a.Go(ScreenHome)
	if a.Screen != ScreenHome {
		t.Fatalf("Queue -> Home resurrected closed album: screen=%v", a.Screen)
	}
}

func TestApplyRouteSameIDDifferentStorefrontDoesNotRestoreWrongRegion(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	const albumID = "1234"
	var requestedUS atomic.Bool
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/albums/" + albumID: func(w http.ResponseWriter, r *http.Request) {
			sf := strings.ToLower(r.URL.Query().Get("storefront"))
			title := "JP Edition"
			if sf == "us" {
				requestedUS.Store(true)
				title = "US Edition"
			}
			testkit.Reply(w, http.StatusOK, client.Album{
				ID: albumID, Title: title, ArtistName: "Cross Region", Storefront: sf,
				Tracks: []client.AlbumTrack{{ID: "t1", TrackNumber: 1, DiscNumber: 1, Name: "Track 1"}},
			})
		},
		"GET /api/v1/artists/777/albums": func(w http.ResponseWriter, r *http.Request) {
			sf := strings.ToLower(r.URL.Query().Get("storefront"))
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
				Storefront: sf,
				Include:    domain.ArtistIncludeAll,
				Artist:     client.SearchHit{Type: "artist", ID: "777", Name: "Cross Region"},
				Sections:   []client.ArtistSection{{ID: domain.ArtistIncludeAlbums, Label: "Albums", Count: 1}},
				Albums:     client.HitGroup{Items: []client.SearchHit{{Type: "album", ID: albumID, Name: "JP Edition"}}},
			})
		},
	})
	run(func() bool { return a.Store.Loaded })

	// Open jp/1234 -> Artist 777 -> browser route to us/1234.
	a.Go(ScreenHome)
	a.OpenAlbum(client.SearchHit{
		Type: "album", ID: albumID, Name: "JP Edition",
		URL: "https://music.apple.com/jp/album/jp-edition/" + albumID,
	})
	run(func() bool {
		return a.Store.Search.Album.Status == store.SearchReady && a.Store.Search.Album.Storefront == "jp"
	})
	a.openArtistDirect(client.SearchHit{Type: "artist", ID: "777", Name: "Cross Region"}, "jp")
	run(func() bool {
		return a.Store.Search.Artist.ID == "777" && a.Store.Search.Artist.Status == store.SearchReady
	})

	if got := a.ApplyRoute(Route{Kind: RouteAlbum, Storefront: "us", ID: albumID}, true); got != RouteApplied {
		t.Fatalf("ApplyRoute(us/1234) = %v, want RouteApplied", got)
	}
	run(func() bool {
		return a.Store.Search.Album.Status == store.SearchReady && a.Store.Search.Album.Album.Title == "US Edition"
	})
	if !requestedUS.Load() {
		t.Fatal("ApplyRoute(us/1234) reused jp/1234 instead of fetching us/1234")
	}
	if cur, ok := a.CurrentRoute(); !ok || cur != (Route{Kind: RouteAlbum, Storefront: "us", ID: albumID}) {
		t.Fatalf("CurrentRoute = (%+v, %v), want us/1234", cur, ok)
	}
}

func TestArtistRouteNormalizesMultiShelfIncludeForBackend(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var seenIncludes []string
	var mu sync.Mutex
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/artists/123/albums": func(w http.ResponseWriter, r *http.Request) {
			inc := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("include")))
			mu.Lock()
			seenIncludes = append(seenIncludes, inc)
			mu.Unlock()
			if !domain.ValidArtistBrowseInclude(inc) {
				testkit.Fail(w, http.StatusBadRequest, "invalid_request", "invalid artist include")
				return
			}
			if inc == "" {
				inc = domain.ArtistIncludeAll
			}
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
				Storefront: "us",
				Include:    inc,
				Artist:     client.SearchHit{Type: "artist", ID: "123", Name: "Strict Artist"},
				Sections:   []client.ArtistSection{{ID: domain.ArtistIncludeAlbums, Label: "Albums", Count: 1}},
				Albums:     client.HitGroup{Items: []client.SearchHit{{Type: "album", ID: "a1", Name: "Album 1"}}},
			})
		},
	})
	run(func() bool { return a.Store.Loaded })

	parsed, ok := ParseRouteHash("#/artist/us/123?include=albums,singles")
	if !ok || parsed.Include != "" || parsed.Hash() != "#/artist/us/123" {
		t.Fatalf("ParseRouteHash multi-shelf = (%+v, %v, hash=%q), want normalized default include", parsed, ok, parsed.Hash())
	}

	// Even if a caller passes a multi-shelf Include directly to ApplyRoute,
	// it must normalize to default "all" rather than triggering HTTP 400.
	if got := a.ApplyRoute(Route{Kind: RouteArtist, Storefront: "us", ID: "123", Include: "albums,singles"}, true); got != RouteApplied {
		t.Fatalf("ApplyRoute = %v, want RouteApplied", got)
	}
	run(func() bool {
		return a.Store.Search.Artist.ID == "123" && a.Store.Search.Artist.Status == store.SearchReady
	})
	mu.Lock()
	defer mu.Unlock()
	for _, inc := range seenIncludes {
		if strings.Contains(inc, ",") {
			t.Fatalf("artist route sent comma-separated include %q to GET /artists/{id}/albums", inc)
		}
	}
}

func TestApplyRouteAsyncJobCancelledBySettingsWarmAndClearField(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("settings-first-entry-warm", func(t *testing.T) {
		jobStarted := make(chan struct{}, 1)
		releaseJob := make(chan struct{})
		var closeRelease sync.Once
		t.Cleanup(func() { closeRelease.Do(func() { close(releaseJob) }) })

		a, run := demoOver(t, map[string]http.HandlerFunc{
			"GET /api/v1/downloads/job_late": func(w http.ResponseWriter, r *http.Request) {
				select {
				case jobStarted <- struct{}{}:
				default:
				}
				<-releaseJob
				testkit.Reply(w, http.StatusOK, client.DownloadDetail{
					Job: domain.Job{ID: "job_late", Type: "song", Status: domain.JobCompleted, Title: "Late Song"},
				})
			},
		})
		run(func() bool { return a.Store.Loaded })
		// Mount view so a.sig.ctx != nil and ensure Server/Config are cold so
		// GoSettings enters the beginSettingsWarm() fast path.
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()
		tt.Frame()
		a.Store.Server.Read = time.Time{}
		a.Store.Config.Values = nil
		a.Store.Config.Err = ""

		if got := a.ApplyRoute(Route{Kind: RouteQueueJob, ID: "job_late"}, true); got != RouteAsync {
			t.Fatalf("ApplyRoute(job_late) = %v, want RouteAsync", got)
		}
		testkit.Await(t, jobStarted)

		// Click Settings -> Connection (triggers first-entry settings warm).
		a.GoSettings("connection")
		if a.RouteAsyncPending() {
			t.Fatal("RouteAsyncPending() stayed true after entering Settings warm")
		}

		// Release delayed job_late response: must NOT hijack Settings.
		closeRelease.Do(func() { close(releaseJob) })
		run(func() bool { return a.Store.Job("job_late") != nil })
		tt.Frame()
		if a.Screen == ScreenAlbum || a.Store.DetailID != "" {
			t.Fatalf("late job hijacked Settings warm: screen=%v detail=%q warming=%v", a.Screen, a.Store.DetailID, a.set.Warming)
		}
	})

	t.Run("clear-search-field", func(t *testing.T) {
		jobStarted := make(chan struct{}, 1)
		releaseJob := make(chan struct{})
		var closeRelease sync.Once
		t.Cleanup(func() { closeRelease.Do(func() { close(releaseJob) }) })

		a, run := demoOver(t, map[string]http.HandlerFunc{
			"GET /api/v1/downloads/job_late": func(w http.ResponseWriter, r *http.Request) {
				select {
				case jobStarted <- struct{}{}:
				default:
				}
				<-releaseJob
				testkit.Reply(w, http.StatusOK, client.DownloadDetail{
					Job: domain.Job{ID: "job_late", Type: "song", Status: domain.JobCompleted, Title: "Late Song"},
				})
			},
		})
		run(func() bool { return a.Store.Loaded })
		a.Go(ScreenHome)
		a.Store.SetOmniText("utada")
		a.Store.SearchNow("utada")
		run(func() bool { return a.Store.Search.Term == "utada" })

		if got := a.ApplyRoute(Route{Kind: RouteQueueJob, ID: "job_late"}, true); got != RouteAsync {
			t.Fatalf("ApplyRoute(job_late) = %v, want RouteAsync", got)
		}
		testkit.Await(t, jobStarted)

		// Clear search field while job_late GET is blocked.
		a.clearField()
		if a.RouteAsyncPending() {
			t.Fatal("RouteAsyncPending() stayed true after clearField()")
		}

		closeRelease.Do(func() { close(releaseJob) })
		run(func() bool { return a.Store.Job("job_late") != nil })
		if a.Screen != ScreenHome || a.Store.DetailID != "" {
			t.Fatalf("late job hijacked Home after clearField: screen=%v detail=%q", a.Screen, a.Store.DetailID)
		}
	})
}

func TestBrowserBackPrefersActiveQueueStackOverSavedHomeView(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	album123 := client.SearchHit{Type: "album", ID: "123", Name: "Home Album 123", URL: "https://music.apple.com/jp/album/home-123/123"}
	album456 := client.SearchHit{Type: "album", ID: "456", Name: "Queue Album 456", URL: "https://music.apple.com/jp/album/queue-456/456"}
	artist99 := client.SearchHit{Type: "artist", ID: "99", Name: "Shared Artist 99", URL: "https://music.apple.com/jp/artist/shared-99/99"}

	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/albums/123": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.Album{ID: "123", Title: "Home Album 123", ArtistName: "Shared Artist 99", Storefront: "jp"})
		},
		"GET /api/v1/albums/456": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.Album{ID: "456", Title: "Queue Album 456", ArtistName: "Shared Artist 99", Storefront: "jp"})
		},
		"GET /api/v1/artists/99/albums": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
				Storefront: "jp", Include: domain.ArtistIncludeAll,
				Artist:   artist99,
				Sections: []client.ArtistSection{{ID: domain.ArtistIncludeAlbums, Label: "Albums", Count: 2}},
				Albums:   client.HitGroup{Items: []client.SearchHit{album123, album456}},
			})
		},
	})
	run(func() bool { return a.Store.Loaded })

	// 1. Home -> Album 123 -> Artist 99 -> Queue (savedHomeView holds Artist 99 over [Home, Album 123]).
	a.Go(ScreenHome)
	a.OpenAlbum(album123)
	run(func() bool {
		return a.Store.Search.Album.ID == "123" && a.Store.Search.Album.Status == store.SearchReady
	})
	a.openArtistDirect(artist99, "jp")
	run(func() bool {
		return a.Store.Search.Artist.ID == "99" && a.Store.Search.Artist.Status == store.SearchReady
	})
	a.Go(ScreenQueue)
	if a.savedHomeView == nil {
		t.Fatal("expected savedHomeView to preserve Home -> Album 123 -> Artist 99")
	}

	// 2. From Queue -> open same Artist 99 (same storefront) -> open Album 456.
	a.openArtistDirect(artist99, "jp")
	run(func() bool {
		return a.Store.Search.Artist.ID == "99" && a.Store.Search.Artist.Status == store.SearchReady
	})
	a.BindRouteState("queue-artist")
	a.OpenAlbum(album456)
	run(func() bool {
		return a.Store.Search.Album.ID == "456" && a.Store.Search.Album.Status == store.SearchReady
	})

	// 3. Browser Back to Artist 99 must pop the active Queue stack, NOT hijack savedHomeView.
	if got := visitHistory(a, "queue-artist", Route{Kind: RouteArtist, Storefront: "jp", ID: "99"}); got != RouteApplied {
		t.Fatalf("browser Back to Artist 99 = %v, want RouteApplied", got)
	}
	if a.Screen != ScreenHome || a.Store.Search.Artist.ID != "99" {
		t.Fatalf("after browser Back: screen=%v artist=%q", a.Screen, a.Store.Search.Artist.ID)
	}
	if a.savedHomeView == nil {
		t.Fatal("browser Back on active Queue stack wrongly consumed savedHomeView")
	}
	if bc := a.artistBackCopy(); bc.text != "Queue" {
		t.Fatalf("artist Back label = %q, want Queue (not old Home Album 123)", bc.text)
	}

	// 4. In-app Back must land on Queue (NOT old Home Album 123).
	a.closeArtist(false)
	if a.Screen != ScreenQueue {
		t.Fatalf("in-app Back landed on %v, want ScreenQueue", a.Screen)
	}
}
