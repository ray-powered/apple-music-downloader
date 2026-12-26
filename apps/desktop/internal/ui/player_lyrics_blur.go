package ui

import (
	"runtime"

	"github.com/egoist/mygo/ui"

	spatialui "amdl/apps/desktop/internal/ui/spatial"
)

func useNativeLyricBlur() bool {
	return runtime.GOOS != "js" && !spatialui.LyricForcePrebakedForTest
}

// paintDepth renders an inactive lyric row with true pre-baked Gaussian blur
// matching live animated sigma and rowOpacity, using zero per-frame blur FBOs
// and avoiding opacity-group margin clipping on blurred edges.
func paintDepth(rb *lyricRowBlur, paint *ui.Painter, r ui.Rect, f lyricFace, m lyricMix, sigma, rowOpacity float32) {
	if rowOpacity <= 0.004 {
		return
	}
	if sigma <= 0.005 || !spatialui.UsePrebakedLyricShader(paint) {
		paintSharpLyricRow(paint, r, f, m, rowOpacity)
		return
	}
	extraY := r.Y + f.layout.Height + f.font*.08
	if f.pronunciation != nil && m.pronunciation > 0.5 {
		rb.Extra.Paint(paint, r.X, extraY, f.pronunciation, f.font, sigma, .78*(2*m.pronunciation-1)*rowOpacity, 1)
	}
	if f.translation != nil && m.translation > 0.5 {
		rb.Extra.Paint(paint, r.X, extraY, f.translation, f.font, sigma, .78*(2*m.translation-1)*rowOpacity, 2)
	}
	rb.Main.Paint(paint, r.X, r.Y, f.layout, f.font, sigma, rowOpacity, 0)
}

func paintSharpLyricRow(paint *ui.Painter, r ui.Rect, f lyricFace, m lyricMix, alpha float32) {
	if alpha <= 0.004 {
		return
	}
	drawExtra := func(layout *ui.TextLayout, weight float32) {
		if layout == nil || weight <= .5 {
			return
		}
		y := r.Y + f.layout.Height + f.font*.08
		paint.Text(layout, r.X, y, deckWhite.Alpha(.78*(2*weight-1)*alpha))
	}
	drawExtra(f.pronunciation, m.pronunciation)
	drawExtra(f.translation, m.translation)
	paint.Text(f.layout, r.X, r.Y, deckWhite.Alpha(alpha))
}
