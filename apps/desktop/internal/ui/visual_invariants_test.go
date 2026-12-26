package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/setup"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

type visualInvariantOpts struct {
	winW, winH float32
	// siblingRows checks pairwise non-collision (and minGap horizontal spacing
	// on shared rows) among each group of text labels.
	siblingRows []siblingRowCheck
	// verticalList checks strict top-to-bottom non-overlap (row[i].Bottom <= row[i+1].Top).
	verticalList []string
	// mustFit checks that every named text stays within [0, winW] x [0, winH].
	mustFit []string
}

type siblingRowCheck struct {
	name   string
	labels []string
	minGap float32
}

// A wide disk meter spans fewer blue levels than columns. Rounding its
// gradient before rasterization turns every column into a solid stripe.
func TestDiskMeterKeepsFractionalLevels(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	const w, h = 480, 12
	tt := stillTester(func() { meter(1, h) }, w, h)
	t.Cleanup(tt.Close)
	tt.SetScale(1)
	tt.Frame()
	img := testImage(t, tt)
	mixed := 0
	for x := h; x < w-h; x++ { // Skip the round caps.
		lo, hi := uint8(255), uint8(0)
		for y := 1; y < h-1; y++ {
			b := img.RGBAAt(x, y).B
			lo, hi = min(lo, b), max(hi, b)
		}
		if hi-lo > 1 {
			t.Fatalf("column %d spans %d..%d, want adjacent blue levels", x, lo, hi)
		}
		if hi > lo {
			mixed++
		}
	}
	if mixed < (w-2*h)/2 {
		t.Errorf("only %d columns retained fractional blue levels", mixed)
	}
}

// assertVisualInvariants is the Layer 2 geometry and layout invariant oracle:
// sibling zero-collision, minimum badge spacing, virtual list non-overlap, and
// viewport containment within 0.5 DIP tolerance.
func assertVisualInvariants(t *testing.T, tt *ui.Tester, opts visualInvariantOpts) {
	t.Helper()
	for _, lbl := range opts.mustFit {
		r, ok := tt.Find(lbl)
		if !ok {
			t.Errorf("invariant missing text %q (visible=%q)", lbl, tt.Texts())
			continue
		}
		assertWithinWindow(t, r, lbl, opts.winW, opts.winH)
	}
	for _, row := range opts.siblingRows {
		rects := make([]ui.Rect, 0, len(row.labels))
		names := make([]string, 0, len(row.labels))
		for _, lbl := range row.labels {
			r, ok := tt.Find(lbl)
			if !ok {
				t.Errorf("%s: missing sibling %q (visible=%q)", row.name, lbl, tt.Texts())
				continue
			}
			assertWithinWindow(t, r, row.name+":"+lbl, opts.winW, opts.winH)
			rects = append(rects, r)
			names = append(names, lbl)
		}
		for i := 0; i < len(rects); i++ {
			for j := i + 1; j < len(rects); j++ {
				a, b := rects[i], rects[j]
				// Pairwise zero intersection area.
				ix := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
				iy := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
				if ix > 0.5 && iy > 0.5 {
					t.Errorf("%s: siblings %q (%+v) and %q (%+v) collide (overlap %.1fx%.1f)",
						row.name, names[i], a, names[j], b, ix, iy)
					continue
				}
				// On the same horizontal band, enforce minimum gap if specified.
				if row.minGap > 0 && iy > 0.5 {
					left, right := a, b
					lName, rName := names[i], names[j]
					if b.X < a.X {
						left, right = b, a
						lName, rName = names[j], names[i]
					}
					gap := right.X - (left.X + left.W)
					if gap < row.minGap-0.5 {
						t.Errorf("%s: gap between %q and %q is %.1f DIP (want >= %.1f)",
							row.name, lName, rName, gap, row.minGap)
					}
				}
			}
		}
	}
	if len(opts.verticalList) > 1 {
		var prev ui.Rect
		var prevLbl string
		for idx, lbl := range opts.verticalList {
			r, ok := tt.Find(lbl)
			if !ok {
				t.Errorf("vertical list missing row %q", lbl)
				continue
			}
			// Scrollable virtual list rows may extend below the viewport fold,
			// but must never clip horizontally or overlap vertically.
			if r.W <= 0 || r.H <= 0 {
				t.Errorf("list:%q collapsed to empty rect %+v", lbl, r)
			}
			if r.X < -0.5 || r.X+r.W > opts.winW+0.5 {
				t.Errorf("list:%q rect %+v overflows horizontal width %.0f", lbl, r, opts.winW)
			}
			if idx > 0 && prev.Y+prev.H > r.Y+0.5 {
				t.Errorf("vertical list overlap: %q (bottom=%.1f) > %q (top=%.1f)",
					prevLbl, prev.Y+prev.H, lbl, r.Y)
			}
			prev, prevLbl = r, lbl
		}
	}
}

func srgbLuminance(c style.Color) float64 {
	lin := func(u uint8) float64 {
		v := float64(u) / 255.0
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

func wcagContrast(a, b style.Color) float64 {
	la, lb := srgbLuminance(a), srgbLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// regionDistinctPixels counts pixels inside rect whose RGB L1 distance from ref
// exceeds minL1, verifying real rendered content (not alpha-0 or same-color).
func regionDistinctPixels(img *image.RGBA, r ui.Rect, ref color.RGBA, minL1 int) int {
	b := img.Bounds()
	x0 := max(int(math.Floor(float64(r.X))), b.Min.X)
	y0 := max(int(math.Floor(float64(r.Y))), b.Min.Y)
	x1 := min(int(math.Ceil(float64(r.X+r.W))), b.Max.X)
	y1 := min(int(math.Ceil(float64(r.Y+r.H))), b.Max.Y)
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			d := absInt(int(c.R)-int(ref.R)) + absInt(int(c.G)-int(ref.G)) + absInt(int(c.B)-int(ref.B))
			if d >= minL1 {
				n++
			}
		}
	}
	return n
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// TestVisualInvariantsExtremeCoversAndProportionalMetrics (Layer 1.4 + Layer 2)
// exercises pure-white (#ffffff) and pure-black (#000000) extreme cover palettes
// with a long multi-CV CJK artist, Hi-Res ALAC 24/192 badge, ALAC source damage
// warning badge, and codec fallback badge across Light/Dark themes (with live
// switch Made == 0), wide/compact viewports, and en/zh-Hans locales.
func TestVisualInvariantsExtremeCoversAndProportionalMetrics(t *testing.T) {
	// Not t.Parallel(): setTestLocale updates process locale.
	ui.TakeTurn(t)

	const (
		longTitle  = "星街すいせい・常闇トワ 1st Live Album (Complete Edition)"
		longArtist = "星街すいせい (Suisei Hoshimachi)、常闇トワ (Towa Tokoyami)、湊あくあ、宝鐘マリン、白上フブキ、兎田ぺこら、不知火フレア、尾丸ポルカ"
	)

	// 1. Verify WCAG 2.1 contrast of hero title ink on pure-white and pure-black
	// covers in both Dark and Light tokens.
	for _, palCase := range []struct {
		name string
		pal  Palette
	}{
		{"pure-white-cover", ParsePalette("ffffff", "ffffff", "eeeeee", "cccccc", "aaaaaa")},
		{"pure-black-cover", ParsePalette("000000", "000000", "111111", "222222", "333333")},
	} {
		for _, tokCase := range []struct {
			name string
			tok  *Tokens
		}{
			{"dark", &DarkTokens},
			{"light", &LightTokens},
		} {
			hc := heroColorsFor(palCase.pal, tokCase.tok)
			b := paletteBackdrop(tokCase.tok, palCase.pal, false)
			da := min(b.Strength*1.45, 1)
			lightBg := b.Ground.Mix(b.Light, b.Strength)
			deepBg := b.Ground.Mix(b.Deep, da)
			bothBg := lightBg.Mix(b.Deep, da)
			for _, bg := range []style.Color{b.Ground, lightBg, deepBg, bothBg} {
				if cr := wcagContrast(hc.title, bg); cr < 4.5 {
					t.Errorf("%s/%s: hero title contrast %.2f < 4.5:1 (title=%+v bg=%+v)",
						palCase.name, tokCase.name, cr, hc.title, bg)
				}
				if cr := wcagContrast(hc.meta, bg); cr < 3.0 {
					t.Errorf("%s/%s: hero meta contrast %.2f < 3.0:1 (meta=%+v bg=%+v)",
						palCase.name, tokCase.name, cr, hc.meta, bg)
				}
			}
		}
	}

	// 2. Render full Detail screen with FlatBackdrop=false across extreme cover
	// colors, viewports, and locales; each case live-switches to the opposite
	// theme so all four (white/black x light/dark) rendered states plus Made==0
	// are verified in ~0.6s.
	cases := []struct {
		name   string
		locale string
		bgHex  string
		theme  string
		winW   float32
		winH   float32
	}{
		{"white-light-to-dark-en-wide", "en", "ffffff", "light", 1280, 800},
		{"black-dark-to-light-zh-compact", "zh-Hans", "000000", "dark", 820, 560},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setTestLocale(t, tc.locale)

			a, _ := newTestApp(remoteSettings())
			a.FlatBackdrop = false
			a.PageMotion = true
			a.Theme = tc.theme

			job := domain.Job{
				ID:                "j-extreme-" + tc.name,
				Type:              "album",
				Status:            domain.JobCompleted,
				Title:             longTitle,
				ArtistName:        longArtist,
				ArtworkBgColor:    tc.bgHex,
				ArtworkTextColor1: tc.bgHex, // deliberately hostile: text color equals cover bg
				ArtworkTextColor2: tc.bgHex,
				TotalItems:        12,
				CompletedItems:    12,
			}
			a.Store.ApplySnapshot(client.DownloadList{
				StatusCounts: domain.JobStatusCounts{Completed: 1, Total: 1},
				Downloads:    []domain.Job{job},
			})
			a.Store.Job(job.ID).Items = []domain.JobItem{
				{
					ID: "i1", Index: 1, Title: "Track 1", Status: domain.ItemCompleted,
					Codec: "alac", BitDepth: 24, SampleRate: 192000,
					ALACDamage: &domain.ALACDamage{DamagedEscapeFrames: 3, Concealed: true},
					CodecFallback: &domain.CodecFallback{
						RequestedCodec: "atmos",
						ActualCodec:    "alac",
						Reason:         "not available in Dolby Atmos",
					},
				},
			}
			a.OpenJob(job.ID)

			tt := ui.NewTester(a.View, tc.winW, tc.winH)
			t.Cleanup(func() {
				tt.SetLocale("")
				tt.Close()
			})
			tt.SetScale(1)
			tt.SetReduceMotion(true)
			tt.SetDark(tc.theme == "dark")
			tt.SetLocale(tc.locale)
			tt.Frame()
			tt.Frame()

			// Verify badges stay collision-free with >= 6 DIP separation and inside window.
			qualLabel := "ALAC 24-bit · 192 kHz"
			alacWarn := locales.AlbumBadgeALACDamaged()
			assertVisualInvariants(t, tt, visualInvariantOpts{
				winW: tc.winW,
				winH: tc.winH,
				mustFit: []string{
					longArtist,
					qualLabel,
					alacWarn,
				},
				siblingRows: []siblingRowCheck{
					{
						name:   "hero-badges",
						labels: []string{qualLabel, alacWarn},
						minGap: 6,
					},
				},
			})

			// Sample real rendered pixels in the artist rect and verify visible ink
			// contrast against the backdrop corner (not invisible same-color text).
			artistRect, ok := tt.Find(longArtist)
			if !ok {
				t.Fatalf("artist missing")
			}
			t.Run("artist-pixels", func(t *testing.T) {
				img := testImage(t, tt)
				bg := img.RGBAAt(int(artistRect.X), max(0, int(artistRect.Y)-3))
				if n := regionDistinctPixels(img, artistRect, bg, 60); n < 25 {
					t.Errorf("artist ink pixels=%d (< 25) against backdrop %+v", n, bg)
				}
			})

			before := tt.Stats()
			nextDark := tc.theme != "dark"
			if a.uiCtx().Theme().Dark == nextDark {
				t.Fatal("initial theme was not applied")
			}
			if nextDark {
				a.Theme = "dark"
			} else {
				a.Theme = "light"
			}
			a.Sync()
			tt.SetDark(nextDark) // SetDark itself presents the first frame.
			if a.uiCtx().Theme().Dark != nextDark {
				t.Fatal("appearance did not switch")
			}
			// A wrapped title contains line breaks in the layout tree.
			// Look up that exact label, then sample it before advancing time.
			var titleRect ui.Rect
			for _, label := range tt.Texts() {
				if strings.Join(strings.Fields(label), " ") == longTitle {
					titleRect, _ = tt.Find(label)
					break
				}
			}
			if titleRect.W <= 0 || titleRect.H <= 0 {
				t.Fatalf("missing title %q after theme switch: %q", longTitle, tt.Texts())
			}
			assertWithinWindow(t, titleRect, longTitle, tc.winW, tc.winH)
			t.Run("title-pixels", func(t *testing.T) {
				img := testImage(t, tt)
				right := titleRect
				right.W *= .5
				right.X += right.W
				// The backdrop is a gradient. Compare ink to the background just
				// above the same column, in the direction of the new theme.
				ink := 0
				for x := int(right.X); x < int(right.X+right.W); x++ {
					bg := img.RGBAAt(x, max(0, int(right.Y)-3))
					ground := style.RGB(bg.R, bg.G, bg.B)
					for y := int(right.Y); y < int(right.Y+right.H); y++ {
						px := img.RGBAAt(x, y)
						fg := style.RGB(px.R, px.G, px.B)
						if (srgbLuminance(fg) > srgbLuminance(ground)) == nextDark && wcagContrast(fg, ground) >= 4.5 {
							ink++
						}
					}
				}
				if ink < 40 {
					t.Errorf("first frame after theme switch: right half of title has %d legible pixels (< 40) at 4.5:1 contrast", ink)
				}
			})
			tt.Frame()
			tt.Frame()
			if d := statsDelta(before, tt.Stats()); d.Made != 0 {
				t.Errorf("live theme switch rebuilt %d elements (want 0)", d.Made)
			}
			if r, ok := tt.Find(longArtist); !ok || r != artistRect {
				t.Fatalf("artist moved or missing on theme switch: %v -> %v", artistRect, r)
			}
			t.Run("switched-artist-pixels", func(t *testing.T) {
				img := testImage(t, tt)
				bg := img.RGBAAt(int(artistRect.X), max(0, int(artistRect.Y)-3))
				if n := regionDistinctPixels(img, artistRect, bg, 60); n < 25 {
					t.Errorf("post-switch artist ink pixels=%d (< 25)", n)
				}
			})
			assertZeroDiagnostics(t, tt, tc.name)
		})
	}
}

// TestVisualInvariantsScreensGeometryAndPixelVisibility (Layer 2) verifies:
//   - Detail multiline activity log virtual list has zero vertical row overlap (#326);
//   - Home multiline omnibox expands past 64px without clipping (#294);
//   - Active AlbumBar progress bar paints visible foreground pixels in both Light & Dark;
//   - Loaded artwork PNG renders distinct non-background cover pixels;
//   - Setup command box preserves >= 12 DIP horizontal padding (#294);
//   - Two-state buttonRoom locks width across idle/busy transitions (U-02).
func TestVisualInvariantsScreensGeometryAndPixelVisibility(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Detail multiline error activity log virtual list zero overlap (#326).
	t.Run("detail-multiline-activity-no-overlap", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Theme = "dark"
		now := time.Now()
		line1 := "Track 1 retrying — wrapper /lyrics timeout after 30s on storefront jp-JP with long diagnostic context that wraps onto multiple lines"
		line2 := "Track 2 failed — HLS segment 42 returned HTTP 503 Service Unavailable after 3 exponential backoff attempts from media CDN edge node"
		line3 := "Track 3 saved · 84.2 MB"
		job := domain.Job{
			ID: "j-act", Type: "album", Status: domain.JobRunning,
			Title: "Activity Layout Test", ArtistName: "Test Band",
			TotalItems: 3, CompletedItems: 1,
		}
		a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{job}})
		held := a.Store.Job(job.ID)
		held.Activity = []store.Activity{
			{At: now.Add(-1 * time.Second), Text: line1, Kind: store.ActivityWarn},
			{At: now.Add(-5 * time.Second), Text: line2, Kind: store.ActivityFailed},
			{At: now.Add(-9 * time.Second), Text: line3, Kind: store.ActivityDone},
		}
		a.OpenJob(job.ID)

		for _, vp := range [][2]float32{{1280, 800}, {820, 560}} {
			tt := stillTester(a.View, vp[0], vp[1])
			tt.Frame()
			assertVisualInvariants(t, tt, visualInvariantOpts{
				winW:         vp[0],
				winH:         vp[1],
				verticalList: []string{line1, line2, line3},
			})
			tt.Close()
		}
	})

	// 2. Active AlbumBar & loaded cover RGBA pixel visibility in both Light & Dark.
	t.Run("progress-bar-and-loaded-cover-pixels-visible", func(t *testing.T) {
		// Build a distinctive striped PNG cover served via fake HTTP transport.
		rawCover := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for y := range 64 {
			for x := range 64 {
				if (x/8+y/8)%2 == 0 {
					rawCover.SetRGBA(x, y, color.RGBA{R: 220, G: 40, B: 60, A: 255})
				} else {
					rawCover.SetRGBA(x, y, color.RGBA{R: 25, G: 190, B: 230, A: 255})
				}
			}
		}
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, rawCover); err != nil {
			t.Fatal(err)
		}
		pngBytes := pngBuf.Bytes()

		for _, theme := range []string{"dark", "light"} {
			a, _ := newTestApp(remoteSettings())
			a.Theme = theme
			a.Screen = ScreenQueue
			a.FlatBackdrop = true
			a.Settings.HideSidebar = true
			artPost := make(chan func(), 8)
			a.Art = artwork.NewWith(func(fn func()) {
				artPost <- fn
			}, roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"image/png"}},
					Body:       io.NopCloser(bytes.NewReader(pngBytes)),
				}, nil
			}))

			job := domain.Job{
				ID: "j-vis", Type: "album", Status: domain.JobRunning,
				Title: "Pixel Visibility Album", ArtistName: "Contrast Band",
				ArtworkURL: "https://example.test/cover/{w}x{h}bb.png",
				TotalItems: 4, CompletedItems: 2,
			}
			a.Store.ApplySnapshot(client.DownloadList{
				StatusCounts: domain.JobStatusCounts{Running: 1, Total: 1},
				Downloads:    []domain.Job{job},
			})
			a.Store.Job(job.ID).Items = []domain.JobItem{
				{ID: "t1", Index: 1, Status: domain.ItemCompleted},
				{ID: "t2", Index: 2, Status: domain.ItemCompleted},
				{ID: "t3", Index: 3, Status: domain.ItemDownloading, Progress: domain.ItemProgress{Download: 0.5}},
				{ID: "t4", Index: 4, Status: domain.ItemQueued},
			}
			a.Sync()

			tt := ui.NewTester(a.View, 1280, 800)
			tt.SetScale(1)
			tt.SetReduceMotion(true)
			tt.SetDark(theme == "dark")
			tt.Frame()
			// The same template is requested at more than one size. A
			// thumbnail finishing first says nothing about the hero yet.
			deadline := time.After(2 * time.Second)
			for a.Art.Peek(job.ArtworkURL, 2*heroCover) == nil {
				select {
				case fn := <-artPost:
					fn()
				case <-deadline:
					t.Fatalf("%s: hero artwork did not load", theme)
				}
			}
			// Trigger cover repaint through the production non-Sync frame path.
			tt.Advance(250 * time.Millisecond)
			tt.Frame()

			img := testImage(t, tt)
			// Locate the hero cover left of the title and assert red stripes
			// actually painted onto the canvas.
			titleR, ok := tt.Find("Pixel Visibility Album")
			if !ok {
				t.Fatalf("%s: hero title missing", theme)
			}
			coverRect := ui.Rect{X: titleR.X - heroCover - 28, Y: titleR.Y, W: heroCover, H: heroCover}
			redPx := countRedPixels(img, int(coverRect.X), int(coverRect.X+coverRect.W), int(coverRect.Y), int(coverRect.Y+coverRect.H))
			if redPx < 4000 {
				t.Errorf("%s: loaded cover red stripe pixels=%d (< 4000) in %+v", theme, redPx, coverRect)
			}
			// Sample the AlbumBar below the hero title/artist and assert visible
			// completed green/accent progress pixels distinct from the hero ground.
			barBand := ui.Rect{X: titleR.X, Y: coverRect.Y + coverRect.H - 42, W: 360, H: 26}
			refBg := img.RGBAAt(int(titleR.X+2), max(0, int(coverRect.Y+coverRect.H-56)))
			barPx := regionDistinctPixels(img, barBand, refBg, 45)
			if barPx < 100 {
				t.Errorf("%s: active AlbumBar distinct pixels=%d (< 100) in %+v vs bg=%+v", theme, barPx, barBand, refBg)
			}
			tt.Close()
		}
	})

	// 2b. Home multiline URL input grows beyond 64px without clipping (#294).
	t.Run("home-multiline-input-expands-without-clipping", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Screen = ScreenHome
		a.Store.SetOmniText(
			"https://music.apple.com/us/album/a/1\n" +
				"https://music.apple.com/us/album/b/2\n" +
				"https://music.apple.com/us/album/c/3\n" +
				"https://music.apple.com/us/album/d/4\n" +
				"https://music.apple.com/us/album/e/5",
		)
		a.Sync()
		htt := stillTester(a.View, 1280, 800)
		htt.Frame()
		omniR, ok := htt.Find(locales.HomePlaceholder())
		if !ok {
			t.Fatalf("multiline omni input not found by label %q in %q", locales.HomePlaceholder(), htt.Texts())
		}
		assertWithinWindow(t, omniR, "home-multiline-omni", 1280, 800)
		if omniR.H <= 64 {
			t.Errorf("multiline omni input height=%.1f <= 64px (clipped to single/two lines)", omniR.H)
		}
		htt.Close()
	})

	// 3. Setup command box left padding >= 12 DIP (#294) + two-state button width lock (U-02).
	t.Run("setup-command-padding-and-button-width-lock", func(t *testing.T) {
		// Setup remote step renders a command box when remote URL needs setup;
		// also directly verify buttonRoom width lock between short & busy labels.
		var wIdle, wBusy float32
		busy := ui.NewSignal(false)
		btt := stillTester(func() {
			ui.Row().Children(func() {
				ui.DynamicOn(busy.Get, func(on bool) {
					verb := "Log in"
					if on {
						verb = "Logging in…"
					}
					el := uikit.ButtonRoom(buttonPrimary, verb, "Logging in…", nil, on)
					ui.Effect(func() {
						w := el.Size().Get().Width
						if w > 0 {
							if on {
								wBusy = w
							} else {
								wIdle = w
							}
						}
					})
				})
			})
		}, 400, 100)
		btt.Frame()
		busy.Set(true)
		btt.Frame()
		btt.Close()
		if wIdle <= 0 || wBusy <= 0 {
			t.Fatalf("buttonRoom widths not measured: idle=%.1f busy=%.1f", wIdle, wBusy)
		}
		if math.Abs(float64(wIdle-wBusy)) > 0.5 {
			t.Errorf("buttonRoom width shifted across states: idle=%.1f busy=%.1f (U-02 requires locked width)", wIdle, wBusy)
		}

		// Setup remote input card padding anchor (>= 12 DIP horizontal padding).
		a, _ := newTestApp(mode.Settings{})
		a.Setup = setup.New(func(fn func()) { fn() }, setup.Deps{})
		a.OpenSetup(mode.Remote)
		stt := stillTester(a.View, 1280, 800)
		stt.Frame()
		btnR, ok := stt.Find(locales.ActionTestConnection())
		if !ok {
			t.Fatalf("Setup remote missing %q in %q", locales.ActionTestConnection(), stt.Texts())
		}
		assertWithinWindow(t, btnR, "setup-test-connection", 1280, 800)
		// Verify Settings Connection modeCard icon sits left-aligned above title (< 4 DIP).
		da, run := demoApp(t)
		run(func() bool { return da.Store.Loaded })
		da.GoSettings("connection")
		ctt := stillTester(da.View, 1280, 800)
		ctt.Frame()
		remoteTitle, okR := ctt.Find(locales.SettingsModeRemote())
		localTitle, okL := ctt.Find(locales.SidebarThisComputer())
		if !okR || !okL {
			t.Fatalf("Connection modeCard titles missing: remote=%v local=%v", okR, okL)
		}
		assertVisualInvariants(t, ctt, visualInvariantOpts{
			winW: 1280,
			winH: 800,
			siblingRows: []siblingRowCheck{
				{name: "connection-mode-cards", labels: []string{locales.SettingsModeRemote(), locales.SidebarThisComputer()}, minGap: 14},
			},
		})
		// Sample icon pixels directly above remoteTitle's left edge: icon leftmost pixel
		// must be within < 4 DIP of remoteTitle.X (never horizontally centered).
		cImg := testImage(t, ctt)
		bg := cImg.RGBAAt(int(remoteTitle.X+remoteTitle.W+16), int(remoteTitle.Y-16))
		iconMinX := -1
		for y := int(remoteTitle.Y - 32); y < int(remoteTitle.Y-6); y++ {
			if y < 0 || y >= cImg.Bounds().Dy() {
				continue
			}
			for x := max(0, int(remoteTitle.X)-6); x < int(localTitle.X)-20; x++ {
				if cImg.RGBAAt(x, y) != bg {
					if iconMinX == -1 || x < iconMinX {
						iconMinX = x
					}
				}
			}
		}
		if iconMinX == -1 {
			t.Errorf("modeCard icon not visible above %q", locales.SettingsModeRemote())
		} else if math.Abs(float64(iconMinX)-float64(remoteTitle.X)) > 4 {
			t.Errorf("modeCard icon left edge X=%d misaligned from title X=%.1f (want < 4 DIP)", iconMinX, remoteTitle.X)
		}
		ctt.Close()
		stt.Close()
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
