package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// A late account list can reload the selected shelf with Switching false.
// Only a ready page has the controls for the requested shelf.
func artistShelfReady(ar *store.ArtistPages, include string) bool {
	return ar.Status == store.SearchReady && !ar.Switching && ar.Include == include && ar.LoadedInclude == include
}

// An artist's download button follows the active native Apple Music shelf pill
// and asks for confirmation before queuing a bulk artist download.
func TestArtistDownloadAllOffersThePartsOfTheDiscography(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	artist := client.SearchHit{Type: "artist", ID: "9", Name: "Ado", URL: "https://music.apple.com/cn/artist/ado/9"}
	var mu sync.Mutex
	var submitted map[string]any
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/artists/9/albums": func(w http.ResponseWriter, r *http.Request) {
			inc := r.URL.Query().Get("include")
			if inc == "" {
				inc = domain.ArtistIncludeAll
			}
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
				Storefront:   "cn",
				Artist:       artist,
				Include:      inc,
				PrimaryTotal: 73,
				Sections: []client.ArtistSection{
					{ID: domain.ArtistIncludeAlbums, Label: "Albums", Count: 6},
					{ID: domain.ArtistIncludeSingles, Label: "Singles & EPs", Count: 60},
					{ID: domain.ArtistIncludeLive, Label: "Live", Count: 6},
					{ID: domain.ArtistIncludeCompilations, Label: "Compilations", Count: 1},
					{ID: domain.ArtistIncludeAppearsOn, Label: "Appears On", Count: 14},
				},
				Albums: client.HitGroup{Items: []client.SearchHit{{Type: "album", ID: "90", Name: "Zanmu", ArtistName: artist.Name, ReleaseKind: inc}}},
			})
		},
		"POST /api/v1/downloads": func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			submitted = body
			mu.Unlock()
			testkit.Reply(w, http.StatusAccepted, domain.BatchSubmitResponse{Accepted: 1, Results: []domain.SubmitResult{{
				URL: artist.URL, Status: domain.SubmitPending,
			}}})
		},
	})
	s := a.Store
	s.SetOmniText("ado")
	s.WantSearch("ado")
	s.OpenArtistHit(artist)
	run(func() bool { return s.Search.Artist.Status == store.SearchReady })
	tt := stillTester(a.View, 1280, 800)
	a.FocusField()
	tt.Frame()

	// Primary button reflects the active shelf ("All" -> "Download All") and opens confirmation.
	if err := tt.Click("Download All"); err != nil {
		t.Fatalf("no download button: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if !a.artistConfirmOpen {
		t.Fatal("clicking primary split button did not open confirmation dialog")
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("cancel confirm: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if a.artistConfirmOpen {
		t.Fatal("Cancel did not close confirmation dialog")
	}

	// Switching to Singles & EPs pill updates the download button to that shelf.
	if err := tt.Click("Singles & EPs"); err != nil {
		t.Fatalf("click Singles & EPs pill: %v in %q", err, tt.Texts())
	}
	run(func() bool { return artistShelfReady(&s.Search.Artist, domain.ArtistIncludeSingles) })
	tt.Frame()
	if err := tt.Click("Download Singles & EPs"); err != nil {
		t.Fatalf("no singles download button: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if !a.artistConfirmOpen || a.artistConfirm.include != domain.ArtistIncludeSingles {
		t.Fatalf("confirm = open:%v include:%q, want singles", a.artistConfirmOpen, a.artistConfirm.include)
	}
	if err := tt.Click("Download Singles & EPs"); err != nil {
		t.Fatalf("confirm singles: %v in %q", err, tt.Texts())
	}
	run(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return submitted != nil
	})
	mu.Lock()
	body := submitted
	mu.Unlock()
	if body["include"] != domain.ArtistIncludeSingles {
		t.Fatalf("submitted %v, want include %q", body, domain.ArtistIncludeSingles)
	}
	if urls, _ := body["urls"].([]any); len(urls) != 1 || urls[0] != artist.URL {
		t.Fatalf("submitted %v, want the artist's link", body)
	}
}

// Switching a shelf pill updates the split button's default label/include and
// hides shelves the artist does not have.
func TestArtistShelfPillsHideEmptyAndSyncSplitButton(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	artist := client.SearchHit{Type: "artist", ID: "9", Name: "Yorushika", URL: "https://music.apple.com/cn/artist/yorushika/9"}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/artists/9/albums": func(w http.ResponseWriter, r *http.Request) {
			inc := r.URL.Query().Get("include")
			if inc == "" {
				inc = domain.ArtistIncludeAll
			}
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
				Storefront:   "cn",
				Artist:       artist,
				Include:      inc,
				PrimaryTotal: 41,
				Sections: []client.ArtistSection{
					{ID: domain.ArtistIncludeAlbums, Label: "Albums", Count: 7},
					{ID: domain.ArtistIncludeSingles, Label: "Singles & EPs", Count: 34},
				},
				Albums: client.HitGroup{Items: []client.SearchHit{{Type: "album", ID: "100", Name: "Elma", ArtistName: artist.Name, ReleaseKind: inc}}},
			})
		},
	})
	s := a.Store
	s.SetOmniText("yorushika")
	s.WantSearch("yorushika")
	s.OpenArtistHit(artist)
	run(func() bool { return s.Search.Artist.Status == store.SearchReady })

	tt := stillTester(a.View, 1280, 800)
	tt.Frame()
	// Assert exact shelf pills (avoid matching the sidebar's "Live" connection badge).
	opts := artistShelfOptions(&s.Search.Artist)
	if len(opts) != 3 || opts[0].id != domain.ArtistIncludeAll || opts[1].id != domain.ArtistIncludeAlbums || opts[2].id != domain.ArtistIncludeSingles {
		t.Fatalf("shelf options = %+v, want [all albums singles]", opts)
	}
	if _, ok := tt.Find("Compilations"); ok {
		t.Fatalf("empty Compilations shelf should be hidden in %q", tt.Texts())
	}
	if _, ok := tt.Find("Appears On"); ok {
		t.Fatalf("empty Appears On shelf should be hidden in %q", tt.Texts())
	}
	if err := tt.Click("Albums"); err != nil {
		t.Fatalf("click Albums pill: %v in %q", err, tt.Texts())
	}
	run(func() bool { return artistShelfReady(&s.Search.Artist, domain.ArtistIncludeAlbums) })
	tt.Frame()
	if _, ok := tt.Find("Download Albums"); !ok {
		t.Fatalf("expected download button to sync to Download Albums, got %q", tt.Texts())
	}
}

// An artist page paginates automatically as the user scrolls near the end of
// the loaded releases (matching focused search tabs), holds back partial
// trailing rows while more pages remain, and recovers via inline Retry if a
// subsequent page fails.
func TestArtistAutoLoadsMoreOnScrollAndRetriesOnFailure(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	artist := client.SearchHit{Type: "artist", ID: "42", Name: "YOASOBI", URL: "https://music.apple.com/jp/artist/yoasobi/42"}
	makeAlbums := func(from, to int) []client.SearchHit {
		out := make([]client.SearchHit, 0, to-from+1)
		for i := from; i <= to; i++ {
			out = append(out, client.SearchHit{
				Type:       "album",
				ID:         fmt.Sprintf("alb-%02d", i),
				Name:       fmt.Sprintf("Artist Release %02d", i),
				ArtistName: artist.Name,
				URL:        fmt.Sprintf("https://music.apple.com/jp/album/r/%d", i),
			})
		}
		return out
	}

	var page2Calls, page3Calls atomic.Int32
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/artists/42/albums": func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Query().Get("offset") {
			case "", "0":
				testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
					Storefront:   "jp",
					Artist:       artist,
					Include:      domain.ArtistIncludeAll,
					PrimaryTotal: 75,
					Albums:       client.HitGroup{Items: makeAlbums(1, 36), NextOffset: 36},
				})
			case "36":
				if page2Calls.Add(1) == 1 {
					http.Error(w, "temporary upstream failure", http.StatusBadGateway)
					return
				}
				testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
					Storefront:   "jp",
					Artist:       artist,
					Include:      domain.ArtistIncludeAll,
					PrimaryTotal: 75,
					Albums:       client.HitGroup{Items: makeAlbums(37, 71), NextOffset: 71},
				})
			case "71":
				page3Calls.Add(1)
				testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
					Storefront:   "jp",
					Artist:       artist,
					Include:      domain.ArtistIncludeAll,
					PrimaryTotal: 75,
					Albums:       client.HitGroup{Items: makeAlbums(72, 75), NextOffset: 0},
				})
			default:
				http.Error(w, "unexpected offset", http.StatusBadRequest)
			}
		},
	})

	s := a.Store
	tt := stillTester(a.View, 1280, 800)
	tt.Frame()
	run(func() bool { return s.Loaded && len(s.Server.Accounts) > 0 })
	s.OpenArtistIn(artist, "jp")
	run(func() bool { return s.Search.Artist.Status == store.SearchReady })
	tt.Frame()
	tt.Frame()

	// Page 1 (36 items on a 5-column grid = 7 full rows + 1 orphan) is taller
	// than viewport + lookahead: no manual "Show more" button, no eager page-2
	// fetch at y=0, and the orphan 36th item is held back while more pages remain.
	if tt.HasText("Show more") {
		t.Fatalf("artist page should auto-paginate instead of showing 'Show more' button: %q", tt.Texts())
	}
	if got := page2Calls.Load(); got != 0 {
		st := a.scrollState("home-artist")
		t.Fatalf("tall first page eagerly requested page 2 at scroll top (calls=%d, y=%v, maxY=%v, thresh=%v, shown=%d, items=%d)",
			got, st.Y(), st.MaxY(), loadAhead+skeletonMoreHeight("album", a.resultsWidth()), len(s.Search.ShownHits()), len(s.Search.Artist.Albums.Items))
	}
	if tt.HasText("Artist Release 36") {
		t.Fatalf("expected orphan 36th release held back on 5-column grid while NextOffset > 0")
	}
	if got := len(s.Search.ShownHits()); got != 35 {
		t.Fatalf("ShownHits() = %d while holding partial trailing row, want 35", got)
	}

	// Scrolling to the bottom automatically requests page 2, which fails first.
	st := a.scrollState("home-artist")
	if st.MaxY() <= 0 {
		t.Fatalf("expected scrollable artist list, got MaxY=%v", st.MaxY())
	}
	st.ScrollTo(0, st.MaxY())
	tt.Frame()
	run(func() bool { return s.Search.Artist.More == store.PageFailed })
	tt.Frame()
	if got := page2Calls.Load(); got != 1 {
		t.Fatalf("page2Calls = %d after scrolling to bottom, want 1", got)
	}
	if !tt.HasText("Artist Release 36") {
		t.Fatalf("held-back release should appear when pagination fails: %q", tt.Texts())
	}
	if !tt.HasText("Could not load more.") {
		t.Fatalf("expected inline pagination error after failed page 2: %q", tt.Texts())
	}

	// Retrying loads page 2 (total 71, still NextOffset=71) and must wait for
	// layout + further scrolling before requesting page 3 (no cascade).
	if err := tt.Click("Try again"); err != nil {
		t.Fatalf("click Try again: %v in %q", err, tt.Texts())
	}
	run(func() bool {
		return s.Search.Artist.More == store.PageIdle && len(s.Search.Artist.Albums.Items) == 71
	})
	tt.Frame()
	tt.Frame()
	if got := page3Calls.Load(); got != 0 {
		t.Fatalf("page 2 completion cascaded into page 3 before scrolling further (calls=%d)", got)
	}
	if got := len(s.Search.ShownHits()); got != 70 {
		t.Fatalf("ShownHits() = %d while holding 71st orphan row, want 70", got)
	}

	// Scrolling to the new bottom auto-loads page 3 and reveals all 75 releases.
	st.ScrollTo(0, st.MaxY())
	tt.Frame()
	run(func() bool {
		return s.Search.Artist.More == store.PageIdle && s.Search.Artist.Albums.NextOffset == 0 && len(s.Search.Artist.Albums.Items) == 75
	})
	tt.Frame()
	if got := page3Calls.Load(); got != 1 {
		t.Fatalf("page3Calls = %d after scrolling to new bottom, want 1", got)
	}
	if tt.HasText("Could not load more.") || tt.HasText("Show more") {
		t.Fatalf("unexpected pagination chrome after final page: %q", tt.Texts())
	}
	if !tt.HasText("Artist Release 75") || len(s.Search.ShownHits()) != 75 {
		t.Fatalf("expected all 75 releases visible after final page, got ShownHits=%d", len(s.Search.ShownHits()))
	}
}

// A short first artist page that fits entirely inside the viewport still
// auto-loads the next page without requiring user scroll.
func TestArtistShortFirstPageAutoLoadsNextPage(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	artist := client.SearchHit{Type: "artist", ID: "43", Name: "Kenshi Yonezu", URL: "https://music.apple.com/jp/artist/kenshi/43"}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/artists/43/albums": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("offset") == "3" {
				testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
					Storefront: "jp",
					Artist:     artist,
					Include:    domain.ArtistIncludeAll,
					Albums: client.HitGroup{Items: []client.SearchHit{
						{Type: "album", ID: "s4", Name: "Short Release 4", ArtistName: artist.Name, URL: "https://music.apple.com/jp/album/s/4"},
						{Type: "album", ID: "s5", Name: "Short Release 5", ArtistName: artist.Name, URL: "https://music.apple.com/jp/album/s/5"},
					}, NextOffset: 0},
				})
				return
			}
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
				Storefront: "jp",
				Artist:     artist,
				Include:    domain.ArtistIncludeAll,
				Albums: client.HitGroup{Items: []client.SearchHit{
					{Type: "album", ID: "s1", Name: "Short Release 1", ArtistName: artist.Name, URL: "https://music.apple.com/jp/album/s/1"},
					{Type: "album", ID: "s2", Name: "Short Release 2", ArtistName: artist.Name, URL: "https://music.apple.com/jp/album/s/2"},
					{Type: "album", ID: "s3", Name: "Short Release 3", ArtistName: artist.Name, URL: "https://music.apple.com/jp/album/s/3"},
				}, NextOffset: 3},
			})
		},
	})

	s := a.Store
	tt := stillTester(a.View, 1280, 800)
	tt.Frame()
	run(func() bool { return s.Loaded && len(s.Server.Accounts) > 0 })
	s.OpenArtistIn(artist, "jp")
	run(func() bool { return s.Search.Artist.Status == store.SearchReady })
	tt.Frame()
	run(func() bool {
		tt.Frame()
		return len(s.Search.Artist.Albums.Items) == 5 && s.Search.Artist.Albums.NextOffset == 0
	})
	tt.Frame()
	if !tt.HasText("Short Release 5") {
		t.Fatalf("short artist page did not auto-load page 2: %q", tt.Texts())
	}
}
