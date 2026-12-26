package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/internal/client"
)

func (a *App) ControlMotion(label string, anim ui.Animation) ui.Animation {
	if label != "" && a.tune.open && !a.tune.rec.isRecording() {
		a.beginMotionCapture(label, anim.Duration)
	}
	return a.tune.slowed(anim)
}

func (a *App) SettingsContentWidth() float32 {
	if a.sig.screen.Get() != ScreenSettings {
		return 0
	}
	return a.settingsWidth()
}

func (a *App) ObserveUserInput(ev ui.InputEvent) { a.observeUserInput(ev) }

func (a *App) InputSeq() uint64 { return a.inputSeq }

func (a *App) TabSeq() uint64 { return a.tabSeq }

func (a *App) LastInputKey() ui.Key { return a.lastInputKey }

func (a *App) LastInputMods() ui.Modifiers { return a.lastInputMods }

type artistByline = uikit.ArtistByline

const heroPad = uikit.HeroPad
const heroBottom = uikit.HeroBottom
const pageCover = uikit.PageCover
const heroArtist = uikit.HeroArtist
const heroColGap = uikit.HeroColGap
const heroTopGap = uikit.HeroTopGap
const mobileHeroCover = uikit.MobileHeroCover

type Screen = uikit.Screen

const ScreenHome = uikit.ScreenHome
const ScreenQueue = uikit.ScreenQueue
const ScreenSettings = uikit.ScreenSettings
const ScreenAlbum = uikit.ScreenAlbum
const ScreenSetup = uikit.ScreenSetup
const ScreenLibrary = uikit.ScreenLibrary
const ScreenRecognize = uikit.ScreenRecognize
const trackRowHeight = uikit.TrackRowHeight
const trackControl = uikit.TrackControl
const trackPadX = uikit.TrackPadX
const trackNumber = uikit.TrackNumber
const trackNumberMobile = uikit.TrackNumberMobile
const trackLead = uikit.TrackLead
const trackLength = uikit.TrackLength
const trackNamesHeight = uikit.TrackNamesHeight
const discRevealDuration = uikit.DiscRevealDuration

type albumFacts = uikit.AlbumFacts

const tabletOverlayBreakpoint = uikit.TabletOverlayBreakpoint
const mobileTabBarHeight = uikit.MobileTabBarHeight
const mobileTabBarBottom = uikit.MobileTabBarBottom
const mobileTabBarMaxWidth = uikit.MobileTabBarMaxWidth
const mobilePlayerBarHeight = uikit.MobilePlayerBarHeight
const mobilePlayerBarGap = uikit.MobilePlayerBarGap
const mobileTopBarHeight = uikit.MobileTopBarHeight

type LayoutMode = uikit.LayoutMode

const LayoutDesktop = uikit.LayoutDesktop
const LayoutTablet = uikit.LayoutTablet
const LayoutPhone = uikit.LayoutPhone
const groupRow = uikit.GroupRow
const loadAhead = uikit.LoadAhead

func accountLabel(a client.Account) string { return uikit.AccountLabel(a) }

const tileGap = uikit.TileGap
const tileMin = uikit.TileMin
const songMin = uikit.SongMin
const songHeight = uikit.SongHeight
const videoTileMin = uikit.VideoTileMin
const videoRadius = uikit.VideoRadius
const videoCaptionGap = uikit.VideoCaptionGap
const videoCaptionHeight = uikit.VideoCaptionHeight
const tileTitleLineH = uikit.TileTitleLineH
const tileSubLineH = uikit.TileSubLineH
const tileTextGap = uikit.TileTextGap
const tileTextBlockH = uikit.TileTextBlockH
const tileControlSize = uikit.TileControlSize

type tileControlKey = uikit.TileControlKey

const trackStateWidth = uikit.TrackStateWidth
const trackInset = uikit.TrackInset
const trackPadY = uikit.TrackPadY
const bannerNeutral = uikit.BannerNeutral
const bannerWarn = uikit.BannerWarn
const bannerBad = uikit.BannerBad
const bannerSurface = uikit.BannerSurface

func inputRowBox(key any, extra ...style.Attr) ui.Element { return uikit.InputRowBox(key, extra...) }

const inputFrameBorderHitSlop = uikit.InputFrameBorderHitSlop

type pendingChange = uikit.PendingChange

const revealInDuration = uikit.RevealInDuration
const revealOutDuration = uikit.RevealOutDuration

type titleClearance = uikit.TitleClearance

const pillRun = uikit.PillRun
const pillOK = uikit.PillOK
const pillBad = uikit.PillBad
const pillWait = uikit.PillWait
const pillWarn = uikit.PillWarn

type buttonKind = uikit.ButtonKind

const buttonPlain = uikit.ButtonPlain
const buttonPrimary = uikit.ButtonPrimary
const buttonGhost = uikit.ButtonGhost
const buttonOnArt = uikit.ButtonOnArt

func button(kind buttonKind, text string, ic *ui.SVG) ui.Element { return uikit.Button(kind, text, ic) }
func bumpSignal(sig *ui.Signal[uint64])                          { uikit.BumpSignal(sig) }

const toggleSize = uikit.ToggleSize

type connTone = uikit.ConnTone
type serverStatus = uikit.ServerStatus

const nowHeight = uikit.NowHeight
const nowGap = uikit.NowGap
const settingsChildInset = uikit.SettingsChildInset
const settingsRowHeight = uikit.SettingsRowHeight
const settingsHelpHeight = uikit.SettingsHelpHeight
const settingsChoiceWidth = uikit.SettingsChoiceWidth

type settingsChoice = uikit.SettingsChoice
type settingsRichChoice = uikit.SettingsRichChoice
type editableComboSpec = uikit.EditableComboSpec
type account = uikit.Account
type accountSnap = uikit.AccountSnap

const accountSubActive = uikit.AccountSubActive
const accountSubExpired = uikit.AccountSubExpired
const accountSubInactive = uikit.AccountSubInactive
const switchSlideDuration = uikit.SwitchSlideDuration
const switchSlideCaptureWindow = uikit.SwitchSlideCaptureWindow
const stageSwitchCaptureWindow = uikit.StageSwitchCaptureWindow
const switchSlideOffset = uikit.SwitchSlideOffset

type stageEnterMode = uikit.StageEnterMode

const stageEnterNone = uikit.StageEnterNone
const stageEnterFade = uikit.StageEnterFade
const stageEnterRight = uikit.StageEnterRight
const stageEnterLeft = uikit.StageEnterLeft

type switchSlide = uikit.SwitchSlide

const statusDelay = uikit.StatusDelay

func fieldBox(key string, value *ui.Signal[string], placeholder string, monoFace bool) (box ui.Element, in *ui.TextInputElement) {
	return uikit.FieldBox(key, value, placeholder, monoFace)
}

const fieldPadX = uikit.FieldPadX
const dialogFocusRingBleed = uikit.DialogFocusRingBleed

func dialogScroll(key any, extra ...style.Attr) ui.Element { return uikit.DialogScroll(key, extra...) }

type scrollViewport = uikit.ScrollViewport
