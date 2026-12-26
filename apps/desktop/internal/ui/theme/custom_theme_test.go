package theme

import (
	"testing"

	s "github.com/egoist/mygo/style"

	"amdl/internal/themes"
)

func TestAllBuiltinThemesContrastAndRegistry(t *testing.T) {
	t.Parallel()
	list := BuiltinThemes()
	if len(list) != len(themes.BuiltinIDs) {
		t.Fatalf("BuiltinThemes count = %d, themes.BuiltinIDs = %d", len(list), len(themes.BuiltinIDs))
	}
	seen := map[string]bool{}
	for _, th := range list {
		seen[th.ID] = true
		if !themes.IsBuiltin(th.ID) {
			t.Errorf("preset %q missing from themes.BuiltinIDs", th.ID)
		}
		cp := th.Clone()
		if err := themes.NormalizeAndValidate(&cp); err != nil {
			t.Errorf("preset %q failed validation: %v", th.ID, err)
		}
		for _, dark := range []bool{true, false} {
			tok := CompileTokens(&th, dark, s.Color{})
			side := "light"
			if dark {
				side = "dark"
			}
			if r := Contrast(tok.Fg, tok.Ground); r < 4.5 {
				t.Errorf("preset %q (%s) Fg/Ground contrast = %.2f < 4.5", th.ID, side, r)
			}
			if r := Contrast(tok.AccentInk, tok.Accent); r < 4.5 {
				t.Errorf("preset %q (%s) AccentInk/Accent contrast = %.2f < 4.5", th.ID, side, r)
			}
			if r := Contrast(tok.PillInk, tok.Pill); r < 4.5 {
				t.Errorf("preset %q (%s) PillInk/Pill contrast = %.2f < 4.5", th.ID, side, r)
			}
		}
	}
	for _, id := range themes.BuiltinIDs {
		if !seen[id] {
			t.Errorf("themes.BuiltinIDs contains %q without matching preset in BuiltinThemes()", id)
		}
	}
}
