package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func assertWithinWindow(t *testing.T, r ui.Rect, label string, winW, winH float32) {
	t.Helper()
	if r.W <= 0 || r.H <= 0 {
		t.Errorf("%q collapsed to empty rect %+v", label, r)
		return
	}
	if r.X < -0.5 || r.Y < -0.5 || r.X+r.W > winW+0.5 || r.Y+r.H > winH+0.5 {
		t.Errorf("%q rect %+v overflows %.0fx%.0f window", label, r, winW, winH)
	}
}

func assertNoHorizontalOverlap(t *testing.T, a, b ui.Rect, labelA, labelB string) {
	t.Helper()
	// Only enforce horizontal separation when vertical bands overlap.
	if a.Y+a.H <= b.Y+0.5 || b.Y+b.H <= a.Y+0.5 {
		return
	}
	if a.X+a.W > b.X+1 {
		t.Errorf("%q (right=%.1f) overlaps %q (left=%.1f) on the same row", labelA, a.X+a.W, labelB, b.X)
	}
}

// TestCJKAndBrightCoverLayoutInvariants exercises production backdrop rendering
// (FlatBackdrop=false) with a long multi-CV CJK artist credit and a pure-white
// cover across Latin and CJK locales at both standard and narrow viewports.
// Catches layout overflow, sibling overlap, and CJK tag font-metric truncation.
func TestCJKAndBrightCoverLayoutInvariants(t *testing.T) {
	// Not t.Parallel(): setTestLocale mutates process-wide locale state via t.Setenv.

	const (
		cjkTitle  = "星街すいせい・常闇トワ 1st Live Album (Complete Edition)"
		cjkArtist = "星街すいせい、常闇トワ、湊あくあ、宝鐘マリン、白上フブキ、兎田ぺこら、不知火フレア、尾丸ポルカ"
	)

	for _, tc := range []struct {
		locale string
		winW   float32
		winH   float32
	}{
		{locale: "en", winW: 1280, winH: 800},
		{locale: "zh-Hans", winW: 1280, winH: 800},
		{locale: "ja", winW: 960, winH: 720},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			setTestLocale(t, tc.locale)

			var wantTagW float32
			measureTT := stillTester(func() {
				wantTagW = uikit.TagTextWidth("ALAC 24/96")
			}, 400, 80)
			measureTT.SetLocale(tc.locale)
			measureTT.Frame()

			a, _ := newTestApp(remoteSettings())
			a.FlatBackdrop = false
			a.PageMotion = true
			a.Theme = "light"
			a.Screen = ScreenQueue

			job := domain.Job{
				ID:                "j-cjk-bright",
				Type:              "album",
				Status:            domain.JobCompleted,
				Title:             cjkTitle,
				ArtistName:        cjkArtist,
				ArtworkBgColor:    "ffffff",
				ArtworkTextColor1: "121214",
				ArtworkTextColor2: "3a3a3c",
				ArtworkTextColor3: "636366",
				ArtworkTextColor4: "8e8e93",
				TotalItems:        12,
				CompletedItems:    12,
			}
			a.Store.ApplySnapshot(client.DownloadList{
				StatusCounts: domain.JobStatusCounts{Completed: 1, Total: 1},
				Downloads:    []domain.Job{job},
			})
			a.Store.Job(job.ID).Items = []domain.JobItem{
				{ID: "i1", Index: 1, Status: domain.ItemCompleted, Codec: "alac", BitDepth: 24, SampleRate: 96000},
			}

			// 1. Queue Hero with bright cover + long CJK artist.
			tt := ui.NewTester(a.View, tc.winW, tc.winH)
			t.Cleanup(func() { tt.SetLocale("") })
			tt.SetLocale(tc.locale)
			tt.Frame()
			tt.Advance(40 * 1e6)
			tt.Frame()

			artistR, okArtist := tt.Find(cjkArtist)
			tagR, okTag := tt.Find("ALAC 24/96")
			if !okArtist || !okTag {
				t.Fatalf("queue hero missing elements: artist=%v tag=%v in %q", okArtist, okTag, tt.Texts())
			}
			assertWithinWindow(t, artistR, "queue hero artist", tc.winW, tc.winH)
			assertWithinWindow(t, tagR, "queue hero quality tag", tc.winW, tc.winH)
			if tagR.W < wantTagW-1.5 {
				t.Errorf("locale %s: quality tag width %.1f < shaped width %.1f (possible CJK font mismatch)", tc.locale, tagR.W, wantTagW)
			}
			assertNoHorizontalOverlap(t, artistR, tagR, "queue hero artist", "queue hero quality tag")

			// 2. Album Page opened from that job: artist must stay clamped within window bounds.
			a.OpenJob(job.ID)
			a.Store.Search.Album.Status = store.SearchReady
			a.Store.Search.Album.Album = client.Album{
				ID:                "1999888777",
				Storefront:        "jp",
				Title:             cjkTitle,
				ArtistName:        cjkArtist,
				ArtistID:          "1700000099",
				ArtworkBgColor:    "ffffff",
				ArtworkTextColor1: "121214",
				ArtworkTextColor2: "3a3a3c",
				AudioTraits:       []string{"lossless", "hi-res-lossless"},
				TrackCount:        2,
				DiscCount:         1,
				Tracks: []client.AlbumTrack{
					{ID: "t1", DiscNumber: 1, TrackNumber: 1, Name: "一曲目 — Long Track Title", DurationMS: 241_000},
					{ID: "t2", DiscNumber: 1, TrackNumber: 2, Name: "二曲目 — Second Track", DurationMS: 198_000},
				},
			}
			tt.Frame()
			tt.Advance(500 * 1e6)
			tt.Frame()

			pageArtistR, okPageArtist := tt.Find(cjkArtist)
			if !okPageArtist {
				t.Fatalf("album page missing artist in %q", tt.Texts())
			}
			assertWithinWindow(t, pageArtistR, "album page artist", tc.winW, tc.winH)
		})
	}
}
