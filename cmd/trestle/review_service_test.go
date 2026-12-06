package main

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/internal/fileauthority"
	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// waitRun waits for a service review and returns its events and result.
func waitRun(t *testing.T, run *reviewapp.Run) ([]reviewapp.Event, reviewapp.Result) {
	t.Helper()
	select {
	case <-run.Done():
	case <-time.After(2 * time.Minute):
		t.Fatal("the review did not finish")
	}
	events, _ := run.Events(0)
	return events, run.Result()
}

// A front end's review runs the path of `trestle review`, reports its
// stages as events and its lines as notices, and ends with the findings in
// the shared model.
func TestServiceReviewReportsEventsAndTheFindings(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	transport := latestFixtureTransport(t)
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	events, result := waitRun(t, startServiceReview(context.Background(), resolved, reviewapp.ReviewRequest{Checks: "skip"}))
	if result.Code != 4 || result.Review == nil || len(transport.requests) != 2 {
		t.Fatalf("result %+v, %d requests", result, len(transport.requests))
	}
	review := result.Review
	if review.Status != "findings" || review.CI != "blocked" || !review.Finished || len(review.Findings) != 1 || review.Base == "" || review.Head == "" || review.Branch != "review" {
		t.Fatalf("review %+v", review)
	}
	finding := review.Findings[0]
	if finding.Rank != 1 || finding.Severity != "high" || finding.Path != "a.go" || finding.Side != "head" || !finding.Blocking || finding.Title == "" || !strings.HasPrefix(finding.Key, "F-") {
		t.Fatalf("finding %+v", finding)
	}
	var kinds []reviewapp.EventKind
	var stages, notices []string
	for _, event := range events {
		kinds = append(kinds, event.Kind)
		switch event.Kind {
		case reviewapp.EventStage:
			stages = append(stages, event.Stage)
		case reviewapp.EventNotice:
			notices = append(notices, event.Text)
		}
		if event.At.IsZero() {
			t.Fatalf("event without a time: %+v", event)
		}
	}
	for _, want := range []string{"Preparing the review", "Finding problems", "Checking findings", "Finishing"} {
		if !slices.Contains(stages, want) {
			t.Fatalf("stages %q lack %q", stages, want)
		}
	}
	for _, want := range []reviewapp.EventKind{reviewapp.EventReviewerStarted, reviewapp.EventRequest, reviewapp.EventStageDone} {
		if !slices.Contains(kinds, want) {
			t.Fatalf("events %q lack %q", kinds, want)
		}
	}
	if risk := review.Risk; risk == nil || risk.Level != "high" || !strings.HasPrefix(risk.Summary, "Risk: high, because 1 blocking finding is high") || !slices.Equal(review.ReadingOrder, []string{"a.go"}) {
		t.Fatalf("risk %+v, reading order %q", review.Risk, review.ReadingOrder)
	}
	if records := readReviewHistory(defaultSetupDirectory(resolved)); result.RecordID == "" || len(records) != 1 || records[0].ID != result.RecordID || len(records[0].Review.Findings) != 1 || records[0].Review.Branch != "review" || records[0].Review.Risk == nil || *records[0].Review.Risk != *review.Risk {
		t.Fatalf("history %+v, record %q", records, result.RecordID)
	}
	joined := strings.Join(notices, "\n")
	if !strings.Contains(joined, "A review sends the selected source to Ollama Cloud") || strings.Contains(joined, remoteTestKey) {
		t.Fatalf("notices:\n%s", joined)
	}
}

// Without a setup no review starts, and the result says what to run.
func TestServiceReviewWithoutASetupNamesTheFix(t *testing.T) {
	checkout := latestChangeCheckout(t)
	t.Setenv("HOME", t.TempDir())
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	_, result := waitRun(t, startServiceReview(context.Background(), resolved, reviewapp.ReviewRequest{}))
	if result.Code != 3 || result.Review != nil || !strings.Contains(result.Problem, "no Open Trestle setup") || result.Hint != "trestle init" {
		t.Fatalf("result %+v", result)
	}
}

// A run keeps its events for a late reader, wakes a waiting reader, and
// keeps only its first result.
func TestRunKeepsEventsForLateReaders(t *testing.T) {
	canceled := false
	run := reviewapp.NewRun(func() { canceled = true })
	_, wake := run.Events(0)
	run.Emit(reviewapp.Event{Kind: reviewapp.EventStage, Stage: "Indexing the repository"})
	select {
	case <-wake:
	default:
		t.Fatal("an event did not wake the reader")
	}
	run.Emit(reviewapp.Event{Kind: reviewapp.EventStageDone, Stage: "Indexing the repository"})
	if events, _ := run.Events(1); len(events) != 1 || events[0].Kind != reviewapp.EventStageDone {
		t.Fatalf("events from 1: %+v", events)
	}
	if events, _ := run.Events(99); len(events) != 0 {
		t.Fatalf("events past the end: %+v", events)
	}
	run.Cancel()
	run.Finish(reviewapp.Result{Code: 4})
	run.Finish(reviewapp.Result{Code: 1})
	if !canceled || run.Result().Code != 4 {
		t.Fatalf("canceled %v, result %+v", canceled, run.Result())
	}
}

// A review is named by the branch it covers, made safe to show, and by none
// when it covers no branch.
func TestReviewedBranch(t *testing.T) {
	checkout := latestChangeCheckout(t)
	commit := gitRevParse(t.Context(), checkout, "HEAD")
	for head, want := range map[string]string{"HEAD": "review", "refs/heads/base": "base", "refs/tags/v1": "", commit: ""} {
		if got := reviewedBranch(t.Context(), checkout, head); got != want {
			t.Errorf("%s: %q, want %q", head, got, want)
		}
	}
	if got := reviewedBranch(t.Context(), checkout, "refs/heads/a\u202eb"+strings.Repeat("x", 300)); !strings.HasPrefix(got, "a?b") || len(got) > maxBranchCharacters+3 {
		t.Errorf("unsafe name %q", got)
	}
	checkoutGit(t, checkout, "checkout", "-q", "--detach")
	if got := reviewedBranch(t.Context(), checkout, "HEAD"); got != "" {
		t.Errorf("detached: %q", got)
	}
}

// A record saved before branch names were kept still loads.
func TestARecordWithoutABranchLoads(t *testing.T) {
	dir := t.TempDir()
	head := strings.Repeat("ab", 20)
	if _, err := recordReviewHistory(t.Context(), dir, &reviewapp.Review{Status: "no_candidates", Head: head, Findings: []reviewapp.Finding{}}); err != nil {
		t.Fatal(err)
	}
	id := "20261101T090000Z-abababababab"
	old := `{"contract":"open-trestle/review-record","schema_version":1,"record":{"id":"` + id + `","recorded_at":"2026-11-01T09:00:00Z","review":{"status":"no_candidates","ci":"pass","finished":true,"base":"","head":"` + head + `","findings":[],"cost_micro_usd":0,"cost_known":false}}}` + "\n"
	if err := fileauthority.ReplaceProtectedFile(t.Context(), filepath.Join(dir, "reviews", id+".json"), []byte(old), maxReviewRecordBytes, nil); err != nil {
		t.Fatal(err)
	}
	records := readReviewHistory(dir)
	if len(records) != 2 || records[1].ID != id || records[1].Review.Branch != "" || records[1].Review.Risk != nil || records[1].Review.ReadingOrder != nil {
		t.Fatalf("records %+v", records)
	}
}

// Each finished review is kept in the history, newest first, and only the
// newest maxReviewHistory are kept.
func TestReviewHistoryKeepsTheNewestReviews(t *testing.T) {
	dir := t.TempDir()
	previous := spendingNow
	t.Cleanup(func() { spendingNow = previous })
	start := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	head := strings.Repeat("ab", 20)
	for index := range maxReviewHistory + 2 {
		spendingNow = func() time.Time { return start.Add(time.Duration(index) * time.Minute) }
		if _, err := recordReviewHistory(context.Background(), dir, &reviewapp.Review{Status: "no_candidates", Head: head, Findings: []reviewapp.Finding{}}); err != nil {
			t.Fatal(err)
		}
	}
	records := readReviewHistory(dir)
	if len(records) != maxReviewHistory || !records[0].RecordedAt.Equal(start.Add(time.Duration(maxReviewHistory+1)*time.Minute)) || !records[len(records)-1].RecordedAt.Equal(start.Add(2*time.Minute)) {
		t.Fatalf("%d records, newest %v, oldest %v", len(records), records[0].RecordedAt, records[len(records)-1].RecordedAt)
	}
	if _, err := recordReviewHistory(context.Background(), dir, &reviewapp.Review{Head: "HEAD"}); err == nil {
		t.Fatal("a review without a head commit was kept")
	}
}
