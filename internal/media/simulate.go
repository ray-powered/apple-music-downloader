package media

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"

	"amdl/internal/applemusic"
	"amdl/internal/config"
	"amdl/internal/domain"
	"amdl/internal/wrapper"
)

// simulatedMedia is the simulate-mode backend. Catalog metadata and enhanced
// media selection run for real before it is reached; everything it is asked to
// do it only pretends, pacing transfers by a speed drawn from the configured
// simulate range. It never touches the wrapper or the disk, so test
// mode needs no decryptor, and never deletes a real download
// even when replacing one. It only reads the disk: a track counts as on disk when a
// real file is there or when outputs records a simulated commit of it.
type simulatedMedia struct {
	cfg     config.Config
	outputs *outputSet
}

// simulatedLyricsTTML stands in for Apple's lyrics document, so the
// lyrics conversion and lyrics_status behave as in a real download.
const simulatedLyricsTTML = `<tt><body><div><p begin="00:00.000">Simulated lyrics</p></div></body></tt>`

// Pauses for the steps that have no byte count. They only need to be long
// enough for a client to see each state.
const (
	simulatedKeyPause    = 100 * time.Millisecond
	simulatedRemuxPause  = 200 * time.Millisecond
	simulatedVerifyPause = 100 * time.Millisecond
	simulatedTagPause    = 150 * time.Millisecond
)

func (simulatedMedia) coverArt(context.Context, []string, string, string) ([]byte, error) {
	return nil, nil
}

func (simulatedMedia) lyrics(context.Context, string, wrapper.LyricsRequestOptions) (string, error) {
	return simulatedLyricsTTML, nil
}

func (simulatedMedia) lyricsPlain(context.Context, string, string) (string, error) {
	return simulatedLyricsTTML, nil
}

func (m simulatedMedia) fetch(ctx context.Context, req fetchRequest, progress transferProgress) (encryptedMedia, error) {
	size := req.estimatedBytes
	if size <= 0 {
		size = estimatedMediaBytes(0, 0)
	}
	if err := m.transfer(ctx, size, func(p float64) { progress(int64(p*float64(size)), size) }); err != nil {
		return encryptedMedia{}, err
	}
	return encryptedMedia{codec: req.codec, size: size}, nil
}

func (simulatedMedia) discardCheckpoint(string, string) {}

// discardOutput has no staging files to sweep, and a simulated commit stays
// recorded until the next one replaces it, as a real file would.
func (simulatedMedia) discardOutput(string) {}

func (m simulatedMedia) statOutput(outPath string) (int64, bool) {
	if size, ok := m.outputs.stat(outPath); ok {
		return size, true
	}
	return statDiskOutput(outPath)
}

// outputInfo returns the metadata of a simulated commit, or falls back to
// reading a real file on disk.
func (m simulatedMedia) outputInfo(outPath string) adoptedAudioInfo {
	if f, ok := m.outputs.lookup(outPath); ok {
		return adoptedAudioInfo{
			entry:      sampleEntryKinds[f.codec],
			codec:      f.codec,
			quality:    f.quality,
			bitDepth:   f.bitDepth,
			sampleRate: f.sampleRate,
			bitrate:    f.bitrate,
		}
	}
	return realMedia{}.outputInfo(outPath)
}

func (simulatedMedia) rewriteLyrics(ctx context.Context, _, _ string) (bool, error) {
	return false, simulatePause(ctx, simulatedTagPause)
}

func (simulatedMedia) stage(media encryptedMedia) (stagedFile, func(), error) {
	isVideo := media.codec == "m4v" || media.codec == "h264" || media.codec == "hevc"
	return stagedFile{size: media.size, isVideo: isVideo}, func() {}, nil
}

// prefetchKeys pauses for simulatedKeyPause in parallel with the simulated
// download, mirroring real key prefetching during transfer.
func (simulatedMedia) prefetchKeys(ctx context.Context, _ string, keys []string) (bool, error) {
	if len(keys) == 0 {
		return true, nil
	}
	if err := simulatePause(ctx, simulatedKeyPause); err != nil {
		return false, err
	}
	return true, nil
}

// prepareKeys pauses for the key, so a simulated track waits for it in
// waiting_decrypt as a real one does before it decrypts.
func (simulatedMedia) prepareKeys(ctx context.Context, _ string, _ []string) error {
	return simulatePause(ctx, simulatedKeyPause)
}

func (m simulatedMedia) decrypt(ctx context.Context, req decryptRequest, hooks decryptHooks) error {
	hooks.ready()
	// Decrypt works on bytes already held, so pace it faster than the
	// network transfer: the same speed range over a third of the size.
	progress := hooks.progress
	if progress == nil {
		progress = func(float64) {}
	}
	if err := m.transfer(ctx, req.size/3, progress); err != nil {
		return err
	}
	if req.classic != nil && req.classic.isVideo && hooks.outputCodec != nil {
		hooks.outputCodec("h264")
	}
	hooks.afterInput()
	return simulatePause(ctx, simulatedRemuxPause)
}

func (simulatedMedia) verify(ctx context.Context, _ stagedFile) error {
	return simulatePause(ctx, simulatedVerifyPause)
}

// sampleRate has no file to read: a simulated AAC item keeps the rate its
// manifest named, if any.
func (simulatedMedia) sampleRate(stagedFile) (int, error) { return 0, nil }

func (simulatedMedia) repairALAC(context.Context, stagedFile, func(*domain.ALACDamage)) error {
	// verify never fails here, so the pipeline never asks.
	return errors.New("simulated media has nothing to repair")
}

func (simulatedMedia) mkdirAll(string) error { return nil }

func (simulatedMedia) writeFile(ctx context.Context, _ string, _ []byte) error { return ctx.Err() }

func (simulatedMedia) downloadMotionCover(context.Context, string, string, string) error { return nil }

func (simulatedMedia) stageFile(string, []byte) (func(context.Context) error, func(), error) {
	return context.Context.Err, func() {}, nil
}

func (simulatedMedia) tag(ctx context.Context, _ stagedFile, _ applemusic.Song, _ string, _ []byte) error {
	return simulatePause(ctx, simulatedTagPause)
}

func (m simulatedMedia) tagFLAC(ctx context.Context, _ stagedFile, _ applemusic.Song, _ string, cover []byte) (int, error) {
	if err := simulatePause(ctx, simulatedTagPause); err != nil {
		return 0, err
	}
	if m.cfg.Download.EmbedCover && len(cover) > 0 {
		if _, oversized, _ := encodeFLACPicturePayload(cover); oversized {
			return len(cover), nil
		}
	}
	return 0, nil
}

func (m simulatedMedia) transcodeToFLAC(ctx context.Context, staged stagedFile, _ applemusic.Song, _ string, cover []byte, _ int) (stagedFile, flacTranscodeResult, func(), error) {
	if err := simulatePause(ctx, simulatedTagPause); err != nil {
		return stagedFile{}, flacTranscodeResult{}, nil, err
	}
	out := staged
	out.codec = "flac"
	var res flacTranscodeResult
	if m.cfg.Download.EmbedCover && len(cover) > 0 {
		if _, oversized, _ := encodeFLACPicturePayload(cover); oversized {
			res.CoverSkippedSize = len(cover)
		}
	}
	return out, res, func() {}, nil
}

func (m simulatedMedia) commit(ctx context.Context, staged stagedFile, outPath string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	m.outputs.add(outPath, simulatedOutput{
		size:       staged.size,
		codec:      staged.codec,
		quality:    staged.quality,
		bitDepth:   staged.bitDepth,
		sampleRate: staged.sampleRate,
		bitrate:    staged.bitrate,
	})
	return staged.size, nil
}

func (m simulatedMedia) measureLoudness(_ context.Context, staged stagedFile, codec string, durationMS int) (*trackLoudness, error) {
	if !isReplayGainStereoCodec(codec) {
		return nil, nil
	}
	l := simulatedTrackLoudness(staged.path, durationMS)
	return &l, nil
}

func (simulatedMedia) patchReplayGain(ctx context.Context, _ string, _ replayGainTags) error {
	return ctx.Err()
}

// transfer advances a fake transfer of totalBytes, re-rolling the speed inside
// [min_speed_kbps, max_speed_kbps] every tick and reporting completion in
// [0,1] through progress.
func (m simulatedMedia) transfer(ctx context.Context, totalBytes int64, progress func(float64)) error {
	if totalBytes <= 0 {
		totalBytes = 1
	}
	minSpeed := max(m.cfg.Simulate.MinSpeedKBps, 1)
	maxSpeed := max(m.cfg.Simulate.MaxSpeedKBps, minSpeed)
	const tick = 200 * time.Millisecond
	var done float64
	for done < float64(totalBytes) {
		if err := simulatePause(ctx, tick); err != nil {
			return err
		}
		speed := float64(minSpeed)
		if maxSpeed > minSpeed {
			speed += rand.Float64() * float64(maxSpeed-minSpeed)
		}
		done += speed * 1024 * tick.Seconds()
		progress(min(1, done/float64(totalBytes)))
	}
	return nil
}

func simulatePause(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
