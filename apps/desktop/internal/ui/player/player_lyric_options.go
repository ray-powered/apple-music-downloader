package player

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

var icLyricDetail = uitheme.Icon(`<path d="M1.3 3.6h8M5.3 1.5v2M8 3.6c-.7 3.8-3.3 6-6.3 7.5M3.2 6c.7 1.6 2.2 3.2 3.8 4.1M8 14.4l3.2-8.1 3.3 8.1M9.1 11.9h4.3"/>`)

// Keep the language control next to the lyrics rather than changing the
// meaning of the lyrics / queue switch. Each choice reflows the current
// page around the playing line without sending a transport command.
func (a View) lyricOptions(detail *ui.Signal[string], open *ui.Signal[bool]) ui.Element {
	p := a.Player()
	hidden := func() bool { return p.Pane.Get() != LyricsPane }
	ui.Watch(func() bool { return hidden() || !p.Expanded.Get() }, func(hide, _ bool) {
		if hide {
			open.Set(false)
		}
	})
	// Availability belongs to this song, the preference to the listener.
	// Don't reset a saved choice when an instrumental or a plain LRC plays.
	type options struct{ pronunciation, translation bool }
	offered := ui.NewMemo(func() options {
		var o options
		for _, line := range p.Lines.Get() {
			o.pronunciation = o.pronunciation || lyricExtra(line, "pronunciation") != ""
			o.translation = o.translation || lyricExtra(line, "translation") != ""
			if o.pronunciation && o.translation {
				break
			}
		}
		return o
	})
	available := func(choice string) bool {
		switch choice {
		case "pronunciation":
			return offered.Get().pronunciation
		case "translation":
			return offered.Get().translation
		}
		return choice == ""
	}
	effectiveFor := func(pref string) string {
		if pref != "" && available(pref) {
			return pref
		}
		return ""
	}
	// Drive SelectBase and the checkmark from the song's effective choice so a
	// disabled option never keeps a bogus checkmark while SelectBase focuses Off,
	// while still preserving the user's saved preference in detail.
	effective := ui.NewSignal(ui.Untrack(func() string { return effectiveFor(detail.Get()) }))
	ui.Watch(func() string {
		return effectiveFor(detail.Get())
	}, func(next, _ string) {
		if effective.Peek() != next {
			effective.Set(next)
		}
	})
	var trigger ui.Element
	visible := a.DeckReveal(func() bool { return !hidden() }, 200*time.Millisecond, ui.EaseInOut)
	GlassRow().Hidden(func() bool { return hidden() && visible() == 0 }).IgnoreInput(hidden).AccessHidden(hidden).
		Style(ui.LiveOpacity(visible), ui.LivePose(func() s.Transform { return s.Transform{X: (1 - visible()) * 8} })).Children(func() {
		sel := ui.SelectBaseOpen(effective, open)
		currentLabel := func() string {
			switch effective.Get() {
			case "pronunciation":
				return locales.PlayerPronunciation()
			case "translation":
				return locales.PlayerTranslation()
			default:
				return locales.PlayerOff()
			}
		}
		on := func() bool { return open.Get() || effective.Get() != "" }
		trigger = styleDeckTool(sel.Trigger.Key("player-lyric-detail").Label(locales.PlayerLyricDetail()), icLyricDetail, on)
		uikit.BindSelectA11y(trigger, locales.PlayerLyricDetail(), sel.Open, currentLabel)
		trigger.OnChange(func() {
			chosen := effective.Peek()
			detail.Set(chosen)
			next := a.Settings()
			next.LyricDetail = chosen
			a.SettingsDraft().LyricDetail = next.LyricDetail
			a.Actions().ApplySettings(next)
		})
		sel.Popup(func(panel ui.Element) {
			panel.Style(s.MinWidth(148), deckGlassPopoverFrame)
			a.deckPopoverSurface(panel)
			for _, choice := range []uikit.SettingsChoice{{Value: "", Label: locales.PlayerOff()}, {Value: "pronunciation", Label: locales.PlayerPronunciation()}, {Value: "translation", Label: locales.PlayerTranslation()}} {
				item := sel.Item(choice.Value).Label(choice.Label).Disabled(func() bool { return !available(choice.Value) })
				item.Style(
					s.Height(func() s.Length {
						if a.IsTouch() {
							return s.Px(40)
						}
						return s.Px(31)
					}),
					s.Padding(0, 10), s.Align(s.Center), s.Gap(10), s.Radius(10),
					uikit.StPointerCursor, s.Focused(s.Background(deckWash)), s.Hover(s.Background(deckWash)), s.Disabled(s.Opacity(.42)))
				item.Children(func() {
					ui.Text(choice.Label).Style(s.TextColor(DeckWhite), s.FontSize(13), s.FontWeight(550), s.Grow(1))
					ui.Icon(uitheme.IcCheck).Style(s.FontSize(13), s.TextColor(DeckWhite), s.When(func() bool { return effective.Get() != choice.Value }, s.Opacity(0)))
				})
			}
		}, ui.Placement{Side: ui.SideTop, Offset: 9, EdgeMargin: 20})
	})
	return trigger
}
