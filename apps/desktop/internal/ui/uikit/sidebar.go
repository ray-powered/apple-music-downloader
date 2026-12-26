package uikit

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
)

// NowHeight is the height of the card of the job downloading now, and
// NowGap the room between it and the connection card under it: its slot
// opens and closes over both, upward into the empty room under the
// sections, so neither the sections nor the connection card move.
const NowHeight, NowGap = 56, 8

// PaintSideFill paints a sidebar row or card's resting, hover, and pressed
// fills in a Draw callback so pointer movement across sidebar items takes
// MyGo's paint-only fast path without rebuilding the whole view.
func PaintSideFill(b ui.Element, rest, hover style.Color) {
	paintHoverBg(b, rest, hover, uitheme.AdaptiveInk.TrackPressed, uitheme.RadiusControl)
}
