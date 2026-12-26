package player

import (
	"runtime"

	"github.com/egoist/mygo/ui"

	spatialui "amdl/apps/desktop/internal/ui/spatial"
)

func useNativeLyricBlur() bool {
	return runtime.GOOS != "js" && !spatialui.LyricForcePrebakedForTest
}

// PaintDepth renders an inactive lyric row with true pre-baked Gaussian blur
// matching live animated sigma and rowOpacity, using zero per-frame blur FBOs
// and avoiding opacity-group margin clipping on blurred edges.
func PaintDepth(rb *spatialui.LyricRowBlur, paint *ui.Painter, r ui.Rect, f LyricFace, m LyricMix, sigma, rowOpacity float32) {
	if rowOpacity <= 0.004 {
		return
	}
	if sigma <= 0.005 || !spatialui.UsePrebakedLyricShader(paint) {
		paintSharpLyricRow(paint, r, f, m, rowOpacity)
		return
	}
	extraY := r.Y + f.Layout.Height + f.Font*.08
	if f.pronunciation != nil && m.pronunciation > 0.5 {
		rb.Extra.Paint(paint, r.X, extraY, f.pronunciation, f.Font, sigma, .78*(2*m.pronunciation-1)*rowOpacity, 1)
	}
	if f.translation != nil && m.Translation > 0.5 {
		rb.Extra.Paint(paint, r.X, extraY, f.translation, f.Font, sigma, .78*(2*m.Translation-1)*rowOpacity, 2)
	}
	rb.Main.Paint(paint, r.X, r.Y, f.Layout, f.Font, sigma, rowOpacity, 0)
}

func paintSharpLyricRow(paint *ui.Painter, r ui.Rect, f LyricFace, m LyricMix, alpha float32) {
	if alpha <= 0.004 {
		return
	}
	drawExtra := func(layout *ui.TextLayout, weight float32) {
		if layout == nil || weight <= .5 {
			return
		}
		y := r.Y + f.Layout.Height + f.Font*.08
		paint.Text(layout, r.X, y, DeckWhite.Alpha(.78*(2*weight-1)*alpha))
	}
	drawExtra(f.pronunciation, m.pronunciation)
	drawExtra(f.translation, m.Translation)
	paint.Text(f.Layout, r.X, r.Y, DeckWhite.Alpha(alpha))
}
