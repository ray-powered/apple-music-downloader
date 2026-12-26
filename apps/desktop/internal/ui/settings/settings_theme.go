package settings

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/apps/desktop/locales"
	"amdl/internal/themes"
)

type ThemeEditorState struct {
	Open            bool
	creating        bool // opened from New instead of Customize
	editingExisting bool
	Draft           themes.Theme
	initialDraft    themes.Theme
	PreviewSide     string // "dark" or "light"
	showAdvanced    bool
	Uploading       bool
	UploadGen       uint64
	uploadName      string
	BgURLErr        string
	StatusMsg       string
	statusErr       bool

	ready           bool
	nameSig         *ui.Signal[string]
	sideSig         *ui.Signal[int]
	BgModeSig       *ui.Signal[int]
	BgURLSig        *ui.Signal[string]
	blurSig         *ui.Signal[float64]
	dimSig          *ui.Signal[float64]
	cardOpSig       *ui.Signal[float64]
	glowSig         *ui.Signal[int]
	unifiedTilesSig *ui.Signal[bool]
	osAccentSig     *ui.Signal[bool]

	colGround     *ui.Signal[style.Color]
	colSurface    *ui.Signal[style.Color]
	colFg         *ui.Signal[style.Color]
	colMuted      *ui.Signal[style.Color]
	colAccent     *ui.Signal[style.Color]
	colPill       *ui.Signal[style.Color]
	colInk        *ui.Signal[style.Color]
	colSurfaceAlt *ui.Signal[style.Color]
	colSidebar    *ui.Signal[style.Color]
	colLine       *ui.Signal[style.Color]
	colFaint      *ui.Signal[style.Color]
	colOK         *ui.Signal[style.Color]
	colWarn       *ui.Signal[style.Color]
	colBad        *ui.Signal[style.Color]
	colSkip       *ui.Signal[style.Color]
}

func (a View) EnsureThemeEditor() *ThemeEditorState {
	if a.ThemeEd() == nil {
		a.SetThemeEditor(&ThemeEditorState{})
	}
	ed := a.ThemeEd()
	if !ed.ready {
		ed.ready = true
		ed.nameSig = ui.NewSignal("")
		ed.sideSig = ui.NewSignal(0)
		ed.BgModeSig = ui.NewSignal(0)
		ed.BgURLSig = ui.NewSignal("")
		ed.blurSig = ui.NewSignal(14.0)
		ed.dimSig = ui.NewSignal(58.0)
		ed.cardOpSig = ui.NewSignal(78.0)
		ed.glowSig = ui.NewSignal(0)
		ed.unifiedTilesSig = ui.NewSignal(false)
		ed.osAccentSig = ui.NewSignal(false)

		ed.colGround = ui.NewSignal(uitheme.DarkTokens.Ground)
		ed.colSurface = ui.NewSignal(uitheme.DarkTokens.Raise)
		ed.colFg = ui.NewSignal(uitheme.DarkTokens.Fg)
		ed.colMuted = ui.NewSignal(uitheme.DarkTokens.Muted)
		ed.colAccent = ui.NewSignal(uitheme.DarkTokens.Accent)
		ed.colPill = ui.NewSignal(uitheme.DarkTokens.Pill)
		ed.colInk = ui.NewSignal(uitheme.DarkTokens.Ink)
		ed.colSurfaceAlt = ui.NewSignal(uitheme.DarkTokens.Raise2)
		ed.colSidebar = ui.NewSignal(uitheme.DarkTokens.Ground.Mix(uitheme.DarkTokens.Raise, 0.55))
		ed.colLine = ui.NewSignal(uitheme.DarkTokens.Line)
		ed.colFaint = ui.NewSignal(uitheme.DarkTokens.Faint)
		ed.colOK = ui.NewSignal(uitheme.DarkTokens.OK)
		ed.colWarn = ui.NewSignal(uitheme.DarkTokens.Warn)
		ed.colBad = ui.NewSignal(uitheme.DarkTokens.Bad)
		ed.colSkip = ui.NewSignal(uitheme.DarkTokens.Skip)
	}
	return ed
}

func (a View) allThemes() []themes.Theme {
	out := uitheme.BuiltinThemes()
	if a.Store() != nil {
		for _, ct := range a.Store().Themes.Custom {
			out = append(out, ct.Clone())
		}
	}
	return out
}

func (ed *ThemeEditorState) ActiveColors() *themes.Colors {
	if ed.PreviewSide == "light" {
		if ed.Draft.Light == nil {
			def := uitheme.BuiltinThemeByID("default")
			cp := *def.Light
			ed.Draft.Light = &cp
		}
		return ed.Draft.Light
	}
	if ed.Draft.Dark == nil {
		def := uitheme.BuiltinThemeByID("default")
		cp := *def.Dark
		ed.Draft.Dark = &cp
	}
	return ed.Draft.Dark
}

func (ed *ThemeEditorState) ensureBackgroundFor(dark bool) *themes.Background {
	initNone := func(isDark bool) *themes.Background {
		blur := float32(14)
		dim := float32(0.58)
		if !isDark {
			dim = 0.72
		}
		cardOp := float32(0.78)
		return &themes.Background{
			Mode:        "none",
			Blur:        &blur,
			Dim:         &dim,
			CardOpacity: &cardOp,
		}
	}
	// Materialize BOTH sides before mutating either side by deep-copying each
	// side's effective config (side-specific > legacy shared Background >
	// explicit "none"). That guarantees editing one side never contaminates the
	// other side and never wipes preset values such as Album Glass's Mode or
	// CardOpacity when only Blur/Dim is adjusted.
	if ed.Draft.DarkBackground == nil {
		if src := ed.Draft.BackgroundFor(true); src != nil {
			ed.Draft.DarkBackground = themes.CloneBackground(src)
		} else {
			ed.Draft.DarkBackground = initNone(true)
		}
	}
	if ed.Draft.LightBackground == nil {
		if src := ed.Draft.BackgroundFor(false); src != nil {
			ed.Draft.LightBackground = themes.CloneBackground(src)
		} else {
			ed.Draft.LightBackground = initNone(false)
		}
	}
	// Keep legacy Background mirrored to DarkBackground for older readers
	// (LightBackground is guaranteed non-nil so Light never falls back to it).
	ed.Draft.Background = ed.Draft.DarkBackground
	if dark {
		return ed.Draft.DarkBackground
	}
	return ed.Draft.LightBackground
}

func (ed *ThemeEditorState) EnsureBackground() *themes.Background {
	return ed.ensureBackgroundFor(ed.PreviewSide != "light")
}

func (ed *ThemeEditorState) syncSignalsFromDraft(osAccent style.Color) {
	dark := ed.PreviewSide != "light"
	tok := uitheme.CompileTokens(&ed.Draft, dark, osAccent)
	col := ed.ActiveColors()

	ed.nameSig.Set(ed.Draft.Name)
	if dark {
		ed.sideSig.Set(0)
	} else {
		ed.sideSig.Set(1)
	}
	ed.osAccentSig.Set(strings.EqualFold(strings.TrimSpace(col.Accent), "system"))
	ed.unifiedTilesSig.Set(col.UnifiedTiles)

	ed.colGround.Set(tok.Ground.Alpha(1))
	ed.colSurface.Set(tok.Raise.Alpha(1))
	ed.colFg.Set(tok.Fg.Alpha(1))
	ed.colMuted.Set(tok.Muted.Alpha(1))
	ed.colAccent.Set(tok.Accent.Alpha(1))
	ed.colPill.Set(tok.Pill.Alpha(1))
	ed.colInk.Set(tok.Ink.Alpha(1))
	ed.colSurfaceAlt.Set(tok.Raise2.Alpha(1))
	sb := tok.SidebarBg
	if !sb.IsSet() {
		sb = tok.Ground.Mix(tok.Raise, 0.55)
	}
	ed.colSidebar.Set(sb.Alpha(1))
	ed.colLine.Set(tok.Line)
	ed.colFaint.Set(tok.Faint.Alpha(1))
	ed.colOK.Set(tok.OK.Alpha(1))
	ed.colWarn.Set(tok.Warn.Alpha(1))
	ed.colBad.Set(tok.Bad.Alpha(1))
	ed.colSkip.Set(tok.Skip.Alpha(1))

	bg := ed.Draft.BackgroundFor(dark)
	bgMode := "none"
	bgURL := ""
	if bg != nil {
		bgMode = bg.Mode
		bgURL = bg.ImageURL
	}
	switch bgMode {
	case "image":
		ed.BgModeSig.Set(1)
	case "album":
		ed.BgModeSig.Set(2)
	default:
		ed.BgModeSig.Set(0)
	}
	ed.BgURLSig.Set(bgURL)
	ed.blurSig.Set(float64(uitheme.ThemeBackgroundBlurFor(&ed.Draft, dark)))
	ed.dimSig.Set(math.Round(float64(uitheme.ThemeBackgroundDim(&ed.Draft, dark) * 100)))
	ed.cardOpSig.Set(math.Round(float64(uitheme.ThemeBackgroundCardOpacityFor(&ed.Draft, dark) * 100)))

	switch ed.Draft.Backdrop {
	case "subtle":
		ed.glowSig.Set(1)
	case "off":
		ed.glowSig.Set(2)
	default:
		ed.glowSig.Set(0)
	}
}

func (a View) OpenThemeEditor(base *themes.Theme, asNew bool, c *ui.Context) {
	ed := a.EnsureThemeEditor()
	def := uitheme.BuiltinThemeByID("default")
	var src themes.Theme
	if base != nil {
		src = base.Clone()
	} else {
		src = def.Clone()
	}
	if src.Dark == nil {
		cp := *def.Dark
		src.Dark = &cp
	}
	if src.Light == nil {
		cp := *def.Light
		src.Light = &cp
	}
	if src.Backdrop == "" {
		src.Backdrop = "adaptive"
	}
	if src.SidebarMaterial == "" {
		src.SidebarMaterial = "auto"
	}
	if asNew || themes.IsBuiltin(src.ID) {
		ed.editingExisting = false
		src.ID = a.nextCustomThemeID(src.ID)
		if asNew {
			src.Name = locales.SettingsThemeNew()
		} else {
			src.Name += " · " + locales.SettingsThemeCustomBadge()
		}
	} else {
		ed.editingExisting = true
	}
	ed.Draft = src
	ed.Open = true
	ed.creating = asNew
	ed.showAdvanced = false
	ed.Uploading = false
	ed.UploadGen++
	ed.StatusMsg = ""
	ed.statusErr = false
	ed.uploadName = ""
	ed.BgURLErr = ""
	a.SetWallpaperErr("", "")
	if a.IsDark(c) {
		ed.PreviewSide = "dark"
	} else {
		ed.PreviewSide = "light"
	}
	var osAccent style.Color
	if c != nil {
		osAccent = ui.Untrack(func() style.Color { return c.Preferences().Accent })
	}
	ed.syncSignalsFromDraft(osAccent)
	ed.initialDraft = ed.Draft.Clone()
	uikit.BumpSignal(a.RevThemeDraft())
}

func (ed *ThemeEditorState) IsDirty() bool {
	return ed != nil && ed.Open && !reflect.DeepEqual(ed.Draft, ed.initialDraft)
}

func (a View) confirmDiscardThemeDraft(onDiscard func()) {
	if !a.ThemeEd().IsDirty() {
		onDiscard()
		return
	}
	a.OpenConfirm(&uikit.PendingChange{
		Open:   true,
		Danger: true,
		Verb:   locales.ActionDiscard(),
		Title:  locales.SettingsThemeDiscardTitle(),
		Body:   locales.SettingsThemeDiscardBody(),
		Apply:  onDiscard,
	})
}

func (a View) CloseThemeEditor() {
	if a.ThemeEd() == nil {
		return
	}
	a.ThemeEd().Open = false
	a.ThemeEd().Uploading = false
	a.ThemeEd().UploadGen++
	a.ThemeEd().initialDraft = themes.Theme{}
	a.ThemeEd().PreviewSide = ""
	a.ThemeEd().StatusMsg = ""
	a.ThemeEd().statusErr = false
	a.ThemeEd().BgURLErr = ""
	a.SetWallpaperErr("", "")
	uikit.BumpSignal(a.RevThemeDraft())
}

func (a View) nextCustomThemeID(seed string) string {
	base := slugifyThemeID(seed)
	if base == "" || themes.IsBuiltin(base) {
		if base == "" || base == "default" {
			base = "custom"
		} else {
			base = base + "-custom"
		}
	}
	used := map[string]bool{}
	for _, id := range themes.BuiltinIDs {
		used[id] = true
	}
	if a.Store() != nil {
		for _, ct := range a.Store().Themes.Custom {
			used[ct.ID] = true
		}
	}
	if !used[base] {
		return base
	}
	for i := 2; i < 999; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if !used[cand] {
			return cand
		}
	}
	return fmt.Sprintf("custom-%d", time.Now().Unix()%100000)
}

func slugifyThemeID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevDash := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			b.WriteByte(ch)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 48 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// Selection changes only update the highlights and picker values. Keep
// focus and menus mounted until the list of available themes changes.
func (a View) themeListKey() string {
	_ = a.RevThemes().Get()
	if a.Store() == nil || len(a.Store().Themes.Custom) == 0 {
		return ""
	}
	var b strings.Builder
	for _, ct := range a.Store().Themes.Custom {
		fmt.Fprintf(&b, "%s:%d;", ct.ID, ct.UpdatedAt.UnixNano())
	}
	return b.String()
}

func (a View) themeSettingsBlock() {
	c := ui.Current()
	ed := a.EnsureThemeEditor()

	// Header row: label + compact right-aligned status feedback (zero height jump).
	ui.Column().Style(style.Gap(10), style.Padding(12, 0)).Children(func() {
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Text(locales.SettingsThemePresetLabel()).Style(style.FontSize(13), style.FontWeight(600), style.Grow(1))
			ui.DynamicOn(func() struct {
				msg string
				err bool
			} {
				_ = a.RevThemes().Get()
				_ = a.RevThemeDraft().Get()
				if ed.StatusMsg != "" {
					return struct {
						msg string
						err bool
					}{msg: ed.StatusMsg, err: ed.statusErr}
				}
				if a.Store() != nil && a.Store().Themes.Err != "" {
					return struct {
						msg string
						err bool
					}{msg: a.Store().Themes.Err, err: true}
				}
				return struct {
					msg string
					err bool
				}{}
			}, func(st struct {
				msg string
				err bool
			}) {
				if st.msg == "" {
					return
				}
				col := uitheme.AdaptiveInk.OK
				if st.err {
					col = uitheme.AdaptiveInk.Bad
				}
				ui.Text(st.msg).Tooltip(st.msg).Style(style.FontSize(12), style.TextColor(col), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
			})
		})

		// Live-rendered theme preset + custom gallery cards. Key only on the
		// custom theme list revision (never on dark/light or active selection)
		// so Dark <-> Light flips and preset clicks rebuild 0 nodes.
		ui.DynamicOn(a.themeListKey, func(_ string) {
			list := a.allThemes()
			// Balance rows so a narrow window does not strand one preset.
			const gap = 10
			ui.Box().Style(style.Columns(func() style.TrackList {
				fit := max(1, int(a.SettingsWidth()-2*uitheme.PadCard+gap)/(134+gap))
				rows := (len(list) + fit - 1) / fit
				return style.Repeat((len(list)+rows-1)/rows, style.Fr(1))
			}), style.Gap(gap)).Children(func() {
				for i := range list {
					th := list[i]
					a.themePresetCard(&th, c)
				}
			})
		})

		// Weak action strip merged onto one clean row below the gallery.
		ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			// Preserve both hit targets while the active action becomes
			// Cancel. The other action must not silently replace this draft.
			open := func() bool {
				_ = a.RevThemeDraft().Get()
				return ed.Open
			}
			editorButton := func(label string, icon *ui.SVG, create bool) {
				ui.DynamicOn(open, func(editing bool) {
					text, glyph := label, icon
					cancel := editing && ed.creating == create
					if cancel {
						text, glyph = locales.ActionCancel(), uitheme.IcCross
					}
					uikit.ButtonRooms(uikit.ButtonPlain, text, glyph, editing && !cancel, label, locales.ActionCancel()).OnClick(func() {
						if cancel {
							a.confirmDiscardThemeDraft(a.CloseThemeEditor)
							return
						}
						base := uitheme.BuiltinThemeByID("default")
						if !create {
							base = a.ThemeByID(a.ActiveThemeSelection().ThemeID)
						}
						a.OpenThemeEditor(base, create, c)
					})
				})
			}
			editorButton(locales.SettingsThemeCustomize(), uitheme.IcPalette, false)
			editorButton(locales.SettingsThemeNew(), uitheme.IcPlus, true)
			uikit.Button(uikit.ButtonGhost, locales.SettingsThemeCopyJSON(), uitheme.IcCopy).OnClick(func() {
				th := a.ActiveThemeDef()
				if th == nil {
					return
				}
				raw, err := json.MarshalIndent(th, "", "  ")
				if err != nil {
					return
				}
				if a.Actions() != nil {
					a.Actions().CopyText(string(raw))
				}
				ed.StatusMsg = locales.SettingsThemeCopied()
				ed.statusErr = false
				uikit.BumpSignal(a.RevThemeDraft())
			})
			uikit.Button(uikit.ButtonGhost, locales.SettingsThemeImportJSON(), uitheme.IcLink).Disabled(open).OnClick(func() {
				a.importThemeFromClipboard(c)
			})
		})
	})
}

func (a View) showThemePairing() bool {
	_ = a.RevSettingsForm().Get()
	_ = a.RuntimeSettings()
	mode := a.EffectiveTheme()
	return mode == "" || mode == "system"
}

func (a View) themeEditorSection() {
	c := ui.Current()
	ed := a.EnsureThemeEditor()
	// In-place live Theme Studio editor.
	ui.Show(func() bool {
		_ = a.RevThemeDraft().Get()
		return ed.Open
	}, func() {
		ui.Column().Style(a.RevealMotion()).Children(func() {
			a.themeStudio(c)
		})
	})
}

func (a View) themePresetCard(th *themes.Theme, c *ui.Context) {
	themeCopy := th.Clone()
	id := themeCopy.ID
	hasWall := func() bool { return uitheme.ThemeHasWallpaperFor(&themeCopy, a.IsDark(c)) }
	isCustom := !themes.IsBuiltin(id)

	isActive := ui.NewMemo(func() bool {
		_ = a.RevThemes().Get()
		return a.ActiveThemeSelection().ThemeID == id
	})
	previewMemo := ui.NewMemo(func() *ui.Theme {
		return uitheme.PreviewTheme(&themeCopy, a.IsDark(c), c.Preferences().Accent)
	})

	card := ui.ButtonBase().Key("theme-card-"+id).Label(themeCopy.Name).Tooltip(themeCopy.Name).Checked(isActive.Get).Style(
		style.MinWidth(0),
		style.Radius(uitheme.RadiusControl),
		style.BorderWidth(1.5),
		style.BorderColor(func() style.Color {
			if isActive.Get() {
				return uitheme.AdaptiveInk.Accent
			}
			return uitheme.AdaptiveInk.Line
		}),
		style.Background(uitheme.AdaptiveInk.Raise),
		style.Overflow(style.Clip),
		style.Direction(style.Vertical),
		style.Cursor(style.CursorPointer),
		style.Hover(style.BorderColor(uitheme.AdaptiveInk.Accent)),
	)
	card.OnClick(func() {
		applyPreset := func() {
			if a.ThemeEd() != nil && a.ThemeEd().Open {
				a.CloseThemeEditor()
			}
			if a.Store() != nil {
				sel := a.ActiveThemeSelection()
				sel.ThemeID = id
				a.Store().SetActiveTheme(sel)
			}
			a.Sync()
		}
		a.confirmDiscardThemeDraft(applyPreset)
	})
	card.Children(func() {
		// Real miniature AMDL preview rendered inside reactive ui.Themed so
		// Dark <-> Light flips repaint in place with zero rebuilt nodes.
		previewAttrs := []style.Attr{
			style.Width(style.Fill),
			style.Height(62),
			style.Direction(style.Horizontal),
			style.Background(uitheme.AdaptiveInk.Ground),
			style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				if hasWall() {
					return ui.GradientFill(ui.LinearGradient{
						From:  uitheme.AdaptiveInk.Accent.Alpha(0.42),
						To:    uitheme.AdaptiveInk.Skip.Alpha(0.36),
						Angle: 135,
					})
				}
				return style.Attr{}
			}),
		}
		ui.Themed(previewMemo.Get).Style(previewAttrs...).Children(func() {
			// Mini sidebar.
			ui.Column().Style(
				style.Width(28),
				style.Height(style.Fill),
				style.Padding(7, 6),
				style.Gap(5),
				style.Background(uitheme.AdaptiveInk.SidebarBg),
				style.BorderWidth(0, 1, 0, 0),
				style.BorderColor(uitheme.AdaptiveInk.Line),
			).Children(func() {
				for _, col := range []style.Color{uitheme.AdaptiveInk.TileHome, uitheme.AdaptiveInk.TileQueue, uitheme.AdaptiveInk.TileLibrary} {
					ui.Box().Style(style.Width(14), style.Height(6), style.Radius(3), style.Background(col))
				}
			})
			// Mini content area with floating card & accent pill.
			ui.Column().Style(
				style.Grow(1),
				style.Height(style.Fill),
				style.Padding(7, 8),
				style.Gap(5),
				style.Justify(style.SpaceBetween),
			).Children(func() {
				ui.Row().Style(style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
					ui.Box().Style(style.Width(38), style.Height(5), style.Radius(2.5), style.Background(uitheme.AdaptiveInk.Fg))
					ui.Show(hasWall, func() {
						ui.Icon(uitheme.IcImage).Style(style.FontSize(10), style.TextColor(uitheme.AdaptiveInk.Accent))
					}, func() {
						ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(uitheme.AdaptiveInk.OK))
					})
				})
				ui.Column().Style(
					style.Width(style.Fill),
					style.Padding(5, 6),
					style.Gap(4),
					style.Radius(5),
					style.Background(uitheme.AdaptiveInk.Raise),
					style.BorderWidth(1),
					style.BorderColor(uitheme.AdaptiveInk.Line),
				).Children(func() {
					ui.Box().Style(style.Width(54), style.Height(4), style.Radius(2), style.Background(uitheme.AdaptiveInk.Muted))
					ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
						ui.Box().Style(style.Width(24), style.Height(7), style.Radius(3.5), style.Background(uitheme.AdaptiveInk.Accent))
						ui.Box().Style(style.Width(18), style.Height(7), style.Radius(3.5), style.Background(uitheme.AdaptiveInk.Pill))
					})
				})
			})
		})
		// Footer bar with name + active check / custom badge.
		ui.Row().Style(
			style.Width(style.Fill),
			style.Height(30),
			style.Padding(0, 9),
			style.Gap(6),
			style.Align(style.Center),
			style.BorderWidth(1, 0, 0, 0),
			style.BorderColor(uitheme.AdaptiveInk.Line),
		).Children(func() {
			ui.Text(themeCopy.Name).TooltipTruncated().Style(
				style.FontSize(12), style.FontWeight(600),
				style.Grow(1), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"),
			)
			ui.Show(isActive.Get, func() {
				ui.Icon(uitheme.IcCheck).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Accent), style.NoShrink(true))
			}, func() {
				if isCustom {
					ui.Text(locales.SettingsThemeCustomBadge()).Style(style.FontSize(10), style.TextColor(uitheme.AdaptiveInk.Faint), style.NoShrink(true))
				}
			})
		})
	})
}

func (a View) ThemePairingRow() {
	ui.DynamicOn(a.themeListKey, func(_ string) {
		list := a.allThemes()
		names := map[string]int{}
		for _, th := range list {
			names[th.Name]++
		}
		opts := []uikit.SettingsChoice{{Value: "", Label: locales.SettingsThemePairingFollow()}}
		for _, th := range list {
			name := th.Name
			if names[name] > 1 {
				name += " · " + th.ID
			}
			opts = append(opts, uikit.SettingsChoice{Value: th.ID, Label: name})
		}
		picker := func(key, title string, dark bool) {
			read := func() string {
				_ = a.RevThemes().Get()
				sel := a.ActiveThemeSelection()
				return uikit.Pick(dark, sel.DarkThemeID, sel.LightThemeID)
			}
			cur := ui.NewSignal(ui.Untrack(read))
			ui.Watch(read, func(v, _ string) { cur.Set(v) })
			ui.Row().Style(style.Gap(8), style.Dynamic(func() style.Attr {
				if uikit.SettingsRowStacked() {
					return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Padding(10, 0), style.MinHeight(uikit.SettingsRowHeight))
				}
				return style.Of(style.Direction(style.Horizontal), style.Align(style.Center), style.Height(uikit.SettingsRowHeight))
			})).Children(func() {
				ui.Text(title).Style(uikit.ChildLabel(), style.Dynamic(func() style.Attr {
					if uikit.SettingsRowStacked() {
						return style.Of()
					}
					return style.Of(style.Grow(1))
				}))
				uikit.SettingsSelect(key, title, uikit.SettingsChoiceWidth, cur, opts).OnChange(func() {
					if a.Store() == nil {
						return
					}
					next := a.ActiveThemeSelection()
					if dark {
						next.DarkThemeID = cur.Peek()
					} else {
						next.LightThemeID = cur.Peek()
					}
					a.Store().SetActiveTheme(next)
				})
			})
		}
		picker("pair-light", locales.SettingsThemePairingLight(), false)
		picker("pair-dark", locales.SettingsThemePairingDark(), true)
	})
}

func (a View) themeStudio(c *ui.Context) {
	ed := a.EnsureThemeEditor()

	notifyDraft := func() {
		uikit.BumpSignal(a.RevThemeDraft())
	}

	uikit.SettingsCard().Style(style.Gap(14)).Children(func() {
		// Studio Header: Name input + Dark/Light editing switch + live WCAG contrast + Save/Cancel.
		ui.Row().Style(style.Gap(10), style.Wrap(true), style.Align(style.Center)).Children(func() {
			nameIn := uikit.Field("theme-studio-name", ed.nameSig, locales.SettingsThemeNamePlaceholder(), false)
			nameIn.Style(style.MinWidth(160), style.Grow(1))
			nameIn.OnChange(func() {
				ed.Draft.Name = ed.nameSig.Peek()
			})

			sideTrack := uikit.SettingsSegments("theme-studio-side", ed.sideSig, []string{
				locales.SettingsThemeEditDark(),
				locales.SettingsThemeEditLight(),
			})
			sideTrack.OnChange(func() {
				// Invalidate any in-flight upload or stale URL validation state
				// from the previous side so callbacks or errors never bleed
				// across Dark <-> Light modes (#768 + Astra B1).
				ed.UploadGen++
				ed.Uploading = false
				ed.uploadName = ""
				ed.BgURLErr = ""
				ed.StatusMsg = ""
				ed.statusErr = false
				a.SetWallpaperErr("", "")
				if ed.sideSig.Peek() == 1 {
					ed.PreviewSide = "light"
				} else {
					ed.PreviewSide = "dark"
				}
				ed.syncSignalsFromDraft(ui.Untrack(func() style.Color { return c.Preferences().Accent }))
				notifyDraft()
			})

			// Compute real WCAG contrast incorporating active wallpaper luminance,
			// veil dim, and card opacity so low-dim extreme wallpapers warn honestly.
			contrast := ui.NewMemo(func() float64 {
				_ = a.RevThemeDraft().Get()
				_ = a.RevWallpaper().Get()
				return a.WallpaperCanvasContrast(&ed.Draft, ed.PreviewSide != "light", c.Preferences().Accent)
			})
			// Live WCAG contrast readout for Fg on Ground.
			ui.Text(func() string {
				ratio := contrast.Get()
				rStr := fmt.Sprintf("%.1f", ratio)
				if ratio >= 4.5 {
					return locales.SettingsThemeContrastOK(rStr)
				}
				return locales.SettingsThemeContrastLow(rStr)
			}).Style(style.FontSize(11.5), style.FontWeight(600), style.SingleLine(true), style.TextColor(func() style.Color {
				if contrast.Get() >= 4.5 {
					return uitheme.AdaptiveInk.OK
				}
				return uitheme.AdaptiveInk.Warn
			}))
		})

		// Basic and advanced colors use the same grid. A change of window
		// width only changes its tracks; open wells keep their identity.
		colorGrid := func(rows func()) {
			ui.Box().Style(style.Columns(func() style.TrackList {
				cols := min(3, max(1, int(a.SettingsWidth()-2*uitheme.PadCard+24)/244))
				return style.Repeat(cols, style.Fr(1))
			}), style.GapX(24), style.GapY(8)).Children(rows)
		}
		colorRow := func(key, title string, sig *ui.Signal[style.Color], apply func(hex string)) {
			ui.Row().Key(key).Style(style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(title).TooltipTruncated().Style(style.FontSize(12.5), style.FontWeight(500), style.Grow(1),
					style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"))
				ui.Text(func() string { return uitheme.FormatHex(sig.Get()) }).Style(uikit.MonoStyle(11), style.TextColor(uitheme.AdaptiveInk.Muted))
				ThemeColorWell(sig, title, func() {
					apply(uitheme.FormatHex(sig.Peek()))
					notifyDraft()
				})
			})
		}
		ui.Column().Style(style.Gap(10)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				uikit.SettingsHeading(locales.SettingsThemeCoreColors()).Style(style.Grow(1))
				title := locales.SettingsThemeFollowOSAccent()
				ui.Text(title).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted))
				uikit.Toggle("theme-system-accent", ed.osAccentSig, title).OnChange(func() {
					if ed.osAccentSig.Peek() {
						ed.ActiveColors().Accent = "system"
						if acc := ui.Untrack(func() style.Color { return c.Preferences().Accent }); acc.IsSet() {
							ed.colAccent.Set(acc.Alpha(1))
						}
					} else {
						ed.ActiveColors().Accent = uitheme.FormatHex(ed.colAccent.Peek())
					}
					notifyDraft()
				})
			})
			colorGrid(func() {
				colorRow("c-ground", locales.SettingsThemeColorCanvas(), ed.colGround, func(h string) { ed.ActiveColors().Ground = h })
				colorRow("c-surface", locales.SettingsThemeColorCards(), ed.colSurface, func(h string) { ed.ActiveColors().Surface = h })
				colorRow("c-fg", locales.SettingsThemeColorText(), ed.colFg, func(h string) { ed.ActiveColors().Fg = h })
				colorRow("c-muted", locales.SettingsThemeColorMuted(), ed.colMuted, func(h string) { ed.ActiveColors().Muted = h })
				colorRow("c-accent", locales.SettingsThemeColorAccent(), ed.colAccent, func(h string) {
					ed.osAccentSig.Set(false)
					ed.ActiveColors().Accent = h
				})
				colorRow("c-pill", locales.SettingsThemeColorPill(), ed.colPill, func(h string) { ed.ActiveColors().Pill = h })
			})
		})

		// Background image & album glow controls.
		ui.Box().Style(style.Height(1), style.Background(uitheme.AdaptiveInk.Line))
		ui.Column().Style(style.Gap(10)).Children(func() {
			ui.Row().Style(style.Gap(12), style.Wrap(true), style.Align(style.Center)).Children(func() {
				ui.Text(locales.SettingsThemeBackground()).Style(style.FontSize(13), style.FontWeight(600), style.Grow(1))
				bgTrack := uikit.SettingsSegments("theme-bg-mode", ed.BgModeSig, []string{
					locales.SettingsThemeBgNone(),
					locales.SettingsThemeBgImage(),
					locales.SettingsThemeBgAlbum(),
				})
				bgTrack.OnChange(func() {
					ed.UploadGen++
					ed.Uploading = false
					ed.BgURLErr = ""
					ed.uploadName = ""
					a.SetWallpaperErr("", "")
					bg := ed.EnsureBackground()
					switch ed.BgModeSig.Peek() {
					case 1:
						bg.Mode = "image"
						// Re-validate preserved draft input when returning to Image
						// mode so an invalid URL never lingers without its inline
						// validation error while keeping typed text editable.
						if u := strings.TrimSpace(ed.BgURLSig.Peek()); u != "" && !wallpaperui.IsValidWallpaperURL(u) {
							ed.BgURLErr = locales.SettingsThemeInvalidURL()
							bg.ImageURL = ""
						}
					case 2:
						bg.Mode = "album"
					default:
						bg.Mode = "none"
					}
					notifyDraft()
					uikit.BumpSignal(a.RevWallpaper())
				})
			})

			a.SettingsChildren(func() bool { return ed.BgModeSig.Get() != 0 }, func() {
				// Custom image upload + URL input.
				ui.Show(func() bool { return ed.BgModeSig.Get() == 1 }, func() {
					ui.Box().Style(a.settingsInputColumns(), style.Align(style.Center), style.Gap(8), style.Padding(8, 0), a.SettingsReveal()).Children(func() {
						ui.Row().Style(style.Gap(8), style.Height(32), style.Align(style.Center)).Children(func() {
							ui.Text(locales.SettingsThemeImageSource()).Style(uikit.ChildLabel(), style.NoShrink(true))
							ui.Show(func() bool {
								_ = a.RevThemeDraft().Get()
								bg := ed.Draft.BackgroundFor(ed.PreviewSide != "light")
								return strings.TrimSpace(ed.BgURLSig.Get()) != "" || (bg != nil && (bg.AssetID != "" || bg.ImageURL != ""))
							}, func() {
								uikit.Button(uikit.ButtonGhost, locales.SettingsThemeClearImage(), uitheme.IcCross).OnClick(func() {
									ed.UploadGen++
									ed.Uploading = false
									bg := ed.EnsureBackground()
									if prev := bg.ImageURL; prev != "" && a.Wallpapers() != nil {
										a.Wallpapers().ClearError(prev)
									}
									bg.AssetID = ""
									bg.ImageURL = ""
									ed.uploadName = ""
									ed.BgURLErr = ""
									ed.BgURLSig.Set("")
									a.SetWallpaperErr("", "")
									notifyDraft()
									uikit.BumpSignal(a.RevWallpaper())
								})
							})
							ui.Text(func() string {
								_ = a.RevThemeDraft().Get()
								if ed.uploadName != "" {
									return ed.uploadName
								}
								if bg := ed.Draft.BackgroundFor(ed.PreviewSide != "light"); bg != nil && bg.AssetID != "" {
									if len(bg.AssetID) > 12 {
										return bg.AssetID[:12] + "…"
									}
									return bg.AssetID
								}
								return ""
							}).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Faint), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
						})
						ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
							urlIn := uikit.Field("theme-bg-url", ed.BgURLSig, locales.SettingsThemeImageURLPlaceholder(), true)
							urlIn.Style(style.MinWidth(120))
							urlIn.OnChange(func() {
								ed.UploadGen++
								ed.Uploading = false
								bg := ed.EnsureBackground()
								u := strings.TrimSpace(ed.BgURLSig.Peek())
								if a.Wallpapers() != nil {
									if bg.ImageURL != "" {
										a.Wallpapers().ClearError(bg.ImageURL)
									}
									if u != "" {
										a.Wallpapers().ClearError(u)
										if strings.HasPrefix(u, "/api/v1/themes/assets/") && a.Store() != nil && a.Store().Client() != nil {
											a.Wallpapers().ClearError(strings.TrimRight(a.Store().Client().Base(), "/") + u)
										}
									}
								}
								if u != "" && !wallpaperui.IsValidWallpaperURL(u) {
									ed.BgURLErr = locales.SettingsThemeInvalidURL()
									bg.ImageURL = ""
									bg.AssetID = ""
									ed.uploadName = ""
									a.SetWallpaperErr("", "")
								} else {
									ed.BgURLErr = ""
									bg.ImageURL = u
									if u != "" {
										bg.AssetID = ""
										ed.uploadName = ""
									}
									a.SetWallpaperErr("", "")
								}
								notifyDraft()
								uikit.BumpSignal(a.RevWallpaper())
							})
							ui.DynamicOn(func() bool {
								_ = a.RevThemeDraft().Get()
								return ed.Uploading
							}, func(up bool) {
								txt := locales.SettingsThemeChooseImage()
								if up {
									txt = locales.SettingsThemeUploading()
								}
								uikit.ButtonRooms(uikit.ButtonPlain, txt, uitheme.IcImage, up || a.PickImageFile() == nil,
									locales.SettingsThemeChooseImage(), locales.SettingsThemeUploading(),
								).OnClick(func() {
									a.ChooseAndUploadWallpaper(c)
								})
							})
						})
						urlErrFn := func() string {
							_ = a.RevThemeDraft().Get()
							if ed.BgURLErr != "" {
								return ed.BgURLErr
							}
							return a.WallpaperErrFor(ed.BgURLSig.Get())
						}
						ui.Show(func() bool { return urlErrFn() != "" }, func() {
							ui.Text(urlErrFn).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Bad))
						})
					})
				})

				// Wallpaper sliders (Blur, Overlay Dim / Soft Veil, Card Opacity).
				sliderRow := func(key string, titleFn func() string, sig *ui.Signal[float64], lo, hi float64, unit string, apply func(float64)) {
					readout := func() {
						ui.Text(func() string {
							return fmt.Sprintf("%.0f%s", math.Round(sig.Get()), unit)
						}).Style(uikit.MonoStyle(11.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.Width(42), style.TextAlign(style.End), style.NoShrink(true))
					}
					ui.DynamicOn(a.IsPhone, func(phone bool) {
						if phone {
							ui.Column().Key(key).Style(style.Width(style.Fill), style.Padding(10, 0), style.Gap(6)).Children(func() {
								ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
									ui.Text(titleFn).Style(uikit.ChildLabel(), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									readout()
								})
								ui.Slider(sig, lo, hi).Label(titleFn).Style(style.Width(style.Fill)).OnChange(func() {
									apply(sig.Peek())
									notifyDraft()
								})
							})
							return
						}
						ui.Row().Key(key).Style(style.Height(uikit.SettingsRowHeight), style.Gap(12), style.Align(style.Center)).Children(func() {
							ui.Text(titleFn).Style(uikit.ChildLabel(), style.Grow(1), style.SingleLine(true))
							ui.Slider(sig, lo, hi).Label(titleFn).Style(style.Width(260), style.Shrink(1)).OnChange(func() {
								apply(sig.Peek())
								notifyDraft()
							})
							readout()
						})
					})
				}
				sliderRow("bg-blur", locales.SettingsThemeBlur, ed.blurSig, 0, 48, " px", func(v float64) {
					f := float32(math.Round(v))
					ed.EnsureBackground().Blur = &f
				})
				sliderRow("bg-dim", func() string {
					if ed.sideSig.Get() == 1 {
						return locales.SettingsThemeVeil()
					}
					return locales.SettingsThemeDim()
				}, ed.dimSig, 15, 90, "%", func(v float64) {
					f := float32(math.Round(v)) / 100
					ed.EnsureBackground().Dim = &f
				})
				sliderRow("bg-card-op", locales.SettingsThemeCardOpacity, ed.cardOpSig, 55, 100, "%", func(v float64) {
					f := float32(math.Round(v)) / 100
					ed.EnsureBackground().CardOpacity = &f
				})
			})

			// Album ambient glow mode.
			ui.Row().Style(style.Gap(12), style.Wrap(true), style.Align(style.Center)).Children(func() {
				ui.Text(locales.SettingsThemeGlow()).Style(style.FontSize(13), style.FontWeight(600), style.Grow(1))
				glowTrack := uikit.SettingsSegments("theme-glow-mode", ed.glowSig, []string{
					locales.SettingsThemeGlowAdaptive(),
					locales.SettingsThemeGlowSubtle(),
					locales.SettingsThemeGlowOff(),
				})
				glowTrack.OnChange(func() {
					switch ed.glowSig.Peek() {
					case 1:
						ed.Draft.Backdrop = "subtle"
					case 2:
						ed.Draft.Backdrop = "off"
					default:
						ed.Draft.Backdrop = "adaptive"
					}
					notifyDraft()
				})
			})
		})

		// Advanced colors collapsible toggle.
		ui.Box().Style(style.Height(1), style.Background(uitheme.AdaptiveInk.Line))
		advanced := func() bool {
			_ = a.RevThemeDraft().Get()
			return ed.showAdvanced
		}
		advBtn := ui.ButtonBase().Key("theme-adv-toggle").Label(locales.SettingsThemeAdvancedColors()).Expanded(advanced).Style(
			style.Padding(4, 0), style.Gap(6), style.Justify(style.Start), style.Align(style.Center), style.Cursor(style.CursorPointer),
		)
		advBtn.OnClick(func() {
			ed.showAdvanced = !ed.showAdvanced
			notifyDraft()
		})
		advBtn.Children(func() {
			ui.DynamicOn(advanced, func(open bool) {
				ic := uitheme.IcChevron
				if open {
					ic = uitheme.IcChevronUp
				}
				ui.Icon(ic).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Muted))
			})
			ui.Text(locales.SettingsThemeAdvancedColors()).Style(style.FontSize(13), style.FontWeight(600))
		})

		ui.Show(advanced, func() {
			ui.Column().Style(style.Gap(10), a.RevealMotion()).Children(func() {
				colorGrid(func() {
					colorRow("c-ink", locales.SettingsThemeColorInk(), ed.colInk, func(h string) { ed.ActiveColors().Ink = h })
					colorRow("c-surf-alt", locales.SettingsThemeColorSurfaceAlt(), ed.colSurfaceAlt, func(h string) { ed.ActiveColors().SurfaceAlt = h })
					colorRow("c-sidebar", locales.SettingsThemeColorSidebar(), ed.colSidebar, func(h string) { ed.ActiveColors().Sidebar = h })
					colorRow("c-line", locales.SettingsThemeColorLine(), ed.colLine, func(h string) { ed.ActiveColors().Line = h })
					colorRow("c-faint", locales.SettingsThemeColorFaint(), ed.colFaint, func(h string) { ed.ActiveColors().Faint = h })
					colorRow("c-ok", locales.SettingsThemeColorOK(), ed.colOK, func(h string) { ed.ActiveColors().OK = h })
					colorRow("c-warn", locales.SettingsThemeColorWarn(), ed.colWarn, func(h string) { ed.ActiveColors().Warn = h })
					colorRow("c-bad", locales.SettingsThemeColorBad(), ed.colBad, func(h string) { ed.ActiveColors().Bad = h })
					colorRow("c-skip", locales.SettingsThemeColorSkip(), ed.colSkip, func(h string) { ed.ActiveColors().Skip = h })
				})
				uikit.SettingsSwitch("theme-unified-tiles", ed.unifiedTilesSig, locales.SettingsThemeUnifiedTiles(), "").OnChange(func() {
					ed.ActiveColors().UnifiedTiles = ed.unifiedTilesSig.Peek()
					notifyDraft()
				})
			})
		})

		// Studio Footer: Delete (when editing existing custom theme) + Cancel + Save.
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			if ed.editingExisting {
				uikit.Button(uikit.ButtonGhost, locales.ActionDelete(), uitheme.IcTrash).Style(style.TextColor(uitheme.AdaptiveInk.Bad)).OnClick(func() {
					id := ed.Draft.ID
					name := strings.TrimSpace(ed.initialDraft.Name)
					if name == "" {
						name = strings.TrimSpace(ed.Draft.Name)
					}
					if name == "" {
						name = id
					}
					a.OpenConfirm(&uikit.PendingChange{
						Open:   true,
						Danger: true,
						Verb:   locales.ActionDelete(),
						Title:  locales.SettingsThemeDeleteTitle(name),
						Body:   locales.SettingsThemeDeleteBody(),
						Apply: func() {
							a.CloseThemeEditor()
							if a.Store() != nil {
								a.Store().DeleteCustomTheme(id, func(err error) {
									if err != nil {
										ed.StatusMsg = err.Error()
										ed.statusErr = true
										uikit.BumpSignal(a.RevThemeDraft())
									}
								})
							}
						},
					})
				})
			}
			ui.Spacer()
			uikit.Button(uikit.ButtonPlain, locales.ActionCancel(), nil).OnClick(func() {
				a.confirmDiscardThemeDraft(a.CloseThemeEditor)
			})
			uikit.Button(uikit.ButtonPrimary, locales.ActionSave(), nil).OnClick(func() {
				a.SaveThemeEditorDraft()
			})
		})
	})
}

func (a View) ChooseAndUploadWallpaper(c *ui.Context) {
	if a.PickImageFile() == nil {
		return
	}
	ed := a.EnsureThemeEditor()
	ed.UploadGen++
	gen := ed.UploadGen
	targetDark := ed.PreviewSide != "light"
	a.PickImageFile()(func(name, contentType string, data []byte, errMsg string) {
		if !ed.Open || ed.UploadGen != gen || (ed.PreviewSide != "light") != targetDark {
			return
		}
		if errMsg != "" {
			ed.StatusMsg = errMsg
			ed.statusErr = true
			uikit.BumpSignal(a.RevThemeDraft())
			return
		}
		if len(data) == 0 {
			if name != "" {
				ed.StatusMsg = locales.SettingsThemeInvalidImage()
				ed.statusErr = true
				uikit.BumpSignal(a.RevThemeDraft())
			}
			return
		}
		ed.Uploading = true
		ed.uploadName = name
		ed.StatusMsg = ""
		ed.statusErr = false
		uikit.BumpSignal(a.RevThemeDraft())
		if a.Store() == nil {
			ed.Uploading = false
			uikit.BumpSignal(a.RevThemeDraft())
			return
		}
		a.Store().UploadThemeAsset(contentType, data, func(meta themes.AssetMeta, err error) {
			if !ed.Open || ed.UploadGen != gen || (ed.PreviewSide != "light") != targetDark {
				return
			}
			ed.Uploading = false
			if err != nil {
				ed.StatusMsg = err.Error()
				ed.statusErr = true
				uikit.BumpSignal(a.RevThemeDraft())
				return
			}
			bg := ed.ensureBackgroundFor(targetDark)
			bg.Mode = "image"
			bg.AssetID = meta.AssetID
			bg.ImageURL = ""
			ed.BgURLErr = ""
			ed.BgURLSig.Set("")
			a.SetWallpaperErr("", "")
			if a.Wallpapers() == nil {
				a.SetWallpaperCache(wallpaperui.NewCache())
			}
			a.Wallpapers().GetEntryFromBytes(a.Store().ThemeAssetURL(meta.AssetID), data, uitheme.ThemeBackgroundBlurFor(&ed.Draft, targetDark) <= 0, func() {
				c.Post(func() { uikit.BumpSignal(a.RevWallpaper()) })
			})
			uikit.BumpSignal(a.RevThemeDraft())
			uikit.BumpSignal(a.RevWallpaper())
		})
	})
}

func (a View) SaveThemeEditorDraft() {
	ed := a.EnsureThemeEditor()
	if curBG := ed.Draft.BackgroundFor(ed.PreviewSide != "light"); curBG != nil && curBG.Mode == "image" {
		if u := strings.TrimSpace(ed.BgURLSig.Peek()); u != "" && !wallpaperui.IsValidWallpaperURL(u) {
			ed.BgURLErr = locales.SettingsThemeInvalidURL()
			ed.StatusMsg = locales.SettingsThemeInvalidURL()
			ed.statusErr = true
			uikit.BumpSignal(a.RevThemeDraft())
			return
		}
	}
	draft := ed.Draft.Clone()
	draft.Version = themes.SchemaVersion
	draft.Name = strings.TrimSpace(draft.Name)
	if draft.Name == "" {
		draft.Name = locales.SettingsThemeNew()
	}
	if !ed.editingExisting {
		draft.ID = a.nextCustomThemeID(draft.Name)
	}
	if err := themes.NormalizeAndValidate(&draft); err != nil {
		ed.StatusMsg = err.Error()
		ed.statusErr = true
		uikit.BumpSignal(a.RevThemeDraft())
		return
	}
	if a.Store() == nil {
		a.CloseThemeEditor()
		return
	}
	a.Store().SaveCustomTheme(draft, true, func(_ themes.Theme, err error) {
		if err != nil {
			ed.StatusMsg = err.Error()
			ed.statusErr = true
			uikit.BumpSignal(a.RevThemeDraft())
			return
		}
		a.CloseThemeEditor()
	})
}

func (a View) importThemeFromClipboard(c *ui.Context) {
	ed := a.EnsureThemeEditor()
	if a.Actions() == nil {
		return
	}
	raw := strings.TrimSpace(a.Actions().ClipboardText())
	if raw == "" {
		ed.StatusMsg = locales.SettingsThemeClipboardEmpty()
		ed.statusErr = true
		uikit.BumpSignal(a.RevThemeDraft())
		return
	}
	var parsed themes.Theme
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		ed.StatusMsg = locales.SettingsThemeInvalidJSON()
		ed.statusErr = true
		uikit.BumpSignal(a.RevThemeDraft())
		return
	}
	if parsed.Name == "" {
		parsed.Name = locales.SettingsThemeImportedName()
	}
	if parsed.ID == "" || themes.IsBuiltin(parsed.ID) {
		parsed.ID = a.nextCustomThemeID(parsed.Name)
	}
	if err := themes.NormalizeAndValidate(&parsed); err != nil {
		ed.StatusMsg = err.Error()
		ed.statusErr = true
		uikit.BumpSignal(a.RevThemeDraft())
		return
	}
	if a.Store() != nil {
		a.Store().SaveCustomTheme(parsed, true, func(_ themes.Theme, err error) {
			if err != nil {
				ed.StatusMsg = err.Error()
				ed.statusErr = true
			} else {
				ed.StatusMsg = locales.SettingsThemeImported()
				ed.statusErr = false
			}
			uikit.BumpSignal(a.RevThemeDraft())
		})
	}
}
