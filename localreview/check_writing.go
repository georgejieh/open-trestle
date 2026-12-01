package localreview

import (
	"context"
	"errors"

	"github.com/georgejieh/open-trestle/artifact"
	"github.com/georgejieh/open-trestle/controlplane"
	modelhandler "github.com/georgejieh/open-trestle/handlers/model"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/runtimecatalog"
)

// ErrChecksUnavailable is why WriteChecks sent nothing: the session was not
// made with ModelCheckFrameworks, its run did not succeed, or a finding is
// not one its checker verified.
var ErrChecksUnavailable = errors.New("model-written checks unavailable")

// WriteChecks asks the checker of the session's finished run for a
// model-written check of each verified finding that findings name (a
// report finding's SourceIdentity), in that order and at most
// review.MaxAuthoredChecks, which the caller chose. Each is a check
// authoring request of its own on the route that verified the finding,
// recorded in the run's audit ledger. It returns the run's result read
// again, so its token usage and cost count these requests, with the tests
// written and the findings whose test was not written, with why. When the
// result cannot be read again it returns the zero Result. A request that
// fails never changes a verdict. It fails, before anything is sent, with
// ErrChecksUnavailable, ErrSessionClosed or ErrSessionBusy.
func (s *Session) WriteChecks(ctx context.Context, prepared runtimecatalog.PreparedReviewRun, findings []string) (Result, []review.AuthoredCheck, []review.UnwrittenCheck, error) {
	if s == nil || ctx == nil || prepared.Validate() != nil || s.checkWriter == nil || len(findings) == 0 || len(findings) > review.MaxAuthoredChecks {
		return Result{}, nil, nil, ErrChecksUnavailable
	}
	scope := prepared.Plan().Scope()
	s.mu.Lock()
	if s.closed || s.closing {
		s.mu.Unlock()
		return Result{}, nil, nil, ErrSessionClosed
	}
	if s.active || s.blocked || !s.admitted[scope.Identity()] {
		s.mu.Unlock()
		return Result{}, nil, nil, ErrSessionBusy
	}
	execution, cancel := context.WithTimeout(ctx, s.options.Timeout)
	done := make(chan struct{})
	s.cancel, s.done, s.active = cancel, done, true
	s.mu.Unlock()
	defer func() { cancel(); s.mu.Lock(); s.active = false; close(done); s.mu.Unlock() }()
	plan, state, err := s.coordinator.Resume(execution, scope)
	if err != nil || plan.Identity() != prepared.Plan().Identity() || state.Status() != controlplane.ReviewRunSucceeded {
		return Result{}, nil, nil, ErrChecksUnavailable
	}
	now := s.options.Clock.Now()
	output := func(key string) (artifact.Artifact, error) {
		task, ok := state.Task(key)
		if !ok || task.Status() != controlplane.TaskRuntimeSucceeded {
			return artifact.Artifact{}, ErrChecksUnavailable
		}
		return s.store.Get(execution, scope, task.OutputIdentity(), now)
	}
	inputArtifact, inputErr := output("context")
	generationArtifact, generationErr := output("candidates")
	verificationArtifact, verificationErr := output("verification")
	if inputErr != nil || generationErr != nil || verificationErr != nil {
		return Result{}, nil, nil, ErrChecksUnavailable
	}
	input, err := modelhandler.ParseGenerationInput(inputArtifact.Payload())
	if err != nil {
		return Result{}, nil, nil, ErrChecksUnavailable
	}
	contextArtifact, err := s.store.Get(execution, scope, input.ContextArtifactIdentity(), now)
	if err != nil {
		return Result{}, nil, nil, ErrChecksUnavailable
	}
	// The requests retry a rate limit as the verification task does.
	retryDelay := uint32(0)
	for _, definition := range prepared.Plan().Tasks() {
		if definition.Key() == "verification" {
			retryDelay = definition.RetryDelayMilliseconds()
		}
	}
	checks, unwritten, err := s.checkWriter.Write(execution, scope, retryDelay, verificationArtifact, generationArtifact, inputArtifact, contextArtifact, findings)
	if err != nil {
		return Result{}, nil, nil, ErrChecksUnavailable
	}
	// Detached context is readback only, as after a run.
	cleanup, stop := context.WithTimeout(context.Background(), localReadbackTimeout(s.options.Timeout))
	defer stop()
	result, err := s.readResult(cleanup, prepared, state)
	if err != nil {
		return Result{}, checks, unwritten, nil
	}
	return result, checks, unwritten, nil
}
