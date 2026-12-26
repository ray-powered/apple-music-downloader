package settings

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
)

// A settingsViewport survives a trip away from Settings. A section and
// the offset into it locate the view even before all earlier editors exist.
type settingsViewport struct {
	first, last string
	offset      float32
}

// The section at end has only its heading until its body reaches the fold.
type settingsSpan struct{ start, end int }

// A burst of trackpad events before Place can pass a real edge and
// turn back. Keep the furthest points as well as the final position.
type settingsBurst struct{ y, low, high float32 }

// A settingsWindow mounts the viewport first and extends it on both sides
// without replacing any of its editors. Its absolute marker covers the
// content column so Place sees the measured heights before the frame paints.
type settingsWindow struct {
	app              View
	sc               uikit.ScrollViewport
	marker           ui.Element
	St               *ui.ScrollState
	order            map[string]int
	span             *ui.Signal[settingsSpan]
	anchor           settingsViewport
	top              float32
	passes           int
	landed, aligning bool
	missingAnchor    bool
	wheel, touched   bool
	barHidden        bool
	lastY, goal      float32
	held             settingsBurst
	crossing         bool
	pending          []*pendingGroup
}

func (a View) openSettingsWindow(sc uikit.ScrollViewport, available func() bool) *settingsWindow {
	c, f, st := ui.Current(), a.Form(), a.ScrollState("settings")
	if f.Gliding {
		// The old scroll view took its animation with it. Resume the
		// location it had reached when the page was left.
		f.Pin, f.PinSet, f.Gliding, f.glidePending = "", false, false, false
	}
	var anchor settingsViewport
	if f.PinSet {
		anchor = settingsViewport{first: f.Pin, offset: f.pinOff}
		if anchor.atStart() && ui.Untrack(st.Y) > 0 {
			// An explicit Status link supersedes TrackScroll's saved Y.
			a.ScrollSeen()["settings"] = 0
			st.ScrollTo(0, 0)
		}
	} else if ui.Untrack(st.Y) > 0 {
		anchor = f.resume
	}
	// A permanently visible thumb needs the true extent on the first frame.
	stage := a.PageMotion() && !a.ScrollbarsAlways() && ui.Untrack(available)
	order := make(map[string]int)
	for _, group := range SettingsNav {
		for _, p := range group.Pages {
			if a.ShowSettingsPage(p) {
				order[p.Id] = len(order)
			}
		}
	}
	start, ok := order[anchor.first]
	if !ok {
		return nil
	}
	initial := settingsSpan{end: len(order)}
	if stage {
		if anchor.atStart() {
			// Start with just the Status board on frame 1 so the initial mount
			// fits comfortably inside a 120Hz budget; Place extends only if the
			// board does not already fill the viewport.
			_ = c
			initial.end = min(1, len(order))
		} else {
			// Start with just the requested viewport. Place adds any
			// earlier sections that are visible above a short last page.
			initial = settingsSpan{start: start, end: max(start, order[anchor.last]) + 1}
		}
	}
	m := &settingsWindow{app: a, sc: sc, St: st, anchor: anchor, order: order, span: ui.NewSignal(initial)}
	sc.OnScroll(m.scroll)
	if m.complete(initial) {
		return m
	}
	f.Opening = m
	ui.OnCleanup(func() {
		if f.Opening == m {
			f.Opening = nil
		}
	})
	if !anchor.atStart() {
		// Offset and content changes must cancel before snapping to pixels.
		// Don't flash a moving thumb when the index reveals a deep link.
		sc.FractionalScroll()
		m.setBarHidden(true)
	}
	first := true
	ui.OnFrame(func(ui.Frame) bool {
		// OnFrame also runs on the frame that builds the page.
		if first {
			first = false
			return true
		}
		if !available() {
			m.revealGroups(true)
			m.span.Set(settingsSpan{end: len(order)})
			m.setBarHidden(false)
			return false
		}
		m.passes = 0
		return m.extend()
	})
	return m
}

func (v settingsViewport) atStart() bool               { return v.first == "" && v.offset == 0 }
func (m *settingsWindow) complete(r settingsSpan) bool { return r.start == 0 && r.end == len(m.order) }

// Scrollbars invalidates paint and hover even for an unchanged setting.
func (m *settingsWindow) setBarHidden(hidden bool) {
	if m.barHidden != hidden {
		m.barHidden = hidden
		m.sc.Scrollbars(!hidden)
	}
}

// ScrollState still reports the last frame. Read the live offset to
// include earlier input in this one, including a scroll bar drag.
func (m *settingsWindow) liveY() float32 {
	return m.sc.LayoutBounds().Y + SettingsPinRoom - m.marker.LayoutBounds().Y
}

func (m *settingsWindow) clearInput() {
	m.held, m.crossing, m.wheel = settingsBurst{}, false, false
}

// Pass regular input to MyGo. For a gesture that would hit an artificial
// edge, retain its destination until Place measures enough of the form.
// Consecutive wheel notches accumulate. Reversing cancels their momentum.
func (m *settingsWindow) scroll(ev ui.ScrollEvent) bool {
	f := m.app.Form()
	if ev.DY == 0 || ev.Mods&ui.Shift != 0 && ev.DX == 0 {
		return false
	}
	if ev.Momentum && f.Gliding {
		return true
	}
	if f.PinSet && !f.Gliding && !m.St.Scrolling() && !m.crossing && m.marker.Valid() {
		r, live := m.span.Peek(), m.liveY()
		if ev.DY < 0 && live <= 0.5 && r.start == 0 || ev.DY > 0 && live >= m.St.MaxY()-0.5 && r.end >= len(m.order) && len(m.pending) == 0 {
			if f.Opening != m {
				m.setBarHidden(false)
			}
			return false
		}
	}
	f.PinSet, f.Gliding, f.glidePending = false, false, false
	// A gesture can arrive after Place cleared opening but before the
	// next OnFrame restores the bar. Enable it before MyGo scrolls.
	m.setBarHidden(false)
	if f.Opening != m {
		return false
	}
	m.touched = true
	r := m.span.Peek()
	live := m.liveY()
	if m.crossing && live != m.lastY {
		m.clearInput()
	}
	y := live
	held := m.held != (settingsBurst{})
	if held {
		y = m.held.y
	}
	next := y + ev.DY
	if !ev.Precise && m.wheel && (m.goal-y)*ev.DY > 0 {
		next = m.goal + ev.DY
	}
	active := m.wheel && m.St.Scrolling()
	turning := m.wheel && (m.goal-y)*ev.DY < 0
	m.wheel, m.lastY, m.goal = !ev.Precise, -1, next
	m.crossing = held || next < 0 && r.start > 0 || next > m.St.MaxY() && r.end < len(m.order)
	if m.crossing {
		m.lastY = live
		if ev.Precise {
			m.held = settingsBurst{next, min(m.held.low, next), max(m.held.high, next)}
		}
	}
	if ev.Precise || turning && (m.crossing || active) {
		// Stop the old notch before MyGo advances it. A native wheel
		// glide does not appear in ScrollState.Scrolling.
		m.sc.ScrollTo(0, live)
	}
	if active && m.wheel && !m.crossing {
		m.St.ScrollTo(0, next, settingsWheel)
		return true
	}
	return m.crossing
}

// A whole section's editors and text measurements can exceed a 120Hz frame
// budget on both Native and Web. Split only the section being appended beyond
// an already filled viewport. Never defer a deep link or a scroll.
func (m *settingsWindow) canStageGroup(id string) bool {
	if m == nil || m.touched || m.app.Form().Gliding {
		return false
	}
	r := m.span.Peek()
	if m.complete(r) || r.end != m.order[id]+1 {
		return false
	}
	// During initial landing from Status, allow below-the-fold secondary groups
	// in appended sections to defer; Place (lines 395-400) synchronously reveals
	// any group whose placeholder lands inside the viewport.
	if !m.landed && (!m.anchor.atStart() || m.order[id] == 0) {
		return false
	}
	return true
}

type pendingGroup struct {
	ready *ui.Signal[bool]
	slot  ui.Element
}

// Each group is mounted once and keeps its controls, focus and draft.
func (m *settingsWindow) AfterGroup(id string, build func()) {
	if !m.canStageGroup(id) {
		build()
		return
	}
	g := &pendingGroup{ready: ui.NewSignal(false)}
	m.pending = append(m.pending, g)
	ui.Show(g.ready.Get, build, func() {
		g.slot = ui.Box().Style(style.Height(1))
	})
}

func (m *settingsWindow) revealGroups(all bool) {
	for len(m.pending) > 0 {
		m.pending[0].ready.Set(true)
		m.pending = m.pending[1:]
		if !all {
			return
		}
	}
}

func (m *settingsWindow) extend() bool {
	f, r := m.app.Form(), m.span.Peek()
	if len(m.pending) > 0 {
		direct := m.touched || f.Gliding || f.PinSet && f.Pin != m.anchor.first
		m.revealGroups(direct)
		if !direct {
			return true
		}
	}
	if m.complete(r) {
		// Restore the bar after Place's last anchor correction has
		// committed. Otherwise a finished glide flashes a stationary thumb.
		m.setBarHidden(false)
		if f.Opening == m {
			f.Opening = nil
		}
		return false
	}
	// OnFrame runs before MyGo advances animations. A new position
	// means a direct input (e.g. a thumb drag) took over the scroll.
	if f.PinSet || m.crossing && m.lastY != m.liveY() {
		m.clearInput()
	}
	if f.Gliding {
		m.touched = true
		// The growing range would drive the thumb backwards. A real
		// wheel or trackpad gesture still enables it immediately in scroll.
		m.setBarHidden(true)
	}
	// ScrollTo would cancel a wheel notch, so keep the origin still
	// during a glide within the measured span. The far end may grow.
	m.wheel = m.wheel && (m.crossing || m.St.Scrolling() || r.start > 0 && m.lastY != m.St.Y())
	m.lastY = m.St.Y()
	switch {
	case m.crossing:
		if r.start > 0 && (m.held.low < 0 || m.goal < 0) {
			r.start--
		} else {
			r.end++
		}
	case m.wheel || f.Gliding && r.start > 0 && m.order[f.Pin] >= r.start:
		if r.end == len(m.order) {
			return true
		}
		r.end++
	case r.start > 0 && (!f.PinSet || m.order[f.Pin] < r.end):
		r.start--
		// A simultaneous collapse can cancel the added height. Even if
		// the column stays the same size, the anchor has moved in it.
		m.marker.Relayout()
	default:
		r.end++
		if f.Gliding {
			r.end = min(r.end+1, len(m.order))
		}
	}
	m.span.Set(r)
	return true
}

// Match the duration of a MyGo wheel notch across an unmeasured edge.
var settingsWheel = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut}

func (m *settingsWindow) mount(p SettingsPage, body func()) {
	i := m.order[p.Id]
	if m.complete(m.span.Peek()) || i == 0 && m.anchor.first == "" {
		m.app.settingsSection(p, body)
		return
	}
	in := func() bool { r := m.span.Get(); return i >= r.start && i <= r.end }
	ui.Show(in, func() {
		m.app.settingsSection(p, func() {
			ui.Show(func() bool { return i < m.span.Get().end }, body, func() { ui.Box().Style(style.Height(1)) })
		})
	})
}

func (*settingsWindow) ContentSize() (float32, float32) { return 1, 1 }

func (m *settingsWindow) Place(_, h float32) {
	f := m.app.Form()
	if m.landed && f.Opening != m {
		// Late status can resize a section above a settled pin. Apply the
		// correction before painting. followSections runs one frame later.
		if !f.PinSet || f.Gliding || f.PinPending || f.PinY < 0 || m.St.Scrolling() {
			return
		}
		area, here := m.sc.LayoutBounds(), m.marker.LayoutBounds()
		if math.Abs(float64(area.Y+SettingsPinRoom-here.Y-f.PinY)) > .5 {
			return
		}
		if target := f.SecEls[f.Pin]; target.Valid() {
			maxY := max(0, h+SettingsPinRoom+settingsBottomRoom-area.H)
			y := max(0, min(target.LayoutBounds().Y-here.Y+f.pinOff, maxY))
			if math.Abs(float64(y-f.PinY)) > .5 {
				m.St.ScrollTo(0, y)
				f.PinY, f.pinMax, f.PinPending = y, maxY, true
			}
		}
		return
	}
	target := f.SecEls[m.anchor.first]
	if m.missingAnchor && target.Valid() {
		// Backend sections just reappeared. A gesture or a new selection
		// in the meantime supersedes the old, unavailable deep link.
		m.missingAnchor = false
		m.anchor = f.resume
		if f.PinSet {
			m.anchor = settingsViewport{first: f.Pin, offset: f.pinOff}
		}
		target = f.SecEls[m.anchor.first]
	}
	if !target.Valid() {
		m.missingAnchor = true
		f.Opening = nil
		m.setBarHidden(false)
		return
	}
	area, here := m.sc.LayoutBounds(), m.marker.LayoutBounds()
	top := target.LayoutBounds().Y - here.Y
	viewY := area.Y + SettingsPinRoom - here.Y
	y := viewY + top - m.top
	pinned := f.PinSet && f.Pin == m.anchor.first && !f.Gliding
	if pinned {
		y = top + f.pinOff
	} else if !m.landed {
		y = top + m.anchor.offset
	}
	maxY := max(0, h+SettingsPinRoom+settingsBottomRoom-area.H)
	r := m.span.Peek()
	dest, low, high := y, y, y
	if m.crossing {
		offset := top - m.top
		if m.held != (settingsBurst{}) {
			low, high = m.held.low+offset, m.held.high+offset
			// Discard only the overshoot at a real edge. A following
			// wheel notch starts at the fingers' clamped position.
			if r.start == 0 && low < 0 {
				offset -= low
			} else if r.end == len(m.order) && high > maxY {
				offset -= high - maxY
			}
			y = m.held.y + offset
		}
		dest = m.goal + offset
	}
	// Replacing a field group can remove its marker. Revealing a dead
	// group would not schedule the next layout to fill a short page.
	for len(m.pending) > 0 && !m.pending[0].slot.Valid() {
		m.pending = m.pending[1:]
	}
	// Replacing a skeleton may append new editors above older markers.
	// Reveal only the visible group so later groups pushed below the fold
	// stay deferred until the following frame.
	for i, g := range m.pending {
		if g.slot.Valid() && g.slot.LayoutBounds().Y < area.Y+area.H+1+max(0, dest-viewY) {
			g.ready.Set(true)
			m.pending = append(m.pending[:i], m.pending[i+1:]...)
			return
		}
	}
	m.passes++
	// If many short sections fit, measure them in pairs. Leave room
	// for a final positioning pass even on a very tall display or
	// a single touchpad event spanning several unmeasured sections.
	bulk := (!m.landed || m.crossing) && m.passes >= 6
	short := h+SettingsPinRoom+settingsBottomRoom < area.H
	switch {
	case r.end < len(m.order) && h-1-max(high, dest)+SettingsPinRoom < area.H:
		r.end++
		if (!m.landed || pinned && !m.anchor.atStart()) && m.passes >= 3 {
			r.end = min(len(m.order), r.end+1)
		}
		if bulk {
			r.end = len(m.order)
			if short && !m.anchor.atStart() {
				r.start = 0
			}
		}
		m.span.Set(r)
		return
	case r.start > 0 && (short || m.crossing && min(low, dest) < 0):
		r.start--
		if short && (m.landed || m.passes >= 3) && r.start > 0 {
			r.start--
		}
		if bulk {
			r.start = 0
		}
		m.span.Set(r)
		return
	}

	// Inserting at both ends can require two layouts in one frame.
	// Compensate just once, after the final layout, and ignore fractional
	// rounding noise so it cannot cancel a live scroll.
	// Shrinking a list can clamp the view before the next section grows
	// it again. ScrollState still holds the last presented position.
	clamped := pinned && m.landed && m.St.Y() > viewY+.5
	if m.crossing || clamped || !m.anchor.atStart() && (!m.landed || math.Abs(float64(top-m.top)) > .01) {
		// MyGo applies deferred ScrollState requests after the first
		// four layout passes. Beyond that, position the view directly.
		late := m.passes > 4 || clamped
		if f.Gliding || m.crossing && m.wheel || late {
			if !m.aligning {
				// The parent adopts the new extent at the end of this
				// pass. Relayout only runs this marker again.
				m.aligning = true
				m.marker.Relayout()
				return
			}
			m.aligning = false
			switch {
			case m.crossing && !m.wheel:
				m.sc.ScrollTo(0, dest)
			case m.crossing:
				m.sc.ScrollTo(0, y)
				m.goal = dest
				m.St.ScrollTo(0, dest, settingsWheel)
			default:
				m.sc.ScrollTo(0, y)
				if f.Gliding {
					m.retarget(maxY, here.Y)
				}
			}
		} else {
			m.St.ScrollTo(0, dest)
		}
		if !m.touched {
			m.app.ScrollSeen()["settings"] = max(0, min(y, maxY))
		}
	}
	if !m.landed {
		y = max(0, min(y, maxY))
		if r.start > 0 {
			// A missing section above is taller than the entire top
			// fade. Preserve the measured distance to the bottom.
			y += uitheme.ScrollFade
			maxY += uitheme.ScrollFade
		}
		m.sc.Edges(y, maxY)
	}
	m.top, m.landed, m.crossing = top, true, false
	m.held = settingsBurst{}
	if m.complete(r) {
		f.Opening = nil
	}
}

// A click above the mounted span can arrive on the very next frame.
// Compensate for the inserted height now, then glide from there.
func (m *settingsWindow) retarget(maxY, contentY float32) {
	f := m.app.Form()
	var dest float32
	if el := f.SecEls[f.Pin]; el.Valid() {
		dest = min(maxY, el.LayoutBounds().Y-contentY)
	} else if m.order[f.Pin] >= m.span.Peek().end {
		dest = maxY
	}
	f.glidePending, f.glideTo = true, dest
	m.St.ScrollTo(0, dest, m.app.Slowed(SettingsGlide))
}
