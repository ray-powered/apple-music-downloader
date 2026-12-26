package ui

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func TestRevealDrawerClosingBlocksInputAndReopensCleanly(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("closing_blocks_pointer_keyboard_without_click_through_and_reopens", func(t *testing.T) {
		a, _ := newTestApp(mode.DefaultSettings())
		a.ensureSignals()
		a.PageMotion = true
		open := ui.NewSignal(true)
		var drawerClicks, underClicks int

		var wrapperEl ui.Element
		tt := ui.NewTester(func() {
			ui.Box().Style(style.Width(320), style.Height(200)).Children(func() {
				// Underlying control positioned directly beneath the drawer area to catch
				// any pointer click-through regression while the drawer collapses.
				ui.ButtonBase().Key("under-btn").Label("Underneath Action").Style(
					style.Position(style.Absolute), style.Top(0), style.Left(0), style.Width(320), style.Height(100),
				).OnClick(func() {
					underClicks++
				})

				wrapperEl = ui.Column().Style(
					style.Position(style.Absolute), style.Top(0), style.Left(0), style.Width(320),
				)
				wrapperEl.Children(func() {
					a.revealDrawer("test-drawer", open.Get, uikit.DrawerHeightAnim, uikit.DrawerFadeAnim, style.Padding(8), func(_ func() float32) {
						ui.ButtonBase().Key("drawer-btn").Label("Drawer Action").Style(
							style.Width(280), style.Height(40),
						).OnClick(func() {
							drawerClicks++
						})
					})
				})
			})
		}, 320, 200)
		defer tt.Close()
		tt.Frame()

		// 1. Open state: pointer click and keyboard Enter both hit Drawer Action (not Underneath Action).
		btnRect, ok := tt.Find("Drawer Action")
		if !ok {
			t.Fatal("Drawer Action not found while open")
		}
		visiblePt := ui.Point{X: btnRect.X + btnRect.W/2, Y: btnRect.Y + 4}
		tt.ClickAt(visiblePt)
		tt.Frame()
		if drawerClicks != 1 || underClicks != 0 {
			t.Fatalf("open pointer click = (drawer=%d under=%d), want (1, 0)", drawerClicks, underClicks)
		}
		if err := tt.Focus("Drawer Action"); err != nil {
			t.Fatalf("focus Drawer Action: %v", err)
		}
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if drawerClicks != 2 {
			t.Fatalf("open keyboard Enter clicks = %d, want 2", drawerClicks)
		}

		// 2. Start collapsing (mid-close): focus must retire immediately, and while the
		// collapsing drawer still covers visiblePt, pointer clicks and keyboard input
		// must both be blocked without clicking through to Underneath Action.
		open.Set(false)
		tt.Advance(20 * time.Millisecond)

		if tt.Focused("Drawer Action") {
			t.Fatal("closing drawer retained keyboard focus")
		}
		if wb := wrapperEl.Bounds(); !wb.Contains(visiblePt) {
			t.Fatalf("test setup error: collapsing drawer %v no longer covers %v", wb, visiblePt)
		}
		tt.ClickAt(visiblePt)
		if drawerClicks != 2 {
			t.Fatalf("closing drawer accepted pointer click: clicks = %d, want 2", drawerClicks)
		}
		if underClicks != 0 {
			t.Fatalf("closing drawer let pointer click pass through to underlying layer: underClicks = %d, want 0", underClicks)
		}
		tt.Key(0, ui.KeyEnter)
		tt.Key(0, ui.KeySpace)
		if drawerClicks != 2 {
			t.Fatalf("closing drawer accepted keyboard activation: clicks = %d, want 2", drawerClicks)
		}

		// 3. Reverse re-open mid-close: interactivity must fully restore for both click and keyboard.
		open.Set(true)
		tt.Advance(300 * time.Millisecond)
		tt.Frame()

		if err := tt.Click("Drawer Action"); err != nil {
			t.Fatalf("click Drawer Action after reopen: %v", err)
		}
		tt.Frame()
		if drawerClicks != 3 {
			t.Fatalf("reopened drawer pointer click count = %d, want 3", drawerClicks)
		}
		if err := tt.Focus("Drawer Action"); err != nil {
			t.Fatalf("focus Drawer Action after reopen: %v", err)
		}
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if drawerClicks != 4 {
			t.Fatalf("reopened drawer keyboard Enter count = %d, want 4", drawerClicks)
		}
	})

	t.Run("media_cdn_optimizer_closing_blocks_retest_request", func(t *testing.T) {
		var optStarts atomic.Int32
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"POST /api/v1/config/media-cdn/optimize": func(w http.ResponseWriter, _ *http.Request) {
				optStarts.Add(1)
				testkit.Reply(w, http.StatusOK, client.MediaCDNOptimizeSnapshot{State: "completed", Benchmarked: 2, Discovered: 2})
			},
		})
		a.PageMotion = true
		a.GoSettings("network")
		tt := ui.NewTester(a.View, 1280, 900)
		defer tt.Close()
		run(func() bool { return a.Store.Config.Values != nil && !a.Store.Server.Read.IsZero() })
		for range 6 {
			tt.Frame()
		}

		a.set.CdnOptOpen = true
		a.Store.Config.MediaCDNOptimize.Snapshot = client.MediaCDNOptimizeSnapshot{
			State:       "completed",
			Benchmarked: 2,
			Discovered:  2,
			Presets: []client.MediaCDNPreset{
				{ID: "fast", IPs: []string{"1.2.3.4"}, Value: "1.2.3.4", Recommended: true},
			},
		}
		a.Sync()
		tt.Advance(400 * time.Millisecond)
		tt.Frame()

		retestRect, ok := tt.Find(locales.CdnOptRetest())
		if !ok {
			t.Fatalf("Retest button not found while drawer open in %q", tt.Texts())
		}

		// Close drawer and click the fading Retest button mid-collapse.
		a.set.CdnOptOpen = false
		a.Sync()
		tt.Advance(60 * time.Millisecond)
		tt.Frame()

		tt.ClickAt(ui.Point{X: retestRect.X + retestRect.W/2, Y: retestRect.Y + retestRect.H/2})
		tt.Frame()
		if got := optStarts.Load(); got != 0 {
			t.Fatalf("closing media-cdn-optimizer drawer still started %d optimize requests, want 0", got)
		}
	})
}
