package recognize

import "testing"

func TestOffsetRoundsAcrossMinute(t *testing.T) {
	t.Parallel()
	for sec, want := range map[float64]string{-2: "00:00", 59.49: "00:59", 59.5: "01:00", 3600: "60:00"} {
		if got := formatOffsetSeconds(sec); got != want {
			t.Errorf("offset %v rendered as %q, want %q", sec, got, want)
		}
	}
}
