package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/georgejieh/da-yu/internal/learning"
	"github.com/georgejieh/da-yu/internal/reviewapp"
)

type fakeBackend struct {
	requests []reviewapp.ReviewRequest
	runs     []*reviewapp.Run
	doctors  int
	setups   func(context.Context) reviewapp.SetupSession
	discuss  func(context.Context, reviewapp.DiscussionRequest) reviewapp.DiscussionResult
	// ignored holds the keys ignored, with their reasons.
	ignored map[string]string
	// learnings are the learnings kept; full refuses another.
	learnings []learning.Learning
	full      bool
}

func (f *fakeBackend) Home(context.Context) reviewapp.Home {
	choice := &reviewapp.ReviewChoice{Auto: reviewapp.KindBranch, Summary: "the commits on feature since its merge base with main", Reason: "Chosen because HEAD has commits since its merge base with main.", Kinds: []reviewapp.KindChoice{
		{Kind: reviewapp.KindBranch, Available: true},
		{Kind: reviewapp.KindLastCommit, Reason: "HEAD is the first commit in this repository."},
		{Kind: reviewapp.KindCommits, Available: true},
	}}
	return reviewapp.Home{Title: "calc", Ready: true, Rows: []reviewapp.Row{}, History: []reviewapp.Record{}, Choice: choice}
}

func (f *fakeBackend) StartReview(_ context.Context, request reviewapp.ReviewRequest) *reviewapp.Run {
	f.requests = append(f.requests, request)
	run := reviewapp.NewRun(func() {})
	f.runs = append(f.runs, run)
	return run
}

func (f *fakeBackend) Source(_ context.Context, commit, path string) ([]string, error) {
	if path != "calc.go" {
		return nil, errors.New("the file is not in that commit")
	}
	return []string{"package calc"}, nil
}

func (f *fakeBackend) Discuss(ctx context.Context, request reviewapp.DiscussionRequest) reviewapp.DiscussionResult {
	return f.discuss(ctx, request)
}

func (f *fakeBackend) Brief(_ context.Context, recordID, finding string) (string, error) {
	if recordID != testRecord {
		return "", errors.New("no saved review " + recordID)
	}
	return "# brief of " + finding, nil
}

// testFinding is the one tracked finding the fake backend knows.
// testFinding is the key of a tracked finding, and testBaseSideFinding the
// key a review gave a finding on removed lines.
const (
	testFinding         = "F-3f9a2c71b0d4"
	testBaseSideFinding = "F-0b1c2d3e4f50"
)

func (f *fakeBackend) Ignore(_ context.Context, request reviewapp.IgnoreRequest) error {
	switch request.Key {
	case testBaseSideFinding:
		return reviewapp.ErrBaseSideFinding
	case testFinding:
	default:
		return reviewapp.ErrUnknownFinding
	}
	if f.ignored == nil {
		f.ignored = map[string]string{}
	}
	f.ignored[request.Key] = request.Reason
	return nil
}

func (f *fakeBackend) Reopen(_ context.Context, key string) error {
	if _, ok := f.ignored[key]; !ok {
		if key == testFinding {
			return reviewapp.ErrNotIgnored
		}
		return reviewapp.ErrUnknownFinding
	}
	delete(f.ignored, key)
	return nil
}

// testLearning is the ID the fake backend gives a learning.
const testLearning = "L-1a2b3c4d"

func (f *fakeBackend) SaveLearning(_ context.Context, request reviewapp.LearningRequest) (learning.Learning, error) {
	if f.full {
		return learning.Learning{}, learning.ErrFull
	}
	value := learning.Learning{ID: testLearning, Text: request.Text, Paths: request.Paths, CreatedAt: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC), Enabled: true}
	f.learnings = append(f.learnings, value)
	return value, nil
}

func (f *fakeBackend) Learnings(context.Context) ([]learning.Learning, error) {
	return f.learnings, nil
}

func (f *fakeBackend) ChangeLearning(_ context.Context, id, command string) error {
	index := learning.Find(f.learnings, id)
	if index < 0 {
		return learning.ErrUnknown
	}
	if command == "remove" {
		f.learnings = append(f.learnings[:index], f.learnings[index+1:]...)
		return nil
	}
	f.learnings[index].Enabled = command == "enable"
	return nil
}

func (f *fakeBackend) OpenSetup(ctx context.Context) reviewapp.SetupSession {
	return f.setups(ctx)
}

func (f *fakeBackend) Doctor(context.Context) []reviewapp.Section {
	f.doctors++
	return []reviewapp.Section{{Title: "Install", Rows: []reviewapp.Row{}}}
}

var testFiles = fstest.MapFS{
	"index.html":          {Data: []byte("<!doctype html><title>Da Yu</title>")},
	"favicon.svg":         {Data: []byte("<svg/>")},
	"assets/index-abc.js": {Data: []byte("console.log(1)")},
}

func newTestServer(t *testing.T) (*Server, *fakeBackend, string) {
	t.Helper()
	backend := &fakeBackend{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	server, address, err := Listen(ctx, backend, 0, testFiles)
	if err != nil {
		t.Fatal(err)
	}
	server.listener.Close()
	if !strings.HasPrefix(address, "http://127.0.0.1:") || !strings.Contains(address, "/#token="+server.token) || len(server.token) != 64 {
		t.Fatalf("address %q", address)
	}
	return server, backend, server.token
}

func do(t *testing.T, server *Server, method, path, token, body string, edit func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, "http://"+server.host+path, strings.NewReader(body))
	request.Host = server.host
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if edit != nil {
		edit(request)
	}
	recorder := httptest.NewRecorder()
	server.ServeHTTP(lockedWriter{recorder, t, server}, request)
	return recorder
}

// lockedWriter fails its test when an answer is written under the server's
// lock, where a client that does not read it would stop the server.
type lockedWriter struct {
	*httptest.ResponseRecorder
	t      *testing.T
	server *Server
}

func (w lockedWriter) Write(b []byte) (int, error) {
	free := make(chan struct{})
	go func() {
		w.server.mu.Lock()
		defer w.server.mu.Unlock()
		close(free)
	}()
	select {
	case <-free:
	case <-time.After(time.Second):
		w.t.Error("an answer is written under the server's lock")
	}
	return w.ResponseRecorder.Write(b)
}

func TestRequestsNeedTheTokenAndTheLoopbackHost(t *testing.T) {
	server, _, token := newTestServer(t)
	if got := do(t, server, http.MethodGet, "/api/home", "", "", nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("without a token: %d", got.Code)
	}
	if got := do(t, server, http.MethodGet, "/api/home", strings.Repeat("0", 64), "", nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("with a wrong token: %d", got.Code)
	}
	rebound := do(t, server, http.MethodGet, "/api/home", token, "", func(r *http.Request) { r.Host = "attacker.example:" + strings.Split(server.host, ":")[1] })
	if rebound.Code != http.StatusMisdirectedRequest {
		t.Fatalf("another host name: %d", rebound.Code)
	}
	home := do(t, server, http.MethodGet, "/api/home", token, "", nil)
	if home.Code != http.StatusOK || !strings.Contains(home.Body.String(), `"title":"calc"`) || home.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("home: %d %s", home.Code, home.Body.String())
	}
	if csp := home.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("csp %q", csp)
	}
}

func TestAReviewStartsFromTheUIsOwnPageOnly(t *testing.T) {
	server, backend, token := newTestServer(t)
	foreign := do(t, server, http.MethodPost, "/api/reviews", token, `{"checks":"run"}`, func(r *http.Request) { r.Header.Set("Origin", "https://attacker.example") })
	if foreign.Code != http.StatusUnauthorized || len(backend.requests) != 0 {
		t.Fatalf("a request from another origin: %d", foreign.Code)
	}
	for _, body := range []string{`{"checks":"always"}`, `{"checks":"run","extra":1}`, `not json`} {
		if got := do(t, server, http.MethodPost, "/api/reviews", token, body, nil); got.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", body, got.Code)
		}
	}
	started := do(t, server, http.MethodPost, "/api/reviews", token, `{"checks":"run","model_checks":true}`, func(r *http.Request) { r.Header.Set("Origin", "http://"+server.host) })
	var created struct{ ID string }
	if started.Code != http.StatusCreated || json.Unmarshal(started.Body.Bytes(), &created) != nil || len(created.ID) != 16 || backend.requests[0] != (reviewapp.ReviewRequest{Checks: "run", ModelChecks: true}) {
		t.Fatalf("start: %d %s %+v", started.Code, started.Body.String(), backend.requests)
	}
	if again := do(t, server, http.MethodPost, "/api/reviews", token, `{}`, nil); again.Code != http.StatusConflict {
		t.Fatalf("a second review while one runs: %d", again.Code)
	}
	if current := do(t, server, http.MethodGet, "/api/reviews/current", token, "", nil); !strings.Contains(current.Body.String(), created.ID) {
		t.Fatalf("current: %s", current.Body.String())
	}
	backend.runs[0].Finish(reviewapp.Result{Code: 0})
	if next := do(t, server, http.MethodPost, "/api/reviews", token, `{}`, nil); next.Code != http.StatusCreated {
		t.Fatalf("a review after the first finished: %d", next.Code)
	}
}

func TestAReviewRequestCarriesItsKind(t *testing.T) {
	server, backend, token := newTestServer(t)
	if got := do(t, server, http.MethodPost, "/api/reviews", token, `{"kind":"everything"}`, nil); got.Code != http.StatusBadRequest || len(backend.requests) != 0 {
		t.Fatalf("an unknown kind: %d", got.Code)
	}
	bodies := []string{`{"kind":"branch"}`, `{"kind":"last_commit","checks":"skip"}`, `{"kind":"commits","base":"main","head":"feature"}`, `{"kind":"uncommitted"}`, `{"kind":"since_last"}`}
	want := []reviewapp.ReviewRequest{{Kind: reviewapp.KindBranch}, {Kind: reviewapp.KindLastCommit, Checks: "skip"}, {Kind: reviewapp.KindCommits, Base: "main", Head: "feature"}, {Kind: reviewapp.KindUncommitted}, {Kind: reviewapp.KindSinceLast}}
	for index, body := range bodies {
		if got := do(t, server, http.MethodPost, "/api/reviews", token, body, nil); got.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", body, got.Code, got.Body.String())
		}
		backend.runs[index].Finish(reviewapp.Result{})
	}
	for index := range want {
		if backend.requests[index] != want[index] {
			t.Fatalf("request %d: %+v, want %+v", index, backend.requests[index], want[index])
		}
	}
}

const testRecord = "20261127T091200Z-222222222222"

func TestABriefIsServedAsMarkdownForSavedReviewsOnly(t *testing.T) {
	server, _, token := newTestServer(t)
	path := "/api/brief?record=" + testRecord
	if got := do(t, server, http.MethodGet, path, "", "", nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("without a token: %d", got.Code)
	}
	whole := do(t, server, http.MethodGet, path, token, "", nil)
	if whole.Code != http.StatusOK || whole.Body.String() != "# brief of " || whole.Header().Get("Content-Type") != "text/markdown; charset=utf-8" || whole.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("whole review: %d %q %v", whole.Code, whole.Body.String(), whole.Header())
	}
	if one := do(t, server, http.MethodGet, path+"&finding=F-3f9a2c71b0d4", token, "", nil); one.Code != http.StatusOK || one.Body.String() != "# brief of F-3f9a2c71b0d4" {
		t.Fatalf("one finding: %d %q", one.Code, one.Body.String())
	}
	for _, bad := range []string{"/api/brief", "/api/brief?record=../x", "/api/brief?record=r1", path + "&finding=" + strings.Repeat("a", maxFindingBytes+1)} {
		if got := do(t, server, http.MethodGet, bad, token, "", nil); got.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, got.Code)
		}
	}
	if got := do(t, server, http.MethodGet, "/api/brief?record=20261127T091200Z-aaaaaaaaaaaa", token, "", nil); got.Code != http.StatusNotFound || !strings.Contains(got.Body.String(), "no saved review") {
		t.Fatalf("an unknown review: %d %s", got.Code, got.Body.String())
	}
	if got := do(t, server, http.MethodPost, path, token, "", nil); got.Code != http.StatusNotFound {
		t.Fatalf("a POST: %d", got.Code)
	}
}

// Ignoring and reopening a finding take the token and the UI's own page,
// a bounded body with a key and a one-line reason, and POST only.
func TestAFindingIsIgnoredAndReopenedFromTheUIsOwnPageOnly(t *testing.T) {
	server, backend, token := newTestServer(t)
	ignore := `{"key":"` + testFinding + `","reason":"test fixture"}`
	if got := do(t, server, http.MethodPost, "/api/findings/ignore", "", ignore, nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("without a token: %d", got.Code)
	}
	foreign := do(t, server, http.MethodPost, "/api/findings/ignore", token, ignore, func(r *http.Request) { r.Header.Set("Origin", "https://attacker.example") })
	if foreign.Code != http.StatusUnauthorized || len(backend.ignored) != 0 {
		t.Fatalf("a request from another origin: %d", foreign.Code)
	}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		for _, path := range []string{"/api/findings/ignore", "/api/findings/reopen"} {
			if got := do(t, server, method, path, token, ignore, nil); got.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s %s: %d", method, path, got.Code)
			}
		}
	}
	for _, body := range []string{
		`not json`,
		`{"key":"` + testFinding + `"}`,
		`{"key":"` + testFinding + `","reason":"   "}`,
		`{"key":"` + testFinding + `","reason":"a\u0007bell"}`,
		`{"key":"` + testFinding + `","reason":"` + strings.Repeat("a", reviewapp.MaxIgnoreReasonBytes+1) + `"}`,
		`{"key":"F-3F9A2C71B0D4","reason":"test fixture"}`,
		`{"key":"../findings","reason":"test fixture"}`,
		`{"key":"` + testFinding + `","reason":"test fixture","extra":1}`,
		`{"key":"` + testFinding + `","reason":"` + strings.Repeat(" ", maxIgnoreRequestBytes) + `a"}`,
	} {
		if got := do(t, server, http.MethodPost, "/api/findings/ignore", token, body, nil); got.Code != http.StatusBadRequest {
			t.Fatalf("%.80s: %d %s", body, got.Code, got.Body.String())
		}
	}
	if got := do(t, server, http.MethodPost, "/api/findings/reopen", token, ignore, nil); got.Code != http.StatusBadRequest {
		t.Fatalf("a reopen with a reason: %d", got.Code)
	}
	if len(backend.ignored) != 0 {
		t.Fatalf("a bad request reached the backend: %v", backend.ignored)
	}
	if got := do(t, server, http.MethodPost, "/api/findings/ignore", token, `{"key":"F-000000000000","reason":"test fixture"}`, nil); got.Code != http.StatusNotFound || !strings.Contains(got.Body.String(), "no tracked finding") {
		t.Fatalf("an unknown key: %d %s", got.Code, got.Body.String())
	}
	if got := do(t, server, http.MethodPost, "/api/findings/ignore", token, `{"key":"`+testBaseSideFinding+`","reason":"test fixture"}`, nil); got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "removed lines") {
		t.Fatalf("a finding on removed lines: %d %s", got.Code, got.Body.String())
	}
	reopen := `{"key":"` + testFinding + `"}`
	if got := do(t, server, http.MethodPost, "/api/findings/reopen", token, reopen, nil); got.Code != http.StatusConflict {
		t.Fatalf("reopening a finding that is not ignored: %d", got.Code)
	}
	ignored := do(t, server, http.MethodPost, "/api/findings/ignore", token, ignore, func(r *http.Request) { r.Header.Set("Origin", "http://"+server.host) })
	if ignored.Code != http.StatusOK || backend.ignored[testFinding] != "test fixture" {
		t.Fatalf("ignore: %d %s %v", ignored.Code, ignored.Body.String(), backend.ignored)
	}
	if got := do(t, server, http.MethodPost, "/api/findings/reopen", token, reopen, nil); got.Code != http.StatusOK || len(backend.ignored) != 0 {
		t.Fatalf("reopen: %d %v", got.Code, backend.ignored)
	}
}

// Adding a learning takes the token and the UI's own page, a bounded body
// with a saved review, a finding, a text and valid globs, and POST only.
func TestALearningIsAddedFromTheUIsOwnPageOnly(t *testing.T) {
	server, backend, token := newTestServer(t)
	add := `{"record_id":"` + testRecord + `","finding":"f1","text":"Prefer early returns.","paths":["calc/*.go"]}`
	if got := do(t, server, http.MethodPost, "/api/learnings/add", "", add, nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("without a token: %d", got.Code)
	}
	foreign := do(t, server, http.MethodPost, "/api/learnings/add", token, add, func(r *http.Request) { r.Header.Set("Origin", "https://attacker.example") })
	if foreign.Code != http.StatusUnauthorized || len(backend.learnings) != 0 {
		t.Fatalf("a request from another origin: %d", foreign.Code)
	}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		if got := do(t, server, method, "/api/learnings/add", token, add, nil); got.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: %d", method, got.Code)
		}
	}
	for _, body := range []string{
		`not json`,
		`{"record_id":"` + testRecord + `","finding":"f1","paths":[]}`,
		`{"record_id":"` + testRecord + `","finding":"f1","text":"   ","paths":[]}`,
		`{"record_id":"` + testRecord + `","finding":"f1","text":"a\u0007bell","paths":[]}`,
		`{"record_id":"` + testRecord + `","finding":"f1","text":"` + strings.Repeat("a", learning.MaxTextBytes+1) + `","paths":[]}`,
		`{"record_id":"` + testRecord + `","finding":"f1","text":"x","paths":["../calc.go"]}`,
		`{"record_id":"r1","finding":"f1","text":"x","paths":[]}`,
		`{"record_id":"` + testRecord + `","finding":"","text":"x","paths":[]}`,
		`{"record_id":"` + testRecord + `","finding":"f1","text":"x","paths":[],"extra":1}`,
		`{"record_id":"` + testRecord + `","finding":"f1","text":"` + strings.Repeat(" ", maxLearningRequestBytes) + `x","paths":[]}`,
	} {
		if got := do(t, server, http.MethodPost, "/api/learnings/add", token, body, nil); got.Code != http.StatusBadRequest {
			t.Fatalf("%.80s: %d %s", body, got.Code, got.Body.String())
		}
	}
	if len(backend.learnings) != 0 {
		t.Fatalf("a bad request reached the backend: %+v", backend.learnings)
	}
	added := do(t, server, http.MethodPost, "/api/learnings/add", token, add, func(r *http.Request) { r.Header.Set("Origin", "http://"+server.host) })
	var saved learning.Learning
	if added.Code != http.StatusCreated || json.Unmarshal(added.Body.Bytes(), &saved) != nil || saved.ID != testLearning || saved.Text != "Prefer early returns." || len(saved.Paths) != 1 || saved.Paths[0] != "calc/*.go" {
		t.Fatalf("add: %d %s", added.Code, added.Body.String())
	}
	backend.full = true
	if got := do(t, server, http.MethodPost, "/api/learnings/add", token, add, nil); got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "200 learnings are kept already") {
		t.Fatalf("a full store: %d %s", got.Code, got.Body.String())
	}
}

// The learnings are listed, turned on or off and removed with the token, from
// the UI's own page, by a POST that names one learning.
func TestLearningsAreListedAndChanged(t *testing.T) {
	server, backend, token := newTestServer(t)
	backend.learnings = []learning.Learning{{ID: testLearning, Text: "Prefer early returns.", Paths: []string{}, CreatedAt: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC), Enabled: true}}
	if got := do(t, server, http.MethodGet, "/api/learnings", "", "", nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("without a token: %d", got.Code)
	}
	listed := do(t, server, http.MethodGet, "/api/learnings", token, "", nil)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"learnings":[{"id":"`+testLearning+`","text":"Prefer early returns."`) || listed.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("list: %d %s", listed.Code, listed.Body.String())
	}
	body := `{"id":"` + testLearning + `"}`
	for _, path := range []string{"/api/learnings/enable", "/api/learnings/disable", "/api/learnings/remove"} {
		if got := do(t, server, http.MethodPost, path, "", body, nil); got.Code != http.StatusUnauthorized {
			t.Fatalf("%s without a token: %d", path, got.Code)
		}
		if got := do(t, server, http.MethodPost, path, token, body, func(r *http.Request) { r.Header.Set("Origin", "https://attacker.example") }); got.Code != http.StatusUnauthorized {
			t.Fatalf("%s from another origin: %d", path, got.Code)
		}
		if got := do(t, server, http.MethodGet, path, token, body, nil); got.Code != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s: %d", path, got.Code)
		}
		for _, bad := range []string{`not json`, `{"id":"L-1A2B3C4D"}`, `{"id":"../learnings"}`, `{"id":"` + testLearning + `","extra":1}`, `{"id":"` + testLearning + `"` + strings.Repeat(" ", maxIgnoreRequestBytes) + `}`} {
			if got := do(t, server, http.MethodPost, path, token, bad, nil); got.Code != http.StatusBadRequest {
				t.Fatalf("%s %.40s: %d", path, bad, got.Code)
			}
		}
	}
	if got := do(t, server, http.MethodPost, "/api/learnings", token, body, nil); got.Code != http.StatusNotFound {
		t.Fatalf("a POST to the list: %d", got.Code)
	}
	if got := do(t, server, http.MethodPost, "/api/learnings/disable", token, body, nil); got.Code != http.StatusOK || backend.learnings[0].Enabled {
		t.Fatalf("disable: %d %+v", got.Code, backend.learnings)
	}
	if got := do(t, server, http.MethodPost, "/api/learnings/enable", token, body, nil); got.Code != http.StatusOK || !backend.learnings[0].Enabled {
		t.Fatalf("enable: %d %+v", got.Code, backend.learnings)
	}
	if got := do(t, server, http.MethodPost, "/api/learnings/remove", token, body, func(r *http.Request) { r.Header.Set("Origin", "http://"+server.host) }); got.Code != http.StatusOK || len(backend.learnings) != 0 {
		t.Fatalf("remove: %d %+v", got.Code, backend.learnings)
	}
	if got := do(t, server, http.MethodPost, "/api/learnings/remove", token, body, nil); got.Code != http.StatusNotFound || !strings.Contains(got.Body.String(), "no learning has this id") {
		t.Fatalf("an unknown id: %d %s", got.Code, got.Body.String())
	}
}

func TestTheHomeSaysWhatAReviewWouldCover(t *testing.T) {
	server, _, token := newTestServer(t)
	home := do(t, server, http.MethodGet, "/api/home", token, "", nil)
	var got struct {
		Choice reviewapp.ReviewChoice `json:"review_choice"`
	}
	if json.Unmarshal(home.Body.Bytes(), &got) != nil || got.Choice.Auto != reviewapp.KindBranch || len(got.Choice.Kinds) != 3 || got.Choice.Kinds[1].Available || got.Choice.Kinds[1].Reason == "" {
		t.Fatalf("home: %s", home.Body.String())
	}
}

func TestEventsArriveInOrderAndEndWithTheResult(t *testing.T) {
	server, backend, token := newTestServer(t)
	var created struct{ ID string }
	_ = json.Unmarshal(do(t, server, http.MethodPost, "/api/reviews", token, `{}`, nil).Body.Bytes(), &created)
	run := backend.runs[0]
	go func() {
		time.Sleep(20 * time.Millisecond)
		run.Emit(reviewapp.Event{Kind: reviewapp.EventStage, Stage: "Repository checks"})
	}()
	var first struct {
		Events []reviewapp.Event
		Next   int
		Done   bool
	}
	got := do(t, server, http.MethodGet, "/api/reviews/"+created.ID+"/events?from=0", token, "", nil)
	if json.Unmarshal(got.Body.Bytes(), &first) != nil || len(first.Events) != 1 || first.Next != 1 || first.Done {
		t.Fatalf("first events: %s", got.Body.String())
	}
	run.Finish(reviewapp.Result{Code: 3, Problem: "the spending limit is reached"})
	last := do(t, server, http.MethodGet, "/api/reviews/"+created.ID+"/events?from=1", token, "", nil)
	if !strings.Contains(last.Body.String(), `"done":true`) || !strings.Contains(last.Body.String(), "the spending limit is reached") {
		t.Fatalf("last events: %s", last.Body.String())
	}
	if bad := do(t, server, http.MethodGet, "/api/reviews/"+created.ID+"/events?from=-1", token, "", nil); bad.Code != http.StatusBadRequest {
		t.Fatalf("a negative index: %d", bad.Code)
	}
	if missing := do(t, server, http.MethodGet, "/api/reviews/0123456789abcdef/events?from=0", token, "", nil); missing.Code != http.StatusNotFound {
		t.Fatalf("an unknown review: %d", missing.Code)
	}
	if cancel := do(t, server, http.MethodPost, "/api/reviews/"+created.ID+"/cancel", token, "", nil); cancel.Code != http.StatusAccepted {
		t.Fatalf("cancel: %d", cancel.Code)
	}
}

// The last doctor result of the session is kept for the home screen, unless
// the reader left before the checks ended.
func TestTheLastDoctorResultIsKept(t *testing.T) {
	server, backend, token := newTestServer(t)
	left, leave := context.WithCancel(t.Context())
	leave()
	do(t, server, http.MethodGet, "/api/doctor?last", token, "", func(r *http.Request) { *r = *r.WithContext(left) })
	for index, want := range []struct {
		path string
		runs int
	}{{"/api/doctor?last", 2}, {"/api/doctor?last", 2}, {"/api/doctor", 3}, {"/api/doctor?last", 3}} {
		got := do(t, server, http.MethodGet, want.path, token, "", nil)
		if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "Install") || backend.doctors != want.runs {
			t.Fatalf("request %d: %d %s after %d runs", index, got.Code, got.Body.String(), backend.doctors)
		}
	}
}

func TestSourceNeedsACommitAndAFile(t *testing.T) {
	server, _, token := newTestServer(t)
	commit := strings.Repeat("a", 40)
	if got := do(t, server, http.MethodGet, "/api/source?commit="+commit+"&path=calc.go", token, "", nil); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "package calc") {
		t.Fatalf("source: %d %s", got.Code, got.Body.String())
	}
	for _, query := range []string{"commit=HEAD&path=calc.go", "commit=" + commit, "commit=" + commit + "&path=other.go"} {
		if got := do(t, server, http.MethodGet, "/api/source?"+query, token, "", nil); got.Code == http.StatusOK {
			t.Fatalf("%s: %d", query, got.Code)
		}
	}
}

func TestOnlyThePageAndItsAssetsAreServed(t *testing.T) {
	server, _, _ := newTestServer(t)
	page := do(t, server, http.MethodGet, "/", "", "", nil)
	body, _ := io.ReadAll(page.Body)
	if page.Code != http.StatusOK || !strings.Contains(string(body), "Da Yu") || page.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("page: %d %q", page.Code, body)
	}
	if asset := do(t, server, http.MethodGet, "/assets/index-abc.js", "", "", nil); asset.Code != http.StatusOK || !strings.HasPrefix(asset.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("asset: %d", asset.Code)
	}
	for _, path := range []string{"/assets/other.js", "/index.html", "/../go.mod", "/api"} {
		if got := do(t, server, http.MethodGet, path, "", "", nil); got.Code == http.StatusOK {
			t.Fatalf("%s was served", path)
		}
	}
	if post := do(t, server, http.MethodPost, "/", "", "", nil); post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("post to the page: %d", post.Code)
	}
}
