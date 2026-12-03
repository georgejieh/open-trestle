// Package findingtrack gives each confirmed finding of a repository a key
// that later reviews keep, and tracks whether each finding is still
// reported. It matches a review's findings to the tracked ones from plain
// inputs: it reads no file, Git object or index itself.
//
// A key is assigned when a finding is first seen and is never derived from
// its wording. A later finding takes a tracked finding's key only when the
// two are at one place (the tracked lines mapped to the new head overlap
// it, or both sit in the same innermost declaration) and say related
// things, or when anywhere in the same file they say near-identical things,
// always with compatible categories. Every doubt gives a new key.
package findingtrack

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/georgejieh/open-trestle/localreview"
)

// The states of a tracked finding.
const (
	StateOpen = "open"
	// StateGone is a finding whose lines were all deleted.
	StateGone = "gone"
	// StateNotReported is a finding that a later review covering its file
	// did not report. Model runs vary, so it never means fixed.
	StateNotReported = "not_reported"
)

// SideHead is the side of a finding on lines of the head. Findings on
// removed base lines get a key for their review only: their lines cannot be
// mapped through the head, so they are never tracked.
const SideHead = "head"

// Declaration is the innermost declaration that holds a finding's first
// line: its kind, its declared container and its name qualified by its
// lexical parents.
type Declaration struct {
	Kind      string `json:"kind"`
	Container string `json:"container"`
	Name      string `json:"name"`
}

// Seen is a review that reported a finding: when, the head commit, and the
// ID of its record in the review history, when it was kept.
type Seen struct {
	At     time.Time `json:"at"`
	Commit string    `json:"commit"`
	Record string    `json:"record,omitempty"`
}

// Tracked is a finding the store keeps, as the review that last reported
// it saw it.
type Tracked struct {
	Key         string       `json:"key"`
	State       string       `json:"state"`
	Severity    string       `json:"severity"`
	Category    string       `json:"category,omitempty"`
	Title       string       `json:"title"`
	Claim       string       `json:"claim"`
	Path        string       `json:"path"`
	Side        string       `json:"side"`
	StartLine   uint32       `json:"start_line"`
	EndLine     uint32       `json:"end_line"`
	Declaration *Declaration `json:"declaration,omitempty"`
	FirstSeen   Seen         `json:"first_seen"`
	LastSeen    Seen         `json:"last_seen"`
}

// Finding is a confirmed finding of the review being tracked. Identity is
// the review's own finding identity.
type Finding struct {
	Identity  string
	Severity  string
	Category  string
	Title     string
	Claim     string
	Path      string
	Side      string
	StartLine uint32
	EndLine   uint32
}

// Location is where a tracked finding's lines are in the new head: Path
// after a rename, and the lines that hold what is left of them. Gone is set,
// and the lines are 0, when every line was deleted.
type Location struct {
	Path      string
	StartLine uint32
	EndLine   uint32
	Gone      bool
}

// Review is one review to track.
type Review struct {
	// Repository names the repository's review state; keys derive from it.
	Repository string
	Head       string
	At         time.Time
	Findings   []Finding
	// Locate maps a tracked finding's lines from its last-seen commit to the
	// head, or reports false when no mapping is available.
	Locate func(Tracked) (Location, bool)
	// Declaration is the innermost declaration of the head that holds a
	// line of a file.
	Declaration func(path string, line uint32) (Declaration, bool)
	// Covered reports whether the review covered the file at path, where the
	// tracked finding's file is in the head, so that a tracked finding it did
	// not report is closed.
	Covered func(tracked Tracked, path string) bool
}

// candidate is a tracked finding and a new finding that may be one defect.
type candidate struct {
	tracked, found  int
	overlap, shared int
}

// Track matches the review's findings to the tracked ones. It returns each
// finding's key by identity, and the tracked findings after the review:
// matched ones updated and open, new ones added, and open ones the review
// covered but did not report closed. A finding the store could not read
// back keeps its key for this review and is not tracked.
func Track(tracked []Tracked, review Review) (map[string]string, []Tracked) {
	updated := append([]Tracked(nil), tracked...)
	used := map[string]bool{}
	paths := map[string]bool{}
	for _, finding := range review.Findings {
		paths[finding.Path] = true
	}
	located := make([]*Location, len(updated))
	statements := make([]localreview.DefectStatement, len(updated))
	for index, value := range updated {
		used[value.Key] = true
		statements[index] = localreview.DefectStatementTokens(value.Title, value.Claim)
		if review.Locate != nil && (value.State == StateOpen || paths[value.Path]) {
			if location, ok := review.Locate(value); ok {
				located[index] = &location
			}
		}
	}
	declarations := make([]*Declaration, len(review.Findings))
	var candidates []candidate
	for found, finding := range review.Findings {
		if finding.Side != SideHead {
			continue
		}
		if review.Declaration != nil {
			if declaration, ok := review.Declaration(finding.Path, finding.StartLine); ok && validDeclaration(declaration) {
				declarations[found] = &declaration
			}
		}
		statement := localreview.DefectStatementTokens(finding.Title, finding.Claim)
		for index, value := range updated {
			path, overlap := value.Path, uint32(0)
			if location := located[index]; location != nil {
				path, overlap = location.Path, overlapping(*location, finding)
			}
			if path != finding.Path || !localreview.CompatibleCategories(value.Category, finding.Category) {
				continue
			}
			samePlace := overlap > 0 || value.Declaration != nil && declarations[found] != nil && *value.Declaration == *declarations[found]
			if samePlace && localreview.RelatedStatements(statements[index], statement) || localreview.NearIdentical(statements[index], statement) {
				candidates = append(candidates, candidate{tracked: index, found: found, overlap: int(overlap), shared: localreview.SharedWords(statements[index], statement)})
			}
		}
	}
	matches := pairUp(candidates)
	keys := map[string]string{}
	matched := map[int]bool{}
	for found, finding := range review.Findings {
		next := Tracked{State: StateOpen, Severity: finding.Severity, Category: finding.Category, Title: finding.Title, Claim: finding.Claim, Path: finding.Path, Side: finding.Side, StartLine: finding.StartLine, EndLine: finding.EndLine, Declaration: declarations[found], LastSeen: Seen{At: review.At, Commit: review.Head}}
		if index, ok := matches[found]; ok {
			next.Key, next.FirstSeen = updated[index].Key, updated[index].FirstSeen
			keys[finding.Identity], matched[index] = next.Key, true
			if next.valid() == nil {
				updated[index] = next
			}
			continue
		}
		next.Key, next.FirstSeen = newKey(review.Repository, finding.Identity, used), next.LastSeen
		keys[finding.Identity] = next.Key
		if next.valid() == nil {
			updated = append(updated, next)
		}
	}
	for index := range tracked {
		value := &updated[index]
		if matched[index] || value.State != StateOpen || review.Covered == nil {
			continue
		}
		path, gone := value.Path, false
		if location := located[index]; location != nil {
			path, gone = location.Path, location.Gone
		}
		if review.Covered(*value, path) {
			value.State = StateNotReported
			if gone {
				value.State = StateGone
			}
		}
	}
	return keys, updated
}

// pairUp keeps the pairs in which each side is the other's single best:
// the largest overlap, then the most shared words. A tracked finding with
// two best candidates, or a new finding with two, matches nothing. It maps
// a new finding to its tracked finding.
func pairUp(candidates []candidate) map[int]int {
	var preferred []candidate
	for _, value := range singleBest(candidates, func(value candidate) int { return value.tracked }) {
		preferred = append(preferred, value)
	}
	matches := map[int]int{}
	for found, value := range singleBest(preferred, func(value candidate) int { return value.found }) {
		matches[found] = value.tracked
	}
	return matches
}

// singleBest keeps, for each side that key names, its best candidate, and
// none for a side whose best two are equal.
func singleBest(candidates []candidate, key func(candidate) int) map[int]candidate {
	chosen, tied := map[int]candidate{}, map[int]bool{}
	for _, value := range candidates {
		side := key(value)
		current, ok := chosen[side]
		switch {
		case !ok || value.overlap > current.overlap || value.overlap == current.overlap && value.shared > current.shared:
			chosen[side], tied[side] = value, false
		case value.overlap == current.overlap && value.shared == current.shared:
			tied[side] = true
		}
	}
	for side, isTied := range tied {
		if isTied {
			delete(chosen, side)
		}
	}
	return chosen
}

// overlapping counts the lines a new finding shares with a tracked
// finding's location.
func overlapping(location Location, finding Finding) uint32 {
	if location.Gone || location.StartLine == 0 {
		return 0
	}
	low, high := max(location.StartLine, finding.StartLine), min(location.EndLine, finding.EndLine)
	if high < low {
		return 0
	}
	return high - low + 1
}

// newKey derives a key that no tracked finding uses from the repository and
// the identity of the finding's first review.
func newKey(repository, identity string, used map[string]bool) string {
	for attempt := 0; ; attempt++ {
		values := []any{"open-trestle/finding-key/v1", repository, identity}
		if attempt > 0 {
			values = append(values, attempt)
		}
		encoded, _ := json.Marshal(values)
		digest := sha256.Sum256(encoded)
		key := "F-" + hex.EncodeToString(digest[:])[:12]
		if !used[key] {
			used[key] = true
			return key
		}
	}
}
