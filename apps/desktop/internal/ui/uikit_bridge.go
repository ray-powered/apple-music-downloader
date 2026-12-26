package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
)

func (a *App) ControlMotion(label string, anim ui.Animation) ui.Animation {
	if label != "" && a.tune.open && !a.tune.rec.isRecording() {
		a.beginMotionCapture(label, anim.Duration)
	}
	return a.tune.slowed(anim)
}
func windowApp(c *ui.Context) *App {
	a, _ := uikit.WindowApp(c).(*App)
	return a
}

type artistByline = uikit.ArtistByline

const heroPad = uikit.HeroPad
const heroBottom = uikit.HeroBottom
const pageCover = uikit.PageCover
const heroArtist = uikit.HeroArtist
const heroColGap = uikit.HeroColGap
const heroTopGap = uikit.HeroTopGap
const mobileHeroCover = uikit.MobileHeroCover
const trackRowHeight = uikit.TrackRowHeight
const trackControl = uikit.TrackControl
const trackPadX = uikit.TrackPadX
const trackNumber = uikit.TrackNumber
const trackNumberMobile = uikit.TrackNumberMobile
const trackLead = uikit.TrackLead
const trackLength = uikit.TrackLength
const trackNamesHeight = uikit.TrackNamesHeight
const discRevealDuration = uikit.DiscRevealDuration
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
const bannerAccent = uikit.BannerAccent
const bannerWarn = uikit.BannerWarn
const bannerOK = uikit.BannerOK
const bannerBad = uikit.BannerBad
const bannerSurface = uikit.BannerSurface

func inputRowBox(key any, extra ...style.Attr) ui.Element { return uikit.InputRowBox(key, extra...) }

const inputFrameBorderHitSlop = uikit.InputFrameBorderHitSlop
const editorFrameHitSlop = uikit.EditorFrameHitSlop
const revealInDuration = uikit.RevealInDuration
const revealOutDuration = uikit.RevealOutDuration

type pillKind = uikit.PillKind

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

const switchWidth = uikit.SwitchWidth
const settingsRowHeight = uikit.SettingsRowHeight
const settingsHelpHeight = uikit.SettingsHelpHeight
const settingsChoiceWidth = uikit.SettingsChoiceWidth
const settingsStackWidth = uikit.SettingsStackWidth
const settingsWrapHelpWidth = uikit.SettingsWrapHelpWidth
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

const dialogFocusRingBleed = uikit.DialogFocusRingBleed

func dialogScroll(key any, extra ...style.Attr) ui.Element { return uikit.DialogScroll(key, extra...) }

type scrollViewport = uikit.ScrollViewport
