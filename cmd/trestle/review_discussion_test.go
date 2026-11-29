package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
	"github.com/georgejieh/open-trestle/internal/webui"
	"github.com/georgejieh/open-trestle/spending"
)

const remoteDiscussionAnswer = "Consume still passes zero, so the division panics."

func runDiscussCommand(t *testing.T, checkout string, args ...string) (int, string, string) {
	t.Helper()
	t.Chdir(checkout)
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"discuss"}, args...), &stdout, &stderr)
	if strings.Contains(stdout.String()+stderr.String(), remoteTestKey) {
		t.Fatal("trestle discuss printed the key")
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
	transport := latestFixtureTransport(t)
	if code, stdout, stderr := runReviewCommand(t, checkout, "--no-checks", "--note", reviewNote); code != 4 {
		t.Fatalf("trestle review: exit=%d\n%s\n%s", code, stdout, stderr)
	}
	records := readReviewHistory(dir)
	if len(records) != 1 || len(records[0].Review.Findings) != 1 || len(transport.payloads) != 2 {
		t.Fatalf("history %+v, %d requests", records, len(transport.payloads))
	}
	return checkout, dir, transport, records[0]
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
		t.Fatalf("trestle discuss: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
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
	if turn := discussion.Turns[0]; turn.Message != "Callers never pass zero; the API documents it." || !turn.Recheck || turn.Answer != remoteDiscussionAnswer || turn.Verdict != "withdrawn" || !turn.CostKnown || turn.CostMicroUSD != 0 {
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
		"control in input": {[]string{"--review", record.ID, "--finding", "1", "a\x1b[2Jb"}, 2, "control characters"},
	} {
		if code, _, stderr := runDiscussCommand(t, checkout, test.args...); code != test.code || !strings.Contains(stderr, test.want) {
			t.Fatalf("%s: exit=%d\n%s", name, code, stderr)
		}
	}
	store, err := spending.NewStore(filepath.Join(os.Getenv("XDG_STATE_HOME"), "open-trestle", "usage"))
	if err != nil {
		t.Fatal(err)
	}
	spendingTestLimit(t, store, 10_000, []int{80})
	entry := spending.Entry{RecordedAt: spendingTestNow.Add(-time.Hour), ReviewRunID: "local-earlier", RuntimePolicyIdentity: strings.Repeat("ab", 32), Scopes: []spending.Scope{spendingTestScope(t)}, Models: []string{"gemma4:31b"}, RequestsSent: 2, UsageKnown: true, CostMicroUSD: 10_000}
	if err := store.Append(t.Context(), entry); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runDiscussCommand(t, checkout, "--review", record.ID, "--finding", "1", "why?"); code != 3 || !strings.Contains(stderr, "Spending limit reached") || !strings.Contains(stderr, "trestle discuss: an API key of this setup is at its spending limit. Nothing was sent.") {
		t.Fatalf("at the limit: exit=%d\n%s", code, stderr)
	}
	if len(transport.payloads) != 2 || len(readReviewHistory(dir)[0].Discussions) != 0 {
		t.Fatalf("a refused turn sent %d requests or was kept", len(transport.payloads)-2)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runDiscussCommand(t, checkout, "--review", record.ID, "--finding", "1", "why?"); code != 3 || !strings.Contains(stderr, "has no Open Trestle setup yet") {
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
