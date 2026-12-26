package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/internal/client"
)

func TestSearchGridLastAlbumAfterResize(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Art.Pause()
	a.Screen = ScreenHome
	a.PageMotion = false
	albums := make([]client.SearchHit, 300)
	for i := range albums {
		albums[i] = client.SearchHit{Type: "album", ID: fmt.Sprint(i + 1), Name: fmt.Sprintf("Album %03d", i+1), URL: fmt.Sprintf("https://music.apple.com/jp/album/a/%d", i+1)}
	}
	a.Store.SetOmniText("band")
	a.Store.WantSearch("band")
	q := &a.Store.Search
	q.Term, q.Focus, q.Status = "band", "albums", store.SearchReady
	q.Result = &client.SearchResult{Albums: &client.HitGroup{Items: albums}}
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetScale(1)
	stepFrames(tt, 5, 16*time.Millisecond)
	st := a.scrollState("home-body")
	// Include both a narrower row with the same column count and a
	// transition between four and five columns.
	for _, width := range []float32{1280, 1180, 1090, 1180, 1280} {
		st.ScrollTo(0, 0)
		tt.Resize(width, 800)
		stepFrames(tt, 4, 16*time.Millisecond)
		st.ScrollTo(0, st.MaxY())
		stepFrames(tt, 4, 16*time.Millisecond)
		if r, ok := tt.Find("Album 300"); !ok || r.Y < 0 || r.Y+r.H > 800 {
			t.Fatalf("width %.0f, last album bounds %v, mounted %t", width, r, ok)
		}
		if n := countUniqueMountedPrefix(tt, "Album "); n > 75 {
			t.Fatalf("width %.0f mounted %d albums at the bottom", width, n)
		}
	}
	st.ScrollTo(0, 0)
	a.enterResults(false)
	tt.Frame()
	tt.Key(0, ui.KeyEnd)
	stepFrames(tt, 4, 16*time.Millisecond)
	if r, ok := tt.Find("Album 300"); !ok || r.Y < 0 || r.Y+r.H > 800 {
		t.Fatalf("End after resize: last album bounds %v, mounted %t", r, ok)
	}
	tt.Key(0, ui.KeyEnter)
	if a.Screen != ScreenAlbum || q.Album.ID != "300" {
		t.Fatalf("Enter after resize opened screen %v, album %q", a.Screen, q.Album.ID)
	}
	assertZeroDiagnostics(t, tt, "resize-search-grid")
}

func TestArtistGridFirstFrameClick(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := gridSearchApp(7, 0, 0, 1)
	defer tt.Close()
	q := &a.Store.Search
	q.Artist = store.ArtistPages{
		ID: "Artist-0", Artist: q.Result.Artists.Items[0],
		Status: store.SearchReady, Albums: *q.Result.Albums,
	}
	a.Sync()
	tt.Frame()
	// The second row must have live hit targets before the next layout.
	if err := tt.Click("Album 6"); err != nil {
		t.Fatal(err)
	}
	if a.Screen != ScreenAlbum || q.Album.ID != "Album-6" {
		t.Fatalf("first frame click opened screen %v, album %q", a.Screen, q.Album.ID)
	}
}
