package main

import (
	"bytes"
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/internal/review"
)

// sentRequest is what a request sends: its trusted system channel, then its
// payload.
func sentRequest(t *testing.T, payload []byte) []byte {
	t.Helper()
	system, err := review.TrustedModelRequestInstructions(payload)
	if err != nil {
		t.Fatal(err)
	}
	return append([]byte(system), payload...)
}

func commonPrefix(a, b []byte) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// requireSharedThrough fails unless each request repeats the one before it
// up to where marker starts in the later one.
func requireSharedThrough(t *testing.T, label string, sent [][]byte, marker string) {
	t.Helper()
	if len(sent) < 2 {
		t.Fatalf("%s: %d requests", label, len(sent))
	}
	for i := 1; i < len(sent); i++ {
		at := bytes.Index(sent[i], []byte(marker))
		if at < 0 || commonPrefix(sent[i-1], sent[i]) < at {
			t.Fatalf("%s %d shares %d bytes with the one before, want %d (through %s)", label, i, commonPrefix(sent[i-1], sent[i]), at, marker)
		}
	}
}

// The checker requests of a review set share everything before their
// candidates, its finder requests share the codebase facts that open them,
// and so does each turn of a finding discussion with the one before it; each
// investigation turn repeats the one before it through its tool results, or
// through its sources after a read.
func TestRequestsOfAReviewShareTheirPrefix(t *testing.T) {
	t.Run("members of a review set", func(t *testing.T) {
		f := newCheckoutModelFixture(t, localModelFixtureOptions{chatCompletions: true})
		runLocalModelSet(t, f, []string{"--specialists", "backend,bug_hunter"}, 4)
		_, captures := f.verification.snapshot()
		sent := [][]byte{}
		for _, capture := range captures {
			if !bytes.HasPrefix(capture.Payload, []byte(`{"contract":"open-trestle/verification-context-packet","schema_version":14,"codebase":{`)) {
				t.Fatalf("a checker request does not open with the codebase facts: %.160s", capture.Payload)
			}
			sent = append(sent, sentRequest(t, capture.Payload))
		}
		requireSharedThrough(t, "checker request", sent, `"candidates":`)
		// A specialist's guidance ends the system channel, so the finder
		// payloads are compared alone: each repeats the codebase facts before
		// any identity of its run.
		_, captures = f.generation.snapshot()
		payloads := [][]byte{}
		for _, capture := range captures {
			if !bytes.HasPrefix(capture.Payload, []byte(`{"contract":"open-trestle/review-context-packet","schema_version":13,"codebase":{`)) {
				t.Fatalf("a finder request does not open with the codebase facts: %.160s", capture.Payload)
			}
			payloads = append(payloads, capture.Payload)
		}
		requireSharedThrough(t, "finder payload", payloads, `,"review_scope_identity":`)
	})
	t.Run("discussion turns", func(t *testing.T) {
		checkout, _, transport, record := reviewedChange(t)
		for _, message := range []string{"Callers never pass zero; the API documents it.", "Why does a zero matter?", "And for negative values?"} {
			if code, _, stderr := runDiscussCommand(t, checkout, "--review", record.ID, "--finding", "1", message); code != 0 {
				t.Fatal(stderr)
			}
		}
		sent := [][]byte{}
		for _, payload := range transport.payloads[2:] {
			sent = append(sent, sentRequest(t, []byte(payload)))
		}
		requireSharedThrough(t, "discussion turn", sent, `,"source_coverage":`)
	})
	t.Run("investigation turns", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		f, endpoint, policy, path := newInvestigationFixture(t, "", cancel)
		writeInvestigationPolicy(t, path, policy)
		f.args = replaceLocalGitChangeValue(f.args, "--timeout", "30s")
		var stdout, stderr bytes.Buffer
		if code := runWithContext(ctx, f.args, &stdout, &stderr); code != 4 {
			t.Fatalf("exit=%d %s", code, stderr.String())
		}
		turns := []investigationCapture{}
		for _, capture := range endpoint.snapshot() {
			if capture.packet.Task == "candidate_generation" {
				turns = append(turns, capture)
			}
		}
		// A turn after a read also carries the lines read as a new source, so
		// it shares the turn before it through that turn's sources.
		for i := 1; i < len(turns); i++ {
			earlier, later := sentRequest(t, turns[i-1].raw), sentRequest(t, turns[i].raw)
			marker := `],"turn":`
			if !reflect.DeepEqual(turns[i-1].packet.Sources, turns[i].packet.Sources) {
				marker = `],"source_omissions":`
			}
			if at := bytes.Index(earlier, []byte(marker)); at < 0 || commonPrefix(earlier, later) < at {
				t.Fatalf("investigation turn %d shares %d bytes with the one before, want %d (through %s)", i+1, commonPrefix(earlier, later), at, marker)
			}
		}
		if len(turns) < 3 {
			t.Fatalf("%d investigation turns", len(turns))
		}
	})
}
