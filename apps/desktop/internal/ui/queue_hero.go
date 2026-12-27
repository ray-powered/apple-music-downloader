package ui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/domain"
	"amdl/internal/format"
)

// hero is the band of the download under way: the cover, the album in big
// type, its album bar and the percent, all in the album's colors.
func (a *App) hero(initial *store.Job, compact bool) {
	jobID := initial.ID
	curJob := func() *store.Job {
		if j := a.Store.Job(jobID); j != nil {
			return j
		}
		return initial
	}
	phone := ui.Untrack(a.isPhone)
	size := float32(heroCover)
	if phone {
		size = heroCoverPhone
	} else if compact {
		size = heroCoverBarred
	}
	width := queueCoverWidth(size, initial)
	c := ui.Current()
	hcLive := a.newHeroColorsLive(c, func() heroColors {
		_ = a.sig.revJobStatus.Get()
		j := curJob()
		hasVideo := !compact && a.motionShown(j.MotionArtworkURL)
		return heroColorsFor(jobPalette(j, hasVideo), a.rawTokens(c))
	})
	renderCover := func() {
		a.heroCover(curJob, size, compact, func() ui.Element {
			return widgets.ShowCover(func() widgets.Cover {
				_ = a.sig.revJobStatus.Get()
				j := curJob()
				var video *ui.VideoPlayer
				if !compact {
					video = a.motionPlayer(j.MotionArtworkURL)
				}
				pal := jobPalette(j, video != nil)
				return widgets.Cover{
					ArtTemplate:     j.ArtworkURL,
					ArtPx:           int(width * 2),
					HoldArt:         a.holdArt,
					ArtKey:          artKey,
					UpdateArtSource: a.updateArtSource,
					EntityKey:       "job:" + j.ID,
					Placeholder:     pal.Bg,
					Size:            width,
					Wide:            initial.IsMusicVideo(),
					Radius:          radiusCover,
					Color:           1,
					Shadow:          0,
					Video:           video,
					HoldVideo:       a.holdMotion,
				}
			})
		})
	}
	renderProgress := func(fullWidth bool) {
		colAttrs := []s.Attr{s.Gap(6), s.Margin(6, 0, 0, 0), s.MaxWidth(600)}
		if fullWidth {
			colAttrs = []s.Attr{s.Width(s.Fill), s.Gap(8)}
		}
		ui.Column().Style(colAttrs...).Children(func() {
			widgets.ShowAlbumBar("hero-bar", func() widgets.AlbumBar {
				_ = a.jobRev(jobID)
				_ = a.sig.revJobStatus.Get()
				j := curJob()
				al, resolving := a.jobAlbum(j)
				workCol := hcLive.accent.Get()
				if jobWaitSummary(j, a.uiCtx().Now()) != "" {
					workCol = adaptiveInk.Warn
				}
				return widgets.AlbumBar{
					Album:     al,
					Completed: adaptiveInk.OK,
					Skipped:   adaptiveInk.Skip,
					Failed:    adaptiveInk.Bad,
					Cancelled: adaptiveInk.Muted,
					Working:   workCol,
					Live:      hcLive.title.Get().Alpha(0.38),
					Track:     hcLive.title.Get().Alpha(0.16),
					Resolving: resolving,
					Still:     a.scrolling(),
					Height:    10,
				}
			})
			// Single-line caption row (0px height change): append active
			// slow/timeout summary inline beside finished count with
			// single-line ellipsis.
			type progressLine struct {
				text string
				warn bool
			}
			progMemo := ui.NewMemo(func() progressLine {
				_ = a.jobRev(jobID)
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.etaTick.Get()
				j := curJob()
				return progressLine{
					text: a.heroProgressText(j),
					warn: jobWaitSummary(j, a.uiCtx().Now()) != "",
				}
			})
			rateMemo := ui.NewMemo(func() string {
				_ = a.jobRev(jobID)
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.etaTick.Get()
				return a.heroRateText(curJob())
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				metaTextFn(func() string {
					return progMemo.Get().text
				}, 11.5).Style(
					s.TextColor(func() s.Color {
						if progMemo.Get().warn {
							return adaptiveInk.Warn
						}
						return hcLive.meta.Get()
					}),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				ui.Spacer()
				metaTextFn(rateMemo.Get, 11.5).Style(s.TextColor(hcLive.meta.Get), s.SingleLine(true), s.NoShrink(true))
			})
		})
	}
	if phone {
		// On phones, pair the cover with title/artist/tags above a full-width
		// progress band so neither the metadata nor the ETA row feels cramped.
		ui.Column().Style(s.Width(s.Fill), s.Padding(20, 16, 18, 16), s.Gap(14)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Center)).Children(func() {
				renderCover()
				names := ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(8))
				namesW := ui.NewSignal(a.heroNamesW[heroNow])
				namesSize := names.Size()
				ui.Watch(namesSize.Get, func(sz ui.Size, _ ui.Size) {
					if sz.Width > 0 {
						a.heroNamesW[heroNow] = sz.Width
						namesW.Set(sz.Width)
					}
				})
				names.Children(func() {
					a.heroNames(curJob, func() string { return "" }, hcLive, compact, namesW)
				})
			})
			renderProgress(true)
		})
		return
	}
	padTop, padX, padBot, gap := float32(18), float32(28), float32(24), float32(28)
	// The words line up with the cover at its top and its bottom: the names
	// at the top, the bar at the bottom, the percent and the buttons as well.
	ui.Row().Style(s.Padding(padTop, padX, padBot, padX), s.Gap(gap), s.Align(s.Stretch)).Children(func() {
		renderCover()
		// A compact cover is as tall as the words beside it need, with room
		// to spare: they spread over its height.
		attrs := []s.Attr{s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(10), s.Justify(s.SpaceBetween)}
		if compact {
			attrs = append(attrs, s.Height(size))
		}
		names := ui.Column().Style(attrs...)
		namesW := ui.NewSignal(a.heroNamesW[heroNow])
		namesSize := names.Size()
		ui.Watch(namesSize.Get, func(sz ui.Size, _ ui.Size) {
			if sz.Width > 0 {
				a.heroNamesW[heroNow] = sz.Width
				namesW.Set(sz.Width)
			}
		})
		names.Children(func() {
			ui.Column().Style(s.Gap(10), s.MinWidth(0)).Children(func() {
				a.heroNames(curJob, func() string { return "" }, hcLive, compact, namesW)
			})
			renderProgress(false)
		})
		// A narrow page has no room for the percent and the buttons: the
		// cover opens the page, and the row's menu pauses.
		ui.Show(func() bool {
			return !a.isCompact()
		}, func() {
			pctMemo := ui.NewMemo(func() int {
				_ = a.jobRev(jobID)
				_ = a.sig.revJobStatus.Get()
				return curJob().Percent()
			})
			ui.Column().Style(s.Align(s.End), s.Gap(10), s.Justify(s.SpaceBetween), s.NoShrink(true), a.heroSideOpacity(heroFrom(initial))).Children(func() {
				// The number keeps the room of three digits, so reaching 100
				// takes nothing from the title beside it.
				ui.Box().Children(func() {
					ui.Row().Style(s.Align(s.Baseline), s.Invisible(true)).Children(func() {
						uikit.Display("100", 64).Style(s.LetterSpacing(-1.9), s.FontFeatures("tnum"))
						ui.Text("%").Style(s.FontSize(26), s.FontWeight(700))
					})
					ui.Row().Style(s.Align(s.Baseline), s.Position(s.Absolute), s.Top(0), s.Right(0)).Children(func() {
						ui.Textf("%d", pctMemo).Style(uikit.DisplayStyle(64), s.LetterSpacing(-1.9), s.TextColor(hcLive.title.Get), s.FontFeatures("tnum"))
						ui.Text("%").Style(s.FontSize(26), s.FontWeight(700), s.TextColor(hcLive.meta.Get))
					})
				})
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Show(func() bool {
						_ = a.sig.revJobStatus.Get()
						return len(a.Store.RunningJobs()) > 1
					}, func() {
						posMemo := ui.NewMemo(func() [2]int {
							_ = a.sig.revJobStatus.Get()
							running := a.Store.RunningJobs()
							idx := 0
							for i, rj := range running {
								if rj.ID == jobID {
									idx = i
									break
								}
							}
							return [2]int{idx + 1, len(running)}
						})
						ui.Row().Key("hero-switcher").Style(
							s.Height(28), s.Gap(2), s.Align(s.Center),
						).Children(func() {
							stepBtn := func(key, lbl string, ic *ui.SVG, delta int) {
								b := ui.ButtonBase().Key(key).Label(lbl).Tooltip(lbl).Style(
									s.Width(26), s.Height(26), s.Radius(radiusControl-2),
									s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
									s.Hover(s.Opacity(0.72)), s.Pressed(s.Scale(0.94)),
								).OnClick(func() {
									a.Store.StepNow(delta)
									a.Sync()
								})
								b.Children(func() {
									ui.Icon(ic).Style(s.FontSize(12), s.TextColor(hcLive.title.Get))
								})
							}
							stepBtn("hero-prev", locales.QueueHeroPrev(), icBack, -1)
							uikit.MonoFn(func() string {
								p := posMemo.Get()
								return fmt.Sprintf("%d/%d", p[0], p[1])
							}, 11.5).Style(
								s.FontWeight(600), s.FontFeatures("tnum"),
								s.TextColor(hcLive.title.Get),
								s.Padding(0, 4, 0, 4), s.SingleLine(true),
							)
							stepBtn("hero-next", locales.QueueHeroNext(), icForward, 1)
						})
					})
					ui.DynamicOn(func() string {
						_ = a.sig.revJobStatus.Get()
						return cancelWord(curJob())
					}, func(word string) {
						button(buttonOnArt, word, nil).OnClick(func() {
							a.Store.Cancel(jobID)
							a.Sync()
						})
					})
					b := ui.ButtonBase().Style(
						s.Height(30), s.Padding(0, 12, 0, 12), s.Radius(radiusControl),
						s.Align(s.Center), s.Justify(s.Center),
						s.Background(hcLive.title.Get), s.Hover(s.Opacity(0.92)), s.Cursor(s.CursorPointer),
					).OnClick(func() {
						a.openingFrom(heroFrom(curJob()))
						a.OpenJob(jobID)
					})
					b.Children(func() {
						ui.Text(locales.ActionDetails()).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(hcLive.ink.Get), s.SingleLine(true))
					})
				})
			})
		})
	})
}

// The queue hero's cover and title, each at its size in a narrow window.
// heroCoverBarred is the compact cover of the hero with a stage bar under
// its names, as tall as they are on the systems' fonts with room to spare:
// they spread over its height.
const (
	heroCover, heroCoverCompact = 196, 88
	heroCoverBarred             = 132
	heroCoverPhone              = 88
	heroCoverLatestPhone        = 84
	heroTitle, heroTitleCompact = 42, 24
	heroBy                      = 15
)

// The queue's two heroes: the download running now and, while nothing
// runs, the latest one that finished (heroNamesW).
const (
	heroNow = iota
	heroLatest
)

// heroFrom names the queue hero showing j, which the album page opens from
// (openingFrom).
func heroFrom(j *store.Job) string { return "hero:" + j.ID }

func queueCoverWidth(height float32, j *store.Job) float32 {
	if j.IsMusicVideo() {
		return height * 16 / 9
	}
	return height
}

// The progress/size column has no counterpart in the detail header.
// A title unwrapping into that space has to clear it in both directions,
// even on return when the queue is revealed earlier in the crossfade.
func (a *App) heroSideOpacity(from string) s.Attr {
	return ui.LiveOpacity(func() float32 {
		_ = a.sig.fly.Get()
		f := &a.fly
		if !f.moving || f.still || f.from != from || !f.words[partTitle].JoinsLine() {
			return 1
		}
		return 1 - textmorph.Smoothstep(0, crossover+.10, f.q)
	})
}

// heroNames are the queue hero's label, if it has one, title, artists and
// tags, which fly to the album page's as it opens from the hero
// (flySource); the title breaks at width (titleBreak).
func (a *App) heroNames(curJob func() *store.Job, kickerFn func() string, hc heroColorsLive, compact bool, widthSig *ui.Signal[float32]) {
	from := heroFrom(curJob())
	if a.PageMotion {
		// A cold title can need several font matches. Space those out
		// after the queue paints, stopping when the user moves on.
		c := a.uiCtx()
		step := 0
		ui.OnFrame(func(ui.Frame) bool {
			if a.Screen != ScreenQueue || c.WindowHidden().Peek() || a.scrolling() {
				return false
			}
			step++
			if step <= 2 {
				return true
			}
			j := curJob()
			head := pageHero(a.pageWidth(), compact)
			title := j.Name()
			switch step {
			case 3:
				c.ShapeText(title, displayStyleFor(title, head.titleFor(title)), 0)
			case 4:
				head.artistHeight(c, j.By())
			case 5:
				head.titleHeightBudget(c, j.By())
			case 6:
				size := head.titleSizeForWidth(c, title)
				c.ShapeText(title, displayStyleFor(title, size), 0)
			default:
				head.titleSize(c, title, j.By())
				return false
			}
			return true
		})
	}
	ui.Show(func() bool {
		_ = a.sig.revJobStatus.Get()
		return kickerFn() != ""
	}, func() {
		el := uikit.LabelFn(func() string {
			_ = a.sig.revJobStatus.Get()
			return kickerFn()
		}).Style(s.TextColor(hc.label.Get))
		a.inScreen(ScreenQueue, func() {
			a.flySourceLabelFn(el, from, partKicker, kickerFn, hc.label.Get)
		})
	})
	size, lines := float32(heroTitle), 2
	if compact {
		size, lines = heroTitleCompact, 1
	}
	a.inScreen(ScreenQueue, func() {
		a.flySourceTextFn(func() ui.Element {
			return ui.Text(func() string {
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.revRecords.Get()
				j := curJob()
				_ = a.jobRev(j.ID)
				name := a.heroDisplayName(j)
				if compact {
					return name
				}
				return textmorph.TitleBreakWith(a.uiCtx(), name, heroTitle, widthSig.Get())
			}).Style(
				s.Dynamic(func() s.Attr {
					_ = a.sig.revJobStatus.Get()
					j := curJob()
					_ = a.jobRev(j.ID)
					return displayStyleFor(a.heroDisplayName(j), size)
				}),
				s.TextColor(hc.title.Get), s.MaxLines(lines), s.Ellipsis("…"),
			)
		}, func() ui.Span {
			return uikit.DisplaySpan(a.heroDisplayName(curJob()), size)
		}, from, partTitle, hc.title.Get, lines)
	})
	renderArtist := func() {
		a.inScreen(ScreenQueue, func() {
			byline := a.jobByline(curJob)
			// Resolve the inline link color at paint time. Binding animated
			// palette values per run invalidates shaping on each color change.
			c := ui.Current()
			ui.Themed(func() *ui.Theme { return c.Theme().WithAccent(hc.meta.Get()) }).
				Style(s.Background(s.Transparent), s.Shrink(1), s.MinWidth(0)).Children(func() {
				a.flySourceTextFn(func() ui.Element {
					return a.artistText(byline, func() s.Color { return s.Palette.Accent }).Style(s.FontSize(heroBy))
				}, func() ui.Span {
					return ui.Span{Text: byline().Text, Style: s.FontSize(heroBy)}
				}, from, partArtist, hc.meta.Get, 1)
			})
		})
	}
	renderTags := func(wrap bool) {
		if curJob().IsMusicVideo() {
			trail := metaTextFn(func() string {
				_ = a.sig.revJobStatus.Get()
				j := curJob()
				_ = a.jobRev(j.ID)
				return videoFacts("MV", a.videoDuration(a.videoRecord(j), j))
			}, 13).Style(s.TextColor(hc.meta.Get), s.SingleLine(true), s.NoShrink(true))
			a.flyHeroTrailTags(trail, from)
			return
		}
		tagGap := float32(10)
		attrs := []s.Attr{s.Align(s.Center)}
		if wrap {
			tagGap = 6
			attrs = append(attrs, s.Wrap(true), s.MaxWidth(s.Fill))
		} else {
			attrs = append(attrs, s.NoShrink(true))
		}
		attrs = append(attrs, s.Gap(tagGap))
		ui.Row().Style(attrs...).Children(func() {
			type heroTagsKey struct {
				quality, tracks, alac, fb string
				fbWarn                    bool
			}
			ui.DynamicOn(func() heroTagsKey {
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.revRecords.Get()
				j := curJob()
				fb, fbWarn := jobFallbackBadge(j)
				return heroTagsKey{
					quality: jobQuality(j),
					tracks:  fmt.Sprint(a.heroTrackCount(j)),
					alac:    jobALACWarningBadge(j),
					fb:      fb,
					fbWarn:  fbWarn,
				}
			}, func(vals heroTagsKey) {
				j := curJob()
				if q := vals.quality; q != "" {
					hi := uikit.IsHiRes(q)
					a.inScreen(ScreenQueue, func() {
						a.flySourceTagFn(uikit.TagFn(q, hi, hc.meta.Get), from, func() string { return q }, func() bool { return hi }, hc.meta.Get)
					})
				}
				if badge := vals.alac; badge != "" {
					el := uikit.WarnTag(badge)
					a.inScreen(ScreenQueue, func() {
						a.flySourcePillFn(el, from, partALAC, func() string { return badge }, func() bool { return true }, hc.meta.Get)
					})
					a.flyHeroUnpairedPill(el, from, partALAC)
				}
				if badge := vals.fb; badge != "" {
					var el ui.Element
					if vals.fbWarn {
						el = uikit.WarnTag(badge)
					} else {
						el = uikit.TagFn(badge, false, hc.meta.Get)
					}
					fbWarn := vals.fbWarn
					a.inScreen(ScreenQueue, func() {
						a.flySourcePillFn(el, from, partFallback, func() string { return badge }, func() bool { return fbWarn }, hc.meta.Get)
					})
					a.flyHeroUnpairedPill(el, from, partFallback)
				}
				n := a.heroTrackCount(j)
				if n > 0 {
					trail := ui.Row().Key("hero-tags-trail").Style(s.Gap(tagGap), s.Align(s.Center), s.NoShrink(true))
					a.flyHeroTrailTags(trail, from)
					trail.Children(func() {
						// The page has no place for it: it rides beside the
						// preceding status pills and fades with the queue.
						uikit.TagFn(locales.CountTracks(n), false, hc.meta.Get)
					})
				}
			})
		})
	}
	ui.DynamicOn(a.isPhone, func(phone bool) {
		if phone {
			// Give the artist its own full-width line above wrapped badges so
			// codec/count pills never crush the artist name on narrow phones.
			ui.Column().Style(s.Gap(6), s.MinWidth(0), s.Width(s.Fill)).Children(func() {
				renderArtist()
				renderTags(true)
			})
			return
		}
		ui.Row().Style(s.Gap(10), s.Align(s.Center), s.MinWidth(0)).Children(func() {
			renderArtist()
			renderTags(false)
		})
	})
}

func jobALACWarningBadge(j *store.Job) string {
	if j == nil {
		return ""
	}
	patchedOnly := false
	for i := range j.Items {
		if j.Items[i].Status != domain.ItemCompleted {
			continue
		}
		if j.Items[i].ALACDamage.HasEscapeDamage() {
			return locales.AlbumBadgeALACDamaged()
		}
		if j.Items[i].ALACDamage.HasDamage() {
			patchedOnly = true
		}
	}
	if patchedOnly {
		return locales.AlbumBadgeALACPatched()
	}
	return ""
}

func jobFallbackBadge(j *store.Job) (string, bool) {
	if j == nil {
		return "", false
	}
	var downCodecs, latCodecs []string
	for i := range j.Items {
		it := &j.Items[i]
		if it.Status != domain.ItemCompleted || !it.CodecFallback.HasFallback() {
			continue
		}
		if it.CodecFallback.IsLossyDowngrade() {
			downCodecs = append(downCodecs, it.CodecFallback.ActualCodec)
		} else {
			latCodecs = append(latCodecs, it.CodecFallback.ActualCodec)
		}
	}
	return formatFallbackBadge(downCodecs, latCodecs)
}

// singleTrackTitle returns the concrete track title for a single-track
// partial album download (!WantedAll) or song run once its item is loaded,
// returning "" for full-album releases or multi-track runs.
func (a *App) singleTrackTitle(j *store.Job, r *store.Record) string {
	if j == nil || j.IsMusicVideo() || j.TotalItems != 1 || len(j.Items) != 1 {
		return ""
	}
	title := strings.TrimSpace(j.Items[0].Title)
	if title == "" {
		return ""
	}
	if r != nil && r.Ref.Kind == domain.ResourceAlbum && r.WantedAll {
		return ""
	}
	if r == nil && j.Type != "song" {
		return ""
	}
	return title
}

// heroDisplayName returns the title shown in the queue hero, surfacing the
// downloaded song name for a single-track partial album download instead of
// only showing the parent album name.
func (a *App) heroDisplayName(j *store.Job) string {
	if j == nil {
		return ""
	}
	if track := a.singleTrackTitle(j, a.rowRecord(j)); track != "" {
		return track
	}
	return j.Name()
}

// heroTrackCount returns the track count shown on the hero tag: for a completed
// whole-album/playlist follow-up run (WantedAll), prefer the full record track
// count so the hero agrees with the queue row below it; for partial album runs
// (!WantedAll), keep the run's track count instead of jumping to the full
// album release count.
func (a *App) heroTrackCount(j *store.Job) int {
	n := j.TotalItems
	if j.Status == domain.JobCompleted && j.ResourceID != "" {
		if r := a.rowRecord(j); r != nil {
			if r.WantedAll {
				n = max(n, r.TrackCount(), r.TracksDone)
			} else if n <= 0 {
				n = max(r.TracksWanted, r.TracksDone)
			}
		}
	}
	return n
}

func (a *App) heroProgressText(j *store.Job) string {
	if j.IsMusicVideo() {
		return videoFacts(videoStage(j), jobWaitSummary(j, a.uiCtx().Now()))
	}
	if j.TotalItems == 0 {
		return locales.QueueHeroResolvingLink()
	}
	parts := []string{locales.QueueHeroProgress(j.Done(), locales.CountTracks(j.TotalItems))}
	if wait := jobWaitSummary(j, a.uiCtx().Now()); wait != "" {
		parts = append(parts, wait)
		return strings.Join(parts, " · ")
	}
	down, dec := j.ActiveCounts()
	if down > 0 {
		parts = append(parts, locales.QueueHeroDownloadingCount(down))
	}
	if dec > 0 {
		parts = append(parts, locales.QueueHeroDecryptingCount(dec))
	}
	return strings.Join(parts, " · ")
}

func (a *App) heroRateText(j *store.Job) string {
	c := a.uiCtx()
	var parts []string
	if sp := j.ShownSpeed(c.Now()); sp > 0 {
		parts = append(parts, locales.QueueHeroAvgRate(format.Rate(sp)))
	}
	if r := locales.FormatRemaining(j.RemainingAt(c.Now())); r != "" {
		parts = append(parts, locales.PanelTimeLeft(r))
	}
	return strings.Join(parts, " · ")
}

// heroCover makes a hero's cover open the job's detail, as its Details
// button does, lifting a little under the pointer; the cover flies to the
// album page's. Another job's cover is another element, which takes
// nothing over from this one, as its motion cover fading out.
func (a *App) heroCover(curJob func() *store.Job, size float32, compact bool, show func() ui.Element) {
	j0 := curJob()
	jobID := j0.ID
	from := heroFrom(j0)
	b := ui.ButtonBase().Key("hero-cover:"+jobID).Label(func() string {
		_ = a.sig.revJobStatus.Get()
		return locales.TileOpenItem(curJob().Name())
	}).Style(
		s.AlignSelf(s.Center), s.Cursor(s.CursorPointer),
		s.Hover(s.Scale(1.02)),
		ui.Animate(&ui.Transition{Pose: true, Animation: ui.Snappy}),
	)
	a.queueHeroCoverEl = b
	coverSize := b.Size()
	ui.Watch(coverSize.Get, func(_, _ ui.Size) {
		bumpSignal(a.sig.revHeroShadow)
	})
	ui.OnCleanup(func() {
		if a.queueHeroCoverEl == b {
			a.queueHeroCoverEl = ui.Element{}
			bumpSignal(a.sig.revHeroShadow)
		}
	})
	b.OnClick(func() {
		a.openingFrom(from)
		a.OpenJob(jobID)
	})
	b.Children(func() {
		a.inScreen(ScreenQueue, func() {
			a.flySourceCoverFn(show(), from, radiusCover, nil, nil, func() float32 { return 1 }, func() bool {
				return !compact && a.motionActive(curJob().MotionArtworkURL)
			})
		})
	})
}
