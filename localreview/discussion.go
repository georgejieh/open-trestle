package localreview

import (
	"context"

	"github.com/georgejieh/open-trestle/artifact"
	"github.com/georgejieh/open-trestle/controlplane"
	modelhandler "github.com/georgejieh/open-trestle/handlers/model"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/runtimecatalog"
)

// The statuses of a finding discussion turn.
const (
	DiscussionAnswered = "answered"
	// DiscussionUnavailable is a saved finding whose lines, or a source its
	// verdict cites, the rebuilt context does not hold, for example after the
	// setup's models or the repository index changed.
	DiscussionUnavailable = "unavailable"
	DiscussionRefused     = "refused"
	DiscussionFailed      = "failed"
	DiscussionCanceled    = "canceled"
)

// FailureDetailCheckerProposedFinding records that no checker route the setup
// allows is independent of the route that proposed the finding.
const FailureDetailCheckerProposedFinding = "checker_proposed_finding"

// DiscussionResult is how one finding discussion turn ended. Only an
// answered turn has an outcome, a rationale and an answer, which are the
// checker's model text. Detail names a known cause of a refusal or failure,
// such as FailureDetailRouteContextInsufficient. Tokens, set on an answered
// turn, sums the usage and estimates of every dispatch its run sent, as its
// cost does.
type DiscussionResult struct {
	Status    string
	Detail    string
	Outcome   review.VerificationOutcome
	Rationale string
	Answer    string
	Tokens    TokenCount
}

// Discuss runs the prepared turn of a session NewDiscussionSession made and
// reads the checker's answer from the run's own records.
func (s *Session) Discuss(ctx context.Context, prepared runtimecatalog.PreparedReviewRun) (DiscussionResult, error) {
	if s == nil || !s.discussing {
		return DiscussionResult{Status: DiscussionFailed}, ErrInvalidSession
	}
	result, err := s.Run(ctx, prepared)
	if err != nil {
		return DiscussionResult{Status: DiscussionFailed}, err
	}
	if result.wire.RunStatus == "not_opened" {
		switch result.wire.Status {
		case "canceled":
			return DiscussionResult{Status: DiscussionCanceled}, nil
		case "refused":
			return DiscussionResult{Status: DiscussionRefused}, nil
		}
		return DiscussionResult{Status: DiscussionFailed}, nil
	}
	cleanup, stop := context.WithTimeout(context.Background(), localReadbackTimeout(s.options.Timeout))
	defer stop()
	plan, state, err := s.coordinator.Resume(cleanup, prepared.Plan().Scope())
	if err != nil || plan.Identity() != prepared.Plan().Identity() {
		return DiscussionResult{Status: DiscussionFailed}, ErrInvalidResult
	}
	switch state.Status() {
	case controlplane.ReviewRunSucceeded:
		task, ok := state.Task("verification")
		if !ok || task.Status() != controlplane.TaskRuntimeSucceeded {
			return DiscussionResult{Status: DiscussionFailed}, ErrInvalidResult
		}
		value, err := s.store.Get(cleanup, prepared.Plan().Scope(), task.OutputIdentity(), s.options.Clock.Now())
		if err != nil || value.Protection() != artifact.ProtectionProcessPrivate || value.Classification() != s.classification {
			return DiscussionResult{Status: DiscussionFailed}, ErrInvalidResult
		}
		answer, err := modelhandler.ParseDiscussionResultArtifact(value)
		if err != nil {
			return DiscussionResult{Status: DiscussionFailed}, ErrInvalidResult
		}
		return DiscussionResult{Status: DiscussionAnswered, Outcome: answer.Outcome, Rationale: answer.Rationale, Answer: answer.Answer, Tokens: s.routeFailures.observedTokens()}, nil
	case controlplane.ReviewRunCanceled:
		return DiscussionResult{Status: DiscussionCanceled}, nil
	}
	// The context task fails this way when the change no longer has lines of
	// the finding or a cited source cannot be rebuilt, and the candidates task
	// when no source holds the lines.
	for _, key := range []string{"context", "candidates"} {
		if task, ok := state.Task(key); ok && task.Status() == controlplane.TaskRuntimeFailed && task.Failure() == controlplane.RunFailureInvalidInput {
			return DiscussionResult{Status: DiscussionUnavailable}, nil
		}
	}
	turn := DiscussionResult{Status: DiscussionFailed}
	if state.Failure() == controlplane.RunFailurePolicy || state.Failure() == controlplane.RunFailureResourceLimit {
		turn.Status = DiscussionRefused
	}
	if task, ok := state.Task("verification"); ok && task.Status() == controlplane.TaskRuntimeFailed && task.FailureReason() == controlplane.TaskFailureReasonModelOutputInvalid {
		turn.Detail = FailureDetailModelOutputInvalid
	} else if s.routeFailures.checkerProposed() {
		turn.Detail = FailureDetailCheckerProposedFinding
	} else if _, ok := s.routeFailures.contextShortfall(); ok {
		turn.Detail = FailureDetailRouteContextInsufficient
	} else if detail, ok := s.routeFailures.providerRefusal(state.Failure()); ok {
		turn.Detail = detail
	}
	return turn, nil
}
