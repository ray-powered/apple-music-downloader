package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"amdl/internal/client"
	"amdl/internal/config"
	"amdl/internal/db"
	"amdl/internal/domain"
)

func TestResetHonorsExplicitReplacementScope(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/library/albums/album/reset"
	for _, tc := range []struct {
		name, route, body string
		status            int
		code              ErrorCode
	}{
		{"wrong song", path, `{"what":"audio","replace_slots":["101:main"]}`, http.StatusConflict, CodeOverwriteChanged},
		{"wrong slot", path, `{"what":"audio","replace_slots":["102:aac"]}`, http.StatusConflict, CodeOverwriteChanged},
		{"null", path, `{"what":"audio","replace_slots":null}`, http.StatusBadRequest, CodeInvalidRequest},
		{"not an array", path, `{"what":"audio","replace_slots":"102:main"}`, http.StatusBadRequest, CodeInvalidRequest},
		{"non-string slot", path, `{"what":"audio","replace_slots":[123]}`, http.StatusBadRequest, CodeInvalidRequest},
		{"bulk null", "/api/v1/library/reset", `{"what":"audio","replace_slots":null,"filter":{"source":"manual"}}`, http.StatusBadRequest, CodeInvalidRequest},
		{"client empty selection", "", "", http.StatusConflict, CodeOverwriteChanged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, now := t.Context(), time.Now().UTC()
			s := newServer(t, Deps{})
			h := s.Routes()
			key := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "album", SongID: "102", Slot: domain.SlotMain}
			if _, err := s.store.AddAlbum(ctx, db.AlbumAdd{ID: key.OwnerID, SongIDs: []string{"101", "102"}, Source: domain.SourceManual, Now: now}); err != nil {
				t.Fatal(err)
			}
			if err := s.store.MarkFileDone(ctx, key, db.FileOutcome{Path: "102.m4a", Codec: "alac", Now: now}); err != nil {
				t.Fatal(err)
			}
			files := func() []domain.File {
				t.Helper()
				rows, err := s.store.ListFiles(ctx, key.OwnerKind, key.OwnerID)
				if err != nil {
					t.Fatal(err)
				}
				return rows
			}
			before := files()
			if len(before) != 2 || before[0].AudioState != domain.AudioPending || before[1].FileKey != key || before[1].AudioState != domain.AudioDone {
				t.Fatalf("expected only 102:main to hold a completed file, got %+v", before)
			}
			if tc.route != "" {
				rec := requestJSON(t, h, http.MethodPost, tc.route, tc.body)
				assertErrorCode(t, rec, tc.status, tc.code)
				if tc.code == CodeInvalidRequest && !strings.Contains(rec.Body.String(), "replace_slots") {
					t.Errorf("error does not identify the invalid field: %s", rec.Body.String())
				}
			} else {
				c, err := client.New(newHTTPServer(t, h).URL)
				if err != nil {
					t.Fatal(err)
				}
				// A supplied, zero-value slice is an empty selection. Only
				// omitting the pointer opts into legacy replacement.
				var selected []string
				_, err = c.ResetRecord(ctx, key.OwnerKind, key.OwnerID, client.RecordReset{What: "audio", ReplaceSlots: &selected})
				var apiErr *client.APIError
				if !errors.As(err, &apiErr) || apiErr.Status != tc.status || apiErr.Code != string(tc.code) {
					t.Fatalf("reset with no replacements authorized: got %v, want %d %s", err, tc.status, tc.code)
				}
			}
			if after := files(); !reflect.DeepEqual(before, after) {
				t.Errorf("rejected reset changed file slots: before %+v, after %+v", before, after)
			}
			if _, total, err := s.store.ListJobs(ctx, db.JobListFilter{}); err != nil || total != 0 {
				t.Fatalf("jobs after rejected reset = %d (%v), want none", total, err)
			}
		})
	}
}

// TestResetReplaceSlotsAndImplicitConflictContract verifies the HTTP/OpenAPI
// contract and client.RecordFiles round-trip for post-v2.8.0 reset guards:
//  1. Implicit codec conflict returns 409 quality_present with 0 DB writes.
//  2. replace_slots rejects silent overwrite scope expansion with 409
//     overwrite_changed and 0 DB writes, including empty replace_slots=[].
//  3. Valid replace_slots succeeds and bounds PlanRun Replace=true.
//  4. Legacy callers omitting replace_slots preserve legacy reset behavior.
//  5. Malformed replace_slots, non-audio/all what, and bulk /library/reset
//     return 400 invalid_scope.
//  6. client.RecordFiles decodes both Overrides and CompletedAt from GET.
func TestResetReplaceSlotsAndImplicitConflictContract(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Now().UTC()

	cfg := config.Default()
	cfg.Download.QualityPriority = []string{"aac", "alac"}
	cfg.Download.CodecAlternative = false
	cfg.Download.OverwriteExisting = false
	cfgStore := config.NewStore(cfg)
	s := newServer(t, Deps{Config: cfgStore})
	s.manager.SetConfig(cfgStore.Get)
	h := s.Routes()

	seedAlbum := func(id string, songs []string, overrides *config.DownloadOverrides) {
		t.Helper()
		if _, err := s.store.AddAlbum(ctx, db.AlbumAdd{
			ID: id, WantedAll: true, Source: domain.SourceManual, Overrides: overrides, Now: now,
		}); err != nil {
			t.Fatal(err)
		}
		tracks := make([]domain.Track, len(songs))
		for i, sid := range songs {
			tracks[i] = domain.Track{SongID: sid, DiscNumber: 1, TrackNumber: i + 1, SongNumber: i + 1, Name: "Track " + sid}
		}
		if err := s.store.ApplyAlbumRead(ctx, db.AlbumRead{
			Album:      domain.Album{ID: id, Name: "Album " + id, ArtistName: "Band", ReleaseTrackCount: len(songs)},
			Tracks:     tracks,
			Storefront: "jp",
			Now:        now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Implicit codec conflict under global=[aac, alac] fallback=false -> 409 quality_present before DB write.
	seedAlbum("alb-conflict", []string{"s1"}, nil)
	kMain := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "alb-conflict", SongID: "s1", Slot: domain.SlotMain}
	kAAC := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "alb-conflict", SongID: "s1", Slot: "aac"}
	if err := s.store.MarkFileDone(ctx, kMain, db.FileOutcome{Path: "/music/1-alac.m4a", Codec: "alac", FileSize: 3000, Now: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.RequestSlot(ctx, kAAC, now); err != nil {
		t.Fatal(err)
	}
	if err := s.store.MarkFileDone(ctx, kAAC, db.FileOutcome{Path: "/music/1-aac.m4a", Codec: "aac", FileSize: 900, Now: now}); err != nil {
		t.Fatal(err)
	}
	rec := requestJSON(t, h, http.MethodPost, "/api/v1/library/albums/alb-conflict/reset", `{"what":"audio"}`)
	assertErrorCode(t, rec, http.StatusConflict, CodeQualityPresent)
	if f, err := s.store.GetFile(ctx, kMain); err != nil || f.AudioState != domain.AudioDone {
		t.Fatalf("main slot mutated on 409 quality_present: %+v (%v)", f, err)
	}

	// 2. replace_slots expansion guard -> 409 overwrite_changed with 0 DB writes.
	seedAlbum("alb-growth", []string{"s1", "s2"}, nil)
	g1 := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "alb-growth", SongID: "s1", Slot: domain.SlotMain}
	g2 := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "alb-growth", SongID: "s2", Slot: domain.SlotMain}
	if err := s.store.MarkFileDone(ctx, g1, db.FileOutcome{Path: "/music/g1.m4a", Codec: "alac", FileSize: 3000, Now: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.MarkFileDone(ctx, g2, db.FileOutcome{Path: "/music/g2.m4a", Codec: "alac", FileSize: 3200, Now: now.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	// Stale preview only confirmed s1:main while s2:main is now done.
	rec = requestJSON(t, h, http.MethodPost, "/api/v1/library/albums/alb-growth/reset", `{"what":"audio","replace_slots":["s1:main"]}`)
	assertErrorCode(t, rec, http.StatusConflict, CodeOverwriteChanged)
	// Empty replace_slots=[] also rejects when any existing file would be overwritten.
	rec = requestJSON(t, h, http.MethodPost, "/api/v1/library/albums/alb-growth/reset", `{"what":"audio","replace_slots":[]}`)
	assertErrorCode(t, rec, http.StatusConflict, CodeOverwriteChanged)
	if f1, _ := s.store.GetFile(ctx, g1); f1.AudioState != domain.AudioDone {
		t.Fatalf("g1 mutated on 409 overwrite_changed: %+v", f1)
	}
	if f2, _ := s.store.GetFile(ctx, g2); f2.AudioState != domain.AudioDone {
		t.Fatalf("g2 mutated on 409 overwrite_changed: %+v", f2)
	}

	// 3. Valid replace_slots when s2 has no completed file succeeds and bounds PlanRun Replace=true to s1.
	seedAlbum("alb-ok-scope", []string{"s1", "s2"}, nil)
	o1 := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "alb-ok-scope", SongID: "s1", Slot: domain.SlotMain}
	o2 := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "alb-ok-scope", SongID: "s2", Slot: domain.SlotMain}
	if err := s.store.MarkFileDone(ctx, o1, db.FileOutcome{Path: "/music/o1.m4a", Codec: "alac", FileSize: 3000, Now: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.MarkFileFailed(ctx, o2, db.FileFailure{Error: "timeout", RunID: "r0", Now: now, GiveUpAfter: 5}); err != nil {
		t.Fatal(err)
	}
	rec = requestJSON(t, h, http.MethodPost, "/api/v1/library/albums/alb-ok-scope/reset", `{"what":"audio","replace_slots":["s1:main"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid replace_slots = %d %s", rec.Code, rec.Body)
	}
	var resetResp struct {
		Slots int64       `json:"slots"`
		Job   *domain.Job `json:"job"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resetResp); err != nil || resetResp.Slots != 2 || resetResp.Job == nil {
		t.Fatalf("resetResp = %+v (%v)", resetResp, err)
	}
	plan, err := s.manager.PlanRun(ctx, *resetResp.Job)
	if err != nil {
		t.Fatalf("PlanRun: %v", err)
	}
	if len(plan.Slots) != 2 {
		t.Fatalf("PlanRun len(Slots) = %d, want 2", len(plan.Slots))
	}
	for _, sl := range plan.Slots {
		wantReplace := sl.SongID == "s1"
		if sl.Replace != wantReplace {
			t.Fatalf("slot %s Replace=%v, want %v", sl.SongID, sl.Replace, wantReplace)
		}
	}

	// 4. Legacy caller omitting replace_slots still resets both completed slots on alb-growth.
	rec = requestJSON(t, h, http.MethodPost, "/api/v1/library/albums/alb-growth/reset", `{"what":"audio"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy reset without replace_slots = %d %s", rec.Code, rec.Body)
	}

	// 5. Validation errors -> 400 invalid_scope.
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/api/v1/library/albums/alb-conflict/reset", `{"what":"audio","replace_slots":["badformat"]}`},
		{"/api/v1/library/albums/alb-conflict/reset", `{"what":"audio","replace_slots":["s1:bogus"]}`},
		{"/api/v1/library/albums/alb-conflict/reset", `{"what":"lyrics","replace_slots":[]}`},
		{"/api/v1/library/reset", `{"what":"audio","replace_slots":["s1:main"],"filter":{"state":["complete"]}}`},
	} {
		rec := requestJSON(t, h, http.MethodPost, tc.path, tc.body)
		assertErrorCode(t, rec, http.StatusBadRequest, CodeInvalidScope)
	}

	// 6. client.RecordFiles decodes persisted Overrides and CompletedAt over real HTTP + OpenAPI middleware.
	atmos := []string{"ec3", "alac"}
	noAlt := false
	seedAlbum("alb-client-ov", []string{"s1"}, &config.DownloadOverrides{QualityPriority: &atmos, CodecAlternative: &noAlt})
	c1 := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "alb-client-ov", SongID: "s1", Slot: domain.SlotMain}
	if err := s.store.MarkFileDone(ctx, c1, db.FileOutcome{Path: "/music/c1.m4a", Codec: "ec3", FileSize: 2000, Now: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.MarkFileFailed(ctx, c1, db.FileFailure{Error: "boom", RunID: "r1", Now: now.Add(time.Second), GiveUpAfter: 5}); err != nil {
		t.Fatal(err)
	}
	ts := newHTTPServer(t, h)
	cli, err := client.New(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	rf, err := cli.RecordFiles(ctx, domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "alb-client-ov"})
	if err != nil {
		t.Fatalf("client.RecordFiles: %v", err)
	}
	if rf.Overrides == nil || rf.Overrides.QualityPriority == nil || !slices.Equal(*rf.Overrides.QualityPriority, atmos) ||
		rf.Overrides.CodecAlternative == nil || *rf.Overrides.CodecAlternative != false {
		t.Fatalf("RecordFiles.Overrides = %+v, want ec3/alac + codec_alternative=false", rf.Overrides)
	}
	if len(rf.Files) != 1 || rf.Files[0].AudioState != domain.AudioFailed || rf.Files[0].CompletedAt == nil {
		t.Fatalf("RecordFiles.Files = %+v, want failed slot preserving CompletedAt", rf.Files)
	}
}
