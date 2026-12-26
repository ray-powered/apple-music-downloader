package player

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/playerstate"
	spatialui "amdl/apps/desktop/internal/ui/spatial"
	"amdl/apps/desktop/internal/ui/textmorph"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/format"
)

// capsuleSliderShader draws a rounded capsule slider track and its played fill
// in a single analytic SDF pass, avoiding per-frame CPU StrokePath rasterization
// and shape-atlas churn while keeping fractional height growth smooth on hover.
var capsuleSliderShader = widgets.MustPrepareShader(`package main

var Rail vec4     // ax, bx, cy, radius (in box-local DIPs)
var FillCut vec2  // cutX (in box-local DIPs), hasFill (>0.5)
var Unfilled vec4 // straight sRGB RGBA
var Filled vec4   // straight sRGB RGBA

func Fragment(dst vec4, pos vec2) vec4 {
	px := 1.0 / max(pixelScale(), 1.0)
	cx := clamp(pos.x, Rail.x, Rail.y)
	dist := length(pos-vec2(cx, Rail.z)) - Rail.w
	cov := clamp(0.5-dist/px, 0.0, 1.0)
	if cov <= 0.0 {
		return vec4(0.0)
	}
	ua := clamp(Unfilled.a*cov, 0.0, 1.0)
	out := vec4(Unfilled.rgb*ua, ua)
	if FillCut.y > 0.5 {
		cutMask := clamp(0.5+(FillCut.x-pos.x)/px, 0.0, 1.0)
		fa := clamp(Filled.a*cov*cutMask, 0.0, 1.0)
		out = vec4(Filled.rgb*fa, fa) + out*(1.0-fa)
	}
	return out
}
`)

var (
	csRail     = capsuleSliderShader.Uniform("Rail")
	csFillCut  = capsuleSliderShader.Uniform("FillCut")
	csUnfilled = capsuleSliderShader.Uniform("Unfilled")
	csFilled   = capsuleSliderShader.Uniform("Filled")
)

func PaintCapsuleSlider(paint *ui.Painter, vals **shader.Values, r ui.Rect, h, frac float32, unfilled, filled s.Color) {
	if r.W < h || h <= 0 {
		return
	}
	if paint.Accelerated() {
		PaintCapsuleSliderShader(paint, vals, r, h, frac, unfilled, filled)
		return
	}
	// Software/CPU renderers run fragment shaders in MyGo's Go interpreter
	// (~17x slower than native CPU strokes); fall back to StrokePath there.
	var rail ui.Path
	y := r.Center().Y
	rail.MoveTo(r.X+h/2, y).LineTo(r.X+r.W-h/2, y)
	paint.StrokePath(&rail, h, unfilled)
	if frac > 0 {
		played := r
		played.W *= spatialui.Clamp32(frac, 0, 1)
		paint.Clip(played, 0, func() { paint.StrokePath(&rail, h, filled) })
	}
}

func PaintCapsuleSliderShader(paint *ui.Painter, vals **shader.Values, r ui.Rect, h, frac float32, unfilled, filled s.Color) {
	sc := paint.Scale()
	if sc <= 0 {
		sc = 1
	}
	y := r.Center().Y
	pad := float32(2)
	x0 := float32(math.Floor(float64((r.X-pad)*sc))) / sc
	y0 := float32(math.Floor(float64((y-h/2-pad)*sc))) / sc
	x1 := float32(math.Ceil(float64((r.X+r.W+pad)*sc))) / sc
	y1 := float32(math.Ceil(float64((y+h/2+pad)*sc))) / sc
	box := ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	if box.W <= 0 || box.H <= 0 {
		return
	}
	if *vals == nil {
		*vals = capsuleSliderShader.NewValues()
	}
	frac = spatialui.Clamp32(frac, 0, 1)
	var cutX, hasFill float32
	if frac > 0 {
		hasFill = 1
		if frac >= 1 {
			cutX = box.W + 4
		} else {
			cutX = r.X + r.W*frac - box.X
		}
	}
	(*vals).
		Vec4(csRail, r.X+h/2-box.X, r.X+r.W-h/2-box.X, y-box.Y, h/2).
		Vec2(csFillCut, cutX, hasFill).
		Color(csUnfilled, unfilled).
		Color(csFilled, filled)
	capsuleSliderShader.Draw(paint, box, shader.Options{Values: *vals})
}

func (p *Playback) volumeIcon(size float32) {
	ui.Box().Style(s.Width(size), s.Height(size)).Children(func() {
		layer := s.Of(s.Position(s.Absolute), s.Left(0), s.Top(0), s.FontSize(size))
		ui.Icon(uitheme.IcSpeaker).Style(layer)
		ui.Show(func() bool { return p.Status.Get().Volume == 0 }, func() {
			ui.Icon(uitheme.IcMuteMark).Style(layer, glyphHover(160*time.Millisecond, s.X(1)))
		}, func() {
			ui.Icon(uitheme.IcWaveNear).Style(layer, glyphHover(145*time.Millisecond, s.X(.75)))
			ui.Icon(uitheme.IcWaveFar).Style(layer, glyphHover(190*time.Millisecond, s.X(1.75)))
		})
	})
}

func (p *Playback) volumeRow(full bool) (mute, volume ui.Element) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
		label := func() string {
			if p.Status.Get().Volume == 0 {
				return locales.PlayerUnmute()
			}
			return locales.PlayerMute()
		}
		color, control := uitheme.AdaptiveInk.Muted, VolumeSlider
		winSize := ui.Current().Size()
		if full {
			color, control = DeckWhite, deckVolume
		}
		mute = transportKey("mute", 28, func() {
			if v := p.State.Peek().Volume; v > 0 {
				p.PreMuteVolume = v
				p.Send("volume", 0)
			} else {
				v = p.PreMuteVolume
				if v == 0 {
					v = listening.DefaultVolume
				}
				p.Send("volume", v)
			}
		}).Label(label).Style(s.TextColor(color),
			s.When(func() bool { return full && NarrowPlayer(winSize.Get()) }, s.Width(36), s.Height(36), s.Radius(uitheme.RadiusFull)),
		).Children(func() { p.volumeIcon(17) })
		volume, _, _ = p.PlayerSlider(control)
	})
	return mute, volume
}

type playerSliderKind int

const (
	VolumeSlider playerSliderKind = iota
	deckVolume
	miniTimeline
	fullTimeline
	notchTimeline
)

// Use a real slider for keyboard and accessibility. The decoder reports
// position four times a second, but while scrubbing the pointer alone owns
// the thumb. Apply volume live. Commit a seek only on release, and never
// seek a song that started mid-drag.
func (p *Playback) PlayerSlider(kind playerSliderKind) (ui.Element, func() string, func() string) {
	var el ui.Element
	_, display, remaining := p.playerSliderWith(kind, func(mount func() ui.Element, _, _ func() string) {
		el = mount()
	})
	return el, display, remaining
}

func (p *Playback) notchTimelineRow() {
	p.playerSliderWith(notchTimeline, func(mount func() ui.Element, display, remaining func() string) {
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
			uikit.MonoFn(display, 10.5).Style(s.TextColor(DeckMuted), s.Width(32), s.NoShrink(true))
			mount()
			uikit.MonoFn(remaining, 10.5).Style(s.TextColor(DeckMuted), s.Width(38), s.NoShrink(true), s.TextAlign(s.End))
		})
	})
}

func (p *Playback) playerSliderWith(kind playerSliderKind, layout func(mount func() ui.Element, display, remaining func() string)) (ui.Element, func() string, func() string) {
	seek := kind == fullTimeline || kind == miniTimeline || kind == notchTimeline
	key, label := "volume", locales.PlayerVolume()
	if seek {
		key, label = "seek", locales.PlayerSeek()
	}
	limit := ui.NewMemo(func() float64 {
		if seek {
			return p.Status.Get().Duration.Seconds()
		}
		return 100
	}).Get
	peekLimit := func() float64 {
		if seek {
			return p.Status.Peek().Duration.Seconds()
		}
		return 100
	}
	read := func() float64 {
		if seek {
			return p.State.Get().Position.Seconds()
		}
		return p.Status.Get().Volume * 100
	}
	at := ui.NewSignal(ui.Untrack(read))
	var dragging bool
	type selection struct {
		song   string
		index  int
		id     uint64
		target *playerstate.SeekTarget
	}
	current := func() selection {
		st := p.State.Peek()
		return selection{st.ID, st.Index, st.SelectionID, st.SeekTarget}
	}
	var drag selection
	cancel := func() {
		if drag.target != nil {
			drag.target.Prepare(-1)
		}
		drag = selection{}
	}
	if seek {
		ui.OnCleanup(cancel)
	}
	update := func() {
		if p.Send == nil {
			return
		}
		v := at.Peek()
		if seek {
			if p.State.Peek().Duration > 0 {
				p.Send("seek", v)
			}
		} else {
			p.Send("volume", v/100)
		}
	}
	display := func() string {
		if seek {
			return format.Duration(time.Duration(at.Get() * float64(time.Second)).Truncate(time.Second))
		}
		return fmt.Sprintf("%.0f%%", at.Get())
	}
	remaining := func() string {
		if limit() <= 0 {
			return "–:––"
		}
		return "−" + format.Duration(time.Duration(max(0, limit()-at.Get())*float64(time.Second)).Round(time.Second))
	}
	var opts ui.SliderOptions
	if !seek {
		opts.Step = 1
	}
	// SliderBase maps pointer positions inside the padding. Keep that range
	// identical to the painted rail, edge to edge under the artwork.
	inset := float32(5)
	if kind == fullTimeline || kind == notchTimeline {
		inset = 0
	}
	c := ui.Current()
	winSize := c.Size()
	hitHeight := func() s.Length {
		if kind == notchTimeline {
			return s.Px(20)
		}
		// Only the narrow layout reserves 40 DIP for the inline controls.
		if NarrowPlayer(winSize.Get()) {
			return s.Px(40)
		}
		return s.Px(20)
	}
	var track ui.Element
	mount := func() ui.Element {
		track = ui.SliderBase(at, 0, limit, opts).Key("player-"+key).Label(label).Value(display).
			Style(s.Grow(1), s.MinWidth(0), s.Height(hitHeight), s.Padding(0, inset), s.Cursor(s.CursorPointer)).
			Disabled(func() bool { return limit() <= 0 })
		hover, down := ui.NewSignal(false), ui.NewSignal(false)
		track.OnHover(hover.Set)
		touch := ui.AnimateTo(func() float32 {
			if down.Get() {
				return 2
			}
			if hover.Get() {
				return 1
			}
			return 0
		}, uikit.CtxSlowed(ui.Current(), ui.Animation{Duration: 145 * time.Millisecond, Ease: ui.EaseOut}))
		track.OnPointer(func(e ui.PointerEvent) {
			switch e.Kind {
			case ui.PointerPress:
				if e.Button == 0 {
					if kind == miniTimeline && p.onMiniSeekPress != nil {
						p.onMiniSeekPress()
					}
					if seek {
						drag = current()
					}
					dragging = true
					down.Set(true)
				}
			case ui.PointerRelease, ui.PointerCancel:
				if !dragging {
					return
				}
				st := p.State.Peek()
				if seek {
					if e.Kind == ui.PointerRelease && drag == current() && st.Duration > 0 {
						drag = selection{}
						update()
					} else {
						cancel()
						at.Set(read())
					}
				}
				dragging = false
				down.Set(false)
			}
		})
		track.OnChange(func() {
			if !seek || !dragging {
				update()
			} else if drag.target != nil && drag == current() {
				drag.target.Prepare(time.Duration(at.Peek() * float64(time.Second)))
			}
		})
		ui.WatchFunc(read, func(now, _ float64) {
			if !dragging {
				at.Set(now)
			} else if seek && drag != current() {
				cancel()
			}
		}, nil)
		var sliderVals *shader.Values
		track.Draw(func(paint *ui.Painter, r ui.Rect) {
			k := touch.Peek()
			if track.FocusVisible() {
				k = max(k, 1)
			}
			h, ink, unfilled := float32(4), uitheme.AdaptiveInk.Fg, uitheme.AdaptiveInk.Fg.Alpha(.18+.04*k)
			switch kind {
			case miniTimeline:
				h, ink = 3, uitheme.AdaptiveInk.Accent
			case notchTimeline:
				h = 4
				ink, unfilled = DeckWhite.Alpha(.9+.1*min(1, k)), DeckWhite.Alpha(.24+.04*k)
			case fullTimeline, deckVolume:
				if kind == fullTimeline {
					h = 6
				}
				ink, unfilled = DeckWhite.Alpha(.9+.1*min(1, k)), DeckWhite.Alpha(.26+.04*k)
			}
			// Grow a single capsule around the centerline. Cut the played part
			// at the exact pointer position, even within either rounded end.
			h += 2 * k
			r.X += inset
			r.W = max(0, r.W-2*inset)
			var frac float32
			if maxV := peekLimit(); maxV > 0 {
				frac = textmorph.Unit(float32(at.Peek() / maxV))
			}
			PaintCapsuleSlider(paint, &sliderVals, r, h, frac, unfilled, ink)
		})
		ui.Effect(func() { _ = at.Get(); _ = limit(); _ = touch.Get(); track.Repaint() })
		return track
	}
	layout(mount, display, remaining)
	return track, display, remaining
}
