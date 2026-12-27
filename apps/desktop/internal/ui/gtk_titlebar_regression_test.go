//go:build !js

package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

var gtkRightTitleBar = ui.TitleBar{Height: 52, Right: 112, ControlsRight: 10, Bottom: 52}

func assertClearsRightWindowButtons(t *testing.T, label string, b ui.Rect, winW float32, bar ui.TitleBar) {
	t.Helper()
	maxRight := winW - (bar.Right + uikit.CaptionGap)
	if b.X+b.W > maxRight+0.5 {
		t.Fatalf("%s overlaps right window buttons: right=%.1f > %.1f (bounds=%+v winW=%.0f bar=%+v)",
			label, b.X+b.W, maxRight, b, winW, bar)
	}
}

func TestGTKTitleBarSetupCloseAndSkipClearWindowButtons(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("remote setup close button", func(t *testing.T) {
		const winW = float32(1280)
		a, _, tt, _, _ := setupApp(t, remoteSettings(), mode.Remote)
		defer tt.Close()
		tt.SetTitleBar(gtkRightTitleBar)
		tt.Frame()

		closeNode, ok := tt.AccessByRole(ui.RoleButton, locales.ActionClose())
		if !ok || closeNode.Offscreen {
			t.Fatalf("missing setup Close button")
		}
		assertClearsRightWindowButtons(t, "setup-close", closeNode.Bounds, winW, gtkRightTitleBar)

		// Without right-side controls (macOS), Close keeps its 18 DIP trailing pad.
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78})
		tt.Frame()
		closeNode, ok = tt.AccessByRole(ui.RoleButton, locales.ActionClose())
		if !ok || closeNode.Offscreen {
			t.Fatalf("missing setup Close button on macOS titlebar")
		}
		gotRight := closeNode.Bounds.X + closeNode.Bounds.W
		if wantRight := winW - 18; gotRight < wantRight-1 || gotRight > wantRight+1 {
			t.Fatalf("macOS setup-close right=%.1f, want ~%.1f (bounds=%+v)", gotRight, wantRight, closeNode.Bounds)
		}
		_ = a
	})

	t.Run("release welcome skip button", func(t *testing.T) {
		const winW = float32(1280)
		s := mode.DefaultSettings()
		s.Mode = mode.Standalone
		a, _ := newTestApp(s)
		a.AppVersion = "v2.8.0"
		a.Store.Upgrades.Loaded = true
		a.Store.Upgrades.Tools = []client.UpgradeTool{
			{
				ID:         client.UpgradeToolFaststartM4A,
				MinVersion: "2.5.0",
				State:      client.UpgradeStateIdle,
				Options:    client.UpgradeOptions{Scope: client.UpgradeScopeDB, PreserveModTime: client.UpgradeBoolPtr(true)},
				Probe:      &client.UpgradeProbeSummary{Scanned: 1420, Actionable: 312, Compliant: 1108, Scope: client.UpgradeScopeDB},
			},
		}
		a.OpenReleaseUpgrade(true, nil, true, true)
		tt := stillTester(a.View, winW, 800)
		defer tt.Close()
		tt.SetTitleBar(gtkRightTitleBar)
		tt.Frame()

		skipNode, ok := tt.AccessByRole(ui.RoleButton, locales.UpgradeWelcomeSkip())
		if !ok || skipNode.Offscreen {
			t.Fatalf("missing release welcome Skip button: texts=%q", tt.Texts())
		}
		assertClearsRightWindowButtons(t, "skip-welcome", skipNode.Bounds, winW, gtkRightTitleBar)
	})
}

func TestGTKTitleBarNarrowDesktopWindowClearsControls(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("non-album screen starts below titlebar", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Go(ScreenRecognize)
		tt := stillTester(a.View, 580, 700)
		defer tt.Close()
		tt.SetTitleBar(gtkRightTitleBar)
		tt.Frame()

		heading, ok := tt.Find(locales.NavRecognize())
		if !ok {
			t.Fatalf("missing Recognize heading: texts=%q", tt.Texts())
		}
		if heading.Y < gtkRightTitleBar.Height-0.5 {
			t.Fatalf("Recognize heading under GTK titlebar: Y=%.1f < %.1f (bounds=%+v)",
				heading.Y, gtkRightTitleBar.Height, heading)
		}
	})

	t.Run("album titlebar actions clear right buttons", func(t *testing.T) {
		const winW = float32(580)
		a, _ := newTestApp(remoteSettings())
		a.Screen = ScreenAlbum
		a.trail = []Screen{ScreenHome}
		a.Store.Search.Album.ID = "1857845141"
		a.Store.Search.Album.Status = store.SearchReady
		a.Store.Search.Album.Hit = client.SearchHit{Type: "album", ID: "1857845141", Name: "Suisei", ArtistName: "Hoshimachi Suisei", URL: "https://music.apple.com/jp/album/1857845141"}
		a.Store.Search.Album.Album = client.Album{
			ID: "1857845141", Title: "Suisei", ArtistName: "Hoshimachi Suisei", Storefront: "jp", TrackCount: 1,
			Tracks: []client.AlbumTrack{{ID: "1857845142", TrackNumber: 1, Name: "Suisei", DurationMS: 225000}},
		}
		tt := stillTester(a.View, winW, 700)
		defer tt.Close()
		tt.SetTitleBar(gtkRightTitleBar)
		tt.Advance(200 * time.Millisecond)

		var checked int
		for _, node := range tt.AccessAll() {
			if (node.Role != ui.RoleButton && node.Role != ui.RoleMenuButton) || node.Offscreen || node.Bounds.W <= 0 || node.Bounds.H <= 0 {
				continue
			}
			if node.Bounds.Y < gtkRightTitleBar.Height && node.Bounds.X > winW/2 {
				assertClearsRightWindowButtons(t, "album-action:"+node.Name, node.Bounds, winW, gtkRightTitleBar)
				checked++
			}
		}
		if checked == 0 {
			t.Fatalf("expected at least one right-side album titlebar action button to inspect")
		}
	})
}

func TestGTKTitleBarNarrowNowPlayingClearsControls(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	const winW = float32(640)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "t1", Title: "Chatter Chatter", Artist: "Houshou Marine"}}, listening.Start{})
	p.Update(listening.Status{ID: "t1", Playing: true, Duration: 3 * time.Minute})
	p.Expanded.Set(true)
	p.TogglePortraitPane(queuePane)

	tt := stillTester(a.View, winW, 560)
	defer tt.Close()
	tt.SetTitleBar(gtkRightTitleBar)
	tt.Advance(400 * time.Millisecond)

	collapse, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerCollapse())
	if !ok || collapse.Offscreen {
		t.Fatalf("missing portrait collapse button in narrow Now Playing")
	}
	assertClearsRightWindowButtons(t, "portrait-collapse", collapse.Bounds, winW, gtkRightTitleBar)

	toggle, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerPause())
	if !ok || toggle.Offscreen {
		t.Fatalf("missing portrait pause button in narrow Now Playing")
	}
	assertClearsRightWindowButtons(t, "portrait-toggle", toggle.Bounds, winW, gtkRightTitleBar)
}

func TestGTKTitleBarDialogStaysBelowTitleBar(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a := settingsWindowApp()
	a.GoSettings("rules")
	a.OpenRuleSheet("")
	tt := stillTester(a.View, 820, 560)
	defer tt.Close()
	tt.SetTitleBar(gtkRightTitleBar)
	mobileSettleFrames(tt, 6)

	panel, ok := tt.AccessByRole(ui.RoleDialog, "")
	if !ok || panel.Offscreen {
		t.Fatalf("missing rule dialog panel")
	}
	if panel.Bounds.Y < gtkRightTitleBar.Height-0.5 {
		t.Fatalf("dialog panel extends under GTK titlebar: Y=%.1f < %.1f (bounds=%+v)",
			panel.Bounds.Y, gtkRightTitleBar.Height, panel.Bounds)
	}
}
