package player

import (
	"testing"
)

func TestSpatialChipRepaintOnHoverLeaveAndMixChange(t *testing.T) {
	t.Parallel()
	// Moving pointer from channel 2 to channel 5 must repaint both the old
	// hovered channel (to clear its highlight) and the new hovered channel.
	if !spatialChipNeedsRepaint(2, 5, 2, true, false, 0.20, 0.20) {
		t.Fatal("previous hovered chip must repaint on hover leave")
	}
	if !spatialChipNeedsRepaint(5, 5, 2, true, false, 0.20, 0.20) {
		t.Fatal("new hovered chip must repaint on hover enter")
	}
	if spatialChipNeedsRepaint(3, 5, 2, true, false, 0.20, 0.20) {
		t.Fatal("unrelated chip should not repaint on hover move without level change")
	}
	// Toggling mute/solo must repaint chips even when audio levels are unchanged
	// and even on the same frame as a hover transition.
	if !spatialChipNeedsRepaint(3, 5, 2, true, true, 0.20, 0.20) {
		t.Fatal("chip must repaint when mix state changes alongside hover change")
	}
	if !spatialChipNeedsRepaint(3, -1, -1, false, true, 0.20, 0.20) {
		t.Fatal("chip must repaint when mix state changes with steady level")
	}
	// Sub-threshold level noise with steady hover and mix should not repaint.
	if spatialChipNeedsRepaint(3, -1, -1, false, false, 0.21, 0.20) {
		t.Fatal("sub-threshold level jitter should not trigger chip repaint")
	}
	if !spatialChipNeedsRepaint(3, -1, -1, false, false, 0.23, 0.20) {
		t.Fatal("level delta >= 0.025 should repaint chip")
	}
}
