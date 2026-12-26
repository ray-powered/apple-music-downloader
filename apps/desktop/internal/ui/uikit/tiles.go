package uikit

import (
	"math"

	"github.com/egoist/mygo/plugins/glass"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// The result grids, in DIPs.
const (
	// TileGap is the room between tiles, and tileMin the narrowest tile
	// before a row holds one fewer.
	TileGap = 16
	TileMin = 160
	// SongMin is the narrowest song card before a row holds one fewer.
	SongMin = 300
	// SongHeight is a song card's height around its padTile-inset cover.
	SongHeight         = 64
	VideoTileMin       = 260
	VideoRadius        = 14
	VideoCaptionGap    = 9
	VideoCaptionHeight = 40
)

// TileColumns is how many tiles a row width wide holds (at least two on
// narrow phone screens under 520 DIP, three otherwise).
func TileColumns(width float32) int { return tileFit(width, TileMin) }

func tileFit(width, min float32) int {
	minCols := 3
	if width < 520 {
		minCols = 2
	}
	return max(minCols, int((width+TileGap)/(min+TileGap)))
}

// GridCellWidth returns the largest float32 width for cols cells separated by
// gap whose running float32 sum never exceeds width, matching flex Wrap's
// left-to-right accumulation so float32 rounding never wraps the last cell onto
// a new row.
func GridCellWidth(width, gap float32, cols int) float32 {
	if cols <= 1 {
		return width
	}
	w := (width - float32(cols-1)*gap) / float32(cols)
	fits := func(cell float32) bool {
		sum := cell
		for i := 1; i < cols; i++ {
			sum += gap
			sum += cell
		}
		return sum <= width
	}
	for w > 0 && !fits(w) {
		w = math.Nextafter32(w, 0)
	}
	return w
}

// TileSize is the width of one tile in a row filling width at tileColumns(width).
func TileSize(width float32) float32 {
	return GridCellWidth(width, TileGap, TileColumns(width))
}

const (
	TileTitleLineH = 18
	TileSubLineH   = 17
	TileTextGap    = 3
	TileTextBlockH = TileTitleLineH + TileTextGap + TileSubLineH
)

// TileTitle is a tile's title under its cover, on up to lines lines.
func TileTitle(name string, lines int) ui.Element {
	if lines <= 1 {
		return ui.Text(name).Style(
			mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.FixedLineHeight(TileTitleLineH),
			mygostyle.Ellipsis("…"), mygostyle.SingleLine(true),
		)
	}
	return ui.Text(name).Style(
		mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.FixedLineHeight(TileTitleLineH),
		mygostyle.Ellipsis("…"), mygostyle.MaxLines(lines),
	)
}

// QualityHint is a tile's glass pill of its best quality.
func QualityHint(s string) ui.Element {
	return ui.Row().Style(mygostyle.Height(22), mygostyle.Padding(0, 8, 0, 8), mygostyle.Radius(uitheme.RadiusInner), mygostyle.Align(mygostyle.Center)).Material(glass.Glass{}).
		Children(func() { hintText(s, uitheme.AdaptiveInk.Fg) })
}

// hintText is what a quality hint says, in ink.
func hintText(s string, ink mygostyle.Color) ui.Element {
	return ui.Text(s).Style(mygostyle.FontSize(11), mygostyle.FontWeight(650), mygostyle.TextColor(ink), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"), mygostyle.Shrink(1), mygostyle.MinWidth(0))
}

// TileControlSize is the round control in an album tile's corner.
const TileControlSize = 32

type TileControlKey struct {
	Mark store.MarkState
	Wait bool
}

func ExplicitBadge() ui.Element {
	return ui.Box().Style(
		mygostyle.Width(15), mygostyle.Height(15),
		mygostyle.Radius(uitheme.RadiusInner), mygostyle.Background(uitheme.AdaptiveInk.Faint.Alpha(0.35)),
		mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
	).Children(func() {
		ui.Text("E").Style(mygostyle.FontSize(9.5), mygostyle.FontWeight(700), mygostyle.TextColor(uitheme.AdaptiveInk.Fg))
	})
}

// QualityHints names what a hit's audio traits promise, best lossless
// first, then Atmos, as the web console does.
func QualityHints(traits []string) []string {
	has := map[string]bool{}
	for _, t := range traits {
		has[t] = true
	}
	var out []string
	switch {
	case has["hi-res-lossless"]:
		out = append(out, "Hi-Res Lossless")
	case has["lossless"]:
		out = append(out, "Lossless")
	}
	if has["atmos"] {
		out = append(out, "Dolby Atmos")
	}
	return out
}

func LocalizeQualityHint(h string) string {
	switch h {
	case "Hi-Res Lossless":
		return locales.QualityHiResLossless()
	case "Lossless":
		return locales.QualityLossless()
	case "Dolby Atmos":
		return locales.QualityDolbyAtmos()
	default:
		return h
	}
}

func HitPalette(h client.SearchHit) uitheme.Palette {
	return uitheme.ParsePalette(h.ArtworkBgColor, h.ArtworkTextColor1, h.ArtworkTextColor2, h.ArtworkTextColor3, h.ArtworkTextColor4)
}
