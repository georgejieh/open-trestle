package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/georgejieh/da-yu/internal/changecodec"
	"github.com/georgejieh/da-yu/internal/reviewapp"
)

// `yu review --uncommitted` reviews the staged, unstaged and untracked
// (not ignored) changes against HEAD, and `--staged` only the staged ones.
// The change is built as a commit outside the repository: a private folder
// in the setup folder holds a copy of the index and an objects folder of its
// own. Git adds the changes to the copy (not for --staged), writes its tree
// into that folder, and writes a commit of that tree on top of HEAD with a
// fixed author, committer and message and HEAD's commit time, so the same
// files always give the same commit ID. The review then compares HEAD with
// that commit as with any two commits, and reads the folder's objects before
// the repository's. Nothing is written under .git and no hook runs. Every
// filter the repository's configuration defines is set to an empty command
// that is not required, so no clean filter runs and each file is stored as
// it is. The folder is removed when the review ends.

const (
	uncommittedMessage = "Uncommitted changes"
	uncommittedName    = "Da Yu"
	uncommittedEmail   = "uncommitted@da-yu.invalid"
	// maxUncommittedBytes bounds the bytes of changed files a build adds.
	maxUncommittedBytes = 256 << 20
	// maxStatusBytes bounds the status a build reads: one more entry than a
	// review covers, each with a path of up to 4 KiB.
	maxStatusBytes = (changecodec.MaxChangedEntries + 1) * (4096 + 4)
	// maxGitConfigBytes bounds the configuration names a build reads, and
	// maxFilters the filters it switches off.
	maxGitConfigBytes = 1 << 20
	maxFilters        = 256
	// uncommittedFolderPrefix names the build folders in a setup folder. A
	// folder older than staleBuildAge was left by a review that was killed;
	// a review runs for at most 15 minutes.
	uncommittedFolderPrefix = "uncommitted-"
	staleBuildAge           = time.Hour
	uncommittedGitTimeout   = 2 * time.Minute
)

// uncommittedChange is a commit built from uncommitted changes: its build
// folder, the folder's objects, open, and the two commits a review compares,
// HEAD and the built commit.
type uncommittedChange struct {
	folder, objects string
	root            *os.Root
	base, head      string
}

type uncommittedChangeKey struct{}

// context carries the change to the Git commands and object stores of a
// review, so they read its objects. A nil change leaves ctx as it is.
func (c *uncommittedChange) context(ctx context.Context) context.Context {
	if c == nil {
		return ctx
	}
	return context.WithValue(ctx, uncommittedChangeKey{}, c)
}

func uncommittedChangeOf(ctx context.Context) *uncommittedChange {
	if ctx == nil {
		return nil
	}
	change, _ := ctx.Value(uncommittedChangeKey{}).(*uncommittedChange)
	return change
}

// uncommittedObjectsRoot is the objects folder of the change ctx carries, or
// nil.
func uncommittedObjectsRoot(ctx context.Context) *os.Root {
	if change := uncommittedChangeOf(ctx); change != nil {
		return change.root
	}
	return nil
}

// uncommittedEnvironment gives a Git command the objects of the change ctx
// carries as an alternate, so that it finds the built commit.
func uncommittedEnvironment(ctx context.Context) []string {
	if change := uncommittedChangeOf(ctx); change != nil {
		return []string{"GIT_ALTERNATE_OBJECT_DIRECTORIES=" + change.objects}
	}
	return nil
}

// remove closes the change's objects and deletes its build folder.
func (c *uncommittedChange) remove() {
	if c == nil {
		return
	}
	if c.root != nil {
		_ = c.root.Close()
	}
	removeBuildFolder(c.folder)
}

// removeBuildFolder deletes a build folder. Git writes objects read-only,
// which Windows does not delete, so every entry is made writable first.
func removeBuildFolder(folder string) {
	_ = filepath.WalkDir(folder, func(path string, _ fs.DirEntry, err error) error {
		if err == nil {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	_ = os.RemoveAll(folder)
}

// removeStaleBuildFolders deletes the build folders in dir that reviews
// which were killed left behind.
func removeStaleBuildFolders(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), uncommittedFolderPrefix) {
			continue
		}
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > staleBuildAge {
			removeBuildFolder(filepath.Join(dir, entry.Name()))
		}
	}
}

// uncommittedGit runs Git in a checkout for a review of uncommitted
// changes: hook-free as initGit is, and with every filter the repository's
// configuration defines switched off.
type uncommittedGit struct {
	ctx           context.Context
	git, checkout string
	environment   []string
}

// errGitOutputLimit is a Git answer longer than its caller reads.
var errGitOutputLimit = errors.New("the Git output is over its bound")

func newUncommittedGit(ctx context.Context, checkout string) (*uncommittedGit, error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return nil, errors.New("git is not installed or not on PATH")
	}
	g := &uncommittedGit{ctx: ctx, git: git, checkout: checkout, environment: gitEnvironment(git)}
	names, err := g.output(maxGitConfigBytes, "config", "--null", "--name-only", "--list")
	if err != nil {
		return nil, errors.New("the repository's Git configuration cannot be read")
	}
	overrides, err := filterOverrides(string(names))
	if err != nil {
		return nil, err
	}
	g.environment = append(g.environment, overrides...)
	return g, nil
}

// filterOverrides switch off each filter named in names, the configuration
// names Git lists. A filter with an empty clean and process command runs
// nothing, and one that is not required lets Git keep the file as it is.
// They are set through the environment, which takes a filter name with any
// characters.
func filterOverrides(names string) ([]string, error) {
	var filters []string
	for _, name := range strings.Split(names, "\x00") {
		rest, ok := strings.CutPrefix(strings.Trim(name, "\n"), "filter.")
		dot := strings.LastIndexByte(rest, '.')
		if !ok || dot <= 0 || slices.Contains(filters, rest[:dot]) {
			continue
		}
		filters = append(filters, rest[:dot])
	}
	if len(filters) > maxFilters {
		return nil, fmt.Errorf("the repository's Git configuration defines more than %d filters", maxFilters)
	}
	if len(filters) == 0 {
		return nil, nil
	}
	settings := [][2]string{{"clean", ""}, {"process", ""}, {"required", "false"}}
	environment := []string{fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(filters)*len(settings))}
	for index, filter := range filters {
		for offset, setting := range settings {
			n := index*len(settings) + offset
			environment = append(environment, fmt.Sprintf("GIT_CONFIG_KEY_%d=filter.%s.%s", n, filter, setting[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n, setting[1]))
		}
	}
	return environment, nil
}

// with is the runner with more environment.
func (g *uncommittedGit) with(environment ...string) *uncommittedGit {
	runner := *g
	runner.environment = append(slices.Clone(g.environment), environment...)
	return &runner
}

// run runs one Git command and writes its output to stdout.
func (g *uncommittedGit) run(stdout io.Writer, args ...string) error {
	execution, cancel := context.WithTimeout(g.ctx, uncommittedGitTimeout)
	defer cancel()
	prefix := []string{"--no-pager", "--no-lazy-fetch", "--no-replace-objects", "-c", "protocol.allow=never", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.untrackedCache=false", "-c", "core.splitIndex=false", "-c", "core.safecrlf=false", "-c", "gc.auto=0", "-c", "core.bigFileThreshold=1g", "-c", "commit.gpgSign=false", "-C", g.checkout}
	command := exec.CommandContext(execution, g.git, append(prefix, args...)...)
	command.Env = g.environment
	command.Stdout, command.Stderr = stdout, io.Discard
	command.WaitDelay = time.Second
	return command.Run()
}

// output is the output of one Git command, of at most limit bytes.
func (g *uncommittedGit) output(limit int, args ...string) ([]byte, error) {
	out := &initGitOutput{limit: limit}
	if err := g.run(out, args...); err != nil {
		return nil, err
	}
	if out.truncated {
		return nil, errGitOutputLimit
	}
	return out.buffer.Bytes(), nil
}

// text is the one-line answer of a Git query.
func (g *uncommittedGit) text(args ...string) (string, error) {
	out, err := g.output(4096, args...)
	value := strings.TrimSuffix(string(out), "\n")
	if err != nil || value == "" || strings.ContainsAny(value, "\r\n\x00") {
		return "", errors.New("Git gave no usable answer")
	}
	return value, nil
}

// hasUncommittedChanges reports whether checkout has staged, unstaged or
// untracked changes. Like a build, it runs no filter of the repository.
func hasUncommittedChanges(ctx context.Context, checkout string) bool {
	git, err := newUncommittedGit(ctx, checkout)
	if err != nil {
		return false
	}
	status, err := git.output(1, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=all")
	return len(status) > 0 || errors.Is(err, errGitOutputLimit)
}

// buildUncommittedChange builds the commit of checkout's uncommitted
// changes, or of its staged changes only, in a new build folder in dir, the
// setup folder. When it cannot, code and problem say why, and nothing is
// left behind.
func buildUncommittedChange(ctx context.Context, checkout, dir string, staged bool) (*uncommittedChange, int, string) {
	source, err := resolveLocalCheckoutHead(ctx, checkout)
	if errors.Is(err, errCheckoutNoHead) {
		return nil, 3, "this repository has no commits yet, so there is nothing to compare the changes with. Nothing was sent. Commit once, then review again."
	}
	if err != nil {
		return nil, 1, "Git could not read HEAD of this repository. Nothing was sent."
	}
	git, err := newUncommittedGit(ctx, checkout)
	if err != nil {
		return nil, 1, err.Error() + ". Nothing was sent."
	}
	index, err := git.text("rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil || !filepath.IsAbs(index) {
		return nil, 1, "Git could not find the index of this repository. Nothing was sent."
	}
	removeStaleBuildFolders(dir)
	folder, err := os.MkdirTemp(dir, uncommittedFolderPrefix)
	if err != nil {
		return nil, 1, fmt.Sprintf("a private folder for the changes cannot be made in %s. Nothing was sent.", initDisplayPath(dir))
	}
	change := &uncommittedChange{folder: folder, objects: filepath.Join(folder, "objects"), base: source.head}
	if code, problem := change.build(git, source.objects, index, staged); problem != "" {
		change.remove()
		return nil, code, problem
	}
	return change, 0, ""
}

// build copies the index into the build folder, adds the changes to the copy
// unless only the staged ones are reviewed, writes the commit of its tree
// with the objects in the build folder, and opens them.
func (c *uncommittedChange) build(git *uncommittedGit, repositoryObjects, index string, staged bool) (int, string) {
	failed := func() (int, string) {
		return 1, "Git could not record the uncommitted changes, for example because a merge conflict is not resolved yet. Nothing was sent."
	}
	when, err := git.text("log", "-1", "--no-show-signature", "--format=%ct", c.base, "--")
	if err != nil || strings.Trim(when, "0123456789") != "" {
		return failed()
	}
	if err := os.Mkdir(c.objects, 0o700); err != nil {
		return failed()
	}
	copied := filepath.Join(c.folder, "index")
	found, err := copyIndex(index, copied)
	if err != nil {
		return failed()
	}
	// Git refreshes the modification time of an object it is asked to write
	// and finds already stored, even in an alternate. So add and write-tree,
	// which write objects, run without the repository's objects, and only
	// the commands that read them, or write only the new commit, have them.
	local := git.with("GIT_INDEX_FILE="+copied, "GIT_OBJECT_DIRECTORY="+c.objects)
	reading := local.with("GIT_ALTERNATE_OBJECT_DIRECTORIES=" + repositoryObjects)
	if !found {
		if err := reading.run(io.Discard, "read-tree", c.base); err != nil {
			return failed()
		}
	}
	if !staged {
		if code, problem := reading.checkLimits(); problem != "" {
			return code, problem
		}
		if err := local.run(io.Discard, "add", "--all"); err != nil {
			return failed()
		}
	}
	tree, err := local.text("write-tree", "--missing-ok")
	if err != nil {
		return failed()
	}
	headTree, err := reading.text("rev-parse", "--verify", "--end-of-options", c.base+"^{tree}")
	switch {
	case err != nil:
		return failed()
	case headTree == tree && staged:
		return 3, "nothing is staged, so there is nothing to review. Nothing was sent. Stage changes with git add, or run yu review --uncommitted."
	case headTree == tree:
		return 3, "there are no uncommitted changes to review. Nothing was sent."
	}
	date := when + " +0000"
	commit, err := reading.with("GIT_AUTHOR_NAME="+uncommittedName, "GIT_AUTHOR_EMAIL="+uncommittedEmail, "GIT_AUTHOR_DATE="+date,
		"GIT_COMMITTER_NAME="+uncommittedName, "GIT_COMMITTER_EMAIL="+uncommittedEmail, "GIT_COMMITTER_DATE="+date).text("commit-tree", "-p", c.base, "-m", uncommittedMessage, tree)
	if err != nil || len(commit) != len(c.base) || strings.Trim(commit, "0123456789abcdef") != "" {
		return failed()
	}
	root, err := os.OpenRoot(c.objects)
	if err != nil {
		return failed()
	}
	c.head, c.root = commit, root
	return 0, ""
}

// checkLimits refuses, before Git adds anything, changes a review cannot
// read whole: more changed files than a review covers, or more bytes of
// files to add than maxUncommittedBytes.
func (g *uncommittedGit) checkLimits() (int, string) {
	tooMany := fmt.Sprintf("the uncommitted changes touch more than %d files, more than a review reads. Nothing was sent. Commit part of them, or list generated files in .gitignore.", changecodec.MaxChangedEntries)
	status, err := g.output(maxStatusBytes, "status", "--porcelain", "-z", "--untracked-files=all", "--ignore-submodules=all", "--no-renames")
	if errors.Is(err, errGitOutputLimit) {
		return 3, tooMany
	}
	if err != nil {
		return 1, "Git could not list the uncommitted changes. Nothing was sent."
	}
	entries := strings.Split(strings.TrimSuffix(string(status), "\x00"), "\x00")
	if len(entries) > changecodec.MaxChangedEntries {
		return 3, tooMany
	}
	var total int64
	for _, entry := range entries {
		// Each entry is "XY PATH"; Y is the change in the working tree, and
		// "??" an untracked file. A staged file is already in the
		// repository's objects.
		if len(entry) < 4 || entry[1] == ' ' && entry[:2] != "??" {
			continue
		}
		info, err := os.Lstat(filepath.Join(g.checkout, filepath.FromSlash(entry[3:])))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if total += info.Size(); total > maxUncommittedBytes {
			return 3, "the uncommitted files add up to more than 256 MiB, more than a review reads. Nothing was sent."
		}
	}
	return 0, ""
}

// copyIndex copies the repository's index to path with its modification
// time, or reports that the repository has none. Git compares a file's
// content when the file changed no earlier than the index was written, so a
// later time on the copy would let an edit of the same size made in that
// second pass as unchanged.
func copyIndex(index, path string) (bool, error) {
	source, err := os.Open(index)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return false, err
	}
	target, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false, err
	}
	_, err = io.Copy(target, source)
	if err = errors.Join(err, target.Close()); err != nil {
		return true, err
	}
	return true, os.Chtimes(path, info.ModTime(), info.ModTime())
}

// uncommittedSelection builds the change of a review of uncommitted changes
// and resolves its two commits as latestChange resolves others.
func uncommittedSelection(ctx context.Context, w *initWizard, dir string, staged bool) (latestSelection, int, string) {
	change, code, problem := buildUncommittedChange(ctx, w.checkout, dir, staged)
	if problem != "" {
		return latestSelection{}, code, problem
	}
	choice := latestSelection{base: change.base, label: "HEAD", head: "uncommitted changes", kind: reviewKindUncommitted, built: change}
	if staged {
		choice.head, choice.kind = "staged changes", reviewKindStaged
	}
	source, err := resolveLocalCheckout(change.context(ctx), w.checkout, change.base, change.head)
	if err != nil {
		change.remove()
		return latestSelection{}, 1, "Git could not read the commit built from the changes. Nothing was sent."
	}
	choice.source = source
	return choice, 0, ""
}

// reopenUncommittedReview builds again the commit of a saved review of
// uncommitted changes, for a later step that reads it, such as a
// discussion. It is the same commit only while HEAD and the files are as
// they were; otherwise problem says to review again. A review of commits
// needs neither.
func reopenUncommittedReview(ctx context.Context, checkout, dir string, review reviewapp.Review) (*uncommittedChange, string) {
	if review.Kind != reviewKindUncommitted && review.Kind != reviewKindStaged {
		return nil, ""
	}
	change, _, problem := buildUncommittedChange(ctx, checkout, dir, review.Kind == reviewKindStaged)
	if problem == "" && change.base == review.Base && change.head == review.Head {
		return change, ""
	}
	change.remove()
	return nil, "the files changed since that review; review again. Nothing was sent."
}

// reviewAgainCommand is the command that reviews the changes of a saved
// review of uncommitted changes again.
func reviewAgainCommand(kind string) string {
	if kind == reviewKindStaged {
		return "yu review --staged"
	}
	return "yu review --uncommitted"
}
