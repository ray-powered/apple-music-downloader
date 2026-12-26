package theme

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/internal/themes"
)

// BuiltinThemes returns AMDL's curated built-in theme presets.
// Every preset ships hand-tuned dark and light variants passing WCAG contrast.
func BuiltinThemes() []themes.Theme {
	out := make([]themes.Theme, len(builtinThemesList))
	for i := range builtinThemesList {
		out[i] = builtinThemesList[i].Clone()
	}
	return out
}

// BuiltinThemeByID returns a copy of built-in preset id, or nil if unknown.
func BuiltinThemeByID(id string) *themes.Theme {
	if preset := BuiltinTheme(id); preset != nil {
		cp := preset.Clone()
		return &cp
	}
	return nil
}

// BuiltinTheme borrows the preset for read-only rendering.
func BuiltinTheme(id string) *themes.Theme {
	for i := range builtinThemesList {
		if builtinThemesList[i].ID == id {
			return &builtinThemesList[i]
		}
	}
	return nil
}

var builtinThemesList = []themes.Theme{
	{
		Version:         themes.SchemaVersion,
		ID:              "default",
		Name:            "AMDL Classic",
		Backdrop:        "adaptive",
		SidebarMaterial: "auto",
		Dark: &themes.Colors{
			Ground: "#111219", Surface: "#181a23", SurfaceAlt: "#1f2230", Ink: "#0c0d12",
			Fg: "#eef0f7", Muted: "#a3a8bb", Faint: "#878ca1",
			Accent: "#93a8ff", AccentInk: "#0c1030",
			Pill: "#f4f5fa", PillInk: "#12131a",
			OK: "#62d69a", Warn: "#f3b75e", Bad: "#ff8a7c", Skip: "#bf5af2",
		},
		Light: &themes.Colors{
			Ground: "#f6f7fa", Surface: "#ffffff", SurfaceAlt: "#f0f2f7", Ink: "#eef0f5",
			Fg: "#161822", Muted: "#555b6e", Faint: "#5f6476",
			Accent: "#3d58e0", AccentInk: "#ffffff",
			Pill: "#161822", PillInk: "#ffffff",
			OK: "#17834b", Warn: "#9a5c00", Bad: "#c23a2c", Skip: "#8944ab",
		},
	},
	{
		Version:         themes.SchemaVersion,
		ID:              "apple-music",
		Name:            "Apple Music",
		Backdrop:        "adaptive",
		SidebarMaterial: "auto",
		Dark: &themes.Colors{
			Ground: "#0c0c0e", Surface: "#1c1c1e", SurfaceAlt: "#28282c", Ink: "#060608", Sidebar: "#141416",
			Fg: "#f5f5f7", Muted: "#a1a1a6", Faint: "#7c7c82",
			Accent: "#e0213a", AccentInk: "#ffffff",
			Pill: "#e0213a", PillInk: "#ffffff",
			OK: "#30d158", Warn: "#ffd60a", Bad: "#ff453a", Skip: "#bf5af2",
			UnifiedTiles: true,
		},
		Light: &themes.Colors{
			Ground: "#ffffff", Surface: "#f5f5f7", SurfaceAlt: "#ebebf0", Ink: "#f0f0f5", Sidebar: "#f5f5f7",
			Fg: "#1d1d1f", Muted: "#636368", Faint: "#7a7a80",
			Accent: "#e0213a", AccentInk: "#ffffff",
			Pill: "#e0213a", PillInk: "#ffffff",
			OK: "#248a3d", Warn: "#b25000", Bad: "#d70015", Skip: "#8944ab",
			UnifiedTiles: true,
		},
	},
	{
		Version:         themes.SchemaVersion,
		ID:              "album-glass",
		Name:            "Album Glass",
		Backdrop:        "off",
		SidebarMaterial: "solid",
		Dark: &themes.Colors{
			Ground: "#0e1017", Surface: "#191c26", SurfaceAlt: "#252938", Ink: "#08090e", Sidebar: "#131620",
			Fg: "#f4f6fc", Muted: "#b4bacd", Faint: "#8c93a8",
			Accent: "#9bb0ff", AccentInk: "#0b1026",
			Pill: "#ffffff", PillInk: "#111219",
			OK: "#62d69a", Warn: "#f3b75e", Bad: "#ff8a7c", Skip: "#bf5af2",
		},
		Light: &themes.Colors{
			Ground: "#f4f6fb", Surface: "#ffffff", SurfaceAlt: "#ebeff7", Ink: "#e6eaf3", Sidebar: "#f0f2f8",
			Fg: "#151722", Muted: "#4e5468", Faint: "#646a7d",
			Accent: "#3d58e0", AccentInk: "#ffffff",
			Pill: "#151722", PillInk: "#ffffff",
			OK: "#17834b", Warn: "#9a5c00", Bad: "#c23a2c", Skip: "#8944ab",
		},
		Background: &themes.Background{
			Mode:        "album",
			Blur:        PtrFloat32(26),
			Dim:         PtrFloat32(0.58),
			CardOpacity: PtrFloat32(0.74),
		},
		LightBackground: &themes.Background{
			Mode:        "album",
			Blur:        PtrFloat32(26),
			Dim:         PtrFloat32(0.80),
			CardOpacity: PtrFloat32(0.84),
		},
	},
	{
		Version:         themes.SchemaVersion,
		ID:              "oled",
		Name:            "Midnight OLED",
		Backdrop:        "subtle",
		SidebarMaterial: "solid",
		Dark: &themes.Colors{
			Ground: "#000000", Surface: "#0d0e12", SurfaceAlt: "#171920", Ink: "#000000", Sidebar: "#06070a",
			Fg: "#f4f6fb", Muted: "#949aa8", Faint: "#6f7685",
			Accent: "#64d2ff", AccentInk: "#041621",
			Pill: "#f4f6fb", PillInk: "#050608",
			OK: "#34d399", Warn: "#fbbf24", Bad: "#fb7185", Skip: "#c084fc",
		},
		Light: &themes.Colors{
			Ground: "#ffffff", Surface: "#f4f6f9", SurfaceAlt: "#e9edf3", Ink: "#edf0f5", Sidebar: "#f7f8fa",
			Fg: "#0f1117", Muted: "#525866", Faint: "#6c7382",
			Accent: "#0071e3", AccentInk: "#ffffff",
			Pill: "#0f1117", PillInk: "#ffffff",
			OK: "#15803d", Warn: "#a16207", Bad: "#dc2626", Skip: "#7e22ce",
		},
	},
	{
		Version:         themes.SchemaVersion,
		ID:              "warm-vinyl",
		Name:            "Warm Vinyl",
		Backdrop:        "adaptive",
		SidebarMaterial: "solid",
		Dark: &themes.Colors{
			Ground: "#161311", Surface: "#211c18", SurfaceAlt: "#2c2520", Ink: "#0e0c0a", Sidebar: "#1b1714",
			Fg: "#f5eee6", Muted: "#b4a799", Faint: "#8b7f72",
			Accent: "#ebb05b", AccentInk: "#1d1305",
			Pill: "#f5eee6", PillInk: "#181411",
			OK: "#74c69d", Warn: "#f4a261", Bad: "#e76f51", Skip: "#c895e0",
			TileHome: "#e06c53", TileQueue: "#d89b48", TileLibrary: "#c77d63", TileSystem: "#6ea884", TileSettings: "#9c8f82", TileDisk: "#c4944d",
		},
		Light: &themes.Colors{
			Ground: "#f6f1e7", Surface: "#fffdf8", SurfaceAlt: "#ede5d8", Ink: "#ebe3d5", Sidebar: "#efe9dd",
			Fg: "#241d16", Muted: "#685c4f", Faint: "#7d7061",
			Accent: "#b85a1a", AccentInk: "#ffffff",
			Pill: "#241d16", PillInk: "#fffdf8",
			OK: "#2d7a4d", Warn: "#a85a08", Bad: "#bd3a26", Skip: "#7c459c",
			TileHome: "#c9533c", TileQueue: "#b87924", TileLibrary: "#b55d47", TileSystem: "#3d855c", TileSettings: "#7d7165", TileDisk: "#a67732",
		},
	},
}

// CompileTokens turns a declarative themes.Theme into concrete render-ready
// Tokens for the requested dark/light side, auto-deriving any omitted optional
// fields with WCAG contrast guards and wallpaper glass opacity.
func CompileTokens(th *themes.Theme, dark bool, osAccent style.Color) Tokens {
	base := LightTokens
	if dark {
		base = DarkTokens
	}
	if th == nil {
		return base
	}
	hasWallpaper := ThemeHasWallpaperFor(th, dark)
	if th.ID == "default" && !hasWallpaper && th.Backdrop == "adaptive" && th.SidebarMaterial == "auto" {
		return base
	}

	var col *themes.Colors
	if dark {
		col = th.Dark
		if col == nil {
			col = th.Light
		}
	} else {
		col = th.Light
		if col == nil {
			col = th.Dark
		}
	}
	if col == nil {
		return base
	}

	parse := func(hexStr string, fallback style.Color) style.Color {
		s := strings.TrimSpace(hexStr)
		if s == "" {
			return fallback
		}
		c, err := style.ParseHex(s)
		if err != nil {
			return fallback
		}
		return c
	}

	k := base
	k.Dark = dark
	k.Ground = parse(col.Ground, base.Ground)
	k.Raise = parse(col.Surface, base.Raise)
	k.Fg = parse(col.Fg, base.Fg)
	k.Muted = parse(col.Muted, base.Muted)

	if strings.EqualFold(strings.TrimSpace(col.Accent), "system") {
		k.AccentIsSystem = true
		if osAccent.IsSet() && osAccent.A > 0 {
			k.Accent = osAccent.Alpha(1)
		} else {
			k.Accent = base.Accent
		}
	} else {
		k.Accent = parse(col.Accent, base.Accent)
	}

	// Derive optional surfaces and ink from core ground/surface/fg when omitted.
	if strings.TrimSpace(col.Ink) != "" {
		k.Ink = parse(col.Ink, base.Ink)
	} else if dark {
		k.Ink = k.Ground.Mix(style.RGB(0, 0, 0), 0.28)
	} else {
		k.Ink = k.Ground.Mix(k.Fg, 0.04)
	}
	if strings.TrimSpace(col.SurfaceAlt) != "" {
		k.Raise2 = parse(col.SurfaceAlt, base.Raise2)
	} else if dark {
		k.Raise2 = k.Raise.Mix(k.Fg, 0.06)
	} else {
		k.Raise2 = k.Raise.Mix(k.Fg, 0.045)
	}
	if strings.TrimSpace(col.Sidebar) != "" {
		k.SidebarBg = parse(col.Sidebar, k.Ground.Mix(k.Raise, 0.55))
	} else {
		k.SidebarBg = k.Ground.Mix(k.Raise, 0.55)
	}

	// Hairlines and tertiary text.
	if strings.TrimSpace(col.Line) != "" {
		k.Line = parse(col.Line, base.Line)
		if k.Line.A == 255 {
			k.Line = k.Line.Alpha(0.18)
		}
		k.Line2 = k.Line.Alpha(min(float32(1), float32(k.Line.A)/255*1.75))
	} else {
		k.Line = k.Fg.Alpha(0.09)
		k.Line2 = k.Fg.Alpha(0.16)
	}
	if strings.TrimSpace(col.Faint) != "" {
		k.Faint = parse(col.Faint, base.Faint)
	} else {
		k.Faint = k.Muted.Mix(k.Ground, 0.22)
	}

	// Accent ink + soft fill (WCAG guarded).
	if strings.TrimSpace(col.AccentInk) != "" {
		k.AccentInk = parse(col.AccentInk, bestInkOn(k.Accent, k.Ink))
	} else {
		k.AccentInk = bestInkOn(k.Accent, k.Ink)
	}
	softA := float32(0.12)
	if dark {
		softA = 0.16
	}
	k.AccentSoft = k.Accent.Alpha(softA)

	// Pill (high-contrast primary CTA) + PillInk.
	if strings.TrimSpace(col.Pill) != "" {
		k.Pill = parse(col.Pill, k.Fg)
	} else {
		k.Pill = k.Fg
	}
	if strings.TrimSpace(col.PillInk) != "" {
		k.PillInk = parse(col.PillInk, bestInkOn(k.Pill, k.Ground))
	} else {
		k.PillInk = bestInkOn(k.Pill, k.Ground)
	}

	// Semantic status roles.
	k.OK = parse(col.OK, base.OK)
	k.Warn = parse(col.Warn, base.Warn)
	k.Bad = parse(col.Bad, base.Bad)
	k.Skip = parse(col.Skip, base.Skip)
	statusSoft := float32(0.10)
	if dark {
		statusSoft = 0.14
	}
	k.OKSoft = k.OK.Alpha(statusSoft)
	k.WarnSoft = k.Warn.Alpha(statusSoft)
	k.BadSoft = k.Bad.Alpha(statusSoft)

	// Neutral interactive fills.
	washA := float32(0.05)
	if dark {
		washA = 0.06
	}
	k.Wash = k.Fg.Alpha(washA)
	k.Track = k.Fg.Alpha(0.10)

	// Sidebar tiles.
	if col.UnifiedTiles {
		k.TileHome = k.Accent
		k.TileQueue = k.Accent.Mix(k.Fg, 0.10)
		k.TileLibrary = k.Accent.Mix(k.Ink, 0.10)
		k.TileSystem = k.OK
		k.TileSettings = k.Muted
		k.TileDisk = k.Warn
	}
	k.TileHome = parse(col.TileHome, k.TileHome)
	k.TileQueue = parse(col.TileQueue, k.TileQueue)
	k.TileLibrary = parse(col.TileLibrary, k.TileLibrary)
	k.TileSystem = parse(col.TileSystem, k.TileSystem)
	k.TileSettings = parse(col.TileSettings, k.TileSettings)
	k.TileDisk = parse(col.TileDisk, k.TileDisk)

	// Backdrop & sidebar material policy.
	k.BackdropMode = th.Backdrop
	if k.BackdropMode == "" {
		k.BackdropMode = "adaptive"
	}
	k.SidebarMaterial = th.SidebarMaterial
	if k.SidebarMaterial == "" {
		k.SidebarMaterial = "auto"
	}
	k.NonDefaultCanvas = th.ID != "default"

	// Wallpaper glass translucency for cards and sidebar.
	k.HasWallpaper = hasWallpaper
	if hasWallpaper {
		cardOp := ThemeBackgroundCardOpacityFor(th, dark)
		k.CardOpacity = cardOp
		k.Raise = k.Raise.Alpha(cardOp)
		k.Raise2 = k.Raise2.Alpha(min(float32(1), cardOp+0.08))
		k.SidebarBg = k.SidebarBg.Alpha(wallpaperSidebarOpacity(cardOp, dark))
	} else {
		k.CardOpacity = 1
	}

	return k
}

// wallpaperSidebarOpacity derives a lighter frosted-glass fill for the main
// sidebar over wallpaper themes so the sidebar/content boundary stays airy and
// unified with the translucent canvas rather than forming an opaque slab.
// When the user explicitly pins CardOpacity to 100%, keep SidebarBg solid.
func wallpaperSidebarOpacity(cardOp float32, dark bool) float32 {
	if cardOp >= 0.995 {
		return 1
	}
	scale := float32(0.50)
	if dark {
		scale = 0.48
	}
	return max(float32(0.24), min(float32(0.52), cardOp*scale))
}

func bestInkOn(bg, darkCand style.Color) style.Color {
	white := style.Hex("#ffffff")
	nearBlack := style.Hex("#12131a")
	best := white
	bestC := Contrast(white, bg)
	if c := Contrast(nearBlack, bg); c > bestC {
		best, bestC = nearBlack, c
	}
	if darkCand.A == 255 {
		if c := Contrast(darkCand, bg); c >= 7.0 && c >= bestC-0.5 {
			best = darkCand
		}
	}
	return best
}

func backgroundHasWallpaper(bg *themes.Background) bool {
	if bg == nil {
		return false
	}
	switch bg.Mode {
	case "album":
		return true
	case "image":
		return strings.TrimSpace(bg.AssetID) != "" || strings.TrimSpace(bg.ImageURL) != ""
	default:
		return false
	}
}

// ThemeHasWallpaperFor reports whether th enables a visible wallpaper layer on
// the requested dark/light side.
func ThemeHasWallpaperFor(th *themes.Theme, dark bool) bool {
	if th == nil {
		return false
	}
	return backgroundHasWallpaper(th.BackgroundFor(dark))
}

// ThemeHasWallpaper reports whether th enables a visible wallpaper layer on
// either appearance side.
func ThemeHasWallpaper(th *themes.Theme) bool {
	if th == nil {
		return false
	}
	return backgroundHasWallpaper(th.Background) || backgroundHasWallpaper(th.DarkBackground) || backgroundHasWallpaper(th.LightBackground)
}

// ThemeBackgroundBlurFor returns the effective blur radius in DIPs for dark/light.
func ThemeBackgroundBlurFor(th *themes.Theme, dark bool) float32 {
	bg := th.BackgroundFor(dark)
	if bg == nil || bg.Blur == nil {
		return 14
	}
	return max(float32(0), min(float32(48), *bg.Blur))
}

// ThemeBackgroundBlur returns the effective blur radius in DIPs (default 14).
func ThemeBackgroundBlur(th *themes.Theme) float32 {
	return ThemeBackgroundBlurFor(th, true)
}

// ThemeBackgroundDim returns the effective veil opacity over the background image.
func ThemeBackgroundDim(th *themes.Theme, dark bool) float32 {
	if bg := th.BackgroundFor(dark); bg != nil && bg.Dim != nil {
		return max(float32(0), min(float32(0.95), *bg.Dim))
	}
	if dark {
		return 0.58
	}
	return 0.72
}

// ThemeBackgroundCardOpacityFor returns the effective card/sidebar opacity for dark/light.
func ThemeBackgroundCardOpacityFor(th *themes.Theme, dark bool) float32 {
	if bg := th.BackgroundFor(dark); bg != nil && bg.CardOpacity != nil {
		return max(float32(0.35), min(float32(1), *bg.CardOpacity))
	}
	return 0.78
}

// ThemeBackgroundCardOpacity returns the effective card/sidebar opacity over wallpaper.
func ThemeBackgroundCardOpacity(th *themes.Theme) float32 {
	return ThemeBackgroundCardOpacityFor(th, true)
}

// PreviewTheme builds a *ui.Theme for rendering miniature theme gallery cards
// via ui.Themed without touching the window's active theme.
func PreviewTheme(th *themes.Theme, dark bool, osAccent style.Color) *ui.Theme {
	k := CompileTokens(th, dark, osAccent)
	return ThemeFromTokens(&k, 0)
}

// FormatHex formats c as #rrggbb (or #rrggbbaa when translucent).
func FormatHex(c style.Color) string {
	if c.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
}

func PtrFloat32(v float32) *float32 { return &v }
