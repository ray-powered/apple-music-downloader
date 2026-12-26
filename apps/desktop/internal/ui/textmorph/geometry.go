package textmorph

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FlightPart is a part of the page that can fly from the screen under it.
type FlightPart int

// FlightSrc is a part of the element the page opened from: its box in the
// window as the frame before showed it, what it says, and its font size,
// or a cover's corner radius; a text's or a tag's color, a text's widest
// line, and build, which builds it again (flightCopies); whether a tag is
// gilt, and whether it is a tile's glass hint rather than a tag; a cover's
// Tone (widgets.Cover's Color), dim and how much of a hero cover's shadow
// it drops, which the page's cover takes on its way (flySourceCover).
type FlightSrc struct {
	Box        ui.Rect
	Text       string
	Size       float32
	MaxLines   int
	Color      style.Color
	Ink        float32
	Build      func() ui.Element
	Hi         bool
	Ok         bool
	Truncated  bool
	TruncKnown bool

	Tone, Dim, Shadow float32
	Border            style.Color
	HasVideo          bool
}

// FlightText is where a text of the page that morphs is laid out, its
// font size and color.
type FlightText struct {
	Box          ui.Rect
	Size         float32
	Color        style.Color
	Truncated    bool
	TruncKnown   bool
	Advance      TextAdvance // native, unellipsized widths, not the column widths
	ResizeArtist bool        // keep the ellipsis on a single independently sized copy
}

type TextAdvance struct{ From, To float32 }

func (w TextAdvance) Valid() bool { return w.From > 0 && w.To > 0 }

func (w TextAdvance) Scale(t float32, useDst bool) float32 {
	base := w.From
	if useDst {
		base = w.To
	}
	return Lerp(w.From, w.To, t) / base
}

func Lerp(a, b, k float32) float32 { return a + (b-a)*k }

// Unit clamps v to [0, 1].
func Unit(v float32) float32 { return max(0, min(v, 1)) }
