package ui

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/orderlist"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/config"
	"amdl/internal/domain"
)

// The album screen's track list, in DIPs. The album's songs, a download's own
// tracks, and the loading skeleton share the same row metrics (trackInset,
// trackPadY, trackNamesHeight, trackStateWidth, scrollGutter) so every column
// and hairline keeps its exact place when the album is read.
const (
	// trackRowHeight matches a mounted track row: 2*trackInset(6) +
	// 2*trackPadY(16) + trackNamesHeight(33) + bottom hairline(1) = 56 DIPs.
	trackRowHeight = 56
	// trackControl is the round control at a row's end.
	trackControl = 28
	// trackPadX is a track row's horizontal inset, trackNumber is the number's
	// column, and trackLead is a row's room before its title: padding, number
	// and gap.
	trackPadX         = 4
	trackNumber       = 28
	trackNumberMobile = 22
	trackLead         = trackPadX + trackNumber + 16
	// trackLength is the length's column.
	trackLength = 44
	// trackNamesHeight is a title over the line under it: 17 for the title,
	// 2 between, 14 for the line, as the type sets them.
	trackNamesHeight = 33
	// discRevealDuration is how long multi-disc section headers take to expand
	// into place when a page transitions from an optimistic single-disc view.
	discRevealDuration = 280 * time.Millisecond
)

var (
	trackPaneTransitionSpec = ui.Transition{
		Animation:    searchSwitchIn,
		Opacity:      true,
		Pose:         true,
		ExitDuration: searchSwitchOut.Duration,
		ExitEase:     searchSwitchOut.Ease,
		ExitDelay:    -1,
	}
	trackPaneExit           = style.Exit(searchExitBlur)
	trackPaneTransitionAttr = style.Of(
		fadeEnter,
		trackPaneExit,
		ui.Animate(&trackPaneTransitionSpec),
	)
)

// discRevealState smoothly expands multi-disc section headers (DISC 1, DISC 2)
// once per album page load when transitioning from an optimistic single-disc
// state ("skeleton" or flat job "items") into a multi-disc catalog tracklist.
// Cached opens, single-disc albums, ReduceMotion, and subsequent list scrolling
// skip the animation and render headers at full height immediately.
type discRevealState struct {
	at      time.Time
	delay   time.Duration
	dur     time.Duration
	ctx     *ui.Context
	rev     *ui.Signal[uint64]
	loop    *ui.FrameLoop
	openGen uint64
	sawOpt  string
	optKind string
}

func (d *discRevealState) ensureSignal() {
	if d.rev == nil {
		d.rev = ui.NewSignal(uint64(0))
	}
}

func (d *discRevealState) bind(c *ui.Context) {
	d.ensureSignal()
	d.ctx = c
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if d.at.IsZero() {
			return false
		}
		since := f.Now.Sub(d.at)
		d.rev.Set(d.rev.Peek() + 1)
		if since < 0 || since >= d.delay+d.dur {
			d.at = time.Time{}
			return false
		}
		return true
	})
	if d.at.IsZero() {
		loop.Stop()
	}
	prev := d.loop
	d.loop = loop
	ui.OnCleanup(func() {
		loop.Stop()
		if d.loop == loop {
			d.loop = prev
		}
		if d.ctx == c {
			d.ctx = nil
		}
	})
}

func (d *discRevealState) reset() {
	d.openGen++
	d.at = time.Time{}
	d.delay = 0
	d.dur = 0
	d.sawOpt = ""
	d.optKind = ""
	if d.loop != nil {
		d.loop.Stop()
	}
}

func (d *discRevealState) noteOptimistic(scope, kind string) {
	if scope == "" {
		return
	}
	d.sawOpt = scope
	d.optKind = kind
}

func (d *discRevealState) consumeOptimistic(scope string) string {
	if scope == "" || d.sawOpt != scope {
		return ""
	}
	kind := d.optKind
	d.sawOpt = ""
	d.optKind = ""
	return kind
}

func (d *discRevealState) start(c *ui.Context, delay, dur time.Duration) {
	d.ensureSignal()
	if c == nil {
		c = d.ctx
	}
	if c == nil || ui.Untrack(func() bool { return c.Preferences().ReduceMotion }) || dur <= 0 {
		d.at = time.Time{}
		if d.loop != nil {
			d.loop.Stop()
		}
		return
	}
	d.ctx = c
	d.at = c.Now()
	d.delay = max(0, delay)
	d.dur = dur
	if d.loop != nil {
		d.loop.Start()
	}
}

// progress returns the eased expansion factor in [0, 1] for disc headers.
// Returns 1 immediately whenever no reveal is active.
func (d *discRevealState) progress(pageMotion bool) float32 {
	d.ensureSignal()
	_ = d.rev.Get()
	if !pageMotion || d.at.IsZero() || d.dur <= 0 {
		return 1
	}
	c := d.ctx
	if c == nil {
		c = ui.Current()
	}
	if c == nil || c.Preferences().ReduceMotion {
		return 1
	}
	since := c.Now().Sub(d.at)
	if since <= d.delay {
		return 0
	}
	elapsed := since - d.delay
	if elapsed >= d.dur {
		return 1
	}
	p := float32(elapsed) / float32(d.dur)
	inv := 1 - p
	return 1 - inv*inv*inv // ease-out cubic
}

func (a *App) discRevealScope() string {
	id := a.Store.Search.Album.ID
	if id == "" {
		return ""
	}
	return id + "\x00" + a.pageKey
}

func (a *App) maybeStartDiscReveal(discCount int) {
	optKind := a.discReveal.consumeOptimistic(a.discRevealScope())
	if optKind == "" || discCount <= 1 || !a.pageCanSwapFade() {
		return
	}
	c := ui.Current()
	if c == nil {
		c = a.uiCtx()
	}
	if c == nil || ui.Untrack(func() bool { return c.Preferences().ReduceMotion }) {
		return
	}
	var delay time.Duration
	if optKind == "skeleton" {
		delay = a.tune.scaleDuration(searchSwitchIn.Delay)
	}
	dur := a.tune.scaleDuration(discRevealDuration)
	a.discReveal.start(c, delay, dur)
	if !a.tune.rec.recording {
		virtualDur := discRevealDuration + 80*time.Millisecond
		if optKind == "skeleton" {
			virtualDur += searchSwitchIn.Delay
		}
		a.beginMotionCapture("Disc headers", virtualDur)
	}
}

// trackPaneTransition dissolves a departing skeleton pane with progressive blur
// (U-03 single crisp layer rule) and fades the incoming tracklist in crisp
// after searchSwitchIn.Delay, honoring the motion debugger's speed scaler.
func (a *App) trackPaneTransition(el ui.Element) {
	if !a.PageMotion {
		return
	}
	el.Style(style.Dynamic(func() style.Attr {
		_ = a.sig.fly.Get()
		_ = a.sig.screen.Get()
		_ = a.sig.revTune.Get()
		if a.pageCanSwapFade() {
			return a.scaledAttr(
				trackPaneTransitionAttr,
				trackPaneTransitionSpec,
				fadeEnter,
				trackPaneExit,
			)
		}
		return ui.Animate(nil)
	}))
}

func (a *App) trackSkeletonRow(i int) {
	ui.Column().Key(i).Style(style.Width(style.Fill), style.Padding(0, scrollGutter, 0, 0)).Children(func() {
		ui.Column().Style(
			style.Padding(trackInset, 0, trackInset, 0),
			style.BorderColor(adaptiveInk.Line),
			style.BorderWidth(0, 0, 1, 0),
		).Children(func() {
			ui.Row().Style(stTrackRow).Children(func() {
				ui.Row().Style(style.Width(trackNumber), style.Justify(style.Center)).Children(func() {
					skeleton(18, 10)
				})
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.MinHeight(trackNamesHeight), style.Justify(style.Center)).Children(func() {
					skeleton(float32(140+(i*53)%160), 11)
				})
				ui.Row().Style(style.Width(trackLength), style.Justify(style.End)).Children(func() {
					skeleton(32, 10)
				})
				ui.Box().Style(style.Width(trackStateWidth), style.Height(trackControl))
			})
		})
	})
}

// pageTracks lists the page's songs in the lower panel: the album's by
// disc once read, in the state its download gives each, else the
// download's own tracks. Skeleton rows stand for them until either is
// there; a failed read of the album says so only where no download lists
// them. The stage bars show while the download runs.
func (a *App) pageTracks(accent func() style.Color) {
	a.discReveal.bind(ui.Current())
	s := a.Store
	col := ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Padding(14, 24, 0, 32))
	bar := ui.AnimateTo(func() float32 {
		_ = a.sig.revAlbum.Get()
		_ = a.sig.revJobStatus.Get()
		j := s.Detail()
		if j != nil && !j.Status.IsTerminal() {
			return stageWidth(a.pageWidth())
		}
		return 0
	}, orderlist.OrderMotion)

	type trackPaneKey struct {
		state string
		id    string
		gen   uint64
	}
	trackStateFn := func() trackPaneKey {
		_ = a.sig.revAlbum.Get()
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.screen.Get()
		p := &s.Search.Album
		j := s.Detail()
		gen := a.discReveal.openGen
		var items []domain.JobItem
		if j != nil {
			items = s.JobItems(j.ID)
		}
		switch {
		case p.ID != "" && p.Status == store.SearchReady:
			return trackPaneKey{state: "ready", id: p.ID, gen: gen}
		case len(items) > 0:
			return trackPaneKey{state: "items", id: j.ID, gen: gen}
		case p.ID != "" && p.Status == store.SearchFailed && (j == nil || j.RecordOnly):
			return trackPaneKey{state: "failed", id: p.ID, gen: gen}
		default:
			return trackPaneKey{state: "skeleton", id: p.ID, gen: gen}
		}
	}

	col.Children(func() {
		// Both "items" and "ready" render the real tracklist; share one pane key
		// so SearchReady enriches the existing rows in place instead of fading
		// the whole list out and back in.
		ui.DynamicOn(func() string {
			st := trackStateFn().state
			if st == "items" || st == "ready" {
				return "tracks"
			}
			return st
		}, func(paneKey string) {
			pane := ui.Column().Key(paneKey).Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip))
			a.trackPaneTransition(pane)
			pane.Children(func() {
				ui.DynamicOn(trackStateFn, func(tk trackPaneKey) {
					switch tk.state {
					case "ready":
						a.maybeStartDiscReveal(s.Search.Album.Album.DiscCount)
						a.albumTracks(accent, bar)
					case "items":
						a.discReveal.noteOptimistic(a.discRevealScope(), "items")
						a.trackList(accent, bar)
					case "failed":
						a.discReveal.consumeOptimistic(a.discRevealScope())
						searchFailed(s.Search.Album.Err, func() {
							s.RetryAlbum()
							a.Sync()
						})
					default:
						a.discReveal.noteOptimistic(a.discRevealScope(), "skeleton")
						ui.DynamicOn(func() int {
							_ = a.sig.revAlbum.Get()
							_ = a.sig.revJobStatus.Get()
							n := s.Search.Album.Hit.TrackCount
							if j := s.Detail(); j != nil && j.TotalItems > 0 {
								n = j.TotalItems
							}
							if n <= 0 {
								return 8
							}
							return min(n, 14)
						}, func(count int) {
							for i := range count {
								a.trackSkeletonRow(i)
							}
						})
					}
				})
			})
		})
	})
}

// listStill reports whether the page's list scrolls, which holds its stage
// bars still; its own scroll counts from this frame on.
func (a *App) listStill() bool {
	a.scrollState("album")
	return a.scrolling()
}

// jobMark is the mark a download gives its album's songs.
func jobMark(j *store.Job) store.MarkState {
	switch j.Status {
	case domain.JobQueued, domain.JobRunning:
		return store.MarkActive
	case domain.JobCompleted:
		return store.MarkDone
	}
	return store.MarkNone
}

// runListed reports whether a run has named every track it holds, so a
// song of the album it does not name is outside it: a song's run holds the
// one song from the start, an album's once its items match its total.
func runListed(j *store.Job, items []domain.JobItem) bool {
	if j == nil {
		return false
	}
	return j.Type == "song" || j.TotalItems > 0 && len(items) >= j.TotalItems
}

// albumListState resets the virtualized album track list's scroll state when
// switching to a different album or job.
func (a *App) albumListState(key string) *ui.ScrollState {
	if a.albumListKey != key || a.albumList == nil {
		a.albumListKey = key
		a.albumList = ui.NewScrollState()
		if a.scrolls == nil {
			a.scrolls, a.scrollSeen = map[string]*ui.ScrollState{}, map[string]float32{}
		}
		a.scrolls["album"] = a.albumList
		a.scrollSeen["album"] = 0
		if pending, ok := a.pendingScrolls["album"]; ok && pending.y > 0 && (pending.key == "" || key == "page:"+pending.key || key == pending.key) {
			a.albumList.ScrollTo(0, pending.y)
			a.scrollSeen["album"] = pending.y
		}
	}
	return a.albumList
}

// albumRow carries only comparable row identity (no slices or mutable State)
// so ui.List preserves mounted rows and their StageBar/hover animations across
// store revisions.
type albumRow struct {
	key      string
	trackID  string
	disc     int
	first    bool
	trackIdx int
}

// albumTracks lists the album's songs by disc using a virtualized ui.List so
// long albums and playlists only build visible rows each frame, with O(1)
// AdamID lookup into the active job's items.
func (a *App) albumTracks(accent func() style.Color, bar *ui.Animated) {
	s := a.Store
	listKey := "album:" + s.Search.Album.ID
	if a.pageKey != "" {
		listKey = "page:" + a.pageKey
	}
	st := a.albumListState(listKey)
	a.applyPendingScrollEffect("album", st)
	live := &albumLiveCache{}

	rows := ui.NewMemoFunc(func() []albumRow {
		_ = a.sig.revAlbum.Get()
		al := &s.Search.Album.Album
		if al.DiscCount > 1 {
			rows := make([]albumRow, 0, len(al.Tracks)+al.DiscCount)
			for i, t := range al.Tracks {
				if i == 0 || t.DiscNumber != al.Tracks[i-1].DiscNumber {
					rows = append(rows, albumRow{key: fmt.Sprint("disc", t.DiscNumber), disc: t.DiscNumber, first: i == 0, trackIdx: -1})
				}
				rows = append(rows, albumRow{key: fmt.Sprintf("%s#%d", t.ID, i), trackID: t.ID, trackIdx: i})
			}
			return rows
		}
		rows := make([]albumRow, len(al.Tracks))
		for i, t := range al.Tracks {
			rows[i] = albumRow{key: fmt.Sprintf("%s#%d", t.ID, i), trackID: t.ID, trackIdx: i}
		}
		return rows
	}, slices.Equal)

	ui.Box().Key("album-area").Style(style.Grow(1), style.MinHeight(0)).Children(func() {
		listCtx := ui.Current()
		rowEls := map[string]ui.Element{}
		keptIdx := -1
		pendingKey := ""
		var pendingSeq uint64
		var list *ui.ListElement[albumRow, string]
		keepFn := func() []int {
			if keptIdx >= 0 && keptIdx < len(ui.Untrack(rows.Get)) {
				return []int{keptIdx}
			}
			return nil
		}
		focusRow := func(targetIdx int) {
			cur := ui.Untrack(rows.Get)
			if targetIdx < 0 || targetIdx >= len(cur) {
				return
			}
			keptIdx = targetIdx
			if list != nil {
				list.Keep(keepFn)
				list.ScrollTo(targetIdx, 0)
			}
			tk := cur[targetIdx].key
			if el, ok := rowEls[tk]; ok && el.Valid() {
				pendingKey = ""
				el.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
				return
			}
			pendingKey = tk
			pendingSeq = a.inputSeq
		}
		stepTrack := func(fromIdx, delta int) {
			cur := ui.Untrack(rows.Get)
			for i := fromIdx + delta; i >= 0 && i < len(cur); i += delta {
				if cur[i].trackIdx >= 0 {
					focusRow(i)
					return
				}
			}
		}
		edgeTrack := func(last bool) {
			cur := ui.Untrack(rows.Get)
			if last {
				for i := len(cur) - 1; i >= 0; i-- {
					if cur[i].trackIdx >= 0 {
						focusRow(i)
						return
					}
				}
				return
			}
			for i := range cur {
				if cur[i].trackIdx >= 0 {
					focusRow(i)
					return
				}
			}
		}
		list = ui.List(rows, func(r albumRow) string { return r.key }, func(r albumRow, lr ui.ListRow) {
			rowEl := lr.Element()
			if r.trackIdx < 0 {
				rowEl.TabStop(false)
			} else {
				rowEl.Focusable()
				rowEls[r.key] = rowEl
				ui.OnCleanup(func() {
					if cur, ok := rowEls[r.key]; ok && cur == rowEl {
						delete(rowEls, r.key)
					}
				})
				if pendingKey == r.key {
					wantSeq := pendingSeq
					pendingKey = ""
					if a.Screen == ScreenAlbum && !a.focusMovedAway(listCtx, wantSeq, list.Element) {
						afterNextFrame(func() {
							if a.Screen == ScreenAlbum && rowEl.Valid() && !a.focusMovedAway(listCtx, wantSeq, list.Element) {
								rowEl.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
							}
						})
					}
				}
			}
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, scrollGutter, 0, 0)).Children(func() {
				if r.trackIdx < 0 {
					top := float32(18)
					if r.first {
						top = 4
					}
					fullH := top + 28 + 2
					ui.Column().Key(r.key).Style(
						style.Width(style.Fill),
						style.Height(func() style.Length {
							p := a.discReveal.progress(a.PageMotion)
							if p >= 1 {
								return style.Px(fullH)
							}
							return style.Px(fullH * p)
						}),
						style.Justify(style.End),
						style.Overflow(style.Clip),
					).Children(func() {
						ui.Row().Style(
							style.Height(28),
							style.NoShrink(true),
							style.PaddingStart(trackLead),
							style.Margin(top, 0, 2, 0),
							style.Align(style.Center),
							ui.LiveOpacity(func() float32 {
								p := a.discReveal.progress(a.PageMotion)
								if p >= 1 {
									return 1
								}
								return textmorph.Unit((p - 0.35) / 0.65)
							}),
						).Children(func() {
							label(locales.AlbumDiscNumber(r.disc))
						})
					})
					return
				}
				lookupTrack := func() client.AlbumTrack {
					tracks := s.Search.Album.Album.Tracks
					if r.trackIdx >= 0 && r.trackIdx < len(tracks) && tracks[r.trackIdx].ID == r.trackID {
						return tracks[r.trackIdx]
					}
					for _, t := range tracks {
						if t.ID == r.trackID {
							return t
						}
					}
					return client.AlbumTrack{ID: r.trackID}
				}
				rowEl.OnKey(func(k ui.KeyEvent) bool {
					if k.Mods != 0 {
						return false
					}
					switch k.Key {
					case ui.KeyDown:
						stepTrack(lr.Index(), 1)
						return true
					case ui.KeyUp:
						stepTrack(lr.Index(), -1)
						return true
					case ui.KeyHome:
						edgeTrack(false)
						return true
					case ui.KeyEnd:
						edgeTrack(true)
						return true
					case ui.KeyEnter:
						if !rowEl.Focused() {
							return false
						}
						if a.Player != nil {
							t := ui.Untrack(lookupTrack)
							restricted := albumTrackRightsRestricted(t, nil)
							if t.Kind == "music-video" {
								if a.Player.CanPlayVideo() && !restricted {
									a.playAlbum(r.trackIdx)
								}
							} else if a.Player.Enabled() && isPlayableAlbumTrack(t) && !restricted {
								entry := albumEntry(s.Search.Album.ID, r.trackIdx)
								if a.Player.matchesTrack(t.ID, entry, a.isFirstAlbumTrackOccurrence(r.trackIdx, t.ID)) {
									a.Player.toggle()
								} else {
									a.playAlbum(r.trackIdx)
								}
							}
						}
						return true
					case ui.KeySpace:
						if !rowEl.Focused() {
							return false
						}
						if !k.Repeat && a.Player != nil && a.Player.active() {
							a.Player.toggle()
						}
						return true
					}
					return false
				})
				initial := ui.Untrack(lookupTrack)
				a.trackLine(live, initial, func() client.AlbumTrack {
					t := lookupTrack()
					if t.Name == "" && initial.Name != "" {
						return initial
					}
					return t
				}, r.key, r.trackIdx, accent, bar)
			})
		}).EstimatedRowHeight(trackRowHeight)
		list.Keep(keepFn)
		listEl := list.Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).Key("album").TrackScroll(st)
		if a.PageMotion {
			list.Overscan(0)
			ui.AfterFrame(func() { list.Overscan(2) })
		}
		a.bindScrollbar(listEl)
		a.watchScroll("album", st)
		a.fadeEdgesPanel("album", listEl, st, detailGround, a.detailEdgeFadeOpacity)
	})
}

// albumLiveCache caches the active job's AdamID -> item index mapping once per
// structural revision (job status / records / album / search) so every visible
// trackLine resolves its job item in O(1) and subscribes only to its own
// per-item revision signal (a.itemRev(jobID, itemID)).
type albumLiveKey struct {
	jobStatus uint64
	records   uint64
	album     uint64
	search    uint64
}

type albumLiveCache struct {
	key         albumLiveKey
	jobID       string
	itemLen     int
	itemsPtr    *domain.JobItem
	albumArtist string
	albumMark   store.MarkState
	listed      bool
	byAdamID    map[string]int
}

func (c *albumLiveCache) refresh(a *App, key albumLiveKey) {
	if c.key == key {
		return
	}
	c.key = key
	prevJobID := c.jobID
	prevLen := c.itemLen
	prevPtr := c.itemsPtr
	s := a.Store
	p := &s.Search.Album
	c.albumArtist = p.Album.ArtistName
	c.albumMark = store.MarkNone
	c.jobID = ""
	j := s.Detail()
	run := j
	var items []domain.JobItem
	if j != nil {
		c.albumMark = jobMark(j)
		c.jobID = j.ID
		items = s.JobItems(j.ID)
	} else {
		var job string
		if c.albumMark, job = s.HitMark(a.albumPageHit(p)); c.albumMark != store.MarkNone {
			c.jobID = job
			items = s.JobItems(job)
			run = s.Job(job)
		}
	}
	c.listed = runListed(run, items)
	n := len(items)
	var ptr *domain.JobItem
	if n > 0 {
		ptr = &items[0]
	}
	c.itemLen = n
	c.itemsPtr = ptr
	if n == 0 {
		clear(c.byAdamID)
		return
	}
	if prevJobID == c.jobID && prevLen == n && prevPtr == ptr && c.byAdamID != nil {
		return
	}
	if c.byAdamID == nil {
		c.byAdamID = make(map[string]int, n)
	} else {
		clear(c.byAdamID)
	}
	for i := range items {
		if aid := items[i].AdamID; aid != "" {
			if _, exists := c.byAdamID[aid]; !exists {
				c.byAdamID[aid] = i
			}
		}
	}
}

func (c *albumLiveCache) item(s *store.Store, adamID string) *domain.JobItem {
	if adamID == "" || c.jobID == "" {
		return nil
	}
	items := s.JobItems(c.jobID)
	if i, ok := c.byAdamID[adamID]; ok && i < len(items) {
		return &items[i]
	}
	return nil
}

func (a *App) albumTrackLive(live *albumLiveCache, t client.AlbumTrack, trackIdx int, watchNext bool) (albumArtist string, albumMark store.MarkState, listed bool, m trackMark, nextLit bool) {
	live.refresh(a, albumLiveKey{
		jobStatus: a.sig.revJobStatus.Get(),
		records:   a.sig.revRecords.Get(),
		album:     a.sig.revAlbum.Get(),
		search:    a.sig.revSearch.Get(),
	})
	s := a.Store
	al := &s.Search.Album.Album
	albumArtist, albumMark, listed = live.albumArtist, live.albumMark, live.listed
	it := live.item(s, t.ID)
	if it != nil && live.jobID != "" {
		_ = a.itemRev(live.jobID, it.ID)
	}
	m.mark, m.item = s.TrackMarkWith(t, albumMark, it)
	if watchNext && trackIdx+1 < len(al.Tracks) {
		if nit := live.item(s, al.Tracks[trackIdx+1].ID); nit != nil {
			if live.jobID != "" {
				_ = a.itemRev(live.jobID, nit.ID)
			}
			if trackLit(nit) {
				nextLit = true
			}
		}
	}
	return albumArtist, albumMark, listed, m, nextLit
}

// albumFacts are what the album screen shows of an album: the album once
// read, else the hit it opened from.
type albumFacts struct {
	title, artist, artwork, genre, releaseDate string
	traits                                     []string
	explicit                                   bool
	tracks                                     int
	pal                                        Palette
	// motion is the album's motion cover once it is read, and motionPal
	// that cover's own palette (jobPalette says why).
	motion    string
	motionPal Palette
}

// albumPageHit returns p.Hit enriched with the resolved release track count
// and audio traits once SearchReady, adding back WithheldCount when tracks come
// from len(p.Album.Tracks) (available tracks) so MarkTotal never subtracts
// withheld tracks twice.
func (a *App) albumPageHit(p *store.AlbumPage) client.SearchHit {
	h := p.Hit
	if p.Status == store.SearchReady {
		if h.URL == "" && p.Album.URL != "" {
			h.URL = p.Album.URL
		}
		if len(p.Album.Tracks) > 0 {
			tracks := len(p.Album.Tracks)
			if r := a.Store.HitRecord(h); r != nil && r.WithheldCount > 0 {
				tracks += r.WithheldCount
			}
			if tracks > h.TrackCount {
				h.TrackCount = tracks
			}
		}
		if len(h.AudioTraits) == 0 && len(p.Album.AudioTraits) > 0 {
			h.AudioTraits = p.Album.AudioTraits
		}
	}
	return h
}

func albumOf(p *store.AlbumPage) albumFacts {
	h := p.Hit
	f := albumFacts{title: h.Name, artist: h.ArtistName, artwork: h.ArtworkURL, genre: h.Genre, traits: h.AudioTraits,
		explicit: h.ContentRating == "explicit", tracks: h.TrackCount, pal: hitPalette(h)}
	date := h.ReleaseDate
	if p.Status == store.SearchReady {
		al := p.Album
		f.title = firstNonEmptyStr(al.Title, f.title)
		f.artist = firstNonEmptyStr(al.ArtistName, f.artist)
		f.artwork = firstNonEmptyStr(al.ArtworkURL, f.artwork)
		f.genre = firstNonEmptyStr(al.Genre, f.genre)
		date = firstNonEmptyStr(al.ReleaseDate, date)
		if len(al.AudioTraits) > 0 {
			f.traits = al.AudioTraits
		}
		f.explicit = f.explicit || al.ContentRating == "explicit"
		f.tracks = len(al.Tracks)
		if pal := ParsePalette(al.ArtworkBgColor, al.ArtworkTextColor1, al.ArtworkTextColor2, al.ArtworkTextColor3, al.ArtworkTextColor4); pal.OK {
			f.pal = pal
		}
		if f.motion = al.MotionArtworkURL; f.motion != "" {
			f.motionPal = ParsePalette(al.MotionArtworkBgColor, al.MotionArtworkTextColor1, al.MotionArtworkTextColor2, al.MotionArtworkTextColor3, al.MotionArtworkTextColor4)
		}
	}
	f.releaseDate = date
	f.title = firstNonEmptyStr(f.title, locales.KindAlbum())
	return f
}

// releaseDateForms formats an ISO-8601 release date into its dot-separated
// calendar representation (YYYY.MM.DD, YYYY.MM, or YYYY) and its four-digit year
// without any timezone conversion.
func releaseDateForms(raw string) (full, year string) {
	full, _ = config.FormatReleaseDate(raw, "YYYY.MM.DD")
	year, _ = config.FormatReleaseDate(raw, "YYYY")
	return full, year
}

// trackMark is a song's mark and, while a job of its album holds it, the
// job's track.
type trackMark struct {
	mark store.MarkState
	item *domain.JobItem
}

// lit reports whether the song's row is highlighted, as a download's
// track: its job works on it now.
func (m trackMark) lit() bool { return m.item != nil && trackLit(m.item) }

// trackLine is one song of the album: its number, title, and under it what
// its job is doing with it, else the artists when they are not the album's,
// else what the job made of it; its stage bar while bar is wide, its
// length, and its state: the job's for a song its album's job holds, else
// a check for one on disk, the queue's mark for one on its way, else a
// download of the song alone while the row is pointed at.
func (a *App) trackLine(live *albumLiveCache, initial client.AlbumTrack, curTrack func() client.AlbumTrack, rowKey string, trackIdx int, accent func() style.Color, bar *ui.Animated) {
	s := a.Store

	rowState := func(watchNext bool) (t client.AlbumTrack, th client.SearchHit, albumArtist string, albumMark store.MarkState, listed bool, m trackMark, nextLit, queued, wait, lit bool) {
		t = curTrack()
		th = store.TrackHit(t)
		albumArtist, albumMark, listed, m, nextLit = a.albumTrackLive(live, t, trackIdx, watchNext)
		queued = albumMark == store.MarkActive && !listed && m.item == nil && m.mark == store.MarkNone
		since, starting := s.Search.Starting[a.hitKey(th)]
		wait = a.waited(starting, since)
		lit = m.lit()
		return
	}

	const (
		stateModeEmpty uint8 = iota
		stateModeWord
		stateModeStarting
		stateModeDownload
	)
	type trackLineMeta struct {
		bgKind     uint8 // 0 none, 1 lit, 2 wait
		hoverable  bool
		doneNum    bool
		restricted bool
		subCol     uint8 // 0 muted, 1 warn, 2 bad
		stateMode  uint8
		stateDisp  trackStateDisp
	}

	borderHidden := ui.NewMemo(func() bool {
		_, _, _, _, _, _, nextLit, _, _, lit := rowState(true)
		return lit || nextLit
	})
	metaMemo := ui.NewMemo(func() trackLineMeta {
		t, th, _, _, _, m, _, queued, wait, lit := rowState(false)
		var bg uint8
		if m.item != nil && itemWaitActive(m.item) != nil {
			bg = 2
		} else if lit {
			bg = 1
		}
		var subCol uint8
		if m.item != nil && itemWaitActive(m.item) != nil {
			subCol = 1
		} else if m.item != nil && m.item.Status == domain.ItemFailed {
			subCol = 2
		}
		var mode uint8
		var disp trackStateDisp
		switch {
		case m.item != nil:
			mode = stateModeWord
			if m.item.Status == domain.ItemCompleted || m.item.Status == domain.ItemSkipped {
				if dmg, _ := trackALACDamage(&s.Search.Album, t.ID, m.item); dmg.HasDamage() {
					disp = trackStateDisp{ic: icWarn, text: alacStateLabel(dmg), col: adaptiveInk.Warn}
					break
				} else if dmg.IsRemoteRepaired() {
					disp = trackStateDisp{ic: icCheck, text: locales.TrackStateALACRepaired(), col: adaptiveInk.OK}
					break
				}
				if fb := trackCodecFallback(&s.Search.Album, t.ID, m.item); fb.HasFallback() {
					if fb.IsLossyDowngrade() {
						disp = trackStateDisp{ic: icWarn, text: locales.TrackStateDowngraded(), col: adaptiveInk.Warn}
					} else {
						disp = trackStateDisp{ic: icCheck, text: locales.TrackStateFallback(), col: adaptiveInk.Muted}
					}
					break
				}
			}
			disp = trackStateDisplay(m.item)
		case m.mark == store.MarkDone:
			mode = stateModeWord
			if dmg, _ := trackALACDamage(&s.Search.Album, t.ID, nil); dmg.HasDamage() {
				disp = trackStateDisp{ic: icWarn, text: alacStateLabel(dmg), col: adaptiveInk.Warn}
				break
			} else if dmg.IsRemoteRepaired() {
				disp = trackStateDisp{ic: icCheck, text: locales.TrackStateALACRepaired(), col: adaptiveInk.OK}
				break
			}
			if fb := trackCodecFallback(&s.Search.Album, t.ID, nil); fb.HasFallback() {
				if fb.IsLossyDowngrade() {
					disp = trackStateDisp{ic: icWarn, text: locales.TrackStateDowngraded(), col: adaptiveInk.Warn}
				} else {
					disp = trackStateDisp{ic: icCheck, text: locales.TrackStateFallback(), col: adaptiveInk.Muted}
				}
				break
			}
			disp = trackStateDisp{ic: icCheck, text: locales.TrackStateOnDisk(), col: adaptiveInk.OK}
		case t.State == domain.AudioUnavailable:
			mode = stateModeWord
			if t.DurationMS <= 0 {
				disp = trackStateDisp{ic: icLock, text: locales.TrackStateRightsRestricted(), col: adaptiveInk.Skip}
			} else {
				disp = trackStateDisp{ic: icMinus, text: locales.TrackStateNotOffered(), col: adaptiveInk.Skip}
			}
		case queued || m.mark == store.MarkActive && waiting(m.item):
			mode = stateModeWord
			disp = trackStateDisp{ic: icClock, text: locales.TrackStateWaiting(), col: adaptiveInk.Muted}
		case m.mark == store.MarkActive:
			mode = stateModeWord
			disp = trackStateDisp{ic: icDown, text: locales.TileInQueue(), col: adaptiveInk.Accent}
		case wait:
			mode = stateModeStarting
		case th.URL != "":
			mode = stateModeDownload
		}
		return trackLineMeta{
			bgKind:     bg,
			hoverable:  !lit && m.mark == store.MarkNone && m.item == nil && t.State != domain.AudioUnavailable && !wait && !queued,
			doneNum:    m.mark == store.MarkDone,
			restricted: albumTrackRightsRestricted(t, m.item),
			subCol:     subCol,
			stateMode:  mode,
			stateDisp:  disp,
		}
	})
	bgMemo := ui.NewMemo(func() uint8 { return metaMemo.Get().bgKind })
	hoverableMemo := ui.NewMemo(func() bool { return metaMemo.Get().hoverable })
	doneNumMemo := ui.NewMemo(func() bool { return metaMemo.Get().doneNum })
	restrictedMemo := ui.NewMemo(func() bool { return metaMemo.Get().restricted })
	subColMemo := ui.NewMemo(func() uint8 { return metaMemo.Get().subCol })
	stateModeMemo := ui.NewMemo(func() uint8 { return metaMemo.Get().stateMode })
	stateIcMemo := ui.NewMemo(func() *ui.SVG { return metaMemo.Get().stateDisp.ic })
	stateTextMemo := ui.NewMemo(func() string { return metaMemo.Get().stateDisp.text })
	stateColMemo := ui.NewMemo(func() style.Color { return metaMemo.Get().stateDisp.col })
	titleMemo := ui.NewMemo(func() string {
		_ = a.sig.revAlbum.Get()
		return curTrack().Name
	})
	subTextMemo := ui.NewMemo(func() string {
		_ = a.sig.etaTick.Get()
		t, _, albumArtist, _, _, m, _, _, _, lit := rowState(false)
		switch it := m.item; {
		case it != nil && itemWaitActive(it) != nil:
			return a.trackSubText(it)
		case it != nil && it.Status == domain.ItemUnavailable:
			sub := a.trackSubText(it)
			if sub != "" && t.ArtistName != "" && t.ArtistName != albumArtist {
				return t.ArtistName + " · " + sub
			}
			if sub != "" {
				return sub
			}
			if t.ArtistName != "" && t.ArtistName != albumArtist {
				return t.ArtistName
			}
			return ""
		case it != nil && (lit || it.Status == domain.ItemFailed || it.Attempt > 1) && a.trackSubText(it) != "":
			return a.trackSubText(it)
		case it == nil && t.State == domain.AudioUnavailable && t.DurationMS <= 0:
			sub := locales.TrackSubRightsRestricted()
			if t.ArtistName != "" && t.ArtistName != albumArtist {
				return t.ArtistName + " · " + sub
			}
			return sub
		case t.ArtistName != "" && t.ArtistName != albumArtist:
			return t.ArtistName
		case it != nil:
			return a.trackSubText(it)
		default:
			return ""
		}
	})
	tipMemo := ui.NewMemo(func() string {
		_ = a.sig.etaTick.Get()
		t, _, _, _, _, m, _, _, _, _ := rowState(false)
		if m.item != nil {
			if n := itemWaitActive(m.item); n != nil {
				return waitNoticeTooltip(n, a.uiCtx().Now())
			}
		}
		if m.mark == store.MarkDone || (m.item != nil && (m.item.Status == domain.ItemCompleted || m.item.Status == domain.ItemSkipped)) {
			dmg, sr := trackALACDamage(&s.Search.Album, t.ID, m.item)
			fb := trackCodecFallback(&s.Search.Album, t.ID, m.item)
			return trackWarningTooltip(dmg, sr, fb)
		}
		return ""
	})

	ui.Column().Key(rowKey).Style(
		style.Padding(trackInset, 0, trackInset, 0),
		style.BorderColor(func() style.Color {
			if borderHidden.Get() {
				return style.Transparent
			}
			return adaptiveInk.Line
		}),
		style.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		row := ui.Row().Style(
			stTrackRow,
			style.Background(func() style.Color {
				switch bgMemo.Get() {
				case 2:
					return adaptiveInk.WarnSoft.Alpha(0.55)
				case 1:
					return adaptiveInk.AccentSoft.Alpha(0.45)
				default:
					return style.Transparent
				}
			}),
			style.When(hoverableMemo.Get, style.Hover(style.Background(adaptiveInk.Fg.Alpha(0.055)))),
		).Group()
		row.Children(func() {
			n := mono(strconv.Itoa(initial.TrackNumber), 12).Style(
				style.TextColor(func() style.Color {
					if doneNumMemo.Get() {
						return adaptiveInk.Muted
					}
					return adaptiveInk.Faint
				}),
				style.Width(trackNumber), style.TextAlign(style.Center),
			)
			if initial.Kind != "music-video" {
				a.playerNumber(n, initial.ID, trackIdx, "", func() bool { return isPlayableAlbumTrack(curTrack()) && !restrictedMemo.Get() })
			} else {
				a.embeddedVideoPlayable(initial.ArtworkURL, s.Search.Album.Album.ArtworkURL, initial.ID, trackIdx, "", func() bool { return !restrictedMemo.Get() })
			}
			trackNamesStyledFn(titleMemo.Get, initial.ContentRating == "explicit", func() style.Color {
				if restrictedMemo.Get() {
					return adaptiveInk.Muted
				}
				return adaptiveInk.Fg
			}, subTextMemo.Get, func() style.Color {
				switch subColMemo.Get() {
				case 1:
					return adaptiveInk.Warn
				case 2:
					return adaptiveInk.Bad
				default:
					return adaptiveInk.Muted
				}
			})
			stageCellFn(func() *domain.JobItem {
				_, _, _, _, _, m, _, _, _, _ := rowState(false)
				return m.item
			}, accent, bar, a.listStill)
			trackDuration(a.songLength(initial.DurationMS))
			state := ui.Row().Style(style.Width(trackStateWidth), style.Height(trackControl), style.Gap(6), style.Justify(style.End), style.Align(style.Center))
			state.Tooltip(tipMemo.Get)
			state.Children(func() {
				ui.DynamicOn(stateModeMemo.Get, func(mode uint8) {
					switch mode {
					case stateModeWord:
						ui.Icon(stateIcMemo.Get).Style(style.FontSize(13), style.TextColor(stateColMemo.Get))
						ui.Text(stateTextMemo.Get).Style(style.FontSize(12), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(stateColMemo.Get), style.SingleLine(true))
					case stateModeStarting:
						ui.Text("…").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(adaptiveInk.Muted))
					case stateModeDownload:
						// A song of a library playlist that the catalog does not
						// have has no download.
						a.trackDownload(store.TrackHit(ui.Untrack(curTrack)))
					}
				})
			})
		})
	})
}

// trackNamesFn is a row's title and reactive subtitle; a row without one
// centers its title in the same height, which lines it up with its number
// and keeps the rows' rhythm.
func trackNamesStyledFn(title func() string, explicit bool, titleCol func() style.Color, sub func() string, subCol func() style.Color) {
	ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.MinHeight(trackNamesHeight), style.Gap(2), style.Justify(style.Center)).Children(func() {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			attrs := []style.Attr{style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1)}
			if titleCol != nil {
				attrs = append(attrs, style.TextColor(titleCol))
			}
			ui.Text(title).Style(attrs...)
			if explicit {
				explicitBadge()
			}
		})
		ui.Show(func() bool { return sub() != "" }, func() {
			metaTextFn(sub, 11).Style(style.TextColor(subCol), style.SingleLine(true), style.Ellipsis("…"))
		})
	})
}

// trackDuration is a song's length in its column, "" where it is not
// known (songLength).
func trackDuration(length string) {
	mono(length, 12).Style(style.TextColor(adaptiveInk.Muted), style.Width(trackLength), style.TextAlign(style.End))
}

// trackDurationFn is trackDuration for a reactive length closure.
func trackDurationFn(length func() string) {
	monoFn(length, 12).Style(style.TextColor(adaptiveInk.Muted), style.Width(trackLength), style.TextAlign(style.End))
}

// waiting reports a track of a running job that has not started yet; nil
// is a song downloaded alone, whose job's tracks the screen does not read.
func waiting(it *domain.JobItem) bool {
	return it != nil && (it.Status == domain.ItemQueued || it.Status == domain.ItemResolving || it.Status == domain.ItemWaitingDownload)
}

// trackDownload downloads one song of the album alone; it sits faint at rest
// on desktop (rising to full strength on hover/focus) and clearly visible on
// touch devices where hover is unavailable.
func (a *App) trackDownload(th client.SearchHit) {
	b := ui.ButtonBase().Key("download").Style(
		stTrackDownloadBtn,
		style.Dynamic(func() style.Attr {
			if a.isPhone() {
				return style.Of(
					style.Width(38), style.Height(38),
					style.Background(adaptiveInk.Raise2),
					style.Opacity(1),
				)
			}
			if a.isTouch() {
				return style.Opacity(0.85)
			}
			return style.Attr{}
		}),
		ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}}),
	).Label(locales.TileDownloadItem(th.Name))
	b.OnClick(func() {
		a.download(th)
	})
	b.Children(func() {
		ui.Icon(icDown).Style(style.FontSize(14), style.TextColor(adaptiveInk.Fg))
	})
}

// pageTracksMobile renders the album's or download's tracks inline inside the
// unified phone vertical ScrollView ("album-mobile") without nested scrolling.
func (a *App) pageTracksMobile(accent func() style.Color) {
	s := a.Store
	type trackPaneKey struct {
		state string
		id    string
	}
	trackStateFn := func() trackPaneKey {
		_ = a.sig.revAlbum.Get()
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.screen.Get()
		p := &s.Search.Album
		j := s.Detail()
		var items []domain.JobItem
		if j != nil {
			items = s.JobItems(j.ID)
		}
		switch {
		case p.ID != "" && p.Status == store.SearchReady:
			return trackPaneKey{state: "ready", id: p.ID}
		case len(items) > 0:
			return trackPaneKey{state: "items", id: j.ID}
		case p.ID != "" && p.Status == store.SearchFailed && (j == nil || j.RecordOnly):
			return trackPaneKey{state: "failed", id: p.ID}
		default:
			return trackPaneKey{state: "skeleton", id: p.ID}
		}
	}

	ui.Column().Key("tracks-mobile").Style(style.Width(style.Fill)).Children(func() {
		ui.DynamicOn(trackStateFn, func(tk trackPaneKey) {
			switch tk.state {
			case "ready":
				live := &albumLiveCache{}
				rows := ui.NewMemoFunc(func() []albumRow {
					_ = a.sig.revAlbum.Get()
					al := &s.Search.Album.Album
					if al.DiscCount > 1 {
						rows := make([]albumRow, 0, len(al.Tracks)+al.DiscCount)
						for i, t := range al.Tracks {
							if i == 0 || t.DiscNumber != al.Tracks[i-1].DiscNumber {
								rows = append(rows, albumRow{key: fmt.Sprint("disc", t.DiscNumber), disc: t.DiscNumber, first: i == 0, trackIdx: -1})
							}
							rows = append(rows, albumRow{key: fmt.Sprintf("%s#%d", t.ID, i), trackID: t.ID, trackIdx: i})
						}
						return rows
					}
					rows := make([]albumRow, len(al.Tracks))
					for i, t := range al.Tracks {
						rows[i] = albumRow{key: fmt.Sprintf("%s#%d", t.ID, i), trackID: t.ID, trackIdx: i}
					}
					return rows
				}, slices.Equal)
				ui.For(rows.Get, func(r albumRow) string { return r.key }, func(r albumRow) {
					if r.trackIdx < 0 {
						top := float32(16)
						if r.first {
							top = 4
						}
						ui.Row().Key(r.key).Style(style.Height(26), style.PaddingStart(trackNumberMobile+10), style.Margin(top, 0, 2, 0), style.Align(style.Center)).Children(func() {
							label(locales.AlbumDiscNumber(r.disc))
						})
						return
					}
					lookupTrack := func() client.AlbumTrack {
						tracks := s.Search.Album.Album.Tracks
						if r.trackIdx >= 0 && r.trackIdx < len(tracks) && tracks[r.trackIdx].ID == r.trackID {
							return tracks[r.trackIdx]
						}
						for _, t := range tracks {
							if t.ID == r.trackID {
								return t
							}
						}
						return client.AlbumTrack{ID: r.trackID}
					}
					initial := ui.Untrack(lookupTrack)
					a.trackLineMobile(live, initial, func() client.AlbumTrack {
						t := lookupTrack()
						if t.Name == "" && initial.Name != "" {
							return initial
						}
						return t
					}, r.key, r.trackIdx, accent)
				})
			case "items":
				jobID := tk.id
				itemIDs := ui.NewMemoFunc(func() []string {
					_ = a.sig.revJobStatus.Get()
					j := s.Detail()
					if j == nil {
						return nil
					}
					items := s.JobItems(j.ID)
					ids := make([]string, len(items))
					for i := range items {
						ids[i] = items[i].ID
					}
					return ids
				}, slices.Equal)
				lookupItem := func(id string) domain.JobItem {
					if it, _, ok := s.JobItem(jobID, id); ok {
						return it
					}
					return domain.JobItem{ID: id}
				}
				ui.For(itemIDs.Get, func(id string) string { return id }, func(id string) {
					initial := ui.Untrack(func() domain.JobItem { return lookupItem(id) })
					a.trackRowMobile(jobID, initial, accent)
				})
			case "failed":
				searchFailed(s.Search.Album.Err, func() {
					s.RetryAlbum()
					a.Sync()
				})
			default:
				ui.DynamicOn(func() int {
					_ = a.sig.revAlbum.Get()
					_ = a.sig.revJobStatus.Get()
					n := s.Search.Album.Hit.TrackCount
					if j := s.Detail(); j != nil && j.TotalItems > 0 {
						n = j.TotalItems
					}
					if n <= 0 {
						return 6
					}
					return min(n, 10)
				}, func(count int) {
					for i := range count {
						ui.Row().Key(i).Style(
							style.Padding(10, 0), style.Gap(10), style.Align(style.Center),
							style.BorderColor(adaptiveInk.Line), style.BorderWidth(0, 0, 1, 0),
						).Children(func() {
							ui.Row().Style(style.Width(trackNumberMobile), style.Justify(style.Center)).Children(func() {
								skeleton(16, 10)
							})
							ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
								skeleton(float32(120+(i*37)%110), 11)
							})
							skeleton(30, 10)
						})
					}
				})
			}
		})
	})
}

// trackLineMobile renders a compact phone album track row with 22 DIP track
// number, full-width flexible title/subtitle (plus inline 3 DIP StageBar when
// actively downloading), and compact trailing duration/status or download icon.
func (a *App) trackLineMobile(live *albumLiveCache, initial client.AlbumTrack, curTrack func() client.AlbumTrack, rowKey string, trackIdx int, accent func() style.Color) {
	s := a.Store
	rowState := func(watchNext bool) (t client.AlbumTrack, th client.SearchHit, albumArtist string, albumMark store.MarkState, listed bool, m trackMark, nextLit, queued, wait, lit bool) {
		t = curTrack()
		th = store.TrackHit(t)
		albumArtist, albumMark, listed, m, nextLit = a.albumTrackLive(live, t, trackIdx, watchNext)
		queued = albumMark == store.MarkActive && !listed && m.item == nil && m.mark == store.MarkNone
		since, starting := s.Search.Starting[a.hitKey(th)]
		wait = a.waited(starting, since)
		lit = m.lit()
		return
	}

	const (
		stateModeEmpty uint8 = iota
		stateModeWord
		stateModeStarting
		stateModeDownload
	)
	type mobileMeta struct {
		bgKind     uint8
		doneNum    bool
		restricted bool
		subCol     uint8
		stateMode  uint8
		stateDisp  trackStateDisp
		running    bool
	}
	borderHidden := ui.NewMemo(func() bool {
		_, _, _, _, _, _, nextLit, _, _, lit := rowState(true)
		return lit || nextLit
	})
	metaMemo := ui.NewMemo(func() mobileMeta {
		t, th, _, _, _, m, _, queued, wait, lit := rowState(false)
		var bg uint8
		if m.item != nil && itemWaitActive(m.item) != nil {
			bg = 2
		} else if lit {
			bg = 1
		}
		var subCol uint8
		if m.item != nil && itemWaitActive(m.item) != nil {
			subCol = 1
		} else if m.item != nil && m.item.Status == domain.ItemFailed {
			subCol = 2
		}
		var mode uint8
		var disp trackStateDisp
		switch {
		case m.item != nil:
			mode = stateModeWord
			if m.item.Status == domain.ItemCompleted || m.item.Status == domain.ItemSkipped {
				if dmg, _ := trackALACDamage(&s.Search.Album, t.ID, m.item); dmg.HasDamage() {
					disp = trackStateDisp{ic: icWarn, text: alacStateLabel(dmg), col: adaptiveInk.Warn}
					break
				} else if dmg.IsRemoteRepaired() {
					disp = trackStateDisp{ic: icCheck, text: locales.TrackStateALACRepaired(), col: adaptiveInk.OK}
					break
				}
				if fb := trackCodecFallback(&s.Search.Album, t.ID, m.item); fb.HasFallback() {
					if fb.IsLossyDowngrade() {
						disp = trackStateDisp{ic: icWarn, text: locales.TrackStateDowngraded(), col: adaptiveInk.Warn}
					} else {
						disp = trackStateDisp{ic: icCheck, text: locales.TrackStateFallback(), col: adaptiveInk.Muted}
					}
					break
				}
			}
			disp = trackStateDisplay(m.item)
		case m.mark == store.MarkDone:
			mode = stateModeWord
			if dmg, _ := trackALACDamage(&s.Search.Album, t.ID, nil); dmg.HasDamage() {
				disp = trackStateDisp{ic: icWarn, text: alacStateLabel(dmg), col: adaptiveInk.Warn}
				break
			} else if dmg.IsRemoteRepaired() {
				disp = trackStateDisp{ic: icCheck, text: locales.TrackStateALACRepaired(), col: adaptiveInk.OK}
				break
			}
			if fb := trackCodecFallback(&s.Search.Album, t.ID, nil); fb.HasFallback() {
				if fb.IsLossyDowngrade() {
					disp = trackStateDisp{ic: icWarn, text: locales.TrackStateDowngraded(), col: adaptiveInk.Warn}
				} else {
					disp = trackStateDisp{ic: icCheck, text: locales.TrackStateFallback(), col: adaptiveInk.Muted}
				}
				break
			}
			disp = trackStateDisp{ic: icCheck, text: locales.TrackStateOnDisk(), col: adaptiveInk.OK}
		case t.State == domain.AudioUnavailable:
			mode = stateModeWord
			if t.DurationMS <= 0 {
				disp = trackStateDisp{ic: icLock, text: locales.TrackStateRightsRestricted(), col: adaptiveInk.Skip}
			} else {
				disp = trackStateDisp{ic: icMinus, text: locales.TrackStateNotOffered(), col: adaptiveInk.Skip}
			}
		case queued || m.mark == store.MarkActive && waiting(m.item):
			mode = stateModeWord
			disp = trackStateDisp{ic: icClock, text: locales.TrackStateWaiting(), col: adaptiveInk.Muted}
		case m.mark == store.MarkActive:
			mode = stateModeWord
			disp = trackStateDisp{ic: icDown, text: locales.TileInQueue(), col: adaptiveInk.Accent}
		case wait:
			mode = stateModeStarting
		case th.URL != "":
			mode = stateModeDownload
		}
		return mobileMeta{
			bgKind:     bg,
			doneNum:    m.mark == store.MarkDone,
			restricted: albumTrackRightsRestricted(t, m.item),
			subCol:     subCol,
			stateMode:  mode,
			stateDisp:  disp,
			running:    m.item != nil && itemRunning(m.item),
		}
	})
	titleMemo := ui.NewMemo(func() string {
		_ = a.sig.revAlbum.Get()
		return curTrack().Name
	})
	subTextMemo := ui.NewMemo(func() string {
		_ = a.sig.etaTick.Get()
		t, _, albumArtist, _, _, m, _, _, _, lit := rowState(false)
		switch it := m.item; {
		case it != nil && itemWaitActive(it) != nil:
			return a.trackSubText(it)
		case it != nil && (lit || it.Status == domain.ItemFailed || it.Attempt > 1) && a.trackSubText(it) != "":
			return a.trackSubText(it)
		case it == nil && t.State == domain.AudioUnavailable && t.DurationMS <= 0:
			sub := locales.TrackSubRightsRestricted()
			if t.ArtistName != "" && t.ArtistName != albumArtist {
				return t.ArtistName + " · " + sub
			}
			return sub
		case t.ArtistName != "" && t.ArtistName != albumArtist:
			return t.ArtistName
		case it != nil:
			return a.trackSubText(it)
		default:
			return ""
		}
	})
	dur := a.songLength(initial.DurationMS)

	canPlay := func() bool {
		return a.Player != nil && a.Player.Enabled() && isPlayableAlbumTrack(curTrack()) && !metaMemo.Get().restricted
	}
	entry := albumEntry(a.Store.Search.Album.ID, trackIdx)
	firstOccurrence := a.isFirstAlbumTrackOccurrence(trackIdx, initial.ID)
	isCurrent := func() bool {
		return a.Player != nil && a.Player.matchesTrack(initial.ID, entry, firstOccurrence)
	}

	ui.Column().Key(rowKey).Style(
		style.Width(style.Fill),
		style.Padding(trackInset, 0, trackInset, 0),
		style.BorderColor(func() style.Color {
			if borderHidden.Get() {
				return style.Transparent
			}
			return adaptiveInk.Line
		}),
		style.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.Row().Style(
			style.Width(style.Fill),
			style.Gap(6),
			style.Padding(2, 0),
			style.Align(style.Center),
			style.Radius(radiusControl),
			style.Background(func() style.Color {
				switch metaMemo.Get().bgKind {
				case 2:
					return adaptiveInk.WarnSoft.Alpha(0.55)
				case 1:
					return adaptiveInk.AccentSoft.Alpha(0.45)
				default:
					return style.Transparent
				}
			}),
		).Children(func() {
			// Full-row tap target to play/toggle the track while keeping the
			// track number crisp and unobstructed (U-12).
			rowBtn := ui.ButtonBase().Key("play-row-"+rowKey).Label(titleMemo.Get).Style(
				style.Grow(1), style.Shrink(1), style.MinWidth(0),
				style.MinHeight(46), style.Padding(trackPadY-2, 4),
				style.Gap(10), style.Align(style.Center), style.Justify(style.Start),
				style.Radius(radiusControl),
				style.Cursor(func() style.CursorShape {
					if canPlay() {
						return style.CursorPointer
					}
					return style.CursorDefault
				}),
				style.When(canPlay, style.Pressed(style.Background(adaptiveInk.TrackPressed))),
			)
			rowBtn.OnClick(func() {
				if !canPlay() {
					return
				}
				if isCurrent() {
					a.Player.toggle()
				} else {
					a.playAlbum(trackIdx)
				}
			})
			rowBtn.Children(func() {
				mono(strconv.Itoa(initial.TrackNumber), 12).Style(
					style.TextColor(func() style.Color {
						if isCurrent() {
							return adaptiveInk.Accent
						}
						if metaMemo.Get().doneNum {
							return adaptiveInk.Muted
						}
						return adaptiveInk.Faint
					}),
					style.FontWeight(func() style.Weight {
						if isCurrent() {
							return 700
						}
						return 500
					}),
					style.Width(trackNumberMobile), style.NoShrink(true), style.TextAlign(style.Center),
				)
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.MinHeight(trackNamesHeight), style.Gap(3), style.Justify(style.Center)).Children(func() {
					ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
						ui.Text(titleMemo.Get).Style(
							style.FontSize(13.5), style.FontWeight(600),
							style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1),
							style.TextColor(func() style.Color {
								if isCurrent() {
									return adaptiveInk.Accent
								}
								if metaMemo.Get().restricted {
									return adaptiveInk.Muted
								}
								return adaptiveInk.Fg
							}),
						)
						if initial.ContentRating == "explicit" {
							explicitBadge()
						}
					})
					ui.Show(func() bool { return subTextMemo.Get() != "" }, func() {
						metaTextFn(subTextMemo.Get, 11).Style(
							style.TextColor(func() style.Color {
								switch metaMemo.Get().subCol {
								case 1:
									return adaptiveInk.Warn
								case 2:
									return adaptiveInk.Bad
								default:
									return adaptiveInk.Muted
								}
							}),
							style.SingleLine(true), style.Ellipsis("…"),
						)
					})
					ui.Show(func() bool { return metaMemo.Get().running }, func() {
						mobileStageBar(func() *domain.JobItem {
							_, _, _, _, _, m, _, _, _, _ := rowState(false)
							return m.item
						}, accent)
					})
				})
				if dur != "" {
					mono(dur, 11.5).Style(style.TextColor(adaptiveInk.Muted), style.NoShrink(true))
				}
			})
			ui.DynamicOn(func() uint8 { return metaMemo.Get().stateMode }, func(mode uint8) {
				switch mode {
				case stateModeWord:
					ui.Box().Style(style.Width(24), style.Height(38), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).
						Tooltip(func() string { return metaMemo.Get().stateDisp.text }).
						Children(func() {
							ui.Icon(func() *ui.SVG { return metaMemo.Get().stateDisp.ic }).Style(
								style.FontSize(14),
								style.TextColor(func() style.Color { return metaMemo.Get().stateDisp.col }),
							)
						})
				case stateModeStarting:
					ui.Box().Style(style.Width(38), style.Height(38), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Text("…").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(adaptiveInk.Muted))
					})
				case stateModeDownload:
					a.trackDownload(store.TrackHit(ui.Untrack(curTrack)))
				}
			})
		})
	})
}
