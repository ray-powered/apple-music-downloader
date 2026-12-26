package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/shareext"
	"amdl/apps/desktop/internal/ui/setupupgrade"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/outputrule"
)

// TestExplanatoryTextSingleLine enforces the UI constraint that every
// explanatory text (wizard subtitles, diagram captions, impact fact bodies,
// option descriptions, settings help lines, account notices, storage advice,
// sync guide copy, and dialog/empty-state explanations) must stay on a single
// line at standard desktop width (1280 DIP) across all 4 locales
// (en, zh-Hans, zh-Hant, ja).
func TestExplanatoryTextSingleLine(t *testing.T) {
	// Not t.Parallel(): setTestLocale mutates process-wide MYGO_LOCALE.
	ui.TakeTurn(t)

	const stdW float32 = 1280

	type fontSpec struct {
		size float32
		lh   float32
	}

	measureSingleLine := func(t *testing.T, locale string, fs fontSpec) float32 {
		t.Helper()
		sample := "Ag"
		if locales.IsCJK(locale) {
			sample = "中文"
		}
		var label ui.Element
		mtt := stillTester(func() {
			label = ui.Text(sample).Style(style.FontSize(fs.size), style.LineHeight(fs.lh))
		}, 400, 80)
		defer mtt.Close()
		mtt.SetLocale(locale)
		mtt.Frame()
		h := label.LayoutBounds().H
		if h <= 0 {
			t.Fatalf("[%s] no single-line reference for font %+v", locale, fs)
		}
		return h
	}

	for _, loc := range []string{"en", "zh-Hans", "zh-Hant", "ja"} {
		t.Run(loc, func(t *testing.T) {
			setTestLocale(t, loc)

			// Measure single-line baselines once per font spec for this locale.
			refH := map[fontSpec]float32{}
			getRef := func(size, lh float32) float32 {
				spec := fontSpec{size: size, lh: lh}
				if h, ok := refH[spec]; ok {
					return h
				}
				h := measureSingleLine(t, loc, spec)
				refH[spec] = h
				return h
			}

			assertOneLine := func(tt *ui.Tester, shapeCtx *ui.Context, where, text string, size, lh float32) {
				t.Helper()
				if text == "" {
					t.Errorf("[%s] %s: empty explanation", loc, where)
					return
				}
				r, ok := tt.Find(text)
				if !ok {
					t.Errorf("[%s] %s: text not found: %q", loc, where, text)
					return
				}
				single := getRef(size, lh)
				var nat float32
				if shapeCtx != nil {
					nat = shapeCtx.ShapeText(text, style.FontSize(size), 0).Width
				} else {
					nat = ui.ShapeText(text, style.FontSize(size), 0).Width
				}
				if r.W <= 0 || r.H <= 0 || r.H > single*1.45 || nat > r.W+1.5 {
					t.Errorf("[%s] %s: expected untruncated single line (h=%.1f ref=%.1f, w=%.1f nat=%.1f): %q", loc, where, r.H, single, r.W, nat, text)
				}
			}

			// Keep the actual screen checks above. Fixed-width notices can
			// share one layout per locale, even when their text is identical.
			type boxCase struct {
				where, text                     string
				width, size, lineHeight, single float32
				weight                          int
			}
			var boxes []boxCase
			assertOneLineInBoxWeight := func(where, text string, boxW, size, lh float32, weight int) {
				t.Helper()
				if text == "" {
					t.Errorf("[%s] %s: empty explanation", loc, where)
					return
				}
				boxes = append(boxes, boxCase{where, text, boxW, size, lh, getRef(size, lh), weight})
			}
			assertOneLineInBox := func(where, text string, boxW, size, lh float32) {
				t.Helper()
				assertOneLineInBoxWeight(where, text, boxW, size, lh, 0)
			}

			for _, msg := range []string{locales.HookCommandNeeded(), locales.HookTimeoutError()} {
				assertOneLineInBox("command editor validation", msg, 220, 12, 1.2)
			}
			assertOneLineInBox("merged hook progress", locales.HookRunCount(2), 126, 12.5, 1.2)

			// Cloud dialogs (460-580 DIP), allowing for card and notice padding.
			for _, text := range []string{
				locales.CloudDropHint(), locales.CloudScanningFiles(), locales.CloudNoAudioFound(),
				locales.CloudSkippedFiles("2"), locales.CloudBatchTruncated("200"),
				locales.CloudInvalidFile(), locales.CloudInvalidCover(), locales.CloudReadFailed(),
				locales.CloudCheckingDuplicate(), locales.CloudDuplicateSingle(), locales.CloudDuplicateAll(),
				locales.CloudDuplicatePartial("2"), locales.CloudCheckingRegion("JP"),
				locales.CloudAlacWarning(), locales.CloudNoTracks(),
			} {
				assertOneLineInBox("Cloud library", text, 420, 12.5, 1.4)
			}
			// Cloud transfer verdicts render at FontSize(13), FontWeight(550) (cloud_library.go).
			for _, text := range []string{
				locales.CloudVerdictAllCatalog("5", "JP"), locales.CloudVerdictAllUpload("JP", "5", "CN"),
				locales.CloudVerdictMixed("3", "JP", "2"), locales.CloudVerdictAlreadyUploaded("JP"),
				locales.CloudVerdictNoneAvailable("JP"), locales.CloudNoSourceAccount("CN"),
			} {
				assertOneLineInBoxWeight("Cloud library verdict", text, 420, 13, 1.4, 550)
			}
			assertOneLineInBox("Cloud delete", locales.CloudDeleteWarning(), 250, 12.5, 1.4)

			// --- 1. Upgrade Wizards (Faststart M4A & Legacy Wrapper) ---
			s := mode.DefaultSettings()
			s.Mode = mode.Standalone
			a, _ := newTestApp(s)
			a.Store.Upgrades.Loaded = true
			a.Store.Upgrades.Tools = []client.UpgradeTool{
				{
					ID:         client.UpgradeToolFaststartM4A,
					MinVersion: "2.5.0",
					State:      client.UpgradeStateIdle,
					Options: client.UpgradeOptions{
						Scope:           client.UpgradeScopeDB,
						PreserveModTime: client.UpgradeBoolPtr(true),
					},
					Probe: &client.UpgradeProbeSummary{
						Scanned:        1420,
						Actionable:     312,
						Compliant:      1108,
						EstimatedBytes: 184 * (1 << 30) / 10,
						Scope:          client.UpgradeScopeDB,
					},
				},
				{
					ID:         client.UpgradeToolALACToFLAC,
					MinVersion: "2.5.0",
					State:      client.UpgradeStateIdle,
					Options: client.UpgradeOptions{
						Scope:           client.UpgradeScopeDB,
						PreserveModTime: client.UpgradeBoolPtr(true),
						CoverMode:       client.UpgradeCoverModeAllJPEG,
					},
					Probe: &client.UpgradeProbeSummary{
						Scanned:         1420,
						Actionable:      588,
						Compliant:       412,
						Unsupported:     420,
						OversizedCovers: 11,
						DamagedSources:  2,
						DamagedFiles: []client.UpgradeProbeDamagedFile{
							{Path: "Artist/Album/01. Track.m4a", DamagedEscapeFrames: 2, PatchedPackets: 2},
						},
						ExistingFLAC:      1,
						ExistingFLACFiles: []string{"Artist/Album/02. Track.m4a"},
						DBPathSync:        1,
						DBPathSyncFiles:   []string{"Artist/Album/03. Track.flac"},
						EstimatedBytes:    342 * (1 << 30) / 10,
						Scope:             client.UpgradeScopeDB,
					},
				},
			}

			tt := stillTester(a.View, stdW, 800)
			t.Cleanup(func() {
				tt.SetLocale("")
				tt.Close()
			})
			tt.SetLocale(loc)

			// 1a. ALAC -> FLAC wizard: Steps 1, 2, 3 (Options), 4 (Review), Running, Done.
			a.OpenUpgradeToolGuide(client.UpgradeToolALACToFLAC, false)
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "flac-step1-sub", locales.UpgradeFLACSubtitle(), 13.5, 1.55)
			assertOneLine(tt, a.uiCtx(), "flac-step1-new-cap", locales.UpgradeFLACCompareNewCaption(), 12, 1.45)

			a.su.UpgradeStep = 1
			a.Sync()
			tt.Frame()
			for _, f := range setupupgrade.AlacToFLACEffectFacts() {
				assertOneLine(tt, a.uiCtx(), "flac-step2-fact:"+f.Title, f.Body, 13, 1.55)
			}

			a.su.UpgradeStep = 2
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "flac-step3-sub", locales.UpgradeFLACOptionsSub(), 13.5, 1.55)
			assertOneLine(tt, a.uiCtx(), "flac-step3-scope-db", locales.UpgradeScopeDBDesc(), 12.5, 1.45)
			assertOneLine(tt, a.uiCtx(), "flac-step3-mtime", locales.UpgradePreserveMtimeDesc(), 12.5, 1.45)
			assertOneLine(tt, a.uiCtx(), "flac-step3-cover-all-jpeg", locales.UpgradeFLACCoverModeAllJPEGDesc(), 12.5, 1.45)
			a.su.UpgradeCoverModeSig.Set(1)
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "flac-step3-cover-oversized", locales.UpgradeFLACCoverModeOversizedDesc(), 12.5, 1.45)
			a.su.UpgradeCoverModeSig.Set(2)
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "flac-step3-cover-none", locales.UpgradeFLACCoverModeNoneDesc(), 12.5, 1.45)
			a.su.UpgradeCoverModeSig.Set(0)
			tt.Frame()

			a.su.UpgradeStep = 3
			a.su.UpgradePreviewTab = flacReviewTabDamaged
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "flac-step4-sub-damaged", locales.UpgradeFLACReviewSubDamaged(), 13.5, 1.55)
			assertOneLine(tt, a.uiCtx(), "flac-step4-damaged-explain", locales.UpgradeFLACDamagedExplain(), 12, 1.4)

			a.su.UpgradePreviewTab = flacReviewTabExisting
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "flac-step4-existing-explain", locales.UpgradeFLACExistingExplain(), 12, 1.4)

			a.su.UpgradePreviewTab = flacReviewTabSync
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "flac-step4-sync-explain", locales.UpgradeFLACSyncExplain(), 12, 1.4)

			// Also verify clean-library Step 4 subtitle & confirmation body fit on 1 line.
			savedProbe := *a.Store.Upgrades.Tools[1].Probe
			a.Store.Upgrades.Tools[1].Probe.DamagedSources = 0
			a.Store.Upgrades.Tools[1].Probe.DamagedFiles = nil
			a.Store.Upgrades.Tools[1].Probe.ExistingFLAC = 0
			a.Store.Upgrades.Tools[1].Probe.ExistingFLACFiles = nil
			a.Store.Upgrades.Tools[1].Probe.DBPathSync = 0
			a.Store.Upgrades.Tools[1].Probe.DBPathSyncFiles = nil
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "flac-step4-sub-clean", locales.UpgradeFLACReviewSubClean(), 13.5, 1.55)
			assertOneLine(tt, a.uiCtx(), "flac-step4-clean-body", locales.UpgradeFLACCleanBody(), 13, 1.5)
			*a.Store.Upgrades.Tools[1].Probe = savedProbe

			a.Store.Upgrades.Tools[1].State = client.UpgradeStateRunning
			a.Store.Upgrades.Tools[1].Progress = &client.UpgradeProgress{Phase: "running", Processed: 10, Total: 588, CurrentItem: "01. Track.m4a"}
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "flac-running-sub", locales.UpgradeFLACRunningSubtitle(), 13.5, 1.55)

			a.Store.Upgrades.Tools[1].State = client.UpgradeStateDone
			a.Store.Upgrades.Tools[1].LastRun = &client.UpgradeRunSummary{Migrated: 588, DurationMS: 12000}
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "flac-done-sub", locales.UpgradeFLACDoneSubtitle(), 13.5, 1.55)

			// 1b. Faststart M4A wizard: Steps 1, 2, 3, Scanning, Running, Done.
			a.OpenUpgradeGuide(true)
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "faststart-step1-sub", locales.UpgradeGuideSubtitle(), 13.5, 1.55)
			assertOneLine(tt, a.uiCtx(), "faststart-step1-old-cap", locales.UpgradeFaststartCompareOldCaption(), 12, 1.45)
			assertOneLine(tt, a.uiCtx(), "faststart-step1-new-cap", locales.UpgradeFaststartCompareNewCaption(), 12, 1.45)

			probe := a.Store.Upgrades.Tools[0].Probe
			probe.MetadataPadding = probe.Actionable
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "tag-space-sub", locales.UpgradeTagSubtitle(), 13.5, 1.55)
			assertOneLine(tt, a.uiCtx(), "tag-space-old", locales.UpgradeTagOldCaption(), 12, 1.45)
			assertOneLine(tt, a.uiCtx(), "tag-space-new", locales.UpgradeTagNewCaption(), 12, 1.45)
			a.su.UpgradeStep = 1
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "tag-space-hash", locales.UpgradeTagHashBody(), 13, 1.55)
			probe.MetadataPadding = 0
			a.su.UpgradeStep = 0
			a.Store.Upgrades.Tools[0].State = client.UpgradeStateScanning
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "faststart-scanning-sub", locales.UpgradeGuideScanningSubtitle(), 13.5, 1.55)
			a.Store.Upgrades.Tools[0].State = client.UpgradeStateIdle

			a.su.UpgradeStep = 1
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "faststart-step2-sub", locales.UpgradeStepEffectsSub(), 13.5, 1.55)
			for _, f := range setupupgrade.FaststartEffectFacts() {
				assertOneLine(tt, a.uiCtx(), "faststart-step2-fact:"+f.Title, f.Body, 13, 1.55)
			}

			a.su.UpgradeStep = 2
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "faststart-step3-sub", locales.UpgradeStepConfirmSub(), 13.5, 1.55)
			assertOneLine(tt, a.uiCtx(), "faststart-step3-scope-db", locales.UpgradeScopeDBDesc(), 12.5, 1.45)
			assertOneLine(tt, a.uiCtx(), "faststart-step3-mtime", locales.UpgradePreserveMtimeDesc(), 12.5, 1.45)

			a.su.UpgradeScopeSig.Set(1)
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "faststart-step3-scope-dir", locales.UpgradeScopeDirDesc(), 12.5, 1.45)
			a.su.UpgradeScopeSig.Set(0)

			a.Store.Upgrades.Tools[0].State = client.UpgradeStateRunning
			a.Store.Upgrades.Tools[0].Progress = &client.UpgradeProgress{Phase: "running", Processed: 10, Total: 312, CurrentItem: "01. Track.m4a"}
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "faststart-running-sub", locales.UpgradeGuideRunningSubtitle(), 13.5, 1.55)

			a.Store.Upgrades.Tools[0].State = client.UpgradeStateDone
			a.Store.Upgrades.Tools[0].LastRun = &client.UpgradeRunSummary{Migrated: 312, DurationMS: 12000}
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "faststart-done-sub", locales.UpgradeGuideDoneSubtitle(), 13.5, 1.55)
			assertOneLineInBox("faststart-legacy-guide-sub", locales.UpgradeLegacyGuideSubtitle(), 540, 13.5, 1.55)
			assertOneLineInBox("faststart-legacy-status-sub", locales.UpgradeLegacyFaststartStatusSub("18.4 GiB"), 520, 12, 1.4)

			// 1c. Release Welcome two-stage pipeline (2.8 Highlights -> Quick Setup & Upgrade Notes).
			a.AppVersion = "v2.8.0"
			if act, ok := a.Act.(*fakeActions); ok {
				act.shareExtStatus = shareext.Status{State: shareext.StateEnabled, ExtensionID: shareext.ExtensionID}
			}
			a.Settings.DismissUpgrade(client.UpgradeToolFaststartM4A)
			a.OpenReleaseWelcome(false, true)
			tt.Frame()
			for _, f := range setupupgrade.WelcomeHighlightFacts() {
				assertOneLine(tt, a.uiCtx(), "welcome-fact:"+f.Title, f.Body, 13, 1.55)
			}

			a.advanceUpgradeStage()
			tt.Frame()
			for _, f := range setupupgrade.WelcomeALACPrincipleFacts() {
				assertOneLine(tt, a.uiCtx(), "welcome-alac-how:"+f.Title, f.Body, 13, 1.55)
			}
			for _, f := range setupupgrade.WelcomeALACLimitFacts() {
				assertOneLine(tt, a.uiCtx(), "welcome-alac-limit:"+f.Title, f.Body, 13, 1.55)
			}

			a.advanceUpgradeStage()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "welcome-alac-repair", locales.UpgradeWelcomeALACRepairBody(), 13, 1.55)
			assertOneLine(tt, a.uiCtx(), "welcome-share-ext", locales.UpgradeWelcomeShareExtBody(), 13, 1.55)
			assertOneLine(tt, a.uiCtx(), "welcome-db", locales.UpgradeWelcomeDBBody(), 13, 1.55)

			// 1d. Legacy Wrapper upgrade wizard: Steps 1, 2.
			legacy := &mode.LegacyWrapper{
				WrapperAddress: "http://127.0.0.1:20020",
				HasWrapperDir:  true,
				Accounts:       []mode.LegacyAccount{{ID: "1", Name: "demo@example.com"}},
			}
			a.OpenUpgrade(legacy)
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "legacy-step1-sub", locales.SetupUpgradeStepOverviewSub(), 13.5, 1.55)
			for _, f := range setupupgrade.LegacyOverviewFacts() {
				assertOneLine(tt, a.uiCtx(), "legacy-step1-fact:"+f.Title, f.Body, 13, 1.55)
			}

			a.su.UpgradeStep = 1
			a.Sync()
			tt.Frame()
			assertOneLine(tt, a.uiCtx(), "legacy-step2-sub", locales.SetupUpgradeStepConfirmSub(), 13.5, 1.55)
			assertOneLine(tt, a.uiCtx(), "legacy-step2-dir", locales.SetupUpgradeWrapperDirSub(), 13, 1.55)

			// 1e. First-visit Beta WASM console welcome screen.
			a.BrowserConsole = true
			a.SwitchToClassicConsole = func() {}
			a.OpenWASMConsoleWelcome(true)
			tt.Frame()
			for _, f := range setupupgrade.WasmWelcomeHighlightFacts() {
				assertOneLine(tt, a.uiCtx(), "wasm-welcome-fact:"+f.Title, f.Body, 13, 1.55)
			}
			a.BrowserConsole = false
			a.SwitchToClassicConsole = nil

			// --- 2. Settings screens (Migrations + all configField helps) ---
			sa, saAct := newTestApp(remoteSettings())
			saAct.localCreds = true
			sa.set.wrapperImport.warning = locales.MigrationWrapperExpiredHint()
			sa.Store.Server.Read = time.Now()
			sa.Store.Server.Wrapper = &client.WrapperStatus{
				Ready:    true,
				LoggedIn: true,
				Remote:   &client.RemoteWrapperStatus{Configured: true, Active: true, Ready: true, Address: "https://wrapper.example.com", Regions: []string{"jp"}},
			}
			sa.Store.Server.Accounts = []client.Account{{ID: "a1", Region: "jp"}}
			sa.Store.Upgrades.Loaded = true
			sa.Store.Upgrades.Tools = append([]client.UpgradeTool(nil), a.Store.Upgrades.Tools...)
			sa.Store.Upgrades.Tools[1].State = client.UpgradeStateIdle
			sa.Store.Config.Values = map[string]any{
				"wrapper": map[string]any{
					"enabled":                 true,
					"address":                 "https://wrapper.example.com",
					"max_requests_per_second": 5,
				},
				"catalog": map[string]any{
					"language": "",
				},
				"download": map[string]any{
					"quality_priority":           []any{"alac", "aac"},
					"lossless_format":            "flac",
					"check_integrity":            true,
					"alac_escape_repair":         "end_only",
					"alac_repair_remote_enabled": true,
					"alac_repair_remote_url":     "https://repair.example.com",
					"cover_format":               "png",
					"embed_cover":                true,
					"embed_cover_size":           "",
					"embed_cover_format":         "",
					"motion_cover_files":         []any{"square"},
					"embed_lyrics":               true,
					"downloads_dir":              "/music",
					"temp_dir":                   "/music/.tmp",
					"library_path_format":        "library/{AlbumName}/{SongNumber}",
					"playlist_path_format":       "playlists/{PlaylistName}",
					"station_path_format":        "stations/{StationName}",
				},
				"library_sync": map[string]any{
					"enabled": true,
				},
			}
			sa.GoSettings("quality")
			sa.set.flacMigratePrompt = true
			stt := stillTester(sa.View, stdW, 5600)
			t.Cleanup(func() {
				stt.SetLocale("")
				stt.Close()
			})
			stt.SetLocale(loc)
			stt.Frame()

			assertOneLine(stt, sa.uiCtx(), "settings-migrations-sub", locales.SettingsMigrationsSub(), 12.5, 1.45)
			assertOneLineInBox("settings-migrations-remote-sub", locales.SettingsMigrationsRemoteSub(), 680, 12.5, 1.45)
			assertOneLineInBox("hook-queued-exclusive-hint", locales.HookQueuedExclusiveHint(), 432, 11.5, 1.4)
			assertOneLineInBox("upgrade-faststart-empty-sub", locales.UpgradeFaststartEmptySub(), 540, 12, 1.45)
			assertOneLineInBox("upgrade-flac-empty-sub", locales.UpgradeFLACEmptySub(), 540, 12, 1.45)
			assertOneLineInBox("upgrade-alac-repair-empty-sub", locales.UpgradeALACRepairEmptySub(), 540, 12, 1.45)
			assertOneLine(stt, sa.uiCtx(), "settings-migration-wrapper-sub", locales.MigrationWrapperSub(), 12, 1.45)
			assertOneLine(stt, sa.uiCtx(), "settings-migration-wrapper-expired", locales.MigrationWrapperExpiredHint(), 12, 1.45)
			assertOneLine(stt, sa.uiCtx(), "settings-flac-conversion", locales.FieldLosslessFormatHelp(), 12, 1.45)
			assertOneLine(stt, sa.uiCtx(), "settings-flac-png-warning", locales.FieldFLACPNGWarning(), 12, 1.45)
			assertOneLine(stt, sa.uiCtx(), "settings-flac-migrate-count", locales.FieldFLACMigratePromptCount(588), 12, 1.45)

			assertOneLine(stt, sa.uiCtx(), "settings-library-intervals", locales.FieldGroupSyncHint(), 12, 1.45)
			assertOneLine(stt, sa.uiCtx(), "settings-export-logs-help", locales.SettingsExportLogsHelp(), 11.5, 1.45)
			assertOneLineInBox("settings-requires-local-account", locales.SettingsRequiresLocalAccount(), 420, 12, 1.45)
			assertOneLineInBox("settings-local-account-only", locales.FieldLocalAccountOnly(), 240, 11.5, 1.45)
			assertOneLineInBox("drm-pool-needs-license-backend", locales.DrmPoolNeedsLicenseBackend(), 700, 11.5, 1.45)
			assertOneLineInBox("player-video-preview-account", locales.PlayerVideoPreviewAccount(), 560, 12, 1.45)
			assertOneLineInBox("player-video-preview-browser", locales.PlayerVideoPreviewBrowser(), 560, 12, 1.45)
			assertOneLineInBox("player-video-preview-unavailable", locales.PlayerVideoPreviewUnavailable(), 560, 12, 1.45)

			origTools := sa.Store.Upgrades.Tools
			sa.Store.Upgrades.Tools = []client.UpgradeTool{{ID: client.UpgradeToolALACToFLAC, State: client.UpgradeStateIdle}}
			sa.Sync()
			stt.Frame()
			assertOneLine(stt, sa.uiCtx(), "settings-flac-migrate-unprobed", locales.FieldFLACMigratePrompt(), 12, 1.45)

			sa.Store.Upgrades.Tools = []client.UpgradeTool{{ID: client.UpgradeToolALACToFLAC, State: client.UpgradeStateRunning}}
			sa.Sync()
			stt.Frame()
			assertOneLine(stt, sa.uiCtx(), "settings-flac-migrate-running", locales.FieldFLACMigrateRunning(), 12, 1.45)

			sa.Store.Upgrades.Tools = origTools
			sa.Sync()
			stt.Frame()
			for i := range configFields {
				f := &configFields[i]
				if sa.fieldHidden(f) {
					continue
				}
				if help := f.Help(); help != "" {
					assertOneLine(stt, sa.uiCtx(), "settings-field-help:"+f.key, help, 12, 1.45)
				}
				if f.helpValFn != nil {
					switch f.key {
					case "download.alac_escape_repair":
						dl := sa.Store.Config.Values["download"].(map[string]any)
						prevRemote := dl["alac_repair_remote_enabled"]
						dl["alac_repair_remote_enabled"] = false
						for _, modeVal := range []string{"none", "end_only", "conceal"} {
							dl["alac_escape_repair"] = modeVal
							sa.Sync()
							stt.Frame()
							if help := f.helpValFn(modeVal); help != "" {
								assertOneLine(stt, sa.uiCtx(), "settings-field-valhelp:"+f.key+"="+modeVal, help, 12, 1.45)
							}
						}
						dl["alac_repair_remote_enabled"] = prevRemote
						sa.Sync()
						stt.Frame()
					case "download.replaygain":
						dl := sa.Store.Config.Values["download"].(map[string]any)
						for _, modeVal := range []string{"off", "track", "album"} {
							dl["replaygain"] = modeVal
							sa.Sync()
							stt.Frame()
							if help := f.helpValFn(modeVal); help != "" {
								assertOneLine(stt, sa.uiCtx(), "settings-field-valhelp:"+f.key+"="+modeVal, help, 12, 1.45)
							}
						}
					default:
						if help := f.helpValFn(sa.configVal(f.key)); help != "" {
							assertOneLine(stt, sa.uiCtx(), "settings-field-valhelp:"+f.key, help, 12, 1.45)
						}
					}
				}
			}

			// --- 3. Setup Hero Subtitles (440px = setupWidth - 16, fs 13) ---
			for name, txt := range map[string]string{
				"setup-welcome":       locales.SetupWelcomeSubtitle(),
				"setup-signin":        locales.SetupSignInSubtitle(),
				"setup-ready":         locales.SetupReadySubtitle(),
				"setup-remote":        locales.SetupRemoteSubtitle(),
				"setup-remotewrapper": locales.SetupRemoteWrapperSubtitle(),
				"setup-ready-rw":      locales.SetupReadyRemoteWrapperSubtitle(),
			} {
				assertOneLineInBox(name, txt, 440, 13, 1.5)
			}

			// --- 4. Sync Guide Dialog (428px inner, fs 12.5 / 11.5) ---
			assertOneLineInBox("sync-guide-how", locales.SyncGuideHowItWorks(), 428, 12.5, 1.45)
			assertOneLineInBox("sync-guide-master", locales.SyncGuideAlsoEnableMasterHelp(), 382, 11.5, 1.45)
			assertOneLineInBox("sync-guide-fresh", locales.SyncGuideStartFreshDesc(), 428, 12, 1.45)
			assertOneLineInBox("sync-guide-continue", locales.SyncGuideContinueOldDesc(), 428, 12, 1.45)

			// --- 5. Account Notices & Storage Advice Cards (742px / 738px, fs 12) ---
			assertOneLineInBox("remote-wrapper-paused-detail", locales.RemoteWrapperPausedDetail(), 520, 11.5, 1.45)
			assertOneLineInBox("remote-wrapper-rate-limit-help", locales.FieldWrapperRateLimitHelp(), 520, 12, 1.45)
			assertOneLineInBox("account-notice-limit", locales.AccountNoticeDeviceLimit(), 742, 12, 1.45)
			assertOneLineInBox("account-notice-login", locales.AccountNoticeNeedsLogin(), 742, 12, 1.45)
			assertOneLineInBox("account-notice-locked", locales.AccountNoticeLocked(), 742, 12, 1.45)
			for name, txt := range map[string]string{
				"account-prot-keychain":    locales.AccountProtectionKeychain(),
				"account-prot-wincred":     locales.AccountProtectionWinCred(),
				"account-prot-linux":       locales.AccountProtectionLinuxKeyring(),
				"account-prot-env":         locales.AccountProtectionEnvKey(),
				"account-prot-file":        locales.AccountProtectionFile(),
				"account-prot-unsupported": locales.AccountProtectionFileUnsupported(),
				"account-prot-canceled":    locales.AccountProtectionFileCanceled(),
				"account-prot-degraded":    locales.AccountProtectionFileDegraded(),
			} {
				assertOneLineInBox(name, txt, 720, 12.5, 1.45)
			}
			for name, txt := range map[string]string{
				"storage-same-disk":           locales.StorageSameDiskBody(),
				"storage-same-fs":             locales.StorageSameFSBody(),
				"storage-keep-network":        locales.StorageKeepNetworkTempBody(),
				"storage-keep-fast":           locales.StorageKeepFastTempBody(),
				"storage-move-dl":             locales.StorageMoveToDownloadsBody(),
				"storage-untested":            locales.StorageUntestedBody(),
				"settings-wasm-beta":          locales.SettingsWebConsoleBetaHelp(),
				"settings-webapp-wisp":        locales.WebAppWispHelp(),
				"settings-notify-web-granted": locales.SettingsNotifyWebGrantedHelp(),
				"settings-notify-web-prompt":  locales.SettingsNotifyWebPromptHelp(),
				"settings-notify-web-denied":  locales.SettingsNotifyWebDeniedHelp(),
				"settings-notify-web-insec":   locales.SettingsNotifyWebInsecureHelp(),
				"settings-notify-web-unsup":   locales.SettingsNotifyWebUnsupportedHelp(),
				"browser-files-hint":          locales.BrowserFilesHint(),
				"browser-files-zip-only":      locales.BrowserFilesZipOnly(),
				"browser-files-prompt":        locales.BrowserFilesPrompt("AMDL"),
				"browser-files-banner-body":   locales.BrowserFilesPromptBannerBody(),
			} {
				assertOneLineInBox(name, txt, 738, 12, 1.45)
			}
			// Media CDN optimizer drawer preset descriptions (inside 230px side-by-side cards, fs 11.5).
			for name, txt := range map[string]string{
				"cdn-opt-dns":     locales.CdnOptPresetDNSDesc(),
				"cdn-opt-latency": locales.CdnOptPresetLatencyDesc(),
			} {
				assertOneLineInBox(name, txt, 230, 11.5, 1.4)
			}
			for name, txt := range map[string]string{
				"cdn-opt-checking":        locales.CdnOptChecking(),
				"cdn-opt-phasevalidating": locales.CdnOptPhaseValidating(),
				"cdn-opt-validated":       locales.CdnOptValidated(),
				"cdn-opt-rejected":        locales.CdnOptRejected(),
				"cdn-opt-unavailable":     locales.CdnOptUnavailable(),
				"cdn-opt-offline":         locales.CdnOptOffline(),
				"cdn-opt-dns-changed":     locales.CdnOptDNSChanged(),
				"cdn-opt-expired":         locales.CdnOptExpired(),
				"cdn-opt-changed":         locales.CdnOptChanged(),
				"cdn-opt-restarting":      locales.CdnOptRestarting(),
				"cdn-opt-compare":         locales.CdnOptPhasePools(),
				"cdn-opt-keep":            locales.CdnOptKeep(),
				"cdn-opt-inconclusive":    locales.CdnOptInconclusive(),
				"cdn-opt-summary":         locales.CdnOptSummary(12, 36),
				"cdn-opt-rtt-only":        locales.CdnOptSummaryRTTOnly(12),
				"cdn-opt-cancel":          locales.CdnOptCancelled(),
			} {
				assertOneLineInBox(name, txt, 520, 12.5, 1.4)
			}

			// --- 6. Confirmation Dialogs, Device Sheet, Library & Artist Dialogs ---
			for name, txt := range map[string]string{
				"confirm-folder":           locales.FieldConfirmFolderBody(),
				"confirm-names":            locales.FieldConfirmNamesBody(),
				"confirm-move-temp":        locales.StorageConfirmMoveBody(),
				"account-remove":           locales.AccountRemoveBody(),
				"account-export-warning":   locales.AccountExportBody(),
				"account-import-overwrite": locales.AccountImportOverwriteBody(),
				"account-reset-locked":     locales.AccountResetLockedBody(),
				"account-sync-reset":       locales.AccountSyncResetAccountBody("demo@example.com"),
				"library-bulk-albums":      locales.LibraryBulkAlbumsNote(),
			} {
				assertOneLineInBox(name, txt, 428, 12.5, 1.45)
			}
			assertOneLineInBox("library-bulk-syncing", locales.LibraryBulkSyncingNote(), 428, 11.5, 1.45)
			assertOneLineInBox("devices-summary", locales.AccountDevicesSummary(10, 10), 508, 12.5, 1.45)
			assertOneLineInBox("devices-reauth", locales.AccountDevicesReauthRequired(), 508, 12.5, 1.45)

			for name, txt := range map[string]string{
				"queue-delete":              locales.QueueDeleteBody(),
				"queue-clear-queue":         locales.QueueClearQueueBody(),
				"queue-clear-history":       locales.QueueClearHistoryBody(),
				"download-overwrite-one":    locales.DownloadSheetOverwriteOne(),
				"download-overwrite-many":   locales.DownloadSheetOverwriteMany(12),
				"download-checking-files":   locales.DownloadSheetCheckingFiles(),
				"download-check-failed":     locales.DownloadSheetCheckFailed(),
				"download-quality-conflict": locales.DownloadSheetQualityConflict(locales.QualityDolbyAtmos()),
				"artist-confirm-excl":       locales.ArtistConfirmAllBodyExcluding(),
				"artist-confirm-all":        locales.ArtistConfirmAllBodyAll(),
				"artist-confirm-albums":     locales.ArtistConfirmAlbumsBody(),
				"artist-confirm-single":     locales.ArtistConfirmSinglesBody(),
				"artist-confirm-live":       locales.ArtistConfirmLiveBody(),
				"artist-confirm-comp":       locales.ArtistConfirmCompilationsBody(),
				"artist-confirm-appear":     locales.ArtistConfirmAppearsOnBody(),
				"artist-confirm-mv":         locales.ArtistConfirmMusicVideosBody(),
			} {
				assertOneLineInBox(name, txt, 408, 12.5, 1.45)
			}
			for name, txt := range map[string]string{
				"library-reason-disabled": locales.LibraryReasonDisabled(),
				"library-reason-notoken":  locales.LibraryReasonNoToken(),
				"library-reason-refused":  locales.LibraryReasonTokenRefused(),
				"rule-delete":             locales.RuleDeleteBody(),
				"drm-delete":              locales.DrmDeleteBody(),
				"theme-delete":            locales.SettingsThemeDeleteBody(),
				"theme-discard":           locales.SettingsThemeDiscardBody(),
			} {
				assertOneLineInBox(name, txt, 428, 12.5, 1.45)
			}
			assertOneLineInBox("rule-intro", locales.RuleSectionIntro(), 640, 12.5, 1.4)
			assertOneLineInBox("rule-local-check", locales.RuleLocalCheck(), 320, 12, 1.4)
			assertOneLineInBox("rule-valid-only", locales.RuleValidOnly(), 220, 12, 1.4)
			assertOneLineInBox("rule-no-action", locales.RuleNoAction(), 320, 12, 1.4)
			assertOneLineInBox("rule-collision", locales.RuleCollisionNote(), 460, 12, 1.4)
			assertOneLineInBox("rule-bundle-json-only", locales.RuleBundleJSONOnly(), 320, 12, 1.4)
			assertOneLineInBox("rule-bundle-edit-blocked", locales.RuleBundleEditBlocked(), 320, 12, 1.4)
			assertOneLineInBox("rule-missing-entries", locales.RuleMissingEntries("1"), 320, 12, 1.4)
			assertOneLineInBox("rule-incomplete-entry", locales.RuleIncompleteEntry("1"), 320, 12, 1.4)
			assertOneLineInBox("rule-bundle-valid-only", locales.RuleBundleValidOnly(3), 220, 12, 1.4)
			assertOneLineInBox("rule-no-change-track", locales.RulePreviewNoChangeTrack(), 320, 12, 1.4)

			// --- 7. Settings -> Appearance Command-Line Tool Copy ---
			for name, txt := range map[string]string{
				"cli-not-installed": locales.SettingsCLINotInstalled(),
				"cli-installed":     locales.SettingsCLIInstalled("/usr/local/bin/amdl"),
				"cli-needs-path":    locales.SettingsCLINeedsPath("~/.local/bin"),
				"cli-shadowed":      locales.SettingsCLIShadowed("/opt/homebrew/bin/amdl"),
				"cli-conflict":      locales.SettingsCLIConflict("/usr/local/bin/amdl"),
				"cli-translocated":  locales.SettingsCLITranslocated(),
				"cli-missing-stub":  locales.SettingsCLIMissingStub(),
			} {
				assertOneLineInBox(name, txt, 580, 12, 1.45)
			}

			// --- 8. Settings -> Server Portable Config Copy ---
			// Inside a ~680px settings card minus two side-by-side plain buttons,
			// the left text column has at least ~430px across all 4 locales.
			for name, txt := range map[string]string{
				"portable-config-help":         locales.SettingsPortableConfigHelp(),
				"portable-config-exported":     locales.SettingsConfigExported("amdl-config.json"),
				"portable-config-imported":     locales.SettingsConfigImported(12),
				"portable-config-imp-skipped":  locales.SettingsConfigImportedSkipped(6, 2),
				"portable-config-only-skipped": locales.SettingsConfigImportedOnlySkipped(2),
				"portable-config-unchanged":    locales.SettingsConfigImportedUnchanged(),
			} {
				assertOneLineInBox(name, txt, 430, 12, 1.45)
			}

			// --- 9. Player Slow-Connection Notice & Playback Settings Help ---
			assertOneLineInBox("player-slow-mini", locales.PlayerSlowConnection(), 148, 11.5, 1.5)
			assertOneLineInBoxWeight("player-slow-deck", locales.PlayerSlowBuffering(), 240, 12.5, 1.4, 500)
			assertOneLineInBox("player-lyric-size-help", locales.PlayerLyricSizeHelp(), 430, 12, 1.45)
			assertOneLineInBox("player-lyric-size-hint", locales.PlayerLyricSizeHint(), 640, 12, 1.45)
			assertOneLineInBox("player-notch-show-help", locales.PlayerNotchShowHelp(), 640, 12, 1.45)
			assertOneLineInBox("player-notch-activity-help", locales.PlayerNotchActivityHelp(), 620, 12, 1.45)
			assertOneLineInBox("player-notch-virtual-help", locales.PlayerNotchVirtualHelp(), 620, 12, 1.45)
			assertOneLineInBox("player-notch-greet-hint", locales.PlayerNotchGreetHint(), 240, 11.5, 1.4)
			assertOneLineInBox("player-notch-greet-top-hint", locales.PlayerNotchGreetTopHint(), 240, 11.5, 1.4)

			// --- 10. Structured Update Notices & Release Notes Dialog Banners ---
			// Inside the 640 DIP release notes dialog (640 - 40 pad - 24 banner pad - 25 icon+gap = 551 DIP).
			for name, txt := range map[string]string{
				"updates-breaking-banner-paused": locales.UpdatesBreakingBannerAutoPaused(),
				"updates-breaking-banner":        locales.UpdatesBreakingBanner(),
				"updates-manual-banner-paused":   locales.UpdatesManualInstallBannerAutoPaused(),
				"updates-notes-empty":            locales.UpdatesNotesEmpty(),
			} {
				assertOneLineInBox(name, txt, 550, 12.5, 1.45)
			}
			// Settings -> Updates status line (~430 DIP left of buttons on 1280 DIP desktop).
			for name, txt := range map[string]string{
				"updates-avail-breaking":        locales.UpdatesAvailableBreaking("3.0.0"),
				"updates-avail-breaking-paused": locales.UpdatesAvailableBreakingAutoPaused("3.0.0"),
				"updates-avail-important":       locales.UpdatesAvailableImportant("2.8.0"),
			} {
				assertOneLineInBox(name, txt, 430, 12, 1.4)
			}

			// --- 11. Remote ALAC Repair Settings & Migration Guide Copy ---
			for name, txt := range map[string]string{
				"alac-repair-remote-hint":   locales.FieldALACEscapeRepairHelpRemote(),
				"alac-repair-url-help":      locales.FieldALACRepairRemoteURLHelp(),
				"alac-repair-token-help":    locales.FieldALACRepairRemoteTokenHelp(),
				"alac-repair-fallback-help": locales.FieldALACRepairFallbackHelp(),
				"alac-repair-mark-rep":      locales.FieldALACRepairMarkHelpRepaired(),
				"alac-repair-mark-clear":    locales.FieldALACRepairMarkHelpClear(),
				"alac-repair-prompt-body":   locales.SettingsALACRepairPrompt(),
				"alac-repair-running":       locales.SettingsALACRepairRunning(),
				"alac-repair-found":         locales.SettingsALACRepairFound("3"),
				"alac-repair-mig-sub":       locales.SettingsALACRepairSub(),
				"alac-repair-success":       locales.AlacRepairSuccess("2"),
				"alac-repair-no-match":      locales.AlacRepairNoMatch(),
				"alac-repair-starting":      locales.AlacRepairStarting(),
				"alac-repair-failed":        locales.AlacRepairFailed("2"),
				"alac-repair-partial":       locales.AlacRepairPartialFailed("1", "2"),
				"alac-repair-guide-sub":     locales.UpgradeALACRepairSubtitle(),
				"alac-repair-guide-cap":     locales.UpgradeALACRepairCompareCaption(),
				"alac-repair-guide-run":     locales.UpgradeALACRepairRunningSubtitle(),
				"alac-repair-guide-done":    locales.UpgradeALACRepairDoneSubtitle(),
				"alac-repair-scope-db":      locales.UpgradeALACRepairScopeDBDesc(),
				"alac-repair-scope-dir":     locales.UpgradeALACRepairScopeDirDesc(),
				"alac-repair-not-scanned":   locales.UpgradeALACRepairNotScannedSub(),
				"alac-repair-all-clean":     locales.UpgradeALACRepairAllCleanSub("120"),
			} {
				assertOneLineInBox(name, txt, 540, 12, 1.45)
			}
			for _, f := range setupupgrade.AlacRepairEffectFacts() {
				assertOneLineInBox("alac-repair-fact:"+f.Title, f.Body, 540, 13, 1.55)
			}

			// --- 12. Real Hook & Rule Editor Concurrent Conflict Banners (1280 DIP) ---
			for _, kind := range []string{"changed", "deleted"} {
				hs := mode.DefaultSettings()
				hs.Mode = mode.Standalone
				ha, _ := newTestApp(hs)
				ha.Screen = ScreenSettings
				ha.Store.Conn.Phase = client.Live
				ha.Store.Server.Read = time.Now()
				ha.Store.Server.Health = &client.Health{Status: "ok"}
				ha.Store.Server.HookPresets = []client.HookPreset{{ID: "ntfy", Name: "ntfy", Kind: "notify"}}
				origHook := client.HookEntry{Name: "ntfy-1", Type: "webhook", Preset: "ntfy", Enabled: true, Events: []string{"job_finished"}}
				ha.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{origHook}}
				var hCtx *ui.Context
				htt := stillTester(func() {
					hCtx = ui.Current()
					ha.View()
				}, stdW, 840)
				htt.SetLocale(loc)
				htt.Frame()
				ha.openHookSheet(&origHook, "")
				htt.Frame()
				if kind == "changed" {
					mod := origHook
					mod.Events = []string{"job_finished", "job_failed"}
					ha.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{mod}}
				} else {
					ha.Store.Server.Hooks = &client.Hooks{Enabled: true}
				}
				bumpSignal(ha.sig.revHooks)
				ha.Sync()
				htt.Frame()
				wantMsg := locales.EditorConflictChanged()
				if kind == "deleted" {
					wantMsg = locales.EditorConflictDeleted()
				}
				assertOneLine(htt, hCtx, "hook-conflict-banner("+kind+")", wantMsg, 12.5, 1.4)
				htt.Close()
			}
			for _, kind := range []string{"changed", "deleted"} {
				hs := mode.DefaultSettings()
				hs.Mode = mode.Standalone
				ha, _ := newTestApp(hs)
				ha.Screen = ScreenSettings
				ha.Store.Conn.Phase = client.Live
				ha.Store.Server.Read = time.Now()
				ha.Store.Server.Health = &client.Health{Status: "ok"}
				origRule := client.Rule{
					ID: "r1", Name: "Title", Enabled: true, Match: "all",
					Actions: []outputrule.Action{{Processor: outputrule.ProcessorJoin, Params: map[string]string{"separator": ", ", "apply_to": "both"}}},
				}
				ha.Store.Server.Rules = &client.Rules{Rules: []client.Rule{origRule}}
				var hCtx *ui.Context
				htt := stillTester(func() {
					hCtx = ui.Current()
					ha.View()
				}, stdW, 840)
				htt.SetLocale(loc)
				htt.Frame()
				ha.openRuleSheet(&origRule, "")
				htt.Frame()
				if kind == "changed" {
					mod := origRule.Clone()
					mod.Name = "After"
					ha.Store.Server.Rules = &client.Rules{Rules: []client.Rule{mod}}
				} else {
					ha.Store.Server.Rules = &client.Rules{}
				}
				bumpSignal(ha.sig.revRules)
				ha.Sync()
				htt.Frame()
				wantMsg := locales.EditorConflictChanged()
				if kind == "deleted" {
					wantMsg = locales.EditorConflictDeleted()
				}
				assertOneLine(htt, hCtx, "rule-conflict-banner("+kind+")", wantMsg, 12.5, 1.4)
				htt.Close()
			}
			assertOneLineInBox("hooks-master-disabled-notice", locales.HookMasterDisabledNotice(), 600, 12.5, 1.4)

			var maxWidth float32
			for _, b := range boxes {
				maxWidth = max(maxWidth, b.width)
			}
			labels := make([]ui.Element, len(boxes))
			var btCtx *ui.Context
			bt := stillTester(func() {
				btCtx = ui.Current()
				ui.Column().Children(func() {
					for i, b := range boxes {
						ui.Box().Style(style.Width(b.width), style.Shrink(0)).Children(func() {
							attrs := []style.Attr{style.Width(style.Fill), style.FontSize(b.size), style.LineHeight(b.lineHeight)}
							if b.weight > 0 {
								attrs = append(attrs, style.FontWeight(b.weight))
							}
							labels[i] = ui.Text(b.text).Style(attrs...)
						})
					}
				})
			}, maxWidth+40, float32(len(boxes))*64)
			defer bt.Close()
			bt.SetLocale(loc)
			bt.Frame()
			for i, b := range boxes {
				// Find(text) would always return the first occurrence, hiding
				// a wrap when the same notice appears at a narrower width.
				bounds := labels[i].LayoutBounds()
				single := b.single
				shapeAttr := style.FontSize(b.size)
				if b.weight > 0 {
					shapeAttr = style.Of(shapeAttr, style.FontWeight(b.weight))
				}
				nat := btCtx.ShapeText(b.text, shapeAttr, 0).Width
				if bounds.W != b.width || bounds.H <= 0 || bounds.H > single*1.45 || nat > b.width+1.5 {
					t.Errorf("[%s] %s: got %.1fx%.1f (nat=%.1f), want untruncated single line in %.1f DIP (reference height %.1f): %q", loc, b.where, bounds.W, bounds.H, nat, b.width, single, b.text)
				}
			}
		})
	}
}
