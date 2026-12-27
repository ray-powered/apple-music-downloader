package ui

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/format"
)

// wallTile is a cover's size in the row of recent downloads, wallCompact
// its size in a narrow window, and wallGap the space between covers.
const wallTile, wallCompact, wallGap = 64, 44, 12

// latestHero shows the download that finished last while nothing
// downloads, where the "downloading now" hero goes and in its colors: its
// motion cover, and how much landed where the percent would be.
func (a *App) latestHero(initial *store.Job, compact bool) {
	jobID := initial.ID
	curJob := func() *store.Job {
		if j := a.Store.Job(jobID); j != nil {
			return j
		}
		return initial
	}
	a.Store.WantTracks(initial)
	phone := ui.Untrack(a.isPhone)
	size := float32(heroCover)
	if phone {
		size = heroCoverLatestPhone
	} else if compact {
		size = heroCoverCompact
	}
	width := queueCoverWidth(size, initial)
	c := ui.Current()
	hcLive := a.newHeroColorsLive(c, func() heroColors {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revQueue.Get()
		_ = a.sig.revRecords.Get()
		_ = a.sig.appRuntime.Get()
		j := curJob()
		hasVideo := !compact && a.motionShown(j.MotionArtworkURL)
		return heroColorsFor(jobPalette(j, hasVideo), a.rawTokens(c))
	})
	padTop, padX, padBot, gap := float32(18), float32(28), float32(24), float32(28)
	align := s.End
	if phone {
		padTop, padX, padBot, gap = 20, 16, 18, 14
		align = s.Center
	}
	// Match hero()'s vertical padding (18 top, 24 bottom) so transitioning
	// between downloading now and latest download shifts nothing below (0px).
	ui.Row().Style(s.Padding(padTop, padX, padBot, padX), s.Gap(gap), s.Align(align)).Children(func() {
		a.heroCover(curJob, size, compact, func() ui.Element {
			holdArt, holdMotion := a.holdArt, a.holdMotion
			return widgets.ShowCover(func() widgets.Cover {
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.revQueue.Get()
				_ = a.sig.revRecords.Get()
				_ = a.sig.appRuntime.Get()
				j := curJob()
				var video *ui.VideoPlayer
				if !compact {
					video = a.motionPlayer(j.MotionArtworkURL)
				}
				pal := jobPalette(j, video != nil)
				return widgets.Cover{
					ArtTemplate:     j.ArtworkURL,
					ArtPx:           int(width * 2),
					HoldArt:         holdArt,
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
					HoldVideo:       holdMotion,
				}
			})
		})
		names := ui.Column().Key("latest-names").Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(10))
		namesW := ui.NewSignal(a.heroNamesW[heroLatest])
		namesSize := names.Size()
		ui.Watch(namesSize.Get, func(sz ui.Size, _ ui.Size) {
			if sz.Width > 0 {
				a.heroNamesW[heroLatest] = sz.Width
				namesW.Set(sz.Width)
			}
		})
		names.Children(func() {
			kickerFn := func() string { return latestKicker(curJob()) }
			a.heroNames(curJob, kickerFn, hcLive, compact, namesW)
		})
		if compact {
			return
		}
		ui.Column().Style(s.Align(s.End), s.Gap(10), s.NoShrink(true), a.heroSideOpacity(heroFrom(initial))).Children(func() {
			ui.Show(func() bool {
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.revQueue.Get()
				_ = a.sig.revRecords.Get()
				_ = a.sig.appRuntime.Get()
				return curJob().Bytes() > 0
			}, func() {
				ui.Row().Style(s.Gap(4), s.Align(s.Baseline)).Children(func() {
					displayFn(func() string {
						_ = a.sig.revJobStatus.Get()
						_ = a.sig.revQueue.Get()
						_ = a.sig.revRecords.Get()
						_ = a.sig.appRuntime.Get()
						num, _, _ := strings.Cut(format.Bytes(curJob().Bytes()), " ")
						return num
					}, 52).Style(s.LetterSpacing(-1.5), s.TextColor(hcLive.title.Get), s.FontFeatures("tnum"))
					ui.Text(func() string {
						_ = a.sig.revJobStatus.Get()
						_ = a.sig.revQueue.Get()
						_ = a.sig.revRecords.Get()
						_ = a.sig.appRuntime.Get()
						_, unit, _ := strings.Cut(format.Bytes(curJob().Bytes()), " ")
						return unit
					}).Style(s.FontSize(20), s.FontWeight(700), s.TextColor(hcLive.meta.Get))
				})
			})
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.DynamicOn(func() string {
					_ = a.sig.revJobStatus.Get()
					_ = a.sig.revQueue.Get()
					_ = a.sig.revRecords.Get()
					_ = a.sig.appRuntime.Get()
					return a.revealDir(curJob())
				}, func(dir string) {
					openDetails := func(src ui.Element) func() {
						return func() {
							a.rememberDetailReturn(src, src.FocusVisible())
							a.openingFrom(heroFrom(curJob()))
							a.OpenJob(jobID)
						}
					}
					if dir == "" {
						b := ui.ButtonBase().Style(
							s.Height(30), s.Padding(0, 12, 0, 12), s.Radius(radiusControl),
							s.Align(s.Center), s.Justify(s.Center),
							s.Background(hcLive.title.Get), s.Hover(s.Opacity(0.92)), s.Cursor(s.CursorPointer),
						)
						b.OnClick(openDetails(b))
						b.Children(func() {
							ui.Text(locales.ActionDetails()).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(hcLive.ink.Get), s.SingleLine(true))
						})
						return
					}
					detBtn := button(buttonOnArt, locales.ActionDetails(), nil)
					detBtn.OnClick(openDetails(detBtn))
					b := ui.ButtonBase().Style(
						s.Height(30), s.Padding(0, 12, 0, 12), s.Radius(radiusControl),
						s.Align(s.Center), s.Justify(s.Center),
						s.Background(hcLive.title.Get), s.Hover(s.Opacity(0.92)), s.Cursor(s.CursorPointer),
					).OnClick(func() {
						a.Act.Reveal(dir)
					})
					b.Children(func() {
						ui.Text(revealLabel()).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(hcLive.ink.Get), s.SingleLine(true))
					})
				})
			})
		})
	})
}

// recentWall is the downloads that finished before the hero's, newest
// first, as one row of covers as wide as the screen. A cover opens its
// page, and its motion cover plays under the pointer.
func (a *App) recentWall(compact func() bool, holdWhile func() bool) {
	c := ui.Current()
	winSize := c.Size()
	padX := func() float32 { return uikit.Pick[float32](a.isPhone(), 16, 28) }
	maxCoverSlots := ui.NewMemo(func() int {
		size := float32(wallTile)
		if compact() {
			size = wallCompact
		}
		// The sidebar's target can be a full animation ahead of layout.
		w := a.sig.mainSize.Get().Width
		if w <= 0 {
			w = winSize.Get().Width
			if a.sidebarPushOpen() {
				w -= sidebarWidth
			}
		}
		return max(1, int((w-2*padX()+wallGap)/(size+wallGap)))
	})
	type wallSnap struct {
		jobs []*store.Job
		size float32
	}
	wallInfo := func() wallSnap {
		finished := a.Store.Finished()
		seen := map[string]bool{}
		if a.effectiveNowJob() == nil && len(finished) > 0 {
			seen[coverKey(finished[0])] = true
		}
		var jobs []*store.Job
		for _, j := range finished {
			if key := coverKey(j); !seen[key] {
				seen[key] = true
				jobs = append(jobs, j)
			}
		}
		if len(jobs) == 0 {
			return wallSnap{}
		}
		size := float32(wallTile)
		if compact() {
			size = wallCompact
		}
		n := min(len(jobs), maxCoverSlots.Get())
		return wallSnap{jobs: jobs[:n], size: size}
	}

	type wallMountKey struct {
		show bool
		size float32
	}
	var lastMK wallMountKey
	ui.DynamicOn(func() wallMountKey {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revNowHandoff.Get()
		_ = maxCoverSlots.Get()
		ws := wallInfo()
		if len(ws.jobs) == 0 {
			if holdWhile != nil && holdWhile() && lastMK.show {
				return lastMK
			}
			lastMK = wallMountKey{}
			return wallMountKey{}
		}
		lastMK = wallMountKey{show: true, size: ws.size}
		return lastMK
	}, func(mk wallMountKey) {
		if !mk.show {
			return
		}
		ui.Row().Key("recent-wall").Style(a.revealMotion(), s.Gap(wallGap), s.Dynamic(func() s.Attr {
			pad := padX()
			return s.Padding(2, pad, 14, pad)
		})).Children(func() {
			wallStore := ui.NewStore(makeWallJobSnaps(ui.Untrack(func() []*store.Job { return wallInfo().jobs })))
			ui.Watch(func() [3]uint64 {
				return [3]uint64{a.sig.revJobStatus.Get(), a.sig.revNowHandoff.Get(), uint64(maxCoverSlots.Get())}
			}, func(_, _ [3]uint64) {
				ws := wallInfo()
				if len(ws.jobs) == 0 && holdWhile != nil && holdWhile() {
					// Preserve the last covers while the parent showcase
					// collapses out on Clear All.
					return
				}
				fresh := makeWallJobSnaps(ws.jobs)
				wallStore.Update(func(dst *[]wallJobSnap) {
					ui.Reconcile(dst, fresh, func(st wallJobSnap) string { return st.ID })
				})
			})
			ui.ForStore(wallStore, func(st wallJobSnap) string { return st.ID }, func(item *ui.Store[wallJobSnap]) {
				a.wallCover(item, mk.size)
			})
		})
	})
}

func coverKey(j *store.Job) string { return j.Type + "\x00" + j.Name() + "\x00" + j.By() }

// wallCover is one cover of the recent row, lifted and playing its motion
// cover while hovered, and while the album page flies from or back to it,
// so that the cover landing here goes on playing, then fades out.
func (a *App) wallCover(item *ui.Store[wallJobSnap], size float32) {
	jobID := item.Peek().ID
	source := "wall:" + jobID
	nameMemo := item.Select(func(st *wallJobSnap) string { return st.asJob().Name() })
	coverMemo := item.Select(func(st *wallJobSnap) struct {
		artURL, motionURL, bg string
	} {
		return struct {
			artURL, motionURL, bg string
		}{
			artURL:    st.ArtworkURL,
			motionURL: st.MotionArtworkURL,
			bg:        st.BgColor,
		}
	})
	hover := ui.NewSignal(false)
	lift := ui.AnimateTo(func() float32 {
		return uikit.Pick[float32](hover.Get(), 1, 0)
	}, ui.Snappy)
	t := ui.ButtonBase().Key(jobID).Style(
		s.Width(size), s.Height(size), s.Cursor(s.CursorPointer),
	).Label(nameMemo.Get).OnHover(func(in bool) {
		hover.Set(in)
	}).OnClick(func() {
		a.openingFrom(source)
		a.OpenJob(jobID)
	})
	t.Children(func() {
		frame := ui.Box().Style(
			s.Width(size), s.Height(size), s.Radius(radiusControl),
			ui.LivePose(func() s.Transform {
				sc := 1 + 0.06*lift.Get()
				return s.Transform{Scale: sc}
			}),
			s.Shadow(func() []s.BoxShadow {
				l := lift.Get()
				if l <= 0.01 {
					return nil
				}
				return []s.BoxShadow{{Y: 10 * l, Blur: 24 * l, Color: s.RGBA(0, 0, 0, 0.45*l)}}
			}),
			ui.LiveOpacity(func() float32 {
				_ = a.sig.fly.Get()
				f := &a.fly
				if f.hasWall(jobID) && lift.Get() <= 0.01 {
					return 0
				}
				return 1
			}),
		)
		// A lifted cover's shadow is a hero cover's at its size, which the
		// page's cover keeps as it leaves.
		a.inScreen(ScreenQueue, func() {
			a.flySourceCoverFn(frame, source, radiusControl, nil, nil, lift.Peek, func() bool {
				return (hover.Peek() || (a.fly.moving && a.fly.from == source)) && a.motionActive(coverMemo.Peek().motionURL)
			})
		})
		// The real cover and its flight copy share the same inputs. Only
		// entering or leaving this tile's flight can change its player.
		active := ui.NewMemo(func() bool {
			_ = a.sig.fly.Get()
			return hover.Get() || a.fly.moving && a.fly.from == source
		})
		holdArt, holdMotion := a.holdArt, a.holdMotion
		cover := func() {
			widgets.ShowCover(func() widgets.Cover {
				cv := coverMemo.Get()
				var video *ui.VideoPlayer
				if active.Get() {
					video = a.motionPlayer(cv.motionURL)
				}
				return widgets.Cover{
					ArtTemplate:     cv.artURL,
					ArtPx:           int(size * 2),
					HoldArt:         holdArt,
					ArtKey:          artKey,
					UpdateArtSource: a.updateArtSource,
					EntityKey:       "job:" + jobID,
					Placeholder:     ParsePalette(cv.bg, "", "", "", "").Bg,
					Size:            size,
					Radius:          radiusControl,
					Color:           1,
					Video:           video,
					HoldVideo:       holdMotion,
				}
			})
		}
		frame.Children(cover)
		// Register once so evaluateFlightParts captures laid-out bounds each
		// flight frame without leaking duplicate wall copies or zero-size boxes.
		a.inScreen(ScreenQueue, func() {
			a.registerWall(&flightWallReg{id: jobID, el: frame, lift: lift, build: cover})
		})
	})
}

// dayClock says when something happened: "today 10:43", "yesterday
// 22:05", else the date.
func dayClock(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	same := func(a, b time.Time) bool {
		ay, am, ad := a.Date()
		by, bm, bd := b.Date()
		return ay == by && am == bm && ad == bd
	}
	switch {
	case same(t, now):
		return locales.TimeTodayAt(format.Clock(t))
	case same(t, now.AddDate(0, 0, -1)):
		return locales.TimeYesterdayAt(format.Clock(t))
	case t.Year() == now.Year():
		return locales.FormatDateShortUS(t)
	}
	return locales.FormatDateMedium(t)
}

func latestKicker(j *store.Job) string {
	if j.FinishedAt != nil {
		return locales.LatestDownloadFinished(dayClock(*j.FinishedAt, time.Now()))
	}
	return locales.LatestDownload()
}
