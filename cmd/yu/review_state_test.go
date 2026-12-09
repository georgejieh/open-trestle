package main

import (
	"bytes"
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/diagnostics"
	"github.com/georgejieh/da-yu/internal/evidence"
	"github.com/georgejieh/da-yu/internal/fileauthority"
	"github.com/georgejieh/da-yu/internal/reviewapp"
	"github.com/georgejieh/da-yu/localreview"
)

var (
	findingKeyLine   = regexp.MustCompile("\nkey: (F-[0-9a-f]{12})\n")
	findingKeyDigits = regexp.MustCompile(`F-[0-9a-f]{12}`)
)

// maskFindingKeys hides the digits of each finding key, which depend on the
// checkout's folder.
func maskFindingKeys(text string) string {
	return findingKeyDigits.ReplaceAllString(text, "F-xxxxxxxxxxxx")
}

// reviewStateFolderFor is the review state folder `yu review` uses for
// a checkout with a setup.
func reviewStateFolderFor(t *testing.T, checkout string) string {
	t.Helper()
	t.Chdir(checkout)
	top, err := findRepositoryCheckout(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	repo, err := loadRepositorySetup(t.Context(), top, discoverSetupDirectory(t.Context(), top))
	if err != nil {
		t.Fatal(err)
	}
	_, repository, err := parseModelReviewTemplate(repo.template)
	if err != nil {
		t.Fatal(err)
	}
	folder, _, err := reviewStateDirectory(repository, top)
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

func runStateCommand(t *testing.T, checkout string) (int, string, string) {
	t.Helper()
	t.Chdir(checkout)
	var stdout, stderr bytes.Buffer
	code := run([]string{"state"}, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// A finding keeps its key across reviews of the same code, and text,
// Markdown, SARIF, the history and `yu state` all carry it.
func TestReviewKeepsFindingKeysAcrossReviews(t *testing.T) {
	checkout := latestChangeCheckout(t)
	dir := latestChangeSetup(t, checkout)
	latestFixtureTransport(t)
	code, stdout, stderr := runReviewCommand(t, checkout)
	key := findingKeyLine.FindStringSubmatch(stdout)
	if code != 4 || key == nil || strings.Contains(stderr, "could not be used") {
		t.Fatalf("exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "\nsource: a.go:2-2\nkey: "+key[1]+"\nmessage: ") {
		t.Fatalf("the key does not follow the location:\n%s", stdout)
	}
	if code, stdout, _ = runReviewCommand(t, checkout, "--branch", "--format", "markdown"); code != 4 || !strings.Contains(stdout, "`a.go:2-2`, `"+key[1]+"`") {
		t.Fatalf("Markdown: exit=%d\n%s", code, stdout)
	}
	if code, stdout, _ = runReviewCommand(t, checkout, "--branch", "--format", "sarif"); code != 4 || !strings.Contains(stdout, `"daYuFindingKey/v1":"`+key[1]+`"`) {
		t.Fatalf("SARIF: exit=%d\n%s", code, stdout)
	}
	if records := readReviewHistory(dir); len(records) == 0 || len(records[0].Review.Findings) != 1 || records[0].Review.Findings[0].Key != key[1] {
		t.Fatalf("history %+v", records)
	}
	code, stdout, stderr = runStateCommand(t, checkout)
	folder := reviewStateFolderFor(t, checkout)
	if code != 0 || stdout != "Review state: "+folder+"\nTracked findings: 1 open, 0 ignored, 0 gone, 0 not reported, 0 no longer found (1 in all)\n" || stderr != "" {
		t.Fatalf("yu state: exit=%d\n%s%s", code, stdout, stderr)
	}
	content, err := readProtectedFile(filepath.Join(folder, findingsFileName), 1<<22)
	if err != nil || strings.Contains(string(content), remoteTestKey) || strings.Contains(string(content), localModelSecret) {
		t.Fatalf("the store is not protected or holds a secret: %v", err)
	}
}

// A store that cannot be read is left as it is: the review runs, gives its
// findings keys of its own and says so in one line.
func TestAnUnreadableStoreLeavesTheReviewRunning(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	latestFixtureTransport(t)
	folder := reviewStateFolderFor(t, checkout)
	if err := fileauthority.MkdirAllPrivate(folder); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, findingsFileName)
	broken := "{\"contract\":\"da-yu/finding-tracking\",\"schema_version\":1,\"findings\":[\n{\"key\":\"F-0\"}]}\n"
	if err := fileauthority.ReplaceProtectedFile(t.Context(), path, []byte(broken), 1<<20, nil); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runReviewCommand(t, checkout)
	if code != 4 || findingKeyLine.FindStringSubmatch(stdout) == nil || strings.Count(strings.Join(strings.Fields(stderr), " "), "could not be used") != 1 {
		t.Fatalf("exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if content, err := readProtectedFile(path, 1<<20); err != nil || string(content) != broken {
		t.Fatalf("the broken store was changed: %q %v", content, err)
	}
	if code, stdout, _ := runStateCommand(t, checkout); code != 1 || !strings.Contains(stdout, "Tracked findings: findings.json cannot be read (") {
		t.Fatalf("yu state: exit=%d\n%s", code, stdout)
	}
}

func TestStateWithoutASetupNamesTheFix(t *testing.T) {
	checkout := latestChangeCheckout(t)
	t.Setenv("HOME", t.TempDir())
	if code, stdout, stderr := runStateCommand(t, checkout); code != 3 || stdout != "" || !strings.Contains(stderr, "no Da Yu setup yet") || !strings.Contains(stderr, "-> yu init") {
		t.Fatalf("exit=%d\n%s%s", code, stdout, stderr)
	}
}

// Clones of a repository with a host share its review state; repositories
// with no origin, whose labels name only the folder and owner, are told
// apart by their checkout.
func TestReviewStateFolderFollowsTheRepository(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	hosted, err := evidence.NewRepositoryIdentity("github.com", []string{"owner"}, "app")
	if err != nil {
		t.Fatal(err)
	}
	local, err := evidence.NewRepositoryIdentity("local", []string{"someone"}, "app")
	if err != nil {
		t.Fatal(err)
	}
	one, _, _ := reviewStateDirectory(hosted, "/work/app")
	other, _, _ := reviewStateDirectory(hosted, "/elsewhere/app")
	if one != other || filepath.Dir(one) != filepath.Join(state, "da-yu", "repositories") || !regexp.MustCompile(`^app-[0-9a-f]{16}$`).MatchString(filepath.Base(one)) {
		t.Fatalf("hosted clones: %s and %s", one, other)
	}
	first, _, _ := reviewStateDirectory(local, "/work/app")
	second, _, _ := reviewStateDirectory(local, "/elsewhere/app")
	if first == second || first == one {
		t.Fatalf("repositories with no origin share %s", first)
	}
}

// One review updates the store at a time: a second waits, then runs without
// it; once the first is kept, the next review reads it.
func TestOneReviewUpdatesTheStoreAtATime(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	previous := reviewStateLockWait
	reviewStateLockWait = 50 * time.Millisecond
	t.Cleanup(func() { reviewStateLockWait = previous })
	repository, err := evidence.NewRepositoryIdentity("github.com", []string{"owner"}, "app")
	if err != nil {
		t.Fatal(err)
	}
	finding := localreview.ReportFinding{Identity: "identity-1", Title: "Division by zero in Divide", Claim: "Divide does not check its divisor.", Severity: diagnostics.SeverityError, Path: "calc.go", StartLine: 3, EndLine: 4, Category: "correctness", EvidenceIDs: []string{"evidence"}}
	view := &reviewView{finished: true, ranked: localreview.RankFindings(localreview.DeduplicateFindings([]localreview.FindingOrigin{{Label: "general", Findings: []localreview.ReportFinding{finding}}}))}
	head := strings.Repeat("a", 40)
	first := newFindingTracker(repository, t.TempDir(), "")
	keys := first.assign(context.Background(), view, head)
	if len(keys) != 1 || first.unusable != nil {
		t.Fatalf("first: %v %v", keys, first.unusable)
	}
	second := newFindingTracker(repository, t.TempDir(), "")
	second.assign(context.Background(), view, head)
	if !strings.Contains(second.unusableLine(), "another review is updating it") || second.updated != nil {
		t.Fatalf("second: %q", second.unusableLine())
	}
	if err := first.save(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	finding.Identity = "identity-2"
	view.ranked = localreview.RankFindings(localreview.DeduplicateFindings([]localreview.FindingOrigin{{Label: "general", Findings: []localreview.ReportFinding{finding}}}))
	third := newFindingTracker(repository, t.TempDir(), "")
	again := third.assign(context.Background(), view, head)
	if again["identity-2"] != keys["identity-1"] || third.unusable != nil {
		t.Fatalf("third: %v, first %v, %v", again, keys, third.unusable)
	}
	if err := third.save(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
}

// A record keeps its findings' keys; a record kept before keys reads with
// none, and a record of a newer version is left out.
func TestARecordKeepsFindingKeys(t *testing.T) {
	dir := t.TempDir()
	head := strings.Repeat("cd", 20)
	finding := reviewapp.Finding{Rank: 1, Identity: "identity", Key: "F-0123456789ab", Severity: "high", Title: "title", Claim: "claim", Path: "a.go", Side: "head", StartLine: 1, EndLine: 1}
	id, err := recordReviewHistory(t.Context(), dir, &reviewapp.Review{Status: "findings", Head: head, Findings: []reviewapp.Finding{finding}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reviews", id+".json")
	content, err := readProtectedFile(path, maxReviewRecordBytes)
	if err != nil || !strings.Contains(string(content), `"schema_version":2`) || !strings.Contains(string(content), `"key":"F-0123456789ab"`) {
		t.Fatalf("record %s %v", content, err)
	}
	if records := readReviewHistory(dir); len(records) != 1 || records[0].Review.Findings[0].Key != finding.Key {
		t.Fatalf("records %+v", records)
	}
	old := strings.Replace(strings.Replace(string(content), `"schema_version":2`, `"schema_version":1`, 1), `"key":"F-0123456789ab",`, "", 1)
	if err := fileauthority.ReplaceProtectedFile(t.Context(), path, []byte(old), maxReviewRecordBytes, nil); err != nil {
		t.Fatal(err)
	}
	if records := readReviewHistory(dir); len(records) != 1 || records[0].Review.Findings[0].Key != "" || records[0].Review.Findings[0].Identity != "identity" {
		t.Fatalf("a version 1 record: %+v", records)
	}
	newer := strings.Replace(string(content), `"schema_version":2`, `"schema_version":3`, 1)
	if err := fileauthority.ReplaceProtectedFile(t.Context(), path, []byte(newer), maxReviewRecordBytes, nil); err != nil {
		t.Fatal(err)
	}
	if records := readReviewHistory(dir); len(records) != 0 {
		t.Fatalf("a newer record was read: %+v", records)
	}
}

// Tracked lines follow the head: moved by lines added above them, to their
// replacement when edited, and to none when deleted.
func TestMapTrackedLines(t *testing.T) {
	base := "one\ntwo\nthree\nfour\nfive\n"
	for _, test := range []struct {
		name, head         string
		start, end         uint32
		wantStart, wantEnd uint32
		touched, ok        bool
	}{
		{"lines added above", "zero\none\ntwo\nthree\nfour\nfive\n", 2, 3, 3, 4, false, true},
		{"one line edited", "one\nTWO\nthree\nfour\nfive\n", 2, 3, 2, 3, true, true},
		{"lines below an edit", "one\nTWO\nthree\nfour\nfive\n", 4, 5, 4, 5, false, true},
		{"lines deleted", "one\nfour\nfive\n", 2, 3, 0, 0, true, true},
		{"past the end of the file", "one\ntwo\n", 6, 6, 0, 0, false, false},
	} {
		patch, err := evidence.GenerateUnifiedFileDiff("f.go", []byte(base), []byte(test.head))
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		_, lines, err := evidence.ParseUnifiedFileDiff("f.go", []byte(base), []byte(test.head), patch)
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		start, end, touched, ok := mapTrackedLines(lines, test.start, test.end)
		if start != test.wantStart || end != test.wantEnd || touched != test.touched || ok != test.ok {
			t.Errorf("%s: %d-%d touched %v %v, want %d-%d touched %v %v", test.name, start, end, touched, ok, test.wantStart, test.wantEnd, test.touched, test.ok)
		}
	}
}

func TestStateHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"state", "extra"}, &stdout, &stderr); code != 2 || !strings.HasPrefix(stderr.String(), "usage: yu state\n") {
		t.Fatalf("exit=%d %q", code, stderr.String())
	}
}
