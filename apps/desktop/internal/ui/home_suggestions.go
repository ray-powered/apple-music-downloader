package ui

import (
	"math"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
)

type suggestionMenu struct {
	terms  []string
	active *ui.Signal[int]
	choose func(string)
}

// Keep the menu in the field's coordinate system so it follows both the
// docking animation and changes to the height of the multi-line editor.
func (a *App) fieldSuggestions(in *ui.TextAreaElement, height func() float32) {
	s, menu := a.Store, a.sig.suggestions
	type query struct {
		term, region string
		conn         uint64
	}
	var committed string
	ui.Watch(func() query {
		if !in.Focused() || a.sig.screen.Get() != ScreenHome {
			return query{}
		}
		_ = a.sig.revOmni.Get()
		_ = a.sig.revSearch.Get()
		_ = a.sig.revArtist.Get()
		_ = a.sig.revServer.Get()
		_ = a.sig.revConn.Get()
		term, _ := a.searchText()
		if term == "" || s.Search.Artist.ID != "" || s.Client() == nil || strings.HasPrefix(strings.ToLower(term), "isrc:") || strings.Contains(term, "://") {
			return query{}
		}
		return query{term, s.SearchRegion(), s.ConnGen()}
	}, func(q, _ query) {
		menu.Set(nil)
		if q.term == "" || q.term == committed {
			committed = ""
			return
		}
		ui.OnCleanup(s.Suggest(q.term, func(terms []string) {
			menu.Set(&suggestionMenu{
				terms:  terms,
				active: ui.NewSignal(-1),
				choose: func(term string) {
					a.cancelPendingRouteJob()
					committed = term
					menu.Set(nil)
					s.SearchNow(term)
					in.ReplaceText(0, math.MaxInt, term)
				},
			})
		}))
	})
	ui.OnCleanup(func() { menu.Set(nil) })
	ui.DynamicOn(menu.Get, func(m *suggestionMenu) {
		if m == nil {
			return
		}
		ui.Column().Key("search-suggestions").KeepFocus().Style(
			style.Position(style.Absolute), style.Left(0), style.Right(0),
			style.Top(func() style.Length { return style.Px(height() + 8) }),
			uikit.PopoverPanelFrame(radiusTile), style.Padding(padTile-1), style.Gap(2), a.fadePresence(),
		).Children(func() {
			for i, term := range m.terms {
				ui.ButtonBase().TabStop(false).Label(term).Style(
					style.Width(style.Fill), style.Height(34), style.PaddingX(16), style.Gap(10),
					style.Radius(radiusControl), style.Align(style.Center), style.Justify(style.Start),
					style.Cursor(style.CursorPointer), style.Hover(style.Background(adaptiveInk.Wash)),
					style.Background(func() style.Color {
						if m.active.Get() == i {
							return adaptiveInk.Track
						}
						return style.Transparent
					}),
				).OnClick(func() { m.choose(term) }).Children(func() {
					ui.Icon(icSearch).Style(style.FontSize(14), style.TextColor(adaptiveInk.Muted))
					ui.Text(term).Style(style.FontSize(14), style.TextColor(adaptiveInk.Fg),
						style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
				})
			}
		})
	})
}

func (a *App) suggestionKey(key ui.TextKey) bool {
	m := a.sig.suggestions.Peek()
	if m == nil || key.Mods != 0 {
		return false
	}
	i := m.active.Peek()
	switch key.Key {
	case ui.KeyDown:
		m.active.Set(min(i+1, len(m.terms)-1))
	case ui.KeyUp:
		m.active.Set(max(i-1, -1))
	case ui.KeyEnter:
		if i < 0 {
			a.sig.suggestions.Set(nil)
			return false
		}
		m.choose(m.terms[i])
	case ui.KeyEscape:
		a.sig.suggestions.Set(nil)
	default:
		return false
	}
	return true
}
