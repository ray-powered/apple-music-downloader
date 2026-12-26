package uikit

import (
	"github.com/egoist/mygo/ui"
)

// Build the viewport before the two rows kept for Tab and screen readers.
// When the width changes, the rows reflow and need the same treatment.
func PrepareAppleRows[T any, K comparable](list *ui.ListElement[T, K]) {
	prepared := false
	list.Overscan(0)
	list.OnWidth(func(float32) {
		prepared = false
		list.Overscan(0)
	})
	ui.AfterFrame(func() {
		if !prepared {
			prepared = true
			list.Overscan(2)
		}
	})
}
