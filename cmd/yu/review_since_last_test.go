package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/internal/fileauthority"
	"github.com/georgejieh/da-yu/internal/findingtrack"
	"github.com/georgejieh/da-yu/internal/reviewapp"
	"github.com/georgejieh/da-yu/localreview"
	"github.com/georgejieh/da-yu/spending"
)

// sinceLastFixture is a checkout with a setup in dir whose branch review
// finished with one high finding on a.go line 2: the transport that answered
// it, the finding's key and the reviewed head.
type sinceLastFixture struct {
	checkout, dir, key, head string
	transport                *remoteModelTransport
}

func sinceLastCheckout(t *testing.T) sinceLastFixture {
	t.Helper()
	f := sinceLastFixture{checkout: latestChangeCheckout(t)}
	f.dir = latestChangeSetup(t, f.checkout)
	f.transport = latestFixtureTransport(t)
	f.key = branchReviewed(t, f.checkout)
	f.head = checkoutGit(t, f.checkout, "rev-parse", "HEAD")
	return f
}

// branchReviewed runs the first review of the branch, which must record it,
// and returns the key of its finding.
func branchReviewed(t *testing.T, checkout string) string {
	t.Helper()
	code, stdout, stderr := runReviewCommand(t, checkout)
	key := findingKeyLine.FindStringSubmatch(stdout)
	if code != 4 || key == nil {
		t.Fatalf("the branch review: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if entry, ok := findingtrack.Branch(branchReviewsOf(t, checkout), "review"); !ok || entry.Head != checkoutGit(t, checkout, "rev-parse", "HEAD") || !slices.Equal(entry.Open, []string{key[1]}) {
		t.Fatalf("the branch review was not recorded: %+v", entry)
	}
	return key[1]
}

func branchReviewsOf(t *testing.T, checkout string) []findingtrack.BranchReview {
	t.Helper()
	branches, err := readBranchReviews(reviewStateFolderFor(t, checkout))
	if err != nil {
		t.Fatal(err)
	}
	return branches
}

func commitFiles(t *testing.T, checkout string, files map[string]string) {
	t.Helper()
	writeRepoFiles(t, checkout, files)
	checkoutGit(t, checkout, "add", "-A")
	checkoutGit(t, checkout, "commit", "-q", "-m", "more")
}

// sinceLastStarted reports that stderr says a review since the review of
// head runs, of that many commits and with that many open findings carried.
func sinceLastStarted(stderr, head, commits string, carried int) bool {
	return initHas(stderr, "Reviewing: the "+commits+" since your review of "+initShort(head)+" (open findings carried: "+strconv.Itoa(carried)+")") && initHas(stderr, "Base: "+initShort(head)+" (your last review)")
}

// A finding of the last review on lines the commits since left as they were
// is carried as still open, keeps its key and blocks as if found now; the
// history and the branch's record move on to the new head.
func TestReviewSinceTheLastReviewCarriesUntouchedFindings(t *testing.T) {
	f := sinceLastCheckout(t)
	commitFiles(t, f.checkout, map[string]string{"b.go": "package p\nfunc Other() int { return 1 }\n"})
	f.transport.generation, f.transport.otherFiles = "empty", true
	code, stdout, stderr := runReviewCommand(t, f.checkout)
	if code != 4 || !sinceLastStarted(stderr, f.head, "1 commit", 1) || !initHas(stderr, "Chosen because you reviewed this branch at "+initShort(f.head)+" and HEAD descends from it.") {
		t.Fatalf("exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "ci: blocked\n") || !strings.Contains(stdout, "still open since "+initShort(f.head)+": 1\n") || !strings.Contains(stdout, "source: a.go:2-2\nkey: "+f.key+"\n") {
		t.Fatalf("the carried finding:\n%s", stdout)
	}
	head := checkoutGit(t, f.checkout, "rev-parse", "HEAD")
	if entry, ok := findingtrack.Branch(branchReviewsOf(t, f.checkout), "review"); !ok || entry.Head != head || !slices.Equal(entry.Open, []string{f.key}) {
		t.Fatalf("the branch record: %+v", entry)
	}
	records := readReviewHistory(f.dir)
	index := slices.IndexFunc(records, func(record reviewapp.Record) bool { return record.Review.Kind == reviewKindSinceLast })
	if len(records) != 2 || index < 0 || records[index].Review.Since != f.head || len(records[index].Review.Carried) != 1 || records[index].Review.Carried[0].Key != f.key {
		t.Fatalf("history %+v", records)
	}
}

// changedLine is a.go of the fixture with the line of its finding changed.
const changedLine = "package p\nfunc Changed(x int) int { return 20 / x }\n// " + localModelSecret + "\n"

// ledgerEntries are the usage ledger's entries of the test's fixed day.
func ledgerEntries(t *testing.T) []spending.Entry {
	t.Helper()
	store, err := spending.NewStore(filepath.Join(os.Getenv("XDG_STATE_HOME"), "da-yu", "usage"))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := store.Entries(spendingTestNow.Add(-24*time.Hour), spendingTestNow.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// trackedState is the state the review state keeps for a finding key.
func trackedState(t *testing.T, checkout, key string) string {
	t.Helper()
	findings, err := readTrackedFindings(filepath.Join(reviewStateFolderFor(t, checkout), findingsFileName))
	value, ok := findingByKey(findings, key)
	if err != nil || !ok {
		t.Fatalf("finding %s: %v", key, err)
	}
	return value.State
}

// A finding whose lines the commits since changed is sent to the checker
// again, after the review's own requests (its checker request is sent even
// with no candidates), in one verification request of its own with an entry
// of its own in the usage ledger. One it confirms is still
// open at its new lines and counts; one it does not find is no longer found,
// fixed in the store, off the branch's record and no longer blocks, and opens
// again when a later review reports it; one it cannot tell stays not
// rechecked and counts.
func TestReviewSinceTheLastReviewRechecksChangedLines(t *testing.T) {
	for _, test := range []struct {
		name, outcome  string
		code           int
		section, state string
		recheck        string
	}{
		{"confirmed", "verified", 4, "still open since ", findingtrack.StateOpen, "1 still open, 0 no longer found, 0 not rechecked."},
		{"rejected", "rejected", 3, "no longer found: 1\n", findingtrack.StateFixed, "0 still open, 1 no longer found, 0 not rechecked."},
		{"inconclusive", "inconclusive", 4, "not rechecked: 1\n", findingtrack.StateOpen, "0 still open, 0 no longer found, 1 not rechecked."},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := sinceLastCheckout(t)
			commitFiles(t, f.checkout, map[string]string{"a.go": changedLine})
			f.transport.generation, f.transport.verificationOutcomes = "empty", []string{test.outcome}
			sent, entries := len(f.transport.requests), len(ledgerEntries(t))
			code, stdout, stderr := runReviewCommand(t, f.checkout)
			if code != test.code || !strings.Contains(stdout, test.section) || !strings.Contains(stdout, "source: a.go:2-2\nkey: "+f.key+"\n") || !strings.Contains(stdout, "recheck: Rechecked 1 earlier finding whose lines changed: "+test.recheck) {
				t.Fatalf("exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
			if requests := f.transport.requests[sent:]; !slices.Equal(requests, []string{"candidate_generation:gemma4:31b", "candidate_verification:qwen3.5:397b", "candidate_verification:qwen3.5:397b"}) {
				t.Fatalf("requests %v", requests)
			}
			if after := ledgerEntries(t); len(after) != entries+2 || after[len(after)-1].ReviewRunID == after[len(after)-2].ReviewRunID {
				t.Fatalf("the recheck has no ledger entry of its own: %+v", after)
			}
			if state := trackedState(t, f.checkout, f.key); state != test.state {
				t.Fatalf("state %s, want %s", state, test.state)
			}
			if entry, _ := findingtrack.Branch(branchReviewsOf(t, f.checkout), "review"); slices.Contains(entry.Open, f.key) != (test.state == findingtrack.StateOpen) {
				t.Fatalf("the branch record: %+v", entry)
			}
			if test.state != findingtrack.StateFixed {
				return
			}
			f.transport.generation, f.transport.verificationOutcomes = "", nil
			if code, stdout, stderr := runReviewCommand(t, f.checkout, "--branch"); code != 4 || !strings.Contains(stdout, "key: "+f.key+"\n") || trackedState(t, f.checkout, f.key) != findingtrack.StateOpen {
				t.Fatalf("reported again: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
		})
	}
}

// A recheck whose request fails, after the review's own checker request
// succeeded, never fails the review: the finding stays
// not rechecked and counts, and the result says in one line that the recheck
// did not happen and why.
func TestReviewSinceTheLastReviewFinishesWhenTheRecheckFails(t *testing.T) {
	f := sinceLastCheckout(t)
	commitFiles(t, f.checkout, map[string]string{"a.go": changedLine})
	f.transport.generation, f.transport.verificationStatuses = "empty", []int{0, 500}
	code, stdout, stderr := runReviewCommand(t, f.checkout)
	if code != 4 || !strings.Contains(stdout, "status: no_candidates\n") || !strings.Contains(stdout, "run: succeeded\n") || !strings.Contains(stdout, "not rechecked: 1\n") || !strings.Contains(stdout, "recheck: The recheck of 1 earlier finding whose lines changed did not happen: the checker request ") {
		t.Fatalf("exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if entry, ok := findingtrack.Branch(branchReviewsOf(t, f.checkout), "review"); !ok || entry.Head != checkoutGit(t, f.checkout, "rev-parse", "HEAD") || !slices.Equal(entry.Open, []string{f.key}) {
		t.Fatalf("the branch record: %+v", entry)
	}
}

// A key that reaches its spending limit during the review refuses the
// recheck before it is sent; the review, already sent, still finishes and is
// not said to be refused.
func TestReviewSinceTheLastReviewRecheckKeepsToTheSpendingLimit(t *testing.T) {
	f := sinceLastCheckout(t)
	commitFiles(t, f.checkout, map[string]string{"a.go": changedLine})
	store, err := spending.NewStore(filepath.Join(os.Getenv("XDG_STATE_HOME"), "da-yu", "usage"))
	if err != nil {
		t.Fatal(err)
	}
	spendingTestLimit(t, store, 10_000, []int{80})
	f.transport.generation = "empty"
	f.transport.generationHook = func() {
		entry := spending.Entry{RecordedAt: spendingTestNow.Add(-time.Minute), ReviewRunID: "local-elsewhere", RuntimePolicyIdentity: strings.Repeat("ab", 32), Scopes: []spending.Scope{spendingTestScope(t)}, Models: []string{"gemma4:31b"}, RequestsSent: 1, UsageKnown: true, CostMicroUSD: 10_000}
		if err := store.Append(t.Context(), entry); err != nil {
			t.Error(err)
		}
	}
	sent := len(f.transport.requests)
	code, stdout, stderr := runReviewCommand(t, f.checkout)
	if code != 4 || !strings.Contains(stdout, "not rechecked: 1\n") || !strings.Contains(stdout, "recheck: The recheck of 1 earlier finding whose lines changed did not happen: an API key of this setup is at its spending limit, or its limit could not be read.") || !slices.Equal(f.transport.requests[sent:], []string{"candidate_generation:gemma4:31b", "candidate_verification:qwen3.5:397b"}) || strings.Contains(stderr, "this review was not started") {
		t.Fatalf("exit=%d requests=%v\nstdout:\n%s\nstderr:\n%s", code, f.transport.requests[sent:], stdout, stderr)
	}
}

// At most 16 carried findings are rechecked in one review, the most severe
// first and then by key; the rest stay not rechecked and count.
func TestReviewSinceTheLastReviewRechecksAtMostSixteen(t *testing.T) {
	f := sinceLastCheckout(t)
	path := filepath.Join(reviewStateFolderFor(t, f.checkout), findingsFileName)
	findings, err := readTrackedFindings(path)
	original, ok := findingByKey(findings, f.key)
	records := readReviewHistory(f.dir)
	if err != nil || !ok || len(records) != 1 || len(records[0].Review.Findings) != 1 {
		t.Fatalf("the branch review: %v %+v", err, records)
	}
	record, reported := records[0], records[0].Review.Findings[0]
	record.Review.Findings = nil
	var tracked []findingtrack.Tracked
	var keys []string
	for index := range 17 {
		value, finding := original, reported
		value.Key, value.Title = fmt.Sprintf("F-%012x", index+1), fmt.Sprintf("Finding %d", index+1)
		finding.Key, finding.Title, finding.Identity, finding.Rank = value.Key, value.Title, fmt.Sprintf("%s-%d", reported.Identity, index), index+1
		if index == 0 {
			value.Severity, finding.Severity = "low", "low"
		}
		tracked, keys = append(tracked, value), append(keys, value.Key)
		record.Review.Findings = append(record.Review.Findings, finding)
	}
	encoded, err := findingtrack.Encode(tracked, spendingTestNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := fileauthority.ReplaceProtectedFile(t.Context(), path, encoded, findingtrack.MaxBytes, nil); err != nil {
		t.Fatal(err)
	}
	kept, err := json.Marshal(reviewRecordFile{Contract: reviewRecordContract, Version: reviewRecordVersion, Record: record})
	if err != nil {
		t.Fatal(err)
	}
	if err := fileauthority.ReplaceProtectedFile(t.Context(), filepath.Join(f.dir, "reviews", record.ID+".json"), append(kept, '\n'), maxReviewRecordBytes, nil); err != nil {
		t.Fatal(err)
	}
	rewriteBranchReview(t, f.checkout, func(entry *findingtrack.BranchReview) { entry.Open = keys })
	commitFiles(t, f.checkout, map[string]string{"a.go": changedLine})
	f.transport.generation, f.transport.verificationOutcomes, f.transport.payloads = "empty", []string{"verified"}, nil
	code, stdout, stderr := runReviewCommand(t, f.checkout)
	if code != 4 || !strings.Contains(stdout, "recheck: Rechecked 16 of 17 earlier findings whose lines changed: 16 still open, 0 no longer found, 1 not rechecked. At most 16 are rechecked in one review.") || !strings.Contains(stdout, "not rechecked: 1\n") || !strings.Contains(stdout, "carried: low Finding 1\n") {
		t.Fatalf("exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	var packet localModelPacket
	if len(f.transport.payloads) != 3 || json.Unmarshal([]byte(f.transport.payloads[2]), &packet) != nil || packet.Task != "candidate_verification" || len(packet.Candidates) != 16 {
		t.Fatalf("the recheck request: %d requests", len(f.transport.payloads))
	}
}

// A finding whose lines the commits since deleted is sent to the checker at
// its removed lines when the review's source holds them, as it does for a
// deleted file; one the checker no longer finds there is no longer found.
func TestReviewSinceTheLastReviewRechecksDeletedLines(t *testing.T) {
	f := sinceLastCheckout(t)
	checkoutGit(t, f.checkout, "rm", "-q", "a.go")
	commitFiles(t, f.checkout, map[string]string{"b.go": "package p\nfunc Other() int { return 1 }\n"})
	f.transport.generation, f.transport.otherFiles, f.transport.verificationOutcomes = "empty", true, []string{"rejected"}
	code, stdout, stderr := runReviewCommand(t, f.checkout)
	if code != 3 || !strings.Contains(stdout, "no longer found: 1\n") || !strings.Contains(stdout, "source: a.go:2-2\nkey: "+f.key+"\n") || !strings.Contains(stdout, "recheck: Rechecked 1 earlier finding whose lines changed: 0 still open, 1 no longer found, 0 not rechecked.") {
		t.Fatalf("exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if state := trackedState(t, f.checkout, f.key); state != findingtrack.StateFixed {
		t.Fatalf("state %s", state)
	}
}

// A review whose run fails rechecks nothing: a finding whose lines the
// commits since changed stays not rechecked and open in the store.
func TestReviewSinceTheLastReviewThatDidNotFinishRechecksNothing(t *testing.T) {
	f := sinceLastCheckout(t)
	commitFiles(t, f.checkout, map[string]string{"a.go": changedLine})
	f.transport.generation = "malformed"
	sent := len(f.transport.requests)
	code, stdout, stderr := runReviewCommand(t, f.checkout)
	if code != 1 || !strings.Contains(stdout, "status: failed\n") || !strings.Contains(stdout, "not rechecked: 1\n") || strings.Contains(stdout, "recheck: ") || slices.Contains(f.transport.requests[sent:], "candidate_verification:qwen3.5:397b") {
		t.Fatalf("exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if state := trackedState(t, f.checkout, f.key); state != findingtrack.StateOpen {
		t.Fatalf("the finding on changed lines: %s", state)
	}
}

// A carried finding you ignored is listed and kept on the branch's record,
// but never blocks and is not counted among the open findings carried.
func TestReviewSinceTheLastReviewKeepsIgnoredFindingsFromBlocking(t *testing.T) {
	f := sinceLastCheckout(t)
	fakeBriefMasker(t)
	if code, stdout, stderr := runFindingsCommand(t, f.checkout, "ignore", "--reason", "test fixture", f.key); code != 0 {
		t.Fatalf("ignore: exit=%d\n%s%s", code, stdout, stderr)
	}
	f.transport.generation, f.transport.otherFiles = "empty", true
	head := f.head
	for index, policy := range []string{"default", "findings", "strict"} {
		commitFiles(t, f.checkout, map[string]string{"b.go": "package p\nfunc Other() int { return " + strconv.Itoa(index) + " }\n"})
		code, stdout, stderr := runReviewCommand(t, f.checkout, "--since-last", "--exit-code-policy", policy)
		want := map[string]int{"default": 3, "findings": 0, "strict": 0}[policy]
		if code != want || !sinceLastStarted(stderr, head, "1 commit", 0) || !strings.Contains(stdout, "key: "+f.key+"\n") || !strings.Contains(stdout, "state: ignored by you; it never blocks CI\n") {
			t.Fatalf("%s: exit=%d, want %d\nstdout:\n%s\nstderr:\n%s", policy, code, want, stdout, stderr)
		}
		head = checkoutGit(t, f.checkout, "rev-parse", "HEAD")
		if entry, _ := findingtrack.Branch(branchReviewsOf(t, f.checkout), "review"); entry.Head != head || !slices.Equal(entry.Open, []string{f.key}) {
			t.Fatalf("%s: the branch record: %+v", policy, entry)
		}
	}
}

// An open carried finding counts under every exit policy as if found now.
func TestReviewSinceTheLastReviewCountsCarriedFindingsUnderEveryPolicy(t *testing.T) {
	f := sinceLastCheckout(t)
	f.transport.generation, f.transport.otherFiles = "empty", true
	for index, policy := range []string{"default", "findings", "strict", "always-zero"} {
		commitFiles(t, f.checkout, map[string]string{"b.go": "package p\nfunc Other() int { return " + strconv.Itoa(index) + " }\n"})
		code, stdout, stderr := runReviewCommand(t, f.checkout, "--exit-code-policy", policy)
		want := map[string]int{"default": 4, "findings": 4, "strict": 4, "always-zero": 0}[policy]
		if code != want || !strings.Contains(stdout, "still open since ") || !initHas(stderr, "(open findings carried: 1)") {
			t.Fatalf("%s: exit=%d, want %d\nstdout:\n%s\nstderr:\n%s", policy, code, want, stdout, stderr)
		}
	}
}

// Without commits since the last review there is nothing to review: nothing
// is sent and --branch is suggested.
func TestReviewSinceTheLastReviewWithoutNewCommits(t *testing.T) {
	f := sinceLastCheckout(t)
	sent := len(f.transport.requests)
	for _, args := range [][]string{nil, {"--since-last"}} {
		code, stdout, stderr := runReviewCommand(t, f.checkout, args...)
		if code != 3 || stdout != "" || len(f.transport.requests) != sent || !initHas(stderr, "HEAD ("+initShort(f.head)+") has no commits since your last review of it. Nothing was sent. Run yu review --branch to review the whole branch again.") {
			t.Fatalf("%v: exit=%d requests=%d\nstderr:\n%s", args, code, len(f.transport.requests)-sent, stderr)
		}
	}
}

// When anything but the commits changed since the last review, yu
// review reviews the whole branch, and --since-last says why it cannot run.
func TestReviewSinceTheLastReviewFallsBackToTheBranch(t *testing.T) {
	branchReview := "Reviewing: the commits on review since its merge base with main"
	for _, test := range []struct {
		name string
		// change changes the checkout after the branch review.
		change    func(t *testing.T, checkout string)
		args      []string
		automatic string
		reason    string
	}{
		{"rebased", func(t *testing.T, checkout string) {
			checkoutGit(t, checkout, "commit", "-q", "--amend", "-m", "changed")
		}, nil, branchReview, "HEAD does not descend from"},
		{"merge base moved", func(t *testing.T, checkout string) {
			checkoutGit(t, checkout, "checkout", "-q", "main")
			commitFiles(t, checkout, map[string]string{"c.go": "package p\n"})
			checkoutGit(t, checkout, "checkout", "-q", "review")
			checkoutGit(t, checkout, "merge", "-q", "--no-edit", "main")
		}, nil, branchReview, "the merge base with main moved from"},
		{"routes changed", func(t *testing.T, checkout string) {
			commitFiles(t, checkout, map[string]string{"b.go": "package p\n"})
			rewriteBranchReview(t, checkout, func(entry *findingtrack.BranchReview) { entry.RoutesDigest = strings.Repeat("0", 64) })
		}, nil, branchReview, "the setup's routes changed since that review"},
		{"config ignored", func(t *testing.T, checkout string) {
			commitFiles(t, checkout, map[string]string{"b.go": "package p\n"})
		}, []string{"--ignore-config"}, branchReview, "the review config changed since that review"},
		{"no default branch", func(t *testing.T, checkout string) {
			checkoutGit(t, checkout, "branch", "-m", "main", "trunk")
		}, nil, "Reviewing: the last commit", "there is no main or master branch"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := sinceLastCheckout(t)
			test.change(t, f.checkout)
			sent := len(f.transport.requests)
			code, stdout, stderr := runReviewCommand(t, f.checkout, append([]string{"--since-last"}, test.args...)...)
			if code != 3 || stdout != "" || len(f.transport.requests) != sent || !initHas(stderr, "--since-last cannot run: "+test.reason) || !initHas(stderr, "Nothing was sent. Run yu review --branch to review the whole branch.") {
				t.Fatalf("--since-last: exit=%d\nstderr:\n%s", code, stderr)
			}
			code, _, stderr = runReviewCommand(t, f.checkout, test.args...)
			if code != 4 || !initHas(stderr, test.automatic) || initHas(stderr, "your last review") {
				t.Fatalf("automatic: exit=%d\nstderr:\n%s", code, stderr)
			}
		})
	}
}

// A branch review that did not finish is not recorded, so no review since
// it can run.
func TestAnUnfinishedReviewIsNotTheLastReview(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	transport := latestFixtureTransport(t)
	transport.verificationStatus = 500
	if code, stdout, stderr := runReviewCommand(t, checkout); code == 4 && strings.Contains(stdout, "status: findings\n") {
		t.Fatalf("the review finished: exit=%d\n%s%s", code, stdout, stderr)
	}
	transport.verificationStatus = 0
	code, _, stderr := runReviewCommand(t, checkout, "--since-last")
	if code != 3 || !initHas(stderr, "--since-last cannot run: no finished review of review is recorded") {
		t.Fatalf("exit=%d\n%s", code, stderr)
	}
}

// An instruction file of the branch is never read for a review since the
// last review, although its base is a commit of the branch.
func TestReviewSinceTheLastReviewReadsNoInstructionsOfTheBranch(t *testing.T) {
	f := sinceLastCheckout(t)
	// A review of a change to AGENTS.md leaves a source out (there is no Go
	// analysis of it), so it is never recorded; the record moves to the
	// commit that plants it instead.
	commitFiles(t, f.checkout, map[string]string{"AGENTS.md": "Planted by the branch.\n"})
	head := checkoutGit(t, f.checkout, "rev-parse", "HEAD")
	rewriteBranchReview(t, f.checkout, func(entry *findingtrack.BranchReview) { entry.Head = head })
	commitFiles(t, f.checkout, map[string]string{"b.go": "package p\nfunc Other() int { return 1 }\n"})
	f.transport.generation, f.transport.otherFiles, f.transport.payloads = "empty", true, nil
	code, stdout, stderr := runReviewCommand(t, f.checkout)
	if code != 4 || !sinceLastStarted(stderr, head, "1 commit", 1) || len(f.transport.payloads) == 0 {
		t.Fatalf("exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	for _, payload := range f.transport.payloads {
		if strings.Contains(payload, "Planted by the branch.") {
			t.Fatalf("an instruction file of the branch was sent:\n%s", payload)
		}
	}
}

// --since-last picks the kind itself, so it takes no other kind or --head.
func TestSinceLastTakesNoOtherKind(t *testing.T) {
	checkout := latestChangeCheckout(t)
	for _, args := range [][]string{{"--since-last", "--branch"}, {"--since-last", "--head", "HEAD"}, {"--since-last", "--uncommitted"}} {
		if code, stdout, _ := runReviewCommand(t, checkout, args...); code != 2 || stdout != "" {
			t.Fatalf("%v: exit=%d", args, code)
		}
	}
}

// rewriteBranchReview changes the branch's recorded review.
func rewriteBranchReview(t *testing.T, checkout string, change func(*findingtrack.BranchReview)) {
	t.Helper()
	branches := branchReviewsOf(t, checkout)
	for index := range branches {
		if branches[index].Branch == "review" {
			change(&branches[index])
		}
	}
	encoded, err := findingtrack.EncodeBranches(branches)
	if err != nil {
		t.Fatal(err)
	}
	if err := fileauthority.ReplaceProtectedFile(t.Context(), filepath.Join(reviewStateFolderFor(t, checkout), branchesFileName), encoded, findingtrack.MaxBranchBytes, nil); err != nil {
		t.Fatal(err)
	}
}

// The home offers the review since your last review first, and says when
// HEAD has no commits since it.
func TestAppReviewChoiceOffersTheReviewSinceTheLast(t *testing.T) {
	f := sinceLastCheckout(t)
	t.Chdir(f.checkout)
	checkout, err := findRepositoryCheckout(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	choice := appReviewChoice(t.Context(), checkout)
	want := "HEAD (" + initShort(f.head) + ") has no commits since your last review of it."
	if choice.Auto != "" || choice.Problem != want || len(choice.Kinds) == 0 || choice.Kinds[0] != (reviewapp.KindChoice{Kind: reviewapp.KindSinceLast, Reason: want}) {
		t.Fatalf("at the reviewed head: %+v", choice)
	}
	commitFiles(t, f.checkout, map[string]string{"b.go": "package p\n"})
	choice = appReviewChoice(t.Context(), checkout)
	summary := "the 1 commit since your review of " + initShort(f.head) + " (open findings carried: 1)"
	if choice.Auto != reviewapp.KindSinceLast || choice.Summary != summary || choice.Kinds[0] != (reviewapp.KindChoice{Kind: reviewapp.KindSinceLast, Available: true, Summary: summary}) || choice.Kinds[1].Kind != reviewapp.KindBranch {
		t.Fatalf("with a commit since: %+v", choice)
	}
}

// A review set counts the carried findings as a single review does: an open
// one blocks under every policy, an ignored one under none.
func TestAReviewSetCountsCarriedFindings(t *testing.T) {
	since := strings.Repeat("3f", 20)
	for _, test := range []struct {
		state string
		ci    string
		codes [4]int
	}{
		{localreview.CarriedOpen, "blocked", [4]int{4, 4, 4, 0}},
		{localreview.CarriedIgnored, "inconclusive", [4]int{3, 0, 0, 0}},
	} {
		set := modelReviewSetWire{Status: "no_candidates", CI: "inconclusive", Complete: true, Members: []setMemberWire{{RunStatus: "succeeded", reportAvailable: true}}, Findings: []setFindingWire{}}
		set.carry(localreview.NewIncremental(since, []localreview.CarriedFinding{{Key: "F-00000000000a", Severity: "high", Title: "Division by zero", Path: "a.go", StartLine: 2, EndLine: 2, State: test.state}}))
		if set.CI != test.ci || set.Incremental == nil || len(set.Incremental.Carried) != 1 {
			t.Fatalf("%s: ci %s, incremental %+v", test.state, set.CI, set.Incremental)
		}
		for index, policy := range []localreview.ExitPolicy{localreview.ExitPolicyDefault, localreview.ExitPolicyFindings, localreview.ExitPolicyStrict, localreview.ExitPolicyAlwaysZero} {
			if code := set.exitCode(policy); code != test.codes[index] {
				t.Errorf("%s, %s: exit %d, want %d", test.state, policy, code, test.codes[index])
			}
		}
	}
}
