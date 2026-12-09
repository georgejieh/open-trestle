package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/georgejieh/da-yu/internal/findingtrack"
	"github.com/georgejieh/da-yu/localreview"
	"github.com/georgejieh/da-yu/runtimeconfig"
)

// A review since your last review of a branch is an ordinary review of two
// commits: the head of that review, H0, against HEAD. It runs when nothing
// about the review changed but the commits: the same branch, HEAD descends
// from H0, the same merge base with the default branch, the same routes and
// the same review config, the review of H0 finished and covered the whole
// change, and findings.json still holds every finding open after it. The
// findings of that review that this one does not report are carried (see
// findingtrack.Carry) and, unless you ignored them, count as if found now.
//
// H0 is a commit of the author's branch, so nothing that steers the review
// is read from it: the policy tree is the merge base, pinned here and checked
// again before anything is sent.

// branchesFileName is the file of the review state folder that keeps the
// last review of each branch.
const branchesFileName = "branches.json"

// sinceLastReview is a review since the last review of a branch: the
// branch's full name, that review's entry, the tracked findings when it was
// chosen, the policy tree, the commit HEAD was then, how many commits it
// covers and how many open findings it carries.
type sinceLastReview struct {
	branch           string
	entry            findingtrack.BranchReview
	findings         []findingtrack.Tracked
	policyTree, head string
	commits, carried int
}

// sinceLastChoice works out the review since your last review of the branch
// HEAD is on, or says why there is none. HEAD at that review's head is not a
// reason: the caller says there is nothing new.
func sinceLastChoice(ctx context.Context, checkout string, repo repositorySetup, ignoreConfig bool) (*sinceLastReview, string) {
	branch := gitBranch(ctx, checkout, "HEAD")
	if branch == "" {
		return nil, "HEAD is not on a branch"
	}
	shown := terminalText(branch, maxBranchCharacters)
	if !findingtrack.ValidBranchName(branch) {
		return nil, "the name of " + shown + " is too long to keep with a review"
	}
	// HEAD is read once, so the commits checked here are the ones reviewed.
	head := gitRevParse(ctx, checkout, "HEAD")
	if !lastReviewCommit.MatchString(head) {
		return nil, "HEAD is not a commit"
	}
	mergeBase, label := initDefaultMergeBase(ctx, checkout, "HEAD")
	if label == "" {
		return nil, "there is no main or master branch that HEAD shares a commit with"
	}
	options, repository, err := parseModelReviewTemplate(repo.template)
	if err != nil {
		return nil, "the setup's review command does not parse"
	}
	if options.investigation != "" {
		return nil, "this setup's review runs as an investigation"
	}
	folder, _, err := reviewStateDirectory(repository, checkout)
	if err != nil {
		return nil, "the review state folder cannot be found"
	}
	branches, err := readBranchReviews(folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "no finished review of " + shown + " is recorded"
	}
	if err != nil {
		return nil, fmt.Sprintf("%s cannot be read (%v)", branchesFileName, err)
	}
	entry, ok := findingtrack.Branch(branches, branch)
	if !ok {
		return nil, "no finished review of " + shown + " is recorded"
	}
	var findings []findingtrack.Tracked
	path := filepath.Join(folder, findingsFileName)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		if findings, err = readTrackedFindings(path); err != nil {
			return nil, fmt.Sprintf("%s cannot be read (%v)", findingsFileName, err)
		}
	}
	// A finding the store no longer holds cannot be carried, so the review
	// would drop it.
	for _, key := range entry.Open {
		if _, ok := findingByKey(findings, key); !ok {
			return nil, fmt.Sprintf("%s, a finding open after that review, is no longer in %s", key, findingsFileName)
		}
	}
	if entry.MergeBase != mergeBase {
		return nil, fmt.Sprintf("the %s moved from %s to %s since that review", label, initShort(entry.MergeBase), initShort(mergeBase))
	}
	if digest, err := routesDigest(ctx, repo.directory); err != nil || digest != entry.RoutesDigest {
		return nil, "the setup's routes changed since that review"
	}
	policy, _ := reviewPolicyTree(ctx, checkout, entry.Head, "HEAD")
	if policy != mergeBase || policy == entry.Head {
		return nil, "the review would read its instructions from a commit of the branch"
	}
	digest := reviewConfigDigest(nil, false, true)
	if !ignoreConfig {
		data, found, err := readCommitConfig(ctx, checkout, policy)
		if err != nil {
			return nil, localreview.ReviewConfigPath + " cannot be read"
		}
		digest = reviewConfigDigest(data, found, false)
	}
	if digest != entry.ConfigDigest {
		return nil, "the review config changed since that review, or --ignore-config was given to only one of the two"
	}
	since := &sinceLastReview{branch: branch, entry: entry, findings: findings, policyTree: policy, head: head}
	for _, key := range entry.Open {
		if value, _ := findingByKey(findings, key); value.State != findingtrack.StateIgnored {
			since.carried++
		}
	}
	if since.head == entry.Head {
		return since, ""
	}
	if _, _, err := initGit(ctx, checkout, "merge-base", "--is-ancestor", entry.Head, since.head); err != nil {
		return nil, fmt.Sprintf("HEAD does not descend from %s, the head of that review (the branch was rebased or reset)", initShort(entry.Head))
	}
	if count, _, err := initGit(ctx, checkout, "rev-list", "--count", entry.Head+".."+since.head, "--"); err == nil {
		since.commits, _ = strconv.Atoi(count)
	}
	return since, ""
}

// latestChoice is latestChange, with the review since your last review of
// the branch first: for --since-last, which explains why it cannot run, and
// without any kind flag or --head, when it can run.
func latestChoice(ctx context.Context, w *initWizard, repo repositorySetup, options latestReviewOptions) (latestSelection, int, string) {
	automatic := !options.branch && !options.lastCommit && options.base == "" && options.head == "" && !options.uncommitted && !options.staged
	if !options.sinceLast && !automatic {
		return latestChange(ctx, w, options)
	}
	since, reason := sinceLastChoice(ctx, w.checkout, repo, options.ignoreConfig)
	switch {
	case since != nil && since.head == since.entry.Head:
		return latestSelection{}, 3, sinceLastNothingNew(since) + " Nothing was sent. Run yu review --branch to review the whole branch again."
	case since != nil:
		choice := latestSelection{base: since.entry.Head, label: "your last review", head: "HEAD", kind: reviewKindSinceLast, since: since}
		if automatic {
			choice.reason = sinceLastReason(since)
		}
		var problem string
		if choice.source, problem = w.resolvePair(choice.base, since.head); problem != "" {
			return latestSelection{}, 3, problem
		}
		return choice, 0, ""
	case options.sinceLast:
		return latestSelection{}, 3, "--since-last cannot run: " + reason + ". Nothing was sent. Run yu review --branch to review the whole branch."
	}
	return latestChange(ctx, w, options)
}

// sinceLastNothingNew says that HEAD is the head of your last review.
func sinceLastNothingNew(since *sinceLastReview) string {
	return fmt.Sprintf("HEAD (%s) has no commits since your last review of it.", initShort(since.head))
}

// sinceLastReason says why yu review chose a review since your last
// review.
func sinceLastReason(since *sinceLastReview) string {
	return fmt.Sprintf("Chosen because you reviewed this branch at %s and HEAD descends from it.", initShort(since.entry.Head))
}

// sinceLastSummary says what a review since your last review covers.
func sinceLastSummary(since *sinceLastReview) string {
	return fmt.Sprintf("the %d commit%s since your review of %s (open findings carried: %d)", since.commits, initPlural(since.commits), initShort(since.entry.Head), since.carried)
}

func findingByKey(findings []findingtrack.Tracked, key string) (findingtrack.Tracked, bool) {
	for _, value := range findings {
		if value.Key == key {
			return value, true
		}
	}
	return findingtrack.Tracked{}, false
}

// routesDigest is the identity of the setup's route inventory.
func routesDigest(ctx context.Context, directory string) (string, error) {
	inventory, err := runtimeconfig.LoadProtectedRouteInventory(ctx, filepath.Join(directory, "routes.json"))
	if err != nil {
		return "", err
	}
	return inventory.Identity(), nil
}

// readBranchReviews reads the branches.json of a review state folder; a
// missing file is os.ErrNotExist.
func readBranchReviews(folder string) ([]findingtrack.BranchReview, error) {
	path := filepath.Join(folder, branchesFileName)
	if _, err := os.Lstat(path); err != nil {
		return nil, err
	}
	content, err := readProtectedFile(path, findingtrack.MaxBranchBytes)
	if err != nil {
		return nil, errors.New("it is not a protected 0600 file of this account")
	}
	return findingtrack.DecodeBranches(content)
}

type sinceLastKey struct{}

// withSinceLast marks a review as one since your last review of the branch,
// with the policy tree yu review chose for it.
func withSinceLast(ctx context.Context, policyTree string) context.Context {
	return context.WithValue(ctx, sinceLastKey{}, policyTree)
}

// sinceLastPolicyTree is the policy tree of a review since your last review
// of the branch, or empty for any other review.
func sinceLastPolicyTree(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	tree, _ := ctx.Value(sinceLastKey{}).(string)
	return tree
}

// coversWholeChange reports a review that finished, listed every changed
// file and left no source out.
func coversWholeChange(view *reviewView) bool {
	return view.finished && view.omitted == 0 && view.walkthrough != nil && view.walkthrough.FilesNotListed == 0
}

// branchEntry is the review to record as the last review of branch, its full
// name, or nil: only a review of the branch against its merge base with the
// default branch, or since your last review of it, that ended with findings
// or none and covered the whole change.
func branchEntry(ctx context.Context, repo repositorySetup, choice latestSelection, branch string, view *reviewView, configDigest string) *findingtrack.BranchReview {
	if !findingtrack.ValidBranchName(branch) || choice.built != nil || configDigest == "" || !coversWholeChange(view) || view.status != "findings" && view.status != "no_candidates" {
		return nil
	}
	var mergeBase string
	switch {
	case choice.kind == reviewKindBranch && choice.label != "":
		mergeBase = choice.source.base
	case choice.kind == reviewKindSinceLast && choice.since != nil:
		mergeBase = choice.since.entry.MergeBase
	default:
		return nil
	}
	routes, err := routesDigest(ctx, repo.directory)
	if err != nil {
		return nil
	}
	return &findingtrack.BranchReview{Branch: branch, Head: choice.source.head, MergeBase: mergeBase, RoutesDigest: routes, ConfigDigest: configDigest, Open: []string{}}
}

// incremental is what a review since your last review of the branch carried
// from it, or nil for any other review.
func (t *findingTracker) incremental() *localreview.Incremental {
	if t.since == nil {
		return nil
	}
	carried := make([]localreview.CarriedFinding, 0, len(t.carried))
	for _, value := range t.carried {
		state := value.Status
		if state == findingtrack.StateFixed {
			state = localreview.CarriedNoLongerFound
		}
		carried = append(carried, localreview.CarriedFinding{Key: value.Key, Severity: value.Severity, Category: value.Category, Title: value.Title, Path: value.Path, StartLine: value.StartLine, EndLine: value.EndLine, PreExisting: value.PreExisting, State: state})
	}
	incremental := localreview.NewIncremental(t.since.entry.Head, carried)
	incremental.Recheck = t.recheckLine
	return incremental
}

// openOnBranch are the keys of the findings open or ignored on the branch
// after the review: those it reported and those it carried.
func (t *findingTracker) openOnBranch() []string {
	kept := map[string]bool{}
	for _, key := range t.keys {
		kept[key] = true
	}
	for _, value := range t.carried {
		kept[value.Key] = true
	}
	open := []string{}
	for _, value := range t.updated {
		if kept[value.Key] && (value.State == findingtrack.StateOpen || value.State == findingtrack.StateIgnored) {
			open = append(open, value.Key)
		}
	}
	return open
}

// branchRecorded is the branch's recorded review when the review started, to
// compare with the one recorded when it ends: nil when none was recorded, and
// false when branches.json could not be read.
func (t *findingTracker) branchRecorded(branch string) (*findingtrack.BranchReview, bool) {
	if t.unusable != nil || !findingtrack.ValidBranchName(branch) {
		return nil, false
	}
	branches, err := readBranchReviews(t.folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	entry, ok := findingtrack.Branch(branches, branch)
	if !ok {
		return nil, true
	}
	return &entry, true
}

// saveBranch records the review as the branch's last review, under the
// store's lock, before findings, the store file Encode wrote, is saved. It
// records nothing, and says why in branchLine, when another review of the
// branch was recorded since this one started, or when findings does not
// hold every finding open on the branch, as a later review must find them.
func (t *findingTracker) saveBranch(ctx context.Context, findings []byte) error {
	branches, err := readBranchReviews(t.folder)
	if errors.Is(err, os.ErrNotExist) {
		branches, err = nil, nil
	}
	if err != nil {
		return fmt.Errorf("%s cannot be read (%v)", branchesFileName, err)
	}
	stored, found := findingtrack.Branch(branches, t.branch.Branch)
	started := t.started
	switch {
	case !t.startedKnown:
		t.branchLine = fmt.Sprintf("%s could not be read when this review started, so this review is not recorded as the last review of the branch.", branchesFileName)
		return nil
	case found != (started != nil) || found && (stored.Head != started.Head || !stored.At.Equal(started.At)):
		t.branchLine = "Another review of this branch finished while this one ran, so this review is not recorded as the branch's last review."
		return nil
	}
	entry := *t.branch
	entry.At, entry.Open = t.at, t.openOnBranch()
	if problem := openKept(entry.Open, findings); problem != "" {
		t.branchLine = "This review is not recorded as the branch's last review: " + problem + "."
		return nil
	}
	encoded, err := findingtrack.EncodeBranches(findingtrack.RecordBranch(branches, entry))
	if err != nil {
		return err
	}
	return writeStateFile(context.WithoutCancel(ctx), filepath.Join(t.folder, branchesFileName), encoded, findingtrack.MaxBranchBytes, nil)
}

// openKept says why the keys open on the branch cannot be recorded with
// findings, a store file Encode wrote, or is empty: there are more than a
// branch file keeps, or findings does not hold one of them.
func openKept(open []string, findings []byte) string {
	if len(open) > findingtrack.MaxFindings {
		return fmt.Sprintf("more than %d findings are open on it", findingtrack.MaxFindings)
	}
	if len(open) == 0 {
		return ""
	}
	kept, err := findingtrack.Decode(findings)
	if err != nil {
		return findingsFileName + " cannot be written"
	}
	for _, key := range open {
		if _, ok := findingByKey(kept, key); !ok {
			return fmt.Sprintf("%s has no room for %s, a finding open on it", findingsFileName, key)
		}
	}
	return ""
}
