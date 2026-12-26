package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
)

func settingsGroupCard(key string) ui.Element {
	return uikit.SettingsCard().Key(key).Style(style.Padding(4, padCard), style.Gap(0))
}

func settingsGroup(key string, rows func()) {
	settingsGroupCard(key).Children(func() {
		settingsRows(rows)
	})
}

const settingsChildInset = 22

// Put the rule and guide inside the animated subtree. MyGo skips partially
// collapsed children when drawing dividers on their parent.
func (a *App) settingsChildren(visible func() bool, rows func()) {
	settingsChildRows(visible, a.settingsReveal(), rows)
}

func settingsChildRows(visible func() bool, reveal style.Attr, rows func()) {
	ui.Show(visible, func() {
		ui.Column().Style(style.PaddingLeft(settingsChildInset), reveal).Children(func() {
			settingsChildGuide()
			settingsRows(rows)
		})
	})
}

func settingsChildGuide() {
	ui.Box().Style(style.Position(style.Absolute), style.Left(4), style.Top(13), style.Bottom(24), style.Width(10),
		style.BorderWidth(0, 0, 1, 1), style.BorderColor(adaptiveInk.Line2), style.Radius(0, 0, 0, 4))
	ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(adaptiveInk.Line))
}

// Reflow long inputs without remounting them or losing keyboard focus.
func (a *App) settingsInputColumns() style.Attr {
	return style.Columns(func() style.TrackList {
		if a.settingsWidth() < 720 {
			return style.Tracks(style.Fr(1))
		}
		return style.Tracks(style.Fr(1), style.Fixed(360))
	})
}

func childLabel() style.Attr {
	return style.Of(style.FontSize(13), style.FontWeight(500), style.TextColor(adaptiveInk.Muted))
}

func settingsRows(rows func()) {
	ui.Column().Style(style.Gap(1)).Dividers(style.Rule{Width: 1, Color: adaptiveInk.Line}).Children(rows)
}

func settingsHeading(title string) ui.Element {
	return ui.Text(title).Role(ui.RoleHeading).Level(2).Style(
		style.FontSize(13), style.FontWeight(600), style.TextColor(adaptiveInk.Fg),
		style.SingleLine(true), style.Ellipsis("…"))
}

// The toolkit already dims disabled controls. Dim just their labels here
// so tracks, thumbs and selected values stay legible.
func settingsLabelOpacity(disabled func() bool) style.Attr {
	return ui.LiveOpacity(func() float32 {
		if disabled() {
			return 0.6
		}
		return 1
	})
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
		if a.sig.screen.Get() != ScreenSettings {
			return 0
		}
		return a.settingsWidth()
	}
	w := c.Size().Get().Width
	if w <= 0 {
		return 0
	}
	if uikit.LayoutModeFor(w) == LayoutPhone {
		return max(0, w-2*mobileSettingsPadX)
	}
	return w
}

// settingsRowStacked reports when a Settings row's content width is too tight
// for side-by-side labels and wide trailing controls (phone, narrow tablet,
// zoomed min desktop), stacking Title -> Help -> Control instead.
func settingsRowStacked() bool {
	if uikit.PhoneLayout() {
		return true
	}
	w := currentSettingsWidth()
	return w > 0 && w < settingsStackWidth
}

// settingsHelpWraps reports when Settings help copy should wrap instead of
// silently ellipsizing (narrow/tablet/compact desktop; 1280 stays single-line).
func settingsHelpWraps() bool {
	if uikit.PhoneLayout() {
		return true
	}
	w := currentSettingsWidth()
	return w > 0 && w < settingsWrapHelpWidth
}

func settingsRowLabelColStyle() style.Attr {
	return style.Dynamic(func() style.Attr {
		if settingsRowStacked() {
			return style.Of(style.Grow(0), style.Shrink(0), style.Width(style.Fill))
		}
		return style.Of(style.Grow(1), style.Shrink(1))
	})
}

func settingsRowTitleStyle() style.Attr {
	return style.Of(
		style.FontSize(13), style.FontWeight(600), style.Shrink(1), style.MinWidth(0),
		style.Dynamic(func() style.Attr {
			if settingsRowStacked() {
				return style.Of(style.SingleLine(false), style.LineHeight(1.3))
			}
			return style.Of(style.SingleLine(true), style.Ellipsis("…"))
		}),
	)
}

func settingsHelpTextStyle() style.Attr {
	return style.Dynamic(func() style.Attr {
		if settingsHelpWraps() {
			return style.Of(style.SingleLine(false), style.LineHeight(1.4))
		}
		return style.Of(style.SingleLine(true), style.Ellipsis("…"))
	})
}

func settingsHelp(help func() string) ui.Element {
	return ui.Text(help).TooltipTruncated().Style(
		style.FontSize(12), style.TextColor(adaptiveInk.Muted), settingsHelpTextStyle(),
	)
}

// Reserve the help line even when its contents depend on device, browser
// permission or playback state. The trailing control stays in the same slot.
// On narrow/tablet widths, non-toggle rows stack title/help above the control.
func settingsRow(title string, help func() string, control func()) ui.Element {
	height := float32(settingsRowHeight)
	if help != nil {
		height = settingsHelpHeight
	}
	row := ui.Row().Style(style.Dynamic(func() style.Attr {
		if settingsRowStacked() {
			return style.Of(
				style.Direction(style.Vertical),
				style.Align(style.Stretch),
				style.Gap(8),
				style.Padding(10, 0),
				style.MinHeight(height),
			)
		}
		if settingsHelpWraps() && help != nil {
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
		ui.Column().Style(style.Gap(2), style.MinWidth(0), settingsRowLabelColStyle()).Children(func() {
			ui.Text(title).TooltipTruncated().Style(settingsRowTitleStyle())
			if help != nil {
				settingsHelp(help)
			}
		})
		control()
	})
	return row
}

// settingsRowInline keeps compact controls (such as boolean toggles) on the
// same horizontal line on narrow widths while allowing help text to wrap.
func settingsRowInline(title string, help func() string, control func()) ui.Element {
	height := float32(settingsRowHeight)
	if help != nil {
		height = settingsHelpHeight
	}
	row := ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Dynamic(func() style.Attr {
		if settingsHelpWraps() {
			return style.Of(style.MinHeight(height), style.Padding(8, 0))
		}
		return style.Of(style.Height(height))
	}))
	row.Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Shrink(1), style.Gap(2)).Children(func() {
			ui.Text(title).TooltipTruncated().Style(settingsRowTitleStyle())
			if help != nil {
				settingsHelp(help)
			}
		})
		control()
	})
	return row
}

// settingsSwitch is a switch with its title and, where it has one, a fact the
// title does not say.
func settingsSwitch(key string, on *ui.Signal[bool], title, help string) ui.Element {
	return settingsSwitchDisabled(key, on, title, help, nil)
}

func settingsSwitchDisabled(key string, on *ui.Signal[bool], title, help string, disabled func() bool) ui.Element {
	var helpFn func() string
	if help != "" {
		helpFn = func() string { return help }
	}
	return settingsSwitchDynamic(key, on, title, helpFn, disabled)
}

func settingsSwitchDynamic(key string, on *ui.Signal[bool], title string, help func() string, disabled func() bool) ui.Element {
	var sw ui.Element
	row := settingsRowInline(title, help, func() {
		sw = uikit.Toggle(key, on, title)
	})
	if disabled != nil {
		sw.Disabled(disabled).DimDisabled(false)
		row.Style(settingsLabelOpacity(disabled))
	}
	return sw
}

// A bounded slide avoids a spring's fractional last step once the
// surrounding form has finished expanding or collapsing.
func settingsSegments(key string, selected *ui.Signal[int], labels []string) ui.Element {
	track, _ := uikit.SegmentedWithMotion(key, selected, labels, nil, nil, nil, uikit.ControlSlide)
	return track
}

type settingsChoice struct{ value, label string }

type settingsRichChoice struct {
	value, label string
	disabled     bool
	badge        string
}

// Keep the visible control at a fixed width while the popup tracks stable
// values, including device IDs whose display names may be identical.
func settingsSelect(key, title string, width float32, curSig *ui.Signal[string], choices []settingsChoice) ui.Element {
	return settingsSelectOptions(key, title, width, curSig, ui.SelectBase(curSig), func() []settingsChoice { return choices })
}

// bindSelectA11y attaches live Value, PopupListBox semantics, selection change
// announcements, and popup-close focus restoration to any SelectBase/SelectBaseOpen
// trigger without interfering with caller OnChange handlers.
func bindSelectA11y(trigger ui.Element, title string, openFn func() bool, currentLabel func() string) {
	bindSelectA11yWith(trigger, title, openFn, currentLabel, nil)
}

func bindSelectA11yWith(trigger ui.Element, title string, openFn func() bool, currentLabel func() string, ownInput *ui.TextInputElement) {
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
				openTabSeq = a.tabSeq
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
				closeSeq = a.inputSeq
				closedByTab = a.tabSeq > openTabSeq && a.lastInputKey == ui.KeyTab && a.lastInputMods&^ui.Shift == 0
			}
			uikit.MarkPopupClosing(c)
			if restoreFallback && !closedByTab && trigger.Valid() && !trigger.Focused() && c.FocusTakesText() && (ownInput == nil || !ownInput.Focused()) {
				trigger.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed})
			}
			c.Post(func() {
				defer uikit.UnmarkPopupClosing(c)
				if !restoreFallback || closedByTab {
					return
				}
				if a != nil && a.inputSeq != closeSeq {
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
		case width < 0 || settingsRowStacked():
			return style.Of(style.Width(style.Fill), style.MinWidth(0), style.MaxWidth(style.Percent(100)))
		default:
			return style.Of(style.Width(width), style.MaxWidth(style.Percent(100)))
		}
	})
	trigger := sel.Trigger.Key(key).Label(title).Style(
		widthAttr,
		style.Height(func() style.Length {
			if uikit.PhoneLayout() {
				return style.Px(40)
			}
			return style.Px(32)
		}),
		style.Padding(0, 10, 0, 10), style.Gap(8),
		style.Radius(radiusControl), style.Background(adaptiveInk.Raise2), style.BorderWidth(1),
		style.BorderColor(func() style.Color {
			if sel.Open() {
				return adaptiveInk.Accent
			}
			return adaptiveInk.Line2
		}),
		style.Align(style.Center), style.Justify(style.SpaceBetween),
		uikit.StPointerCursor,
	)
	bindSelectA11y(trigger, title, sel.Open, currentLabel)
	trigger.Children(func() {
		ui.Text(currentLabel).TooltipTruncated().Style(style.FontSize(12.5), style.SingleLine(true), style.Shrink(1), style.MinWidth(0), style.Ellipsis("…"))
		ui.Icon(icChevron).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.NoShrink(true))
	})
	return trigger
}

func settingsSelectOptions(key, title string, width float32, curSig *ui.Signal[string], sel *ui.SelectParts[string], choices func() []settingsChoice) ui.Element {
	trigger := settingsSelectTrigger(key, title, width, sel, func() string {
		cur := curSig.Get()
		for _, ch := range choices() {
			if cur == ch.value {
				return ch.label
			}
		}
		return cur
	})
	sel.Popup(func(panel ui.Element) {
		settingsSelectPanel(panel, trigger.LayoutBounds().W)
		ui.For(choices, func(ch settingsChoice) settingsChoice { return ch }, func(ch settingsChoice) {
			settingsSelectItem(sel.Item(ch.value), ch.label, func() bool { return curSig.Get() == ch.value })
		})
	}, ui.Placement{Align: style.Center, Offset: 4})
	return trigger
}

func settingsSelectRichOptions(key, title string, width float32, curSig *ui.Signal[string], sel *ui.SelectParts[string], choices func() []settingsRichChoice) ui.Element {
	trigger := settingsSelectTrigger(key, title, width, sel, func() string {
		cur := curSig.Get()
		for _, ch := range choices() {
			if cur == ch.value {
				return ch.label
			}
		}
		return cur
	})
	sel.Popup(func(panel ui.Element) {
		settingsSelectPanel(panel, trigger.LayoutBounds().W)
		ui.For(choices, func(ch settingsRichChoice) settingsRichChoice { return ch }, func(ch settingsRichChoice) {
			settingsSelectItemRich(sel.Item(ch.value), ch, func() bool { return curSig.Get() == ch.value })
		})
	}, ui.Placement{Align: style.Center, Offset: 4})
	return trigger
}

// Let the list extend past both edges of the field. The highlighted option
// lines up with the field itself and covers the controls in the rows below.
const settingsMenuInset = 6

func settingsSelectItemHeight() style.Length {
	if uikit.PhoneLayout() {
		return style.Px(42)
	}
	return style.Px(30)
}

func settingsSelectItem(item ui.Element, label string, checked func() bool) {
	uikit.StyleSelectItem(item, label, checked)
	item.Style(style.Height(settingsSelectItemHeight))
}

func settingsSelectItemRich(item ui.Element, ch settingsRichChoice, checked func() bool) {
	if !ch.disabled && ch.badge == "" {
		settingsSelectItem(item, ch.label, checked)
		return
	}
	item.Disabled(ch.disabled).DimDisabled(false).Style(
		style.Height(settingsSelectItemHeight), style.Padding(0, 10, 0, 10), style.Gap(8),
		style.Radius(radiusControl), style.Align(style.Center), style.Justify(style.SpaceBetween),
		style.Cursor(func() style.CursorShape {
			if ch.disabled {
				return style.CursorDefault
			}
			return style.CursorPointer
		}),
		style.Background(func() style.Color {
			if ch.disabled {
				return style.Color{}
			}
			if item.Focused() {
				return adaptiveInk.Accent
			}
			if checked() {
				return adaptiveInk.Raise
			}
			return style.Color{}
		}),
	)
	item.Children(func() {
		ui.Text(ch.label).Style(
			style.FontSize(12.5),
			style.TextColor(func() style.Color {
				if ch.disabled {
					return adaptiveInk.Faint
				}
				if item.Focused() {
					return adaptiveInk.AccentInk
				}
				return adaptiveInk.Fg
			}),
			style.SingleLine(true), style.Shrink(1), style.MinWidth(0), style.Ellipsis("…"),
		)
		if ch.badge != "" {
			ui.Text(ch.badge).Style(
				style.FontSize(11),
				style.TextColor(adaptiveInk.Faint),
				style.SingleLine(true),
				style.NoShrink(true),
			)
		}
	})
}

func settingsSelectPanel(panel ui.Element, width float32) {
	if a := windowApp(ui.Current()); a != nil {
		panel.ObserveInput(a.observeUserInput)
	}
	panel.Style(
		style.MinWidth(width+2*settingsMenuInset), style.Padding(settingsMenuInset-1), style.Gap(1),
		style.Dynamic(func() style.Attr {
			if c := ui.Current(); c != nil {
				if w := c.Size().Get().Width; w > 0 && w < tabletOverlayBreakpoint {
					maxW := max(float32(120), w-24)
					return style.Of(style.MinWidth(min(width+2*settingsMenuInset, maxW)), style.MaxWidth(maxW))
				}
			}
			return style.Of()
		}),
		uikit.PopoverPanelFrame(radiusControl+settingsMenuInset),
	)
}
