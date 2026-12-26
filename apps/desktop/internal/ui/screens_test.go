package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func remoteSettings() mode.Settings {
	s := mode.DefaultSettings()
	s.Mode, s.RemoteURL = mode.Remote, "http://nas:18570"
	return s
}

func TestHomeSaysWhatWillStart(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenHome
	s := a.Store
	s.SetOmniText("https://music.apple.com/cn/album/x/1858184006 https://music.apple.com/cn/music-video/y/1")
	if len(s.Omni.Links) != 2 {
		t.Fatalf("links = %d, want 2", len(s.Omni.Links))
	}
	album, video := s.Omni.Links[0], s.Omni.Links[1]
	album.State = store.LinkReady
	album.Lookup = client.Lookup{Type: "album", ID: "1858184006", Title: "Test Album", ArtistName: "Some Artist", TrackCount: 5, Storefront: "cn"}
	video.State = store.LinkUnsupported
	tt := ui.NewTester(a.View, 1280, 800)
	for _, want := range []string{"Test Album", "Ready", "Not supported", "1 album · 5 tracks", "1 not supported", "Download 1 album"} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
}

func TestQueueShowsTheLatestDownloadUntilOneRuns(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenQueue
	s := a.Store
	now := time.Now()
	job := func(id, title string, status domain.JobStatus, created time.Time, finished *time.Time) *store.Job {
		return &store.Job{Job: domain.Job{ID: id, Type: "album", Status: status, Title: title, ArtistName: "Artist " + id, TotalItems: 5, CreatedAt: created, FinishedAt: finished}}
	}
	earlier, later := now.Add(-time.Hour), now.Add(-time.Minute)
	// The feed lists jobs by creation: a, added first, finished last, as a
	// retried download does.
	s.Loaded = true
	s.Counts = domain.JobStatusCounts{Completed: 12, Total: 12}
	s.Jobs = []*store.Job{
		job("b", "Older Album", domain.JobCompleted, now.Add(-2*time.Hour), &earlier),
		job("a", "Newest Album", domain.JobCompleted, now.Add(-3*time.Hour), &later),
	}
	// The album downloaded once before: the hero's cover is not repeated.
	again := job("a0", "Newest Album", domain.JobCompleted, now.Add(-5*time.Hour), &earlier)
	again.ArtistName = "Artist a"
	s.Jobs = append(s.Jobs, again)
	s.InvalidateJobs()
	tt := stillTester(a.View, 1280, 800)
	for _, want := range []string{"LATEST DOWNLOAD · FINISHED " + strings.ToUpper(dayClock(later, now)), "Newest Album", "Older Album"} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	// A larger history than the visible covers must not insert a summary row.
	hero := a.queueHeroCoverEl.Bounds()
	if cover, ok := tt.Find("Older Album"); !ok || cover.Y-hero.Y-hero.H != 26 {
		t.Errorf("unexpected spacing between latest download %v and wall %v", hero, cover)
	}
	a.Tab = int(store.TabActive)
	a.Sync()
	tt.Frame()
	// Counted as whole texts: the hero cover's label names the album too.
	if got := strings.Count("\n"+strings.Join(tt.Texts(), "\n")+"\n", "\nNewest Album\n"); got != 1 {
		t.Errorf("Newest Album shows %d times, want once, in the hero: %q", got, tt.Texts())
	}

	// A download under way takes the hero's place; the covers stay. The
	// Active tab lists neither finished album, so only the covers name them.
	s.Jobs = append([]*store.Job{job("c", "Running Album", domain.JobRunning, now, nil)}, s.Jobs...)
	s.InvalidateJobs()
	a.Sync()
	tt.Frame()
	if _, ok := tt.Find("Open Running Album"); !ok || tt.HasText("LATEST DOWNLOAD · FINISHED "+strings.ToUpper(dayClock(later, now))) {
		t.Errorf("with a download running: %q", tt.Texts())
	}
	if !tt.HasText("Newest Album") || !tt.HasText("Older Album") {
		t.Errorf("the covers left with a download running: %q", tt.Texts())
	}
}

func TestQueueRowOpensOnAClickAndKeepsItsMenuForTheRightButton(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	// Seeded through the store's snapshot, as the feed does: the detail
	// screen looks the job up by id and returns to the queue without it.
	// The finished album takes the latest-download hero, so the failed
	// job's row is the only place its label appears.
	setup := func() (*App, *ui.Tester, ui.Rect) {
		a, _ := newTestApp(remoteSettings())
		a.Screen = ScreenQueue
		now := time.Now()
		done := now.Add(-time.Minute)
		a.Store.ApplySnapshot(client.DownloadList{
			StatusCounts: domain.JobStatusCounts{Completed: 1, Failed: 1, Total: 2},
			Downloads: []domain.Job{
				{ID: "h", Type: "album", Status: domain.JobCompleted, Title: "Hero Album", ArtistName: "Artist h", TotalItems: 5, CreatedAt: now.Add(-time.Hour), FinishedAt: &done},
				{ID: "f", Type: "album", Status: domain.JobFailed, Title: "Broken Album", ArtistName: "Artist f", TotalItems: 5, CreatedAt: now},
			},
		})
		a.Store.SeedQueue(nil)
		a.Tab = int(store.TabFailed)
		tt := ui.NewTester(a.View, 1280, 800)
		r, ok := tt.Find("Artist f · Album")
		if !ok {
			t.Fatalf("no row in %q", tt.Texts())
		}
		return a, tt, r
	}

	a, tt, r := setup()
	tt.RightClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	if menu := tt.Menu(); len(menu) == 0 || menu[0] != "Show details" {
		t.Errorf("a right click shows the menu %q, want the job's", menu)
	}
	if a.Screen != ScreenQueue {
		t.Errorf("a right click left the queue for screen %v", a.Screen)
	}

	a, tt, r = setup()
	tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	if menu := tt.Menu(); menu != nil {
		t.Errorf("a click shows the menu %q", menu)
	}
	if a.Screen != ScreenAlbum || a.Store.DetailID != "f" {
		t.Errorf("a click shows screen %v with job %q, want the job's detail", a.Screen, a.Store.DetailID)
	}
	if !tt.HasText("Broken Album") {
		t.Errorf("the detail shows %q", tt.Texts())
	}
}

func TestQueueOpensOnAllAndTheHeroCoverOpensTheJob(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, status := range []domain.JobStatus{domain.JobRunning, domain.JobCompleted} {
		a, _ := newTestApp(remoteSettings())
		a.Screen = ScreenQueue
		now := time.Now()
		done := now.Add(-time.Minute)
		job := domain.Job{ID: "h", Type: "album", Status: status, Title: "Hero Album", ArtistName: "Artist h", TotalItems: 5, CreatedAt: now.Add(-time.Hour), StartedAt: &done}
		if status == domain.JobCompleted {
			job.FinishedAt = &done
		}
		a.Store.ApplySnapshot(client.DownloadList{
			StatusCounts: domain.JobStatusCounts{Running: 1, Completed: 1, Failed: 1, Total: 3},
			Downloads: []domain.Job{job,
				{ID: "f", Type: "album", Status: domain.JobFailed, Title: "Broken Album", ArtistName: "Artist f", TotalItems: 5, CreatedAt: now.Add(-2 * time.Hour)}},
		})
		a.Store.SeedQueue(nil)
		tt := ui.NewTester(a.View, 1280, 800)
		defer tt.Close()
		if a.Tab != int(store.TabAll) {
			t.Fatalf("%s: default tab %d, want All", status, a.Tab)
		}
		all, ok := tt.Find("All")
		active, ok2 := tt.Find("Active · 1")
		if !ok || !ok2 || all.X >= active.X {
			t.Errorf("%s: the All tab at %v, Active at %v: want All first", status, all, active)
		}
		if !tt.HasText("Artist f · Album") {
			t.Errorf("%s: the queue opens without the failed job, as if not on All: %q", status, tt.Texts())
		}
		if err := tt.Click("Open Hero Album"); err != nil {
			t.Fatal(err)
		}
		if a.Screen != ScreenAlbum || a.Store.DetailID != "h" {
			t.Errorf("%s: the hero's cover shows screen %v with job %q, want the job's detail", status, a.Screen, a.Store.DetailID)
		}
	}
}

func TestStatusBoardTilesOpenTheirSections(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("")
	sv := &a.Store.Server
	sv.Read = time.Now()
	sv.Health = &client.Health{Status: "ok"}
	sv.System = &client.SystemInfo{Version: "2.0-dev", Commit: "01339f0aa", UptimeSeconds: 19 * 60, DefaultStorefront: "us"}
	sv.System.Jobs.Workers = 3
	sv.System.Storage = []client.Storage{{Name: "downloads_dir", Path: "data/downloads", FreeBytes: 1_620_000_000_000, TotalBytes: 7_670_000_000_000}}
	sv.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, Regions: []string{"cn", "us"}}
	sv.Accounts = []client.Account{{ID: "a1", Name: "someone@example.com", Region: "cn", Default: true, Enabled: true, State: client.AccountActive}}
	sv.Errors = &store.ErrorLogs{Times: []time.Time{time.Now().Add(-2 * time.Hour)}, Last: "wrapper: connection refused"}
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	for _, want := range []string{"All good", "01339f0", "of 3 busy", "Storage & files", "1.62", "TB free", "Signed in", "someone@example.com", "Last: wrapper: connection refused"} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	// The status board took the System screen's place; "System" is left
	// only as a theme.
	if n := strings.Count(strings.Join(tt.Texts(), "\n"), "System"); n > 1 {
		t.Errorf("the System screen is Settings' status board now: %q", tt.Texts())
	}
	// The same labels also appear on the navigation buttons. Only the
	// headings inside the tiles should dispatch these clicks.
	for _, tile := range []struct{ label, section string }{
		{locales.SettingsNavServer(), "server"},
		{locales.SettingsNavAccount(), "account"},
		{locales.StatusDownloadedCardTitle(), "quality"},
		{locales.SettingsNavFiles(), "files"},
		{locales.SettingsNavJobs(), "jobs"},
		{locales.SettingsNavLibrarySync(), "library_sync"},
		{locales.SettingsNavHooks(), "hooks"},
		{locales.SettingsNavLogging(), "logging"},
	} {
		a.GoSettings("")
		tt.Frame()
		heading, ok := tt.AccessByRole(ui.RoleHeading, tile.label)
		if !ok || heading.Offscreen || heading.Bounds.W <= 0 {
			t.Fatalf("no visible %q tile heading", tile.label)
		}
		tt.ClickAt(heading.Bounds.Center())
		if a.set.Page != tile.section {
			t.Errorf("the %q tile opened %q, want %q", tile.label, a.set.Page, tile.section)
		}
	}
}

func TestSearchHitRowsSayWhatTheirTypeHas(t *testing.T) {
	t.Parallel()
	if got := uikit.QualityHints([]string{"atmos", "lossless", "hi-res-lossless", "lossy-stereo"}); strings.Join(got, ",") != "Hi-Res Lossless,Dolby Atmos" {
		t.Errorf("hints %v", got)
	}
	if got := uikit.QualityHints([]string{"lossy-stereo"}); len(got) != 0 {
		t.Errorf("lossy hints %v", got)
	}
	if got := shortHints([]string{"atmos", "hi-res-lossless"}, 200); got != "Hi-Res · Atmos" {
		t.Errorf("a wide tile's chip %q", got)
	}
	if got := shortHints([]string{"atmos", "hi-res-lossless"}, 160); got != "Hi-Res" {
		t.Errorf("a narrow tile's chip %q", got)
	}
	song := client.SearchHit{Type: "song", ArtistName: "Yorushika", AlbumName: "Elma", DurationMS: 245_000}
	if got := strings.Join(hitFacts(song), " · "); got != "Yorushika · Elma · 4:05" {
		t.Errorf("song facts %q", got)
	}
	cases := []struct {
		hit  client.SearchHit
		want string
	}{
		{client.SearchHit{Type: "album", ArtistName: "Yorushika", ReleaseDate: "2020-07-29", TrackCount: 1}, "Yorushika · 2020"},
		{client.SearchHit{Type: "artist", Genre: "J-Pop"}, "J-Pop"},
		{client.SearchHit{Type: "artist"}, ""},
	}
	for _, c := range cases {
		if got := strings.Join(tileFacts(c.hit), " · "); got != c.want {
			t.Errorf("%s tile facts %q, want %q", c.hit.Type, got, c.want)
		}
	}
}
