// Package reviewapp holds what the terminal app and the local web UI share:
// the events of a running review, the run that collects them, and a
// finished review as a person reads it. The trestle command implements the
// operations; this package has no terminal, network or file access.
package reviewapp

import (
	"context"
	"sync"
	"time"
)

// EventKind names one kind of review event.
type EventKind string

const (
	// EventStage starts a stage, such as "Repository checks"; Reviewer
	// names the reviewer it belongs to, if any.
	EventStage EventKind = "stage"
	// EventStageDone ends the current stage after Seconds.
	EventStageDone EventKind = "stage_done"
	// EventReviewers sets how many reviewers the review runs (Total).
	EventReviewers EventKind = "reviewers"
	// EventReviewerStarted and EventReviewerDone bracket one reviewer.
	EventReviewerStarted EventKind = "reviewer_started"
	EventReviewerDone    EventKind = "reviewer_done"
	// EventRequest is a model request of a reviewer: Request is "finder",
	// "checker" or "model", and Retry is set for a request sent again.
	EventRequest EventKind = "request"
	// EventNotice is a line the review would print on standard error, such
	// as a spending warning.
	EventNotice EventKind = "notice"
)

// Event is one step of a running review.
type Event struct {
	Kind     EventKind `json:"kind"`
	At       time.Time `json:"at"`
	Stage    string    `json:"stage,omitempty"`
	Reviewer string    `json:"reviewer,omitempty"`
	Request  string    `json:"request,omitempty"`
	Retry    bool      `json:"retry,omitempty"`
	Total    int       `json:"total,omitempty"`
	Seconds  float64   `json:"seconds,omitempty"`
	Text     string    `json:"text,omitempty"`
}

// Run is one review in progress. Its events are kept in order, so a front
// end that starts watching late, or reconnects, reads them from any index.
type Run struct {
	mu      sync.Mutex
	events  []Event
	changed chan struct{}
	done    chan struct{}
	result  Result
	cancel  context.CancelFunc
	now     func() time.Time
}

// NewRun returns a run that cancel stops.
func NewRun(cancel context.CancelFunc) *Run {
	return &Run{changed: make(chan struct{}), done: make(chan struct{}), cancel: cancel, now: time.Now}
}

// Emit adds an event. It never blocks.
func (r *Run) Emit(event Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if event.At.IsZero() {
		event.At = r.now()
	}
	r.events = append(r.events, event)
	close(r.changed)
	r.changed = make(chan struct{})
}

// Events returns the events from index from on, and a channel that is
// closed when another event arrives or the run finishes.
func (r *Run) Events(from int) ([]Event, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	from = min(max(from, 0), len(r.events))
	return append([]Event(nil), r.events[from:]...), r.changed
}

// Finish records the result and ends the run. Only the first call counts.
func (r *Run) Finish(result Result) {
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case <-r.done:
		return
	default:
	}
	r.result = result
	close(r.done)
	close(r.changed)
	r.changed = make(chan struct{})
}

// Done is closed when the run has finished.
func (r *Run) Done() <-chan struct{} { return r.done }

// Result is the run's result; it is zero until Done is closed.
func (r *Run) Result() Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.result
}

// Cancel stops the review, as Ctrl-C does. Requests already sent are still
// recorded.
func (r *Run) Cancel() {
	if r.cancel != nil {
		r.cancel()
	}
}

// Result is how a review ended. Code is the exit code `trestle review`
// would return. Problem is set when no review started, for example without
// a setup, with Hint naming the command that fixes it. Review is set when a
// review ran.
type Result struct {
	Code int `json:"code"`
	// RecordID names the review in the history, when it was saved.
	RecordID string  `json:"record_id,omitempty"`
	Problem  string  `json:"problem,omitempty"`
	Hint     string  `json:"hint,omitempty"`
	Review   *Review `json:"review,omitempty"`
}

// Review is a finished review as a person reads it.
type Review struct {
	Status string `json:"status"`
	CI     string `json:"ci"`
	// Finished is false when the run stopped before the end; Failure and
	// FailureHint then say why.
	Finished    bool     `json:"finished"`
	Failure     string   `json:"failure,omitempty"`
	FailureHint string   `json:"failure_hint,omitempty"`
	Base        string   `json:"base"`
	Head        string   `json:"head"`
	Reviewers   []string `json:"reviewers,omitempty"`
	// Unfinished names reviewers that did not finish, with why.
	Unfinished  []string     `json:"unfinished,omitempty"`
	Findings    []Finding    `json:"findings"`
	Regressions []Regression `json:"regressions,omitempty"`
	ModelChecks []ModelCheck `json:"model_checks,omitempty"`
	Omitted     uint32       `json:"omitted,omitempty"`
	// CostMicroUSD is the cost the provider reported, when CostKnown.
	CostMicroUSD uint64 `json:"cost_micro_usd"`
	CostKnown    bool   `json:"cost_known"`
	// Note is the reviewer's note the review sent, if any.
	Note string `json:"note,omitempty"`
}

// Record is a review kept in the repository's review history.
type Record struct {
	ID         string    `json:"id"`
	RecordedAt time.Time `json:"recorded_at"`
	Review     Review    `json:"review"`
}

// Finding is one confirmed problem. Its text is model output and may quote
// the repository: a front end shows it as plain text, never as markup.
type Finding struct {
	Rank     int    `json:"rank"`
	Identity string `json:"identity"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Claim    string `json:"claim"`
	Category string `json:"category,omitempty"`
	Fix      string `json:"fix,omitempty"`
	Path     string `json:"path"`
	// Side is "head" for lines of the change, "base" for removed lines;
	// HeadLine is then the head line beside the removal, or 0.
	Side           string   `json:"side"`
	StartLine      uint32   `json:"start_line"`
	EndLine        uint32   `json:"end_line"`
	HeadLine       uint32   `json:"head_line,omitempty"`
	PreExisting    bool     `json:"pre_existing,omitempty"`
	UnprovenOrigin bool     `json:"unproven_origin,omitempty"`
	Blocking       bool     `json:"blocking"`
	Reviewers      []string `json:"reviewers,omitempty"`
	AlsoReportedAs []string `json:"also_reported_as,omitempty"`
}

// Regression is a test that passed on base and fails on head.
type Regression struct {
	Check string `json:"check"`
	Test  string `json:"test"`
}

// ModelCheck is a test the checker wrote that showed its finding.
type ModelCheck struct {
	Finding string   `json:"finding"`
	Status  string   `json:"status"`
	Path    string   `json:"path"`
	Content string   `json:"content"`
	Tests   []string `json:"tests"`
}

// ReviewRequest is what a front end asks for. Base and Head are empty for
// the latest change: HEAD against its merge base with the default branch.
// Checks is "run" or "skip", or empty for the answer saved with `trestle
// checks`. Note is the reviewer's note for both models: at most 4 KiB of
// text after trimming, or empty for none.
type ReviewRequest struct {
	Base        string `json:"base,omitempty"`
	Head        string `json:"head,omitempty"`
	Checks      string `json:"checks,omitempty"`
	ModelChecks bool   `json:"model_checks,omitempty"`
	Note        string `json:"note,omitempty"`
}

// Row is one line of a status card: State is "ok", "optional", "attention"
// or "fail", and Next names the commands that fix it.
type Row struct {
	Label string   `json:"label"`
	Value string   `json:"value"`
	State string   `json:"state"`
	Next  []string `json:"next,omitempty"`
}

// Section is a titled group of rows, as `trestle doctor` prints them.
type Section struct {
	Title string `json:"title"`
	Rows  []Row  `json:"rows"`
}

// Home is what a front end shows first for a repository: its name, whether
// it has a usable setup, the change a review would cover, the status rows
// of `trestle status`, and the review history.
type Home struct {
	Title string `json:"title"`
	Ready bool   `json:"ready"`
	// Checks is the saved answer for the repository checks: "allowed",
	// "denied", or empty when it was never given.
	Checks  string   `json:"checks,omitempty"`
	Change  string   `json:"change,omitempty"`
	Rows    []Row    `json:"rows"`
	History []Record `json:"history"`
}
