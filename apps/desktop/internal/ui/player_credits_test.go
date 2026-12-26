//go:build !js

package ui

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func TestNowPlayingCreditsOpenExactCatalogPagesInSongStorefront(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	var searches atomic.Int32
	check := func(r *http.Request) {
		if sf := r.URL.Query().Get("storefront"); sf != "jp" {
			t.Errorf("%s opened in %q", r.URL.Path, sf)
		}
	}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/search": func(w http.ResponseWriter, r *http.Request) {
			searches.Add(1)
			testkit.Reply(w, http.StatusOK, client.SearchResult{})
		},
		"GET /api/v1/artists/573943518/albums": func(w http.ResponseWriter, r *http.Request) {
			check(r)
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{Storefront: "jp", Artist: client.SearchHit{ID: "573943518", Name: "LiSA", Type: "artist"}})
		},
		"GET /api/v1/albums/1538286722": func(w http.ResponseWriter, r *http.Request) {
			check(r)
			testkit.Reply(w, http.StatusOK, client.Album{Storefront: "jp", ID: "1538286722", Title: "LEO-NiNE"})
		},
	})
	a.Store.Search.Term = "previous search"
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	// The same name belongs to more than one artist. Never reuse the last search hit.
	a.Store.Search.Artist.Artist = client.SearchHit{ID: "1102652880", Type: "artist", Name: "LiSA"}
	track := listening.Track{ID: "101", Title: "Track", Artist: "LiSA", Album: "LEO-NiNE", ArtistID: "573943518", AlbumID: "1538286722", Storefront: "jp"}
	p.Begin([]listening.Track{track}, listening.Start{})
	p.Update(listening.Status{ID: track.ID, Playing: true, Position: 12 * time.Second})
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	open := func(label string) {
		t.Helper()
		if err := tt.Click(locales.PlayerNow()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if p.Expanded.Peek() || !p.Playing() || p.State.Peek().Position != 12*time.Second {
			t.Fatalf("link interrupted playback: %+v", p.State.Peek())
		}
	}
	open(track.Artist)
	if a.Screen != ScreenHome || a.Store.Search.Artist.ID != track.ArtistID {
		t.Fatalf("wrong artist %s", a.Store.Search.Artist.ID)
	}
	run(func() bool { return a.Store.Search.Artist.Status == store.SearchReady })
	tt.Frame()
	open(track.Album)
	if a.Screen != ScreenAlbum || a.Store.Search.Album.ID != track.AlbumID {
		t.Fatalf("wrong album %s", a.Store.Search.Album.ID)
	}
	run(func() bool { return a.Store.Search.Album.Status == store.SearchReady })
	if searches.Load() != 0 || a.Store.Search.Term != "previous search" {
		t.Fatal("player navigation replaced the existing search")
	}
}

func TestNowPlayingRejectsLateSongCredits(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	synctest.Test(t, func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		p := NewPlayback()
		p.Available.Set(true)
		a.Player = p
		a.Store.Config.Values = map[string]any{"catalog": map[string]any{"motion_artwork_enabled": false}}
		started := make(chan context.Context, 1)
		p.SongCredits = func(ctx context.Context, track listening.Track) listening.Track {
			started <- ctx
			<-ctx.Done()
			track.AlbumID = "444"
			return track
		}
		p.Begin([]listening.Track{{ID: "101", Title: "First", Album: "No ID", Storefront: "jp"}, {ID: "102", Title: "Second", Album: "New", Artist: "New artist", ArtistID: "200", AlbumID: "333", Storefront: "us"}}, listening.Start{})
		p.Expanded.Set(true)
		tt := stillTester(a.View, 1100, 720)
		defer tt.Close()
		tt.Frame()
		var first context.Context
		select {
		case first = <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("cover opt-out suppressed link lookup")
		}
		if _, ok := tt.AccessByRole(ui.RoleLink, "No ID"); ok {
			t.Fatal("unknown album linked by name")
		}
		p.Update(listening.Status{Index: 1, ID: "102"})
		tt.Frame()
		if first.Err() == nil {
			t.Fatal("skip did not cancel the old song lookup")
		}
		synctest.Wait()
		tt.Advance(time.Second)
		if _, ok := tt.AccessByRole(ui.RoleLink, "New"); !ok {
			t.Fatal("a late response replaced the current album")
		}
		if err := tt.Click("New"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.Screen != ScreenAlbum || a.Store.Search.Album.ID != "333" {
			t.Fatalf("late lookup changed album link: screen=%v album=%q", a.Screen, a.Store.Search.Album.ID)
		}
	})
}

func TestNowPlayingCreditsDoNotUnderlineOnPointerExpand(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name     string
		artistID string
		first    string
	}{
		{name: "album-first", artistID: "", first: "Burning"},
		{name: "artist-first", artistID: "573943518", first: "Hitsujibungaku"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			a.Art = nil
			p := NewPlayback()
			p.Available.Set(true)
			a.Player = p
			track := listening.Track{
				ID: "101", Title: "Burning (Anime ver.)",
				Artist: "Hitsujibungaku", ArtistID: tc.artistID,
				Album: "Burning - EP", AlbumID: "1538286722",
				Storefront: "jp",
			}
			p.Begin([]listening.Track{track}, listening.Start{})
			p.Update(listening.Status{ID: track.ID, Playing: true, Duration: time.Minute})
			tt := stillTester(a.View, 1280, 800)
			defer tt.Close()
			tt.SetScale(1)
			tt.Frame()

			if err := tt.Click(locales.PlayerNow()); err != nil {
				t.Fatal(err)
			}
			// Move pointer away from credits so hover does not interfere.
			tt.MoveTo(ui.Point{X: 12, Y: 12})
			tt.Frame()

			linkRect, ok := tt.Find(tc.first)
			if !ok {
				t.Fatalf("missing credit link %q", tc.first)
			}
			afterOpen := testImage(t, tt)

			// Clicking empty backdrop blurs the modal's initial focus target.
			tt.ClickAt(ui.Point{X: 12, Y: 12})
			tt.Frame()
			afterBlur := testImage(t, tt)

			if diff := regionDiffPixels(t, afterOpen, afterBlur, linkRect); diff != 0 {
				t.Errorf("%q changed by %d px after clicking elsewhere (stuck underline on modal focus)", tc.first, diff)
			}

			// Hovering the link must still highlight and underline it, then restore on leave.
			if err := tt.Hover(tc.first); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			afterHover := testImage(t, tt)
			if diff := regionDiffPixels(t, afterBlur, afterHover, linkRect); diff == 0 {
				t.Errorf("%q did not highlight/underline on hover", tc.first)
			}
			tt.MoveTo(ui.Point{X: 12, Y: 12})
			tt.Frame()
			afterLeave := testImage(t, tt)
			if diff := regionDiffPixels(t, afterBlur, afterLeave, linkRect); diff != 0 {
				t.Errorf("%q did not clear hover state after pointer left (%d px diff)", tc.first, diff)
			}

			// Keyboard focus (FocusVisible) must still show the underline.
			if err := tt.Focus(tc.first); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			afterKeyFocus := testImage(t, tt)
			inner := ui.Rect{X: linkRect.X + 4, Y: linkRect.Y + 4, W: max(1, linkRect.W-8), H: max(1, linkRect.H-6)}
			if diff := regionDiffPixels(t, afterBlur, afterKeyFocus, inner); diff == 0 {
				t.Errorf("%q did not underline on keyboard focus", tc.first)
			}

			// Collapsing back to the mini player via pointer must not leave the stop icon stuck visible.
			if err := tt.Click(locales.PlayerCollapse()); err != nil {
				t.Fatal(err)
			}
			tt.MoveTo(ui.Point{X: 600, Y: 400})
			tt.Frame()
			stopRect, ok := tt.Find(locales.PlayerStop())
			if !ok {
				t.Fatal("missing mini player stop button")
			}
			afterCollapse := testImage(t, tt)
			tt.ClickAt(ui.Point{X: 600, Y: 400})
			tt.Frame()
			afterMiniBlur := testImage(t, tt)
			if diff := regionDiffPixels(t, afterCollapse, afterMiniBlur, stopRect); diff != 0 {
				t.Errorf("mini player stop button stayed visible by %d px after collapsing fullscreen player", diff)
			}
			if err := tt.Focus(locales.PlayerStop()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			afterStopFocus := testImage(t, tt)
			if diff := regionDiffPixels(t, afterMiniBlur, afterStopFocus, stopRect); diff == 0 {
				t.Errorf("mini player stop button did not appear on keyboard focus")
			}
		})
	}
}

func TestNowPlayingSplitsMultipleCreditedArtists(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	credits := []ampapi.ArtistCredit{{ID: "11", Name: "A & B"}, {ID: "22", Name: "C"}}
	var opened []string
	var creditCalls atomic.Int32
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/artists/11/albums": func(w http.ResponseWriter, r *http.Request) {
			opened = append(opened, "11:"+r.URL.Query().Get("storefront"))
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{Storefront: "jp", Artist: client.SearchHit{ID: "11", Name: "A & B", Type: "artist"}})
		},
		"GET /api/v1/artists/22/albums": func(w http.ResponseWriter, r *http.Request) {
			opened = append(opened, "22:"+r.URL.Query().Get("storefront"))
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{Storefront: "jp", Artist: client.SearchHit{ID: "22", Name: "C", Type: "artist"}})
		},
	})
	p := NewPlayback()
	p.Available.Set(true)
	p.SongCredits = func(_ context.Context, tr listening.Track) listening.Track {
		creditCalls.Add(1)
		tr.ArtistCredits = credits
		return tr
	}
	a.Player = p
	// Even with primary ArtistID set, missing ArtistCredits must still resolve.
	track := listening.Track{
		ID: "101", Title: "Collab",
		Artist: "A & B & C", ArtistID: "11",
		Album: "Shared Album", AlbumID: "1538286722",
		Storefront: "jp",
	}
	p.Begin([]listening.Track{track}, listening.Start{})
	p.Update(listening.Status{ID: track.ID, Playing: true, Position: 5 * time.Second})
	p.Expanded.Set(true)

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	waitForSplit := func() {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			tt.Frame()
			if _, ok := tt.AccessByRole(ui.RoleLink, "C"); ok {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("expanded player did not split credits (calls=%d)", creditCalls.Load())
			}
		}
	}
	waitForSplit()
	if _, ok := tt.AccessByRole(ui.RoleLink, " & "); ok {
		t.Fatal("separator became a clickable link")
	}
	if err := tt.Click("A & B"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if p.Expanded.Peek() || !p.Playing() || a.Screen != ScreenHome || a.Store.Search.Artist.ID != "11" {
		t.Fatalf("first artist link failed: screen=%v artist=%s expanded=%v playing=%v", a.Screen, a.Store.Search.Artist.ID, p.Expanded.Peek(), p.Playing())
	}
	run(func() bool { return a.Store.Search.Artist.Status == store.SearchReady })

	p.Expanded.Set(true)
	waitForSplit()
	if err := tt.Click("C"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if p.Expanded.Peek() || !p.Playing() || a.Screen != ScreenHome || a.Store.Search.Artist.ID != "22" {
		t.Fatalf("second artist link failed: screen=%v artist=%s expanded=%v playing=%v", a.Screen, a.Store.Search.Artist.ID, p.Expanded.Peek(), p.Playing())
	}
	run(func() bool { return a.Store.Search.Artist.Status == store.SearchReady })
	if len(opened) != 2 || opened[0] != "11:jp" || opened[1] != "22:jp" {
		t.Fatalf("opened artists = %v, want [11:jp 22:jp]", opened)
	}
}

func TestVideoDeckAndNotchSplitMultipleCreditedArtists(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	credits := []ampapi.ArtistCredit{{ID: "11", Name: "A & B"}, {ID: "22", Name: "C"}}
	t.Run("video-deck", func(t *testing.T) {
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"GET /api/v1/artists/22/albums": func(w http.ResponseWriter, r *http.Request) {
				testkit.Reply(w, http.StatusOK, client.ArtistAlbums{Storefront: "jp", Artist: client.SearchHit{ID: "22", Name: "C", Type: "artist"}})
			},
		})
		p := NewPlayback()
		p.Available.Set(true)
		a.Player = p
		mv := listening.Track{
			ID: "901", Title: "Duet MV", Artist: "A & B & C", ArtistID: "11",
			ArtistCredits: credits, Storefront: "jp", IsVideo: true,
		}
		p.Begin([]listening.Track{mv}, listening.Start{})
		p.Update(listening.Status{ID: mv.ID, Playing: false, Duration: time.Minute})
		p.Expanded.Set(true)
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleLink, "A & B"); !ok {
			t.Fatal("video deck missing first artist link")
		}
		if _, ok := tt.AccessByRole(ui.RoleLink, "C"); !ok {
			t.Fatal("video deck missing second artist link")
		}
		if err := tt.Click("C"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if p.Expanded.Peek() || a.Screen != ScreenHome || a.Store.Search.Artist.ID != "22" {
			t.Fatalf("video deck second artist opened %s (screen=%v)", a.Store.Search.Artist.ID, a.Screen)
		}
		run(func() bool { return a.Store.Search.Artist.Status == store.SearchReady })
	})
	t.Run("notch", func(t *testing.T) {
		settings := mode.DefaultSettings()
		settings.NotchPlayer = true
		settings.NotchActivity = true
		a, _ := newTestApp(settings)
		p := NewPlayback()
		p.Available.Set(true)
		p.NotchAvailable = true
		a.Player = p
		track := listening.Track{
			ID: "101", Title: "Collab", Artist: "A & B & C", ArtistID: "11",
			ArtistCredits: credits, Storefront: "jp",
		}
		p.Begin([]listening.Track{track}, listening.Start{})
		p.Update(listening.Status{ID: track.ID, Playing: true, Duration: time.Minute})
		n := &NotchState{W0: 185, H0: 32, Real: true, Open: true, Activity: true, OnOpenMain: func(bool) {}}
		tt := stillTester(func() { a.NotchView(n) }, NotchFullW, NotchFullH)
		defer tt.Close()
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleLink, "A & B"); !ok {
			t.Fatal("notch missing first artist link")
		}
		if _, ok := tt.AccessByRole(ui.RoleLink, "C"); !ok {
			t.Fatal("notch missing second artist link")
		}
		if err := tt.Click("C"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.Store.Search.Artist.ID != "22" || a.Store.Search.Artist.Storefront != "jp" {
			t.Fatalf("notch second artist opened %s in %s", a.Store.Search.Artist.ID, a.Store.Search.Artist.Storefront)
		}
	})
}

func TestJobBylineResolvesMusicVideoArtistCredits(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	credits := []client.ArtistCredit{{ID: "11", Name: "A & B"}, {ID: "22", Name: "C"}}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"POST /api/v1/lookup": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.Lookup{
				Type: "music-video", ID: "901", Storefront: "jp",
				ArtistName: "A & B & C", ArtistCredits: credits,
			})
		},
	})
	a.PageMotion = false
	a.Screen = ScreenQueue
	run(func() bool { return a.Store.Loaded })
	j := &store.Job{Job: domain.Job{
		ID: "j-mv", Type: "music-video", ResourceKind: domain.ResourceMusicVideo, ResourceID: "901",
		Input: "https://music.apple.com/jp/music-video/duet/901", Storefront: "jp",
		Title: "Duet MV", ArtistName: "A & B & C", Status: domain.JobRunning,
	}}
	a.Store.Jobs = []*store.Job{j}
	a.Sync()
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	waitForArtistLink(t, tt, "Open C")
	if _, ok := tt.AccessByRole(ui.RoleLink, "Open A & B"); !ok {
		t.Fatal("music video queue hero missing first artist link")
	}
}

func TestPlayerSingleCreditAliasPreservesDisplayTextAndOpensArtist(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	const (
		display    = "B KOMACHI RUBY(CV: YURIE IGOMA), ARIMA KANA(CV: MEGUMI HAN), MEMCHO (CV: RUMI OKUBO)"
		artistID   = "1772823618"
		artistName = "B小町"
	)
	credits := []ampapi.ArtistCredit{{ID: artistID, Name: artistName}}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/artists/" + artistID + "/albums": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
				Storefront: "cn",
				Artist:     client.SearchHit{ID: artistID, Name: artistName, Type: "artist"},
			})
		},
	})
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	track := listening.Track{
		ID: "1866463538", Title: "Revenge of B",
		Artist: display, ArtistID: artistID, ArtistCredits: credits,
		Album: `Song from Tv Series "【Oshi No Ko】 " Vol.5`, AlbumID: "1866463537",
		Storefront: "cn",
	}
	p.Begin([]listening.Track{track}, listening.Start{})
	p.Update(listening.Status{ID: track.ID, Playing: true, Duration: time.Minute})
	p.Expanded.Set(true)

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	if _, ok := tt.Find(display); !ok {
		t.Fatalf("player did not preserve display artist name %q in %q", display, tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleLink, artistName); !ok {
		t.Fatalf("player missing artist link for %q", artistName)
	}
	if err := tt.Click(artistName); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.Screen != ScreenHome || a.Store.Search.Artist.ID != artistID || a.Store.Search.Artist.Artist.Name != artistName {
		t.Fatalf("opened %q (%s) on screen %v", a.Store.Search.Artist.Artist.Name, a.Store.Search.Artist.ID, a.Screen)
	}
	run(func() bool { return a.Store.Search.Artist.Status == store.SearchReady })
}
