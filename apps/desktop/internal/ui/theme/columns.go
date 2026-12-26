package theme

import (
	"time"
)

// The main window's columns, in DIPs.
const (
	// SidebarWidth is the sidebar's width.
	SidebarWidth = 232
	// CompactContent is the page width below which the pages use their
	// compact layout (the 820×560 board with the sidebar open).
	CompactContent = 768
	// SidebarFits is the narrowest window the sidebar stays open in by
	// itself; a narrower one closes it until the user opens it there.
	SidebarFits = SidebarWidth + CompactContent
	// SidebarSlide is how long the sidebar takes to open or close.
	SidebarSlide = 200 * time.Millisecond
)
