package localreview

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/georgejieh/da-yu/controlplane"
	contexthandler "github.com/georgejieh/da-yu/handlers/context"
	"github.com/georgejieh/da-yu/internal/gateway"
	"github.com/georgejieh/da-yu/internal/review"
)

const rmDiscussionAnswer = "Consume still passes zero, so the division panics."

func rmSavedFinding() review.RecordedFinding {
	return review.RecordedFinding{Title: "Zero-valued caller now panics", Claim: "Consume passes zero to Changed after removal of the division guard.", Category: "correctness", Severity: review.SeverityHigh, Path: "a.go", StartLine: 2, EndLine: 2}
}

// rmFinders is the recorded route of the fixture's adapter.
func rmFinders(t *testing.T, options SessionOptions, adapter string) []gateway.RecordedRoute {
	t.Helper()
	for _, candidate := range options.Inventory.Candidates() {
		record := candidate.ResolvedRecord().RouteRegistryRecord()
		if route := record.RouteCandidateDeclaration().RouteCapabilityDeclaration().RouteReference(); route.AdapterID() == adapter {
			return []gateway.RecordedRoute{{RecordIdentity: record.Identity(), Route: route}}
		}
	}
	t.Fatalf("no route of %s", adapter)
	return nil
}

func rmDiscussionSession(t *testing.T, options SessionOptions, finding review.RecordedFinding, message string) *Session {
	t.Helper()
	discussion, err := review.NewDiscussion(message, true, []review.DiscussionTurn{{Message: "Why is this a bug?", Answer: "The guard for zero was removed.", Outcome: review.VerificationVerified}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewDiscussionSession(options, finding, rmFinders(t, options, "adapter-a"), discussion)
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
	if _, err := NewDiscussionSession(options, rmSavedFinding(), rmFinders(t, options, "adapter-a"), review.Discussion{}); err == nil {
		t.Fatal("a session took an empty discussion")
	}
	runs, err := review.NewCheckRuns(f.base, f.head, review.CheckRunsChangedOnly, []review.CheckRun{{Name: "go test ./p", State: review.CheckRunRan, Tests: 1}})
	if err != nil {
		t.Fatal(err)
	}
	options.CheckRuns = &runs
	discussion, _ := review.NewDiscussion("Why?", false, nil)
	if _, err := NewDiscussionSession(options, rmSavedFinding(), rmFinders(t, options, "adapter-a"), discussion); err == nil {
		t.Fatal("a discussion session took check runs")
	}
	options.CheckRuns = nil
	if _, err := NewDiscussionSession(options, rmSavedFinding(), nil, discussion); err == nil {
		t.Fatal("a discussion session took a finding without its finders")
	}
	if session := rmSession(t, rmOptions(t, f, rmNewClock())); session.discussing {
		t.Fatal("a review session is a discussion session")
	}
}

// The checker must be independent of the model that proposed the finding, not
// only of the setup's current finder: with the two routes swapped after the
// review, the original finder never checks its own proposal.
func TestDiscussionAfterTheRoutesSwap(t *testing.T) {
	f := newRmModelFixture(t, rmModelFixtureOptions{})
	s := rmSession(t, rmOptions(t, f, rmNewClock()))
	result, err := s.Run(context.Background(), rmPrepare(t, s, f, "review"))
	if err != nil || result.wire.RunStatus != "succeeded" {
		t.Fatalf("review: %v", err)
	}
	report, err := result.Report()
	if err != nil {
		t.Fatal(err)
	}
	finders := rmFinders(t, s.options, "adapter-a")
	if finders[0].RecordIdentity != report.GenerationRoute || len(report.Findings) != 1 {
		t.Fatalf("the review's finder is %s", report.GenerationRoute)
	}
	generations, _ := f.generation.snapshot()
	verifications, _ := f.verification.snapshot()
	content, err := os.ReadFile(f.policyPath)
	if err != nil {
		t.Fatal(err)
	}
	var policy map[string]any
	if err := json.Unmarshal(content, &policy); err != nil {
		t.Fatal(err)
	}
	policy["pinned_route_record_identity"], policy["preferred_route_record_identities"] = f.verificationRoute, []string{f.generationRoute}
	if err := os.WriteFile(f.policyPath, rmModelJSON(t, policy), 0o600); err != nil {
		t.Fatal(err)
	}
	discussed := rmDiscussionSession(t, rmOptions(t, f, rmNewClock()), rmSavedFinding(), "Callers never pass zero.")
	turn, err := discussed.Discuss(context.Background(), rmPrepare(t, discussed, f, "swapped"))
	if err != nil || turn.Status != DiscussionRefused || turn.Detail != FailureDetailCheckerProposedFinding || discussed.SpendObservation().RequestsSent != 0 {
		t.Fatalf("turn = %+v, %v", turn, err)
	}
	if after, _ := f.generation.snapshot(); after != generations {
		t.Fatal("the finder was sent a request")
	}
	if after, _ := f.verification.snapshot(); after != verifications {
		t.Fatal("the original checker, now the finder, was sent a request")
	}
}

// A turn sends the finding's own file, the sources its evidence cites and the
// context planned for that file, never the rest of the change.
func TestDiscussionSendsOnlyTheFindingsSource(t *testing.T) {
	const marker, cited = "unrelatedChange", "citedChange"
	otherUse := []byte("package p\nfunc UseOther() int { return Other() }\n")
	f := newRmModelFixture(t, rmModelFixtureOptions{
		extraBase: map[string][]byte{"other.go": []byte("package p\nfunc Other() int {\n\tx := 1\n\treturn x\n}\n"), "otheruse.go": otherUse, "cited.go": []byte("package p\nfunc Cited() int { return 1 }\n"), "AGENTS.md": []byte("Prefer small functions.\n")},
		extraHead: map[string][]byte{"other.go": []byte("package p\nfunc Other() int {\n\tx := 1\n\treturn x + " + marker + "()\n}\n"), "otheruse.go": otherUse, "cited.go": []byte("package p\nfunc Cited() int { return " + cited + "() }\n"), "AGENTS.md": []byte("Prefer small functions.\n")},
	})
	options := rmOptions(t, f, rmNewClock())
	options.ReviewerNote = "Zero is a valid argument."
	s := rmSession(t, options)
	if _, err := s.Run(context.Background(), rmPrepare(t, s, f, "review")); err != nil {
		t.Fatal(err)
	}
	_, reviewed := f.verification.snapshot()
	if len(reviewed) != 1 || !slices.ContainsFunc(reviewed[0].Packet.Sources, func(source rmModelSource) bool { return strings.Contains(source.Content, marker) }) {
		t.Fatal("the review's checker did not receive the whole change")
	}
	finding := rmSavedFinding()
	for _, source := range reviewed[0].Packet.Sources {
		if source.Path == "cited.go" || source.Path == "a.go" {
			finding.Evidence = append(finding.Evidence, source.ID)
		}
	}
	// Without a repository index that plans for one file, the turn plans from
	// its own snapshots, for the same file alone.
	for name, index := range map[string]contexthandler.IndexContextSource{"index": rmIndexSource{}, "snapshot": nil} {
		options = rmOptions(t, f, rmNewClock())
		options.ReviewerNote, options.IndexContext = "Zero is a valid argument.", index
		discussed := rmDiscussionSession(t, options, finding, "Is this still a problem?")
		turn, err := discussed.Discuss(context.Background(), rmPrepare(t, discussed, f, "narrow-"+name))
		if err != nil || turn.Status != DiscussionAnswered {
			t.Fatalf("%s: turn = %+v, %v", name, turn, err)
		}
		_, captures := f.verification.snapshot()
		packet := captures[len(captures)-1].Packet
		paths := []string{}
		for _, source := range packet.Sources {
			paths = append(paths, source.Path+" "+source.Stage)
			if strings.Contains(source.Content, marker) {
				t.Fatalf("%s: an unrelated change was sent in %s", name, source.Path)
			}
		}
		slices.Sort(paths)
		if want := []string{"AGENTS.md repository_context", "a.go changed_hunk", "caller.go direct_reference", "cited.go changed_hunk"}; !slices.Equal(paths, want) {
			t.Fatalf("%s: sources %q, want %q", name, paths, want)
		}
		if !bytes.Contains(packet.StatedIntent, []byte("Zero is a valid argument.")) || len(packet.Candidates) != 1 || len(packet.Candidates[0].Evidence) != 2 {
			t.Fatalf("%s: note or evidence missing: %s, %q", name, packet.StatedIntent, packet.Candidates[0].Evidence)
		}
	}
	// A finding on unchanged code rests on the change its evidence cites.
	finding = review.RecordedFinding{Title: "Consume divides by zero", Claim: "Consume passes zero to Changed.", Category: "correctness", Severity: review.SeverityHigh, Path: "caller.go", StartLine: 2, EndLine: 2}
	for _, source := range reviewed[0].Packet.Sources {
		if source.Path == "a.go" {
			finding.Evidence = []string{source.ID}
		}
	}
	discussed := rmDiscussionSession(t, rmOptions(t, f, rmNewClock()), finding, "Is this still a problem?")
	if turn, err := discussed.Discuss(context.Background(), rmPrepare(t, discussed, f, "unchanged")); err != nil || turn.Status != DiscussionAnswered {
		t.Fatalf("turn about unchanged code = %+v, %v", turn, err)
	}
	finding.Evidence = nil
	discussed = rmDiscussionSession(t, rmOptions(t, f, rmNewClock()), finding, "Is this still a problem?")
	if turn, err := discussed.Discuss(context.Background(), rmPrepare(t, discussed, f, "uncited")); err != nil || turn.Status != DiscussionUnavailable || discussed.SpendObservation().RequestsSent != 0 {
		t.Fatalf("turn about unchanged code without evidence = %+v, %v", turn, err)
	}
}

// A turn keeps every source the finding's verdict cites, whichever file it is
// in, with the review's lines and ID, and nothing else of the change. A cited
// source that cannot be rebuilt refuses the turn before anything is sent.
func TestDiscussionKeepsCitedSources(t *testing.T) {
	long := func(middle string) []byte {
		lines := strings.Repeat("\tx++\n", 12)
		return []byte("package p\nfunc Long(x int) int {\n" + lines + middle + lines + "\treturn x\n}\n")
	}
	short := func(middle string) []byte {
		return []byte("package p\nfunc Short(x int) int {\n\tx++\n\tx++\n\tx++\n\tx++\n" + middle + "\tx++\n\tx++\n\tx++\n\tx++\n\treturn x\n}\n")
	}
	deep := []byte("package p\nfunc Deep() int { return Consume() }\n")
	f := newRmModelFixture(t, rmModelFixtureOptions{
		extraBase: map[string][]byte{"deep.go": deep, "long.go": long("\tx--\n"), "short.go": short("\tx = max(x, 1)\n"), "other.go": []byte("package p\nvar Other = 1\n")},
		extraHead: map[string][]byte{"deep.go": deep, "long.go": long("\tx += 2\n"), "short.go": short(""), "other.go": []byte("package p\nvar Other = 2\n")},
	})
	options := rmOptions(t, f, rmNewClock())
	options.IndexContext = nil
	s := rmSession(t, options)
	if _, err := s.Run(context.Background(), rmPrepare(t, s, f, "review")); err != nil {
		t.Fatal(err)
	}
	_, reviewed := f.verification.snapshot()
	source := func(path, stage string) rmModelSource {
		t.Helper()
		for _, value := range reviewed[0].Packet.Sources {
			if value.Path == path && value.Stage == stage {
				return value
			}
		}
		t.Fatalf("the review sent no %s of %s: %+v", stage, path, reviewed[0].Packet.Sources)
		return rmModelSource{}
	}
	hunk, use, enclosing, removed := source("a.go", "changed_hunk"), source("deep.go", "direct_reference"), source("long.go", "enclosing_symbol"), source("short.go", "removed_lines")
	declared := review.RecordedFinding{Title: "Long adds two", Claim: "Long no longer subtracts.", Category: "correctness", Severity: review.SeverityHigh, Path: "long.go", StartLine: 15, EndLine: 15}
	unchanged := review.RecordedFinding{Title: "Deep panics", Claim: "Deep reaches the division by zero through Consume.", Category: "correctness", Severity: review.SeverityHigh, Path: "deep.go", StartLine: 2, EndLine: 2}
	for name, test := range map[string]struct {
		finding review.RecordedFinding
		cited   []rmModelSource
		want    []string
	}{
		"a use of a use":              {rmSavedFinding(), []rmModelSource{hunk, use}, []string{"a.go changed_hunk", "caller.go direct_reference", "deep.go direct_reference"}},
		"another file's declaration":  {rmSavedFinding(), []rmModelSource{hunk, enclosing}, []string{"a.go changed_hunk", "caller.go direct_reference", "long.go enclosing_symbol"}},
		"another file's deletion":     {rmSavedFinding(), []rmModelSource{hunk, removed}, []string{"a.go changed_hunk", "caller.go direct_reference", "short.go changed_hunk", "short.go removed_lines"}},
		"its own declaration":         {declared, []rmModelSource{enclosing}, []string{"long.go changed_hunk", "long.go enclosing_symbol"}},
		"a finding in a use of a use": {unchanged, []rmModelSource{use}, []string{"deep.go direct_reference"}},
		"it and the changed lines":    {unchanged, []rmModelSource{hunk, use}, []string{"a.go changed_hunk", "caller.go direct_reference", "deep.go direct_reference"}},
	} {
		ids := []string{}
		for _, value := range test.cited {
			ids = append(ids, value.ID)
		}
		slices.Sort(ids)
		test.finding.Evidence = ids
		for source, index := range map[string]contexthandler.IndexContextSource{"index": rmIndexSource{}, "snapshot": nil} {
			options = rmOptions(t, f, rmNewClock())
			options.IndexContext = index
			discussed := rmDiscussionSession(t, options, test.finding, "Is this still a problem?")
			turn, err := discussed.Discuss(context.Background(), rmPrepare(t, discussed, f, rmHash([]byte(name+source))))
			if err != nil || turn.Status != DiscussionAnswered {
				t.Fatalf("%s, %s: turn = %+v, %v", name, source, turn, err)
			}
			_, captures := f.verification.snapshot()
			packet := captures[len(captures)-1].Packet
			sources := []string{}
			for _, value := range packet.Sources {
				sources = append(sources, value.Path+" "+value.Stage)
			}
			slices.Sort(sources)
			if !slices.Equal(sources, test.want) {
				t.Fatalf("%s, %s: sources %q, want %q", name, source, sources, test.want)
			}
			for _, value := range test.cited {
				if !slices.Contains(packet.Sources, value) {
					t.Fatalf("%s, %s: the cited %s of %s changed", name, source, value.Stage, value.Path)
				}
			}
			if len(packet.Candidates) != 1 || !slices.Equal(packet.Candidates[0].Evidence, ids) {
				t.Fatalf("%s, %s: evidence %q, want %q", name, source, packet.Candidates[0].Evidence, ids)
			}
		}
	}
	sent, _ := f.verification.snapshot()
	finding := rmSavedFinding()
	finding.Evidence = []string{hunk.ID, strings.Repeat("0", 64)}
	discussed := rmDiscussionSession(t, rmOptions(t, f, rmNewClock()), finding, "Is this still a problem?")
	prepared := rmPrepare(t, discussed, f, "gone")
	if turn, err := discussed.Discuss(context.Background(), prepared); err != nil || turn.Status != DiscussionUnavailable || discussed.SpendObservation().RequestsSent != 0 {
		t.Fatalf("turn citing a source that is gone = %+v, %v", turn, err)
	}
	_, state, err := discussed.coordinator.Resume(context.Background(), prepared.Plan().Scope())
	if task, _ := state.Task("context"); err != nil || task.Failure() != controlplane.RunFailureInvalidInput {
		t.Fatalf("the context task of a cited source that is gone: %s, %v", task.Failure(), err)
	}
	if after, _ := f.verification.snapshot(); after != sent {
		t.Fatal("a turn citing a source that is gone was sent")
	}
}

// A turn about a file past the memory query limit carries no memory, never
// another file's.
func TestDiscussionMemoryIsOfTheFindingsFile(t *testing.T) {
	options := rmModelFixtureOptions{extraBase: map[string][]byte{}, extraHead: map[string][]byte{}}
	for index := range 12 {
		path := fmt.Sprintf("f%02d.go", index)
		options.extraBase[path] = fmt.Appendf(nil, "package p\nvar F%02d = 1\n", index)
		options.extraHead[path] = fmt.Appendf(nil, "package p\nvar F%02d = 2\n", index)
	}
	f := newRmModelFixture(t, options)
	for _, test := range []struct {
		path     string
		memories int
	}{{"a.go", 1}, {"f11.go", 0}} {
		session, _, _ := rmOpted(t, f, rmNewClock(), []string{"a.go"})
		finding := rmSavedFinding()
		finding.Path = test.path
		discussed := rmDiscussionSession(t, session, finding, "Is this still a problem?")
		turn, err := discussed.Discuss(context.Background(), rmPrepare(t, discussed, f, "memory-"+rmHash([]byte(test.path))))
		if err != nil || turn.Status != DiscussionAnswered {
			t.Fatalf("%s: turn = %+v, %v", test.path, turn, err)
		}
		_, captures := f.verification.snapshot()
		packet := captures[len(captures)-1].Packet
		if len(packet.Memory.Items) != test.memories || len(packet.AdditionalMemory) != 0 {
			t.Fatalf("%s: memory %+v, %+v", test.path, packet.Memory, packet.AdditionalMemory)
		}
	}
}

// A recheck rebuilds the review's whole context, never sends the finder's
// request, and sends the checker one ordinary verification request of the
// saved findings that a source holds; each verdict comes back by the
// finding's index.
func TestRecheckSendsOneVerificationRequest(t *testing.T) {
	f := newRmModelFixture(t, rmModelFixtureOptions{verificationMode: "rejected"})
	s := rmSession(t, rmOptions(t, f, rmNewClock()))
	if _, err := s.Run(context.Background(), rmPrepare(t, s, f, "review")); err != nil {
		t.Fatal(err)
	}
	_, reviewed := f.verification.snapshot()
	finding := rmSavedFinding()
	for _, source := range reviewed[0].Packet.Sources {
		if source.Path == "a.go" || source.Path == "caller.go" {
			finding.Evidence = append(finding.Evidence, source.ID)
		}
	}
	missing := finding
	missing.StartLine, missing.EndLine = 40, 41
	options := rmOptions(t, f, rmNewClock())
	rechecked, err := NewRecheckSession(options, []review.RecordedFinding{missing, finding}, rmFinders(t, options, "adapter-a"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rmClose(t, rechecked) })
	generations, _ := f.generation.snapshot()
	result, err := rechecked.Recheck(context.Background(), rmPrepare(t, rechecked, f, "recheck"))
	if err != nil || result.Status != DiscussionAnswered || len(result.Outcomes) != 1 || result.Outcomes[1] != review.VerificationRejected {
		t.Fatalf("result = %+v, %v", result, err)
	}
	after, _ := f.generation.snapshot()
	verifications, captures := f.verification.snapshot()
	if after != generations || verifications != 2 || len(captures) != 2 {
		t.Fatalf("%d finder and %d checker requests", after-generations, verifications-1)
	}
	if packet := captures[1].Packet; packet.Task != "candidate_verification" || len(packet.Candidates) != 1 || packet.Discussion != nil {
		t.Fatalf("checker request: task %s, %d candidates, discussion %s", packet.Task, len(packet.Candidates), packet.Discussion)
	}
	if rechecked.discussing || !rechecked.rechecking {
		t.Fatal("a recheck session is not marked as one")
	}
}

// A recheck session refuses no finding, more than 16, findings without their
// finders and check runs; one whose findings no source holds sends nothing.
func TestRecheckSessionBounds(t *testing.T) {
	f := newRmModelFixture(t, rmModelFixtureOptions{})
	options := rmOptions(t, f, rmNewClock())
	finders := rmFinders(t, options, "adapter-a")
	for name, findings := range map[string][]review.RecordedFinding{"none": nil, "seventeen": slices.Repeat([]review.RecordedFinding{rmSavedFinding()}, review.MaxRecordedCandidates+1)} {
		if _, err := NewRecheckSession(options, findings, finders); err == nil {
			t.Fatalf("%s: a recheck session was made", name)
		}
	}
	if _, err := NewRecheckSession(options, []review.RecordedFinding{rmSavedFinding()}, nil); err == nil {
		t.Fatal("a recheck session took findings without their finders")
	}
	runs, err := review.NewCheckRuns(f.base, f.head, review.CheckRunsChangedOnly, []review.CheckRun{{Name: "go test ./p", State: review.CheckRunRan, Tests: 1}})
	if err != nil {
		t.Fatal(err)
	}
	options.CheckRuns = &runs
	if _, err := NewRecheckSession(options, []review.RecordedFinding{rmSavedFinding()}, finders); err == nil {
		t.Fatal("a recheck session took check runs")
	}
	missing := rmSavedFinding()
	missing.StartLine, missing.EndLine = 40, 41
	options = rmOptions(t, f, rmNewClock())
	s, err := NewRecheckSession(options, []review.RecordedFinding{missing}, finders)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rmClose(t, s) })
	result, err := s.Recheck(context.Background(), rmPrepare(t, s, f, "unavailable"))
	if err != nil || result.Status != DiscussionUnavailable {
		t.Fatalf("result = %+v, %v", result, err)
	}
	rmNoCalls(t, f)
}
