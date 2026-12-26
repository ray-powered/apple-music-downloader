package ui

import (
	"fmt"
	"regexp"
	"strconv"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func TestHeroColorsAndBackdropKeepContrastAcrossBrightAndDarkCovers(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	bright := ParsePalette("ffffff", "121214", "161211", "414243", "454140")
	midGrey := ParsePalette("a4a0a0", "b4b4b4", "a8a8a8", "909090", "808080")
	yellow := ParsePalette("f5d042", "181508", "2b2610", "453e1e", "5e552c")
	dark := ParsePalette("2b2350", "f4eefc", "d9cff0", "c4b6e8", "b0a2d6")
	black := ParsePalette("000000", "ffffff", "dcdcdc", "b5b5b5", "909090")

	for _, tc := range []struct {
		name string
		pal  Palette
		k    *Tokens
	}{
		{"white cover in dark mode", bright, &DarkTokens},
		{"mid-grey cover with borderline text in dark mode", midGrey, &DarkTokens},
		{"yellow cover in dark mode", yellow, &DarkTokens},
		{"dark cover in dark mode", dark, &DarkTokens},
		{"black cover in dark mode", black, &DarkTokens},
		{"white cover in light mode", bright, &LightTokens},
		{"dark cover in light mode", dark, &LightTokens},
		{"black cover in light mode", black, &LightTokens},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc := heroColorsFor(tc.pal, tc.k)
			b := paletteBackdrop(tc.k, tc.pal, false)
			da := min(b.Strength*1.45, 1)
			lightBg := b.Ground.Mix(b.Light, b.Strength)
			deepBg := b.Ground.Mix(b.Deep, da)
			bothBg := lightBg.Mix(b.Deep, da)
			for _, bg := range []s.Color{b.Ground, lightBg, deepBg, bothBg} {
				if c := Contrast(hc.title, bg); c < 4.5 {
					t.Errorf("title contrast %.2f < 4.5 on %v", c, bg)
				}
				if c := Contrast(hc.meta, bg); c < 4.5 {
					t.Errorf("meta contrast %.2f < 4.5 on %v", c, bg)
				}
				if c := Contrast(bg.Mix(hc.meta, 0.8), bg); c < 4.5 {
					t.Errorf("stat label (0.8 alpha) contrast %.2f < 4.5 on %v", c, bg)
				}
				if c := Contrast(hc.label, bg); c < 4.5 {
					t.Errorf("label contrast %.2f < 4.5 on %v", c, bg)
				}
				if c := Contrast(bg.Mix(hc.ink, 0.92), bg.Mix(hc.title, 0.92)); c < 4.5 {
					t.Errorf("hovered artButton ink contrast %.2f < 4.5 on %v", c, bg)
				}
			}
			if c := Contrast(hc.ink, hc.title); c < 4.5 {
				t.Errorf("button ink contrast %.2f < 4.5 on title %v", c, hc.title)
			}
			if tc.k.Dark {
				for _, bg := range []s.Color{b.Ground, lightBg, deepBg, bothBg} {
					if c := Contrast(tc.k.Muted, bg); c < 4.5 {
						t.Errorf("muted control contrast %.2f < 4.5 on dark backdrop %v", c, bg)
					}
				}
			}
		})
	}

	// Dark covers in dark mode keep their catalog text colors untouched.
	hc := heroColorsFor(dark, &DarkTokens)
	if hc.title != dark.Text1 || hc.meta != dark.Text2 || hc.label != dark.Text3 {
		t.Errorf("dark cover catalog colors changed: got (%v, %v, %v), want (%v, %v, %v)",
			hc.title, hc.meta, hc.label, dark.Text1, dark.Text2, dark.Text3)
	}

	// Missing artwork palette (e.g. Apple Library album before SearchReady) must
	// keep the hero kicker on neutral foreground ink rather than flashing theme
	// accent blue and snapping to dark/light foreground when the palette arrives.
	for _, k := range []*Tokens{&LightTokens, &DarkTokens} {
		empty := heroColorsFor(Palette{}, k)
		if empty.label != k.Fg {
			t.Errorf("no-palette label (dark=%v) = %v, want neutral k.Fg %v (not k.Accent %v)",
				k.Dark, empty.label, k.Fg, k.Accent)
		}
		if c := Contrast(empty.label, k.Ground); c < 4.5 {
			t.Errorf("no-palette label contrast (dark=%v) = %.2f < 4.5", k.Dark, c)
		}
	}
}

func TestRenderedBrightAndDarkBackdropsStayReadable(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	bright := ParsePalette("ffffff", "121214", "161211", "414243", "454140")
	black := ParsePalette("000000", "ffffff", "dcdcdc", "b5b5b5", "909090")

	for _, tc := range []struct {
		name string
		pal  Palette
		k    *Tokens
	}{
		{"white cover in dark mode", bright, &DarkTokens},
		{"black cover in light mode", black, &LightTokens},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := paletteBackdrop(tc.k, tc.pal, false)
			hc := heroColorsFor(tc.pal, tc.k)
			tt := stillTester(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tc.k.Ground)).Children(func() { b.Show() })
			}, 1050, 420)
			tt.SetScale(1)
			tt.Frame()
			img := testImage(t, tt)

			// Sample across the back button (top-left), LightDisc, gap, and DeepDisc.
			for _, pt := range [][2]int{{40, 26}, {190, 50}, {380, 140}, {550, 140}, {750, 140}, {930, 100}} {
				px := img.RGBAAt(pt[0], pt[1])
				bg := s.RGB(px.R, px.G, px.B)
				if c := Contrast(hc.title, bg); c < 5.5 {
					t.Errorf("pixel (%d,%d) %v: title %v contrast %.2f < 5.5", pt[0], pt[1], bg, hc.title, c)
				}
				if c := Contrast(bg.Mix(hc.meta, 0.8), bg); c < 4.5 {
					t.Errorf("pixel (%d,%d) %v: stat label contrast %.2f < 4.5", pt[0], pt[1], bg, c)
				}
				if tc.k.Dark {
					if c := Contrast(tc.k.Muted, bg); c < 4.5 {
						t.Errorf("pixel (%d,%d) %v: muted %v contrast %.2f < 4.5", pt[0], pt[1], bg, tc.k.Muted, c)
					}
				}
			}
		})
	}
}

func TestSystemThemeFollowsDarkModeChanges(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(mode.DefaultSettings())
	a.Theme = ""
	// DefaultSettings().Theme is "system", which must follow OS / Tester dark
	// mode changes even after fadeScrollbars runs.
	if a.Settings.Theme != "system" {
		t.Fatalf("unexpected default Settings.Theme = %q, want system", a.Settings.Theme)
	}
	tt := stillTester(a.View, 1024, 640)
	tt.SetScale(1)

	pixelLum := func() float64 {
		img := testImage(t, tt)
		// Sample content ground near the bottom-right corner.
		px := img.RGBAAt(980, 600)
		return luminance(s.RGB(px.R, px.G, px.B))
	}

	tt.SetDark(true)
	if lum := pixelLum(); lum > 0.1 {
		t.Fatalf("system theme after SetDark(true) rendered light ground (lum=%.3f)", lum)
	}
	tt.SetDark(false)
	if lum := pixelLum(); lum < 0.7 {
		t.Fatalf("system theme after SetDark(false) rendered dark ground (lum=%.3f)", lum)
	}

	// Explicit override pins dark regardless of system light mode, and
	// clearing it returns to following system appearance.
	a.Theme = "dark"
	a.Sync()
	tt.Frame()
	if lum := pixelLum(); lum > 0.1 {
		t.Fatalf("explicit dark override rendered light ground (lum=%.3f)", lum)
	}
	a.Theme = ""
	a.Sync()
	tt.SetDark(false)
	if lum := pixelLum(); lum < 0.7 {
		t.Fatalf("returned to system theme after SetDark(false) rendered dark ground (lum=%.3f)", lum)
	}
}

var tokenFieldRE = regexp.MustCompile(`token:(\d+)`)

func lightDarkSlot(c s.Color) int {
	m := tokenFieldRE.FindStringSubmatch(fmt.Sprintf("%+v", c))
	if len(m) != 2 {
		return -1
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// TestLightDarkSlotsStayBoundedAcrossFlightsAndThemeSwitches verifies that
// adaptiveInk stays well below MyGo's 224-pair LightDark cap and that repeated
// album flights + theme flips never allocate new LightDark pairs per frame.
func TestLightDarkSlotsStayBoundedAcrossFlightsAndThemeSwitches(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// Verify adaptiveInk avoids style.Palette tokens (which dim on inactive
	// windows and mix as black) and uses LightDark pairs well under 224.
	if adaptiveInk.Accent.Token() != 0 || adaptiveInk.AccentSoft.Token() != 0 {
		t.Fatalf("adaptiveInk must not use style.Palette tokens (Accent.Token=%d, AccentSoft.Token=%d)",
			adaptiveInk.Accent.Token(), adaptiveInk.AccentSoft.Token())
	}
	if !adaptiveInk.Accent.Themed() || !adaptiveInk.Ground.Themed() || !adaptiveInk.TrackPressed.Themed() {
		t.Fatalf("adaptiveInk fields must be themed LightDark pairs")
	}

	probeBefore := s.LightDark(s.RGB(1, 2, 3), s.RGB(4, 5, 6))
	if !probeBefore.Themed() {
		t.Fatal("LightDark pair table already exhausted before test")
	}
	slotBefore := lightDarkSlot(probeBefore)

	a, run := demoApp(t)
	a.PageMotion = true
	run(func() bool { return a.Store.Loaded })
	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	a.Go(ScreenQueue)
	tt.Frame()
	if len(a.Store.Jobs) == 0 {
		t.Fatal("demoApp has no jobs")
	}
	jobID := a.Store.Jobs[0].ID

	// Run 50 flight + theme flip cycles exercising per-frame mixResolved paths.
	for i := range 50 {
		a.OpenJob(jobID)
		tt.Frame()
		tt.Advance(60 * time.Millisecond)
		tt.Frame()
		if i%2 == 0 {
			a.Theme = "light"
			a.Sync()
			tt.SetDark(false)
		} else {
			a.Theme = "dark"
			a.Sync()
			tt.SetDark(true)
		}
		tt.Advance(120 * time.Millisecond)
		tt.Frame()
		a.Back()
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
	}

	probeAfter := s.LightDark(s.RGB(7, 8, 9), s.RGB(10, 11, 12))
	if !probeAfter.Themed() {
		t.Fatal("LightDark 224-pair table exhausted after 50 flights + theme flips")
	}
	slotAfter := lightDarkSlot(probeAfter)
	if leaked := slotAfter - slotBefore - 1; leaked > 0 {
		t.Errorf("50 flights + theme flips allocated %d unexpected LightDark slots (before=%d after=%d)",
			leaked, slotBefore, slotAfter)
	}
}

// TestScrollbarFadeDoesNotCallSetTheme verifies that overlay scrollbar fade-out
// updates scroll containers without replacing the window theme or changing dark mode.
func TestScrollbarFadeDoesNotCallSetTheme(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	a.ScrollbarsAlways = false
	run(func() bool { return a.Store.Loaded })

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetReduceMotion(true)
	a.GoSettings("quality")
	tt.Frame()
	run(func() bool { return !a.Store.Server.Read.IsZero() && a.Store.Config.Values != nil })
	settleTester(tt)

	ctx := a.uiCtx()
	appliedBefore := a.appliedThemes[ctx]
	// Recompiling an identical palette replaces the window theme even when
	// the cache and dark-mode value are unchanged.
	before := ctx.Theme()
	dm := a.darkMemos[ctx]
	if dm == nil {
		t.Fatal("darkMemo not registered on View context")
	}
	darkBefore := dm.Peek()
	checkTheme := func() {
		t.Helper()
		if ctx.Theme() != before {
			t.Fatal("scrolling reapplied the window theme")
		}
		if dm.Peek() != darkBefore {
			t.Fatal("darkMemo flipped during scrolling")
		}
	}
	// Trigger scroll and advance through hold + full 250ms fade-out.
	tt.Scroll(ui.Point{X: 700, Y: 400}, 0, 80)
	tt.Frame()
	if a.sig.scrollAlpha.Peek() <= 0 {
		t.Errorf("expected scrollAlpha > 0 during scroll hold, got %.2f", a.sig.scrollAlpha.Peek())
	}
	checkTheme()
	for range 25 {
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
		checkTheme()
	}
	if a.sig.scrollAlpha.Peek() != 0 {
		t.Errorf("expected scrollAlpha to fade back to 0, got %.2f", a.sig.scrollAlpha.Peek())
	}
	if a.appliedThemes[ctx] != appliedBefore {
		t.Errorf("scrollbar fade mutated appliedThemes: before=%+v after=%+v", appliedBefore, a.appliedThemes[ctx])
	}
}

// TestLiveThemeSwitchPreservesFocusInputAndToggleAnimation verifies that
// flipping Dark <-> Light in place (Made == 0) keeps active text-input focus
// and typed content intact on Library, and lets an in-flight switch toggle
// keep animating even when flipped on the exact same tick as the theme change.
func TestLiveThemeSwitchPreservesFocusInputAndToggleAnimation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Library filter focus and typed text survive a live Dark -> Light switch.
	a, run := demoApp(t)
	run(func() bool { return a.Store.Loaded })
	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetReduceMotion(true)
	a.Go(ScreenLibrary)
	tt.Frame()
	run(func() bool { return a.Store.Library.AppleStatus == store.SearchReady })
	settleTester(tt)

	if err := tt.Click(locales.LibraryFilterAlbums()); err != nil {
		t.Fatalf("click library filter: %v", err)
	}
	tt.Type("Orch")
	tt.Frame()

	before := tt.Stats()
	a.Theme = "light"
	a.Sync()
	tt.SetDark(false)
	settleTester(tt)
	if made := tt.Stats().Made - before.Made; made != 0 {
		t.Errorf("Library live Dark->Light rebuilt %d nodes (want 0)", made)
	}

	// Continue typing immediately without re-clicking: focus must survive.
	tt.Type("ard")
	tt.Frame()
	if a.lib.filter != "Orchard" {
		t.Errorf("Library filter lost focus/text across theme switch: got %q want %q", a.lib.filter, "Orchard")
	}

	// 2. Switching Dark -> Light on the exact same Sync tick as toggling an
	// account switch must keep animating the switch (Made == 0, no snap).
	aa, att := accountsSettings([]client.Account{
		{ID: "a1", Name: "a@icloud.com", Region: "us", Position: 0, Default: true, Enabled: true, LibrarySync: false, AppleLibrary: true, State: client.AccountActive},
	})
	t.Cleanup(att.Close)
	att.SetScale(1)
	for range 15 {
		att.Advance(40 * time.Millisecond)
	}
	box, ok := att.Find("Auto-download for a@icloud.com · United States")
	if !ok {
		t.Fatalf("missing Library sync switch: %q", att.Texts())
	}
	x0, y0 := max(0, int(box.X)-4), max(0, int(box.Y)-4)
	x1, y1 := min(1280, int(box.X+box.W)+4), min(800, int(box.Y+box.H)+4)

	beforeAcc := att.Stats()
	aa.Theme = "light"
	aa.Store.Server.Accounts[0].LibrarySync = true
	aa.Sync()
	att.SetDark(false)
	if made := att.Stats().Made - beforeAcc.Made; made != 0 {
		t.Errorf("simultaneous toggle + theme switch rebuilt %d nodes (want 0)", made)
	}
	att.Advance(16 * time.Millisecond)
	img16 := cloneRGBAForTest(testImage(t, att))
	att.Advance(64 * time.Millisecond)
	img80 := cloneRGBAForTest(testImage(t, att))
	for range 15 {
		att.Advance(40 * time.Millisecond)
	}
	imgEnd := cloneRGBAForTest(testImage(t, att))
	mid := countRegionDiff(img16, img80, x0, x1, y0, y1)
	tail := countRegionDiff(img80, imgEnd, x0, x1, y0, y1)
	if mid == 0 || tail == 0 {
		t.Errorf("account toggle snapped on simultaneous theme switch: 16->80=%d 80->end=%d", mid, tail)
	}
}

func TestToggleMovesWithoutRelayout(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	on := ui.NewSignal(false)
	tt := ui.NewTester(func() { toggle("test", on, "Switch") }, 96, 48)
	defer tt.Close()
	tt.Advance(time.Second)
	for _, next := range []bool{true, false} {
		on.Set(next)
		tt.Frame()
		start := tt.Stats()
		tt.Advance(100 * time.Millisecond)
		end := tt.Stats()
		if end.Painted == start.Painted || end.Arranged > start.Arranged {
			t.Fatalf("thumb should move in paint, not snapped layout: %d paints, %d layouts", end.Painted-start.Painted, end.Arranged-start.Arranged)
		}
		tt.Advance(500 * time.Millisecond)
	}
}
