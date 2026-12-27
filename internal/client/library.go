package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"amdl/internal/config"
	"amdl/internal/domain"
)

// AlbumRecord is one row of GET /api/v1/library/albums: an album record and
// its queued or running run.
type AlbumRecord struct {
	domain.Album
	ActiveJobID string `json:"active_job_id,omitempty"`
	// ActivityAt is when one of its runs last changed, or when it was added.
	ActivityAt time.Time `json:"activity_at"`
}

// AlbumRecords is a page of album records.
type AlbumRecords struct {
	Items []AlbumRecord `json:"items"`
	Total int           `json:"total"`
}

// RecordQuery filters GET /api/v1/library/albums; zero fields are left out.
type RecordQuery struct {
	State  []string
	Flag   []string
	Query  string
	Sort   string
	Limit  int
	Offset int
}

// LibraryAlbums lists album records.
func (c *Client) LibraryAlbums(ctx context.Context, q RecordQuery) (AlbumRecords, error) {
	var out AlbumRecords
	err := c.do(ctx, http.MethodGet, "/api/v1/library/albums", q.values(), nil, &out, http.StatusOK)
	return out, err
}

func (q RecordQuery) values() url.Values {
	v := url.Values{}
	for _, s := range q.State {
		v.Add("state", s)
	}
	for _, f := range q.Flag {
		v.Add("flag", f)
	}
	if q.Query != "" {
		v.Set("q", q.Query)
	}
	if q.Sort != "" {
		v.Set("sort", q.Sort)
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Offset > 0 {
		v.Set("offset", strconv.Itoa(q.Offset))
	}
	return v
}

// RecordReset is the body of POST /api/v1/library/{kind}/{id}/reset.
type RecordReset struct {
	What         string              `json:"what"`
	Slot         string              `json:"slot,omitempty"`
	Songs        []string            `json:"songs,omitempty"`
	Codecs       []string            `json:"codecs,omitempty"`
	States       []domain.AudioState `json:"states,omitempty"`
	ReplaceSlots *[]string           `json:"replace_slots,omitempty"`
}

// ResetRecord re-arms slots of a record (kind album or playlist) and returns
// the run it queued, nil when none. A record with an active run answers
// run_active.
func (c *Client) ResetRecord(ctx context.Context, kind domain.ResourceKind, id string, r RecordReset) (*domain.Job, error) {
	// A supplied nil slice authorizes no replacements. Only a nil pointer omits the field.
	if r.ReplaceSlots != nil && *r.ReplaceSlots == nil {
		r.ReplaceSlots = &[]string{}
	}
	var out struct {
		Job *domain.Job `json:"job"`
	}
	err := c.do(ctx, http.MethodPost, recordPath(kind, id)+"/reset", nil, r, &out, http.StatusOK)
	return out.Job, err
}

// PlaylistRecord is one row of GET /api/v1/library/playlists.
type PlaylistRecord struct {
	domain.Playlist
	ActiveJobID string    `json:"active_job_id,omitempty"`
	ActivityAt  time.Time `json:"activity_at"`
}

// PlaylistRecords is a page of playlist records.
type PlaylistRecords struct {
	Items []PlaylistRecord `json:"items"`
	Total int              `json:"total"`
}

// LibraryPlaylists lists playlist records.
func (c *Client) LibraryPlaylists(ctx context.Context, q RecordQuery) (PlaylistRecords, error) {
	var out PlaylistRecords
	err := c.do(ctx, http.MethodGet, "/api/v1/library/playlists", q.values(), nil, &out, http.StatusOK)
	return out, err
}

// MusicVideoRecord is one row of GET /api/v1/library/music-videos.
type MusicVideoRecord struct {
	domain.MusicVideo
	ActiveJobID string    `json:"active_job_id,omitempty"`
	ActivityAt  time.Time `json:"activity_at"`
}

// MusicVideoRecords is a page of music-video records.
type MusicVideoRecords struct {
	Items []MusicVideoRecord `json:"items"`
	Total int                `json:"total"`
}

// LibraryMusicVideos lists music-video records.
func (c *Client) LibraryMusicVideos(ctx context.Context, q RecordQuery) (MusicVideoRecords, error) {
	var out MusicVideoRecords
	err := c.do(ctx, http.MethodGet, "/api/v1/library/music-videos", q.values(), nil, &out, http.StatusOK)
	return out, err
}

// MusicVideoFileSlot is one file slot of GET /api/v1/library/music-videos/{id}.
type MusicVideoFileSlot struct {
	Slot         string            `json:"slot"`
	AudioState   domain.AudioState `json:"audio_state"`
	Codec        string            `json:"codec,omitempty"`
	QualityLabel string            `json:"quality_label,omitempty"`
	FileSize     int64             `json:"file_size,omitempty"`
	Path         string            `json:"path,omitempty"`
	LastError    string            `json:"last_error,omitempty"`
	LastJobID    string            `json:"last_job_id,omitempty"`
	CompletedAt  *time.Time        `json:"completed_at,omitempty"`
}

// MusicVideoTrack is the single track entry of GET /api/v1/library/music-videos/{id}.
type MusicVideoTrack struct {
	SongID     string               `json:"song_id"`
	Kind       string               `json:"kind,omitempty"`
	Name       string               `json:"name"`
	ArtistName string               `json:"artist_name,omitempty"`
	AlbumName  string               `json:"album_name,omitempty"`
	ArtworkURL string               `json:"artwork_url,omitempty"`
	DurationMS int                  `json:"duration_ms,omitempty"`
	Files      []MusicVideoFileSlot `json:"files"`
}

// MusicVideoDetail is GET /api/v1/library/music-videos/{id}.
type MusicVideoDetail struct {
	MusicVideoRecord
	InAppleLibrary *bool             `json:"in_apple_library,omitempty"`
	Tracks         []MusicVideoTrack `json:"tracks"`
}

// LibraryMusicVideo reads one music-video record with its main file slot.
func (c *Client) LibraryMusicVideo(ctx context.Context, id string) (MusicVideoDetail, error) {
	var out MusicVideoDetail
	err := c.do(ctx, http.MethodGet, recordPath(domain.ResourceMusicVideo, id), nil, nil, &out, http.StatusOK)
	return out, err
}

// RecordCounts counts one kind of record per state and per flag (failed,
// given_up, missing, waiting, paused, unresolved).
type RecordCounts struct {
	Total  int                        `json:"total"`
	States map[domain.RecordState]int `json:"states"`
	Flags  map[string]int             `json:"flags"`
}

// LibrarySummary is GET /api/v1/library/summary.
type LibrarySummary struct {
	Albums      RecordCounts                   `json:"albums"`
	Playlists   RecordCounts                   `json:"playlists"`
	MusicVideos RecordCounts                   `json:"music_videos"`
	Pending     map[domain.PendingAddState]int `json:"pending"`
	// Check is the running or last disk check; nil before the first.
	Check *domain.CheckRun `json:"check"`
}

// LibrarySummary counts the records and pending adds and reads the last
// disk check.
func (c *Client) LibrarySummary(ctx context.Context) (LibrarySummary, error) {
	var out LibrarySummary
	err := c.do(ctx, http.MethodGet, "/api/v1/library/summary", nil, nil, &out, http.StatusOK)
	return out, err
}

// RunAnswer is what a record download or a job retry answers: Status
// queued with Job, already_downloaded (every wanted track is done) or
// waiting (a failed slot waits for its automatic retry).
type RunAnswer struct {
	Status string      `json:"status"`
	Job    *domain.Job `json:"job,omitempty"`
}

func recordPath(kind domain.ResourceKind, id string) string {
	return "/api/v1/library/" + kind.Plural() + "/" + url.PathEscape(id)
}

// DownloadRecord resumes a record and queues its run; now puts the run
// first. codec, when set, adds that quality as another slot of each track
// whose first quality is done.
func (c *Client) DownloadRecord(ctx context.Context, kind domain.ResourceKind, id, codec string, now bool) (RunAnswer, error) {
	body := struct {
		Codec string `json:"codec,omitempty"`
		Now   bool   `json:"now,omitempty"`
	}{codec, now}
	var out RunAnswer
	err := c.do(ctx, http.MethodPost, recordPath(kind, id)+"/download", nil, body, &out, http.StatusOK, http.StatusAccepted)
	return out, err
}

// PauseRecord cancels a record's run and keeps the scheduler from queuing
// it until ResumeRecord. It returns the record's mark as the answer has it,
// ahead of the feed's resource_updated.
func (c *Client) PauseRecord(ctx context.Context, kind domain.ResourceKind, id string) (domain.ResourceMark, error) {
	return c.recordMark(ctx, kind, id, "/pause")
}

// ResumeRecord lets the scheduler queue a paused record again, and
// returns its mark.
func (c *Client) ResumeRecord(ctx context.Context, kind domain.ResourceKind, id string) (domain.ResourceMark, error) {
	return c.recordMark(ctx, kind, id, "/resume")
}

// recordMark posts to a record action that answers the record, and reads
// the record's mark from it: the record carries the mark's fields under
// the same names.
func (c *Client) recordMark(ctx context.Context, kind domain.ResourceKind, id, action string) (domain.ResourceMark, error) {
	var m domain.ResourceMark
	err := c.do(ctx, http.MethodPost, recordPath(kind, id)+action, nil, nil, &m, http.StatusOK)
	m.Kind = kind
	return m, err
}

// DeleteRecord removes a record and its runs; its files stay. A record with a
// queued or running run answers run_active.
func (c *Client) DeleteRecord(ctx context.Context, kind domain.ResourceKind, id string) error {
	return c.do(ctx, http.MethodDelete, recordPath(kind, id), nil, nil, nil, http.StatusNoContent)
}

// PendingAdds lists the adds waiting for a catalog read, and those the
// resolver gave up on.
func (c *Client) PendingAdds(ctx context.Context) ([]domain.PendingAdd, error) {
	var out struct {
		Items []domain.PendingAdd `json:"items"`
	}
	err := c.do(ctx, http.MethodGet, "/api/v1/library/pending", nil, nil, &out, http.StatusOK)
	return out.Items, err
}

// RetryPending reads a failed pending add again.
func (c *Client) RetryPending(ctx context.Context, id int64) error {
	return c.do(ctx, http.MethodPost, "/api/v1/library/pending/"+strconv.FormatInt(id, 10)+"/retry", nil, nil, nil, http.StatusOK)
}

// DeletePending drops a pending add.
func (c *Client) DeletePending(ctx context.Context, id int64) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/library/pending/"+strconv.FormatInt(id, 10), nil, nil, nil, http.StatusNoContent)
}

// ResetLibrary resets every record whose state is in states or that carries
// one of flags (what as in RecordReset; an audio reset by a flag re-arms only
// the slots in that state), skipping records with an active run.
func (c *Client) ResetLibrary(ctx context.Context, what string, states, flags []string) (reset, skippedActive int, err error) {
	type filter struct {
		State []string `json:"state,omitempty"`
		Flag  []string `json:"flag,omitempty"`
	}
	body := struct {
		What   string `json:"what"`
		Filter filter `json:"filter"`
	}{what, filter{states, flags}}
	var out struct {
		Reset         int `json:"reset"`
		SkippedActive int `json:"skipped_active"`
	}
	err = c.do(ctx, http.MethodPost, "/api/v1/library/reset", nil, body, &out, http.StatusOK)
	return out.Reset, out.SkippedActive, err
}

// RecordFiles is what GET /api/v1/library/{kind}s/{id} says of a record's
// files: Size is its tracks' main slots' bytes added up, Storefront is the one
// it is pinned to (else the one it was read in), SongStates maps each track's
// song ID to its main slot's audio state, ALACDamage maps song IDs whose
// downloaded ALAC file has persisted upstream escape-frame damage, and
// CodecFallback maps song IDs whose downloaded file landed on a fallback codec.
type RecordFiles struct {
	Size          int64
	Storefront    string
	Overrides     *config.DownloadOverrides
	SongStates    map[string]domain.AudioState
	MainFiles     []RecordMainFile
	Files         []RecordFileSlot
	ALACDamage    map[string]RecordFileDamage
	CodecFallback map[string]*domain.CodecFallback
}

// RecordMainFile describes one track's main-slot file on disk returned by
// GET /api/v1/library/{kind}s/{id}.
type RecordMainFile struct {
	SongID          string
	AudioState      domain.AudioState
	QualityPriority []string
	Path            string
	Codec           string
	QualityLabel    string
	BitDepth        int
	SampleRate      int
	Bitrate         int
	FileSize        int64
	CompletedAt     *time.Time
}

// RecordFileSlot describes one track file slot (main or secondary quality)
// returned by GET /api/v1/library/{kind}s/{id}.
type RecordFileSlot struct {
	SongID          string
	Slot            string
	AudioState      domain.AudioState
	QualityPriority []string
	Path            string
	Codec           string
	QualityLabel    string
	BitDepth        int
	SampleRate      int
	Bitrate         int
	FileSize        int64
	CompletedAt     *time.Time
}

// RecordFileDamage pairs a persisted ALACDamage with its slot sample rate for
// timestamp formatting in album/library views.
type RecordFileDamage struct {
	Damage     *domain.ALACDamage
	SampleRate int
}

// RecordFiles reads the record's files.
func (c *Client) RecordFiles(ctx context.Context, ref domain.ResourceRef) (RecordFiles, error) {
	var d struct {
		PinnedStorefront string                    `json:"pinned_storefront"`
		StorefrontRead   string                    `json:"storefront_read"`
		Overrides        *config.DownloadOverrides `json:"overrides"`
		Tracks           []struct {
			SongID string `json:"song_id"`
			Files  []struct {
				Slot            string                `json:"slot"`
				AudioState      domain.AudioState     `json:"audio_state"`
				QualityPriority []string              `json:"quality_priority"`
				Path            string                `json:"path"`
				Codec           string                `json:"codec"`
				QualityLabel    string                `json:"quality_label"`
				BitDepth        int                   `json:"bit_depth"`
				FileSize        int64                 `json:"file_size"`
				SampleRate      int                   `json:"sample_rate"`
				Bitrate         int                   `json:"bitrate"`
				CompletedAt     *time.Time            `json:"completed_at"`
				ALACDamage      *domain.ALACDamage    `json:"alac_damage"`
				CodecFallback   *domain.CodecFallback `json:"codec_fallback"`
			} `json:"files"`
		} `json:"tracks"`
	}
	if err := c.do(ctx, http.MethodGet, recordPath(ref.Kind, ref.ID), nil, nil, &d); err != nil {
		return RecordFiles{}, err
	}
	out := RecordFiles{Storefront: d.PinnedStorefront, Overrides: d.Overrides}
	if out.Storefront == "" {
		out.Storefront = d.StorefrontRead
	}
	for _, t := range d.Tracks {
		for _, f := range t.Files {
			slot := f.Slot
			if slot == "" {
				slot = domain.SlotMain
			}
			out.Files = append(out.Files, RecordFileSlot{
				SongID:          t.SongID,
				Slot:            slot,
				AudioState:      f.AudioState,
				QualityPriority: f.QualityPriority,
				Path:            f.Path,
				Codec:           f.Codec,
				QualityLabel:    f.QualityLabel,
				BitDepth:        f.BitDepth,
				SampleRate:      f.SampleRate,
				Bitrate:         f.Bitrate,
				FileSize:        f.FileSize,
				CompletedAt:     f.CompletedAt,
			})
			if slot == domain.SlotMain {
				out.Size += f.FileSize
				out.MainFiles = append(out.MainFiles, RecordMainFile{
					SongID:          t.SongID,
					AudioState:      f.AudioState,
					QualityPriority: f.QualityPriority,
					Path:            f.Path,
					Codec:           f.Codec,
					QualityLabel:    f.QualityLabel,
					BitDepth:        f.BitDepth,
					SampleRate:      f.SampleRate,
					Bitrate:         f.Bitrate,
					FileSize:        f.FileSize,
					CompletedAt:     f.CompletedAt,
				})
				if t.SongID != "" && f.AudioState != "" {
					if out.SongStates == nil {
						out.SongStates = make(map[string]domain.AudioState)
					}
					out.SongStates[t.SongID] = f.AudioState
				}
			}
			if f.ALACDamage.HasRecord() && t.SongID != "" {
				if out.ALACDamage == nil {
					out.ALACDamage = make(map[string]RecordFileDamage)
				}
				cur, exists := out.ALACDamage[t.SongID]
				if !exists ||
					(!cur.Damage.HasDamage() && f.ALACDamage.HasDamage()) ||
					(!cur.Damage.HasEscapeDamage() && f.ALACDamage.HasEscapeDamage()) ||
					(cur.Damage.HasEscapeDamage() == f.ALACDamage.HasEscapeDamage() && cur.Damage.HasDamage() == f.ALACDamage.HasDamage() && f.Slot == "main") {
					out.ALACDamage[t.SongID] = RecordFileDamage{Damage: f.ALACDamage, SampleRate: f.SampleRate}
				}
			}
			if f.CodecFallback.HasFallback() && t.SongID != "" {
				if out.CodecFallback == nil {
					out.CodecFallback = make(map[string]*domain.CodecFallback)
				}
				cur, exists := out.CodecFallback[t.SongID]
				if !exists ||
					(!cur.IsLossyDowngrade() && f.CodecFallback.IsLossyDowngrade()) ||
					(cur.IsLossyDowngrade() == f.CodecFallback.IsLossyDowngrade() && f.Slot == "main") {
					out.CodecFallback[t.SongID] = f.CodecFallback.Clone()
				}
			}
		}
	}
	return out, nil
}

// RecordALACRepairItem reports the per-track result of RepairRecordALAC.
type RecordALACRepairItem struct {
	SongID         string `json:"song_id"`
	Status         string `json:"status"`
	Reason         string `json:"reason,omitempty"`
	RepairedFrames int    `json:"repaired_frames,omitempty"`
	Error          string `json:"error,omitempty"`
}

// RecordALACRepairResult is returned by POST /api/v1/library/{kind}/{id}/repair-alac.
type RecordALACRepairResult struct {
	Repaired int                    `json:"repaired"`
	Skipped  int                    `json:"skipped"`
	Failed   int                    `json:"failed"`
	Items    []RecordALACRepairItem `json:"items"`
}

// RepairRecordALAC repairs damaged ALAC tracks in a library record (or a single
// track when songID is non-empty) using the configured remote v2 repair service.
func (c *Client) RepairRecordALAC(ctx context.Context, kind domain.ResourceKind, id, songID string) (RecordALACRepairResult, error) {
	var body any
	if strings.TrimSpace(songID) != "" {
		body = map[string]string{"song_id": strings.TrimSpace(songID)}
	}
	var out RecordALACRepairResult
	err := c.do(ctx, http.MethodPost, recordPath(kind, id)+"/repair-alac", nil, body, &out)
	return out, err
}
