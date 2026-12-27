package theme

import (
	"time"
)

// detailInk is how much of the ink the album screen's lower half mixes into
// the ground, and detailGround the color that makes.
const detailInk = 0.72

// Scroll bars, in DIPs. MyGo draws the thumbs over the content, in the
// theme's color, at all times; the app hides them at rest where the desktop
// does (ScrollbarsAlways), and keeps lists clear of them.
const (
	// ScrollThumb is a thumb's width.
	ScrollThumb = 6
	// ScrollGutter is the room a list keeps at its trailing edge, so that a
	// thumb never covers its text.
	ScrollGutter = 12
	// Compact controls stay within the room reserved by settings pins.
	// Song rows and cover grids have progressively more ink to dissolve.
	ScrollFade     = 28
	ScrollFadeRow  = 44
	ScrollFadeGrid = 64
	// Grow the feather with the amount of content beyond the viewport.
	ScrollFadeRamp = 3
	// ScrollHold is how long thumbs stay after the content stops moving,
	// and scrollFadeOut how long they take to go, as macOS's overlay
	// scrollers.
	ScrollHold    = 700 * time.Millisecond
	ScrollFadeOut = 250 * time.Millisecond
)
