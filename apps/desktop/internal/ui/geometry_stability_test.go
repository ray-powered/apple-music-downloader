package ui

import (
	"fmt"
	"math"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	playerui "amdl/apps/desktop/internal/ui/player"
	settingsui "amdl/apps/desktop/internal/ui/settings"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func TestButtonRoomsSymmetricAcrossLocales(t *testing.T) {
	// Not t.Parallel(): setTestLocale mutates process-wide MYGO_LOCALE.
	ui.TakeTurn(t)

	for _, lang := range locales.Supported {
		t.Run(lang, func(t *testing.T) {
			setTestLocale(t, lang)
			// Sync MyGo's process-wide locale before reading locales.* so an
			// earlier subtest's SetLocale override cannot leak into this case.
			syncTT := stillTester(func() {}, 10, 10)
			syncTT.SetLocale(lang)
			syncTT.Close()
			t.Cleanup(func() {
				rst := stillTester(func() {}, 10, 10)
				rst.SetLocale("")
				rst.Close()
			})

			pairs := []struct {
				name   string
				labels []string
			}{
				{"sync", []string{locales.LibrarySyncNow(), locales.LibrarySyncing()}},
				{"cloud-upload", []string{locales.CloudStartUpload(), locales.CloudUploading()}},
				{"cloud-upload-count", []string{locales.CloudStartUploadCount("5"), locales.CloudUploading()}},
				{"cloud-upload-anyway", []string{locales.CloudUploadAnyway(), locales.CloudUploading()}},
				{"cloud-transfer", []string{locales.CloudStartTransfer(), locales.CloudStarting()}},
				{"cloud-transfer-catalog", []string{locales.CloudAddToLibrary("JP"), locales.CloudStarting()}},
				{"disk-speed", []string{locales.StorageActionTestSpeed(), locales.StorageActionRetestSpeed(), locales.StorageActionTesting()}},
				{"reload", []string{locales.ActionReload(), locales.ActionReloading()}},
				{"verify", []string{locales.ActionVerify(), locales.ActionVerifying()}},
				{"start-over", []string{locales.ActionStartOver(), locales.ActionCancel()}},
				{"unbind", []string{locales.AccountDeviceUnbind(), locales.AccountDeviceUnbinding()}},
				{"download-again", []string{locales.ActionDownload(), locales.ActionDownloadAgain()}},
				{"check-updates", []string{locales.UpdatesCheckNow(), locales.UpdatesCheckingShort()}},
				{"wrapper-actions", settingsui.WrapperActionLabels()},
				{"flac-migrate-guide", []string{locales.FieldFLACMigrateOpenGuide(), locales.SettingsMigrationsViewProgress()}},
				{"wrapper-import", []string{locales.MigrationWrapperAction(), locales.MigrationWrapperImporting()}},
				{"copy-path", []string{locales.ActionCopyPath(), locales.ActionCopied()}},
				{"export-logs", []string{locales.ActionExportLogs(), locales.ActionExporting()}},
				{"cdn-opt-trigger", []string{locales.CdnOptTrigger(), locales.ActionCancel(), locales.CdnOptClose()}},
				{"cdn-opt-apply", []string{locales.CdnOptApply(), locales.CdnOptApplied()}},
				{"cli-install", []string{locales.SettingsCLIInstall(), locales.SettingsCLIInstalling(), locales.SettingsCLIUninstall(), locales.SettingsCLIUninstalling(), locales.SettingsCLIReplace()}},
				{"cli-copy-path", []string{locales.SettingsCLICopyPath(), locales.ActionCopied()}},
				{"font-pack-download", []string{locales.ActionDownload(), locales.SettingsFontDownloading(), locales.ActionRetry()}},
				{"export-config", []string{locales.ActionExportConfig(), locales.ActionExportingConfig()}},
				{"import-config", []string{locales.ActionImportConfig(), locales.ActionImportingConfig()}},
			}

			for _, p := range pairs {
				idx := ui.NewSignal(0)
				widths := make([]float32, len(p.labels))
				tt := stillTester(func() {
					ui.Row().Children(func() {
						ui.DynamicOn(idx.Get, func(i int) {
							el := uikit.ButtonRooms(buttonPlain, p.labels[i], nil, false, p.labels...)
							ui.Effect(func() {
								if w := el.Size().Get().Width; w > 0 {
									widths[i] = w
								}
							})
						})
					})
				}, 500, 100)
				tt.SetLocale(lang)
				for i := range p.labels {
					idx.Set(i)
					tt.Frame()
				}
				tt.Close()

				base := widths[0]
				if base <= 0 {
					t.Fatalf("%s/%s: width not measured (%v)", lang, p.name, widths)
				}
				for i := 1; i < len(widths); i++ {
					if math.Abs(float64(widths[i]-base)) > 0.5 {
						t.Errorf("%s/%s: button width shifted across states %q (%v)", lang, p.name, p.labels, widths)
					}
				}
			}
		})
	}
}

func TestSetupLocalCTAHeightStable(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(mode.Settings{})
	kindSig := ui.NewSignal(setupAccountUnchecked)
	heights := map[setupAccountKind]float32{}
	tt := stillTester(func() {
		ui.Column().Style(style.Width(420)).Children(func() {
			ui.DynamicOn(kindSig.Get, func(k setupAccountKind) {
				box := ui.Column().Style(style.Width(style.Fill)).Children(func() {
					a.setupLocalCTA(k)
				})
				ui.Effect(func() {
					if h := box.Size().Get().Height; h > 0 {
						heights[k] = h
					}
				})
			})
		})
	}, 500, 120)

	for _, k := range []setupAccountKind{setupAccountUnchecked, setupAccountReady, setupAccountStarting} {
		kindSig.Set(k)
		tt.Frame()
	}
	tt.Close()

	base := heights[setupAccountUnchecked]
	if math.Abs(float64(base-42)) > 0.5 {
		t.Fatalf("setupLocalCTA unchecked height = %.1f, want 42", base)
	}
	for _, k := range []setupAccountKind{setupAccountReady, setupAccountStarting} {
		if math.Abs(float64(heights[k]-base)) > 0.5 {
			t.Errorf("setupLocalCTA kind %d height = %.1f, want %.1f", k, heights[k], base)
		}
	}
}

func TestSettingsStateTransitionHeightStability(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("folderState reserves fixed height before system arrives", func(t *testing.T) {
		a, _ := newTestApp(mode.Settings{})
		a.ensureSignals()
		var lastH float32
		tt := stillTester(func() {
			box := ui.Column().Style(style.Width(520)).Children(func() {
				a.folderState("download.downloads_dir")
			})
			ui.Effect(func() {
				if h := box.Size().Get().Height; h > 0 {
					lastH = h
				}
			})
		}, 600, 100)
		tt.Frame()
		hBefore := lastH

		a.Store.Server.System = &client.SystemInfo{
			Storage: []client.Storage{
				{Name: "downloads_dir", Path: "/music", FreeBytes: 100 << 30, TotalBytes: 500 << 30},
			},
		}
		a.sig.revServer.Set(a.sig.revServer.Peek() + 1)
		tt.Frame()
		hAfter := lastH
		hasFree := len(tt.Texts()) > 0
		tt.Close()

		if !hasFree {
			t.Fatalf("folderState did not render storage info after /system update")
		}
		if hBefore <= 0 || hAfter <= 0 {
			t.Fatalf("folderState height not measured: before=%.1f after=%.1f", hBefore, hAfter)
		}
		if math.Abs(float64(hAfter-hBefore)) > 0.5 {
			t.Errorf("folderState height shifted on /system load: before=%.1f after=%.1f", hBefore, hAfter)
		}
	})

	t.Run("hooks-on-row height stays locked when Add hook mounts", func(t *testing.T) {
		a, _ := newTestApp(mode.Settings{})
		a.ensureSignals()
		a.Store.Server.HookPresets = []client.HookPreset{{ID: "notify", Name: "Notify"}}
		a.Store.Server.Hooks = &client.Hooks{Enabled: true}

		tt := stillTester(func() {
			ui.Column().Style(style.Width(680)).Children(func() {
				a.hookList()
			})
		}, 760, 480)
		tt.Frame()
		before, ok := tt.Find(locales.HookRunHooks())
		if !ok {
			t.Fatalf("%q not found before entries in %q", locales.HookRunHooks(), tt.Texts())
		}
		if tt.HasText(locales.HookAddHook()) {
			t.Fatalf("expected Add hook button absent with 0 entries")
		}

		a.Store.Server.Hooks = &client.Hooks{
			Enabled: true,
			Entries: []client.HookEntry{{Name: "notify", Enabled: true}},
		}
		a.sig.revHooks.Set(a.sig.revHooks.Peek() + 1)
		tt.Frame()
		after, ok := tt.Find(locales.HookRunHooks())
		if !ok {
			t.Fatalf("%q not found after entries", locales.HookRunHooks())
		}
		hasAdd := tt.HasText(locales.HookAddHook())
		tt.Close()

		if !hasAdd {
			t.Fatalf("expected Add hook button to mount when entries=1")
		}
		if math.Abs(float64(after.Y-before.Y)) > 0.5 {
			t.Errorf("hooks-on-row shifted vertically when entries changed 0->1: beforeY=%.1f afterY=%.1f", before.Y, after.Y)
		}
	})

	t.Run("network probe badge keeps field row height locked", func(t *testing.T) {
		a, _ := newTestApp(mode.Settings{})
		a.ensureSignals()
		a.Store.Config.Values = map[string]any{
			"catalog": map[string]any{"proxy": "socks5://127.0.0.1:40000"},
		}
		var field *configField
		for i := range configFields {
			if configFields[i].Key == "catalog.proxy" {
				field = &configFields[i]
				break
			}
		}
		if field == nil {
			t.Fatalf("catalog.proxy field not found")
		}
		var lastH float32
		tt := stillTester(func() {
			box := ui.Column().Style(style.Width(680)).Children(func() {
				a.fieldRow(field)
			})
			ui.Effect(func() {
				if h := box.Size().Get().Height; h > 0 {
					lastH = h
				}
			})
		}, 760, 240)
		tt.Frame()
		hBefore := lastH

		a.Store.Config.Probes = map[string]store.NetworkProbe{
			"catalog.proxy": {
				Done:      true,
				Succeeded: true,
				LatencyMS: 42,
				Detail:    "Apple catalog reachable",
				Value:     "socks5://127.0.0.1:40000",
			},
		}
		a.sig.revConfig.Set(a.sig.revConfig.Peek() + 1)
		tt.Frame()
		hAfter := lastH
		hasProbe := tt.HasText("42 ms")
		tt.Close()

		if !hasProbe {
			t.Fatalf("network probe badge did not render in %q", tt.Texts())
		}
		if hBefore <= 0 || hAfter <= 0 {
			t.Fatalf("catalog.proxy row height not measured: before=%.1f after=%.1f", hBefore, hAfter)
		}
		if math.Abs(float64(hAfter-hBefore)) > 0.5 {
			t.Errorf("catalog.proxy row height shifted after probe: before=%.1f after=%.1f", hBefore, hAfter)
		}
	})

	t.Run("appleAdd keeps 30px height when transitioning from Add to pill", func(t *testing.T) {
		a, _ := newTestApp(mode.Settings{})
		a.ensureSignals()
		it := domain.AppleLibraryItem{ID: "s1", Name: "Song", URL: "https://music.apple.com/us/song/1"}
		a.Store.Library.Added = map[string]domain.SubmitStatus{}
		var lastH float32
		tt := stillTester(func() {
			box := ui.Row().Children(func() {
				ui.Dynamic(func() {
					_ = a.sig.revLibrary.Get()
					a.appleAdd(it)
				})
			})
			ui.Effect(func() {
				if h := box.Size().Get().Height; h > 0 {
					lastH = h
				}
			})
		}, 400, 100)
		tt.Frame()
		hBefore := lastH

		a.Store.Library.Added[it.URL] = domain.SubmitAccepted
		a.sig.revLibrary.Set(a.sig.revLibrary.Peek() + 1)
		tt.Frame()
		hAfter := lastH
		hasPill := tt.HasText(locales.TileInQueue())
		tt.Close()

		if !hasPill {
			t.Fatalf("appleAdd did not transition to In queue pill")
		}
		if hBefore <= 0 || hAfter <= 0 {
			t.Fatalf("appleAdd height not measured: before=%.1f after=%.1f", hBefore, hAfter)
		}
		if math.Abs(float64(hAfter-hBefore)) > 0.5 {
			t.Errorf("appleAdd height shifted on button->pill transition: before=%.1f after=%.1f", hBefore, hAfter)
		}
	})

	t.Run("portableConfigRow keeps constant height across idle, busy, success, and error states", func(t *testing.T) {
		a, _ := newTestApp(mode.Settings{})
		a.ensureSignals()
		var lastH float32
		tt := stillTester(func() {
			box := ui.Column().Style(style.Width(680)).Children(func() {
				a.portableConfigRow()
			})
			ui.Effect(func() {
				if h := box.Size().Get().Height; h > 0 {
					lastH = h
				}
			})
		}, 720, 160)
		tt.Frame()
		hIdle := lastH

		a.set.CfgFeedback = locales.SettingsConfigExported("amdl-config.json")
		a.set.CfgFeedbackTone = cfgToneOK
		a.sig.revSettingsForm.Set(a.sig.revSettingsForm.Peek() + 1)
		tt.Frame()
		hExported := lastH

		a.set.CfgFeedback = locales.SettingsConfigImportedSkipped(6, 2)
		a.set.CfgFeedbackTone = cfgToneWarn
		a.sig.revSettingsForm.Set(a.sig.revSettingsForm.Peek() + 1)
		tt.Frame()
		hImported := lastH

		a.set.CfgFeedback = "non-portable or unknown config keys: wrapper.token, download.downloads_dir"
		a.set.CfgFeedbackTone = cfgToneBad
		a.sig.revSettingsForm.Set(a.sig.revSettingsForm.Peek() + 1)
		tt.Frame()
		hErr := lastH
		tt.Close()

		if hIdle <= 0 {
			t.Fatalf("portableConfigRow height not measured: %.1f", hIdle)
		}
		for name, h := range map[string]float32{
			"exported": hExported,
			"imported": hImported,
			"error":    hErr,
		} {
			if math.Abs(float64(h-hIdle)) > 0.5 {
				t.Errorf("portableConfigRow %s height = %.1f, want %.1f (idle)", name, h, hIdle)
			}
		}
	})
}

// checkCapsuleInsets verifies that a pill/capsule container's outer bounds and
// its first/last nested items share an equal visual inset (border + padding)
// on all four sides (top, bottom, left, right) within tol DIPs.
func checkCapsuleInsets(outer, first, last ui.Rect, tol float32) error {
	if outer.Empty() || first.Empty() || last.Empty() {
		return fmt.Errorf("empty layout bounds: outer=%v first=%v last=%v", outer, first, last)
	}
	top := first.Y - outer.Y
	bottom := (outer.Y + outer.H) - (first.Y + first.H)
	left := first.X - outer.X
	right := (outer.X + outer.W) - (last.X + last.W)
	lastTop := last.Y - outer.Y
	lastBottom := (outer.Y + outer.H) - (last.Y + last.H)
	if top <= 0 {
		return fmt.Errorf("non-positive top inset: top=%.2f bottom=%.2f left=%.2f right=%.2f (outer=%v first=%v last=%v)",
			top, bottom, left, right, outer, first, last)
	}
	diff := func(a, b float32) bool { return float32(math.Abs(float64(a-b))) > tol }
	if diff(top, bottom) || diff(left, top) || diff(right, top) || diff(lastTop, top) || diff(lastBottom, bottom) {
		return fmt.Errorf("unequal capsule insets (tol=%.2f): top=%.2f bottom=%.2f left=%.2f right=%.2f lastTop=%.2f lastBottom=%.2f (outer=%v first=%v last=%v)",
			tol, top, bottom, left, right, lastTop, lastBottom, outer, first, last)
	}
	return nil
}

// checkConcentricLeadingInset verifies that a leading circular/rounded control
// inside a capsule (such as a search-bar icon well) keeps strictly equal top,
// left, and bottom visual insets within tol DIPs.
func checkConcentricLeadingInset(outer, inner ui.Rect, tol float32) error {
	if outer.Empty() || inner.Empty() {
		return fmt.Errorf("empty layout bounds: outer=%v inner=%v", outer, inner)
	}
	top := inner.Y - outer.Y
	bottom := (outer.Y + outer.H) - (inner.Y + inner.H)
	left := inner.X - outer.X
	if top <= 0 {
		return fmt.Errorf("non-positive top inset: top=%.2f bottom=%.2f left=%.2f (outer=%v inner=%v)",
			top, bottom, left, outer, inner)
	}
	diff := func(a, b float32) bool { return float32(math.Abs(float64(a-b))) > tol }
	if diff(top, bottom) || diff(left, top) {
		return fmt.Errorf("unequal 3-sided concentric insets (tol=%.2f): top=%.2f bottom=%.2f left=%.2f (outer=%v inner=%v)",
			tol, top, bottom, left, outer, inner)
	}
	return nil
}

func assertConcentricCapsuleInsets(t testing.TB, name string, outer, first, last ui.Rect) {
	t.Helper()
	if err := checkCapsuleInsets(outer, first, last, 0.5); err != nil {
		t.Errorf("%s: %v", name, err)
	}
}

func assertConcentricLeadingInset(t testing.TB, name string, outer, inner ui.Rect) {
	t.Helper()
	if err := checkConcentricLeadingInset(outer, inner, 0.5); err != nil {
		t.Errorf("%s: %v", name, err)
	}
}

func checkConcentricTrailingInset(outer, inner ui.Rect, tol float32) error {
	if outer.Empty() || inner.Empty() {
		return fmt.Errorf("empty layout bounds: outer=%v inner=%v", outer, inner)
	}
	top := inner.Y - outer.Y
	bottom := (outer.Y + outer.H) - (inner.Y + inner.H)
	right := (outer.X + outer.W) - (inner.X + inner.W)
	if top <= 0 {
		return fmt.Errorf("non-positive top inset: top=%.2f bottom=%.2f right=%.2f (outer=%v inner=%v)",
			top, bottom, right, outer, inner)
	}
	diff := func(a, b float32) bool { return float32(math.Abs(float64(a-b))) > tol }
	if diff(top, bottom) || diff(right, top) {
		return fmt.Errorf("unequal 3-sided trailing concentric insets (tol=%.2f): top=%.2f bottom=%.2f right=%.2f (outer=%v inner=%v)",
			tol, top, bottom, right, outer, inner)
	}
	return nil
}

func assertConcentricTrailingInset(t testing.TB, name string, outer, inner ui.Rect) {
	t.Helper()
	if err := checkConcentricTrailingInset(outer, inner, 0.5); err != nil {
		t.Errorf("%s: %v", name, err)
	}
}

func TestConcentricCapsuleInsets(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct{ width, outer, inner float32 }{{480, 38, 32}, {1280, 30, 24}} {
		t.Run(fmt.Sprintf("segmented at %g DIP", tc.width), func(t *testing.T) {
			sel := ui.NewSignal(0)
			var track ui.Element
			var segs []ui.Element
			tt := stillTester(func() {
				ui.Row().Children(func() {
					track, segs = uikit.BuildSegments(
						"guard-seg",
						sel,
						[]func() string{
							func() string { return "Albums" },
							func() string { return "Songs" },
							func() string { return "Playlists" },
						},
						nil, nil, nil, uikit.SegmentSlide,
					)
				})
			}, tc.width, 100)
			tt.Frame()
			outer, first, last := track.LayoutBounds(), segs[0].LayoutBounds(), segs[len(segs)-1].LayoutBounds()
			tt.Close()

			if outer.H != tc.outer || first.H != tc.inner || last.H != tc.inner {
				t.Fatalf("wrong height at %g: %v %v %v", tc.width, outer, first, last)
			}
			assertConcentricCapsuleInsets(t, "segmented", outer, first, last)
		})
	}

	t.Run("glassRow keeps equal 4-sided visual insets including 1px border", func(t *testing.T) {
		var row, first, last ui.Element
		tt := stillTester(func() {
			ui.Row().Children(func() {
				row = playerui.GlassRow().Style(style.Gap(2))
				row.Children(func() {
					first = playerui.DeckTool("guard-first", "First", icQueue, func() bool { return true }, func() {})
					last = playerui.DeckTool("guard-last", "Last", icSettings, func() bool { return false }, func() {})
				})
			})
		}, 320, 100)
		tt.Frame()
		outer, firstR, lastR := row.LayoutBounds(), first.LayoutBounds(), last.LayoutBounds()
		tt.Close()

		assertConcentricCapsuleInsets(t, "glassRow", outer, firstR, lastR)
	})

	t.Run("deckSegments keeps equal 4-sided visual insets including 1px border", func(t *testing.T) {
		sel := ui.NewSignal(0)
		var host ui.Element
		tt := stillTester(func() {
			ui.Row().Children(func() {
				host = ui.Row().Children(func() {
					playerui.DeckSegments("guard-deck-seg", sel, []func() string{
						func() string { return "Orbit" },
						func() string { return "First Person" },
					}, nil)
				})
			})
		}, 420, 100)
		tt.Frame()
		outer := host.LayoutBounds()
		var segRects []ui.Rect
		for _, info := range tt.AccessAll() {
			if info.Segment {
				segRects = append(segRects, info.Bounds)
			}
		}
		tt.Close()

		if len(segRects) != 2 {
			t.Fatalf("deckSegments segment count = %d, want 2 (%v)", len(segRects), segRects)
		}
		assertConcentricCapsuleInsets(t, "deckSegments", outer, segRects[0], segRects[len(segRects)-1])
	})

	t.Run("videoPreviewNoticePill keeps equal 3-sided trailing visual insets including 1px border", func(t *testing.T) {
		a, _ := newTestApp(mode.Settings{})
		var pill, btn ui.Element
		tt := stillTester(func() {
			ui.Row().Children(func() {
				pill, btn = a.videoPreviewNoticePill("account", func() float32 { return 960 }, func() bool { return false }, nil, nil)
			})
		}, 960, 100)
		tt.Frame()
		outer, inner := pill.LayoutBounds(), btn.LayoutBounds()
		tt.Close()

		assertConcentricTrailingInset(t, "videoPreviewNoticePill", outer, inner)
	})

	t.Run("rejects border-overflow, asymmetric padding, and uncompensated icon well", func(t *testing.T) {
		// 1. Border + padding overflow: 58 - 2*1 (border) - 2*4 (padding) = 48 < MinHeight(50).
		var overflowOuter, overflowChild ui.Element
		tt1 := stillTester(func() {
			ui.Row().Children(func() {
				overflowOuter = ui.Row().Style(
					style.Width(280), style.Height(58),
					style.Padding(4), style.BorderWidth(1),
					style.Align(style.Stretch), style.Radius(radiusFull),
				)
				overflowOuter.Children(func() {
					overflowChild = ui.ButtonBase().Style(
						style.Grow(1), style.MinHeight(50), style.Radius(radiusFull),
					)
				})
			})
		}, 360, 100)
		tt1.Frame()
		o1, c1 := overflowOuter.LayoutBounds(), overflowChild.LayoutBounds()
		tt1.Close()
		if err := checkCapsuleInsets(o1, c1, c1, 0.5); err == nil {
			t.Errorf("expected border-overflow capsule to fail inset check, got nil (outer=%v child=%v)", o1, c1)
		}

		// 2. Asymmetric horizontal padding inside a capsule.
		var asymOuter, asymFirst, asymLast ui.Element
		tt2 := stillTester(func() {
			ui.Row().Children(func() {
				asymOuter = ui.Row().Style(
					style.Width(260), style.Height(56),
					style.Padding(0, 8, 0, 10), style.BorderWidth(1),
					style.Align(style.Center), style.Justify(style.SpaceBetween),
					style.Radius(radiusFull),
				)
				asymOuter.Children(func() {
					asymFirst = ui.Box().Style(style.Width(38), style.Height(38), style.Radius(19))
					asymLast = ui.Box().Style(style.Width(38), style.Height(38), style.Radius(19))
				})
			})
		}, 360, 100)
		tt2.Frame()
		o2, f2, l2 := asymOuter.LayoutBounds(), asymFirst.LayoutBounds(), asymLast.LayoutBounds()
		tt2.Close()
		if err := checkCapsuleInsets(o2, f2, l2, 0.5); err == nil {
			t.Errorf("expected asymmetric capsule to fail inset check, got nil (outer=%v first=%v last=%v)", o2, f2, l2)
		}

		// 3. 3-sided icon well: compensated (50 - 2*6 - 2*1 = 36) passes,
		// while forgetting 2*BorderWidth (50 - 2*6 = 38) fails.
		var okWellOuter, okWellInner ui.Element
		tt3Ok := stillTester(func() {
			ui.Row().Children(func() {
				okWellOuter = ui.Row().Style(
					style.Width(320), style.Height(50),
					style.Padding(6), style.BorderWidth(1),
					style.Radius(25),
				)
				okWellOuter.Children(func() {
					okWellInner = ui.Box().Style(style.Width(36), style.Height(36), style.Radius(18))
				})
			})
		}, 360, 100)
		tt3Ok.Frame()
		o3Ok, i3Ok := okWellOuter.LayoutBounds(), okWellInner.LayoutBounds()
		tt3Ok.Close()
		assertConcentricLeadingInset(t, "border-compensated leading well", o3Ok, i3Ok)

		var wellOuter, wellInner ui.Element
		tt3 := stillTester(func() {
			ui.Row().Children(func() {
				wellOuter = ui.Row().Style(
					style.Width(320), style.Height(50),
					style.Padding(6), style.BorderWidth(1),
					style.Radius(25),
				)
				wellOuter.Children(func() {
					wellInner = ui.Box().Style(style.Width(38), style.Height(38), style.Radius(19))
				})
			})
		}, 360, 100)
		tt3.Frame()
		o3, i3 := wellOuter.LayoutBounds(), wellInner.LayoutBounds()
		tt3.Close()
		if err := checkConcentricLeadingInset(o3, i3, 0.5); err == nil {
			t.Errorf("expected uncompensated border icon well to fail 3-sided inset check, got nil (outer=%v inner=%v)", o3, i3)
		}
	})
}

// checkVerticalCentering verifies that a single-row card/notice container
// vertically centers its inner content with equal top and bottom visual insets
// within tol DIPs.
func checkVerticalCentering(outer, content ui.Rect, tol float32) error {
	if outer.Empty() || content.Empty() {
		return fmt.Errorf("empty layout bounds: outer=%v content=%v", outer, content)
	}
	top := content.Y - outer.Y
	bottom := (outer.Y + outer.H) - (content.Y + content.H)
	if top <= 0 || bottom <= 0 {
		return fmt.Errorf("non-positive vertical insets: top=%.2f bottom=%.2f (outer=%v content=%v)", top, bottom, outer, content)
	}
	if diff := float32(math.Abs(float64(top - bottom))); diff > tol {
		return fmt.Errorf("unequal vertical insets (tol=%.2f, diff=%.2f): top=%.2f bottom=%.2f (outer=%v content=%v)",
			tol, diff, top, bottom, outer, content)
	}
	return nil
}

func assertVerticalCentering(t testing.TB, name string, outer, content ui.Rect) {
	t.Helper()
	if err := checkVerticalCentering(outer, content, 1.0); err != nil {
		t.Errorf("%s: %v", name, err)
	}
}

func TestSingleRowCardVerticalCentering(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("settingsNoticeRow centers single-line icon and text vertically", func(t *testing.T) {
		var cardEl, iconEl, textEl ui.Element
		tt := stillTester(func() {
			ui.Column().Style(style.Width(680)).Children(func() {
				cardEl = uikit.SettingsNoticeRow("guard-notice-row", func() {
					iconEl = ui.Icon(icLock).Style(style.FontSize(14), style.TextColor(adaptiveInk.OK), style.NoShrink(true))
					textEl = ui.Text("Credentials encrypted with environment key").Style(
						style.Grow(1), style.Shrink(1), style.MinWidth(0),
						style.FontSize(12.5), style.TextColor(adaptiveInk.Muted),
						style.LineHeight(1.45), style.SingleLine(true), style.Ellipsis("…"),
					)
				})
			})
		}, 720, 140)
		tt.Frame()
		outer, icR, txR := cardEl.LayoutBounds(), iconEl.LayoutBounds(), textEl.LayoutBounds()
		tt.Close()

		assertVerticalCentering(t, "settingsNoticeRow icon", outer, icR)
		assertVerticalCentering(t, "settingsNoticeRow text", outer, txR)
	})

	t.Run("settingsNoticeRow with trailing button stays vertically centered", func(t *testing.T) {
		var cardEl, textEl, btnEl ui.Element
		tt := stillTester(func() {
			ui.Column().Style(style.Width(680)).Children(func() {
				cardEl = uikit.SettingsNoticeRow("guard-notice-action", func() {
					textEl = ui.Text("Sign in to a local Apple Music account to configure this section.").Style(
						style.Grow(1), style.Shrink(1), style.MinWidth(0),
						style.FontSize(13), style.SingleLine(true), style.Ellipsis("…"),
					)
					btnEl = button(buttonPlain, "Sign in", nil).Style(style.NoShrink(true))
				})
			})
		}, 720, 140)
		tt.Frame()
		outer, txR, btnR := cardEl.LayoutBounds(), textEl.LayoutBounds(), btnEl.LayoutBounds()
		tt.Close()

		assertVerticalCentering(t, "settingsNoticeRow action text", outer, txR)
		assertVerticalCentering(t, "settingsNoticeRow action button", outer, btnR)
	})

	t.Run("rejects top-pinned wrapped row missing AlignContent", func(t *testing.T) {
		var outerEl, textEl ui.Element
		tt := stillTester(func() {
			ui.Column().Style(style.Width(680)).Children(func() {
				outerEl = uikit.SettingsNoticeCard("guard-bad-wrap").Children(func() {
					ui.Row().Style(
						style.Width(style.Fill), style.Padding(8, 0), style.MinHeight(settingsRowHeight),
						style.Gap(12), style.Align(style.Center), style.Wrap(true),
					).Children(func() {
						textEl = ui.Text("Top-pinned line").Style(style.FontSize(12.5), style.LineHeight(1.45))
					})
				})
			})
		}, 720, 140)
		tt.Frame()
		outer, txR := outerEl.LayoutBounds(), textEl.LayoutBounds()
		tt.Close()

		if err := checkVerticalCentering(outer, txR, 1.0); err == nil {
			t.Errorf("expected top-pinned wrapped row without AlignContent to fail vertical centering check, got nil (outer=%v text=%v)", outer, txR)
		}
	})
}
