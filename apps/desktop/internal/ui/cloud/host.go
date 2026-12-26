package cloud

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
)

// Host provides live state and shell operations to the cloud view.
type Host interface {
	AppleLibraryAccount() string
	ArtKey(template string, px int) (string, int)
	CloudForm() *Form
	CloudOpen() *ui.Signal[bool]
	Demo() bool
	DialogBase(open *ui.Signal[bool], fn func(back ui.Element, panel ui.Element))
	HasBrowserDemo() bool
	HoldArt(template string, px int) (*ui.Signal[ui.ImageSource], func())
	IsPhone() bool
	PageURL(p *store.AlbumPage, j *store.Job) string
	PickAudioFiles() func(done func(AudioSelection))
	PickAudioFolder() func(done func(AudioSelection))
	PickCoverImageFile() func(done func(name string, contentType string, data []byte, err string))
	PickImageFile() func(done func(name string, contentType string, data []byte, err string))
	RevCloud() *ui.Signal[uint64]
	RevServer() *ui.Signal[uint64]
	RevealMotion() style.Attr
	ScanAudioPaths() func(paths []string, done func(AudioSelection))
	SetCloudForm(form *Form)
	SongLength(ms int) string
	Store() *store.Store
	SyncStore()
}

// View binds the screen to its host without copying application state.
type View struct{ Host }
