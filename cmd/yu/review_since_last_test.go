package main

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/georgejieh/da-yu/internal/fileauthority"
	"github.com/georgejieh/da-yu/internal/findingtrack"
	"github.com/georgejieh/da-yu/internal/reviewapp"
	"github.com/georgejieh/da-yu/localreview"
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

// A finding whose lines the commits since changed is not rechecked and still
// counts; one whose lines they deleted is gone. A change that only deletes
// lines leaves no head lines to analyse, so that review is incomplete.
func TestReviewSinceTheLastReviewFollowsChangedAndDeletedLines(t *testing.T) {
	for _, test := range []struct {
		name, content  string
		code           int
		want, unwanted string
	}{
		{"changed", "package p\nfunc Changed(x int) int { return 20 / x }\n// " + localModelSecret + "\n", 4, "not rechecked: 1\n", "still open since"},
		{"deleted", "package p\n// " + localModelSecret + "\n", 3, "status: incomplete\n", "carried: "},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := sinceLastCheckout(t)
			commitFiles(t, f.checkout, map[string]string{"a.go": test.content})
			f.transport.generation = "empty"
			code, stdout, stderr := runReviewCommand(t, f.checkout)
			if code != test.code || !strings.Contains(stdout, test.want) || strings.Contains(stdout, test.unwanted) {
				t.Fatalf("exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
			if test.code == 4 && !strings.Contains(stdout, "key: "+f.key+"\n") {
				t.Fatalf("the not rechecked finding has no key:\n%s", stdout)
			}
			if test.code == 3 {
				findings, err := readTrackedFindings(filepath.Join(reviewStateFolderFor(t, f.checkout), findingsFileName))
				if value, ok := findingByKey(findings, f.key); err != nil || !ok || value.State != findingtrack.StateGone {
					t.Fatalf("the finding on deleted lines: %+v %v", value, err)
				}
			}
		})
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
