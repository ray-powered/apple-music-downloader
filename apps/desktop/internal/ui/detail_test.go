package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// longActivity is a retry line as the backend wrote it before its messages
// got plainer: one long token the column has to break.
const longActivity = `Track 2: retrying — lyrics attempt failed: wrapper /lyrics: Get "http://127.0.0.1:12340/lyrics?adamId=1858184007&storefront=cn&language=zh-Hans-CN": context deadline exceeded`

// detailFixture is a 13-track album under way: finished and skipped tracks,
// two adjacent downloads, one decrypting, one resolving, waiting and failed
// ones, and an activity log with a long retry line.
func detailFixture(now time.Time) *store.Job {
	started := now.Add(-3 * time.Minute)
	j := &store.Job{Job: domain.Job{ID: "job", Type: "album", Status: domain.JobRunning, Title: "Midnight Archive", ArtistName: "The Long Signal",
		TotalItems: 13, CompletedItems: 5, SkippedItems: 1, FailedItems: 1, CreatedAt: started, StartedAt: &started,
		ArtworkBgColor: "2b2350", ArtworkTextColor1: "f4eefc", ArtworkTextColor2: "d9cff0", ArtworkTextColor3: "c4b6e8", ArtworkTextColor4: "b0a2d6"}}
	item := func(i int, st domain.ItemStatus, p domain.ItemProgress) domain.JobItem {
		return domain.JobItem{ID: fmt.Sprintf("it%d", i), Index: i, Title: fmt.Sprintf("Track Number %d", i), Status: st, Progress: p,
			Codec: "alac", BitDepth: 24, SampleRate: 96000}
	}
	done := domain.ItemProgress{Resolved: true, Download: 1, Decrypt: 1, Remuxed: true, Verified: true, Tagged: true, Saved: true}
	for i := 1; i <= 5; i++ {
		it := item(i, domain.ItemCompleted, done)
		it.FileSize = 92_000_000
		j.Items = append(j.Items, it)
	}
	j.Items = append(j.Items,
		item(6, domain.ItemSkipped, domain.ItemProgress{Resolved: true}),
		item(7, domain.ItemDownloading, domain.ItemProgress{Resolved: true, Download: 0.42}),
		item(8, domain.ItemDownloading, domain.ItemProgress{Resolved: true, Download: 0.18}),
		item(9, domain.ItemDecrypting, domain.ItemProgress{Resolved: true, Download: 1, Decrypt: 0.6}),
		item(10, domain.ItemResolving, domain.ItemProgress{}),
		item(11, domain.ItemWaitingDownload, domain.ItemProgress{Resolved: true}),
		item(12, domain.ItemFailed, domain.ItemProgress{Resolved: true}),
		item(13, domain.ItemQueued, domain.ItemProgress{}),
	)
	j.Items[11].StatusMessage = "wrapper /lyrics: context deadline exceeded"
	j.Items[1].Attempt, j.Items[1].MaxAttempts = 2, 3
	j.Activity = []store.Activity{
		{At: now.Add(-5 * time.Second), Text: longActivity, Kind: store.ActivityWarn},
		{At: now.Add(-20 * time.Second), Text: "Track 12 failed — wrapper /lyrics: context deadline exceeded", Kind: store.ActivityFailed},
		{At: now.Add(-40 * time.Second), Text: "Track 5 saved · 92 MB", Kind: store.ActivityDone},
		{At: now.Add(-2 * time.Minute), Text: "Picked ALAC 24/96", Kind: store.ActivityInfo},
		{At: now.Add(-3 * time.Minute), Text: "Found 13 tracks", Kind: store.ActivityInfo},
		{At: now.Add(-3 * time.Minute), Text: "Started", Kind: store.ActivityInfo},
	}
	return j
}

// detailView is the main window's column showing the album screen, without
// the sidebar: the backdrop, the title strip and the page.
func detailView(a *App) func() {
	return func() {
		a.ensureSignals()
		c := ui.Current()
		rk := a.tokens()
		applyTheme(rk)
		a.registerDarkMemo(c)
		c.Root().Style(s.Background(adaptiveInk.Ground))
		size := c.Size()
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(adaptiveInk.Ground), s.Overflow(s.Clip)).Children(func() {
			paletteBackdrop(rk, a.pagePalette(), false).Show()
			ui.Column().Key("content").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).Children(func() {
				ui.Row().Style(s.Height(52))
				ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() { a.albumScreen(size.Peek().Width) })
			})
		})
		a.scrollbars()
	}
}

// openFixture puts j in the store, as the feed would, and opens its page.
func openFixture(a *App, j *store.Job) *store.Job {
	a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{j.Job}})
	held := a.Store.Job(j.ID)
	held.Items, held.Activity = j.Items, j.Activity
	a.OpenJob(j.ID)
	return held
}

func newDetailTester(t *testing.T, w, h int) (*App, *store.Job, *ui.Tester) {
	t.Helper()
	a, _ := newTestApp(remoteSettings())
	a.Settings.HideSidebar = true
	j := openFixture(a, detailFixture(time.Now()))
	return a, j, stillTester(detailView(a), float32(w), float32(h))
}

func TestActivityWrapsLongLines(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	const w = 1280
	a, j, tt := newDetailTester(t, w, 800)
	r, ok := tt.Find(longActivity)
	if !ok {
		t.Fatalf("no long activity line in %q", tt.Texts())
	}
	// The column's padding and the scroll gutter stay clear.
	if right := r.X + r.W; right > w-20-scrollGutter+0.5 {
		t.Errorf("the line runs to %v, past the column's text edge %v", right, w-20-scrollGutter)
	}
	if r.H < 40 {
		t.Errorf("the line is %v tall: not wrapped", r.H)
	}
	// The next activity entry must start below the wrapped text's bottom, never overlapping it.
	nextText := "Track 12 failed — wrapper /lyrics: context deadline exceeded"
	nextR, ok := tt.Find(nextText)
	if !ok {
		t.Fatalf("next activity line missing in %q", tt.Texts())
	}
	if r.Y+r.H > nextR.Y+0.5 {
		t.Errorf("wrapped activity row (bottom=%.1f, rect=%+v) overlaps next row (top=%.1f, rect=%+v)", r.Y+r.H, r, nextR.Y, nextR)
	}

	// Mixed CJK + unbroken HLS URL token at narrow width (240px activity pane)
	// must also measure at the actual row width and never overlap the following row.
	const hlsRetry = `第 12 首：正在重试 — download attempt 1/3 failed: select alac media: Get "https://aod.itunes.apple.com/itunes-assets/HLSMusic211/v4/9d/b3/5a/9db35a4d-d2b4-b95a-b116-16d81300dc89/P1480208326_lossless.m3u8": EOF`
	const afterRetry = "已选择音质 ALAC 24/96"
	now := time.Now()
	j.Activity = []store.Activity{
		{At: now.Add(-1 * time.Second), Text: "第 5 首 已保存 · 73.5 MB", Kind: store.ActivityDone},
		{At: now.Add(-8 * time.Second), Text: hlsRetry, Kind: store.ActivityWarn},
		{At: now.Add(-9 * time.Second), Text: afterRetry, Kind: store.ActivityInfo},
		{At: now.Add(-10 * time.Second), Text: "解析到 13 首曲目", Kind: store.ActivityInfo},
	}
	a.Sync()
	tt.Resize(960, 720)
	tt.Frame()
	retryR, ok := tt.Find(hlsRetry)
	if !ok {
		t.Fatalf("HLS retry line missing in %q", tt.Texts())
	}
	afterR, ok := tt.Find(afterRetry)
	if !ok {
		t.Fatalf("line after HLS retry missing in %q", tt.Texts())
	}
	if retryR.Y+retryR.H > afterR.Y+0.5 {
		t.Errorf("CJK+URL activity row (bottom=%.1f, rect=%+v) overlaps next row (top=%.1f, rect=%+v)", retryR.Y+retryR.H, retryR, afterR.Y, afterR)
	}
}

// A run's page shows its record's row of the queue, so its Delete removes
// the record, as the row's Remove from amdl does; a station run's goes alone.
func TestARunPagesDeleteRemovesItsRecord(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	now := time.Now()
	for _, tc := range []struct {
		job           domain.Job
		button, want  string
		confirm, path string
	}{
		{domain.Job{ID: "r", Type: "album", Status: domain.JobCompleted, Title: "Glass Weather", ResourceKind: domain.ResourceAlbum, ResourceID: "7", CreatedAt: now, FinishedAt: &now},
			"Remove from AMDL", "Remove “Glass Weather” from AMDL?", "Remove", "/api/v1/library/albums/7"},
		{domain.Job{ID: "s", Type: "station", Status: domain.JobCompleted, Title: "Chill Radio", CreatedAt: now, FinishedAt: &now},
			"Delete this download", "Delete “Chill Radio”?", "Delete", "/api/v1/downloads/s"},
	} {
		t.Run(tc.job.Type, func(t *testing.T) {
			// Capture the actual request. The album's resource ID differs from
			// the run ID even though either would produce the same dialog title.
			deleted := make(chan string, 1)
			a, _ := demoOver(t, map[string]http.HandlerFunc{
				"DELETE /api/v1/": func(w http.ResponseWriter, r *http.Request) {
					deleted <- r.URL.Path
					w.WriteHeader(http.StatusNoContent)
				},
			})
			openFixture(a, &store.Job{Job: tc.job})
			tt := ui.NewTester(a.View, 1280, 800)
			defer tt.Close()
			tt.Frame()
			if err := tt.Click(tc.button); err != nil {
				t.Fatalf("%s: no %q: %v in %q", tc.job.Type, tc.button, err, tt.Texts())
			}
			tt.Frame()
			if !tt.HasText(tc.want) {
				t.Fatalf("no %q in %q", tc.want, tt.Texts())
			}
			if err := tt.Click(tc.confirm); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-deleted:
				if got != tc.path {
					t.Errorf("DELETE %s, want %s", got, tc.path)
				}
			case <-time.After(testkit.Stall):
				t.Fatalf("confirming %q did not send DELETE %s", tc.want, tc.path)
			}
		})
	}
}

// An album downloaded in part opens on the album's page, with its record's
// share and the rest to download, not on the page of the run that holds
// only the songs added by hand ("1 / 1 finished"); a whole album opens on
// its run as before.
func TestAPartAlbumOpensItsRecordsPageNotItsRun(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	now := time.Now()
	for _, tc := range []struct {
		name string
		mark domain.ResourceMark
		part bool
		run  domain.JobStatus
	}{
		{"part, its song's run queued", domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "7", State: domain.RecordNone, TracksWanted: 1, ActiveJobID: "r"}, true, domain.JobQueued},
		{"part", domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "7", State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1}, true, ""},
		{"whole", domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "7", State: domain.RecordComplete, TracksDone: 6, TracksWanted: 6, WantedAll: true}, false, ""},
	} {
		a, _ := newTestApp(remoteSettings())
		run := domain.Job{ID: "r", Type: "album", Status: domain.JobCompleted, Title: "Glass Weather",
			ResourceKind: domain.ResourceAlbum, ResourceID: "7", TotalItems: 1, CreatedAt: now, FinishedAt: &now}
		if tc.run != "" {
			run.Status, run.FinishedAt = tc.run, nil
		}
		a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{run}})
		mark := tc.mark
		a.OpenAlbum(client.SearchHit{Type: "album", ID: "7", Name: "Glass Weather", URL: "https://music.apple.com/us/album/x/7", TrackCount: 6, Resource: &mark})
		tt := ui.NewTester(a.View, 1280, 800)
		tt.Frame()
		if got := tt.HasText("Remove from AMDL") || tt.HasText("Delete this download") || tt.HasText("Cancel"); got == tc.part {
			t.Errorf("%s: the run's page shows %v, want %v: %q", tc.name, got, !tc.part, tt.Texts())
		}
		share := false
		for _, txt := range tt.Texts() {
			share = share || strings.HasSuffix(txt, " / 6")
		}
		if share != tc.part {
			t.Errorf("%s: the share shows %v: %q", tc.name, share, tt.Texts())
		}
		if _, ok := tt.Find("Download the rest of Glass Weather"); ok != tc.part {
			t.Errorf("%s: the rest's button shows %v: %q", tc.name, ok, tt.Texts())
		}
	}
}

// A song's run holds that one song of its album; the album's other songs
// are not waiting with it, whatever else the page knows of them.
func TestASongRunsPageLeavesTheOtherSongsOfItsAlbumOffTheQueue(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Settings.HideSidebar = true
	now := time.Now()
	j := &store.Job{Job: domain.Job{ID: "run", Type: "song", Status: domain.JobRunning, Title: "Two", ArtistName: "Someone",
		ResourceKind: domain.ResourceAlbum, ResourceID: "7", TotalItems: 1, CreatedAt: now, StartedAt: &now},
		Items: []domain.JobItem{{ID: "i2", Index: 1, AdamID: "b", Title: "Two", Status: domain.ItemDownloading, Progress: domain.ItemProgress{Resolved: true, Download: 0.3}}}}
	openFixture(a, j)
	p := &a.Store.Search.Album
	p.Status, p.Album = store.SearchReady, client.Album{ID: "7", Title: "Album", ArtistName: "Someone", Tracks: []client.AlbumTrack{
		{ID: "a", TrackNumber: 1, Name: "One", DurationMS: 61_000},
		{ID: "b", TrackNumber: 2, Name: "Two", DurationMS: 62_000},
		{ID: "c", TrackNumber: 3, Name: "Three", DurationMS: 63_000},
	}}
	tt := ui.NewTester(detailView(a), 1280, 800)
	tt.Frame()
	if tt.HasText("Waiting") {
		t.Errorf("a song's run shows songs it does not hold as waiting: %q", tt.Texts())
	}
	if !tt.HasText("30%") {
		t.Errorf("the run's own song does not show its progress: %q", tt.Texts())
	}
}

// Activity logs with hundreds of entries are virtualized by ui.List so only the
// visible rows are built per frame.
func TestDetailActivityListVirtualizesManyEvents(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Settings.HideSidebar = true
	now := time.Now()
	j := detailFixture(now)
	j.Activity = make([]store.Activity, 500)
	for i := range j.Activity {
		j.Activity[i] = store.Activity{
			At:   now.Add(-time.Duration(i) * time.Second),
			Text: fmt.Sprintf("Event number %03d", i),
			Kind: store.ActivityInfo,
		}
	}
	openFixture(a, j)
	tt := stillTester(detailView(a), 1280, 800)
	defer tt.Close()
	if !tt.HasText("Event number 000") {
		t.Fatalf("first activity row missing: %q", tt.Texts())
	}
	if tt.HasText("Event number 499") {
		t.Errorf("offscreen activity row 499 was built; activity list is not virtualized")
	}
	// A permanently truncated list would also pass the first-screen check.
	a.activityList.ScrollTo(0, a.activityList.MaxY())
	for range 3 {
		tt.Frame()
	}
	if !tt.HasText("Event number 499") || tt.HasText("Event number 000") {
		t.Fatal("last activity did not replace the first after scrolling to the end")
	}
	a.activityList.ScrollTo(0, 0)
	tt.Frame()
	if !tt.HasText("Event number 000") || tt.HasText("Event number 499") {
		t.Fatal("first activity did not return after scrolling back")
	}
}

// Hiding the window defers SSE account invalidation fetches until the window
// is visible again, and once visible an idle live window does not poll.
func TestWindowHiddenPausesServerPolling(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	var polls atomic.Int32
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/accounts": func(w http.ResponseWriter, _ *http.Request) {
			n := polls.Add(1)
			testkit.Reply(w, http.StatusOK, client.AccountList{
				Accounts: []client.Account{{ID: fmt.Sprintf("a%d", n), Region: "us", Default: true, Enabled: true, State: client.AccountActive}},
			})
		},
	})
	now := time.Now()
	a.Store.SetClock(func() time.Time { return now })
	a.Screen = ScreenQueue

	tt := stillTester(a.View, 1280, 800)
	run(func() bool {
		tt.Frame()
		return a.Store.Conn.Phase == client.Live && len(a.Store.Server.Accounts) == 1 && a.Store.Server.Accounts[0].ID == "a1"
	})

	tt.SetWindowHidden(true)
	a.Store.ApplyMessage(domain.DownloadFeedMessage{
		Type:         "state_invalidated",
		Invalidation: &domain.StateInvalidation{Domain: domain.StateAccounts, Rev: 1},
	})
	a.SyncStore()
	now = now.Add(2 * store.ServerEvery)
	tt.Advance(2 * store.ServerEvery)
	if got := polls.Load(); got != 1 {
		t.Errorf("hidden window polled accounts %d times over 2*ServerEvery, want 1 total", got)
	}

	tt.SetWindowHidden(false)
	run(func() bool {
		tt.Frame()
		return len(a.Store.Server.Accounts) == 1 && a.Store.Server.Accounts[0].ID == "a2"
	})

	// Once caught up and visible with no new invalidation, idle time sends zero polls.
	now = now.Add(2 * store.ServerEvery)
	tt.Advance(2 * store.ServerEvery)
	if got := polls.Load(); got != 2 {
		t.Errorf("idle visible live window polled accounts %d times, want 2 total", got)
	}
}

// Regression test for #303: continuous scrolling in a 48-track multi-disc
// album during an active download must keep scroll anchoring exact across
// interleaved SSE progress Sync ticks, preserve scene reuse without per-frame
// full-window SetThemes repaints, and settle cleanly after scrollHold+fadeOut.
func TestAlbumTrackListScrollDuringDownloadAvoidsFullWindowRepaints(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.FlatBackdrop = true
	a.EdgeFades = true

	now := time.Now()
	const totalTracks = 48
	tracks := make([]client.AlbumTrack, totalTracks)
	items := make([]domain.JobItem, totalTracks)
	doneProg := domain.ItemProgress{Resolved: true, Download: 1, Decrypt: 1, Remuxed: true, Verified: true, Tagged: true, Saved: true}
	for i := range totalTracks {
		disc := 1
		num := i + 1
		if i >= 24 {
			disc = 2
			num = i - 23
		}
		adamID := fmt.Sprintf("trk-%02d", i+1)
		title := fmt.Sprintf("Soundtrack Track %02d", i+1)
		tracks[i] = client.AlbumTrack{
			ID: adamID, DiscNumber: disc, TrackNumber: num,
			Name: title, ArtistName: "Composer", DurationMS: 185000,
		}
		st := domain.ItemQueued
		prog := domain.ItemProgress{}
		var size int64
		switch {
		case i < 10:
			st, prog, size = domain.ItemCompleted, doneProg, 12_000_000
		case i == 10 || i == 11:
			st = domain.ItemDownloading
			prog = domain.ItemProgress{Resolved: true, Download: 0.25}
		}
		items[i] = domain.JobItem{
			ID: fmt.Sprintf("it-%02d", i+1), JobID: "j-48", Index: i + 1,
			AdamID: adamID, Title: title, Status: st, Progress: prog,
			Codec: "alac", BitDepth: 16, SampleRate: 44100, FileSize: size, DurationMS: 185000,
		}
	}

	job := domain.Job{
		ID: "j-48", Type: "album", Status: domain.JobRunning,
		Input:        "https://music.apple.com/cn/album/ost/4800",
		ResourceKind: domain.ResourceAlbum, ResourceID: "4800",
		Title: "OST Vol.3", ArtistName: "Composer", Storefront: "cn",
		TotalItems: totalTracks, CompletedItems: 10, CreatedAt: now, StartedAt: &now,
	}
	a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{job}})
	a.Store.Job("j-48").Items = items
	a.OpenJob("j-48")
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Album = client.Album{
		ID: "4800", Title: "OST Vol.3", ArtistName: "Composer",
		DiscCount: 2, TrackCount: totalTracks, Tracks: tracks,
	}
	a.Sync()

	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetScale(1)
	tt.SetDark(true)
	for range 10 {
		tt.Advance(30 * time.Millisecond)
	}

	scrollPt := ui.Point{X: 500, Y: 560}
	// Enter active scrolling and scroll past the first few rows so the viewport
	// sits mid-row (where a stale height wipe would jump).
	tt.Scroll(scrollPt, 0, 80)
	tt.Frame()
	if !a.sig.scrolling.Peek() {
		t.Fatal("expected scrolling signal to become true after first scroll")
	}

	// Capture steady-state scrolled counter and verify consecutive scroll frames
	// neither re-run scrollbars/SetThemes nor lose scene-op reuse.
	scrolledAfterStart := a.sig.scrolled.Peek()
	var anchorTitle string
	var anchorBefore ui.Rect
	for i := range totalTracks {
		name := fmt.Sprintf("Soundtrack Track %02d", i+1)
		if r, ok := tt.Find(name); ok && r.Y > 420 && r.Y < 680 {
			anchorTitle, anchorBefore = name, r
			break
		}
	}
	if anchorTitle == "" {
		t.Fatalf("no visible anchor track found in %q", tt.Texts())
	}

	statsBefore := tt.Stats()
	const steps = 4
	const stepDY float32 = 12
	for step := range steps {
		// Simulate an SSE progress tick on active tracks before each scroll step.
		a.Store.Job("j-48").Items[10].Progress.Download = 0.30 + float64(step)*0.1
		a.Store.Job("j-48").Items[11].Progress.Download = 0.28 + float64(step)*0.08
		a.Sync()
		tt.Scroll(scrollPt, 0, stepDY)
		tt.Frame()
	}
	statsAfter := tt.Stats()

	if got := a.sig.scrolled.Peek(); got != scrolledAfterStart {
		t.Errorf("continuous scrolling bumped sig.scrolled from %d to %d (redundant SetThemes / scrollbar wakeups)", scrolledAfterStart, got)
	}
	if statsAfter.Reused <= statsBefore.Reused {
		t.Errorf("expected scene-op reuse during active scrolling (before=%d after=%d); full-window markAll(dirtyPaint) likely fired", statsBefore.Reused, statsAfter.Reused)
	}
	anchorAfter, ok := tt.Find(anchorTitle)
	if !ok {
		t.Fatalf("anchor track %q jumped out of view after %d steps", anchorTitle, steps)
	}
	wantShift := float32(steps) * stepDY
	if got := anchorBefore.Y - anchorAfter.Y; abs32(got-wantShift) > 1.5 {
		t.Fatalf("after interleaved Sync+Scroll(+%.0f), %q moved %.1f DIPs (want %.1f)", wantShift, anchorTitle, got, wantShift)
	}

	// Upward scroll immediately after an SSE Sync must move upward, never snap back down.
	a.Store.Job("j-48").Items[10].Progress.Download = 0.85
	a.Sync()
	tt.Scroll(scrollPt, 0, -24)
	tt.Frame()
	anchorUp, ok := tt.Find(anchorTitle)
	if !ok {
		t.Fatalf("anchor track %q jumped out of view on upward scroll", anchorTitle)
	}
	if got := anchorUp.Y - anchorAfter.Y; abs32(got-24) > 1.5 {
		t.Fatalf("after Sync+Scroll(-24), %q moved %.1f DIPs (want +24.0)", anchorTitle, got)
	}

	// Settle the 500ms AlbumBar live-progress animation from the SSE tick above
	// while remaining inside scrollHold (700ms, alpha still 0.34), then
	// verify re-invoking syncThemeAlpha via bumpScrolled repaints zero nodes.
	tt.Advance(520 * time.Millisecond)
	paintedBeforeBump := tt.Stats().Painted
	a.bumpScrolled()
	tt.Frame()
	if got := tt.Stats().Painted; got != paintedBeforeBump {
		t.Errorf("bumpScrolled with unchanged alpha repainted %d nodes (want 0)", got-paintedBeforeBump)
	}

	// Scrolling again at ~650ms (< scrollHold) from the previous scroll must
	// re-arm the hold timer so scrolling stays true past 700ms.
	tt.Advance(80 * time.Millisecond)
	tt.Scroll(scrollPt, 0, 12)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !a.sig.scrolling.Peek() {
		t.Error("expected scrolling signal to stay true after scrollHold re-armed on follow-up scroll")
	}

	// After scrollHold + scrollFadeOut elapse from the last scroll, scrolling clears cleanly with zero diagnostics.
	tt.Advance(scrollHold + scrollFadeOut + 100*time.Millisecond)
	tt.Frame()
	if a.sig.scrolling.Peek() {
		t.Error("expected scrolling signal to clear after scrollHold elapsed")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("Untracked diagnostics: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("OwnedWrites diagnostics: %v", w)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Errorf("StaticEffects diagnostics: %v", st)
	}
}

// Regression test: attaching a WaitNotice to an active track surfaces the
// localized slow/timeout label and reason inline without shifting the height
// of either the detail track rows or the queue hero (0px layout shift).
func TestWaitNoticeDisplaysReasonWithZeroHeightShift(t *testing.T) {
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Settings.HideSidebar = true
	now := time.Now()
	j := openFixture(a, detailFixture(now))
	j.Items[6].Status = domain.ItemSaving
	j.Items[6].Progress = domain.ItemProgress{Resolved: true, Download: 1, Decrypt: 1, Remuxed: true, Verified: true}
	tt := stillTester(a.View, 1280, 800)
	now = a.uiCtx().Now()
	a.Sync()
	tt.Frame()

	nextBefore, ok := tt.Find("Track Number 8")
	if !ok {
		t.Fatal("Track Number 8 not found before WaitNotice")
	}
	j.Items[6].WaitNotice = &domain.WaitNotice{
		Code:   domain.WaitCoverTimeout,
		Stage:  "enrich",
		Since:  now.Add(-8 * time.Second),
		Detail: "cover 5000x5000 slow on CDN; switching edge",
	}
	a.Sync()
	tt.Frame()

	texts := strings.Join(tt.Texts(), " | ")
	if !strings.Contains(texts, "Cover slow") || !strings.Contains(texts, "Cover CDN slow, switching edge (8s)") {
		t.Fatalf("detail view missing localized wait notice text: %s", texts)
	}
	nextAfter, ok := tt.Find("Track Number 8")
	if !ok {
		t.Fatal("Track Number 8 not found after WaitNotice")
	}
	if nextAfter.Y != nextBefore.Y {
		t.Fatalf("WaitNotice shifted Track Number 8 Y from %.1f to %.1f (want 0px height change)", nextBefore.Y, nextAfter.Y)
	}

	// Queue hero must also keep exact single-line height when WaitNotice toggles.
	a.Screen = ScreenQueue
	j.Items[6].WaitNotice = nil
	a.Sync()
	tt.Frame()
	detailsBefore, ok := tt.Find("Details")
	if !ok {
		t.Fatal("hero Details button not found before WaitNotice")
	}
	j.Items[6].WaitNotice = &domain.WaitNotice{
		Code:   domain.WaitCoverTimeout,
		Stage:  "enrich",
		Since:  now.Add(-8 * time.Second),
		Detail: "cover 5000x5000 slow on CDN; switching edge",
	}
	a.Sync()
	tt.Frame()
	heroTexts := strings.Join(tt.Texts(), " | ")
	if !strings.Contains(heroTexts, "Cover CDN slow, switching edge (8s)") {
		t.Fatalf("queue hero missing aggregated wait notice: %s", heroTexts)
	}
	detailsAfter, ok := tt.Find("Details")
	if !ok {
		t.Fatal("hero Details button not found after WaitNotice")
	}
	if detailsAfter.Y != detailsBefore.Y || detailsAfter.H != detailsBefore.H {
		t.Fatalf("WaitNotice shifted queue hero layout: before=%+v after=%+v", detailsBefore, detailsAfter)
	}
}

func TestPageArtistAllowsMusicVideoJob(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	j := &store.Job{
		Job: domain.Job{
			ID:         "job-mv",
			Type:       "music-video",
			Storefront: "jp",
			ArtistName: "YOASOBI",
			ArtistURL:  "https://music.apple.com/jp/artist/yoasobi/1490256993",
		},
	}
	var got artistByline
	tt := ui.NewTester(func() {
		a.ensureSignals()
		line := a.jobByline(func() *store.Job { return j })
		got = line()
	}, 800, 600)
	t.Cleanup(tt.Close)
	if len(got.Credits) != 1 || got.Credits[0].ID != "1490256993" || got.Credits[0].Name != "YOASOBI" || got.Storefront != "jp" {
		t.Fatalf("jobByline(music-video) = %+v, want artist 1490256993 in jp", got)
	}
}

// Regression test: on a 1,000-track mobile job detail screen, a single-item
// status transition (which bumps revJobStatus globally) must wake only that
// track's memoized trackRowMobile bindings and leave all 999 unrelated rows idle.
func TestMobileTrackRowSingleItemStatusTickDoesNotRecomputeUnrelatedRows(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	const totalTracks = 1000
	now := time.Now()
	started := now.Add(-2 * time.Minute)

	a, _ := newTestApp(remoteSettings())
	a.Settings.HideSidebar = true

	dj := domain.Job{
		ID:             "mobile-big-job",
		Type:           "playlist",
		Status:         domain.JobRunning,
		Title:          "Mega Playlist 1000",
		ArtistName:     "Various Artists",
		TotalItems:     totalTracks,
		CompletedItems: 400,
		CreatedAt:      started,
		StartedAt:      &started,
	}
	items := make([]domain.JobItem, totalTracks)
	for i := range totalTracks {
		st := domain.ItemQueued
		var prog domain.ItemProgress
		switch {
		case i < 400:
			st = domain.ItemCompleted
			prog = domain.ItemProgress{Resolved: true, Download: 1, Decrypt: 1, Remuxed: true, Verified: true, Tagged: true, Saved: true}
		case i == 400 || i == 401:
			st = domain.ItemDownloading
			prog = domain.ItemProgress{Resolved: true, Download: 0.35}
		}
		items[i] = domain.JobItem{
			ID:         fmt.Sprintf("m-it-%04d", i),
			JobID:      dj.ID,
			Index:      i + 1,
			Title:      fmt.Sprintf("Mobile Track %04d", i+1),
			DurationMS: 210_000,
			Status:     st,
			Progress:   prog,
		}
	}
	a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{dj}})
	held := a.Store.Job(dj.ID)
	held.Items = items
	a.OpenJob(dj.ID)

	// Phone viewport (390x844) mounts albumScreenMobile -> pageTracksMobile -> trackRowMobile.
	tt := stillTester(a.View, 390, 844)
	if got := len(a.sig.itemRevs); got != totalTracks {
		t.Fatalf("expected %d mounted mobile trackRow itemRevs, got %d", totalTracks, got)
	}
	_ = a.Store.TakeDirty()
	tt.Frame()

	// 1. Non-terminal progress tick on track 401: only that row should evaluate.
	progItem := held.Items[401]
	progItem.Progress.Download = 0.72
	progPayload, err := json.Marshal(progItem)
	if err != nil {
		t.Fatal(err)
	}
	beforeProg := tt.Stats()
	a.Store.ApplyEvent(dj.ID, domain.Event{
		ID:        10,
		JobID:     dj.ID,
		ItemID:    progItem.ID,
		Type:      domain.EventItemProgress,
		Payload:   progPayload,
		CreatedAt: now,
	})
	a.SyncStore()
	tt.Frame()
	dProg := statsDelta(beforeProg, tt.Stats())
	t.Logf("N=%d progress tick: Bindings=%d Made=%d", totalTracks, dProg.Bindings, dProg.Made)
	if dProg.Made != 0 {
		t.Errorf("single-item progress tick rebuilt %d elements (want 0)", dProg.Made)
	}
	if dProg.Bindings > 60 {
		t.Errorf("single-item progress tick woke %d bindings across %d mobile rows (want <= 60; unrelated rows must stay idle)", dProg.Bindings, totalTracks)
	}

	// 2. Status transition on track 400 (ItemDownloading -> ItemCompleted), which
	// escalates to global DirtyJobStatus / revJobStatus: unrelated 999 rows must
	// still remain idle because trackRowMobile subscribes only to itemRev.
	doneItem := held.Items[400]
	doneItem.Status = domain.ItemCompleted
	doneItem.Progress = domain.ItemProgress{Resolved: true, Download: 1, Decrypt: 1, Remuxed: true, Verified: true, Tagged: true, Saved: true}
	donePayload, err := json.Marshal(doneItem)
	if err != nil {
		t.Fatal(err)
	}
	beforeStatus := tt.Stats()
	a.Store.ApplyEvent(dj.ID, domain.Event{
		ID:        11,
		JobID:     dj.ID,
		ItemID:    doneItem.ID,
		Type:      domain.EventItemCompleted,
		Payload:   donePayload,
		CreatedAt: now.Add(time.Second),
	})
	a.SyncStore()
	tt.Frame()
	dStatus := statsDelta(beforeStatus, tt.Stats())
	t.Logf("N=%d status transition: Bindings=%d Made=%d", totalTracks, dStatus.Bindings, dStatus.Made)
	if dStatus.Bindings > 100 {
		t.Errorf("single-item status transition woke %d bindings across %d mobile rows (want <= 100; unrelated rows must stay idle)", dStatus.Bindings, totalTracks)
	}
	gotItem, idx, ok := a.Store.JobItem(dj.ID, doneItem.ID)
	if !ok || idx != 400 || gotItem.Status != domain.ItemCompleted {
		t.Fatalf("Store.JobItem after status tick = (%+v, %d, %v), want Completed at idx 400", gotItem, idx, ok)
	}
	assertZeroDiagnostics(t, tt, "mobile-single-item-status-tick")
}
