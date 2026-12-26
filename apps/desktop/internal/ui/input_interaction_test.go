package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func hoverClickCursor(t *testing.T, tt *ui.Tester, name string, pt ui.Point, want style.CursorShape) {
	t.Helper()
	tt.MoveTo(pt)
	tt.Frame()
	if got := tt.Cursor(); got != want {
		t.Errorf("%s hover (%.1f,%.1f): cursor=%v, want %v", name, pt.X, pt.Y, got, want)
	}
	tt.ClickAt(pt)
	tt.Frame()
}

func assertFocusFrameInView(t *testing.T, label string, scrollR, frameR ui.Rect) {
	t.Helper()
	const reach, eps = dialogFocusRingBleed, 0.5
	if frameR.W <= 0 || frameR.H <= 0 ||
		frameR.Y-reach < scrollR.Y-eps || frameR.Y+frameR.H+reach > scrollR.Y+scrollR.H+eps ||
		frameR.X-reach < scrollR.X-eps || frameR.X+frameR.W+reach > scrollR.X+scrollR.W+eps {
		t.Errorf("%s: frame+ring clipped: frame=%+v scroll=%+v", label, frameR, scrollR)
	}
}

func tabUntil(t *testing.T, tt *ui.Tester, label string, mods ui.Modifiers, limit int, ok func() bool) {
	t.Helper()
	for range limit {
		tt.Key(mods, ui.KeyTab)
		if ok() {
			return
		}
	}
	t.Fatalf("%s: Tab did not reach target", label)
}

func accessScrollAndLastTF(tt *ui.Tester) (scr, tfRaw ui.Rect, focused, ok bool) {
	var hasScr, hasTF bool
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleScroll && !hasScr {
			scr, hasScr = info.Bounds, true
		}
		if info.Role == ui.RoleTextField {
			tfRaw = info.UnclippedBounds
			focused, hasTF = info.Focused, true
		}
	}
	return scr, tfRaw, focused, hasScr && hasTF
}

func newInputFixtureApp(screen Screen) *App {
	a, _ := newTestApp(remoteSettings())
	a.Theme, a.Screen, a.Store.Conn.Phase = "dark", screen, client.Live
	a.Store.Server.Read, a.Store.Server.Accounts = time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC), cloudRedesignAccounts()
	a.Store.Server.Wrapper = &client.WrapperStatus{
		Ready:  true,
		Remote: &client.RemoteWrapperStatus{Configured: true, Active: true, Ready: true, Limits: &client.RemoteLimits{MaxRequestsPerSecond: 10}},
	}
	a.Store.Server.HookPresets = []client.HookPreset{{
		ID: "wh", Name: "Webhook", Kind: "download",
		Fields: []client.HookField{{Key: "url", Label: "URL"}, {Key: "tok", Label: "Token", Secret: true}, {Key: "body", Label: "Body", Multiline: true}},
	}}
	a.Store.Config.Values = map[string]any{
		"wrapper":  map[string]any{"address": "https://wrapper.example.com", "max_requests_per_second": 4},
		"download": map[string]any{"radio_duration_seconds": 300, "max_running_jobs": 4, "max_parallel_downloads": 8, "max_attempts": 3, "give_up_after_runs": 5},
		"catalog":  map[string]any{"max_parallel_requests": 8},
	}
	a.ensureSignals()
	return a
}

func TestInputHitSelectionModesScrollWheelAndTouch(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, vp := range []struct {
		name        string
		w, h, tallH float32
	}{{"desktop", 960, 260, 38}, {"phone", 360, 260, 40}} {
		t.Run(vp.name, func(t *testing.T) {
			vPlain, vUnit, vSecret, vRO, vBot := ui.NewSignal("abcdef"), ui.NewSignal("42"), ui.NewSignal("tok"), ui.NewSignal("locked"), ui.NewSignal("tail")
			shown, scrollSt := ui.NewSignal(false), ui.NewScrollState()
			var sc, bPlain, bUnit, bSecret, bRO, bBot, blur ui.Element
			var iPlain, iUnit, iSecret, iRO, iBot *ui.TextInputElement

			tt := stillTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16), style.Gap(8)).Children(func() {
					blur = button(buttonPlain, "Blur", nil).Key("hit-blur")
					sc = dialogScroll("hit-scroll", style.Grow(1), style.MinHeight(0)).TrackScroll(scrollSt).Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
							bPlain, iPlain = fieldBox("hit-plain", vPlain, "Plain", false)
							bPlain.Style(style.Grow(0), style.Height(vp.tallH), style.Width(style.Fill))
							bUnit, iUnit = uikit.FieldBoxUnit("hit-unit", vUnit, "Unit", true, "req/s")
							bUnit.Style(style.Grow(0), style.Width(style.Fill))
							bSecret, iSecret = uikit.FieldBoxSecret("hit-secret", vSecret, shown, "Secret", true)
							bSecret.Style(style.Grow(0), style.Width(style.Fill))
							bRO, iRO = fieldBox("hit-ro", vRO, "ReadOnly", false)
							bRO.Style(style.Grow(0), style.Width(style.Fill))
							iRO.ReadOnly(true)
							bBot, iBot = fieldBox("hit-bot", vBot, "Bottom", false)
							bBot.Style(style.Grow(0), style.Width(style.Fill))
						})
					})
				})
			}, vp.w, vp.h)
			defer tt.Close()
			tt.Frame()
			tt.Frame()

			// Border/padding hit + CursorText, caret X placement, cross-band drag, IME commit.
			pb := bPlain.Bounds()
			for _, pt := range []ui.Point{
				{X: pb.X + pb.W/2, Y: pb.Y + 0.5}, {X: pb.X + pb.W/2, Y: pb.Y + 4},
				{X: pb.X + pb.W/2, Y: pb.Y + pb.H - 4}, {X: pb.X + 4, Y: pb.Center().Y}, {X: pb.X + pb.W - 14, Y: pb.Center().Y},
			} {
				tt.ClickAt(blur.Bounds().Center())
				hoverClickCursor(t, tt, "plain", pt, style.CursorText)
				if !iPlain.Focused() {
					t.Errorf("plain click (%.1f,%.1f) failed to focus", pt.X, pt.Y)
				}
			}
			tt.ClickAt(ui.Point{X: pb.X + 4, Y: pb.Y + 4})
			if a, b := iPlain.TextSelection(); a != 0 || b != 0 {
				t.Errorf("left-pad caret=(%d,%d), want (0,0)", a, b)
			}
			midX := pb.X + 1 + fieldPadX + ui.ShapeText("abc", style.FontSize(13), 0).Width
			tt.ClickAt(ui.Point{X: midX, Y: pb.Y + 4})
			if a, b := iPlain.TextSelection(); a != b || a <= 0 || a >= 6 {
				t.Errorf("interior caret=(%d,%d), want 1..5", a, b)
			}
			tt.Press(ui.Point{X: pb.X + 4, Y: pb.Y + 4}, 0)
			tt.MoveTo(ui.Point{X: pb.X + pb.W - 14, Y: pb.Y + pb.H - 4})
			tt.Release(ui.Point{X: pb.X + pb.W - 14, Y: pb.Y + pb.H - 4})
			if a, b := iPlain.TextSelection(); a != 0 || b != 6 {
				t.Errorf("drag selected (%d,%d), want (0,6)", a, b)
			}
			tt.Compose("にほん", 3)
			tt.Type("日本")
			if vPlain.Peek() != "日本" {
				t.Errorf("IME value=%q, want 日本", vPlain.Peek())
			}

			// Unit adornment, secret eye independence, ReadOnly, Tab/Shift+Tab scroll reveal.
			ub := bUnit.Bounds()
			hoverClickCursor(t, tt, "unit", ui.Point{X: ub.X + ub.W - 14, Y: ub.Y + 4}, style.CursorText)
			iUnit.SetTextSelection(0, 2)
			tt.ClickAt(ui.Point{X: ub.X + ub.W - 14, Y: ub.Center().Y})
			if a, b := iUnit.TextSelection(); !iUnit.Focused() || a != 0 || b != 2 {
				t.Errorf("unit click broke focus/sel: focused=%v sel=(%d,%d)", iUnit.Focused(), a, b)
			}
			eye, ok := tt.AccessByRole(ui.RoleButton, locales.ActionShow())
			if !ok {
				t.Fatal("secret eye missing")
			}
			hoverClickCursor(t, tt, "secret-in", ui.Point{X: eye.Bounds.X - 3, Y: bSecret.Bounds().Y + bSecret.Bounds().H - 4}, style.CursorText)
			if !iSecret.Focused() || shown.Peek() {
				t.Fatalf("secret click focused=%v shown=%v", iSecret.Focused(), shown.Peek())
			}
			hoverClickCursor(t, tt, "secret-eye", eye.Bounds.Center(), style.CursorPointer)
			if !shown.Peek() {
				t.Fatal("eye did not reveal secret")
			}
			tabUntil(t, tt, "Tab readonly", 0, 4, iRO.Focused)
			tt.Type("x")
			if vRO.Peek() != "locked" {
				t.Errorf("ReadOnly mutated to %q", vRO.Peek())
			}
			tabUntil(t, tt, "Tab bottom", 0, 4, iBot.Focused)
			assertFocusFrameInView(t, "Tab bottom", sc.Bounds(), bBot.Bounds())
			tabUntil(t, tt, "Shift+Tab top", ui.Shift, 8, iPlain.Focused)
			assertFocusFrameInView(t, "Shift+Tab top", sc.Bounds(), bPlain.Bounds())

			// Clipped Press steady / Release reveals; wheel outward never snaps back; focused unit reveals; touch pan/tap.
			scrollSt.ScrollTo(0, bBot.Bounds().Y+scrollSt.Y()-(sc.Bounds().Y+sc.Bounds().H-6))
			tt.Frame()
			edgePt, beforeY := ui.Point{X: bBot.Bounds().X + 24, Y: bBot.Bounds().Y + 3}, scrollSt.Y()
			tt.Press(edgePt, 0)
			if !iBot.Focused() || scrollSt.Y() != beforeY {
				t.Fatalf("Press focused=%v scroll=%.1f->%.1f", iBot.Focused(), beforeY, scrollSt.Y())
			}
			tt.Release(edgePt)
			tt.Frame()
			assertFocusFrameInView(t, "clipped Release", sc.Bounds(), bBot.Bounds())

			iUnit.Focus()
			tt.Frame()
			iUnit.SetTextSelection(0, 2)
			for range 4 {
				tt.Wheel(bUnit.Bounds().Center(), 0, -40, true, 0)
			}
			tt.Frame()
			wheeledY := scrollSt.Y()
			tt.Frame()
			tt.Frame()
			if scrollSt.Y() != wheeledY {
				t.Errorf("focused field fought manual wheel: %.1f -> %.1f", wheeledY, scrollSt.Y())
			}
			scrollSt.ScrollTo(0, bUnit.Bounds().Y+scrollSt.Y()-(sc.Bounds().Y+sc.Bounds().H-8))
			tt.Frame()
			tt.ClickAt(ui.Point{X: bUnit.Bounds().X + bUnit.Bounds().W - 14, Y: bUnit.Bounds().Y + 4})
			tt.Frame()
			assertFocusFrameInView(t, "focused unit click", sc.Bounds(), bUnit.Bounds())
			if a, b := iUnit.TextSelection(); a != 0 || b != 2 {
				t.Errorf("unit click lost selection (%d,%d)", a, b)
			}

			scrollSt.ScrollTo(0, 0)
			tt.Frame()
			p0 := bPlain.Bounds().Center()
			tt.FingerDown(p0)
			tt.FingerMove(ui.Point{X: p0.X, Y: p0.Y - 40})
			tt.FingerMove(ui.Point{X: p0.X, Y: p0.Y - 80})
			tt.FingerUp(ui.Point{X: p0.X, Y: p0.Y - 80})
			tt.Frame()
			if scrollSt.Y() <= 10 {
				t.Errorf("touch vertical pan failed: y=%.1f", scrollSt.Y())
			}
			scrollSt.ScrollTo(0, bBot.Bounds().Y+scrollSt.Y()-(sc.Bounds().Y+sc.Bounds().H-10))
			tt.Frame()
			tapPt := ui.Point{X: bBot.Bounds().X + 24, Y: bBot.Bounds().Y + 5}
			tt.FingerDown(tapPt)
			tt.FingerUp(tapPt)
			tt.Frame()
			if !iBot.Focused() {
				t.Fatal("touch tap did not focus clipped field")
			}
			assertFocusFrameInView(t, "touch tap", sc.Bounds(), bBot.Bounds())
		})
	}
}

func TestInputDisabledCursorsRealScreensAndModals(t *testing.T) {
	ui.TakeTurn(t)

	// 1. Disabled cursor + click immunity across shared controls, enabled contrast, and apple-filter.
	off, clicks := ui.NewSignal(true), 0
	swSig, selSig := ui.NewSignal(false), ui.NewSignal("a")
	plainSig, secSig, secShown := ui.NewSignal("a"), ui.NewSignal("k"), ui.NewSignal(false)
	var btnOff, btnOn, swOff, swOn, selOff, secBox, filterHost ui.Element
	var plainIn *ui.TextInputElement
	a := newInputFixtureApp(ScreenSettings)

	tt := stillTester(func() {
		ui.Column().Style(style.Width(420), style.Padding(20), style.Gap(8)).Children(func() {
			btnOff = uikit.ButtonOff(buttonPrimary, "BtnOff", nil, true).OnClick(func() { clicks++ })
			btnOn = button(buttonPrimary, "BtnOn", nil).OnClick(func() { clicks++ })
			swOff = uikit.Toggle("sw-off", swSig, "SwOff").Disabled(off)
			swOn = uikit.Toggle("sw-on", ui.NewSignal(false), "SwOn")
			selOff = uikit.SettingsSelect("sel-off", "SelOff", 180, selSig, []settingsChoice{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Beta"}}).Disabled(off)
			a.editableCombo(editableComboSpec{
				Key: "combo-off", Title: "ComboOff", Unit: "px", Off: off.Get,
				Choices: []settingsChoice{{Value: "1400", Label: "1400"}, {Value: "3000", Label: "3000"}},
				Saved:   func() string { return "1400" }, Shown: func(bool) string { return "1400" },
				IsDirty: func() (string, bool) { return "", false }, SetDraft: func(string) {}, ClearDraft: func() {},
				Parse: func(s string) (string, bool) { return s, true }, Apply: func(string) {},
			})
			_, plainIn = fieldBox("in-off", plainSig, "PlainOff", true)
			plainIn.Disabled(off)
			secBox, _ = uikit.FieldBoxSecret("sec-off", secSig, secShown, "SecOff", true)
			secBox.Disabled(off)
			filterHost = ui.Row().Children(a.appleFilterField)
		})
	}, 520, 620)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	for _, tc := range []struct {
		name string
		pt   ui.Point
	}{
		{"btnOff", btnOff.Bounds().Center()}, {"swOff", swOff.Bounds().Center()},
		{"selOff", selOff.Bounds().Center()}, {"plainOff", plainIn.Bounds().Center()},
		{"secEyeOff", ui.Point{X: secBox.Bounds().X + secBox.Bounds().W - 14, Y: secBox.Bounds().Center().Y}},
	} {
		hoverClickCursor(t, tt, tc.name, tc.pt, style.CursorDefault)
	}
	for _, r := range []ui.AccessRole{ui.RoleComboBox, ui.RolePopUpButton} {
		if info, ok := tt.AccessByRole(r, "ComboOff"); ok {
			hoverClickCursor(t, tt, "combo", info.Bounds.Center(), style.CursorDefault)
		}
	}
	if r, ok := tt.Find("px"); ok {
		hoverClickCursor(t, tt, "comboUnit", r.Center(), style.CursorDefault)
	}
	if clicks != 0 || swSig.Peek() || tt.HasText("Beta") || tt.HasText("3000") || plainIn.Focused() || secShown.Peek() {
		t.Fatalf("disabled leaked: clicks=%d sw=%v plain=%v sec=%v", clicks, swSig.Peek(), plainIn.Focused(), secShown.Peek())
	}
	hoverClickCursor(t, tt, "btnOn", btnOn.Bounds().Center(), style.CursorPointer)
	hoverClickCursor(t, tt, "swOn", swOn.Bounds().Center(), style.CursorPointer)
	if clicks != 1 {
		t.Fatalf("enabled clicks=%d, want 1", clicks)
	}
	if info, ok := tt.AccessByRole(ui.RoleTextField, locales.LibraryFilterAlbums()); !ok || info.Bounds.H < 26 {
		t.Fatalf("apple-filter ok=%v bounds=%+v", ok, info.Bounds)
	}
	hoverClickCursor(t, tt, "apple-search", ui.Point{X: filterHost.Bounds().X + 10, Y: filterHost.Bounds().Center().Y}, style.CursorText)
	tt.Type("jazz")
	tt.Frame()
	if clr, ok := tt.AccessByRole(ui.RoleButton, locales.LibraryClearFilter()); !ok || a.lib.filter != "jazz" {
		t.Fatalf("apple-filter=%q clear=%v", a.lib.filter, ok)
	} else {
		tt.ClickAt(clr.Bounds.Center())
	}
	if a.lib.filter != "" {
		t.Fatalf("apple-filter after clear=%q", a.lib.filter)
	}

	// 2. Settings -> Jobs numeric hit widths (phone) & Account remote rate limit (disabled input + unit).
	a.GoSettings("jobs")
	ttS := stillTester(a.View, 360, 900)
	defer ttS.Close()
	for range 4 {
		ttS.Frame()
	}
	for _, lbl := range []string{locales.FieldMaxJobsLabel(), locales.FieldMaxParallelDownloadsLabel(), locales.FieldMaxAttemptsLabel(), locales.FieldGiveUpRunsLabel()} {
		if info, ok := ttS.AccessByRole(ui.RoleTextField, lbl); !ok || info.Bounds.W < 44 || info.Bounds.H < 28 {
			t.Errorf("jobs %s small target: ok=%v bounds=%+v", lbl, ok, info.Bounds)
		}
	}
	a.GoSettings("account")
	ttS.Resize(1280, 960)
	for range 4 {
		ttS.Frame()
	}
	inInfo, ok := ttS.AccessByRole(ui.RoleTextField, locales.FieldWrapperRateLimitLabel())
	unitR, uOK := ttS.Find(locales.FieldUnitReqPerSec())
	if !ok || !inInfo.Disabled || !uOK {
		t.Fatalf("remote rate limit ok=%v disabled=%v unit=%v", ok, inInfo.Disabled, uOK)
	}
	hoverClickCursor(t, ttS, "rate-limit-in", inInfo.Bounds.Center(), style.CursorDefault)
	hoverClickCursor(t, ttS, "rate-limit-unit", unitR.Center(), style.CursorDefault)
	if after, _ := ttS.AccessByRole(ui.RoleTextField, locales.FieldWrapperRateLimitLabel()); after.Focused {
		t.Error("disabled rate limit field took focus")
	}

	// 3. Real modals: ja Cloud Upload (1280x800+scanNote) & hook-sheet multiline editorBox (1280x400).
	setTestLocale(t, "ja")
	for _, tc := range []struct {
		name      string
		screen    Screen
		w, h      float32
		open      func(*App)
		frameOf   func(ui.Rect) ui.Rect
		checkArea bool
	}{
		{
			name: "ja-upload", screen: ScreenLibrary, w: 1280, h: 800,
			open: func(app *App) {
				app.openCloudUploadFile("Fiend.mp3", sampleTestMP3("Fiend"))
				app.Store.Cloud.CheckingDuplicate = false
				app.Store.Cloud.Check = &domain.CloudUploadCheckResponse{AccountID: "acc-cn", Total: 1, Duplicates: []domain.CloudUploadDuplicate{{Key: "dup", CloudID: 101, Title: "Fiend"}}}
				app.cloud.Upload.MetaExpanded.Set(true)
				app.cloud.Upload.ScanNote.Set(locales.CloudSkippedFiles("1"))
				app.SyncStore()
				app.sig.revCloud.Set(app.sig.revCloud.Peek() + 1)
			},
			frameOf: func(r ui.Rect) ui.Rect {
				padY := max((32-r.H)/2, 1)
				return ui.Rect{X: r.X - 1, Y: r.Y - padY, W: r.W + 2, H: r.H + 2*padY}
			},
		},
		{
			name: "hook-editor", screen: ScreenSettings, w: 1280, h: 400, checkArea: true,
			open:    func(app *App) { app.openHookSheet(nil, "wh") },
			frameOf: func(r ui.Rect) ui.Rect { return ui.Rect{X: r.X - 11, Y: r.Y - 9, W: r.W + 22, H: r.H + 18} },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newInputFixtureApp(tc.screen)
			ttM := stillTester(app.View, tc.w, tc.h)
			defer ttM.Close()
			ttM.SetLocale("ja")
			ttM.Frame()
			tc.open(app)
			for range 4 {
				ttM.Frame()
			}
			tabUntil(t, ttM, tc.name, 0, 40, func() bool { _, _, foc, ok := accessScrollAndLastTF(ttM); return ok && foc })
			scr, tfRaw, _, _ := accessScrollAndLastTF(ttM)
			frame := tc.frameOf(tfRaw)
			assertFocusFrameInView(t, tc.name, scr, frame)
			if tc.checkArea {
				ttM.MoveTo(ui.Point{X: frame.X + 24, Y: frame.Y + 4})
				if cur := ttM.Cursor(); cur != style.CursorText {
					t.Errorf("%s padding cursor=%v, want CursorText", tc.name, cur)
				}
				yBefore := tfRaw.Y
				for range 6 {
					ttM.Wheel(frame.Center(), 0, -60, true, 0)
				}
				ttM.Frame()
				if _, after, _, _ := accessScrollAndLastTF(ttM); after.Y <= yBefore+1 {
					t.Errorf("%s wheel up did not scroll parent: %.1f -> %.1f", tc.name, yBefore, after.Y)
				}
			}
		})
	}
}
