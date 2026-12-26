package ui

import (
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	playerui "amdl/apps/desktop/internal/ui/player"
	settingsui "amdl/apps/desktop/internal/ui/settings"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/format"
)

// Resolve the common faces after first paint. Shape whole labels with the
// same wrap options and ink as the destination. Both are cache keys.
type pageLabel struct {
	text  string
	attrs s.Attr
	ink   s.Color
}

func (a *App) primePageText(c *ui.Context) {
	var bgDone *atomic.Bool
	if runtime.GOOS == "linux" {
		bgDone = a.primeQueueOnShow(c)
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" || runtime.GOOS == "windows" || runtime.GOOS == "js" {
		// Early navigation or scrolling can interrupt prewarming on Pango,
		// Core Text, DirectWrite, and Canvas 2D. Keep the queue cursor across
		// pauses so prewarming resumes where it left off instead of restarting.
		state := &pageLabelState{bgDone: bgDone}
		ui.Effect(func() {
			prepGPU := runtime.GOOS == "linux" && c.PreparingGPU()
			// While Linux Vulkan is still initializing on Home, warm only the
			// first few CPU-side Queue scaled-font seeds (which survive GPU
			// takeover inside text.System) so an immediate click on Queue never
			// pays cold FreeType/Cairo face creation on frame 1.
			if prepGPU && (a.sig.screen.Get() != ScreenHome || state.swSeedsDone) {
				return
			}
			if !state.done && !c.WindowHidden().Get() && !a.scrolling() && a.sig.screen.Get() != ScreenSetup {
				a.preparePageLabels(c, state, prepGPU)
			}
		})
		return
	}
	a.preparePageLabels(c, &pageLabelState{}, false)
}

type pageLabelState struct {
	pending     []pageLabel
	bgDone      *atomic.Bool
	initialized bool
	swSeedsDone bool
	queueDone   bool
	done        bool
	running     bool
}

// Under Linux, cold Fontconfig lookups (FcFontSort) can block the UI thread
// for >15ms on first search or navigation. Warm the compact static list of
// core Queue, Detail, Home/Search/Omnibox/Tile, and Settings Pango font
// descriptions in the background (continuing after Vulkan is ready), pausing
// during screen switches and active scrolling so it never contends with
// interactive frames on text.System.mu.
func (a *App) primeQueueOnShow(c *ui.Context) *atomic.Bool {
	// ui.Shape warms the shared text system. Testers and Recorders own
	// private ones, so only preparePageLabels can warm their actual fonts.
	if mygo.CurrentWindow() == nil {
		return nil
	}
	return a.warmQueueFaces(c)
}

func (a *App) warmQueueFaces(c *ui.Context) *atomic.Bool {
	var started bool
	var stop, bgDone, scrolling atomic.Bool
	var pauseUntil atomic.Int64
	ui.OnCleanup(func() { stop.Store(true) })
	ui.Effect(func() {
		if c.WindowHidden().Get() {
			stop.Store(true)
		}
	})
	firstScreen := true
	ui.Effect(func() {
		_ = a.sig.screen.Get()
		if firstScreen {
			firstScreen = false
			return
		}
		pauseUntil.Store(time.Now().Add(25 * time.Millisecond).UnixNano())
	})
	ui.Effect(func() {
		isScrolling := a.scrolling()
		scrolling.Store(isScrolling)
		if isScrolling {
			pauseUntil.Store(time.Now().Add(25 * time.Millisecond).UnixNano())
		}
	})
	ui.AfterFrame(func() {
		if started {
			return
		}
		started = true
		if c.WindowHidden().Peek() {
			bgDone.Store(true)
			return
		}
		family := c.Theme().Font
		// Queue faces first, followed by Detail, Home/Search/Omnibox/Tile,
		// and Settings faces (including CJK weight-700 display variants for
		// Latin UI locales displaying CJK queries such as "迷跡波").
		attrs := [...]s.Attr{
			// Queue
			s.Of(s.FontSize(12.5), s.FontWeight(650)),
			uikit.StPillText,
			uikit.DisplayStyle(heroTitle),
			s.FontSize(heroBy),
			uikit.TagTextStyle(),
			uikit.SegmentLabel,
			s.FontSize(12),
			s.Of(s.FontSize(12.5), s.FontWeight(500)),
			uikit.DisplayStyle(22),
			s.Of(uikit.DisplayStyle(52), s.FontFeatures("tnum")),
			uikit.DisplayStyle(20),
			displayTextStyle(20, true),
			uikit.MetaStyle(11),
			uikit.StRowTitle,
			// Album detail
			uikit.DisplayStyle(36),
			uikit.DisplayStyle(31),
			displayTextStyle(31, true),
			s.Of(uikit.MetaStyle(22), s.FontWeight(600)),
			uikit.MetaStyle(12),
			s.Of(s.FontSize(12), s.FontWeight(600), s.FontFeatures("tnum")),
			s.Of(s.FontSize(heroArtist)),
			s.Of(uikit.MetaStyle(14)),
			// Home / Search / Omnibox / Tile / Settings
			s.Of(s.FontSize(22), s.FontWeight(500)),
			s.Of(s.FontSize(13.5), s.FontWeight(500)),
			s.Of(s.FontSize(13), s.FontWeight(600)),
			s.Of(s.FontSize(13), s.FontWeight(500)),
			uikit.DisplayStyle(18),
			displayTextStyle(18, true),
			uikit.DisplayStyle(26),
			displayTextStyle(26, true),
			uikit.DisplayStyle(30),
			s.Of(s.FontSize(15), s.FontWeight(650)),
			s.Of(s.FontSize(16), s.FontWeight(650)),
			s.Of(s.FontSize(11.5), s.FontWeight(600)),
			s.Of(s.Font(MonoFont), s.FontSize(12)),
		}
		fonts := make([]ui.Font, 0, len(attrs))
		for _, attr := range attrs {
			st := s.Resolve(attr)
			name := st.Font()
			if name == "" {
				name = family
			}
			f := ui.Font{
				Family: name, Size: st.FontSize(),
				Weight: int(st.FontWeight()), Features: st.FontFeatures(),
			}
			if !slices.Contains(fonts, f) {
				fonts = append(fonts, f)
			}
		}
		sample := locales.NavQueue() + " 0123456789 Aa 迷跡波 アあ"
		go func() {
			defer bgDone.Store(true)
			for _, font := range fonts {
				for {
					if stop.Load() {
						return
					}
					if scrolling.Load() {
						time.Sleep(5 * time.Millisecond)
						continue
					}
					rem := pauseUntil.Load() - time.Now().UnixNano()
					if rem <= 0 {
						break
					}
					time.Sleep(min(time.Duration(rem), 5*time.Millisecond))
				}
				if stop.Load() {
					return
				}
				ui.Shape(sample, font)
				runtime.Gosched()
			}
		}()
	})
	return &bgDone
}

func (a *App) preparePageLabels(c *ui.Context, state *pageLabelState, swOnly bool) {
	if state.done || state.running {
		return
	}
	state.running = true
	ui.OnCleanup(func() { state.running = false })
	start := a.Screen
	skipFrames := 2
	if swOnly {
		skipFrames = 0
	} else if !state.initialized && start == ScreenHome {
		skipFrames = 1
	}
	swBudget := 16
	deferQueue := 8
	bgWait := 12
	ui.OnFrame(func(ui.Frame) (again bool) {
		defer func() {
			if !again {
				state.running = false
			}
		}()
		if c.WindowHidden().Peek() || start != a.Screen || a.scrolling() {
			return false
		}
		// Never stack prewarming onto Queue's initial data-arrival mount frame,
		// bounded so an idle or disconnected queue still drains cleanly.
		if a.Screen == ScreenQueue && deferQueue > 0 && a.Store != nil && a.Store.Queue.List(store.Tab(a.Tab)).Status == store.SearchLoading {
			deferQueue--
			return true
		}
		if skipFrames > 0 {
			skipFrames--
			return true
		}
		// On Linux post-GPU startup, give the background Fontconfig warmer a
		// bounded head start so preparePageLabels rarely contends on
		// text.System.mu or hits a cold FcFontSort on the UI thread, while
		// still draining cleanly under tight synchronous frame loops.
		if !swOnly && bgWait > 0 && state.bgDone != nil && !state.bgDone.Load() {
			bgWait--
			return true
		}
		if !state.initialized {
			state.initialized = true
			state.pending = a.pageLabels(c)
			if swOnly && a.Store != nil && a.Store.Loaded {
				if ql := a.queueLabels(c); len(ql) > 0 {
					state.queueDone = true
					// Place live Queue labels right after the 10 Queue scaled-font
					// seeds so their glyphs rasterize before an early Queue click.
					cut := min(10, len(state.pending))
					merged := make([]pageLabel, 0, len(state.pending)+len(ql))
					merged = append(merged, state.pending[:cut]...)
					merged = append(merged, ql...)
					merged = append(merged, state.pending[cut:]...)
					state.pending = merged
				}
			}
		}
		t := time.Now()
		budget := 1200 * time.Microsecond
		maxCount := 4
		if swOnly {
			// Home frames 2–3 are otherwise ~0.5ms; spend up to 6ms warming the
			// Queue Cairo scaled fonts + common Queue glyphs before an early
			// click can land.
			budget = 6000 * time.Microsecond
			maxCount = 16
		} else if runtime.GOOS == "js" {
			// Drain Settings, Queue, and Spatial glyph warming cleanly during
			// idle frames while staying strictly under 4ms.
			budget = 1500 * time.Microsecond
			maxCount = 4
		} else if runtime.GOOS == "linux" {
			// Keep post-GPU Linux warming gentle so anim frames stay < 4ms.
			budget = 800 * time.Microsecond
			maxCount = 2
		}
		for count := 1; ; count++ {
			if swOnly && swBudget <= 0 {
				state.swSeedsDone = true
				return false
			}
			if len(state.pending) == 0 {
				if swOnly {
					state.swSeedsDone = true
					return false
				}
				if !state.queueDone {
					state.queueDone = true
					state.pending = a.queueLabels(c)
					if len(state.pending) > 0 {
						continue
					}
				}
				state.done = true
				state.pending = nil
				return false
			}
			hint := state.pending[0]
			state.pending = state.pending[1:]
			if swOnly {
				swBudget--
			}
			if len(hint.text) == 0 || len(hint.text) > 256 {
				continue
			}
			l := c.ShapeText(hint.text, hint.attrs, 0)
			c.PrepareText(l, hint.ink)
			// A cold platform font match can take the whole allowance by
			// itself. Leave the rest of this frame for the current page.
			if count >= maxCount || time.Since(t) >= budget {
				return true
			}
		}
	})
}

func (a *App) pageLabels(c *ui.Context) []pageLabel {
	fg, muted := adaptiveInk.Fg, adaptiveInk.Muted
	const digits = "0123456789"
	single := func(size float32, weight s.Weight) s.Attr {
		return s.Of(s.FontSize(size), s.FontWeight(weight), s.SingleLine(true))
	}
	heading := func(size float32) s.Attr { return s.Of(uikit.DisplayStyle(size), s.SingleLine(true)) }
	page := single(13, 500)
	card := s.Of(single(13, 600), s.Ellipsis("…"))
	chip := s.Of(uikit.MetaStyle(11), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"))
	unit := single(30*.44, 600)
	foot := s.Of(uikit.StRowSub, s.FontFeatures("tnum"))
	var labels []pageLabel
	if runtime.GOOS == "linux" {
		// Warm Queue & Detail scaled fonts first (cairo_scaled_font_create for
		// BOTH primary Latin and CJK/Kana fallback faces) before Settings so
		// an early click on Queue/Detail hits warm glyphs.
		const swSeed = "0123456789 AaEeIiOoUu·/-队ア"
		labels = append(labels,
			pageLabel{swSeed, uikit.DisplayStyle(heroTitle), fg},
			pageLabel{swSeed, s.FontSize(heroBy), muted},
			pageLabel{swSeed, uikit.StPillText, muted},
			pageLabel{swSeed, uikit.StRowTitle, fg},
			pageLabel{swSeed, uikit.StRowSub, muted},
			pageLabel{"0123456789.", s.Of(uikit.DisplayStyle(52), s.FontFeatures("tnum")), fg},
			pageLabel{"MBGBKB", uikit.DisplayStyle(20), fg},
			pageLabel{"0123456789 ALACFLC/·:", uikit.MetaStyle(11), muted},
			pageLabel{swSeed, uikit.SegmentLabel, fg},
			pageLabel{locales.ActionDetails() + " " + locales.NavQueue(), s.Of(s.FontSize(12.5), s.FontWeight(650)), fg},
		)
	}
	labels = append(labels,
		pageLabel{locales.NavLibrary(), uikit.DisplayStyle(22), fg},
		pageLabel{locales.NavQueue(), heading(22), fg},
		pageLabel{locales.QueueTabAll(), uikit.SegmentLabel, fg},
		pageLabel{locales.QueueNewestFirst(), s.FontSize(12), muted},
		pageLabel{locales.ActionClear(), single(12.5, 500), muted},
		pageLabel{locales.NavSettings(), s.Of(s.FontSize(16), s.FontWeight(650)), fg},
		pageLabel{locales.SettingsNavStatus(), single(13, 600), fg},
		pageLabel{locales.SettingsNavStatus(), heading(20), fg},
		pageLabel{locales.StatusNeedsLook(), s.Of(heading(30), s.Ellipsis("…")), fg},
		pageLabel{locales.StatusSignedOut(), s.Of(heading(30), s.Ellipsis("…")), fg},
		pageLabel{locales.StatusLogInToDecrypt(), foot, muted},
		pageLabel{locales.SettingsLogsNoErrors(), uikit.DisplayStyle(26), fg},
		pageLabel{locales.ActivityFinished(), uikit.StPillText, muted},
		pageLabel{locales.RecordStatusNotDownloaded(), uikit.StPillText, muted},
		pageLabel{digits, s.Of(uikit.MetaStyle(11), s.SingleLine(true)), muted},
		pageLabel{digits, chip, muted},
		pageLabel{locales.StatusAllGood(), s.Of(heading(30), s.Ellipsis("…")), fg},
		pageLabel{locales.StatusOff(), uikit.DisplayStyle(26), fg},
		pageLabel{locales.StatusNoHooks(), s.Of(heading(26), s.Ellipsis("…")), fg},
		pageLabel{locales.ActionDetails(), single(12.5, 650), fg},
		pageLabel{digits, heading(30), fg},
		pageLabel{digits, foot, muted},
		pageLabel{locales.SettingsTracksUnit(0), unit, muted},
	)
	if runtime.GOOS == "js" || runtime.GOOS == "linux" {
		// The same short captions recur on most boards, even before the
		// first server response tells us the values next to them.
		for _, v := range []string{locales.StatusQueueDepth(0, 0), locales.StatusIntervalMin(0), locales.StatusEngineRemote(), locales.StatusEngineNative(), locales.SettingsLogs24h()} {
			labels = append(labels, pageLabel{v, chip, muted})
		}
		for _, v := range []string{locales.StatusAllAnswerUptime(uptime(0)), locales.StatusDownloadPool(0), locales.StatusNoLibrarySync(), locales.StatusDays(store.StatsDays) + " · " + locales.StatusWritten(""), locales.StatusUsed("", 0), locales.SettingsLogsNoSay()} {
			labels = append(labels, pageLabel{v, foot, muted})
		}
		for _, v := range []string{locales.StatusOfBusy(0), locales.PanelFreeUnit("")} {
			labels = append(labels, pageLabel{v, unit, muted})
		}
		for _, v := range []string{locales.ActionTest(), locales.ActionTesting()} {
			labels = append(labels, pageLabel{v, single(12.5, 500), fg})
		}
	}
	for _, g := range settingsNav {
		if g.Title != nil {
			labels = append(labels, pageLabel{g.Title(), single(11.5, 600), muted})
		}
		for _, p := range g.Pages {
			if p.Id == "" || !a.showSettingsPage(p) {
				continue
			}
			labels = append(labels, pageLabel{p.Label(), page, muted})
			if slices.Contains(statusBoardOrder, p.Id) {
				labels = append(labels, pageLabel{p.Label(), card, fg})
			}
			switch p.Id {
			case "account", "library_sync", "quality":
				labels = append(labels, pageLabel{p.Label(), heading(20), fg})
				for _, f := range settingsui.FieldsOf(p.Id) {
					labels = append(labels, pageLabel{f.Label(), s.Of(s.FontSize(13), s.FontWeight(600)), fg}, pageLabel{f.Help(), uikit.StRowSub, muted})
				}
			case "files":
				if c.Size().Peek().Height >= 950 || runtime.GOOS == "js" {
					labels = append(labels, pageLabel{p.Label(), heading(20), fg})
					for _, f := range settingsui.FieldsOf(p.Id) {
						labels = append(labels, pageLabel{f.Label(), s.Of(s.FontSize(13), s.FontWeight(600)), fg}, pageLabel{f.Help(), uikit.StRowSub, muted})
					}
				}
			default:
				if runtime.GOOS == "js" {
					// Prewarm lower Settings section headings on Canvas2D so
					// scrolling past the first viewport never hits cold CJK faces.
					labels = append(labels, pageLabel{p.Label(), heading(20), fg})
				}
			}
		}
	}
	// Exercise Latin, Han and Kana fallback faces in the same idle slices.
	labels = append(labels,
		pageLabel{locales.SearchGroupAlbums() + " 曲アA", heading(20), fg},
		pageLabel{locales.SearchGroupSongs(), uikit.SegmentLabel, fg},
		pageLabel{locales.BrowserFilesTitle() + " 存アA", single(13, 600), fg},
		pageLabel{locales.SettingsNavRules() + " 規アA", heading(20), fg},
		pageLabel{locales.PlayerSpatial() + " 音アA", playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialFront(), s.Of(s.FontSize(11.5), s.FontWeight(650)), playerui.DeckWhite},
		// Spatial Tuning popover & channel-ribbon seeds (exact player_spatial.go styles).
		pageLabel{locales.PlayerSpatialControls(), playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialHeadModel(), playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialHeadTrack(), playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialTour(), playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialWalk(), playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialReset(), playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialFocus(), playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialHeight(), playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialRoom(), playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialDynamics(), playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialRoomDry() + locales.PlayerSpatialRoomNear() + locales.PlayerSpatialRoomMid() + locales.PlayerSpatialRoomFar(), playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialOrbit(), playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialFirstPerson(), playerui.DeckSegLabelSty, playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialMuteAll(), s.Of(s.FontSize(11.5), s.FontWeight(600), s.SingleLine(true)), playerui.DeckMuted},
		pageLabel{locales.PlayerSpatialRestoreAll(), s.Of(s.FontSize(11.5), s.FontWeight(600), s.SingleLine(true)), playerui.DeckMuted},
		pageLabel{"0123456789%×°.", s.Of(s.FontSize(11.5), s.FontFeatures("tnum"), s.SingleLine(true)), playerui.DeckMuted},
		pageLabel{"LRCFESB0123456789", s.Of(s.FontSize(10.5), s.FontWeight(650), s.FontFeatures("tnum"), s.SingleLine(true)), playerui.DeckWhite},
		pageLabel{"H0123456789", s.Of(s.FontSize(12), s.FontWeight(700), s.FontFeatures("tnum"), s.SingleLine(true)), playerui.DeckWhite},
		pageLabel{locales.PlayerSpatialHint(), s.Of(s.FontSize(10.5), s.LineHeight(1.35)), playerui.DeckMuted},
	)
	// Seed Player queue & lyric faces after Settings nav/first-screen labels
	// so early Settings entry stays warm while Player resolves during idle.
	labels = append(labels,
		pageLabel{"0123456789:", uikit.MonoStyle(17 * .8), playerui.DeckMuted},
		pageLabel{"0A ア", single(17, 600), playerui.DeckWhite},
		pageLabel{locales.NavQueue() + " 0A", s.Of(s.FontSize(17*1.35), s.FontWeight(700), s.SingleLine(true)), playerui.DeckWhite},
		pageLabel{"0A", s.Of(s.FontSize(17*.84), s.SingleLine(true)), playerui.DeckMuted},
	)
	if sz := c.Size().Peek(); sz.Width > 0 && sz.Height > 0 {
		margin := max(sz.Width*.086, (sz.Width-1460)/2)
		headerH := max(float32(52), c.TitleBar().Peek().Height)
		colW := max(240, min(550, sz.Width*.32, (sz.Height-headerH-60-115)/1.18))
		paneW := sz.Width - margin - (margin + colW + min(sz.Width*.083, 142))
		paneH := sz.Height - headerH - 60
		if paneW > 50 && paneH > 50 {
			lfont := min(40, max(21, min(paneW*.055, paneH*.045)))
			fontAttr := s.Attr{}
			if uitheme.ActiveUIFont != "" {
				fontAttr = s.Font(uitheme.ActiveUIFont)
			}
			// Include Han + Latin + Kana so Canvas2D and Pango resolve both
			// primary and CJK fallback faces at the exact lyric size while idle.
			lyricSeed := locales.NavQueue() + " A0 ア"
			labels = append(labels,
				pageLabel{lyricSeed, s.Of(fontAttr, s.FontSize(lfont), s.FontWeight(750), s.LineHeight(1.32)), playerui.DeckWhite},
				pageLabel{lyricSeed, s.Of(fontAttr, s.FontSize(lfont*.55), s.FontWeight(600), s.LineHeight(1.34)), playerui.DeckWhite},
			)
		}
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "js" {
		// Resolve Pango / Canvas2D fallback faces (including Album Detail,
		// Settings mono/section labels, and Kana) inside the budgeted
		// preparePageLabels loop rather than paying cold shaping during scroll
		// or flight opening frames.
		const seed = "0123456789 Aアあ"
		labels = append(labels,
			pageLabel{digits, uikit.DisplayStyle(heroTitle), fg},
			pageLabel{digits, s.FontSize(heroBy), muted},
			pageLabel{digits, uikit.StPillText, muted},
			pageLabel{seed, uikit.DisplayStyle(44), fg},
			pageLabel{seed, uikit.DisplayStyle(36), fg},
			pageLabel{seed, uikit.DisplayStyle(32), fg},
			pageLabel{seed, uikit.DisplayStyle(31), fg},
			pageLabel{seed, uikit.DisplayStyle(28), fg},
			pageLabel{seed, s.Of(uikit.MetaStyle(22), s.FontWeight(600)), fg},
			pageLabel{seed, s.Of(s.FontSize(heroArtist)), fg},
			pageLabel{seed, s.Of(uikit.MetaStyle(14)), muted},
			pageLabel{seed, uikit.MetaStyle(12), muted},
			pageLabel{seed, s.Of(s.FontSize(14), s.FontWeight(650)), fg},
			pageLabel{seed, s.Of(s.FontSize(15), s.FontWeight(650)), fg},
			pageLabel{seed, s.Of(s.FontSize(12), s.FontWeight(600), s.FontFeatures("tnum")), fg},
			pageLabel{seed, s.Of(s.FontSize(12), s.FontFeatures("tnum")), muted},
			pageLabel{seed, s.Of(s.Font(MonoFont), s.FontSize(12)), muted},
			pageLabel{seed, s.Of(s.Font(MonoFont), s.FontSize(11.5)), muted},
			pageLabel{seed, uikit.StRowTitle, fg},
			pageLabel{seed, uikit.StRowSub, muted},
		)
	}
	return labels
}

// Sample only the first screen of the local feed. Finished jobs and the
// merged queue history can be entirely different lists. Do not open a tab,
// advance a cursor, or retain the queue after this pass.
func (a *App) queueLabels(c *ui.Context) []pageLabel {
	if a.Store == nil || !a.Store.Loaded {
		return nil
	}
	fg, muted := adaptiveInk.Fg, adaptiveInk.Muted
	labels := make([]pageLabel, 0, 48)
	for i, label := range []func(string) string{locales.QueueTabActive, locales.QueueTabDone, locales.QueueTabFailed} {
		n := a.Store.QueueCount(store.TabActive + store.Tab(i))
		labels = append(labels, pageLabel{label(strconv.Itoa(n)), uikit.SegmentLabel, muted})
		if n < 100 {
			labels = append(labels, pageLabel{label(queueTabRoom(n)), uikit.SegmentLabel, muted})
		}
	}
	if j := a.heroJob(); j != nil {
		colors := heroColorsFor(jobPalette(j, false), a.rawTokens(c))
		size := float32(heroTitle)
		if a.heroCompact() {
			size = heroTitleCompact
		}
		heroTitleText := a.heroDisplayName(j)
		labels = append(labels, pageLabel{heroTitleText, displayStyleFor(heroTitleText, size), colors.title}, pageLabel{j.By(), s.Of(s.FontSize(heroBy), s.SingleLine(true), s.Ellipsis("…")), colors.meta})
		tag := s.Of(uikit.TagTextStyle(), s.SingleLine(true))
		if q := jobQuality(j); q != "" {
			labels = append(labels, pageLabel{q, tag, colors.meta})
		}
		if n := a.heroTrackCount(j); n > 0 {
			labels = append(labels, pageLabel{locales.CountTracks(n), tag, colors.meta})
		}
		if j.FinishedAt != nil && j.Bytes() > 0 {
			num, unit, _ := strings.Cut(format.Bytes(j.Bytes()), " ")
			labels = append(labels, pageLabel{num, s.Of(uikit.DisplayStyle(52), s.LetterSpacing(-1.5), s.FontFeatures("tnum")), colors.title}, pageLabel{unit, s.Of(s.FontSize(20), s.FontWeight(700)), colors.meta})
		}
		if size == heroTitle && len(j.Name()) <= 256 && runtime.GOOS != "windows" {
			page := a.pageWidth()
			d := pageHero(page, false)
			labels = append(labels, pageLabel{j.Name(), displayStyleFor(j.Name(), d.titleFor(j.Name())), fg})
		}
		if j.FinishedAt != nil {
			text, st := latestKicker(j), uikit.StLabelCJK
			if !isCJK() {
				text, st = strings.ToUpper(text), uikit.StLabelLatin
			}
			labels = append(labels, pageLabel{text, st, colors.label})
		}
	}
	tab := store.Tab(a.Tab)
	if tab < store.TabAll || tab > store.TabFailed {
		return labels
	}
	rows, _ := a.Store.QueueRows(tab)
	for _, r := range rows[:min(9, len(rows))] {
		var name, sub string
		switch {
		case r.Record != nil:
			name, sub = uikit.RecordName(*r.Record), a.recordSub(r.Record)
			if r.Record.TracksWanted > 0 {
				count := strconv.Itoa(r.Record.TracksDone) + "/" + strconv.Itoa(r.Record.TracksWanted)
				labels = append(labels, pageLabel{count, uikit.MonoStyle(11), muted})
			}
		case r.Run != nil:
			name, sub = r.Run.Name(), a.jobSubtitle(r.Run)
		default:
			continue
		}
		labels = append(labels, pageLabel{name, uikit.StRowTitle, fg}, pageLabel{sub, uikit.StRowSub, muted})
	}
	return labels
}
