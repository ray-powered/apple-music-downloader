package uikit

import "testing"

func TestIsAppleBrowserPlatform(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		uaPlatform  string
		navPlatform string
		userAgent   string
		want        bool
	}{
		{
			name:        "macOS Chromium Client Hints",
			uaPlatform:  "macOS",
			navPlatform: "MacIntel",
			userAgent:   "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36",
			want:        true,
		},
		{
			name:        "macOS Safari without userAgentData",
			navPlatform: "MacIntel",
			userAgent:   "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/18.0 Safari/605.1.15",
			want:        true,
		},
		{
			name:        "iPadOS desktop mode",
			navPlatform: "MacIntel",
			userAgent:   "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15",
			want:        true,
		},
		{
			name:        "Windows Chromium",
			uaPlatform:  "Windows",
			navPlatform: "Win32",
			userAgent:   "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/131.0.0.0",
			want:        false,
		},
		{
			name:        "Linux Firefox",
			navPlatform: "Linux x86_64",
			userAgent:   "Mozilla/5.0 (X11; Linux x86_64; rv:132.0) Gecko/20100101 Firefox/132.0",
			want:        false,
		},
		{
			name:        "Android Chrome",
			uaPlatform:  "Android",
			navPlatform: "Linux armv8l",
			userAgent:   "Mozilla/5.0 (Linux; Android 14; Pixel 8) Chrome/131.0.0.0 Mobile Safari/537.36",
			want:        false,
		},
		{
			name:       "Client Hints overrides spoofed macOS UA on Windows",
			uaPlatform: "Windows",
			userAgent:  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)",
			want:       false,
		},
		{
			name:      "UserAgent fallback on macOS",
			userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15",
			want:      true,
		},
		{
			name: "Empty navigator values",
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := IsAppleBrowserPlatform(tc.uaPlatform, tc.navPlatform, tc.userAgent); got != tc.want {
				t.Fatalf("IsAppleBrowserPlatform(%q, %q, %q) = %v, want %v",
					tc.uaPlatform, tc.navPlatform, tc.userAgent, got, tc.want)
			}
		})
	}
}

func TestShortcutLabels(t *testing.T) {
	t.Parallel()

	if got := FieldShortcutLabel(true); got != "⌘L" {
		t.Fatalf("FieldShortcutLabel(true) = %q, want %q", got, "⌘L")
	}
	if got := FieldShortcutLabel(false); got != "Ctrl L" {
		t.Fatalf("FieldShortcutLabel(false) = %q, want %q", got, "Ctrl L")
	}
	if got := SubmitShortcutLabel(true); got != "⌘↵" {
		t.Fatalf("SubmitShortcutLabel(true) = %q, want %q", got, "⌘↵")
	}
	if got := SubmitShortcutLabel(false); got != "Ctrl ↵" {
		t.Fatalf("SubmitShortcutLabel(false) = %q, want %q", got, "Ctrl ↵")
	}
}
