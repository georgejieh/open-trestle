package webui

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// turn is one message about a finding on its way to the checker. The server
// keeps it when it has ended, so a page that loads later sees how. request,
// started and done never change, result is set before done is closed, and
// stopping is guarded by the server's mu.
type turn struct {
	id       string
	request  reviewapp.DiscussionRequest
	started  time.Time
	cancel   context.CancelFunc
	done     chan struct{}
	result   reviewapp.DiscussionResult
	stopping bool
}

// turnState is a turn as the page reads it; Result is nil while it runs.
type turnState struct {
	ID        string                      `json:"id"`
	Request   reviewapp.DiscussionRequest `json:"request"`
	StartedAt time.Time                   `json:"started_at"`
	Stopping  bool                        `json:"stopping,omitempty"`
	Result    *reviewapp.DiscussionResult `json:"result,omitempty"`
}

func (t *turn) ended() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

// state is how the turn stands. The caller holds the server's mu.
func (t *turn) state() turnState {
	state := turnState{ID: t.id, Request: t.request, StartedAt: t.started, Stopping: t.stopping}
	if t.ended() {
		state.Result = &t.result
	}
	return state
}

// lastTurn is the newest turn, the only one that may be running, or nil. The
// caller holds mu.
func (s *Server) lastTurn() *turn {
	if len(s.turns) == 0 {
		return nil
	}
	return s.turns[len(s.turns)-1]
}

// startTurn sends a message about a finding. One turn runs at a time.
func (s *Server) startTurn(w http.ResponseWriter, r *http.Request) {
	var request reviewapp.DiscussionRequest
	if !readRequest(r, &request) || request.RecordID == "" || request.Finding == "" || strings.TrimSpace(request.Message) == "" {
		writeError(w, http.StatusBadRequest, "the message is not a valid request")
		return
	}
	state, refusal := s.beginTurn(request)
	if refusal != "" {
		writeError(w, http.StatusConflict, refusal)
		return
	}
	writeJSON(w, http.StatusCreated, state)
}

// beginTurn sends the message and returns its turn, or why it does not.
func (s *Server) beginTurn(request reviewapp.DiscussionRequest) (state turnState, refusal string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if last := s.lastTurn(); last != nil && !last.ended() {
		return turnState{}, "the checker is answering another message"
	}
	if s.savingSetup() {
		return turnState{}, "the setup is being saved. Send your message when saving has finished"
	}
	ctx, cancel := context.WithCancel(s.ctx)
	started := &turn{id: randomID(), request: request, started: time.Now().UTC(), cancel: cancel, done: make(chan struct{})}
	go func() {
		defer cancel()
		defer close(started.done)
		started.result = s.backend.Discuss(ctx, request)
	}()
	s.turns = append(s.turns, started)
	if len(s.turns) > keptRuns {
		s.turns = s.turns[len(s.turns)-keptRuns:]
	}
	return started.state(), ""
}

// listTurns returns the turns of this session that the server remembers,
// oldest first.
func (s *Server) listTurns(w http.ResponseWriter) {
	s.mu.Lock()
	states := make([]turnState, 0, len(s.turns))
	for _, turn := range s.turns {
		states = append(states, turn.state())
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string][]turnState{"turns": states})
}

// serveTurn returns the turn id, waiting a while for it to end, or stops it.
func (s *Server) serveTurn(w http.ResponseWriter, r *http.Request, id string, cancel bool) {
	s.mu.Lock()
	var found *turn
	for _, turn := range s.turns {
		if turn.id == id {
			found = turn
		}
	}
	if found != nil && cancel && r.Method == http.MethodPost {
		found.stopping = true
		found.cancel()
	}
	s.mu.Unlock()
	switch {
	case found == nil:
		writeError(w, http.StatusNotFound, "no such message")
		return
	case cancel && r.Method == http.MethodPost:
		writeJSON(w, http.StatusAccepted, map[string]bool{"canceling": true})
		return
	case cancel || r.Method != http.MethodGet:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	timer := time.NewTimer(eventsWait)
	defer timer.Stop()
	select {
	case <-found.done:
	case <-timer.C:
	case <-r.Context().Done():
		return
	}
	s.mu.Lock()
	state := found.state()
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, state)
}
