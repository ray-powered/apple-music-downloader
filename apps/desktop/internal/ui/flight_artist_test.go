package ui

import (
	"fmt"
	"image"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/internal/client"
	"amdl/internal/domain"
)

const (
	longHeroTitle  = `Song from Tv Series "【Oshi No Ko】" Vol.5`
	longHeroArtist = "B KOMACHI RUBY(CV: YURIE IGOMA), ARIMA KANA(CV: MEGUMI HAN), MEMCHO (CV: RUMI OKUBO)"
)

func seedLongArtistJob(a *App, status domain.JobStatus, withArtistURL bool) {
	now := time.Now()
	started := now.Add(-7 * time.Second)
	items := make([]domain.JobItem, 8)
	for i := range items {
		items[i] = domain.JobItem{
			ID: fmt.Sprintf("it-%d", i+1), JobID: "j-oshi", Index: i + 1,
			Title: fmt.Sprintf("Track %d", i+1), AdamID: fmt.Sprintf("t-%d", i+1),
			Status: domain.ItemCompleted, DurationMS: 210_000,
			Codec: "alac", BitDepth: 16, SampleRate: 44100, FileSize: 31_000_000,
		}
	}
	artistURL := ""
	if withArtistURL {
		artistURL = "https://music.apple.com/cn/artist/b-komachi/1700000001"
	}
	job := domain.Job{
		ID: "j-oshi", Type: "album", Status: status,
		Input:        "https://music.apple.com/cn/album/oshi-no-ko-vol-5/1888043999",
		ResourceKind: domain.ResourceAlbum, ResourceID: "1888043999",
		Title: longHeroTitle, ArtistName: longHeroArtist,
		ArtistURL: artistURL, Storefront: "cn",
		TotalItems: 8, CompletedItems: 8,
		StartedAt: &started,
	}
	if status == domain.JobCompleted {
		job.FinishedAt = &now
	}
	a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{job}})
	a.Store.Job("j-oshi").Items = items
}

// TestLongArtistHeroTagsStayFullAndPageClampsArtist verifies that a long
// artist name neither squishes sibling quality/track tags on the queue hero
// (latest or running) nor overflows past the album page's right margin.
func TestLongArtistHeroTagsStayFullAndPageClampsArtist(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// Measure the unshrunk widths of the two tags once.
	var wantQualityW, wantTracksW float32
	stillTester(func() {
		wantQualityW = uikit.TagTextWidth("ALAC 16/44.1")
		wantTracksW = uikit.TagTextWidth("8 tracks")
	}, 400, 100).Frame()

	for _, status := range []domain.JobStatus{domain.JobCompleted, domain.JobRunning} {
		t.Run(string(status), func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			a.PageMotion = false
			a.Screen = ScreenQueue
			seedLongArtistJob(a, status, true)

			tt := stillTester(a.View, 1280, 800)
			tt.Frame()
			tt.Frame()

			qRect, okQ := tt.Find("ALAC 16/44.1")
			tRect, okT := tt.Find("8 tracks")
			aRect, okA := tt.Find(longHeroArtist)
			if !okQ || !okT || !okA {
				t.Fatalf("missing hero elements: quality=%v tracks=%v artist=%v in %q", okQ, okT, okA, tt.Texts())
			}
			if qRect.W < wantQualityW-1 {
				t.Errorf("quality tag squished: got W=%.1f, want >= %.1f", qRect.W, wantQualityW)
			}
			if tRect.W < wantTracksW-1 {
				t.Errorf("tracks tag squished: got W=%.1f, want >= %.1f", tRect.W, wantTracksW)
			}
			if aRect.X+aRect.W > qRect.X {
				t.Errorf("artist overlaps quality tag: artistRight=%.1f > qualityLeft=%.1f", aRect.X+aRect.W, qRect.X)
			}
		})
	}

	// Album page clamps long artist within content right padding (1280 - heroPad)
	// whether the artist is a link or plain text.
	for _, clickable := range []bool{true, false} {
		name := "plain_artist"
		if clickable {
			name = "clickable_artist"
		}
		t.Run(name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			a.PageMotion = false
			a.Screen = ScreenQueue
			seedLongArtistJob(a, domain.JobCompleted, clickable)

			a.OpenJob("j-oshi")
			a.Store.Search.Album.Status = store.SearchReady
			a.Store.Search.Album.Album = client.Album{
				ID: "1888043999", Title: longHeroTitle, ArtistName: longHeroArtist,
				Storefront: "cn", TrackCount: 8, DiscCount: 1,
			}
			if clickable {
				a.Store.Search.Album.Album.ArtistID = "1700000001"
				a.Store.Search.Album.Album.ArtistCredits = []client.ArtistCredit{{ID: "1700000001", Name: longHeroArtist}}
			}

			tt := stillTester(a.View, 1280, 800)
			tt.Frame()
			tt.Frame()

			aRect, ok := tt.Find(longHeroArtist)
			if !ok {
				t.Fatalf("missing album page artist in %q", tt.Texts())
			}
			maxRight := float32(1280 - heroPad + 1)
			if aRect.X+aRect.W > maxRight {
				t.Errorf("album page artist overflows right margin: right=%.1f > %.1f (rect=%+v)", aRect.X+aRect.W, maxRight, aRect)
			}
			if aRect.H > heroArtist*1.8 {
				t.Errorf("album page artist wrapped unexpectedly: H=%.1f (rect=%+v)", aRect.H, aRect)
			}
		})
	}
}

// TestHeroArtistFlightNeverRunsWordMorph verifies that opening and closing the
// album page from the queue hero with a long artist name never triggers
// title-only wordMorph on partArtist and smoothly settles both ways.
func TestHeroArtistFlightNeverRunsWordMorph(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct{ width, scale float32 }{{1060, 1}, {1280, 2}} {
		t.Run(fmt.Sprintf("%.0f@%.0fx", tc.width, tc.scale), func(t *testing.T) {
			checkLongArtistFlight(t, tc.width, tc.scale)
		})
	}
}

func checkLongArtistFlight(t *testing.T, width, scale float32) {
	t.Helper()
	a, _ := newTestApp(remoteSettings())
	a.Theme = "light"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.Screen = ScreenQueue
	seedLongArtistJob(a, domain.JobCompleted, true)

	tt := ui.NewTester(a.View, width, 800)
	tt.SetScale(scale)
	tt.SetDark(false)
	tt.Frame()
	tt.Frame()

	a.openingFrom(heroFrom(a.Store.Job("j-oshi")))
	a.OpenJob("j-oshi")
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Album = client.Album{
		ID: "1888043999", Title: longHeroTitle, ArtistName: longHeroArtist,
		ArtistID: "1700000001", Storefront: "cn", TrackCount: 8, DiscCount: 1,
		ArtistCredits: []client.ArtistCredit{{ID: "1700000001", Name: "B KOMACHI RUBY(CV: YURIE IGOMA)"}, {ID: "1700000002", Name: "ARIMA KANA(CV: MEGUMI HAN)"}, {ID: "1700000003", Name: "MEMCHO (CV: RUMI OKUBO)"}},
	}

	tt.Frame()
	tt.Frame()
	var lastMoving *image.RGBA
	var artist image.Rectangle
	sawResize := false
	for range 50 {
		tt.Frame()
		if !a.fly.moving {
			break
		}
		if a.fly.paired[partArtist] != morphs {
			continue
		}
		if a.fly.words[partArtist] != nil || a.fly.own[partArtist] {
			t.Fatalf("expected a single resized artist copy at q=%.3f", a.fly.q)
		}
		k := a.fly.travel()
		if k > 0 && k < 1 {
			sawResize = true
			src, dst := a.fly.src[partArtist].Box, a.fly.texts[partArtist].Box
			if delta := a.fly.artistCopy.Bounds().W - textmorph.Lerp(src.W, dst.W, k); math.Abs(float64(delta)) > 1 {
				t.Fatalf("artist left its allotted width at t=%.3f by %.2f DIP", k, delta)
			}
		}
		if k == 1 && artist.Empty() {
			r := a.fly.texts[partArtist].Box
			artist = image.Rect(int(r.X*scale), int(r.Y*scale), int((r.X+r.W)*scale), int((r.Y+r.H)*scale))
			lastMoving = captureForPixelCheck(t, tt, artist)
		}
	}

	if !sawResize || artist.Empty() || a.fly.moving || a.Screen != ScreenAlbum || a.fly.q != 1 {
		t.Fatalf("missing artist resize or landing: resized=%v box=%v screen=%v q=%.3f", sawResize, artist, a.Screen, a.fly.q)
	}
	rest := captureForPixelCheck(t, tt, artist)
	a.Back()
	tt.Frame()
	tt.Frame()
	if a.fly.travel() != 1 || !a.fly.moving {
		t.Fatal("missing first close frame")
	}
	startClose := captureForPixelCheck(t, tt, artist)
	t.Run("artist-handoff-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		check := func(phase string, im *image.RGBA) {
			t.Helper()
			mad, peak := regionMAD(t, im, rest, artist.Min.X, artist.Max.X, artist.Min.Y, artist.Max.Y)
			if mad > 1.5 || peak > 24 {
				t.Errorf("%s: truncated artist changed at rest (MAD=%.2f peak=%d)", phase, mad, peak)
			}
		}
		check("open", lastMoving)
		check("close", startClose)
	})
	sawCloseFlight := false
	for range 20 {
		tt.Advance(25 * time.Millisecond)
		if a.fly.moving && a.fly.paired[partArtist] == morphs {
			sawCloseFlight = true
			if a.fly.words[partArtist] != nil {
				t.Fatalf("close flight activated wordMorph on partArtist at q=%.3f", a.fly.q)
			}
			if a.fly.own[partArtist] {
				t.Fatalf("close flight unexpectedly switched partArtist to own at q=%.3f", a.fly.q)
			}
		}
		if a.Screen == ScreenQueue && !a.fly.moving {
			break
		}
	}
	if !sawCloseFlight {
		t.Fatalf("expected closing flight to morph partArtist")
	}
	if a.Screen != ScreenQueue || a.fly.moving {
		t.Fatalf("Back did not settle on Queue: screen=%v moving=%v", a.Screen, a.fly.moving)
	}
}

// TestArtistFlightWidthGuardsUntruncatedAndInterpolatesTruncated verifies that
// artistFlightWidth never triggers a spurious ellipsis on untruncated artists
// (even when optical tracking or hinting makes dst narrower than linear scaling
// of src) and smoothly spans src.box.W..dst.box.W when truncated.
func TestArtistFlightWidthGuardsUntruncatedAndInterpolatesTruncated(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	stillTester(func() {
		s1 := float32(heroArtist) / float32(heroBy)
		for _, shortText := range []string{"ReoNa", "YOASOBI", "MyGO!!!!!"} {
			fullShortSrc := ui.ShapeText(shortText, style.FontSize(heroBy), 0).Width
			fullShortDst := ui.ShapeText(shortText, style.FontSize(heroArtist), 0).Width
			shortSrc := flightSrc{Text: shortText, Size: heroBy, Box: ui.Rect{W: fullShortSrc}}
			shortDst := flightText{Size: heroArtist, Box: ui.Rect{W: fullShortDst}}
			for _, k := range []float32{0, 0.05, 0.5, 1} {
				s := textmorph.Lerp(1, s1, k)
				if w := artistFlightWidth(shortSrc, shortDst, k, s); w < fullShortSrc {
					t.Errorf("%q at t=%.2f (s=%.3f): width %.2f < fullSrc %.2f", shortText, k, s, w, fullShortSrc)
				}
			}
		}

		// Explicit macOS SF Pro optical-tracking case: 17pt advance (70pt) is
		// narrower than linear 15pt*(17/15) (71.4pt), yet neither endpoint is
		// truncated. Must never shrink below fullSrc (63pt) mid-flight.
		sfSrc := flightSrc{Text: "MyGO!!!!!", Size: heroBy, Box: ui.Rect{W: 63}}
		sfDst := flightText{Size: heroArtist, Box: ui.Rect{W: 70}}
		for _, k := range []float32{0, 0.03, 0.5, 1} {
			s := textmorph.Lerp(1, s1, k)
			if w := artistFlightWidthMeasured(sfSrc, sfDst, k, s, 63, 70); w < 64 {
				t.Errorf("SF Pro optical tracking at t=%.2f: width %.2f < 64", k, w)
			}
		}

		// Ground-truth truncKnown=true overrides shaping mismatch (e.g. locale
		// fallback fonts) so an untruncated live element never spuriously clips.
		locSrc := flightSrc{Text: "MyGO!!!!!", Size: heroBy, Box: ui.Rect{W: 65}, Truncated: false, TruncKnown: true}
		locDst := flightText{Size: heroArtist, Box: ui.Rect{W: 71}, Truncated: false, TruncKnown: true}
		if w := artistFlightWidthMeasured(locSrc, locDst, 1, s1, 64, 73); w < 66 {
			t.Errorf("truncKnown=false at t=1: width %.2f < 66", w)
		}

		// Mixed truncation: source truncated, destination untruncated reveals
		// cleanly to full width at t=1.
		mixSrc := flightSrc{Text: "Medium Artist Name", Size: heroBy, Box: ui.Rect{W: 120}, Truncated: true, TruncKnown: true}
		mixDst := flightText{Size: heroArtist, Box: ui.Rect{W: 175}, Truncated: false, TruncKnown: true}
		if w0 := artistFlightWidthMeasured(mixSrc, mixDst, 0, 1, 160, 175); w0 != 120 {
			t.Errorf("src-only truncated at t=0: width %.2f, want 120", w0)
		}
		if w1 := artistFlightWidthMeasured(mixSrc, mixDst, 1, s1, 160, 175); w1 < 161 {
			t.Errorf("src-only truncated at t=1: width %.2f < 161", w1)
		}

		// Mixed truncation: source untruncated, destination truncated starts
		// untruncated at t=0 and lands at dst.box.W at t=1.
		revSrc := flightSrc{Text: "Medium Artist Name", Size: heroBy, Box: ui.Rect{W: 160}, Truncated: false, TruncKnown: true}
		revDst := flightText{Size: heroArtist, Box: ui.Rect{W: 140}, Truncated: true, TruncKnown: true}
		if w0 := artistFlightWidthMeasured(revSrc, revDst, 0, 1, 160, 175); w0 < 161 {
			t.Errorf("dst-only truncated at t=0: width %.2f < 161", w0)
		}
		if vis1 := artistFlightWidthMeasured(revSrc, revDst, 1, s1, 160, 175) * s1; vis1 < 139.5 || vis1 > 140.5 {
			t.Errorf("dst-only truncated visual width at t=1: %.2f, want 140", vis1)
		}

		longSrc := flightSrc{Text: longHeroArtist, Size: heroBy, Box: ui.Rect{W: 410}}
		longDst := flightText{Size: heroArtist, Box: ui.Rect{W: 704}}
		if w0 := artistFlightWidth(longSrc, longDst, 0, 1); w0 != 410 {
			t.Errorf("long artist at t=0: width %.2f, want 410", w0)
		}
		if vis1 := artistFlightWidth(longSrc, longDst, 1, s1) * s1; vis1 < 703.5 || vis1 > 704.5 {
			t.Errorf("long artist visual width at t=1: %.2f, want 704", vis1)
		}
	}, 400, 100).Frame()
}

// Short names must follow the interpolated path without a transient ellipsis,
// even when optical tracking differs at the two native sizes.
func TestHeroArtistFlightPathAndTruncation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name   string
		title  string
		artist string
	}{
		{"yoasobi", "THE BOOK 3", "YOASOBI"},
		{"reona", "HUMAN", "ReoNa"},
		{"mygo", "迷跡波", "MyGO!!!!!"},
		{"suisei", "Still Still Stellar", "Hoshimachi Suisei"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			a.Theme = "dark"
			a.PageMotion = true
			a.FlatBackdrop = true
			a.Screen = ScreenQueue

			now := time.Now()
			started := now.Add(-21 * time.Second)
			jobID := "j-" + tc.name
			items := make([]domain.JobItem, 4)
			for i := range items {
				items[i] = domain.JobItem{
					ID: fmt.Sprintf("it-%d", i+1), JobID: jobID, Index: i + 1,
					Title: fmt.Sprintf("Track %d", i+1), AdamID: fmt.Sprintf("t-%d", i+1),
					Status: domain.ItemCompleted, DurationMS: 210_000,
					Codec: "alac", BitDepth: 24, SampleRate: 96000, FileSize: 80_000_000,
				}
			}
			job := domain.Job{
				ID: jobID, Type: "album", Status: domain.JobCompleted,
				Input:        "https://music.apple.com/cn/album/test/1700000001",
				ResourceKind: domain.ResourceAlbum, ResourceID: "1700000001",
				Title: tc.title, ArtistName: tc.artist,
				ArtistURL:  "https://music.apple.com/cn/artist/test/1600000001",
				Storefront: "cn",
				TotalItems: 4, CompletedItems: 4,
				StartedAt: &started, FinishedAt: &now,
			}
			a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{job}})
			a.Store.Job(jobID).Items = items

			tt := ui.NewTester(a.View, 1280, 800)
			tt.SetScale(2)
			tt.SetDark(true)
			tt.Frame()
			tt.Frame()

			fullSrc := ui.ShapeText(tc.artist, style.FontSize(heroBy), 0).Width
			var watchedCopy ui.Element
			var copyTrunc ui.Reader[bool]

			checkFrame := func(dir string, step int) (morphed, checkedCopy bool) {
				f := &a.fly
				if !f.moving || f.paired[partArtist] != morphs {
					return false, false
				}
				src := f.src[partArtist]
				dst := f.texts[partArtist]
				if src.TruncKnown && src.Truncated {
					t.Fatalf("%s step %d: untruncated source artist %q marked truncated", dir, step, tc.artist)
				}
				if dst.TruncKnown && dst.Truncated {
					t.Fatalf("%s step %d: untruncated dest artist %q marked truncated", dir, step, tc.artist)
				}
				tval := f.travel()
				// Check the visible layer throughout deceleration, not just the
				// last moving frame (which can already be at the endpoint).
				el := f.artistCopy
				if f.own[partArtist] {
					for _, d := range f.dests {
						if d.kind == destText && d.part == partArtist {
							el = d.el
							break
						}
					}
				}
				if tval > 0 && tval < 1 {
					if !el.Valid() || el.LayoutBounds().W <= 0 {
						t.Fatalf("%s step %d: missing visible artist", dir, step)
					}
					x, y := el.LocalToWindow(0, 0)
					dx := x - textmorph.Lerp(src.Box.X, dst.Box.X, tval)
					dy := y - textmorph.Lerp(src.Box.Y, dst.Box.Y, tval)
					if max(math.Abs(float64(dx)), math.Abs(float64(dy))) > 0.251 {
						t.Errorf("%s step %d (t=%.4f): artist off path by (%.2f, %.2f) physical pixels at 2x", dir, step, tval, 2*dx, 2*dy)
					}
					if tval > 0.15 && tval < 0.85 {
						w := src.Box.W
						if f.own[partArtist] {
							w = dst.Box.W
						}
						right, _ := el.LocalToWindow(w, 0)
						if delta := right - x - textmorph.Lerp(src.Box.W, dst.Box.W, tval); math.Abs(float64(delta)) > 0.01 {
							t.Errorf("%s step %d: artist width drifted %.2f DIP during handoff", dir, step, delta)
						}
					}
				}
				sc := float32(1)
				if tval > 0 && src.Size > 0 {
					sc = textmorph.Lerp(1, dst.Size/src.Size, tval)
				}
				// Verify both the width formula and the actual mounted flying
				// copy stay >= fullSrc and never report Truncated=true.
				if w := artistFlightWidth(src, dst, tval, sc); w < fullSrc {
					t.Fatalf("%s step %d (q=%.3f t=%.3f sc=%.3f): artistFlightWidth=%.2f < fullSrc=%.2f",
						dir, step, f.q, tval, sc, w, fullSrc)
				}
				if f.artistCopy.Valid() {
					if f.artistCopy != watchedCopy {
						watchedCopy = f.artistCopy
						copyTrunc = watchedCopy.Truncated()
					}
					if lb := f.artistCopy.LayoutBounds(); lb.W > 0 {
						checkedCopy = true
						if lb.W < fullSrc {
							t.Fatalf("%s step %d (q=%.3f t=%.3f sc=%.3f): mounted artistCopy LayoutBounds.W=%.2f < fullSrc=%.2f",
								dir, step, f.q, tval, sc, lb.W, fullSrc)
						}
					}
					if copyTrunc != nil && copyTrunc.Peek() {
						t.Fatalf("%s step %d (q=%.3f t=%.3f sc=%.3f): mounted artistCopy reported Truncated=true",
							dir, step, f.q, tval, sc)
					}
				}
				return true, checkedCopy
			}

			a.openingFrom(heroFrom(a.Store.Job(jobID)))
			a.OpenJob(jobID)
			a.Store.Search.Album.Status = store.SearchReady
			a.Store.Search.Album.Album = client.Album{
				ID: "1700000001", Title: tc.title, ArtistName: tc.artist,
				ArtistID: "1600000001", Storefront: "cn", TrackCount: 4, DiscCount: 1,
			}

			tt.Frame()
			sawOpen, sawOpenCopy := false, false
			for step := range 50 {
				tt.Frame()
				m, c := checkFrame("open", step)
				sawOpen = sawOpen || m
				sawOpenCopy = sawOpenCopy || c
				if !a.fly.moving {
					break
				}
			}
			if !sawOpen || !sawOpenCopy {
				t.Fatalf("expected opening flight to morph and inspect artistCopy for %q (morphed=%v copy=%v)", tc.artist, sawOpen, sawOpenCopy)
			}

			a.Back()
			tt.Frame()
			sawClose, sawCloseCopy := false, false
			for step := range 50 {
				tt.Frame()
				m, c := checkFrame("close", step)
				sawClose = sawClose || m
				sawCloseCopy = sawCloseCopy || c
				if a.Screen == ScreenQueue && !a.fly.moving {
					break
				}
			}
			if !sawClose || !sawCloseCopy {
				t.Fatalf("expected closing flight to morph and inspect artistCopy for %q (morphed=%v copy=%v)", tc.artist, sawClose, sawCloseCopy)
			}
		})
	}
}

// TestWordMorphRespectsMaxLinesAndSingleLineHeight verifies that wordMorph
// never splits a single-line source (such as a compact hero title) into two
// overlapping lines, while still morphing a genuine two-line title whose break
// shifts between hero and album page.
func TestWordMorphRespectsMaxLinesAndSingleLineHeight(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	stillTester(func() {
		const title = "The Dark Side of the Moon (50th Anniversary)"
		w24 := textmorph.TitleWidth(title, heroTitleCompact)
		compactSrc := flightSrc{
			Text:     title,
			Size:     heroTitleCompact,
			MaxLines: 1,
			Box:      ui.Rect{W: w24 * 0.65, H: heroTitleCompact * 1.15},
		}
		dst := ui.Rect{W: textmorph.TitleWidth(title, 26) * 0.8, H: 26 * 2.2}
		if _, ok := textmorph.WordMorph(compactSrc, uikit.DisplaySpan(title, 26), dst); ok {
			t.Errorf("wordMorph activated on single-line compact source (maxLines=1)")
		}

		// Even without maxLines set, a 1-line box height must not be split across 2 lines.
		singleHeightSrc := flightSrc{
			Text: title,
			Size: heroTitle,
			Box:  ui.Rect{W: textmorph.TitleWidth(title, heroTitle) * 0.65, H: heroTitle * 1.15},
		}
		dst2 := ui.Rect{W: textmorph.TitleWidth(title, 36) + 10, H: 36 * 1.15}
		if _, ok := textmorph.WordMorph(singleHeightSrc, uikit.DisplaySpan(title, 36), dst2); ok {
			t.Errorf("wordMorph split a single-line box height across multiple lines")
		}

		// A genuine 2-line hero title morphing to a 1-line album title still uses wordMorph.
		twoLineSrc := flightSrc{
			Text:     title,
			Size:     heroTitle,
			MaxLines: 2,
			Box:      ui.Rect{W: textmorph.TitleWidth(title, heroTitle) * 0.65, H: heroTitle * 2.2},
		}
		if _, ok := textmorph.WordMorph(twoLineSrc, uikit.DisplaySpan(title, 36), dst2); !ok {
			t.Errorf("expected genuine 2-line to 1-line title to still use wordMorph")
		}
	}, 400, 100).Frame()
}

// TestWordMorphMergesSameLineRunsAndMatchesShapedCaret verifies that mixed
// CJK/Katakana + Latin titles (such as "バンドリ! カバーコレクション Extra Volume")
// read exact platform Caret x/baseline coordinates from a single ShapeText
// layout and merge consecutive same-(src.line, dst.line) pieces so frame 2 and
// landing never lose spaces or jump letter spacing.
func TestWordMorphMergesSameLineRunsAndMatchesShapedCaret(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	stillTester(func() {
		c := ui.Current()
		cases := []string{
			"バンドリ! カバーコレクション Extra Volume",
			"バンドリ！カバーコレクションExtra Volume",
		}
		for _, title := range cases {
			fullW := textmorph.TitleWidth(title, heroTitle)
			srcW := fullW * 0.60
			dstW := textmorph.TitleWidth(title, 36) + 24

			srcWrapped := textmorph.TitleBreak(title, heroTitle, srcW)
			for _, line := range strings.Split(srcWrapped, "\n") {
				if strings.HasPrefix(line, " ") {
					t.Errorf("%q: titleBreak left leading space on wrapped line %q", title, line)
				}
			}
			srcLay := c.ShapeText(srcWrapped, style.Of(displayStyleFor(title, heroTitle), style.MaxLines(2), style.Ellipsis("…")), srcW)
			dstWrapped := textmorph.TitleBreak(title, 36, dstW)
			dstLay := c.ShapeText(dstWrapped, style.Of(displayStyleFor(title, 36), style.MaxLines(2), style.Ellipsis("…")), dstW)

			src := flightSrc{
				Text:     title,
				Size:     heroTitle,
				MaxLines: 2,
				Box:      ui.Rect{W: srcW, H: srcLay.Height},
			}
			dst := ui.Rect{W: dstW, H: dstLay.Height}
			wf, ok := textmorph.WordMorphWith(c, src, uikit.DisplaySpan(title, 36), dst)
			if !ok {
				t.Fatalf("%q: expected wordMorph to activate (src=%q, dst=%q)", title, srcWrapped, dstWrapped)
			}
			// Merging consecutive same-(src.line, dst.line) pieces must produce
			// at most 3 chunks (2 lines -> 1 line = 2 chunks) instead of ~18
			// individual per-character elements.
			if len(wf.Src) > 3 {
				t.Errorf("%q: expected <= 3 merged chunks, got %d (%+v)", title, len(wf.Src), wf.Src)
			}
			for i := range wf.Src {
				wantSX, _, _ := srcLay.Caret(wf.Src[i].Start)
				if diff := math.Abs(float64(wf.Src[i].X - wantSX)); diff > 0.01 {
					t.Errorf("%q chunk %d (%q): src x=%.3f, want shaped Caret=%.3f", title, i, wf.Src[i].Text, wf.Src[i].X, wantSX)
				}
				wantDX, _, _ := dstLay.Caret(wf.Dst[i].Start)
				if diff := math.Abs(float64(wf.Dst[i].X - wantDX)); diff > 0.01 {
					t.Errorf("%q chunk %d (%q): dst x=%.3f, want shaped Caret=%.3f", title, i, wf.Dst[i].Text, wf.Dst[i].X, wantDX)
				}
			}
		}
	}, 600, 140).Frame()
}

// TestUntruncatedHeroArtistHandsOffMidFlightAndStaysCrispOnClose verifies the
// two fixes eliminating the queue-hero artist landing pop (e.g. "MyGO!!!!!"):
//  1. Untruncated artists hand off f.own[partArtist] at the midpoint
//     so the final Open settle frame has near-zero pixel delta (no snap from
//     scaled 15pt copy to native 17pt glyphs), while truncated artists stay on
//     the resized copy.
//  2. textFlightPose drops sub-pixel residual Scale inside MyGo's unscaled()
//     slack (~0.43%) to 1 and rounds sub-DIP translation so Close landing does
//     not drop glyph supersampling and blur-pop on the last frames.
func TestUntruncatedHeroArtistHandsOffMidFlightAndStaysCrispOnClose(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// Unit checks for artistNeedsCopy and textFlightPose.
	untruncSrc := flightSrc{Text: "MyGO!!!!!", Size: heroBy, Box: ui.Rect{W: 65}, Truncated: false, TruncKnown: true}
	untruncDst := flightText{Size: heroArtist, Box: ui.Rect{W: 72}, Truncated: false, TruncKnown: true}
	if artistNeedsCopy(untruncSrc, untruncDst) {
		t.Fatal("expected untruncated artist not to require permanent copy")
	}
	truncSrc := flightSrc{Text: longHeroArtist, Size: heroBy, Box: ui.Rect{W: 300}, Truncated: true, TruncKnown: true}
	if !artistNeedsCopy(truncSrc, untruncDst) {
		t.Fatal("expected truncated source artist to require copy")
	}
	if !artistNeedsCopy(untruncSrc, flightText{Size: heroArtist, Box: ui.Rect{W: 40}, Truncated: true, TruncKnown: true}) {
		t.Fatal("expected truncated dest artist to require copy")
	}

	if got := textmorph.TextFlightPose(nil, 0.2, -0.3, 1.0018, 65); got != (style.Transform{}) {
		t.Fatalf("sub-half-DIP pose inside unscaled slack should snap to identity, got %+v", got)
	}
	if got := textmorph.TextFlightPose(nil, 1.6, -1.2, 1.0018, 65); got != (style.Transform{X: 2, Y: -1}) {
		t.Fatalf("near-1 scale with >0.5 DIP translation should integer-align without Scale, got %+v", got)
	}
	if got := textmorph.TextFlightPose(nil, 12.5, -8.25, 1.12, 65); got.Scale != 1.12 || got.X != 12.5 || got.Y != -8.25 {
		t.Fatalf("mid-flight scale should preserve fractional transform, got %+v", got)
	}

	// Exercise a resolved link: plain text alone cannot catch the window
	// accent overriding the artist's ink when the copy leaves the queue.
	credits := []client.ArtistCredit{{ID: "1600000002", Name: "MyGO!!!!!"}}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"POST /api/v1/lookup": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.Lookup{Type: "album", ID: "1700000002", ArtistCredits: credits})
		},
	})
	run(func() bool { return a.Store.Loaded })
	a.Theme = "light"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.Screen = ScreenQueue

	now := time.Now()
	started := now.Add(-15 * time.Second)
	job := domain.Job{
		ID: "j-mygo", Type: "album", Status: domain.JobCompleted,
		Input:        "https://music.apple.com/cn/album/ato/1700000002",
		ResourceKind: domain.ResourceAlbum, ResourceID: "1700000002",
		Title: "跡暖空", ArtistName: "MyGO!!!!!",
		ArtistURL:  "https://music.apple.com/cn/artist/mygo/1600000002",
		Storefront: "cn", TotalItems: 5, CompletedItems: 5,
		StartedAt: &started, FinishedAt: &now,
	}
	a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{job}})
	a.Store.Job("j-mygo").Items = []domain.JobItem{
		{ID: "it-1", JobID: "j-mygo", Index: 1, Title: "跡暖空", AdamID: "t-1", Status: domain.ItemCompleted, Codec: "alac", BitDepth: 24, SampleRate: 96000, DurationMS: 220_000},
	}
	a.Sync()

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetScale(1)
	tt.SetDark(false)
	waitForArtistLink(t, tt, "Open MyGO!!!!!")
	for range 6 {
		tt.Advance(20 * time.Millisecond)
	}

	srcArtistBox, ok := tt.Find("MyGO!!!!!")
	if !ok {
		t.Fatalf("missing queue hero artist in %q", tt.Texts())
	}

	a.openingFrom(heroFrom(a.Store.Job("j-mygo")))
	a.OpenJob("j-mygo")
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Album = client.Album{
		ID: "1700000002", Title: "跡暖空", ArtistName: "MyGO!!!!!",
		ArtistID: "1600000002", ArtistCredits: credits, Storefront: "cn", TrackCount: 5, DiscCount: 1,
	}
	a.Sync()

	tt.Frame()
	sawOwnOpen := false
	var lastOpenMoving *image.RGBA
	for range 60 {
		tt.Advance(16 * time.Millisecond)
		if a.fly.moving {
			if a.fly.paired[partArtist] == morphs && a.fly.own[partArtist] {
				sawOwnOpen = true
			}
			if a.fly.q > 0.96 {
				lastOpenMoving = cloneRGBAForTest(testImage(t, tt))
			}
		} else if a.fly.q == 1 {
			break
		}
	}
	if a.fly.moving || a.fly.q != 1 {
		t.Fatalf("open did not settle: moving=%v q=%.3f", a.fly.moving, a.fly.q)
	}
	if !sawOwnOpen || lastOpenMoving == nil {
		t.Fatalf("expected untruncated hero artist to hand off mid-flight before Open settled (own=%v snap=%v)", sawOwnOpen, lastOpenMoving != nil)
	}
	settledOpen := cloneRGBAForTest(testImage(t, tt))
	dstArtistBox, ok := tt.Find("MyGO!!!!!")
	if !ok {
		t.Fatalf("missing album page artist in %q", tt.Texts())
	}
	openMAD, openMax := regionMAD(t,
		lastOpenMoving, settledOpen,
		int(math.Floor(float64(dstArtistBox.X)))-2, int(math.Ceil(float64(dstArtistBox.X+dstArtistBox.W)))+2,
		int(math.Floor(float64(dstArtistBox.Y)))-2, int(math.Ceil(float64(dstArtistBox.Y+dstArtistBox.H)))+2,
	)
	if openMAD > 1.5 || openMax > 24 {
		t.Fatalf("untruncated artist popped on Open settle: MAD=%.3f max=%d (want MAD<=1.5 max<=24)", openMAD, openMax)
	}

	// Fly Back to Queue and verify mid-flight handoff + crisp zero-pop Close landing.
	a.Back()
	a.Sync()
	tt.Frame()

	sawCopyClose := false
	var lastCloseMoving *image.RGBA
	for range 60 {
		tt.Advance(16 * time.Millisecond)
		if a.fly.moving {
			if a.fly.paired[partArtist] == morphs && !a.fly.own[partArtist] {
				sawCopyClose = true
			}
			if a.fly.q < 0.25 {
				lastCloseMoving = cloneRGBAForTest(testImage(t, tt))
			}
		} else if a.fly.q == 0 {
			break
		}
	}
	if a.fly.moving || a.fly.q != 0 {
		t.Fatalf("close did not settle: moving=%v q=%.3f", a.fly.moving, a.fly.q)
	}
	if !sawCopyClose || lastCloseMoving == nil {
		t.Fatalf("expected untruncated artist to switch back to source copy mid-flight on Close (copy=%v snap=%v)", sawCopyClose, lastCloseMoving != nil)
	}
	settledClose := cloneRGBAForTest(testImage(t, tt))
	closeMAD, closeMax := regionMAD(t,
		lastCloseMoving, settledClose,
		int(math.Floor(float64(srcArtistBox.X)))-2, int(math.Ceil(float64(srcArtistBox.X+srcArtistBox.W)))+2,
		int(math.Floor(float64(srcArtistBox.Y)))-2, int(math.Ceil(float64(srcArtistBox.Y+srcArtistBox.H)))+2,
	)
	if closeMAD > 1.5 || closeMax > 24 {
		t.Fatalf("untruncated artist popped on Close landing: MAD=%.3f max=%d (want MAD<=1.5 max<=24)", closeMAD, closeMax)
	}
}
