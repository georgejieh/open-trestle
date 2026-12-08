package main

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/internal/changecodec"
)

// Every repository below is a temporary Git checkout made with git itself.

// uncommittedRepository is a repository with one commit on main that holds
// the files the cases change, and ignores *.log.
func uncommittedRepository(t *testing.T) string {
	t.Helper()
	repo := kindRepository(t, "main")
	writeRepositoryFiles(t, repo, map[string]string{".gitignore": "*.log\n", "edit.txt": "one\n", "gone.txt": "gone\n", "old.txt": "moved content\n", "keep.txt": "keep\n"})
	checkoutGit(t, repo, "add", "-A")
	checkoutGit(t, repo, "commit", "-q", "-m", "base")
	return repo
}

func writeRepositoryFiles(t *testing.T, repo string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// buildChange builds the change of repo in a new setup folder and removes it
// when the test ends.
func buildChange(t *testing.T, repo string, staged bool) *uncommittedChange {
	t.Helper()
	change, code, problem := buildUncommittedChange(t.Context(), repo, t.TempDir(), staged)
	if problem != "" {
		t.Fatalf("build: exit %d: %s", code, problem)
	}
	t.Cleanup(change.remove)
	return change
}

// changeGit runs git in repo with the built objects as an alternate.
func changeGit(t *testing.T, repo string, change *uncommittedChange, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", repo}, args...)...)
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ALTERNATE_OBJECT_DIRECTORIES=" + change.objects}
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

// Each kind of change is in the built commit, against HEAD, as Git sees it;
// ignored files are left out, and --staged takes the index alone.
func TestUncommittedChangeHoldsTheChanges(t *testing.T) {
	binary := string([]byte{0, 1, 2, 0xff, 0xfe, 0})
	for name, test := range map[string]struct {
		staged  bool
		prepare func(t *testing.T, repo string)
		want    []string
		// file and content, when set, are a file of the built commit and
		// what it holds.
		file, content string
	}{
		"staged only": {
			staged: true,
			prepare: func(t *testing.T, repo string) {
				writeRepositoryFiles(t, repo, map[string]string{"edit.txt": "two\n"})
				checkoutGit(t, repo, "add", "edit.txt")
				writeRepositoryFiles(t, repo, map[string]string{"edit.txt": "three\n", "keep.txt": "changed\n", "new.txt": "new\n"})
			},
			want: []string{"M\tedit.txt"}, file: "edit.txt", content: "two",
		},
		"staged and unstaged": {
			prepare: func(t *testing.T, repo string) {
				writeRepositoryFiles(t, repo, map[string]string{"edit.txt": "two\n"})
				checkoutGit(t, repo, "add", "edit.txt")
				writeRepositoryFiles(t, repo, map[string]string{"edit.txt": "three\n", "keep.txt": "changed\n"})
			},
			want: []string{"M\tedit.txt", "M\tkeep.txt"}, file: "edit.txt", content: "three",
		},
		"unstaged": {
			prepare: func(t *testing.T, repo string) {
				writeRepositoryFiles(t, repo, map[string]string{"edit.txt": "two\n"})
			},
			want: []string{"M\tedit.txt"}, file: "edit.txt", content: "two",
		},
		"untracked": {
			prepare: func(t *testing.T, repo string) {
				writeRepositoryFiles(t, repo, map[string]string{"new.txt": "new\n"})
			},
			want: []string{"A\tnew.txt"}, file: "new.txt", content: "new",
		},
		"ignored left out": {
			prepare: func(t *testing.T, repo string) {
				writeRepositoryFiles(t, repo, map[string]string{"debug.log": "noise\n", "new.txt": "new\n"})
			},
			want: []string{"A\tnew.txt"},
		},
		"deleted": {
			prepare: func(t *testing.T, repo string) {
				if err := os.Remove(filepath.Join(repo, "gone.txt")); err != nil {
					t.Fatal(err)
				}
			},
			want: []string{"D\tgone.txt"},
		},
		"rename": {
			prepare: func(t *testing.T, repo string) {
				if err := os.Rename(filepath.Join(repo, "old.txt"), filepath.Join(repo, "moved.txt")); err != nil {
					t.Fatal(err)
				}
			},
			want: []string{"R100\told.txt\tmoved.txt"}, file: "moved.txt", content: "moved content",
		},
		"binary": {
			prepare: func(t *testing.T, repo string) {
				writeRepositoryFiles(t, repo, map[string]string{"image.bin": binary})
			},
			want: []string{"A\timage.bin"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			repo := uncommittedRepository(t)
			head := checkoutGit(t, repo, "rev-parse", "HEAD")
			test.prepare(t, repo)
			status := checkoutGit(t, repo, "status", "--porcelain")
			change := buildChange(t, repo, test.staged)
			if change.base != head || len(change.head) != len(head) || change.head == head {
				t.Fatalf("change %s..%s, want HEAD %s against a new commit", change.base, change.head, head)
			}
			if parent := changeGit(t, repo, change, "rev-parse", change.head+"^"); parent != head {
				t.Fatalf("the built commit's parent is %s, want HEAD %s", parent, head)
			}
			changes := strings.Split(changeGit(t, repo, change, "diff-tree", "-r", "-M", "--name-status", change.base, change.head), "\n")
			if !slices.Equal(changes, test.want) {
				t.Fatalf("changes %q, want %q", changes, test.want)
			}
			if test.file != "" {
				if got := changeGit(t, repo, change, "cat-file", "blob", change.head+":"+test.file); got != test.content {
					t.Fatalf("%s holds %q, want %q", test.file, got, test.content)
				}
			}
			if name == "binary" {
				if built, stored := changeGit(t, repo, change, "rev-parse", change.head+":image.bin"), checkoutGit(t, repo, "hash-object", "--no-filters", "image.bin"); built != stored {
					t.Fatalf("the binary file is %s in the commit, want %s", built, stored)
				}
			}
			if checkoutGit(t, repo, "status", "--porcelain") != status || checkoutGit(t, repo, "rev-parse", "HEAD") != head {
				t.Fatal("the build changed the index, the working tree or HEAD")
			}
		})
	}
}

// Without changes, or without staged ones for --staged, nothing is built and
// no folder is left.
func TestAnEmptyChangeBuildsNothing(t *testing.T) {
	repo := uncommittedRepository(t)
	dir := t.TempDir()
	for _, test := range []struct {
		staged bool
		want   string
	}{
		{false, "there are no uncommitted changes to review. Nothing was sent."},
		{true, "nothing is staged, so there is nothing to review."},
	} {
		if test.staged {
			writeRepositoryFiles(t, repo, map[string]string{"edit.txt": "two\n"})
		}
		change, code, problem := buildUncommittedChange(t.Context(), repo, dir, test.staged)
		if change != nil || code != 3 || !strings.HasPrefix(problem, test.want) {
			t.Fatalf("staged %v: %v, exit %d, %q", test.staged, change, code, problem)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("the setup folder holds %v (%v)", entries, err)
	}
	none := kindRepository(t, "main")
	writeRepositoryFiles(t, none, map[string]string{"new.txt": "new\n"})
	if _, code, problem := buildUncommittedChange(t.Context(), none, dir, false); code != 3 || !strings.Contains(problem, "no commits yet") {
		t.Fatalf("without a commit: exit %d, %q", code, problem)
	}
}

// gitFolderState is the name, size, mode and modification time of every
// entry under a repository's .git folder.
func gitFolderState(t *testing.T, repo string) []string {
	t.Helper()
	var state []string
	err := filepath.WalkDir(filepath.Join(repo, ".git"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		state = append(state, fmt.Sprintf("%s %d %v %d", path, info.Size(), info.Mode(), info.ModTime().UnixNano()))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// A build writes nothing under .git, not even a newer time on an object it
// finds there, and its folder is private and goes when it is removed.
func TestABuildLeavesGitUntouched(t *testing.T) {
	repo := uncommittedRepository(t)
	checkoutGit(t, repo, "gc", "-q")
	writeRepositoryFiles(t, repo, map[string]string{"edit.txt": "two\n", "new.txt": "new\n"})
	checkoutGit(t, repo, "add", "edit.txt")
	writeRepositoryFiles(t, repo, map[string]string{"keep.txt": "one\n"})
	if err := os.Rename(filepath.Join(repo, "old.txt"), filepath.Join(repo, "moved.txt")); err != nil {
		t.Fatal(err)
	}
	before := gitFolderState(t, repo)
	// The file times must be able to differ from those before.
	time.Sleep(20 * time.Millisecond)
	dir := t.TempDir()
	for _, staged := range []bool{false, true} {
		change, _, problem := buildUncommittedChange(t.Context(), repo, dir, staged)
		if problem != "" {
			t.Fatal(problem)
		}
		info, err := os.Stat(change.folder)
		if err != nil || filepath.Dir(change.folder) != dir || info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("build folder %s: %v %v", change.folder, info, err)
		}
		change.remove()
		if _, err := os.Stat(change.folder); !os.IsNotExist(err) {
			t.Fatalf("the build folder is still there: %v", err)
		}
	}
	if after := gitFolderState(t, repo); !slices.Equal(before, after) {
		t.Fatalf(".git changed:\nbefore %q\nafter  %q", before, after)
	}
}

// The same files give the same commit, whatever their times; other content
// gives another. The commit has a fixed author, committer and message and
// HEAD's commit time.
// A sparse index holds the folders outside the sparse checkout as trees. The
// build still holds the change alone and leaves .git as it was.
func TestABuildReadsASparseIndex(t *testing.T) {
	repo := uncommittedRepository(t)
	for _, folder := range []string{"in", "out"} {
		if err := os.Mkdir(filepath.Join(repo, folder), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeRepositoryFiles(t, repo, map[string]string{"in/a.txt": "a\n", "out/b.txt": "b\n"})
	checkoutGit(t, repo, "add", "-A")
	checkoutGit(t, repo, "commit", "-q", "-m", "folders")
	checkoutGit(t, repo, "sparse-checkout", "init", "--cone", "--sparse-index")
	checkoutGit(t, repo, "sparse-checkout", "set", "in")
	writeRepositoryFiles(t, repo, map[string]string{"in/a.txt": "changed\n"})
	before := gitFolderState(t, repo)
	time.Sleep(20 * time.Millisecond)
	for _, staged := range []bool{false, true} {
		if staged {
			checkoutGit(t, repo, "add", "in/a.txt")
			before = gitFolderState(t, repo)
		}
		change := buildChange(t, repo, staged)
		if got := changeGit(t, repo, change, "diff", "--name-status", "--no-renames", change.base, change.head); got != "M\tin/a.txt" {
			t.Fatalf("staged=%v: the built commit changes %q", staged, got)
		}
		if after := gitFolderState(t, repo); !slices.Equal(before, after) {
			t.Fatalf("staged=%v: .git changed:\nbefore %q\nafter  %q", staged, before, after)
		}
	}
}

func TestTheBuiltCommitIsDeterministic(t *testing.T) {
	repo := uncommittedRepository(t)
	writeRepositoryFiles(t, repo, map[string]string{"edit.txt": "two\n", "new.txt": "new\n"})
	first := buildChange(t, repo, false)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(repo, "edit.txt"), later, later); err != nil {
		t.Fatal(err)
	}
	if again := buildChange(t, repo, false); again.head != first.head {
		t.Fatalf("the same files built %s and %s", first.head, again.head)
	}
	when := checkoutGit(t, repo, "log", "-1", "--format=%ct", "HEAD")
	object := changeGit(t, repo, first, "cat-file", "commit", first.head)
	for _, want := range []string{"\nauthor Da Yu <uncommitted@da-yu.invalid> " + when + " +0000\n", "\ncommitter Da Yu <uncommitted@da-yu.invalid> " + when + " +0000\n", "\n\nUncommitted changes"} {
		if !strings.Contains(object, want) {
			t.Fatalf("the commit lacks %q:\n%s", want, object)
		}
	}
	writeRepositoryFiles(t, repo, map[string]string{"edit.txt": "three\n"})
	if other := buildChange(t, repo, false); other.head == first.head {
		t.Fatal("other content built the same commit")
	}
}

// No filter the repository's configuration defines runs, whatever its name,
// and the files are stored as they are, even for a required filter.
func TestABuildRunsNoFilter(t *testing.T) {
	repo := uncommittedRepository(t)
	writeRepositoryFiles(t, repo, map[string]string{".gitattributes": "*.txt filter=up.per\n*.dat filter=long\n"})
	checkoutGit(t, repo, "add", ".gitattributes")
	checkoutGit(t, repo, "commit", "-q", "-m", "attributes")
	markers := t.TempDir()
	clean, process := filepath.Join(markers, "clean"), filepath.Join(markers, "process")
	// Git runs a filter through the shell, so the marker is written without
	// any program on PATH.
	checkoutGit(t, repo, "config", "filter.up.per.clean", fmt.Sprintf("echo ran > '%s'; tr a-z A-Z", clean))
	checkoutGit(t, repo, "config", "filter.up.per.required", "true")
	checkoutGit(t, repo, "config", "filter.long.process", fmt.Sprintf("echo ran > '%s'", process))
	checkoutGit(t, repo, "config", "filter.long.required", "true")
	writeRepositoryFiles(t, repo, map[string]string{"edit.txt": "lower case\n", "data.dat": "raw\n"})
	if !hasUncommittedChanges(t.Context(), repo) {
		t.Fatal("the changes were not seen")
	}
	change := buildChange(t, repo, false)
	for file, want := range map[string]string{"edit.txt": "lower case", "data.dat": "raw"} {
		if got := changeGit(t, repo, change, "cat-file", "blob", change.head+":"+file); got != want {
			t.Fatalf("%s holds %q, want %q", file, got, want)
		}
	}
	for _, marker := range []string{clean, process} {
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("a filter ran: %s (%v)", marker, err)
		}
	}
}

// filterOverrides switch off every filter named, with any characters in its
// name, and nothing else.
func TestFilterOverridesSwitchOffEveryFilter(t *testing.T) {
	names := "core.bare\x00filter.lfs.clean\x00filter.lfs.smudge\x00filter.a=b.c.process\x00filter.clean\x00remote.origin.url\x00"
	got, err := filterOverrides(names)
	want := []string{"GIT_CONFIG_COUNT=6",
		"GIT_CONFIG_KEY_0=filter.lfs.clean", "GIT_CONFIG_VALUE_0=", "GIT_CONFIG_KEY_1=filter.lfs.process", "GIT_CONFIG_VALUE_1=", "GIT_CONFIG_KEY_2=filter.lfs.required", "GIT_CONFIG_VALUE_2=false",
		"GIT_CONFIG_KEY_3=filter.a=b.c.clean", "GIT_CONFIG_VALUE_3=", "GIT_CONFIG_KEY_4=filter.a=b.c.process", "GIT_CONFIG_VALUE_4=", "GIT_CONFIG_KEY_5=filter.a=b.c.required", "GIT_CONFIG_VALUE_5=false"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("overrides %q, %v; want %q", got, err, want)
	}
	if got, err := filterOverrides("core.bare\x00"); err != nil || got != nil {
		t.Fatalf("without filters: %q, %v", got, err)
	}
	many := ""
	for index := range maxFilters + 1 {
		many += fmt.Sprintf("filter.f%d.clean\x00", index)
	}
	if _, err := filterOverrides(many); err == nil {
		t.Fatal("more filters than the bound were switched off")
	}
}

// A change over the review's bounds is refused before Git adds anything.
func TestABuildRefusesChangesOverTheBounds(t *testing.T) {
	repo := uncommittedRepository(t)
	for index := range changecodec.MaxChangedEntries + 1 {
		writeRepositoryFiles(t, repo, map[string]string{fmt.Sprintf("new%d.txt", index): "x\n"})
	}
	dir := t.TempDir()
	if _, code, problem := buildUncommittedChange(t.Context(), repo, dir, false); code != 3 || !strings.Contains(problem, "more than 4096 files") {
		t.Fatalf("too many files: exit %d, %q", code, problem)
	}
	large := uncommittedRepository(t)
	file, err := os.Create(filepath.Join(large, "large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(maxUncommittedBytes + 1); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, code, problem := buildUncommittedChange(t.Context(), large, dir, false); code != 3 || !strings.Contains(problem, "more than 256 MiB") {
		t.Fatalf("too large: exit %d, %q", code, problem)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("the setup folder holds %v (%v)", entries, err)
	}
}

// A folder a killed review left is removed by a later build; a recent one,
// which may belong to a review still running, stays.
func TestStaleBuildFoldersAreRemoved(t *testing.T) {
	dir := t.TempDir()
	stale, recent := filepath.Join(dir, uncommittedFolderPrefix+"stale"), filepath.Join(dir, uncommittedFolderPrefix+"recent")
	for _, folder := range []string{stale, recent} {
		if err := os.MkdirAll(filepath.Join(folder, "objects"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * staleBuildAge)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	removeStaleBuildFolders(dir)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("the stale folder stayed: %v", err)
	}
	if _, err := os.Stat(recent); err != nil {
		t.Fatalf("the recent folder went: %v", err)
	}
}

// uncommittedCheckout is the checkout of latestChangeCheckout with its last
// commit undone: the change the remote fixture expects is in the working
// tree, not committed.
func uncommittedCheckout(t *testing.T) (checkout, dir string) {
	t.Helper()
	checkout = latestChangeCheckout(t)
	dir = latestChangeSetup(t, checkout)
	checkoutGit(t, checkout, "reset", "-q", "HEAD~1")
	return checkout, dir
}

// buildFolders are the build folders left in a setup folder.
func buildFolders(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var folders []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), uncommittedFolderPrefix) {
			folders = append(folders, entry.Name())
		}
	}
	return folders
}

// --uncommitted reviews the working tree against HEAD: the record keeps the
// kind and the built head, the built commit's message is not sent as the
// author's intent, nothing is written into the repository, and the build
// folder goes. A discussion of the review runs while the files are as they
// were, and is refused once they change.
func TestReviewUncommittedChangesAndDiscussThem(t *testing.T) {
	checkout, dir := uncommittedCheckout(t)
	head := checkoutGit(t, checkout, "rev-parse", "HEAD")
	objects, status := gitObjects(t, checkout), checkoutGit(t, checkout, "status", "--porcelain")
	transport := latestFixtureTransport(t)
	code, stdout, stderr := runReviewCommand(t, checkout, "--uncommitted", "--no-checks")
	if code != 4 || len(transport.requests) != 2 || !strings.HasPrefix(stdout, "status: findings\n") {
		t.Fatalf("yu review --uncommitted: exit=%d requests=%v\nstdout:\n%s\nstderr:\n%s", code, transport.requests, stdout, stderr)
	}
	for _, want := range []string{"Reviewing: your staged, unstaged and untracked changes against HEAD", "Base: " + initShort(head) + " (HEAD)", "Head: uncommitted changes (", "Changes: 1 file changed"} {
		if !initHas(stderr, want) {
			t.Fatalf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	if initHas(stderr, "add --uncommitted") {
		t.Fatalf("a review of uncommitted changes suggests --uncommitted:\n%s", stderr)
	}
	for _, payload := range transport.payloads {
		if strings.Contains(payload, uncommittedMessage) {
			t.Fatal("the built commit's message was sent as stated intent")
		}
	}
	records := readReviewHistory(dir)
	if len(records) != 1 || records[0].Review.Kind != reviewKindUncommitted || records[0].Review.Base != head || len(records[0].Review.Head) != len(head) || records[0].Review.Head == head {
		t.Fatalf("history %+v", records)
	}
	if !slices.Equal(gitObjects(t, checkout), objects) || checkoutGit(t, checkout, "status", "--porcelain") != status {
		t.Fatal("the review wrote into the repository")
	}
	if folders := buildFolders(t, dir); len(folders) != 0 {
		t.Fatalf("build folders left: %v", folders)
	}

	if code, stdout, stderr := runDiscussCommand(t, checkout, "--finding", "1", "Why does a zero matter?"); code != 0 || !strings.Contains(stdout, "Verdict: the finding stands.") {
		t.Fatalf("discussion of the same files: exit=%d\n%s\n%s", code, stdout, stderr)
	}
	writeRepositoryFiles(t, checkout, map[string]string{"caller.go": "package p\nfunc Consume() int { return Changed(1) }\n"})
	sent := len(transport.requests)
	code, _, stderr = runDiscussCommand(t, checkout, "--finding", "1", "And now?")
	if code != 3 || !strings.Contains(stderr, "yu discuss: the files changed since that review; review again. Nothing was sent.") || !strings.Contains(stderr, "-> yu review --uncommitted") || len(transport.requests) != sent {
		t.Fatalf("discussion after an edit: exit=%d, %d requests\n%s", code, len(transport.requests)-sent, stderr)
	}
	if folders := buildFolders(t, dir); len(folders) != 0 {
		t.Fatalf("build folders left: %v", folders)
	}
}

// --staged reviews the index alone; with nothing staged, or with no change at
// all, nothing is sent.
func TestReviewStagedChanges(t *testing.T) {
	checkout, dir := uncommittedCheckout(t)
	transport := latestFixtureTransport(t)
	code, _, stderr := runReviewCommand(t, checkout, "--staged", "--no-checks")
	if code != 3 || !initHas(stderr, "Nothing is staged, so there is nothing to review. Nothing was sent.") || len(transport.requests) != 0 {
		t.Fatalf("nothing staged: exit=%d\n%s", code, stderr)
	}
	checkoutGit(t, checkout, "add", "a.go")
	code, _, stderr = runReviewCommand(t, checkout, "--staged", "--no-checks")
	if code != 4 || len(transport.requests) != 2 || !initHas(stderr, "Reviewing: your staged changes against HEAD") || !initHas(stderr, "Head: staged changes (") {
		t.Fatalf("staged: exit=%d requests=%v\n%s", code, transport.requests, stderr)
	}
	if records := readReviewHistory(dir); len(records) != 1 || records[0].Review.Kind != reviewKindStaged {
		t.Fatalf("history %+v", records)
	}
	checkoutGit(t, checkout, "commit", "-q", "-m", "change")
	code, _, stderr = runReviewCommand(t, checkout, "--uncommitted", "--no-checks")
	if code != 3 || !initHas(stderr, "There are no uncommitted changes to review. Nothing was sent.") || len(transport.requests) != 2 {
		t.Fatalf("no changes: exit=%d\n%s", code, stderr)
	}
	if folders := buildFolders(t, dir); len(folders) != 0 {
		t.Fatalf("build folders left: %v", folders)
	}
}

func TestTheIndexCopyKeepsItsModificationTime(t *testing.T) {
	dir := t.TempDir()
	index, copied := filepath.Join(dir, "index"), filepath.Join(dir, "copy")
	if err := os.WriteFile(index, []byte("index"), 0o600); err != nil {
		t.Fatal(err)
	}
	written := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(index, written, written); err != nil {
		t.Fatal(err)
	}
	if found, err := copyIndex(index, copied); err != nil || !found {
		t.Fatalf("copyIndex: found=%v, %v", found, err)
	}
	info, err := os.Stat(copied)
	if err != nil || !info.ModTime().Equal(written) {
		t.Fatalf("the copy was modified at %v, want %v (%v)", info.ModTime(), written, err)
	}
}
