package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/themes"
)

func TestMixedVideoQueueKeepsDragPitchAndFileColumn(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenQueue
	a.Store.ApplySnapshot(client.DownloadList{})
	now := time.Now()
	rows := []store.Record{
		{Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "album"}, Name: "Audio release", By: "Artist", ActivityAt: now,
			Rollup: domain.Rollup{State: domain.RecordComplete, TracksDone: 9, TracksWanted: 9}},
		{Ref: domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: "video"}, Name: "Music film", By: "Artist", ActivityAt: now.Add(-time.Minute),
			Rollup:     domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1},
			DurationMS: 198000, VideoFile: &domain.VideoFileSpec{QualityLabel: "720p", Codec: "h264", FileSize: 10000000}},
	}
	a.Store.SeedQueue(rows)
	tt := stillTester(a.View, 1280, 900)
	album := videoBounds(t, tt, rows[0].Name)
	video := videoBounds(t, tt, rows[1].Name)
	if video.X != album.X || video.Y-album.Y != queueRow || video.H != album.H {
		t.Fatalf("mixed rows broke drag geometry: album=%+v video=%+v", album, video)
	}
	text := strings.Join(tt.Texts(), "|")
	if !strings.Contains(text, "MV · 3:18") || !strings.Contains(text, "720p · H.264") || strings.Contains(text, "1/1") {
		t.Fatalf("queue did not use the saved file: %s", text)
	}
}

func TestVideoDetailKeepsPosterAndActivityWhenRunChanges(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Settings.HideSidebar = true
	ref := domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: "mv"}
	now := time.Now()
	j := openFixture(a, &store.Job{
		Job: domain.Job{ID: "run", Type: "music-video", ResourceKind: ref.Kind, ResourceID: ref.ID,
			Title: "Video", ArtistName: "Artist", Status: domain.JobRunning, TotalItems: 1},
		Items: []domain.JobItem{{ID: "item", Kind: "music-video", Title: "Redundant item",
			Status: domain.ItemDownloading, DurationMS: 198000, Codec: "h264",
			Progress: domain.ItemProgress{Resolved: true, Download: 0.3}}},
		Activity: []store.Activity{
			{At: now, Text: "Started run"},
			{At: now.Add(-time.Second), Text: "Resolved link"},
			{At: now.Add(-2 * time.Second), Text: "Added to queue"},
		},
	})
	tt := stillTester(a.View, 1048, 800)
	defer tt.Close()

	poster := videoBounds(t, tt, locales.AlbumArtworkLabel())
	if poster.X != 0 || poster.Y != 0 || poster.W < 1000 || poster.H < 250 {
		t.Fatalf("standalone video theater = %+v, want full-bleed from (0,0)", poster)
	}
	check := func(want ...string) {
		t.Helper()
		a.Sync()
		tt.Frame()
		if got := videoBounds(t, tt, locales.AlbumArtworkLabel()); math.Abs(float64(got.X-poster.X)) > 0.5 ||
			math.Abs(float64(got.Y-poster.Y)) > 0.5 ||
			math.Abs(float64(got.W-poster.W)) > 0.5 ||
			math.Abs(float64(got.H-poster.H)) > 0.5 {
			t.Fatalf("status change moved theater poster: got=%+v want=%+v", got, poster)
		}
		if _, ok := tt.Find("Started run"); !ok {
			t.Fatal("activity entry missing after status change")
		}
		text := strings.Join(tt.Texts(), "|")
		if strings.Contains(text, "Redundant item") || !strings.Contains(text, "3:18") {
			t.Fatalf("unexpected single-file header: %s", text)
		}
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Fatalf("missing %q in single-file state: %s", w, text)
			}
		}
	}

	// Running state shows 5-stage mastering pipeline and active download stage.
	check(locales.QueueStatusDownloading(), locales.VideoStageResolve(), locales.VideoStageDownload(), locales.VideoStageDecrypt(), locales.VideoStagePackage(), locales.VideoStageSave())
	// Compact log defaults to 2 visible entries and expands/collapses on click.
	if _, ok := tt.Find("Added to queue"); ok {
		t.Fatal("expected 3rd activity entry collapsed by default")
	}
	if err := tt.Click(locales.VideoLogShowAll(3)); err != nil {
		t.Fatalf("expand activity log: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Added to queue"); !ok {
		t.Fatal("expected all activity entries visible after expand")
	}
	if err := tt.Click(locales.VideoLogCollapse()); err != nil {
		t.Fatalf("collapse activity log: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Added to queue"); ok {
		t.Fatal("expected 3rd activity entry hidden after collapse")
	}

	j.Items[0].Status = domain.ItemDecrypting
	check(locales.QueueStatusDecrypting())

	j.Status, j.Items[0].Status, j.Items[0].Error = domain.JobFailed, domain.ItemFailed, "write failed"
	a.Store.SeedQueue([]store.Record{{Ref: ref, VideoFile: &domain.VideoFileSpec{QualityLabel: "1080p"}}})
	check("write failed", "Added to queue") // auto-expanded on failure
	if _, ok := tt.Find("1080p"); ok {
		t.Fatal("failed attempt borrowed the saved copy's quality")
	}
	videoBounds(t, tt, locales.ActionRetry())

	a.Store.SeedQueue(nil)
	j.Status, j.Items[0].Status, j.Items[0].Error = domain.JobCompleted, domain.ItemCompleted, ""
	j.Items[0].OutputPath = "/videos/Video.m4v"
	check("Video.m4v", "/videos")
	if _, ok := tt.Find(locales.VideoQuality()); ok {
		t.Fatal("invented a resolution before the file summary arrived")
	}
	a.Store.SeedQueue([]store.Record{{Ref: ref, VideoFile: &domain.VideoFileSpec{LastJobID: j.ID, QualityLabel: "720p", Codec: "h264", FileSize: 10000000}}})
	check("720p", "H.264")
	a.Store.SeedQueue([]store.Record{{Ref: ref, VideoFile: &domain.VideoFileSpec{LastJobID: "different", QualityLabel: "1080p"}}})
	check("Video.m4v", "/videos")
	if _, ok := tt.Find("1080p"); ok {
		t.Fatal("historic run borrowed a later copy's quality")
	}
	if _, ok := tt.Find(locales.ActionRetry()); ok {
		t.Fatal("retry still mounted after completion")
	}
}

func TestVideoInCollectionKeepsTrackTableAndSquareCover(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Settings.HideSidebar = true
	j := detailFixture(time.Now())
	j.Items[0].Kind = "music-video"
	j.Items[0].ArtworkURL = j.ArtworkURL
	openFixture(a, j)
	tt := stillTester(a.View, 1048, 800)
	art := videoBounds(t, tt, locales.AlbumArtworkLabel())
	if art.W != art.H {
		t.Fatalf("MV child changed the collection cover: %+v", art)
	}
	first, second := videoBounds(t, tt, j.Items[0].Title), videoBounds(t, tt, j.Items[1].Title)
	if first.Y >= second.Y {
		t.Fatalf("lost track order: %+v, %+v", first, second)
	}
}

// TestVideoDetailOpensAndClosesWithPageMotion guards against a PageMotion=true
// flight deadlock where standalone music-video detail pages omitted a flight
// destination registration, leaving f.ready=false forever, the detail layer
// invisible, and flightGuard blocking all clicks on the Queue screen.
func TestVideoDetailOpensAndClosesWithPageMotion(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Settings.HideSidebar = true
	a.PageMotion = true
	a.Screen = ScreenQueue

	now := time.Now()
	mvJob := &store.Job{
		Job: domain.Job{
			ID:           "mv-job-1",
			Type:         "music-video",
			ResourceKind: domain.ResourceMusicVideo,
			ResourceID:   "1440933869",
			Title:        "Delicate",
			ArtistName:   "Taylor Swift",
			Status:       domain.JobCompleted,
			TotalItems:   1,
			CreatedAt:    now,
			UpdatedAt:    now,
		},
		Items: []domain.JobItem{{
			ID:         "mv-item-1",
			Kind:       "music-video",
			Title:      "Delicate",
			Status:     domain.ItemCompleted,
			DurationMS: 234000,
			Codec:      "hevc",
			OutputPath: "/videos/Delicate.mp4",
		}},
		Activity: []store.Activity{
			{At: now, Text: "Completed download"},
			{At: now.Add(-time.Second), Text: "Saved subtitles"},
			{At: now.Add(-2 * time.Second), Text: "Added to queue"},
		},
	}
	a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{mvJob.Job}})
	if got := a.Store.Job(mvJob.ID); got != nil {
		got.Items = mvJob.Items
		got.Activity = mvJob.Activity
	}
	a.Store.SeedQueue([]store.Record{{
		Ref:        domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: "1440933869"},
		Name:       "Delicate",
		By:         "Taylor Swift",
		ActivityAt: now,
		Rollup:     domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1},
		DurationMS: 234000,
		VideoFile:  &domain.VideoFileSpec{LastJobID: mvJob.ID, QualityLabel: "1080p", Codec: "hevc", FileSize: 280_000_000},
	}})

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	settleFlight := func(action string) {
		t.Helper()
		tt.Advance(80 * time.Millisecond)
		if !a.fly.moving || a.fly.q <= 0 || a.fly.q >= 1 {
			t.Fatalf("%s did not animate: moving=%v q=%.3f", action, a.fly.moving, a.fly.q)
		}
		tt.Advance(720 * time.Millisecond)
		tt.Frame()
	}
	// Click the MV directly from the Queue screen (real user path).
	if err := tt.Click("Delicate"); err != nil {
		t.Fatalf("click MV on queue: %v", err)
	}
	tt.Frame()
	settleFlight("open")

	if a.Screen != ScreenAlbum {
		t.Fatalf("expected ScreenAlbum after clicking MV, got %v", a.Screen)
	}
	if !a.fly.ready || a.fly.moving || a.fly.q < 0.99 {
		t.Fatalf("standalone MV flight did not settle: ready=%v moving=%v q=%.3f", a.fly.ready, a.fly.moving, a.fly.q)
	}
	poster := videoBounds(t, tt, locales.AlbumArtworkLabel())
	if poster.X != 0 || poster.Y != 0 || poster.W < 1200 {
		t.Fatalf("standalone video theater = %+v, want full-bleed from (0,0)", poster)
	}

	// Verify controls inside the detail page are interactive (not blocked by flightGuard).
	if err := tt.Click(locales.VideoLogShowAll(3)); err != nil {
		t.Fatalf("detail page not interactive after open: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Added to queue"); !ok {
		t.Fatal("expected expanded activity entry after click")
	}

	// Navigate Back via titlebar button and verify clean settle back to Queue.
	if err := tt.Click(locales.NavQueue()); err != nil {
		t.Fatalf("click Back to Queue: %v", err)
	}
	tt.Frame()
	settleFlight("back")

	if a.Screen != ScreenQueue {
		t.Fatalf("expected ScreenQueue after Back, got %v", a.Screen)
	}
	if a.fly.moving || a.fly.q > 0.01 || a.fly.ready {
		t.Fatalf("standalone MV close flight did not settle: ready=%v moving=%v q=%.3f", a.fly.ready, a.fly.moving, a.fly.q)
	}

	// Re-open the MV a second time to confirm flight state resets cleanly.
	if err := tt.Click("Delicate"); err != nil {
		t.Fatalf("re-click MV on queue: %v", err)
	}
	tt.Frame()
	settleFlight("reopen")
	if a.Screen != ScreenAlbum || !a.fly.ready || a.fly.moving {
		t.Fatalf("re-open MV flight failed: screen=%v ready=%v moving=%v q=%.3f", a.Screen, a.fly.ready, a.fly.moving, a.fly.q)
	}
}

// TestVideoDetailDossierFillsViewportAndActivityStacksVertically verifies that:
//  1. On wallpaper themes (album-glass), video-dossier stretches all the way to
//     the bottom edge of the viewport so no horizontal cutoff seam exposes raw
//     wallpaper beneath the activity log.
//  2. Activity log entries stack vertically as a chronological list rather than
//     splitting horizontally across two wide columns.
//  3. The sidebar mini-video box displays the MV poster artwork when paused /
//     restored with no active video player surface yet.
func TestVideoDetailDossierFillsViewportAndActivityStacksVertically(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	a.SyncStore()

	// Supply a distinctive solid-green poster so pixel verification confirms the
	// sidebar mini-video renders artwork rather than a dead gray box.
	var pngBuf bytes.Buffer
	im := image.NewRGBA(image.Rect(0, 0, 64, 36))
	for y := range 36 {
		for x := range 64 {
			im.SetRGBA(x, y, color.RGBA{R: 40, G: 210, B: 80, A: 255})
		}
	}
	if err := png.Encode(&pngBuf, im); err != nil {
		t.Fatal(err)
	}
	art := testkit.NewThread(t)
	a.Art = artwork.NewWith(art.Post, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"image/png"}},
			Body:       io.NopCloser(bytes.NewReader(pngBuf.Bytes())),
		}, nil
	}))
	ref := domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: "1896549228"}
	now := time.Now()
	artURL := "https://example.test/mv-poster/{w}x{h}bb.png"
	openFixture(a, &store.Job{
		Job: domain.Job{
			ID: "mv-run", Type: "music-video", ResourceKind: ref.Kind, ResourceID: ref.ID,
			Title: "I Knew It, I Knew You", ArtistName: "Taylor Swift", ArtworkURL: artURL,
			Status: domain.JobCompleted, TotalItems: 1,
		},
		Items: []domain.JobItem{{
			ID: "mv-item", Kind: "music-video", Title: "I Knew It, I Knew You",
			Status: domain.ItemCompleted, DurationMS: 196000, Codec: "h264",
			OutputPath: "/videos/I Knew It, I Knew You.mp4",
		}},
		Activity: []store.Activity{
			{At: now, Text: "Completed"},
			{At: now.Add(-time.Second), Text: "Music video saved · 163.9 MB"},
			{At: now.Add(-2 * time.Second), Text: "Added to queue"},
		},
	})
	a.Store.SeedQueue([]store.Record{{
		Ref:       ref,
		VideoFile: &domain.VideoFileSpec{LastJobID: "mv-run", QualityLabel: "1080p", Codec: "h264", FileSize: 163_900_000},
	}})

	// Seed a restored paused MV in the sidebar mini-player (no active VideoPlayer).
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	a.Player.CurrentSignal.Set(listening.Track{
		ID:      ref.ID,
		Title:   "I Knew It, I Knew You",
		Artist:  "Taylor Swift",
		Cover:   artURL,
		IsVideo: true,
	})

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	art.Until(func() bool { return a.Art.Peek(artURL, 640) != nil })
	tt.Frame()
	first := videoBounds(t, tt, "Completed")
	second := videoBounds(t, tt, "Music video saved · 163.9 MB")
	// Activity log entries must stack vertically at the same X coordinate.
	if math.Abs(float64(first.X-second.X)) > 1 {
		t.Fatalf("activity entries not vertically aligned: first=%+v second=%+v", first, second)
	}
	if second.Y <= first.Y {
		t.Fatalf("second activity entry not below first: first=%+v second=%+v", first, second)
	}

	// Sidebar mini-video renders the green poster artwork instead of a gray box.
	if !a.Player.VideoOrigin.Valid() {
		t.Fatal("player-mini-video origin not mounted")
	}
	mb := a.Player.VideoOrigin.Bounds()
	if mb.W <= 0 || mb.H <= 0 {
		t.Fatalf("empty mini-video frame: %v", mb)
	}
	t.Run("dossier-and-poster-pixels", func(t *testing.T) {
		img := testImage(t, tt)
		// The dossier must reach the bottom without a raw wallpaper seam.
		midDossierPx := img.RGBAAt(int(first.X+20), int(second.Y+40))
		bottomPx := img.RGBAAt(int(first.X+20), 790)
		if math.Abs(float64(midDossierPx.R)-float64(bottomPx.R)) > 18 ||
			math.Abs(float64(midDossierPx.G)-float64(bottomPx.G)) > 18 ||
			math.Abs(float64(midDossierPx.B)-float64(bottomPx.B)) > 18 {
			t.Fatalf("video-dossier background stopped before viewport bottom (seam detected): mid=%v bottom=%v", midDossierPx, bottomPx)
		}

		px := img.RGBAAt(int(mb.X+mb.W/2), int(mb.Y+mb.H/2))
		if int(px.G)-int(px.R) <= 40 || int(px.G)-int(px.B) <= 40 {
			t.Fatalf("sidebar mini-video did not render poster artwork when paused: center pixel=%v", px)
		}
	})
}

func TestClickingZeroRunMusicVideoRecordInQueueOpensDetail(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/downloads": func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(client.DownloadList{Downloads: []domain.Job{}})
		},
		"GET /api/v1/library/music-videos/mv-zero": func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(client.MusicVideoDetail{
				MusicVideoRecord: client.MusicVideoRecord{
					MusicVideo: domain.MusicVideo{
						ID:               "mv-zero",
						Name:             "Zero Run Clip",
						ArtistName:       "North",
						DurationMS:       205000,
						PinnedStorefront: "jp",
						Rollup:           domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1},
						File:             &domain.VideoFileSpec{Codec: "hevc", QualityLabel: "1080p", FileSize: 64000000},
					},
				},
				Tracks: []client.MusicVideoTrack{{
					SongID: "mv-zero", Kind: "music-video", Name: "Zero Run Clip", DurationMS: 205000,
					Files: []client.MusicVideoFileSlot{{
						Slot: domain.SlotMain, AudioState: domain.AudioDone,
						Codec: "hevc", QualityLabel: "1080p", FileSize: 64000000,
						Path: "/downloads/North/Zero Run Clip.m4v",
					}},
				}},
			})
		},
	})
	a.Screen = ScreenQueue
	a.Settings.HideSidebar = true
	tt := stillTester(a.View, 1280, 900)
	run(func() bool { return a.Store.Loaded })
	a.Store.SeedQueue([]store.Record{{
		Ref:        domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: "mv-zero"},
		Name:       "Zero Run Clip",
		By:         "North",
		Storefront: "jp",
		DurationMS: 205000,
		Rollup:     domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1},
		VideoFile:  &domain.VideoFileSpec{Codec: "hevc", QualityLabel: "1080p", FileSize: 64000000},
		ActivityAt: time.Now(),
	}})
	a.Sync()
	tt.Frame()

	if err := tt.Click("Zero Run Clip"); err != nil {
		t.Fatalf("click MV row: %v", err)
	}
	run(func() bool { return a.Screen == ScreenAlbum && a.Store.Detail() != nil })
	a.Sync()
	tt.Frame()

	text := strings.Join(tt.Texts(), "|")
	if !strings.Contains(text, "Zero Run Clip.m4v") || !strings.Contains(text, "/downloads/North") || !strings.Contains(text, "1080p") || !strings.Contains(text, "HEVC") {
		t.Fatalf("zero-run MV detail missing saved file info: %s", text)
	}
	if _, ok := tt.Find(locales.ActionCopyPath()); !ok {
		t.Fatalf("zero-run MV detail missing Copy path action: %s", text)
	}
}

func TestSplitDisplayPathCrossPlatform(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in       string
		wantDir  string
		wantBase string
	}{
		{"/videos/Video.m4v", "/videos", "Video.m4v"},
		{"/downloads/North/Zero Run Clip.m4v", "/downloads/North", "Zero Run Clip.m4v"},
		{"/Video.m4v", "/", "Video.m4v"},
		{`C:\videos\Video.m4v`, `C:\videos`, "Video.m4v"},
		{`C:\Video.m4v`, `C:\`, "Video.m4v"},
		{`\\nas\music\Video.m4v`, `\\nas\music`, "Video.m4v"},
		{"Video.m4v", ".", "Video.m4v"},
		{"", "", ""},
	}
	for _, tc := range cases {
		dir, base := splitDisplayPath(tc.in)
		if dir != tc.wantDir || base != tc.wantBase {
			t.Errorf("splitDisplayPath(%q) = (%q, %q), want (%q, %q)", tc.in, dir, base, tc.wantDir, tc.wantBase)
		}
	}
}

func TestVideoFiguresStayPutWhenFileSizeArrives(t *testing.T) {
	t.Parallel()
	for _, layout := range figureLayouts {
		t.Run(fmt.Sprintf("%s/%gx", layout.locale, layout.scale), func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			a, _ := newTestApp(remoteSettings())
			a.PageMotion = true
			ref := domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: "mv"}
			openFixture(a, &store.Job{
				Job: domain.Job{ID: "run", Type: "music-video", ResourceKind: ref.Kind, ResourceID: ref.ID,
					Title: "Video", Status: domain.JobCompleted, TotalItems: 1},
				Items: []domain.JobItem{{ID: "item", Kind: "music-video", Status: domain.ItemCompleted,
					Codec: "h264", OutputPath: "/videos/sample.mp4"}},
			})
			seed := func(size int64) {
				a.Store.SeedQueue([]store.Record{{Ref: ref, VideoFile: &domain.VideoFileSpec{
					LastJobID: "run", QualityLabel: "1080p", Codec: "h264", FileSize: size,
				}}})
				a.Sync()
			}
			seed(0)
			tt := ui.NewTester(a.View, 1280, 800)
			defer tt.Close()
			tt.SetScale(layout.scale)
			tt.SetLocale(layout.locale)
			defer tt.SetLocale("")
			tt.Advance(time.Second)
			before := videoBounds(t, tt, "1080p")
			codec := videoBounds(t, tt, "H.264")
			if _, ok := tt.Find("MB"); ok {
				t.Fatal("file size already visible before metadata arrived")
			}
			seed(163900000)
			for range 20 {
				tt.Frame()
				if after := videoBounds(t, tt, "1080p"); after != before {
					t.Fatalf("file size moved quality from %+v to %+v", before, after)
				}
				if after := videoBounds(t, tt, "H.264"); after != codec {
					t.Fatalf("file size moved codec from %+v to %+v", codec, after)
				}
			}
			if _, ok := tt.Find("MB"); !ok {
				t.Fatal("file size did not appear", tt.Texts())
			}
		})
	}
}
