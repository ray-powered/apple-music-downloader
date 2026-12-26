package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Keep the last painted hover while the page takes the pointer. A quick
// tap delivers enter, press and release in one frame. Lighting the row on
// that enter would flash a stripe just before the page guard clears it.
func (a *App) paintRowHover(row ui.Element, col style.Color, leftInset func() float32) {
	var hovered, lit bool
	var inset float32
	if leftInset != nil {
		ui.Effect(func() {
			next := leftInset()
			if next != inset {
				inset = next
				if lit {
					row.Repaint()
				}
			}
		})
	}
	row.OnHover(func(in bool) {
		if hovered != in {
			hovered = in
			row.Repaint()
		}
	})
	row.Draw(func(p *ui.Painter, r ui.Rect) {
		if a.Screen == ScreenQueue && !a.fly.moving {
			lit = hovered
		}
		if lit {
			p.Fill(ui.Rect{X: r.X + inset, Y: r.Y, W: max(0, r.W-inset), H: max(0, r.H-1)}, col, 0)
		}
	})
}
