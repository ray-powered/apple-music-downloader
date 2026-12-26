package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/internal/client"
	"amdl/internal/drm"
)

func TestDesktopRemote4KDrmTypeFilteringAndMissingWrapperFailClosed(t *testing.T) {
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.Config.Values = map[string]any{
		"download": map[string]any{
			"music_video_quality":    "2160p",
			"music_video_codec":      "h264",
			"radio_duration_seconds": float64(30),
		},
	}
	byKey := map[string]*configField{}
	for i := range configFields {
		byKey[configFields[i].Key] = &configFields[i]
	}

	a.GoSettings("music_video")
	tt := stillTester(a.View, 1280, 3200)
	defer tt.Close()
	tt.Frame()

	// 1. Wrapper status missing (failed/nil) while Accounts is already known empty:
	// MUST fail closed instead of unlocking everything.
	a.Store.Server.Read = time.Now()
	a.Store.Server.Wrapper = nil
	a.Store.Server.Accounts = []client.Account{}
	a.sig.revServer.Set(a.sig.revServer.Peek() + 1)
	a.Sync()
	tt.Frame()

	if !a.localAccountMissing() {
		t.Fatal("expected localAccountMissing=true when Accounts=[] and Wrapper=nil")
	}
	if a.mvSupported() || a.drmPoolSupported() || a.classicSupported() {
		t.Fatal("expected all capability predicates false when Wrapper=nil and no usable local account")
	}
	if !a.fieldOff(byKey["download.radio_duration_seconds"]) {
		t.Fatal("radio_duration_seconds must be disabled when Wrapper=nil and Accounts=[]")
	}

	// 2. Remote supporting ONLY Widevine ("wv") with ONLY a PlayReady 4K credential in DRM store:
	// effectiveDRMCaps must report can4K=false so mvEffectiveQuality falls back to 1080p and
	// music_video_codec is NOT locked to HEVC.
	a.Store.DRM.Credentials = []drm.Credential{
		{ID: "pr-4k", Kind: drm.KindPlayReady, Enabled: true, Status: drm.StatusVerified, MaxQuality: drm.Quality2160p},
	}
	a.Store.DRM.Capabilities = drm.ComputeCapabilities(a.Store.DRM.Credentials)
	a.Store.Server.Wrapper = &client.WrapperStatus{
		Ready:    true,
		LoggedIn: true,
		Remote: &client.RemoteWrapperStatus{
			Configured: true,
			Active:     true,
			Ready:      true,
			Regions:    []string{"jp"},
			Capabilities: &client.RemoteCapabilities{
				Key:             true,
				WebPlayback:     true,
				License:         true,
				LicenseDRMTypes: []string{"wv"},
				MVFairPlayKey:   true,
			},
		},
	}
	a.sig.revServer.Set(a.sig.revServer.Peek() + 1)
	a.sig.revDRM.Set(a.sig.revDRM.Peek() + 1)
	a.Sync()
	tt.Frame()

	if hasKey, can4K := a.effectiveDRMCaps(); hasKey || can4K {
		t.Fatalf("wv-only remote with PR 4K key: effectiveDRMCaps = (%v, %v), want (false, false)", hasKey, can4K)
	}
	if got := a.mvEffectiveQuality(); got != "1080p" {
		t.Fatalf("mvEffectiveQuality = %q on wv-only remote with PR 4K key, want 1080p", got)
	}
	if a.fieldOff(byKey["download.music_video_codec"]) {
		t.Fatal("music_video_codec should not be locked to HEVC when PR 4K key is unsupported by wv-only remote")
	}

	// Once remote also advertises "pr", the PlayReady 4K key activates 2160p.
	a.Store.Server.Wrapper.Remote.Capabilities.LicenseDRMTypes = []string{"wv", "pr"}
	a.sig.revServer.Set(a.sig.revServer.Peek() + 1)
	a.Sync()
	tt.Frame()

	if hasKey, can4K := a.effectiveDRMCaps(); !hasKey || !can4K {
		t.Fatalf("wv+pr remote with PR 4K key: effectiveDRMCaps = (%v, %v), want (true, true)", hasKey, can4K)
	}
	if got := a.mvEffectiveQuality(); got != "2160p" {
		t.Fatalf("mvEffectiveQuality = %q on wv+pr remote with PR 4K key, want 2160p", got)
	}
}
