package uikit

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"amdl/internal/format"
)

// MonoFn is mono for reactive text closures.
func MonoFn(fn func() string, size float32) ui.Element {
	return ui.Text(fn).Style(MonoStyle(size))
}

// IsHiRes gives a quality the gold tag: the design gilds every 24-bit lossless,
// 24/48 included.
func IsHiRes(q string) bool {
	return strings.HasPrefix(q, "ALAC 24/") || strings.HasPrefix(q, "FLAC 24/")
}

// Share both the full label and the queue's gold treatment with Now Playing.
func QualitySpec(codec string, depth, rate, bitrate int) (string, bool) {
	return format.LongQuality(codec, depth, rate, bitrate), IsHiRes(format.Quality(codec, depth, rate, bitrate))
}
