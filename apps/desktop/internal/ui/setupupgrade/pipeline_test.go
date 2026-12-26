package setupupgrade

import (
	"testing"
)

func TestUpgradeDisplayVersion(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
	}{
		{"v2.5.0", "2.5"},
		{"2.5.1", "2.5"},
		{"v2.5.0-rc.1", "2.5"},
		{"v3.0.0", "3.0"},
		{"v2.4.1-25-gbee19190-dirty", ""},
		{"v2.4.1-25-gbee19190", ""},
		{"dev", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := upgradeDisplayVersion(tc.in); got != tc.want {
			t.Errorf("upgradeDisplayVersion(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
