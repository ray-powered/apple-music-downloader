package ruleshooks

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/locales"
	"amdl/internal/outputrule"
)

func TestLocalizeRuleErrorWithRealOutputruleCheckTextAndCJKColumns(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Real outputrule.CheckText Go unmarshal type errors must never leak Go types.
	for _, raw := range []string{
		`{"version":"bad","name":"x","actions":[{"processor":"trim"}]}`,
		`{"version":1,"name":"x","conditions":"not-an-array","actions":[{"processor":"trim"}]}`,
		`{"version":1,"name":"x","actions":[{"processor":123}]}`,
	} {
		_, err := outputrule.CheckText(raw)
		if err == nil {
			t.Fatalf("expected error from outputrule.CheckText(%s)", raw)
		}
		msg, _ := LocalizeRuleError(err, raw)
		lower := strings.ToLower(msg)
		for _, leaked := range []string{"cannot unmarshal", "into go", "outputrule.", "struct field"} {
			if strings.Contains(lower, leaked) {
				t.Fatalf("localizeRuleError leaked %q in %q (raw err=%v)", leaked, msg, err)
			}
		}
		if !strings.Contains(msg, locales.RuleErrInvalidFieldType()) {
			t.Fatalf("localizeRuleError(%s) = %q, want %q", raw, msg, locales.RuleErrInvalidFieldType())
		}
	}

	// 2. Chinese JSON syntax error must compute 1-based column by Unicode rune, not UTF-8 bytes.
	cjkBad := "{\"name\":\"中文名称\", bad}"
	_, err := outputrule.CheckText(cjkBad)
	if err == nil {
		t.Fatal("expected syntax error on CJK JSON")
	}
	msg, _ := LocalizeRuleError(err, cjkBad)
	// Characters before 'b': { " n a m e " : " 中 文 名 称 " , space -> 16 runes -> col 17 (bytes would be 25!).
	want := locales.RuleErrSyntaxAt("1", "17")
	if msg != want {
		t.Fatalf("CJK JSON syntax location = %q, want rune-based %q (raw err=%v)", msg, want, err)
	}
}
