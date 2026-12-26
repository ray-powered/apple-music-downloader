package uikit

import (
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
)

var (
	popupCloseMu    sync.Mutex
	popupCloseDepth = map[*ui.Context]int{}
)

func markPopupClosing(c *ui.Context) {
	if c == nil {
		return
	}
	popupCloseMu.Lock()
	popupCloseDepth[c]++
	popupCloseMu.Unlock()
}

func unmarkPopupClosing(c *ui.Context) {
	if c == nil {
		return
	}
	popupCloseMu.Lock()
	if n := popupCloseDepth[c]; n <= 1 {
		delete(popupCloseDepth, c)
	} else {
		popupCloseDepth[c] = n - 1
	}
	popupCloseMu.Unlock()
}

func isPopupClosing(c *ui.Context) bool {
	if c == nil {
		return false
	}
	popupCloseMu.Lock()
	n := popupCloseDepth[c]
	popupCloseMu.Unlock()
	return n > 0
}

// Canonical Desktop UI Primitives Catalog
// =======================================
// Reuse existing primitives before writing raw ui.Row / ui.Column / ui.Box
// styling with Background + Radius + Padding or numeric Radius(...) literals
// (enforced statically by tools/repocheck/desktop_test.go):
//
//   Cards & Settings Surfaces:
//     card()                              parts.go              radiusCard (24), adaptiveInk.Raise, padCard (16)
//     settingsCard()                      settings_controls.go  radiusTile (16), adaptiveInk.Raise
//     settingsGroupCard(key)              settings_controls.go  settingsCard + Padding(4, padCard)
//     settingsGroup(key, rows)            settings_controls.go  settingsGroupCard + hairline settingsRows
//     settingsNoticeCard(key, ...)        primitives.go         settingsCard-matched section notice card
//     settingsNoticeRow(key, body, ...)   primitives.go         settingsCard-matched single-row section notice
//
//   Inline Banners, Inset Wells & Input/Editor Boxes (inside cards, forms, dialogs, wizards):
//     inlineBanner(key, tone, ...)        primitives.go         horizontal radiusControl (8) tinted/surface banner
//     inlineBannerColumn(key, tone, ...)  primitives.go         vertical radiusControl (8) callout/advice panel
//     insetRow(key, ...)                  primitives.go         horizontal radiusControl (8) inset option/summary row
//     insetWell(key, ...)                 primitives.go         vertical radiusControl (8) recessed well
//     editorBox(key, ...)                 primitives.go         bordered radiusControl (8) Raise2 multiline editor box
//     inputRowBox(key, ...)               primitives.go         bordered radiusControl (8) Raise2 single-line input box
//     bindInputFocusFrame(frame, in, ...) primitives.go         outward focus ring, frame-bounded hit slop, and full-frame scroll reveal for framed inputs
//     fieldBox / fieldBoxUnit / fieldBoxSecret  settings.go     standard text/unit/secret input fields
//
//   Icon Tiles, Controls, Pills & Overlays:
//     iconWell(size, bg, ...)             primitives.go         rounded-square icon tile using theme radius tokens
//     iconWellFn(size, bgFn, ...)         primitives.go         reactive-color variant of iconWell
//     button / buttonOff / buttonRoom / buttonRooms  parts.go
//     pill / tag / regionTag              parts.go
//     a.dialogBase(openSig, build)        scroll.go             canonical modal shell (opaque adaptiveInk.Dialog + float scrim/shadow; never ui.Dialog directly)
//     a.dialogWidth(desktop)              scroll.go             responsive modal width (Fill on phone, fixed DIP on desktop)
//     popoverPanelFrame(radius)           primitives.go         canonical opaque floating dropdown/menu surface (adaptiveInk.Popover + Line2 + shadow)
//     dialogScroll(key, extra...)         scroll.go             dialog/sheet/popover ScrollView with 3 DIP outward focus-ring bleed (never bare ui.ScrollView)
//     a.glassSurface(el)                  theme.go              wallpaper translucent surface treatment
//     a.revealMotion / a.settingsReveal   settings_controls.go  in-flow smooth reveal/collapse motion
//
//   Corner Radius Tokens (theme.go — never hardcode numeric radii in business views):
//     radiusCard (24) > radiusTile/radiusWell/radiusCover (16) > radiusMenu (12)
//     > radiusControl (8) > radiusInner (4) ; radiusFull (999) for pills/circles.

// bannerTone selects the semantic surface tint for inlineBanner and inlineBannerColumn.
type bannerTone int

const (
	BannerNeutral bannerTone = iota
	BannerAccent
	BannerWarn
	BannerOK
	BannerBad
	BannerSurface
)

func bannerToneSurface(tone bannerTone) (bg, border style.Color) {
	switch tone {
	case BannerAccent:
		return uitheme.AdaptiveInk.AccentSoft, style.Color{}
	case BannerWarn:
		return uitheme.AdaptiveInk.WarnSoft, style.Color{}
	case BannerOK:
		return uitheme.AdaptiveInk.OKSoft, style.Color{}
	case BannerBad:
		return uitheme.AdaptiveInk.BadSoft, style.Color{}
	case BannerSurface:
		return uitheme.AdaptiveInk.Raise, uitheme.AdaptiveInk.Line
	default:
		return uitheme.AdaptiveInk.Wash, style.Color{}
	}
}

func withOptionalKey(el ui.Element, key any) ui.Element {
	if key != nil && key != "" {
		return el.Key(key)
	}
	return el
}

// SettingsNoticeCard creates a top-level Settings section notice card sharing
// settingsGroupCard()'s exact radius (radiusTile), surface (adaptiveInk.Raise),
// and horizontal content inset (padCard) so it aligns seamlessly with adjacent
// settingsGroupCard blocks.
func SettingsNoticeCard(key any, extra ...style.Attr) ui.Element {
	el := withOptionalKey(SettingsCard(), key).Style(style.Padding(4, uitheme.PadCard), style.Gap(0))
	if len(extra) > 0 {
		el.Style(extra...)
	}
	return el
}

// SettingsNoticeRow renders a single-row top-level Settings section notice
// inside settingsNoticeCard so radius, surface, padding, and row height always
// match neighboring settingsGroupCard sections.
func SettingsNoticeRow(key any, body func(), extra ...style.Attr) ui.Element {
	return SettingsNoticeCard(key, extra...).Children(func() {
		ui.Row().Style(
			style.Width(style.Fill), style.Padding(8, 0), style.MinHeight(SettingsRowHeight),
			style.Gap(12), style.Align(style.Center), style.AlignContent(style.Center), style.Wrap(true),
		).Children(body)
	})
}

// InlineBanner creates a horizontal tinted or surface notice bar (radiusControl)
// meant to sit inside cards, settings groups, modals, or wizard steps.
func InlineBanner(key any, tone bannerTone, extra ...style.Attr) ui.Element {
	bg, border := bannerToneSurface(tone)
	attrs := make([]style.Attr, 0, 8+len(extra))
	attrs = append(attrs,
		style.Width(style.Fill),
		style.Radius(uitheme.RadiusControl),
		style.Background(bg),
		style.Padding(8, 12),
		style.Gap(10),
		style.Align(style.Center),
	)
	if border.IsSet() {
		attrs = append(attrs, style.BorderWidth(1), style.BorderColor(border))
	}
	attrs = append(attrs, extra...)
	return withOptionalKey(ui.Row(), key).Style(attrs...)
}

// InlineBannerColumn creates a vertical tinted or surface callout panel
// (radiusControl) for multi-line explanations or action panels inside a view.
func InlineBannerColumn(key any, tone bannerTone, extra ...style.Attr) ui.Element {
	bg, border := bannerToneSurface(tone)
	attrs := make([]style.Attr, 0, 7+len(extra))
	attrs = append(attrs,
		style.Width(style.Fill),
		style.Radius(uitheme.RadiusControl),
		style.Background(bg),
		style.Padding(10, 12),
		style.Gap(6),
	)
	if border.IsSet() {
		attrs = append(attrs, style.BorderWidth(1), style.BorderColor(border))
	}
	attrs = append(attrs, extra...)
	return withOptionalKey(ui.Column(), key).Style(attrs...)
}

// InsetRow creates a subtle recessed horizontal row (radiusControl) inside a
// card or dialog, such as an auxiliary option toggle or summary strip.
func InsetRow(key any, extra ...style.Attr) ui.Element {
	attrs := make([]style.Attr, 0, 5+len(extra))
	attrs = append(attrs,
		style.Radius(uitheme.RadiusControl),
		style.Background(uitheme.AdaptiveInk.Wash),
		style.Padding(8, 10),
		style.Gap(10),
		style.Align(style.Center),
	)
	attrs = append(attrs, extra...)
	return withOptionalKey(ui.Row(), key).Style(attrs...)
}

// InsetWell creates a subtle recessed vertical container (radiusControl) inside
// a card or dialog.
func InsetWell(key any, extra ...style.Attr) ui.Element {
	attrs := make([]style.Attr, 0, 4+len(extra))
	attrs = append(attrs,
		style.Radius(uitheme.RadiusControl),
		style.Background(uitheme.AdaptiveInk.Wash),
		style.Padding(8, 10),
		style.Gap(6),
	)
	attrs = append(attrs, extra...)
	return withOptionalKey(ui.Column(), key).Style(attrs...)
}

// EditorBox creates a bordered multiline editor container (radiusControl,
// adaptiveInk.Raise2, adaptiveInk.Line2).
func EditorBox(key any, extra ...style.Attr) ui.Element {
	attrs := make([]style.Attr, 0, 5+len(extra))
	attrs = append(attrs,
		style.Radius(uitheme.RadiusControl),
		style.Background(uitheme.AdaptiveInk.Raise2),
		style.BorderWidth(1),
		style.BorderColor(uitheme.AdaptiveInk.Line2),
		style.Padding(8, 10),
	)
	attrs = append(attrs, extra...)
	return withOptionalKey(ui.Column(), key).Style(attrs...)
}

// InputRowBox creates a bordered single-line input wrapper row (radiusControl,
// adaptiveInk.Raise2, adaptiveInk.Line2).
func InputRowBox(key any, extra ...style.Attr) ui.Element {
	attrs := make([]style.Attr, 0, 5+len(extra))
	attrs = append(attrs,
		style.Radius(uitheme.RadiusControl),
		style.Background(uitheme.AdaptiveInk.Raise2),
		style.BorderWidth(1),
		style.BorderColor(uitheme.AdaptiveInk.Line2),
		style.Align(style.Center),
	)
	attrs = append(attrs, extra...)
	return withOptionalKey(ui.Row(), key).Style(attrs...)
}

// InputFrameBorderHitSlop covers the 1px outer border of full-height
// single-line boxes without bleeding into sibling controls; editorFrameHitSlop
// covers editorBox's 8–10 DIP padding plus 1px border.
const (
	InputFrameBorderHitSlop = 1
	EditorFrameHitSlop      = 11
)

func focusRingReach(c *ui.Context) float32 {
	if c == nil {
		return DialogFocusRingBleed
	}
	th := ui.Untrack(c.Theme)
	if th == nil {
		return DialogFocusRingBleed
	}
	w := th.FocusRingWidth
	if w <= 0 {
		w = 2
	}
	return max(th.FocusRingOffset+w, 0)
}

// revealFocusFrame scrolls ancestor scroll containers around frame so its
// full border box plus outward focus ring remain unclipped.
func revealFocusFrame(c *ui.Context, frame ui.Element) {
	if !frame.Valid() {
		return
	}
	lay := frame.LayoutBounds()
	if lay.W <= 0 || lay.H <= 0 {
		frame.ScrollIntoView(ui.ScrollIntoViewOptions{})
		return
	}
	shown := frame.Bounds()
	if shown.W <= 0 || shown.H <= 0 {
		shown = lay
	}
	reach := focusRingReach(c)
	if k := shown.H / lay.H; k > 0 {
		reach *= k
	}
	frame.Reveal(ui.Rect{
		X: shown.X - lay.X - reach,
		Y: shown.Y - lay.Y - reach,
		W: shown.W + 2*reach,
		H: shown.H + 2*reach,
	})
}

func FocusInputFrame(c *ui.Context, frame ui.Element, in *ui.TextInputElement) {
	if in == nil {
		return
	}
	in.Focus()
	if in.Focused() {
		revealFocusFrame(c, frame)
	}
}

// BindInputFocusFrame pairs a bordered frame with its inner text input
// (FocusRing(false)): paints frame's outward focus ring when show() is true,
// clamps optional HitSlop to frame.LayoutBounds(), and reveals frame+ring on
// keyboard focus moves or primary pointer release (keeping drags/pans steady).
func BindInputFocusFrame(frame, input ui.Element, radius, hitSlop float32, show func() bool) {
	c := ui.Current()
	if hitSlop > 0 {
		input.Style(style.HitSlop(hitSlop))
		input.HitTest(func(x, y float32, r ui.Rect) bool {
			pt := ui.Point{X: x, Y: y}
			return r.Contains(pt) || (frame.Valid() && frame.LayoutBounds().Contains(pt))
		})
	}

	var on, pointerDown, revealOnUp bool
	frame.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button == 0 {
				pointerDown = true
			}
		case ui.InputPointerUp:
			if ev.Button == 0 || ev.Canceled {
				pointerDown = false
			}
		}
	})
	frame.OnPressInside(func() { pointerDown = false })
	input.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				revealOnUp = true
			}
		case ui.PointerRelease:
			if ev.Button == 0 && revealOnUp {
				revealOnUp = false
				if ui.Untrack(show) {
					revealFocusFrame(c, frame)
				}
			}
		case ui.PointerCancel:
			revealOnUp = false
		}
	})
	ui.Effect(func() {
		next := show()
		becameOn := next && !on
		if next != on {
			on = next
			frame.Repaint()
		}
		if !becameOn {
			return
		}
		if pointerDown {
			revealOnUp = true
			return
		}
		if isPopupClosing(c) {
			return
		}
		revealFocusFrame(c, frame)
	})
	frame.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if on {
			p.FocusRing(r, radius)
		}
	})
}

// AfterNextFrame runs fn once after the next laid-out frame. Unlike raw
// ui.AfterFrame (which repeats on every subsequent frame until cleanup), it
// never re-fires or steals focus after its single execution.
func AfterNextFrame(fn func()) {
	done := false
	ui.AfterFrame(func() {
		if done {
			return
		}
		done = true
		fn()
	})
}

// PopoverPanelFrame applies the canonical opaque floating surface, hairline
// border, and elevation shadow shared by dropdown and menu popups over any
// theme, blocking sharp underlying page content in translucent wallpaper themes.
func PopoverPanelFrame(radius float32) style.Attr {
	return style.Of(
		style.Radius(radius),
		style.Background(uitheme.AdaptiveInk.Popover),
		style.BorderWidth(1),
		style.BorderColor(uitheme.AdaptiveInk.Line2),
		style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: style.RGBA(0, 0, 0, 0.3)}),
	)
}

// iconWellRadius maps a square icon tile size to the nearest theme radius token
// so icon wells never scatter ad-hoc numeric radii across views.
func iconWellRadius(size float32) float32 {
	switch {
	case size >= 52:
		return uitheme.RadiusCover
	case size >= 40:
		return uitheme.RadiusMenu
	case size >= 28:
		return uitheme.RadiusControl
	default:
		return uitheme.RadiusInner
	}
}

// IconWell creates a centered rounded-square icon tile using theme radius tokens.
func IconWell(size float32, bg style.Color, extra ...style.Attr) ui.Element {
	attrs := make([]style.Attr, 0, 7+len(extra))
	attrs = append(attrs,
		style.Width(size),
		style.Height(size),
		style.Radius(iconWellRadius(size)),
		style.NoShrink(true),
		style.Background(bg),
		style.Align(style.Center),
		style.Justify(style.Center),
	)
	attrs = append(attrs, extra...)
	return ui.Box().Style(attrs...)
}

// IconWellFn is iconWell with a reactive background color callback.
func IconWellFn(size float32, bg func() style.Color, extra ...style.Attr) ui.Element {
	attrs := make([]style.Attr, 0, 7+len(extra))
	attrs = append(attrs,
		style.Width(size),
		style.Height(size),
		style.Radius(iconWellRadius(size)),
		style.NoShrink(true),
		style.Background(bg),
		style.Align(style.Center),
		style.Justify(style.Center),
	)
	attrs = append(attrs, extra...)
	return ui.Box().Style(attrs...)
}

// SkeletonPulse returns a shared breathing opacity attribute for skeleton
// placeholders, falling back to a steady opacity under ReduceMotion or when
// the window is hidden.
func SkeletonPulse() style.Attr {
	if c := ui.Current(); c != nil && ui.Untrack(func() bool { return c.Preferences().ReduceMotion || c.WindowHidden().Get() }) {
		return style.Opacity(0.75)
	}
	pulse := ui.Loop(1400*time.Millisecond, ui.Bounce(ui.EaseInOut))
	return ui.LiveOpacity(func() float32 { return 0.55 + 0.45*pulse.Get() })
}

// Skeleton is a translucent, shimmering placeholder bar. All skeleton shapes
// derive from foreground-alpha ink (Wash / Track) rather than opaque surface
// tokens (Raise) so they blend uniformly over both solid and wallpaper themes.
func Skeleton(w, h float32) ui.Element {
	widthAttr := style.Width(style.Fill)
	if w > 0 {
		widthAttr = style.Width(w)
	}
	return ui.Box().Style(
		widthAttr, style.Height(h), style.Radius(uitheme.RadiusInner), style.Background(uitheme.AdaptiveInk.Track),
		SkeletonPulse(),
	)
}

// SkeletonCard is a translucent card-shaped skeleton container matching card()'s
// padding and radius without using opaque adaptiveInk.Raise.
func SkeletonCard() ui.Element {
	return ui.Column().Style(
		style.Padding(uitheme.PadCard), style.Gap(10), style.Radius(uitheme.RadiusCard),
		style.Background(uitheme.AdaptiveInk.Wash),
	)
}
