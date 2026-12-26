package theme

import (
	"unicode"

	"github.com/egoist/mygo/style"

	"amdl/apps/desktop/locales"
)

// IsCJK reports whether the active UI language is CJK (Chinese, Japanese, or Korean).
func IsCJK() bool {
	return locales.IsCJK(locales.Current())
}

// HasCJK reports whether s contains Han, Hiragana, Katakana, or Hangul runes
// so CJK titles in Latin UI locales avoid tight negative Latin tracking.
func HasCJK(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return true
		}
	}
	return false
}

// DisplayTextStyle returns the typography attributes of display at size for
// CJK or Latin script.
func DisplayTextStyle(size float32, cjk bool) style.Attr {
	if cjk {
		return style.Of(style.FontSize(size), style.FontWeight(700), style.LineHeight(1.12))
	}
	return style.Of(style.FontSize(size), style.FontWeight(800), style.LetterSpacing(-0.02*size), style.LineHeight(1.05))
}

// DisplayStyleFor returns display typography tailored to s's script so CJK
// album titles in a Latin UI locale keep clean neutral tracking and weight.
func DisplayStyleFor(s string, size float32) style.Attr {
	return DisplayTextStyle(size, IsCJK() || HasCJK(s))
}
