package webui

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// maxKeyRequestBytes bounds the request that carries an API key: a key of the
// most bytes a model adapter takes, with every character escaped.
const maxKeyRequestBytes = 2*4096 + 64

var setupPath = regexp.MustCompile(`^/api/setup(?:/(answers|key|change|fetch|reload|signin|save|cancel|chatgpt/(?:start|use|status|cancel|sign-out)))?$`)

// setup is the session in progress. Only the request at work (busy) uses the
// session; state is how it stood before, with its name and revision. saving
// is a request that writes, which nothing stops. The server's mu guards the
// fields.
type setup struct {
	session reviewapp.SetupSession
	state   reviewapp.Setup
	cancel  context.CancelFunc
	busy    bool
	saving  bool
	done    chan struct{} // closed when the request at work has ended
}

// setupForm is the form a request was made from.
type setupForm struct {
	Session  string `json:"session"`
	Revision int    `json:"revision"`
}

// setupRequest is the body of a request to a session; each takes some fields.
type setupRequest struct {
	setupForm
	Step     int               `json:"step,omitempty"`
	Answers  map[string]string `json:"answers,omitempty"`
	Setting  string            `json:"setting,omitempty"`
	Value    string            `json:"value,omitempty"`
	Question string            `json:"question,omitempty"`
	Probe    bool              `json:"probe,omitempty"`
}

func (s *Server) serveSetup(w http.ResponseWriter, r *http.Request, action string) {
	switch {
	case action == "" && r.Method == http.MethodGet:
		writeSetup(w, s.setupState())
	case r.Method != http.MethodPost:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	case action == "":
		s.openSetup(w, r)
	case action == "cancel":
		s.cancelSetup(w, r)
	case action == "key":
		s.enterKey(w, r)
	default:
		var request setupRequest
		if !readRequest(r, &request) {
			writeError(w, http.StatusBadRequest, "the setup request is not valid")
			return
		}
		// A change to a saved setup is written at once; starting its steps is
		// not. A ChatGPT sign-out ends the sign-in that reviews use.
		saves := action == "save" || action == "change" && request.Setting != "route" || action == "chatgpt/sign-out"
		s.workOnSetup(w, r, request.setupForm, func(string) bool { return saves }, func(session reviewapp.SetupSession) error {
			if chatGPT, found := strings.CutPrefix(action, "chatgpt/"); found {
				return session.ChatGPT(chatGPT, request.Value)
			}
			switch action {
			case "answers":
				return session.Answer(request.Step, request.Answers)
			case "change":
				return session.Change(request.Setting, request.Value)
			case "fetch":
				return session.Fetch(request.Question)
			case "reload":
				return session.Reload()
			case "signin":
				return session.CheckSignin()
			}
			return session.Save(request.Probe)
		})
	}
}

// setupState is the state of the session, or nil without one.
func (s *Server) setupState() *reviewapp.Setup {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.setup == nil {
		return nil
	}
	state := s.setup.state
	state.Busy = s.setup.busy
	return &state
}

func writeSetup(w http.ResponseWriter, state *reviewapp.Setup) {
	writeJSON(w, http.StatusOK, map[string]*reviewapp.Setup{"setup": state})
}

// openSetup starts a session. There is one at a time; one that has saved
// makes room for the next.
func (s *Server) openSetup(w http.ResponseWriter, r *http.Request) {
	opening, done, refusal := s.beginSetup()
	if refusal != "" {
		writeError(w, http.StatusConflict, refusal)
		return
	}
	s.awaitSetup(w, r, opening, done, nil)
}

func (s *Server) beginSetup() (opening *setup, done chan struct{}, refusal string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.setup != nil && (s.setup.busy || s.setup.state.Phase != "saved") {
		return nil, nil, "a setup is already in progress, perhaps in another window"
	}
	if s.reviewing() {
		return nil, nil, "a review is running. Open the setup when it has finished"
	}
	s.endSetup()
	ctx, cancel := context.WithCancel(s.ctx)
	done = make(chan struct{})
	opening = &setup{state: reviewapp.Setup{Session: randomID(), Phase: "opening"}, cancel: cancel, busy: true, done: done}
	s.setup = opening
	go s.finishSetupWork(opening, func() error {
		opening.session = s.backend.OpenSetup(ctx)
		return nil
	})
	return opening, done, ""
}

// cancelSetup forgets the session that the request names. A request at work
// is stopped, except one that writes.
func (s *Server) cancelSetup(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Session string `json:"session"`
	}
	if !readRequest(r, &request) {
		writeError(w, http.StatusBadRequest, "the setup request is not valid")
		return
	}
	refusal := func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case s.setup == nil || s.setup.state.Session != request.Session:
			return endedSetup
		case s.savingSetup():
			return "the setup is being saved and cannot be canceled now"
		}
		s.endSetup()
		return ""
	}()
	if refusal != "" {
		writeError(w, http.StatusConflict, refusal)
		return
	}
	writeSetup(w, nil)
}

// endedSetup refuses a request for a session that is over.
const endedSetup = "this setup was closed, perhaps in another window. Open the setup again to continue"

// endSetup forgets the session; a request at work closes it when it ends. The
// caller holds mu.
func (s *Server) endSetup() {
	if s.setup == nil {
		return
	}
	s.setup.cancel()
	if !s.setup.busy {
		s.setup.session.Close()
	}
	s.setup = nil
}

// enterKey takes an API key. Nothing of the body is in an answer.
func (s *Server) enterKey(w http.ResponseWriter, r *http.Request) {
	var request struct {
		setupForm
		Key string `json:"key"`
	}
	if !readBody(r, maxKeyRequestBytes, &request) || request.Key == "" {
		writeError(w, http.StatusBadRequest, "the key request is not valid")
		return
	}
	// A key for a saved setup is written at once.
	saves := func(phase string) bool { return phase == "choose" }
	s.workOnSetup(w, r, request.setupForm, saves, func(session reviewapp.SetupSession) error {
		return session.EnterKey(request.Key)
	})
}

// workOnSetup runs one request on the session, for the form the page shows,
// and answers with the new state. saves tells from the session's phase whether
// the request writes. The work goes on when the page leaves.
func (s *Server) workOnSetup(w http.ResponseWriter, r *http.Request, form setupForm, saves func(phase string) bool, work func(reviewapp.SetupSession) error) {
	var err error
	current, done, refusal := s.beginSetupWork(form, saves, func(session reviewapp.SetupSession) error {
		err = work(session)
		return err
	})
	if refusal != "" {
		writeError(w, http.StatusConflict, refusal)
		return
	}
	s.awaitSetup(w, r, current, done, &err)
}

func (s *Server) beginSetupWork(form setupForm, saves func(phase string) bool, work func(reviewapp.SetupSession) error) (current *setup, done chan struct{}, refusal string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current = s.setup
	if current == nil || current.state.Session != form.Session {
		return nil, nil, endedSetup
	}
	saving := saves(current.state.Phase)
	switch {
	case current.busy:
		return nil, nil, "the setup is still working on your last change. Try again in a moment"
	case current.state.Revision != form.Revision:
		return nil, nil, "the setup was changed in another window. This page now shows the latest version; check it and try again"
	case saving && s.reviewing():
		return nil, nil, "a review is running. Save the setup when the review has finished"
	}
	done = make(chan struct{})
	current.busy, current.saving, current.done = true, saving, done
	go s.finishSetupWork(current, func() error { return work(current.session) })
	return current, done, ""
}

// finishSetupWork runs the request at work and keeps the state it leaves, as
// a new revision unless the request was refused. A session canceled meanwhile
// ends here.
func (s *Server) finishSetupWork(current *setup, work func() error) {
	err := work()
	state := current.session.State()
	s.mu.Lock()
	defer s.mu.Unlock()
	state.Session, state.Revision = current.state.Session, current.state.Revision
	if err == nil {
		state.Revision++
	}
	current.state, current.busy, current.saving = state, false, false
	close(current.done)
	if s.setup != current {
		current.session.Close()
	}
}

// awaitSetup answers with the state of the session the request worked on once
// that has ended, or with its error.
func (s *Server) awaitSetup(w http.ResponseWriter, r *http.Request, current *setup, done <-chan struct{}, err *error) {
	select {
	case <-done:
	case <-r.Context().Done():
		return
	}
	s.mu.Lock()
	over, state := s.setup != current, current.state
	state.Busy = current.busy
	s.mu.Unlock()
	switch {
	case over:
		writeError(w, http.StatusConflict, endedSetup)
	case err != nil && *err != nil:
		writeError(w, http.StatusBadRequest, (*err).Error())
	default:
		writeSetup(w, &state)
	}
}

// savingSetup reports whether a setup is being written. The caller holds mu.
func (s *Server) savingSetup() bool { return s.setup != nil && s.setup.saving }

// reviewing reports whether a review or a discussion turn is running. The
// caller holds mu.
func (s *Server) reviewing() bool {
	if turn := s.lastTurn(); turn != nil && !turn.ended() {
		return true
	}
	run := s.runs[s.current]
	if run == nil {
		return false
	}
	select {
	case <-run.Done():
		return false
	default:
		return true
	}
}
