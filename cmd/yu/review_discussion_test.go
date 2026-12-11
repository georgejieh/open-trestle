package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/internal/brief"
	"github.com/georgejieh/da-yu/internal/fileauthority"
	"github.com/georgejieh/da-yu/internal/learning"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/internal/reviewapp"
	"github.com/georgejieh/da-yu/internal/webui"
	"github.com/georgejieh/da-yu/localreview"
	"github.com/georgejieh/da-yu/runtimeconfig"
	"github.com/georgejieh/da-yu/spending"
)

const remoteDiscussionAnswer = "Consume still passes zero, so the division panics."

func runDiscussCommand(t *testing.T, checkout string, args ...string) (int, string, string) {
	t.Helper()
	t.Chdir(checkout)
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"discuss"}, args...), &stdout, &stderr)
	if strings.Contains(stdout.String()+stderr.String(), remoteTestKey) {
		t.Fatal("yu discuss printed the key")
	}
	return code, stdout.String(), stderr.String()
}

// reviewedChange runs the review of the latest change with a reviewer note
// and returns the checkout, its setup folder, the model fixture and the
// saved record.
func reviewedChange(t *testing.T) (string, string, *remoteModelTransport, reviewapp.Record) {
	t.Helper()
	checkout := latestChangeCheckout(t)
	dir := latestChangeSetup(t, checkout)
	transport, record := reviewCheckout(t, checkout, dir)
	return checkout, dir, transport, record
}

// reviewCheckout runs the review of a checkout's latest change and returns
// the model fixture and the saved record.
func reviewCheckout(t *testing.T, checkout, dir string) (*remoteModelTransport, reviewapp.Record) {
	t.Helper()
	transport := latestFixtureTransport(t)
	if code, stdout, stderr := runReviewCommand(t, checkout, "--no-checks", "--note", reviewNote); code != 4 {
		t.Fatalf("yu review: exit=%d\n%s\n%s", code, stdout, stderr)
	}
	records := readReviewHistory(dir)
	if len(records) != 1 || len(records[0].Review.Findings) != 1 || len(transport.payloads) != 2 {
		t.Fatalf("history %+v, %d requests", records, len(transport.payloads))
	}
	return transport, records[0]
}

// rewriteRecord saves a changed record in place of the one a review saved.
func rewriteRecord(t *testing.T, dir string, record reviewapp.Record) {
	t.Helper()
	record.Discussions = nil
	encoded, err := json.Marshal(reviewRecordFile{Contract: reviewRecordContract, Version: 1, Record: record})
	if err != nil {
		t.Fatal(err)
	}
	if err := fileauthority.ReplaceProtectedFile(t.Context(), filepath.Join(dir, "reviews", record.ID+".json"), append(encoded, '\n'), maxReviewRecordBytes, nil); err != nil {
		t.Fatal(err)
	}
}

// discussNow runs a turn through the front ends' call.
func discussNow(t *testing.T, checkout string, record reviewapp.Record) reviewapp.DiscussionResult {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Error(err)
	}
	return serviceDiscussion(context.Background(), resolved, reviewapp.DiscussionRequest{RecordID: record.ID, Finding: record.Review.Findings[0].Identity, Message: "Is the zero guard needed?"})
}

// shortLockWait makes a turn that finds another running give up at once.
func shortLockWait(t *testing.T) {
	t.Helper()
	previous := discussionLockWait
	discussionLockWait = 0
	t.Cleanup(func() { discussionLockWait = previous })
}

// A turn sends the checker alone one request with the saved finding, the
// review's note and the message; the answer, the verdict and the cost are
// printed and the turn is kept beside the record, which does not change.
func TestDiscussAsksTheCheckerAndKeepsTheTurn(t *testing.T) {
	checkout, dir, transport, record := reviewedChange(t)
	before, err := os.ReadFile(filepath.Join(dir, "reviews", record.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	transport.discussionOutcome = "rejected"
	code, stdout, stderr := runDiscussCommand(t, checkout, "--review", record.ID, "--finding", "1", "--recheck", "Callers never pass zero; the API documents it.")
	if code != 0 || stdout != remoteDiscussionAnswer+"\n\nVerdict: withdrawn. The checker no longer confirms the finding; the review's status and exit code stay as they were.\nCost: $0.00.\n" {
		t.Fatalf("yu discuss: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if len(transport.requests) != 3 || transport.requests[2] != "finding_discussion:qwen3.5:397b" {
		t.Fatalf("requests %q", transport.requests)
	}
	sent := transport.payloads[2]
	if !strings.Contains(sent, `"request":"recheck","message":"Callers never pass zero; the API documents it."`) || !sentNote([]string{sent}, reviewNote) || !strings.Contains(sent, `"title":"Zero-valued caller now panics"`) {
		t.Fatalf("the checker request lacks the message, the note or the finding:\n%s", sent)
	}
	after, err := os.ReadFile(filepath.Join(dir, "reviews", record.ID+".json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("the turn changed the review's record")
	}
	records := readReviewHistory(dir)
	if len(records) != 1 || records[0].Review.Status != record.Review.Status || len(records[0].Discussions) != 1 {
		t.Fatalf("history %+v", records)
	}
	discussion := records[0].Discussions[0]
	if discussion.Finding != record.Review.Findings[0].Identity || !discussion.Withdrawn || len(discussion.Turns) != 1 {
		t.Fatalf("discussion %+v", discussion)
	}
	if turn := discussion.Turns[0]; turn.Message != "Callers never pass zero; the API documents it." || !turn.Recheck || turn.Answer != remoteDiscussionAnswer || turn.Verdict != "withdrawn" || !turn.CostKnown || turn.CostMicroUSD != 0 ||
		!turn.TokensKnown || turn.InputTokens != 120 || turn.OutputTokens != 80 || turn.CachedInputTokens != 0 || turn.EstimatedInputTokens == 0 {
		t.Fatalf("turn %+v", turn)
	}
	// A question, about the newest review when --review is left out, sends
	// the earlier turn with it; a verdict that the finding stands clears the
	// withdrawal.
	transport.discussionOutcome = ""
	code, stdout, stderr = runDiscussCommand(t, checkout, "--finding", "1", "Why does a zero matter?")
	if code != 0 || !strings.Contains(stdout, "Verdict: the finding stands.") || !strings.Contains(stderr, "Finding 1 of review "+record.ID+": Zero-valued caller now panics\n") {
		t.Fatalf("second turn: exit=%d\n%s\n%s", code, stdout, stderr)
	}
	if sent := transport.payloads[3]; !strings.Contains(sent, `"request":"question","message":"Why does a zero matter?"`) || !strings.Contains(sent, `"earlier_turns":[{"message":"Callers never pass zero; the API documents it.","answer":"`+remoteDiscussionAnswer+`","verdict":"rejected"`) {
		t.Fatalf("the second request lacks the earlier turn:\n%s", sent)
	}
	discussion = readReviewHistory(dir)[0].Discussions[0]
	if discussion.Withdrawn || len(discussion.Turns) != 2 || discussion.Turns[1].Verdict != "stands" {
		t.Fatalf("discussion %+v", discussion)
	}
	if strings.Count(strings.Join(transport.requests, " "), "candidate_generation") != 1 {
		t.Fatalf("a turn sent a finder request: %q", transport.requests)
	}
}

// --format json prints the turn as one document and nothing else on standard
// output; --format text prints the text form.
func TestDiscussFormatPrintsTheTurnAsJSONOrText(t *testing.T) {
	checkout, _, transport, record := reviewedChange(t)
	transport.discussionOutcome = "rejected"
	code, stdout, stderr := runDiscussCommand(t, checkout, "--review", record.ID, "--finding", "1", "--recheck", "--format", "json", "  Callers never pass zero.  ")
	if code != 0 || strings.Count(stdout, "\n") != 1 || !strings.Contains(stderr, "Finding 1 of review "+record.ID+": Zero-valued caller now panics\n") {
		t.Fatalf("yu discuss --format json: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	var got discussionAnswerDocument
	decoder := json.NewDecoder(strings.NewReader(stdout))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&got); err != nil {
		t.Fatalf("document %q: %v", stdout, err)
	}
	want := discussionAnswerDocument{Contract: "da-yu/discussion-answer", Version: 1, Review: record.ID, Finding: record.Review.Findings[0].Identity, Rank: 1, Question: "Callers never pass zero.", Recheck: true, Answer: remoteDiscussionAnswer, Verdict: "withdrawn", CostKnown: true}
	if got != want {
		t.Fatalf("document %+v, want %+v", got, want)
	}
	code, stdout, _ = runDiscussCommand(t, checkout, "--finding", "1", "--format", "text", "Why does a zero matter?")
	if code != 0 || !strings.HasPrefix(stdout, remoteDiscussionAnswer+"\n\nVerdict:") {
		t.Fatalf("yu discuss --format text: exit=%d\n%s", code, stdout)
	}
}

// Usage errors exit 2 and refusals 3, and neither sends anything.
func TestDiscussRefusesWithoutSending(t *testing.T) {
	checkout, dir, transport, record := reviewedChange(t)
	for name, test := range map[string]struct {
		args []string
		code int
		want string
	}{
		"no message":       {[]string{"--review", record.ID, "--finding", "1"}, 2, "give --finding RANK and one message."},
		"no rank":          {[]string{"--review", record.ID, "why?"}, 2, "give --finding RANK and one message."},
		"unknown review":   {[]string{"--review", "20990101T000000Z-aaaaaaaaaaaa", "--finding", "1", "why?"}, 2, "no saved review \"20990101T000000Z-aaaaaaaaaaaa\""},
		"unknown finding":  {[]string{"--review", record.ID, "--finding", "2", "why?"}, 2, "has no finding 2; it has 1."},
		"long message":     {[]string{"--review", record.ID, "--finding", "1", strings.Repeat("x", 2049)}, 2, "the message is over 2 KiB. Nothing was sent."},
		"bad format":       {[]string{"--review", record.ID, "--finding", "1", "--format", "sarif", "why?"}, 2, "yu discuss: --format must be text or json."},
		"control in input": {[]string{"--review", record.ID, "--finding", "1", "a\x1b[2Jb"}, 2, "control characters"},
	} {
		if code, _, stderr := runDiscussCommand(t, checkout, test.args...); code != test.code || !strings.Contains(stderr, test.want) {
			t.Fatalf("%s: exit=%d\n%s", name, code, stderr)
		}
	}
	store, err := spending.NewStore(filepath.Join(os.Getenv("XDG_STATE_HOME"), "da-yu", "usage"))
	if err != nil {
		t.Fatal(err)
	}
	spendingTestLimit(t, store, 10_000, []int{80})
	entry := spending.Entry{RecordedAt: spendingTestNow.Add(-time.Hour), ReviewRunID: "local-earlier", RuntimePolicyIdentity: strings.Repeat("ab", 32), Scopes: []spending.Scope{spendingTestScope(t)}, Models: []string{"gemma4:31b"}, RequestsSent: 2, UsageKnown: true, CostMicroUSD: 10_000}
	if err := store.Append(t.Context(), entry); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runDiscussCommand(t, checkout, "--review", record.ID, "--finding", "1", "why?"); code != 3 || !strings.Contains(stderr, "so this discussion turn was not started and nothing was sent") || !strings.Contains(stderr, "yu discuss: an API key of this setup is at its spending limit. Nothing was sent.") {
		t.Fatalf("at the limit: exit=%d\n%s", code, stderr)
	}
	if len(transport.payloads) != 2 || len(readReviewHistory(dir)[0].Discussions) != 0 {
		t.Fatalf("a refused turn sent %d requests or was kept", len(transport.payloads)-2)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runDiscussCommand(t, checkout, "--review", record.ID, "--finding", "1", "why?"); code != 3 || !strings.Contains(stderr, "has no Da Yu setup yet") {
		t.Fatalf("without a setup: exit=%d\n%s", code, stderr)
	}
}

// A front end's turn runs the same path and returns the turn and the whole
// discussion; a message that is not one sends nothing.
func TestServiceDiscussionReturnsTheTurn(t *testing.T) {
	checkout, _, transport, record := reviewedChange(t)
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	request := reviewapp.DiscussionRequest{RecordID: record.ID, Finding: record.Review.Findings[0].Identity, Message: " "}
	if refused := serviceDiscussion(context.Background(), resolved, request); refused.Code != 2 || refused.Turn != nil || !strings.Contains(refused.Problem, "the message is empty") || len(transport.payloads) != 2 {
		t.Fatalf("an empty message: %+v", refused)
	}
	request.Message = "Is the zero guard needed?"
	result := serviceDiscussion(context.Background(), resolved, request)
	if result.Code != 0 || result.Turn == nil || result.Turn.Verdict != "stands" || result.Discussion == nil || len(result.Discussion.Turns) != 1 || len(result.Notices) == 0 {
		t.Fatalf("result %+v", result)
	}
	if encoded, err := json.Marshal(result); err != nil || !bytes.Contains(encoded, []byte(`"answer":"`+remoteDiscussionAnswer+`"`)) {
		t.Fatalf("result JSON = %s, %v", encoded, err)
	}
}

// The web UI waits for the cost of a request that was sent before it stopped.
func TestTheWebUIWaitsForACostToBeRecorded(t *testing.T) {
	const readBack = 30 * time.Second // the most a stopped run reads back
	turn := 2*readBack + spendingRecordTimeout
	wave := readBack + maxConcurrentSpecialists*spendingRecordTimeout
	if webui.CloseWait <= max(turn, wave) {
		t.Fatalf("it waits %s, a turn may take %s and a review %s", webui.CloseWait, turn, wave)
	}
}

// The record keeps the route that proposed each finding, and a turn whose
// checker is that route, or a record that does not say, is refused.
func TestDiscussNeedsACheckerThatDidNotProposeTheFinding(t *testing.T) {
	checkout, dir, transport, record := reviewedChange(t)
	finding := &record.Review.Findings[0]
	if len(finding.Finders) != 1 || finding.Finders[0].Model != "gemma4:31b" || finding.Finders[0].Provider != "ollama-cloud" || len(finding.Evidence) != 2 {
		t.Fatalf("finders %+v, evidence %q", finding.Finders, finding.Evidence)
	}
	proposer := finding.Finders
	finding.Finders = nil
	rewriteRecord(t, dir, record)
	if result := discussNow(t, checkout, record); result.Code != 3 || !strings.Contains(result.Problem, "does not record which model found this finding") || result.Hint != "yu review" {
		t.Fatalf("a record without finders: %+v", result)
	}
	// The finder and the checker were swapped after the review.
	finding.Finders = slices.Clone(proposer)
	finding.Finders[0].Model, finding.Finders[0].Record = "qwen3.5:397b", strings.Repeat("ab", 32)
	finding.Finders[0].Adapter, finding.Finders[0].Connection = checkerRoute(t, dir)
	rewriteRecord(t, dir, record)
	if result := discussNow(t, checkout, record); result.Code != 3 || !strings.Contains(result.Problem, "not independent of the model that proposed the finding") {
		t.Fatalf("a checker that proposed the finding: %+v", result)
	}
	finding.Finders[0].Zone = "elsewhere"
	rewriteRecord(t, dir, record)
	if result := discussNow(t, checkout, record); result.Code != 3 {
		t.Fatalf("an unreadable finder: %+v", result)
	}
	if len(transport.payloads) != 2 {
		t.Fatalf("a refused turn sent %d requests", len(transport.payloads)-2)
	}
	finding.Finders = proposer
	rewriteRecord(t, dir, record)
	if result := discussNow(t, checkout, record); result.Code != 0 || len(transport.payloads) != 3 {
		t.Fatalf("an independent checker: %+v", result)
	}
}

// checkerRoute is the adapter and connection of the setup's checker.
func checkerRoute(t *testing.T, dir string) (string, string) {
	t.Helper()
	inventory, _, err := runtimeconfig.LoadProtectedConfiguration(t.Context(), filepath.Join(dir, "routes.json"), filepath.Join(dir, "policy.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range inventoryRoutes(inventory) {
		if route.Model == "qwen3.5:397b" {
			return route.Adapter, route.Connection
		}
	}
	t.Fatal("the setup has no checker route")
	return "", ""
}

// The index plans a turn's context for the finding's file alone, so code that
// changed elsewhere is not sent, not even by name. The codebase facts name
// the base's modules by their root, and of the change only the finding's
// file.
func TestDiscussDoesNotSendUnrelatedChanges(t *testing.T) {
	checkout := latestChangeCheckout(t)
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(checkout, "billing", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// The base has a billing package whose change alone would bring in its
	// enclosing function and its caller.
	checkoutGit(t, checkout, "checkout", "-q", "main")
	if err := os.Mkdir(filepath.Join(checkout, "billing"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("invoice.go", "package billing\n\nfunc InvoiceTotal(lines []int) int {\n\ttotal := 0\n\tfor _, line := range lines {\n\t\ttotal += line\n\t}\n\treturn total\n}\n")
	write("use.go", "package billing\n\nfunc PrintInvoice(lines []int) int {\n\treturn InvoiceTotal(lines)\n}\n")
	checkoutGit(t, checkout, "add", "billing")
	checkoutGit(t, checkout, "commit", "-q", "-m", "billing")
	checkoutGit(t, checkout, "checkout", "-q", "review")
	checkoutGit(t, checkout, "rebase", "-q", "main")
	write("invoice.go", "package billing\n\nfunc InvoiceTotal(lines []int) int {\n\ttotal := 0\n\tfor _, line := range lines {\n\t\ttotal += line * 2\n\t}\n\treturn total\n}\n")
	checkoutGit(t, checkout, "commit", "-q", "-am", "second")
	dir := latestChangeSetup(t, checkout)
	transport, record := reviewCheckout(t, checkout, dir)
	if !strings.Contains(transport.payloads[1], "InvoiceTotal") || !strings.Contains(transport.payloads[1], "PrintInvoice") {
		t.Fatal("the review's checker did not receive the whole change")
	}
	if result := discussNow(t, checkout, record); result.Code != 0 {
		t.Fatalf("turn: %+v", result)
	}
	sent := transport.payloads[2]
	if strings.Contains(sent, "InvoiceTotal") || strings.Contains(sent, "PrintInvoice") || strings.Contains(sent, "billing/") || strings.Contains(sent, "invoice.go") || !strings.Contains(sent, `"stage":"direct_reference"`) {
		t.Fatalf("the turn's sources are not the finding's own:\n%s", sent)
	}
}

// Turns run one at a time from admission until they are kept: near the limit
// of the discussion file the second is refused before it is sent, and a turn
// that was sent always has room.
func TestDiscussTurnsAreSerialized(t *testing.T) {
	shortLockWait(t)
	checkout, dir, transport, record := reviewedChange(t)
	// The largest turn, every character escaped, fits the room it is given.
	largest, err := json.Marshal(reviewapp.Discussion{Finding: strings.Repeat("a", 64), Withdrawn: true, Turns: []reviewapp.DiscussionTurn{{At: time.Now(), Message: strings.Repeat("<", review.MaxDiscussionMessageBytes), Recheck: true, Answer: strings.Repeat("<", review.MaxDiscussionAnswerRunes), Verdict: "withdrawn", CostMicroUSD: math.MaxUint64, CostKnown: true}}})
	if err != nil || len(largest) >= maxDiscussionTurnBytes {
		t.Fatalf("the largest turn takes %d bytes", len(largest))
	}
	filler := reviewDiscussionFile{Contract: reviewDiscussionContract, Version: 1, Discussions: []reviewapp.Discussion{{Finding: "filler", Turns: []reviewapp.DiscussionTurn{{Answer: "x", Verdict: "stands"}}}}}
	encoded, err := json.Marshal(filler)
	if err != nil {
		t.Fatal(err)
	}
	filler.Discussions[0].Turns[0].Answer = strings.Repeat("x", maxReviewRecordBytes-maxDiscussionTurnBytes-len(encoded))
	if encoded, err = json.Marshal(filler); err != nil {
		t.Fatal(err)
	}
	if err := fileauthority.ReplaceProtectedFile(t.Context(), reviewDiscussionPath(dir, record.ID), append(encoded, '\n'), maxReviewRecordBytes, nil); err != nil {
		t.Fatal(err)
	}
	var second reviewapp.DiscussionResult
	transport.discussionHook = func() {
		transport.discussionHook = nil
		second = discussNow(t, checkout, record)
	}
	first := discussNow(t, checkout, record)
	if first.Code != 0 || first.Discussion == nil || len(first.Discussion.Turns) != 1 {
		t.Fatalf("first turn: code %d, %s", first.Code, first.Problem)
	}
	if second.Code != 3 || !strings.Contains(second.Problem, "already answering another message") || second.Turn != nil || len(transport.payloads) != 3 {
		t.Fatalf("second turn: code %d, %s, %d requests", second.Code, second.Problem, len(transport.payloads))
	}
	if third := discussNow(t, checkout, record); third.Code != 3 || !strings.Contains(third.Problem, "has no room for another message") || len(transport.payloads) != 3 {
		t.Fatalf("third turn: code %d, %s", third.Code, third.Problem)
	}
}

// A turn whose answer cannot be kept fails, and still shows the answer that
// was paid for.
func TestDiscussFailsWhenTheTurnIsLost(t *testing.T) {
	checkout, dir, transport, record := reviewedChange(t)
	transport.discussionHook = func() {
		if err := os.Remove(filepath.Join(dir, "reviews", record.ID+".json")); err != nil {
			t.Error(err)
		}
	}
	code, stdout, stderr := runDiscussCommand(t, checkout, "--finding", "1", "Is the zero guard needed?")
	if code != 1 || !strings.HasPrefix(stdout, remoteDiscussionAnswer) || !strings.Contains(stderr, "the answer could not be saved in the review history (the review is no longer in the history)") {
		t.Fatalf("exit=%d\n%s\n%s", code, stdout, stderr)
	}
	if _, err := os.Lstat(reviewDiscussionPath(dir, record.ID)); !os.IsNotExist(err) {
		t.Fatal("a lost turn left a discussion file")
	}
}

// A turn in flight keeps pruning away from its review and prunes when it ends,
// answered or refused: the oldest review goes with its discussion, and so does
// a discussion whose review is gone.
func TestPruningAndDiscussionsCoordinate(t *testing.T) {
	shortLockWait(t)
	checkout, dir, transport, record := reviewedChange(t)
	folder := filepath.Join(dir, "reviews")
	content, err := os.ReadFile(filepath.Join(folder, record.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	kept := func(path string) bool { _, err := os.Lstat(path); return err == nil }
	orphan := reviewDiscussionPath(dir, "20200101T000000Z-"+strings.Repeat("b", 12))
	leaveOrphan := func() {
		if err := os.WriteFile(orphan, []byte("{}"), 0o600); err != nil {
			t.Error(err)
		}
	}
	leaveOrphan()
	unattributed := record
	unattributed.Review.Findings = slices.Clone(record.Review.Findings)
	unattributed.Review.Findings[0].Finders = nil
	rewriteRecord(t, dir, unattributed)
	if result := discussNow(t, checkout, record); result.Code != 3 || kept(orphan) {
		t.Fatalf("a refused turn: %+v, orphan %v", result, kept(orphan))
	}
	rewriteRecord(t, dir, record)
	for index := range maxReviewHistory {
		newer := fmt.Sprintf("29990101T0000%02dZ-%s", index, strings.Repeat("a", 12))
		if err := os.WriteFile(filepath.Join(folder, newer+".json"), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(folder, record.ID+".json")
	transport.discussionHook = func() {
		leaveOrphan()
		finished := record.Review
		finished.Head = strings.Repeat("c", len(finished.Head))
		if _, err := recordReviewHistory(context.Background(), dir, &finished); err != nil || !kept(path) || !kept(orphan) {
			t.Errorf("a review that finished during a turn: %v, the turn's review kept %v, orphan kept %v", err, kept(path), kept(orphan))
		}
	}
	if result := discussNow(t, checkout, record); result.Code != 0 || result.Discussion == nil {
		t.Fatalf("turn: %+v", result)
	}
	if kept(path) || kept(reviewDiscussionPath(dir, record.ID)) || kept(orphan) || len(reviewRecordNames(folder)) != maxReviewHistory {
		t.Fatalf("after pruning: record %v, discussion %v, orphan %v, %d records", kept(path), kept(reviewDiscussionPath(dir, record.ID)), kept(orphan), len(reviewRecordNames(folder)))
	}
	if result := discussNow(t, checkout, record); result.Code != 2 || kept(reviewDiscussionPath(dir, record.ID)) {
		t.Fatalf("a turn about a pruned review: %+v", result)
	}
}

// pricedChange is reviewedChange with priced routes, so a review settles at
// 2 x 280 micro-USD, and the usage store.
func pricedChange(t *testing.T) (string, *remoteModelTransport, reviewapp.Record, *spending.Store) {
	t.Helper()
	checkout := latestChangeCheckout(t)
	keyStoreForTest(t)
	clearSessionKeys(t)
	store := spendingTestStore(t)
	remoteScannerInstalled(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DA_YU_PROVIDER_REMOTE_TEST", remoteTestKey)
	setup := runInitScriptAsIs(t, checkout, []string{"--no-input", "--provider", "ollama-cloud", "--generation-model", "gemma4:31b", "--verification-model", "qwen3.5:397b", "--context-tokens", "128000", "--output-tokens", "8192", "--input-micro-usd-per-million-tokens", "1000000", "--output-micro-usd-per-million-tokens", "2000000", "--max-cost-micro-usd", "1000000", "--credential-env", "DA_YU_PROVIDER_REMOTE_TEST", "--declare-remote-route", "--specialists", "none"})
	if setup.code != initExitDone {
		t.Fatalf("setup: exit=%d\n%s\n%s", setup.code, setup.stdout, setup.stderr)
	}
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	transport, record := reviewCheckout(t, checkout, defaultSetupDirectory(resolved))
	return checkout, transport, record, store
}

// turnSpend is the ledger entry of a turn after the review's own.
func turnSpend(t *testing.T, store *spending.Store) spending.Entry {
	t.Helper()
	entries, err := store.Entries(spendingTestNow.Add(-time.Hour), spendingTestNow.Add(time.Hour))
	if err != nil || len(entries) != 2 || entries[0].CostMicroUSD+entries[1].CostMicroUSD < 560 {
		t.Fatalf("ledger %+v, %v", entries, err)
	}
	return entries[1]
}

// An unusable answer is asked for once more when the spend recorded so far
// leaves room, and both requests are counted.
func TestDiscussRetriesAnUnusableAnswer(t *testing.T) {
	checkout, transport, record, store := pricedChange(t)
	transport.invalidDiscussions = 1
	result := discussNow(t, checkout, record)
	if result.Code != 0 || len(transport.payloads) != 4 || result.Turn.CostMicroUSD != 560 || !result.Turn.CostKnown {
		t.Fatalf("turn %+v, %d requests", result, len(transport.payloads))
	}
	if entry := turnSpend(t, store); entry.RequestsSent != 2 || entry.CostMicroUSD != 560 || !entry.UsageKnown {
		t.Fatalf("ledger entry %+v", entry)
	}
}

// A retry that could pass a limit with the spend recorded so far is not sent,
// and the one request that was is counted.
func TestDiscussDeniesARetryOverTheLimit(t *testing.T) {
	checkout, transport, record, store := pricedChange(t)
	// The review cost 560 and one request is bound by 1,000,000, so the turn
	// fits under the limit and a second request does not.
	spendingTestLimit(t, store, 1_010_000, []int{99})
	transport.invalidDiscussions = 2
	result := discussNow(t, checkout, record)
	if result.Code != 1 || result.Turn != nil || len(transport.payloads) != 3 || !strings.Contains(result.Problem, "the checker's answer was not a valid reply") {
		t.Fatalf("turn %+v, %d requests", result, len(transport.payloads))
	}
	if entry := turnSpend(t, store); entry.RequestsSent != 1 || entry.CostMicroUSD != 280 || !entry.UsageKnown {
		t.Fatalf("ledger entry %+v", entry)
	}
}

// A rate limit is retried on the same route as in a review.
func TestDiscussRetriesARateLimit(t *testing.T) {
	checkout, transport, record, store := pricedChange(t)
	transport.discussionStatuses = []int{http.StatusTooManyRequests}
	result := discussNow(t, checkout, record)
	if result.Code != 0 || len(transport.payloads) != 4 {
		t.Fatalf("turn %+v, %d requests", result, len(transport.payloads))
	}
	if entry := turnSpend(t, store); entry.RequestsSent != 2 || entry.CostMicroUSD < 280 || entry.CostMicroUSD != result.Turn.CostMicroUSD || entry.UsageKnown != result.Turn.CostKnown {
		t.Fatalf("ledger entry %+v, turn %+v", entry, result.Turn)
	}
}

// A finding merged from several reviewers was proposed by each one's finder,
// and one that cannot be named leaves the finding without finders.
func TestReviewViewNamesEveryFinder(t *testing.T) {
	routes := []reviewapp.Route{{Record: "r1", Model: "m1"}, {Record: "r2", Model: "m2"}}
	group := localreview.MergedFinding{Contributors: []localreview.FindingContributor{{Origin: "general"}, {Origin: "backend"}, {Origin: "general"}}}
	view := &reviewView{set: true, routes: routes, generationRoutes: map[string]string{"general": "r1", "backend": "r2"}}
	if finders := view.finders(group); !slices.Equal(finders, routes) {
		t.Fatalf("finders %+v", finders)
	}
	view.generationRoutes["backend"] = "r1"
	if finders := view.finders(group); !slices.Equal(finders, routes[:1]) {
		t.Fatalf("one shared finder: %+v", finders)
	}
	view.generationRoutes["backend"] = ""
	if finders := view.finders(group); finders != nil {
		t.Fatalf("an unknown finder: %+v", finders)
	}
	single := &reviewView{routes: routes, generationRoutes: map[string]string{"": "r2"}}
	if finders := single.finders(group); !slices.Equal(finders, routes[1:]) {
		t.Fatalf("single review: %+v", finders)
	}
}

var savedDiscussionLearning = regexp.MustCompile(`Saved your message as learning (L-[0-9a-f]{8})\.`)

// --learn keeps the message, once the checker answered it, as a learning from
// the review and the finding: for the finding's file, or for the globs of
// --learn-paths. The output names the learning and how to change it; with
// --format json it goes to standard error.
func TestDiscussLearnKeepsTheMessage(t *testing.T) {
	checkout, _, transport, record := reviewedChange(t)
	fakeBriefMasker(t)
	finding := record.Review.Findings[0]
	if finding.Key == "" {
		t.Fatal("the review gave its finding no key")
	}
	code, stdout, stderr := runDiscussCommand(t, checkout, "--finding", "1", "--learn", "Callers never pass zero.")
	saved := savedDiscussionLearning.FindStringSubmatch(stdout)
	if code != 0 || saved == nil || !strings.HasPrefix(stdout, remoteDiscussionAnswer) || !strings.Contains(stdout, "Later reviews give it to the finder for files matching "+learning.FileGlob(finding.Path)+". To change it: yu learn edit "+saved[1]+"\n") {
		t.Fatalf("yu discuss --learn: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	code, stdout, stderr = runDiscussCommand(t, checkout, "--finding", "1", "--learn", "--learn-paths", "*.go", "--learn-paths", "cmd/**", "Prefer early returns.")
	if code != 0 || !strings.Contains(stdout, "for files matching *.go, cmd/**.") {
		t.Fatalf("--learn-paths: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	code, stdout, stderr = runDiscussCommand(t, checkout, "--finding", "1", "--learn", "--format", "json", "Name the caller.")
	if code != 0 || strings.Count(stdout, "\n") != 1 || strings.Contains(stdout, "Saved your message") || !savedDiscussionLearning.MatchString(stderr) {
		t.Fatalf("--format json: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	learnings, err := readLearnings(filepath.Join(reviewStateFolderFor(t, checkout), learningsFileName))
	from := learning.From{Record: record.ID, Key: finding.Key}
	if err != nil || len(learnings) != 3 || learnings[0].ID != saved[1] || learnings[0].Text != "Callers never pass zero." || !slices.Equal(learnings[0].Paths, []string{learning.FileGlob(finding.Path)}) ||
		!slices.Equal(learnings[1].Paths, []string{"*.go", "cmd/**"}) || learnings[2].Text != "Name the caller." {
		t.Fatalf("learnings %+v: %v", learnings, err)
	}
	for _, value := range learnings {
		if value.From == nil || *value.From != from || strings.Contains(value.Text, remoteDiscussionAnswer) {
			t.Fatalf("learning %+v", value)
		}
	}
	sent := len(transport.payloads)
	for _, args := range [][]string{
		{"--finding", "1", "--learn-paths", "*.go", "why?"},
		{"--finding", "1", "--learn", "--learn-paths", "../a", "why?"},
	} {
		if code, _, stderr := runDiscussCommand(t, checkout, args...); code != 2 || !strings.Contains(stderr, "--learn-paths") {
			t.Fatalf("%q: exit=%d\n%s", args, code, stderr)
		}
	}
	if len(transport.payloads) != sent {
		t.Fatal("a usage error sent the message")
	}
}

// A message that cannot be kept as a learning still prints its answer, with
// one line on why and the next step, and exits as the discussion did.
func TestDiscussLearnFailureStillPrintsTheAnswer(t *testing.T) {
	checkout, _, transport, _ := reviewedChange(t)
	previous := briefMasker
	briefMasker = func(io.Writer) brief.Masker { return nil }
	t.Cleanup(func() { briefMasker = previous })
	code, stdout, stderr := runDiscussCommand(t, checkout, "--finding", "1", "--learn", "Callers never pass zero.")
	if code != 0 || !strings.HasPrefix(stdout, remoteDiscussionAnswer) || len(transport.payloads) != 3 ||
		!strings.Contains(stderr, "yu discuss: your message was not saved as a learning: the secret scanner is not installed, so the text cannot be checked for secrets. Next: yu doctor\n") {
		t.Fatalf("without the scanner: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	fakeBriefMasker(t)
	code, stdout, stderr = runDiscussCommand(t, checkout, "--finding", "1", "--learn", strings.Repeat("x", learning.MaxTextBytes+1))
	if code != 0 || !strings.HasPrefix(stdout, remoteDiscussionAnswer) || !strings.Contains(stderr, "the message is longer than 500 bytes, the most a learning holds. Next: yu learn add \"SHORTER TEXT\"\n") {
		t.Fatalf("a long message: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if _, err := os.Lstat(filepath.Join(reviewStateFolderFor(t, checkout), learningsFileName)); !os.IsNotExist(err) {
		t.Fatalf("a learning was kept: %v", err)
	}
}

// The terminal app and the web UI keep a learning from a finding of a saved
// review with the review and the finding's key, list them, and turn one off
// or remove it; a finding the review does not have keeps nothing.
func TestServiceLearningsKeepWhereTheyCameFrom(t *testing.T) {
	checkout, _, _, record := reviewedChange(t)
	fakeBriefMasker(t)
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	finding := record.Review.Findings[0]
	request := reviewapp.LearningRequest{RecordID: record.ID, Finding: finding.Identity, Text: " Prefer early returns. ", Paths: []string{"*.go"}}
	saved, err := serviceSaveLearning(t.Context(), resolved, request)
	if err != nil || saved.Text != "Prefer early returns." || saved.From == nil || *saved.From != (learning.From{Record: record.ID, Key: finding.Key}) {
		t.Fatalf("saved %+v: %v", saved, err)
	}
	request.Finding = "nope"
	if _, err := serviceSaveLearning(t.Context(), resolved, request); err == nil || !strings.Contains(err.Error(), `has no finding "nope"`) {
		t.Fatalf("an unknown finding: %v", err)
	}
	if err := serviceChangeLearning(t.Context(), resolved, saved.ID, "disable"); err != nil {
		t.Fatal(err)
	}
	if learnings, err := serviceLearnings(t.Context(), resolved); err != nil || len(learnings) != 1 || learnings[0].Enabled {
		t.Fatalf("learnings %+v: %v", learnings, err)
	}
	if err := serviceChangeLearning(t.Context(), resolved, saved.ID, "remove"); err != nil {
		t.Fatal(err)
	}
	if err := serviceChangeLearning(t.Context(), resolved, saved.ID, "remove"); !errors.Is(err, learning.ErrUnknown) {
		t.Fatalf("a removed learning: %v", err)
	}
}
