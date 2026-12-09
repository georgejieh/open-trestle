package context

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/artifact"
	"github.com/georgejieh/da-yu/internal/learning"
	"github.com/georgejieh/da-yu/internal/review"
)

func testLearning(t *testing.T, text string, paths []string, at time.Time) learning.Learning {
	t.Helper()
	value, err := learning.New(text, paths, at)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

// The packet carries the enabled learnings that match a reviewed changed
// file, most specific first, and none of the others.
func TestLearningsAreSelectedForTheReviewedFiles(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	notes := testLearning(t, "Notes are prose.", []string{"*.txt"}, at)
	everywhere := testLearning(t, "Name the caller.", nil, at.Add(time.Hour))
	goFiles := testLearning(t, "Go only.", []string{"**/*.go"}, at)
	disabled := testLearning(t, "Disabled.", nil, at.Add(2*time.Hour))
	disabled.Enabled = false
	configureTestHandler = func(h *Handler) { h.learnings = []learning.Learning{everywhere, goFiles, disabled, notes} }
	defer func() { configureTestHandler = nil }()
	result := assembleTextFallback(t, map[string][]byte{}, map[string][]byte{"notes.txt": []byte("a note\n")})
	if result.failure != 0 {
		t.Fatalf("failure=%s", result.failure)
	}
	applied, notListed, err := review.ContextLearningIDs(result.request.Payload())
	if err != nil || !slices.Equal(applied, []string{notes.ID, everywhere.ID}) || notListed != 0 {
		t.Fatalf("learnings=(%v,%d,%v)", applied, notListed, err)
	}
	if payload := string(result.request.Payload()); strings.Contains(payload, "Go only.") || strings.Contains(payload, "Disabled.") {
		t.Fatalf("an unselected learning was sent: %s", payload)
	}
}

// Past 16 matching learnings the packet carries 16 and counts the rest.
func TestLearningsPastSixteenAreCounted(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	var many []learning.Learning
	for index := range 20 {
		many = append(many, testLearning(t, fmt.Sprintf("Learning %d.", index), nil, at.Add(time.Duration(index)*time.Minute)))
	}
	configureTestHandler = func(h *Handler) { h.learnings = many }
	defer func() { configureTestHandler = nil }()
	result := assembleTextFallback(t, map[string][]byte{}, map[string][]byte{"notes.txt": []byte("a note\n")})
	if result.failure != 0 {
		t.Fatalf("failure=%s", result.failure)
	}
	applied, notListed, err := review.ContextLearningIDs(result.request.Payload())
	if err != nil || len(applied) != 16 || notListed != 4 || applied[0] != many[19].ID {
		t.Fatalf("learnings=(%v,%d,%v)", applied, notListed, err)
	}
}

func TestWithLearningsBindsTheLearningsIntoTheHandlerIdentity(t *testing.T) {
	store, _ := artifact.NewMemoryStore(artifact.ProtectionProcessPrivate, 16)
	clock := contextTestClock{time.UnixMilli(230)}
	calls, requestIdentity := 0, ""
	plain, err := NewHandler(store, clock, contextTestAuthorizer{identity: strings.Repeat("5", 64), calls: &calls, requestIdentity: &requestIdentity}, contextTestSanitizer{})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	entry := []learning.Learning{testLearning(t, "Check errors.", []string{"*.go"}, at)}
	bound, err := plain.WithLearnings(entry)
	if err != nil || bound.Validate() != nil || bound.HandlerIdentity() == plain.HandlerIdentity() {
		t.Fatalf("WithLearnings() = %v", err)
	}
	other, err := plain.WithLearnings([]learning.Learning{testLearning(t, "Check tests.", []string{"*.go"}, at)})
	if err != nil || other.HandlerIdentity() == bound.HandlerIdentity() {
		t.Fatal("different learnings share a handler identity")
	}
	invalid := entry[0]
	invalid.Text = ""
	for name, learnings := range map[string][]learning.Learning{"none": nil, "invalid": {invalid}, "repeated id": {entry[0], entry[0]}} {
		if _, err := plain.WithLearnings(learnings); err == nil {
			t.Fatalf("%s: learnings were bound", name)
		}
	}
	if _, err := bound.WithLearnings(entry); err == nil {
		t.Fatal("a second set of learnings was bound")
	}
	packetOnly, _ := NewPacketOnlyHandler(store, clock)
	if _, err := packetOnly.WithLearnings(entry); err == nil {
		t.Fatal("a packet-only handler took learnings")
	}
	if plain.learnings != nil {
		t.Fatal("WithLearnings changed the receiver")
	}
}
