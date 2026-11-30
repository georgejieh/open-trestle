package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

const turnBody = `{"record_id":"r1","finding":"f1","message":"Why <b>not</b>?","recheck":true}`

// sendTurn starts a turn and returns its id.
func sendTurn(t *testing.T, server *Server, token string) string {
	t.Helper()
	got := do(t, server, http.MethodPost, "/api/discussions", token, turnBody, func(r *http.Request) { r.Header.Set("Origin", "http://"+server.host) })
	var state turnState
	if got.Code != http.StatusCreated || json.Unmarshal(got.Body.Bytes(), &state) != nil || len(state.ID) != 16 || state.Result != nil || state.StartedAt.IsZero() {
		t.Fatalf("send: %d %s", got.Code, got.Body.String())
	}
	return state.ID
}

func readTurn(t *testing.T, server *Server, token, id string) turnState {
	t.Helper()
	got := do(t, server, http.MethodGet, "/api/discussions/"+id, token, "", nil)
	var state turnState
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &state) != nil {
		t.Fatalf("turn: %d %s", got.Code, got.Body.String())
	}
	return state
}

// answering makes the backend answer once release is closed, or report a
// stopped turn when its context ends first.
func answering(backend *fakeBackend, result reviewapp.DiscussionResult) (asked chan reviewapp.DiscussionRequest, release chan struct{}) {
	asked, release = make(chan reviewapp.DiscussionRequest, 2*keptRuns), make(chan struct{})
	backend.discuss = func(ctx context.Context, request reviewapp.DiscussionRequest) reviewapp.DiscussionResult {
		asked <- request
		select {
		case <-release:
			return result
		case <-ctx.Done():
			return reviewapp.DiscussionResult{Code: 1, Problem: "the answer was stopped. A request already sent still counts toward spending."}
		}
	}
	return asked, release
}

func TestAMessageNeedsTheTokenTheHostAndTheUIsOwnPage(t *testing.T) {
	server, backend, token := newTestServer(t)
	backend.discuss = func(context.Context, reviewapp.DiscussionRequest) reviewapp.DiscussionResult {
		t.Error("a refused request reached the checker")
		return reviewapp.DiscussionResult{}
	}
	origin := func(value string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set("Origin", value) }
	}
	id := strings.Repeat("a", 16)
	for _, path := range []string{"/api/discussions", "/api/discussions/" + id + "/cancel"} {
		for name, got := range map[string]int{
			"without a token":         do(t, server, http.MethodPost, path, "", turnBody, nil).Code,
			"with a wrong token":      do(t, server, http.MethodPost, path, strings.Repeat("0", 64), turnBody, nil).Code,
			"from another origin":     do(t, server, http.MethodPost, path, token, turnBody, origin("https://attacker.example")).Code,
			"from an opaque origin":   do(t, server, http.MethodPost, path, token, turnBody, origin("null")).Code,
			"from another local port": do(t, server, http.MethodPost, path, token, turnBody, origin("http://127.0.0.1:1")).Code,
		} {
			if got != http.StatusUnauthorized {
				t.Errorf("%s %s: %d", path, name, got)
			}
		}
		if got := do(t, server, http.MethodPost, path, token, turnBody, func(r *http.Request) { r.Host = "attacker.example" }); got.Code != http.StatusMisdirectedRequest {
			t.Errorf("%s with another host name: %d", path, got.Code)
		}
	}
	for _, path := range []string{"/api/discussions", "/api/discussions/" + id} {
		if got := do(t, server, http.MethodGet, path, "", "", nil); got.Code != http.StatusUnauthorized {
			t.Errorf("%s read without a token: %d", path, got.Code)
		}
		if got := do(t, server, http.MethodGet, path, token, "", func(r *http.Request) { r.Host = "attacker.example" }); got.Code != http.StatusMisdirectedRequest {
			t.Errorf("%s read with another host name: %d", path, got.Code)
		}
	}
}

func TestAMessageMustBeAValidRequest(t *testing.T) {
	server, backend, token := newTestServer(t)
	backend.discuss = func(context.Context, reviewapp.DiscussionRequest) reviewapp.DiscussionResult {
		t.Error("a refused request reached the checker")
		return reviewapp.DiscussionResult{}
	}
	for name, body := range map[string]string{
		"not JSON":         `not json`,
		"no body":          ``,
		"no review":        `{"finding":"f1","message":"why"}`,
		"no finding":       `{"record_id":"r1","message":"why"}`,
		"no message":       `{"record_id":"r1","finding":"f1","message":" \n"}`,
		"an unknown field": `{"record_id":"r1","finding":"f1","message":"why","model":"x"}`,
		"a wrong type":     `{"record_id":"r1","finding":"f1","message":7}`,
		"trailing data":    turnBody + `{}`,
		"a long body":      `{"record_id":"r1","finding":"f1","message":"` + strings.Repeat("x", maxRequestBytes) + `"}`,
		"a padded body":    turnBody + strings.Repeat(" ", maxRequestBytes),
	} {
		if got := do(t, server, http.MethodPost, "/api/discussions", token, body, nil); got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, got.Code)
		}
	}
	if got := do(t, server, http.MethodDelete, "/api/discussions", token, "", nil); got.Code != http.StatusNotFound {
		t.Errorf("another method: %d", got.Code)
	}
	for _, path := range []string{"/api/discussions/" + strings.Repeat("a", 16), "/api/discussions/x", "/api/discussions/" + strings.Repeat("a", 16) + "/events"} {
		if got := do(t, server, http.MethodGet, path, token, "", nil); got.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, got.Code)
		}
	}
}

// One message is answered at a time, a late reader finds it, and an ended
// one stays with its result.
func TestATurnRunsOnceAndStaysForLateReaders(t *testing.T) {
	server, backend, token := newTestServer(t)
	if got := do(t, server, http.MethodGet, "/api/discussions", token, "", nil); strings.TrimSpace(got.Body.String()) != `{"turns":[]}` {
		t.Fatalf("no turns: %s", got.Body.String())
	}
	result := reviewapp.DiscussionResult{Code: 1, Problem: "the turn could not be kept", Turn: &reviewapp.DiscussionTurn{Answer: "Because.", Verdict: "stands"}, Notices: []string{"one"}}
	asked, release := answering(backend, result)
	id := sendTurn(t, server, token)
	if got := <-asked; got != (reviewapp.DiscussionRequest{RecordID: "r1", Finding: "f1", Message: "Why <b>not</b>?", Recheck: true}) {
		t.Fatalf("asked %+v", got)
	}
	if got := do(t, server, http.MethodPost, "/api/discussions", token, turnBody, nil); got.Code != http.StatusConflict {
		t.Fatalf("a second message while one is answered: %d", got.Code)
	}
	if list := do(t, server, http.MethodGet, "/api/discussions", token, "", nil); !strings.Contains(list.Body.String(), id) || strings.Contains(list.Body.String(), `"result"`) || list.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("a running turn: %s", list.Body.String())
	}
	read := make(chan turnState, 1)
	go func() {
		var state turnState
		_ = json.Unmarshal(do(t, server, http.MethodGet, "/api/discussions/"+id, token, "", nil).Body.Bytes(), &state)
		read <- state
	}()
	close(release)
	state := <-read
	if state.Result == nil || state.Result.Turn == nil || state.Result.Turn.Answer != "Because." || state.Result.Code != 1 || state.Result.Problem != result.Problem {
		t.Fatalf("ended %+v", state)
	}
	for range keptRuns + 1 {
		last := sendTurn(t, server, token)
		if readTurn(t, server, token, last).Result == nil {
			t.Fatal("the next turn did not end")
		}
	}
	var list struct{ Turns []turnState }
	if got := do(t, server, http.MethodGet, "/api/discussions", token, "", nil); json.Unmarshal(got.Body.Bytes(), &list) != nil || len(list.Turns) != keptRuns || list.Turns[0].Result == nil {
		t.Fatalf("turns %s", got.Body.String())
	}
	if got := do(t, server, http.MethodGet, "/api/discussions/"+id, token, "", nil); got.Code != http.StatusNotFound {
		t.Fatalf("the oldest turn: %d", got.Code)
	}
}

// A reader that leaves does not stop the turn; stop does.
func TestStopEndsTheTurn(t *testing.T) {
	server, backend, token := newTestServer(t)
	asked, _ := answering(backend, reviewapp.DiscussionResult{})
	id := sendTurn(t, server, token)
	<-asked
	left, leave := context.WithCancel(t.Context())
	leave()
	do(t, server, http.MethodGet, "/api/discussions/"+id, token, "", func(r *http.Request) { *r = *r.WithContext(left) })
	if list := do(t, server, http.MethodGet, "/api/discussions", token, "", nil); strings.Contains(list.Body.String(), `"result"`) {
		t.Fatalf("a reader that left ended the turn: %s", list.Body.String())
	}
	if got := do(t, server, http.MethodGet, "/api/discussions/"+id+"/cancel", token, "", nil); got.Code != http.StatusMethodNotAllowed {
		t.Fatalf("stop with a read: %d", got.Code)
	}
	if got := do(t, server, http.MethodPost, "/api/discussions/"+id, token, "", nil); got.Code != http.StatusMethodNotAllowed {
		t.Fatalf("a write to the turn: %d", got.Code)
	}
	if got := do(t, server, http.MethodPost, "/api/discussions/"+id+"/cancel", token, "", nil); got.Code != http.StatusAccepted {
		t.Fatalf("stop: %d", got.Code)
	}
	if state := readTurn(t, server, token, id); !state.Stopping || state.Result == nil || state.Result.Turn != nil || !strings.Contains(state.Result.Problem, "stopped") {
		t.Fatalf("stopped %+v", state)
	}
	sendTurn(t, server, token)
}

// Closing the server stops the turn, and Serve returns after it has ended.
func TestClosingTheServerStopsTheTurn(t *testing.T) {
	backend := &fakeBackend{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server, address, err := Listen(ctx, backend, 0, testFiles)
	if err != nil {
		t.Fatal(err)
	}
	asked, ended := make(chan struct{}), false
	backend.discuss = func(ctx context.Context, _ reviewapp.DiscussionRequest) reviewapp.DiscussionResult {
		close(asked)
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond)
		ended = true
		return reviewapp.DiscussionResult{Code: 1}
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve() }()
	base, token, _ := strings.Cut(address, "/#token=")
	request, _ := http.NewRequest(http.MethodPost, base+"/api/discussions", strings.NewReader(turnBody))
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil || response.StatusCode != http.StatusCreated {
		t.Fatalf("send: %v %v", response, err)
	}
	response.Body.Close()
	<-asked
	cancel()
	select {
	case err := <-served:
		if err != nil || !ended {
			t.Fatalf("served %v, ended %v", err, ended)
		}
	case <-time.After(CloseWait):
		t.Fatal("the server did not close")
	}
}
