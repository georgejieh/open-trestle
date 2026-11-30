package localreview

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/review"
)

// modelCheckRun reviews the fixture change with check runs, with the checker
// answering as verificationMode says; authoring then asks, with WriteChecks,
// for a model-written check of the one verified finding, and the result is
// the one WriteChecks read again.
func modelCheckRun(t *testing.T, name, verificationMode string, authoring bool) (Result, []review.AuthoredCheck, []review.UnwrittenCheck, *rmModelFixture) {
	t.Helper()
	f := newRmModelFixture(t, rmModelFixtureOptions{verificationMode: verificationMode})
	sessionOptions := rmOptions(t, f, rmNewClock())
	runs := walkthroughCheckRuns(t, f.base, f.head)
	sessionOptions.CheckRuns = &runs
	if authoring {
		sessionOptions.ModelCheckFrameworks = []string{review.TestFrameworkGo}
	}
	s := rmSession(t, sessionOptions)
	prepared := rmPrepare(t, s, f, "model-check-"+name)
	result, err := s.Run(context.Background(), prepared)
	if err != nil {
		t.Fatal(err)
	}
	report, err := result.Report()
	if err != nil || len(report.Findings) != 1 {
		t.Fatalf("report %+v %v", report, err)
	}
	if !authoring {
		if _, _, _, err := s.WriteChecks(context.Background(), prepared, []string{report.Findings[0].SourceIdentity}); !errors.Is(err, ErrChecksUnavailable) {
			t.Fatalf("checks were asked of a session without model-written checks: %v", err)
		}
		return result, nil, nil, f
	}
	if _, _, _, err := s.WriteChecks(context.Background(), prepared, []string{report.Findings[0].Identity}); !errors.Is(err, ErrChecksUnavailable) {
		t.Fatalf("a check was asked for a finding the checker did not verify: %v", err)
	}
	written, checks, unwritten, err := s.WriteChecks(context.Background(), prepared, []string{report.Findings[0].SourceIdentity})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := written.Report(); err != nil {
		t.Fatalf("the result was not read again: %v", err)
	}
	return written, checks, unwritten, f
}

// The checker's test is asked for after the run, in a check authoring
// request of its own, only when model-written checks were asked for, and it
// names the verified finding it demonstrates. The verification answers in
// the version 2 shape with a check of its own, which is still accepted and
// never read.
func TestSessionCollectsTheCheckerChecksOnlyWhenAsked(t *testing.T) {
	result, checks, unwritten, f := modelCheckRun(t, "asked", "check", true)
	report, err := result.Report()
	if err != nil || report.Status != "findings" || len(report.Findings) != 1 {
		t.Fatalf("report %+v %v", report, err)
	}
	if unwritten != nil || len(checks) != 1 || checks[0].FindingIdentity != report.Findings[0].SourceIdentity || checks[0].Framework != review.TestFrameworkGo || checks[0].Content != "package calc\n" || checks[0].Path != report.Findings[0].Path {
		t.Fatalf("checks %+v unwritten %+v", checks, unwritten)
	}
	calls, captures := f.verification.snapshot()
	if calls != 2 || len(captures) != 2 || captures[0].Packet.Task != "candidate_verification" || captures[1].Packet.Task != "check_authoring" {
		t.Fatalf("checker requests = %d %+v", calls, captures)
	}
	// The verification request carries no test authoring material, and the
	// check authoring request only the finding's own code.
	if bytes.Contains(captures[0].Packet.CheckRuns, []byte("test_authoring")) || captures[1].Packet.CheckRuns != nil || captures[1].Packet.StatedIntent != nil || len(captures[1].Packet.Memory.Items) != 0 || len(captures[1].Packet.Sources) != 2 {
		t.Fatalf("verification check runs %s, check authoring sources %+v", captures[0].Packet.CheckRuns, captures[1].Packet.Sources)
	}
	if _, checks, unwritten, f := modelCheckRun(t, "not-asked", "check", false); checks != nil || unwritten != nil {
		t.Fatalf("unasked checks %+v %+v", checks, unwritten)
	} else if calls, _ := f.verification.snapshot(); calls != 1 {
		t.Fatalf("checker requests without model-written checks = %d", calls)
	}
}

// A check authoring answer that is not a valid test leaves the review as
// verified and says why no test was written; the check counts as discarded.
func TestRefusedCheckAuthoringAnswerLeavesTheFindingStanding(t *testing.T) {
	baseline, _, _, _ := modelCheckRun(t, "baseline", "", false)
	result, checks, unwritten, _ := modelCheckRun(t, "invalid", "check_invalid", true)
	report, err := result.Report()
	if err != nil || report.Status != "findings" || result.CIDisposition() != baseline.CIDisposition() || len(report.Findings) != 1 {
		t.Fatalf("report %+v %v", report, err)
	}
	if checks != nil || len(unwritten) != 1 || unwritten[0].FindingIdentity != report.Findings[0].SourceIdentity || unwritten[0].Reason != review.CheckInvalidAnswer || !unwritten[0].Discarded {
		t.Fatalf("checks %+v unwritten %+v", checks, unwritten)
	}
}

// The check authoring request's tokens are a stage of their own, inside the
// total, and the walkthrough names it; such a result still imports.
func TestCheckAuthoringTokensAreAStageOfTheirOwn(t *testing.T) {
	result, _, _, _ := modelCheckRun(t, "tokens", "check", true)
	usage := result.wire.TokenUsage
	if usage == nil || usage.CheckWriting == nil || usage.CheckWriting.RouteAttempts != 1 || usage.Verification.RouteAttempts != 1 || usage.RouteAttempts != 3 || usage.CheckWriting.EstimatedInputTokens == nil {
		t.Fatalf("token usage = %+v", usage)
	}
	encoded, err := EncodeResult(result)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(withoutEstimates(encoded), []byte(`"verification":`+reportedStage+`,"check_writing":`+reportedStage+`}`)) {
		t.Fatalf("JSON result lacks the check_writing stage:\n%s", encoded)
	}
	if result.wire.Walkthrough == nil {
		t.Fatal("the result has no walkthrough")
	}
	if tokens := result.wire.Walkthrough.Verified.Tokens; tokens == nil || len(tokens.Stages) != 3 || tokens.Stages[2].Stage != "check_writer" || !tokens.valid() || !strings.Contains(TokensText(tokens, ""), ", check writer ") {
		t.Fatalf("walkthrough tokens = %+v", tokens)
	}
	if _, err := ParseCompletedResult(encoded); err != nil {
		t.Fatalf("a result with a check_writing stage does not import: %v", err)
	}
	if _, err := ParseCompletedResult(bytes.Replace(encoded, []byte(`"route_attempts":3,`), []byte(`"route_attempts":2,`), 1)); err == nil {
		t.Fatal("a total without the check_writing attempts imported")
	}
}

// Check authoring attempts are summed as a stage of their own, with their
// estimates, and a run without them has no such stage.
func TestAccountRouteAttemptsKeepsCheckWritingApart(t *testing.T) {
	usage := observerUsage(t, 100, 10, 0)
	observed := map[string]observedAttempt{
		"generation":   {usage: usage, estimate: 120, estimated: true},
		"verification": {usage: usage, estimate: 80, estimated: true},
		"check":        {usage: usage, estimate: 30, estimated: true},
	}
	stages := map[string]tokenStage{"generation": tokenStageGeneration, "verification": tokenStageVerification, "check": tokenStageCheckWriting}
	account := func(claims ...string) TokenUsage {
		lookup := func(id string) (observedAttempt, bool) { value, ok := observed[id]; return value, ok }
		return accountRouteAttempts(claims, nil, func(id string) tokenStage { return stages[id] }, lookup, func(string) bool { return true }).tokens
	}
	tokens := account("generation", "verification", "check")
	if tokens.CheckWriting == nil || tokens.CheckWriting.RouteAttempts != 1 || *tokens.CheckWriting.EstimatedInputTokens != 30 || tokens.Verification.RouteAttempts != 1 ||
		tokens.RouteAttempts != 3 || *tokens.InputTokens != 300 || *tokens.EstimatedInputTokens != 230 || !validCompletedTokenUsage(tokens, true) {
		t.Fatalf("tokens = %s", tokenUsageJSON(t, tokens))
	}
	if without := account("generation", "verification"); without.CheckWriting != nil || !validCompletedTokenUsage(without, true) || strings.Contains(tokenUsageJSON(t, without), "check_writing") {
		t.Fatalf("tokens without check authoring = %s", tokenUsageJSON(t, without))
	}
	tampered := tokens.clone()
	*tampered.CheckWriting.InputTokens = 99
	if validCompletedTokenUsage(tampered, true) {
		t.Fatal("a check_writing stage that does not sum to the total is valid")
	}
}

func TestModelWrittenChecksLeaveTheResultStandingAndRoundTrip(t *testing.T) {
	plain, _, _, _ := modelCheckRun(t, "result", "check", true)
	report, err := plain.Report()
	if err != nil {
		t.Fatal(err)
	}
	finding := report.Findings[0]
	kept := ModelWrittenCheck{FindingIdentity: finding.Identity, Status: ModelCheckRegression, Framework: review.TestFrameworkGo, Path: "calc/trestle_check_1_test.go", Content: "package calc\n", Tests: []string{"example.com/calc.TestTrestle"}}
	other := kept
	other.FindingIdentity = strings.Repeat("e", 64)
	result := WithModelWrittenChecks(plain, NewModelWrittenChecks([]ModelWrittenCheck{kept, other}, 1))
	if result.wire.Status != plain.wire.Status || result.CIDisposition() != plain.CIDisposition() || result.ExitCode() != plain.ExitCode() {
		t.Fatal("model-written checks changed the result's standing")
	}
	encoded, text, markdown := renderedResult(t, result)
	if !strings.Contains(encoded, `"model_written_checks":{"source":"model_written_check","kept":[{"finding_identity":"`+finding.Identity+`","status":"regression","framework":"go_test","path":"calc/trestle_check_1_test.go","content":"package calc\n","tests":["example.com/calc.TestTrestle"]}],"discarded":2}`) {
		t.Fatalf("JSON lacks the checks:\n%s", encoded)
	}
	if !strings.Contains(text, "model-written checks: 1 kept, 2 discarded") || !strings.Contains(text, "model-written check: \""+finding.Title+"\" (") || strings.Contains(text, "package calc") {
		t.Fatalf("text:\n%s", text)
	}
	if !strings.Contains(markdown, "### Model-written checks") || !strings.Contains(markdown, "`calc/trestle_check_1_test.go`") || strings.Contains(markdown, "package calc") {
		t.Fatalf("Markdown:\n%s", markdown)
	}
	if got, err := result.Report(); err != nil || got.ModelWrittenChecks == nil || len(got.ModelWrittenChecks.Kept) != 1 {
		t.Fatalf("report %+v %v", got.ModelWrittenChecks, err)
	}
	parsed, err := ParseCompletedResult([]byte(encoded))
	if err != nil || parsed.CIDisposition() != plain.CIDisposition() {
		t.Fatalf("parse: %v", err)
	}
	for name, change := range map[string][2]string{
		"unknown finding": {`"finding_identity":"` + finding.Identity, `"finding_identity":"` + strings.Repeat("e", 64)},
		"status":          {`"status":"regression"`, `"status":"maybe"`},
		"path":            {`"path":"calc/trestle_check_1_test.go"`, `"path":"calc/other_test.go"`},
		"no tests":        {`"tests":["example.com/calc.TestTrestle"]`, `"tests":[]`},
		"source":          {`"source":"model_written_check"`, `"source":"model"`},
	} {
		if _, err := ParseCompletedResult([]byte(strings.Replace(encoded, change[0], change[1], 1))); err == nil {
			t.Errorf("%s: imported", name)
		}
	}
	if WithModelWrittenChecks(plain, nil).wire.ModelWrittenChecks != nil || NewModelWrittenChecks(nil, 0) != nil {
		t.Fatal("no checks added a block")
	}
}
