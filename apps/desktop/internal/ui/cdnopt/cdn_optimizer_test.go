package cdnopt

import (
	"testing"

	"amdl/internal/client"
)

func TestToggleMediaCDNIPHelper(t *testing.T) {
	t.Parallel()
	got := toggleMediaCDNIP("", "221.231.47.26")
	if got != "221.231.47.26" {
		t.Fatalf("add first = %q, want 221.231.47.26", got)
	}
	got = toggleMediaCDNIP(got, "17.253.85.137")
	if got != "221.231.47.26, 17.253.85.137" {
		t.Fatalf("add second = %q", got)
	}
	got = toggleMediaCDNIP(got, "221.231.47.26")
	if got != "17.253.85.137" {
		t.Fatalf("remove first = %q", got)
	}
	got = toggleMediaCDNIP(got, "17.253.85.137")
	if got != "" {
		t.Fatalf("remove last = %q, want empty", got)
	}
}

func TestMediaCDNExplicitDNSAndPoolProgress(t *testing.T) {
	t.Parallel()
	if !mediaCDNValuesEqual("", "") || mediaCDNValuesEqual("invalid", "") || mediaCDNValuesEqual("192.0.2.1", "") {
		t.Fatal("DNS card must be applied only when no addresses are pinned")
	}
	if !mediaCDNValuesEqual("192.0.2.1, 192.0.2.2", "192.0.2.2,192.0.2.1") {
		t.Fatal("equivalent pools must have the same applied state")
	}
	last := float32(0)
	for _, phase := range []string{"probing", "benchmarking", "benchmarking_cold", "comparing_pools", "validating"} {
		for i := 0; i <= 6; i++ {
			progress := mediaCDNProgressRatio(client.MediaCDNOptimizeSnapshot{Phase: phase, Done: i, Total: 6})
			if progress < last-0.0001 || progress >= 1 || (i > 0 && progress <= last) {
				t.Fatalf("phase %q sample %d: %v -> %v", phase, i, last, progress)
			}
			last = progress
		}
	}
}
