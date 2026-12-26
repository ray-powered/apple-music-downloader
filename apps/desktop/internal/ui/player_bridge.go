package ui

import (
	"time"

	"github.com/SyngUp/amcore-hiro-go/player"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/motion"
	"amdl/apps/desktop/internal/playerstate"
	"amdl/apps/desktop/internal/store"
	playerui "amdl/apps/desktop/internal/ui/player"
	"amdl/internal/client"
	"amdl/internal/domain"
)

const qOrderRow = playerui.QOrderRow

func playbackQualitySpec(codec string, depth int, rate int, bitrate int) (string, bool) {
	return playerui.PlaybackQualitySpec(codec, depth, rate, bitrate)
}

type Playback = playerui.Playback

const slowOpenDelay = playerui.SlowOpenDelay
const slowRebufferDelay = playerui.SlowRebufferDelay

func NewPlayback() *Playback { return playerui.NewPlayback() }

const volumeSlider = playerui.VolumeSlider

type lyricFace = playerui.LyricFace
type lyricMix = playerui.LyricMix
type playerPane = playerui.PlayerPane

const lyricsPane = playerui.LyricsPane
const queuePane = playerui.QueuePane
const spatialPane = playerui.SpatialPane
const closedPane = playerui.ClosedPane
const deckBottom = playerui.DeckBottom
const spatialRibbonHeight = playerui.SpatialRibbonHeight
const portraitSpatialInset = playerui.PortraitSpatialInset
const NotchOpenW = playerui.NotchOpenW
const NotchIdleW = playerui.NotchIdleW
const NotchHelloW = playerui.NotchHelloW
const NotchFullW = playerui.NotchFullW
const NotchFullH = playerui.NotchFullH

type NotchState = playerui.NotchState
type qualityKey = playerui.QualityKey

type playerHost struct{ *App }

func (h playerHost) Actions() playerui.Actions { return h.App.Act }

func (h playerHost) AppleFilterQuery() string { return h.App.appleFilterQuery() }

func (h playerHost) AppleLibraryAccount() string { return h.App.appleLibraryAccount() }

func (h playerHost) ApplePage(kind string, it domain.AppleLibraryItem) (client.SearchHit, store.PageSource) {
	return h.App.applePage(kind, it)
}

func (h playerHost) AppleTileMeta(kind string, it domain.AppleLibraryItem) (name string, sub string) {
	return appleTileMeta(kind, it)
}

func (h playerHost) Art() *artwork.Cache { return h.App.Art }

func (h playerHost) ArtKey(template string, px int) (string, int) { return artKey(template, px) }

func (h playerHost) BeginMotionCapture(label string, virtualDur time.Duration) {
	h.App.beginMotionCapture(label, virtualDur)
}

func (h playerHost) ConfigVal(key string) any { return h.App.configVal(key) }

func (h playerHost) EditableCombo(spec editableComboSpec) { h.App.editableCombo(spec) }

func (h playerHost) EffectiveSafeArea() ui.Insets { return h.App.effectiveSafeArea() }

func (h playerHost) EffectiveUIFont() string { return h.App.effectiveUIFont() }

func (h playerHost) EnsureSettingsSignals() { h.App.set.EnsureSignals() }

func (h playerHost) EnsureSignals() { h.App.ensureSignals() }

func (h playerHost) FadeEdges(sc ui.Element, st *ui.ScrollState) { h.App.fadeEdges(sc, st) }

func (h playerHost) FadeMotion(phases style.Attr) style.Attr { return h.App.fadeMotion(phases) }

func (h playerHost) FadePresence() style.Attr { return h.App.fadePresence() }

func (h playerHost) FilterAppleItems(items []domain.AppleLibraryItem, q string) []domain.AppleLibraryItem {
	return filterAppleItems(items, q)
}

func (h playerHost) FocusAdjacentSidebar(keyed bool) bool { return h.App.focusAdjacentSidebar(keyed) }

func (h playerHost) ForgetTheme(c *ui.Context) { h.App.forgetTheme(c) }

func (h playerHost) HoldArt(template string, px int) (*ui.Signal[ui.ImageSource], func()) {
	return h.App.holdArt(template, px)
}

func (h playerHost) HoldMotion(p *ui.VideoPlayer) func() { return h.App.holdMotion(p) }

func (h playerHost) InputSeq() uint64 { return h.App.inputSeq }

func (h playerHost) IsBrowserHost() bool { return h.App.isBrowserHost() }

func (h playerHost) IsPhone() bool { return h.App.isPhone() }

func (h playerHost) IsTouch() bool { return h.App.isTouch() }

func (h playerHost) LastInputMods() ui.Modifiers { return h.App.lastInputMods }

func (h playerHost) LocalAccountMissing() bool { return h.App.localAccountMissing() }

func (h playerHost) LyricSizeDirty() *ui.Signal[bool] { return h.App.set.LyricSizeDirty }

func (h playerHost) LyricSizeDraft() *ui.Signal[string] { return h.App.set.LyricSizeDraft }

func (h playerHost) LyricSizeInvalid() *ui.Signal[bool] { return h.App.set.LyricSizeInvalid }

func (h playerHost) MobilePlayerVisible() bool { return h.App.mobilePlayerVisible() }

func (h playerHost) Motion() *motion.Cache { return h.App.Motion }

func (h playerHost) MotionPlayer(master string) *ui.VideoPlayer { return h.App.motionPlayer(master) }

func (h playerHost) MvSupported() bool { return h.App.mvSupported() }

func (h playerHost) NoMotion() bool { return h.App.NoMotion }

func (h playerHost) ObserveUserInput(ev ui.InputEvent) { h.App.observeUserInput(ev) }

func (host playerHost) OpenArtistDirect(h client.SearchHit, storefront string) {
	host.App.openArtistDirect(h, storefront)
}

func (h playerHost) PageMotion() bool { return h.App.PageMotion }

func (h playerHost) PlayVideoJob(j *store.Job) { h.App.playVideoJob(j) }

func (h playerHost) Player() *Playback { return h.App.Player }

func (h playerHost) PlayerArtistLinks(keyPrefix string, b artistByline, textStyle style.Attr, containerStyle style.Attr, focusRing bool, passThrough func() bool, onClick func(client.ArtistCredit), register func(ui.Element)) {
	h.App.playerArtistLinks(keyPrefix, b, textStyle, containerStyle, focusRing, passThrough, onClick, register)
}

func (h playerHost) PlayerTitleFade() style.Attr { return h.App.playerTitleFade() }

func (h playerHost) RegisterDarkMemo(c *ui.Context) *ui.Memo[bool] { return h.App.registerDarkMemo(c) }

func (h playerHost) ResolveTrackCredits(current func() listening.Track) func() listening.Track {
	return h.App.resolveTrackCredits(current)
}

func (h playerHost) RevAlbum() *ui.Signal[uint64] { return h.App.sig.revAlbum }

func (h playerHost) RevJobStatus() *ui.Signal[uint64] { return h.App.sig.revJobStatus }

func (h playerHost) RevRecords() *ui.Signal[uint64] { return h.App.sig.revRecords }

func (h playerHost) RevSettingsForm() *ui.Signal[uint64] { return h.App.sig.revSettingsForm }

func (h playerHost) RevThemeDraft() *ui.Signal[uint64] { return h.App.sig.revThemeDraft }

func (h playerHost) RevThemes() *ui.Signal[uint64] { return h.App.sig.revThemes }

func (h playerHost) RevealMotion() style.Attr { return h.App.revealMotion() }

func (h playerHost) RootEl() ui.Element { return h.App.rootEl }

func (h playerHost) RuntimeSettings() mode.Settings { return h.App.sig.appRuntime.Get().Settings }

func (h playerHost) ScaleDuration(d time.Duration) time.Duration { return h.App.tune.scaleDuration(d) }

func (h playerHost) Screen() *ui.Signal[Screen] { return h.App.sig.screen }

func (h playerHost) SetSettings(next mode.Settings) { h.App.Settings = next }

func (h playerHost) Settings() mode.Settings { return h.App.Settings }

func (h playerHost) SettingsChildren(visible func() bool, rows func()) {
	h.App.settingsChildren(visible, rows)
}

func (h playerHost) SettingsDraft() *mode.Settings { return &h.App.set.Draft }

func (h playerHost) SettingsPage() *ui.Signal[string] { return h.App.set.PageSig }

func (h playerHost) Slowed(a ui.Animation) ui.Animation { return h.App.tune.slowed(a) }

func (h playerHost) Store() *store.Store { return h.App.Store }

func (h playerHost) StyleLibraryPlayTile(el ui.Element) {
	markLook{glass: true, interactive: true}.style(el)
}

func (h playerHost) SyncTextsLocale() { h.App.syncTextsLocale() }

func (h playerHost) SyncTheme(c *ui.Context) { h.App.syncTheme(c) }

func (h playerHost) TabSeq() uint64 { return h.App.tabSeq }

func (h playerHost) Theme() *ui.Signal[string] { return h.App.sig.theme }

func (h playerHost) TitleAlbumChromeVisible() bool { return h.App.titleAlbumChromeVisible() }

func (h playerHost) UnappliedSafeArea() ui.Insets { return h.App.unappliedSafeArea() }

func (a *App) placeQualityCodec(on []string, off []string, item string, y float32) ([]string, []string) {
	return playerui.View{Host: playerHost{a}}.PlaceQualityCodec(on, off, item, y)
}

func (a *App) savedQualityMenuLists() (on []string, off []string) {
	return playerui.View{Host: playerHost{a}}.SavedQualityMenuLists()
}

func (a *App) saveQualityMenu(on []string) { playerui.View{Host: playerHost{a}}.SaveQualityMenu(on) }

func (a *App) qualityMoreEditor(goBack func()) {
	playerui.View{Host: playerHost{a}}.QualityMoreEditor(goBack)
}

func (a *App) playerBackdrop(layer ui.Element, travel *ui.Animated, split func() float32, coverShadow func() float32, artwork func() ui.Rect) {
	playerui.View{Host: playerHost{a}}.PlayerBackdrop(layer, travel, split, coverShadow, artwork)
}

func (a *App) firstPlayable() (index int, item string) {
	return playerui.View{Host: playerHost{a}}.FirstPlayable()
}

func (a *App) collectionPlayableLoading() bool {
	return playerui.View{Host: playerHost{a}}.CollectionPlayableLoading()
}

func (a *App) playerCollection(live bool) { playerui.View{Host: playerHost{a}}.PlayerCollection(live) }

func (a *App) playAlbum(index int) { playerui.View{Host: playerHost{a}}.PlayAlbum(index) }

func (a *App) playJob(item string) { playerui.View{Host: playerHost{a}}.PlayJob(item) }

func (a *App) albumQueue(index int) ([]listening.Track, int) {
	return playerui.View{Host: playerHost{a}}.AlbumQueue(index)
}

func (a *App) pageQueue(page *store.AlbumPage, index int, byAdam map[string]*domain.JobItem) ([]listening.Track, int) {
	return playerui.View{Host: playerHost{a}}.PageQueue(page, index, byAdam)
}

func (a *App) jobQueue(item string) ([]listening.Track, int) {
	return playerui.View{Host: playerHost{a}}.JobQueue(item)
}

func (a *App) canPlaySong(h client.SearchHit) bool {
	return playerui.View{Host: playerHost{a}}.CanPlaySong(h)
}

func (a *App) songStorefront(h client.SearchHit, account string, fallback string) string {
	return playerui.View{Host: playerHost{a}}.SongStorefront(h, account, fallback)
}

func (a *App) playSongSynced(h client.SearchHit, account string, fallback string, anchor player.SyncAnchor) {
	playerui.View{Host: playerHost{a}}.PlaySongSynced(h, account, fallback, anchor)
}

func (a *App) playerSearch(h client.SearchHit, sleeve func() style.Transform) {
	playerui.View{Host: playerHost{a}}.PlayerSearch(h, sleeve)
}

func (a *App) playerNumber(number ui.Element, id string, index int, item string, playable func() bool) {
	playerui.View{Host: playerHost{a}}.PlayerNumber(number, id, index, item, playable)
}

func (a *App) isFirstAlbumTrackOccurrence(trackIdx int, id string) bool {
	return playerui.View{Host: playerHost{a}}.IsFirstAlbumTrackOccurrence(trackIdx, id)
}

func (a *App) spatialControl() *playerstate.SpatialControl {
	return playerui.View{Host: playerHost{a}}.SpatialControl()
}

func (a *App) isSpatialEC3Active() bool {
	return playerui.View{Host: playerHost{a}}.IsSpatialEC3Active()
}

func (a *App) playerExpanded() bool { return playerui.View{Host: playerHost{a}}.PlayerExpanded() }

func (a *App) playerSlot(gap ui.Element) { playerui.View{Host: playerHost{a}}.PlayerSlot(gap) }

func (a *App) playerTitleSlot(sidebar func() bool, tc *titleClearance) {
	playerui.View{Host: playerHost{a}}.PlayerTitleSlot(sidebar, tc)
}

func (a *App) mobilePlayerBar() { playerui.View{Host: playerHost{a}}.MobilePlayerBar() }

func (a *App) playerSettings() { playerui.View{Host: playerHost{a}}.PlayerSettings() }

func (a *App) changePlayback(edit func(*mode.Settings)) {
	playerui.View{Host: playerHost{a}}.ChangePlayback(edit)
}

func (a *App) playerQueue() { playerui.View{Host: playerHost{a}}.PlayerQueue() }

func (a *App) syncedLyrics(travel *ui.Animated, detail func() string) {
	playerui.View{Host: playerHost{a}}.SyncedLyrics(travel, detail)
}

func (a *App) exitSpatialPane() { playerui.View{Host: playerHost{a}}.ExitSpatialPane() }

func (a *App) videoPreviewReason() string {
	return playerui.View{Host: playerHost{a}}.VideoPreviewReason()
}

func (a *App) videoPreviewNoticePill(reason string, stageW func() float32, passThrough func() bool, onHover func(bool), onSignIn func()) (pill ui.Element, signInBtn ui.Element) {
	return playerui.View{Host: playerHost{a}}.VideoPreviewNoticePill(reason, stageW, passThrough, onHover, onSignIn)
}

func (a *App) appleSongQueue(selected domain.AppleLibraryItem) ([]listening.Track, int) {
	return playerui.View{Host: playerHost{a}}.AppleSongQueue(selected)
}

func (a *App) playAppleLibrarySong(selected domain.AppleLibraryItem) {
	playerui.View{Host: playerHost{a}}.PlayAppleLibrarySong(selected)
}

func (a *App) appleSongCurrent(it domain.AppleLibraryItem) bool {
	return playerui.View{Host: playerHost{a}}.AppleSongCurrent(it)
}

func (a *App) appleSongPlay(item func() domain.AppleLibraryItem) {
	playerui.View{Host: playerHost{a}}.AppleSongPlay(item)
}

func (a *App) playAppleLibraryVideo(it domain.AppleLibraryItem) {
	playerui.View{Host: playerHost{a}}.PlayAppleLibraryVideo(it)
}

func (a *App) appleTilePlay(kind string, item func() domain.AppleLibraryItem) {
	playerui.View{Host: playerHost{a}}.AppleTilePlay(kind, item)
}

func (a *App) playApplePage(h client.SearchHit, from store.PageSource) {
	playerui.View{Host: playerHost{a}}.PlayApplePage(h, from)
}

func (a *App) playerOverlay(page ui.Element) { playerui.View{Host: playerHost{a}}.PlayerOverlay(page) }

func (a *App) deckReveal(visible func() bool, duration time.Duration, ease ui.Easing) func() float32 {
	return playerui.View{Host: playerHost{a}}.DeckReveal(visible, duration, ease)
}

func (a *App) deckPane(kind playerPane, split func() float32, content func()) {
	playerui.View{Host: playerHost{a}}.DeckPane(kind, split, content)
}

func (a *App) NotchView(n *NotchState) { playerui.View{Host: playerHost{a}}.NotchView(n) }
