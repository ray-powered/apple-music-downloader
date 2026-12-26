package theme

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Tokens are the design's colors ("liner notes in the dark": a near-black
// ground lit by each album's palette, one periwinkle accent, status colors
// only for status). Light mode is designed separately, not inverted.
type Tokens struct {
	Dark bool
	// Ink is behind everything; Ground the content area; Raise and Raise2
	// cards and fields above it.
	Ink, Ground, Raise, Raise2 style.Color
	// Line and Line2 are hairlines, the second stronger.
	Line, Line2                   style.Color
	Fg, Muted, Faint              style.Color
	Accent, AccentInk, AccentSoft style.Color
	OK, Warn, Bad                 style.Color
	OKSoft, WarnSoft, BadSoft     style.Color
	// Skip is a track that was already on disk, as the web console's
	// --skipped.
	Skip style.Color
	// Wash is a faint neutral fill (a card or a row under the pointer)
	// that reads over the window's material as over a solid ground;
	// Track an empty bar, and the stronger fill of a selected row.
	Wash, Track style.Color
	// Pill is the selected segment and the big action button: white on
	// dark, ink on light.
	Pill, PillInk style.Color
	// Tile colors are the sidebar's icon squares.
	TileHome, TileQueue, TileLibrary, TileSystem, TileSettings, TileDisk style.Color

	// Optional theme extensions compiled from declarative custom/preset themes.
	// Zero values fall back to default derivations for backward compatibility.
	SidebarBg        style.Color
	BackdropMode     string // "", "adaptive", "subtle", "off"
	SidebarMaterial  string // "", "auto", "solid", "vibrancy"
	HasWallpaper     bool
	CardOpacity      float32
	AccentIsSystem   bool
	NonDefaultCanvas bool
}

func rgba(hex string, a float32) style.Color { return style.Hex(hex).Alpha(a) }

// DarkTokens are the dark theme, the one the app is designed in first.
var DarkTokens = Tokens{
	Dark: true,
	Ink:  style.Hex("#0c0d12"), Ground: style.Hex("#111219"), Raise: style.Hex("#181a23"), Raise2: style.Hex("#1f2230"),
	Line: rgba("#eceef8", .09), Line2: rgba("#eceef8", .16),
	Fg: style.Hex("#eef0f7"), Muted: style.Hex("#a3a8bb"), Faint: style.Hex("#878ca1"),
	Accent: style.Hex("#93a8ff"), AccentInk: style.Hex("#0c1030"), AccentSoft: rgba("#93a8ff", .16),
	OK: style.Hex("#62d69a"), Warn: style.Hex("#f3b75e"), Bad: style.Hex("#ff8a7c"),
	OKSoft: rgba("#62d69a", .14), WarnSoft: rgba("#f3b75e", .14), BadSoft: rgba("#ff8a7c", .14),
	Skip: style.Hex("#bf5af2"),
	Wash: rgba("#eceef8", .06), Track: rgba("#eceef8", .10),
	Pill: style.Hex("#f4f5fa"), PillInk: style.Hex("#12131a"),
	TileHome: style.Hex("#f2445e"), TileQueue: style.Hex("#4f7cff"), TileLibrary: style.Hex("#e0507a"), TileSystem: style.Hex("#2fb36f"),
	TileSettings: style.Hex("#8a8f9e"), TileDisk: style.Hex("#c08a3e"),
}

// LightTokens are the light theme.
var LightTokens = Tokens{
	Ink: style.Hex("#eef0f5"), Ground: style.Hex("#f6f7fa"), Raise: style.Hex("#ffffff"), Raise2: style.Hex("#f0f2f7"),
	Line: rgba("#141622", .09), Line2: rgba("#141622", .16),
	Fg: style.Hex("#161822"), Muted: style.Hex("#555b6e"), Faint: style.Hex("#5f6476"),
	Accent: style.Hex("#3d58e0"), AccentInk: style.Hex("#ffffff"), AccentSoft: rgba("#3d58e0", .12),
	OK: style.Hex("#17834b"), Warn: style.Hex("#9a5c00"), Bad: style.Hex("#c23a2c"),
	OKSoft: rgba("#17834b", .10), WarnSoft: rgba("#9a5c00", .10), BadSoft: rgba("#c23a2c", .10),
	Skip: style.Hex("#8944ab"),
	Wash: rgba("#141622", .05), Track: rgba("#141622", .10),
	Pill: style.Hex("#161822"), PillInk: style.Hex("#ffffff"),
	TileHome: style.Hex("#f2445e"), TileQueue: style.Hex("#4f7cff"), TileLibrary: style.Hex("#e0507a"), TileSystem: style.Hex("#2fb36f"),
	TileSettings: style.Hex("#8a8f9e"), TileDisk: style.Hex("#c08a3e"),
}

// Ink holds the paint-time adaptive color tokens used by retained views.
// Every field resolves light vs. dark at paint time via style.LightDark (never
// style.Palette, so inactive-window dimming never greys out AMDL's accent UI
// when the tray panel opens, and static .Mix calls never mix as black).
//
// Deliberately omits Dark bool: raw RGB / WCAG / shader / per-frame mix
// consumers must accept concrete *Tokens via a.rawTokens(c), letting the Go
// compiler catch any accidental themed-token RGB read.
type Ink struct {
	Ink, Ground, Raise, Raise2                                           style.Color
	Line, Line2                                                          style.Color
	Fg, Muted, Faint                                                     style.Color
	Accent, AccentInk, AccentSoft                                        style.Color
	OK, Warn, Bad                                                        style.Color
	OKSoft, WarnSoft, BadSoft                                            style.Color
	Skip                                                                 style.Color
	Wash, Track                                                          style.Color
	Pill, PillInk                                                        style.Color
	TileHome, TileQueue, TileLibrary, TileSystem, TileSettings, TileDisk style.Color

	// Derived paint-time adaptive mixes precomputed once as LightDark pairs so
	// view code never allocates LightDark slots on render or animation frames.
	TrackPressed       style.Color
	SidebarBg          style.Color
	SidebarDrawer      style.Color
	Dialog             style.Color
	Popover            style.Color
	DetailGround       style.Color
	ToastOK            style.Color
	ToastWarn          style.Color
	ToastBad           style.Color
	ToastAccent        style.Color
	TooltipBg          style.Color
	TooltipFg          style.Color
	PrimaryDisabledBg  style.Color
	PrimaryDisabledInk style.Color
	CoverBorder        style.Color
	SetupIconRim       style.Color
	HomeShadowRest     style.Color
	HomeShadowLift     style.Color
	PlanetAccentMid    style.Color
	PlanetWarnMid      style.Color
	PlanetBadMid       style.Color
	PlanetAccentDeep   style.Color
	PlanetWarnDeep     style.Color
	PlanetBadDeep      style.Color
}

// Custom theme slot indices resolved from ui.Theme.Custom[i] via style.Custom(i).
// Using style.Custom keeps every adaptiveInk token paint-time adaptive across
// arbitrary built-in presets, live custom themes, and ui.Themed preview cards,
// with zero LightDark slot allocations and zero inactive-window greying.
const (
	custInk = iota
	custGround
	custRaise
	custRaise2
	custLine
	custLine2
	custFg
	custMuted
	custFaint
	custAccent
	custAccentInk
	custAccentSoft
	custOK
	custWarn
	custBad
	custOKSoft
	custWarnSoft
	custBadSoft
	custSkip
	custWash
	custTrack
	custPill
	custPillInk
	custTileHome
	custTileQueue
	custTileLibrary
	custTileSystem
	custTileSettings
	custTileDisk
	custTrackPressed
	custSidebarBg
	custSidebarDrawer
	custDialog
	custPopover
	custDetailGround
	custToastOK
	custToastWarn
	custToastBad
	custToastAccent
	custTooltipBg
	custTooltipFg
	custPrimaryDisabledBg
	custPrimaryDisabledInk
	custCoverBorder
	custPlanetAccentMid
	custPlanetWarnMid
	custPlanetBadMid
	custPlanetAccentDeep
)

var (
	// AdaptiveInk is the single package-level adaptive color table backed by
	// MyGo's paint-time style.Custom(i) theme slots (zero LightDark pairs used).
	AdaptiveInk = makeAdaptiveInk()

	LightThemeRef = ThemeFromTokens(&LightTokens, 0)
	DarkThemeRef  = ThemeFromTokens(&DarkTokens, 0)
)

func makeAdaptiveInk() Ink {
	cs := style.Custom
	return Ink{
		Ink: cs(custInk), Ground: cs(custGround), Raise: cs(custRaise), Raise2: cs(custRaise2),
		Line: cs(custLine), Line2: cs(custLine2),
		Fg: cs(custFg), Muted: cs(custMuted), Faint: cs(custFaint),
		Accent: cs(custAccent), AccentInk: cs(custAccentInk), AccentSoft: cs(custAccentSoft),
		OK: cs(custOK), Warn: cs(custWarn), Bad: cs(custBad),
		OKSoft: cs(custOKSoft), WarnSoft: cs(custWarnSoft), BadSoft: cs(custBadSoft),
		Skip: cs(custSkip),
		Wash: cs(custWash), Track: cs(custTrack),
		Pill: cs(custPill), PillInk: cs(custPillInk),
		TileHome: cs(custTileHome), TileQueue: cs(custTileQueue), TileLibrary: cs(custTileLibrary),
		TileSystem: cs(custTileSystem), TileSettings: cs(custTileSettings), TileDisk: cs(custTileDisk),

		TrackPressed:       cs(custTrackPressed),
		SidebarBg:          cs(custSidebarBg),
		SidebarDrawer:      cs(custSidebarDrawer),
		Dialog:             cs(custDialog),
		Popover:            cs(custPopover),
		DetailGround:       cs(custDetailGround),
		ToastOK:            cs(custToastOK),
		ToastWarn:          cs(custToastWarn),
		ToastBad:           cs(custToastBad),
		ToastAccent:        cs(custToastAccent),
		TooltipBg:          cs(custTooltipBg),
		TooltipFg:          cs(custTooltipFg),
		PrimaryDisabledBg:  cs(custPrimaryDisabledBg),
		PrimaryDisabledInk: cs(custPrimaryDisabledInk),
		CoverBorder:        cs(custCoverBorder),
		SetupIconRim:       style.LightDark(style.RGB(0, 0, 0).Alpha(0.10), style.RGB(255, 255, 255).Alpha(0.14)),
		HomeShadowRest:     style.LightDark(style.RGBA(20, 22, 34, 0.12), style.RGBA(0, 0, 0, 0.32)),
		HomeShadowLift:     style.LightDark(style.RGBA(20, 22, 34, 0.18), style.RGBA(0, 0, 0, 0.45)),
		PlanetAccentMid:    cs(custPlanetAccentMid),
		PlanetWarnMid:      cs(custPlanetWarnMid),
		PlanetBadMid:       cs(custPlanetBadMid),
		PlanetAccentDeep:   cs(custPlanetAccentDeep),
		PlanetWarnDeep:     style.LightDark(style.Hex("#a65a00"), style.Hex("#472904")),
		PlanetBadDeep:      style.LightDark(style.Hex("#8f1e18"), style.Hex("#4a1214")),
	}
}

// resolveColor turns a themed color (LightDark/Palette) into concrete sRGB for
// dark mode so per-frame .Mix interpolation never allocates LightDark slots.
func resolveColor(c style.Color, dark bool) style.Color {
	if !c.Themed() {
		return c
	}
	if dark {
		return DarkThemeRef.Resolve(c)
	}
	return LightThemeRef.Resolve(c)
}

// ResolveColorFor turns a themed color (Custom/LightDark/Palette) into concrete
// sRGB against ctx's active window theme when available, falling back to the
// built-in reference theme when ctx is nil.
func ResolveColorFor(ctx *ui.Context, c style.Color, dark bool) style.Color {
	if !c.Themed() {
		return c
	}
	if ctx != nil {
		if th := ui.Untrack(ctx.Theme); th != nil {
			return th.Resolve(c)
		}
	}
	return resolveColor(c, dark)
}

// MixResolvedFor interpolates a -> b at t in concrete sRGB against ctx's active
// theme without allocating LightDark pairs or mixing Custom/Palette tokens as black.
func MixResolvedFor(ctx *ui.Context, a, b style.Color, t float32, dark bool) style.Color {
	return ResolveColorFor(ctx, a, dark).Mix(ResolveColorFor(ctx, b, dark), t)
}

// Fonts. The interface and the big titles use the system font; only audio
// facts (codec, resolution, counts) are set in the monospace face the app
// embeds.
const (
	MonoFont = "JetBrains Mono"
)

// Corner radii, from the outside in. A box inside another takes the outer
// radius less the room between them (r = R − p), so both arcs share a
// center; the elements of a level share its radius, and none goes under
// RadiusInner. Pills and circles stay fully round.
const (
	// RadiusCard rounds the window's own boxes: cards, dialogs, bars, the
	// tray panel.
	RadiusCard = 24
	// PadCard is the room inside a card around what sits in its corners.
	PadCard = 16
	// RadiusControl rounds what sits in a card or on a screen: buttons,
	// fields, list rows, small panels, the wall's covers.
	RadiusControl = RadiusCard - PadCard
	// PadControl is the room inside a control around a box in it.
	PadControl = 4
	// RadiusInner rounds what sits in a control: segments, chips, tags,
	// thumbnails.
	RadiusInner = RadiusControl - PadControl
	// RadiusMenu rounds a menu's panel, whose rows are controls.
	RadiusMenu = RadiusControl + PadControl
	// PadField is the room inside home's field, rounded as a card, around
	// its icon well and its clear button.
	PadField = 8
	// PadTile is the room inside the card of a song or a link around its
	// cover, which is rounded as a control.
	PadTile = 8
	// RadiusTile rounds those cards.
	RadiusTile = RadiusControl + PadTile
	// RadiusCover rounds a hero's cover and a result's tile: a picture, not
	// a box.
	RadiusCover = 16
	RadiusFull  = 999
)

// ThemeFromTokens builds a MyGo Theme carrying k's palette, custom adaptive
// slots, scrollbar styling, and typography defaults.
func ThemeFromTokens(k *Tokens, scrollbarAlpha float32) *ui.Theme {
	base := ui.LightTheme()
	if k.Dark {
		base = ui.DarkTheme()
	}
	t := *base
	t.Dark = k.Dark
	t.InactiveAccent = style.Color{}
	t.Background, t.Surface = k.Ground, k.Raise
	t.SurfaceHover, t.SurfacePressed = k.Raise2, k.Raise2.Mix(k.Fg, 0.06)
	t.Border, t.BorderStrong = k.Line, k.Line2
	t.Text, t.TextMuted = k.Fg, k.Muted
	t.Accent, t.AccentText = k.Accent, k.AccentInk
	t.AccentHover, t.AccentPressed = k.Accent.Mix(k.Fg, 0.12), k.Accent.Mix(k.Ink, 0.15)
	t.Danger, t.Warning, t.Success = k.Bad, k.Warn, k.OK
	t.Selection, t.Focus = k.AccentSoft, k.Accent
	t.Inverse, t.InverseText = k.Pill, k.PillInk
	t.Radius, t.FontSize = RadiusControl, 13
	t.Scrollbar, t.ScrollbarWidth = k.Fg.Alpha(scrollbarAlpha), ScrollThumb

	sidebarBg := k.SidebarBg
	if !sidebarBg.IsSet() {
		sidebarBg = k.Ground.Mix(k.Raise, 0.55)
	}
	detailGround := k.Ground.Mix(k.Ink, detailInk)
	if k.HasWallpaper {
		// Keep wallpaper themes unified as a single full-page backdrop rather
		// than slicing Album Detail horizontally with a lower-half tint slab.
		detailGround = k.Ground.Alpha(0)
	}
	planetDeep := style.Hex("#05104b")
	if k.NonDefaultCanvas {
		planetDeep = k.Ink
	}

	t.Custom[custInk] = k.Ink
	t.Custom[custGround] = k.Ground
	t.Custom[custRaise] = k.Raise
	t.Custom[custRaise2] = k.Raise2
	t.Custom[custLine] = k.Line
	t.Custom[custLine2] = k.Line2
	t.Custom[custFg] = k.Fg
	t.Custom[custMuted] = k.Muted
	t.Custom[custFaint] = k.Faint
	t.Custom[custAccent] = k.Accent
	t.Custom[custAccentInk] = k.AccentInk
	t.Custom[custAccentSoft] = k.AccentSoft
	t.Custom[custOK] = k.OK
	t.Custom[custWarn] = k.Warn
	t.Custom[custBad] = k.Bad
	t.Custom[custOKSoft] = k.OKSoft
	t.Custom[custWarnSoft] = k.WarnSoft
	t.Custom[custBadSoft] = k.BadSoft
	t.Custom[custSkip] = k.Skip
	t.Custom[custWash] = k.Wash
	t.Custom[custTrack] = k.Track
	t.Custom[custPill] = k.Pill
	t.Custom[custPillInk] = k.PillInk
	t.Custom[custTileHome] = k.TileHome
	t.Custom[custTileQueue] = k.TileQueue
	t.Custom[custTileLibrary] = k.TileLibrary
	t.Custom[custTileSystem] = k.TileSystem
	t.Custom[custTileSettings] = k.TileSettings
	t.Custom[custTileDisk] = k.TileDisk

	t.Custom[custTrackPressed] = k.Track.Mix(k.Fg, 0.08)
	t.Custom[custSidebarBg] = sidebarBg
	// Floating surfaces (modals, popovers, mobile drawer) sit over sharp page
	// content rather than the blurred wallpaper, so keep the theme's exact tint
	// at full opacity across all wallpaper/glass themes and CardOpacity values.
	// Note: style.Color.Alpha scales existing alpha, so set A = 255 explicitly.
	opaque := func(c style.Color) style.Color {
		c.A = 255
		return c
	}
	t.Custom[custSidebarDrawer] = opaque(sidebarBg)
	t.Custom[custDialog] = opaque(k.Raise)
	t.Custom[custPopover] = opaque(k.Raise2)
	t.Custom[custDetailGround] = detailGround
	t.Custom[custToastOK] = k.OK.Mix(k.PillInk, 0.2)
	t.Custom[custToastWarn] = k.Warn.Mix(k.PillInk, 0.2)
	t.Custom[custToastBad] = k.Bad.Mix(k.PillInk, 0.2)
	t.Custom[custToastAccent] = k.Accent.Mix(k.PillInk, 0.2)
	if k.Dark {
		// Elevated dark charcoal surface for dark-mode tooltips (11b)
		// (avoids glaring near-white tooltip popups on dark canvases).
		tipBg := opaque(k.Raise2.Mix(k.Fg, 0.06))
		tipFg := opaque(k.Fg)
		if Contrast(tipFg, tipBg) < 4.5 {
			tipFg = bestInkOn(tipBg, k.Ink)
		}
		t.Custom[custTooltipBg] = tipBg
		t.Custom[custTooltipFg] = tipFg
	} else {
		tipBg := opaque(k.Pill)
		tipFg := opaque(k.PillInk)
		if Contrast(tipFg, tipBg) < 4.5 {
			tipFg = bestInkOn(tipBg, k.Ground)
		}
		t.Custom[custTooltipBg] = tipBg
		t.Custom[custTooltipFg] = tipFg
	}
	// Disabled primary button: crisp neutral grey surface with >= 4.5:1 ink
	// in both light and dark modes (never translucent blue washed out to 1.5:1).
	var disBg, disInk style.Color
	if k.Dark {
		disBg = opaque(k.Ground.Mix(k.Fg, 0.14))
		disInk = opaque(k.Muted)
	} else {
		disBg = opaque(k.Ground.Mix(k.Fg, 0.11))
		disInk = opaque(k.Muted)
	}
	if Contrast(disInk, disBg) < 4.5 {
		disInk = opaque(k.Fg)
	}
	if Contrast(disInk, disBg) < 4.5 {
		disInk = bestInkOn(disBg, k.Ink)
	}
	t.Custom[custPrimaryDisabledBg] = disBg
	t.Custom[custPrimaryDisabledInk] = disInk
	if k.Dark {
		t.Custom[custCoverBorder] = style.Transparent
		t.Custom[custPlanetAccentMid] = k.Accent.Mix(planetDeep, 0.7)
		t.Custom[custPlanetWarnMid] = k.Warn.Mix(planetDeep, 0.55)
		t.Custom[custPlanetBadMid] = k.Bad.Mix(planetDeep, 0.6)
		t.Custom[custPlanetAccentDeep] = planetDeep
	} else {
		t.Custom[custCoverBorder] = k.Line
		// Light-mode status orbs keep warm, luminous color stops instead of
		// mixing amber/red with dark navy #05104b into muddy brown.
		t.Custom[custPlanetAccentMid] = k.Accent.Mix(style.Hex("#1f308a"), 0.35)
		t.Custom[custPlanetWarnMid] = style.Hex("#e08b14")
		t.Custom[custPlanetBadMid] = style.Hex("#cf3a2e")
		t.Custom[custPlanetAccentDeep] = style.Hex("#24327a")
	}
	return &t
}

// ApplyTheme sets the widgets' theme from the tokens, so the toolkit's own
// controls (inputs, switches, menus) match the app.
func ApplyTheme(k *Tokens) {
	c := ui.Current()
	t := ThemeFromTokens(k, 0.34)
	c.SetTheme(t)
}

var ActiveUIFont string

// Palette is an album's colors from the catalog: a background and four text
// colors, hex without "#". Zero when the catalog had none.
type Palette struct {
	Bg, Text1, Text2, Text3, Text4 style.Color
	OK                             bool
}

// ParsePalette reads the catalog's hex colors.
func ParsePalette(bg, t1, t2, t3, t4 string) Palette {
	if bg == "" {
		return Palette{}
	}
	h := func(s string) style.Color {
		if s == "" {
			return style.Color{}
		}
		return style.Hex(s) // with or without its "#"
	}
	return Palette{Bg: h(bg), Text1: h(t1), Text2: h(t2), Text3: h(t3), Text4: h(t4), OK: true}
}

// Luminance is the relative luminance of c (WCAG).
func Luminance(c style.Color) float64 {
	ch := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
}

// Contrast is the WCAG contrast ratio between two colors.
func Contrast(a, b style.Color) float64 {
	la, lb := Luminance(a), Luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// Readable returns fg when it reads at 4.5:1 on bg, else whichever of the
// theme's text colors reads better.
func Readable(fg, bg style.Color, k *Tokens) style.Color {
	return ReadableOn(fg, k, bg)
}

// ReadableOn returns fg when it reads at 4.5:1 across every background in
// bgs, else whichever of the theme's text colors has the stronger worst-case
// contrast. Translucent fg colors are composited over each bg before measuring.
func ReadableOn(fg style.Color, k *Tokens, bgs ...style.Color) style.Color {
	if len(bgs) == 0 {
		return k.Fg
	}
	minContrast := func(c style.Color) float64 {
		best := math.MaxFloat64
		for _, bg := range bgs {
			eff := c
			if c.A < 255 {
				eff = bg.Mix(c.Alpha(1), float32(c.A)/255)
			}
			if r := Contrast(eff, bg); r < best {
				best = r
			}
		}
		return best
	}
	if fg.A != 0 && minContrast(fg) >= 4.5 {
		return fg
	}
	light, dark := DarkTokens.Fg, LightTokens.Fg
	if k != nil && k.NonDefaultCanvas {
		if k.Dark {
			light = k.Fg
		} else {
			dark = k.Fg
		}
	}
	if minContrast(light) >= minContrast(dark) {
		return light
	}
	return dark
}

// ReadableWithAlpha checks fg at alpha against bgs and returns the opaque fg
// when it stays at 4.5:1, else the theme fallback from ReadableOn.
func ReadableWithAlpha(fg style.Color, alpha float32, k *Tokens, bgs ...style.Color) style.Color {
	if fg.A == 0 {
		return ReadableOn(fg, k, bgs...)
	}
	scaled := fg.Alpha(float32(fg.A) / 255 * alpha)
	if got := ReadableOn(scaled, k, bgs...); got == scaled {
		return fg
	} else {
		return got
	}
}

// Dark backdrops keep the canvas dark enough for light text (including Muted
// controls such as the title bar's back button even with shader dither); light
// backdrops stay bright enough for dark text.
const (
	darkBackdropMaxLum  = 0.045
	lightBackdropMinLum = 0.320
)

// BackdropColors derives the light and deep tint colors over ground so the
// resulting backdrop stays within the theme's readable luminance range.
func BackdropColors(ground, bg style.Color, strength float32, deepTarget style.Color, deepMix, deepStrength float32, dark, overlap bool) (light, deep style.Color) {
	if bg.A == 0 {
		return bg, style.Color{}
	}
	maxDarkLum := darkBackdropMaxLum
	minLightLum := lightBackdropMinLum
	if gl := Luminance(ground); dark && gl > 0.015 {
		maxDarkLum = max(darkBackdropMaxLum, gl+0.032)
	} else if !dark && gl < 0.70 {
		minLightLum = min(lightBackdropMinLum, max(0.18, gl*0.55))
	}
	fits := func(c style.Color) bool {
		d := c.Mix(deepTarget, deepMix)
		lightBg := ground.Mix(c, strength)
		deepBg := ground.Mix(d, deepStrength)
		lp, dp := Luminance(lightBg), Luminance(deepBg)
		bp := lp
		if overlap {
			bp = Luminance(lightBg.Mix(d, deepStrength))
		}
		if dark {
			return lp <= maxDarkLum && dp <= maxDarkLum && bp <= maxDarkLum
		}
		return lp >= minLightLum && dp >= minLightLum && bp >= minLightLum
	}
	if fits(bg) {
		return bg, bg.Mix(deepTarget, deepMix)
	}
	lo, hi := float32(0), float32(1)
	for range 16 {
		mid := (lo + hi) / 2
		if fits(ground.Mix(bg, mid)) {
			lo = mid
		} else {
			hi = mid
		}
	}
	light = ground.Mix(bg, lo)
	return light, light.Mix(deepTarget, deepMix)
}

// AccentFor is the color an album's progress bars take: the first of its
// background and text colors that stands out at 3:1 on the ground, so a bar
// reads as the album's rather than as plain black or white; else the app's
// accent.
func AccentFor(p Palette, k *Tokens) style.Color {
	if !p.OK {
		return k.Accent
	}
	for _, c := range []style.Color{p.Bg, p.Text2, p.Text1} {
		if c.A != 0 && Contrast(c, k.Ground) >= 3 {
			return c
		}
	}
	return k.Accent
}
