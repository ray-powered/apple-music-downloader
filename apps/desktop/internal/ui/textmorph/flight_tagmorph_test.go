package textmorph

import (
	"testing"
)

// TestTagMorphNonOverlappingFadeAndSepPairing verifies that tagMorph never
// drags "/" across an inserted "-bit" word, still pairs pure word-free
// separator swaps, keeps departing/arriving opacities strictly non-overlapping,
// and eases width ahead of arriving text when widening (or holds open when
// narrowing).
func TestTagMorphNonOverlappingFadeAndSepPairing(t *testing.T) {
	t.Parallel()

	// Word-inserting gaps must NOT pair "/" with " · ".
	for _, pair := range [][2]string{
		{"ALAC 16/44.1", "ALAC 16-bit · 44.1 kHz"},
		{"ALAC 24/96", "ALAC 24-bit · 96 kHz"},
		{"ALAC 24/192", "ALAC 24-bit · 192 kHz"},
	} {
		a, b := tagPieces(pair[0]), tagPieces(pair[1])
		matchTagWords(a, b)
		matchTagSeps(a, b)
		for _, p := range a {
			if !p.word && p.match >= 0 {
				t.Errorf("%q -> %q: non-word separator %q unexpectedly paired with %q across word-inserting gap",
					pair[0], pair[1], p.text, b[p.match].text)
			}
		}
	}

	// Pure word-free separator swap still pairs "/" with " · ".
	{
		a, b := tagPieces("ALAC 24/96"), tagPieces("ALAC 24 · 96")
		matchTagWords(a, b)
		matchTagSeps(a, b)
		pairedSep := false
		for _, p := range a {
			if !p.word && p.text == "/" && p.match >= 0 && b[p.match].text == " · " {
				pairedSep = true
			}
		}
		if !pairedSep {
			t.Errorf("expected pure word-free separator swap \"ALAC 24/96\" -> \"ALAC 24 · 96\" to pair \"/\" with \" · \"")
		}
	}

	// Opacity windows must be strictly disjoint (outOp*inOp == 0) for all t.
	for _, mode := range []struct {
		name      string
		widening  bool
		narrowing bool
	}{
		{"widening", true, false},
		{"narrowing", false, true},
		{"equal", false, false},
	} {
		out0, in0 := tagMorphFade(0, mode.widening, mode.narrowing)
		if out0 != 1 || in0 != 0 {
			t.Errorf("%s at t=0: got (%.2f, %.2f), want (1, 0)", mode.name, out0, in0)
		}
		out1, in1 := tagMorphFade(1, mode.widening, mode.narrowing)
		if out1 != 0 || in1 != 1 {
			t.Errorf("%s at t=1: got (%.2f, %.2f), want (0, 1)", mode.name, out1, in1)
		}
		for i := 0; i <= 100; i++ {
			k := float32(i) / 100
			outOp, inOp := tagMorphFade(k, mode.widening, mode.narrowing)
			if outOp > 0 && inOp > 0 {
				t.Errorf("%s at t=%.2f: departing (%.3f) and arriving (%.3f) opacities overlap", mode.name, k, outOp, inOp)
			}
		}
	}

	// tagMorphExpand leads when widening, trails when narrowing, and hits exact endpoints.
	if got := TagMorphExpand(80, 122, 0); got != 0 {
		t.Errorf("widening t=0: got %.3f, want 0", got)
	}
	if got := TagMorphExpand(80, 122, 1); got != 1 {
		t.Errorf("widening t=1: got %.3f, want 1", got)
	}
	if got := TagMorphExpand(80, 122, 0.5); got <= 0.5 {
		t.Errorf("widening t=0.5: got %.3f, want > 0.5 so room opens ahead of fade-in", got)
	}
	if got := TagMorphExpand(122, 80, 0.5); got >= 0.5 {
		t.Errorf("narrowing t=0.5: got %.3f, want < 0.5 so room stays open during fade-out", got)
	}
}
