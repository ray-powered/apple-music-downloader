package ui

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/format"
)

// PanelWidth is the tray panel's width in DIPs.
const PanelWidth = 340

// panelMiniRows bounds the other jobs the panel lists under the album
// downloading now.
const panelMiniRows = 2

// Panel builds the tray icon's panel: how many downloads run, the album
// downloading now, today's count, the free space, the next jobs, and the
// way into the app.
func (a *App) Panel() {
	a.ensureSignals()
	c := ui.Current()
	a.sig.panelOpen = true
	ui.OnCleanup(func() { a.sig.panelOpen = false })
	if !a.sig.deferredDelta.Empty() {
		c.Post(func() {
			if a.sig.panelOpen {
				a.PanelOpened()
			}
		})
	}
	if a.sig.ctx == nil {
		a.attachCtx(c)
	}
	a.syncTextsLocale()
	closing := false
	pasteShortcut := func() {
		closing = true
		a.pasteLinkFromPanel()
	}
	a.keys.panelPaste = pasteShortcut
	ui.Shortcut(ui.Cmd, ui.KeyL, a.keys.panelPaste)
	ui.Shortcut(ui.Cmd, ui.KeyV, a.keys.panelPaste)

	s := a.Store
	var cancelPoll func()
	var poll func()
	poll = func() {
		s.WatchSystem(store.SystemDriftEvery)
		cancelPoll = c.After(store.SystemDriftEvery, poll)
	}
	poll()
	ui.Watch(func() uint64 {
		_ = a.sig.revServer.Get()
		_ = a.sig.revConn.Get()
		return s.Server.InvSeq()
	}, func(_, _ uint64) {
		if s.Server.SystemStale() {
			s.WatchSystem(store.SystemDriftEvery)
		}
	})
	ui.OnCleanup(func() {
		if cancelPoll != nil {
			cancelPoll()
		}
	})

	const etaRefreshEvery = 2 * time.Second
	var cancelETA func()
	ui.OnCleanup(func() {
		if cancelETA != nil {
			cancelETA()
		}
	})
	nowRunning := ui.NewMemo(func() bool {
		_ = a.sig.revJobStatus.Get()
		return s != nil && s.Now() != nil
	})
	ui.Effect(func() {
		running := nowRunning.Get()
		if cancelETA != nil {
			cancelETA()
			cancelETA = nil
		}
		if running {
			var tick func()
			tick = func() {
				a.bumpETA()
				cancelETA = c.After(etaRefreshEvery, tick)
			}
			cancelETA = c.After(etaRefreshEvery, tick)
		}
	})

	ui.OnCleanup(func() { a.forgetTheme(c) })
	a.syncTheme(c)
	ui.Watch(func() struct {
		mode     string
		themes   uint64
		draft    uint64
		osAccent style.Color
		font     string
	} {
		_ = c.Locale()
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		return struct {
			mode     string
			themes   uint64
			draft    uint64
			osAccent style.Color
			font     string
		}{
			mode:     a.sig.theme.Get(),
			themes:   a.sig.revThemes.Get(),
			draft:    a.sig.revThemeDraft.Get(),
			osAccent: c.Preferences().Accent,
			font:     a.effectiveUIFont(),
		}
	}, func(_, _ struct {
		mode     string
		themes   uint64
		draft    uint64
		osAccent style.Color
		font     string
	}) {
		a.syncTheme(c)
	})
	a.registerDarkMemo(c)

	vib := c.Vibrancy()
	c.Root().Style(style.Background(func() style.Color {
		if !vib.Get() && runtime.GOOS == "windows" {
			return adaptiveInk.Dialog
		}
		return style.Transparent
	}))
	box := ui.Column().Style(
		style.Padding(padCard), style.Gap(10),
		style.Dynamic(func() style.Attr {
			switch {
			case vib.Get():
				return style.Attr{}
			case runtime.GOOS == "windows":
				return style.Background(adaptiveInk.Dialog)
			default:
				return style.Of(style.Background(adaptiveInk.Dialog), style.Radius(radiusCard), style.BorderWidth(1), style.BorderColor(adaptiveInk.Line2))
			}
		}),
	)
	box.Children(func() {
		type headKey struct {
			running int
			queued  int
			local   bool
			phase   client.Phase
		}
		ui.DynamicOn(func() headKey {
			_ = a.sig.revJobStatus.Get()
			_ = a.sig.revConn.Get()
			_ = a.sig.appRuntime.Get()
			sum := s.Summary()
			return headKey{
				running: sum.Running,
				queued:  sum.Queued,
				local:   a.Settings.Mode == mode.Standalone,
				phase:   a.Store.Conn.Phase,
			}
		}, func(headKey) {
			sum := ui.Untrack(s.Summary)
			a.panelHead(sum)
		})
		type chipsKey struct {
			hasNow bool
			speed  string
			rem    string
			qual   string
			failed int
		}
		ui.DynamicOn(func() chipsKey {
			_ = a.sig.revJobStatus.Get()
			_ = a.sig.etaTick.Get()
			sum := s.Summary()
			if sum.Now == nil {
				return chipsKey{}
			}
			var sp string
			if v := sum.Now.ShownSpeed(c.Now()); v > 0 {
				sp = format.Rate(v)
			}
			return chipsKey{
				hasNow: true,
				speed:  sp,
				rem:    locales.FormatRemaining(sum.Now.RemainingAt(c.Now()).Round(time.Second)),
				qual:   jobQuality(sum.Now),
				failed: sum.FailedToday,
			}
		}, func(ck chipsKey) {
			if !ck.hasNow {
				return
			}
			ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
				if ck.speed != "" {
					uikit.Chip(ck.speed, style.Color{})
				}
				if ck.rem != "" {
					uikit.Chip(locales.PanelTimeLeft(ck.rem), style.Color{})
				}
				if ck.qual != "" {
					uikit.Chip(ck.qual, style.Color{})
				}
				if ck.failed > 0 {
					uikit.Chip(locales.PanelFailedToday(ck.failed), adaptiveInk.Bad)
				}
			})
		})
		ui.DynamicOn(func() string {
			_ = a.sig.revJobStatus.Get()
			if now := s.Summary().Now; now != nil {
				return now.ID
			}
			return ""
		}, func(nowID string) {
			if nowID == "" {
				return
			}
			j := ui.Untrack(func() *store.Job { return s.Job(nowID) })
			if j == nil {
				j = ui.Untrack(func() *store.Job { return s.Summary().Now })
			}
			if j != nil {
				a.panelNow(j, &closing)
			}
		})
		tracksTodayMemo := ui.NewMemo(func() int {
			_ = a.sig.revSummary.Get()
			return s.Summary().TracksToday
		})
		completedTodayMemo := ui.NewMemo(func() int {
			_ = a.sig.revSummary.Get()
			return s.Summary().CompletedToday
		})
		type diskCardKey struct {
			remote bool
			free   int64
			total  int64
		}
		diskMemo := ui.NewMemo(func() diskCardKey {
			_ = a.sig.revServer.Get()
			_ = a.sig.appRuntime.Get()
			var free, total int64
			if st := s.Server.DownloadsStorage(); st != nil {
				free, total = st.FreeBytes, st.TotalBytes
			}
			return diskCardKey{
				remote: a.Settings.Mode == mode.Remote,
				free:   free,
				total:  total,
			}
		})
		ui.Box().Style(style.Columns(style.Repeat(2, style.Fr(1))), style.Gap(8)).Children(func() {
			smallCard("today", locales.PanelToday(), func() {
				ui.Row().Style(style.Align(style.Baseline), style.Gap(3)).Children(func() {
					ui.Textf("%d", tracksTodayMemo).Style(uikit.DisplayStyle(22), style.SingleLine(true))
					ui.Text(locales.PanelTracksUnit()).Style(style.FontSize(22*0.44), style.FontWeight(600), style.TextColor(adaptiveInk.Muted), style.SingleLine(true))
				})
				metaTextFn(func() string {
					return locales.PanelDownloadsFinished(completedTodayMemo.Get())
				}, 10.5).Style(style.TextColor(adaptiveInk.Muted))
			})
			if files := a.BrowserFiles; files != nil && files.Watch != nil {
				status := files.SharedStatus()
				smallCard("files", locales.BrowserFilesTitle(), func() {
					ui.Text(func() string { return locales.BrowserFilesCount(status.Get().Count) }).
						Style(uikit.DisplayStyle(22), style.SingleLine(true), style.Ellipsis("…"))
					metaTextFn(func() string {
						s := status.Get()
						if s.State != "granted" && s.MirrorError == "" {
							return locales.BrowserFilesZip()
						}
						return s.Help()
					}, 10.5).Style(style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})
				return
			}
			ui.DynamicOn(diskMemo.Get, func(dk diskCardKey) {
				title := locales.PanelDisk()
				if dk.remote {
					title = locales.PanelServerDisk()
				}
				smallCard("disk", title, func() {
					if dk.total == 0 {
						uikit.BigValue("—", "", 22)
						return
					}
					v, unit := format.Scale(float64(dk.free))
					uikit.BigValue(format.Number(v, 2), locales.PanelFreeUnit(unit), 22)
					meter(1-float64(dk.free)/float64(dk.total), 5)
				})
			})
		})
		miniStore := ui.NewStore(a.snapshotPanelMini())
		a.sig.panelMiniStore = miniStore
		ui.OnCleanup(func() {
			if a.sig.panelMiniStore == miniStore {
				a.sig.panelMiniStore = nil
			}
		})
		ui.ForStore(miniStore, func(s panelMiniSnap) string { return s.ID }, func(item *ui.Store[panelMiniSnap]) {
			a.panelMini(item)
		})
		ui.Row().Style(style.Gap(8), style.Margin(2, 0, 0, 0)).Children(func() {
			button(buttonPlain, locales.PanelPasteLink(shortcutLabel), nil).Style(style.Grow(1)).OnClick(func() {
				closing = true
				a.pasteLinkFromPanel()
			})
			b := ui.ButtonBase().Key("open").Style(
				style.Grow(1), style.Height(30), style.Radius(radiusControl),
				style.Align(style.Center), style.Justify(style.Center),
				style.Background(adaptiveInk.Pill), style.Cursor(style.CursorPointer),
			)
			b.OnClick(func() {
				closing = true
				a.Act.ShowWindow()
			})
			b.Children(func() {
				ui.Text(locales.ActionOpenAMDL()).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(adaptiveInk.PillInk))
			})
		})
	})
	boxSize := box.Size()
	ui.Effect(func() {
		h := boxSize.Get().Height
		if closing || h <= 0 || h == a.panelH {
			return
		}
		a.panelH = h
		a.Act.FitPanel(h)
	})
}

// pasteLinkFromPanel pastes any Apple Music link or ISRC on the clipboard into
// home's field, focuses the field, and brings the main window forward.
// Unrelated clipboard text is ignored so passwords or random text are never
// sent to catalog search.
func (a *App) pasteLinkFromPanel() {
	a.pasteClipboardLink()
	a.FocusField()
	a.Act.ShowWindow()
}

func (a *App) pasteClipboardLink() {
	if a.Act == nil {
		return
	}
	clip := a.Act.ClipboardText()
	if strings.TrimSpace(clip) == "" {
		return
	}
	if parsed, ok := store.StandaloneISRC(clip); ok {
		a.clearSearchSelection()
		a.Store.SetOmniText(parsed.Canonical())
		return
	}
	links := store.FindLinks(clip)
	if len(links) == 0 {
		return
	}
	a.clearSearchSelection()
	if len(a.Store.Omni.Links) == 0 {
		a.Store.SetOmniText(strings.Join(links, "\n"))
		return
	}
	merged := make([]string, 0, len(a.Store.Omni.Links)+len(links))
	seen := make(map[string]bool, len(a.Store.Omni.Links)+len(links))
	for _, l := range a.Store.Omni.Links {
		if !seen[l.URL] {
			seen[l.URL] = true
			merged = append(merged, l.URL)
		}
	}
	for _, u := range links {
		if !seen[u] {
			seen[u] = true
			merged = append(merged, u)
		}
	}
	a.Store.SetOmniText(strings.Join(merged, "\n"))
}

func (a *App) clearSearchSelection() {
	if a.Store.Search.Artist.ID != "" {
		a.Store.OpenArtist("")
		a.artistFly.reset()
	}
	a.searchSel = ""
	a.searchKeyed = false
}

func (a *App) panelHead(sum store.Summary) {
	ui.Row().Style(style.Gap(8), style.Align(style.Baseline)).Children(func() {
		switch {
		case sum.Running > 0:
			uikit.BigValue(fmt.Sprint(sum.Running), "", 30)
			ui.Text(locales.PanelDownloading()).Style(style.FontWeight(600))
		case sum.Queued > 0:
			uikit.BigValue(fmt.Sprint(sum.Queued), "", 30)
			ui.Text(locales.PanelQueued()).Style(style.FontWeight(600))
		default:
			uikit.Display(locales.PanelAllDone(), 24).Style(style.SingleLine(true))
		}
		ui.Spacer()
		local := a.Settings.Mode == mode.Standalone
		switch a.Store.Conn.Phase {
		case client.Live:
			if local {
				uikit.Pill(pillOK, icCheck, locales.PanelLocalLive())
			} else {
				uikit.Pill(pillOK, icCheck, locales.PanelServerLive())
			}
		case client.Offline:
			if local {
				uikit.Pill(pillBad, icCross, locales.PanelLocalOffline())
			} else {
				uikit.Pill(pillBad, icCross, locales.PanelServerOffline())
			}
		default:
			uikit.Pill(pillWait, nil, locales.SidebarConnecting())
		}
	})
}

// panelNow is the album downloading now, on a wash of its own colors.
func (a *App) panelNow(initial *store.Job, closing *bool) {
	jobID := initial.ID
	curJob := func() *store.Job {
		if cur := a.Store.Job(jobID); cur != nil {
			return cur
		}
		return initial
	}
	type nowColors struct {
		pal         Palette
		light, deep style.Color
		t1, t2      style.Color
		accent      style.Color
	}
	c := ui.Current()
	colors := ui.NewMemo(func() nowColors {
		_ = a.sig.revJobStatus.Get()
		rk := a.rawTokens(c)
		pal := jobPalette(curJob(), false)
		nc := nowColors{pal: pal, t1: rk.Fg, t2: rk.Muted, accent: AccentFor(pal, rk)}
		if pal.OK {
			nc.light, nc.deep = backdropColors(rk.Raise, pal.Bg, 0.55, style.Hex("#05104b"), 0.6, 0.55, rk.Dark, false)
			topBg, botBg := rk.Raise.Mix(nc.light, 0.55), rk.Raise.Mix(nc.deep, 0.55)
			nc.t1 = ReadableOn(pal.Text1, rk, rk.Raise, topBg, botBg)
			nc.t2 = ReadableOn(pal.Text2, rk, rk.Raise, topBg, botBg)
			nc.accent = nc.t1.Mix(nc.accent, 0.3)
		}
		return nc
	})
	card := ui.ButtonBase().Key("now").Style(
		style.Padding(8), style.Gap(12), style.Radius(radiusControl),
		style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer),
		style.Dynamic(func() style.Attr {
			nc := colors.Get()
			if nc.pal.OK {
				return ui.GradientFill(ui.LinearGradient{
					From: nc.light.Alpha(0.55), To: nc.deep.Alpha(0.55), Angle: 135,
				})
			}
			return style.Background(adaptiveInk.Raise2)
		}),
	).Label(locales.SidebarDownloadingNow())
	card.OnClick(func() {
		a.OpenJob(jobID)
		*closing = true
		a.Act.ShowWindow()
	})
	card.Children(func() {
		widgets.ShowCover(func() widgets.Cover {
			_ = a.sig.revJobStatus.Get()
			j := curJob()
			p := jobPalette(j, false)
			return widgets.Cover{
				ArtTemplate:     j.ArtworkURL,
				ArtPx:           112,
				HoldArt:         a.holdArt,
				ArtKey:          artKey,
				UpdateArtSource: a.updateArtSource,
				EntityKey:       "job:" + jobID,
				Placeholder:     p.Bg,
				Size:            56,
				Radius:          radiusInner,
				Color:           1,
			}
		})
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(5)).Children(func() {
			ui.Text(func() string {
				_ = a.sig.revJobStatus.Get()
				return curJob().Name()
			}).Style(style.FontSize(14), style.FontWeight(700), style.TextColor(func() style.Color { return colors.Get().t1 }), style.SingleLine(true), style.Ellipsis("…"))
			uikit.MonoFn(func() string {
				_ = a.sig.revJobStatus.Get()
				return curJob().By()
			}, 10.5).Style(style.TextColor(func() style.Color { return colors.Get().t2 }), style.Ellipsis("…"))
			albumProgressFn(func() *store.Job {
				_ = a.jobRev(jobID)
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.etaTick.Get()
				return curJob()
			}, "panel-now", 5,
				func() style.Color { return colors.Get().t1 },
				func() style.Color { return colors.Get().t1.Alpha(0.18) },
				func() style.Color { return colors.Get().accent },
				func() style.Color { return colors.Get().t2 },
				10.5, false,
			)
		})
	})
}

// panelMini is one more running or queued job, small.
func (a *App) panelMini(item *ui.Store[panelMiniSnap]) {
	jobID := item.Peek().ID
	curJob := func() *store.Job {
		if cur := a.Store.Job(jobID); cur != nil {
			return cur
		}
		return item.Peek().asJob()
	}
	coverMemo := item.Select(func(st *panelMiniSnap) struct {
		url string
		bg  string
	} {
		return struct {
			url string
			bg  string
		}{
			url: st.ArtworkURL,
			bg:  st.BgColor,
		}
	})
	nameMemo := item.Select(func(st *panelMiniSnap) string { return st.asJob().Name() })
	byMemo := item.Select(func(st *panelMiniSnap) string { return st.asJob().By() })
	queuedMemo := item.Select(func(st *panelMiniSnap) bool { return st.Status == domain.JobQueued })
	doneMemo := item.Select(func(st *panelMiniSnap) int { return st.Done })
	totalMemo := item.Select(func(st *panelMiniSnap) int { return st.TotalItems })
	pctMemo := item.Select(func(st *panelMiniSnap) int { return st.Percent })
	ui.Row().Key(jobID).Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		widgets.ShowCover(func() widgets.Cover {
			cv := coverMemo.Get()
			pal := ParsePalette(cv.bg, "", "", "", "")
			return widgets.Cover{
				ArtTemplate:     cv.url,
				ArtPx:           64,
				HoldArt:         a.holdArt,
				ArtKey:          artKey,
				UpdateArtSource: a.updateArtSource,
				EntityKey:       "job:" + jobID,
				Placeholder:     pal.Bg,
				Size:            32,
				Radius:          radiusInner,
				Color:           1,
			}
		})
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(nameMemo.Get).Style(style.FontSize(12.5), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
			ui.Row().Children(func() {
				uikit.MonoFn(byMemo.Get, 10.5).Style(style.TextColor(adaptiveInk.Muted), style.Shrink(1), style.Ellipsis("…"))
				ui.Spacer()
				ui.Show(queuedMemo.Get, func() {
					uikit.MetaText(locales.PanelQueuedLower(), 10.5).Style(style.TextColor(adaptiveInk.Muted))
				}, func() {
					ui.Textf("%d/%d · %d%%", doneMemo, totalMemo, pctMemo).Style(uikit.MetaStyle(10.5), style.TextColor(adaptiveInk.Muted))
				})
			})
			c := ui.Current()
			widgets.ShowAlbumBar("mini", func() widgets.AlbumBar {
				_ = a.jobRev(jobID)
				_ = a.sig.revJobStatus.Get()
				j := curJob()
				pal := jobPalette(j, false)
				queued := j.Status == domain.JobQueued
				al, resolving := a.jobAlbum(j)
				return widgets.AlbumBar{
					Album: al, Completed: adaptiveInk.OK, Skipped: adaptiveInk.Skip, Failed: adaptiveInk.Bad, Cancelled: adaptiveInk.Muted,
					Working: AccentFor(pal, a.rawTokens(c)), Live: adaptiveInk.Fg.Alpha(0.32), Track: adaptiveInk.Track,
					Resolving: resolving && !queued, Height: 3,
				}
			})
		})
	})
}

// smallCard is one of the panel's two small cards.
func smallCard(key, title string, body func()) {
	ui.Column().Key(key).Style(uikit.StSmallCard).Children(func() {
		ui.Text(title).Style(uikit.StSmallCardTitle)
		body()
	})
}
