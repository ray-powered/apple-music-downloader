package orderlist

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestOneCodecStaysInUse(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	on, off := placeCodec([]string{"alac"}, []string{"aac"}, "alac", 1e6, 1)
	if !slices.Equal(on, []string{"alac"}) || !slices.Equal(off, []string{"aac"}) {
		t.Errorf("dragged far below, the last codec in use went to %v / %v", on, off)
	}
	if _, _, ok := MoveCodec([]string{"alac"}, []string{"aac"}, "alac", 1, 1); ok {
		t.Errorf("Alt+Down took the last codec out of use")
	}
	on, off, _ = MoveCodec([]string{"alac", "ec3"}, []string{"aac"}, "ec3", 1, 1)
	if !slices.Equal(on, []string{"alac"}) || !slices.Equal(off, []string{"ec3", "aac"}) {
		t.Errorf("Alt+Down on the last codec in use gave %v / %v", on, off)
	}
}
