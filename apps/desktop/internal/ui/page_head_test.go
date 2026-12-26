package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/format"
)

// A record that is whole with no run of it in the store (the feed lists a
// page of runs) shows the completed figures at once and fills in its size and
// time from the backend, in the same columns.
func TestAWholeRecordWithoutARunReadsItsSizeAndTime(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	s := a.Store
	run(func() bool { return s.Loaded })
	done := jobOf(s, "920005", domain.JobCompleted)
	if done == nil {
		t.Fatal("the demo has no finished download of Orchard Lights")
	}
	h := client.SearchHit{Type: "album", ID: "920005", Name: "Orchard Lights", URL: "https://music.apple.com/us/album/orchard-lights/920005"}
	h.Resource = &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "920005", State: domain.RecordComplete,
		TracksDone: done.TotalItems, TracksWanted: done.TotalItems, WantedAll: true}
	s.Jobs = nil
	s.InvalidateJobs()
	a.OpenAlbum(h)
	run(func() bool { return s.Search.Album.Status == store.SearchReady })
	tt := stillTester(a.View, 1280, 800)
	tt.Frame()
	for _, want := range []string{"SIZE", "ELAPSED", "REGION", "TRACKS"} {
		if !tt.HasText(want) {
			t.Fatalf("a whole record's head lacks %q: %q", want, tt.Texts())
		}
	}
	// Verify ELAPSED fits cleanly inside its hero column without clipping or
	// colliding with REGION even in a narrow 900x560 window with sidebar open.
	tt.Resize(900, 560)
	if !a.SidebarShown() {
		a.ToggleSidebar()
	}
	tt.Frame()
	elRect, ok1 := tt.Find("ELAPSED")
	regRect, ok2 := tt.Find("REGION")
	if !ok1 || !ok2 {
		t.Fatalf("compact head with sidebar missing ELAPSED or REGION: %q", tt.Texts())
	}
	colW := (pageHero(a.pageWidth(), a.heroCompact()).width - 3*heroGap) / 4
	shapedW := ui.ShapeText("ELAPSED", style.Of(style.FontSize(11), style.FontWeight(600), style.LetterSpacing(0.77)), 0).Width
	if shapedW > colW || elRect.X+elRect.W >= regRect.X {
		t.Errorf("ELAPSED (shaped=%.1f, rect=%+v) exceeds column %.1f or overlaps REGION (%+v) at 900x560 with sidebar", shapedW, elRect, colW, regRect)
	}
	tt.Resize(1280, 800)
	tt.Frame()
	run(func() bool { a.Store.WatchRun(true); return s.Search.Album.Run.OK })
	tt.Frame()
	r := s.Search.Album.Run
	if r.Size <= 0 || r.Took <= 0 {
		t.Fatalf("the read gave size %d, time %v", r.Size, r.Took)
	}
	num, _, _ := strings.Cut(format.Bytes(r.Size), " ")
	if !tt.HasText(num) || !tt.HasText(format.Duration(r.Took)) {
		t.Errorf("the head does not show %s and %s: %q", num, format.Duration(r.Took), tt.Texts())
	}
}

// valueUnder is the text under the figure named name, in its column (joining
// any contiguous inline suffix segment on the same baseline, such as YYYY +
// .MM.DD).
func valueUnder(t *testing.T, tt *ui.Tester, name string) string {
	t.Helper()
	label, ok := tt.Find(name)
	if !ok {
		t.Fatalf("no figure %q in %q", name, tt.Texts())
	}
	texts := tt.Texts()
	for i, text := range texts {
		r, ok := tt.Find(text)
		if !ok || r.X != label.X || r.Y <= label.Y || r.Y >= label.Y+40 {
			continue
		}
		var b strings.Builder
		b.WriteString(text)
		right := r.X + r.W
		for _, next := range texts[i+1:] {
			nr, ok := tt.Find(next)
			if !ok || nr.X < right-1 || nr.X > right+2 || nr.Y < r.Y-10 || nr.Y > r.Y+10 {
				break
			}
			b.WriteString(next)
			right = nr.X + nr.W
		}
		return b.String()
	}
	t.Fatalf("nothing under %q", name)
	return ""
}

// A run that ended shows its share as its tracks figure counts it, whether
// or not its tracks have arrived.
func TestAnEndedRunsPercentIsItsTracksFigure(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	s := a.Store
	run(func() bool { return s.Loaded })
	failed := jobOf(s, "920003", domain.JobFailed)
	if failed == nil {
		for _, j := range s.Jobs {
			if j.Status == domain.JobFailed && j.ResourceKind == domain.ResourceAlbum {
				failed = j
				break
			}
		}
	}
	if failed == nil {
		t.Fatal("the demo has no failed album download")
	}
	failed.Items = nil
	failed.TotalItems, failed.CompletedItems, failed.SkippedItems, failed.FailedItems = 10, 8, 0, 2
	a.OpenJob(failed.ID)
	tt := stillTester(a.View, 1189, 838)
	tt.Frame()
	if got := valueUnder(t, tt, "TRACKS"); got != "8 / 10" {
		t.Fatalf("the tracks figure reads %q", got)
	}
	if !tt.HasText("80%") {
		t.Errorf("the share is not 80%% like the tracks figure: %q", tt.Texts())
	}
}

// A record's size and time read for its page are that record's alone: the
// next album opened shows none of them, not even for a frame, before its
// own arrive.
func TestTheNextAlbumShowsNoneOfTheLastOnesFigures(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	s := a.Store
	run(func() bool { return s.Loaded })
	s.Search.Album.Run = store.PageRun{Key: "album:920005:8", Size: 572300000, Took: 318 * time.Second, Storefront: "us", OK: true}
	a.OpenAlbum(demoAlbum)
	if r := s.Search.Album.Run; r.Size != 0 || r.Took != 0 || r.Storefront != "" {
		t.Errorf("the page of %s carries the last record's figures: %+v", demoAlbum.Name, r)
	}
}

// When an album's release track count is not yet known (0 on the opening hit),
// TRACKS renders "—" (or "done / —" for a partial download) instead of "0" or
// falling back to the partial count, and updates once SearchReady arrives.
func TestUnknownTrackCountShowsDashUntilSearchReady(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.PageMotion = false
	s := a.Store
	h := client.SearchHit{
		Type:       "album",
		ID:         "1888043177",
		Name:       "Oshi No Ko Vol.3",
		ArtistName: "Takuro Iga",
		URL:        "https://music.apple.com/cn/album/oshi-no-ko-vol-3/1888043177",
	}
	a.OpenAlbum(h)
	s.Search.Album.Status = store.SearchLoading
	tt := stillTester(a.View, 1280, 800)
	tt.Frame()
	dashes := 0
	for _, txt := range tt.Texts() {
		if txt == "0" {
			t.Fatalf("unknown album TRACKS rendered 0 instead of —: %q", tt.Texts())
		}
		if txt == "—" {
			dashes++
		}
	}
	if dashes != 4 {
		t.Fatalf("expected 4 '—' figures (RELEASED/GENRE/LENGTH/TRACKS), got %d in %q", dashes, tt.Texts())
	}

	// Partial record without ReleaseTrackCount should show "1 / —", not "1".
	h.Resource = &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: h.ID, State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1}
	a.OpenAlbum(h)
	s.Search.Album.Status = store.SearchLoading
	tt.Frame()
	if got := valueUnder(t, tt, "TRACKS"); got != "1 / —" {
		t.Fatalf("partial unknown album TRACKS before SearchReady = %q, want 1 / —", got)
	}

	tracks := make([]client.AlbumTrack, 48)
	for i := range tracks {
		tracks[i] = client.AlbumTrack{ID: fmt.Sprintf("t-%d", i+1), TrackNumber: i + 1, DiscNumber: 1, Name: "Track", DurationMS: 120_000}
	}
	s.Search.Album.Status = store.SearchReady
	s.Search.Album.Album = client.Album{
		ID: h.ID, Title: h.Name, ArtistName: h.ArtistName, ReleaseDate: "2026-04-08", Genre: "Anime",
		TrackCount: 48, DiscCount: 1, Tracks: tracks,
	}
	a.Sync()
	tt.Frame()
	if got := valueUnder(t, tt, "TRACKS"); got != "1 / 48" {
		t.Fatalf("partial album TRACKS after SearchReady = %q, want 1 / 48", got)
	}

	// Opening an album from Apple Library ignores its saved-song subset count
	// (TrackCount: 1) while SearchLoading so it never leaks as the release count.
	a.openAppleAlbum(domain.AppleLibraryItem{
		Kind: "albums", ID: "l.1888043177", CatalogID: "1888043177",
		URL:  "https://music.apple.com/cn/album/oshi-no-ko-vol-3/1888043177",
		Name: "Oshi No Ko Vol.3", ArtistName: "Takuro Iga", TrackCount: 1,
	})
	s.Search.Album.Status = store.SearchLoading
	a.Sync()
	tt.Frame()
	for _, txt := range tt.Texts() {
		if txt == "1" {
			t.Fatalf("Library album leaked subset track count 1 while loading: %q", tt.Texts())
		}
	}
}

// Opening a partial single-track album with TrackCount 0 initially binds the
// completed single-track job; once SearchReady resolves the full album,
// followAlbumJob closes the auto-bound job so the page shows MarkPartial ("1 / 48")
// and "Download the rest", while OpenJob keeps the explicit job detail view.
// Also verifies WithheldCount is not subtracted twice from len(Album.Tracks).
func TestPartialAlbumReevaluatesAutoBoundJobAndWithheldTracksOnSearchReady(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	s := a.Store
	run(func() bool { return s.Loaded })

	// 1. Single-song partial album (TrackCount 0 at open) re-evaluates on SearchReady.
	done := jobOf(s, "920005", domain.JobCompleted)
	if done == nil {
		t.Fatal("demo has no completed download of 920005")
	}
	h := client.SearchHit{
		Type: "album", ID: "920005", Name: "Orchard Lights",
		URL:      "https://music.apple.com/us/album/orchard-lights/920005",
		Resource: &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "920005", State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1},
	}
	a.OpenAlbum(h)
	run(func() bool { return s.Search.Album.Status == store.SearchReady })
	tt := stillTester(a.View, 1280, 800)
	tt.Frame()
	if s.Detail() != nil {
		t.Errorf("auto-bound single-track job stayed open after SearchReady revealed partial album")
	}
	if !tt.HasText("Download the rest") {
		t.Errorf("expected Download the rest after SearchReady on partial album, got %q", tt.Texts())
	}

	// Explicit OpenJob must keep the job view even for a partial record, and
	// clicking "Download again" on a completed single-track run must open the
	// replacement confirmation sheet rather than queuing remaining tracks.
	oneJob := domain.Job{
		ID: "j-one-song", Type: "album", Status: domain.JobCompleted,
		Input:        "https://music.apple.com/us/album/orchard-lights/920005",
		ResourceKind: domain.ResourceAlbum, ResourceID: "920005",
		Title: "Orchard Lights", ArtistName: "Harbor", TotalItems: 1, CompletedItems: 1,
	}
	s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{oneJob}})
	a.OpenJob(oneJob.ID)
	run(func() bool { return s.Search.Album.Status == store.SearchReady })
	s.Search.Album.Hit.Resource = &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "920005", State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1, WantedAll: false}
	a.Sync()
	tt.Frame()
	if s.Detail() == nil || s.Detail().ID != oneJob.ID {
		t.Errorf("OpenJob did not keep explicit job view open")
	}
	if err := tt.Click("Download Orchard Lights again"); err != nil {
		t.Fatalf("missing Download again on completed job view: %v", err)
	}
	if a.asking == nil || !a.asking.open || a.asking.again != store.MarkDone {
		t.Errorf("completed single-track job Download again did not open replacement sheet: %+v", a.asking)
	}
	a.asking = nil

	// A failed whole-album download started from the album page keeps its detail
	// panel and Retry button open even though MarkOf reads MarkPartial.
	a.OpenAlbum(demoAlbum)
	run(func() bool { return s.Search.Album.Status == store.SearchReady })
	wholeJob := domain.Job{
		ID: "j-whole-fail", Type: "album", Status: domain.JobRunning,
		Input: demoAlbum.URL, ResourceKind: domain.ResourceAlbum, ResourceID: demoAlbum.ID,
		Title: demoAlbum.Name, ArtistName: demoAlbum.ArtistName, TotalItems: 9,
	}
	s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{wholeJob}})
	a.Sync()
	tt.Frame()
	if s.Detail() == nil || s.Detail().ID != wholeJob.ID {
		t.Fatalf("album page did not follow started whole-album job: %v", s.Detail())
	}
	wholeJob.Status = domain.JobFailed
	wholeJob.CompletedItems, wholeJob.FailedItems = 1, 8
	s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{wholeJob}})
	s.Search.Album.Hit.Resource = &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: demoAlbum.ID, State: domain.RecordPartial, TracksDone: 1, TracksWanted: 9, WantedAll: true}
	a.Sync()
	tt.Frame()
	if s.Detail() == nil || s.Detail().ID != wholeJob.ID {
		t.Errorf("failed whole-album download lost its detail view: %v", s.Detail())
	}
	if !tt.HasText("Retry") {
		t.Errorf("failed whole-album download lost Retry button: %q", tt.Texts())
	}

	// 2. WithheldCount must not be subtracted twice when total comes from len(Album.Tracks).
	h2 := client.SearchHit{
		Type: "album", ID: "withheld-50", Name: "Withheld Album",
		URL: "https://music.apple.com/us/album/withheld/withheld-50",
		Resource: &domain.ResourceMark{
			Kind: domain.ResourceAlbum, ID: "withheld-50", State: domain.RecordComplete,
			TracksDone: 46, TracksWanted: 46, WithheldCount: 2,
		},
	}
	a.OpenAlbum(h2)
	avail := make([]client.AlbumTrack, 48)
	for i := range avail {
		avail[i] = client.AlbumTrack{ID: fmt.Sprintf("w-%d", i+1), DiscNumber: 1, TrackNumber: i + 1, Name: "Track", DurationMS: 100_000}
	}
	s.Search.Album.Status = store.SearchReady
	s.Search.Album.Album = client.Album{ID: h2.ID, Title: h2.Name, TrackCount: 48, DiscCount: 1, Tracks: avail}
	a.Sync()
	tt.Frame()
	if got := valueUnder(t, tt, "TRACKS"); got != "46 / 48" {
		t.Errorf("TRACKS with 2 withheld of 50 (48 available, 46 done) = %q, want 46 / 48", got)
	}
	if !tt.HasText("Download the rest") {
		t.Errorf("expected Download the rest when 46 of 48 available tracks are done, got %q", tt.Texts())
	}
}

// When opening an album download record that already has job items before
// SearchReady arrives, transitioning from the items tracklist to the ready
// album tracklist must not fade out and fade back in (flicker), and existing
// hero elements (title, artist, quality tag, existing stats) must stay steady
// while only newly resolved fields fade in.
func TestSearchReadyDoesNotFlickerExistingJobTracks(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	cases := []struct {
		name      string
		jobStatus domain.JobStatus
		openByJob bool
		items     []domain.JobItem
		tracks    []client.AlbumTrack
		trackFind string
		newTag    string
	}{
		{
			name:      "completed album record",
			jobStatus: domain.JobCompleted,
			items: []domain.JobItem{{
				ID: "item-1", JobID: "j-kao", Index: 1, Title: "Kao", AdamID: "t-1",
				Status: domain.ItemCompleted, DurationMS: 243_000, Codec: "alac", BitDepth: 24, SampleRate: 96000, FileSize: 102_100_000,
			}},
			tracks: []client.AlbumTrack{
				{ID: "t-1", DiscNumber: 1, TrackNumber: 1, Name: "Kao", DurationMS: 243_000},
			},
			trackFind: "ALAC 24/96 · 102.1 MB",
			newTag:    "E",
		},
		{
			name:      "running album record",
			jobStatus: domain.JobRunning,
			openByJob: true,
			items: []domain.JobItem{
				{
					ID: "item-1", JobID: "j-kao", Index: 1, Title: "Kao", AdamID: "t-1",
					Status: domain.ItemCompleted, DurationMS: 243_000, Codec: "alac", BitDepth: 24, SampleRate: 96000, FileSize: 102_100_000,
				},
				{
					ID: "item-2", JobID: "j-kao", Index: 2, Title: "Kao (Inst.)", AdamID: "t-2",
					Status: domain.ItemQueued, DurationMS: 243_000,
				},
			},
			tracks: []client.AlbumTrack{
				{ID: "t-1", DiscNumber: 1, TrackNumber: 1, Name: "Kao", DurationMS: 243_000},
				{ID: "t-2", DiscNumber: 1, TrackNumber: 2, Name: "Kao (Inst.)", DurationMS: 243_000},
			},
			trackFind: "ALAC 24/96 · 102.1 MB",
			newTag:    "E",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			a.PageMotion = true
			a.Screen = ScreenAlbum
			s := a.Store
			total := len(tc.tracks)
			h := client.SearchHit{
				Type: "album", ID: "1888043178", Name: "Kao", ArtistName: "Ave Mujica",
				URL: "https://music.apple.com/cn/album/kao/1888043178", TrackCount: total,
				Resource: &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "1888043178", State: domain.RecordComplete, TracksDone: 1, TracksWanted: total, WantedAll: true},
			}
			job := domain.Job{
				ID: "j-kao", Type: "album", Status: tc.jobStatus,
				Input: h.URL, ResourceKind: domain.ResourceAlbum, ResourceID: h.ID,
				Title: h.Name, ArtistName: h.ArtistName, TotalItems: total, CompletedItems: 1,
				Storefront: "cn",
			}
			s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{job}})
			s.Job("j-kao").Items = tc.items
			if tc.openByJob {
				a.OpenJob("j-kao")
			} else {
				a.OpenAlbum(h)
			}
			s.Search.Album.Status = store.SearchLoading

			tt := ui.NewTester(a.View, 1280, 800)
			defer tt.Close()
			tt.SetScale(1)
			tt.SetDark(true)
			// Settle the initial opening state while SearchLoading (showing items tracklist).
			tt.Advance(800 * time.Millisecond)
			tt.Frame()

			steady := make(map[string]ui.Rect)
			for _, text := range []string{tc.trackFind, "Kao", "Ave Mujica", "ALAC 24-bit · 96 kHz", "TRACKS", "SIZE"} {
				r, ok := tt.Find(text)
				if !ok || r.W <= 0 || r.H <= 0 {
					t.Fatalf("missing %q before SearchReady: %q", text, tt.Texts())
				}
				steady[text] = r
			}
			// Sample the figure under TRACKS, not track #1 in the list.
			sizeLabel := steady["SIZE"]
			tracksStatRect := ui.Rect{X: steady["TRACKS"].X, Y: sizeLabel.Y + sizeLabel.H + 2, W: 44, H: 26}
			if _, ok := tt.Find(tc.newTag); ok {
				t.Fatalf("%q already present before SearchReady", tc.newTag)
			}
			beforeSnap := captureFrameForPixelCheck(t, tt)

			s.Search.Album.Status = store.SearchReady
			s.Search.Album.Album = client.Album{
				ID: h.ID, Title: h.Name, ArtistName: h.ArtistName, ReleaseDate: "2025-04-23", Genre: "Anime",
				AudioTraits: []string{"lossless"}, ContentRating: "explicit", TrackCount: total, DiscCount: 1,
				Tracks: tc.tracks,
			}
			a.Sync()
			// Sample at 60ms (middle of a swapOut/swapIn fade): existing track row and
			// unchanged hero elements must stay completely steady (0 changed pixels).
			tt.Frame()
			tt.Advance(60 * time.Millisecond)
			tt.Frame()
			for text, r := range steady {
				if got, ok := tt.Find(text); !ok || got != r {
					t.Errorf("%q moved from %v to %v across SearchReady", text, r, got)
				}
			}

			// Verify newly resolved tag still arrives and fades in cleanly.
			newRect, ok := tt.Find(tc.newTag)
			if !ok || newRect.W <= 0 || newRect.H <= 0 {
				t.Fatalf("newly resolved tag %q missing after SearchReady: %q", tc.newTag, tt.Texts())
			}
			midSnap := captureFrameForPixelCheck(t, tt)
			tt.Advance(500 * time.Millisecond)
			tt.Frame()
			if _, ok := tt.Find(tc.newTag); !ok {
				t.Fatalf("newly resolved %q tag disappeared after fade", tc.newTag)
			}
			t.Run("pixels", func(t *testing.T) {
				skipHeadlessPixelProbe(t)
				steady["TRACKS stat"] = tracksStatRect
				for label, r := range steady {
					if d := regionDiffPixels(t, beforeSnap, midSnap, r); d != 0 {
						t.Errorf("existing %s flickered/changed pixels (%d) across SearchReady at 60ms", label, d)
					}
				}
				if regionDiffPixels(t, midSnap, testImage(t, tt), newRect) == 0 {
					t.Errorf("newly resolved %q tag snapped immediately instead of fading in", tc.newTag)
				}
			})
		})
	}
}

func cloneRGBAForTest(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Rect)
	copy(dst.Pix, src.Pix)
	return dst
}

func regionDiffPixels(t testing.TB, a, b *image.RGBA, r ui.Rect) int {
	t.Helper()
	bnds := a.Bounds().Intersect(b.Bounds())
	x0, y0 := max(int(r.X)-2, bnds.Min.X), max(int(r.Y)-2, bnds.Min.Y)
	x1, y1 := min(int(r.X+r.W)+2, bnds.Max.X), min(int(r.Y+r.H)+2, bnds.Max.Y)
	if r.W <= 0 || r.H <= 0 || x0 >= x1 || y0 >= y1 {
		t.Fatalf("no pixels to compare at %v inside %v and %v", r, a.Bounds(), b.Bounds())
	}
	diffs := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			ca, cb := a.RGBAAt(x, y), b.RGBAAt(x, y)
			if ca != cb {
				diffs++
			}
		}
	}
	return diffs
}

// Reopening a complete album whose latest run ("Download the rest") only covers
// a clean subset of tracks must still request persisted file metadata and display
// earlier tracks' ALAC damage warnings in both the header and track rows, while
// distinguishing patched-only repairs from confirmed escape-frame sample loss.
func TestReopenedAlbumAfterFollowUpRunKeepsEarlierTrackALACDamage(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.PageMotion = false
	a.Screen = ScreenAlbum
	s := a.Store

	h := client.SearchHit{
		Type: "album", ID: "alb-followup", Name: "Split Album", ArtistName: "Tester",
		URL: "https://music.apple.com/us/album/split-album/alb-followup", TrackCount: 2,
		Resource: &domain.ResourceMark{
			Kind: domain.ResourceAlbum, ID: "alb-followup", State: domain.RecordComplete,
			TracksDone: 2, TracksWanted: 2, WantedAll: true,
		},
	}
	followUpJob := domain.Job{
		ID: "j-rest", Type: "album", Status: domain.JobCompleted,
		Input: h.URL, ResourceKind: domain.ResourceAlbum, ResourceID: h.ID,
		Title: h.Name, ArtistName: h.ArtistName, TotalItems: 1, CompletedItems: 1,
		Storefront: "us",
	}
	s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{followUpJob}})
	s.Job("j-rest").Items = []domain.JobItem{{
		ID: "item-2", JobID: "j-rest", Index: 2, Title: "Track Two", AdamID: "song-2",
		Status: domain.ItemCompleted, DurationMS: 180_000, Codec: "alac", BitDepth: 24, SampleRate: 48000, FileSize: 30_000_000,
	}}
	a.OpenAlbum(h)
	s.Search.Album.Status = store.SearchReady
	s.Search.Album.Album = client.Album{
		ID: h.ID, Title: h.Name, ArtistName: h.ArtistName, ReleaseDate: "2026-01-01",
		TrackCount: 2, DiscCount: 1,
		Tracks: []client.AlbumTrack{
			{ID: "song-1", DiscNumber: 1, TrackNumber: 1, Name: "Track One", DurationMS: 200_000, State: domain.AudioDone},
			{ID: "song-2", DiscNumber: 1, TrackNumber: 2, Name: "Track Two", DurationMS: 180_000, State: domain.AudioDone},
		},
	}

	if !a.pageNeedsRun(&s.Search.Album, s.Detail()) {
		t.Fatal("pageNeedsRun returned false when a follow-up completed run exists; earlier tracks' persisted ALAC warnings would be skipped")
	}

	// Simulate WatchRun delivering persisted file damage for track 1 (outside j-rest).
	s.Search.Album.Run = store.PageRun{
		Key: "album:alb-followup:2", OK: true,
		ALACDamage: map[string]client.RecordFileDamage{
			"song-1": {
				SampleRate: 48000,
				Damage: &domain.ALACDamage{
					PatchedPackets:      2,
					DamagedEscapeFrames: 2,
					FrameIndices:        []int{1832, 1859},
					SamplesPerFrame:     4096,
				},
			},
		},
	}

	tt := stillTester(a.View, 1280, 800)
	tt.Frame()
	if !tt.HasText("ALAC source damage") {
		t.Errorf("album header missing ALAC source damage badge: %q", tt.Texts())
	}
	if !tt.HasText("Source damaged") {
		t.Errorf("track 1 missing Source damaged state: %q", tt.Texts())
	}
	// Detail note stays in tooltip (no extra row under the track).
	note := formatALACDamageNote(s.Search.Album.Run.ALACDamage["song-1"].Damage, 48000)
	if !strings.Contains(note, "2:36.3") || !strings.Contains(note, "not lossless") {
		t.Errorf("escape-frame tooltip note = %q, want timestamp and not lossless", note)
	}
	untouchedNote := formatALACDamageNote(&domain.ALACDamage{
		PatchedPackets:      0,
		DamagedEscapeFrames: 2,
		FrameIndices:        []int{1832, 1859},
		SamplesPerFrame:     4096,
	}, 48000)
	if !strings.Contains(untouchedNote, "2:36.3") || !strings.Contains(untouchedNote, "kept untouched") || strings.Contains(untouchedNote, "patched") {
		t.Errorf("untouched tooltip note = %q, want untouched wording without patched", untouchedNote)
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "2:36.3") {
			t.Errorf("track row rendered an extra inline note line %q; detail belongs in tooltip only", txt)
		}
	}

	// A follow-up "Lyrics again" or clean "Add quality" run that completes items
	// for song-1 without replacing the damaged ALAC file must keep the persisted
	// warning visible in both the album header and track 1's row.
	for _, tc := range []struct {
		name  string
		jobID string
		item  domain.JobItem
	}{
		{
			name:  "lyrics-only follow-up run",
			jobID: "j-lyrics",
			item: domain.JobItem{
				ID: "item-lyr-1", JobID: "j-lyrics", Index: 1, Title: "Track One", AdamID: "song-1",
				Status: domain.ItemCompleted, DurationMS: 200_000,
			},
		},
		{
			name:  "clean extra-quality follow-up run",
			jobID: "j-atmos",
			item: domain.JobItem{
				ID: "item-atm-1", JobID: "j-atmos", Index: 1, Title: "Track One", AdamID: "song-1",
				Status: domain.ItemCompleted, DurationMS: 200_000, Codec: "atmos", SampleRate: 48000, FileSize: 18_000_000,
			},
		},
	} {
		extraJob := domain.Job{
			ID: tc.jobID, Type: "album", Status: domain.JobCompleted,
			Input: h.URL, ResourceKind: domain.ResourceAlbum, ResourceID: h.ID,
			Title: h.Name, ArtistName: h.ArtistName, TotalItems: 1, CompletedItems: 1,
			Storefront: "us",
		}
		s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{extraJob}})
		s.Job(tc.jobID).Items = []domain.JobItem{tc.item}
		s.OpenDetail(tc.jobID)
		a.Sync()
		tt.Frame()
		if !tt.HasText("ALAC source damage") {
			t.Errorf("%s hid album header ALAC source damage badge: %q", tc.name, tt.Texts())
		}
		if !tt.HasText("Source damaged") {
			t.Errorf("%s hid track 1 Source damaged state: %q", tc.name, tt.Texts())
		}
	}

	// Patched-only (unconfirmed escape-frame damage) must render terminator-repair
	// copy instead of claiming lost audio / not lossless.
	s.Search.Album.Run.ALACDamage["song-1"] = client.RecordFileDamage{
		SampleRate: 48000,
		Damage:     &domain.ALACDamage{PatchedPackets: 2},
	}
	a.Sync()
	tt.Frame()
	if !tt.HasText("ALAC patched") {
		t.Errorf("patched-only album missing ALAC patched badge/state: %q", tt.Texts())
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "Source damaged") || strings.Contains(txt, "not lossless") {
			t.Errorf("patched-only album falsely reported confirmed source loss: %q", txt)
		}
	}
}

func TestAlbumCodecFallbackBadgesAndTooltipOnlyTrackState(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.PageMotion = false
	a.Screen = ScreenAlbum
	s := a.Store

	h := client.SearchHit{
		Type: "album", ID: "alb-fb", Name: "Fallback Album", ArtistName: "Tester",
		URL: "https://music.apple.com/us/album/fallback-album/alb-fb", TrackCount: 2,
		Resource: &domain.ResourceMark{
			Kind: domain.ResourceAlbum, ID: "alb-fb", State: domain.RecordComplete,
			TracksDone: 2, TracksWanted: 2, WantedAll: true,
		},
	}
	a.OpenAlbum(h)
	s.Search.Album.Status = store.SearchReady
	s.Search.Album.Album = client.Album{
		ID: h.ID, Title: h.Name, ArtistName: h.ArtistName, ReleaseDate: "2026-01-01",
		TrackCount: 2, DiscCount: 1,
		Tracks: []client.AlbumTrack{
			{ID: "song-1", DiscNumber: 1, TrackNumber: 1, Name: "Track One", DurationMS: 200_000, State: domain.AudioDone},
			{ID: "song-2", DiscNumber: 1, TrackNumber: 2, Name: "Track Two", DurationMS: 180_000, State: domain.AudioDone},
		},
	}

	// Lossy downgrade to AAC-LC: header shows "Downgraded · AAC-LC", track row
	// shows "Downgraded", and the full reason stays in tooltip only.
	s.Search.Album.Run = store.PageRun{
		Key: "album:alb-fb:2", OK: true,
		CodecFallback: map[string]*domain.CodecFallback{
			"song-1": domain.NewCodecFallback("alac", "aac-lc", "no enhanced hls manifest"),
		},
	}
	tt := stillTester(a.View, 1280, 800)
	tt.Frame()
	if !tt.HasText("Downgraded · AAC-LC") {
		t.Errorf("album header missing Downgraded · AAC-LC badge: %q", tt.Texts())
	}
	if !tt.HasText("Downgraded") {
		t.Errorf("track 1 missing Downgraded state: %q", tt.Texts())
	}
	note := formatCodecFallbackNote(s.Search.Album.Run.CodecFallback["song-1"])
	if !strings.Contains(note, "ALAC") || !strings.Contains(note, "AAC-LC") || !strings.Contains(note, "no enhanced hls manifest") {
		t.Errorf("downgrade tooltip note = %q, want requested, actual, and reason", note)
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "no enhanced hls manifest") {
			t.Errorf("track row rendered inline fallback reason %q; detail belongs in tooltip only", txt)
		}
	}

	// Lateral non-lossy fallback (ec3 -> alac): calm "Fallback · ALAC" badge
	// and "Fallback" state, never "Downgraded".
	s.Search.Album.Run.CodecFallback = map[string]*domain.CodecFallback{
		"song-1": domain.NewCodecFallback("ec3", "alac", "codec ec3 not found in manifest"),
	}
	a.Sync()
	tt.Frame()
	if !tt.HasText("Fallback · ALAC") {
		t.Errorf("lateral fallback header missing Fallback · ALAC badge: %q", tt.Texts())
	}
	if !tt.HasText("Fallback") {
		t.Errorf("lateral fallback track missing Fallback state: %q", tt.Texts())
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "Downgraded") {
			t.Errorf("lateral fallback falsely showed Downgraded: %q", txt)
		}
	}
}

// A two-line CJK album title on a completed job must stay within the cover's
// height budget even on tall CJK fonts (such as Linux Noto Sans CJK), keeping
// the progress finished line aligned with the cover's bottom edge.
func TestHeroTwoLineCJKTitleStaysFlushWithCoverBottom(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	cfg := mode.DefaultSettings()
	cfg.Mode = mode.Standalone
	a, _ := newTestApp(cfg)
	now := time.Now()
	started := now.Add(-5 * time.Second)
	j := &store.Job{
		Job: domain.Job{
			ID:             "job-cjk-hero",
			Type:           "album",
			Storefront:     "jp",
			Status:         domain.JobCompleted,
			Title:          "劇場アニメーション『魔法使いの夜』Original Soundtrack 完全生産限定盤",
			ArtistName:     "深澤秀行",
			TotalItems:     40,
			CompletedItems: 40,
			StartedAt:      &started,
			FinishedAt:     &now,
		},
		Items: []domain.JobItem{
			{
				ID: "it-1", JobID: "job-cjk-hero", Index: 1,
				Title: "魔法使いの夜〜メインテーマ -movie ver.I-", Artist: "深澤秀行",
				Status: domain.ItemCompleted, Codec: "alac", BitDepth: 24, SampleRate: 48000,
				FileSize: 1_100_000_000, DurationMS: 255_000,
			},
		},
	}
	openFixture(a, j)

	for _, tc := range []struct {
		name string
		w, h float32
	}{
		{name: "standard_1280x800", w: 1280, h: 800},
		{name: "compact_900x560", w: 900, h: 560},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := stillTester(a.View, tc.w, tc.h)
			defer tt.Close()
			tt.Frame()

			l := pageHero(a.pageWidth(), a.heroCompact())
			c := a.uiCtx()
			size, wrapped := l.titleSize(c, j.Title, j.ArtistName)
			title, found := tt.Find(wrapped)
			one := c.ShapeText(j.Title, style.Of(displayStyleFor(j.Title, size), style.SingleLine(true)), 0).Height
			if !found || title.W <= 0 || one <= 0 || title.H < one*1.5 || title.H > one*2.5 {
				t.Fatalf("title %q has bounds %v, want two lines (single line %.1f)", wrapped, title, one)
			}
			kickerRect, okK := tt.Find("ALBUM")
			finRect, okF := tt.Find("40 / 40 finished")
			if !okK || !okF {
				t.Fatalf("missing ALBUM or finished count in %q", tt.Texts())
			}
			// Kicker sits at the top of the right column (same Y as cover top);
			// the finished line's bottom should align with the cover bottom.
			coverBottom := kickerRect.Y + l.cover
			finBottom := finRect.Y + finRect.H
			if abs32(finBottom-coverBottom) > 1.5 {
				t.Errorf("40 / 40 finished bottom (%.1f) misaligned with cover bottom (%.1f, cover=%.0f, overflow=%.1f DIP)",
					finBottom, coverBottom, l.cover, finBottom-coverBottom)
			}
		})
	}
}

func TestReleaseDateFormatToggleAndPersistence(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	cfg := mode.DefaultSettings()
	cfg.Mode = mode.Standalone
	a, act := newTestApp(cfg)
	a.set.Draft.RemoteURL = "http://pending.invalid"

	openAlbumWithDate := func(id, releaseDate string) {
		h := client.SearchHit{
			Type: "album", ID: id, Name: "Hitoshizuku", ArtistName: "MyGO!!!!!",
			ReleaseDate: releaseDate, Genre: "Anime",
			URL: "https://music.apple.com/jp/album/hitoshizuku/" + id, TrackCount: 1,
		}
		a.OpenAlbum(h)
		a.Store.Search.Album.Status = store.SearchReady
		a.Store.Search.Album.Album = client.Album{
			ID: id, Title: h.Name, ArtistName: h.ArtistName, ReleaseDate: releaseDate, Genre: "Anime",
			TrackCount: 1, DiscCount: 1,
			Tracks: []client.AlbumTrack{{ID: "t-1", TrackNumber: 1, DiscNumber: 1, Name: "Hitoshizuku", DurationMS: 180_000}},
		}
		a.Sync()
	}

	openAlbumWithDate("alb-full", "2023-05-10")
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	// Default is four-digit year (YYYY); hovering reveals the full dot-separated
	// date directly in the tooltip when expandable.
	if got := valueUnder(t, tt, "RELEASED"); got != "2023" {
		t.Fatalf("default Released value = %q, want 2023", got)
	}
	if node, ok := tt.AccessNamed("2023"); !ok || node.Role != ui.RoleButton {
		t.Fatalf("expected interactive button for 2023, got ok=%v node=%+v", ok, node)
	}
	tt.Hover("2023")
	tt.Advance(700 * time.Millisecond)
	if !tt.HasExactText("2023.05.10") {
		t.Fatalf("collapsed year hover did not show full date tooltip 2023.05.10: %q", tt.Texts())
	}
	yearRect, _ := tt.Find("2023")
	genreBefore, _ := tt.Find("Anime")

	// Clicking expands to YYYY.MM.DD, persists ReleaseDateFull via ApplySettings,
	// switches the hover tooltip to "Show year only", and keeps unrelated draft edits intact.
	if err := tt.Click("2023"); err != nil {
		t.Fatalf("click 2023: %v", err)
	}
	tt.Frame()
	if got := valueUnder(t, tt, "RELEASED"); got != "2023.05.10" {
		t.Fatalf("expanded Released value = %q, want 2023.05.10", got)
	}
	if !a.Settings.ReleaseDateFull || !a.set.Draft.ReleaseDateFull || act.applied == nil || !act.applied.ReleaseDateFull {
		t.Fatalf("full-date preference not persisted: settings=%v draft=%v applied=%+v", a.Settings.ReleaseDateFull, a.set.Draft.ReleaseDateFull, act.applied)
	}
	if a.set.Draft.RemoteURL != "http://pending.invalid" {
		t.Fatalf("toggle clobbered unrelated pending draft: %q", a.set.Draft.RemoteURL)
	}
	if node, ok := tt.AccessNamed("2023.05.10"); !ok || node.Role != ui.RoleButton {
		t.Fatalf("expected interactive button for 2023.05.10 after expand, got ok=%v node=%+v", ok, node)
	}
	// Move pointer off and back onto the expanded date to verify its tooltip shows "Show year only".
	tt.Hover("Anime")
	tt.Hover("2023.05.10")
	tt.Advance(700 * time.Millisecond)
	if !tt.HasExactText("Show year only") {
		t.Fatalf("expanded date hover did not show 'Show year only' tooltip: %q", tt.Texts())
	}
	fullRect, _ := tt.Find("2023.05.10")
	genreAfter, _ := tt.Find("Anime")
	if fullRect.X != yearRect.X || fullRect.Y != yearRect.Y || fullRect.H != yearRect.H {
		t.Errorf("Released geometry shifted on toggle: year=%+v full=%+v", yearRect, fullRect)
	}
	if genreAfter != genreBefore {
		t.Errorf("sibling GENRE shifted on toggle: before=%+v after=%+v", genreBefore, genreAfter)
	}

	// Opening another album remembers the expanded full-date preference.
	openAlbumWithDate("alb-next", "2025-11-04")
	tt.Frame()
	if got := valueUnder(t, tt, "RELEASED"); got != "2025.11.04" {
		t.Fatalf("next album did not remember full-date preference: got %q, want 2025.11.04", got)
	}

	// Narrow window with sidebar open degrades cleanly to YYYY without ellipsis and disables toggling.
	tt.Resize(820, 560)
	if !a.SidebarShown() {
		a.ToggleSidebar()
	}
	tt.Frame()
	if got := valueUnder(t, tt, "RELEASED"); got != "2025" {
		t.Fatalf("narrow Released fallback = %q, want 2025", got)
	}
	if node, ok := tt.AccessNamed("2025"); ok && node.Role == ui.RoleButton {
		t.Errorf("narrow fallback should not be an interactive button: %+v", node)
	}

	// Restoring standard width brings back YYYY.MM.DD and toggle interactivity.
	tt.Resize(1280, 800)
	tt.Frame()
	if got := valueUnder(t, tt, "RELEASED"); got != "2025.11.04" {
		t.Fatalf("widened Released value = %q, want 2025.11.04", got)
	}

	// Clicking again collapses back to YYYY and persists false.
	if err := tt.Click("2025.11.04"); err != nil {
		t.Fatalf("click 2025.11.04: %v", err)
	}
	tt.Frame()
	if got := valueUnder(t, tt, "RELEASED"); got != "2025" {
		t.Fatalf("collapsed Released value = %q, want 2025", got)
	}
	if a.Settings.ReleaseDateFull || a.set.Draft.ReleaseDateFull || act.applied.ReleaseDateFull {
		t.Fatalf("year-only preference not persisted: settings=%v draft=%v applied=%+v", a.Settings.ReleaseDateFull, a.set.Draft.ReleaseDateFull, act.applied)
	}

	// Edge formats (with ReleaseDateFull=true so full forms are shown): timestamped ISO date, year-month, year-only (non-interactive), and empty.
	a.Settings.ReleaseDateFull = true
	a.Sync()
	for _, tc := range []struct {
		id, raw, want string
		canToggle     bool
	}{
		{"alb-ts", "2023-05-10T00:00:00Z", "2023.05.10", true},
		{"alb-ym", "2024-08", "2024.08", true},
		{"alb-y", "2023", "2023", false},
		{"alb-empty", "", "—", false},
	} {
		openAlbumWithDate(tc.id, tc.raw)
		tt.Frame()
		if got := valueUnder(t, tt, "RELEASED"); got != tc.want {
			t.Errorf("raw=%q -> Released=%q, want %q", tc.raw, got, tc.want)
		}
		node, ok := tt.AccessNamed(tc.want)
		isBtn := ok && node.Role == ui.RoleButton
		if isBtn != tc.canToggle {
			t.Errorf("raw=%q toggleable=%v (node=%+v), want %v", tc.raw, isBtn, node, tc.canToggle)
		}
	}
}

func TestReleaseDateToggleMotionSteadyGeometry(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	cfg := mode.DefaultSettings()
	cfg.Mode = mode.Standalone
	a, _ := newTestApp(cfg)
	a.PageMotion = true

	h := client.SearchHit{
		Type: "album", ID: "alb-motion", Name: "Hitoshizuku", ArtistName: "MyGO!!!!!",
		ReleaseDate: "2023-05-10", Genre: "Anime",
		URL: "https://music.apple.com/jp/album/hitoshizuku/alb-motion", TrackCount: 1,
	}
	a.OpenAlbum(h)
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Album = client.Album{
		ID: h.ID, Title: h.Name, ArtistName: h.ArtistName, ReleaseDate: "2023-05-10", Genre: "Anime",
		TrackCount: 1, DiscCount: 1,
		Tracks: []client.AlbumTrack{{ID: "t-1", TrackNumber: 1, DiscNumber: 1, Name: "Hitoshizuku", DurationMS: 180_000}},
	}
	a.Sync()

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()
	tt.Advance(600 * time.Millisecond)

	relLabel0, ok1 := tt.Find("RELEASED")
	genre0, ok2 := tt.Find("Anime")
	yearRect, ok3 := tt.Find("2023")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("missing RELEASED, Anime, or default 2023: %q", tt.Texts())
	}

	// Keep the hover fixed. Geometry and the actual toggle must be
	// exercised even on hosts that cannot compare the rendered pixels.
	clickPt := yearRect.Center()
	tt.Hover("2023")
	tt.Advance(200 * time.Millisecond)
	deviceRect := func(r ui.Rect) image.Rectangle {
		return image.Rect(int(r.X*2), int(r.Y*2), int((r.X+r.W)*2), int((r.Y+r.H)*2))
	}
	year := deviceRect(yearRect)
	// Keep just the date row while its suffix is appearing/disappearing.
	row := image.Rect(year.Min.X, year.Min.Y, 1280*2, year.Max.Y)
	start := captureForPixelCheck(t, tt, row)
	toggle := func(want string) []*image.RGBA {
		t.Helper()
		tt.ClickAt(clickPt)
		frames := make([]*image.RGBA, 20)
		for i := range frames {
			tt.Frame()
			for text, before := range map[string]ui.Rect{"RELEASED": relLabel0, "Anime": genre0, "2023": yearRect} {
				if got, ok := tt.Find(text); !ok || got != before {
					t.Fatalf("frame %d (to %s): %s moved or disappeared: got %+v, want %+v", i+1, want, text, got, before)
				}
			}
			frames[i] = captureForPixelCheck(t, tt, row)
		}
		if got := valueUnder(t, tt, "RELEASED"); got != want {
			t.Fatalf("settled release date = %q, want %q", got, want)
		}
		return frames
	}
	if got := valueUnder(t, tt, "RELEASED"); got != "2023" {
		t.Fatalf("initial release date = %q, want 2023", got)
	}
	opening := toggle("2023.05.10")
	suffixRect, ok := tt.Find(".05.10")
	suffix := deviceRect(suffixRect)
	if !ok || yearRect.Y != suffixRect.Y || yearRect.H != suffixRect.H || suffix.Empty() || !suffix.In(row) {
		t.Fatalf("missing or misaligned suffix: year=%+v suffix=%+v", yearRect, suffixRect)
	}
	closing := toggle("2023")
	t.Run("pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		equal := func(a, b *image.RGBA, r image.Rectangle) bool {
			return countRegionDiff(a, b, r.Min.X, r.Max.X, r.Min.Y, r.Max.Y) == 0
		}
		checkFade := func(direction string, before *image.RGBA, frames []*image.RGBA, mid int) *image.RGBA {
			t.Helper()
			for i, img := range frames {
				if !equal(before, img, year) {
					t.Fatalf("fade %s frame %d: shared year pixels changed", direction, i+1)
				}
			}
			end := frames[len(frames)-1]
			if equal(before, frames[mid-1], suffix) || equal(frames[mid-1], end, suffix) {
				t.Errorf("suffix did not fade %s progressively", direction)
			}
			return end
		}
		full := checkFade("in", start, opening, 4)
		if equal(start, full, suffix) {
			t.Error("expanded suffix is invisible")
		}
		end := checkFade("out", full, closing, 2)
		if !equal(start, end, suffix) {
			t.Error("suffix did not settle back to empty")
		}
	})
}
