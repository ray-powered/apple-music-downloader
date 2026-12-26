package ui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/region"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

// searchRegion switches the storefront the catalog is searched in, at the
// right of the group tabs, once the logged-in accounts serve two or more:
// two regions side by side as one pill track, more in a pill that opens a
// menu, both as tall as the tabs. With one region it draws nothing.
func (a *App) searchRegion() {
	s := a.Store
	ui.DynamicOn(func() string {
		_ = a.sig.revSearch.Get()
		_ = a.sig.revServer.Get()
		if store.SearchTermStorefront(s.Search.Term) != "" {
			return ""
		}
		regions := s.SearchRegions()
		if len(regions) < 2 {
			return ""
		}
		return strings.Join(regions, ",")
	}, func(key string) {
		if key == "" {
			return
		}
		regions := s.SearchRegions()
		labels := make([]string, len(regions))
		for i, r := range regions {
			labels[i] = region.Name(r)
		}
		sel := ui.NewSignal(max(slices.Index(regions, s.SearchRegion()), 0))
		ui.Watch(func() int {
			_ = a.sig.revSearch.Get()
			_ = a.sig.revServer.Get()
			return max(slices.Index(regions, s.SearchRegion()), 0)
		}, func(idx, _ int) {
			if sel.Peek() != idx {
				sel.Set(idx)
			}
		})
		ui.Watch(sel.Get, func(idx, prev int) {
			if idx < 0 || idx >= len(regions) {
				return
			}
			if regions[idx] == s.SearchRegion() {
				return
			}
			a.beginSearchRegionSlide(uikit.SwitchDir(prev, idx))
			s.SetSearchRegion(regions[idx])
			a.Sync()
		})
		if len(regions) == 2 {
			track, _ := uikit.Segmented("search-region", sel, labels, nil)
			track.FocusGroup(ui.Horizontal)
			track.OnShortcut(0, ui.KeyUp, a.requestFieldFocus)
			track.OnShortcut(0, ui.KeyDown, func() { a.enterResults(false) })
		} else {
			regionMenu(sel, regions, labels)
		}
	})
}

// regionMenu is the chosen region in a pill like a tab that opens a scrollable
// list of storefronts, keeping built-in logged-in account regions first.
func regionMenu(sel *ui.Signal[int], regions, labels []string) {
	cur := ui.NewSignal(labels[sel.Peek()])
	ui.Watch(sel.Get, func(idx, _ int) {
		if idx >= 0 && idx < len(labels) && cur.Peek() != labels[idx] {
			cur.Set(labels[idx])
		}
	})
	m := ui.SelectBase(cur)
	uikit.BindSelectA11y(m.Trigger, locales.HomeRegionLabel(), m.Open, cur.Get)
	m.Trigger.Key("search-region").Label(locales.HomeRegionLabel()).Style(
		style.Height(groupRow), style.PaddingX(14), style.Gap(6),
		style.Radius(radiusFull), style.Align(style.Center), style.NoShrink(true),
		style.Cursor(style.CursorPointer),
		style.Background(func() style.Color {
			if m.Open() {
				return adaptiveInk.Track
			}
			return adaptiveInk.Wash
		}),
		style.Hover(style.Background(adaptiveInk.Track)),
	).OnChange(func() {
		if idx := slices.Index(labels, cur.Peek()); idx >= 0 {
			sel.Set(idx)
		}
	}).Children(func() {
		ui.Text(cur).Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(adaptiveInk.Fg), style.SingleLine(true))
		ui.Icon(icChevron).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
	})
	m.Popup(func(panel ui.Element) {
		panel.Style(
			style.Padding(padControl), style.Gap(1), style.MinWidth(184),
			style.MaxWidth(style.Percent(92)),
			uikit.PopoverPanelFrame(radiusMenu),
		)
		renderItems := func() {
			for i, l := range labels {
				lbl := l
				code := strings.ToUpper(regions[i])
				item := m.Item(lbl).Label(lbl)
				item.Style(
					style.Height(28), style.Padding(0, 10, 0, 10), style.Gap(10),
					style.Radius(radiusControl), style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.Background(func() style.Color {
						if item.Focused() {
							return adaptiveInk.Accent
						}
						if cur.Get() == lbl {
							return adaptiveInk.Raise
						}
						return style.Color{}
					}),
				)
				item.Children(func() {
					ui.Text(lbl).Style(
						style.FontSize(12.5), style.Grow(1), style.MinWidth(0),
						style.TextColor(func() style.Color {
							if item.Focused() {
								return adaptiveInk.AccentInk
							}
							return adaptiveInk.Fg
						}),
						style.SingleLine(true), style.Ellipsis("…"),
					)
					ui.Text(code).Style(
						style.Font(MonoFont), style.FontSize(10.5), style.NoShrink(true),
						style.TextColor(func() style.Color {
							if item.Focused() {
								return adaptiveInk.AccentInk
							}
							return adaptiveInk.Faint
						}),
					)
				})
			}
		}
		if len(labels) > 8 {
			dialogScroll("home-region-scroll", style.MaxHeight(300)).Children(func() {
				ui.Column().Style(style.Gap(1), style.Width(style.Fill)).Children(renderItems)
			})
		} else {
			renderItems()
		}
	})
}
