package scm

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/internal/evidence"
)

// maxTreeFilesBytes bounds the blob bytes one ReadTreeFiles call returns.
const maxTreeFilesBytes = 16 << 20

// errLocalGitPayloadLimit identifies an object read refused because the
// object is larger than the read allows. A loose object's header gives its
// size before its payload is read, and a packed object stops inflating at
// the bound.
var errLocalGitPayloadLimit = errors.New("Git object is larger than the read allows")

// payloadLimitError is err marked as a refused read of an object over its
// payload bound. It still classifies as err.
type payloadLimitError struct{ err error }

func (e payloadLimitError) Error() string   { return e.err.Error() }
func (e payloadLimitError) Unwrap() []error { return []error{e.err, errLocalGitPayloadLimit} }

// localGitBoundedReader reads one object of a type within a payload bound.
type localGitBoundedReader interface {
	readGitObject(ctx context.Context, algorithm evidence.RevisionAlgorithm, digest, expectedType string, maxPayloadBytes int64) ([]byte, error)
}

// ReadTreeFiles reads, in one acquisition, the regular and executable files
// of a commit's tree that sit directly in one of dirs ("" is the top folder)
// and whose path selected accepts, and returns their contents by path. A
// file larger than maxFileBytes is not read past that bound: its path is
// returned in oversized, in path order within each folder, instead. Only the
// trees on the way to dirs are read. A folder that is absent, or is not a
// folder, holds no files. Every object read is verified against its ID, and
// files past maxTreeFilesBytes in all fail the read with
// LocalGitRevisionResourceLimit.
func (s *LocalGitObjectStore) ReadTreeFiles(ctx context.Context, revision evidence.RevisionIdentity, dirs []string, selected func(path string) bool, maxFileBytes int) (files map[string][]byte, oversized []string, err error) {
	canonical, err := evidence.NewRevisionIdentity(revision.Kind(), revision.Algorithm(), revision.Digest())
	if err != nil || !revisionIdentityValuesEqual(revision, canonical) || selected == nil || maxFileBytes <= 0 {
		return nil, nil, LocalGitRevisionInvalidGraph
	}
	files = map[string][]byte{}
	err = s.withScopedObjectReader(ctx, func(reader localGitObjectReader) error {
		bounded, ok := reader.(localGitBoundedReader)
		if !ok {
			return LocalGitRevisionInvalidGraph
		}
		commitContent, err := reader.ReadCommit(ctx, canonical)
		if err != nil {
			return classifyLocalGitObjectRead(err)
		}
		verification, err := evidence.VerifyGitCommitObject(canonical, commitContent)
		if err != nil {
			return LocalGitRevisionInvalidGraph
		}
		commit, err := evidence.ParseVerifiedGitCommit(canonical, verification, commitContent)
		if err != nil || commit.TreeAlgorithm() != canonical.Algorithm() {
			return LocalGitRevisionInvalidGraph
		}
		total := 0
		for _, dir := range dirs {
			entries, err := treeEntriesAt(ctx, reader, canonical.Algorithm(), commit.TreeDigest(), dir)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				path := string(entry.name)
				if dir != "" {
					path = dir + "/" + path
				}
				if _, seen := files[path]; seen || slices.Contains(oversized, path) || entry.mode != evidence.GitTreeModeRegular && entry.mode != evidence.GitTreeModeExecutable || !selected(path) {
					continue
				}
				content, err := bounded.readGitObject(ctx, canonical.Algorithm(), entry.digest, "blob", int64(maxFileBytes))
				if errors.Is(err, errLocalGitPayloadLimit) && ctx.Err() == nil {
					oversized = append(oversized, path)
					continue
				}
				if err != nil {
					return classifyLocalGitObjectRead(err)
				}
				if total += len(content); total > maxTreeFilesBytes {
					return LocalGitRevisionResourceLimit
				}
				files[path] = content
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return files, oversized, nil
}

// treeEntriesAt returns the entries of the folder dir under the tree root,
// or none when dir is absent or not a folder.
func treeEntriesAt(ctx context.Context, reader localGitObjectReader, algorithm evidence.RevisionAlgorithm, root, dir string) ([]localGitTreeEntry, error) {
	read := func(digest string) ([]localGitTreeEntry, error) {
		content, err := reader.ReadTree(ctx, algorithm, digest)
		if err != nil {
			return nil, classifyLocalGitObjectRead(err)
		}
		return parseLocalGitTreeEntries(ctx, content, algorithm, maxLocalGitRevisionEntries)
	}
	entries, err := read(root)
	if err != nil || dir == "" {
		return entries, err
	}
	names := strings.Split(dir, "/")
	if len(names) > maxLocalGitRevisionDepth {
		return nil, nil
	}
	for _, name := range names {
		found := false
		for _, entry := range entries {
			if string(entry.name) == name && entry.mode == evidence.GitTreeModeDirectory {
				if entries, err = read(entry.digest); err != nil {
					return nil, err
				}
				found = true
				break
			}
		}
		if !found {
			return nil, nil
		}
	}
	return entries, nil
}
