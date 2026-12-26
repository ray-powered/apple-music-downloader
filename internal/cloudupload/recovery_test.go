package cloudupload_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"amdl/internal/applemusic"
	"amdl/internal/cloudupload"
	"amdl/internal/db"
	"amdl/internal/db/dbtest"
	"amdl/internal/domain"
	"amdl/internal/usertoken"

	"github.com/SyngUp/amcore-hiro-go/cloudlibrary"
	"github.com/SyngUp/amcore-hiro-go/mp4"
)

func testCloudService(t *testing.T, cl *fakeCloudClient, cat cloudupload.CatalogClient) *cloudupload.Service {
	t.Helper()
	svc := cloudupload.New(cloudupload.Deps{
		Store:        dbtest.Open(t),
		Accounts:     &fakeAccounts{accounts: []domain.Account{{ID: "B", Enabled: true, Region: "us", State: domain.AccountActive}, {ID: "A", Enabled: true, Region: "jp", State: domain.AccountActive}}},
		Tokens:       &fakeTokens{tokens: map[string]usertoken.Token{"B": {Account: "B", Value: "native", Source: usertoken.SourceWrapper}}},
		CloudClients: &fakeCloudProvider{clients: map[string]*fakeCloudClient{"B": cl}}, Catalog: cat,
	})
	t.Cleanup(func() {
		if err := svc.Close(); err != nil {
			t.Error(err)
		}
	})
	return svc
}

func TestPartialUploadOnlyRetriesConfirmation(t *testing.T) {
	t.Parallel()
	cl := newFakeCloudClient()
	cl.uploadErrFn = func(cloudlibrary.UploadRequest) error {
		return &cloudlibrary.PartialUploadError{CloudID: 42, AudioUploaded: true, Err: context.DeadlineExceeded}
	}
	svc := testCloudService(t, cl, nil)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "partial.flac")
	if err := os.WriteFile(path, makeMinimalFLAC(t, "track", "artist", "album", nil), 0600); err != nil {
		t.Fatal(err)
	}
	j, err := svc.StartUpload(ctx, cloudupload.UploadRequest{AccountID: "B", Paths: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.DeleteJob(ctx, j.ID); !errors.Is(err, cloudupload.ErrJobActive) {
		t.Fatal(err)
	}
	svc.Start(ctx)
	for range 2 {
		failed := waitJobTerminal(t, svc, j.ID)
		if failed.FailedItems != 1 || failed.Items[0].CloudID != 42 || failed.Items[0].Status != cloudupload.ItemUploadedUnconfirmed {
			t.Fatalf("%+v", failed)
		}
		if _, err = svc.RetryJob(ctx, j.ID); err != nil {
			t.Fatal(err)
		}
	}
	_ = waitJobTerminal(t, svc, j.ID)
	cl.mu.Lock()
	cl.tracks[42] = cloudlibrary.TrackItem{CloudID: 42, UniversalID: "i.42"}
	cl.mu.Unlock()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.RetryJob(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	done := waitJobTerminal(t, svc, j.ID)
	if done.UploadedItems != 1 || done.FailedItems != 0 || done.Items[0].UniversalID != "i.42" || len(cl.uploads) != 1 {
		t.Fatalf("%+v uploads=%d", done, len(cl.uploads))
	}
	if err := svc.DeleteJob(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetJob(ctx, j.ID); !errors.Is(err, cloudupload.ErrJobNotFound) {
		t.Fatal(err)
	}
}

func TestSameRegionUploadRetryKeepsAccountReceiptsSeparate(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := dbtest.Open(t)
	if _, err := store.SyncAccounts(ctx, db.AccountDiscovery{
		Seen:     []db.SeenAccount{{ID: "B", Region: "us"}, {ID: "A", Region: "us"}},
		Adopt:    "B",
		Complete: true,
	}); err != nil {
		t.Fatal(err)
	}
	audio := makeMinimalFLAC(t, "Shared file", "Artist", "Album", nil)
	path := filepath.Join(t.TempDir(), "shared.flac")
	if err := os.WriteFile(path, audio, 0o600); err != nil {
		t.Fatal(err)
	}
	a, b := newFakeCloudClient(), newFakeCloudClient()
	provider := &fakeCloudProvider{clients: map[string]*fakeCloudClient{"A": a, "B": b}}
	deps := cloudupload.Deps{Store: store, Accounts: storeAccounts{store}, CloudClients: provider}
	svc := cloudupload.New(deps)
	t.Cleanup(func() {
		if err := svc.Close(); err != nil {
			t.Error(err)
		}
	})
	svc.Start(ctx)
	upload := func(account string) cloudupload.JobDetail {
		t.Helper()
		j, err := svc.StartUpload(ctx, cloudupload.UploadRequest{AccountID: account, Paths: []string{path}})
		if err != nil {
			t.Fatal(err)
		}
		return waitJobTerminal(t, svc, j.ID)
	}
	checkReceipt := func(j cloudupload.JobDetail, account string, track cloudlibrary.TrackItem, outcome cloudupload.ItemOutcome) {
		t.Helper()
		if j.AccountID != account || j.Status != cloudupload.JobCompleted || len(j.Items) != 1 ||
			j.Items[0].Status != cloudupload.ItemCompleted || j.Items[0].Outcome != outcome ||
			j.Items[0].CloudID != track.CloudID || j.Items[0].UniversalID != track.UniversalID {
			t.Fatalf("want %s for %s (%d, %s), got %+v", outcome, account, track.CloudID, track.UniversalID, j)
		}
	}

	// A is explicitly selected despite B being the default. Only A can see
	// the track when B loses the response for the very same numeric ID.
	first := upload("A")
	tracks, _, err := a.ListTracks(ctx)
	if err != nil || len(tracks) != 1 {
		t.Fatalf("A's library after upload: %+v, %v (job %+v)", tracks, err, first)
	}
	trackA := tracks[0]
	checkReceipt(first, "A", trackA, cloudupload.OutcomeUploaded)
	trackB := cloudlibrary.TrackItem{CloudID: trackA.CloudID, UniversalID: "i.B"}
	b.uploadErrFn = func(cloudlibrary.UploadRequest) error {
		return &cloudlibrary.PartialUploadError{CloudID: trackB.CloudID, AudioUploaded: true, Err: context.DeadlineExceeded}
	}
	checkPending := func(j cloudupload.JobDetail) {
		t.Helper()
		if j.AccountID != "B" || j.Status != cloudupload.JobFailed || j.FailedItems != 1 || len(j.Items) != 1 ||
			j.Items[0].Status != cloudupload.ItemUploadedUnconfirmed || j.Items[0].CloudID != trackB.CloudID ||
			j.Items[0].UniversalID != "" || j.Items[0].UploadedBytes != len(audio) {
			t.Fatalf("want B awaiting confirmation of %d, got %+v", trackB.CloudID, j)
		}
	}
	pending := upload("B")
	checkPending(pending)
	if err := svc.Close(); err != nil {
		t.Fatal(err)
	}
	if a, err := store.UpdateAccount(ctx, "A", db.AccountPatch{Position: new(0)}); err != nil || a.Position != 0 {
		t.Fatalf("switch default to A: %+v, %v", a, err)
	}
	svc = cloudupload.New(deps)
	svc.Start(ctx)
	retry := func() cloudupload.JobDetail {
		t.Helper()
		if _, err := svc.RetryJob(ctx, pending.ID); err != nil {
			t.Fatal(err)
		}
		return waitJobTerminal(t, svc, pending.ID)
	}
	checkPending(retry())

	digest := fmt.Sprintf("%x", sha256.Sum256(audio))
	checkDuplicates := func(account string, wantIDs ...string) {
		t.Helper()
		got, err := svc.CheckUpload(ctx, cloudupload.UploadCheckRequest{AccountID: account, FileSHA256: []string{digest}})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, dup := range got.Duplicates {
			ids = append(ids, dup.UniversalID)
		}
		if got.AccountID != account || !slices.Equal(ids, wantIDs) {
			t.Fatalf("CheckUpload(%s) = %+v, want universal IDs %v", account, got, wantIDs)
		}
	}
	checkDuplicates("A", trackA.UniversalID)
	checkDuplicates("B")

	b.mu.Lock()
	b.rev++
	b.tracks[trackB.CloudID] = trackB
	b.mu.Unlock()
	checkReceipt(retry(), "B", trackB, cloudupload.OutcomeUploaded)
	history, err := svc.ListJobs(ctx, cloudupload.JobListFilter{AccountID: "B"})
	if err != nil || history.Total != 1 || len(history.Jobs) != 1 || history.Jobs[0].ID != pending.ID ||
		history.Jobs[0].UploadedItems != 1 || history.Jobs[0].FailedItems != 0 {
		t.Fatalf("B's history after confirmation: %+v, %v", history, err)
	}
	checkDuplicates("A", trackA.UniversalID)
	checkDuplicates("B", trackB.UniversalID)
	checkReceipt(upload("A"), "A", trackA, cloudupload.OutcomeReusedExisting)
	checkReceipt(upload("B"), "B", trackB, cloudupload.OutcomeReusedExisting)

	// Pruning B's receipt must not invalidate A's identical file and CloudID.
	if _, err := svc.DeleteTracks(ctx, cloudupload.DeleteTracksRequest{
		AccountID: "B", CloudIDs: []uint32{trackB.CloudID}, Mode: "everywhere",
	}); err != nil {
		t.Fatal(err)
	}
	checkDuplicates("B")
	checkReceipt(upload("A"), "A", trackA, cloudupload.OutcomeReusedExisting)
	if len(a.uploads) != 1 || len(b.uploads) != 1 {
		t.Fatalf("audio uploads A=%d B=%d, want one per account", len(a.uploads), len(b.uploads))
	}
	provider.mu.Lock()
	defer provider.mu.Unlock()
	idsA := slices.Compact(slices.Clone(provider.seenPersistentLibID["A"]))
	idsB := slices.Compact(slices.Clone(provider.seenPersistentLibID["B"]))
	if len(idsA) != 1 || len(idsB) != 1 || idsA[0] == "" || idsB[0] == "" || idsA[0] == idsB[0] {
		t.Fatalf("want stable, distinct library IDs across restart, got A=%v B=%v", idsA, idsB)
	}
}

type lostResponseCatalog struct{ *fakeCatalog }

func (c lostResponseCatalog) AddPlaylistTracks(ctx context.Context, token, id string, tracks []string) error {
	if err := c.fakeCatalog.AddPlaylistTracks(ctx, token, id, tracks); err != nil {
		return err
	}
	return context.DeadlineExceeded
}

func TestRetryPlaylistAfterLostResponse(t *testing.T) {
	t.Parallel()
	song := applemusic.Song{ID: "123", Name: "Track", DurationInMillis: 1000, EnhancedHLS: "hls"}
	cat := lostResponseCatalog{&fakeCatalog{songs: map[string]applemusic.Song{"us:123": song, "jp:123": song}}}
	svc := testCloudService(t, newFakeCloudClient(), cat)
	ctx := t.Context()
	svc.Start(ctx)
	j, err := svc.StartTransfer(ctx, cloudupload.TransferRequest{AccountID: "B", URL: "https://music.apple.com/jp/song/track/123", CreatePlaylistName: "mirror"})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitJobTerminal(t, svc, j.ID)
	if failed.Status != cloudupload.JobFailed || failed.ResolvedPlaylistID == "" {
		t.Fatalf("%+v", failed)
	}
	if _, err = svc.RetryJob(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	done := waitJobTerminal(t, svc, j.ID)
	if done.Status != cloudupload.JobCompleted || !done.Items[0].PlaylistAppended || len(cat.createdPlaylists) != 1 || len(cat.playlistTracks[failed.ResolvedPlaylistID]) != 1 || len(cat.addedToLibrary) != 1 {
		t.Fatalf("%+v", done)
	}
}

type blockingCloud struct {
	*fakeCloudClient
	started chan struct{}
}

func (c *blockingCloud) CloudLibrary(string, string) (cloudupload.CloudClient, error) { return c, nil }

func (c *blockingCloud) Upload(ctx context.Context, req cloudlibrary.UploadRequest) (*cloudlibrary.UploadResult, error) {
	close(c.started)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestCloudQueueCancelRunningAndQueued(t *testing.T) {
	t.Parallel()
	cl := &blockingCloud{newFakeCloudClient(), make(chan struct{})}
	svc := cloudupload.New(cloudupload.Deps{Store: dbtest.Open(t), Accounts: &fakeAccounts{accounts: []domain.Account{{ID: "B", Enabled: true, State: domain.AccountActive, Region: "us"}}}, CloudClients: cl})
	defer svc.Close()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "waiting.flac")
	if err := os.WriteFile(path, makeMinimalFLAC(t, "track", "artist", "album", nil), 0600); err != nil {
		t.Fatal(err)
	}
	req := cloudupload.UploadRequest{AccountID: "B", Paths: []string{path}}
	first, err := svc.StartUpload(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.StartUpload(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	svc.Start(ctx)
	select {
	case <-cl.started:
	case <-time.After(5 * time.Second):
		t.Fatal("no upload started")
	}
	queued, err := svc.CancelJob(ctx, second.ID)
	if err != nil || queued.Status != cloudupload.JobCancelled {
		t.Fatalf("%+v %v", queued, err)
	}
	running, err := svc.CancelJob(ctx, first.ID)
	if err != nil || running.Status != cloudupload.JobCancelled || running.Items[0].Status != cloudupload.ItemCancelled {
		t.Fatalf("running job: %+v, %v", running, err)
	}
}

func TestPreviewMissingSourceAndAmbiguousTarget(t *testing.T) {
	t.Parallel()
	src := applemusic.Song{ID: "123", Name: "Track", DurationInMillis: 1000, ISRC: "JPXXX2500001", EnhancedHLS: "url"}
	one, two := src, src
	one.ID, two.ID = "456", "789"
	cat := &fakeCatalog{songs: map[string]applemusic.Song{"jp:123": src}, isrcSongs: map[string][]applemusic.Song{"us:" + src.ISRC: {one, two}}}
	svc := cloudupload.New(cloudupload.Deps{Store: dbtest.Open(t), Accounts: &fakeAccounts{accounts: []domain.Account{{ID: "B", Enabled: true, State: domain.AccountActive, Region: "us"}}}, Catalog: cat})
	req := cloudupload.TransferRequest{AccountID: "B", URL: "https://music.apple.com/jp/song/x/123", Quality: cloudupload.QualityLosslessALAC}
	p, err := svc.PreviewTransfer(t.Context(), req)
	if err != nil || len(p.Warnings) < 2 || p.Summary.Upload != 1 || p.Items[0].Reason != "target_catalog_ambiguous" {
		t.Fatalf("%+v, %v", p, err)
	}
	if _, err := svc.StartTransfer(t.Context(), req); !errors.Is(err, cloudupload.ErrNoSourceAccount) {
		t.Fatal(err)
	}
}

func TestUploadRejectsUnsupportedMP4Codec(t *testing.T) {
	t.Parallel()
	svc := testCloudService(t, newFakeCloudClient(), nil)
	path := filepath.Join(t.TempDir(), "unsupported.m4a")
	if err := os.WriteFile(path, makeTaggedM4A(t, "ec-3", []byte("audio"), mp4.TrackTags{Title: "Track"}), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := svc.StartUpload(t.Context(), cloudupload.UploadRequest{AccountID: "B", Paths: []string{path}})
	if !errors.Is(err, cloudupload.ErrUnsupportedFormat) {
		t.Fatal(err)
	}
}

func TestInterruptedCloudJobRequiresExplicitRetry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := dbtest.Open(t)
	deps := cloudupload.Deps{
		Store:        store,
		Accounts:     &fakeAccounts{accounts: []domain.Account{{ID: "B", Enabled: true, Region: "us", State: domain.AccountActive}}},
		CloudClients: &fakeCloudProvider{clients: map[string]*fakeCloudClient{"B": newFakeCloudClient()}},
	}
	path := filepath.Join(t.TempDir(), "pending.flac")
	if err := os.WriteFile(path, makeMinimalFLAC(t, "track", "artist", "album", nil), 0600); err != nil {
		t.Fatal(err)
	}
	j, err := cloudupload.New(deps).StartUpload(ctx, cloudupload.UploadRequest{AccountID: "B", Paths: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	j.Status = cloudupload.JobRunning
	if err = store.SetCloudJob(ctx, j.JobSummary); err != nil {
		t.Fatal(err)
	}
	svc := cloudupload.New(deps)
	svc.Start(ctx)
	defer svc.Close()
	recovered, err := svc.GetJob(ctx, j.ID)
	if err != nil || recovered.Status != cloudupload.JobFailed || recovered.FailedItems != 1 || recovered.FinishedAt == nil {
		t.Fatalf("recovered %+v, %v", recovered, err)
	}
	if _, err = svc.RetryJob(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	done := waitJobTerminal(t, svc, j.ID)
	if done.Status != cloudupload.JobCompleted || done.UploadedItems != 1 || done.FailedItems != 0 {
		t.Fatalf("retried %+v", done)
	}
}

func TestCloudRetryCleansUpOrphanBeforeReupload(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cl := newFakeCloudClient()
	cl.uploadErrFn = func(cloudlibrary.UploadRequest) error {
		if len(cl.uploads) == 1 {
			return &cloudlibrary.PartialUploadError{CloudID: 71, Err: context.DeadlineExceeded, CleanupErr: context.DeadlineExceeded}
		}
		if len(cl.deletes) != 1 || len(cl.deletes[0]) != 1 || cl.deletes[0][0] != 71 {
			return errors.New("attempted upload before cleanup")
		}
		return nil
	}
	svc := testCloudService(t, cl, nil)
	svc.Start(ctx)
	path := filepath.Join(t.TempDir(), "cleanup.flac")
	if err := os.WriteFile(path, makeMinimalFLAC(t, "track", "artist", "album", nil), 0600); err != nil {
		t.Fatal(err)
	}
	j, err := svc.StartUpload(ctx, cloudupload.UploadRequest{AccountID: "B", Paths: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitJobTerminal(t, svc, j.ID)
	if failed.FailedItems != 1 || failed.Items[0].CloudID != 71 || failed.Items[0].Status != cloudupload.ItemCleanupFailed {
		t.Fatalf("failure %+v", failed)
	}
	if _, err = svc.RetryJob(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	done := waitJobTerminal(t, svc, j.ID)
	if done.Status != cloudupload.JobCompleted || done.UploadedItems != 1 || done.Items[0].CloudID == 71 {
		t.Fatalf("retried %+v", done)
	}
}
