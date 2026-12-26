package settings

import (
	"amdl/apps/desktop/internal/cliinstall"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/shareext"
	"amdl/internal/fontpack"
)

// Actions is the subset of desktop actions used by this view.
type Actions interface {
	ApplySettings(s mode.Settings)
	TestServer(address string, done func([]mode.Check))
	CopyText(s string)
	ClipboardText() string
	ChooseFolder(start string, done func(dir string))
	Starting() bool
	StartErr() string
	Shared() string
	CanManageLocalCredentials() bool
	ExportAccountBundle(selector string, defaultName string, done func(savedName string, errText string))
	ImportAccountBundle(done func(res AccountImportResult))
	ImportWrapperDir(done func(res AccountImportResult))
	ResetLockedAccount(selector string, done func(errText string))
	OpenURL(url string)
	ChosenLocale() string
	SetLocale(tag string)
	CLIStatus() cliinstall.Status
	InstallCLI(force bool, done func(cliinstall.Status, string))
	UninstallCLI(done func(cliinstall.Status, string))
	ShareExtensionStatus() shareext.Status
	SetShareExtensionEnabled(enabled bool, done func(shareext.Status, string))
	OpenShareExtensionSettings()
	FontPackStatus() fontpack.Status
	InstallFontPack()
	UninstallFontPack()
}
