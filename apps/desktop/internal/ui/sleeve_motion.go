package ui

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
)

// recordSlip draws a little vinyl behind the sleeve without moving the
// title or either action. The playback glyph follows only the sleeve's X.
func (a *App) recordSlip(card ui.Element, palette Palette) func() style.Transform {
	if !a.PageMotion {
		return nil
	}
	c := ui.Current()
	hover := ui.NewSignal(false)
	enter := ui.Animation{Duration: 340 * time.Millisecond, Ease: uikit.SelectionEase}
	phase := ui.NewAnimated(0, enter)

	// A row can move under a stationary pointer at the end of a page
	// transition. Only a real pointer move may start a new recording.
	armed := true
	card.OnHover(func(on bool) {
		if !on {
			armed = true
		}
		hover.Set(on)
	})
	card.OnPointerMove(func(_, _ float32) {
		if armed && a.tune.open && !a.tune.rec.isRecording() {
			a.beginMotionCapture("Sleeve", enter.Duration)
		}
		armed = false
	})
	ui.Watch(func() bool { return hover.Get() && !c.Preferences().ReduceMotion }, func(on, _ bool) {
		anim := enter
		if !on {
			anim.Duration = 210 * time.Millisecond
		}
		phase.Animate(uikit.Pick[float32](on, 1, 0), a.tune.slowed(anim))
	})
	ui.Effect(func() {
		_ = phase.Get()
		card.Repaint()
	})
	card.Draw(func(p *ui.Painter, r ui.Rect) {
		t := phase.Peek()
		if t <= 0 {
			return
		}
		if palette.OK {
			p.FillGradient(r, ui.LinearGradient{
				Angle: 90, From: palette.Bg.Alpha(t * .38), To: palette.Bg.Alpha(0), End: .65,
			}, radiusTile)
		}
		const d = songHeight - 2*padTile - 4
		disc := ui.Rect{X: r.X + padTile + 3 + 10*t, Y: r.Y + (r.H-d)/2, W: d, H: d}
		p.FillConicGradient(disc, ui.ConicGradient{Angle: 105 + 122*t, Stops: uikit.VinylStops}, radiusFull)
		for i := float32(0); i < 10; i += 2 {
			ring := ui.Rect{X: disc.X + i, Y: disc.Y + i, W: d - 2*i, H: d - 2*i}
			p.Border(ring, style.RGBA(240, 242, 255, .24), .52, radiusFull)
		}
	})
	return func() style.Transform {
		t := phase.Get()
		return style.Transform{X: -5 * t, Scale: 1 - .13*t, Rotate: -9 * t}
	}
}
