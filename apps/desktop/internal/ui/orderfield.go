package ui

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/orderlist"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

// ---- Audio codec priority field -------------------------------------------

// codecDrag is the codec a row of the audio quality priority list drags.
type codecDrag string

// unusedCodecs returns all codec options not in on, in their canonical option
// order (matching how persisted settings reconstruct the unused block).
func unusedCodecs(options []option, on []string) []string {
	var rest []string
	for _, o := range options {
		if v := uikit.ValueText(o.value); !slices.Contains(on, v) {
			rest = append(rest, v)
		}
	}
	return rest
}

func (a *App) savedCodecLists(f *configField) (on, off []string) {
	saved := uikit.Strs(a.Store.Config.Value(f.key))
	return saved, unusedCodecs(f.options, saved)
}

// orderField orders the audio codecs in two blocks: those in use, tried from
// the top, and below them the rest.
func (a *App) orderField(f *configField, locked func() bool) {
	d := &a.set.order
	a.set.codecField = f
	labels := make(map[string]string, len(f.options))
	for _, opt := range f.options {
		labels[uikit.ValueText(opt.value)] = opt.Label()
	}

	orderlist.Render(orderlist.Config[codecDrag]{
		BoxKey:       f.key + "-order",
		IsTouch:      a.isTouch,
		IsPhone:      a.isPhone,
		RowKeyPrefix: "codec-",
		UnusedKey:    "unused",
		RowPadX:      13,
		Metrics:      orderlist.CodecOrderMetrics,
		Min:          f.min,
		State:        d,
		Locked:       locked,
		Watch: func() {
			_ = a.sig.revConfig.Get()
			_ = a.sig.revOrderDrag.Get()
		},
		Saved: func() ([]string, []string) { return a.savedCodecLists(f) },
		CanonicalOff: func(on []string) []string {
			return unusedCodecs(f.options, on)
		},
		Commit: func(on []string) {
			a.Store.SetConfig(f.key, on)
		},
		NotifyDrag:   a.Sync,
		NotifyCommit: a.Sync,
		MountRows: func(renderRow func(id string)) {
			// Add the two halves of an offscreen list on separate frames.
			middle := (len(f.options) + 1) / 2
			for _, opt := range f.options[:middle] {
				renderRow(uikit.ValueText(opt.value))
			}
			a.set.opening.afterGroup(f.section, func() {
				for _, opt := range f.options[middle:] {
					renderRow(uikit.ValueText(opt.value))
				}
			})
		},
		RowLabel: func(v string) string {
			if lbl, ok := labels[v]; ok {
				return lbl
			}
			return v
		},
		RowOpacity: func(v string, pos func() (bool, int, []string, []string)) float32 {
			if v == "aac-classic" && !a.classicSupported() {
				return 0.5
			}
			if use, i, _, _ := pos(); use && i > 0 && a.configVal("download.codec_alternative") == false {
				return 0.5
			}
			return 1
		},
		RowBody: func(v string, pos func() (bool, int, []string, []string)) {
			ui.Text(labels[v]).Style(
				s.FontSize(12.5),
				s.TextColor(func() s.Color {
					if use, _, _, _ := pos(); use {
						return adaptiveInk.Fg
					}
					return adaptiveInk.Muted
				}),
				s.Grow(1), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"),
			)
			if v == "aac-classic" {
				ui.Show(a.classicMissing, func() {
					ui.Text(locales.FieldLocalAccountOnly()).Tooltip(locales.SettingsRequiresLocalAccount()).Style(
						s.FontSize(11.5), s.TextColor(adaptiveInk.Faint),
						s.SingleLine(true), s.NoShrink(true),
					)
				})
			}
		},
	})
}

func (a *App) bindOrderRoot(root ui.Element) {
	d := &a.set.order
	orderlist.BindRoot[codecDrag](root, d, func() ([]string, []string) {
		if a.set.codecField == nil {
			return nil, nil
		}
		return a.savedCodecLists(a.set.codecField)
	}, a.Sync)
}

func (a *App) codecDragGhost() {
	d := &a.set.order
	watch := func() {
		_ = a.sig.revConfig.Get()
		_ = a.sig.revOrderDrag.Get()
	}
	orderlist.RenderGhost("codec-drag-ghost", d, orderlist.CodecOrderMetrics, watch, func() bool {
		return d.Item != "" && a.set.codecField != nil
	}, func(pos func() (string, bool, int, []string)) {
		labelOf := func() string {
			watch()
			if a.set.codecField == nil {
				return d.Item
			}
			for _, o := range a.set.codecField.options {
				if uikit.ValueText(o.value) == d.Item {
					return o.Label()
				}
			}
			return d.Item
		}
		ui.Text(labelOf).Style(
			s.FontSize(12.5),
			s.TextColor(func() s.Color {
				_, use, _, _ := pos()
				if use {
					return adaptiveInk.Fg
				}
				return adaptiveInk.Muted
			}),
			s.Grow(1), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"),
		)
		ui.Show(func() bool {
			_, use, _, on := pos()
			return use && len(on) > 1
		}, func() {
			arrow := func(ic *ui.SVG, disabled func() bool) {
				ui.Box().Style(
					s.Width(22), s.Height(22), s.Radius(radiusInner),
					s.Align(s.Center), s.Justify(s.Center),
					ui.LiveOpacity(func() float32 {
						if disabled() {
							return 0.3
						}
						return 1
					}),
				).Children(func() {
					ui.Icon(ic).Style(s.FontSize(12), s.TextColor(adaptiveInk.Muted))
				})
			}
			arrow(icChevronUp, func() bool { _, _, i, _ := pos(); return i == 0 })
			arrow(icChevron, func() bool { _, _, i, on := pos(); return i == len(on)-1 })
		})
		ui.Box().Style(
			s.Width(22), s.Height(22), s.Radius(radiusInner),
			s.Align(s.Center), s.Justify(s.Center),
			ui.LiveOpacity(func() float32 {
				_, use, _, on := pos()
				if use && a.set.codecField != nil && len(on) <= a.set.codecField.min {
					return 0.35
				}
				return 1
			}),
		).Children(func() {
			ui.Icon(func() *ui.SVG {
				_, use, _, _ := pos()
				if use {
					return icMinus
				}
				return icPlus
			}).Style(s.FontSize(12), s.TextColor(adaptiveInk.Muted))
		})
		ui.Show(func() bool { return !a.isPhone() }, func() {
			ui.Icon(icGrip).Style(s.FontSize(13), s.TextColor(adaptiveInk.Faint))
		})
	})
}
