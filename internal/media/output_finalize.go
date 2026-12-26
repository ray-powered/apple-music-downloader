package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"amdl/internal/alacrepair"
	"amdl/internal/applemusic"
	"amdl/internal/config"
	"amdl/internal/domain"
	"amdl/internal/jobs"
	"amdl/internal/limits"
	"amdl/internal/logging"
	"amdl/internal/pathformat"

	"github.com/SyngUp/amcore-hiro-go/subtitles"
)

// handleExistingOutput looks at outPath before anything is downloaded to it.
// Records decide what is downloaded; this stat only decides what happens to a
// file already at the target. With download.overwrite_existing off it is
// adopted: the item finishes as skipped_existing (and drops any resume
// checkpoint for it), and for a slot of a record run the file becomes the
// slot's (reportSlot). With the key on, and for a slot that was done before
// (target.replace, a reset) whatever the key, the track downloads and the old
// file and its sidecars stay where they are until the new copy is committed
// over them, so a download that fails leaves the old track intact; only
// staging orphans are swept.
func (r *trackRun) handleExistingOutput(ctx context.Context, outPath string) (bool, error) {
	r.item.OutputPath = domain.AbsolutePath(outPath)
	size, exists := r.media.statOutput(outPath)
	reclaim := r.slot != nil && r.slot.PreviousPath != "" && r.slot.PreviousPath == r.item.OutputPath
	replace := r.target.replace || r.d.cfg.Download.OverwriteExisting
	if reclaim || (exists && replace) {
		r.media.discardOutput(outPath)
	}
	if !exists || replace {
		return false, nil
	}
	if reclaim {
		if err := r.reconcileSidecars(ctx, outPath); err != nil {
			return false, fmt.Errorf("restore lyrics sidecars: %w", err)
		}
	}
	r.adoptExisting(ctx, outPath, size)
	return true, nil
}

// A crash can leave any subset of the sidecars installed. A .part may
// itself be truncated, so fetch once for missing formats only. Never
// rewrite embedded tags or replace a sidecar the user may have edited.
func (r *trackRun) reconcileSidecars(ctx context.Context, path string) error {
	r.item.HasLyrics = r.song.HasLyrics
	r.item.LyricsStatus = r.slot.PreviousLyrics
	cfg := r.d.cfg
	var missing []string
	for _, format := range cfg.Download.LyricsFiles {
		if _, exists := r.media.statOutput(lyricsSidecarPath(path, format)); !exists {
			missing = append(missing, format)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	// Early adoption can have only the album entry. As in refreshLyrics,
	// resolved asset URLs do not establish that the song has no lyrics.
	song := r.song
	if !song.HasLyrics && r.metadata != nil {
		song.ExtendedAssetURLsResolved = false
		resolved, err := r.metadata.song(ctx, song, r.target.collectionType)
		if err != nil {
			return err
		}
		song = resolved
		r.item.HasLyrics = song.HasLyrics
	}
	result := fetchLyricsAsync(ctx, r.media, cfg, song, r.maxAttempts())
	r.item.LyricsStatus = result.status
	if err := ctx.Err(); err != nil {
		return err
	}
	// A definitive miss or empty document leaves no sidecar to install.
	// Keep the fetch outcome without giving up on the committed audio.
	if errors.As(result.err, new(lyricsNotFoundError)) || (result.err == nil && !result.lyrics.valid) {
		return nil
	}
	if result.err != nil {
		return result.err
	}
	var sidecars stagedSidecars
	defer sidecars.discard()
	if err := sidecars.stageLyrics(r.media, path, missing, result.lyrics); err != nil {
		return err
	}
	return sidecars.install(ctx)
}

// adoptExisting finishes the item as skipped_existing: the track is already
// at outPath, size bytes. The progress breakdown gets resolved and nothing
// later: the catalog resolve is what produced outPath, and no later stage
// ran. The item, and so its slot, keeps the quality of the file it adopts
// (adoptedCodec).
func (r *trackRun) adoptExisting(ctx context.Context, outPath string, size int64) {
	item := &r.item
	r.media.discardCheckpoint(r.owner, outPath)
	info := r.media.outputInfo(outPath)
	if r.isMusicVideo() {
		// Adopted video files record their probed codec, resolution, sample
		// rate, and bitrate rather than inheriting the candidate attempt's.
		item.BitDepth = 0
		if info.codec != "" {
			item.Codec = info.codec
		} else if item.Codec == "m4v" {
			item.Codec = ""
		}
		item.SampleRate = info.sampleRate
		item.Bitrate = info.bitrate
		r.quality = info.quality
	} else if item.Codec == "" && info.codec != "" {
		item.Codec = info.codec
		item.BitDepth = info.bitDepth
		item.SampleRate = info.sampleRate
		item.Bitrate = info.bitrate
		r.quality = info.quality
	} else if codec, same := adoptedCodec(info.entry, item.Codec); !same {
		item.Codec, item.BitDepth, item.SampleRate, item.Bitrate, r.quality = codec, 0, 0, 0, ""
		if (codec == "alac" || codec == "flac") && info.bitDepth > 0 && info.sampleRate > 0 {
			item.BitDepth, item.SampleRate, r.quality = info.bitDepth, info.sampleRate, info.quality
		}
	} else if info.entry == "flac" {
		item.Codec = "flac"
		if info.bitDepth > 0 && info.sampleRate > 0 {
			item.BitDepth, item.SampleRate, r.quality = info.bitDepth, info.sampleRate, info.quality
		}
	}
	item.QualityLabel = r.quality
	item.OutputPath = domain.AbsolutePath(outPath)
	item.Status = domain.ItemSkipped
	item.CodecFallback = nil
	markResolved(&item.Progress)
	item.FileSize = size
	item.RetryKind = ""
	item.Attempt = 0
	item.MaxAttempts = 0
	item.StatusMessage = "File already exists; kept"
	if r.d.albumRG != nil && !r.isMusicVideo() {
		r.d.albumRG.recordSkipped(outPath, item.Codec, item.DurationMS)
	}
	r.d.persistTerminal(ctx, r.reporter, item, func() domain.Event {
		return domain.Event{JobID: r.job.ID, ItemID: item.ID, Type: domain.EventItemSkipped, Message: "already exists", Payload: domain.MarshalEventPayload(*item, map[string]any{"message": "already exists"})}
	})
}

// sampleEntryKinds is the audio/video sample entry type of each codec's file.
var sampleEntryKinds = map[string]string{
	"alac": "alac", "flac": "flac", "mp3": "mp3", "ec3": "ec-3", "ac3": "ac-3",
	"aac": "mp4a", "aac-classic": "mp4a", "he": "mp4a", "xhe": "mp4a", "aac-binaural": "mp4a", "aac-downmix": "mp4a", "he-binaural": "mp4a", "he-downmix": "mp4a",
	"h264": "avc1", "hevc": "hvc1",
}

// adoptedCodec is the codec of a file adopted at a slot's path whose audio
// sample entry is entry, when the run selected the codec selected: selected
// when the file is of its kind (same; the selected stream then names its
// quality), else the one codec of entry's kind, or "" when entry is unread or
// of the AAC kind, whose codecs share one entry type. A slot whose codec is
// "" counts as every quality (internal/db#Store.MarkFileDone).
func adoptedCodec(entry, selected string) (codec string, same bool) {
	if entry == "flac" {
		return "flac", selected == "alac" || selected == "flac"
	}
	if entry != "" && sampleEntryKinds[selected] == entry {
		return selected, true
	}
	switch entry {
	case "alac":
		return "alac", false
	case "mp3":
		return "mp3", false
	case "ec-3":
		return "ec3", false
	case "ac-3":
		return "ac3", false
	case "avc1", "avc3":
		return "h264", selected == "h264" || selected == "m4v"
	case "hvc1", "hev1":
		return "hevc", selected == "hevc" || selected == "m4v"
	}
	return "", false
}

// outputLabels are the status messages and error prefixes of the finalize
// stage. Enhanced codecs and AAC-LC word them differently, and clients show
// them, so each keeps its own.
type outputLabels struct {
	saving, verified, tagging, tagged     string
	integrityFailed, tagFailed, commitErr string
}

var enhancedOutputLabels = outputLabels{
	saving: "saving", verified: "integrity verified", tagging: "writing metadata", tagged: "metadata written",
	integrityFailed: "integrity check failed", tagFailed: "write metadata", commitErr: "finalize output file",
}

// trackOutput is a decrypted, remuxed track on temp storage and everything
// needed to finish it.
type trackOutput struct {
	job         domain.Job
	item        *domain.JobItem
	reporter    jobs.Reporter
	song        applemusic.Song
	codec       string
	quality     string
	lyrics      trackLyrics
	subtitles   []subtitles.Track
	cover       []byte
	awaitEnrich enrichAwait
	staged      stagedFile
	outPath     string
	labels      outputLabels
	// allowALACRepair lets a failed integrity check try repairing malformed
	// ALAC packet terminators before giving up.
	allowALACRepair bool
	timings         *trackTimings
}

// finalizeTrackOutput verifies, writes the lyrics sidecars, tags and commits a
// staged track, then records the completed item's output fields. Verify and
// tag run on temp storage (typically fast local disk), so a possibly slow
// downloads volume sees one sequential write: the commit.
func (d *Downloader) finalizeTrackOutput(ctx context.Context, backend mediaBackend, out trackOutput, set publishStage) error {
	out.item.ALACDamage = nil
	set(domain.ItemSaving, out.labels.saving, nil)
	var pendingDamage *domain.ALACDamage
	if d.cfg.Download.CheckIntegrity {
		verifyStart := time.Now()
		verifyDetail := "full"
		if out.staged.inlineCheck != nil && out.staged.inlineCheck.verified {
			verifyDetail = "inline"
		}
		verifySpan := logging.BeginPerfSpan(ctx, d.logger, "verify", "codec", out.codec, "detail", verifyDetail)
		alreadyRepairedInline := out.staged.inlineCheck != nil && out.staged.inlineCheck.verified && out.staged.inlineCheck.codec == "alac"
		if out.staged.inlineCheck != nil && out.staged.inlineCheck.alacDamage.HasDamage() {
			pendingDamage = out.staged.inlineCheck.alacDamage.Clone()
		} else if out.staged.inlineCheck != nil && out.staged.inlineCheck.repairedPackets > 0 {
			pendingDamage = &domain.ALACDamage{PatchedPackets: out.staged.inlineCheck.repairedPackets}
		}
		stopVerifyWatch := d.watchSlowStage(ctx, d.slowThresholds().Decrypt, domain.WaitDecryptSlow, "decrypt", "verifying audio integrity")
		wantSampleRate := out.item.SampleRate == 0 && out.staged.sampleRate == 0
		var verifiedSampleRate int
		var verifyErr error
		if v, ok := backend.(interface {
			verifyWithSampleRate(context.Context, stagedFile, bool) (int, error)
		}); ok {
			verifiedSampleRate, verifyErr = v.verifyWithSampleRate(ctx, out.staged, wantSampleRate)
		} else {
			verifyErr = d.verifyStaged(ctx, backend, out)
		}
		stopVerifyWatch()
		if verifyErr != nil {
			verifySpan.End("err", verifyErr.Error())
			if !out.allowALACRepair || alreadyRepairedInline || out.staged.codec == "flac" || d.cfg.Download.ALACEscapeRepair == config.ALACEscapeRepairNone {
				return fmt.Errorf("%s: %w", out.labels.integrityFailed, verifyErr)
			}
			// The repair re-verifies, so reaching the mark below still means
			// the file passed a real check.
			repairSpan := logging.BeginPerfSpan(ctx, d.logger, "alac_repair", "codec", out.codec)
			repairedDmg, err := d.repairALACOutputCollect(ctx, backend, out)
			if err != nil {
				repairSpan.End("err", err.Error())
				return err
			}
			if repairedDmg.HasDamage() {
				pendingDamage = repairedDmg
			}
			repairSpan.End()
		} else {
			verifySpan.End()
			if verifiedSampleRate > 0 && out.item.SampleRate == 0 {
				out.item.SampleRate = verifiedSampleRate
			}
		}
		if out.timings != nil {
			out.timings.verify += time.Since(verifyStart)
		}
		set(domain.ItemSaving, out.labels.verified, markVerified)
	}
	// Attempt opt-in remote v2 bit-exact lossless repair before recording damage,
	// writing AlacBroken tags, or transcoding ALAC to FLAC.
	var remoteRepairedDmg *domain.ALACDamage
	if pendingDamage.HasEscapeDamage() && out.codec == "alac" && out.staged.codec != "flac" && d.cfg.Download.ALACRepairRemoteActive() {
		if rb, ok := backend.(interface {
			repairALACRemote(context.Context, stagedFile, applemusic.Song, *domain.ALACDamage) (alacrepair.RepairOutcome, bool, error)
		}); ok {
			set(domain.ItemSaving, "repairing ALAC", nil)
			d.recordALACRemoteAttempt(ctx, out, pendingDamage)
			remoteStart := time.Now()
			remoteSpan := logging.BeginPerfSpan(ctx, d.logger, "alac_remote_repair", "codec", out.codec)
			outcome, fallbackConcealed, rErr := rb.repairALACRemote(ctx, out.staged, out.song, pendingDamage)
			durMS := time.Since(remoteStart).Milliseconds()
			if rErr == nil && outcome.Status == "matched" {
				markMode := d.cfg.Download.EffectiveALACRepairRemoteMark()
				viaHost := outcome.EndpointHost
				if viaHost == "" {
					viaHost = alacrepair.EndpointHost(d.cfg.Download.ALACRepairRemoteURL)
				}
				remoteSpan.End("outcome", "matched", "repaired_frames", outcome.RepairedFrames)
				logging.FromContext(ctx, d.logger).Info("alac remote exact repair applied",
					"item_id", out.item.ID, "adam_id", out.item.AdamID, "isrc", out.song.ISRC,
					"repaired_frames", outcome.RepairedFrames, "mark", markMode, "via", viaHost,
					"request_id", outcome.RequestID, "duration_ms", durMS)
				repairedSnap := pendingDamage.Clone()
				repairedSnap.Concealed = false
				repairedSnap.RemoteRepaired = true
				repairedSnap.RepairedAt = time.Now().UTC().Format(time.RFC3339)
				repairedSnap.RepairedVia = viaHost
				d.recordALACRemoteRepaired(ctx, out, repairedSnap, outcome, durMS)
				if markMode == config.ALACRepairRemoteMarkRepaired {
					remoteRepairedDmg = repairedSnap
				}
				pendingDamage = nil
				out.staged.pcmLoudness = nil
			} else {
				errMsg := ""
				if rErr != nil {
					errMsg = rErr.Error()
				}
				remoteSpan.End("outcome", "fallback", "status", outcome.Status, "err", errMsg)
				logging.FromContext(ctx, d.logger).Warn("alac remote repair unavailable; falling back to local policy",
					"item_id", out.item.ID, "adam_id", out.item.AdamID, "isrc", out.song.ISRC,
					"status", outcome.Status, "reason", outcome.Reason, "request_id", outcome.RequestID,
					"fallback", d.cfg.Download.ALACEscapeRepair, "concealed", fallbackConcealed,
					"duration_ms", durMS, "error", errMsg)
				d.recordALACRemoteOutcome(ctx, out, pendingDamage, outcome, rErr, durMS)
				if fallbackConcealed {
					pendingDamage.Concealed = true
					out.staged.pcmLoudness = nil
				}
			}
		}
	} else if out.codec == "alac" && out.staged.codec != "flac" && d.cfg.Download.ALACRepairRemoteActive() && d.cfg.Download.ALACEscapeRepair == config.ALACEscapeRepairConceal {
		// Inline decrypt ran with skipALACRepair=true under remote+conceal.
		// Normalize any non-escape terminator damage (oversize / dirty padding)
		// that was skipped inline even when no escape frame was damaged.
		if nb, ok := backend.(interface {
			normalizeRemainingALACTerminators(context.Context, stagedFile) error
		}); ok {
			if err := nb.normalizeRemainingALACTerminators(ctx, out.staged); err != nil {
				return fmt.Errorf("normalize ALAC terminators: %w", err)
			}
		}
	}
	if pendingDamage.HasDamage() {
		d.recordALACDamage(ctx, out, pendingDamage)
	} else if remoteRepairedDmg != nil {
		out.item.ALACDamage = remoteRepairedDmg.Clone()
	}
	// AAC variants name no sample rate in the master playlist, so the staged
	// file's own header fills it. When progressive muxing or verifyWithSampleRate
	// already extracted it from the open file handle, skip reopening staged.
	if out.item.SampleRate == 0 {
		if out.staged.sampleRate > 0 {
			out.item.SampleRate = out.staged.sampleRate
		} else if out.staged.inlineCheck != nil && out.staged.inlineCheck.alacSampleRate > 0 {
			out.item.SampleRate = out.staged.inlineCheck.alacSampleRate
		} else if rate, err := backend.sampleRate(out.staged); err == nil {
			out.item.SampleRate = rate
		}
	}
	if out.item.BitDepth == 0 {
		if out.staged.bitDepth > 0 {
			out.item.BitDepth = out.staged.bitDepth
		} else if out.staged.inlineCheck != nil && out.staged.inlineCheck.alacBitDepth > 0 {
			out.item.BitDepth = out.staged.inlineCheck.alacBitDepth
		}
	}
	if out.item.ALACDamage.HasDamage() {
		out.staged.alacBroken = formatAlacBrokenTag(out.item.ALACDamage, out.item.BitDepth, out.item.SampleRate, time.Now().UTC())
		out.staged.alacRepaired = ""
	} else if out.item.ALACDamage.IsRemoteRepaired() {
		out.staged.alacBroken = ""
		out.staged.alacRepaired = formatAlacRepairedTag(out.item.ALACDamage, out.item.SampleRate, time.Now().UTC())
	} else {
		out.staged.alacBroken = ""
		out.staged.alacRepaired = ""
	}
	if err := backend.mkdirAll(filepath.Dir(out.outPath)); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	// Join the asynchronous cover and lyrics fetches right before staging
	// lyrics sidecars and tagging so their network latency stays overlapped
	// with media transfer, decryption, remuxing and integrity verification.
	lyrics, cover := out.lyrics, out.cover
	if out.awaitEnrich != nil {
		waitStart := time.Now()
		enrichWaitSpan := logging.BeginPerfSpan(ctx, d.logger, "enrich_wait")
		var err error
		lyrics, cover, err = out.awaitEnrich(ctx)
		if out.timings != nil {
			out.timings.enrichWait += time.Since(waitStart)
		}
		if err != nil {
			enrichWaitSpan.End("err", err.Error())
			return err
		}
		enrichWaitSpan.End()
	}
	// The sidecars are staged beside their final names now and renamed into
	// place once the track is committed, so a failed attempt never touches the
	// sidecars of a file it was going to replace. Music videos do not carry
	// audio lyrics sidecars or embedded lyrics.
	isVideo := out.staged.isVideo || out.song.IsMusicVideo()
	var sidecars stagedSidecars
	defer sidecars.discard()
	if !isVideo {
		if err := sidecars.stageLyrics(backend, out.outPath, d.cfg.Download.LyricsFiles, lyrics); err != nil {
			return fmt.Errorf("write lyrics file: %w", err)
		}
	} else if len(out.subtitles) > 0 && len(d.cfg.Download.MusicVideoSubtitleFiles) > 0 {
		if err := sidecars.stageSubtitles(backend, out.outPath, d.cfg.Download.MusicVideoSubtitleFiles, out.subtitles); err != nil {
			logging.FromContext(ctx, d.logger).Warn("stage MV subtitle sidecars failed", "error", err)
		}
	}
	embedded := ""
	if !isVideo && d.cfg.Download.EmbedLyrics {
		embedded = lyrics.embedded
	}
	convertToFLAC := out.codec == "alac" && d.cfg.Download.LosslessFormat == config.LosslessFormatFLAC
	alreadyFLAC := out.staged.codec == "flac"
	outCodec := out.codec
	staged := out.staged
	var cleanupFLAC func()
	defer func() {
		if cleanupFLAC != nil {
			cleanupFLAC()
		}
	}()

	if convertToFLAC && !alreadyFLAC {
		set(domain.ItemTagging, "converting to FLAC and writing metadata", nil)
	} else {
		set(domain.ItemTagging, out.labels.tagging, nil)
	}
	stopDiskWatch := d.watchSlowStage(ctx, d.slowThresholds().Disk, domain.WaitDiskSlow, "save", "writing tags and committing to destination storage")
	defer stopDiskWatch()

	var measuredLoudness *trackLoudness
	if d.cfg.Download.ReplayGain != config.ReplayGainOff && isReplayGainStereoCodec(out.codec) {
		if !convertToFLAC || alreadyFLAC {
			rgSpan := logging.BeginPerfSpan(ctx, d.logger, "replaygain_measure", "codec", out.codec)
			l, mErr := backend.measureLoudness(ctx, out.staged, out.codec, out.song.DurationInMillis)
			if mErr != nil {
				rgSpan.End("err", mErr.Error())
				logging.FromContext(ctx, d.logger).Warn("replaygain: measure track loudness failed; skipping tags",
					"item_id", out.item.ID, "adam_id", out.item.AdamID, "codec", out.codec, "error", mErr)
			} else {
				rgSpan.End()
				measuredLoudness = l
				if l != nil {
					out.staged.replayGain = l.toTrackTags()
				}
			}
		}
	}

	tagStart := time.Now()
	out.staged.tagCodec = outCodec
	if convertToFLAC {
		out.staged.tagCodec = "flac"
	}
	out.staged.tagQuality = out.quality
	out.staged.alacDamage = out.item.ALACDamage
	if out.staged.bitDepth == 0 {
		out.staged.bitDepth = out.item.BitDepth
	}
	if out.staged.sampleRate == 0 {
		out.staged.sampleRate = out.item.SampleRate
	}
	if alreadyFLAC {
		tagSpan := logging.BeginPerfSpan(ctx, d.logger, "tag", "codec", "flac")
		coverSkipped, err := backend.tagFLAC(ctx, out.staged, out.song, embedded, cover)
		if err != nil {
			tagSpan.End("err", err.Error())
			return fmt.Errorf("%s: %w", out.labels.tagFailed, err)
		}
		if coverSkipped > 0 {
			d.reportOversizedFLACCover(ctx, out, coverSkipped)
		}
		tagSpan.End()
		outCodec = "flac"
	} else if convertToFLAC {
		transcodeSpan := logging.BeginPerfSpan(ctx, d.logger, "transcode_flac", "codec", "flac")
		if d.decryptLimit != nil {
			releaseCPU, acqErr := acquirePermitSpan(ctx, d.logger, d.decryptLimit, "wait_flac_encode", nil)
			if acqErr != nil {
				transcodeSpan.End("err", acqErr.Error())
				return fmt.Errorf("convert to flac: %w", acqErr)
			}
			var flacRes flacTranscodeResult
			var err error
			staged, flacRes, cleanupFLAC, err = backend.transcodeToFLAC(ctx, out.staged, out.song, embedded, cover, d.cfg.Download.FLACCompressionLevel)
			releaseCPU()
			if err != nil {
				transcodeSpan.End("err", err.Error())
				return fmt.Errorf("convert to flac: %w", err)
			}
			if flacRes.CoverSkippedSize > 0 {
				d.reportOversizedFLACCover(ctx, out, flacRes.CoverSkippedSize)
			}
			if flacRes.Loudness != nil {
				measuredLoudness = flacRes.Loudness
			}
		} else {
			var flacRes flacTranscodeResult
			var err error
			staged, flacRes, cleanupFLAC, err = backend.transcodeToFLAC(ctx, out.staged, out.song, embedded, cover, d.cfg.Download.FLACCompressionLevel)
			if err != nil {
				transcodeSpan.End("err", err.Error())
				return fmt.Errorf("convert to flac: %w", err)
			}
			if flacRes.CoverSkippedSize > 0 {
				d.reportOversizedFLACCover(ctx, out, flacRes.CoverSkippedSize)
			}
			if flacRes.Loudness != nil {
				measuredLoudness = flacRes.Loudness
			}
		}
		transcodeSpan.End()
		outCodec = "flac"
	} else {
		tagSpan := logging.BeginPerfSpan(ctx, d.logger, "tag", "codec", out.codec)
		if err := backend.tag(ctx, out.staged, out.song, embedded, cover); err != nil {
			tagSpan.End("err", err.Error())
			return fmt.Errorf("%s: %w", out.labels.tagFailed, err)
		}
		tagSpan.End()
	}
	if out.timings != nil {
		out.timings.tag += time.Since(tagStart)
	}
	set(domain.ItemTagging, out.labels.tagged, markTagged)
	// Only ever expose a complete, tagged file at outPath (see
	// finalizeToOutput), so handleExistingOutput's "bare existence = done"
	// adoption stays correct even if the process dies mid-move. A file already
	// at outPath is replaced in the same rename.
	staged.codec = outCodec
	staged.quality = out.quality
	staged.bitDepth = out.item.BitDepth
	staged.sampleRate = out.item.SampleRate
	staged.bitrate = out.item.Bitrate
	commitStart := time.Now()
	commitSpan := logging.BeginPerfSpan(ctx, d.logger, "commit", "codec", outCodec)
	size, err := backend.commit(ctx, staged, out.outPath)
	if out.timings != nil {
		out.timings.commit += time.Since(commitStart)
	}
	if err != nil {
		commitSpan.End("err", err.Error())
		return fmt.Errorf("%s: %w", out.labels.commitErr, err)
	}
	commitSpan.End("bytes", size)
	if d.albumRG != nil && !isVideo {
		d.albumRG.recordDownloadedWithLayout(out.outPath, outCodec, out.song.DurationInMillis, measuredLoudness, staged.headFaststart)
	}
	logging.FromContext(ctx, d.logger).Debug("track output committed",
		"item_id", out.item.ID, "adam_id", out.item.AdamID, "codec", outCodec,
		"bytes", size, "alac_repaired", out.item.ALACDamage != nil)
	// Audio is already visible. Finish its associated files even if the
	// job is cancelled immediately after the successful rename.
	if err := sidecars.install(context.WithoutCancel(ctx)); err != nil {
		if isVideo {
			logging.FromContext(ctx, d.logger).Warn("install MV subtitle sidecars failed", "error", err)
		} else {
			return fmt.Errorf("write lyrics file: %w", err)
		}
	}
	stopDiskWatch()
	item := out.item
	item.Status = domain.ItemCompleted
	markSaved(&item.Progress)
	item.Progress.CompleteTransfers()
	item.OutputPath = domain.AbsolutePath(out.outPath)
	item.Codec = outCodec
	item.QualityLabel = firstNonEmpty(out.quality, item.QualityLabel)
	item.FileSize = size
	return nil
}

func (d *Downloader) reportOversizedFLACCover(ctx context.Context, out trackOutput, coverBytes int) {
	msg := fmt.Sprintf("Embedded cover skipped (%0.2f MiB exceeds FLAC's 16 MiB picture block limit); switch embed_cover_format to jpg or lower embed_cover_size to embed artwork", float64(coverBytes)/(1024*1024))
	logging.FromContext(ctx, d.logger).Warn("FLAC embedded cover exceeds 16 MiB block limit; skipping embedded artwork",
		"item_id", out.item.ID, "adam_id", out.item.AdamID, "cover_bytes", coverBytes)
	_ = out.reporter.Event(ctx, domain.Event{
		JobID:   out.job.ID,
		ItemID:  out.item.ID,
		Type:    domain.EventStandaloneCoverFailed,
		Phase:   "embed_cover",
		Message: msg,
		Payload: domain.MarshalEventPayload(*out.item, map[string]any{
			"message":     msg,
			"cover_bytes": coverBytes,
			"limit_bytes": flacMaxMetadataBlockBytes,
		}),
	})
}

// recordALACDamage persists dmg onto out.item (which flows to run_items and the
// library files slot) and emits EventALACRepaired with a complete track snapshot
// payload and a human-readable warning message explaining that only decodability
// was restored.
func (d *Downloader) recordALACDamage(ctx context.Context, out trackOutput, dmg *domain.ALACDamage) {
	if !dmg.HasDamage() {
		return
	}
	cp := dmg.Clone()
	out.item.ALACDamage = cp
	if out.reporter == nil {
		return
	}
	extra := map[string]any{
		"patched_packets":       cp.PatchedPackets,
		"damaged_escape_frames": cp.DamagedEscapeFrames,
	}
	if cp.InvisibleDamagedFrames > 0 {
		extra["invisible_damaged_frames"] = cp.InvisibleDamagedFrames
	}
	if cp.Concealed {
		extra["concealed"] = true
	}
	if len(cp.FrameIndices) > 0 {
		extra["frame_indices"] = cp.FrameIndices
	}
	if cp.SamplesPerFrame > 0 {
		extra["samples_per_frame"] = cp.SamplesPerFrame
	}
	payload := domain.MarshalEventPayload(*out.item, extra)
	_ = out.reporter.Event(ctx, domain.Event{
		JobID:   out.job.ID,
		ItemID:  out.item.ID,
		Type:    domain.EventALACRepaired,
		Phase:   out.codec,
		Message: cp.Summary(out.item.SampleRate),
		Payload: payload,
	})
}

// recordALACRemoteAttempt emits an EventALACRepaired activity log entry right
// before contacting the remote v2 repair endpoint during download so users see
// live progress while the request is in flight.
func (d *Downloader) recordALACRemoteAttempt(ctx context.Context, out trackOutput, dmg *domain.ALACDamage) {
	if out.reporter == nil || dmg == nil {
		return
	}
	extra := map[string]any{
		"remote_stage":          "attempting",
		"damaged_escape_frames": dmg.DamagedEscapeFrames,
	}
	if len(dmg.FrameIndices) > 0 {
		extra["frame_indices"] = dmg.FrameIndices
	}
	if dmg.SamplesPerFrame > 0 {
		extra["samples_per_frame"] = dmg.SamplesPerFrame
	}
	if sr := out.item.SampleRate; sr > 0 {
		extra["sample_rate"] = sr
	} else if out.staged.sampleRate > 0 {
		extra["sample_rate"] = out.staged.sampleRate
	}
	if via := alacrepair.EndpointHost(d.cfg.Download.ALACRepairRemoteURL); via != "" {
		extra["via"] = via
	}
	payload := domain.MarshalEventPayload(*out.item, extra)
	_ = out.reporter.Event(ctx, domain.Event{
		JobID:   out.job.ID,
		ItemID:  out.item.ID,
		Type:    domain.EventALACRepaired,
		Phase:   out.codec,
		Message: "requesting remote lossless ALAC repair",
		Payload: payload,
	})
}

// recordALACRemoteOutcome emits an EventALACRepaired activity log entry when
// download-time remote ALAC repair fails or returns no verified match, before
// local escape-repair fallback records the remaining damage.
func (d *Downloader) recordALACRemoteOutcome(ctx context.Context, out trackOutput, dmg *domain.ALACDamage, outcome alacrepair.RepairOutcome, repairErr error, durMS int64) {
	if out.reporter == nil {
		return
	}
	stage := "no_match"
	msg := "remote ALAC repair returned no verified match"
	isNoMatch := repairErr == nil || errors.Is(repairErr, alacrepair.ErrMissingISRC) || errors.Is(repairErr, errALACRemoteNoMatch)
	if !isNoMatch {
		stage = "failed"
		msg = repairErr.Error()
	}
	extra := map[string]any{
		"remote_stage": stage,
		"duration_ms":  durMS,
	}
	if dmg != nil && dmg.DamagedEscapeFrames > 0 {
		extra["damaged_escape_frames"] = dmg.DamagedEscapeFrames
	}
	if outcome.Status != "" {
		extra["status"] = outcome.Status
	}
	if outcome.Reason != "" {
		extra["reason"] = outcome.Reason
	}
	if repairErr != nil {
		extra["error"] = repairErr.Error()
		if errors.Is(repairErr, alacrepair.ErrMissingISRC) && outcome.Status == "" {
			extra["status"] = "missing_isrc"
		}
	}
	if outcome.RequestID != "" {
		extra["request_id"] = outcome.RequestID
	}
	if via := outcome.EndpointHost; via != "" {
		extra["via"] = via
	} else if via := alacrepair.EndpointHost(d.cfg.Download.ALACRepairRemoteURL); via != "" {
		extra["via"] = via
	}
	if sr := out.item.SampleRate; sr > 0 {
		extra["sample_rate"] = sr
	} else if out.staged.sampleRate > 0 {
		extra["sample_rate"] = out.staged.sampleRate
	}
	payload := domain.MarshalEventPayload(*out.item, extra)
	_ = out.reporter.Event(ctx, domain.Event{
		JobID:   out.job.ID,
		ItemID:  out.item.ID,
		Type:    domain.EventALACRepaired,
		Phase:   out.codec,
		Message: msg,
		Payload: payload,
	})
}

// recordALACRemoteRepaired emits an EventALACRepaired activity log entry when
// remote v2 challenge-response verification restores damaged ALAC escape frames
// losslessly during download (regardless of whether the mark mode keeps or
// clears the persisted damage record).
func (d *Downloader) recordALACRemoteRepaired(ctx context.Context, out trackOutput, dmg *domain.ALACDamage, outcome alacrepair.RepairOutcome, durMS int64) {
	if out.reporter == nil || dmg == nil {
		return
	}
	n := dmg.AffectedFrames()
	if n <= 0 {
		n = outcome.RepairedFrames
	}
	extra := map[string]any{
		"remote_repaired":       true,
		"damaged_escape_frames": n,
		"duration_ms":           durMS,
	}
	if len(dmg.FrameIndices) > 0 {
		extra["frame_indices"] = dmg.FrameIndices
	}
	if dmg.SamplesPerFrame > 0 {
		extra["samples_per_frame"] = dmg.SamplesPerFrame
	}
	if outcome.RequestID != "" {
		extra["request_id"] = outcome.RequestID
	}
	sr := out.item.SampleRate
	if sr <= 0 {
		sr = out.staged.sampleRate
	}
	if sr > 0 {
		extra["sample_rate"] = sr
	}
	payload := domain.MarshalEventPayload(*out.item, extra)
	_ = out.reporter.Event(ctx, domain.Event{
		JobID:   out.job.ID,
		ItemID:  out.item.ID,
		Type:    domain.EventALACRepaired,
		Phase:   out.codec,
		Message: dmg.Summary(sr),
		Payload: payload,
	})
}

// repairALACOutputCollect is the ALAC integrity-repair fallback, run only when
// the flattened file fails the decode check: patch, capture damage, re-verify.
func (d *Downloader) repairALACOutputCollect(ctx context.Context, backend mediaBackend, out trackOutput) (*domain.ALACDamage, error) {
	var captured *domain.ALACDamage
	err := backend.repairALAC(ctx, out.staged, func(dmg *domain.ALACDamage) {
		if dmg.HasDamage() {
			captured = dmg.Clone()
		}
	})
	if err != nil {
		return nil, err
	}
	if err := d.verifyStaged(ctx, backend, out); err != nil {
		return nil, fmt.Errorf("integrity check failed after alac repair: %w", err)
	}
	return captured, nil
}

// verifyStaged runs pure-Go structural and bitstream integrity checks on the
// staged file.
func (d *Downloader) verifyStaged(ctx context.Context, backend mediaBackend, out trackOutput) error {
	return backend.verify(ctx, out.staged)
}

// writeFileAtomic writes data to path through a temp file in the same
// directory and a rename, so a crash, kill or full disk never leaves a
// truncated file at path. Standalone covers depend on this: an existing cover
// is never fetched again. The file ends up 0644 like every other output.
func writeFileAtomic(ctx context.Context, path string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	install, discard, err := stageFileAtomic(path, data)
	if err != nil {
		return err
	}
	if err := install(ctx); err != nil {
		discard()
		return err
	}
	return nil
}

// stageFileAtomic writes data to a temp file in path's directory, flushed and
// 0644, and returns the rename that puts it at path and the removal of the temp
// file. Until install runs, path is untouched, so a file already there is
// replaced in one step or not at all.
func stageFileAtomic(path string, data []byte) (install func(context.Context) error, discard func(), err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), stagingPattern(path))
	if err != nil {
		return nil, nil, err
	}
	tmpPath := tmp.Name()
	_, writeErr := tmp.Write(data)
	if writeErr == nil {
		writeErr = tmp.Chmod(0o644)
	}
	if writeErr == nil {
		writeErr = tmp.Sync()
	}
	if closeErr := tmp.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = os.Remove(tmpPath)
		return nil, nil, writeErr
	}
	return func(ctx context.Context) error { return replaceFile(ctx, tmpPath, path) }, func() { _ = os.Remove(tmpPath) }, nil
}

// stagedSidecars are the lyrics sidecars of one track, written to temp files
// next to their final names until the track itself is committed.
type stagedSidecars struct {
	installs []func(context.Context) error
	discards []func()
}

func (s *stagedSidecars) stageLyrics(backend mediaBackend, path string, formats []string, lyrics trackLyrics) error {
	for _, format := range formats {
		if text := lyrics.sidecar(format); text != "" {
			if err := s.stage(backend, lyricsSidecarPath(path, format), []byte(text)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *stagedSidecars) stageSubtitles(backend mediaBackend, path string, formats []string, tracks []subtitles.Track) error {
	for _, b := range mvSubtitleSidecarBlobs(path, tracks, formats) {
		if err := s.stage(backend, b.path, b.data); err != nil {
			return err
		}
	}
	return nil
}

// stage writes data to a temp file beside path through backend.stageFile.
func (s *stagedSidecars) stage(backend mediaBackend, path string, data []byte) error {
	install, discard, err := backend.stageFile(path, data)
	if err != nil {
		return err
	}
	s.installs = append(s.installs, install)
	s.discards = append(s.discards, discard)
	return nil
}

// After the first sidecar becomes visible, finish the set. A late
// cancellation must not leave new LRC and old TTML for the same track.
func (s *stagedSidecars) install(ctx context.Context) error {
	for i, install := range s.installs {
		if err := install(ctx); err != nil {
			return err
		}
		if i == 0 {
			ctx = context.WithoutCancel(ctx)
		}
	}
	return nil
}

// discard removes the temp files that were not renamed. It is safe after
// install: a renamed file's temp name is gone.
func (s *stagedSidecars) discard() {
	for _, discard := range s.discards {
		discard()
	}
}

// outputFileSize returns the size in bytes of the finished output file, or 0
// when it cannot be stat'd (the caller treats 0 as "unknown" and omits it from
// the item's JSON), so a stat hiccup never fails an otherwise-complete download.
func outputFileSize(path string) int64 {
	size, _ := statDiskOutput(path)
	return size
}

// partSuffix marks an output file that is still being written/tagged. The
// finalize step renames it onto the bare outPath only after metadata is in,
// so existence at the final path always implies a complete, tagged file.
const partSuffix = ".part"

// maxStagingNameLen bounds a staging filename. 255 bytes is the per-component
// limit on every filesystem the downloads root realistically lives on (ext4,
// btrfs, xfs, APFS, and the Synology ext4/btrfs volumes this is deployed to).
const maxStagingNameLen = 255

// finalizeToOutput moves the finished, tagged file at src (staged on temp
// storage) to its final path dst. When src and dst share a filesystem this is a
// cheap atomic rename; when they don't (e.g. temp on SSD/C:, downloads on
// HDD/D:), os.Rename fails with a cross-device error (EXDEV on Unix,
// ERROR_NOT_SAME_DEVICE on Windows) and it falls back to copying through a
// dst-side .part file that is then renamed into place. Either way dst only ever
// appears as a complete file, so handleExistingOutput's "bare existence = done"
// skip stays correct even if the process dies mid-move. On the copy path src is
// left in place for the caller's temp cleanup to remove.
//
// The finished file is forced to 0644 either way: staging goes through
// os.CreateTemp (0600), so without this the download could inherit an
// owner-only mode instead of the world-readable one the direct-write path used.
func finalizeToOutput(src, dst string) error {
	return finalizeToOutputWithLimit(src, dst, nil)
}

func finalizeToOutputWithLimit(src, dst string, commitLimit *limits.Semaphore) error {
	return finalizeToOutputWithContext(context.Background(), src, dst, commitLimit)
}

func finalizeToOutputWithContext(ctx context.Context, src, dst string, commitLimit *limits.Semaphore) error {
	_, err := commitToOutput(ctx, src, dst, commitLimit, nil, nil)
	return err
}

func finalizeToOutputWithRename(src, dst string, commitLimit *limits.Semaphore, rename func(string, string) error) error {
	_, err := finalizeToOutputWithRenameSize(src, dst, commitLimit, rename)
	return err
}

func finalizeToOutputWithRenameSize(src, dst string, commitLimit *limits.Semaphore, rename func(string, string) error) (int64, error) {
	return commitToOutput(context.Background(), src, dst, commitLimit, rename, nil)
}

type commitFileOps struct {
	chmodFile func(*os.File, os.FileMode) error
	chmodPath func(string, os.FileMode) error
	syncFile  func(*os.File) error
}

func (o commitFileOps) fchmod(f *os.File, mode os.FileMode) error {
	if o.chmodFile != nil {
		return o.chmodFile(f, mode)
	}
	return f.Chmod(mode)
}

func (o commitFileOps) chmod(path string, mode os.FileMode) error {
	if o.chmodPath != nil {
		return o.chmodPath(path, mode)
	}
	return os.Chmod(path, mode)
}

func (o commitFileOps) sync(f *os.File) error {
	if o.syncFile != nil {
		return o.syncFile(f)
	}
	return f.Sync()
}

// prepareStagedFileForRename sets mode 0644 (best-effort, ignoring non-fatal
// filesystem chmod rejections on SMB/exFAT/FAT mounts) and fsyncs src before
// same-FS rename so dst is never exposed un-fsynced or at 0600 and no
// post-rename chmod can fail after dst is already committed.
func prepareStagedFileForRename(src string, ops commitFileOps) error {
	f, err := os.OpenFile(src, os.O_RDWR, 0)
	if err != nil {
		// Fall back to read-only open (e.g. non-regular test sources like
		// /dev/stdin or read-only files); skip sync/chmod on non-regular
		// files so EXDEV fallback paths keep working.
		ro, roErr := os.Open(src)
		if roErr != nil {
			return err
		}
		defer ro.Close()
		info, statErr := ro.Stat()
		if statErr != nil || !info.Mode().IsRegular() {
			return nil
		}
		if ops.fchmod(ro, 0o644) != nil {
			_ = ops.chmod(src, 0o644)
		}
		return ops.sync(ro)
	}
	info, statErr := f.Stat()
	if statErr != nil {
		_ = f.Close()
		return statErr
	}
	if !info.Mode().IsRegular() {
		return f.Close()
	}
	if ops.fchmod(f, 0o644) != nil {
		_ = ops.chmod(src, 0o644)
	}
	syncErr := ops.sync(f)
	closeErr := f.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func commitToOutput(ctx context.Context, src, dst string, commitLimit *limits.Semaphore, rename func(string, string) error, pressure *diskPressure) (int64, error) {
	return commitToOutputWithOps(ctx, src, dst, commitLimit, rename, pressure, commitFileOps{})
}

func commitToOutputWithOps(ctx context.Context, src, dst string, commitLimit *limits.Semaphore, rename func(string, string) error, pressure *diskPressure, ops commitFileOps) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	start := time.Now()
	var wait time.Duration
	recordCommit := false
	if pressure != nil {
		defer func() {
			if recordCommit {
				pressure.commit(wait, time.Since(start)-wait)
			}
		}()
	}
	if err := prepareStagedFileForRename(src, ops); err != nil {
		return -1, err
	}
	// Recheck cancellation after sync and before each OS attempt. Once a
	// rename succeeds the file is visible and the commit must stand.
	if err := renameReplaceWith(ctx, src, dst, rename); err != nil {
		if !isCrossDeviceRenameError(err) {
			return -1, err
		}
		if commitLimit != nil {
			queued := time.Now()
			release, acqErr := commitLimit.Acquire(ctx)
			if acqErr != nil {
				return -1, acqErr
			}
			wait = time.Since(queued)
			defer release()
		}
		if err := ctx.Err(); err != nil {
			return -1, err
		}
		recordCommit = true
		written, _, err := copyIntoPlaceWithSizeOps(ctx, src, dst, ops)
		if err != nil {
			return -1, err
		}
		return written, nil
	}
	recordCommit = true
	return -1, nil
}

// copyIntoPlace materialises src at dst across a filesystem boundary: copy to a
// dst-side staging file, flush, then atomically rename into place. dst never
// appears as a partial file. src is left for the caller to remove.
//
// The staging name is unique per call ("<name>.<n>.part") rather than the bare
// dst+".part". The staging path is derived from the destination, so with a fixed
// name any two writers aiming at the same output share one staging file: they
// truncate and interleave into it, and whichever renames second hits ENOENT
// after the first has already renamed the shared file away. Two writers can
// legitimately want the same output — the same track reached through an album
// job and through a playlist job is the ordinary case. processOutputLocks
// serialises them inside one process, but nothing does across processes, and
// the lock is an optimisation of scheduling rather than a property of the file
// layout. A per-call name makes "a staging file belongs to exactly one writer"
// true of the naming itself.
func copyIntoPlace(src, dst string) error {
	_, _, err := copyIntoPlaceWithSize(src, dst)
	return err
}

func copyIntoPlaceWithSize(src, dst string) (written int64, chmodDone bool, err error) {
	return copyIntoPlaceWithSizeOps(context.Background(), src, dst, commitFileOps{})
}

func copyIntoPlaceWithSizeOps(ctx context.Context, src, dst string, ops commitFileOps) (written int64, chmodDone bool, err error) {
	staging, err := os.CreateTemp(filepath.Dir(dst), stagingPattern(dst))
	if err != nil {
		return 0, false, err
	}
	partPath := staging.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(partPath)
		}
	}()
	written, chmodDone, err = copyFileToHandleOps(src, staging, ops)
	if err != nil {
		return 0, false, err
	}
	if !chmodDone {
		// Best-effort path chmod BEFORE rename so non-POSIX mounts (SMB/exFAT/FAT)
		// never fail after dst is already committed.
		chmodDone = ops.chmod(partPath, 0o644) == nil
	}
	if err := replaceFile(ctx, partPath, dst); err != nil {
		return 0, false, err
	}
	return written, chmodDone, nil
}

// stagingPattern builds the os.CreateTemp pattern for dst's staging file:
// "<name>.*<partSuffix>", keeping the output's own name so an orphan left by a
// hard kill says which track it belongs to.
//
// <name> is trimmed — on a rune boundary, because APFS rejects filenames that
// are not valid UTF-8 — when the uniquifier would push the staging name past
// maxStagingNameLen. Without the trim, adding 11 bytes to a name that only just
// fits would fail the download at the very last step, after the bytes are
// fetched, decrypted, remuxed and tagged. The old dst+".part" had the same cliff
// 11 bytes further out; this moves it out of reach instead of closer.
func stagingPattern(dst string) string {
	return stagingPrefix(dst) + "*" + partSuffix
}

func stagingPrefix(dst string) string {
	name := filepath.Base(dst)
	// os.CreateTemp substitutes a 10-digit uniquifier for the "*".
	const overhead = len(".") + 10 + len(partSuffix)
	if budget := maxStagingNameLen - overhead; len(name) > budget {
		name = pathformat.TrimBytes(name, budget)
	}
	return name + "."
}

// isStagedPart reports whether name is a copyIntoPlace staging file for the
// output file outName, i.e. "<outName>.<digits><partSuffix>". Requiring the
// uniquifier to be the digit run os.CreateTemp produces keeps the sweep in
// cleanupFailedOutput from matching a different track whose own title happens to
// begin with outName.
func isStagedPart(name, outName string) bool {
	middle, ok := strings.CutPrefix(name, outName+".")
	if !ok {
		return false
	}
	middle, ok = strings.CutSuffix(middle, partSuffix)
	if !ok || middle == "" {
		return false
	}
	return strings.IndexFunc(middle, func(r rune) bool { return r < '0' || r > '9' }) < 0
}

func copyFileToHandleOps(src string, out *os.File, ops commitFileOps) (written int64, chmodDone bool, err error) {
	in, err := os.Open(src)
	if err != nil {
		_ = out.Close()
		return 0, false, err
	}
	defer in.Close()
	written, err = io.Copy(out, in)
	if err != nil {
		_ = out.Close()
		return 0, false, err
	}
	// Apply 0644 on the open handle (fchmod on Unix) before Sync+Close so
	// cross-volume/SMB commits avoid path-based chmod reopen roundtrips.
	chmodDone = ops.fchmod(out, 0o644) == nil
	if err := ops.sync(out); err != nil {
		_ = out.Close()
		return 0, false, err
	}
	fadviseDontNeed(in)
	fadviseDontNeed(out)
	if err := out.Close(); err != nil {
		return 0, false, err
	}
	return written, chmodDone, nil
}

// cleanupFailedOutput removes what a failed attempt left in flight: the staging
// files of outPath and of its lyrics sidecars. It never removes outPath or a
// sidecar itself: an output reaches its path only whole (finalizeToOutput), so a
// failed attempt has nothing there to clean up, and a file it was going to
// replace must stay as it was.
func cleanupFailedOutput(outPath string) {
	removeStagedParts(outPath)
}

// removeStagedParts drops the staging files for outPath and for its lyrics
// sidecars (the sidecar temp files carry the same "<name>.<digits>.part" shape).
// copyIntoPlace removes its own staging file on every error return, so a
// survivor means the process was killed mid-copy — but that survivor sits in the
// user's music library, so the retry/force paths sweep it.
//
// Both shapes are swept: the pre-uniquified outPath+".part" (an orphan from a
// build before the staging name carried a uniquifier — the deployed instance may
// have some) and the per-call "<name>.<digits>.part".
//
// Scanning the directory rather than globbing is deliberate: safeName does not
// strip "[" or "]", so a track like "Song [Live]" would make filepath.Glob read
// the brackets as a character class and match some *other* track's staging file.
//
// Every caller holds outPath's processOutputLocks entry for the whole download,
// so nothing else in this process has a staging file for this output in flight;
// a match is this writer's own or an orphan. isStagedPart anchors on the full
// output name, so a concurrent download of a different track in the same album
// directory is never matched.
//
// Known gap: an output name long enough for stagingPrefix to trim leaves an
// orphan this sweep will not match, because the on-disk prefix is shorter than
// the name checked here. It is a leftover file, not a correctness problem, and
// the alternative — matching on the trimmed prefix — would let two tracks
// sharing a ~240-byte title prefix delete each other's staging files.
// removeStagedFileParts drops crash-leftover staging files for outPath itself
// (leaving lyrics sidecar staging files untouched).
func removeStagedFileParts(outPath string) {
	removeStagedFilePartsBatch([]string{outPath})
}

// removeStagedFilePartsBatch drops crash-leftover "<name>.<digits>.part" and
// legacy "<name>.part" files for every path in paths while calling os.ReadDir
// at most once per unique parent directory. Callers MUST hold
// processOutputLocks for every path in paths so live staging files of
// concurrent writers are never swept.
func removeStagedFilePartsBatch(paths []string) {
	if len(paths) == 0 {
		return
	}
	byDir := make(map[string][]string)
	for _, outPath := range paths {
		if outPath == "" {
			continue
		}
		_ = os.Remove(outPath + partSuffix)
		dir := filepath.Dir(outPath)
		byDir[dir] = append(byDir[dir], filepath.Base(outPath))
	}
	for dir, owners := range byDir {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if !strings.HasSuffix(name, partSuffix) {
				continue
			}
			for _, owner := range owners {
				if isStagedPart(name, owner) {
					_ = os.Remove(filepath.Join(dir, name))
					break
				}
			}
		}
	}
}

func removeStagedParts(outPath string) {
	_ = os.Remove(outPath + partSuffix)
	dir := filepath.Dir(outPath)
	owners := []string{
		filepath.Base(outPath),
		filepath.Base(lyricsSidecarPath(outPath, "lrc")),
		filepath.Base(lyricsSidecarPath(outPath, "ttml")),
		filepath.Base(lyricsSidecarPath(outPath, "srt")),
		filepath.Base(lyricsSidecarPath(outPath, "vtt")),
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		for _, owner := range owners {
			if isStagedPart(entry.Name(), owner) {
				_ = os.Remove(filepath.Join(dir, entry.Name()))
				break
			}
		}
	}
}

func detachedCleanupCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		return context.WithTimeout(context.Background(), terminalWriteTimeout)
	}
	if ctx.Err() != nil {
		return context.WithTimeout(context.WithoutCancel(ctx), terminalWriteTimeout)
	}
	return ctx, func() {}
}

func snapshotSupersededFile(path string) os.FileInfo {
	if path == "" {
		return nil
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil
	}
	return info
}

func sameSupersededFile(expected, cur os.FileInfo) bool {
	return expected != nil && cur != nil &&
		os.SameFile(expected, cur) &&
		expected.Size() == cur.Size() &&
		expected.ModTime().Equal(cur.ModTime())
}

// removeSupersededOutputPath safely removes an old file superseded by a
// cross-extension replacement (for example .m4a -> .flac on Reset) along with
// its crash-leftover .part staging files.
//
// It acquires processOutputLocks on both oldPath and newPath in canonical
// lexicographic order so it can never AB-BA deadlock with concurrent two-path
// operations (such as MigrateALACToFLAC or reverse cross-extension resets),
// re-verifies that newPath still exists, does not alias oldPath, and oldPath
// still matches expectedOld captured before committing newPath; only then does
// it delete oldPath and sweep its staged .part files while holding oldPath's
// output lock (honoring removeStagedFilePartsBatch's invariant and preserving
// any concurrently-written replacement at oldPath).
func removeSupersededOutputPath(ctx context.Context, oldPath string, expectedOld os.FileInfo, newPath string) error {
	if oldPath == "" || newPath == "" || expectedOld == nil {
		return nil
	}
	oldKey, err := canonicalOutputPath(oldPath)
	if err != nil {
		return err
	}
	newKey, err := canonicalOutputPath(newPath)
	if err != nil {
		return err
	}
	if oldKey == newKey {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	firstPath, secondPath := oldPath, newPath
	if newKey < oldKey {
		firstPath, secondPath = newPath, oldPath
	}
	releaseFirst, err := processOutputLocks.acquireContext(ctx, firstPath)
	if err != nil {
		return err
	}
	defer releaseFirst()
	releaseSecond, err := processOutputLocks.acquireContext(ctx, secondPath)
	if err != nil {
		return err
	}
	defer releaseSecond()

	newInfo, newErr := os.Lstat(newPath)
	if newErr != nil {
		return nil
	}
	oldInfo, oldErr := os.Lstat(oldPath)
	if oldErr != nil {
		return nil
	}
	if os.SameFile(oldInfo, newInfo) {
		return nil
	}
	if !sameSupersededFile(expectedOld, oldInfo) {
		return nil
	}
	_ = os.Remove(oldPath)
	removeStagedFileParts(oldPath)
	return nil
}

// finishSupersededOutput handles removal of a superseded file path after a
// cross-extension replacement commits newPath. Record runs defer removal until
// SlotDone commits the new path in amdl.db; standalone non-record runs release
// any held output lease and remove oldPath under canonical sorted output locks.
func (r *trackRun) finishSupersededOutput(ctx context.Context, oldPath string, expectedOld os.FileInfo, newPath string) {
	if oldPath == "" || expectedOld == nil || r.d.cfg.Simulate.Enabled {
		return
	}
	if r.slot != nil {
		r.replaceOldPath = oldPath
		r.replaceOldInfo = expectedOld
		return
	}
	r.output.release()
	cleanupCtx, cancel := detachedCleanupCtx(ctx)
	defer cancel()
	_ = removeSupersededOutputPath(cleanupCtx, oldPath, expectedOld, newPath)
}

// cleanupSupersededOutput removes a deferred superseded old path once SlotDone
// has committed newPath to amdl.db.
func (r *trackRun) cleanupSupersededOutput(ctx context.Context, newPath string) {
	if r.replaceOldPath == "" {
		return
	}
	oldPath := r.replaceOldPath
	expectedOld := r.replaceOldInfo
	r.replaceOldPath = ""
	r.replaceOldInfo = nil
	r.output.release()
	cleanupCtx, cancel := detachedCleanupCtx(ctx)
	defer cancel()
	_ = removeSupersededOutputPath(cleanupCtx, oldPath, expectedOld, newPath)
}
