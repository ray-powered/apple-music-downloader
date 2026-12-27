package ui

import (
	"github.com/SyngUp/amcore-hiro-go/player"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	recognizeui "amdl/apps/desktop/internal/ui/recognize"
	"amdl/internal/client"
)

type RecognizeFile = recognizeui.File
type RecognizeFileReady = recognizeui.FileReady
type AudioCaptureSource = recognizeui.AudioCaptureSource

const AudioCaptureMic = recognizeui.AudioCaptureMic
const AudioCaptureSystem = recognizeui.AudioCaptureSystem
const recognizeMaxMicSamples = recognizeui.RecognizeMaxMicSamples
const recognizeMaxListenWall = recognizeui.RecognizeMaxListenWall
const recognizeSilenceThreshold = recognizeui.RecognizeSilenceThreshold
const recognizeMicUIThrottleDelay = recognizeui.RecognizeMicUIThrottleDelay
const recognizeCaptureLead = recognizeui.RecognizeCaptureLead

type recognizeHost struct{ *App }

func (h recognizeHost) Art() *artwork.Cache { return h.App.Art }

func (h recognizeHost) ArtKey(template string, px int) (string, int) { return artKey(template, px) }

func (h recognizeHost) ArtistText(read func() artistByline, color func() style.Color) ui.Element {
	return h.App.artistText(read, color)
}

func (h recognizeHost) AutoFocusHome() bool { return h.App.autoFocusHome() }

func (h recognizeHost) BeginRecognizeFileRead() RecognizeFileReady {
	return h.App.beginRecognizeFileRead()
}

func (h recognizeHost) BindSwitchStage(stage ui.Element, dirFn func() int, blurSelf bool) {
	h.App.bindSwitchStage(stage, dirFn, blurSelf)
}

func (h recognizeHost) CanCaptureSystemAudio() func() bool { return h.App.CanCaptureSystemAudio }

func (host recognizeHost) CanPlaySong(h client.SearchHit) bool { return host.App.canPlaySong(h) }

func (h recognizeHost) ClearSearchSelection() { h.App.clearSearchSelection() }

func (h recognizeHost) EnsureSignals() { h.App.ensureSignals() }

func (h recognizeHost) FadeMotion(phases style.Attr) style.Attr { return h.App.fadeMotion(phases) }

func (h recognizeHost) FadePresence() style.Attr { return h.App.fadePresence() }

func (h recognizeHost) GoHomeRoot(focusHome bool) { h.App.goHomeRoot(focusHome) }

func (h recognizeHost) HasPlayer() bool { return h.App.Player != nil }

func (h recognizeHost) HeroCompact() bool { return h.App.heroCompact() }

func (h recognizeHost) HeroCoverSize() float32 {
	return pageHero(h.App.pageWidth(), h.App.heroCompact()).cover
}

func (h recognizeHost) HeroTitleSize(title string) float32 {
	return pageHero(h.App.pageWidth(), h.App.heroCompact()).titleFor(title)
}

func (h recognizeHost) HoldArt(template string, px int) (*ui.Signal[ui.ImageSource], func()) {
	return h.App.holdArt(template, px)
}

func (h recognizeHost) IsPhone() bool { return h.App.isPhone() }

func (h recognizeHost) MainSize() *ui.Signal[ui.Size] { return h.App.sig.mainSize }

func (h recognizeHost) MobileTabBarShown() bool { return h.App.mobileTabBarShown() }

func (h recognizeHost) OfflineBanner() { h.App.offlineBanner() }

func (host recognizeHost) OpenOrDownload(h client.SearchHit) { host.App.openOrDownload(h) }

func (host recognizeHost) OpenRecognizedAlbum(h client.SearchHit) { host.App.openRecognizedAlbum(h) }

func (h recognizeHost) PageBottomInset() float32 { return h.App.pageBottomInset() }

func (h recognizeHost) PageMotion() bool { return h.App.PageMotion }

func (h recognizeHost) PageWidth() float32 { return h.App.pageWidth() }

func (h recognizeHost) PickRecognizeFile() func(done RecognizeFileReady) {
	return h.App.PickRecognizeFile
}

func (host recognizeHost) PlaySongSynced(h client.SearchHit, account string, fallback string, anchor player.SyncAnchor) {
	host.App.playSongSynced(h, account, fallback, anchor)
}

func (h recognizeHost) PlayerEnabled() bool { return h.App.Player.Enabled() }

func (h recognizeHost) ReadRecognizePath() func(path string, done RecognizeFileReady) {
	return h.App.ReadRecognizePath
}

func (host recognizeHost) RecognizeEditionControl(h client.SearchHit) {
	host.App.recognizeEditionControl(h)
}

func (host recognizeHost) RecognizeHitState(h client.SearchHit) (store.MarkState, bool) {
	return host.App.recognizeHitState(h)
}

func (host recognizeHost) RecognizeOwnershipText(h client.SearchHit) string {
	return host.App.recognizeOwnershipText(h)
}

func (h recognizeHost) RecognizeSource() *AudioCaptureSource { return &h.App.recognizeSource }

func (h recognizeHost) RecognizeSourceDisplay(fileName string, source string) string {
	return h.App.recognizeSourceDisplay(fileName, source)
}

func (h recognizeHost) RecognizeSourceSet() *bool { return &h.App.recognizeSourceSet }

func (h recognizeHost) RevConn() *ui.Signal[uint64] { return h.App.sig.revConn }

func (h recognizeHost) RevRecognize() *ui.Signal[uint64] { return h.App.sig.revRecognize }

func (h recognizeHost) RevealMotion() style.Attr { return h.App.revealMotion() }

func (h recognizeHost) ScrollPane(key string, gutter float32, children func(scrollViewport)) ui.Element {
	return h.App.scrollPane(key, gutter, children)
}

func (h recognizeHost) Settings() mode.Settings { return h.App.Settings }

func (h recognizeHost) SongLength(ms int) string { return h.App.songLength(ms) }

func (host recognizeHost) SongLine(h client.SearchHit) string { return host.App.songLine(h) }

func (host recognizeHost) SongStorefront(h client.SearchHit, account string, fallback string) string {
	return host.App.songStorefront(h, account, fallback)
}

func (h recognizeHost) StageSwitchMotion(enter stageEnterMode, blurSelf bool) style.Attr {
	return h.App.stageSwitchMotion(enter, blurSelf)
}

func (h recognizeHost) StartAudioCapture() func(source AudioCaptureSource, onChunk func(pcm []int16, level float32), onError func(msg string)) (stop func(), err error) {
	return h.App.StartAudioCapture
}

func (h recognizeHost) StartLiveRecognition(source AudioCaptureSource) {
	h.App.startLiveRecognition(source)
}

func (h recognizeHost) StopMicRecognition() { h.App.stopMicRecognition() }

func (h recognizeHost) Store() *store.Store { return h.App.Store }

func (h recognizeHost) SystemAudioIsTabOnly() bool { return h.App.SystemAudioIsTabOnly }

func (h recognizeHost) TileArtPixels(c *ui.Context, size float32) int {
	return h.App.tileArtPixels(c, size)
}

func (host recognizeHost) TileHints(h client.SearchHit, size float32) string {
	return host.App.tileHints(h, size)
}

func (h recognizeHost) TriggerRecognizePick() { h.App.triggerRecognizePick() }

func (h recognizeHost) UnappliedSafeArea() ui.Insets { return h.App.unappliedSafeArea() }

func (h recognizeHost) WinHeight() float32 { return h.App.winHeight() }

func (h recognizeHost) WinWidth() float32 { return h.App.winWidth() }

func (a *App) systemAudioSupported() bool {
	return recognizeui.View{Host: recognizeHost{a}}.SystemAudioSupported()
}

func (a *App) systemAudioLabel() string {
	return recognizeui.View{Host: recognizeHost{a}}.SystemAudioLabel()
}

func (a *App) recognizeScreen() { recognizeui.View{Host: recognizeHost{a}}.RecognizeScreen() }
