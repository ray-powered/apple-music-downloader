package uikit

// Responsive layout breakpoints and mobile chrome geometry, in DIPs.
const (
	// phoneBreakpoint is the window width below which the app switches to its
	// dedicated single-column mobile shell (bottom tab bar, floating mini
	// player, stacked album hero, settings drill-down).
	phoneBreakpoint float32 = 640
	// TabletOverlayBreakpoint is the width below which the sidebar renders as
	// an overlay drawer with a scrim instead of pushing main content. At and
	// above 820 DIP the classic desktop shell stays intact.
	TabletOverlayBreakpoint float32 = 820

	// Mobile chrome dimensions, in DIPs.
	MobileTabBarHeight    float32 = 60
	MobileTabBarBottom    float32 = 12
	MobileTabBarMaxWidth  float32 = 372
	MobilePlayerBarHeight float32 = 56
	MobilePlayerBarGap    float32 = 8
	MobileTopBarHeight    float32 = 52
)

// LayoutMode classifies the current window width into three adaptive tiers.
type LayoutMode int

const (
	LayoutDesktop LayoutMode = iota
	LayoutTablet
	LayoutPhone
)

// LayoutModeFor returns the layout tier for a measured window width in DIPs.
// Unmeasured (<= 0) defaults to LayoutDesktop so initial mount matches the
// standard desktop path until the first layout measurement arrives.
func LayoutModeFor(w float32) LayoutMode {
	switch {
	case w > 0 && w < phoneBreakpoint:
		return LayoutPhone
	case w >= phoneBreakpoint && w < TabletOverlayBreakpoint:
		return LayoutTablet
	default:
		return LayoutDesktop
	}
}
