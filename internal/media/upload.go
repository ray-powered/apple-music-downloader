package media

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	amcore "github.com/SyngUp/amcore-hiro-go"
	"github.com/SyngUp/amcore-hiro-go/ampapi"
	ammp4 "github.com/SyngUp/amcore-hiro-go/mp4"
	"github.com/SyngUp/amcore-hiro-go/playback"

	"amdl/internal/applemusic"
	"amdl/internal/domain"
)

type librarySongReader interface {
	LibrarySongMetadata(ctx context.Context, mediaUserToken, librarySongID string) (applemusic.Song, error)
}

type libraryAlbumReader interface {
	LibraryAlbum(ctx context.Context, mediaUserToken, libraryAlbumID string) (applemusic.Collection, error)
}

type libraryPlaylistReader interface {
	LibraryPlaylist(ctx context.Context, mediaUserToken, libraryPlaylistID string) (applemusic.Collection, error)
}

type uploadAssetReader interface {
	UploadAssetInfo(ctx context.Context, mediaUserToken, librarySongID string) (applemusic.UploadAssetInfo, error)
}

var uploadOutputLabels = outputLabels{
	saving:          "saving uploaded audio",
	integrityFailed: "uploaded audio integrity check failed",
	verified:        "uploaded audio verified",
	tagging:         "writing metadata",
	tagged:          "metadata written",
	tagFailed:       "write uploaded audio metadata",
	commitErr:       "move uploaded audio to output",
}

func (d *Downloader) withLibraryToken(ctx context.Context, storefront, kind, itemID string, fn func(ctx context.Context, token string) error) error {
	if d.tokens == nil {
		return errors.New("media-user-token is required to access personal library content")
	}
	account := ""
	if d.libraryOwnerLookup != nil && kind != "" && itemID != "" {
		if owner, found, err := d.libraryOwnerLookup.AppleLibraryItemOwner(ctx, kind, itemID); err == nil && found && owner != "" {
			account = owner
		}
	}
	if account == "" {
		sf := strings.TrimSpace(storefront)
		if sf == "" {
			sf = d.storefront
		}
		account = d.tokens.AccountFor(sf)
	}
	pass := d.tokens.BeginPass(ctx, account)
	if pass == nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("no signed-in account with a media-user-token to access personal library content")
	}
	boundCtx, release := pass.Bind(ctx)
	defer release()
	err := fn(boundCtx, pass.Initial())
	if err == nil {
		return nil
	}
	if applemusic.IsUserTokenRejected(err) && pass.Reject() {
		if refreshed, rerr := pass.Refresh(boundCtx, pass.Initial()); rerr == nil && refreshed != "" && refreshed != pass.Initial() {
			return fn(boundCtx, refreshed)
		}
	}
	return err
}

func (d *Downloader) readLibrarySong(ctx context.Context, storefront, songID string) (applemusic.Song, error) {
	reader, ok := d.catalog.(librarySongReader)
	if !ok {
		return applemusic.Song{}, fmt.Errorf("library song reads are not supported by this catalog client")
	}
	var song applemusic.Song
	err := d.withLibraryToken(ctx, storefront, "songs", songID, func(callCtx context.Context, token string) error {
		var rerr error
		song, rerr = reader.LibrarySongMetadata(callCtx, token, songID)
		return rerr
	})
	return song, err
}

func (d *Downloader) readLibraryAlbum(ctx context.Context, storefront, albumID string) (applemusic.Collection, error) {
	reader, ok := d.catalog.(libraryAlbumReader)
	if !ok {
		return applemusic.Collection{}, fmt.Errorf("library album reads are not supported by this catalog client")
	}
	var col applemusic.Collection
	err := d.withLibraryToken(ctx, storefront, "albums", albumID, func(callCtx context.Context, token string) error {
		var rerr error
		col, rerr = reader.LibraryAlbum(callCtx, token, albumID)
		return rerr
	})
	return col, err
}

func (d *Downloader) readLibraryPlaylist(ctx context.Context, storefront, playlistID string) (applemusic.Collection, error) {
	reader, ok := d.catalog.(libraryPlaylistReader)
	if !ok {
		return applemusic.Collection{}, fmt.Errorf("library playlist reads are not supported by this catalog client")
	}
	var col applemusic.Collection
	err := d.withLibraryToken(ctx, storefront, "playlists", playlistID, func(callCtx context.Context, token string) error {
		var rerr error
		col, rerr = reader.LibraryPlaylist(callCtx, token, playlistID)
		return rerr
	})
	return col, err
}

func (d *Downloader) fetchUploadAsset(ctx context.Context, storefront, songID string) (applemusic.UploadAssetInfo, error) {
	reader, ok := d.catalog.(uploadAssetReader)
	if !ok {
		return applemusic.UploadAssetInfo{}, fmt.Errorf("uploaded song downloads are not supported by this catalog client")
	}
	var info applemusic.UploadAssetInfo
	err := d.withLibraryToken(ctx, storefront, "songs", songID, func(callCtx context.Context, token string) error {
		var rerr error
		info, rerr = reader.UploadAssetInfo(callCtx, token, songID)
		return rerr
	})
	return info, err
}

type probedUploadAudio struct {
	codec      string
	bitDepth   int
	sampleRate int
	bitrate    int
	quality    string
}

func probeUploadedFile(path string, fileSize int64, info applemusic.UploadAssetInfo, durationMS int) (probedUploadAudio, error) {
	res := probedUploadAudio{
		sampleRate: info.SampleRate,
		bitrate:    info.BitRate,
	}
	f, err := os.Open(path)
	if err != nil {
		return probedUploadAudio{}, fmt.Errorf("open uploaded audio for probing: %w", err)
	}
	var head [42]byte
	n, _ := io.ReadFull(f, head[:])
	_ = f.Close()

	switch {
	case n >= 4 && string(head[:4]) == "fLaC":
		res.codec = "flac"
		// Parse STREAMINFO metadata block directly (independent of temp file extension).
		if n >= 42 && (head[4]&0x7f) == 0 && (int(head[5])<<16|int(head[6])<<8|int(head[7])) >= 34 {
			packed := binary.BigEndian.Uint64(head[18:26])
			if sr := int((packed >> 44) & 0xFFFFF); sr > 0 {
				res.sampleRate = sr
			}
			if bd := int(((packed >> 36) & 0x1F) + 1); bd > 0 {
				res.bitDepth = bd
			}
		}
	case n >= 8 && string(head[4:8]) == "ftyp":
		mf, ferr := os.Open(path)
		if ferr != nil {
			return probedUploadAudio{}, fmt.Errorf("open uploaded mp4: %w", ferr)
		}
		probed, perr := ammp4.ProbeAudioInfo(mf, fileSize)
		_ = mf.Close()
		if perr != nil {
			return probedUploadAudio{}, fmt.Errorf("probe uploaded mp4 audio: %w", perr)
		}
		switch strings.ToLower(probed.Codec) {
		case "alac":
			res.codec = "alac"
		case "ec-3", "ec3":
			res.codec = "ec3"
		case "ac-3", "ac3":
			res.codec = "ac3"
		default:
			res.codec = "aac"
		}
		if probed.BitDepth > 0 {
			res.bitDepth = probed.BitDepth
		}
		if probed.SampleRate > 0 {
			res.sampleRate = probed.SampleRate
		}
		if adopted := readAdoptedAudioInfo(path); adopted.bitrate > 0 {
			res.bitrate = adopted.bitrate
		}
	default:
		if sr, br, ok := probeMP3File(path, fileSize); ok {
			res.codec = "mp3"
			if sr > 0 {
				res.sampleRate = sr
			}
			if br > 0 {
				res.bitrate = br
			}
		} else {
			return probedUploadAudio{}, fmt.Errorf("uploaded audio is not a valid MP4, FLAC, or MP3 file")
		}
	}

	if res.bitrate <= 0 && fileSize > 0 && durationMS > 0 {
		res.bitrate = int((fileSize * 8 * 1000) / int64(durationMS))
	}
	res.quality = uploadQualityLabel(res)
	return res, nil
}

func uploadQualityLabel(p probedUploadAudio) string {
	switch p.codec {
	case "alac", "flac":
		if p.bitDepth > 0 && p.sampleRate > 0 {
			return fmt.Sprintf("%d-bit/%.1fkHz", p.bitDepth, float64(p.sampleRate)/1000)
		}
		return "Lossless"
	case "mp3":
		if p.bitrate > 0 {
			return fmt.Sprintf("MP3 %d kbps", (p.bitrate+500)/1000)
		}
		return "MP3"
	default:
		if p.bitrate > 0 {
			return fmt.Sprintf("%d kbps", (p.bitrate+500)/1000)
		}
		return "256 kbps"
	}
}

func mergeUploadAssetMetadata(song *applemusic.Song, info applemusic.UploadAssetInfo) {
	if song.Name == "" && info.Name != "" {
		song.Name = info.Name
	}
	if song.ArtistName == "" && info.ArtistName != "" {
		song.ArtistName = info.ArtistName
	}
	if song.AlbumName == "" && info.AlbumName != "" {
		song.AlbumName = info.AlbumName
	}
	if song.AlbumArtist == "" && info.AlbumArtist != "" {
		song.AlbumArtist = info.AlbumArtist
	}
	if song.ComposerName == "" && info.ComposerName != "" {
		song.ComposerName = info.ComposerName
	}
	if len(song.GenreNames) == 0 && info.Genre != "" {
		song.GenreNames = []string{info.Genre}
		song.PrimaryGenre = info.Genre
	}
	if song.ArtworkURL == "" && info.ArtworkURL != "" {
		song.ArtworkURL = info.ArtworkURL
	}
	if song.DurationInMillis == 0 && info.DurationMS > 0 {
		song.DurationInMillis = info.DurationMS
	}
	if song.TrackNumber == 0 && info.TrackNumber > 0 {
		song.TrackNumber = info.TrackNumber
	}
	if song.TrackCount == 0 && info.TrackCount > 0 {
		song.TrackCount = info.TrackCount
	}
	if song.DiscNumber == 0 && info.DiscNumber > 0 {
		song.DiscNumber = info.DiscNumber
	}
	if song.DiscCount == 0 && info.DiscCount > 0 {
		song.DiscCount = info.DiscCount
	}
	if song.ReleaseDate == "" && info.Year > 0 {
		song.ReleaseDate = strconv.Itoa(info.Year)
	}
	if song.ContentRating == "" && info.Explicit == 1 {
		song.ContentRating = "explicit"
	}
	// Uploaded songs do not carry catalog TTML lyrics.
	song.HasLyrics = false
}

func (r *trackRun) downloadUploadedFile(ctx context.Context, assetURL, tempDir string, set publishStage) (string, int64, error) {
	d := r.d
	releaseDL, err := acquirePermitSpan(ctx, d.logger, d.downloadLimit, "wait_download", func() {
		set(domain.ItemWaitingDownload, "waiting for download slot", nil)
	})
	if err != nil {
		return "", 0, err
	}
	defer releaseDL()

	set(domain.ItemDownloading, "downloading uploaded audio", nil)
	if err := checkOutputDir(tempDir); err != nil {
		return "", 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return "", 0, fmt.Errorf("build upload download request: %w", playback.RedactURLs(err))
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("download uploaded audio: %w", playback.RedactURLs(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("download uploaded audio: upstream HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(tempDir, 0o755); err != nil {
		return "", 0, wrapLocalStorageError(fmt.Errorf("create temp dir: %w", err))
	}
	f, err := os.CreateTemp(tempDir, "upload-*.bin")
	if err != nil {
		return "", 0, wrapLocalStorageError(fmt.Errorf("create upload temp file: %w", err))
	}
	tempPath := f.Name()
	cleanup := true
	defer func() {
		_ = f.Close()
		if cleanup {
			_ = os.Remove(tempPath)
		}
	}()

	total := resp.ContentLength
	var written int64
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return "", 0, wrapLocalStorageError(fmt.Errorf("write uploaded audio: %w", werr))
			}
			written += int64(n)
			if total > 0 {
				frac := float64(written) / float64(total)
				set(domain.ItemDownloading, fmt.Sprintf("downloading uploaded audio %.0f%%", clampFrac(frac)*100), downloadProgress(written, frac))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", 0, fmt.Errorf("read uploaded audio: %w", playback.RedactURLs(rerr))
		}
	}
	if written == 0 {
		return "", 0, errors.New("uploaded audio response was empty")
	}
	if err := f.Close(); err != nil {
		return "", 0, wrapLocalStorageError(fmt.Errorf("close upload temp file: %w", err))
	}
	cleanup = false
	set(domain.ItemDownloading, "downloaded uploaded audio", downloadProgress(written, 1))
	return tempPath, written, nil
}

// runUploaded downloads an unencrypted user-uploaded iCloud library song (i.*)
// directly from Apple's blobstore, probes its actual container/codec, tags M4A
// and FLAC files with Apple's authoritative metadata and cover art, and commits
// the track through the standard record/output pipeline.
func (r *trackRun) runUploaded(ctx context.Context, set publishStage) error {
	d, item := r.d, &r.item
	item.Progress.ResetForAttempt()
	item.CodecFallback = nil
	item.ALACDamage = nil
	maxAttempts := r.maxAttempts()

	// Fast adopt when a fixed slot path already exists on disk.
	if !r.target.replace && !d.cfg.Download.OverwriteExisting && r.target.fixedPath != "" {
		if _, exists := r.media.statOutput(r.target.fixedPath); exists {
			skipped, err := r.claimOutput(ctx, r.target.fixedPath, "")
			if err != nil {
				return wrapLocalStorageError(err)
			}
			if skipped {
				r.output.release()
				return nil
			}
		}
	}

	if d.cfg.Simulate.Enabled {
		probed := probedUploadAudio{codec: "aac", sampleRate: 44100, bitrate: 256000, quality: "256 kbps"}
		item.Codec = probed.codec
		d.setItemQuality(ctx, r.reporter, item, 0, probed.sampleRate, probed.bitrate)
		outPath := r.target.outputPath(d.cfg, r.song, probed.codec, probed.quality)
		skipped, err := r.claimOutput(ctx, outPath, probed.quality)
		if err != nil {
			return wrapLocalStorageError(err)
		}
		if skipped {
			r.output.release()
			return nil
		}
		r.startEnrich(ctx)
		staged, cleanup, err := r.media.stage(encryptedMedia{codec: probed.codec, size: estimatedMediaBytes(r.song.DurationInMillis, probed.bitrate)})
		if err != nil {
			return wrapLocalStorageError(err)
		}
		defer cleanup()
		staged.codec = probed.codec
		staged.sampleRate = probed.sampleRate
		if err := d.finalizeTrackOutput(ctx, r.media, trackOutput{
			job: r.job, item: item, reporter: r.reporter, song: r.song, codec: probed.codec,
			quality: probed.quality, awaitEnrich: r.awaitEnrich, staged: staged, outPath: outPath,
			labels: uploadOutputLabels, timings: &r.timings,
		}, set); err != nil {
			return wrapLocalStorageError(err)
		}
		r.completeUploadedItem(ctx, probed.codec)
		return nil
	}

	set(domain.ItemResolving, "resolving uploaded audio", nil)
	info, _, err := retryValue(ctx, maxAttempts, retryBackoff, func(attempt int) (applemusic.UploadAssetInfo, error) {
		d.setItemAttempt(ctx, r.reporter, item, "download", attempt, clampAttempts(maxAttempts),
			fmt.Sprintf("Resolving uploaded audio (%d/%d)", attempt, clampAttempts(maxAttempts)))
		return d.fetchUploadAsset(ctx, r.target.storefront, r.song.ID)
	}, func(failure retryFailure) {
		if errors.Is(failure.Err, amcore.ErrRegionalUnavailable) || ampapi.IsRegionUnavailable(failure.Err) {
			return
		}
		d.setRetryFailure(ctx, r.reporter, item, "download", "upload", failure)
		d.emitRetryEvent(ctx, r.reporter, r.job.ID, item, "download", "upload", failure)
	})
	if err != nil {
		if errors.Is(err, amcore.ErrRegionalUnavailable) || ampapi.IsRegionUnavailable(err) {
			return slotUnavailableError{err: err, rightsRestricted: true}
		}
		return err
	}

	mergeUploadAssetMetadata(&r.song, info)
	item.Title = r.song.Name
	item.Artist = r.song.ArtistName
	item.Album = r.song.AlbumName
	item.DurationMS = r.song.DurationInMillis
	item.ArtworkURL = firstNonEmpty(r.song.ArtworkURL, r.song.AlbumArtworkURL, item.ArtworkURL)
	item.HasLyrics = false
	_ = r.reporter.UpdateItem(ctx, item)

	// Start cover enrichment in parallel with audio transfer.
	r.startEnrich(ctx)

	dlStart := time.Now()
	var tempPath string
	var fileSize int64
	_, _, dlErr := retryValue(ctx, maxAttempts, retryBackoff, func(attempt int) (struct{}, error) {
		d.setItemAttempt(ctx, r.reporter, item, "download", attempt, clampAttempts(maxAttempts),
			fmt.Sprintf("Downloading uploaded audio (%d/%d)", attempt, clampAttempts(maxAttempts)))
		p, sz, derr := r.downloadUploadedFile(ctx, info.URL, d.cfg.Download.TempDir, set)
		if derr != nil {
			return struct{}{}, derr
		}
		tempPath, fileSize = p, sz
		return struct{}{}, nil
	}, func(failure retryFailure) {
		d.setRetryFailure(ctx, r.reporter, item, "download", "upload", failure)
		d.emitRetryEvent(ctx, r.reporter, r.job.ID, item, "download", "upload", failure)
	})
	if dlErr != nil {
		return wrapLocalStorageError(dlErr)
	}
	defer func() {
		if tempPath != "" {
			_ = os.Remove(tempPath)
		}
	}()
	r.timings.download += time.Since(dlStart)

	probed, probeErr := probeUploadedFile(tempPath, fileSize, info, r.song.DurationInMillis)
	if probeErr != nil {
		return wrapLocalStorageError(probeErr)
	}
	// Extra quality slots must only commit if the uploaded file satisfies the
	// slot's requested codec; never silently store a different codec in an
	// extra slot.
	if r.slot != nil && r.slot.Slot != domain.SlotMain {
		wantCodecs, cerr := r.slotCodecs()
		if cerr != nil {
			return cerr
		}
		if !uploadMatchesExtraSlot(wantCodecs, probed.codec) {
			return slotUnavailableError{err: fmt.Errorf("uploaded audio is %s, not %s", probed.codec, strings.Join(wantCodecs, "/"))}
		}
	}
	item.Codec = probed.codec
	d.setItemQuality(ctx, r.reporter, item, probed.bitDepth, probed.sampleRate, probed.bitrate)
	_ = r.reporter.Event(ctx, domain.Event{
		JobID: r.job.ID, ItemID: item.ID, Type: domain.EventCodecSelected, Phase: probed.codec,
		Payload: domain.MarshalEventPayload(*item, map[string]any{
			"codec_id": probed.codec, "bit_depth": probed.bitDepth, "sample_rate": probed.sampleRate, "bitrate": probed.bitrate,
		}),
	})

	outPath := r.target.outputPath(d.cfg, r.song, probed.codec, probed.quality)
	skipped, err := r.claimOutput(ctx, outPath, probed.quality)
	if err != nil {
		return wrapLocalStorageError(err)
	}
	if skipped {
		r.output.release()
		return nil
	}

	replaceOldPath := ""
	var replaceOldInfo os.FileInfo
	if r.target.replace && r.target.fixedPath != "" && filepath.Clean(r.target.fixedPath) != filepath.Clean(outPath) {
		replaceOldPath = r.target.fixedPath
		replaceOldInfo = r.target.fixedPathInfo
	}

	if probed.codec == "mp3" {
		if err := r.finalizeRawUpload(ctx, tempPath, outPath, probed, set); err != nil {
			r.output.release()
			return wrapLocalStorageError(err)
		}
		if _, statErr := os.Stat(tempPath); os.IsNotExist(statErr) {
			tempPath = ""
		}
	} else {
		staged := stagedFile{
			path:       tempPath,
			size:       fileSize,
			codec:      probed.codec,
			sampleRate: probed.sampleRate,
			bitDepth:   probed.bitDepth,
		}
		if err := d.finalizeTrackOutput(ctx, r.media, trackOutput{
			job: r.job, item: item, reporter: r.reporter, song: r.song, codec: probed.codec,
			quality: probed.quality, awaitEnrich: r.awaitEnrich, staged: staged, outPath: outPath,
			labels: uploadOutputLabels, allowALACRepair: probed.codec == "alac",
			timings: &r.timings,
		}, set); err != nil {
			r.output.release()
			return wrapLocalStorageError(err)
		}
		// finalizeTrackOutput committed tempPath (or its FLAC transcode) to outPath.
		if _, statErr := os.Stat(tempPath); os.IsNotExist(statErr) {
			tempPath = ""
		}
	}

	r.finishSupersededOutput(ctx, replaceOldPath, replaceOldInfo, outPath)

	outCodec := firstNonEmpty(item.Codec, probed.codec)
	r.completeUploadedItem(ctx, outCodec)
	return nil
}

func (r *trackRun) finalizeRawUpload(ctx context.Context, tempPath, outPath string, probed probedUploadAudio, set publishStage) error {
	_, coverBytes, err := r.awaitEnrich(ctx)
	if err != nil {
		return err
	}
	set(domain.ItemTagging, "tagging uploaded audio", nil)
	var cover []byte
	if r.d.cfg.Download.EmbedCover {
		cover = coverBytes
	}
	if err := writeMP3Tags(ctx, tempPath, r.song, cover, r.d.cfg.Download.DisabledTags); err != nil {
		return fmt.Errorf("tag uploaded mp3: %w", err)
	}
	if r.d.cfg.Download.CheckIntegrity {
		if _, _, ok := probeMP3File(tempPath, 0); !ok {
			return fmt.Errorf("%s: tagged mp3 has no valid MPEG Layer III audio frames", uploadOutputLabels.integrityFailed)
		}
	}
	set(domain.ItemSaving, "saving uploaded audio", nil)
	if err := r.media.mkdirAll(filepath.Dir(outPath)); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	commitStart := time.Now()
	size, err := r.media.commit(ctx, stagedFile{path: tempPath, codec: probed.codec}, outPath)
	if err != nil {
		return fmt.Errorf("%s: %w", uploadOutputLabels.commitErr, err)
	}
	r.timings.commit += time.Since(commitStart)
	r.item.Codec = probed.codec
	r.item.QualityLabel = probed.quality
	r.item.FileSize = size
	r.item.OutputPath = domain.AbsolutePath(outPath)
	r.item.BitDepth = probed.bitDepth
	r.item.SampleRate = probed.sampleRate
	r.item.Bitrate = probed.bitrate
	r.quality = probed.quality
	r.lastOutPath = outPath
	markSaved(&r.item.Progress)
	return nil
}

func uploadMatchesExtraSlot(wantCodecs []string, actual string) bool {
	for _, want := range wantCodecs {
		if want == actual {
			return true
		}
		if want == "alac" && actual == "flac" {
			return true
		}
	}
	return false
}

func (r *trackRun) completeUploadedItem(ctx context.Context, outCodec string) {
	item := &r.item
	item.Status = domain.ItemCompleted
	item.CodecFallback = nil
	item.QualityLabel = firstNonEmpty(item.QualityLabel, r.quality)
	r.quality = firstNonEmpty(r.quality, item.QualityLabel)
	item.StatusMessage = fmt.Sprintf("%s download completed", strings.ToUpper(outCodec))
	r.d.persistTerminal(ctx, r.reporter, item, func() domain.Event {
		return domain.Event{
			JobID: r.job.ID, ItemID: item.ID, Type: domain.EventItemCompleted, Message: item.StatusMessage,
			Payload: domain.MarshalEventPayload(*item, map[string]any{"codec": outCodec}),
		}
	})
	r.cover = nil
	r.output.release()
}
