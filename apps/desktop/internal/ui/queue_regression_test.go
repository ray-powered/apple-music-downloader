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
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func queueRegApp(t *testing.T, custom func(http.ResponseWriter, *http.Request) bool) (*App, func(func() bool)) {
	t.Helper()
	c := testkit.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if custom != nil && custom(w, r) {
			return
		}
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events"):
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			<-r.Context().Done()
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/downloads":
			testkit.Reply(w, http.StatusOK, client.DownloadList{})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/downloads/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/downloads/")
			testkit.Reply(w, http.StatusOK, client.DownloadDetail{Job: domain.Job{ID: id}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/summary":
			testkit.Reply(w, http.StatusOK, client.LibrarySummary{})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/library/"):
			testkit.Reply(w, http.StatusOK, map[string]any{"items": []any{}, "total": 0})
		default:
			http.NotFound(w, r)
		}
	}))
	a, run := threadApp(t, remoteSettings(), c, nil)
	a.Settings.HideSidebar = true
	// Wait for FollowFeed's initial snapshot AND Live SSE stream so a late
	// empty snapshot cannot arrive mid-test and wipe seeded jobs or DetailID.
	run(func() bool { return a.Store.Loaded && a.Store.Conn.Phase == client.Live })
	return a, run
}

func clickSeq(t *testing.T, tt *ui.Tester, labels ...string) {
	t.Helper()
	for _, lbl := range labels {
		if err := tt.Click(lbl); err != nil {
			t.Fatalf("click %q (texts=%q): %v", lbl, tt.Texts(), err)
		}
		tt.Frame()
	}
}

func openRowMenuItem(t *testing.T, tt *ui.Tester, row, item string) []string {
	t.Helper()
	if err := tt.RightClick(row); err != nil {
		t.Fatalf("right-click %s: %v", row, err)
	}
	tt.Frame()
	menu := tt.Menu()
	if item != "" {
		if err := tt.ChooseMenuItem(item); err != nil {
			t.Fatalf("choose %q on %s (menu=%q): %v", item, row, menu, err)
		}
	}
	return menu
}

func stepFrames(tt *ui.Tester, n int, dt time.Duration) {
	for range n {
		tt.Advance(dt)
	}
}

func TestQueueTopPrependAndDeepScrollAnchor(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	now := time.Now()
	mkDone := func(id, res string, mins int) (domain.Job, store.Record) {
		at := now.Add(-time.Duration(mins) * time.Minute)
		return domain.Job{ID: id, Type: "album", Status: domain.JobCompleted, ResourceKind: domain.ResourceAlbum, ResourceID: res, Title: "Album " + res, ArtistName: "Band", TotalItems: 1, CompletedItems: 1, CreatedAt: at, UpdatedAt: at, FinishedAt: &at},
			store.Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: res}, Name: "Album " + res, By: "Band", ResolvedAt: true, ActivityAt: at, Rollup: domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1}}
	}
	seed := func(n int) (*App, *ui.Tester, []domain.Job, []store.Record) {
		a, _ := newTestApp(remoteSettings())
		a.Screen, a.PageMotion, a.Settings.HideSidebar = ScreenQueue, true, true
		jobs, recs := make([]domain.Job, n), make([]store.Record, n)
		for i := range n {
			jobs[i], recs[i] = mkDone(fmt.Sprintf("old-%d", i), fmt.Sprintf("80%02d", i), i+30)
		}
		a.Store.ApplySnapshot(client.DownloadList{StatusCounts: domain.JobStatusCounts{Completed: n, Total: n}, Downloads: jobs})
		a.Store.SeedQueue(recs)
		a.Sync()
		tt := ui.NewTester(a.View, 1280, 800)
		t.Cleanup(tt.Close)
		stepFrames(tt, 10, 20*time.Millisecond)
		return a, tt, jobs, recs
	}
	o0, o1 := int64(0), int64(1)
	active := []domain.Job{
		{ID: "act-run", Type: "album", Status: domain.JobRunning, ResourceKind: domain.ResourceAlbum, ResourceID: "act-1", Title: "Running", ArtistName: "Band", TotalItems: 10, CreatedAt: now, UpdatedAt: now},
		{ID: "act-q1", Type: "album", Status: domain.JobQueued, ResourceKind: domain.ResourceAlbum, ResourceID: "act-2", Title: "Queued 1", ArtistName: "Band", TotalItems: 8, QueueOrder: &o0, CreatedAt: now, UpdatedAt: now},
		{ID: "act-q2", Type: "album", Status: domain.JobQueued, ResourceKind: domain.ResourceAlbum, ResourceID: "act-3", Title: "Queued 2", ArtistName: "Band", TotalItems: 8, QueueOrder: &o1, CreatedAt: now, UpdatedAt: now},
	}

	t.Run("top_prepend_keeps_top_visible", func(t *testing.T) {
		a, tt, doneJobs, doneRecs := seed(15)
		a.Store.ApplySnapshot(client.DownloadList{StatusCounts: domain.JobStatusCounts{Running: 1, Queued: 2, Completed: len(doneJobs), Total: len(doneJobs) + 3}, Downloads: append(slices.Clone(active), doneJobs...)})
		a.Sync()
		stepFrames(tt, 25, 20*time.Millisecond)
		area, up := a.qf.listArea.Bounds(), queueRowBounds(t, a, "up-next")
		if y := a.qf.listScroll.Y(); y > 1 || up.Y < area.Y-1 || up.Y+up.H <= area.Y+1 {
			t.Fatalf("top prepend scrolled away: scrollY=%.1f upNext=%+v area=%+v", y, up, area)
		}
		jobs, recs := make([]domain.Job, 25+len(doneJobs)), make([]store.Record, 25+len(doneRecs))
		for i := range 25 {
			jobs[i], recs[i] = mkDone(fmt.Sprintf("new-%d", i), fmt.Sprintf("90%02d", i), i+1)
		}
		copy(jobs[25:], doneJobs)
		copy(recs[25:], doneRecs)
		a.Store.ApplySnapshot(client.DownloadList{StatusCounts: domain.JobStatusCounts{Completed: len(jobs), Total: len(jobs)}, Downloads: jobs})
		a.Store.SeedQueue(recs)
		a.Sync()
		stepFrames(tt, 25, 20*time.Millisecond)
		if el, ok := a.qf.rowEls["rec:album:9000"]; a.qf.listScroll.Y() > 1 || !ok || !el.Valid() || len(tt.Untracked()) > 0 {
			t.Fatalf("25-row prepend: scrollY=%.1f newest=%v untracked=%v", a.qf.listScroll.Y(), ok, tt.Untracked())
		}
	})

	t.Run("deep_scroll_stays_anchored", func(t *testing.T) {
		a, tt, doneJobs, doneRecs := seed(25)
		for range 4 {
			tt.Scroll(ui.Point{X: 700, Y: 600}, 0, 120)
			tt.Frame()
		}
		area := a.qf.listArea.Bounds()
		var anchor string
		var beforeY float32
		for i := range 25 {
			if k := fmt.Sprintf("rec:album:80%02d", i); a.qf.rowEls[k].Valid() {
				if b := a.qf.rowEls[k].Bounds(); b.Y > area.Y+40 && b.Y+b.H < area.Y+area.H-40 {
					anchor, beforeY = k, b.Y
					break
				}
			}
		}
		if anchor == "" || a.qf.listScroll.Y() < 100 {
			t.Fatalf("expected deep scroll anchor: scrollY=%.1f anchor=%q", a.qf.listScroll.Y(), anchor)
		}
		newJobs, newRecs := slices.Clone(active[:2]), make([]store.Record, 3+len(doneRecs))
		for i := range 3 {
			jj, rr := mkDone(fmt.Sprintf("n-%d", i), fmt.Sprintf("91%02d", i), i+1)
			newJobs, newRecs[i] = append(newJobs, jj), rr
		}
		a.Store.ApplySnapshot(client.DownloadList{StatusCounts: domain.JobStatusCounts{Running: 1, Queued: 1, Completed: len(newRecs), Total: len(newJobs) + len(doneJobs)}, Downloads: append(newJobs, doneJobs...)})
		copy(newRecs[3:], doneRecs)
		a.Store.SeedQueue(newRecs)
		a.Sync()
		stepFrames(tt, 25, 20*time.Millisecond)
		if afterY := queueRowBounds(t, a, anchor).Y; math.Abs(float64(afterY-beforeY)) > 1.5 {
			t.Fatalf("deep-scroll anchor %q drifted: before=%.1f after=%.1f", anchor, beforeY, afterY)
		}
	})
}

func TestStandaloneMVFollowAndPhoneActions(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	const mvID = "159000111"
	now := time.Now()
	mkMV := func(id string, st domain.JobStatus, dt time.Duration) domain.Job {
		j := domain.Job{ID: id, Type: "music-video", Status: st, Input: "https://music.apple.com/jp/music-video/hero/" + mvID, ResourceKind: domain.ResourceMusicVideo, ResourceID: mvID, Title: "Hero", ArtistName: "YOASOBI", Storefront: "jp", TotalItems: 1, CreatedAt: now.Add(dt), UpdatedAt: now.Add(dt)}
		if st == domain.JobCompleted {
			j.CompletedItems, j.FinishedAt = 1, &now
		}
		return j
	}
	oldItems := []domain.JobItem{{ID: "i1", JobID: "mv-1", Index: 1, AdamID: mvID, Kind: "music-video", Title: "Hero", Status: domain.ItemCompleted, OutputPath: "/videos/Hero.mp4"}}

	// Each subtest gets its own store, UI thread and server. Both layouts
	// redownload the same completed mv-1 into a fresh mv-2.
	runMV := mkMV("mv-run-ph", domain.JobRunning, 20*time.Second)
	runMV.ResourceID = "159000222"
	jobs := map[string]domain.Job{
		"mv-1":      mkMV("mv-1", domain.JobCompleted, 0),
		"mv-2":      mkMV("mv-2", domain.JobQueued, 2*time.Second),
		"mv-run-ph": runMV,
	}
	mvHandler := func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/music-videos":
			testkit.Reply(w, http.StatusOK, map[string]any{
				"items": []client.MusicVideoRecord{{
					MusicVideo: domain.MusicVideo{
						ID: mvID, Name: "Hero", ArtistName: "YOASOBI", ResolvedAt: &now,
						Rollup: domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1},
					},
					ActivityAt: now,
				}},
				"total": 1,
			})
			return true
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/music-videos/"+mvID:
			testkit.Reply(w, http.StatusOK, map[string]any{
				"pinned_storefront": "jp",
				"tracks": []map[string]any{{
					"song_id": mvID,
					"files": []map[string]any{{
						"slot": "main", "audio_state": domain.AudioDone,
						"path": "/videos/Hero.mp4", "codec": "h264", "quality_label": "1080p",
					}},
				}},
			})
			return true
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/library/music-videos/"+mvID+"/reset":
			testkit.Reply(w, http.StatusOK, map[string]any{"slots": 1, "job": jobs["mv-2"]})
			return true
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/downloads/") && !strings.HasSuffix(r.URL.Path, "/events"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/downloads/")
			j, ok := jobs[id]
			if !ok {
				return false
			}
			var items []domain.JobItem
			if id == "mv-1" {
				items = oldItems
			}
			testkit.Reply(w, http.StatusOK, client.DownloadDetail{Job: j, Items: items})
			return true
		}
		return false
	}

	t.Run("desktop_mv_redownload_and_guards", func(t *testing.T) {
		a, run := queueRegApp(t, mvHandler)
		a.Screen = ScreenQueue
		a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{jobs["mv-1"]}})
		a.Store.Job("mv-1").Items = oldItems
		a.OpenJob("mv-1")
		a.Sync()
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()
		clickSeq(t, tt, locales.AlbumDownloadAgainLabel("Hero"))
		run(func() bool {
			return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
		})
		tt.Frame()
		clickSeq(t, tt, locales.ActionDownloadAgain())
		run(func() bool { return a.Store.Job("mv-2") != nil })
		a.Sync()
		tt.Frame()
		if a.Store.DetailID != "mv-2" || !tt.HasText(locales.ActionPause()) || tt.HasText("Hero.mp4") {
			t.Fatalf("desktop MV redownload: id=%q pause=%v oldFile=%v", a.Store.DetailID, tt.HasText(locales.ActionPause()), tt.HasText("Hero.mp4"))
		}
		other, canc, late := mkMV("mv-other", domain.JobQueued, 10*time.Second), mkMV("mv-2", domain.JobCancelled, 11*time.Second), mkMV("mv-late", domain.JobRunning, 12*time.Second)
		other.ResourceID = "999999"
		a.Store.ApplyMessage(domain.DownloadFeedMessage{Type: "download_upserted", Job: &other})
		a.Store.ApplyMessage(domain.DownloadFeedMessage{Type: "download_upserted", Job: &canc})
		a.Store.ApplyMessage(domain.DownloadFeedMessage{Type: "resource_updated", ResourceKind: domain.ResourceMusicVideo, ResourceID: mvID, Resource: client.MusicVideoRecord{MusicVideo: domain.MusicVideo{ID: mvID, Name: "Hero"}, ActiveJobID: "mv-late"}})
		a.Sync()
		if a.Screen != ScreenAlbum || a.Store.DetailID != "mv-2" {
			t.Fatalf("guards disturbed detail: screen=%v id=%q", a.Screen, a.Store.DetailID)
		}
		a.Store.ApplyMessage(domain.DownloadFeedMessage{Type: "download_upserted", Job: &late})
		a.Sync()
		if a.Store.DetailID != "mv-late" {
			t.Fatalf("late active MV did not attach: id=%q", a.Store.DetailID)
		}
		a.Back()
		a.OpenJob("mv-1")
		a.Sync()
		if a.Store.DetailID != "mv-1" {
			t.Fatalf("historical MV jumped to %q", a.Store.DetailID)
		}
		a.Back()
		a.Sync()
		bg := mkMV("mv-bg", domain.JobQueued, 13*time.Second)
		a.Store.ApplyMessage(domain.DownloadFeedMessage{Type: "download_upserted", Job: &bg})
		a.Sync()
		if a.Screen != ScreenQueue || a.Store.DetailID != "" {
			t.Fatalf("queue MV reopened detail: screen=%v id=%q", a.Screen, a.Store.DetailID)
		}
	})

	phone := func(t *testing.T, a *App) *ui.Tester {
		ph := ui.NewTesterWith(a.View, 390, 844, ui.TesterOptions{Now: now, ReduceMotion: true, Preferences: ui.Preferences{ReduceMotion: true}})
		t.Cleanup(ph.Close)
		// SubmitHit and the delayed Starting label must use the same clock.
		a.Store.SetClock(ph.Now)
		return ph
	}
	t.Run("phone_running_mv_pause", func(t *testing.T) {
		paused := make(chan struct{}, 1)
		a, _ := queueRegApp(t, func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method != http.MethodPost || r.URL.Path != "/api/v1/downloads/mv-run-ph/cancel" {
				return mvHandler(w, r)
			}
			select {
			case paused <- struct{}{}:
			default:
			}
			testkit.Reply(w, http.StatusOK, map[string]any{"status": "cancelled"})
			return true
		})
		ph := phone(t, a)
		a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{jobs["mv-run-ph"], jobs["mv-1"]}})
		a.OpenJob("mv-run-ph")
		a.Sync()
		ph.Frame()
		clickSeq(t, ph, locales.ActionMoreActions(), locales.ActionPause())
		testkit.Await(t, paused)
	})
	t.Run("phone_completed_mv_download_again", func(t *testing.T) {
		a, run := queueRegApp(t, mvHandler)
		ph := phone(t, a)
		a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{jobs["mv-1"]}})
		a.OpenJob("mv-1")
		a.Sync()
		ph.Frame()
		clickSeq(t, ph, locales.ActionMoreActions(), locales.ActionDownloadAgain())
		run(func() bool {
			return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
		})
		ph.Frame()
		clickSeq(t, ph, locales.ActionDownloadAgain())
		run(func() bool { return a.Store.Job("mv-2") != nil })
		a.Sync()
		ph.Frame()
		if a.Store.DetailID != "mv-2" {
			t.Fatalf("phone MV redownload did not follow mv-2: id=%q", a.Store.DetailID)
		}
	})
	t.Run("phone_album_starting", func(t *testing.T) {
		releaseSubmit := make(chan struct{})
		defer close(releaseSubmit)
		submitted := make(chan struct{}, 1)
		a, _ := queueRegApp(t, func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method != http.MethodPost || r.URL.Path != "/api/v1/downloads" {
				return false
			}
			select {
			case submitted <- struct{}{}:
			default:
			}
			select {
			case <-releaseSubmit:
			case <-r.Context().Done():
			}
			testkit.Reply(w, http.StatusAccepted, map[string]any{})
			return true
		})
		ph := phone(t, a)
		hit := client.SearchHit{Type: "album", ID: "alb-start", Name: "Slow Start", URL: "https://music.apple.com/us/album/slow-start/alb-start"}
		a.OpenAlbum(hit)
		a.Sync()
		ph.Frame()
		clickSeq(t, ph, locales.TileDownloadItem(hit.Name))
		testkit.Await(t, submitted)
		if ph.HasText(locales.LinkStarting()) {
			t.Fatal("phone album showed Starting before the delay")
		}
		ph.Advance(statusDelay)
		ph.Frame()
		if !ph.HasText(locales.LinkStarting()) || ph.HasText(locales.TileDownloadItem(hit.Name)) || len(ph.Untracked()) > 0 {
			t.Fatalf("phone album Starting… failed: texts=%q untracked=%v", ph.Texts(), ph.Untracked())
		}
	})
}

func TestQueueRowMenuAndMissingTab(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	now := time.Now()

	t.Run("paused_row_menu_omits_download_again", func(t *testing.T) {
		var mu sync.Mutex
		var calls []string
		a, run := queueRegApp(t, func(w http.ResponseWriter, r *http.Request) bool {
			if strings.HasSuffix(r.URL.Path, "/resume") || strings.HasSuffix(r.URL.Path, "/reset") {
				mu.Lock()
				calls = append(calls, r.Method+" "+r.URL.Path)
				mu.Unlock()
				testkit.Reply(w, http.StatusOK, domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "p1", State: domain.RecordPartial, TracksDone: 5, TracksWanted: 12})
				return true
			}
			return false
		})
		a.Screen = ScreenQueue
		a.Store.SeedQueue([]store.Record{
			{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "p1"}, Name: "Paused Partial", By: "Band", ResolvedAt: true, ActivityAt: now, Paused: true, Rollup: domain.Rollup{State: domain.RecordPartial, TracksDone: 5, TracksWanted: 12}},
			{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "f1"}, Name: "Failed Partial", By: "Band", ResolvedAt: true, ActivityAt: now.Add(-time.Minute), Rollup: domain.Rollup{State: domain.RecordPartial, TracksDone: 5, TracksWanted: 10, TracksFailed: 2}},
			{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "d1"}, Name: "Done Album", By: "Band", ResolvedAt: true, ActivityAt: now.Add(-2 * time.Minute), Rollup: domain.Rollup{State: domain.RecordComplete, TracksDone: 8, TracksWanted: 8}},
		})
		a.Sync()
		tt := stillTester(a.View, 1280, 900)
		defer tt.Close()
		for _, tc := range []struct {
			row, click   string
			want, forbid []string
		}{
			{"Failed Partial", "", []string{locales.ActionRetry(), locales.ActionDownloadAgain()}, nil},
			{"Done Album", "", []string{locales.ActionDownloadAgain()}, nil},
			// Run the mutating Resume click last so its async recordsChanged()
			// refresh from the empty mock handler cannot wipe the seeded rows
			// before the other rows' menus are inspected.
			{"Paused Partial", locales.ActionResume(), []string{locales.ActionResume()}, []string{locales.ActionDownloadAgain()}},
		} {
			menu := openRowMenuItem(t, tt, tc.row, tc.click)
			for _, w := range tc.want {
				if !slices.Contains(menu, w) {
					t.Errorf("%s menu=%q missing %q", tc.row, menu, w)
				}
			}
			for _, f := range tc.forbid {
				if slices.Contains(menu, f) {
					t.Errorf("%s menu=%q unexpected %q", tc.row, menu, f)
				}
			}
			if tc.click != "" {
				run(func() bool { mu.Lock(); defer mu.Unlock(); return len(calls) == 1 })
				if calls[0] != "POST /api/v1/library/albums/p1/resume" {
					t.Fatalf("paused Resume sent %v", calls)
				}
			} else {
				tt.Key(0, ui.KeyEscape)
				tt.Frame()
			}
		}
	})

	t.Run("up_next_show_details_matches_click", func(t *testing.T) {
		aFly, _ := newTestApp(remoteSettings())
		aFly.Screen, aFly.PageMotion, aFly.Settings.HideSidebar = ScreenQueue, true, true
		aFly.Store.ApplySnapshot(client.DownloadList{StatusCounts: domain.JobStatusCounts{Running: 1, Total: 1}, Downloads: []domain.Job{{ID: "run-alb-1", Type: "album", Status: domain.JobRunning, Input: "https://music.apple.com/us/album/alpha/1001", ResourceKind: domain.ResourceAlbum, ResourceID: "1001", Title: "Alpha Album", ArtistName: "Band", TotalItems: 5, CreatedAt: now, UpdatedAt: now}}})
		aFly.Store.SeedQueue(nil)
		aFly.Sync()
		ttFly := ui.NewTester(aFly.View, 1280, 900)
		defer ttFly.Close()
		stepFrames(ttFly, 8, 20*time.Millisecond)
		openRowMenuItem(t, ttFly, "Alpha Album", locales.RecordMenuShowDetails())
		stepFrames(ttFly, 3, 16*time.Millisecond)
		if aFly.fly.from != "row:run-alb-1" || aFly.fly.paired[partCover] != flies || aFly.Store.DetailID != "run-alb-1" {
			t.Fatalf("Up next Show details: from=%q paired=%v id=%q", aFly.fly.from, aFly.fly.paired[partCover], aFly.Store.DetailID)
		}

		aSong, _ := newTestApp(remoteSettings())
		aSong.Screen, aSong.Settings.HideSidebar = ScreenQueue, true
		aSong.Store.ApplySnapshot(client.DownloadList{StatusCounts: domain.JobStatusCounts{Running: 1, Total: 1}, Downloads: []domain.Job{{ID: "run-song-1", Type: "song", Status: domain.JobRunning, Input: "https://music.apple.com/us/album/alpha/2002?i=99", ResourceKind: domain.ResourceAlbum, ResourceID: "2002", Title: "Single Song", ArtistName: "Band", TotalItems: 1, CreatedAt: now, UpdatedAt: now}}})
		aSong.Store.SeedQueue([]store.Record{
			{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "2002"}, Name: "Full Album", By: "Band", ResolvedAt: true, ReleaseTrackCount: 10, ActiveJobID: "run-song-1", ActivityAt: now, Rollup: domain.Rollup{State: domain.RecordPartial, TracksWanted: 1}},
			{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "3003"}, Name: "Settled Album", By: "Band", ResolvedAt: true, ActivityAt: now.Add(-time.Minute), Rollup: domain.Rollup{State: domain.RecordComplete, TracksDone: 8, TracksWanted: 8}},
		})
		aSong.Sync()
		ttSong := stillTester(aSong.View, 1280, 900)
		defer ttSong.Close()
		openRowMenuItem(t, ttSong, "Single Song", locales.RecordMenuShowDetails())
		ttSong.Frame()
		if aSong.Store.DetailID != "run-song-1" || !ttSong.HasText(locales.ActionPause()) {
			t.Fatalf("active song Show details dropped run: id=%q pause=%v", aSong.Store.DetailID, ttSong.HasText(locales.ActionPause()))
		}
		aSong.Back()
		ttSong.Frame()
		openRowMenuItem(t, ttSong, "Settled Album", locales.RecordMenuShowDetails())
		ttSong.Frame()
		if aSong.fly.from != "row:album:3003" || aSong.Store.Search.Album.ID != "3003" {
			t.Fatalf("settled record Show details: from=%q album=%q", aSong.fly.from, aSong.Store.Search.Album.ID)
		}
	})

	t.Run("missing_files_action_on_failed_tab", func(t *testing.T) {
		type resetReq struct {
			What   string `json:"what"`
			Filter struct {
				Flag []string `json:"flag"`
			} `json:"filter"`
		}
		var mu sync.Mutex
		var resets []resetReq
		a, run := queueRegApp(t, func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method == http.MethodPost && r.URL.Path == "/api/v1/library/reset" {
				var req resetReq
				_ = json.NewDecoder(r.Body).Decode(&req)
				mu.Lock()
				resets = append(resets, req)
				mu.Unlock()
				testkit.Reply(w, http.StatusOK, map[string]any{"reset": 1, "skipped_active": 0})
				return true
			}
			return false
		})
		a.Screen = ScreenQueue
		a.Store.SeedQueue([]store.Record{{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "alb-miss"}, Name: "Missing Album", By: "Artist", ResolvedAt: true, Catalog: domain.CatalogOK, ActivityAt: now, Rollup: domain.Rollup{State: domain.RecordPartial, TracksDone: 9, TracksWanted: 10, TracksMissing: 1}}})
		a.Store.Queue.Summary = &client.LibrarySummary{Albums: client.RecordCounts{Total: 1, States: map[domain.RecordState]int{domain.RecordPartial: 1}, Flags: map[string]int{store.FilterMissing: 1}}}
		for _, vp := range []struct {
			name string
			w, h float32
		}{{"desktop", 1280, 800}, {"phone", 390, 844}} {
			tt := stillTester(a.View, vp.w, vp.h)
			for _, tc := range []struct {
				tab  store.Tab
				want bool
			}{{store.TabFailed, true}, {store.TabDone, false}, {store.TabAll, false}} {
				a.Tab = int(tc.tab)
				a.Sync()
				tt.Frame()
				if got := tt.HasText(locales.RecordDownloadMissing()); got != tc.want {
					t.Errorf("%s tab=%v: Download missing=%v, want %v", vp.name, tc.tab, got, tc.want)
				}
			}
			tt.Close()
		}
		a.Tab = int(store.TabFailed)
		a.Sync()
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()
		clickSeq(t, tt, locales.RecordDownloadMissing())
		run(func() bool { mu.Lock(); defer mu.Unlock(); return len(resets) == 1 })
		if resets[0].What != "audio" || !slices.Equal(resets[0].Filter.Flag, []string{store.FilterMissing}) {
			t.Fatalf("Download missing sent %+v", resets[0])
		}
		a.Store.Queue.Summary = &client.LibrarySummary{Albums: client.RecordCounts{Total: 1, States: map[domain.RecordState]int{domain.RecordPartial: 1}, Flags: map[string]int{store.FilterMissing: 0}}}
		a.Sync()
		tt.Frame()
		if tt.HasText(locales.RecordDownloadMissing()) {
			t.Fatalf("Download missing stayed visible with zero missing records")
		}
	})
}
