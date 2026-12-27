package media

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"amdl/internal/applemusic"
	"amdl/internal/config"
	"amdl/internal/db"
	"amdl/internal/domain"
	"amdl/internal/format"
	"amdl/internal/jobs"
	"amdl/internal/logging"
	"amdl/internal/pathformat"
)

const (
	// standaloneCoverGraceTimeout is how long an audio run waits for its
	// parallel standalone cover writes (cover.<ext>, artist.<ext>, motion
	// covers) after all audio tracks have finished before detaching the
	// remaining cover work into d.background. Normal cover writes finish in
	// <1s while audio is still transferring; a slow CDN edge on artist artwork
	// must never stall job completion.
	standaloneCoverGraceTimeout = 2 * time.Second
	// standaloneCoverBackgroundTimeout bounds detached standalone cover writes
	// after an audio run completes and detaches them so a wedged upstream
	// cannot hold a background goroutine indefinitely. Aligned with
	// DefaultCoverMaxTotalBudget so slow-but-steady 5000x5000 PNG downloads can
	// finish cleanly in the background.
	standaloneCoverBackgroundTimeout = applemusic.DefaultCoverMaxTotalBudget
)

var errStandaloneCoverTimeout = errors.New("standalone cover background timeout")

func (d *Downloader) coverGraceTimeout() time.Duration {
	if d.standaloneCoverGrace > 0 {
		return d.standaloneCoverGrace
	}
	return standaloneCoverGraceTimeout
}

func (d *Downloader) coverBackgroundTimeout() time.Duration {
	if d.standaloneCoverBackground > 0 {
		return d.standaloneCoverBackground
	}
	return standaloneCoverBackgroundTimeout
}

// processRecordRun runs a run of a record in the order
// jobs.RecordReporter states: resolve the record in its storefront (its pin,
// else the default account's) and hand the read to the store, plan the run
// from the records, then carry each planned slot through the pipeline and
// report its outcome.
func (d *Downloader) processRecordRun(ctx context.Context, job domain.Job, reporter jobs.Reporter) error {
	record, ok := reporter.(jobs.RecordReporter)
	if !ok {
		return fmt.Errorf("run %s downloads %s %s, but its reporter keeps no records", job.ID, job.ResourceKind, job.ResourceID)
	}
	if job.ResourceKind != domain.ResourceAlbum && job.ResourceKind != domain.ResourcePlaylist && job.ResourceKind != domain.ResourceMusicVideo {
		return fmt.Errorf("run %s: unknown record kind %q", job.ID, job.ResourceKind)
	}
	pin, err := record.RecordPin(ctx, job.ResourceKind, job.ResourceID)
	if err != nil {
		return err
	}
	storefront, err := d.RunStorefront(ctx, pin)
	if err != nil {
		return err
	}
	which := "the account storefront"
	if pin != "" {
		which = "the record's pinned storefront"
	}
	// A pinned record is read in the storefront its add named, so the
	// account of that storefront decrypts it; an unpinned one in the default
	// account's.
	if err := d.validateStorefront(ctx, storefront, which); err != nil {
		return err
	}
	d.storefront = storefront
	parsed := applemusic.ParsedURL{Raw: job.Input, Type: applemusic.URLType(job.ResourceKind), Storefront: storefront, ID: job.ResourceID}
	job.Type = string(job.ResourceKind)
	job.Storefront = storefront
	if err := reporter.SetJob(ctx, &job); err != nil {
		return err
	}

	resolveSpan := logging.BeginPerfSpan(ctx, d.logger, "record_resolve", "detail", string(parsed.Type))
	resolved, err := d.resolveRecord(ctx, job, &parsed, record, reporter)
	resolveSpan.End()
	if err != nil {
		return err
	}
	releaseClaims, err := d.preparePlacements(ctx, &resolved)
	if err != nil {
		return err
	}
	defer releaseClaims()
	if parsed.Storefront != storefront {
		// Found in another account's storefront (resolveRecord): the run reads
		// and decrypts it there.
		d.storefront = parsed.Storefront
		job.Storefront = parsed.Storefront
	}
	planSpan := logging.BeginPerfSpan(ctx, d.logger, "plan_run")
	plan, err := record.PlanRun(ctx, job)
	planSpan.End()
	if err != nil {
		return err
	}
	// Every item of the run, also one a recovered run kept from before the
	// restart outside its new plan.
	items, err := reporter.ListItems(ctx, job.ID)
	if err != nil {
		return err
	}
	job.TotalItems = len(items)
	describeJob(&job, resolved)
	if err := reporter.SetJob(ctx, &job); err != nil {
		return err
	}
	message := string(parsed.Type)
	if err := reporter.Event(ctx, domain.Event{JobID: job.ID, Type: domain.EventResolvedInput, Message: message, Payload: domain.MarshalEventPayload(job, map[string]any{"message": message})}); err != nil {
		return err
	}
	if plan.Scope == jobs.ScopeCovers {
		// A covers reset writes over the files there.
		return d.saveRecordCovers(ctx, job, parsed, resolved, record, reporter, true)
	}
	d.startMotionArtworkBackfill(ctx, job.ID, parsed, resolved.Tracks, reporter)
	if len(plan.Slots) == 0 {
		return nil
	}
	runs, err := d.slotRuns(job, plan, items, parsed, resolved, record, reporter)
	if err != nil {
		return err
	}
	var (
		coverDone       chan error
		cancelCover     context.CancelCauseFunc
		coverDetached   bool
		stopCoverWarmup func()
		alreadyOnDisk   []bool
	)
	if plan.Scope != jobs.ScopeLyrics {
		alreadyOnDisk = make([]bool, len(runs))
		for i, run := range runs {
			alreadyOnDisk[i] = run.isAlreadyOnDisk()
		}
	}
	if plan.Scope == jobs.ScopeAudio {
		var flushRoutes func()
		ctx, flushRoutes = d.attachRouteTracker(ctx, job.ID, reporter)
		defer flushRoutes()
		plannedTracks := make([]applemusic.Song, 0, len(runs))
		for i, run := range runs {
			if !alreadyOnDisk[i] {
				plannedTracks = append(plannedTracks, run.initial)
			}
		}
		if len(plannedTracks) > 0 {
			var closeEAFP func()
			ctx, closeEAFP = d.attachCrossRegionEAFP(ctx, parsed.Storefront, plannedTracks)
			defer closeEAFP()
		}
		stopCoverWarmup = d.prefetchEmbeddedCoversForTracks(ctx, parsed.Type, plannedTracks, resolved.ArtworkURL)
		defer stopCoverWarmup()

		if parsed.Type != applemusic.TypeVideo {
			// Detach cancellation from ctx so a slow standalone cover (such as
			// saveArtistCover on a degraded CDN edge) can finish in d.background
			// after all audio tracks complete, while explicit job cancellation or
			// shutdown still cancels it promptly below. The background timeout only
			// starts once audio finishes and cover writes detach, so a long album
			// download never causes the cover deadline to expire mid-run.
			var coverCtx context.Context
			coverCtx, cancelCover = context.WithCancelCause(context.WithoutCancel(ctx))
			defer func() {
				if !coverDetached {
					cancelCover(nil)
				}
			}()
			coverDone = make(chan error, 1)
			go func() {
				coverDone <- d.saveRecordCovers(coverCtx, job, parsed, resolved, record, reporter, false)
			}()
		}
	}
	stopPrefetch := func() {}
	if plan.Scope == jobs.ScopeLyrics {
		var needMeta []applemusic.Song
		for _, run := range runs {
			run.lyricsOnly = true
			if !run.initial.HasLyrics {
				// Lyrics resets re-check song metadata when the album read
				// reported no lyrics, so do not short-circuit on
				// ExtendedAssetURLsResolved in prefetch or per-track resolve.
				run.initial.ExtendedAssetURLsResolved = false
				needMeta = append(needMeta, run.initial)
			}
		}
		if len(needMeta) > 1 && len(runs) > 0 {
			metaSpan := logging.BeginPerfSpan(ctx, d.logger, "prefetch_metadata", "tracks", len(needMeta))
			stopPrefetch = runs[0].metadata.startPrefetchPipeline(ctx, needMeta, parsed.Type, parsed.Type == applemusic.TypePlaylist, d.trackLookaheadLimit())
			metaSpan.End()
		}
	} else if len(runs) > 1 {
		// Batch-prefetch song metadata (and playlist albums) only for tracks
		// that will not be immediately adopted from disk.
		metadata := runs[0].metadata
		needed := make([]applemusic.Song, 0, len(runs))
		for i, run := range runs {
			if !alreadyOnDisk[i] {
				needed = append(needed, run.initial)
			}
		}
		metaSpan := logging.BeginPerfSpan(ctx, d.logger, "prefetch_metadata", "tracks", len(needed))
		stopPrefetch = metadata.startPrefetchPipeline(ctx, needed, parsed.Type, parsed.Type == applemusic.TypePlaylist, d.trackLookaheadLimit())
		metaSpan.End()
	}
	defer stopPrefetch()
	if plan.Scope == jobs.ScopeAudio && parsed.Type == applemusic.TypeAlbum && d.cfg.Download.ReplayGain == config.ReplayGainAlbum {
		d.albumRG = newAlbumReplayGainCollector()
	}
	log := logging.FromContext(ctx, d.logger)
	var completion *jobCompletionTracker
	if plan.Scope == jobs.ScopeAudio {
		completion, ctx = attachJobCompletionTracker(ctx, len(runs))
	}
	runErr := runTrackTasksBounded(ctx, log, len(runs), make([]bool, len(runs)), d.trackLookaheadLimit(), false, func(trackCtx context.Context, i int) error {
		// Don't retain a completed run's enriched song and lyrics through
		// the plan slice until the slowest track finishes.
		defer func() {
			completion.markFinished(i)
			runs[i] = nil
		}()
		trackCtx = completion.withTrack(trackCtx, i)
		err := d.runLogged(trackCtx, runs[i])
		if errors.As(err, new(slotUnavailableError)) {
			// Not offered is an outcome, not a failure of the run.
			return nil
		}
		return err
	})
	stopPrefetch()
	if runErr == nil && ctx.Err() == nil && d.albumRG != nil {
		d.finalizeAlbumReplayGain(ctx, job, resolved, record)
	}
	if coverDone != nil {
		if ctx.Err() != nil {
			cancelCover(ctx.Err())
			<-coverDone
			return runErr
		}
		grace := time.NewTimer(d.coverGraceTimeout())
		select {
		case coverErr := <-coverDone:
			grace.Stop()
			cancelCover(nil)
			if coverErr != nil {
				log.Warn("standalone cover writes ended with error", "job_id", job.ID, "error", coverErr)
			}
		case <-grace.C:
			// Audio tracks have all finished; do not stall job completion on a
			// slow standalone cover. Hand ownership to d.background with a
			// bounded post-detach timeout so shutdown drains it cleanly while
			// the job completes immediately.
			log.Info("standalone cover writes still in flight after audio completed; detaching to background",
				"job_id", job.ID, "grace", d.coverGraceTimeout())
			coverDetached = true
			doneCh, cancelFn := coverDone, cancelCover
			bgTimeout := d.coverBackgroundTimeout()
			detach := func() {
				timer := time.AfterFunc(bgTimeout, func() {
					cancelFn(errStandaloneCoverTimeout)
				})
				defer timer.Stop()
				defer cancelFn(nil)
				<-doneCh
			}
			if d.background != nil {
				d.background.Go(detach)
			} else {
				go detach()
			}
		}
	}
	return runErr
}

// resolveRecord makes the run's required read of its record and stores it
// (ApplyAlbumRead, ApplyPlaylistRead). A 404 in the run's storefront tries
// the storefronts of the other logged-in accounts the wrapper serves, in
// account order; the first that has the record becomes its pin and
// parsed's storefront. Found nowhere, the record is marked not_in_storefront
// and the run fails without counting a failure against any slot.
func (d *Downloader) resolveRecord(ctx context.Context, job domain.Job, parsed *applemusic.ParsedURL, record jobs.RecordReporter, reporter jobs.Reporter) (resolvedCollection, error) {
	if parsed.Type == applemusic.TypeVideo {
		readMV := func(storefront string) (applemusic.Song, error) {
			return d.resolveMusicVideo(ctx, storefront, parsed.ID)
		}
		song, _, err := retryValue(ctx, d.cfg.Download.MaxAttempts, retryBackoff, func(int) (applemusic.Song, error) {
			return readMV(parsed.Storefront)
		}, func(failure retryFailure) {
			d.emitRetryEvent(ctx, reporter, job.ID, nil, "resolve_tracks", "", failure)
		})
		if err != nil && ctx.Err() == nil && isCatalogNotFound(err) {
			for _, other := range d.otherStorefronts(parsed.Storefront) {
				if d.validateStorefront(ctx, other, "another account's storefront") != nil {
					continue
				}
				found, otherErr := readMV(other)
				if otherErr != nil {
					continue
				}
				if pinErr := record.SetRecordPin(ctx, job.ResourceKind, job.ResourceID, other); pinErr != nil {
					return resolvedCollection{}, errors.Join(err, pinErr)
				}
				logging.FromContext(ctx, d.logger).Info("record found in another account's storefront; pinned there",
					"from", parsed.Storefront, "to", other)
				parsed.Storefront, song, err = other, found, nil
				break
			}
		}
		if err != nil {
			if ctx.Err() == nil && isCatalogNotFound(err) {
				if stateErr := record.SetCatalogState(ctx, job.ResourceKind, job.ResourceID, domain.CatalogNotInStorefront); stateErr != nil {
					return resolvedCollection{}, errors.Join(err, stateErr)
				}
			}
			return resolvedCollection{}, err
		}
		if song.ID == "" {
			song.ID = parsed.ID
		}
		if err := record.ApplyMusicVideoRead(ctx, musicVideoRead(song, parsed.Storefront)); err != nil {
			return resolvedCollection{}, fmt.Errorf("store the read of music video %s: %w", parsed.ID, err)
		}
		return musicVideoCollection(song), nil
	}
	read := func(storefront string) (applemusic.Collection, error) {
		if parsed.Type == applemusic.TypeAlbum {
			if applemusic.IsLibraryAlbumID(parsed.ID) {
				return d.readLibraryAlbum(ctx, storefront, parsed.ID)
			}
			return d.catalog.Album(ctx, storefront, parsed.ID)
		}
		if applemusic.IsLibraryPlaylistID(parsed.ID) {
			return d.readLibraryPlaylist(ctx, storefront, parsed.ID)
		}
		return d.catalog.Playlist(ctx, storefront, parsed.ID, d.tokens.PlaylistCoverTokenWait(ctx, storefront, parsed.ID))
	}
	collection, _, err := retryValue(ctx, d.cfg.Download.MaxAttempts, retryBackoff, func(int) (applemusic.Collection, error) {
		return read(parsed.Storefront)
	}, func(failure retryFailure) {
		d.emitRetryEvent(ctx, reporter, job.ID, nil, "resolve_tracks", "", failure)
	})
	if err != nil && ctx.Err() == nil && isCatalogNotFound(err) && !applemusic.IsLibraryAlbumID(parsed.ID) && !applemusic.IsLibraryPlaylistID(parsed.ID) {
		for _, other := range d.otherStorefronts(parsed.Storefront) {
			if d.validateStorefront(ctx, other, "another account's storefront") != nil {
				continue
			}
			found, otherErr := read(other)
			if otherErr != nil {
				continue
			}
			if pinErr := record.SetRecordPin(ctx, job.ResourceKind, job.ResourceID, other); pinErr != nil {
				return resolvedCollection{}, errors.Join(err, pinErr)
			}
			logging.FromContext(ctx, d.logger).Info("record found in another account's storefront; pinned there",
				"from", parsed.Storefront, "to", other)
			parsed.Storefront, collection, err = other, found, nil
			break
		}
	}
	if err != nil {
		if ctx.Err() == nil && isCatalogNotFound(err) {
			if stateErr := record.SetCatalogState(ctx, job.ResourceKind, job.ResourceID, domain.CatalogNotInStorefront); stateErr != nil {
				return resolvedCollection{}, errors.Join(err, stateErr)
			}
		}
		return resolvedCollection{}, err
	}
	if parsed.Type == applemusic.TypeAlbum {
		if collection.ID == "" {
			collection.ID = parsed.ID
		}
		if err := record.ApplyAlbumRead(ctx, albumRead(collection, parsed.Storefront)); err != nil {
			return resolvedCollection{}, fmt.Errorf("store the read of album %s: %w", parsed.ID, err)
		}
		return albumCollection(collection), nil
	}
	if collection.ID == "" {
		collection.ID = parsed.ID
	}
	if err := record.ApplyPlaylistRead(ctx, playlistRead(collection, parsed.Storefront)); err != nil {
		return resolvedCollection{}, fmt.Errorf("store the read of playlist %s: %w", parsed.ID, err)
	}
	return playlistCollection(collection), nil
}

// saveRecordCovers writes the record's standalone covers, as configured, and
// stores their states: cover.<ext> of an album or playlist and artist.<ext>
// of an album. Without replace a file already there is kept (the write-time
// stat); a covers reset writes over it. A failed cover never fails the run;
// the error is ctx's.
func (d *Downloader) saveRecordCovers(ctx context.Context, job domain.Job, parsed applemusic.ParsedURL, resolved resolvedCollection, record jobs.RecordReporter, reporter jobs.Reporter, replace bool) error {
	cfg := d.cfg.Download
	failed := func(phase string, err error) domain.CoverState {
		eventCtx := ctx
		if ctx.Err() != nil {
			if !errors.Is(context.Cause(ctx), errStandaloneCoverTimeout) {
				return ""
			}
			var cancel context.CancelFunc
			eventCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), terminalWriteTimeout)
			defer cancel()
		}
		logging.FromContext(eventCtx, d.logger).Warn("standalone cover save failed; continuing",
			"phase", phase, "error", err)
		_ = reporter.Event(eventCtx, domain.Event{JobID: job.ID, Type: domain.EventStandaloneCoverFailed, Phase: phase, Message: err.Error()})
		return domain.CoverFailed
	}
	cover, artist := domain.CoverOff, domain.CoverOff
	switch {
	case len(resolved.Tracks) == 0:
		return nil
	case parsed.Type == applemusic.TypePlaylist:
		artist = ""
		if cfg.SavePlaylistCover || len(cfg.MotionCoverFiles) > 0 {
			first := resolved.Tracks[0]
			if playlistFolderNeedsAlbumArtist(d.cfg.Download.PlaylistPathFormat) && first.AlbumArtist == "" && len(first.AlbumArtists) == 0 && first.ID != "" {
				if enriched, err := newTrackMetadataResolver(d, parsed.Storefront).song(ctx, first, applemusic.TypePlaylist); err == nil && enriched.ID != "" {
					first = enriched
				}
			}
			folder := collectionFolderPathWithRules(d.cfg, d.activeRules, first, parsed.Type, resolved.Name, resolved.ID)
			var wg sync.WaitGroup
			if cfg.SavePlaylistCover {
				cover = domain.CoverDone
				wg.Add(1)
				go func() {
					defer wg.Done()
					span := logging.BeginPerfSpan(ctx, d.logger, "save_playlist_cover")
					if err := d.savePlaylistCover(ctx, resolved.ArtworkURL, folder, replace); err != nil {
						cover = failed("playlist_cover", err)
						span.End("err", err.Error())
					} else {
						span.End()
					}
				}()
			}
			if len(cfg.MotionCoverFiles) > 0 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					span := logging.BeginPerfSpan(ctx, d.logger, "save_motion_cover")
					if err := d.savePlaylistMotionCovers(ctx, parsed.Storefront, resolved.ID, folder, replace); err != nil {
						failed("motion_cover", err)
						span.End("err", err.Error())
					} else {
						span.End()
					}
				}()
			}
			wg.Wait()
		}
	case len(resolved.Placements) > 0:
		placement := resolved.Placements[0]
		albumDir, artistDir := libraryPlacementCoverDirs(d.cfg, placement)
		song := resolved.Tracks[0]
		song.AlbumArtworkURL = firstNonEmpty(song.AlbumArtworkURL, placement.Album.ArtworkURL)
		var wg sync.WaitGroup
		if cfg.SaveAlbumCover {
			cover = domain.CoverDone
			wg.Add(1)
			go func() {
				defer wg.Done()
				span := logging.BeginPerfSpan(ctx, d.logger, "save_album_cover")
				if err := d.saveAlbumCover(ctx, song, albumDir, replace); err != nil {
					cover = failed("album_cover", err)
					span.End("err", err.Error())
				} else {
					span.End()
				}
			}()
		}
		if cfg.SaveArtistCover && artistDir != "" {
			artist = domain.CoverDone
			wg.Add(1)
			go func() {
				defer wg.Done()
				span := logging.BeginPerfSpan(ctx, d.logger, "save_artist_cover")
				if err := d.saveArtistCover(ctx, song, parsed.Storefront, artistDir, replace); err != nil {
					artist = failed("artist_cover", err)
					span.End("err", err.Error())
				} else {
					span.End()
				}
			}()
		}
		if len(cfg.MotionCoverFiles) > 0 && placement.Album.ID != "" {
			wg.Add(1)
			go func() {
				defer wg.Done()
				span := logging.BeginPerfSpan(ctx, d.logger, "save_motion_cover")
				if err := d.saveAlbumMotionCovers(ctx, parsed.Storefront, placement.Album.ID, albumDir, replace); err != nil {
					failed("motion_cover", err)
					span.End("err", err.Error())
				} else {
					span.End()
				}
			}()
		}
		wg.Wait()
	}
	stateCtx := ctx
	if err := ctx.Err(); err != nil {
		if !errors.Is(context.Cause(ctx), errStandaloneCoverTimeout) {
			return err
		}
		var cancel context.CancelFunc
		stateCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), terminalWriteTimeout)
		defer cancel()
	}
	if err := record.SetCoverStates(stateCtx, job.ResourceKind, job.ResourceID, cover, artist); err != nil {
		logging.FromContext(ctx, d.logger).Error("record the cover states", "job_id", job.ID, "error", err)
	}
	return nil
}

func playlistFolderNeedsAlbumArtist(pattern string) bool {
	segments := strings.Split(pattern, "/")
	if len(segments) < 2 {
		return false
	}
	for _, segment := range segments[:len(segments)-1] {
		if pathformat.References(segment, "PrimaryAlbumArtist", "AlbumArtist") {
			return true
		}
	}
	return false
}

// isCatalogNotFound reports a catalog read Apple answered 404.
func isCatalogNotFound(err error) bool {
	var notFound interface{ NotFound() bool }
	return errors.As(err, &notFound) && notFound.NotFound()
}

// albumRead is an album read as the store keeps it. Each track gets the
// number {SongNumber} takes (albumSongNumbers), so a withheld track keeps its
// gap.
func albumRead(album applemusic.Collection, storefront string) db.AlbumRead {
	numbers := albumSongNumbers(album.Tracks)
	read := db.AlbumRead{
		Album: domain.Album{
			ID: album.ID, Name: album.Name, ArtistName: album.Artist, ArtistID: album.ArtistID, ArtistURL: album.ArtistURL,
			ReleaseDate: album.ReleaseDate, Genre: applemusic.PrimaryGenre(album.GenreNames), ContentRating: album.ContentRating,
			Artwork:           domain.Artwork{URL: album.ArtworkURL, Colors: artworkColors(album.ArtworkColors)},
			ReleaseTrackCount: album.TrackCount,
		},
		Tracks:     make([]domain.Track, 0, len(album.Tracks)),
		Storefront: storefront,
	}
	for i, t := range album.Tracks {
		if read.Album.UPC == "" {
			read.Album.UPC = t.UPC
		}
		var trackArtwork string
		if t.IsMusicVideo() {
			trackArtwork = t.ArtworkURL
		}
		read.Tracks = append(read.Tracks, domain.Track{
			AlbumID: album.ID, SongID: t.ID, Kind: string(t.MediaKind()), DiscNumber: t.DiscNumber, TrackNumber: t.TrackNumber, SongNumber: numbers[i],
			Name: t.Name, ArtistName: t.ArtistName, ArtworkURL: trackArtwork, DurationMS: t.DurationInMillis, HasLyrics: t.HasLyrics, ISRC: t.ISRC,
		})
	}
	return read
}

// playlistRead is a playlist read as the store keeps it. Each song keeps its
// 1-based place in the list Apple returned, its {SongNumber}, so a song
// listed twice is kept once, at its first place, and the songs after it keep
// their numbers.
func playlistRead(playlist applemusic.Collection, storefront string) db.PlaylistRead {
	read := db.PlaylistRead{
		Playlist: domain.Playlist{
			ID: playlist.ID, Name: playlist.Name, CuratorName: playlist.Artist,
			Artwork: domain.Artwork{URL: playlist.ArtworkURL, Colors: artworkColors(playlist.ArtworkColors)},
		},
		Tracks:     make([]domain.PlaylistTrack, 0, len(playlist.Tracks)),
		Storefront: storefront,
	}
	seen := make(map[string]bool, len(playlist.Tracks))
	for i, t := range playlist.Tracks {
		if t.ID == "" || seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		var trackArtwork string
		if t.IsMusicVideo() {
			trackArtwork = t.ArtworkURL
		}
		avail := domain.Available
		if t.Unavailable {
			avail = domain.Unavailable
		}
		read.Tracks = append(read.Tracks, domain.PlaylistTrack{
			PlaylistID: playlist.ID, SongID: t.ID, Kind: string(t.MediaKind()), Position: i + 1, Name: t.Name, ArtistName: t.ArtistName, AlbumName: t.AlbumName,
			ArtworkURL: trackArtwork, DurationMS: t.DurationInMillis, HasLyrics: t.HasLyrics, Availability: avail,
		})
	}
	return read
}

func musicVideoRead(song applemusic.Song, storefront string) db.MusicVideoRead {
	artworkURL, colors := song.DisplayArtwork()
	return db.MusicVideoRead{
		MusicVideo: domain.MusicVideo{
			ID:            song.ID,
			Name:          song.Name,
			ArtistName:    song.ArtistName,
			ArtistID:      song.ArtistID,
			ArtistURL:     song.ArtistURL,
			AlbumName:     song.AlbumName,
			AlbumID:       song.AlbumID,
			ReleaseDate:   song.ReleaseDate,
			Genre:         applemusic.PrimaryGenre(song.GenreNames),
			DurationMS:    song.DurationInMillis,
			ISRC:          song.ISRC,
			ContentRating: song.ContentRating,
			Artwork:       domain.Artwork{URL: artworkURL, Colors: artworkColors(colors)},
		},
		Storefront: storefront,
	}
}

func artworkColors(c applemusic.ArtworkColors) domain.ArtworkColors {
	return domain.ArtworkColors{Bg: c.BgColor, Text1: c.TextColor1, Text2: c.TextColor2, Text3: c.TextColor3, Text4: c.TextColor4}
}

// slotRuns builds the track run of every planned slot, on the run item
// PlanRun made for it (one of items).
func (d *Downloader) slotRuns(job domain.Job, plan jobs.Plan, items []domain.JobItem, parsed applemusic.ParsedURL, resolved resolvedCollection, record jobs.RecordReporter, reporter jobs.Reporter) ([]*trackRun, error) {
	itemsByID := make(map[string]domain.JobItem, len(items))
	for _, item := range items {
		itemsByID[item.ID] = item
	}
	listed := make(map[string]int, len(resolved.Tracks))
	for i, track := range resolved.Tracks {
		if _, seen := listed[track.ID]; !seen {
			listed[track.ID] = i
		}
	}
	metadata := newTrackMetadataResolver(d, parsed.Storefront)
	owner := resumeOwner(job)
	runs := make([]*trackRun, 0, len(plan.Slots))
	for _, slot := range plan.Slots {
		item, ok := itemsByID[slot.ItemID]
		if !ok {
			return nil, fmt.Errorf("run %s has no item %s for song %s slot %s", job.ID, slot.ItemID, slot.SongID, slot.Slot)
		}
		i, ok := listed[slot.SongID]
		if !ok {
			// PlanRun reads the list this run just stored, so this is a
			// defect, not a catalog change.
			return nil, fmt.Errorf("planned song %s is not in the track list of %s %s", slot.SongID, job.ResourceKind, job.ResourceID)
		}
		target := trackTarget{
			storefront: parsed.Storefront, collectionType: parsed.Type, collectionName: resolved.Name,
			collectionID: resolved.ID, collectionIndex: max(1, slot.Position),
			pathRules: d.activeRules,
			fixedPath: slot.FixedPath, extra: slot.Slot != domain.SlotMain, mainPath: slot.MainPath, replace: slot.Replace,
		}
		if target.replace && target.fixedPath != "" {
			target.fixedPathInfo = snapshotSupersededFile(target.fixedPath)
		}
		if i < len(resolved.Placements) {
			placement := resolved.Placements[i]
			target.collectionIndex = placement.Number
			target.placement = &placement
			target.albumDir, target.artistDir = libraryPlacementCoverDirs(d.cfg, placement)
		}
		metadata.planTrack(slot.SongID)
		run := d.newTrackRun(job, item, resolved.Tracks[i], target, metadata, reporter)
		run.slot = &slot
		run.record = record
		run.owner = owner
		runs = append(runs, run)
	}
	return runs, nil
}

// slotCodecs is the codec order of a planned slot: the main slot's stored
// choice, else the effective quality_priority, each with codec_alternative as
// configuredCodecs applies it; another quality's one codec on its own.
func (r *trackRun) slotCodecs() ([]string, error) {
	cfg := r.d.cfg.Download
	if r.slot == nil {
		return configuredCodecs(cfg)
	}
	codecs, err := format.PlanSlotCodecs(r.slot.Slot, r.slot.QualityPriority, cfg.QualityPriority, cfg.CodecAlternative, r.slot.ExcludedCodecs)
	if errors.Is(err, format.ErrSlotQualityConflict) {
		return nil, nonRetryableError{err: fmt.Errorf("%w: all candidate codecs already exist in secondary quality slots", db.ErrQualityPresent)}
	}
	return codecs, err
}

// slotUnavailableError is a slot that cannot be fulfilled without counting as
// a download failure: either every codec attempt found the codec missing from
// the track's manifest, or Apple Music does not offer the track for streaming
// in this storefront due to rights/regional restrictions (rightsRestricted).
type slotUnavailableError struct {
	err              error
	rightsRestricted bool
}

func (e slotUnavailableError) Error() string { return e.err.Error() }

func (e slotUnavailableError) Unwrap() error { return e.err }

// reportSlot reports the outcome of a planned slot once its track run ended:
// done with the file that landed or was adopted, unavailable, or failed. A
// stopped run (pause, cancel, shutdown) reports nothing; the manager puts its
// running slots back to pending. A slot that ends done or given up drops its
// resume checkpoint.
func (r *trackRun) reportSlot(ctx context.Context, err error) {
	if r.slot == nil || r.record == nil {
		return
	}
	if r.lyricsOnly {
		r.reportLyrics(ctx, err)
		return
	}
	finished := err == nil && (r.item.Status == domain.ItemCompleted || r.item.Status == domain.ItemSkipped)
	// A file that landed is reported even when the pause came right after it.
	if !finished && ctx.Err() != nil {
		return
	}
	key := r.slot.FileKey
	log := logging.FromContext(ctx, r.d.logger).With("job_id", r.job.ID, "song_id", key.SongID, "slot", key.Slot)
	switch {
	case finished:
		out := db.FileOutcome{
			Path: r.item.OutputPath, FileSize: r.item.FileSize, LyricsState: r.item.LyricsStatus,
		}
		if r.item.Codec == "alac" || r.item.Codec == "flac" {
			out.ALACDamage = r.item.ALACDamage.Clone()
		}
		if r.item.Status == domain.ItemCompleted && r.item.CodecFallback.HasFallback() {
			out.CodecFallback = r.item.CodecFallback.Clone()
		}
		// An adopted file's quality is the one adoptExisting left on the item.
		out.Codec, out.QualityLabel = r.item.Codec, firstNonEmpty(r.item.QualityLabel, r.quality)
		out.BitDepth, out.SampleRate, out.Bitrate = r.item.BitDepth, r.item.SampleRate, r.item.Bitrate
		committed := false
		r.writeSlot(ctx, log, "done", func(ctx context.Context) error {
			if err := r.record.SlotDone(ctx, r.job.ID, key, out); err != nil {
				return err
			}
			committed = true
			return nil
		})
		if committed && r.replaceOldPath != "" && filepath.Clean(r.replaceOldPath) != filepath.Clean(out.Path) {
			r.cleanupSupersededOutput(ctx, out.Path)
		}
		r.discardCheckpoint()
	case err == nil:
		r.writeSlot(ctx, log, "failed", func(ctx context.Context) error {
			_, err := r.record.SlotFailed(ctx, r.job.ID, key, errors.New("the track ended without a file"))
			return err
		})
	case errors.As(err, new(slotUnavailableError)):
		r.writeSlot(ctx, log, "unavailable", func(ctx context.Context) error { return r.record.SlotUnavailable(ctx, r.job.ID, key) })
		r.discardCheckpoint()
	default:
		var state domain.AudioState
		r.writeSlot(ctx, log, "failed", func(ctx context.Context) error {
			var writeErr error
			state, writeErr = r.record.SlotFailed(ctx, r.job.ID, key, err)
			return writeErr
		})
		if state == domain.AudioGivenUp {
			r.discardCheckpoint()
		}
	}
}

// reportLyrics reports a lyrics run's refresh of the slot. Its audio state is
// left as it is: the file is the one the slot already had.
func (r *trackRun) reportLyrics(ctx context.Context, err error) {
	if err != nil && ctx.Err() != nil {
		return
	}
	state := r.item.LyricsStatus
	if err != nil {
		state = domain.LyricsFailed
	}
	key := r.slot.FileKey
	log := logging.FromContext(ctx, r.d.logger).With("job_id", r.job.ID, "song_id", key.SongID, "slot", key.Slot)
	r.writeSlot(ctx, log, "lyrics", func(ctx context.Context) error { return r.record.SlotLyrics(ctx, r.job.ID, key, state) })
}

// refreshLyrics is the track run of a lyrics run (a lyrics reset): it
// fetches the lyrics again and writes them into the slot's file and its
// sidecars, without downloading audio.
func (r *trackRun) refreshLyrics(ctx context.Context) error {
	set := r.stageSetter(ctx)
	set(domain.ItemResolving, "resolving metadata", nil)
	if r.initial.ID != "" && r.initial.HasLyrics {
		// Record runs just fetched fresh track metadata via resolveRecord; when
		// it already reports HasLyrics, reuse it directly rather than issuing a
		// redundant per-track SongMetadata request. Tracks with HasLyrics=false
		// still refresh through SongMetadata in case Apple added lyrics.
		r.song = r.initial
		r.item.Title = firstNonEmpty(r.song.Name, r.item.Title)
		r.item.Artist = firstNonEmpty(r.song.ArtistName, r.item.Artist)
		r.item.Album = firstNonEmpty(r.song.AlbumName, r.item.Album)
		if r.song.DurationInMillis > 0 {
			r.item.DurationMS = r.song.DurationInMillis
		}
		r.item.ArtworkURL = firstNonEmpty(r.song.ArtworkURL, r.song.AlbumArtworkURL, r.item.ArtworkURL)
		r.item.HasLyrics = r.song.HasLyrics
		markResolved(&r.item.Progress)
		_ = r.reporter.UpdateItem(ctx, &r.item)
	} else {
		// Ensure direct refreshLyrics calls also bypass the album-track
		// ExtendedAssetURLsResolved shortcut when re-checking HasLyrics=false.
		r.initial.ExtendedAssetURLsResolved = false
		if err := r.resolveMetadata(ctx); err != nil {
			return err
		}
	}
	path := r.target.fixedPath
	if path == "" {
		return errors.New("the slot has no file to refresh")
	}
	if err := r.output.acquire(ctx, path); err != nil {
		return err
	}
	r.lastOutPath = path
	if err := r.fetchLyrics(ctx); err != nil {
		return err
	}
	item := &r.item
	item.OutputPath = domain.AbsolutePath(path)
	message := "Lyrics refreshed"
	if item.LyricsStatus == domain.LyricsFetched {
		set(domain.ItemTagging, "writing lyrics", nil)
		if err := r.writeLyrics(ctx, path); err != nil {
			return fmt.Errorf("write lyrics: %w", err)
		}
	} else {
		message = "No lyrics to write: " + string(item.LyricsStatus)
	}
	item.Status = domain.ItemCompleted
	item.StatusMessage = message
	r.d.persistTerminal(ctx, r.reporter, item, func() domain.Event {
		return domain.Event{JobID: r.job.ID, ItemID: item.ID, Type: domain.EventLyricsRefreshed, Message: message, Payload: domain.MarshalEventPayload(*item, map[string]any{"message": message})}
	})
	return nil
}

// writeLyrics writes the fetched lyrics into the file at path (embed_lyrics)
// and its sidecars (lyrics_files). Sidecars are installed only after the
// embedded tag rewrite succeeds.
func (r *trackRun) writeLyrics(ctx context.Context, path string) error {
	cfg := r.d.cfg.Download
	var sidecars stagedSidecars
	defer sidecars.discard()
	for _, format := range cfg.LyricsFiles {
		if text := r.lyrics.sidecar(format); text != "" {
			if err := sidecars.stage(r.media, lyricsSidecarPath(path, format), []byte(text)); err != nil {
				return err
			}
		}
	}
	if cfg.EmbedLyrics {
		changed, err := r.media.rewriteLyrics(ctx, path, r.lyrics.embedded)
		if err != nil {
			return err
		}
		// A matching tag publishes nothing. Keep the first sidecar
		// cancellable until a real write has committed.
		if changed {
			ctx = context.WithoutCancel(ctx)
		}
	}
	return sidecars.install(ctx)
}

// writeSlot writes a slot outcome, retrying once detached from ctx as
// persistTerminal does: a lost done write would download the slot again.
func (r *trackRun) writeSlot(ctx context.Context, log *slog.Logger, what string, op func(context.Context) error) {
	firstErr := op(ctx)
	if firstErr == nil {
		return
	}
	retryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), terminalWriteTimeout)
	defer cancel()
	if err := op(retryCtx); err != nil {
		log.Error("record the slot outcome", "outcome", what, "error", err, "first_error", firstErr)
	}
}

// discardCheckpoint drops the slot's resume checkpoint at the last path it
// tried.
func (r *trackRun) discardCheckpoint() {
	if r.lastOutPath != "" {
		r.media.discardCheckpoint(r.owner, r.lastOutPath)
	}
}
