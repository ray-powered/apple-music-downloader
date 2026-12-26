package player

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/playerstate"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// Notch player layout dimensions in DIPs.
const (
	NotchOpenW  = 468
	NotchFullW  = NotchOpenW + 60
	NotchFullH  = 240
	NotchIdleW  = 330
	NotchHelloW = 340
)

// NotchState carries the reactive geometry and presentation state driven by
// the macOS notch window host (or offscreen UI tests).
type NotchState struct {
	W0, H0      float32 // camera housing (or menu bar fallback) dimensions
	Real        bool    // display has a physical camera housing
	Open        bool    // pointer rests over the notch: expanded player shown
	Hello       bool    // first-playback greeting banner shown
	Activity    bool    // compact cover + audio level wings shown beside housing
	ShowVirtual bool    // keep a virtual notch visible on displays without one

	WindowVisible func() bool
	OnKeep        func()
	OnOpenMain    func(expandPlayer bool)

	// LevelsOverride lets tests supply deterministic spectrum bands without a
	// live audio device. Nil in production.
	LevelsOverride func() ([playerstate.SpectrumBands]float32, bool)

	rev  *ui.Signal[int]
	bars notchBarState
}

// Ensure initializes reactive signals on n.
func (n *NotchState) Ensure() {
	if n.W0 <= 0 {
		n.W0 = 200
	}
	if n.H0 <= 0 {
		n.H0 = 32
	}
	if n.rev == nil {
		n.rev = ui.NewSignal(0)
	}
}

// Bump wakes notch view subscribers after host state mutations.
func (n *NotchState) Bump() {
	if n == nil {
		return
	}
	n.Ensure()
	n.rev.Set(n.rev.Peek() + 1)
}

// CompactFrameSize returns a tight backing-store frame that fits the collapsed
// notch, its activity wings, flares, and spring overshoot without keeping the
// full expanded transparent Metal surface resident while collapsed.
func (n *NotchState) CompactFrameSize() (w, h float32) {
	n.Ensure()
	wings := n.W0 + 2*max(0, n.H0-12) + 20
	// Round up to an even DIP width so horizontal centering matches NotchFullW.
	w = float32((int(wings+41) + 1) &^ 1)
	h = float32(int(n.H0 + 12))
	return min(w, NotchFullW), min(h, NotchFullH)
}

// TargetSize returns the silhouette dimensions the notch animates toward.
func (n *NotchState) TargetSize(hasTrack bool) (w, h float32) {
	n.Ensure()
	switch {
	case n.Open && !hasTrack:
		return NotchIdleW, n.H0 + 72
	case n.Open:
		return NotchOpenW, n.H0 + 178
	case n.Hello && hasTrack:
		return NotchHelloW, n.H0 + 58
	case !n.Real && !n.ShowVirtual:
		// Over a menu bar without a camera housing, stay collapsed to zero so
		// menu bar items remain unobstructed until the pointer asks for it.
		return 0, 0
	case hasTrack && n.Activity:
		// Wings just wide enough for cover and level bars.
		return n.W0 + 2*max(0, n.H0-12) + 20, n.H0
	default:
		return n.W0, n.H0
	}
}

// notchBarState smooths per-band spectrum heights between frames.
type notchBarState struct {
	h    [playerstate.SpectrumBands]float32
	last time.Time
}

func (st *notchBarState) step(now time.Time, target [playerstate.SpectrumBands]float32, live bool) {
	dt := float32(now.Sub(st.last).Seconds())
	if st.last.IsZero() || dt > 0.2 {
		dt = 0.016
	}
	st.last = now
	for i := range st.h {
		tg := target[i]
		if !live {
			tg = 0
		}
		k := float32(18) // rises briskly
		if tg < st.h[i] {
			k = 6 // settles smoothly
		}
		st.h[i] += (tg - st.h[i]) * min(1, k*dt)
	}
}

func (st *notchBarState) group(from, to int) float32 {
	if to <= from {
		return 0
	}
	var sum float32
	for i := from; i < to; i++ {
		sum += st.h[i]
	}
	return sum / float32(to-from)
}

func drawNotchBars(p *ui.Painter, r ui.Rect, st *notchBarState, n int, color s.Color, minH float32) {
	if n <= 0 || r.W <= 0 || r.H <= 0 {
		return
	}
	gap := r.W / float32(n) * 0.38
	w := (r.W - gap*float32(n-1)) / float32(n)
	per := playerstate.SpectrumBands / n
	for i := range n {
		v := st.group(i*per, (i+1)*per)
		v = v * v * 1.15
		h := max(minH, min(r.H, r.H*v))
		x := r.X + float32(i)*(w+gap)
		p.Fill(ui.Rect{X: x, Y: r.Y + (r.H-h)/2, W: w, H: h}, color, w/2)
	}
}

// notchShape builds the continuous silhouette extending from the top bezel:
// concave top flares joining the screen edge and a softly rounded bottom foot.
func notchShape(cx, w, h, flare, foot float32) *ui.Path {
	const k = 0.5523
	l, r := cx-w/2, cx+w/2
	p := &ui.Path{}
	p.MoveTo(l-flare, 0)
	p.CubeTo(l-flare+flare*k, 0, l, flare-flare*k, l, flare)
	p.LineTo(l, h-foot)
	p.CubeTo(l, h-foot+foot*k, l+foot-foot*k, h, l+foot, h)
	p.LineTo(r-foot, h)
	p.CubeTo(r-foot+foot*k, h, r, h-foot+foot*k, r, h-foot)
	p.LineTo(r, flare)
	p.CubeTo(r, flare-flare*k, r+flare-flare*k, 0, r+flare, 0)
	p.Close()
	return p
}

// notchBarColor derives a vivid, readable level-bar tint over the pure-black
// notch housing from the active track's Apple Music catalog background color,
// falling back to AMDL's signature periwinkle accent.
func notchBarColor(tr listening.Track) s.Color {
	black := s.RGB(0, 0, 0)
	if pal := uitheme.ParsePalette(tr.Background, "", "", "", ""); pal.OK {
		c := pal.Bg.Mix(DeckWhite, 0.38)
		if uitheme.Contrast(c, black) < 5.0 {
			c = pal.Bg.Mix(DeckWhite, 0.68)
		}
		return c
	}
	return uitheme.DarkTokens.Accent.Mix(DeckWhite, 0.35)
}

// NotchView renders AMDL's macOS Notch Player inside the transparent top-edge
// panel window, replacing every interactive control with AMDL's own playback
// iconography, capsule SDF scrubber, monospace timestamps, and glass mode pills.
func (a View) NotchView(n *NotchState) {
	a.EnsureSignals()
	n.Ensure()
	c := ui.Current()
	a.SyncTextsLocale()
	ui.OnCleanup(func() { a.ForgetTheme(c) })
	a.SyncTheme(c)
	ui.Watch(func() struct {
		mode     string
		themes   uint64
		draft    uint64
		osAccent s.Color
		font     string
	} {
		_ = c.Locale()
		_ = a.RevSettingsForm().Get()
		_ = a.RuntimeSettings()
		return struct {
			mode     string
			themes   uint64
			draft    uint64
			osAccent s.Color
			font     string
		}{
			mode:     a.Theme().Get(),
			themes:   a.RevThemes().Get(),
			draft:    a.RevThemeDraft().Get(),
			osAccent: c.Preferences().Accent,
			font:     a.EffectiveUIFont(),
		}
	}, func(_, _ struct {
		mode     string
		themes   uint64
		draft    uint64
		osAccent s.Color
		font     string
	}) {
		a.SyncTheme(c)
	})
	a.RegisterDarkMemo(c)

	ui.DynamicOn(c.Locale, func(string) {
		a.SyncTextsLocale()
		a.notchContent(n)
	})
}

func (a View) notchContent(n *NotchState) {
	c := ui.Current()
	p := a.Player()
	c.Root().Style(s.Background(s.Transparent))

	// Match Ringo's Dynamic Island spring feel for organic expand/retract motion.
	spring := ui.Animation{Spring: ui.SpringOptions{Duration: 520 * time.Millisecond, Bounce: 0.22}}
	if !a.PageMotion() || a.NoMotion() {
		spring = ui.Animation{}
	} else {
		spring = a.Slowed(spring)
	}

	hasTrack := func() bool {
		return p != nil && p.Active()
	}
	wAnim := ui.AnimateTo(func() float32 {
		_ = n.rev.Get()
		tw, _ := n.TargetSize(hasTrack())
		return tw
	}, spring)
	hAnim := ui.AnimateTo(func() float32 {
		_ = n.rev.Get()
		_, th := n.TargetSize(hasTrack())
		return th
	}, spring)
	openAnim := ui.AnimateTo(func() float32 {
		_ = n.rev.Get()
		return uikit.Pick[float32](n.Open, 1, 0)
	}, spring)
	helloAnim := ui.AnimateTo(func() float32 {
		_ = n.rev.Get()
		return uikit.Pick[float32](n.Hello, 1, 0)
	}, spring)
	activityAnim := ui.AnimateTo(func() float32 {
		_ = n.rev.Get()
		return uikit.Pick[float32](n.Activity || n.Hello, 1, 0)
	}, spring)

	size := c.Size()
	var shadowPainter widgets.SoftShadowPainter
	stage := ui.Box().Key("notch-stage").Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(paint *ui.Painter, r ui.Rect) {
		w := max(0, wAnim.Peek())
		h := max(0, hAnim.Peek())
		if w < 1 || h < 1 {
			return
		}
		cx := r.X + r.W/2
		open := max(0, openAnim.Peek())
		hello := max(0, helloAnim.Peek())
		foot := 10 + 18*open + 8*hello*(1-min(1, open))
		flare := 6 + 8*open + 3*hello*(1-min(1, open))
		path := notchShape(cx, w, h, flare, foot)
		shadowAlpha := min(1, max(open, 0.65*hello))
		if shadowAlpha > 0.05 {
			cast := ui.Rect{X: cx - w/2, Y: r.Y + h - min(h, 40), W: w, H: min(h, 40)}
			shadowPainter.Draw(paint, r, cast, widgets.SoftShadow{
				OffsetY: 10,
				Blur:    26,
				Spread:  -6,
				Radius:  foot,
				Color:   s.RGBA(0, 0, 0, 0.45*shadowAlpha),
				Ground:  s.Transparent,
			})
		}
		paint.FillPath(path, s.RGB(0, 0, 0))
	})
	ui.Effect(func() {
		_ = size.Get()
		_ = wAnim.Get()
		_ = hAnim.Get()
		_ = openAnim.Get()
		_ = helloAnim.Get()
		stage.Repaint()
	})

	stage.Children(func() {
		body := ui.Box().Key("notch-body").Style(
			s.Position(s.Absolute), s.Top(0),
			s.Left(func() float32 { return size.Get().Width/2 - max(0, wAnim.Get())/2 }),
			s.Width(func() float32 { return max(0, wAnim.Get()) }),
			s.Height(func() float32 { return max(0, hAnim.Get()) }),
			s.Overflow(s.Clip), s.TextColor(DeckWhite),
			s.Dynamic(func() s.Attr {
				open := max(0, openAnim.Get())
				hello := max(0, helloAnim.Get())
				foot := 10 + 18*open + 8*hello*(1-min(1, open))
				return s.Radius(0, 0, foot, foot)
			}),
		)
		body.Children(func() {
			curID := func() string {
				if p == nil || !p.Active() {
					return ""
				}
				if id := p.Current().ID; id != "" {
					return id
				}
				return "loading"
			}
			ui.DynamicOn(curID, func(id string) {
				if id == "" || p == nil {
					a.notchIdle(n, openAnim, wAnim)
					return
				}
				a.notchCompact(n, activityAnim, openAnim)
				a.notchHello(n, helloAnim, openAnim, wAnim)
				ui.Show(func() bool { return openAnim.Get() > 0.02 }, func() {
					a.notchExpanded(n, openAnim, wAnim)
				})
			})
		})
	})
}

func (a View) notchCover(size, radius float32) {
	p := a.Player()
	widgets.ShowCover(func() widgets.Cover {
		tr := p.Current()
		var preview ui.ImageSource
		if a.Art() != nil {
			preview = a.Art().Preview(tr.Cover)
		}
		return widgets.Cover{
			ArtTemplate: tr.Cover,
			ArtPx:       max(96, int(size*2)),
			Image:       preview,
			HoldArt:     a.HoldArt,
			ArtKey:      a.ArtKey,
			Placeholder: DeckWhite.Alpha(0.10),
			Size:        size,
			Radius:      radius,
			Color:       1,
			Border:      DeckWhite.Alpha(0.12),
		}
	})
}

func (a View) notchCompact(n *NotchState, activityAnim, openAnim *ui.Animated) {
	shown := func() float32 { return min(1, max(0, activityAnim.Get()*(1-openAnim.Get()))) }
	ui.Show(func() bool { return shown() >= 0.02 }, func() {
		side := max(12, n.H0-12)
		ui.Row().Key("notch-compact").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
			s.Height(func() float32 { _ = n.rev.Get(); return n.H0 }),
			s.Padding(0, 7, 0, 7), s.Align(s.Center),
			ui.LiveOpacity(shown),
		).Children(func() {
			a.notchCover(side, min(side*0.28, 6))
			ui.Spacer()
			a.notchLevels(n, 16, side*0.7, 4, 15)
		})
	})
}

func (a View) notchLevels(n *NotchState, w, h float32, count int, fps float32) {
	p := a.Player()
	box := ui.Box().Style(s.Width(w), s.Height(h), s.NoShrink(true)).Draw(func(paint *ui.Painter, r ui.Rect) {
		var tr listening.Track
		if p != nil {
			tr = p.CurrentSignal.Peek()
		}
		barColor := notchBarColor(tr)
		var lv [playerstate.SpectrumBands]float32
		var live bool
		if n.LevelsOverride != nil {
			lv, live = n.LevelsOverride()
		} else if p != nil {
			if spec := p.State.Peek().Spectrum; spec != nil && spec.Levels != nil {
				lv, live = spec.Levels()
			}
		}
		n.bars.step(paint.Now(), lv, live)
		drawNotchBars(paint, r, &n.bars, count, barColor, 2.5)
		visible := n.WindowVisible == nil || n.WindowVisible()
		if (live || n.bars.group(0, playerstate.SpectrumBands) > 0.01) && visible && !a.NoMotion() {
			paint.AnimationFrameRate(fps)
		}
	})
	ui.Effect(func() {
		if p != nil {
			_ = p.Status.Get()
			_ = p.Playing()
			_ = p.Current()
		}
		_ = n.rev.Get()
		box.Repaint()
	})
}

func (a View) notchExpanded(n *NotchState, openAnim, wAnim *ui.Animated) {
	p := a.Player()
	openMain := func(expand bool) {
		if n.OnOpenMain != nil {
			n.OnOpenMain(expand)
			return
		}
		if expand && p != nil {
			p.Expanded.Set(true)
		}
		if a.Actions() != nil {
			a.Actions().ShowWindow()
		}
	}
	col := ui.Column().Key("notch-expanded").Style(
		s.Position(s.Absolute),
		s.Top(func() float32 { _ = n.rev.Get(); return n.H0 + 6 }),
		s.Left(func() float32 { return (max(0, wAnim.Get()) - NotchOpenW) / 2 }),
		s.Width(NotchOpenW), s.Padding(8, 22, 16, 22), s.Gap(10),
		ui.LiveOpacity(func() float32 { return min(1, max(0, openAnim.Get()*1.4-0.4)) }),
		ui.LivePose(func() s.Transform { return s.Transform{Y: (1 - openAnim.Get()) * -10} }),
	)
	col.Children(func() {
		// Top row: cover (opens Now Playing), title + artist/status, live level bars.
		ui.Row().Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Center)).Children(func() {
			cov := ui.ButtonBase().Key("notch-cover").Label(locales.PlayerNotchOpenNowPlaying()).Style(
				s.Width(60), s.Height(60), s.Radius(10), s.NoShrink(true),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Scale(1.04)), s.Pressed(s.Scale(0.98)),
				ui.Animate(DeckTouch),
			).FocusRing(false).OnClick(func() { openMain(true) })
			cov.Children(func() {
				a.notchCover(60, 10)
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Text(func() string { return p.Current().Title }).Style(
					s.FontSize(14.5), s.FontWeight(700), s.TextColor(DeckWhite),
					s.SingleLine(true), s.Ellipsis("…"),
				)
				a.notchSubtitle(openMain)
			})
			a.notchLevels(n, 26, 22, 5, 24)
		})

		// Timeline row: AMDL monospace timestamps + AMDL capsule SDF scrubber.
		p.notchTimelineRow()

		// Transport row: AMDL's signature animated shuffle, 3-triangle skips,
		// morphing play/pause, and rotating repeat with circular glass active pills.
		a.notchTransport()
	})
}

func (a View) notchSubtitle(openMain func(expand bool)) {
	p := a.Player()
	resolved := a.ResolveTrackCredits(p.Current)
	bylineMemo := ui.NewMemoFunc(func() uikit.ArtistByline {
		return uikit.TrackArtistByline(resolved())
	}, uikit.ArtistByline.Equal)
	type notchSubMode uint8
	const (
		notchSubArtist notchSubMode = iota
		notchSubFailed
		notchSubSlow
		notchSubLoading
	)
	ui.DynamicOn(func() notchSubMode {
		st := p.Status.Get()
		switch {
		case p.failed():
			return notchSubFailed
		case p.slow():
			return notchSubSlow
		case st.Loading && !st.Playing:
			return notchSubLoading
		default:
			return notchSubArtist
		}
	}, func(mode notchSubMode) {
		textStyle := s.Of(s.FontSize(12.5), s.SingleLine(true), s.Ellipsis("…"))
		switch mode {
		case notchSubFailed:
			ui.Text(p.artistOrError).Style(textStyle, s.TextColor(s.Hex("#ffe2d9")))
		case notchSubSlow:
			ui.Text(locales.PlayerSlowConnection()).Style(textStyle, s.TextColor(uitheme.DarkTokens.Warn))
		case notchSubLoading:
			ui.Text(locales.PlayerNotchBuffering()).Style(textStyle, s.TextColor(DeckMuted))
		default:
			ui.Dynamic(func() {
				b := bylineMemo.Get()
				if b.Text == "" {
					ui.Text(" ").Style(textStyle, s.TextColor(DeckMuted))
					return
				}
				a.PlayerArtistLinks("notch-artist", b, textStyle, s.Of(s.MinWidth(0), s.MaxWidth(s.Fill), s.AlignSelf(s.Start)), false, nil, func(cr client.ArtistCredit) {
					p.Expanded.Set(false)
					a.OpenArtistDirect(client.SearchHit{Type: "artist", ID: cr.ID, Name: cr.Name}, b.Storefront)
					openMain(false)
				}, nil)
			})
		}
	})
}

func (a View) notchTransport() {
	p := a.Player()
	ui.Row().Key("notch-transport").Style(
		s.Width(s.Fill), s.Height(42), s.Align(s.Center), s.Justify(s.Center), s.Gap(20),
	).Children(func() {
		p.shuffleKeySized("notch-shuffle", 32, 16)
		p.skipKey("notch-previous", locales.PlayerPrevious(), 36, 20, DeckWhite, -1, p.Previous)
		label := func() string {
			if p.Playing() {
				return locales.PlayerPause()
			}
			return locales.PlayerPlay()
		}
		toggle := transportKey("notch-toggle", 42, p.Toggle).Label(label).FocusRing(false)
		toggle.Children(func() {
			p.transportIcon(25, DeckWhite)
		})
		p.skipKey("notch-next", locales.PlayerNext(), 36, 20, DeckWhite, 1, func() { p.Send("next", 0) })
		p.repeatKeySized("notch-repeat", 32, 16)
	})
}

func (a View) notchHello(n *NotchState, helloAnim, openAnim, wAnim *ui.Animated) {
	shown := func() float32 { return min(1, max(0, helloAnim.Get()*(1-openAnim.Get()))) }
	ui.Show(func() bool { return shown() >= 0.02 }, func() {
		ui.Row().Key("notch-hello").Style(
			s.Position(s.Absolute),
			s.Top(func() float32 { _ = n.rev.Get(); return n.H0 + 2 }),
			s.Left(func() float32 { return (max(0, wAnim.Get()) - NotchHelloW) / 2 }),
			s.Width(NotchHelloW), s.Padding(6, 14, 14, 20), s.Gap(12), s.Align(s.Center),
			ui.LiveOpacity(func() float32 { return min(1, max(0, shown()*1.4-0.4)) }),
			ui.LivePose(func() s.Transform { return s.Transform{Y: (1 - shown()) * -8} }),
		).Children(func() {
			title, hint := locales.PlayerNotchGreetTitle(), locales.PlayerNotchGreetHint()
			if !n.Real {
				title, hint = locales.PlayerNotchGreetTopTitle(), locales.PlayerNotchGreetTopHint()
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(title).Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(DeckWhite), s.SingleLine(true), s.Ellipsis("…"))
				ui.Text(hint).Style(s.FontSize(11.5), s.TextColor(DeckMuted), s.SingleLine(true), s.Ellipsis("…"))
			})
			b := notchPillButton("notch-keep", locales.PlayerNotchTurnOn(), locales.PlayerNotchTurnOnLabel(), func() {
				if n.OnKeep != nil {
					n.OnKeep()
				}
			})
			_ = b
		})
	})
}

func (a View) notchIdle(n *NotchState, openAnim, wAnim *ui.Animated) {
	ui.Show(func() bool { return openAnim.Get() >= 0.02 }, func() {
		ui.Row().Key("notch-idle").Style(
			s.Position(s.Absolute),
			s.Top(func() float32 { _ = n.rev.Get(); return n.H0 + 4 }),
			s.Left(func() float32 { return (max(0, wAnim.Get()) - NotchIdleW) / 2 }),
			s.Width(NotchIdleW), s.Padding(10, 20, 14, 20), s.Gap(12), s.Align(s.Center),
			ui.LiveOpacity(func() float32 { return min(1, max(0, openAnim.Get()*1.4-0.4)) }),
		).Children(func() {
			ui.Box().Style(
				s.Width(36), s.Height(36), s.Radius(10), s.NoShrink(true),
				deckGlass, s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.Icon(uitheme.IcHeadset).Style(s.FontSize(18), s.TextColor(DeckWhite))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text("AMDL").Style(s.FontSize(14), s.FontWeight(700), s.TextColor(DeckWhite), s.SingleLine(true))
				ui.Text(locales.PlayerNotchNotPlaying()).Style(s.FontSize(12), s.TextColor(DeckMuted), s.SingleLine(true))
			})
			notchPillButton("notch-open", locales.PlayerNotchOpen(), locales.ActionOpenAMDL(), func() {
				if n.OnOpenMain != nil {
					n.OnOpenMain(false)
				} else if a.Actions() != nil {
					a.Actions().ShowWindow()
				}
			})
		})
	})
}

// notchPillButton renders AMDL's crisp inverse pill button over the pure-black
// notch surface (matching AMDL's dark-mode Pill / PillInk tokens).
func notchPillButton(key, text, label string, click func()) ui.Element {
	b := ui.ButtonBase().Key(key).Label(label).FocusRing(false).Style(
		s.Height(28), s.Padding(0, 14), s.Radius(uitheme.RadiusFull), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Background(uitheme.DarkTokens.Pill),
		s.Hover(s.Opacity(0.92)), s.Pressed(s.Opacity(0.80)),
		ui.Animate(DeckTouch),
	).OnClick(click)
	b.Children(func() {
		ui.Text(text).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(uitheme.DarkTokens.PillInk), s.SingleLine(true))
	})
	return b
}
