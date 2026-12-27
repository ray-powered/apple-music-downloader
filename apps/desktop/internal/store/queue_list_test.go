package store

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"amdl/internal/client"
	"amdl/internal/domain"
)

// queueFake serves the record lists by activity, a page at a time, and
// the station runs, as the backend does.
type queueFake struct {
	mu          sync.Mutex
	albums      []client.AlbumRecord
	playlists   []client.PlaylistRecord
	musicVideos []client.MusicVideoRecord
	stations    []domain.Job
	reads       map[string]int
}

func (f *queueFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	page := func(n int) (int, int) {
		from := min(offset, n)
		to := n
		if limit > 0 {
			to = min(from+limit, n)
		}
		return from, to
	}
	reply := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	f.reads[r.URL.Path]++
	switch r.URL.Path {
	case "/api/v1/library/albums":
		var items []client.AlbumRecord
		for _, a := range f.albums {
			states := q["state"]
			flags := q["flag"]
			if len(states) > 0 && !slices.Contains(states, string(a.State)) {
				continue
			}
			if len(flags) > 0 {
				if slices.Contains(flags, FilterPaused) && !a.Paused {
					continue
				}
			}
			items = append(items, a)
		}
		from, to := page(len(items))
		reply(map[string]any{"items": items[from:to], "total": len(items)})
	case "/api/v1/library/playlists":
		var items []client.PlaylistRecord
		for _, p := range f.playlists {
			if len(q["state"]) > 0 && !slices.Contains(q["state"], string(p.State)) {
				continue
			}
			if len(q["flag"]) > 0 && slices.Contains(q["flag"], FilterPaused) && !p.Paused {
				continue
			}
			items = append(items, p)
		}
		from, to := page(len(items))
		reply(map[string]any{"items": items[from:to], "total": len(items)})
	case "/api/v1/library/music-videos":
		var items []client.MusicVideoRecord
		for _, m := range f.musicVideos {
			if len(q["state"]) > 0 && !slices.Contains(q["state"], string(m.State)) {
				continue
			}
			if len(q["flag"]) > 0 && slices.Contains(q["flag"], FilterPaused) && !m.Paused {
				continue
			}
			items = append(items, m)
		}
		from, to := page(len(items))
		reply(map[string]any{"items": items[from:to], "total": len(items)})
	case "/api/v1/downloads":
		from, to := page(len(f.stations))
		reply(client.DownloadList{Downloads: f.stations[from:to], Total: len(f.stations)})
	case "/api/v1/library/summary":
		reply(client.LibrarySummary{})
	case "/api/v1/library/pending":
		reply(map[string]any{"items": []any{}})
	default:
		http.NotFound(w, r)
	}
}

// The queue's All tab merges the album and playlist records and the
// stations' runs by activity, one row per record, and shows rows only as
// far as every list not read to its end goes; the next page fills in what
// it held back, and a fresh read keeps every page read.
func TestTheQueueMergesRecordsAndStationsByActivity(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	f := &queueFake{reads: map[string]int{}}
	for i := range 150 {
		a := client.AlbumRecord{ActivityAt: t0.Add(-time.Duration(2*i) * time.Minute)}
		a.ID, a.Name, a.State = fmt.Sprint("a", i), fmt.Sprint("Album ", i), domain.RecordComplete
		f.albums = append(f.albums, a)
	}
	for i, ago := range []time.Duration{1, 201, 401} {
		p := client.PlaylistRecord{ActivityAt: t0.Add(-ago * time.Minute)}
		p.ID, p.Name = fmt.Sprint("pl.", i), fmt.Sprint("Playlist ", i)
		f.playlists = append(f.playlists, p)
	}
	f.stations = []domain.Job{{ID: "st", Type: "station", Status: domain.JobCompleted, UpdatedAt: t0.Add(-3 * time.Minute)}}
	s, settle := live(t, f)
	q := &s.Queue
	s.OpenQueue(TabAll)
	settle(func() bool { return q.List(TabAll).Status == SearchReady && q.counted })

	rows, more := s.QueueRows(TabAll)
	keys := func(rows []QueueRow) []string {
		var out []string
		for _, r := range rows {
			out = append(out, r.Key())
		}
		return out
	}
	got := keys(rows)
	if !more || len(rows) != 102 {
		t.Fatalf("first read: %d rows (more %v), want 102: the 100 albums, the playlist and the station within them", len(rows), more)
	}
	if want := []string{"album:a0", "playlist:pl.0", "album:a1", "run:st", "album:a2"}; fmt.Sprint(got[:5]) != fmt.Sprint(want) {
		t.Errorf("first rows = %v, want %v", got[:5], want)
	}
	for _, k := range got {
		if k == "playlist:pl.1" {
			t.Errorf("a playlist older than the albums read shows before their next page")
		}
	}

	s.MoreQueue(TabAll)
	settle(func() bool {
		return q.List(TabAll).More == PageIdle && len(q.tabs[TabAll].streams[streamAlbums].items) == 150
	})
	rows, more = s.QueueRows(TabAll)
	if more || len(rows) != 154 {
		t.Fatalf("after the next page: %d rows (more %v), want every one of 154", len(rows), more)
	}
	if got := keys(rows); got[103] != "playlist:pl.1" || got[153] != "playlist:pl.2" {
		t.Errorf("the playlists past the first page sit at %v and %v", got[103], got[153])
	}

	// A fresh read, as after an action, keeps both pages.
	view := q.tabs[TabAll].views[streamAlbums]
	s.recordsChanged()
	settle(func() bool { return q.tabs[TabAll].views[streamAlbums] > view && !q.tabs[TabAll].busy })
	if rows, _ := s.QueueRows(TabAll); len(rows) != 154 {
		t.Errorf("a fresh read shows %d rows, want the 154 read", len(rows))
	}

	// Two runs of one record are one row; one under way puts it in Up
	// next, out of the rows; the feed moves a record to its new activity.
	done := t0.Add(-time.Hour)
	s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{
		{ID: "r1", Type: "album", Status: domain.JobCompleted, ResourceKind: domain.ResourceAlbum, ResourceID: "a0", FinishedAt: &done},
		{ID: "r2", Type: "album", Status: domain.JobCompleted, ResourceKind: domain.ResourceAlbum, ResourceID: "a0", FinishedAt: &done},
		{ID: "r3", Type: "album", Status: domain.JobRunning, ResourceKind: domain.ResourceAlbum, ResourceID: "a1"},
	}})
	a1 := f.albums[1]
	a1.ActiveJobID, a1.ActivityAt = "r3", t0.Add(time.Minute)
	s.applyMessage(domain.DownloadFeedMessage{Type: "resource_updated", ResourceKind: domain.ResourceAlbum, ResourceID: "a1", Resource: a1})
	a120 := f.albums[120]
	a120.ActivityAt = t0.Add(2 * time.Minute)
	s.applyMessage(domain.DownloadFeedMessage{Type: "resource_updated", ResourceKind: domain.ResourceAlbum, ResourceID: "a120", Resource: a120})
	rows, _ = s.QueueRows(TabAll)
	got = keys(rows)
	if got[0] != "album:a120" || got[1] != "album:a0" {
		t.Errorf("after the feed, rows start %v, want a120 then a0", got[:3])
	}
	n := map[string]int{}
	for _, k := range got {
		n[k]++
	}
	if n["album:a0"] != 1 || n["album:a1"] != 0 {
		t.Errorf("a0 shows %d times, a1 (running) %d times", n["album:a0"], n["album:a1"])
	}

	// A run a download queued leaves the rows at once, before the feed
	// sends its record.
	s.upsert(domain.Job{ID: "r4", Type: "album", Status: domain.JobQueued, ResourceKind: domain.ResourceAlbum, ResourceID: "a2"})
	s.noteSubmitted(domain.BatchSubmitResponse{Results: []domain.SubmitResult{{Status: domain.SubmitAccepted,
		Resource: &domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a2"}, Job: &domain.Job{ID: "r4"}}}})
	rows, _ = s.QueueRows(TabAll)
	for _, r := range rows {
		if r.Key() == "album:a2" {
			t.Errorf("a2 shows in the rows while its run waits in Up next")
		}
	}
}

// The Failed tab lists the records with failed, given-up or missing tracks
// in one read and counts them with the failed adds; Done counts complete
// records and finished stations.
func TestTheQueueCountsDoneAndFailed(t *testing.T) {
	t.Parallel()
	var flags []string
	var mu sync.Mutex
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(v any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/api/v1/library/albums", "/api/v1/library/playlists", "/api/v1/library/music-videos":
			mu.Lock()
			flags = append(flags, strings.Join(q["flag"], ","))
			mu.Unlock()
			n := 0
			fl := strings.Join(q["flag"], ",")
			if fl == "failed,given_up,missing" && r.URL.Path == "/api/v1/library/albums" {
				n = 4
			} else if fl == "paused" && r.URL.Path == "/api/v1/library/albums" {
				n = 2
			}
			reply(map[string]any{"items": []any{}, "total": n})
		case "/api/v1/downloads":
			n := 0
			if q.Get("status") == "completed" {
				n = 2
			}
			reply(client.DownloadList{Downloads: []domain.Job{}, Total: n})
		case "/api/v1/library/summary":
			sum := client.LibrarySummary{}
			sum.Albums.States = map[domain.RecordState]int{domain.RecordComplete: 7}
			sum.Playlists.States = map[domain.RecordState]int{domain.RecordComplete: 1}
			reply(sum)
		case "/api/v1/library/pending":
			reply(map[string]any{"items": []domain.PendingAdd{{ID: 1, State: domain.PendingAddFailed}, {ID: 2, State: domain.PendingAddPending}}})
		default:
			http.NotFound(w, r)
		}
	})
	s, settle := live(t, h)
	s.OpenQueue(TabAll)
	settle(func() bool { return s.Queue.counted })
	if a, d, f := s.QueueCount(TabActive), s.QueueCount(TabDone), s.QueueCount(TabFailed); a != 2 || d != 10 || f != 5 {
		t.Errorf("Active · %d, Done · %d, Failed · %d; want 2 (paused), 10 (8 records, 2 stations) and 5 (4 records, 1 add)", a, d, f)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, fl := range flags {
		if fl != "" && fl != "failed,given_up,missing" && fl != "paused" {
			t.Errorf("a record list read with flag %q, want failed trio or paused", fl)
		}
	}
}

// The store is Loaded once every tab's first read is in, whatever order
// they land: the queue opens on All, and a Done or Failed answer first
// must not end the loading while All's rows are still out.
func TestTheStoreIsNotLoadedWhileATabIsStillBeingRead(t *testing.T) {
	t.Parallel()
	hold := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(hold) }) }
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path == "/api/v1/library/albums" && q.Get("state") == "" && q.Get("flag") == "" && q.Get("limit") != "1" {
			select {
			case <-hold:
			case <-r.Context().Done():
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/library/albums", "/api/v1/library/playlists", "/api/v1/library/music-videos":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": 0})
		case "/api/v1/downloads":
			_ = json.NewEncoder(w).Encode(client.DownloadList{Downloads: []domain.Job{}})
		case "/api/v1/library/summary":
			_ = json.NewEncoder(w).Encode(client.LibrarySummary{})
		case "/api/v1/library/pending":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		default:
			http.NotFound(w, r)
		}
	})
	s, settle := live(t, h)
	t.Cleanup(release)
	s.ApplySnapshot(client.DownloadList{})
	q := &s.Queue
	settle(func() bool {
		return q.countsIn && q.List(TabDone).Status == SearchReady && q.List(TabFailed).Status == SearchReady
	})
	if s.Loaded || q.Ready() {
		t.Fatalf("loaded while All is still being read: All is %v", q.List(TabAll).Status)
	}
	release()
	settle(func() bool { return s.Loaded })
	if st := q.List(TabAll).Status; st != SearchReady {
		t.Errorf("loaded with All %v, want ready", st)
	}
}

// TestClearHistoryPrunesLocalStateSynchronouslyWithNotice verifies that
// ClearHistory prunes cleared terminal jobs, queue rows, and tab counts in the
// same UI turn that sets Store.Notice (before SSE or follow-up HTTP reads land),
// eliminating the 1-frame toast-over-stale-records flicker while preserving
// active runs.
func TestClearHistoryPrunesLocalStateSynchronouslyWithNotice(t *testing.T) {
	t.Parallel()
	holdRefresh := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(holdRefresh) }) }
	t.Cleanup(release)

	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/downloads/clear" && r.Method == http.MethodPost {
			_ = json.NewEncoder(w).Encode(client.ClearDownloadsResult{
				RemovedRecords: 2,
				SkippedActive:  0,
			})
			return
		}
		// Hold follow-up recordsChanged() reads so we inspect the exact state
		// on the ClearHistory response frame itself.
		select {
		case <-holdRefresh:
		case <-r.Context().Done():
		}
		switch r.URL.Path {
		case "/api/v1/library/albums", "/api/v1/library/playlists", "/api/v1/library/music-videos":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": 0})
		case "/api/v1/downloads":
			_ = json.NewEncoder(w).Encode(client.DownloadList{Downloads: []domain.Job{}})
		case "/api/v1/library/summary":
			_ = json.NewEncoder(w).Encode(client.LibrarySummary{})
		case "/api/v1/library/pending":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		default:
			http.NotFound(w, r)
		}
	})

	s, settle := live(t, h)
	now := time.Now()
	s.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Completed: 2, Total: 2},
		Downloads: []domain.Job{
			{ID: "j1", Type: "album", Status: domain.JobCompleted, ResourceKind: domain.ResourceAlbum, ResourceID: "a1", Title: "Album 1", CreatedAt: now, UpdatedAt: now, FinishedAt: &now},
			{ID: "j2", Type: "album", Status: domain.JobCompleted, ResourceKind: domain.ResourceAlbum, ResourceID: "a2", Title: "Album 2", CreatedAt: now.Add(-time.Minute), UpdatedAt: now, FinishedAt: &now},
		},
	})
	rec1 := Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a1"}, Name: "Album 1", ActivityAt: now}
	rec1.State, rec1.TracksDone, rec1.TracksWanted = domain.RecordComplete, 10, 10
	rec2 := Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a2"}, Name: "Album 2", ActivityAt: now.Add(-time.Minute)}
	rec2.State, rec2.TracksDone, rec2.TracksWanted = domain.RecordComplete, 8, 8
	s.SeedQueue([]Record{rec1, rec2})
	sum := client.LibrarySummary{}
	sum.Albums.Total = 2
	sum.Albums.States = map[domain.RecordState]int{domain.RecordComplete: 2}
	s.Queue.Summary = &sum

	s.ClearHistory("all")
	settle(func() bool { return s.Notice.Text != "" })

	// On the exact turn Notice appears, before any SSE or follow-up HTTP lands:
	if got := len(s.Finished()); got != 0 {
		t.Fatalf("Finished() = %d when Notice appeared, want 0 (stale hero flash)", got)
	}
	if rows, _ := s.QueueRows(TabAll); len(rows) != 0 {
		t.Fatalf("QueueRows(TabAll) = %d when Notice appeared, want 0 (stale list flash)", len(rows))
	}
	if got := s.QueueCount(TabDone); got != 0 {
		t.Fatalf("QueueCount(TabDone) = %d when Notice appeared, want 0", got)
	}
	if got := s.QueueClearCounts().History; got != 0 {
		t.Fatalf("QueueClearCounts().History = %d when Notice appeared, want 0 (stale Clear button)", got)
	}
}

// TestClearHistoryPreservesHookProtectedDownloadWhenSkippedActive verifies
// that when ClearDownloads reports SkippedActive > 0 (e.g. a completed download
// whose post-download hook is still pending), ClearHistory does not
// optimistically discard retained terminal jobs from s.Jobs and instead lets
// authoritative SSE tombstones remove only the records the server deleted.
func TestClearHistoryPreservesHookProtectedDownloadWhenSkippedActive(t *testing.T) {
	t.Parallel()
	now := time.Now()
	seedDownloads := []domain.Job{
		{ID: "j-hook", Type: "album", Status: domain.JobCompleted, ResourceKind: domain.ResourceAlbum, ResourceID: "a-hook", Title: "Hook Protected", CreatedAt: now, UpdatedAt: now, FinishedAt: &now},
		{ID: "j-del", Type: "album", Status: domain.JobCompleted, ResourceKind: domain.ResourceAlbum, ResourceID: "a-del", Title: "Deleted Album", CreatedAt: now.Add(-time.Minute), UpdatedAt: now, FinishedAt: &now},
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/downloads/clear":
			_ = json.NewEncoder(w).Encode(client.ClearDownloadsResult{
				RemovedRecords: 1,
				SkippedActive:  1,
			})
		case "/api/v1/library/albums", "/api/v1/library/playlists", "/api/v1/library/music-videos":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": 0})
		case "/api/v1/downloads":
			if r.URL.Query().Get("no_record") == "true" {
				_ = json.NewEncoder(w).Encode(client.DownloadList{Downloads: []domain.Job{}})
				return
			}
			_ = json.NewEncoder(w).Encode(client.DownloadList{
				StatusCounts: domain.JobStatusCounts{Completed: 2, Total: 2},
				Downloads:    seedDownloads,
			})
		case "/api/v1/library/summary":
			_ = json.NewEncoder(w).Encode(client.LibrarySummary{})
		case "/api/v1/library/pending":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		default:
			http.NotFound(w, r)
		}
	})

	s, settle := live(t, h)
	s.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Completed: 2, Total: 2},
		Downloads:    seedDownloads,
	})
	recHook := Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a-hook"}, Name: "Hook Protected", ActivityAt: now}
	recHook.State, recHook.TracksDone, recHook.TracksWanted = domain.RecordComplete, 10, 10
	recDel := Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a-del"}, Name: "Deleted Album", ActivityAt: now.Add(-time.Minute)}
	recDel.State, recDel.TracksDone, recDel.TracksWanted = domain.RecordComplete, 8, 8
	s.SeedQueue([]Record{recHook, recDel})

	s.ClearHistory("all")
	settle(func() bool { return s.Notice.Text != "" })

	// The hook-protected completed job must remain in Finished() until/unless
	// an authoritative download_deleted SSE arrives for it.
	if s.Job("j-hook") == nil {
		t.Fatal("hook-protected completed job was dropped locally when SkippedActive > 0")
	}
	// Applying the server's authoritative deletion for j-del removes only j-del.
	s.ApplyMessage(domain.DownloadFeedMessage{Type: "download_deleted", JobID: "j-del", StatusCounts: domain.JobStatusCounts{Completed: 1, Total: 1}})
	s.ApplyMessage(domain.DownloadFeedMessage{Type: "resource_deleted", ResourceKind: domain.ResourceAlbum, ResourceID: "a-del", StatusCounts: domain.JobStatusCounts{Completed: 1, Total: 1}})
	if fin := s.Finished(); len(fin) != 1 || fin[0].ID != "j-hook" {
		t.Fatalf("Finished() = %+v, want only j-hook retained", fin)
	}
}

func TestLoadVideoRunFallsBackToRecordDetailWhenRunHistoryCleared(t *testing.T) {
	t.Parallel()
	var (
		mu                  sync.Mutex
		detailCalls         int
		downloadRecordCalls int
		queuedJob           *domain.Job
	)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/downloads/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			<-r.Context().Done()
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/downloads/old-cleared-run":
			http.NotFound(w, r)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/downloads":
			mu.Lock()
			var list []domain.Job
			if queuedJob != nil {
				list = []domain.Job{*queuedJob}
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(client.DownloadList{Downloads: list})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/downloads/job-mv-new":
			mu.Lock()
			j := *queuedJob
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(client.DownloadDetail{Job: j})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/downloads/job-mv-new/events":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/music-videos/mv-700":
			mu.Lock()
			detailCalls++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(client.MusicVideoDetail{
				MusicVideoRecord: client.MusicVideoRecord{
					MusicVideo: domain.MusicVideo{
						ID:               "mv-700",
						Name:             "Hero",
						ArtistName:       "YOASOBI",
						DurationMS:       195000,
						PinnedStorefront: "jp",
						Rollup:           domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1},
						File:             &domain.VideoFileSpec{Codec: "hevc", QualityLabel: "2160p", FileSize: 99000000, LastJobID: "old-cleared-run"},
					},
				},
				Tracks: []client.MusicVideoTrack{{
					SongID: "mv-700", Kind: "music-video", Name: "Hero", DurationMS: 195000,
					Files: []client.MusicVideoFileSlot{{
						Slot: domain.SlotMain, AudioState: domain.AudioDone,
						Codec: "hevc", QualityLabel: "2160p", FileSize: 99000000,
						Path: "/videos/YOASOBI/Hero.m4v", LastJobID: "old-cleared-run",
					}},
				}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/library/music-videos/mv-700/download":
			j := &domain.Job{
				ID: "job-mv-new", Type: "music-video", Status: domain.JobQueued,
				ResourceKind: domain.ResourceMusicVideo, ResourceID: "mv-700", Title: "Hero",
			}
			mu.Lock()
			downloadRecordCalls++
			queuedJob = j
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(client.RunAnswer{Status: "queued", Job: j})
		default:
			http.NotFound(w, r)
		}
	})

	s, settle := live(t, h)
	rec := Record{
		Ref:        domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: "mv-700"},
		Name:       "Hero",
		By:         "YOASOBI",
		Storefront: "jp",
		DurationMS: 195000,
		Rollup:     domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1},
		VideoFile:  &domain.VideoFileSpec{Codec: "hevc", QualityLabel: "2160p", FileSize: 99000000, LastJobID: "old-cleared-run"},
	}

	var got *Job
	s.LoadVideoRun(&rec, func(j *Job) {
		if j == nil {
			t.Fatal("cleared run did not fall back to the music video record")
		}
		// Open immediately as the queue does. A feed snapshot can discard
		// a record-only job between this callback and the next UI turn.
		got = j
		s.OpenDetail(j.ID)
	})
	settle(func() bool { return got != nil && s.snapshotIn })

	mu.Lock()
	gotDetailCalls := detailCalls
	mu.Unlock()
	if gotDetailCalls != 1 {
		t.Fatalf("GET /library/music-videos/mv-700 calls = %d, want 1", gotDetailCalls)
	}
	if !got.RecordOnly || got.ResourceKind != domain.ResourceMusicVideo || got.ResourceID != "mv-700" {
		t.Fatalf("unexpected synthetic MV job: %+v", got)
	}
	if len(got.Items) != 1 || got.Items[0].OutputPath != "/videos/YOASOBI/Hero.m4v" || got.Items[0].QualityLabel != "2160p" {
		t.Fatalf("synthetic MV job items = %+v", got.Items)
	}
	// An open RecordOnly detail must survive another snapshot and stay out of Jobs.
	s.ApplySnapshot(client.DownloadList{})
	if s.Detail() == nil || s.Detail().ID != got.ID || len(s.Jobs) != 0 {
		t.Fatalf("after ApplySnapshot: Detail=%v len(Jobs)=%d", s.Detail(), len(s.Jobs))
	}
	// Retrying a RecordOnly MV job queues a real record run and promotes DetailID to it.
	s.Retry(got.ID)
	settle(func() bool { return s.DetailID == "job-mv-new" })
	mu.Lock()
	gotDLCalls := downloadRecordCalls
	mu.Unlock()
	if gotDLCalls != 1 {
		t.Fatalf("DownloadRecord calls = %d, want 1", gotDLCalls)
	}
}

func TestApplySnapshotPromotesRecordOnlyVideoDetailToRealJob(t *testing.T) {
	t.Parallel()
	s := New(nil, nil)
	rec := Record{
		Ref:        domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: "mv-800"},
		Name:       "Idol",
		By:         "YOASOBI",
		Storefront: "jp",
		DurationMS: 210000,
		Rollup:     domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1},
		VideoFile:  &domain.VideoFileSpec{Codec: "hevc", QualityLabel: "2160p", FileSize: 120000000},
	}
	syn := s.openVideoRecordJob(&rec, nil)
	s.OpenDetail(syn.ID)

	base := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	// Reconnect snapshot containing only an unrelated MV job must preserve RecordOnly detail.
	s.ApplySnapshot(client.DownloadList{
		Downloads: []domain.Job{{
			ID: "job-other-mv", Type: "music-video", Status: domain.JobCompleted,
			ResourceKind: domain.ResourceMusicVideo, ResourceID: "mv-999",
			CreatedAt: base,
		}},
		StatusCounts: domain.JobStatusCounts{Total: 1, Completed: 1},
	})
	if s.DetailID != syn.ID || s.Detail() == nil || !s.Detail().RecordOnly {
		t.Fatalf("unrelated snapshot broke RecordOnly detail: DetailID=%q Detail=%+v", s.DetailID, s.Detail())
	}

	// Reconnect snapshot containing real jobs for mv-800 must switch DetailID to
	// the newest real job and remove the synthetic placeholder from s.byID.
	s.ApplySnapshot(client.DownloadList{
		Downloads: []domain.Job{
			{
				ID: "job-mv-older", Type: "music-video", Status: domain.JobCompleted,
				ResourceKind: domain.ResourceMusicVideo, ResourceID: "mv-800",
				CreatedAt: base,
			},
			{
				ID: "job-mv-newest", Type: "music-video", Status: domain.JobRunning,
				ResourceKind: domain.ResourceMusicVideo, ResourceID: "mv-800",
				CreatedAt: base.Add(time.Minute),
			},
		},
		StatusCounts: domain.JobStatusCounts{Total: 2, Completed: 1, Running: 1},
	})
	if s.DetailID != "job-mv-newest" {
		t.Fatalf("DetailID after reconnect snapshot = %q, want %q", s.DetailID, "job-mv-newest")
	}
	if s.Detail() == nil || s.Detail().RecordOnly || s.Detail().ID != "job-mv-newest" {
		t.Fatalf("Detail() = %+v, want real job-mv-newest", s.Detail())
	}
	if s.Job(syn.ID) != nil {
		t.Fatalf("synthetic job %q was not evicted from s.byID", syn.ID)
	}
}

func assertQueueStreamIndexMatches(t *testing.T, label string, q *QueueList) {
	t.Helper()
	for tab := TabAll; tab <= TabFailed; tab++ {
		if tab == TabActive {
			continue
		}
		for sIdx := range q.tabs[tab].streams {
			st := &q.tabs[tab].streams[sIdx]
			if len(st.index) != len(st.items) {
				t.Fatalf("%s: tab=%d stream=%d len(index)=%d != len(items)=%d", label, tab, sIdx, len(st.index), len(st.items))
			}
			for i, row := range st.items {
				k := row.streamKey()
				got, ok := st.index[k]
				if !ok || got != i {
					t.Fatalf("%s: tab=%d stream=%d index[%q]=(%d,%v), want (%d,true)", label, tab, sIdx, k, got, ok, i)
				}
			}
		}
	}
}

func TestQueueStreamIndexInvariant(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	// 1. SeedQueue + recordFeed + runFeed + runGone + dropRecord + applyClearedHistory.
	s := New(func(fn func()) { fn() }, nil)
	s.SetClock(func() time.Time { return t0 })
	s.ApplySnapshot(client.DownloadList{
		Downloads: []domain.Job{
			{ID: "st-1", Type: "station", Status: domain.JobCompleted, UpdatedAt: t0.Add(-2 * time.Minute)},
			{ID: "st-2", Type: "station", Status: domain.JobFailed, UpdatedAt: t0.Add(-4 * time.Minute)},
		},
		StatusCounts: domain.JobStatusCounts{Completed: 1, Failed: 1, Total: 2},
	})
	recA := Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a1"}, Name: "A1", ActivityAt: t0.Add(-time.Minute), Rollup: domain.Rollup{State: domain.RecordComplete}}
	recB := Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a2"}, Name: "A2", ActivityAt: t0.Add(-3 * time.Minute), Rollup: domain.Rollup{State: domain.RecordPartial, TracksFailed: 1}}
	recP := Record{Ref: domain.ResourceRef{Kind: domain.ResourcePlaylist, ID: "p1"}, Name: "P1", ActivityAt: t0.Add(-5 * time.Minute), Rollup: domain.Rollup{State: domain.RecordComplete}}
	s.SeedQueue([]Record{recA, recB, recP})
	assertQueueStreamIndexMatches(t, "SeedQueue", &s.Queue)
	if got := s.Queue.FindRun("st-1"); got == nil || got.ID != "st-1" {
		t.Fatalf("FindRun(st-1) = %v, want st-1", got)
	}

	// recordFeed: insert, progress update, move earlier, move later, tab transition.
	recNew := Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a3"}, Name: "A3", ActivityAt: t0.Add(-2 * time.Minute), Rollup: domain.Rollup{State: domain.RecordComplete}}
	s.Queue.recordFeed(s, recNew)
	assertQueueStreamIndexMatches(t, "recordFeed insert", &s.Queue)

	recNew.TracksDone = 5
	s.Queue.recordFeed(s, recNew)
	assertQueueStreamIndexMatches(t, "recordFeed progress", &s.Queue)

	recNew.ActivityAt = t0.Add(time.Minute)
	s.Queue.recordFeed(s, recNew)
	assertQueueStreamIndexMatches(t, "recordFeed move earlier", &s.Queue)

	recNew.ActivityAt = t0.Add(-10 * time.Minute)
	s.Queue.recordFeed(s, recNew)
	assertQueueStreamIndexMatches(t, "recordFeed move later", &s.Queue)

	recNew.State = domain.RecordPartial
	s.Queue.recordFeed(s, recNew)
	assertQueueStreamIndexMatches(t, "recordFeed leave TabDone", &s.Queue)

	// runFeed: insert, update, move earlier, move later, remove.
	st3 := &Job{Job: domain.Job{ID: "st-3", Type: "station", Status: domain.JobCompleted, UpdatedAt: t0.Add(-3 * time.Minute)}}
	s.Queue.runFeed(s, st3, false)
	assertQueueStreamIndexMatches(t, "runFeed insert", &s.Queue)
	if got := s.Queue.FindRun("st-3"); got == nil || got.ID != "st-3" {
		t.Fatalf("FindRun(st-3) = %v, want st-3", got)
	}

	st3.UpdatedAt = t0.Add(2 * time.Minute)
	s.Queue.runFeed(s, st3, false)
	assertQueueStreamIndexMatches(t, "runFeed move earlier", &s.Queue)

	st3.UpdatedAt = t0.Add(-20 * time.Minute)
	s.Queue.runFeed(s, st3, false)
	assertQueueStreamIndexMatches(t, "runFeed move later", &s.Queue)

	// runGone drops a run held only in queue streams.
	s.Queue.runGone(s, "st-3")
	assertQueueStreamIndexMatches(t, "runGone", &s.Queue)
	if got := s.Queue.FindRun("st-3"); got != nil {
		t.Fatalf("FindRun(st-3) after runGone = %v, want nil", got)
	}

	// dropRecord removes record from all tabs.
	s.Queue.dropRecord(recA.Ref)
	assertQueueStreamIndexMatches(t, "dropRecord", &s.Queue)

	// applyClearedHistory (ClearHistory) prunes completed items and rebuilds index.
	s.applyClearedHistory("completed")
	assertQueueStreamIndexMatches(t, "ClearHistory completed", &s.Queue)

	// 2. readTab (OpenQueue) and applyMore (MoreQueue).
	f := &queueFake{reads: map[string]int{}}
	for i := range 130 {
		a := client.AlbumRecord{ActivityAt: t0.Add(-time.Duration(i) * time.Minute)}
		a.ID, a.Name, a.State = fmt.Sprintf("fa-%03d", i), fmt.Sprintf("Album %d", i), domain.RecordComplete
		f.albums = append(f.albums, a)
	}
	f.stations = []domain.Job{{ID: "fst-1", Type: "station", Status: domain.JobCompleted, UpdatedAt: t0.Add(-5 * time.Minute)}}
	sLive, settle := live(t, f)
	sLive.OpenQueue(TabAll)
	settle(func() bool { return sLive.Queue.Ready() })
	assertQueueStreamIndexMatches(t, "readTab", &sLive.Queue)

	sLive.MoreQueue(TabAll)
	settle(func() bool {
		return sLive.Queue.List(TabAll).More == PageIdle && len(sLive.Queue.tabs[TabAll].streams[streamAlbums].items) == 130
	})
	assertQueueStreamIndexMatches(t, "applyMore", &sLive.Queue)
	if got := sLive.Queue.FindRun("fst-1"); got == nil || got.ID != "fst-1" {
		t.Fatalf("FindRun(fst-1) after readTab = %v, want fst-1", got)
	}
}

func TestQueueOrderingMatchesSliceStableOnEqualTimestamps(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	tHi := t0.Add(time.Minute)
	tMid := t0
	tLo := t0.Add(-time.Minute)

	rowKeys := func(rows []QueueRow) []string {
		out := make([]string, len(rows))
		for i, r := range rows {
			out[i] = r.Key()
		}
		return out
	}

	// Reference concat + sort.SliceStable helper matching the original QueueRows logic.
	refQueueRows := func(s *Store, tab Tab) []string {
		l := &s.Queue.tabs[tab]
		var rows []QueueRow
		for i := range l.streams {
			for _, r := range l.streams[i].items {
				if r.Run != nil {
					if live := s.byID[r.Run.ID]; live != nil {
						r.Run = live
					}
					if tab == TabAll && !r.Run.Status.IsTerminal() {
						continue
					}
				} else if tab == TabAll && s.LiveRun(r.Record) != nil {
					continue
				}
				rows = append(rows, r)
			}
		}
		sort.SliceStable(rows, func(a, b int) bool { return rows[a].at().After(rows[b].at()) })
		return rowKeys(rows)
	}

	s := New(func(fn func()) { fn() }, nil)
	s.SetClock(func() time.Time { return t0 })
	s.ApplySnapshot(client.DownloadList{
		Downloads: []domain.Job{
			{ID: "st-a", Type: "station", Status: domain.JobCompleted, UpdatedAt: tMid},
			{ID: "st-b", Type: "station", Status: domain.JobCompleted, UpdatedAt: tMid},
			{ID: "st-lo", Type: "station", Status: domain.JobCompleted, UpdatedAt: tLo},
		},
		StatusCounts: domain.JobStatusCounts{Completed: 3, Total: 3},
	})
	s.SeedQueue([]Record{
		{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a1"}, ActivityAt: tMid, Rollup: domain.Rollup{State: domain.RecordComplete}},
		{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a2"}, ActivityAt: tMid, Rollup: domain.Rollup{State: domain.RecordComplete}},
		{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a3"}, ActivityAt: tLo, Rollup: domain.Rollup{State: domain.RecordComplete}},
		{Ref: domain.ResourceRef{Kind: domain.ResourcePlaylist, ID: "p1"}, ActivityAt: tMid, Rollup: domain.Rollup{State: domain.RecordComplete}},
		{Ref: domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: "mv1"}, ActivityAt: tMid, Rollup: domain.Rollup{State: domain.RecordComplete}},
	})

	// 1. Four-way merge tie-breaking across all 4 streams at tMid.
	got, _ := s.QueueRows(TabAll)
	want := refQueueRows(s, TabAll)
	if fmt.Sprint(rowKeys(got)) != fmt.Sprint(want) {
		t.Fatalf("four-way merge equal-timestamp order:\n  got:  %v\n  want: %v", rowKeys(got), want)
	}

	// 2. recordFeed insert at equal timestamp (append-stable: after a1, a2).
	s.Queue.recordFeed(s, Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a-ins"}, ActivityAt: tMid, Rollup: domain.Rollup{State: domain.RecordComplete}})
	albItems := rowKeys(s.Queue.tabs[TabAll].streams[streamAlbums].items)
	if fmt.Sprint(albItems) != "[album:a1 album:a2 album:a-ins album:a3]" {
		t.Fatalf("recordFeed equal-timestamp insert = %v, want [album:a1 album:a2 album:a-ins album:a3]", albItems)
	}

	// 3. recordFeed update moving earlier to equal timestamp (after existing equal items).
	s.Queue.recordFeed(s, Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a3"}, ActivityAt: tMid, Rollup: domain.Rollup{State: domain.RecordComplete}})
	albItems = rowKeys(s.Queue.tabs[TabAll].streams[streamAlbums].items)
	if fmt.Sprint(albItems) != "[album:a1 album:a2 album:a-ins album:a3]" {
		t.Fatalf("recordFeed move earlier to equal = %v, want [album:a1 album:a2 album:a-ins album:a3]", albItems)
	}

	// 4. recordFeed update moving a1 to tHi then back down to tMid (before existing equal items).
	s.Queue.recordFeed(s, Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a1"}, ActivityAt: tHi, Rollup: domain.Rollup{State: domain.RecordComplete}})
	s.Queue.recordFeed(s, Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "a1"}, ActivityAt: tMid, Rollup: domain.Rollup{State: domain.RecordComplete}})
	albItems = rowKeys(s.Queue.tabs[TabAll].streams[streamAlbums].items)
	if fmt.Sprint(albItems) != "[album:a1 album:a2 album:a-ins album:a3]" {
		t.Fatalf("recordFeed move later to equal = %v, want [album:a1 album:a2 album:a-ins album:a3]", albItems)
	}

	// 5. runFeed insert at equal timestamp (prepend-stable: before st-a, st-b).
	stIns := &Job{Job: domain.Job{ID: "st-ins", Type: "station", Status: domain.JobCompleted, UpdatedAt: tMid}}
	s.Queue.runFeed(s, stIns, false)
	stItems := rowKeys(s.Queue.tabs[TabAll].streams[streamStations].items)
	if fmt.Sprint(stItems) != "[run:st-ins run:st-a run:st-b run:st-lo]" {
		t.Fatalf("runFeed equal-timestamp insert = %v, want [run:st-ins run:st-a run:st-b run:st-lo]", stItems)
	}

	// 6. Live station override in s.byID with newer UpdatedAt than stream snapshot.
	// Simulate a stream snapshot with older UpdatedAt for st-lo while s.byID holds a newer live run.
	snapLo := &Job{Job: domain.Job{ID: "st-lo", Type: "station", Status: domain.JobCompleted, UpdatedAt: tLo}}
	stStream := &s.Queue.tabs[TabAll].streams[streamStations]
	stStream.items[stStream.index["st-lo"]].Run = snapLo
	s.byID["st-lo"].UpdatedAt = tHi
	s.InvalidateJobs()

	got, _ = s.QueueRows(TabAll)
	want = refQueueRows(s, TabAll)
	if fmt.Sprint(rowKeys(got)) != fmt.Sprint(want) {
		t.Fatalf("four-way merge with newer live station override:\n  got:  %v\n  want: %v", rowKeys(got), want)
	}
	if len(got) == 0 || got[0].Key() != "run:st-lo" {
		t.Fatalf("expected live station run:st-lo with newer UpdatedAt at index 0, got %v", rowKeys(got))
	}
	assertQueueStreamIndexMatches(t, "equal-timestamp test", &s.Queue)
}

func TestQueueProgressOnlyUpdatesKeepCachesHot(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	s := New(func(fn func()) { fn() }, nil)
	s.SetClock(func() time.Time { return t0 })

	s.ApplySnapshot(client.DownloadList{
		Downloads: []domain.Job{
			{ID: "st-run", Type: "station", Status: domain.JobRunning, TotalItems: 10, CompletedItems: 2, CreatedAt: t0, UpdatedAt: t0},
			{ID: "st-done", Type: "station", Status: domain.JobCompleted, TotalItems: 5, CompletedItems: 5, CreatedAt: t0.Add(-2 * time.Minute), UpdatedAt: t0.Add(-2 * time.Minute)},
		},
		StatusCounts: domain.JobStatusCounts{Running: 1, Completed: 1, Total: 2},
	})
	alb := Record{
		Ref:        domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "alb-1"},
		Name:       "Album 1",
		ActivityAt: t0.Add(-time.Minute),
		Rollup:     domain.Rollup{State: domain.RecordPartial, TracksDone: 3, TracksWanted: 10},
	}
	doneAlb := Record{
		Ref:        domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "alb-done"},
		Name:       "Album Done",
		ActivityAt: t0.Add(-3 * time.Minute),
		Rollup:     domain.Rollup{State: domain.RecordComplete, TracksDone: 8, TracksWanted: 8},
	}
	failAlb := Record{
		Ref:        domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "alb-fail"},
		Name:       "Album Fail",
		ActivityAt: t0.Add(-4 * time.Minute),
		Rollup:     domain.Rollup{State: domain.RecordPartial, TracksDone: 1, TracksWanted: 8, TracksFailed: 1},
	}
	s.SeedQueue([]Record{alb, doneAlb, failAlb})
	// Seed initial record mark so putMark sees a progress-only delta on resource_updated.
	s.putMark(*alb.Mark())

	// Warm QueueRows for all tabs and byRef cache.
	allRows1, _ := s.QueueRows(TabAll)
	_, _ = s.QueueRows(TabDone)
	_, _ = s.QueueRows(TabFailed)
	if got := s.Queue.Find(alb.Ref); got == nil || got.TracksDone != 3 {
		t.Fatalf("Find(alb-1) = %+v, want TracksDone=3", got)
	}
	_ = s.TakeDirty()
	queueVerBefore := s.queueVer
	jobsVerBefore := s.jobsVer

	// 1. Progress-only resource_updated (same ActivityAt, same state/membership, TracksDone 3 -> 4).
	albNext := client.AlbumRecord{
		Album: domain.Album{
			ID:     "alb-1",
			Name:   "Album 1",
			Rollup: domain.Rollup{State: domain.RecordPartial, TracksDone: 4, TracksWanted: 10},
		},
		ActivityAt: alb.ActivityAt,
	}
	s.applyMessage(domain.DownloadFeedMessage{
		Type:         "resource_updated",
		ResourceKind: domain.ResourceAlbum,
		ResourceID:   "alb-1",
		Resource:     albNext,
		StatusCounts: s.Counts,
	})
	if s.queueVer != queueVerBefore {
		t.Fatalf("progress-only resource_updated advanced queueVer from %d to %d", queueVerBefore, s.queueVer)
	}
	if s.jobsVer != jobsVerBefore {
		t.Fatalf("progress-only resource_updated advanced jobsVer from %d to %d", jobsVerBefore, s.jobsVer)
	}
	if !s.Queue.byRefValid {
		t.Fatalf("progress-only resource_updated invalidated byRefValid")
	}
	if s.DirtyMask()&DirtyQueue == 0 {
		t.Fatalf("progress-only resource_updated did not set DirtyQueue")
	}
	allRows2, _ := s.QueueRows(TabAll)
	if &allRows1[0] != &allRows2[0] {
		t.Fatalf("QueueRows(TabAll) rebuilt on progress-only resource_updated")
	}
	if got := s.Queue.Find(alb.Ref); got == nil || got.TracksDone != 4 {
		t.Fatalf("in-place record update not visible via Find: %+v", got)
	}
	assertDerivedCachesFresh(t, "after progress-only resource_updated", s)

	// Re-capture cached slices after assertDerivedCachesFresh (which forces a cold rebuild).
	allRows2, _ = s.QueueRows(TabAll)

	// 2. Progress-only download_upserted for running station (same UpdatedAt, same status, CompletedItems 2 -> 3).
	_ = s.TakeDirty()
	stNext := s.Job("st-run").Job
	stNext.CompletedItems = 3
	s.applyMessage(domain.DownloadFeedMessage{
		Type:         "download_upserted",
		Job:          &stNext,
		StatusCounts: s.Counts,
	})
	if s.queueVer != queueVerBefore {
		t.Fatalf("progress-only download_upserted advanced queueVer from %d to %d", queueVerBefore, s.queueVer)
	}
	if s.jobsVer != jobsVerBefore {
		t.Fatalf("progress-only download_upserted advanced jobsVer from %d to %d", jobsVerBefore, s.jobsVer)
	}
	if s.DirtyMask()&DirtyQueue == 0 {
		t.Fatalf("progress-only download_upserted did not set DirtyQueue")
	}
	allRows3, _ := s.QueueRows(TabAll)
	if &allRows2[0] != &allRows3[0] {
		t.Fatalf("QueueRows(TabAll) rebuilt on progress-only download_upserted")
	}
	assertDerivedCachesFresh(t, "after progress-only download_upserted", s)

	// Re-capture cached slices after assertDerivedCachesFresh.
	allRows3, _ = s.QueueRows(TabAll)
	doneRows1, _ := s.QueueRows(TabDone)
	failRows1, _ := s.QueueRows(TabFailed)

	// 3. Selective tab invalidation: moving a record into TabDone (ActivityAt unchanged)
	// must NOT invalidate TabFailed or TabAll.
	albDone := alb
	albDone.State = domain.RecordComplete
	albDone.TracksDone = 10
	s.Queue.recordFeed(s, albDone)
	allRows4, _ := s.QueueRows(TabAll)
	doneRows2, _ := s.QueueRows(TabDone)
	failRows2, _ := s.QueueRows(TabFailed)
	if &failRows1[0] != &failRows2[0] {
		t.Fatalf("QueueRows(TabFailed) rebuilt when only TabDone membership changed")
	}
	if &allRows3[0] != &allRows4[0] {
		t.Fatalf("QueueRows(TabAll) rebuilt when only TabDone membership changed")
	}
	if len(doneRows2) != len(doneRows1)+1 {
		t.Fatalf("QueueRows(TabDone) len = %d, want %d", len(doneRows2), len(doneRows1)+1)
	}
	assertDerivedCachesFresh(t, "after selective TabDone membership change", s)
}

func TestQueueClearCountsExcludesActiveStations(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	mkAlb := func(id string, r domain.Rollup, active string) Record {
		return Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: id}, ActiveJobID: active, ActivityAt: now, Rollup: r}
	}
	mkSt := func(id string, st domain.JobStatus) domain.Job {
		return domain.Job{ID: id, Type: "station", Status: st, CreatedAt: now, UpdatedAt: now}
	}
	albRun := domain.Job{ID: "alb-run", Type: "album", Status: domain.JobRunning, ResourceKind: domain.ResourceAlbum, ResourceID: "a-run", CreatedAt: now, UpdatedAt: now}
	doneRec := mkAlb("a1", domain.Rollup{State: domain.RecordComplete, TracksDone: 5, TracksWanted: 5}, "")
	failRec := mkAlb("a2", domain.Rollup{State: domain.RecordPartial, TracksFailed: 1, TracksWanted: 5}, "")
	runRec := mkAlb("a-run", domain.Rollup{}, "alb-run")

	for _, tc := range []struct {
		name        string
		jobs        []domain.Job
		counts      domain.JobStatusCounts
		records     []Record
		albumsTotal int
		want        ClearCounts
	}{
		{"active_stations_preserve_history", []domain.Job{mkSt("s1", domain.JobQueued), mkSt("s2", domain.JobRunning)}, domain.JobStatusCounts{Queued: 1, Running: 1, Total: 2}, []Record{doneRec, failRec}, 2, ClearCounts{Queued: 1, Running: 1, Done: 1, Failed: 1, History: 2}},
		{"active_record_subtracted_and_term_station_counted", []domain.Job{mkSt("sq", domain.JobQueued), mkSt("sd", domain.JobCompleted), albRun}, domain.JobStatusCounts{Queued: 1, Running: 1, Completed: 1, Total: 3}, []Record{runRec, doneRec, failRec}, 3, ClearCounts{Queued: 1, Running: 1, Done: 2, Failed: 1, History: 3}},
		{"only_active_leaves_zero_history", []domain.Job{mkSt("sq", domain.JobQueued), albRun}, domain.JobStatusCounts{Queued: 1, Running: 1, Total: 2}, []Record{runRec}, 1, ClearCounts{Queued: 1, Running: 1, History: 0}},
		{"complete_and_missing_not_double_counted", []domain.Job{mkSt("sq", domain.JobQueued)}, domain.JobStatusCounts{Queued: 1, Total: 1}, []Record{mkAlb("ab", domain.Rollup{State: domain.RecordComplete, TracksDone: 5, TracksWanted: 5, TracksMissing: 1}, "")}, 1, ClearCounts{Queued: 1, Done: 1, Failed: 1, History: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New(func(fn func()) { fn() }, nil)
			s.ApplySnapshot(client.DownloadList{StatusCounts: tc.counts, Downloads: tc.jobs})
			s.SeedQueue(tc.records)
			s.Queue.Summary = &client.LibrarySummary{Albums: client.RecordCounts{Total: tc.albumsTotal}}
			if got := s.QueueClearCounts(); got != tc.want {
				t.Fatalf("QueueClearCounts() = %+v, want %+v", got, tc.want)
			}
		})
	}

	s, settle := live(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/library/albums":
			n := 0
			if slices.Contains(r.URL.Query()["flag"], FilterFailed) {
				n = 1
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": n})
		case "/api/v1/library/playlists", "/api/v1/library/music-videos", "/api/v1/library/pending":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": 0})
		case "/api/v1/downloads":
			_ = json.NewEncoder(w).Encode(client.DownloadList{})
		case "/api/v1/library/summary":
			var sum client.LibrarySummary
			sum.Albums.Total = 2
			sum.Albums.States = map[domain.RecordState]int{domain.RecordComplete: 1, domain.RecordPartial: 1}
			_ = json.NewEncoder(w).Encode(sum)
		default:
			http.NotFound(w, r)
		}
	}))
	s.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Queued: 2, Total: 2},
		Downloads:    []domain.Job{mkSt("s1", domain.JobQueued), mkSt("s2", domain.JobQueued)},
	})
	s.OpenQueue(TabAll)
	settle(func() bool { return s.Queue.counted })
	if s.Queue.history != 2 {
		t.Fatalf("live count() q.history = %d, want 2", s.Queue.history)
	}
}

func TestPausedPaginationStalePageDoesNotResurrectDoneRecord(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	const totalPaused = 101
	pausedAlbums := make([]client.AlbumRecord, totalPaused)
	for i := range totalPaused {
		id := fmt.Sprintf("p-%03d", i+1)
		pausedAlbums[i] = client.AlbumRecord{
			Album: domain.Album{
				ID:         id,
				Name:       fmt.Sprintf("Paused %03d", i+1),
				ArtistName: "Band",
				ResolvedAt: &now,
				Paused:     true,
				Rollup:     domain.Rollup{State: domain.RecordPartial, TracksDone: 1, TracksWanted: 5},
			},
			ActivityAt: now.Add(-time.Duration(i) * time.Minute),
		}
	}

	var (
		mu          sync.Mutex
		doneCount   = 0
		pausedCount = totalPaused
	)
	page2Started := make(chan struct{}, 1)
	page2Served := make(chan struct{}, 1)
	releasePage2 := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(releasePage2) }) })

	s, settle := live(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		switch r.URL.Path {
		case "/api/v1/downloads":
			_ = json.NewEncoder(w).Encode(client.DownloadList{})
		case "/api/v1/library/summary":
			mu.Lock()
			pc, dc := pausedCount, doneCount
			mu.Unlock()
			var sum client.LibrarySummary
			sum.Albums.Total = totalPaused
			sum.Albums.States = map[domain.RecordState]int{
				domain.RecordPartial:  pc,
				domain.RecordComplete: dc,
			}
			sum.Albums.Flags = map[string]int{FilterPaused: pc}
			_ = json.NewEncoder(w).Encode(sum)
		case "/api/v1/library/albums":
			if slices.Contains(q["flag"], FilterPaused) {
				offset, _ := strconv.Atoi(q.Get("offset"))
				limit, _ := strconv.Atoi(q.Get("limit"))
				mu.Lock()
				snapshot := pausedAlbums[:pausedCount]
				mu.Unlock()
				if offset >= 100 {
					// Capture the stale 101-item snapshot BEFORE blocking so releasing
					// page 2 delivers the stale response containing p-101 as Paused.
					select {
					case page2Started <- struct{}{}:
					default:
					}
					select {
					case <-releasePage2:
					case <-r.Context().Done():
						return
					}
				}
				from := min(offset, len(snapshot))
				to := len(snapshot)
				if limit > 0 {
					to = min(from+limit, len(snapshot))
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"items": snapshot[from:to], "total": len(snapshot)})
				if offset >= 100 {
					select {
					case page2Served <- struct{}{}:
					default:
					}
				}
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": 0})
		case "/api/v1/library/playlists", "/api/v1/library/music-videos", "/api/v1/library/pending":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": 0})
		default:
			http.NotFound(w, r)
		}
	}))

	s.OpenQueue(TabDone)
	s.OpenQueue(TabActive)
	settle(func() bool {
		rows, _ := s.QueueRows(TabActive)
		return len(rows) == 100 && s.PausedCount() == totalPaused && s.Queue.List(TabDone).read
	})

	// Request page 2 (containing p-101) and wait until it is blocked in flight.
	s.MoreQueue(TabActive)
	select {
	case <-page2Started:
	case <-time.After(5 * time.Second):
		t.Fatal("page 2 paused request never reached server")
	}

	// While stale page 2 is still in flight, SSE completes p-101 (unpaused + Complete).
	mu.Lock()
	pausedCount = 100
	doneCount = 1
	mu.Unlock()
	doneRec := client.AlbumRecord{
		Album: domain.Album{
			ID:         "p-101",
			Name:       "Paused 101",
			ArtistName: "Band",
			ResolvedAt: &now,
			Paused:     false,
			Rollup:     domain.Rollup{State: domain.RecordComplete, TracksDone: 5, TracksWanted: 5},
		},
		ActivityAt: now.Add(time.Second),
	}
	s.ApplyMessage(domain.DownloadFeedMessage{
		Type:         "resource_updated",
		ResourceKind: domain.ResourceAlbum,
		ResourceID:   "p-101",
		Resource:     doneRec,
	})
	settle(func() bool { return s.PausedCount() == 100 })

	// Release the stale page 2 response still listing p-101 as Paused+Partial.
	releaseOnce.Do(func() { close(releasePage2) })
	select {
	case <-page2Served:
	case <-time.After(5 * time.Second):
		t.Fatal("stale page 2 response did not finish")
	}
	settle(func() bool { return s.Queue.List(TabActive).More == PageIdle })

	activeRows, _ := s.QueueRows(TabActive)
	doneRows, _ := s.QueueRows(TabDone)
	if len(activeRows) != 100 {
		t.Fatalf("[R3] Active tab resurrected completed p-101: len(activeRows) = %d, want 100", len(activeRows))
	}
	if got := s.PausedCount(); got != 100 {
		t.Fatalf("[R3] PausedCount after stale page 2 = %d, want 100", got)
	}
	for _, r := range activeRows {
		if r.Record != nil && r.Record.Ref.ID == "p-101" {
			t.Fatalf("[R3] completed record p-101 appeared in Active tab rows")
		}
	}
	if len(doneRows) != 1 || doneRows[0].Record == nil || doneRows[0].Record.Ref.ID != "p-101" {
		t.Fatalf("[R3] Done tab rows = %+v, want single p-101 record", doneRows)
	}
}

func TestLoadRecordRunPausedWithFailedTracksMatchesCancelledRunAndRejectsStaleHistory(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	ref := domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "123"}
	pausedWithFailure := Record{
		Ref: ref, Name: "Four Tracks", By: "Band", ResolvedAt: true, Paused: true, ActivityAt: now,
		Rollup: domain.Rollup{State: domain.RecordPartial, TracksWanted: 4, TracksDone: 1, TracksFailed: 1},
	}
	realCancelled := domain.Job{
		ID: "job-paused-real", Type: "album", Status: domain.JobCancelled,
		ResourceKind: domain.ResourceAlbum, ResourceID: "123", Title: "Four Tracks",
		TotalItems: 4, CompletedItems: 1, FailedItems: 1, CancelledItems: 2,
		Error: "paused", CreatedAt: now, UpdatedAt: now, FinishedAt: &now,
	}
	staleFailed := domain.Job{
		ID: "job-old-failed", Type: "album", Status: domain.JobFailed,
		ResourceKind: domain.ResourceAlbum, ResourceID: "123", Title: "Four Tracks",
		TotalItems: 4, CompletedItems: 1, FailedItems: 1,
		Error: "old error", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour),
	}
	staleDone := domain.Job{
		ID: "job-old-done", Type: "album", Status: domain.JobCompleted,
		ResourceKind: domain.ResourceAlbum, ResourceID: "123", Title: "Four Tracks",
		TotalItems: 1, CompletedItems: 1,
		CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-2 * time.Hour),
	}

	t.Run("cached_cancelled_run_matches_paused_record_with_failed_track", func(t *testing.T) {
		t.Parallel()
		s := New(func(fn func()) { fn() }, nil)
		s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{realCancelled}, StatusCounts: domain.JobStatusCounts{Cancelled: 1, Total: 1}})
		var got *Job
		s.LoadRecordRun(&pausedWithFailure, func(j *Job) { got = j })
		if got == nil || got.ID != realCancelled.ID || got.RecordOnly {
			t.Fatalf("LoadRecordRun(cached paused+failed) = %+v, want real job %q", got, realCancelled.ID)
		}
	})

	t.Run("uncached_cancelled_run_reads_back_from_backend_even_when_stale_history_cached", func(t *testing.T) {
		t.Parallel()
		var listCalls int
		var mu sync.Mutex
		s, settle := live(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/downloads":
				if r.URL.Query().Get("resource_id") == "123" {
					mu.Lock()
					listCalls++
					mu.Unlock()
					_ = json.NewEncoder(w).Encode(client.DownloadList{Downloads: []domain.Job{realCancelled}, Total: 1})
					return
				}
				_ = json.NewEncoder(w).Encode(client.DownloadList{Downloads: []domain.Job{staleFailed}, Total: 201})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": 0})
			}
		}))
		settle(func() bool { return s.Job(staleFailed.ID) != nil })

		var got *Job
		s.LoadRecordRun(&pausedWithFailure, func(j *Job) { got = j })
		settle(func() bool { return got != nil })
		if got.ID != realCancelled.ID || got.RecordOnly {
			t.Fatalf("LoadRecordRun(stale cached + backend cancelled) = %+v, want real %q", got, realCancelled.ID)
		}
		mu.Lock()
		calls := listCalls
		mu.Unlock()
		if calls != 1 {
			t.Fatalf("backend read-back calls = %d, want 1", calls)
		}
	})

	t.Run("stale_history_never_hijacks_paused_or_failed_record", func(t *testing.T) {
		t.Parallel()
		// Backend only has stale JobFailed / JobCompleted for a paused record -> must fall back to synthetic record, NOT hijack.
		for _, stale := range []domain.Job{staleFailed, staleDone} {
			stale := stale
			s, settle := live(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/api/v1/downloads" && r.URL.Query().Get("resource_id") == "123" {
					_ = json.NewEncoder(w).Encode(client.DownloadList{Downloads: []domain.Job{stale}, Total: 1})
					return
				}
				_ = json.NewEncoder(w).Encode(client.DownloadList{})
			}))
			settle(func() bool { return s.snapshotIn })
			var got *Job
			s.LoadRecordRun(&pausedWithFailure, func(j *Job) { got = j })
			settle(func() bool { return got != nil })
			if !got.RecordOnly || got.ID != "record:album:123" || got.Status != domain.JobCancelled {
				t.Fatalf("paused record with only stale %v returned %+v, want synthetic cancelled record:album:123", stale.Status, got)
			}
			if s.Job(stale.ID) != nil {
				t.Fatalf("unmatched stale %v run %q polluted s.byID", stale.Status, stale.ID)
			}
		}

		// Non-paused failed record must still reject stale JobCancelled and JobCompleted.
		unpausedFailed := pausedWithFailure
		unpausedFailed.Paused = false
		for _, stale := range []domain.Job{realCancelled, staleDone} {
			s := New(func(fn func()) { fn() }, nil)
			s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{stale}})
			var got *Job
			s.LoadRecordRun(&unpausedFailed, func(j *Job) { got = j })
			if got == nil || !got.RecordOnly || got.ID != "record:album:123" || got.Status != domain.JobFailed {
				t.Fatalf("unpaused failed record with stale %v returned %+v, want synthetic failed record:album:123", stale.Status, got)
			}
		}
	})
}

func TestLoadRunFetchesOlderStationByIDAndHandles404AndDeletion(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	oldStation := domain.Job{
		ID: "st-old-205", Type: "station", Status: domain.JobFailed,
		Title: "Night Drive Radio", Storefront: "jp",
		TotalItems: 5, CompletedItems: 1, FailedItems: 1,
		Error: "stream expired", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour),
	}
	missingStation := domain.Job{
		ID: "st-gone-206", Type: "station", Status: domain.JobFailed,
		Title: "Deleted Radio", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-2 * time.Hour),
	}

	s, settle := live(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/downloads" && r.URL.Query().Get("resource_kind") == "none":
			_ = json.NewEncoder(w).Encode(client.DownloadList{Downloads: []domain.Job{oldStation, missingStation}, Total: 2})
		case r.URL.Path == "/api/v1/downloads":
			_ = json.NewEncoder(w).Encode(client.DownloadList{Total: 250, StatusCounts: domain.JobStatusCounts{Failed: 2, Total: 250}})
		case r.URL.Path == "/api/v1/downloads/"+oldStation.ID:
			_ = json.NewEncoder(w).Encode(client.DownloadDetail{
				Job: oldStation,
				Items: []domain.JobItem{
					{ID: "st-item-1", JobID: oldStation.ID, Index: 1, Title: "Track A", Status: domain.ItemFailed, Error: "stream expired"},
				},
				EventCursor: 42,
			})
		case r.URL.Path == "/api/v1/downloads/"+missingStation.ID:
			http.NotFound(w, r)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": 0})
		}
	}))
	// The initial feed snapshot replaces byID and opens the queue. Wait for
	// both before loading a station outside that snapshot's recent window.
	settle(func() bool { return s.Loaded })
	if s.Queue.FindRun(oldStation.ID) == nil || s.Queue.FindRun(missingStation.ID) == nil {
		t.Fatal("initial queue did not include both older stations")
	}
	if s.Job(oldStation.ID) != nil {
		t.Fatalf("expected %q outside feed snapshot before LoadRun", oldStation.ID)
	}

	var got *Job
	var called bool
	s.LoadRun(oldStation.ID, func(j *Job) {
		got = j
		called = true
	})
	settle(func() bool { return called })
	if got == nil || got.ID != oldStation.ID || len(got.Items) != 1 || got.Items[0].Error != "stream expired" {
		t.Fatalf("LoadRun(%q) = %+v, want loaded station with error item", oldStation.ID, got)
	}
	if s.Job(oldStation.ID) == nil {
		t.Fatalf("LoadRun(%q) did not populate s.byID", oldStation.ID)
	}

	// 404 removes the stale station row from the queue and sets a notice.
	var got404 *Job
	var called404 bool
	s.LoadRun(missingStation.ID, func(j *Job) {
		got404 = j
		called404 = true
	})
	settle(func() bool { return called404 })
	if got404 != nil {
		t.Fatalf("LoadRun(404) = %+v, want nil", got404)
	}
	if s.Queue.FindRun(missingStation.ID) != nil {
		t.Fatalf("404 station %q remained in Queue.FindRun", missingStation.ID)
	}
	if !s.Notice.Error || s.Notice.Text == "" {
		t.Fatalf("404 LoadRun did not set error notice: %+v", s.Notice)
	}
}
