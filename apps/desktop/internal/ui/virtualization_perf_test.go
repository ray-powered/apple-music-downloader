package ui

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func activeArtworkHolders(c *artwork.Cache) (entriesWithHolders int, totalHolders int) {
	if c == nil {
		return 0, 0
	}
	v := reflect.ValueOf(c).Elem().FieldByName("entries")
	if !v.IsValid() || v.IsNil() {
		return 0, 0
	}
	iter := v.MapRange()
	for iter.Next() {
		h := int(iter.Value().Elem().FieldByName("holders").Int())
		if h > 0 {
			entriesWithHolders++
			totalHolders += h
		}
	}
	return entriesWithHolders, totalHolders
}

func countUniqueMountedPrefix(tt *ui.Tester, prefix string) int {
	seen := map[string]struct{}{}
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, prefix) {
			seen[s] = struct{}{}
		}
	}
	return len(seen)
}

// TestQueueUpNextVirtualizationBoundsMountAndArtworkHolds verifies that 100
// queued jobs in Up next mount only viewport-bounded rows, release offscreen
// artwork holds while scrolling, and preserve reorder, promotion, completion,
// and deletion semantics with zero reactivity diagnostics.
func TestQueueUpNextVirtualizationBoundsMountAndArtworkHolds(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := queueRegApp(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/order") {
			testkit.Reply(w, http.StatusOK, map[string]any{"status": "ok"})
			return true
		}
		return false
	})
	a.Art = artwork.NewWith(func(fn func()) { fn() }, http.DefaultTransport)
	a.Art.Pause()
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.EdgeFades = false
	a.Screen = ScreenQueue
	a.Tab = int(store.TabAll)

	base := time.Date(2026, 12, 26, 6, 0, 0, 0, time.UTC)
	downloads := make([]domain.Job, 0, 102)
	for i := range 2 {
		st := base.Add(time.Duration(i) * time.Second)
		downloads = append(downloads, domain.Job{
			ID: fmt.Sprintf("run-%02d", i+1), Type: "album", Status: domain.JobRunning,
			ResourceKind: domain.ResourceAlbum, ResourceID: fmt.Sprintf("alb-run-%02d", i+1),
			Title: fmt.Sprintf("UpNextRun %02d", i+1), ArtistName: "Artist", Storefront: "jp",
			ArtworkURL: fmt.Sprintf("https://example.invalid/art/run-%02d/{w}x{h}bb.{f}", i+1),
			TotalItems: 10, CompletedItems: 4, StartedAt: &st, CreatedAt: st, UpdatedAt: st,
		})
	}
	for i := range 100 {
		qo := int64((i + 1) * 1000)
		ct := base.Add(time.Duration(i+10) * time.Second)
		downloads = append(downloads, domain.Job{
			ID: fmt.Sprintf("q-%03d", i+1), Type: "album", Status: domain.JobQueued,
			ResourceKind: domain.ResourceAlbum, ResourceID: fmt.Sprintf("alb-q-%03d", i+1),
			Title: fmt.Sprintf("UpNextQueue %03d", i+1), ArtistName: "Artist", Storefront: "jp",
			ArtworkURL: fmt.Sprintf("https://example.invalid/art/q-%03d/{w}x{h}bb.{f}", i+1),
			TotalItems: 12, QueueOrder: &qo, CreatedAt: ct, UpdatedAt: ct,
		})
	}
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Running: 2, Queued: 100, Total: 102},
		Downloads:    downloads,
	})
	a.Store.SeedQueue(nil)
	a.Sync()

	t0 := time.Now()
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetScale(1)
	tt.SetDark(true)
	tt.Frame()
	mountDur := time.Since(t0)
	tt.Frame() // allow overscan restore
	mountStats := tt.Stats()

	mountedQueued := countUniqueMountedPrefix(tt, "UpNextQueue ")
	heldEntries, totalHolders := activeArtworkHolders(a.Art)
	if mountedQueued == 0 || mountedQueued > 20 {
		t.Fatalf("expected viewport-bounded mounted queued rows (1..20), got %d", mountedQueued)
	}
	if heldEntries > 25 {
		t.Fatalf("expected bounded artwork holds (<=25), got %d entries (%d holders)", heldEntries, totalHolders)
	}
	if tt.HasText("UpNextQueue 080") {
		t.Fatalf("offscreen queued job 080 should not be mounted at scroll top")
	}

	// Scroll deep into the 100-job queue: offscreen top rows unmount & release
	// their artwork holds while deep rows mount cleanly.
	a.qf.listScroll.ScrollTo(0, 3200)
	tt.Frame()
	tt.Frame()
	deepMounted := countUniqueMountedPrefix(tt, "UpNextQueue ")
	deepHeld, _ := activeArtworkHolders(a.Art)
	if deepMounted == 0 || deepMounted > 20 {
		t.Fatalf("expected viewport-bounded mounted queued rows after scroll (1..20), got %d", deepMounted)
	}
	if deepHeld > 25 {
		t.Fatalf("offscreen artwork holds leaked after scroll: %d entries", deepHeld)
	}
	if tt.HasText("UpNextQueue 001") {
		t.Fatalf("scrolled-away queued job 001 should have unmounted")
	}

	// Scroll back to top and test status change (completion + promotion + reorder + deletion).
	a.qf.listScroll.ScrollTo(0, 0)
	tt.Frame()
	tt.Frame()

	// Complete run-01 and promote q-001 -> Running.
	fin := base.Add(time.Minute)
	downloads[0].Status = domain.JobCompleted
	downloads[0].CompletedItems = 10
	downloads[0].FinishedAt = &fin
	downloads[0].UpdatedAt = fin
	downloads[2].Status = domain.JobRunning
	downloads[2].StartedAt = &fin
	downloads[2].QueueOrder = nil
	downloads[2].UpdatedAt = fin
	beforeStatus := tt.Stats()
	tStatus := time.Now()
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Running: 2, Queued: 99, Completed: 1, Total: 102},
		Downloads:    downloads,
	})
	a.SyncStore()
	tt.Frame()
	statusDur := time.Since(tStatus)
	statusDelta := statsDelta(beforeStatus, tt.Stats())
	if !tt.HasText("UpNextQueue 001") {
		t.Fatalf("promoted job UpNextQueue 001 missing after status update")
	}
	if a.Store.Job("q-001").Status != domain.JobRunning {
		t.Fatalf("expected q-001 running, got %v", a.Store.Job("q-001").Status)
	}

	// Reorder q-003 ahead of q-002.
	a.Store.MoveJob("q-003", 0)
	a.Sync()
	tt.Frame()
	if q := a.Store.Queued(); len(q) == 0 || q[0].ID != "q-003" {
		t.Fatalf("MoveJob failed: first queued=%v", q[0].ID)
	}

	// Delete q-003 from the snapshot.
	downloads = append(downloads[:4], downloads[5:]...)
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Running: 2, Queued: 98, Completed: 1, Total: 101},
		Downloads:    downloads,
	})
	a.SyncStore()
	tt.Frame()
	if tt.HasText("UpNextQueue 003") {
		t.Fatalf("deleted job UpNextQueue 003 still mounted")
	}
	assertZeroDiagnostics(t, tt, "queue-100-virt")

	t.Logf("QUEUE_100_AFTER: mount=%.2fms Made=%d mountedQueued=%d artHeld=%d/%d | status=%.2fms deltaBindings=%d",
		float64(mountDur.Microseconds())/1000.0, mountStats.Made, mountedQueued, heldEntries, totalHolders,
		float64(statusDur.Microseconds())/1000.0, statusDelta.Bindings)
}

// TestSearchAndArtistGridVirtualizationAndMemoStability verifies that 100+
// Search subtab grids (Albums & Songs) and 100+ Artist grids mount only
// viewport-bounded rows, keep artwork holds bounded, avoid invalidating
// unchanged rows via indexedHitsEqual, and support End-key ScrollIntoView onto
// initially unmounted rows.
func TestSearchAndArtistGridVirtualizationAndMemoStability(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Unit-verify indexedHitsEqual stability and change detection.
	appCheck, _ := newTestApp(remoteSettings())
	baseHits := []client.SearchHit{
		{Type: "album", ID: "1", Name: "One", URL: "https://music.apple.com/jp/album/1/1", AudioTraits: []string{"lossless"}},
		{Type: "album", ID: "2", Name: "Two", URL: "https://music.apple.com/jp/album/2/2"},
	}
	idxA := appCheck.indexHits(baseHits)
	idxB := appCheck.indexHits(baseHits)
	if !indexedHitsEqual(idxA, idxB) {
		t.Fatalf("indexedHitsEqual returned false for identical hits")
	}
	mutHits := append([]client.SearchHit(nil), baseHits...)
	mutHits[0].Resource = &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "1", State: domain.RecordComplete}
	if indexedHitsEqual(idxA, appCheck.indexHits(mutHits)) {
		t.Fatalf("indexedHitsEqual missed in-place Resource mark update")
	}

	// 2. Search Albums (100 albums) + Search Songs (120 songs).
	a, _ := newTestApp(remoteSettings())
	a.Art = artwork.NewWith(func(fn func()) { fn() }, http.DefaultTransport)
	a.Art.Pause()
	a.Theme = "dark"
	a.PageMotion = false
	a.FlatBackdrop = true
	a.EdgeFades = false
	a.Screen = ScreenHome

	albums := make([]client.SearchHit, 100)
	for i := range albums {
		albums[i] = client.SearchHit{
			Type: "album", ID: fmt.Sprintf("sa-%03d", i+1),
			Name: fmt.Sprintf("SearchAlb %03d", i+1), ArtistName: "Band",
			ReleaseDate: "2025", TrackCount: 10,
			ArtworkURL: fmt.Sprintf("https://example.invalid/art/sa-%03d/{w}x{h}bb.{f}", i+1),
			URL:        fmt.Sprintf("https://music.apple.com/jp/album/a/%d", i+1),
		}
	}
	songs := make([]client.SearchHit, 120)
	for i := range songs {
		songs[i] = client.SearchHit{
			Type: "song", ID: fmt.Sprintf("ss-%03d", i+1),
			Name: fmt.Sprintf("SearchSong %03d", i+1), ArtistName: "Band",
			AlbumName: "Album", DurationMS: 210_000,
			ArtworkURL: fmt.Sprintf("https://example.invalid/art/ss-%03d/{w}x{h}bb.{f}", i+1),
			URL:        fmt.Sprintf("https://music.apple.com/jp/song/s/%d", i+1),
		}
	}
	a.Store.SetOmniText("band")
	a.Store.WantSearch("band")
	a.Store.Search.Term = "band"
	a.Store.Search.Focus = "albums"
	a.Store.Search.Status = store.SearchReady
	a.Store.Search.Result = &client.SearchResult{
		Albums: &client.HitGroup{Items: albums, NextOffset: 0},
		Songs:  &client.HitGroup{Items: songs, NextOffset: 0},
	}

	t0 := time.Now()
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetScale(1)
	tt.Frame()
	searchMountDur := time.Since(t0)
	searchMountStats := tt.Stats()

	mountedSearchAlb := countUniqueMountedPrefix(tt, "SearchAlb ")
	searchHeld, _ := activeArtworkHolders(a.Art)
	if mountedSearchAlb == 0 || mountedSearchAlb > 35 {
		t.Fatalf("Search 100 albums mounted %d tiles (want <= 35)", mountedSearchAlb)
	}
	if searchHeld > 35 {
		t.Fatalf("Search 100 albums held %d artworks (want <= 35)", searchHeld)
	}
	if tt.HasText("SearchAlb 100") {
		t.Fatalf("offscreen SearchAlb 100 should not be mounted at scroll top")
	}

	// Unrelated revSearch tick must rebuild 0 nodes.
	beforeRev := tt.Stats()
	a.sig.revSearch.Set(a.sig.revSearch.Peek() + 1)
	tt.Frame()
	revDelta := statsDelta(beforeRev, tt.Stats())
	if revDelta.Made != 0 {
		t.Fatalf("unrelated revSearch tick rebuilt %d nodes (want 0)", revDelta.Made)
	}

	// Scroll 10 steps and verify mounted count stays bounded.
	tScroll := time.Now()
	for range 10 {
		tt.Scroll(ui.Point{X: 700, Y: 500}, 0, 260)
		tt.Frame()
	}
	scrollDur := time.Since(tScroll)
	afterScrollAlb := countUniqueMountedPrefix(tt, "SearchAlb ")
	if afterScrollAlb == 0 || afterScrollAlb > 70 {
		t.Fatalf("Search 100 albums after scroll mounted %d tiles (want <= 70)", afterScrollAlb)
	}
	a.scrollState("home-body").ScrollTo(0, 0)
	tt.Frame()

	// Keyboard End jumps to offscreen album 100, mounts it via Keep, and scrolls into view.
	a.enterResults(false)
	tt.Frame()
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	tt.Frame()
	if a.searchSel != "album:sa-100" {
		t.Fatalf("End selected %q, want album:sa-100", a.searchSel)
	}
	if !tt.HasText("SearchAlb 100") {
		t.Fatalf("End key did not mount & reveal offscreen SearchAlb 100")
	}
	if st := a.scrollState("home-body"); st.Y() <= 0 {
		t.Fatalf("End key did not scroll home-body to reveal SearchAlb 100 (Y=%.1f)", st.Y())
	}

	// Switch to Songs (120 songs) and verify virtualization too.
	a.focusGroup("songs")
	tt.Frame()
	mountedSongs := countUniqueMountedPrefix(tt, "SearchSong ")
	if mountedSongs == 0 || mountedSongs > 45 {
		t.Fatalf("Search 120 songs mounted %d cards (want <= 45)", mountedSongs)
	}
	if tt.HasText("SearchSong 120") {
		t.Fatalf("offscreen SearchSong 120 should not be mounted at scroll top")
	}

	// 3. Artist page (100 albums).
	artistAlbums := make([]client.SearchHit, 100)
	for i := range artistAlbums {
		artistAlbums[i] = client.SearchHit{
			Type: "album", ID: fmt.Sprintf("aa-%03d", i+1),
			Name: fmt.Sprintf("ArtistAlb %03d", i+1), ArtistName: "Band",
			ReleaseDate: "2025", TrackCount: 10,
			ArtworkURL: fmt.Sprintf("https://example.invalid/art/aa-%03d/{w}x{h}bb.{f}", i+1),
			URL:        fmt.Sprintf("https://music.apple.com/jp/album/aa/%d", i+1),
		}
	}
	beforeArtist := tt.Stats()
	tArtist := time.Now()
	a.Store.Search.Artist = store.ArtistPages{
		ID: "ar-100", Status: store.SearchReady,
		Artist: client.SearchHit{Type: "artist", ID: "ar-100", Name: "Band"},
		Albums: client.HitGroup{Items: artistAlbums},
	}
	a.Sync()
	tt.Frame()
	artistMountDur := time.Since(tArtist)
	artistDelta := statsDelta(beforeArtist, tt.Stats())
	mountedArtistAlb := countUniqueMountedPrefix(tt, "ArtistAlb ")
	if mountedArtistAlb == 0 || mountedArtistAlb > 35 {
		t.Fatalf("Artist 100 albums mounted %d tiles (want <= 35)", mountedArtistAlb)
	}
	if tt.HasText("ArtistAlb 100") {
		t.Fatalf("offscreen ArtistAlb 100 should not be mounted at scroll top")
	}

	// Keyboard End on Artist page reveals ArtistAlb 100.
	a.enterResults(false)
	tt.Frame()
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("ArtistAlb 100") {
		t.Fatalf("End key on Artist page did not mount & reveal ArtistAlb 100")
	}
	assertZeroDiagnostics(t, tt, "search-artist-100-virt")

	t.Logf("SEARCH_100_AFTER: mount=%.2fms Made=%d mountedAlb=%d artHeld=%d revBindings=%d scroll10=%.2fms afterScrollAlb=%d mountedSongs=%d | ARTIST_100_AFTER: mount=%.2fms deltaMade=%d mountedAlb=%d",
		float64(searchMountDur.Microseconds())/1000.0, searchMountStats.Made, mountedSearchAlb, searchHeld, revDelta.Bindings,
		float64(scrollDur.Microseconds())/1000.0, afterScrollAlb, mountedSongs,
		float64(artistMountDur.Microseconds())/1000.0, artistDelta.Made, mountedArtistAlb)
}

// TestCloudUploadedTracksDialogVirtualizationAndFineGrainedDelete verifies
// that 200+ Cloud uploaded tracks mount only viewport-bounded rows, scroll
// cleanly to deep rows, and toggle/confirm delete on 1 track without
// rebuilding all 200 rows.
func TestCloudUploadedTracksDialogVirtualizationAndFineGrainedDelete(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	tracks := make([]domain.CloudTrack, 200)
	for i := range tracks {
		tracks[i] = domain.CloudTrack{
			CloudID:    uint32(i + 1),
			Title:      fmt.Sprintf("CloudTrack %03d", i+1),
			Artist:     "Band",
			Album:      "Album",
			Format:     "m4a",
			DurationMS: 210_000,
		}
	}
	var deletedID atomic.Uint32
	a, run := demoOver(t, cloudRedesignRoutes(cloudRedesignAccounts(), map[string]http.HandlerFunc{
		"GET /api/v1/cloud-library/tracks": func(w http.ResponseWriter, r *http.Request) {
			del := deletedID.Load()
			out := make([]domain.CloudTrack, 0, len(tracks))
			for _, tr := range tracks {
				if tr.CloudID != del {
					out = append(out, tr)
				}
			}
			testkit.Reply(w, http.StatusOK, domain.CloudTracksResponse{
				AccountID: r.URL.Query().Get("account_id"),
				Tracks:    out,
			})
		},
		"DELETE /api/v1/cloud-library/tracks": func(w http.ResponseWriter, _ *http.Request) {
			deletedID.Store(1)
			testkit.Reply(w, http.StatusOK, domain.CloudDeleteTracksResponse{AccountID: "acc-cn", Deleted: 1})
		},
	}))
	a.Go(ScreenLibrary)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool { tt.Frame(); return len(a.Store.CloudAccounts()) == 2 })

	beforeOpen := tt.Stats()
	tOpen := time.Now()
	a.openCloudTracks()
	run(func() bool { return a.Store.Cloud != nil && a.Store.Cloud.Tracks != nil })
	tt.Frame()
	openDur := time.Since(tOpen)
	openDelta := statsDelta(beforeOpen, tt.Stats())

	mountedTracks := countUniqueMountedPrefix(tt, "CloudTrack ")
	if mountedTracks == 0 || mountedTracks > 25 {
		t.Fatalf("Cloud 200 tracks mounted %d rows (want 1..25)", mountedTracks)
	}
	if tt.HasText("CloudTrack 180") {
		t.Fatalf("offscreen CloudTrack 180 should not be mounted at scroll top")
	}

	// Clicking Delete on 1 track must update ONLY that row (not rebuild all 200).
	beforeDel := tt.Stats()
	tDel := time.Now()
	if err := tt.Click(locales.ActionDelete()); err != nil {
		t.Fatalf("click Delete: %v", err)
	}
	tt.Frame()
	delDur := time.Since(tDel)
	delDelta := statsDelta(beforeDel, tt.Stats())
	if delDelta.Made > 25 {
		t.Fatalf("clicking Delete rebuilt %d nodes (want <= 25 for 1 row, not full list rebuild)", delDelta.Made)
	}
	if !tt.HasText(locales.CloudConfirmDelete()) {
		t.Fatalf("expected inline Confirm delete button")
	}

	// Confirm delete removes CloudTrack 001 cleanly while keeping siblings mounted.
	beforeConfirm := tt.Stats()
	if err := tt.Click(locales.CloudConfirmDelete()); err != nil {
		t.Fatalf("click Confirm delete: %v", err)
	}
	run(func() bool {
		tt.Frame()
		return a.Store.Cloud != nil && a.Store.Cloud.Tracks != nil && len(a.Store.Cloud.Tracks.Tracks) == 199
	})
	tt.Frame()
	confirmDelta := statsDelta(beforeConfirm, tt.Stats())
	if tt.HasText("CloudTrack 001") {
		t.Fatalf("deleted CloudTrack 001 still visible")
	}
	if !tt.HasText("CloudTrack 002") {
		t.Fatalf("sibling CloudTrack 002 missing after deleting track 1")
	}
	if confirmDelta.Made > 40 {
		t.Fatalf("confirming delete rebuilt %d nodes (want bounded to 1 incoming row)", confirmDelta.Made)
	}

	// Scrolling deep into the 199-track list mounts deep tracks and unmounts top tracks.
	a.cloud.Tracks.ListEl.ScrollTo(150, 0)
	tt.Frame()
	tt.Frame()
	deepMounted := countUniqueMountedPrefix(tt, "CloudTrack ")
	if deepMounted == 0 || deepMounted > 25 {
		t.Fatalf("Cloud scrolled list mounted %d rows (want 1..25)", deepMounted)
	}
	if !tt.HasText("CloudTrack 152") {
		t.Fatalf("expected CloudTrack 152 visible after ScrollTo(150): texts=%q", tt.Texts())
	}
	if tt.HasText("CloudTrack 002") {
		t.Fatalf("scrolled-away CloudTrack 002 should have unmounted")
	}
	assertZeroDiagnostics(t, tt, "cloud-200-virt")

	t.Logf("CLOUD_200_AFTER: mount=%.2fms deltaMade=%d mountedRows=%d | clickDelete=%.2fms delMade=%d delBindings=%d",
		float64(openDur.Microseconds())/1000.0, openDelta.Made, mountedTracks,
		float64(delDur.Microseconds())/1000.0, delDelta.Made, delDelta.Bindings)
}

// TestQueueUpNextVirtualizedDragEdgeCases verifies drag-reorder edge cases in a
// 100-job virtualized Up next list:
//  1. Deep-scrolled drag-drop (both multi-frame and single-frame tt.Drag) lands
//     at the exact target slot without scrollY drift or stale LayoutBounds.
//  2. Dragging the top viewport anchor row while deep-scrolled keeps scrollY
//     pinned instead of dragging the scroll viewport along with the row.
//  3. Promoting the actively dragged queued job to Running via SyncStore()
//     immediately restores the row's visibility, suppresses MyGo's default drag
//     copy while the pointer is still held and moved, and unpins KeepOffset so
//     subsequent removals above the viewport stay scroll-anchored.
func TestQueueUpNextVirtualizedDragEdgeCases(t *testing.T) {
	t.Parallel()

	newDeepQueue := func(t *testing.T) (*App, *ui.Tester, []domain.Job, time.Time) {
		t.Helper()
		a, _ := queueRegApp(t, func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/order") {
				testkit.Reply(w, http.StatusOK, map[string]any{"status": "ok"})
				return true
			}
			return false
		})
		a.Art = artwork.NewWith(func(fn func()) { fn() }, http.DefaultTransport)
		a.Art.Pause()
		a.Theme = "dark"
		a.PageMotion = true
		a.FlatBackdrop = true
		a.EdgeFades = false
		a.Screen = ScreenQueue
		a.Tab = int(store.TabAll)

		base := time.Date(2026, 12, 26, 6, 0, 0, 0, time.UTC)
		downloads := make([]domain.Job, 0, 102)
		for i := range 2 {
			st := base.Add(time.Duration(i) * time.Second)
			downloads = append(downloads, domain.Job{
				ID: fmt.Sprintf("run-%02d", i+1), Type: "album", Status: domain.JobRunning,
				ResourceKind: domain.ResourceAlbum, ResourceID: fmt.Sprintf("alb-run-%02d", i+1),
				Title: fmt.Sprintf("UpNextRun %02d", i+1), ArtistName: "Artist", Storefront: "jp",
				ArtworkURL: fmt.Sprintf("https://example.invalid/art/run-%02d/{w}x{h}bb.{f}", i+1),
				TotalItems: 10, CompletedItems: 4, StartedAt: &st, CreatedAt: st, UpdatedAt: st,
			})
		}
		for i := range 100 {
			qo := int64((i + 1) * 1000)
			ct := base.Add(time.Duration(i+10) * time.Second)
			downloads = append(downloads, domain.Job{
				ID: fmt.Sprintf("q-%03d", i+1), Type: "album", Status: domain.JobQueued,
				ResourceKind: domain.ResourceAlbum, ResourceID: fmt.Sprintf("alb-q-%03d", i+1),
				Title: fmt.Sprintf("UpNextQueue %03d", i+1), ArtistName: "Artist", Storefront: "jp",
				ArtworkURL: fmt.Sprintf("https://example.invalid/art/q-%03d/{w}x{h}bb.{f}", i+1),
				TotalItems: 12, QueueOrder: &qo, CreatedAt: ct, UpdatedAt: ct,
			})
		}
		a.Store.ApplySnapshot(client.DownloadList{
			StatusCounts: domain.JobStatusCounts{Running: 2, Queued: 100, Total: 102},
			Downloads:    downloads,
		})
		a.Store.SeedQueue(nil)
		a.Sync()

		tt := ui.NewTester(a.View, 1280, 800)
		t.Cleanup(tt.Close)
		tt.SetScale(1)
		tt.SetDark(true)
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		return a, tt, downloads, base
	}

	t.Run("deep_scroll_drop_exact_slot", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		a, tt, _, _ := newDeepQueue(t)

		a.qf.listScroll.ScrollTo(0, 35+50*queueRow+20)
		tt.Frame()
		tt.Frame()
		if _, mounted := a.qf.rowEls["up-next"]; mounted {
			t.Fatalf("expected up-next header unmounted at deep scroll")
		}
		x, y := drag(t, tt, "UpNextQueue 056", "UpNextQueue 054")
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		tt.Release(ui.Point{X: x, Y: y})
		tt.Frame()
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		if got := queuedIDs(a)[53]; got != "q-056" {
			t.Fatalf("deep-scroll drop landed %q at slot 54, want q-056 (order[50:58]=%v)", got, queuedIDs(a)[50:58])
		}
		assertZeroDiagnostics(t, tt, "queue-deep-drop")
	})

	t.Run("deep_scroll_same_frame_drag_drop", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		a, tt, _, _ := newDeepQueue(t)

		a.qf.listScroll.ScrollTo(0, 35+50*queueRow+20)
		tt.Frame()
		tt.Frame()
		src, ok1 := tt.Find("UpNextQueue 056")
		dst, ok2 := tt.Find("UpNextQueue 054")
		if !ok1 || !ok2 {
			t.Fatalf("missing deep-scrolled rows: src=%v dst=%v", ok1, ok2)
		}
		// Single-frame PointerDown -> PointerMove -> PointerUp before layout
		// must anchor off the laid-out item order rather than mutated d.order.
		tt.Drag(src.Center(), dst.Center())
		tt.Frame()
		if got := queuedIDs(a)[53]; got != "q-056" {
			t.Fatalf("same-frame deep-scroll drop landed %q at slot 54, want q-056 (order[50:58]=%v)", got, queuedIDs(a)[50:58])
		}
		assertZeroDiagnostics(t, tt, "queue-deep-same-frame-drop")
	})

	t.Run("same_frame_drop_landing_phase_aligned_no_rebound", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name    string
			scrollY float32
			from    int
			to      int
		}{
			{name: "top_1_to_4", scrollY: 0, from: 1, to: 4},
			{name: "deep_56_to_54", scrollY: 35 + 50*queueRow + 20, from: 56, to: 54},
			{name: "deep_56_to_52", scrollY: 35 + 50*queueRow + 20, from: 56, to: 52},
			{name: "deep_56_to_57", scrollY: 35 + 50*queueRow + 20, from: 56, to: 57},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				ui.TakeTurn(t)
				a, tt, _, _ := newDeepQueue(t)
				if tc.scrollY > 0 {
					a.qf.listScroll.ScrollTo(0, tc.scrollY)
					tt.Frame()
					tt.Frame()
				}
				fromTitle := fmt.Sprintf("UpNextQueue %03d", tc.from)
				toTitle := fmt.Sprintf("UpNextQueue %03d", tc.to)
				src, ok1 := tt.Find(fromTitle)
				dst, ok2 := tt.Find(toTitle)
				if !ok1 || !ok2 {
					t.Fatalf("missing rows %q=%v %q=%v", fromTitle, ok1, toTitle, ok2)
				}
				tt.Drag(src.Center(), dst.Center())
				wantID := fmt.Sprintf("q-%03d", tc.from)
				if got := queuedIDs(a)[tc.to-1]; got != wantID {
					t.Fatalf("same-frame drop %d->%d landed %q at slot %d, want %q", tc.from, tc.to, got, tc.to, wantID)
				}
				var maxDrift float32
				var ys []float32
				for range 17 {
					r, ok := tt.Find(fromTitle)
					if !ok {
						t.Fatalf("missing dragged row %q during landing", fromTitle)
					}
					ys = append(ys, r.Y)
					maxDrift = max(maxDrift, r.Y-dst.Y, dst.Y-r.Y)
					tt.Frame()
				}
				if maxDrift > 1 {
					t.Fatalf("same-frame drop %d->%d rebounded %.2f DIP (> 1 DIP): target=%.1f ys=%v", tc.from, tc.to, maxDrift, dst.Y, ys)
				}
				assertZeroDiagnostics(t, tt, "queue-same-frame-landing-"+tc.name)
			})
		}
	})

	t.Run("deep_scroll_top_anchor_drag_keeps_scroll_pinned", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		a, tt, _, _ := newDeepQueue(t)

		a.qf.listScroll.ScrollTo(0, 35+50*queueRow+20)
		tt.Frame()
		tt.Frame()
		initialY := a.qf.listScroll.Y()

		x, y := drag(t, tt, "UpNextQueue 051", "UpNextQueue 054")
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		if d := a.qf.listScroll.Y() - initialY; d > 1 || d < -1 {
			t.Fatalf("dragging top anchor scrolled viewport by %.1f DIP (%.1f -> %.1f)", d, initialY, a.qf.listScroll.Y())
		}
		tt.Release(ui.Point{X: x, Y: y})
		tt.Frame()
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		if got := queuedIDs(a)[53]; got != "q-051" {
			t.Fatalf("top-anchor drop landed %q at slot 54, want q-051 (order[50:58]=%v)", got, queuedIDs(a)[50:58])
		}
		assertZeroDiagnostics(t, tt, "queue-anchor-drag")
	})

	t.Run("mid_drag_promotion_restores_row_visibility_without_residual_ghost", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		a, tt, downloads, base := newDeepQueue(t)

		x, y := drag(t, tt, "UpNextQueue 001", "UpNextQueue 004")
		fin := base.Add(time.Minute)
		downloads[2].Status = domain.JobRunning
		downloads[2].QueueOrder = nil
		downloads[2].StartedAt = &fin
		downloads[2].UpdatedAt = fin
		a.Store.ApplySnapshot(client.DownloadList{
			StatusCounts: domain.JobStatusCounts{Running: 3, Queued: 99, Total: 102},
			Downloads:    downloads,
		})
		a.SyncStore()
		tt.Frame()
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		r := a.qf.rowEls["up:q-001"].Bounds()
		at := ui.Point{X: x + 215, Y: y}
		tt.MoveTo(at)
		for range 18 {
			tt.Advance(16 * time.Millisecond)
		}
		before := cloneRGBA(testImage(t, tt))

		tt.Release(at)
		tt.Frame()
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		mid := cloneRGBA(testImage(t, tt))
		patch := ui.Rect{X: 215, Y: y - 27, W: 295, H: 55}
		if delta := rectMeanAbsDiff(t, before, mid, patch); delta > 1 {
			t.Fatalf("residual drag ghost visible under held pointer after promotion (diff=%.2f)", delta)
		}

		// An unrelated full Sync() afterwards must produce zero visual change
		// on the promoted row (proving it was already visible right after SyncStore).
		a.Sync()
		tt.Frame()
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		after := cloneRGBA(testImage(t, tt))
		rect := ui.Rect{X: r.X + 5, Y: r.Y + 5, W: 295, H: 55}
		if diff := rectMeanAbsDiff(t, before, after, rect); diff > 1 {
			t.Fatalf("promoted dragged row changed between held pointer and Sync (diff=%.2f)", diff)
		}
		if diff := rectMeanAbsDiff(t, mid, after, rect); diff > 1 {
			t.Fatalf("promoted dragged row remained stale/hidden until unrelated Sync (diff=%.2f)", diff)
		}
		assertZeroDiagnostics(t, tt, "queue-mid-drag-promote")
	})

	t.Run("mid_drag_promotion_unpins_scroll_anchor", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		a, tt, downloads, base := newDeepQueue(t)

		a.qf.listScroll.ScrollTo(0, 35+50*queueRow+20)
		tt.Frame()
		tt.Frame()
		x, y := drag(t, tt, "UpNextQueue 056", "UpNextQueue 054")
		fin := base.Add(time.Minute)
		downloads[57].Status = domain.JobRunning
		downloads[57].QueueOrder = nil
		downloads[57].StartedAt = &fin
		downloads[57].UpdatedAt = fin
		a.Store.ApplySnapshot(client.DownloadList{
			StatusCounts: domain.JobStatusCounts{Running: 3, Queued: 99, Total: 102},
			Downloads:    downloads,
		})
		a.SyncStore()
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		tt.Release(ui.Point{X: x, Y: y})
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		if a.qd.item != "" || a.qd.landed != "" {
			t.Fatalf("drag still active after mid-drag promotion + release: item=%q landed=%q", a.qd.item, a.qd.landed)
		}
		checkAnchor := func(removeCount int) {
			oldY := a.qf.rowEls["up:q-053"].LayoutBounds().Y
			a.Store.ApplySnapshot(client.DownloadList{
				StatusCounts: domain.JobStatusCounts{Running: 3 - removeCount, Queued: 99, Total: 102 - removeCount},
				Downloads:    downloads[removeCount:],
			})
			a.SyncStore()
			for range 25 {
				tt.Advance(16 * time.Millisecond)
			}
			nextY := a.qf.rowEls["up:q-053"].LayoutBounds().Y
			if d := nextY - oldY; d > 1 || d < -1 {
				t.Fatalf("after removing running job %d above viewport, q-053 jumped from %.1f to %.1f (KeepOffset stuck)", removeCount, oldY, nextY)
			}
		}
		checkAnchor(1)
		a.Sync()
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		checkAnchor(2)
		assertZeroDiagnostics(t, tt, "queue-mid-drag-unpin")
	})
}
