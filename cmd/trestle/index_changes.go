package main

import (
	"context"
	"io"
	"slices"

	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/repoarch"
	"github.com/georgejieh/open-trestle/repoindex"
)

// maxDiffBytes bounds the blob bytes a dependents query reads to find
// changed lines; a modified file past it counts as changed throughout.
const maxDiffBytes = 256 << 20

// runIndexDependents computes the dependents of the change from --base to
// --commit: the changed lines come from a diff of each modified file's base
// and head blobs.
func runIndexDependents(ctx context.Context, s *indexSession, f indexFlags, head *repoindex.Graph, stdout, stderr io.Writer) int {
	baseRevision, err := s.commit(ctx, f.base)
	if err != nil {
		return indexFail(stderr, 2, "--base: %v", err)
	}
	base, err := s.ensureIndexed(ctx, baseRevision, stderr)
	if err != nil {
		return indexFail(stderr, 1, "%v", err)
	}
	changes, err := s.changes(ctx, baseRevision, base, head)
	if err != nil {
		return indexFail(stderr, 1, "the change could not be read: %v", err)
	}
	return writeIndexJSON(stdout, stderr, repoindex.Dependents(head, base, changes, repoindex.DefaultDependentsLimits()))
}

// boundariesResult is the answer of `trestle index query boundaries`. The
// incomplete reasons are those of both maps.
type boundariesResult struct {
	Commit           string                     `json:"commit"`
	Base             string                     `json:"base"`
	Complete         bool                       `json:"complete"`
	Incomplete       []string                   `json:"incomplete"`
	Breaches         []repoarch.Breach          `json:"breaches"`
	DirectionChanges []repoarch.DirectionChange `json:"direction_changes"`
}

// runIndexBoundaries prints the boundary breaches of --commit and the module
// edges that changed direction since --base.
func runIndexBoundaries(ctx context.Context, s *indexSession, f indexFlags, head *repoindex.Graph, stdout, stderr io.Writer) int {
	baseRevision, err := s.commit(ctx, f.base)
	if err != nil {
		return indexFail(stderr, 2, "--base: %v", err)
	}
	base, err := s.ensureIndexed(ctx, baseRevision, stderr)
	if err != nil {
		return indexFail(stderr, 1, "%v", err)
	}
	headMap, err := commitMap(ctx, s, head)
	if err != nil {
		return indexFail(stderr, 1, "a file of the commit could not be read: %v", err)
	}
	baseMap, err := commitMap(ctx, s, base)
	if err != nil {
		return indexFail(stderr, 1, "a file of the base could not be read: %v", err)
	}
	incomplete := append(append([]string{}, headMap.Incomplete...), baseMap.Incomplete...)
	slices.Sort(incomplete)
	return writeIndexJSON(stdout, stderr, boundariesResult{Commit: headMap.Commit, Base: baseMap.Commit, Complete: headMap.Complete && baseMap.Complete,
		Incomplete: slices.Compact(incomplete), Breaches: headMap.Breaches, DirectionChanges: repoarch.DirectionChanges(baseMap, headMap)})
}

// changes compares two indexed snapshots and narrows each modified file to
// its changed lines.
func (s *indexSession) changes(ctx context.Context, revision evidence.RevisionIdentity, base, head *repoindex.Graph) ([]repoindex.Change, error) {
	changes, pairs := repoindex.ChangedFiles(base.Files(), head.Files())
	tree, err := repoindex.NewGitTree(s.store, revision)
	if err != nil {
		return nil, err
	}
	if err := repoindex.DiffChanges(ctx, tree, changes, pairs, maxDiffBytes); err != nil {
		return nil, err
	}
	repoindex.SortChanges(changes)
	return changes, nil
}
