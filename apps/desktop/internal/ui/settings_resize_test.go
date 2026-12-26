//go:build !js

package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	settingsui "amdl/apps/desktop/internal/ui/settings"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/drm"
	"amdl/internal/outputrule"
)

func TestSettingsCategoryRoundTrip(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.GoSettings("")
	tt := stillTester(a.View, 390, 844)
	defer tt.Close()
	mobileSettleFrames(tt, 4)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		mobileSettleFrames(tt, 4)
	}
	resize := func(w float32) { tt.Resize(w, 800); mobileSettleFrames(tt, 12) }
	click(locales.SettingsNavAccount())
	resize(1280)
	f := &a.set
	if b := f.SecEls["account"].Bounds(); f.Page != "account" || f.Pin != "account" || !f.PinSet || abs32(b.Y-f.AreaTop-settingsPinRoom) > 0.5 {
		t.Errorf("account not pinned: page %q pin %q, heading %v area %g", f.Page, f.Pin, b, f.AreaTop)
	}
	click(locales.SettingsNavAppearance())
	resize(390)
	if got := a.mobileSettingsSection(); got != "appearance" || !tt.HasText(locales.SettingsThemeDark()) {
		t.Errorf("expected General on phone, got %q", got)
	}
	click(locales.NavSettings())
	resize(1048)
	resize(390)
	if got := a.mobileSettingsSection(); got != "" {
		t.Errorf("index reopened %q", got)
	}
}

func TestStatusAccountsStayInsideCard(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	sv := &a.Store.Server
	sv.Wrapper = &client.WrapperStatus{Ready: true}
	for i := range 4 {
		sv.Accounts = append(sv.Accounts, client.Account{ID: fmt.Sprint(i), Name: fmt.Sprintf("Listening account number %d", i), Region: "jp"})
	}
	a.GoSettings("status")
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	for _, w := range []float32{1280, 1440, 1048, 390, 1280} {
		tt.Resize(w, 800)
		if w == 390 {
			a.setMobileSettingsSection("status")
		}
		mobileSettleFrames(tt, 8)
		var card ui.Rect
		for _, el := range tt.AccessAll() {
			if el.Name == locales.SettingsNavAccount() && el.Bounds.H == statusCardHeight {
				card = el.Bounds
				break
			}
		}
		if card.W == 0 {
			t.Fatalf("%g: account card missing", w)
		}
		rows := map[float32]bool{}
		for _, acc := range sv.Accounts {
			r, ok := tt.Find(accountLabel(acc))
			if !ok || r.Y < card.Y || r.Y+r.H > card.Y+card.H || r.X+r.W > card.X+card.W {
				t.Errorf("%g: account %s outside %v: %v", w, acc.ID, card, r)
			}
			rows[r.Y] = true
		}
		if len(rows) > 1 && w >= 640 || len(rows) > 2 {
			t.Errorf("%g: account rows %v", w, rows)
		}
		if note, ok := tt.Find(uikit.AccountState(sv.Wrapper, "").Note); !ok || note.Y+note.H > card.Y+card.H {
			t.Errorf("%g: footer %v outside %v", w, note, card)
		}
	}
	tt.Resize(390, 844)
	a.setMobileSettingsSection("status")
	sv.Accounts = []client.Account{{ID: "1", Name: "JP", Region: "jp"}, {ID: "2", Name: "US", Region: "us"}}
	a.Sync()
	mobileSettleFrames(tt, 6)
	left, lok := tt.Find(accountLabel(sv.Accounts[0]))
	right, rok := tt.Find(accountLabel(sv.Accounts[1]))
	if !lok || !rok || left.Y != right.Y {
		t.Errorf("two short phone labels should fit side by side: %v %v", left, right)
	}
}

func TestMigrationCaptionDesktopLineBox(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.GoSettings("migrations")
	tt := stillTester(a.View, 1440, 900)
	defer tt.Close()
	mobileSettleFrames(tt, 8)
	sub := a.toolSubText(client.UpgradeToolFaststartM4A)
	r, ok := tt.Find(sub)
	nat := a.uiCtx().ShapeText(sub, style.Of(style.FontSize(12), style.SingleLine(true)), 0).Height
	if !ok || r.H > nat+0.5 {
		t.Errorf("desktop migration caption has extra line spacing: %v (natural single-line %.1f)", r, nat)
	}
}

func TestMediaCDNPresetColumnsFollowSettingsWidth(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.ensureSignals()
	snap := &a.Store.Config.MediaCDNOptimize.Snapshot
	snap.State = "completed"
	a.set.CdnOptNodesOpen, a.set.CdnOptAlternativesOpen = true, true
	snap.Nodes = []client.MediaCDNNodeResult{{IP: "192.0.2.1", SpeedMBps: 55.8}}
	snap.Alternatives = []client.MediaCDNPreset{{ID: "single", Value: "192.0.2.2", PoolMBps: 45.9}}
	for i, id := range []string{"dns", "balanced", "stable"} {
		rate := float64(122 + i)
		snap.Presets = append(snap.Presets, client.MediaCDNPreset{ID: id, PoolMBps: rate, Samples: []float64{rate}})
	}
	tt := stillTester(func() {
		a.sig.ctx = ui.Current()
		ui.Column().Style(style.Width(func() style.Length { return style.Px(a.settingsWidth()) })).Children(func() {
			off := func() bool { return false }
			a.mediaCDNOptimizerPresets(off, false)
			a.mediaCDNOptimizerNodes(off)
		})
	}, 1280, 800)
	defer tt.Close()
	for _, tc := range []struct {
		w    float32
		cols int
	}{{1280, 3}, {1048, 2}, {1440, 3}, {390, 1}, {1280, 3}} {
		tt.Resize(tc.w, 800)
		mobileSettleFrames(tt, 3)
		node, ok := tt.AccessByRole(ui.RoleButton, "192.0.2.1")
		route, hasIP := tt.Find("192.0.2.2")
		speed, hasRate := tt.Find("45.9 MiB/s")
		if !ok || !hasIP || !hasRate || (node.Bounds.H > 28) != (tc.w == 390) || (route.Y > speed.Y+10) != (tc.w == 390) {
			t.Errorf("%g: node and alternative rows failed to reflow: %v %v %v", tc.w, node.Bounds, route, speed)
		}
		first, ok := tt.Find("122.0")
		if !ok {
			t.Fatalf("missing first speed %q", tt.Texts())
		}
		for i := 1; i < 3; i++ {
			b, ok := tt.Find(fmt.Sprintf("%d.0", 122+i))
			if !ok || (b.Y == first.Y) != (i < tc.cols) || b.W < first.W-1 {
				t.Errorf("%g: want %d columns, speed %d at %v vs %v", tc.w, tc.cols, i, b, first)
			}
		}
	}
}

func TestDesktopRuleEditorGeometryAfterResize(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.GoSettings("rules")
	a.OpenRuleSheet("")
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	mobileSettleFrames(tt, 6)
	clickRule(t, tt, locales.RuleCustom())
	for _, size := range [][2]float32{{1280, 800}, {1048, 800}, {390, 844}, {1048, 800}, {1440, 900}} {
		w, h := size[0], size[1]
		tt.Resize(w, h)
		mobileSettleFrames(tt, 6)
		panel, ok := tt.AccessByRole(ui.RoleDialog, "")
		name, found := tt.AccessByRole(ui.RoleTextField, locales.RuleName())
		preview, visible := tt.Find(strings.ToUpper(locales.RulePreviewHeading()))
		if !ok || !found || name.Offscreen || !visible {
			t.Fatalf("%g: missing editor, name or preview", w)
		}
		if w == 390 {
			assertNoHorizontalOverflowAccess(t, tt, "rule-editor", w)
			continue
		}
		// Centers relative to the top of the original desktop sheet, including
		// the stacked preview used below the split layout breakpoint.
		top := panel.Bounds.Y
		wantPreview := float32(86)
		if w == 1048 {
			wantPreview = 495
		}
		if abs32(name.Bounds.Y+name.Bounds.H/2-top-84) > .1 || abs32(preview.Y+preview.H/2-top-wantPreview) > .1 {
			t.Errorf("%g: sheet %v, name %v, preview %v", w, panel.Bounds, name.Bounds, preview)
		}
		add, ok := tt.AccessByRole(ui.RoleButton, locales.RuleAddCondition())
		if !ok || abs32(add.Bounds.Y+add.Bounds.H/2-top-136.5) > .1 {
			t.Errorf("%g: condition row moved in %v: %v", w, panel.Bounds, add.Bounds)
		}
	}
}

func TestDesktopRulePickerFooterGap(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.GoSettings("rules")
	a.OpenRuleSheet("")
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	for _, w := range []float32{1280, 1048, 1440, 390, 1280} {
		tt.Resize(w, 800)
		mobileSettleFrames(tt, 6)
		cancel, ok := tt.AccessByRole(ui.RoleButton, locales.ActionCancel())
		if !ok || cancel.Offscreen {
			t.Fatalf("%g: missing cancel", w)
		}
		if w == 390 {
			continue
		}
		picker, ok := tt.AccessByRole(ui.RoleScroll, "")
		// dialogScroll expands the scroll clip box by dialogFocusRingBleed on each side
		// without moving the inner preset cards.
		pickerContentBottom := picker.Bounds.Y + picker.Bounds.H - dialogFocusRingBleed
		if !ok || abs32(cancel.Bounds.Y-pickerContentBottom-18) > .5 {
			t.Errorf("%g: picker %v (content bottom %.1f) to footer %v, want 16 DIP gap plus 2 DIP inset", w, picker.Bounds, pickerContentBottom, cancel.Bounds)
		}
	}
}

func collectSettingsTextControlOverlaps(tt *ui.Tester, tag string, winH float32) []string {
	var texts, ctrls []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Offscreen || info.Bounds.W <= 0 || info.Bounds.H <= 0 || info.Bounds.Y+info.Bounds.H <= 0 || info.Bounds.Y >= winH {
			continue
		}
		switch info.Role {
		case ui.RoleText, ui.RoleHeading:
			texts = append(texts, info)
		case ui.RoleButton, ui.RoleSwitch, ui.RolePopUpButton, ui.RoleComboBox, ui.RoleTextField:
			ctrls = append(ctrls, info)
		}
	}
	var issues []string
	for _, tx := range texts {
		for _, ct := range ctrls {
			if tx.Bounds.X >= ct.Bounds.X-2 && tx.Bounds.Y >= ct.Bounds.Y-2 &&
				tx.Bounds.X+tx.Bounds.W <= ct.Bounds.X+ct.Bounds.W+2 && tx.Bounds.Y+tx.Bounds.H <= ct.Bounds.Y+ct.Bounds.H+2 {
				continue
			}
			ox := min(tx.Bounds.X+tx.Bounds.W, ct.Bounds.X+ct.Bounds.W) - max(tx.Bounds.X, ct.Bounds.X)
			oy := min(tx.Bounds.Y+tx.Bounds.H, ct.Bounds.Y+ct.Bounds.H) - max(tx.Bounds.Y, ct.Bounds.Y)
			if ox > 2 && oy > 2 {
				issues = append(issues, fmt.Sprintf("[%s] text %q %v overlaps %v %q %v by %.1fx%.1f", tag, tx.Name, tx.Bounds, ct.Role, ct.Name, ct.Bounds, ox, oy))
			}
		}
	}
	return issues
}

func assertNoSettingsTextControlOverlap(t *testing.T, tt *ui.Tester, tag string, winH float32) {
	t.Helper()
	for _, msg := range collectSettingsTextControlOverlaps(tt, tag, winH) {
		t.Error(msg)
	}
}

func collectHorizontalOverflows(tt *ui.Tester, tag string, maxW float32) []string {
	var issues []string
	for _, info := range tt.AccessAll() {
		if info.Offscreen || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			continue
		}
		raw := info.UnclippedBounds
		if raw.X < -1.5 || raw.X+raw.W > maxW+1.5 {
			issues = append(issues, fmt.Sprintf("[%s] %v %q overflows %.0f DIP: raw=%v shown=%v", tag, info.Role, info.Name, maxW, raw, info.Bounds))
		}
	}
	return issues
}

func hoverConfirmsTooltipTruncated(tt *ui.Tester, text string, bounds ui.Rect) bool {
	tt.MoveTo(bounds.Center())
	tt.Advance(700 * time.Millisecond)
	tipped := false
	for _, tip := range tt.AccessAll() {
		if tip.Role == ui.RoleTooltip && tip.Name == text {
			tipped = true
			break
		}
	}
	tt.MoveTo(ui.Point{X: 1, Y: 1})
	tt.Frame()
	return tipped
}

// collectRenderedTextIssues scans every visible, unclipped RoleText element in
// tt and returns readable-layout violations:
//   - Silent single-line truncation (confirmed via TooltipTruncated when present,
//     with a conservative 11.5px fallback for non-tooltip explanatory lines).
//   - Unexpected wrapping on wide desktop (requireSingleLine=true), excluding
//     tall single-line display headings whose natural width fits inside the box.
//   - Exact data values the fixture allows to ellipsize, viewport-
//     clipped nodes, and explicit skipRects (such as fixed-height status tiles
//     at compact widths) are excluded.
func collectRenderedTextIssues(tt *ui.Tester, shapeCtx *ui.Context, tag string, winW, winH, ref12H float32, requireSingleLine bool, skipRects []ui.Rect, allowData []string) []string {
	var issues []string
	shapeW := func(txt string, attr style.Attr) float32 {
		if shapeCtx != nil {
			return shapeCtx.ShapeText(txt, attr, 0).Width
		}
		return ui.ShapeText(txt, attr, 0).Width
	}
	for _, info := range tt.AccessAll() {
		if info.Role != ui.RoleText || info.Offscreen || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			continue
		}
		b := info.Bounds
		// Exclude elements clipped by the window or scroll viewport edges.
		if b.X < -0.5 || b.Y < -0.5 || b.X+b.W > winW+0.5 || b.Y+b.H > winH+0.5 {
			continue
		}
		// Compare the same node's raw and clipped rectangles. Several settings
		// can share a caption while offering it very different widths.
		raw := info.UnclippedBounds
		if b.W < raw.W-1 || b.H < raw.H-1 {
			continue
		}
		inSkipped := false
		for _, sr := range skipRects {
			if b.X >= sr.X-1 && b.Y >= sr.Y-1 && b.X+b.W <= sr.X+sr.W+1 && b.Y+b.H <= sr.Y+sr.H+1 {
				inSkipped = true
				break
			}
		}
		if inSkipped {
			continue
		}
		txt := info.Name
		if txt == "" || slices.Contains(allowData, txt) {
			continue
		}

		nat12 := shapeW(txt, style.FontSize(12))
		nat115 := shapeW(txt, style.FontSize(11.5))
		singleLine := b.H <= ref12H*1.45

		if singleLine {
			if nat12 > b.W+1.5 {
				if hoverConfirmsTooltipTruncated(tt, txt, b) {
					issues = append(issues, fmt.Sprintf("[%s] silent truncation (tooltip-confirmed): box=%.1fx%.1f nat12=%.1f %q", tag, b.W, b.H, nat12, txt))
					continue
				}
				// Non-TooltipTruncated fallback: require 11.5px overflow and
				// sentence-like length so 11px badges/meta tags do not false-positive.
				if nat115 > b.W+1.5 && utf8.RuneCountInString(txt) >= 8 && nat115 > 90 {
					issues = append(issues, fmt.Sprintf("[%s] silent truncation: box=%.1fx%.1f nat11.5=%.1f %q", tag, b.W, b.H, nat115, txt))
					continue
				}
			}
		} else {
			if b.W < 80 && nat115 >= 100 {
				issues = append(issues, fmt.Sprintf("[%s] wrapped text crushed: box=%.1fx%.1f nat11.5=%.1f %q", tag, b.W, b.H, nat115, txt))
				continue
			}
			if requireSingleLine {
				// Distinguish true multi-line wraps from tall single-line display headings.
				nat135 := shapeW(txt, style.FontSize(13.5))
				if strings.Contains(txt, "\n") || nat135 > b.W*0.85 {
					issues = append(issues, fmt.Sprintf("[%s] wrapped on desktop: box=%.1fx%.1f (ref=%.1f) nat12=%.1f %q", tag, b.W, b.H, ref12H, nat12, txt))
				}
			}
		}
	}
	return issues
}

func assertRenderedSettingsTextReadable(t *testing.T, tt *ui.Tester, shapeCtx *ui.Context, tag string, winW, winH, ref12H float32, requireSingleLine bool, skipRects []ui.Rect, allowData []string) {
	t.Helper()
	for _, msg := range collectRenderedTextIssues(tt, shapeCtx, tag, winW, winH, ref12H, requireSingleLine, skipRects, allowData) {
		t.Error(msg)
	}
}

func TestRenderedTextGateBoundaries(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	var refEl ui.Element
	mtt := stillTester(func() { refEl = ui.Text("Ag").Style(style.FontSize(12), style.LineHeight(1.4)) }, 400, 80)
	mtt.Frame()
	refH := refEl.LayoutBounds().H
	mtt.Close()

	// 1. Legitimate data ellipsis, viewport-clipped text, and untruncated 11.5px text must pass.
	values := []string{
		"/music/very/long/library/path/01. Track.flac",
		"https://very-long-remote-wrapper.example.com/api/v1",
		"very.long.listener.account@example.com",
	}
	var okCtx *ui.Context
	tt := stillTester(func() {
		okCtx = ui.Current()
		ui.Column().Style(style.Width(200), style.Gap(6)).Children(func() {
			for _, v := range values {
				ui.Text(v).TooltipTruncated().Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.Width(style.Fill))
			}
			ui.Text("Stored privately on backend.").TooltipTruncated().Style(style.FontSize(11.5), style.SingleLine(true), style.Ellipsis("…"))
			ui.Box().Style(style.Width(200), style.Height(16), style.Overflow(style.Clip)).Children(func() {
				ui.Column().Style(style.Gap(20)).Children(func() {
					ui.Text("Visible line").Style(style.FontSize(12))
					ui.Text("Offscreen explanatory copy clipped by scroll viewport beyond visible height").Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.Width(style.Fill))
				})
			})
		})
	}, 300, 260)
	defer tt.Close()
	tt.Frame()
	if issues := collectRenderedTextIssues(tt, okCtx, "boundaries-ok", 300, 260, refH, false, nil, values); len(issues) != 0 {
		t.Errorf("unexpected issues on legitimate/clipped texts: %v", issues)
	}

	// 2. Deliberately truncated explanatory text (both with and without TooltipTruncated) must fail.
	var badCtx *ui.Context
	bad := stillTester(func() {
		badCtx = ui.Current()
		ui.Column().Style(style.Width(180), style.Gap(6)).Children(func() {
			ui.Text("Explanatory help sentence silently cut with tooltip").TooltipTruncated().Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.Width(style.Fill))
			ui.Text("Explanatory status sentence silently cut without tooltip").Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.Width(style.Fill))
		})
	}, 300, 120)
	defer bad.Close()
	bad.Frame()
	if issues := collectRenderedTextIssues(bad, badCtx, "boundaries-bad", 300, 120, refH, false, nil, nil); len(issues) != 2 {
		t.Errorf("expected 2 silent truncation issues, got %d: %v", len(issues), issues)
	}

	// 3. Overlap and horizontal-overflow checks: clean layout passes, deliberate collisions/overflows fail.
	cleanRow := stillTester(func() {
		ui.Row().Style(style.Width(260), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Text("Clean label").Style(style.FontSize(12))
			button(buttonPlain, "Apply", nil)
		})
	}, 260, 80)
	defer cleanRow.Close()
	cleanRow.Frame()
	if issues := collectSettingsTextControlOverlaps(cleanRow, "overlap-clean", 80); len(issues) != 0 {
		t.Errorf("unexpected overlap on clean row: %v", issues)
	}
	if issues := collectHorizontalOverflows(cleanRow, "overflow-clean", 260); len(issues) != 0 {
		t.Errorf("unexpected overflow on clean row: %v", issues)
	}

	badOverlap := stillTester(func() {
		ui.Box().Style(style.Width(220), style.Height(60)).Children(func() {
			ui.Text("Overlapping explanatory label").Style(style.Position(style.Absolute), style.Left(10), style.Top(12), style.FontSize(12))
			button(buttonPlain, "Action", nil).Style(style.Position(style.Absolute), style.Left(20), style.Top(8))
			button(buttonPlain, "OverflowBtn", nil).Style(style.Position(style.Absolute), style.Left(190), style.Top(8), style.Width(90))
		})
	}, 220, 80)
	defer badOverlap.Close()
	badOverlap.Frame()
	if issues := collectSettingsTextControlOverlaps(badOverlap, "overlap-bad", 80); len(issues) == 0 {
		t.Error("expected overlap detector to catch colliding label and button")
	}
	if issues := collectHorizontalOverflows(badOverlap, "overflow-bad", 220); len(issues) == 0 {
		t.Error("expected horizontal overflow detector to catch button past viewport width")
	}
}

func TestRenderedHelpChecksEachOccurrence(t *testing.T) {
	ui.TakeTurn(t)
	var ref ui.Element
	var dupCtx *ui.Context
	tt := stillTester(func() {
		dupCtx = ui.Current()
		ui.Column().Style(style.Width(400), style.Gap(6)).Children(func() {
			ref = ui.Text("Ag").Style(style.FontSize(12), style.LineHeight(1.4))
			msg := "Show the selected library folder"
			for _, tc := range []struct {
				txt string
				w   float32
			}{
				{msg, 350}, {msg, 70},
				{"Enter a full address like https://example.test here.", 95},
				{"Email notifications use user@example.org", 95},
				{"Convert all selected tracks to .flac", 80},
				{"请先访问https://example.org获取地址", 80},
				{"请输入格式为user@example.org的邮箱", 80},
				{"所有处理完成后请保存为.flac", 80},
			} {
				ui.Text(tc.txt).TooltipTruncated().Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.Width(tc.w))
			}
		})
	}, 440, 320)
	defer tt.Close()
	tt.Frame()
	if issues := collectRenderedTextIssues(tt, dupCtx, "duplicates", 440, 320, ref.LayoutBounds().H, false, nil, nil); len(issues) != 7 {
		t.Fatalf("truncations seen=%d want=7: %v", len(issues), issues)
	}
}

func checkWrapperConnectResize(t *testing.T, loc string, refH float32) {
	t.Helper()

	// Mounted WrapperConnectDialog: single-line at 1280 desktop, completely readable (legal wrap, zero silent ellipsis) and clickable at 390 phone.
	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	da, _ := newTestApp(s)
	da.PageMotion = false
	da.Store.Server.Wrapper = &client.WrapperStatus{Remote: &client.RemoteWrapperStatus{Configured: true, Address: "https://old.wrapper.example.com"}}
	da.OpenWrapperConnect(WrapperConnectRequest{Server: "https://hm.amdl.dev", Host: "hm.amdl.dev", Name: "Shared Wrapper"})
	dtt := stillTester(da.View, 1280, 800)
	dtt.SetLocale(loc)
	mobileSettleFrames(dtt, 4)
	allowDlg := []string{"https://hm.amdl.dev", "hm.amdl.dev", "· Shared Wrapper"}
	assertRenderedSettingsTextReadable(t, dtt, da.uiCtx(), loc+"/wrapper-dlg-1280", 1280, 800, refH, true, nil, allowDlg)
	assertNoSettingsTextControlOverlap(t, dtt, loc+"/wrapper-dlg-1280", 800)
	dtt.Resize(390, 844)
	mobileSettleFrames(dtt, 4)
	assertRenderedSettingsTextReadable(t, dtt, da.uiCtx(), loc+"/wrapper-dlg-390", 390, 844, refH, false, nil, allowDlg)
	assertNoSettingsTextControlOverlap(t, dtt, loc+"/wrapper-dlg-390", 844)
	for _, bn := range []string{locales.ActionCancel(), locales.WrapperConnectAction()} {
		if b, ok := dtt.AccessByRole(ui.RoleButton, bn); !ok || b.Offscreen || b.Bounds.X+b.Bounds.W > 391 {
			t.Errorf("[%s/wrapper-dlg-390] button %q unreachable: %+v ok=%v", loc, bn, b, ok)
		}
	}
	dtt.SetLocale("")
	dtt.Close()
}

func TestSettingsNarrowAndTabletRowLayout(t *testing.T) {
	ui.TakeTurn(t)
	newApp := func(withDRM bool) *App {
		a := settingsWindowApp()
		a.PageMotion = false
		a.PickDRMFile = func(func(string, []byte, string)) {}
		a.Player = NewPlayback()
		a.Player.Available.Set(true)
		a.Settings.AudioPreferences.Stream.Level, a.Settings.AudioPreferences.Stream.Atmos = "hires", "ec3"
		a.Settings.AutoDownloadUpdates = true
		a.Store.Server.Accounts = []client.Account{{ID: "a1", Name: "jp@example.com", Region: "jp", Enabled: true, State: client.AccountActive}}
		a.Store.Server.Rules = &client.Rules{
			Rules: []outputrule.Rule{{
				ID: "r1", Name: "Hi-Res Folder", Enabled: true,
				Actions: []outputrule.Action{{Processor: outputrule.ProcessorJoin, Params: map[string]string{"targets": "album_artist"}}},
			}},
		}
		a.Store.Upgrades.Loaded = true
		a.Store.Upgrades.Tools = []client.UpgradeTool{
			{ID: client.UpgradeToolFaststartM4A, State: client.UpgradeStateIdle, Probe: &client.UpgradeProbeSummary{Scanned: 1420, Actionable: 312, EstimatedBytes: 184 * (1 << 30) / 10}},
			{ID: client.UpgradeToolALACToFLAC, State: client.UpgradeStateIdle, Probe: &client.UpgradeProbeSummary{Scanned: 1420, Actionable: 588, EstimatedBytes: 342 * (1 << 30) / 10}},
		}
		a.Updater = &updater.Updater{
			Current: "v2.7.0", State: updater.PhaseAvailable, CanInstall: true, AutoInstallBlocked: true,
			Available: &updater.Release{
				Version: "3.0.0",
				Parsed:  &updater.ParsedReleaseNotes{Level: updater.LevelBreaking},
				Install: func(context.Context, func(int64, int64)) error { return nil },
			},
		}
		a.Store.Config.Values = map[string]any{
			"catalog": map[string]any{"album_track_url_mode": "song"},
			"download": map[string]any{
				"quality_priority": []any{"alac", "aac"}, "lossless_format": "flac",
				"check_integrity": true, "alac_escape_repair": "end_only", "replaygain": "album",
				"disc_folder_format": "CD{DiscNumber}", "music_video_quality": "2160p",
				"music_video_codec": "hevc", "music_video_dynamic_range": "hdr", "music_video_audio": "aac",
			},
		}
		a.Store.DRM.Loaded = true
		if withDRM {
			a.Store.DRM.Credentials = []drm.Credential{{ID: "k1", Kind: drm.KindPlayReady, Enabled: true, Name: "EXPRESSLUCK M53", SecurityLevel: "SL3000", Status: drm.StatusVerified, MaxQuality: drm.Quality2160p}}
			a.Store.DRM.Capabilities = drm.ComputeCapabilities(a.Store.DRM.Credentials)
		}
		return a
	}

	for _, loc := range locales.Supported {
		t.Run(loc, func(t *testing.T) {
			setTestLocale(t, loc)
			sample := "Ag"
			if locales.IsCJK(loc) {
				sample = "中文"
			}
			var refEl ui.Element
			mtt := stillTester(func() { refEl = ui.Text(sample).Style(style.FontSize(12), style.LineHeight(1.4)) }, 400, 80)
			mtt.SetLocale(loc)
			mtt.Frame()
			refH := refEl.LayoutBounds().H
			mtt.SetLocale("")
			mtt.Close()

			checkWrapperConnectResize(t, loc, refH)

			// 1. Phone (320, 360, 639): MV stacked rows, non-zero help, rich select & popup item height parity, DRM legibility.
			for _, w := range []float32{320, 360, 639} {
				a := newApp(false)
				a.GoSettings("music_video")
				tt := stillTester(a.View, w, 1200)
				tt.SetLocale(loc)
				mobileSettleFrames(tt, 5)
				tag := fmt.Sprintf("%s/mv-%.0f", loc, w)
				for _, help := range []string{locales.FieldMVQualityHelpNoKey(), locales.FieldMVCodecHelpHEVC(), locales.FieldMVRangeHelpHDR(), locales.FieldMVAudioHelpAAC()} {
					if r, ok := tt.Find(help); !ok || r.W < 100 || r.H <= 0 {
						t.Errorf("[%s] MV help collapsed: %q bounds=%v ok=%v", tag, help, r, ok)
					}
				}
				assertNoSettingsTextControlOverlap(t, tt, tag, 1200-a.pageBottomInset())
				assertRenderedSettingsTextReadable(t, tt, a.uiCtx(), tag, w, 1200-a.pageBottomInset(), refH, false, nil, []string{"EXPRESSLUCK M53"})
				qBtn, okQ := tt.AccessByRole(ui.RolePopUpButton, locales.FieldMVQualityLabel())
				cBtn, okC := tt.AccessByRole(ui.RolePopUpButton, locales.FieldMVCodecLabel())
				if !okQ || !okC || abs32(qBtn.Bounds.W-cBtn.Bounds.W) > 1 || abs32(qBtn.Bounds.H-40) > 1 || abs32(cBtn.Bounds.H-40) > 1 {
					t.Errorf("[%s] rich select %v != sibling %v (want full width, h=40)", tag, qBtn.Bounds, cBtn.Bounds)
				}
				if imp, ok := tt.AccessByRole(ui.RoleButton, locales.DrmPoolImport()); !ok || imp.Offscreen || imp.Bounds.W > 240 {
					t.Errorf("[%s] empty DRM import button bad bounds: %+v ok=%v", tag, imp, ok)
				}
				tt.ClickAt(qBtn.Bounds.Center())
				mobileSettleFrames(tt, 3)
				var richH, plainH float32
				for _, info := range tt.AccessAll() {
					if !info.Offscreen && (info.Role == ui.RoleOption || info.Role == ui.RoleListItem || info.Role == ui.RoleMenuItem) {
						if info.Disabled {
							richH = info.Bounds.H
						} else if plainH == 0 {
							plainH = info.Bounds.H
						}
					}
				}
				if abs32(richH-42) > 1 || abs32(plainH-42) > 1 {
					t.Errorf("[%s] phone popup item heights rich=%.1f plain=%.1f, want 42", tag, richH, plainH)
				}
				tt.SetLocale("")
				tt.Close()

				if w == 360 {
					ad := newApp(true)
					ad.GoSettings("music_video")
					td := stillTester(ad.View, w, 1200)
					td.SetLocale(loc)
					mobileSettleFrames(td, 5)
					assertNoSettingsTextControlOverlap(t, td, tag+"/drm", 1200-ad.pageBottomInset())
					if nr, ok := td.AccessByRole(ui.RoleText, "EXPRESSLUCK M53"); !ok || nr.Bounds.W < 40 {
						t.Errorf("[%s/drm] credential name crushed: %v ok=%v", tag, nr.Bounds, ok)
					}
					for _, bn := range []string{locales.DrmPoolImport(), locales.DrmPoolVerifyAll()} {
						if b, ok := td.AccessByRole(ui.RoleButton, bn); !ok || b.Offscreen || b.Bounds.X+b.Bounds.W > w+1 {
							t.Errorf("[%s/drm] button %q unreachable: %+v ok=%v", tag, bn, b, ok)
						}
					}
					// The page can scroll behind the floating tabs. At the end of
					// the scroll, even the last row must clear the navigation.
					scroll := ad.scrollState("settings-mobile-detail-music_video")
					scroll.ScrollTo(0, scroll.MaxY())
					mobileSettleFrames(td, 6)
					assertNoSettingsTextControlOverlap(t, td, tag+"/end", 1200)
					// Check phone readability & reachable actions on rules, migrations, and updates.
					for _, sec := range []string{"rules", "migrations", "updates"} {
						ad.setMobileSettingsSection(sec)
						mobileSettleFrames(td, 5)
						stag := fmt.Sprintf("%s/phone-360/%s", loc, sec)
						assertNoSettingsTextControlOverlap(t, td, stag, 1200-ad.pageBottomInset())
						assertRenderedSettingsTextReadable(t, td, ad.uiCtx(), stag, w, 1200-ad.pageBottomInset(), refH, false, nil, nil)
						if sec == "updates" {
							for _, bn := range []string{locales.UpdatesReviewAndInstall(), locales.ActionSkip()} {
								if b, ok := td.AccessByRole(ui.RoleButton, bn); !ok || b.Offscreen || b.Bounds.X+b.Bounds.W > w+1 {
									t.Errorf("[%s] button %q unreachable: %+v ok=%v", stag, bn, b, ok)
								}
							}
						}
					}
					// Non-license remote backend banner must wrap cleanly on phone (360) and tablet (640).
					ad.Store.Server.Accounts = nil
					ad.Store.Server.Wrapper = &client.WrapperStatus{
						Ready: true,
						Remote: &client.RemoteWrapperStatus{
							Configured: true, Active: true, Ready: true,
							Address:      "https://wrapper.example.com",
							Capabilities: &client.RemoteCapabilities{Classic: true},
						},
					}
					ad.Sync()
					ad.setMobileSettingsSection("music_video")
					mobileSettleFrames(td, 5)
					drmCred := ad.Store.DRM.Credentials[0]
					drmAllow := []string{"EXPRESSLUCK M53", settingsui.DrmKindTag(drmCred) + " · " + settingsui.DrmSubtitle(drmCred, false)}
					assertRenderedSettingsTextReadable(t, td, ad.uiCtx(), tag+"/nolicense-360", w, 1200-ad.pageBottomInset(), refH, false, nil, drmAllow)
					td.Resize(640, 1200)
					ad.GoSettings("music_video")
					mobileSettleFrames(td, 5)
					assertRenderedSettingsTextReadable(t, td, ad.uiCtx(), tag+"/nolicense-640", 640, 1200, refH, false, nil, drmAllow)
					if nr, ok := td.AccessByRole(ui.RoleText, "EXPRESSLUCK M53"); !ok || nr.Bounds.W < 100 {
						t.Errorf("[%s/nolicense-640] credential name crushed at 640: %v ok=%v", tag, nr.Bounds, ok)
					}
					td.Resize(738, 1200)
					ad.GoSettings("music_video")
					mobileSettleFrames(td, 5)
					assertRenderedSettingsTextReadable(t, td, ad.uiCtx(), tag+"/nolicense-738", 738, 1200, refH, false, nil, []string{"EXPRESSLUCK M53"})
					if kr, ok := td.Find(settingsui.DrmKindTag(drmCred)); !ok {
						t.Errorf("[%s/nolicense-738] missing DRM kind tag %q on desktop row", tag, settingsui.DrmKindTag(drmCred))
					} else if nat := ad.uiCtx().ShapeText(settingsui.DrmKindTag(drmCred), style.Of(style.Font(MonoFont), style.FontSize(11.5), style.FontFeatures("tnum")), 0).Width; nat > kr.W+0.5 {
						t.Errorf("[%s/nolicense-738] DRM kind tag truncated: box=%v nat=%.1f", tag, kr, nat)
					}
					td.SetLocale("")
					td.Close()
				}
			}

			// 2. Tablet 640 & zoomed min desktop 820@1.25x: zero label/control overlap & readable text.
			for _, vp := range []struct {
				name       string
				w, h, zoom float32
			}{{"640", 640, 1200, 1}, {"738", 738, 900, 1}, {"820z125", 820, 720, 1.25}} {
				a := newApp(false)
				a.GoSettings("jobs")
				tt := stillTester(a.View, vp.w, vp.h)
				tt.SetLocale(loc)
				if vp.zoom != 1 {
					tt.SetZoom(vp.zoom)
				}
				for _, sec := range []string{"jobs", "files", "music_video", "rules", "migrations", "updates"} {
					a.GoSettings(sec)
					mobileSettleFrames(tt, 5)
					tag := fmt.Sprintf("%s/%s/%s", loc, vp.name, sec)
					assertNoSettingsTextControlOverlap(t, tt, tag, vp.h)
					if vp.zoom == 1 {
						assertRenderedSettingsTextReadable(t, tt, a.uiCtx(), tag, vp.w, vp.h, refH, false, nil, []string{"EXPRESSLUCK M53"})
						if sec == "updates" {
							if badge, ok := tt.Find(locales.UpdatesLevelBreaking()); !ok || badge.W < 40 {
								t.Errorf("[%s] breaking badge crushed: %v ok=%v", tag, badge, ok)
							}
							for _, bn := range []string{locales.UpdatesReviewAndInstall(), locales.ActionSkip()} {
								if b, ok := tt.AccessByRole(ui.RoleButton, bn); !ok || b.Offscreen || b.Bounds.X+b.Bounds.W > vp.w+1 {
									t.Errorf("[%s] button %q unreachable: %+v ok=%v", tag, bn, b, ok)
								}
							}
						}
						if sec == "migrations" {
							if b, ok := tt.AccessByRole(ui.RoleButton, locales.SettingsMigrationsOpenGuide()); !ok || b.Offscreen || b.Bounds.X+b.Bounds.W > vp.w+1 {
								t.Errorf("[%s] migration guide button unreachable: %+v ok=%v", tag, b, ok)
							}
						}
					}
				}
				tt.SetLocale("")
				tt.Close()
			}

			// 3. Compact 1048 vs Standard 1280: scan all visible Settings labels including Status cards,
			// Updates, Migrations, and Rules (1280 stays single-line untruncated; 1048 allows legal wraps with zero silent ellipsis).
			for _, w := range []float32{1048, 1280} {
				a := newApp(false)
				a.GoSettings("quality")
				tt := stillTester(a.View, w, 14000)
				tt.SetLocale(loc)
				mobileSettleFrames(tt, 6)
				if w == 1280 && abs32(a.settingsWidth()-796) > 0.5 {
					t.Errorf("[%s/1280] settingsWidth = %.1f, want stable 796", loc, a.settingsWidth())
				}
				assertRenderedSettingsTextReadable(t, tt, a.uiCtx(), fmt.Sprintf("%s/%.0f", loc, w), w, 14000, refH, w == 1280, nil, nil)
				for _, help := range []string{locales.FieldMVCodecHelpHEVC(), locales.FieldReplayGainHelpAlbum(), locales.PlayerSpatialOutputHelp(), locales.SettingsPortableConfigHelp()} {
					if _, ok := tt.Find(help); !ok {
						t.Errorf("[%s/%.0f] missing expected help %q", loc, w, help)
					}
				}
				tt.SetLocale("")
				tt.Close()
			}
		})
	}
}

func TestSettingsWidthWhileGainingSpace(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.ensureSignals()
	var content ui.Element
	tt := stillTester(func() {
		a.sig.ctx = ui.Current()
		content = ui.Column().Style(style.Width(func() style.Length { return style.Px(a.settingsWidth()) }))
	}, 1048, 800)
	defer tt.Close()
	var prev float32
	for w := float32(1048); w <= 1280; w++ {
		tt.Resize(w, 800)
		width := content.LayoutBounds().W
		if width <= 0 || width < prev-.1 || (prev != 0 && width > prev+1.1) {
			t.Fatalf("window %.0f→%.0f: content width %.1f→%.1f", w-1, w, prev, width)
		}
		prev = width
	}
}
