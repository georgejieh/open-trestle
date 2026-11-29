package localreview

import (
	"bytes"
	"context"
	"testing"

	"github.com/georgejieh/open-trestle/internal/review"
)

const rmDiscussionAnswer = "Consume still passes zero, so the division panics."

func rmSavedFinding() review.RecordedFinding {
	return review.RecordedFinding{Title: "Zero-valued caller now panics", Claim: "Consume passes zero to Changed after removal of the division guard.", Category: "correctness", Severity: review.SeverityHigh, Path: "a.go", StartLine: 2, EndLine: 2}
}

func rmDiscussionSession(t *testing.T, options SessionOptions, finding review.RecordedFinding, message string) *Session {
	t.Helper()
	discussion, err := review.NewDiscussion(message, true, []review.DiscussionTurn{{Message: "Why is this a bug?", Answer: "The guard for zero was removed.", Outcome: review.VerificationVerified}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewDiscussionSession(options, finding, discussion)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rmClose(t, s) })
	return s
}

// A turn rebuilds the review's context, never sends the finder's request, and
// sends the checker one request with the saved finding and the message; the
// checker's verdict and answer come back.
func TestDiscussionSendsOnlyTheCheckerRequest(t *testing.T) {
	f := newRmModelFixture(t, rmModelFixtureOptions{verificationMode: "rejected"})
	s := rmDiscussionSession(t, rmOptions(t, f, rmNewClock()), rmSavedFinding(), "Callers never pass zero.")
	turn, err := s.Discuss(context.Background(), rmPrepare(t, s, f, "discussion"))
	if err != nil || turn.Status != DiscussionAnswered || turn.Outcome != review.VerificationRejected || turn.Answer != rmDiscussionAnswer || turn.Rationale == "" {
		t.Fatalf("turn = %+v, %v", turn, err)
	}
	generations, _ := f.generation.snapshot()
	verifications, captures := f.verification.snapshot()
	if generations != 0 || verifications != 1 || len(captures) != 1 {
		t.Fatalf("%d finder and %d checker requests", generations, verifications)
	}
	packet := captures[0].Packet
	if packet.Task != "finding_discussion" || len(packet.Candidates) != 1 || !bytes.Contains(packet.Discussion, []byte(`"request":"recheck","message":"Callers never pass zero."`)) || !bytes.Contains(packet.Discussion, []byte(`"answer":"The guard for zero was removed.","verdict":"verified"`)) {
		t.Fatalf("checker request: task %s, discussion %s", packet.Task, packet.Discussion)
	}
	if spent := s.SpendObservation(); spent.RequestsSent != 1 {
		t.Fatalf("spend = %+v", spent)
	}
}

// Without an approved route independent of the finder's, the turn is refused
// and nothing is sent: a discussion never falls back to the finder's model.
func TestDiscussionNeedsAnIndependentChecker(t *testing.T) {
	f := newRmModelFixture(t, rmModelFixtureOptions{verifierPending: true})
	s := rmDiscussionSession(t, rmOptions(t, f, rmNewClock()), rmSavedFinding(), "Callers never pass zero.")
	turn, err := s.Discuss(context.Background(), rmPrepare(t, s, f, "independence"))
	if err != nil || turn.Status != DiscussionRefused {
		t.Fatalf("turn = %+v, %v", turn, err)
	}
	rmNoCalls(t, f)
}

// A saved finding whose lines no source of the rebuilt context holds sends
// nothing, and a discussion session refuses check runs and an empty turn.
func TestDiscussionOfAFindingNotInTheSources(t *testing.T) {
	f := newRmModelFixture(t, rmModelFixtureOptions{})
	finding := rmSavedFinding()
	finding.StartLine, finding.EndLine = 40, 41
	s := rmDiscussionSession(t, rmOptions(t, f, rmNewClock()), finding, "Is this still a problem?")
	turn, err := s.Discuss(context.Background(), rmPrepare(t, s, f, "unavailable"))
	if err != nil || turn.Status != DiscussionUnavailable {
		t.Fatalf("turn = %+v, %v", turn, err)
	}
	rmNoCalls(t, f)
	options := rmOptions(t, f, rmNewClock())
	if _, err := NewDiscussionSession(options, rmSavedFinding(), review.Discussion{}); err == nil {
		t.Fatal("a session took an empty discussion")
	}
	runs, err := review.NewCheckRuns(f.base, f.head, review.CheckRunsChangedOnly, []review.CheckRun{{Name: "go test ./p", State: review.CheckRunRan, Tests: 1}})
	if err != nil {
		t.Fatal(err)
	}
	options.CheckRuns = &runs
	discussion, _ := review.NewDiscussion("Why?", false, nil)
	if _, err := NewDiscussionSession(options, rmSavedFinding(), discussion); err == nil {
		t.Fatal("a discussion session took check runs")
	}
	if session := rmSession(t, rmOptions(t, f, rmNewClock())); session.discussing {
		t.Fatal("a review session is a discussion session")
	}
}
