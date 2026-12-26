package ui

import (
	"fmt"
	"math"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/domain"
	"amdl/internal/format"
	"amdl/internal/progress"
)

type albumProgressSnap struct {
	album            progress.Album
	done             int
	failed           int
	unavailable      int
	rightsRestricted int
	total            int
	short            bool
	resolving        bool
}

type albumUnavailableCache struct {
	jobID            string
	status           domain.JobStatus
	itemLen          int
	itemsPtr         *domain.JobItem
	counters         uint64
	valid            bool
	unavailable      int
	rightsRestricted int
}

func (c *albumUnavailableCache) counts(j *store.Job) (unavailable, rightsRestricted int) {
	n := len(j.Items)
	var ptr *domain.JobItem
	if n > 0 {
		ptr = &j.Items[0]
	}
	counters := uint64(j.CompletedItems)<<36 ^ uint64(j.SkippedItems)<<24 ^ uint64(j.FailedItems)<<12 ^ uint64(j.CancelledItems)
	if c != nil && c.valid && c.jobID == j.ID && c.status == j.Status && c.itemLen == n && c.itemsPtr == ptr && c.counters == counters {
		return c.unavailable, c.rightsRestricted
	}
	for i := range j.Items {
		it := &j.Items[i]
		if it.Status == domain.ItemUnavailable {
			unavailable++
			if store.IsRightsUnavailable(it.StatusMessage) || store.IsRightsUnavailable(it.Error) {
				rightsRestricted++
			}
		}
	}
	if c != nil {
		c.jobID = j.ID
		c.status = j.Status
		c.itemLen = n
		c.itemsPtr = ptr
		c.counters = counters
		c.valid = true
		c.unavailable = unavailable
		c.rightsRestricted = rightsRestricted
	}
	return unavailable, rightsRestricted
}

func computeAlbumProgress(j *store.Job, page bool) albumProgressSnap {
	return computeAlbumProgressCached(j, page, nil)
}

func computeAlbumProgressCached(j *store.Job, page bool, cache *albumUnavailableCache) albumProgressSnap {
	if j == nil {
		return albumProgressSnap{}
	}
	a := j.Album()
	done, failed, total := a.OnDisk, a.Failed, a.Total
	unavailable, rightsRestricted := cache.counts(j)
	if total == 0 || len(j.Items) < j.TotalItems {
		// Before all tracks arrive, draw the bar from job counters + overall
		// progress so neither the bar nor the total uses a partial subset.
		done, failed, total = j.Done(), j.FailedItems, j.TotalItems
		a = outcomeCountsBar(j.CompletedItems, j.SkippedItems, j.FailedItems, j.CancelledItems, total, j.Status == domain.JobFailed, progress.Album{})
		if j.Status == domain.JobRunning && a.Total > 0 {
			live := min(1, max(a.Done, j.Overall()))
			if a.Total == 1 && a.Lit == 0 {
				a.Runs = []progress.Run{{Status: domain.ItemDownloading, Share: live}}
				a.Done = live
				a.Live = live
			} else {
				a.Live = live
			}
			a.Percent = j.Percent()
		}
	}
	if page && j.Status.IsTerminal() && total > 0 {
		// A run that ended shares what its tracks figure counts.
		a.Percent = int(math.Round(float64(done) * 100 / float64(total)))
	}
	return albumProgressSnap{
		album:            a,
		done:             done,
		failed:           failed,
		unavailable:      unavailable,
		rightsRestricted: rightsRestricted,
		total:            total,
		short:            j.Status == domain.JobFailed || j.Status == domain.JobCancelled,
		resolving:        total == 0 && (j.Status == domain.JobQueued || j.Status == domain.JobRunning),
	}
}

func albumProgressSnapEqual(a, b albumProgressSnap) bool {
	if a.done != b.done || a.failed != b.failed || a.unavailable != b.unavailable ||
		a.rightsRestricted != b.rightsRestricted || a.total != b.total ||
		a.short != b.short || a.resolving != b.resolving {
		return false
	}
	if a.album.Percent != b.album.Percent || a.album.Ticks != b.album.Ticks ||
		a.album.Live != b.album.Live || a.album.Done != b.album.Done ||
		a.album.Total != b.album.Total || a.album.OnDisk != b.album.OnDisk ||
		a.album.Failed != b.album.Failed || len(a.album.Runs) != len(b.album.Runs) {
		return false
	}
	for i := range a.album.Runs {
		if a.album.Runs[i] != b.album.Runs[i] {
			return false
		}
	}
	return true
}

// albumProgressFn is a reactive job album bar with its finished count and
// overall percent, keeping widgets.ShowAlbumBar mounted across progress ticks
// so live and done fills ease smoothly instead of snapping.
func albumProgressFn(readJob func() *store.Job, key string, h float32, ink, track, working, text func() s.Color, size float32, page bool) {
	c := ui.Current()
	unavailCache := &albumUnavailableCache{}
	snap := ui.NewMemoFunc(func() albumProgressSnap {
		return computeAlbumProgressCached(readJob(), page, unavailCache)
	}, albumProgressSnapEqual)
	waitText := ui.NewMemo(func() string {
		j := readJob()
		if j == nil {
			return ""
		}
		return jobWaitSummary(j, c.Now())
	})
	resolvingMemo := ui.NewMemo(func() bool { return snap.Get().resolving })
	finishedText := ui.NewMemo(func() string {
		if j := readJob(); j.IsMusicVideo() {
			return videoStage(j)
		}
		st := snap.Get()
		if st.failed > 0 {
			return locales.DetailFinishedCountFailed(st.done, st.total, st.failed)
		}
		if st.rightsRestricted > 0 && st.rightsRestricted == st.unavailable {
			return locales.DetailFinishedCountRightsRestricted(st.done, st.total, st.rightsRestricted)
		}
		if st.unavailable > 0 {
			return locales.DetailFinishedCountNotOffered(st.done, st.total, st.unavailable)
		}
		return locales.DetailFinishedCount(st.done, st.total)
	})
	hasWait := ui.NewMemo(func() bool { return waitText.Get() != "" })
	showPct := ui.NewMemo(func() bool {
		st := snap.Get()
		return !st.short || page
	})
	pctVal := ui.NewMemo(func() int { return snap.Get().album.Percent })
	ui.Column().Style(s.Gap(5)).Children(func() {
		widgets.ShowAlbumBar(key, func() widgets.AlbumBar {
			st := snap.Get()
			workCol := working()
			if hasWait.Get() {
				workCol = adaptiveInk.Warn
			}
			return widgets.AlbumBar{
				Album:     st.album,
				Completed: adaptiveInk.OK,
				Skipped:   adaptiveInk.Skip,
				Failed:    adaptiveInk.Bad,
				Cancelled: adaptiveInk.Muted,
				Working:   workCol,
				Live:      ink().Alpha(0.38),
				Track:     track(),
				Resolving: st.resolving,
				Height:    h,
			}
		})
		// Strictly single-line caption row so slow/timeout notices never
		// change container height (0px layout shift).
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Show(resolvingMemo.Get, func() {
				metaTextFn(func() string {
					if j := readJob(); j.IsMusicVideo() {
						return videoStage(j)
					}
					return locales.DetailResolvingTracks()
				}, size).Style(s.TextColor(text), s.SingleLine(true))
			}, func() {
				metaTextFn(finishedText.Get, size).Style(
					s.TextColor(text),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.Shrink(1),
					s.MinWidth(0),
				)
				ui.Show(hasWait.Get, func() {
					metaTextFn(func() string {
						if w := waitText.Get(); w != "" {
							return "· " + w
						}
						return ""
					}, size).Style(s.TextColor(adaptiveInk.Warn), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
				})
				ui.Spacer()
				ui.Show(showPct.Get, func() {
					monoFn(func() string {
						return fmt.Sprintf("%d%%", pctVal.Get())
					}, size).Style(s.TextColor(text), s.NoShrink(true))
				})
			})
		})
	})
}

func itemWaitSeconds(n *domain.WaitNotice, now time.Time) int {
	if n == nil {
		return 0
	}
	if n.Since.IsZero() {
		return 1
	}
	sec := int(now.Sub(n.Since).Seconds())
	if sec < 1 {
		return 1
	}
	return sec
}

func itemWaitActive(it *domain.JobItem) *domain.WaitNotice {
	if it == nil || it.WaitNotice == nil || !itemRunning(it) {
		return nil
	}
	return it.WaitNotice
}

// jobWaitSummary aggregates active track WaitNotices into a single-line reason
// for the album progress caption and queue hero (empty when no track is slow).
func jobWaitSummary(j *store.Job, now time.Time) string {
	if j == nil || j.Status != domain.JobRunning {
		return ""
	}
	counts := map[domain.WaitCode]int{}
	earliest := map[domain.WaitCode]time.Time{}
	var bestCode domain.WaitCode
	bestCount := 0
	for i := range j.Items {
		n := itemWaitActive(&j.Items[i])
		if n == nil {
			continue
		}
		counts[n.Code]++
		if prev, ok := earliest[n.Code]; !ok || (!n.Since.IsZero() && n.Since.Before(prev)) {
			earliest[n.Code] = n.Since
		}
		if c := counts[n.Code]; c > bestCount || (c == bestCount && bestCode != "" && earliest[n.Code].Before(earliest[bestCode])) {
			bestCount = c
			bestCode = n.Code
		}
	}
	if bestCount == 0 {
		return ""
	}
	sec := itemWaitSeconds(&domain.WaitNotice{Code: bestCode, Since: earliest[bestCode]}, now)
	reason := locales.WaitReasonText(bestCode, sec)
	if bestCount > 1 {
		return locales.QueueHeroWaitSummary(bestCount, reason)
	}
	return reason
}

func waitNoticeTooltip(n *domain.WaitNotice, now time.Time) string {
	if n == nil {
		return ""
	}
	sec := itemWaitSeconds(n, now)
	line := locales.WaitReasonText(n.Code, sec)
	if detail := strings.TrimSpace(n.Detail); detail != "" {
		return line + "\n" + detail
	}
	return line
}

// outcomeCountsBar builds a counter-only AlbumBar preserving completed,
// skipped, failed and cancelled colors in outcome order. A job that failed
// before listing any tracks keeps an empty progress track (no misleading 100%
// full red bar when 0 tracks were processed).
func outcomeCountsBar(completed, skipped, failed, cancelled, total int, failedJob bool, al progress.Album) progress.Album {
	if total <= 0 {
		if failedJob {
			return progress.Album{Failed: 1}
		}
		return al
	}
	share := func(n int) float64 { return float64(n) / float64(total) }
	onDisk := completed + skipped
	lit := onDisk + failed + cancelled
	doneShare := min(1, share(lit))
	out := progress.Album{
		Total: total, Lit: lit, OnDisk: onDisk, Failed: failed,
		Done: doneShare, Live: doneShare, Percent: int(math.Round(min(1, share(onDisk)) * 100)),
	}
	if completed > 0 {
		out.Runs = append(out.Runs, progress.Run{Status: domain.ItemCompleted, Share: share(completed)})
	}
	if skipped > 0 {
		out.Runs = append(out.Runs, progress.Run{Status: domain.ItemSkipped, Share: share(skipped)})
	}
	if failed > 0 {
		out.Runs = append(out.Runs, progress.Run{Status: domain.ItemFailed, Share: share(failed)})
	}
	if cancelled > 0 {
		out.Runs = append(out.Runs, progress.Run{Status: domain.ItemCancelled, Share: share(cancelled)})
	}
	if total > 1 && total <= progress.TickMax {
		out.Ticks = total
	}
	return out
}

// firstWithSpec is the first of j's tracks whose stream is known
// (specKnown), the one the head's quality tag tells.
func firstWithSpec(j *store.Job) *domain.JobItem {
	for i := range j.Items {
		if specKnown(j.Items[i]) {
			return &j.Items[i]
		}
	}
	return nil
}

// specKnown reports whether a track's stream is known in full: its codec
// and, for ALAC, its depth and rate, which a run learns after the codec.
// Until then a quality tag keeps what it said, never a bare "ALAC".
func specKnown(it domain.JobItem) bool {
	return it.Codec != "" && (!strings.EqualFold(it.Codec, "alac") || it.BitDepth > 0 && it.SampleRate > 0)
}

// splitDisplayPath splits a backend file path into its parent directory and
// base file name using the separator of the machine that wrote it, because a
// remote backend's paths belong to its OS rather than this client's.
func splitDisplayPath(p string) (dir, base string) {
	if p == "" {
		return "", ""
	}
	if strings.Contains(p, "/") && !strings.Contains(p, `\`) {
		return path.Dir(p), path.Base(p)
	}
	if strings.Contains(p, `\`) {
		trimmed := p
		for len(trimmed) > 1 && strings.HasSuffix(trimmed, `\`) {
			if (len(trimmed) == 3 && trimmed[1] == ':') || trimmed == `\\` {
				break
			}
			trimmed = trimmed[:len(trimmed)-1]
		}
		idx := strings.LastIndexByte(trimmed, '\\')
		if idx < 0 {
			return ".", trimmed
		}
		base = trimmed[idx+1:]
		dir = trimmed[:idx]
		switch {
		case dir == "":
			dir = `\`
		case len(dir) == 2 && dir[1] == ':':
			dir += `\`
		case dir == `\`:
			dir = trimmed
		}
		return dir, base
	}
	return ".", p
}

// savedDir is the folder a job's tracks went to, from the first track's
// output path, with the separator of the machine that wrote it: a remote
// backend's paths are its own, not this computer's.
func savedDir(j *store.Job) string {
	for _, it := range j.Items {
		if p := it.OutputPath; p != "" {
			dir, _ := splitDisplayPath(p)
			if dir == "" || dir == "." {
				return ""
			}
			sep := `\`
			if strings.Contains(p, "/") && !strings.Contains(p, `\`) {
				sep = "/"
			}
			if strings.HasSuffix(dir, sep) {
				return dir
			}
			return dir + sep
		}
	}
	return ""
}

// The track list's columns and rows, in DIPs.
const (
	// trackStateWidth is the state column's width, which its longest label
	// ("Preparing", "Cancelled") fits.
	trackStateWidth = 104
	// trackInset is the room between a row's hairline and its highlight,
	// so two highlighted rows stand apart; the highlight's own padding
	// keeps the row as tall as an idle one.
	trackInset = 3
	trackPadY  = 11 - trackInset
)

// pageWidth is the width of the page beside the sidebar when pushed open.
// During desktop sidebar open/close animations it tracks the animated sidebar
// width synchronously so centered screens (like Settings) never jump by
// ±sidebarWidth before the sidebar finishes sliding.
func (a *App) pageWidth() float32 {
	c := a.uiCtx()
	w := c.Size().Get().Width
	if a.sig.ready {
		if a.sideWidthFn != nil {
			return max(0, w-a.sideWidthFn())
		}
		if a.sidebarPushOpen() {
			w -= sidebarWidth
		}
		return max(0, w)
	}
	if a.SidebarShown() && w >= tabletOverlayBreakpoint {
		w -= sidebarWidth
	}
	return max(0, w)
}

// stageWidth is the width of the stage bars on a page width wide: all of
// 300 on a wide page, less as the page narrows, so the titles keep room
// beside the lengths and the activity.
func stageWidth(page float32) float32 {
	return min(max((page-640)*0.5, 100), 300)
}

// trackList lists a download's own tracks using a virtualized ui.List, as
// the album's songs are listed until the album is read, or where it is not
// an album's.
func (a *App) trackList(accent func() s.Color, bar *ui.Animated) {
	listKey := "items:" + a.detailJobID()
	if a.pageKey != "" {
		listKey = "page:" + a.pageKey
	}
	st := a.albumListState(listKey)
	// Pass only stable item IDs to ui.List so per-tick Progress/Status mutations
	// on domain.JobItem never make ui.List drop and remount rows (which would
	// recreate StageBar's animated springs at the new value and lose easing).
	itemIDs := ui.NewMemoFunc(func() []string {
		_ = a.sig.revJobStatus.Get()
		j := a.Store.Detail()
		if j == nil {
			return nil
		}
		items := a.Store.JobItems(j.ID)
		ids := make([]string, len(items))
		for i := range items {
			ids[i] = items[i].ID
		}
		return ids
	}, slices.Equal)
	lookupItem := func(id string) domain.JobItem {
		if j := a.Store.Detail(); j != nil {
			if it, _, ok := a.Store.JobItem(j.ID, id); ok {
				return it
			}
		}
		return domain.JobItem{ID: id}
	}
	ui.Box().Key("album-area").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		rowEls := map[string]ui.Element{}
		keptIdx := -1
		listCtx := ui.Current()
		pendingID := ""
		var pendingSeq uint64
		var list *ui.ListElement[string, string]
		keepFn := func() []int {
			if keptIdx >= 0 && keptIdx < len(ui.Untrack(itemIDs.Get)) {
				return []int{keptIdx}
			}
			return nil
		}
		focusRow := func(targetIdx int) {
			cur := ui.Untrack(itemIDs.Get)
			if targetIdx < 0 || targetIdx >= len(cur) {
				return
			}
			keptIdx = targetIdx
			if list != nil {
				list.Keep(keepFn)
				list.ScrollTo(targetIdx, 0)
			}
			tid := cur[targetIdx]
			if el, ok := rowEls[tid]; ok && el.Valid() {
				pendingID = ""
				el.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
				return
			}
			pendingID = tid
			pendingSeq = a.inputSeq
		}
		list = ui.List(itemIDs, func(id string) string { return id }, func(id string, r ui.ListRow) {
			rowEl := r.Element()
			rowEl.Focusable()
			rowEls[id] = rowEl
			ui.OnCleanup(func() {
				if cur, ok := rowEls[id]; ok && cur == rowEl {
					delete(rowEls, id)
				}
			})
			if pendingID == id {
				wantSeq := pendingSeq
				pendingID = ""
				if a.Screen == ScreenAlbum && !a.focusMovedAway(listCtx, wantSeq, list.Element) {
					afterNextFrame(func() {
						if a.Screen == ScreenAlbum && rowEl.Valid() && !a.focusMovedAway(listCtx, wantSeq, list.Element) {
							rowEl.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
						}
					})
				}
			}
			rowEl.OnKey(func(k ui.KeyEvent) bool {
				if k.Mods != 0 {
					return false
				}
				switch k.Key {
				case ui.KeyDown:
					focusRow(r.Index() + 1)
					return true
				case ui.KeyUp:
					focusRow(r.Index() - 1)
					return true
				case ui.KeyHome:
					focusRow(0)
					return true
				case ui.KeyEnd:
					focusRow(len(ui.Untrack(itemIDs.Get)) - 1)
					return true
				case ui.KeyEnter:
					if !rowEl.Focused() {
						return false
					}
					if a.Player != nil {
						it := lookupItem(id)
						restricted := jobItemRightsRestricted(&it)
						if it.Kind == "music-video" {
							if a.Player.CanPlayVideo() && !restricted && ampapi.IsCatalogID(it.AdamID) {
								a.playJob(id)
							}
						} else if a.Player.Enabled() && !restricted && isPlayableSongID(it.AdamID) {
							if a.Player.matchesTrack(it.AdamID, id, true) {
								a.Player.toggle()
							} else {
								a.playJob(id)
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
			initial := ui.Untrack(func() domain.JobItem { return lookupItem(id) })
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, scrollGutter, 0, 0)).Children(func() {
				a.trackRow(initial, r, accent, bar)
			})
		}).EstimatedRowHeight(trackRowHeight)
		list.Keep(keepFn)
		listEl := list.Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).Key("album").TrackScroll(st)
		if a.PageMotion {
			list.Overscan(0)
			ui.AfterFrame(func() { list.Overscan(2) })
		}
		a.bindScrollbar(listEl)
		a.watchScroll("album", st)
		a.fadeEdgesPanel("album", listEl, st, detailGround, a.detailEdgeFadeOpacity)
	})
}

func (a *App) detailJobID() string {
	if j := a.Store.Detail(); j != nil {
		return j.ID
	}
	return ""
}

// itemRunning reports whether a track is in the pipeline now.
func itemRunning(it *domain.JobItem) bool {
	switch it.Status {
	case domain.ItemQueued, domain.ItemCompleted, domain.ItemSkipped, domain.ItemUnavailable, domain.ItemFailed, domain.ItemCancelled:
		return false
	}
	return true
}

// trackLit reports whether a track's row is highlighted: it is being
// worked on, not waiting for a slot.
func trackLit(it *domain.JobItem) bool {
	if !itemRunning(it) {
		return false
	}
	_, _, working := stateLabel(it)
	return working
}

// trackRow is one track: a hairline row whose content sits in a rounded
// highlight while the track is worked on. The highlight is inset from the
// hairline, so adjacent highlighted rows read as two, and the hairline
// beside one is hidden rather than removed, so a row keeps its height
// either way.
func (a *App) trackRow(initial domain.JobItem, r ui.ListRow, accent func() s.Color, bar *ui.Animated) {
	itemID := initial.ID
	findItem := func() (jobID string, it domain.JobItem, nextID string, nextLit bool) {
		j := a.Store.Detail()
		if j == nil {
			return "", initial, "", false
		}
		items := a.Store.JobItems(j.ID)
		idx := r.Index()
		if idx >= 0 && idx < len(items) && items[idx].ID == itemID {
			if idx+1 < len(items) {
				nextID = items[idx+1].ID
				nextLit = trackLit(&items[idx+1])
			}
			return j.ID, items[idx], nextID, nextLit
		}
		if found, idx, ok := a.Store.JobItem(j.ID, itemID); ok {
			if idx+1 < len(items) {
				nextID = items[idx+1].ID
				nextLit = trackLit(&items[idx+1])
			}
			return j.ID, found, nextID, nextLit
		}
		return j.ID, initial, "", false
	}
	subSelf := func() domain.JobItem {
		_ = a.sig.revJobStatus.Get()
		jobID, it, _, _ := findItem()
		if jobID != "" {
			_ = a.itemRev(jobID, itemID)
		}
		return it
	}
	borderHidden := ui.NewMemo(func() bool {
		_ = a.sig.revJobStatus.Get()
		jobID, it, nextID, nextLit := findItem()
		if jobID != "" {
			_ = a.itemRev(jobID, itemID)
			if nextID != "" {
				_ = a.itemRev(jobID, nextID)
			}
		}
		return trackLit(&it) || nextLit
	})
	type trackRowMeta struct {
		bgKind     uint8 // 0 none, 1 lit, 2 wait
		tooltip    string
		index      int
		title      string
		duration   string
		restricted bool
		subCol     uint8 // 0 muted, 1 warn, 2 bad
		state      trackStateDisp
	}
	metaMemo := ui.NewMemo(func() trackRowMeta {
		it := subSelf()
		var bg uint8
		if itemWaitActive(&it) != nil {
			bg = 2
		} else if trackLit(&it) {
			bg = 1
		}
		var tip string
		if it.Status == domain.ItemFailed || it.Status == domain.ItemUnavailable {
			tip = a.trackSubText(&it)
		}
		var subCol uint8
		if itemWaitActive(&it) != nil {
			subCol = 1
		} else if it.Status == domain.ItemFailed {
			subCol = 2
		}
		return trackRowMeta{
			bgKind:     bg,
			tooltip:    tip,
			index:      it.Index,
			title:      it.Title,
			duration:   a.songLength(it.DurationMS),
			restricted: jobItemRightsRestricted(&it),
			subCol:     subCol,
			state:      trackStateDisplay(&it),
		}
	})
	subTextMemo := ui.NewMemo(func() string {
		_ = a.sig.etaTick.Get()
		it := subSelf()
		return a.trackSubText(&it)
	})
	stateTipMemo := ui.NewMemo(func() string {
		_ = a.sig.etaTick.Get()
		it := subSelf()
		if n := itemWaitActive(&it); n != nil {
			return waitNoticeTooltip(n, a.uiCtx().Now())
		}
		if it.Status == domain.ItemCompleted {
			return trackWarningTooltip(it.ALACDamage, it.SampleRate, it.CodecFallback)
		}
		return ""
	})
	bgMemo := ui.NewMemo(func() uint8 { return metaMemo.Get().bgKind })
	tipMemo := ui.NewMemo(func() string { return metaMemo.Get().tooltip })
	idxMemo := ui.NewMemo(func() int { return metaMemo.Get().index })
	titleMemo := ui.NewMemo(func() string { return metaMemo.Get().title })
	durMemo := ui.NewMemo(func() string { return metaMemo.Get().duration })
	restrictedMemo := ui.NewMemo(func() bool { return metaMemo.Get().restricted })
	subColMemo := ui.NewMemo(func() uint8 { return metaMemo.Get().subCol })
	stateMemo := ui.NewMemo(func() trackStateDisp { return metaMemo.Get().state })
	stateIcMemo := ui.NewMemo(func() *ui.SVG { return stateMemo.Get().ic })
	stateTextMemo := ui.NewMemo(func() string { return stateMemo.Get().text })
	stateColMemo := ui.NewMemo(func() s.Color { return stateMemo.Get().col })

	ui.Column().Key(itemID).Style(
		s.Padding(trackInset, 0, trackInset, 0),
		s.BorderColor(func() s.Color {
			if borderHidden.Get() {
				return s.Transparent
			}
			return adaptiveInk.Line
		}),
		s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		row := ui.Row().Style(
			stTrackRow,
			s.Background(func() s.Color {
				switch bgMemo.Get() {
				case 2:
					return adaptiveInk.WarnSoft.Alpha(0.55)
				case 1:
					return adaptiveInk.AccentSoft.Alpha(0.45)
				default:
					return s.Transparent
				}
			}),
		).Tooltip(tipMemo.Get).Group()
		row.Children(func() {
			n := monoFn(func() string {
				return fmt.Sprint(idxMemo.Get())
			}, 12).Style(s.TextColor(adaptiveInk.Faint), s.Width(trackNumber), s.TextAlign(s.Center))
			if initial.Kind != "music-video" {
				a.playerNumber(n, initial.AdamID, -1, itemID, func() bool { return !restrictedMemo.Get() })
			} else if j := a.Store.Detail(); j != nil {
				a.embeddedVideoPlayable(initial.ArtworkURL, j.ArtworkURL, initial.AdamID, -1, itemID, func() bool { return !restrictedMemo.Get() })
			}
			trackNamesStyledFn(titleMemo.Get, false, func() s.Color {
				if restrictedMemo.Get() {
					return adaptiveInk.Muted
				}
				return adaptiveInk.Fg
			}, subTextMemo.Get, func() s.Color {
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
				it := subSelf()
				return &it
			}, accent, bar, a.listStill)
			trackDurationFn(durMemo.Get)
			state := ui.Row().Style(s.Width(trackStateWidth), s.Height(trackControl), s.Gap(6), s.Justify(s.End), s.Align(s.Center))
			state.Tooltip(stateTipMemo.Get)
			state.Children(func() {
				ui.Icon(stateIcMemo.Get).Style(s.FontSize(13), s.TextColor(stateColMemo.Get))
				ui.Text(stateTextMemo.Get).Style(s.FontSize(12), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(stateColMemo.Get), s.SingleLine(true))
			})
		})
	})
}

func alacStateLabel(dmg *domain.ALACDamage) string {
	if dmg.IsRemoteRepaired() {
		return locales.TrackStateALACRepaired()
	}
	if dmg.HasEscapeDamage() {
		return locales.TrackStateALACDamaged()
	}
	return locales.TrackStateALACPatched()
}

func formatALACDamageNote(dmg *domain.ALACDamage, sampleRate int) string {
	n := dmg.AffectedFrames()
	where := ""
	if ts := dmg.Timestamps(sampleRate, 4); len(ts) > 0 {
		where = strings.Join(ts, ", ")
		if extra := n - len(ts); extra > 0 {
			where += fmt.Sprintf(" +%d", extra)
		}
	} else if len(dmg.FrameIndices) > 0 {
		limit := min(len(dmg.FrameIndices), 4)
		parts := make([]string, limit)
		for i := 0; i < limit; i++ {
			parts[i] = fmt.Sprintf("#%d", dmg.FrameIndices[i])
		}
		where = strings.Join(parts, ", ")
		if extra := n - limit; extra > 0 {
			where += fmt.Sprintf(" +%d", extra)
		}
	}
	if dmg.IsRemoteRepaired() {
		if where != "" {
			return locales.TrackALACRepairedNote(strconv.Itoa(n), where)
		}
		return locales.TrackALACRepairedNotePlain(strconv.Itoa(n))
	}
	if dmg.HasEscapeDamage() {
		switch {
		case dmg.Concealed:
			if where != "" {
				return locales.TrackALACDamageConcealedNote(n, where)
			}
			return locales.TrackALACDamageConcealedNotePlain(n)
		case dmg.Untouched():
			if where != "" {
				return locales.TrackALACDamageUntouchedNote(n, where)
			}
			return locales.TrackALACDamageUntouchedNotePlain(n)
		default:
			if where != "" {
				return locales.TrackALACDamageNote(n, where)
			}
			return locales.TrackALACDamageNotePlain(n)
		}
	}
	if where != "" {
		return locales.TrackALACPatchedNote(n, where)
	}
	return locales.TrackALACPatchedNotePlain(n)
}

func formatCodecFallbackNote(fb *domain.CodecFallback) string {
	if !fb.HasFallback() {
		return ""
	}
	req := locales.CodecName(fb.RequestedCodec)
	act := locales.CodecName(fb.ActualCodec)
	reason := strings.TrimSpace(fb.Reason)
	if fb.IsLossyDowngrade() {
		if reason != "" {
			return locales.TrackCodecDowngradeNote(req, act, reason)
		}
		return locales.TrackCodecDowngradeNotePlain(req, act)
	}
	if reason != "" {
		return locales.TrackCodecFallbackNote(req, act, reason)
	}
	return locales.TrackCodecFallbackNotePlain(req, act)
}

func trackWarningTooltip(dmg *domain.ALACDamage, sampleRate int, fb *domain.CodecFallback) string {
	var parts []string
	if dmg.HasRecord() {
		parts = append(parts, formatALACDamageNote(dmg, sampleRate))
	}
	if fb.HasFallback() {
		parts = append(parts, formatCodecFallbackNote(fb))
	}
	return strings.Join(parts, "\n")
}

// stageCellFn is a track's stage bar in a column bar wide, which grows while
// a download runs and shrinks away after it; it is empty for a song the
// download has not listed.
func stageCellFn(itemFn func() *domain.JobItem, accent func() s.Color, bar *ui.Animated, still func() bool) {
	ui.Show(func() bool { return bar.Get() >= 0.5 }, func() {
		ui.Box().Style(s.Width(func() s.Length { return s.Px(bar.Get()) }), s.Overflow(s.Clip)).Children(func() {
			ui.Show(func() bool { return itemFn() != nil }, func() {
				widgets.ShowStageBar("bar", func() widgets.StageBar {
					it := itemFn()
					if it == nil {
						return widgets.StageBar{}
					}
					col := accent()
					if itemWaitActive(it) != nil {
						col = adaptiveInk.Warn
					}
					return widgets.StageBar{
						Stages:        progress.ItemStages(*it),
						Color:         col,
						Track:         adaptiveInk.Track,
						Running:       itemRunning(it),
						Still:         still(),
						Indeterminate: progress.Indeterminate(*it),
						Failed:        it.Status == domain.ItemFailed,
						Bad:           adaptiveInk.Bad,
						Finished:      true,
						Done:          adaptiveInk.Fg.Alpha(0.85),
					}
				})
			})
		})
	})
}

func trackSub(it *domain.JobItem) string {
	q := format.Quality(it.Codec, it.BitDepth, it.SampleRate, it.Bitrate)
	// A queued track's wait is said by its state column (stateLabel).
	switch {
	case it.Attempt > 1 && it.MaxAttempts > 0 && it.Status != domain.ItemCompleted:
		if q == "" {
			return locales.TrackSubRetry(it.Attempt, it.MaxAttempts)
		}
		return locales.TrackSubCodecRetry(q, it.Attempt, it.MaxAttempts)
	case it.FileSize > 0:
		return q + " · " + format.Bytes(it.FileSize)
	case it.Status == domain.ItemUnavailable:
		if store.IsRightsUnavailable(it.StatusMessage) || store.IsRightsUnavailable(it.Error) {
			return locales.TrackSubRightsRestricted()
		}
		if it.StatusMessage != "" {
			return store.FriendlyDownloadError(it.StatusMessage)
		}
	case it.Status == domain.ItemFailed && (it.Error != "" || it.StatusMessage != ""):
		if msg := store.FriendlyDownloadError(it.Error); msg != "" && msg != it.Error {
			return msg
		}
		if it.StatusMessage != "" {
			return store.FriendlyDownloadError(it.StatusMessage)
		}
		return it.Error
	case it.Status == domain.ItemResolving:
		return locales.TrackSubFetchingMeta()
	}
	return q
}

// stateLabel is what the state column says of a track, its icon and
// whether it is in the accent (working) or muted (waiting): short words of
// one column width.
func stateLabel(it *domain.JobItem) (ic *ui.SVG, text string, working bool) {
	pct := func(f float64, word string) string {
		if f > 0 {
			return fmt.Sprintf("%d%%", int(f*100))
		}
		return word
	}
	switch it.Status {
	case domain.ItemQueued, domain.ItemWaitingDownload:
		return icClock, locales.TrackStateWaiting(), false
	case domain.ItemResolving:
		return icSearch, locales.TrackStatePreparing(), true
	case domain.ItemDownloading:
		return icDown, pct(it.Progress.Download, locales.TrackStateDownload()), true
	case domain.ItemWaitingDecrypt:
		return icLock, locales.TrackStateWaiting(), false
	case domain.ItemDecrypting:
		return icLock, pct(it.Progress.Decrypt, locales.TrackStateDecrypt()), true
	case domain.ItemRemuxing:
		return icNote, locales.TrackStateRemux(), true
	case domain.ItemTagging:
		return icNote, locales.TrackStateTagging(), true
	case domain.ItemSaving:
		if strings.EqualFold(strings.TrimSpace(it.StatusMessage), "repairing ALAC") {
			return icBolt, locales.TrackStateRepairingALAC(), true
		}
		return icNote, locales.TrackStateSaving(), true
	}
	return icNote, locales.TrackStateWorking(), true
}

type trackStateDisp struct {
	ic   *ui.SVG
	text string
	col  s.Color
}

func trackStateDisplay(it *domain.JobItem) trackStateDisp {
	switch it.Status {
	case domain.ItemCompleted:
		if it.ALACDamage.HasDamage() {
			return trackStateDisp{ic: icWarn, text: alacStateLabel(it.ALACDamage), col: adaptiveInk.Warn}
		} else if it.ALACDamage.IsRemoteRepaired() {
			return trackStateDisp{ic: icCheck, text: locales.TrackStateALACRepaired(), col: adaptiveInk.OK}
		} else if it.CodecFallback.HasFallback() {
			if it.CodecFallback.IsLossyDowngrade() {
				return trackStateDisp{ic: icWarn, text: locales.TrackStateDowngraded(), col: adaptiveInk.Warn}
			}
			return trackStateDisp{ic: icCheck, text: locales.TrackStateFallback(), col: adaptiveInk.Muted}
		}
		return trackStateDisp{ic: icCheck, text: locales.TrackStateSaved(), col: adaptiveInk.OK}
	case domain.ItemSkipped:
		return trackStateDisp{ic: icCheck, text: locales.TrackStateOnDisk(), col: adaptiveInk.Skip}
	case domain.ItemUnavailable:
		if store.IsRightsUnavailable(it.StatusMessage) || store.IsRightsUnavailable(it.Error) {
			return trackStateDisp{ic: icLock, text: locales.TrackStateRightsRestricted(), col: adaptiveInk.Skip}
		}
		return trackStateDisp{ic: icMinus, text: locales.TrackStateNotOffered(), col: adaptiveInk.Skip}
	case domain.ItemFailed:
		return trackStateDisp{ic: icCross, text: locales.TrackStateFailed(), col: adaptiveInk.Bad}
	case domain.ItemCancelled:
		return trackStateDisp{ic: icCross, text: locales.TrackStateCancelled(), col: adaptiveInk.Muted}
	default:
		if n := itemWaitActive(it); n != nil {
			return trackStateDisp{ic: icWarn, text: locales.WaitStateLabel(n.Code), col: adaptiveInk.Warn}
		}
		ic, text, working := stateLabel(it)
		col := adaptiveInk.Muted
		if working {
			col = adaptiveInk.Accent
		}
		return trackStateDisp{ic: ic, text: text, col: col}
	}
}

func (a *App) activityListState(key string) *ui.ScrollState {
	if a.activityListKey != key || a.activityList == nil {
		a.activityListKey = key
		a.activityList = ui.NewScrollState()
		if a.scrolls == nil {
			a.scrolls, a.scrollSeen = map[string]*ui.ScrollState{}, map[string]float32{}
		}
		a.scrolls["activity"] = a.activityList
		a.scrollSeen["activity"] = 0
	}
	return a.activityList
}

type activityEntry struct {
	key int64
	ev  store.Activity
}

func (a *App) activity(jobID string, width func() float32) {
	c := ui.Current()
	st := a.activityListState(jobID)
	curJob := func() *store.Job {
		if j := a.Store.Detail(); j != nil && j.ID == jobID {
			return j
		}
		return a.Store.Job(jobID)
	}
	items := ui.NewMemoFunc(func() []activityEntry {
		_ = c.Locale()
		_ = a.sig.revActivity.Get()
		_ = a.jobRev(jobID)
		j := curJob()
		if j == nil {
			return nil
		}
		n := len(j.Activity)
		out := make([]activityEntry, n)
		for i, ev := range j.Activity {
			ek := ev.ID()
			if ek == 0 {
				ek = -int64(n - i)
			}
			ev.Text = ev.Format(j)
			out[i] = activityEntry{key: ek, ev: ev}
		}
		return out
	}, func(a, b []activityEntry) bool {
		return slices.EqualFunc(a, b, func(x, y activityEntry) bool {
			return x.key == y.key && x.ev.Kind == y.ev.Kind && x.ev.Text == y.ev.Text && x.ev.At.Equal(y.ev.At)
		})
	})

	ui.Column().Style(
		s.Width(func() s.Length { return s.Px(width()) }),
		s.Padding(16, 20), s.Gap(4), s.BorderColor(adaptiveInk.Line), s.BorderWidth(0, 0, 0, 1),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Margin(0, 0, 6, 0)).Children(func() {
			label(locales.DetailActivity()).Style(s.Grow(1))
			ui.DynamicOn(func() string {
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.revAlbum.Get()
				p := &a.Store.Search.Album
				if !a.openedByJob || p.ID == "" {
					return ""
				}
				if p.Kind() == domain.ResourcePlaylist {
					return locales.ActionOpenPlaylist()
				}
				return locales.ActionOpenAlbum()
			}, func(openLbl string) {
				if openLbl == "" {
					return
				}
				b := ui.ButtonBase().Key("open-collection").Label(openLbl).Tooltip(openLbl).Style(
					s.Height(22), s.Gap(3), s.Align(s.Center),
					s.Cursor(s.CursorPointer), s.NoShrink(true),
					s.Hover(s.Opacity(0.72)), s.Pressed(s.Scale(0.96)),
				).OnClick(func() {
					a.OpenAlbumCatalog(a.albumPageHit(&a.Store.Search.Album))
				})
				b.Children(func() {
					ui.Text(openLbl).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(adaptiveInk.Muted), s.SingleLine(true))
					ui.Icon(icForward).Style(s.FontSize(11), s.TextColor(adaptiveInk.Muted))
				})
			})
		})
		ui.Box().Key("activity-area").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			list := ui.List(items, func(e activityEntry) int64 { return e.key }, func(e activityEntry, _ ui.ListRow) {
				ev := e.ev
				ui.Row().Key(e.key).Style(s.Width(s.Fill), s.Padding(6, scrollGutter, 6, 0), s.Gap(10), s.Align(s.Start)).Children(func() {
					mono(format.Seconds(ev.At), 11).Style(s.TextColor(adaptiveInk.Faint), s.Width(62), s.NoShrink(true))
					col := adaptiveInk.Fg
					switch ev.Kind {
					case store.ActivityWarn:
						col = adaptiveInk.Warn
					case store.ActivityFailed:
						col = adaptiveInk.Bad
					}
					// Long lines, as a retry's error with its URL, wrap
					// inside the column.
					ui.Text(ev.Text).Style(s.FontSize(12), s.LineHeight(1.35), s.TextColor(col), s.Grow(1), s.Shrink(1), s.MinWidth(0))
				})
			}).RowStyle(s.Width(s.Fill)).EstimatedRowHeight(36)
			listEl := list.Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).Key("activity").TrackScroll(st)
			if a.PageMotion {
				list.Overscan(0)
				ui.AfterFrame(func() { list.Overscan(2) })
			}
			a.bindScrollbar(listEl)
			a.watchScroll("activity", st)
			a.fadeEdgesPanel("activity", listEl, st, detailGround, a.detailEdgeFadeOpacity)
		})
		ui.Show(func() bool {
			_ = a.jobRev(jobID)
			j := curJob()
			return a.BrowserFiles == nil && j != nil && !j.IsMusicVideo() && savedDir(j) != ""
		}, func() {
			ui.Column().Style(s.Gap(4), s.Padding(10, 0, 0, 0), s.BorderColor(adaptiveInk.Line), s.BorderWidth(1, 0, 0, 0)).Children(func() {
				label(locales.DetailSavedTo())
				ui.Text(func() string {
					_ = a.jobRev(jobID)
					j := curJob()
					if j == nil {
						return ""
					}
					return savedDir(j)
				}).Style(s.Font(MonoFont), s.FontSize(11), s.TextColor(adaptiveInk.Muted))
			})
		})
	})
}

// mobileStageBar renders a slim 3 DIP inline progress bar underneath a track
// title on narrow phone screens.
func mobileStageBar(itemFn func() *domain.JobItem, accent func() s.Color) {
	widgets.ShowStageBar("bar-mobile", func() widgets.StageBar {
		it := itemFn()
		if it == nil {
			return widgets.StageBar{}
		}
		col := accent()
		if itemWaitActive(it) != nil {
			col = adaptiveInk.Warn
		}
		return widgets.StageBar{
			Stages:        progress.ItemStages(*it),
			Color:         col,
			Track:         adaptiveInk.Track,
			Running:       itemRunning(it),
			Indeterminate: progress.Indeterminate(*it),
			Failed:        it.Status == domain.ItemFailed,
			Bad:           adaptiveInk.Bad,
			Finished:      true,
			Done:          adaptiveInk.Fg.Alpha(0.85),
			Height:        3,
		}
	})
}

// trackRowMobile renders one job item row for phone Album Detail inside the
// unified vertical ScrollView.
func (a *App) trackRowMobile(jobID string, initial domain.JobItem, accent func() s.Color) {
	itemID := initial.ID
	if jobID == "" {
		jobID = initial.JobID
	}
	if jobID == "" {
		jobID = a.detailJobID()
	}
	subSelf := func() domain.JobItem {
		if jobID != "" {
			_ = a.itemRev(jobID, itemID)
			if it, _, ok := a.Store.JobItem(jobID, itemID); ok {
				return it
			}
		}
		return initial
	}
	type trackRowMobileMeta struct {
		bgKind     uint8 // 0 none, 1 lit, 2 wait
		index      int
		title      string
		duration   string
		restricted bool
		running    bool
		subCol     uint8 // 0 muted, 1 warn, 2 bad
		state      trackStateDisp
	}
	metaMemo := ui.NewMemo(func() trackRowMobileMeta {
		it := subSelf()
		var bg uint8
		if itemWaitActive(&it) != nil {
			bg = 2
		} else if trackLit(&it) {
			bg = 1
		}
		var subCol uint8
		if itemWaitActive(&it) != nil {
			subCol = 1
		} else if it.Status == domain.ItemFailed {
			subCol = 2
		}
		return trackRowMobileMeta{
			bgKind:     bg,
			index:      it.Index,
			title:      it.Title,
			duration:   a.songLength(it.DurationMS),
			restricted: jobItemRightsRestricted(&it),
			running:    itemRunning(&it),
			subCol:     subCol,
			state:      trackStateDisplay(&it),
		}
	})
	subTextMemo := ui.NewMemo(func() string {
		_ = a.sig.etaTick.Get()
		it := subSelf()
		return a.trackSubText(&it)
	})
	bgMemo := ui.NewMemo(func() uint8 { return metaMemo.Get().bgKind })
	idxMemo := ui.NewMemo(func() int { return metaMemo.Get().index })
	titleMemo := ui.NewMemo(func() string { return metaMemo.Get().title })
	durMemo := ui.NewMemo(func() string { return metaMemo.Get().duration })
	restrictedMemo := ui.NewMemo(func() bool { return metaMemo.Get().restricted })
	runningMemo := ui.NewMemo(func() bool { return metaMemo.Get().running })
	subColMemo := ui.NewMemo(func() uint8 { return metaMemo.Get().subCol })
	stateMemo := ui.NewMemo(func() trackStateDisp { return metaMemo.Get().state })
	stateIcMemo := ui.NewMemo(func() *ui.SVG { return stateMemo.Get().ic })
	stateTextMemo := ui.NewMemo(func() string { return stateMemo.Get().text })
	stateColMemo := ui.NewMemo(func() s.Color { return stateMemo.Get().col })

	canPlay := func() bool {
		return a.Player != nil && a.Player.Enabled() && isPlayableSongID(initial.AdamID) && !restrictedMemo.Get()
	}
	isCurrent := func() bool {
		if a.Player == nil {
			return false
		}
		cur := a.Player.Current()
		return cur.ID == initial.AdamID && cur.Entry == itemID
	}
	ui.Column().Key(itemID).Style(
		s.Width(s.Fill),
		s.Padding(trackInset, 0, trackInset, 0),
		s.BorderColor(adaptiveInk.Line),
		s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Gap(6),
			s.Padding(2, 0),
			s.Align(s.Center),
			s.Radius(radiusControl),
			s.Background(func() s.Color {
				switch bgMemo.Get() {
				case 2:
					return adaptiveInk.WarnSoft.Alpha(0.55)
				case 1:
					return adaptiveInk.AccentSoft.Alpha(0.45)
				default:
					return s.Transparent
				}
			}),
		).Children(func() {
			rowBtn := ui.ButtonBase().Key("play-item-"+itemID).Label(titleMemo.Get).Style(
				s.Grow(1), s.Shrink(1), s.MinWidth(0),
				s.MinHeight(46), s.Padding(trackPadY-2, 4),
				s.Gap(10), s.Align(s.Center), s.Justify(s.Start),
				s.Radius(radiusControl),
				s.Cursor(func() s.CursorShape {
					if canPlay() {
						return s.CursorPointer
					}
					return s.CursorDefault
				}),
				s.When(canPlay, s.Pressed(s.Background(adaptiveInk.TrackPressed))),
			)
			rowBtn.OnClick(func() {
				if !canPlay() {
					return
				}
				if isCurrent() {
					a.Player.toggle()
				} else {
					a.playJob(itemID)
				}
			})
			rowBtn.Children(func() {
				monoFn(func() string {
					return fmt.Sprint(idxMemo.Get())
				}, 12).Style(
					s.TextColor(func() s.Color {
						if isCurrent() {
							return adaptiveInk.Accent
						}
						return adaptiveInk.Faint
					}),
					s.FontWeight(func() s.Weight {
						if isCurrent() {
							return 700
						}
						return 500
					}),
					s.Width(trackNumberMobile), s.NoShrink(true), s.TextAlign(s.Center),
				)
				ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.MinHeight(trackNamesHeight), s.Gap(3), s.Justify(s.Center)).Children(func() {
					ui.Text(titleMemo.Get).Style(
						s.FontSize(13.5), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"),
						s.TextColor(func() s.Color {
							if isCurrent() {
								return adaptiveInk.Accent
							}
							if restrictedMemo.Get() {
								return adaptiveInk.Muted
							}
							return adaptiveInk.Fg
						}),
					)
					ui.Show(func() bool { return subTextMemo.Get() != "" }, func() {
						metaTextFn(subTextMemo.Get, 11).Style(
							s.TextColor(func() s.Color {
								switch subColMemo.Get() {
								case 1:
									return adaptiveInk.Warn
								case 2:
									return adaptiveInk.Bad
								default:
									return adaptiveInk.Muted
								}
							}),
							s.SingleLine(true), s.Ellipsis("…"),
						)
					})
					ui.Show(runningMemo.Get, func() {
						mobileStageBar(func() *domain.JobItem {
							it := subSelf()
							return &it
						}, accent)
					})
				})
				ui.Show(func() bool { return durMemo.Get() != "" }, func() {
					monoFn(durMemo.Get, 11.5).Style(s.TextColor(adaptiveInk.Muted), s.NoShrink(true))
				})
			})
			ui.Box().Style(s.Width(24), s.Height(38), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).
				Tooltip(stateTextMemo.Get).
				Children(func() {
					ui.Icon(stateIcMemo.Get).Style(
						s.FontSize(14),
						s.TextColor(stateColMemo.Get),
					)
				})
		})
	})
}

// activityMobile renders full-width job activity entries inline inside the
// unified phone vertical ScrollView ("album-mobile").
func (a *App) activityMobile(jobID string) {
	curJob := func() *store.Job {
		if j := a.Store.Detail(); j != nil && j.ID == jobID {
			return j
		}
		return a.Store.Job(jobID)
	}
	items := ui.NewMemoFunc(func() []activityEntry {
		_ = a.sig.revActivity.Get()
		_ = a.jobRev(jobID)
		j := curJob()
		if j == nil {
			return nil
		}
		n := len(j.Activity)
		out := make([]activityEntry, n)
		for i, ev := range j.Activity {
			ek := ev.ID()
			if ek == 0 {
				ek = -int64(n - i)
			}
			out[i] = activityEntry{key: ek, ev: ev}
		}
		return out
	}, func(a, b []activityEntry) bool {
		return slices.EqualFunc(a, b, func(x, y activityEntry) bool {
			return x.key == y.key && x.ev.Kind == y.ev.Kind && x.ev.Text == y.ev.Text && x.ev.At.Equal(y.ev.At)
		})
	})

	ui.Column().Key("activity-mobile").Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.For(items.Get, func(e activityEntry) int64 { return e.key }, func(e activityEntry) {
			ev := e.ev
			ui.Row().Key(e.key).Style(
				s.Width(s.Fill), s.Padding(8, 0), s.Gap(10), s.Align(s.Start),
				s.BorderColor(adaptiveInk.Line), s.BorderWidth(0, 0, 1, 0),
			).Children(func() {
				mono(format.Seconds(ev.At), 11).Style(s.TextColor(adaptiveInk.Faint), s.Width(58), s.NoShrink(true))
				col := adaptiveInk.Fg
				switch ev.Kind {
				case store.ActivityWarn:
					col = adaptiveInk.Warn
				case store.ActivityFailed:
					col = adaptiveInk.Bad
				}
				ui.Text(ev.Text).Style(s.FontSize(12.5), s.LineHeight(1.38), s.TextColor(col), s.Grow(1), s.Shrink(1), s.MinWidth(0))
			})
		})
		ui.Show(func() bool {
			_ = a.jobRev(jobID)
			j := curJob()
			return a.BrowserFiles == nil && j != nil && savedDir(j) != ""
		}, func() {
			ui.Column().Style(s.Gap(4), s.Padding(12, 0, 0, 0)).Children(func() {
				label(locales.DetailSavedTo())
				ui.Text(func() string {
					_ = a.jobRev(jobID)
					j := curJob()
					if j == nil {
						return ""
					}
					return savedDir(j)
				}).Style(s.Font(MonoFont), s.FontSize(11), s.TextColor(adaptiveInk.Muted))
			})
		})
	})
}

// revealLabel names the file manager as the platform does.
func revealLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return locales.ActionRevealFinder()
	case "windows":
		return locales.ActionShowExplorer()
	}
	return locales.ActionShowFolder()
}

// detailInk is how much of the ink the album screen's lower half mixes into
// the ground, and detailGround the color that makes.
const detailInk = 0.72

func detailGround() s.Color { return adaptiveInk.DetailGround }
