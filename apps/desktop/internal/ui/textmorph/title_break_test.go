package textmorph

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// A title too wide for one line breaks before the qualifiers it ends in,
// or after its " - ", where both lines fit; without such a place, where
// its two lines are most even; one that fits, or that two lines cannot
// hold, is left alone.
func TestALongTitleBreaksBeforeItsQualifiers(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	type row struct{ title, want string }
	var rows []row
	var evenA, evenB, room float32
	var even string
	ui.NewTester(func() {
		w := func(s string) float32 { return TitleWidth(s, 42) }
		check := func(title string, width float32, want string) {
			rows = append(rows, row{title, TitleBreak(title, 42, width) + "|" + want})
		}
		const love = "First Love (Remastered 2014)"
		check(love, w(love)+4, love)
		check(love, w(love)*0.8, "First Love\n(Remastered 2014)")
		const story = "nameless story - 「とある科学の超電磁砲T」ED"
		check(story, max(w("nameless story -"), w("「とある科学の超電磁砲T」ED"))+2, "nameless story -\n「とある科学の超電磁砲T」ED")
		const moon = "The Dark Side of the Moon (50th Anniversary) [Remastered]"
		check(moon, w("The Dark Side of the Moon (50th Anniversary)")+2, "The Dark Side of the Moon\n(50th Anniversary) [Remastered]")
		check(moon, w("The Dark")+2, moon)
		const mid = "Love (Is) Blind Tonight"
		room = w(mid) * 0.7
		even = TitleBreak(mid, 42, room)
		if a, b, ok := strings.Cut(even, "\n"); ok {
			evenA, evenB = w(a), w(b)
		}
	}, 400, 300).Frame()
	for _, r := range rows {
		got, want, _ := strings.Cut(r.want, "|")
		if got != want {
			t.Errorf("%s: %q, want %q", r.title, got, want)
		}
	}
	if !strings.Contains(even, "\n") || evenA > room+1 || evenB > room+1 || min(evenA, evenB) < max(evenA, evenB)/2 {
		t.Errorf("a title with nothing to break before is not in two even lines: %q (%.0f and %.0f in %.0f)", even, evenA, evenB, room)
	}
}

// The old exhaustive search re-shaped both halves at every CJK character
// on the event that opens a detail. Count calls to the shaper rather than
// depending on font installation, machine speed or actual wall-clock time.
func TestLongTitleBalancesWithoutShapingEverySplit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ left, sep, right string }{
		{strings.Repeat("光", 256), "", strings.Repeat("月", 256)},
		{"A long title", " ", "with numbers"},
		{"歌と星", "", "夜の空"},
	} {
		calls := 0
		value := breakMeasuredTitle(tc.left+tc.sep+tc.right, float32(utf8.RuneCountInString(tc.left)), func(s string) float32 {
			calls++
			return float32(utf8.RuneCountInString(s))
		})
		if want := tc.left + "\n" + tc.right; value != want {
			t.Errorf("balanced title mismatch: %.40q, want %.40q", value, want)
		}
		if calls > 32 {
			t.Errorf("measured %d strings for %d characters", calls, utf8.RuneCountInString(tc.left+tc.right))
		}
	}
}
