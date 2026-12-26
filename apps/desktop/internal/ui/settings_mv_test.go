package ui

import (
	"encoding/json"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/orderlist"
	settingsui "amdl/apps/desktop/internal/ui/settings"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/drm"
)

func TestMusicVideoFieldOffTracksDRMCapabilities(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.Store.Config.Values["download"] = map[string]any{
		"quality_priority":          []any{"alac", "aac"},
		"music_video_quality":       "2160p",
		"music_video_codec":         "hevc",
		"music_video_dynamic_range": "hdr",
		"music_video_audio":         "aac",
	}

	codecF := fieldDef("download.music_video_codec")
	rangeF := fieldDef("download.music_video_dynamic_range")
	audioF := fieldDef("download.music_video_audio")

	// 1. No external DRM keys -> built-in FairPlay unlocks 1080p HEVC/HDR/audio,
	// while Max resolution caps at 1080p (Can4K=false).
	a.Store.DRM.Credentials = nil
	a.Store.DRM.Capabilities = drm.ComputeCapabilities(nil)
	if a.mvEffectiveQuality() != "1080p" {
		t.Fatalf("expected effective quality 1080p without 4K key; got %q", a.mvEffectiveQuality())
	}
	if a.fieldOff(codecF) || a.fieldOff(rangeF) || a.fieldOff(audioF) {
		t.Fatalf("built-in FairPlay should keep codec/range/audio enabled without keys; got codec=%v range=%v audio=%v",
			a.fieldOff(codecF), a.fieldOff(rangeF), a.fieldOff(audioF))
	}

	// 2. Rejected key only -> still caps at 1080p while built-in HEVC/HDR/audio stay enabled.
	rej := []drm.Credential{{ID: "k1", Kind: drm.KindWidevine, Enabled: true, Status: drm.StatusRejected, MaxQuality: drm.Quality2160p}}
	a.Store.DRM.Credentials = rej
	a.Store.DRM.Capabilities = drm.ComputeCapabilities(rej)
	if a.mvEffectiveQuality() != "1080p" || a.fieldOff(codecF) || a.fieldOff(rangeF) || a.fieldOff(audioF) {
		t.Fatalf("rejected key should cap at 1080p while keeping built-in MV controls enabled")
	}

	// Selecting H.264 without external keys disables Dynamic Range.
	a.Store.Config.Values["download"].(map[string]any)["music_video_codec"] = "h264"
	a.Sync()
	if a.fieldOff(codecF) || !a.fieldOff(rangeF) || a.fieldOff(audioF) {
		t.Fatalf("H.264 should disable Dynamic Range only; got codec=%v range=%v audio=%v",
			a.fieldOff(codecF), a.fieldOff(rangeF), a.fieldOff(audioF))
	}
	a.Store.Config.Values["download"].(map[string]any)["music_video_codec"] = "hevc"
	a.Sync()

	// 3. Enabled 1080p key (L3) -> codec, range (under HEVC), audio unlock, while Can4K stays false.
	l3 := []drm.Credential{{ID: "k2", Kind: drm.KindWidevine, Enabled: true, Status: drm.StatusVerified, MaxQuality: drm.Quality1080p}}
	a.Store.DRM.Credentials = l3
	a.Store.DRM.Capabilities = drm.ComputeCapabilities(l3)
	if a.Store.DRM.Capabilities.Can4K {
		t.Fatalf("L3 key should not unlock 4K")
	}
	if a.fieldOff(codecF) || a.fieldOff(rangeF) || a.fieldOff(audioF) {
		t.Fatalf("L3 key should unlock codec/range/audio; got codec=%v range=%v audio=%v",
			a.fieldOff(codecF), a.fieldOff(rangeF), a.fieldOff(audioF))
	}

	// 4. Enabled 4K key (SL3000) with 2160p selected -> codec locks to HEVC, dynamic range stays enabled.
	sl3000 := []drm.Credential{{ID: "k3", Kind: drm.KindPlayReady, Enabled: true, Status: drm.StatusVerified, MaxQuality: drm.Quality2160p}}
	a.Store.DRM.Credentials = sl3000
	a.Store.DRM.Capabilities = drm.ComputeCapabilities(sl3000)
	a.Store.Config.Values["download"].(map[string]any)["music_video_quality"] = "2160p"
	a.Store.Config.Values["download"].(map[string]any)["music_video_codec"] = "h264"
	a.Sync()
	if !a.fieldOff(codecF) || a.fieldOff(rangeF) || a.mvEffectiveCodec() != "hevc" {
		t.Fatalf("4K active should lock codec to HEVC and keep dynamic range enabled; off=(%v,%v) eff=%q",
			a.fieldOff(codecF), a.fieldOff(rangeF), a.mvEffectiveCodec())
	}

	// Lowering Max resolution to 1080p unlocks codec and restores saved H.264 (disabling dynamic range).
	a.Store.Config.Values["download"].(map[string]any)["music_video_quality"] = "1080p"
	a.Sync()
	if a.fieldOff(codecF) || !a.fieldOff(rangeF) || a.mvEffectiveCodec() != "h264" {
		t.Fatalf("1080p with 4K key should unlock codec and honor saved H.264; off=(%v,%v) eff=%q",
			a.fieldOff(codecF), a.fieldOff(rangeF), a.mvEffectiveCodec())
	}
}

func TestDRMOrderPlaceAndMoveParity(t *testing.T) {
	t.Parallel()
	on := []string{"k1", "k2"}
	off := []string{"k3"}

	// Move k2 down into Not used (min = 0).
	nextOn, nextOff, ok := orderlist.MoveCodec(on, off, "k2", 1, 0)
	if !ok || !slices.Equal(nextOn, []string{"k1"}) || !slices.Equal(nextOff, []string{"k2", "k3"}) {
		t.Fatalf("move k2 down = (%v, %v, %v)", nextOn, nextOff, ok)
	}
	// Move last enabled key k1 down into Not used (min = 0 allows empty enabled block).
	nextOn, nextOff, ok = orderlist.MoveCodec(nextOn, nextOff, "k1", 1, 0)
	if !ok || len(nextOn) != 0 || !slices.Equal(nextOff, []string{"k1", "k2", "k3"}) {
		t.Fatalf("move last key down = (%v, %v, %v)", nextOn, nextOff, ok)
	}
	// Move k1 back up into In use.
	nextOn, nextOff, ok = orderlist.MoveCodec(nextOn, nextOff, "k1", -1, 0)
	if !ok || !slices.Equal(nextOn, []string{"k1"}) || !slices.Equal(nextOff, []string{"k2", "k3"}) {
		t.Fatalf("move k1 back up = (%v, %v, %v)", nextOn, nextOff, ok)
	}

	// Drag placement into empty enabled block top slot.
	placedOn, placedOff := settingsui.DrmOrderMetrics.Place(nil, []string{"k1", "k2"}, "k2", settingsui.DrmOrderMetrics.Blocks(1, 1).Top(true, 0)+drmOrderRow/2, 0)
	if !slices.Equal(placedOn, []string{"k2"}) || !slices.Equal(placedOff, []string{"k1"}) {
		t.Fatalf("place into empty enabled block = (%v, %v)", placedOn, placedOff)
	}
}

func TestDRMOrderDragKeyboardAndToggleViaSharedEngine(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.Store.Config.Values["download"] = map[string]any{
		"quality_priority":          []any{"alac", "aac"},
		"music_video_quality":       "2160p",
		"music_video_codec":         "hevc",
		"music_video_dynamic_range": "hdr",
		"music_video_audio":         "aac",
	}
	a.Store.DRM.Loaded = true
	a.Store.DRM.Credentials = []drm.Credential{
		{ID: "k1", Kind: drm.KindPlayReady, Enabled: true, Name: "Key One", SecurityLevel: "SL3000", Status: drm.StatusVerified, MaxQuality: drm.Quality2160p},
		{ID: "k2", Kind: drm.KindWidevine, Enabled: false, Name: "Key Two", SecurityLevel: "L3", Status: drm.StatusLocalOK, MaxQuality: drm.Quality1080p},
	}
	a.Store.DRM.Capabilities = drm.ComputeCapabilities(a.Store.DRM.Credentials)
	a.GoSettings("music_video")
	tt := stillTester(a.View, 1280, 900)
	for range 6 {
		tt.Frame()
	}

	// Drag disabled Key Two onto enabled Key One: previews during drag and commits on drop.
	x, y := drag(t, tt, "Key Two", "Key One")
	if !slices.Equal(a.set.DrmOrder.On, []string{"k2", "k1"}) {
		t.Fatalf("during drag, drmOrder.on = %v, want [k2 k1]", a.set.DrmOrder.On)
	}
	if !slices.Equal(a.Store.DRM.EnabledIDs(), []string{"k1"}) {
		t.Fatalf("store changed before drop: %v", a.Store.DRM.EnabledIDs())
	}
	tt.Release(ui.Point{X: x, Y: y})
	tt.Frame()
	if a.set.DrmOrder.Item != "" || !slices.Equal(a.Store.DRM.EnabledIDs(), []string{"k2", "k1"}) {
		t.Fatalf("after drop: item=%q enabled=%v, want [k2 k1]", a.set.DrmOrder.Item, a.Store.DRM.EnabledIDs())
	}

	// Keyboard Alt+Down moves Key One from enabled into Not used.
	if err := tt.Click("Key One"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Alt, ui.KeyDown)
	tt.Frame()
	if !slices.Equal(a.Store.DRM.EnabledIDs(), []string{"k2"}) || !slices.Equal(a.Store.DRM.DisabledIDs(), []string{"k1"}) {
		t.Fatalf("after Alt+Down: enabled=%v disabled=%v", a.Store.DRM.EnabledIDs(), a.Store.DRM.DisabledIDs())
	}

	// Toggle button disables the last enabled key (min = 0) without error.
	if err := tt.Click(locales.FieldOrderDisable("Key Two")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.Store.DRM.EnabledIDs()) != 0 {
		t.Fatalf("after disabling last key: enabled=%v, want empty", a.Store.DRM.EnabledIDs())
	}
}

func TestMusicVideoSettingsRenderAndLocaleSingleLine(t *testing.T) {
	ui.TakeTurn(t)
	for _, tag := range []string{"en", "zh-Hans", "zh-Hant", "ja"} {
		t.Run(tag, func(t *testing.T) {
			a := settingsWindowApp()
			a.Store.Config.Values["download"] = map[string]any{
				"quality_priority":          []any{"alac", "aac"},
				"music_video_quality":       "2160p",
				"music_video_codec":         "hevc",
				"music_video_dynamic_range": "hdr",
				"music_video_audio":         "aac",
			}
			a.Store.DRM.Loaded = true
			a.Store.DRM.Credentials = []drm.Credential{
				{ID: "k1", Kind: drm.KindPlayReady, Enabled: true, Name: "EXPRESSLUCK M53", SecurityLevel: "SL3000", Status: drm.StatusVerified, MaxQuality: drm.Quality2160p, VerifyIncomplete: true},
				{ID: "k2", Kind: drm.KindWidevine, Enabled: false, Name: "ChromeCDM 4464", SecurityLevel: "L3", Status: drm.StatusLocalOK, MaxQuality: drm.Quality1080p},
			}
			a.Store.DRM.Capabilities = drm.ComputeCapabilities(a.Store.DRM.Credentials)
			tt := ui.NewTester(a.View, 1280, 800)
			defer tt.Close()
			setTestLocale(t, tag)
			defer tt.SetLocale("")
			tt.SetLocale(tag)

			a.GoSettings("music_video")
			for range 6 {
				tt.Frame()
			}
			checkLabels := func() {
				labels := []string{locales.FieldMVQualityLabel(), locales.FieldMVCodecLabel(), locales.FieldMVRangeLabel(), locales.FieldMVAudioLabel()}
				t.Helper()
				for _, label := range labels {
					r, ok := tt.Find(label)
					one := a.uiCtx().ShapeText(label, style.Of(style.FontSize(13), style.FontWeight(600), style.SingleLine(true)), 0).Height
					if !ok || one <= 0 || r.W <= 0 || r.H <= 0 || r.H > one*1.45 {
						t.Errorf("%s: %q bounds=%v, want one line (height %.1f)", tag, label, r, one)
					}
				}
			}
			checkLabels()
			if _, ok := tt.Find(locales.FieldOptMV2160p()); !ok {
				t.Fatalf("locale %s: expected 4K resolution displayed while SL3000 key is active", tag)
			}
			if _, ok := tt.Find("EXPRESSLUCK M53"); !ok {
				t.Fatalf("locale %s: missing imported credential row", tag)
			}
			// Disabling/removing the active 4K key snaps Max resolution back to
			// 1080p HD while built-in FairPlay keeps HEVC and Dynamic Range active.
			a.Store.SetDRMOrder(nil)
			a.Sync()
			tt.Frame()
			if a.Store.DRM.Capabilities.HasEnabled || a.Store.DRM.Capabilities.Can4K {
				t.Fatalf("expected HasEnabled=false and Can4K=false after disabling all keys")
			}
			if _, ok := tt.Find("1080p HD"); !ok {
				t.Fatalf("locale %s: expected Max resolution to snap back to 1080p HD without a 4K key", tag)
			}
			if _, ok := tt.Find(locales.FieldOptMVHEVC()); !ok {
				t.Fatalf("locale %s: expected codec control to keep HEVC via built-in FairPlay", tag)
			}
			checkLabels()
			// Switching codec to H.264 collapses Dynamic Range even without keys.
			a.Store.Config.Values["download"].(map[string]any)["music_video_codec"] = "h264"
			a.Sync()
			tt.Frame()
			if _, ok := tt.Find(locales.FieldMVRangeLabel()); ok {
				t.Fatalf("locale %s: expected Dynamic Range child to collapse when codec is H.264", tag)
			}
		})
	}
}

func fieldDef(key string) *configField {
	for i := range configFields {
		if configFields[i].Key == key {
			return &configFields[i]
		}
	}
	return nil
}

func TestMusicVideoSettingsLockedWithoutLocalAccount(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.PickDRMFile = func(func(string, []byte, string)) {}
	a.Store.Config.Values["download"] = map[string]any{
		"music_video_quality":         "2160p",
		"music_video_codec":           "hevc",
		"music_video_dynamic_range":   "hdr",
		"music_video_audio":           "aac",
		"music_video_embed_subtitles": true,
		"music_video_subtitle_files":  []any{"vtt"},
		"music_video_path_format":     "music-videos/{ArtistName}/{SongName}",
	}
	a.Store.DRM.Loaded = true
	a.Store.DRM.Credentials = []drm.Credential{
		{ID: "k1", Kind: drm.KindPlayReady, Enabled: true, Name: "Key One", SecurityLevel: "SL3000", Status: drm.StatusVerified, MaxQuality: drm.Quality2160p},
	}
	a.Store.DRM.Capabilities = drm.ComputeCapabilities(a.Store.DRM.Credentials)
	a.Store.Server.Read = time.Now()
	a.Store.Server.Accounts = []client.Account{}
	a.Store.Server.Wrapper = &client.WrapperStatus{
		Ready:    true,
		LoggedIn: true,
		Remote:   &client.RemoteWrapperStatus{Configured: true, Active: true, Ready: true, Regions: []string{"jp"}},
	}
	a.Sync()
	a.GoSettings("music_video")

	tt := stillTester(a.View, 1280, 1600)
	defer tt.Close()
	for range 6 {
		tt.Frame()
	}

	mvKeys := []string{
		"download.music_video_quality",
		"download.music_video_codec",
		"download.music_video_dynamic_range",
		"download.music_video_audio",
		"download.music_video_embed_subtitles",
		"download.music_video_subtitle_files",
		"download.music_video_path_format",
	}
	for _, key := range mvKeys {
		if !a.fieldOff(fieldDef(key)) {
			t.Fatalf("%s: expected disabled without local account", key)
		}
	}
	if !tt.HasText(locales.SettingsRequiresLocalAccount()) {
		t.Fatalf("missing MV local-account notice %q", locales.SettingsRequiresLocalAccount())
	}
	for _, label := range []string{
		locales.DrmPoolImport(),
		locales.DrmPoolVerifyAll(),
		locales.DrmActionVerify("Key One"),
		locales.DrmActionRemove("Key One"),
	} {
		btn, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok || !btn.Disabled {
			t.Fatalf("DRM button %q = %+v (ok=%v), want disabled", label, btn, ok)
		}
	}

	// Signing in with a local Apple account unlocks all MV settings and DRM controls in place.
	a.Store.Server.Accounts = []client.Account{{ID: "jp-main", Region: "jp"}}
	a.sig.revServer.Set(a.sig.revServer.Peek() + 1)
	a.Sync()
	tt.Frame()

	if tt.HasText(locales.SettingsRequiresLocalAccount()) {
		t.Fatal("MV local-account notice remained visible after local login")
	}
	for _, key := range []string{
		"download.music_video_quality",
		"download.music_video_dynamic_range",
		"download.music_video_audio",
		"download.music_video_embed_subtitles",
		"download.music_video_subtitle_files",
		"download.music_video_path_format",
	} {
		if a.fieldOff(fieldDef(key)) {
			t.Fatalf("%s: expected enabled after local login", key)
		}
	}
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.DrmPoolImport()); !ok || btn.Disabled {
		t.Fatalf("DRM import button after local login = %+v (ok=%v), want enabled", btn, ok)
	}
}

func TestDRMDeleteConfirmation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var deleteCalls atomic.Int32
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"DELETE /api/v1/drm/credentials/k1": func(w http.ResponseWriter, _ *http.Request) {
			deleteCalls.Add(1)
			w.WriteHeader(http.StatusNoContent)
		},
		"GET /api/v1/drm/credentials": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if deleteCalls.Load() > 0 {
				_ = json.NewEncoder(w).Encode(drm.Snapshot{})
				return
			}
			creds := []drm.Credential{
				{ID: "k1", Kind: drm.KindPlayReady, Enabled: true, Name: "EXPRESSLUCK M53", SecurityLevel: "SL3000", Status: drm.StatusVerified, MaxQuality: drm.Quality2160p},
			}
			_ = json.NewEncoder(w).Encode(drm.Snapshot{
				Credentials:  creds,
				Capabilities: drm.ComputeCapabilities(creds),
			})
		},
	})
	run(func() bool { return a.Store.Loaded })
	a.Store.Server.Read = time.Now()
	a.Store.Server.Accounts = []client.Account{{ID: "jp-main", Region: "jp"}}
	a.Store.Config.Values = map[string]any{
		"download": map[string]any{
			"quality_priority":          []any{"alac", "aac"},
			"music_video_quality":       "2160p",
			"music_video_codec":         "hevc",
			"music_video_dynamic_range": "hdr",
			"music_video_audio":         "aac",
		},
	}
	a.Store.DRM.Loaded = true
	a.Store.DRM.Credentials = []drm.Credential{
		{ID: "k1", Kind: drm.KindPlayReady, Enabled: true, Name: "EXPRESSLUCK M53", SecurityLevel: "SL3000", Status: drm.StatusVerified, MaxQuality: drm.Quality2160p},
	}
	a.Store.DRM.Capabilities = drm.ComputeCapabilities(a.Store.DRM.Credentials)
	a.Sync()

	tt := stillTester(a.View, 1280, 900)
	defer tt.Close()
	a.GoSettings("music_video")
	for range 6 {
		tt.Frame()
	}

	// Clicking the trash icon opens the danger confirmation dialog without deleting yet.
	if err := tt.Click(locales.DrmActionRemove("EXPRESSLUCK M53")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	pc := a.set.Edit.Confirm
	if pc == nil || !pc.Open || !pc.Danger {
		t.Fatalf("expected open danger confirm dialog, got %+v", pc)
	}
	if pc.Title != locales.DrmDeleteTitle("EXPRESSLUCK M53") {
		t.Fatalf("confirm title = %q, want %q", pc.Title, locales.DrmDeleteTitle("EXPRESSLUCK M53"))
	}
	if !tt.HasText(locales.DrmDeleteTitle("EXPRESSLUCK M53")) || !tt.HasText(locales.DrmDeleteBody()) {
		t.Fatal("confirm dialog title/body not visible")
	}
	if deleteCalls.Load() != 0 || len(a.Store.DRM.Credentials) != 1 {
		t.Fatalf("credential deleted before confirmation: calls=%d creds=%d", deleteCalls.Load(), len(a.Store.DRM.Credentials))
	}

	// Cancel closes the dialog and leaves the credential untouched.
	if err := tt.Click(locales.ActionCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.set.Edit.Confirm != nil {
		t.Fatalf("confirm dialog still open after Cancel: %+v", a.set.Edit.Confirm)
	}
	if deleteCalls.Load() != 0 || len(a.Store.DRM.Credentials) != 1 {
		t.Fatalf("credential changed after Cancel: calls=%d creds=%d", deleteCalls.Load(), len(a.Store.DRM.Credentials))
	}

	// Confirming Delete removes the credential.
	if err := tt.Click(locales.DrmActionRemove("EXPRESSLUCK M53")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.ActionDelete()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	run(func() bool { return deleteCalls.Load() == 1 && len(a.Store.DRM.Credentials) == 0 })
	if a.set.Edit.Confirm != nil {
		t.Fatalf("confirm dialog still open after Delete: %+v", a.set.Edit.Confirm)
	}
}
