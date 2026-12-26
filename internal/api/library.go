package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"amdl/internal/alacrepair"
	"amdl/internal/config"
	"amdl/internal/db"
	"amdl/internal/domain"
	"amdl/internal/format"
	"amdl/internal/jobs"
	"amdl/internal/logging"
	"amdl/internal/media"
	"amdl/internal/upgrade"

	ammp4 "github.com/SyngUp/amcore-hiro-go/mp4"
)

const (
	libraryDefaultLimit = 50
	libraryMaxLimit     = 500
)

// albumResource is the AlbumResource schema: an album record with its
// active run.
type albumResource struct {
	domain.Album
	ActiveJobID string    `json:"active_job_id,omitempty"`
	ActivityAt  time.Time `json:"activity_at"`
}

// playlistResource is the PlaylistResource schema.
type playlistResource struct {
	domain.Playlist
	ActiveJobID string    `json:"active_job_id,omitempty"`
	ActivityAt  time.Time `json:"activity_at"`
}

// musicVideoResource is the MusicVideoResource schema.
type musicVideoResource struct {
	domain.MusicVideo
	ActiveJobID string    `json:"active_job_id,omitempty"`
	ActivityAt  time.Time `json:"activity_at"`
}

// fileSlot is the FileSlot schema: one quality of one track copy. Path is
// absolute.
type fileSlot struct {
	Slot            string                `json:"slot"`
	AudioState      domain.AudioState     `json:"audio_state"`
	LyricsState     domain.LyricsStatus   `json:"lyrics_state,omitempty"`
	QualityPriority []string              `json:"quality_priority,omitempty"`
	Codec           string                `json:"codec,omitempty"`
	QualityLabel    string                `json:"quality_label,omitempty"`
	BitDepth        int                   `json:"bit_depth,omitempty"`
	SampleRate      int                   `json:"sample_rate,omitempty"`
	Bitrate         int                   `json:"bitrate,omitempty"`
	FileSize        int64                 `json:"file_size,omitempty"`
	ALACDamage      *domain.ALACDamage    `json:"alac_damage,omitempty"`
	CodecFallback   *domain.CodecFallback `json:"codec_fallback,omitempty"`
	Path            string                `json:"path,omitempty"`
	Failures        int                   `json:"failures"`
	NextAttemptAt   *time.Time            `json:"next_attempt_at,omitempty"`
	LastError       string                `json:"last_error,omitempty"`
	LastJobID       string                `json:"last_job_id,omitempty"`
	CompletedAt     *time.Time            `json:"completed_at,omitempty"`
	CheckedAt       *time.Time            `json:"checked_at,omitempty"`
}

// recordTrack is the RecordTrack schema: a track of an album record or a
// song of a playlist record, with its slots.
type recordTrack struct {
	SongID       string              `json:"song_id"`
	Kind         string              `json:"kind,omitempty"`
	DiscNumber   int                 `json:"disc_number,omitempty"`
	TrackNumber  int                 `json:"track_number,omitempty"`
	SongNumber   int                 `json:"song_number,omitempty"`
	Position     int                 `json:"position,omitempty"`
	Name         string              `json:"name"`
	ArtistName   string              `json:"artist_name,omitempty"`
	AlbumName    string              `json:"album_name,omitempty"`
	ArtworkURL   string              `json:"artwork_url,omitempty"`
	DurationMS   int                 `json:"duration_ms,omitempty"`
	HasLyrics    bool                `json:"has_lyrics"`
	Wanted       bool                `json:"wanted"`
	Availability domain.Availability `json:"availability"`
	RemovedAt    *time.Time          `json:"removed_at,omitempty"`
	Files        []fileSlot          `json:"files"`
}

// recordDetail is the extra of GET /library/{kind}/{id}.
type recordDetail struct {
	Sources        []domain.RecordSource `json:"sources"`
	InAppleLibrary *bool                 `json:"in_apple_library,omitempty"`
	LastCheckedAt  *time.Time            `json:"last_checked_at,omitempty"`
	Tracks         []recordTrack         `json:"tracks"`
}

// resourceKind reads the {kind} path segment: albums or playlists.
func resourceKind(r *http.Request) (domain.ResourceKind, bool) {
	return domain.ParseResourceKindPlural(r.PathValue("kind"))
}

// recordRef reads {kind} and {id}, answering 404 resource_not_found for an
// unknown kind.
func recordRef(w http.ResponseWriter, r *http.Request) (domain.ResourceKind, string, bool) {
	kind, ok := resourceKind(r)
	if !ok {
		writeError(w, http.StatusNotFound, CodeResourceNotFound, fmt.Sprintf("no record kind %q: albums, playlists or music-videos", r.PathValue("kind")))
		return "", "", false
	}
	return kind, r.PathValue("id"), true
}

// writeRecordError answers a failed record action.
func writeRecordError(w http.ResponseWriter, kind domain.ResourceKind, id string, err error) {
	switch {
	case errors.Is(err, db.ErrRecordNotFound):
		writeError(w, http.StatusNotFound, CodeResourceNotFound, fmt.Sprintf("no %s record %s", kind, id))
	case errors.Is(err, db.ErrRunActive):
		writeError(w, http.StatusConflict, CodeRunActive, fmt.Sprintf("%s %s has a queued or running run; pause it first", kind, id))
	case errors.Is(err, db.ErrMainNotDone):
		writeError(w, http.StatusConflict, CodeMainNotDone, "another quality needs the track's first quality downloaded; reset with codecs to choose the first quality")
	case errors.Is(err, db.ErrQualityPresent):
		msg := "the track's first quality already is that codec"
		if err != db.ErrQualityPresent {
			msg = err.Error()
		}
		writeError(w, http.StatusConflict, CodeQualityPresent, msg)
	case errors.Is(err, db.ErrOverwriteChanged):
		writeError(w, http.StatusConflict, CodeOverwriteChanged, err.Error())
	case errors.Is(err, jobs.ErrQueueFull):
		writeError(w, http.StatusServiceUnavailable, CodeQueueFull, err.Error())
	default:
		writeStoreError(w, fmt.Sprintf("%s %s", kind, id), err)
	}
}

// parseRecordFilter reads the record list filters of a query.
func parseRecordFilter(q url.Values) (db.RecordFilter, error) {
	f := db.RecordFilter{Query: strings.TrimSpace(q.Get("q")), Sort: db.RecordSort(q.Get("sort")), Now: time.Now().UTC()}
	for _, v := range splitCSV(q["state"]) {
		st, ok := domain.ParseRecordState(v)
		if !ok {
			return f, fmt.Errorf("state must be none, partial or complete, not %q", v)
		}
		f.States = append(f.States, st)
	}
	for _, v := range splitCSV(q["flag"]) {
		flag := db.RecordFlag(v)
		if !slices.Contains(db.RecordFlags, flag) {
			return f, fmt.Errorf("flag must be one of failed, given_up, missing, waiting, paused, unresolved, not %q", v)
		}
		f.Flags = append(f.Flags, flag)
	}
	if v := q.Get("source"); v != "" {
		src, ok := domain.ParseRecordSource(v)
		if !ok {
			return f, fmt.Errorf("source must be manual, library_sync, artist or import_1x, not %q", v)
		}
		f.Source = src
	}
	switch f.Sort {
	case "", db.SortAdded, db.SortName, db.SortArtist, db.SortRelease, db.SortActivity:
	default:
		return f, fmt.Errorf("sort must be added, name, artist, release or activity, not %q", f.Sort)
	}
	return f, nil
}

func splitCSV(values []string) []string {
	var out []string
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

// listLibrary answers GET /library/albums and GET /library/playlists.
func (s *Server) listLibrary(kind domain.ResourceKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		filter, err := parseRecordFilter(q)
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeInvalidRequest, err.Error())
			return
		}
		if filter.Limit, filter.Offset, err = parseBrowsePage(q, libraryDefaultLimit, libraryMaxLimit); err != nil {
			writeError(w, http.StatusBadRequest, CodeInvalidRequest, err.Error())
			return
		}
		var items any
		var total int
		switch kind {
		case domain.ResourceAlbum:
			list, n, err := s.store.ListAlbums(r.Context(), filter)
			if err != nil {
				writeStoreError(w, "list album records", err)
				return
			}
			out := make([]albumResource, 0, len(list))
			for _, it := range list {
				out = append(out, albumResource{Album: it.Record, ActiveJobID: it.ActiveJobID, ActivityAt: it.ActivityAt})
			}
			items, total = out, n
		case domain.ResourcePlaylist:
			list, n, err := s.store.ListPlaylists(r.Context(), filter)
			if err != nil {
				writeStoreError(w, "list playlist records", err)
				return
			}
			out := make([]playlistResource, 0, len(list))
			for _, it := range list {
				out = append(out, playlistResource{Playlist: it.Record, ActiveJobID: it.ActiveJobID, ActivityAt: it.ActivityAt})
			}
			items, total = out, n
		case domain.ResourceMusicVideo:
			list, n, err := s.store.ListMusicVideos(r.Context(), filter)
			if err != nil {
				writeStoreError(w, "list music-video records", err)
				return
			}
			out := make([]musicVideoResource, 0, len(list))
			for _, it := range list {
				out = append(out, musicVideoResource{MusicVideo: it.Record, ActiveJobID: it.ActiveJobID, ActivityAt: it.ActivityAt})
			}
			items, total = out, n
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "limit": filter.Limit, "offset": filter.Offset})
	}
}

// getLibraryRecord answers GET /library/albums/{id} and
// /library/playlists/{id}: the record, its tracks and each one's slots.
func (s *Server) getLibraryRecord(kind domain.ResourceKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		body, err := s.recordBody(r, kind, id)
		if err != nil {
			writeRecordError(w, kind, id, err)
			return
		}
		writeJSON(w, http.StatusOK, body)
	}
}

// recordBody reads a record as GET /library/{kind}/{id} answers it.
func (s *Server) recordBody(r *http.Request, kind domain.ResourceKind, id string) (any, error) {
	ctx := r.Context()
	files, err := s.store.ListFiles(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	slots := map[string][]fileSlot{}
	dir := s.store.DownloadsDir()
	for _, f := range files {
		slots[f.SongID] = append(slots[f.SongID], fileSlot{
			Slot: f.Slot, AudioState: f.AudioState, LyricsState: f.LyricsState, QualityPriority: f.QualityPriority, Codec: f.Codec, QualityLabel: f.QualityLabel,
			BitDepth: f.BitDepth, SampleRate: f.SampleRate, Bitrate: f.Bitrate, FileSize: f.FileSize, ALACDamage: f.ALACDamage, CodecFallback: f.CodecFallback,
			Path: domain.ResolveStoredPath(dir, f.Path), Failures: f.Failures, NextAttemptAt: f.NextAttemptAt,
			LastError: f.LastError, LastJobID: f.LastRunID, CompletedAt: f.CompletedAt, CheckedAt: f.CheckedAt,
		})
	}
	var detail recordDetail
	if detail.Sources, err = s.store.RecordSources(ctx, kind, id); err != nil {
		return nil, err
	}
	if detail.Sources == nil {
		detail.Sources = []domain.RecordSource{}
	}
	if detail.LastCheckedAt, err = s.store.LastCheckedAt(ctx, kind, id); err != nil {
		return nil, err
	}
	pin, err := s.manager.RecordPin(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	if in, ok := s.appleLibrary.Membership(ctx, pin, kind.Plural(), []string{id})[id]; ok {
		detail.InAppleLibrary = &in
	}
	active, _, err := s.store.ActiveRunID(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	activity, err := s.store.RecordActivity(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	detail.Tracks = []recordTrack{}
	switch kind {
	case domain.ResourceAlbum:
		album, err := s.store.GetAlbum(ctx, id)
		if err != nil {
			return nil, err
		}
		tracks, err := s.store.ListAlbumTracks(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, t := range tracks {
			detail.Tracks = append(detail.Tracks, recordTrack{
				SongID: t.SongID, Kind: t.MediaKind(), DiscNumber: t.DiscNumber, TrackNumber: t.TrackNumber, SongNumber: t.SongNumber,
				Name: t.Name, ArtistName: t.ArtistName, ArtworkURL: t.ArtworkURL, DurationMS: t.DurationMS, HasLyrics: t.HasLyrics,
				Wanted: t.Wanted, Availability: t.Availability, Files: orEmpty(slots[t.SongID]),
			})
		}
		return struct {
			albumResource
			recordDetail
		}{albumResource{Album: album, ActiveJobID: active, ActivityAt: activity}, detail}, nil
	case domain.ResourceMusicVideo:
		mv, err := s.store.GetMusicVideo(ctx, id)
		if err != nil {
			return nil, err
		}
		detail.Tracks = append(detail.Tracks, recordTrack{
			SongID: mv.ID, Kind: string(domain.ResourceMusicVideo), SongNumber: 1,
			Name: mv.Name, ArtistName: mv.ArtistName, AlbumName: mv.AlbumName, ArtworkURL: mv.Artwork.URL,
			DurationMS: mv.DurationMS, Wanted: true, Availability: domain.Available,
			Files: orEmpty(slots[mv.ID]),
		})
		return struct {
			musicVideoResource
			recordDetail
		}{musicVideoResource{MusicVideo: mv, ActiveJobID: active, ActivityAt: activity}, detail}, nil
	default:
		playlist, err := s.store.GetPlaylist(ctx, id)
		if err != nil {
			return nil, err
		}
		tracks, err := s.store.ListPlaylistTracks(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, t := range tracks {
			detail.Tracks = append(detail.Tracks, recordTrack{
				SongID: t.SongID, Kind: t.MediaKind(), Position: t.Position, Name: t.Name, ArtistName: t.ArtistName, AlbumName: t.AlbumName,
				ArtworkURL: t.ArtworkURL, DurationMS: t.DurationMS, HasLyrics: t.HasLyrics, Wanted: t.RemovedAt == nil, Availability: t.Availability,
				RemovedAt: t.RemovedAt, Files: orEmpty(slots[t.SongID]),
			})
		}
		return struct {
			playlistResource
			recordDetail
		}{playlistResource{Playlist: playlist, ActiveJobID: active, ActivityAt: activity}, detail}, nil
	}
}

func orEmpty[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

// librarySummary answers GET /library/summary.
func (s *Server) librarySummary(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	albums, err := s.store.CountRecords(r.Context(), domain.ResourceAlbum, now)
	if err != nil {
		writeStoreError(w, "count album records", err)
		return
	}
	playlists, err := s.store.CountRecords(r.Context(), domain.ResourcePlaylist, now)
	if err != nil {
		writeStoreError(w, "count playlist records", err)
		return
	}
	musicVideos, err := s.store.CountRecords(r.Context(), domain.ResourceMusicVideo, now)
	if err != nil {
		writeStoreError(w, "count music-video records", err)
		return
	}
	pending, err := s.store.CountPending(r.Context())
	if err != nil {
		writeStoreError(w, "count pending adds", err)
		return
	}
	check, err := s.lastCheck(r)
	if err != nil {
		writeStoreError(w, "read the last disk check", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"albums": albums, "playlists": playlists, "music_videos": musicVideos, "pending": pending, "check": check})
}

// libraryAddRequest is the LibraryAddRequest schema.
type libraryAddRequest struct {
	URLs []string `json:"urls"`
	// Codecs is the codec order of the main slots the add creates
	// (overrides.quality_priority).
	Codecs    []string                  `json:"codecs,omitempty"`
	Overrides *config.DownloadOverrides `json:"overrides,omitempty"`
	// Now moves each run the add queues to the front.
	Now bool `json:"now,omitempty"`
	// Include picks an artist link's albums: all, albums or singles.
	Include string `json:"include,omitempty"`
}

// addToLibrary answers POST /library/add: POST /downloads with codecs, now
// and include.
func (s *Server) addToLibrary(w http.ResponseWriter, r *http.Request) {
	var req libraryAddRequest
	if !decodeJSONBody(w, r, &req, true) {
		return
	}
	include, ok := domain.ParseArtistInclude(req.Include)
	if !ok {
		writeError(w, http.StatusBadRequest, CodeInvalidRequest, artistIncludeError)
		return
	}
	if len(req.Codecs) > 0 {
		for _, c := range req.Codecs {
			if !slices.Contains(config.Codecs, c) {
				writeError(w, http.StatusBadRequest, CodeInvalidRequest, fmt.Sprintf("codec %q is not one of %s", c, strings.Join(config.Codecs, ", ")))
				return
			}
		}
		if req.Overrides == nil {
			req.Overrides = &config.DownloadOverrides{}
		}
		codecs := req.Codecs
		req.Overrides.QualityPriority = &codecs
	}
	s.submit(w, r, req.URLs, req.Overrides, jobs.SubmitOptions{ArtistInclude: include}, req.Now)
}

// listPending answers GET /library/pending.
func (s *Server) listPending(w http.ResponseWriter, r *http.Request) {
	state := domain.PendingAddState(r.URL.Query().Get("state"))
	if state != "" && state != domain.PendingAddPending && state != domain.PendingAddFailed {
		writeError(w, http.StatusBadRequest, CodeInvalidRequest, "state must be pending or failed")
		return
	}
	rows, err := s.store.ListPending(r.Context(), state)
	if err != nil {
		writeStoreError(w, "list pending adds", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": rows})
}

func pendingID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("pending_id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, CodeResourceNotFound, "no pending add "+r.PathValue("pending_id"))
		return 0, false
	}
	return id, true
}

func writePendingError(w http.ResponseWriter, id int64, err error) {
	if errors.Is(err, db.ErrPendingNotFound) {
		writeError(w, http.StatusNotFound, CodeResourceNotFound, fmt.Sprintf("no pending add %d", id))
		return
	}
	writeStoreError(w, fmt.Sprintf("pending add %d", id), err)
}

// deletePending answers DELETE /library/pending/{pending_id}.
func (s *Server) deletePending(w http.ResponseWriter, r *http.Request) {
	id, ok := pendingID(w, r)
	if !ok {
		return
	}
	if err := s.manager.DeletePending(r.Context(), id); err != nil {
		writePendingError(w, id, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// retryPending answers POST /library/pending/{pending_id}/retry.
func (s *Server) retryPending(w http.ResponseWriter, r *http.Request) {
	id, ok := pendingID(w, r)
	if !ok {
		return
	}
	if err := s.manager.RetryPending(r.Context(), id); err != nil {
		writePendingError(w, id, err)
		return
	}
	row, err := s.store.GetPending(r.Context(), id)
	if err != nil {
		writePendingError(w, id, err)
		return
	}
	writeJSON(w, http.StatusOK, row)
}

// recordDownloadRequest is the RecordDownloadRequest schema.
type recordDownloadRequest struct {
	Codec string   `json:"codec,omitempty"`
	Songs []string `json:"songs,omitempty"`
	Now   bool     `json:"now,omitempty"`
}

// downloadRecord answers POST /library/{kind}/{id}/download.
func (s *Server) downloadRecord(w http.ResponseWriter, r *http.Request) {
	kind, id, ok := recordRef(w, r)
	if !ok {
		return
	}
	var req recordDownloadRequest
	if r.ContentLength != 0 && !decodeJSONBody(w, r, &req, true) {
		return
	}
	if req.Codec != "" {
		if kind == domain.ResourceMusicVideo {
			writeError(w, http.StatusBadRequest, CodeInvalidRequest, "additional audio quality slots are not supported for music videos")
			return
		}
		if !slices.Contains(config.Codecs, req.Codec) {
			writeError(w, http.StatusBadRequest, CodeInvalidRequest, fmt.Sprintf("codec %q is not one of %s", req.Codec, strings.Join(config.Codecs, ", ")))
			return
		}
	}
	res, err := s.manager.DownloadRecord(r.Context(), jobs.RecordDownload{Kind: kind, ID: id, Codec: req.Codec, SongIDs: req.Songs, Now: req.Now})
	if err != nil {
		writeRecordError(w, kind, id, err)
		return
	}
	switch {
	case res.Job != nil:
		writeJSON(w, http.StatusAccepted, map[string]any{"status": "queued", "job": res.Job})
	case res.AlreadyDownloaded:
		writeJSON(w, http.StatusOK, map[string]any{"status": "already_downloaded"})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"status": "waiting"})
	}
}

// resetRequest is the RecordResetRequest schema.
type resetRequest struct {
	What         string              `json:"what"`
	Slot         string              `json:"slot,omitempty"`
	Songs        []string            `json:"songs,omitempty"`
	Codecs       []string            `json:"codecs,omitempty"`
	States       []domain.AudioState `json:"states,omitempty"`
	ReplaceSlots replacementScope    `json:"replace_slots,omitempty"`
}

// Only omission permits a legacy reset. A pointer field alone would also
// decode an explicit null as nil, bypassing the overwrite check.
type replacementScope struct {
	keys *[]string
}

func (s *replacementScope) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &s.keys); err != nil {
		// The nested decoder only knows the path inside the array.
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			typeErr.Field = strings.TrimSuffix("replace_slots."+typeErr.Field, ".")
		}
		return err
	}
	if s.keys == nil {
		return errors.New("replace_slots must be an array, got null")
	}
	return nil
}

// validate checks a reset's fields, answering 400 invalid_scope.
func (q resetRequest) validate(w http.ResponseWriter) (jobs.ResetWhat, bool) {
	what := jobs.ResetWhat(q.What)
	switch what {
	case jobs.ResetAll, jobs.ResetAudio, jobs.ResetLyrics, jobs.ResetCovers:
	default:
		writeError(w, http.StatusBadRequest, CodeInvalidScope, "what must be all, audio, lyrics or covers")
		return "", false
	}
	if what != jobs.ResetAudio && (q.Slot != "" || len(q.Codecs) > 0 || len(q.States) > 0) {
		writeError(w, http.StatusBadRequest, CodeInvalidScope, "slot, codecs and states go with what: audio")
		return "", false
	}
	if q.ReplaceSlots.keys != nil {
		if what != jobs.ResetAudio && what != jobs.ResetAll {
			writeError(w, http.StatusBadRequest, CodeInvalidScope, "replace_slots goes with what: audio or all")
			return "", false
		}
		for _, entry := range *q.ReplaceSlots.keys {
			_, slot, ok := format.ParseSlotKey(entry)
			if !ok || (slot != domain.SlotMain && !slices.Contains(config.Codecs, slot)) {
				writeError(w, http.StatusBadRequest, CodeInvalidScope, fmt.Sprintf("replace_slots entry %q must be <song_id>:<main|codec>", entry))
				return "", false
			}
		}
	}
	if q.Slot != "" && q.Slot != domain.SlotMain && !slices.Contains(config.Codecs, q.Slot) {
		writeError(w, http.StatusBadRequest, CodeInvalidScope, "slot must be main or a codec")
		return "", false
	}
	if len(q.Codecs) > 0 && q.Slot != domain.SlotMain {
		writeError(w, http.StatusBadRequest, CodeInvalidScope, "codecs set the order of the main slot: slot must be main")
		return "", false
	}
	for _, c := range q.Codecs {
		if !slices.Contains(config.Codecs, c) {
			writeError(w, http.StatusBadRequest, CodeInvalidScope, fmt.Sprintf("codec %q is not one of %s", c, strings.Join(config.Codecs, ", ")))
			return "", false
		}
	}
	for _, st := range q.States {
		switch st {
		case domain.AudioPending, domain.AudioDone, domain.AudioFailed, domain.AudioGivenUp, domain.AudioUnavailable, domain.AudioMissing:
		default:
			writeError(w, http.StatusBadRequest, CodeInvalidScope, fmt.Sprintf("states holds %q, not a slot state a reset re-arms", st))
			return "", false
		}
	}
	return what, true
}

// resetRecord answers POST /library/{kind}/{id}/reset.
func (s *Server) resetRecord(w http.ResponseWriter, r *http.Request) {
	kind, id, ok := recordRef(w, r)
	if !ok {
		return
	}
	var req resetRequest
	if !decodeJSONBody(w, r, &req, true) {
		return
	}
	what, ok := req.validate(w)
	if !ok {
		return
	}
	res, err := s.manager.Reset(r.Context(), jobs.ResetRequest{
		Kind: kind, ID: id, What: what, SongIDs: req.Songs, Slot: req.Slot, Codecs: req.Codecs, States: req.States,
		ReplaceSlots: req.ReplaceSlots.keys,
	})
	if err != nil {
		writeRecordError(w, kind, id, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"slots": res.Slots, "job": res.Run})
}

// libraryResetRequest is the LibraryResetRequest schema.
type libraryResetRequest struct {
	resetRequest
	// Kind limits the reset to albums or playlists; both when empty.
	Kind   string `json:"kind,omitempty"`
	Filter struct {
		State  []domain.RecordState `json:"state,omitempty"`
		Flag   []db.RecordFlag      `json:"flag,omitempty"`
		Source domain.RecordSource  `json:"source,omitempty"`
		Q      string               `json:"q,omitempty"`
	} `json:"filter"`
}

// resetLibrary answers POST /library/reset: a reset of every record the
// filter selects. An audio reset by the failed, given_up or missing flag
// re-arms only the slots in that state, so "download missing" is
// {what: audio, filter: {flag: [missing]}}.
func (s *Server) resetLibrary(w http.ResponseWriter, r *http.Request) {
	var req libraryResetRequest
	if !decodeJSONBody(w, r, &req, true) {
		return
	}
	what, ok := req.validate(w)
	if !ok {
		return
	}
	if req.Songs != nil {
		writeError(w, http.StatusBadRequest, CodeInvalidScope, "songs name tracks of one record: use POST /library/{kind}/{id}/reset")
		return
	}
	if req.ReplaceSlots.keys != nil {
		writeError(w, http.StatusBadRequest, CodeInvalidScope, "replace_slots names slots of one record: use POST /library/{kind}/{id}/reset")
		return
	}
	q := url.Values{}
	for _, st := range req.Filter.State {
		q.Add("state", string(st))
	}
	for _, f := range req.Filter.Flag {
		q.Add("flag", string(f))
	}
	if req.Filter.Source != "" {
		q.Set("source", string(req.Filter.Source))
	}
	q.Set("q", req.Filter.Q)
	filter, err := parseRecordFilter(q)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeInvalidScope, err.Error())
		return
	}
	if len(filter.States) == 0 && len(filter.Flags) == 0 && filter.Source == "" && filter.Query == "" {
		writeError(w, http.StatusBadRequest, CodeInvalidScope, "filter selects every record; name a state, flag, source or q")
		return
	}
	var kinds []domain.ResourceKind
	if req.Kind == "" {
		kinds = []domain.ResourceKind{domain.ResourceAlbum, domain.ResourcePlaylist, domain.ResourceMusicVideo}
	} else if kind, ok := domain.ParseResourceKindPlural(req.Kind); ok {
		kinds = []domain.ResourceKind{kind}
	} else {
		writeError(w, http.StatusBadRequest, CodeInvalidScope, "kind must be albums, playlists or music-videos")
		return
	}
	states := req.States
	if what == jobs.ResetAudio && len(states) == 0 {
		states = jobs.AudioStatesForFlags(filter.Flags)
	}
	res, err := s.manager.ResetMany(r.Context(), jobs.ResetSelection{Kinds: kinds, Filter: filter, What: what, Slot: req.Slot, Codecs: req.Codecs, States: states})
	if err != nil {
		if errors.Is(err, db.ErrQualityPresent) {
			writeError(w, http.StatusBadRequest, CodeInvalidScope, err.Error())
			return
		}
		writeStoreError(w, "reset records", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// pauseRecord answers POST /library/{kind}/{id}/pause and resumeRecord
// /resume; both answer the record.
func (s *Server) pauseRecord(w http.ResponseWriter, r *http.Request) {
	s.setPaused(w, r, true)
}

func (s *Server) resumeRecord(w http.ResponseWriter, r *http.Request) {
	s.setPaused(w, r, false)
}

func (s *Server) setPaused(w http.ResponseWriter, r *http.Request, paused bool) {
	kind, id, ok := recordRef(w, r)
	if !ok {
		return
	}
	var err error
	if paused {
		err = s.manager.Pause(r.Context(), kind, id)
	} else {
		err = s.manager.Resume(r.Context(), kind, id)
	}
	if err != nil {
		writeRecordError(w, kind, id, err)
		return
	}
	body, err := s.recordBody(r, kind, id)
	if err != nil {
		writeRecordError(w, kind, id, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

// deleteRecord answers DELETE /library/{kind}/{id}: the record and its runs
// go, its files stay.
func (s *Server) deleteRecord(w http.ResponseWriter, r *http.Request) {
	kind, id, ok := recordRef(w, r)
	if !ok {
		return
	}
	if err := s.manager.DeleteRecord(r.Context(), kind, id); err != nil {
		writeRecordError(w, kind, id, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// checkRequest is the CheckRequest schema.
type checkRequest struct {
	Kind  string `json:"kind,omitempty"`
	ID    string `json:"id,omitempty"`
	Force bool   `json:"force,omitempty"`
}

// startCheck answers POST /library/check.
func (s *Server) startCheck(w http.ResponseWriter, r *http.Request) {
	var req checkRequest
	if r.ContentLength != 0 && !decodeJSONBody(w, r, &req, true) {
		return
	}
	creq := jobs.CheckRequest{Force: req.Force, Trigger: domain.CheckManual}
	if req.Kind != "" || req.ID != "" {
		kind, ok := domain.ParseResourceKindPlural(req.Kind)
		if !ok || req.ID == "" {
			writeError(w, http.StatusBadRequest, CodeInvalidScope, "kind (albums, playlists or music-videos) and id go together; neither checks the whole library")
			return
		}
		creq.Resource = &domain.ResourceRef{Kind: kind, ID: req.ID}
	}
	run, err := s.manager.StartCheck(r.Context(), creq)
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, map[string]any{"check": run})
	case errors.Is(err, jobs.ErrCheckRunning):
		writeError(w, http.StatusConflict, CodeCheckRunning, err.Error())
	case errors.Is(err, jobs.ErrDownloadsDirUnavailable):
		writeError(w, http.StatusServiceUnavailable, CodeDownloadsDirUnavailable, err.Error())
	case errors.Is(err, db.ErrRecordNotFound):
		writeError(w, http.StatusNotFound, CodeResourceNotFound, fmt.Sprintf("no %s record %s", creq.Resource.Kind, creq.Resource.ID))
	default:
		writeStoreError(w, "start a disk check", err)
	}
}

// getCheck answers GET /library/check: the running or last disk check, null
// before the first.
func (s *Server) getCheck(w http.ResponseWriter, r *http.Request) {
	check, err := s.lastCheck(r)
	if err != nil {
		writeStoreError(w, "read the last disk check", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"check": check})
}

// lastCheck is the check this process runs, else the newest stored one
// (Store.LastCheckRun skips a finished check of a removed record); nil
// before any.
func (s *Server) lastCheck(r *http.Request) (*domain.CheckRun, error) {
	if run, _, ok := s.manager.CheckStatus(); ok && run.FinishedAt == nil {
		return &run, nil
	}
	run, found, err := s.store.LastCheckRun(r.Context())
	if err != nil || !found {
		return nil, err
	}
	if run.FinishedAt == nil {
		// Left by a server that stopped during it.
		run.AbortedReason = domain.CheckAbortedInterrupted
	}
	return &run, nil
}

type repairRecordALACRequest struct {
	SongID string `json:"song_id,omitempty"`
}

type repairRecordALACItem struct {
	SongID         string `json:"song_id"`
	Status         string `json:"status"`
	Reason         string `json:"reason,omitempty"`
	RepairedFrames int    `json:"repaired_frames,omitempty"`
	Error          string `json:"error,omitempty"`
}

type repairRecordALACResponse struct {
	Repaired int                    `json:"repaired"`
	Skipped  int                    `json:"skipped"`
	Failed   int                    `json:"failed"`
	Items    []repairRecordALACItem `json:"items"`
}

// repairRecordALAC answers POST /api/v1/library/{kind}/{id}/repair-alac:
// repairs damaged ALAC .m4a tracks belonging to the specified album/playlist
// (or one track when song_id is given) against the configured remote v2
// endpoint, clears persisted alac_damage on success, and broadcasts
// resource_updated so clients refresh in place.
func (s *Server) repairRecordALAC(w http.ResponseWriter, r *http.Request) {
	kind, id, ok := recordRef(w, r)
	if !ok {
		return
	}
	dlCfg := s.savedConfig().Download
	if !dlCfg.ALACRepairRemoteActive() {
		writeError(w, http.StatusConflict, CodeFeatureUnavailable, "remote exact ALAC repair is not enabled or endpoint URL is not configured")
		return
	}
	var req repairRecordALACRequest
	if !decodeOptionalJSONBody(w, r, &req) {
		return
	}
	songFilter := strings.TrimSpace(req.SongID)

	var client *alacrepair.Client
	var err error
	if s.alacRepairClientFactory != nil {
		client, err = s.alacRepairClientFactory(dlCfg)
	} else {
		client, err = alacrepair.NewClient(alacrepair.Config{
			Endpoint: dlCfg.ALACRepairRemoteURL,
			Token:    dlCfg.ALACRepairRemoteToken,
			Timeout:  dlCfg.ALACRepairRemoteTimeout(),
		})
	}
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, CodeInvalidConfig, err.Error())
		return
	}

	// Serialize inline ALAC repair with upgrade migrations/repairs (alac-to-flac,
	// faststart, batch alac-remote-repair, and overlapping repair-alac requests).
	runCtx := r.Context()
	if coord, ok := s.upgrades.(interface {
		AcquireExclusive(context.Context, string) (context.Context, func(), error)
	}); ok {
		var releaseUpgrade func()
		runCtx, releaseUpgrade, err = coord.AcquireExclusive(runCtx, "repair-alac:"+string(kind)+":"+id)
		if err != nil {
			writeUpgradeError(w, err)
			return
		}
		defer releaseUpgrade()
	}

	// Guard against missing records and concurrent modification while a download/reset run is active.
	switch kind {
	case domain.ResourceAlbum:
		if _, err := s.store.GetAlbum(runCtx, id); err != nil {
			writeRecordError(w, kind, id, err)
			return
		}
	case domain.ResourcePlaylist:
		if _, err := s.store.GetPlaylist(runCtx, id); err != nil {
			writeRecordError(w, kind, id, err)
			return
		}
	}
	if err := s.store.RefuseActiveRun(runCtx, kind, id); err != nil {
		writeRecordError(w, kind, id, err)
		return
	}

	doneFiles, err := s.store.DoneFiles(runCtx, kind, id)
	if err != nil {
		writeStoreError(w, "list record files for ALAC repair", err)
		return
	}

	markMode := dlCfg.EffectiveALACRepairRemoteMark()
	markRepaired := markMode == config.ALACRepairRemoteMarkRepaired
	log := logging.FromContext(runCtx, s.logger)
	started := time.Now()
	var targets []db.DoneFile
	for _, f := range doneFiles {
		if songFilter != "" && f.Key.SongID != songFilter {
			continue
		}
		if !f.ALACDamage.HasEscapeDamage() || !strings.EqualFold(filepath.Ext(f.Path), ".m4a") {
			continue
		}
		targets = append(targets, f)
	}
	log.Info("alac repair: record repair started",
		"kind", kind, "id", id, "song_id", songFilter,
		"candidates", len(targets), "mark", markMode)

	resp := repairRecordALACResponse{Items: []repairRecordALACItem{}}
	anyUpdated := false
	for _, f := range targets {
		unlock, lockErr := media.LockOutputPath(runCtx, f.Path)
		if lockErr != nil {
			resp.Failed++
			resp.Items = append(resp.Items, repairRecordALACItem{
				SongID: f.Key.SongID,
				Status: "error",
				Error:  lockErr.Error(),
			})
			continue
		}
		// Re-verify under the output lock that no download/reset run started
		// after the initial check and that the DB slot still points to this
		// damaged .m4a file.
		if runErr := s.store.RefuseActiveRun(runCtx, kind, id); runErr != nil {
			unlock()
			if anyUpdated {
				if ev, err := s.store.AddRecordChange(context.WithoutCancel(runCtx), kind, id); err == nil && s.hub != nil {
					s.hub.Publish(ev)
				}
			}
			writeRecordError(w, kind, id, runErr)
			return
		}
		fresh, found, curErr := s.store.GetDoneFile(runCtx, f.Key)
		if curErr != nil {
			unlock()
			resp.Failed++
			resp.Items = append(resp.Items, repairRecordALACItem{
				SongID: f.Key.SongID,
				Status: "error",
				Error:  curErr.Error(),
			})
			log.Warn("alac repair: verify DB slot failed",
				"kind", kind, "id", id, "song_id", f.Key.SongID, "path", f.Path, "error", curErr)
			continue
		}
		if !found || fresh.StoredPath != f.StoredPath || fresh.CompletedAt != f.CompletedAt || !fresh.ALACDamage.HasEscapeDamage() {
			unlock()
			resp.Skipped++
			resp.Items = append(resp.Items, repairRecordALACItem{
				SongID: f.Key.SongID,
				Status: "skipped",
				Reason: "file state changed",
			})
			continue
		}
		// Always operate on the fresh post-lock snapshot (never stale pre-lock f.ALACDamage).
		f = fresh

		s.recordALACRepairStageEvent(runCtx, f, db.ALACRepairStageEvent{
			Stage:  "attempting",
			Damage: f.ALACDamage,
			Via:    client.EndpointHost(),
		})

		applyOpts := ammp4.ALACExactRepairOptions{ClearAlacBroken: true, PreserveModTime: true}
		if markRepaired {
			applyOpts.SetAlacRepairedTag = "auto"
		}
		trackStart := time.Now()
		var (
			outcome   alacrepair.RepairOutcome
			repairErr error
		)
		ch, _, extractErr := upgrade.ExtractALACRepairChallengeWithReceipt(runCtx, f.Path, f.ALACDamage, s.store)
		if extractErr != nil {
			repairErr = extractErr
		} else {
			trackApplyOpts := applyOpts
			if f.ALACDamage != nil && f.ALACDamage.DamagedEscapeFrames > len(ch.Frames) {
				trackApplyOpts.SetAlacRepairedTag = ""
				trackApplyOpts.ClearAlacBroken = false
			}
			outcome, repairErr = client.RepairChallenge(
				runCtx,
				f.Path,
				ch,
				alacrepair.TrackMetadata{},
				trackApplyOpts,
			)
		}
		if repairErr == nil && outcome.Status == "matched" && f.ALACDamage != nil && f.ALACDamage.DamagedEscapeFrames > outcome.RepairedFrames {
			outcome.Partial = true
			outcome.Status = "unsupported"
			outcome.Reason = fmt.Sprintf("partial repair: repaired %d of %d damaged escape frames", outcome.RepairedFrames, f.ALACDamage.DamagedEscapeFrames)
		}
		trackDurMS := time.Since(trackStart).Milliseconds()
		item := repairRecordALACItem{
			SongID: f.Key.SongID,
			Status: outcome.Status,
			Reason: outcome.Reason,
		}
		switch {
		case repairErr == nil && outcome.Status == "matched" && !outcome.Partial && outcome.UnsupportedFrames == 0:
			resp.Repaired++
			item.RepairedFrames = outcome.RepairedFrames
			if s.syncRepairedRecordFile(runCtx, kind, id, f, outcome, markRepaired, trackDurMS, log) {
				anyUpdated = true
			}
			log.Info("alac repair: track repaired",
				"kind", kind, "id", id, "song_id", f.Key.SongID, "path", f.Path,
				"repaired_frames", outcome.RepairedFrames, "mark", markMode, "via", outcome.EndpointHost,
				"request_id", outcome.RequestID, "duration_ms", trackDurMS)
		case repairErr == nil && outcome.Status == "clean":
			resp.Skipped++
			if s.reconcileCleanRecordFile(runCtx, kind, id, f, markRepaired, client.EndpointHost(), log) {
				anyUpdated = true
			}
			log.Info("alac repair: track skipped",
				"kind", kind, "id", id, "song_id", f.Key.SongID, "path", f.Path,
				"status", outcome.Status, "reason", outcome.Reason,
				"request_id", outcome.RequestID, "duration_ms", trackDurMS)
		case errors.Is(repairErr, alacrepair.ErrMissingISRC):
			resp.Skipped++
			item.Status = "missing_isrc"
			item.Reason = repairErr.Error()
			s.recordALACRepairStageEvent(runCtx, f, db.ALACRepairStageEvent{
				Stage:      "no_match",
				Damage:     f.ALACDamage,
				Status:     item.Status,
				Reason:     item.Reason,
				Via:        client.EndpointHost(),
				DurationMS: trackDurMS,
			})
			log.Info("alac repair: track skipped",
				"kind", kind, "id", id, "song_id", f.Key.SongID, "path", f.Path,
				"status", item.Status, "reason", item.Reason, "duration_ms", trackDurMS)
		case repairErr == nil:
			resp.Skipped++
			s.recordALACRepairStageEvent(runCtx, f, db.ALACRepairStageEvent{
				Stage:      "no_match",
				Damage:     f.ALACDamage,
				Status:     outcome.Status,
				Reason:     outcome.Reason,
				Via:        client.EndpointHost(),
				RequestID:  outcome.RequestID,
				DurationMS: trackDurMS,
			})
			log.Info("alac repair: track skipped",
				"kind", kind, "id", id, "song_id", f.Key.SongID, "path", f.Path,
				"status", outcome.Status, "reason", outcome.Reason,
				"request_id", outcome.RequestID, "duration_ms", trackDurMS)
		default:
			resp.Failed++
			item.Status = "error"
			item.Error = repairErr.Error()
			s.recordALACRepairStageEvent(runCtx, f, db.ALACRepairStageEvent{
				Stage:      "failed",
				Damage:     f.ALACDamage,
				Status:     outcome.Status,
				Reason:     outcome.Reason,
				Error:      repairErr.Error(),
				Via:        client.EndpointHost(),
				RequestID:  outcome.RequestID,
				DurationMS: trackDurMS,
			})
			log.Warn("alac repair: track failed",
				"kind", kind, "id", id, "song_id", f.Key.SongID, "path", f.Path,
				"status", outcome.Status, "reason", outcome.Reason,
				"request_id", outcome.RequestID, "duration_ms", trackDurMS, "error", repairErr)
		}
		unlock()
		resp.Items = append(resp.Items, item)
	}

	if anyUpdated {
		if ev, err := s.store.AddRecordChange(context.WithoutCancel(runCtx), kind, id); err == nil && s.hub != nil {
			s.hub.Publish(ev)
		}
	}
	log.Info("alac repair: record repair finished",
		"kind", kind, "id", id, "repaired", resp.Repaired,
		"skipped", resp.Skipped, "failed", resp.Failed,
		"duration_ms", time.Since(started).Milliseconds())
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) recordALACRepairStageEvent(ctx context.Context, f db.DoneFile, evData db.ALACRepairStageEvent) {
	if ev, ok, evErr := s.store.RecordFileALACRepairStageEvent(context.WithoutCancel(ctx), f, evData, time.Now().UTC()); evErr == nil && ok && s.hub != nil {
		s.hub.Publish(ev)
	}
}

func (s *Server) syncRepairedRecordFile(ctx context.Context, kind domain.ResourceKind, id string, f db.DoneFile, outcome alacrepair.RepairOutcome, markRepaired bool, trackDurMS int64, log *slog.Logger) bool {
	if outcome.Status != "matched" || outcome.Partial || outcome.UnsupportedFrames > 0 {
		return false
	}
	info, sErr := os.Stat(f.Path)
	if sErr != nil {
		return false
	}
	// The audio file was already atomically repaired on disk; detach HTTP
	// cancellation so client disconnect does not leave amdl.db stale.
	dbCtx := context.WithoutCancel(ctx)
	if !markRepaired {
		upgrade.SaveALACRepairReceipt(dbCtx, s.store, f.Path, info, outcome)
	}
	now := time.Now().UTC()
	repairedSnap := f.ALACDamage.Clone()
	repairedSnap.Concealed = false
	repairedSnap.RemoteRepaired = true
	repairedSnap.RepairedAt = now.Format(time.RFC3339)
	repairedSnap.RepairedVia = outcome.EndpointHost
	var nextDmg *domain.ALACDamage
	if markRepaired {
		nextDmg = repairedSnap
	}
	updated, cErr := s.store.UpdateFileALACDamage(dbCtx, f, nextDmg, info.Size(), now)
	if cErr != nil {
		if log != nil {
			log.Warn("alac repair: sync DB state failed",
				"kind", kind, "id", id, "song_id", f.Key.SongID, "path", f.Path, "error", cErr)
		}
		return false
	}
	upgrade.DeleteALACRepairReceipt(dbCtx, s.store, f.Path)
	if updated {
		if ev, ok, evErr := s.store.RecordFileALACRepairEvent(dbCtx, f, repairedSnap, outcome.RequestID, trackDurMS, now); evErr == nil && ok && s.hub != nil {
			s.hub.Publish(ev)
		}
	}
	return updated
}

func (s *Server) reconcileCleanRecordFile(ctx context.Context, kind domain.ResourceKind, id string, f db.DoneFile, markRepaired bool, fallbackVia string, log *slog.Logger) bool {
	if !f.ALACDamage.HasEscapeDamage() {
		return false
	}
	info, sErr := os.Stat(f.Path)
	if sErr != nil {
		return false
	}
	dbCtx := context.WithoutCancel(ctx)
	now := time.Now().UTC()
	nextDmg := upgrade.ReconcileCleanALACDamage(f.Path, f.ALACDamage, markRepaired, fallbackVia, now)
	updated, cErr := s.store.UpdateFileALACDamage(dbCtx, f, nextDmg, info.Size(), now)
	if cErr != nil {
		if log != nil {
			log.Warn("alac repair: reconcile clean DB state failed",
				"kind", kind, "id", id, "song_id", f.Key.SongID, "path", f.Path, "error", cErr)
		}
		return false
	}
	upgrade.DeleteALACRepairReceipt(dbCtx, s.store, f.Path)
	return updated
}
