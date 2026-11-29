package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

const reviewNote = "Totals must match the bank's export.\nNegative amounts are refunds."

// sentNote reports whether every request carries note in its stated intent.
func sentNote(payloads []string, note string) bool {
	quoted, _ := json.Marshal(note)
	for _, payload := range payloads {
		if !strings.Contains(payload, `"reviewer_note":{"authority":"reviewer_stated_unverified","text":`+string(quoted)) {
			return false
		}
	}
	return len(payloads) > 0
}

func TestReviewNoteFlags(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, content []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	parse := func(args ...string) (latestReviewOptions, int, string) {
		var stdout, stderr bytes.Buffer
		options, code, _ := parseLatestReviewFlags(args, &stdout, &stderr)
		return options, code, stderr.String()
	}
	if options, code, _ := parse("--note", "  "+strings.ReplaceAll(reviewNote, "\n", "\r\n")+"\n"); code != 0 || options.note != reviewNote {
		t.Fatalf("--note: code %d, note %q", code, options.note)
	}
	bom := string(rune(0xfeff))
	if options, code, _ := parse("--note-file", write("note.txt", []byte(bom+reviewNote+"\r\n"))); code != 0 || options.note != reviewNote {
		t.Fatalf("--note-file: code %d, note %q", code, options.note)
	}
	if options, code, _ := parse("--note", " \n "); code != 0 || options.note != "" {
		t.Fatalf("a blank note: code %d, note %q", code, options.note)
	}
	for name, args := range map[string][]string{
		"both":         {"--note", "a", "--note-file", write("both.txt", []byte("b"))},
		"over 4 KiB":   {"--note-file", write("long.txt", bytes.Repeat([]byte("x"), 4097))},
		"not UTF-8":    {"--note-file", write("latin1.txt", []byte("caf\xe9"))},
		"control":      {"--note", "a\x1b[2Jb"},
		"missing file": {"--note-file", filepath.Join(dir, "missing.txt")},
		"given twice":  {"--note", "a", "--note", "b"},
	} {
		if _, code, stderr := parse(args...); code != 2 || name != "given twice" && name != "both" && !strings.Contains(stderr, "Nothing was sent.") {
			t.Fatalf("%s: code %d, stderr %q", name, code, stderr)
		}
	}
	command := latestReviewCommand([]string{"--format", "text"}, "a", "b", latestReviewOptions{note: reviewNote})
	if got := command[len(command)-2:]; got[0] != "--note" || got[1] != reviewNote {
		t.Fatalf("command = %q", command)
	}
	if command := latestReviewCommand([]string{"--format", "text"}, "a", "b", latestReviewOptions{}); strings.Contains(strings.Join(command, " "), "--note") {
		t.Fatalf("a review without a note passes --note: %q", command)
	}
}

// `trestle review --note-file` sends the note to the finder and the checker
// and keeps it with the review in the history.
func TestReviewNoteReachesBothModelsAndTheHistory(t *testing.T) {
	checkout := latestChangeCheckout(t)
	dir := latestChangeSetup(t, checkout)
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte(reviewNote+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	transport := latestFixtureTransport(t)
	code, stdout, stderr := runReviewCommand(t, checkout, "--no-checks", "--note-file", path)
	if code != 4 || len(transport.payloads) != 2 || !sentNote(transport.payloads, reviewNote) {
		t.Fatalf("trestle review: exit=%d payloads=%d\nstdout:\n%s\nstderr:\n%s", code, len(transport.payloads), stdout, stderr)
	}
	if !strings.Contains(stdout, `your note (unverified): "Totals must match the bank's export. Negative amounts are refunds."`+"\n") {
		t.Fatalf("the result does not show the note:\n%s", stdout)
	}
	if records := readReviewHistory(dir); len(records) != 1 || records[0].Review.Note != reviewNote {
		t.Fatalf("history %+v", records)
	}
}

// A front end's note reaches both models, comes back with the review, and a
// note that is not one sends nothing.
func TestServiceReviewSendsTheNote(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	transport := latestFixtureTransport(t)
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	_, refused := waitRun(t, startServiceReview(context.Background(), resolved, reviewapp.ReviewRequest{Checks: "skip", Note: strings.Repeat("x", 4097)}))
	if refused.Code != 2 || refused.Review != nil || !strings.Contains(refused.Problem, "over 4 KiB") || len(transport.payloads) != 0 {
		t.Fatalf("an oversized note: %+v, %d payloads", refused, len(transport.payloads))
	}
	_, result := waitRun(t, startServiceReview(context.Background(), resolved, reviewapp.ReviewRequest{Checks: "skip", Note: " " + reviewNote + " "}))
	if result.Code != 4 || result.Review == nil || result.Review.Note != reviewNote || !sentNote(transport.payloads, reviewNote) {
		t.Fatalf("result %+v, %d payloads", result, len(transport.payloads))
	}
	if records := readReviewHistory(defaultSetupDirectory(resolved)); len(records) != 1 || records[0].Review.Note != reviewNote {
		t.Fatalf("history %+v", records)
	}
}

// Every member of a specialist set gives its finder and its checker the same
// note.
func TestReviewSetMembersShareTheNote(t *testing.T) {
	f := newLocalModelFixture(t, localModelFixtureOptions{})
	runLocalModelSet(t, f, []string{"--specialists", "backend", "--note", reviewNote}, 4)
	_, generated := f.generation.snapshot()
	_, verified := f.verification.snapshot()
	if len(generated) != 2 || len(verified) != 2 {
		t.Fatalf("%d generation and %d verification requests", len(generated), len(verified))
	}
	want := ""
	for _, capture := range append(generated, verified...) {
		if !bytes.Contains(capture.Packet.StatedIntent, []byte(`"reviewer_note":`)) {
			t.Fatalf("a request has no note: %s", capture.Packet.StatedIntent)
		}
		var intent struct {
			Note json.RawMessage `json:"reviewer_note"`
		}
		if err := json.Unmarshal(capture.Packet.StatedIntent, &intent); err != nil {
			t.Fatal(err)
		}
		if want == "" {
			want = string(intent.Note)
		}
		if string(intent.Note) != want {
			t.Fatalf("members sent different notes: %s and %s", want, intent.Note)
		}
	}
	quoted, _ := json.Marshal(reviewNote)
	if !strings.Contains(want, `"text":`+string(quoted)) {
		t.Fatalf("note = %s", want)
	}
}
