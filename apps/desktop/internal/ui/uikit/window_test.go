package uikit

import "testing"

func TestTitleBarInset(t *testing.T) {
	t.Parallel()

	orig := CaptionGap
	CaptionGap = 8
	t.Cleanup(func() { CaptionGap = orig })

	cases := []struct {
		name  string
		inset float32
		base  float32
		gap   float32
		want  float32
	}{
		{name: "zero inset preserves base", inset: 0, base: 18, gap: 8, want: 18},
		{name: "small inset preserves larger base", inset: 6, base: 20, gap: 8, want: 20},
		{name: "GTK right inset clears buttons", inset: 112, base: 18, gap: 8, want: 120},
		{name: "Windows caption gap clears buttons", inset: 138, base: 18, gap: 16, want: 154},
	}

	for _, tc := range cases {
		CaptionGap = tc.gap
		if got := TitleBarInset(tc.inset, tc.base); got != tc.want {
			t.Errorf("%s: TitleBarInset(%v, %v) with gap=%v = %v, want %v",
				tc.name, tc.inset, tc.base, tc.gap, got, tc.want)
		}
	}
}
