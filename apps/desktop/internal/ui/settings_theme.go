package ui

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/apps/desktop/locales"
	"amdl/internal/themes"
)

type themeEditorState struct {
	open            bool
	creating        bool // opened from New instead of Customize
	editingExisting bool
	draft           themes.Theme
	initialDraft    themes.Theme
	previewSide     string // "dark" or "light"
	showAdvanced    bool
	uploading       bool
	uploadGen       uint64
	uploadName      string
	bgURLErr        string
	statusMsg       string
	statusErr       bool

	ready           bool
	nameSig         *ui.Signal[string]
	sideSig         *ui.Signal[int]
	bgModeSig       *ui.Signal[int]
	bgURLSig        *ui.Signal[string]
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

func (a *App) ensureThemeEditor() *themeEditorState {
	if a.themeEd == nil {
		a.themeEd = &themeEditorState{}
	}
	ed := a.themeEd
	if !ed.ready {
		ed.ready = true
		ed.nameSig = ui.NewSignal("")
		ed.sideSig = ui.NewSignal(0)
		ed.bgModeSig = ui.NewSignal(0)
		ed.bgURLSig = ui.NewSignal("")
		ed.blurSig = ui.NewSignal(14.0)
		ed.dimSig = ui.NewSignal(58.0)
		ed.cardOpSig = ui.NewSignal(78.0)
		ed.glowSig = ui.NewSignal(0)
		ed.unifiedTilesSig = ui.NewSignal(false)
		ed.osAccentSig = ui.NewSignal(false)

		ed.colGround = ui.NewSignal(DarkTokens.Ground)
		ed.colSurface = ui.NewSignal(DarkTokens.Raise)
		ed.colFg = ui.NewSignal(DarkTokens.Fg)
		ed.colMuted = ui.NewSignal(DarkTokens.Muted)
		ed.colAccent = ui.NewSignal(DarkTokens.Accent)
		ed.colPill = ui.NewSignal(DarkTokens.Pill)
		ed.colInk = ui.NewSignal(DarkTokens.Ink)
		ed.colSurfaceAlt = ui.NewSignal(DarkTokens.Raise2)
		ed.colSidebar = ui.NewSignal(DarkTokens.Ground.Mix(DarkTokens.Raise, 0.55))
		ed.colLine = ui.NewSignal(DarkTokens.Line)
		ed.colFaint = ui.NewSignal(DarkTokens.Faint)
		ed.colOK = ui.NewSignal(DarkTokens.OK)
		ed.colWarn = ui.NewSignal(DarkTokens.Warn)
		ed.colBad = ui.NewSignal(DarkTokens.Bad)
		ed.colSkip = ui.NewSignal(DarkTokens.Skip)
	}
	return ed
}

func (a *App) allThemes() []themes.Theme {
	out := BuiltinThemes()
	if a.Store != nil {
		for _, ct := range a.Store.Themes.Custom {
			out = append(out, ct.Clone())
		}
	}
	return out
}

func (ed *themeEditorState) activeColors() *themes.Colors {
	if ed.previewSide == "light" {
		if ed.draft.Light == nil {
			def := BuiltinThemeByID("default")
			cp := *def.Light
			ed.draft.Light = &cp
		}
		return ed.draft.Light
	}
	if ed.draft.Dark == nil {
		def := BuiltinThemeByID("default")
		cp := *def.Dark
		ed.draft.Dark = &cp
	}
	return ed.draft.Dark
}

func (ed *themeEditorState) ensureBackgroundFor(dark bool) *themes.Background {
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
	if ed.draft.DarkBackground == nil {
		if src := ed.draft.BackgroundFor(true); src != nil {
			ed.draft.DarkBackground = themes.CloneBackground(src)
		} else {
			ed.draft.DarkBackground = initNone(true)
		}
	}
	if ed.draft.LightBackground == nil {
		if src := ed.draft.BackgroundFor(false); src != nil {
			ed.draft.LightBackground = themes.CloneBackground(src)
		} else {
			ed.draft.LightBackground = initNone(false)
		}
	}
	// Keep legacy Background mirrored to DarkBackground for older readers
	// (LightBackground is guaranteed non-nil so Light never falls back to it).
	ed.draft.Background = ed.draft.DarkBackground
	if dark {
		return ed.draft.DarkBackground
	}
	return ed.draft.LightBackground
}

func (ed *themeEditorState) ensureBackground() *themes.Background {
	return ed.ensureBackgroundFor(ed.previewSide != "light")
}

func (ed *themeEditorState) syncSignalsFromDraft(osAccent style.Color) {
	dark := ed.previewSide != "light"
	tok := CompileTokens(&ed.draft, dark, osAccent)
	col := ed.activeColors()

	ed.nameSig.Set(ed.draft.Name)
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

	bg := ed.draft.BackgroundFor(dark)
	bgMode := "none"
	bgURL := ""
	if bg != nil {
		bgMode = bg.Mode
		bgURL = bg.ImageURL
	}
	switch bgMode {
	case "image":
		ed.bgModeSig.Set(1)
	case "album":
		ed.bgModeSig.Set(2)
	default:
		ed.bgModeSig.Set(0)
	}
	ed.bgURLSig.Set(bgURL)
	ed.blurSig.Set(float64(ThemeBackgroundBlurFor(&ed.draft, dark)))
	ed.dimSig.Set(math.Round(float64(ThemeBackgroundDim(&ed.draft, dark) * 100)))
	ed.cardOpSig.Set(math.Round(float64(ThemeBackgroundCardOpacityFor(&ed.draft, dark) * 100)))

	switch ed.draft.Backdrop {
	case "subtle":
		ed.glowSig.Set(1)
	case "off":
		ed.glowSig.Set(2)
	default:
		ed.glowSig.Set(0)
	}
}

func (a *App) openThemeEditor(base *themes.Theme, asNew bool, c *ui.Context) {
	ed := a.ensureThemeEditor()
	def := BuiltinThemeByID("default")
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
	ed.draft = src
	ed.open = true
	ed.creating = asNew
	ed.showAdvanced = false
	ed.uploading = false
	ed.uploadGen++
	ed.statusMsg = ""
	ed.statusErr = false
	ed.uploadName = ""
	ed.bgURLErr = ""
	a.setWallpaperErr("", "")
	if a.isDark(c) {
		ed.previewSide = "dark"
	} else {
		ed.previewSide = "light"
	}
	var osAccent style.Color
	if c != nil {
		osAccent = ui.Untrack(func() style.Color { return c.Preferences().Accent })
	}
	ed.syncSignalsFromDraft(osAccent)
	ed.initialDraft = ed.draft.Clone()
	bumpSignal(a.sig.revThemeDraft)
}

func (ed *themeEditorState) isDirty() bool {
	return ed != nil && ed.open && !reflect.DeepEqual(ed.draft, ed.initialDraft)
}

func (a *App) confirmDiscardThemeDraft(onDiscard func()) {
	if !a.themeEd.isDirty() {
		onDiscard()
		return
	}
	a.openConfirm(&pendingChange{
		open:   true,
		danger: true,
		verb:   locales.ActionDiscard(),
		title:  locales.SettingsThemeDiscardTitle(),
		body:   locales.SettingsThemeDiscardBody(),
		apply:  onDiscard,
	})
}

func (a *App) closeThemeEditor() {
	if a.themeEd == nil {
		return
	}
	a.themeEd.open = false
	a.themeEd.uploading = false
	a.themeEd.uploadGen++
	a.themeEd.initialDraft = themes.Theme{}
	a.themeEd.previewSide = ""
	a.themeEd.statusMsg = ""
	a.themeEd.statusErr = false
	a.themeEd.bgURLErr = ""
	a.setWallpaperErr("", "")
	bumpSignal(a.sig.revThemeDraft)
}

func (a *App) nextCustomThemeID(seed string) string {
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
	if a.Store != nil {
		for _, ct := range a.Store.Themes.Custom {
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
func (a *App) themeListKey() string {
	_ = a.sig.revThemes.Get()
	if a.Store == nil || len(a.Store.Themes.Custom) == 0 {
		return ""
	}
	var b strings.Builder
	for _, ct := range a.Store.Themes.Custom {
		fmt.Fprintf(&b, "%s:%d;", ct.ID, ct.UpdatedAt.UnixNano())
	}
	return b.String()
}

func (a *App) themeSettingsBlock() {
	c := ui.Current()
	ed := a.ensureThemeEditor()

	// Header row: label + compact right-aligned status feedback (zero height jump).
	ui.Column().Style(style.Gap(10), style.Padding(12, 0)).Children(func() {
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Text(locales.SettingsThemePresetLabel()).Style(style.FontSize(13), style.FontWeight(600), style.Grow(1))
			ui.DynamicOn(func() struct {
				msg string
				err bool
			} {
				_ = a.sig.revThemes.Get()
				_ = a.sig.revThemeDraft.Get()
				if ed.statusMsg != "" {
					return struct {
						msg string
						err bool
					}{msg: ed.statusMsg, err: ed.statusErr}
				}
				if a.Store != nil && a.Store.Themes.Err != "" {
					return struct {
						msg string
						err bool
					}{msg: a.Store.Themes.Err, err: true}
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
				col := adaptiveInk.OK
				if st.err {
					col = adaptiveInk.Bad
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
				fit := max(1, int(a.settingsWidth()-2*padCard+gap)/(134+gap))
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
				_ = a.sig.revThemeDraft.Get()
				return ed.open
			}
			editorButton := func(label string, icon *ui.SVG, create bool) {
				ui.DynamicOn(open, func(editing bool) {
					text, glyph := label, icon
					cancel := editing && ed.creating == create
					if cancel {
						text, glyph = locales.ActionCancel(), icCross
					}
					uikit.ButtonRooms(buttonPlain, text, glyph, editing && !cancel, label, locales.ActionCancel()).OnClick(func() {
						if cancel {
							a.confirmDiscardThemeDraft(a.closeThemeEditor)
							return
						}
						base := BuiltinThemeByID("default")
						if !create {
							base = a.themeByID(a.activeThemeSelection().ThemeID)
						}
						a.openThemeEditor(base, create, c)
					})
				})
			}
			editorButton(locales.SettingsThemeCustomize(), icPalette, false)
			editorButton(locales.SettingsThemeNew(), icPlus, true)
			button(buttonGhost, locales.SettingsThemeCopyJSON(), icCopy).OnClick(func() {
				th := a.activeThemeDef()
				if th == nil {
					return
				}
				raw, err := json.MarshalIndent(th, "", "  ")
				if err != nil {
					return
				}
				if a.Act != nil {
					a.Act.CopyText(string(raw))
				}
				ed.statusMsg = locales.SettingsThemeCopied()
				ed.statusErr = false
				bumpSignal(a.sig.revThemeDraft)
			})
			button(buttonGhost, locales.SettingsThemeImportJSON(), icLink).Disabled(open).OnClick(func() {
				a.importThemeFromClipboard(c)
			})
		})
	})
}

func (a *App) showThemePairing() bool {
	_ = a.sig.revSettingsForm.Get()
	_ = a.sig.appRuntime.Get()
	mode := a.effectiveTheme()
	return mode == "" || mode == "system"
}

func (a *App) themeEditorSection() {
	c := ui.Current()
	ed := a.ensureThemeEditor()
	// In-place live Theme Studio editor.
	ui.Show(func() bool {
		_ = a.sig.revThemeDraft.Get()
		return ed.open
	}, func() {
		ui.Column().Style(a.revealMotion()).Children(func() {
			a.themeStudio(c)
		})
	})
}

func (a *App) themePresetCard(th *themes.Theme, c *ui.Context) {
	themeCopy := th.Clone()
	id := themeCopy.ID
	hasWall := func() bool { return ThemeHasWallpaperFor(&themeCopy, a.isDark(c)) }
	isCustom := !themes.IsBuiltin(id)

	isActive := ui.NewMemo(func() bool {
		_ = a.sig.revThemes.Get()
		return a.activeThemeSelection().ThemeID == id
	})
	previewMemo := ui.NewMemo(func() *ui.Theme {
		return PreviewTheme(&themeCopy, a.isDark(c), c.Preferences().Accent)
	})

	card := ui.ButtonBase().Key("theme-card-"+id).Label(themeCopy.Name).Tooltip(themeCopy.Name).Checked(isActive.Get).Style(
		style.MinWidth(0),
		style.Radius(radiusControl),
		style.BorderWidth(1.5),
		style.BorderColor(func() style.Color {
			if isActive.Get() {
				return adaptiveInk.Accent
			}
			return adaptiveInk.Line
		}),
		style.Background(adaptiveInk.Raise),
		style.Overflow(style.Clip),
		style.Direction(style.Vertical),
		style.Cursor(style.CursorPointer),
		style.Hover(style.BorderColor(adaptiveInk.Accent)),
	)
	card.OnClick(func() {
		applyPreset := func() {
			if a.themeEd != nil && a.themeEd.open {
				a.closeThemeEditor()
			}
			if a.Store != nil {
				sel := a.activeThemeSelection()
				sel.ThemeID = id
				a.Store.SetActiveTheme(sel)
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
			style.Background(adaptiveInk.Ground),
			style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				if hasWall() {
					return ui.GradientFill(ui.LinearGradient{
						From:  adaptiveInk.Accent.Alpha(0.42),
						To:    adaptiveInk.Skip.Alpha(0.36),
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
				style.Background(adaptiveInk.SidebarBg),
				style.BorderWidth(0, 1, 0, 0),
				style.BorderColor(adaptiveInk.Line),
			).Children(func() {
				for _, col := range []style.Color{adaptiveInk.TileHome, adaptiveInk.TileQueue, adaptiveInk.TileLibrary} {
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
					ui.Box().Style(style.Width(38), style.Height(5), style.Radius(2.5), style.Background(adaptiveInk.Fg))
					ui.Show(hasWall, func() {
						ui.Icon(icImage).Style(style.FontSize(10), style.TextColor(adaptiveInk.Accent))
					}, func() {
						ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(adaptiveInk.OK))
					})
				})
				ui.Column().Style(
					style.Width(style.Fill),
					style.Padding(5, 6),
					style.Gap(4),
					style.Radius(5),
					style.Background(adaptiveInk.Raise),
					style.BorderWidth(1),
					style.BorderColor(adaptiveInk.Line),
				).Children(func() {
					ui.Box().Style(style.Width(54), style.Height(4), style.Radius(2), style.Background(adaptiveInk.Muted))
					ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
						ui.Box().Style(style.Width(24), style.Height(7), style.Radius(3.5), style.Background(adaptiveInk.Accent))
						ui.Box().Style(style.Width(18), style.Height(7), style.Radius(3.5), style.Background(adaptiveInk.Pill))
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
			style.BorderColor(adaptiveInk.Line),
		).Children(func() {
			ui.Text(themeCopy.Name).TooltipTruncated().Style(
				style.FontSize(12), style.FontWeight(600),
				style.Grow(1), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"),
			)
			ui.Show(isActive.Get, func() {
				ui.Icon(icCheck).Style(style.FontSize(12), style.TextColor(adaptiveInk.Accent), style.NoShrink(true))
			}, func() {
				if isCustom {
					ui.Text(locales.SettingsThemeCustomBadge()).Style(style.FontSize(10), style.TextColor(adaptiveInk.Faint), style.NoShrink(true))
				}
			})
		})
	})
}

func (a *App) themePairingRow() {
	ui.DynamicOn(a.themeListKey, func(_ string) {
		list := a.allThemes()
		names := map[string]int{}
		for _, th := range list {
			names[th.Name]++
		}
		opts := []settingsChoice{{"", locales.SettingsThemePairingFollow()}}
		for _, th := range list {
			name := th.Name
			if names[name] > 1 {
				name += " · " + th.ID
			}
			opts = append(opts, settingsChoice{th.ID, name})
		}
		picker := func(key, title string, dark bool) {
			read := func() string {
				_ = a.sig.revThemes.Get()
				sel := a.activeThemeSelection()
				return uikit.Pick(dark, sel.DarkThemeID, sel.LightThemeID)
			}
			cur := ui.NewSignal(ui.Untrack(read))
			ui.Watch(read, func(v, _ string) { cur.Set(v) })
			ui.Row().Style(style.Gap(8), style.Dynamic(func() style.Attr {
				if uikit.SettingsRowStacked() {
					return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Padding(10, 0), style.MinHeight(settingsRowHeight))
				}
				return style.Of(style.Direction(style.Horizontal), style.Align(style.Center), style.Height(settingsRowHeight))
			})).Children(func() {
				ui.Text(title).Style(uikit.ChildLabel(), style.Dynamic(func() style.Attr {
					if uikit.SettingsRowStacked() {
						return style.Of()
					}
					return style.Of(style.Grow(1))
				}))
				uikit.SettingsSelect(key, title, settingsChoiceWidth, cur, opts).OnChange(func() {
					if a.Store == nil {
						return
					}
					next := a.activeThemeSelection()
					if dark {
						next.DarkThemeID = cur.Peek()
					} else {
						next.LightThemeID = cur.Peek()
					}
					a.Store.SetActiveTheme(next)
				})
			})
		}
		picker("pair-light", locales.SettingsThemePairingLight(), false)
		picker("pair-dark", locales.SettingsThemePairingDark(), true)
	})
}

func (a *App) themeStudio(c *ui.Context) {
	ed := a.ensureThemeEditor()

	notifyDraft := func() {
		bumpSignal(a.sig.revThemeDraft)
	}

	uikit.SettingsCard().Style(style.Gap(14)).Children(func() {
		// Studio Header: Name input + Dark/Light editing switch + live WCAG contrast + Save/Cancel.
		ui.Row().Style(style.Gap(10), style.Wrap(true), style.Align(style.Center)).Children(func() {
			nameIn := uikit.Field("theme-studio-name", ed.nameSig, locales.SettingsThemeNamePlaceholder(), false)
			nameIn.Style(style.MinWidth(160), style.Grow(1))
			nameIn.OnChange(func() {
				ed.draft.Name = ed.nameSig.Peek()
			})

			sideTrack := uikit.SettingsSegments("theme-studio-side", ed.sideSig, []string{
				locales.SettingsThemeEditDark(),
				locales.SettingsThemeEditLight(),
			})
			sideTrack.OnChange(func() {
				// Invalidate any in-flight upload or stale URL validation state
				// from the previous side so callbacks or errors never bleed
				// across Dark <-> Light modes (#768 + Astra B1).
				ed.uploadGen++
				ed.uploading = false
				ed.uploadName = ""
				ed.bgURLErr = ""
				ed.statusMsg = ""
				ed.statusErr = false
				a.setWallpaperErr("", "")
				if ed.sideSig.Peek() == 1 {
					ed.previewSide = "light"
				} else {
					ed.previewSide = "dark"
				}
				ed.syncSignalsFromDraft(ui.Untrack(func() style.Color { return c.Preferences().Accent }))
				notifyDraft()
			})

			// Compute real WCAG contrast incorporating active wallpaper luminance,
			// veil dim, and card opacity so low-dim extreme wallpapers warn honestly.
			contrast := ui.NewMemo(func() float64 {
				_ = a.sig.revThemeDraft.Get()
				_ = a.sig.revWallpaper.Get()
				return a.wallpaperCanvasContrast(&ed.draft, ed.previewSide != "light", c.Preferences().Accent)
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
					return adaptiveInk.OK
				}
				return adaptiveInk.Warn
			}))
		})

		// Basic and advanced colors use the same grid. A change of window
		// width only changes its tracks; open wells keep their identity.
		colorGrid := func(rows func()) {
			ui.Box().Style(style.Columns(func() style.TrackList {
				cols := min(3, max(1, int(a.settingsWidth()-2*padCard+24)/244))
				return style.Repeat(cols, style.Fr(1))
			}), style.GapX(24), style.GapY(8)).Children(rows)
		}
		colorRow := func(key, title string, sig *ui.Signal[style.Color], apply func(hex string)) {
			ui.Row().Key(key).Style(style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(title).TooltipTruncated().Style(style.FontSize(12.5), style.FontWeight(500), style.Grow(1),
					style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"))
				ui.Text(func() string { return FormatHex(sig.Get()) }).Style(uikit.MonoStyle(11), style.TextColor(adaptiveInk.Muted))
				themeColorWell(sig, title, func() {
					apply(FormatHex(sig.Peek()))
					notifyDraft()
				})
			})
		}
		ui.Column().Style(style.Gap(10)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				uikit.SettingsHeading(locales.SettingsThemeCoreColors()).Style(style.Grow(1))
				title := locales.SettingsThemeFollowOSAccent()
				ui.Text(title).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
				uikit.Toggle("theme-system-accent", ed.osAccentSig, title).OnChange(func() {
					if ed.osAccentSig.Peek() {
						ed.activeColors().Accent = "system"
						if acc := ui.Untrack(func() style.Color { return c.Preferences().Accent }); acc.IsSet() {
							ed.colAccent.Set(acc.Alpha(1))
						}
					} else {
						ed.activeColors().Accent = FormatHex(ed.colAccent.Peek())
					}
					notifyDraft()
				})
			})
			colorGrid(func() {
				colorRow("c-ground", locales.SettingsThemeColorCanvas(), ed.colGround, func(h string) { ed.activeColors().Ground = h })
				colorRow("c-surface", locales.SettingsThemeColorCards(), ed.colSurface, func(h string) { ed.activeColors().Surface = h })
				colorRow("c-fg", locales.SettingsThemeColorText(), ed.colFg, func(h string) { ed.activeColors().Fg = h })
				colorRow("c-muted", locales.SettingsThemeColorMuted(), ed.colMuted, func(h string) { ed.activeColors().Muted = h })
				colorRow("c-accent", locales.SettingsThemeColorAccent(), ed.colAccent, func(h string) {
					ed.osAccentSig.Set(false)
					ed.activeColors().Accent = h
				})
				colorRow("c-pill", locales.SettingsThemeColorPill(), ed.colPill, func(h string) { ed.activeColors().Pill = h })
			})
		})

		// Background image & album glow controls.
		ui.Box().Style(style.Height(1), style.Background(adaptiveInk.Line))
		ui.Column().Style(style.Gap(10)).Children(func() {
			ui.Row().Style(style.Gap(12), style.Wrap(true), style.Align(style.Center)).Children(func() {
				ui.Text(locales.SettingsThemeBackground()).Style(style.FontSize(13), style.FontWeight(600), style.Grow(1))
				bgTrack := uikit.SettingsSegments("theme-bg-mode", ed.bgModeSig, []string{
					locales.SettingsThemeBgNone(),
					locales.SettingsThemeBgImage(),
					locales.SettingsThemeBgAlbum(),
				})
				bgTrack.OnChange(func() {
					ed.uploadGen++
					ed.uploading = false
					ed.bgURLErr = ""
					ed.uploadName = ""
					a.setWallpaperErr("", "")
					bg := ed.ensureBackground()
					switch ed.bgModeSig.Peek() {
					case 1:
						bg.Mode = "image"
						// Re-validate preserved draft input when returning to Image
						// mode so an invalid URL never lingers without its inline
						// validation error while keeping typed text editable.
						if u := strings.TrimSpace(ed.bgURLSig.Peek()); u != "" && !wallpaperui.IsValidWallpaperURL(u) {
							ed.bgURLErr = locales.SettingsThemeInvalidURL()
							bg.ImageURL = ""
						}
					case 2:
						bg.Mode = "album"
					default:
						bg.Mode = "none"
					}
					notifyDraft()
					bumpSignal(a.sig.revWallpaper)
				})
			})

			a.settingsChildren(func() bool { return ed.bgModeSig.Get() != 0 }, func() {
				// Custom image upload + URL input.
				ui.Show(func() bool { return ed.bgModeSig.Get() == 1 }, func() {
					ui.Box().Style(a.settingsInputColumns(), style.Align(style.Center), style.Gap(8), style.Padding(8, 0), a.settingsReveal()).Children(func() {
						ui.Row().Style(style.Gap(8), style.Height(32), style.Align(style.Center)).Children(func() {
							ui.Text(locales.SettingsThemeImageSource()).Style(uikit.ChildLabel(), style.NoShrink(true))
							ui.Show(func() bool {
								_ = a.sig.revThemeDraft.Get()
								bg := ed.draft.BackgroundFor(ed.previewSide != "light")
								return strings.TrimSpace(ed.bgURLSig.Get()) != "" || (bg != nil && (bg.AssetID != "" || bg.ImageURL != ""))
							}, func() {
								button(buttonGhost, locales.SettingsThemeClearImage(), icCross).OnClick(func() {
									ed.uploadGen++
									ed.uploading = false
									bg := ed.ensureBackground()
									if prev := bg.ImageURL; prev != "" && a.wallpapers != nil {
										a.wallpapers.ClearError(prev)
									}
									bg.AssetID = ""
									bg.ImageURL = ""
									ed.uploadName = ""
									ed.bgURLErr = ""
									ed.bgURLSig.Set("")
									a.setWallpaperErr("", "")
									notifyDraft()
									bumpSignal(a.sig.revWallpaper)
								})
							})
							ui.Text(func() string {
								_ = a.sig.revThemeDraft.Get()
								if ed.uploadName != "" {
									return ed.uploadName
								}
								if bg := ed.draft.BackgroundFor(ed.previewSide != "light"); bg != nil && bg.AssetID != "" {
									if len(bg.AssetID) > 12 {
										return bg.AssetID[:12] + "…"
									}
									return bg.AssetID
								}
								return ""
							}).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Faint), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
						})
						ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
							urlIn := uikit.Field("theme-bg-url", ed.bgURLSig, locales.SettingsThemeImageURLPlaceholder(), true)
							urlIn.Style(style.MinWidth(120))
							urlIn.OnChange(func() {
								ed.uploadGen++
								ed.uploading = false
								bg := ed.ensureBackground()
								u := strings.TrimSpace(ed.bgURLSig.Peek())
								if a.wallpapers != nil {
									if bg.ImageURL != "" {
										a.wallpapers.ClearError(bg.ImageURL)
									}
									if u != "" {
										a.wallpapers.ClearError(u)
										if strings.HasPrefix(u, "/api/v1/themes/assets/") && a.Store != nil && a.Store.Client() != nil {
											a.wallpapers.ClearError(strings.TrimRight(a.Store.Client().Base(), "/") + u)
										}
									}
								}
								if u != "" && !wallpaperui.IsValidWallpaperURL(u) {
									ed.bgURLErr = locales.SettingsThemeInvalidURL()
									bg.ImageURL = ""
									bg.AssetID = ""
									ed.uploadName = ""
									a.setWallpaperErr("", "")
								} else {
									ed.bgURLErr = ""
									bg.ImageURL = u
									if u != "" {
										bg.AssetID = ""
										ed.uploadName = ""
									}
									a.setWallpaperErr("", "")
								}
								notifyDraft()
								bumpSignal(a.sig.revWallpaper)
							})
							ui.DynamicOn(func() bool {
								_ = a.sig.revThemeDraft.Get()
								return ed.uploading
							}, func(up bool) {
								txt := locales.SettingsThemeChooseImage()
								if up {
									txt = locales.SettingsThemeUploading()
								}
								uikit.ButtonRooms(buttonPlain, txt, icImage, up || a.PickImageFile == nil,
									locales.SettingsThemeChooseImage(), locales.SettingsThemeUploading(),
								).OnClick(func() {
									a.chooseAndUploadWallpaper(c)
								})
							})
						})
						urlErrFn := func() string {
							_ = a.sig.revThemeDraft.Get()
							if ed.bgURLErr != "" {
								return ed.bgURLErr
							}
							return a.wallpaperErrFor(ed.bgURLSig.Get())
						}
						ui.Show(func() bool { return urlErrFn() != "" }, func() {
							ui.Text(urlErrFn).Style(style.FontSize(12), style.TextColor(adaptiveInk.Bad))
						})
					})
				})

				// Wallpaper sliders (Blur, Overlay Dim / Soft Veil, Card Opacity).
				sliderRow := func(key string, titleFn func() string, sig *ui.Signal[float64], lo, hi float64, unit string, apply func(float64)) {
					readout := func() {
						ui.Text(func() string {
							return fmt.Sprintf("%.0f%s", math.Round(sig.Get()), unit)
						}).Style(uikit.MonoStyle(11.5), style.TextColor(adaptiveInk.Muted), style.Width(42), style.TextAlign(style.End), style.NoShrink(true))
					}
					ui.DynamicOn(a.isPhone, func(phone bool) {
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
						ui.Row().Key(key).Style(style.Height(settingsRowHeight), style.Gap(12), style.Align(style.Center)).Children(func() {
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
					ed.ensureBackground().Blur = &f
				})
				sliderRow("bg-dim", func() string {
					if ed.sideSig.Get() == 1 {
						return locales.SettingsThemeVeil()
					}
					return locales.SettingsThemeDim()
				}, ed.dimSig, 15, 90, "%", func(v float64) {
					f := float32(math.Round(v)) / 100
					ed.ensureBackground().Dim = &f
				})
				sliderRow("bg-card-op", locales.SettingsThemeCardOpacity, ed.cardOpSig, 55, 100, "%", func(v float64) {
					f := float32(math.Round(v)) / 100
					ed.ensureBackground().CardOpacity = &f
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
						ed.draft.Backdrop = "subtle"
					case 2:
						ed.draft.Backdrop = "off"
					default:
						ed.draft.Backdrop = "adaptive"
					}
					notifyDraft()
				})
			})
		})

		// Advanced colors collapsible toggle.
		ui.Box().Style(style.Height(1), style.Background(adaptiveInk.Line))
		advanced := func() bool {
			_ = a.sig.revThemeDraft.Get()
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
				ic := icChevron
				if open {
					ic = icChevronUp
				}
				ui.Icon(ic).Style(style.FontSize(13), style.TextColor(adaptiveInk.Muted))
			})
			ui.Text(locales.SettingsThemeAdvancedColors()).Style(style.FontSize(13), style.FontWeight(600))
		})

		ui.Show(advanced, func() {
			ui.Column().Style(style.Gap(10), a.revealMotion()).Children(func() {
				colorGrid(func() {
					colorRow("c-ink", locales.SettingsThemeColorInk(), ed.colInk, func(h string) { ed.activeColors().Ink = h })
					colorRow("c-surf-alt", locales.SettingsThemeColorSurfaceAlt(), ed.colSurfaceAlt, func(h string) { ed.activeColors().SurfaceAlt = h })
					colorRow("c-sidebar", locales.SettingsThemeColorSidebar(), ed.colSidebar, func(h string) { ed.activeColors().Sidebar = h })
					colorRow("c-line", locales.SettingsThemeColorLine(), ed.colLine, func(h string) { ed.activeColors().Line = h })
					colorRow("c-faint", locales.SettingsThemeColorFaint(), ed.colFaint, func(h string) { ed.activeColors().Faint = h })
					colorRow("c-ok", locales.SettingsThemeColorOK(), ed.colOK, func(h string) { ed.activeColors().OK = h })
					colorRow("c-warn", locales.SettingsThemeColorWarn(), ed.colWarn, func(h string) { ed.activeColors().Warn = h })
					colorRow("c-bad", locales.SettingsThemeColorBad(), ed.colBad, func(h string) { ed.activeColors().Bad = h })
					colorRow("c-skip", locales.SettingsThemeColorSkip(), ed.colSkip, func(h string) { ed.activeColors().Skip = h })
				})
				uikit.SettingsSwitch("theme-unified-tiles", ed.unifiedTilesSig, locales.SettingsThemeUnifiedTiles(), "").OnChange(func() {
					ed.activeColors().UnifiedTiles = ed.unifiedTilesSig.Peek()
					notifyDraft()
				})
			})
		})

		// Studio Footer: Delete (when editing existing custom theme) + Cancel + Save.
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			if ed.editingExisting {
				button(buttonGhost, locales.ActionDelete(), icTrash).Style(style.TextColor(adaptiveInk.Bad)).OnClick(func() {
					id := ed.draft.ID
					name := strings.TrimSpace(ed.initialDraft.Name)
					if name == "" {
						name = strings.TrimSpace(ed.draft.Name)
					}
					if name == "" {
						name = id
					}
					a.openConfirm(&pendingChange{
						open:   true,
						danger: true,
						verb:   locales.ActionDelete(),
						title:  locales.SettingsThemeDeleteTitle(name),
						body:   locales.SettingsThemeDeleteBody(),
						apply: func() {
							a.closeThemeEditor()
							if a.Store != nil {
								a.Store.DeleteCustomTheme(id, func(err error) {
									if err != nil {
										ed.statusMsg = err.Error()
										ed.statusErr = true
										bumpSignal(a.sig.revThemeDraft)
									}
								})
							}
						},
					})
				})
			}
			ui.Spacer()
			button(buttonPlain, locales.ActionCancel(), nil).OnClick(func() {
				a.confirmDiscardThemeDraft(a.closeThemeEditor)
			})
			button(buttonPrimary, locales.ActionSave(), nil).OnClick(func() {
				a.saveThemeEditorDraft()
			})
		})
	})
}

func (a *App) chooseAndUploadWallpaper(c *ui.Context) {
	if a.PickImageFile == nil {
		return
	}
	ed := a.ensureThemeEditor()
	ed.uploadGen++
	gen := ed.uploadGen
	targetDark := ed.previewSide != "light"
	a.PickImageFile(func(name, contentType string, data []byte, errMsg string) {
		if !ed.open || ed.uploadGen != gen || (ed.previewSide != "light") != targetDark {
			return
		}
		if errMsg != "" {
			ed.statusMsg = errMsg
			ed.statusErr = true
			bumpSignal(a.sig.revThemeDraft)
			return
		}
		if len(data) == 0 {
			if name != "" {
				ed.statusMsg = locales.SettingsThemeInvalidImage()
				ed.statusErr = true
				bumpSignal(a.sig.revThemeDraft)
			}
			return
		}
		ed.uploading = true
		ed.uploadName = name
		ed.statusMsg = ""
		ed.statusErr = false
		bumpSignal(a.sig.revThemeDraft)
		if a.Store == nil {
			ed.uploading = false
			bumpSignal(a.sig.revThemeDraft)
			return
		}
		a.Store.UploadThemeAsset(contentType, data, func(meta themes.AssetMeta, err error) {
			if !ed.open || ed.uploadGen != gen || (ed.previewSide != "light") != targetDark {
				return
			}
			ed.uploading = false
			if err != nil {
				ed.statusMsg = err.Error()
				ed.statusErr = true
				bumpSignal(a.sig.revThemeDraft)
				return
			}
			bg := ed.ensureBackgroundFor(targetDark)
			bg.Mode = "image"
			bg.AssetID = meta.AssetID
			bg.ImageURL = ""
			ed.bgURLErr = ""
			ed.bgURLSig.Set("")
			a.setWallpaperErr("", "")
			if a.wallpapers == nil {
				a.wallpapers = wallpaperui.NewCache()
			}
			a.wallpapers.GetEntryFromBytes(a.Store.ThemeAssetURL(meta.AssetID), data, ThemeBackgroundBlurFor(&ed.draft, targetDark) <= 0, func() {
				c.Post(func() { bumpSignal(a.sig.revWallpaper) })
			})
			bumpSignal(a.sig.revThemeDraft)
			bumpSignal(a.sig.revWallpaper)
		})
	})
}

func (a *App) saveThemeEditorDraft() {
	ed := a.ensureThemeEditor()
	if curBG := ed.draft.BackgroundFor(ed.previewSide != "light"); curBG != nil && curBG.Mode == "image" {
		if u := strings.TrimSpace(ed.bgURLSig.Peek()); u != "" && !wallpaperui.IsValidWallpaperURL(u) {
			ed.bgURLErr = locales.SettingsThemeInvalidURL()
			ed.statusMsg = locales.SettingsThemeInvalidURL()
			ed.statusErr = true
			bumpSignal(a.sig.revThemeDraft)
			return
		}
	}
	draft := ed.draft.Clone()
	draft.Version = themes.SchemaVersion
	draft.Name = strings.TrimSpace(draft.Name)
	if draft.Name == "" {
		draft.Name = locales.SettingsThemeNew()
	}
	if !ed.editingExisting {
		draft.ID = a.nextCustomThemeID(draft.Name)
	}
	if err := themes.NormalizeAndValidate(&draft); err != nil {
		ed.statusMsg = err.Error()
		ed.statusErr = true
		bumpSignal(a.sig.revThemeDraft)
		return
	}
	if a.Store == nil {
		a.closeThemeEditor()
		return
	}
	a.Store.SaveCustomTheme(draft, true, func(_ themes.Theme, err error) {
		if err != nil {
			ed.statusMsg = err.Error()
			ed.statusErr = true
			bumpSignal(a.sig.revThemeDraft)
			return
		}
		a.closeThemeEditor()
	})
}

func (a *App) importThemeFromClipboard(c *ui.Context) {
	ed := a.ensureThemeEditor()
	if a.Act == nil {
		return
	}
	raw := strings.TrimSpace(a.Act.ClipboardText())
	if raw == "" {
		ed.statusMsg = locales.SettingsThemeClipboardEmpty()
		ed.statusErr = true
		bumpSignal(a.sig.revThemeDraft)
		return
	}
	var parsed themes.Theme
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		ed.statusMsg = locales.SettingsThemeInvalidJSON()
		ed.statusErr = true
		bumpSignal(a.sig.revThemeDraft)
		return
	}
	if parsed.Name == "" {
		parsed.Name = locales.SettingsThemeImportedName()
	}
	if parsed.ID == "" || themes.IsBuiltin(parsed.ID) {
		parsed.ID = a.nextCustomThemeID(parsed.Name)
	}
	if err := themes.NormalizeAndValidate(&parsed); err != nil {
		ed.statusMsg = err.Error()
		ed.statusErr = true
		bumpSignal(a.sig.revThemeDraft)
		return
	}
	if a.Store != nil {
		a.Store.SaveCustomTheme(parsed, true, func(_ themes.Theme, err error) {
			if err != nil {
				ed.statusMsg = err.Error()
				ed.statusErr = true
			} else {
				ed.statusMsg = locales.SettingsThemeImported()
				ed.statusErr = false
			}
			bumpSignal(a.sig.revThemeDraft)
		})
	}
}
