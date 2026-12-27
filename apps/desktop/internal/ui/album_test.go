package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// searchApp is home showing albums for "elma": many, so the results scroll,
// the first in the library through job done.
func searchApp(t *testing.T) (*App, []client.SearchHit) {
	t.Helper()
	a, _ := newTestApp(remoteSettings())
	s := a.Store
	s.SetOmniText("elma")
	s.WantSearch("elma")
	var albums []client.SearchHit
	for i := range 30 {
		albums = append(albums, client.SearchHit{Type: "album", ID: fmt.Sprint(100 + i), Name: fmt.Sprintf("Album %d", i), ArtistName: "Yorushika", TrackCount: 3,
			URL: fmt.Sprintf("https://music.apple.com/cn/album/x/%d", 100+i)})
	}
	albums[0].Resource = &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "100", State: domain.RecordComplete, TracksDone: 3, TracksWanted: 3, WantedAll: true}

	s.Search.Result = &client.SearchResult{Albums: &client.HitGroup{Items: albums}}
	s.Search.Status = store.SearchReady
	a.Screen = ScreenHome
	return a, albums
}

func TestAlbumTileHasOneControl(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, albums := searchApp(t)
	tt := ui.NewTester(a.View, 1280, 800)
	if _, ok := tt.Find("Album 0 is in your library: download again"); !ok {
		t.Errorf("no library control on the downloaded album")
	}
	if _, ok := tt.Find("In your library"); ok {
		t.Errorf("the downloaded album still has a badge besides its control")
	}
	// Another album's download shows only while pointed at.
	if _, ok := tt.Find("Download Album 1"); ok {
		t.Errorf("an album not downloaded shows its download at rest")
	}
	r, ok := tt.Find("Album 1")
	if !ok {
		t.Fatalf("no tile for %s: %q", albums[1].Name, tt.Texts())
	}
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("Download Album 1"); !ok {
		t.Errorf("pointing at an album does not show its download")
	}
}

func TestAlbumOpensFromSearchAndBackReturnsThere(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, albums := searchApp(t)
	s := a.Store
	// The overview holds a row of them; the Albums tab scrolls.
	s.FocusGroup("albums")
	tt := ui.NewTester(a.View, 1280, 800)
	home := a.scrolls["home-body"]
	if home == nil || home.MaxY() < 400 {
		t.Fatalf("the results do not scroll: %+v", home)
	}
	home.ScrollTo(0, 400)
	tt.Frame()
	// A downloaded album opens its page, not its job.
	a.OpenAlbum(albums[0])
	tt.Frame()
	if a.Screen != ScreenAlbum || !tt.HasText("Results") {
		t.Fatalf("screen %v, texts %q", a.Screen, tt.Texts())
	}
	p := &s.Search.Album
	p.Status, p.Album = store.SearchReady, client.Album{ID: "100", Title: "Album 0", ArtistName: "Yorushika", DiscCount: 2, Tracks: []client.AlbumTrack{
		{ID: "t1", DiscNumber: 1, TrackNumber: 1, Name: "First Song", DurationMS: 200_000},
		{ID: "t2", DiscNumber: 2, TrackNumber: 1, Name: "Second Song", ArtistName: "Yorushika & suis", DurationMS: 61_000, ContentRating: "explicit"},
	}}
	a.Sync()
	tt.Frame()
	for _, want := range []string{"Album 0", "Download again", "DISC 1", "DISC 2", "First Song", "Second Song", "Yorushika & suis", "3:20", "1:01", "ALBUM"} {
		if !tt.HasText(want) {
			t.Errorf("no %q on the album page: %q", want, tt.Texts())
		}
	}
	// A whole record with no run in the store shows what it made, in the
	// figures a finished run has, and no pill for being in the library.
	for _, want := range []string{"SIZE", "ELAPSED", "REGION", "TRACKS"} {
		if !tt.HasText(want) {
			t.Errorf("no %q for a whole record with no run in the store", want)
		}
	}
	if tt.HasText("In your library") {
		t.Errorf("a pill says the record is in the library: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.Screen != ScreenHome || s.Omni.Text != "elma" || a.searchSel != store.HitKey(albums[0]) {
		t.Fatalf("Back to search: screen %v text %q chosen %q", a.Screen, s.Omni.Text, a.searchSel)
	}
	tt.Frame()
	if !tt.HasText("Album 19") || home.Y() != 400 {
		t.Errorf("the results came back at %v, want 400: %q", home.Y(), tt.Texts())
	}
	if !tt.Focused("Paste links or search Apple Music") {
		t.Errorf("Back to search left the keyboard out of the field")
	}
}

func TestSidebarLightsWhereAPageOpened(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, albums := searchApp(t)
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Completed: 2, Total: 2},
		Downloads: []domain.Job{
			{ID: "from-album", Type: "album", Status: domain.JobCompleted, Title: "First download"},
			{ID: "from-queue", Type: "album", Status: domain.JobCompleted, Title: "Second download"},
		},
	})
	a.OpenAlbum(albums[0])
	if a.Screen != ScreenAlbum || a.Store.Search.Album.ID != albums[0].ID {
		t.Fatalf("search opened screen=%v album=%q", a.Screen, a.Store.Search.Album.ID)
	}
	if got := a.navScreen(); got != ScreenHome {
		t.Errorf("album opened from search lights %v", got)
	}
	openJob := func(id string) {
		t.Helper()
		a.OpenJob(id)
		if j := a.Store.Detail(); a.Screen != ScreenAlbum || j == nil || j.ID != id {
			t.Fatalf("opening %q showed screen=%v job=%q", id, a.Screen, a.Store.DetailID)
		}
	}
	openJob("from-album")
	if got := a.navScreen(); got != ScreenHome {
		t.Errorf("job opened from an album lights %v", got)
	}
	a.Go(ScreenQueue)
	openJob("from-queue")
	if got := a.navScreen(); got != ScreenQueue {
		t.Errorf("job opened from the queue lights %v", got)
	}
	a.Go(ScreenSettings)
	if got := a.navScreen(); got != ScreenSettings {
		t.Errorf("settings lights %v", got)
	}
}

func TestBackFromTheLibraryNamesTheLibrary(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Go(ScreenLibrary)
	a.OpenJob("j")
	if a.backLabel() != "Library" || a.navScreen() != ScreenLibrary {
		t.Errorf("from the library, Back says %q and the sidebar lights %v", a.backLabel(), a.navScreen())
	}
	a.Back()
	if a.Screen != ScreenLibrary {
		t.Errorf("Back from a page opened in the library shows %v", a.Screen)
	}
}

func TestBackFromAJobReturnsWhereItOpened(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Go(ScreenQueue)
	a.OpenJob("j")
	if a.backLabel() != "Queue" {
		t.Errorf("from the queue, Back says %q", a.backLabel())
	}
	a.Back()
	if a.Screen != ScreenQueue {
		t.Errorf("Back from a job opened in the queue shows %v", a.Screen)
	}
	a.Go(ScreenHome)
	a.Store.SetOmniText("yorushika")
	a.Store.WantSearch("yorushika")
	a.OpenJob("j")
	if a.backLabel() != "Results" {
		t.Errorf("from the search, Back says %q", a.backLabel())
	}
	a.Back()
	if a.Screen != ScreenHome {
		t.Errorf("Back from a job opened in the search shows %v", a.Screen)
	}
	// A job opened from a notification while setup shows leaves setup
	// behind: Back goes to the queue, which the sidebar lights.
	a.OpenSetup("")
	a.OpenJob("j")
	if a.backLabel() != "Queue" || a.navScreen() != ScreenQueue {
		t.Errorf("from setup, Back says %q and the sidebar lights %v", a.backLabel(), a.navScreen())
	}
	a.Back()
	if a.Screen != ScreenQueue {
		t.Errorf("Back from a job opened over setup shows %v", a.Screen)
	}
}

func TestReturnOpensAnAlbum(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, albums := searchApp(t)
	a.searchSel = store.HitKey(albums[3])
	a.actOnHit()
	if a.Screen != ScreenAlbum || a.Store.Search.Album.ID != albums[3].ID {
		t.Errorf("Return on an album: screen %v album %q", a.Screen, a.Store.Search.Album.ID)
	}
	if len(a.Store.Search.Starting) != 0 {
		t.Errorf("Return on an album started a download")
	}
}

// An album whose record holds only a song added on its own is not in the
// library: its tile offers the rest, and Download adds the whole album
// without asking to replace anything.
func TestAlbumOfOneDownloadedSongOffersTheRest(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, albums := searchApp(t)
	albums[1].Resource = &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "101", State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1}
	a.Store.Search.Result.Albums.Items[1] = albums[1]
	tt := ui.NewTester(a.View, 1280, 800)
	if mark, _ := a.Store.HitMark(albums[1]); mark != store.MarkPartial {
		t.Fatalf("mark of the one-song album = %v, want partial", mark)
	}
	if _, ok := tt.Find("Album 1: 1 of 3 tracks downloaded, download the rest"); !ok {
		t.Errorf("no partial control on the one-song album: %q", tt.Texts())
	}
	if _, ok := tt.Find("Album 1 is in your library: download again"); ok {
		t.Error("the one-song album reads as in the library")
	}
	a.download(albums[1])
	if a.asking != nil {
		t.Errorf("Download asked %+v, want the album sent as it is", *a.asking)
	}
	if _, on := a.Store.Search.Starting[store.HitKey(albums[1])]; !on {
		t.Error("Download did not send the album")
	}
	// A record of every track of the album is in the library.
	albums[2].Resource = &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "102", State: domain.RecordComplete, TracksDone: 3, TracksWanted: 3}
	if mark, _ := a.Store.HitMark(albums[2]); mark != store.MarkDone {
		t.Errorf("mark of an album whose songs are all downloaded = %v, want done", mark)
	}
}

// A playlist found by search opens its page, as an album does, with its
// songs in its own order, each by its artist, under the playlist's name.
func TestAPlaylistOpensItsPageWithItsSongs(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	a.Screen, a.PageMotion = ScreenHome, false
	tt := ui.NewTester(a.View, 1280, 800)
	s := a.Store
	s.SetOmniText("Glass and Neon")
	tt.Frame()
	run(func() bool { tt.Frame(); return s.Search.Status == store.SearchReady })
	s.FocusGroup("playlists")
	tt.Frame()
	if err := tt.Click("Glass and Neon"); err != nil {
		t.Fatalf("no playlist tile: %v, %q", err, tt.Texts())
	}
	tt.Frame()
	if a.Screen != ScreenAlbum {
		t.Fatalf("clicking the playlist left the screen at %v", a.Screen)
	}
	p := &s.Search.Album
	run(func() bool { tt.Frame(); return p.Status == store.SearchReady })
	tt.Frame()
	if p.Kind() != domain.ResourcePlaylist || p.ID != "pl.demo0001" {
		t.Fatalf("the page shows %s %q", p.Kind(), p.ID)
	}
	// The demo's playlist takes two songs from each of its eight albums,
	// its cover's (Glass Weather) first.
	for _, want := range []string{"PLAYLIST", "ARTISTS", "LENGTH", "REGION", "TRACKS", "16"} {
		if !tt.HasText(want) {
			t.Errorf("no %q on the playlist's head: %q", want, tt.Texts())
		}
	}
	for _, name := range []string{"Glass Weather", "Paper Satellites", "Tidal Rooms"} {
		if !tt.HasText(name) {
			t.Errorf("song %q is not listed: %q", name, tt.Texts())
		}
	}
}

func TestAlbumTileDownloadControlHidesAfterPointerOpenAndBack(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, albums := searchApp(t)
	a.PageMotion = true
	tt := ui.NewTester(a.View, 1280, 800)

	settle := func() {
		for range 25 {
			tt.Advance(30 * time.Millisecond)
		}
		tt.Frame()
	}

	r, ok := tt.Find("Album 1")
	if !ok {
		t.Fatalf("no tile for %s: %q", albums[1].Name, tt.Texts())
	}
	// Hovering shows the download control.
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	settle()
	if _, ok := tt.Find("Download Album 1"); !ok {
		t.Fatalf("pointing at Album 1 did not show its download control")
	}

	// Open the album with a pointer click, then return via the Back button.
	if err := tt.Click("Album 1"); err != nil {
		t.Fatalf("click Album 1: %v", err)
	}
	settle()
	if a.Screen != ScreenAlbum {
		t.Fatalf("screen after clicking Album 1 = %v, want ScreenAlbum", a.Screen)
	}
	if err := tt.Click("Results"); err != nil {
		t.Fatalf("click Results back button: %v", err)
	}
	tt.MoveTo(ui.Point{X: 10, Y: 10})
	settle()

	if a.Screen != ScreenHome {
		t.Fatalf("screen after Back = %v, want ScreenHome", a.Screen)
	}
	if a.searchSel != store.HitKey(albums[1]) || a.searchKeyed {
		t.Fatalf("post-Back selection = (%q, keyed=%v), want (%q, keyed=false)", a.searchSel, a.searchKeyed, store.HitKey(albums[1]))
	}
	if _, ok := tt.Find("Download Album 1"); ok {
		t.Fatalf("download control stayed visible on Album 1 after pointer Back without hover")
	}

	// Re-hovering shows the control again and leaving hides it.
	r, ok = tt.Find("Album 1")
	if !ok {
		t.Fatalf("missing Album 1 after Back")
	}
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	settle()
	if _, ok := tt.Find("Download Album 1"); !ok {
		t.Fatalf("re-hovering Album 1 did not show its download control")
	}
	tt.MoveTo(ui.Point{X: 10, Y: 10})
	settle()
	if _, ok := tt.Find("Download Album 1"); ok {
		t.Fatalf("download control stayed visible after leaving Album 1")
	}

	// Keyboard selection still reveals the control while focused and hides it
	// once keyboard focus leaves the results grid.
	tt.Key(0, ui.KeyDown)
	settle()
	if a.searchSel != store.HitKey(albums[1]) || !a.searchKeyed {
		t.Fatalf("KeyDown selection = (%q, keyed=%v), want (%q, keyed=true)", a.searchSel, a.searchKeyed, store.HitKey(albums[1]))
	}
	if _, ok := tt.Find("Download Album 1"); !ok {
		t.Fatalf("keyboard-focused Album 1 did not show its download control")
	}
	tt.Key(0, ui.KeyTab)
	settle()
	if a.searchKeyed {
		t.Fatalf("Tab did not clear searchKeyed")
	}
	if _, ok := tt.Find("Download Album 1"); ok {
		t.Fatalf("download control stayed visible after Tab moved keyboard focus off Album 1")
	}
}
