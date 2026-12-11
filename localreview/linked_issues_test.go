package localreview

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/internal/review"
)

// The linked issues read reach the finder and the verifier in the stated
// intent; the walkthrough lists them all, read or not, in text, Markdown and
// JSON.
func TestDirectReviewCarriesLinkedIssues(t *testing.T) {
	issue, err := review.NewLinkedIssue("octo/app", 12, "Session expiry \x1b[31mignores refresh", "Refreshing must extend the expiry.", "open")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 30, 9, 30, 0, 0, time.UTC)
	linked := []LinkedIssue{
		{Reference: "#12", Issue: issue, ReadAt: at},
		{Reference: "#13", NotRead: IssueNotFound},
		{Reference: "other/lib#2", NotRead: IssueOverLimit},
		{Reference: "#4", NotRead: IssueOverLimit},
	}
	f := newRmModelFixture(t, rmModelFixtureOptions{})
	options := rmOptions(t, f, rmNewClock())
	for index, invalid := range [][]LinkedIssue{
		{{Reference: "12", Issue: issue, ReadAt: at}},
		{{Reference: "#12", Issue: issue}},
		{{Reference: "#12", NotRead: "gone"}},
		{{Reference: "#12", Issue: issue, ReadAt: at, NotRead: IssueNotFound}},
		{{Reference: "#12", Issue: issue, ReadAt: at}, {Reference: "octo/app#12", Issue: issue, ReadAt: at}},
		{{Reference: "#12", NotRead: IssueNotFound, Requested: true}},
	} {
		bad := options
		bad.LinkedIssues = invalid
		if _, err := NewSession(bad); err == nil {
			t.Fatalf("case %d: a session took the issues %+v", index, invalid)
		}
	}
	options.LinkedIssues = linked
	s := rmSession(t, options)
	result, err := s.Run(context.Background(), rmPrepare(t, s, f, "issues"))
	if err != nil || result.wire.RunStatus != "succeeded" {
		t.Fatalf("review run: %v", err)
	}
	_, captures := f.generation.snapshot()
	_, verifications := f.verification.snapshot()
	if len(captures) == 0 || len(verifications) == 0 {
		t.Fatal("the review sent no generation or verification request")
	}
	for name, raw := range map[string]json.RawMessage{"generation": captures[0].Packet.StatedIntent, "verification": verifications[0].Packet.StatedIntent} {
		if !bytes.Contains(raw, []byte(`"linked_issues":[{"authority":"external_unverified","repository":"octo/app","number":12,"title":"Session expiry `)) ||
			!bytes.Contains(raw, []byte(`[31mignores refresh","text":"Refreshing must extend the expiry.","state":"open","risk_flags":`)) {
			t.Fatalf("%s request stated_intent = %s", name, raw)
		}
	}
	walk := result.wire.Walkthrough
	if walk == nil || len(walk.LinkedIssues) != 4 {
		t.Fatalf("walkthrough = %+v", walk)
	}
	text := strings.Join(WalkthroughText(walk), "")
	for _, want := range []string{
		`linked issue #12: "Session expiry ` + "\uFFFD" + `[31mignores refresh" (read 2026-11-30)` + "\n",
		"linked issue #13 not read: GitHub has no such issue, or it was deleted, or the token cannot see it (HTTP 404 or 410)\n",
		"linked issues not read, past the 3 a review asks GitHub for: other/lib#2, #4\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("walkthrough text lacks %q:\n%s", want, text)
		}
	}
	if strings.ContainsRune(text, 0x1b) {
		t.Fatal("a terminal escape from an issue title reached the text output")
	}
	markdown := WalkthroughMarkdown(walk)
	if !strings.Contains(markdown, "### Stated intent\n") || !strings.Contains(markdown, "- Linked issue #12: `Session expiry \uFFFD[31mignores refresh` (read 2026-11-30).\n") ||
		strings.Contains(markdown, "Refreshing must") {
		t.Fatalf("walkthrough Markdown:\n%s", markdown)
	}
	encoded, err := json.Marshal(walk.LinkedIssues)
	if err != nil || !bytes.Contains(encoded, []byte("{\"reference\":\"#12\",\"title\":\"Session expiry \ufffd[31mignores refresh\",\"state\":\"open\",\"read_at\":\"2026-11-30T09:30:00Z\"}")) ||
		!bytes.Contains(encoded, []byte(`{"reference":"#13","not_read":"not_found"}`)) {
		t.Fatalf("walkthrough JSON = %s, %v", encoded, err)
	}
	if !validLinkedIssuesWalkthrough(walk.clone().LinkedIssues, 0) {
		t.Fatal("the walkthrough's issues do not validate")
	}
}

// Issues past the listed ones are counted, and only when the list is full.
func TestLinkedIssuesPastTheListedOnesAreCounted(t *testing.T) {
	values := make([]WalkthroughLinkedIssue, MaxLinkedIssueMentions)
	for index := range values {
		values[index] = WalkthroughLinkedIssue{Reference: "#" + strconv.Itoa(index+1), NotRead: IssueLocalOnly}
	}
	if !validLinkedIssuesWalkthrough(values, 2) || validLinkedIssuesWalkthrough(values[:1], 2) || validLinkedIssuesWalkthrough(values, -1) {
		t.Fatal("the count past the listed issues validates wrongly")
	}
	if validLinkedIssues([]LinkedIssue{{Reference: "#1", NotRead: IssueNotFound}}, 1) {
		t.Fatal("session options took a count past a list that is not full")
	}
	lines := linkedIssueTexts(values, 2, strconv.Quote)
	if len(lines) != MaxLinkedIssueMentions+1 || lines[MaxLinkedIssueMentions] != "2 more linked issues not read, past the 16 a review lists" {
		t.Fatalf("lines %q", lines)
	}
}
