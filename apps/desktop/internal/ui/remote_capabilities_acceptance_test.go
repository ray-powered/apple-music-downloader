package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func TestDesktopRemoteCapabilitiesProgressiveUnlockAndCopyUnification(t *testing.T) {
	t.Run("progressive UI gating matrix across Hiro Manager, license-off, legacy, and degraded local accounts", func(t *testing.T) {
		ui.TakeTurn(t)
		a, _ := newTestApp(remoteSettings())
		p := NewPlayback()
		p.Available.Set(true)
		p.VideoQuality.Set("preview")
		a.Player = p
		a.PickDRMFile = func(func(string, []byte, string)) {}
		a.Store.Config.Values = map[string]any{
			"download": map[string]any{
				"quality_priority":       []any{"alac", "aac", "aac-classic"},
				"radio_duration_seconds": float64(30),
				"music_video_quality":    "1080p",
				"music_video_codec":      "hevc",
			},
			"library_sync":  map[string]any{"enabled": false, "interval_minutes": float64(15)},
			"apple_library": map[string]any{"sync_interval_minutes": float64(30), "full_sync_hours": float64(24)},
		}

		byKey := map[string]*configField{}
		for i := range configFields {
			byKey[configFields[i].Key] = &configFields[i]
		}

		a.GoSettings("music_video")
		tt := stillTester(a.View, 1280, 5600)
		defer tt.Close()
		tt.Frame()

		setServer := func(remote *client.RemoteWrapperStatus, accts []client.Account) {
			a.Store.Server.Read = time.Now()
			a.Store.Server.Accounts = accts
			a.Store.Server.Wrapper = &client.WrapperStatus{
				Ready:    true,
				LoggedIn: remote != nil && remote.Active && remote.Ready,
				Remote:   remote,
			}
			a.sig.revServer.Set(a.sig.revServer.Peek() + 1)
			a.Sync()
			tt.Frame()
		}

		// 1. Full Hiro Manager (all extended capabilities): MV fields & DRM pool unlock,
		// while MUT/local-only fields (library_sync, radio_duration_seconds) remain disabled.
		setServer(&client.RemoteWrapperStatus{
			Configured: true,
			Active:     true,
			Ready:      true,
			Regions:    []string{"jp"},
			CompactKey: true,
			Capabilities: &client.RemoteCapabilities{
				Key:             true,
				KeyFormats:      []string{"aes128cbc"},
				WebPlayback:     true,
				License:         true,
				LicenseDRMTypes: []string{"wv", "pr"},
				MVFairPlayKey:   true,
				Classic:         true,
			},
		}, []client.Account{})

		if !a.localAccountMissing() {
			t.Fatal("expected localAccountMissing=true with no local accounts")
		}
		if !a.fieldOff(byKey["library_sync.enabled"]) || !a.fieldOff(byKey["download.radio_duration_seconds"]) {
			t.Fatal("MUT/local-only fields must stay disabled without a local account")
		}
		if a.fieldOff(byKey["download.music_video_quality"]) || a.fieldOff(byKey["download.music_video_codec"]) {
			t.Fatal("MV settings should unlock for full Hiro Manager remote")
		}
		if imp, ok := tt.AccessByRole(ui.RoleButton, locales.DrmPoolImport()); !ok || imp.Disabled {
			t.Fatalf("DRM import button = %+v (ok=%v), want enabled for full Hiro Manager", imp, ok)
		}
		if got := a.videoPreviewReason(); got != "unavailable" {
			t.Fatalf("videoPreviewReason() = %q with full Hiro Manager, want unavailable", got)
		}

		// 2. Hiro Manager with license=false (webPlayback + mvFairPlayKey + classic):
		// MV fields stay unlocked, videoPreviewReason stays "unavailable", DRM import button stays disabled.
		setServer(&client.RemoteWrapperStatus{
			Configured: true,
			Active:     true,
			Ready:      true,
			Regions:    []string{"jp"},
			CompactKey: true,
			Capabilities: &client.RemoteCapabilities{
				Key:           true,
				KeyFormats:    []string{"aes128cbc"},
				WebPlayback:   true,
				License:       false,
				MVFairPlayKey: true,
				Classic:       true,
			},
		}, []client.Account{})

		if a.fieldOff(byKey["download.music_video_quality"]) {
			t.Fatal("MV settings should stay unlocked when remote supports webPlayback+mvFairPlayKey+classic")
		}
		if imp, ok := tt.AccessByRole(ui.RoleButton, locales.DrmPoolImport()); !ok || !imp.Disabled {
			t.Fatalf("DRM import button = %+v (ok=%v), want disabled when remote license=false", imp, ok)
		}
		if got := a.videoPreviewReason(); got != "unavailable" {
			t.Fatalf("videoPreviewReason() = %q with license=false MV remote, want unavailable", got)
		}

		// 3. Legacy wrapper-lite (no capabilities): MV settings & DRM pool stay disabled,
		// and videoPreviewReason falls back to "account".
		setServer(&client.RemoteWrapperStatus{
			Configured: true,
			Active:     true,
			Ready:      true,
			Regions:    []string{"jp"},
		}, []client.Account{})

		if !a.fieldOff(byKey["download.music_video_quality"]) {
			t.Fatal("MV settings must stay disabled on legacy wrapper-lite")
		}
		if imp, ok := tt.AccessByRole(ui.RoleButton, locales.DrmPoolImport()); !ok || !imp.Disabled {
			t.Fatalf("DRM import button = %+v (ok=%v), want disabled on legacy wrapper-lite", imp, ok)
		}
		if got := a.videoPreviewReason(); got != "account" {
			t.Fatalf("videoPreviewReason() = %q on legacy wrapper-lite, want account", got)
		}

		// 4. Degraded local accounts only + legacy remote: must still report localAccountMissing() == true.
		for _, bad := range []client.Account{
			{ID: "locked", State: client.AccountActive, Enabled: true, Locked: true},
			{ID: "relogin", State: client.AccountActive, Enabled: true, NeedsLogin: true},
			{ID: "devlim", State: client.AccountActive, Enabled: true, DeviceLimitReached: true},
			{ID: "disabled", State: client.AccountActive, Enabled: false},
			{ID: "missing", State: client.AccountMissing, Enabled: true},
		} {
			setServer(&client.RemoteWrapperStatus{
				Configured: true,
				Active:     true,
				Ready:      true,
				Regions:    []string{"jp"},
			}, []client.Account{bad})
			if !a.localAccountMissing() {
				t.Fatalf("account %q should not count as a usable local account", bad.ID)
			}
			if !a.fieldOff(byKey["download.music_video_quality"]) {
				t.Fatalf("account %q + legacy remote must keep MV settings disabled", bad.ID)
			}
		}
	})

	t.Run("AAC Classic unlocks on quality page when remote advertises classic", func(t *testing.T) {
		ui.TakeTurn(t)
		a, _ := newTestApp(remoteSettings())
		a.Store.Config.Values = map[string]any{
			"download": map[string]any{
				"quality_priority": []any{"alac", "aac", "aac-classic"},
			},
		}
		a.GoSettings("quality")
		tt := stillTester(a.View, 1280, 2400)
		defer tt.Close()
		tt.Frame()

		// Legacy remote: AAC Classic shows local-account-only caption.
		a.Store.Server.Read = time.Now()
		a.Store.Server.Accounts = []client.Account{}
		a.Store.Server.Wrapper = &client.WrapperStatus{
			Ready:    true,
			LoggedIn: true,
			Remote:   &client.RemoteWrapperStatus{Configured: true, Active: true, Ready: true, Regions: []string{"jp"}},
		}
		a.sig.revServer.Set(a.sig.revServer.Peek() + 1)
		a.Sync()
		tt.Frame()
		if !tt.HasText(locales.FieldLocalAccountOnly()) {
			t.Fatalf("expected AAC Classic local-account-only caption on legacy remote")
		}

		// Remote advertising classic=true: AAC Classic unlocks and drops the local-account-only caption.
		a.Store.Server.Wrapper = &client.WrapperStatus{
			Ready:    true,
			LoggedIn: true,
			Remote: &client.RemoteWrapperStatus{
				Configured:   true,
				Active:       true,
				Ready:        true,
				Regions:      []string{"jp"},
				Capabilities: &client.RemoteCapabilities{Key: true, Classic: true},
			},
		}
		a.sig.revServer.Set(a.sig.revServer.Peek() + 1)
		a.Sync()
		tt.Frame()
		if tt.HasText(locales.FieldLocalAccountOnly()) {
			t.Fatalf("AAC Classic caption remained visible even though remote supports classic")
		}
	})

	t.Run("user-facing copy unified on remote decryption backend across all 4 locales", func(t *testing.T) {
		t.Cleanup(func() { i18n.SetLocaleFunc(nil) })

		forbidden := []string{"wrapper", "decrypt-only", "仅解密", "僅解密", "復号専用"}
		for _, tag := range locales.Supported {
			loc := tag
			i18n.SetLocaleFunc(func() string { return loc })

			checks := map[string]string{
				"FieldGroupRemoteWrapper":        locales.FieldGroupRemoteWrapper(),
				"FieldWrapperEnabledLabel":       locales.FieldWrapperEnabledLabel(),
				"FieldWrapperAddressLabel":       locales.FieldWrapperAddressLabel(),
				"SetupUseRemoteWrapperLink":      locales.SetupUseRemoteWrapperLink(),
				"SetupRemoteWrapperTitle":        locales.SetupRemoteWrapperTitle(),
				"SetupRemoteWrapperSubtitle":     locales.SetupRemoteWrapperSubtitle(),
				"StatusRemoteWrapperUnreachable": locales.StatusRemoteWrapperUnreachable("timeout"),
			}
			for name, text := range checks {
				low := strings.ToLower(text)
				for _, bad := range forbidden {
					if strings.Contains(low, bad) {
						t.Errorf("[%s] %s = %q contains retired wording %q", loc, name, text, bad)
					}
				}
			}
			// Legacy migration copy must retain Wrapper terminology.
			if !strings.Contains(locales.MigrationWrapperTitle(), "Wrapper") {
				t.Errorf("[%s] MigrationWrapperTitle = %q lost legacy Wrapper reference", loc, locales.MigrationWrapperTitle())
			}
		}
	})
}
