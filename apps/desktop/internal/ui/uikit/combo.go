package uikit

// editableCombo shares one outline between a text input and a preset menu.
// Unlike autocomplete, the menu only opens on the chevron or an arrow key:
// typing a custom value and pressing Return must never accept a suggestion.
type EditableComboSpec struct {
	Key         string
	Title       string
	Placeholder string
	Unit        string
	Choices     []SettingsChoice
	Off         func() bool
	Saved       func() string
	Shown       func(focused bool) string
	ShowUnit    func(focused bool, text, saved string) bool
	IsDirty     func() (string, bool)
	SetDraft    func(string)
	ClearDraft  func()
	Parse       func(raw string) (string, bool)
	OnInvalid   func()
	Apply       func(val string)
}
