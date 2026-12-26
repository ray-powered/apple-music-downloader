package setupupgrade

import (
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/shareext"
)

// Actions is the subset of desktop actions used by this view.
type Actions interface {
	ApplySettings(s mode.Settings)
	ChooseFolder(start string, done func(dir string))
	Starting() bool
	StartErr() string
	Reconnect()
	OpenURL(url string)
	ClearLegacyWrapper(done func(err string))
	SkipLegacyWrapper()
	ShareExtensionStatus() shareext.Status
	SetShareExtensionEnabled(enabled bool, done func(shareext.Status, string))
	RedeemWrapperTicket(server string, ticket string, done func(WrapperRedeemResult))
}
