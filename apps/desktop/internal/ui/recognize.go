package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/player"
	"github.com/SyngUp/amcore-hiro-go/recognize"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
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

// Progressive probe thresholds (in 16 kHz mono samples): 3.5s through 30s.
var recognizeMicProbeSamples = []int{
	int(3.5 * recognize.TargetSampleRate),
	7 * recognize.TargetSampleRate,
	11 * recognize.TargetSampleRate,
	15 * recognize.TargetSampleRate,
	19 * recognize.TargetSampleRate,
	23 * recognize.TargetSampleRate,
	27 * recognize.TargetSampleRate,
	30 * recognize.TargetSampleRate,
}

const (
	recognizeMaxMicSamples      = 31 * recognize.TargetSampleRate
	recognizeMaxListenWall      = 31 * time.Second
	recognizeSilenceThreshold   = 0.025
	recognizeSilenceNoticeAfter = 3 * time.Second
	recognizeCollapsedEditions  = 3
	recognizeMicUIThrottleDelay = 60 * time.Millisecond
	recognizeCaptureLead        = 15 * time.Millisecond
	recognizeHeaderHeight       = 56
)

func (a *App) systemAudioSupported() bool {
	return a.StartAudioCapture != nil && a.CanCaptureSystemAudio != nil && a.CanCaptureSystemAudio()
}

func (a *App) systemAudioLabel() string {
	if a.SystemAudioIsTabOnly {
		return locales.RecognizeSourceTab()
	}
	return locales.RecognizeSourceSystem()
}

func (a *App) effectiveRecognizeSource(src AudioCaptureSource) AudioCaptureSource {
	if src == AudioCaptureSystem && a.systemAudioSupported() {
		return AudioCaptureSystem
	}
	return AudioCaptureMic
}

func (a *App) resolveRecognizeSource(source *ui.Signal[int]) AudioCaptureSource {
	cur := AudioCaptureSource(source.Peek())
	eff := a.effectiveRecognizeSource(cur)
	a.recognizeSource = eff
	if int(eff) != int(cur) {
		source.Set(int(eff))
	}
	return eff
}

// Keep the listening surface mounted across meter updates. Only moving between
// the capture surface and a different match replaces the scroll contents.
func (a *App) recognizeScreen() {
	a.ensureSignals()
	c := ui.Current()
	bar := c.TitleBar()
	s := a.Store
	drag := ui.NewSignal(false)
	initSrc := a.recognizeSource
	if !a.recognizeSourceSet && s != nil && s.Recognize.ListenSource == "system" {
		initSrc = AudioCaptureSystem
	}
	initSrc = a.effectiveRecognizeSource(initSrc)
	a.recognizeSource = initSrc
	source := ui.NewSignal(int(initSrc))
	firstSource := true
	ui.Watch(source.Get, func(next, _ int) {
		if firstSource {
			firstSource = false
			return
		}
		eff := a.effectiveRecognizeSource(AudioCaptureSource(next))
		a.recognizeSource, a.recognizeSourceSet = eff, true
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
	autoPlay := ui.NewSignal(a.Settings.RecognizeAutoPlay)
	ui.Watch(autoPlay.Get, func(next, _ bool) {
		if next != a.Settings.RecognizeAutoPlay {
			a.SetRecognizeAutoPlay(next)
		}
	})
	offline := ui.NewMemo(func() bool {
		_ = a.sig.revConn.Get()
		return s.Conn.Phase == client.Offline
	})
	match := ui.NewMemo(func() *client.RecognizeResult {
		_ = a.sig.revRecognize.Get()
		r := &s.Recognize
		if r.Result != nil && r.Result.Matched && r.Err == "" {
			return r.Result
		}
		return nil
	})
	// Warm M3U8 + FairPlay keys for the matched song so clicking Play starts
	// immediately instead of waiting on Apple Music manifest/license setup.
	ui.Watch(func() string {
		_ = a.sig.revRecognize.Get()
		res := s.Recognize.Result
		if res == nil || !res.Matched || res.Song == nil || a.Player == nil || !a.canPlaySong(*res.Song) {
			return ""
		}
		if r := s.HitRecord(*res.Song); r != nil && r.SongState == domain.AudioDone {
			return ""
		}
		sf := a.songStorefront(*res.Song, "", res.Storefront)
		return res.Song.ID + "|" + sf
	}, func(key, _ string) {
		if key == "" {
			return
		}
		songID, sf, _ := strings.Cut(key, "|")
		s.PrefetchRecognizedPlayback(songID, sf, a.Settings.AudioPreferences.Stream)
	})

	ui.Show(offline.Get, a.offlineBanner)
	ui.Row().Style(style.Height(recognizeHeaderHeight), style.Align(style.Center), style.Gap(8), style.Dynamic(func() style.Attr {
		return style.Padding(0, uikit.Pick[float32](a.isPhone(), 16, heroPad))
	})).Children(func() {
		ui.Show(func() bool { return match.Get() != nil }, func() {
			recognizeTool(locales.NavRecognize(), icBack, false).OnClick(func() {
				s.ResetRecognize()
				a.SyncStore()
			})
		}, func() {
			uikit.Display(locales.NavRecognize(), 22).Style(style.SingleLine(true))
		})
		ui.Spacer()
		ui.Show(func() bool { return match.Get() != nil }, func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(8), a.fadePresence()).Children(func() {
				a.recognizeAgain(source, offline.Get)
			})
		})
		ui.Show(func() bool {
			_ = a.sig.revRecognize.Get()
			return !s.Recognize.Busy && !s.Recognize.Listening && len(s.Recognize.History) != 0
		}, func() { ui.Row().Style(a.fadePresence()).Children(a.recognizeHistory) })
	})

	scroll := a.scrollPane("recognize", 0, func(sc scrollViewport) {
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
			mainH := a.sig.mainSize.Get().Height
			if mainH <= 0 {
				mainH = a.winHeight()
				ua := a.unappliedSafeArea()
				mainH -= ua.Top
				if !a.mobileTabBarShown() {
					mainH -= ua.Bottom
				}
			}
			top := float32(0)
			if !a.isPhone() {
				top = max(52, bar.Get().Height)
			}
			return max(0, mainH-top-recognizeHeaderHeight)
		}
		ui.DynamicOn(match.Get, func(res *client.RecognizeResult) {
			body := ui.Column().Key(res).Style(style.Width(style.Fill))
			if a.PageMotion {
				body.Style(a.stageSwitchMotion(stageEnterFade, false))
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
		drag.Set(over && a.ReadRecognizePath != nil && !offline.Peek())
	})
	scroll.OnDataDrop(recognizeFileDrop, func(d transfer.Drop) {
		drag.Set(false)
		if a.ReadRecognizePath == nil || offline.Peek() {
			return
		}
		files, err := d.Data.Files()
		if err != nil || len(files) == 0 {
			return
		}
		a.ReadRecognizePath(files[0], a.beginRecognizeFileRead())
	})
	ui.Show(drag.Get, func() {
		ui.Box().Key("recognize-dropzone").PassThrough(true).Style(
			style.Position(style.Absolute), style.Top(60), style.Left(16), style.Right(16), style.Bottom(16),
			style.Align(style.Center), style.Justify(style.Center), style.Radius(radiusCard), style.Background(adaptiveInk.AccentSoft),
			style.BorderWidth(2), style.BorderColor(adaptiveInk.Accent), a.fadePresence(),
		).Children(func() {
			uikit.Card().Style(style.Padding(14, 24), style.Radius(radiusFull)).Children(func() { uikit.Display(locales.RecognizeEmptyHint(), 16) })
		})
	})
}

// The secondary controls use the same height and surface as the source
// selector. At narrow widths retain the accessible name on the icon alone.
func recognizeTool(label string, icon *ui.SVG, compact bool, rooms ...string) ui.Element {
	height := func() style.Length { return style.Px(uikit.Pick[float32](uikit.PhoneLayout(), 38, groupRow)) }
	b := uikit.ButtonRooms(buttonPlain, uikit.Pick(compact, "", label), icon, false, rooms...).Style(
		style.Radius(radiusFull), style.BorderWidth(0), style.Background(adaptiveInk.Wash),
		style.Hover(style.Background(adaptiveInk.Track)),
		style.Height(height),
	)
	if compact {
		b.Style(style.Padding(0), style.Width(height)).Label(label).Tooltip(label)
	}
	return b
}

func (a *App) recognizeAgain(source *ui.Signal[int], offline func() bool) {
	ui.DynamicOn(func() bool { return a.pageWidth() < 800 }, func(compact bool) {
		if a.StartAudioCapture != nil {
			if a.systemAudioSupported() && !compact {
				uikit.Segmented("recognize-source-top", source, []string{locales.RecognizeSourceMic(), a.systemAudioLabel()}, nil)
			}
			ui.DynamicOn(source.Get, func(i int) {
				src := a.effectiveRecognizeSource(AudioCaptureSource(i))
				ic := uikit.Pick(src == AudioCaptureSystem, icHeadset, icMic)
				recognizeTool(locales.RecognizeListenAgain(), ic, compact).
					Disabled(offline).OnClick(func() { a.startLiveRecognition(a.resolveRecognizeSource(source)) })
			})
		}
		if a.PickRecognizeFile != nil {
			recognizeTool(locales.RecognizeChooseAnother(), icFolder, compact).
				Disabled(offline).OnClick(a.triggerRecognizePick)
		}
	})
}

func (a *App) recognizeCapture(source *ui.Signal[int], autoPlay *ui.Signal[bool], offline func() bool, height func() float32) {
	r := &a.Store.Recognize
	live := a.StartAudioCapture != nil
	control := func() string {
		_ = a.sig.revRecognize.Get()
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
		if a.isPhone() || height() < 460 {
			return 136
		}
		return 176
	}
	ui.Column().Key("recognize-capture").Style(
		style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center),
		style.MinHeight(func() style.Length { return style.Px(height()) }),
		style.Dynamic(func() style.Attr {
			return style.Padding(0, 0, max(a.pageBottomInset(), min(64, max(0, (height()-430)/3))), 0)
		}),
	).Children(func() {
		a.recognizeWaveButton(diameter, control, func() bool {
			_ = a.sig.revRecognize.Get()
			return !r.Listening && !r.Busy && (offline() || (!live && a.PickRecognizeFile == nil))
		}, func() {
			switch {
			case r.Listening:
				a.stopMicRecognition()
			case r.Busy:
				a.Store.CancelRecognizePending()
				a.SyncStore()
			case !live:
				a.triggerRecognizePick()
			default:
				a.startLiveRecognition(a.resolveRecognizeSource(source))
			}
		})
		// The caption and controls leave as a single layer. A meter tick may
		// change the timer, but must never remount this layer or move the key.
		stage := ui.Box().Style(style.Width(style.Fill), style.Height(156))
		a.bindSwitchStage(stage, nil, true)
		stage.Children(func() {
			ui.DynamicOn(a.recognizeTitle, func(title string) {
				group := ui.Column().Key(title).Style(style.Width(style.Fill), style.Align(style.Center))
				if a.PageMotion {
					group.Style(a.stageSwitchMotion(stageEnterFade, true))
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

func (a *App) recognizeTitle() string {
	r := &a.Store.Recognize
	_ = a.sig.revRecognize.Get()
	switch {
	case r.Listening:
		if r.ListenSource == "system" {
			return uikit.Pick(a.SystemAudioIsTabOnly, locales.RecognizeListeningTabTitle(), locales.RecognizeListeningSystemTitle())
		}
		return locales.RecognizeListeningTitle()
	case r.Busy:
		return uikit.Pick(r.Stage == "decoding", locales.RecognizeDecoding(), locales.RecognizeMatching())
	case r.Result != nil && !r.Result.Matched:
		return locales.RecognizeNoMatchTitle()
	case a.StartAudioCapture == nil:
		return locales.RecognizeDropTitle()
	default:
		return locales.RecognizeEmptyTitle()
	}
}

func (a *App) recognizeCaption(title string) {
	r := &a.Store.Recognize
	ui.Column().Style(style.Width(style.Fill), style.Padding(0, 16, 12, 16), style.Align(style.Center), style.Gap(8), style.MinHeight(70)).Children(func() {
		ui.Text(title).Style(style.FontSize(22), style.FontWeight(700), style.FixedLineHeight(30), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(style.Percent(100)))
		hint := func() string {
			_ = a.sig.revRecognize.Get()
			_ = ui.Current().Locale()
			switch {
			case r.Listening:
				elapsed := formatOffsetSeconds(math.Floor(r.ListenElapsed.Seconds()))
				if r.ListenElapsed >= recognizeSilenceNoticeAfter && !r.ListenHasAudio {
					return joinParts([]string{elapsed, locales.RecognizeSilenceHint()})
				}
				return elapsed
			case r.Busy:
				if r.FileSize > 0 {
					return joinParts([]string{r.FileName, format.Bytes(r.FileSize)})
				}
				return r.FileName
			case r.Err != "" || r.ErrKind != "":
				return r.RecognizeErrorText()
			case r.Result != nil && !r.Result.Matched:
				return recognizeFacts(locales.RecognizeNoMatchHint(), r.FileName)
			case a.StartAudioCapture == nil:
				return locales.RecognizeDropHint()
			default:
				return ""
			}
		}
		ui.Text(hint).TooltipTruncated().Style(style.FontSize(13), style.FontFeatures("tnum"), style.FixedLineHeight(20),
			style.TextColor(func() style.Color {
				_ = a.sig.revRecognize.Get()
				switch {
				case r.Err != "" || r.ErrKind != "":
					return adaptiveInk.Bad
				case r.Listening && r.ListenElapsed >= recognizeSilenceNoticeAfter && !r.ListenHasAudio:
					return adaptiveInk.Warn
				}
				return adaptiveInk.Muted
			}), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(style.Percent(100)))
	})
}

func (a *App) recognizeSources(source *ui.Signal[int], offline func() bool) {
	ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
		system := a.systemAudioSupported()
		if system {
			uikit.Segmented("recognize-source", source, []string{locales.RecognizeSourceMic(), a.systemAudioLabel()}, nil)
		}
		if a.PickRecognizeFile != nil {
			ui.DynamicOn(func() bool { return a.pageWidth() < 410 && system }, func(compact bool) {
				tip := uikit.Pick(a.ReadRecognizePath != nil, locales.RecognizeEmptyHint(), locales.RecognizeDropHint())
				recognizeTool(locales.RecognizeChooseAnother(), icFolder, compact).Label(locales.RecognizePickFile()).Tooltip(tip).Disabled(offline).OnClick(a.triggerRecognizePick)
			})
		}
	})
}

// SetRecognizeAutoPlay persists whether live song recognition should
// automatically hand off synced playback at the matched real-time timestamp.
func (a *App) SetRecognizeAutoPlay(on bool) {
	next := a.Settings
	next.RecognizeAutoPlay = on
	a.Settings = next
	a.set.draft.RecognizeAutoPlay = on
	if a.Act != nil {
		a.Act.ApplySettings(next)
	}
	a.Sync()
}

func (a *App) recognizeAutoPlayToggle(on *ui.Signal[bool]) {
	if a.Player == nil {
		return
	}
	ui.Show(func() bool { return a.Player.Enabled() }, func() {
		ui.Row().Key("recognize-autoplay").Tooltip(locales.RecognizeAutoPlayHint()).Style(
			style.Align(style.Center), style.Justify(style.Center),
			style.Padding(12, 0, 0, 0), style.Gap(8),
		).Children(func() {
			uikit.Toggle("recognize-autoplay-switch", on, locales.RecognizeAutoPlay())
			ui.Text(locales.RecognizeAutoPlay()).Style(
				style.FontSize(12.5), style.FontWeight(500),
				style.TextColor(adaptiveInk.Muted), style.SingleLine(true),
				style.Cursor(style.CursorPointer),
			).OnClick(func() {
				on.Set(!on.Peek())
			})
		})
	})
}

// recognizePlayback tracks AMDL's own playback pause/resume handoff across
// live recognition sessions, including in-flight async Playing echoes.
type recognizePlayback struct {
	trackID string
	pending []bool // FIFO expected Playing echoes: false=Pause, true=Resume
}

func (h *recognizePlayback) reset() { h.trackID, h.pending = "", h.pending[:0] }

func (h *recognizePlayback) observe(trackID string, playing, failed bool) {
	if h.trackID == "" {
		return
	}
	if trackID != h.trackID || failed {
		h.reset()
		return
	}
	if len(h.pending) > 0 && h.pending[0] == playing {
		h.pending = h.pending[1:]
	}
	if len(h.pending) == 0 {
		h.trackID = ""
	}
}

func (h *recognizePlayback) isPlaying(p *Playback) bool {
	if p == nil {
		return false
	}
	h.observe(p.current.Peek().ID, p.playing.Peek(), p.State.Peek().Failure != "")
	if h.trackID != "" && h.trackID == p.current.Peek().ID && len(h.pending) > 0 {
		return h.pending[len(h.pending)-1]
	}
	return p.playing.Peek()
}

func (h *recognizePlayback) enqueue(p *Playback, trackID string, wantPlaying bool) {
	h.trackID = trackID
	if len(h.pending) >= 16 {
		h.pending = h.pending[2:]
	}
	h.pending = append(h.pending, wantPlaying)
	if wantPlaying {
		p.Resume()
	} else {
		p.Pause()
	}
	h.observe(p.current.Peek().ID, p.playing.Peek(), p.State.Peek().Failure != "")
}

func (a *App) watchRecognizePlayback() {
	p := a.Player
	if p == nil {
		return
	}
	type echo struct {
		id              string
		playing, failed bool
	}
	ui.Watch(func() echo {
		return echo{p.current.Get().ID, p.playing.Get(), p.status.Get().Failure != ""}
	}, func(next, _ echo) { a.micPlayback.observe(next.id, next.playing, next.failed) })
}

func (a *App) startLiveRecognition(source AudioCaptureSource) {
	if a.StartAudioCapture == nil || a.Store == nil {
		return
	}
	if source == AudioCaptureSystem && !a.systemAudioSupported() {
		source = AudioCaptureMic
	}
	a.stopMicRecognition()

	// Pause AMDL's own local playback while listening via microphone or system
	// audio so it does not interfere with recognition, and resume when done.
	var pausedTrackID string
	if a.micPlayback.isPlaying(a.Player) {
		if id := a.Player.current.Peek().ID; id != "" {
			pausedTrackID = id
			a.micPlayback.enqueue(a.Player, id, false)
		}
	}
	resumedPlayer := false
	resumePausedPlayer := func() {
		if resumedPlayer || pausedTrackID == "" || a.Player == nil {
			return
		}
		resumedPlayer = true
		if a.Player.current.Peek().ID == pausedTrackID && !a.micPlayback.isPlaying(a.Player) {
			a.micPlayback.enqueue(a.Player, pausedTrackID, true)
		}
	}

	s := a.Store
	sf := s.SearchRegion()
	srcTag := "mic"
	if source == AudioCaptureSystem {
		srcTag = "system"
	}
	seq := s.BeginRecognizeListen(srcTag)
	a.micSeq = seq
	a.SyncStore()

	var (
		pcmBuf      []int16
		nextProbe   int
		lastUIAt    time.Time
		lastSec     int
		hasAudio    bool
		startedAt   = time.Now()
		stoppedOut  bool
		tickDone    = make(chan struct{})
		stopCapture func()
	)

	stopAll := func(resumePlayer bool) {
		if stoppedOut {
			return
		}
		stoppedOut = true
		close(tickDone)
		if a.micSeq == seq {
			a.micStop = nil
		}
		if stopCapture != nil {
			fn := stopCapture
			stopCapture = nil
			fn()
		}
		if resumePlayer {
			resumePausedPlayer()
		}
	}

	stopFn, err := a.StartAudioCapture(source, func(chunk []int16, level float32) {
		if stoppedOut || a.micSeq != seq || !s.Recognize.Listening {
			return
		}
		if level >= recognizeSilenceThreshold {
			hasAudio = true
		}
		if len(pcmBuf) < recognizeMaxMicSamples {
			remain := recognizeMaxMicSamples - len(pcmBuf)
			if len(chunk) > remain {
				chunk = chunk[:remain]
			}
			pcmBuf = append(pcmBuf, chunk...)
		}

		// Use the larger of captured sample time and wall time so both fast
		// deterministic tests and silent loopback streams stay accurate.
		elapsed := time.Duration(len(pcmBuf)) * time.Second / recognize.TargetSampleRate
		if wall := time.Since(startedAt); wall > elapsed {
			elapsed = wall
		}
		sec := int(elapsed / time.Second)
		now := time.Now()
		if lastUIAt.IsZero() || now.Sub(lastUIAt) >= recognizeMicUIThrottleDelay || sec != lastSec {
			lastUIAt = now
			lastSec = sec
			s.UpdateRecognizeListen(seq, elapsed, level, hasAudio)
			a.SyncStore()
		}

		// Fire progressive Shazam signature probes from 3.5s through 30s.
		if nextProbe < len(recognizeMicProbeSamples) && len(pcmBuf) >= recognizeMicProbeSamples[nextProbe] && !s.Recognize.ProbeInFlight {
			final := nextProbe == len(recognizeMicProbeSamples)-1
			nextProbe++

			window := pcmBuf
			winMax := recognize.WindowSeconds * recognize.TargetSampleRate
			if len(window) > winMax {
				window = window[len(window)-winMax:]
			}
			winDur := time.Duration(len(window)) * time.Second / recognize.TargetSampleRate
			windowStartWall := time.Now().Add(-winDur - recognizeCaptureLead)
			sig := recognize.Generate(window)
			uri, encErr := sig.EncodeURI()
			if encErr != nil {
				if final {
					stopAll(true)
					s.FailRecognize(seq, encErr.Error())
					a.SyncStore()
				}
				return
			}
			s.ProbeRecognizeListen(seq, sf, client.RecognizeSignature{
				URI:      uri,
				SampleMS: sig.DurationMS(),
			}, final, func(matched bool, res client.RecognizeResult) {
				if matched && a.Settings.RecognizeAutoPlay && res.Song != nil && a.canPlaySongPeek(*res.Song) {
					stopAll(false)
					a.continueRecognizedLive(s.RecognizeSeq(), res, windowStartWall)
					return
				}
				stopAll(true)
			})
			a.SyncStore()
		}
	}, func(errMsg string) {
		if stoppedOut || a.micSeq != seq {
			return
		}
		stopAll(true)
		s.FailRecognizeCapture(seq, errMsg)
		a.SyncStore()
	})

	if err != nil {
		stopAll(true)
		s.FailRecognizeCapture(seq, err.Error())
		a.SyncStore()
		return
	}
	if stoppedOut || a.micSeq != seq || !s.Recognize.Listening {
		if stopFn != nil {
			stopFn()
		}
		resumePausedPlayer()
		return
	}
	stopCapture = stopFn

	// Keep wall clock ticking even when WASAPI loopback emits no packets on silence.
	if a.sig.ctx != nil {
		ctx := a.sig.ctx
		go func() {
			ticker := time.NewTicker(250 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-tickDone:
					return
				case <-ticker.C:
					wall := time.Since(startedAt)
					ctx.Post(func() {
						if stoppedOut || a.micSeq != seq || !s.Recognize.Listening {
							return
						}
						if wall >= recognizeMaxListenWall && !s.Recognize.ProbeInFlight {
							stopAll(true)
							s.FinishRecognizeNoMatch(seq)
							a.SyncStore()
							return
						}
						if wall > s.Recognize.ListenElapsed {
							s.UpdateRecognizeListen(seq, wall, s.Recognize.ListenLevel*0.75, hasAudio)
							a.SyncStore()
						}
					})
				}
			}
		}()
	}

	a.micStop = stopAll
}

func (a *App) canPlaySongPeek(h client.SearchHit) bool {
	if a.Player == nil || !a.Player.Available.Peek() || !isPlayableSongID(h.ID) {
		return false
	}
	if a.Store == nil {
		return true
	}
	r := a.Store.HitRecord(h)
	return r == nil || r.SongState != domain.AudioUnavailable || h.DurationMS > 0
}

// continueRecognizedLive waits for the matched song's M3U8 + FairPlay key
// prefetch (or starts immediately for locally downloaded tracks), then hands
// off playback synchronized to the live wall-clock anchor.
func (a *App) continueRecognizedLive(matchSeq uint64, res client.RecognizeResult, windowStartWall time.Time) {
	if res.Song == nil || a.Store == nil || a.Player == nil {
		return
	}
	picked := *res.Song
	anchor := player.SyncAnchor{
		Offset: time.Duration(math.Round(res.Match.OffsetSec * float64(time.Second))),
		At:     windowStartWall,
	}
	launch := func() {
		if a.Store == nil || a.Player == nil || !a.Settings.RecognizeAutoPlay {
			return
		}
		if a.Store.RecognizeSeq() != matchSeq || a.micPlayback.isPlaying(a.Player) || !a.Player.Available.Peek() {
			return
		}
		a.micPlayback.reset()
		a.playSongSynced(picked, "", res.Storefront, anchor)
	}
	if rec := a.Store.HitRecord(picked); rec != nil && rec.SongState == domain.AudioDone {
		launch()
		return
	}
	sf := a.songStorefront(picked, "", res.Storefront)
	a.Store.PrefetchRecognizedPlaybackWith(picked.ID, sf, a.Settings.AudioPreferences.Stream, launch)
}

func (a *App) stopMicRecognition() {
	seq := a.micSeq
	if a.micStop != nil {
		fn := a.micStop
		a.micStop = nil
		fn(true)
	}
	if a.Store != nil && a.Store.Recognize.Listening {
		a.Store.StopRecognizeListen(seq)
		a.SyncStore()
	}
}

// ShutdownRecognition releases the device without restarting the player
// that the app is about to disconnect.
func (a *App) ShutdownRecognition() {
	a.endRecognition(false)
}

func (a *App) endRecognition(resumePlayer bool) {
	if stop := a.micStop; stop != nil {
		stop(resumePlayer)
	}
	if a.Store != nil {
		a.Store.CancelRecognizePending()
	}
}

func (a *App) triggerRecognizePick() {
	if a.PickRecognizeFile == nil || a.Store == nil {
		return
	}
	a.PickRecognizeFile(a.beginRecognizeFileRead())
}

func (a *App) beginRecognizeFileRead() func(string, []byte, string) {
	a.stopMicRecognition()
	s := a.Store
	seq := s.BeginRecognizeFile()
	a.SyncStore()
	return func(name string, data []byte, errMsg string) {
		if a.Store != s || s.RecognizeSeq() != seq || a.Screen != ScreenRecognize {
			return
		}
		if errMsg != "" {
			s.FailRecognize(seq, errMsg)
			a.SyncStore()
		} else if len(data) > 0 {
			a.submitRecognizeClipFor(seq, name, data)
		}
	}
}

func (a *App) submitRecognizeClip(name string, data []byte) {
	a.stopMicRecognition()
	if a.Store == nil {
		return
	}
	a.submitRecognizeClipFor(a.Store.BeginRecognizeFile(), name, data)
}

func (a *App) submitRecognizeClipFor(seq uint64, name string, data []byte) {
	s := a.Store
	if s == nil || !s.BeginRecognizeDecodingFor(seq, name, int64(len(data))) {
		return
	}
	sf := s.SearchRegion()
	a.SyncStore()

	if a.DecodeRecognizeAudio == nil {
		s.FailRecognize(seq, locales.RecognizeInvalidFile())
		a.SyncStore()
		return
	}

	// All audio decoding happens locally on the client (native Go decoders on
	// desktop; Web Audio + pure-Go ALAC/FLAC/MP3 fallback in browser Wasm).
	// Only compact (~6 KB) Shazam signatures are ever sent to POST /api/v1/recognize.
	a.DecodeRecognizeAudio(s.RecognizeContext(seq), name, data, func(pcm []int16, errMsg string) {
		if a.Store != s || s.RecognizeSeq() != seq {
			return
		}
		if errMsg != "" || len(pcm) == 0 {
			if errMsg == "" {
				errMsg = locales.RecognizeInvalidFile()
			}
			s.FailRecognize(seq, errMsg)
			a.SyncStore()
			return
		}
		wins, err := recognize.SelectWindows(pcm, 3)
		if err != nil {
			s.FailRecognize(seq, err.Error())
			a.SyncStore()
			return
		}
		sigs := make([]client.RecognizeSignature, 0, len(wins))
		for _, w := range wins {
			sig := recognize.Generate(w.Samples)
			uri, err := sig.EncodeURI()
			if err != nil {
				s.FailRecognize(seq, err.Error())
				a.SyncStore()
				return
			}
			sigs = append(sigs, client.RecognizeSignature{
				URI:      uri,
				SampleMS: sig.DurationMS(),
				StartSec: w.StartSec,
			})
		}
		s.RecognizeSignatures(seq, name, int64(len(data)), sf, sigs)
		a.SyncStore()
	})
}

func (a *App) recognizeSourceDisplay(fileName, source string) string {
	if fileName != "" {
		return fileName
	}
	if source == "system" {
		return a.systemAudioLabel()
	}
	return locales.RecognizeMicSource()
}

func (a *App) recognizeHitState(h client.SearchHit) (store.MarkState, bool) {
	_ = a.sig.revSearch.Get()
	_ = a.sig.revJobStatus.Get()
	_ = a.sig.revRecords.Get()
	if a.Store == nil || h.ID == "" {
		return store.MarkNone, false
	}
	mark, _ := a.Store.HitMark(h)
	startedAt, starting := a.Store.Search.Starting[store.HitKey(h)]
	return mark, a.waited(starting, startedAt)
}

func (a *App) recognizeOwnershipText(h client.SearchHit) string {
	if mark, _ := a.recognizeHitState(h); mark == store.MarkDone {
		return locales.RecognizeDownloaded()
	}
	if h.InAppleLibrary != nil && *h.InAppleLibrary {
		return locales.RecognizeInLibrary()
	}
	return ""
}

func (a *App) openRecognizedAlbum(h client.SearchHit) {
	a.stopMicRecognition()
	if h.AlbumID == "" {
		a.openOrDownload(h)
		a.Sync()
		return
	}
	sf := store.LinkStorefront(h.URL)
	if sf == "" && a.Store != nil && a.Store.Recognize.Result != nil {
		sf = strings.ToLower(strings.TrimSpace(a.Store.Recognize.Result.Storefront))
	}
	var albumURL string
	if sf != "" {
		albumURL = fmt.Sprintf("https://music.apple.com/%s/album/%s", sf, h.AlbumID)
	}
	a.OpenAlbum(client.SearchHit{
		Type:              "album",
		ID:                h.AlbumID,
		URL:               albumURL,
		Name:              firstNonEmptyStr(h.AlbumName, h.Name),
		ArtistName:        h.ArtistName,
		ArtistID:          h.ArtistID,
		ArtistCredits:     h.ArtistCredits,
		ArtworkURL:        h.ArtworkURL,
		ArtworkBgColor:    h.ArtworkBgColor,
		ArtworkTextColor1: h.ArtworkTextColor1,
		ArtworkTextColor2: h.ArtworkTextColor2,
		ArtworkTextColor3: h.ArtworkTextColor3,
		ArtworkTextColor4: h.ArtworkTextColor4,
		AudioTraits:       h.AudioTraits,
	})
	a.Sync()
}

// Empty fields (no storefront, no duration, or no library mark) leave no separator.
func recognizeFacts(parts ...string) string {
	visible := parts[:0]
	for _, part := range parts {
		if part != "" {
			visible = append(visible, part)
		}
	}
	return joinParts(visible)
}

func formatOffsetSeconds(sec float64) string {
	total := int(sec + 0.5)
	if total < 0 {
		total = 0
	}
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}
