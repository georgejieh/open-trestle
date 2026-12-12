package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/internal/brief"
	"github.com/georgejieh/da-yu/internal/learning"
)

var addedLearning = regexp.MustCompile(`Added (L-[0-9a-f]{8})\.`)

func runLearnCommand(t *testing.T, checkout, stdin string, args ...string) (int, string, string) {
	t.Helper()
	t.Chdir(checkout)
	var stdout, stderr bytes.Buffer
	code := runLearn(context.Background(), args, strings.NewReader(stdin), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// addLearning runs yu learn add and returns the new learning's ID.
func addLearning(t *testing.T, checkout string, args ...string) string {
	t.Helper()
	code, stdout, stderr := runLearnCommand(t, checkout, "", append([]string{"add"}, args...)...)
	id := addedLearning.FindStringSubmatch(stdout)
	if code != 0 || id == nil {
		t.Fatalf("add %q: exit=%d\n%s%s", args, code, stdout, stderr)
	}
	return id[1]
}

func TestLearnUsageErrors(t *testing.T) {
	folder := t.TempDir()
	for _, args := range [][]string{
		nil,
		{"forget"},
		{"add"},
		{"add", "a", "b"},
		{"add", "   "},
		{"add", "bell\a"},
		{"add", strings.Repeat("x", 501)},
		{"add", "x", "--paths", "../a"},
		{"add", "x", "--text", "y"},
		{"list", "L-1a2b3c4d"},
		{"export", "--yes"},
		{"edit", "L-1a2b3c4d"},
		{"edit", "L-1A2B3C4D", "--text", "x"},
		{"edit", "L-1a2b3c4d", "--text", "a", "--text", "b"},
		{"disable"},
		{"enable", "L-1a2b3c4d", "L-9f8e7d6c"},
		{"remove", "F-0123456789ab"},
		{"import"},
		{"import", "a.json", "--paths", "*.go"},
	} {
		code, stdout, stderr := runLearnCommand(t, folder, "", args...)
		if code != 2 || stdout != "" || !strings.HasPrefix(stderr, "yu learn: ") || !strings.Contains(stderr, "usage: yu learn add TEXT") {
			t.Fatalf("%q: exit=%d\nstdout:\n%s\nstderr:\n%s", args, code, stdout, stderr)
		}
	}
	if code, stdout, _ := runLearnCommand(t, folder, "", "--help"); code != 0 || !strings.HasPrefix(stdout, "usage: yu learn add TEXT [--paths GLOB]...\n") {
		t.Fatalf("--help: exit=%d\n%s", code, stdout)
	}
	if code, _, stderr := runLearnCommand(t, folder, "", "list"); code != 2 || !strings.Contains(stderr, "not inside a Git checkout") {
		t.Fatalf("outside a checkout: exit=%d\n%s", code, stderr)
	}
}

// Each command changes the store and says what it did; a secret in the text
// is kept masked.
func TestLearnCommands(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	fakeBriefMasker(t)
	if code, stdout, _ := runLearnCommand(t, checkout, "", "list"); code != 0 || stdout != "No learnings yet; yu learn add keeps one.\n" {
		t.Fatalf("empty list: exit=%d\n%s", code, stdout)
	}
	code, stdout, stderr := runLearnCommand(t, checkout, "", "add", "Never log the token "+localModelSecret+".", "--paths", "*.go", "--paths", "cmd/**")
	id := addedLearning.FindStringSubmatch(stdout)
	if code != 0 || id == nil || !strings.Contains(stdout, "kept masked with *") || !strings.Contains(stdout, "for files matching *.go, cmd/**.") {
		t.Fatalf("add: exit=%d\n%s%s", code, stdout, stderr)
	}
	path := filepath.Join(reviewStateFolderFor(t, checkout), learningsFileName)
	content, err := readProtectedFile(path, learning.MaxBytes)
	if err != nil || strings.Contains(string(content), localModelSecret) || !strings.Contains(string(content), "Never log the token "+strings.Repeat("*", len(localModelSecret))+".") {
		t.Fatalf("the store: %v\n%s", err, content)
	}
	whole := addLearning(t, checkout, "Prefer table-driven tests.\nKeep them short.")
	if code, stdout, _ := runLearnCommand(t, checkout, "", "list"); code != 0 ||
		!strings.Contains(stdout, "  "+id[1]+"  enabled   files matching *.go, cmd/**  added ") ||
		!strings.Contains(stdout, "  "+whole+"  enabled   every file  added ") ||
		!strings.Contains(stdout, "\n      Prefer table-driven tests.\n      Keep them short.\n") {
		t.Fatalf("list: exit=%d\n%s", code, stdout)
	}
	for _, step := range []struct {
		args []string
		want string
	}{
		{[]string{"disable", whole}, "Disabled " + whole + ". Later reviews leave it out until you enable it.\n"},
		{[]string{"enable", whole}, "Enabled " + whole + ". Later reviews apply it again.\n"},
		{[]string{"edit", whole, "--text", "Prefer subtests.", "--paths", "internal/**"}, "Changed " + whole + ".\n"},
		{[]string{"remove", id[1]}, "Removed " + id[1] + ".\n"},
	} {
		if code, stdout, stderr := runLearnCommand(t, checkout, "", step.args...); code != 0 || stdout != step.want {
			t.Fatalf("%q: exit=%d\n%s%s", step.args, code, stdout, stderr)
		}
	}
	learnings, err := readLearnings(path)
	if err != nil || len(learnings) != 1 || learnings[0].ID != whole || learnings[0].Text != "Prefer subtests." || learnings[0].Paths[0] != "internal/**" || !learnings[0].Enabled {
		t.Fatalf("after the changes: %+v %v", learnings, err)
	}
	if code, _, stderr := runLearnCommand(t, checkout, "", "remove", id[1]); code != 2 || !strings.Contains(stderr, "no learning of this repository has the id "+id[1]) || !strings.Contains(stderr, "-> yu learn list") {
		t.Fatalf("an unknown id: exit=%d\n%s", code, stderr)
	}
	if code, stdout, _ := runLearnCommand(t, checkout, "", "export"); code != 0 || !strings.HasPrefix(stdout, "{\n  \"contract\": \"da-yu/learnings\"") || !strings.Contains(stdout, `"id": "`+whole+`"`) {
		t.Fatalf("export: exit=%d\n%s", code, stdout)
	}
}

// Without the secret scanner nothing is kept, and the next step is yu doctor.
func TestLearnNeedsTheSecretScanner(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	previous := briefMasker
	briefMasker = func(io.Writer) brief.Masker { return nil }
	t.Cleanup(func() { briefMasker = previous })
	code, stdout, stderr := runLearnCommand(t, checkout, "", "add", "Prefer table-driven tests.")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "yu learn: the secret scanner is not installed") || !strings.Contains(stderr, "-> yu doctor") {
		t.Fatalf("exit=%d\n%s%s", code, stdout, stderr)
	}
	if _, err := os.Lstat(filepath.Join(reviewStateFolderFor(t, checkout), learningsFileName)); !os.IsNotExist(err) {
		t.Fatalf("a store was written: %v", err)
	}
}

// The 201st learning is refused with the step that makes room.
func TestLearnRefusesThe201st(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	fakeBriefMasker(t)
	folder := reviewStateFolderFor(t, checkout)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	err := changeLearnings(context.Background(), folder, func([]learning.Learning) ([]learning.Learning, error) {
		var many []learning.Learning
		for index := range learning.MaxLearnings {
			value, err := learning.New(fmt.Sprintf("learning %d", index), nil, at)
			if err != nil {
				return nil, err
			}
			many = append(many, value)
		}
		return many, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runLearnCommand(t, checkout, "", "add", "one more")
	if code != 2 || !strings.Contains(stderr, "200 learnings are kept already") || !strings.Contains(stderr, "-> yu learn remove ID") {
		t.Fatalf("exit=%d\n%s", code, stderr)
	}
}

// saveLearning keeps a learning for yu learn add, yu discuss --learn, the
// terminal app and the web UI alike: it masks a secret, keeps the review and
// finding the learning came from, and refuses a long text, a text it cannot
// scan and the 201st learning without changing the store.
func TestSaveLearningIsTheSameForEverySurface(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	fakeBriefMasker(t)
	folder := reviewStateFolderFor(t, checkout)
	path := filepath.Join(folder, learningsFileName)
	from := &learning.From{Record: "20261201T100000Z-0123456789ab", Key: "F-0123456789ab"}
	saved, masked, err := saveLearning(t.Context(), folder, "  Never log "+localModelSecret+".  ", []string{"calc/*.go"}, from, io.Discard)
	if err != nil || !masked || saved.Text != "Never log "+strings.Repeat("*", len(localModelSecret))+"." || saved.From == nil || *saved.From != *from || len(saved.Paths) != 1 || !saved.Enabled {
		t.Fatalf("saved %+v, masked %t: %v", saved, masked, err)
	}
	learnings, err := readLearnings(path)
	if err != nil || len(learnings) != 1 || learnings[0].ID != saved.ID || learnings[0].Text != saved.Text || *learnings[0].From != *from {
		t.Fatalf("the store: %+v %v", learnings, err)
	}
	if _, masked, err := saveLearning(t.Context(), folder, "Prefer early returns.", nil, nil, io.Discard); err != nil || masked {
		t.Fatalf("a learning without a secret or a finding: masked %t: %v", masked, err)
	}
	if _, _, err := saveLearning(t.Context(), folder, strings.Repeat("x", learning.MaxTextBytes+1), nil, nil, io.Discard); !errors.Is(err, learning.ErrTextLong) {
		t.Fatalf("a long text: %v", err)
	}
	if _, _, err := saveLearning(t.Context(), folder, "x", nil, &learning.From{Record: "r1", Key: "F-0123456789ab"}, io.Discard); err == nil {
		t.Fatal("a learning from no saved review was kept")
	}
	previous := briefMasker
	briefMasker = func(io.Writer) brief.Masker { return nil }
	_, _, err = saveLearning(t.Context(), folder, "Name the caller.", nil, nil, io.Discard)
	briefMasker = previous
	if !errors.Is(err, errScannerMissing) {
		t.Fatalf("without the scanner: %v", err)
	}
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	err = changeLearnings(t.Context(), folder, func(learnings []learning.Learning) ([]learning.Learning, error) {
		for index := len(learnings); index < learning.MaxLearnings; index++ {
			value, err := learning.New(fmt.Sprintf("learning %d", index), nil, at)
			if err != nil {
				return nil, err
			}
			learnings = append(learnings, value)
		}
		return learnings, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := saveLearning(t.Context(), folder, "one more", nil, nil, io.Discard); !errors.Is(err, learning.ErrFull) {
		t.Fatalf("the 201st: %v", err)
	}
	if learnings, err := readLearnings(path); err != nil || len(learnings) != learning.MaxLearnings {
		t.Fatalf("the store holds %d: %v", len(learnings), err)
	}
}

// Import shows each learning and asks; --yes adds without asking, and
// without a terminal it refuses unless --yes is given.
func TestLearnImportAsks(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	fakeBriefMasker(t)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	first, err := learning.New("Prefer table-driven tests.", []string{"*.go"}, at)
	if err != nil {
		t.Fatal(err)
	}
	second, err := learning.New("Never log "+localModelSecret+".", nil, at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := learning.Encode([]learning.Learning{first, second})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "learnings.json")
	if err := os.WriteFile(file, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runLearnCommand(t, checkout, "", "import", file)
	if code != 2 || !strings.Contains(stderr, "importing needs your confirmation of each learning: run yu learn import in a terminal, or pass --yes. Nothing was added.") {
		t.Fatalf("without a terminal: exit=%d\n%s%s", code, stdout, stderr)
	}
	previous := learnTerminal
	learnTerminal = func(io.Reader) bool { return true }
	t.Cleanup(func() { learnTerminal = previous })
	code, stdout, stderr = runLearnCommand(t, checkout, "y\nn\n", "import", file)
	if code != 0 || strings.Count(stdout, "Add this learning? (y/N):") != 2 || !strings.Contains(stdout, "Prefer table-driven tests.") ||
		strings.Contains(stdout, localModelSecret) || !strings.Contains(stdout, "Added 1 of 2 learnings.\n") {
		t.Fatalf("asked: exit=%d\n%s%s", code, stdout, stderr)
	}
	learnings, err := readLearnings(filepath.Join(reviewStateFolderFor(t, checkout), learningsFileName))
	if err != nil || len(learnings) != 1 || learnings[0].ID != first.ID {
		t.Fatalf("after the answers: %+v %v", learnings, err)
	}
	learnTerminal = func(io.Reader) bool { return false }
	code, stdout, stderr = runLearnCommand(t, checkout, "", "import", file, "--yes")
	if code != 0 || strings.Contains(stdout, "Add this learning?") || !strings.Contains(stdout, first.ID+" is kept already; skipped.\n") || !strings.Contains(stdout, "Added 1 of 2 learnings.\n") {
		t.Fatalf("--yes: exit=%d\n%s%s", code, stdout, stderr)
	}
	content, err := readProtectedFile(filepath.Join(reviewStateFolderFor(t, checkout), learningsFileName), learning.MaxBytes)
	if err != nil || strings.Contains(string(content), localModelSecret) || !strings.Contains(string(content), second.ID) {
		t.Fatalf("the store: %v\n%s", err, content)
	}
	if code, _, stderr := runLearnCommand(t, checkout, "", "import", filepath.Join(t.TempDir(), "missing.json"), "--yes"); code != 2 || !strings.Contains(stderr, "cannot be opened") {
		t.Fatalf("a missing file: exit=%d\n%s", code, stderr)
	}
	if err := os.WriteFile(file, []byte(`{"learnings": []}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runLearnCommand(t, checkout, "", "import", file, "--yes"); code != 2 || !strings.Contains(stderr, "is not a learnings file") || !strings.Contains(stderr, "-> yu learn export") {
		t.Fatalf("not a learnings file: exit=%d\n%s", code, stderr)
	}
}

// A review sends the enabled learnings that match a changed file to the
// finder alone, and names them in its result.
func TestReviewSendsLearningsToTheFinderOnly(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	fakeBriefMasker(t)
	goFiles := addLearning(t, checkout, "Prefer early returns.", "--paths", "*.go")
	everywhere := addLearning(t, checkout, "Name the caller in each finding.")
	addLearning(t, checkout, "Docs use plain words.", "--paths", "docs/**")
	off := addLearning(t, checkout, "Disabled learning text.")
	if code, _, stderr := runLearnCommand(t, checkout, "", "disable", off); code != 0 {
		t.Fatalf("disable: %s", stderr)
	}
	transport := latestFixtureTransport(t)
	code, stdout, stderr := runReviewCommand(t, checkout, "--no-checks")
	if code != 4 || len(transport.payloads) != 2 {
		t.Fatalf("exit=%d payloads=%d\nstdout:\n%s\nstderr:\n%s", code, len(transport.payloads), stdout, stderr)
	}
	generation, verification := transport.payloads[0], transport.payloads[1]
	if !strings.Contains(generation, `"learnings":{"authority":"reviewer_stated_unverified","items":[{"id":"`+goFiles+`","text":"Prefer early returns.","risk_flags":[]},{"id":"`+everywhere+`"`) ||
		strings.Contains(generation, "Docs use plain words.") || strings.Contains(generation, "Disabled learning text.") {
		t.Fatalf("the finder's request:\n%s", generation)
	}
	if strings.Contains(verification, `"learnings"`) || strings.Contains(verification, "Prefer early returns.") || strings.Contains(verification, "Name the caller") {
		t.Fatalf("the checker's request carries learnings:\n%s", verification)
	}
	if !strings.Contains(stdout, "learnings applied: 2 ("+goFiles+", "+everywhere+")\n") {
		t.Fatalf("the result does not name the learnings:\n%s", stdout)
	}
	code, stdout, _ = runReviewCommand(t, checkout, "--branch", "--no-checks", "--format", "json")
	if code != 4 || !strings.Contains(stdout, `"learnings":["`+goFiles+`","`+everywhere+`"]`) {
		t.Fatalf("JSON: exit=%d\n%s", code, stdout)
	}
}
