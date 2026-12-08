package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/georgejieh/da-yu/internal/evidence"
	"github.com/georgejieh/da-yu/internal/fileauthority"
	"github.com/georgejieh/da-yu/internal/filelock"
	"github.com/georgejieh/da-yu/internal/findingtrack"
	"github.com/georgejieh/da-yu/internal/scm"
	"github.com/georgejieh/da-yu/repoindex"
	"github.com/georgejieh/da-yu/spending"
)

// The review state of a repository is a private folder that every setup and
// every clone of the repository share:
// ~/.local/state/da-yu/repositories/<name>-<16 hex>, or under
// $XDG_STATE_HOME/da-yu when that is set, beside the usage folder.
// findings.json in it tracks the findings of `yu review` under keys
// that later reviews keep: each finding's title, claim, severity, category,
// location and innermost declaration, as the review history keeps them,
// never source, prompts, model replies or keys. branches.json beside it
// keeps the last review of each branch (see review_since_last.go). One review
// writes them at a time, under .lock. A store that cannot be used never stops
// a review: the review gives its findings keys of its own and says so.

const (
	findingsFileName    = "findings.json"
	reviewStateLockName = ".lock"
	// maxTrackedTrees bounds the commit trees, the head's included, that one
	// review reads to map tracked lines.
	maxTrackedTrees = 4
	// maxMappedLines bounds the lines of one tracked finding that are mapped.
	maxMappedLines = 4096
)

// reviewStateLockWait is how long a review waits for another review's
// update of the store. Tests shorten it.
var reviewStateLockWait = 10 * time.Second

// writeStateFile writes a file of the store. Tests watch it.
var writeStateFile = fileauthority.ReplaceProtectedFile

// reviewStateDirectory is the review state folder of the repository that
// the setup's identity labels name, and the folder's name, which keys derive
// from.
func reviewStateDirectory(repository evidence.RepositoryIdentity, checkout string) (folder, id string, err error) {
	usage, err := spending.DefaultDirectory(os.Getenv)
	if err != nil {
		return "", "", errors.New("the state folder cannot be found (set HOME or XDG_STATE_HOME)")
	}
	labels := []string{"da-yu/repository-state/v1", repository.Authority(), strings.Join(repository.Namespace(), "/"), repository.Name()}
	// "local" is the host label yu init gives a repository whose origin
	// names no host: its labels name the folder and the owner, not the
	// repository, so the checkout's path tells such repositories apart.
	if repository.Authority() == "local" {
		labels = append(labels, checkout)
	}
	encoded, err := json.Marshal(labels)
	if err != nil {
		return "", "", err
	}
	digest := sha256.Sum256(encoded)
	id = initLabel(repository.Name(), "repository") + "-" + hex.EncodeToString(digest[:])[:16]
	return filepath.Join(filepath.Dir(usage), "repositories", id), id, nil
}

// findingTracker tracks the findings of one review: assign gives them keys
// before the result is shown and holds the store's lock, save keeps them,
// and close lets the next review in.
type findingTracker struct {
	folder, id      string
	checkout, setup string
	// unusable says why the store is not used for this review.
	unusable error
	lock     *filelock.Lock
	// at is when the review is tracked, and head its head commit.
	at   time.Time
	head string
	// updated is the store to save, nil when there is nothing to save.
	updated []findingtrack.Tracked
	// ignored is your reason for each finding of the review, by identity,
	// that matches a finding you ignored, and lifted says of each ignore the
	// review lifted why.
	ignored map[string]string
	lifted  []string
	// resembles is, by identity, the key of the finding you ignored that a
	// reported finding resembles without meeting the rule an ignore needs.
	resembles map[string]string
	// keys are the review's finding keys by identity.
	keys map[string]string
	// since is set for a review since your last review of the branch,
	// carried are the findings of that review it carried, and recheckLine
	// says what came of the checker's second look at them (see recheck).
	since       *sinceLastReview
	carried     []findingtrack.Carried
	recheckLine string
	// branch, when set before save, is recorded as the branch's last review,
	// unless the branch's recorded review is no longer started, the one that
	// was recorded when this review started (nil for none; startedKnown is
	// false when it could not be read). branchLine says why it was not.
	branch       *findingtrack.BranchReview
	started      *findingtrack.BranchReview
	startedKnown bool
	branchLine   string
	// wholeBranch is set for a review of the branch against its merge base
	// with the default branch.
	wholeBranch bool
}

func newFindingTracker(repository evidence.RepositoryIdentity, checkout, setup string) *findingTracker {
	folder, id, err := reviewStateDirectory(repository, checkout)
	return &findingTracker{folder: folder, id: id, checkout: checkout, setup: setup, unusable: err}
}

// assign gives the view's findings their keys by identity, and finds the
// ones you ignored. A review since your last review of the branch closes
// nothing it did not report and carries that review's findings; it carries
// them from the findings read when it was chosen when the store cannot be
// used now, and then keeps nothing. One that did not finish keeps the
// carried findings where they were.
func (t *findingTracker) assign(ctx context.Context, view *reviewView, head string) map[string]string {
	t.at, t.head = spendingNow().UTC().Truncate(time.Second), head
	stored, err := t.load(ctx)
	var source *trackingSource
	if err != nil {
		t.unusable = err
		t.close()
		if t.since != nil {
			stored = t.since.findings
		}
	}
	if err == nil || t.since != nil {
		source = openTrackingSource(ctx, t.checkout, t.setup, head)
		defer source.close()
		if t.since != nil && source != nil {
			source.tree(t.since.entry.Head)
		}
	}
	files := reviewedFiles(view)
	review := findingtrack.Review{
		Repository: t.id, Head: head, At: t.at, Findings: trackedFindings(view, source),
		Locate: source.locate, Declaration: source.declaration,
		Covered: func(tracked findingtrack.Tracked, path string) bool {
			return t.since == nil && files[path] && source.descends(tracked.LastSeen.Commit)
		},
		LinesHash:   source.linesHash,
		WholeBranch: t.wholeBranch,
	}
	keys, updated, resembles := findingtrack.Track(stored, review)
	switch {
	case t.since != nil && view.finished:
		t.carried = findingtrack.Carry(updated, t.since.entry.Open, keys, review)
	case t.since != nil:
		t.carried = findingtrack.Carry(slices.Clone(updated), t.since.entry.Open, keys, review)
	}
	t.keys = keys
	if err == nil {
		t.updated, t.resembles = updated, resembles
		t.ignores(stored, keys)
	}
	return keys
}

// ignores keeps the reasons of the ignores the review held and a line for
// each one it lifted.
func (t *findingTracker) ignores(stored []findingtrack.Tracked, keys map[string]string) {
	held, lifted := findingtrack.Ignores(stored, t.updated, keys, t.at)
	t.ignored = map[string]string{}
	for identity, ignore := range held {
		t.ignored[identity] = ignore.Reason
	}
	for identity, ignore := range lifted {
		key := keys[identity]
		index := slices.IndexFunc(t.updated, func(value findingtrack.Tracked) bool { return value.Key == key })
		t.lifted = append(t.lifted, fmt.Sprintf("%s is reported at %s severity, above the %s you ignored it at, so it is open again; yu findings ignore %s ignores it again.", key, t.updated[index].Severity, ignore.Severity, key))
	}
	slices.Sort(t.lifted)
}

// load takes the store's lock and reads it; a missing file is an empty
// store.
func (t *findingTracker) load(ctx context.Context) ([]findingtrack.Tracked, error) {
	if t.unusable != nil {
		return nil, t.unusable
	}
	if err := fileauthority.MkdirAllPrivate(t.folder); err != nil {
		return nil, errors.New("its folder cannot be created")
	}
	if info, err := os.Lstat(t.folder); err != nil || !info.IsDir() || !fileauthority.PrivateDirectory(t.folder, info) {
		return nil, errors.New("its folder is not a private folder of this account")
	}
	lock, err := acquireReviewStateLock(ctx, t.folder)
	if err != nil {
		return nil, err
	}
	t.lock = lock
	path := filepath.Join(t.folder, findingsFileName)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return readTrackedFindings(path)
}

// save keeps the branch's last review when branch is set, then the tracked
// findings, naming the review's record in the history, and lets the next
// review in. Nothing is kept when the store could not be used. The branch
// goes first: a review stopped between the two leaves a branch review whose
// findings are not all kept, which the next review notices and then reviews
// the whole branch.
func (t *findingTracker) save(ctx context.Context, record string) error {
	defer t.close()
	if t.lock == nil {
		return nil
	}
	var encoded []byte
	if t.updated != nil {
		for index := range t.updated {
			for _, seen := range []*findingtrack.Seen{&t.updated[index].FirstSeen, &t.updated[index].LastSeen} {
				if seen.At.Equal(t.at) && seen.Record == "" {
					seen.Record = record
				}
			}
		}
		var err error
		if encoded, err = findingtrack.Encode(t.updated, t.at); err != nil {
			return err
		}
	}
	if t.branch != nil {
		if err := t.saveBranch(ctx, encoded); err != nil {
			return err
		}
	}
	if encoded == nil {
		return nil
	}
	return writeStateFile(context.WithoutCancel(ctx), filepath.Join(t.folder, findingsFileName), encoded, findingtrack.MaxBytes, nil)
}

func (t *findingTracker) close() {
	if t.lock != nil {
		_ = t.lock.Close()
		t.lock = nil
	}
}

// unusableLine says in one line that the review ran without the store.
func (t *findingTracker) unusableLine() string {
	if t.unusable == nil || t.at.IsZero() {
		return ""
	}
	where := findingsFileName
	if t.folder != "" {
		where = initDisplayPath(filepath.Join(t.folder, findingsFileName))
	}
	return fmt.Sprintf("The tracked findings in %s could not be used (%v), so this review's finding keys are its own and none of its findings is ignored; yu state shows the file.", where, t.unusable)
}

func acquireReviewStateLock(ctx context.Context, folder string) (*filelock.Lock, error) {
	deadline := time.Now().Add(reviewStateLockWait)
	for {
		lock, err := filelock.Acquire(filepath.Join(folder, reviewStateLockName))
		if !errors.Is(err, filelock.ErrLocked) {
			if err != nil {
				return nil, errors.New("its lock cannot be taken")
			}
			return lock, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return nil, errors.New("another review is updating it")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// readTrackedFindings reads a findings.json.
func readTrackedFindings(path string) ([]findingtrack.Tracked, error) {
	content, err := readProtectedFile(path, findingtrack.MaxBytes)
	if err != nil {
		return nil, errors.New("it is not a protected 0600 file of this account")
	}
	return findingtrack.Decode(content)
}

// trackedFindings are the view's findings with their title and claim as the
// review history keeps them, and the hash of the head lines each cites.
func trackedFindings(view *reviewView, source *trackingSource) []findingtrack.Finding {
	findings := []findingtrack.Finding{}
	for _, group := range view.ranked {
		finding := group.Finding
		value := findingtrack.Finding{Identity: finding.Identity, Severity: appSeverity(finding), Category: finding.Category, Title: reviewViewText(finding.Title), Claim: appText(finding.Claim), Path: finding.Path, Side: finding.Side.String(), StartLine: finding.StartLine, EndLine: finding.EndLine, PreExisting: group.PreExisting(), Finders: view.finders(group)}
		if value.Side == findingtrack.SideHead {
			value.LinesHash = source.linesHash(finding.Path, finding.StartLine, finding.EndLine)
		}
		findings = append(findings, value)
	}
	return findings
}

// reviewedFiles are the files a finished review covered whole: the changed
// files, when every one is listed and no source was left out.
func reviewedFiles(view *reviewView) map[string]bool {
	files := map[string]bool{}
	if !coversWholeChange(view) {
		return files
	}
	for _, file := range view.walkthrough.Files {
		files[file.Path] = true
	}
	return files
}

// trackingSource reads what matching needs from the checkout's verified
// object store and the setup's repository index: commit trees, blobs for
// line maps, and the head's declarations.
type trackingSource struct {
	ctx      context.Context
	checkout string
	session  *indexSession
	head     string
	graph    *repoindex.Graph
	trees    map[string]*trackedTree
	lineMaps map[[2]string]*evidence.LineMap
	ancestor map[string]bool
	// lines are the head's files by path, split into lines, nil for one that
	// cannot be read.
	lines map[string][]string
}

// trackedTree is a commit's files by path, and the paths of each blob.
type trackedTree struct {
	objects   map[string]string
	paths     map[string][]string
	truncated bool
}

// openTrackingSource opens the sources of a review's head, or returns nil;
// a nil source maps nothing.
func openTrackingSource(ctx context.Context, checkout, setup, head string) *trackingSource {
	session, err := openIndexSessionAt(ctx, checkout, setup)
	if err != nil {
		return nil
	}
	s := &trackingSource{ctx: ctx, checkout: checkout, session: session, head: head, trees: map[string]*trackedTree{}, lineMaps: map[[2]string]*evidence.LineMap{}, ancestor: map[string]bool{}, lines: map[string][]string{}}
	if graph, err := session.index.Load(ctx, session.algorithm, head); err == nil {
		s.graph = graph
	}
	s.tree(head)
	return s
}

func (s *trackingSource) close() {
	if s != nil {
		s.session.close()
	}
}

// tree reads a commit's tree once; nil when it cannot be read or the bound
// of trees is reached.
func (s *trackingSource) tree(commit string) *trackedTree {
	if tree, ok := s.trees[commit]; ok {
		return tree
	}
	if len(s.trees) >= maxTrackedTrees {
		return nil
	}
	var tree *trackedTree
	if revision, err := evidence.NewRevisionIdentity(evidence.RevisionKindGitCommit, evidence.RevisionAlgorithm(s.session.algorithm), commit); err == nil {
		value := &trackedTree{objects: map[string]string{}, paths: map[string][]string{}}
		walk, err := s.session.store.WalkTree(s.ctx, revision, repoindex.DefaultBuildLimits().MaxEntries, func(entry scm.LocalGitTreeEntry) error {
			if entry.Mode != evidence.GitTreeModeSymlink && entry.Mode != evidence.GitTreeModeGitlink {
				value.objects[entry.Path] = entry.Object
				value.paths[entry.Object] = append(value.paths[entry.Object], entry.Path)
			}
			return nil
		})
		if err == nil {
			value.truncated, tree = walk.Truncated, value
		}
	}
	s.trees[commit] = tree
	return tree
}

// locate maps a tracked finding's lines from its last-seen commit to the
// head. A file missing from the head moved when exactly one head file has
// its content, and is deleted when none has.
func (s *trackingSource) locate(tracked findingtrack.Tracked) (findingtrack.Location, bool) {
	if s == nil {
		return findingtrack.Location{}, false
	}
	head, old := s.tree(s.head), s.tree(tracked.LastSeen.Commit)
	if head == nil || old == nil {
		return findingtrack.Location{}, false
	}
	from, ok := old.objects[tracked.Path]
	if !ok {
		return findingtrack.Location{}, false
	}
	path, to := tracked.Path, head.objects[tracked.Path]
	if to == "" {
		switch moved := head.paths[from]; {
		case len(moved) == 1:
			path, to = moved[0], from
		case len(moved) == 0 && !head.truncated:
			return findingtrack.Location{Path: tracked.Path, Gone: true}, true
		default:
			return findingtrack.Location{}, false
		}
	}
	if to == from {
		return findingtrack.Location{Path: path, StartLine: tracked.StartLine, EndLine: tracked.EndLine}, true
	}
	lines, ok := s.lineMap(path, from, to)
	if !ok {
		return findingtrack.Location{}, false
	}
	start, end, touched, ok := mapTrackedLines(*lines, tracked.StartLine, tracked.EndLine)
	if !ok {
		return findingtrack.Location{}, false
	}
	return findingtrack.Location{Path: path, StartLine: start, EndLine: end, Gone: start == 0, Touched: touched}, true
}

// lineMap is the line map between two blobs of a file, from the diff that
// reviews generate; false when that diff cannot represent the change, such
// as past its bound of edited lines.
func (s *trackingSource) lineMap(path, from, to string) (*evidence.LineMap, bool) {
	key := [2]string{from, to}
	if lines, ok := s.lineMaps[key]; ok {
		return lines, lines != nil
	}
	var lines *evidence.LineMap
	algorithm := evidence.RevisionAlgorithm(s.session.algorithm)
	base, baseErr := s.session.store.ReadBlob(s.ctx, algorithm, from)
	head, headErr := s.session.store.ReadBlob(s.ctx, algorithm, to)
	if baseErr == nil && headErr == nil {
		if patch, err := evidence.GenerateUnifiedFileDiff(path, base, head); err == nil {
			if _, value, err := evidence.ParseUnifiedFileDiff(path, base, head, patch); err == nil {
				lines = &value
			}
		}
	}
	s.lineMaps[key] = lines
	return lines, lines != nil
}

// mapTrackedLines maps the lines start to end of a base file to the head: an
// unchanged line to its head line, an edited line to the head lines that
// replace it. It returns 0 and 0 when every line was deleted, touched when a
// line was edited or deleted, and false when the lines are not in the file or
// too many.
func mapTrackedLines(lines evidence.LineMap, start, end uint32) (uint32, uint32, bool, bool) {
	if start < 1 || end < start || int(end) > lines.BaseLineCount() || end-start >= maxMappedLines {
		return 0, 0, false, false
	}
	hunks := lines.Hunks()
	low, high, touched := 0, 0, false
	keep := func(first, last int) {
		if low == 0 || first < low {
			low = first
		}
		high = max(high, last)
	}
	for line := int(start); line <= int(end); line++ {
		mapped, exact, err := lines.MapBaseLineToHead(line)
		if err != nil {
			return 0, 0, false, false
		}
		if exact {
			keep(mapped, mapped)
			continue
		}
		touched = true
		for _, hunk := range hunks {
			if hunk.HeadLineCount() > 0 && line >= hunk.BaseStartLine() && line < hunk.BaseStartLine()+hunk.BaseLineCount() {
				keep(hunk.HeadStartLine(), hunk.HeadStartLine()+hunk.HeadLineCount()-1)
			}
		}
	}
	return uint32(low), uint32(high), touched, true
}

// linesHash is the hash of the head's lines start to end of path, or empty
// when they cannot be read.
func (s *trackingSource) linesHash(path string, start, end uint32) string {
	if s == nil || start < 1 || end < start || end-start >= maxMappedLines {
		return ""
	}
	lines, ok := s.lines[path]
	if !ok {
		if tree := s.tree(s.head); tree != nil && tree.objects[path] != "" {
			if content, err := s.session.store.ReadBlob(s.ctx, evidence.RevisionAlgorithm(s.session.algorithm), tree.objects[path]); err == nil {
				lines = strings.Split(string(content), "\n")
			}
		}
		s.lines[path] = lines
	}
	if int(end) > len(lines) {
		return ""
	}
	return findingtrack.LinesHash(lines[start-1 : end])
}

// declaration is the innermost declaration of the head that holds a line.
func (s *trackingSource) declaration(path string, line uint32) (findingtrack.Declaration, bool) {
	if s == nil || s.graph == nil {
		return findingtrack.Declaration{}, false
	}
	symbol, ok := s.graph.DefinitionAt(path, int(line))
	if !ok {
		return findingtrack.Declaration{}, false
	}
	return findingtrack.Declaration{Kind: string(symbol.Kind), Container: symbol.Container.Untrusted(), Name: symbol.QualifiedName.Untrusted()}, true
}

// descends reports whether the head is commit or descends from it, so a
// review of another branch never closes a finding.
func (s *trackingSource) descends(commit string) bool {
	if s == nil || !lastReviewCommit.MatchString(commit) {
		return false
	}
	if commit == s.head {
		return true
	}
	if value, ok := s.ancestor[commit]; ok {
		return value
	}
	_, _, err := initGit(s.ctx, s.checkout, "merge-base", "--is-ancestor", commit, s.head)
	s.ancestor[commit] = err == nil
	return err == nil
}

func writeStateUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: yu state")
	fmt.Fprintln(w, "       where this repository's review state is kept and how many findings it tracks in each state; it changes nothing and sends nothing; see docs/review-state.md")
}

// runState is `yu state`.
func runState(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		writeStateUsage(stdout)
		return 0
	}
	if len(args) != 0 {
		writeStateUsage(stderr)
		return 2
	}
	checkout, err := findRepositoryCheckout(ctx)
	if err != nil {
		return commandFail(stderr, 2, "state", "this folder is not inside a Git checkout, or git is not installed.", "cd REPOSITORY && yu state")
	}
	dir := discoverSetupDirectory(ctx, checkout)
	if !setupExists(dir) {
		return commandFail(stderr, 3, "state", "this repository has no Da Yu setup yet, so it has no review state.", "yu init")
	}
	repo, err := loadRepositorySetup(ctx, checkout, dir)
	if err != nil {
		return commandFail(stderr, 4, "state", fmt.Sprintf("the setup in %s cannot be used (%s).", initDisplayPath(dir), err), "yu doctor", "yu init")
	}
	_, repository, err := parseModelReviewTemplate(repo.template)
	if err != nil {
		return commandFail(stderr, 4, "state", fmt.Sprintf("the setup in %s cannot be used (its review command does not parse).", initDisplayPath(dir)), "yu doctor", "yu init")
	}
	folder, _, err := reviewStateDirectory(repository, checkout)
	if err != nil {
		return commandFail(stderr, 1, "state", err.Error()+".")
	}
	fmt.Fprintf(stdout, "Review state: %s\n", folder)
	path := filepath.Join(folder, findingsFileName)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(stdout, "Tracked findings: none yet; yu review adds them.")
		return 0
	}
	tracked, err := readTrackedFindings(path)
	if err != nil {
		fmt.Fprintf(stdout, "Tracked findings: %s cannot be read (%v). Reviews run without it until you fix or delete it.\n", findingsFileName, err)
		return 1
	}
	counts := map[string]int{}
	for _, value := range tracked {
		counts[value.State]++
	}
	fmt.Fprintf(stdout, "Tracked findings: %d open, %d ignored, %d gone, %d not reported, %d no longer found (%d in all)\n", counts[findingtrack.StateOpen], counts[findingtrack.StateIgnored], counts[findingtrack.StateGone], counts[findingtrack.StateNotReported], counts[findingtrack.StateFixed], len(tracked))
	return 0
}
