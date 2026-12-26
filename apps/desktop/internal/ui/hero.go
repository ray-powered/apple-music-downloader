package ui

import (
	"runtime"
	"time"
	"unicode/utf8"
	"weak"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/ui/uikit"
)

// heroLayout is the head of the album screen: the cover's side, the
// title's size on one line and on two (title2), the room above and
// between, and the width of the column beside the cover.
type heroLayout struct {
	cover, title, title2, top, gap float32
	width                          float32
	compact                        bool
}

// pageHero is the head's layout on a page width wide: compact, keeping
// room for the tracks under a smaller head, exactly when the queue's hero
// is (App.heroCompact), so a title flying from the one to the other keeps
// its scale. The cover is as tall as the column beside it with a title of
// two lines, so that its top and bottom are the column's whatever the
// title.
func pageHero(page float32, compact bool) heroLayout {
	l := heroLayout{cover: pageCover, title: 52, title2: 36, top: 26, gap: 32}
	if compact {
		l = heroLayout{cover: 216, title: 34, title2: 26, top: 12, gap: 24, compact: true}
	}
	l.width = page - 2*heroPad - l.cover - l.gap
	return l
}

// heroPad is the room left and right of the head, and heroBottom under
// it; pageCover is the head's cover at its largest.
const heroPad, heroBottom, pageCover = 32, 22, 248

// height is the head's: its column never runs taller than the cover
// (titleSize).
func (l heroLayout) height() float32 { return l.top + l.cover + heroBottom }

// heroArtist is the size of the head's artists; heroColGap is the minimum gap
// between the top block and the bottom band (SpaceBetween expands it whenever
// the column has room); heroTopGap separates kicker, title, and artist rows.
const heroArtist, heroColGap, heroTopGap = 17, 8, 12

// titleFor is the title's size on one line: smaller as a title runs
// longer.
func (l heroLayout) titleFor(title string) float32 {
	switch n := utf8.RuneCountInString(title); {
	case n > 48:
		return l.title * 0.7
	case n > 26:
		return l.title * 0.84
	}
	return l.title
}

func (l heroLayout) artistHeight(c *ui.Context, artist string) float32 {
	if artist == "" {
		artist = "A"
	}
	return max(float32(24), c.ShapeText(artist, style.Of(style.FontSize(heroArtist), style.SingleLine(true)), 0).Height)
}

// The queue prewarms the same measurements before collectionHero mounts.
// MyGo performs both on the UI thread. Keep only a bounded set of scalar
// results, without retaining the window or its text layouts.
type heroMetricsKey struct {
	window                weak.Pointer[ui.Context]
	locale, font, display string
	scale, zoom           float32
	compact               bool
}

type heroTitleKey struct {
	heroMetricsKey
	title, artist string
	width         float32
}

type heroTitleResult struct {
	size    float32
	wrapped string
}

var heroTitles = make(map[heroTitleKey]heroTitleResult)
var heroBudgets = make(map[heroMetricsKey]float32)

func (l heroLayout) metricsKey(c *ui.Context) heroMetricsKey {
	return heroMetricsKey{weak.Make(c), c.Locale(), c.Theme().Font, activeUIFont, c.Scale().Get(), c.Zoom(), l.compact}
}

const statUnitSize = 14

// The stats row uses a fixed line box to align numeric and CJK values.
func (l heroLayout) statMetrics() (size, lineHeight float32) {
	size = 22
	if l.compact {
		size = 18
	}
	return size, size * 1.32
}

// pageBand aligns the value and its smaller unit by baseline. Even with
// equal line heights, the offset between their boxes adds to the row height.
func (l heroLayout) statRowHeight(c *ui.Context) float32 {
	size, lineH := l.statMetrics()
	fixed := style.FixedLineHeight(lineH)
	value := c.ShapeText("1.1", style.Of(uikit.MetaStyle(size), style.FontWeight(600), fixed), 0)
	unit := c.ShapeText(" GB", style.Of(uikit.MetaStyle(statUnitSize), fixed), 0)
	if len(value.Lines) == 0 || len(unit.Lines) == 0 {
		return lineH
	}
	v, u := value.Lines[0].Baseline, unit.Lines[0].Baseline
	return lineH + max(v, u) - min(v, u)
}

// titleHeightBudget returns the vertical room available for the title inside
// l.cover after the kicker, artist/tag row, stats band and progress bar.
func (l heroLayout) titleHeightBudget(c *ui.Context, artist string) float32 {
	// Artist fallback fonts can change the row height even in one locale.
	artistH := l.artistHeight(c, artist)
	key := l.metricsKey(c)
	if h, ok := heroBudgets[key]; ok {
		return h - artistH
	}
	kickerH := c.ShapeText("ALBUM", style.Of(style.FontSize(11), style.FontWeight(600), style.LetterSpacing(0.77)), 0).Height
	statValH := l.statRowHeight(c)
	progTextH := c.ShapeText("40 / 40", style.Of(uikit.MetaStyle(12), style.SingleLine(true)), 0).Height
	bandH := (kickerH + 2 + statValH) + 12 + (8 + 5 + progTextH)
	fixedH := kickerH + heroTopGap + heroTopGap + heroColGap + bandH
	if len(heroBudgets) >= 16 {
		clear(heroBudgets)
	}
	heroBudgets[key] = l.cover - fixedH
	return heroBudgets[key] - artistH
}

func (l heroLayout) titleSizeForWidth(c *ui.Context, title string) float32 {
	size := l.titleFor(title)
	if size > l.title2 && l.width > 0 {
		// Probe at the already-common two-line size first so long titles that
		// clearly wrap never trigger a cold font load at the single-line size.
		w2 := c.ShapeText(title, displayStyleFor(title, l.title2), 0).Width
		if w2*(size/l.title2) > l.width*1.05 {
			return l.title2
		}
	}
	if c.ShapeText(title, displayStyleFor(title, size), 0).Width > l.width {
		size = min(size, l.title2)
	}
	return size
}

// titleSize measures in the same window and font as the painted title.
// Reuse the final wrap instead of shaping it again on the click that
// opens this page. Only shrink to fit the actual two-line height budget.
func (l heroLayout) titleSize(c *ui.Context, title, artist string) (float32, string) {
	key := heroTitleKey{l.metricsKey(c), title, artist, l.width}
	if result, ok := heroTitles[key]; ok {
		return result.size, result.wrapped
	}
	size, wrapped := l.measureTitle(c, title, artist)
	if len(heroTitles) >= 64 {
		clear(heroTitles)
	}
	heroTitles[key] = heroTitleResult{size, wrapped}
	return size, wrapped
}

func (l heroLayout) measureTitle(c *ui.Context, title, artist string) (float32, string) {
	size := l.titleSizeForWidth(c, title)
	budget := l.titleHeightBudget(c, artist)
	minSize := float32(20)
	if l.compact {
		minSize = 16
	}
	for i := 0; ; i++ {
		wrapped := textmorph.TitleBreakWith(c, title, size, l.width)
		if budget <= 0 || l.width <= 0 || size <= minSize || i == 4 {
			return size, wrapped
		}
		st := style.Of(displayStyleFor(title, size), style.MaxLines(2), style.Ellipsis("…"))
		h := c.ShapeText(wrapped, st, l.width).Height
		if h <= budget {
			return size, wrapped
		}
		next := max(minSize, float32(int(size*(budget/h)-0.5)))
		if next >= size {
			next = max(minSize, float32(int(size))-1)
		}
		size = next
	}
}

// heroSpec is what one page puts in the head: the cover drawn at the
// layout's side, the label over the title, the title, the artists, the
// tags after them, the quality's first, gilt when hi, and the rest from
// tags, and what the page says under them (band). Its buttons are in the
// title bar (pageActions).
type heroSpec struct {
	kicker, title string
	byline        artistByline
	quality       string
	hi            bool
	hints         []string
	alacBadge     string
	alacWarn      bool
	fallbackBadge string
	fallbackWarn  bool
	explicit      bool
	colors        heroColors
	live          *heroColorsLive
}

// collectionHero is the head of the album screen: the cover, then the
// label, title and artists at the cover's top and the page's band at its
// bottom, the column as tall as the cover whatever the title
// (heroLayout.titleSize). The cover flies in from what the page opened
// from (flyPage, as the cover places itself), the label swaps with its
// match (flyLabel), the title and artists morph (flyText), and the quality
// tag as one box (flyTags); the band rises in.
//
// spec is read reactively inside targeted sub-slots so metadata arriving on
// SearchReady fades newly added tags and stats in place without remounting
// unchanged cover, title, artist, or quality elements.
func (a *App) collectionHero(layoutFn func() heroLayout, hcLive *heroColorsLive, spec func() heroSpec, cover func(size float32) ui.Element, band func()) {
	labelCol := func() style.Color { return hcLive.label.Get() }
	titleCol := func() style.Color { return hcLive.title.Get() }
	metaCol := func() style.Color { return hcLive.meta.Get() }
	l0 := ui.Untrack(layoutFn)
	roomFn := func() float32 { return layoutFn().width }
	maxWidthFn := func() style.Length {
		if w := layoutFn().width; w > 0 {
			return style.Px(w)
		}
		return style.Auto
	}

	type titleKey struct {
		raw     string
		wrapped string
		size    float32
	}
	type qualityKey struct {
		text string
		hi   bool
	}

	ui.Row().Style(style.Padding(l0.top, heroPad, heroBottom, heroPad), style.Gap(l0.gap), style.Align(style.Start)).Children(func() {
		cover(l0.cover)
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.MinHeight(l0.cover), style.Gap(heroColGap), style.Justify(style.SpaceBetween)).Children(func() {
			ui.Column().Style(style.Gap(heroTopGap), style.MinWidth(0)).Children(func() {
				ui.DynamicOn(func() string {
					return spec().kicker
				}, func(kicker string) {
					kickerEl := uikit.Label(kicker).Key("kicker:" + kicker).Style(style.TextColor(labelCol))
					a.restFadeTransition(kickerEl)
					a.flyLabel(kickerEl, kicker, labelCol)
				})
				ui.DynamicOn(func() titleKey {
					h := spec()
					l := layoutFn()
					size, wrapped := l.titleSize(a.uiCtx(), h.title, h.byline.text)
					return titleKey{raw: h.title, wrapped: wrapped, size: size}
				}, func(tk titleKey) {
					titleEl := uikit.Display(tk.wrapped, tk.size).Key("title:"+tk.raw).Style(style.TextColor(titleCol), style.MaxLines(2), style.Ellipsis("…"))
					a.restFadeTransition(titleEl)
					a.flyText(titleEl, partTitle, uikit.DisplaySpan(tk.raw, tk.size), titleCol, roomFn)
				})
				ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Wrap(true), style.MinWidth(0)).Children(func() {
					ui.DynamicOn(func() string { return spec().byline.text }, func(name string) {
						if name == "" {
							return
						}
						c := ui.Current()
						artistCol := func() style.Color { return mixResolvedFor(c, titleCol(), metaCol(), 0.4, a.isDark(c)) }
						artistEl := a.artistText(func() artistByline { return spec().byline }, artistCol).
							Key("artist:"+name).Style(style.FontSize(heroArtist), style.MaxWidth(maxWidthFn))
						a.restFadeTransition(artistEl)
						a.flyText(artistEl, partArtist, ui.Span{Text: name, Style: style.FontSize(heroArtist)}, artistCol, roomFn)
					})
					row := ui.Row().Key("tags").Style(style.Gap(10), style.Align(style.Center))
					a.restFadeTransition(row)
					var qEl ui.Element
					var qText string
					var qHi bool
					row.Children(func() {
						ui.DynamicOn(func() qualityKey {
							h := spec()
							return qualityKey{text: h.quality, hi: h.hi}
						}, func(qk qualityKey) {
							if qk.text == "" {
								qEl, qText, qHi = ui.Element{}, "", false
								return
							}
							quality := a.qualityTag(qk.text, qk.hi, metaCol)
							quality.Style(style.Invisible(func() bool {
								_ = a.sig.fly.Get()
								return a.fly.moving && a.fly.paired[partTag] == morphs
							}))
							qEl, qText, qHi = quality, qk.text, qk.hi
							ui.OnCleanup(func() {
								if qEl == quality {
									qEl, qText, qHi = ui.Element{}, "", false
								}
							})
						})
						rest := ui.Row().Key("tags-rest").Style(
							style.Gap(10), style.Align(style.Center),
							ui.LiveOpacity(func() float32 {
								_ = a.sig.fly.Get()
								if !a.tagFlies() {
									return 1
								}
								if a.fly.growing() {
									return a.lateShown()
								}
								from := a.fly.partsFrom()
								return textmorph.Unit((a.fly.q - from) / (1 - from))
							}),
						)
						if runtime.GOOS != "js" {
							rest.Blur(func() float64 {
								_ = a.sig.fly.Get()
								if !a.tagFlies() || a.fly.growing() || a.fly.still || a.fly.grow {
									return 0
								}
								from := a.fly.partsFrom()
								return flightBlurRadius(textmorph.Unit((a.fly.q - from) / (1 - from)))
							})
						}
						rest.Children(func() {
							ui.For(func() []string {
								return spec().hints
							}, func(q string) string { return q }, func(q string) {
								el := uikit.TagFn(localizeQualityHint(q), q == "Hi-Res Lossless", metaCol).Key("tag:" + q)
								a.restFadeTransition(el)
							})
							type alacBadgeKey struct {
								badge string
								warn  bool
							}
							ui.DynamicOn(func() alacBadgeKey {
								h := spec()
								return alacBadgeKey{badge: h.alacBadge, warn: h.alacWarn}
							}, func(ak alacBadgeKey) {
								if ak.badge == "" {
									return
								}
								var el ui.Element
								if ak.warn {
									el = uikit.WarnTag(ak.badge).Key("alac-damage")
								} else {
									el = uikit.TagFn(ak.badge, false, metaCol).Key("alac-damage")
								}
								a.restFadeTransition(el)
								a.flyPill(el, partALAC, ak.badge, ak.warn, metaCol)
							})
							type fallbackKey struct {
								badge string
								warn  bool
							}
							ui.DynamicOn(func() fallbackKey {
								h := spec()
								return fallbackKey{badge: h.fallbackBadge, warn: h.fallbackWarn}
							}, func(fb fallbackKey) {
								if fb.badge == "" {
									return
								}
								var el ui.Element
								if fb.warn {
									el = uikit.WarnTag(fb.badge).Key("codec-fallback")
								} else {
									el = uikit.TagFn(fb.badge, false, metaCol).Key("codec-fallback")
								}
								a.restFadeTransition(el)
								a.flyPill(el, partFallback, fb.badge, fb.warn, metaCol)
							})
							ui.Show(func() bool {
								return spec().explicit
							}, func() {
								el := explicitBadge().Key("explicit")
								a.restFadeTransition(el)
							})
						})
					})
					a.flyTags(row, func() (ui.Element, string, bool) {
						return qEl, qText, qHi
					}, metaCol)
				})
			})
			if band != nil {
				// At rest the band glides to its place when the bar under
				// the figures opens or closes, which moves it up or down.
				bandAttrs := []style.Attr{style.Gap(12)}
				if a.PageMotion {
					bandAttrs = append(bandAttrs, style.Dynamic(func() style.Attr {
						_ = a.sig.fly.Get()
						if a.fly.moving {
							return ui.Animate(nil)
						}
						return bandGlideAttr
					}))
				}
				b := ui.Column().Style(bandAttrs...)
				a.flyBand(b.Children(band))
			}
		})
	})
}

// mobileHeroCover is the centered artwork size on phone Album Detail.
const mobileHeroCover = 208

// collectionHeroMobile renders the Apple Music-style centered album header
// used on narrow phone screens (< 640 DIP): artwork, title/artist, a single
// calm centered metadata line, quality badges, centered thumb-zone primary
// CTAs, and an optional live job progress bar.
func (a *App) collectionHeroMobile(hcLive *heroColorsLive, spec func() heroSpec, cover func(size float32) ui.Element, metaLine func(), actions func(), progressBar func()) {
	labelCol := func() style.Color { return hcLive.label.Get() }
	titleCol := func() style.Color { return hcLive.title.Get() }
	metaCol := func() style.Color { return hcLive.meta.Get() }

	type qualityKey struct {
		text string
		hi   bool
	}

	ui.Column().Key("hero-mobile").Style(
		style.Width(style.Fill),
		style.Padding(6, 16, 4, 16),
		style.Gap(12),
		style.Align(style.Center),
	).Children(func() {
		cover(mobileHeroCover)
		ui.Column().Style(
			style.Width(style.Fill),
			style.Gap(5),
			style.Align(style.Center),
		).Children(func() {
			ui.DynamicOn(func() string {
				return spec().kicker
			}, func(kicker string) {
				if kicker == "" {
					return
				}
				uikit.Label(kicker).Key("kicker:"+kicker).Style(style.TextColor(labelCol), style.TextAlign(style.Center))
			})
			ui.DynamicOn(func() string {
				return spec().title
			}, func(title string) {
				uikit.Display(title, 21).Key("title:"+title).Style(
					style.TextColor(titleCol),
					style.TextAlign(style.Center),
					style.MaxLines(2),
					style.Ellipsis("…"),
					style.MaxWidth(style.Fill),
				)
			})
			ui.DynamicOn(func() string {
				return spec().byline.text
			}, func(name string) {
				if name == "" {
					return
				}
				c := ui.Current()
				artistCol := func() style.Color { return mixResolvedFor(c, titleCol(), metaCol(), 0.4, a.isDark(c)) }
				a.artistText(func() artistByline { return spec().byline }, artistCol).
					Key("artist:"+name).
					Style(style.FontSize(15), style.TextAlign(style.Center), style.MaxWidth(style.Fill))
			})
			if metaLine != nil {
				metaLine()
			}
			ui.Row().Key("tags-mobile").Style(
				style.Gap(8),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Wrap(true),
				style.MaxWidth(style.Fill),
				style.Padding(3, 0, 0, 0),
			).Children(func() {
				ui.DynamicOn(func() qualityKey {
					h := spec()
					return qualityKey{text: h.quality, hi: h.hi}
				}, func(qk qualityKey) {
					if qk.text == "" {
						return
					}
					a.qualityTag(qk.text, qk.hi, metaCol)
				})
				ui.For(func() []string {
					return spec().hints
				}, func(q string) string { return q }, func(q string) {
					uikit.TagFn(localizeQualityHint(q), q == "Hi-Res Lossless", metaCol).Key("tag:" + q)
				})
				type alacBadgeKey struct {
					badge string
					warn  bool
				}
				ui.DynamicOn(func() alacBadgeKey {
					h := spec()
					return alacBadgeKey{badge: h.alacBadge, warn: h.alacWarn}
				}, func(ak alacBadgeKey) {
					if ak.badge == "" {
						return
					}
					if ak.warn {
						uikit.WarnTag(ak.badge).Key("alac-damage")
					} else {
						uikit.TagFn(ak.badge, false, metaCol).Key("alac-damage")
					}
				})
				type fallbackKey struct {
					badge string
					warn  bool
				}
				ui.DynamicOn(func() fallbackKey {
					h := spec()
					return fallbackKey{badge: h.fallbackBadge, warn: h.fallbackWarn}
				}, func(fb fallbackKey) {
					if fb.badge == "" {
						return
					}
					if fb.warn {
						uikit.WarnTag(fb.badge).Key("codec-fallback")
					} else {
						uikit.TagFn(fb.badge, false, metaCol).Key("codec-fallback")
					}
				})
				ui.Show(func() bool {
					return spec().explicit
				}, func() {
					explicitBadge().Key("explicit")
				})
			})
		})
		if actions != nil {
			ui.Column().Style(style.Width(style.Fill), style.Padding(2, 0, 0, 0)).Children(actions)
		}
		if progressBar != nil {
			progressBar()
		}
	})
}

var (
	bandGlideAttr = ui.Animate(&ui.Transition{Animation: barIn, Position: true})
	barTransition = ui.Transition{
		Animation:    barIn,
		Opacity:      true,
		Pose:         true,
		Size:         true,
		ExitDuration: uikit.SwitchOut.Duration,
		ExitEase:     uikit.SwitchOut.Ease,
	}
	// heroColorsLive owns color changes, including an immediate jump on
	// theme changes. A second tween here leaves dark text on dark ground.
	fadeSwapTransition = ui.Transition{
		Animation:    uikit.SwitchIn,
		Opacity:      true,
		Pose:         true,
		ExitDuration: uikit.SwitchOut.Duration,
		ExitEase:     uikit.SwitchOut.Ease,
		ExitDelay:    -1,
	}
	fadeSwapAttr  = style.Of(uikit.FadeBoth, ui.Animate(&fadeSwapTransition))
	barMotionAttr = style.Of(
		style.Enter(barGone),
		style.Exit(barGone),
		ui.Animate(&barTransition),
	)
	statSuffixTransitionSpec = ui.Transition{
		Animation:    ui.Animation{Duration: 180 * time.Millisecond, Ease: uikit.RevealEase},
		Opacity:      true,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}
	statSuffixAttr = style.Of(
		uikit.FadeBoth,
		ui.Animate(&statSuffixTransitionSpec),
	)
)

// qualityTag is the head's quality tag, keyed by what it says: when that
// changes on an open page, as the album's own hint gives way to its stream's
// spec once the run knows it (specKnown) or arrives on SearchReady, the old
// tag goes and the new one comes as a switch's content does (switchOut,
// switchIn), not at once. While the tag itself flies from a match under the
// page, flyTags owns it.
func (a *App) qualityTag(q string, hi bool, fg func() style.Color) ui.Element {
	el := uikit.TagFn(q, hi, fg).Key("quality:" + q)
	if a.PageMotion {
		el.Style(style.Dynamic(func() style.Attr {
			_ = a.sig.fly.Get()
			_ = a.sig.screen.Get()
			_ = a.sig.revTune.Get()
			if a.pageCanSwapFade() && !a.tagFlies() {
				return a.scaledAttr(fadeSwapAttr, fadeSwapTransition, uikit.FadeBoth)
			}
			return ui.Animate(nil)
		}))
	}
	return el
}

// barMotion returns the style attributes animating the head's progress bar in
// and out under the figures as a download of the page's record starts or ends.
func (a *App) barMotion() style.Attr {
	return style.Dynamic(func() style.Attr {
		_ = a.sig.revTune.Get()
		if a.tune.slow() == 1 {
			return barMotionAttr
		}
		tr := a.tune.slowedTransition(barTransition)
		return style.Of(
			style.Enter(barGone),
			style.Exit(barGone),
			ui.Animate(&tr),
		)
	})
}

// barIn is how the head's bar opens: switchIn's time and ease, at once.
var barIn = ui.Animation{Duration: uikit.SwitchIn.Duration, Ease: uikit.SwitchIn.Ease}

// barGone is the head's bar where it is not: no room, risen a little, clear.
var barGone = style.Of(style.Opacity(0), style.Y(6), style.Collapse(true))

// pageCanSwapFade reports whether the album page is open and laid out so
// async SearchReady updates (stats, tags, tracklist) fade smoothly instead of
// snapping, while suppressing Enter/Exit on initial invisible layout frames
// (!f.ready), ReduceMotion fade-ins (f.still), and Back/exit flights so
// leaving the page never creates exit ghosts.
func (a *App) pageCanSwapFade() bool {
	if !a.PageMotion || a.Screen != ScreenAlbum {
		return false
	}
	f := &a.fly
	if f.out {
		return false
	}
	return !f.moving || (f.ready && !f.still)
}

// restFadeTransition registers a fade transition on el while the album page is
// open and laid out, and suppresses Enter/Exit during initial layout or Back
// flights so pressing Back never triggers exit ghosts.
// Containers whose states both render real content (e.g. local job items ->
// enriched catalog ready) must share one Key(...) so the subtree updates in
// place instead of unmounting and flickering out-then-in.
func (a *App) restFadeTransition(el ui.Element) {
	if !a.PageMotion {
		return
	}
	el.Style(style.Dynamic(func() style.Attr {
		_ = a.sig.fly.Get()
		_ = a.sig.screen.Get()
		_ = a.sig.revTune.Get()
		if a.pageCanSwapFade() {
			return a.scaledAttr(
				fadeSwapAttr,
				fadeSwapTransition,
				uikit.FadeBoth,
			)
		}
		return ui.Animate(nil)
	}))
}

// statSuffixTransition fades an optional inline stat suffix (such as .MM.DD
// next to YYYY on Released) in and out in place with zero delay while the
// shared base figure stays mounted and steady.
func (a *App) statSuffixTransition(el ui.Element) {
	if !a.PageMotion {
		return
	}
	c := ui.Current()
	el.Style(style.Dynamic(func() style.Attr {
		_ = a.sig.fly.Get()
		_ = a.sig.screen.Get()
		_ = a.sig.revTune.Get()
		if a.pageCanSwapFade() && !c.Preferences().ReduceMotion {
			return a.scaledAttr(
				statSuffixAttr,
				statSuffixTransitionSpec,
				uikit.FadeBoth,
			)
		}
		return ui.Animate(nil)
	}))
}
