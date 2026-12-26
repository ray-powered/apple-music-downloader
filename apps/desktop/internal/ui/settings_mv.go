package ui

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/orderlist"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/drm"
)

// Fixed-step row geometry for the unified DRM credential pool, reusing
// orderfield.go's shared dual-section sortable drag engine.
const (
	drmOrderRow  = 50
	drmOrderGap  = 4
	drmOrderHead = 30
)

var drmOrderMetrics = orderMetrics{Row: drmOrderRow, Gap: drmOrderGap, Head: drmOrderHead}

type drmCredDrag string

func (a *App) savedDRMLists() (on, off []string) {
	return a.Store.DRM.EnabledIDs(), a.Store.DRM.DisabledIDs()
}

func (a *App) canonicalUnusedDRMIDs(on []string) []string {
	var rest []string
	for _, c := range a.Store.DRM.Credentials {
		if !slices.Contains(on, c.ID) {
			rest = append(rest, c.ID)
		}
	}
	return rest
}

func (a *App) bumpDRMDrag() {
	if a.sig.revDRMDrag != nil {
		bumpSignal(a.sig.revDRMDrag)
	}
}

// musicVideoSettings renders the Settings -> Music videos section: video
// quality controls (built-in FairPlay unlocks 1080p HEVC/HDR/multi-audio; 4K
// requires an enabled SL3000/L1 key) followed by the unified PlayReady/Widevine
// credential pool.
func (a *App) musicVideoSettings() {
	a.ensureSignals()
	cf := &a.Store.Config
	ui.DynamicOn(func() struct{ loaded, hasErr bool } {
		_ = a.sig.revConfig.Get()
		return struct{ loaded, hasErr bool }{
			loaded: cf.Values != nil,
			hasErr: cf.Err != "",
		}
	}, func(st struct{ loaded, hasErr bool }) {
		if !st.loaded {
			if st.hasErr {
				ui.Text(func() string {
					_ = a.sig.revConfig.Get()
					return locales.SettingsCouldNotRead(cf.Err)
				}).Style(s.FontSize(12.5), s.TextColor(adaptiveInk.Bad))
				return
			}
			uikit.SkeletonCard().Style(s.Radius(radiusTile), s.Gap(12)).Children(func() {
				pulse := a.settingsSkeletonPulse("music_video")
				for i := range 4 {
					ui.Box().Key(i).Style(
						s.Height(14), s.Width(s.Percent(float32(42+9*(i%3)))),
						s.Radius(radiusInner), s.Background(adaptiveInk.Track),
						pulse,
					)
				}
			})
			return
		}
		a.sectionAccountNotice("mv-local-account-notice", a.mvMissing)
		a.mvQualityGroup()
		a.set.opening.afterGroup("music_video", func() {
			a.mvSubtitlesGroup()
			a.drmKeyPoolGroup()
			a.mvFilePathGroup()
		})
	})
}

func (a *App) mvQualityGroup() {
	all := fieldsOf("music_video")
	byKey := fieldsByKey(all)
	qField := byKey["download.music_video_quality"]
	cField := byKey["download.music_video_codec"]
	rField := byKey["download.music_video_dynamic_range"]
	aField := byKey["download.music_video_audio"]
	qualityFields := []*configField{qField, cField, rField, aField}

	ui.Column().Key("group-VideoQuality").Style(s.Gap(8)).Children(func() {
		a.groupHeading(fieldGroupLabel("VideoQuality"), qualityFields)
		uikit.SettingsGroupCard("fields-VideoQuality").Children(func() {
			uikit.SettingsRows(func() {
				a.mvFieldRow(qField, false, a.mvQualityHelp)
				a.mvFieldRow(cField, false, a.mvCodecHelp)
			})
			a.settingsChildren(func() bool {
				_ = a.sig.revConfig.Get()
				_ = a.sig.revDRM.Get()
				return a.mvEffectiveCodec() != "h264"
			}, func() {
				a.mvFieldRow(rField, true, a.mvRangeHelp)
			})
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(adaptiveInk.Line))
			a.mvFieldRow(aField, false, a.mvAudioHelp)
		})
	})
}

func (a *App) mvSubtitlesGroup() {
	byKey := fieldsByKey(fieldsOf("music_video"))
	embedField := byKey["download.music_video_embed_subtitles"]
	filesField := byKey["download.music_video_subtitle_files"]
	if embedField == nil || filesField == nil {
		return
	}
	subFields := []*configField{embedField, filesField}
	ui.Column().Key("group-MVSubtitles").Style(s.Gap(8)).Children(func() {
		a.groupHeading(fieldGroupLabel("MVSubtitles"), subFields)
		uikit.SettingsGroupCard("fields-MVSubtitles").Children(func() {
			uikit.SettingsRows(func() {
				a.fieldRow(embedField)
				a.fieldRow(filesField)
			})
		})
	})
}

func (a *App) mvFilePathGroup() {
	byKey := fieldsByKey(fieldsOf("music_video"))
	pField := byKey["download.music_video_path_format"]
	if pField == nil {
		return
	}
	ui.Column().Key("group-MVFileNames").Style(s.Gap(8)).Children(func() {
		a.groupHeading(fieldGroupLabel("File names"), []*configField{pField})
		uikit.SettingsGroupCard("fields-MVFileNames").Children(func() {
			a.fieldRow(pField)
		})
	})
}

func (a *App) mvEffectiveQuality() string {
	raw := strings.ToLower(strings.TrimSpace(uikit.ValueText(a.configVal("download.music_video_quality"))))
	if raw == "" || raw == "best" || raw == "4k" || raw == "2160p" {
		if _, can4K := a.effectiveDRMCaps(); can4K {
			return "2160p"
		}
		return "1080p"
	}
	return raw
}

func (a *App) mvEffectiveCodec() string {
	if a.mvEffectiveQuality() == "2160p" {
		return "hevc"
	}
	if strings.EqualFold(strings.TrimSpace(uikit.ValueText(a.configVal("download.music_video_codec"))), "h264") {
		return "h264"
	}
	return "hevc"
}

func (a *App) mvQualityHelp() (string, bool) {
	_ = a.sig.revConfig.Get()
	_ = a.sig.revDRM.Get()
	hasEnabled, can4K := a.effectiveDRMCaps()
	if !hasEnabled {
		return locales.FieldMVQualityHelpNoKey(), false
	}
	if !can4K {
		return locales.FieldMVQualityHelpNo4K(), false
	}
	return locales.FieldMVQualityHelp(), false
}

func (a *App) mvCodecHelp() (string, bool) {
	_ = a.sig.revConfig.Get()
	_ = a.sig.revDRM.Get()
	if a.mvEffectiveQuality() == "2160p" {
		return locales.FieldMVCodecHelp4K(), false
	}
	if a.mvEffectiveCodec() == "h264" {
		return locales.FieldMVCodecHelpH264(), false
	}
	return locales.FieldMVCodecHelpHEVC(), false
}

func (a *App) mvRangeHelp() (string, bool) {
	_ = a.sig.revConfig.Get()
	_ = a.sig.revDRM.Get()
	switch strings.ToLower(uikit.ValueText(a.configVal("download.music_video_dynamic_range"))) {
	case "dv":
		return locales.FieldMVRangeHelpDV(), false
	case "sdr":
		return locales.FieldMVRangeHelpSDR(), false
	default:
		return locales.FieldMVRangeHelpHDR(), false
	}
}

func (a *App) mvAudioHelp() (string, bool) {
	_ = a.sig.revConfig.Get()
	_ = a.sig.revDRM.Get()
	switch strings.ToLower(strings.TrimSpace(uikit.ValueText(a.configVal("download.music_video_audio")))) {
	case "atmos":
		return locales.FieldMVAudioHelpAtmos(), false
	case "ac3":
		return locales.FieldMVAudioHelpAC3(), false
	default:
		return locales.FieldMVAudioHelpAAC(), false
	}
}

// mvFieldRow renders one music-video setting row with fixed height (zero
// vertical jitter when keys are enabled/disabled) and dynamic help copy.
func (a *App) mvFieldRow(f *configField, child bool, helpFn func() (string, bool)) {
	if f == nil {
		return
	}
	c := ui.Current()
	a.set.edit.init()
	cf := &a.Store.Config
	lockedBy := func() string {
		_ = a.sig.revConfig.Get()
		return cf.LockedBy(f.key)
	}
	off := a.controlOff(f)

	ui.Column().Key(f.key).Style(
		s.Gap(6), s.Padding(8, 0), s.MinHeight(settingsHelpHeight), s.Justify(s.Center),
	).Children(func() {
		ui.Row().Style(s.Dynamic(func() s.Attr {
			if uikit.SettingsRowStacked() {
				return s.Of(s.Direction(s.Vertical), s.Align(s.Stretch), s.Gap(8))
			}
			return s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12))
		})).Children(func() {
			ui.Column().Style(s.MinWidth(0), s.Gap(2), uikit.SettingsLabelOpacity(off), uikit.SettingsRowLabelColStyle()).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					lbl := ui.Text(f.Label()).TooltipTruncated().Style(uikit.SettingsRowTitleStyle())
					if child {
						lbl.Style(uikit.ChildLabel())
					}
					ui.DynamicOn(lockedBy, func(src string) {
						if src != "" {
							lockChip(src)
						}
					})
					ui.Show(func() bool {
						_ = a.sig.revConfig.Get()
						since, ok := cf.SavingFor(f.key, c.Now())
						if !ok {
							return false
						}
						return a.waited(true, c.Now().Add(-since))
					}, func() {
						ui.Text(locales.FieldSaving()).Style(s.FontSize(11.5), s.TextColor(adaptiveInk.Faint), s.NoShrink(true))
					})
				})
				ui.Show(func() bool {
					txt, _ := helpFn()
					return txt != ""
				}, func() {
					ui.Text(func() string {
						txt, _ := helpFn()
						return txt
					}).TooltipTruncated().Style(
						s.FontSize(12), uikit.SettingsHelpTextStyle(),
						s.TextColor(func() s.Color {
							_, warn := helpFn()
							if warn {
								return adaptiveInk.Warn
							}
							return adaptiveInk.Muted
						}),
					)
				})
			})
			a.fieldControl(f, off)
		})
		errMsg := func() string {
			_ = a.sig.revConfig.Get()
			return cf.Failed[f.key]
		}
		ui.Show(func() bool { return errMsg() != "" }, func() {
			ui.Text(errMsg).Style(s.FontSize(12), s.TextColor(adaptiveInk.Bad), s.LineHeight(1.45), a.revealMotion())
		})
	})
}

func (a *App) drmKeyPoolGroup() {
	ui.Column().Key("group-DRMKeys").Style(s.Gap(8)).Children(func() {
		ui.Row().Style(s.Dynamic(func() s.Attr {
			if uikit.SettingsRowStacked() {
				return s.Of(s.Direction(s.Vertical), s.Align(s.Stretch), s.Gap(4))
			}
			return s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10))
		})).Children(func() {
			ui.Row().Style(s.Gap(10), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				uikit.SettingsHeading(locales.FieldGroupDRMKeys()).Style(s.NoShrink(true))
				ui.Text(func() string {
					_ = a.sig.revDRM.Get()
					capMax := a.Store.DRM.MaxCredentials
					if capMax <= 0 {
						capMax = drm.MaxCredentials
					}
					return fmt.Sprintf("%d/%d", len(a.Store.DRM.Credentials), capMax)
				}).Style(s.Font(MonoFont), s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(adaptiveInk.Faint), s.NoShrink(true))
			})
			ui.Show(func() bool { return !uikit.SettingsRowStacked() }, func() {
				ui.Box().Style(s.Grow(1))
			})
			ui.Text(locales.DrmPoolPrivacyHint()).TooltipTruncated().Style(
				s.FontSize(11.5), s.TextColor(adaptiveInk.Faint),
				s.Shrink(1), s.MinWidth(0),
				s.Dynamic(func() s.Attr {
					if uikit.SettingsRowStacked() {
						return s.Of(s.SingleLine(false), s.LineHeight(1.35))
					}
					return s.Of(s.SingleLine(true), s.Ellipsis("…"))
				}),
			)
		})

		uikit.SettingsGroupCard("fields-drm-pool").Style(s.Padding(12, padCard, 14, padCard), s.Gap(10)).Children(func() {
			ui.Show(func() bool { return a.mvSupported() && !a.drmPoolSupported() }, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					ui.Text(locales.DrmPoolNeedsLicenseBackend()).TooltipTruncated().Style(
						s.FontSize(11.5), s.TextColor(adaptiveInk.Muted),
						s.MinWidth(0), uikit.SettingsHelpTextStyle(),
					)
					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(adaptiveInk.Line))
				})
			})
			ui.DynamicOn(func() bool {
				_ = a.sig.revDRM.Get()
				return len(a.Store.DRM.Credentials) > 0
			}, func(hasAny bool) {
				if !hasAny {
					a.drmPoolEmptyRow()
					ui.Show(func() bool {
						_ = a.sig.revDRM.Get()
						return a.Store.DRM.Err != ""
					}, func() {
						ui.Text(func() string {
							_ = a.sig.revDRM.Get()
							return a.Store.DRM.Err
						}).Style(s.FontSize(12), s.TextColor(adaptiveInk.Bad), s.LineHeight(1.45), a.revealMotion())
					})
					return
				}
				a.drmPoolHeaderRow()
				ui.Show(func() bool {
					_ = a.sig.revDRM.Get()
					return a.Store.DRM.Err != ""
				}, func() {
					ui.Text(func() string {
						_ = a.sig.revDRM.Get()
						return a.Store.DRM.Err
					}).Style(s.FontSize(12), s.TextColor(adaptiveInk.Bad), s.LineHeight(1.45), a.revealMotion())
				})
				a.drmOrderField()
			})
		})
	})
}

func (a *App) drmPoolHeaderRow() {
	type headKey struct {
		count     int
		maxCount  int
		importing bool
		verifying bool
		canPick   bool
		locked    bool
		stacked   bool
	}
	ui.DynamicOn(func() headKey {
		_ = a.sig.revDRM.Get()
		maxN := a.Store.DRM.MaxCredentials
		if maxN <= 0 {
			maxN = drm.MaxCredentials
		}
		return headKey{
			count:     len(a.Store.DRM.Credentials),
			maxCount:  maxN,
			importing: a.Store.DRM.Importing,
			verifying: a.Store.DRM.VerifyingAll,
			canPick:   a.PickDRMFile != nil,
			locked:    !a.drmPoolSupported(),
			stacked:   uikit.SettingsRowStacked(),
		}
	}, func(hk headKey) {
		importLbl := locales.DrmPoolImport()
		if hk.importing {
			importLbl = locales.DrmPoolImporting()
		} else if hk.count >= hk.maxCount {
			importLbl = locales.DrmPoolLimitReached()
		}
		importOff := hk.importing || hk.count >= hk.maxCount || !hk.canPick || hk.locked
		verifyOff := hk.verifying || hk.locked
		renderImport := func() {
			uikit.ButtonRooms(buttonPlain, importLbl, icPlus, importOff,
				locales.DrmPoolImport(), locales.DrmPoolImporting(), locales.DrmPoolLimitReached(),
			).Key("drm-import-btn").Style(s.Height(30)).OnClick(func() {
				if importOff {
					return
				}
				a.pickAndImportDRM()
			})
		}
		renderVerify := func() {
			verLbl := locales.DrmPoolVerifyAll()
			if hk.verifying {
				verLbl = locales.DrmPoolVerifying()
			}
			uikit.ButtonRooms(buttonGhost, verLbl, nil, verifyOff,
				locales.DrmPoolVerifyAll(), locales.DrmPoolVerifying(),
			).Key("drm-verify-all-btn").Style(s.Height(30)).OnClick(func() {
				if !verifyOff {
					a.Store.VerifyAllDRMCredentials()
					a.Sync()
				}
			})
		}
		if hk.stacked {
			ui.Column().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
					renderImport()
					if hk.count > 0 {
						renderVerify()
					}
				})
				if hk.count > 0 {
					ui.Text(locales.DrmPoolOrderHint()).TooltipTruncated().Style(
						s.FontSize(12), s.TextColor(adaptiveInk.Muted),
						s.SingleLine(false), s.LineHeight(1.4),
						uikit.SettingsLabelOpacity(a.drmPoolMissing),
					)
				}
			})
			return
		}
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			renderImport()
			if hk.count > 0 {
				ui.Text(locales.DrmPoolOrderHint()).TooltipTruncated().Style(
					s.FontSize(12), s.TextColor(adaptiveInk.Muted),
					s.Grow(1), s.Shrink(1), s.MinWidth(0), uikit.SettingsHelpTextStyle(),
					uikit.SettingsLabelOpacity(a.drmPoolMissing),
				)
				renderVerify()
			}
		})
	})
}

func (a *App) drmPoolEmptyRow() {
	type emptyKey struct {
		importing bool
		canPick   bool
		locked    bool
	}
	ui.Row().Key("drm-pool-empty").Style(s.Padding(2, 0), s.Dynamic(func() s.Attr {
		if uikit.SettingsRowStacked() {
			return s.Of(s.Direction(s.Vertical), s.Align(s.Start), s.Gap(8))
		}
		return s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12))
	})).Children(func() {
		ui.Column().Style(s.MinWidth(0), s.Gap(2), uikit.SettingsLabelOpacity(a.drmPoolMissing), uikit.SettingsRowLabelColStyle()).Children(func() {
			ui.Text(locales.DrmPoolEmptyTitle()).TooltipTruncated().Style(uikit.SettingsRowTitleStyle())
			ui.Text(locales.DrmPoolEmptyHelp()).TooltipTruncated().Style(
				s.FontSize(12), s.TextColor(adaptiveInk.Muted), uikit.SettingsHelpTextStyle(),
			)
		})
		ui.DynamicOn(func() emptyKey {
			_ = a.sig.revDRM.Get()
			return emptyKey{
				importing: a.Store.DRM.Importing,
				canPick:   a.PickDRMFile != nil,
				locked:    !a.drmPoolSupported(),
			}
		}, func(ek emptyKey) {
			lbl := locales.DrmPoolImport()
			if ek.importing {
				lbl = locales.DrmPoolImporting()
			}
			off := ek.importing || !ek.canPick || ek.locked
			uikit.ButtonRooms(buttonPlain, lbl, icPlus, off,
				locales.DrmPoolImport(), locales.DrmPoolImporting(),
			).Key("drm-import-empty-btn").Style(s.Height(30), s.NoShrink(true)).OnClick(func() {
				if !off {
					a.pickAndImportDRM()
				}
			})
		})
	})
}

func (a *App) pickAndImportDRM() {
	if a.PickDRMFile == nil {
		return
	}
	a.PickDRMFile(func(name string, data []byte, errMsg string) {
		if errMsg != "" {
			a.Store.DRM.Err = errMsg
			a.Sync()
			return
		}
		if len(data) == 0 {
			return
		}
		a.Store.ImportDRMCredential(name, data, true, nil)
		a.Sync()
	})
}

// drmOrderField renders the unified PlayReady/Widevine credential list in two
// blocks (Enabled / In use above, Not used below) via orderfield.go's shared
// dual-section sortable drag engine.
func (a *App) drmOrderField() {
	credOf := func(id string) drm.Credential {
		_ = a.sig.revDRM.Get()
		if cr := a.Store.DRM.ByID(id); cr != nil {
			return *cr
		}
		return drm.Credential{ID: id}
	}

	orderlist.Render(orderlist.Config[drmCredDrag]{
		IsTouch:      a.isTouch,
		IsPhone:      a.isPhone,
		BoxKey:       "drm-pool-order",
		KeyPrefix:    "drm-",
		RowKeyPrefix: "drm-row-",
		UnusedKey:    "drm-unused-empty",
		RowPadX:      12,
		Metrics:      drmOrderMetrics,
		Min:          0,
		State:        &a.set.drmOrder,
		Locked:       a.drmPoolMissing,
		Watch: func() {
			_ = a.sig.revDRM.Get()
			_ = a.sig.revDRMDrag.Get()
		},
		Saved:        a.savedDRMLists,
		CanonicalOff: a.canonicalUnusedDRMIDs,
		Commit:       a.Store.SetDRMOrder,
		NotifyDrag:   a.bumpDRMDrag,
		NotifyCommit: a.Sync,
		MountRows: func(renderRow func(id string)) {
			// Keep every credential row mounted by its stable ID across reorders.
			ui.For(func() []string {
				_ = a.sig.revDRM.Get()
				ids := make([]string, len(a.Store.DRM.Credentials))
				for i, cred := range a.Store.DRM.Credentials {
					ids[i] = cred.ID
				}
				// Deterministic mount order so MyGo never remounts rows on reorder.
				slices.Sort(ids)
				return ids
			}, func(id string) string { return id }, renderRow)
		},
		RowLabel: func(id string) string { return credOf(id).Name },
		RowOpacity: func(string, func() (bool, int, []string, []string)) float32 {
			if !a.drmPoolSupported() {
				return 0.6
			}
			return 1
		},
		RowBody: func(id string, pos func() (bool, int, []string, []string)) {
			// Center 2-line body: device name + protocol/level on line 1,
			// verification status + tier + latency on line 2.
			ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Gap(7), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					ui.Box().Style(
						s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
						s.Background(func() s.Color {
							return drmStatusColor(credOf(id), a.isDRMVerifying(id))
						}),
					)
					ui.Text(func() string { return credOf(id).Name }).TooltipTruncated().Style(
						s.FontSize(12.5), s.FontWeight(550),
						s.TextColor(func() s.Color {
							if use, _, _, _ := pos(); use && credOf(id).Status != drm.StatusRejected {
								return adaptiveInk.Fg
							}
							return adaptiveInk.Muted
						}),
						s.Shrink(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
					)
					ui.Show(func() bool { return !uikit.SettingsRowStacked() }, func() {
						ui.Text(func() string {
							return drmKindTag(credOf(id))
						}).Style(
							s.Font(MonoFont), s.FontSize(11.5), s.FontFeatures("tnum"),
							s.TextColor(adaptiveInk.Faint), s.NoShrink(true), s.SingleLine(true),
						)
					})
				})
				ui.Text(func() string {
					sub := drmSubtitle(credOf(id), a.isDRMVerifying(id))
					if uikit.SettingsRowStacked() {
						return drmKindTag(credOf(id)) + " · " + sub
					}
					return sub
				}).TooltipTruncated().Style(
					s.FontSize(11.5), s.SingleLine(true), s.Ellipsis("…"),
					s.TextColor(func() s.Color {
						if cr := credOf(id); cr.Status == drm.StatusRejected && !cr.VerifyIncomplete && !a.isDRMVerifying(id) {
							return adaptiveInk.Bad
						}
						return adaptiveInk.Faint
					}),
				)
			})
		},
		BeforeToggle: func(id string) {
			verOff := func() bool { return a.isDRMVerifying(id) || !a.drmPoolSupported() }
			verLbl := func() string { return locales.DrmActionVerify(credOf(id).Name) }
			verBtn := ui.ButtonBase().Key("drm-verify-"+id).Label(verLbl).Tooltip(verLbl).Disabled(verOff).DimDisabled(false).Style(
				s.Width(22), s.Height(22), s.Radius(radiusInner),
				s.Align(s.Center), s.Justify(s.Center),
				ui.LiveOpacity(func() float32 {
					if verOff() {
						return 0.35
					}
					return 1
				}),
				s.Dynamic(func() s.Attr {
					if verOff() {
						return s.Of()
					}
					return s.Of(s.Cursor(s.CursorPointer), s.Hover(s.Background(adaptiveInk.Track)))
				}),
			)
			verBtn.OnClick(func() {
				if !verOff() {
					a.Store.VerifyDRMCredential(id)
					a.Sync()
				}
			})
			verBtn.Children(func() {
				ui.Icon(icSync).Style(s.FontSize(12), s.TextColor(adaptiveInk.Muted))
			})
		},
		AfterToggle: func(id string) {
			delOff := a.drmPoolMissing
			delLbl := func() string { return locales.DrmActionRemove(credOf(id).Name) }
			del := ui.ButtonBase().Key("drm-remove-"+id).Label(delLbl).Tooltip(delLbl).Disabled(delOff).DimDisabled(false).Style(
				s.Width(22), s.Height(22), s.Radius(radiusInner),
				s.Align(s.Center), s.Justify(s.Center),
				ui.LiveOpacity(func() float32 {
					if delOff() {
						return 0.35
					}
					return 1
				}),
				s.Dynamic(func() s.Attr {
					if delOff() {
						return s.Of()
					}
					return s.Of(s.Cursor(s.CursorPointer), s.Hover(s.Background(adaptiveInk.Track)))
				}),
			)
			del.OnClick(func() {
				if !delOff() {
					name := credOf(id).Name
					a.openConfirm(&pendingChange{
						open:   true,
						danger: true,
						verb:   locales.ActionDelete(),
						title:  locales.DrmDeleteTitle(name),
						body:   locales.DrmDeleteBody(),
						apply: func() {
							a.Store.DeleteDRMCredential(id)
							a.Sync()
						},
					})
				}
			})
			del.Children(func() {
				ui.Icon(icTrash).Style(s.FontSize(12), s.TextColor(adaptiveInk.Muted))
			})
		},
	})
}

func (a *App) bindDRMOrderRoot(root ui.Element) {
	orderlist.BindRoot[drmCredDrag](root, &a.set.drmOrder, a.savedDRMLists, a.bumpDRMDrag)
}

func (a *App) drmDragGhost() {
	d := &a.set.drmOrder
	watch := func() {
		_ = a.sig.revDRM.Get()
		_ = a.sig.revDRMDrag.Get()
	}
	orderlist.RenderGhost("drm-drag-ghost", d, drmOrderMetrics, watch, func() bool {
		return d.Item != ""
	}, func(_ func() (string, bool, int, []string)) {
		credOf := func() drm.Credential {
			watch()
			if cr := a.Store.DRM.ByID(d.Item); cr != nil {
				return *cr
			}
			return drm.Credential{ID: d.Item, Name: d.Item}
		}
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(7), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { return credOf().Name }).Style(
					s.FontSize(12.5), s.FontWeight(550), s.TextColor(adaptiveInk.Fg),
					s.Shrink(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
				)
				ui.Text(func() string { return drmKindTag(credOf()) }).Style(
					s.Font(MonoFont), s.FontSize(11.5), s.FontFeatures("tnum"),
					s.TextColor(adaptiveInk.Faint), s.NoShrink(true),
				)
			})
			ui.Text(func() string { return drmSubtitle(credOf(), false) }).Style(
				s.FontSize(11.5), s.TextColor(adaptiveInk.Faint), s.SingleLine(true), s.Ellipsis("…"),
			)
		})
	})
}

func (a *App) isDRMVerifying(id string) bool {
	_ = a.sig.revDRM.Get()
	return a.Store.DRM.VerifyingAll || a.Store.DRM.Verifying[id]
}

func drmKindTag(c drm.Credential) string {
	kind := "Widevine"
	if c.Kind == drm.KindPlayReady {
		kind = "PlayReady"
	}
	if c.SecurityLevel != "" {
		return kind + " · " + c.SecurityLevel
	}
	return kind
}

func drmStatusColor(c drm.Credential, verifying bool) s.Color {
	if verifying {
		return adaptiveInk.Muted
	}
	if c.VerifyIncomplete {
		return adaptiveInk.Warn
	}
	switch c.Status {
	case drm.StatusVerified:
		return adaptiveInk.OK
	case drm.StatusRejected:
		return adaptiveInk.Bad
	case drm.StatusError:
		return adaptiveInk.Warn
	default:
		return adaptiveInk.Warn
	}
}

func drmSubtitle(c drm.Credential, verifying bool) string {
	if verifying {
		return locales.DrmPoolVerifying()
	}
	if c.VerifyIncomplete {
		return locales.DrmStatusIncomplete()
	}
	withLatency := func(text string) string {
		if c.VerifyLatencyMS > 0 {
			return fmt.Sprintf("%s · %d ms", text, c.VerifyLatencyMS)
		}
		return text
	}
	switch c.Status {
	case drm.StatusVerified:
		if c.VerifyDetail == "4K tier rejected; verified up to 1080p" {
			return withLatency(locales.DrmDetailCapped1080p())
		}
		tier := locales.DrmStatus1080p()
		if c.MaxQuality == drm.Quality2160p {
			tier = locales.DrmStatus4K()
		}
		return withLatency(locales.DrmDetailAppleOK() + " · " + tier)
	case drm.StatusRejected:
		if code := strings.TrimSpace(c.VerifyErrorCode); code != "" {
			return fmt.Sprintf("%s (%s)", locales.DrmStatusRejected(), code)
		}
		if errMsg := strings.TrimSpace(c.VerifyError); errMsg != "" {
			return errMsg
		}
		return locales.DrmStatusRejected()
	case drm.StatusError:
		if errMsg := strings.TrimSpace(c.VerifyError); errMsg != "" {
			return locales.DrmStatusError() + " · " + errMsg
		}
		return locales.DrmStatusError()
	default:
		return locales.DrmStatusLocalOnly() + " · " + localizeDRMDetail(c.VerifyDetail, c.Kind)
	}
}

func localizeDRMDetail(raw string, kind drm.Kind) string {
	switch raw {
	case "", "Microsoft root chain verified":
		if raw == "" && kind == drm.KindWidevine {
			return locales.DrmDetailWVDKeyPair()
		}
		return locales.DrmDetailPRChain()
	case "WVD v2 key pair verified":
		return locales.DrmDetailWVDKeyPair()
	case "Apple license verified":
		return locales.DrmDetailAppleOK()
	case "4K tier rejected; verified up to 1080p":
		return locales.DrmDetailCapped1080p()
	default:
		return raw
	}
}
