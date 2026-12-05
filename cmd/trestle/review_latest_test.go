package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/spending"
)

// Every repository below is a temporary Git checkout made with git itself;
// every model request goes to the offline remote fixture, and every key is
// the synthetic canary remoteTestKey.

// latestChangeCheckout is a real history: main holds the base files, and the
// checked-out branch review changes a.go on top of it, the change the remote
// fixture expects.
func latestChangeCheckout(t *testing.T) string {
	t.Helper()
	checkout := t.TempDir()
	checkoutGit(t, checkout, "init", "-q", "-b", "main")
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(checkout, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.go", "package p\nfunc Changed(x int) int { if x == 0 { return 0 }; return 10 / x }\n// "+localModelSecret+"\n")
	write("caller.go", "package p\nfunc Consume() int { return Changed(0) }\n")
	checkoutGit(t, checkout, "add", "a.go", "caller.go")
	checkoutGit(t, checkout, "commit", "-q", "-m", "base")
	checkoutGit(t, checkout, "update-ref", "refs/heads/base", "HEAD")
	checkoutGit(t, checkout, "checkout", "-q", "-b", "review")
	write("a.go", "package p\nfunc Changed(x int) int { return 10 / x }\n// "+localModelSecret+"\n")
	checkoutGit(t, checkout, "commit", "-q", "-am", "change")
	return checkout
}

// latestChangeSetup saves a ready Ollama Cloud setup for the checkout in the
// folder trestle init proposes, under a private HOME, and returns the folder.
// latestChangeSetup saves the setup for the single general review, which
// these tests cover; latestChangeSetupWith keeps trestle init's default
// (specialists on) unless extra flags choose.
func latestChangeSetup(t *testing.T, checkout string) string {
	t.Helper()
	return latestChangeSetupWith(t, checkout, "--specialists", "none")
}

// latestChangeSetupWith is latestChangeSetup with extra trestle init flags.
func latestChangeSetupWith(t *testing.T, checkout string, extra ...string) string {
	t.Helper()
	keyStoreForTest(t)
	clearSessionKeys(t)
	spendingTestStore(t)
	remoteScannerInstalled(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OPEN_TRESTLE_PROVIDER_REMOTE_TEST", remoteTestKey)
	args := []string{"--no-input", "--provider", "ollama-cloud", "--generation-model", "gemma4:31b", "--verification-model", "qwen3.5:397b", "--context-tokens", "128000", "--output-tokens", "8192", "--input-micro-usd-per-million-tokens", "0", "--output-micro-usd-per-million-tokens", "0", "--max-cost-micro-usd", "0", "--credential-env", "OPEN_TRESTLE_PROVIDER_REMOTE_TEST", "--declare-remote-route"}
	setup := runInitScriptAsIs(t, checkout, append(args, extra...))
	if setup.code != initExitDone {
		t.Fatalf("setup: exit=%d\n%s\n%s", setup.code, setup.stdout, setup.stderr)
	}
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	dir := defaultSetupDirectory(resolved)
	if !setupExists(dir) {
		t.Fatalf("no setup in the default folder %s", dir)
	}
	return dir
}

func latestFixtureTransport(t *testing.T) *remoteModelTransport {
	t.Helper()
	transport := &remoteModelTransport{t: t, target: "https://ollama.com/v1/chat/completions", models: map[string]string{"gemma4:31b": "", "qwen3.5:397b": ""}}
	remoteModelClient(t, transport)
	return transport
}

func runReviewCommand(t *testing.T, checkout string, args ...string) (int, string, string) {
	t.Helper()
	t.Chdir(checkout)
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"review"}, args...), &stdout, &stderr)
	if strings.Contains(stdout.String()+stderr.String(), remoteTestKey) {
		t.Fatal("trestle review printed the key")
	}
	return code, stdout.String(), stderr.String()
}

func gitObjects(t *testing.T, checkout string) []string {
	t.Helper()
	names := []string{}
	_ = filepath.WalkDir(filepath.Join(checkout, ".git", "objects"), func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			names = append(names, path)
		}
		return nil
	})
	sort.Strings(names)
	return names
}

// After setup, a new commit on the branch is reviewed by `trestle review`
// alone: HEAD against its merge base with main, never the pair saved at
// setup time, with the setup's routes, policy, labels and egress.
func TestReviewWithoutAPathReviewsTheLatestChange(t *testing.T) {
	fixture, err := filepath.Abs(filepath.Join("testdata", "local-review", "fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	checkout := latestChangeCheckout(t)
	dir := latestChangeSetup(t, checkout)
	manifest := stringMustRead(t, filepath.Join(dir, "bootstrap.json"))
	savedHead := checkoutGit(t, checkout, "rev-parse", "HEAD")
	base := checkoutGit(t, checkout, "rev-parse", "main")
	if err := os.WriteFile(filepath.Join(checkout, "b.go"), []byte("package p\nfunc Later() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checkoutGit(t, checkout, "add", "b.go")
	checkoutGit(t, checkout, "commit", "-q", "-m", "later")
	head := checkoutGit(t, checkout, "rev-parse", "HEAD")
	transport := latestFixtureTransport(t)
	code, stdout, stderr := runReviewCommand(t, checkout)
	if code != 4 || len(transport.requests) != 2 || !strings.HasPrefix(stdout, "status: findings\n") {
		t.Fatalf("trestle review: exit=%d requests=%v\nstdout:\n%s\nstderr:\n%s", code, transport.requests, stdout, stderr)
	}
	for _, want := range []string{"Open Trestle · review the latest change", "Reviewing: the commits on review since its merge base with main", "Chosen because HEAD has commits since its merge base with main. Others: --last-commit, --base A --head B", "Base: " + initShort(base) + " (merge base with main)", "Head: HEAD (" + initShort(head) + ")", "Changes: 2 commits", "A review sends the selected source to Ollama Cloud (https://ollama.com/v1).", "Review finished: 1 confirmed finding."} {
		if !initHas(stderr, want) {
			t.Fatalf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	if initHas(stderr, "uncommitted") {
		t.Fatal("a clean checkout was said to have uncommitted changes")
	}
	review, ok := readLastReview(dir)
	if !ok || review.Head != head || review.Base != base || review.Status != "findings" || review.Findings != 1 {
		t.Fatalf("last review %+v %v; want head %s (the setup saved %s)", review, ok, head, savedHead)
	}
	if records := readReviewHistory(dir); len(records) != 1 || records[0].Review.Kind != reviewKindBranch {
		t.Fatalf("history %+v, want one branch review", records)
	}
	if stringMustRead(t, filepath.Join(dir, "bootstrap.json")) != manifest {
		t.Fatal("trestle review changed the saved setup")
	}
	// Flags pass through: one JSON document on stdout, lines on stderr.
	code, stdout, _ = runReviewCommand(t, checkout, "--format", "json", "--timeout", "9m")
	var result map[string]any
	if code != 4 || json.Unmarshal([]byte(stdout), &result) != nil || result["status"] != "findings" {
		t.Fatalf("--format json: exit=%d %s", code, stdout)
	}
	// The fixture form keeps working, unchanged, inside a configured repository.
	if code, stdout, stderr := runReviewCommand(t, checkout, fixture); code != 0 || !strings.HasPrefix(stdout, "status: verified\n") || stderr != "" {
		t.Fatalf("trestle review <fixture>: exit=%d %s %s", code, stdout, stderr)
	}
}

// Uncommitted work is named with the flag that reviews it, not included, and
// nothing is written into the repository.
func TestReviewSaysUncommittedChangesAreNotIncludedAndWritesNothing(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	if err := os.WriteFile(filepath.Join(checkout, "caller.go"), []byte("package p\nfunc Consume() int { return Changed(1) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := gitObjects(t, checkout)
	status := checkoutGit(t, checkout, "status", "--porcelain")
	latestFixtureTransport(t)
	code, _, stderr := runReviewCommand(t, checkout)
	if code != 4 || !initHas(stderr, "You also have uncommitted changes; add --uncommitted to review them.") || initHas(stderr, "commit them first") {
		t.Fatalf("exit=%d\n%s", code, stderr)
	}
	if after := gitObjects(t, checkout); !slices.Equal(before, after) {
		t.Fatal("trestle review wrote objects into the repository")
	}
	if checkoutGit(t, checkout, "status", "--porcelain") != status {
		t.Fatal("trestle review changed the working tree")
	}
}

func TestReviewExplainsWhatIsMissingBeforeSendingAnything(t *testing.T) {
	t.Run("no setup", func(t *testing.T) {
		checkout := latestChangeCheckout(t)
		t.Setenv("HOME", t.TempDir())
		code, stdout, stderr := runReviewCommand(t, checkout)
		if code != 3 || stdout != "" || !strings.Contains(stderr, "no Open Trestle setup yet") || !strings.Contains(stderr, "Nothing was sent.\n  -> trestle init\n") {
			t.Fatalf("exit=%d\n%s", code, stderr)
		}
	})
	t.Run("not a repository", func(t *testing.T) {
		code, _, stderr := runReviewCommand(t, t.TempDir())
		if code != 2 || !strings.Contains(stderr, "not inside a Git checkout") || !strings.Contains(stderr, "trestle review <path>") {
			t.Fatalf("exit=%d\n%s", code, stderr)
		}
	})
	t.Run("root commit", func(t *testing.T) {
		checkout := latestChangeCheckout(t)
		latestChangeSetup(t, checkout)
		transport := latestFixtureTransport(t)
		checkoutGit(t, checkout, "checkout", "-q", "main")
		code, stdout, stderr := runReviewCommand(t, checkout)
		if code != 3 || stdout != "" || len(transport.requests) != 0 || !initHas(stderr, "is the first commit in this repository, so there is no earlier commit to compare it with. Nothing was sent.") {
			t.Fatalf("exit=%d requests=%v\n%s", code, transport.requests, stderr)
		}
	})
	t.Run("no key", func(t *testing.T) {
		checkout := latestChangeCheckout(t)
		latestChangeSetup(t, checkout)
		transport := latestFixtureTransport(t)
		t.Setenv("OPEN_TRESTLE_PROVIDER_REMOTE_TEST", "")
		code, stdout, stderr := runReviewCommand(t, checkout)
		if code != 3 || stdout != "" || len(transport.requests) != 0 || !initHas(stderr, "No API key for OPEN_TRESTLE_PROVIDER_REMOTE_TEST") || !strings.Contains(stderr, "    trestle keys set OPEN_TRESTLE_PROVIDER_REMOTE_TEST\n") {
			t.Fatalf("exit=%d requests=%v\n%s", code, transport.requests, stderr)
		}
	})
	t.Run("bad flags", func(t *testing.T) {
		checkout := latestChangeCheckout(t)
		latestChangeSetup(t, checkout)
		for _, args := range [][]string{{"--format", "xml"}, {"--format", "json", "--format", "text"}, {"--profile", "nonexistent_profile"}, {"--timeout", "2h"}, {"extra", "args"}} {
			code, stdout, _ := runReviewCommand(t, checkout, args...)
			if code != 2 || stdout != "" {
				t.Fatalf("%v: exit=%d %s", args, code, stdout)
			}
		}
	})
}

// Re-running trestle init offers the latest change first and reviews it;
// the pair saved at setup time is never offered or run.
func TestInitRerunOffersAndReviewsTheLatestChange(t *testing.T) {
	checkout := latestChangeCheckout(t)
	dir := latestChangeSetup(t, checkout)
	if err := os.WriteFile(filepath.Join(checkout, "b.go"), []byte("package p\nfunc Later() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checkoutGit(t, checkout, "add", "b.go")
	checkoutGit(t, checkout, "commit", "-q", "-m", "later")
	head := checkoutGit(t, checkout, "rev-parse", "HEAD")
	transport := latestFixtureTransport(t)
	again := runInitScript(t, checkout, nil, "1")
	if again.code != initExitDone || len(transport.requests) != 2 {
		t.Fatalf("rerun: exit=%d requests=%v\n%s\n%s", again.code, transport.requests, again.stdout, again.stderr)
	}
	initAssertOutput(t, again, "1) Review the latest change (sends it to Ollama Cloud)", "2) Re-run the setup checks", "3) Change a setting", "4) Quit without changes", "Review the latest change", "Head: HEAD ("+initShort(head)+")", "Review finished")
	if review, ok := readLastReview(dir); !ok || review.Head != head {
		t.Fatalf("init reviewed %+v, want head %s", review, head)
	}
	next := stringMustRead(t, filepath.Join(dir, "NEXT-STEPS.txt"))
	if !strings.Contains(next, "    trestle review\n") || strings.Contains(next, "--head") {
		t.Fatalf("NEXT-STEPS.txt offers a pinned pair:\n%s", next)
	}
}

// The default base is the merge base with the default branch as this
// repository has it or as origin has it, whichever is newer.
func TestLatestChangeBaseUsesTheNewerOfTheLocalAndOriginDefaultBranch(t *testing.T) {
	ctx := t.Context()
	repo := t.TempDir()
	checkoutGit(t, repo, "init", "-q", "-b", "main")
	checkoutGit(t, repo, "commit", "-q", "--allow-empty", "-m", "old main")
	old := checkoutGit(t, repo, "rev-parse", "HEAD")
	checkoutGit(t, repo, "commit", "-q", "--allow-empty", "-m", "upstream work")
	upstream := checkoutGit(t, repo, "rev-parse", "HEAD")
	checkoutGit(t, repo, "update-ref", "refs/remotes/origin/main", upstream)
	checkoutGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	// The local main is behind origin; the feature was rebased onto origin.
	checkoutGit(t, repo, "update-ref", "refs/heads/main", old)
	checkoutGit(t, repo, "checkout", "-q", "-b", "feature", upstream)
	checkoutGit(t, repo, "commit", "-q", "--allow-empty", "-m", "my change")
	if base, label := initDefaultMergeBase(ctx, repo, "HEAD"); base != upstream || label != "merge base with main" {
		t.Fatalf("a stale local main pulled upstream commits into the review: %s %q (want %s, not %s)", base, label, upstream, old)
	}
	// Unpushed commits on main itself are reviewed against origin/main.
	checkoutGit(t, repo, "checkout", "-q", "main")
	checkoutGit(t, repo, "reset", "-q", "--hard", upstream)
	checkoutGit(t, repo, "commit", "-q", "--allow-empty", "-m", "unpushed")
	if base, _ := initDefaultMergeBase(ctx, repo, "HEAD"); base != upstream {
		t.Fatalf("unpushed work on main: base %s, want origin/main %s", base, upstream)
	}
	// Only a remote-tracking default branch: it is still found.
	checkoutGit(t, repo, "checkout", "-q", "feature")
	checkoutGit(t, repo, "branch", "-q", "-D", "main")
	if base, label := initDefaultMergeBase(ctx, repo, "HEAD"); base != upstream || label != "merge base with main" {
		t.Fatalf("origin/main alone: %s %q", base, label)
	}
}

// With --head and no --base, the default base is the merge base of the
// selected head with the default branch, whatever is checked out.
func TestDefaultBaseFollowsTheSelectedHead(t *testing.T) {
	ctx := t.Context()
	repo := t.TempDir()
	checkoutGit(t, repo, "init", "-q", "-b", "main")
	checkoutGit(t, repo, "commit", "-q", "--allow-empty", "-m", "fork point")
	fork := checkoutGit(t, repo, "rev-parse", "HEAD")
	checkoutGit(t, repo, "checkout", "-q", "-b", "feature")
	checkoutGit(t, repo, "commit", "-q", "--allow-empty", "-m", "feature work")
	checkoutGit(t, repo, "checkout", "-q", "main")
	checkoutGit(t, repo, "commit", "-q", "--allow-empty", "-m", "main moved")
	main := checkoutGit(t, repo, "rev-parse", "HEAD")
	choice, code, problem := latestChange(ctx, latestReviewPrinter(ctx, io.Discard, repo), latestReviewOptions{head: "feature"})
	if code != 0 || choice.base != fork || choice.label != "merge base with main" || choice.head != "refs/heads/feature" || choice.kind != reviewKindBranch || choice.reason != "" {
		t.Fatalf("review --head feature: %+v (exit %d, %s), want base %s, not main %s", choice, code, problem, fork, main)
	}
	// On the default branch with unpushed commits, origin's copy is the base
	// when that branch is selected by name too.
	checkoutGit(t, repo, "update-ref", "refs/remotes/origin/main", fork)
	checkoutGit(t, repo, "checkout", "-q", "feature")
	if base, _ := initDefaultMergeBase(ctx, repo, "refs/heads/main"); base != fork {
		t.Fatalf("--head main from feature: base %s, want origin/main %s", base, fork)
	}
}

// A setup outlives the commits it was made with: after the setup-time head is
// rewritten and garbage-collected, re-running trestle init still checks the
// setup and reviews the latest change.
func TestInitRerunWorksAfterTheSetupTimeCommitsAreGone(t *testing.T) {
	checkout := latestChangeCheckout(t)
	dir := latestChangeSetup(t, checkout)
	pinned := checkoutGit(t, checkout, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(checkout, "b.go"), []byte("package p\nfunc Later() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checkoutGit(t, checkout, "add", "b.go")
	checkoutGit(t, checkout, "commit", "-q", "--amend", "-m", "change, amended")
	checkoutGit(t, checkout, "reflog", "expire", "--expire=now", "--all")
	checkoutGit(t, checkout, "gc", "-q", "--prune=now")
	if _, _, err := initGit(t.Context(), checkout, "cat-file", "-e", pinned); err == nil {
		t.Fatalf("the setup-time head %s is still stored", pinned)
	}
	checks := runInitScript(t, checkout, nil, "2")
	if checks.code != initExitDone || !initHas(checks.stdout, "Review the latest change any time with: trestle review") {
		t.Fatalf("checks after the pinned commits are gone: exit=%d\n%s\n%s", checks.code, checks.stdout, checks.stderr)
	}
	transport := latestFixtureTransport(t)
	reviewed := runInitScript(t, checkout, nil, "1")
	head := checkoutGit(t, checkout, "rev-parse", "HEAD")
	if reviewed.code != initExitDone || len(transport.requests) != 2 {
		t.Fatalf("review after the pinned commits are gone: exit=%d requests=%v\n%s\n%s", reviewed.code, transport.requests, reviewed.stdout, reviewed.stderr)
	}
	if review, ok := readLastReview(dir); !ok || review.Head != head {
		t.Fatalf("last review %+v, want head %s", review, head)
	}
}

// A setup saved with --directory under ~/.local/state/open-trestle is found by
// trestle review, the home screen and trestle init without the flag; a setup
// for another checkout in the same parent is never picked.
func TestReviewFindsASetupSavedUnderAnotherFolderName(t *testing.T) {
	checkout := latestChangeCheckout(t)
	dir := latestChangeSetup(t, checkout)
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	renamed := filepath.Join(filepath.Dir(dir), "my-custom-setup")
	if err := os.Rename(dir, renamed); err != nil {
		t.Fatal(err)
	}
	// The saved commands name the old folder; re-run setup into the custom folder instead.
	if err := os.RemoveAll(renamed); err != nil {
		t.Fatal(err)
	}
	args := []string{"--no-input", "--directory", renamed, "--provider", "ollama-cloud", "--generation-model", "gemma4:31b", "--verification-model", "qwen3.5:397b", "--context-tokens", "128000", "--output-tokens", "8192", "--input-micro-usd-per-million-tokens", "0", "--output-micro-usd-per-million-tokens", "0", "--max-cost-micro-usd", "0", "--credential-env", "OPEN_TRESTLE_PROVIDER_REMOTE_TEST", "--declare-remote-route"}
	if setup := runInitScript(t, checkout, args); setup.code != initExitDone {
		t.Fatalf("setup: exit=%d\n%s\n%s", setup.code, setup.stdout, setup.stderr)
	}
	if setupExists(defaultSetupDirectory(resolved)) {
		t.Fatal("the default folder should be empty for this test")
	}
	if got := discoverSetupDirectory(t.Context(), resolved); got != renamed {
		t.Fatalf("discovered %q, want %q", got, renamed)
	}
	// A setup for a different checkout in the same parent folder is ignored.
	other := latestChangeCheckout(t)
	otherDir := filepath.Join(filepath.Dir(renamed), "zz-other-repository")
	otherArgs := append([]string{}, args...)
	otherArgs[2] = otherDir
	if setup := runInitScript(t, other, otherArgs); setup.code != initExitDone {
		t.Fatalf("other setup: exit=%d\n%s\n%s", setup.code, setup.stdout, setup.stderr)
	}
	if got := discoverSetupDirectory(t.Context(), resolved); got != renamed {
		t.Fatalf("after another repository's setup, discovered %q, want %q", got, renamed)
	}
	if err := os.WriteFile(filepath.Join(checkout, "c.go"), []byte("package p\nfunc Again() int { return 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checkoutGit(t, checkout, "add", "c.go")
	checkoutGit(t, checkout, "commit", "-q", "-m", "again")
	transport := latestFixtureTransport(t)
	code, stdout, stderr := runReviewCommand(t, checkout)
	if code != 4 || len(transport.requests) != 2 || !strings.HasPrefix(stdout, "status: findings\n") || initHas(stderr, "no Open Trestle setup yet") {
		t.Fatalf("trestle review with a renamed setup folder: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if _, ok := readLastReview(renamed); !ok {
		t.Fatal("the review was not recorded in the discovered setup folder")
	}
}

// stdinClosingTransport closes the review's standard input when the first
// model request arrives and holds that request until the review is canceled.
type stdinClosingTransport struct{ close func() error }

func (s stdinClosingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	_ = s.close()
	<-request.Context().Done()
	return nil, request.Context().Err()
}

// With --stop-on-stdin-close, end of standard input cancels the review the
// way Ctrl-C does: the canceled result, the last review and the usage ledger
// entry are still written.
func TestReviewStopsWhenStandardInputCloses(t *testing.T) {
	checkout := latestChangeCheckout(t)
	dir := latestChangeSetup(t, checkout)
	input, closer := io.Pipe()
	previous := reviewChecksInput
	reviewChecksInput = input
	t.Cleanup(func() { reviewChecksInput = previous })
	localReviewModelHTTPClient = &http.Client{Transport: stdinClosingTransport{close: closer.Close}}
	localReviewModelHTTPClientIdentity = localModelDigest([]byte("stdin closing fixture transport"))
	t.Cleanup(func() { localReviewModelHTTPClient, localReviewModelHTTPClientIdentity = nil, "" })
	code, stdout, stderr := runReviewCommand(t, checkout, "--format", "json", "--stop-on-stdin-close")
	var result map[string]any
	if code != 3 || json.Unmarshal([]byte(stdout), &result) != nil || result["status"] != "canceled" {
		t.Fatalf("exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !initHas(stderr, "The review was stopped before it finished.") {
		t.Fatalf("stderr lacks the canceled line:\n%s", stderr)
	}
	if review, ok := readLastReview(dir); !ok || review.Status != "canceled" {
		t.Fatalf("last review %+v %v", review, ok)
	}
	store, err := spending.NewStore(filepath.Join(os.Getenv("XDG_STATE_HOME"), "open-trestle", "usage"))
	if err != nil {
		t.Fatal(err)
	}
	if entries := spendingMonthEntries(t, store); len(entries) != 1 || entries[0].RequestsSent == 0 {
		t.Fatalf("ledger entries %+v, want the canceled review", entries)
	}
}

// kindRepository is an empty repository whose first branch is named branch.
func kindRepository(t *testing.T, branch string) string {
	t.Helper()
	repo := t.TempDir()
	checkoutGit(t, repo, "init", "-q", "-b", branch)
	return repo
}

// kindCommit makes an empty commit and returns its ID.
func kindCommit(t *testing.T, repo, message string) string {
	t.Helper()
	checkoutGit(t, repo, "commit", "-q", "--allow-empty", "-m", message)
	return checkoutGit(t, repo, "rev-parse", "HEAD")
}

// Each kind of review on its own repository: the base it compares with, the
// kind and the reason given when no flag chose it.
func TestLatestChangeChoosesTheKindOfReview(t *testing.T) {
	const (
		since   = "Chosen because HEAD has commits since its merge base with main."
		noneNew = "Chosen because HEAD has no commits since its merge base with main."
		noMain  = "Chosen because there is no main or master branch to compare with."
	)
	for name, test := range map[string]struct {
		// prepare builds the repository and returns it with the base the
		// review must compare with.
		prepare func(t *testing.T) (repo, base string)
		options latestReviewOptions
		kind    string
		reason  string
		code    int
		problem string
	}{
		"feature branch": {
			prepare: func(t *testing.T) (string, string) {
				repo := kindRepository(t, "main")
				fork := kindCommit(t, repo, "fork point")
				checkoutGit(t, repo, "checkout", "-q", "-b", "feature")
				kindCommit(t, repo, "one")
				kindCommit(t, repo, "two")
				return repo, fork
			},
			kind:   reviewKindBranch,
			reason: since,
		},
		"tip of main without origin": {
			prepare: func(t *testing.T) (string, string) {
				repo := kindRepository(t, "main")
				first := kindCommit(t, repo, "first")
				kindCommit(t, repo, "second")
				return repo, first
			},
			kind:   reviewKindLastCommit,
			reason: noneNew,
		},
		"main ahead of origin": {
			prepare: func(t *testing.T) (string, string) {
				repo := kindRepository(t, "main")
				pushed := kindCommit(t, repo, "pushed")
				checkoutGit(t, repo, "update-ref", "refs/remotes/origin/main", pushed)
				kindCommit(t, repo, "not pushed")
				return repo, pushed
			},
			kind:   reviewKindBranch,
			reason: since,
		},
		"no main or master": {
			prepare: func(t *testing.T) (string, string) {
				repo := kindRepository(t, "trunk")
				first := kindCommit(t, repo, "first")
				kindCommit(t, repo, "second")
				return repo, first
			},
			kind:   reviewKindLastCommit,
			reason: noMain,
		},
		"detached HEAD": {
			prepare: func(t *testing.T) (string, string) {
				repo := kindRepository(t, "main")
				fork := kindCommit(t, repo, "fork point")
				checkoutGit(t, repo, "checkout", "-q", "-b", "feature")
				kindCommit(t, repo, "work")
				checkoutGit(t, repo, "checkout", "-q", "--detach", "feature")
				return repo, fork
			},
			kind:   reviewKindBranch,
			reason: since,
		},
		"root commit only": {
			prepare: func(t *testing.T) (string, string) {
				repo := kindRepository(t, "main")
				kindCommit(t, repo, "only")
				return repo, ""
			},
			code:    3,
			problem: "is the first commit in this repository, so there is no earlier commit to compare it with",
		},
		"last commit of a merge uses the first parent": {
			prepare: func(t *testing.T) (string, string) {
				repo := kindRepository(t, "main")
				kindCommit(t, repo, "start")
				checkoutGit(t, repo, "checkout", "-q", "-b", "side")
				kindCommit(t, repo, "side work")
				checkoutGit(t, repo, "checkout", "-q", "main")
				first := kindCommit(t, repo, "main work")
				checkoutGit(t, repo, "merge", "-q", "--no-ff", "-m", "merge side", "side")
				return repo, first
			},
			options: latestReviewOptions{lastCommit: true},
			kind:    reviewKindLastCommit,
		},
		"two commits given": {
			prepare: func(t *testing.T) (string, string) {
				repo := kindRepository(t, "main")
				start := kindCommit(t, repo, "start")
				checkoutGit(t, repo, "update-ref", "refs/heads/start", start)
				kindCommit(t, repo, "one")
				kindCommit(t, repo, "two")
				return repo, start
			},
			options: latestReviewOptions{base: "start"},
			kind:    reviewKindCommits,
		},
		"--branch at the tip of main": {
			prepare: func(t *testing.T) (string, string) {
				repo := kindRepository(t, "main")
				kindCommit(t, repo, "first")
				kindCommit(t, repo, "second")
				return repo, ""
			},
			options: latestReviewOptions{branch: true},
			code:    3,
			problem: "has no commits since its merge base with main, so the branch has no change of its own. Nothing was sent. Run trestle review --last-commit",
		},
		"--branch without main or master": {
			prepare: func(t *testing.T) (string, string) {
				repo := kindRepository(t, "trunk")
				kindCommit(t, repo, "first")
				kindCommit(t, repo, "second")
				return repo, ""
			},
			options: latestReviewOptions{branch: true},
			code:    3,
			problem: "no main or master branch was found here",
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			repo, base := test.prepare(t)
			choice, code, problem := latestChange(ctx, latestReviewPrinter(ctx, io.Discard, repo), test.options)
			if code != test.code || !strings.Contains(problem, test.problem) || test.problem == "" && problem != "" {
				t.Fatalf("exit %d, problem %q; want exit %d with %q", code, problem, test.code, test.problem)
			}
			if strings.Contains(strings.ToLower(problem), "nothing to review") {
				t.Fatalf("problem %q says nothing to review", problem)
			}
			if choice.kind != test.kind || choice.reason != test.reason || choice.source.base != base {
				t.Fatalf("kind %q, reason %q, base %s; want %q, %q, %s", choice.kind, choice.reason, choice.source.base, test.kind, test.reason, base)
			}
		})
	}
}

// The kind is printed before the review; an automatic choice adds its reason
// and the flags that pick another.
func TestReviewKindIsPrintedWithTheReason(t *testing.T) {
	ctx := t.Context()
	repo := kindRepository(t, "main")
	kindCommit(t, repo, "fork point")
	checkoutGit(t, repo, "checkout", "-q", "-b", "feature/login")
	kindCommit(t, repo, "work")
	for name, test := range map[string]struct {
		options latestReviewOptions
		want    []string
		absent  string
	}{
		"automatic branch": {
			want: []string{"Reviewing: the commits on feature/login since its merge base with main", "Chosen because HEAD has commits since its merge base with main. Others: --last-commit, --base A --head B"},
		},
		"last commit": {
			options: latestReviewOptions{lastCommit: true},
			want:    []string{"Reviewing: the last commit, HEAD against its first parent"},
			absent:  "Chosen because",
		},
		"two commits": {
			options: latestReviewOptions{base: "main"},
			want:    []string{"Reviewing: exactly the two commits below"},
			absent:  "Chosen because",
		},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			printer := latestReviewPrinter(ctx, &out, repo)
			choice, code, problem := latestChange(ctx, printer, test.options)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, problem)
			}
			printer.sayReviewKind(choice)
			for _, want := range test.want {
				if !initHas(out.String(), want) {
					t.Fatalf("output lacks %q:\n%s", want, out.String())
				}
			}
			if test.absent != "" && strings.Contains(out.String(), test.absent) {
				t.Fatalf("a kind chosen by a flag printed a reason:\n%s", out.String())
			}
		})
	}
	// The other automatic choice names --branch among the others.
	checkoutGit(t, repo, "checkout", "-q", "main")
	kindCommit(t, repo, "second on main")
	var out bytes.Buffer
	printer := latestReviewPrinter(ctx, &out, repo)
	choice, code, problem := latestChange(ctx, printer, latestReviewOptions{})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, problem)
	}
	printer.sayReviewKind(choice)
	if !initHas(out.String(), "Chosen because HEAD has no commits since its merge base with main. Others: --branch, --base A --head B") {
		t.Fatalf("output lacks the last-commit reason:\n%s", out.String())
	}
}

// --branch, --last-commit, --base, --uncommitted and --staged exclude each
// other, and --head pairs with none of --last-commit, --uncommitted and
// --staged.
func TestReviewKindFlagsAreExclusive(t *testing.T) {
	const one = "trestle review: give one of --branch, --last-commit, --base, --uncommitted or --staged, not more."
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"--branch", "--last-commit"}, one},
		{[]string{"--branch", "--base", "main"}, one},
		{[]string{"--last-commit", "--base", "main"}, one},
		{[]string{"--branch", "--last-commit", "--base", "main"}, one},
		{[]string{"--uncommitted", "--staged"}, one},
		{[]string{"--uncommitted", "--branch"}, one},
		{[]string{"--uncommitted", "--last-commit"}, one},
		{[]string{"--staged", "--base", "main"}, one},
		{[]string{"--last-commit", "--head", "feature"}, "trestle review: --last-commit reviews HEAD, so it cannot be combined with --head."},
		{[]string{"--uncommitted", "--head", "feature"}, "trestle review: --uncommitted reviews your changes against HEAD, so it cannot be combined with --head."},
		{[]string{"--staged", "--head", "feature"}, "trestle review: --staged reviews your changes against HEAD, so it cannot be combined with --head."},
		{[]string{"--uncommitted"}, ""},
		{[]string{"--staged"}, ""},
		{[]string{"--branch", "--head", "feature"}, ""},
		{[]string{"--base", "main", "--head", "feature"}, ""},
		{[]string{"--head", "feature"}, ""},
		{[]string{"--last-commit"}, ""},
	} {
		var stdout, stderr bytes.Buffer
		_, code, done := parseLatestReviewFlags(test.args, &stdout, &stderr)
		if test.want == "" {
			if code != 0 || done || stderr.Len() != 0 {
				t.Fatalf("%v: exit %d, done %v, %s", test.args, code, done, stderr.String())
			}
			continue
		}
		if code != 2 || !done || stderr.String() != test.want+"\n" {
			t.Fatalf("%v: exit %d, %q; want exit 2 with %q", test.args, code, stderr.String(), test.want)
		}
	}
}

// The saved review command's --base and --head are replaced, and added when
// the saved command has none.
func TestLatestReviewCommandSetsTheCommits(t *testing.T) {
	for name, template := range map[string][]string{
		"saved commits":    {"--checkout", "/repository", "--base", "old-base", "--head", "old-head", "--format", "text"},
		"no saved commits": {"--checkout", "/repository", "--format", "text"},
	} {
		command := strings.Join(latestReviewCommand(template, "new-base", "new-head", latestReviewOptions{}), " ")
		if strings.Contains(command, "old-") || strings.Count(command, "--base new-base") != 1 || strings.Count(command, "--head new-head") != 1 || strings.Count(command, "--base") != 1 || strings.Count(command, "--head") != 1 {
			t.Fatalf("%s: %s", name, command)
		}
	}
}

// trestle init saves the review command without commits. It loads as the
// setup's template, which `local-git model-review` alone does not run, and
// trestle review reviews the latest change with it.
func TestInitSavesTheReviewCommandWithoutCommits(t *testing.T) {
	checkout := latestChangeCheckout(t)
	dir := latestChangeSetup(t, checkout)
	command := savedReviewCommand(t, dir)
	if len(command) < 4 || slices.Contains(command, "--base") || slices.Contains(command, "--head") {
		t.Fatalf("saved review command %v", command)
	}
	if _, _, _, _, err := parseLocalModelReview(command[3:]); err == nil {
		t.Fatal("local-git model-review accepted a command without commits")
	}
	if _, _, err := parseModelReviewTemplate(command[3:]); err != nil {
		t.Fatalf("the saved template does not load: %v", err)
	}
	transport := latestFixtureTransport(t)
	code, stdout, stderr := runReviewCommand(t, checkout)
	if code != 4 || len(transport.requests) != 2 || !strings.HasPrefix(stdout, "status: findings\n") {
		t.Fatalf("trestle review: exit=%d requests=%v\nstdout:\n%s\nstderr:\n%s", code, transport.requests, stdout, stderr)
	}
}

// A setup saved with --base and --head, as earlier versions saved every
// setup, still loads, and trestle review replaces its commits.
func TestReviewUsesASetupSavedWithCommits(t *testing.T) {
	keyStoreForTest(t)
	clearSessionKeys(t)
	spendingTestStore(t)
	remoteScannerInstalled(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OPEN_TRESTLE_PROVIDER_REMOTE_TEST", remoteTestKey)
	args, dir := remoteBootstrapArgs(t, "ollama-cloud")
	checkout := args[slices.Index(args, "--checkout")+1]
	remoteBootstrapInvoke(t, args, 0)
	repo, err := loadRepositorySetup(t.Context(), checkout, dir)
	if err != nil || !slices.Contains(repo.template, "--base") || !slices.Contains(repo.template, "--head") {
		t.Fatalf("setup with commits: %v %v", repo.template, err)
	}
	transport := latestFixtureTransport(t)
	code, stdout, stderr := runReviewCommand(t, checkout, "--directory", dir, "--no-checks")
	if code != 4 || len(transport.requests) != 2 || !strings.HasPrefix(stdout, "status: findings\n") {
		t.Fatalf("trestle review: exit=%d requests=%v\nstdout:\n%s\nstderr:\n%s", code, transport.requests, stdout, stderr)
	}
	if review, ok := readLastReview(dir); !ok || review.Head != checkoutGit(t, checkout, "rev-parse", "HEAD") {
		t.Fatalf("last review %+v", review)
	}
}

// At the tip of the default branch with no origin, `trestle review` reviews
// the last commit instead of stopping, and keeps the kind with the review.
func TestReviewAtTheTipOfTheDefaultBranchReviewsTheLastCommit(t *testing.T) {
	checkout := latestChangeCheckout(t)
	dir := latestChangeSetup(t, checkout)
	checkoutGit(t, checkout, "checkout", "-q", "main")
	checkoutGit(t, checkout, "merge", "-q", "--ff-only", "review")
	transport := latestFixtureTransport(t)
	code, stdout, stderr := runReviewCommand(t, checkout, "--format", "json")
	var result map[string]any
	if code != 4 || len(transport.requests) != 2 || json.Unmarshal([]byte(stdout), &result) != nil || result["status"] != "findings" {
		t.Fatalf("exit=%d requests=%v\nstdout:\n%s\nstderr:\n%s", code, transport.requests, stdout, stderr)
	}
	for _, want := range []string{"Reviewing: the last commit, HEAD against its first parent", "Chosen because HEAD has no commits since its merge base with main. Others: --branch, --base A --head B", "(first parent of HEAD)", "Changes: 1 commit"} {
		if !initHas(stderr, want) {
			t.Fatalf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	if records := readReviewHistory(dir); len(records) != 1 || records[0].Review.Kind != reviewKindLastCommit {
		t.Fatalf("history %+v, want one last_commit review", records)
	}
}
