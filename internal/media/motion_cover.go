package media

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"amdl/internal/applemusic"
	amhls "github.com/SyngUp/amcore-hiro-go/hls"
)

const (
	// maxMotionCoverBytes bounds one downloaded motion cover MP4 on disk.
	// Real Apple Music 2160x2160 HEVC loops measure up to ~65 MiB; 256 MiB
	// leaves wide headroom while protecting temp_dir from runaway playlists.
	maxMotionCoverBytes int64 = 256 << 20
)

type motionCoverTarget struct {
	variant string
	path    string
}

func motionCoverFilename(variant string) (string, error) {
	switch variant {
	case "square":
		return "cover.mp4", nil
	case "tall":
		return "cover_tall.mp4", nil
	default:
		return "", fmt.Errorf("unsupported motion cover variant %q", variant)
	}
}

func motionCoverURL(art applemusic.MotionArtwork, variant string) string {
	switch variant {
	case "square":
		return art.Square
	case "tall":
		return art.Tall
	default:
		return ""
	}
}

// saveAlbumMotionCovers saves the configured animated cover variants (cover.mp4
// and/or cover_tall.mp4) into albumDir. It is independent of
// catalog.motion_artwork_enabled and never fails audio downloads.
func (d *Downloader) saveAlbumMotionCovers(ctx context.Context, storefront, albumID, albumDir string, replace bool) error {
	if albumID == "" || albumDir == "" || len(d.cfg.Download.MotionCoverFiles) == 0 {
		return nil
	}
	return d.saveMotionCovers(ctx, albumDir, replace, func(resolveCtx context.Context) (applemusic.MotionArtwork, error) {
		return d.catalog.MotionArtworkViaWebToken(resolveCtx, storefront, albumID)
	})
}

// savePlaylistMotionCovers saves the configured animated cover variants into
// playlistDir for Apple Music catalog playlists that carry editorialVideo.
func (d *Downloader) savePlaylistMotionCovers(ctx context.Context, storefront, playlistID, playlistDir string, replace bool) error {
	if playlistID == "" || applemusic.IsLibraryPlaylistID(playlistID) || playlistDir == "" || len(d.cfg.Download.MotionCoverFiles) == 0 {
		return nil
	}
	return d.saveMotionCovers(ctx, playlistDir, replace, func(resolveCtx context.Context) (applemusic.MotionArtwork, error) {
		return d.catalog.PlaylistMotionArtworkViaWebToken(resolveCtx, storefront, playlistID)
	})
}

func (d *Downloader) saveMotionCovers(
	ctx context.Context,
	dir string,
	replace bool,
	resolve func(context.Context) (applemusic.MotionArtwork, error),
) error {
	targets := make([]motionCoverTarget, 0, len(d.cfg.Download.MotionCoverFiles))
	needsWork := false
	for _, variant := range d.cfg.Download.MotionCoverFiles {
		name, err := motionCoverFilename(variant)
		if err != nil {
			return err
		}
		path := filepath.Join(dir, name)
		targets = append(targets, motionCoverTarget{variant: variant, path: path})
		if d.standaloneCoverState != nil && d.standaloneCoverState.wasHandled(path) {
			continue
		}
		if !replace {
			if _, err := os.Stat(path); err == nil {
				if d.standaloneCoverState != nil {
					d.standaloneCoverState.markHandled(path)
				}
				continue
			}
		}
		needsWork = true
	}
	if !needsWork {
		return nil
	}

	art, _, err := retryValue(ctx, d.cfg.Download.MaxAttempts, retryBackoff, func(int) (applemusic.MotionArtwork, error) {
		return resolve(ctx)
	}, nil)
	if err != nil {
		// Record the failure as handled for this job so remaining tracks of the
		// same album do not hammer amp-api after exhausting the retry budget.
		if d.standaloneCoverState != nil && ctx.Err() == nil {
			for _, t := range targets {
				d.standaloneCoverState.markHandled(t.path)
			}
		}
		return fmt.Errorf("resolve motion cover: %w", err)
	}
	if art.IsZero() {
		if d.standaloneCoverState != nil {
			for _, t := range targets {
				d.standaloneCoverState.markHandled(t.path)
			}
		}
		return nil
	}

	var saveErrors []error
	for _, t := range targets {
		masterURL := motionCoverURL(art, t.variant)
		if err := d.ensureMotionCover(ctx, t.path, masterURL, replace); err != nil {
			saveErrors = append(saveErrors, fmt.Errorf("save motion cover (%s): %w", t.variant, err))
		}
	}
	return errors.Join(saveErrors...)
}

// ensureMotionCover writes the motion cover MP4 at path unless a file is
// already there, or overwrites it when replace is true. Like
// ensureStandaloneCover, it serializes concurrent writers targeting the same
// path via processOutputLocks and marks every outcome handled for the job.
func (d *Downloader) ensureMotionCover(ctx context.Context, path, masterURL string, replace bool) error {
	unlock, err := processOutputLocks.acquireContext(ctx, path)
	if err != nil {
		return err
	}
	defer unlock()

	if d.standaloneCoverState != nil {
		if d.standaloneCoverState.wasHandled(path) {
			return nil
		}
		defer d.standaloneCoverState.markHandled(path)
	}
	if !replace {
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if masterURL == "" {
		return nil
	}
	backend := d.backend()
	quality := d.cfg.Download.MotionCoverQuality
	_, _, err = retryValue(ctx, d.cfg.Download.MaxAttempts, retryBackoff, func(int) (struct{}, error) {
		return struct{}{}, backend.downloadMotionCover(ctx, masterURL, path, quality)
	}, nil)
	return err
}

// selectMotionVariant chooses one video rendition from a parsed HLS master
// playlist according to download.motion_cover_quality, delegating to
// amcore-hiro-go/hls.SelectVideoVariant.
func selectMotionVariant(variants []amhls.VideoVariant, quality string) (amhls.VideoVariant, bool) {
	switch quality {
	case "balanced":
		return amhls.SelectVideoVariant(variants, amhls.VideoPreferBalanced)
	case "h264":
		return amhls.SelectVideoVariant(variants, amhls.VideoPreferH264)
	default:
		return amhls.SelectVideoVariant(variants, amhls.VideoPreferHEVC)
	}
}

type motionNonRetryableError struct{ err error }

func (e motionNonRetryableError) Error() string      { return e.err.Error() }
func (e motionNonRetryableError) Unwrap() error      { return e.err }
func (e motionNonRetryableError) NonRetryable() bool { return true }

// downloadMotionCoverFile resolves masterURL via amcore-hiro-go/hls, streams
// the selected unencrypted fMP4 rendition into temp_dir, and commits it
// atomically to destPath.
func (d *Downloader) downloadMotionCoverFile(ctx context.Context, masterURL, destPath, quality string) error {
	httpClient := d.http
	if httpClient == nil {
		httpClient = newHTTPClient()
	}
	playlistGate := d.coverGate
	masterBody, err := downloadText(ctx, httpClient, masterURL, playlistGate)
	if err != nil {
		return fmt.Errorf("fetch motion master playlist: %w", err)
	}
	variants, err := amhls.ParseVideoMaster(masterBody, masterURL)
	if err != nil {
		return motionNonRetryableError{fmt.Errorf("parse motion master playlist: %w", err)}
	}
	selected, ok := selectMotionVariant(variants, quality)
	if !ok {
		return motionNonRetryableError{errors.New("motion master playlist has no playable video rendition")}
	}
	mediaBody, err := downloadText(ctx, httpClient, selected.URI, playlistGate)
	if err != nil {
		return fmt.Errorf("fetch motion media playlist: %w", err)
	}
	media, err := amhls.ParseVideoMedia(mediaBody, selected.URI)
	if err != nil {
		return motionNonRetryableError{fmt.Errorf("parse motion media playlist: %w", err)}
	}

	tempDir := d.cfg.Download.TempDir
	if tempDir == "" {
		tempDir = filepath.Dir(destPath)
	}
	if err := os.MkdirAll(tempDir, 0o755); err != nil {
		return fmt.Errorf("create motion cover temp dir: %w", err)
	}
	tmp, err := os.CreateTemp(tempDir, "motion-*.mp4")
	if err != nil {
		return fmt.Errorf("create motion cover temp file: %w", err)
	}
	tmpPath := tmp.Name()
	// Always remove tmpPath on return: on same-FS rename it is already gone
	// (ENOENT), while on cross-FS copyIntoPlace the source temp file stays
	// behind and must be cleaned up here.
	defer os.Remove(tmpPath)

	downloadErr := func() error {
		if d.motionCoverLimit != nil {
			release, err := d.motionCoverLimit.Acquire(ctx)
			if err != nil {
				_ = tmp.Close()
				return err
			}
			defer release()
		}

		bw := bufio.NewWriterSize(tmp, transferBufferBytes)
		written, err := amhls.DownloadVideoMedia(ctx, media, bw, amhls.VideoDownloadOptions{
			HTTPClient:   httpClient,
			MaxFileBytes: maxMotionCoverBytes,
			StallTimeout: mediaStallTimeout,
		})
		if err != nil {
			_ = tmp.Close()
			if errors.Is(err, amhls.ErrVideoTooLarge) || errors.Is(err, amhls.ErrNoSegments) {
				return motionNonRetryableError{err}
			}
			return err
		}
		if written == 0 {
			_ = tmp.Close()
			return errors.New("motion cover download produced empty file")
		}
		if err := bw.Flush(); err != nil {
			_ = tmp.Close()
			return fmt.Errorf("flush motion cover temp file: %w", err)
		}
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			return fmt.Errorf("sync motion cover temp file: %w", err)
		}
		if err := tmp.Close(); err != nil {
			return fmt.Errorf("close motion cover temp file: %w", err)
		}
		return nil
	}()
	if downloadErr != nil {
		return downloadErr
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return fmt.Errorf("create motion cover dir: %w", err)
	}
	if err := finalizeToOutput(ctx, tmpPath, destPath, d.commitLimit); err != nil {
		return fmt.Errorf("commit motion cover: %w", err)
	}
	return nil
}
