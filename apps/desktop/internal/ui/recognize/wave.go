package recognize

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/textmorph"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
)

// The wave is decoration. Only the central button takes focus or captures a
// click. Both layers share a fixed centre even when the audio level changes.
func (a View) recognizeWaveButton(diameter func() float32, label func() string, disabled func() bool, click func()) {
	c := ui.Current()
	r := &a.Store().Recognize
	side := func() style.Length { return style.Px(diameter()) }
	field := ui.Box().Key("recognize-wave").Style(
		style.Width(style.Fill), style.MaxWidth(1320), style.Margin(0, 0, -24, 0),
		style.Height(func() style.Length { return style.Px(diameter() * 2) }),
		style.Align(style.Center), style.Justify(style.Center),
	)
	var key ui.Element
	field.Children(func() {
		key = ui.ButtonBase().Key("recognize-medallion").Label(label).Disabled(disabled).
			Style(style.Width(side), style.Height(side), style.Radius(uitheme.RadiusFull),
				uikit.StPointerCursor, style.Hover(style.Scale(1.035)),
				style.Pressed(style.Scale(.96)), ui.Animate(&ui.Transition{
					Animation: ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut}, Pose: true,
				})).OnClick(click)
	})
	// A level change invalidates paint only. Decay between packets on the
	// frame clock, never on a timer or by rebuilding the surrounding layout.
	level := ui.NewAnimated(0, ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut})
	active := ui.NewAnimated(0, uikit.ControlSlide)
	ui.Effect(func() {
		_ = a.RevRecognize().Get()
		target := float32(0)
		if r.Listening && r.ListenLevel >= RecognizeSilenceThreshold {
			target = float32(math.Sqrt(float64(textmorph.Unit(r.ListenLevel))))
		}
		if c.Preferences().ReduceMotion || !a.PageMotion() {
			level.Jump(target)
		} else {
			level.Set(target)
		}
	})
	ui.Watch(func() bool { _ = a.RevRecognize().Get(); return r.Listening || r.Busy }, func(on, _ bool) {
		if c.Preferences().ReduceMotion || !a.PageMotion() {
			active.Jump(uikit.Pick[float32](on, 1, 0))
		} else {
			active.Set(uikit.Pick[float32](on, 1, 0))
		}
	})
	ui.Effect(func() {
		_ = a.RevRecognize().Get()
		_ = level.Get()
		field.Repaint()
	})
	ui.Effect(func() {
		_ = active.Get()
		key.Repaint()
	})
	var path ui.Path
	var phase float64
	var last time.Time
	var wasMoving bool
	field.Draw(func(p *ui.Painter, box ui.Rect) {
		amp := level.Peek()
		if r.Busy {
			amp = .32
		}
		warmingUp := r.Listening && r.ListenElapsed < recognizeSilenceNoticeAfter
		moving := amp > .001 || warmingUp || !r.Listening && p.Hovered()
		if moving && a.PageMotion() && !c.Preferences().ReduceMotion {
			if wasMoving && !last.IsZero() {
				phase += min(.05, max(0, p.Now().Sub(last).Seconds())) * (.48 + 3.2*float64(amp))
			}
			p.RepaintNext()
		}
		wasMoving = moving
		last = p.Now()

		drawRecognizeWave(p, box, &path, amp, phase)
	})
	key.Draw(func(p *ui.Painter, b ui.Rect) {
		accent := p.Theme().Resolve(uitheme.AdaptiveInk.Accent)
		white := style.RGB(255, 255, 255)
		rad := b.W / 2
		// The specular edge follows the same light as the pearl in the centre.
		blue := accent.Mix(style.RGB(37, 115, 255), .60)
		violet := accent.Mix(style.RGB(117, 52, 244), .58)
		p.Shadow(b, rad, 0, 10, 28, -4, blue.Alpha(.40))
		p.FillGradient(b, ui.LinearGradient{Angle: 142, Stops: []ui.GradientStop{
			{At: 0, Color: blue.Mix(style.RGB(66, 232, 255), .84)},
			{At: .46, Color: blue},
			{At: 1, Color: violet},
		}}, rad)
		p.FillRadialGradient(b, ui.RadialGradient{Center: ui.Point{X: .39, Y: .50}, Radius: rad * 1.24, Stops: []ui.GradientStop{
			{At: 0, Color: white.Alpha(0)},
			{At: .67, Color: white.Alpha(0)},
			{At: .91, Color: white.Alpha(.19)},
			{At: 1, Color: white.Alpha(.66)},
		}}, rad)
		p.Border(b, white.Alpha(.52), 1, rad)
		if a.StartAudioCapture() == nil && !r.Busy {
			p.Icon(uitheme.IcFolder, ui.Rect{X: b.X + .32*b.W, Y: b.Y + .32*b.H, W: .36 * b.W, H: .36 * b.H}, white)
			return
		}
		t := active.Peek()
		if t >= 1 {
			size := b.W * .242
			p.Fill(ui.Rect{X: b.X + rad - size/2, Y: b.Y + rad - size/2, W: size, H: size}, white, b.W*.031)
			return
		}
		// The sidebar's five rounded strokes fold into a single stop glyph.
		for i, h := range [...]float32{.12, .28, .44, .28, .12} {
			x := b.X + rad + float32(i-2)*b.W*textmorph.Lerp(.092, .045, t)
			w := b.W * textmorph.Lerp(.054, .062, t)
			height := b.H * textmorph.Lerp(h, .242, t)
			left, right := w/2, w/2
			if i > 0 {
				left *= 1 - t
			}
			if i < 4 {
				right *= 1 - t
			}
			p.FillRadii(ui.Rect{X: x - w/2, Y: b.Y + rad - height/2, W: w, H: height}, [4]float32{left, right, right, left}, white)
		}
	})
}

func drawRecognizeWave(p *ui.Painter, box ui.Rect, path *ui.Path, amp float32, phase float64) {
	cx, cy := box.X+box.W/2, box.Y+box.H/2
	r := box.H / 4
	accent := p.Theme().Resolve(uitheme.AdaptiveInk.Accent)
	disc := func(radius float32) ui.Rect {
		return ui.Rect{X: cx - radius, Y: cy - radius, W: 2 * radius, H: 2 * radius}
	}
	// Wash the full width in soft pools of light. Both gradients reach zero
	// before the field ends, including at the smallest viewport size.
	aqua := accent.Mix(style.RGB(12, 202, 248), .88)
	lilac := accent.Mix(style.RGB(171, 99, 252), .85)
	white := style.RGB(255, 255, 255)
	power := uikit.Pick[float32](p.Theme().Dark, .32, .24) + .10*amp
	for i, color := range []style.Color{aqua, lilac} {
		sign := float32(i*2 - 1)
		x := cx + sign*box.W*(.15+.03*float32(math.Sin(phase)))
		y := cy + sign*.18*r*float32(math.Cos(phase))
		d := 1.8 * r
		p.Transform(ui.Scaling(.32*box.W/d, 1).Around(x, y), func() {
			p.FillRadialGradient(ui.Rect{X: x - d, Y: y - d, W: 2 * d, H: 2 * d}, ui.RadialGradient{
				Radius: d, Stops: []ui.GradientStop{
					{At: 0, Color: color.Alpha(power)},
					{At: .48, Color: color.Alpha(.66 * power)},
					{At: 1, Color: color.Alpha(0)},
				},
			}, d)
		})
	}
	drawRecognizeRibbons(p, path, box, aqua, accent, lilac, amp, phase)
	p.FillRadialGradient(disc(1.96*r), ui.RadialGradient{
		Radius: 1.96 * r, Stops: []ui.GradientStop{
			{At: 0, Color: accent.Alpha(.48)},
			{At: .56, Color: accent.Alpha(.2 + .18*amp)},
			{At: 1, Color: accent.Alpha(0)},
		},
	}, 1.96*r)
	for i := range 2 {
		u := float32(i)
		radius := r * (1.36 + .29*u + .13*amp*float32(1+math.Sin(phase-2*float64(u))))
		p.Border(disc(radius), white.Alpha((.38+.30*amp)*(1-.62*u)), 1.15, radius)
	}
	rim := 1.115 * r
	p.FillGradient(disc(rim), ui.LinearGradient{Angle: 155, Stops: []ui.GradientStop{
		{At: 0, Color: white.Alpha(.75)}, {At: .47, Color: white.Alpha(.18)}, {At: 1, Color: white.Alpha(.64)},
	}}, rim)
	p.Border(disc(rim), white.Alpha(.75), 1.35, rim)
}

// Each translucent ribbon follows two curves with matching tangent joins.
// Its leading edge stays sharp as the microphone level stretches the curves.
func drawRecognizeRibbons(p *ui.Painter, path *ui.Path, box ui.Rect, left, mid, right style.Color, amp float32, phase float64) {
	cy := box.Y + box.H/2
	h := box.H * (.30 + .19*amp)
	gradient := func(alpha float32) ui.LinearGradient {
		return ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
			{At: 0, Color: left.Alpha(0)}, {At: .25, Color: left.Alpha(alpha)},
			{At: .50, Color: mid.Alpha(alpha)}, {At: .75, Color: right.Alpha(alpha)},
			{At: 1, Color: right.Alpha(0)},
		}}
	}
	x := func(t float32) float32 { return box.X + t*box.W }
	edge := func(k float64, reverse bool) {
		a := h * float32(math.Cos(k))
		b := h * float32(math.Sin(k+.48))
		c := h * float32(math.Cos(k+.82))
		if !reverse {
			path.MoveTo(x(0), cy).
				CubeTo(x(.18), cy+a*.46, x(.23), cy-b*.37-a*.76, x(.34), cy-b*.37).
				CubeTo(x(.45), cy-b*.37+a*.76, x(.56), cy+b*.24+c*.76, x(.68), cy+b*.24).
				CubeTo(x(.80), cy+b*.24-c*.76, x(.86), cy+c*.35, x(1), cy)
		} else {
			path.CubeTo(x(.86), cy+c*.35, x(.80), cy+b*.24-c*.76, x(.68), cy+b*.24).
				CubeTo(x(.56), cy+b*.24+c*.76, x(.45), cy-b*.37+a*.76, x(.34), cy-b*.37).
				CubeTo(x(.23), cy-b*.37-a*.76, x(.18), cy+a*.46, x(0), cy).Close()
		}
	}
	for i := range 4 {
		k := phase + float64(i)*1.38
		path.Reset()
		edge(k, false)
		edge(k+.92, true)
		p.FillPathGradient(path, gradient(.13+.09*amp))
	}
	path.Reset()
	for i := range 14 {
		edge(phase+float64(i)*.30, false)
	}
	p.StrokePathGradient(path, .9, gradient(.36+.3*amp))
	path.Reset()
	edge(phase+.60, false)
	edge(phase+3.92, false)
	white := style.RGB(255, 255, 255)
	p.StrokePathGradient(path, 1.6, ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
		{At: 0, Color: white.Alpha(0)}, {At: .26, Color: white.Alpha(.9)}, {At: .74, Color: white.Alpha(.9)}, {At: 1, Color: white.Alpha(0)},
	}})
}
