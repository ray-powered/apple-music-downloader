package uikit

import (
	"github.com/egoist/mygo/style"

	uitheme "amdl/apps/desktop/internal/ui/theme"
)

// Package-level pre-decoded style bundles interned once per window by MyGo's
// styleTable. Every color references adaptiveInk (package-level style.LightDark
// tokens) so these bundles follow Light <-> Dark changes at paint time with
// zero bindings and zero per-frame decoding.
//
// Locale-dependent typography (Latin vs. CJK) is split into separate constant
// bundles chosen at runtime via isCJK() so live locale switches stay accurate.
var (
	// Typography bundles.
	StLabelLatin = style.Of(
		style.FontSize(11), style.FontWeight(600), style.LetterSpacing(0.77),
		style.TextColor(uitheme.AdaptiveInk.Faint), style.SingleLine(true),
	)
	StLabelCJK = style.Of(
		style.FontSize(11), style.FontWeight(600), style.LetterSpacing(0.2),
		style.TextColor(uitheme.AdaptiveInk.Faint), style.SingleLine(true),
	)
	stTagTextMono = style.Of(
		style.Font(uitheme.MonoFont), style.FontSize(10), style.FontWeight(600), style.FontFeatures("tnum"),
	)
	stTagTextCJK = style.Of(
		style.FontSize(10), style.FontWeight(600), style.FontFeatures("tnum"),
	)
	stMono105 = style.Of(
		style.Font(uitheme.MonoFont), style.FontSize(10.5), style.FontWeight(500),
		style.FontFeatures("tnum"), style.SingleLine(true),
	)
	stMono11 = style.Of(
		style.Font(uitheme.MonoFont), style.FontSize(11), style.FontWeight(500),
		style.FontFeatures("tnum"), style.SingleLine(true),
	)
	stMono12 = style.Of(
		style.Font(uitheme.MonoFont), style.FontSize(12), style.FontWeight(500),
		style.FontFeatures("tnum"), style.SingleLine(true),
	)
	stMetaCJK105 = style.Of(
		style.FontSize(10.5), style.FontWeight(500),
		style.FontFeatures("tnum"), style.SingleLine(true),
	)
	stMetaCJK11 = style.Of(
		style.FontSize(11), style.FontWeight(500),
		style.FontFeatures("tnum"), style.SingleLine(true),
	)
	stMetaCJK12 = style.Of(
		style.FontSize(12), style.FontWeight(500),
		style.FontFeatures("tnum"), style.SingleLine(true),
	)
	StRowSub   = style.Of(style.FontSize(12), style.Ellipsis("…"), style.SingleLine(true))
	StRowTitle = style.Of(
		style.FontSize(13.5), style.FontWeight(600),
		style.Ellipsis("…"), style.SingleLine(true),
	)
	StSmallCardTitle = style.Of(
		style.FontSize(11), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Muted),
	)

	// Pills, tags, and chips.
	stPillBase = style.Of(
		style.Height(20), style.Padding(0, 8, 0, 8), style.Gap(5),
		style.Radius(uitheme.RadiusInner), style.Align(style.Center),
	)
	StPillText = style.Of(
		style.FontSize(11), style.FontWeight(600), style.SingleLine(true),
	)
	StTagBase = style.Of(
		style.Height(18), style.Padding(0, 6, 0, 6), style.Radius(uitheme.RadiusInner),
		style.Align(style.Center), style.NoShrink(true),
	)
	stWarnTag = style.Of(
		StTagBase,
		style.Background(uitheme.AdaptiveInk.Warn.Alpha(0.18)),
		style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Warn.Alpha(0.55)),
	)
	stChipBase = style.Of(
		style.Padding(2, 7, 2, 7), style.Radius(uitheme.RadiusInner), style.Background(uitheme.AdaptiveInk.Track),
	)

	// Interactive cursor and single-line text input bundles. Disabled states
	// automatically restore the default arrow (including via an ancestor's
	// Disabled flag) with zero per-control reactive bindings.
	StPointerCursor = style.Of(
		style.Cursor(style.CursorPointer),
		style.Disabled(style.Cursor(style.CursorDefault)),
	)
	StTextCursor = style.Of(
		style.Cursor(style.CursorText),
		style.Disabled(style.Cursor(style.CursorDefault)),
	)
	StSingleLineInput = style.Of(
		style.Grow(1), style.Shrink(1), style.MinWidth(0),
		style.Height(style.Fill), style.Overflow(style.Clip),
		StTextCursor,
	)

	// Buttons.
	stBtnBase = style.Of(
		style.Height(30), style.Padding(0, 12, 0, 12), style.Gap(6),
		style.Radius(uitheme.RadiusControl), style.Align(style.Center), style.Justify(style.Center),
		StPointerCursor,
	)
	stBtnPlain = style.Of(
		stBtnBase,
		style.Background(uitheme.AdaptiveInk.Raise),
		style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line2),
		style.Hover(style.Opacity(0.92)),
	)
	stBtnPrimary = style.Of(
		stBtnBase,
		style.Background(uitheme.AdaptiveInk.Accent),
		style.Hover(style.Opacity(0.92)),
		style.Disabled(style.Background(uitheme.AdaptiveInk.PrimaryDisabledBg), style.Opacity(1)),
	)
	StBtnGhost = style.Of(
		stBtnBase,
		style.TextColor(uitheme.AdaptiveInk.Muted),
		style.Hover(style.Background(uitheme.AdaptiveInk.Track), style.TextColor(uitheme.AdaptiveInk.Fg)),
		style.Pressed(style.Background(uitheme.AdaptiveInk.TrackPressed), style.TextColor(uitheme.AdaptiveInk.Fg)),
	)
	stBtnPill = style.Of(
		style.Height(44), style.Padding(0, 34), style.Gap(6),
		style.Radius(uitheme.RadiusFull), style.Align(style.Center), style.Justify(style.Center),
		StPointerCursor,
		style.Background(uitheme.AdaptiveInk.Pill),
		style.Hover(style.Opacity(0.92)),
	)
	stBtnOnArt = style.Of(
		stBtnBase,
		style.Background(style.RGBA(255, 255, 255, 0.08)),
		style.BorderWidth(1), style.BorderColor(style.RGBA(247, 235, 246, 0.16)),
		style.Hover(style.Opacity(0.92)),
	)
	stArtBtnBase = style.Of(
		style.Height(30), style.Padding(0, 12, 0, 12), style.Radius(uitheme.RadiusControl),
		style.Align(style.Center), style.Justify(style.Center),
		style.Hover(style.Opacity(0.92)), StPointerCursor,
	)
	stMoreBtn = style.Of(
		style.Width(28), style.Height(28), style.Radius(uitheme.RadiusControl),
		style.Align(style.Center), style.Justify(style.Center),
		style.Hover(style.Background(uitheme.AdaptiveInk.Track)), StPointerCursor,
	)
	stMoreIcon = style.Of(
		style.FontSize(16), style.TextColor(uitheme.AdaptiveInk.Faint),
		style.GroupHover(style.TextColor(uitheme.AdaptiveInk.Fg)),
	)
	StGhostChildInk = style.Of(
		style.TextColor(uitheme.AdaptiveInk.Muted),
		style.GroupHover(style.TextColor(uitheme.AdaptiveInk.Fg)),
		style.GroupPressed(style.TextColor(uitheme.AdaptiveInk.Fg)),
	)
	StForwardChevron = style.Of(
		style.FontSize(15), style.TextColor(uitheme.AdaptiveInk.Faint),
		style.GroupHover(style.TextColor(uitheme.AdaptiveInk.Fg)),
	)
	StTrackDownloadBtn = style.Of(
		style.Width(TrackControl), style.Height(TrackControl),
		style.Radius(uitheme.RadiusFull), style.Align(style.Center), style.Justify(style.Center),
		StPointerCursor,
		style.Opacity(0.28), style.Background(style.Transparent),
		style.GroupHover(style.Opacity(1), style.Background(uitheme.AdaptiveInk.Raise2)),
		style.GroupFocusWithin(style.Opacity(1), style.Background(uitheme.AdaptiveInk.Raise2)),
		style.Hover(style.Opacity(1), style.Background(uitheme.AdaptiveInk.Track)),
	)

	// Cards and high-frequency list rows.
	stCard = style.Of(
		style.Padding(uitheme.PadCard), style.Gap(10), style.Radius(uitheme.RadiusCard),
		style.Background(uitheme.AdaptiveInk.Raise),
	)
	StSmallCard = style.Of(
		style.Padding(10, 12), style.Gap(6), style.Radius(uitheme.RadiusControl),
		style.Background(uitheme.AdaptiveInk.Fg.Alpha(0.05)), style.MinWidth(0),
	)
	StQueueRow = style.Of(
		style.Padding(QueueRowPadY, 18), style.Gap(14), style.Align(style.Center),
		style.BorderColor(uitheme.AdaptiveInk.Line), style.BorderWidth(0, 0, 1, 0),
	)
	StTrackRow = style.Of(
		style.Gap(16), style.Padding(TrackPadY, TrackPadX), style.Align(style.Center),
		style.Radius(uitheme.RadiusControl),
	)
	StSongCardBase = style.Of(
		style.Height(SongHeight), style.Padding(uitheme.PadTile), style.PaddingEnd(10),
		style.Gap(12), style.Radius(uitheme.RadiusTile), style.Align(style.Center),
		style.Background(uitheme.AdaptiveInk.Raise), style.Hover(style.Background(uitheme.AdaptiveInk.Raise2)),
		style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line),
	)
)

func MonoStyle(size float32) style.Attr {
	switch size {
	case 10.5:
		return stMono105
	case 11:
		return stMono11
	case 12:
		return stMono12
	default:
		return style.Of(style.Font(uitheme.MonoFont), style.FontSize(size), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true))
	}
}

func MetaCJKStyle(size float32) style.Attr {
	switch size {
	case 10.5:
		return stMetaCJK105
	case 11:
		return stMetaCJK11
	case 12:
		return stMetaCJK12
	default:
		return style.Of(style.FontSize(size), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true))
	}
}
