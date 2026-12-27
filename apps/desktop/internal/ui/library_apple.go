package ui

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/region"
	"amdl/apps/desktop/internal/store"
	playerui "amdl/apps/desktop/internal/ui/player"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// appleSyncBar is the Apple library's lists and its last sync, with Sync
// now.
func (a *App) appleSyncBar(compact func() bool) {
	s := a.Store
	ui.Show(func() bool {
		_ = a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		if compact() {
			return false
		}
		st := s.Library.AppleEntry()
		return st != nil && st.Current == nil && st.LastSync != nil && st.LastSync.FinishedAt != nil
	}, func() {
		lastSynced := ui.Untrack(func() string {
			st := s.Library.AppleEntry()
			if st == nil || st.LastSync == nil || st.LastSync.FinishedAt == nil {
				return ""
			}
			return locales.LibrarySyncedAgo(ago(*st.LastSync.FinishedAt))
		})
		ui.Text(func() string {
			_ = a.sig.revLibrary.Get()
			_ = a.sig.revLibraryUI.Get()
			st := s.Library.AppleEntry()
			if st != nil && st.LastSync != nil && st.LastSync.FinishedAt != nil {
				lastSynced = locales.LibrarySyncedAgo(ago(*st.LastSync.FinishedAt))
			}
			return lastSynced
		}).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), a.fadePresence())
	})
	ui.Show(a.cloudAvailable, func() {
		ui.DynamicOn(a.isPhone, func(phone bool) {
			upLabel := locales.CloudOpen()
			if phone {
				button(buttonPlain, "", icUpload).Key("cloud-upload-open").Label(upLabel).Tooltip(upLabel).
					Style(style.Width(38), style.Height(38), style.Padding(0)).
					OnClick(func() { a.openCloudUpload() })
				return
			}
			button(buttonPlain, upLabel, icUpload).Key("cloud-upload-open").OnClick(func() { a.openCloudUpload() })
		})
	})
	a.appleDownloadAllButton()
	ui.DynamicOn(func() struct {
		syncing bool
		phone   bool
	} {
		_ = a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		return struct {
			syncing bool
			phone   bool
		}{syncing: s.Library.AppleSyncing(), phone: a.isPhone()}
	}, func(st struct {
		syncing bool
		phone   bool
	}) {
		text := locales.LibrarySyncNow()
		if st.syncing {
			text = locales.LibrarySyncing()
		}
		var btn ui.Element
		if st.phone {
			btn = uikit.ButtonOff(buttonPlain, "", icSync, st.syncing).Label(locales.LibrarySyncNowLabel()).Tooltip(text).
				Style(style.Width(38), style.Height(38), style.Padding(0))
		} else {
			btn = uikit.ButtonRooms(buttonPlain, text, icSync, st.syncing, locales.LibrarySyncNow(), locales.LibrarySyncing()).Label(locales.LibrarySyncNowLabel())
		}
		btn.OnClick(func() {
			if !st.syncing {
				s.SyncApple()
				a.Sync()
			}
		})
	})
}

// libraryPadX is the room either side of the Library's lists on desktop.
const libraryPadX = 18

func (a *App) libraryGutterX() float32 {
	if a.isPhone() {
		return 16
	}
	return libraryPadX
}

// beginAppleStageSwitch records the clicked capsule direction for apple-stage's
// shared blur-out / crisp-slide-in stage transition and opens a bounded motion
// capture when the debugger is open.
func (a *App) beginAppleStageSwitch(dir int, label string) {
	f := &a.lib
	f.slideDir = dir
	if c := a.uiCtx(); c != nil {
		f.slideAt = c.Now()
	} else {
		f.slideAt = time.Time{}
	}
	if a.PageMotion && dir != 0 {
		a.beginMotionCapture(label, stageSwitchCaptureWindow)
	}
}

func appleKindDebugName(kind string) string {
	switch kind {
	case "music-videos":
		return locales.FieldGroupMusicVideos()
	case "songs":
		return locales.SearchGroupSongs()
	case "playlists":
		return locales.SearchGroupPlaylists()
	default:
		return locales.SearchGroupAlbums()
	}
}

type appleStageKey struct {
	kind    string
	account string
	state   string
}

var (
	appleSongTitle    = style.Of(style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
	appleTileTitle    = style.Of(style.FontSize(13), style.FontWeight(600), style.Ellipsis("…"), style.MaxLines(2))
	appleTileSubtitle = style.Of(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"))
)

// A cold browser viewport can introduce over a hundred Canvas labels.
// Shape the first screen while the covers load, then use the entry
// transition's transparent frames to rasterize those labels. Ready pages
// (including a back navigation) bypass this work entirely.
func (a *App) appleGridStage(stage func() appleStageKey, filter func() string) func() appleStageKey {
	return a.appleGridStageWith(stage, filter, nil)
}

func (a *App) appleGridStageWith(stage func() appleStageKey, filter func() string, filterCache *appleFilterCache) func() appleStageKey {
	web := a.BrowserConsole || runtime.GOOS == "js"
	if !a.PageMotion {
		return stage
	}
	c := ui.Current()
	shown := ui.NewSignal(appleStageKey{})
	ui.Watch(stage, func(next, prev appleStageKey) {
		if !a.PageMotion || c.Preferences().ReduceMotion || prev.state != "reading" || next.state != "list" || prev.kind != next.kind || prev.account != next.account || c.WindowHidden().Peek() {
			shown.Set(next)
			return
		}
		st := a.appleListState(next.account, next.kind)
		if st.Y() != 0 || st.Scrolling() {
			shown.Set(next)
			return
		}
		query := filter()
		items := filterCache.filter(a.sig.revLibrary.Peek(), a.Store.Library.Apple.Items, query)
		height := c.Size().Peek().Height
		width := a.pageWidth()
		// Song labels are first measured without a width.
		size := float32(0)
		cols := 1
		n := 1 + int(height/appleSongRowHeight)
		if next.kind != "songs" {
			w := width - 2*libraryPadX
			size = uikit.TileSize(w)
			cols = min(maxAppleGridCols, uikit.TileColumns(w))
			n = (1 + int(height/(size+appleGridRowChrome))) * cols
		}
		n = min(n, len(items))
		visible := items[:n]
		// Fractional columns use different subpixel glyphs. Each batch
		// must continue at the same column the list would paint.
		grid := appleLabelGrid{
			kind: next.kind, count: n, columns: cols, size: size,
			left: c.Size().Peek().Width - width + libraryPadX,
		}
		if grid.kind == "songs" {
			grid.left += 40 + 12 // cover and gap in appleRow
		}
		changed := func() bool {
			return !a.PageMotion || c.Preferences().ReduceMotion || c.WindowHidden().Peek() || st.Y() != 0 || st.Scrolling() || filter() != query || a.pageWidth() != width || c.Size().Peek().Height != height
		}
		if !web {
			// The native list can mount immediately. Fill the atlas a few
			// labels at a time during the existing transparent part of entry,
			// starting on the next frame so it never stacks on the mount frame.
			shown.Set(next)
			until := c.Now().Add(a.tune.scaleDuration(uikit.StageSwitchEnterTransition.Animation.Delay))
			first := true
			ui.OnFrame(func(f ui.Frame) bool {
				if first {
					first = false
					return !changed()
				}
				if !f.Now.Before(until) || changed() {
					visible = nil
					return false
				}
				visible = grid.warm(c, visible, true)
				return len(visible) > 0
			})
			return
		}
		if next.kind == "songs" {
			grid.warm(c, visible, false)
			shown.Set(next)
			return
		}
		if n <= 9 {
			shown.Set(next)
			return
		}
		// Queue the visible covers before shaping. Their loaders already bound
		// concurrency and cancel pending work when all the holds go away.
		px := a.tileArtPixels(c, size)
		var holds []func()
		for _, it := range visible {
			if _, drop := a.holdArt(it.ArtworkURL, px); drop != nil {
				holds = append(holds, drop)
			}
		}
		release := func() {
			for _, drop := range holds {
				drop()
			}
			holds = nil
		}
		ui.OnCleanup(release)
		// OnFrame can run in the same frame as the response. Start shaping
		// there so we never stack two batches or mount a cold grid on top
		// of the first batch.
		pending := visible
		var until time.Time
		ui.OnFrame(func(f ui.Frame) (again bool) {
			defer func() {
				if !again {
					// OnFrame keeps its callback until the stage changes. Avoid
					// pinning a whole filtered library through the first rows.
					pending, visible = nil, nil
					release()
				}
			}()
			// A changed viewport or query takes precedence over speculative work.
			if changed() {
				shown.Set(next)
				return false
			}
			if len(pending) > 0 {
				// On Wasm, rasterize glyphs alongside shaping in small 1.5ms
				// slices before revealing large grids (e.g. 4K wide screens) so
				// first paint never stalls on a burst of Canvas2D getImageData
				// readbacks and atlas uploads.
				pending = grid.warm(c, pending, runtime.GOOS == "js")
				// A small grid can finish in layout on the next frame.
				if n <= 30 && runtime.GOOS != "js" {
					pending = nil
				}
				return true
			}
			if shown.Peek() != next {
				shown.Set(next)
				until = f.Now.Add(a.tune.scaleDuration(uikit.StageSwitchEnterTransition.Animation.Delay))
				return true
			}
			if len(holds) > 0 {
				// The mounted tiles have their own holds. Leave this frame for
				// the extra rows that prepare for keyboard navigation.
				release()
				return a.PageMotion && f.Now.Before(until)
			}
			if !a.PageMotion || !f.Now.Before(until) {
				return false
			}
			visible = grid.warm(c, visible, true)
			return len(visible) > 0
		})
	})
	return shown.Get
}

type appleLabelGrid struct {
	kind           string
	count, columns int
	left, size     float32
}

// Keep the same text, wrapping width and colours as the mounted tile.
// Limiting work by both time and count also bounds bursts of cache hits.
func (g appleLabelGrid) warm(c *ui.Context, items []domain.AppleLibraryItem, raster bool) []domain.AppleLibraryItem {
	budget := 1500 * time.Microsecond
	limit := 8
	if runtime.GOOS != "js" && raster {
		budget = 1000 * time.Microsecond
		limit = 4
	}
	start := time.Now()
	for range min(limit, len(items)) {
		column := (g.count - len(items)) % g.columns
		x := g.left + float32(column)*(g.size+tileGap)
		it := items[0]
		items = items[1:]
		var name, sub string
		title := appleTileTitle
		if g.kind == "songs" {
			title, name, sub = appleSongTitle, it.Name, appleSongSubtitle(it)
		} else {
			name, sub = appleTileMeta(g.kind, it)
		}
		text := c.ShapeText(name, title, g.size)
		if raster {
			c.PrepareTextAt(text, x, adaptiveInk.Fg)
		}
		if sub != "" {
			text := c.ShapeText(sub, appleTileSubtitle, g.size)
			if raster {
				c.PrepareTextAt(text, x, adaptiveInk.Muted)
			}
		}
		if time.Since(start) >= budget {
			break
		}
	}
	if len(items) == 0 {
		return nil
	}
	return items
}

var libraryKinds = store.AppleKinds

// appleList renders the signed-in Apple Music library lists and filter bar.
func (a *App) appleList() {
	c := ui.Current()
	s := a.Store
	l := &s.Library
	f := &a.lib
	f.slideDir = 0
	f.slideAt = time.Time{}
	appleSig, filterSig := f.appleSig, f.filterSig

	// Mirror external store/plain-field updates into library signals without
	// overwriting in-flight user typing on unrelated SSE ticks.
	ui.Watch(func() uint64 { return a.sig.revLibrary.Get() ^ (a.sig.revLibraryUI.Get() << 32) }, func(_, _ uint64) {
		if idx := slices.Index(libraryKinds, l.Kind()); idx >= 0 && idx != f.apple {
			f.apple = idx
		}
		if appleSig.Peek() != f.apple {
			appleSig.Set(f.apple)
		}
		if f.filter != f.lastSyncedFilter {
			f.setFilter(f.filter)
		}
	})

	// React to kind segmented control clicks.
	ui.Watch(appleSig.Get, func(next, _ int) {
		if next < 0 || next >= len(libraryKinds) {
			return
		}
		wantKind := libraryKinds[next]
		if next == f.apple && l.Kind() == wantKind {
			return
		}
		prev := f.apple
		prevKind := l.Kind()
		if prev >= 0 && prev < len(libraryKinds) {
			prevKind = libraryKinds[prev]
		}
		f.apple = next
		a.beginAppleStageSwitch(uikit.SwitchDir(prev, next), appleKindDebugName(prevKind)+" → "+appleKindDebugName(wantKind))
		f.setFilter("")
		s.SetAppleKind(wantKind)
		a.Sync()
	})

	// Mirror user filter input into f.filter synchronously.
	ui.Watch(filterSig.Get, func(v, _ string) { f.updateFilter(v) })

	// Poll sync status while a backend Apple library sync pass is running so
	// progress bars stay live and newly synced items stream into the view.
	hidden := c.WindowHidden()
	syncingSig := ui.NewMemo(func() bool {
		_ = a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		return l.AppleSyncing()
	})
	pollTick := ui.NewSignal(uint64(0))
	var cancelPoll func()
	ui.OnCleanup(func() {
		if cancelPoll != nil {
			cancelPoll()
		}
	})
	ui.Effect(func() {
		_ = pollTick.Get()
		if cancelPoll != nil {
			cancelPoll()
			cancelPoll = nil
		}
		if hidden.Get() || a.sig.screen.Get() != ScreenLibrary {
			if a.sig.screen.Peek() != ScreenLibrary {
				f.slideDir = 0
				f.slideAt = time.Time{}
			}
			return
		}
		every := store.AppleSyncIdlePollEvery
		if syncingSig.Get() {
			every = store.AppleSyncPollEvery
		}
		cancelPoll = c.After(every, func() {
			s.PollAppleSync()
			pollTick.Set(pollTick.Peek() + 1)
		})
	})

	filterCache := &appleFilterCache{}
	curFilter := func() string {
		_ = a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		return f.currentFilter(true)
	}

	curState := func() string {
		rev := a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		items := filterCache.filter(rev, l.Apple.Items, curFilter())
		st := l.AppleEntry()
		syncing := st != nil && st.Current != nil
		switch {
		case l.AppleStatus == store.SearchFailed:
			return "failed"
		case len(l.Apple.Items) > 0:
			if len(items) == 0 {
				return "nomatch"
			}
			return "list"
		case syncing:
			return "syncing"
		case l.AppleStatus != store.SearchReady:
			return "reading"
		case st != nil && st.State == "failed" && st.LastSync != nil && st.LastSync.Error != "":
			return "sync_failed"
		default:
			return "empty"
		}
	}

	ui.DynamicOn(a.isPhone, func(phone bool) {
		appleTabs := []string{locales.SearchGroupAlbums(), locales.SearchGroupSongs(), locales.SearchGroupPlaylists(), locales.FieldGroupMusicVideos()}
		if phone {
			// On 390px narrow screens, keep the 4 category tabs on Row 1 and
			// place the region switcher beside the filter field on Row 2 so the
			// region pill is never clipped at the right edge (c07-web-dual-14).
			ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.ZIndex(1), style.Padding(0, 16, 10, 16)).Children(func() {
				uikit.ScrollXStrip("library-tabs-scroll", func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						uikit.Segmented("apple", f.appleSig, appleTabs, nil)
					})
				}).Style(style.Width(style.Fill))
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					a.appleFilterField()
					a.appleAccounts()
				})
			})
			return
		}
		ui.Row().Style(style.Padding(0, libraryPadX, 10, libraryPadX), style.ZIndex(1), style.Gap(8), style.Align(style.Center)).Children(func() {
			uikit.Segmented("apple", f.appleSig, appleTabs, nil)
			ui.Show(func() bool {
				_ = a.sig.revLibrary.Get()
				_ = a.sig.revLibraryUI.Get()
				return len(l.Apple.Items) > 0
			}, func() {
				metaTextFn(func() string {
					rev := a.sig.revLibrary.Get()
					_ = a.sig.revLibraryUI.Get()
					total := max(l.Apple.Total, len(l.Apple.Items))
					if l.AppleLoadingMore && len(l.Apple.Items) < total {
						return locales.LibraryLoadingMore(len(l.Apple.Items), total)
					}
					count := appleKindCount(l.AppleKind, total)
					if q := curFilter(); strings.TrimSpace(q) != "" {
						count = locales.LibraryCountFiltered(len(filterCache.filter(rev, l.Apple.Items, q)), count)
					}
					return count
				}, 11.5).Style(style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.NoShrink(true), style.FontFeatures("tnum"))
			})
			ui.Spacer()
			a.appleFilterField()
			a.appleAccounts()
		})
	})

	// Compact sync progress strip while items are already visible and syncing
	// continues in the background (avoids duplicating the centered sync card).
	ui.Show(func() bool {
		_ = a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		return l.AppleSyncing() && len(l.Apple.Items) > 0
	}, func() {
		a.appleSyncProgressBanner()
	})

	activeSlideDir := func() int {
		if f.slideDir == 0 {
			return 0
		}
		if !f.slideAt.IsZero() && c.Now().Sub(f.slideAt) > a.tune.scaleDuration(220*time.Millisecond) {
			return 0
		}
		return f.slideDir
	}

	stage := ui.Box().Key("apple-stage").Style(style.Grow(1), style.MinHeight(0), style.ClipInset(style.Inset{Top: -toolbarGlassHeight}))
	a.bindSwitchStage(stage, activeSlideDir, true)
	mounted := false
	stage.Children(func() {
		ui.DynamicOn(a.appleGridStageWith(func() appleStageKey {
			_ = a.sig.revLibrary.Get()
			_ = a.sig.revLibraryUI.Get()
			return appleStageKey{kind: l.AppleKind, account: l.AppleAccount, state: curState()}
		}, curFilter, filterCache), func(sk appleStageKey) {
			enterMode := stageEnterNone
			if mounted && sk.state != "reading" {
				enterMode = uikit.StageEnterForDir(activeSlideDir(), true)
			}
			mounted = true
			attrs := []style.Attr{
				style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
			}
			if a.PageMotion {
				attrs = append(attrs, a.stageSwitchMotion(enterMode, true))
			}
			shown := ui.Column().Key(sk.kind + "/" + sk.account + "/" + sk.state).Style(attrs...)
			shown.Children(func() {
				switch sk.state {
				case "failed":
					a.appleUnavailableView()
				case "sync_failed":
					a.appleSyncFailedView()
				case "syncing":
					a.appleSyncingView()
				case "reading":
					a.appleReadingSkeleton(sk.kind)
				case "empty":
					searchMessage(icLibrary, locales.LibraryNothingHere(), "")
				case "nomatch":
					ui.DynamicOn(func() string {
						return strings.TrimSpace(curFilter())
					}, func(q string) {
						searchMessage(icSearch, locales.LibraryNoMatches(q), "")
					})
				case "list":
					if sk.kind == "songs" {
						a.appleSongsFor(sk.account, curFilter, filterCache)
						return
					}
					a.appleGridFor(sk.account, sk.kind, curFilter, filterCache)
				}
			})
		})
	})
}

type appleSyncProgressSnap struct {
	fraction float32 // <0 means indeterminate
	detail   string
}

func clampUnit(v float32) float32 {
	return min(max(v, 0), 1)
}

func appleSyncProgress(st *client.AppleLibraryAccountStatus) appleSyncProgressSnap {
	if st == nil || st.Current == nil {
		return appleSyncProgressSnap{fraction: -1}
	}
	cur := st.Current
	if cur.Phase == "connecting" {
		return appleSyncProgressSnap{fraction: -1, detail: locales.LibrarySyncingConnecting()}
	}
	if cur.Phase == "playlist_tracks" || cur.Kind == "playlist_tracks" {
		if cur.PlaylistsTotal > 0 {
			done := min(cur.PlaylistsDone, cur.PlaylistsTotal)
			frac := clampUnit(float32(done) / float32(cur.PlaylistsTotal))
			if frac < 0.03 {
				frac = 0.03
			}
			return appleSyncProgressSnap{
				fraction: frac,
				detail:   locales.LibrarySyncingPlaylists(done, cur.PlaylistsTotal),
			}
		}
		return appleSyncProgressSnap{fraction: -1, detail: locales.LibrarySyncingLists()}
	}

	readOf := func(kind string) int {
		r := cur.ItemsRead[kind]
		if c := st.Counts[kind]; c > r {
			r = c
		}
		return r
	}

	var sumRead, sumTotal int
	var parts []string
	kindLabels := []struct {
		key   string
		label string
	}{
		{"albums", locales.SearchGroupAlbums()},
		{"songs", locales.SearchGroupSongs()},
		{"playlists", locales.SearchGroupPlaylists()},
		{"music-videos", locales.FieldGroupMusicVideos()},
	}
	for _, kl := range kindLabels {
		tot := cur.Totals[kl.key]
		if tot <= 0 {
			continue
		}
		rd := min(readOf(kl.key), tot)
		sumRead += rd
		sumTotal += tot
		parts = append(parts, locales.LibrarySyncCountPair(kl.label, rd, tot))
	}
	if artTot := cur.Totals["artists"]; artTot > 0 {
		sumRead += min(readOf("artists"), artTot)
		sumTotal += artTot
	}

	if sumTotal > 0 {
		frac := clampUnit(float32(sumRead) / float32(sumTotal))
		if frac < 0.03 {
			frac = 0.03
		}
		if frac > 0.99 {
			frac = 0.99
		}
		detail := uikit.JoinParts(parts)
		if detail == "" {
			detail = locales.LibrarySyncingLists()
		}
		return appleSyncProgressSnap{fraction: frac, detail: detail}
	}
	if cur.PagesRead > 0 {
		return appleSyncProgressSnap{fraction: -1, detail: locales.LibrarySyncingPages(cur.PagesRead)}
	}
	return appleSyncProgressSnap{fraction: -1, detail: locales.LibrarySyncingLists()}
}

func appleProgressBar(fracFn func() float32, height float32) {
	c := ui.Current()
	ui.DynamicOn(func() [2]bool {
		return [2]bool{fracFn() >= 0, c.Preferences().ReduceMotion}
	}, func(mode [2]bool) {
		determinate, reduced := mode[0], mode[1]
		track := ui.Box().Style(
			style.Width(style.Fill), style.Height(height), style.Radius(radiusFull),
			style.Background(adaptiveInk.Track), style.Overflow(style.Clip),
		)
		track.Children(func() {
			if determinate {
				if reduced {
					ui.Box().Style(
						style.Height(height), style.Radius(radiusFull), style.Background(adaptiveInk.Accent),
						style.Width(func() style.Length { return style.Percent(clampUnit(fracFn()) * 100) }),
					)
					return
				}
				fill := ui.AnimateTo(func() float32 { return clampUnit(fracFn()) }, ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut})
				ui.Box().Style(
					style.Height(height), style.Radius(radiusFull), style.Background(adaptiveInk.Accent),
					style.Width(func() style.Length { return style.Percent(fill.Get() * 100) }),
				)
				return
			}
			if reduced {
				ui.Box().Style(style.Width(style.Percent(32)), style.Height(height), style.Radius(radiusFull), style.Background(adaptiveInk.Accent.Alpha(0.65)))
				return
			}
			sweep := ui.Loop(1300*time.Millisecond, ui.EaseInOut)
			ui.Box().Style(
				style.Position(style.Absolute), style.Top(0), style.Bottom(0),
				style.Width(style.Percent(32)), style.Radius(radiusFull), style.Background(adaptiveInk.Accent),
				style.Left(func() style.Length { return style.Percent(-32 + sweep.Get()*132) }),
			)
		})
	})
}

func (a *App) appleSyncingView() {
	l := &a.Store.Library
	snap := func() appleSyncProgressSnap {
		_ = a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		return appleSyncProgress(l.AppleEntry())
	}
	ui.Column().Key("apple-syncing").Style(
		style.Grow(1), style.Align(style.Center), style.Justify(style.Center),
		style.Padding(0, 24, 40, 24), style.Gap(12),
	).Children(func() {
		ui.Icon(icSync).Style(style.FontSize(26), style.TextColor(adaptiveInk.Accent))
		ui.Text(locales.LibrarySyncingTitle()).Style(style.FontSize(15), style.FontWeight(650), style.TextAlign(style.Center))
		ui.Box().Style(style.Width(320), style.MaxWidth(style.Fill)).Children(func() {
			appleProgressBar(func() float32 { return snap().fraction }, 5)
		})
		ui.Text(func() string { return snap().detail }).Style(
			style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.FontFeatures("tnum"),
			style.MaxWidth(440), style.TextAlign(style.Center),
		)
		ui.Text(locales.LibrarySyncingHint()).Style(
			style.FontSize(11.5), style.TextColor(adaptiveInk.Faint), style.TextAlign(style.Center),
		)
	})
}

func (a *App) appleSyncProgressBanner() {
	l := &a.Store.Library
	lastSnap := ui.Untrack(func() appleSyncProgressSnap {
		return appleSyncProgress(l.AppleEntry())
	})
	snap := func() appleSyncProgressSnap {
		_ = a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		st := l.AppleEntry()
		if st != nil && st.Current != nil {
			lastSnap = appleSyncProgress(st)
			return lastSnap
		}
		// Keep the last visible progress copy during the collapse exit instead
		// of blanking the label or jumping back to an indeterminate bar.
		if lastSnap.fraction >= 0 {
			lastSnap.fraction = 1
		}
		return lastSnap
	}
	syncWrap := ui.Box().Key("apple-sync-banner-wrap").Style(style.ZIndex(1),
		style.Dynamic(func() style.Attr {
			padX := a.libraryGutterX()
			return style.Padding(0, padX, 10, padX)
		}),
		a.revealMotion(),
	)
	a.glassSurface(syncWrap)
	syncWrap.Children(func() {
		ui.DynamicOn(a.isPhone, func(phone bool) {
			if phone {
				uikit.InlineBannerColumn("apple-sync-banner", bannerSurface, style.Padding(8, 12)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Icon(icSync).Style(style.FontSize(13), style.TextColor(adaptiveInk.Accent), style.NoShrink(true))
						ui.Text(locales.LibrarySyncingBanner()).Style(style.FontSize(12.5), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
						ui.Text(func() string { return snap().detail }).Style(
							style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.FontFeatures("tnum"),
							style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0),
						)
					})
					ui.Box().Style(style.Width(style.Fill)).Children(func() {
						appleProgressBar(func() float32 { return snap().fraction }, 4)
					})
				})
				return
			}
			uikit.InlineBanner("apple-sync-banner", bannerSurface).Children(func() {
				ui.Icon(icSync).Style(style.FontSize(13), style.TextColor(adaptiveInk.Accent), style.NoShrink(true))
				ui.Text(locales.LibrarySyncingBanner()).Style(style.FontSize(12.5), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
				ui.Text(func() string { return snap().detail }).Style(
					style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.FontFeatures("tnum"),
					style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0),
				)
				ui.Box().Style(style.Width(136), style.NoShrink(true)).Children(func() {
					appleProgressBar(func() float32 { return snap().fraction }, 4)
				})
			})
		})
	})
}

func (a *App) appleReadingSkeleton(kind string) {
	l := &a.Store.Library
	ui.Show(func() bool {
		_ = a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		return a.waited(true, l.AppleReadSince)
	}, func() {
		ui.DynamicOn(a.isPhone, func(phone bool) {
			padX := float32(libraryPadX)
			if phone {
				padX = 16
			}
			if kind == "songs" {
				ui.Column().Key("apple-skeleton-songs").Style(style.Padding(0, padX)).Children(func() {
					for i := range 8 {
						ui.Row().Key(i).Style(
							style.Padding(8, 0), style.Gap(12), style.Align(style.Center),
							style.BorderColor(adaptiveInk.Line), style.BorderWidth(0, 0, 1, 0),
						).Children(func() {
							uikit.Skeleton(40, 40)
							ui.Column().Style(style.Grow(1), style.Gap(6)).Children(func() {
								uikit.Skeleton(float32(140+(i*47)%140), 12)
								uikit.Skeleton(float32(90+(i*31)%100), 10)
							})
						})
					}
				})
				return
			}
			width := ui.Untrack(a.pageWidth) - 2*padX
			cols, size := uikit.TileColumns(width), uikit.TileSize(width)
			if cols <= 0 {
				cols = 1
			}
			ui.Column().Key("apple-skeleton-grid").Style(style.Padding(appleGridTopInset(kind), padX, 0, padX), style.Gap(appleGridGapY)).Children(func() {
				for r := range 2 {
					ui.Row().Key(r).Style(style.Gap(tileGap)).Children(func() {
						for c := range cols {
							ui.Column().Key(c).Style(style.Width(size), style.Gap(10)).Children(func() {
								uikit.Skeleton(size, size).Style(style.Radius(radiusCover))
								ui.Column().Style(style.Gap(5)).Children(func() {
									uikit.Skeleton(size*0.78, 12)
									uikit.Skeleton(size*0.52, 10)
								})
							})
						}
					})
				}
			})
		})
	})
}

func (a *App) appleUnavailableView() {
	l := &a.Store.Library
	st := l.AppleEntry()
	reason := ""
	if st != nil {
		reason = st.Reason
	}
	help := l.AppleErr
	canOpenAccount := false
	switch reason {
	case "disabled":
		help = locales.LibraryReasonDisabled()
		canOpenAccount = true
	case "no_token":
		help = locales.LibraryReasonNoToken()
		canOpenAccount = true
	case "token_refused":
		help = locales.LibraryReasonTokenRefused()
		canOpenAccount = true
	}
	ui.Column().Key("apple-unavailable").Style(style.Height(260), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
		ui.Icon(icWarn).Style(style.FontSize(26), style.TextColor(adaptiveInk.Faint))
		ui.Text(locales.LibraryUnavailable()).Style(style.FontSize(15), style.FontWeight(650), style.TextAlign(style.Center))
		if help != "" {
			ui.Text(help).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.MaxWidth(420), style.TextAlign(style.Center))
		}
		if canOpenAccount {
			ui.Box().Style(style.Padding(4, 0, 0, 0)).Children(func() {
				button(buttonPlain, locales.LibraryOpenAccountSettings(), icSettings).OnClick(func() {
					a.GoSettings("account")
				})
			})
		} else {
			ui.Box().Style(style.Padding(4, 0, 0, 0)).Children(func() {
				button(buttonPlain, locales.ActionTryAgain(), icSync).OnClick(func() {
					a.Store.RetryAppleLibrary()
					a.Sync()
				})
			})
		}
	})
}

func (a *App) appleSyncFailedView() {
	s := a.Store
	st := s.Library.AppleEntry()
	why := ""
	if st != nil && st.LastSync != nil {
		why = st.LastSync.Error
	}
	ui.Column().Key("apple-sync-failed").Style(style.Height(260), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
		ui.Icon(icWarn).Style(style.FontSize(26), style.TextColor(adaptiveInk.Bad))
		ui.Text(locales.LibrarySyncFailedTitle()).Style(style.FontSize(15), style.FontWeight(650), style.TextAlign(style.Center))
		if why != "" {
			ui.Text(why).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.MaxWidth(420), style.TextAlign(style.Center), style.MaxLines(3), style.Ellipsis("…"))
		}
		ui.Box().Style(style.Padding(4, 0, 0, 0)).Children(func() {
			button(buttonPlain, locales.ActionTryAgain(), icSync).OnClick(func() {
				s.SyncApple()
				a.Sync()
			})
		})
	})
}

func appleKindCount(kind string, n int) string {
	switch kind {
	case "songs":
		return locales.CountSongs(n)
	case "playlists":
		return locales.CountPlaylists(n)
	case "music-videos":
		return locales.CountMusicVideos(n)
	default:
		return locales.CountAlbums(n)
	}
}

type appleLowerEntry struct {
	name, artist, album string
}

type appleFilterCache struct {
	rev     uint64
	n       int
	firstID string
	lastID  string
	ptr     *domain.AppleLibraryItem
	entries []appleLowerEntry
}

func (c *appleFilterCache) ensure(rev uint64, items []domain.AppleLibraryItem) []appleLowerEntry {
	n := len(items)
	if n == 0 {
		c.rev, c.n, c.ptr, c.firstID, c.lastID, c.entries = rev, 0, nil, "", "", nil
		return nil
	}
	firstID, lastID := items[0].ID, items[n-1].ID
	ptr := &items[0]
	if c.n == n && c.ptr == ptr && c.firstID == firstID && c.lastID == lastID && len(c.entries) == n {
		c.rev = rev
		return c.entries
	}
	if c.n > 0 && n > c.n && c.ptr == ptr && c.firstID == firstID && len(c.entries) == c.n && items[c.n-1].ID == c.lastID {
		c.entries = slices.Grow(c.entries, n-c.n)
		c.entries = c.entries[:n]
		for i := c.n; i < n; i++ {
			c.entries[i] = appleLowerEntry{
				name:   strings.ToLower(items[i].Name),
				artist: strings.ToLower(items[i].ArtistName),
				album:  strings.ToLower(items[i].AlbumName),
			}
		}
		c.rev, c.n, c.lastID = rev, n, lastID
		return c.entries
	}
	entries := make([]appleLowerEntry, n)
	for i := range items {
		entries[i] = appleLowerEntry{
			name:   strings.ToLower(items[i].Name),
			artist: strings.ToLower(items[i].ArtistName),
			album:  strings.ToLower(items[i].AlbumName),
		}
	}
	c.rev, c.n, c.ptr, c.firstID, c.lastID, c.entries = rev, n, ptr, firstID, lastID, entries
	return entries
}

func (c *appleFilterCache) filter(rev uint64, items []domain.AppleLibraryItem, q string) []domain.AppleLibraryItem {
	if c == nil {
		return filterAppleItems(items, q)
	}
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return items
	}
	entries := c.ensure(rev, items)
	out := make([]domain.AppleLibraryItem, 0, len(items))
	for i, e := range entries {
		if strings.Contains(e.name, q) || strings.Contains(e.artist, q) || strings.Contains(e.album, q) {
			out = append(out, items[i])
		}
	}
	return out
}

func appleItemMatches(it domain.AppleLibraryItem, lowerQ string) bool {
	return strings.Contains(strings.ToLower(it.Name), lowerQ) ||
		strings.Contains(strings.ToLower(it.ArtistName), lowerQ) ||
		strings.Contains(strings.ToLower(it.AlbumName), lowerQ)
}

func hasAppleFilterMatch(items []domain.AppleLibraryItem, q string) bool {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return len(items) > 0
	}
	for _, it := range items {
		if appleItemMatches(it, q) {
			return true
		}
	}
	return false
}

func filterAppleItems(items []domain.AppleLibraryItem, q string) []domain.AppleLibraryItem {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return items
	}
	out := make([]domain.AppleLibraryItem, 0, len(items))
	for _, it := range items {
		if appleItemMatches(it, q) {
			out = append(out, it)
		}
	}
	return out
}

func (a *App) appleFilterField() {
	f := &a.lib
	f.ensureSignals()
	phFn := func() string {
		_ = a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		switch a.Store.Library.Kind() {
		case "albums":
			return locales.LibraryFilterAlbums()
		case "songs":
			return locales.LibraryFilterSongs()
		case "playlists":
			return locales.LibraryFilterPlaylists()
		case "music-videos":
			return locales.LibraryFilterMusicVideos()
		default:
			return locales.LibraryFilterDefault()
		}
	}
	c := ui.Current()
	wrap := ui.Box().Key("apple-filter-wrap").Style(
		style.Dynamic(func() style.Attr {
			if a.isPhone() {
				return style.Of(style.Grow(1), style.Shrink(1), style.MinWidth(0))
			}
			// Size the desktop filter input to fit the active locale's
			// placeholder (e.g. Japanese Music Videos) without truncation
			// while keeping room for the count label and multi-account pills.
			_ = c.Locale()
			tw := c.ShapeText(phFn(), style.Of(style.FontSize(12.5), style.SingleLine(true)), 0).Width
			w := min(float32(280), max(float32(210), tw+56))
			return style.Width(w)
		}),
		style.Height(30), style.Radius(radiusControl),
	)
	var in *ui.TextInputElement
	wrap.Children(func() {
		box := inputRowBox("apple-filter-box",
			style.Width(style.Fill), style.Height(style.Fill),
			style.Background(adaptiveInk.Raise), style.BorderColor(adaptiveInk.Line),
		)
		a.glassSurface(box)
		box.Children(func() {
			hasFilter := func() bool {
				_ = a.sig.revLibrary.Get()
				_ = a.sig.revLibraryUI.Get()
				return f.currentFilter(true) != ""
			}
			uikit.FieldBoxAdornment(func() { uikit.FocusInputFrame(c, wrap, in) }, style.Pad(0, 0, 0, 10), func() {
				ui.Icon(icSearch).Style(style.FontSize(13), style.TextColor(adaptiveInk.Faint))
			})
			in = ui.TextInputBase(f.filterSig).Placeholder(phFn)
			in.Key("apple-filter").Style(
				uikit.StSingleLineInput,
				style.FontSize(12.5),
				style.Padding(func() style.Edges {
					if hasFilter() {
						return style.Pad(0, 6, 0, 6)
					}
					return style.Pad(0, 10, 0, 6)
				}),
			).Label(phFn).FocusRing(false)
			in.OnChange(func() {
				f.updateFilter(f.filterSig.Peek())
			})
			ui.Show(hasFilter, func() {
				clr := ui.ButtonBase().Key("apple-filter-clear").Style(
					style.Width(18), style.Height(18), style.Margin(0, 10, 0, 0), style.Radius(radiusFull),
					style.Align(style.Center), style.Justify(style.Center),
					uikit.StPointerCursor, style.Hover(style.Background(adaptiveInk.Track)),
				).Label(locales.LibraryClearFilter())
				clr.OnClick(func() {
					f.updateFilter("")
					a.Sync()
				})
				clr.Children(func() {
					ui.Icon(icCross).Style(style.FontSize(10), style.TextColor(adaptiveInk.Muted))
				})
			})
		})
	})
	uikit.BindInputFocusFrame(wrap, in.Element, radiusControl, inputFrameBorderHitSlop, in.Focused)
}

// appleListKey scopes scroll and list state to both account and kind so
// switching accounts keeps each library's scroll position independent.
func appleListKey(account, kind string) string { return account + "\x00" + kind }

// appleListState is the scroll state of the Apple list for account and kind,
// which each keeps of its own.
func (a *App) appleListState(account, kind string) *ui.ScrollState {
	if a.lib.appleLists == nil {
		a.lib.appleLists = map[string]*ui.ScrollState{}
	}
	key := appleListKey(account, kind)
	st := a.lib.appleLists[key]
	if st == nil {
		st = a.scrollState("apple-" + key)
		a.lib.appleLists[key] = st
	}
	return st
}

func appleItemIndex(items []domain.AppleLibraryItem, id string) int {
	for i := range items {
		if items[i].ID == id {
			return i
		}
	}
	return -1
}

// appleSongsFor is the Apple library's songs for acct, a row each, built as
// they show.
func (a *App) appleSongsFor(acct string, curFilter func() string, filterCache *appleFilterCache) {
	key := appleListKey(acct, "songs")
	st := a.appleListState(acct, "songs")
	// Memoize the ID list with slice equality so unrelated a.Sync() ticks
	// (artwork loads, SSE progress, account polls) do not re-trigger ui.List
	// setItems and wipe its measured row-height cache mid-scroll.
	ids := ui.NewMemoFunc(func() []string {
		rev := a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		items := filterCache.filter(rev, a.Store.Library.Apple.Items, curFilter())
		extra := 0
		if a.isPhone() {
			extra = 1
		}
		ids := make([]string, len(items)+extra)
		for i, it := range items {
			ids[i] = it.ID
		}
		if extra > 0 {
			ids[len(items)] = "\x00bottom-pad"
		}
		return ids
	}, slices.Equal)
	area := ui.Box().Key("apple-area-"+key).Style(style.Grow(1), style.MinHeight(0))
	a.inScreen(ScreenLibrary, func() { a.noteView(area) })
	area.Children(func() {
		var glass toolbarGlass
		list := ui.List(ids, func(id string) string { return id }, func(id string, lr ui.ListRow) {
			glass.track(lr)
			if id == "\x00bottom-pad" {
				ui.Box().Key("bottom-pad").Style(style.Height(func() style.Length { return style.Px(a.pageBottomInset() + 16) }))
				return
			}
			if read := a.appleItemReader(id); read != nil {
				a.appleRow(read)
			}
		}).EstimatedRowHeight(appleSongRowHeight)
		uikit.PrepareAppleRows(list)
		listEl := list.Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).Key("apple-" + key).TrackScroll(st)
		a.bindScrollbar(listEl)
		a.watchScroll("apple-"+key, st)
		a.toolbarListEdges(listEl, st, uitheme.ScrollFadeRow, &glass)
	})
}

const appleSongRowHeight = 58

// appleGridGapY is the room between two rows of the Apple grid, as between
// home's rows of tiles.
const appleGridGapY = 24

// Match the leading space and loading placeholders to the column gap.
func appleGridTopInset(kind string) float32 {
	if kind == "albums" {
		return tileGap
	}
	return 0
}

// appleGridRowChrome is the upper-bound vertical overhead of an Apple grid row
// beyond its square cover: 10px cover-to-text gap, up to 2 lines of 13px title,
// 3px gap, 1 line of 12px subtitle, and appleGridGapY bottom padding.
const appleGridRowChrome = 92

func appleGridEstimatedRowHeightFor(kind string, listWidth float32) float32 {
	w := listWidth - 2*libraryPadX
	if w <= 0 {
		return tileMin + appleGridRowChrome
	}
	if kind == "music-videos" {
		cols := groupColumns("music-videos", w)
		sz := uikit.GridCellWidth(w, tileGap, cols)
		return sz*9/16 + appleGridRowChrome
	}
	return uikit.TileSize(w) + appleGridRowChrome
}

const maxAppleGridCols = 16

type appleGridRow struct {
	key   string
	count int
	ids   [maxAppleGridCols]string
}

// appleGridFor lays the Apple library's albums, playlists, or music videos for
// acct and kind out as home's tiles, rows filling the page. The list builds
// only the rows in view.
func (a *App) appleGridFor(acct, kind string, curFilter func() string, filterCache *appleFilterCache) {
	key := appleListKey(acct, kind)
	st := a.appleListState(acct, kind)
	wide := kind == "music-videos"

	colsMemo := ui.NewMemo(func() int {
		w := a.pageWidth() - 2*a.libraryGutterX()
		cols := uikit.TileColumns(w)
		if wide {
			cols = groupColumns("music-videos", w)
		}
		if cols <= 0 {
			return 1
		}
		if cols > maxAppleGridCols {
			return maxAppleGridCols
		}
		return cols
	})
	tileSz := ui.NewMemo(func() float32 {
		w := a.pageWidth() - 2*a.libraryGutterX()
		if wide {
			return uikit.GridCellWidth(w, tileGap, colsMemo.Get())
		}
		return uikit.TileSize(w)
	})

	rows := ui.NewMemoFunc(func() []appleGridRow {
		rev := a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		items := filterCache.filter(rev, a.Store.Library.Apple.Items, curFilter())
		cols := colsMemo.Get()
		nRows := (len(items) + cols - 1) / cols
		extra := 0
		if a.isPhone() {
			extra = 1
		}
		rows := make([]appleGridRow, 0, nRows+extra)
		for r := range nRows {
			slice := items[r*cols : min(len(items), (r+1)*cols)]
			var row appleGridRow
			row.count = len(slice)
			var sb strings.Builder
			fmt.Fprintf(&sb, "%d:", cols)
			for i, it := range slice {
				row.ids[i] = it.ID
				sb.WriteString(it.ID)
				sb.WriteByte('|')
				sb.WriteString(it.CatalogID)
				sb.WriteByte(',')
			}
			row.key = sb.String()
			rows = append(rows, row)
		}
		if extra > 0 {
			rows = append(rows, appleGridRow{key: "\x00bottom-pad", count: -1})
		}
		return rows
	}, slices.Equal)

	area := ui.Box().Key("apple-area-"+key).Style(style.Grow(1), style.MinHeight(0))
	a.inScreen(ScreenLibrary, func() { a.noteView(area) })
	area.Children(func() {
		glass := toolbarGlass{inset: appleGridTopInset(kind)}
		list := ui.List(rows, func(r appleGridRow) string { return r.key }, func(r appleGridRow, lr ui.ListRow) {
			glass.track(lr)
			if r.count < 0 {
				ui.Box().Key("bottom-pad").Style(style.Height(func() style.Length { return style.Px(a.pageBottomInset() + 16) }))
				return
			}
			ui.Row().Style(style.Dynamic(func() style.Attr {
				padX := a.libraryGutterX()
				return style.Padding(0, padX, appleGridGapY, padX)
			}), style.Gap(tileGap), style.Align(style.Start)).Children(func() {
				for _, id := range r.ids[:r.count] {
					if read := a.appleItemReader(id); read != nil {
						a.appleTile(kind, read, tileSz.Get)
					}
				}
			})
		}).EstimatedRowHeight(appleGridEstimatedRowHeightFor(kind, ui.Untrack(a.pageWidth)))
		uikit.PrepareAppleRows(list)
		list.OnWidth(func(w float32) {
			list.EstimatedRowHeight(appleGridEstimatedRowHeightFor(kind, w))
		})
		listEl := list.Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).Key("apple-" + key).TrackScroll(st)
		a.bindScrollbar(listEl)
		a.watchScroll("apple-"+key, st)
		a.toolbarListEdges(listEl, st, uitheme.ScrollFadeGrid, &glass)
	})
}

func (a *App) appleItemReader(id string) func() domain.AppleLibraryItem {
	index := appleItemIndex(a.Store.Library.Apple.Items, id)
	if index < 0 {
		return nil
	}
	last := a.Store.Library.Apple.Items[index]
	return func() domain.AppleLibraryItem {
		_ = a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		// Bindings on the same row share the last offset. Filtering,
		// reordering and pagination may move it, so verify the ID.
		items := a.Store.Library.Apple.Items
		if index < 0 || index >= len(items) || items[index].ID != id {
			index = appleItemIndex(items, id)
		}
		if index >= 0 {
			last = items[index]
		}
		return last
	}
}

func appleTileMeta(kind string, it domain.AppleLibraryItem) (name, sub string) {
	name, sub = it.Name, it.ArtistName
	if kind == "albums" {
		var ak string
		ak, name = store.AlbumKind(it.Name)
		if ak != "Album" {
			disp := locales.MediaKind(ak)
			if sub != "" {
				sub += " · " + disp
			} else {
				sub = disp
			}
		}
	}
	return name, sub
}

// appleTile is an Apple album or playlist as home's tiles show one: its
// cover large, which opens an album's page or a library-only playlist's
// tracks, its title on up to two lines, its artist or curator, and separate
// play and download controls in the cover's lower corners.
func (a *App) appleTile(kind string, curItem func() domain.AppleLibraryItem, size func() float32) {
	c := ui.Current()
	it := ui.Untrack(curItem)
	hover := ui.NewSignal(false)
	initSize := ui.Untrack(size)
	wide := kind == "music-videos"
	sizePx := func() style.Length { return style.Px(size()) }
	artHeightPx := func() style.Length {
		if wide {
			return style.Px(size() * 9 / 16)
		}
		return style.Px(size())
	}
	ui.Column().Key(it.ID).Style(style.Width(sizePx), style.Gap(10)).Children(func() {
		art := ui.Box().Key("art").Group().Style(style.Width(sizePx), style.Height(artHeightPx))
		art.OnHover(func(in bool) { hover.Set(in) })
		art.Children(func() {
			open := ui.ButtonBase().Key("open").Style(
				style.Width(style.Fill), style.Height(style.Fill),
				style.Radius(radiusCover),
				style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 28, Spread: -14, Color: style.RGBA(0, 0, 0, 0.5)}),
				style.Cursor(func() style.CursorShape {
					if a.appleOpen(kind, curItem()) != nil {
						return style.CursorPointer
					}
					return style.CursorDefault
				}),
				style.Opacity(func() float32 {
					if a.appleOpen(kind, curItem()) != nil {
						return 1
					}
					return 0.65
				}),
			).Label(func() string {
				name, _ := appleTileMeta(kind, curItem())
				return name
			}).Tooltip(func() string {
				if a.appleOpen(kind, curItem()) == nil {
					return locales.LibraryAlbumUnavailableTip()
				}
				return ""
			})
			open.OnClick(func() {
				cur := ui.Untrack(curItem)
				if act := a.appleOpen(kind, cur); act != nil {
					a.rememberDetailReturn(open, open.FocusVisible())
					// The page grows out of this cover (flight_grow.go); a
					// playlist's tracks open in place and fly nothing.
					a.openingFrom(a.appleFrom(kind, cur))
					act()
					return
				}
				a.Store.ShowNotice(locales.LibraryAlbumUnavailableTip(), false)
				a.Sync()
			})
			open.Children(func() {
				coverBorder := uikit.LightCoverBorder()
				cover := widgets.Cover{
					HoldArt:         a.holdArt,
					ArtKey:          artKey,
					UpdateArtSource: a.updateArtSource,
					EntityKey:       kind + ":" + it.ID,
					Placeholder:     adaptiveInk.Track,
					Size:            initSize,
					Wide:            wide,
					Radius:          radiusCover,
					Color:           1,
					Border:          coverBorder,
				}.ShowArtwork(func() (string, int) { return curItem().ArtworkURL, a.tileArtPixels(c, size()) }).Style(
					style.Width(style.Fill), style.Height(style.Fill),
				)
				a.inScreen(ScreenLibrary, func() {
					a.flySourceCover(cover, a.appleFrom(kind, it), radiusCover, 1, 0, 0, coverBorder)
				})
				ui.Show(func() bool { return curItem().ArtworkURL == "" }, func() {
					ui.Box().Style(
						style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
						style.Align(style.Center), style.Justify(style.Center),
					).PassThrough(true).Children(func() {
						ui.Icon(icNote).Style(style.FontSize(initSize/4), style.TextColor(adaptiveInk.Faint))
					})
				})
			})
			a.appleTilePlay(kind, curItem)
			a.appleControl(kind, curItem, hover.Get)
		})
		ui.Column().Style(style.Gap(3)).Children(func() {
			ui.Text(func() string {
				name, _ := appleTileMeta(kind, curItem())
				return name
			}).Style(appleTileTitle, style.MaxWidth(sizePx))
			ui.Show(func() bool {
				_, sub := appleTileMeta(kind, curItem())
				return sub != ""
			}, func() {
				ui.Text(func() string {
					_, sub := appleTileMeta(kind, curItem())
					return sub
				}).Style(appleTileSubtitle, style.TextColor(adaptiveInk.Muted), style.MaxWidth(sizePx))
			})
		})
	})
}

// appleAlbumOpenable reports whether an Apple library album can open an album
// page: either paired with a catalog album or a non-empty library-only album
// (l.*) containing user-uploaded songs.
func appleAlbumOpenable(it domain.AppleLibraryItem) bool {
	return it.CatalogID != "" || (ampapi.IsLibraryAlbumID(it.ID) && it.TrackCount > 0)
}

func appleItemTargetID(kind string, it domain.AppleLibraryItem) string {
	if it.CatalogID != "" {
		return it.CatalogID
	}
	if kind == "albums" && ampapi.IsLibraryAlbumID(it.ID) && it.TrackCount > 0 {
		return it.ID
	}
	if kind == "playlists" && ampapi.IsLibraryPlaylistID(it.ID) {
		return it.ID
	}
	return ""
}

// appleOpen is what a click on an Apple tile's cover does: an album's opens
// its page, and a playlist's opens its page with its songs as the library
// copy has them; nil for a cover that opens nothing.
func (a *App) appleOpen(kind string, it domain.AppleLibraryItem) func() {
	switch {
	case kind == "albums" && appleAlbumOpenable(it):
		return func() { a.openAppleAlbum(it) }
	case kind == "playlists":
		return func() { a.openApplePlaylist(it) }
	case kind == "music-videos":
		if h, ok := a.appleHit(kind, it); ok {
			return func() { a.actOnVideo(h) }
		}
	}
	return nil
}

func (a *App) appleLibraryAccount() string {
	if acct := strings.TrimSpace(a.Store.Library.AppleAccount); acct != "" {
		return acct
	}
	if entry := a.Store.Library.AppleEntry(); entry != nil {
		return strings.TrimSpace(entry.AccountID)
	}
	return ""
}

// openApplePlaylist opens a playlist of the Apple library on its page, its
// songs read from the library copy: both catalog-paired (pl.*) and library-only
// (p.*) playlists download whole through their hit link.
func (a *App) openApplePlaylist(it domain.AppleLibraryItem) {
	a.openAlbumFrom(a.applePage("playlists", it))
}

// Opening and playing a library playlist must both use its library copy,
// even when the catalog has a playlist with the same name.
func (a *App) applePage(kind string, it domain.AppleLibraryItem) (client.SearchHit, store.PageSource) {
	h, ok := a.appleHit(kind, it)
	if kind == "playlists" {
		if !ok {
			h = client.SearchHit{Type: "playlist", ID: it.ID, Name: it.Name, ArtistName: it.ArtistName, ArtworkURL: it.ArtworkURL, TrackCount: it.TrackCount}
		}
		return h, store.PageSource{Playlist: it.ID, Account: a.appleLibraryAccount(), Version: it.VersionHash}
	}
	if kind == "albums" && it.CatalogID == "" && ampapi.IsLibraryAlbumID(it.ID) {
		if !ok {
			h = client.SearchHit{Type: "album", ID: it.ID, Name: it.Name, ArtistName: it.ArtistName, ArtworkURL: it.ArtworkURL, URL: it.URL,
				TrackCount: it.TrackCount, Resource: a.Store.RecordMark(domain.ResourceAlbum, it.ID)}
		}
		return h, store.PageSource{LibraryAlbum: it.ID, Account: a.appleLibraryAccount()}
	}
	if !ok {
		h = client.SearchHit{Type: "album", ID: it.CatalogID, Name: it.Name, ArtistName: it.ArtistName, ArtworkURL: it.ArtworkURL,
			Resource: a.Store.RecordMark(domain.ResourceAlbum, it.CatalogID)}
	}
	return h, store.PageSource{Account: a.appleLibraryAccount()}
}

// appleHit is the search hit an Apple album or playlist stands for, carrying
// its record's mark as the last read had it; false for an item amdl cannot
// download as a hit.
func (a *App) appleHit(kind string, it domain.AppleLibraryItem) (client.SearchHit, bool) {
	targetID := appleItemTargetID(kind, it)
	if targetID == "" || it.URL == "" {
		return client.SearchHit{}, false
	}
	typ, rk := "album", domain.ResourceAlbum
	switch kind {
	case "playlists":
		typ, rk = "playlist", domain.ResourcePlaylist
	case "music-videos":
		typ, rk = "music-video", domain.ResourceMusicVideo
	}
	m := a.Store.Library.Mark(rk, targetID)
	if m == nil {
		m = it.Resource
	}
	trackCount := it.TrackCount
	if rk == domain.ResourceAlbum {
		if rel := a.Store.ReleaseTrackCount(rk, targetID); rel > 0 {
			if rel > trackCount {
				trackCount = rel
			}
		} else {
			latest := a.Store.Latest(m)
			if latest == nil {
				latest = a.Store.RecordMark(rk, targetID)
			}
			if latest != nil && !latest.WantedAll && latest.TracksDone > 0 && trackCount <= latest.TracksDone {
				// Apple Library TrackCount only counts tracks saved in the user's
				// library, not the authoritative catalog release count. Stay
				// conservative (MarkPartial) until ReleaseTrackCount is known.
				trackCount = 0
			}
		}
	}
	return client.SearchHit{Type: typ, ID: targetID, Name: it.Name, ArtistName: it.ArtistName, ArtworkURL: it.ArtworkURL, URL: it.URL,
		TrackCount: trackCount, DurationMS: it.DurationMS, Resource: m}, true
}

// appleFrom is the name a flight from an Apple tile's cover goes by: its
// hit's, as a search tile's, so that its mark's clicks (tileControl) open
// from it too, else its own.
func (a *App) appleFrom(kind string, it domain.AppleLibraryItem) string {
	if h, ok := a.appleHit(kind, it); ok {
		return a.hitFrom(h)
	}
	return "lib:" + it.ID
}

// openAppleAlbum opens an album of the Apple library on its page, as the hit
// of a search tile would, so that the page offers its download; an album
// without a catalog link opens without one.
func (a *App) openAppleAlbum(it domain.AppleLibraryItem) {
	a.openAlbumFrom(a.applePage("albums", it))
	a.fromLibraryAlbum = true
	a.Sync()
}

type appleControlKey struct {
	mode      string
	name      string
	url       string
	catalogID string
	mark      store.MarkState
	hasMark   bool
	sent      bool
	status    domain.SubmitStatus
	slow      bool
}

// appleControl is an Apple tile's control, as a search tile's: the check
// of an item amdl keeps, which opens an album or playlist; else Add, shown
// while the tile is pointed at, and what the add became.
func (a *App) appleControl(kind string, curItem func() domain.AppleLibraryItem, hover func() bool) {
	s := a.Store
	l := &s.Library
	ui.DynamicOn(func() appleControlKey {
		it := curItem()
		targetID := appleItemTargetID(kind, it)
		if targetID != "" {
			rk := domain.ResourceAlbum
			switch kind {
			case "playlists":
				rk = domain.ResourcePlaylist
			case "music-videos":
				rk = domain.ResourceMusicVideo
			}
			_ = a.recordRev(domain.ResourceRef{Kind: rk, ID: targetID})
			if r := s.RecordMark(rk, targetID); r != nil && r.ActiveJobID != "" {
				_ = a.jobRev(r.ActiveJobID)
			}
		}
		emptyFinishedOrWanted := false
		if h, ok := a.appleHit(kind, it); ok {
			if r := s.HitRecord(h); r != nil && r.TracksDone == 0 && (r.State == domain.RecordComplete || r.TracksWanted > 0) {
				emptyFinishedOrWanted = true
			}
			// The record's own mark, as a search tile's: queued, paused, partly
			// downloaded (its click adds the rest) or downloaded.
			if mark, _ := s.HitMark(h); mark != store.MarkNone {
				return appleControlKey{mode: "hit", name: it.Name, url: it.URL, catalogID: targetID, mark: mark, hasMark: h.Resource != nil}
			}
		}
		switch {
		case targetID != "" && !emptyFinishedOrWanted && l.Kept[targetID]:
			return appleControlKey{mode: "kept", name: it.Name, catalogID: targetID}
		case it.URL == "":
			return appleControlKey{mode: "none"}
		}
		st, sent := l.Added[it.URL]
		slow := sent && st == "" && a.waited(true, a.lib.addedAt[it.URL])
		return appleControlKey{mode: "add", name: it.Name, url: it.URL, catalogID: targetID, sent: sent, status: st, slow: slow}
	}, func(ck appleControlKey) {
		it := ui.Untrack(curItem)
		c := ui.Current()
		done := markLook{bg: adaptiveInk.OK, fg: style.RGB(255, 255, 255), ic: icCheck}
		// The badge and the cover must open the same library copy. Look up
		// the live item again on click in case a sync replaced the tile.
		var open func()
		if (kind == "albums" || kind == "playlists") && a.appleOpen(kind, it) != nil {
			open = func() {
				cur := ui.Untrack(curItem)
				if action := a.appleOpen(kind, cur); action != nil {
					a.openingFrom(a.appleFrom(kind, cur))
					action()
				}
			}
		}
		switch ck.mode {
		case "hit":
			if h, ok := a.appleHit(kind, it); ok {
				a.tileControlReactive(h, func() client.SearchHit {
					if cur, ok := a.appleHit(kind, curItem()); ok {
						return cur
					}
					return h
				}, func() bool { return hover() || a.isTouch() }, open, true)
			}
			return
		case "kept":
			b := tileCorner().Tooltip(locales.LibraryInLibraryBadge())
			if open != nil {
				b.Label(locales.LibraryInLibraryOpenLabel()).Style(style.Cursor(style.CursorPointer)).OnClick(open)
			} else {
				b.Label(locales.LibraryInLibraryBadge())
			}
			done.show(b, true, false)
			done.fill(b)
			return
		case "none":
			// Added song by song, on its page.
			return
		}
		b := tileCorner()
		look, wait := markLook{glass: true, fg: adaptiveInk.Fg, ic: icDown}, false
		switch {
		case ck.slow:
			// The button changes only when the add is slow, as a pill does.
			b.Label(locales.TileAddingItem(it.Name))
			look.ic = nil
		case ck.sent && ck.status == "":
			b.Label(locales.TileDownloadItem(it.Name)).Style(style.Cursor(style.CursorPointer))
			look.interactive = true
		case ck.status == domain.SubmitAccepted, ck.status == domain.SubmitDuplicateActive:
			b.Label(locales.TileInQueueLabel(it.Name)).Tooltip(locales.TileInQueue())
			look = markLook{bg: adaptiveInk.Accent, fg: adaptiveInk.AccentInk, ic: icDown}
			// As a search tile's mark of a download under way, it opens the page.
			if open != nil {
				b.Style(style.Cursor(style.CursorPointer)).OnClick(open)
			}
		case ck.status == domain.SubmitPending:
			b.Label(locales.TileAddingItem(it.Name)).Tooltip(locales.LibraryAdding())
			look = markLook{bg: adaptiveInk.Raise2, fg: adaptiveInk.Fg, ic: icClock}
		case ck.status == domain.SubmitAlreadyDownloaded:
			b.Label(locales.TileInLibraryItemLabel(it.Name)).Tooltip(locales.LibraryInLibraryBadge())
			look = done
		default:
			b.Label(locales.TileDownloadItem(it.Name)).Style(style.Cursor(style.CursorPointer))
			look.interactive, wait = true, true
			b.OnClick(func() {
				cur := ui.Untrack(curItem)
				if a.lib.addedAt == nil {
					a.lib.addedAt = map[string]time.Time{}
				}
				a.lib.addedAt[cur.URL] = c.Now()
				s.AddApple(cur.URL, cur.Name)
				a.Sync()
			})
		}
		look.style(b)
		if wait {
			shownOp := ui.AnimateTo(func() float32 {
				if hover() {
					return 1
				}
				if a.isTouch() {
					return 0.88
				}
				return 0
			}, ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut})
			b.Style(ui.LiveOpacity(shownOp)).Hidden(func() bool { return !a.isTouch() && shownOp.Get() < 0.01 })
		} else {
			b.Style(ui.LiveOpacity(float32(1)))
		}
		look.fill(b)
	})
}

// appleAccounts switches between the accounts whose Apple library amdl
// copies, by region, once there are two of them.
func (a *App) appleAccounts() {
	l := &a.Store.Library
	ui.DynamicOn(func() string {
		_ = a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		on := l.AppleAccounts()
		if len(on) < 2 {
			return ""
		}
		var sb strings.Builder
		for _, e := range on {
			sb.WriteString(e.AccountID)
			sb.WriteByte(':')
			sb.WriteString(e.Region)
			sb.WriteByte(',')
		}
		return sb.String()
	}, func(key string) {
		if key == "" {
			return
		}
		on := l.AppleAccounts()
		if len(on) < 2 {
			return
		}
		labels, names := appleAccountLabels(on)
		findSel := func() int {
			for i, e := range on {
				if e.AccountID == l.AppleAccount {
					return i
				}
			}
			return 0
		}
		selSig := ui.NewSignal(findSel())
		ui.Watch(func() uint64 { return a.sig.revLibrary.Get() }, func(_, _ uint64) {
			if idx := findSel(); selSig.Peek() != idx {
				selSig.Set(idx)
			}
		})
		ui.Watch(selSig.Get, func(sel, prev int) {
			if sel < 0 || sel >= len(on) {
				return
			}
			if on[sel].AccountID == l.AppleAccount {
				return
			}
			a.beginAppleStageSwitch(uikit.SwitchDir(prev, sel), "Library → "+labels[sel])
			a.Store.SetAppleAccount(on[sel].AccountID)
			a.Sync()
		})
		uikit.SegmentedTips("apple-account", selSig, labels, labels, nil, names)
	})
}

// appleAccountLabels are the segments' words, the region's name, and each
// one's Apple ID for its tooltip. Accounts of one region are told apart by
// their Apple IDs.
func appleAccountLabels(on []client.AppleLibraryAccountStatus) (labels, names []string) {
	seen := map[string]int{}
	for _, e := range on {
		seen[region.Name(e.Region)]++
	}
	for i, e := range on {
		text := region.Name(e.Region)
		if text == "" || seen[text] > 1 {
			text = region.Label(e.Name, "", locales.LibraryAccountFallback(i+1))
		}
		labels, names = append(labels, text), append(names, e.Name)
	}
	return labels, names
}

func appleSongSubtitle(cur domain.AppleLibraryItem) string {
	if cur.ArtistName == "" {
		return cur.AlbumName
	}
	if cur.AlbumName == "" {
		return cur.ArtistName
	}
	return uikit.JoinParts([]string{cur.ArtistName, cur.AlbumName})
}

// appleRow is an Apple library song: its cover, title, artist and album,
// and its Add or downloaded state.
func (a *App) appleRow(curItem func() domain.AppleLibraryItem) {
	it := ui.Untrack(curItem)
	subFn := func() string { return appleSongSubtitle(curItem()) }
	current := func() bool { return a.appleSongCurrent(curItem()) }
	renderArtwork := func(showOverlay bool) {
		ui.Box().Style(style.Width(40), style.Height(40), style.NoShrink(true)).Children(func() {
			widgets.Cover{
				HoldArt:         a.holdArt,
				ArtKey:          artKey,
				UpdateArtSource: a.updateArtSource,
				EntityKey:       "song:" + it.ID,
				Placeholder:     adaptiveInk.Track,
				Size:            40,
				Radius:          radiusInner,
				Color:           1,
			}.ShowArtwork(func() (string, int) { return curItem().ArtworkURL, 80 })
			ui.Show(func() bool { return curItem().ArtworkURL == "" }, func() {
				ui.Box().Style(
					style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
					style.Align(style.Center), style.Justify(style.Center),
				).PassThrough(true).Children(func() {
					ui.Icon(icNote).Style(style.FontSize(14), style.TextColor(adaptiveInk.Faint))
				})
			})
			if showOverlay {
				a.appleSongPlay(curItem)
			}
		})
	}
	renderMeta := func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(func() string { return curItem().Name }).Style(
				appleSongTitle,
				style.TextColor(func() style.Color {
					if current() {
						return adaptiveInk.Accent
					}
					return adaptiveInk.Fg
				}),
			)
			ui.Show(func() bool { return subFn() != "" }, func() {
				ui.Text(subFn).Style(appleTileSubtitle, style.TextColor(adaptiveInk.Muted))
			})
		})
	}
	ui.Row().Key(it.ID).Group().Style(
		style.Dynamic(func() style.Attr {
			if a.isPhone() {
				return style.Padding(4, a.libraryGutterX())
			}
			return style.Padding(8, a.libraryGutterX())
		}),
		style.Gap(10), style.Align(style.Center),
		style.BorderColor(adaptiveInk.Line), style.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.DynamicOn(a.isPhone, func(phone bool) {
			if phone {
				// The cover and title share a single play target on phones.
				playable := func() bool {
					return a.Player != nil && a.canPlaySong(playerui.AppleSongHit(curItem()))
				}
				stateLabel := func() string {
					if playable() {
						return locales.PlayerPlay()
					}
					return ""
				}
				btn := ui.ButtonBase().Key("apple-song-play-"+it.ID).
					Label(func() string { return curItem().Name }).
					Description(stateLabel).
					Style(
						style.Grow(1), style.Shrink(1), style.MinWidth(0),
						style.MinHeight(48), style.Padding(4, 4), style.Gap(12),
						style.Align(style.Center), style.Justify(style.Start),
						style.Radius(radiusControl),
						style.Cursor(func() style.CursorShape {
							if playable() {
								return style.CursorPointer
							}
							return style.CursorDefault
						}),
						style.When(playable, style.Pressed(style.Background(adaptiveInk.TrackPressed))),
					)
				btn.OnClick(func() {
					cur := curItem()
					if a.Player != nil && a.canPlaySong(playerui.AppleSongHit(cur)) {
						a.playAppleLibrarySong(cur)
					}
				})
				btn.Children(func() {
					renderArtwork(false)
					renderMeta()
				})
				return
			}
			ui.Row().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(12), style.Align(style.Center)).Children(func() {
				renderArtwork(true)
				renderMeta()
			})
		})
		type appleAddKey struct {
			name   string
			url    string
			noURL  bool
			mark   store.MarkState
			sent   bool
			status domain.SubmitStatus
		}
		ui.DynamicOn(func() appleAddKey {
			cur := curItem()
			if cur.URL == "" {
				return appleAddKey{name: cur.Name, noURL: true}
			}
			if cur.Resource != nil && cur.Resource.ID != "" {
				ref := domain.ResourceRef{Kind: cur.Resource.Kind, ID: cur.Resource.ID}
				_ = a.recordRev(ref)
				if r := a.Store.Latest(cur.Resource); r != nil && r.ActiveJobID != "" {
					_ = a.jobRev(r.ActiveJobID)
				}
			}
			mark := a.Store.AppleSongMark(cur)
			if mark != store.MarkNone {
				return appleAddKey{name: cur.Name, url: cur.URL, mark: mark}
			}
			st, sent := a.Store.Library.Added[cur.URL]
			return appleAddKey{name: cur.Name, url: cur.URL, sent: sent, status: st}
		}, func(_ appleAddKey) {
			a.appleAdd(ui.Untrack(curItem))
		})
	})
}

// appleAdd is an Apple song's Add, its record state when amdl already knows it,
// or what its add became.
func (a *App) appleAdd(it domain.AppleLibraryItem) {
	ui.Row().Style(style.Height(30), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		if it.URL == "" {
			ui.Text(locales.LibraryNoCatalogLink()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Faint), style.SingleLine(true))
			return
		}
		s := a.Store
		if mark := s.AppleSongMark(it); mark != store.MarkNone {
			switch mark {
			case store.MarkDone:
				uikit.Pill(pillOK, icCheck, locales.LibraryInLibraryBadge())
				return
			case store.MarkActive:
				uikit.Pill(pillRun, icDown, locales.TileInQueue())
				return
			case store.MarkPaused:
				uikit.Pill(pillWait, icPause, locales.TilePaused())
				return
			}
		}
		st, sent := s.Library.Added[it.URL]
		switch {
		case sent && st == "":
			uikit.Pill(pillWait, nil, locales.LibraryAddingEllipsis())
		case st == domain.SubmitAccepted, st == domain.SubmitDuplicateActive:
			uikit.Pill(pillRun, icDown, locales.TileInQueue())
		case st == domain.SubmitPending:
			uikit.Pill(pillWait, icClock, locales.LibraryAdding())
		case st == domain.SubmitAlreadyDownloaded:
			uikit.Pill(pillOK, icCheck, locales.LibraryInLibraryBadge())
		default:
			btn := button(buttonPlain, locales.ActionDownload(), icDown).Label(locales.TileDownloadItem(it.Name)).OnClick(func() {
				s.AddApple(it.URL, it.Name)
				a.Sync()
			})
			btn.Style(style.Dynamic(func() style.Attr {
				if a.isPhone() {
					return style.Height(36)
				}
				return style.Attr{}
			}))
		}
	})
}

// AppleKind switches the displayed Apple Music library list.
func (a *App) AppleKind(kind string) {
	for i, k := range libraryKinds {
		if k == kind {
			a.lib.apple = i
			if a.lib.appleSig != nil {
				a.lib.appleSig.Set(i)
			}
		}
	}
	a.Store.SetAppleKind(kind)
	a.Sync()
}
