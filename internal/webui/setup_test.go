package webui

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

const setupTestKey = "synthetic-setup-key-for-this-test"

// fakeSession is a session whose work waits for release, when that is set.
type fakeSession struct {
	ctx     context.Context
	state   reviewapp.Setup
	calls   []string
	key     string
	fail    error
	started chan struct{}
	release chan struct{}
	closed  chan struct{}
}

func (f *fakeSession) work(call string) error {
	f.calls = append(f.calls, call)
	if f.release != nil {
		f.started <- struct{}{}
		<-f.release
	}
	return f.fail
}

func (f *fakeSession) State() reviewapp.Setup { return f.state }
func (f *fakeSession) Answer(step int, answers map[string]string) error {
	f.state.Step = step
	return f.work("answer " + answers["provider"])
}
func (f *fakeSession) EnterKey(key string) error {
	f.key = key
	return f.work("key")
}
func (f *fakeSession) Change(setting, value string) error {
	return f.work("change " + setting + " " + value)
}
func (f *fakeSession) Fetch(question string) error { return f.work("fetch " + question) }
func (f *fakeSession) Reload() error               { return f.work("reload") }
func (f *fakeSession) CheckSignin() error          { return f.work("signin") }
func (f *fakeSession) ChatGPT(action, tag string) error {
	return f.work("chatgpt " + action + " " + tag)
}
func (f *fakeSession) Save(probe bool) error {
	f.state.Phase = "saved"
	return f.work("save " + strconv.FormatBool(probe))
}
func (f *fakeSession) Close() { close(f.closed) }

func newSetupServer(t *testing.T) (*Server, *fakeBackend, *fakeSession, func(method, path, body string) (int, string)) {
	t.Helper()
	server, backend, token := newTestServer(t)
	session := &fakeSession{state: reviewapp.Setup{Phase: "steps", Step: 1}, closed: make(chan struct{})}
	backend.setups = func(ctx context.Context) reviewapp.SetupSession {
		session.ctx = ctx
		return session
	}
	return server, backend, session, func(method, path, body string) (int, string) {
		// A request of the page names the session it shows.
		name := sessionName(server)
		body = strings.Replace(body, `{"revision"`, `{"session":"`+name+`","revision"`, 1)
		if path == "/api/setup/cancel" {
			body = `{"session":"` + name + `"}`
		}
		got := do(t, server, method, path, token, body, func(r *http.Request) { r.Header.Set("Origin", "http://"+server.host) })
		return got.Code, got.Body.String()
	}
}

func sessionName(server *Server) string {
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.setup == nil {
		return ""
	}
	return server.setup.state.Session
}

func isClosed(session *fakeSession) bool {
	select {
	case <-session.closed:
		return true
	default:
		return false
	}
}

func TestSetupNeedsTheTokenTheHostAndTheUIsOwnPage(t *testing.T) {
	server, _, session, send := newSetupServer(t)
	send(http.MethodPost, "/api/setup", "")
	for _, path := range []string{"", "/answers", "/key", "/change", "/fetch", "/reload", "/signin", "/save", "/cancel", "/chatgpt/start", "/chatgpt/use", "/chatgpt/status", "/chatgpt/cancel", "/chatgpt/sign-out"} {
		path, body := "/api/setup"+path, `{"revision":1,"key":"`+setupTestKey+`"}`
		for name, got := range map[string]int{
			"without a token":       do(t, server, http.MethodPost, path, "", body, nil).Code,
			"with a wrong token":    do(t, server, http.MethodPost, path, strings.Repeat("0", 64), body, nil).Code,
			"from another origin":   do(t, server, http.MethodPost, path, server.token, body, func(r *http.Request) { r.Header.Set("Origin", "https://attacker.example") }).Code,
			"from an opaque origin": do(t, server, http.MethodPost, path, server.token, body, func(r *http.Request) { r.Header.Set("Origin", "null") }).Code,
		} {
			if got != http.StatusUnauthorized {
				t.Errorf("%s %s: %d", path, name, got)
			}
		}
		if got := do(t, server, http.MethodPost, path, server.token, body, func(r *http.Request) { r.Host = "attacker.example" }); got.Code != http.StatusMisdirectedRequest {
			t.Errorf("%s with another host name: %d", path, got.Code)
		}
		if path != "/api/setup" {
			if code, _ := send(http.MethodGet, path, ""); code != http.StatusMethodNotAllowed {
				t.Errorf("GET %s: %d", path, code)
			}
		}
	}
	if len(session.calls) != 0 || isClosed(session) {
		t.Fatalf("a refused request reached the session: %v", session.calls)
	}
	for _, path := range []string{"/api/setup/other", "/api/setup/chatgpt", "/api/setup/chatgpt/callback", "/api/setup/chatgpt/start/again"} {
		if code, _ := send(http.MethodPost, path, `{"revision":1}`); code != http.StatusNotFound {
			t.Fatalf("%s: %d", path, code)
		}
	}
}

// Each ChatGPT action reaches the session with the tag the page sent, and
// nothing else of the request.
func TestSetupChatGPTActions(t *testing.T) {
	_, _, session, send := newSetupServer(t)
	send(http.MethodPost, "/api/setup", "")
	revision := 1
	for _, action := range []string{"start", "status", "cancel", "use", "sign-out"} {
		body := `{"revision":` + strconv.Itoa(revision) + `,"value":"0a1b2c3d"}`
		if code, answer := send(http.MethodPost, "/api/setup/chatgpt/"+action, body); code != http.StatusOK || session.calls[len(session.calls)-1] != "chatgpt "+action+" 0a1b2c3d" {
			t.Fatalf("%s: %d %s, calls %v", action, code, answer, session.calls)
		}
		revision++
	}
	for _, body := range []string{`{"revision":6,"value":"x","client_id":"app_other"}`, `{"revision":6,"redirect_uri":"http://127.0.0.1:1/"}`, `{"revision":6,"scope":"openid"}`} {
		if code, _ := send(http.MethodPost, "/api/setup/chatgpt/start", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, code)
		}
	}
	if len(session.calls) != 5 {
		t.Fatalf("a refused request reached the session: %v", session.calls)
	}
}

func TestOneSetupAtATime(t *testing.T) {
	_, _, session, send := newSetupServer(t)
	if code, body := send(http.MethodGet, "/api/setup", ""); code != http.StatusOK || strings.TrimSpace(body) != `{"setup":null}` {
		t.Fatalf("no setup: %d %s", code, body)
	}
	if code, _ := send(http.MethodPost, "/api/setup/answers", `{"revision":1,"step":1}`); code != http.StatusConflict {
		t.Fatalf("answers without a setup: %d", code)
	}
	if code, body := send(http.MethodPost, "/api/setup", ""); code != http.StatusOK || !strings.Contains(body, `"phase":"steps"`) {
		t.Fatalf("open: %d %s", code, body)
	}
	if code, _ := send(http.MethodPost, "/api/setup", ""); code != http.StatusConflict {
		t.Fatalf("a second setup: %d", code)
	}
	if code, body := send(http.MethodPost, "/api/setup/answers", `{"revision":1,"step":2,"answers":{"provider":"local"}}`); code != http.StatusOK || !strings.Contains(body, `"revision":2`) || strings.Contains(body, "busy") {
		t.Fatalf("answers: %d %s", code, body)
	}
	if code, body := send(http.MethodPost, "/api/setup/answers", `{"revision":1,"step":3}`); code != http.StatusConflict || !strings.Contains(body, "another window") {
		t.Fatalf("an older page: %d %s", code, body)
	}
	for _, body := range []string{`{"revision":2,"extra":1}`, `{"revision":2} {}`, `not json`, `{"revision":2,"answers":{"a":"` + strings.Repeat("x", maxRequestBytes) + `"}}`} {
		if code, _ := send(http.MethodPost, "/api/setup/answers", body); code != http.StatusBadRequest {
			t.Errorf("%.40s: %d", body, code)
		}
	}
	session.fail = errors.New("there is no such step")
	if code, body := send(http.MethodPost, "/api/setup/answers", `{"revision":2,"step":9}`); code != http.StatusBadRequest || !strings.Contains(body, "there is no such step") {
		t.Fatalf("a refused answer: %d %s", code, body)
	}
	session.fail = nil
	// A reload of the page finds the session as it stands.
	if code, body := send(http.MethodGet, "/api/setup", ""); code != http.StatusOK || !strings.Contains(body, `"revision":2`) {
		t.Fatalf("reload: %d %s", code, body)
	}
	for _, step := range []struct{ path, body, call string }{
		{"/change", `{"revision":2,"setting":"checks","value":"yes"}`, "change checks yes"},
		{"/fetch", `{"revision":3,"question":"broker-evidence-url"}`, "fetch broker-evidence-url"},
		{"/reload", `{"revision":4}`, "reload"},
		{"/signin", `{"revision":5}`, "signin"},
		{"/save", `{"revision":6,"probe":true}`, "save true"},
	} {
		if code, body := send(http.MethodPost, "/api/setup"+step.path, step.body); code != http.StatusOK || session.calls[len(session.calls)-1] != step.call {
			t.Fatalf("%s: %d %s, calls %v", step.path, code, body, session.calls)
		}
	}
	// A saved setup makes room for the next.
	if code, _ := send(http.MethodPost, "/api/setup", ""); code != http.StatusOK || !isClosed(session) {
		t.Fatalf("after saving: %d", code)
	}
}

func TestSetupCancel(t *testing.T) {
	_, _, session, send := newSetupServer(t)
	send(http.MethodPost, "/api/setup", "")
	if code, body := send(http.MethodPost, "/api/setup/cancel", ""); code != http.StatusOK || !strings.Contains(body, `"setup":null`) || !isClosed(session) || session.ctx.Err() == nil {
		t.Fatalf("cancel: %d %s", code, body)
	}
	if code, _ := send(http.MethodPost, "/api/setup/cancel", ""); code != http.StatusConflict {
		t.Fatalf("cancel again: %d", code)
	}

	// Canceling stops a request at work; the session closes when it ends.
	session.closed, session.started, session.release = make(chan struct{}), make(chan struct{}, 1), make(chan struct{})
	send(http.MethodPost, "/api/setup", "")
	answered := make(chan int, 1)
	go func() {
		code, _ := send(http.MethodPost, "/api/setup/reload", `{"revision":1}`)
		answered <- code
	}()
	<-session.started
	if code, body := send(http.MethodGet, "/api/setup", ""); code != http.StatusOK || !strings.Contains(body, `"busy":true`) {
		t.Fatalf("at work: %d %s", code, body)
	}
	if code, body := send(http.MethodPost, "/api/setup/reload", `{"revision":1}`); code != http.StatusConflict || !strings.Contains(body, "still working") {
		t.Fatalf("a second request: %d %s", code, body)
	}
	if code, _ := send(http.MethodPost, "/api/setup/cancel", ""); code != http.StatusOK || session.ctx.Err() == nil || isClosed(session) {
		t.Fatalf("cancel at work: %d", code)
	}
	close(session.release)
	if code := <-answered; code != http.StatusConflict || !isClosed(session) {
		t.Fatalf("the request at work: %d", code)
	}
}

// A window of an ended session reaches nothing of the one after it, although
// its revision is the same.
func TestAnEndedSessionReachesNoOther(t *testing.T) {
	server, backend, first, send := newSetupServer(t)
	second := &fakeSession{state: reviewapp.Setup{Phase: "steps", Step: 1}, closed: make(chan struct{})}
	send(http.MethodPost, "/api/setup", "")
	old := sessionName(server)
	first.started, first.release = make(chan struct{}, 1), make(chan struct{})
	answered := make(chan string, 1)
	go func() {
		_, body := send(http.MethodPost, "/api/setup/reload", `{"revision":1}`)
		answered <- body
	}()
	<-first.started
	send(http.MethodPost, "/api/setup/cancel", "")
	backend.setups = func(context.Context) reviewapp.SetupSession { return second }
	send(http.MethodPost, "/api/setup", "")
	close(first.release)
	if body := <-answered; !strings.Contains(body, "this setup was closed") {
		t.Fatalf("a request of the ended session: %s", body)
	}
	for _, action := range []string{"answers", "key", "change", "fetch", "reload", "save", "cancel"} {
		for _, name := range []string{old, ""} {
			body := `{"session":"` + name + `","revision":1,"key":"` + setupTestKey + `"}`
			switch action {
			case "cancel":
				body = `{"session":"` + name + `"}`
			case "answers", "change", "fetch", "reload", "save":
				body = `{"session":"` + name + `","revision":1}`
			}
			got := do(t, server, http.MethodPost, "/api/setup/"+action, server.token, body, nil)
			if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "this setup was closed") {
				t.Errorf("%s from session %q: %d %s", action, name, got.Code, got.Body.String())
			}
		}
	}
	if len(second.calls) != 0 || isClosed(second) {
		t.Fatalf("an ended session reached the next one: %v", second.calls)
	}
}

// The work of a request goes on when the page that sent it leaves.
func TestSetupWorkOutlivesThePage(t *testing.T) {
	server, _, session, send := newSetupServer(t)
	send(http.MethodPost, "/api/setup", "")
	session.started, session.release = make(chan struct{}, 1), make(chan struct{})
	left, leave := context.WithCancel(t.Context())
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		do(t, server, http.MethodPost, "/api/setup/answers", server.token, `{"session":"`+sessionName(server)+`","revision":1,"step":2}`, func(r *http.Request) { *r = *r.WithContext(left) })
	}()
	<-session.started
	leave()
	<-gone
	close(session.release)
	for range 100 {
		if _, body := send(http.MethodGet, "/api/setup", ""); strings.Contains(body, `"revision":2`) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the request ended with its page")
}

func TestSetupAndReviewsDoNotOverlap(t *testing.T) {
	_, backend, session, send := newSetupServer(t)
	if code, _ := send(http.MethodPost, "/api/reviews", `{}`); code != http.StatusCreated {
		t.Fatalf("review: %d", code)
	}
	if code, body := send(http.MethodPost, "/api/setup", ""); code != http.StatusConflict || !strings.Contains(body, "a review is running") {
		t.Fatalf("setup while a review runs: %d %s", code, body)
	}
	backend.runs[0].Finish(reviewapp.Result{})
	send(http.MethodPost, "/api/setup", "")
	if code, _ := send(http.MethodPost, "/api/reviews", `{}`); code != http.StatusCreated {
		t.Fatalf("review while the steps are answered: %d", code)
	}
	if code, body := send(http.MethodPost, "/api/setup/save", `{"revision":1}`); code != http.StatusConflict || !strings.Contains(body, "a review is running") || len(session.calls) != 0 {
		t.Fatalf("save while a review runs: %d %s", code, body)
	}
	backend.runs[1].Finish(reviewapp.Result{})
	asked, release := answering(backend, reviewapp.DiscussionResult{})
	send(http.MethodPost, "/api/discussions", turnBody)
	<-asked
	if code, _ := send(http.MethodPost, "/api/setup/save", `{"revision":1}`); code != http.StatusConflict {
		t.Fatalf("save while the checker answers: %d", code)
	}
	close(release)
	for range 100 {
		if _, body := send(http.MethodGet, "/api/discussions", ""); strings.Contains(body, `"result"`) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	session.started, session.release = make(chan struct{}, 1), make(chan struct{})
	saved := make(chan int, 1)
	go func() {
		code, _ := send(http.MethodPost, "/api/setup/save", `{"revision":1}`)
		saved <- code
	}()
	<-session.started
	if code, body := send(http.MethodPost, "/api/reviews", `{}`); code != http.StatusConflict || !strings.Contains(body, "being saved") {
		t.Fatalf("review while the setup is saved: %d %s", code, body)
	}
	if code, body := send(http.MethodPost, "/api/discussions", turnBody); code != http.StatusConflict || !strings.Contains(body, "being saved") {
		t.Fatalf("message while the setup is saved: %d %s", code, body)
	}
	if code, _ := send(http.MethodPost, "/api/setup/cancel", ""); code != http.StatusConflict || session.ctx.Err() != nil {
		t.Fatalf("cancel while the setup is saved: %d", code)
	}
	close(session.release)
	if code := <-saved; code != http.StatusOK {
		t.Fatalf("save: %d", code)
	}
}

// Changes to a saved setup are written at once, so they are saves too; only
// the steps are not.
func TestChangesToASavedSetupAreSaves(t *testing.T) {
	for action, body := range map[string]string{
		"change":           `{"revision":1,"setting":"spending","value":"12"}`,
		"key":              `{"revision":1,"key":"` + setupTestKey + `"}`,
		"chatgpt/sign-out": `{"revision":1}`,
	} {
		_, backend, session, send := newSetupServer(t)
		session.state.Phase = "choose"
		send(http.MethodPost, "/api/setup", "")
		send(http.MethodPost, "/api/reviews", `{}`)
		if code, answer := send(http.MethodPost, "/api/setup/"+action, body); code != http.StatusConflict || !strings.Contains(answer, "a review is running") || len(session.calls) != 0 {
			t.Fatalf("%s while a review runs: %d %s", action, code, answer)
		}
		if code, _ := send(http.MethodPost, "/api/setup/change", `{"revision":1,"setting":"route"}`); code != http.StatusOK {
			t.Fatalf("the steps while a review runs: %d", code)
		}
		backend.runs[0].Finish(reviewapp.Result{})
		body = strings.Replace(body, `"revision":1`, `"revision":2`, 1)
		session.started, session.release = make(chan struct{}, 1), make(chan struct{})
		done := make(chan int, 1)
		go func() {
			code, _ := send(http.MethodPost, "/api/setup/"+action, body)
			done <- code
		}()
		<-session.started
		for path, body := range map[string]string{"/api/reviews": `{}`, "/api/discussions": turnBody, "/api/setup/cancel": ""} {
			if code, answer := send(http.MethodPost, path, body); code != http.StatusConflict || !strings.Contains(answer, "being saved") {
				t.Errorf("%s while %s is written: %d %s", path, action, code, answer)
			}
		}
		if session.ctx.Err() != nil || len(backend.runs) != 1 {
			t.Errorf("%s was stopped, or a review started", action)
		}
		close(session.release)
		if code := <-done; code != http.StatusOK {
			t.Fatalf("%s: %d", action, code)
		}
	}
}

// The key request is small and strict, and no answer repeats any of it.
func TestAKeyRequestIsStrict(t *testing.T) {
	_, _, session, send := newSetupServer(t)
	send(http.MethodPost, "/api/setup", "")
	long := strings.Repeat("k", maxKeyRequestBytes)
	for _, body := range []string{
		`{"revision":1,"key":"` + long + `"}`,
		`{"revision":1,"key":"` + setupTestKey + `","name":"OTHER"}`,
		`{"revision":1,"key":"` + setupTestKey + `"} "` + setupTestKey + `"`,
		`{"revision":1,"key":"` + setupTestKey,
		`{"revision":1,"key":["` + setupTestKey + `"]}`,
		`{"revision":1,"key":""}`,
		`{"revision":1}`,
		setupTestKey,
		"",
	} {
		code, answer := send(http.MethodPost, "/api/setup/key", body)
		if code != http.StatusBadRequest || strings.Contains(answer, "synthetic") || strings.Contains(answer, "kkkk") {
			t.Errorf("%.60s: %d %s", body, code, answer)
		}
	}
	if code, answer := send(http.MethodPost, "/api/setup/key", `{"revision":7,"key":"`+setupTestKey+`"}`); code != http.StatusConflict || strings.Contains(answer, "synthetic") {
		t.Errorf("an older page: %d %s", code, answer)
	}
	if code, _ := send(http.MethodPost, "/api/setup/key?key="+setupTestKey, ""); code != http.StatusBadRequest || session.key != "" {
		t.Errorf("a key in the address: %d", code)
	}
	if code, answer := send(http.MethodPost, "/api/setup/answers", `{"revision":1,"step":1,"key":"`+setupTestKey+`"}`); code != http.StatusBadRequest || strings.Contains(answer, "synthetic") {
		t.Errorf("a key in an answer: %d %s", code, answer)
	}
	if len(session.calls) != 0 {
		t.Fatalf("a refused request reached the session: %v", session.calls)
	}
	code, answer := send(http.MethodPost, "/api/setup/key", `{"revision":1,"key":"`+setupTestKey+`"}`)
	if code != http.StatusOK || session.key != setupTestKey || strings.Contains(answer, "synthetic") {
		t.Fatalf("key: %d %s", code, answer)
	}
	if _, answer := send(http.MethodGet, "/api/setup", ""); strings.Contains(answer, "synthetic") {
		t.Fatalf("state: %s", answer)
	}
}

func TestSetupEndsWithTheServer(t *testing.T) {
	backend := &fakeBackend{}
	session := &fakeSession{state: reviewapp.Setup{Phase: "steps"}, closed: make(chan struct{})}
	backend.setups = func(context.Context) reviewapp.SetupSession { return session }
	ctx, cancel := context.WithCancel(t.Context())
	server, address, err := Listen(ctx, backend, 0, testFiles)
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- server.Serve() }()
	do(t, server, http.MethodPost, "/api/setup", server.token, "", nil)
	if isClosed(session) {
		t.Fatalf("closed at %s", address)
	}
	cancel()
	if err := <-ended; err != nil || !isClosed(session) {
		t.Fatalf("serve: %v", err)
	}
}
