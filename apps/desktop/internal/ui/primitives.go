package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// wallpaperTopEdgeFeather paints a borderless, pill-free top-edge linear
// gradient across the main canvas strip whenever an extreme low-contrast
// wallpaper would drop native top-right window controls (—, □, ×) below 4.5:1
// contrast. It renders nothing on solid themes or already-legible wallpapers
// (including Light Album Glass).
func (a *App) wallpaperTopEdgeFeather(sideWidth func() float32) {
	c := ui.Current()
	bar := c.TitleBar()
	specMemo := ui.NewMemo(func() wallpaperTopFeatherSpec {
		if a.isPhone() || a.playerExpanded() || bar.Get().Right <= 0 {
			return wallpaperTopFeatherSpec{}
		}
		return a.wallpaperTopEdgeFeatherSpec(c)
	})
	ui.Show(func() bool { return specMemo.Get().active }, func() {
		el := ui.Box().Key("wallpaper-top-feather").PassThrough(true).Style(
			style.Position(style.Absolute),
			style.Top(0),
			style.Left(func() style.Length {
				if sideWidth == nil || a.sig.screen.Get() == ScreenSetup {
					return style.Px(0)
				}
				return style.Px(sideWidth())
			}),
			style.Right(0),
			style.Height(func() style.Length {
				return style.Px(max(float32(64), bar.Get().Height+16))
			}),
		)
		el.Draw(func(p *ui.Painter, r ui.Rect) {
			sp := specMemo.Peek()
			if !sp.active || sp.peakAlpha <= 0 || r.W <= 0 || r.H <= 0 {
				return
			}
			peak := sp.peakAlpha
			p.FillGradient(r, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{At: 0.00, Color: sp.tint.Alpha(peak)},
					{At: 0.24, Color: sp.tint.Alpha(peak * 0.94)},
					{At: 0.42, Color: sp.tint.Alpha(peak * 0.85)},
					{At: 0.60, Color: sp.tint.Alpha(peak * 0.54)},
					{At: 0.78, Color: sp.tint.Alpha(peak * 0.20)},
					{At: 0.90, Color: sp.tint.Alpha(peak * 0.05)},
					{At: 1.00, Color: sp.tint.Alpha(0)},
				},
			}, 0)
		})
		ui.Effect(func() {
			_ = specMemo.Get()
			el.Repaint()
		})
	})
}
