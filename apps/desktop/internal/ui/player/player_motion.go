package player

import (
	"context"
	"math"
	"runtime"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/textmorph"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
)

var deckEase = ui.CubicBezier(.31, .2, .17, 1)

// Keep the modal alive on the return trip. The album and its scroll position
// stay mounted underneath. Reversals pick up the current presentation value.
func (a View) PlayerOverlay(page ui.Element) {
	p := a.Player()
	if p == nil {
		return
	}
	c := ui.Current()
	// Once the player is opaque, skip painting the page behind it. Keep
	// layout alive so the mini cover is still a valid return destination.
	covered := ui.NewSignal(false)
	page.Style(s.When(covered.Get, s.Opacity(0)))
	ui.Show(func() bool { return p.Active() && a.Screen().Get() != uikit.ScreenSetup }, func() {
		// MyGo only drives a decoder attached to a window. The next source
		// must keep decoding even when the user collapses the cinema stage.
		ui.DynamicOn(p.NextVideo.Get, func(vp *ui.VideoPlayer) {
			if vp != nil {
				ui.Video(vp).Style(s.Position(s.Absolute), s.Width(1), s.Height(1), s.Opacity(0)).PassThrough(true)
			}
		})
		a.watchSlowPlayback()
		ui.Shortcut(0, ui.KeySpace, p.space)
		travel := ui.NewAnimated(0, ui.Animation{})
		ui.Watch(p.Expanded.Get, func(open, _ bool) {
			if open && p.OnExpand != nil {
				p.OnExpand()
			}
			target, dur, label := float32(0), 390*time.Millisecond, "Player collapse"
			if open {
				target, dur, label = 1, 460*time.Millisecond, "Player expand"
			}
			if !a.PageMotion() || c.Preferences().ReduceMotion || a.NoMotion() {
				travel.Jump(target)
				return
			}
			a.BeginMotionCapture(label, dur)
			travel.Animate(target, a.Slowed(ui.Animation{Duration: dur, Ease: deckEase}))
		})
		if p.Expanded.Peek() {
			travel.Jump(1)
		}
		ui.Show(func() bool { return p.Expanded.Get() || travel.Get() > 0 }, func() {
			ui.Watch(func() bool { return travel.Get() >= deckOpaqueAt }, func(opaque, _ bool) {
				covered.Set(opaque)
			})
			ui.OnCleanup(func() {
				covered.Set(false)
				p.Present.Set(false)
			})
			ui.Overlay(func() { a.nowPlaying(travel) })
		})
	})
}

func (a View) DeckReveal(visible func() bool, duration time.Duration, ease ui.Easing) func() float32 {
	target := func() float32 {
		if visible() {
			return 1
		}
		return 0
	}
	if !a.PageMotion() || a.NoMotion() {
		return target
	}
	// AnimateTo respects the live Reduce Motion preference on each change.
	return ui.AnimateTo(target, a.Slowed(ui.Animation{Duration: duration, Ease: ease})).Get
}

// Mount each pane on first use. Hidden keeps the measured rows and the
// scroll position without painting them or leaving invisible hit targets.
// A close uses the cover's own fade; only a direct tab change crossfades.
func (a View) DeckPane(kind PlayerPane, split func() float32, content func()) {
	p := a.Player()
	visited := ui.NewSignal(false)
	fade := ui.NewAnimated(0, a.Slowed(ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.CubicBezier(.32, .05, .68, .95)}))
	first := true
	ui.Watch(p.Pane.Get, func(next, _ PlayerPane) {
		if next == ClosedPane || next == SpatialPane {
			return
		}
		var target float32
		if next == kind {
			visited.Set(true)
			target = 1
		}
		// After centering the cover, opening the other pane should
		// never briefly reveal the last one underneath it.
		if first || split() <= paneFadeStart || !a.PageMotion() || a.NoMotion() || ui.Current().Preferences().ReduceMotion {
			fade.Jump(target)
		} else {
			fade.Set(target)
		}
		first = false
	})
	ui.Show(visited.Get, func() {
		off := func() bool { return p.Pane.Get() != kind }
		hidden := func() bool { return off() && (fade.Get() == 0 || split() <= paneFadeStart) }
		// Only tab changes blend two sets of text in the same space.
		// Keep the dimmer one soft, using a single layer for the pane.
		opacity := func() float32 { return textmorph.Smoothstep(.22, .98, fade.Get()) }
		blur := func() float64 {
			// Spend more of the transition on the last pixel of blur,
			// where a small change makes a large difference in sharpness.
			t := float64(1 - fade.Get())
			return 4.5*t*t*t + 1.5*math.Sqrt(t)
		}
		c := ui.Current()
		winSize := c.Size()
		pane := ui.Column().Hidden(hidden).IgnoreInput(off).AccessHidden(off).
			Style(
				s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0),
				s.Dynamic(func() s.Attr {
					if kind == QueuePane && winSize.Get().Width < 700 {
						return s.Of(s.Justify(s.Start), s.Padding(8, 0, 0, 0))
					}
					return s.Justify(s.Center)
				}),
				ui.LiveOpacity(opacity),
			)
		if runtime.GOOS != "js" {
			pane.Blur(blur)
		}
		if kind == QueuePane {
			// Keep the same grayscale glyphs at rest as during blending.
			// Otherwise Windows switches to ClearType on the last frame.
			pane.Cache()
		}
		pane.Children(content)
	})
}

func deckPart(el ui.Element, progress *ui.Animated, start, rise float32) ui.Element {
	shown := func() float32 { return textmorph.Unit((progress.Get() - start) / (1 - start)) }
	el.Style(s.Opacity(shown), s.Y(func() float32 { return (1 - shown()) * rise }))
	return deckPartBlur(el, shown)
}

func deckPartBlur(el ui.Element, shown func() float32) ui.Element {
	if runtime.GOOS != "js" {
		el.Blur(func() float64 { return float64((1 - shown()) * 4) })
	}
	return el
}

// Fade only the two edge rows. LiveOpacity multiplies the opening transition
// without changing the space reserved for the cover and lyrics.
func (a View) deckEdgeFade(root ui.Element, menuOpen func() bool, controls ...ui.Element) s.Attr {
	fade, _ := a.deckEdgeFadeState(root, menuOpen, controls...)
	return fade
}

func (a View) deckEdgeFadeState(root ui.Element, menuOpen func() bool, controls ...ui.Element) (s.Attr, *ui.Memo[bool]) {
	const idle = 3 * time.Second
	c := ui.Current()
	active, hidden := c.WindowActive(), c.WindowHidden()
	awake, held := ui.NewSignal(!hidden.Peek()), ui.NewSignal(false)
	var inside bool
	var deadline time.Time
	var cancel func()
	// Keep one wakeup per burst instead of allocating a timer per mouse move.
	var expire func()
	expire = func() {
		if left := deadline.Sub(c.Now()); left > 0 {
			cancel = c.After(left, expire)
			return
		}
		cancel = nil
		awake.Set(false)
	}
	wake := func() {
		if hidden.Peek() {
			return
		}
		deadline = c.Now().Add(idle)
		if cancel == nil {
			cancel = c.After(idle, expire)
		}
		awake.Set(true)
	}
	sleep := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		awake.Set(false)
	}
	ui.OnCleanup(sleep)
	// Start the initial chrome-visible countdown so opening Now Playing always
	// shows collapse/volume/pane controls immediately before gently fading out.
	if !hidden.Peek() {
		deadline = c.Now().Add(idle)
		cancel = c.After(idle, expire)
	}
	if a.Player() != nil {
		ui.Watch(a.Player().Expanded.Get, func(expanded, prev bool) {
			if expanded && !prev {
				wake()
			}
		})
	}
	// Crossing Spaces from the notch can expose the player before it
	// becomes key. Discard activity on blur, but let a fresh mouse move
	// over the visible player wake it without requiring keyboard focus.
	ui.Effect(func() {
		on, out := active.Get(), hidden.Get()
		if !on || out {
			sleep()
		}
	})
	var last ui.Point
	root.OnHover(func(in bool) {
		inside = in
		if !in {
			sleep()
		} else if active.Peek() {
			wake()
		}
	}).OnPointerMove(func(x, y float32) {
		// MyGo also replays the current position when modifiers change.
		at := ui.Point{X: x, Y: y}
		if at != last {
			last = at
			wake()
		}
	})

	// A press can outlive the timeout or leave the window during a volume
	// drag. Only keyboard focus, not a previous mouse click, pins the rows.
	shown := ui.NewMemo(func() bool {
		if hidden.Get() {
			return false
		}
		if awake.Get() {
			return true
		}
		if !active.Get() {
			return false
		}
		if held.Get() || menuOpen() || !c.Preferences().Hover() {
			return true
		}
		for _, el := range controls {
			if el.FocusVisible() {
				return true
			}
		}
		return false
	})
	for _, el := range controls {
		el.PassThrough(func() bool { return !shown.Get() }).OnPress(func(down bool) {
			held.Set(down)
			if !down && inside && active.Peek() {
				wake()
			}
		})
	}
	target := func() float32 {
		if shown.Get() {
			return 1
		}
		return 0
	}
	if !a.PageMotion() || a.NoMotion() {
		return ui.LiveOpacity(target), shown
	}
	return ui.LiveOpacity(ui.AnimateTo(target, a.Slowed(ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut}))), shown
}

func (a View) miniCover(size float32) {
	p := a.Player()
	box := ui.Box().Key("player-origin").Style(s.Width(size), s.Height(size), s.NoShrink(true), s.When(p.Present.Get, s.Opacity(0)))
	// Track mounted mini-player origins in a small stack so breakpoint handoffs
	// (e.g. mobilePlayerBar <-> playerTitleSlot <-> playerSlot in one frame)
	// always fall back to the remaining live origin on cleanup.
	p.origins = append(p.origins, box)
	p.Origin = box
	ui.OnCleanup(func() {
		out := p.origins[:0]
		for _, el := range p.origins {
			if el != box && el.Valid() {
				out = append(out, el)
			}
		}
		p.origins = out
		if p.Origin == box {
			if len(p.origins) > 0 {
				p.Origin = p.origins[len(p.origins)-1]
			} else {
				p.Origin = ui.Element{}
			}
		}
	})
	box.Children(func() {
		ui.DynamicOn(func() string { return p.Current().Cover }, func(string) { a.playerCover(p.CurrentSignal.Peek(), size) })
	})
}

// miniVideoPoster renders the active MV's widescreen poster underneath the
// sidebar mini-video surface so a paused/restored MV (before playback creates
// a decoded video frame) displays real artwork instead of a blank gray box.
func (a View) miniVideoPoster() {
	p := a.Player()
	if p == nil {
		return
	}
	var holdRel func()
	readURL := func() string { return p.Current().Cover }
	initURL := ui.Untrack(readURL)
	var initSig *ui.Signal[ui.ImageSource]
	if initURL != "" {
		_, px := a.ArtKey(initURL, 640)
		initSig, holdRel = a.HoldArt(initURL, px)
	}
	heldSig := ui.NewSignal(initSig)
	ui.OnCleanup(func() {
		if holdRel != nil {
			holdRel()
			holdRel = nil
		}
	})
	ui.Watch(readURL, func(next, prev string) {
		if next == prev {
			return
		}
		var newSig *ui.Signal[ui.ImageSource]
		var newRel func()
		if next != "" {
			_, px := a.ArtKey(next, 640)
			newSig, newRel = a.HoldArt(next, px)
		}
		if holdRel != nil {
			holdRel()
		}
		holdRel = newRel
		heldSig.Set(newSig)
	})
	resolved := func() ui.ImageSource {
		if sig := heldSig.Get(); sig != nil {
			if img := sig.Get(); img != nil {
				return img
			}
		}
		if url := readURL(); url != "" {
			return a.Art().Preview(url)
		}
		return nil
	}
	ui.Show(func() bool { return resolved() != nil }, func() {
		ui.Image(resolved).Fit(ui.Cover).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0))
	})
}

// Keep the still mounted while resolving a playlist song. The watch owns
// the optional read, so changing songs or closing the deck cancels it.
// A pending or late response can never light a different album.
func (a View) deckVideo() func() *ui.VideoPlayer {
	if a.Motion() == nil || a.NoMotion() {
		return func() *ui.VideoPlayer { return nil }
	}
	p := a.Player()
	master := ui.NewSignal("")
	type motionTrackKey struct {
		id, storefront, motion string
	}
	ui.Watch(func() motionTrackKey {
		if ui.Current().Preferences().ReduceMotion {
			return motionTrackKey{}
		}
		// Check the global switch before using even a cached album URL.
		if enabled, ok := a.ConfigVal("catalog.motion_artwork_enabled").(bool); ok && !enabled {
			return motionTrackKey{}
		}
		t := p.Current()
		return motionTrackKey{id: t.ID, storefront: t.Storefront, motion: t.Motion}
	}, func(t, _ motionTrackKey) {
		master.Set(t.motion)
		resolve := p.SongMotion
		if t.motion != "" || resolve == nil || t.storefront == "" || t.id == "" {
			return
		}
		read := ui.NewAsync[struct{}](nil, func(ctx context.Context, _ struct{}) (string, error) {
			return resolve(ctx, t.storefront, t.id), nil
		})
		ui.Watch(read.Get, func(url, _ string) { master.Set(url) })
	})
	return ui.NewMemo(func() *ui.VideoPlayer { return a.MotionPlayer(master.Get()) }).Get
}

var modeMotion = ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.CubicBezier(.28, .04, .21, 1)}

// The glass circle reflects playback state, not hover. Keep it centered
// on the fixed hit target while only the glyph moves.
func modeKey(key string, size, glyphSize float32, on func() bool, press func(), glyph func(*ui.Animated)) ui.Element {
	c := ui.Current()
	selected := ui.NewAnimated(uikit.Pick[float32](ui.Untrack(on), 1, 0), modeMotion)
	ui.Watch(on, func(active, _ bool) {
		selected.Animate(uikit.Pick[float32](active, 1, 0), uikit.ControlMotion(c, key, modeMotion))
	})
	b := transportKey(key, size, press).Checked(on)
	b.Children(func() {
		ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			s.Radius(uitheme.RadiusFull), deckGlass, ui.LiveOpacity(selected.Get))
		// Keep hover and motion on the same SVG. Scaling a layer of moving
		// children would resample it twice until their last frame.
		ui.Box().Style(s.Width(glyphSize), s.Height(glyphSize),
			s.TextColor(func() s.Color { return DeckWhite.Alpha(textmorph.Lerp(.76, 1, selected.Get())) })).
			Children(func() { glyph(selected) })
	})
	return b
}

func (p *Playback) shuffleKey() ui.Element {
	return p.shuffleKeySized("shuffle", 36, 18)
}

func (p *Playback) shuffleKeySized(key string, size, glyphSize float32) ui.Element {
	on := func() bool { return p.Status.Get().Shuffle }
	return modeKey(key, size, glyphSize, on, func() { p.Send("shuffle", onValue(!p.Status.Peek().Shuffle)) }, func(selected *ui.Animated) {
		// Separate the two paths briefly, then interlock them again.
		for i, ic := range []*ui.SVG{uitheme.IcShuffleDown, uitheme.IcShuffleUp} {
			ui.Icon(ic).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.FontSize(glyphSize), transportHover(),
				ui.LivePose(func() s.Transform {
					t := selected.Get()
					return s.Transform{X: float32(1-2*i) * (glyphSize / 3) * t * (1 - t)}
				}))
		}
	}).Label(locales.PlayerShuffle())
}

func (p *Playback) repeatKey() ui.Element {
	return p.repeatKeySized("repeat", 36, 18)
}

func (p *Playback) repeatKeySized(key string, size, glyphSize float32) ui.Element {
	c := ui.Current()
	repeat := func() int { return p.Status.Get().Repeat }
	one := func() bool { return repeat() == 1 }
	// The arrows are symmetric every half turn. Retarget from the current
	// angle on rapid cycles, without replacing the focused button or rotating 1.
	turns := ui.NewAnimated(0, modeMotion)
	ui.Watch(repeat, func(_, _ int) {
		turns.Animate(turns.Target()+1, uikit.ControlMotion(c, "Repeat", modeMotion))
	})
	return modeKey(key, size, glyphSize, func() bool { return repeat() != 0 }, func() {
		p.Send("repeat", float64((p.Status.Peek().Repeat+2)%3))
	}, func(selected *ui.Animated) {
		mark := ui.AnimateTo(func() float32 { return uikit.Pick[float32](one(), 1, 0) }, uikit.CtxSlowed(c, modeMotion))
		arrows := ui.Box().Style(s.Width(glyphSize), s.Height(glyphSize), transportHover())
		arrows.Draw(func(paint *ui.Painter, r ui.Rect) {
			drawRepeat(paint, r, turns.Peek(), DeckWhite.Alpha(textmorph.Lerp(.76, 1, selected.Peek())))
		})
		ui.Effect(func() { _ = turns.Get(); _ = selected.Get(); arrows.Repaint() })
		ui.Icon(icRepeatOne).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.FontSize(glyphSize), transportHover(),
			ui.LiveOpacity(mark.Get), ui.LivePose(func() s.Transform { return s.Transform{Scale: textmorph.Lerp(.5, 1, mark.Get())} }))
	}).Label(func() string { return uikit.Pick(one(), locales.PlayerRepeatOne(), locales.PlayerRepeat()) })
}

// Rotate the path before rasterizing. A rotated bitmap changes sharpness
// when the last frame switches back to an axis-aligned icon.
func drawRepeat(p *ui.Painter, r ui.Rect, turns float32, ink s.Color) {
	sin, cos := math.Sincos(math.Pi * float64(turns-float32(int(turns))))
	center, scale := r.Center(), r.W/16
	var path ui.Path
	for _, k := range []float32{scale, -scale} {
		at := func(x, y float32) (float32, float32) {
			return center.X + k*(x*float32(cos)-y*float32(sin)), center.Y + k*(x*float32(sin)+y*float32(cos))
		}
		cx, cy := at(-6, -4)
		x, y := at(-4, -4)
		path.MoveTo(at(-6, 0)).LineTo(at(-6, -2)).QuadTo(cx, cy, x, y).LineTo(at(5, -4))
		path.MoveTo(at(3, -6)).LineTo(at(5, -4)).LineTo(at(3, -2))
	}
	p.StrokePath(&path, 1.6*scale, ink)
}

// Exchange the glyph at its smallest point. A reversal follows the current
// scale, and buffering alone never changes the transport's play intent.
func (p *Playback) transportIcon(size float32, ink s.Color) {
	phase := ui.AnimateTo(func() float32 {
		if p.Playing() {
			return 1
		}
		return -1
	}, uikit.CtxSlowed(ui.Current(), ui.Animation{Duration: 290 * time.Millisecond, Ease: ui.CubicBezier(.22, 0, .16, 1)}))
	amount := func() float32 { v := phase.Get(); return max(v, -v) }
	ui.Icon(func() *ui.SVG {
		if phase.Get() > 0 {
			return uitheme.IcPlayerPause
		}
		return uitheme.IcPlayerPlay
	}).Style(s.FontSize(size), s.TextColor(ink), transportHover(),
		ui.LivePose(func() s.Transform { return s.Transform{Scale: textmorph.Lerp(.32, 1, amount())} }),
		ui.LiveOpacity(func() float32 { return textmorph.Lerp(.36, 1, amount()) }))
}

// A click advances one triangle. The leading tip shrinks away as the
// trailing one takes its place and a new tip grows from the other edge.
func (p *Playback) skipKey(key, label string, edge, size float32, ink s.Color, direction float32, press func()) ui.Element {
	ic := uitheme.IcSkipRight
	if direction < 0 {
		ic = uitheme.IcSkipLeft
	}
	steps := ui.NewAnimated(0, uikit.CtxSlowed(ui.Current(), ui.Animation{Duration: 300 * time.Millisecond, Ease: ui.CubicBezier(.28, .04, .21, 1)}))
	b := transportKey(key, edge, func() {
		// Each integer has the same pose. Retarget from the current
		// fraction on a fast second click instead of resetting the arrows.
		steps.Set(steps.Target() + 1)
		press()
	}).Label(label)
	end := func() bool { return direction > 0 && !p.HasNext() }
	if direction > 0 {
		b.Disabled(end).DimDisabled(false)
	}
	b.Children(func() {
		ui.Box().Style(s.Width(edge), s.Height(edge), transportHover()).Children(func() {
			t := func() float32 { v := steps.Get(); return v - float32(int(v)) }
			inset := (edge - size) / 2
			glyph := s.Of(s.Position(s.Absolute), s.Left(inset), s.Top(inset), s.FontSize(size))
			// Finish the last skip, then tint one silhouette. Two translucent
			// arrows brighten the join; fading the button adds a group layer.
			ui.Show(func() bool { return end() && steps.Settled() }, func() {
				ui.Icon(uitheme.IcNext).Style(glyph, s.TextColor(ink.Alpha(.32)))
			}, func() {
				for i := -1; i <= 1; i++ {
					scale := func() float32 {
						switch i {
						case -1:
							return textmorph.Smoothstep(.18, 1, t())
						case 1:
							return 1 - textmorph.Smoothstep(0, .72, t())
						default:
							return 1
						}
					}
					ui.Icon(ic).Style(glyph, s.TextColor(ink),
						ui.LiveOpacity(scale), ui.LivePose(func() s.Transform {
							k, x := scale(), t()-.5
							if i != 0 {
								x = float32(i) * (1 - .5*k)
							}
							return s.Transform{X: direction * size * .46 * x, Scale: max(.01, k)}
						}))
				}
			})
		})
	})
	return b
}

func (a View) deckCover(width func() float32, progress *ui.Animated, ready *ui.Signal[bool]) func() ui.Rect {
	p := a.Player()
	scale := ui.AnimateTo(func() float32 {
		if p.Playing() {
			return 1
		}
		return .84
	}, a.Slowed(ui.Animation{Duration: 380 * time.Millisecond, Ease: deckEase}))
	place := func(slot ui.Element) widgets.Placement {
		k := progress.Get()
		size := width()
		z := scale.Get()
		r := widgets.Placement{X: size * (1 - z) / 2, Y: size * (1 - z) / 2, Scale: z, Radius: 14}
		if k >= 1 || !p.Origin.Valid() {
			return r
		}
		from, to := p.Origin.Bounds(), slot.LayoutBounds()
		// LayoutBounds is empty until the new slot has been laid out.
		// Keep the original mini cover for that frame.
		if k == 0 || slot.Size().Get().Width == 0 || to.W <= 0 {
			return widgets.Placement{}
		}
		if from.W <= 0 {
			return r
		}
		r.X = textmorph.Lerp(from.X-to.X, r.X, k)
		r.Y = textmorph.Lerp(from.Y-to.Y, r.Y, k)
		r.Scale = textmorph.Lerp(from.W/size, z, k)
		r.Radius = textmorph.Lerp(from.W/8, r.Radius, k)
		return r
	}
	video := a.deckVideo()
	slot := widgets.ShowCover(func() widgets.Cover {
		t := p.Current()
		size := width()
		return widgets.Cover{ArtTemplate: t.Cover, ArtPx: int(size * 2), Image: a.Art().Preview(t.Cover), ArtKey: a.ArtKey, HoldArt: a.HoldArt,
			Video: video(), HoldVideo: a.HoldMotion, VideoFadeOut: 1 - textmorph.Unit((progress.Get()-.2)/.7),
			Placeholder: DeckMuted.Alpha(.1), Color: 1, Size: size, Radius: 14, Place: place}
	}).Key("player-artwork").Label(locales.AlbumArtworkLabel())
	size := slot.Size()
	ui.Watch(func() bool { return size.Get().Width > 0 }, func(ok, _ bool) { ready.Set(ok) })
	ui.OnCleanup(func() { ready.Set(false) })
	return func() ui.Rect {
		box, pose := slot.LayoutBounds(), place(slot)
		return ui.Rect{X: box.X + pose.X, Y: box.Y + pose.Y, W: box.W * pose.Scale, H: box.H * pose.Scale}
	}
}
