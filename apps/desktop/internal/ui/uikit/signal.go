package uikit

import (
	"github.com/egoist/mygo/ui"
)

func BumpSignal(sig *ui.Signal[uint64]) {
	sig.Set(sig.Peek() + 1)
}
