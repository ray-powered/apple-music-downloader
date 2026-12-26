package ui

import (
	"github.com/egoist/mygo/ui"
)

// MyGo shares immutable layouts while the text, font and shaping
// parameters match. The same pair needs only one line-break comparison
// per flight, even if it produces no word morph. Positions stay live.
type titleWrapKey struct {
	from, to                                 *ui.TextLayout
	srcW, srcH, dstW, dstH, srcSize, dstSize float32
	lines                                    int
}
type titleWrap struct {
	key   titleWrapKey
	words *wordFlight
}
