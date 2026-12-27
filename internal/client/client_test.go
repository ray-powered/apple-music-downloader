package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"amdl/internal/api"
	"amdl/internal/api/openapitest"
	"amdl/internal/domain"
	"amdl/internal/playerrpc"
)

// contract is the backend's openapi.yaml. Every fake backend below runs behind
// contract.Middleware, so a fake response the real server could not send
// fails the test instead of letting client and server drift apart.
var contract = openapitest.MustLoad(api.OpenAPI)

// newTestClient returns a client of a fake backend served by h on a local
// listener, with short retry backoffs.
func newTestClient(t *testing.T, h http.Handler) *Client {
	t.Helper()
	srv := httptest.NewServer(contract.Middleware(t, h))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c.RetryMin, c.RetryMax = time.Millisecond, 5*time.Millisecond
	return c
}

// writeJSON answers like the backend: a JSON content type, then the body.
func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// encodeJSON answers v as JSON like the backend.
func encodeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

// pipeListener is a net.Listener over in-memory pipes. Inside a synctest
// bubble a goroutine blocked on a pipe is durably blocked, which a real
// socket is not, so the bubble's clock can jump over the server's waits.
type pipeListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), done: make(chan struct{})}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error   { l.once.Do(func() { close(l.done) }); return nil }
func (l *pipeListener) Addr() net.Addr { return pipeAddr{} }

func (l *pipeListener) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.done:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }

func TestWithTimeoutOutwaitsTheHeaderBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// A login to a wrapper amdl runs answers only after the guest has
		// rebooted, long after the usual header bound.
		const reboot = 2 * headerTimeoutForTest
		ln := newPipeListener()
		srv := &http.Server{Handler: contract.Middleware(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(reboot):
			case <-r.Context().Done(): // the client gave up
				return
			}
			writeJSON(w, http.StatusOK, `{"status":"logged_in"}`)
		}))}
		go func() { _ = srv.Serve(ln) }()
		defer srv.Close()

		defer func(d time.Duration) { headerTimeout = d }(headerTimeout)
		headerTimeout = headerTimeoutForTest
		c, err := New("http://amdl.test")
		if err != nil {
			t.Fatal(err)
		}
		transport := c.api.Transport.(*http.Transport)
		transport.DialContext = ln.DialContext
		defer transport.CloseIdleConnections()

		start := time.Now()
		if _, err := c.Call(t.Context(), http.MethodPost, "/api/v1/wrapper/login", nil, nil); err == nil {
			t.Fatal("the default client waited past its header bound")
		}
		if waited := time.Since(start); waited != headerTimeoutForTest {
			t.Errorf("the default client gave up after %v, want its header bound %v", waited, headerTimeoutForTest)
		}
		raw, err := c.WithTimeout(time.Hour).Call(t.Context(), http.MethodPost, "/api/v1/wrapper/login", nil, nil)
		if err != nil || !strings.Contains(string(raw), "logged_in") {
			t.Fatalf("WithTimeout call = %s, %v", raw, err)
		}
		if _, err := c.Call(t.Context(), http.MethodPost, "/api/v1/wrapper/login", nil, nil); err == nil {
			t.Fatal("WithTimeout changed the original client's bound")
		}
	})
}

// headerTimeoutForTest stands in for the 20 s header bound; in the synctest
// bubble it costs no wall time.
const headerTimeoutForTest = 20 * time.Second

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNewWithSendsThroughItsTransport(t *testing.T) {
	t.Parallel()
	var paths []string
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.Host+r.URL.Path)
		rec := httptest.NewRecorder()
		fmt.Fprint(rec, `{"status":"ok"}`)
		return rec.Result(), nil
	})
	c, err := NewWith("demo", rt)
	if err != nil {
		t.Fatal(err)
	}
	// WithTimeout keeps a transport that is not an *http.Transport.
	for _, c := range []*Client{c, c.WithTimeout(time.Minute)} {
		if h, err := c.Health(context.Background()); err != nil || h.Status != "ok" {
			t.Fatalf("health = %+v, %v", h, err)
		}
	}
	if strings.Join(paths, " ") != "demo/api/v1/health demo/api/v1/health" {
		t.Errorf("requests %q", paths)
	}
}

func TestPlayerRPCRejectsMismatchedRepliesWithoutFallback(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`{"lines":[]}`, `{"method":"streams","result":[]}`, `{"method":"lyrics","result":null}`} {
		calls := 0
		c, err := NewWith("demo", roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			defer r.Body.Close()
			rec := httptest.NewRecorder()
			_, _ = rec.WriteString(body)
			return rec.Result(), nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Player().Lyrics(t.Context(), playerrpc.LyricsRequest{SongID: "123", Language: "ja"}); err == nil || calls != 1 {
			t.Errorf("reply %s: got %v after %d calls, want failure without fallback", body, err, calls)
		}
	}
}

func TestNewTransportBrowserUsesFetchContract(t *testing.T) {
	t.Parallel()
	browser := newTransport("js")
	if browser.DialContext != nil || browser.DialTLSContext != nil {
		t.Fatalf("js/wasm transport set custom dialer (breaks net/http Fetch API fallback): DialContext=%v DialTLSContext=%v",
			browser.DialContext != nil, browser.DialTLSContext != nil)
	}
	// WithTimeout clones *http.Transport and must keep dialers nil.
	c := newClient("http://localhost:18930", browser).WithTimeout(time.Minute)
	cloned := c.api.Transport.(*http.Transport)
	if cloned.DialContext != nil || cloned.DialTLSContext != nil {
		t.Fatal("WithTimeout introduced a custom dialer on the js/wasm transport")
	}

	native := newTransport("linux")
	if native.DialContext == nil {
		t.Fatal("non-js transport lost its direct DialContext")
	}
	if native.Proxy != nil {
		t.Fatal("non-js transport unexpectedly consulted a proxy")
	}
}

func TestNormalizeBase(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"192.168.3.5:18570":            "http://192.168.3.5:18570",
		" http://nas.local:18570/ ":    "http://nas.local:18570",
		"https://amdl.example/console": "https://amdl.example",
	} {
		got, err := NormalizeBase(in)
		if err != nil || got != want {
			t.Errorf("NormalizeBase(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "ftp://nas", "http://"} {
		if _, err := NormalizeBase(in); err == nil {
			t.Errorf("NormalizeBase(%q) succeeded", in)
		}
	}
	for in, want := range map[string]string{
		"https://amdl.example/amdl/":    "https://amdl.example/amdl",
		"https://amdl.example/amdl":     "https://amdl.example/amdl",
		"http://192.168.1.10:18080/":    "http://192.168.1.10:18080",
		"https://amdl.example/a/b/?x=1": "https://amdl.example/a/b",
	} {
		got, err := NormalizeBaseWithPath(in)
		if err != nil || got != want {
			t.Errorf("NormalizeBaseWithPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestSubmitReturnsBatchOnRejection(t *testing.T) {
	t.Parallel()
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		fmt.Fprint(w, `{"error":{"code":"no_urls_accepted","message":"no URL was accepted",
			"details":{"accepted":0,"rejected":1,"results":[{"url":"x","status":"invalid",
			"error":{"code":"invalid_url","message":"bad"}}]}}}`)
	}))
	res, err := c.Submit(context.Background(), []string{"x"}, nil)
	if ErrorCode(err) != "no_urls_accepted" {
		t.Fatalf("err = %v", err)
	}
	if res.Rejected != 1 || len(res.Results) != 1 || res.Results[0].Error.Code != "invalid_url" {
		t.Fatalf("batch = %+v", res)
	}
}

func TestSubmitWithSendsTheArtistsInclude(t *testing.T) {
	t.Parallel()
	var got map[string]any
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, `{"accepted":1,"rejected":0,"results":[]}`)
	}))
	if _, err := c.SubmitWith(context.Background(), []string{"x"}, nil, SubmitOptions{Include: "singles"}); err != nil {
		t.Fatalf("err = %v", err)
	}
	if got["include"] != "singles" {
		t.Fatalf("body = %v, want include singles", got)
	}
}

func TestStreamParsesEventsAndResumes(t *testing.T) {
	t.Parallel()
	var gotCursor string
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCursor = r.URL.Query().Get("cursor")
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": keepalive\n\nid: 7\nevent: item_progress\ndata: {\"a\":\ndata: 1}\n\nid: 8\r\ndata: x\r\n\r\n")
	}))
	var events []Event
	opened := false
	res, err := c.Stream(context.Background(), "/s", "6", func() { opened = true }, func(e Event) { events = append(events, e) })
	if err != nil || !opened {
		t.Fatalf("err %v, opened %v", err, opened)
	}
	if gotCursor != "6" {
		t.Errorf("cursor = %q", gotCursor)
	}
	want := []Event{{ID: "7", Name: "item_progress", Data: "{\"a\":\n1}"}, {ID: "8", Data: "x"}}
	if fmt.Sprint(events) != fmt.Sprint(want) || res.LastID != "8" || res.Events != 2 {
		t.Fatalf("events %q, result %+v", events, res)
	}
}

func TestStreamWatchdog(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select { // a half-open connection: nothing ever arrives
		case <-release:
		case <-r.Context().Done():
		}
	}))
	c.Watchdog = 20 * time.Millisecond
	_, err := c.Stream(context.Background(), "/s", "", nil, func(Event) {})
	if !errors.Is(err, ErrWatchdog) {
		t.Fatalf("err = %v, want ErrWatchdog", err)
	}
}

// feedServer serves a snapshot and then one feed connection per element of
// conns; each connection writes its messages and closes. Its list's cursor is
// the newest event it sent, from 10, until it replaces its database after
// the replaceAfter-th connection: then it lists no jobs at cursor 0.
type feedServer struct {
	mu           sync.Mutex
	conns        [][]domain.DownloadFeedMessage
	cursors      []string
	newest       int64
	replaceAfter int
	served       int
}

func (s *feedServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.URL.Path {
	case "/api/v1/downloads":
		l := DownloadList{Downloads: []domain.Job{{ID: "a", Type: "song", Status: domain.JobRunning}}, EventCursor: max(s.newest, 10)}
		if s.replaceAfter > 0 && s.served >= s.replaceAfter {
			l = DownloadList{Downloads: []domain.Job{}, EventCursor: s.newest}
		}
		encodeJSON(w, l)
	case "/api/v1/downloads/events":
		s.cursors = append(s.cursors, r.URL.Query().Get("cursor"))
		if len(s.conns) == 0 {
			writeJSON(w, http.StatusBadRequest, `{"error":{"code":"invalid_request","message":"cursor is past the newest event"}}`)
			return
		}
		msgs := s.conns[0]
		s.conns = s.conns[1:]
		w.Header().Set("Content-Type", "text/event-stream")
		for _, m := range msgs {
			raw, _ := json.Marshal(m)
			fmt.Fprintf(w, "id: %d\ndata: %s\n\n", m.EventID, raw)
			s.newest = max(s.newest, m.EventID)
		}
		if s.served++; s.served == s.replaceAfter {
			s.newest = 0
		}
	}
}

func TestFollowFeedResumesFromLastEvent(t *testing.T) {
	t.Parallel()
	srv := &feedServer{conns: [][]domain.DownloadFeedMessage{
		{{Type: "download_upserted", EventID: 11, Job: &domain.Job{ID: "a", Type: "song", Status: domain.JobCompleted}}},
		{{Type: "download_deleted", EventID: 12, JobID: "a"}},
	}}
	c := newTestClient(t, srv)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got []string
	snapshots := 0
	resets := 0
	c.FollowFeed(ctx, FeedHandlers{
		CursorReset: func() { resets++ },
		Snapshot: func(DownloadList) {
			snapshots++
			if snapshots == 2 { // the 400 that ends the script asks for a new snapshot
				cancel()
			}
		},
		Message: func(m domain.DownloadFeedMessage) { got = append(got, fmt.Sprintf("%s@%d", m.Type, m.EventID)) },
	})
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if resets != 0 {
		t.Errorf("CursorReset calls on same-DB 400 retry = %d, want 0", resets)
	}
	if want := "[download_upserted@11 download_deleted@12]"; fmt.Sprint(got) != want {
		t.Errorf("messages %v, want %s", got, want)
	}
	// 10 from the snapshot, then each reconnect resumes after the last
	// message delivered; the rejected third cursor forces a new snapshot.
	if want := "[10 11 12]"; fmt.Sprint(srv.cursors[:3]) != want {
		t.Errorf("cursors %v, want %s", srv.cursors, want)
	}
}

// A backend whose newest event is older than the feed's cursor, as one whose
// database was replaced while the stream was down, is followed from a new
// snapshot: its events would reach a stream resumed at the old cursor only
// once they passed it.
func TestFollowFeedStartsOverWhenTheBackendHasFewerEvents(t *testing.T) {
	t.Parallel()
	srv := &feedServer{replaceAfter: 1, conns: [][]domain.DownloadFeedMessage{
		{{Type: "download_upserted", EventID: 11, Job: &domain.Job{ID: "a", Type: "song", Status: domain.JobCompleted}}},
		{{Type: "download_upserted", EventID: 1, Job: &domain.Job{ID: "b", Type: "song", Status: domain.JobQueued}}},
	}}
	c := newTestClient(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var lists []int
	resets := 0
	c.FollowFeed(ctx, FeedHandlers{
		CursorReset: func() { resets++ },
		Snapshot:    func(l DownloadList) { lists = append(lists, len(l.Downloads)) },
		Message: func(m domain.DownloadFeedMessage) {
			if m.EventID == 1 {
				cancel()
			}
		},
	})
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if resets != 1 {
		t.Errorf("CursorReset calls = %d, want 1", resets)
	}
	if want := "[1 0]"; fmt.Sprint(lists) != want {
		t.Errorf("snapshots of %v jobs, want %s", lists, want)
	}
	if want := "[10 0]"; fmt.Sprint(srv.cursors) != want {
		t.Errorf("cursors %v, want %s", srv.cursors, want)
	}
}

func TestFollowFeedFallsBackToSnapshotWhenBrokenStreamMissesEvents(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	downloadsCalls := 0
	streamCalls := 0
	srv := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/v1/downloads":
			downloadsCalls++
			limit := r.URL.Query().Get("limit")
			if limit == "1" {
				// Newer events landed while the SSE stream dropped.
				encodeJSON(w, DownloadList{EventCursor: 15, Downloads: []domain.Job{}})
				return
			}
			if downloadsCalls == 1 {
				encodeJSON(w, DownloadList{
					EventCursor:  10,
					StatusCounts: domain.JobStatusCounts{Queued: 1, Total: 1},
					Downloads:    []domain.Job{{ID: "j1", Type: "song", Status: domain.JobQueued}},
				})
				return
			}
			encodeJSON(w, DownloadList{
				EventCursor:  15,
				StatusCounts: domain.JobStatusCounts{Completed: 1, Total: 1},
				Downloads:    []domain.Job{{ID: "j1", Type: "song", Status: domain.JobCompleted}},
			})
		case "/api/v1/downloads/events":
			streamCalls++
			// Simulate proxy cutting the SSE stream with HTTP 200 EOF and zero events.
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
		}
	})
	c := newTestClient(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var statuses []domain.JobStatus
	c.FollowFeed(ctx, FeedHandlers{
		Snapshot: func(l DownloadList) {
			if len(l.Downloads) > 0 {
				statuses = append(statuses, l.Downloads[0].Status)
				if l.Downloads[0].Status == domain.JobCompleted {
					cancel()
				}
			}
		},
	})
	if want := "[queued completed]"; fmt.Sprint(statuses) != want {
		t.Fatalf("snapshot statuses = %v, want %s (streamCalls=%d)", statuses, want, streamCalls)
	}
}

func TestFollowJobConfirmsTerminalAfter204(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	details := 0
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/events"):
			if r.URL.Query().Get("cursor") == "3" {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, `id: 4`+"\nevent: item_progress\n"+`data: {"id":4,"item_id":"i1","type":"item_progress","payload":{"id":"i1","status":"downloading","progress":{"download":0.5}}}`+"\n\n")
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			details++
			status := domain.JobRunning
			if details > 1 {
				status = domain.JobCompleted
			}
			encodeJSON(w, DownloadDetail{Job: domain.Job{ID: "j", Type: "song", Status: status}, Items: []domain.JobItem{}, Hooks: []domain.HookState{}, EventCursor: 3})
		}
	}))
	var events []domain.Event
	err := c.FollowJob(context.Background(), "j", JobHandlers{Event: func(e domain.Event) { events = append(events, e) }})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].ItemID != "i1" {
		t.Fatalf("events = %+v", events)
	}
	var item domain.JobItem
	if err := json.Unmarshal(events[0].Payload, &item); err != nil || item.Progress.Download != 0.5 {
		t.Fatalf("payload item %+v, %v", item, err)
	}
	if details != 2 {
		t.Errorf("read the detail %d times, want 2 (start, then to confirm the end)", details)
	}
}

// While a hook runs the backend keeps the stream open after the job is done.
func TestFollowJobStopsAtTerminalWithoutWaitingForHooks(t *testing.T) {
	t.Parallel()
	var details atomic.Int32
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `id: 4`+"\nevent: job_finished\n"+`data: {"id":4,"job_id":"j","type":"job_finished"}`+"\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		status := domain.JobRunning
		hooks := []domain.HookState{}
		if details.Add(1) > 1 {
			status = domain.JobCompleted
			hooks = []domain.HookState{{Name: "notify", Status: "running"}}
		}
		encodeJSON(w, DownloadDetail{Job: domain.Job{ID: "j", Type: "song", Status: status}, Items: []domain.JobItem{}, Hooks: hooks, EventCursor: 3})
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var last DownloadDetail
	err := c.FollowJob(ctx, "j", JobHandlers{StopAtTerminal: true, Detail: func(d DownloadDetail) { last = d }})
	if err != nil {
		t.Fatal(err)
	}
	if last.Job.Status != domain.JobCompleted || !last.HooksRunning() {
		t.Errorf("last detail = %+v, want a completed job whose hook runs", last)
	}
}

func TestFollowJobGone(t *testing.T) {
	t.Parallel()
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, `{"error":{"code":"job_not_found","message":"no such job"}}`)
	}))
	if err := c.FollowJob(context.Background(), "x", JobHandlers{}); !errors.Is(err, ErrJobGone) {
		t.Fatalf("err = %v", err)
	}
}

// Regression: when FollowJob connects before PlanRun inserts a job's tracks,
// resolved_input arrives over SSE with no item payloads. FollowJob must
// refetch GET /downloads/{id} so clients receive the complete item list instead
// of staying stuck on only the active lookahead subset, while ignoring older
// replayed resolved_input events under FromStart.
func TestFollowJobRefetchesSnapshotOnResolvedInput(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	details := 0
	var streamCursors []string
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/events") {
			cur := r.URL.Query().Get("cursor")
			streamCursors = append(streamCursors, cur)
			w.Header().Set("Content-Type", "text/event-stream")
			switch cur {
			case "0":
				// Replay an older resolved_input at cursor <= detailCursor (2) which must
				// not trigger a refetch, then emit a live resolved_input (id 3) and keep open.
				fmt.Fprint(w, "id: 1\nevent: resolved_input\ndata: {\"id\":1,\"job_id\":\"j\",\"type\":\"resolved_input\"}\n\n")
				fmt.Fprint(w, "id: 3\nevent: resolved_input\ndata: {\"id\":3,\"job_id\":\"j\",\"type\":\"resolved_input\",\"payload\":{\"id\":\"j\",\"status\":\"running\",\"total_items\":3}}\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			case "3":
				// After refetch, emit a terminal finish event and end.
				fmt.Fprint(w, "id: 4\nevent: job_finished\ndata: {\"id\":4,\"job_id\":\"j\",\"type\":\"job_finished\"}\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			default:
				w.WriteHeader(http.StatusNoContent)
			}
			return
		}
		details++
		switch details {
		case 1:
			encodeJSON(w, DownloadDetail{
				Job:         domain.Job{ID: "j", Type: "album", Status: domain.JobRunning},
				Items:       []domain.JobItem{},
				Hooks:       []domain.HookState{},
				EventCursor: 2,
			})
		case 2:
			encodeJSON(w, DownloadDetail{
				Job: domain.Job{ID: "j", Type: "album", Status: domain.JobRunning, TotalItems: 3},
				Items: []domain.JobItem{
					{ID: "i1", Index: 1, Status: domain.ItemQueued},
					{ID: "i2", Index: 2, Status: domain.ItemQueued},
					{ID: "i3", Index: 3, Status: domain.ItemQueued},
				},
				Hooks:       []domain.HookState{},
				EventCursor: 3,
			})
		default:
			encodeJSON(w, DownloadDetail{
				Job: domain.Job{ID: "j", Type: "album", Status: domain.JobCompleted, TotalItems: 3, CompletedItems: 3},
				Items: []domain.JobItem{
					{ID: "i1", Index: 1, Status: domain.ItemCompleted},
					{ID: "i2", Index: 2, Status: domain.ItemCompleted},
					{ID: "i3", Index: 3, Status: domain.ItemCompleted},
				},
				Hooks:       []domain.HookState{},
				EventCursor: 4,
			})
		}
	}))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var itemCounts []int
	err := c.FollowJob(ctx, "j", JobHandlers{
		FromStart:      true,
		StopAtTerminal: true,
		Detail:         func(d DownloadDetail) { itemCounts = append(itemCounts, len(d.Items)) },
	})
	if err != nil {
		t.Fatalf("FollowJob: %v", err)
	}
	if want := "[0 3 3]"; fmt.Sprint(itemCounts) != want {
		t.Fatalf("detail item counts = %v, want %s", itemCounts, want)
	}
	if want := "[0 3]"; fmt.Sprint(streamCursors) != want {
		t.Fatalf("stream cursors = %v, want %s", streamCursors, want)
	}
}

func TestExportAndImportConfig(t *testing.T) {
	t.Parallel()
	const payload = "{\n  \"schema\": 1,\n  \"config\": {\n    \"download\": {\n      \"lossless_format\": \"flac\"\n    }\n  }\n}\n"
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/config/export":
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="amdl-config.json"`)
			_, _ = w.Write([]byte(payload))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/config/import":
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if string(raw) != payload {
				t.Fatalf("import body = %q, want verbatim payload", string(raw))
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(ConfigImportResult{
				Config:            map[string]any{"download": map[string]any{"lossless_format": "flac"}},
				Persisted:         true,
				PendingRestart:    []string{},
				AppliedKeys:       []string{"download.lossless_format"},
				SkippedLockedKeys: []string{"catalog.language"},
			})
		default:
			http.NotFound(w, r)
		}
	}))

	ctx := context.Background()
	raw, filename, err := c.ExportConfig(ctx)
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}
	if filename != "amdl-config.json" || string(raw) != payload {
		t.Fatalf("ExportConfig = (%q, %q)", filename, string(raw))
	}

	res, err := c.ImportConfig(ctx, raw)
	if err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	if !res.Persisted || len(res.AppliedKeys) != 1 || res.AppliedKeys[0] != "download.lossless_format" ||
		len(res.SkippedLockedKeys) != 1 || res.SkippedLockedKeys[0] != "catalog.language" {
		t.Fatalf("ImportConfig result = %+v", res)
	}
}

func TestDoRawDecodeResponseError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("%s %s Accept = %q, want application/json", r.Method, r.URL.Path, got)
		}
		switch r.URL.Path {
		case "/api/v1/system":
			w.WriteHeader(http.StatusOK)
		case "/api/v1/cloud-library/uploads/file":
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data;") {
				t.Errorf("upload Content-Type = %q, want multipart/form-data", r.Header.Get("Content-Type"))
			}
			w.WriteHeader(http.StatusAccepted)
		default:
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("{not-json"))
	}))
	t.Cleanup(srv.Close)

	c, err := New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if _, err := c.System(ctx); err == nil || !strings.HasPrefix(err.Error(), "GET /api/v1/system: decode response: ") {
		t.Fatalf("System decode err = %v, want GET /api/v1/system: decode response: ...", err)
	}
	if _, err := c.UploadCloudLibraryFile(ctx, "acct", "song.flac", strings.NewReader("audio")); err == nil ||
		!strings.HasPrefix(err.Error(), "POST /api/v1/cloud-library/uploads/file: decode response: ") {
		t.Fatalf("UploadCloudLibraryFile decode err = %v, want POST /api/v1/cloud-library/uploads/file: decode response: ...", err)
	}
}

func TestFollowJobKeepsReadingAfterRejectedHookItem(t *testing.T) {
	t.Parallel()
	var details atomic.Int32
	seen := make(chan struct{})
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "id: 2\nevent: hook_notice\ndata: "+`{"id":2,"item_id":"foreign","type":"hook_notice","message":"rejected"}`+"\n\n")
			w.(http.Flusher).Flush()
			// Deliver the terminal event in a separate network read.
			select {
			case <-seen:
			case <-r.Context().Done():
				return
			}
			fmt.Fprint(w, "id: 3\nevent: hook_succeeded\ndata: "+`{"id":3,"type":"hook_succeeded","message":"done"}`+"\n\n")
			return
		}
		d := DownloadDetail{Job: domain.Job{ID: "j", Type: "song", Status: domain.JobCompleted}, Items: []domain.JobItem{}, Hooks: []domain.HookState{}, EventCursor: 3}
		if details.Add(1) == 1 {
			d.EventCursor = 1
			d.Hooks = []domain.HookState{{Name: "test", Status: "running"}}
		}
		encodeJSON(w, d)
	}))
	var messages []string
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := c.FollowJob(ctx, "j", JobHandlers{Event: func(e domain.Event) {
		if e.Type == domain.EventHookNotice {
			close(seen)
		}
		messages = append(messages, e.Message)
	}})
	if err != nil || fmt.Sprint(messages) != "[rejected done]" {
		t.Fatalf("hook messages %v, err %v", messages, err)
	}
}

func TestHealthRejectsEmpty503AndNonAMDLJSON(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		status  int
		body    string
		wantErr bool
		wantSt  string
	}{
		{name: "proxy-503-no-status", status: http.StatusServiceUnavailable, body: `{"error":"service unavailable"}`, wantErr: true},
		{name: "non-amdl-200-ok", status: http.StatusOK, body: `{"ok":true}`, wantErr: true},
		{name: "degraded-amdl-503", status: http.StatusServiceUnavailable, body: `{"status":"degraded","database_error":"busy"}`, wantErr: false, wantSt: "degraded"},
		{name: "healthy-amdl-200", status: http.StatusOK, body: `{"status":"ok"}`, wantErr: false, wantSt: "ok"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c, err := New(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			h, err := c.Health(context.Background())
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Health() = (%+v, nil), want error", h)
				}
				return
			}
			if err != nil || h.Status != tc.wantSt {
				t.Fatalf("Health() = (%+v, %v), want status %q", h, err, tc.wantSt)
			}
		})
	}
}

func TestFollowFeed4xxBackoffPreventsSnapshotSpinLoop(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound, http.StatusGone} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				// A missing endpoint backs off immediately. An expired cursor
				// allows one immediate re-snapshot before the same backoff.
				want := []time.Duration{0, 30 * time.Millisecond, 80 * time.Millisecond}
				if status != http.StatusNotFound {
					want = append([]time.Duration{0}, want...)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
				defer cancel()
				start := time.Now()
				var attempts atomic.Int32
				ln := newPipeListener()
				srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/api/v1/downloads" {
						writeJSON(w, http.StatusOK, `{}`)
						return
					}
					n := int(attempts.Add(1))
					if n > len(want) {
						// A spin loop would keep the virtual clock from advancing.
						cancel()
					} else if elapsed := time.Since(start); elapsed != want[n-1] {
						t.Errorf("attempt %d at %v, want %v", n, elapsed, want[n-1])
					}
					w.WriteHeader(status)
				})}
				go func() { _ = srv.Serve(ln) }()
				defer srv.Close()
				tr := &http.Transport{DialContext: ln.DialContext}
				defer tr.CloseIdleConnections()
				c := newClient("http://amdl.test", tr)
				c.RetryMin, c.RetryMax = 30*time.Millisecond, 50*time.Millisecond
				c.FollowFeed(ctx, FeedHandlers{})
				if got := int(attempts.Load()); got != len(want) {
					t.Fatalf("status=%d attempts=%d in 120ms, want %d", status, got, len(want))
				}
			})
		})
	}
}

func TestFollowFeedSingleEmptyEOFResumesFromCursorBeforeSnapshotFallback(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"message_only", "with_snapshot"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			var mu sync.Mutex
			var cursors []string
			fullReads := 0
			head := int64(10)
			jobs := make([]domain.Job, 202)
			for i := range jobs {
				jobs[i] = domain.Job{ID: fmt.Sprintf("job-%d", i+1), Type: "album", Status: domain.JobCompleted}
			}
			c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch r.URL.Path {
				case "/api/v1/downloads":
					limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
					if err != nil || (limit != 1 && limit != 200) {
						t.Errorf("unexpected downloads query %s", r.URL.RawQuery)
						cancel()
						return
					}
					if limit == 200 {
						fullReads++
					}
					encodeJSON(w, DownloadList{
						EventCursor: head, Limit: limit, Total: len(jobs), Downloads: jobs[:limit],
						StatusCounts: domain.JobStatusCounts{Completed: len(jobs), Total: len(jobs)},
					})
				case "/api/v1/downloads/events":
					cur := r.URL.Query().Get("cursor")
					cursors = append(cursors, cur)
					w.Header().Set("Content-Type", "text/event-stream")
					w.WriteHeader(http.StatusOK)
					if len(cursors) == 1 {
						// Delete beyond the first page during the empty EOF. Both the
						// head probe and any recovery snapshot now see cursor 11.
						jobs = jobs[:201]
						head = 11
						return
					}
					if cur != "10" || len(cursors) > 2 {
						cancel() // No replay from the new head. Fail without waiting for a timeout.
						return
					}
					fmt.Fprint(w, `id: 11
event: download_deleted
data: {"event_id":11,"type":"download_deleted","job_id":"job-202","status_counts":{"completed":201,"total":201}}

`)
				}
			}))

			var got []domain.DownloadFeedMessage
			h := FeedHandlers{Message: func(m domain.DownloadFeedMessage) {
				got = append(got, m)
				cancel()
			}}
			snapshots := 0
			if mode == "with_snapshot" {
				h.Snapshot = func(l DownloadList) {
					snapshots++
					if l.EventCursor != 10 || len(l.Downloads) != 200 || l.Total != 202 ||
						l.StatusCounts != (domain.JobStatusCounts{Completed: 202, Total: 202}) {
						t.Errorf("snapshot cursor=%d jobs=%d/%d counts=%+v, want cursor 10 and 200 of 202 completed",
							l.EventCursor, len(l.Downloads), l.Total, l.StatusCounts)
					}
					if slices.ContainsFunc(l.Downloads, func(j domain.Job) bool { return j.ID == "job-202" }) {
						t.Error("deleted job was inside the snapshot window")
					}
				}
			}
			c.FollowFeed(ctx, h)

			if h.Snapshot != nil && snapshots != 1 {
				t.Errorf("snapshot callbacks = %d, want 1", snapshots)
			}
			if len(got) != 1 || got[0].Type != "download_deleted" || got[0].EventID != 11 || got[0].JobID != "job-202" ||
				got[0].StatusCounts != (domain.JobStatusCounts{Completed: 201, Total: 201}) {
				t.Errorf("messages = %+v, want deletion of job-202 at 11 with 201 completed", got)
			}
			mu.Lock()
			defer mu.Unlock()
			if fullReads != 1 || !slices.Equal(cursors, []string{"10", "10"}) {
				t.Errorf("full reads=%d cursors=%v, want one snapshot and [10 10]", fullReads, cursors)
			}
		})
	}
}
