package ruleshooks

import (
	"github.com/egoist/mygo/ui"
)

// EditorState holds the sheets and delete-focus targets for one window.
type EditorState struct {
	RuleAddBtn            ui.Element
	RuleMoreBtns          map[string]ui.Element
	PendingRuleDeleteID   string
	PendingRuleFocus      []string
	PendingRuleFocusKeyed bool
	HookAddBtn            ui.Element
	HookToggleBtn         ui.Element
	HookMoreBtns          map[string]ui.Element
	PendingHookDeleteName string
	PendingHookFocus      []string
	PendingHookFocusKeyed bool
	HookAsk               *HookSheet
	RuleAsk               *RuleSheet
}
