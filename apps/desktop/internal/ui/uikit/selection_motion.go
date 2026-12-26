package uikit

import (
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/textmorph"
	uitheme "amdl/apps/desktop/internal/ui/theme"
)

var (
	SegmentSlide = ui.Animation{Duration: 280 * time.Millisecond, Ease: SelectionEase}
	ControlSlide = ui.Animation{Duration: 230 * time.Millisecond, Ease: SelectionEase}
)

func SelectionEase(t float32) float32 {
	return 1 - (1-t)*(1-t)*(1+1.25*t)
}

// The leading edge leaves first and the trailing edge catches up. Limit the
// stretch by BOTH distances so neither edge can pass its destination, even
// when switching between labels of very different widths.
func LiquidSpan(lo, hi, toLo, toHi, t, limit float32) (float32, float32) {
	d := max(0, min(toLo-lo, toHi-hi), min(lo-toLo, hi-toHi))
	pull := min(limit, d*.94) * t * (1 - t)
	return textmorph.Lerp(lo, toLo, t) - pull, textmorph.Lerp(hi, toHi, t) + pull
}

func SelectionBox(from, to ui.Rect, t float32) ui.Rect {
	if t >= 1 {
		return to
	}
	x, end := LiquidSpan(from.X, from.X+from.W, to.X, to.X+to.W, t, 60)
	return ui.Rect{X: x, Y: textmorph.Lerp(from.Y, to.Y, t), W: end - x, H: textmorph.Lerp(from.H, to.H, t)}
}

// Only the travelling fill is custom painted. At rest (including the first
// layout and reduced motion) the selected item owns its normal background.
func SegmentSelection(track ui.Element, selected *ui.Signal[int], segs []ui.Element, labels []func() string, motion ui.Animation) func() bool {
	c := ui.Current()
	phase := ui.NewAnimated(1, motion)
	var from ui.Rect
	type segmentLayout struct {
		label, locale string
		scale         float32
		layout        *ui.TextLayout
	}
	layouts := make([]segmentLayout, len(segs))
	local := func(i int) ui.Rect {
		if i < 0 || i >= len(segs) {
			return ui.Rect{}
		}
		r, parent := segs[i].LayoutBounds(), track.LayoutBounds()
		r.X -= parent.X
		r.Y -= parent.Y
		return r
	}
	trackSize := track.Size()
	type layoutEpoch struct {
		locale string
		width  float32
	}
	lastLocale := c.Locale()
	ui.Watch(func() layoutEpoch {
		return layoutEpoch{locale: c.Locale(), width: trackSize.Get().Width}
	}, func(next, prev layoutEpoch) {
		if next != prev {
			lastLocale = next.locale
			from = ui.Rect{}
			phase.Jump(1)
			track.Repaint()
		}
	})
	ui.Watch(selected.Get, func(next, prev int) {
		if curLoc := c.Locale(); curLoc != lastLocale {
			lastLocale = curLoc
			from = ui.Rect{}
			phase.Jump(1)
			return
		}
		start := local(prev)
		if phase.Peek() < 1 && !start.Empty() {
			start = SelectionBox(from, start, phase.Peek())
		}
		from = start
		target := local(next)
		if from.Empty() || target.Empty() || from == target {
			phase.Jump(1)
			return
		}
		phase.Jump(0)
		phase.Animate(1, ControlMotion(c, "Selection", motion))
	})
	ui.Effect(func() {
		_ = phase.Get()
		track.Repaint()
	})
	// Clip the ink to the moving fill, including intermediate labels on
	// a long jump. A timed color fade can't follow the actual boundary.
	track.DrawOver(func(p *ui.Painter, at ui.Rect) {
		t := phase.Peek()
		if t >= 1 {
			return
		}
		target := local(selected.Peek())
		if target.Empty() {
			return
		}
		r := SelectionBox(from, target, t)
		r.X += at.X
		r.Y += at.Y
		p.Fill(r, uitheme.AdaptiveInk.Pill, uitheme.RadiusFull)
		parent := track.LayoutBounds()
		p.Clip(r, r.H/2, func() {
			for i, seg := range segs {
				b := seg.LayoutBounds()
				b.X += at.X - parent.X
				b.Y += at.Y - parent.Y
				if !r.Intersect(b).Empty() {
					label, locale, scale := labels[i](), c.Locale(), p.Scale()
					cached := &layouts[i]
					if cached.layout == nil || cached.label != label || cached.locale != locale || cached.scale != scale {
						cached.label, cached.locale, cached.scale = label, locale, scale
						cached.layout = p.ShapeText(label, SegmentLabel, 0)
					}
					l := cached.layout
					p.Text(l, b.X+(b.W-l.Width)/2, b.Y+(b.H-l.Height)/2, uitheme.AdaptiveInk.PillInk)
				}
			}
		})
	})
	still := ui.NewMemo(func() bool { return phase.Get() >= 1 })
	return still.Get
}
