package ui

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
)

const (
	suggestionRowHeight  = 34
	suggestionRowGap     = 2
	suggestionHeightDur  = 200 * time.Millisecond
	suggestionFadeInDur  = 180 * time.Millisecond
	suggestionFadeOutDur = 160 * time.Millisecond
)

var (
	suggestionHeightAnim = ui.Animation{Duration: suggestionHeightDur, Ease: uikit.RevealEase}
	suggestionFadeIn     = ui.Animation{Duration: suggestionFadeInDur, Ease: uikit.RevealEase}
	suggestionFadeOut    = ui.Animation{Duration: suggestionFadeOutDur, Ease: uikit.RevealEase}
)

func suggestionPanelHeight(count int) float32 {
	if count <= 0 {
		return 0
	}
	return 2*padTile + float32(count)*suggestionRowHeight + float32(count-1)*suggestionRowGap
}

type suggestionTerms struct {
	items [store.SuggestionLimit]string
	n     int
}

func makeSuggestionTerms(terms []string) suggestionTerms {
	var out suggestionTerms
	out.n = copy(out.items[:], terms)
	return out
}

type suggestionMenu struct {
	terms  []string
	active *ui.Signal[int]
	choose func(string)
}

func (a *App) suggestionsShown() bool {
	return a.sig.suggestions.Get() != nil || (a.sig.suggestionsVis != nil && a.sig.suggestionsVis.Get())
}

func (a *App) dismissSuggestions() {
	if a.cancelSuggestions != nil {
		a.cancelSuggestions()
		a.cancelSuggestions = nil
	}
	if a.sig.suggestions != nil && a.sig.suggestions.Peek() != nil {
		a.sig.suggestions.Set(nil)
	}
}

// Keep the menu in the field's coordinate system so it follows both the
// docking animation and changes to the height of the multi-line editor.
// Updates replace rows in place and smoothly resize the panel height instead
// of tearing down and remounting the popup on every keystroke.
func (a *App) fieldSuggestions(in *ui.TextAreaElement, height func() float32) {
	c := ui.Current()
	s, menu := a.Store, a.sig.suggestions
	motionOn := func() bool {
		return a.PageMotion && !c.Preferences().ReduceMotion
	}

	var initTerms suggestionTerms
	initFade := float32(0)
	initH := float32(0)
	if cur := menu.Peek(); cur != nil && len(cur.terms) > 0 {
		initTerms = makeSuggestionTerms(cur.terms)
		initFade = 1
		initH = suggestionPanelHeight(len(cur.terms))
	}
	shownTerms := ui.NewSignal(initTerms)
	openProg := ui.NewAnimated(initFade, suggestionFadeIn)
	heightAnim := ui.NewAnimated(initH, suggestionHeightAnim)

	type query struct {
		term, region string
		conn         uint64
	}
	var committed string
	var reqGen uint64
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
	}, func(q, prev query) {
		if a.cancelSuggestions != nil {
			a.cancelSuggestions()
			a.cancelSuggestions = nil
		}
		if q.term == "" || q.term == committed {
			committed = ""
			if menu.Peek() != nil {
				menu.Set(nil)
			}
			return
		}
		if prev.term != "" && (q.region != prev.region || q.conn != prev.conn) {
			if menu.Peek() != nil {
				menu.Set(nil)
			}
		} else if cur := menu.Peek(); cur != nil && cur.active.Peek() != -1 {
			cur.active.Set(-1)
		}

		reqGen++
		gen := reqGen
		cancel := s.Suggest(q.term, func(terms []string) {
			if len(terms) == 0 {
				if menu.Peek() != nil {
					menu.Set(nil)
				}
				return
			}
			menu.Set(&suggestionMenu{
				terms:  terms,
				active: ui.NewSignal(-1),
				choose: func(term string) {
					a.cancelPendingRouteJob()
					committed = term
					a.dismissSuggestions()
					s.SearchNow(term)
					in.ReplaceText(0, math.MaxInt, term)
				},
			})
		})
		a.cancelSuggestions = cancel
		ui.OnCleanup(func() {
			cancel()
			if reqGen == gen {
				a.cancelSuggestions = nil
			}
		})
	})

	type panelState struct {
		menu   *suggestionMenu
		motion bool
	}
	ui.Watch(func() panelState {
		return panelState{menu: menu.Get(), motion: motionOn()}
	}, func(next, prev panelState) {
		if !next.motion {
			if next.menu == nil {
				openProg.Jump(0)
				return
			}
			shownTerms.Set(makeSuggestionTerms(next.menu.terms))
			heightAnim.Jump(suggestionPanelHeight(len(next.menu.terms)))
			openProg.Jump(1)
			return
		}
		if next.menu == nil {
			if openProg.Target() > 0 || openProg.Peek() > 0 {
				a.beginMotionCapture("Suggestions close", suggestionFadeOutDur+40*time.Millisecond)
				openProg.Animate(0, a.tune.slowed(suggestionFadeOut))
			}
			return
		}
		shownTerms.Set(makeSuggestionTerms(next.menu.terms))
		targetH := suggestionPanelHeight(len(next.menu.terms))
		if prev.menu == nil && openProg.Peek() <= 0 {
			heightAnim.Jump(targetH)
			a.beginMotionCapture("Suggestions open", suggestionFadeInDur+40*time.Millisecond)
			openProg.Animate(1, a.tune.slowed(suggestionFadeIn))
			return
		}
		if heightAnim.Peek() <= 0 {
			heightAnim.Jump(targetH)
		} else if math.Abs(float64(heightAnim.Target()-targetH)) > 0.5 {
			a.beginMotionCapture("Suggestions resize", suggestionHeightDur+40*time.Millisecond)
			heightAnim.Animate(targetH, a.tune.slowed(suggestionHeightAnim))
		}
		if openProg.Target() < 1 {
			openProg.Animate(1, a.tune.slowed(suggestionFadeIn))
		}
	})

	isShown := func() bool {
		if !motionOn() {
			return menu.Get() != nil
		}
		return menu.Get() != nil || openProg.Get() > 0
	}
	ui.Watch(isShown, func(on, _ bool) {
		if a.sig.suggestionsVis != nil && a.sig.suggestionsVis.Peek() != on {
			a.sig.suggestionsVis.Set(on)
		}
	})
	ui.OnCleanup(func() {
		a.dismissSuggestions()
		if a.sig.suggestionsVis != nil {
			a.sig.suggestionsVis.Set(false)
		}
	})

	closing := func() bool { return menu.Get() == nil }
	ui.Show(isShown, func() {
		panel := ui.Column().Key("search-suggestions").KeepFocus().
			Disabled(closing).
			DimDisabled(false).
			AccessHidden(closing).
			Style(
				style.Position(style.Absolute), style.Left(0), style.Right(0),
				style.Top(func() style.Length { return style.Px(height() + 8) }),
				style.Height(func() style.Length {
					if !motionOn() {
						return style.Px(suggestionPanelHeight(shownTerms.Get().n))
					}
					return style.Px(uikit.SnapAnimatedHeight(c, max(0, heightAnim.Get()), heightAnim.Target()))
				}),
				uikit.PopoverPanelFrame(radiusTile), style.Padding(padTile-1),
				ui.LiveOpacity(func() float32 {
					if !motionOn() {
						if menu.Get() != nil {
							return 1
						}
						return 0
					}
					return openProg.Get()
				}),
			)
		a.suggestionsPanel = panel
		ui.OnCleanup(func() {
			if a.suggestionsPanel == panel {
				a.suggestionsPanel = ui.Element{}
			}
		})
		panel.Children(func() {
			ui.Column().Key("search-suggestions-clip").Style(
				style.Width(style.Fill),
				style.Grow(1),
				style.MinHeight(0),
				style.Overflow(style.Clip),
				style.Radius(radiusControl),
				style.Gap(suggestionRowGap),
			).Children(func() {
				for i := range store.SuggestionLimit {
					idx := i
					ui.Show(func() bool {
						return idx < shownTerms.Get().n
					}, func() {
						termFn := func() string {
							st := shownTerms.Get()
							if idx < st.n {
								return st.items[idx]
							}
							return ""
						}
						ui.ButtonBase().TabStop(false).Label(termFn).Style(
							style.Width(style.Fill), style.Height(suggestionRowHeight), style.NoShrink(true),
							style.PaddingX(16), style.Gap(10),
							style.Radius(radiusControl), style.Align(style.Center), style.Justify(style.Start),
							style.Cursor(style.CursorPointer), style.Hover(style.Background(adaptiveInk.Wash)),
							style.Background(func() style.Color {
								if m := menu.Get(); m != nil && m.active.Get() == idx {
									return adaptiveInk.Track
								}
								return style.Transparent
							}),
						).OnClick(func() {
							if m := menu.Peek(); m != nil && idx < len(m.terms) {
								m.choose(m.terms[idx])
							}
						}).Children(func() {
							ui.Icon(icSearch).Style(style.FontSize(14), style.TextColor(adaptiveInk.Muted))
							ui.Text(termFn).Style(style.FontSize(14), style.TextColor(adaptiveInk.Fg),
								style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						})
					})
				}
			})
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
			a.dismissSuggestions()
			return false
		}
		m.choose(m.terms[i])
	case ui.KeyEscape:
		a.dismissSuggestions()
	default:
		return false
	}
	return true
}
