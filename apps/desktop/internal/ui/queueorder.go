package ui

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/orderlist"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/domain"
)

// queueRow is a job row's height in the queue. Up next places its rows by
// it, as the codec list does (orderfield.go), so a dragged job's place
// follows from the pointer's height.
const (
	queueRow      = 65
	queueRowPhone = 76

	// The cover reaches the toolbar after one tile gap of scrolling.
	queueListTopInset = tileGap - uikit.QueueRowPadY
)

func (a *App) queueRowHeight() float32 {
	if a.isPhone() {
		return queueRowPhone
	}
	return queueRow
}

func (a *App) queueRowHeightNow() float32 {
	if a.isPhoneNow() {
		return queueRowPhone
	}
	return queueRow
}

// queueRowMotion is a bounded, zero-overshoot glide for queue rows: keeping
// brisk tail velocity avoids the multi-frame quiet tail and 1px snap of
// underdamped springs while keeping all sliding rows in pixel-exact lockstep.
var queueRowMotion = ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.CubicBezier(0.25, 0.1, 0.55, 0.92)}

// queueHint tells assistive technology how the keyboard moves a queued job.
func queueHint() string {
	if uikit.MacKeys() {
		return locales.QueueOrderHintMac()
	}
	return locales.QueueOrderHintOther()
}

// jobDrag is the queued job a row of Up next drags.
type jobDrag string

// queueDrag is a queued job dragged through Up next: which, the queued
// jobs' order as it goes, and where the pointer took its row. headerH caches
// the Up next section header height so slot-0 origin stays accurate even when
// the header scrolls out of the virtualized list viewport. landed is the job
// let go last, whose row slides from where its copy was (land) to its place.
type queueDrag struct {
	item           string
	order          []string
	press          string
	grabX, grabY   float32
	needGrab       bool
	dragW          float32
	dragPrevSlot   int
	landSlideDelta float32
	mygoDragID     string
	mygoDragGen    uint64
	headerH        float32
	dragAt         *ui.Signal[ui.Point]
	dragRow        ui.Element
	rows           ui.Element
	compact        func() bool
	running        int
	landed         string
	land           style.Transform
	landAt         time.Time
	landGen        uint64
	lastAt         ui.Point
	dropped        bool
	cancelLand     func()
}

func (d *queueDrag) ensureSignals() {
	if d.dragAt == nil {
		d.dragAt = ui.NewSignal(ui.Point{})
	}
}

func (d *queueDrag) setDragAt(at ui.Point) {
	if d.needGrab && d.dragRow.Valid() {
		rb := d.dragRow.Bounds()
		if rb.W > 0 {
			d.grabX = orderlist.ClampDragGrab(at.X-rb.X, rb.W)
			d.grabY = orderlist.ClampDragGrab(at.Y-rb.Y, rb.H)
		}
		d.needGrab = false
	}
	d.lastAt = at
	if d.dragAt != nil {
		d.dragAt.Set(at)
	}
}

func (a *App) scheduleQueueLandClear(c *ui.Context) {
	d := &a.qd
	if d.cancelLand != nil {
		d.cancelLand()
	}
	gen := d.landGen
	d.cancelLand = c.After(orderLanding, func() {
		if d.landGen == gen {
			d.landed = ""
			a.Sync()
		}
	})
}

// activeQueueDragID returns the currently dragged or landing queued job ID, or
// "" when no queued drag is active (including after a dragged job is promoted
// to running mid-drag).
func (a *App) activeQueueDragID() string {
	if id := a.qd.item; id != "" {
		if j := a.Store.Job(id); j != nil && j.Status == domain.JobQueued {
			return id
		}
	}
	if id := a.qd.landed; id != "" {
		if j := a.Store.Job(id); j != nil && j.Status == domain.JobQueued {
			return id
		}
	}
	return ""
}

// laidUpNextSlot returns the 0-based slot index below the "up-next" header for
// id in the most recently laid-out queueList items snapshot.
func (a *App) laidUpNextSlot(id string) (int, bool) {
	want := "up:" + id
	for i, it := range a.qf.laidItems {
		if it.part == partUpNextJob && it.key == want && i > 0 {
			return i - 1, true
		}
	}
	return -1, false
}

// upNextOrigin returns the window-space top-left origin of Up next slot 0
// (immediately below the "up-next" section header), preferring the mounted
// header's LayoutBounds, then a mounted Up next row anchored against the most
// recently laid-out item order (so same-frame drag previews before layout never
// mix new order indices with previous-frame LayoutBounds), and falling back to
// the padded list origin plus the header height.
func (a *App) upNextOrigin() (x, y float32, ok bool) {
	if !a.qf.listArea.Valid() {
		return 0, 0, false
	}
	ab := a.qf.listArea.Bounds()
	if hdr, exists := a.qf.rowEls["up-next"]; exists && hdr.Valid() {
		hb := hdr.LayoutBounds()
		if hb.H > 0 {
			a.qd.headerH = hb.H
			return ab.X, hb.Y + hb.H, true
		}
	}
	rowH := a.queueRowHeightNow()
	d := &a.qd
	for i, it := range a.qf.laidItems {
		if it.part != partUpNextJob || i <= 0 {
			continue
		}
		if el, exists := a.qf.rowEls[it.key]; exists && el.Valid() {
			if lb := el.LayoutBounds(); lb.H > 0 {
				return ab.X, lb.Y - float32(i-1)*rowH, true
			}
		}
	}
	hdrH := d.headerH
	if hdrH <= 0 {
		hdrH = 35
	}
	var scrollY float32
	if a.qf.listScroll != nil {
		scrollY = a.qf.listScroll.Y()
	}
	return ab.X, ab.Y + queueListTopInset - scrollY + hdrH, true
}

func (a *App) cancelQueueDragAt(c *ui.Context, id string, at ui.Point) {
	d := &a.qd
	if id == "" || (d.item != id && d.landed != id) {
		return
	}
	if j := a.Store.Job(id); j == nil || j.Status != domain.JobQueued {
		d.item = ""
		d.landed = ""
		d.press = ""
		d.needGrab = false
		return
	}
	ox, oy, ok := a.upNextOrigin()
	if !ok {
		return
	}
	d.setDragAt(at)
	prevSlot, hasPrev := a.laidUpNextSlot(id)
	if !hasPrev {
		prevSlot = d.dragPrevSlot
		if d.item == id {
			prevSlot = d.running + max(0, slices.Index(d.order, id))
		}
	}
	q := a.Store.Queued()
	atIdx := slices.IndexFunc(q, func(j *store.Job) bool { return j.ID == id })
	targetSlot := prevSlot
	if atIdx >= 0 {
		targetSlot = d.running + atIdx
	}
	rowH := a.queueRowHeightNow()
	d.land = style.Transform{
		X: (at.X - ox) - d.grabX,
		Y: (at.Y - oy) - d.grabY - float32(targetSlot)*rowH,
	}
	// ui.List.MoveAnimation slides the row from prevSlot to targetSlot by
	// (prevSlot-targetSlot)*rowH; compensate in animY so the combined offset
	// starts at d.land without double-counting the vertical slot shift.
	d.landSlideDelta = float32(targetSlot-prevSlot) * rowH
	d.landGen++
	d.landed, d.landAt = id, c.Now()
	d.item = ""
	d.press = ""
	d.needGrab = false
	a.scheduleQueueLandClear(c)
	a.Sync()
}

// placeJob puts item among the queued jobs, below running rows that do not
// move, in the place whose row holds y, the middle of the dragged copy.
func placeJob(order []string, item string, y float32, running int) []string {
	return placeJobWith(order, item, y, running, queueRow)
}

func placeJobWith(order []string, item string, y float32, running int, rowH float32) []string {
	rest := slices.DeleteFunc(slices.Clone(order), func(id string) bool { return id == item })
	at := int(math.Floor(float64((y - float32(running)*rowH) / rowH)))
	return slices.Insert(rest, max(0, min(at, len(rest))), item)
}

func (a *App) upNextJobs() (running []*store.Job, order []string, byID map[string]*store.Job) {
	s := a.Store
	running = s.RunningJobs()
	queued := s.Queued()
	order = make([]string, len(queued))
	byID = make(map[string]*store.Job, len(queued))
	for i, j := range queued {
		order[i], byID[j.ID] = j.ID, j
	}
	d := &a.qd
	d.running = len(running)
	if d.item != "" {
		// The queue as it changes underneath: a job that started leaves,
		// one that was added comes last.
		live := slices.DeleteFunc(slices.Clone(d.order), func(id string) bool { return byID[id] == nil })
		for _, id := range order {
			if !slices.Contains(live, id) {
				live = append(live, id)
			}
		}
		if slices.Contains(live, d.item) {
			d.order, order = live, live
		}
	}
	return running, order, byID
}

// bindQueueDrag wires drag-cleanup lifecycle for the virtualized Up next rows
// inside queueList so external job removals clear any active drag cleanly.
func (a *App) bindQueueDrag(compact func() bool) {
	d := &a.qd
	d.ensureSignals()
	d.compact = compact
	ui.OnCleanup(func() {
		if d.cancelLand != nil {
			d.cancelLand()
			d.cancelLand = nil
		}
	})
	ui.Effect(func() {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revQueueDrag.Get()
		if d.item != "" {
			_, _, byID := a.upNextJobs()
			if byID[d.item] == nil {
				d.item = ""
			}
		}
	})
}

// upNextHeader is the section heading row ("Active", "Downloading", or
// "Up next") rendered as virtualized row key "up-next" in queueList.
func (a *App) upNextHeader() {
	ui.Row().Key("up-next-header").Style(style.Padding(14, 18, 6, 18), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.DynamicOn(func() [2]int {
			_ = a.sig.revJobStatus.Get()
			_ = a.sig.revQueueDrag.Get()
			running, order, _ := a.upNextJobs()
			return [2]int{len(running), len(order)}
		}, func(counts [2]int) {
			nRun, nOrd := counts[0], counts[1]
			switch {
			case nRun > 0 && nOrd > 0:
				ui.Text(locales.QueueOrderActive()).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(adaptiveInk.Muted))
				uikit.MetaText(locales.QueueOrderRunningQueued(nRun, nOrd), 11).Style(style.TextColor(adaptiveInk.Faint))
			case nRun > 0:
				ui.Text(locales.QueueOrderDownloading()).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(adaptiveInk.Muted))
				if nRun > 1 {
					uikit.Mono(fmt.Sprint(nRun), 11).Style(style.TextColor(adaptiveInk.Faint))
				}
			default:
				ui.Text(locales.QueueOrderUpNext()).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(adaptiveInk.Muted))
				if nOrd > 0 {
					uikit.Mono(fmt.Sprint(nOrd), 11).Style(style.TextColor(adaptiveInk.Faint))
				}
			}
		})
	})
}

// upNextJobRow mounts one virtualized running or queued job row inside
// queueList's ui.List, delegating vertical slot glides to ui.List.MoveAnimation
// and running a local LivePose spring only for the single row landing from a
// drag reorder or cancel.
func (a *App) upNextJobRow(id string, compact func() bool, listRow ui.Element) {
	draggedMemo := ui.NewMemo(func() bool {
		_ = a.sig.revQueueDrag.Get()
		_ = a.sig.revJobStatus.Get()
		if a.qd.item != id {
			return false
		}
		j := a.Store.Job(id)
		return j != nil && j.Status == domain.JobQueued
	})
	var detachedGen uint64
	rowEpoch := ui.NewMemo(func() uint64 {
		_ = a.sig.revQueueDrag.Get()
		_ = a.sig.revJobStatus.Get()
		if a.qd.mygoDragID == id && a.qd.mygoDragGen != 0 {
			j := a.Store.Job(id)
			if j == nil || j.Status != domain.JobQueued {
				detachedGen = a.qd.mygoDragGen
			}
		}
		return detachedGen
	})
	ui.Box().Key("up-wrap-"+id).Style(
		style.Width(style.Fill),
		style.Height(func() style.Length { return style.Px(a.queueRowHeight()) }),
	).Children(func() {
		ui.DynamicOn(rowEpoch.Get, func(epoch uint64) {
			a.jobRow(id, a.Store.Job(id), compact, func(row ui.Element) {
				a.upNextRow(row, listRow, id, draggedMemo, rowEpoch, epoch)
			})
		})
		ui.Show(draggedMemo.Get, func() {
			ui.Box().Key("slot").Style(
				style.Position(style.Absolute),
				style.Top(4), style.Bottom(4), style.Left(10), style.Right(10),
				style.Radius(radiusControl), style.Background(adaptiveInk.AccentSoft),
				style.BorderWidth(1.5), style.BorderColor(adaptiveInk.Accent), style.BorderStyle(style.Dashed),
			).PassThrough(true)
		})
	})
}

// upNextRow configures drag reorder, keyboard Option-Up/Down/Home/End moves,
// accessibility position, and drag-landing LivePose on one mounted Up next row.
func (a *App) upNextRow(row, listRow ui.Element, id string, draggedMemo *ui.Memo[bool], rowEpoch *ui.Memo[uint64], epoch uint64) {
	c := ui.Current()
	s, d := a.Store, &a.qd
	ui.OnCleanup(func() {
		// If this row was detached while MyGo's dragger still keeps it as its
		// active drag source (e.g. promoted to Running mid-drag), hide it so
		// MyGo's default drag copy stops painting under the held pointer.
		if row.Valid() {
			row.Hidden(true)
		}
	})

	runningMemo := ui.NewMemo(func() bool {
		_ = a.sig.revJobStatus.Get()
		j := s.Job(id)
		return j != nil && j.Status == domain.JobRunning
	})

	animX := ui.NewAnimated(0, queueRowMotion)
	animY := ui.NewAnimated(0, queueRowMotion)
	var seenLandGen uint64
	var pendingLandGen uint64
	var pendingLandAnim ui.Animation
	ui.AfterFrame(func() {
		if pendingLandGen == 0 {
			return
		}
		anim := pendingLandAnim
		pendingLandGen = 0
		animX.Animate(0, anim)
		animY.Animate(0, anim)
	})
	type queueRowLandState struct {
		landGen uint64
		dragged bool
	}
	landState := ui.NewMemo(func() queueRowLandState {
		_ = a.sig.revQueueDrag.Get()
		var lg uint64
		if d.landed == id {
			lg = d.landGen
		}
		return queueRowLandState{landGen: lg, dragged: draggedMemo.Get()}
	})
	ui.Watch(landState.Get, func(st, _ queueRowLandState) {
		switch {
		case st.landGen != 0 && st.landGen != seenLandGen:
			seenLandGen = st.landGen
			if !a.PageMotion || c.Preferences().ReduceMotion {
				pendingLandGen = 0
				animX.Jump(0)
				animY.Jump(0)
				return
			}
			anim := uikit.CtxSlowed(c, queueRowMotion)
			animX.Jump(d.land.X)
			animY.Jump(d.land.Y + d.landSlideDelta)
			if d.landSlideDelta != 0 {
				// Defer starting animX/animY until the layout frame's
				// afterPresent so both start at the exact same clock tick as
				// ui.List.MoveAnimation (which starts in layout) — keeping the
				// opposing offsets in phase lockstep with <1 DIP drift.
				pendingLandGen = st.landGen
				pendingLandAnim = anim
			} else {
				pendingLandGen = 0
				animX.Animate(0, anim)
				animY.Animate(0, anim)
			}
		case st.dragged:
			pendingLandGen = 0
			animX.Jump(0)
			animY.Jump(0)
		}
	})

	zIdxMemo := ui.NewMemo(func() int {
		_ = a.sig.revQueueDrag.Get()
		if d.landed == id && d.landGen != 0 && !d.landAt.IsZero() && c.Now().Sub(d.landAt) < orderLanding {
			return 2
		}
		return 0
	})
	if listRow.Valid() {
		listRow.Style(style.ZIndex(zIdxMemo.Get))
	}

	posMemo := ui.NewMemo(func() [2]int {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revQueueDrag.Get()
		if runningMemo.Get() {
			return [2]int{}
		}
		_, order, _ := a.upNextJobs()
		idx := slices.Index(order, id)
		if idx < 0 {
			return [2]int{}
		}
		return [2]int{idx, len(order)}
	})

	row.Style(
		style.Width(style.Fill),
		style.Height(func() style.Length { return style.Px(a.queueRowHeight()) }),
		style.Cursor(func() style.CursorShape {
			if runningMemo.Get() || a.isTouch() {
				return style.CursorPointer
			}
			return style.CursorGrab
		}),
		ui.LiveOpacity(func() float32 {
			if draggedMemo.Get() || rowEpoch.Get() != epoch {
				return 0
			}
			return 1
		}),
		ui.LivePose(func() style.Transform {
			return style.Transform{
				X: uikit.SnapAnimatedOffset(c, animX.Get()),
				Y: uikit.SnapAnimatedOffset(c, animY.Get()),
			}
		}),
	).DragFrom(func() any {
		if runningMemo.Peek() || a.isTouchNow() {
			return nil
		}
		return jobDrag(id)
	}).Description(func() string {
		if runningMemo.Get() || a.isTouch() {
			return ""
		}
		return queueHint()
	}).Value(func() string {
		p := posMemo.Get()
		if p[1] <= 0 {
			return ""
		}
		return locales.QueueOrderPosition(p[0]+1, p[1])
	})

	row.OnPointer(func(ev ui.PointerEvent) {
		if runningMemo.Peek() || a.isTouchNow() {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			d.press, d.grabX, d.grabY = id, ev.X, ev.Y
			d.lastAt = ev.Window
		case ui.PointerRelease:
			// Do not clear d.press on PointerCancel: MyGo 1.0 fires
			// PointerCancel right before OnDragging(true) when a press turns
			// into a drag.
			if d.press == id && d.item == "" {
				d.press = ""
			}
		}
	})

	var myDragGen uint64
	row.OnDragging(func(dragging bool) {
		if dragging && (runningMemo.Peek() || a.isTouchNow()) {
			return
		}
		rowH := a.queueRowHeightNow()
		if dragging {
			_, order, _ := a.upNextJobs()
			d.mygoDragGen++
			myDragGen = d.mygoDragGen
			d.mygoDragID = id
			d.item, d.order, d.landed, d.dropped = id, slices.Clone(order), "", false
			if slot, ok := a.laidUpNextSlot(id); ok {
				d.dragPrevSlot = slot
			} else {
				d.dragPrevSlot = d.running + max(0, slices.Index(d.order, id))
			}
			d.dragRow = row
			rb := row.Bounds()
			d.dragW = rb.W
			if d.press != id {
				d.needGrab = true
				d.grabX, d.grabY = rb.W/2, rowH/2
				if d.grabX <= 0 {
					d.grabX = rowH
				}
				d.lastAt = ui.Point{X: rb.X + d.grabX, Y: rb.Y + d.grabY}
			} else {
				d.needGrab = false
			}
			if d.dragAt != nil {
				d.dragAt.Set(d.lastAt)
			}
			a.Sync()
			return
		}
		if d.mygoDragID == id && d.mygoDragGen == myDragGen {
			d.mygoDragID = ""
		}
		if d.item == id {
			j := s.Job(id)
			if j == nil || j.Status != domain.JobQueued {
				d.item = ""
				d.press = ""
				d.needGrab = false
				a.Sync()
				return
			}
			prevSlot, hasPrev := a.laidUpNextSlot(id)
			if !hasPrev {
				prevSlot = d.running + max(0, slices.Index(d.order, id))
			}
			d.dragPrevSlot = prevSlot
			if ox, oy, ok := a.upNextOrigin(); ok && !d.dropped {
				// On cancel/Escape, the row returns to its committed store slot,
				// not the preview drag slot. ui.List.MoveAnimation glides the row
				// from prevSlot to targetSlot, so landSlideDelta cancels that
				// shift in animY.
				q := s.Queued()
				at := slices.IndexFunc(q, func(j *store.Job) bool { return j.ID == id })
				targetSlot := prevSlot
				if at >= 0 {
					targetSlot = d.running + at
				}
				d.land = style.Transform{
					X: (d.lastAt.X - ox) - d.grabX,
					Y: (d.lastAt.Y - oy) - d.grabY - float32(targetSlot)*rowH,
				}
				d.landSlideDelta = float32(targetSlot-prevSlot) * rowH
				d.landGen++
				d.landed, d.landAt = d.item, c.Now()
				a.scheduleQueueLandClear(c)
			}
			d.item = ""
			d.press = ""
			d.needGrab = false
			a.Sync()
		}
	})
	row.OnDragMissed(func(at ui.Point) {
		a.cancelQueueDragAt(c, id, at)
	})

	for _, mv := range []ui.Key{ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd} {
		key := mv
		row.OnShortcut(ui.Alt, key, func() {
			if runningMemo.Peek() || d.item != "" {
				return
			}
			q := s.Queued()
			at := slices.IndexFunc(q, func(j *store.Job) bool { return j.ID == id })
			if at < 0 {
				return
			}
			var to int
			switch key {
			case ui.KeyUp:
				to = at - 1
			case ui.KeyDown:
				to = at + 1
			case ui.KeyHome:
				to = 0
			case ui.KeyEnd:
				to = len(q) - 1
			}
			if to >= 0 && to < len(q) && to != at {
				s.MoveJob(id, to)
				a.Sync()
			}
		})
	}
}

// bindQueueDrop binds drag-over and drop handlers on the queue list so a
// dragged queued job previews its target slot and commits on drop.
func (a *App) bindQueueDrop(list ui.Element) {
	c := ui.Current()
	d := &a.qd
	d.ensureSignals()
	list.OnDragMove(func(v jobDrag, at ui.Point) {
		if d.item == "" || string(v) != d.item {
			return
		}
		if j := a.Store.Job(d.item); j == nil || j.Status != domain.JobQueued {
			d.item = ""
			d.press = ""
			d.needGrab = false
			return
		}
		_, oy, ok := a.upNextOrigin()
		if !ok {
			return
		}
		d.setDragAt(at)
		py := at.Y - oy
		rowH := a.queueRowHeightNow()
		next := placeJobWith(d.order, d.item, py-d.grabY+rowH/2, d.running, rowH)
		if !slices.Equal(next, d.order) {
			d.order = next
			a.Sync()
		}
	})
	list.OnDrop(func(v jobDrag, at ui.Point) {
		id := string(v)
		// MyGo 1.0 fires OnDragging(false) before OnDrop on release, which
		// moves d.item into d.landed while keeping d.order intact.
		if id == "" || (d.item != id && d.landed != id) {
			return
		}
		if j := a.Store.Job(id); j == nil || j.Status != domain.JobQueued {
			d.item = ""
			d.landed = ""
			d.press = ""
			d.needGrab = false
			return
		}
		d.setDragAt(at)
		prevSlot, hasPrev := a.laidUpNextSlot(id)
		if !hasPrev {
			prevSlot = d.dragPrevSlot
			if d.item == id {
				prevSlot = d.running + max(0, slices.Index(d.order, id))
			}
		}
		if ox, oy, ok := a.upNextOrigin(); ok {
			px, py := at.X-ox, at.Y-oy
			rowH := a.queueRowHeightNow()
			d.order = placeJobWith(d.order, id, py-d.grabY+rowH/2, d.running, rowH)
			idx := slices.Index(d.order, id)
			if idx < 0 {
				idx = 0
			}
			targetSlot := d.running + idx
			d.land = style.Transform{X: px - d.grabX, Y: py - d.grabY - float32(targetSlot)*rowH}
			d.landSlideDelta = float32(targetSlot-prevSlot) * rowH
			d.landGen++
			d.landed, d.landAt = id, c.Now()
			a.scheduleQueueLandClear(c)
		}
		idx := slices.Index(d.order, id)
		d.dropped = true
		d.item = ""
		d.press = ""
		d.needGrab = false
		if idx >= 0 {
			a.Store.MoveJob(id, idx)
		}
		a.Sync()
	})
}

// bindQueueRoot tracks queued-job drags outside the queue list so the lifted
// ghost follows the pointer across the window and a release outside the list
// returns the row to its committed slot without reordering.
func (a *App) bindQueueRoot(root ui.Element) {
	c := ui.Current()
	d := &a.qd
	d.ensureSignals()
	root.OnDragMove(func(v jobDrag, at ui.Point) {
		if d.item == "" || string(v) != d.item {
			return
		}
		d.setDragAt(at)
	})
	root.OnDrop(func(v jobDrag, at ui.Point) {
		a.cancelQueueDragAt(c, string(v), at)
	})
}

// queueDragGhost paints the lifted floating copy of the queued job currently
// being dragged while its stationary row stays hidden in place.
func (a *App) queueDragGhost() {
	d := &a.qd
	d.ensureSignals()
	ui.Show(func() bool {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revQueueDrag.Get()
		if d.item == "" {
			return false
		}
		j := a.Store.Job(d.item)
		return j != nil && j.Status == domain.JobQueued
	}, func() {
		curJob := func() *store.Job {
			if j := a.Store.Job(d.item); j != nil {
				return j
			}
			return &store.Job{}
		}
		isCompact := func() bool {
			if d.compact != nil {
				return d.compact()
			}
			return false
		}
		ui.Row().Key("queue-drag-ghost").IgnoreInput(true).Style(
			style.Position(style.Absolute), style.Top(0), style.Left(0),
			style.Width(func() style.Length {
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.revQueueDrag.Get()
				return style.Px(d.dragW)
			}),
			style.Height(func() style.Length { return style.Px(a.queueRowHeight()) }),
			style.Padding(10, 18), style.Gap(14), style.Align(style.Center),
			style.Background(adaptiveInk.Raise), style.Radius(radiusControl),
			style.BorderWidth(1), style.BorderColor(adaptiveInk.Line2),
			style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 32, Spread: 0, Color: style.RGBA(0, 0, 0, 0.35)}),
			style.Opacity(0.85),
			style.ZIndex(50),
			ui.LivePose(func() style.Transform {
				p := d.dragAt.Get()
				return style.Transform{X: p.X - d.grabX, Y: p.Y - d.grabY}
			}),
		).Children(func() {
			a.rowCover(func() rowCoverState {
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.revQueueDrag.Get()
				j := curJob()
				return rowCoverState{url: j.ArtworkURL, pal: jobPalette(j, false), color: 1, dim: 0}
			})
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(func() string {
					_ = a.sig.revJobStatus.Get()
					_ = a.sig.revQueueDrag.Get()
					return curJob().Name()
				}).Style(style.FontSize(13.5), style.FontWeight(600), style.Ellipsis("…"), style.SingleLine(true))
				a.rowSubFn(func() string {
					_ = a.sig.revJobStatus.Get()
					_ = a.sig.revQueueDrag.Get()
					return a.liveJobSubtitle(curJob())
				}, func() string {
					_ = a.sig.revJobStatus.Get()
					_ = a.sig.revQueueDrag.Get()
					_ = a.sig.revServer.Get()
					return a.region(curJob().Storefront)
				})
			})
			ui.Column().Style(style.Width(220), style.Gap(6)).Children(func() {
				c := ui.Current()
				widgets.ShowAlbumBar("ghost-bar", func() widgets.AlbumBar {
					_ = a.jobRev(d.item)
					_ = a.sig.revJobStatus.Get()
					_ = a.sig.revQueueDrag.Get()
					j := curJob()
					al, _ := a.jobAlbum(j)
					return widgets.AlbumBar{
						Album:     al,
						Completed: adaptiveInk.OK,
						Skipped:   adaptiveInk.Skip,
						Failed:    adaptiveInk.Bad,
						Cancelled: adaptiveInk.Muted,
						Working:   AccentFor(jobPalette(j, false), a.rawTokens(c)),
						Live:      adaptiveInk.Fg.Alpha(0.32),
						Track:     adaptiveInk.Track,
						Still:     true,
					}
				})
				ui.Row().Children(func() {
					uikit.MonoFn(func() string {
						_ = a.jobRev(d.item)
						_ = a.sig.revJobStatus.Get()
						_ = a.sig.revQueueDrag.Get()
						return a.jobCount(curJob())
					}, 11).Style(style.TextColor(adaptiveInk.Muted))
					ui.Spacer()
					metaTextFn(func() string {
						_ = a.sig.revJobStatus.Get()
						_ = a.sig.revQueueDrag.Get()
						j := curJob()
						note, _ := a.jobNote(j, isCompact())
						return note
					}, 11).Style(style.TextColor(func() style.Color {
						_ = a.sig.revJobStatus.Get()
						_ = a.sig.revQueueDrag.Get()
						j := curJob()
						_, col := a.jobNote(j, isCompact())
						return col
					}), style.Ellipsis("…"))
				})
			})
			ui.Show(func() bool { return !isCompact() }, func() {
				ui.Row().Style(style.Width(pillColumn), style.Align(style.Center)).Children(func() {
					ui.DynamicOn(func() store.Phase {
						_ = a.sig.revJobStatus.Get()
						_ = a.sig.revQueueDrag.Get()
						return curJob().Phase()
					}, func(_ store.Phase) {
						statusPill(curJob())
					})
				})
			})
			ui.Box().Style(
				style.Width(28), style.Height(28), style.Radius(radiusControl),
				style.Align(style.Center), style.Justify(style.Center),
			).Children(func() {
				ui.Icon(icMore).Style(style.FontSize(16), style.TextColor(adaptiveInk.Faint))
			})
		})
	})
}
