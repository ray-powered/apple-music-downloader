package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/player"
	"github.com/SyngUp/amcore-hiro-go/recognize"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	playerui "amdl/apps/desktop/internal/ui/player"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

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

// SetRecognizeAutoPlay persists whether live song recognition should
// automatically hand off synced playback at the matched real-time timestamp.
func (a *App) SetRecognizeAutoPlay(on bool) {
	next := a.Settings
	next.RecognizeAutoPlay = on
	a.Settings = next
	a.set.Draft.RecognizeAutoPlay = on
	if a.Act != nil {
		a.Act.ApplySettings(next)
	}
	a.Sync()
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
	h.observe(p.CurrentSignal.Peek().ID, p.PlayingSignal.Peek(), p.State.Peek().Failure != "")
	if h.trackID != "" && h.trackID == p.CurrentSignal.Peek().ID && len(h.pending) > 0 {
		return h.pending[len(h.pending)-1]
	}
	return p.PlayingSignal.Peek()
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
	h.observe(p.CurrentSignal.Peek().ID, p.PlayingSignal.Peek(), p.State.Peek().Failure != "")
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
		return echo{p.CurrentSignal.Get().ID, p.PlayingSignal.Get(), p.Status.Get().Failure != ""}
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
		if id := a.Player.CurrentSignal.Peek().ID; id != "" {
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
		if a.Player.CurrentSignal.Peek().ID == pausedTrackID && !a.micPlayback.isPlaying(a.Player) {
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
	if a.Player == nil || !a.Player.Available.Peek() || !playerui.IsPlayableSongID(h.ID) {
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
		Name:              uikit.FirstNonEmptyStr(h.AlbumName, h.Name),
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
