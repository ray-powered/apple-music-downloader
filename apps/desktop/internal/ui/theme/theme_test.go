package theme

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestPanelNowGradientContrastAcrossBrightAndDarkCovers(t *testing.T) {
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
			light, deep := BackdropColors(tc.k.Raise, tc.pal.Bg, 0.55, s.Hex("#05104b"), 0.6, 0.55, tc.k.Dark, false)
			topBg, botBg := tc.k.Raise.Mix(light, 0.55), tc.k.Raise.Mix(deep, 0.55)
			t1 := ReadableOn(tc.pal.Text1, tc.k, tc.k.Raise, topBg, botBg)
			t2 := ReadableOn(tc.pal.Text2, tc.k, tc.k.Raise, topBg, botBg)
			for _, bg := range []s.Color{tc.k.Raise, topBg, botBg} {
				if c := Contrast(t1, bg); c < 4.5 {
					t.Errorf("panel title contrast %.2f < 4.5 on %v", c, bg)
				}
				if c := Contrast(t2, bg); c < 4.5 {
					t.Errorf("panel meta contrast %.2f < 4.5 on %v", c, bg)
				}
			}
		})
	}
}

func TestTranslucentTextAndTransparentBackdrop(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	// Translucent light text that fails 4.5:1 once composited over the dark ground
	// must fall back to the theme's opaque foreground color.
	faint := DarkTokens.Fg.Alpha(0.35)
	if got := ReadableOn(faint, &DarkTokens, DarkTokens.Ground); got != DarkTokens.Fg {
		t.Errorf("translucent fg %v returned %v, want opaque fallback %v", faint, got, DarkTokens.Fg)
	}

	// Transparent background stays transparent instead of interpolating a glow.
	light, deep := BackdropColors(DarkTokens.Ground, s.Transparent, 0.55, s.Hex("#05081f"), 0.65, 0.8, true, true)
	if light.A != 0 || deep.A != 0 {
		t.Errorf("transparent backdrop turned visible: light=%v deep=%v", light, deep)
	}
}
