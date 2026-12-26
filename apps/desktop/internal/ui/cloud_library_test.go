package ui

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	cloudui "amdl/apps/desktop/internal/ui/cloud"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/themes"
)

func cloudRedesignAccounts() []client.Account {
	return []client.Account{
		{ID: "acc-cn", Name: "cn@example.com", Region: "cn", Default: true, Enabled: true, AppleLibrary: true, State: client.AccountActive},
		{ID: "acc-jp", Name: "jp@example.com", Region: "jp", Default: false, Enabled: true, AppleLibrary: true, State: client.AccountActive},
	}
}

func cloudRedesignRoutes(accounts []client.Account, extra map[string]http.HandlerFunc) map[string]http.HandlerFunc {
	routes := map[string]http.HandlerFunc{
		"GET /api/v1/accounts": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, 200, map[string]any{"accounts": accounts})
		},
		"GET /api/v1/apple-library/status": func(w http.ResponseWriter, _ *http.Request) {
			var entries []map[string]any
			for _, a := range accounts {
				entries = append(entries, map[string]any{
					"account_id": a.ID, "name": a.Name, "region": a.Region, "default": a.Default, "enabled": a.Enabled,
					"available": true, "state": "idle",
				})
			}
			testkit.Reply(w, 200, map[string]any{"accounts": entries})
		},
		"GET /api/v1/apple-library/albums": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, 200, map[string]any{"kind": "albums", "total": 0, "items": []any{}})
		},
		"GET /api/v1/cloud-library/jobs": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, 200, domain.CloudJobListPage{Jobs: []domain.CloudJobSummary{}})
		},
		"GET /api/v1/cloud-library/tracks": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, 200, domain.CloudTracksResponse{AccountID: r.URL.Query().Get("account_id"), Tracks: []domain.CloudTrack{}})
		},
	}
	for k, v := range extra {
		routes[k] = v
	}
	return routes
}

func sampleTestMP3(title string) []byte {
	return sampleTaggedCloudMP3(title, "", "", "")
}

func TestCloudLibraryMenuUploadDuplicatePromptAndSidebarCard(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	var dupHit atomic.Bool
	dupHit.Store(true)
	var gotAllowDup string
	var gotMetadata string
	var activeJobs atomic.Int32

	a, run := demoOver(t, cloudRedesignRoutes(cloudRedesignAccounts(), map[string]http.HandlerFunc{
		"POST /api/v1/cloud-library/uploads/check": func(w http.ResponseWriter, r *http.Request) {
			var req domain.CloudUploadCheckRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			resp := domain.CloudUploadCheckResponse{AccountID: req.AccountID, Total: len(req.FileSHA256)}
			if dupHit.Load() {
				resp.Duplicates = []domain.CloudUploadDuplicate{{Key: req.FileSHA256[0], CloudID: 7, Title: "Sweet Escape"}}
			}
			testkit.Reply(w, 200, resp)
		},
		"POST /api/v1/cloud-library/uploads/file": func(w http.ResponseWriter, r *http.Request) {
			mr, err := r.MultipartReader()
			if err != nil {
				t.Error(err)
			}
			for {
				p, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Error(err)
					break
				}
				b, _ := io.ReadAll(p)
				switch p.FormName() {
				case "allow_duplicate":
					gotAllowDup = string(b)
				case "metadata":
					gotMetadata = string(b)
				}
			}
			activeJobs.Store(1)
			testkit.Reply(w, http.StatusAccepted, domain.CloudJobDetail{
				JobSummary: domain.CloudJobSummary{ID: "up-1", Kind: domain.CloudJobKindUploadFiles, AccountID: "acc-cn", Title: "Sweet Edited", Status: domain.CloudJobRunning, TotalItems: 1},
			})
		},
		"GET /api/v1/cloud-library/jobs": func(w http.ResponseWriter, _ *http.Request) {
			var jobs []domain.CloudJobSummary
			if activeJobs.Load() == 1 {
				jobs = []domain.CloudJobSummary{{ID: "up-1", Kind: domain.CloudJobKindUploadFiles, AccountID: "acc-cn", Title: "Sweet Edited", Status: domain.CloudJobRunning, TotalItems: 1, CompletedItems: 0}}
			}
			testkit.Reply(w, 200, domain.CloudJobListPage{Jobs: jobs})
		},
	}))

	mp3 := sampleTestMP3("Sweet Escape")
	a.PickAudioFiles = func(done func(AudioSelection)) {
		done(AudioSelection{Files: []PickedAudioFile{{Name: "sweet.mp3", Data: mp3, Size: int64(len(mp3))}}})
	}
	a.PickAudioFolder = func(func(AudioSelection)) {}
	a.Go(ScreenLibrary)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool {
		tt.Frame()
		return len(a.Store.CloudAccounts()) == 2 && tt.HasText("Upload to cloud")
	})
	tt.Frame()
	if tt.HasText("Uploaded") {
		t.Fatalf("library top bar must not show standalone Uploaded button: %q", tt.Texts())
	}

	// Library "Upload to cloud" opens the upload dialog directly (zero intermediate menu).
	if err := tt.Click("Upload to cloud"); err != nil {
		t.Fatalf("open upload dialog: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Drop audio files or an album folder") || !tt.HasText("Choose files") || !tt.HasText("Choose folder") {
		t.Fatalf("expected direct upload dialog with drop zone + file/folder buttons, got: %q", tt.Texts())
	}
	// Uploaded history button lives in the upload modal's bottom-left footer, aligned with Cancel.
	upBtn, ok := tt.AccessByRole(ui.RoleButton, "Uploaded")
	if !ok || upBtn.Offscreen {
		t.Fatalf("expected Uploaded button inside upload dialog footer: %q", tt.Texts())
	}
	cancelBtn, ok := tt.AccessByRole(ui.RoleButton, "Cancel")
	if !ok || cancelBtn.Offscreen {
		t.Fatalf("expected Cancel button inside upload dialog footer: %q", tt.Texts())
	}
	if upBtn.Bounds.X >= cancelBtn.Bounds.X {
		t.Errorf("Uploaded button should be at bottom-left before Cancel: uploaded=%+v cancel=%+v", upBtn.Bounds, cancelBtn.Bounds)
	}
	if diff := upBtn.Bounds.Y - cancelBtn.Bounds.Y; diff < -4 || diff > 4 {
		t.Errorf("Uploaded and Cancel buttons should share footer baseline: uploaded=%+v cancel=%+v", upBtn.Bounds, cancelBtn.Bounds)
	}

	if err := tt.Click("Choose files"); err != nil {
		t.Fatalf("choose files: %v", err)
	}
	run(func() bool {
		tt.Frame()
		return a.Store.Cloud != nil && !a.Store.Cloud.CheckingDuplicate && tt.HasText("Upload anyway")
	})
	tt.Frame()
	if tt.HasText("Allow duplicate upload") {
		t.Fatal("permanent Allow duplicate upload toggle should be removed")
	}

	// Clicking bottom-left "Uploaded" switches in-place to Uploaded tracks and Back restores the staged draft.
	if err := tt.Click("Uploaded"); err != nil {
		t.Fatalf("open uploaded tracks from upload dialog: %v", err)
	}
	run(func() bool { tt.Frame(); return a.sig.cloudOpen.Peek() && tt.HasText("Uploaded tracks") })
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("return from uploaded tracks to upload dialog: %v", err)
	}
	run(func() bool {
		tt.Frame()
		return a.sig.cloudOpen.Peek() && tt.HasText("Sweet Escape") && tt.HasText("Upload anyway")
	})

	// Expand metadata and edit Title before uploading.
	if err := tt.Click("Edit metadata"); err != nil {
		t.Fatalf("expand metadata: %v", err)
	}
	tt.Frame()
	a.cloud.Upload.Items[0].Meta.Title.Set("Sweet Edited")
	tt.Frame()

	// Submit duplicate override -> closes dialog and shows left-bottom sidebar card.
	if err := tt.Click("Upload anyway"); err != nil {
		t.Fatalf("submit upload: %v", err)
	}
	run(func() bool {
		tt.Frame()
		return !a.sig.cloudOpen.Peek() && len(a.Store.CloudActivity.Active) == 1 && tt.HasText("Uploading · 0/1")
	})
	if gotAllowDup != "true" || !strings.Contains(gotMetadata, `"title":"Sweet Edited"`) {
		t.Fatalf("allow_duplicate=%q metadata=%q", gotAllowDup, gotMetadata)
	}

	// Reopening Upload modal -> bottom-left "Uploaded" opens uploaded tracks modal cleanly.
	if err := tt.Click("Upload to cloud"); err != nil {
		t.Fatalf("reopen upload dialog: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Uploaded"); err != nil {
		t.Fatalf("open uploaded tracks: %v", err)
	}
	run(func() bool { tt.Frame(); return a.sig.cloudOpen.Peek() && tt.HasText("Uploaded tracks") })
}

func TestCloudFolderDropMultiTrackBatchAndPartialDuplicateSkip(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	mp3One := sampleTestMP3("Track One")
	mp3Two := sampleTestMP3("Track Two")
	mp3Three := sampleTestMP3("Track Three")

	var batchFiles []string
	var batchJobTitle string
	var batchMeta string
	var batchItemMeta string
	var batchAllowDup string

	a, run := demoOver(t, cloudRedesignRoutes(cloudRedesignAccounts(), map[string]http.HandlerFunc{
		"POST /api/v1/cloud-library/uploads/check": func(w http.ResponseWriter, r *http.Request) {
			var req domain.CloudUploadCheckRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			// Mark first track as already uploaded so partial-duplicate skip activates.
			var dups []domain.CloudUploadDuplicate
			if len(req.FileSHA256) > 0 {
				dups = append(dups, domain.CloudUploadDuplicate{Key: req.FileSHA256[0], CloudID: 9, Title: "Track One"})
			}
			testkit.Reply(w, 200, domain.CloudUploadCheckResponse{
				AccountID:  req.AccountID,
				Total:      len(req.FileSHA256),
				Duplicates: dups,
			})
		},
		"POST /api/v1/cloud-library/uploads/batch": func(w http.ResponseWriter, r *http.Request) {
			mr, err := r.MultipartReader()
			if err != nil {
				t.Error(err)
			}
			for {
				p, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Error(err)
					break
				}
				b, _ := io.ReadAll(p)
				switch p.FormName() {
				case "file":
					batchFiles = append(batchFiles, p.FileName())
				case "job_title":
					batchJobTitle = string(b)
				case "metadata":
					batchMeta = string(b)
				case "item_metadata":
					batchItemMeta = string(b)
				case "allow_duplicate":
					batchAllowDup = string(b)
				}
			}
			testkit.Reply(w, http.StatusAccepted, domain.CloudJobDetail{
				JobSummary: domain.CloudJobSummary{ID: "batch-1", Kind: domain.CloudJobKindUploadFiles, AccountID: "acc-cn", Title: batchJobTitle, Status: domain.CloudJobRunning, TotalItems: len(batchFiles)},
			})
		},
	}))

	a.ScanAudioPaths = func(paths []string, done func(AudioSelection)) {
		done(AudioSelection{
			FolderName: "Sample Album",
			Files: []PickedAudioFile{
				{Name: "03-three.mp3", Data: mp3Three, Size: int64(len(mp3Three))},
				{Name: "01-one.mp3", Data: mp3One, Size: int64(len(mp3One))},
				{Name: "02-two.mp3", Data: mp3Two, Size: int64(len(mp3Two))},
			},
		})
	}
	a.Go(ScreenLibrary)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool { tt.Frame(); return len(a.Store.CloudAccounts()) == 2 })

	// Drop a folder directly onto the window while on Library.
	if !tt.DropFiles(ui.Point{X: 640, Y: 400}, "/tmp/Sample Album") {
		t.Fatal("window refused dropped album folder")
	}
	run(func() bool {
		tt.Frame()
		return a.sig.cloudOpen.Peek() && a.Store.Cloud != nil && !a.Store.Cloud.CheckingDuplicate && tt.HasText("Upload remaining (2)")
	})
	tt.Frame()
	if !tt.HasText("Sample Album") || !tt.HasText("In cloud") || !tt.HasText("Re-upload all") {
		t.Fatalf("expected album batch summary + In cloud pill + Re-upload all, got: %q", tt.Texts())
	}
	// Verify natural sort order (01, 02, 03).
	items := a.cloud.Upload.Items
	if len(items) != 3 || items[0].Name != "01-one.mp3" || items[1].Name != "02-two.mp3" || items[2].Name != "03-three.mp3" {
		t.Fatalf("unexpected natural sort order: %+v", items)
	}
	// Edit shared album info + individual track 2 title.
	a.cloud.Upload.AlbumMeta.Peek().Album.Set("Edited Album")
	items[1].Meta.Title.Set("Track Two Edited")
	tt.Frame()

	// Click "Upload remaining (2)" -> skips duplicate track 1 on the wire and uploads only tracks 2 & 3!
	if err := tt.Click("Upload remaining (2)"); err != nil {
		t.Fatalf("click upload remaining: %v", err)
	}
	run(func() bool { tt.Frame(); return !a.sig.cloudOpen.Peek() })
	if len(batchFiles) != 2 || batchFiles[0] != "02-two.mp3" || batchFiles[1] != "03-three.mp3" {
		t.Fatalf("expected only non-duplicate files [02-two.mp3 03-three.mp3], got %v", batchFiles)
	}
	if batchJobTitle != "Edited Album" || !strings.Contains(batchMeta, `"album":"Edited Album"`) || !strings.Contains(batchItemMeta, `"title":"Track Two Edited"`) || batchAllowDup != "" {
		t.Fatalf("batch metadata mismatch: title=%q meta=%q itemMeta=%q allowDup=%q", batchJobTitle, batchMeta, batchItemMeta, batchAllowDup)
	}
}

func TestCloudTransferExcludesSourceAndProgressiveDisclosure(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	var mode atomic.Int32 // 0=all catalog, 1=mixed
	var started atomic.Int32

	a, run := demoOver(t, cloudRedesignRoutes(cloudRedesignAccounts(), map[string]http.HandlerFunc{
		"POST /api/v1/cloud-library/transfers/preview": func(w http.ResponseWriter, r *http.Request) {
			var req domain.CloudTransferRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			if req.AccountID == "acc-cn" {
				t.Errorf("transfer preview targeted source account acc-cn")
			}
			sum := domain.CloudTransferPreviewSummary{Total: 5, CatalogAdd: 5}
			if mode.Load() == 1 {
				sum = domain.CloudTransferPreviewSummary{Total: 5, CatalogAdd: 3, Upload: 2}
			}
			testkit.Reply(w, 200, domain.CloudTransferPreview{
				AccountID: req.AccountID, SourceAccountID: "acc-cn",
				SourceStorefront: "cn", TargetStorefront: "jp",
				Title: "Burning - EP", Summary: sum,
			})
		},
		"POST /api/v1/cloud-library/transfers": func(w http.ResponseWriter, _ *http.Request) {
			started.Add(1)
			testkit.Reply(w, http.StatusAccepted, domain.CloudJobDetail{
				JobSummary: domain.CloudJobSummary{ID: "tr-1", Kind: domain.CloudJobKindTransfer, AccountID: "acc-jp", TargetStorefront: "jp", Title: "Burning - EP", Status: domain.CloudJobRunning, TotalItems: 5},
			})
		},
	}))

	a.Go(ScreenLibrary)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool { tt.Frame(); return len(a.Store.CloudAccounts()) == 2 })

	// Open transfer from a CN album: CN must be excluded, JP auto-locked, NO URL box, NO 4-tab pills.
	src := cloudTransferSource{
		URL: "https://music.apple.com/cn/album/burning-ep/1753851097", Title: "Burning - EP",
		Artist: "Hitsujibungaku", Storefront: "cn", SourceAccountID: "acc-cn", TrackCount: 5,
	}
	a.openCloudTransfer(src)
	run(func() bool {
		tt.Frame()
		return a.Store.Cloud != nil && a.Store.Cloud.Preview != nil && tt.HasText("Add to JP library")
	})
	tt.Frame()
	if tt.HasText("Upload quality") || tt.HasText("Local files") || tt.HasText("Preview") || tt.HasText("Apple Music link") || tt.HasText("Unavailable") {
		t.Fatalf("all-catalog transfer leaked unneeded controls: %q", tt.Texts())
	}
	if len(a.Store.CloudActivity.Active) != 0 {
		t.Fatal("preview check must never show sidebar activity")
	}

	// Re-open with mixed result (3 catalog + 2 restricted): quality & local copy appear, zero counts stay hidden.
	mode.Store(1)
	a.openCloudTransfer(src)
	run(func() bool {
		tt.Frame()
		return a.Store.Cloud != nil && a.Store.Cloud.Preview != nil && tt.HasText("Start transfer")
	})
	tt.Frame()
	if !tt.HasText("UPLOAD QUALITY") || !tt.HasText("LOCAL FILES") || tt.HasText("Unavailable") || tt.HasText("Already uploaded") {
		t.Fatalf("mixed transfer visibility mismatch: %q", tt.Texts())
	}
	if err := tt.Click("Start transfer"); err != nil {
		t.Fatalf("start transfer: %v", err)
	}
	run(func() bool { tt.Frame(); return started.Load() == 1 && !a.sig.cloudOpen.Peek() })

	// Single-account user must not see album transfer button at all.
	a.Store.Server.Accounts = cloudRedesignAccounts()[:1]
	a.SyncStore()
	if a.cloudTransferAvailable(&store.AlbumPage{Hit: client.SearchHit{URL: src.URL}, From: store.PageSource{Account: "acc-cn"}}, nil) {
		t.Fatal("single-account user should not see transfer button on own album")
	}
}

func TestCloudUploadedTracksFullMetadataEditPatch(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	edits := make(chan domain.CloudEditTracksRequest, 1)
	a, run := demoOver(t, cloudRedesignRoutes(cloudRedesignAccounts(), map[string]http.HandlerFunc{
		"GET /api/v1/cloud-library/tracks": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, 200, domain.CloudTracksResponse{
				AccountID: r.URL.Query().Get("account_id"),
				Tracks: []domain.CloudTrack{{
					CloudID: 55, Title: "Sweet Escape", Artist: "sumimi", Album: "Here, the world!",
					AlbumArtist: "sumimi", Genre: "Anime", Composer: "Old Composer", Comment: "Old note",
					Year: 2025, TrackNumber: 1, TrackCount: 2, DiscNumber: 1, DiscCount: 1,
					Compilation: false, Rating: 60, Format: "m4a", DurationMS: 220000, MatchStatus: 3, Available: 1,
				}},
			})
		},
		"PATCH /api/v1/cloud-library/tracks": func(w http.ResponseWriter, r *http.Request) {
			var req domain.CloudEditTracksRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			edits <- req
			testkit.Reply(w, 200, domain.CloudEditTracksResponse{AccountID: req.AccountID, Revision: 2, Updated: 1})
		},
	}))

	a.Go(ScreenLibrary)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool { tt.Frame(); return len(a.Store.CloudAccounts()) == 2 })

	a.openCloudTracks()
	run(func() bool {
		tt.Frame()
		return a.Store.Cloud != nil && a.Store.Cloud.Tracks != nil && tt.HasText("Sweet Escape")
	})
	tt.Frame()
	if tt.HasText("Rename") || !tt.HasText("Edit") {
		t.Fatalf("expected Edit button instead of Rename, got: %q", tt.Texts())
	}
	if err := tt.Click("Edit"); err != nil {
		t.Fatalf("click Edit: %v", err)
	}
	tt.Frame()
	// Verify readback pre-populated the 6 newly parsed fields.
	m := a.cloud.Tracks.Meta
	if m.Composer.Peek() != "Old Composer" || m.Comment.Peek() != "Old note" || m.DiscNum.Peek() != "1" || m.Rating.Peek() != 3 {
		t.Fatalf("missing pre-populated fields: composer=%q comment=%q disc=%q rating=%d", m.Composer.Peek(), m.Comment.Peek(), m.DiscNum.Peek(), m.Rating.Peek())
	}
	// Mutate Composer, Comment, DiscNumber, Compilation, Rating — leave Title/Artist untouched.
	m.Composer.Set("Deguchi Ryo")
	m.Comment.Set("Updated note")
	m.DiscNum.Set("2")
	m.Compilation.Set(1)
	m.Rating.Set(5)
	tt.Frame()
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("click Save: %v", err)
	}
	run(func() bool { tt.Frame(); return a.cloud.Tracks.Editing.Peek() == nil })
	req := <-edits
	if len(req.Edits) != 1 {
		t.Fatalf("edits = %+v", req)
	}
	e := req.Edits[0]
	if e.Title != nil || e.Artist != nil {
		t.Fatalf("untouched fields must stay nil in PATCH: %+v", e)
	}
	if e.Composer == nil || *e.Composer != "Deguchi Ryo" || e.Comment == nil || *e.Comment != "Updated note" ||
		e.DiscNumber == nil || *e.DiscNumber != 2 || e.Compilation == nil || !*e.Compilation || e.Rating == nil || *e.Rating != 100 {
		t.Fatalf("wrong PATCH payload: %+v", e)
	}
}

func TestCloudRecordMenuPartialDuplicates(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	uploads := make(chan domain.CloudUploadRequest, 1)
	a, run := demoOver(t, cloudRedesignRoutes(cloudRedesignAccounts(), map[string]http.HandlerFunc{
		"POST /api/v1/cloud-library/uploads/check": func(w http.ResponseWriter, r *http.Request) {
			var req domain.CloudUploadCheckRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			testkit.Reply(w, 200, domain.CloudUploadCheckResponse{
				AccountID: req.AccountID, Total: 5,
				Duplicates: []domain.CloudUploadDuplicate{{Key: "s1", CloudID: 1}, {Key: "s2", CloudID: 2}},
			})
		},
		"POST /api/v1/cloud-library/uploads": func(w http.ResponseWriter, r *http.Request) {
			var req domain.CloudUploadRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			uploads <- req
			testkit.Reply(w, http.StatusAccepted, domain.CloudJobDetail{
				JobSummary: domain.CloudJobSummary{ID: "rec-1", Kind: domain.CloudJobKindUploadLibrary, AccountID: req.AccountID, Status: domain.CloudJobQueued, TotalItems: 5},
			})
		},
	}))
	a.Screen = ScreenQueue
	a.Tab = int(store.TabDone)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool {
		tt.Frame()
		return a.Store.Loaded && a.Store.Server.Accounts != nil &&
			a.Store.Queue.List(store.TabDone).Status == store.SearchReady && tt.HasText("More actions")
	})
	tt.Frame()
	if err := tt.Click("More actions"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Upload to cloud…"); err != nil {
		t.Fatal(err)
	}
	run(func() bool {
		tt.Frame()
		return a.Store.Cloud != nil && a.Store.Cloud.Check != nil && tt.HasText("Upload remaining (3)")
	})
	tt.Frame()
	if !tt.HasText("Re-upload all") {
		t.Fatalf("expected Re-upload all alongside Upload remaining (3): %q", tt.Texts())
	}
	if err := tt.Click("Upload remaining (3)"); err != nil {
		t.Fatal(err)
	}
	run(func() bool { tt.Frame(); return !a.sig.cloudOpen.Peek() })
	req := <-uploads
	if req.AllowDuplicate || req.Library == nil {
		t.Fatalf("wrong record upload: %+v", req)
	}
}

func TestCloudDialogsKeepInnerTransitionsStablyMounted(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	mp3One := sampleTestMP3("Track One")
	mp3Two := sampleTestMP3("Track Two")

	a, run := demoOver(t, cloudRedesignRoutes(cloudRedesignAccounts(), map[string]http.HandlerFunc{
		"POST /api/v1/cloud-library/transfers/preview": func(w http.ResponseWriter, r *http.Request) {
			var req domain.CloudTransferRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			testkit.Reply(w, 200, domain.CloudTransferPreview{
				AccountID: req.AccountID, SourceAccountID: "acc-cn",
				SourceStorefront: "cn", TargetStorefront: "jp",
				Title: "Burning - EP",
				Summary: domain.CloudTransferPreviewSummary{
					Total: 5, CatalogAdd: 3, Upload: 2,
				},
			})
		},
		"POST /api/v1/cloud-library/uploads/check": func(w http.ResponseWriter, r *http.Request) {
			var req domain.CloudUploadCheckRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			testkit.Reply(w, 200, domain.CloudUploadCheckResponse{
				AccountID: req.AccountID, Total: len(req.FileSHA256),
			})
		},
	}))

	a.ScanAudioPaths = func(_ []string, done func(AudioSelection)) {
		done(AudioSelection{
			FolderName: "Sample Album",
			Files: []PickedAudioFile{
				{Name: "01-one.mp3", Data: mp3One, Size: int64(len(mp3One))},
				{Name: "02-two.mp3", Data: mp3Two, Size: int64(len(mp3Two))},
			},
		})
	}

	a.Go(ScreenLibrary)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool { tt.Frame(); return len(a.Store.CloudAccounts()) == 2 })

	// 1. Transfer dialog: ActionErr / Pending["submit"] updates must not remount
	// the upload-options column (containing ALAC revealMotion) or drop focus.
	a.openCloudTransfer(cloudTransferSource{
		URL: "https://music.apple.com/cn/album/burning-ep/1753851097", Title: "Burning - EP",
		Artist: "Hitsujibungaku", Storefront: "cn", SourceAccountID: "acc-cn", TrackCount: 5,
	})
	run(func() bool {
		tt.Frame()
		return a.Store.Cloud != nil && a.Store.Cloud.Preview != nil && tt.HasText("ALAC")
	})
	if err := tt.Click("ALAC"); err != nil {
		t.Fatalf("select ALAC: %v", err)
	}
	tt.Frame()
	if err := tt.Focus(locales.CloudKeep()); err != nil {
		t.Fatalf("focus Keep: %v", err)
	}
	tt.Frame()
	if !tt.Focused(locales.CloudKeep()) {
		t.Fatal("expected Keep to be focused before cloud state update")
	}

	a.Store.Cloud.Pending["submit"] = true
	a.Store.Cloud.ActionErr = "temporary transfer error"
	a.sig.revCloud.Set(a.sig.revCloud.Peek() + 1)
	tt.Frame()
	if !tt.Focused(locales.CloudKeep()) {
		t.Fatal("transfer ActionErr/submit update remounted upload-options subtree and dropped focus")
	}
	if !tt.HasText("temporary transfer error") {
		t.Fatalf("expected action error to render, got: %q", tt.Texts())
	}

	// 2. Upload dialog: duplicate-check / ActionErr updates must not remount the
	// expanded metadata form or drop focus, and track sub-view roundtrip works.
	a.sig.cloudOpen.Set(false)
	tt.Frame()
	if !tt.DropFiles(ui.Point{X: 640, Y: 400}, "/tmp/Sample Album") {
		t.Fatal("window refused dropped album folder")
	}
	run(func() bool {
		tt.Frame()
		return a.sig.cloudOpen.Peek() && a.Store.Cloud != nil && !a.Store.Cloud.CheckingDuplicate && tt.HasText(locales.CloudEditAlbumMeta())
	})
	if err := tt.Click(locales.CloudEditAlbumMeta()); err != nil {
		t.Fatalf("expand album info: %v", err)
	}
	tt.Frame()
	if err := tt.Focus(locales.CloudYes()); err != nil {
		t.Fatalf("focus Yes in album metadata form: %v", err)
	}
	tt.Frame()
	if !tt.Focused(locales.CloudYes()) {
		t.Fatal("expected Yes to be focused before duplicate-check update")
	}

	a.Store.Cloud.CheckingDuplicate = true
	a.Store.Cloud.ActionErr = "temporary upload error"
	a.sig.revCloud.Set(a.sig.revCloud.Peek() + 1)
	tt.Frame()
	if !tt.Focused(locales.CloudYes()) {
		t.Fatal("upload duplicate-check/ActionErr update remounted expanded metadata form and dropped focus")
	}
	if !tt.HasText("temporary upload error") {
		t.Fatalf("expected upload action error to render, got: %q", tt.Texts())
	}

	// Track edit sub-view switch and return.
	if err := tt.Click("Edit"); err != nil {
		t.Fatalf("open track edit sub-view: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Done") {
		t.Fatalf("expected track edit sub-view with Done button, got: %q", tt.Texts())
	}
	if err := tt.Click("Done"); err != nil {
		t.Fatalf("exit track edit sub-view: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Edit album info") {
		t.Fatalf("expected return to main upload dialog, got: %q", tt.Texts())
	}
}

func TestCloudUploadFooterSingleRowAllLocales(t *testing.T) {
	// Not t.Parallel(): setTestLocale mutates process-wide MYGO_LOCALE.
	ui.TakeTurn(t)

	for _, lang := range []string{"en", "zh-Hans", "zh-Hant", "ja"} {
		setTestLocale(t, lang)
		a, run := demoOver(t, cloudRedesignRoutes(cloudRedesignAccounts(), nil))
		a.PickAudioFiles = func(func(AudioSelection)) {}
		a.PickAudioFolder = func(func(AudioSelection)) {}
		a.Go(ScreenLibrary)
		tt := stillTester(a.View, 1280, 800)
		tt.SetLocale(lang)
		run(func() bool {
			tt.Frame()
			return len(a.Store.CloudAccounts()) == 2
		})
		a.openCloudUpload()
		tt.Frame()

		upBtn, ok := tt.AccessByRole(ui.RoleButton, locales.CloudUploadedButton())
		if !ok || upBtn.Offscreen {
			tt.Close()
			t.Fatalf("locale %s: missing Uploaded footer button in %q", lang, tt.Texts())
		}
		cancelBtn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionCancel())
		if !ok || cancelBtn.Offscreen {
			tt.Close()
			t.Fatalf("locale %s: missing Cancel footer button in %q", lang, tt.Texts())
		}
		startBtn, ok := tt.AccessByRole(ui.RoleButton, locales.CloudStartUpload())
		if !ok || startBtn.Offscreen {
			tt.Close()
			t.Fatalf("locale %s: missing Upload footer button in %q", lang, tt.Texts())
		}
		if upBtn.Bounds.X+upBtn.Bounds.W >= cancelBtn.Bounds.X {
			t.Errorf("locale %s: Uploaded overlaps Cancel: up=%+v cancel=%+v", lang, upBtn.Bounds, cancelBtn.Bounds)
		}
		if diff := upBtn.Bounds.Y - cancelBtn.Bounds.Y; diff < -2 || diff > 2 {
			t.Errorf("locale %s: Uploaded and Cancel wrapped onto different rows: up=%+v cancel=%+v", lang, upBtn.Bounds, cancelBtn.Bounds)
		}
		if diff := cancelBtn.Bounds.Y - startBtn.Bounds.Y; diff < -2 || diff > 2 {
			t.Errorf("locale %s: Cancel and Upload wrapped onto different rows: cancel=%+v start=%+v", lang, cancelBtn.Bounds, startBtn.Bounds)
		}
		tt.Close()
	}
}

func sampleTaggedCloudMP3(title, artist, album, year string) []byte {
	var frames []byte
	for _, kv := range [][2]string{{"TIT2", title}, {"TPE1", artist}, {"TALB", album}, {"TYER", year}} {
		if kv[1] == "" {
			continue
		}
		p := append([]byte{3}, []byte(kv[1])...)
		sz := len(p)
		frames = append(frames, kv[0][0], kv[0][1], kv[0][2], kv[0][3], byte(sz>>24), byte(sz>>16), byte(sz>>8), byte(sz), 0, 0)
		frames = append(frames, p...)
	}
	sz := len(frames)
	hdr := []byte{'I', 'D', '3', 3, 0, 0, byte((sz >> 21) & 0x7f), byte((sz >> 14) & 0x7f), byte((sz >> 7) & 0x7f), byte(sz & 0x7f)}
	body := make([]byte, 834)
	copy(body[0:], "\xff\xfb\x90\x00")
	copy(body[417:], "\xff\xfb\x90\x00")
	return append(append(hdr, frames...), body...)
}

func cloudAccessList(tt *ui.Tester, role ui.AccessRole, name string) []ui.AccessInfo {
	var out []ui.AccessInfo
	for _, n := range tt.AccessAll() {
		if n.Role == role && (name == "" || n.Name == name) && !n.Offscreen {
			out = append(out, n)
		}
	}
	return out
}

func typeCloudField(t *testing.T, tt *ui.Tester, idx int, val string) {
	t.Helper()
	fields := cloudAccessList(tt, ui.RoleTextField, "")
	if idx >= len(fields) {
		t.Fatalf("field %d out of range (%d)", idx, len(fields))
	}
	tt.ClickAt(fields[idx].Bounds.Center())
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	if val != "" {
		tt.Type(val)
	}
	tt.Frame()
}

func cloudCheckClean(w http.ResponseWriter, r *http.Request) {
	var req domain.CloudUploadCheckRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	testkit.Reply(w, 200, domain.CloudUploadCheckResponse{AccountID: req.AccountID, Total: len(req.FileSHA256)})
}

func cloudFailJSON(w http.ResponseWriter, msg string) {
	w.WriteHeader(500)
	_, _ = w.Write([]byte(`{"error":{"code":"fail","message":"` + msg + `"}}`))
}

func TestCloudUploadDraftMutationsEditValidationAndEscape(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	mp0 := sampleTaggedCloudMP3("Track Zero", "Orig Artist", "Orig Album", "2020")
	mp1 := sampleTaggedCloudMP3("Track One", "Other Artist", "Orig Album", "2020")
	mp2 := sampleTaggedCloudMP3("Track Two", "Orig Artist", "Orig Album", "2020")
	mp3 := sampleTaggedCloudMP3("Track Three", "Orig Artist", "Orig Album", "2020")
	var checks, uploads, patches atomic.Int32
	var gotSingleMeta string
	a, run := demoOver(t, cloudRedesignRoutes(cloudRedesignAccounts(), map[string]http.HandlerFunc{
		"POST /api/v1/cloud-library/uploads/check": func(w http.ResponseWriter, r *http.Request) { checks.Add(1); cloudCheckClean(w, r) },
		"POST /api/v1/cloud-library/uploads/file": func(w http.ResponseWriter, r *http.Request) {
			uploads.Add(1)
			for mr, _ := r.MultipartReader(); mr != nil; {
				p, err := mr.NextPart()
				if err != nil {
					break
				}
				if p.FormName() == "metadata" {
					b, _ := io.ReadAll(p)
					gotSingleMeta = string(b)
				}
			}
			testkit.Reply(w, http.StatusAccepted, domain.CloudJobDetail{JobSummary: domain.CloudJobSummary{ID: "u1", Kind: domain.CloudJobKindUploadFiles, AccountID: "acc-cn", Title: "Track Two", Status: domain.CloudJobRunning, TotalItems: 1}})
		},
		"GET /api/v1/cloud-library/tracks": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, 200, domain.CloudTracksResponse{AccountID: r.URL.Query().Get("account_id"), Tracks: []domain.CloudTrack{{CloudID: 55, Title: "Uploaded Song", Artist: "A", Year: 2024, Format: "m4a"}}})
		},
		"PATCH /api/v1/cloud-library/tracks": func(w http.ResponseWriter, _ *http.Request) {
			patches.Add(1)
			testkit.Reply(w, 200, domain.CloudEditTracksResponse{AccountID: "acc-cn", Updated: 1})
		},
	}))
	var nextPick AudioSelection
	a.PickAudioFiles = func(done func(AudioSelection)) { done(nextPick) }
	a.ScanAudioPaths = func(_ []string, done func(AudioSelection)) {
		done(AudioSelection{Files: []PickedAudioFile{{Name: "00.mp3", Data: mp0, Size: int64(len(mp0))}}})
	}
	a.Go(ScreenLibrary)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool { tt.Frame(); return len(a.Store.CloudAccounts()) == 2 && tt.HasText(locales.CloudOpen()) })

	// Empty Upload CTA is disabled and ignores clicks.
	_ = tt.Focus(locales.CloudOpen())
	_ = tt.Click(locales.CloudOpen())
	tt.Frame()
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.CloudStartUpload()); !ok || !btn.Disabled {
		t.Fatalf("empty Upload must be disabled: %+v", btn)
	} else {
		tt.ClickAt(btn.Bounds.Center())
		tt.Frame()
		if uploads.Load() != 0 || !a.sig.cloudOpen.Peek() {
			t.Fatal("disabled Upload submitted or closed modal")
		}
	}

	// D-01: album edits survive remove (3->2), duplicate no-op (no extra check), and shrink (2->1).
	nextPick = AudioSelection{Files: []PickedAudioFile{{Name: "01.mp3", Data: mp1, Size: int64(len(mp1))}, {Name: "02.mp3", Data: mp2, Size: int64(len(mp2))}, {Name: "03.mp3", Data: mp3, Size: int64(len(mp3))}}}
	_ = tt.Click(locales.CloudChooseFiles())
	run(func() bool { tt.Frame(); return len(a.cloud.Upload.Items) == 3 && !a.Store.Cloud.CheckingDuplicate })
	a.cloud.Upload.AlbumMeta.Peek().Album.Set("Custom Album")
	a.cloud.Upload.AlbumMeta.Peek().Year.Set("2026")
	_ = tt.Click(locales.ActionRemove())
	run(func() bool { tt.Frame(); return len(a.cloud.Upload.Items) == 2 && !a.Store.Cloud.CheckingDuplicate })
	if am := a.cloud.Upload.AlbumMeta.Peek(); am.Album.Peek() != "Custom Album" || am.Year.Peek() != "2026" || am.Artist.Peek() != "Orig Artist" {
		t.Fatalf("remove 3->2 broke album meta: album=%q year=%q artist=%q", am.Album.Peek(), am.Year.Peek(), am.Artist.Peek())
	}
	nextPick = AudioSelection{Files: []PickedAudioFile{{Name: "02.mp3", Data: mp2, Size: int64(len(mp2))}}}
	beforeChecks := checks.Load()
	_ = tt.Click(locales.CloudAddMore())
	tt.Frame()
	if checks.Load() != beforeChecks || a.cloud.Upload.AlbumMeta.Peek().Album.Peek() != "Custom Album" {
		t.Fatalf("duplicate no-op add fired check or wiped album meta: checks=%d->%d", beforeChecks, checks.Load())
	}

	// D-02 & D-05: drop during track edit keeps target & draft; empty title disables Done; Escape discards draft without locking Upload.
	edits := cloudAccessList(tt, ui.RoleButton, locales.CloudEdit())
	tt.ClickAt(edits[1].Bounds.Center())
	tt.Frame()
	typeCloudField(t, tt, 0, "Track Three Draft")
	panel, _ := tt.AccessByRole(ui.RoleDialog, locales.CloudUploadTitle())
	tt.DropFiles(panel.Bounds.Center(), "/tmp/00.mp3")
	run(func() bool { tt.Frame(); return len(a.cloud.Upload.Items) == 3 && !a.Store.Cloud.CheckingDuplicate })
	if fields := cloudAccessList(tt, ui.RoleTextField, ""); len(fields) == 0 || fields[0].Value != "Track Three Draft" {
		t.Fatalf("drop shifted track edit target: %+v", fields)
	}
	typeCloudField(t, tt, 0, "")
	if doneBtn, ok := tt.AccessByRole(ui.RoleButton, locales.CloudDone()); !ok || !doneBtn.Disabled {
		t.Fatalf("empty title must disable Done: %+v", doneBtn)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if upBtn, ok := tt.AccessByRole(ui.RoleButton, locales.CloudStartUploadCount("3")); !a.sig.cloudOpen.Peek() || !ok || upBtn.Disabled || tt.HasText("Track Three Draft") {
		t.Fatalf("Escape in track edit broke upload draft: open=%v upBtn=%+v", a.sig.cloudOpen.Peek(), upBtn)
	}

	// D-05 & D-11.1: Uploaded from Upload -> invalid Year disables Save -> Escape unwinds edit, delete confirm, Uploaded -> Upload.
	_ = tt.Click(locales.CloudUploadedButton())
	run(func() bool { tt.Frame(); return a.Store.Cloud != nil && a.Store.Cloud.Tracks != nil })
	_ = tt.Click(locales.CloudEdit())
	tt.Frame()
	typeCloudField(t, tt, 0, "Uploaded Renamed")
	typeCloudField(t, tt, 5, "202a")
	if saveBtn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionSave()); !ok || !saveBtn.Disabled {
		t.Fatalf("invalid Year must disable Save: %+v", saveBtn)
	} else {
		tt.ClickAt(saveBtn.Bounds.Center())
		tt.Frame()
		if patches.Load() != 0 {
			t.Fatal("disabled Save sent PATCH")
		}
	}
	tt.Key(0, ui.KeyEscape) // exit 14-field edit
	tt.Frame()
	_ = tt.Click(locales.ActionDelete())
	tt.Frame()
	tt.Key(0, ui.KeyEscape) // cancel inline delete confirm
	tt.Frame()
	if !a.sig.cloudOpen.Peek() || tt.HasText(locales.CloudConfirmDelete()) {
		t.Fatal("Escape failed to unwind edit/delete sub-views")
	}
	tt.Key(0, ui.KeyEscape) // Uploaded -> Upload draft
	run(func() bool {
		tt.Frame()
		return a.sig.cloudOpen.Peek() && tt.HasText("Custom Album") && !a.Store.Cloud.CheckingDuplicate
	})

	// Shrink 3 -> 1 carries album edits to single-file upload; invalid Year blocks Upload & ignores clicks; artist edit updates strip.
	for range 2 {
		_ = tt.Click(locales.ActionRemove())
		run(func() bool { tt.Frame(); return !a.Store.Cloud.CheckingDuplicate })
	}
	_ = tt.Click(locales.CloudEditMetadata())
	tt.Frame()
	typeCloudField(t, tt, 5, "70000")
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.CloudStartUpload()); !ok || !btn.Disabled {
		t.Fatalf("out-of-range Year must disable Upload: %+v", btn)
	} else {
		tt.ClickAt(btn.Bounds.Center())
		tt.Frame()
		if uploads.Load() != 0 {
			t.Fatal("disabled Upload with invalid Year submitted")
		}
	}
	typeCloudField(t, tt, 5, "2026")
	typeCloudField(t, tt, 1, "Live Strip Artist")
	if !tt.HasText("Live Strip Artist") {
		t.Fatal("single-file strip did not reflect edited Artist")
	}
	_ = tt.Click(locales.CloudStartUpload())
	run(func() bool { tt.Frame(); return !a.sig.cloudOpen.Peek() })
	if !strings.Contains(gotSingleMeta, `"album":"Custom Album"`) || !strings.Contains(gotSingleMeta, `"year":2026`) {
		t.Fatalf("shrink 2->1 lost album edits: %q", gotSingleMeta)
	}
	_ = tt.Focus(locales.CloudOpen())
	_ = tt.Click(locales.CloudOpen())
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.sig.cloudOpen.Peek() || !tt.Focused(locales.CloudOpen()) {
		t.Fatalf("root Escape did not close & restore focus: open=%v focused=%v", a.sig.cloudOpen.Peek(), tt.Focused(locales.CloudOpen()))
	}
}

func TestCloudTransferContractErrorsBusyAndSidebarSlot(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	mp1, mp2 := sampleTestMP3("One"), sampleTestMP3("Two")
	var tracksFail atomic.Bool
	tracksFail.Store(true)
	var transferStarts atomic.Int32
	a, run := demoOver(t, cloudRedesignRoutes(cloudRedesignAccounts(), map[string]http.HandlerFunc{
		"POST /api/v1/cloud-library/transfers/preview": func(w http.ResponseWriter, r *http.Request) {
			var req domain.CloudTransferRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			testkit.Reply(w, 200, domain.CloudTransferPreview{AccountID: req.AccountID, SourceStorefront: "us", TargetStorefront: "jp", Title: "US Album", Summary: domain.CloudTransferPreviewSummary{Total: 5, CatalogAdd: 5}})
		},
		"POST /api/v1/cloud-library/transfers":     func(w http.ResponseWriter, _ *http.Request) { transferStarts.Add(1); w.WriteHeader(409) },
		"POST /api/v1/cloud-library/uploads/check": cloudCheckClean,
		"POST /api/v1/cloud-library/uploads/file":  func(w http.ResponseWriter, _ *http.Request) { cloudFailJSON(w, "upload boom") },
		"PATCH /api/v1/cloud-library/tracks":       func(w http.ResponseWriter, _ *http.Request) { cloudFailJSON(w, "patch boom") },
		"GET /api/v1/cloud-library/tracks": func(w http.ResponseWriter, r *http.Request) {
			if tracksFail.Load() {
				cloudFailJSON(w, "tracks boom")
				return
			}
			testkit.Reply(w, 200, domain.CloudTracksResponse{AccountID: r.URL.Query().Get("account_id"), Tracks: []domain.CloudTrack{{CloudID: 1, Title: "Song A", Format: "m4a"}}})
		},
	}))
	var pendingScans []func(AudioSelection)
	a.ScanAudioPaths = func(_ []string, done func(AudioSelection)) { pendingScans = append(pendingScans, done) }
	a.PickAudioFiles = func(done func(AudioSelection)) {
		done(AudioSelection{Files: []PickedAudioFile{{Name: "02.mp3", Data: mp2, Size: int64(len(mp2))}}})
	}
	a.PickImageFile = func(done func(string, string, []byte, string)) { done("bad.webp", "image/webp", []byte("bad"), "") }
	a.Go(ScreenLibrary)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool { tt.Frame(); return len(a.Store.CloudAccounts()) == 2 })

	// D-04: pure-catalog transfer without SourceAccountID warns & disables CTA; clicking CTA is a no-op.
	a.openCloudTransfer(cloudTransferSource{URL: "https://music.apple.com/us/album/us-album/123", Title: "US Album", Storefront: "us", TrackCount: 5})
	run(func() bool { tt.Frame(); return a.Store.Cloud != nil && a.Store.Cloud.Preview != nil })
	if !tt.HasText(locales.CloudNoSourceAccount("US")) || tt.HasText(locales.CloudVerdictAllCatalog("5", "JP")) {
		t.Fatalf("missing source must warn, got: %q", tt.Texts())
	}
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.CloudAddToLibrary("JP")); !ok || !btn.Disabled {
		t.Fatalf("CTA must be disabled without source account: %+v", btn)
	} else {
		tt.ClickAt(btn.Bounds.Center())
		tt.Frame()
		if transferStarts.Load() != 0 || !a.sig.cloudOpen.Peek() {
			t.Fatal("disabled transfer CTA submitted or closed modal")
		}
	}

	// D-08 & D-09a: coverErr clears on Change; ActionErr clears on Clear/Cancel; TracksErr has Retry; overlapping scans stay busy.
	a.sig.cloudOpen.Set(false)
	tt.Frame()
	a.openCloudUploadFile("01.mp3", mp1)
	run(func() bool { tt.Frame(); return !a.Store.Cloud.CheckingDuplicate })
	_ = tt.Click(locales.CloudChangeCover())
	tt.Frame()
	_ = tt.Click(locales.CloudChangeFile())
	run(func() bool { tt.Frame(); return !a.Store.Cloud.CheckingDuplicate })
	if tt.HasText(locales.CloudInvalidCover()) {
		t.Fatal("stale coverErr persisted after Change")
	}
	_ = tt.Click(locales.CloudStartUpload())
	run(func() bool { tt.Frame(); return a.Store.Cloud.ActionErr != "" })
	a.applyUploadSelection(a.cloud.Upload, AudioSelection{Files: []PickedAudioFile{{Name: "01.mp3", Data: mp1, Size: int64(len(mp1))}}}, false)
	run(func() bool { tt.Frame(); return !a.Store.Cloud.CheckingDuplicate })
	_ = tt.Click(locales.CloudClearFiles())
	tt.Frame()
	if tt.HasText("upload boom") {
		t.Fatal("stale upload ActionErr persisted after Clear")
	}
	panel, _ := tt.AccessByRole(ui.RoleDialog, locales.CloudUploadTitle())
	tt.DropFiles(panel.Bounds.Center(), "/tmp/1.mp3")
	tt.DropFiles(panel.Bounds.Center(), "/tmp/2.mp3")
	tt.Frame()
	pendingScans[0](AudioSelection{Files: []PickedAudioFile{{Name: "01.mp3", Data: mp1, Size: int64(len(mp1))}}})
	tt.Frame()
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.CloudStartUpload()); !a.cloud.Upload.Scanning.Peek() || !ok || !btn.Disabled {
		t.Fatalf("Upload unlocked before 2nd concurrent scan finished: scanning=%v btn=%+v", a.cloud.Upload.Scanning.Peek(), btn)
	}
	pendingScans[1](AudioSelection{Files: []PickedAudioFile{{Name: "02.mp3", Data: mp2, Size: int64(len(mp2))}}})
	run(func() bool { tt.Frame(); return !a.cloud.Upload.Scanning.Peek() && !a.Store.Cloud.CheckingDuplicate })

	a.sig.cloudOpen.Set(false)
	tt.Frame()
	a.openCloudTracks()
	run(func() bool { tt.Frame(); return a.Store.Cloud != nil && a.Store.Cloud.TracksErr != "" })
	tracksFail.Store(false)
	if err := tt.Click(locales.ActionRetry()); err != nil {
		t.Fatalf("missing Retry on tracks error: %v", err)
	}
	run(func() bool { tt.Frame(); return a.Store.Cloud.Tracks != nil && tt.HasText("Song A") })
	_ = tt.Click(locales.CloudEdit())
	tt.Frame()
	typeCloudField(t, tt, 0, "Song A Edited")
	_ = tt.Click(locales.ActionSave())
	run(func() bool { tt.Frame(); return a.Store.Cloud.ActionErr != "" })
	_ = tt.Click(locales.ActionCancel())
	tt.Frame()
	if tt.HasText("patch boom") {
		t.Fatal("stale edit PATCH ActionErr leaked onto Uploaded list after Cancel")
	}

	// D-09b & D-10: cloudNowSlot 0 remakes on noop/progress/pending + visible on phone Library.
	a.sig.cloudOpen.Set(false)
	a.Store.CloudActivity.Active = []domain.CloudJobSummary{{ID: "j1", Kind: domain.CloudJobKindUploadFiles, AccountID: "acc-cn", Title: "Live Upload", Status: domain.CloudJobRunning, TotalItems: 4, CompletedItems: 1}}
	a.sig.revCloud.Set(a.sig.revCloud.Peek() + 1)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	remakes := len(tt.Remakes())
	a.sig.revCloud.Set(a.sig.revCloud.Peek() + 1)
	tt.Frame()
	a.Store.CloudActivity.Active[0].CompletedItems = 2
	a.Store.CloudActivity.Pending = map[string]bool{"job:j1": true}
	a.sig.revCloud.Set(a.sig.revCloud.Peek() + 1)
	tt.Frame()
	if len(tt.Remakes()) != remakes {
		t.Fatalf("cloudNowSlot remounted: %+v", tt.Remakes()[remakes:])
	}
	tt.Resize(390, 844)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("Live Upload") {
		t.Fatal("phone Library must surface active cloud job progress card")
	}
}

func TestCloudNarrowLayoutsAndLibraryHeaderAllLocales(t *testing.T) {
	// Not t.Parallel(): setTestLocale mutates process-wide MYGO_LOCALE.
	ui.TakeTurn(t)
	for _, lang := range []string{"en", "zh-Hans", "zh-Hant", "ja"} {
		setTestLocale(t, lang)
		a, run := demoOver(t, cloudRedesignRoutes(cloudRedesignAccounts(), map[string]http.HandlerFunc{
			"GET /api/v1/apple-library/albums": func(w http.ResponseWriter, _ *http.Request) {
				testkit.Reply(w, 200, map[string]any{"kind": "albums", "total": 1, "items": []any{map[string]any{"kind": "albums", "id": "l.1", "name": "Demo", "track_count": 3}}})
			},
			"GET /api/v1/cloud-library/tracks": func(w http.ResponseWriter, r *http.Request) {
				testkit.Reply(w, 200, domain.CloudTracksResponse{AccountID: r.URL.Query().Get("account_id"), Tracks: []domain.CloudTrack{{CloudID: 55, Title: "Sweet Escape", Format: "m4a"}}})
			},
		}))
		a.Go(ScreenLibrary)
		tt := stillTester(a.View, 1280, 800)
		tt.SetLocale(lang)
		run(func() bool {
			tt.Frame()
			return len(a.Store.CloudAccounts()) == 2 && len(a.Store.Library.Apple.Items) == 1
		})

		// D-06: Library header keeps Sync now unclipped across narrow tablet & desktop+sidebar widths.
		for _, tc := range []struct {
			w           float32
			openSidebar bool
		}{{700, false}, {640, false}, {820, true}} {
			tt.Resize(tc.w, 720)
			tt.Frame()
			if tc.openSidebar && !a.sidebarPushOpen() {
				if err := tt.Click(locales.SidebarShow()); err == nil {
					tt.Advance(300 * time.Millisecond)
					tt.Frame()
				}
			}
			if syncBtn, ok := tt.AccessByRole(ui.RoleButton, locales.LibrarySyncNowLabel()); !ok || syncBtn.Offscreen || syncBtn.Bounds.X+syncBtn.Bounds.W > tc.w-8 {
				t.Errorf("[%s w=%.0f side=%v] Sync now clipped: ok=%v off=%v bounds=%+v", lang, tc.w, tc.openSidebar, ok, syncBtn.Offscreen, syncBtn.Bounds)
			}
		}

		// D-07: cloudTargetRow keeps full label width on phone by stacking vertically.
		tt.Resize(1280, 800)
		a.openCloudUpload()
		tt.Frame()
		wantLbl := locales.CloudTarget()
		if lang == "en" {
			wantLbl = strings.ToUpper(wantLbl)
		}
		deskLbl, _ := tt.Find(wantLbl)
		tt.Resize(390, 844)
		tt.Frame()
		if phoneLbl, _ := tt.Find(wantLbl); phoneLbl.W < deskLbl.W-2 {
			t.Errorf("[%s 390x844] target account label crushed: %.1f -> %.1f", lang, deskLbl.W, phoneLbl.W)
		}

		// D-03: 14-field editor keeps Compilation clickable at 390 & 360 across all 4 locales.
		a.sig.cloudOpen.Set(false)
		tt.Frame()
		a.openCloudTracks()
		run(func() bool { tt.Frame(); return a.Store.Cloud != nil && a.Store.Cloud.Tracks != nil })
		_ = tt.Click(locales.CloudEdit())
		tt.Frame()
		for _, w := range []float32{390, 360} {
			a.cloud.Tracks.Meta.Compilation.Set(0)
			tt.Resize(w, 780)
			tt.Frame()
			edPanel, _ := tt.AccessByRole(ui.RoleDialog, locales.CloudUploadedTitle())
			tt.Scroll(edPanel.Bounds.Center(), 0, 500)
			tt.Frame()
			if err := tt.Click(locales.CloudYes()); err != nil || a.cloud.Tracks.Meta.Compilation.Peek() != 1 {
				t.Errorf("[%s w=%.0f] Compilation %q not clickable: err=%v val=%d", lang, w, locales.CloudYes(), err, a.cloud.Tracks.Meta.Compilation.Peek())
			}
		}
		if len(tt.Untracked()) > 0 || len(tt.OwnedWrites()) > 0 || len(tt.StaticEffects()) > 0 {
			t.Errorf("[%s] reactive diagnostics: untracked=%v owned=%v static=%v", lang, tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
		}
		tt.Close()
	}
}

func TestCloudSelectionRetainsEditsAcrossInvalidOrMixedSelections(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	d := cloudui.NewEmptyUploadDraft(nil)
	file := func(name, genre string) PickedAudioFile {
		f := PickedAudioFile{Name: name, Size: 1, SHA256Hex: name}
		f.Probed.Title = name
		f.Probed.Genre = genre
		return f
	}
	a.applyUploadSelection(d, AudioSelection{FolderName: "Original", Files: []PickedAudioFile{file("1", "Jazz"), file("2", "Jazz")}}, true)
	d.ArtworkData = []byte{1, 2, 3}
	d.MetaExpanded.Set(true)
	d.AlbumMeta.Peek().Genre.Set("")
	d.AlbumMeta.Peek().Artist.Set("Album artist")
	a.applyUploadSelection(d, AudioSelection{Files: []PickedAudioFile{{Name: "bad"}}}, true)
	if len(d.Items) != 2 || d.FolderName.Peek() != "Original" || len(d.ArtworkData) != 3 || !d.MetaExpanded.Peek() || d.ScanErr.Peek() == "" {
		t.Error("unusable replacement changed the existing selection")
	}
	// Mixed input also displays an empty genre. An intentional clear must
	// still reach the request, even if a later batch has no common genre.
	a.applyUploadSelection(d, AudioSelection{Files: []PickedAudioFile{file("3", "Pop")}}, false)
	meta := d.AlbumMeta.Peek().Override()
	if meta == nil || meta.Genre == nil || *meta.Genre != "" || meta.Artist == nil || *meta.Artist != "Album artist" {
		t.Fatalf("batch override after appending: %+v", meta)
	}
	// Replacing the selection with a valid file retires all earlier edits.
	a.applyUploadSelection(d, AudioSelection{Files: []PickedAudioFile{file("4", "Pop")}}, true)
	if len(d.Items) != 1 || d.AlbumMeta.Peek() != nil || len(d.ArtworkData) != 0 || d.Items[0].Meta.Genre.Peek() != "Pop" {
		t.Error("successful replacement retained previous batch metadata")
	}
}

func sampleCloudPNG(r, g, b uint8) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestCloudCoverAndWallpaperAsyncRacesAndModeSwitch(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	mp1, mp2 := sampleTestMP3("One"), sampleTestMP3("Two")
	pngA, pngB := sampleCloudPNG(200, 40, 40), sampleCloudPNG(40, 200, 40)

	var checkCalls atomic.Int32
	a, run := demoOver(t, cloudRedesignRoutes(cloudRedesignAccounts(), map[string]http.HandlerFunc{
		"POST /api/v1/cloud-library/uploads/check": func(w http.ResponseWriter, r *http.Request) {
			checkCalls.Add(1)
			cloudCheckClean(w, r)
		},
		"POST /api/v1/themes/assets": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, 201, themes.AssetMeta{AssetID: "asset-stale.png"})
		},
	}))

	var imgCbs []func(string, string, []byte, string)
	a.PickImageFile = func(done func(string, string, []byte, string)) { imgCbs = append(imgCbs, done) }
	var audioCbs []func(AudioSelection)
	a.PickAudioFiles = func(done func(AudioSelection)) { audioCbs = append(audioCbs, done) }
	a.Go(ScreenLibrary)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool { tt.Frame(); return len(a.Store.CloudAccounts()) == 2 })

	// 1. Stale async cover pick must not mutate a closed/reopened draft.
	a.openCloudUploadFile("01.mp3", mp1)
	run(func() bool { tt.Frame(); return !a.Store.Cloud.CheckingDuplicate })
	firstDraft := a.cloud.Upload
	_ = tt.Click(locales.CloudChangeCover())
	a.sig.cloudOpen.Set(false)
	tt.Frame()
	a.openCloudUploadFile("02.mp3", mp2)
	run(func() bool { tt.Frame(); return !a.Store.Cloud.CheckingDuplicate })
	imgCbs[0]("late.png", "image/png", pngA, "")
	tt.Frame()
	if len(firstDraft.ArtworkData) != 0 || len(a.cloud.Upload.ArtworkData) != 0 {
		t.Errorf("stale cover pick after reopen mutated draft: old=%d new=%d", len(firstDraft.ArtworkData), len(a.cloud.Upload.ArtworkData))
	}

	// 2. Overlapping cover picks: slower 1st pick must not overwrite newer 2nd pick.
	_ = tt.Click(locales.CloudChangeCover())
	_ = tt.Click(locales.CloudChangeCover())
	imgCbs[2]("second.png", "image/png", pngB, "")
	tt.Frame()
	wantArt := append([]byte(nil), a.cloud.Upload.ArtworkData...)
	imgCbs[1]("first.png", "image/png", pngA, "")
	tt.Frame()
	if !bytes.Equal(a.cloud.Upload.ArtworkData, wantArt) {
		t.Error("slower earlier cover pick overwrote newer cover")
	}

	// 3. Cover pick started before Clear/Change must not pollute emptied/replaced draft.
	_ = tt.Click(locales.CloudChangeCover())
	_ = tt.Click(locales.CloudChangeFile())
	audioCbs[0](AudioSelection{Files: []PickedAudioFile{{Name: "01.mp3", Data: mp1, Size: int64(len(mp1))}}})
	run(func() bool { tt.Frame(); return !a.Store.Cloud.CheckingDuplicate })
	imgCbs[3]("stale-after-change.png", "image/png", pngA, "")
	tt.Frame()
	if len(a.cloud.Upload.ArtworkData) != 0 {
		t.Error("stale cover pick before Change polluted replacement file")
	}

	// 4. Error visibility + clear on Upload -> Uploaded -> Back; async cover/audio pick ignored while in Uploaded mode.
	_ = tt.Click(locales.CloudChangeCover())
	imgCbs[4]("bad.webp", "image/webp", []byte("RIFFxxxxWEBP"), "")
	tt.Frame()
	if !tt.HasText(locales.CloudInvalidCover()) {
		t.Fatalf("cover error not visible in upload dialog: %q", tt.Texts())
	}
	_ = tt.Click(locales.CloudChangeCover())
	_ = tt.Click(locales.CloudAddMore())
	_ = tt.Click(locales.CloudUploadedButton())
	run(func() bool { tt.Frame(); return a.Store.Cloud != nil && a.Store.Cloud.Mode == store.CloudModeTracks })
	checksInTracks := checkCalls.Load()
	imgCbs[5]("while-tracks.png", "image/png", pngA, "")
	audioCbs[1](AudioSelection{Files: []PickedAudioFile{{Name: "02.mp3", Data: mp2, Size: int64(len(mp2))}}})
	tt.Frame()
	if len(a.cloud.Upload.ArtworkData) != 0 || len(a.cloud.Upload.Items) != 1 || checkCalls.Load() != checksInTracks {
		t.Errorf("async picker callbacks mutated upload draft while in Uploaded mode: art=%d items=%d checks=%d->%d",
			len(a.cloud.Upload.ArtworkData), len(a.cloud.Upload.Items), checksInTracks, checkCalls.Load())
	}
	_ = tt.Click(locales.ActionBack())
	run(func() bool {
		tt.Frame()
		return a.Store.Cloud != nil && a.Store.Cloud.Mode == store.CloudModeUpload && !a.Store.Cloud.CheckingDuplicate
	})
	if tt.HasText(locales.CloudInvalidCover()) {
		t.Error("stale coverErr persisted after returning from Uploaded tracks")
	}

	// 5. PickCoverImageFile takes precedence over PickImageFile when wired, and 0-byte selection surfaces CloudInvalidCover.
	var coverCb func(string, string, []byte, string)
	a.PickCoverImageFile = func(done func(string, string, []byte, string)) { coverCb = done }
	_ = tt.Click(locales.CloudChangeCover())
	if coverCb == nil {
		t.Fatal("Replace cover did not invoke PickCoverImageFile when wired")
	}
	coverCb("empty.png", "image/png", nil, "")
	tt.Frame()
	if !tt.HasText(locales.CloudInvalidCover()) {
		t.Fatalf("0-byte selected cover did not show CloudInvalidCover: %q", tt.Texts())
	}
	coverCb = nil
	_ = tt.Click(locales.CloudChangeCover())
	coverCb("ok.png", "image/png", pngA, "")
	tt.Frame()
	if tt.HasText(locales.CloudInvalidCover()) || len(a.cloud.Upload.ArtworkData) == 0 {
		t.Fatalf("valid PickCoverImageFile did not clear coverErr and apply artwork")
	}

	// 6. Wallpaper async pick discarded after closing/switching Theme Studio, while active draft upload succeeds.
	a.sig.cloudOpen.Set(false)
	tt.Frame()
	a.openThemeEditor(nil, true, a.uiCtx())
	a.chooseAndUploadWallpaper(a.uiCtx())
	a.closeThemeEditor()
	a.openThemeEditor(nil, true, a.uiCtx())
	imgCbs[len(imgCbs)-1]("late-wall.png", "image/png", pngA, "")
	tt.Frame()
	if a.themeEd.Uploading || (a.themeEd.Draft.Background != nil && a.themeEd.Draft.Background.AssetID != "") {
		t.Errorf("stale wallpaper pick mutated reopened theme draft: uploading=%v bg=%+v", a.themeEd.Uploading, a.themeEd.Draft.Background)
	}
	// Positive control: active Theme Studio draft still uploads WebP/PNG wallpapers via PickImageFile.
	a.chooseAndUploadWallpaper(a.uiCtx())
	imgCbs[len(imgCbs)-1]("active.webp", "image/webp", pngB, "")
	run(func() bool {
		tt.Frame()
		return !a.themeEd.Uploading && a.themeEd.Draft.Background != nil && a.themeEd.Draft.Background.AssetID == "asset-stale.png"
	})
}

func TestCloudTransferRechecksOptionsAndLocksDuringSubmit(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var mu sync.Mutex
	var previews []domain.CloudTransferRequest
	var submits []domain.CloudTransferRequest
	alacStarted, alacResponded := make(chan struct{}, 1), make(chan struct{}, 1)
	submitStarted := make(chan struct{}, 1)
	releaseAlacTemp := make(chan struct{})
	releaseSubmit := make(chan struct{})
	var failAacKeepOnce atomic.Bool
	failAacKeepOnce.Store(true)

	accounts := append(cloudRedesignAccounts(), client.Account{
		ID: "acc-us", Name: "us@example.com", Region: "us", Enabled: true, AppleLibrary: true, State: client.AccountActive,
	})
	a, run := demoOver(t, cloudRedesignRoutes(accounts, map[string]http.HandlerFunc{
		"POST /api/v1/cloud-library/transfers/preview": func(w http.ResponseWriter, r *http.Request) {
			var req domain.CloudTransferRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			mu.Lock()
			previews = append(previews, req)
			mu.Unlock()
			if req.Quality == domain.CloudQualityLosslessALAC && req.LocalCopy == domain.CloudLocalCopyTempOnly {
				alacStarted <- struct{}{}
				defer func() { alacResponded <- struct{}{} }()
				select {
				case <-releaseAlacTemp:
				case <-r.Context().Done():
					return
				}
			}
			if req.Quality == domain.CloudQualityStrictAAC && req.LocalCopy == domain.CloudLocalCopyKeepLocal && failAacKeepOnce.CompareAndSwap(true, false) {
				cloudFailJSON(w, "preview boom")
				return
			}
			sum := domain.CloudTransferPreviewSummary{Total: 2, Upload: 2}
			if req.Quality == domain.CloudQualityLosslessALAC && req.LocalCopy == domain.CloudLocalCopyKeepLocal {
				sum = domain.CloudTransferPreviewSummary{Total: 2, ReuseExisting: 2}
			}
			testkit.Reply(w, 200, domain.CloudTransferPreview{
				AccountID: req.AccountID, SourceAccountID: "acc-cn",
				SourceStorefront: "cn", TargetStorefront: "jp",
				Quality: req.Quality, LocalCopy: req.LocalCopy,
				Title: "CN Mix", Summary: sum,
			})
		},
		"POST /api/v1/cloud-library/transfers": func(w http.ResponseWriter, r *http.Request) {
			var req domain.CloudTransferRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			mu.Lock()
			submits = append(submits, req)
			mu.Unlock()
			submitStarted <- struct{}{}
			select {
			case <-releaseSubmit:
			case <-r.Context().Done():
				return
			}
			testkit.Reply(w, http.StatusAccepted, domain.CloudJobDetail{
				JobSummary: domain.CloudJobSummary{ID: "tr-1", Kind: domain.CloudJobKindTransfer, AccountID: req.AccountID, TargetStorefront: "jp", Title: "CN Mix", Status: domain.CloudJobRunning, TotalItems: 2},
			})
		},
	}))

	a.Go(ScreenLibrary)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool { tt.Frame(); return len(a.Store.CloudAccounts()) == 3 })

	src := cloudTransferSource{
		URL: "https://music.apple.com/cn/playlist/cn-mix/pl.u-1", Title: "CN Mix",
		Artist: "Curator", Storefront: "cn", SourceAccountID: "acc-cn", IsPlaylist: true, TrackCount: 2,
	}
	a.openCloudTransfer(src)
	run(func() bool {
		tt.Frame()
		return a.Store.Cloud != nil && a.Store.Cloud.Preview != nil && tt.HasText("ALAC")
	})
	a.cloud.Transfer.Playlist.Set("My JP Mix")
	tt.Frame()

	// Click ALAC (blocked preview) then immediately Keep (returns ReuseExisting:2).
	if err := tt.Click("ALAC"); err != nil {
		t.Fatalf("click ALAC: %v", err)
	}
	tt.Frame()
	if a.Store.Cloud == nil || !a.Store.Cloud.Checking {
		t.Fatal("changing quality failed to recheck transfer availability")
	}
	testkit.Await(t, alacStarted)
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.CloudStartTransfer()); !ok || !btn.Disabled {
		t.Fatalf("CTA must be disabled while ALAC re-preview is in flight: ok=%v btn=%+v", ok, btn)
	}
	if err := tt.Click(locales.CloudKeep()); err != nil {
		t.Fatalf("click Keep while checking (upload options must stay mounted): %v", err)
	}
	run(func() bool {
		tt.Frame()
		return a.Store.Cloud != nil && !a.Store.Cloud.Checking && a.Store.Cloud.Preview != nil && a.Store.Cloud.Preview.Summary.ReuseExisting == 2
	})
	// Release late ALAC+temp_only (Upload:2): must be ignored, verdict stays already-uploaded, AAC 256 stays clickable.
	close(releaseAlacTemp)
	testkit.Await(t, alacResponded)
	tt.Frame()
	if !tt.HasText(locales.CloudVerdictAlreadyUploaded("JP")) {
		t.Fatalf("stale ALAC/temp_only overwrote all-reuse verdict: %q", tt.Texts())
	}
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.CloudStartTransfer()); !ok || !btn.Disabled {
		t.Fatalf("CTA must stay disabled on all-reuse preview: ok=%v btn=%+v", ok, btn)
	}
	if !tt.HasText("AAC 256") {
		t.Fatalf("quality controls disappeared on all-reuse ALAC, trapping user: %q", tt.Texts())
	}

	// Switch back to AAC 256 -> fails once -> click Retry -> Retry must carry latest (strict_aac + keep_local).
	if err := tt.Click("AAC 256"); err != nil {
		t.Fatalf("switch back to AAC 256: %v", err)
	}
	run(func() bool {
		tt.Frame()
		return a.Store.Cloud != nil && a.Store.Cloud.PreviewErr != "" && tt.HasText(locales.ActionRetry())
	})
	if err := tt.Click(locales.ActionRetry()); err != nil {
		t.Fatalf("click Retry: %v", err)
	}
	run(func() bool {
		tt.Frame()
		return a.Store.Cloud != nil && !a.Store.Cloud.Checking && a.Store.Cloud.Preview != nil && a.Store.Cloud.Preview.Summary.Upload == 2
	})
	mu.Lock()
	lastPreview := previews[len(previews)-1]
	preCountBeforeSubmit := len(previews)
	mu.Unlock()
	if lastPreview.Quality != domain.CloudQualityStrictAAC || lastPreview.LocalCopy != domain.CloudLocalCopyKeepLocal {
		t.Fatalf("Retry sent stale options: %+v", lastPreview)
	}
	if got := a.cloud.Transfer.Playlist.Peek(); got != "My JP Mix" {
		t.Fatalf("playlist draft lost across option transitions: %q", got)
	}

	// Submit while blocked: duplicate click and ALAC toggle must be rejected; exact 1 submit with right target/options/draft.
	if err := tt.Click(locales.CloudDownloadAndUpload()); err != nil {
		t.Fatalf("click submit: %v", err)
	}
	tt.Frame()
	testkit.Await(t, submitStarted)
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.CloudStarting()); ok {
		tt.ClickAt(btn.Bounds.Center())
	}
	_ = tt.Click("ALAC")
	tt.Frame()
	if a.cloud.Transfer.Quality.Peek() != 0 {
		t.Fatalf("quality mutated during in-flight submit: %d", a.cloud.Transfer.Quality.Peek())
	}
	mu.Lock()
	preCountDuringSubmit := len(previews)
	subCountDuringSubmit := len(submits)
	mu.Unlock()
	if preCountDuringSubmit != preCountBeforeSubmit || subCountDuringSubmit != 1 {
		t.Fatalf("in-flight submit leaked preview/duplicate submit: previews %d->%d submits=%d", preCountBeforeSubmit, preCountDuringSubmit, subCountDuringSubmit)
	}
	close(releaseSubmit)
	run(func() bool { tt.Frame(); return !a.sig.cloudOpen.Peek() })
	mu.Lock()
	finalSub := submits[0]
	mu.Unlock()
	if finalSub.AccountID != "acc-jp" || finalSub.Quality != domain.CloudQualityStrictAAC || finalSub.LocalCopy != domain.CloudLocalCopyKeepLocal || finalSub.CreatePlaylistName != "My JP Mix" {
		t.Fatalf("submitted wrong transfer payload: %+v", finalSub)
	}

	// Remote / no eligible accounts: transfer unavailable & openCloudTransfer is a no-op.
	a.Store.Server.Accounts = nil
	a.SyncStore()
	tt.Frame()
	if a.cloudTransferAvailable(&store.AlbumPage{Hit: client.SearchHit{URL: src.URL}, From: store.PageSource{Account: "acc-cn"}}, nil) {
		t.Fatal("transfer must be unavailable with no accounts")
	}
	a.openCloudTransfer(src)
	if a.Store.Cloud != nil || a.sig.cloudOpen.Peek() {
		t.Fatal("openCloudTransfer opened with zero eligible accounts")
	}
}
