package ui

import (
	"fmt"
	"image"
	"testing"
	"time"

	"github.com/SyngUp/amcore-hiro-go/lyrics"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	playerui "amdl/apps/desktop/internal/ui/player"
	spatialui "amdl/apps/desktop/internal/ui/spatial"
)

func TestLyricPrebakedBlurBakesOnceAndProgressesSmoothly(t *testing.T) {
	ui.TakeTurn(t)
	prevForce := spatialui.LyricForcePrebakedForTest
	spatialui.LyricForcePrebakedForTest = true
	t.Cleanup(func() { spatialui.LyricForcePrebakedForTest = prevForce })

	line := listening.Line{
		At:          0,
		Text:        "Invincible smile lights up the stage",
		Translation: "Storming the media with an invincible smile",
		Sung:        true,
		Words: []lyrics.Word{
			{Start: 0, End: 500 * time.Millisecond, Text: "Invincible "},
			{Start: 500 * time.Millisecond, End: 1100 * time.Millisecond, Text: "smile "},
			{Start: 1100 * time.Millisecond, End: 1800 * time.Millisecond, Text: "lights up the stage"},
		},
	}
	var face lyricFace
	rb := &lyricRowBlur{}
	sigmaSig := ui.NewSignal(float32(0))
	opSig := ui.NewSignal(float32(1))
	transSig := ui.NewSignal(float32(0))

	const w, h = 540, 150
	tt := ui.NewTester(func() {
		if face.Layout == nil {
			face = playerui.ShapeLyric(line, 34, 480)
		}
		box := ui.Box().Style(s.Width(w), s.Height(h)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, s.Hex("#000000"), 0)
			m := lyricMix{Translation: transSig.Peek()}
			// Simulate live animated row container height during 300ms translation expand.
			textRect := ui.Rect{X: 30, Y: 24, W: 480, H: face.Height(m)}
			playerui.PaintDepth(rb, p, textRect, face, m, sigmaSig.Peek(), opSig.Peek())
		})
		ui.Effect(func() {
			_ = sigmaSig.Get()
			_ = opSig.Get()
			_ = transSig.Get()
			box.Repaint()
		})
	}, w, h)
	defer tt.Close()
	tt.SetScale(1)

	litPixels := func(img *image.RGBA, minLuma uint8) int {
		n := 0
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i] >= minLuma {
				n++
			}
		}
		return n
	}

	// 1. Sharp text at sigma=0 triggers zero bakes.
	tt.Frame()
	if rb.Main.Bakes != 0 {
		t.Fatalf("expected 0 bakes at sigma=0, got %d", rb.Main.Bakes)
	}
	t.Run("sharp-pixels", func(t *testing.T) {
		if got := litPixels(testImage(t, tt), 20); got < 100 {
			t.Fatalf("expected visible sharp glyph pixels, got %d", got)
		}
	})

	// 2. Animating across all 3 blur tiers (d=1..5) bakes the main pyramid
	// exactly once and spreads ink smoothly without blank frames.
	var prevSpread int
	for _, tc := range []struct {
		sigma float32
		op    float32
	}{
		{0.3, 0.85},
		{0.9, 0.75},
		{1.8, 0.65},
		{3.2, 0.55},
	} {
		sigmaSig.Set(tc.sigma)
		opSig.Set(tc.op)
		tt.Frame()
		if rb.Main.Bakes != 1 {
			t.Fatalf("at sigma=%.1f expected exactly 1 main bake, got %d", tc.sigma, rb.Main.Bakes)
		}
		t.Run(fmt.Sprintf("blur-%.1f-pixels", tc.sigma), func(t *testing.T) {
			spread := litPixels(testImage(t, tt), 8)
			if spread < 100 {
				t.Fatalf("at sigma=%.1f got near-blank frame (%d lit pixels)", tc.sigma, spread)
			}
			if tc.sigma > 0.3 && spread < prevSpread-50 {
				t.Fatalf("at sigma=%.1f blur spread regressed: %d < %d", tc.sigma, spread, prevSpread)
			}
			prevSpread = spread
		})
	}

	// 3. Animating translation expansion 0 -> 1 with live animated container
	// height must NEVER rebake the main pyramid, bakes the extra pyramid once
	// when weight crosses 0.5, and fades the secondary line in smoothly.
	regionLumaSum := func(img *image.RGBA, y0, y1 int) int64 {
		var sum int64
		for y := y0; y < y1 && y < img.Bounds().Dy(); y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				sum += int64(img.RGBAAt(x, y).R)
			}
		}
		return sum
	}
	extraTop := int(24 + face.Layout.Height + face.Font*.08)
	for _, weight := range []float32{0.15, 0.35, 0.50} {
		transSig.Set(weight)
		tt.Frame()
		if rb.Main.Bakes != 1 || rb.Extra.Bakes != 0 {
			t.Fatalf("at weight=%.2f expected main=1 extra=0 bakes, got main=%d extra=%d", weight, rb.Main.Bakes, rb.Extra.Bakes)
		}
	}
	transSig.Set(0.65)
	tt.Frame()
	if rb.Main.Bakes != 1 || rb.Extra.Bakes != 1 {
		t.Fatalf("at weight=0.65 expected main=1 extra=1 bakes, got main=%d extra=%d", rb.Main.Bakes, rb.Extra.Bakes)
	}
	midExtra := captureFrameForPixelCheck(t, tt)
	transSig.Set(1.0)
	tt.Frame()
	if rb.Main.Bakes != 1 || rb.Extra.Bakes != 1 {
		t.Fatalf("at weight=1.0 expected main=1 extra=1 bakes, got main=%d extra=%d", rb.Main.Bakes, rb.Extra.Bakes)
	}
	t.Run("translation-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		midExtraLuma := regionLumaSum(midExtra, extraTop, h)
		fullExtraLuma := regionLumaSum(testImage(t, tt), extraTop, h)
		if fullExtraLuma <= midExtraLuma {
			t.Fatalf("expected smooth translation fade-in (luma at 1.0 > luma at 0.65), got %d <= %d", fullExtraLuma, midExtraLuma)
		}
	})

	// 3b. Changing display scale (1x -> 2x) keeps the 1x DIP pyramid cached
	// with zero rebakes (avoids MyGo's 2x Canvas.Draw glyph-drop bug and keeps
	// Wasm VRAM constant).
	tt.SetScale(2)
	tt.Frame()
	if rb.Main.Bakes != 1 {
		t.Fatalf("expected 1 main bake across scale change 1x->2x, got %d", rb.Main.Bakes)
	}

	// 4. Active syllable halo clips sharp glyphs into a single native Blur
	// layer on both Desktop and Wasm so unsung text ahead never leaks into the
	// bloom and overlapping 350ms tail syllables never double-stack seams.
	t.Run("halo-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		haloTT := ui.NewTester(func() {
			ui.Box().Style(s.Width(w), s.Height(h), s.Background(s.Hex("#000000"))).Children(func() {
				row := ui.Box().Style(s.Position(s.Absolute), s.Left(30), s.Top(24), s.Width(480), s.Height(face.Layout.Height))
				row.Blur(float64(face.Font * .18))
				row.Children(func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
						face.Paint(p, r, 750*time.Millisecond, 1, 1, true)
					})
				})
			})
		}, w, h)
		defer haloTT.Close()
		haloTT.SetScale(1)
		haloTT.Frame()
		haloImg := testImage(t, haloTT)
		if got := litPixels(haloImg, 12); got < 80 {
			t.Fatalf("expected visible native Gaussian syllable halo pixels, got %d", got)
		}
		// Far ahead of the 750ms frontier (well into "lights up the stage" starting
		// at 1100ms), zero unsung-text bloom may appear.
		var unsungLit int
		unsungStartX := int(30 + face.Spans[2].Box.X + 40)
		if unsungStartX < 0 || unsungStartX >= w {
			t.Fatalf("empty unsung region at x=%d, width=%d", unsungStartX, w)
		}
		for y := 0; y < h; y++ {
			for x := unsungStartX; x < w; x++ {
				if haloImg.RGBAAt(x, y).R >= 6 {
					unsungLit++
				}
			}
		}
		if unsungLit != 0 {
			t.Fatalf("expected zero bloom ahead of sung frontier (x>=%d), got %d lit pixels", unsungStartX, unsungLit)
		}
	})

	// 5. On pure CPU software fallback (!paint.Accelerated()), paintDepth
	// degrades cleanly to crisp text with zero shader bakes.
	spatialui.LyricForcePrebakedForTest = false
	cpuRB := &lyricRowBlur{}
	cpuTT := ui.NewTester(func() {
		ui.Box().Style(s.Width(w), s.Height(h)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, s.Hex("#000000"), 0)
			textRect := ui.Rect{X: 30, Y: 24, W: 480, H: face.Layout.Height}
			playerui.PaintDepth(cpuRB, p, textRect, face, lyricMix{}, 2.5, 0.7)
		})
	}, w, h)
	defer cpuTT.Close()
	cpuTT.SetScale(1)
	cpuTT.Frame()
	if cpuRB.Main.Bakes != 0 || cpuRB.Extra.Bakes != 0 {
		t.Fatalf("expected 0 shader bakes on unaccelerated CPU painter, got main=%d extra=%d", cpuRB.Main.Bakes, cpuRB.Extra.Bakes)
	}
	t.Run("fallback-pixels", func(t *testing.T) {
		if got := litPixels(testImage(t, cpuTT), 20); got < 100 {
			t.Fatalf("expected crisp fallback text on unaccelerated CPU painter, got %d", got)
		}
	})
}

// TestLyricHoverTransitionHasNoBrightnessDipOrSnap reproduces the hover-unblur
// flash where Source-Over double-drawing sharp text and blur1 dipped combined
// opacity to ~0.75 before snapping back to 1.0 at the sigma cutoff.
func TestLyricHoverTransitionHasNoBrightnessDipOrSnap(t *testing.T) {
	ui.TakeTurn(t)
	prevForce := spatialui.LyricForcePrebakedForTest
	spatialui.LyricForcePrebakedForTest = true
	t.Cleanup(func() { spatialui.LyricForcePrebakedForTest = prevForce })

	line := listening.Line{At: 0, Text: "Hovering this blurred line stays bright"}
	var face lyricFace
	rb := &lyricRowBlur{}
	sigmaSig := ui.NewSignal(float32(1.2))

	const w, h = 560, 110
	tt := ui.NewTester(func() {
		if face.Layout == nil {
			face = playerui.ShapeLyric(line, 36, 500)
		}
		box := ui.Box().Style(s.Width(w), s.Height(h)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, s.Hex("#000000"), 0)
			textRect := ui.Rect{X: 30, Y: 28, W: 500, H: face.Layout.Height}
			playerui.PaintDepth(rb, p, textRect, face, lyricMix{}, sigmaSig.Peek(), 1.0)
		})
		ui.Effect(func() {
			_ = sigmaSig.Get()
			box.Repaint()
		})
	}, w, h)
	defer tt.Close()
	tt.SetScale(1)

	peakLuma := func(img *image.RGBA) int {
		mx := 0
		for i := 0; i < len(img.Pix); i += 4 {
			if int(img.Pix[i]) > mx {
				mx = int(img.Pix[i])
			}
		}
		return mx
	}

	// Sweep sigma smoothly from 0.60 down to 0.00 in 0.02 DIP steps at alpha=1.0,
	// mirroring a hovered lyric row transitioning from blurred to sharp.
	prevPeak := 0
	for step := 30; step >= 0; step-- {
		sig := float32(step) * 0.02
		sigmaSig.Set(sig)
		tt.Frame()
		peak := peakLuma(testImage(t, tt))
		if step < 30 {
			// Peak glyph luminance must never dip below the previous (more blurred)
			// frame as the line sharpens toward sigma=0, nor snap abruptly (>12/255).
			if peak < prevPeak-8 {
				t.Fatalf("brightness dipped while sharpening at sigma=%.2f: peak %d < prev %d", sig, peak, prevPeak)
			}
			if peak-prevPeak > 14 {
				t.Fatalf("brightness snapped abruptly at sigma=%.2f: peak %d vs prev %d (+%d)", sig, peak, prevPeak, peak-prevPeak)
			}
		}
		prevPeak = peak
	}
	if prevPeak < 250 {
		t.Fatalf("expected full-white sharp glyph at sigma=0, got peak=%d", prevPeak)
	}
}
