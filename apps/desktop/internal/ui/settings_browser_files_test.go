package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

func TestBrowserFilesReplacePathsAndFollowPermissions(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(mode.Settings{Mode: mode.Standalone})
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{"download": map[string]any{
		"downloads_dir": "/amdl/music", "temp_dir": "/amdl/temp",
	}}
	state := BrowserFileStatus{Supported: true, State: "none"}
	var update func(BrowserFileStatus)
	var picks, resumes, watches int
	a.BrowserFiles = &BrowserFiles{
		Watch: func(change func(BrowserFileStatus)) (BrowserFileStatus, func()) {
			watches++
			update = change
			return state, func() { watches-- }
		},
		Pick: func(done func(error)) {
			picks++
			if picks > 1 {
				done(errors.New("permission denied"))
				return
			}
			done(nil)
		},
		Resume: func(done func(error)) { resumes++; done(nil) },
	}
	a.GoSettings("files")
	tt := stillTester(a.View, 1280, 1200)
	defer tt.Close()
	tt.Frame()
	if watches != 1 || tt.HasText(locales.FieldDownloadsDirLabel()) || tt.HasText(locales.FieldTempDirLabel()) ||
		tt.HasText(locales.FieldOverwriteLabel()) || !tt.HasText(locales.FieldLibraryPathLabel()) {
		t.Fatalf("unexpected files section (%d subscriptions): %q", watches, tt.Texts())
	}
	anchor, _ := tt.Find(locales.BrowserFilesTitle())
	push := func() {
		t.Helper()
		update(state)
		tt.Frame()
		if after, ok := tt.Find(locales.BrowserFilesTitle()); !ok || after != anchor || watches != 1 {
			t.Fatalf("state %+v moved sibling %v -> %v or remounted (%d watches)", state, anchor, after, watches)
		}
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if tt.HasText(locales.BrowserFilesZip()) {
		t.Fatal("ZIP delivery should not need a settings action")
	}
	click(locales.BrowserFilesChoose())
	if picks != 1 || !tt.HasText(locales.BrowserFilesHint()) {
		t.Fatal("cancel changed the directory state")
	}
	state.State, state.Name, state.Count = "prompt", "testdemo", 1
	push()
	click(locales.BrowserFilesResume())
	if resumes != 1 || tt.HasText(locales.FieldOverwriteLabel()) || !tt.HasText(locales.FieldConfirmFolderVerb()) {
		t.Fatal("a pending grant must allow resume and replacement without overwrite")
	}
	state.State, state.Pending = "granted", 1
	push()
	if !tt.HasText(locales.BrowserFilesWriting(state.Name)) || !tt.HasText(locales.FieldOverwriteLabel()) {
		t.Fatal("unexpected pending write state")
	}
	state.Pending, state.MirrorError = 0, "permission lost"
	push()
	if !tt.HasText(locales.BrowserFilesWriteFailed(state.Name)) {
		t.Fatal("write failure hidden")
	}
	click(locales.FieldConfirmFolderVerb())
	if picks != 2 || !tt.HasText(locales.BrowserFilesFailed()) {
		t.Fatal("folder replacement error hidden")
	}
	a.Go(ScreenQueue)
	tt.Frame()
	if watches != 1 {
		t.Fatalf("expected single shared window subscription after leaving Settings: %d", watches)
	}
	state = BrowserFileStatus{State: "unsupported", Count: 1}
	update(state)
	a.GoSettings("files")
	tt.Frame()
	if watches != 1 || !tt.HasText(locales.BrowserFilesFailed()) {
		t.Fatal("reopening Settings lost the picker error")
	}
	if tt.HasText(locales.FieldOverwriteLabel()) || tt.HasText(locales.BrowserFilesChoose()) || tt.HasText(locales.BrowserFilesZip()) {
		t.Fatal("ZIP-only host showed folder controls or manual export")
	}
	tt.Close()
	if watches != 0 {
		t.Fatalf("subscriptions after closing window: %d", watches)
	}
}

func TestBrowserFilesOverwriteGlidesWithFolder(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(mode.Settings{Mode: mode.Standalone})
	a.PageMotion = true
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{"download": map[string]any{"overwrite_existing": false}}
	var notify func(BrowserFileStatus)
	a.BrowserFiles = &BrowserFiles{
		Watch: func(push func(BrowserFileStatus)) (BrowserFileStatus, func()) {
			notify = push
			return BrowserFileStatus{Supported: true, State: "none"}, func() {}
		},
		Forget: func(done func(error)) {
			notify(BrowserFileStatus{Supported: true, State: "none"})
			done(nil)
		},
	}
	a.GoSettings("files")
	tt := ui.NewTester(a.View, 1280, 1000)
	defer tt.Close()
	for range 25 {
		tt.Frame()
	}
	gap := func() float32 {
		return mustFindY(t, tt, locales.FieldLibraryPathLabel()) - mustFindY(t, tt, locales.BrowserFilesTitle())
	}
	rest := gap()
	notify(BrowserFileStatus{Supported: true, State: "granted", Name: "music"})
	tt.Frame()
	tt.Advance(64 * time.Millisecond)
	mid := gap()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	expanded := gap()
	if mid <= rest+1 || mid >= expanded-1 {
		t.Fatalf("overwrite row snapped in: %.1f -> %.1f -> %.1f", rest, mid, expanded)
	}
	if err := tt.Click(locales.BrowserFilesForget()); err != nil {
		t.Fatal(err)
	}
	assertSmoothGlideFn(t, tt, gap, expanded, rest, "forget folder")
	if tt.HasText(locales.FieldOverwriteLabel()) || !tt.HasText(locales.BrowserFilesChoose()) {
		t.Fatal("forgetting a directory did not restore ZIP mode")
	}
}

func TestBrowserFilesKeepNativeAndRemotePathEditors(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, console := range []bool{false, true} {
		settings := mode.Settings{Mode: mode.Standalone}
		if console {
			settings = remoteSettings()
		}
		a, _ := newTestApp(settings)
		a.BrowserConsole = console
		a.Store.Server.Read = time.Now()
		a.Store.Config.Values = map[string]any{"download": map[string]any{
			"downloads_dir": "/shared/music", "temp_dir": "/scratch",
		}}
		a.GoSettings("files")
		tt := stillTester(a.View, 1280, 1200)
		tt.Frame()
		if !tt.HasText(locales.FieldDownloadsDirLabel()) || !tt.HasText(locales.FieldTempDirLabel()) ||
			tt.HasText(locales.BrowserFilesTitle()) {
			t.Errorf("console=%v: missing host paths or unexpected browser picker", console)
		}
		tt.Close()
	}
}

func TestBrowserFileActionsFitNarrowSettings(t *testing.T) {
	ui.TakeTurn(t) // setTestLocale changes MYGO_LOCALE.
	for _, loc := range []string{"en", "zh-Hans", "zh-Hant", "ja"} {
		t.Run(loc, func(t *testing.T) {
			setTestLocale(t, loc)
			a, _ := newTestApp(mode.Settings{Mode: mode.Standalone})
			files := &BrowserFiles{
				Watch: func(func(BrowserFileStatus)) (BrowserFileStatus, func()) {
					return BrowserFileStatus{Supported: true, State: "prompt", Name: strings.Repeat("music", 60), Count: 1000}, func() {}
				},
			}
			tt := stillTester(func() {
				ui.Column().Style(style.Width(320)).Children(func() {
					uikit.SettingsGroup("files", func() { a.browserFilesRow(files) })
				})
			}, 320, 160)
			defer tt.Close()
			defer tt.SetLocale("")
			tt.SetLocale(loc)
			tt.Frame()
			left := float32(padCard)
			for _, label := range []string{locales.BrowserFilesForget(), locales.FieldConfirmFolderVerb(), locales.BrowserFilesResume()} {
				r, ok := tt.Find(label)
				if !ok || r.X < left || r.X+r.W > 320-padCard {
					t.Fatalf("button %q missing, overlapping or clipped: %+v; left=%.1f", label, r, left)
				}
				left = r.X + r.W
			}
		})
	}
}

func TestBrowserFilesPromptBannerAndMobileUtilityRecovery(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(mode.Settings{Mode: mode.Standalone})
	a.Store.Server.Read = time.Now()
	state := BrowserFileStatus{Supported: true, State: "prompt", Name: "AMDL"}
	var push func(BrowserFileStatus)
	var resumes int
	a.BrowserFiles = &BrowserFiles{
		Watch: func(change func(BrowserFileStatus)) (BrowserFileStatus, func()) {
			push = change
			return state, func() {}
		},
		Resume: func(done func(error)) {
			resumes++
			state.State = "granted"
			push(state)
			done(nil)
		},
	}

	// 1. Phone Queue shows 1-tap re-authorize banner; dismissing hides it until
	// permissions leave and re-enter "prompt" (e.g. background revocation).
	a.Go(ScreenQueue)
	tt := stillTester(a.View, 390, 844)
	defer tt.Close()
	tt.Frame()
	wantTitle := locales.BrowserFilesPromptBannerTitle("AMDL")
	if !tt.HasText(wantTitle) || !tt.HasText(locales.BrowserFilesResume()) {
		t.Fatalf("expected queue prompt banner on phone: %q", tt.Texts())
	}
	if err := tt.Click(locales.ActionClose()); err != nil {
		t.Fatalf("dismiss queue prompt banner: %v", err)
	}
	tt.Frame()
	if tt.HasText(wantTitle) {
		t.Fatalf("prompt banner remained visible after dismiss: %q", tt.Texts())
	}
	state.State = "granted"
	push(state)
	tt.Frame()
	state.State = "prompt"
	push(state)
	tt.Frame()
	if !tt.HasText(wantTitle) {
		t.Fatalf("prompt banner did not reappear after new prompt cycle: %q", tt.Texts())
	}

	// 2. Mobile Settings index surfaces a 1-tap recovery row and warns on "files".
	a.GoSettings("")
	tt.Frame()
	if !tt.HasText(wantTitle) {
		t.Fatalf("expected mobile settings recovery row: %q", tt.Texts())
	}
	if ic, _ := a.navMark("files"); ic != icWarn {
		t.Fatalf("navMark(files) = %v, want icWarn during prompt", ic)
	}
	if err := tt.Click(wantTitle); err != nil {
		t.Fatalf("tap mobile settings recovery row: %v", err)
	}
	tt.Frame()
	if resumes != 1 {
		t.Fatalf("resumes = %d, want 1", resumes)
	}
	if tt.HasText(wantTitle) {
		t.Fatalf("mobile settings recovery row stayed visible after grant: %q", tt.Texts())
	}
	if ic, _ := a.navMark("files"); ic != nil {
		t.Fatalf("navMark(files) = %v, want nil after grant", ic)
	}

	// 3. MirrorError surfaces icCross on "files".
	state.MirrorError = "NotAllowedError"
	push(state)
	tt.Frame()
	if ic, _ := a.navMark("files"); ic != icCross {
		t.Fatalf("navMark(files) = %v, want icCross on mirror error", ic)
	}
}
