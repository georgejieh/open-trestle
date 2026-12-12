// Package webui serves the local web UI that `yu ui` opens in the
// browser and the desktop app shows in its window: the same home, review,
// findings and doctor screens as the terminal app. It listens only on the
// numeric loopback address, and every API request must carry the token that
// `yu ui` puts in the address it opens, so another site in the browser
// or another user's process cannot drive it.
package webui

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/georgejieh/da-yu/internal/learning"
	"github.com/georgejieh/da-yu/internal/reviewapp"
)

// Backend is what the UI asks the yu command for.
type Backend interface {
	Home(ctx context.Context) reviewapp.Home
	StartReview(ctx context.Context, request reviewapp.ReviewRequest) *reviewapp.Run
	Source(ctx context.Context, commit, path string) ([]string, error)
	// Discuss runs one turn about a finding and returns when it has ended.
	Discuss(ctx context.Context, request reviewapp.DiscussionRequest) reviewapp.DiscussionResult
	// Brief is the Markdown brief for a coding agent of the saved review
	// recordID: of the finding with that key or identity, or of the whole
	// review when finding is empty.
	Brief(ctx context.Context, recordID, finding string) (string, error)
	// Ignore ignores the tracked finding with the request's key in later
	// reviews, and Reopen lifts the ignore. Both fail with
	// reviewapp.ErrUnknownFinding for a key no tracked finding has; Ignore
	// with reviewapp.ErrBaseSideFinding for a finding on removed lines and
	// reviewapp.ErrLinesUnknown for one whose lines were not recorded, and
	// Reopen with reviewapp.ErrNotIgnored for one that is not ignored.
	Ignore(ctx context.Context, request reviewapp.IgnoreRequest) error
	Reopen(ctx context.Context, key string) error
	// SaveLearning keeps the request's text as a learning, as `yu learn add`
	// does, and returns it. Learnings lists the learnings of the repository,
	// and ChangeLearning enables, disables or removes one: command is
	// "enable", "disable" or "remove". They fail with learning.ErrUnknown for
	// an ID no learning has, learning.ErrFull past learning.MaxLearnings, and
	// the text and path errors of package learning for what it refuses.
	SaveLearning(ctx context.Context, request reviewapp.LearningRequest) (learning.Learning, error)
	Learnings(ctx context.Context) ([]learning.Learning, error)
	ChangeLearning(ctx context.Context, id, command string) error
	Doctor(ctx context.Context) []reviewapp.Section
	// OpenSetup starts a setup session, which ends with ctx.
	OpenSetup(ctx context.Context) reviewapp.SetupSession
}

const (
	maxRequestBytes = 64 << 10
	// eventsWait is how long a request for new events waits before it
	// returns none, so a client polls again.
	eventsWait = 25 * time.Second
	// keptRuns bounds the finished reviews, and the ended discussion turns,
	// that the server remembers.
	keptRuns = 8
	// CloseWait bounds how long Serve waits for what it stopped, so that a
	// request already sent is still recorded. A stopped turn reads its run
	// back twice, for up to 30 seconds each, and records its cost within 15;
	// the three members of a review that run at once read theirs back within
	// 30 and record one after the other. The rest is for the handlers of the
	// stopped requests to end.
	CloseWait = 90 * time.Second
)

var (
	assetName  = regexp.MustCompile(`^/assets/index-[A-Za-z0-9_-]+\.(js|css)$`)
	runPath    = regexp.MustCompile(`^/api/reviews/([0-9a-f]{16})/(events|cancel)$`)
	turnPath   = regexp.MustCompile(`^/api/discussions/([0-9a-f]{16})(/cancel)?$`)
	commitName = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	recordName = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{12}$`)
)

// maxFindingBytes bounds the key or identity of a finding in a request.
const maxFindingBytes = 128

// Server is one running UI.
type Server struct {
	ctx      context.Context
	cancel   context.CancelFunc
	backend  Backend
	token    string
	host     string
	files    fs.FS
	mu       sync.Mutex
	runs     map[string]*reviewapp.Run
	order    []string
	current  string
	turns    []*turn
	setup    *setup
	checked  []reviewapp.Section
	listener net.Listener
}

// Listen opens the loopback port (0 picks a free one) and returns the
// server and the address to open, which carries the token after "#".
func Listen(ctx context.Context, backend Backend, port int, files fs.FS) (*Server, string, error) {
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, "", err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		listener.Close()
		return nil, "", err
	}
	host := listener.Addr().String()
	ctx, cancel := context.WithCancel(ctx)
	server := &Server{ctx: ctx, cancel: cancel, backend: backend, token: hex.EncodeToString(secret), host: host, files: files, runs: map[string]*reviewapp.Run{}, listener: listener}
	return server, "http://" + host + "/#token=" + server.token, nil
}

// Serve answers requests until ctx ends. It then stops the review and the
// discussion turn in progress and waits a while for them.
func (s *Server) Serve() error {
	server := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute, BaseContext: func(net.Listener) context.Context { return s.ctx }}
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		<-s.ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	err := server.Serve(s.listener)
	s.cancel()
	<-closed
	s.waitForStopped()
	s.mu.Lock()
	s.endSetup()
	s.mu.Unlock()
	if !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// waitForStopped waits up to CloseWait for the review, the turn and the
// request of the setup that the end of the server's context stops.
func (s *Server) waitForStopped() {
	s.mu.Lock()
	run, turn := s.runs[s.current], s.lastTurn()
	var ending []<-chan struct{}
	if s.setup != nil && s.setup.busy {
		ending = append(ending, s.setup.done)
	}
	s.mu.Unlock()
	if run != nil {
		ending = append(ending, run.Done())
	}
	if turn != nil {
		ending = append(ending, turn.done)
	}
	timer := time.NewTimer(CloseWait)
	defer timer.Stop()
	for _, done := range ending {
		select {
		case <-done:
		case <-timer.C:
			return
		}
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setHeaders(w.Header())
	// A request for another host name is refused, so a page that rebinds
	// its own name to 127.0.0.1 cannot reach the UI.
	if r.Host != s.host {
		http.Error(w, "wrong host", http.StatusMisdirectedRequest)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		s.serveFile(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if !s.authorized(r) {
		writeError(w, http.StatusUnauthorized, "open the address that yu ui printed")
		return
	}
	switch {
	case r.URL.Path == "/api/home" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.backend.Home(r.Context()))
	case r.URL.Path == "/api/doctor" && r.Method == http.MethodGet:
		s.doctor(w, r)
	case r.URL.Path == "/api/source" && r.Method == http.MethodGet:
		s.source(w, r)
	case r.URL.Path == "/api/brief" && r.Method == http.MethodGet:
		s.brief(w, r)
	case r.URL.Path == "/api/reviews" && r.Method == http.MethodPost:
		s.start(w, r)
	case r.URL.Path == "/api/findings/ignore" || r.URL.Path == "/api/findings/reopen":
		s.changeFinding(w, r)
	case r.URL.Path == "/api/learnings" && r.Method == http.MethodGet:
		s.listLearnings(w, r)
	case r.URL.Path == "/api/learnings/add":
		s.addLearning(w, r)
	case r.URL.Path == "/api/learnings/enable" || r.URL.Path == "/api/learnings/disable" || r.URL.Path == "/api/learnings/remove":
		s.changeLearning(w, r)
	case r.URL.Path == "/api/reviews/current" && r.Method == http.MethodGet:
		s.mu.Lock()
		id := s.current
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]string{"id": id})
	case r.URL.Path == "/api/discussions" && r.Method == http.MethodGet:
		s.listTurns(w)
	case r.URL.Path == "/api/discussions" && r.Method == http.MethodPost:
		s.startTurn(w, r)
	case setupPath.MatchString(r.URL.Path):
		s.serveSetup(w, r, setupPath.FindStringSubmatch(r.URL.Path)[1])
	default:
		if match := turnPath.FindStringSubmatch(r.URL.Path); match != nil {
			s.serveTurn(w, r, match[1], match[2] != "")
			return
		}
		match := runPath.FindStringSubmatch(r.URL.Path)
		if match == nil {
			writeError(w, http.StatusNotFound, "no such request")
			return
		}
		s.mu.Lock()
		run := s.runs[match[1]]
		s.mu.Unlock()
		switch {
		case run == nil:
			writeError(w, http.StatusNotFound, "no such review")
		case match[2] == "events" && r.Method == http.MethodGet:
			s.events(w, r, run)
		case match[2] == "cancel" && r.Method == http.MethodPost:
			run.Cancel()
			writeJSON(w, http.StatusAccepted, map[string]bool{"canceling": true})
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

// authorized checks the token and, for a request that changes something,
// that it comes from the UI's own page.
func (s *Server) authorized(r *http.Request) bool {
	given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || subtle.ConstantTimeCompare([]byte(given), []byte(s.token)) != 1 {
		return false
	}
	if r.Method != http.MethodGet {
		origin := r.Header.Get("Origin")
		if origin != "" && origin != "http://"+s.host {
			return false
		}
	}
	return true
}

// readRequest decodes the JSON body, of at most maxRequestBytes, into value.
// It reports false for a longer or another body, an unknown field, or
// anything after the value.
func readRequest(r *http.Request, value any) bool {
	return readBody(r, maxRequestBytes, value)
}

func readBody(r *http.Request, limit int, value any) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
	defer clear(body)
	if err != nil || len(body) > limit {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	return decoder.Decode(value) == nil && decoder.Decode(&struct{}{}) == io.EOF
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	var request reviewapp.ReviewRequest
	kinds := []string{"", reviewapp.KindSinceLast, reviewapp.KindBranch, reviewapp.KindLastCommit, reviewapp.KindCommits, reviewapp.KindUncommitted, reviewapp.KindStaged}
	if !readRequest(r, &request) || request.Checks != "" && request.Checks != "run" && request.Checks != "skip" || !slices.Contains(kinds, request.Kind) {
		writeError(w, http.StatusBadRequest, "the review request is not valid")
		return
	}
	id, refusal := s.startRun(request)
	if refusal != "" {
		writeError(w, http.StatusConflict, refusal)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

// startRun starts a review and returns its ID, or why it does not.
func (s *Server) startRun(request reviewapp.ReviewRequest) (id, refusal string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if run := s.runs[s.current]; run != nil {
		select {
		case <-run.Done():
		default:
			return "", "a review is already running"
		}
	}
	if s.savingSetup() {
		return "", "the setup is being saved. Start the review when saving has finished"
	}
	id = randomID()
	s.runs[id] = s.backend.StartReview(s.ctx, request)
	s.current = id
	s.order = append(s.order, id)
	for len(s.order) > keptRuns {
		delete(s.runs, s.order[0])
		s.order = s.order[1:]
	}
	return id, ""
}

// events returns the run's events from the index from on, waiting a while
// for the first one.
func (s *Server) events(w http.ResponseWriter, r *http.Request, run *reviewapp.Run) {
	from, err := strconv.Atoi(r.URL.Query().Get("from"))
	if err != nil || from < 0 {
		writeError(w, http.StatusBadRequest, "from must be an event index")
		return
	}
	timer := time.NewTimer(eventsWait)
	defer timer.Stop()
	for {
		events, changed := run.Events(from)
		done := false
		select {
		case <-run.Done():
			events, _ = run.Events(from)
			done = true
		default:
		}
		if len(events) > 0 || done {
			body := map[string]any{"events": events, "next": from + len(events), "done": done}
			if done {
				body["result"] = run.Result()
			}
			writeJSON(w, http.StatusOK, body)
			return
		}
		select {
		case <-changed:
		case <-timer.C:
			writeJSON(w, http.StatusOK, map[string]any{"events": []reviewapp.Event{}, "next": from, "done": false})
			return
		case <-r.Context().Done():
			return
		}
	}
}

// doctor runs the doctor checks. With "last" it returns the result of the
// last run of this session instead, when there is one.
func (s *Server) doctor(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	sections := s.checked
	s.mu.Unlock()
	if sections == nil || !r.URL.Query().Has("last") {
		sections = s.backend.Doctor(r.Context())
		if r.Context().Err() != nil {
			return
		}
		s.mu.Lock()
		s.checked = sections
		s.mu.Unlock()
	}
	writeJSON(w, http.StatusOK, sections)
}

func (s *Server) source(w http.ResponseWriter, r *http.Request) {
	commit, path := r.URL.Query().Get("commit"), r.URL.Query().Get("path")
	if !commitName.MatchString(commit) || path == "" {
		writeError(w, http.StatusBadRequest, "the request names no file of a commit")
		return
	}
	lines, err := s.backend.Source(r.Context(), commit, path)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string][]string{"lines": lines})
}

// brief answers with the Markdown brief of the saved review in the query, or
// of its finding when the query names one.
func (s *Server) brief(w http.ResponseWriter, r *http.Request) {
	record, finding := r.URL.Query().Get("record"), r.URL.Query().Get("finding")
	if !recordName.MatchString(record) || len(finding) > maxFindingBytes {
		writeError(w, http.StatusBadRequest, "the request names no saved review")
		return
	}
	text, err := s.backend.Brief(r.Context(), record, finding)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	_, _ = io.WriteString(w, text)
}

// maxIgnoreRequestBytes bounds an ignore or reopen request: a key and a
// reason of at most reviewapp.MaxIgnoreReasonBytes, which JSON escapes can
// make six times longer.
const maxIgnoreRequestBytes = 4 << 10

// changeFinding ignores or reopens the tracked finding the request names.
func (s *Server) changeFinding(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var request reviewapp.IgnoreRequest
	ignore := r.URL.Path == "/api/findings/ignore"
	valid := readBody(r, maxIgnoreRequestBytes, &request) && reviewapp.ValidFindingKey(request.Key)
	if ignore {
		_, err := reviewapp.IgnoreReason(request.Reason)
		valid = valid && err == nil
	} else {
		valid = valid && request.Reason == ""
	}
	if !valid {
		writeError(w, http.StatusBadRequest, "the request needs a finding key, and to ignore one a one-line reason of at most "+strconv.Itoa(reviewapp.MaxIgnoreReasonBytes)+" bytes")
		return
	}
	var err error
	if ignore {
		err = s.backend.Ignore(r.Context(), request)
	} else {
		err = s.backend.Reopen(r.Context(), request.Key)
	}
	switch {
	case errors.Is(err, reviewapp.ErrUnknownFinding):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, reviewapp.ErrNotIgnored), errors.Is(err, reviewapp.ErrBaseSideFinding), errors.Is(err, reviewapp.ErrLinesUnknown):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]bool{"ignored": ignore})
	}
}

// maxLearningRequestBytes bounds a request that adds a learning: a review, a
// finding, a text of at most learning.MaxTextBytes and at most
// learning.MaxPaths globs of pathglob.MaxBytes, which JSON escapes can make six
// times longer.
const maxLearningRequestBytes = 32 << 10

func (s *Server) listLearnings(w http.ResponseWriter, r *http.Request) {
	learnings, err := s.backend.Learnings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string][]learning.Learning{"learnings": learnings})
}

// addLearning keeps the text you wrote in a finding's discussion as a
// learning.
func (s *Server) addLearning(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var request reviewapp.LearningRequest
	valid := readBody(r, maxLearningRequestBytes, &request) && recordName.MatchString(request.RecordID) && request.Finding != "" && len(request.Finding) <= maxFindingBytes && learning.Paths(request.Paths) == nil
	if _, err := learning.Text(request.Text); err != nil {
		valid = false
	}
	if !valid {
		writeError(w, http.StatusBadRequest, "the request needs a saved review, a finding, a text of at most "+strconv.Itoa(learning.MaxTextBytes)+" bytes and at most "+strconv.Itoa(learning.MaxPaths)+" relative path globs")
		return
	}
	saved, err := s.backend.SaveLearning(r.Context(), request)
	if err != nil {
		writeLearningError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

// changeLearning enables, disables or removes the learning the request
// names.
func (s *Server) changeLearning(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var request struct {
		ID string `json:"id"`
	}
	if !readBody(r, maxIgnoreRequestBytes, &request) || !learning.ValidID(request.ID) {
		writeError(w, http.StatusBadRequest, "the request needs a learning id, L- and 8 hex digits")
		return
	}
	command := strings.TrimPrefix(r.URL.Path, "/api/learnings/")
	if err := s.backend.ChangeLearning(r.Context(), request.ID, command); err != nil {
		writeLearningError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": request.ID})
}

// writeLearningError answers a change to the learnings that failed.
func writeLearningError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, learning.ErrUnknown):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, learning.ErrFull), errors.Is(err, learning.ErrIDUsed):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, learning.ErrTextEmpty), errors.Is(err, learning.ErrTextLong), errors.Is(err, learning.ErrTextNotText), errors.Is(err, learning.ErrPaths):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// serveFile serves the page and its hashed assets, which hold no data.
func (s *Server) serveFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	name := ""
	switch {
	case r.URL.Path == "/":
		name = "index.html"
		w.Header().Set("Cache-Control", "no-store")
	case assetName.MatchString(r.URL.Path) || r.URL.Path == "/favicon.svg":
		name = strings.TrimPrefix(r.URL.Path, "/")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	default:
		http.NotFound(w, r)
		return
	}
	content, err := fs.ReadFile(s.files, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch {
	case strings.HasSuffix(name, ".html"):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case strings.HasSuffix(name, ".js"):
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case strings.HasSuffix(name, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(name, ".svg"):
		w.Header().Set("Content-Type", "image/svg+xml")
	}
	_, _ = w.Write(content)
}

func setHeaders(h http.Header) {
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; font-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func randomID() string {
	value := make([]byte, 8)
	_, _ = rand.Read(value)
	return hex.EncodeToString(value)
}
