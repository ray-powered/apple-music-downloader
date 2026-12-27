//go:build !js

package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/playerstate"
	playerui "amdl/apps/desktop/internal/ui/player"
	"amdl/apps/desktop/locales"
)

func TestLyricWaitFadesAtTheRowAnchorAndHandsOff(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player, a.PageMotion = p, true
	p.Pane.Set(lyricsPane)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#101218"))).Children(func() {
			a.syncedLyrics(ui.NewAnimated(1, ui.Animation{}), func() string { return "" })
		})
	}, 490, 660)
	defer tt.Close()
	tt.SetScale(1)
	tt.Frame()
	// Sample beyond the short lyric, on its first baseline and far from
	// the old spinner. The wait must neither flash nor jump to full opacity.
	font, _, padY, anchor := playerui.LyricMetrics(ui.Size{Width: 490, Height: 660}, 1)
	sampleY := int(anchor + (font*1.32+2*padY)/2)
	probe := func() *image.RGBA { return captureForPixelCheck(t, tt, image.Rect(180, sampleY, 181, sampleY+1)) }
	blank := probe()
	tt.Advance(statusDelay / 2)
	early := probe()
	tt.Advance(statusDelay / 2)
	tt.Advance(55 * time.Millisecond)
	enter := probe()
	tt.Advance(time.Second)
	shown := probe()
	p.Lines.Set([]listening.Line{{Text: "One", At: time.Second}})
	tt.Frame()
	tt.Advance(55 * time.Millisecond)
	leaving := probe()
	tt.Advance(time.Second)
	lyric := probe()
	if _, ok := tt.Find("One"); !ok {
		t.Fatal("the real lyric did not replace the waiting rows")
	}
	p.Lines.Set(nil)
	tt.Frame()
	p.Lines.Set([]listening.Line{})
	tt.Advance(time.Second)
	empty := probe()
	if !tt.HasText(locales.PlayerNoLyrics()) || tt.HasText("One") {
		t.Fatal("a late waiting row obscured the empty result")
	}
	// A warm selection already has its lyrics, but the first sung word
	// can still be seconds away. No frame should wait for viewport tracking.
	p.Update(listening.Status{ID: "next"})
	p.Lines.Set([]listening.Line{{Text: "Intro", At: 5 * time.Second}})
	tt.Frame()
	row, ok := tt.Find("Intro")
	if !ok || row.W <= 0 || row.H <= 0 || tt.HasText(locales.PlayerNoLyrics()) {
		t.Fatalf("missing warm lyric on the first frame: %v", row)
	}
	t.Run("waiting-row-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		ink := func(img *image.RGBA) uint8 { return img.RGBAAt(180, sampleY).R }
		if ink(early) != ink(blank) {
			t.Error("loading indicator flashed during a short wait")
		}
		if ink(enter) <= ink(blank) || ink(enter) >= ink(shown) {
			t.Errorf("expected a fading lyric row, got %d → %d → %d", ink(blank), ink(enter), ink(shown))
		}
		if v := ink(leaving); v <= ink(blank) || v >= ink(shown) {
			t.Errorf("waiting row did not fade out over the lyric: %d", v)
		}
		if ink(lyric) != ink(blank) || ink(empty) != ink(blank) {
			t.Error("a late waiting row obscured the lyric or empty result")
		}
		im := testImage(t, tt)
		if regionDistinctPixels(im, row, im.RGBAAt(0, 0), 40) == 0 {
			t.Fatal("warm track painted a blank frame before the first timed line")
		}
	})
}

func TestNowPlayingLyricsBoundLayersAndKeepSeekTargets(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player = p
	lines := make([]listening.Line, 160)
	for i := range lines {
		lines[i] = listening.Line{Text: fmt.Sprintf("%d %s", i, strings.Repeat("歌", 4+i%5*7)), At: time.Duration(i+1) * time.Second}
	}
	st := listening.Status{ID: "101", Position: lines[40].At, Duration: 3 * time.Minute}
	p.Update(st)
	p.Lines.Set(lines)
	var seek float64
	p.Send = func(action string, value float64) {
		if action == "seek" {
			seek = value
		}
	}
	var travel *ui.Animated
	tt := ui.NewTester(func() {
		travel = ui.NewAnimated(0, ui.Animation{})
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#101218"))).Children(func() {
			a.syncedLyrics(travel, func() string { return "" })
		})
	}, 490, 660)
	defer tt.Close()
	tt.SetScale(1)
	peak := 0
	// Reverse a partial opening, then seek while the lines are wrapping.
	for _, progress := range []float32{0, .2, .1, .35, .65, 1, 1, 1} {
		before := tt.Stats()
		if progress == .1 {
			st.Position = lines[83].At
			p.Update(st)
		}
		travel.Jump(progress)
		tt.Frame()
		peak = max(peak, tt.Stats().Layers-before.Layers)
	}
	// On slow or coverage-instrumented runners, prepareLyricFaces' per-frame
	// shaping budget can need extra OnFrame turns after travel reaches 1 to
	// finish shaping all 160 lines before the lyric pane mounts.
	for range 120 {
		if _, ok := tt.Find(lines[83].Text); ok {
			break
		}
		before := tt.Stats()
		tt.Frame()
		peak = max(peak, tt.Stats().Layers-before.Layers)
	}
	// A 660 DIP pane fits at most eleven single-line rows. Even allowing
	// for overscan and effects, faraway stanzas must not allocate layers.
	if peak > 32 {
		t.Errorf("built %d layers for one viewport of %d lyrics", peak, len(lines))
	}
	if r, ok := tt.Find(lines[83].Text); !ok || abs32(r.Y-660*.37) > 3 {
		t.Fatalf("seek during opening was lost: %v", r)
	}
	for _, i := range []int{84, 153, 1} {
		st.Position = lines[i].At
		p.Update(st)
		tt.Advance(time.Second)
		r, ok := tt.Find(lines[i].Text)
		if !ok || abs32(r.Y-660*.37) > 3 {
			t.Fatalf("line %d missed its anchor after scrolling: %v", i, r)
		}
		tt.ClickAt(r.Center())
		if seek != st.Position.Seconds() {
			t.Fatalf("clicked line %d, sought to %.2f", i, seek)
		}
	}
	// Scroll far away from the timed line. That row must have actual ink
	// as well as a hit target while the user is browsing.
	target := lines[52]
	far, ok := tt.Find(target.Text)
	if !ok || far.Center().Y <= 660 {
		t.Fatalf("expected a lyric below the viewport before manual scroll: %v", far)
	}
	center := ui.Point{X: 245, Y: 330}
	tt.Scroll(center, 0, far.Center().Y-center.Y)
	tt.Advance(500 * time.Millisecond)
	r, ok := tt.Find(target.Text)
	if !ok || abs32(r.Center().Y-center.Y) > 5 {
		t.Fatalf("scrolled lyric not centered: %v", r)
	}
	t.Run("scrolled-lyric-pixels", func(t *testing.T) {
		img := testImage(t, tt)
		if regionDistinctPixels(img, r, img.RGBAAt(0, 0), 40) == 0 {
			t.Fatalf("scrolled lyric not visible: %v", r)
		}
	})
	tt.ClickAt(r.Center())
	if seek != target.At.Seconds() {
		t.Fatalf("manual scroll sought to %.2f", seek)
	}
}

func TestNowPlayingHiDPILyricSeek(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, scale := range []float32{1.25, 1.5} {
		a, _ := newTestApp(remoteSettings())
		a.Screen = ScreenHome
		a.Settings.LyricDetail = "translation"
		p := NewPlayback()
		a.Player = p
		p.Available.Set(true)
		p.Begin([]listening.Track{{ID: "101", Title: "Title"}}, listening.Start{})
		p.Update(listening.Status{ID: "101", Position: time.Second, Duration: time.Minute})
		p.Lines.Set([]listening.Line{{Text: "First", At: time.Second}, {Text: "Second", Translation: "第二句", At: 3250 * time.Millisecond}})
		var command listening.Command
		p.Send = func(action string, value float64) {
			command = listening.Command{Action: action, Value: value}
		}
		tt := ui.NewTester(a.View, 2560/scale, 1440/scale)
		tt.SetScale(scale)
		tt.Frame()
		if err := tt.Click(locales.PlayerNow()); err != nil {
			t.Fatal(err)
		}
		for range 4 {
			tt.Frame()
		}
		seek, ok := tt.Find(locales.PlayerSeek())
		row, found := tt.Find("Second")
		if !ok || !found || seek.W < 450 || seek.X+seek.W >= row.X || row.H < 60 {
			t.Fatalf("scale %.2f: deck %v, lyric %v", scale, seek, row)
		}
		first, ok := tt.Find("First")
		if !ok || row.H <= first.H {
			t.Fatal("the translated row should grow without reserving space under other lines")
		}
		tt.ClickAt(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H*.75})
		if command.Action != "seek" || command.Value != 3.25 {
			t.Fatalf("scale %.2f: lyric seek %v", scale, command)
		}
	}
}

func TestNowPlayingLyricDetailReflowsInPlace(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	p := NewPlayback()
	a.Player = p
	const current = 63
	lines := make([]listening.Line, 90)
	for i := range lines {
		lines[i] = listening.Line{Text: fmt.Sprintf("Verse %d", i), At: time.Duration(i+1) * time.Second, Pronunciation: "reading", Translation: strings.Repeat("translation ", 7)}
	}
	p.Update(listening.Status{ID: "1", Position: lines[current].At})
	p.Lines.Set(lines)
	detail := ui.NewSignal("")
	tt := ui.NewTester(func() {
		a.syncedLyrics(ui.NewAnimated(1, ui.Animation{}), detail.Get)
	}, 390, 580)
	defer tt.Close()
	tt.SetScale(1.5)
	tt.Advance(time.Second)
	row := func(i int) ui.Rect {
		t.Helper()
		r, ok := tt.Find(lines[i].Text)
		if !ok {
			t.Fatalf("lost lyric %d", i)
		}
		return r
	}
	base := row(current)
	for _, choice := range []string{"pronunciation", "translation", ""} {
		start := row(current + 1).Y
		detail.Set(choice)
		var middle float32
		for frame := range 28 {
			tt.Frame()
			if dy := row(current).Y - base.Y; abs32(dy) > 1 {
				t.Fatalf("switch to %q displaced the singing line by %.2f", choice, dy)
			}
			if frame == 5 {
				middle = row(current + 1).Y
			}
		}
		end := row(current + 1).Y
		if middle <= min(start, end) || middle >= max(start, end) {
			t.Errorf("switch to %q jumped from %.1f to %.1f via %.1f", choice, start, end, middle)
		}
	}
	// Browsing a different verse must not be cancelled by a language change.
	const other = 74
	tt.Scroll(ui.Point{X: 120, Y: 300}, 0, row(other).Y-base.Y)
	tt.Advance(550 * time.Millisecond)
	before := row(other)
	detail.Set("pronunciation")
	tt.Advance(480 * time.Millisecond)
	if r := row(other); abs32(r.Y-before.Y) > 2 || r.Y < 0 || r.Y > 500 {
		t.Fatalf("lost the browsed verse: %v -> %v", before, r)
	}
}

func TestPlaybackPaneReopensAtBrowsedVerse(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen, a.PageMotion = ScreenHome, true
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "1", Title: "Song"}}, listening.Start{})
	p.Update(listening.Status{ID: "1", Position: time.Second, Duration: time.Minute})
	var lines []listening.Line
	for i := range 36 {
		lines = append(lines, listening.Line{Text: fmt.Sprintf("Verse %d", i), At: time.Duration(i+1) * time.Second})
	}
	p.Lines.Set(lines)
	p.Expanded.Set(true)
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Advance(time.Second)
	point := ui.Point{X: 910, Y: 360}
	r, _ := tt.Find(lines[15].Text)
	tt.Scroll(point, 0, r.Center().Y-point.Y)
	tt.Advance(400 * time.Millisecond)
	r, _ = tt.Find(lines[15].Text)
	if abs32(r.Center().Y-point.Y) > 4 {
		t.Fatalf("scroll failed: %v", r)
	}
	for _, pane := range []playerPane{closedPane, queuePane, lyricsPane} {
		p.Pane.Set(pane)
		tt.Advance(130 * time.Millisecond)
		if _, ok := tt.Find(lines[15].Text); pane == queuePane && ok {
			t.Fatal("opening the queue from a centered cover brought back the lyrics")
		}
		tt.Advance(380 * time.Millisecond)
	}
	if now, ok := tt.Find(lines[15].Text); !ok || abs32(r.Y-now.Y) > 1 {
		t.Fatalf("reopening rebuilt the lyric pane and reset scrolling: %v -> %v", r, now)
	}
}

// The layout and hit boxes can stay perfectly still while the renderer
// rounds the scroll distance and the text origin in opposite directions.
func TestNowPlayingLyricDetailKeepsSungPixelsStill(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	p := NewPlayback()
	a.Player = p
	const current = 23
	lines := make([]listening.Line, 36)
	for i := range lines {
		lines[i] = listening.Line{Text: fmt.Sprintf("Lyric %d", i), At: time.Duration(i+1) * time.Second, Translation: "Translation"}
	}
	p.Update(listening.Status{ID: "1", Position: lines[current].At})
	p.Lines.Set(lines)
	detail := ui.NewSignal("")
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(0, 0, 0))).Children(func() {
			a.syncedLyrics(ui.NewAnimated(1, ui.Animation{}), detail.Get)
		})
	}, 236, 320)
	defer tt.Close()
	tt.Advance(time.Second)
	ink := func() [3]int {
		t.Helper()
		im := testImage(t, tt)
		var top [3]int
		for i := range top {
			r, ok := tt.Find(lines[current+i-1].Text)
			if !ok {
				t.Fatalf("row %d missing", i)
			}
			for y := int(r.Y); y < int(r.Y)+30 && top[i] == 0; y++ {
				for x := 0; x < im.Bounds().Dx()/2; x++ {
					if im.RGBAAt(x, y).R > 90 {
						top[i] = y
						break
					}
				}
			}
			if top[i] == 0 {
				t.Fatalf("no ink for row %d at %v", i, r)
			}
		}
		return top
	}
	prev := ink()
	for _, choice := range []string{"translation", ""} {
		detail.Set(choice)
		dir := 1
		if choice == "" {
			dir = -1
		}
		for frame := range 24 {
			tt.Frame()
			now := ink()
			if now[1] != prev[1] || (now[0]-prev[0])*dir > 0 || (now[2]-prev[2])*dir < 0 {
				t.Fatalf("choice %q, frame %d: lyric pixels moved back %v -> %v", choice, frame, prev, now)
			}
			prev = now
		}
	}
}

// An edge that is sharp in one pane must be fading out of focus before
// the matching area of the other pane becomes legible.
func TestPlaybackPaneSwitchSeparatesSharpEdges(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	a.Player = NewPlayback()
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(80), s.Height(60), s.Background(s.RGB(0, 0, 0))).Children(func() {
			for i, kind := range []playerPane{lyricsPane, queuePane} {
				a.deckPane(kind, func() float32 { return 1 }, func() {
					ui.Box().Style(s.Width(2), s.Height(24), s.MarginLeft(20+float32(i)*30), s.Background(playerui.DeckWhite))
				})
			}
		})
	}, 80, 60)
	defer tt.Close()
	tt.Frame()
	for _, kind := range []playerPane{queuePane, lyricsPane} {
		a.Player.Pane.Set(kind)
		for frame := range 22 {
			tt.Frame()
			im := testImage(t, tt)
			edge := func(x int) int { return int(im.RGBAAt(x, 30).R) - int(im.RGBAAt(x-1, 30).R) }
			l, r := edge(20), edge(50)
			if min(l, r) > 50 {
				t.Fatalf("both panes have sharp edges at frame %d (%d and %d)", frame, l, r)
			}
			if frame == 21 && (kind == queuePane && r < 250 || kind == lyricsPane && l < 250) {
				t.Fatalf("pane %v never settled: %d and %d", kind, l, r)
			}
		}
	}
}

// A subpixel error in the focus row can put the secondary baseline on
// different sides of CoreText's physical-pixel boundary from frame to frame.
func TestNowPlayingLyricTranslationHasStableAnchor(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	p := NewPlayback()
	a.Player = p
	const current = 23
	lines := make([]listening.Line, 74)
	for i := range lines {
		lines[i] = listening.Line{Text: fmt.Sprintf("Lyric %d", i), At: time.Duration(i+1) * time.Second, Translation: "Translation", Pronunciation: "Pronunciation"}
	}
	p.Update(listening.Status{ID: "1", Position: lines[current].At})
	p.Lines.Set(lines)
	detail := ui.NewSignal("")
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { a.syncedLyrics(ui.NewAnimated(1, ui.Animation{}), detail.Get) })
	}, 568, 720)
	defer tt.Close()
	tt.SetScale(2)
	tt.Advance(time.Second)
	row := func() float32 {
		t.Helper()
		r, ok := tt.Find(lines[current].Text)
		if !ok {
			t.Fatal("focus row is missing")
		}
		return r.Y
	}
	top := row()
	for _, choice := range []string{"translation", "", "pronunciation", "translation", ""} {
		detail.Set(choice)
		for frame := range 22 {
			tt.Frame()
			if y := row(); y != top {
				t.Fatalf("choice %q frame %d: focus drifted from %.6f to %.6f DIP", choice, frame, top, y)
			}
		}
	}
}

func TestLyricMetricsAndLiveSizeScaling(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	// Keep host load out of the lyric shaper's time budget. The three
	// rows must still resize and keep their anchor in a single UI frame.
	synctest.Test(t, testLyricMetricsAndLiveSizeScaling)
}

func testLyricMetricsAndLiveSizeScaling(t *testing.T) {
	// Reference 1381x834 window lyric pane (587x714 DIP) matches Apple Music's
	// ~37 DIP glyph size and generous row pitch, while large/xlarge presets
	// still scale cleanly on fullscreen viewports above the 48 DIP base cap.
	stdFont, padX, padY, _ := playerui.LyricMetrics(ui.Size{Width: 587, Height: 714}, playerui.LyricSizeScale(mode.LyricSizeStandard))
	if stdFont < 36.5 || stdFont > 38.0 {
		t.Fatalf("standard lyric font at 587x714 = %.2f, want ~37.1 DIP", stdFont)
	}
	if padY <= padX {
		t.Fatalf("expected vertical lyric padding > horizontal padding, got padX=%.2f padY=%.2f", padX, padY)
	}
	fullStd, _, _, _ := playerui.LyricMetrics(ui.Size{Width: 768, Height: 960}, playerui.LyricSizeScale(mode.LyricSizeStandard))
	fullLarge, _, _, _ := playerui.LyricMetrics(ui.Size{Width: 768, Height: 960}, playerui.LyricSizeScale(mode.LyricSizeLarge))
	fullXL, _, _, _ := playerui.LyricMetrics(ui.Size{Width: 768, Height: 960}, playerui.LyricSizeScale(mode.LyricSizeExtraLarge))
	if !(fullStd < fullLarge && fullLarge < fullXL) {
		t.Fatalf("fullscreen lyric presets did not scale strictly upward: std=%.1f large=%.1f xlarge=%.1f", fullStd, fullLarge, fullXL)
	}

	// Switching LyricSize through changePlayback resizes live lyrics immediately
	// without losing the active verse anchor or invoking audio reconfiguration.
	a, act := newTestApp(remoteSettings())
	a.Act = applyingActions{fakeActions: act, app: a}
	p := NewPlayback()
	reconfigured := 0
	p.Configure = func(playerstate.AudioPreferences) { reconfigured++ }
	a.Player = p
	lines := []listening.Line{
		{Text: "Line 0", At: time.Second},
		{Text: "Line 1", At: 3 * time.Second},
		{Text: "Line 2", At: 5 * time.Second},
	}
	p.Update(listening.Status{ID: "1", Position: 3 * time.Second, Duration: time.Minute})
	p.Lines.Set(lines)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			a.syncedLyrics(ui.NewAnimated(1, ui.Animation{}), func() string { return "" })
		})
	}, 587, 714)
	defer tt.Close()
	tt.Frame()

	rowHeight := func(preset string) ui.Rect {
		t.Helper()
		a.changePlayback(func(s *mode.Settings) { s.LyricSize = preset })
		tt.Frame()
		r, ok := tt.Find("Line 1")
		if !ok {
			t.Fatalf("active line missing for preset %q", preset)
		}
		if abs32(r.Y-714*.37) > 3 {
			t.Fatalf("preset %q displaced active line anchor: %v", preset, r)
		}
		return r
	}
	rSmall := rowHeight("60")
	rStd := rowHeight(mode.LyricSizeStandard)
	rCustom := rowHeight("108")
	rLarge := rowHeight(mode.LyricSizeLarge)
	rXL := rowHeight("160")
	if !(rSmall.H < rStd.H && rStd.H < rCustom.H && rCustom.H < rLarge.H && rLarge.H < rXL.H) {
		t.Fatalf("expected strictly increasing row heights across lyric sizes: 60%%=%.1f 100%%=%.1f 108%%=%.1f 115%%=%.1f 160%%=%.1f", rSmall.H, rStd.H, rCustom.H, rLarge.H, rXL.H)
	}
	if reconfigured != 0 {
		t.Fatalf("changing LyricSize unexpectedly triggered audio Configure %d times", reconfigured)
	}
}
