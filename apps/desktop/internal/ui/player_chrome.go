package ui

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

// deckGlassPopoverFrame defines the unified Liquid Glass frame (radius, border,
// shadow, and interior padding) shared across Now Playing popovers.
var deckGlassPopoverFrame = s.Of(
	s.Padding(5), s.Gap(2), s.Radius(15),
	s.BorderWidth(1), s.BorderColor(deckWhite.Alpha(.17)),
	s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, .28)}),
)

// deckStreamPopover mounts a Liquid Glass popover shell anchored to trigger,
// pairing fadeEnter on the popover root with fadeExit on the glass card so
// MyGo's dismissal keeps the entire surface intact while fading out.
func (a *App) deckStreamPopover(trigger ui.Element, open *ui.Signal[bool], key string, placement ui.Placement, content func(), cardExtra ...s.Attr) {
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panel.Style(a.fadeMotion(uikit.FadeEnter))
		card := ui.Column().Key(key).Style(
			s.MaxWidth(func() s.Length { return s.Px(max(120, ui.Current().Size().Get().Width-24)) }),
			deckGlassPopoverFrame, a.fadeMotion(uikit.FadeExit),
		)
		if len(cardExtra) > 0 {
			card.Style(cardExtra...)
		}
		a.deckPopoverSurface(card)
		card.Children(content)
	}, placement)
}

type deckStreamRowSpec struct {
	key       string
	isLocal   bool
	title     string
	spec      string
	active    bool
	switching bool
	onClick   func()
}

// deckStreamRow renders one selectable rendition, audio-track, or caption row
// inside a Liquid Glass stream menu popover.
func (a *App) deckStreamRow(opt deckStreamRowSpec) {
	btn := ui.ButtonBase().Key(opt.key).Label(opt.title).OnClick(opt.onClick).Style(
		s.Width(s.Fill),
		s.Height(func() s.Length {
			if a.isTouch() {
				return s.Px(40)
			}
			return s.Px(31)
		}),
		s.Padding(0, 10), s.Gap(8), s.Radius(10),
		s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(deckWash)), s.Focused(s.Background(deckWash)),
	)
	btn.Children(func() {
		if opt.isLocal {
			ui.Icon(icDownloaded).Style(s.FontSize(13), s.TextColor(deckWhite.Alpha(.85)), s.NoShrink(true))
		}
		ui.Text(opt.title).Style(s.TextColor(deckWhite), s.FontSize(12.5), s.FontWeight(550), s.SingleLine(true))
		ui.Spacer()
		if opt.spec != "" {
			col := deckWhite.Alpha(.56)
			if opt.active {
				col = deckWhite.Alpha(.84)
			}
			ui.Text(opt.spec).Style(s.TextColor(col), s.FontSize(11), s.FontFeatures("tnum"), s.SingleLine(true))
		}
		ui.Box().Style(s.Width(14), s.Height(14), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
			if opt.switching {
				ui.Spinner().Style(s.FontSize(11), s.TextColor(deckWhite))
			} else {
				ui.Icon(icCheck).Style(s.FontSize(13), s.TextColor(deckWhite), s.When(func() bool { return !opt.active }, s.Opacity(0)))
			}
		})
	})
}

func deckStreamDivider() {
	ui.Box().Style(s.Height(1), s.Margin(3, 6), s.Background(deckWhite.Alpha(.10)))
}

func (a *App) deckStreamMoreButton(key string, hiddenCount int, loading bool, onClick func()) {
	deckStreamDivider()
	moreBtn := ui.ButtonBase().Key(key).Label(locales.PlayerMoreCodecs()).OnClick(onClick).Style(
		s.Width(s.Fill),
		s.Height(func() s.Length {
			if a.isTouch() {
				return s.Px(40)
			}
			return s.Px(30)
		}),
		s.Padding(0, 10), s.Gap(6), s.Radius(10),
		s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(deckWash)), s.Focused(s.Background(deckWash)),
	)
	moreBtn.Children(func() {
		ui.Text(locales.PlayerMoreCodecs()).Style(s.TextColor(deckWhite.Alpha(.86)), s.FontSize(12), s.FontWeight(550), s.SingleLine(true))
		ui.Spacer()
		if loading {
			ui.Spinner().Style(s.FontSize(11), s.TextColor(deckWhite.Alpha(.6)))
		} else if hiddenCount > 0 {
			ui.Text("+"+strconv.Itoa(hiddenCount)).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(deckWhite.Alpha(.50)), s.SingleLine(true))
		}
		ui.Icon(icForward).Style(s.FontSize(11), s.TextColor(deckWhite.Alpha(.50)), s.NoShrink(true))
	})
}

func (a *App) deckStreamMoreHeader(key string, onBack func(), rowExtra ...s.Attr) {
	row := ui.Row().Style(s.Height(28), s.Align(s.Center), s.Gap(4))
	if len(rowExtra) > 0 {
		row.Style(rowExtra...)
	}
	row.Children(func() {
		back := ui.ButtonBase().Key(key).Label(locales.PlayerMoreCodecs()).OnClick(onBack).Style(
			s.Height(26), s.Padding(0, 8, 0, 4), s.Gap(4), s.Radius(8), s.Align(s.Center),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(deckWash)), s.Focused(s.Background(deckWash)),
		)
		back.Children(func() {
			ui.Icon(icBack).Style(s.FontSize(12), s.TextColor(deckWhite.Alpha(.88)))
			ui.Text(locales.PlayerMoreCodecs()).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(deckWhite), s.SingleLine(true))
		})
	})
}

// slowBufferingNotice renders the frameless amber-dot slow-buffering hint
// shared by the audio deck and cinema video stage, keeping its own fade-and-rise
// animation while each stage supplies its anchor placement.
func (a *App) slowBufferingNotice(key string, placement ...s.Attr) {
	p := a.Player
	slowReveal := a.deckReveal(p.slow, 220*time.Millisecond, uikit.RevealEase)
	gone := func() bool { return !p.slow() && slowReveal() == 0 }
	attrs := make([]s.Attr, 0, len(placement)+5)
	attrs = append(attrs, placement...)
	attrs = append(attrs,
		s.Align(s.Center), s.Justify(s.Center), s.Gap(7),
		ui.LiveOpacity(slowReveal),
		ui.LivePose(func() s.Transform { return s.Transform{Y: (1 - slowReveal()) * 4} }),
	)
	ui.Row().Key(key).
		Hidden(gone).IgnoreInput(true).AccessHidden(gone).
		Style(attrs...).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true), s.Background(s.Hex("#f3b75e")))
		ui.Text(locales.PlayerSlowBuffering).Style(
			s.FontSize(12.5), s.FontWeight(500), s.LineHeight(1.4),
			s.SingleLine(true), s.Ellipsis("…"), s.TextColor(s.Hex("#ffe3b3")),
		)
	})
}

type transportSpec struct {
	edge   float32
	center float32
	skip   float32
	main   float32
	ink    s.Color
	modes  bool
	gap    float32
	fill   bool
	grow   bool
}

// transportControls renders the parameterized playback transport button group
// (optional shuffle/repeat + previous/play-pause/next) shared by the mini
// player, expanded audio deck, and video cinema capsule, returning the created
// interactive controls for edge-fade focus tracking.
func (p *Playback) transportControls(spec transportSpec) []ui.Element {
	row := ui.Row().Style(s.Justify(s.Center), s.Align(s.Center))
	if spec.grow {
		row.Style(s.Grow(1), s.Basis(0), s.Gap(spec.gap))
	} else {
		row.Style(s.NoShrink(true), s.Gap(spec.gap))
	}
	if spec.fill {
		row.Style(s.Width(s.Fill), s.Justify(s.SpaceBetween))
	}
	var btns []ui.Element
	row.Children(func() {
		if spec.modes {
			btns = append(btns, p.shuffleKey())
		}
		btns = append(btns, p.skipKey("previous", locales.PlayerPrevious(), spec.edge, spec.skip, spec.ink, -1, p.Previous))
		label := func() string {
			if p.Playing() {
				return locales.PlayerPause()
			}
			return locales.PlayerPlay()
		}
		toggle := transportKey("toggle", spec.center, p.toggle).Label(label).KeyShortcuts(0, ui.KeySpace)
		toggle.Children(func() {
			p.transportIcon(spec.main, spec.ink)
		})
		btns = append(btns, toggle)
		btns = append(btns, p.skipKey("next", locales.PlayerNext(), spec.edge, spec.skip, spec.ink, 1, func() { p.Send("next", 0) }))
		if spec.modes {
			btns = append(btns, p.repeatKey())
		}
	})
	return btns
}
