package scm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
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
	files, err := store.ReadTreeFiles(context.Background(), revision, []string{"", ".github", "AGENTS.md", "missing/deeper"}, func(path string) bool { return path != "z" && path != ".github/x" })
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]byte{".github/copilot-instructions.md": []byte("github notes\n"), "AGENTS.md": []byte("root notes\n"), "run.sh": []byte("#!/bin/sh\n")}
	if !reflect.DeepEqual(files, want) {
		t.Fatalf("files = %q", files)
	}

	if _, err := store.ReadTreeFiles(context.Background(), revision, []string{""}, func(string) bool { return true }); !errors.Is(err, LocalGitRevisionObjectUnavailable) {
		t.Fatalf("a selected missing blob: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.ReadTreeFiles(ctx, revision, []string{""}, func(string) bool { return false }); err == nil {
		t.Fatal("a canceled read succeeded")
	}
}
