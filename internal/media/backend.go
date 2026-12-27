package media

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"amdl/internal/alacrepair"
	"amdl/internal/applemusic"
	"amdl/internal/config"
	"amdl/internal/domain"
	"amdl/internal/limits"
	"amdl/internal/logging"
	"amdl/internal/wrapper"

	amcore "github.com/SyngUp/amcore-hiro-go"
	amclassic "github.com/SyngUp/amcore-hiro-go/classic"
	ammp4 "github.com/SyngUp/amcore-hiro-go/mp4"
)

const defaultEstimatedBitrate = 256000

// mediaBackend is every piece of I/O one track performs: network transfers,
// the wrapper and the disk. The track pipeline (trackRun and the stage
// functions it calls) owns every status, message, progress band, permit, retry
// and event, and reaches the outside world only through this interface. So the
// real backend and the simulated one (simulate mode) walk the same lifecycle by
// construction.
type mediaBackend interface {
	// coverArt fetches the embedded cover, trying urls in order.
	coverArt(ctx context.Context, urls []string, format, size string) ([]byte, error)
	// lyrics fetches the raw TTML document for a song.
	lyrics(ctx context.Context, songID string, opts wrapper.LyricsRequestOptions) (string, error)
	// lyricsPlain fetches plain/line lyrics directly when Apple reported
	// hasLyrics=true and hasTimeSyncedLyrics=false, skipping /syllable-lyrics.
	lyricsPlain(ctx context.Context, songID, language string) (string, error)

	// fetch transfers one codec's still-encrypted media.
	fetch(ctx context.Context, req fetchRequest, progress transferProgress) (encryptedMedia, error)
	// discardCheckpoint drops owner's resumable transfer for outPath that is
	// no longer needed: the output exists, or its slot is done or given up.
	discardCheckpoint(owner, outPath string)
	// discardOutput removes the staging files an earlier attempt left for
	// outPath and its lyrics sidecars, before a replacing download and after
	// a failed attempt. It never removes outPath or a sidecar: the file a
	// download replaces stays until the new copy is committed over it.
	discardOutput(outPath string)
	// statOutput reports whether a finished track is at outPath, and its size.
	// A file there is complete (finalizeToOutput), so a track run may adopt
	// it (handleExistingOutput).
	statOutput(outPath string) (size int64, ok bool)
	// outputInfo reads the container-level codec and quality metadata of the
	// finished track at outPath using headers only.
	outputInfo(outPath string) adoptedAudioInfo

	// stage creates the scratch file a codec attempt flattens, verifies and
	// tags before it is committed; cleanup removes whatever is left of it.
	stage(media encryptedMedia) (staged stagedFile, cleanup func(), err error)
	// prefetchKeys fetches the decryption keys of an enhanced codec's stream
	// while its media downloads, behind the stream selections still waiting
	// for the wrapper (wrapper.Client.PrefetchKeys). warmed reports whether the
	// backend actually cached the keys so prepareKeys will not block.
	prefetchKeys(ctx context.Context, songID string, keys []string) (warmed bool, err error)
	// prepareKeys returns once the stream's keys are fetched, joining a fetch
	// already in flight: the decrypt phase needs them now.
	prepareKeys(ctx context.Context, songID string, keys []string) error
	// decrypt decrypts req's input into the staged file, remuxing it into a
	// progressive MP4 on the way.
	decrypt(ctx context.Context, req decryptRequest, hooks decryptHooks) error
	// verify runs pure-Go structural and bitstream integrity checks on the
	// staged file; nil means it passed.
	verify(ctx context.Context, staged stagedFile) error
	// sampleRate reads the sample rate in Hz the staged file declares, for an
	// item whose manifest named none.
	sampleRate(staged stagedFile) (int, error)
	// repairALAC patches malformed ALAC packet terminators and dirty escape
	// frame tails in the staged file in place. damaged is called with the
	// summary before the file is rewritten.
	repairALAC(ctx context.Context, staged stagedFile, damaged func(*domain.ALACDamage)) error
	mkdirAll(dir string) error
	// writeFile writes a standalone cover atomically.
	writeFile(ctx context.Context, path string, data []byte) error
	// downloadMotionCover fetches one animated-cover HLS master playlist's
	// selected rendition and commits the resulting MP4 atomically to path.
	downloadMotionCover(ctx context.Context, masterURL, path, quality string) error
	// stageFile writes a sidecar to a temp file beside path. install renames it
	// onto path, replacing a file there; discard removes it unrenamed. path is
	// untouched until install.
	stageFile(path string, data []byte) (install func(context.Context) error, discard func(), err error)
	// tag writes metadata, lyrics and cover art into the staged file.
	tag(ctx context.Context, staged stagedFile, song applemusic.Song, lyrics string, cover []byte) error
	// tagFLAC writes Vorbis Comment and optional PICTURE metadata into a staged
	// native FLAC file (in-place inside its pre-reserved head slot when it fits,
	// or via zero-reencode streaming copy fallback). Returns coverSkippedSize > 0
	// when embedded cover exceeded FLAC's 16 MiB metadata block ceiling.
	tagFLAC(ctx context.Context, staged stagedFile, song applemusic.Song, lyrics string, cover []byte) (int, error)
	// transcodeToFLAC losslessly converts a verified staged ALAC file into a
	// tagged native FLAC staging file (with Vorbis Comment, optional picture
	// block, and 16 KiB padding) and returns a cleanup callback for the new
	// staging file.
	transcodeToFLAC(ctx context.Context, staged stagedFile, song applemusic.Song, lyrics string, cover []byte, compressionLevel int) (stagedFile, flacTranscodeResult, func(), error)
	// commit moves the staged file to outPath and returns its final size; see
	// finalizeToOutput for why this is the only way a track reaches outPath.
	commit(ctx context.Context, staged stagedFile, outPath string) (int64, error)
	// rewriteLyrics replaces the embedded lyrics of the finished track at
	// path, keeping every other tag. Regular faststart files whose updated moov
	// fits in the head [moov][free] slot are overwritten in place via a single
	// WriteAt with error rollback; overflows, symlinks, and tail-moov files
	// stream into a staging file and rename atomically over path.
	// changed is true only when the embedded tag was actually written.
	rewriteLyrics(ctx context.Context, path, lyrics string) (changed bool, err error)
	// measureLoudness computes ReplayGain track loudness for a staged stereo
	// file (using inline PCM analysis when already captured, pure-Go ALAC PCM
	// decoding for ALAC M4A, or Apple ludt metadata for lossy stereo).
	measureLoudness(ctx context.Context, staged stagedFile, codec string, durationMS int) (*trackLoudness, error)
	// patchReplayGain upserts ReplayGain tags in place into a committed FLAC
	// or M4A track (zero audio copies when head padding fits).
	patchReplayGain(ctx context.Context, path string, rg replayGainTags) error
}

// backend picks the media backend for this Downloader's effective config.
func (d *Downloader) backend() mediaBackend {
	if d.cfg.Simulate.Enabled {
		return simulatedMedia{cfg: d.cfg, outputs: d.simulatedOutputs}
	}
	return realMedia{d: d}
}

// headReserveSpec carries lightweight, immutable track hints used to size the
// progressive muxer's leading free-box slot before opening the staged M4A.
type headReserveSpec struct {
	durationMS int
	hasLyrics  bool
	coverURLs  []string
}

type fetchRequest struct {
	codec string
	uri   string
	// owner and outPath own and key the Enhanced HLS checkpoint
	// (resumeOwner).
	owner   string
	outPath string
	// estimatedBytes is the size the manifest's bandwidth predicts for the
	// track. Only the simulated transfer uses it.
	estimatedBytes int64
	// songID, keys and keyWait optionally enable overlapped live decryption
	// while the Enhanced HLS checkpoint streams to disk.
	songID  string
	keys    []string
	keyWait *keyPrefetch
	reserve headReserveSpec
	classic *classicMediaInfo
}

// encryptedMedia is one codec attempt's still-encrypted track, held by the
// fetch phase for the decrypt phase so a decrypt retry never re-downloads.
type encryptedMedia struct {
	// codec names the stream codec (e.g. "alac", "aac", "ec3") so stage() can
	// pick the native temp container extension (.flac vs .m4a).
	codec string
	// raw holds the whole encrypted AAC-LC track. One immutable copy allows
	// decrypt retries without another CDN request.
	raw []byte
	// rawPath is the Enhanced HLS checkpoint: the encrypted bytes stay on disk
	// so a whole Hi-Res track is never pinned in memory across the decrypt
	// phase, and a decrypt retry re-reads them without re-fetching.
	rawPath string
	// size includes the resumed checkpoint prefix or the simulated payload.
	size int64
	// transferredBytes is the number of bytes actually transferred over the
	// network during this fetch attempt (excluding previously resumed bytes).
	transferredBytes int64
	// live holds an optional background decrypt+mux session started while
	// rawPath was downloading. Claimed at most once by downloadEnhancedCodec
	// on its first attempt; retries fall back cleanly to rawPath.
	live *liveDecryptSession
	// releaseInFlight owns the global media-backpressure permit acquired just
	// before the transfer. remuxed can return the permit early on a fast
	// sink. suspendNetWait pauses disk-pressure accounting while the track
	// waits on external network enrichment or FairPlay keys. releaseInFlight
	// always closes the post-download accounting.
	remuxed         func()
	suspendNetWait  func() func()
	releaseInFlight func()
}

func (m encryptedMedia) pauseNetWait() func() {
	if m.suspendNetWait != nil {
		return m.suspendNetWait()
	}
	return func() {}
}

func (m encryptedMedia) takeLiveDecrypt() *liveDecryptSession {
	if m.live != nil && m.live.claim() {
		return m.live
	}
	return nil
}

// open returns a reader over the encrypted bytes and their size.
func (m encryptedMedia) open() (io.Reader, int64, func(), error) {
	if m.rawPath != "" {
		f, err := os.Open(m.rawPath)
		if err != nil {
			return nil, 0, nil, err
		}
		var size int64
		if fi, statErr := f.Stat(); statErr == nil {
			size = fi.Size()
		}
		return f, size, func() { _ = f.Close() }, nil
	}
	if m.raw != nil {
		return bytes.NewReader(m.raw), int64(len(m.raw)), func() {}, nil
	}
	return bytes.NewReader(nil), m.size, func() {}, nil
}

func (m encryptedMedia) release() {
	if m.releaseInFlight != nil {
		m.releaseInFlight()
	}
}

// estimatedMediaBytes is the size a stream of bandwidth bits per second has
// over the track's duration, with 256 kbps and 3.5 minutes standing in for
// unknown values.
func estimatedMediaBytes(durationMS, bandwidth int) int64 {
	seconds := float64(durationMS) / 1000
	if seconds <= 0 {
		seconds = 210
	}
	if bandwidth <= 0 {
		bandwidth = defaultEstimatedBitrate
	}
	return int64(float64(bandwidth) / 8 * seconds)
}

// stagedFile is the flattened track on temp storage between decrypt and
// commit.
type stagedFile struct {
	path string
	// size is the simulated file size; the real backend stats the result.
	size int64
	// codec and quality metadata are recorded on simulated commits so a later
	// adoption preserves the exact quality without re-selecting the manifest.
	codec      string
	quality    string
	bitDepth   int
	sampleRate int
	bitrate    int
	// inlineCheck carries the inline bitstream verification (and ALAC
	// terminator repair when applicable) produced during pure-Go progressive
	// muxing.
	inlineCheck *inlineAudioCheck
	// headFaststart records whether progressive muxing placed moov at head
	// with faststart padding so post-commit album ReplayGain patching can
	// skip redundant ProbeFaststart file opens.
	headFaststart bool
	// appleLoudness carries ISO/IEC 14496-12 ludt metadata parsed from the
	// init segment during progressive decrypt.
	appleLoudness *ammp4.Loudness
	// pcmLoudness carries exact ITU-R BS.1770-4 loudness captured inline
	// during progressive ALAC-to-FLAC encoding.
	pcmLoudness *trackLoudness
	// replayGain holds formatted ReplayGain 2.0 tags to embed during tag/tagFLAC.
	replayGain replayGainTags
	// alacBroken holds the formatted AlacBroken / ALACBROKEN diagnostic tag
	// when upstream Apple Music ALAC damage was detected on this track.
	alacBroken string
	// alacRepaired holds the formatted AlacRepaired / ALACREPAIRED tag when
	// remote lossless repair succeeded and alac_repair_remote_mark == "repaired".
	alacRepaired string
	// tagCodec, tagQuality, and alacDamage carry runtime audio metadata into
	// tags-stage processing rules without interfering with staged.codec checks.
	tagCodec   string
	tagQuality string
	alacDamage *domain.ALACDamage
	// maxFreePadding bounds excess head-slot free padding during MP4 tagging
	// (used for Classic .m4p downloads whose upstream 512 KiB leading free box
	// would otherwise bloat small-cover tracks and cause Mutagen to shift mdat).
	maxFreePadding int
	// isVideo marks a Classic .m4v music-video staged file.
	isVideo bool
}

type decryptRequest struct {
	codec  string
	songID string
	input  io.Reader
	// size is the byte count of input, or 0 when unknown.
	size   int64
	staged stagedFile
	// keys are the enhanced codec's FairPlay key URIs.
	keys    []string
	reserve headReserveSpec
	classic *classicMediaInfo
}

// decryptHooks let the pipeline publish the decrypt stage's transitions at
// the moments they really happen.
type decryptHooks struct {
	// ready runs once the key material is in hand: the decrypt session is open
	// (enhanced) or the license is parsed (AAC-LC).
	ready func()
	// progress reports the fraction of the encrypted input consumed. AAC-LC
	// decrypts in one opaque pass and never calls it.
	progress func(float64)
	// afterInput runs once the decrypted stream has been handed to the remuxer
	// in full, while the remuxer is still writing its trailer.
	afterInput func()
	// inlineChecked, when set, receives the inline bitstream verification and
	// optional ALAC repair result produced by the pure-Go progressive muxer.
	inlineChecked func(inlineAudioCheck)
	// outputCodec, when set, receives the container codec written by progressive
	// decrypt (for example "flac" when ALAC was streamed directly to native FLAC).
	outputCodec func(string)
	// sampleRate, when set, receives the container sample rate in Hz already
	// discovered during progressive decrypt so finalize avoids reopening staged.
	sampleRate func(int)
	// headFaststart, when set, reports whether progressive M4A muxing wrote a
	// head-placed faststart moov slot.
	headFaststart func(bool)
	// loudness, when set, receives parsed Apple ludt metadata and/or inline PCM
	// BS.1770-4 loudness captured during progressive decrypt/FLAC encoding.
	loudness func(*ammp4.Loudness, *trackLoudness)
}

// realMedia is the production backend.
type realMedia struct{ d *Downloader }

func (m realMedia) cfg() config.Config { return m.d.cfg }

func (m realMedia) coverArt(ctx context.Context, urls []string, format, size string) ([]byte, error) {
	return m.d.fetchCover(ctx, urls, format, size)
}

// lyrics answers the word-timed request in process when it can. Apple's
// syllable-lyrics answer is the document wrapper-lite returns for syllable=1,
// or the plain text it returns for the syllable=0 retry, so that retry
// (fetchLyricsDocument) only follows a wrapper 404 and always goes to the
// wrapper.
func (m realMedia) accountCtx(ctx context.Context) context.Context {
	return amcore.WithRegion(ctx, m.d.storefront)
}

func (m realMedia) lyrics(ctx context.Context, songID string, opts wrapper.LyricsRequestOptions) (string, error) {
	if opts.Syllable {
		if doc, handled, err := m.d.lyricsInProcess(ctx, songID, opts.Language, false); handled {
			return doc, err
		}
	}
	opts.Language = m.d.wrapperLyricsLanguage(ctx, opts.Language)
	return m.d.wrapper.Lyrics(m.accountCtx(ctx), songID, opts)
}

func (m realMedia) lyricsPlain(ctx context.Context, songID, language string) (string, error) {
	if doc, handled, err := m.d.lyricsInProcess(ctx, songID, language, true); handled {
		return doc, err
	}
	return m.d.wrapper.Lyrics(m.accountCtx(ctx), songID, wrapper.LyricsRequestOptions{
		Language: m.d.wrapperLyricsLanguage(ctx, language),
		Syllable: false,
	})
}

func (m realMedia) fetch(ctx context.Context, req fetchRequest, progress transferProgress) (encryptedMedia, error) {
	// Enhanced HLS streams the response to a resumable checkpoint in temp_dir
	// and, when keys are warm, overlaps decryption and progressive M4A muxing
	// directly off the growing checkpoint file.
	segCfg := defaultSegmentConfig(m.d.segmentPool)
	segCfg.logger = logging.FromContext(ctx, m.d.logger)
	var onStreamReady checkpointStreamHook
	if req.classic == nil && !m.d.disableStreamOverlap && m.d.mp4 != nil && (len(req.keys) == 0 || m.d.wrapper != nil) {
		if keysDone, keysReady := req.keyWait.snapshot(req.keys); keysReady != nil {
			onStreamReady = func(stream *checkpointStream) *liveDecryptSession {
				return startLiveDecrypt(ctx, m.d, m, req.codec, req.songID, req.keys, req.reserve, keysDone, keysReady, stream)
			}
		}
	}
	client, finish := m.d.beginMediaTransfer(req.uri)
	path, live, res, err := downloadToCheckpointWithStats(m.d.mediaURLContext(ctx), client, req.uri, m.cfg().Download.TempDir, req.owner, req.outPath, mediaStallTimeout, segCfg, progress, onStreamReady)
	if finish != nil {
		if ctx.Err() != nil {
			finish(res, context.Canceled)
		} else {
			finish(res, err)
		}
	}
	return encryptedMedia{codec: req.codec, rawPath: path, live: live, size: res.Total, transferredBytes: res.Written}, err
}

func (m realMedia) discardCheckpoint(owner, outPath string) {
	cleanupResumeForKey(m.cfg().Download.TempDir, owner, outPath)
}

func (m realMedia) discardOutput(outPath string) { cleanupFailedOutput(outPath) }

func (realMedia) statOutput(outPath string) (int64, bool) { return statDiskOutput(outPath) }

func (realMedia) outputInfo(outPath string) adoptedAudioInfo {
	// An unreadable file is adopted all the same, with its quality unknown.
	return readAdoptedAudioInfo(outPath)
}

func (m realMedia) wantProgressiveFLAC(codec string) bool {
	return codec == "alac" &&
		m.cfg().Download.LosslessFormat == config.LosslessFormatFLAC &&
		!m.cfg().Download.ALACRepairRemoteActive()
}

func (m realMedia) stage(em encryptedMedia) (stagedFile, func(), error) {
	pattern := "flat-*.m4a"
	isVideo := false
	switch strings.ToLower(strings.TrimSpace(em.codec)) {
	case "m4v", "h264", "hevc":
		pattern = "flat-*.m4v"
		isVideo = true
	default:
		if m.wantProgressiveFLAC(em.codec) {
			pattern = "flat-*.flac"
		}
	}
	f, err := os.CreateTemp(m.cfg().Download.TempDir, pattern)
	if err != nil {
		return stagedFile{}, nil, err
	}
	path := f.Name()
	_ = f.Close()
	return stagedFile{path: path, isVideo: isVideo}, func() { _ = os.Remove(path) }, nil
}

func (m realMedia) prefetchKeys(ctx context.Context, songID string, keys []string) (bool, error) {
	if len(keys) == 0 {
		return true, nil
	}
	if err := m.d.wrapper.PrefetchKeys(m.accountCtx(ctx), songID, keys); err != nil {
		return false, err
	}
	return true, nil
}

func (m realMedia) prepareKeys(ctx context.Context, songID string, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	return m.d.wrapper.PrepareKeys(m.accountCtx(ctx), songID, keys)
}

func (m realMedia) decrypt(ctx context.Context, req decryptRequest, hooks decryptHooks) error {
	if hooks.ready != nil {
		hooks.ready()
	}
	if req.classic != nil {
		return m.decryptClassic(ctx, req, hooks)
	}
	onProgress := func(consumed uint64) {
		if req.size > 0 && hooks.progress != nil {
			hooks.progress(float64(consumed) / float64(req.size))
		}
	}
	keyOf := m.enhancedKeySource(ctx, req.songID, req.keys)
	verifyInline := m.cfg().Download.CheckIntegrity
	repairMode := m.cfg().Download.ALACEscapeRepair
	remoteALAC := m.cfg().Download.ALACRepairRemoteActive()
	// When remote exact ALAC repair is active and local fallback is conceal,
	// defer local concealment (leaving terminators raw) until remote repair is
	// attempted in finalizeTrackOutput so ConcealALACEscapePacket still runs
	// cleanly if remote repair does not match.
	skipALACRepair := verifyInline && (repairMode == config.ALACEscapeRepairNone || (remoteALAC && repairMode == config.ALACEscapeRepairConceal))
	concealALACEscape := verifyInline && repairMode == config.ALACEscapeRepairConceal && !remoteALAC
	var hint *headReserveHint
	if req.reserve.durationMS > 0 || req.reserve.hasLyrics || len(req.reserve.coverURLs) > 0 {
		dlCfg := m.cfg().Download
		var coverBytes int
		if dlCfg.EmbedCover && len(req.reserve.coverURLs) > 0 && m.d != nil && m.d.covers != nil {
			coverBytes = m.d.covers.peekOrWaitSize(ctx, req.reserve.coverURLs, dlCfg.EffectiveEmbedCoverFormat(), dlCfg.EffectiveEmbedCoverSize(), headReserveCoverWaitBudget)
		}
		hint = &headReserveHint{
			durationMS:  req.reserve.durationMS,
			hasLyrics:   req.reserve.hasLyrics,
			embedCover:  dlCfg.EmbedCover,
			embedLyrics: dlCfg.EmbedLyrics,
			coverBytes:  coverBytes,
		}
	}
	outputFLAC := m.wantProgressiveFLAC(req.codec)
	measureRG := (outputFLAC || req.codec == "alac") && m.cfg().Download.ReplayGain != config.ReplayGainOff
	res, err := m.d.mp4.decryptToFlatAudioFile(ctx, req.input, req.staged.path, keyOf, decryptToFlatOptions{
		verifyInline:         verifyInline,
		skipALACRepair:       skipALACRepair,
		concealALACEscape:    concealALACEscape,
		headReserveHint:      hint,
		outputFLAC:           outputFLAC,
		flacCompressionLevel: m.cfg().Download.FLACCompressionLevel,
		measureReplayGain:    measureRG,
		workers:              config.MaxParallelDecrypts,
		onProgress:           onProgress,
		afterInput:           hooks.afterInput,
	})
	if err != nil {
		return fmt.Errorf("decrypt and flatten media: %w", err)
	}
	if res.check.verified && hooks.inlineChecked != nil {
		hooks.inlineChecked(res.check)
	}
	if res.outputCodec != "" && hooks.outputCodec != nil {
		hooks.outputCodec(res.outputCodec)
	}
	if res.sampleRate > 0 && hooks.sampleRate != nil {
		hooks.sampleRate(res.sampleRate)
	}
	if res.headFaststart && hooks.headFaststart != nil {
		hooks.headFaststart(true)
	}
	if (res.appleLoudness != nil || res.pcmLoudness != nil) && hooks.loudness != nil {
		hooks.loudness(res.appleLoudness, res.pcmLoudness)
	}
	return nil
}

func (m realMedia) decryptClassic(ctx context.Context, req decryptRequest, hooks decryptHooks) error {
	c := req.classic
	if m.cfg().Download.CheckIntegrity {
		if rs, ok := req.input.(io.ReadSeeker); ok {
			ver, verr := amclassic.VerifyClassicReader(rs, c.chunks, c.md5, c.fileSize)
			if verr != nil {
				return fmt.Errorf("verify classic media: %w", verr)
			}
			if !ver.OK {
				return fmt.Errorf("verify classic media: %s", strings.Join(ver.Errors, "; "))
			}
			if _, err := rs.Seek(0, io.SeekStart); err != nil {
				return fmt.Errorf("rewind classic media: %w", err)
			}
		}
	}

	outFile, err := os.OpenFile(req.staged.path, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("open staged classic media: %w", err)
	}
	defer func() {
		if outFile != nil {
			_ = outFile.Close()
		}
	}()

	totalSize := req.size
	if totalSize <= 0 {
		totalSize = c.fileSize
	}
	var onProgress func(int64)
	if totalSize > 0 && hooks.progress != nil {
		onProgress = func(written int64) {
			hooks.progress(float64(written) / float64(totalSize))
		}
	}
	trackKeys := c.trackKeys
	if len(trackKeys) == 0 {
		trackKeys = map[string]amclassic.TrackKey{"audio": c.audioKey}
	}
	bw := bufio.NewWriterSize(outFile, transferBufferBytes)
	stats, err := amclassic.DecryptMP4Stream(
		ctx,
		req.input,
		bw,
		trackKeys,
		amclassic.DecryptStreamOptions{OnProgress: onProgress},
	)
	if err != nil {
		return fmt.Errorf("decrypt classic media: %w", err)
	}
	if err := bw.Flush(); err != nil {
		return fmt.Errorf("flush staged classic media: %w", err)
	}
	if hooks.afterInput != nil {
		hooks.afterInput()
	}
	var appleLoudness *ammp4.Loudness
	if !c.isVideo && stats.TotalBytes > 0 {
		if l, ok := ammp4.ReadLoudnessAt(outFile, int64(stats.TotalBytes)); ok {
			appleLoudness = &l
		}
	}
	if err := outFile.Close(); err != nil {
		outFile = nil
		return fmt.Errorf("close staged classic media: %w", err)
	}
	outFile = nil

	if c.isVideo && hooks.outputCodec != nil {
		hooks.outputCodec(musicVideoCodecFromTracks(stats.TrackCodecs))
	}
	if c.sampleRate > 0 && hooks.sampleRate != nil {
		hooks.sampleRate(c.sampleRate)
	}
	if stats.HeadFaststart && hooks.headFaststart != nil {
		hooks.headFaststart(true)
	}
	if appleLoudness != nil && hooks.loudness != nil {
		hooks.loudness(appleLoudness, nil)
	}
	return nil
}

func (m realMedia) enhancedKeySource(ctx context.Context, songID string, keys []string) ammp4.KeySource {
	return func(descIndex int, fresh bool) (ammp4.SampleDecrypter, error) {
		keyIndex := max(0, descIndex-1)
		if keyIndex >= len(keys) {
			// No key for this sample description: the first key is the only
			// guess, and the wrong one decrypts to garbage without an error.
			if len(keys) > 0 {
				logging.FromContext(ctx, m.d.logger).Warn("fragments name a sample description the stream has no key for; decrypted them with the first key",
					"sample_description", descIndex, "keys", len(keys))
			}
			keyIndex = 0
		}
		keyURI := ""
		if len(keys) > 0 {
			keyURI = keys[keyIndex]
		}
		if keyURI == "" {
			return nil, errors.New("decrypt: fragment has no key URI")
		}
		if fresh {
			m.d.wrapper.InvalidateKey(keyURI)
		}
		dec, err := m.d.wrapper.Key(m.accountCtx(ctx), songID, keyURI)
		if err != nil {
			return nil, err
		}
		return ammp4.NewFairPlayDecrypter(dec)
	}
}

func (m realMedia) verify(ctx context.Context, staged stagedFile) error {
	_, err := m.verifyWithSampleRate(ctx, staged, false)
	return err
}

func (m realMedia) verifyWithSampleRate(ctx context.Context, staged stagedFile, wantSampleRate bool) (int, error) {
	if staged.isVideo {
		return verifyMP4VideoContainer(staged.path, true)
	}
	if staged.inlineCheck != nil && staged.inlineCheck.verified {
		if staged.inlineCheck.err != nil {
			return 0, staged.inlineCheck.err
		}
		if staged.codec == "flac" {
			si, err := readFLACStreamInfo(staged.path)
			if err != nil {
				return 0, err
			}
			return si.SampleRate, nil
		}
		return checkMP4ContainerLayoutAndSampleRate(staged.path, staged.inlineCheck.sampleCount, wantSampleRate)
	}
	if staged.codec == "flac" {
		si, err := readFLACStreamInfo(staged.path)
		if err != nil {
			return 0, err
		}
		return si.SampleRate, nil
	}
	return 0, m.d.mp4.checkIntegrityQuick(ctx, staged.path)
}

func (m realMedia) sampleRate(staged stagedFile) (int, error) {
	if staged.codec == "flac" {
		si, err := readFLACStreamInfo(staged.path)
		if err != nil {
			return 0, err
		}
		return si.SampleRate, nil
	}
	return readSampleRate(staged.path)
}

// repairALAC reads the file back, patches malformed ALAC packet terminators
// and dirty escape-frame tails, and writes the repaired bytes in place,
// keeping the whole-file read off the common (already-valid) path.
func (m realMedia) repairALAC(_ context.Context, staged stagedFile, damaged func(*domain.ALACDamage)) error {
	outBytes, err := os.ReadFile(staged.path)
	if err != nil {
		return fmt.Errorf("integrity check failed; read for alac repair: %w", err)
	}
	conceal := m.cfg().Download.ALACEscapeRepair == config.ALACEscapeRepairConceal
	repaired, dmg, err := repairALAC(outBytes, conceal)
	if err != nil {
		return fmt.Errorf("integrity check failed; alac repair failed: %w", err)
	}
	if !dmg.HasDamage() || dmg.PatchedPackets == 0 {
		return fmt.Errorf("integrity check failed; alac repair found no malformed packets")
	}
	if damaged != nil {
		damaged(dmg)
	}
	if err := os.WriteFile(staged.path, repaired, 0o644); err != nil {
		return fmt.Errorf("integrity check failed; write repaired alac: %w", err)
	}
	return nil
}

var errALACRemoteNoMatch = errors.New("remote ALAC repair returned no verified match")

// repairALACRemote attempts bit-exact lossless repair of damaged ALAC escape
// frames against the user-configured remote v2 service. On any miss, mismatch,
// verification failure, or network error it falls back gracefully to the local
// alac_escape_repair strategy (running deferred VAR concealment if configured).
func (m realMedia) repairALACRemote(ctx context.Context, staged stagedFile, song applemusic.Song, dmg *domain.ALACDamage) (outcome alacrepair.RepairOutcome, fallbackConcealed bool, err error) {
	dl := m.cfg().Download
	if !dl.ALACRepairRemoteActive() {
		return alacrepair.RepairOutcome{}, false, nil
	}
	client := m.d.alacRepairClient
	if client == nil {
		client, err = alacrepair.NewClient(alacrepair.Config{
			Endpoint: dl.ALACRepairRemoteURL,
			Token:    dl.ALACRepairRemoteToken,
			Timeout:  dl.ALACRepairRemoteTimeout(),
		})
		if err != nil {
			concealed, fatalErr := m.applyDeferredLocalConceal(ctx, staged, dl, dmg)
			if fatalErr != nil {
				return alacrepair.RepairOutcome{}, false, fmt.Errorf("remote repair init failed (%w) and deferred local repair failed: %v", err, fatalErr)
			}
			return alacrepair.RepairOutcome{}, concealed, err
		}
	}

	var damagedPkts []int
	if dmg != nil {
		// ALACDamage.FrameIndices is 1-based; ALACDamageProbeOptions.DamagedPackets is 0-based.
		for _, idx1 := range dmg.FrameIndices {
			if idx1 > 0 {
				damagedPkts = append(damagedPkts, idx1-1)
			}
		}
	}
	meta := alacrepair.TrackMetadata{
		ISRC:        song.ISRC,
		UPC:         song.UPC,
		Title:       song.Name,
		Artist:      song.ArtistName,
		Album:       song.AlbumName,
		AlbumArtist: song.AlbumArtist,
		TrackNumber: song.TrackNumber,
		DiscNumber:  song.DiscNumber,
	}
	outcome, repairErr := client.RepairFile(
		ctx,
		staged.path,
		meta,
		ammp4.ALACDamageProbeOptions{DamagedPackets: damagedPkts},
		ammp4.ALACExactRepairOptions{ClearAlacBroken: false, PreserveModTime: false},
	)
	if repairErr == nil && outcome.Status == "matched" {
		if dmg != nil && dmg.DamagedEscapeFrames > 0 && outcome.RepairedFrames < dmg.DamagedEscapeFrames {
			repairErr = fmt.Errorf("partial remote repair (%d/%d frames)", outcome.RepairedFrames, dmg.DamagedEscapeFrames)
		} else {
			if dl.ALACEscapeRepair == config.ALACEscapeRepairConceal {
				if normErr := m.normalizeRemainingALACTerminators(ctx, staged); normErr != nil {
					return outcome, false, normErr
				}
			}
			return outcome, false, nil
		}
	}
	if repairErr == nil && outcome.Status != "matched" {
		repairErr = fmt.Errorf("%w: status=%s reason=%s", errALACRemoteNoMatch, outcome.Status, outcome.Reason)
	}
	concealed, fatalErr := m.applyDeferredLocalConceal(ctx, staged, dl, dmg)
	if fatalErr != nil {
		return outcome, false, fmt.Errorf("remote repair failed (%w) and deferred local repair failed: %v", repairErr, fatalErr)
	}
	return outcome, concealed, repairErr
}

// normalizeRemainingALACTerminators atomically patches any remaining non-escape
// ALAC terminators when inline decrypt ran with ALACRepairNone under
// remote+conceal.
func (m realMedia) normalizeRemainingALACTerminators(ctx context.Context, staged stagedFile) error {
	raw, err := os.ReadFile(staged.path)
	if err != nil {
		return err
	}
	repaired, dmg, err := repairALAC(raw, false)
	if err != nil {
		return err
	}
	if !dmg.HasDamage() {
		return nil
	}
	if err := writeFileAtomic(ctx, staged.path, repaired); err != nil {
		return err
	}
	if err := ammp4.VerifyMP4FileLayout(ctx, staged.path); err != nil {
		return fmt.Errorf("post-normalize verify: %w", err)
	}
	return nil
}

// applyDeferredLocalConceal runs the deferred local ALAC repair (conceal +
// terminator normalization) atomically with post-write verification, returning
// (concealed, fatalErr).
func (m realMedia) applyDeferredLocalConceal(ctx context.Context, staged stagedFile, dl config.DownloadConfig, targetDmg *domain.ALACDamage) (bool, error) {
	if dl.ALACEscapeRepair != config.ALACEscapeRepairConceal {
		return false, nil
	}
	raw, err := os.ReadFile(staged.path)
	if err != nil {
		return false, err
	}
	repaired, dmg, err := repairALAC(raw, true)
	if err != nil {
		return false, err
	}
	if !dmg.HasDamage() {
		return false, nil
	}
	if err := writeFileAtomic(ctx, staged.path, repaired); err != nil {
		return false, err
	}
	if err := ammp4.VerifyMP4FileLayout(ctx, staged.path); err != nil {
		return false, fmt.Errorf("post-conceal verify: %w", err)
	}
	if targetDmg != nil {
		if dmg.Concealed {
			targetDmg.Concealed = true
		}
		if dmg.PatchedPackets > targetDmg.PatchedPackets {
			targetDmg.PatchedPackets = dmg.PatchedPackets
		}
	}
	return dmg.Concealed, nil
}

func (m realMedia) mkdirAll(dir string) error { return wrapLocalStorageError(os.MkdirAll(dir, 0o755)) }

type outputDirChecker interface {
	checkOutputDir(dir string) error
}

func (m realMedia) checkOutputDir(dir string) error { return checkOutputDir(dir) }

func (m realMedia) writeFile(ctx context.Context, path string, data []byte) error {
	return wrapLocalStorageError(writeFileAtomic(ctx, path, data))
}

func (m realMedia) downloadMotionCover(ctx context.Context, masterURL, path, quality string) error {
	return m.d.downloadMotionCoverFile(ctx, masterURL, path, quality)
}

func (m realMedia) stageFile(path string, data []byte) (func(context.Context) error, func(), error) {
	return stageFileAtomic(path, data)
}

func (m realMedia) tag(ctx context.Context, staged stagedFile, song applemusic.Song, lyrics string, cover []byte) error {
	return m.d.mp4.writeMetadataWithOptions(ctx, staged.path, song, lyrics, cover, staged.replayGain, tagRuleRuntime{
		codec:           firstNonEmpty(staged.tagCodec, staged.codec),
		quality:         firstNonEmpty(staged.tagQuality, staged.quality),
		alacBroken:      staged.alacBroken,
		alacRepaired:    staged.alacRepaired,
		alacDamage:      staged.alacDamage,
		bitDepth:        staged.bitDepth,
		sampleRate:      staged.sampleRate,
		albumTrackCount: albumTrackCountFromContext(ctx),
	}, staged.maxFreePadding)
}

func (m realMedia) tagFLAC(ctx context.Context, staged stagedFile, song applemusic.Song, lyrics string, cover []byte) (int, error) {
	embedCover := cover
	if !m.cfg().Download.EmbedCover {
		embedCover = nil
	}
	tags := buildFLACTagsWithRules(m.cfg().Download, m.d.activeRules, song, lyrics, tagRuleRuntime{
		codec:           firstNonEmpty(staged.tagCodec, "flac"),
		quality:         firstNonEmpty(staged.tagQuality, staged.quality),
		alacBroken:      staged.alacBroken,
		alacRepaired:    staged.alacRepaired,
		alacDamage:      staged.alacDamage,
		bitDepth:        staged.bitDepth,
		sampleRate:      staged.sampleRate,
		albumTrackCount: albumTrackCountFromContext(ctx),
	})
	if rgTags := staged.replayGain.flacTags(); len(rgTags) > 0 {
		tags = append(tags, rgTags...)
	}
	var commitLimit *limits.Semaphore
	if m.d != nil {
		commitLimit = m.d.commitLimit
	}
	return writeFLACMetadata(ctx, staged.path, tags, embedCover, commitLimit)
}

func (m realMedia) transcodeToFLAC(ctx context.Context, staged stagedFile, song applemusic.Song, lyrics string, cover []byte, compressionLevel int) (stagedFile, flacTranscodeResult, func(), error) {
	f, err := os.CreateTemp(m.cfg().Download.TempDir, "flat-*.flac")
	if err != nil {
		return stagedFile{}, flacTranscodeResult{}, nil, err
	}
	flacPath := f.Name()
	_ = f.Close()
	cleanup := func() { _ = os.Remove(flacPath) }

	embedCover := cover
	if !m.cfg().Download.EmbedCover {
		embedCover = nil
	}
	tags := buildFLACTagsWithRules(m.cfg().Download, m.d.activeRules, song, lyrics, tagRuleRuntime{
		codec:           firstNonEmpty(staged.tagCodec, "flac"),
		quality:         firstNonEmpty(staged.tagQuality, staged.quality),
		alacBroken:      staged.alacBroken,
		alacRepaired:    staged.alacRepaired,
		alacDamage:      staged.alacDamage,
		bitDepth:        staged.bitDepth,
		sampleRate:      staged.sampleRate,
		albumTrackCount: albumTrackCountFromContext(ctx),
	})
	if rgTags := staged.replayGain.flacTags(); len(rgTags) > 0 {
		tags = append(tags, rgTags...)
	}
	wantRG := m.cfg().Download.ReplayGain != config.ReplayGainOff && !staged.replayGain.hasAny()
	res, err := transcodeALACToFLACWithOptions(ctx, staged.path, nil, flacPath, compressionLevel, tags, embedCover, wantRG)
	if err != nil {
		cleanup()
		return stagedFile{}, flacTranscodeResult{}, nil, err
	}
	if wantRG && res.Loudness != nil {
		if err := patchFLACReplayGain(ctx, flacPath, res.Loudness.toTrackTags(), nil); err != nil {
			cleanup()
			return stagedFile{}, flacTranscodeResult{}, nil, fmt.Errorf("write flac replaygain: %w", err)
		}
	}
	outStaged := staged
	outStaged.path = flacPath
	outStaged.codec = "flac"
	if res.Loudness != nil {
		outStaged.pcmLoudness = res.Loudness
	}
	return outStaged, res, cleanup, nil
}

// rewriteLyrics assumes the caller (trackRun.refreshLyrics) already holds
// processOutputLocks for path, matching removeStagedFileParts's invariant.
func (m realMedia) rewriteLyrics(ctx context.Context, path, lyrics string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// Sweep any crash-leftover "<track>.<digits>.part" for path itself while
	// leaving staged lyrics sidecars untouched.
	removeStagedFileParts(path)
	var commitLimit *limits.Semaphore
	if m.d != nil {
		commitLimit = m.d.commitLimit
	}
	if isFLACFilePath(path) || isFLACMagic(path) {
		return rewriteFLACLyricsLocked(ctx, path, lyrics, commitLimit)
	}
	if existing, ok := readMP4Lyrics(path); ok && existing == lyrics {
		return false, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	err := writeMP4LyricsWithLimitLocked(ctx, path, lyrics, commitLimit)
	return err == nil, err
}

func (m realMedia) measureLoudness(ctx context.Context, staged stagedFile, codec string, durationMS int) (*trackLoudness, error) {
	if !isReplayGainStereoCodec(codec) {
		return nil, nil
	}
	if staged.pcmLoudness != nil {
		cp := *staged.pcmLoudness
		return &cp, nil
	}
	if staged.codec == "flac" {
		l, ok, err := analyzeFLACFileLoudness(ctx, staged.path)
		if err != nil || !ok {
			return nil, err
		}
		return &l, nil
	}
	if codec == "alac" {
		l, ok, err := analyzeALACFileLoudness(ctx, staged.path)
		if err != nil || !ok {
			return nil, err
		}
		return &l, nil
	}
	durSec := float64(durationMS) / 1000.0
	if staged.appleLoudness != nil {
		if l, ok := trackLoudnessFromAppleLudt(staged.appleLoudness, durSec); ok {
			return &l, nil
		}
	}
	if staged.path != "" {
		f, err := os.Open(staged.path)
		if err == nil {
			defer f.Close()
			if stat, statErr := f.Stat(); statErr == nil {
				if al, ok := ammp4.ReadLoudnessAt(f, stat.Size()); ok {
					if l, valid := trackLoudnessFromAppleLudt(&al, durSec); valid {
						return &l, nil
					}
				}
			}
		}
	}
	return nil, nil
}

func (m realMedia) patchReplayGain(ctx context.Context, path string, rg replayGainTags) error {
	return m.patchReplayGainFast(ctx, path, rg, false, false)
}

func (m realMedia) patchReplayGainFast(ctx context.Context, path string, rg replayGainTags, knownFaststart, skipPartSweep bool) error {
	if !rg.hasAny() {
		return nil
	}
	unlock, err := processOutputLocks.acquireContext(ctx, path)
	if err != nil {
		return err
	}
	defer unlock()
	if !skipPartSweep {
		removeStagedFileParts(path)
	}
	var commitLimit *limits.Semaphore
	if m.d != nil {
		commitLimit = m.d.commitLimit
	}
	if isFLACFilePath(path) || isFLACMagic(path) {
		return patchFLACReplayGainLocked(ctx, path, rg, commitLimit)
	}
	return writeMP4ReplayGainDirectLocked(ctx, path, rg, commitLimit, knownFaststart)
}

func (m realMedia) commit(ctx context.Context, staged stagedFile, outPath string) (int64, error) {
	var commitLimit *limits.Semaphore
	var pressure *diskPressure
	if m.d != nil {
		commitLimit, pressure = m.d.commitLimit, m.d.disk
	}
	size, err := commitToOutput(ctx, staged.path, outPath, commitLimit, nil, pressure)
	if err != nil {
		return 0, err
	}
	if size >= 0 {
		return size, nil
	}
	return outputFileSize(outPath), nil
}

// lyricsRequest builds the lyrics options: the translation comes in the
// catalog language (or the account storefront's default language when empty),
// and the romanization script stays wrapper-lite's default (en-Latn, which
// applemusic.CatalogClient.SongLyrics sends too). Lyrics come from the token
// account's storefront, whatever the job's.
func lyricsRequest(cfg config.Config, syllable bool) wrapper.LyricsRequestOptions {
	return wrapper.LyricsRequestOptions{Language: cfg.Catalog.Language, Syllable: syllable}
}
