package ui

import (
	"github.com/egoist/mygo/style"

	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/ui/uikit"
)

// tagMorph builds the retained piece elements for a quality tag morphing from
// from to to: all piece widths and anchor positions are measured once on mount,
// and each frame only updates GPU LivePose/LiveOpacity/TextColor and gap clip
// bounds via tFn/expandFn/inkFn.
//
// Shared words glide along expandFn from their source x to their destination x.
// Contiguous non-shared runs between or beside shared words stay shaped as
// single rigid strings (so "-bit · " never compresses onto itself), clip to
// their live inter-anchor gap when bounded on both sides, and fade with
// strictly non-overlapping out-then-in windows (tagMorphFade).
func tagMorph(from, to string, tFn, expandFn func() float32, inkFn func() style.Color) {
	textmorph.TagMorphStyled(from, to, uikit.TagTextStyle(), tFn, expandFn, inkFn)
}
