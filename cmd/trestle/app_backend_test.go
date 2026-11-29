package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// The terminal app's turn is the same one, and the kept turns of its home are
// safe to show.
func TestTerminalBackendDiscussesAFinding(t *testing.T) {
	checkout, dir, transport, record := reviewedChange(t)
	t.Chdir(checkout)
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	backend := terminalBackend{checkout: resolved}
	request := reviewapp.DiscussionRequest{RecordID: record.ID, Finding: record.Review.Findings[0].Identity, Message: "Callers never pass zero.", Recheck: true}
	result := backend.Discuss(t.Context(), request)
	if result.Code != 0 || result.Turn == nil || !result.Turn.Recheck || result.Turn.Answer != remoteDiscussionAnswer || len(transport.payloads) != 3 {
		t.Fatalf("result %+v", result)
	}
	if _, err := appendDiscussionTurn(t.Context(), dir, record.ID, request.Finding, reviewapp.DiscussionTurn{Message: "a‮b", Answer: "c[31md", Verdict: "unclear"}); err != nil {
		t.Fatal(err)
	}
	turns := backend.Home(t.Context()).History[0].Discussions[0].Turns
	if len(turns) != 2 || turns[1].Message != "a?b" || turns[1].Answer != "c?[31md" {
		t.Fatalf("turns %+v", turns)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if result := backend.Discuss(canceled, request); result.Turn != nil || result.Code == 0 || result.Problem == "" || len(transport.payloads) != 3 {
		t.Fatalf("a stopped turn: %+v", result)
	}
}
