package ui

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

type artistSourceReg struct {
	el    ui.Element
	from  string
	srcPx int
}

// artistFlight moves an artist's circular avatar between its search tile and
// the inline artist view header while the two views crossfade inside home's
// search stage.
type artistFlight struct {
	artistID string
	from     string
	term     string
	focus    string
	hit      client.SearchHit
	leaving  store.ArtistPages

	q             float32
	moving, still bool
	out, instant  bool
	ready         bool
	matched       bool

	fadeFrom, fadeTo float32
	fadeAt           time.Time

	stage         ui.Rect
	pick          ui.Rect
	src, srcWas   ui.Rect
	dst, dstWas   ui.Rect
	srcOK, srcOKW bool
	dstOK, dstOKW bool
	srcPx         int

	// Retained 1.0 animation state and element registries.
	anim        *ui.Animated
	loop        *ui.FrameLoop
	animGoal    float32
	animSpring  ui.Animation
	animStarted bool
	stageEl     ui.Element
	resultsEl   ui.Element
	destEl      ui.Element
	sources     []*artistSourceReg
}

func (f *artistFlight) reset() {
	if f.loop != nil {
		f.loop.Stop()
	}
	if f.anim != nil {
		f.anim.Jump(0)
	}
	anim, loop := f.anim, f.loop
	stageEl, resultsEl, destEl, sources := f.stageEl, f.resultsEl, f.destEl, f.sources
	*f = artistFlight{
		anim:      anim,
		loop:      loop,
		stageEl:   stageEl,
		resultsEl: resultsEl,
		destEl:    destEl,
		sources:   sources,
	}
}

func (f *artistFlight) snap() {
	if !f.moving && f.q == 0 {
		return
	}
	if f.loop != nil {
		f.loop.Stop()
	}
	f.leaving = store.ArtistPages{}
	f.moving = false
	f.out = false
	f.ready = false
	f.matched = false
	f.srcOK, f.srcOKW = false, false
	f.dstOK, f.dstOKW = false, false
	f.pick = ui.Rect{}
	if f.artistID == "" {
		f.q = 0
		f.from = ""
		f.srcPx = 0
	} else {
		f.q = 1
	}
	if f.anim != nil {
		f.anim.Jump(f.q)
	}
	f.animStarted = false
	f.instant = true
}

func (f *artistFlight) active() bool {
	return f.ready && f.moving && !f.still && f.srcOK && f.dstOK
}

func (f *artistFlight) showResults(inArtist bool) bool {
	return !inArtist || f.moving
}

func (f *artistFlight) showArtist(inArtist bool) bool {
	return inArtist || f.moving
}

func (f *artistFlight) resultsOpacity() float32 {
	if !f.moving {
		return 1
	}
	if f.still {
		return 1 - f.q
	}
	if f.out {
		return 1 - textmorph.Smoothstep(outLand, 0.55, f.q)
	}
	return 1 - textmorph.Smoothstep(0, 0.45, f.q)
}

func (f *artistFlight) artistOpacity() float32 {
	if !f.moving {
		return 1
	}
	if f.still {
		return f.q
	}
	if f.out {
		return textmorph.Smoothstep(0.5, 0.95, f.q)
	}
	return textmorph.Smoothstep(0.47, 0.88, f.q)
}

func (f *artistFlight) artistRise() float32 {
	if !f.moving || f.still {
		return 0
	}
	if f.out {
		return flightRise * (1 - textmorph.Smoothstep(0.5, 1, f.q))
	}
	return flightRise * (1 - textmorph.Smoothstep(0.47, 1, f.q))
}

func (f *artistFlight) stageBounds(stage ui.Element) {
	if stage.Valid() {
		if r := stage.LayoutBounds(); r.W > 0 {
			f.stage = r
		}
	}
}

func (f *artistFlight) onStage(box ui.Rect) bool {
	if box.W <= 0 || box.H <= 0 {
		return false
	}
	if f.stage.W <= 0 || f.stage.H <= 0 {
		return true
	}
	return box.Y+box.H > f.stage.Y && box.Y < f.stage.Y+f.stage.H
}

func (a *App) openArtist(h client.SearchHit, pick ui.Rect, srcPx int) {
	a.cancelPendingRouteJob()
	a.leaveRoute(false)
	s := a.Store
	a.navEpoch = s.DBEpoch()
	q := &s.Search
	a.searchSel, a.searchReveal, a.searchKeyed = "", false, false
	a.backKeyed, a.focusArtistBack = false, false
	a.clearPendingScroll("home-artist")
	if st := a.scrolls["home-artist"]; st != nil {
		st.ScrollTo(0, 0)
	}
	a.clearNavStack()
	a.savedHomeView = nil
	a.pushNavEntry(navEntry{kind: navEntryScreen, screen: ScreenHome})
	f := &a.artistFly
	if !a.PageMotion {
		f.reset()
		s.OpenArtistHit(h)
		a.Sync()
		return
	}
	a.beginMotionCapture("Artist open", 800*time.Millisecond)
	f.artistID = h.ID
	f.from = a.hitFrom(h)
	f.term = q.Term
	f.focus = q.Focus
	f.hit = h
	f.leaving = store.ArtistPages{}
	if pick.W > 0 {
		f.pick = pick
	}
	if srcPx > 0 {
		f.srcPx = srcPx
	}
	f.out = false
	if f.q <= 0 {
		f.ready = false
		f.matched = false
		f.srcOK, f.dstOK = false, false
	} else {
		f.ready = f.dstOK || f.dstOKW
	}
	s.OpenArtistHit(h)
	a.Sync()
}

func (a *App) closeArtist(keyed bool) {
	a.cancelPendingRouteJob()
	a.leaveRoute(false)
	s := a.Store
	ar := s.Search.Artist
	a.backKeyed, a.focusArtistBack = false, false
	if entry, ok := a.popNavEntry(); ok {
		switch entry.kind {
		case navEntryAlbum:
			a.searchSel, a.searchReveal, a.searchKeyed = "", false, false
			a.artistFly.reset()
			s.OpenArtist("")
			a.restoreAlbumEntry(entry)
			return
		case navEntryArtist:
			a.restoreArtistEntry(entry)
			return
		case navEntryScreen:
			if entry.screen != ScreenHome {
				a.searchSel, a.searchReveal, a.searchKeyed = "", false, false
				a.artistFly.reset()
				s.OpenArtist("")
				a.goScreen(entry.screen, false)
				return
			}
		}
	}
	if s.Search.Term != "" {
		a.searchSel = store.HitKey(ar.Artist)
		a.searchReveal, a.searchKeyed = true, keyed
	} else {
		a.searchSel, a.searchReveal, a.searchKeyed = "", false, false
	}
	f := &a.artistFly
	if !a.PageMotion || ar.ID == "" || s.Search.Term == "" {
		f.reset()
		s.OpenArtist("")
		if keyed && s.Search.Term != "" {
			a.requestGridFocus()
		}
		a.Sync()
		return
	}
	a.beginMotionCapture("Artist close", 800*time.Millisecond)
	f.leaving = ar
	f.hit = ar.Artist
	f.artistID = ar.ID
	f.from = a.hitFrom(ar.Artist)
	f.term = s.Search.Term
	f.focus = s.Search.Focus
	if f.q >= 1 {
		f.ready = false
		f.matched = false
		f.srcOK = false
	} else {
		f.ready = f.srcOK || f.srcOKW
	}
	s.OpenArtist("")
	if keyed {
		a.requestGridFocus()
	}
	a.Sync()
}

func (a *App) reopenArtist() {
	f := &a.artistFly
	if f.hit.ID == "" {
		return
	}
	a.openArtist(f.hit, f.pick, f.srcPx)
}

type artistWatchKey struct {
	rev          uint64
	reduceMotion bool
}

func (a *App) artistFlightQ(stage ui.Element) {
	a.ensureSignals()
	c := ui.Current()
	f := &a.artistFly
	f.stageEl = stage
	f.stageBounds(stage)
	f.still = ui.Untrack(func() bool { return c.Preferences().ReduceMotion })

	initQ := f.q
	if a.Store.Search.Artist.ID != "" && (!a.PageMotion || f.instant) {
		initQ = 1
		f.instant = false
		f.ready = true
		f.moving = false
	}
	anim := ui.NewAnimated(initQ, flightSpring)
	loop := ui.OnFrame(func(fr ui.Frame) bool {
		return a.stepArtistFlight(fr.Now)
	})
	loop.Stop()

	f.anim = anim
	f.loop = loop
	f.animStarted = false
	f.q = initQ
	if f.moving {
		loop.Start()
	}

	ui.OnCleanup(func() {
		if f.stageEl == stage {
			f.stageEl = ui.Element{}
		}
		if f.loop == loop {
			f.loop = nil
		}
		if f.anim == anim {
			f.anim = nil
			f.animStarted = false
		}
	})

	ui.Watch(func() artistWatchKey {
		return artistWatchKey{
			rev:          a.sig.revArtist.Get(),
			reduceMotion: c.Preferences().ReduceMotion,
		}
	}, func(_, _ artistWatchKey) {
		a.syncArtistFlight(c.Now())
	})
}

func (f *artistFlight) startSpring(aim float32, spring ui.Animation) {
	if !f.animStarted || f.animGoal != aim || f.animSpring.Spring != spring.Spring || f.animSpring.Duration != spring.Duration {
		f.animGoal = aim
		f.animSpring = spring
		f.animStarted = true
		f.anim.Animate(aim, spring)
	}
}

func (a *App) syncArtistFlight(now time.Time) {
	c := a.uiCtx()
	s := a.Store
	q := &s.Search
	f := &a.artistFly
	if f.anim == nil || f.loop == nil {
		return
	}
	f.stageBounds(f.stageEl)
	f.still = ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
	inArtist := q.Artist.ID != ""

	if inArtist && f.artistID != q.Artist.ID {
		f.artistID = q.Artist.ID
		f.hit = q.Artist.Artist
		f.from = a.hitFrom(q.Artist.Artist)
		f.term = q.Term
		f.focus = q.Focus
		f.leaving = store.ArtistPages{}
		if !a.PageMotion {
			f.instant = true
		}
	}
	if (f.moving || f.q > 0) && (q.Term != f.term || q.Focus != f.focus) {
		f.reset()
		a.bumpFly()
		return
	}

	if !a.PageMotion || f.instant {
		target := float32(0)
		if inArtist {
			target = 1
		}
		wasMoving := f.moving
		f.instant = false
		f.anim.Jump(target)
		f.q, f.fadeFrom, f.fadeTo = target, target, target
		f.moving = false
		f.ready = inArtist
		f.matched = false
		a.settleArtistFlightRest(wasMoving, inArtist)
		f.loop.Stop()
		a.bumpFly()
		return
	}

	needStart := (inArtist && (!f.ready || f.q < 1 || f.moving)) ||
		(!inArtist && (f.q > 0 || f.moving || f.leaving.ID != "" || f.artistID != "" || f.from != "" || f.ready))
	if !needStart {
		return
	}

	f.ready = f.ready || f.matched || f.still
	target := float32(0)
	if inArtist && f.ready || !inArtist && !f.ready && f.q > 0 {
		target = 1
	}
	f.out = !inArtist && f.ready && !f.still

	if f.still {
		if target != f.fadeTo {
			f.fadeFrom, f.fadeTo, f.fadeAt = f.q, target, now
		}
		f.anim.Jump(target)
		f.animStarted = false
	} else if target == 0 && f.q <= 0 {
		f.anim.Jump(0)
		f.animStarted = false
	} else if f.ready {
		aim, spring := target, flightSpring
		if f.out && f.q > 0 {
			aim, spring = -flightPast, flightBack
		}
		f.startSpring(aim, a.tune.slowed(spring))
	}

	if f.animStarted && f.anim.Settled() {
		f.animStarted = false
	}
	needLayout := !f.ready && (inArtist || f.q > 0)
	wasMoving := f.moving
	f.moving = f.q != target || (f.q > 0 && f.q < 1) || needLayout || (!f.still && f.animStarted)
	if f.moving {
		f.loop.Stop()
		f.loop.Start()
	} else {
		f.loop.Stop()
		a.settleArtistFlightRest(wasMoving, inArtist)
	}
	a.bumpFly()
}

func (a *App) settleArtistFlightRest(wasMoving, inArtist bool) {
	f := &a.artistFly
	if wasMoving {
		a.finishMotionCapture()
	}
	f.out = false
	f.animStarted = false
	if f.q == 0 && !inArtist {
		f.leaving = store.ArtistPages{}
		f.artistID = ""
		f.from = ""
		f.srcPx = 0
		f.pick = ui.Rect{}
		f.ready = false
		f.matched = false
		f.src, f.srcWas = ui.Rect{}, ui.Rect{}
		f.dst, f.dstWas = ui.Rect{}, ui.Rect{}
		f.srcOK, f.srcOKW = false, false
		f.dstOK, f.dstOKW = false, false
	}
}

func (a *App) stepArtistFlight(now time.Time) bool {
	c := a.uiCtx()
	s := a.Store
	q := &s.Search
	f := &a.artistFly
	if f.anim == nil {
		return false
	}
	f.stageBounds(f.stageEl)
	f.still = ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
	inArtist := q.Artist.ID != ""

	if inArtist && f.artistID != q.Artist.ID {
		f.artistID = q.Artist.ID
		f.hit = q.Artist.Artist
		f.from = a.hitFrom(q.Artist.Artist)
		f.term = q.Term
		f.focus = q.Focus
		f.leaving = store.ArtistPages{}
		if !a.PageMotion {
			f.instant = true
		}
	}
	if (f.moving || f.q > 0) && (q.Term != f.term || q.Focus != f.focus) {
		f.reset()
		a.bumpFly()
		return false
	}

	// Phase 1 & 2: snapshot previous bounds and evaluate mounted sources/dest.
	f.srcWas, f.srcOKW = f.src, f.srcOK
	f.dstWas, f.dstOKW = f.dst, f.dstOK
	f.src, f.srcOK = ui.Rect{}, false
	f.dst, f.dstOK = ui.Rect{}, false

	if !f.still {
		was := f.srcWas
		if !f.srcOKW || was.W <= 0 {
			was = f.pick
		}
		for _, reg := range f.sources {
			if reg.from == "" || reg.from != f.from || !reg.el.Valid() {
				continue
			}
			box := reg.el.Bounds()
			if !f.onStage(box) {
				continue
			}
			if f.srcOK && was.W > 0 && centerDist(box, was) >= centerDist(f.src, was) {
				continue
			}
			f.src, f.srcOK = box, true
			if reg.srcPx > 0 {
				f.srcPx = reg.srcPx
			}
		}
	}
	if !f.ready && !inArtist && f.resultsEl.Valid() && f.resultsEl.LayoutBounds().W > 0 {
		f.matched = true
	}
	if f.destEl.Valid() {
		if !inArtist && f.ready {
			// On reverse flight after frame 0, freeze the header avatar slot measured
			// at rest (q=1) so artistView's exit translation does not drift it.
			f.dst, f.dstOK = f.dstWas, f.dstOKW
		} else {
			dst := f.destEl.LayoutBounds()
			vis := f.destEl.Bounds()
			if vis.W <= 0 && inArtist && !f.ready {
				vis = dst
			}
			if dst.W > 0 && dst.H > 0 {
				if inArtist {
					if f.onStage(vis) {
						f.dst, f.dstOK = dst, true
					}
					f.matched = true
				} else if f.onStage(vis) {
					f.dst, f.dstOK = vis, true
				}
			}
		}
	}

	if !a.PageMotion || f.instant {
		target := float32(0)
		if inArtist {
			target = 1
		}
		wasMoving := f.moving
		f.instant = false
		f.anim.Jump(target)
		f.q, f.fadeFrom, f.fadeTo = target, target, target
		f.moving = false
		f.ready = inArtist
		f.matched = false
		a.settleArtistFlightRest(wasMoving, inArtist)
		a.bumpFly()
		return false
	}

	f.ready = f.ready || f.matched || f.still
	f.matched = false

	target := float32(0)
	if inArtist && f.ready || !inArtist && !f.ready && f.q > 0 {
		target = 1
	}
	f.out = !inArtist && f.ready && !f.still

	needReorder := false
	if f.still {
		cur := f.fadeTo
		if k := float32(now.Sub(f.fadeAt)) / float32(flightFade); k < 1 {
			cur = f.fadeFrom + (f.fadeTo-f.fadeFrom)*k
		}
		if target != f.fadeTo {
			f.fadeFrom, f.fadeTo, f.fadeAt = cur, target, now
		}
		f.anim.Jump(target)
		f.animStarted = false
		f.q = cur
	} else {
		if f.ready {
			aim, spring := target, flightSpring
			if f.out && f.q > 0 {
				aim, spring = -flightPast, flightBack
			}
			wasStarted := f.animStarted
			f.startSpring(aim, a.tune.slowed(spring))
			if !wasStarted && f.animStarted {
				needReorder = true
			}
			f.q = f.anim.Peek()
		}
		f.fadeFrom, f.fadeTo = target, target
		if f.out && f.q <= 0 {
			f.anim.Jump(0)
			f.animStarted = false
			f.q = 0
		}
	}

	if f.animStarted && f.anim.Settled() {
		f.animStarted = false
	}
	needLayout := !f.ready && (inArtist || f.q > 0)
	wasMoving := f.moving
	f.moving = f.q != target || (f.q > 0 && f.q < 1) || needLayout || (!f.still && f.animStarted)
	if !f.moving {
		a.settleArtistFlightRest(wasMoving, inArtist)
	}
	a.bumpFly()
	if f.moving && needReorder && f.loop != nil {
		f.loop.Stop()
		f.loop.Start()
	}
	return f.moving
}

func (a *App) styleArtistResults(el ui.Element) {
	a.ensureSignals()
	f := &a.artistFly
	f.resultsEl = el
	ui.OnCleanup(func() {
		if f.resultsEl == el {
			f.resultsEl = ui.Element{}
		}
	})
	el.Disabled(func() bool {
		_ = a.sig.fly.Get()
		return f.moving
	}).DimDisabled(false).Style(
		style.Invisible(func() bool {
			_ = a.sig.fly.Get()
			if !f.moving {
				return false
			}
			if !f.ready && a.Store.Search.Artist.ID == "" {
				return true
			}
			return f.resultsOpacity() <= 0
		}),
		ui.LiveOpacity(func() float32 {
			_ = a.sig.fly.Get()
			if !f.moving {
				return 1
			}
			return f.resultsOpacity()
		}),
	)
	if runtime.GOOS != "js" {
		el.Blur(func() float64 {
			_ = a.sig.fly.Get()
			if !f.moving || f.still || f.out {
				return 0
			}
			if !f.ready && a.Store.Search.Artist.ID == "" {
				return 0
			}
			return flightBlurRadius(f.resultsOpacity())
		})
	}
}

func (a *App) styleArtistView(el ui.Element) {
	a.ensureSignals()
	f := &a.artistFly
	el.Disabled(func() bool {
		_ = a.sig.fly.Get()
		return f.moving
	}).DimDisabled(false).Style(
		style.Invisible(func() bool {
			_ = a.sig.fly.Get()
			if !f.moving {
				return false
			}
			if !f.ready && a.Store.Search.Artist.ID != "" {
				return true
			}
			return f.artistOpacity() <= 0
		}),
		ui.LiveOpacity(func() float32 {
			_ = a.sig.fly.Get()
			if !f.moving {
				return 1
			}
			return f.artistOpacity()
		}),
		ui.LivePose(func() style.Transform {
			_ = a.sig.fly.Get()
			if !f.moving {
				return style.Transform{}
			}
			return style.Transform{Y: f.artistRise()}
		}),
	)
	if runtime.GOOS != "js" {
		el.Blur(func() float64 {
			_ = a.sig.fly.Get()
			if !f.moving || f.still {
				return 0
			}
			if !f.ready && a.Store.Search.Artist.ID != "" {
				return 0
			}
			return flightBlurRadius(f.artistOpacity())
		})
	}
}

func (a *App) artistFlySource(el ui.Element, from string, srcPx int) {
	a.ensureSignals()
	f := &a.artistFly
	reg := &artistSourceReg{el: el, from: from, srcPx: srcPx}
	f.sources = append(f.sources, reg)
	ui.OnCleanup(func() {
		for i, x := range f.sources {
			if x == reg {
				f.sources = append(f.sources[:i], f.sources[i+1:]...)
				break
			}
		}
	})
	el.Style(style.Invisible(func() bool {
		_ = a.sig.fly.Get()
		return f.active() && from != "" && from == f.from
	}))
}

func (a *App) artistFlyDest(el ui.Element) {
	a.ensureSignals()
	f := &a.artistFly
	f.destEl = el
	ui.OnCleanup(func() {
		if f.destEl == el {
			f.destEl = ui.Element{}
		}
	})
	el.Style(style.Invisible(func() bool {
		_ = a.sig.fly.Get()
		return f.active()
	}))
}

func (a *App) artistAvatarFallback(h client.SearchHit) ui.ImageSource {
	if a.artistFly.srcPx > 0 {
		if src := a.peekArt(h.ArtworkURL, a.artistFly.srcPx); src != nil {
			return src
		}
		// A zoom or display change can move the tile to another bucket
		// while the artist is open.
		return a.Art.Preview(h.ArtworkURL)
	}
	return nil
}

func (a *App) artistFlyOverlay(_ ui.Element) {
	a.ensureSignals()
	f := &a.artistFly
	ui.Show(func() bool {
		_ = a.sig.fly.Get()
		return f.moving
	}, func() {
		ui.Show(func() bool {
			_ = a.sig.fly.Get()
			return f.active()
		}, func() {
			over := ui.Box().Key("artist-fly").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).PassThrough(true)
			over.Children(func() {
				widgets.ShowCover(func() widgets.Cover {
					_ = a.sig.revArtist.Get()
					_ = a.sig.fly.Get()
					h := f.hit
					if a.Store.Search.Artist.ID != "" && a.Store.Search.Artist.Artist.ID != "" {
						h = a.Store.Search.Artist.Artist
					} else if f.leaving.ID != "" && f.leaving.Artist.ID != "" {
						h = f.leaving.Artist
					}
					return widgets.Cover{
						ArtTemplate: h.ArtworkURL,
						ArtPx:       192,
						HoldArt:     a.holdArt,
						ArtKey:      artKey,
						Image:       a.artistAvatarFallback(h),
						Placeholder: uikit.HitPalette(h).Bg,
						Size:        f.dst.W,
						Radius:      radiusFull,
						Color:       1,
						Place: func(ui.Element) widgets.Placement {
							_ = a.sig.fly.Get()
							t := textmorph.Unit(f.q)
							cur := ui.Rect{
								X: textmorph.Lerp(f.src.X, f.dst.X, t),
								Y: textmorph.Lerp(f.src.Y, f.dst.Y, t),
								W: textmorph.Lerp(f.src.W, f.dst.W, t),
								H: textmorph.Lerp(f.src.H, f.dst.H, t),
							}
							sc := float32(1)
							if f.dst.W > 0 {
								sc = cur.W / f.dst.W
							}
							return widgets.Placement{
								X:      cur.X - f.dst.X,
								Y:      cur.Y - f.dst.Y,
								Scale:  sc,
								Radius: radiusFull,
							}
						},
					}
				}).Style(
					style.Position(style.Absolute),
					style.Left(func() style.Length {
						_ = a.sig.fly.Get()
						o := f.stage
						if o.W <= 0 {
							o = over.LayoutBounds()
						}
						return style.Offset(f.dst.X - o.X)
					}),
					style.Top(func() style.Length {
						_ = a.sig.fly.Get()
						o := f.stage
						if o.W <= 0 {
							o = over.LayoutBounds()
						}
						return style.Offset(f.dst.Y - o.Y)
					}),
				)
			})
		})
		// Keep the pointer off both layers while the artist flight moves; clicking
		// the leaving tile's slot while flying back reopens the artist.
		guard := ui.Box().Key("artist-flight-guard").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0))
		guard.Children(func() {
			ui.Show(func() bool {
				_ = a.sig.fly.Get()
				return f.out && f.srcOK
			}, func() {
				again := ui.ButtonBase().Key("reopen-artist").Label(locales.ActionOpenAgain()).Style(
					style.Position(style.Absolute),
					style.Left(func() style.Length {
						_ = a.sig.fly.Get()
						o := f.stage
						if o.W <= 0 {
							o = guard.LayoutBounds()
						}
						return style.Offset(f.src.X - o.X)
					}),
					style.Top(func() style.Length {
						_ = a.sig.fly.Get()
						o := f.stage
						if o.W <= 0 {
							o = guard.LayoutBounds()
						}
						return style.Offset(f.src.Y - o.Y)
					}),
					style.Width(func() style.Length {
						_ = a.sig.fly.Get()
						return style.Px(f.src.W)
					}),
					style.Height(func() style.Length {
						_ = a.sig.fly.Get()
						return style.Px(f.src.H)
					}),
					style.Cursor(style.CursorPointer),
				)
				again.OnClick(func() {
					a.reopenArtist()
				})
			})
		})
	})
}
