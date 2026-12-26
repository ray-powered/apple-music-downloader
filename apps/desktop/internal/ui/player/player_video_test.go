//go:build !js

package player

import (
	"strings"
	"testing"

	"amdl/apps/desktop/locales"
	"amdl/internal/playerrpc"
)

func TestPartitionVideoStreamsPrefersHEVCOverH264PerTierAndRange(t *testing.T) {
	t.Parallel()
	streams := []playerrpc.VideoStreamOption{
		{ID: "local", Protocol: "local", Quality: "1080p", Width: 1920, Height: 1080, VideoCodec: "hvc1", VideoRange: "PQ", Bandwidth: 12_000_000, Label: "Local"},
		{ID: "hls:4k-hdr-hi", Protocol: "hls", Quality: "2160p", Width: 3840, Height: 2160, VideoCodec: "hvc1.2.4.L150.B0", VideoRange: "PQ", Bandwidth: 24_000_000},
		{ID: "hls:4k-hdr-lo", Protocol: "hls", Quality: "2160p", Width: 3840, Height: 2160, VideoCodec: "hvc1.2.4.L150.B0", VideoRange: "PQ", Bandwidth: 16_000_000},
		{ID: "hls:4k-sdr-hi", Protocol: "hls", Quality: "2160p", Width: 3840, Height: 2160, VideoCodec: "hvc1.1.6.L150.90", VideoRange: "SDR", Bandwidth: 20_000_000},
		{ID: "hls:1080-hevc-hdr", Protocol: "hls", Quality: "1080p", Width: 1920, Height: 1080, VideoCodec: "hvc1.2.4.L120.B0", VideoRange: "PQ", Bandwidth: 12_000_000},
		{ID: "hls:1080-hevc-sdr", Protocol: "hls", Quality: "1080p", Width: 1920, Height: 1080, VideoCodec: "hvc1.1.6.L120.90", VideoRange: "SDR", Bandwidth: 9_000_000},
		{ID: "hls:1080-avc-hi", Protocol: "hls", Quality: "1080p", Width: 1920, Height: 1080, VideoCodec: "avc1.640028", VideoRange: "SDR", Bandwidth: 11_000_000},
		{ID: "hls:1080-avc-lo", Protocol: "hls", Quality: "1080p", Width: 1920, Height: 1080, VideoCodec: "avc1.640028", VideoRange: "SDR", Bandwidth: 6_000_000},
		{ID: "classic:1080", Protocol: "classic", Quality: "1080p", Width: 1920, Height: 1080, VideoCodec: "avc1", Bandwidth: 9_000_000},
		{ID: "classic:720", Protocol: "classic", Quality: "720p", Width: 1280, Height: 720, VideoCodec: "avc1", Bandwidth: 5_000_000},
	}

	// Same resolution+range prefers HEVC over H.264 even when H.264 has a higher bitrate;
	// H.264 folds into More. Local 1080p HDR HEVC hides matching online 1080p HDR HEVC into More,
	// and all Classic streams fold into More when non-classic streams exist.
	primary, extra := partitionVideoStreams(streams, "local")
	gotPrimary := make([]string, 0, len(primary))
	for _, s := range primary {
		gotPrimary = append(gotPrimary, s.ID)
	}
	wantPrimary := []string{"local", "hls:4k-hdr-hi", "hls:4k-sdr-hi", "hls:1080-hevc-sdr"}
	if strings.Join(gotPrimary, ",") != strings.Join(wantPrimary, ",") {
		t.Fatalf("primary = %v, want %v", gotPrimary, wantPrimary)
	}
	gotExtra := make([]string, 0, len(extra))
	for _, s := range extra {
		gotExtra = append(gotExtra, s.ID)
	}
	wantExtra := []string{"hls:4k-hdr-lo", "hls:1080-hevc-hdr", "hls:1080-avc-hi", "hls:1080-avc-lo", "classic:1080", "classic:720"}
	if strings.Join(gotExtra, ",") != strings.Join(wantExtra, ",") {
		t.Fatalf("extra = %v, want %v", gotExtra, wantExtra)
	}

	// Selecting a tucked stream (Classic, H.264, or downloaded-matching online) promotes it into primary.
	for _, active := range []string{"classic:1080", "hls:1080-hevc-hdr", "hls:1080-avc-hi"} {
		p2, _ := partitionVideoStreams(streams, active)
		var saw bool
		for _, s := range p2 {
			if s.ID == active {
				saw = true
				break
			}
		}
		if !saw {
			t.Fatalf("active tucked stream %q was not promoted into primary: %+v", active, p2)
		}
	}

	// Classic-only titles keep their best classic tiers in primary so the outer menu is never empty.
	classicOnly := streams[8:]
	pClassic, eClassic := partitionVideoStreams(classicOnly, "classic:1080")
	if len(pClassic) != 2 || len(eClassic) != 0 {
		t.Fatalf("classic-only partition = (%d, %d), want (2, 0)", len(pClassic), len(eClassic))
	}

	// Downloaded local row exposes probed quality spec and gold HDR badge.
	title, spec := videoStreamTitleAndSpec(streams[0], false)
	if title != locales.PlayerLocal() || spec != "1080p · HDR · HEVC · 12.0M" {
		t.Fatalf("local outer row = (%q, %q), want (%q, %q)", title, spec, locales.PlayerLocal(), "1080p · HDR · HEVC · 12.0M")
	}
	badge, gold := videoStreamTriggerBadge("local", "local", streams)
	if badge != "1080p · HDR" || !gold {
		t.Fatalf("local trigger badge = (%q, %v), want (%q, true)", badge, gold, "1080p · HDR")
	}
}
