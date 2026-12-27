package ui

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/internal/client"
	"amdl/internal/demo"
	"amdl/internal/domain"
)

func makeSearchAlbums(prefix string, from, to int) []client.SearchHit {
	out := make([]client.SearchHit, 0, to-from+1)
	for i := from; i <= to; i++ {
		out = append(out, client.SearchHit{
			Type: "album", ID: fmt.Sprintf("%s-%02d", prefix, i), Name: fmt.Sprintf("%s %02d", prefix, i),
			ArtistName: "Artist", URL: fmt.Sprintf("https://music.apple.com/us/album/%s/%d", prefix, i),
		})
	}
	return out
}

func mustClick(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v in %q", label, err, tt.Texts())
	}
}

// Song cards (/album?i=, AlbumID-only, downloaded) and downloaded song
// link cards open their album with canonical URL, storefront, and album title.
func TestSongCardAndLinkOpenAlbumStorefront(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	var mu sync.Mutex
	var reqs []string
	titles := map[string]string{
		"1680744348": "Idol Album", "1680744349": "Done Album",
		"1680744350": "Catalog Album", "1680744351": "Link Album",
	}
	doneMark := func(id string) *domain.ResourceMark {
		return &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: id, State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1, SongState: domain.AudioDone}
	}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/accounts": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, map[string]any{"accounts": regionAccounts("us", "jp")})
		},
		"GET /api/v1/search": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.SearchResult{
				Term: r.URL.Query().Get("term"), Storefront: "jp",
				Songs: &client.HitGroup{Items: []client.SearchHit{
					{Type: "song", ID: "200", Name: "Idol Song", ArtistName: "YOASOBI", AlbumName: "Idol Album", URL: "https://music.apple.com/jp/album/idol/1680744348?i=200"},
					{Type: "song", ID: "202", Name: "Catalog Song", ArtistName: "YOASOBI", AlbumName: "Catalog Album", AlbumID: "1680744350", URL: "https://music.apple.com/jp/song/idol/202"},
					{Type: "song", ID: "201", Name: "Done Song", ArtistName: "YOASOBI", AlbumName: "Done Album", URL: "https://music.apple.com/jp/album/done/1680744349?i=201", Resource: doneMark("1680744349")},
				}},
			})
		},
		"POST /api/v1/lookup": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, client.Lookup{
				Type: "song", ID: "203", Title: "Link Song", AlbumName: "Link Album",
				ArtistName: "YOASOBI", Storefront: "jp", TrackCount: 1, Resource: doneMark("1680744351"),
			})
		},
		"GET /api/v1/albums/": func(w http.ResponseWriter, r *http.Request) {
			id, sf := strings.TrimPrefix(r.URL.Path, "/api/v1/albums/"), r.URL.Query().Get("storefront")
			mu.Lock()
			reqs = append(reqs, id+":"+sf)
			mu.Unlock()
			if sf != "jp" {
				testkit.Fail(w, http.StatusNotFound, "catalog_not_found", "wrong storefront "+sf)
				return
			}
			testkit.Reply(w, http.StatusOK, client.Album{
				ID: id, Storefront: "jp", Title: titles[id], ArtistName: "YOASOBI",
				URL: "https://music.apple.com/jp/album/slug/" + id, Tracks: []client.AlbumTrack{{ID: "200", TrackNumber: 1, Name: "T1"}},
			})
		},
	})
	a.Screen = ScreenHome
	tt := stillTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	run(func() bool { return a.Store.Loaded && len(a.Store.Server.Accounts) == 2 })
	a.Store.SetSearchRegion("jp")
	a.Store.SetOmniText("yoasobi")
	a.Sync()
	run(func() bool {
		tt.Frame()
		return a.Store.Search.Status == store.SearchReady && a.Store.Search.Result != nil
	})
	tt.Frame()

	check := func(label, id string) {
		t.Helper()
		mu.Lock()
		reqs = nil
		mu.Unlock()
		mustClick(t, tt, label)
		tt.Frame()
		sf, hitURL, hitName := a.Store.Search.Album.Storefront, a.Store.Search.Album.Hit.URL, a.Store.Search.Album.Hit.Name
		run(func() bool {
			return a.Store.Search.Album.Status == store.SearchReady || a.Store.Search.Album.Status == store.SearchFailed
		})
		tt.Frame()
		mu.Lock()
		got := slices.Clone(reqs)
		mu.Unlock()
		if sf != "jp" || hitURL != "https://music.apple.com/jp/album/"+id || hitName != titles[id] || a.Store.Search.Album.Status != store.SearchReady || !slices.Equal(got, []string{id + ":jp"}) {
			t.Fatalf("%s: sf=%q url=%q name=%q status=%v reqs=%v", label, sf, hitURL, hitName, a.Store.Search.Album.Status, got)
		}
		a.Back()
		tt.Advance(time.Second)
		a.Store.CloseAlbum()
		tt.Frame()
	}
	for _, tc := range []struct{ label, id string }{
		{"Open Idol Song", "1680744348"}, {"Open Catalog Song", "1680744350"}, {"Open Done Song", "1680744349"},
	} {
		check(tc.label, tc.id)
	}
	a.Store.SetOmniText("https://music.apple.com/jp/song/link-song/203")
	a.Sync()
	run(func() bool {
		tt.Frame()
		return len(a.Store.Omni.Links) == 1 && a.Store.Omni.Links[0].State == store.LinkReady
	})
	tt.Frame()
	check("Open Link Song in library", "1680744351")
}

// Stale search keys wait for SearchReady; direct artist
// field/shelf keys & scroll reset work; hidden link docks never submit.
func TestHomeSearchKeysArtistFlowAndLinkSubmit(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	const (
		albumURL  = "https://music.apple.com/us/album/other/2001"
		artistURL = "https://music.apple.com/us/artist/lisa/573943518"
	)
	artist := client.SearchHit{Type: "artist", ID: "573943518", Name: "LiSA", URL: artistURL}
	betaStarted, betaGate := make(chan struct{}, 1), make(chan struct{})
	var (
		submits, singlesP2 atomic.Int32
		closeBetaOnce      sync.Once
	)
	releaseBeta := func() { closeBetaOnce.Do(func() { close(betaGate) }) }
	t.Cleanup(releaseBeta)

	rt := testkit.Override(demo.New(time.Now).Transport(), map[string]http.HandlerFunc{
		"GET /api/v1/search": func(w http.ResponseWriter, r *http.Request) {
			term := r.URL.Query().Get("term")
			if term == "beta" {
				select {
				case betaStarted <- struct{}{}:
				default:
				}
				<-betaGate
			}
			testkit.Reply(w, http.StatusOK, client.SearchResult{
				Term: term, Albums: &client.HitGroup{Items: []client.SearchHit{{
					Type: "album", ID: term + "-1", Name: term + " Album", ArtistName: term,
					URL: "https://music.apple.com/us/album/" + term + "/" + term + "-1",
				}}},
			})
		},
		"GET /api/v1/artists/573943518/albums": func(w http.ResponseWriter, r *http.Request) {
			inc := cmpOrDefault(r.URL.Query().Get("include"), domain.ArtistIncludeAll)
			if inc == domain.ArtistIncludeSingles && r.URL.Query().Get("offset") == "30" {
				singlesP2.Add(1)
				testkit.Reply(w, http.StatusOK, client.ArtistAlbums{Storefront: "us", Artist: artist, Include: inc})
				return
			}
			prefix, next := "Rel", 0
			if inc == domain.ArtistIncludeSingles {
				prefix, next = "Single", 30
			}
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
				Storefront: "us", Artist: artist, Include: inc, PrimaryTotal: 60,
				Sections: []client.ArtistSection{
					{ID: domain.ArtistIncludeAlbums, Label: "Albums", Count: 30},
					{ID: domain.ArtistIncludeSingles, Label: "Singles & EPs", Count: 35},
				},
				Albums: client.HitGroup{Items: makeSearchAlbums(prefix, 0, 29), NextOffset: next},
			})
		},
		"GET /api/v1/albums/": func(w http.ResponseWriter, r *http.Request) {
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/albums/")
			testkit.Reply(w, http.StatusOK, client.Album{
				ID: id, Storefront: "us", Title: id, ArtistName: "LiSA",
				Tracks: []client.AlbumTrack{{ID: "t1", TrackNumber: 1, Name: "T1"}},
			})
		},
		"POST /api/v1/lookup": func(w http.ResponseWriter, r *http.Request) {
			var req struct{ URL string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.URL == artistURL {
				testkit.Reply(w, http.StatusOK, client.Lookup{Type: "artist", ID: "573943518", Title: "LiSA", ArtistName: "LiSA", ArtistURL: artistURL, Storefront: "us"})
				return
			}
			testkit.Reply(w, http.StatusOK, client.Lookup{Type: "album", ID: "2001", Title: "Other", TrackCount: 8, Storefront: "us"})
		},
		"POST /api/v1/downloads": func(w http.ResponseWriter, r *http.Request) {
			var req domain.DownloadRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			n := submits.Add(1)
			testkit.Reply(w, http.StatusAccepted, domain.BatchSubmitResponse{
				Accepted: len(req.URLs),
				Results:  []domain.SubmitResult{{URL: req.URLs[0], Status: domain.SubmitAccepted, Job: &domain.Job{ID: fmt.Sprintf("j%d", n), Type: "album", Status: domain.JobQueued}}},
			})
		},
	})
	a, th := threadAppOn(t, remoteSettings(), testkit.Client(t, demo.Address, rt), rt)
	a.Screen = ScreenHome
	tt := stillTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	th.Until(func() bool { return a.Store.Loaded && len(a.Store.Server.Accounts) > 0 })

	t.Run("stale-search", func(t *testing.T) {
		defer releaseBeta()
		mustClick(t, tt, fieldLabel)
		tt.Type("alpha")
		th.Until(func() bool {
			tt.Frame()
			return a.Store.Search.Term == "alpha" && a.Store.Search.Status == store.SearchReady
		})
		a.Store.SetOmniText("beta")
		a.Sync()
		tt.Frame()
		th.Drain()
		select {
		case <-betaStarted:
		case <-time.After(testkit.Stall):

			t.Fatal("second search request never arrived")
		}
		for _, k := range []ui.Key{ui.KeyEnter, ui.KeyEnter, ui.KeyDown} {
			tt.Key(0, k)
			tt.Frame()
			if a.searchSel != "" || a.Screen != ScreenHome || !tt.Focused(fieldLabel) || a.Store.Omni.Text != "beta" {
				t.Fatalf("stale key %v: sel=%q screen=%v field=%v text=%q", k, a.searchSel, a.Screen, tt.Focused(fieldLabel), a.Store.Omni.Text)
			}
		}
		releaseBeta()
		th.Until(func() bool {
			tt.Frame()
			return a.Store.Search.Term == "beta" && a.Store.Search.Status == store.SearchReady && !a.Store.Search.Stale
		})
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if a.Screen != ScreenAlbum || a.Store.Search.Album.ID != "beta-1" {
			t.Fatalf("Enter on fresh beta: screen=%v album=%q", a.Screen, a.Store.Search.Album.ID)
		}
	})

	t.Run("direct-artist", func(t *testing.T) {
		a.Store.SetOmniText("")
		a.Store.WantSearch("")
		a.Store.CloseAlbum()
		a.openArtistDirect(artist, "us")
		th.Until(func() bool { return a.Store.Search.Artist.Status == store.SearchReady })
		tt.Advance(time.Second)
		tt.Key(ui.Cmd, ui.KeyL)
		tt.Frame()
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if a.searchSel != "album:Rel-00" || tt.Focused(fieldLabel) || !a.resultsGridFocused() {
			t.Fatalf("Down in direct artist: sel=%q field=%v grid=%v", a.searchSel, tt.Focused(fieldLabel), a.resultsGridFocused())
		}
		tt.Key(ui.Cmd, ui.KeyL)
		a.searchSel = ""
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if strings.Contains(a.Store.Omni.Text, "\n") || a.searchSel != "album:Rel-00" {
			t.Fatalf("Enter in direct artist: text=%q sel=%q", a.Store.Omni.Text, a.searchSel)
		}
		st := a.scrollState("home-artist")
		st.ScrollTo(0, 420)
		tt.Frame()
		mustClick(t, tt, "Rel 15")
		th.Until(func() bool {
			return a.Store.Search.Album.ID == "Rel-15" && a.Store.Search.Album.Status == store.SearchReady
		})
		tt.Advance(time.Second)
		tt.Key(0, ui.KeyEscape)
		tt.Advance(time.Second)
		if a.Screen != ScreenHome || st.Y() != 420 {
			t.Fatalf("Back from album lost artist scroll: screen=%v y=%v", a.Screen, st.Y())
		}
		st.ScrollTo(0, 90)
		tt.Frame()
		mustClick(t, tt, "Singles & EPs")
		th.Until(func() bool {
			return a.Store.Search.Artist.Include == domain.ArtistIncludeSingles && !a.Store.Search.Artist.Switching
		})
		tt.Advance(time.Second)
		if st.Y() != 0 || singlesP2.Load() != 0 {
			t.Fatalf("shelf switch: y=%v singlesP2=%d", st.Y(), singlesP2.Load())
		}
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if a.searchSel != "album:Single-00" || !a.resultsGridFocused() {
			t.Fatalf("Down from shelf pill: sel=%q grid=%v", a.searchSel, a.resultsGridFocused())
		}
		mustClick(t, tt, "Singles & EPs")
		tt.Frame()
		tt.Key(0, ui.KeyUp)
		tt.Frame()
		if !tt.Focused(fieldLabel) {
			t.Fatalf("Up from shelf pill did not focus field")
		}
	})

	t.Run("link-submit", func(t *testing.T) {
		a.Store.OpenArtist("")
		a.Sync()
		tt.Advance(time.Second)
		pasteLinks := func(urls ...string) {
			a.Store.SetOmniText(strings.Join(urls, "\n"))
			a.Sync()
			th.Until(func() bool {
				tt.Frame()
				return len(a.Store.Omni.Links) == len(urls) && !slices.ContainsFunc(a.Store.Omni.Links, func(l *store.Link) bool { return l.State != store.LinkReady })
			})
			tt.Frame()
		}
		for _, tc := range []struct {
			name string
			fire func()
		}{
			{"dock-click", func() { mustClick(t, tt, "Download 1 album") }},
			{"window-cmd-enter", func() {
				tt.Press(ui.Point{X: 1240, Y: 760}, 0)
				tt.Release(ui.Point{X: 1240, Y: 760})
				tt.Frame()
				tt.Key(ui.Cmd, ui.KeyEnter)
			}},
			{"field-cmd-enter", func() { tt.Key(ui.Cmd, ui.KeyL); tt.Frame(); tt.Key(ui.Cmd, ui.KeyEnter) }},
			{"field-single-enter", func() { tt.Key(ui.Cmd, ui.KeyL); tt.Frame(); tt.Key(0, ui.KeyEnter) }},
		} {
			before := submits.Load()
			pasteLinks(albumURL)
			tc.fire()
			tt.Frame()
			th.Until(func() bool { return !a.Store.Omni.Submitting && submits.Load() == before+1 })
			tt.Frame()
			if a.Store.Omni.Text != "" || len(a.Store.Omni.Links) != 0 {
				t.Fatalf("%s did not clear field: text=%q links=%d", tc.name, a.Store.Omni.Text, len(a.Store.Omni.Links))
			}
		}

		pasteLinks(albumURL, artistURL)
		mustClick(t, tt, "Open LiSA")
		th.Until(func() bool { return a.Store.Search.Artist.Status == store.SearchReady })
		tt.Advance(time.Second)
		beforeHidden := submits.Load()
		tt.Key(ui.Cmd, ui.KeyEnter)
		tt.Key(ui.Cmd, ui.KeyL)
		tt.Frame()
		tt.Key(ui.Cmd, ui.KeyEnter)
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if submits.Load() != beforeHidden || len(a.Store.Omni.Links) != 2 || a.Screen != ScreenAlbum {
			t.Fatalf("Artist view submitted hidden links or failed to browse: posts=%d links=%d screen=%v", submits.Load()-beforeHidden, len(a.Store.Omni.Links), a.Screen)
		}
		a.Go(ScreenHome)
		a.Store.OpenArtist("")
		a.Sync()
		tt.Advance(time.Second)
		pasteLinks(albumURL)
		mustClick(t, tt, "Open Other")
		tt.Advance(time.Second)
		tt.Key(ui.Cmd, ui.KeyEnter)
		a.Go(ScreenQueue)
		tt.Advance(time.Second)
		tt.Key(ui.Cmd, ui.KeyEnter)
		a.Go(ScreenHome)
		tabletTT := stillTester(a.View, 720, 800)
		defer tabletTT.Close()
		tabletTT.Frame()
		a.sidebarToggleAction()
		tabletTT.Advance(time.Second)
		tabletTT.Key(ui.Cmd, ui.KeyEnter)
		tabletTT.Frame()
		if submits.Load() != beforeHidden || len(a.Store.Omni.Links) != 1 {
			t.Fatalf("away screen/drawer submitted hidden links: posts=%d links=%d", submits.Load()-beforeHidden, len(a.Store.Omni.Links))
		}
	})
}

func cmpOrDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// Focused search tabs wait for post-layout frame settlement before
// paginating, recover via inline Retry, and still auto-load short first pages.
func TestFocusedGroupPaginationLayoutGate(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	var p2, p3 atomic.Int32
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/search": func(w http.ResponseWriter, r *http.Request) {
			term, off := r.URL.Query().Get("term"), r.URL.Query().Get("offset")
			if term == "short" {
				if off == "3" {
					testkit.Reply(w, http.StatusOK, client.SearchResult{Term: term, Albums: &client.HitGroup{Items: makeSearchAlbums("S", 4, 5)}})
					return
				}
				testkit.Reply(w, http.StatusOK, client.SearchResult{Term: term, Albums: &client.HitGroup{Items: makeSearchAlbums("S", 1, 3), NextOffset: 3}})
				return
			}
			switch off {
			case "", "0":
				testkit.Reply(w, http.StatusOK, client.SearchResult{Term: term, Albums: &client.HitGroup{Items: makeSearchAlbums("G", 1, 36), NextOffset: 36}})
			case "36":
				if p2.Add(1) == 1 {
					http.Error(w, "temporary failure", http.StatusBadGateway)
					return
				}
				testkit.Reply(w, http.StatusOK, client.SearchResult{Term: term, Albums: &client.HitGroup{Items: makeSearchAlbums("G", 37, 71), NextOffset: 71}})
			case "71":
				p3.Add(1)
				testkit.Reply(w, http.StatusOK, client.SearchResult{Term: term, Albums: &client.HitGroup{Items: makeSearchAlbums("G", 72, 75)}})
			}
		},
	})
	a.Screen = ScreenHome
	tt := stillTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	run(func() bool { return a.Store.Loaded && len(a.Store.Server.Accounts) > 0 })
	a.Store.SetOmniText("tall")
	a.Sync()
	run(func() bool {
		tt.Frame()
		return a.Store.Search.Status == store.SearchReady && a.Store.Search.Result != nil
	})
	tt.Frame()

	mustClick(t, tt, "Albums")
	tt.Frame()
	tt.Frame()
	if p2.Load() != 0 || len(a.Store.Search.ShownHits()) != 35 {
		t.Fatalf("at y=0: p2=%d shown=%d, want 0 and 35", p2.Load(), len(a.Store.Search.ShownHits()))
	}
	st := a.scrollState("home-body")
	st.ScrollTo(0, st.MaxY())
	tt.Frame()
	run(func() bool { return a.Store.Search.More["albums"] == store.PageFailed })
	tt.Frame()
	if p2.Load() != 1 || !tt.HasText("Could not load more.") || !tt.HasText("G 36") {
		t.Fatalf("failed page 2: p2=%d retry=%v g36=%v", p2.Load(), tt.HasText("Could not load more."), tt.HasText("G 36"))
	}
	mustClick(t, tt, "Try again")
	run(func() bool {
		return a.Store.Search.More["albums"] == store.PageIdle && len(a.Store.Search.Result.Albums.Items) == 71
	})
	tt.Frame()
	tt.Frame()
	if p3.Load() != 0 || len(a.Store.Search.ShownHits()) != 70 {
		t.Fatalf("after page 2: p3=%d shown=%d, want 0 and 70", p3.Load(), len(a.Store.Search.ShownHits()))
	}
	st.ScrollTo(0, st.MaxY())
	tt.Frame()
	run(func() bool {
		return a.Store.Search.More["albums"] == store.PageIdle && len(a.Store.Search.Result.Albums.Items) == 75
	})
	tt.Frame()
	if p3.Load() != 1 || len(a.Store.Search.ShownHits()) != 75 {
		t.Fatalf("after page 3: p3=%d shown=%d", p3.Load(), len(a.Store.Search.ShownHits()))
	}

	a.Store.SetOmniText("short")
	a.Sync()
	run(func() bool {
		tt.Frame()
		return a.Store.Search.Term == "short" && len(a.Store.Search.Result.Albums.Items) == 5
	})
	tt.Frame()
	if !tt.HasText("S 05") {
		t.Fatalf("short first page did not auto-load: %q", tt.Texts())
	}
}

func TestSuggestionKeysCommitBeforeCatalogDebounce(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/search/suggestions": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, map[string]any{"term": r.URL.Query().Get("term"), "suggestions": []string{"YOAS", "first", "second", "third", "fourth", "fifth", "sixth", "seventh"}})
		},
	})
	a.Screen = ScreenHome
	tt := stillTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	run(func() bool { return a.Store.Loaded })
	a.Store.SetAfter(func(d time.Duration, f func()) {
		// Never release the full search debounce. Committing a completion
		// must start its own read immediately.
		if d < 300*time.Millisecond {
			f()
		}
	})
	if err := tt.Click(fieldLabel); err != nil {
		t.Fatal(err)
	}
	tt.Type("yoas")
	run(func() bool {
		tt.Frame()
		return tt.HasText("third")
	})
	if tt.HasText("YOAS") || tt.HasText("fourth") {
		t.Fatalf("redundant or excess suggestions: %q", tt.Texts())
	}
	edge, ok := tt.Find("Field height")
	first, found := tt.Find("first")
	if !ok || !found || first.Y < edge.Y+edge.H || first.X-edge.X != padTile || first.W != edge.W-2*padTile {
		t.Fatalf("unanchored menu: edge=%+v first=%+v", edge, first)
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.Store.Omni.Text != "second" || !tt.Focused(fieldLabel) || a.Store.Search.Sent.IsZero() {
		t.Fatalf("selection = %q focused=%t sent=%v", a.Store.Omni.Text, tt.Focused(fieldLabel), a.Store.Search.Sent)
	}
	run(func() bool {
		tt.Frame()
		return a.Store.Search.Status == store.SearchReady
	})
	if tt.HasText("first") {
		t.Fatal("committed term reopened the menu")
	}
}

func TestSuggestionsUpdateInPlaceWithSmoothHeightAnimation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var mu sync.Mutex
	replies := map[string][]string{
		"muji":    {"muji", "mujina", "muji bgm"},
		"mujic":   {"mujica", "ave mujica", "ave mujica 顔"},
		"mujica":  {"mujica", "ave mujica", "ave mujica 顔"},
		"mujicaz": {},
		"esc":     {"escape one", "escape two"},
	}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/search/suggestions": func(w http.ResponseWriter, r *http.Request) {
			term := r.URL.Query().Get("term")
			mu.Lock()
			sugs := replies[term]
			mu.Unlock()
			testkit.Reply(w, http.StatusOK, map[string]any{
				"term":        term,
				"storefront":  "us",
				"suggestions": sugs,
			})
		},
	})
	a.Screen = ScreenHome
	a.PageMotion = true
	a.FlatBackdrop = true
	a.EdgeFades = false

	var pending []func()
	a.Store.SetAfter(func(d time.Duration, fn func()) {
		if d < 300*time.Millisecond {
			pending = append(pending, fn)
		}
	})
	flushSuggest := func() {
		fns := pending
		pending = nil
		for _, fn := range fns {
			fn()
		}
	}

	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetScale(2)
	t.Cleanup(tt.Close)
	tt.Frame()
	run(func() bool {
		tt.Frame()
		return a.Store.Loaded
	})

	if err := tt.Click(fieldLabel); err != nil {
		t.Fatal(err)
	}
	tt.Type("muji")
	flushSuggest()
	run(func() bool {
		tt.Frame()
		return tt.HasText("muji bgm")
	})
	// Let open fade settle.
	tt.Advance(240 * time.Millisecond)

	// Highlight a row before typing the next character.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if cur := a.sig.suggestions.Peek(); cur == nil || cur.active.Peek() != 0 {
		t.Fatalf("expected row 0 highlighted before typing, got %+v", cur)
	}

	panelRect := func() (ui.Rect, bool) {
		if !a.suggestionsPanel.Valid() {
			return ui.Rect{}, false
		}
		return a.suggestionsPanel.Bounds(), true
	}
	initialPanel := a.suggestionsPanel
	r2, ok := panelRect()
	if !ok {
		t.Fatal("missing search-suggestions panel")
	}
	wantH2 := suggestionPanelHeight(2)
	wantH3 := suggestionPanelHeight(3)
	if math.Abs(float64(r2.H-wantH2)) > 0.5 {
		t.Fatalf("2-row panel height = %.2f, want %.2f", r2.H, wantH2)
	}

	// 1. Typing "c" (now "mujic") while request is still debouncing must keep
	// the existing panel mounted in place (no disappear/flash) and clear active.
	tt.Type("c")
	tt.Frame()
	if a.sig.suggestions.Peek() == nil {
		t.Fatal("typing cleared suggestions before replacement arrived")
	}
	if a.sig.suggestions.Peek().active.Peek() != -1 {
		t.Fatalf("active highlight was not reset on edit: %d", a.sig.suggestions.Peek().active.Peek())
	}
	if !tt.HasText("muji bgm") {
		t.Fatalf("existing suggestion vanished during debounce: %q", tt.Texts())
	}

	// 2. Delivering 3 suggestions grows height smoothly and monotonically (2 -> 3 rows).
	flushSuggest()
	run(func() bool {
		tt.Frame()
		return tt.HasText("ave mujica 顔")
	})
	prevH := wantH2
	sawMidGrow := false
	for range 16 {
		r, ok := panelRect()
		if !ok {
			t.Fatal("panel disappeared during grow animation")
		}
		if r.H < prevH-0.5 || r.H > wantH3+0.5 {
			t.Fatalf("non-monotonic or overshooting grow height: %.2f (prev=%.2f, target=%.2f)", r.H, prevH, wantH3)
		}
		if r.H > wantH2+1 && r.H < wantH3-1 {
			sawMidGrow = true
		}
		prevH = r.H
		tt.Frame()
	}
	if !sawMidGrow {
		t.Fatal("panel height snapped instead of animating smoothly on grow")
	}
	if r3, ok := panelRect(); !ok || math.Abs(float64(r3.H-wantH3)) > 0.5 {
		t.Fatalf("settled 3-row height = %.2f (ok=%v), want %.2f", r3.H, ok, wantH3)
	}
	if a.suggestionsPanel != initialPanel {
		t.Fatal("search-suggestions panel was remounted during grow update")
	}

	// 3. Typing "a" ("mujica") shrinks height smoothly and monotonically (3 -> 2 rows).
	tt.Type("a")
	tt.Frame()
	if a.sig.suggestions.Peek() == nil {
		t.Fatal("typing cleared suggestions before shrink replacement arrived")
	}
	flushSuggest()
	run(func() bool {
		tt.Frame()
		return !tt.HasText("mujica") || a.sig.suggestions.Peek() != nil && len(a.sig.suggestions.Peek().terms) == 2
	})
	prevH = wantH3
	sawMidShrink := false
	for range 16 {
		r, ok := panelRect()
		if !ok {
			t.Fatal("panel disappeared during shrink animation")
		}
		if r.H > prevH+0.5 || r.H < wantH2-0.5 {
			t.Fatalf("non-monotonic or undershooting shrink height: %.2f (prev=%.2f, target=%.2f)", r.H, prevH, wantH2)
		}
		if r.H < wantH3-1 && r.H > wantH2+1 {
			sawMidShrink = true
		}
		prevH = r.H
		tt.Frame()
	}
	if !sawMidShrink {
		t.Fatal("panel height snapped instead of animating smoothly on shrink")
	}
	if r2End, ok := panelRect(); !ok || math.Abs(float64(r2End.H-wantH2)) > 0.5 {
		t.Fatalf("settled 2-row height = %.2f (ok=%v), want %.2f", r2End.H, ok, wantH2)
	}
	if a.suggestionsPanel != initialPanel {
		t.Fatal("search-suggestions panel was remounted during shrink update")
	}

	// 4. Empty response closes stale suggestions while keeping ZIndex raised
	// throughout fade-out until settled.
	tt.Type("z")
	flushSuggest()
	run(func() bool {
		tt.Frame()
		return a.sig.suggestions.Peek() == nil
	})
	if !a.suggestionsShown() {
		t.Fatal("suggestionsShown dropped to false on frame 0 of fade-out (would drop ZIndex behind tabs)")
	}
	tt.Advance(220 * time.Millisecond)
	if a.suggestionsShown() {
		t.Fatal("suggestionsShown remained true after fade-out settled")
	}
	if _, ok := panelRect(); ok {
		t.Fatal("search-suggestions stayed mounted after fade-out settled")
	}

	// 5. Escape mid-debounce cancels the pending request so menu does not reopen.
	a.clearField()
	tt.Frame()
	if err := tt.Click(fieldLabel); err != nil {
		t.Fatal(err)
	}
	tt.Type("esc")
	tt.Frame()
	a.dismissSuggestions()
	flushSuggest()
	tt.Advance(100 * time.Millisecond)
	if a.sig.suggestions.Peek() != nil || tt.HasText("escape one") {
		t.Fatalf("dismissed in-flight suggestion reopened menu: %q", tt.Texts())
	}
}

func TestChineseIMEComposingDocksSearchesAndSuggests(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/search/suggestions": func(w http.ResponseWriter, r *http.Request) {
			term := r.URL.Query().Get("term")
			switch term {
			case "zhoujielun":
				testkit.Reply(w, http.StatusOK, map[string]any{
					"term":        term,
					"storefront":  "cn",
					"suggestions": []string{"周杰伦", "zhoujielun", "周杰伦演唱会", "周杰伦 live"},
				})
			case "周杰伦":
				testkit.Reply(w, http.StatusOK, map[string]any{
					"term":        term,
					"storefront":  "cn",
					"suggestions": []string{"周杰伦", "周杰伦演唱会", "周杰伦 live", "周杰伦 晴天", "周杰伦 稻香"},
				})
			default:
				testkit.Reply(w, http.StatusOK, map[string]any{
					"term":        term,
					"storefront":  "cn",
					"suggestions": []string{},
				})
			}
		},
		"GET /api/v1/search": func(w http.ResponseWriter, r *http.Request) {
			term := r.URL.Query().Get("term")
			testkit.Reply(w, http.StatusOK, map[string]any{
				"term":       term,
				"storefront": "cn",
				"songs": map[string]any{
					"items": []map[string]any{
						{
							"id":          "jay-1",
							"type":        "song",
							"name":        "晴天 (" + term + ")",
							"url":         "https://music.apple.com/cn/song/qingtian/jay-1",
							"artist_name": "周杰伦",
							"album_name":  "叶惠美",
							"duration_ms": 269000,
						},
					},
				},
			})
		},
	})
	a.Screen = ScreenHome
	tt := stillTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	run(func() bool {
		tt.Frame()
		return a.Store.Loaded
	})

	if err := tt.Click(fieldLabel); err != nil {
		t.Fatal(err)
	}
	fieldBefore, ok := tt.Find(fieldLabel)
	if !ok {
		t.Fatal("missing search field")
	}

	// 1. Typing segmented Pinyin in Chinese IME (before committing) must dock
	// the search bar upward, trigger live catalog search, and show up to 3 suggestions.
	tt.Compose("zhou'jie'lun", 12)
	run(func() bool {
		tt.Advance(20 * time.Millisecond)
		return a.Store.Search.Status == store.SearchReady && tt.HasText("周杰伦演唱会")
	})
	fieldDocked, ok := tt.Find(fieldLabel)
	if !ok || fieldDocked.Y >= fieldBefore.Y-50 {
		t.Fatalf("search field did not dock during IME composition: beforeY=%.1f dockedY=%.1f", fieldBefore.Y, fieldDocked.Y)
	}
	if !tt.HasText("晴天 (zhoujielun)") {
		t.Fatalf("live search results did not appear while composing: %q", tt.Texts())
	}
	if !tt.HasText("周杰伦") || !tt.HasText("周杰伦演唱会") || !tt.HasText("周杰伦 live") {
		t.Fatalf("expected 3 distinct suggestions for IME preedit, got: %q", tt.Texts())
	}

	// 2. Updating preedit to inline Chinese updates suggestions in place and enforces 3-row cap.
	tt.Compose("周杰伦", 3)
	run(func() bool {
		tt.Advance(20 * time.Millisecond)
		return tt.HasText("周杰伦 晴天")
	})
	if tt.HasText("周杰伦 稻香") {
		t.Fatalf("suggestions exceeded 3-row cap: %q", tt.Texts())
	}

	// 3. Clicking a suggestion while still composing commits it cleanly.
	if err := tt.Click("周杰伦 晴天"); err != nil {
		t.Fatalf("click suggestion during composition: %v", err)
	}
	run(func() bool {
		tt.Frame()
		return a.Store.Omni.Text == "周杰伦 晴天" && a.Store.Search.Term == "周杰伦 晴天"
	})
	if a.field.Composing() {
		t.Fatal("composition stayed active after choosing suggestion")
	}

	// 4. Clearing and canceling composition on empty field returns field to center.
	a.clearField()
	tt.Frame()
	if err := tt.Click(fieldLabel); err != nil {
		t.Fatal(err)
	}
	tt.Compose("mijin", 5)
	tt.Frame()
	tt.Compose("", 0)
	tt.Frame()
	fieldReturned, ok := tt.Find(fieldLabel)
	if !ok || math.Abs(float64(fieldReturned.Y-fieldBefore.Y)) > 2 {
		t.Fatalf("field did not return to center after canceling IME: beforeY=%.1f returnedY=%.1f", fieldBefore.Y, fieldReturned.Y)
	}
}
