package ui

import (
	"math"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/widgets"
)

// The album page comes in over the screen it was opened from and goes back
// out over it: while it moves both are built, the page above. The cover of
// what was clicked, and from the queue's hero its label, title, artist and
// tags too, fly from where that screen shows them to their places on the
// page (shared elements), a text as one copy of itself that changes size
// and place; the page's lower panel comes in over the screen under it,
// which thins out only once the panel is half in (cross), and the rest of
// the page fades in as it rises a little. The page's lower panel slides
// from the top of the list under it, and the light behind both turns from
// the one screen's to the other's (backdrop). Everything follows one value,
// q, from 0 (the screen under) to 1 (the page), on a spring, which Back
// turns round from wherever it is: the cover goes with q itself, so it sets
// off at once and leads, and the rest follows from crossover (travel).
// While the desktop asks for less motion, q is a short fade, and nothing
// flies.

// flightSpring is how q comes in: critically damped, so nothing
// overshoots, 95% of the way in 0.29 s and 99% in 0.4 s; it comes to rest
// within a thousandth of the way, under half a DIP of the longest flight.
var flightSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 380 * time.Millisecond}}

// flightBack is how q goes out: about as long as it comes in (within a
// third of it), and aimed flightPast below 0, so that the flight ends as q
// gets to 0, where the cover lands, in about 0.47 s, still moving under 1%
// of its way a frame rather than over the spring's slow tail.
var flightBack = ui.Animation{Spring: ui.SpringOptions{Duration: 540 * time.Millisecond}}

const (
	// flightFade is how long q takes while the desktop asks for less
	// motion.
	flightFade = 150 * time.Millisecond
	// flightRise is how far what only the page has rises as it comes in.
	flightRise = 16
	// flightBlur is how far, in DIPs, what fades in a flight is blurred
	// once it has all but faded (fade).
	flightBlur = 3
	// flightPast is how far below 0 q aims going out (flightBack).
	flightPast = 0.03
	// crossover is the q from which what flies, but the cover, moves
	// (travel), once the screens are crossing coming in (cross).
	crossover = 0.2
	// outLand is the q by which, going out, the screens have crossed back
	// and the light has turned (cross, light): the cover settles the last
	// of its way over its own screen.
	outLand = 0.12
	// inCross and outCross are how much of q the screens take to cross
	// (cross): coming in from the start, over the first few frames, and
	// going out down to outLand, over about twelve frames, so that what
	// only the screen under has, as the queue's recently finished row,
	// comes in rather than pops in.
	inCross, outCross = 0.45, 0.58
	// inParts and outParts are the q from which the page's own parts show
	// (partsFrom): coming in, as the screen under thins out, so the two
	// overlap a little and the window never stands blank between them;
	// going out, they are gone before the screen under starts to show
	// (cross), so that no word of the page is left over one of the screen.
	inParts, outParts = 0.3, 0.72
	// textSwap is how far from its end of the way a text that morphs
	// changes from its match's lines to the page's, or back: late, where
	// the two nearly coincide, and while it still moves.
	textSwap = 0.12
	// coverVideoFrom and coverVideoTo bound the sqrt(lead) progress interval
	// over which a motion cover crossfades toward or from a static source cover.
	// Using sqrt(t) counteracts the spring's fast initial drop so the crossfade
	// unfolds evenly across the full flight duration and finishes cleanly right
	// before landing (q <= coverVideoFrom^2 ≈ 0.014), eliminating any hard cut.
	coverVideoFrom = 0.12
	coverVideoTo   = 0.92
)

const (
	partCover flightPart = iota
	partKicker
	partTitle
	partArtist
	partTag
	// partALAC and partFallback are shared trailing status pills (such as ALAC
	// integrity and codec fallback notices) that glide smoothly between the
	// queue hero and the album page when both show the same badge.
	partALAC
	partFallback
	// partHint and partMark are a search tile's quality hint and mark in
	// its cover's corners, which ride the flying cover and fade
	// (flySourceBadge): the page's own quality tag comes in apart.
	partHint
	partMark
	flightParts
)

// pairing is how a part of the page shows during a flight.
type pairing uint8

const (
	// unpaired: nothing under the page matches it, and it fades in.
	unpaired pairing = iota
	// flies from its match, which hides meanwhile.
	flies
	// morphs from its match, the same text in another size, place or lines,
	// which hides meanwhile: one copy of it changes from the one to the
	// other, in the lines of the side it left until near the other
	// (textSwap).
	morphs
	// crosses from its match, which says something else: it fades in as it
	// moves, once its match has faded out.
	crosses
	// swaps with its match, which says something else in its own style:
	// one copy moves from the match's place to its own, the match's words
	// fading out in it as its own fade in, which hides both meanwhile
	// (flightCopies).
	swaps
)

// flightLabel is where the page's label is laid out, what it says and its
// color, when it swaps with its match (flyLabel).
type flightLabel struct {
	box   ui.Rect
	text  string
	color style.Color
}

// flightTag is where the page's quality tag is laid out, what it says,
// whether it is gilt, and its color.
type flightTag struct {
	box  ui.Rect
	text string
	hi   bool
	fg   style.Color
}

// flightSourceReg tracks a retained source element mounted on a screen under
// the album page.
type flightSourceReg struct {
	el         ui.Element
	screen     Screen
	hasScreen  bool
	from       string
	part       flightPart
	text       string
	textFn     func() string
	size       float32
	maxLines   int
	color      style.Color
	colorFn    func() style.Color
	build      func() ui.Element
	span       ui.Span
	spanFn     func() ui.Span
	hasSpan    bool
	hi         bool
	hiFn       func() bool
	hide       bool
	tone       float32
	toneFn     func() float32
	dim        float32
	dimFn      func() float32
	shadow     float32
	shadowFn   func() float32
	border     style.Color
	hasVideoFn func() bool
	trunc      ui.Reader[bool]
	hidden     bool
}

type flightCardReg struct {
	el        ui.Element
	screen    Screen
	hasScreen bool
	from      string
	radius    float32
}

type flightBadgeReg struct {
	el        ui.Element
	screen    Screen
	hasScreen bool
	from      string
	part      flightPart
	build     func() ui.Element
	hidden    bool
}

type screenEl struct {
	el        ui.Element
	screen    Screen
	hasScreen bool
}

type destKind uint8

const (
	destLabel destKind = iota
	destTag
	destPill
	destText
)

type flightDestReg struct {
	el      ui.Element
	quality ui.Element
	part    flightPart
	text    string
	size    float32
	color   style.Color
	colorFn func() style.Color
	hi      bool
	tagFn   func() (ui.Element, string, bool)
	span    ui.Span
	room    float32
	roomFn  func() float32
	trunc   ui.Reader[bool]
	kind    destKind
}

func (d *flightDestReg) destColor() style.Color {
	if d.colorFn != nil {
		return ui.Untrack(d.colorFn)
	}
	return d.color
}

func (d *flightDestReg) destRoom() float32 {
	if d.roomFn != nil {
		return ui.Untrack(d.roomFn)
	}
	return d.room
}

// flight is the album page's way in and out.
type flight struct {
	// next names the element the next OpenAlbum or OpenJob opens from
	// (openingFrom); from is the one the page opened from, and under the
	// screen it came in over.
	next, from string
	under      Screen
	// q is how far the page is in, in this frame; moving is set while the
	// page comes in or goes out, and still while it fades in place, as the
	// desktop asks for less motion.
	q             float32
	moving, still bool
	// out is set while the page goes out with motion, which crosses the
	// screens (fade).
	out bool
	// instant is set by a change of screen that does not fly: q goes to
	// its end at once.
	instant bool
	// ready is set once the page's parts were matched with what is under
	// it (flyPage), which they are in the frame after the page is first
	// laid out: q waits for it, so that the frame the page first shows has
	// its parts where their matches are, and those hidden. matched is set
	// in a frame that matched them.
	ready, matched bool
	// fadeFrom, fadeTo and fadeAt are q's fade while the desktop asks for
	// less motion: from fadeFrom at fadeAt to fadeTo.
	fadeFrom, fadeTo float32
	fadeAt           time.Time
	// src are the parts of the element the page opened from, as this frame
	// builds them under the page, and srcWas as the frame before did;
	// paired is how each part of the page shows in this frame, and pairWas
	// how it showed in the frame before, which tells its match whether to
	// hide.
	src, srcWas     [flightParts]flightSrc
	paired, pairWas [flightParts]pairing
	// texts are the page's texts that morph, as this frame lays them out;
	// own tells whether each shows in the page's lines, rather than as a
	// copy in its match's.
	texts [flightParts]flightText
	own   [flightParts]bool
	// words are the texts that morph word by word, as their match and the
	// page break them into lines differently (wordMorph).
	words     [flightParts]*wordFlight
	titleWrap titleWrap
	// tag is the page's quality tag, as this frame lays it out, when it
	// morphs, pills are shared trailing badges (partALAC, partFallback) when
	// they fly, and label its label, when it swaps.
	tag   flightTag
	pills [flightParts]flightTag
	label flightLabel
	// closeDetail is set while Back waits for the page to leave before it
	// closes the page's download, which the page shows until it is gone.
	closeDetail bool
	// lostAt freezes the cover at the point a live queue update removed
	// its landing place. Fade the rest of the way instead of changing layers.
	lostAt float32
	// back is what the title bar's Back button says, kept as it goes out.
	back string
	// cover is the page's cover as this frame lays it out, when it flies
	// from its match: the badges of that match ride it (flightCopies).
	cover ui.Rect
	// edge is the top in the window of the list under the page, as this
	// frame builds it, when edgeOK: the lower panel's top flies from it.
	edge   float32
	edgeOK bool
	// viewEls are the retained scroll containers registered by scroll.go,
	// whose bounds populate views/viewsPrev each flight frame (flightClip).
	viewEls          []screenEl
	views, viewsPrev []ui.Rect
	// grow is set while the page shown opened from a cover it grows out of
	// (flight_grow.go); main is the main column's box in the window as the
	// frame before laid it out; ride is how far the surface carries the page
	// from its place in this frame, ridePrev in the frame before; growFrom
	// and growRadius the cover's box and corners it grows from, as last seen.
	grow bool
	main ui.Rect
	// wall are the queue's recent covers as this frame builds them under
	// a page flying from or to the hero: drawn again over the page's cover
	// (flightCopies), as at rest they are over the hero cover's shadow.
	wall           []flightWall
	ride, ridePrev ui.Point
	growFrom       ui.Rect
	growRadius     float32
	growRect       ui.Rect
	growRad        float32
	// card is the whole card the page opened from grows out of, rather than
	// its cover, as this frame builds it: the sidebar's (flySourceCard).
	card flightSrc
	// pick is the box of the cover clicked to open the page, for as long as
	// the page is in, which of several elements of one name is the
	// flight's source (sourceNearer).
	pick ui.Rect

	// Retained 1.0 animation state and element registries.
	anim           *ui.Animated
	loop           *ui.FrameLoop
	animGoal       float32
	animSpring     ui.Animation
	animStarted    bool
	closeWait      int
	coverEl        ui.Element
	pageEl         ui.Element
	surfEl         ui.Element
	artistCopy     ui.Element
	sources        []*flightSourceReg
	cards          []*flightCardReg
	badges         []*flightBadgeReg
	wallRegs       []*flightWallReg
	edges          []screenEl
	dests          []*flightDestReg
	mountScreen    Screen
	hasMountScreen bool
}

func (a *App) activeUnderScreen() Screen {
	if a.Screen == ScreenAlbum {
		return a.fly.under
	}
	return a.Screen
}

func (f *flight) onScreenLayer(hasScreen bool, sc, active Screen) bool {
	return !hasScreen || sc == active
}

func (a *App) inScreen(sc Screen, fn func()) {
	f := &a.fly
	prevScreen, prevHas := f.mountScreen, f.hasMountScreen
	f.mountScreen, f.hasMountScreen = sc, true
	defer func() {
		f.mountScreen, f.hasMountScreen = prevScreen, prevHas
	}()
	fn()
}

// flightWall is a recent cover of the queue: its job ID, its laid-out box in
// the window, and what builds it.
type flightWall struct {
	id    string
	box   ui.Rect
	build func()
}

type flightWallReg struct {
	id        string
	el        ui.Element
	screen    Screen
	hasScreen bool
	lift      *ui.Animated
	build     func()
}

func (a *App) registerWall(reg *flightWallReg) {
	a.ensureSignals()
	f := &a.fly
	reg.screen, reg.hasScreen = f.mountScreen, f.hasMountScreen
	f.wallRegs = append(f.wallRegs, reg)
	ui.OnCleanup(func() {
		for i, x := range f.wallRegs {
			if x == reg {
				f.wallRegs = append(f.wallRegs[:i], f.wallRegs[i+1:]...)
				break
			}
		}
	})
}

// openingFrom names the element the next OpenAlbum or OpenJob opens from,
// whose cover flies to the page's: "hero:" and the job's ID for the queue's
// hero, "wall:", "row:", "now:" (the sidebar's card), "hit:" and "song:"
// for the others.
func (a *App) openingFrom(from string) { a.fly.next = from }

type flightWatchKey struct {
	rev          uint64
	screen       Screen
	reduceMotion bool
	tuneOpen     bool
	phone        bool
}

// flightQ sets up the retained flight spring and frame loop on the window's
// root, moving q towards the page while the album screen is shown, else
// towards the screen under it.
func (a *App) flightQ(_ ui.Element) {
	a.ensureSignals()
	c := ui.Current()
	a.tune.load()
	f := &a.fly
	f.still = ui.Untrack(func() bool { return c.Preferences().ReduceMotion })

	initQ := f.q
	if a.Screen == ScreenAlbum && (!a.PageMotion || f.instant || a.isPhoneNow()) {
		initQ = 1
	} else if a.Screen != ScreenAlbum && !f.moving && f.q == 0 {
		initQ = 0
	}
	anim := ui.NewAnimated(initQ, flightSpring)
	loop := ui.OnFrame(func(fr ui.Frame) bool {
		return a.stepFlight(fr.Now)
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
		if f.loop == loop {
			f.loop = nil
		}
		if f.anim == anim {
			f.anim = nil
			f.animStarted = false
		}
	})

	ui.Watch(func() flightWatchKey {
		return flightWatchKey{
			rev:          a.sig.revTune.Get() ^ (a.sig.revJobStatus.Get() << 16) ^ (a.sig.revAlbum.Get() << 32),
			screen:       a.sig.screen.Get(),
			reduceMotion: c.Preferences().ReduceMotion,
			tuneOpen:     a.sig.tuneOpen.Get(),
			phone:        a.isPhone(),
		}
	}, func(_, _ flightWatchKey) {
		a.syncFlight(c.Now())
	})
}

// syncFlight reacts to navigation, tune, or preference changes, snapping or
// kicking off the flight frame loop as needed.
func (a *App) syncFlight(now time.Time) {
	c := a.uiCtx()
	f := &a.fly
	if f.anim == nil || f.loop == nil {
		return
	}
	a.tune.load()
	f.still = ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
	inPage := a.Screen == ScreenAlbum
	if inPage || f.still || f.instant || !a.PageMotion {
		f.lostAt = 0
	}

	// Capture the clicked source cover's box while the previous screen is still
	// mounted and laid out, and snapshot current scroll container bounds.
	activeUnder := a.activeUnderScreen()
	if len(f.viewsPrev) == 0 {
		f.snapshotViews(activeUnder)
	}
	if inPage && !f.moving && f.q == 0 && f.pick.W <= 0 && f.from != "" {
		var fallback ui.Rect
		for _, reg := range f.sources {
			if !f.onScreenLayer(reg.hasScreen, reg.screen, activeUnder) {
				continue
			}
			if reg.part == partCover && reg.from == f.from && reg.el.Valid() {
				if box := reg.el.Bounds(); box.W > 0 && box.H > 0 {
					if f.onScreen(box) {
						f.pick = box
						break
					}
					if fallback.W <= 0 {
						fallback = box
					}
				}
			}
		}
		if f.pick.W <= 0 && fallback.W > 0 {
			f.pick = fallback
		}
	}

	if !a.PageMotion || f.instant || a.isPhoneNow() {
		if a.snapFlight(inPage, false) {
			a.bumpFly()
		}
		return
	}

	needStart := false
	switch {
	case inPage && (!f.ready || f.q < 1 || f.moving):
		needStart = true
	case !inPage && (f.q > 0 || f.moving || f.closeDetail || f.ready || f.grow || f.pick.W > 0):
		needStart = true
	}
	if !needStart {
		return
	}

	// Start/update target immediately so the very next frame advances cleanly.
	f.ready = f.ready || f.matched || f.still
	target := float32(0)
	if inPage && f.ready {
		target = 1
	}
	f.out = target == 0 && !f.still

	switch {
	case f.still:
		if target != f.fadeTo {
			f.fadeFrom, f.fadeTo, f.fadeAt = f.q, target, now
		}
		f.anim.Jump(target)
		f.animStarted = false
	case target == 0 && f.q <= 0:
		f.anim.Jump(0)
		f.animStarted = false
	case f.awaitingQueueReturn():
		// stepFlight chooses the spring after the queue has remounted.
	case f.grow && f.ready:
		aim := target
		if target == 0 && f.q > 0 {
			aim = -growPast
		}
		f.startSpring(aim, a.tune.spring(target == 1))
	case f.ready:
		aim, spring := target, flightSpring
		if f.out && f.q > 0 {
			aim, spring = -flightPast, flightBack
		}
		f.startSpring(aim, a.tune.slowed(spring))
	}

	if f.animStarted && f.anim.Settled() {
		f.animStarted = false
	}
	wasMoving := f.moving
	f.moving = f.q != target || (f.q > 0 && f.q < 1) || (inPage && !f.ready) || (!f.still && f.animStarted)
	if f.moving {
		f.updateWall()
		if f.grow {
			f.growRect, f.growRad = f.growBox(f.main)
			f.ridePrev, f.ride = f.ride, ui.Point{X: f.growRect.X, Y: f.growRect.Y}
		}
		// Ensure f.loop runs after f.anim's internal frame loop.
		f.loop.Stop()
		f.loop.Start()
	} else {
		f.loop.Stop()
		a.settleFlightRest(wasMoving, false)
	}
	a.bumpFly()
}

// snapFlight immediately settles the flight when page motion is disabled,
// skipped (instant), or running in phone layout. Reports whether any flight
// state changed and requires waking flight-bound views.
func (a *App) snapFlight(inPage, syncDetail bool) bool {
	f := &a.fly
	target := float32(0)
	if inPage {
		target = 1
	}
	changed := f.instant || f.moving || f.grow || f.out || f.animStarted ||
		f.q != target || f.fadeFrom != target || f.fadeTo != target ||
		f.ready != inPage || f.matched || f.closeWait != 0 || f.lostAt != 0 ||
		f.growRect.W != 0 || f.growRect.H != 0 ||
		(target == 0 && (f.closeDetail || f.pick.W > 0 || len(f.wall) > 0))
	wasMoving := f.moving
	f.instant = false
	f.anim.Jump(target)
	f.q, f.fadeFrom, f.fadeTo = target, target, target
	f.moving = false
	f.ready = inPage
	f.matched = false
	f.grow = false
	f.growFrom, f.growRadius = ui.Rect{}, 0
	if a.settleFlightRest(wasMoving, syncDetail) {
		changed = true
	}
	if f.loop != nil {
		f.loop.Stop()
	}
	return changed
}

// settleFlightRest clears transient per-flight state once movement stops, and
// finishes closing Detail and releasing source/pairing state at q == 0.
func (a *App) settleFlightRest(wasMoving, syncDetail bool) bool {
	f := &a.fly
	if wasMoving {
		a.finishMotionCapture()
	}
	f.out = false
	f.animStarted = false
	f.closeWait = 0
	f.titleWrap = titleWrap{}
	unhid := f.clearSourceHiding()
	f.lostAt = 0
	// A text that morphs sets off in the lines of the side it leaves.
	for i := range f.own {
		f.own[i] = f.q == 1
	}
	f.ridePrev, f.ride = ui.Point{}, ui.Point{}
	f.growRect, f.growRad = ui.Rect{}, 0
	f.views, f.viewsPrev = f.views[:0], f.viewsPrev[:0]
	if f.q == 0 {
		f.ready, f.matched, f.pick = false, false, ui.Rect{}
		f.grow = false
		f.growFrom, f.growRadius = ui.Rect{}, 0
		f.paired, f.pairWas = [flightParts]pairing{}, [flightParts]pairing{}
		f.src, f.srcWas = [flightParts]flightSrc{}, [flightParts]flightSrc{}
		f.card, f.cover = flightSrc{}, ui.Rect{}
		f.wall = f.wall[:0]
		if f.closeDetail {
			f.closeDetail = false
			a.Store.CloseDetail()
			if syncDetail {
				a.Sync()
			}
		}
	}
	return unhid
}

// startSpring heads f.anim towards aim with spring when the goal or spring
// changed, preserving velocity across mid-flight reversals.
func (f *flight) startSpring(aim float32, spring ui.Animation) {
	if !f.animStarted || f.animGoal != aim || f.animSpring.Spring != spring.Spring || f.animSpring.Duration != spring.Duration {
		f.animGoal = aim
		f.animSpring = spring
		f.animStarted = true
		f.anim.Animate(aim, spring)
	}
}

// snapshotViews refreshes f.viewsPrev / f.views from the mounted scroll
// containers registered by scroll.go for the active underlying screen.
func (f *flight) snapshotViews(active Screen) {
	f.viewsPrev, f.views = f.views, f.viewsPrev[:0]
	for _, se := range f.viewEls {
		if !f.onScreenLayer(se.hasScreen, se.screen, active) {
			continue
		}
		if se.el.Valid() {
			if r := se.el.Bounds(); r.W > 0 && r.H > 0 {
				f.views = append(f.views, r)
			}
		}
	}
	if len(f.viewsPrev) == 0 && len(f.views) > 0 {
		f.viewsPrev = append(f.viewsPrev[:0], f.views...)
	}
}

// stepFlight advances one frame of the album page flight before layout and
// paint, updating sources, matches, q, and grow geometry, then waking all
// flight bindings via a.bumpFly().
func (a *App) stepFlight(now time.Time) bool {
	c := a.uiCtx()
	f := &a.fly
	if f.anim == nil {
		return false
	}
	a.tune.load()
	f.still = ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
	inPage := a.Screen == ScreenAlbum

	if !a.PageMotion || f.instant || a.isPhoneNow() {
		a.snapFlight(inPage, true)
		a.bumpFly()
		return false
	}

	activeUnder := a.activeUnderScreen()
	f.snapshotViews(activeUnder)

	if f.awaitingQueueReturn() && !a.prepareQueueReturn() {
		return true
	}

	// Refresh list top edge for the lower panel flight.
	f.edgeOK = false
	for _, se := range f.edges {
		if !f.onScreenLayer(se.hasScreen, se.screen, activeUnder) {
			continue
		}
		if se.el.Valid() {
			if r := se.el.Bounds(); r.H > 0 {
				f.edge, f.edgeOK = r.Y, true
			}
		}
	}

	// Phase 1 & 2: evaluate mounted sources and destinations to determine
	// f.matched and f.paired for this frame.
	a.evaluateFlightParts()

	f.ready = f.ready || f.matched || f.still || !a.PageMotion
	f.matched = false
	target := float32(0)
	if inPage && f.ready {
		target = 1
	}
	f.out = target == 0 && !f.still && a.PageMotion

	// Phase 3: advance q.
	needReorder := false
	waitingClose := false
	if inPage {
		f.closeWait = 0
	} else if !f.still && a.PageMotion && f.from != "" && f.q >= 1 && !f.animStarted && f.closeWait < 2 && !(f.src[partCover].Ok && f.src[partCover].Box.W > 0) {
		// Wait up to 2 frames for the newly remounted underlying screen to
		// lay out its source elements before launching the close spring, so
		// texts and covers morph from frame 0 instead of snapping mid-flight.
		f.closeWait++
		waitingClose = true
	}
	switch {
	case waitingClose:
		f.fadeFrom, f.fadeTo = f.q, f.q
	case f.still:
		q := f.fadeTo
		if k := float32(now.Sub(f.fadeAt)) / float32(flightFade); k < 1 {
			q = f.fadeFrom + (f.fadeTo-f.fadeFrom)*k
		}
		if target != f.fadeTo {
			f.fadeFrom, f.fadeTo, f.fadeAt = q, target, now
		}
		f.anim.Jump(target)
		f.animStarted = false
		f.q = q
	case f.grow:
		if f.ready {
			aim := target
			if target == 0 && f.q > 0 {
				// Aim slightly past 0 like flightBack so the closing spring
				// crosses 0 smoothly instead of stalling in an asymptotic tail
				// and snapping away the last several pixels of surface edge.
				aim = -growPast
			}
			wasStarted := f.animStarted
			f.startSpring(aim, a.tune.spring(target == 1))
			if !wasStarted && f.animStarted {
				needReorder = true
			}
			f.q = f.anim.Peek()
		}
		f.fadeFrom, f.fadeTo = target, target
		if target == 0 && f.q <= 0 {
			f.anim.Jump(0)
			f.animStarted = false
			f.q = 0
		}
	default:
		if f.ready {
			aim, spring := target, flightSpring
			if f.out && f.q > 0 {
				// f.q is still the frame before's: at rest at 0, q aims at
				// 0 and asks for no frames.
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
			// Going out, the cover has landed and the screens have crossed
			// (cross): the flight ends there, so the screen under takes the
			// pointer, and shows its tile's own shadow and marks, as the
			// cover lands.
			f.anim.Jump(0)
			f.animStarted = false
			f.q = 0
		}
	}

	if f.animStarted && f.anim.Settled() {
		f.animStarted = false
	}
	wasMoving := f.moving
	f.moving = waitingClose || f.q != target || (f.q > 0 && f.q < 1) || (inPage && !f.ready) || (!f.still && f.animStarted)
	if f.moving {
		// Re-run part visibility and text own-line transitions with the
		// updated q and ready state.
		a.updateTextOwnLines()
		f.updateSourceHiding()
		f.updateWall()
		if f.grow {
			f.growRect, f.growRad = f.growBox(f.main)
			f.ridePrev, f.ride = f.ride, ui.Point{X: f.growRect.X, Y: f.growRect.Y}
		}
	} else {
		a.settleFlightRest(wasMoving, true)
	}

	a.bumpFly()

	keepRunning := f.moving
	if keepRunning && needReorder && f.loop != nil {
		// Move f.loop after f.anim's newly started loop so f.anim steps first.
		f.loop.Stop()
		f.loop.Start()
	}
	return keepRunning
}

// evaluateFlightParts runs Phase 1 (sources) and Phase 2 (destinations) in
// deterministic order so paired/src/texts/words/tag/label/cover are always
// consistent before a.bumpFly() wakes bindings.
func (a *App) evaluateFlightParts() {
	f := &a.fly
	f.pairWas, f.paired = f.paired, [flightParts]pairing{}
	f.srcWas = f.src
	f.src, f.texts, f.words, f.tag, f.pills, f.label, f.cover = [flightParts]flightSrc{}, [flightParts]flightText{}, [flightParts]*wordFlight{}, flightTag{}, [flightParts]flightTag{}, flightLabel{}, ui.Rect{}
	f.card = flightSrc{}
	f.wall = f.wall[:0]

	// Phase 1: sources (only when motion is enabled and a source is named).
	activeUnder := a.activeUnderScreen()
	if !f.still && f.from != "" {
		for _, reg := range f.sources {
			a.evalSourceReg(reg)
		}
		for _, reg := range f.cards {
			if !f.onScreenLayer(reg.hasScreen, reg.screen, activeUnder) {
				continue
			}
			if reg.from == f.from && reg.el.Valid() {
				if box := reg.el.Bounds(); box.W > 0 && box.H > 0 {
					f.card = flightSrc{Box: box, Size: reg.radius, Ok: true}
				}
			}
		}
		for _, reg := range f.badges {
			a.evalBadgeReg(reg)
		}
	}

	f.holdLostQueueCover()

	// Phase 2: destinations (always run so f.matched becomes true even when
	// opening without a matching source element).
	if f.coverEl.Valid() {
		dst := f.coverEl.LayoutBounds()
		src := f.src[partCover]
		if dst.W > 0 {
			f.matched = true
		}
		if src.Ok && dst.W > 0 && src.Box.W > 0 && !f.still {
			f.paired[partCover] = flies
			if !f.growing() {
				f.cover = dst
			} else {
				ridePrev := f.laidRide()
				f.cover = ui.Rect{X: dst.X - ridePrev.X, Y: dst.Y - ridePrev.Y, W: dst.W, H: dst.H}
			}
		}
	}
	if f.pageEl.Valid() {
		if dst := f.pageEl.LayoutBounds(); dst.W > 0 {
			f.matched = true
		}
	}
	for _, d := range f.dests {
		a.evalDestReg(d)
	}
}

func (f *flight) clearSourceHiding() bool {
	cleared := false
	for _, reg := range f.sources {
		if reg.hidden {
			reg.hidden = false
			cleared = true
		}
	}
	for _, reg := range f.badges {
		if reg.hidden {
			reg.hidden = false
			cleared = true
		}
	}
	return cleared
}

// updateWall populates f.wall from registered recentWall covers once both
// f.moving and f.ready are finalized for this frame, preventing a 1-frame gap
// where latest.go hides the real covers before flightCopies has copies to paint.
func (f *flight) updateWall() {
	f.wall = f.wall[:0]
	if f.still || !f.moving || !f.ready || f.grow || !strings.HasPrefix(f.from, "hero:") {
		return
	}
	for _, reg := range f.wallRegs {
		if !f.onScreenLayer(reg.hasScreen, reg.screen, f.under) {
			continue
		}
		if !reg.el.Valid() || (reg.lift != nil && reg.lift.Peek() > 0.01) {
			continue
		}
		if box := reg.el.Bounds(); box.W > 0 && box.H > 0 {
			f.wall = append(f.wall, flightWall{id: reg.id, box: box, build: reg.build})
		}
	}
}

func (f *flight) hasWall(id string) bool {
	for i := range f.wall {
		if f.wall[i].id == id {
			return true
		}
	}
	return false
}

func (f *flight) updateSourceHiding() {
	for _, reg := range f.sources {
		if !f.onScreenLayer(reg.hasScreen, reg.screen, f.under) || !reg.hide || !f.moving || f.still || !f.ready || reg.from == "" || reg.from != f.from || !reg.el.Valid() {
			reg.hidden = false
			continue
		}
		p := f.paired[reg.part]
		if p == unpaired {
			p = f.pairWas[reg.part]
		}
		if p != flies && p != morphs && p != swaps {
			reg.hidden = false
			continue
		}
		box := reg.el.Bounds()
		cur := f.src[reg.part]
		reg.hidden = cur.Ok && centerDist(box, cur.Box) <= max(2, min(cur.Box.W, cur.Box.H)/2)
	}
	for _, reg := range f.badges {
		if !f.moving || f.still || !f.ready || reg.from == "" || reg.from != f.from || !reg.el.Valid() {
			reg.hidden = false
			continue
		}
		cur := f.src[reg.part]
		box := reg.el.Bounds()
		reg.hidden = cur.Ok && box.W > 0 && centerDist(box, cur.Box) <= max(2, min(cur.Box.W, cur.Box.H)/2)
	}
}

// cross is how far the screens have crossed to the page, 0 to 1: the
// page's lower panel comes in over the screen under it, which stays whole
// until the panel is half in and only then thins out (underShown). Two
// layers thinning out together over the light ground wash out to white,
// and a screen gone before the panel is there leaves it blank. Coming in
// it runs over inCross of q; going out over outCross above outLand, as the
// cover comes down to its place.
func (f *flight) cross() float32 {
	if f.out {
		return textmorph.Unit((f.q - outLand) / outCross)
	}
	return textmorph.Unit(f.q / inCross)
}

// underShown is how much the screen under the page shows (cross).
func (f *flight) underShown() float32 { return textmorph.Unit(2 * (1 - f.cross())) }

// underLayerOpacity is the live opacity of the screen mounted under ScreenAlbum
// during a non-grow flight, shared by screens.go and Queue's hero backdrop shadow.
func (f *flight) underLayerOpacity(wallpaper bool) float32 {
	if !f.moving || f.growing() {
		return 1
	}
	if wallpaper {
		// Over a shared wallpaper stage, detailGround is translucent rather
		// than opaque; clear the outgoing screen completely by cross=0.5 before
		// incoming track rows fade in across [0.5, 1] so two sharp lists never
		// overlap (U-03).
		return 1 - textmorph.Smoothstep(0, 0.5, f.cross())
	}
	return f.underShown()
}

// queueHeroCoverHidden reports whether Queue's own hero cover element is
// currently hidden because ScreenAlbum's flying cover has taken over its slot.
func (f *flight) queueHeroCoverHidden() bool {
	if !f.moving || f.still || !f.ready || !strings.HasPrefix(f.from, "hero:") {
		return false
	}
	for _, reg := range f.sources {
		if reg.part == partCover && reg.from == f.from && reg.hidden {
			return true
		}
	}
	return false
}

// partsFrom is the q from which the page's own parts show (flyFade).
func (f *flight) partsFrom() float32 {
	if f.out {
		return outParts
	}
	return inParts
}

// light is how far the light and the lower panel's ground have turned to
// the page's: q coming in, and going out all the way back by outLand, with
// the screens.
func (f *flight) light() float32 {
	if f.out {
		return textmorph.Unit((f.q - outLand) / (1 - outLand))
	}
	return f.q
}

// travel is how far what moves in a flight has gone, from 0 (where the
// screen under the page shows it) to 1 (where the page does): it sets off
// at crossover, once the page's lower panel is coming in over the screen
// under it, and sets off and comes to rest smoothly.
func (f *flight) travel() float32 {
	x := textmorph.Unit((f.q - crossover) / (1 - crossover))
	t := x * x * (3 - 2*x)
	// Snap the final sub-0.01% tail onto the exact endpoint so targets lying on
	// a half-pixel (.5) boundary do not straddle math.Round (e.g. 179.4997 ->
	// 179 vs 179.5 -> 180) and pop by 1px at handoff on 1x displays.
	if t >= 1-1e-4 {
		return 1
	}
	if t <= 1e-4 {
		return 0
	}
	return t
}

// tagExpand is the eased width and anchor-word progress for a morphing quality
// tag, opening room ahead of arriving pieces when widening and holding room
// open until departing pieces fade out when narrowing.
func (f *flight) tagExpand() float32 {
	return textmorph.TagMorphExpand(f.src[partTag].Box.W, f.tag.box.W, f.travel())
}

// pillPos returns the live window coordinates of a flying shared trailing pill
// (partALAC or partFallback), gliding linearly between its hero and page rects
// while clamping strictly clear of the morphing quality tag (and any preceding
// flying pill) so badges never touch or overlap mid-flight.
func (f *flight) pillPos(part flightPart) (float32, float32) {
	src, dst := f.src[part].Box, f.pills[part].box
	t := f.travel()
	x := textmorph.Lerp(src.X, dst.X, t)
	y := textmorph.Lerp(src.Y, dst.Y, t)
	if f.paired[partTag] == morphs && f.src[partTag].Ok && f.tag.box.W > 0 {
		tagRight := textmorph.Lerp(f.src[partTag].Box.X, f.tag.box.X, t) + textmorph.Lerp(f.src[partTag].Box.W, f.tag.box.W, f.tagExpand())
		minX := tagRight + 10
		if part == partFallback && f.paired[partALAC] == flies && f.src[partALAC].Ok && f.pills[partALAC].box.W > 0 {
			alacX, _ := f.pillPos(partALAC)
			alacW := textmorph.Lerp(f.src[partALAC].Box.W, f.pills[partALAC].box.W, t)
			minX = max(minX, alacX+alacW+10)
		}
		if x < minX {
			x = minX
		}
	}
	return x, y
}

// heroAnchorDelta returns the live (dx, dy) shift of the first actively flying
// pill (or morphing quality tag) in parts, so trailing hero pills (unpaired
// badges and the track-count capsule) stay aligned on the same row and spaced
// 10 DIPs clear of the preceding badge throughout the flight.
func (f *flight) heroAnchorDelta(parts ...flightPart) (float32, float32, bool) {
	t := f.travel()
	if t <= 0 {
		return 0, 0, false
	}
	for _, p := range parts {
		switch p {
		case partTag:
			if f.paired[partTag] != morphs || !f.src[partTag].Ok || f.src[partTag].Box.W <= 0 || f.tag.box.W <= 0 {
				continue
			}
			src, dst := f.src[partTag].Box, f.tag.box
			curRight := textmorph.Lerp(src.X, dst.X, t) + textmorph.Lerp(src.W, dst.W, f.tagExpand())
			return curRight - (src.X + src.W), textmorph.Lerp(src.Y, dst.Y, t) - src.Y, true
		case partALAC, partFallback:
			if f.paired[p] != flies || !f.src[p].Ok || f.src[p].Box.W <= 0 || f.pills[p].box.W <= 0 {
				continue
			}
			src, dst := f.src[p].Box, f.pills[p].box
			px, py := f.pillPos(p)
			curRight := px + textmorph.Lerp(src.W, dst.W, t)
			return curRight - (src.X + src.W), py - src.Y, true
		}
	}
	return 0, 0, false
}

// lead is how far the cover has gone, from 0 (where the screen under the
// page shows it) to 1 (where the page does): q itself, so that it sets off
// in the first frame, ahead of what travels, and lands as the flight ends;
// q's spring eases it in and out.
func (f *flight) lead() float32 {
	q := max(f.q, f.lostAt)
	// A growing page can travel a full screen height. The spring snaps
	// its last fraction to one, still a physical pixel for a low tile.
	// Let surface and cover land together before that final sample.
	if f.grow && q > .984 {
		return textmorph.Lerp(q, 1, textmorph.Smoothstep(.984, .999, q))
	}
	return q
}

// flyPage shows el, a part of the album page, as this frame of a flight
// has it: from where its match under the page shows, scaled from the
// match's size (a text's font size, a cover's side) to its own, which is
// size, and a cover's corners from the match's radius; or, with no match,
// fading in as it rises. A cover keeps its layout slot and applies the
// returned placement to its picture (widgets.Cover's Place).
func (a *App) flyPage(el ui.Element, part flightPart, text string, size float32) widgets.Placement {
	a.ensureSignals()
	f := &a.fly
	rest := widgets.Placement{Scale: 1, Radius: size}
	if part == partCover {
		_ = a.sig.fly.Get()
		f.coverEl = el
		if !f.moving {
			return rest
		}
		dst, src := el.LayoutBounds(), f.src[partCover]
		if dst.W > 0 {
			f.matched = true
		}
		if !src.Ok || dst.W <= 0 || src.Box.W <= 0 || f.still {
			f.paired[partCover] = unpaired
			if !f.growing() && !f.still {
				rest.Y = flightRise * (1 - f.travel())
			}
			return rest
		}
		f.paired[partCover] = flies
		if f.growing() {
			return f.growCover(src, dst, size)
		}
		t := f.lead()
		f.cover = dst
		sc := textmorph.Lerp(src.Box.W, dst.W, t) / dst.W
		return widgets.Placement{
			X:      textmorph.Lerp(src.Box.X, dst.X, t) - dst.X,
			Y:      textmorph.Lerp(src.Box.Y, dst.Y, t) - dst.Y,
			Scale:  sc,
			Radius: textmorph.Lerp(src.Size, size, t),
			Effect: f.clipCover(src.Box, t, sc),
		}
	}

	// Non-cover fallback: bind reactive pose, opacity, and blur.
	el.Style(
		ui.LiveOpacity(func() float32 {
			_ = a.sig.fly.Get()
			if !f.moving {
				return 1
			}
			switch f.paired[part] {
			case unpaired:
				if f.growing() {
					return a.lateShown()
				}
				from := f.partsFrom()
				return textmorph.Unit((f.q - from) / (1 - from))
			case crosses:
				return textmorph.Unit((f.q - f.partsFrom()) / 0.45)
			default:
				return 1
			}
		}),
		ui.LivePose(func() style.Transform {
			_ = a.sig.fly.Get()
			if !f.moving || f.still {
				return style.Transform{}
			}
			switch f.paired[part] {
			case unpaired:
				if !f.growing() {
					return style.Transform{Y: flightRise * (1 - f.travel())}
				}
				return style.Transform{}
			case flies, crosses:
				src := f.src[part]
				dst := el.LayoutBounds()
				if !src.Ok || dst.W <= 0 {
					return style.Transform{}
				}
				t := f.travel()
				sc := float32(1)
				if (part == partTitle || part == partArtist) && size > 0 {
					sc = textmorph.Lerp(src.Size/size, 1, t)
				}
				return style.Transform{
					X:       textmorph.Lerp(src.Box.X, dst.X, t) - dst.X,
					Y:       textmorph.Lerp(src.Box.Y, dst.Y, t) - dst.Y,
					Scale:   sc,
					OriginX: style.Frac(0),
					OriginY: style.Frac(0),
				}
			default:
				return style.Transform{}
			}
		}),
	)
	if runtime.GOOS != "js" {
		el.Blur(func() float64 {
			_ = a.sig.fly.Get()
			if !f.moving || f.still || f.grow {
				return 0
			}
			var op float32 = 1
			switch f.paired[part] {
			case unpaired:
				from := f.partsFrom()
				op = textmorph.Unit((f.q - from) / (1 - from))
			case crosses:
				op = textmorph.Unit((f.q - f.partsFrom()) / 0.45)
			}
			return flightBlurRadius(op)
		})
	}
	return rest
}

// flyCoverSlot registers el as the album page's cover slot and binds its
// unpaired fade and blur (for Reduce Motion and opens without a matching source
// cover). Paired covers stay at opacity 1 and fly via placeCover.
func (a *App) flyCoverSlot(el ui.Element) {
	a.ensureSignals()
	f := &a.fly
	f.coverEl = el
	elSize := el.Size()
	ui.Watch(elSize.Get, func(_, _ ui.Size) {
		bumpSignal(a.sig.revHeroShadow)
	})
	ui.OnCleanup(func() {
		if f.coverEl == el {
			f.coverEl = ui.Element{}
			bumpSignal(a.sig.revHeroShadow)
		}
	})
	el.Style(ui.LiveOpacity(func() float32 {
		_ = a.sig.fly.Get()
		if f.lostAt > 0 && !f.grow {
			return textmorph.Unit(f.q / f.lostAt)
		}
		if !f.moving || f.paired[partCover] == flies {
			return 1
		}
		if f.growing() {
			return a.lateShown()
		}
		from := f.partsFrom()
		return textmorph.Unit((f.q - from) / (1 - from))
	}))
	if runtime.GOOS != "js" {
		el.Blur(func() float64 {
			_ = a.sig.fly.Get()
			if !f.moving || f.paired[partCover] == flies || f.growing() || f.still || f.grow {
				return 0
			}
			from := f.partsFrom()
			return flightBlurRadius(textmorph.Unit((f.q - from) / (1 - from)))
		})
	}
}

// flyStandalonePage registers a full-bleed detail surface (such as the
// standalone music-video detail view, which has no square album cover slot)
// so the page flight marks itself ready on layout and crossfades smoothly
// over the underlying screen when opening and closing.
func (a *App) flyStandalonePage(el ui.Element) {
	a.ensureSignals()
	f := &a.fly
	f.pageEl = el
	ui.OnCleanup(func() {
		if f.pageEl == el {
			f.pageEl = ui.Element{}
		}
	})
	el.Style(ui.LiveOpacity(func() float32 {
		_ = a.sig.fly.Get()
		if !f.moving {
			return 1
		}
		if f.still {
			return f.q
		}
		if f.growing() {
			return a.lateShown()
		}
		if f.out {
			return textmorph.Smoothstep(0.35, 0.95, f.q)
		}
		return textmorph.Smoothstep(0.22, 0.85, f.q)
	}))
}

// flyCover is the album page's cover's tone, dim, shadow, hairline border,
// motion-cover fade-out and jump flag in this frame (widgets.Cover's Color,
// Dim, Shadow, Border, VideoFadeOut and Jump): its own, but on the way to or
// from the cover it flies from, as far between the two as it has come, a
// search tile's shadow staying with its screen (hitTile). When the source
// cover is static (hasVideo == false), VideoFadeOut crossfades the playing
// motion cover to or from the static still underneath before handoff.
func (a *App) flyCover() (tone, dim, shadow float32, border style.Color, videoFade float32, jump bool) {
	f := &a.fly
	src := f.src[partCover]
	if !f.moving || f.still || !src.Ok {
		return 1, 0, 1, style.Color{}, 0, false
	}
	t := textmorph.Unit(f.lead())
	if src.Border.A > 0 && t < 1 {
		border = src.Border.Alpha(1 - t)
	}
	if !src.HasVideo && f.lostAt == 0 {
		videoFade = 1 - textmorph.Smoothstep(coverVideoFrom, coverVideoTo, float32(math.Sqrt(float64(t))))
	}
	shadow = textmorph.Lerp(src.Shadow, 1, t)
	if f.under == ScreenQueue {
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
		if active, over := f.queueToolbarShadowHandoff(a.hasWallpaper(a.uiCtx())); active {
			shadow *= over
		}
	}
	return textmorph.Lerp(src.Tone, 1, t), textmorph.Lerp(src.Dim, 0, t), shadow, border, videoFade, true
}
