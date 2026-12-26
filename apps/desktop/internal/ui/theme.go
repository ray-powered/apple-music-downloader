package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/locales"
	"amdl/internal/fontpack"
)

// syncTheme configures MyGo's window theme to match the app's appearance
// preference: an explicit "light"/"dark" override pins that theme, while
// "system" (or unset) uses SetThemes so the window follows OS appearance
// changes (and ui.Tester.SetDark) live. Scrollbar fade is handled per scroll
// container via Element.ScrollbarStyle so scrolling never invokes SetTheme.
func (a *App) syncTheme(c *ui.Context) {
	alpha := float32(0)
	if a.ScrollbarsAlways {
		alpha = 0.34
	}
	a.syncThemeAlpha(c, alpha)
}

// uiFontFamily returns the MyGo Theme.Font family chain for pref and locale.
// Empty string leaves MyGo on the platform's system UI font. IBM Plex Sans
// (Latin) leads the stack so its standard 1.30em metrics (lineGap=0) govern
// line spacing rather than the 2.00em hhea lineGap inside IBM Plex Sans SC/JP.
func uiFontFamily(pref, locale string, plexReady bool) string {
	if pref != "plex" || !plexReady {
		return ""
	}
	if locale == "ja" {
		return fontpack.FamilyLatin + ", " + fontpack.FamilyJP + ", " + fontpack.FamilySC + ", system-ui"
	}
	return fontpack.FamilyLatin + ", " + fontpack.FamilySC + ", " + fontpack.FamilyJP + ", system-ui"
}

func (a *App) effectiveUIFont() string {
	ready := a.Act != nil && a.Act.PlexFontsReady()
	return uiFontFamily(a.Settings.Font, locales.Current(), ready)
}

type appliedTheme struct {
	mode     string
	alpha    float32
	themeRev uint64
	draftRev uint64
	osAccent style.Color
	font     string
}

// forgetTheme releases the cached theme entry for c when its window view
// unmounts so closed windows (such as the tray panel) are not retained.
func (a *App) forgetTheme(c *ui.Context) {
	delete(a.appliedThemes, c)
}

// syncThemeAlpha applies the app's appearance preference and active theme
// palette with the given scrollbar opacity, skipping redundant SetTheme/
// SetThemes calls when nothing relevant changed.
func (a *App) syncThemeAlpha(c *ui.Context, scrollbarAlpha float32) {
	mode := a.effectiveAppearanceMode()
	if mode != "light" && mode != "dark" {
		mode = "system"
	}
	var themeRev, draftRev uint64
	if a.Store != nil {
		themeRev = a.Store.Themes.Rev
	}
	if a.sig.ready {
		draftRev = a.sig.revThemeDraft.Peek()
	}
	osAccent := ui.Untrack(func() style.Color { return c.Preferences().Accent })
	uiFont := a.effectiveUIFont()
	uitheme.ActiveUIFont = uiFont
	want := appliedTheme{
		mode:     mode,
		alpha:    scrollbarAlpha,
		themeRev: themeRev,
		draftRev: draftRev,
		osAccent: osAccent,
		font:     uiFont,
	}
	if cur, ok := a.appliedThemes[c]; ok && cur == want {
		return
	}
	if a.appliedThemes == nil {
		a.appliedThemes = map[*ui.Context]appliedTheme{}
	}
	a.appliedThemes[c] = want
	lightTok := CompileTokens(a.activeThemeDefFor(false), false, osAccent)
	darkTok := CompileTokens(a.activeThemeDefFor(true), true, osAccent)
	light := themeFromTokens(&lightTok, scrollbarAlpha)
	dark := themeFromTokens(&darkTok, scrollbarAlpha)
	light.Font = uiFont
	dark.Font = uiFont
	switch mode {
	case "light":
		c.SetTheme(light)
	case "dark":
		c.SetTheme(dark)
	default:
		c.SetThemes(light, dark)
	}
	c.SetTooltipStyle(style.Of(
		style.Padding(5, 9),
		style.Radius(radiusControl),
		style.Background(adaptiveInk.TooltipBg),
		style.TextColor(adaptiveInk.TooltipFg),
		style.BorderWidth(1),
		style.BorderColor(adaptiveInk.Line2),
		style.Shadow(style.BoxShadow{Y: 4, Blur: 14, Color: style.RGBA(0, 0, 0, 0.28)}),
	))
}
