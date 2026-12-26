package ui

import (
	"bytes"
	"image"
	"net/http"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	playerui "amdl/apps/desktop/internal/ui/player"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func TestAppleLibraryPlaysWithoutOpeningDetails(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"albums", "playlists", "songs"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			a, run := demoApp(t)
			a.Art = nil // Keep async cover loads out of button pixel comparisons.
			p := NewPlayback()
			a.Player = p
			starts := 0
			p.Play = func(q []listening.Track, start listening.Start) {
				starts++
				p.Begin(q, start)
			}
			var command string
			p.Send = func(action string, _ float64) { command = action }
			run(func() bool { return a.Store.Loaded })
			a.Go(ScreenLibrary)
			a.AppleKind(kind)
			tt := stillTester(a.View, 1280, 800)
			defer tt.Close()
			run(func() bool { return a.Store.Library.AppleStatus == store.SearchReady })
			tt.Frame()
			item := a.Store.Library.Apple.Items[0]
			label := locales.PlayerPlayAll()
			if kind == "songs" {
				label = locales.PlayerPlay()
			}
			pointAt(t, tt, item.Name)
			if _, ok := tt.Find(label); ok {
				t.Fatal("play offered without a player backend")
			}
			p.Available.Set(true)
			tt.Frame()
			pointAt(t, tt, item.Name)
			play, ok := tt.Find(label)
			if !ok {
				t.Fatalf("no play button on %s", item.Name)
			}
			if kind != "songs" {
				cover, _ := tt.Find(item.Name)
				if play.Center().X >= cover.Center().X || play.Center().Y <= cover.Center().Y {
					t.Fatalf("play is not in the lower-left corner: %v on %v", play, cover)
				}
			}
			away := ui.Point{X: 10, Y: 400}
			tt.MoveTo(away)
			tt.Advance(300 * time.Millisecond)
			bounds := image.Rect(int(play.X)-2, int(play.Y)-2, int(play.X+play.W)+2, int(play.Y+play.H)+2)
			rest := captureForPixelCheck(t, tt, bounds)
			tt.MoveTo(play.Center())
			tt.Advance(300 * time.Millisecond)
			hover := captureForPixelCheck(t, tt, bounds)
			tt.ClickAt(play.Center())
			if !p.Active() || p.Current().Cover != item.ArtworkURL || !p.State.Peek().Loading {
				t.Fatalf("click did not select %s before network delivery: %+v", item.Name, p.Current())
			}
			run(func() bool { return starts > 0 || a.Store.Notice.Error })
			if !p.Active() || a.Screen != ScreenLibrary || a.Store.Search.Album.ID != "" {
				t.Fatalf("play opened a page or failed: screen=%v notice=%v", a.Screen, a.Store.Notice)
			}
			track := p.Current()
			if account := a.appleLibraryAccount(); account == "" || track.Account != account {
				t.Fatalf("direct %s playback account = %q, library = %q", kind, track.Account, account)
			}
			switch kind {
			case "albums":
				if track.Origin.Kind != listening.OriginAlbum || track.AlbumID != item.CatalogID || len(p.Original) != item.TrackCount {
					t.Fatalf("album: %+v (%d tracks)", track, len(p.Original))
				}
			case "playlists":
				if track.Origin.Kind != listening.OriginPlaylist || track.Origin.ID != item.ID || len(p.Original) != item.TrackCount {
					t.Fatalf("library playlist: %+v (%d tracks)", track, len(p.Original))
				}
			case "songs":
				playableCount := 0
				for _, it := range a.Store.Library.Apple.Items {
					if a.canPlaySong(playerui.AppleSongHit(it)) {
						playableCount++
					}
				}
				if track.ID != item.CatalogID || track.Album != item.AlbumName ||
					track.Entry != playerui.AppleSongEntry(a.appleLibraryAccount(), item) ||
					len(p.Original) != playableCount || playableCount < 2 || !p.HasNext() {
					t.Fatalf("song: %+v (queue=%d want=%d hasNext=%t)", track, len(p.Original), playableCount, p.HasNext())
				}
			}
			type playShots struct {
				playing     bool
				rest, hover *image.RGBA
			}
			var states []playShots
			for i, playing := range []bool{true, false} {
				command = ""
				p.Update(listening.Status{ID: track.ID, Playing: playing, Position: time.Minute})
				tt.MoveTo(away)
				tt.Advance(300 * time.Millisecond)
				awayShot := captureForPixelCheck(t, tt, bounds)
				tt.MoveTo(play.Center())
				tt.Advance(300 * time.Millisecond)
				states = append(states, playShots{playing, awayShot, captureForPixelCheck(t, tt, bounds)})
				tt.ClickAt(play.Center())
				run(func() bool { return starts == i+2 || command != "" || a.Store.Notice.Error })
				if command != "" || starts != i+2 || p.State.Peek().Position != 0 {
					t.Fatalf("expected a fresh start, got starts=%d command=%q", starts, command)
				}
			}
			t.Run("pixels", func(t *testing.T) {
				skipHeadlessPixelProbe(t)
				if bytes.Equal(rest.Pix, hover.Pix) {
					t.Fatal("hover did not reveal the play button")
				}
				for _, state := range states {
					if !bytes.Equal(rest.Pix, state.rest.Pix) {
						t.Errorf("playing=%t: library play control lingered after the pointer left", state.playing)
					}
					if !bytes.Equal(hover.Pix, state.hover.Pix) {
						t.Errorf("playing=%t: playback state changed the library play glyph", state.playing)
					}
				}
			})
		})
	}
}

func TestAppleLibrarySongsQueueFilteredAndRestart(t *testing.T) {
	t.Parallel()
	songs := []domain.AppleLibraryItem{
		{ID: "i.local", Kind: "songs", Name: "Echo Unplayable", ArtistName: "Mira", AlbumName: "Demo"},
		{ID: "i.1", Kind: "songs", CatalogID: "1001", Name: "Echo One", ArtistName: "Mira", AlbumName: "Demo", URL: "https://music.apple.com/us/song/1001", DurationMS: 180000},
		{ID: "i.other", Kind: "songs", CatalogID: "1002", Name: "Other Song", ArtistName: "Someone", AlbumName: "Other", URL: "https://music.apple.com/us/song/1002", DurationMS: 190000},
		{ID: "i.2", Kind: "songs", CatalogID: "1003", Name: "Echo Two", ArtistName: "Mira", AlbumName: "Demo", URL: "https://music.apple.com/us/song/1003", DurationMS: 200000},
		{ID: "i.3", Kind: "songs", CatalogID: "1003", Name: "Echo Three Duplicate", ArtistName: "Mira", AlbumName: "Demo", URL: "https://music.apple.com/us/song/1003", DurationMS: 210000},
	}
	for _, tc := range []struct {
		name  string
		w, h  float32
		phone bool
	}{
		{name: "desktop", w: 1280, h: 800, phone: false},
		{name: "phone", w: 390, h: 844, phone: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			a, run := demoOver(t, map[string]http.HandlerFunc{
				"GET /api/v1/apple-library/songs": func(w http.ResponseWriter, _ *http.Request) {
					testkit.Reply(w, http.StatusOK, client.AppleLibraryPage{Kind: "songs", Items: songs, Total: len(songs)})
				},
			})
			a.Art = nil
			p := NewPlayback()
			a.Player = p
			p.Available.Set(true)
			starts := 0
			p.Play = func(q []listening.Track, start listening.Start) {
				starts++
				p.Begin(q, start)
			}
			var cmds []string
			p.Send = func(action string, _ float64) { cmds = append(cmds, action) }
			run(func() bool { return a.Store.Loaded })
			a.Go(ScreenLibrary)
			a.AppleKind("songs")
			tt := stillTester(a.View, tc.w, tc.h)
			defer tt.Close()
			run(func() bool {
				return a.Store.Library.AppleStatus == store.SearchReady && len(a.Store.Library.Apple.Items) == len(songs)
			})
			a.lib.filter = "Echo"
			a.Sync()
			tt.Frame()

			clickSong := func(name string, wantLabel string) {
				t.Helper()
				if tc.phone {
					btn, ok := tt.AccessByRole(ui.RoleButton, name)
					if !ok {
						t.Fatalf("missing phone song button %q", name)
					}
					if wantLabel != "" && btn.Description != wantLabel {
						t.Fatalf("phone song %q description = %q, want %q", name, btn.Description, wantLabel)
					}
					tt.ClickAt(btn.Bounds.Center())
					tt.Frame()
					return
				}
				pointAt(t, tt, name)
				nodes := tt.AccessAll()
				foundIdx := -1
				for i := range nodes {
					if nodes[i].Role == ui.RoleButton && nodes[i].Name == wantLabel && nodes[i].Description == name {
						foundIdx = i
						break
					}
				}
				if foundIdx < 0 {
					t.Fatalf("missing desktop button label=%q description=%q", wantLabel, name)
				}
				tt.ClickAt(nodes[foundIdx].Bounds.Center())
				tt.Frame()
			}

			// Start the second playable filtered song ("Echo Two", index 1).
			clickSong("Echo Two", locales.PlayerPlay())
			if starts != 1 {
				t.Fatalf("starts = %d, want 1", starts)
			}
			if len(p.Original) != 3 {
				t.Fatalf("queued %d tracks, want 3 playable filtered tracks: %+v", len(p.Original), p.Original)
			}
			if p.Original[0].ID != "1001" || p.Original[1].ID != "1003" || p.Original[2].ID != "1003" {
				t.Fatalf("unexpected queue IDs: %+v", p.Original)
			}
			if p.Original[1].Entry == p.Original[2].Entry || p.Original[1].Entry == "" {
				t.Fatalf("duplicate catalog IDs did not get distinct non-empty Entry keys: %q vs %q", p.Original[1].Entry, p.Original[2].Entry)
			}
			if p.State.Peek().Index != 1 || p.Current().Entry != p.Original[1].Entry || !p.HasNext() {
				t.Fatalf("started at wrong index/entry: index=%d current=%+v hasNext=%t", p.State.Peek().Index, p.Current(), p.HasNext())
			}
			if a.appleSongCurrent(songs[4]) {
				t.Fatal("duplicate catalog song with different library ID was falsely marked active")
			}

			// Song shortcuts always start the selection, even on the current row.
			for i, playing := range []bool{true, false} {
				p.Update(listening.Status{ID: "1003", Index: 1, Playing: playing, Position: 45 * time.Second})
				tt.Frame()
				clickSong("Echo Two", locales.PlayerPlay())
				if starts != i+2 || len(cmds) != 0 || p.State.Peek().Position != 0 || p.State.Peek().Index != 1 {
					t.Fatalf("playing=%t: shortcut starts=%d cmds=%v state=%+v", playing, starts, cmds, p.State.Peek())
				}
			}

			// Clicking a different song starts a new queue at its index.
			clickSong("Echo One", locales.PlayerPlay())
			if starts != 4 || p.State.Peek().Index != 0 || p.Current().Entry != p.Original[0].Entry {
				t.Fatalf("switching to Echo One failed: starts=%d index=%d current=%+v", starts, p.State.Peek().Index, p.Current())
			}
		})
	}
}

func TestAppleLibrarySongFilterClearDoesNotUseStaleSignal(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	songs := []domain.AppleLibraryItem{
		{ID: "i.1", Kind: "songs", CatalogID: "1001", Name: "Echo One", ArtistName: "Mira", AlbumName: "Demo", URL: "https://music.apple.com/us/song/1001", DurationMS: 180000},
		{ID: "i.2", Kind: "songs", CatalogID: "1002", Name: "Other Song", ArtistName: "Someone", AlbumName: "Other", URL: "https://music.apple.com/us/song/1002", DurationMS: 190000},
		{ID: "i.3", Kind: "songs", CatalogID: "1003", Name: "Echo Two", ArtistName: "Mira", AlbumName: "Demo", URL: "https://music.apple.com/us/song/1003", DurationMS: 200000},
	}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/apple-library/songs": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, client.AppleLibraryPage{Kind: "songs", Items: songs, Total: len(songs)})
		},
	})
	a.Art = nil
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	run(func() bool { return a.Store.Loaded })
	a.Go(ScreenLibrary)
	a.AppleKind("songs")
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool {
		return a.Store.Library.AppleStatus == store.SearchReady && len(a.Store.Library.Apple.Items) == len(songs)
	})

	// Establish a synced filter ("Echo") in both a.lib.filter and a.lib.filterSig.
	a.lib.filter = "Echo"
	a.Sync()
	tt.Frame()
	if a.lib.filterSig == nil || a.lib.filterSig.Peek() != "Echo" {
		t.Fatalf("expected filterSig to sync to %q, got %v", "Echo", a.lib.filterSig)
	}

	// Clearing a.lib.filter before filterSig catches up must not fall back to the stale signal.
	a.lib.filter = ""
	if got := a.appleFilterQuery(); got != "" {
		t.Fatalf("appleFilterQuery() after clearing a.lib.filter = %q, want empty", got)
	}
	q, idx := a.appleSongQueue(songs[1])
	if len(q) != 3 || idx != 1 || q[idx].ID != "1002" {
		t.Fatalf("appleSongQueue after cleared filter = (len=%d, idx=%d), want 3 songs starting at index 1", len(q), idx)
	}

	// Whitespace-only filter must also override a stale signal instead of falling back.
	a.lib.filter = "   "
	if got := a.appleFilterQuery(); got != "" {
		t.Fatalf("appleFilterQuery() for whitespace filter = %q, want empty", got)
	}

	// Direct live signal updates still take effect once plain-field state is synced.
	a.lib.filter = ""
	a.Sync()
	tt.Frame()
	a.lib.filterSig.Set("Other")
	if got := a.appleFilterQuery(); got != "Other" {
		t.Fatalf("appleFilterQuery() after live filterSig.Set = %q, want %q", got, "Other")
	}
	q, idx = a.appleSongQueue(songs[1])
	if len(q) != 1 || idx != 0 || q[0].ID != "1002" {
		t.Fatalf("appleSongQueue with live filterSig = (len=%d, idx=%d), want 1 song at index 0", len(q), idx)
	}
}

func TestAppleLibraryMobileSongDisabledPlayerDoesNotToggle(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	songs := []domain.AppleLibraryItem{
		{ID: "i.1", Kind: "songs", CatalogID: "1001", Name: "Echo One", ArtistName: "Mira", AlbumName: "Demo", URL: "https://music.apple.com/us/song/1001", DurationMS: 180000},
	}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/apple-library/songs": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, client.AppleLibraryPage{Kind: "songs", Items: songs, Total: len(songs)})
		},
	})
	a.Art = nil
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	starts := 0
	p.Play = func(q []listening.Track, start listening.Start) {
		starts++
		p.Begin(q, start)
	}
	var cmds []string
	p.Send = func(action string, _ float64) { cmds = append(cmds, action) }
	run(func() bool { return a.Store.Loaded })
	a.Go(ScreenLibrary)
	a.AppleKind("songs")
	tt := stillTester(a.View, 390, 844)
	defer tt.Close()
	run(func() bool {
		return a.Store.Library.AppleStatus == store.SearchReady && len(a.Store.Library.Apple.Items) == len(songs)
	})
	tt.Frame()

	// Seed an active matching track, then disable the player backend.
	a.playAppleLibrarySong(songs[0])
	p.Update(listening.Status{ID: "1001", Index: 0, Playing: true, Position: 10 * time.Second})
	p.Available.Set(false)
	tt.Frame()

	btn, ok := tt.AccessByRole(ui.RoleButton, "Echo One")
	if !ok {
		t.Fatal("missing mobile song row button")
	}
	if btn.Description != "" {
		t.Fatalf("disabled player mobile row description = %q, want empty", btn.Description)
	}
	tt.ClickAt(btn.Bounds.Center())
	tt.Frame()
	if len(cmds) != 0 || starts != 1 {
		t.Fatalf("disabled player mobile row triggered playback action: cmds=%v starts=%d", cmds, starts)
	}
}

func TestLibraryPlayReadCannotReplaceNewerSelection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	started, stopped := make(chan struct{}), make(chan struct{})
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/albums/123": func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-r.Context().Done()
			close(stopped)
		},
	})
	run(func() bool { return a.Store.Loaded })
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Play = p.Begin
	p.PlayQueue([]listening.Track{{ID: "10", Title: "Old"}}, 0)
	p.Update(listening.Status{ID: "10", Playing: true, Position: time.Minute, Repeat: 2, Volume: .4})
	p.Lines.Set([]listening.Line{{}})
	item := domain.AppleLibraryItem{CatalogID: "123", Name: "New - EP", ArtworkURL: "new.jpg"}
	title, _ := appleTileMeta("albums", item)
	a.playApplePage(a.applePage("albums", item))
	if st := p.State.Peek(); !st.Loading || st.Position != 0 || st.Volume != .4 || st.Repeat != 2 ||
		p.Current().Title != title || p.Current().Cover != item.ArtworkURL || len(p.Lines.Peek()) != 0 {
		t.Fatalf("expected tile %q while waiting for the album: %+v, %+v", title, p.Current(), st)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("album read did not start")
	}
	p.PlayQueue([]listening.Track{{ID: "456"}}, 0)
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("new song did not cancel the outstanding read")
	}
	if p.Current().ID != "456" || p.CancelPlayRead != nil {
		t.Fatal("new selection lost to the old album")
	}
}

func TestLibraryPlaylistPlayUsesAccountCopyAndSkipsUnplayable(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/apple-library/playlists/p.mix/tracks": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("account") != "first" {
				http.Error(w, "wrong library account", http.StatusBadRequest)
				return
			}
			testkit.Reply(w, http.StatusOK, client.AppleLibraryTracks{Items: []domain.AppleLibraryTrack{
				{SongID: "i.local"}, {CatalogID: "42", Name: "First"}, {CatalogID: "42", Name: "Again"},
			}})
		},
	})
	run(func() bool { return a.Store.Loaded })
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Play = p.Begin
	a.Store.Library.AppleAccount = "first"
	h, from := a.applePage("playlists", domain.AppleLibraryItem{ID: "p.mix", Name: "Mix - Single", CatalogID: "pl.mix", URL: "https://music.apple.com/us/playlist/pl.mix", VersionHash: "v1"})
	want := listening.Origin{Kind: listening.OriginPlaylist, ID: "p.mix", CatalogID: "pl.mix", Version: "v1"}
	a.playApplePage(h, from)
	if p.Current().Title != h.Name {
		t.Fatalf("playlist title was treated as an album: %q", p.Current().Title)
	}
	run(func() bool { return p.CancelPlayRead == nil })
	if p.Current().Origin != want || len(p.Original) != 2 || p.Original[0].Entry == p.Original[1].Entry || p.Current().Title != "First" {
		t.Fatalf("playlist: %+v, notice: %v", p.Original, a.Store.Notice)
	}
}

func TestLibraryPlayCanPauseResumeAndStopBeforeDelivery(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/albums/123": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, client.Album{Tracks: []client.AlbumTrack{{ID: "42", Name: "First"}}})
		},
	})
	run(func() bool { return a.Store.Loaded })
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Play = p.Begin
	h := client.SearchHit{Type: "album", ID: "123", Name: "Collection - Single", ArtworkURL: "cover"}
	a.playApplePage(h, store.PageSource{})
	p.Toggle()
	if p.Playing() || p.CancelPlayRead != nil || p.Current().Cover != h.ArtworkURL {
		t.Fatal("pending pause should keep the selection but cancel its start")
	}
	p.Toggle()
	if p.Current().Title != "Collection" {
		t.Fatalf("resumed preview restored the raw album title: %q", p.Current().Title)
	}
	run(func() bool { return p.CancelPlayRead == nil })
	if p.Current().ID != "42" || !p.Playing() {
		t.Fatal("resume did not resolve the selected album")
	}
	a.playApplePage(h, store.PageSource{})
	p.Clear()
	if p.Active() || p.ResumePage != nil || p.CancelPlayRead != nil {
		t.Fatal("stop left a deferred start behind")
	}
	a.playApplePage(h, store.PageSource{})
	a.Store.Library.AppleAccount = "another"
	run(func() bool { return p.CancelPlayRead == nil })
	if p.Active() {
		t.Fatal("old account's read survived switching accounts")
	}
}

func TestEmptyLibraryPlayDoesNotRevivePreviousSong(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/albums/123": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.Album{Tracks: []client.AlbumTrack{
				{ID: "11", State: domain.AudioUnavailable}, {ID: "i.local"},
			}})
		},
	})
	run(func() bool { return a.Store.Loaded })
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Play = p.Begin
	p.PlayQueue([]listening.Track{{ID: "456"}}, 0)
	a.playApplePage(client.SearchHit{Type: "album", ID: "123"}, store.PageSource{})
	run(func() bool { return p.CancelPlayRead == nil })
	if p.Active() || p.Playing() || p.State.Peek().Loading || !a.Store.Notice.Error {
		t.Fatalf("empty album left playback active or failed silently: %+v, %+v", p.Current(), a.Store.Notice)
	}
}

func TestAppleLibraryMusicVideoQuickPlayCarriesAccountAndWorksWithoutURL(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	mvs := []domain.AppleLibraryItem{
		{ID: "l.mv.1", Kind: "music-videos", CatalogID: "170000111", Name: "URL-less Library MV", ArtistName: "JP Artist", DurationMS: 210000},
		{ID: "l.mv.2", Kind: "music-videos", CatalogID: "170000222", Name: "JP Library MV", ArtistName: "JP Artist", URL: "https://music.apple.com/jp/music-video/demo/170000222", DurationMS: 215000},
		{ID: "l.mv.3", Kind: "music-videos", Name: "Unpaired Library MV", ArtistName: "JP Artist"},
	}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/apple-library/status": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, client.AppleLibraryStatus{Accounts: []client.AppleLibraryAccountStatus{
				{AccountID: "cn-default", Region: "cn", Default: true, Enabled: true, Available: true},
				{AccountID: "jp-library", Region: "jp", Enabled: true, Available: true, Counts: map[string]int{"music-videos": len(mvs)}},
			}})
		},
		"GET /api/v1/apple-library/music-videos": func(w http.ResponseWriter, r *http.Request) {
			var items []domain.AppleLibraryItem
			if r.URL.Query().Get("account") == "jp-library" {
				items = mvs
			}
			testkit.Reply(w, http.StatusOK, client.AppleLibraryPage{Kind: "music-videos", Items: items, Total: len(items)})
		},
	})
	a.Art = nil
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	var started []listening.Track
	var start listening.Start
	p.Play = func(q []listening.Track, s listening.Start) { started, start = q, s; p.Begin(q, s) }
	run(func() bool { return a.Store.Loaded })
	a.Store.Search.Region = "us"
	a.Go(ScreenLibrary)
	a.AppleKind("music-videos")

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool { return a.Store.Library.AppleSync != nil })
	a.Store.SetAppleAccount("jp-library")
	run(func() bool {
		return a.Store.Library.AppleStatus == store.SearchReady && len(a.Store.Library.Apple.Items) == len(mvs)
	})
	tt.Frame()

	playBtn := func(name string) (ui.Rect, bool) {
		pointAt(t, tt, name)
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleButton && n.Name == locales.PlayerPlay() && n.Description == name {
				return n.Bounds, true
			}
		}
		return ui.Rect{}, false
	}
	if _, ok := playBtn("Unpaired Library MV"); ok {
		t.Fatal("unpaired MV without CatalogID must not render Play")
	}
	for _, tc := range []struct{ name, wantID string }{{"URL-less Library MV", "170000111"}, {"JP Library MV", "170000222"}} {
		started = nil
		btn, ok := playBtn(tc.name)
		if !ok {
			t.Fatalf("missing Play button on %q", tc.name)
		}
		tt.ClickAt(btn.Center())
		tt.Frame()
		if len(started) != 1 || !started[0].IsVideo || started[0].ID != tc.wantID ||
			started[0].Account != "jp-library" || started[0].Storefront != "jp" ||
			start.Account != "jp-library" || start.Storefront != "jp" || !p.Expanded.Peek() {
			t.Fatalf("%s: started=%+v start=%+v expanded=%t", tc.name, started, start, p.Expanded.Peek())
		}
		p.Expanded.Set(false)
		tt.Frame()
	}
	p.Available.Set(false)
	tt.Frame()
	if _, ok := playBtn("JP Library MV"); ok {
		t.Fatal("Play stayed visible with player unavailable")
	}
}
