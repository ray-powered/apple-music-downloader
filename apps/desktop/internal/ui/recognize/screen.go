package recognize

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/recognize"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/format"
)

// AudioCaptureSource selects the live audio input for song recognition.
type AudioCaptureSource int

const (
	// AudioCaptureMic captures from the system microphone.
	AudioCaptureMic AudioCaptureSource = iota
	// AudioCaptureSystem captures system loopback audio (or browser tab audio).
	AudioCaptureSystem
)

var recognizeFileDrop = transfer.DropOptions{Formats: []transfer.Format{transfer.FileList}}

const (
	RecognizeMaxMicSamples      = 31 * recognize.TargetSampleRate
	RecognizeMaxListenWall      = 31 * time.Second
	RecognizeSilenceThreshold   = 0.025
	recognizeSilenceNoticeAfter = 3 * time.Second
	recognizeCollapsedEditions  = 3
	RecognizeMicUIThrottleDelay = 60 * time.Millisecond
	RecognizeCaptureLead        = 15 * time.Millisecond
	recognizeHeaderHeight       = 56
)

func (a View) SystemAudioSupported() bool {
	return a.StartAudioCapture() != nil && a.CanCaptureSystemAudio() != nil && a.CanCaptureSystemAudio()()
}

func (a View) SystemAudioLabel() string {
	if a.SystemAudioIsTabOnly() {
		return locales.RecognizeSourceTab()
	}
	return locales.RecognizeSourceSystem()
}

func (a View) effectiveRecognizeSource(src AudioCaptureSource) AudioCaptureSource {
	if src == AudioCaptureSystem && a.SystemAudioSupported() {
		return AudioCaptureSystem
	}
	return AudioCaptureMic
}

func (a View) resolveRecognizeSource(source *ui.Signal[int]) AudioCaptureSource {
	cur := AudioCaptureSource(source.Peek())
	eff := a.effectiveRecognizeSource(cur)
	*a.RecognizeSource() = eff
	if int(eff) != int(cur) {
		source.Set(int(eff))
	}
	return eff
}

// Keep the listening surface mounted across meter updates. Only moving between
// the capture surface and a different match replaces the scroll contents.
func (a View) RecognizeScreen() {
	a.EnsureSignals()
	c := ui.Current()
	bar := c.TitleBar()
	s := a.Store()
	drag := ui.NewSignal(false)
	initSrc := *a.RecognizeSource()
	if !*a.RecognizeSourceSet() && s != nil && s.Recognize.ListenSource == "system" {
		initSrc = AudioCaptureSystem
	}
	initSrc = a.effectiveRecognizeSource(initSrc)
	*a.RecognizeSource() = initSrc
	source := ui.NewSignal(int(initSrc))
	firstSource := true
	ui.Watch(source.Get, func(next, _ int) {
		if firstSource {
			firstSource = false
			return
		}
		eff := a.effectiveRecognizeSource(AudioCaptureSource(next))
		*a.RecognizeSource(), *a.RecognizeSourceSet() = eff, true
		if int(eff) != next {
			source.Set(int(eff))
		}
		if s != nil {
			s.ClearRecognizeError()
		}
	})
	ui.OnCleanup(func() {
		if s != nil {
			s.ClearRecognizeError()
		}
	})
	autoPlay := ui.NewSignal(a.Settings().RecognizeAutoPlay)
	ui.Watch(autoPlay.Get, func(next, _ bool) {
		if next != a.Settings().RecognizeAutoPlay {
			a.SetRecognizeAutoPlay(next)
		}
	})
	offline := ui.NewMemo(func() bool {
		_ = a.RevConn().Get()
		return s.Conn.Phase == client.Offline
	})
	match := ui.NewMemo(func() *client.RecognizeResult {
		_ = a.RevRecognize().Get()
		r := &s.Recognize
		if r.Result != nil && r.Result.Matched && r.Err == "" {
			return r.Result
		}
		return nil
	})
	// Warm M3U8 + FairPlay keys for the matched song so clicking Play starts
	// immediately instead of waiting on Apple Music manifest/license setup.
	ui.Watch(func() string {
		_ = a.RevRecognize().Get()
		res := s.Recognize.Result
		if res == nil || !res.Matched || res.Song == nil || !a.HasPlayer() || !a.CanPlaySong(*res.Song) {
			return ""
		}
		if r := s.HitRecord(*res.Song); r != nil && r.SongState == domain.AudioDone {
			return ""
		}
		sf := a.SongStorefront(*res.Song, "", res.Storefront)
		return res.Song.ID + "|" + sf
	}, func(key, _ string) {
		if key == "" {
			return
		}
		songID, sf, _ := strings.Cut(key, "|")
		s.PrefetchRecognizedPlayback(songID, sf, a.Settings().AudioPreferences.Stream)
	})

	ui.Show(offline.Get, a.OfflineBanner)
	ui.Row().Style(style.Height(recognizeHeaderHeight), style.Align(style.Center), style.Gap(8), style.Dynamic(func() style.Attr {
		return style.Padding(0, uikit.Pick[float32](a.IsPhone(), 16, uikit.HeroPad))
	})).Children(func() {
		ui.Show(func() bool { return match.Get() != nil }, func() {
			recognizeTool(locales.NavRecognize(), uitheme.IcBack, false).OnClick(func() {
				s.ResetRecognize()
				a.SyncStore()
			})
		}, func() {
			uikit.Display(locales.NavRecognize(), 22).Style(style.SingleLine(true))
		})
		ui.Spacer()
		ui.Show(func() bool { return match.Get() != nil }, func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(8), a.FadePresence()).Children(func() {
				a.recognizeAgain(source, offline.Get)
			})
		})
		ui.Show(func() bool {
			_ = a.RevRecognize().Get()
			return !s.Recognize.Busy && !s.Recognize.Listening && len(s.Recognize.History) != 0
		}, func() { ui.Row().Style(a.FadePresence()).Children(a.recognizeHistory) })
	})

	scroll := a.ScrollPane("recognize", 0, func(sc uikit.ScrollViewport) {
		ui.Watch(match.Get, func(_, _ *client.RecognizeResult) { sc.ScrollTo(0, 0) })
		size := sc.Size()
		viewportHeight := func() float32 {
			if h := size.Get().Height; h > 0 {
				return h
			}
			// Element.Size reports 0 until afterFrame following the first
			// paint. Compute the scroll viewport height synchronously on mount
			// so the capture medallion and controls start at their settled
			// size and vertical centre on frame 1.
			mainH := a.MainSize().Get().Height
			if mainH <= 0 {
				mainH = a.WinHeight()
				ua := a.UnappliedSafeArea()
				mainH -= ua.Top
				if !a.MobileTabBarShown() {
					mainH -= ua.Bottom
				}
			}
			top := float32(0)
			if !a.IsPhone() {
				top = max(52, bar.Get().Height)
			}
			return max(0, mainH-top-recognizeHeaderHeight)
		}
		ui.DynamicOn(match.Get, func(res *client.RecognizeResult) {
			body := ui.Column().Key(res).Style(style.Width(style.Fill))
			if a.PageMotion() {
				body.Style(a.StageSwitchMotion(uikit.StageEnterFade, false))
			}
			body.Children(func() {
				if res != nil {
					a.recognizeMatchView(res)
					return
				}
				a.recognizeCapture(source, autoPlay, offline.Get, viewportHeight)
			})
		})
	})
	scroll.Style(style.Grow(1), style.Shrink(1), style.Width(style.Fill))
	scroll.OnDataDragOver(func(offer transfer.Offer, over bool) {
		drag.Set(over && a.ReadRecognizePath() != nil && !offline.Peek())
	})
	scroll.OnDataDrop(recognizeFileDrop, func(d transfer.Drop) {
		drag.Set(false)
		if a.ReadRecognizePath() == nil || offline.Peek() {
			return
		}
		files, err := d.Data.Files()
		if err != nil || len(files) == 0 {
			return
		}
		a.ReadRecognizePath()(files[0], a.BeginRecognizeFileRead())
	})
	ui.Show(drag.Get, func() {
		ui.Box().Key("recognize-dropzone").PassThrough(true).Style(
			style.Position(style.Absolute), style.Top(60), style.Left(16), style.Right(16), style.Bottom(16),
			style.Align(style.Center), style.Justify(style.Center), style.Radius(uitheme.RadiusCard), style.Background(uitheme.AdaptiveInk.AccentSoft),
			style.BorderWidth(2), style.BorderColor(uitheme.AdaptiveInk.Accent), a.FadePresence(),
		).Children(func() {
			uikit.Card().Style(style.Padding(14, 24), style.Radius(uitheme.RadiusFull)).Children(func() { uikit.Display(locales.RecognizeEmptyHint(), 16) })
		})
	})
}

// The secondary controls use the same height and surface as the source
// selector. At narrow widths retain the accessible name on the icon alone.
func recognizeTool(label string, icon *ui.SVG, compact bool, rooms ...string) ui.Element {
	height := func() style.Length { return style.Px(uikit.Pick[float32](uikit.PhoneLayout(), 38, uikit.GroupRow)) }
	b := uikit.ButtonRooms(uikit.ButtonPlain, uikit.Pick(compact, "", label), icon, false, rooms...).Style(
		style.Radius(uitheme.RadiusFull), style.BorderWidth(0), style.Background(uitheme.AdaptiveInk.Wash),
		style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
		style.Height(height),
	)
	if compact {
		b.Style(style.Padding(0), style.Width(height)).Label(label).Tooltip(label)
	}
	return b
}

func (a View) recognizeAgain(source *ui.Signal[int], offline func() bool) {
	ui.DynamicOn(func() bool { return a.PageWidth() < 800 }, func(compact bool) {
		if a.StartAudioCapture() != nil {
			if a.SystemAudioSupported() && !compact {
				uikit.Segmented("recognize-source-top", source, []string{locales.RecognizeSourceMic(), a.SystemAudioLabel()}, nil)
			}
			ui.DynamicOn(source.Get, func(i int) {
				src := a.effectiveRecognizeSource(AudioCaptureSource(i))
				ic := uikit.Pick(src == AudioCaptureSystem, uitheme.IcHeadset, uitheme.IcMic)
				recognizeTool(locales.RecognizeListenAgain(), ic, compact).
					Disabled(offline).OnClick(func() { a.StartLiveRecognition(a.resolveRecognizeSource(source)) })
			})
		}
		if a.PickRecognizeFile() != nil {
			recognizeTool(locales.RecognizeChooseAnother(), uitheme.IcFolder, compact).
				Disabled(offline).OnClick(a.TriggerRecognizePick)
		}
	})
}

func (a View) recognizeCapture(source *ui.Signal[int], autoPlay *ui.Signal[bool], offline func() bool, height func() float32) {
	r := &a.Store().Recognize
	live := a.StartAudioCapture() != nil
	control := func() string {
		_ = a.RevRecognize().Get()
		switch {
		case r.Listening || r.Busy:
			return locales.RecognizeStop()
		case !live:
			return locales.RecognizePickFile()
		default:
			return locales.RecognizeListen()
		}
	}
	diameter := func() float32 {
		if a.IsPhone() || height() < 460 {
			return 136
		}
		return 176
	}
	ui.Column().Key("recognize-capture").Style(
		style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center),
		style.MinHeight(func() style.Length { return style.Px(height()) }),
		style.Dynamic(func() style.Attr {
			return style.Padding(0, 0, max(a.PageBottomInset(), min(64, max(0, (height()-430)/3))), 0)
		}),
	).Children(func() {
		a.recognizeWaveButton(diameter, control, func() bool {
			_ = a.RevRecognize().Get()
			return !r.Listening && !r.Busy && (offline() || (!live && a.PickRecognizeFile() == nil))
		}, func() {
			switch {
			case r.Listening:
				a.StopMicRecognition()
			case r.Busy:
				a.Store().CancelRecognizePending()
				a.SyncStore()
			case !live:
				a.TriggerRecognizePick()
			default:
				a.StartLiveRecognition(a.resolveRecognizeSource(source))
			}
		})
		// The caption and controls leave as a single layer. A meter tick may
		// change the timer, but must never remount this layer or move the key.
		stage := ui.Box().Style(style.Width(style.Fill), style.Height(156))
		a.BindSwitchStage(stage, nil, true)
		stage.Children(func() {
			ui.DynamicOn(a.recognizeTitle, func(title string) {
				group := ui.Column().Key(title).Style(style.Width(style.Fill), style.Align(style.Center))
				if a.PageMotion() {
					group.Style(a.StageSwitchMotion(uikit.StageEnterFade, true))
				}
				group.Children(func() {
					a.recognizeCaption(title)
					if !r.Busy && !r.Listening && live {
						a.recognizeSources(source, offline)
						a.recognizeAutoPlayToggle(autoPlay)
					}
				})
			})
		})
	})
}

func (a View) recognizeTitle() string {
	r := &a.Store().Recognize
	_ = a.RevRecognize().Get()
	switch {
	case r.Listening:
		if r.ListenSource == "system" {
			return uikit.Pick(a.SystemAudioIsTabOnly(), locales.RecognizeListeningTabTitle(), locales.RecognizeListeningSystemTitle())
		}
		return locales.RecognizeListeningTitle()
	case r.Busy:
		return uikit.Pick(r.Stage == "decoding", locales.RecognizeDecoding(), locales.RecognizeMatching())
	case r.Result != nil && !r.Result.Matched:
		return locales.RecognizeNoMatchTitle()
	case a.StartAudioCapture() == nil:
		return locales.RecognizeDropTitle()
	default:
		return locales.RecognizeEmptyTitle()
	}
}

func (a View) recognizeCaption(title string) {
	r := &a.Store().Recognize
	ui.Column().Style(style.Width(style.Fill), style.Padding(0, 16, 12, 16), style.Align(style.Center), style.Gap(8), style.MinHeight(70)).Children(func() {
		ui.Text(title).Style(style.FontSize(22), style.FontWeight(700), style.FixedLineHeight(30), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(style.Percent(100)))
		hint := func() string {
			_ = a.RevRecognize().Get()
			_ = ui.Current().Locale()
			switch {
			case r.Listening:
				elapsed := formatOffsetSeconds(math.Floor(r.ListenElapsed.Seconds()))
				if r.ListenElapsed >= recognizeSilenceNoticeAfter && !r.ListenHasAudio {
					return uikit.JoinParts([]string{elapsed, locales.RecognizeSilenceHint()})
				}
				return elapsed
			case r.Busy:
				if r.FileSize > 0 {
					return uikit.JoinParts([]string{r.FileName, format.Bytes(r.FileSize)})
				}
				return r.FileName
			case r.Err != "" || r.ErrKind != "":
				return r.RecognizeErrorText()
			case r.Result != nil && !r.Result.Matched:
				return RecognizeFacts(locales.RecognizeNoMatchHint(), r.FileName)
			case a.StartAudioCapture() == nil:
				return locales.RecognizeDropHint()
			default:
				return ""
			}
		}
		ui.Text(hint).TooltipTruncated().Style(style.FontSize(13), style.FontFeatures("tnum"), style.FixedLineHeight(20),
			style.TextColor(func() style.Color {
				_ = a.RevRecognize().Get()
				switch {
				case r.Err != "" || r.ErrKind != "":
					return uitheme.AdaptiveInk.Bad
				case r.Listening && r.ListenElapsed >= recognizeSilenceNoticeAfter && !r.ListenHasAudio:
					return uitheme.AdaptiveInk.Warn
				}
				return uitheme.AdaptiveInk.Muted
			}), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(style.Percent(100)))
	})
}

func (a View) recognizeSources(source *ui.Signal[int], offline func() bool) {
	ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
		system := a.SystemAudioSupported()
		if system {
			uikit.Segmented("recognize-source", source, []string{locales.RecognizeSourceMic(), a.SystemAudioLabel()}, nil)
		}
		if a.PickRecognizeFile() != nil {
			ui.DynamicOn(func() bool { return a.PageWidth() < 410 && system }, func(compact bool) {
				tip := uikit.Pick(a.ReadRecognizePath() != nil, locales.RecognizeEmptyHint(), locales.RecognizeDropHint())
				recognizeTool(locales.RecognizeChooseAnother(), uitheme.IcFolder, compact).Label(locales.RecognizePickFile()).Tooltip(tip).Disabled(offline).OnClick(a.TriggerRecognizePick)
			})
		}
	})
}

func (a View) recognizeAutoPlayToggle(on *ui.Signal[bool]) {
	if !a.HasPlayer() {
		return
	}
	ui.Show(func() bool { return a.PlayerEnabled() }, func() {
		ui.Row().Key("recognize-autoplay").Tooltip(locales.RecognizeAutoPlayHint()).Style(
			style.Align(style.Center), style.Justify(style.Center),
			style.Padding(12, 0, 0, 0), style.Gap(8),
		).Children(func() {
			uikit.Toggle("recognize-autoplay-switch", on, locales.RecognizeAutoPlay())
			ui.Text(locales.RecognizeAutoPlay()).Style(
				style.FontSize(12.5), style.FontWeight(500),
				style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true),
				style.Cursor(style.CursorPointer),
			).OnClick(func() {
				on.Set(!on.Peek())
			})
		})
	})
}

// Empty fields (no storefront, no duration, or no library mark) leave no separator.
func RecognizeFacts(parts ...string) string {
	visible := parts[:0]
	for _, part := range parts {
		if part != "" {
			visible = append(visible, part)
		}
	}
	return uikit.JoinParts(visible)
}

func formatOffsetSeconds(sec float64) string {
	total := int(sec + 0.5)
	if total < 0 {
		total = 0
	}
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}
