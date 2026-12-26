package uikit

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// The album screen's track list, in DIPs. The album's songs, a download's own
// tracks, and the loading skeleton share the same row metrics (trackInset,
// trackPadY, trackNamesHeight, trackStateWidth, scrollGutter) so every column
// and hairline keeps its exact place when the album is read.
const (
	// TrackRowHeight matches a mounted track row: 2*trackInset(6) +
	// 2*trackPadY(16) + trackNamesHeight(33) + bottom hairline(1) = 56 DIPs.
	TrackRowHeight = 56
	// TrackControl is the round control at a row's end.
	TrackControl = 28
	// TrackPadX is a track row's horizontal inset, trackNumber is the number's
	// column, and trackLead is a row's room before its title: padding, number
	// and gap.
	TrackPadX         = 4
	TrackNumber       = 28
	TrackNumberMobile = 22
	TrackLead         = TrackPadX + TrackNumber + 16
	// TrackLength is the length's column.
	TrackLength = 44
	// TrackNamesHeight is a title over the line under it: 17 for the title,
	// 2 between, 14 for the line, as the type sets them.
	TrackNamesHeight = 33
	// DiscRevealDuration is how long multi-disc section headers take to expand
	// into place when a page transitions from an optimistic single-disc view.
	DiscRevealDuration = 280 * time.Millisecond
)

// The track list's columns and rows, in DIPs.
const (
	// TrackStateWidth is the state column's width, which its longest label
	// ("Preparing", "Cancelled") fits.
	TrackStateWidth = 104
	// TrackInset is the room between a row's hairline and its highlight,
	// so two highlighted rows stand apart; the highlight's own padding
	// keeps the row as tall as an idle one.
	TrackInset = 3
	TrackPadY  = 11 - TrackInset
)

// GroupRow is the height of a group's title row and of the tabs; loadAhead
// is how far from the end of a group shown alone its next page is read.
const GroupRow, LoadAhead = 30, 600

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

// SnapAnimatedHeight aligns a height animation's residual offset from target to
// whole physical pixels so sibling elements beneath the container advance in
// pixel lockstep instead of crossing independent sub-pixel rounding thresholds
// (e.g. a field title and its help line twitching 1px on separate tail frames
// at 2x HiDPI).
func SnapAnimatedHeight(c *ui.Context, current, target float32) float32 {
	if current <= 0 {
		return 0
	}
	px := float32(1)
	if c != nil {
		if s := c.Scale().Get() * c.Zoom(); s > 0 {
			px = s
		}
	}
	snappedDelta := float32(math.Round(float64((current-target)*px))) / px
	return max(0, target+snappedDelta)
}
