package settings

import (
	"math"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/config"
)

func isNamedCoverSize(s string) bool {
	t := strings.TrimSpace(s)
	return strings.EqualFold(t, config.CoverSizeOriginal) || strings.EqualFold(t, "0x0ss")
}

// An empty value is a real preset for some fields (e.g. follow the default).
// Keep preset identity independent of the translated label and of user text.
func (f *ConfigField) preset(value string) int {
	return slices.IndexFunc(f.options, func(o option) bool { return uikit.ValueText(o.value) == value })
}

func (f *ConfigField) parseEdit(s string) (string, bool) {
	if s == "" && f.preset("") >= 0 {
		return "", true
	}
	if f.normalize != nil {
		return f.normalize(s)
	}
	if f.Key == "catalog.default_storefront" {
		s = strings.ToLower(s)
	}
	return s, f.pattern == nil || f.pattern.MatchString(s)
}

func (a View) EditableCombo(spec uikit.EditableComboSpec) {
	off := spec.Off
	if off == nil {
		off = func() bool { return false }
	}
	presetIndex := func(v string) int {
		return slices.IndexFunc(spec.Choices, func(ch uikit.SettingsChoice) bool { return ch.Value == v })
	}
	choice := func() int { return presetIndex(spec.Saved()) }
	selected := ui.NewSignal(ui.Untrack(choice))
	ui.Watch(choice, func(i, _ int) { selected.Set(i) })
	open := ui.NewSignal(false)
	var in *ui.TextInputElement
	var sel *ui.SelectParts[int]
	shown := func() string {
		focused := in != nil && in.Focused()
		return spec.Shown(focused)
	}
	text := ui.NewSignal(ui.Untrack(shown))
	box := ui.Row().Style(
		style.Dynamic(func() style.Attr {
			if uikit.SettingsRowStacked() {
				return style.Of(style.Width(style.Fill), style.MaxWidth(style.Percent(100)), style.MinWidth(0), style.Shrink(1))
			}
			return style.Of(style.Width(uikit.SettingsChoiceWidth), style.NoShrink(true))
		}),
		style.Height(32),
		style.Align(style.Center), style.Radius(uitheme.RadiusControl),
		style.Background(uitheme.AdaptiveInk.Raise2), style.BorderWidth(1),
		style.BorderColor(func() style.Color {
			if open.Get() {
				return uitheme.AdaptiveInk.Accent
			}
			return uitheme.AdaptiveInk.Line2
		}),
	)
	c := ui.Current()
	box.Children(func() {
		in = ui.TextInputBase(text).Placeholder(spec.Placeholder)
		in.Key(spec.Key).Label(spec.Title).Role(ui.RoleComboBox).Expanded(open.Get).HasPopup(ui.PopupListBox).
			Disabled(off).FocusRing(false).Style(uikit.StSingleLineInput, style.Padding(0, uikit.FieldPadX), style.FontSize(12.5))
		if spec.Unit != "" {
			showUnit := spec.ShowUnit
			if showUnit == nil {
				showUnit = func(bool, string, string) bool { return true }
			}
			ui.Show(func() bool {
				return showUnit(in.Focused(), text.Get(), spec.Saved())
			}, func() {
				uikit.FieldBoxAdornment(func() { uikit.FocusInputFrame(c, box, in) }, style.Pad(0, uikit.FieldUnitGap, 0, 0), func() {
					ui.Text(spec.Unit).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
				}).Disabled(off)
			})
		}
		sel = ui.SelectBaseOpen(selected, open)
		uikit.BindSelectA11yWith(sel.Trigger, spec.Title, open.Get, shown, in)
		sel.Trigger.Key(spec.Key+"-presets").Label(spec.Title).KeepFocus().Disabled(off).FocusRing(false).Style(
			style.Width(32), style.Height(style.Fill), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center),
			uikit.StPointerCursor, style.Radius(0, uitheme.RadiusControl, uitheme.RadiusControl, 0),
			style.Hover(style.Background(uitheme.AdaptiveInk.Wash)),
		).Children(func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(7), style.Bottom(7), style.Width(1), style.Background(uitheme.AdaptiveInk.Line))
			ui.Icon(uitheme.IcChevron).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted))
		})
	})
	uikit.BindInputFocusFrame(box, in.Element, uitheme.RadiusControl, uikit.InputFrameBorderHitSlop, func() bool { return in.Focused() || sel.Trigger.FocusVisible() })

	ui.Watch(shown, func(v, _ string) { text.Set(v) })

	commit := func() bool {
		raw, dirty := spec.IsDirty()
		if !dirty {
			return true
		}
		v, valid := spec.Parse(raw)
		if !valid {
			if spec.OnInvalid != nil {
				spec.OnInvalid()
			}
			return false
		}
		spec.Apply(v)
		return true
	}
	in.OnChange(func() {
		spec.ClearDraft()
		spec.SetDraft(text.Peek())
	})
	leave := func() { sel.Trigger.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true}) }
	in.OnSubmit(func() {
		if commit() {
			leave()
		} else {
			in.SetTextSelection(0, math.MaxInt)
		}
	})
	in.OnTextKey(func(k ui.TextKey) bool {
		if k.Mods != 0 {
			return false
		}
		switch k.Key {
		case ui.KeyEscape:
			spec.ClearDraft()
			leave()
		case ui.KeyUp, ui.KeyDown:
			open.Set(true)
		default:
			return false
		}
		return true
	})
	// The pointer places the caret after focus changes. Select once the input
	// has consumed that press and loaded the editable form of the preset.
	ctx := ui.Current()
	in.OnFocus(func(focused bool) {
		if focused {
			ctx.Post(func() {
				if in.Focused() {
					in.SetTextSelection(0, math.MaxInt)
				}
			})
		} else if !open.Peek() {
			commit()
		}
	})
	sel.Popup(func(panel ui.Element) {
		panelW := float32(uikit.SettingsChoiceWidth)
		if bw := box.LayoutBounds().W; bw > 0 {
			panelW = bw
		}
		uikit.SettingsSelectPanel(panel, panelW)
		// The menu anchors to the arrow inside the one-pixel field border.
		panel.Style(style.Translate(uikit.SettingsMenuInset+1, 0))
		for i, ch := range spec.Choices {
			item := sel.Item(i).OnClick(func() {
				spec.Apply(ch.Value)
				leave()
			})
			uikit.SettingsSelectItem(item, ch.Label, func() bool { return selected.Get() == i })
		}
		// OnClick also fires when the existing value is already custom.
		item := sel.Item(-1).OnClick(func() {
			selected.Set(choice())
			ctx.Post(func() {
				in.Focus(ui.FocusOptions{PreventScroll: true})
				in.SetTextSelection(0, math.MaxInt)
			})
		})
		uikit.SettingsSelectItem(item, locales.FieldCustom(), func() bool { return selected.Get() < 0 })
	}, ui.Placement{Align: style.End, Offset: 5, EdgeMargin: uikit.SettingsMenuInset + 1 + 4})
}

// editableSelect binds editableCombo to a backend configField.
func (a View) editableSelect(f *ConfigField, off func() bool) {
	e, cf := &a.Form().Edit, &a.Store().Config
	key := f.Key
	saved := func() string { return uikit.ValueText(a.ConfigVal(key)) }
	choices := make([]uikit.SettingsChoice, len(f.options))
	for i, o := range f.options {
		choices[i] = uikit.SettingsChoice{Value: uikit.ValueText(o.value), Label: o.Label()}
	}
	clearDraft := func() {
		delete(e.Text, key)
		delete(e.Errs, key)
		cf.ForgetRefusal(key)
	}
	a.EditableCombo(uikit.EditableComboSpec{
		Key:         key,
		Title:       f.Label(),
		Placeholder: f.placeholder,
		Unit:        f.Unit(),
		Choices:     choices,
		Off:         off,
		Saved:       saved,
		Shown: func(focused bool) string {
			_ = a.RevSettingsForm().Get()
			_ = a.RevConfig().Get()
			if draft, ok := e.Text[key]; ok {
				return draft
			}
			if refused, ok := cf.Refused[key]; ok {
				return uikit.ValueText(refused)
			}
			v := saved()
			if !focused {
				if i := f.preset(v); i >= 0 && f.options[i].labelFn != nil {
					return f.options[i].Label()
				}
			}
			if f.formatCustom != nil && v != "" {
				return f.formatCustom(v)
			}
			if !focused {
				if i := f.preset(v); i >= 0 {
					return f.options[i].Label()
				}
			}
			return v
		},
		ShowUnit: func(focused bool, text, saved string) bool {
			if focused {
				return !isNamedCoverSize(text)
			}
			return saved != "" && !isNamedCoverSize(saved)
		},
		IsDirty: func() (string, bool) {
			raw, dirty := e.Text[key]
			return raw, dirty
		},
		SetDraft: func(v string) {
			e.Text[key] = v
			a.Sync()
		},
		ClearDraft: func() {
			clearDraft()
			a.Sync()
		},
		Parse: f.parseEdit,
		OnInvalid: func() {
			end := "."
			if locales.IsCJK(locales.Current()) {
				end = "。"
			}
			e.Errs[key] = f.Hint() + end
			a.Sync()
		},
		Apply: func(v string) {
			clearDraft()
			if !off() && v != uikit.ValueText(cf.Value(key)) {
				a.Store().SetConfig(key, v)
			}
			a.Sync()
		},
	})
}
