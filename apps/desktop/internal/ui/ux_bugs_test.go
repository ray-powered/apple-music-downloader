package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func TestLogoutDialogKeepsInputWhileTyping(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(mode.Settings{Mode: mode.Standalone})
	a.Store.Server.Read = time.Now()
	a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true}
	a.Store.Server.Accounts = nil
	a.GoSettings("account")
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Log out…"); err != nil {
		t.Fatalf("click Log out…: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Apple ID"); err != nil {
		t.Fatalf("click Apple ID: %v", err)
	}
	tt.Type("someone@icloud.com")
	tt.Frame()
	if _, ok := tt.Find("Apple ID"); !ok {
		t.Fatalf("Apple ID input disappeared while typing: %q", tt.Texts())
	}
	if a.set.login.Logout != "someone@icloud.com" {
		t.Fatalf("logout draft = %q, want someone@icloud.com", a.set.login.Logout)
	}
	if tt.HasText("Log out s?") {
		t.Fatalf("dialog title mutated to single typed char: %q", tt.Texts())
	}
}

func TestGoSettingsStatusScrollsBackToTop(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.GoSettings("connection")
	tt := ui.NewTester(a.View, 1280, 600)
	for range 6 {
		tt.Frame()
	}
	st := a.scrolls["settings"]
	if st == nil || st.Y() <= 0 {
		t.Fatalf("expected settings scrolled to connection, got %+v", st)
	}
	a.Go(ScreenHome)
	tt.Frame()
	a.GoSettings("")
	for range 6 {
		tt.Frame()
	}
	if st.Y() != 0 || a.set.page != "" {
		t.Fatalf("GoSettings(\"\") left scroll at Y=%v page=%q, want Y=0 page=\"\"", st.Y(), a.set.page)
	}
	// Legacy "status" alias and clicking the sidebar server card must also
	// normalize to "" so the Status nav item highlights properly.
	a.GoSettings("status")
	tt.Frame()
	if a.set.page != "" || a.set.pin != "" {
		t.Fatalf("GoSettings(\"status\") left page=%q pin=%q, want \"\"", a.set.page, a.set.pin)
	}
}

func TestAppleSongsShowDownloadedStateAndEmptyLinkNote(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenLibrary
	a.lib.apple = 1
	a.Store.Library.AppleKind = "songs"
	a.Store.Library.AppleStatus = store.SearchReady
	a.Store.Library.Apple = client.AppleLibraryPage{
		Kind: "songs",
		Items: []domain.AppleLibraryItem{
			{
				ID: "i.1", CatalogID: "101", URL: "https://music.apple.com/cn/song/101",
				Name: "Saved Song", ArtistName: "Artist", AlbumName: "Album",
				Resource: &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "10", State: domain.RecordComplete, SongState: domain.AudioDone},
			},
			{
				ID: "i.2", CatalogID: "102", URL: "https://music.apple.com/cn/song/102",
				Name: "Queued Song", ArtistName: "Artist", AlbumName: "Album",
				Resource: &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "10", ActiveJobID: "j1", SongState: domain.AudioPending},
			},
			{
				ID: "i.3", Name: "Uploaded Song", ArtistName: "Artist",
			},
			{
				ID: "i.4", CatalogID: "104", URL: "https://music.apple.com/cn/song/104",
				Name: "Fresh Song", ArtistName: "Artist",
			},
		},
		Total: 4,
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Frame()
	for _, want := range []string{"In Library", "In the queue", "No catalog link", "Download Fresh Song"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q in %q", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("Download Saved Song"); ok {
		t.Errorf("already-downloaded song still offered Download")
	}
}

func TestFailedLinkCardsShowURLAndDockSeparatesFailed(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenHome
	a.Store.Omni.Text = "links"
	a.Store.Omni.Links = []*store.Link{
		{URL: "https://music.apple.com/cn/album/999", State: store.LinkFailed, Err: "read Apple Music catalog: Apple Music has no album 999 in storefront cn (404)"},
		{URL: "https://music.apple.com/cn/curator/apple-music/976439526", State: store.LinkUnsupported},
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Frame()
	if !tt.HasText("cn/album/999") {
		t.Errorf("failed link card did not show URL path: %q", tt.Texts())
	}
	if !tt.HasText(locales.DownloadErrNotFound("CN")) {
		t.Errorf("failed link card did not show localized reason: %q", tt.Texts())
	}
	if !tt.HasText("1 not supported · 1 not found") {
		t.Errorf("dock did not separate unsupported and failed links: %q", tt.Texts())
	}
}

func TestFollowUpRunUsesFullAlbumTrackCount(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	now := time.Now()
	a, _ := newTestApp(remoteSettings())
	j := &store.Job{Job: domain.Job{
		ID: "j-rest", Type: "album", Status: domain.JobCompleted, Title: "HALO - EP", ArtistName: "NOMELON NOLEMON",
		ResourceKind: domain.ResourceAlbum, ResourceID: "1818784232", TotalItems: 3, CompletedItems: 3,
		CreatedAt: now, StartedAt: &now, FinishedAt: &now,
	}}
	mark := domain.ResourceMark{
		Kind: domain.ResourceAlbum, ID: "1818784232", State: domain.RecordComplete,
		TracksDone: 4, TracksWanted: 4, WantedAll: true,
	}
	a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{j.Job}})
	a.Store.Search.Album = store.AlbumPage{
		ID:     "1818784232",
		Status: store.SearchReady,
		Hit:    client.SearchHit{Type: "album", ID: "1818784232", Name: "HALO - EP", TrackCount: 4, Resource: &mark},
		Album: client.Album{
			ID: "1818784232", Title: "HALO - EP", ArtistName: "NOMELON NOLEMON",
			Tracks: []client.AlbumTrack{
				{ID: "t1", TrackNumber: 1, Name: "Track 1"},
				{ID: "t2", TrackNumber: 2, Name: "Track 2"},
				{ID: "t3", TrackNumber: 3, Name: "Track 3"},
				{ID: "t4", TrackNumber: 4, Name: "Track 4"},
			},
		},
	}
	a.Store.DetailID = j.ID
	a.Screen = ScreenAlbum
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Frame()
	defer tt.Close()
	if !hasTextSequence(tt, "TRACKS", "4") {
		t.Errorf("expected full album track count 4 on completed follow-up detail page: %q", tt.Texts())
	}
	if _, ok := tt.Find("Remove from AMDL"); !ok {
		t.Errorf("expected Remove button on completed album record page: %q", tt.Texts())
	}
}

func TestQueueActiveHeaderAndNoDeadCmdSelect(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	now := time.Now()
	a, _ := newTestApp(mode.Settings{Mode: mode.Remote, RemoteURL: "http://example"})
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Total: 2, Running: 1, Queued: 1},
		Downloads: []domain.Job{
			{ID: "j1", Title: "Running Album", ArtistName: "A", Type: "album", Status: domain.JobRunning, TotalItems: 5, CompletedItems: 2, CreatedAt: now},
			{ID: "j2", Title: "Queued Album", ArtistName: "B", Type: "album", Status: domain.JobQueued, TotalItems: 5, CreatedAt: now.Add(-time.Second)},
		},
	})
	a.Store.Loaded = true
	a.Screen = ScreenQueue
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("1 running · 1 queued") {
		t.Errorf("expected running+queued header summary: %q", tt.Texts())
	}
	r, ok := tt.Find("Queued Album")
	if !ok {
		t.Fatalf("missing Queued Album in %q", tt.Texts())
	}
	p := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	tt.Press(p, ui.Cmd)
	tt.Release(p)
	tt.Frame()
	if a.Screen != ScreenAlbum || a.Store.DetailID != "j2" {
		t.Errorf("Cmd+Click opened screen %v job %q, want queued job j2", a.Screen, a.Store.DetailID)
	}
	if len(a.Store.Selection) != 0 {
		t.Errorf("Cmd+Click set dead Selection=%v", a.Store.Selection)
	}
}
