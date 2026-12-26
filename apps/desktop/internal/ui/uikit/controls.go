package uikit

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
)

// A settings section can mix ordinary rows, a table or a custom editor.
// Give them the same surface. Keep dividers inside the content inset.
func SettingsCard() ui.Element {
	return Card().Style(style.Radius(uitheme.RadiusTile), style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line))
}

func SettingsGroupCard(key string) ui.Element {
	return SettingsCard().Key(key).Style(style.Padding(4, uitheme.PadCard), style.Gap(0))
}

func SettingsGroup(key string, rows func()) {
	SettingsGroupCard(key).Children(func() {
		SettingsRows(rows)
	})
}

const SettingsChildInset = 22

func SettingsChildRows(visible func() bool, reveal style.Attr, rows func()) {
	ui.Show(visible, func() {
		ui.Column().Style(style.PaddingLeft(SettingsChildInset), reveal).Children(func() {
			SettingsChildGuide()
			SettingsRows(rows)
		})
	})
}

func SettingsChildGuide() {
	ui.Box().Style(style.Position(style.Absolute), style.Left(4), style.Top(13), style.Bottom(24), style.Width(10),
		style.BorderWidth(0, 0, 1, 1), style.BorderColor(uitheme.AdaptiveInk.Line2), style.Radius(0, 0, 0, 4))
	ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(uitheme.AdaptiveInk.Line))
}

func ChildLabel() style.Attr {
	return style.Of(style.FontSize(13), style.FontWeight(500), style.TextColor(uitheme.AdaptiveInk.Muted))
}

func SettingsRows(rows func()) {
	ui.Column().Style(style.Gap(1)).Dividers(style.Rule{Width: 1, Color: uitheme.AdaptiveInk.Line}).Children(rows)
}

func SettingsHeading(title string) ui.Element {
	return ui.Text(title).Role(ui.RoleHeading).Level(2).Style(
		style.FontSize(13), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Fg),
		style.SingleLine(true), style.Ellipsis("…"))
}

const (
	SettingsRowHeight     = 48
	SettingsHelpHeight    = 58
	SettingsChoiceWidth   = 192
	settingsStackWidth    = 510
	settingsWrapHelpWidth = 680
)

// The toolkit already dims disabled controls. Dim just their labels here
// so tracks, thumbs and selected values stay legible.
func SettingsLabelOpacity(disabled func() bool) style.Attr {
	return ui.LiveOpacity(func() float32 {
		if disabled() {
			return 0.6
		}
		return 1
	})
}

func PhoneLayout() bool {
	if c := ui.Current(); c != nil {
		return LayoutModeFor(c.Size().Get().Width) == LayoutPhone
	}
	return false
}

// currentSettingsWidth reports the active Settings content width when mounted
// on ScreenSettings, or the standalone test viewport width otherwise. Returns
// 0 on non-Settings screens so modals elsewhere keep their own breakpoints.
func currentSettingsWidth() float32 {
	c := ui.Current()
	if c == nil {
		return 0
	}
	if a := windowApp(c); a != nil {
		return a.SettingsContentWidth()
	}
	w := c.Size().Get().Width
	if w <= 0 {
		return 0
	}
	if LayoutModeFor(w) == LayoutPhone {
		return max(0, w-2*MobileSettingsPadX)
	}
	return w
}

// SettingsRowStacked reports when a Settings row's content width is too tight
// for side-by-side labels and wide trailing controls (phone, narrow tablet,
// zoomed min desktop), stacking Title -> Help -> Control instead.
func SettingsRowStacked() bool {
	if PhoneLayout() {
		return true
	}
	w := currentSettingsWidth()
	return w > 0 && w < settingsStackWidth
}

// SettingsHelpWraps reports when Settings help copy should wrap instead of
// silently ellipsizing (narrow/tablet/compact desktop; 1280 stays single-line).
func SettingsHelpWraps() bool {
	if PhoneLayout() {
		return true
	}
	w := currentSettingsWidth()
	return w > 0 && w < settingsWrapHelpWidth
}

func SettingsRowLabelColStyle() style.Attr {
	return style.Dynamic(func() style.Attr {
		if SettingsRowStacked() {
			return style.Of(style.Grow(0), style.Shrink(0), style.Width(style.Fill))
		}
		return style.Of(style.Grow(1), style.Shrink(1))
	})
}

func SettingsRowTitleStyle() style.Attr {
	return style.Of(
		style.FontSize(13), style.FontWeight(600), style.Shrink(1), style.MinWidth(0),
		style.Dynamic(func() style.Attr {
			if SettingsRowStacked() {
				return style.Of(style.SingleLine(false), style.LineHeight(1.3))
			}
			return style.Of(style.SingleLine(true), style.Ellipsis("…"))
		}),
	)
}

func SettingsHelpTextStyle() style.Attr {
	return style.Dynamic(func() style.Attr {
		if SettingsHelpWraps() {
			return style.Of(style.SingleLine(false), style.LineHeight(1.4))
		}
		return style.Of(style.SingleLine(true), style.Ellipsis("…"))
	})
}

func SettingsHelp(help func() string) ui.Element {
	return ui.Text(help).TooltipTruncated().Style(
		style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), SettingsHelpTextStyle(),
	)
}

// Reserve the help line even when its contents depend on device, browser
// permission or playback state. The trailing control stays in the same slot.
// On narrow/tablet widths, non-toggle rows stack title/help above the control.
func SettingsRow(title string, help func() string, control func()) ui.Element {
	height := float32(SettingsRowHeight)
	if help != nil {
		height = SettingsHelpHeight
	}
	row := ui.Row().Style(style.Dynamic(func() style.Attr {
		if SettingsRowStacked() {
			return style.Of(
				style.Direction(style.Vertical),
				style.Align(style.Stretch),
				style.Gap(8),
				style.Padding(10, 0),
				style.MinHeight(height),
			)
		}
		if SettingsHelpWraps() && help != nil {
			return style.Of(
				style.Direction(style.Horizontal),
				style.Align(style.Center),
				style.Gap(12),
				style.Padding(8, 0),
				style.MinHeight(height),
			)
		}
		return style.Of(
			style.Direction(style.Horizontal),
			style.Align(style.Center),
			style.Gap(12),
			style.Height(height),
		)
	}))
	row.Children(func() {
		ui.Column().Style(style.Gap(2), style.MinWidth(0), SettingsRowLabelColStyle()).Children(func() {
			ui.Text(title).TooltipTruncated().Style(SettingsRowTitleStyle())
			if help != nil {
				SettingsHelp(help)
			}
		})
		control()
	})
	return row
}

// SettingsRowInline keeps compact controls (such as boolean toggles) on the
// same horizontal line on narrow widths while allowing help text to wrap.
func SettingsRowInline(title string, help func() string, control func()) ui.Element {
	height := float32(SettingsRowHeight)
	if help != nil {
		height = SettingsHelpHeight
	}
	row := ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Dynamic(func() style.Attr {
		if SettingsHelpWraps() {
			return style.Of(style.MinHeight(height), style.Padding(8, 0))
		}
		return style.Of(style.Height(height))
	}))
	row.Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Shrink(1), style.Gap(2)).Children(func() {
			ui.Text(title).TooltipTruncated().Style(SettingsRowTitleStyle())
			if help != nil {
				SettingsHelp(help)
			}
		})
		control()
	})
	return row
}

// SettingsSwitch is a switch with its title and, where it has one, a fact the
// title does not say.
func SettingsSwitch(key string, on *ui.Signal[bool], title, help string) ui.Element {
	return SettingsSwitchDisabled(key, on, title, help, nil)
}

func SettingsSwitchDisabled(key string, on *ui.Signal[bool], title, help string, disabled func() bool) ui.Element {
	var helpFn func() string
	if help != "" {
		helpFn = func() string { return help }
	}
	return SettingsSwitchDynamic(key, on, title, helpFn, disabled)
}

func SettingsSwitchDynamic(key string, on *ui.Signal[bool], title string, help func() string, disabled func() bool) ui.Element {
	var sw ui.Element
	row := SettingsRowInline(title, help, func() {
		sw = Toggle(key, on, title)
	})
	if disabled != nil {
		sw.Disabled(disabled).DimDisabled(false)
		row.Style(SettingsLabelOpacity(disabled))
	}
	return sw
}

// A bounded slide avoids a spring's fractional last step once the
// surrounding form has finished expanding or collapsing.
func SettingsSegments(key string, selected *ui.Signal[int], labels []string) ui.Element {
	track, _ := SegmentedWithMotion(key, selected, labels, nil, nil, nil, ControlSlide)
	return track
}

type SettingsChoice struct{ Value, Label string }

type SettingsRichChoice struct {
	Value, Label string
	Disabled     bool
	Badge        string
}

// Keep the visible control at a fixed width while the popup tracks stable
// values, including device IDs whose display names may be identical.
func SettingsSelect(key, title string, width float32, curSig *ui.Signal[string], choices []SettingsChoice) ui.Element {
	return SettingsSelectOptions(key, title, width, curSig, ui.SelectBase(curSig), func() []SettingsChoice { return choices })
}

// BindSelectA11y attaches live Value, PopupListBox semantics, selection change
// announcements, and popup-close focus restoration to any SelectBase/SelectBaseOpen
// trigger without interfering with caller OnChange handlers.
func BindSelectA11y(trigger ui.Element, title string, openFn func() bool, currentLabel func() string) {
	BindSelectA11yWith(trigger, title, openFn, currentLabel, nil)
}

func BindSelectA11yWith(trigger ui.Element, title string, openFn func() bool, currentLabel func() string, ownInput *ui.TextInputElement) {
	c := ui.Current()
	trigger.Value(currentLabel).HasPopup(ui.PopupListBox)
	// Focus the trigger before SelectBase's pointer handler opens the layer so
	// MyGo records the trigger—never a scrolled-offscreen text input—as the
	// focus restoration target. Preserve focus when an editable combo's own
	// input is active so opening presets does not prematurely blur/commit drafts.
	focusedBeforeOpen := false
	trigger.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button == 0 && trigger.Valid() {
				if !trigger.Focused() && (ownInput == nil || !ownInput.Focused()) {
					trigger.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
				}
				focusedBeforeOpen = trigger.Focused()
			}
		case ui.InputKeyDown:
			focusedBeforeOpen = trigger.Valid() && trigger.Focused() &&
				(ev.Key == ui.KeyEnter || ev.Key == ui.KeySpace || ev.Key == ui.KeyDown || ev.Key == ui.KeyUp)
		}
	})
	var before string
	wasOpen := false
	openedKeyed := false
	openedOnTrigger := false
	openedOnOwnInput := false
	var openTabSeq uint64
	ui.Watch(openFn, func(open, prev bool) {
		if open {
			wasOpen = true
			if trigger.Valid() && !trigger.Focused() && (ownInput == nil || !ownInput.Focused()) {
				// Focus the trigger synchronously BEFORE SelectBase's showLayer
				// runs pushLayer and snapshots l.ret = e.focused. That guarantees
				// even programmatic/a11y opens never record an unrelated offscreen
				// text input as l.ret—so synchronous Escape+typing and Tab/Shift+Tab
				// always anchor to this trigger instead of jumping back to the old input.
				trigger.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
			}
			openedOnTrigger = focusedBeforeOpen || (trigger.Valid() && trigger.Focused())
			openedOnOwnInput = ownInput != nil && ownInput.Focused()
			focusedBeforeOpen = false
			openedKeyed = trigger.Valid() && trigger.FocusVisible()
			if a := windowApp(c); a != nil {
				openTabSeq = a.TabSeq()
			}
			before = ui.Untrack(currentLabel)
			return
		}
		if prev && wasOpen {
			wasOpen = false
			keyed := openedKeyed
			restoreFallback := !openedOnTrigger && !openedOnOwnInput
			openedOnTrigger = false
			openedOnOwnInput = false
			a := windowApp(c)
			var closeSeq uint64
			closedByTab := false
			if a != nil {
				closeSeq = a.InputSeq()
				closedByTab = a.TabSeq() > openTabSeq && a.LastInputKey() == ui.KeyTab && a.LastInputMods()&^ui.Shift == 0
			}
			markPopupClosing(c)
			if restoreFallback && !closedByTab && trigger.Valid() && !trigger.Focused() && c.FocusTakesText() && (ownInput == nil || !ownInput.Focused()) {
				trigger.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed})
			}
			c.Post(func() {
				defer unmarkPopupClosing(c)
				if !restoreFallback || closedByTab {
					return
				}
				if a != nil && a.InputSeq() != closeSeq {
					return
				}
				if trigger.Valid() && !trigger.Focused() && c.FocusTakesText() && (ownInput == nil || !ownInput.Focused()) {
					trigger.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed})
				}
			})
			if next := ui.Untrack(currentLabel); next != "" && next != before {
				if title != "" {
					c.Announce(title + ": " + next)
				} else {
					c.Announce(next)
				}
			}
		}
	})
}

func settingsSelectTrigger(key, title string, width float32, sel *ui.SelectParts[string], currentLabel func() string) ui.Element {
	widthAttr := style.Dynamic(func() style.Attr {
		switch {
		case width == -2:
			return style.Of(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MaxWidth(style.Percent(100)))
		case width < 0 || SettingsRowStacked():
			return style.Of(style.Width(style.Fill), style.MinWidth(0), style.MaxWidth(style.Percent(100)))
		default:
			return style.Of(style.Width(width), style.MaxWidth(style.Percent(100)))
		}
	})
	trigger := sel.Trigger.Key(key).Label(title).Style(
		widthAttr,
		style.Height(func() style.Length {
			if PhoneLayout() {
				return style.Px(40)
			}
			return style.Px(32)
		}),
		style.Padding(0, 10, 0, 10), style.Gap(8),
		style.Radius(uitheme.RadiusControl), style.Background(uitheme.AdaptiveInk.Raise2), style.BorderWidth(1),
		style.BorderColor(func() style.Color {
			if sel.Open() {
				return uitheme.AdaptiveInk.Accent
			}
			return uitheme.AdaptiveInk.Line2
		}),
		style.Align(style.Center), style.Justify(style.SpaceBetween),
		StPointerCursor,
	)
	BindSelectA11y(trigger, title, sel.Open, currentLabel)
	trigger.Children(func() {
		ui.Text(currentLabel).TooltipTruncated().Style(style.FontSize(12.5), style.SingleLine(true), style.Shrink(1), style.MinWidth(0), style.Ellipsis("…"))
		ui.Icon(uitheme.IcChevron).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.NoShrink(true))
	})
	return trigger
}

func SettingsSelectOptions(key, title string, width float32, curSig *ui.Signal[string], sel *ui.SelectParts[string], choices func() []SettingsChoice) ui.Element {
	trigger := settingsSelectTrigger(key, title, width, sel, func() string {
		cur := curSig.Get()
		for _, ch := range choices() {
			if cur == ch.Value {
				return ch.Label
			}
		}
		return cur
	})
	sel.Popup(func(panel ui.Element) {
		SettingsSelectPanel(panel, trigger.LayoutBounds().W)
		ui.For(choices, func(ch SettingsChoice) SettingsChoice { return ch }, func(ch SettingsChoice) {
			SettingsSelectItem(sel.Item(ch.Value), ch.Label, func() bool { return curSig.Get() == ch.Value })
		})
	}, ui.Placement{Align: style.Center, Offset: 4})
	return trigger
}

func SettingsSelectRichOptions(key, title string, width float32, curSig *ui.Signal[string], sel *ui.SelectParts[string], choices func() []SettingsRichChoice) ui.Element {
	trigger := settingsSelectTrigger(key, title, width, sel, func() string {
		cur := curSig.Get()
		for _, ch := range choices() {
			if cur == ch.Value {
				return ch.Label
			}
		}
		return cur
	})
	sel.Popup(func(panel ui.Element) {
		SettingsSelectPanel(panel, trigger.LayoutBounds().W)
		ui.For(choices, func(ch SettingsRichChoice) SettingsRichChoice { return ch }, func(ch SettingsRichChoice) {
			settingsSelectItemRich(sel.Item(ch.Value), ch, func() bool { return curSig.Get() == ch.Value })
		})
	}, ui.Placement{Align: style.Center, Offset: 4})
	return trigger
}

// Let the list extend past both edges of the field. The highlighted option
// lines up with the field itself and covers the controls in the rows below.
const SettingsMenuInset = 6

func settingsSelectItemHeight() style.Length {
	if PhoneLayout() {
		return style.Px(42)
	}
	return style.Px(30)
}

func SettingsSelectItem(item ui.Element, label string, checked func() bool) {
	StyleSelectItem(item, label, checked)
	item.Style(style.Height(settingsSelectItemHeight))
}

func settingsSelectItemRich(item ui.Element, ch SettingsRichChoice, checked func() bool) {
	if !ch.Disabled && ch.Badge == "" {
		SettingsSelectItem(item, ch.Label, checked)
		return
	}
	item.Disabled(ch.Disabled).DimDisabled(false).Style(
		style.Height(settingsSelectItemHeight), style.Padding(0, 10, 0, 10), style.Gap(8),
		style.Radius(uitheme.RadiusControl), style.Align(style.Center), style.Justify(style.SpaceBetween),
		style.Cursor(func() style.CursorShape {
			if ch.Disabled {
				return style.CursorDefault
			}
			return style.CursorPointer
		}),
		style.Background(func() style.Color {
			if ch.Disabled {
				return style.Color{}
			}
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
		ui.Text(ch.Label).Style(
			style.FontSize(12.5),
			style.TextColor(func() style.Color {
				if ch.Disabled {
					return uitheme.AdaptiveInk.Faint
				}
				if item.Focused() {
					return uitheme.AdaptiveInk.AccentInk
				}
				return uitheme.AdaptiveInk.Fg
			}),
			style.SingleLine(true), style.Shrink(1), style.MinWidth(0), style.Ellipsis("…"),
		)
		if ch.Badge != "" {
			ui.Text(ch.Badge).Style(
				style.FontSize(11),
				style.TextColor(uitheme.AdaptiveInk.Faint),
				style.SingleLine(true),
				style.NoShrink(true),
			)
		}
	})
}

func SettingsSelectPanel(panel ui.Element, width float32) {
	if a := windowApp(ui.Current()); a != nil {
		panel.ObserveInput(a.ObserveUserInput)
	}
	panel.Style(
		style.MinWidth(width+2*SettingsMenuInset), style.Padding(SettingsMenuInset-1), style.Gap(1),
		style.Dynamic(func() style.Attr {
			if c := ui.Current(); c != nil {
				if w := c.Size().Get().Width; w > 0 && w < TabletOverlayBreakpoint {
					maxW := max(float32(120), w-24)
					return style.Of(style.MinWidth(min(width+2*SettingsMenuInset, maxW)), style.MaxWidth(maxW))
				}
			}
			return style.Of()
		}),
		PopoverPanelFrame(uitheme.RadiusControl+SettingsMenuInset),
	)
}
