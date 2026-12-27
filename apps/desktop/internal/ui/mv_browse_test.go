package ui

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/demo"
	"amdl/internal/domain"
)

func videoBounds(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("missing %q in %q", label, tt.Texts())
	}
	return r
}

func checkVideoPoster(t *testing.T, art, timecode, action ui.Rect) {
	t.Helper()
	if math.Abs(float64(art.H-art.W*9/16)) > 1 ||
		timecode.X < art.X+art.W/2 || timecode.X+timecode.W > art.X+art.W ||
		timecode.Y < art.Y+art.H/2 || timecode.Y+timecode.H > art.Y+art.H ||
		action.Y < art.Y+art.H || action.X+action.W > art.X+art.W+1 {
		t.Fatalf("want 16:9 art, time in the lower right and action below: art=%+v time=%+v action=%+v", art, timecode, action)
	}
}

func TestVideoSearchGridGeometryPagingAndKeyboard(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	s := a.Store
	s.SetOmniText("clip")
	s.WantSearch("clip")
	g := &client.HitGroup{NextOffset: 7}
	for i := range 7 {
		g.Items = append(g.Items, client.SearchHit{
			Type: "music-video", ID: fmt.Sprint(100 + i), Name: fmt.Sprintf("Clip %d", i),
			URL:        fmt.Sprintf("https://music.apple.com/jp/music-video/clip/%d", 100+i),
			ArtistName: "Artist", ReleaseDate: "2021-01-01", DurationMS: 198000 + i*1000,
		})
	}
	g.Items[3].Resource = &domain.ResourceMark{Kind: domain.ResourceMusicVideo, ID: "103", State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1, File: &domain.VideoFileSpec{QualityLabel: "1080p"}}
	s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{{
		ID: "finished", Type: "music-video", Status: domain.JobCompleted, ResourceKind: domain.ResourceMusicVideo, ResourceID: "103",
	}}})
	s.Search.Result = &client.SearchResult{Term: "clip", MusicVideos: g}
	s.Search.Status = store.SearchReady
	s.FocusGroup("music-videos")
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	a.FocusField()
	tt.Frame()
	first := videoBounds(t, tt, "Clip 0")
	second := videoBounds(t, tt, "Clip 1")
	next := videoBounds(t, tt, "Clip 3")
	if first.Y != second.Y || next.X != first.X || next.Y <= first.Y+first.H || len(s.Search.ShownHits()) != 6 || tt.HasText("Clip 6") {
		t.Fatalf("incorrect 3-column paging: first=%v second=%v next=%v shown=%d", first, second, next, len(s.Search.ShownHits()))
	}
	checkVideoPoster(t, first, videoBounds(t, tt, "3:18"), videoBounds(t, tt, a.tileActionLabel(tileLabelDownload, "Clip 0")))
	checkVideoPoster(t, next, videoBounds(t, tt, "3:21"), videoBounds(t, tt, locales.TileInLibraryOpenLabel()))
	if !tt.HasText("Artist · 1080p") || !tt.HasText("Artist · 2021") {
		t.Fatalf("expected saved file and catalog bylines: %q", tt.Texts())
	}
	for range 2 {
		tt.Key(0, ui.KeyDown)
		tt.Frame()
	}
	if a.searchSel != "music-video:103" {
		t.Fatalf("down selected %q", a.searchSel)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.Screen != ScreenAlbum || s.DetailID != "finished" || a.asking != nil {
		t.Fatalf("return on saved video: screen=%v detail=%q asking=%v", a.Screen, s.DetailID, a.asking)
	}
}

func TestVideoLinkPreviewAndHistoricalNavigation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	s := a.Store
	const url = "https://music.apple.com/jp/music-video/clip/123"
	s.SetOmniText(url)
	l := s.Omni.Links[0]
	l.State = store.LinkReady
	l.Lookup = client.Lookup{Type: "music-video", ID: "123", Title: "A clip", ArtistName: "Artist", DurationMS: 198000,
		Resource: &domain.ResourceMark{Kind: domain.ResourceMusicVideo, ID: "123", State: domain.RecordComplete, TracksWanted: 1, TracksDone: 1, File: &domain.VideoFileSpec{LastJobID: "saved", QualityLabel: "720p"}}}
	s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{{
		ID: "saved", Type: "music-video", Status: domain.JobCompleted, ResourceKind: domain.ResourceMusicVideo, ResourceID: "123",
	}}})
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	art := videoBounds(t, tt, locales.AlbumArtworkLabel())
	_ = videoBounds(t, tt, locales.LinkOpen(l.Lookup.Title))
	duration := videoBounds(t, tt, "3:18")
	if !strings.Contains(strings.Join(tt.Texts(), "|"), "720p") {
		t.Fatalf("preview ignored lookup file: %q", tt.Texts())
	}
	if art.W != 96 || art.H != 54 || duration.X < art.X || duration.Y < art.Y || duration.X+duration.W > art.X+art.W || duration.Y+duration.H > art.Y+art.H {
		t.Fatalf("preview=%v duration=%v", art, duration)
	}
	if err := tt.Click(locales.LinkOpenInLibrary(l.Lookup.Title)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.DetailID != "saved" || a.asking != nil {
		t.Fatalf("saved link failed to open job: %q", s.DetailID)
	}
	videoBounds(t, tt, "720p")
}

func TestVideoActiveMarkDoesNotOpenPreviousFailure(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	next := domain.Job{ID: "new", Type: "music-video", ResourceKind: domain.ResourceMusicVideo, ResourceID: "333", Status: domain.JobRunning}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/downloads/new": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, client.DownloadDetail{Job: next})
		},
		// The demo has no such job. Its 404 would remove the active run
		// before the UI thread can observe the navigation.
		"GET /api/v1/downloads/new/events": func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		},
	})
	run(func() bool { return a.Store.Loaded })
	old := next
	old.ID, old.Status = "old", domain.JobFailed
	a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{old}})
	a.actOnVideo(client.SearchHit{Type: "music-video", ID: "333", Resource: &domain.ResourceMark{
		Kind: domain.ResourceMusicVideo, ID: "333", ActiveJobID: next.ID,
	}})
	if a.Store.DetailID == old.ID {
		t.Fatal("active resource opened a cached failed attempt")
	}
	run(func() bool { return a.Store.DetailID == next.ID })
}

func TestAppleLibraryMusicVideosKeepsSyncBarAndWideTiles(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/apple-library/music-videos": func(w http.ResponseWriter, _ *http.Request) {
			items := make([]domain.AppleLibraryItem, 6)
			for i := range items {
				items[i] = domain.AppleLibraryItem{
					Kind:       "music-videos",
					ID:         fmt.Sprintf("v.%d", i),
					CatalogID:  fmt.Sprint(123 + i),
					URL:        fmt.Sprintf("https://music.apple.com/jp/music-video/clip/%d", 123+i),
					Name:       fmt.Sprintf("Clip %d", i),
					ArtistName: "Artist",
					DurationMS: 198000 + i*1000,
				}
			}
			testkit.Reply(w, http.StatusOK, client.AppleLibraryPage{Kind: "music-videos", Items: items, Total: len(items)})
		},
	})
	run(func() bool { return a.Store.Loaded })
	a.Go(ScreenLibrary)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	syncBefore := videoBounds(t, tt, locales.LibrarySyncNowLabel())

	if err := tt.Click(locales.FieldGroupMusicVideos()); err != nil {
		t.Fatal(err)
	}
	run(func() bool {
		return a.Store.Library.AppleKind == "music-videos" && a.Store.Library.AppleStatus == store.SearchReady
	})
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	// Switching to Music Videos must preserve the Apple sync header without shifting it.
	syncAfter := videoBounds(t, tt, locales.LibrarySyncNowLabel())
	if math.Abs(float64(syncAfter.Y-syncBefore.Y)) > 0.5 || math.Abs(float64(syncAfter.H-syncBefore.H)) > 0.5 {
		t.Fatalf("Library header shifted on Music Videos tab: before=%+v after=%+v", syncBefore, syncAfter)
	}
	art := videoBounds(t, tt, "Clip 0")
	if math.Abs(float64(art.H-art.W*9/16)) > 1.5 {
		t.Fatalf("expected 16:9 poster for Apple library music video: %+v", art)
	}
	if !tt.HasText("Clip 0") || !tt.HasText("Artist") {
		t.Fatalf("missing Apple library music video card text: %q", tt.Texts())
	}
	if err := tt.Click(locales.SearchGroupAlbums()); err != nil {
		t.Fatal(err)
	}
	run(func() bool {
		return a.Store.Library.AppleKind == "albums" && a.Store.Library.AppleStatus == store.SearchReady
	})
	tt.Frame()
	if tt.HasText("Clip 0") {
		t.Fatalf("music videos leaked back into albums tab: %q", tt.Texts())
	}
}

func TestArtistVideoShelfWithoutMotion(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	s := a.Store
	s.SetOmniText("artist")
	s.WantSearch("artist")
	s.Search.Status = store.SearchReady
	ar := &s.Search.Artist
	*ar = store.ArtistPages{ID: "9", Artist: client.SearchHit{ID: "9", Type: "artist", Name: "Artist"}, Status: store.SearchReady, Include: domain.ArtistIncludeAlbums, Albums: client.HitGroup{Items: []client.SearchHit{{Type: "album", ID: "123", Name: "Album one"}}}}
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	first := videoBounds(t, tt, "Album one")
	if first.W != first.H {
		t.Fatalf("album is not square: %v", first)
	}
	ar.Include = domain.ArtistIncludeMusicVideos
	ar.Switching = true
	a.Sync()
	tt.Frame()
	if b := videoBounds(t, tt, "Album one"); b.W != b.H {
		t.Errorf("pending switch reshaped outgoing album: %v", b)
	}
	ar.Switching = false
	ar.Albums.Items = nil
	for i := range 9 {
		ar.Albums.Items = append(ar.Albums.Items, client.SearchHit{Type: "music-video", ID: fmt.Sprint(200 + i), Name: fmt.Sprintf("Clip %d", i), DurationMS: 182000})
	}
	a.Sync()
	a.FocusField()
	tt.Frame()
	poster := videoBounds(t, tt, "Clip 0")
	next := videoBounds(t, tt, "Clip 3")
	if math.Abs(float64(poster.H-poster.W*9/16)) > 1 || next.Y <= poster.Y || next.X != poster.X {
		t.Errorf("MV shelf should have 3 wide posters per row: %v, %v", poster, next)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "music-video:200" || a.searchReveal {
		t.Errorf("first MV not revealed: %q, pending=%t", a.searchSel, a.searchReveal)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "music-video:203" || a.searchReveal {
		t.Errorf("down did not reveal same column in second row: %q, pending=%t", a.searchSel, a.searchReveal)
	}
	// Selecting the second row may scroll it slightly upward on taller font
	// metrics (e.g. DirectWrite) when its caption crosses the 800 DIP bottom
	// edge; keep its post-scroll frame as the reference before switching to
	// ArtistIncludeAll so grid stability is still strictly verified.
	afterKey := videoBounds(t, tt, "Clip 3")
	if afterKey.X != next.X || afterKey.W != next.W || afterKey.H != next.H || afterKey.Y > next.Y {
		t.Errorf("keyboard reveal reshaped second-row MV poster: before=%v after=%v", next, afterKey)
	}
	// An artist with no primary releases can open directly on video results.
	ar.Include = domain.ArtistIncludeAll
	ar.Sections = []client.ArtistSection{{ID: domain.ArtistIncludeMusicVideos, Count: len(ar.Albums.Items)}}
	a.Sync()
	tt.Frame()
	if b := videoBounds(t, tt, "Clip 3"); b != afterKey || a.searchSections()[0].cols != 3 {
		t.Errorf("default video-only shelf lost its grid: got %v want %v", b, afterKey)
	}
}

func TestMVCardBodyOpensPreviewDetailWhileDownloadButtonQueuesDirectly(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	synctest.Test(t, testMVCardActions)
}

func testMVCardActions(t *testing.T) {
	var mu sync.Mutex
	var submitted []string
	mvHits := []client.SearchHit{
		{
			Type: "music-video", ID: "900", Name: "Preview Clip",
			URL:        "https://music.apple.com/jp/music-video/preview-clip/900",
			ArtistName: "Artist", Genre: "J-Pop", ReleaseDate: "2024-05-12", DurationMS: 215000,
		},
		{
			Type: "music-video", ID: "901", Name: "Direct Clip",
			URL:        "https://music.apple.com/jp/music-video/direct-clip/901",
			ArtistName: "Artist", Genre: "J-Pop", ReleaseDate: "2024-06-01", DurationMS: 185000,
		},
	}
	result := client.SearchResult{Term: "clip", MusicVideos: &client.HitGroup{Items: mvHits}}
	jobs := make(map[string]domain.Job)
	routes := map[string]http.HandlerFunc{
		"GET /api/v1/search": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, result)
		},
		"POST /api/v1/downloads": func(w http.ResponseWriter, r *http.Request) {
			var req domain.DownloadRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.URLs) != 1 {
				t.Errorf("expected one MV per submit, got %v (decode error %v)", req.URLs, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			submitted = append(submitted, req.URLs[0])
			mu.Unlock()
			j, ok := jobs[req.URLs[0]]
			if !ok {
				http.NotFound(w, r)
				return
			}
			testkit.Reply(w, http.StatusAccepted, domain.BatchSubmitResponse{
				Accepted: 1, Results: []domain.SubmitResult{{
					URL: req.URLs[0], Status: domain.SubmitAccepted, Job: &j,
					Resource: &domain.ResourceRef{Kind: j.ResourceKind, ID: j.ResourceID},
				}},
			})
		},
	}
	for _, h := range mvHits {
		j := domain.Job{
			ID: "mv-run-" + h.ID, Type: h.Type, Status: domain.JobRunning,
			ResourceKind: domain.ResourceMusicVideo, ResourceID: h.ID,
			Title: h.Name, ArtistName: h.ArtistName, TotalItems: 1,
		}
		jobs[h.URL] = j
		routes["GET /api/v1/downloads/"+j.ID] = func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, client.DownloadDetail{Job: j})
		}
		routes["GET /api/v1/downloads/"+j.ID+"/events"] = func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}
	}
	rt := testkit.Override(demo.New(time.Now).Transport(), routes)
	a, th := threadAppOn(t, remoteSettings(), testkit.Client(t, demo.Address, rt), rt)
	s := a.Store
	// Resolve the search owner before opening the grid. A late account
	// refresh would invalidate the results while returning from a preview.
	s.WatchAccounts()
	th.Until(func() bool { return s.Loaded && len(s.Server.Accounts) > 0 })
	a.Settings.HideSidebar = true
	checkSubmissions := func(want ...string) {
		t.Helper()
		synctest.Wait()
		th.Drain()
		synctest.Wait()
		mu.Lock()
		defer mu.Unlock()
		if !slices.Equal(submitted, want) {
			t.Fatalf("submitted %v, want %v", submitted, want)
		}
	}
	s.SetOmniText("clip")
	s.SearchNow("clip")
	th.Until(func() bool { return s.Search.Status == store.SearchReady })
	s.FocusGroup("music-videos")
	a.Sync()

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	a.FocusField()
	tt.Frame()
	checkPreview := func(h client.SearchHit) {
		t.Helper()
		tt.Frame()
		checkSubmissions()
		d := s.Detail()
		if a.Screen != ScreenAlbum || a.asking != nil || d == nil || !d.PreviewOnly ||
			d.ResourceKind != domain.ResourceMusicVideo || d.ResourceID != h.ID || d.Input != h.URL {
			t.Fatalf("opening MV %s: screen=%v asking=%v detail=%+v", h.ID, a.Screen, a.asking, d)
		}
	}

	// Move off the first result so Enter must honor the selected card.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.Focused(mvHits[1].Name) {
		t.Fatal("Right did not focus the second MV poster")
	}
	tt.Key(0, ui.KeyEnter)
	checkPreview(mvHits[1])
	a.Back()
	tt.Frame()

	if err := tt.Click(mvHits[0].Name); err != nil {
		t.Fatal(err)
	}
	checkPreview(mvHits[0])
	for _, want := range []string{"Preview Clip", "J-Pop", "3:35", locales.ActionDownload()} {
		if !tt.HasText(want) {
			t.Fatalf("MV preview detail missing %q in %q", want, tt.Texts())
		}
	}
	if tt.HasText(locales.ActionRemove()) || tt.HasText(locales.ActionDelete()) {
		t.Fatalf("MV preview detail leaked Remove/Delete button: %q", tt.Texts())
	}

	// Clicking explicit Download button on the MV preview detail starts download
	// and promotes DetailID in-place to the live running job (5-stage pipeline).
	if err := tt.Click(locales.ActionDownload()); err != nil {
		t.Fatalf("click Download on MV preview detail: %v", err)
	}
	checkSubmissions(mvHits[0].URL)
	if d := s.Detail(); d == nil || d.PreviewOnly || d.ID != jobs[mvHits[0].URL].ID || d.ResourceID != mvHits[0].ID {
		t.Fatalf("preview did not promote to the submitted MV: %+v", d)
	}
	tt.Frame()
	if !tt.HasText(locales.VideoStageDownload()) {
		t.Fatalf("MV preview did not promote in-place to 5-stage pipeline: %q", tt.Texts())
	}

	// The card's download button queues the other MV without opening it.
	a.Back()
	tt.Frame()
	if err := tt.Click(a.tileActionLabel(tileLabelDownload, mvHits[1].Name)); err != nil {
		t.Fatalf("click MV card download action button: %v in %q", err, tt.Texts())
	}
	checkSubmissions(mvHits[0].URL, mvHits[1].URL)
	if j := s.Job(jobs[mvHits[1].URL].ID); a.Screen != ScreenHome || j == nil || j.PreviewOnly || j.ResourceID != mvHits[1].ID {
		t.Fatalf("direct MV download: screen=%v job=%+v", a.Screen, j)
	}

	// Artist and Library posters also open previews without new downloads.
	s.Search.Artist = store.ArtistPages{
		ID: "art-1", Artist: client.SearchHit{ID: "art-1", Type: "artist", Name: "Artist"},
		Status: store.SearchReady, Include: domain.ArtistIncludeMusicVideos,
		Albums: client.HitGroup{Items: []client.SearchHit{{
			Type: "music-video", ID: "902", Name: "Shelf Clip",
			URL:        "https://music.apple.com/jp/music-video/shelf-clip/902",
			ArtistName: "Artist", DurationMS: 200000,
		}}},
	}
	a.Sync()
	tt.Frame()
	if err := tt.Click("Shelf Clip"); err != nil {
		t.Fatalf("click Artist shelf MV poster: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if a.Screen != ScreenAlbum || s.Detail() == nil || !s.Detail().PreviewOnly || s.Detail().ResourceID != "902" {
		t.Fatalf("Artist MV shelf click did not open preview detail: screen=%v detail=%+v", a.Screen, s.Detail())
	}
	checkSubmissions(mvHits[0].URL, mvHits[1].URL)

	a.Back()
	s.Server.Accounts = []client.Account{{ID: "acc-jp", Name: "jp", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive}}
	s.Library.AppleKind = "music-videos"
	s.Library.AppleStatus = store.SearchReady
	s.Library.Apple = client.AppleLibraryPage{
		Kind: "music-videos", Total: 1,
		Items: []domain.AppleLibraryItem{{
			Kind: "music-videos", ID: "v.903", CatalogID: "903",
			URL:  "https://music.apple.com/jp/music-video/lib-clip/903",
			Name: "Library Clip", ArtistName: "Artist", DurationMS: 190000,
		}},
	}
	a.Screen = ScreenLibrary
	a.Sync()
	tt.Frame()
	if err := tt.Click("Library Clip"); err != nil {
		t.Fatalf("click Apple Library MV poster: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if a.Screen != ScreenAlbum || s.Detail() == nil || !s.Detail().PreviewOnly || s.Detail().ResourceID != "903" {
		t.Fatalf("Apple Library MV click did not open preview detail: screen=%v detail=%+v", a.Screen, s.Detail())
	}
	checkSubmissions(mvHits[0].URL, mvHits[1].URL)
}

func TestMVPreviewOnlyNotHijackedByHistoricalFailedRunOnSnapshotReplay(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	const mvID = "905"

	var (
		mu        sync.Mutex
		submitted int
	)
	failedOld := domain.Job{
		ID: "mv-old-fail", Type: "music-video", Status: domain.JobFailed,
		Input:        "https://music.apple.com/jp/music-video/replay-clip/" + mvID,
		ResourceKind: domain.ResourceMusicVideo, ResourceID: mvID,
		Title: "Replay Clip", ArtistName: "Artist", Storefront: "jp",
		TotalItems: 1, FailedItems: 1, Error: "previous network timeout",
		CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-10 * time.Minute),
	}
	newRun := domain.Job{
		ID: "mv-new-run", Type: "music-video", Status: domain.JobRunning,
		Input:        "https://music.apple.com/jp/music-video/replay-clip/" + mvID,
		ResourceKind: domain.ResourceMusicVideo, ResourceID: mvID,
		Title: "Replay Clip", ArtistName: "Artist", Storefront: "jp",
		TotalItems: 1, CreatedAt: now, UpdatedAt: now,
	}

	c := testkit.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/downloads":
			mu.Lock()
			submitted++
			mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(domain.BatchSubmitResponse{
				Accepted: 1,
				Results: []domain.SubmitResult{{
					URL:      newRun.Input,
					Status:   domain.SubmitAccepted,
					Resource: &domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: mvID},
					Job:      &newRun,
				}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/downloads/mv-new-run":
			_ = json.NewEncoder(w).Encode(client.DownloadDetail{Job: newRun})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	a, run := threadApp(t, remoteSettings(), c, nil)
	s := a.Store
	s.Conn.Phase = client.Live
	s.Loaded = true
	a.Settings.HideSidebar = true

	// Seed a historical failed run for MV 905, then open MV 905 in PreviewOnly mode.
	snap := client.DownloadList{
		EventCursor:  10,
		Total:        1,
		StatusCounts: domain.JobStatusCounts{Failed: 1, Total: 1},
		Downloads:    []domain.Job{failedOld},
	}
	s.ApplySnapshot(snap)
	hit := client.SearchHit{
		Type: "music-video", ID: mvID, Name: "Replay Clip",
		URL:        "https://music.apple.com/jp/music-video/replay-clip/" + mvID,
		ArtistName: "Artist", Genre: "J-Pop", DurationMS: 205000,
	}
	a.openVideoPreview(hit)
	a.Sync()

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	// Replaying a recovery snapshot (or regular snapshot / failed upsert) with the
	// historical failed run must NOT hijack PreviewOnly into Failed / Retry / Remove.
	s.ApplyRecoverySnapshot(client.DownloadList{
		EventCursor:  11,
		Total:        1,
		StatusCounts: domain.JobStatusCounts{Failed: 1, Total: 1},
		Downloads:    []domain.Job{failedOld},
	})
	s.ApplyMessage(domain.DownloadFeedMessage{
		Type:         "download_upserted",
		EventID:      12,
		StatusCounts: domain.JobStatusCounts{Failed: 1, Total: 1},
		Job:          &failedOld,
	})
	a.Sync()
	tt.Frame()

	d := s.Detail()
	if d == nil || !d.PreviewOnly || d.ID == failedOld.ID {
		t.Fatalf("[R4] recovery snapshot hijacked PreviewOnly MV detail: %+v", d)
	}
	if !tt.HasText(locales.ActionDownload()) {
		t.Fatalf("[R4] PreviewOnly lost Download CTA after snapshot replay: %q", tt.Texts())
	}
	if tt.HasText(locales.ActionRetry()) || tt.HasText(locales.ActionRemove()) || tt.HasText("previous network timeout") {
		t.Fatalf("[R4] historical failed run leaked Retry/Remove/Failed into PreviewOnly: %q", tt.Texts())
	}

	// Explicit click on Download promotes PreviewOnly cleanly to the new running job!
	if err := tt.Click(locales.ActionDownload()); err != nil {
		t.Fatalf("[R4] click Download on MV preview: %v in %q", err, tt.Texts())
	}
	run(func() bool {
		cur := s.Detail()
		return cur != nil && !cur.PreviewOnly && cur.ID == "mv-new-run"
	})
	tt.Frame()
	if !tt.HasText(locales.VideoStageDownload()) {
		t.Fatalf("[R4] explicit Download did not promote MV preview to running pipeline: %q", tt.Texts())
	}
	mu.Lock()
	gotSubmitted := submitted
	mu.Unlock()
	if gotSubmitted != 1 {
		t.Fatalf("[R4] submitted = %d, want 1", gotSubmitted)
	}
}
