package uikit

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
)

// ToggleRight is where the sidebar button ends, from the window's left:
// beside the traffic lights, or in from the edge where there are none.
func ToggleRight(bar ui.TitleBar) float32 {
	return ToggleLeft(bar) + ToggleSize
}

func ToggleLeft(bar ui.TitleBar) float32 {
	if bar.Left > 0 {
		return bar.Left + 4
	}
	return 12
}

// ToggleSize is the sidebar button's side.
const ToggleSize = 28

// ConnTone is how the connection stands.
type ConnTone int

// ServerStatus is what the sidebar's connection card shows: where
// downloads run, whether that place answers, and whether an account must
// log in again; the rest of the accounts' state is left to Settings.
type ServerStatus struct {
	Icon       *ui.SVG
	Host, Word string
	Tone       ConnTone
	Fg, Soft   style.Color
}

func HostOf(u string) string {
	u = strings.TrimSpace(u)
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
	}
	return strings.TrimSuffix(u, "/")
}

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
