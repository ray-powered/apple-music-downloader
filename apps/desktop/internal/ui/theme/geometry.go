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
	// ScrollFade is the most a list's edge fades out over while more is
	// beyond it, instead of showing a line cut in half. The band grows
	// from nothing as the list scrolls (fadeEdges), so it never appears at
	// once.
	ScrollFade = 28
	// ScrollFadeRamp is how many DIPs of band the edge gains for each DIP
	// scrolled, until scrollFade.
	ScrollFadeRamp = 2
	// ScrollHold is how long thumbs stay after the content stops moving,
	// and scrollFadeOut how long they take to go, as macOS's overlay
	// scrollers.
	ScrollHold    = 700 * time.Millisecond
	ScrollFadeOut = 250 * time.Millisecond
)
