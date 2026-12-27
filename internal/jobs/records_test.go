package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"amdl/internal/config"
	"amdl/internal/db"
	"amdl/internal/db/dbtest"
	"amdl/internal/domain"
	"amdl/internal/events"
)

// recordProcessor is a processor that follows the RecordReporter contract
// the way internal/media will: read the album, plan, then one outcome per
// slot. outcome decides each slot: nil is done, errUnavailableCodec is
// unavailable, any other error fails it. skipPlan returns right after the
// read, as a processor that ignores records would.
type recordProcessor struct {
	keyedProcessor
	dir      string
	tracks   []string
	skipPlan bool
	runErr   error
	// leaveErr, when set, is returned right after planning, leaving every
	// planned slot without an outcome.
	leaveErr error
	outcome  func(PlannedSlot) error
	// hold, when set, blocks each run until it is closed or the run is
	// cancelled; started gets the run first.
	hold    chan struct{}
	started chan domain.Job

	mu      sync.Mutex
	plans   []Plan
	cleaned []domain.ResourceRef
}

func (p *recordProcessor) CleanupRecordArtifacts(kind domain.ResourceKind, id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cleaned = append(p.cleaned, domain.ResourceRef{Kind: kind, ID: id})
}

func (p *recordProcessor) cleanedRecords() []domain.ResourceRef {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]domain.ResourceRef(nil), p.cleaned...)
}

var errUnavailableCodec = errors.New("codec not offered")

func (p *recordProcessor) ProcessJob(ctx context.Context, job domain.Job, reporter Reporter) error {
	if p.started != nil {
		p.started <- job
	}
	if p.hold != nil {
		select {
		case <-p.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if job.ResourceID == "" {
		return nil
	}
	rr := reporter.(RecordReporter)
	tracks := make([]domain.Track, 0, len(p.tracks))
	for i, id := range p.tracks {
		tracks = append(tracks, domain.Track{SongID: id, TrackNumber: i + 1, SongNumber: i + 1, Name: "Track " + id})
	}
	if err := rr.ApplyAlbumRead(ctx, db.AlbumRead{
		Album:  domain.Album{ID: job.ResourceID, Name: "Album " + job.ResourceID, ReleaseTrackCount: len(tracks)},
		Tracks: tracks, Storefront: "us",
	}); err != nil {
		return err
	}
	if p.skipPlan || p.runErr != nil {
		return p.runErr
	}
	plan, err := rr.PlanRun(ctx, job)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.plans = append(p.plans, plan)
	p.mu.Unlock()
	if p.leaveErr != nil {
		return p.leaveErr
	}
	for _, slot := range plan.Slots {
		path := filepath.Join(p.dir, job.ResourceID, slot.SongID+"-"+slot.Slot+".m4a")
		if err := rr.ClaimSlot(ctx, job.ID, slot.FileKey, path); err != nil {
			return err
		}
		var outcome error
		if p.outcome != nil {
			outcome = p.outcome(slot)
		}
		switch {
		case outcome == nil:
			err = rr.SlotDone(ctx, job.ID, slot.FileKey, db.FileOutcome{Codec: "alac"})
		case errors.Is(outcome, errUnavailableCodec):
			err = rr.SlotUnavailable(ctx, job.ID, slot.FileKey)
		default:
			_, err = rr.SlotFailed(ctx, job.ID, slot.FileKey, outcome)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *recordProcessor) lastPlan() Plan {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.plans) == 0 {
		return Plan{}
	}
	return p.plans[len(p.plans)-1]
}

// newRecordManager is a started Manager over a fresh store with cfg's
// download keys live.
func newRecordManager(t *testing.T, p Processor, cfg config.Config) (*Manager, *db.Store) {
	t.Helper()
	store := dbtest.Open(t)
	m := NewManager(store, events.NewHub(), p, 1, slog.Default())
	m.SetConfig(func() config.Config { return cfg })
	return m, store
}

func startManager(t *testing.T, m *Manager) {
	t.Helper()
	m.Start(context.Background())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := m.Shutdown(ctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	})
}

func fileState(t *testing.T, store *db.Store, album, song, slot string) domain.File {
	t.Helper()
	f, err := store.GetFile(context.Background(), domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: album, SongID: song, Slot: slot})
	if err != nil {
		t.Fatalf("slot %s/%s/%s: %v", album, song, slot, err)
	}
	return f
}

func runsOf(t *testing.T, store *db.Store, kind domain.ResourceKind, id string) []domain.Job {
	t.Helper()
	all, _, err := store.ListJobs(context.Background(), db.JobListFilter{Limit: 100, Sort: db.JobListSortCreatedAt, Order: db.JobListOrderDesc})
	if err != nil {
		t.Fatal(err)
	}
	var out []domain.Job
	for _, job := range all {
		if job.ResourceKind == kind && job.ResourceID == id {
			out = append(out, job)
		}
	}
	return out
}

// An album link adds an unresolved record and queues its one run in the
// same step; a second add of the record while that run is active answers
// duplicate_active with it, as a resubmit did before.
func TestAlbumAddQueuesOneRunPerRecord(t *testing.T) {
	t.Parallel()
	m, store := newRecordManager(t, keyedProcessor{}, config.Default())
	ctx := context.Background()

	first := m.SubmitBatch(ctx, []string{"album|us|100"}, nil)
	run := first.Results[0].Job
	if first.Accepted != 1 || run == nil {
		t.Fatalf("first add = %+v, want an accepted run", first)
	}
	if run.ResourceKind != domain.ResourceAlbum || run.ResourceID != "100" || run.Trigger != domain.TriggerManual ||
		run.Priority != domain.PriorityManual || run.CanonicalKey != "" {
		t.Fatalf("run = %+v, want a manual album run of record 100 without a canonical key", run)
	}
	album, err := store.GetAlbum(ctx, "100")
	if err != nil || album.ResolvedAt != nil || !album.WantedAll || album.State != domain.RecordNone {
		t.Fatalf("record = %+v (%v), want an unresolved whole-album record", album, err)
	}
	second := m.SubmitBatch(ctx, []string{"album|us|100"}, nil)
	if got := second.Results[0]; got.Status != domain.SubmitDuplicateActive || got.ExistingJobID != run.ID {
		t.Fatalf("second add = %+v, want duplicate_active for %s", got, run.ID)
	}
	if runs := runsOf(t, store, domain.ResourceAlbum, "100"); len(runs) != 1 {
		t.Fatalf("runs = %d, want one per record", len(runs))
	}
}

// An album-track link adds the song to its album record at once; a song
// link without its album waits as a pending add the resolver reads.
func TestSongAddsTrackOrPendingAdd(t *testing.T) {
	t.Parallel()
	m, store := newRecordManager(t, keyedProcessor{}, config.Default())
	ctx := context.Background()

	resp := m.SubmitBatch(ctx, []string{"song|us|222|100", "song|us|333"}, nil)
	if resp.Accepted != 2 || resp.Results[0].Job == nil || resp.Results[1].Job != nil {
		t.Fatalf("adds = %+v, want a run for the album-track link and none for the bare song", resp)
	}
	album, err := store.GetAlbum(ctx, "100")
	if err != nil || album.WantedAll {
		t.Fatalf("album = %+v (%v), want a record with one track wanted", album, err)
	}
	if f := fileState(t, store, "100", "222", domain.SlotMain); f.AudioState != domain.AudioPending {
		t.Fatalf("song slot = %s, want pending", f.AudioState)
	}
	pending, err := store.ListPending(ctx, domain.PendingAddPending)
	if err != nil || len(pending) != 1 || pending[0].Kind != domain.PendingSong || pending[0].CatalogID != "333" {
		t.Fatalf("pending adds = %+v (%v), want song 333", pending, err)
	}
}

type fakeCatalog struct {
	songAlbum    map[string]string
	artistAlbums map[string][]string
	err          error
	calls        int
	// includes are the include values the resolver asked for, in order.
	includes []string
}

func (c *fakeCatalog) AccountStorefront(context.Context) (string, error) { return "cn", nil }

func (c *fakeCatalog) SongAlbumID(_ context.Context, storefront, songID string) (string, error) {
	c.calls++
	if storefront != "cn" {
		return "", errors.New("read outside the account storefront")
	}
	if c.err != nil {
		return "", c.err
	}
	return c.songAlbum[songID], nil
}

func (c *fakeCatalog) ArtistAlbumIDs(_ context.Context, _, artistID, include string) ([]string, error) {
	c.calls++
	c.includes = append(c.includes, include)
	if !domain.ValidArtistInclude(include) {
		return nil, errors.New("include = " + include)
	}
	return c.artistAlbums[artistID], nil
}

type notFound struct{}

func (notFound) Error() string      { return "404 not found" }
func (notFound) NonRetryable() bool { return true }

// The resolver turns a song into its album record with that track wanted and
// an artist into its albums, each in the account storefront, and drops the
// pending rows. A song the storefront does not have fails at once.
func TestResolverTurnsPendingAddsIntoRecords(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Download.MaxAttempts = 1
	m, store := newRecordManager(t, keyedProcessor{}, cfg)
	ctx := context.Background()
	m.SetCatalog(&fakeCatalog{
		songAlbum:    map[string]string{"333": "300"},
		artistAlbums: map[string][]string{"9": {"901", "902"}},
	})
	if resp := m.SubmitBatch(ctx, []string{"song|us|333", "artist|us|9"}, nil); resp.Accepted != 2 {
		t.Fatalf("adds = %+v", resp)
	}
	m.resolvePending(ctx)

	if pending, _ := store.ListPending(ctx, ""); len(pending) != 0 {
		t.Fatalf("pending adds left = %+v, want none", pending)
	}
	if album, err := store.GetAlbum(ctx, "300"); err != nil || album.WantedAll {
		t.Fatalf("song's album = %+v (%v), want a record with one track", album, err)
	}
	fileState(t, store, "300", "333", domain.SlotMain)
	for _, id := range []string{"901", "902"} {
		album, err := store.GetAlbum(ctx, id)
		if err != nil || !album.WantedAll {
			t.Fatalf("artist album %s = %+v (%v), want a whole-album record", id, album, err)
		}
		sources, _ := store.RecordSources(ctx, domain.ResourceAlbum, id)
		if len(sources) != 1 || sources[0] != domain.SourceArtist {
			t.Fatalf("album %s sources = %v, want artist", id, sources)
		}
		if runs := runsOf(t, store, domain.ResourceAlbum, id); len(runs) != 1 || runs[0].Trigger != domain.TriggerArtist {
			t.Fatalf("album %s runs = %+v, want one artist run", id, runs)
		}
	}

	catalog := &fakeCatalog{err: notFound{}}
	m.SetCatalog(catalog)
	m.SubmitBatch(ctx, []string{"song|us|444"}, nil)
	m.resolvePending(ctx)
	failed, _ := store.ListPending(ctx, domain.PendingAddFailed)
	if len(failed) != 1 || failed[0].CatalogID != "444" || catalog.calls != 1 {
		t.Fatalf("failed adds = %+v after %d reads, want song 444 failed after one read", failed, catalog.calls)
	}
}

type batchFakeCatalog struct {
	fakeCatalog
	batchCalls int
	omit       map[string]bool
}

func (b *batchFakeCatalog) SongAlbumIDs(_ context.Context, _ string, songIDs []string) (map[string]string, error) {
	b.batchCalls++
	out := make(map[string]string, len(songIDs))
	for _, id := range songIDs {
		if b.omit[id] {
			continue
		}
		if alb := b.songAlbum[id]; alb != "" {
			out[id] = alb
		}
	}
	return out, nil
}

func TestResolverBatchesPendingSongAlbumReads(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Download.MaxAttempts = 1
	m, store := newRecordManager(t, keyedProcessor{}, cfg)
	ctx := context.Background()
	cat := &batchFakeCatalog{
		fakeCatalog: fakeCatalog{
			songAlbum: map[string]string{"s1": "a1", "s2": "a1", "s3": "a2"},
		},
		omit: map[string]bool{"s3": true},
	}
	m.SetCatalog(cat)
	if resp := m.SubmitBatch(ctx, []string{"song|us|s1", "song|us|s2", "song|us|s3"}, nil); resp.Accepted != 3 {
		t.Fatalf("adds = %+v", resp)
	}
	m.resolvePending(ctx)

	if pending, _ := store.ListPending(ctx, ""); len(pending) != 0 {
		t.Fatalf("pending left = %+v, want none", pending)
	}
	if cat.batchCalls != 1 {
		t.Fatalf("batchCalls = %d, want 1", cat.batchCalls)
	}
	// Only s3 (omitted from batch) should fall back to single SongAlbumID.
	if cat.calls != 1 {
		t.Fatalf("single fallback calls = %d, want 1 (for omitted s3)", cat.calls)
	}
	fileState(t, store, "a1", "s1", domain.SlotMain)
	fileState(t, store, "a1", "s2", domain.SlotMain)
	fileState(t, store, "a2", "s3", domain.SlotMain)
}

type interruptedCatalog struct {
	fakeCatalog
	cancel context.CancelFunc
}

func (c interruptedCatalog) SongAlbumIDs(_ context.Context, _ string, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		if id == "last" {
			c.cancel()
			return nil, context.Canceled
		}
		out[id] = "album-" + id
	}
	return out, nil
}

// A later page can block or be interrupted. Earlier catalog results must
// already be runnable, not waiting for the whole library to resolve.
func TestResolverPipelinesLargeSongAdds(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m.SetCatalog(&interruptedCatalog{cancel: cancel})
	var adds []domain.PendingAdd
	for i := range resolveLookahead + 1 {
		adds = append(adds, domain.PendingAdd{Kind: domain.PendingSong, CatalogID: fmt.Sprint(i + 1), Storefront: "us", Source: domain.SourceManual})
	}
	adds = append(adds, domain.PendingAdd{Kind: domain.PendingSong, CatalogID: "last", Storefront: "us", Source: domain.SourceManual})
	if err := m.AddPendingBatch(ctx, adds); err != nil {
		t.Fatal(err)
	}
	m.resolvePending(ctx)
	if ctx.Err() == nil || m.QueueStats().QueueDepth != resolveLookahead {
		t.Fatalf("later lookup blocked all earlier songs: ctx=%v, queue=%+v", ctx.Err(), m.QueueStats())
	}
}

// An artist add's include reaches the catalog read: albums and singles each
// ask the read for that part of the artist's releases.
func TestResolverPassesTheArtistsInclude(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Download.MaxAttempts = 1
	m, store := newRecordManager(t, keyedProcessor{}, cfg)
	ctx := context.Background()
	tests := []struct {
		artistID, include string
	}{{"9", domain.ArtistIncludeAlbums}, {"8", domain.ArtistIncludeSingles}}
	for _, tt := range tests {
		catalog := &fakeCatalog{artistAlbums: map[string][]string{tt.artistID: {tt.artistID + "01"}}}
		m.SetCatalog(catalog)
		resp := m.SubmitBatchWith(ctx, []string{"artist|us|" + tt.artistID}, nil, SubmitOptions{ArtistInclude: tt.include})
		if resp.Accepted != 1 {
			t.Fatalf("add = %+v, want artist %s accepted", resp, tt.artistID)
		}
		m.resolvePending(ctx)
		if !slices.Equal(catalog.includes, []string{tt.include}) {
			t.Fatalf("artist %s include reads = %v, want %q", tt.artistID, catalog.includes, tt.include)
		}
		if _, err := store.GetAlbum(ctx, tt.artistID+"01"); err != nil {
			t.Fatalf("artist %s album = %v, want a record", tt.artistID, err)
		}
	}
}

type hookCatalog struct {
	fakeCatalog
	onArtist func(include string) []string
}

func (c *hookCatalog) ArtistAlbumIDs(_ context.Context, _, _ string, include string) ([]string, error) {
	c.calls++
	c.includes = append(c.includes, include)
	return c.onArtist(include), nil
}

// A second submit with another include arriving while the resolver is reading
// the artist is preserved: the first pass keeps the unresolved complement
// pending and the next pass resolves it.
func TestResolverPreservesInFlightArtistInclude(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Download.MaxAttempts = 1
	m, store := newRecordManager(t, keyedProcessor{}, cfg)
	ctx := context.Background()

	submittedSecond := false
	catalog := &hookCatalog{onArtist: func(include string) []string {
		if include == domain.ArtistIncludeAlbums && !submittedSecond {
			submittedSecond = true
			resp := m.SubmitBatchWith(ctx, []string{"artist|us|77"}, nil, SubmitOptions{ArtistInclude: domain.ArtistIncludeSingles})
			if resp.Accepted != 1 {
				t.Errorf("in-flight singles add = %+v, want accepted", resp)
			}
		}
		if include == domain.ArtistIncludeAlbums {
			return []string{"7701"}
		}
		return []string{"7702"}
	}}
	m.SetCatalog(catalog)

	if resp := m.SubmitBatchWith(ctx, []string{"artist|us|77"}, nil, SubmitOptions{ArtistInclude: domain.ArtistIncludeAlbums}); resp.Accepted != 1 {
		t.Fatalf("albums add = %+v", resp)
	}
	m.resolvePending(ctx)
	m.resolvePending(ctx)

	if !slices.Equal(catalog.includes, []string{domain.ArtistIncludeAlbums, domain.ArtistIncludeSingles}) {
		t.Fatalf("catalog reads = %v, want [albums singles]", catalog.includes)
	}
	for _, id := range []string{"7701", "7702"} {
		if _, err := store.GetAlbum(ctx, id); err != nil {
			t.Fatalf("album %s missing after two passes: %v", id, err)
		}
	}
	if left, _ := store.ListPending(ctx, ""); len(left) != 0 {
		t.Fatalf("pending left = %+v, want empty", left)
	}
}

// A record run reads the album, plans its due slots and reports each one.
// A failed slot backs off 30 minutes and makes the run failed; the picker
// does not queue the record again before the backoff ends.
func TestRecordRunPlansAndReportsSlots(t *testing.T) {
	t.Parallel()
	p := &recordProcessor{dir: t.TempDir(), tracks: []string{"1", "2", "3"}, outcome: func(s PlannedSlot) error {
		switch s.SongID {
		case "2":
			return errors.New("decrypt failed")
		case "3":
			return errUnavailableCodec
		}
		return nil
	}}
	m, store := newRecordManager(t, p, config.Default())
	startManager(t, m)
	ctx := context.Background()

	run := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0].Job
	done := waitTerminal(t, m, run.ID)
	if done.Status != domain.JobFailed {
		t.Fatalf("run = %s %q, want failed: one slot failed", done.Status, done.Error)
	}
	plan := p.lastPlan()
	if !plan.Planned || len(plan.Slots) != 3 || plan.Slots[0].ItemID == "" || plan.Slots[0].Position != 1 {
		t.Fatalf("plan = %+v, want three planned slots with items", plan)
	}
	items, _ := store.ListItems(ctx, run.ID)
	if len(items) != 3 || items[0].Slot != domain.SlotMain || items[0].OwnerID != "100" {
		t.Fatalf("items = %+v, want one per slot", items)
	}
	if f := fileState(t, store, "100", "1", domain.SlotMain); f.AudioState != domain.AudioDone || f.Path == "" {
		t.Fatalf("slot 1 = %+v, want done at its claimed path", f)
	}
	failed := fileState(t, store, "100", "2", domain.SlotMain)
	if failed.AudioState != domain.AudioFailed || failed.Failures != 1 || failed.NextAttemptAt == nil ||
		failed.NextAttemptAt.Before(time.Now().Add(29*time.Minute)) {
		t.Fatalf("slot 2 = %+v, want failed once, due in 30 minutes", failed)
	}
	if f := fileState(t, store, "100", "3", domain.SlotMain); f.AudioState != domain.AudioUnavailable {
		t.Fatalf("slot 3 = %s, want unavailable", f.AudioState)
	}
	m.pickOnce(ctx)
	if runs := runsOf(t, store, domain.ResourceAlbum, "100"); len(runs) != 1 {
		t.Fatalf("runs = %d, want no new run before the backoff ends", len(runs))
	}
	album, _ := store.GetAlbum(ctx, "100")
	if album.TracksDone != 1 || album.TracksFailed != 1 || album.State != domain.RecordPartial {
		t.Fatalf("rollup = %+v, want partial with one done and one failed", album.Rollup)
	}
}

// A run that ends without planning, as a processor that ignores records
// does, counts no failure against a slot (its error is the run's, not the
// slot's). It fails, and the record's backoff holds it back instead of the
// picker queueing it again at once.
func TestRunThatNeverPlansCountsNoSlotFailure(t *testing.T) {
	t.Parallel()
	p := &recordProcessor{dir: t.TempDir(), tracks: []string{"1", "2"}, skipPlan: true}
	m, store := newRecordManager(t, p, config.Default())
	startManager(t, m)
	ctx := context.Background()

	run := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0].Job
	done := waitTerminal(t, m, run.ID)
	if done.Status != domain.JobFailed {
		t.Fatalf("run = %s, want failed: it planned nothing", done.Status)
	}
	for _, song := range []string{"1", "2"} {
		if f := fileState(t, store, "100", song, domain.SlotMain); f.AudioState != domain.AudioPending || f.Failures != 0 {
			t.Fatalf("slot %s = %+v, want pending without a failure", song, f)
		}
	}
	m.pickOnce(ctx)
	if runs := runsOf(t, store, domain.ResourceAlbum, "100"); len(runs) != 1 {
		t.Fatalf("runs = %d, want one: the record's backoff holds it", len(runs))
	}
}

// nonRetryableErr is an error that says a retry cannot pass, as an amp-api
// 4xx does.
type nonRetryableErr struct{ msg string }

func (e nonRetryableErr) Error() string      { return e.msg }
func (e nonRetryableErr) NonRetryable() bool { return true }

// A non-retryable run error (a 403 on the record's read) gives up no slot:
// before planning it counts none, after planning each slot it left counts
// one failure.
func TestNonRetryableRunErrorGivesUpNoSlot(t *testing.T) {
	t.Parallel()
	forbidden := nonRetryableErr{"catalog 403"}
	for name, p := range map[string]*recordProcessor{
		"before planning": {runErr: forbidden},
		"after planning":  {leaveErr: forbidden},
	} {
		t.Run(name, func(t *testing.T) {
			p.dir, p.tracks = t.TempDir(), []string{"1", "2"}
			m, store := newRecordManager(t, p, config.Default())
			startManager(t, m)
			ctx := context.Background()

			run := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0].Job
			if done := waitTerminal(t, m, run.ID); done.Status != domain.JobFailed {
				t.Fatalf("run = %s, want failed", done.Status)
			}
			want, failures := domain.AudioPending, 0
			if p.leaveErr != nil {
				want, failures = domain.AudioFailed, 1
			}
			for _, song := range []string{"1", "2"} {
				if f := fileState(t, store, "100", song, domain.SlotMain); f.AudioState != want || f.Failures != failures {
					t.Fatalf("slot %s = %s with %d failures, want %s with %d", song, f.AudioState, f.Failures, want, failures)
				}
			}
		})
	}
}

// An unresolved record whose run fails has no slot to carry the failure; the
// picker holds it back instead of queueing a run every time one ends.
func TestUnresolvedRecordBacksOffAfterAFailedRun(t *testing.T) {
	t.Parallel()
	m, store := newRecordManager(t, &recordProcessor{}, config.Default())
	m.processor = resolveFailsProcessor{}
	startManager(t, m)
	ctx := context.Background()

	run := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0].Job
	if done := waitTerminal(t, m, run.ID); done.Status != domain.JobFailed {
		t.Fatalf("run = %s, want failed", done.Status)
	}
	m.pickOnce(ctx)
	if runs := runsOf(t, store, domain.ResourceAlbum, "100"); len(runs) != 1 {
		t.Fatalf("runs = %d, want the record held back", len(runs))
	}
	// A new add of the record clears the hold.
	if again := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0]; again.Job == nil {
		t.Fatalf("add after the failure = %+v, want a new run", again)
	}
}

// A picker pass that read the empty backoff map before a run finalized must
// re-check backoff after RecordNeedsRun observes the terminal state so the
// failed run's hold is never bypassed.
func TestPickOneRechecksBackoffAfterRunFinalizes(t *testing.T) {
	t.Parallel()
	hold := make(chan struct{})
	started := make(chan struct{}, 1)
	p := &blockingFailProcessor{hold: hold, started: started}
	m, store := newRecordManager(t, p, config.Default())
	startManager(t, m)
	ctx := context.Background()

	run := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0].Job
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for run to start")
	}

	var once sync.Once
	m.beforePickRecheck = func() {
		once.Do(func() {
			close(hold)
			if done := waitTerminal(t, m, run.ID); done.Status != domain.JobFailed {
				t.Errorf("run = %s, want failed", done.Status)
			}
		})
	}
	m.pickOne(ctx, db.RecordRef{Kind: domain.ResourceAlbum, ID: "100", Priority: domain.PriorityManual}, time.Now().UTC())
	if runs := runsOf(t, store, domain.ResourceAlbum, "100"); len(runs) != 1 {
		t.Fatalf("runs = %d, want 1 (backoff must hold the record)", len(runs))
	}
}

type blockingFailProcessor struct {
	keyedProcessor
	hold    chan struct{}
	started chan struct{}
}

func (p *blockingFailProcessor) ProcessJob(ctx context.Context, _ domain.Job, _ Reporter) error {
	select {
	case p.started <- struct{}{}:
	default:
	}
	select {
	case <-p.hold:
	case <-ctx.Done():
		return ctx.Err()
	}
	return errors.New("catalog 503")
}

type resolveFailsProcessor struct{ keyedProcessor }

func (resolveFailsProcessor) ProcessJob(context.Context, domain.Job, Reporter) error {
	return errors.New("catalog 503")
}

// Cancel on a record run pauses the record: the run ends cancelled with its
// running slots back to pending, nothing queues the record again, and Resume
// lets the picker run it.
func TestCancelPausesTheRecordAndResumeRunsIt(t *testing.T) {
	t.Parallel()
	hold := make(chan struct{})
	p := &recordProcessor{dir: t.TempDir(), tracks: []string{"1"}, hold: hold, started: make(chan domain.Job, 4)}
	m, store := newRecordManager(t, p, config.Default())
	startManager(t, m)
	ctx := context.Background()

	run := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0].Job
	<-p.started
	if err := m.Cancel(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	done := waitTerminal(t, m, run.ID)
	if done.Status != domain.JobCancelled || done.Error != "paused" {
		t.Fatalf("run = %s %q, want cancelled by the pause", done.Status, done.Error)
	}
	if album, _ := store.GetAlbum(ctx, "100"); !album.Paused {
		t.Fatal("record not paused")
	}
	m.pickOnce(ctx)
	if runs := runsOf(t, store, domain.ResourceAlbum, "100"); len(runs) != 1 {
		t.Fatalf("runs = %d, want none queued for a paused record", len(runs))
	}

	close(hold)
	if err := m.Resume(ctx, domain.ResourceAlbum, "100"); err != nil {
		t.Fatal(err)
	}
	if runs := runsOf(t, store, domain.ResourceAlbum, "100"); len(runs) != 2 {
		t.Fatalf("runs after Resume = %d, want the resumed run queued before Resume returns", len(runs))
	}
	var resumed domain.Job
	select {
	case resumed = <-p.started:
	case <-time.After(5 * time.Second):
		t.Fatal("no run after Resume")
	}
	if done := waitTerminal(t, m, resumed.ID); done.Status != domain.JobCompleted {
		t.Fatalf("resumed run = %s %q, want completed", done.Status, done.Error)
	}
	if f := fileState(t, store, "100", "1", domain.SlotMain); f.AudioState != domain.AudioDone {
		t.Fatalf("slot = %s, want done", f.AudioState)
	}
}

// A reset is refused while the record has a run, then re-arms the slots and
// queues a run with trigger reset that replaces each done file at its stored
// path. Retry of a failed run re-arms only the failed and given-up slots.
func TestResetAndRetryQueueRunsWithTriggerReset(t *testing.T) {
	t.Parallel()
	failSong2 := true
	p := &recordProcessor{dir: t.TempDir(), tracks: []string{"1", "2"}, outcome: func(s PlannedSlot) error {
		if s.SongID == "2" && failSong2 {
			return errors.New("boom")
		}
		return nil
	}}
	cfg := config.Default()
	cfg.Download.GiveUpAfterRuns = 1
	m, store := newRecordManager(t, p, cfg)
	ctx := context.Background()

	run := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0].Job
	if _, err := m.Reset(ctx, ResetRequest{Kind: domain.ResourceAlbum, ID: "100", What: ResetAudio}); !errors.Is(err, db.ErrRunActive) {
		t.Fatalf("reset with a queued run = %v, want ErrRunActive", err)
	}
	startManager(t, m)
	if done := waitTerminal(t, m, run.ID); done.Status != domain.JobFailed {
		t.Fatalf("first run = %s, want failed", done.Status)
	}
	if f := fileState(t, store, "100", "2", domain.SlotMain); f.AudioState != domain.AudioGivenUp {
		t.Fatalf("slot 2 = %s, want given up after give_up_after_runs 1", f.AudioState)
	}

	failSong2 = false
	if err := m.Retry(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	retried := runsOf(t, store, domain.ResourceAlbum, "100")
	if len(retried) != 2 || retried[0].Trigger != domain.TriggerReset {
		t.Fatalf("runs after retry = %+v, want a new reset run", retried)
	}
	waitTerminal(t, m, retried[0].ID)
	if plan := p.lastPlan(); len(plan.Slots) != 1 || plan.Slots[0].SongID != "2" {
		t.Fatalf("retry plan = %+v, want only the given-up slot", plan.Slots)
	}

	result, err := m.Reset(ctx, ResetRequest{Kind: domain.ResourceAlbum, ID: "100", What: ResetAudio, SongIDs: []string{"1"}})
	if err != nil || result.Slots != 1 || result.Run == nil || result.Run.Trigger != domain.TriggerReset {
		t.Fatalf("reset = %+v (%v), want one slot and a reset run", result, err)
	}
	waitTerminal(t, m, result.Run.ID)
	plan := p.lastPlan()
	if len(plan.Slots) != 1 || !plan.Slots[0].Replace || plan.Slots[0].FixedPath == "" {
		t.Fatalf("reset plan = %+v, want the done slot replaced at its stored path", plan.Slots)
	}
	if again, err := m.RetryRun(ctx, run.ID); err != nil || again.Job != nil || !again.AlreadyDownloaded {
		t.Fatalf("retry of a complete record = %+v (%v), want already downloaded", again, err)
	}
}

// A retry of a failed run whose record has only missing files left queues a
// run that downloads them again; the missing slots are not left waiting for
// a reset nothing would start.
func TestRetryDownloadsMissingFiles(t *testing.T) {
	t.Parallel()
	failSong2 := true
	p := &recordProcessor{dir: t.TempDir(), tracks: []string{"1", "2"}, outcome: func(s PlannedSlot) error {
		if s.SongID == "2" && failSong2 {
			return errors.New("boom")
		}
		return nil
	}}
	m, store := newRecordManager(t, p, config.Default())
	ctx := context.Background()
	startManager(t, m)

	run := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0].Job
	if done := waitTerminal(t, m, run.ID); done.Status != domain.JobFailed {
		t.Fatalf("first run = %s, want failed", done.Status)
	}
	failSong2 = false
	reset, err := m.Reset(ctx, ResetRequest{Kind: domain.ResourceAlbum, ID: "100", What: ResetAudio, SongIDs: []string{"2"}})
	if err != nil || reset.Run == nil {
		t.Fatalf("reset = %+v (%v), want a run", reset, err)
	}
	waitTerminal(t, m, reset.Run.ID)
	key := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "100", SongID: "1", Slot: domain.SlotMain}
	if marked, err := store.MarkFileMissing(ctx, key, time.Now().UTC()); err != nil || !marked {
		t.Fatalf("mark missing = %v (%v)", marked, err)
	}

	res, err := m.RetryRun(ctx, run.ID)
	if err != nil || res.Job == nil {
		t.Fatalf("retry with only a missing file = %+v (%v), want a queued run", res, err)
	}
	waitTerminal(t, m, res.Job.ID)
	if plan := p.lastPlan(); len(plan.Slots) != 1 || plan.Slots[0].SongID != "1" {
		t.Fatalf("retry plan = %+v, want the missing slot", plan.Slots)
	}
	if f := fileState(t, store, "100", "1", domain.SlotMain); f.AudioState != domain.AudioDone {
		t.Fatalf("slot 1 = %s, want done again", f.AudioState)
	}
}

// Submitting a downloaded album again after a disk check marked a file
// missing queues a run for that file: the user asked for the album, and a
// missing file is not downloaded.
func TestSubmitAgainDownloadsMissingFiles(t *testing.T) {
	t.Parallel()
	p := &recordProcessor{dir: t.TempDir(), tracks: []string{"1", "2"}}
	m, store := newRecordManager(t, p, config.Default())
	ctx := context.Background()
	startManager(t, m)

	run := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0].Job
	if done := waitTerminal(t, m, run.ID); done.Status != domain.JobCompleted {
		t.Fatalf("first run = %s, want completed", done.Status)
	}
	key := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "100", SongID: "2", Slot: domain.SlotMain}
	if marked, err := store.MarkFileMissing(ctx, key, time.Now().UTC()); err != nil || !marked {
		t.Fatalf("mark missing = %v (%v)", marked, err)
	}

	again := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0]
	if again.Status != domain.SubmitAccepted || again.Job == nil {
		t.Fatalf("submit with a missing file = %+v, want an accepted run", again)
	}
	waitTerminal(t, m, again.Job.ID)
	if plan := p.lastPlan(); len(plan.Slots) != 1 || plan.Slots[0].SongID != "2" {
		t.Fatalf("plan = %+v, want the missing slot", plan.Slots)
	}
	if f := fileState(t, store, "100", "2", domain.SlotMain); f.AudioState != domain.AudioDone {
		t.Fatalf("slot 2 = %s, want done again", f.AudioState)
	}
}

// A submit with a codec order does not change the first quality of an album
// whose tracks are done: another quality is a slot of its own.
func TestSubmitKeepsTheQualityOfADownloadedRecord(t *testing.T) {
	t.Parallel()
	m, store := newRecordManager(t, &recordProcessor{dir: t.TempDir(), tracks: []string{"1"}}, config.Default())
	ctx := context.Background()
	startManager(t, m)

	run := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0].Job
	waitTerminal(t, m, run.ID)
	aac := &config.DownloadOverrides{QualityPriority: &[]string{"aac"}}
	if res := m.SubmitBatch(ctx, []string{"album|us|100"}, aac).Results[0]; res.Status != domain.SubmitAlreadyDownloaded {
		t.Fatalf("submit with aac = %+v, want already_downloaded", res)
	}
	album, err := store.GetAlbum(ctx, "100")
	if err != nil {
		t.Fatal(err)
	}
	if album.Overrides != nil && album.Overrides.QualityPriority != nil {
		t.Fatalf("overrides = %+v, want the first add's (none)", album.Overrides)
	}
}

// A retry of a record's run that the full queue cannot take queues nothing
// and is not "already downloaded": the scheduler queues the record later.
func TestRetryWithAFullQueueWaits(t *testing.T) {
	t.Parallel()
	m, _ := newRecordManager(t, &recordProcessor{dir: t.TempDir(), tracks: []string{"1"}}, config.Default())
	m.capacity = 1
	ctx := context.Background()

	run := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0].Job
	if err := m.Cancel(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if other := m.SubmitBatch(ctx, []string{"album|us|200"}, nil).Results[0]; other.Job == nil {
		t.Fatalf("second album = %+v, want a queued run filling the queue", other)
	}
	res, err := m.RetryRun(ctx, run.ID)
	if err != nil || res.Job != nil || res.AlreadyDownloaded {
		t.Fatalf("retry with a full queue = %+v (%v), want neither a run nor already downloaded", res, err)
	}
}

// The library monitor does not add back an album removed from amdl; a
// manual add does, and clears the removal.
func TestAddAlbumsSkipsRemovedRecords(t *testing.T) {
	t.Parallel()
	m, store := newRecordManager(t, keyedProcessor{}, config.Default())
	ctx := context.Background()
	now := time.Now().UTC()
	if _, err := store.AddAlbum(ctx, db.AlbumAdd{ID: "100", WantedAll: true, Source: domain.SourceManual, Now: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeleteRecord(ctx, domain.ResourceAlbum, "100", now); err != nil {
		t.Fatal(err)
	}

	out, err := m.AddAlbums(ctx, domain.SourceLibrarySync, "", []string{"100", "200"})
	if err != nil || out["100"] != AddTombstoned || out["200"] != AddQueued {
		t.Fatalf("AddAlbums = %v (%v), want 100 tombstoned and 200 queued", out, err)
	}
	if _, err := store.GetAlbum(ctx, "100"); !errors.Is(err, db.ErrRecordNotFound) {
		t.Fatalf("removed album = %v, want it still removed", err)
	}
	if runs := runsOf(t, store, domain.ResourceAlbum, "200"); len(runs) != 1 || runs[0].Priority != domain.PriorityAuto ||
		runs[0].Trigger != domain.TriggerLibrarySync {
		t.Fatalf("library album runs = %+v, want one auto library_sync run", runs)
	}

	if resp := m.SubmitBatch(ctx, []string{"album|us|100"}, nil); resp.Results[0].Job == nil {
		t.Fatalf("manual add = %+v, want a run", resp)
	}
	if again, _ := m.AddAlbums(ctx, domain.SourceLibrarySync, "", []string{"100"}); again["100"] == AddTombstoned {
		t.Fatal("a manual add did not clear the removal")
	}
}

// A picker pass whose list was read before a run did the record's work
// queues nothing for it: the list is rechecked under the lock.
func TestPickerSkipsRecordWhoseWorkIsDone(t *testing.T) {
	t.Parallel()
	p := &recordProcessor{dir: t.TempDir(), tracks: []string{"1", "2"}}
	m, store := newRecordManager(t, p, config.Default())
	ctx := context.Background()
	startManager(t, m)

	run := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0].Job
	if done := waitTerminal(t, m, run.ID); done.Status != domain.JobCompleted {
		t.Fatalf("run = %s, want completed", done.Status)
	}
	stale := []db.RecordRef{{Kind: domain.ResourceAlbum, ID: "100", Priority: domain.PriorityManual}}
	m.pickRecords(ctx, stale, time.Now().UTC())
	if runs := runsOf(t, store, domain.ResourceAlbum, "100"); len(runs) != 1 {
		t.Fatalf("runs = %d, want only the first", len(runs))
	}
}

// The picker queues one run per record with work, auto class after manual,
// and a retry run for a record whose failed slot is due again.
func TestPickerQueuesEligibleRecords(t *testing.T) {
	t.Parallel()
	m, store := newRecordManager(t, keyedProcessor{}, config.Default())
	ctx := context.Background()
	now := time.Now().UTC()
	for _, add := range []db.AlbumAdd{
		{ID: "auto", WantedAll: true, Source: domain.SourceLibrarySync, Priority: domain.PriorityAuto, Now: now},
		{ID: "manual", SongIDs: []string{"1"}, Source: domain.SourceManual, Now: now},
	} {
		if _, err := store.AddAlbum(ctx, add); err != nil {
			t.Fatal(err)
		}
	}
	key := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "manual", SongID: "1", Slot: domain.SlotMain}
	if _, err := store.MarkFileFailed(ctx, key, db.FileFailure{Error: "boom", Now: now.Add(-time.Hour), GiveUpAfter: 3}); err != nil {
		t.Fatal(err)
	}

	m.pickOnce(ctx)
	queued, err := store.QueuedJobIDs(ctx)
	if err != nil || len(queued) != 2 {
		t.Fatalf("queued = %v (%v), want one run per record", queued, err)
	}
	first, _ := store.GetJob(ctx, queued[0])
	if first.ResourceID != "manual" || first.Trigger != domain.TriggerRetry {
		t.Fatalf("first queued run = %+v, want the manual record's retry", first)
	}
	m.pickOnce(ctx)
	if again, _ := store.QueuedJobIDs(ctx); len(again) != 2 {
		t.Fatalf("queued after a second pass = %v, want still one run per record", again)
	}
	now2, err := m.DownloadNow(ctx, queued[1])
	if err != nil || now2.Priority != domain.PriorityNow {
		t.Fatalf("DownloadNow = %+v (%v)", now2, err)
	}
	if order, _ := store.QueuedJobIDs(ctx); order[0] != queued[1] {
		t.Fatalf("run order = %v, want %s first", order, queued[1])
	}
}

// Startup sets the slots a stopped process left running back to pending.
func TestRecoverUnfinishedReleasesRunningSlots(t *testing.T) {
	t.Parallel()
	m, store := newRecordManager(t, keyedProcessor{}, config.Default())
	ctx := context.Background()
	now := time.Now().UTC()
	if _, err := store.AddAlbum(ctx, db.AlbumAdd{ID: "100", SongIDs: []string{"1"}, Source: domain.SourceManual, Now: now}); err != nil {
		t.Fatal(err)
	}
	key := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "100", SongID: "1", Slot: domain.SlotMain}
	if err := store.ClaimPath(ctx, key, filepath.Join(t.TempDir(), "1.m4a"), "job-gone", now); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RecoverUnfinished(ctx); err != nil {
		t.Fatal(err)
	}
	if f := fileState(t, store, "100", "1", domain.SlotMain); f.AudioState != domain.AudioPending || f.Failures != 0 {
		t.Fatalf("slot = %+v, want pending without a failure", f)
	}
}

// Both tracks have old files and both will be pending after recovery. Only
// the explicit reset may replace its file or use the reset's codec order.
func TestRecoverUnfinishedPreservesResetIntentPerSlot(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cfg := config.Default()
	cfg.Download.DownloadsDir = t.TempDir()
	cfg.Download.QualityPriority = []string{"ec3"}
	manager := func(store *db.Store) *Manager {
		m := NewManager(store, events.NewHub(), keyedProcessor{}, 1, slog.Default())
		m.SetConfig(func() config.Config { return cfg })
		return m
	}
	store, path := dbtest.OpenPath(t, db.Options{})
	m := manager(store)
	saved := []string{"alac", "aac"}
	if _, err := store.AddAlbum(ctx, db.AlbumAdd{ID: "album", Source: domain.SourceManual,
		Overrides: &config.DownloadOverrides{QualityPriority: &saved}, Now: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	seedPendingAlbum(t, store, "album", domain.AudioDone, domain.AudioDone)
	retry := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "album", SongID: "101", Slot: domain.SlotMain}
	reset := retry
	reset.SongID = "102"
	if _, err := store.MarkFileFailed(ctx, retry, db.FileFailure{Error: "timeout", Now: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	confirmed := []string{"102:main"}
	codecs := []string{"aac", "alac"}
	res, err := m.Reset(ctx, ResetRequest{Kind: reset.OwnerKind, ID: reset.OwnerID, What: ResetAudio,
		SongIDs: []string{reset.SongID}, ReplaceSlots: &confirmed, Slot: domain.SlotMain, Codecs: codecs})
	if err != nil || res.Run == nil || res.Slots != 1 {
		t.Fatalf("reset = %+v, %v", res, err)
	}
	f := fileState(t, store, retry.OwnerID, retry.SongID, retry.Slot)
	if f.AudioState != domain.AudioFailed || f.NextAttemptAt == nil || f.NextAttemptAt.After(time.Now()) {
		t.Fatalf("101 should be due independently of the reset: %+v", f)
	}

	claimAndPlan := func(m *Manager) Plan {
		t.Helper()
		c, ok, err := m.claimNext(ctx)
		if err != nil || !ok || c.job.ID != res.Run.ID || c.job.Trigger != domain.TriggerReset {
			t.Fatalf("claim = %+v, %v, %v, want reset run %s", c.job, ok, err, res.Run.ID)
		}
		t.Cleanup(func() { c.cancel(nil) })
		if got := c.job.Overrides.Apply(cfg).Download.QualityPriority; !slices.Equal(got, saved) {
			t.Fatalf("run priority = %v, want %v", got, saved)
		}
		plan, err := m.PlanRun(ctx, c.job)
		if err != nil || len(plan.Slots) != 2 {
			t.Fatalf("plan = %+v, %v", plan, err)
		}
		byKey := map[domain.FileKey]PlannedSlot{}
		for _, slot := range plan.Slots {
			byKey[slot.FileKey] = slot
		}
		// The retry inherits the run's saved priority.
		for key, wantCodecs := range map[domain.FileKey][]string{retry: nil, reset: codecs} {
			slot := byKey[key]
			wantPath := filepath.Join(cfg.Download.DownloadsDir, key.OwnerID, key.SongID+".m4a")
			if slot.FixedPath != wantPath || slot.Replace != (key == reset) || !slices.Equal(slot.QualityPriority, wantCodecs) {
				t.Fatalf("slot %+v = %+v, want path %q, replace %v, priority %v", key, slot, wantPath, key == reset, wantCodecs)
			}
		}
		return plan
	}
	for _, slot := range claimAndPlan(m).Slots {
		if err := m.ClaimSlot(ctx, res.Run.ID, slot.FileKey, slot.FixedPath); err != nil {
			t.Fatal(err)
		}
	}
	// A later front request must stay queued behind the interrupted run.
	next := submitOne(t, m, "station|us|next")
	if front, err := m.DownloadNow(ctx, next); err != nil || front.Priority != domain.PriorityNow || front.Priority >= res.Run.Priority {
		t.Fatalf("promote = %+v, %v, want higher priority than %d", front, err, res.Run.Priority)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if job, err := reopened.GetJob(ctx, res.Run.ID); err != nil || job.Status != domain.JobRunning {
		t.Fatalf("interrupted run = %+v, %v", job, err)
	}
	for _, key := range []domain.FileKey{retry, reset} {
		if f, err := reopened.GetFile(ctx, key); err != nil || f.AudioState != domain.AudioRunning || f.LastRunID != res.Run.ID {
			t.Fatalf("interrupted slot = %+v, %v", f, err)
		}
	}
	restarted := manager(reopened)
	if n, err := restarted.RecoverUnfinished(ctx); err != nil || n != 2 {
		t.Fatalf("recovered = %d, %v, want both runs", n, err)
	}
	if ids, err := reopened.QueuedJobIDs(ctx); err != nil || !slices.Equal(ids, []string{res.Run.ID, next}) {
		t.Fatalf("queue = %v, %v, want [%s %s]", ids, err, res.Run.ID, next)
	}
	for key, failures := range map[domain.FileKey]int{retry: 1, reset: 0} {
		if f, err := reopened.GetFile(ctx, key); err != nil || f.AudioState != domain.AudioPending || f.Failures != failures {
			t.Fatalf("recovered slot = %+v, %v, want pending with %d failures", f, err, failures)
		}
	}
	album, err := reopened.GetAlbum(ctx, "album")
	if err != nil {
		t.Fatal(err)
	}
	if got := album.Overrides.Apply(cfg).Download.QualityPriority; !slices.Equal(got, saved) {
		t.Fatalf("record priority = %v, want %v", got, saved)
	}
	claimAndPlan(restarted)
}

// restartProcessor writes items as internal/media does: song 1 fails, song 2
// blocks until the run's context ends while block is set, else lands.
type restartProcessor struct {
	keyedProcessor
	dir     string
	block   bool
	claimed chan struct{}
}

func (p *restartProcessor) ProcessJob(ctx context.Context, job domain.Job, reporter Reporter) error {
	rr := reporter.(RecordReporter)
	tracks := []domain.Track{{SongID: "1", TrackNumber: 1, SongNumber: 1}, {SongID: "2", TrackNumber: 2, SongNumber: 2}}
	if err := rr.ApplyAlbumRead(ctx, db.AlbumRead{Album: domain.Album{ID: job.ResourceID, Name: "A", ReleaseTrackCount: 2}, Tracks: tracks, Storefront: "us"}); err != nil {
		return err
	}
	plan, err := rr.PlanRun(ctx, job)
	if err != nil {
		return err
	}
	items, err := reporter.ListItems(ctx, job.ID)
	if err != nil {
		return err
	}
	byID := map[string]domain.JobItem{}
	for _, item := range items {
		byID[item.ID] = item
	}
	for _, slot := range plan.Slots {
		item := byID[slot.ItemID]
		if err := rr.ClaimSlot(ctx, job.ID, slot.FileKey, filepath.Join(p.dir, slot.SongID+".m4a")); err != nil {
			return err
		}
		if slot.SongID == "1" {
			item.Status, item.Error = domain.ItemFailed, "decrypt failed"
			if err := reporter.UpdateItem(ctx, &item); err != nil {
				return err
			}
			if _, err := rr.SlotFailed(ctx, job.ID, slot.FileKey, errors.New("decrypt failed")); err != nil {
				return err
			}
			continue
		}
		if p.block {
			close(p.claimed)
			<-ctx.Done()
			return ctx.Err()
		}
		item.Status = domain.ItemCompleted
		if err := reporter.UpdateItem(ctx, &item); err != nil {
			return err
		}
		if err := rr.SlotDone(ctx, job.ID, slot.FileKey, db.FileOutcome{Codec: "alac"}); err != nil {
			return err
		}
	}
	return nil
}

// A run recovered after a restart re-plans without the slot it failed
// before the restart (that slot waits for its backoff), and still ends
// failed with that slot's item failed.
func TestRecoveredRunKeepsASlotFailedBeforeTheRestart(t *testing.T) {
	t.Parallel()
	store := dbtest.Open(t)
	dir := t.TempDir()
	cfg := config.Default()
	ctx := context.Background()
	manager := func(p Processor) *Manager {
		m := NewManager(store, events.NewHub(), p, 1, slog.Default())
		m.SetConfig(func() config.Config { return cfg })
		return m
	}

	first := &restartProcessor{dir: dir, block: true, claimed: make(chan struct{})}
	m1 := manager(first)
	m1.Start(ctx)
	run := m1.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0].Job
	select {
	case <-first.claimed:
	case <-time.After(5 * time.Second):
		t.Fatal("song 2 was never claimed")
	}
	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := m1.Shutdown(stopCtx); err != nil {
		t.Fatal(err)
	}

	m2 := manager(&restartProcessor{dir: dir})
	if _, err := m2.RecoverUnfinished(ctx); err != nil {
		t.Fatal(err)
	}
	startManager(t, m2)
	done := waitTerminal(t, m2, run.ID)
	if done.Status != domain.JobFailed || done.FailedItems != 1 || done.CompletedItems != 1 {
		t.Fatalf("recovered run = %s (completed %d, failed %d), want failed with one item failed and one completed",
			done.Status, done.CompletedItems, done.FailedItems)
	}
	if f := fileState(t, store, "100", "1", domain.SlotMain); f.AudioState != domain.AudioFailed || f.Failures != 1 {
		t.Fatalf("slot 1 = %s with %d failures, want failed once", f.AudioState, f.Failures)
	}
	if f := fileState(t, store, "100", "2", domain.SlotMain); f.AudioState != domain.AudioDone {
		t.Fatalf("slot 2 = %s, want done", f.AudioState)
	}
}

// albumMark is album id's record mark, as search hits carry it.
func albumMark(t *testing.T, store *db.Store, id string) domain.ResourceMark {
	t.Helper()
	marks, err := store.RecordMarks(context.Background(), domain.ResourceAlbum, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	m, ok := marks[id]
	if !ok {
		t.Fatalf("no mark for album %s", id)
	}
	return m
}

// One song of an album downloaded first leaves a record complete in itself
// whose mark says it wants only that song; the album link then downloads
// the tracks it lacks instead of answering already_downloaded.
func TestAlbumAfterOneOfItsSongsDownloadsTheRest(t *testing.T) {
	t.Parallel()
	p := &recordProcessor{dir: t.TempDir(), tracks: []string{"1", "2"}}
	m, store := newRecordManager(t, p, config.Default())
	ctx := context.Background()
	startManager(t, m)

	song := m.SubmitBatch(ctx, []string{"song|us|1|100"}, nil).Results[0]
	if song.Job == nil {
		t.Fatalf("song add = %+v, want a run", song)
	}
	waitTerminal(t, m, song.Job.ID)
	if mark := albumMark(t, store, "100"); mark.State != domain.RecordComplete || mark.WantedAll || mark.TracksWanted != 1 {
		t.Fatalf("mark after the song = %+v, want complete with wanted_all false", mark)
	}

	album := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0]
	if album.Status != domain.SubmitAccepted || album.Job == nil {
		t.Fatalf("album add = %+v, want an accepted run", album)
	}
	waitTerminal(t, m, album.Job.ID)
	if plan := p.lastPlan(); len(plan.Slots) != 1 || plan.Slots[0].SongID != "2" {
		t.Fatalf("plan = %+v, want only the missing track", plan.Slots)
	}
	if mark := albumMark(t, store, "100"); mark.State != domain.RecordComplete || !mark.WantedAll || mark.TracksDone != 2 {
		t.Fatalf("mark after the album = %+v, want the whole album done", mark)
	}
}

// The whole album added while a run of one of its songs runs is taken: the
// picker downloads the rest after that run. A second add of the same song
// asks for nothing new and still answers duplicate_active.
func TestAlbumAddWhileASongRunsIsAccepted(t *testing.T) {
	t.Parallel()
	p := &recordProcessor{dir: t.TempDir(), tracks: []string{"1", "2"}, hold: make(chan struct{}), started: make(chan domain.Job, 4)}
	m, store := newRecordManager(t, p, config.Default())
	ctx := context.Background()
	startManager(t, m)

	song := m.SubmitBatch(ctx, []string{"song|us|1|100"}, nil).Results[0]
	if song.Job == nil {
		t.Fatalf("song add = %+v, want a run", song)
	}
	select {
	case <-p.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the song's run did not start")
	}

	album := m.SubmitBatch(ctx, []string{"album|us|100"}, nil)
	if got := album.Results[0]; album.Accepted != 1 || got.Status != domain.SubmitAccepted || got.Job != nil ||
		got.Resource == nil || got.Resource.ID != "100" {
		t.Fatalf("album add during the song's run = %+v, want accepted without a run", got)
	}
	again := m.SubmitBatch(ctx, []string{"song|us|1|100"}, nil).Results[0]
	if again.Status != domain.SubmitDuplicateActive || again.ExistingJobID != song.Job.ID {
		t.Fatalf("the same song again = %+v, want duplicate_active for %s", again, song.Job.ID)
	}

	close(p.hold)
	waitTerminal(t, m, song.Job.ID)
	// The run planned after the album add, so it downloads both tracks.
	if a, err := store.GetAlbum(ctx, "100"); err != nil || a.TracksDone != 2 {
		t.Fatalf("album 100 = %+v (%v), want 2 tracks done", a, err)
	}
}

// A song link without its album names a song an album record already
// lists: it is added there at once, without a catalog read, and answers
// already_downloaded when its track is done, or queues a run for it.
func TestSongLinkOfAHeldSongAnswersAtOnce(t *testing.T) {
	t.Parallel()
	p := &recordProcessor{dir: t.TempDir(), tracks: []string{"1", "2"}}
	m, store := newRecordManager(t, p, config.Default())
	ctx := context.Background()
	startManager(t, m)

	first := m.SubmitBatch(ctx, []string{"song|us|1|100"}, nil).Results[0]
	waitTerminal(t, m, first.Job.ID)

	held := m.SubmitBatch(ctx, []string{"song|us|1"}, nil).Results[0]
	if held.Status != domain.SubmitAlreadyDownloaded || held.Resource == nil || held.Resource.ID != "100" {
		t.Fatalf("bare link of a downloaded song = %+v, want already_downloaded naming album 100", held)
	}
	other := m.SubmitBatch(ctx, []string{"song|us|2"}, nil).Results[0]
	if other.Status != domain.SubmitAccepted || other.Job == nil {
		t.Fatalf("bare link of a listed song = %+v, want an accepted run", other)
	}
	if pending, err := store.ListPending(ctx, ""); err != nil || len(pending) != 0 {
		t.Fatalf("pending adds = %+v (%v), want none", pending, err)
	}
	waitTerminal(t, m, other.Job.ID)
	if f := fileState(t, store, "100", "2", domain.SlotMain); f.AudioState != domain.AudioDone {
		t.Fatalf("song 2 = %s, want done", f.AudioState)
	}
}

// Completed record runs clean up the record's resume artifacts once no
// resumable (pending, running, or failed) audio slots remain, while partial
// failures, pauses, and covers/lyrics runs with a failed track in backoff keep
// the record's checkpoints intact.
func TestManagerCleansRecordArtifactsOnlyWhenNoResumableSlotsRemain(t *testing.T) {
	t.Parallel()
	var failTrack2 sync.Mutex
	shouldFail := true
	p := &recordProcessor{
		dir:    t.TempDir(),
		tracks: []string{"1", "2"},
		outcome: func(s PlannedSlot) error {
			failTrack2.Lock()
			defer failTrack2.Unlock()
			if s.SongID == "2" && shouldFail {
				return errors.New("transient cdn error")
			}
			return nil
		},
	}
	cfg := config.Default()
	cfg.Download.GiveUpAfterRuns = 3
	m, store := newRecordManager(t, p, cfg)
	ctx := context.Background()
	startManager(t, m)

	// Run 1: track 1 completes, track 2 fails (stays failed in backoff) -> must NOT clean.
	first := m.SubmitBatch(ctx, []string{"album|us|100"}, nil).Results[0]
	if first.Job == nil {
		t.Fatalf("submit = %+v, want a run", first)
	}
	if done := waitTerminal(t, m, first.Job.ID); done.Status != domain.JobFailed {
		t.Fatalf("run 1 status = %s, want failed", done.Status)
	}
	if got := p.cleanedRecords(); len(got) != 0 {
		t.Fatalf("cleaned after partial failure = %+v, want none", got)
	}

	// Covers reset while track 2 is still failed in backoff -> must NOT clean.
	covRes, err := m.Reset(ctx, ResetRequest{Kind: domain.ResourceAlbum, ID: "100", What: ResetCovers})
	if err != nil || covRes.Run == nil {
		t.Fatalf("Reset(covers) = %+v, %v", covRes, err)
	}
	if done := waitTerminal(t, m, covRes.Run.ID); done.Status != domain.JobCompleted {
		t.Fatalf("covers run status = %s, want completed", done.Status)
	}
	if got := p.cleanedRecords(); len(got) != 0 {
		t.Fatalf("cleaned after covers run with failed slot in backoff = %+v, want none", got)
	}

	// Run 2: track 2 now succeeds -> zero resumable slots remain -> MUST clean.
	failTrack2.Lock()
	shouldFail = false
	failTrack2.Unlock()
	retry, err := m.DownloadRecord(ctx, RecordDownload{Kind: domain.ResourceAlbum, ID: "100", Now: true})
	if err != nil || retry.Job == nil {
		t.Fatalf("DownloadRecord = %+v, %v", retry, err)
	}
	if done := waitTerminal(t, m, retry.Job.ID); done.Status != domain.JobCompleted {
		t.Fatalf("run 2 status = %s, want completed", done.Status)
	}
	if a, err := store.GetAlbum(ctx, "100"); err != nil || a.State != domain.RecordComplete {
		t.Fatalf("album = %+v (%v), want complete", a, err)
	}
	want := []domain.ResourceRef{{Kind: domain.ResourceAlbum, ID: "100"}}
	if got := p.cleanedRecords(); !slices.Equal(got, want) {
		t.Fatalf("cleaned after completion = %+v, want %+v", got, want)
	}
}

// When a previously failed track is removed/unlisted from the record before
// the retry runs, the retry finishes with zero active resumable slots and
// cleans up the record's resume folder instead of letting the stale file row
// block cleanup.
func TestManagerCleansRecordArtifactsWhenFailedTrackIsUnlisted(t *testing.T) {
	t.Parallel()
	p := &recordProcessor{
		dir:    t.TempDir(),
		tracks: []string{"1", "2"},
		outcome: func(s PlannedSlot) error {
			if s.SongID == "2" {
				return errors.New("transient cdn error")
			}
			return nil
		},
	}
	cfg := config.Default()
	cfg.Download.GiveUpAfterRuns = 3
	m, store := newRecordManager(t, p, cfg)
	ctx := context.Background()
	startManager(t, m)

	first := m.SubmitBatch(ctx, []string{"album|us|200"}, nil).Results[0]
	if first.Job == nil {
		t.Fatalf("submit = %+v, want a run", first)
	}
	if done := waitTerminal(t, m, first.Job.ID); done.Status != domain.JobFailed {
		t.Fatalf("run 1 status = %s, want failed", done.Status)
	}
	if got := p.cleanedRecords(); len(got) != 0 {
		t.Fatalf("cleaned after partial failure = %+v, want none", got)
	}

	// Track 2 is no longer listed on the next catalog read.
	p.tracks = []string{"1"}
	retry, err := m.DownloadRecord(ctx, RecordDownload{Kind: domain.ResourceAlbum, ID: "200", Now: true})
	if err != nil || retry.Job == nil {
		t.Fatalf("DownloadRecord = %+v, %v", retry, err)
	}
	if done := waitTerminal(t, m, retry.Job.ID); done.Status != domain.JobCompleted {
		t.Fatalf("run 2 status = %s, want completed", done.Status)
	}
	if a, err := store.GetAlbum(ctx, "200"); err != nil || a.State != domain.RecordComplete {
		t.Fatalf("album = %+v (%v), want complete", a, err)
	}
	want := []domain.ResourceRef{{Kind: domain.ResourceAlbum, ID: "200"}}
	if got := p.cleanedRecords(); !slices.Equal(got, want) {
		t.Fatalf("cleaned after failed track unlisted = %+v, want %+v", got, want)
	}
}

func TestLyricsResetAndPlanExcludeMusicVideos(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	m, store := newRecordManager(t, keyedProcessor{}, cfg)
	ctx := context.Background()
	now := time.Now().UTC()

	// 1. Mixed album (1 song + 1 embedded music video).
	if _, err := store.AddAlbum(ctx, db.AlbumAdd{ID: "alb-mv", WantedAll: true, Source: domain.SourceManual, Now: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyAlbumRead(ctx, db.AlbumRead{
		Album: domain.Album{ID: "alb-mv", Name: "Mixed Album", ArtistName: "Band", ReleaseTrackCount: 2},
		Tracks: []domain.Track{
			{SongID: "s1", Name: "Song 1", ArtistName: "Band", DiscNumber: 1, TrackNumber: 1, SongNumber: 1},
			{SongID: "mv1", Kind: "music-video", Name: "Video 1", ArtistName: "Band", DiscNumber: 1, TrackNumber: 2, SongNumber: 2},
		},
		Storefront: "jp",
		Now:        now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkFileDone(ctx, domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "alb-mv", SongID: "s1", Slot: domain.SlotMain}, db.FileOutcome{
		Path: filepath.Join(cfg.Download.DownloadsDir, "Band", "Mixed Album", "01 Song 1.m4a"), Codec: "alac", FileSize: 100, Now: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkFileDone(ctx, domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "alb-mv", SongID: "mv1", Slot: domain.SlotMain}, db.FileOutcome{
		Path: filepath.Join(cfg.Download.DownloadsDir, "Band", "Mixed Album", "02 Video 1.m4v"), Codec: "h264", FileSize: 200, Now: now,
	}); err != nil {
		t.Fatal(err)
	}

	// Whole-album lyrics reset plans ONLY the audio song s1, never embedded mv1.
	res, err := m.Reset(ctx, ResetRequest{Kind: domain.ResourceAlbum, ID: "alb-mv", What: ResetLyrics})
	if err != nil || res.Run == nil {
		t.Fatalf("Reset(mixed album, lyrics) = (%+v, %v), want queued run", res, err)
	}
	plan, err := m.PlanRun(ctx, *res.Run)
	if err != nil {
		t.Fatalf("PlanRun(mixed album, lyrics): %v", err)
	}
	if len(plan.Slots) != 1 || plan.Slots[0].SongID != "s1" {
		t.Fatalf("mixed album lyrics plan slots = %+v, want only song s1", plan.Slots)
	}
	// Cancel the queued run so subsequent targeted reset can test the same record.
	if err := m.Cancel(ctx, res.Run.ID); err != nil {
		t.Fatal(err)
	}

	// Targeted lyrics reset naming only the embedded MV queues no run.
	resMVOnly, err := m.Reset(ctx, ResetRequest{Kind: domain.ResourceAlbum, ID: "alb-mv", What: ResetLyrics, SongIDs: []string{"mv1"}})
	if err != nil {
		t.Fatalf("Reset(embedded mv only, lyrics): %v", err)
	}
	if resMVOnly.Run != nil {
		t.Fatalf("Reset(embedded mv only, lyrics) queued %+v, want nil run", resMVOnly.Run)
	}

	// 2. Mixed playlist (1 song + 1 embedded music video).
	if _, err := store.AddPlaylist(ctx, db.PlaylistAdd{ID: "pl.mv", Source: domain.SourceManual, Now: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyPlaylistRead(ctx, db.PlaylistRead{
		Playlist: domain.Playlist{ID: "pl.mv", Name: "Mixed Playlist"},
		Tracks: []domain.PlaylistTrack{
			{SongID: "ps1", Name: "Song 1", ArtistName: "Band", Position: 1},
			{SongID: "pmv1", Kind: "music-video", Name: "Video 1", ArtistName: "Band", Position: 2},
		},
		Storefront: "jp",
		Now:        now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkFileDone(ctx, domain.FileKey{OwnerKind: domain.ResourcePlaylist, OwnerID: "pl.mv", SongID: "ps1", Slot: domain.SlotMain}, db.FileOutcome{
		Path: filepath.Join(cfg.Download.DownloadsDir, "Playlists", "Mixed Playlist", "01 Song 1.m4a"), Codec: "alac", FileSize: 100, Now: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkFileDone(ctx, domain.FileKey{OwnerKind: domain.ResourcePlaylist, OwnerID: "pl.mv", SongID: "pmv1", Slot: domain.SlotMain}, db.FileOutcome{
		Path: filepath.Join(cfg.Download.DownloadsDir, "Playlists", "Mixed Playlist", "02 Video 1.m4v"), Codec: "h264", FileSize: 200, Now: now,
	}); err != nil {
		t.Fatal(err)
	}
	plRes, err := m.Reset(ctx, ResetRequest{Kind: domain.ResourcePlaylist, ID: "pl.mv", What: ResetLyrics})
	if err != nil || plRes.Run == nil {
		t.Fatalf("Reset(mixed playlist, lyrics) = (%+v, %v), want queued run", plRes, err)
	}
	plPlan, err := m.PlanRun(ctx, *plRes.Run)
	if err != nil {
		t.Fatalf("PlanRun(mixed playlist, lyrics): %v", err)
	}
	if len(plPlan.Slots) != 1 || plPlan.Slots[0].SongID != "ps1" {
		t.Fatalf("mixed playlist lyrics plan slots = %+v, want only song ps1", plPlan.Slots)
	}

	// 3. Standalone music video queues no lyrics run.
	if _, err := store.AddMusicVideo(ctx, db.MusicVideoAdd{ID: "mv-standalone", Source: domain.SourceManual, Storefront: "jp", Now: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyMusicVideoRead(ctx, db.MusicVideoRead{
		MusicVideo: domain.MusicVideo{ID: "mv-standalone", Name: "Solo MV", ArtistName: "Band"},
		Storefront: "jp",
		Now:        now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkFileDone(ctx, domain.FileKey{OwnerKind: domain.ResourceMusicVideo, OwnerID: "mv-standalone", SongID: "mv-standalone", Slot: domain.SlotMain}, db.FileOutcome{
		Path: filepath.Join(cfg.Download.DownloadsDir, "music-videos", "Band", "Solo MV.m4v"), Codec: "h264", FileSize: 200, Now: now,
	}); err != nil {
		t.Fatal(err)
	}
	soloRes, err := m.Reset(ctx, ResetRequest{Kind: domain.ResourceMusicVideo, ID: "mv-standalone", What: ResetLyrics})
	if err != nil {
		t.Fatalf("Reset(standalone mv, lyrics): %v", err)
	}
	if soloRes.Run != nil {
		t.Fatalf("Reset(standalone mv, lyrics) queued %+v, want nil run", soloRes.Run)
	}
}

func TestResumeAndRetryJumpToQueueHeadAndPersistAcrossRestart(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "queue-head.db")
	store, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, events.NewHub(), keyedProcessor{}, 1, slog.Default())
	ctx := context.Background()
	now := time.Now().UTC()

	// Seed 4 backlog queued album downloads.
	backlogIDs := make([]string, 0, 4)
	for i := 1; i <= 4; i++ {
		res := m.SubmitBatch(ctx, []string{fmt.Sprintf("album|us|backlog-%d", i)}, nil)
		if res.Accepted != 1 || res.Results[0].Job == nil {
			t.Fatalf("seed backlog-%d: %+v", i, res)
		}
		backlogIDs = append(backlogIDs, res.Results[0].Job.ID)
	}

	// Seed a paused album record (has unfinished work) and a failed album run + failed station run.
	pausedTrue := true
	if _, err := store.AddAlbum(ctx, db.AlbumAdd{ID: "paused-alb", WantedAll: true, Source: domain.SourceManual, Paused: &pausedTrue, Now: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddAlbum(ctx, db.AlbumAdd{ID: "failed-alb", WantedAll: true, Source: domain.SourceManual, Now: now}); err != nil {
		t.Fatal(err)
	}
	failedAlbJob := domain.Job{
		ID: "job-failed-alb", Input: "album|us|failed-alb", Type: "album", Storefront: "us",
		Status: domain.JobFailed, ResourceKind: domain.ResourceAlbum, ResourceID: "failed-alb",
		CreatedAt: now.Add(-time.Minute), UpdatedAt: now,
	}
	if err := store.CreateJob(ctx, failedAlbJob); err != nil {
		t.Fatal(err)
	}
	failedStation := domain.Job{
		ID: "job-failed-st", Input: "station|us|ra.123", Type: "station", Storefront: "us",
		CanonicalKey: "station:us:ra.123", Status: domain.JobFailed,
		CreatedAt: now.Add(-time.Minute), UpdatedAt: now,
	}
	if err := store.CreateJob(ctx, failedStation); err != nil {
		t.Fatal(err)
	}

	// 1. Resume paused album -> jumps ahead of all backlog jobs.
	if err := m.Resume(ctx, domain.ResourceAlbum, "paused-alb"); err != nil {
		t.Fatalf("Resume(paused-alb): %v", err)
	}
	resumedRunID, found, err := store.ActiveRunID(ctx, domain.ResourceAlbum, "paused-alb")
	if err != nil || !found {
		t.Fatalf("resumed ActiveRunID = (%q, %v, %v)", resumedRunID, found, err)
	}
	resumedJob, err := store.GetJob(ctx, resumedRunID)
	if err != nil {
		t.Fatal(err)
	}
	if resumedJob.Priority != domain.PriorityNow {
		t.Fatalf("resumed priority = %d, want PriorityNow (%d)", resumedJob.Priority, domain.PriorityNow)
	}

	// 2. Retry failed album -> jumps ahead of backlog AND ahead of earlier resumed run.
	retryAlb, err := m.RetryRun(ctx, failedAlbJob.ID)
	if err != nil || retryAlb.Job == nil {
		t.Fatalf("RetryRun(failed-alb) = (%+v, %v)", retryAlb, err)
	}
	if retryAlb.Job.Priority != domain.PriorityNow {
		t.Fatalf("retried album priority = %d, want PriorityNow", retryAlb.Job.Priority)
	}

	// 3. Retry failed station (recordless) -> jumps to head too.
	retrySt, err := m.RetryRun(ctx, failedStation.ID)
	if err != nil || retrySt.Job == nil {
		t.Fatalf("RetryRun(failed-station) = (%+v, %v)", retrySt, err)
	}
	if retrySt.Job.Priority != domain.PriorityNow {
		t.Fatalf("retried station priority = %d, want PriorityNow", retrySt.Job.Priority)
	}

	wantOrder := append([]string{retrySt.Job.ID, retryAlb.Job.ID, resumedRunID}, backlogIDs...)
	gotClaim, err := store.QueuedJobIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotClaim, wantOrder) {
		t.Fatalf("claim order before restart = %v, want %v", gotClaim, wantOrder)
	}
	listed, _, err := store.ListJobs(ctx, db.JobListFilter{
		Statuses: []domain.JobStatus{domain.JobQueued}, Sort: db.JobListSortQueueOrder, Order: db.JobListOrderAsc,
	})
	if err != nil {
		t.Fatal(err)
	}
	gotListed := make([]string, len(listed))
	for i, j := range listed {
		gotListed[i] = j.ID
	}
	if !slices.Equal(gotListed, wantOrder) {
		t.Fatalf("queue_order list before restart = %v, want %v", gotListed, wantOrder)
	}

	// 4. Close DB & reopen fresh Manager (simulating daemon restart) -> order persists.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store2, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store2.Close() })
	m2 := NewManager(store2, events.NewHub(), keyedProcessor{}, 1, slog.Default())
	if _, err := m2.RecoverUnfinished(ctx); err != nil {
		t.Fatalf("RecoverUnfinished: %v", err)
	}
	gotAfterRestart, err := store2.QueuedJobIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotAfterRestart, wantOrder) {
		t.Fatalf("claim order after restart = %v, want %v", gotAfterRestart, wantOrder)
	}

	// 5. Concurrent Resume + RetryRun + SubmitBatch under -race must stay consistent.
	var wg sync.WaitGroup
	for i := range 6 {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("conc-%d", idx)
			if idx%2 == 0 {
				p := true
				_, _ = store2.AddAlbum(ctx, db.AlbumAdd{ID: id, WantedAll: true, Source: domain.SourceManual, Paused: &p, Now: now})
				_ = m2.Resume(ctx, domain.ResourceAlbum, id)
			} else {
				_ = m2.SubmitBatch(ctx, []string{"album|us|" + id}, nil)
			}
		}()
	}
	wg.Wait()
	finalOrder, err := store2.QueuedJobIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Every PriorityNow job must precede every PriorityManual backlog job.
	seenManual := false
	for _, id := range finalOrder {
		j, gerr := store2.GetJob(ctx, id)
		if gerr != nil {
			t.Fatal(gerr)
		}
		if j.Priority == domain.PriorityManual {
			seenManual = true
		} else if j.Priority == domain.PriorityNow && seenManual {
			t.Fatalf("PriorityNow job %s appeared behind PriorityManual in %v", id, finalOrder)
		}
	}
}

func TestRecoverUnfinishedClaimAndDisplayOrderAgreement(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "recover-order.db")
	store, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now().UTC()

	// Seed an interrupted running job (PriorityManual, later queue_order) and a
	// resumed queued job (PriorityNow, earlier queue_order), plus a backlog job.
	ordRun := int64(2000)
	ordResumed := int64(500)
	ordBacklog := int64(3000)
	for _, j := range []domain.Job{
		{
			ID: "was-running", Input: "album|us|was-running", Type: "album", Storefront: "us",
			Status: domain.JobRunning, Priority: domain.PriorityManual, QueueOrder: &ordRun,
			CreatedAt: now.Add(-3 * time.Minute), UpdatedAt: now,
		},
		{
			ID: "resumed-head", Input: "album|us|resumed-head", Type: "album", Storefront: "us",
			Status: domain.JobQueued, Priority: domain.PriorityNow, QueueOrder: &ordResumed,
			CreatedAt: now.Add(-2 * time.Minute), UpdatedAt: now,
		},
		{
			ID: "backlog-tail", Input: "album|us|backlog-tail", Type: "album", Storefront: "us",
			Status: domain.JobQueued, Priority: domain.PriorityManual, QueueOrder: &ordBacklog,
			CreatedAt: now.Add(-time.Minute), UpdatedAt: now,
		},
	} {
		if err := store.CreateJob(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store2, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store2.Close() })
	m2 := NewManager(store2, events.NewHub(), keyedProcessor{}, 1, slog.Default())
	recovered, err := m2.RecoverUnfinished(ctx)
	if err != nil {
		t.Fatalf("RecoverUnfinished: %v", err)
	}
	if recovered != 3 {
		t.Fatalf("RecoverUnfinished = %d, want 3", recovered)
	}

	want := []string{"was-running", "resumed-head", "backlog-tail"}
	claim, err := store2.QueuedJobIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	listed, _, err := store2.ListJobs(ctx, db.JobListFilter{
		Statuses: []domain.JobStatus{domain.JobQueued},
		Sort:     db.JobListSortQueueOrder,
		Order:    db.JobListOrderAsc,
	})
	if err != nil {
		t.Fatal(err)
	}
	display := make([]string, len(listed))
	for i, j := range listed {
		display[i] = j.ID
	}
	if !slices.Equal(claim, want) {
		t.Fatalf("claim order after RecoverUnfinished = %v, want %v", claim, want)
	}
	if !slices.Equal(display, want) {
		t.Fatalf("display order after RecoverUnfinished = %v, want %v", display, want)
	}
}

func TestFullCapacityFrontIntentPreservedAcrossResumeRetryAndCancellations(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "full-capacity-front.db")
	store, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, events.NewHub(), keyedProcessor{}, 1, slog.Default())
	ctx := context.Background()
	base := time.Now().UTC().Add(-time.Hour)

	if m.capacity != queueCapacity || queueCapacity != 256 {
		t.Fatalf("default capacity = %d (const %d), want 256", m.capacity, queueCapacity)
	}

	// Fill queue to exact default capacity (256 queued backlog jobs).
	backlogIDs := make([]string, 0, queueCapacity)
	for i := range queueCapacity {
		res := m.SubmitBatch(ctx, []string{fmt.Sprintf("album|us|backlog-%03d", i)}, nil)
		if res.Accepted != 1 || res.Results[0].Job == nil {
			t.Fatalf("seed backlog-%03d: %+v", i, res)
		}
		backlogIDs = append(backlogIDs, res.Results[0].Job.ID)
	}
	if got := m.QueueStats().QueueDepth; got != queueCapacity {
		t.Fatalf("initial QueueDepth = %d, want %d", got, queueCapacity)
	}

	// Seed older eligible overflow albums (earlier added_at than our targets) so
	// ListEligibleRecords would pick them first if front intent were lost.
	for i := range 3 {
		if _, err := store.AddAlbum(ctx, db.AlbumAdd{
			ID: fmt.Sprintf("overflow-old-%d", i), WantedAll: true,
			Source: domain.SourceManual, Priority: domain.PriorityManual,
			Now: base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Seed a paused album and a failed album (with newer added_at than overflow-old-*).
	pausedTrue := true
	if _, err := store.AddAlbum(ctx, db.AlbumAdd{
		ID: "paused-at-256", WantedAll: true, Source: domain.SourceManual,
		Priority: domain.PriorityManual, Paused: &pausedTrue, Now: base.Add(10 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddAlbum(ctx, db.AlbumAdd{
		ID: "failed-at-256", WantedAll: true, Source: domain.SourceManual,
		Priority: domain.PriorityManual, Now: base.Add(11 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	failedJob := domain.Job{
		ID: "job-failed-at-256", Input: "album|us|failed-at-256", Type: "album", Storefront: "us",
		Status: domain.JobFailed, ResourceKind: domain.ResourceAlbum, ResourceID: "failed-at-256",
		CreatedAt: base.Add(11 * time.Minute), UpdatedAt: base.Add(11 * time.Minute),
	}
	if err := store.CreateJob(ctx, failedJob); err != nil {
		t.Fatal(err)
	}

	// 1. Resume paused album while queue is at 256/256 -> capacity must NOT be relaxed.
	if err := m.Resume(ctx, domain.ResourceAlbum, "paused-at-256"); err != nil {
		t.Fatalf("Resume at 256 capacity: %v", err)
	}
	if got := m.QueueStats().QueueDepth; got != queueCapacity {
		t.Fatalf("QueueDepth after Resume at full = %d, want %d (must not relax capacity)", got, queueCapacity)
	}
	if _, found, err := store.ActiveRunID(ctx, domain.ResourceAlbum, "paused-at-256"); err != nil || found {
		t.Fatalf("paused-at-256 unexpectedly got active run before slot freed: found=%v err=%v", found, err)
	}

	// Release 1 slot -> picker must admit paused-at-256 at 1/256 with PriorityNow (not 256/256, not overflow-old-0).
	if err := m.Cancel(ctx, backlogIDs[len(backlogIDs)-1]); err != nil {
		t.Fatalf("Cancel backlog tail: %v", err)
	}
	backlogIDs = backlogIDs[:len(backlogIDs)-1]
	m.pickOnce(ctx)

	resumedID, found, err := store.ActiveRunID(ctx, domain.ResourceAlbum, "paused-at-256")
	if err != nil || !found {
		t.Fatalf("paused-at-256 not picked after freeing 1 slot: found=%v err=%v", found, err)
	}
	resumedJob, err := store.GetJob(ctx, resumedID)
	if err != nil {
		t.Fatal(err)
	}
	if resumedJob.Priority != domain.PriorityNow {
		t.Fatalf("picked resumed job priority = %d, want PriorityNow (%d)", resumedJob.Priority, domain.PriorityNow)
	}
	if got := m.QueueStats().QueueDepth; got != queueCapacity {
		t.Fatalf("QueueDepth after picker refill = %d, want %d", got, queueCapacity)
	}
	claim, err := store.QueuedJobIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(claim) != queueCapacity || claim[0] != resumedID {
		t.Fatalf("claim[0] = %q (len=%d), want %q at 1/256", claim[0], len(claim), resumedID)
	}
	listed, _, err := store.ListJobs(ctx, db.JobListFilter{
		Statuses: []domain.JobStatus{domain.JobQueued}, Sort: db.JobListSortQueueOrder, Order: db.JobListOrderAsc, Limit: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) == 0 || listed[0].ID != resumedID {
		t.Fatalf("display[0] = %+v, want %q at 1/256", listed, resumedID)
	}

	// 2. Retry failed album while queue is at 256/256 -> release 1 slot -> lands at 1/256 ahead of earlier resumed job.
	retryRes, err := m.RetryRun(ctx, failedJob.ID)
	if err != nil || retryRes.Job != nil {
		t.Fatalf("RetryRun at full = (%+v, %v), want deferred nil job", retryRes, err)
	}
	if err := m.Cancel(ctx, backlogIDs[len(backlogIDs)-1]); err != nil {
		t.Fatal(err)
	}
	backlogIDs = backlogIDs[:len(backlogIDs)-1]
	m.pickOnce(ctx)

	retriedID, found, err := store.ActiveRunID(ctx, domain.ResourceAlbum, "failed-at-256")
	if err != nil || !found {
		t.Fatalf("failed-at-256 not picked after freeing 1 slot: found=%v err=%v", found, err)
	}
	retriedJob, err := store.GetJob(ctx, retriedID)
	if err != nil {
		t.Fatal(err)
	}
	if retriedJob.Priority != domain.PriorityNow || retriedJob.Trigger != domain.TriggerReset {
		t.Fatalf("retried job = priority:%d trigger:%s, want PriorityNow + reset", retriedJob.Priority, retriedJob.Trigger)
	}
	claim, err = store.QueuedJobIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(claim) != queueCapacity || claim[0] != retriedID || claim[1] != resumedID {
		t.Fatalf("claim[:2] = %v (len=%d), want [%s %s]", claim[:2], len(claim), retriedID, resumedID)
	}

	// 3. Multiple deferred front intents (A then B) -> LIFO head order ([B, A, ...]) across 1-by-1 slot release.
	for _, id := range []string{"lifo-a", "lifo-b"} {
		if _, err := store.AddAlbum(ctx, db.AlbumAdd{
			ID: id, WantedAll: true, Source: domain.SourceManual, Paused: &pausedTrue, Now: base.Add(12 * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Resume(ctx, domain.ResourceAlbum, "lifo-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DownloadRecord(ctx, RecordDownload{Kind: domain.ResourceAlbum, ID: "lifo-b", Now: true}); err != nil {
		t.Fatal(err)
	}
	// Release 1st slot -> lifo-b (most recent) lands at 1/256.
	if err := m.Cancel(ctx, backlogIDs[len(backlogIDs)-1]); err != nil {
		t.Fatal(err)
	}
	backlogIDs = backlogIDs[:len(backlogIDs)-1]
	m.pickOnce(ctx)
	lifoBID, found, err := store.ActiveRunID(ctx, domain.ResourceAlbum, "lifo-b")
	if err != nil || !found {
		t.Fatalf("lifo-b not picked first: found=%v err=%v", found, err)
	}
	if _, foundA, _ := store.ActiveRunID(ctx, domain.ResourceAlbum, "lifo-a"); foundA {
		t.Fatalf("lifo-a should still wait while queue is back at 256")
	}
	// Release 2nd slot -> lifo-a lands at 2/256 right behind lifo-b and ahead of retried/resumed/backlog.
	if err := m.Cancel(ctx, backlogIDs[len(backlogIDs)-1]); err != nil {
		t.Fatal(err)
	}
	backlogIDs = backlogIDs[:len(backlogIDs)-1]
	m.pickOnce(ctx)
	lifoAID, found, err := store.ActiveRunID(ctx, domain.ResourceAlbum, "lifo-a")
	if err != nil || !found {
		t.Fatalf("lifo-a not picked on second slot: found=%v err=%v", found, err)
	}
	claim, err = store.QueuedJobIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantHead := []string{lifoBID, lifoAID, retriedID, resumedID}
	if !slices.Equal(claim[:4], wantHead) {
		t.Fatalf("LIFO claim[:4] = %v, want %v", claim[:4], wantHead)
	}

	// 4. Cancellation handling: Pause and Delete (including subsequent normal re-add) clear front intent.
	for _, id := range []string{"cancel-pause", "cancel-pause-readd", "cancel-del", "cancel-del-readd"} {
		if _, err := store.AddAlbum(ctx, db.AlbumAdd{
			ID: id, WantedAll: true, Source: domain.SourceManual, Paused: &pausedTrue, Now: base.Add(15 * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
		if err := m.Resume(ctx, domain.ResourceAlbum, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Pause(ctx, domain.ResourceAlbum, "cancel-pause"); err != nil {
		t.Fatal(err)
	}
	if err := m.Pause(ctx, domain.ResourceAlbum, "cancel-pause-readd"); err != nil {
		t.Fatal(err)
	}
	_ = m.SubmitBatch(ctx, []string{"album|us|cancel-pause-readd"}, nil)
	if err := m.DeleteRecord(ctx, domain.ResourceAlbum, "cancel-del"); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteRecord(ctx, domain.ResourceAlbum, "cancel-del-readd"); err != nil {
		t.Fatal(err)
	}
	_ = m.SubmitBatch(ctx, []string{"album|us|cancel-del-readd"}, nil)

	// Release 1 slot -> none of the 4 cancelled records may jump to front; normal overflow-old-0 takes the tail slot.
	if err := m.Cancel(ctx, backlogIDs[len(backlogIDs)-1]); err != nil {
		t.Fatal(err)
	}
	m.pickOnce(ctx)
	for _, id := range []string{"cancel-pause", "cancel-pause-readd", "cancel-del", "cancel-del-readd"} {
		if _, found, _ := store.ActiveRunID(ctx, domain.ResourceAlbum, id); found {
			t.Fatalf("cancelled record %q unexpectedly admitted ahead of normal overflow", id)
		}
	}
	ov0ID, found, err := store.ActiveRunID(ctx, domain.ResourceAlbum, "overflow-old-0")
	if err != nil || !found {
		t.Fatalf("normal overflow-old-0 not picked after front intents cancelled: found=%v err=%v", found, err)
	}
	ov0Job, err := store.GetJob(ctx, ov0ID)
	if err != nil {
		t.Fatal(err)
	}
	if ov0Job.Priority != domain.PriorityManual {
		t.Fatalf("normal overflow-old-0 priority = %d, want PriorityManual", ov0Job.Priority)
	}
	claim, err = store.QueuedJobIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if claim[len(claim)-1] != ov0ID || !slices.Equal(claim[:4], wantHead) {
		t.Fatalf("normal overflow disturbed order: head=%v tail=%s (want tail=%s)", claim[:4], claim[len(claim)-1], ov0ID)
	}

	// 5. Restart recovery preserves admitted PriorityNow head order and backlog order.
	wantAll := append([]string(nil), claim...)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store2, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store2.Close() })
	m2 := NewManager(store2, events.NewHub(), keyedProcessor{}, 1, slog.Default())
	if recovered, err := m2.RecoverUnfinished(ctx); err != nil || recovered != queueCapacity {
		t.Fatalf("RecoverUnfinished = (%d, %v), want (%d, nil)", recovered, err, queueCapacity)
	}
	gotAfterRestart, err := store2.QueuedJobIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotAfterRestart, wantAll) {
		t.Fatalf("claim order after restart differed: head=%v wantHead=%v", gotAfterRestart[:4], wantAll[:4])
	}
}

func TestFullCapacityDirectSingleTargetLandsFirstAndReResumeAfterPauseWorks(t *testing.T) {
	t.Parallel()
	store := dbtest.Open(t)
	m := NewManager(store, events.NewHub(), keyedProcessor{}, 1, slog.Default())
	ctx := context.Background()
	now := time.Now().UTC()

	// Fill to default 256 capacity with no competing overflow records.
	backlog := make([]string, 0, queueCapacity)
	for i := range queueCapacity {
		res := m.SubmitBatch(ctx, []string{fmt.Sprintf("album|us|b-%03d", i)}, nil)
		if res.Accepted != 1 || res.Results[0].Job == nil {
			t.Fatalf("seed b-%03d: %+v", i, res)
		}
		backlog = append(backlog, res.Results[0].Job.ID)
	}
	pausedTrue := true
	if _, err := store.AddAlbum(ctx, db.AlbumAdd{
		ID: "solo-paused", WantedAll: true, Source: domain.SourceManual, Paused: &pausedTrue, Now: now,
	}); err != nil {
		t.Fatal(err)
	}
	// Resume -> Pause -> Resume while still full must keep the refreshed front intent.
	if err := m.Resume(ctx, domain.ResourceAlbum, "solo-paused"); err != nil {
		t.Fatal(err)
	}
	if err := m.Pause(ctx, domain.ResourceAlbum, "solo-paused"); err != nil {
		t.Fatal(err)
	}
	if err := m.Resume(ctx, domain.ResourceAlbum, "solo-paused"); err != nil {
		t.Fatal(err)
	}
	// Release 1 slot -> picker must place solo-paused at 1/256 (not 256/256).
	if err := m.Cancel(ctx, backlog[len(backlog)-1]); err != nil {
		t.Fatal(err)
	}
	m.pickOnce(ctx)

	runID, found, err := store.ActiveRunID(ctx, domain.ResourceAlbum, "solo-paused")
	if err != nil || !found {
		t.Fatalf("solo-paused not picked: found=%v err=%v", found, err)
	}
	claim, err := store.QueuedJobIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(claim) != queueCapacity || claim[0] != runID {
		t.Fatalf("solo-paused placed at %d/%d (claim[0]=%q), want 1/256 (%q)", slices.Index(claim, runID)+1, len(claim), claim[0], runID)
	}
	job, err := store.GetJob(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Priority != domain.PriorityNow {
		t.Fatalf("solo-paused priority = %d, want PriorityNow", job.Priority)
	}
}
