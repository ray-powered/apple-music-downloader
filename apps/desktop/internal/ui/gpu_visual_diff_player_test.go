//go:build !js

package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/SyngUp/amcore-hiro-go/player/spatial"
	"github.com/SyngUp/amcore-hiro-go/subtitles"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/playerstate"
	"amdl/apps/desktop/locales"
	"amdl/internal/playerrpc"
)

func init() {
	gpuDiffRegisterExtraSuite(runGPUDiffExtraPlayerSuites)
}

func gpuDiffExtraPlayerIssue(sess *gpuDiffSession, sceneBaseID, kind, msg string, b *ui.Rect) bool {
	wantID := sceneBaseID + sess.themeSuffix
	if len(sess.records) == 0 || sess.records[len(sess.records)-1].ID != wantID {
		return false
	}
	var rect *gpuDiffRect
	if b != nil {
		r := roundGPUDiffRect(*b)
		rect = &r
	}
	rec := &sess.records[len(sess.records)-1]
	rec.Issues = append(rec.Issues, gpuDiffInvariantIssue{Kind: kind, Message: msg, Bounds: rect})
	if !sess.listing && sess.outDir != "" {
		if raw, err := json.MarshalIndent(*rec, "", "  "); err == nil {
			_ = os.WriteFile(filepath.Join(sess.outDir, rec.ID+".json"), append(raw, '\n'), 0o644)
		}
	}
	return true
}

func gpuDiffVisibleButton(tt *ui.Tester, label string) (ui.AccessInfo, bool) {
	for _, role := range []ui.AccessRole{ui.RoleButton, ui.RolePopUpButton} {
		if info, ok := tt.AccessByRole(role, label); ok && !info.Offscreen && !info.Disabled && info.Bounds.W > 0 && info.Bounds.H > 0 {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

func gpuDiffVisibleSelectableOption(tt *ui.Tester, label string) (ui.AccessInfo, bool) {
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleListItem && info.Selectable && info.Name == label && !info.Offscreen && info.Bounds.W > 0 && info.Bounds.H > 0 {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

func gpuDiffRichAudioPlayerApp(t *testing.T, theme string, withSpatial bool) (*App, *gpuDiffArtTracker, string) {
	t.Helper()
	a, art, coverURL := gpuDiffNewPlayerApp(t, theme, false, withSpatial)
	tracks := []listening.Track{
		{ID: "t1", Title: "Haruhikage", Artist: "MyGO!!!!!", Album: "Meisekiha", ArtistID: "15700001", AlbumID: "17000001", Storefront: "jp", Cover: coverURL, Duration: 245 * time.Second},
		{ID: "t2", Title: "Mayoiuta", Artist: "MyGO!!!!!", Album: "Meisekiha", ArtistID: "15700001", AlbumID: "17000001", Storefront: "jp", Cover: coverURL, Duration: 212 * time.Second},
		{ID: "t3", Title: "Hekitenbansou", Artist: "MyGO!!!!!", Album: "Meisekiha", ArtistID: "15700001", AlbumID: "17000001", Storefront: "jp", Cover: coverURL, Duration: 230 * time.Second},
	}
	st := a.Player.State.Peek()
	a.Player.Begin(tracks, listening.Start{Volume: st.Volume})
	a.Player.Update(st)
	lines := make([]listening.Line, 24)
	for i := range lines {
		lines[i] = listening.Line{
			Text:          fmt.Sprintf("Line %02d — 春日影が空に響く", i+1),
			Pronunciation: fmt.Sprintf("Line %02d — Haruhikage ga sora ni hibiku", i+1),
			Translation:   fmt.Sprintf("Line %02d — Spring sunlight echoes in the sky", i+1),
			At:            time.Duration(i*5) * time.Second,
		}
	}
	a.Player.Lines.Set(lines)
	a.Player.TrackStreams = func(context.Context, listening.Track) ([]playerstate.TrackStream, error) {
		return []playerstate.TrackStream{
			{Slot: playerstate.SlotAtmosEC3, Codec: "ec3", BitRate: 768000, SampleRate: 48000},
			{Slot: playerstate.SlotHiRes, Codec: "alac", BitDepth: 24, SampleRate: 96000},
			{Slot: playerstate.SlotLossless, Codec: "alac", BitDepth: 16, SampleRate: 44100},
			{Slot: playerstate.SlotHigh, Codec: "aac", BitRate: 256000, SampleRate: 44100},
		}, nil
	}
	return a, art, coverURL
}

func gpuDiffRichMVPlayerApp(t *testing.T, theme string) (*App, *gpuDiffArtTracker) {
	t.Helper()
	a, art, coverURL := gpuDiffNewPlayerApp(t, theme, true, false)
	p := a.Player
	p.SwitchVideoQuality = func(sel string) { p.VideoStreamID.Set(sel) }
	p.SwitchVideoAudio = func(group string) { p.VideoAudioGroup.Set(group) }
	p.SelectVideoSubtitle = func(id string) { p.VideoSubtitleID.Set(id) }
	p.ToggleVideoWindow = func() {}
	p.ToggleFullscreen = func() { p.Fullscreen.Set(!p.Fullscreen.Peek()) }
	tracks := []listening.Track{
		{ID: "mv-1001", Title: "Haruhikage (Official Music Video)", Artist: "MyGO!!!!!", Album: "Meisekiha", Cover: coverURL, Duration: 245 * time.Second, IsVideo: true},
		{ID: "mv-1002", Title: "Mayoiuta (Official Music Video)", Artist: "MyGO!!!!!", Album: "Meisekiha", Cover: coverURL, Duration: 212 * time.Second, IsVideo: true},
	}
	p.Begin(tracks, listening.Start{Volume: 0.8})
	p.Update(listening.Status{
		ID: "mv-1001", Playing: true, Codec: "h265",
		Position: 14 * time.Second, Duration: 245 * time.Second, Volume: 0.8,
		Signal: playerstate.Signal{Quality: "2160p", SampleRate: 48000},
	})
	p.VideoQuality.Set("local")
	p.VideoStreamID.Set("local")
	p.VideoStreams.Set([]playerrpc.VideoStreamOption{
		{ID: "local", Protocol: "local", Quality: "1080p", VideoCodec: "hvc1", VideoRange: "PQ", Width: 1920, Height: 1080, Bandwidth: 12_000_000},
		{ID: "hls:2160-hevc", Protocol: "hls", Quality: "2160p", VideoCodec: "hvc1", Width: 3840, Height: 2160, Bandwidth: 18_000_000},
		{ID: "hls:1080-hevc", Protocol: "hls", Quality: "1080p", VideoCodec: "hvc1", Width: 1920, Height: 1080, Bandwidth: 8_000_000},
		{ID: "hls:1080-avc", Protocol: "hls", Quality: "1080p", VideoCodec: "avc1", Width: 1920, Height: 1080, Bandwidth: 6_000_000},
	})
	p.VideoAudioGroup.Set("audio-atmos")
	p.VideoAudioTracks.Set([]playerrpc.VideoAudioOption{
		{GroupID: "audio-atmos", Label: "Dolby Atmos", Spec: "768 kbps"},
		{GroupID: "audio-stereo", Label: "AAC", Spec: "256 kbps"},
	})
	p.VideoSubtitles.Set([]playerrpc.VideoSubtitleOption{
		{ID: "en", Name: "English", Language: "en"},
		{ID: "ja", Name: "Japanese", Language: "ja"},
	})
	p.VideoSubtitleID.Set("en")
	p.VideoSubtitleCues.Set([]subtitles.Cue{{Start: 12 * time.Second, End: 18 * time.Second, Text: "Cinema narrow subtitle"}})
	p.Expanded.Set(true)
	return a, art
}

func runGPUDiffExtraPlayerSuites(sess *gpuDiffSession, theme string) {
	t := sess.t
	scale := sess.scale

	// 1. Mini player surfaces: sidebar volume/queue popovers, collapsed-sidebar titlebar mini, mobile mini bar.
	if sess.wantSuite("desktop", []string{"player", "mini", "actions", "modals"}, "player-mini-volume-1280", "player-mini-queue-1280", "player-titlebar-mini-1280") {
		a, art, _ := gpuDiffRichAudioPlayerApp(t, theme, false)
		a.Go(ScreenHome)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 6)

		if sess.wantSuite("desktop", []string{"player", "mini", "actions", "modals"}, "player-mini-volume-1280") {
			volBtn, ok := gpuDiffVisibleButton(tt, locales.PlayerVolume())
			if !ok {
				t.Fatalf("player-mini-volume-1280 (%s): missing sidebar %q button", gpuDiffLocale(), locales.PlayerVolume())
			}
			tt.ClickAt(volBtn.Bounds.Center())
			gpuDiffSettle(tt, 4)
			if sl, ok := tt.AccessByRole(ui.RoleSlider, locales.PlayerVolume()); !ok || sl.Offscreen || sl.Bounds.W <= 0 {
				t.Fatalf("player-mini-volume-1280 (%s): volume popover slider did not open", gpuDiffLocale())
			}
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "player-mini-volume-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "mini", "actions", "modals"},
				Description: "Desktop 1280x800 sidebar mini player volume popover open",
				Width:       1280, Height: 800, Theme: theme,
			})
		}

		if sess.wantSuite("desktop", []string{"player", "mini", "actions", "modals"}, "player-mini-queue-1280") {
			qBtn, ok := gpuDiffVisibleButton(tt, locales.PlayerQueue())
			if !ok {
				t.Fatalf("player-mini-queue-1280 (%s): missing sidebar %q button", gpuDiffLocale(), locales.PlayerQueue())
			}
			tt.ClickAt(qBtn.Bounds.Center())
			gpuDiffSettle(tt, 4)
			if !tt.HasText("Mayoiuta") {
				t.Fatalf("player-mini-queue-1280 (%s): mini queue popover missing queued track", gpuDiffLocale())
			}
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "player-mini-queue-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "mini", "actions", "modals"},
				Description: "Desktop 1280x800 sidebar mini player queue popover open",
				Width:       1280, Height: 800, Theme: theme, KeyTexts: []string{"Mayoiuta"},
			})
			tt.ClickAt(qBtn.Bounds.Center())
			gpuDiffSettle(tt, 3)
		}

		if sess.wantSuite("desktop", []string{"player", "mini", "actions"}, "player-titlebar-mini-1280") {
			hideBtn, ok := gpuDiffVisibleButton(tt, locales.SidebarHide())
			if !ok {
				t.Fatalf("player-titlebar-mini-1280 (%s): missing %q button", gpuDiffLocale(), locales.SidebarHide())
			}
			tt.ClickAt(hideBtn.Bounds.Center())
			gpuDiffSettle(tt, 6)
			nowBtn, okNow := gpuDiffVisibleButton(tt, locales.PlayerNow())
			_, okPause := gpuDiffVisibleButton(tt, locales.PlayerPause())
			if !okNow || !okPause || nowBtn.Bounds.Y > 56 {
				t.Fatalf("player-titlebar-mini-1280 (%s): titlebar mini player not rendered in top band (now=%v %+v pause=%v)", gpuDiffLocale(), okNow, nowBtn.Bounds, okPause)
			}
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "player-titlebar-mini-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "mini", "actions"},
				Description: "Desktop 1280x800 title-bar mini player after collapsing sidebar",
				Width:       1280, Height: 800, Theme: theme, KeyTexts: []string{"Haruhikage"},
			})
		}
		tt.Close()
	}

	if sess.wantSuite("mobile", []string{"mobile", "player", "mini", "actions"}, "player-mobile-bar-390") {
		a, art, _ := gpuDiffRichAudioPlayerApp(t, theme, false)
		a.Go(ScreenHome)
		tt := ui.NewTester(a.View, 390, 844)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 6)
		nowBtn, okNow := gpuDiffVisibleButton(tt, locales.PlayerNow())
		_, okPause := gpuDiffVisibleButton(tt, locales.PlayerPause())
		_, okNext := gpuDiffVisibleButton(tt, locales.PlayerNext())
		if !okNow || !okPause || !okNext {
			t.Fatalf("player-mobile-bar-390 (%s): mobile mini bar missing controls now=%v pause=%v next=%v", gpuDiffLocale(), okNow, okPause, okNext)
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "player-mobile-bar-390", Group: "mobile", Kind: "screen", Tags: []string{"mobile", "player", "mini"},
			Description: "Mobile 390x844 mini player bar above bottom tab bar",
			Width:       390, Height: 844, Theme: theme, KeyTexts: []string{"Haruhikage"},
		})
		tt.ClickAt(nowBtn.Bounds.Center())
		gpuDiffSettle(tt, 5)
		if !a.Player.Expanded.Peek() {
			t.Fatalf("player-mobile-bar-390 (%s): clicking mobile mini bar did not expand player", gpuDiffLocale())
		}
		tt.Close()
	}

	// 2. Audio fullscreen deck: Lyric options (wide + portrait regression), Audio More codecs, Credits links, Portrait 600x800 volume clearance.
	if sess.wantSuite("desktop", []string{"player", "lyrics", "quality", "credits", "modals", "actions"}, "player-lyric-options-1280", "player-quality-more-1280", "player-credits-links-1280") {
		a, art, _ := gpuDiffRichAudioPlayerApp(t, theme, true)
		a.Player.Expanded.Set(true)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 6)
		tt.MoveTo(ui.Point{X: 640, Y: 400})
		gpuDiffSettle(tt, 5)

		if sess.wantSuite("desktop", []string{"player", "lyrics", "modals", "actions"}, "player-lyric-options-1280") {
			btn, ok := gpuDiffVisibleButton(tt, locales.PlayerLyricDetail())
			if !ok {
				t.Fatalf("player-lyric-options-1280 (%s): missing %q button", gpuDiffLocale(), locales.PlayerLyricDetail())
			}
			tt.ClickAt(btn.Bounds.Center())
			gpuDiffSettle(tt, 4)
			trOpt, okTr := gpuDiffVisibleSelectableOption(tt, locales.PlayerTranslation())
			_, okPr := gpuDiffVisibleSelectableOption(tt, locales.PlayerPronunciation())
			if !okTr || !okPr {
				t.Fatalf("player-lyric-options-1280 (%s): lyric options popover did not open (tr=%v pr=%v)", gpuDiffLocale(), okTr, okPr)
			}
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "player-lyric-options-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "lyrics", "modals", "actions"},
				Description: "Desktop 1280x800 Now Playing lyric detail options popover open",
				Width:       1280, Height: 800, Theme: theme, KeyTexts: []string{locales.PlayerTranslation(), locales.PlayerPronunciation()},
			})
			tt.ClickAt(trOpt.Bounds.Center())
			gpuDiffSettle(tt, 4)
			if a.Settings.LyricDetail != "translation" {
				t.Fatalf("player-lyric-options-1280 (%s): LyricDetail = %q, want translation", gpuDiffLocale(), a.Settings.LyricDetail)
			}
		}

		if sess.wantSuite("desktop", []string{"player", "quality", "modals", "actions"}, "player-quality-more-1280") {
			badgeLbl, _ := playbackQualitySpec("ec3", 0, 48000, 768000)
			qBtn, ok := gpuDiffVisibleButton(tt, badgeLbl)
			if !ok {
				qBtn, ok = gpuDiffVisibleButton(tt, locales.PlayerAudioQuality())
			}
			if !ok {
				t.Fatalf("player-quality-more-1280 (%s): missing audio quality trigger %q", gpuDiffLocale(), badgeLbl)
			}
			tt.ClickAt(qBtn.Bounds.Center())
			gpuDiffSettle(tt, 4)
			moreBtn, ok := gpuDiffVisibleButton(tt, locales.PlayerMoreCodecs())
			if !ok {
				t.Fatalf("player-quality-more-1280 (%s): missing %q row in quality menu", gpuDiffLocale(), locales.PlayerMoreCodecs())
			}
			tt.ClickAt(moreBtn.Bounds.Center())
			gpuDiffSettle(tt, 4)
			if _, okBack := gpuDiffVisibleButton(tt, locales.PlayerMoreCodecs()); !okBack || !tt.HasText(locales.PlayerHiddenInMore()) {
				t.Fatalf("player-quality-more-1280 (%s): More codecs subview did not open", gpuDiffLocale())
			}
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "player-quality-more-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "quality", "modals", "actions"},
				Description: "Desktop 1280x800 Now Playing audio More codecs subview open",
				Width:       1280, Height: 800, Theme: theme, KeyTexts: []string{locales.PlayerMoreCodecs(), locales.PlayerHiddenInMore()},
			})
			tt.Key(0, ui.KeyEscape)
			gpuDiffSettle(tt, 3)
		}

		if sess.wantSuite("desktop", []string{"player", "credits", "actions"}, "player-credits-links-1280") {
			artistLink, okA := tt.AccessByRole(ui.RoleLink, "MyGO!!!!!")
			albumLink, okB := tt.AccessByRole(ui.RoleLink, "Meisekiha")
			if !okA || artistLink.Offscreen || !okB || albumLink.Offscreen {
				t.Fatalf("player-credits-links-1280 (%s): missing clickable credit links artist=%v album=%v", gpuDiffLocale(), okA, okB)
			}
			tt.MoveTo(artistLink.Bounds.Center())
			gpuDiffSettle(tt, 3)
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "player-credits-links-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "credits", "actions"},
				Description: "Desktop 1280x800 Now Playing interactive artist/album credits links hovered",
				Width:       1280, Height: 800, Theme: theme, KeyTexts: []string{"MyGO!!!!!", "Meisekiha"},
			})
			tt.ClickAt(artistLink.Bounds.Center())
			gpuDiffSettle(tt, 4)
			if a.Player.Expanded.Peek() || a.Screen != ScreenHome || a.Store.Search.Artist.ID != "15700001" || !a.Player.Playing() {
				t.Fatalf("player-credits-links-1280 (%s): artist link failed: expanded=%v screen=%v artist=%q playing=%v", gpuDiffLocale(), a.Player.Expanded.Peek(), a.Screen, a.Store.Search.Artist.ID, a.Player.Playing())
			}
		}
		tt.Close()
	}

	if sess.wantSuite("mobile", []string{"mobile", "player", "lyrics", "modals", "actions"}, "mobile-player-lyric-options-390") {
		a, art, _ := gpuDiffRichAudioPlayerApp(t, theme, true)
		a.Player.Expanded.Set(true)
		tt := ui.NewTester(a.View, 390, 844)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 6)
		lyrBtn, ok := gpuDiffVisibleButton(tt, locales.PlayerLyrics())
		if !ok {
			t.Fatalf("mobile-player-lyric-options-390 (%s): missing portrait %q button", gpuDiffLocale(), locales.PlayerLyrics())
		}
		tt.ClickAt(lyrBtn.Bounds.Center())
		gpuDiffSettle(tt, 5)
		optBtn, okOpt := gpuDiffVisibleButton(tt, locales.PlayerLyricDetail())
		if okOpt {
			tt.ClickAt(optBtn.Bounds.Center())
			gpuDiffSettle(tt, 4)
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "mobile-player-lyric-options-390", Group: "mobile", Kind: "action", Tags: []string{"mobile", "player", "lyrics", "modals", "actions"},
			Description: "Mobile 390x844 portrait Lyrics pane after clicking Lyric detail options",
			Width:       390, Height: 844, Theme: theme, KeyTexts: []string{locales.PlayerTranslation()},
		})
		// Baseline keeps portrait lyric options broken; record a structured issue instead of aborting capture.
		if !okOpt {
			gpuDiffExtraPlayerIssue(sess, "mobile-player-lyric-options-390", "missing-control", fmt.Sprintf("portrait %q trigger missing", locales.PlayerLyricDetail()), nil)
		} else if _, opened := gpuDiffVisibleSelectableOption(tt, locales.PlayerTranslation()); !opened {
			gpuDiffExtraPlayerIssue(sess, "mobile-player-lyric-options-390", "interaction-no-effect", fmt.Sprintf("clicking portrait %q did not open options menu", locales.PlayerLyricDetail()), &optBtn.Bounds)
		}
		tt.Close()
	}

	if sess.wantSuite("mobile", []string{"mobile", "player", "layout"}, "mobile-player-portrait-600") {
		a, art, _ := gpuDiffRichAudioPlayerApp(t, theme, false)
		a.Player.Expanded.Set(true)
		tt := ui.NewTester(a.View, 600, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 6)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "mobile-player-portrait-600", Group: "mobile", Kind: "screen", Tags: []string{"mobile", "player", "layout"},
			Description: "Narrow 600x800 portrait player checking volume slider clearance above dock",
			Width:       600, Height: 800, Theme: theme,
		})
		vol, okV := tt.AccessByRole(ui.RoleSlider, locales.PlayerVolume())
		lyr, okL := tt.AccessByRole(ui.RoleButton, locales.PlayerLyrics())
		if okV && okL && vol.Bounds.Y+vol.Bounds.H > lyr.Bounds.Y-4 {
			gpuDiffExtraPlayerIssue(sess, "mobile-player-portrait-600", "control-overlap", fmt.Sprintf("volume slider (bottom=%.1f) collides with portrait dock %q (top=%.1f)", vol.Bounds.Y+vol.Bounds.H, locales.PlayerLyrics(), lyr.Bounds.Y), &vol.Bounds)
		}
		tt.Close()
	}

	// 3. Spatial Stage: real 3D orb projection click to Solo a floating sound object.
	if sess.wantSuite("desktop", []string{"player", "spatial", "actions"}, "player-spatial-orb-solo-1280") {
		a, art, _ := gpuDiffNewPlayerApp(t, theme, true, true)
		a.Player.Expanded.Set(true)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 6)
		tt.MoveTo(ui.Point{X: 640, Y: 400})
		gpuDiffSettle(tt, 4)
		spBtn, ok := gpuDiffVisibleButton(tt, locales.PlayerSpatial())
		if !ok {
			t.Fatalf("player-spatial-orb-solo-1280 (%s): missing %q button", gpuDiffLocale(), locales.PlayerSpatial())
		}
		tt.ClickAt(spBtn.Bounds.Center())
		gpuDiffSettle(tt, 6)
		snap, okSnap := a.Player.State.Peek().Spatial.Scene()
		if !okSnap {
			t.Fatalf("player-spatial-orb-solo-1280 (%s): missing spatial snapshot", gpuDiffLocale())
		}
		const targetIdx = 10
		obj := snap.Object[targetIdx]
		cam := buildSpatialCamera(ui.Rect{W: 1280, H: 800}, false, 0.0, 0.52, 9.3, 1.0, vec3{}, spatial.Orientation{})
		sx, sy, _, _, projOK := cam.Project(vec3{X: obj.X * spatialMixRadius, Y: obj.Y * spatialMixRadius, Z: obj.Z * spatialMixRadius})
		if !projOK {
			t.Fatalf("player-spatial-orb-solo-1280 (%s): failed to project orb %d", gpuDiffLocale(), targetIdx)
		}
		tt.ClickAt(ui.Point{X: sx, Y: sy})
		gpuDiffSettle(tt, 4)
		mix := a.Player.State.Peek().Spatial.ObjectMix()
		_, okRestore := gpuDiffVisibleButton(tt, locales.PlayerSpatialRestoreAll())
		chTarget, okChTarget := tt.AccessByRole(ui.RoleButton, locales.PlayerSpatialObjectLabel(targetIdx+1))
		chOther, okChOther := tt.AccessByRole(ui.RoleButton, locales.PlayerSpatialObjectLabel(1))
		if !mix.Soloed(targetIdx) || !okRestore || !okChTarget || !chTarget.Checked || !okChOther || chOther.Checked {
			t.Fatalf("player-spatial-orb-solo-1280 (%s): orb %d click did not solo (pt=%.1f,%.1f mix=%+v restore=%v ch11=%v/%v ch1=%v/%v)", gpuDiffLocale(), targetIdx, sx, sy, mix, okRestore, okChTarget, chTarget.Checked, okChOther, chOther.Checked)
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "player-spatial-orb-solo-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "spatial", "actions"},
			Description: "Desktop 1280x800 Spatial Stage after clicking 3D floating orb to Solo",
			Width:       1280, Height: 800, Theme: theme, KeyTexts: []string{locales.PlayerSpatialRestoreAll()},
		})
		tt.Close()
	}

	// 4. MV Video Player Deck: desktop popovers (Quality, More codecs, Captions) + narrow regressions (390 deck/queue, 360 More codecs).
	if sess.wantSuite("desktop", []string{"player", "mv", "quality", "modals", "actions"}, "player-mv-quality-1280", "player-mv-more-codecs-1280", "player-mv-captions-1280") {
		a, art := gpuDiffRichMVPlayerApp(t, theme)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 6)
		tt.MoveTo(ui.Point{X: 640, Y: 400})
		gpuDiffSettle(tt, 4)

		if sess.wantSuite("desktop", []string{"player", "mv", "quality", "modals", "actions"}, "player-mv-quality-1280", "player-mv-more-codecs-1280") {
			qBtn, ok := gpuDiffVisibleButton(tt, locales.PlayerVideoQuality())
			if !ok {
				t.Fatalf("player-mv-quality-1280 (%s): missing %q button", gpuDiffLocale(), locales.PlayerVideoQuality())
			}
			tt.ClickAt(qBtn.Bounds.Center())
			gpuDiffSettle(tt, 4)
			moreBtn, okMore := gpuDiffVisibleButton(tt, locales.PlayerMoreCodecs())
			if !okMore || !tt.HasText("Dolby Atmos") {
				t.Fatalf("player-mv-quality-1280 (%s): quality popover missing More codecs or audio tracks", gpuDiffLocale())
			}
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "player-mv-quality-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "mv", "quality", "modals", "actions"},
				Description: "Desktop 1280x800 MV player quality & audio track popover open",
				Width:       1280, Height: 800, Theme: theme, KeyTexts: []string{locales.PlayerMoreCodecs(), "Dolby Atmos"},
			})
			if sess.wantSuite("desktop", []string{"player", "mv", "quality", "modals", "actions"}, "player-mv-more-codecs-1280") {
				tt.ClickAt(moreBtn.Bounds.Center())
				gpuDiffSettle(tt, 4)
				if !tt.HasText("4K") {
					t.Fatalf("player-mv-more-codecs-1280 (%s): MV More codecs list missing 4K option", gpuDiffLocale())
				}
				sess.capture(tt, gpuDiffCaptureOpts{
					ID: "player-mv-more-codecs-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "mv", "quality", "modals", "actions"},
					Description: "Desktop 1280x800 MV player More codecs subview open",
					Width:       1280, Height: 800, Theme: theme, KeyTexts: []string{locales.PlayerMoreCodecs(), "4K"},
				})
			}
			tt.Key(0, ui.KeyEscape)
			gpuDiffSettle(tt, 3)
		}

		if sess.wantSuite("desktop", []string{"player", "mv", "modals", "actions"}, "player-mv-captions-1280") {
			ccBtn, ok := gpuDiffVisibleButton(tt, locales.PlayerCaptions())
			if !ok {
				t.Fatalf("player-mv-captions-1280 (%s): missing %q button", gpuDiffLocale(), locales.PlayerCaptions())
			}
			tt.ClickAt(ccBtn.Bounds.Center())
			gpuDiffSettle(tt, 4)
			if !tt.HasText("Japanese") || !tt.HasText("Cinema narrow subtitle") {
				t.Fatalf("player-mv-captions-1280 (%s): captions popover or subtitle overlay missing", gpuDiffLocale())
			}
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "player-mv-captions-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "mv", "modals", "actions"},
				Description: "Desktop 1280x800 MV player captions popover and live subtitle overlay",
				Width:       1280, Height: 800, Theme: theme, KeyTexts: []string{"Japanese", "Cinema narrow subtitle"},
			})
		}
		tt.Close()
	}

	if sess.wantSuite("mobile", []string{"mobile", "player", "mv", "quality", "modals", "actions"}, "mobile-player-mv-deck-390", "mobile-player-mv-queue-390", "mobile-player-mv-more-codecs-360") {
		a, art := gpuDiffRichMVPlayerApp(t, theme)
		tt := ui.NewTester(a.View, 390, 844)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 6)
		tt.MoveTo(ui.Point{X: 195, Y: 422})
		gpuDiffSettle(tt, 4)

		if sess.wantSuite("mobile", []string{"mobile", "player", "mv"}, "mobile-player-mv-deck-390") {
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "mobile-player-mv-deck-390", Group: "mobile", Kind: "screen", Tags: []string{"mobile", "player", "mv"},
				Description: "Mobile 390x844 MV player deck with compact controls and subtitle overlay",
				Width:       390, Height: 844, Theme: theme, KeyTexts: []string{"Cinema narrow subtitle"},
			})
			if fsBtn, ok := gpuDiffVisibleButton(tt, locales.PlayerFullscreen()); !ok || fsBtn.Bounds.X+fsBtn.Bounds.W > 391.5 {
				gpuDiffExtraPlayerIssue(sess, "mobile-player-mv-deck-390", "control-clipped", fmt.Sprintf("narrow MV %q control missing or clipped outside 390px", locales.PlayerFullscreen()), nil)
			}
			if seek, ok := tt.AccessByRole(ui.RoleSlider, locales.PlayerSeek()); ok {
				if cue, okC := tt.Find("Cinema narrow subtitle"); okC && cue.Y+cue.H > seek.Bounds.Y+0.5 {
					gpuDiffExtraPlayerIssue(sess, "mobile-player-mv-deck-390", "control-overlap", fmt.Sprintf("subtitle (bottom=%.1f) overlaps seek bar (top=%.1f)", cue.Y+cue.H, seek.Bounds.Y), &cue)
				}
			}
		}

		if sess.wantSuite("mobile", []string{"mobile", "player", "mv", "actions"}, "mobile-player-mv-queue-390") {
			qBtn, okQ := gpuDiffVisibleButton(tt, locales.PlayerQueue())
			clickedBtn := okQ && qBtn.Bounds.X+qBtn.Bounds.W <= 391.5
			if clickedBtn {
				tt.ClickAt(qBtn.Bounds.Center())
			} else {
				a.Player.SelectPane(queuePane)
			}
			gpuDiffSettle(tt, 6)
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "mobile-player-mv-queue-390", Group: "mobile", Kind: "action", Tags: []string{"mobile", "player", "mv", "actions"},
				Description: "Mobile 390x844 MV player queue open",
				Width:       390, Height: 844, Theme: theme, KeyTexts: []string{"Mayoiuta (Official Music Video)"},
			})
			if !clickedBtn {
				gpuDiffExtraPlayerIssue(sess, "mobile-player-mv-queue-390", "control-clipped", fmt.Sprintf("narrow MV %q button was clipped offscreen before queue open", locales.PlayerQueue()), nil)
			}
			if seek, ok := tt.AccessByRole(ui.RoleSlider, locales.PlayerSeek()); ok && !seek.Offscreen && seek.Bounds.W > 0 {
				gpuDiffExtraPlayerIssue(sess, "mobile-player-mv-queue-390", "control-overlap", "bottom cinema capsule remained exposed behind narrow MV queue overlay", &seek.Bounds)
			}
			a.Player.TogglePane(closedPane)
			gpuDiffSettle(tt, 5)
		}

		if sess.wantSuite("mobile", []string{"mobile", "player", "mv", "quality", "modals", "actions"}, "mobile-player-mv-more-codecs-360") {
			tt.Resize(360, 800)
			gpuDiffSettle(tt, 5)
			tt.MoveTo(ui.Point{X: 180, Y: 400})
			gpuDiffSettle(tt, 4)
			qBtn, okQ := gpuDiffVisibleButton(tt, locales.PlayerVideoQuality())
			openedMore := false
			if okQ && qBtn.Bounds.X+qBtn.Bounds.W <= 361.5 {
				tt.ClickAt(qBtn.Bounds.Center())
				gpuDiffSettle(tt, 4)
				if moreBtn, okM := gpuDiffVisibleButton(tt, locales.PlayerMoreCodecs()); okM {
					tt.ClickAt(moreBtn.Bounds.Center())
					gpuDiffSettle(tt, 4)
					openedMore = tt.HasText("4K")
				}
			}
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "mobile-player-mv-more-codecs-360", Group: "mobile", Kind: "action", Tags: []string{"mobile", "player", "mv", "quality", "modals", "actions"},
				Description: "Mobile 360x800 MV player More codecs popover open",
				Width:       360, Height: 800, Theme: theme, KeyTexts: []string{locales.PlayerMoreCodecs(), "4K"},
			})
			if !openedMore {
				gpuDiffExtraPlayerIssue(sess, "mobile-player-mv-more-codecs-360", "interaction-no-effect", "narrow 360px MV More codecs popover did not open", nil)
			}
		}
		tt.Close()
	}
}

// TestGPUDiffExtraPlayerHeadless verifies all extra player scenes enumerate
// identically across all 4 locales, support single-scene filtering, and drive
// real UI controls in headless mode without requiring a GPU device.
func TestGPUDiffExtraPlayerHeadless(t *testing.T) {
	ui.TakeTurn(t)
	wantIDs := []string{
		"mobile-player-lyric-options-390",
		"mobile-player-mv-deck-390",
		"mobile-player-mv-more-codecs-360",
		"mobile-player-mv-queue-390",
		"mobile-player-portrait-600",
		"player-credits-links-1280",
		"player-lyric-options-1280",
		"player-mini-queue-1280",
		"player-mini-volume-1280",
		"player-mobile-bar-390",
		"player-mv-captions-1280",
		"player-mv-more-codecs-1280",
		"player-mv-quality-1280",
		"player-quality-more-1280",
		"player-spatial-orb-solo-1280",
		"player-titlebar-mini-1280",
	}
	for _, lang := range locales.Supported {
		t.Run("list/"+lang, func(t *testing.T) {
			t.Setenv(gpuDiffLocaleEnv, lang)
			setTestLocale(t, lang)
			s := &gpuDiffSession{t: t, scale: 1, listing: true, seenIDs: map[string]bool{}}
			runGPUDiffExtraPlayerSuites(s, "dark")
			var got []string
			for _, r := range s.records {
				got = append(got, r.ID)
				if len(r.Issues) > 0 {
					t.Errorf("%s (%s): unexpected issues: %+v", r.ID, lang, r.Issues)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, wantIDs) {
				t.Fatalf("locale %s IDs = %v, want %v", lang, got, wantIDs)
			}
		})
	}
	for _, id := range []string{"player-spatial-orb-solo-1280", "mobile-player-mv-more-codecs-360", "player-titlebar-mini-1280"} {
		t.Run("filter/"+id, func(t *testing.T) {
			filter := parseGPUDiffSceneFilter(id)
			s := &gpuDiffSession{t: t, scale: 1, listing: true, filter: filter, seenIDs: map[string]bool{}}
			s.run("dark")
			if len(s.records) != 1 || s.records[0].ID != id {
				t.Fatalf("single-scene filter %q returned %v", id, s.records)
			}
			if missing := unmatchedGPUDiffFilters(filter, s.records); len(missing) != 0 {
				t.Fatalf("unmatched filters: %v", missing)
			}
		})
	}
	t.Run("extra-issue-scene-identity-and-dual-theme", func(t *testing.T) {
		outDir := t.TempDir()
		homeRec := gpuDiffSceneRecord{ID: "home-idle-1280-light", BaseID: "home-idle-1280", Group: "desktop", Theme: "light"}
		origRaw, err := json.MarshalIndent(homeRec, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		homeJSON := filepath.Join(outDir, homeRec.ID+".json")
		if err := os.WriteFile(homeJSON, append(origRaw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		lightSess := &gpuDiffSession{
			t: t, outDir: outDir, scale: 1, themeSuffix: "-light",
			filter:  parseGPUDiffSceneFilter("home-idle-1280-light,mobile-player-lyric-options-390-dark"),
			records: []gpuDiffSceneRecord{homeRec},
			seenIDs: map[string]bool{homeRec.ID: true},
		}
		if lightSess.wantSuite("mobile", []string{"mobile", "player", "lyrics", "modals", "actions"}, "mobile-player-lyric-options-390") {
			t.Fatal("light session wantSuite leaked -dark suffixed selector")
		}
		if gpuDiffExtraPlayerIssue(lightSess, "mobile-player-lyric-options-390", "interaction-no-effect", "foreign issue", nil) {
			t.Fatal("gpuDiffExtraPlayerIssue attached foreign issue to unrelated scene")
		}
		if len(lightSess.records[0].Issues) != 0 {
			t.Fatalf("home-idle-1280-light polluted with issues: %+v", lightSess.records[0].Issues)
		}
		afterRaw, err := os.ReadFile(homeJSON)
		if err != nil || string(afterRaw) != string(append(origRaw, '\n')) {
			t.Fatalf("unrelated scene JSON was modified: err=%v", err)
		}

		// Matching sceneBaseID + themeSuffix must attach and persist to the scene's own JSON.
		targetRec := gpuDiffSceneRecord{ID: "mobile-player-lyric-options-390-dark", BaseID: "mobile-player-lyric-options-390", Group: "mobile", Theme: "dark"}
		darkSess := &gpuDiffSession{
			t: t, outDir: outDir, scale: 1, themeSuffix: "-dark",
			records: []gpuDiffSceneRecord{targetRec},
			seenIDs: map[string]bool{targetRec.ID: true},
		}
		if !gpuDiffExtraPlayerIssue(darkSess, "mobile-player-lyric-options-390", "interaction-no-effect", "menu failed", nil) {
			t.Fatal("gpuDiffExtraPlayerIssue rejected matching scene")
		}
		if len(darkSess.records[0].Issues) != 1 || darkSess.records[0].Issues[0].Kind != "interaction-no-effect" {
			t.Fatalf("expected attached issue on matching scene, got %+v", darkSess.records[0].Issues)
		}
		rawTarget, err := os.ReadFile(filepath.Join(outDir, targetRec.ID+".json"))
		if err != nil {
			t.Fatalf("missing persisted scene JSON: %v", err)
		}
		var persisted gpuDiffSceneRecord
		if err := json.Unmarshal(rawTarget, &persisted); err != nil || len(persisted.Issues) != 1 || persisted.ID != targetRec.ID {
			t.Fatalf("persisted JSON mismatch: err=%v rec=%+v", err, persisted)
		}

		// End-to-end dual-theme run with mixed -light/-dark selectors.
		filter := parseGPUDiffSceneFilter("home-idle-1280-light,mobile-player-lyric-options-390-dark,mobile-player-mv-deck-390-dark")
		var all []gpuDiffSceneRecord
		for _, th := range []string{"dark", "light"} {
			s := &gpuDiffSession{t: t, scale: 1, listing: true, themeSuffix: "-" + th, filter: filter, seenIDs: map[string]bool{}}
			s.run(th)
			all = append(all, s.records...)
		}
		if missing := unmatchedGPUDiffFilters(filter, all); len(missing) != 0 {
			t.Fatalf("dual-theme unmatched selectors: %v", missing)
		}
		var gotIDs []string
		for _, r := range all {
			gotIDs = append(gotIDs, r.ID)
			if len(r.Issues) > 0 {
				t.Errorf("dual-theme %s had unexpected issues: %+v", r.ID, r.Issues)
			}
		}
		slices.Sort(gotIDs)
		wantDual := []string{"home-idle-1280-light", "mobile-player-lyric-options-390-dark", "mobile-player-mv-deck-390-dark"}
		if !slices.Equal(gotIDs, wantDual) {
			t.Fatalf("dual-theme captured = %v, want %v", gotIDs, wantDual)
		}
	})
}
