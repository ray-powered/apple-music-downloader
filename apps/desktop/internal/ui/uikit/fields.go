package uikit

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/locales"
)

var WaitedTick = ui.NewSignal(uint64(0))

const MobileSettingsPadX float32 = 16

// FieldBox is a one-line text input in the design's look: the box and the
// input inside it.
func FieldBox(key string, value *ui.Signal[string], placeholder string, monoFace bool) (box ui.Element, in *ui.TextInputElement) {
	return FieldBoxUnitLabeled(key, placeholder, value, placeholder, monoFace, "")
}

// FieldBoxLabeled is fieldBox with an explicit accessible label distinct from
// its example placeholder text.
func FieldBoxLabeled(key, label string, value *ui.Signal[string], placeholder string, monoFace bool) (box ui.Element, in *ui.TextInputElement) {
	return FieldBoxUnitLabeled(key, label, value, placeholder, monoFace, "")
}

// A field's room either side of its text, and between its text and its unit,
// in DIPs.
const FieldPadX, FieldUnitGap = 10, 6

// FieldBoxAdornment wraps a non-focusable prefix/suffix inside an input box
// (such as a unit label or search icon) at full inner height so clicking it
// focuses the text input without stealing focus or adding a Tab stop.
func FieldBoxAdornment(focus func(), pad style.Edges, children func()) ui.Element {
	return ui.Row().Role(ui.RoleNone).KeepFocus().OnClick(focus).Style(
		style.Height(style.Fill),
		style.Align(style.Center),
		style.Padding(pad),
		style.NoShrink(true),
		StTextCursor,
	).Children(children)
}

// fieldBoxShell shares the outer inputRowBox frame, full-height TextInputBase
// setup, and focus-frame reveal binding across fieldBox, fieldBoxUnit, and
// fieldBoxSecret.
func fieldBoxShell(key, label string, value *ui.Signal[string], placeholder string, monoFace bool, inPad, boxPad style.Edges, trailing func(ui.Element, *ui.TextInputElement)) (box ui.Element, in *ui.TextInputElement) {
	box = InputRowBox("",
		style.Grow(1),
		style.Height(func() style.Length {
			if PhoneLayout() {
				return style.Px(40)
			}
			return style.Px(32)
		}),
		style.Padding(boxPad),
	)
	box.Children(func() {
		in = ui.TextInputBase(value).Placeholder(placeholder)
		fontAttr := style.FontSize(13)
		if monoFace {
			fontAttr = style.Of(style.Font(uitheme.MonoFont), style.FontSize(12))
		}
		in.Key(key).FocusRing(false).Style(
			StSingleLineInput,
			style.Padding(inPad),
			fontAttr,
		)
		if label != "" {
			in.Label(label)
		}
		if trailing != nil {
			trailing(box, in)
		}
	})
	BindInputFocusFrame(box, in.Element, uitheme.RadiusControl, InputFrameBorderHitSlop, in.Focused)
	return box, in
}

// FieldBoxUnit is fieldBox with unit, when there is one, at its right.
func FieldBoxUnit(key string, value *ui.Signal[string], placeholder string, monoFace bool, unit string) (box ui.Element, in *ui.TextInputElement) {
	return FieldBoxUnitLabeled(key, placeholder, value, placeholder, monoFace, unit)
}

// FieldBoxUnitLabeled is fieldBoxUnit with an explicit accessible label.
func FieldBoxUnitLabeled(key, label string, value *ui.Signal[string], placeholder string, monoFace bool, unit string) (box ui.Element, in *ui.TextInputElement) {
	if unit == "" {
		return fieldBoxShell(key, label, value, placeholder, monoFace, style.Pad(0, FieldPadX, 0, FieldPadX), style.Pad(0), nil)
	}
	c := ui.Current()
	return fieldBoxShell(key, label, value, placeholder, monoFace, style.Pad(0, FieldUnitGap, 0, FieldPadX), style.Pad(0), func(box ui.Element, in *ui.TextInputElement) {
		FieldBoxAdornment(func() { FocusInputFrame(c, box, in) }, style.Pad(0, FieldPadX, 0, 0), func() {
			ui.Text(unit).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
		})
	})
}

// FieldBoxSecret is fieldBox with an inline eye toggle button at its right edge
// so secrets stay masked by default but can be revealed on demand.
func FieldBoxSecret(key string, value *ui.Signal[string], shown *ui.Signal[bool], placeholder string, monoFace bool) (box ui.Element, in *ui.TextInputElement) {
	return FieldBoxSecretLabeled(key, placeholder, value, shown, placeholder, monoFace)
}

// FieldBoxSecretLabeled is fieldBoxSecret with an explicit accessible label.
func FieldBoxSecretLabeled(key, label string, value *ui.Signal[string], shown *ui.Signal[bool], placeholder string, monoFace bool) (box ui.Element, in *ui.TextInputElement) {
	box, in = fieldBoxShell(key, label, value, placeholder, monoFace, style.Pad(0, 4, 0, FieldPadX), style.Pad(0, 4, 0, 0), func(_ ui.Element, _ *ui.TextInputElement) {
		ui.DynamicOn(func() bool { return shown.Get() }, func(vis bool) {
			ic := uitheme.IcEye
			lbl := locales.ActionShow()
			if vis {
				ic = uitheme.IcEyeOff
				lbl = locales.ActionHide()
			}
			ui.ButtonBase().Key(key+"-eye").Label(lbl).Style(
				style.Dynamic(func() style.Attr {
					if PhoneLayout() {
						return style.Of(style.Width(34), style.Height(34))
					}
					return style.Of(style.Width(26), style.Height(26))
				}),
				style.Radius(uitheme.RadiusInner),
				style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
				StPointerCursor, style.Hover(style.Background(uitheme.AdaptiveInk.Wash)),
			).OnClick(func() {
				shown.Set(!shown.Peek())
			}).Children(func() {
				ui.Icon(ic).Style(style.FontSize(14), style.TextColor(uitheme.AdaptiveInk.Muted))
			})
		})
	})
	in.Password(func() bool { return !shown.Get() })
	return box, in
}

// Field is fieldBox's input.
func Field(key string, value *ui.Signal[string], placeholder string, monoFace bool) *ui.TextInputElement {
	_, in := FieldBox(key, value, placeholder, monoFace)
	return in
}

// FieldLabeled is fieldBoxLabeled's input.
func FieldLabeled(key, label string, value *ui.Signal[string], placeholder string, monoFace bool) *ui.TextInputElement {
	_, in := FieldBoxLabeled(key, label, value, placeholder, monoFace)
	return in
}
