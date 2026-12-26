package ui

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// TestTagSpanMatchesTagTextFont verifies that tagSpan uses MonoFont in Latin
// locales and the system UI font in CJK locales, matching tagText.
func TestTagSpanMatchesTagTextFont(t *testing.T) {
	for _, tc := range []struct {
		locale   string
		wantFont string
	}{
		{locale: "en", wantFont: MonoFont},
		{locale: "zh-Hans", wantFont: ""},
		{locale: "zh-Hant", wantFont: ""},
		{locale: "ja", wantFont: ""},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			setTestLocale(t, tc.locale)
			var got ui.Span
			tt := stillTester(func() {
				got = uikit.TagSpan("ALAC 24/96")
			}, 120, 40)
			defer tt.Close()
			defer tt.SetLocale("")
			tt.SetLocale(tc.locale)
			tt.Frame()
			resolved := style.Resolve(got.Style)
			if resolved.Font() != tc.wantFont || resolved.FontSize() != 10 || resolved.FontWeight() != 600 || resolved.FontFeatures() != "tnum" {
				t.Fatalf("locale %q: tagSpan = %+v, want Font=%q Size=10 Weight=600 Features=\"tnum\"", tc.locale, got, tc.wantFont)
			}
			// Verify the base-style shaping path actually propagates "tnum" into
			// text.Params.Style (ui.Span.Style drops FontFeatures in MyGo).
			l := ui.ShapeRichText([]ui.Span{{Text: "ALAC 16/44.1"}}, uikit.TagTextStyle(), 0)
			if l.Params.Style.Features != "tnum" || l.Params.Spans != "" {
				t.Fatalf("locale %q: shaped tag layout Features=%q Spans=%q, want Features=\"tnum\" Spans=\"\"",
					tc.locale, l.Params.Style.Features, l.Params.Spans)
			}
			if gotW := uikit.TagTextWidth("ALAC 16/44.1"); gotW != l.Width {
				t.Fatalf("locale %q: tagTextWidth = %.2f, want %.2f", tc.locale, gotW, l.Width)
			}
		})
	}
}

// TestTagMorphPreservesTabularNumeralAlignment is a regression test for
// proportional system UI fonts (e.g. SF Pro on macOS, Adwaita Sans on Linux)
// where '1' is narrower without OpenType "tnum". Before the fix, tagMorph
// passed FontFeatures("tnum") only inside ui.Span.Style (which MyGo drops when
// encoding text.Span), causing "/" in "ALAC 16/44.1" to collide with "6",
// erasing the space in "44.1 kHz", and popping at every Open/Close handoff.
func TestTagMorphPreservesTabularNumeralAlignment(t *testing.T) {
	t.Parallel()
	skipHeadlessPixelProbe(t)
	ui.TakeTurn(t)

	// Pick a font whose '1' width genuinely changes under "tnum", falling back
	// to the system UI font if none of the candidates are installed.
	var st style.Attr
	for _, fam := range []string{"Adwaita Sans", "SF Pro Text", "Inter", ""} {
		prop := ui.ShapeText("111111", style.Of(style.Font(fam), style.FontSize(10), style.FontWeight(600)), 0).Width
		tnum := ui.ShapeText("111111", style.Of(style.Font(fam), style.FontSize(10), style.FontWeight(600), style.FontFeatures("tnum")), 0).Width
		st = style.Of(style.Font(fam), style.FontSize(10), style.FontWeight(600), style.FontFeatures("tnum"))
		if math.Abs(float64(tnum-prop)) >= 0.5 {
			break
		}
	}

	const (
		fromText = "ALAC 16/44.1"
		toText   = "ALAC 16-bit · 44.1 kHz"
	)
	ink := style.Hex("#18181b")

	renderSingle := func(label string) (*image.RGBA, float32) {
		var pillEl ui.Element
		tt := stillTester(func() {
			ui.Box().Style(style.Width(200), style.Height(40), style.Background(style.Hex("#ffffff"))).Children(func() {
				pillEl = ui.Row().Style(
					style.Position(style.Absolute), style.Left(10), style.Top(10),
					style.Height(18), style.Padding(0, 6, 0, 6),
					style.Radius(radiusInner), style.Align(style.Center),
					style.BorderWidth(1), style.BorderColor(ink.Alpha(0.3)),
				).Children(func() {
					ui.Text(label).Style(st, style.SingleLine(true), style.TextColor(ink))
				})
			})
		}, 200, 40)
		tt.SetScale(2)
		tt.Frame()
		return cloneRGBAForTest(testImage(t, tt)), pillEl.Bounds().W
	}

	renderMorph := func(from, to string, tVal float32, boxW float32) *image.RGBA {
		tt := stillTester(func() {
			ui.Box().Style(style.Width(200), style.Height(40), style.Background(style.Hex("#ffffff"))).Children(func() {
				ui.Row().Style(
					style.Position(style.Absolute), style.Left(10), style.Top(10),
					style.Width(boxW), style.Height(18), style.Padding(0, 6, 0, 6),
					style.Radius(radiusInner), style.Align(style.Center),
					style.BorderWidth(1), style.BorderColor(ink.Alpha(0.3)),
					style.Overflow(style.Clip),
				).Children(func() {
					ui.Box().Style(
						style.Position(style.Absolute), style.Left(6), style.Right(4), style.Top(0), style.Bottom(0),
						style.Overflow(style.Clip),
					).Children(func() {
						textmorph.TagMorphStyled(from, to, st,
							func() float32 { return tVal },
							func() float32 { return tVal },
							func() style.Color { return ink },
						)
					})
				})
			})
		}, 200, 40)
		tt.SetScale(2)
		tt.Frame()
		return cloneRGBAForTest(testImage(t, tt))
	}

	for _, tc := range []struct {
		name  string
		from  string
		to    string
		label string
		tVal  float32
	}{
		{name: "from_endpoint_t0", from: fromText, to: toText, label: fromText, tVal: 0},
		{name: "to_endpoint_t1", from: fromText, to: toText, label: toText, tVal: 1},
		{name: "mixed_cjk_baseline_t1", from: "ALAC 24/48", to: "ALAC 24位 · 48 kHz", label: "ALAC 24位 · 48 kHz", tVal: 1},
		{name: "mixed_cjk_baseline_t0", from: "ALAC 24位 · 48 kHz", to: "ALAC 24/48", label: "ALAC 24位 · 48 kHz", tVal: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, boxW := renderSingle(tc.label)
			got := renderMorph(tc.from, tc.to, tc.tVal, boxW)
			mad, maxD := regionMAD(t, want, got, 18, int(math.Ceil(float64(10+boxW)*2))+2, 18, 58)
			if mad > 0.5 || maxD > 12 {
				t.Fatalf("%s (%q) diverged from real single-string tag: MAD=%.3f max=%d", tc.name, tc.label, mad, maxD)
			}
		})
	}
}

// Compare the last moving frame with the resting frame. The handoff
// geometry is required even when the renderer is unavailable.
func checkPillHandoff(t *testing.T, tt *ui.Tester, phase string, box ui.Rect, last *image.RGBA) {
	t.Helper()
	if box.W <= 0 || box.H <= 0 {
		t.Fatalf("%s: no handoff sample, box=%v", phase, box)
	}
	t.Run(phase+"-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		mad, maxD := regionMAD(t, last, testImage(t, tt),
			int(math.Floor(float64(box.X)))-1, int(math.Ceil(float64(box.X+box.W)))+1,
			int(math.Floor(float64(box.Y)))-1, int(math.Ceil(float64(box.Y+box.H)))+1,
		)
		if mad > 1.5 || maxD > 20 {
			t.Errorf("%s: pill popped on settle: MAD=%.3f max=%d", phase, mad, maxD)
		}
	})
}

// TestHeroQualityTagFlightKeepsTrailTagAlignedAndZeroPop verifies that opening
// and closing an album from the queue hero (lossless and bitrate labels):
//  1. Keeps the sibling track-count capsule aligned on the same row and clear
//     of the flying quality tag's live right edge whenever visible during Open
//     and Close (never dropping onto a lower line or overlapping borders).
//  2. Keeps the morphing quality tag text pixel-aligned at both Open and Close
//     settlement (zero handoff jump).
func TestHeroQualityTagFlightKeepsTrailTagAlignedAndZeroPop(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name     string
		title    string
		artist   string
		codec    string
		bitDepth int
		sampleHz int
		bitrate  int
		tracks   int
	}{
		{
			name:     "alac_16_441_long_title",
			title:    "月姫 -A piece of blue glass moon- Original Soundtrack",
			artist:   "群星",
			codec:    "alac",
			bitDepth: 16,
			sampleHz: 44100,
			tracks:   96,
		},
		{
			name:     "alac_24_96_hires",
			title:    "迷跡波",
			artist:   "MyGO!!!!!",
			codec:    "alac",
			bitDepth: 24,
			sampleHz: 96000,
			tracks:   13,
		},
		{
			name:     "aac_bitrate",
			title:    "ソードアート・オンライン ミュージックコレクション",
			artist:   "梶浦由記",
			codec:    "aac",
			sampleHz: 44100,
			bitrate:  256000,
			tracks:   131,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			a.Theme = "light"
			a.PageMotion = true
			a.FlatBackdrop = true
			a.Screen = ScreenQueue

			now := time.Now()
			started := now.Add(-52 * time.Second)
			jobID := "j-" + tc.name
			job := domain.Job{
				ID: jobID, Type: "album", Status: domain.JobCompleted,
				Input:        "https://music.apple.com/cn/album/test/1",
				ResourceKind: domain.ResourceAlbum, ResourceID: "1",
				Title: tc.title, ArtistName: tc.artist, Storefront: "cn",
				TotalItems: tc.tracks, CompletedItems: tc.tracks,
				StartedAt: &started, FinishedAt: &now,
			}
			a.Store.ApplySnapshot(client.DownloadList{
				StatusCounts: domain.JobStatusCounts{Completed: 1, Total: 1},
				Downloads:    []domain.Job{job},
			})
			a.Store.Job(jobID).Items = []domain.JobItem{
				{
					ID: "it-1", JobID: jobID, Index: 1, Title: "Track 1", AdamID: "t-1",
					Status: domain.ItemCompleted, DurationMS: 220_000,
					Codec: tc.codec, BitDepth: tc.bitDepth, SampleRate: tc.sampleHz, Bitrate: tc.bitrate,
				},
			}
			a.Sync()

			tt := ui.NewTester(a.View, 1600, 900)
			defer tt.Close()
			tt.SetScale(1)
			tt.SetDark(false)
			for range 6 {
				tt.Advance(20 * time.Millisecond)
			}

			tracksLabel := locales.CountTracks(tc.tracks)
			if _, ok := tt.Find(tracksLabel); !ok {
				t.Fatalf("missing queue hero track-count tag %q in %q", tracksLabel, tt.Texts())
			}

			checkTrailAlignment := func(phase string, step int) bool {
				f := &a.fly
				if !f.moving || f.paired[partTag] != morphs || f.underShown() <= 0.05 {
					return false
				}
				tr, ok := tt.Find(tracksLabel)
				if !ok || tr.W <= 0 {
					t.Fatalf("%s step %d: missing track count %q", phase, step, tracksLabel)
				}
				tv := f.travel()
				wt := f.tagExpand()
				src, dst := f.src[partTag].Box, f.tag.box
				if dst.W <= src.W {
					t.Fatalf("detail quality should expand: queue width %.1f, detail width %.1f", src.W, dst.W)
				}
				tagX := textmorph.Lerp(src.X, dst.X, tv)
				tagY := textmorph.Lerp(src.Y, dst.Y, tv)
				tagW := textmorph.Lerp(src.W, dst.W, wt)
				tagRight := tagX + tagW

				// Track-count text sits vertically centered inside its 18 DIP pill,
				// matching the quality tag pill's vertical center.
				tagMidY := tagY + src.H/2
				trMidY := tr.Y + tr.H/2
				if math.Abs(float64(trMidY-tagMidY)) > 2.5 {
					t.Fatalf("%s step %d (q=%.3f t=%.3f under=%.2f): track-count tag dropped off quality tag row: trMidY=%.1f vs tagMidY=%.1f (tr=%+v tagY=%.1f)",
						phase, step, f.q, tv, f.underShown(), trMidY, tagMidY, tr, tagY)
				}
				// Track-count pill left border sits 10 DIP right of tagRight, and
				// its inner text starts 6-7 DIP inside the pill border, so tr.X
				// must stay well clear of tagRight (zero border overlap).
				if tr.X < tagRight+10 {
					t.Fatalf("%s step %d (q=%.3f t=%.3f under=%.2f): track-count tag overlaps quality tag: tr.X=%.1f < tagRight+10=%.1f (tagX=%.1f tagW=%.1f)",
						phase, step, f.q, tv, f.underShown(), tr.X, tagRight+10, tagX, tagW)
				}
				return true
			}

			// Open Detail from Queue Hero.
			a.openingFrom(heroFrom(a.Store.Job(jobID)))
			a.OpenJob(jobID)
			a.Store.Search.Album.Status = store.SearchReady
			a.Store.Search.Album.Album = client.Album{
				ID: "1", Title: tc.title, ArtistName: tc.artist,
				Storefront: "cn", TrackCount: tc.tracks, DiscCount: 1,
			}
			a.Sync()
			tt.Frame()

			checkedOpen := false
			var lastOpenImg *image.RGBA
			var dstTagBox ui.Rect
			for step := range 50 {
				tt.Advance(16 * time.Millisecond)
				if checkTrailAlignment("open", step) {
					checkedOpen = true
				}
				if a.fly.moving && a.fly.paired[partTag] == morphs && a.fly.q > 0.96 {
					lastOpenImg = captureFrameForPixelCheck(t, tt)
					dstTagBox = a.fly.tag.box
				}
				if !a.fly.moving && a.fly.q == 1 {
					break
				}
			}
			if !checkedOpen {
				t.Fatal("never observed visible track-count tag during Open flight")
			}
			if a.fly.moving || a.fly.q != 1 {
				t.Fatalf("open did not settle: moving=%v q=%.3f", a.fly.moving, a.fly.q)
			}
			checkPillHandoff(t, tt, "open", dstTagBox, lastOpenImg)

			// Close Back to Queue Hero.
			a.Back()
			a.Sync()
			tt.Frame()

			checkedClose := false
			var lastCloseImg *image.RGBA
			var srcTagBox ui.Rect
			for step := range 60 {
				tt.Advance(16 * time.Millisecond)
				if checkTrailAlignment("close", step) {
					checkedClose = true
				}
				if a.fly.moving && a.fly.paired[partTag] == morphs && a.fly.q < 0.20 {
					lastCloseImg = captureFrameForPixelCheck(t, tt)
					srcTagBox = a.fly.src[partTag].Box
				}
				if !a.fly.moving && a.fly.q == 0 {
					break
				}
			}
			if !checkedClose {
				t.Fatal("never observed visible track-count tag during Close flight")
			}
			if a.fly.moving || a.fly.q != 0 {
				t.Fatalf("close did not settle: moving=%v q=%.3f", a.fly.moving, a.fly.q)
			}
			checkPillHandoff(t, tt, "close", srcTagBox, lastCloseImg)
		})
	}
}

// TestHeroSharedALACBadgeFliesSmoothlyWithoutOverlap verifies that when both
// the queue hero and album page display the same ALAC integrity warning pill
// (with a track-count capsule between them on the hero), partALAC pairs into a
// direct flight (flies) that stays strictly clear of the morphing quality tag,
// settles with zero handoff pop on both Open and Close, and avoids overlapping
// the sibling track-count pill.
func TestHeroSharedALACBadgeFliesSmoothlyWithoutOverlap(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Theme = "light"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.Screen = ScreenQueue

	now := time.Now()
	started := now.Add(-2 * time.Second)
	jobID := "j-fragile-alac"
	dmg := &domain.ALACDamage{DamagedEscapeFrames: 3}
	job := domain.Job{
		ID: jobID, Type: "album", Status: domain.JobCompleted,
		Input:        "https://music.apple.com/cn/album/fragile/1820118990",
		ResourceKind: domain.ResourceAlbum, ResourceID: "1820118990",
		Title: "Fragile Violet", ArtistName: "TOGENASHI TOGEARI", Storefront: "cn",
		TotalItems: 1, CompletedItems: 1,
		StartedAt: &started, FinishedAt: &now,
	}
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Completed: 1, Total: 1},
		Downloads:    []domain.Job{job},
	})
	a.Store.Job(jobID).Items = []domain.JobItem{
		{
			ID: "it-1", JobID: jobID, Index: 1, Title: "Fragile Violet", AdamID: "1820118991",
			Status: domain.ItemCompleted, DurationMS: 207_000,
			Codec: "alac", BitDepth: 16, SampleRate: 44100,
			ALACDamage: dmg,
		},
	}
	a.Sync()

	tt := ui.NewTester(a.View, 1280, 720)
	defer tt.Close()
	tt.SetScale(1)
	tt.SetDark(false)
	for range 6 {
		tt.Advance(20 * time.Millisecond)
	}

	badgeLabel := locales.AlbumBadgeALACDamaged()
	tracksLabel := locales.CountTracks(1)
	alacRect, ok := tt.Find(badgeLabel)
	if !ok {
		t.Fatalf("missing ALAC badge %q on hero in %q", badgeLabel, tt.Texts())
	}
	tracksRect, ok := tt.Find(tracksLabel)
	if !ok {
		t.Fatalf("missing track-count pill %q on hero in %q", tracksLabel, tt.Texts())
	}
	if alacRect.X+alacRect.W >= tracksRect.X {
		t.Fatalf("expected ALAC badge (%+v) before track-count pill (%+v) on queue hero", alacRect, tracksRect)
	}

	sawTracks := false
	checkFlyingALAC := func(phase string, step int) bool {
		f := &a.fly
		if !f.moving || f.paired[partALAC] != flies {
			return false
		}
		tv := f.travel()
		tagRight := textmorph.Lerp(f.src[partTag].Box.X, f.tag.box.X, tv) + textmorph.Lerp(f.src[partTag].Box.W, f.tag.box.W, f.tagExpand())
		ax, ay := f.pillPos(partALAC)
		if ax < tagRight+9.9 {
			t.Fatalf("%s step %d: flying ALAC pill X=%.2f overlapped quality tag right=%.2f", phase, step, ax, tagRight)
		}
		wantY := textmorph.Lerp(f.src[partTag].Box.Y, f.tag.box.Y, tv)
		if math.Abs(float64(ay-wantY)) > 1.5 {
			t.Fatalf("%s step %d: flying ALAC pill Y=%.2f drifted off tag row Y=%.2f", phase, step, ay, wantY)
		}
		if f.underShown() > 0.05 {
			sawTracks = true
			tr, ok := tt.Find(tracksLabel)
			if !ok || tr.W <= 0 {
				t.Fatalf("%s step %d: missing track count %q beside ALAC badge", phase, step, tracksLabel)
			}
			alacRight := ax + textmorph.Lerp(f.src[partALAC].Box.W, f.pills[partALAC].box.W, tv)
			if tr.X < alacRight+9.9 {
				t.Fatalf("%s step %d: trailing track-count pill X=%.2f overlapped flying ALAC pill right=%.2f", phase, step, tr.X, alacRight)
			}
			if math.Abs(float64((tr.Y+tr.H/2)-(ay+f.src[partALAC].Box.H/2))) > 2.5 {
				t.Fatalf("%s step %d: trailing track-count pill Y=%.2f drifted off ALAC pill row Y=%.2f", phase, step, tr.Y+tr.H/2, ay+f.src[partALAC].Box.H/2)
			}
		}
		return true
	}

	// Open Detail from Queue Hero.
	a.openingFrom(heroFrom(a.Store.Job(jobID)))
	a.OpenJob(jobID)
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Album = client.Album{
		ID: "1820118990", Title: "Fragile Violet", ArtistName: "TOGENASHI TOGEARI",
		Storefront: "cn", TrackCount: 1, DiscCount: 1,
	}
	a.Sync()
	tt.Frame()

	sawOpenFlight := false
	var lastOpenImg *image.RGBA
	var openPillBox ui.Rect
	for step := range 50 {
		tt.Advance(16 * time.Millisecond)
		if checkFlyingALAC("open", step) {
			sawOpenFlight = true
			if a.fly.q > 0.96 {
				lastOpenImg = captureFrameForPixelCheck(t, tt)
				openPillBox = a.fly.pills[partALAC].box
			}
		}
		if !a.fly.moving && a.fly.q == 1 {
			break
		}
	}
	if !sawOpenFlight || !sawTracks {
		t.Fatal("expected a flying ALAC badge beside the track count during Open")
	}
	if a.fly.moving || a.fly.q != 1 || a.Screen != ScreenAlbum {
		t.Fatalf("Open did not settle: moving=%v q=%.3f screen=%v", a.fly.moving, a.fly.q, a.Screen)
	}
	checkPillHandoff(t, tt, "open", openPillBox, lastOpenImg)

	// Close Back to Queue Hero.
	a.Back()
	a.Sync()
	tt.Frame()

	sawTracks = false
	sawCloseFlight := false
	var lastCloseImg *image.RGBA
	var closePillBox ui.Rect
	for step := range 60 {
		tt.Advance(16 * time.Millisecond)
		if checkFlyingALAC("close", step) {
			sawCloseFlight = true
			if a.fly.q < 0.20 {
				lastCloseImg = captureFrameForPixelCheck(t, tt)
				closePillBox = a.fly.src[partALAC].Box
			}
		}
		if !a.fly.moving && a.fly.q == 0 {
			break
		}
	}
	if !sawCloseFlight || !sawTracks {
		t.Fatal("expected a flying ALAC badge beside the track count during Close")
	}
	if a.fly.moving || a.fly.q != 0 || a.Screen != ScreenQueue {
		t.Fatalf("Close did not settle: moving=%v q=%.3f screen=%v", a.fly.moving, a.fly.q, a.Screen)
	}
	checkPillHandoff(t, tt, "close", closePillBox, lastCloseImg)
}
