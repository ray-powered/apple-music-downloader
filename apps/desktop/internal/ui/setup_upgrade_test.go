package ui

import (
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/shareext"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func TestSetupUpgradeOptionalTagEditing(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	s.DismissUpgrade(client.UpgradeToolFaststartM4A)
	a, _ := newTestApp(s)
	a.Store.Upgrades.Loaded = true
	a.Store.Upgrades.Tools = []client.UpgradeTool{{
		ID: client.UpgradeToolFaststartM4A, State: client.UpgradeStateIdle,
		Probe: &client.UpgradeProbeSummary{Scanned: 4, Actionable: 4, MetadataPadding: 4},
	}}
	a.OpenReleaseWelcome(false, true)
	tt := stillTester(a.View, 1180, 760)
	defer tt.Close()
	if a.currentUpgradeStage() != upgradeStageWelcome || tt.HasText("Skip this step") {
		t.Fatalf("expected welcome stage instead of Faststart wizard: %v", tt.Texts())
	}
	if err := tt.Click("Continue"); err != nil {
		t.Fatalf("advance welcome to remote ALAC repair page: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Continue"); err != nil {
		t.Fatalf("advance remote ALAC repair page to final setup stage: %v", err)
	}
	tt.Frame()
	if tt.HasText("Faster M4A tag editing · Optional") || tt.HasText("Continue") {
		t.Fatalf("retired v2.6 tag-padding notice must not appear on 2.8 welcome step: %v", tt.Texts())
	}
	a.markReleaseWelcomeSeen()
	if !a.Settings.UpgradeDismissed(client.UpgradeToolFaststartM4A) {
		t.Fatal("completing welcome must not reset the old Faststart dismissal")
	}
	a.OpenUpgradeToolGuide(client.UpgradeToolFaststartM4A, false)
	tt.Frame()
	for _, label := range []string{"Not now", "After the first migration", "Same file size"} {
		if !tt.HasText(label) {
			t.Fatalf("missing %q: %v", label, tt.Texts())
		}
	}
	if err := tt.Click("Continue"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("File size & checksum change") || !tt.HasText("Same file size") {
		t.Fatalf("unexpected padding impact: %v", tt.Texts())
	}
}

func TestUpgradeBackgroundAndRemoteCompatibility(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	s := mode.DefaultSettings()
	s.Mode, s.LastSeenVersion = mode.Standalone, "2.5"
	a, _ := newTestApp(s)
	// In 2.5 a background run left the local dismissal unset, and the
	// backend might still be connecting when the first frame is drawn.
	a.OpenReleaseWelcome(true, true)
	if a.currentUpgradeStage() != upgradeStageWelcome {
		t.Fatal("previous wizard must not take over the welcome screen again")
	}
	a.Settings.Mode = mode.Remote
	a.Store.Upgrades.Tools = []client.UpgradeTool{{
		ID:    client.UpgradeToolFaststartM4A,
		Probe: &client.UpgradeProbeSummary{Scanned: 1, Compliant: 1},
	}}
	if a.supportsTagPadding() {
		t.Fatal("old remote backend cannot offer tag padding migration")
	}
	a.Store.Upgrades.Tools[0].SupportsTagPadding = true
	if !a.supportsTagPadding() {
		t.Fatal("capable backend should report tag padding support")
	}
}

func TestSetupUpgradeWizardSteppedFlow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	a, _ := newTestApp(s)
	a.Store.Upgrades.Loaded = true
	a.Store.Upgrades.Tools = []client.UpgradeTool{{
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
	}}

	// Single-stage Faststart pipeline: step 1 -> step 2 -> step 3.
	a.OpenUpgradeGuide(true)
	tt := stillTester(a.View, 1280, 800)
	for _, want := range []string{
		"Welcome to the new AMDL",
		"312 / 1420",
		"Previous layout",
		"After migration",
		"Continue",
		"Skip this step",
	} {
		if !tt.HasText(want) {
			t.Fatalf("step 1 missing %q in %q", want, tt.Texts())
		}
	}

	if err := tt.Click("Continue"); err != nil {
		t.Fatalf("step 1 -> 2 Continue: %v", err)
	}
	tt.Frame()
	for _, want := range []string{
		"Before you start",
		"Zero audio re-encoding",
		"File size & checksum change",
		"Original modified time kept by default",
		"Safe to cancel, minimal temp space",
		"Back",
		"Continue",
	} {
		if !tt.HasText(want) {
			t.Fatalf("step 2 missing %q in %q", want, tt.Texts())
		}
	}

	if err := tt.Click("Continue"); err != nil {
		t.Fatalf("step 2 -> 3 Continue: %v", err)
	}
	tt.Frame()
	for _, want := range []string{
		"Choose scope & start",
		"Scan scope",
		"Keep original modified date",
		"Back",
		"Upgrade 312 files",
	} {
		if !tt.HasText(want) {
			t.Fatalf("step 3 missing %q in %q", want, tt.Texts())
		}
	}

	if err := tt.Click("Back"); err != nil {
		t.Fatalf("step 3 -> 2 Back: %v", err)
	}
	tt.Frame()
	if a.su.UpgradeStep != 1 || !tt.HasText("Before you start") {
		t.Fatalf("expected step 2 after Back, step=%d texts=%q", a.su.UpgradeStep, tt.Texts())
	}

	// Running stage: background handoff + cancel.
	a.Store.Upgrades.Tools[0].State = client.UpgradeStateRunning
	a.Store.Upgrades.Tools[0].Progress = &client.UpgradeProgress{
		Phase:           "running",
		Processed:       120,
		Total:           312,
		Migrated:        120,
		CurrentItem:     "01. Hotel California.m4a",
		RateBytesPerSec: 468 << 20,
	}
	a.Sync()
	tt.Frame()
	for _, want := range []string{
		"Upgrading Library Containers",
		"120 / 312",
		"01. Hotel California.m4a",
		"Continue in background",
		"Cancel migration",
	} {
		if !tt.HasText(want) {
			t.Fatalf("running state missing %q in %q", want, tt.Texts())
		}
	}

	if err := tt.Click("Continue in background"); err != nil {
		t.Fatalf("click Continue in background: %v", err)
	}
	tt.Frame()
	if a.Screen != ScreenHome || a.upgradePipelineActive() {
		t.Fatalf("expected ScreenHome after background handoff, screen=%v active=%v", a.Screen, a.upgradePipelineActive())
	}

	// Failed state re-entry lands directly on Step 3 (Confirm & Retry).
	a.Store.Upgrades.Tools[0].State = client.UpgradeStateFailed
	a.Store.Upgrades.Tools[0].Progress = nil
	a.Store.Upgrades.Tools[0].LastError = "insufficient free disk space"
	a.OpenUpgradeGuide(false)
	tt.Frame()
	if a.su.UpgradeStep != 2 || !tt.HasText("Retry remaining 312 files") || !tt.HasText("insufficient free disk space") {
		t.Fatalf("failed reopen mismatch: step=%d texts=%q", a.su.UpgradeStep, tt.Texts())
	}

	// Done state (opened manually from Settings -> Done instead of Open AMDL).
	a.Store.Upgrades.Tools[0].State = client.UpgradeStateDone
	a.Store.Upgrades.Tools[0].LastError = ""
	a.Store.Upgrades.Tools[0].Probe.Actionable = 0
	a.Store.Upgrades.Tools[0].LastRun = &client.UpgradeRunSummary{
		Migrated:   312,
		Skipped:    1108,
		DurationMS: 42000,
	}
	a.OpenUpgradeGuide(false)
	tt.Frame()
	if !tt.HasText("Migration Complete") || !tt.HasText("312 upgraded") || !tt.HasText("Done") {
		t.Fatalf("done state mismatch: %q", tt.Texts())
	}
}

func TestSetupUpgradeMultiVersionPipeline(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	a, _ := newTestApp(s)
	a.Store.Upgrades.Loaded = true
	a.Store.Upgrades.Tools = []client.UpgradeTool{{
		ID:         client.UpgradeToolFaststartM4A,
		MinVersion: "2.5.0",
		State:      client.UpgradeStateIdle,
		Probe: &client.UpgradeProbeSummary{
			Scanned:    1420,
			Actionable: 312,
			Compliant:  1108,
		},
	}}

	legacy := &mode.LegacyWrapper{
		WrapperAddress: "http://127.0.0.1:20020",
		HasWrapperDir:  true,
		Accounts:       []mode.LegacyAccount{{ID: "1", Name: "demo@example.com"}},
	}
	a.OpenUpgradePipeline(legacy, true, true)
	tt := stillTester(a.View, 1280, 800)

	// Stage 1 (Retire Legacy Wrapper) shows quiet stage eyebrow across both stages.
	for _, want := range []string{
		"Stage 1 of 2 · Retire Legacy Wrapper",
		"AMDL · Native Engine",
		"Skip this step",
		"Continue",
	} {
		if !tt.HasText(want) {
			t.Fatalf("pipeline stage 1 step 1 missing %q in %q", want, tt.Texts())
		}
	}

	// Skipping Stage 1 advances smoothly into Stage 2 (Faststart) without exiting.
	if err := tt.Click("Skip this step"); err != nil {
		t.Fatalf("skip stage 1: %v", err)
	}
	tt.Frame()
	if a.su.UpgradeStageIdx != 1 || !tt.HasText("Stage 2 of 2 · Faststart M4A") || !tt.HasText("Faststart M4A migration") {
		t.Fatalf("expected pipeline stage 2, idx=%d texts=%q", a.su.UpgradeStageIdx, tt.Texts())
	}
}

func TestSetupUpgradeALACToFLACSteppedFlow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	a, _ := newTestApp(s)
	a.Store.Upgrades.Loaded = true
	a.Store.Upgrades.Tools = []client.UpgradeTool{
		{
			ID:         client.UpgradeToolFaststartM4A,
			MinVersion: "2.5.0",
			State:      client.UpgradeStateIdle,
			Probe:      &client.UpgradeProbeSummary{Scanned: 1420, Actionable: 0, Compliant: 1420},
		},
		{
			ID:         client.UpgradeToolALACToFLAC,
			MinVersion: "2.5.0",
			State:      client.UpgradeStateIdle,
			Options: client.UpgradeOptions{
				Scope:            client.UpgradeScopeDB,
				PreserveModTime:  client.UpgradeBoolPtr(true),
				CompressionLevel: client.UpgradeIntPtr(5),
				CoverMode:        client.UpgradeCoverModeAllJPEG,
			},
			Probe: &client.UpgradeProbeSummary{
				Scanned:         1420,
				Actionable:      588,
				Compliant:       412,
				Unsupported:     420,
				OversizedCovers: 11,
				DamagedSources:  2,
				DamagedFiles: []client.UpgradeProbeDamagedFile{
					{Path: "YOASOBI/THE BOOK 3/01. 勇者.m4a", DamagedEscapeFrames: 2, PatchedPackets: 2, SampleRate: 96000},
					{Path: "Kenshi Yonezu/LOST CORNER/03. KICK BACK.m4a", DamagedEscapeFrames: 1, Untouched: true, SampleRate: 48000},
				},
				ExistingFLAC:      1,
				ExistingFLACFiles: []string{"Ado/Kyogen/02. Odo.m4a"},
				DBPathSync:        1,
				DBPathSyncFiles:   []string{"Vaundy/strobo/04. Tokyo Flash.flac"},
				EstimatedBytes:    342 * (1 << 30) / 10,
				Scope:             client.UpgradeScopeDB,
			},
		},
	}

	a.OpenUpgradeToolGuide(client.UpgradeToolALACToFLAC, false)
	tt := stillTester(a.View, 1280, 800)
	for _, want := range []string{
		"ALAC to FLAC conversion",
		"589 / 1420",
		"11 tracks carry >16 MiB embedded PNG covers",
		"FLAC frames (MD5)",
		"Continue",
	} {
		if !tt.HasText(want) {
			t.Fatalf("flac step 1 missing %q in %q", want, tt.Texts())
		}
	}

	if err := tt.Click("Continue"); err != nil {
		t.Fatalf("flac step 1 -> 2: %v", err)
	}
	tt.Frame()
	for _, want := range []string{
		"Before you start",
		"Bit-for-bit lossless",
		"Only ALAC tracks converted",
		"16 MiB cover limit",
		"Safe & cancellable",
	} {
		if !tt.HasText(want) {
			t.Fatalf("flac step 2 missing %q in %q", want, tt.Texts())
		}
	}

	if err := tt.Click("Continue"); err != nil {
		t.Fatalf("flac step 2 -> 3: %v", err)
	}
	tt.Frame()
	for _, want := range []string{
		"Choose scope & options",
		"Scan scope",
		"Keep original modified date",
		"Embedded cover",
		"All to JPEG",
		"Oversized only",
		"Keep original",
		"Continue",
	} {
		if !tt.HasText(want) {
			t.Fatalf("flac step 3 missing %q in %q", want, tt.Texts())
		}
	}

	// Switching scope while Probe.Scope is still "db" must show Rescan instead
	// of advancing with stale DB probe results.
	a.su.UpgradeScope = client.UpgradeScopeDir
	a.Sync()
	tt.Frame()
	if !tt.HasText("Scan again") || tt.HasText("Continue") {
		t.Fatalf("expected Scan again when scope != Probe.Scope, texts=%q", tt.Texts())
	}
	a.su.UpgradeScope = client.UpgradeScopeDB
	a.Sync()
	tt.Frame()

	// U-02: switching between Ready (oversized warning), Scanning (progress bar),
	// and Ready (no oversized covers) must keep the options panel Y strictly constant.
	scopeRect := func(label string) ui.Rect {
		r, ok := tt.Find("Scan scope")
		if !ok {
			t.Fatalf("%s: missing Scan scope in %q", label, tt.Texts())
		}
		return r
	}
	baseY := scopeRect("ready-oversized").Y

	a.Store.Upgrades.Tools[1].State = client.UpgradeStateScanning
	a.Store.Upgrades.Tools[1].Progress = &client.UpgradeProgress{Phase: "scanning", Processed: 1275, Total: 1420}
	a.Sync()
	tt.Frame()
	if got := scopeRect("scanning").Y; got-baseY > 0.5 || baseY-got > 0.5 {
		t.Fatalf("SCAN SCOPE shifted vertically on Scanning: got Y=%.1f, want %.1f", got, baseY)
	}

	a.Store.Upgrades.Tools[1].State = client.UpgradeStateIdle
	a.Store.Upgrades.Tools[1].Progress = nil
	a.Store.Upgrades.Tools[1].Probe.OversizedCovers = 0
	a.Sync()
	tt.Frame()
	if got := scopeRect("ready-clean").Y; got-baseY > 0.5 || baseY-got > 0.5 {
		t.Fatalf("SCAN SCOPE shifted vertically on clean Ready: got Y=%.1f, want %.1f", got, baseY)
	}

	// Step 3 -> Step 4 (Review & convert): shows damaged files + non-strictly-lossless explanation.
	if err := tt.Click("Continue"); err != nil {
		t.Fatalf("flac step 3 -> 4: %v", err)
	}
	tt.Frame()
	for _, want := range []string{
		"Review & convert",
		"Source damaged (2)",
		"Source ALAC frames are already damaged; converted FLAC is not strictly lossless.",
		"YOASOBI/THE BOOK 3/01. 勇者.m4a",
		"2 frames · END patched",
		"Kenshi Yonezu/LOST CORNER/03. KICK BACK.m4a",
		"1 frame · untouched",
		"Convert 588 files to FLAC",
	} {
		if !tt.HasText(want) {
			t.Fatalf("flac step 4 damaged preview missing %q in %q", want, tt.Texts())
		}
	}

	// U-02: switching tabs between Source damaged, Existing .flac, and Sync DB paths
	// must keep the primary CTA Y strictly constant (0px vertical jitter).
	ctaY := func(label string) float32 {
		r, ok := tt.Find("Convert 588 files to FLAC")
		if !ok {
			t.Fatalf("%s: missing CTA in %q", label, tt.Texts())
		}
		return r.Y
	}
	baseCTAY := ctaY("tab-damaged")

	if err := tt.Click("Existing .flac (1)"); err != nil {
		t.Fatalf("click Existing .flac tab: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Ado/Kyogen/02. Odo.m4a") || !tt.HasText("Exists · skipped") {
		t.Fatalf("existing .flac tab missing file in %q", tt.Texts())
	}
	if got := ctaY("tab-existing"); got-baseCTAY > 0.5 || baseCTAY-got > 0.5 {
		t.Fatalf("CTA shifted vertically on Existing .flac tab: got Y=%.1f, want %.1f", got, baseCTAY)
	}

	if err := tt.Click("Sync DB paths (1)"); err != nil {
		t.Fatalf("click Sync DB paths tab: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Vaundy/strobo/04. Tokyo Flash.flac") || !tt.HasText("Sync DB path") {
		t.Fatalf("sync DB paths tab missing file in %q", tt.Texts())
	}
	if got := ctaY("tab-sync"); got-baseCTAY > 0.5 || baseCTAY-got > 0.5 {
		t.Fatalf("CTA shifted vertically on Sync DB paths tab: got Y=%.1f, want %.1f", got, baseCTAY)
	}

	// Hook sync-only state (Actionable=0, DBPathSync=4) must offer Sync DB paths CTA.
	a.Store.Upgrades.Tools[1].Probe.Actionable = 0
	a.Store.Upgrades.Tools[1].Probe.DamagedSources = 0
	a.Store.Upgrades.Tools[1].Probe.DamagedFiles = nil
	a.Store.Upgrades.Tools[1].Probe.ExistingFLAC = 0
	a.Store.Upgrades.Tools[1].Probe.ExistingFLACFiles = nil
	a.Store.Upgrades.Tools[1].Probe.DBPathSync = 4
	a.Sync()
	tt.Frame()
	if !tt.HasText("Sync 4 DB paths") {
		t.Fatalf("expected Sync 4 DB paths CTA in %q", tt.Texts())
	}
}

func TestSetupUpgradeReleaseWelcomeFlow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	fullTools := func() []client.UpgradeTool {
		return []client.UpgradeTool{
			{
				ID:         client.UpgradeToolFaststartM4A,
				MinVersion: "2.5.0",
				State:      client.UpgradeStateIdle,
				Options:    client.UpgradeOptions{Scope: client.UpgradeScopeDB, PreserveModTime: client.UpgradeBoolPtr(true)},
				Probe:      &client.UpgradeProbeSummary{Scanned: 1420, Actionable: 312, Compliant: 1108, Scope: client.UpgradeScopeDB},
			},
			{
				ID:         client.UpgradeToolALACToFLAC,
				MinVersion: "2.5.0",
				State:      client.UpgradeStateIdle,
				Options:    client.UpgradeOptions{Scope: client.UpgradeScopeDB, PreserveModTime: client.UpgradeBoolPtr(true), CoverMode: client.UpgradeCoverModeAllJPEG},
				Probe:      &client.UpgradeProbeSummary{Scanned: 1420, Actionable: 588, Compliant: 412, Unsupported: 420, Scope: client.UpgradeScopeDB},
			},
		}
	}

	t.Run("Faststart leads before 2.8 highlights and quick setup; FLAC stays opt-in tool button", func(t *testing.T) {
		s := mode.DefaultSettings()
		s.Mode = mode.Standalone
		s.PendingWelcomeVersion = "2.8"
		a, act := newTestApp(s)
		a.AppVersion = "v2.8.0"
		a.Store.Upgrades.Loaded = true
		a.Store.Upgrades.Tools = fullTools()

		a.OpenReleaseWelcome(true, true)
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()

		// Stage 1: Faststart M4A (recommended) leads with app icon & welcome title.
		for _, want := range []string{
			"Stage 1 of 4 · Faststart M4A",
			"Welcome to AMDL 2.8",
			"312 / 1420",
			"Skip guide",
			"Skip this step",
			"Continue",
		} {
			if !tt.HasText(want) {
				t.Fatalf("stage 1 (Faststart) missing %q in %q", want, tt.Texts())
			}
		}

		// Skipping Faststart goes directly to Stage 2: More in AMDL 2.8 (FLAC is NOT auto-expanded).
		if err := tt.Click("Skip this step"); err != nil {
			t.Fatalf("skip Faststart -> What's New: %v", err)
		}
		tt.Frame()
		for _, want := range []string{
			"Stage 2 of 4 · What's New",
			"More in AMDL 2.8",
			"Cloud Library upload & cross-region transfer",
			"Four-platform song recognition",
			"Remote v2 lossless ALAC repair",
			"Uploaded songs, personal playlists & Share",
			"Back",
			"Continue",
			"Skip guide",
		} {
			if !tt.HasText(want) {
				t.Fatalf("stage 2 (What's New) missing %q in %q", want, tt.Texts())
			}
		}

		// Continue advances to Stage 3: dedicated Remote ALAC Repair principles & limitations page.
		if err := tt.Click("Continue"); err != nil {
			t.Fatalf("What's New -> Remote ALAC Repair: %v", err)
		}
		tt.Frame()
		for _, want := range []string{
			"Stage 3 of 4 · Remote ALAC Repair",
			"How it works & limitations",
			"Challenge-response, no audio uploaded",
			"Four local checks verify the same master",
			"Matching masters & standard tail damage",
			"Still requires trusting the repair service",
			"Back",
			"Continue",
			"Skip guide",
		} {
			if !tt.HasText(want) {
				t.Fatalf("stage 3 (Remote ALAC Repair) missing %q in %q", want, tt.Texts())
			}
		}

		// Continue advances to Stage 4: Quick Setup & upgrade notes.
		if err := tt.Click("Continue"); err != nil {
			t.Fatalf("Remote ALAC Repair -> Quick Setup: %v", err)
		}
		tt.Frame()
		for _, want := range []string{
			"Stage 4 of 4 · Quick Setup",
			"Quick setup & upgrade notes",
			"Remote lossless ALAC repair (optional)",
			"Open Quality settings",
			"Database upgraded to v22 & remote rate limit",
			"Back",
			"Open AMDL",
		} {
			if !tt.HasText(want) {
				t.Fatalf("stage 4 (Quick Setup) missing %q in %q", want, tt.Texts())
			}
		}
		if tt.HasText("macOS Share Extension") {
			t.Fatalf("Share Extension toggle should stay hidden when unavailable")
		}
		if tt.HasText("Skip guide") {
			t.Fatalf("final Quick Setup page should not show redundant top-right Skip guide")
		}

		if err := tt.Click("Open AMDL"); err != nil {
			t.Fatalf("click Open AMDL: %v", err)
		}
		tt.Frame()
		if a.Screen != ScreenHome || a.upgradePipelineActive() {
			t.Fatalf("expected ScreenHome after welcome completion, screen=%v active=%v", a.Screen, a.upgradePipelineActive())
		}
		if act.applied.LastSeenVersion != "2.8" || act.applied.PendingWelcomeVersion != "" {
			t.Fatalf("expected LastSeenVersion=2.8 and cleared PendingWelcomeVersion, got %+v", act.applied)
		}
	})

	t.Run("top-right Skip guide exits the entire flow immediately and marks version seen", func(t *testing.T) {
		s := mode.DefaultSettings()
		s.Mode = mode.Standalone
		a, act := newTestApp(s)
		a.AppVersion = "v2.8.0"
		a.Store.Upgrades.Loaded = true
		a.Store.Upgrades.Tools = fullTools()

		a.OpenReleaseWelcome(true, true)
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()

		if err := tt.Click("Skip guide"); err != nil {
			t.Fatalf("click Skip guide: %v", err)
		}
		tt.Frame()
		if a.Screen != ScreenHome || a.upgradePipelineActive() {
			t.Fatalf("Skip guide should exit directly to ScreenHome, screen=%v active=%v", a.Screen, a.upgradePipelineActive())
		}
		if act.applied.LastSeenVersion != "2.8" {
			t.Fatalf("Skip guide should persist LastSeenVersion=2.8, got %+v", act.applied)
		}
	})

	t.Run("moving running Faststart to background advances to What's New instead of skipping it", func(t *testing.T) {
		s := mode.DefaultSettings()
		s.Mode = mode.Standalone
		a, act := newTestApp(s)
		a.AppVersion = "v2.8.0"
		a.Store.Upgrades.Loaded = true
		tools := fullTools()
		tools[0].State = client.UpgradeStateRunning
		tools[0].Progress = &client.UpgradeProgress{
			Phase:       "running",
			Processed:   40,
			Total:       312,
			Migrated:    40,
			CurrentItem: "01. Hotel California.m4a",
		}
		a.Store.Upgrades.Tools = tools

		a.OpenReleaseWelcome(true, true)
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()

		if !tt.HasText("Background & continue") {
			t.Fatalf("expected Background & continue when more stages follow, texts=%q", tt.Texts())
		}
		if err := tt.Click("Background & continue"); err != nil {
			t.Fatalf("click Background & continue: %v", err)
		}
		tt.Frame()
		if a.currentUpgradeStage() != upgradeStageWelcome || !tt.HasText("More in AMDL 2.8") {
			t.Fatalf("expected What's New stage after moving running Faststart to background, stage=%q texts=%q", a.currentUpgradeStage(), tt.Texts())
		}
		if err := tt.Click("Continue"); err != nil {
			t.Fatalf("click Continue on What's New: %v", err)
		}
		tt.Frame()
		if a.currentUpgradeStage() != upgradeStageALACInfo {
			t.Fatalf("expected Remote ALAC Repair page, stage=%q", a.currentUpgradeStage())
		}
		if err := tt.Click("Continue"); err != nil {
			t.Fatalf("click Continue on Remote ALAC Repair: %v", err)
		}
		tt.Frame()
		if err := tt.Click("Open AMDL"); err != nil {
			t.Fatalf("click Open AMDL: %v", err)
		}
		tt.Frame()
		if a.Screen != ScreenHome || act.applied.LastSeenVersion != "2.8" {
			t.Fatalf("expected ScreenHome and LastSeenVersion=2.8, screen=%v settings=%+v", a.Screen, act.applied)
		}
		if !act.applied.UpgradeDismissed(client.UpgradeToolFaststartM4A) {
			t.Fatal("sending a migration to the background must dismiss the old wizard")
		}
	})

	t.Run("blocking legacy wrapper leads the 4-stage pipeline before Faststart and highlights", func(t *testing.T) {
		s := mode.DefaultSettings()
		s.Mode = mode.Standalone
		a, _ := newTestApp(s)
		a.AppVersion = "v2.8.0"
		a.Store.Upgrades.Loaded = true
		a.Store.Upgrades.Tools = fullTools()
		legacy := &mode.LegacyWrapper{
			WrapperAddress: "http://127.0.0.1:20020",
			HasWrapperDir:  true,
			Accounts:       []mode.LegacyAccount{{ID: "1", Name: "demo@example.com"}},
		}

		a.OpenReleaseUpgrade(true, legacy, true, true)
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()

		// Blocking legacy cleanup must be Stage 1 of 5 and hide Skip guide until resolved.
		if !tt.HasText("Stage 1 of 5 · Retire Legacy Wrapper") || tt.HasText("Skip guide") {
			t.Fatalf("expected blocking legacy stage 1 of 5 without Skip guide, texts=%q", tt.Texts())
		}
		if err := tt.Click("Skip this step"); err != nil {
			t.Fatalf("skip legacy to faststart: %v", err)
		}
		tt.Frame()
		if a.currentUpgradeStage() != upgradeStageFaststart || !tt.HasText("Stage 2 of 5 · Faststart M4A") || !tt.HasText("Skip guide") {
			t.Fatalf("expected stage 2 Faststart with Skip guide available, stage=%q texts=%q", a.currentUpgradeStage(), tt.Texts())
		}
	})
}

func TestSetupWASMConsoleWelcomeFlow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	s := mode.DefaultSettings()
	s.Mode = mode.Remote
	s.RemoteURL = "http://127.0.0.1:18570"
	a, _ := newTestApp(s)
	a.AppVersion = "v2.6.0-beta.1"
	a.BrowserConsole = true

	var switchedClassic bool
	var seenVersion string
	a.SwitchToClassicConsole = func() { switchedClassic = true }
	a.MarkWASMWelcomeSeen = func(v string) { seenVersion = v }

	a.OpenWASMConsoleWelcome(true)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()

	for _, want := range []string{
		"Web Console",
		"Welcome to the WebAssembly Console",
		"Refined motion & fluid transitions",
		"Cross-compiled from desktop with MyGo",
		"Higher browser resource usage",
		"Switch back to classic anytime",
		"Switch to classic",
		"Open AMDL",
	} {
		if !tt.HasText(want) {
			t.Fatalf("WASM welcome missing %q in %q", want, tt.Texts())
		}
	}
	if tt.HasText("Close") || tt.HasText("Skip guide") {
		t.Fatalf("first-visit WASM welcome must not show Close or Skip guide: %q", tt.Texts())
	}

	// Returning to the classic console from the welcome screen must not mark
	// the WASM welcome as seen.
	if err := tt.Click("Switch to classic"); err != nil {
		t.Fatalf("click Switch to classic: %v", err)
	}
	if !switchedClassic || seenVersion != "" {
		t.Fatalf("switchedClassic=%v seenVersion=%q, want true and empty", switchedClassic, seenVersion)
	}

	// Entering AMDL persists the current version and navigates to ScreenHome.
	if err := tt.Click("Open AMDL"); err != nil {
		t.Fatalf("click Open AMDL: %v", err)
	}
	tt.Frame()
	if a.Screen != ScreenHome || seenVersion != "v2.6.0-beta.1" {
		t.Fatalf("screen=%v seenVersion=%q, want ScreenHome and v2.6.0-beta.1", a.Screen, seenVersion)
	}
}

func TestWelcome28QuickSetupShareExtAndQualitySettings(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	s.LastSeenVersion = "2.7"
	a, act := newTestApp(s)
	act.shareExtStatus = shareext.Status{State: shareext.StateDisabled, ExtensionID: shareext.ExtensionID}
	a.Act = applyingActions{fakeActions: act, app: a}
	a.AppVersion = "v2.8.0"

	a.OpenReleaseWelcome(false, true)
	tt := stillTester(a.View, 1280, 800)
	defer func() { tt.SetLocale(""); tt.Close() }()

	// Dynamic zh-Hans eyebrow derives version from AppVersion.
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText("阶段 1 / 3 · 2.8 新特性") || !tt.HasText("欢迎升级到 AMDL 2.8") {
		t.Fatalf("expected dynamic 2.8 zh-Hans eyebrow and title, got %q", tt.Texts())
	}
	tt.SetLocale("en")
	tt.Frame()

	// Stage 1 -> Stage 2 (Remote ALAC Repair) -> Stage 3 (Quick Setup)
	if err := tt.Click("Continue"); err != nil {
		t.Fatalf("advance to Remote ALAC Repair: %v", err)
	}
	tt.Frame()
	if a.currentUpgradeStage() != upgradeStageALACInfo || !tt.HasText("How it works & limitations") {
		t.Fatalf("expected Stage 2 Remote ALAC Repair page, stage=%q texts=%q", a.currentUpgradeStage(), tt.Texts())
	}
	if err := tt.Click("Continue"); err != nil {
		t.Fatalf("advance to Quick Setup: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Share extension") {
		t.Fatalf("expected Share Extension toggle when available: %q", tt.Texts())
	}

	// Failed Share Extension toggle rolls back state and surfaces the error inline.
	act.setShareExtFn = func(_ bool, done func(shareext.Status, string)) {
		done(act.shareExtStatus, "pluginkit unavailable")
	}
	if err := tt.Click("Share extension"); err != nil {
		t.Fatalf("toggle Share Extension (error path): %v", err)
	}
	tt.Frame()
	if act.shareExtStatus.Enabled() || !tt.HasText("pluginkit unavailable") {
		t.Fatalf("expected rollback and inline error, status=%+v texts=%q", act.shareExtStatus, tt.Texts())
	}

	// Successful toggle enables Share Extension and clears the error.
	act.setShareExtFn = nil
	if err := tt.Click("Share extension"); err != nil {
		t.Fatalf("toggle Share Extension: %v", err)
	}
	tt.Frame()
	if !act.shareExtStatus.Enabled() || tt.HasText("pluginkit unavailable") {
		t.Fatalf("expected Share Extension enabled without stale error, status=%+v texts=%q", act.shareExtStatus, tt.Texts())
	}

	// Click Open Quality settings: marks 2.8 welcome seen and navigates to quality settings.
	if err := tt.Click("Open Quality settings"); err != nil {
		t.Fatalf("click Open Quality settings: %v", err)
	}
	tt.Frame()
	if a.Screen != ScreenSettings || a.set.Page != "quality" {
		t.Fatalf("expected ScreenSettings(quality), got screen=%v page=%q", a.Screen, a.set.Page)
	}
	if act.applied == nil || act.applied.LastSeenVersion != "2.8" {
		t.Fatalf("expected LastSeenVersion=2.8 after opening Quality settings, got %+v", act.applied)
	}
}

func TestSetupUpgradeLegacyFaststartNoDuplicateCopy(t *testing.T) {
	ui.TakeTurn(t)
	legacy := &mode.LegacyWrapper{
		WrapperAddress: "http://127.0.0.1:20020", HasWrapperDir: true,
		Accounts: []mode.LegacyAccount{{ID: "1", Name: "demo@example.com"}},
	}
	for _, loc := range locales.Supported {
		t.Run(loc, func(t *testing.T) {
			setTestLocale(t, loc)
			a, _ := newTestApp(remoteSettings())
			a.Store.Upgrades.Loaded = true
			a.Store.Upgrades.Tools = []client.UpgradeTool{{
				ID: client.UpgradeToolFaststartM4A, State: client.UpgradeStateIdle,
				Probe: &client.UpgradeProbeSummary{Scanned: 1420, Actionable: 312, Compliant: 1108, EstimatedBytes: 18 << 30},
			}}
			a.OpenUpgradePipeline(legacy, true, true)
			a.advanceUpgradeStage()

			tt := stillTester(a.View, 1280, 800)
			defer func() { tt.SetLocale(""); tt.Close() }()
			tt.SetLocale(loc)
			tt.Frame()

			counts := map[string]int{}
			for _, txt := range tt.Texts() {
				counts[txt]++
			}
			title, caption := locales.UpgradeFaststartTitle(), locales.UpgradeLegacyFaststartSub()
			if counts[title] != 1 || counts[caption] != 1 {
				t.Errorf("[%s] legacy stage-2 counts title=%d caption=%d (want 1 each): %q", loc, counts[title], counts[caption], tt.Texts())
			}
			for txt, n := range counts {
				if n > 1 && utf8.RuneCountInString(txt) > 12 {
					t.Errorf("[%s] duplicate explanatory copy (%dx): %q", loc, n, txt)
				}
			}
			// Modern server control: keeps distinct title and 1-line UpgradeGuideSubtitle.
			a.Store.Upgrades.Tools[0].SupportsTagPadding = true
			a.Sync()
			tt.Frame()
			sub := locales.UpgradeGuideSubtitle()
			if r, ok := tt.Find(sub); !ok || ui.ShapeText(sub, style.FontSize(13.5), 0).Width > r.W+1.5 {
				t.Errorf("[%s] modern stage-2 subtitle missing/clipped: ok=%v bounds=%v", loc, ok, r)
			}
		})
	}
}

func TestUpgradeWizardLoadAndScanPollFailureRetry(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name       string
		toolID     string
		pollFail   bool
		wantAction string
	}{
		{"faststart_load_error", client.UpgradeToolFaststartM4A, false, locales.UpgradeStartAction(12)},
		{"flac_load_error", client.UpgradeToolALACToFLAC, false, locales.UpgradeStepNext()},
		{"scan_poll_error", client.UpgradeToolFaststartM4A, true, locales.UpgradeStartAction(5)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var phase atomic.Int32 // 0=fail/initial, 1=fail poll, 2=ready
			var scanned atomic.Bool
			var pollFailedAt atomic.Int64
			probe := &client.UpgradeProbeSummary{Scanned: 20, Actionable: 12, Compliant: 8, Scope: client.UpgradeScopeDB}
			if tc.pollFail {
				probe.Actionable = 5
			}
			a, run := demoOver(t, map[string]http.HandlerFunc{
				"GET /api/v1/system/upgrades": func(w http.ResponseWriter, _ *http.Request) {
					p := phase.Load()
					if (!tc.pollFail && p == 0) || (tc.pollFail && p == 1) {
						http.Error(w, `{"error":"upgrades failed"}`, http.StatusInternalServerError)
						pollFailedAt.CompareAndSwap(0, time.Now().UnixNano())
						return
					}
					tool := client.UpgradeTool{ID: tc.toolID, MinVersion: "2.5.0", State: client.UpgradeStateIdle}
					if p == 2 && (scanned.Load() || tc.toolID == client.UpgradeToolALACToFLAC || tc.pollFail) {
						tool.Probe = probe
					}
					testkit.Reply(w, http.StatusOK, client.UpgradeList{Tools: []client.UpgradeTool{tool}})
				},
				"POST /api/v1/system/upgrades/" + tc.toolID + "/scan": func(w http.ResponseWriter, _ *http.Request) {
					if tc.pollFail {
						phase.Store(1)
						testkit.Reply(w, http.StatusAccepted, client.UpgradeTool{ID: tc.toolID, MinVersion: "2.5.0", State: client.UpgradeStateScanning})
						return
					}
					scanned.Store(true)
					testkit.Reply(w, http.StatusOK, client.UpgradeTool{ID: tc.toolID, MinVersion: "2.5.0", State: client.UpgradeStateIdle, Probe: probe})
				},
			})
			run(func() bool { return a.Store.Loaded })
			a.OpenUpgradeToolGuide(tc.toolID, !tc.pollFail)
			tt := stillTester(a.View, 1280, 800)
			defer tt.Close()
			run(func() bool {
				tt.Frame()
				return !a.Store.Upgrades.Loading && (tc.pollFail || a.Store.Upgrades.Err != "")
			})
			tt.Frame()
			if !tc.pollFail && tt.HasText(locales.UpgradeScanningStat()) {
				t.Fatalf("step 0 still shows Scanning after load error: %q", tt.Texts())
			}
			for range 2 {
				if err := tt.Click(locales.UpgradeStepNext()); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			if tc.pollFail {
				if err := tt.Click(locales.UpgradeRescanAction()); err != nil {
					t.Fatal(err)
				}
				run(func() bool {
					tt.Frame()
					ts := pollFailedAt.Load()
					return a.Store.Upgrades.Err != "" || (ts > 0 && time.Since(time.Unix(0, ts)) > 350*time.Millisecond)
				})
				if a.Store.Upgrades.Err == "" {
					t.Fatal("scan poll error was silently swallowed")
				}
				tt.Frame()
			}
			if tt.HasText(locales.UpgradeScanningBtn()) || !tt.HasText(locales.ActionRetry()) {
				t.Fatalf("expected Retry instead of Scanning: %q", tt.Texts())
			}
			phase.Store(2)
			if err := tt.Click(locales.ActionRetry()); err != nil {
				t.Fatal(err)
			}
			run(func() bool {
				tt.Frame()
				tool := a.upgradeTool(tc.toolID)
				return !a.Store.Upgrades.Loading && !a.Store.Upgrades.Busy && tool != nil && tool.State == client.UpgradeStateIdle && tool.Probe != nil
			})
			tt.Frame()
			if !tt.HasText(tc.wantAction) {
				t.Fatalf("want CTA %q after retry, got %q", tc.wantAction, tt.Texts())
			}
		})
	}
}

func TestUpdateNotesAutoCloseAndSetupBoundaryFixes(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("updateNotes_closes_when_available_nil", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Go(ScreenQueue)
		a.Updater = &updater.Updater{
			Current:   "v2.7.0",
			State:     updater.PhaseAvailable,
			Available: &updater.Release{Version: "2.8.0", Notes: "## English\n\n### New Features\n- Item"},
		}
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()
		tt.Frame()
		_ = tt.Focus(locales.NavQueue())
		a.OpenUpdateNotes()
		tt.Frame()
		a.Updater.Available, a.Updater.State = nil, updater.PhaseUpToDate
		a.SyncUpdater()
		tt.Frame()
		if a.updateNotesOpen || a.sig.updateNotesOpen.Peek() || !tt.Focused(locales.NavQueue()) {
			t.Fatalf("updateNotes did not auto-close/restore focus: open=%v sig=%v", a.updateNotesOpen, a.sig.updateNotesOpen.Peek())
		}
		// Control: valid release opens and closes normally.
		a.Updater.Available, a.Updater.State = &updater.Release{Version: "2.8.1", Notes: "## English\n\n### Bug Fixes\n- Fix"}, updater.PhaseAvailable
		a.OpenUpdateNotes()
		tt.Frame()
		if err := tt.Click(locales.ActionClose()); err != nil || a.updateNotesOpen {
			t.Fatalf("normal Close failed: err=%v open=%v", err, a.updateNotesOpen)
		}
	})

	t.Run("legacy_step_back_clears_error", func(t *testing.T) {
		a, act := newTestApp(remoteSettings())
		act.clearLegacyFn = func(done func(string)) { done("permission denied") }
		a.OpenUpgradePipeline(&mode.LegacyWrapper{HasWrapperDir: true}, false, true)
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()
		tt.Frame()
		for _, back := range []func(){
			func() { tt.Key(0, ui.KeyEscape) },
			func() { _ = tt.Click(locales.UpgradeStepPrev()) },
		} {
			_ = tt.Click(locales.UpgradeStepNext())
			tt.Frame()
			_ = tt.Click(locales.SetupUpgradeClearAction())
			tt.Frame()
			back()
			tt.Frame()
			if a.su.UpgradeStep != 0 || a.su.UpgradeErr != "" || tt.HasText("permission denied") {
				t.Fatalf("stale error left after step back: step=%d err=%q", a.su.UpgradeStep, a.su.UpgradeErr)
			}
		}
	})

	t.Run("first_run_switch_cancels_in_flight_login", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			action string
			normal bool
		}{
			{"remote_wrapper", locales.SetupUseRemoteWrapperLink(), false},
			{"remote_server", locales.SetupUseRemoteLink(), false},
			{"finish_later", locales.SetupFinishLater(), false},
			{"normal_2fa_control", "", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				hit, canceled := make(chan struct{}, 2), make(chan struct{}, 2)
				gate := make(chan struct{})
				var rel sync.Once
				s := mode.DefaultSettings()
				s.Mode = mode.Standalone
				a, run := threadApp(t, s, testkit.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != "/api/v1/wrapper/login" {
						testkit.Reply(w, http.StatusOK, map[string]any{})
						return
					}
					_, _ = io.Copy(io.Discard, r.Body)
					hit <- struct{}{}
					select {
					case <-r.Context().Done():
						canceled <- struct{}{}
						return
					case <-gate:
					}
					testkit.Reply(w, http.StatusOK, map[string]any{"status": "needs_2fa", "login_id": "2fa-1"})
				})), nil)
				t.Cleanup(func() { rel.Do(func() { close(gate) }) })
				a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoginSupported: true}
				a.OpenFirstSetup()
				tt := stillTester(a.View, 1280, 800)
				t.Cleanup(tt.Close)
				a.su.Login.User, a.su.Login.Pass = "user@icloud.com", "secret"
				a.su.Login.UserSig.Set("user@icloud.com")
				a.su.Login.PassSig.Set("secret")
				a.Sync()
				tt.Frame()
				if err := tt.Click(locales.ActionLogIn()); err != nil {
					t.Fatal(err)
				}
				testkit.Await(t, hit)
				if tc.normal {
					rel.Do(func() { close(gate) })
					run(func() bool { tt.Frame(); return a.Store.Login.LoginID == "2fa-1" })
					return
				}
				if err := tt.Click(tc.action); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if a.Store.Login.Busy || a.Store.Login.LoginID != "" {
					t.Fatalf("login not canceled on %s: busy=%v id=%q", tc.name, a.Store.Login.Busy, a.Store.Login.LoginID)
				}
				select {
				case <-canceled:
				case <-time.After(2 * time.Second):
					t.Fatal("in-flight login HTTP request not canceled")
				}
			})
		}
	})
}

func TestUpgradeRetryLoadGuardsScreenSessionAndStage(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name  string
		inter func(t *testing.T, a *App, tt *ui.Tester)
	}{
		{
			name: "leave_wizard_to_home",
			inter: func(t *testing.T, _ *App, tt *ui.Tester) {
				if err := tt.Click(locales.UpgradeStepSkipStage()); err != nil {
					t.Fatalf("click Skip: %v", err)
				}
				tt.Frame()
			},
		},
		{
			name: "leave_and_reenter_same_stage",
			inter: func(t *testing.T, a *App, tt *ui.Tester) {
				if err := tt.Click(locales.UpgradeStepSkipStage()); err != nil {
					t.Fatalf("click Skip: %v", err)
				}
				tt.Frame()
				// Re-enter the exact same tool stage while the old retryLoad is still in flight.
				a.OpenUpgradeToolGuide(client.UpgradeToolALACToFLAC, true)
				tt.Frame()
			},
		},
		{
			name: "advance_to_different_stage",
			inter: func(t *testing.T, a *App, tt *ui.Tester) {
				a.su.UpgradeStages = []upgradePipelineStage{upgradeStageALACToFLAC, upgradeStageWelcome}
				a.su.UpgradeStageIdx = 0
				a.advanceUpgradeStage()
				tt.Frame()
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var listCalls atomic.Int32
			var scanCalls atomic.Int32
			retryStarted := make(chan struct{}, 2)
			releaseRetry := make(chan struct{})
			var releaseOnce sync.Once
			t.Cleanup(func() { releaseOnce.Do(func() { close(releaseRetry) }) })

			a, run := demoOver(t, map[string]http.HandlerFunc{
				"GET /api/v1/system/upgrades": func(w http.ResponseWriter, r *http.Request) {
					n := listCalls.Add(1)
					if n == 1 {
						http.Error(w, `{"error":"temporary failure"}`, http.StatusInternalServerError)
						return
					}
					select {
					case retryStarted <- struct{}{}:
					default:
					}
					select {
					case <-releaseRetry:
					case <-r.Context().Done():
						return
					}
					testkit.Reply(w, http.StatusOK, client.UpgradeList{
						Tools: []client.UpgradeTool{
							{ID: client.UpgradeToolALACToFLAC, MinVersion: "2.7.0", State: client.UpgradeStateIdle},
						},
					})
				},
				"POST /api/v1/system/upgrades/" + client.UpgradeToolALACToFLAC + "/scan": func(w http.ResponseWriter, _ *http.Request) {
					scanCalls.Add(1)
					testkit.Reply(w, http.StatusAccepted, client.UpgradeTool{ID: client.UpgradeToolALACToFLAC, State: client.UpgradeStateScanning})
				},
			})
			run(func() bool { return a.Store.Loaded })
			a.OpenUpgradeToolGuide(client.UpgradeToolALACToFLAC, true)
			tt := stillTester(a.View, 1280, 800)
			defer tt.Close()
			run(func() bool {
				tt.Frame()
				return !a.Store.Upgrades.Loading && a.Store.Upgrades.Err != ""
			})
			tt.Frame()

			for range 2 {
				if err := tt.Click(locales.UpgradeStepNext()); err != nil {
					t.Fatalf("advance step: %v", err)
				}
				tt.Frame()
			}
			if err := tt.Click(locales.ActionRetry()); err != nil {
				t.Fatalf("click Retry: %v", err)
			}
			testkit.Await(t, retryStarted)

			tc.inter(t, a, tt)

			releaseOnce.Do(func() { close(releaseRetry) })
			run(func() bool {
				tt.Frame()
				return !a.Store.Upgrades.Loading && a.Store.Upgrades.Loaded
			})
			tt.Frame()
			if a.Store.Upgrades.Busy || scanCalls.Load() != 0 {
				t.Fatalf("%s: stale retryLoad triggered ScanUpgrade (busy=%v scanCalls=%d), want false/0", tc.name, a.Store.Upgrades.Busy, scanCalls.Load())
			}
		})
	}
}

func TestSetupUpgradeALACRepairWizardFlow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	a, _ := newTestApp(s)
	a.Store.Upgrades.Loaded = true
	a.Store.Upgrades.Tools = []client.UpgradeTool{{
		ID:    client.UpgradeToolALACRepair,
		State: client.UpgradeStateIdle,
		Options: client.UpgradeOptions{
			Scope:           client.UpgradeScopeDB,
			PreserveModTime: client.UpgradeBoolPtr(true),
		},
		Probe: &client.UpgradeProbeSummary{
			Scanned:    12,
			Actionable: 3,
			Compliant:  9,
			Scope:      client.UpgradeScopeDB,
		},
	}}

	a.OpenUpgradeToolGuide(client.UpgradeToolALACRepair, false)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	for _, want := range []string{"ALAC lossless repair", "3 / 12", locales.UpgradeALACRepairSegBroken(), locales.UpgradeALACRepairSegVerified(), "Continue"} {
		if !tt.HasText(want) {
			t.Fatalf("step 1 missing %q in %q", want, tt.Texts())
		}
	}
	if err := tt.Click("Continue"); err != nil {
		t.Fatalf("advance to step 2: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Zero-trust local verification") || !tt.HasText("Database or folder scan") {
		t.Fatalf("step 2 missing expected facts: %q", tt.Texts())
	}
	if err := tt.Click("Continue"); err != nil {
		t.Fatalf("advance to step 3: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Database damaged records") || !tt.HasText("Selected folder") || !tt.HasText("Repair 3 tracks") {
		t.Fatalf("step 3 missing expected options/CTA: %q", tt.Texts())
	}

	// Switching to Selected folder reveals the optional folder input & passes Dir in options.
	if err := tt.Click("Selected folder"); err != nil {
		t.Fatalf("select folder scope: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Scan") {
		t.Fatalf("folder scope missing Scan trigger: %q", tt.Texts())
	}
	a.su.UpgradeDir = "/music/custom"
	opts := a.currentUpgradeOptionsFor(client.UpgradeToolALACRepair)
	if opts.Scope != client.UpgradeScopeDir || opts.Dir != "/music/custom" {
		t.Fatalf("currentUpgradeOptionsFor = %+v, want scope=dir dir=/music/custom", opts)
	}
}
