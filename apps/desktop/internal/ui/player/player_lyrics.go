package player

import (
	"math"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SyngUp/amcore-hiro-go/lyrics"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	spatialui "amdl/apps/desktop/internal/ui/spatial"
	"amdl/apps/desktop/internal/ui/textmorph"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
)

// The process reports audio at 4 Hz. Interpolate only while playing, and
// never run away from a stalled device. A seek replaces the anchor at once.
type lyricClock struct {
	st listening.Status
	at time.Time
}

func (k lyricClock) position(now time.Time) time.Duration {
	pos := k.st.Position
	if k.st.Playing && !k.st.Loading {
		pos += min(max(0, now.Sub(k.at)), 400*time.Millisecond)
	}
	return pos
}

func (a View) SyncedLyrics(travel *ui.Animated, detail func() string) {
	p := a.Player()
	c := ui.Current()
	pane := ui.Box().Style(s.Grow(1), s.Basis(0), s.MinHeight(0))
	size := pane.Size()
	type page struct {
		first   *listening.Line
		loaded  bool
		failed  bool
		failure string
		errText string
		size    ui.Size
		scale   float32
	}
	pane.Children(func() {
		wait := a.lyricWait(c)
		ui.DynamicOn(func() page {
			lines := p.Lines.Get()
			st := p.Status.Get()
			failed := st.Failure != ""
			errText := ""
			if failed {
				errText = p.artistOrError()
			}
			view := page{
				loaded:  lines != nil,
				failed:  failed,
				failure: st.Failure,
				errText: errText,
				size:    size.Get(),
				scale:   a.lyricSizeScale(),
			}
			if len(lines) > 0 {
				view.first = &lines[0]
			}
			return view
		}, func(view page) {
			if view.size.Width < 50 || view.size.Height < 50 {
				return
			}
			if view.failed && !view.loaded {
				ui.Column().Key("player-lyrics-failed").Style(
					s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(12), s.Padding(0, 24),
				).Children(func() {
					ui.Icon(uitheme.IcWarn).Style(s.FontSize(30), s.TextColor(s.Hex("#ffd4c8")))
					ui.Text(view.errText).Style(s.FontSize(15), s.FontWeight(600), s.TextColor(DeckWhite.Alpha(.92)), s.TextAlign(s.Center))
					if view.failure == "account" {
						btn := ui.ButtonBase().Key("player-lyrics-signin").Label(locales.PlayerVideoPreviewSignIn()).Style(
							s.Height(34), s.Padding(0, 16), s.Radius(uitheme.RadiusFull),
							s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
							s.Background(DeckWhite.Alpha(.16)), s.Hover(s.Background(DeckWhite.Alpha(.24))),
							s.BorderWidth(1), s.BorderColor(DeckWhite.Alpha(.22)),
						).OnClick(func() {
							p.Expanded.Set(false)
							a.GoSettings("account")
						})
						btn.Children(func() {
							ui.Text(locales.PlayerVideoPreviewSignIn()).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(DeckWhite))
						})
					}
				})
				return
			}
			if !view.loaded {
				return
			}
			// Let the waiting rows lose their edges before bringing in text.
			reveal := ui.LiveOpacity(func() float32 { return textmorph.Unit(1 - wait()/.6) })
			if view.first == nil {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), reveal).Children(func() {
					ui.Icon(uitheme.IcNote).Style(s.FontSize(32), s.TextColor(DeckWhite.Alpha(.52)))
					ui.Text(locales.PlayerNoLyrics()).Style(s.FontSize(16), s.TextColor(DeckMuted))
				})
				return
			}
			a.lyricPage(c, p.Lines.Peek(), view.size, view.scale, detail, travel, reveal)
		})
	})
}

// Keep the wait outside the measured page: resizing must not restart its
// delay. A fast answer cancels the timer; a slower one takes over from
// whatever opacity the placeholder has reached, even halfway through entry.
func (a View) lyricWait(c *ui.Context) func() float32 {
	p := a.Player()
	const dur = 200 * time.Millisecond
	wait := ui.NewAnimated(0, ui.Animation{})
	soft := ui.NewAnimated(0, ui.Animation{})
	fade := func(to float32) {
		if !a.PageMotion() || a.NoMotion() || c.Preferences().ReduceMotion {
			wait.Jump(to)
			soft.Jump(0)
			return
		}
		if wait.Peek() != to && p.Pane.Peek() == LyricsPane {
			a.BeginMotionCapture("Lyrics loading", dur)
		}
		motion := a.Slowed(ui.Animation{Duration: dur, Ease: uikit.RevealEase})
		if to == 1 {
			soft.Jump(0)
		} else if wait.Peek() > 0 {
			// Start from sharp even if the answer interrupts the fade-in.
			soft.Animate(12, motion)
		}
		wait.Animate(to, motion)
	}
	ui.Watch(func() bool { return p.Lines.Get() == nil && !p.failed() }, func(pending, _ bool) {
		if pending {
			ui.OnCleanup(c.After(uikit.StatusDelay, func() { fade(1) }))
		} else {
			fade(0)
		}
	})
	ui.Show(func() bool { return wait.Get() > 0 }, func() {
		var skelVals *shader.Values
		prebaked := spatialui.UsePrebakedLyricBlur()
		skeleton := ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			ui.LiveOpacity(wait.Get)).Draw(func(paint *ui.Painter, r ui.Rect) {
			if r.W < 50 || r.H < 50 {
				return
			}
			font, padX, padY, anchor := LyricMetrics(ui.Size{Width: r.W, Height: r.H}, LyricSizeScale(a.Settings().LyricSize))
			pitch := font*1.32 + 2*padY
			h := font * .56
			sigma := soft.Peek()
			for i, fraction := range [...]float32{.63, .81, .48, .71, .55} {
				y := anchor + (float32(i)+.5)*pitch - h/2
				if y+h > r.H {
					break
				}
				bar := ui.Rect{X: r.X + padX, Y: r.Y + y, W: (r.W - 2*padX) * fraction, H: h}
				col := DeckWhite.Alpha(.20 - .035*float32(i))
				if prebaked {
					spatialui.PaintSoftSkeletonBar(paint, &skelVals, bar, sigma, col)
				} else {
					paint.Fill(bar, col, h/2)
				}
			}
		})
		if useNativeLyricBlur() {
			skeleton.Blur(func() float64 { return float64(soft.Get()) })
		} else if prebaked {
			ui.Effect(func() { _ = soft.Get(); skeleton.Repaint() })
		}
		ui.Effect(func() { _ = a.lyricSizeScale(); skeleton.Repaint() })
	})
	return wait.Get
}

func LyricSizeScale(raw string) float32 {
	return float32(mode.LyricSizePercent(raw)) / 100
}

func (a View) lyricSizeScale() float32 {
	if a.Player() != nil && a.Player().LyricSizeRev != nil {
		_ = a.Player().LyricSizeRev.Get()
	}
	if a.RevSettingsForm() != nil {
		_ = a.RevSettingsForm().Get()
	}
	return LyricSizeScale(a.Settings().LyricSize)
}

func LyricMetrics(size ui.Size, scale float32) (font, padX, padY, anchor float32) {
	if scale <= 0 {
		scale = 1
	}
	base := min(48, max(24, min(size.Width*.064, size.Height*.052)))
	font = max(14, min(base*scale, size.Width*.22))
	return font, font * .4, font * .58, size.Height * .37
}

// Wrap between the first layout of the cover and the reveal of the pane.
// Reversing the motion keeps the lines already wrapped. Once open, a
// resize or a track change lays out the whole page immediately.
func prepareLyricFaces(c *ui.Context, lines []listening.Line, font, width float32, initial int, travel *ui.Animated) ([]LyricFace, func() bool) {
	const frameBudget = 1500 * time.Microsecond
	return prepareLyricFacesWithBudget(c, lines, font, width, initial, travel, frameBudget)
}

func prepareLyricFacesWithBudget(c *ui.Context, lines []listening.Line, font, width float32, initial int, travel *ui.Animated, frameBudget time.Duration) ([]LyricFace, func() bool) {
	const start, end = .06, playerPaneStart - .1
	faces := make([]LyricFace, len(lines))
	if len(lines) == 0 {
		return faces, func() bool { return true }
	}
	done := 0
	ready := ui.NewSignal(false)
	visLo := max(0, initial-2)
	visHi := min(len(lines), max(0, initial)+12)
	goal := 0
	step := func(limit int) {
		t0 := time.Now()
		for done < limit {
			faces[done] = ShapeLyric(lines[done], font, width)
			if runtime.GOOS != "js" && c != nil && done >= visLo && done < visHi && faces[done].Layout != nil {
				c.PrepareText(faces[done].Layout, DeckWhite)
			}
			done++
			if time.Since(t0) >= frameBudget {
				break
			}
		}
		if done == len(lines) && !ready.Peek() {
			ready.Set(true)
		}
	}
	// Register the frame pump on the outer lyricPage owner so ui.Watch
	// reruns never dispose an active OnFrame callback mid-expansion.
	pump := ui.OnFrame(func(ui.Frame) bool {
		if done < goal {
			step(goal)
		}
		return done < goal && done < len(lines)
	})
	pump.Stop()
	// Warm mounts shape the first viewport immediately inside Watch's initial
	// apply (outside owned-write scope), then continue through the pump.
	firstRun := true
	ui.Watch(func() int {
		progress := textmorph.Unit((travel.Get() - start) / (end - start))
		return max(goal, int(progress*float32(len(lines))))
	}, func(n, _ int) {
		if n > goal {
			goal = n
		}
		limit := goal
		if firstRun && travel.Peek() >= 1 {
			limit = visHi
		}
		firstRun = false
		if done < limit {
			step(limit)
		}
		if done < goal && done < len(lines) {
			pump.Start()
		}
	})
	return faces, ready.Get
}

func (a View) lyricPage(c *ui.Context, lines []listening.Line, size ui.Size, scale float32, detail func() string, travel *ui.Animated, reveal s.Attr) {
	p := a.Player()
	still := lyrics.IsStill(lines)
	font, padX, padY, anchor := LyricMetrics(size, scale)
	width := size.Width - 2*padX
	scroll := ui.NewScrollState()
	list := ui.ScrollView().FractionalScroll().Key("lyrics").Style(s.Width(s.Fill), s.Height(s.Fill), reveal).TrackScroll(scroll)
	installFade := func() {
		values := uikit.EdgeFade.NewValues()
		values.Float(uikit.EdgeFade.Uniform("Top"), size.Height*.16).Float(uikit.EdgeFade.Uniform("Bottom"), size.Height*.21)
		list.Effect(uikit.EdgeFade.Effect(shader.Options{Values: values}))
	}
	// PreparingGPU only has a dependency during startup. Once the device
	// is ready (or on a software host), the effect can be installed directly.
	if ui.Untrack(c.PreparingGPU) {
		ui.Watch(c.PreparingGPU, func(waiting, _ bool) {
			if !waiting {
				installFade()
			}
		})
	} else {
		installFade()
	}
	clock := lyricClock{p.State.Peek(), c.Now()}
	initial := lyrics.IndexAt(lines, clock.st.Position)
	if still {
		initial = -1
		anchor = size.Height * .14
	}
	// The layout starts at the spacer, but scroll distances start at zero.
	// Use the same binary fractions for both sums. Even tiny differences
	// can straddle a physical pixel on the secondary line's baseline.
	lineStep := func(v float32) float32 { return float32(math.Round(float64(v)*64)) / 64 }
	anchor = lineStep(anchor)
	pitch := func(height float32) float32 { return lineStep(height + 2*padY) }
	active := ui.NewSignal(initial)
	browse := ui.NewSignal(still)
	var cancelBrowse func()
	ui.OnCleanup(func() {
		if cancelBrowse != nil {
			cancelBrowse()
		}
	})
	if !still {
		list.OnScroll(func(ui.ScrollEvent) bool {
			browse.Set(true)
			if cancelBrowse != nil {
				cancelBrowse()
			}
			cancelBrowse = c.After(3*time.Second, func() { browse.Set(false) })
			return false
		})
		// A hidden pane keeps its place but needs no audio ticks or
		// timers. Read the latest position when it becomes visible again.
		ui.Watch(func() bool { return p.Pane.Get() == LyricsPane }, func(visible, _ bool) {
			if !visible {
				return
			}
			ui.WatchFunc(p.State.Get, func(st, _ listening.Status) {
				clock = lyricClock{st, c.Now()}
				i := lyrics.IndexAt(lines, st.Position)
				active.Set(i)
				if st.Playing && !st.Loading && i+1 < len(lines) {
					if wait := lines[i+1].At - st.Position; wait > 0 && wait <= 400*time.Millisecond {
						ui.OnCleanup(c.After(wait, func() { active.Set(lyrics.IndexAt(lines, clock.position(c.Now()))) }))
					}
				}
			}, nil)
		})
	}
	faces, ready := prepareLyricFaces(c, lines, font, width, initial, travel)
	// Keep the same scroll view, focus and syllable clock as the second
	// line appears. Both layouts are already shaped at the pane width.
	mix := a.lyricDetailMix(detail)
	offsets := make([]float32, len(lines))
	lag := make([]*ui.Animated, len(lines))
	rows := func() {
		ui.Box().Style(s.Height(anchor))
		// InView first reports after paint. On a warm track change before
		// the first word, no active line would otherwise paint that frame.
		// Seed just the opening viewport, then let InView take over.
		viewport := list.Size()
		firstPaintEnd := 0
		if initial <= 0 && travel.Peek() >= 1 {
			for y := anchor; firstPaintEnd < len(faces) && y < size.Height; firstPaintEnd++ {
				y += pitch(faces[firstPaintEnd].Layout.Height)
			}
		}
		buildRow := func(i int) {
			l := lines[i]
			face := faces[i]
			hasExtra := face.pronunciation != nil || face.translation != nil
			staticHeight := face.Layout.Height
			height := func() float32 {
				if !hasExtra {
					return staticHeight
				}
				return face.Height(mix.Get())
			}
			hover := ui.NewSignal(false)
			on := func() bool { return active.Get() == i }
			var rowHeight s.Attr
			if !hasExtra {
				rowHeight = s.Height(pitch(staticHeight))
			} else {
				rowHeight = s.Height(func() s.Length { return s.Px(pitch(height())) })
			}
			b := ui.ButtonBase().Key(i).Label(l.Text).FocusRing(false).OnHover(hover.Set).
				Style(s.Width(s.Fill), rowHeight)
			if !still {
				b.Style(s.Cursor(s.CursorPointer)).OnClick(func() {
					if cancelBrowse != nil {
						cancelBrowse()
					}
					browse.Set(false)
					p.Send("seek", l.At.Seconds())
				})
			}
			// LivePose lets a row move outside its box, so the renderer cannot
			// discard its blurred layer. Keep the scroll geometry and seek
			// targets, mounting the paint and per-row animations only as the
			// row nears the viewport so offscreen verses never allocate or tick
			// springs/memos on every active/browse transition.
			near := b.InView(ui.InViewOptions{Margin: s.Edges{Top: 2 * font, Bottom: 2 * font}})
			b.Children(func() {
				ui.Show(func() bool {
					return near.Get() || on() || i < firstPaintEnd && viewport.Get().Height == 0
				}, func() {
					rowLag := ui.NewAnimated(0, ui.Smooth)
					lag[i] = rowLag
					ui.OnCleanup(func() {
						if lag[i] == rowLag {
							lag[i] = nil
						}
					})
					depth := ui.NewMemo(func() float32 {
						if on() {
							return 0
						}
						if hover.Get() || browse.Get() {
							return -1
						}
						return min(5, float32(math.Abs(float64(i-active.Get()))))
					})
					alpha := ui.AnimateTo(func() float32 {
						d := depth.Get()
						switch {
						case d == 0 || hover.Get():
							return 1
						case d < 0:
							return .78
						default:
							return .62 - .076*d
						}
					}, a.Slowed(ui.Animation{Duration: 320 * time.Millisecond, NonMotion: true}))
					soft := ui.AnimateTo(func() float32 {
						d := depth.Get()
						return max(0, d-.6) * font * .021
					}, a.Slowed(ui.Animation{Duration: 380 * time.Millisecond, Ease: ui.EaseInOut}))
					zoom := ui.AnimateTo(func() float32 {
						if on() || browse.Get() {
							return 1
						}
						return .954
					}, a.Slowed(ui.Animation{Spring: ui.SpringOptions{Duration: 550 * time.Millisecond, Bounce: .1}}))
					// The current line leads. Distribute first-time glyph work
					// over the reveal without creating another layer per row.
					opacity := func() float32 {
						k := travel.Get()
						if k >= 1 {
							return alpha.Get()
						}
						// Alternate above and below, starting at the sung line.
						delta := i - max(0, active.Get())
						order := max(2*delta, -2*delta-1)
						start := playerPaneStart + .035*float32(min(10, order))
						return alpha.Get() * textmorph.Smoothstep(start, start+.10, k)
					}
					ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(padY, padX), s.Origin(0, 0),
						ui.LivePose(func() s.Transform {
							// Zoom around the original line, independent of the extra text.
							z := zoom.Get()
							return s.Transform{Scale: z, Y: rowLag.Get() + (1-z)*(padY+face.Layout.Height/2)}
						})).PassThrough(true).Children(func() {
						if spatialui.UsePrebakedLyricBlur() {
							rowBlur := &spatialui.LyricRowBlur{}
							row := ui.Box().Style(s.Width(width), s.Height(height)).PassThrough(true)
							row.Children(func() {
								face.show(p, &clock, on, alpha, soft, opacity, mix, rowBlur)
							})
							return
						}
						row := ui.Box().Style(s.Width(width), s.Height(height), ui.LiveOpacity(opacity)).PassThrough(true)
						if useNativeLyricBlur() {
							row.Blur(func() float64 { return math.Round(float64(soft.Get())*2) / 2 })
						}
						row.Children(func() {
							face.show(p, &clock, on, alpha, soft, nil, mix, nil)
						})
					})
				})
			})
		}

		// During expand, mount the visible viewport window first and append
		// offscreen chunks below the fold at 24 rows/frame (preserving exact
		// total scroll height via spacers) so mounting 100+ verses never spikes
		// a single animation frame on Wasm or Native.
		const chunkSize = 24
		firstEnd := len(lines)
		if travel.Peek() < 1 && len(lines) > chunkSize {
			firstEnd = min(len(lines), max(chunkSize, max(0, initial)+16))
		}
		for i := range firstEnd {
			buildRow(i)
		}
		if firstEnd < len(lines) {
			mounted := ui.NewSignal(firstEnd)
			ui.OnFrame(func(ui.Frame) bool {
				cur := mounted.Peek()
				if cur >= len(lines) {
					return false
				}
				next := min(len(lines), cur+chunkSize)
				mounted.Set(next)
				return next < len(lines)
			})
			for start := firstEnd; start < len(lines); start += chunkSize {
				from, to := start, min(len(lines), start+chunkSize)
				ui.Show(func() bool { return mounted.Get() > from }, func() {
					for i := from; i < to; i++ {
						buildRow(i)
					}
				}, func() {
					ui.Box().Style(s.Height(func() s.Length {
						m := mix.Get()
						var h float32
						for i := from; i < to; i++ {
							h += pitch(faces[i].Height(m))
						}
						return s.Px(h)
					}))
				})
			}
		}
		ui.Box().Style(s.Height(size.Height - anchor))
		// The row starts and the scroll position must change in the same
		// frame. During manual scrolling pin the verse by the reading line,
		// not the verse that happens to be playing.
		ui.Watch(mix.Get, func(value, _ LyricMix) {
			at := max(0, active.Peek())
			var inset float32
			if y := scroll.Y(); browse.Peek() && y > 0 {
				at = max(0, sort.Search(len(offsets), func(i int) bool { return offsets[i] > y })-1)
				inset = y - offsets[at]
			}
			var y float32
			for i, f := range faces {
				offsets[i] = y
				y += pitch(f.Height(value))
			}
			scroll.ScrollTo(0, offsets[at]+inset)
		})
	}
	follow := func() {
		// Move the actual scroll offset once. Only the nearby rows need to
		// catch up; the short stagger makes the next line lead its neighbors.
		last := max(0, active.Peek())
		ui.Watch(func() int {
			if browse.Get() {
				return -1
			}
			return max(0, active.Get())
		}, func(i, prev int) {
			if i < 0 {
				return
			}
			delta := offsets[i] - offsets[last]
			last = i
			motion := a.Slowed(ui.Animation{Spring: ui.SpringOptions{Duration: 570 * time.Millisecond, Bounce: .08}})
			if prev < 0 || delta < 0 || delta > size.Height*.32 || c.Preferences().ReduceMotion {
				scroll.ScrollTo(0, offsets[i], motion)
				return
			}
			scroll.ScrollTo(0, offsets[i])
			for j, y := range offsets {
				if y < offsets[i]-size.Height || y > offsets[i]+size.Height {
					continue
				}
				if lag[j] == nil {
					continue
				}
				lag[j].Jump(lag[j].Peek() + delta)
				motion.Delay = a.ScaleDuration(time.Duration(min(6, max(0, j-i))) * 32 * time.Millisecond)
				lag[j].Animate(0, motion)
			}
		})
	}
	list.Children(func() {
		ui.Show(ready, func() {
			rows()
			if !still {
				follow()
			}
		})
	})
}

// Shape the full line once, not one text element per syllable: the font
// engine retains kerning, ligatures, and the actual wraps at this width.
type LyricFace struct {
	Layout, pronunciation, translation *ui.TextLayout
	Font                               float32
	Spans                              []syllable
}

type syllable struct {
	Box        ui.Rect
	start, end time.Duration
}

type LyricMix struct{ pronunciation, Translation float32 }

func (a View) lyricDetailMix(detail func() string) *ui.Memo[LyricMix] {
	weight := func(name string) func() float32 {
		return a.DeckReveal(func() bool { return detail() == name }, 300*time.Millisecond, ui.CubicBezier(.36, .18, .32, .94))
	}
	read, translate := weight("pronunciation"), weight("translation")
	return ui.NewMemo(func() LyricMix { return LyricMix{read(), translate()} })
}

func (f LyricFace) Height(m LyricMix) float32 {
	height := f.Layout.Height
	if f.pronunciation != nil {
		height += m.pronunciation * (f.Font*.08 + f.pronunciation.Height)
	}
	if f.translation != nil {
		height += m.Translation * (f.Font*.08 + f.translation.Height)
	}
	return height
}

func lyricExtra(line listening.Line, detail string) string {
	var extra string
	switch detail {
	case "translation":
		extra = line.Translation
	case "pronunciation":
		extra = line.Pronunciation
	}
	extra = strings.TrimSpace(extra)
	if strings.EqualFold(extra, strings.TrimSpace(line.Text)) {
		return ""
	}
	return extra
}

func ShapeLyric(line listening.Line, font, width float32) LyricFace {
	fontAttr := s.Attr{}
	if uitheme.ActiveUIFont != "" {
		fontAttr = s.Font(uitheme.ActiveUIFont)
	}
	layout := ui.ShapeText(line.Text, s.Of(fontAttr, s.FontSize(font), s.FontWeight(750), s.LineHeight(1.32)), width)
	extra := func(name string) *ui.TextLayout {
		if text := lyricExtra(line, name); text != "" {
			return ui.ShapeText(text, s.Of(fontAttr, s.FontSize(font*.55), s.FontWeight(600), s.LineHeight(1.34)), width)
		}
		return nil
	}
	f := LyricFace{Layout: layout, Font: font, pronunciation: extra("pronunciation"), translation: extra("translation")}
	if !line.Sung {
		return f
	}
	for _, row := range layout.Lines {
		if row.RTL {
			return f
		}
	}
	var spans []syllable
	cursor := 0
	for _, word := range line.Words {
		w := strings.TrimSpace(word.Text)
		if w == "" {
			continue
		}
		next := strings.Index(line.Text[cursor:], w)
		if next < 0 {
			return f
		}
		cursor += next
		from := utf8.RuneCountInString(line.Text[:cursor])
		cursor += len(w)
		rects := layout.Selection(from, from+utf8.RuneCountInString(w))
		var total float32
		for _, r := range rects {
			total += r.W
		}
		at := word.Start
		for _, r := range rects {
			if r.W <= 0 {
				continue
			}
			end := at + time.Duration(float64(word.End-word.Start)*float64(r.W/total))
			spans = append(spans, syllable{ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H}, at, end})
			at = end
		}
	}
	for i := range spans {
		r := &spans[i].Box
		if i == 0 || spans[i-1].Box.Y != r.Y {
			r.X = -3
		}
		right := r.X + r.W + 3
		for _, row := range layout.Lines {
			if r.Y+r.H/2 >= row.Y && r.Y+r.H/2 < row.Y+row.Height {
				right = row.X + row.Width + 3
				break
			}
		}
		if i+1 < len(spans) && spans[i+1].Box.Y == r.Y {
			right = spans[i+1].Box.X
		}
		r.W = right - r.X
	}
	f.Spans = spans
	return f
}

func (f LyricFace) show(p *Playback, clock *lyricClock, on func() bool, alpha, soft *ui.Animated, rowOpacity func() float32, mix *ui.Memo[LyricMix], rowBlur *spatialui.LyricRowBlur) {
	// Only one lyric row is active at a time (gated by ui.Show(on, ...)), so
	// clipping sharp glyphs into a single native Blur layer stays lightweight
	// on WebGL2 too and preserves the exact letter-hugging glow silhouette.
	if len(f.Spans) > 0 {
		ui.Show(on, func() {
			row := ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0))
			row.Blur(float64(f.Font * .18))
			row.Children(func() {
				halo := ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(paint *ui.Painter, r ui.Rect) {
					if paint.ReduceMotion() {
						return
					}
					op := float32(1)
					if rowOpacity != nil {
						op = rowOpacity()
						if op <= 0.004 {
							return
						}
					}
					pos := clock.position(paint.Now())
					f.Paint(paint, r, pos, 1, op, true)
					if clock.st.Playing && !clock.st.Loading && pos < f.Spans[len(f.Spans)-1].end+350*time.Millisecond {
						paint.AnimationFrame()
					}
				})
				ui.Effect(func() {
					if p.Pane.Get() == LyricsPane {
						_ = p.State.Get()
						if rowOpacity != nil {
							_ = rowOpacity()
						}
						halo.Repaint()
					}
				})
			})
		})
	}
	text := ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(paint *ui.Painter, r ui.Rect) {
		op := float32(1)
		if rowOpacity != nil {
			op = rowOpacity()
			if op <= 0.004 {
				return
			}
		}
		m := mix.Peek()
		active := on()
		if !active && rowBlur != nil {
			PaintDepth(rowBlur, paint, r, f, m, soft.Peek(), op)
			return
		}
		pos := clock.position(paint.Now())
		drawExtra := func(layout *ui.TextLayout, weight float32) {
			if layout == nil || weight <= .5 {
				return
			}
			// The row already moves as it reflows. Fade the second line
			// at its final baseline so it never takes a last pixel step.
			y := r.Y + f.Layout.Height + f.Font*.08
			paint.Text(layout, r.X, y, DeckWhite.Alpha(.78*(2*weight-1)*op))
		}
		drawExtra(f.pronunciation, m.pronunciation)
		drawExtra(f.translation, m.Translation)
		if !active || len(f.Spans) == 0 {
			paint.Text(f.Layout, r.X, r.Y, DeckWhite.Alpha(op))
			return
		}
		// Compensate for the row's fade so unsung syllables never flash
		// darker during the first frame of a change of focus.
		f.Paint(paint, r, pos, min(1, .51/max(.01, alpha.Peek())), op, false)
		if clock.st.Playing && !clock.st.Loading && pos < f.Spans[len(f.Spans)-1].end+300*time.Millisecond {
			paint.AnimationFrame()
		}
	})
	ui.Effect(func() {
		active := on()
		if active && p.Pane.Get() == LyricsPane {
			_ = p.State.Get()
		}
		if rowBlur != nil {
			if !active {
				_ = soft.Get()
			}
			if rowOpacity != nil {
				_ = rowOpacity()
			}
		}
		if f.pronunciation != nil || f.translation != nil {
			_ = mix.Get()
		}
		text.Repaint()
	})
}

// The highlight has a soft leading edge. Only the syllable being sung
// needs a gradient; already sung and upcoming runs are plain text.
var syllableLight = widgets.MustPrepareShader(`package main
var Frontier float
var Feather float
var Rest float
func Fragment(dst vec4, pos vec2) vec4 {
	intensity := mix(1.0,Rest,smoothstep(Frontier-Feather,Frontier+Feather,pos.x))
	return vec4(intensity,intensity,intensity,intensity)
}`)

// This shader only fills text. Ask Vulkan to build the mask variants
// before the first lyric reaches its highlighted syllable.
func init() { syllableLight.PrepareGlyphs() }

func (f LyricFace) Paint(p *ui.Painter, r ui.Rect, now time.Duration, rest, rowOpacity float32, halo bool) {
	for i := 0; i < len(f.Spans); i++ {
		w := f.Spans[i]
		box := w.Box
		u := textmorph.Unit(float32(now-w.start) / float32(max(w.end-w.start, 60*time.Millisecond)))
		during := u > 0 && u < 1
		if halo && (now <= w.start || now > w.end+350*time.Millisecond) {
			continue
		}
		if !during && !halo {
			for i+1 < len(f.Spans) {
				next := f.Spans[i+1]
				if next.Box.Y != box.Y || !(u == 1 && now >= next.end || u == 0 && now <= next.start) {
					break
				}
				box.W = next.Box.X + next.Box.W - box.X
				i++
			}
		}
		box.X += r.X
		box.Y += r.Y
		strength := textmorph.Unit(float32(w.end-w.start-380*time.Millisecond) / float32(750*time.Millisecond))
		draw := func() { p.Text(f.Layout, r.X, r.Y, DeckWhite.Alpha(rowOpacity)) }
		paint := func() {
			if halo {
				fade := 1 - textmorph.Unit(float32(now-w.end)/float32(350*time.Millisecond))
				glow := (.38 + .25*strength) * fade * textmorph.Unit(4*u) * rowOpacity
				box.W *= u
				p.Clip(box, 0, func() { p.Text(f.Layout, r.X, r.Y, DeckWhite.Alpha(glow)) })
				return
			}
			p.Clip(box, 0, func() {
				switch {
				case u <= 0:
					p.Text(f.Layout, r.X, r.Y, DeckWhite.Alpha(rest*rowOpacity))
				case u >= 1:
					draw()
				default:
					soft := min(f.Font*.3, box.W*.4)
					val := syllableLight.NewValues()
					val.Float(syllableLight.Uniform("Frontier"), u*(box.W+2*soft)-soft).Float(syllableLight.Uniform("Feather"), soft).Float(syllableLight.Uniform("Rest"), rest)
					syllableLight.Fill(p, box, shader.Options{Values: val}, draw)
				}
			})
		}
		if !during || p.ReduceMotion() {
			paint()
			continue
		}
		wave := float32(math.Sin(float64(u) * math.Pi))
		envelope := wave * wave
		scale := 1 + .042*strength*envelope
		rise := f.Font * (.075 + .048*strength) * envelope
		move := ui.Scaling(scale, scale).Around(box.X+box.W*.5, box.Y+box.H*.7).Then(ui.Translation(0, -rise))
		p.Transform(move, paint)
	}
}
