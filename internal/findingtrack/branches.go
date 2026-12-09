package findingtrack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/georgejieh/da-yu/internal/reviewapp"
)

// The branch file, branches.json, keeps for each branch the last review that
// finished and covered the whole change, so that a later review can cover
// only the commits since. It is read as strictly as findings.json.
const (
	BranchContract      = "da-yu/branch-reviews"
	branchSchemaVersion = 1
	// MaxBranches bounds the branches kept; the oldest review goes first.
	MaxBranches = 200
	// MaxBranchBytes bounds the file, as the protected write does.
	MaxBranchBytes = 4 << 20

	maxBranchNameBytes = 1024
)

// BranchReview is the last review of a branch that a later review can build
// on: the branch's full name as Git gives it, the head it reviewed, the merge
// base with the default branch, the digests of the routes and the review
// config it used, when it ran, and the keys of the findings open or ignored
// on the branch after it.
type BranchReview struct {
	Branch       string    `json:"branch"`
	Head         string    `json:"head"`
	MergeBase    string    `json:"merge_base"`
	RoutesDigest string    `json:"routes_digest"`
	ConfigDigest string    `json:"config_digest"`
	At           time.Time `json:"at"`
	Open         []string  `json:"open"`
}

type branchFile struct {
	Contract string         `json:"contract"`
	Version  int            `json:"schema_version"`
	Branches []BranchReview `json:"branches"`
}

// DecodeBranches reads a branch file. A JSON error names its line.
func DecodeBranches(content []byte) ([]BranchReview, error) {
	if len(content) > MaxBranchBytes {
		return nil, fmt.Errorf("larger than %d bytes", MaxBranchBytes)
	}
	var file branchFile
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return nil, withLine(content, err)
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return nil, errors.New("more than one JSON document")
	}
	if file.Contract != BranchContract || file.Version != branchSchemaVersion {
		return nil, fmt.Errorf("not a %s file of schema version %d", BranchContract, branchSchemaVersion)
	}
	if len(file.Branches) > MaxBranches {
		return nil, fmt.Errorf("more than %d branches", MaxBranches)
	}
	names := map[string]bool{}
	for index, value := range file.Branches {
		if err := value.valid(); err != nil {
			return nil, fmt.Errorf("branch %d: %w", index+1, err)
		}
		if names[value.Branch] {
			return nil, fmt.Errorf("branch %d: %s is listed twice", index+1, value.Branch)
		}
		names[value.Branch] = true
	}
	if file.Branches == nil {
		file.Branches = []BranchReview{}
	}
	return file.Branches, nil
}

// EncodeBranches writes the branches as a branch file, dropping the oldest
// reviews beyond the bounds.
func EncodeBranches(branches []BranchReview) ([]byte, error) {
	kept := append([]BranchReview{}, branches...)
	slices.SortStableFunc(kept, func(a, b BranchReview) int { return b.At.Compare(a.At) })
	kept = kept[:min(len(kept), MaxBranches)]
	for {
		encoded, err := json.MarshalIndent(branchFile{Contract: BranchContract, Version: branchSchemaVersion, Branches: kept}, "", "  ")
		if err != nil {
			return nil, err
		}
		if len(encoded)+1 <= MaxBranchBytes {
			return append(encoded, '\n'), nil
		}
		kept = kept[:len(kept)-max(1, len(kept)/16)]
	}
}

// RecordBranch replaces the branch's review with review. The reviews of
// other branches are kept, even of branches this checkout does not have, as
// every clone of the repository shares the file; EncodeBranches bounds them.
func RecordBranch(branches []BranchReview, review BranchReview) []BranchReview {
	kept := slices.DeleteFunc(slices.Clone(branches), func(value BranchReview) bool { return value.Branch == review.Branch })
	return append(kept, review)
}

// ValidBranchName reports whether the file can keep a branch's name.
func ValidBranchName(name string) bool {
	return name != "" && validText(name, maxBranchNameBytes)
}

// Branch is the review of branch, if one is kept.
func Branch(branches []BranchReview, branch string) (BranchReview, bool) {
	index := slices.IndexFunc(branches, func(value BranchReview) bool { return value.Branch == branch })
	if index < 0 {
		return BranchReview{}, false
	}
	return branches[index], true
}

// valid checks a branch review against the bounds the file reads back.
func (b BranchReview) valid() error {
	switch {
	case !ValidBranchName(b.Branch):
		return errors.New("the branch name is empty, too long or not UTF-8")
	case !commitPattern.MatchString(b.Head) || !commitPattern.MatchString(b.MergeBase):
		return errors.New("head or merge_base is not a commit")
	case !hashPattern.MatchString(b.RoutesDigest) || !hashPattern.MatchString(b.ConfigDigest):
		return errors.New("routes_digest or config_digest is not 64 lowercase hex digits")
	case b.At.IsZero():
		return errors.New("at is missing")
	case b.Open == nil || len(b.Open) > MaxFindings:
		return fmt.Errorf("open is missing or lists more than %d keys", MaxFindings)
	}
	keys := map[string]bool{}
	for _, key := range b.Open {
		if !reviewapp.ValidFindingKey(key) || keys[key] {
			return errors.New("open lists a key that is not F- and 12 lowercase hex digits, or lists one twice")
		}
		keys[key] = true
	}
	return nil
}
