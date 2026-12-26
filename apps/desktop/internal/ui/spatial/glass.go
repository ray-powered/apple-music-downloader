package spatial

import (
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
)

// DeckPopoverGlass provides AMDL's unified translucent Liquid Glass material
// for Now Playing and Spatial Stage popovers so they inherit the active cover
// light or wallpaper theme naturally while keeping crisp readability without
// looking like a heavy black box.
var DeckPopoverGlass = glass.Glass{Tint: s.RGBA(18, 22, 32, 0.56)}
