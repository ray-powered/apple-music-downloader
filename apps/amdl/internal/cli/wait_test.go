package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"amdl/internal/client"
	"amdl/internal/domain"
)

func detailJSON(status string, hooks string) string {
	return fmt.Sprintf(`{"job":{"id":"job_a","input":"x","type":"album","status":%q,"title":"IGOR","total_items":1,
		"completed_items":0,"skipped_items":0,"failed_items":0,"cancelled_items":0,"created_at":"2026-10-30T10:00:00Z","updated_at":"2026-10-30T10:01:00Z"},
		"items":[],"hooks":%s,"event_cursor":9}`, status, hooks)
}

const runningHook = `[{"name":"notify","status":"running"}]`

// detailServer answers the job's detail with the given status and hooks, and
// holds its event stream open the way the backend does while hooks run.
func detailServer(t *testing.T, status, hooks string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			w.Header().Set("Content-Type", "text/event-stream")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		fmt.Fprint(w, detailJSON(status, hooks))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestJobsWaitReturnsAtTheFinishWhileHooksRun(t *testing.T) {
	srv := detailServer(t, "completed", runningHook)
	r := run(t, srv, "", "jobs", "wait", "job_a", "--timeout", "30s")
	var got map[string]any
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &got) != nil || got["status"] != "completed" || got["hooks_running"] != true {
		t.Fatalf("got %+v", r)
	}
}

func TestJobsWaitWithoutTimeoutIsASingleLook(t *testing.T) {
	for _, timeout := range []string{"0", "0s", "-5s"} {
		done := run(t, detailServer(t, "completed", "[]"), "", "jobs", "wait", "job_a", "--timeout", timeout)
		var got map[string]any
		if done.code != 0 || json.Unmarshal([]byte(done.stdout), &got) != nil || got["status"] != "completed" {
			t.Errorf("--timeout %s on a finished job: %+v", timeout, done)
		}
		if _, ok := got["hooks_running"]; ok {
			t.Errorf("hooks_running present without hooks: %v", got)
		}
		busy := run(t, detailServer(t, "running", "[]"), "", "jobs", "wait", "job_a", "--timeout", timeout)
		var one map[string]any // a single job's timeout result is an object, not an array
		if busy.code != exitWaitTimeout || errorCode(t, busy.stderr) != "wait_timeout" ||
			json.Unmarshal([]byte(busy.stdout), &one) != nil || one["status"] != "running" {
			t.Errorf("--timeout %s on a running job: %+v", timeout, busy)
		}
	}
}

func TestJobsWatchTimeoutOnAFinishedJobIsNotAWaitTimeout(t *testing.T) {
	srv := detailServer(t, "failed", runningHook)
	r := run(t, srv, "", "jobs", "watch", "job_a", "--timeout", "40ms")
	if r.code != 0 || !strings.Contains(r.stdout, `"job_snapshot"`) || !strings.Contains(r.stdout, `"failed"`) {
		t.Fatalf("got %+v", r)
	}
}

func TestJobsWatchTimeoutOnARunningJob(t *testing.T) {
	srv := detailServer(t, "running", "[]")
	r := run(t, srv, "", "jobs", "watch", "job_a", "--timeout", "40ms")
	var one map[string]any
	if r.code != exitWaitTimeout || errorCode(t, r.stderr) != "wait_timeout" || json.Unmarshal([]byte(r.stdout), &one) != nil {
		t.Fatalf("got %+v", r)
	}
	// The feed without a job id ends normally when its --timeout runs out.
	if r := run(t, srv, "", "jobs", "watch", "--timeout", "40ms"); r.code != 0 || r.stderr != "" {
		t.Errorf("--timeout without a job id: %+v", r)
	}
}

func TestDownloadWaitTimeoutOfOneJobIsAnObject(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprint(w, `{"accepted":1,"rejected":0,"results":[{"input":"https://music.apple.com/us/album/x/1","job":{"id":"job_a","input":"x","type":"album","status":"running","total_items":1,
				"completed_items":0,"skipped_items":0,"failed_items":0,"cancelled_items":0,"created_at":"2026-10-30T10:00:00Z","updated_at":"2026-10-30T10:01:00Z"}}]}`)
			return
		}
		fmt.Fprint(w, detailJSON("running", "[]"))
	}))
	defer srv.Close()
	r := run(t, srv, "", "download", "https://music.apple.com/us/album/x/1", "--wait", "--timeout", "0s")
	var one map[string]any
	if r.code != exitWaitTimeout || json.Unmarshal([]byte(r.stdout), &one) != nil || one["id"] != "job_a" {
		t.Fatalf("got %+v", r)
	}
}

// A link read into records first has no job: --wait follows nothing and
// prints the submit answer, so the caller sees the pending status instead of
// null.
func TestDownloadWaitWithOnlyPendingLinksPrintsTheAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s: nothing to follow", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, `{"accepted":1,"rejected":0,"results":[{"url":"https://music.apple.com/us/artist/x/1","status":"pending"}]}`)
	}))
	defer srv.Close()
	r := run(t, srv, "", "download", "https://music.apple.com/us/artist/x/1", "--wait")
	var got domain.BatchSubmitResponse
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &got) != nil || len(got.Results) != 1 || got.Results[0].Status != domain.SubmitPending {
		t.Fatalf("got %+v", r)
	}
}

func TestFollowTTYRedrawsProgressOnStallTick(t *testing.T) {
	t.Parallel()
	synctest.Test(t, testFollowTTYRedrawsProgressOnStallTick)
}

func testFollowTTYRedrawsProgressOnStallTick(t *testing.T) {
	c, err := client.NewWith("http://backend.test", silentJobTransport{})
	if err != nil {
		t.Fatal(err)
	}
	var stderr syncBuffer
	const tickInterval = 15 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e := &env{ctx: ctx, c: c, ErrTTY: true, Stderr: &stderr}
	done := make(chan error, 1)
	go func() {
		_, err := e.follow(ctx, "job_a", false, watchOpts{progressTick: tickInterval})
		done <- err
	}()
	synctest.Wait()
	redraws := func() int { return strings.Count(stderr.String(), "\r\x1b[K") }
	if got := redraws(); got != 1 {
		t.Fatalf("initial redraws = %d, want 1", got)
	}
	for tick := 1; tick <= 2; tick++ {
		time.Sleep(tickInterval)
		synctest.Wait()
		if got := redraws(); got != tick+1 {
			t.Fatalf("redraws after tick %d = %d, want %d", tick, got, tick+1)
		}
	}
	cancel()
	<-done
}

// Keep the event stream open and silent until the follower cancels it.
type silentJobTransport struct{}

func (silentJobTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, "/events") {
		reader, writer := io.Pipe()
		context.AfterFunc(r.Context(), func() { writer.CloseWithError(r.Context().Err()) })
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader}, nil
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"job":{"id":"job_a","input":"x","type":"album","status":"running","title":"IGOR","total_items":1,"completed_items":0,"skipped_items":0,"failed_items":0,"cancelled_items":0,"created_at":"2026-10-30T10:00:00Z","updated_at":"2026-10-30T10:01:00Z"},"items":[{"id":"i1","index":1,"status":"downloading","progress":{"resolved":true,"download":0.5}}],"hooks":[],"event_cursor":9}`))}, nil
}

type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestDownloadSongWaitTracksPendingToCompletion(t *testing.T) {
	const songURL = "https://music.apple.com/us/song/idol/1680872726"
	var pendingPolls int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/downloads":
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, `{"accepted":1,"rejected":0,"results":[{"url":%q,"status":"pending","pending_id":7}]}`, songURL)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/pending/7":
			mu.Lock()
			pendingPolls++
			n := pendingPolls
			mu.Unlock()
			switch n {
			case 1:
				fmt.Fprint(w, `{"pending_id":7,"kind":"song","catalog_id":"1680872726","status":"resolving","updated_at":"2026-10-30T10:00:00Z"}`)
			case 2:
				fmt.Fprint(w, `{"pending_id":7,"kind":"song","catalog_id":"1680872726","status":"queued_for_picker","resource":{"kind":"album","id":"1680872700"},"updated_at":"2026-10-30T10:00:01Z"}`)
			default:
				fmt.Fprint(w, `{"pending_id":7,"kind":"song","catalog_id":"1680872726","status":"job_created","resource":{"kind":"album","id":"1680872700"},"job_ids":["job_a"],"updated_at":"2026-10-30T10:00:02Z"}`)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/downloads/job_a":
			fmt.Fprint(w, detailJSON("completed", "[]"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origPoll := pendingPoll
	pendingPoll = 5 * time.Millisecond
	defer func() { pendingPoll = origPoll }()

	r := run(t, srv, "", "download", songURL, "--wait", "--timeout", "5s")
	var got map[string]any
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &got) != nil || got["id"] != "job_a" || got["status"] != "completed" {
		t.Fatalf("download song --wait = %+v", r)
	}
}

func TestDownloadSongWaitReportsPendingResolveFailure(t *testing.T) {
	const songURL = "https://music.apple.com/us/song/missing/999"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/downloads":
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, `{"accepted":1,"rejected":0,"results":[{"url":%q,"status":"pending","pending_id":8}]}`, songURL)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/pending/8":
			fmt.Fprint(w, `{"pending_id":8,"kind":"song","catalog_id":"999","status":"failed","error":"song 999 not in storefront us","updated_at":"2026-10-30T10:00:00Z"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	r := run(t, srv, "", "download", songURL, "--wait", "--timeout", "5s")
	if r.code != exitJobFailed || errorCode(t, r.stderr) != "job_failed" || !strings.Contains(r.stderr, "not in storefront") {
		t.Fatalf("failed pending song = %+v", r)
	}
}

func TestDownloadSongWaitTimesOutWhileStillPending(t *testing.T) {
	const songURL = "https://music.apple.com/us/song/slow/111"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/downloads":
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, `{"accepted":1,"rejected":0,"results":[{"url":%q,"status":"pending","pending_id":9}]}`, songURL)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/pending/9":
			fmt.Fprint(w, `{"pending_id":9,"kind":"song","catalog_id":"111","status":"queued_for_picker","updated_at":"2026-10-30T10:00:00Z"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origPoll := pendingPoll
	pendingPoll = 5 * time.Millisecond
	defer func() { pendingPoll = origPoll }()

	r := run(t, srv, "", "download", songURL, "--wait", "--timeout", "40ms")
	if r.code != exitWaitTimeout || errorCode(t, r.stderr) != "wait_timeout" || !strings.Contains(r.stderr, "queued_for_picker") {
		t.Fatalf("timed out queued_for_picker song = %+v", r)
	}
}

func TestDownloadSongWaitRemovedAndServerErrorDoNotExitZero(t *testing.T) {
	const songURL = "https://music.apple.com/us/song/removed/222"
	const errURL = "https://music.apple.com/us/song/err/333"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/downloads":
			var req struct {
				URLs []string `json:"urls"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(http.StatusAccepted)
			pid := 21
			if len(req.URLs) > 0 && req.URLs[0] == errURL {
				pid = 22
			}
			fmt.Fprintf(w, `{"accepted":1,"rejected":0,"results":[{"url":%q,"status":"pending","pending_id":%d}]}`, req.URLs[0], pid)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/pending/21":
			fmt.Fprint(w, `{"pending_id":21,"status":"removed","updated_at":"2026-10-30T10:00:00Z"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/pending/22":
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":{"code":"store_error","message":"db locked"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rem := run(t, srv, "", "download", songURL, "--wait", "--timeout", "2s")
	if rem.code != exitJobFailed || errorCode(t, rem.stderr) != "job_failed" {
		t.Fatalf("removed pending = %+v, want exitJobFailed", rem)
	}

	errRes := run(t, srv, "", "download", errURL, "--wait", "--timeout", "2s")
	if errRes.code != exitInternal || errorCode(t, errRes.stderr) != "store_error" {
		t.Fatalf("server error during pending wait = %+v, want store_error exit 1", errRes)
	}
}

func TestDownloadSongWaitParentCancelExits130AndTimeoutZeroLooksOnce(t *testing.T) {
	const slowURL = "https://music.apple.com/us/song/slow/444"
	const doneURL = "https://music.apple.com/us/song/done/445"
	var slowPolls int
	var mu sync.Mutex
	pollHit := make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/downloads":
			var req struct {
				URLs []string `json:"urls"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(http.StatusAccepted)
			pid := 31
			if len(req.URLs) > 0 && req.URLs[0] == doneURL {
				pid = 32
			}
			fmt.Fprintf(w, `{"accepted":1,"rejected":0,"results":[{"url":%q,"status":"pending","pending_id":%d}]}`, req.URLs[0], pid)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/pending/31":
			mu.Lock()
			slowPolls++
			mu.Unlock()
			select {
			case pollHit <- struct{}{}:
			default:
			}
			fmt.Fprint(w, `{"pending_id":31,"status":"resolving","updated_at":"2026-10-30T10:00:00Z"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/pending/32":
			fmt.Fprint(w, `{"pending_id":32,"status":"job_created","job_ids":["job_a"],"updated_at":"2026-10-30T10:00:00Z"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/downloads/job_a":
			fmt.Fprint(w, detailJSON("completed", "[]"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origPoll := pendingPoll
	pendingPoll = 10 * time.Millisecond
	defer func() { pendingPoll = origPoll }()

	// 1. Parent context cancellation (SIGINT) during pending wait MUST exit 130, NOT wait_timeout (8).
	isolateHome(t)
	ctx, cancel := context.WithCancel(context.Background())
	var out, errBuf strings.Builder
	go func() {
		<-pollHit
		cancel()
	}()
	code := Run(ctx, []string{"--server", srv.URL, "download", slowURL, "--wait", "--timeout", "10s"}, IO{
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errBuf,
	})
	if code != exitInterrupted {
		t.Fatalf("cancelled pending wait exit = %d (stderr=%s), want %d", code, errBuf.String(), exitInterrupted)
	}

	// 2. --timeout 0 performs one snapshot check: already-resolved job exits 0, still-resolving exits 8.
	doneRes := run(t, srv, "", "download", doneURL, "--wait", "--timeout", "0")
	var got map[string]any
	if doneRes.code != 0 || json.Unmarshal([]byte(doneRes.stdout), &got) != nil || got["id"] != "job_a" {
		t.Fatalf("--timeout 0 settled pending = %+v", doneRes)
	}
	mu.Lock()
	slowPolls = 0
	mu.Unlock()
	stillRes := run(t, srv, "", "download", slowURL, "--wait", "--timeout", "0")
	mu.Lock()
	nPolls := slowPolls
	mu.Unlock()
	if stillRes.code != exitWaitTimeout || errorCode(t, stillRes.stderr) != "wait_timeout" || nPolls != 1 {
		t.Fatalf("--timeout 0 resolving pending = %+v (polls=%d), want wait_timeout with 1 snapshot poll", stillRes, nPolls)
	}
}

func TestDownloadWaitMixedBatchReportsEveryJobAndAnyFailure(t *testing.T) {
	const (
		albumURL = "https://music.apple.com/us/album/direct/100"
		songURL  = "https://music.apple.com/us/song/pending/201"
	)
	origPoll := pendingPoll
	pendingPoll = 5 * time.Millisecond
	defer func() { pendingPoll = origPoll }()

	for _, tc := range []struct {
		name     string
		direct   domain.JobStatus
		resolved domain.JobStatus // Empty when resolution fails before creating a job.
		wantExit int
	}{
		{"pending resolution failed", "completed", "", 7},
		{"pending job cancelled", "completed", "cancelled", 7},
		{"direct job failed", "failed", "completed", 7},
		{"both completed", "completed", "completed", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("POST /api/v1/downloads", func(w http.ResponseWriter, r *http.Request) {
				var req domain.DownloadRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Errorf("decode download request: %v", err)
				} else if len(req.URLs) != 2 || !slices.Contains(req.URLs, albumURL) || !slices.Contains(req.URLs, songURL) {
					t.Errorf("expected both links in the batch, got %v", req.URLs)
				}
				w.WriteHeader(http.StatusAccepted)
				fmt.Fprintf(w, `{"accepted":2,"rejected":0,"results":[
					{"url":%q,"status":"accepted","job":{"id":"job_direct","status":"queued"}},
					{"url":%q,"status":"pending","pending_id":71}
				]}`, albumURL, songURL)
			})
			var polled atomic.Bool
			mux.HandleFunc("GET /api/v1/library/pending/71", func(w http.ResponseWriter, r *http.Request) {
				switch {
				case !polled.Swap(true):
					fmt.Fprint(w, `{"pending_id":71,"status":"resolving"}`)
				case tc.resolved == "":
					fmt.Fprint(w, `{"pending_id":71,"status":"failed","error":"song 201 not in storefront us"}`)
				default:
					fmt.Fprint(w, `{"pending_id":71,"status":"job_created","job_ids":["job_resolved"]}`)
				}
			})
			mux.HandleFunc("GET /api/v1/downloads/job_direct", func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"job":{"id":"job_direct","status":%q}}`, tc.direct)
			})
			mux.HandleFunc("GET /api/v1/downloads/job_resolved", func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"job":{"id":"job_resolved","status":%q}}`, tc.resolved)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()

			r := run(t, srv, "", "download", albumURL, songURL, "--wait", "--timeout", "5s")
			if r.code != tc.wantExit {
				t.Fatalf("download --wait = %+v, want exit %d", r, tc.wantExit)
			}
			if tc.wantExit != 0 && errorCode(t, r.stderr) != "job_failed" {
				t.Fatalf("expected job_failed on stderr, got %s", r.stderr)
			}
			if tc.resolved == "" {
				var job domain.Job
				if err := json.Unmarshal([]byte(r.stdout), &job); err != nil || job.ID != "job_direct" || job.Status != domain.JobCompleted {
					t.Fatalf("expected the completed direct job on stdout, got %s", r.stdout)
				}
				return
			}
			var jobs []domain.Job
			if err := json.Unmarshal([]byte(r.stdout), &jobs); err != nil {
				t.Fatalf("decode job summaries: %v (%s)", err, r.stdout)
			}
			status := make(map[string]domain.JobStatus)
			for _, job := range jobs {
				status[job.ID] = job.Status
			}
			if len(jobs) != 2 || status["job_direct"] != tc.direct || status["job_resolved"] != tc.resolved {
				t.Fatalf("expected direct=%s and resolved=%s, got %s", tc.direct, tc.resolved, r.stdout)
			}
		})
	}
}

func TestDownloadWaitTimeoutPreservesKnownJobIDsAcrossMixedBatch(t *testing.T) {
	const (
		albumURL  = "https://music.apple.com/us/album/ready/100"
		songAURL  = "https://music.apple.com/us/song/fast/201"
		songBURL  = "https://music.apple.com/us/song/slow/202"
		artistURL = "https://music.apple.com/us/artist/band/300"
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/downloads":
			var req struct {
				URLs []string `json:"urls"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(http.StatusAccepted)
			var results []domain.SubmitResult
			for _, u := range req.URLs {
				switch u {
				case albumURL:
					results = append(results, domain.SubmitResult{
						URL:    u,
						Status: domain.SubmitAccepted,
						Job:    &domain.Job{ID: "job_direct", Input: u, Type: "album", Status: domain.JobQueued},
					})
				case songAURL:
					results = append(results, domain.SubmitResult{
						URL:       u,
						Status:    domain.SubmitPending,
						PendingID: 71,
					})
				case songBURL:
					results = append(results, domain.SubmitResult{
						URL:       u,
						Status:    domain.SubmitPending,
						PendingID: 72,
					})
				case artistURL:
					results = append(results, domain.SubmitResult{URL: u, Status: domain.SubmitPending, PendingID: 73})
				}
			}
			_ = json.NewEncoder(w).Encode(domain.BatchSubmitResponse{
				Accepted: len(results),
				Results:  results,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/pending/71":
			fmt.Fprint(w, `{"pending_id":71,"kind":"song","catalog_id":"201","status":"job_created","resource":{"kind":"album","id":"200"},"job_ids":["job_resolved"],"updated_at":"2026-10-30T10:00:01Z"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/pending/72":
			fmt.Fprint(w, `{"pending_id":72,"kind":"song","catalog_id":"202","status":"queued_for_picker","updated_at":"2026-10-30T10:00:01Z"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/pending/73":
			fmt.Fprint(w, `{"pending_id":73,"kind":"artist","catalog_id":"300","status":"queued_for_picker","job_ids":["job_first_album"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origPoll := pendingPoll
	pendingPoll = 5 * time.Millisecond
	defer func() { pendingPoll = origPoll }()

	// One artist can have a running album while another still waits for queue space.
	partial := run(t, srv, "", "download", artistURL, "--wait", "--timeout", "0")
	var out pendingTimeoutResponse
	if partial.code != exitWaitTimeout || json.Unmarshal([]byte(partial.stdout), &out) != nil ||
		len(out.JobIDs) != 1 || out.JobIDs[0] != "job_first_album" || len(out.Results) != 1 ||
		out.Results[0].Status != domain.SubmitPending || out.Results[0].JobID != out.JobIDs[0] {
		t.Fatalf("partially scheduled artist lost its job or pending state: %+v", partial)
	}

	// 1. Direct accepted job + still-pending song -> timeout keeps job_direct and exits 8.
	directAndPending := run(t, srv, "", "download", albumURL, songBURL, "--wait", "--timeout", "35ms")
	if directAndPending.code != exitWaitTimeout || errorCode(t, directAndPending.stderr) != "wait_timeout" {
		t.Fatalf("direct+pending timeout = %+v, want exitWaitTimeout", directAndPending)
	}
	var out1 map[string]any
	if err := json.Unmarshal([]byte(directAndPending.stdout), &out1); err != nil {
		t.Fatalf("invalid stdout JSON: %v (%s)", err, directAndPending.stdout)
	}
	if !strings.Contains(directAndPending.stdout, `"job_direct"`) {
		t.Fatalf("stdout lost known direct job ID: %s", directAndPending.stdout)
	}
	jobIDs1, _ := out1["job_ids"].([]any)
	if len(jobIDs1) != 1 || jobIDs1[0] != "job_direct" {
		t.Fatalf("stdout job_ids = %v, want [job_direct]", out1["job_ids"])
	}
	if !strings.Contains(errorHint(t, directAndPending.stderr), "job_direct") {
		t.Fatalf("stderr hint missing known job_direct: %s", directAndPending.stderr)
	}

	// 2. Two pending songs in BOTH orders: one resolves to job_resolved, the other times out in queued_for_picker.
	// Neither order may drop job_resolved!
	for _, pair := range [][]string{{songAURL, songBURL}, {songBURL, songAURL}} {
		r := run(t, srv, "", "download", pair[0], pair[1], "--wait", "--timeout", "35ms")
		if r.code != exitWaitTimeout || errorCode(t, r.stderr) != "wait_timeout" || !strings.Contains(r.stderr, "queued_for_picker") {
			t.Fatalf("mixed pending (%v) = %+v, want wait_timeout queued_for_picker", pair, r)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
			t.Fatalf("mixed pending (%v) invalid JSON: %v (%s)", pair, err, r.stdout)
		}
		jobIDs, _ := out["job_ids"].([]any)
		if len(jobIDs) != 1 || jobIDs[0] != "job_resolved" {
			t.Fatalf("mixed pending (%v) lost job_resolved in job_ids=%v (stdout=%s)", pair, out["job_ids"], r.stdout)
		}
		results, _ := out["results"].([]any)
		if len(results) != 2 {
			t.Fatalf("mixed pending (%v) results len=%d, want 2", pair, len(results))
		}
		var sawResolved, sawPending bool
		for _, rawItem := range results {
			item, _ := rawItem.(map[string]any)
			switch item["url"] {
			case songAURL:
				if item["job_id"] == "job_resolved" && item["status"] == "accepted" {
					sawResolved = true
				}
			case songBURL:
				if item["status"] == "pending" && item["pending_status"] == "queued_for_picker" {
					sawPending = true
				}
			}
		}
		if !sawResolved || !sawPending {
			t.Fatalf("mixed pending (%v) results did not preserve resolved+pending states: %s", pair, r.stdout)
		}
		if !strings.Contains(errorHint(t, r.stderr), "job_resolved") || !strings.Contains(errorHint(t, r.stderr), "pending get 72") {
			t.Fatalf("mixed pending (%v) hint = %q, want both pending 72 and job_resolved", pair, errorHint(t, r.stderr))
		}
	}
}

func TestDownloadArtistJobWaitTimeoutPreservesRemainingJobIDs(t *testing.T) {
	const artistURL = "https://music.apple.com/us/artist/multi/800"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/downloads":
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, `{"accepted":1,"rejected":0,"results":[{"url":%q,"status":"pending","pending_id":81}]}`, artistURL)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/pending/81":
			fmt.Fprint(w, `{"pending_id":81,"kind":"artist","catalog_id":"800","status":"job_created","job_ids":["job_a","job_b"],"updated_at":"2026-10-30T10:00:01Z"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/downloads/job_a":
			fmt.Fprint(w, detailJSON("running", "[]"))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/downloads/job_b":
			t.Error("timeout fetched another job after exhausting the wait budget")
			http.NotFound(w, r)
		case strings.HasSuffix(r.URL.Path, "/events"):
			w.Header().Set("Content-Type", "text/event-stream")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origPoll := pendingPoll
	pendingPoll = 5 * time.Millisecond
	defer func() { pendingPoll = origPoll }()

	for _, timeout := range []string{"0", "80ms"} {
		r := run(t, srv, "", "download", artistURL, "--wait", "--timeout", timeout)
		if r.code != exitWaitTimeout || errorCode(t, r.stderr) != "wait_timeout" {
			t.Fatalf("--timeout %s = %+v, want exitWaitTimeout", timeout, r)
		}
		var arr []map[string]any
		if err := json.Unmarshal([]byte(r.stdout), &arr); err != nil {
			t.Fatalf("--timeout %s stdout is not a JSON array: %v (%s)", timeout, err, r.stdout)
		}
		if len(arr) != 2 || arr[0]["id"] != "job_a" || arr[1]["id"] != "job_b" {
			t.Fatalf("--timeout %s stdout = %s, want both job_a and job_b", timeout, r.stdout)
		}
		if !strings.Contains(r.stderr, "job_a") || !strings.Contains(r.stderr, "job_b") {
			t.Fatalf("--timeout %s stderr = %s, want both job_a and job_b", timeout, r.stderr)
		}
	}
	watched := run(t, srv, "", "download", artistURL, "--watch", "--timeout", "80ms")
	if watched.code != exitWaitTimeout {
		t.Fatalf("--watch timeout = %+v", watched)
	}
	var ids []string
	for _, line := range strings.Split(strings.TrimSpace(watched.stdout), "\n") {
		var item struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			t.Fatalf("expected one object per line: %s (%v)", line, err)
		}
		if item.ID != "" {
			ids = append(ids, item.ID)
		}
	}
	if strings.Join(ids, ",") != "job_a,job_b" {
		t.Fatalf("missing job IDs in watch output: %s", watched.stdout)
	}

}
