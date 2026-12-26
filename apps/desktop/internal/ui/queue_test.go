package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// queueRecords are records in the states the queue shows: downloaded, in
// another region, partly downloaded and paused, failed, missing a file.
func queueRecords(now time.Time) []store.Record {
	rec := func(id, name, by, sf string, st domain.RecordState, done, wanted int, ago time.Duration) store.Record {
		r := store.Record{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: id}, Name: name, By: by, Storefront: sf, ResolvedAt: true,
			Catalog: domain.CatalogOK, ActivityAt: now.Add(-ago)}
		r.State, r.TracksDone, r.TracksWanted = st, done, wanted
		r.Artwork.Colors.Bg = "264653"
		return r
	}
	paused := rec("4", "Late Bloom", "The Velvet Orchard", "", domain.RecordPartial, 2, 5, 4*time.Hour)
	paused.Paused = true
	failed := rec("5", "Tidal Rooms", "Mira Solenne", "jp", domain.RecordPartial, 8, 10, 5*time.Hour)
	failed.TracksFailed = 2
	missing := rec("6", "Salt & Static", "Nightjar Coast", "", domain.RecordPartial, 9, 10, 6*time.Hour)
	missing.TracksMissing = 1
	pl := store.Record{Ref: domain.ResourceRef{Kind: domain.ResourcePlaylist, ID: "pl.1"}, Name: "City Pop Essentials", By: "Apple Music",
		Storefront: "jp", ResolvedAt: true, ActivityAt: now.Add(-2 * time.Hour)}
	pl.State, pl.TracksDone, pl.TracksWanted = domain.RecordComplete, 25, 25
	return []store.Record{
		rec("1", "Orchard Lights", "The Velvet Orchard", "", domain.RecordComplete, 9, 9, time.Hour),
		pl,
		rec("3", "夏夜信号", "青柠电台", "jp", domain.RecordComplete, 10, 10, 3*time.Hour),
		paused, failed, missing,
	}
}

func TestTheRowMenuOpensOnAClickAndDeletesOnlyAFinishedJob(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	a.Screen = ScreenQueue
	run(func() bool { return a.Store.Loaded })

	// A job under way is cancelled from its menu, never deleted.
	a.Tab = int(store.TabActive)
	tt := stillTester(a.View, 1280, 800)
	// A record's run is paused, not cancelled.
	cancels := strings.Count(strings.Join(tt.Texts(), "\n"), "Pause")
	if err := tt.Click("More actions"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Show details") || strings.Count(strings.Join(tt.Texts(), "\n"), "Pause") <= cancels || tt.HasText("Delete…") {
		t.Errorf("a running job's menu shows %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)

	// A downloaded record is removed from amdl, after its dialog.
	a.Tab = int(store.TabDone)
	a.Sync()
	tt.Frame()
	run(func() bool { return a.Store.Queue.List(store.TabDone).Status == store.SearchReady })
	tt.Frame()
	rows, _ := a.Store.QueueRows(store.TabDone)
	if len(rows) == 0 || rows[0].Record == nil {
		t.Fatalf("Done lists %+v", rows)
	}
	done := rows[0].Record
	name := uikit.RecordName(*done)
	if err := tt.Click("More actions"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Show details", "Download again", "Copy link"} {
		if !tt.HasText(want) {
			t.Errorf("a downloaded record's menu has no %q: %q", want, tt.Texts())
		}
	}
	if tt.HasText("Check files") {
		t.Errorf("a downloaded record's menu offers a disk check: %q", tt.Texts())
	}
	if err := tt.Click("Remove from AMDL…"); err != nil {
		t.Fatalf("a downloaded record's menu: %v in %q", err, tt.Texts())
	}
	if !tt.HasText("Remove “" + name + "” from AMDL?") {
		t.Fatalf("no remove dialog in %q", tt.Texts())
	}
	if err := tt.Click("Remove"); err != nil {
		t.Fatal(err)
	}
	run(func() bool { return a.Store.Queue.Find(done.Ref) == nil })
	tt.Frame()
	if tt.HasText("Remove “" + name + "” from AMDL?") {
		t.Errorf("the dialog stays after the removal: %q", tt.Texts())
	}
	if rows, _ := a.Store.QueueRows(store.TabDone); len(rows) > 0 && rows[0].Record != nil && rows[0].Record.Ref == done.Ref {
		t.Errorf("%s still lists after its removal", name)
	}
}

// Each finished row shows its quality, though the feed lists the jobs
// without the tracks it is read from: the row reads them, not only the
// latest download or one opened this run.
func TestEveryFinishedRowShowsItsQuality(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	a.Screen = ScreenQueue
	run(func() bool { return a.Store.Loaded })
	a.Tab = int(store.TabDone)
	tt := stillTester(a.View, 1280, 1600)
	done := a.Store.Filter(store.TabDone, "")
	if len(done) < 2 {
		t.Fatalf("the demo has %d finished jobs, want the latest and one before it", len(done))
	}
	run(func() bool {
		tt.Frame()
		for _, j := range done {
			if jobQuality(j) == "" {
				return false
			}
		}
		return true
	})
	// The hero and active jobs can have the same quality. Match text
	// inside each completed record, up to its own row menu.
	tt.Frame()
	texts := tt.Texts()
	for _, j := range done {
		found := false
		for i, text := range texts {
			if text != j.Name() {
				continue
			}
			end := slices.Index(texts[i:], "More actions")
			if end >= 0 && slices.Contains(texts[i:i+end], "Done") && slices.Contains(texts[i:i+end], jobQuality(j)) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("finished row %q does not show %q", j.Name(), jobQuality(j))
		}
	}
}

// Regression test: SSE progress Sync ticks while scrolled in the Queue list
// must not wipe ui.List measured row heights or jump the scroll position.
func TestQueueListScrollStaysAnchoredAcrossSSESync(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenQueue
	a.Tab = int(store.TabAll)
	s := a.Store
	now := time.Now()
	s.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Running: 1, Queued: 2, Total: 3},
		Downloads: []domain.Job{
			{ID: "run-1", Type: "album", Status: domain.JobRunning, Title: "Active Album", TotalItems: 10, CompletedItems: 4, CreatedAt: now, UpdatedAt: now},
			{ID: "q-1", Type: "album", Status: domain.JobQueued, Title: "Queued Album 1", TotalItems: 8, CreatedAt: now, UpdatedAt: now},
			{ID: "q-2", Type: "album", Status: domain.JobQueued, Title: "Queued Album 2", TotalItems: 8, CreatedAt: now, UpdatedAt: now},
		},
	})
	recs := make([]store.Record, 30)
	for i := range recs {
		r := store.Record{
			Ref:        domain.ResourceRef{Kind: domain.ResourceAlbum, ID: fmt.Sprintf("950%03d", i)},
			Name:       fmt.Sprintf("Queue Album %02d", i),
			By:         "Artist",
			ResolvedAt: true,
			Catalog:    domain.CatalogOK,
			ActivityAt: now.Add(-time.Duration(i+1) * time.Minute),
		}
		r.State, r.TracksDone, r.TracksWanted, r.WantedAll = domain.RecordComplete, 10, 10, true
		recs[i] = r
	}
	s.SeedQueue(recs)

	tt := stillTester(a.View, 1280, 600)
	tt.Frame()

	// Scroll down partway into the queue list (past Up Next / into rows).
	for range 4 {
		tt.Scroll(ui.Point{X: 700, Y: 400}, 0, 120)
		tt.Frame()
	}
	var anchorName string
	var before ui.Rect
	for i := range 30 {
		name := fmt.Sprintf("Queue Album %02d", i)
		if r, ok := tt.Find(name); ok && r.Y > 180 && r.Y < 450 {
			anchorName, before = name, r
			break
		}
	}
	if anchorName == "" {
		t.Fatalf("no visible anchor queue row found: texts=%q", tt.Texts())
	}

	// Simulate an SSE progress tick immediately before a small scroll.
	a.Sync()
	tt.Scroll(ui.Point{X: 700, Y: 400}, 0, 10)
	tt.Frame()
	after, ok := tt.Find(anchorName)
	if !ok {
		t.Fatalf("after Sync+Scroll(+10), %q jumped out of view", anchorName)
	}
	if got := before.Y - after.Y; abs32(got-10) > 1 {
		t.Fatalf("after Sync+Scroll(+10), %q moved %.1f DIPs (want 10.0)", anchorName, got)
	}

	// Also verify upward scroll immediately after Sync does not jump downward.
	a.Sync()
	tt.Scroll(ui.Point{X: 700, Y: 400}, 0, -20)
	tt.Frame()
	afterUp, ok := tt.Find(anchorName)
	if !ok {
		t.Fatalf("after Sync+Scroll(-20), %q jumped out of view", anchorName)
	}
	if got := afterUp.Y - after.Y; abs32(got-20) > 1 {
		t.Fatalf("after Sync+Scroll(-20), %q moved %.1f DIPs (want +20.0)", anchorName, got)
	}
}
