package settings

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/locales"
)

type themeHSVA struct{ h, s, v, a float64 }

func colorToHSVA(c style.Color) themeHSVA {
	r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
	hi, lo := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	d := hi - lo
	var h float64
	switch {
	case d == 0:
	case hi == r:
		h = 60 * math.Mod((g-b)/d, 6)
	case hi == g:
		h = 60 * ((b-r)/d + 2)
	default:
		h = 60 * ((r-g)/d + 4)
	}
	if h < 0 {
		h += 360
	}
	s := 0.0
	if hi > 0 {
		s = d / hi
	}
	return themeHSVA{h, s, hi, float64(c.A) / 255}
}

func (x themeHSVA) toColor() style.Color {
	c := x.v * x.s
	h := math.Mod(x.h, 360) / 60
	y := c * (1 - math.Abs(math.Mod(h, 2)-1))
	var r, g, b float64
	switch {
	case h < 1:
		r, g = c, y
	case h < 2:
		r, g = y, c
	case h < 3:
		g, b = c, y
	case h < 4:
		g, b = y, c
	case h < 5:
		r, b = y, c
	default:
		r, b = c, y
	}
	m := x.v - c
	byte8 := func(v float64) uint8 { return uint8(math.Round(math.Max(0, math.Min(1, v)) * 255)) }
	return style.RGBA(byte8(r+m), byte8(g+m), byte8(b+m), float32(x.a))
}

func (x themeHSVA) clamp() themeHSVA {
	x.s = max(0, min(1, x.s))
	x.v = max(0, min(1, x.v))
	x.a = max(0, min(1, x.a))
	return x
}

func colorHexString(c style.Color) string {
	if c.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
}

func drawCheckers(p *ui.Painter, r ui.Rect, size float32) {
	p.Fill(r, style.RGB(255, 255, 255), 0)
	for y, row := r.Y, 0; y < r.Y+r.H; y, row = y+size, row+1 {
		for x, col := r.X, 0; x < r.X+r.W; x, col = x+size, col+1 {
			if (row+col)%2 == 0 {
				p.Fill(ui.Rect{X: x, Y: y, W: min(size, r.X+r.W-x), H: min(size, r.Y+r.H-y)}, style.RGB(204, 204, 204), 0)
			}
		}
	}
}

var themePickerSwatches = [...]string{
	"#ef4444", "#f97316", "#eab308", "#22c55e", "#14b8a6", "#3b82f6",
	"#6366f1", "#a855f7", "#ec4899", "#92400e", "#71717a", "#000000",
}

// ThemeColorWell renders a swatch button that opens a fully localized color
// picker popover (Hue / Opacity / Hex labels follow AMDL's active locale).
func ThemeColorWell(color *ui.Signal[style.Color], label string, onChange func()) ui.Element {
	open := ui.NewSignal(false)
	b := ui.ButtonBase().Role(ui.RoleColorWell).Label(label).Style(
		style.Padding(4), style.Radius(uitheme.RadiusInner),
		style.Background(uitheme.AdaptiveInk.Raise2), style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line2),
		style.NoShrink(true), style.Cursor(style.CursorPointer),
		style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
	)
	b.Description(func() string { return colorHexString(color.Get()) })
	b.OnClick(func() { open.Set(!open.Peek()) })
	b.Children(func() {
		chip := ui.Box().Style(style.Width(36), style.Height(20), style.Radius(uitheme.RadiusInner), style.Overflow(style.Clip), style.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
			drawCheckers(p, r, 5)
			p.Fill(r, color.Peek(), 0)
		})
		ui.Effect(func() { color.Get(); chip.Repaint() })
	})
	ui.Popover(b, open, func(panel ui.Element) {
		panel.Style(
			style.Padding(12), style.Radius(uitheme.RadiusCard),
			style.Background(uitheme.AdaptiveInk.Dialog),
			style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line2),
		)
		themeColorPicker(color, onChange)
	})
	return b
}

func themeColorPicker(color *ui.Signal[style.Color], onChange func()) {
	hsv := ui.NewSignal(colorToHSVA(color.Peek()))
	var own style.Color
	ui.Watch(color.Get, func(v, _ style.Color) {
		if v != own {
			hsv.Set(colorToHSVA(v))
		}
	})
	choose := func(x themeHSVA) {
		x = x.clamp()
		hsv.Set(x)
		own = x.toColor()
		color.Set(own)
		if onChange != nil {
			onChange()
		}
	}

	ui.Column().Style(style.Gap(10), style.Width(240), style.NoShrink(true)).Children(func() {
		// 2D Saturation / Brightness square.
		sq := ui.Box().Focusable().Role(ui.RoleSlider).Label(locales.SettingsThemeColorHex()).Style(
			style.Height(160), style.Radius(uitheme.RadiusInner), style.Cursor(style.CursorCrosshair),
		)
		sq.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerCancel || ev.Button != 0 {
				return
			}
			b := sq.LayoutBounds()
			if b.W <= 0 || b.H <= 0 {
				return
			}
			x := hsv.Peek()
			x.s = float64(ev.X / b.W)
			x.v = 1 - float64(ev.Y/b.H)
			choose(x)
		})
		sq.OnKey(func(k ui.KeyEvent) bool {
			if k.Mods != 0 {
				return false
			}
			x := hsv.Peek()
			switch k.Key {
			case ui.KeyLeft:
				x.s -= 0.02
			case ui.KeyRight:
				x.s += 0.02
			case ui.KeyUp:
				x.v += 0.02
			case ui.KeyDown:
				x.v -= 0.02
			default:
				return false
			}
			choose(x)
			return true
		})
		sq.Draw(func(p *ui.Painter, r ui.Rect) {
			x := hsv.Peek()
			pure := themeHSVA{x.h, 1, 1, 1}.toColor()
			p.Clip(r, uitheme.RadiusInner, func() {
				p.Fill(r, pure, 0)
				p.FillGradient(r, ui.LinearGradient{From: style.RGB(255, 255, 255), To: style.RGBA(255, 255, 255, 0), Angle: 90}, 0)
				p.FillGradient(r, ui.LinearGradient{From: style.RGBA(0, 0, 0, 0), To: style.RGB(0, 0, 0), Angle: 180}, 0)
			})
			cx, cy := r.X+r.W*float32(x.s), r.Y+r.H*float32(1-x.v)
			const d = 14
			p.Border(ui.Rect{X: cx - d/2, Y: cy - d/2, W: d, H: d}, style.RGB(255, 255, 255), 2, d/2)
			p.Border(ui.Rect{X: cx - d/2 - 1, Y: cy - d/2 - 1, W: d + 2, H: d + 2}, style.RGBA(0, 0, 0, 0.3), 1, d/2+1)
		})
		ui.Effect(func() { _ = hsv.Get(); sq.Repaint() })

		// Localized Hue & Opacity channel sliders.
		hues := [...]style.Color{
			style.RGB(255, 0, 0), style.RGB(255, 255, 0), style.RGB(0, 255, 0),
			style.RGB(0, 255, 255), style.RGB(0, 0, 255), style.RGB(255, 0, 255), style.RGB(255, 0, 0),
		}
		themeChannelSlider(locales.SettingsThemeColorHue, 360, func() float64 { return hsv.Get().h }, func(h float64) {
			x := hsv.Peek()
			x.h = h
			choose(x)
		}, func(p *ui.Painter, r ui.Rect) {
			w := r.W / 6
			for i := range 6 {
				p.FillGradient(ui.Rect{X: r.X + w*float32(i), Y: r.Y, W: w + 0.5, H: r.H}, ui.LinearGradient{From: hues[i], To: hues[i+1], Angle: 90}, 0)
			}
		})
		themeChannelSlider(locales.SettingsThemeColorOpacity, 1, func() float64 { return hsv.Get().a }, func(a float64) {
			x := hsv.Peek()
			x.a = a
			choose(x)
		}, func(p *ui.Painter, r ui.Rect) {
			x := hsv.Peek()
			opaque := themeHSVA{x.h, x.s, x.v, 1}.toColor()
			drawCheckers(p, r, 6)
			p.FillGradient(r, ui.LinearGradient{From: opaque.Alpha(0), To: opaque, Angle: 90}, 0)
		})

		// Hex chip + input.
		ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
			chip := ui.Box().Style(
				style.Width(28), style.Height(28), style.Radius(uitheme.RadiusInner),
				style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line2), style.Overflow(style.Clip), style.NoShrink(true),
			).Draw(func(p *ui.Painter, r ui.Rect) {
				drawCheckers(p, r, 6)
				p.Fill(r, color.Peek(), 0)
			})
			ui.Effect(func() { color.Get(); chip.Repaint() })
			text := ui.NewSignal(colorHexString(color.Peek()))
			var typed style.Color
			in := ui.TextInput(text)
			in.Label(locales.SettingsThemeColorHex).Style(style.Grow(1))
			ui.Watch(text.Get, func(s, _ string) {
				if v, err := style.ParseHex(s); err == nil && v != color.Peek() {
					typed = v
					choose(colorToHSVA(v))
				}
			})
			ui.Watch(color.Get, func(v, _ style.Color) {
				if v != typed {
					text.Set(colorHexString(v))
				}
			})
			in.OnFocus(func(on bool) {
				if !on {
					typed = style.Color{}
					text.Set(colorHexString(color.Peek()))
				}
			})
		})

		// Quick swatches.
		chosen := ui.NewSelector[style.Color](color)
		for row := range 2 {
			ui.Row().Style(style.Gap(6)).Children(func() {
				for i := row * 6; i < row*6+6; i++ {
					hex := themePickerSwatches[i]
					v := style.Hex(hex)
					ui.ButtonBase().Label(hex).Checked(func() bool { return chosen.Is(v) }).Style(
						style.Grow(1), style.Height(20), style.Radius(uitheme.RadiusInner),
						style.Background(v), style.Cursor(style.CursorPointer),
						style.Checked(style.BorderWidth(2), style.BorderColor(uitheme.AdaptiveInk.Fg)),
					).OnClick(func() {
						choose(colorToHSVA(v))
					})
				}
			})
		}
	})
}

func themeChannelSlider(label func() string, top float64, get func() float64, set func(float64), track func(p *ui.Painter, r ui.Rect)) {
	const knob = 12
	el := ui.Box().Focusable().Role(ui.RoleSlider).Label(label).Style(
		style.Height(16), style.Padding(0, 6), style.Cursor(style.CursorPointer),
	)
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerCancel || ev.Button != 0 {
			return
		}
		w := el.LayoutBounds().W - knob
		set(top * float64(max(0, min((ev.X-knob/2)/max(w, 1), 1))))
	})
	el.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		v := get()
		switch k.Key {
		case ui.KeyRight, ui.KeyUp:
			v = min(top, v+top/100)
		case ui.KeyLeft, ui.KeyDown:
			v = max(0, v-top/100)
		default:
			return false
		}
		set(v)
		return true
	})
	var v float64
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		bar := ui.Rect{X: r.X, Y: r.Y + 2, W: r.W, H: r.H - 4}
		p.Clip(bar, bar.H/2, func() { track(p, bar) })
		x := r.X + knob/2 + (r.W-knob)*float32(v/top)
		k := ui.Rect{X: x - knob/2, Y: r.Y + r.H/2 - knob/2, W: knob, H: knob}
		p.Shadow(k, knob/2, 0, 1, 3, 0, style.RGBA(0, 0, 0, 0.3))
		p.Fill(k, style.RGB(255, 255, 255), knob/2)
	})
	ui.Effect(func() {
		v = get()
		el.Repaint()
	})
}
