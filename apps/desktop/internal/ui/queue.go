package ui

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/format"
)

// monoFn is mono for reactive text closures.
func monoFn(fn func() string, size float32) ui.Element {
	return ui.Text(fn).Style(uikit.MonoStyle(size))
}

// metaTextFn is metaText for reactive text closures.
func metaTextFn(fn func() string, size float32) ui.Element {
	if isCJK() {
		return ui.Text(fn).Style(uikit.MetaCJKStyle(size))
	}
	return monoFn(fn, size)
}

// displayFn is display for reactive text closures.
func displayFn(fn func() string, size float32) ui.Element {
	if isCJK() {
		return ui.Text(fn).Style(style.FontSize(size), style.FontWeight(700), style.LineHeight(1.12))
	}
	return ui.Text(fn).Style(style.FontSize(size), style.FontWeight(800), style.LetterSpacing(-0.02*size), style.LineHeight(1.05))
}

const nowHandoffGrace = 150 * time.Millisecond

// effectiveNowJob returns the currently running job, or briefly holds the
// just-finished running job while a queued job is waiting to be claimed by a
// backend worker so hero, backdrop, recentWall and sidebar nowSlot transition
// directly to the next download without a 1-frame latestHero flash.
func (a *App) effectiveNowJob() *store.Job {
	if j := a.Store.Now(); j != nil {
		return j
	}
	if a.PageMotion && a.nowHandoff != nil && len(a.Store.Queued()) > 0 {
		if c := a.uiCtx(); c != nil && c.Now().Before(a.nowHandoffUntil) {
			return a.nowHandoff
		}
	}
	return nil
}

// bindNowHandoff keeps nowHandoff alive for up to nowHandoffGrace when the
// running job finishes while queued jobs wait to be picked up.
func (a *App) bindNowHandoff(c *ui.Context) {
	var lastNow *store.Job
	var cancel func()
	clearHandoff := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if a.nowHandoff != nil {
			a.nowHandoff = nil
			a.nowHandoffUntil = time.Time{}
			bumpSignal(a.sig.revNowHandoff)
		}
	}
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		a.nowHandoff = nil
		a.nowHandoffUntil = time.Time{}
	})
	type nowState struct {
		nowID   string
		queuedN int
	}
	readState := func() nowState {
		_ = a.sig.revJobStatus.Get()
		id := ""
		if j := a.Store.Now(); j != nil {
			id = j.ID
		}
		return nowState{nowID: id, queuedN: len(a.Store.Queued())}
	}
	if j := a.Store.Now(); j != nil {
		lastNow = j
	}
	ui.Watch(readState, func(st, _ nowState) {
		if st.nowID != "" {
			lastNow = a.Store.Now()
			clearHandoff()
			return
		}
		if st.queuedN == 0 || lastNow == nil || !a.PageMotion || c.Preferences().ReduceMotion {
			lastNow = nil
			clearHandoff()
			return
		}
		if a.nowHandoff == nil {
			a.nowHandoff = lastNow
			dur := a.tune.scaleDuration(nowHandoffGrace)
			a.nowHandoffUntil = c.Now().Add(dur)
			bumpSignal(a.sig.revNowHandoff)
			if cancel != nil {
				cancel()
			}
			cancel = c.After(dur, func() {
				cancel = nil
				if a.Store.Now() == nil && a.nowHandoff != nil {
					a.nowHandoff = nil
					a.nowHandoffUntil = time.Time{}
					bumpSignal(a.sig.revNowHandoff)
				}
			})
		}
	})
}

// heroJob is the job whose palette lights the queue: the one downloading
// now, else the one that finished last. The album page asks for it too,
// while it flies in over the queue, for the light it turns from.
func (a *App) heroJob() *store.Job {
	if j := a.effectiveNowJob(); j != nil {
		return j
	}
	if f := a.Store.Finished(); len(f) > 0 {
		return f[0]
	}
	return nil
}

// backdrop lights the top of the main column with the palette of what the
// screen shows: the album page's, home's link or first result, the queue
// hero's. A screen without one eases the light out. While the album page
// comes in or goes out, the light turns with it, from the screen under it
// to the page's, over the whole column at once.
func (a *App) backdrop() {
	c := ui.Current()
	a.mainBackdropShadow.PairFn = func(host ui.Rect) [2]widgets.BackdropShadow {
		return a.heroCoverBackdropShadows(host, false)
	}
	lit := widgets.ShowBackdrop(func() widgets.Backdrop {
		sc := a.sig.screen.Get()
		flyRev := a.sig.fly.Get()
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
		heroRev := a.sig.revHeroShadow.Get()
		_ = a.sig.mainSize.Get()
		switch sc {
		case ScreenHome:
			_ = a.sig.revOmni.Get()
			_ = a.sig.revSearch.Get()
			_ = a.sig.revArtist.Get()
		case ScreenRecognize:
			_ = a.sig.revRecognize.Get()
		case ScreenQueue:
			_ = a.sig.revJobStatus.Get()
			_ = a.sig.revNowHandoff.Get()
		case ScreenAlbum:
			_ = a.sig.revJobStatus.Get()
			_ = a.sig.revNowHandoff.Get()
			_ = a.sig.revAlbum.Get()
		}
		rk := a.rawTokens(c)
		// A click can land before the first GPU frame. Show the content
		// at once and let ShowBackdrop ease the light in just as it does
		// when the album palette arrives late. The feather below only
		// has work to do once there is light over the ground.
		if c.PreparingGPU() {
			return paletteBackdrop(rk, Palette{}, sc == ScreenHome)
		}
		b := a.screenBackdrop(rk, sc)
		if f := &a.fly; f.moving {
			under := a.Screen
			if under == ScreenAlbum {
				under = f.under
			}
			from := a.screenBackdrop(rk, under)
			b = paletteBackdrop(rk, a.screenPalette(ScreenAlbum), false)
			b.From, b.Mix = &from, f.light()
			if f.grow {
				if rk.HasWallpaper {
					// Over a wallpaper, growSurface becomes transparent and brings
					// its own ShowBackdrop, so fade main's under-backdrop out cleanly
					// instead of double-painting it behind the album page.
					plain := paletteBackdrop(rk, Palette{}, false)
					b = plain
					b.From, b.Mix = &from, textmorph.Smoothstep(0.08, 0.65, textmorph.Unit(f.q))
				} else {
					// The page brings its own light (growSurface); the screen under
					// it keeps its own, as a mix, so that the light it keeps at rest
					// starts again where the flight ends rather than easing there.
					b, b.From, b.Mix = from, &from, 0
				}
			}
		} else if a.fly.grow && sc == ScreenAlbum && rk.HasWallpaper {
			// growSurface owns the settled Album backdrop over wallpaper.
			b = paletteBackdrop(rk, Palette{}, false)
		}
		if a.hasHeroCoverShadow(sc, false) {
			b.Shadow = &a.mainBackdropShadow
			b.ShadowRev = heroRev
			if a.fly.moving {
				b.ShadowRev = heroRev*1315423911 ^ flyRev + 1
			}
			if b.ShadowRev == 0 {
				b.ShadowRev = 1
			}
		}
		b.Flat = a.FlatBackdrop
		return b
	})
	a.backdropLit = lit
	ui.OnCleanup(func() {
		if a.backdropLit == lit {
			a.backdropLit = nil
		}
	})
}

func (a *App) hasHeroCoverShadow(sc Screen, forGrow bool) bool {
	if forGrow {
		return a.fly.coverEl.Valid()
	}
	f := &a.fly
	if f.grow && (sc == ScreenAlbum || f.moving) {
		// growSurface owns Album's shadow; keep Queue's shadow underneath only
		// while flying over Queue.
		return f.moving && f.under == ScreenQueue && a.queueHeroCoverEl.Valid()
	}
	if f.moving {
		return f.coverEl.Valid() || (f.under == ScreenQueue && a.queueHeroCoverEl.Valid())
	}
	switch sc {
	case ScreenQueue:
		return a.queueHeroCoverEl.Valid()
	case ScreenAlbum:
		return f.coverEl.Valid()
	default:
		return false
	}
}

func makeHeroBackdropShadow(host, box ui.Rect, rad, elev, opacity float32) widgets.BackdropShadow {
	if box.W <= 0 || box.H <= 0 || elev <= 0.001 || opacity <= 0.001 {
		return widgets.BackdropShadow{}
	}
	box.X -= host.X
	box.Y -= host.Y
	return widgets.BackdropShadow{
		Rect:    box,
		Radius:  rad,
		OffsetY: elev * box.W / 8,
		Blur:    elev * box.W / 3,
		Color:   style.RGBA(0, 0, 0, 0.45*elev*opacity),
	}
}

func (a *App) heroCoverBackdropShadows(host ui.Rect, forGrow bool) [2]widgets.BackdropShadow {
	f := &a.fly

	fromAlbumCover := func() widgets.BackdropShadow {
		if !f.coverEl.Valid() {
			return widgets.BackdropShadow{}
		}
		if f.moving && !f.ready {
			return widgets.BackdropShadow{}
		}
		sb := f.coverEl.Bounds()
		if sb.W <= 0 || sb.H <= 0 {
			return widgets.BackdropShadow{}
		}
		if !f.moving {
			return makeHeroBackdropShadow(host, sb, radiusCover, 1, 1)
		}
		if !f.still && f.paired[partCover] == flies {
			p := a.placeCover(f.coverEl)
			if p.Scale <= 0 {
				return widgets.BackdropShadow{}
			}
			box := ui.Rect{X: sb.X + p.X, Y: sb.Y + p.Y, W: sb.W * p.Scale, H: sb.H * p.Scale}
			elev := float32(1)
			if f.src[partCover].Ok {
				elev = textmorph.Lerp(f.src[partCover].Shadow, 1, textmorph.Unit(f.lead()))
			}
			op := float32(1)
			if f.lostAt > 0 && !f.grow {
				op = textmorph.Unit(f.q / f.lostAt)
			}
			return makeHeroBackdropShadow(host, box, p.Radius, elev, op)
		}
		// Unpaired cover (or Reduce Motion crossfade): fade shadow alpha in
		// place at full resting elevation so it stays locked to the cover.
		var op float32
		if f.lostAt > 0 && !f.grow {
			op = textmorph.Unit(f.q / f.lostAt)
		} else if f.growing() {
			op = a.lateShown()
		} else {
			from := f.partsFrom()
			op = textmorph.Unit((f.q - from) / (1 - from))
		}
		return makeHeroBackdropShadow(host, sb, radiusCover, 1, op)
	}

	fromQueueCover := func(opacity float32) widgets.BackdropShadow {
		if opacity <= 0.001 || !a.queueHeroCoverEl.Valid() {
			return widgets.BackdropShadow{}
		}
		qb := a.queueHeroCoverEl.Bounds()
		if qb.W <= 0 || qb.H <= 0 {
			return widgets.BackdropShadow{}
		}
		return makeHeroBackdropShadow(host, qb, radiusCover, 1, opacity)
	}

	var out [2]widgets.BackdropShadow
	if forGrow {
		out[0] = fromAlbumCover()
		return out
	}
	if f.grow && (a.Screen == ScreenAlbum || f.moving) {
		if f.moving && f.under == ScreenQueue {
			out[0] = fromQueueCover(1)
		}
		return out
	}
	if f.moving {
		if f.under == ScreenQueue && !f.queueHeroCoverHidden() {
			wallpaper := a.hasWallpaperNow()
			out[0] = fromQueueCover(f.underLayerOpacity(wallpaper))
		}
		out[1] = fromAlbumCover()
		return out
	}
	if a.Screen == ScreenAlbum {
		out[0] = fromAlbumCover()
	} else if a.Screen == ScreenQueue {
		out[0] = fromQueueCover(1)
	}
	return out
}

// screenBackdrop is the light of what s shows. The queue's reaches past
// the discs' blur, as home's does: its bar lets the light fade into the
// list's ground (GroundFeather), which a band ending at the album page's
// height would cut across.
func (a *App) screenBackdrop(k *Tokens, s Screen) widgets.Backdrop {
	b := paletteBackdrop(k, a.screenPalette(s), s == ScreenHome)
	if s == ScreenQueue || s == ScreenRecognize || (s == ScreenAlbum && a.isPhone()) {
		b.Height = backdropReach
	}
	return b
}

// screenPalette is the palette of what s shows, if any.
func (a *App) screenPalette(s Screen) Palette {
	switch s {
	case ScreenAlbum:
		if a.isStandaloneVideoPage() {
			return Palette{}
		}
		return a.pagePalette()
	case ScreenHome:
		return a.homePalette()
	case ScreenRecognize:
		r := &a.Store.Recognize
		if r.Result != nil && r.Result.Matched && r.Result.Song != nil && r.Err == "" {
			return uikit.HitPalette(*r.Result.Song)
		}
	case ScreenQueue:
		if j := a.heroJob(); j != nil {
			// A compact queue hero shows the still cover.
			return jobPalette(j, !a.heroCompact() && a.motionShown(j.MotionArtworkURL))
		}
	}
	return Palette{}
}

// backdropReach is the height past which the discs' blur has faded out.
const backdropReach = 560

// paletteBackdrop lights the top of the main column with pal, or eases the
// light out without one. Home's band reaches past the discs' blur, so the
// light fades out above the results instead of ending in a line; the
// album page's ends under its opaque list.
func paletteBackdrop(k *Tokens, pal Palette, home bool) widgets.Backdrop {
	strength, height := float32(0.55), float32(backdropReach)
	switch {
	case home && k.Dark:
		strength, height = 0.45, backdropReach
	case home:
		strength, height = 0.22, backdropReach
	case !k.Dark:
		strength = 0.26
	}
	ground := k.Ground
	if k.HasWallpaper {
		ground = k.Ground.Alpha(0)
		// On wallpaper themes the lower panel is translucent, so extend Album's
		// backdrop band to backdropReach so the 248-DIP cover shadow never clips.
		height = backdropReach
	}
	b := widgets.Backdrop{Ground: ground, Strength: strength, Height: height}
	if k.BackdropMode == "off" {
		return b
	}
	if k.HasWallpaper {
		// Keep album ambient glow airy over wallpapers so Queue and Album
		// never bury the user's background image under an opaque wash.
		if k.BackdropMode == "subtle" {
			strength *= 0.22
		} else {
			strength *= 0.35
		}
		b.Strength = strength
	} else if k.BackdropMode == "subtle" {
		strength *= 0.45
		b.Strength = strength
	}
	if pal.OK {
		if k.Dark {
			deepBase := style.Hex("#05081f")
			if k.NonDefaultCanvas {
				deepBase = k.Ink
			}
			b.Light, b.Deep = backdropColors(k.Ground, pal.Bg, strength, deepBase, 0.65, min(strength*1.45, 1), true, true)
		} else {
			// Light themes blend the secondary top-right disc toward the bright
			// canvas instead of deep navy #05081f so bright pages never get a
			// muddy grey-brown cloud behind top-right controls.
			lightBase := k.Ground.Mix(k.Ink, 0.20)
			b.Light, b.Deep = backdropColors(k.Ground, pal.Bg, strength, lightBase, 0.72, min(strength*0.85, 0.35), false, true)
		}
	}
	return b
}

// heroColors are the text colors over a hero lit by pal.
type heroColors struct {
	title, meta, label, accent style.Color
	// ink is the album's deep color, for text on a title-colored button.
	ink style.Color
}

// heroColorsLive holds smoothly animated hero text colors created once per
// mounted hero or album head component.
type heroColorsLive struct {
	title, meta, label, accent, ink *ui.AnimatedColor
}

func (a *App) newHeroColorsLive(c *ui.Context, read func() heroColors) heroColorsLive {
	type keyedHeroColors struct {
		dark     bool
		themeRev uint64
		draftRev uint64
		hc       heroColors
	}
	initHC := ui.Untrack(read)
	live := heroColorsLive{
		title:  ui.NewAnimatedColor(initHC.title, ui.Smooth),
		meta:   ui.NewAnimatedColor(initHC.meta, ui.Smooth),
		label:  ui.NewAnimatedColor(initHC.label, ui.Smooth),
		accent: ui.NewAnimatedColor(initHC.accent, ui.Smooth),
		ink:    ui.NewAnimatedColor(initHC.ink, ui.Smooth),
	}
	ui.Watch(func() keyedHeroColors {
		return keyedHeroColors{
			dark:     a.isDark(c),
			themeRev: a.sig.revThemes.Get(),
			draftRev: a.sig.revThemeDraft.Get(),
			hc:       read(),
		}
	}, func(next, prev keyedHeroColors) {
		if next.dark != prev.dark || next.themeRev != prev.themeRev || next.draftRev != prev.draftRev {
			// Theme appearance flipped: snap hero text in 1 frame alongside
			// style.LightDark backgrounds so text never flashes dark-on-dark or
			// light-on-light during a 240ms crossfade.
			live.title.Jump(next.hc.title)
			live.meta.Jump(next.hc.meta)
			live.label.Jump(next.hc.label)
			live.accent.Jump(next.hc.accent)
			live.ink.Jump(next.hc.ink)
			return
		}
		live.title.Set(next.hc.title)
		live.meta.Set(next.hc.meta)
		live.label.Set(next.hc.label)
		live.accent.Set(next.hc.accent)
		live.ink.Set(next.hc.ink)
	})
	return live
}

func heroColorsFor(pal Palette, k *Tokens) heroColors {
	// Keep the no-palette kicker label on the same neutral text ramp as
	// ReadableOn(pal.Text3, ...) fallback instead of k.Accent so opening an
	// album without preloaded artwork colors (e.g. from Apple Library) never
	// flashes theme accent blue before SearchReady delivers the cover palette.
	h := heroColors{title: k.Fg, meta: k.Muted, label: k.Fg, accent: AccentFor(pal, k), ink: k.Ink}
	if !pal.OK {
		return h
	}
	b := paletteBackdrop(k, pal, false)
	da := min(b.Strength*1.45, 1)
	baseGround := k.Ground
	lightBg := baseGround.Mix(b.Light, b.Strength)
	deepBg := baseGround.Mix(b.Deep, da)
	bothBg := lightBg.Mix(b.Deep, da)
	samples := [4]style.Color{baseGround, lightBg, deepBg, bothBg}
	h.title = ReadableOn(pal.Text1, k, samples[:]...)
	// Stat labels and units render hc.meta at 0.8 alpha over the backdrop.
	h.meta = readableWithAlpha(pal.Text2, 0.8, k, samples[:]...)
	h.label = ReadableOn(pal.Text3, k, samples[:]...)
	inkOK := func(ink style.Color) bool {
		if Contrast(ink, h.title) < 4.5 {
			return false
		}
		// artButton drops to 0.92 opacity on hover, blending with the backdrop.
		for _, bg := range samples {
			if Contrast(bg.Mix(ink, 0.92), bg.Mix(h.title, 0.92)) < 4.5 {
				return false
			}
		}
		return true
	}
	if deep := pal.Bg.Mix(style.Hex("#05081f"), 0.6); inkOK(deep) {
		h.ink = deep
	} else if !inkOK(h.ink) {
		h.ink = ReadableOn(h.ink, k, h.title)
	}
	return h
}

// jobQuality labels what a job's tracks are downloaded as, from the first
// track that has picked a codec.
func jobQuality(j *store.Job) string {
	for _, it := range j.Items {
		if specKnown(it) {
			return format.Quality(it.Codec, it.BitDepth, it.SampleRate, it.Bitrate)
		}
	}
	return ""
}

// isHiRes gives a quality the gold tag: the design gilds every 24-bit lossless,
// 24/48 included.
func isHiRes(q string) bool {
	return strings.HasPrefix(q, "ALAC 24/") || strings.HasPrefix(q, "FLAC 24/")
}

// Share both the full label and the queue's gold treatment with Now Playing.
func qualitySpec(codec string, depth, rate, bitrate int) (string, bool) {
	return format.LongQuality(codec, depth, rate, bitrate), isHiRes(format.Quality(codec, depth, rate, bitrate))
}

// The window heights, in DIPs, below which the queue's top gives up room
// so the list under it keeps three rows of jobs (65 DIPs each): under
// heroShort the full hero, whose list starts 476 DIPs down, takes its
// compact form, as in a narrow window; under wallShort the recent covers,
// with which the compact hero's list starts 417 down, go too.
const (
	heroShort = 476 + 3*65
	wallShort = 417 + 3*65
)

// heroCompact reports whether the queue's hero takes its compact form: in
// a narrow window or a short one.
func (a *App) heroCompact() bool {
	c := a.uiCtx()
	compact := a.isCompact()
	short := c.Size().Get().Height < heroShort
	return compact || short
}

// queueSnap holds the current state of a queue filter tab.
type queueSnap struct {
	tab     store.Tab
	state   string
	rows    []store.QueueRow
	more    bool
	adds    []domain.PendingAdd
	running []*store.Job
	queued  []*store.Job
	err     string
	latest  bool
}

type queueRowEnter struct {
	at       time.Time
	collapse bool
}

type queueDepartBand struct {
	top, height float32
}

type queueDepartGhost struct {
	gen     uint64
	listGen int
	snap    *ui.Bitmap
	winW    float32
	winH    float32
	areaX   float32
	areaY   float32
	bands   []queueDepartBand
}

type queueGlideState struct {
	gen          uint64
	active       bool
	hasDeparting bool
	sharedMoved  bool
	firstShared  int
	lastShared   int
	fromTab      store.Tab
	toTab        store.Tab
	startedAt    time.Time
	cancel       func()
}

const queueGlideWindow = 460 * time.Millisecond

// queueForm holds the Queue screen's per-tab scroll states, stage-switch /
// overview-glide transition state, and transient hints for state swaps and
// freshly-completed rows.
type queueForm struct {
	lists         map[store.Tab]*ui.ScrollState
	savedScroll   map[store.Tab]float32
	lastState     string
	lastStageTab  store.Tab
	stageGen      int
	stageSlideDir int
	stageFadeIn   bool
	fadeInAt      time.Time
	glide         queueGlideState
	ghost         *queueDepartGhost
	ghostSig      *ui.Signal[uint64]
	ghostCancel   func()
	listGen       int
	listArea      ui.Element
	listEl        *ui.ListElement[queueListItem, string]
	listScroll    *ui.ScrollState
	rowEls        map[string]ui.Element
	rowItems      []queueListItem
	laidItems     []queueListItem
	prevActive    map[string]bool
	justFinished  map[string]queueRowEnter
}

func (a *App) queueListState(tab store.Tab) *ui.ScrollState {
	if a.qf.lists == nil {
		a.qf.lists = map[store.Tab]*ui.ScrollState{}
	}
	st := a.qf.lists[tab]
	if st == nil {
		st = a.scrollState(queueScrollKey(tab))
		a.qf.lists[tab] = st
	}
	return st
}

func queueScrollKey(tab store.Tab) string { return fmt.Sprintf("queue-%d", tab) }

func queueTabDebugName(tab store.Tab) string {
	switch tab {
	case store.TabAll:
		return locales.QueueTabAll()
	case store.TabActive:
		return locales.QueueTabActive("")
	case store.TabDone:
		return locales.QueueTabDone("")
	case store.TabFailed:
		return locales.QueueTabFailed("")
	default:
		return fmt.Sprintf("Tab %d", tab)
	}
}

func isQueueOverviewSwitch(prev, next store.Tab) bool {
	return prev != next && (prev == store.TabAll || next == store.TabAll)
}

func isQueueSubtabSwitch(prev, next store.Tab) bool {
	return prev != next && prev != store.TabAll && next != store.TabAll
}

func mergeDepartBands(bands []queueDepartBand) []queueDepartBand {
	if len(bands) <= 1 {
		return bands
	}
	slices.SortFunc(bands, func(a, b queueDepartBand) int {
		switch {
		case a.top < b.top:
			return -1
		case a.top > b.top:
			return 1
		default:
			return 0
		}
	})
	out := bands[:1]
	for _, b := range bands[1:] {
		last := &out[len(out)-1]
		lastEnd := last.top + last.height
		if b.top <= lastEnd+1 {
			if end := b.top + b.height; end > lastEnd {
				last.height = end - last.top
			}
		} else {
			out = append(out, b)
		}
	}
	return out
}

func (a *App) clearQueueDepartGhost() {
	qf := &a.qf
	if qf.ghostCancel != nil {
		qf.ghostCancel()
		qf.ghostCancel = nil
	}
	qf.ghost = nil
	if qf.ghostSig != nil && qf.ghostSig.Peek() != 0 {
		qf.ghostSig.Set(0)
	}
}

func (a *App) stopQueueGlide() {
	qf := &a.qf
	if qf.glide.cancel != nil {
		qf.glide.cancel()
		qf.glide.cancel = nil
	}
	qf.glide.gen++
	qf.glide.active = false
	qf.glide.hasDeparting = false
	qf.glide.sharedMoved = false
	qf.glide.firstShared = -1
	qf.glide.lastShared = -1
	if a.PageMotion && qf.listEl != nil && qf.listEl.Valid() {
		qf.listEl.MoveAnimation(a.tune.slowed(queueRowMotion))
	}
}

func (a *App) buildQueueListItems(tab store.Tab) []queueListItem {
	s := a.Store
	snap := a.queueTabSnapshot(tab, false)
	l := s.Queue.List(tab)
	var running []*store.Job
	var order []string
	if tab == store.TabAll || tab == store.TabActive {
		running, order, _ = a.upNextJobs()
	}
	upNext := len(running)+len(order) > 0
	failedMore := snap.more && l.More == store.PageFailed
	items := make([]queueListItem, 0, len(running)+len(order)+len(snap.rows)+4)
	if upNext {
		items = append(items, queueListItem{part: partUpNextHeader, key: "up-next"})
		for _, j := range running {
			items = append(items, queueListItem{part: partUpNextJob, key: "up:" + j.ID, jobID: j.ID})
		}
		for _, id := range order {
			items = append(items, queueListItem{part: partUpNextJob, key: "up:" + id, jobID: id})
		}
	}
	if len(snap.adds) > 0 {
		items = append(items, queueListItem{part: partAdds, key: "adds"})
	}
	if tab == store.TabActive && len(snap.rows) > 0 {
		items = append(items, queueListItem{part: partPausedHeader, key: "paused"})
	} else if upNext && len(snap.rows) > 0 {
		items = append(items, queueListItem{part: partEarlier, key: "earlier"})
	}
	for _, r := range snap.rows {
		if r.Record != nil {
			rk := "rec:" + string(r.Record.Ref.Kind) + ":" + r.Record.Ref.ID
			items = append(items, queueListItem{part: partRow, key: rk, hasRecord: true, ref: r.Record.Ref})
		} else if r.Run != nil {
			rk := "run:" + r.Run.ID
			items = append(items, queueListItem{part: partRow, key: rk, jobID: r.Run.ID})
		}
	}
	if failedMore {
		items = append(items, queueListItem{part: partMore, key: "more"})
	}
	if a.isPhone() {
		items = append(items, queueListItem{part: partBottomPad, key: "bottom-pad"})
	}
	return items
}

func (a *App) beginQueueGlide(c *ui.Context, prevTab, nextTab store.Tab) {
	qf := &a.qf
	a.clearQueueDepartGhost()
	// Reset completion-handoff tracking across filter switches so rows
	// revealed by switching to TabAll are never misclassified as just-finished.
	qf.prevActive = nil
	qf.justFinished = nil

	var scrollY float32
	if qf.listScroll != nil {
		scrollY = qf.listScroll.Y()
		if qf.savedScroll == nil {
			qf.savedScroll = map[store.Tab]float32{}
		}
		qf.savedScroll[prevTab] = scrollY
	}
	targetScrollY := float32(0)
	if qf.savedScroll != nil {
		targetScrollY = qf.savedScroll[nextTab]
	}
	restoreTargetScroll := func() {
		if targetScrollY > 1 && qf.listScroll != nil {
			qf.listScroll.ScrollTo(0, targetScrollY)
		} else if qf.listEl != nil && qf.listEl.Valid() {
			qf.listEl.ScrollTo(0, style.Start)
		}
	}

	if !a.PageMotion || c == nil || c.Preferences().ReduceMotion {
		a.stopQueueGlide()
		restoreTargetScroll()
		return
	}

	nextItems := a.buildQueueListItems(nextTab)
	nextKeys := make(map[string]bool, len(nextItems))
	for _, it := range nextItems {
		nextKeys[it.key] = true
	}

	oldIndex := make(map[string]int, len(qf.rowItems))
	for i, it := range qf.rowItems {
		oldIndex[it.key] = i
	}

	var area ui.Rect
	if qf.listArea.Valid() {
		area = qf.listArea.Bounds()
	}

	prevVisibleKeys := map[string]bool{}
	var departBands []queueDepartBand
	farScroll := scrollY > groupGlideMax || targetScrollY > groupGlideMax
	if area.W > 0 && area.H > 0 {
		if farScroll {
			// Far-scrolled filter switch: target rows are far from the current
			// viewport, so blur out the entire visible list viewport cleanly.
			departBands = []queueDepartBand{{top: 0, height: area.H}}
		} else {
			for k, el := range qf.rowEls {
				if !el.Valid() {
					continue
				}
				rb := el.Bounds()
				if rb.H <= 0 || rb.Y+rb.H <= area.Y || rb.Y >= area.Y+area.H {
					continue
				}
				prevVisibleKeys[k] = true
				if !nextKeys[k] {
					top := max(float32(0), rb.Y-area.Y)
					bot := min(area.H, rb.Y+rb.H-area.Y)
					if bot > top {
						departBands = append(departBands, queueDepartBand{top: top, height: bot - top})
					}
				}
			}
			departBands = mergeDepartBands(departBands)
		}
	}

	firstShared, lastShared := -1, -1
	sharedMoved := scrollY > 1 || targetScrollY > 1
	if !farScroll {
		for i, it := range nextItems {
			if !prevVisibleKeys[it.key] {
				continue
			}
			if firstShared < 0 {
				firstShared = i
			}
			lastShared = i
			if oldI, ok := oldIndex[it.key]; !ok || oldI != i {
				sharedMoved = true
			}
		}
	}

	a.beginMotionCapture(queueTabDebugName(prevTab)+" → "+queueTabDebugName(nextTab), 420*time.Millisecond)

	// Capture departing visible rows from the previous frame's vector scene
	// into ONE viewport-bounded GPU blur layer behind ui.List (U-03).
	hasDeparting := false
	if len(departBands) > 0 && area.W > 0 && area.H > 0 {
		if snap := c.Snapshot(); snap != nil {
			if qf.ghostSig == nil {
				qf.ghostSig = ui.NewSignal(uint64(0))
			}
			win := c.Size().Peek()
			gen := qf.ghostSig.Peek() + 1
			if gen == 0 {
				gen = 1
			}
			qf.ghost = &queueDepartGhost{
				gen:     gen,
				listGen: qf.listGen,
				snap:    snap,
				winW:    win.Width,
				winH:    win.Height,
				areaX:   area.X,
				areaY:   area.Y,
				bands:   departBands,
			}
			qf.ghostSig.Set(gen)
			hasDeparting = true
			dur := a.tune.scaleDuration(uikit.SearchSwitchOut.Duration) + 32*time.Millisecond
			qf.ghostCancel = c.After(dur, func() {
				if qf.ghost != nil && qf.ghost.gen == gen {
					qf.ghostCancel = nil
					qf.ghost = nil
					if qf.ghostSig != nil {
						qf.ghostSig.Set(0)
					}
				}
			})
		}
	}

	if qf.glide.cancel != nil {
		qf.glide.cancel()
		qf.glide.cancel = nil
	}
	qf.glide.gen++
	glideGen := qf.glide.gen
	qf.glide.active = true
	qf.glide.hasDeparting = hasDeparting
	qf.glide.sharedMoved = sharedMoved
	qf.glide.firstShared = firstShared
	qf.glide.lastShared = lastShared
	qf.glide.fromTab = prevTab
	qf.glide.toTab = nextTab
	qf.glide.startedAt = c.Now()
	qf.glide.cancel = c.After(a.tune.scaleDuration(queueGlideWindow), func() {
		if qf.glide.gen != glideGen {
			return
		}
		a.stopQueueGlide()
	})

	if qf.listEl != nil && qf.listEl.Valid() {
		qf.listEl.MoveAnimation(a.tune.slowed(uikit.SwitchGlide))
	}
	restoreTargetScroll()
}

func (a *App) queueTabSnapshot(tab store.Tab, hasLatest bool) queueSnap {
	s := a.Store
	// All and Active lead with Up next, in the order the jobs run; the rows
	// below follow, newest activity first.
	var running, queued []*store.Job
	if tab == store.TabAll || tab == store.TabActive {
		running = s.RunningJobs()
		queued = s.Queued()
	}
	rows, more := s.QueueRows(tab)
	l := s.Queue.List(tab)
	var adds []domain.PendingAdd
	if tab == store.TabFailed {
		adds = s.Queue.Adds
	}
	upNext := len(running)+len(queued) > 0
	state := "list"
	switch {
	case upNext || len(rows) > 0 || len(adds) > 0:
	case tab == store.TabActive && s.Queue.Open() && l.Status == store.SearchFailed:
		state = "failed"
	case tab == store.TabActive && s.Queue.Open() && l.Status == store.SearchLoading:
		state = "reading"
	case tab != store.TabActive && l.Status == store.SearchFailed:
		state = "failed"
	case tab != store.TabActive && l.Status != store.SearchReady:
		// The first read is out; what it brings takes the room.
		state = "reading"
	default:
		state = "empty"
	}
	return queueSnap{
		tab:     tab,
		state:   state,
		rows:    rows,
		more:    more,
		adds:    adds,
		running: running,
		queued:  queued,
		err:     l.Err,
		latest:  hasLatest,
	}
}

type queueStageKey struct {
	gen    int
	state  string
	latest bool
}

type queueHeroKey struct {
	kind    string
	id      string
	compact bool
	phone   bool
}

// queueScreen is the main screen: the album downloading now, or else the
// one that finished last, the covers of those before it, then the queue:
// what runs and waits, then amdl's records and the stations' runs, one row
// each, newest activity first.
func (a *App) queueScreen(_ bool) {
	a.ensureSignals()
	c := ui.Current()
	s := a.Store
	if a.qf.ghostSig == nil {
		a.qf.ghostSig = ui.NewSignal(uint64(0))
	}
	ui.OnCleanup(func() {
		a.clearQueueDepartGhost()
		a.stopQueueGlide()
	})
	ui.Watch(func() bool {
		_ = a.sig.fly.Get()
		sc := a.sig.screen.Get()
		return sc == ScreenQueue || (sc == ScreenAlbum && a.fly.under == ScreenQueue)
	}, func(active, _ bool) {
		if !active {
			a.clearQueueDepartGhost()
			a.stopQueueGlide()
		} else if s.Loaded {
			s.OpenQueue(store.Tab(a.Tab))
		}
	})
	winSize := c.Size()
	isCompact := func() bool {
		w := winSize.Get().Width
		target := float32(0)
		if a.sidebarPushOpen() {
			target = sidebarWidth
		}
		return w-target < compactContent
	}

	ui.Show(func() bool {
		_ = a.sig.revConn.Get()
		return s.Conn.Phase == client.Offline
	}, func() {
		a.offlineBanner()
	})
	a.browserFilesPromptBanner()

	// Open queue and track tab switches (including clicks on the segmented control).
	ui.Watch(func() [2]int {
		_ = a.sig.revJobStatus.Get()
		loaded := 0
		if s.Loaded {
			loaded = 1
		}
		return [2]int{loaded, a.sig.tab.Get()}
	}, func(v, _ [2]int) {
		if v[0] == 0 {
			return
		}
		a.Tab = v[1]
		tab := store.Tab(v[1])
		s.OpenQueue(tab)
		if a.tabShown != v[1] {
			a.tabShown = v[1]
			s.ShowQueueTab(tab)
		}
	})
	if s.Loaded {
		tab := store.Tab(a.Tab)
		s.OpenQueue(tab)
		if a.tabShown != a.Tab {
			a.tabShown = a.Tab
			s.ShowQueueTab(tab)
		}
	}

	// Track state transitions ("reading" -> non-"reading") for initial load fade-in.
	queueStateFn := func() string {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revQueue.Get()
		_ = a.sig.revConn.Get()
		tab := store.Tab(a.sig.tab.Get())
		if !s.Loaded {
			return ""
		}
		hasLatest := s.Now() == nil && len(s.Finished()) > 0
		return a.queueTabSnapshot(tab, hasLatest).state
	}
	a.qf.lastState = ui.Untrack(queueStateFn)
	ui.Watch(queueStateFn, func(state, prev string) {
		qf := &a.qf
		if (qf.lastState == "reading" || prev == "reading") && state != "reading" && state != "" {
			qf.fadeInAt = c.Now()
		}
		qf.lastState = state
		if state == "reading" {
			a.clearQueueDepartGhost()
			a.stopQueueGlide()
		}
	})

	// Pre-warm the hero-resolution cover for the next queued job so promoting
	// it from Queued to Running shows crisp artwork on frame 0 with no blank
	// placeholder flash.
	var nextCoverRel func()
	type artRequest struct {
		url string
		px  int
	}
	ui.OnCleanup(func() {
		if nextCoverRel != nil {
			nextCoverRel()
			nextCoverRel = nil
		}
	})
	ui.Watch(func() artRequest {
		_ = a.sig.revJobStatus.Get()
		if q := s.Queued(); len(q) > 0 {
			return artRequest{q[0].ArtworkURL, int(queueCoverWidth(heroCover, q[0]) * 2)}
		}
		return artRequest{}
	}, func(req, _ artRequest) {
		if nextCoverRel != nil {
			nextCoverRel()
			nextCoverRel = nil
		}
		if req.url != "" {
			_, nextCoverRel = a.holdArt(req.url, req.px)
		}
	})

	// Loaded waits for the queue's counts and lists as for the feed, so
	// neither pops in after the first frame.
	ui.Show(func() bool {
		_ = a.sig.revJobStatus.Get()
		return !s.Loaded
	}, func() {
		ui.Show(func() bool {
			_ = a.sig.revConn.Get()
			return s.Conn.Phase != client.Offline
		}, func() {
			a.loadingState()
		})
	}, func() {
		readHeroKey := func() queueHeroKey {
			_ = a.sig.revJobStatus.Get()
			_ = a.sig.revNowHandoff.Get()
			hc := a.heroCompact()
			ph := a.isPhone()
			if j := a.effectiveNowJob(); j != nil {
				return queueHeroKey{kind: "now", id: j.ID, compact: hc, phone: ph}
			}
			if f := s.Finished(); len(f) > 0 {
				return queueHeroKey{kind: "latest", id: f[0].ID, compact: hc, phone: ph}
			}
			return queueHeroKey{}
		}
		hasShowcase := func() bool {
			return readHeroKey().kind != ""
		}
		hasQueueContent := func() bool {
			_ = a.sig.revJobStatus.Get()
			_ = a.sig.revNowHandoff.Get()
			_ = a.sig.revQueue.Get()
			_ = a.sig.revRecords.Get()
			if a.effectiveNowJob() != nil || len(s.Jobs) > 0 || s.Counts.Total > 0 || len(s.Queue.Adds) > 0 || s.PausedCount() > 0 {
				return true
			}
			counts := s.QueueClearCounts()
			if counts.Queued > 0 || counts.Running > 0 || counts.Pending > 0 || counts.Done > 0 || counts.Failed > 0 || counts.History > 0 {
				return true
			}
			for _, t := range []store.Tab{store.TabAll, store.TabActive, store.TabDone, store.TabFailed} {
				if rows, _ := s.QueueRows(t); len(rows) > 0 {
					return true
				}
				if s.Queue.List(t).Status == store.SearchFailed {
					return true
				}
			}
			return false
		}
		// When the entire queue becomes empty (e.g. after Clear All from Done
		// or Failed), return to TabAll so the centered empty state shows
		// "Nothing downloading" with the New download action instead of a
		// stranded filter capsule.
		ui.Watch(hasQueueContent, func(has, _ bool) {
			if !has && a.sig.tab.Peek() != int(store.TabAll) {
				a.Tab = int(store.TabAll)
				a.tabShown = int(store.TabAll)
				a.sig.tab.Set(int(store.TabAll))
			}
		})
		initMask := float32(0)
		if ui.Untrack(hasShowcase) {
			initMask = 1
		}
		groundMask := ui.NewAnimated(initMask, ui.Animation{Duration: revealOutDuration, Ease: uikit.RevealEase})
		ui.Watch(hasShowcase, func(show, _ bool) {
			target := float32(0)
			dur := revealOutDuration
			if show {
				target = 1
				dur = revealInDuration
			}
			if !a.PageMotion || c.Preferences().ReduceMotion {
				groundMask.Jump(target)
				return
			}
			groundMask.Animate(target, a.tune.slowed(ui.Animation{Duration: dur, Ease: uikit.RevealEase}))
		})
		// Keep queue-header as a non-collapsing wrapper so header-ground-feather
		// stays anchored to queue-stage's exact top edge on every frame —
		// including mid-collapse on Clear All — while groundMask dissolves both
		// header-ground-feather and queue-stage's Ground mask in lockstep with
		// the showcase so an empty or hero-less Queue never slices an outgoing
		// backdrop at the title bar bottom.
		ui.Column().Key("queue-header").Children(func() {
			ui.Show(func() bool {
				_ = a.sig.revThemes.Get()
				_ = a.sig.revThemeDraft.Get()
				return !c.PreparingGPU() && !a.hasWallpaper(c) && groundMask.Get() > 0.001
			}, func() {
				featherEl := ui.Box().Key("header-ground-feather").Style(
					style.Position(style.Absolute),
					style.Left(0), style.Right(0), style.Bottom(0),
					style.Height(queueGroundFeatherH),
					style.MaxHeight(style.Percent(100)),
				).PassThrough(true).Draw(widgets.GroundFeatherAlpha(adaptiveInk.Ground, groundMask.Peek))
				ui.Effect(func() {
					_ = groundMask.Get()
					featherEl.Repaint()
				})
			})

			ui.Show(hasQueueContent, func() {
				hadShowcase := ui.Untrack(hasShowcase)
				ui.Column().Key("queue-header-body").Style(a.revealMotion()).Children(func() {
					// Keep showcase mounted while the whole header exits on
					// Clear All; when only showcase toggles while content
					// remains, it expands/collapses smoothly on its own.
					ui.Show(func() bool {
						if !hasQueueContent() {
							return hadShowcase
						}
						hadShowcase = hasShowcase()
						return hadShowcase
					}, func() {
						lastHero := ui.Untrack(readHeroKey)
						lastHeroJob := ui.Untrack(a.heroJob)
						ui.Column().Key("queue-showcase").Style(a.revealMotion()).Children(func() {
							ui.DynamicOn(func() queueHeroKey {
								hk := readHeroKey()
								if hk.kind != "" {
									lastHero = hk
									lastHeroJob = a.heroJob()
								}
								return lastHero
							}, func(hk queueHeroKey) {
								switch hk.kind {
								case "now":
									j := a.effectiveNowJob()
									if j == nil {
										j = lastHeroJob
									}
									if j != nil {
										a.hero(j, hk.compact)
									}
								case "latest":
									var j *store.Job
									if f := s.Finished(); len(f) > 0 {
										j = f[0]
									}
									if j == nil {
										j = lastHeroJob
									}
									if j != nil {
										a.latestHero(j, hk.compact)
									}
								}
							})

							ui.Show(func() bool {
								return winSize.Get().Height >= wallShort
							}, func() {
								a.recentWall(isCompact, func() bool { return !hasShowcase() })
							})
						})
					})

					top := ui.Column().Key("queue-toolbar").Style(style.Width(style.Fill))
					// The list's top, which the album page's lower panel flies from.
					a.inScreen(ScreenQueue, func() { a.flyEdge(top) })
					a.flyQueueToolbar(top)
					tabLabels := []func() string{
						func() string { return locales.QueueTabAll() },
						func() string {
							_ = a.sig.revJobStatus.Get()
							_ = a.sig.revQueue.Get()
							_ = a.sig.revRecords.Get()
							return locales.QueueTabActive(fmt.Sprint(s.QueueCount(store.TabActive)))
						},
						func() string {
							_ = a.sig.revQueue.Get()
							return locales.QueueTabDone(fmt.Sprint(s.QueueCount(store.TabDone)))
						},
						func() string {
							_ = a.sig.revQueue.Get()
							return locales.QueueTabFailed(fmt.Sprint(s.QueueCount(store.TabFailed)))
						},
					}
					tabRooms := []func() string{
						nil,
						func() string {
							_ = a.sig.revJobStatus.Get()
							_ = a.sig.revQueue.Get()
							_ = a.sig.revRecords.Get()
							return locales.QueueTabActive(queueTabRoom(s.QueueCount(store.TabActive)))
						},
						func() string {
							_ = a.sig.revQueue.Get()
							return locales.QueueTabDone(queueTabRoom(s.QueueCount(store.TabDone)))
						},
						func() string {
							_ = a.sig.revQueue.Get()
							return locales.QueueTabFailed(queueTabRoom(s.QueueCount(store.TabFailed)))
						},
					}
					tabColors := func(idx int) style.Color {
						if idx == int(store.TabFailed) {
							_ = a.sig.revQueue.Get()
							if s.QueueCount(store.TabFailed) > 0 {
								return adaptiveInk.Bad
							}
						}
						return style.Color{}
					}
					top.Children(func() {
						ui.DynamicOn(a.isPhone, func(phone bool) {
							if phone {
								ui.Column().Style(style.Width(style.Fill), style.Padding(16, 16, 10, 16), style.Gap(12)).Children(func() {
									ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
										uikit.Display(locales.NavQueue(), 22).Style(style.SingleLine(true))
										ui.Spacer()
										ui.Row().Style(style.Height(32), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
											ui.Show(func() bool {
												return store.Tab(a.sig.tab.Get()) == store.TabFailed
											}, func() {
												a.missingBar()
											})
											a.clearMenuButton(isCompact)
										})
									})
									uikit.ScrollXStrip("queue-tabs-scroll", func() {
										a.queuePhoneTabs("tabs", a.sig.tab, tabLabels, tabColors)
									}).Style(style.Width(style.Fill))
								})
								return
							}
							ui.Row().Style(style.Padding(14, 18, 10, 18), style.Gap(12), style.Align(style.Center)).Children(func() {
								uikit.Display(locales.NavQueue(), 22).Style(style.SingleLine(true))
								uikit.SegmentedRoomFn("tabs", a.sig.tab, tabLabels, tabRooms, tabColors)
								ui.Spacer()
								// As tall as a button whatever it holds, so Failed's Download missing
								// moves nothing.
								ui.Row().Style(style.Height(30), style.Gap(10), style.Align(style.Center), style.MinWidth(0), style.Shrink(1)).Children(func() {
									ui.Show(func() bool {
										return store.Tab(a.sig.tab.Get()) == store.TabFailed && a.hasMissingFiles()
									}, func() {
										a.missingBar()
									}, func() {
										ui.Show(func() bool {
											_ = a.sig.revJobStatus.Get()
											_ = a.sig.revQueue.Get()
											_ = a.sig.revRecords.Get()
											if isCompact() {
												return false
											}
											tab := store.Tab(a.sig.tab.Get())
											snap := a.queueTabSnapshot(tab, false)
											return len(snap.running)+len(snap.queued) == 0 && len(snap.rows) > 0
										}, func() {
											ui.Text(locales.QueueNewestFirst()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
										})
									})
									a.clearMenuButton(isCompact)
								})
							})
						})
					})
				})
			})
		})

		qf := &a.qf
		// Paint Ground on queue-stage only while a hero showcase (or its
		// collapsing transition) is active so empty and failed filter tabs under
		// a hero backdrop never leak the 560-DIP glow below the Queue toolbar,
		// while an empty or hero-less Queue stays transparent so outgoing Home
		// or Album backdrops fade smoothly across the full column.
		stage := ui.Box().Key("queue-stage").Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip), style.Background(func() style.Color {
			_ = a.sig.revThemes.Get()
			_ = a.sig.revThemeDraft.Get()
			if a.hasWallpaper(c) {
				return style.Transparent
			}
			m := groundMask.Get()
			if m <= 0.001 {
				return style.Transparent
			}
			if m >= 0.999 {
				return adaptiveInk.Ground
			}
			return adaptiveInk.Ground.Alpha(m)
		}))
		// Subtab <-> Subtab switches share the directional blur-out + 55 ms
		// delayed crisp slide-in stage transition (like Search & Library);
		// same-tab state swaps and TabAll <-> empty/failed dissolve in place
		// (dir = 0). TabAll <-> Subtab list switches keep the stage mounted
		// for shared-element vertical glide.
		a.bindSwitchStage(stage, func() int { return qf.stageSlideDir }, true)
		stage.Children(func() {
			type queueStageSnap struct {
				tab    store.Tab
				state  string
				latest bool
			}
			readStageSnap := func() queueStageSnap {
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.revNowHandoff.Get()
				_ = a.sig.revQueue.Get()
				tab := store.Tab(a.sig.tab.Get())
				hasLatest := a.effectiveNowJob() == nil && len(s.Finished()) > 0
				st := a.queueTabSnapshot(tab, hasLatest).state
				return queueStageSnap{tab: tab, state: st, latest: st == "empty" && hasLatest}
			}
			initSnap := ui.Untrack(readStageSnap)
			qf.lastStageTab = initSnap.tab
			qf.stageSlideDir = 0
			qf.stageFadeIn = false
			stageSnapMemo := ui.NewMemo(readStageSnap)
			stageKeySig := ui.NewSignal(queueStageKey{gen: qf.stageGen, state: initSnap.state, latest: initSnap.latest})
			ui.Watch(stageSnapMemo.Get, func(cur, prevSnap queueStageSnap) {
				if cur == prevSnap {
					return
				}
				prevTab, prevState := prevSnap.tab, prevSnap.state
				nonReading := prevState != "" && prevState != "reading" && cur.state != "reading"
				switch {
				case prevTab == cur.tab:
					if cur.state != prevState && nonReading {
						a.clearQueueDepartGhost()
						a.stopQueueGlide()
						qf.stageSlideDir = 0
						qf.stageFadeIn = true
						qf.stageGen++
					} else if prevState == "reading" && cur.state != "reading" {
						qf.stageSlideDir = 0
						qf.stageFadeIn = false
						qf.fadeInAt = c.Now()
					}
				case isQueueOverviewSwitch(prevTab, cur.tab) && prevState == "list" && cur.state == "list":
					// Overview (All) <-> Subtab list switch: keep stage
					// mounted so shared rows glide vertically in place
					// while departing items blur out behind them.
					qf.stageSlideDir = 0
					qf.stageFadeIn = false
					a.beginQueueGlide(c, prevTab, cur.tab)
				case isQueueSubtabSwitch(prevTab, cur.tab):
					// Subtab <-> Subtab: directional blur-out + delayed
					// crisp slide-in (matching Search & Library capsules).
					a.clearQueueDepartGhost()
					a.stopQueueGlide()
					qf.stageFadeIn = false
					if a.PageMotion && !c.Preferences().ReduceMotion && nonReading {
						qf.stageSlideDir = uikit.SwitchDir(int(prevTab), int(cur.tab))
						a.beginMotionCapture(queueTabDebugName(prevTab)+" → "+queueTabDebugName(cur.tab), stageSwitchCaptureWindow)
					} else {
						qf.stageSlideDir = 0
					}
					qf.stageGen++
				default:
					// All <-> empty/failed subset: in-place blur-out and
					// delayed crisp fade-in (no horizontal slide).
					a.clearQueueDepartGhost()
					a.stopQueueGlide()
					qf.stageSlideDir = 0
					if a.PageMotion && !c.Preferences().ReduceMotion && nonReading {
						qf.stageFadeIn = true
						a.beginMotionCapture(queueTabDebugName(prevTab)+" → "+queueTabDebugName(cur.tab), stageSwitchCaptureWindow)
					} else {
						qf.stageFadeIn = false
					}
					qf.stageGen++
				}
				qf.lastStageTab = cur.tab
				stageKeySig.Set(queueStageKey{gen: qf.stageGen, state: cur.state, latest: cur.latest})
			})
			ui.DynamicOn(stageKeySig.Get, func(sk queueStageKey) {
				mountTab := store.Tab(a.sig.tab.Peek())
				attrs := []style.Attr{
					style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
				}
				if a.PageMotion {
					switch {
					case qf.stageSlideDir != 0:
						attrs = append(attrs, a.stageSwitchMotion(uikit.StageEnterForDir(qf.stageSlideDir, false), true))
					case qf.stageFadeIn:
						attrs = append(attrs, a.stageSwitchMotion(stageEnterFade, true))
					case !qf.fadeInAt.IsZero() && c.Now().Equal(qf.fadeInAt):
						attrs = append(attrs, style.Dynamic(func() style.Attr {
							_ = a.sig.revTune.Get()
							tr := a.tune.slowedTransition(ui.Transition{
								Animation:    groupFade,
								Opacity:      true,
								Colors:       true,
								ExitDuration: uikit.SearchSwitchOut.Duration,
								ExitEase:     uikit.SearchSwitchOut.Ease,
								ExitDelay:    -1,
							})
							return style.Of(style.Enter(style.Opacity(0)), style.Exit(uikit.SearchExitBlur), ui.Animate(&tr))
						}))
					default:
						attrs = append(attrs, a.stageSwitchMotion(stageEnterNone, true))
					}
				}
				shown := ui.Column().Key(fmt.Sprintf("queue-%d-%s", sk.gen, sk.state)).Style(attrs...)
				shown.Children(func() {
					switch sk.state {
					case "failed":
						l := s.Queue.List(mountTab)
						queueFailed(l.Err, func() {
							a.Store.RetryQueue(mountTab)
							a.Sync()
						})
					case "empty":
						hasLatest := a.effectiveNowJob() == nil && len(s.Finished()) > 0
						a.emptyQueue(hasLatest)
					case "list":
						a.queueList(sk.gen, mountTab, isCompact)
					}
				})
			})
		})
	})
}

type queuePart uint8

const (
	partUpNextHeader queuePart = iota
	partUpNextJob
	partPausedHeader
	partAdds
	partEarlier
	partRow
	partMore
	partBottomPad
)

type queueListItem struct {
	part      queuePart
	key       string
	hasRecord bool
	ref       domain.ResourceRef
	jobID     string
}

// resetQueueScroll clamps/returns the active queue list scroll containers
// to the top after bulk queue clears so running jobs and section headers are
// never stranded above the viewport.
func (a *App) resetQueueScroll() {
	if a.qf.listScroll != nil {
		a.qf.listScroll.ScrollTo(0, 0)
	}
	for _, tab := range []store.Tab{store.TabAll, store.TabActive, store.TabDone, store.TabFailed} {
		if a.qf.savedScroll != nil {
			a.qf.savedScroll[tab] = 0
		}
		if st := a.scrolls[queueScrollKey(tab)]; st != nil {
			st.ScrollTo(0, 0)
		}
	}
}

// queueList is the queue's list of filter tab: Up next, the failed adds,
// then rows, one each, newest activity first, page after page. A mounted
// queueList stays alive across All <-> Subtab switches (same stageGen) so
// shared rows glide vertically via MoveAnimation while departing visible
// rows dissolve behind them in one viewport-bounded GPU blur layer.
func (a *App) queueList(stageGen int, mountTab store.Tab, compact func() bool) {
	c := ui.Current()
	s := a.Store
	qf := &a.qf
	key := queueScrollKey(mountTab)
	st := a.queueListState(mountTab)
	localRows := map[string]ui.Element{}
	lastTab := mountTab
	a.bindQueueDrag(compact)

	// Clamp scroll back to the top whenever queued runs are bulk-cleared
	// (either via ClearQueue or external removal collapsing Up next) while
	// scrolled down inside Up next, so running jobs stay visible.
	ui.Watch(func() uint64 {
		_ = a.sig.revQueue.Get()
		return s.Queue.ClearQueueGen
	}, func(next, prev uint64) {
		if next != prev && st.Y() > 0 {
			st.ScrollTo(0, 0)
		}
	})
	ui.Watch(func() int {
		_ = a.sig.revJobStatus.Get()
		return len(s.Queued())
	}, func(cur, prev int) {
		if prev > 1 && cur < prev-1 && st.Y() > 0 && (lastTab == store.TabAll || lastTab == store.TabActive) {
			st.ScrollTo(0, 0)
		}
	})

	// Once stageGen advances (Subtab <-> Subtab or list -> empty), freeze the
	// departing list's tab so its rows stay intact while blurring & sliding out.
	liveTab := func() store.Tab {
		if qf.stageGen != stageGen {
			return lastTab
		}
		lastTab = store.Tab(a.sig.tab.Get())
		return lastTab
	}

	activeRowKey := func(j *store.Job) string {
		if j == nil {
			return ""
		}
		if j.ResourceID != "" {
			return "rec:" + string(j.ResourceKind) + ":" + j.ResourceID
		}
		return "run:" + j.ID
	}

	var curItems []queueListItem
	items := ui.NewMemoFunc(func() []queueListItem {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revQueueDrag.Get()
		_ = a.sig.revQueue.Get()
		_ = a.sig.revRecords.Get()
		tab := liveTab()
		snap := a.queueTabSnapshot(tab, false)
		upNext := len(snap.running)+len(snap.queued) > 0

		// Track jobs that just left Up next so their newly-mounted completed
		// rows in Earlier expand in lockstep with Up next shrinking (zero
		// 65px down-up yoyo bounce on earlier rows below).
		if tab == store.TabAll && !qf.glide.active {
			curActive := make(map[string]bool, len(snap.running)+len(snap.queued))
			for _, j := range snap.running {
				if rk := activeRowKey(j); rk != "" {
					curActive[rk] = true
				}
			}
			for _, j := range snap.queued {
				if rk := activeRowKey(j); rk != "" {
					curActive[rk] = true
				}
			}
			now := c.Now()
			if qf.prevActive != nil {
				if qf.justFinished == nil {
					qf.justFinished = map[string]queueRowEnter{}
				}
				for rk := range qf.prevActive {
					if !curActive[rk] {
						qf.justFinished[rk] = queueRowEnter{at: now, collapse: upNext}
					}
				}
				for rk, ent := range qf.justFinished {
					if now.Sub(ent.at) > 500*time.Millisecond {
						delete(qf.justFinished, rk)
					}
				}
			}
			qf.prevActive = curActive
		}

		out := a.buildQueueListItems(tab)
		curItems = out
		if qf.listGen == stageGen {
			qf.rowItems = out
		}
		return out
	}, slices.Equal)

	// The list fades under the bar above it (fadeEdges), letting queue-stage's
	// ground mask (or transparent pass-through when unlit) own the backdrop cut.
	area := ui.Box().Key("queue-area-"+key).Style(style.Grow(1), style.MinHeight(0))
	qf.listGen = stageGen
	qf.listArea = area
	a.qd.rows = area
	qf.listScroll = st
	qf.rowEls = localRows
	qf.rowItems = ui.Untrack(items.Get)
	qf.laidItems = qf.rowItems
	ui.AfterFrame(func() {
		if qf.listGen == stageGen {
			qf.laidItems = curItems
		}
	})

	area.Children(func() {
		// Departing visible items from All <-> Subtab switches dissolve in ONE
		// viewport-bounded GPU blur layer behind the gliding list (U-03).
		if qf.ghostSig != nil {
			ui.DynamicOn(qf.ghostSig.Get, func(gen uint64) {
				g := qf.ghost
				if gen == 0 || g == nil || g.gen != gen || g.listGen != stageGen || g.snap == nil || len(g.bands) == 0 {
					return
				}
				tr := a.tune.slowedTransition(ui.Transition{Animation: uikit.SearchSwitchOut, Opacity: true})
				departBlur := uikit.SearchSwitchBlur
				if a.hasWallpaperNow() {
					// Avoid blurring a rectangular slice of sharp wallpaper on desktop.
					departBlur = 0
				}
				ui.Box().Key(fmt.Sprintf("queue-depart-%d", gen)).Style(
					style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
					style.Overflow(style.Clip),
					style.Enter(style.Of(style.Opacity(1), style.Blur(0))),
					style.Opacity(0), style.Blur(departBlur),
					ui.Animate(&tr),
				).PassThrough(true).Children(func() {
					for i, band := range g.bands {
						ui.Box().Key(fmt.Sprintf("band-%d", i)).Style(
							style.Position(style.Absolute),
							style.Top(band.top), style.Left(0), style.Right(0), style.Height(band.height),
							style.Overflow(style.Clip),
						).PassThrough(true).Children(func() {
							ui.Image(g.snap).Fit(ui.FillBox).Style(
								style.Position(style.Absolute),
								style.Left(-g.areaX),
								style.Top(-(g.areaY + band.top)),
								style.Width(g.winW),
								style.Height(g.winH),
							)
						})
					}
				})
			})
		}

		applyGlideRowEnter := func(lr ui.ListRow) {
			if !a.PageMotion || !qf.glide.active || ui.Untrack(func() bool { return c.Preferences().ReduceMotion }) {
				return
			}
			if c.Now().Sub(qf.glide.startedAt) >= a.tune.scaleDuration(60*time.Millisecond) {
				return
			}
			idx := ui.Untrack(lr.Index)
			switch {
			case qf.glide.firstShared < 0:
				if qf.glide.hasDeparting {
					tr := a.tune.slowedTransition(ui.Transition{Animation: uikit.SearchSwitchIn, Opacity: true})
					lr.Element().Style(style.Enter(style.Opacity(0)), ui.Animate(&tr))
				} else {
					tr := a.tune.slowedTransition(ui.Transition{Animation: groupFade, Opacity: true})
					lr.Element().Style(style.Enter(style.Opacity(0)), ui.Animate(&tr))
				}
			case idx < qf.glide.firstShared:
				// Entering above downward-gliding rows (e.g. Up next + Earlier on
				// Done -> All): glideIn slides them down in lockstep while a
				// gentle opacity fade softens emergence under the toolbar.
				tr := a.tune.slowedTransition(ui.Transition{Animation: groupFade, Opacity: true})
				lr.Element().Style(style.Enter(style.Opacity(0)), ui.Animate(&tr))
			case idx > qf.glide.firstShared && idx < qf.glide.lastShared:
				// Interleaved between gliding rows: de-blur from soft focus so
				// crisp gliding rows never collide with crisp appearing rows (U-03).
				tr := a.tune.slowedTransition(groupEnterBlurTransition)
				lr.Element().Style(style.Enter(uikit.SearchExitBlur), ui.Animate(&tr))
			case !qf.glide.sharedMoved:
				// Entering below stationary shared rows (e.g. Active -> All).
				tr := a.tune.slowedTransition(ui.Transition{Animation: groupFade, Opacity: true})
				lr.Element().Style(style.Enter(style.Opacity(0)), ui.Animate(&tr))
			}
		}

		list := ui.List(items, func(it queueListItem) string { return it.key }, func(it queueListItem, lr ui.ListRow) {
			rowEl := lr.Element()
			localRows[it.key] = rowEl
			ui.OnCleanup(func() {
				if localRows[it.key] == rowEl {
					delete(localRows, it.key)
				}
			})

			switch it.part {
			case partMore:
				applyGlideRowEnter(lr)
				ui.Row().Key("more").Style(style.Height(44), style.Gap(10), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
					ui.Text(locales.SearchCouldNotLoadMore()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Bad))
					button(buttonGhost, locales.ActionTryAgain(), nil).OnClick(func() {
						s.MoreQueue(store.Tab(a.sig.tab.Peek()))
						a.Sync()
					})
				})
			case partRow:
				handledFinished := false
				if a.PageMotion {
					if ent, ok := qf.justFinished[it.key]; ok && c.Now().Sub(ent.at) < 150*time.Millisecond {
						delete(qf.justFinished, it.key)
						handledFinished = true
						if !ui.Untrack(func() bool { return c.Preferences().ReduceMotion }) {
							if ent.collapse {
								tr := a.tune.slowedTransition(ui.Transition{Animation: queueRowMotion, Opacity: true})
								lr.Element().Style(
									style.Enter(style.Of(style.Opacity(0), style.Collapse(true))),
									ui.Animate(&tr),
								)
							} else {
								tr := a.tune.slowedTransition(ui.Transition{Animation: groupFade, Opacity: true})
								lr.Element().Style(
									style.Enter(style.Opacity(0)),
									ui.Animate(&tr),
								)
							}
						}
					}
				}
				if !handledFinished {
					applyGlideRowEnter(lr)
				}
				a.queueRow(it, compact)
			case partUpNextHeader:
				applyGlideRowEnter(lr)
				a.upNextHeader()
			case partUpNextJob:
				applyGlideRowEnter(lr)
				a.upNextJobRow(it.jobID, compact, rowEl)
			case partPausedHeader:
				applyGlideRowEnter(lr)
				a.pausedHeader()
			case partAdds:
				applyGlideRowEnter(lr)
				a.failedAdds()
			case partEarlier:
				applyGlideRowEnter(lr)
				ui.Row().Style(style.Dynamic(func() style.Attr {
					padX := float32(18)
					if a.isPhone() {
						padX = 16
					}
					return style.Padding(18, padX, 6, padX)
				}), style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(locales.QueueEarlier()).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(adaptiveInk.Muted))
					ui.Spacer()
					ui.Show(func() bool { return !compact() }, func() {
						ui.Text(locales.QueueNewestFirst()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Faint))
					})
				})
			case partBottomPad:
				ui.Box().Key("bottom-pad").Style(style.Height(func() style.Length { return style.Px(a.pageBottomInset() + 16) }))
			}
		}).EstimatedRowHeight(queueRow).KeepOffset(func() bool {
			_ = a.sig.revQueueDrag.Get()
			_ = a.sig.revJobStatus.Get()
			if a.activeQueueDragID() != "" {
				return true
			}
			return st.Y() <= 1
		}).Keep(func() []int {
			_ = a.sig.revQueueDrag.Get()
			_ = a.sig.revJobStatus.Get()
			id := a.activeQueueDragID()
			if id == "" {
				return nil
			}
			want := "up:" + id
			for i, it := range curItems {
				if it.key == want {
					return []int{i}
				}
			}
			return nil
		})
		if a.PageMotion {
			// Mount only visible queue rows on the initial frame, then restore
			// overscan on frame 2 (or after Linux GPU takeover) without hooking
			// OnWidth so window resizes never rebuild rows.
			list.Overscan(0)
			overscanReady := false
			restore := func() {
				if !overscanReady {
					overscanReady = true
					list.Overscan(2)
				}
			}
			if runtime.GOOS == "linux" && c.PreparingGPU() {
				ui.Effect(func() {
					if !c.PreparingGPU() {
						ui.AfterFrame(restore)
					}
				})
			} else {
				ui.AfterFrame(restore)
			}
		}
		qf.listEl = list
		if a.PageMotion {
			ui.Effect(func() {
				_ = a.sig.revTune.Get()
				if qf.glide.active {
					list.MoveAnimation(a.tune.slowed(uikit.SwitchGlide))
				} else {
					list.MoveAnimation(a.tune.slowed(queueRowMotion))
				}
			})
		}
		ui.OnCleanup(func() {
			if st != nil {
				if qf.savedScroll == nil {
					qf.savedScroll = map[store.Tab]float32{}
				}
				// Persist the scroll offset under the tab this list actually
				// showed (lastTab, frozen on stageGen bump) — never under a.Tab,
				// which may already point to an empty destination tab.
				curY := st.Y()
				qf.savedScroll[lastTab] = curY
				if lastTab != mountTab {
					a.queueListState(lastTab).ScrollTo(0, curY)
					st.ScrollTo(0, qf.savedScroll[mountTab])
				}
			}
			if qf.listGen == stageGen {
				qf.listArea = ui.Element{}
				if a.qd.rows == area {
					a.qd.rows = ui.Element{}
				}
				qf.listEl = nil
				qf.listScroll = nil
				qf.rowEls = nil
				qf.rowItems = nil
				qf.laidItems = nil
			}
		})
		listEl := list.Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).Key(key).TrackScroll(st)
		a.bindScrollbar(listEl)
		a.watchScroll(key, st)
		a.fadeEdgesSolid(key, listEl, st, func() style.Color { return adaptiveInk.Ground }, nil)
		a.inScreen(ScreenQueue, func() { a.noteView(listEl) })
		a.bindQueueDrop(listEl)
		// The next page is read as the end of the list comes near.
		ui.Effect(func() {
			_ = a.sig.revQueue.Get()
			tab := liveTab()
			_, more := s.QueueRows(tab)
			l := s.Queue.List(tab)
			if more && l.More == store.PageIdle && st.MaxY() > 0 && st.MaxY()-st.Y() < loadAhead {
				s.MoreQueue(tab)
			}
		})
	})
}

// pausedHeader is the "Paused" section heading row with a count badge rendered
// inside the Active tab's virtualized queueList below Up next.
func (a *App) pausedHeader() {
	s := a.Store
	ui.Row().Key("paused-header").Style(
		style.Dynamic(func() style.Attr {
			_ = a.sig.revJobStatus.Get()
			top := float32(14)
			if len(s.RunningJobs())+len(s.Queued()) > 0 {
				top = 18
			}
			padX := float32(18)
			if a.isPhone() {
				padX = 16
			}
			return style.Padding(top, padX, 6, padX)
		}),
		style.Gap(8), style.Align(style.Center),
	).Children(func() {
		ui.Text(locales.QueueSectionPaused()).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(adaptiveInk.Muted))
		countMemo := ui.NewMemo(func() int {
			_ = a.sig.revJobStatus.Get()
			_ = a.sig.revQueue.Get()
			_ = a.sig.revRecords.Get()
			rows, _ := s.QueueRows(store.TabActive)
			return max(s.PausedCount(), len(rows))
		})
		badge, ink := uikit.TagBox(0, adaptiveInk.Muted)
		badge.Key("paused-count-badge").Children(func() {
			monoFn(func() string {
				return fmt.Sprint(countMemo.Get())
			}, 11).Style(style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(ink))
		})
	})
}

// queueGroundFeatherH spans the bottom of queue-showcase and the entire Queue
// toolbar so the backdrop glow dissolves into opaque Ground over 160 DIPs with
// zero top shelf or bottom seam.
const queueGroundFeatherH = float32(160)

// The feed omits the tracks that supply the quality tag. In a browser
// starting every row's fetch shares the main thread with the first paint.
// Let that paint finish and cancel the work if the row leaves in the meantime.
func wantRowTracks(s *store.Store, j *store.Job) {
	if len(j.Items) != 0 {
		return
	}
	if runtime.GOOS == "js" {
		ui.OnCleanup(ui.Current().After(0, func() { s.WantTracks(j) }))
		return
	}
	s.WantTracks(j)
}

// jobRow is one job of the queue: cover, names, stage bar with counts,
// status pill, and a menu.
func (a *App) jobRow(jobID string, initial *store.Job, compact func() bool, place func(row ui.Element)) {
	s := a.Store
	curJob := func() *store.Job {
		if j := s.Job(jobID); j != nil {
			return j
		}
		if j := s.Queue.FindRun(jobID); j != nil {
			return j
		}
		return initial
	}
	if curJob() == nil {
		return
	}
	ui.Watch(func() bool {
		_ = a.sig.revJobStatus.Get()
		return curJob().Status == domain.JobCompleted
	}, func(done, _ bool) {
		if done {
			wantRowTracks(s, curJob())
		}
	})
	c := ui.Current()
	row := ui.Row().Key(a.rowKey(jobID)).Style(
		style.Dynamic(func() style.Attr {
			if a.isPhone() {
				return style.Of(
					style.Height(queueRowPhone),
					style.Padding(10, 16),
					style.Gap(12),
					style.Align(style.Center),
					style.BorderColor(adaptiveInk.Line),
					style.BorderWidth(0, 0, 1, 0),
				)
			}
			return uikit.StQueueRow
		}),
		style.Shadow(func() []style.BoxShadow {
			_ = a.sig.revJobStatus.Get()
			j := curJob()
			if j.Status != domain.JobRunning {
				return nil
			}
			accent := AccentFor(jobPalette(j, false), a.rawTokens(c))
			return []style.BoxShadow{{X: 3, Color: accent, Inset: true}}
		}),
	).Focusable().Label(func() string {
		_ = a.sig.revJobStatus.Get()
		return curJob().Name()
	})
	a.paintRowHover(row, adaptiveInk.Track.Alpha(0.5), func() float32 {
		_ = a.sig.revJobStatus.Get()
		if curJob().Status == domain.JobRunning {
			return 3
		}
		return 0
	})
	if place != nil {
		place(row)
	}
	row.OnClick(func() {
		a.rememberDetailReturn(row, row.FocusVisible())
		a.showDetails(nil, curJob(), "row:"+jobID)
	})
	menu := func(m *ui.Menu) { a.jobMenu(m, curJob()) }
	row.ContextMenu(menu)
	row.Children(func() {
		cover := a.rowCover(func() rowCoverState {
			_ = a.jobRev(jobID)
			_ = a.sig.revJobStatus.Get()
			j := curJob()
			return rowCoverState{url: j.ArtworkURL, pal: jobPalette(j, false), color: 1, dim: 0}
		})
		a.inScreen(ScreenQueue, func() {
			a.flySourceCover(cover, "row:"+jobID, radiusInner, 1, 0, 0, style.Color{})
		})
		ui.DynamicOn(a.isPhone, func(phone bool) {
			if phone {
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Text(func() string {
						_ = a.sig.revJobStatus.Get()
						return curJob().Name()
					}).Style(uikit.StRowTitle)
					metaLine := func() string {
						_ = a.jobRev(jobID)
						_ = a.sig.revJobStatus.Get()
						j := curJob()
						parts := []string{j.By()}
						if cnt := a.jobCount(j); cnt != "" && cnt != "—" {
							parts = append(parts, cnt)
						}
						if note, _ := a.jobNote(j, true); note != "" {
							parts = append(parts, note)
						}
						return strings.Join(parts, " · ")
					}
					metaCol := func() style.Color {
						_ = a.sig.revJobStatus.Get()
						j := curJob()
						if _, col := a.jobNote(j, true); j.Status == domain.JobFailed {
							return col
						}
						return adaptiveInk.Muted
					}
					ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
						ui.DynamicOn(func() string {
							_ = a.sig.revJobStatus.Get()
							_ = a.sig.revServer.Get()
							return a.region(curJob().Storefront)
						}, func(reg string) {
							if reg != "" {
								regionTag(reg)
							}
						})
						ui.Text(metaLine).Style(uikit.StRowSub, style.TextColor(metaCol), style.Shrink(1))
					})
					ui.Show(func() bool {
						_ = a.jobRev(jobID)
						_ = a.sig.revJobStatus.Get()
						j := curJob()
						return j.Status == domain.JobRunning || j.Status == domain.JobQueued || j.Status == domain.JobFailed
					}, func() {
						widgets.ShowAlbumBar("bar-mobile", func() widgets.AlbumBar {
							_ = a.jobRev(jobID)
							_ = a.sig.revJobStatus.Get()
							j := curJob()
							pal := jobPalette(j, false)
							al, resolving := a.jobAlbum(j)
							return widgets.AlbumBar{
								Album:     al,
								Completed: adaptiveInk.OK,
								Skipped:   adaptiveInk.Skip,
								Failed:    adaptiveInk.Bad,
								Cancelled: adaptiveInk.Muted,
								Working:   AccentFor(pal, a.rawTokens(c)),
								Live:      adaptiveInk.Fg.Alpha(0.32),
								Track:     adaptiveInk.Track,
								Resolving: resolving && j.Status == domain.JobRunning,
								Still:     a.scrolling(),
								Height:    3,
							}
						})
					})
				})
				uikit.MoreIconButton("more", menu).Style(style.Width(40), style.Height(40)).Label(a.moreActionsLabel())
				return
			}
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(func() string {
					_ = a.sig.revJobStatus.Get()
					return curJob().Name()
				}).Style(uikit.StRowTitle)
				a.rowSubFn(func() string {
					_ = a.sig.revJobStatus.Get()
					return a.liveJobSubtitle(curJob())
				}, func() string {
					_ = a.sig.revJobStatus.Get()
					_ = a.sig.revServer.Get()
					return a.region(curJob().Storefront)
				})
			})
			ui.Column().Style(style.Width(220), style.Gap(6)).Children(func() {
				widgets.ShowAlbumBar("bar", func() widgets.AlbumBar {
					_ = a.jobRev(jobID)
					_ = a.sig.revJobStatus.Get()
					j := curJob()
					pal := jobPalette(j, false)
					al, resolving := a.jobAlbum(j)
					return widgets.AlbumBar{
						Album:     al,
						Completed: adaptiveInk.OK,
						Skipped:   adaptiveInk.Skip,
						Failed:    adaptiveInk.Bad,
						Cancelled: adaptiveInk.Muted,
						Working:   AccentFor(pal, a.rawTokens(c)),
						Live:      adaptiveInk.Fg.Alpha(0.32),
						Track:     adaptiveInk.Track,
						Resolving: resolving && j.Status == domain.JobRunning,
						Still:     a.scrolling(),
					}
				})
				countText := ui.NewMemo(func() string {
					_ = a.jobRev(jobID)
					_ = a.sig.revJobStatus.Get()
					return a.jobCount(curJob())
				})
				type notePair struct {
					text string
					col  style.Color
				}
				noteMemo := ui.NewMemo(func() notePair {
					_ = a.sig.revJobStatus.Get()
					j := curJob()
					note, col := a.jobNote(j, compact())
					return notePair{text: note, col: col}
				})
				ui.Row().Children(func() {
					monoFn(countText.Get, 11).Style(style.TextColor(adaptiveInk.Muted))
					ui.Spacer()
					metaTextFn(func() string {
						return noteMemo.Get().text
					}, 11).Style(style.TextColor(func() style.Color {
						return noteMemo.Get().col
					}), style.Ellipsis("…"))
				})
			})
			ui.Show(func() bool { return !compact() }, func() {
				// The column keeps its width whatever the state; the pill in it
				// is as wide as its words.
				ui.Row().Style(style.Width(pillColumn), style.Align(style.Center)).Children(func() {
					ui.DynamicOn(func() store.Phase {
						_ = a.jobRev(jobID)
						_ = a.sig.revJobStatus.Get()
						return curJob().Phase()
					}, func(_ store.Phase) {
						statusPill(curJob())
					})
				})
			})
			ui.Show(func() bool {
				_ = a.sig.revJobStatus.Get()
				if len(s.RunningJobs()) <= 1 {
					return false
				}
				st := curJob().Status
				return st == domain.JobRunning || (!compact() && st == domain.JobQueued)
			}, func() {
				ui.Show(func() bool {
					_ = a.sig.revJobStatus.Get()
					return curJob().Status == domain.JobRunning
				}, func() {
					isHero := ui.NewMemo(func() bool {
						_ = a.sig.revJobStatus.Get()
						now := s.Now()
						return now != nil && now.ID == jobID
					})
					focusLbl := func() string {
						if isHero.Get() {
							return locales.QueueFocusHeroActive()
						}
						return locales.QueueFocusHero()
					}
					b := ui.ButtonBase().Key("focus-hero-"+jobID).Label(focusLbl).Tooltip(focusLbl).Style(
						style.Width(28), style.Height(28), style.NoShrink(true),
						style.Radius(radiusControl), style.Align(style.Center), style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Background(func() style.Color {
							if isHero.Get() {
								return adaptiveInk.AccentSoft
							}
							return style.Transparent
						}),
						style.Hover(style.Background(adaptiveInk.Track)),
					).OnClick(func() {
						s.FocusNow(jobID)
						a.Sync()
					})
					b.Children(func() {
						ui.Icon(icEye).Style(style.FontSize(14), style.TextColor(func() style.Color {
							if isHero.Get() {
								return adaptiveInk.Accent
							}
							return adaptiveInk.Muted
						}))
					})
				}, func() {
					ui.Box().Style(style.Width(28), style.Height(28), style.NoShrink(true))
				})
			})
			// PopoverMenu would open only for the secondary button.
			uikit.MoreIconButton("more", menu).Label(a.moreActionsLabel())
		})
	})
}

func rowSubtitle(j *store.Job) string {
	var parts []string
	if j.ArtistName != "" || j.CuratorName != "" {
		parts = append(parts, j.By())
	}
	if kind := locales.MediaKind(j.Kind()); kind != "" {
		parts = append(parts, kind)
	}
	if j.Status == domain.JobCompleted && j.FinishedAt != nil {
		parts = append(parts, locales.QueueFinishedAt(format.Clock(*j.FinishedAt)))
	}
	return strings.Join(parts, " · ")
}

func rowCount(j *store.Job) string {
	if j.TotalItems == 0 {
		return "—"
	}
	s := fmt.Sprintf("%d/%d", j.Done(), j.TotalItems)
	if j.Status == domain.JobRunning {
		s += fmt.Sprintf(" · %d%%", j.Percent())
	}
	return s
}

// The drag preview and the in-flow row must use the same live duration.
func (a *App) liveJobSubtitle(j *store.Job) string {
	if j.IsMusicVideo() {
		_ = a.jobRev(j.ID)
		_ = a.sig.revQueue.Get()
		_ = a.recordRev(domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: j.ResourceID})
	}
	return a.jobSubtitle(j)
}

// jobNote is what the row says of j under its bar: why it failed, or its
// quality. A queued job's wait is said by its pill, or here in a compact
// row, which has none.
func (a *App) jobNote(j *store.Job, compact bool) (string, style.Color) {
	if j.IsMusicVideo() {
		_ = a.jobRev(j.ID)
		if j.Status == domain.JobRunning && compact {
			return videoStage(j), adaptiveInk.Muted
		}
		if j.Status == domain.JobCompleted {
			return a.videoFileText(a.videoRecord(j), j), adaptiveInk.Muted
		}
	}
	return rowNote(j, a.jobQualityText(j), compact)
}

func rowNote(j *store.Job, quality string, compact bool) (string, style.Color) {
	switch j.Status {
	case domain.JobQueued:
		if !compact {
			return "", adaptiveInk.Muted
		}
		return locales.QueueWaitingForWorker(), adaptiveInk.Muted
	case domain.JobFailed:
		e := store.FriendlyDownloadError(j.Error)
		if e == "" {
			e = locales.QueueFailedCount(j.FailedItems)
		}
		return e, adaptiveInk.Bad
	case domain.JobCancelled:
		return locales.QueueCancelledLower(), adaptiveInk.Muted
	}
	return quality, adaptiveInk.Muted
}

func statusPill(j *store.Job) {
	switch j.Phase() {
	case store.PhaseQueued:
		uikit.Pill(pillWait, icClock, locales.QueueStatusQueued())
	case store.PhaseResolving:
		uikit.Pill(pillRun, icSearch, locales.QueueStatusResolving())
	case store.PhaseDownloading:
		uikit.Pill(pillRun, icDown, locales.QueueStatusDownloading())
	case store.PhaseDecrypting:
		uikit.Pill(pillRun, icLock, locales.QueueStatusDecrypting())
	case store.PhaseFinishing:
		uikit.Pill(pillRun, icNote, locales.QueueStatusTagging())
	case store.PhaseDone:
		uikit.Pill(pillOK, icCheck, locales.QueueStatusDone())
	case store.PhaseFailed:
		uikit.Pill(pillBad, icCross, locales.QueueStatusFailed())
	case store.PhaseCancelled:
		uikit.Pill(pillWait, icCross, locales.QueueStatusCancelled())
	}
}

// jobMenu is what can be done with j in its state: a record's run takes
// its record's menu, a station's run its own.
func (a *App) jobMenu(m *ui.Menu, j *store.Job) { a.rowMenu(m, a.rowRecord(j), j) }

// revealDir is the folder of j's tracks on this computer, or "" when they
// are on another machine or nowhere yet.
func (a *App) revealDir(j *store.Job) string {
	if a.BrowserFiles != nil || a.Settings.Mode != mode.Standalone {
		return ""
	}
	return savedDir(j)
}

// askDelete opens the dialog that deletes j.
func (a *App) askDelete(j *store.Job) {
	a.deleting, a.deleteOpen = j, true
	a.Sync()
}

// askDeleteRun deletes what a run's page shows: a run of a record is that
// record's row in the queue, so it removes the record with its runs, as the
// row's Remove from amdl does; a run of no record goes alone.
func (a *App) askDeleteRun(j *store.Job) {
	if j.ResourceID == "" {
		a.askDelete(j)
		return
	}
	a.removing = &store.Record{Ref: domain.ResourceRef{Kind: j.ResourceKind, ID: j.ResourceID}, Name: j.Name()}
	a.removeOpen = true
	a.Sync()
}

// deleteDialog confirms a job's delete, which keeps its files.
func (a *App) deleteDialog() {
	a.ensureSignals()
	ui.Watch(a.sig.deleteOpen.Get, func(open, _ bool) {
		if !open {
			a.deleteOpen = false
			a.deleting = nil
		}
	})
	a.dialogBase(a.sig.deleteOpen, func(_, panel ui.Element) {
		j := a.deleting
		if j == nil {
			return
		}
		title := locales.QueueDeleteTitle(clip(j.Name(), 48))
		panel.Key("delete").Role(ui.RoleAlertDialog).Label(title).Style(a.dialogWidth(440))
		ui.Text(title).Style(style.FontSize(15), style.FontWeight(650), style.MaxLines(2), style.Ellipsis("…"))
		bodyEl := ui.Text(locales.QueueDeleteBody()).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.5))
		panel.DescribedBy(bodyEl)
		ui.Row().Style(style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Padding(6, 0, 0, 0)).Children(func() {
			button(buttonPlain, locales.ActionCancel(), nil).OnClick(func() {
				a.deleteOpen = false
				a.deleting = nil
				a.Sync()
			})
			button(buttonPrimary, locales.ActionDelete(), nil).Style(style.Background(adaptiveInk.Bad)).OnClick(func() {
				a.Store.Delete(j.ID)
				a.deleteOpen = false
				a.deleting = nil
				a.Sync()
			})
		})
	})
}

// cancelWord is what stopping a run is called: Pause for a record's run,
// which pauses the record, Cancel for a station's.
func cancelWord(j *store.Job) string {
	if j.ResourceID != "" {
		return locales.ActionPause()
	}
	return locales.ActionCancel()
}

// retryWord is what starting a stopped run again is called: Resume for a
// record's cancelled run, which its pause cancelled, else Retry.
func retryWord(j *store.Job) string {
	if j.ResourceID != "" && j.Status == domain.JobCancelled {
		return locales.ActionResume()
	}
	return locales.ActionRetry()
}

// Each count keeps the room of two digits, so a count going from 9 to 10
// moves no tab; reactive labels keep the sliding pill mounted across
// live count changes.
func queueTabRoom(n int) string {
	if n >= 100 {
		return fmt.Sprint(n)
	}
	return "00"
}

// queuePhoneTabs renders the 4 Queue filter tabs with tighter horizontal
// segment padding so all 4 fit cleanly inside a 360–390 DIP phone header.
func (a *App) queuePhoneTabs(key string, selected *ui.Signal[int], labels []func() string, colors func(int) style.Color) {
	parts := ui.SegmentedBase(selected)
	track := parts.Group.Key(key).Style(
		style.Height(38), style.Padding(3), style.Gap(2),
		style.Radius(radiusFull), style.Background(adaptiveInk.Wash), style.Align(style.Center),
	)
	segs := make([]ui.Element, len(labels))
	still := uikit.SegmentSelection(track, selected, segs, labels, uikit.SegmentSlide)
	selIdx := ui.NewSelector(selected)
	track.Children(func() {
		for i, lFn := range labels {
			idx := i
			labelFn := lFn
			isSel := func() bool { return selIdx.Is(idx) }
			seg := parts.Segment().Style(
				style.Height(32), style.Padding(0, 11), style.Radius(radiusFull),
				style.Align(style.Center), style.Cursor(style.CursorPointer),
				style.When(func() bool { return isSel() && still() }, style.Background(adaptiveInk.Pill)),
			)
			segs[idx] = seg
			targetInk := func() style.Color {
				if isSel() && still() {
					return adaptiveInk.PillInk
				}
				if colors != nil {
					if col := colors(idx); col.A > 0 {
						return col
					}
				}
				return adaptiveInk.Muted
			}
			seg.Children(func() {
				ui.Text(labelFn).Style(style.FontSize(12.5), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true), style.TextColor(targetInk))
			})
		}
	})
}
