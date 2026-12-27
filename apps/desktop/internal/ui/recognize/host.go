package recognize

import (
	"context"

	"github.com/SyngUp/amcore-hiro-go/player"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/internal/client"
)

// File describes a local selection without passing a path or encoded audio
// through the UI. Decode starts a worker and reports 16 kHz mono PCM on the UI thread.
type File struct {
	Name   string
	Size   int64
	Decode func(ctx context.Context, done func([]int16, string))
}

type FileReady = func(file File, err string)

// Host provides live state and shell operations to the recognize view.
type Host interface {
	Art() *artwork.Cache
	ArtKey(template string, px int) (string, int)
	ArtistText(read func() uikit.ArtistByline, color func() style.Color) ui.Element
	AutoFocusHome() bool
	BeginRecognizeFileRead() FileReady
	BindSwitchStage(stage ui.Element, dirFn func() int, blurSelf bool)
	CanCaptureSystemAudio() func() bool
	CanPlaySong(h client.SearchHit) bool
	ClearSearchSelection()
	EnsureSignals()
	FadeMotion(phases style.Attr) style.Attr
	FadePresence() style.Attr
	GoHomeRoot(focusHome bool)
	HasPlayer() bool
	HeroCompact() bool
	HeroCoverSize() float32
	HeroTitleSize(title string) float32
	HoldArt(template string, px int) (*ui.Signal[ui.ImageSource], func())
	IsPhone() bool
	MainSize() *ui.Signal[ui.Size]
	MobileTabBarShown() bool
	OfflineBanner()
	OpenOrDownload(h client.SearchHit)
	OpenRecognizedAlbum(h client.SearchHit)
	PageBottomInset() float32
	PageMotion() bool
	PageWidth() float32
	PickRecognizeFile() func(done FileReady)
	PlaySongSynced(h client.SearchHit, account string, fallback string, anchor player.SyncAnchor)
	PlayerEnabled() bool
	ReadRecognizePath() func(path string, done FileReady)
	RecognizeEditionControl(h client.SearchHit)
	RecognizeHitState(h client.SearchHit) (store.MarkState, bool)
	RecognizeOwnershipText(h client.SearchHit) string
	RecognizeSource() *AudioCaptureSource
	RecognizeSourceDisplay(fileName string, source string) string
	RecognizeSourceSet() *bool
	RevConn() *ui.Signal[uint64]
	RevRecognize() *ui.Signal[uint64]
	RevealMotion() style.Attr
	ScrollPane(key string, gutter float32, children func(uikit.ScrollViewport)) ui.Element
	SetRecognizeAutoPlay(on bool)
	Settings() mode.Settings
	SongLength(ms int) string
	SongLine(h client.SearchHit) string
	SongStorefront(h client.SearchHit, account string, fallback string) string
	StageSwitchMotion(enter uikit.StageEnterMode, blurSelf bool) style.Attr
	StartAudioCapture() func(source AudioCaptureSource, onChunk func(pcm []int16, level float32), onError func(msg string)) (stop func(), err error)
	StartLiveRecognition(source AudioCaptureSource)
	StopMicRecognition()
	Store() *store.Store
	Sync()
	SyncStore()
	SystemAudioIsTabOnly() bool
	TileArtPixels(c *ui.Context, size float32) int
	TileHints(h client.SearchHit, size float32) string
	TriggerRecognizePick()
	UnappliedSafeArea() ui.Insets
	WinHeight() float32
	WinWidth() float32
}

// View binds the screen to its host without copying application state.
type View struct{ Host }
