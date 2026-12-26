package player

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/motion"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// Host provides live state and shell operations to the player view.
type Host interface {
	Actions() Actions
	AppleFilterQuery() string
	AppleLibraryAccount() string
	ApplePage(kind string, it domain.AppleLibraryItem) (client.SearchHit, store.PageSource)
	AppleTileMeta(kind string, it domain.AppleLibraryItem) (name string, sub string)
	Art() *artwork.Cache
	ArtKey(template string, px int) (string, int)
	BeginMotionCapture(label string, virtualDur time.Duration)
	ConfigVal(key string) any
	EditableCombo(spec uikit.EditableComboSpec)
	EffectiveSafeArea() ui.Insets
	EffectiveUIFont() string
	EnsureSettingsSignals()
	EnsureSignals()
	FadeEdges(sc ui.Element, st *ui.ScrollState)
	FadeMotion(phases style.Attr) style.Attr
	FadePresence() style.Attr
	FilterAppleItems(items []domain.AppleLibraryItem, q string) []domain.AppleLibraryItem
	FocusAdjacentSidebar(keyed bool) bool
	ForgetTheme(c *ui.Context)
	GoSettings(page string)
	HoldArt(template string, px int) (*ui.Signal[ui.ImageSource], func())
	HoldMotion(p *ui.VideoPlayer) func()
	InputSeq() uint64
	IsBrowserHost() bool
	IsPhone() bool
	IsTouch() bool
	LastInputMods() ui.Modifiers
	LocalAccountMissing() bool
	LyricSizeDirty() *ui.Signal[bool]
	LyricSizeDraft() *ui.Signal[string]
	LyricSizeInvalid() *ui.Signal[bool]
	MobilePlayerVisible() bool
	Motion() *motion.Cache
	MotionPlayer(master string) *ui.VideoPlayer
	MvSupported() bool
	NoMotion() bool
	ObserveUserInput(ev ui.InputEvent)
	OpenAlbum(h client.SearchHit)
	OpenArtistDirect(h client.SearchHit, storefront string)
	PageMotion() bool
	PlayVideoJob(j *store.Job)
	Player() *Playback
	PlayerArtistLinks(keyPrefix string, b uikit.ArtistByline, textStyle style.Attr, containerStyle style.Attr, focusRing bool, passThrough func() bool, onClick func(client.ArtistCredit), register func(ui.Element))
	PlayerTitleFade() style.Attr
	RegisterDarkMemo(c *ui.Context) *ui.Memo[bool]
	ResolveTrackCredits(current func() listening.Track) func() listening.Track
	RevAlbum() *ui.Signal[uint64]
	RevJobStatus() *ui.Signal[uint64]
	RevRecords() *ui.Signal[uint64]
	RevSettingsForm() *ui.Signal[uint64]
	RevThemeDraft() *ui.Signal[uint64]
	RevThemes() *ui.Signal[uint64]
	RevealMotion() style.Attr
	RootEl() ui.Element
	RuntimeSettings() mode.Settings
	ScaleDuration(d time.Duration) time.Duration
	Screen() *ui.Signal[uikit.Screen]
	SetSettings(next mode.Settings)
	Settings() mode.Settings
	SettingsChildren(visible func() bool, rows func())
	SettingsDraft() *mode.Settings
	SettingsPage() *ui.Signal[string]
	Slowed(a ui.Animation) ui.Animation
	Store() *store.Store
	StyleLibraryPlayTile(el ui.Element)
	Sync()
	SyncStore()
	SyncTextsLocale()
	SyncTheme(c *ui.Context)
	TabSeq() uint64
	Theme() *ui.Signal[string]
	TitleAlbumChromeVisible() bool
	UnappliedSafeArea() ui.Insets
}

// View binds the screen to its host without copying application state.
type View struct{ Host }
