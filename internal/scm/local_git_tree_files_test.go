package scm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/evidence"
)

func TestReadTreeFilesReadsSelectedFilesOfTheNamedFolders(t *testing.T) {
	directory, store := newLocalGitObjectStoreFixture(t)
	algorithm := evidence.RevisionAlgorithmSHA1
	instructions := writeLooseObject(t, directory, algorithm, "blob", []byte("github notes\n"))
	agents := writeLooseObject(t, directory, algorithm, "blob", []byte("root notes\n"))
	script := writeLooseObject(t, directory, algorithm, "blob", []byte("#!/bin/sh\n"))
	missing := fmt.Sprintf("%040d", 7)
	child := writeLooseObject(t, directory, algorithm, "tree", append(localTreeEntry(t, algorithm, evidence.GitTreeModeRegular, []byte("copilot-instructions.md"), instructions), localTreeEntry(t, algorithm, evidence.GitTreeModeRegular, []byte("x"), missing)...))
	root := localTreeEntry(t, algorithm, evidence.GitTreeModeDirectory, []byte(".github"), child)
	root = append(root, localTreeEntry(t, algorithm, evidence.GitTreeModeRegular, []byte("AGENTS.md"), agents)...)
	root = append(root, localTreeEntry(t, algorithm, evidence.GitTreeModeSymlink, []byte("CLAUDE.md"), agents)...)
	root = append(root, localTreeEntry(t, algorithm, evidence.GitTreeModeExecutable, []byte("run.sh"), script)...)
	root = append(root, localTreeEntry(t, algorithm, evidence.GitTreeModeRegular, []byte("z"), missing)...)
	revision := writeLocalRevision(t, directory, algorithm, root)

	// A missing blob that is not selected is never read; a file named as a
	// folder and an absent folder hold nothing.
	files, oversized, err := store.ReadTreeFiles(context.Background(), revision, []string{"", ".github", "AGENTS.md", "missing/deeper"}, func(path string) bool { return path != "z" && path != ".github/x" }, 1<<10)
	if err != nil || len(oversized) != 0 {
		t.Fatal(oversized, err)
	}
	want := map[string][]byte{".github/copilot-instructions.md": []byte("github notes\n"), "AGENTS.md": []byte("root notes\n"), "run.sh": []byte("#!/bin/sh\n")}
	if !reflect.DeepEqual(files, want) {
		t.Fatalf("files = %q", files)
	}

	if _, _, err := store.ReadTreeFiles(context.Background(), revision, []string{""}, func(string) bool { return true }, 1<<10); !errors.Is(err, LocalGitRevisionObjectUnavailable) {
		t.Fatalf("a selected missing blob: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := store.ReadTreeFiles(ctx, revision, []string{""}, func(string) bool { return false }, 1<<10); err == nil {
		t.Fatal("a canceled read succeeded")
	}
}

// A file over the per-file bound is returned as oversized, not read, and the
// other files are still read.
func TestReadTreeFilesSkipsAFileOverThePerFileBound(t *testing.T) {
	directory, store := newLocalGitObjectStoreFixture(t)
	algorithm := evidence.RevisionAlgorithmSHA1
	small := writeLooseObject(t, directory, algorithm, "blob", []byte("small\n"))
	large := writeLooseObject(t, directory, algorithm, "blob", []byte(strings.Repeat("x", 2<<10)))
	root := localTreeEntry(t, algorithm, evidence.GitTreeModeRegular, []byte("a.md"), small)
	root = append(root, localTreeEntry(t, algorithm, evidence.GitTreeModeRegular, []byte("b.md"), large)...)
	root = append(root, localTreeEntry(t, algorithm, evidence.GitTreeModeRegular, []byte("c.md"), small)...)
	revision := writeLocalRevision(t, directory, algorithm, root)
	files, oversized, err := store.ReadTreeFiles(context.Background(), revision, []string{""}, func(string) bool { return true }, 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(oversized, []string{"b.md"}) || !reflect.DeepEqual(files, map[string][]byte{"a.md": []byte("small\n"), "c.md": []byte("small\n")}) {
		t.Fatalf("files = %q, oversized = %q", files, oversized)
	}
}
