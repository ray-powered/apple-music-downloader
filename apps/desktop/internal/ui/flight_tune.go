package ui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/textmorph"
)

const (
	// Vector scene snapshots hold only compact display lists + owned glyph
	// atlases (no full-window RGBA framebuffers), so 180 frames cover up to
	// 3s at 60fps or 1.5s at 120Hz ProMotion with negligible memory.
	motionRecMaxFrames = 180
	tunePanelWidth     = 320
	tuneScrubTrackW    = tunePanelWidth - 24
)

var icTunePlay = icon(`<path d="M5.5 3.8 12.2 8 5.5 12.2z"/>`)

type motionCapturedFrame struct {
	at  time.Duration  // virtual (1x) animation timestamp in 0..duration
	img ui.ImageSource // decoded/raw frame bitmap
}

// motionRecorder captures exact animation-bounded frame clips whenever the
// Ctrl+Option+M panel is open, stopping cleanly as soon as the active
// transition finishes so ambient loops (such as skeleton shimmer) never extend
// the timeline.
type motionRecorder struct {
	label    string
	frames   []motionCapturedFrame
	duration time.Duration

	recording   bool
	finishing   bool
	finalizing  bool
	gen         uint64
	startAt     time.Time
	slow        float32
	expectedDur time.Duration
	minWallGap  time.Duration
	lastCapWall time.Time
	pendingAt   time.Duration
	recLoop     *ui.FrameLoop

	viewing    bool
	playing    bool
	cursor     int
	playPos    time.Duration
	playLastAt time.Time
	playLoop   *ui.FrameLoop
}

func (r *motionRecorder) isRecording() bool {
	return r.recording || r.finalizing
}

func (r *motionRecorder) stopRecording() {
	r.gen++
	r.recording = false
	r.finishing = false
	r.finalizing = false
	if r.recLoop != nil {
		r.recLoop.Stop()
	}
}

func (r *motionRecorder) stopPlayback(exitViewing bool) {
	r.playing = false
	if r.playLoop != nil {
		r.playLoop.Stop()
	}
	if exitViewing {
		r.viewing = false
	}
}

func (r *motionRecorder) clear() {
	r.stopRecording()
	r.stopPlayback(true)
	r.label = ""
	r.frames = nil
	r.duration = 0
	r.cursor = 0
	r.playPos = 0
}

func (r *motionRecorder) currentBitmap() ui.ImageSource {
	if !r.viewing || len(r.frames) == 0 {
		return nil
	}
	idx := max(0, min(r.cursor, len(r.frames)-1))
	return r.frames[idx].img
}

func (r *motionRecorder) currentAt() time.Duration {
	if len(r.frames) == 0 {
		return 0
	}
	idx := max(0, min(r.cursor, len(r.frames)-1))
	return r.frames[idx].at
}

func (r *motionRecorder) frac() float32 {
	if r.isRecording() {
		if r.expectedDur <= 0 {
			return 0
		}
		return textmorph.Unit(float32(r.pendingAt) / float32(r.expectedDur))
	}
	if len(r.frames) == 0 || r.duration <= 0 {
		return 0
	}
	if !r.viewing {
		return 1
	}
	return textmorph.Unit(float32(r.currentAt()) / float32(r.duration))
}

func ctxSlowed(c *ui.Context, anim ui.Animation) ui.Animation {
	return controlMotion(c, "", anim)
}

// A control can be part of a longer recording (e.g. a search tab also
// moves the results). Never truncate that clip for the shorter gesture.
func controlMotion(c *ui.Context, label string, anim ui.Animation) ui.Animation {
	if a := windowApp(c); a != nil {
		if label != "" && a.tune.open && !a.tune.rec.isRecording() {
			a.beginMotionCapture(label, anim.Duration)
		}
		return a.tune.slowed(anim)
	}
	return anim
}

// motionTune holds global motion debugging settings (Ctrl+Option+M) as well as
// the album page grow-flight defaults. Slow scales every transition's Duration,
// Delay, and Spring.Duration across the app; rec captures exact
// animation-bounded clips for scrubbing and single-frame stepping while the
// panel is open.
type motionTune struct {
	In, Out, Bounce, Blur, Dim, Text float32
	Slow                             float32
	open, loaded, minimized          bool
	rec                              motionRecorder
}

// tuneDefaults are the values the maintainer chose in the app.
var tuneDefaults = motionTune{In: 300, Out: 380, Bounce: 0.05, Blur: 8, Dim: 0.38, Text: 0.47, Slow: 1}

// load initializes the album grow-flight defaults once.
func (t *motionTune) load() {
	if t.loaded {
		return
	}
	rec := t.rec
	open := t.open
	minimized := t.minimized
	slow := t.Slow
	*t = tuneDefaults
	t.rec = rec
	t.open = open
	t.minimized = minimized
	if slow > 0 {
		t.Slow = slow
	}
	t.loaded = true
}

// spring is the growing page's spring, coming in or going out.
func (t *motionTune) spring(in bool) ui.Animation {
	ms := t.Out
	if in {
		ms = t.In
	}
	return ui.Animation{Spring: ui.SpringOptions{
		Duration: time.Duration(ms / t.slow() * float32(time.Millisecond)),
		Bounce:   float64(t.Bounce),
	}}
}

func (t *motionTune) slow() float32 {
	if t.Slow <= 0 {
		return 1
	}
	return max(t.Slow, 0.01)
}

// scaleDuration scales a positive duration by 1 / Slow.
func (t *motionTune) scaleDuration(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	s := t.slow()
	if s == 1 {
		return d
	}
	return time.Duration(float64(d) / float64(s))
}

// slowed scales all timing fields (Duration, Delay, Spring.Duration) of a by
// 1 / Slow.
func (t *motionTune) slowed(a ui.Animation) ui.Animation {
	s := t.slow()
	if s == 1 {
		return a
	}
	a.Duration = t.scaleDuration(a.Duration)
	a.Delay = t.scaleDuration(a.Delay)
	a.Spring.Duration = t.scaleDuration(a.Spring.Duration)
	return a
}

// slowedTransition scales a Transition's forward and exit timings by 1 / Slow.
func (t *motionTune) slowedTransition(tr ui.Transition) ui.Transition {
	s := t.slow()
	if s == 1 {
		return tr
	}
	tr.Animation = t.slowed(tr.Animation)
	if tr.ExitDuration > 0 {
		tr.ExitDuration = t.scaleDuration(tr.ExitDuration)
	}
	if tr.ExitDelay > 0 {
		tr.ExitDelay = t.scaleDuration(tr.ExitDelay)
	}
	return tr
}

// SetTuneOpen opens or closes the motion debugger panel (Ctrl+Option+M).
func (a *App) SetTuneOpen(open bool) {
	a.ensureSignals()
	a.tune.load()
	if !open {
		a.tune.rec.clear()
		a.tune.minimized = false
	} else {
		a.tune.minimized = false
	}
	a.tune.open = open
	a.Sync()
}

// SetTuneMinimized collapses or expands the open motion debugger between its
// compact bottom-right pill and full control card.
func (a *App) SetTuneMinimized(minimized bool) {
	a.ensureSignals()
	if a.tune.minimized == minimized {
		return
	}
	if minimized {
		a.exitMotionPlayback()
	}
	a.tune.minimized = minimized
	a.bumpTune()
}

func (a *App) bumpTune() {
	if a.sig.ready && a.sig.revTune != nil {
		bumpSignal(a.sig.revTune)
	}
}

func (a *App) hasCapture() bool {
	return a.uiCtx() != nil
}

// beginMotionCapture starts an exact animation-bounded vector scene capture
// right before a UI transition mutates state, snapshotting frame 0 immediately
// via Context.Snapshot and capturing each transition frame via
// Context.SnapshotNext until virtualDur elapses or finishMotionCapture is
// called. It is a no-op when the Ctrl+Option+M panel is closed.
func (a *App) beginMotionCapture(label string, virtualDur time.Duration) {
	if !a.PageMotion || !a.tune.open || virtualDur <= 0 {
		return
	}
	c := a.uiCtx()
	if c == nil || c.Preferences().ReduceMotion {
		return
	}
	r := &a.tune.rec
	r.stopRecording()
	r.stopPlayback(true)
	r.frames = r.frames[:0]
	r.cursor = 0
	r.playPos = 0

	if snap0 := c.Snapshot(); snap0 != nil {
		r.frames = append(r.frames, motionCapturedFrame{at: 0, img: snap0})
	}
	slow := a.tune.slow()
	wallDur := a.tune.scaleDuration(virtualDur)
	minGap := max(8*time.Millisecond, wallDur/motionRecMaxFrames)

	r.label = label
	r.recording = true
	r.finishing = false
	r.finalizing = false
	r.startAt = c.Now()
	r.slow = slow
	r.expectedDur = virtualDur
	r.duration = virtualDur
	r.minWallGap = minGap
	r.lastCapWall = r.startAt
	r.pendingAt = 0
	if r.recLoop != nil {
		r.recLoop.Start()
	}
	a.bumpTune()
}

// finishMotionCapture seals an in-progress dynamic-duration capture (such as
// album or artist flights) on the exact frame the flight settles.
func (a *App) finishMotionCapture() {
	r := &a.tune.rec
	if !r.recording || r.finishing {
		return
	}
	virt := r.expectedDur
	if c := a.uiCtx(); c != nil && !r.startAt.IsZero() {
		if w := c.Now().Sub(r.startAt); w > 0 {
			virt = time.Duration(float64(w) * float64(r.slow))
		}
	}
	if virt < 16*time.Millisecond {
		virt = 16 * time.Millisecond
	}
	if virt < r.expectedDur {
		r.expectedDur = virt
	}
	r.pendingAt = r.expectedDur
	r.finishing = true
	a.bumpTune()
}

func (a *App) sealMotionRecording() {
	r := &a.tune.rec
	r.finalizing = false
	if len(r.frames) > 0 {
		r.duration = max(r.frames[len(r.frames)-1].at, 1*time.Millisecond)
		r.cursor = len(r.frames) - 1
		r.playPos = r.frames[r.cursor].at
	} else {
		r.duration = 0
		r.cursor = 0
		r.playPos = 0
	}
	a.bumpTune()
}

// requestSceneSnapshot asks the UI engine to capture the vector scene of the
// current frame during paint (omitting OverlayUnrecorded debugger layers) and
// deliver it right after present.
func (a *App) requestSceneSnapshot(c *ui.Context, gen uint64, at time.Duration, seal bool) {
	r := &a.tune.rec
	if c == nil {
		if seal && r.gen == gen {
			a.sealMotionRecording()
		}
		return
	}
	c.SnapshotNext(func(bm *ui.Bitmap) {
		if r.gen != gen {
			return
		}
		if bm != nil {
			if seal && len(r.frames) > 0 && r.frames[len(r.frames)-1].at == at {
				r.frames[len(r.frames)-1].img = bm
			} else if len(r.frames) < motionRecMaxFrames || seal {
				r.frames = append(r.frames, motionCapturedFrame{at: at, img: bm})
			}
		}
		if seal {
			a.sealMotionRecording()
		}
	})
}

// stepMotionRecord runs inside ui.OnFrame (before layout & paint of f.Now).
// Each sampled tick schedules a vector scene snapshot of THIS exact frame via
// Context.SnapshotNext so the GPU display list for f.Now is captured cleanly
// during paint without CPU rasterization, PNG encoding, or frame re-entry.
func (a *App) stepMotionRecord(f ui.Frame) bool {
	r := &a.tune.rec
	if !r.recording {
		return false
	}
	c := a.uiCtx()
	if r.finishing {
		finalAt := r.expectedDur
		r.recording = false
		r.finishing = false
		r.finalizing = true
		r.pendingAt = finalAt
		a.requestSceneSnapshot(c, r.gen, finalAt, true)
		a.bumpTune()
		return false
	}

	wallElapsed := f.Now.Sub(r.startAt)
	if wallElapsed < 0 {
		wallElapsed = 0
	}
	virtElapsed := time.Duration(float64(wallElapsed) * float64(r.slow))
	if virtElapsed >= r.expectedDur {
		finalAt := r.expectedDur
		r.recording = false
		r.finishing = false
		r.finalizing = true
		r.pendingAt = finalAt
		a.requestSceneSnapshot(c, r.gen, finalAt, true)
		a.bumpTune()
		return false
	}

	if f.Now.Sub(r.lastCapWall) >= r.minWallGap && len(r.frames) < motionRecMaxFrames-1 {
		r.lastCapWall = f.Now
		a.requestSceneSnapshot(c, r.gen, virtElapsed, false)
	}

	r.pendingAt = virtElapsed
	a.bumpTune()
	return true
}

func (a *App) scrubMotionToFrac(frac float32) {
	r := &a.tune.rec
	if len(r.frames) == 0 {
		return
	}
	if r.isRecording() {
		r.stopRecording()
		if len(r.frames) > 0 {
			r.duration = max(r.frames[len(r.frames)-1].at, 1*time.Millisecond)
		}
	}
	r.stopPlayback(false)
	f := textmorph.Unit(frac)
	best := 0
	switch {
	case f <= 0:
		best = 0
	case f >= 1:
		best = len(r.frames) - 1
	default:
		target := time.Duration(float64(r.duration) * float64(f))
		bestDist := absDuration(r.frames[0].at - target)
		for i := 1; i < len(r.frames); i++ {
			if d := absDuration(r.frames[i].at - target); d < bestDist {
				best = i
				bestDist = d
			}
		}
	}
	r.cursor = best
	r.playPos = r.frames[best].at
	r.viewing = true
	a.bumpTune()
}

func (a *App) stepMotionFrame(delta int) {
	r := &a.tune.rec
	if len(r.frames) == 0 {
		return
	}
	if r.isRecording() {
		r.stopRecording()
		r.duration = max(r.frames[len(r.frames)-1].at, 1*time.Millisecond)
	}
	r.stopPlayback(false)
	if !r.viewing {
		if delta < 0 {
			r.cursor = max(0, len(r.frames)-1+delta)
		} else {
			r.cursor = 0
		}
		r.viewing = true
	} else {
		r.cursor = max(0, min(r.cursor+delta, len(r.frames)-1))
	}
	r.playPos = r.frames[r.cursor].at
	a.bumpTune()
}

func (a *App) toggleMotionPlay() {
	r := &a.tune.rec
	if len(r.frames) < 2 {
		return
	}
	if r.isRecording() {
		r.stopRecording()
		r.duration = max(r.frames[len(r.frames)-1].at, 1*time.Millisecond)
	}
	if r.playing {
		r.stopPlayback(false)
		a.bumpTune()
		return
	}
	if !r.viewing || r.cursor >= len(r.frames)-1 {
		r.cursor = 0
		r.playPos = 0
	} else {
		r.playPos = r.frames[r.cursor].at
	}
	r.viewing = true
	r.playing = true
	if c := a.uiCtx(); c != nil {
		r.playLastAt = c.Now()
	} else {
		r.playLastAt = time.Time{}
	}
	if r.playLoop != nil {
		r.playLoop.Start()
	}
	a.bumpTune()
}

func (a *App) stepMotionPlayback(f ui.Frame) bool {
	r := &a.tune.rec
	if !r.playing || len(r.frames) == 0 {
		return false
	}
	if r.playLastAt.IsZero() {
		r.playLastAt = f.Now
		return true
	}
	dt := f.Now.Sub(r.playLastAt)
	r.playLastAt = f.Now
	if dt < 0 {
		dt = 0
	}
	if dt > 100*time.Millisecond {
		dt = 100 * time.Millisecond
	}
	r.playPos += time.Duration(float64(dt) * float64(a.tune.slow()))
	if r.playPos >= r.duration {
		r.playPos = r.duration
		r.cursor = len(r.frames) - 1
		r.playing = false
		a.bumpTune()
		return false
	}
	idx := 0
	for i := 1; i < len(r.frames); i++ {
		if r.frames[i].at <= r.playPos {
			idx = i
		} else {
			break
		}
	}
	if idx != r.cursor {
		r.cursor = idx
		a.bumpTune()
	}
	return true
}

func (a *App) exitMotionPlayback() {
	r := &a.tune.rec
	if !r.viewing && !r.playing {
		return
	}
	r.stopPlayback(true)
	a.bumpTune()
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// tunePanel is the universal motion debugger overlay (Ctrl+Option+M), mounted
// in the window's bottom right corner above an optional frozen-frame playback
// layer.
func (a *App) tunePanel() {
	a.ensureSignals()
	t := &a.tune
	ui.Show(a.sig.tuneOpen, func() {
		t.load()
		r := &t.rec

		recLoop := ui.OnFrame(a.stepMotionRecord)
		if !r.recording {
			recLoop.Stop()
		}
		r.recLoop = recLoop

		playLoop := ui.OnFrame(a.stepMotionPlayback)
		if !r.playing {
			playLoop.Stop()
		}
		r.playLoop = playLoop

		ui.OnCleanup(func() {
			recLoop.Stop()
			playLoop.Stop()
			if r.recLoop == recLoop {
				r.recLoop = nil
			}
			if r.playLoop == playLoop {
				r.playLoop = nil
			}
			r.clear()
		})

		// Escape leaves frozen frame playback back to live interaction.
		ui.Show(func() bool {
			_ = a.sig.revTune.Get()
			return r.viewing
		}, func() {
			ui.Shortcut(0, ui.KeyEscape, a.exitMotionPlayback)
		})

		// Keep playback backdrop and debugger controls inside ONE
		// ui.OverlayUnrecorded so the backdrop (child 1) ALWAYS stays strictly
		// underneath the controls (child 2) AND neither layer is ever baked
		// into captured vector scene snapshots.
		ui.OverlayUnrecorded(func() {
			ui.Show(func() bool {
				_ = a.sig.revTune.Get()
				return r.viewing && r.currentBitmap() != nil
			}, func() {
				ui.Box().Key("motion-playback-backdrop").Style(
					style.Position(style.Absolute),
					style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
					style.Background(adaptiveInk.Ground),
				).Children(func() {
					ui.Image(func() ui.ImageSource {
						_ = a.sig.revTune.Get()
						return r.currentBitmap()
					}).Fit(ui.Contain).Style(
						style.Position(style.Absolute),
						style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
						style.Width(style.Fill), style.Height(style.Fill),
					)
				})
			})

			ui.DynamicOn(func() bool {
				_ = a.sig.revTune.Get()
				return t.minimized
			}, func(minimized bool) {
				if minimized {
					pill := ui.ButtonBase().Key("motion-debugger-pill").Label("Expand motion debugger").Style(
						style.Attach(style.AnchorBottomRight, style.AnchorBottomRight),
						style.Dynamic(func() style.Attr {
							right := float32(16)
							if a.isPhone() {
								right = 12
							}
							bottom := max(float32(16), a.overlayBottomInset()+12)
							return style.Of(style.Right(right), style.Bottom(bottom))
						}),
						style.Height(30),
						style.Padding(0, 12), style.Gap(7), style.Radius(radiusFull),
						style.Align(style.Center), style.Cursor(style.CursorPointer),
						style.Background(adaptiveInk.Dialog), style.BorderWidth(1), style.BorderColor(adaptiveInk.Line2),
						style.Hover(style.Background(adaptiveInk.Wash)),
						style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 22, Spread: 0, Color: style.RGBA(0, 0, 0, 0.3)}),
					)
					pill.Children(func() {
						ui.Box().Style(
							style.Width(7), style.Height(7), style.Radius(4),
							style.Background(func() style.Color {
								_ = a.sig.revTune.Get()
								if r.isRecording() {
									return adaptiveInk.Bad
								}
								return adaptiveInk.OK
							}),
						)
						ui.Text(func() string {
							_ = a.sig.revTune.Get()
							return fmt.Sprintf("Motion · %g×", t.slow())
						}).Style(
							style.Font(MonoFont), style.FontSize(11.5), style.FontWeight(600),
							style.FontFeatures("tnum"), style.SingleLine(true),
							style.TextColor(adaptiveInk.Fg),
						)
					})
					pill.OnClick(func() {
						a.SetTuneMinimized(false)
					})
					return
				}

				ui.Column().Key("motion-debugger").Style(
					style.Attach(style.AnchorBottomRight, style.AnchorBottomRight),
					style.Dynamic(func() style.Attr {
						winW := a.winWidth()
						w := float32(tunePanelWidth)
						if winW > 0 {
							w = max(float32(180), min(w, winW-24))
						}
						right := float32(16)
						if a.isPhone() {
							right = 12
						}
						bottom := max(float32(16), a.overlayBottomInset()+12)
						return style.Of(style.Right(right), style.Bottom(bottom), style.Width(w))
					}),
					style.Padding(12), style.Gap(10), style.Radius(radiusCard),
					style.Background(adaptiveInk.Dialog), style.BorderWidth(1), style.BorderColor(adaptiveInk.Line2),
					style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 32, Spread: 0, Color: style.RGBA(0, 0, 0, 0.34)}),
				).Children(func() {
					// Header: status indicator, clip title, Live button, Minimize, Close.
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Box().Style(
							style.Width(7), style.Height(7), style.Radius(4),
							style.Background(func() style.Color {
								_ = a.sig.revTune.Get()
								switch {
								case r.isRecording():
									return adaptiveInk.Bad
								case r.viewing:
									return adaptiveInk.Accent
								default:
									return adaptiveInk.OK
								}
							}),
						)
						ui.Text(func() string {
							_ = a.sig.revTune.Get()
							if r.label != "" {
								return r.label
							}
							return "Motion"
						}).Style(
							style.Grow(1), style.Shrink(1), style.MinWidth(0),
							style.FontSize(12), style.FontWeight(600),
							style.SingleLine(true), style.Ellipsis("…"),
							style.TextColor(adaptiveInk.Fg),
						)
						ui.Dynamic(func() {
							_ = a.sig.revTune.Get()
							kind := buttonGhost
							if r.viewing {
								kind = buttonPrimary
							}
							btn := button(kind, "Live", nil).Key("motion-live").Style(
								style.Height(22), style.Padding(0, 9), style.Radius(radiusFull),
							)
							if !r.viewing {
								btn.Disabled(true).DimDisabled(false).Style(style.TextColor(adaptiveInk.Muted))
							}
							btn.OnClick(a.exitMotionPlayback)
						})
						button(buttonGhost, "", icMinus).Key("motion-minimize").Label("Minimize motion debugger").Style(
							style.Width(24), style.Height(24), style.Padding(0), style.Justify(style.Center),
						).OnClick(func() {
							a.SetTuneMinimized(true)
						})
						button(buttonGhost, "", icCross).Key("motion-close").Label("Close motion debugger").Style(
							style.Width(24), style.Height(24), style.Padding(0), style.Justify(style.Center),
						).OnClick(func() {
							a.SetTuneOpen(false)
						})
					})

					// Global playback speed pills (1x / 0.5x / 0.25x / 0.1x).
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text("Speed").Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Muted), style.Width(42))
						ui.Row().Style(
							style.Grow(1), style.Gap(3), style.Padding(2),
							style.Radius(radiusFull), style.Background(adaptiveInk.Wash),
						).Children(func() {
							ui.Dynamic(func() {
								_ = a.sig.revTune.Get()
								for _, speed := range []float32{1, 0.5, 0.25, 0.1} {
									sp := speed
									active := t.slow() == sp
									btn := ui.ButtonBase().Key(fmt.Sprintf("speed-%g", sp)).Style(
										style.Grow(1), style.Height(22), style.Radius(radiusFull),
										style.Align(style.Center), style.Justify(style.Center),
										style.Cursor(style.CursorPointer),
										style.When(active, style.Background(adaptiveInk.Pill)),
										style.When(!active, style.Hover(style.Background(adaptiveInk.Track))),
									)
									ink := adaptiveInk.Muted
									if active {
										ink = adaptiveInk.PillInk
									}
									btn.Children(func() {
										ui.Text(fmt.Sprintf("%g×", sp)).Style(
											style.Font(MonoFont), style.FontSize(11), style.FontWeight(600),
											style.FontFeatures("tnum"), style.SingleLine(true),
											style.TextColor(ink),
										)
									})
									btn.OnClick(func() {
										t.Slow = sp
										a.Sync()
									})
								}
							})
						})
					})

					// Exact animation-bounded scrubber & frame transport.
					ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
						a.motionScrubTrack()
						ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center)).Children(func() {
							ui.Dynamic(func() {
								_ = a.sig.revTune.Get()
								hasFrames := len(r.frames) > 0
								canPlay := len(r.frames) > 1
								playIcon := icTunePlay
								playLabel := "Play captured motion"
								if r.playing {
									playIcon = icPause
									playLabel = "Pause playback"
								}
								buttonOff(buttonGhost, "", playIcon, !canPlay).Key("motion-play").Label(playLabel).
									Style(style.Width(26), style.Height(24), style.Padding(0), style.Justify(style.Center)).
									OnClick(a.toggleMotionPlay)
								buttonOff(buttonGhost, "", icBack, !hasFrames).Key("motion-prev").Label("Previous frame").
									Style(style.Width(26), style.Height(24), style.Padding(0), style.Justify(style.Center)).
									OnClick(func() { a.stepMotionFrame(-1) })
								buttonOff(buttonGhost, "", icForward, !hasFrames).Key("motion-next").Label("Next frame").
									Style(style.Width(26), style.Height(24), style.Padding(0), style.Justify(style.Center)).
									OnClick(func() { a.stepMotionFrame(1) })
							})
							ui.Spacer()
							ui.Text(func() string {
								_ = a.sig.revTune.Get()
								switch {
								case r.isRecording():
									return fmt.Sprintf("REC %.0f / %.0f ms", msFloat(r.pendingAt), msFloat(r.expectedDur))
								case len(r.frames) > 0:
									return fmt.Sprintf("%.0f / %.0f ms · %d/%d",
										msFloat(r.currentAt()), msFloat(r.duration), r.cursor+1, len(r.frames))
								case !a.hasCapture():
									return "Speed only"
								default:
									return "Trigger any transition"
								}
							}).Style(
								style.Font(MonoFont), style.FontSize(11), style.FontWeight(500),
								style.FontFeatures("tnum"), style.SingleLine(true),
								style.TextColor(adaptiveInk.Muted),
							)
						})
					})
				})
			})
		})
	})
}

func msFloat(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

func (a *App) motionScrubTrack() {
	r := &a.tune.rec
	const (
		thumb = float32(12)
		pad   = thumb / 2
	)
	trackW := ui.NewSignal(float32(tuneScrubTrackW))
	spanFn := func() float32 {
		return max(1, trackW.Get()-thumb)
	}
	track := ui.Box().Key("motion-scrubber").Style(
		style.Width(style.Fill), style.Height(20),
		style.Cursor(style.CursorPointer),
	)
	trackSize := track.Size()
	ui.Watch(trackSize.Get, func(sz, _ ui.Size) {
		if sz.Width > 0 {
			trackW.Set(sz.Width)
		}
	})
	dragging := false
	setAt := func(x float32) {
		span := max(1, trackW.Peek()-thumb)
		a.scrubMotionToFrac((x - pad) / span)
	}
	track.OnPointer(func(ev ui.PointerEvent) {
		if len(r.frames) == 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				dragging = true
				setAt(ev.X)
			}
		case ui.PointerMove:
			if dragging {
				setAt(ev.X)
			}
		case ui.PointerRelease, ui.PointerCancel:
			dragging = false
		}
	})
	frac := func() float32 {
		_ = a.sig.revTune.Get()
		return r.frac()
	}
	hasData := func() bool {
		_ = a.sig.revTune.Get()
		return r.isRecording() || len(r.frames) > 0
	}
	track.Children(func() {
		ui.Box().Style(
			style.Position(style.Absolute), style.Left(pad), style.Right(pad),
			style.Top(8), style.Height(4), style.Radius(2),
			style.Background(adaptiveInk.Track),
		)
		ui.Box().Style(
			style.Position(style.Absolute), style.Left(pad),
			style.Top(8), style.Height(4), style.Radius(2),
			style.Width(func() style.Length { return style.Px(frac() * spanFn()) }),
			style.Background(func() style.Color {
				_ = a.sig.revTune.Get()
				if r.isRecording() {
					return adaptiveInk.Bad
				}
				return adaptiveInk.Accent
			}),
		)
		ui.Show(hasData, func() {
			ui.Box().Style(
				style.Position(style.Absolute),
				style.Left(func() style.Length { return style.Offset(frac() * spanFn()) }),
				style.Top(4), style.Width(thumb), style.Height(thumb),
				style.Radius(pad), style.Background(adaptiveInk.Fg),
				style.Shadow(style.BoxShadow{Y: 1, Blur: 3, Color: style.RGBA(0, 0, 0, 0.35)}),
			)
		})
	})
}
