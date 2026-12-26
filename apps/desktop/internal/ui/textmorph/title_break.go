package textmorph

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
)

// TitleBreak is text as a head sets it in at most two lines width wide at
// size, with a newline where its first line ends: one line when it fits;
// else before the qualifiers it ends in ("(Remastered 2014)", "[Deluxe]",
// "「…」") or after a " - ", the earliest such place where both lines fit;
// else where its two lines come out most even. Text that two lines do not
// hold is left to wrap as it will and end in an ellipsis.
func TitleBreak(text string, size, width float32) string {
	return TitleBreakWith(nil, text, size, width)
}

func TitleBreakWith(c *ui.Context, text string, size, width float32) string {
	st := uitheme.DisplayStyleFor(text, size)
	return breakMeasuredTitle(text, width, func(s string) float32 { return titleWidthFor(c, s, st) })
}

func breakMeasuredTitle(text string, width float32, measure func(string) float32) string {
	fits := func(s string) bool { return measure(s) <= width+1 }
	if width <= 0 || strings.Contains(text, "\n") || fits(text) {
		return text
	}
	for _, at := range qualifierBreaks(text) {
		a, b := strings.TrimRight(text[:at], " "), strings.TrimLeft(text[at:], " ")
		if fits(a) && fits(b) {
			return a + "\n" + b
		}
	}
	// As the break moves right the first line grows and the second
	// shrinks. Look for their crossing, keeping the best of the measured
	// pairs (the earlier break wins a tie). Measure whole strings: adding
	// glyph widths would lose kerning and contextual shaping.
	pieces := titlePieces(text)
	ends := make([]int, len(pieces))
	at := 0
	for i, piece := range pieces {
		at += len(piece)
		ends[i] = at
	}
	best, split := float32(-1), 0
	out := text
	for lo, hi := 0, len(ends)-2; lo <= hi; {
		mid := lo + (hi-lo)/2
		i := ends[mid]
		a := strings.TrimRight(text[:i], " ")
		b := strings.TrimSpace(text[i:])
		wa, wb := measure(a), measure(b)
		if m := max(wa, wb); m <= width+1 && (best < 0 || m < best || m == best && i < split) {
			best, split, out = m, i, a+"\n"+b
		}
		if wa < wb {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return out
}

// titleWidthFor measures s with the exact display typography (cjk vs Latin)
// that display(title, size) uses when painting the full title.
func titleWidthFor(c *ui.Context, s string, st style.Attr) float32 {
	if s == "" {
		return 0
	}
	if c != nil {
		return c.ShapeText(s, st, 0).Width
	}
	return ui.ShapeText(s, st, 0).Width
}

// TitleWidth is how wide s is set as display sets it at size.
func TitleWidth(s string, size float32) float32 {
	return titleWidthFor(nil, s, uitheme.DisplayStyleFor(s, size))
}

// qualifierOpen pairs each bracket a title's qualifiers open with the one
// that closes them.
var qualifierOpen = map[rune]rune{'(': ')', '[': ']', '（': '）', '【': '】', '「': '」', '『': '』'}

// qualifierBreaks are the places text may break before the qualifiers it
// ends in, as byte offsets of its second line, earliest first: before a
// bracket from which only bracketed groups reach the end, and after the
// dash of a " - ", which stays on the first line.
func qualifierBreaks(text string) []int {
	var out []int
	for i, r := range text {
		if _, ok := qualifierOpen[r]; ok && strings.TrimSpace(text[:i]) != "" && onlyQualifiers(text[i:]) {
			out = append(out, i)
		}
	}
	for _, dash := range []string{" - ", " – ", " — "} {
		for from := 0; ; {
			j := strings.Index(text[from:], dash)
			if j < 0 {
				break
			}
			at := from + j + len(dash) - 1
			if strings.TrimSpace(text[:at]) != "" && strings.TrimSpace(text[at:]) != "" {
				out = append(out, at)
			}
			from = at
		}
	}
	sort.Ints(out)
	return out
}

// onlyQualifiers reports whether s is bracketed groups and the spaces
// between them, to its end.
func onlyQualifiers(s string) bool {
	for s = strings.TrimLeft(s, " "); s != ""; s = strings.TrimLeft(s, " ") {
		r, n := utf8.DecodeRuneInString(s)
		end, ok := qualifierOpen[r]
		if !ok {
			return false
		}
		j := strings.IndexRune(s[n:], end)
		if j < 0 {
			return false
		}
		s = s[n+j+len(string(end)):]
	}
	return true
}
