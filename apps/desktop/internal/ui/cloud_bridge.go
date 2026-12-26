package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	cloudui "amdl/apps/desktop/internal/ui/cloud"
)

type PickedAudioFile = cloudui.PickedAudioFile
type AudioSelection = cloudui.AudioSelection
type cloudTransferSource = cloudui.CloudTransferSource
type cloudUploadDraft = cloudui.CloudUploadDraft
type cloudForm = cloudui.Form

type cloudHost struct{ *App }

func (h cloudHost) AppleLibraryAccount() string { return h.App.appleLibraryAccount() }

func (h cloudHost) ArtKey(template string, px int) (string, int) { return artKey(template, px) }

func (h cloudHost) CloudForm() *cloudForm { return h.App.cloud }

func (h cloudHost) CloudOpen() *ui.Signal[bool] { return h.App.sig.cloudOpen }

func (h cloudHost) Demo() bool { return h.App.Demo }

func (h cloudHost) DialogBase(open *ui.Signal[bool], fn func(back ui.Element, panel ui.Element)) {
	h.App.dialogBase(open, fn)
}

func (h cloudHost) HasBrowserDemo() bool { return h.App.BrowserDemo != nil }

func (h cloudHost) HoldArt(template string, px int) (*ui.Signal[ui.ImageSource], func()) {
	return h.App.holdArt(template, px)
}

func (h cloudHost) IsPhone() bool { return h.App.isPhone() }

func (h cloudHost) PageURL(p *store.AlbumPage, j *store.Job) string { return h.App.pageURL(p, j) }

func (h cloudHost) PickAudioFiles() func(done func(AudioSelection)) { return h.App.PickAudioFiles }

func (h cloudHost) PickAudioFolder() func(done func(AudioSelection)) { return h.App.PickAudioFolder }

func (h cloudHost) PickCoverImageFile() func(done func(name string, contentType string, data []byte, err string)) {
	return h.App.PickCoverImageFile
}

func (h cloudHost) PickImageFile() func(done func(name string, contentType string, data []byte, err string)) {
	return h.App.PickImageFile
}

func (h cloudHost) RevCloud() *ui.Signal[uint64] { return h.App.sig.revCloud }

func (h cloudHost) RevServer() *ui.Signal[uint64] { return h.App.sig.revServer }

func (h cloudHost) RevealMotion() style.Attr { return h.App.revealMotion() }

func (h cloudHost) ScanAudioPaths() func(paths []string, done func(AudioSelection)) {
	return h.App.ScanAudioPaths
}

func (h cloudHost) SetCloudForm(form *cloudForm) { h.App.cloud = form }

func (h cloudHost) SongLength(ms int) string { return h.App.songLength(ms) }

func (h cloudHost) Store() *store.Store { return h.App.Store }

func (a *App) canOpenCloud() bool { return cloudui.View{Host: cloudHost{a}}.CanOpenCloud() }

func (a *App) cloudAvailable() bool { return cloudui.View{Host: cloudHost{a}}.CloudAvailable() }

func (a *App) cloudTransferSourceFor(p *store.AlbumPage, j *store.Job) (cloudTransferSource, bool) {
	return cloudui.View{Host: cloudHost{a}}.CloudTransferSourceFor(p, j)
}

func (a *App) cloudTransferAvailable(p *store.AlbumPage, j *store.Job) bool {
	return cloudui.View{Host: cloudHost{a}}.CloudTransferAvailable(p, j)
}

func (a *App) openCloudUpload() { cloudui.View{Host: cloudHost{a}}.OpenCloudUpload() }

func (a *App) openCloudUploadFile(name string, data []byte) {
	cloudui.View{Host: cloudHost{a}}.OpenCloudUploadFile(name, data)
}

func (a *App) openCloudUploadDroppedPaths(paths []string) {
	cloudui.View{Host: cloudHost{a}}.OpenCloudUploadDroppedPaths(paths)
}

func (a *App) applyUploadSelection(d *cloudUploadDraft, sel AudioSelection, replace bool) {
	cloudui.View{Host: cloudHost{a}}.ApplyUploadSelection(d, sel, replace)
}

func (a *App) openCloudUploadRecord(r store.Record) {
	cloudui.View{Host: cloudHost{a}}.OpenCloudUploadRecord(r)
}

func (a *App) openCloudTransfer(src cloudTransferSource) {
	cloudui.View{Host: cloudHost{a}}.OpenCloudTransfer(src)
}

func (a *App) openCloudTracks() { cloudui.View{Host: cloudHost{a}}.OpenCloudTracks() }

func (a *App) cloudDialog() { cloudui.View{Host: cloudHost{a}}.CloudDialog() }

func (a *App) cloudNowSlot() { cloudui.View{Host: cloudHost{a}}.CloudNowSlot() }
