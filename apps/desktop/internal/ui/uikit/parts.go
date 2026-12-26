package uikit

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/locales"
)

// Label is the design's small caps label: 11 px, uppercase, spaced out in
// Latin locales; CJK locales keep natural casing and tighter tracking.
func Label(s string) ui.Element {
	if uitheme.IsCJK() {
		return ui.Text(s).Style(StLabelCJK)
	}
	return ui.Text(strings.ToUpper(s)).Style(StLabelLatin)
}

func LabelFn(text func() string) ui.Element {
	if uitheme.IsCJK() {
		return ui.Text(text).Style(StLabelCJK)
	}
	return ui.Text(func() string { return strings.ToUpper(text()) }).Style(StLabelLatin)
}

// Mono sets an audio fact or a count in the monospace face with digits of
// one width.
func Mono(s string, size float32) ui.Element {
	return ui.Text(s).Style(MonoStyle(size))
}

// MetaStyle returns the typography attributes of metaText at size.
func MetaStyle(size float32) style.Attr {
	if uitheme.IsCJK() {
		return MetaCJKStyle(size)
	}
	return MonoStyle(size)
}

// MetaText sets short metadata or status prose with tabular digits: monospace
// in Latin locales, and the system UI face in CJK locales so glyphs render
// natively without falling back out of JetBrains Mono.
func MetaText(s string, size float32) ui.Element {
	return ui.Text(s).Style(MetaStyle(size))
}

// DisplayStyle returns the typography attributes of display at size.
func DisplayStyle(size float32) style.Attr {
	return uitheme.DisplayTextStyle(size, uitheme.IsCJK())
}

// Display is a big title in the system font's heaviest weight, tracked tight
// in Latin locales and neutral for CJK locales or CJK text so glyphs do not crowd.
func Display(s string, size float32) ui.Element {
	return ui.Text(s).Style(uitheme.DisplayStyleFor(s, size))
}

// displaySpanStyle returns the span style used by displaySpan and titleWidth.
func displaySpanStyle(size float32, cjk bool) style.Attr {
	if cjk {
		return style.Of(style.FontSize(size), style.FontWeight(700))
	}
	return style.Of(style.FontSize(size), style.FontWeight(800), style.LetterSpacing(-0.02*size))
}

// DisplaySpan is s set as display sets it, to measure.
func DisplaySpan(s string, size float32) ui.Span {
	return ui.Span{Text: s, Style: displaySpanStyle(size, locales.IsCJK(locales.Current()) || uitheme.HasCJK(s))}
}

// BigValue is a big number with its small unit after it, on one baseline.
func BigValue(value, unit string, size float32) ui.Element {
	return ui.Row().Style(style.Align(style.Baseline), style.Gap(3)).Children(func() {
		Display(value, size).Style(style.SingleLine(true))
		if unit != "" {
			ui.Text(unit).Style(style.FontSize(size*0.44), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
		}
	})
}

// pillKind colors a status pill.
type pillKind int

const (
	PillRun pillKind = iota
	PillOK
	PillBad
	PillWait
	PillWarn
)

// Pill is a status: icon, word and color together, never color alone. Its
// corners are a tag's (radiusInner), as every label's in the app.
func Pill(kind pillKind, ic *ui.SVG, text string) ui.Element {
	bg, fg := uitheme.AdaptiveInk.AccentSoft, uitheme.AdaptiveInk.Accent
	switch kind {
	case PillOK:
		bg, fg = uitheme.AdaptiveInk.OKSoft, uitheme.AdaptiveInk.OK
	case PillBad:
		bg, fg = uitheme.AdaptiveInk.BadSoft, uitheme.AdaptiveInk.Bad
	case PillWait:
		bg, fg = uitheme.AdaptiveInk.Track, uitheme.AdaptiveInk.Muted
	case PillWarn:
		bg, fg = uitheme.AdaptiveInk.WarnSoft, uitheme.AdaptiveInk.Warn
	}
	return ui.Row().Style(stPillBase, style.Background(bg)).Children(func() {
		if ic != nil {
			ui.Icon(ic).Style(style.FontSize(11), style.TextColor(fg))
		}
		ui.Text(text).Style(StPillText, style.TextColor(fg))
	})
}

// tag is the small outlined label of an audio fact; hi gives Hi-Res its
// gold.
func tag(s string, hi bool, fg style.Color) ui.Element {
	gold := float32(0)
	if hi {
		gold = 1
	}
	el, ink := TagBox(gold, fg)
	el.Children(func() { TagText(s, ink) })
	return el
}

// TagFn is tag whose non-gilt outline and ink track a reactive color fg.
func TagFn(s string, hi bool, fg func() style.Color) ui.Element {
	if hi {
		return tag(s, true, style.Color{})
	}
	col := func() style.Color {
		c := fg()
		if c.A == 0 {
			return uitheme.AdaptiveInk.Muted
		}
		return c
	}
	el := ui.Row().Style(
		StTagBase,
		style.BorderWidth(1),
		style.BorderColor(func() style.Color { return col().Alpha(0.3) }),
	)
	el.Children(func() {
		ui.Text(s).Style(TagTextStyle(), style.SingleLine(true), style.TextColor(col))
	})
	return el
}

// WarnTag is a compact amber warning pill matching tag's height for source
// integrity notices such as Apple Music ALAC escape-frame damage.
func WarnTag(s string) ui.Element {
	el := ui.Row().Style(stWarnTag)
	el.Children(func() {
		TagText(s, uitheme.AdaptiveInk.Warn)
	})
	return el
}

// The stationary tag and its moving copy share one gradient and outline.
func TagSurface(gold float32, fg style.Color) style.Attr {
	var attrs []style.Attr
	if gold > 0 {
		attrs = append(attrs, ui.GradientFill(ui.LinearGradient{
			From: style.Hex("#c9b27a").Alpha(gold), To: style.Hex("#e9d7a6").Alpha(gold), Angle: 90,
		}))
	}
	if gold < 1 {
		attrs = append(attrs, style.BorderWidth(1), style.BorderColor(fg.Alpha(0.3*(1-gold))))
	}
	return style.Of(attrs...)
}

// TagBox is a tag's box, outlined in fg (Muted for none), gilt as gold
// says, from 0 to 1, as the album page's flight turns one tag into
// another; ink is the color its text takes.
func TagBox(gold float32, fg style.Color) (el ui.Element, ink style.Color) {
	if fg.A == 0 {
		fg = uitheme.AdaptiveInk.Muted
	}
	el = ui.Row().Style(StTagBase, TagSurface(gold, fg))
	if gold >= 1 {
		return el, style.Hex("#2a2210")
	}
	return el, fg
}

// TagTextStyle returns the typography attributes shared by tagText, tagFn,
// tagMorph, and tag width measurement, including OpenType tabular numerals
// ("tnum") so proportional system UI fonts (e.g. SF Pro on macOS, Adwaita Sans
// on Linux) render and measure identical digit advances.
func TagTextStyle() style.Attr {
	if !uitheme.IsCJK() {
		return stTagTextMono
	}
	return stTagTextCJK
}

// TagText is what a tag says, in ink.
func TagText(s string, ink style.Color) ui.Element {
	return ui.Text(s).Style(TagTextStyle(), style.SingleLine(true), style.TextColor(ink))
}

// TagSpan is s set as tagText sets it, to measure.
func TagSpan(s string) ui.Span {
	return ui.Span{Text: s, Style: TagTextStyle()}
}

// TagTextWidth measures s with the exact typography of tagText. Passing
// tagTextStyle as ShapeRichText's base style (with an unstyled span) preserves
// both KeepSpaces and FontFeatures("tnum"), which ui.Span.Style alone drops.
func TagTextWidth(s string) float32 {
	if s == "" {
		return 0
	}
	return ui.ShapeRichText([]ui.Span{{Text: s}}, TagTextStyle(), 0).Width
}

// Chip is the Mole card's small tag at the right of a heading.
func Chip(s string, fg style.Color) ui.Element {
	if fg.A == 0 {
		fg = uitheme.AdaptiveInk.Muted
	}
	return ui.Row().Style(stChipBase).Children(func() {
		MetaText(s, 11).Style(style.FontWeight(600), style.TextColor(fg), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
	})
}

// ChipF is chip formatted reactively via ui.Textf so numeric counters update
// in place without rebuilding the chip element.
func ChipF(fg style.Color, format string, args ...any) ui.Element {
	if fg.A == 0 {
		fg = uitheme.AdaptiveInk.Muted
	}
	return ui.Row().Style(stChipBase).Children(func() {
		ui.Textf(format, args...).Style(MetaStyle(11), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
	})
}

// ButtonKind styles a button.
type ButtonKind int

const (
	ButtonPlain ButtonKind = iota
	ButtonPrimary
	ButtonGhost
	// ButtonPill is Mole's big white pill, the one action of a bar.
	ButtonPill
	// ButtonOnArt sits on an album-colored hero: translucent white.
	ButtonOnArt
)

// Button is the design's button; attach an action with .OnClick.
func Button(kind ButtonKind, text string, ic *ui.SVG) ui.Element {
	return ButtonOff(kind, text, ic, false)
}

// ButtonOff is button, disabled when off.
func ButtonOff(kind ButtonKind, text string, ic *ui.SVG, off bool) ui.Element {
	return ButtonRoom(kind, text, text, ic, off)
}

// ButtonRoom is buttonOff for a button whose words change, "Log in" and
// "Logging in…": it keeps the room of room, the widest of them, so the
// words changing moves neither the button's edges nor what sits beside it.
func ButtonRoom(kind ButtonKind, text, room string, ic *ui.SVG, off bool) ui.Element {
	return ButtonRooms(kind, text, ic, off, room)
}

// ButtonRooms is buttonOff whose label keeps the width of the widest string
// among text and every candidate in rooms. Passing all states (e.g. idle and
// busy) guarantees symmetric width regardless of which state is wider in a
// given locale.
func ButtonRooms(kind ButtonKind, text string, ic *ui.SVG, off bool, rooms ...string) ui.Element {
	c := ui.Current()
	var btnStyle style.Attr
	fg := uitheme.AdaptiveInk.Fg
	switch kind {
	case ButtonPrimary:
		btnStyle = stBtnPrimary
		fg = uitheme.AdaptiveInk.AccentInk
	case ButtonGhost:
		btnStyle = StBtnGhost
		fg = uitheme.AdaptiveInk.Muted
	case ButtonPill:
		btnStyle = stBtnPill
		fg = uitheme.AdaptiveInk.PillInk
	case ButtonOnArt:
		btnStyle = stBtnOnArt
	default:
		btnStyle = stBtnPlain
	}
	b := ui.ButtonBase().Disabled(off).Style(btnStyle)
	if kind == ButtonGhost {
		b.Group()
	}
	b.Children(func() {
		if ic != nil {
			if kind == ButtonGhost {
				ui.Icon(ic).Style(style.FontSize(14), StGhostChildInk)
			} else if kind == ButtonPrimary {
				ui.Icon(ic).Style(style.FontSize(14), style.TextColor(fg), style.Disabled(style.TextColor(uitheme.AdaptiveInk.PrimaryDisabledInk)))
			} else {
				ui.Icon(ic).Style(style.FontSize(14), style.TextColor(fg))
			}
		}
		if text != "" {
			w := 500
			if kind == ButtonPrimary || kind == ButtonPill {
				w = 650
			}
			size := float32(12.5)
			if kind == ButtonPill {
				size = 14
			}
			colAttr := style.TextColor(fg)
			if kind == ButtonGhost {
				colAttr = StGhostChildInk
			} else if kind == ButtonPrimary {
				colAttr = style.Of(style.TextColor(fg), style.Disabled(style.TextColor(uitheme.AdaptiveInk.PrimaryDisabledInk)))
			}
			needRoom := false
			for _, r := range rooms {
				if r != "" && r != text {
					needRoom = true
					break
				}
			}
			if !needRoom {
				ui.Text(text).Style(style.FontSize(size), style.FontWeight(style.Weight(w)), colAttr, style.SingleLine(true))
				return
			}
			fontStyle := style.Of(style.FontSize(size), style.FontWeight(style.Weight(w)), style.SingleLine(true))
			// A locale change can replace a fallback font after the button
			// mounts. Keep the reserved width in sync with the visible label.
			reserve := func() float32 {
				_ = c.Locale()
				minW := c.ShapeText(text, fontStyle, 0).Width
				for _, r := range rooms {
					if r != "" && r != text {
						minW = max(minW, c.ShapeText(r, fontStyle, 0).Width)
					}
				}
				return minW
			}
			ui.Text(text).Style(fontStyle, colAttr, style.TextAlign(style.Center), style.MinWidth(reserve))
		}
	})
	return b
}

// Segmented is the design's segmented control, every switch between
// options in the app: a capsule track whose chosen segment is filled, as
// the search's tabs. colors may tint a segment's label, as Failed in red.
func Segmented(key string, selected *ui.Signal[int], labels []string, colors map[int]style.Color) (track, active ui.Element) {
	return segmentedRoom(key, selected, labels, labels, colors)
}

// segmentedRoom is segmented for labels that carry a number: each segment
// keeps the room of its room label, the widest the label gets, in tabular
// digits, so a count changing moves neither the other segments nor the
// track's edge.
func segmentedRoom(key string, selected *ui.Signal[int], labels, room []string, colors map[int]style.Color) (track, active ui.Element) {
	return SegmentedTips(key, selected, labels, room, colors, nil)
}

// ScrollXStrip wraps wide horizontal pill/tab groups in a horizontal scroll
// container with an invisible scrollbar so narrow viewports never clip or
// overflow sibling toolbars.
func ScrollXStrip(key string, children func()) ui.Element {
	sc := ui.Box().Key(key).Style(
		style.Overflow(style.ScrollX),
		style.MinWidth(0),
		style.Shrink(1),
	).ScrollbarStyle(ui.ScrollbarStyle{Thumb: style.Transparent, ThumbWidth: 0})
	sc.Children(children)
	return sc
}

// SegmentedTips is segmentedRoom with a tooltip on each segment that has
// one in tips.
// It returns the track and the currently selected segment.
func SegmentedTips(key string, selected *ui.Signal[int], labels, room []string, colors map[int]style.Color, tips []string) (track, active ui.Element) {
	return SegmentedWithMotion(key, selected, labels, room, colors, tips, SegmentSlide)
}

func SegmentedWithMotion(key string, selected *ui.Signal[int], labels, room []string, colors map[int]style.Color, tips []string, motion ui.Animation) (track, active ui.Element) {
	labelFns := make([]func() string, len(labels))
	roomFns := make([]func() string, len(labels))
	for i, l := range labels {
		s := l
		labelFns[i] = func() string { return s }
		if i < len(room) && room[i] != l && room[i] != "" {
			r := room[i]
			roomFns[i] = func() string { return r }
		}
	}
	var colorFn func(int) style.Color
	if len(colors) > 0 {
		colorFn = func(i int) style.Color { return colors[i] }
	}
	return segmentedTipsFn(key, selected, labelFns, roomFns, colorFn, tips, motion)
}

var SegmentLabel = style.Of(style.FontSize(13.5), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true))

// SegmentedRoomFn is segmentedRoom whose segment labels, room sizers, and tint
// colors update reactively in place without remounting the track or
// interrupting its pill slide animation.
func SegmentedRoomFn(key string, selected *ui.Signal[int], labels, room []func() string, colors func(int) style.Color) (track, active ui.Element) {
	return segmentedTipsFn(key, selected, labels, room, colors, nil, SegmentSlide)
}

func segmentedTipsFn(key string, selected *ui.Signal[int], labels, room []func() string, colors func(int) style.Color, tips []string, motion ui.Animation) (track, active ui.Element) {
	track, segs := BuildSegments(key, selected, labels, room, colors, tips, motion)
	if i := selected.Peek(); i >= 0 && i < len(segs) {
		active = segs[i]
	}
	return track, active
}

func BuildSegments(key string, selected *ui.Signal[int], labels, room []func() string, colors func(int) style.Color, tips []string, motion ui.Animation) (ui.Element, []ui.Element) {
	parts := ui.SegmentedBase(selected)
	track := parts.Group.Key(key).Style(
		style.Height(func() style.Length {
			if PhoneLayout() {
				return style.Px(38)
			}
			return style.Px(GroupRow)
		}),
		style.Padding(3), style.Gap(4),
		style.Radius(uitheme.RadiusFull), style.Background(uitheme.AdaptiveInk.Wash), style.Align(style.Center),
	)
	segs := make([]ui.Element, len(labels))
	still := SegmentSelection(track, selected, segs, labels, motion)

	selIdx := ui.NewSelector(selected)
	track.Children(func() {
		for i, lFn := range labels {
			idx := i
			labelFn := lFn
			isSel := func() bool { return selIdx.Is(idx) }
			seg := parts.Segment().Style(
				style.Height(func() style.Length {
					if PhoneLayout() {
						return style.Px(32)
					}
					return style.Px(GroupRow - 6)
				}),
				style.Padding(0, 12), style.Radius(uitheme.RadiusFull),
				style.Align(style.Center), StPointerCursor,
				style.When(func() bool { return isSel() && still() }, style.Background(uitheme.AdaptiveInk.Pill)),
				style.When(func() bool { return !isSel() }, style.Hover(style.Background(uitheme.AdaptiveInk.Track))),
			)
			segs[idx] = seg
			if idx < len(tips) && tips[idx] != "" {
				seg.Tooltip(tips[idx])
			}
			targetInk := func() style.Color {
				if isSel() && still() {
					return uitheme.AdaptiveInk.PillInk
				}
				if colors != nil {
					if col := colors(idx); col.A > 0 {
						return col
					}
				}
				return uitheme.AdaptiveInk.Muted
			}
			// Each segment keeps the width of its widest label.
			seg.Children(func() {
				if idx >= len(room) || room[idx] == nil {
					ui.Text(labelFn).Style(SegmentLabel, style.TextColor(targetInk))
					return
				}
				roomFn := room[idx]
				ui.Box().Children(func() {
					ui.Text(roomFn).AccessHidden(true).Style(SegmentLabel, style.Invisible(true))
					ui.Text(labelFn).Style(SegmentLabel, style.TextColor(targetInk), style.TextAlign(style.Center), style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0))
				})
			})
		}
	})

	return track, segs
}

func Pick[T any](cond bool, t, f T) T {
	if cond {
		return t
	}
	return f
}

// paintHoverBg styles an element's resting, hover, and pressed fills using
// MyGo 1.0 state attributes.
func paintHoverBg(el ui.Element, rest, hover, down style.Color, radius float32) {
	attrs := []style.Attr{style.Radius(radius)}
	if rest.A > 0 {
		attrs = append(attrs, style.Background(rest))
	}
	if hover.A > 0 && hover != rest {
		attrs = append(attrs, style.Hover(style.Background(hover)))
	}
	if down.A > 0 {
		attrs = append(attrs, style.Pressed(style.Background(down)))
	}
	el.Style(attrs...)
}

const SwitchWidth = 34

// Toggle is a switch in the design's look.
func Toggle(key string, on *ui.Signal[bool], name string) ui.Element {
	c := ui.Current()
	phase := ui.NewAnimated(Pick[float32](on.Peek(), 1, 0), ControlSlide)
	ui.Watch(on.Get, func(next, _ bool) {
		phase.Animate(Pick[float32](next, 1, 0), ControlMotion(c, "Switch", ControlSlide))
	})
	sw := ui.SwitchBase(on).Key(key).Label(name).Style(
		style.Width(SwitchWidth), style.Height(20), style.Radius(uitheme.RadiusFull),
		StPointerCursor,
	)
	ui.Effect(func() {
		_ = phase.Get()
		sw.Repaint()
	})
	sw.Draw(func(p *ui.Painter, r ui.Rect) {
		t := phase.Peek()
		th := p.Theme()
		p.Fill(r, th.Resolve(uitheme.AdaptiveInk.Track).Mix(th.Resolve(uitheme.AdaptiveInk.Accent), t), uitheme.RadiusFull)
		// The colored rail fills under a stretching bead, never moving
		// the switch's hit box or arranging the settings row.
		left, right := LiquidSpan(2, 18, 16, 32, t, 14)
		p.Fill(ui.Rect{X: r.X + left, Y: r.Y + 2, W: right - left, H: 16}, style.RGB(255, 255, 255), uitheme.RadiusFull)
	})
	return sw
}

// MoreIconButton renders the standard trailing overflow menu button using
// engine-level Group + GroupHover (0 Go bindings on hover).
func MoreIconButton(key string, menu func(*ui.Menu)) ui.Element {
	more := ui.ButtonBase().Key(key).Style(stMoreBtn).Group()
	more.PopoverMenuButton(menu)
	more.Children(func() {
		ui.Icon(uitheme.IcMore).Style(stMoreIcon)
	})
	return more
}

// Card is the Mole card: large radius, no border.
func Card() ui.Element {
	return ui.Column().Style(stCard)
}

func ArtButtonFn(text string, bg, fg func() style.Color) ui.Element {
	b := ui.ButtonBase().Style(stArtBtnBase, style.Background(bg))
	b.Children(func() {
		ui.Text(text).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
	})
	return b
}

// StyleSelectItem styles a SelectBase popup option so focus (Accent +
// AccentInk) always wins over the checked fill (Raise + Fg); MyGo applies
// style.Checked after style.Focused, which would otherwise paint Raise behind
// AccentInk text when the currently selected option is focused.
func StyleSelectItem(item ui.Element, label string, checked func() bool) {
	item.Style(
		style.Height(func() style.Length {
			if PhoneLayout() {
				return style.Px(42)
			}
			return style.Px(28)
		}),
		style.Padding(0, 10, 0, 10),
		style.Radius(uitheme.RadiusControl), style.Align(style.Center),
		StPointerCursor,
		style.Background(func() style.Color {
			if item.Focused() {
				return uitheme.AdaptiveInk.Accent
			}
			if checked() {
				return uitheme.AdaptiveInk.Raise
			}
			return style.Color{}
		}),
	)
	item.Children(func() {
		ui.Text(label).Style(
			style.FontSize(12.5),
			style.TextColor(func() style.Color {
				if item.Focused() {
					return uitheme.AdaptiveInk.AccentInk
				}
				return uitheme.AdaptiveInk.Fg
			}),
			style.SingleLine(true),
		)
	})
}
