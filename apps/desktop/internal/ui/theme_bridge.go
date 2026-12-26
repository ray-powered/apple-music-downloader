package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/internal/themes"
)

func icon(body string) *ui.SVG { return uitheme.Icon(body) }

var icQueue = uitheme.IcQueue
var icSettings = uitheme.IcSettings
var icSidebar = uitheme.IcSidebar
var icLibrary = uitheme.IcLibrary
var icSystem = uitheme.IcSystem
var icLink = uitheme.IcLink
var icHome = uitheme.IcHome
var icShelf = uitheme.IcShelf
var icSearch = uitheme.IcSearch
var icBack = uitheme.IcBack
var icForward = uitheme.IcForward
var icMore = uitheme.IcMore
var icGrip = uitheme.IcGrip
var icChevron = uitheme.IcChevron
var icChevronUp = uitheme.IcChevronUp
var icUpload = uitheme.IcUpload
var icDown = uitheme.IcDown
var icLock = uitheme.IcLock
var icClock = uitheme.IcClock
var icCheck = uitheme.IcCheck
var icCross = uitheme.IcCross
var icWarn = uitheme.IcWarn
var icGlobe = uitheme.IcGlobe
var icHeadset = uitheme.IcHeadset
var icServer = uitheme.IcServer
var icLaptop = uitheme.IcLaptop
var icPlus = uitheme.IcPlus
var icMinus = uitheme.IcMinus
var icBell = uitheme.IcBell
var icTerminal = uitheme.IcTerminal
var icDisk = uitheme.IcDisk
var icPerson = uitheme.IcPerson
var icSync = uitheme.IcSync
var icNote = uitheme.IcNote
var icVideo = uitheme.IcVideo
var icPause = uitheme.IcPause
var icInfo = uitheme.IcInfo
var icBolt = uitheme.IcBolt
var icTrash = uitheme.IcTrash
var icEye = uitheme.IcEye
var icEyeOff = uitheme.IcEyeOff
var icSliders = uitheme.IcSliders
var icPalette = uitheme.IcPalette
var icImage = uitheme.IcImage
var icCopy = uitheme.IcCopy
var icFolder = uitheme.IcFolder
var icSpatial = uitheme.IcSpatial
var icRecognize = uitheme.IcRecognize
var icMic = uitheme.IcMic
var icShield = uitheme.IcShield
var icPlayerPlay = uitheme.IcPlayerPlay
var icPlayerPause = uitheme.IcPlayerPause
var icSkipRight = uitheme.IcSkipRight
var icNext = uitheme.IcNext
var icSkipLeft = uitheme.IcSkipLeft
var icShuffleDown = uitheme.IcShuffleDown
var icShuffleUp = uitheme.IcShuffleUp
var icSpeaker = uitheme.IcSpeaker
var icWaveNear = uitheme.IcWaveNear
var icWaveFar = uitheme.IcWaveFar
var icMuteMark = uitheme.IcMuteMark

const sidebarWidth = uitheme.SidebarWidth
const compactContent = uitheme.CompactContent
const sidebarFits = uitheme.SidebarFits
const sidebarSlide = uitheme.SidebarSlide

func isCJK() bool                                        { return uitheme.IsCJK() }
func displayTextStyle(size float32, cjk bool) style.Attr { return uitheme.DisplayTextStyle(size, cjk) }
func displayStyleFor(s string, size float32) style.Attr  { return uitheme.DisplayStyleFor(s, size) }

type Tokens = uitheme.Tokens

var DarkTokens = uitheme.DarkTokens
var LightTokens = uitheme.LightTokens
var adaptiveInk = uitheme.AdaptiveInk
var lightThemeRef = uitheme.LightThemeRef
var darkThemeRef = uitheme.DarkThemeRef

func resolveColorFor(ctx *ui.Context, c style.Color, dark bool) style.Color {
	return uitheme.ResolveColorFor(ctx, c, dark)
}
func mixResolvedFor(ctx *ui.Context, a style.Color, b style.Color, t float32, dark bool) style.Color {
	return uitheme.MixResolvedFor(ctx, a, b, t, dark)
}

const MonoFont = uitheme.MonoFont
const radiusCard = uitheme.RadiusCard
const padCard = uitheme.PadCard
const radiusControl = uitheme.RadiusControl
const padControl = uitheme.PadControl
const radiusInner = uitheme.RadiusInner
const radiusMenu = uitheme.RadiusMenu
const padField = uitheme.PadField
const padTile = uitheme.PadTile
const radiusTile = uitheme.RadiusTile
const radiusCover = uitheme.RadiusCover
const radiusFull = uitheme.RadiusFull

func themeFromTokens(k *Tokens, scrollbarAlpha float32) *ui.Theme {
	return uitheme.ThemeFromTokens(k, scrollbarAlpha)
}
func applyTheme(k *Tokens) { uitheme.ApplyTheme(k) }

type Palette = uitheme.Palette

func ParsePalette(bg string, t1 string, t2 string, t3 string, t4 string) Palette {
	return uitheme.ParsePalette(bg, t1, t2, t3, t4)
}
func luminance(c style.Color) float64               { return uitheme.Luminance(c) }
func Contrast(a style.Color, b style.Color) float64 { return uitheme.Contrast(a, b) }
func ReadableOn(fg style.Color, k *Tokens, bgs ...style.Color) style.Color {
	return uitheme.ReadableOn(fg, k, bgs...)
}
func readableWithAlpha(fg style.Color, alpha float32, k *Tokens, bgs ...style.Color) style.Color {
	return uitheme.ReadableWithAlpha(fg, alpha, k, bgs...)
}
func backdropColors(ground style.Color, bg style.Color, strength float32, deepTarget style.Color, deepMix float32, deepStrength float32, dark bool, overlap bool) (light style.Color, deep style.Color) {
	return uitheme.BackdropColors(ground, bg, strength, deepTarget, deepMix, deepStrength, dark, overlap)
}
func AccentFor(p Palette, k *Tokens) style.Color { return uitheme.AccentFor(p, k) }
func BuiltinThemes() []themes.Theme              { return uitheme.BuiltinThemes() }
func BuiltinThemeByID(id string) *themes.Theme   { return uitheme.BuiltinThemeByID(id) }
func builtinTheme(id string) *themes.Theme       { return uitheme.BuiltinTheme(id) }
func CompileTokens(th *themes.Theme, dark bool, osAccent style.Color) Tokens {
	return uitheme.CompileTokens(th, dark, osAccent)
}
func ThemeHasWallpaperFor(th *themes.Theme, dark bool) bool {
	return uitheme.ThemeHasWallpaperFor(th, dark)
}
func ThemeBackgroundBlurFor(th *themes.Theme, dark bool) float32 {
	return uitheme.ThemeBackgroundBlurFor(th, dark)
}
func ThemeBackgroundBlur(th *themes.Theme) float32 { return uitheme.ThemeBackgroundBlur(th) }
func ThemeBackgroundDim(th *themes.Theme, dark bool) float32 {
	return uitheme.ThemeBackgroundDim(th, dark)
}
func ThemeBackgroundCardOpacityFor(th *themes.Theme, dark bool) float32 {
	return uitheme.ThemeBackgroundCardOpacityFor(th, dark)
}
func PreviewTheme(th *themes.Theme, dark bool, osAccent style.Color) *ui.Theme {
	return uitheme.PreviewTheme(th, dark, osAccent)
}
func FormatHex(c style.Color) string { return uitheme.FormatHex(c) }
func ptrFloat32(v float32) *float32  { return uitheme.PtrFloat32(v) }

const scrollThumb = uitheme.ScrollThumb
const scrollGutter = uitheme.ScrollGutter
const scrollFade = uitheme.ScrollFade
const scrollHold = uitheme.ScrollHold
const scrollFadeOut = uitheme.ScrollFadeOut
