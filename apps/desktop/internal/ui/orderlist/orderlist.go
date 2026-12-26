package orderlist

import (
	"math"
	"runtime"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

// Fixed-step geometry for dual-section sortable lists (In use above, Not used
// below). Every row in a list shares one height at fixed steps, so each item's
// position follows from the order alone and the pointer's Y determines where a
// dragged row lands. All rows remain children of one box: MyGo keys an element
// by its parent, so moving a row between parents would end its drag.
const (
	OrderRow = 36
	orderGap = 4
	// orderHead is the room from the first block's foot to the second's
	// top, with the second's name in it.
	orderHead = 30
	// OrderLanding is how long a released row takes to spring to its slot,
	// about orderMotion's spring.
	OrderLanding = 600 * time.Millisecond
)

var (
	OrderMotion       = ui.Snappy
	OrderSlide        = &ui.Transition{Position: true, Colors: true, Animation: OrderMotion}
	OrderColor        = &ui.Transition{Colors: true, Animation: OrderMotion}
	CodecOrderMetrics = Metrics{Row: OrderRow, Gap: orderGap, Head: orderHead}
)

// MoveHint tells assistive technology how the keyboard moves an ordered row.
func MoveHint() string {
	if runtime.GOOS == "darwin" {
		return locales.FieldOrderHintMac()
	}
	return locales.FieldOrderHintOther()
}

// Metrics holds the fixed-step geometry of one dual-section sortable list.
type Metrics struct {
	Row, Gap, Head float32
}

// orderBlocks are the extents of the two blocks (in use above, unused below).
// An empty block keeps one row's room as a drop target.
type orderBlocks struct {
	row, gap          float32
	onH, offTop, offH float32
}

func (m Metrics) Blocks(n, unused int) orderBlocks {
	span := func(k int) float32 {
		k = max(k, 1)
		return 2*uitheme.PadControl + float32(k)*m.Row + float32(k-1)*m.Gap
	}
	b := orderBlocks{row: m.Row, gap: m.Gap, onH: span(n), offH: span(unused)}
	b.offTop = b.onH + m.Head
	return b
}

func (b orderBlocks) height() float32 { return b.offTop + b.offH }

// Top is where the i-th row of a block starts.
func (b orderBlocks) Top(inUse bool, i int) float32 {
	y := uitheme.PadControl + float32(i)*(b.row+b.gap)
	if !inUse {
		y += b.offTop
	}
	return y
}

func Where(on, off []string, v string) (inUse bool, i int) {
	if i := slices.Index(on, v); i >= 0 {
		return true, i
	}
	return false, slices.Index(off, v)
}

// Place moves item to the slot whose row middle is nearest y, keeping at least
// least items in use. It depends on y alone so a sibling sliding under a still
// pointer cannot bounce it back.
func (m Metrics) Place(on, off []string, item string, y float32, least int) ([]string, []string) {
	other := func(v string) bool { return v == item }
	on, off = slices.DeleteFunc(slices.Clone(on), other), slices.DeleteFunc(slices.Clone(off), other)
	best, inUse, at := math.Inf(1), true, len(on)
	try := func(use bool, i int) {
		n, u := len(on), len(off)
		if use {
			n++
		} else {
			u++
		}
		if n < least {
			return
		}
		mid := m.Blocks(n, u).Top(use, i) + m.Row/2
		if d := math.Abs(float64(mid - y)); d < best {
			best, inUse, at = d, use, i
		}
	}
	for i := range len(on) + 1 {
		try(true, i)
	}
	for i := range len(off) + 1 {
		try(false, i)
	}
	if inUse {
		return slices.Insert(on, at, item), off
	}
	return on, slices.Insert(off, at, item)
}

// placeCodec moves item to the place whose row's middle is nearest y,
// keeping at least least codecs in use.
func placeCodec(on, off []string, item string, y float32, least int) ([]string, []string) {
	return CodecOrderMetrics.Place(on, off, item, y, least)
}

// MoveCodec moves v one place up (by -1) or down (1), from one block to
// the other at the line between them, keeping at least least items in
// use, and reports whether it moved.
func MoveCodec(on, off []string, v string, by, least int) ([]string, []string, bool) {
	on, off = slices.Clone(on), slices.Clone(off)
	use, i := Where(on, off, v)
	j := i + by
	switch {
	case i < 0:
		return on, off, false
	case use && j >= 0 && j < len(on):
		on[i], on[j] = on[j], on[i]
	case use && j == len(on) && len(on) > least:
		return on[:i], slices.Insert(off, 0, v), true
	case !use && j >= 0 && j < len(off):
		off[i], off[j] = off[j], off[i]
	case !use && j < 0:
		return append(on, v), off[1:], true
	default:
		return on, off, false
	}
	return on, off, true
}

// Drag holds the shared drag, hover-order, and spring-landing state of a
// dual-section sortable list (used by both audio codec priority and the DRM
// credential pool).
type Drag struct {
	Item         string
	On, Off      []string
	press        string
	GrabX, GrabY float32
	needGrab     bool
	lastAt       ui.Point
	dragW        float32
	dragAt       *ui.Signal[ui.Point]
	Box          ui.Element
	dragRow      ui.Element

	metrics    Metrics
	Landed     string
	Land       s.Transform
	landAt     time.Time
	LandGen    uint64
	cancelLand func()
}

// DrmOrderDrag aliases orderDrag so both dual-section lists share one state
// representation without duplicating drag or landing logic.
type DrmOrderDrag = Drag

func (d *Drag) EnsureSignals() {
	if d.dragAt == nil {
		d.dragAt = ui.NewSignal(ui.Point{})
	}
}

func (d *Drag) activeMetrics() Metrics {
	if d.metrics.Row > 0 {
		return d.metrics
	}
	return CodecOrderMetrics
}

func ClampDragGrab(v, hi float32) float32 {
	if hi <= 0 {
		return v
	}
	return max(0, min(v, hi))
}

func (d *Drag) setDragAt(at ui.Point) {
	if d.needGrab && d.dragRow.Valid() {
		rb := d.dragRow.Bounds()
		if rb.W > 0 {
			d.GrabX = ClampDragGrab(at.X-rb.X, rb.W)
			d.GrabY = ClampDragGrab(at.Y-rb.Y, rb.H)
		}
		d.needGrab = false
	}
	d.lastAt = at
	if d.dragAt != nil {
		d.dragAt.Set(at)
	}
}

// settle lets the dragged row go with the pointer at (px, py) in the list box,
// computing its spring-landing offset from its resting slot in on and off.
func (d *Drag) settle(now time.Time, on, off []string, px, py float32) {
	use, i := Where(on, off, d.Item)
	d.LandGen++
	d.Landed, d.landAt = d.Item, now
	d.Land = s.Transform{
		X: px - d.GrabX - uitheme.PadControl,
		Y: py - d.GrabY - d.activeMetrics().Blocks(len(on), len(off)).Top(use, i),
	}
	d.Item = ""
	d.press = ""
	d.needGrab = false
}

func (d *Drag) scheduleLandClear(c *ui.Context, onClear func()) {
	if d.cancelLand != nil {
		d.cancelLand()
	}
	gen := d.LandGen
	d.cancelLand = c.After(OrderLanding, func() {
		if d.LandGen == gen {
			d.Landed = ""
			if onClear != nil {
				onClear()
			}
		}
	})
}

func (d *Drag) cancelAt(c *ui.Context, item string, at ui.Point, saved func() ([]string, []string), notify func()) {
	if item == "" || (d.Item != item && d.Landed != item) || !d.Box.Valid() {
		return
	}
	d.Item = item
	d.setDragAt(at)
	origin := d.Box.Bounds()
	px, py := at.X-origin.X, at.Y-origin.Y
	on, off := saved()
	d.settle(c.Now(), on, off, px, py)
	d.scheduleLandClear(c, notify)
	if notify != nil {
		notify()
	}
}

// Config configures one dual-section sortable drag-and-drop list
// (In use above, Not used below) parameterized by its drag payload type T.
type Config[T ~string] struct {
	BoxKey       string
	KeyPrefix    string
	RowKeyPrefix string
	UnusedKey    string
	RowPadX      float32
	Metrics      Metrics
	Min          int
	State        *Drag
	Locked       func() bool
	Watch        func()
	Saved        func() (on, off []string)
	CanonicalOff func(on []string) []string
	Commit       func(on []string)
	NotifyDrag   func()
	NotifyCommit func()
	MountRows    func(renderRow func(id string))
	RowLabel     func(id string) string
	RowOpacity   func(id string, pos func() (bool, int, []string, []string)) float32
	RowBody      func(id string, pos func() (bool, int, []string, []string))
	BeforeToggle func(id string)
	AfterToggle  func(id string)
	IsTouch      func() bool
	IsPhone      func() bool
}

func (cfg *Config[T]) isLocked() bool {
	return cfg.Locked != nil && cfg.Locked()
}

func (cfg *Config[T]) touch() bool {
	return cfg.IsTouch != nil && cfg.IsTouch()
}

func (cfg *Config[T]) phone() bool {
	return cfg.IsPhone != nil && cfg.IsPhone()
}

func (cfg *Config[T]) curLists() (on, off []string) {
	cfg.Watch()
	if cfg.State.Item != "" {
		return cfg.State.On, cfg.State.Off
	}
	return cfg.Saved()
}

// Render renders a two-block sortable list with drag-and-drop,
// spring landing, dashed target/empty slots, keyboard Alt+Up/Down, move buttons
// and enable/disable toggle.
func Render[T ~string](cfg Config[T]) {
	c := ui.Current()
	d := cfg.State
	d.EnsureSignals()
	d.metrics = cfg.Metrics

	curLists := cfg.curLists
	blocks := func() orderBlocks {
		on, off := curLists()
		return cfg.Metrics.Blocks(len(on), len(off))
	}

	ui.OnCleanup(func() {
		if d.cancelLand != nil {
			d.cancelLand()
			d.cancelLand = nil
		}
	})
	scheduleLandClear := func() {
		d.scheduleLandClear(c, cfg.NotifyDrag)
	}

	boxH := ui.AnimateTo(func() float32 { return blocks().height() }, OrderMotion)
	box := ui.Box().Key(cfg.BoxKey).Ref(&d.Box).FocusGroup(ui.Vertical).Style(
		s.Height(func() s.Length { return s.Px(uikit.SnapAnimatedHeight(c, boxH.Get(), boxH.Target())) }),
	)

	// Unused items have no persisted order, so keep the unused block in its
	// canonical order while hovering and settling; releasing a dragged unused
	// item then springs smoothly from the pointer straight back to its slot.
	place := func(on, off []string, item string, y float32) ([]string, []string) {
		nextOn, _ := cfg.Metrics.Place(on, off, item, y, cfg.Min)
		return nextOn, cfg.CanonicalOff(nextOn)
	}

	box.OnDragMove(func(v T, at ui.Point) {
		if cfg.isLocked() || string(v) != d.Item {
			return
		}
		d.setDragAt(at)
		origin := box.Bounds()
		py := at.Y - origin.Y
		nextOn, nextOff := place(d.On, d.Off, d.Item, py-d.GrabY+cfg.Metrics.Row/2)
		if !slices.Equal(nextOn, d.On) || !slices.Equal(nextOff, d.Off) {
			d.On, d.Off = nextOn, nextOff
			cfg.NotifyDrag()
		}
	})
	box.OnDrop(func(v T, at ui.Point) {
		if cfg.isLocked() {
			return
		}
		item := string(v)
		// MyGo 1.0 fires OnDragging(false) before OnDrop on release, which
		// settles d.item into d.landed while keeping d.on/d.off intact.
		if item == "" || (d.Item != item && d.Landed != item) {
			return
		}
		d.Item = item
		d.setDragAt(at)
		origin := box.Bounds()
		px, py := at.X-origin.X, at.Y-origin.Y
		d.On, d.Off = place(d.On, d.Off, item, py-d.GrabY+cfg.Metrics.Row/2)
		on, off := d.On, d.Off
		d.settle(c.Now(), on, off, px, py)
		scheduleLandClear()
		saved, _ := cfg.Saved()
		if !slices.Equal(on, saved) {
			cfg.Commit(slices.Clone(on))
		}
		cfg.NotifyDrag()
		if cfg.NotifyCommit != nil {
			cfg.NotifyCommit()
		}
	})

	box.Children(func() {
		// Dashed drop target when the enabled block can be empty (min == 0).
		if cfg.Min == 0 {
			ui.Show(func() bool {
				on, _ := curLists()
				return len(on) == 0
			}, func() {
				ui.Box().Key(cfg.KeyPrefix+"used-empty").Style(
					s.Position(s.Absolute), s.Top(uitheme.PadControl),
					s.Left(uitheme.PadControl), s.Right(uitheme.PadControl), s.Height(cfg.Metrics.Row),
					s.Radius(uitheme.RadiusControl), s.BorderWidth(1), s.BorderStyle(s.Dashed), s.BorderColor(uitheme.AdaptiveInk.Line2),
				).PassThrough(true)
			})
		}

		ui.Text(locales.FieldNotUsed()).Key(cfg.KeyPrefix+"not-used").Style(
			s.FontSize(12), s.FontWeight(600), s.TextColor(uitheme.AdaptiveInk.Muted),
			s.Position(s.Absolute),
			s.Top(func() s.Length { return s.Px(blocks().onH + 9) }),
			s.Left(0),
			ui.Animate(OrderSlide),
		)

		ui.Show(func() bool {
			_, off := curLists()
			return len(off) == 0
		}, func() {
			ui.Box().Key(cfg.UnusedKey).Style(
				s.Position(s.Absolute), s.Top(func() s.Length { return s.Px(blocks().offTop + uitheme.PadControl) }),
				s.Left(uitheme.PadControl), s.Right(uitheme.PadControl), s.Height(cfg.Metrics.Row),
				s.Radius(uitheme.RadiusControl), s.BorderWidth(1), s.BorderStyle(s.Dashed), s.BorderColor(uitheme.AdaptiveInk.Line2),
			).PassThrough(true)
		})

		cfg.MountRows(func(id string) {
			renderDualOrderRow(c, &cfg, box, id, curLists, scheduleLandClear)
		})

		// Insertion slot drawn where the dragged row will land.
		ui.Show(func() bool {
			cfg.Watch()
			return d.Item != ""
		}, func() {
			ui.Box().Key(cfg.KeyPrefix+"slot").Style(
				s.Position(s.Absolute),
				s.Top(func() s.Length {
					cfg.Watch()
					if d.Item == "" {
						return s.Px(0)
					}
					use, i := Where(d.On, d.Off, d.Item)
					return s.Px(cfg.Metrics.Blocks(len(d.On), len(d.Off)).Top(use, i))
				}),
				s.Left(uitheme.PadControl), s.Right(uitheme.PadControl), s.Height(cfg.Metrics.Row),
				s.Radius(uitheme.RadiusControl), s.Background(uitheme.AdaptiveInk.AccentSoft),
				s.BorderWidth(1.5), s.BorderColor(uitheme.AdaptiveInk.Accent), s.BorderStyle(s.Dashed),
				ui.Animate(OrderSlide),
			).PassThrough(true)
		})
	})
}

func renderDualOrderRow[T ~string](
	c *ui.Context,
	cfg *Config[T],
	box ui.Element,
	id string,
	curLists func() ([]string, []string),
	scheduleLandClear func(),
) {
	d := cfg.State
	pos := func() (use bool, i int, on, off []string) {
		on, off = curLists()
		use, i = Where(on, off, id)
		return use, i, on, off
	}
	targetTop := func() float32 {
		use, i, on, off := pos()
		return cfg.Metrics.Blocks(len(on), len(off)).Top(use, i)
	}

	// Animate all vertical row motion (sibling slides, button/keyboard moves,
	// and drop/cancel landings) through one LivePose spring so layout
	// transitions and landing offsets never double up.
	animX := ui.NewAnimated(0, OrderMotion)
	animY := ui.NewAnimated(0, OrderMotion)
	prevTop := ui.Untrack(targetTop)
	var seenLandGen uint64
	type rowAnimState struct {
		top     float32
		landGen uint64
		dragged bool
	}
	ui.Watch(func() rowAnimState {
		top := targetTop()
		var gen uint64
		if d.Landed == id {
			gen = d.LandGen
		}
		return rowAnimState{top: top, landGen: gen, dragged: d.Item == id}
	}, func(st, _ rowAnimState) {
		switch {
		case st.landGen != 0 && st.landGen != seenLandGen:
			seenLandGen = st.landGen
			prevTop = st.top
			animX.Jump(d.Land.X)
			animY.Jump(d.Land.Y)
			animX.Set(0)
			animY.Set(0)
		case st.dragged:
			prevTop = st.top
			animX.Jump(0)
			animY.Jump(0)
		case st.top != prevTop:
			delta := (prevTop + animY.Peek()) - st.top
			prevTop = st.top
			animY.Jump(delta)
			animY.Set(0)
		}
	})

	row := ui.Row().Key(cfg.RowKeyPrefix+id).Focusable().
		Label(func() string { return cfg.RowLabel(id) }).
		Description(MoveHint()).
		Value(func() string {
			use, i, on, _ := pos()
			if use {
				return locales.FieldOrderInUse(i+1, len(on))
			}
			return locales.FieldNotUsed()
		}).
		Style(
			s.Position(s.Absolute),
			s.Top(func() s.Length { return s.Px(targetTop()) }),
			s.Left(uitheme.PadControl), s.Right(uitheme.PadControl), s.Height(cfg.Metrics.Row),
			s.Padding(0, cfg.RowPadX), s.Gap(10), s.Radius(uitheme.RadiusControl),
			s.Align(s.Center), s.Background(func() s.Color {
				if use, _, _, _ := pos(); use {
					return uitheme.AdaptiveInk.Raise2
				}
				return s.Transparent
			}),
			s.Cursor(s.CursorGrab),
			s.ZIndex(func() int {
				cfg.Watch()
				if d.Landed == id && c.Now().Sub(d.landAt) < OrderLanding {
					return 2
				}
				return 1
			}),
			ui.LiveOpacity(func() float32 {
				cfg.Watch()
				if d.Item == id {
					return 0
				}
				if cfg.RowOpacity != nil {
					return cfg.RowOpacity(id, pos)
				}
				return 1
			}),
			ui.LivePose(ui.AnimatedPose{X: animX, Y: animY}),
			s.Dynamic(func() s.Attr {
				cfg.Watch()
				if d.Item == "" {
					return s.Hover(s.Background(uitheme.AdaptiveInk.Track))
				}
				return s.Of()
			}),
			ui.Animate(OrderColor),
		).Drag(T(id))

	row.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			d.press, d.GrabX, d.GrabY = id, ev.X, ev.Y
			d.lastAt = ev.Window
		case ui.PointerRelease:
			// Do not clear d.press on PointerCancel: MyGo 1.0 fires
			// PointerCancel right before OnDragging(true) when a press turns
			// into a drag.
			if d.press == id && d.Item == "" {
				d.press = ""
			}
		}
	})
	row.OnDragging(func(dragging bool) {
		if cfg.isLocked() {
			return
		}
		switch {
		case dragging && d.Item == "":
			on, off := cfg.Saved()
			d.Item, d.On, d.Off, d.Landed = id, slices.Clone(on), slices.Clone(off), ""
			d.dragRow = row
			rb := row.Bounds()
			d.dragW = rb.W
			if d.press != id {
				d.needGrab = true
				d.GrabX, d.GrabY = rb.W/2, cfg.Metrics.Row/2
				if d.GrabX <= 0 {
					d.GrabX = cfg.Metrics.Row
				}
				d.lastAt = ui.Point{X: rb.X + d.GrabX, Y: rb.Y + d.GrabY}
			} else {
				d.needGrab = false
			}
			if d.dragAt != nil {
				d.dragAt.Set(d.lastAt)
			}
			cfg.NotifyDrag()
		case !dragging && d.Item == id:
			origin := box.Bounds()
			px, py := d.lastAt.X-origin.X, d.lastAt.Y-origin.Y
			on, off := cfg.Saved()
			d.settle(c.Now(), on, off, px, py)
			scheduleLandClear()
			cfg.NotifyDrag()
		}
	})
	row.OnDragMissed(func(at ui.Point) {
		d.cancelAt(c, id, at, cfg.Saved, cfg.NotifyDrag)
	})

	commitOrder := func(next []string) {
		cfg.Commit(next)
		if cfg.NotifyCommit != nil {
			cfg.NotifyCommit()
		}
	}

	for _, mv := range []struct {
		key ui.Key
		by  int
	}{{ui.KeyUp, -1}, {ui.KeyDown, 1}} {
		by := mv.by
		row.OnShortcut(ui.Alt, mv.key, func() {
			if cfg.isLocked() || d.Item != "" {
				return
			}
			on, off := cfg.Saved()
			if next, _, ok := MoveCodec(on, off, id, by, cfg.Min); ok {
				commitOrder(next)
			}
		})
	}

	row.Children(func() {
		ui.Text(func() string {
			use, i, _, _ := pos()
			if !use {
				return ""
			}
			return strconv.Itoa(i + 1)
		}).Style(
			s.Font(uitheme.MonoFont), s.FontSize(11.5), s.FontWeight(500),
			s.FontFeatures("tnum"), s.SingleLine(true),
			s.TextColor(uitheme.AdaptiveInk.Accent), s.Width(14),
		)

		cfg.RowBody(id, pos)

		ui.Show(func() bool {
			use, _, on, _ := pos()
			return use && len(on) > 1
		}, func() {
			moveBtn := func(key string, lblFn func() string, ic *ui.SVG, by int, disabledFn func() bool) {
				b := ui.ButtonBase().Key(key).Label(lblFn).Tooltip(lblFn).Disabled(disabledFn).DimDisabled(false).Style(
					s.Dynamic(func() s.Attr {
						if cfg.touch() {
							return s.Of(s.Width(34), s.Height(34))
						}
						return s.Of(s.Width(22), s.Height(22))
					}),
					s.Radius(uitheme.RadiusInner),
					s.Align(s.Center), s.Justify(s.Center),
					ui.LiveOpacity(func() float32 {
						if disabledFn() {
							return 0.3
						}
						return 1
					}),
					s.Dynamic(func() s.Attr {
						if disabledFn() {
							return s.Of()
						}
						return s.Of(s.Cursor(s.CursorPointer), s.Hover(s.Background(uitheme.AdaptiveInk.Track)))
					}),
				)
				b.OnClick(func() {
					if disabledFn() {
						return
					}
					on, off := cfg.Saved()
					if next, _, ok := MoveCodec(on, off, id, by, cfg.Min); ok {
						commitOrder(next)
					}
				})
				b.Children(func() {
					ui.Icon(ic).Style(s.FontSize(12), s.TextColor(uitheme.AdaptiveInk.Muted))
				})
			}
			moveBtn(cfg.KeyPrefix+"up-"+id, func() string { return locales.FieldOrderMoveUp(cfg.RowLabel(id)) }, uitheme.IcChevronUp, -1, func() bool {
				_, i, _, _ := pos()
				return cfg.isLocked() || i == 0
			})
			moveBtn(cfg.KeyPrefix+"down-"+id, func() string { return locales.FieldOrderMoveDown(cfg.RowLabel(id)) }, uitheme.IcChevron, 1, func() bool {
				_, i, on, _ := pos()
				return cfg.isLocked() || i == len(on)-1
			})
		})

		if cfg.BeforeToggle != nil {
			cfg.BeforeToggle(id)
		}

		togDisabled := func() bool {
			use, _, on, _ := pos()
			return cfg.isLocked() || (use && len(on) <= cfg.Min)
		}
		togLabel := func() string {
			use, _, _, _ := pos()
			if use {
				return locales.FieldOrderDisable(cfg.RowLabel(id))
			}
			return locales.FieldOrderEnable(cfg.RowLabel(id))
		}
		tog := ui.ButtonBase().Key(cfg.KeyPrefix+"toggle-"+id).Label(togLabel).Tooltip(togLabel).Disabled(togDisabled).DimDisabled(false).Style(
			s.Dynamic(func() s.Attr {
				if cfg.touch() {
					return s.Of(s.Width(34), s.Height(34))
				}
				return s.Of(s.Width(22), s.Height(22))
			}),
			s.Radius(uitheme.RadiusInner),
			s.Align(s.Center), s.Justify(s.Center),
			ui.LiveOpacity(func() float32 {
				if togDisabled() {
					return 0.35
				}
				return 1
			}),
			s.Dynamic(func() s.Attr {
				if togDisabled() {
					return s.Of()
				}
				return s.Of(s.Cursor(s.CursorPointer), s.Hover(s.Background(uitheme.AdaptiveInk.Track)))
			}),
		)
		tog.OnClick(func() {
			if togDisabled() {
				return
			}
			use, _, on, _ := pos()
			if use {
				commitOrder(slices.DeleteFunc(slices.Clone(on), func(x string) bool { return x == id }))
			} else {
				commitOrder(append(slices.Clone(on), id))
			}
		})
		tog.Children(func() {
			ui.Icon(func() *ui.SVG {
				use, _, _, _ := pos()
				if use {
					return uitheme.IcMinus
				}
				return uitheme.IcPlus
			}).Style(s.FontSize(12), s.TextColor(uitheme.AdaptiveInk.Muted))
		})
		if cfg.AfterToggle != nil {
			cfg.AfterToggle(id)
		}

		ui.Show(func() bool { return !cfg.phone() }, func() {
			ui.Icon(uitheme.IcGrip).Style(s.FontSize(13), s.TextColor(uitheme.AdaptiveInk.Faint))
		})
	})
}

// BindRoot tracks drags anywhere in the window outside the list box so
// the lifted ghost follows the pointer cleanly and an outside drop returns the
// row to its saved slot without committing.
func BindRoot[T ~string](root ui.Element, d *Drag, saved func() ([]string, []string), notify func()) {
	c := ui.Current()
	d.EnsureSignals()
	root.OnDragMove(func(v T, at ui.Point) {
		if string(v) != d.Item {
			return
		}
		d.setDragAt(at)
	})
	root.OnDrop(func(v T, at ui.Point) {
		d.cancelAt(c, string(v), at, saved, notify)
	})
}

// RenderGhost paints the lifted floating copy of the row currently
// being dragged. MyGo 1.0 multiplies dragger.paint's 0.75 opacity by the source
// element's own Opacity (0), so the lifted copy is rendered at the window root
// while the stationary row remains invisible in place.
func RenderGhost(
	key string,
	d *Drag,
	metrics Metrics,
	watch func(),
	active func() bool,
	body func(pos func() (item string, use bool, i int, on []string)),
) {
	d.EnsureSignals()
	ui.Show(func() bool {
		watch()
		return active()
	}, func() {
		pos := func() (item string, use bool, i int, on []string) {
			watch()
			item = d.Item
			use, i = Where(d.On, d.Off, item)
			return item, use, i, d.On
		}
		ui.Row().Key(key).IgnoreInput(true).Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0),
			s.Width(func() s.Length {
				watch()
				return s.Px(d.dragW)
			}),
			s.Height(metrics.Row),
			s.Padding(0, 12), s.Gap(10), s.Radius(uitheme.RadiusControl),
			s.Align(s.Center), s.Background(uitheme.AdaptiveInk.Raise2),
			s.BorderWidth(1), s.BorderColor(uitheme.AdaptiveInk.Line2),
			s.Shadow(s.BoxShadow{X: 0, Y: 12, Blur: 32, Spread: 0, Color: s.RGBA(0, 0, 0, 0.35)}),
			s.Opacity(0.85),
			s.ZIndex(50),
			ui.LivePose(func() s.Transform {
				p := d.dragAt.Get()
				return s.Transform{X: p.X - d.GrabX, Y: p.Y - d.GrabY}
			}),
		).Children(func() {
			ui.Text(func() string {
				_, use, i, _ := pos()
				if !use {
					return ""
				}
				return strconv.Itoa(i + 1)
			}).Style(
				s.Font(uitheme.MonoFont), s.FontSize(11.5), s.FontWeight(500),
				s.FontFeatures("tnum"), s.SingleLine(true),
				s.TextColor(uitheme.AdaptiveInk.Accent), s.Width(14),
			)
			body(pos)
			ui.Icon(uitheme.IcGrip).Style(s.FontSize(13), s.TextColor(uitheme.AdaptiveInk.Faint))
		})
	})
}
