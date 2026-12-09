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
//
// An ignore follows a finding only by a stricter rule than the key: a later
// finding keeps it when it matches the ignored finding with the same
// category, a near-identical statement and cited lines whose text is
// unchanged, at no higher severity than the finding had when you ignored it.
// A report at a higher severity lifts the ignore. A finding that matches an
// ignored finding only by the looser rule is reported, under a key of its
// own, and said to resemble it.
package findingtrack

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/georgejieh/da-yu/internal/reviewapp"
	"github.com/georgejieh/da-yu/localreview"
)

// The states of a tracked finding.
const (
	StateOpen = "open"
	// StateIgnored is a finding you ignored. A review that reports it again
	// lists it apart, and it never blocks.
	StateIgnored = "ignored"
	// StateGone is a finding whose lines were all deleted.
	StateGone = "gone"
	// StateNotReported is a finding that a later review covering its file
	// did not report. Model runs vary, so it never means fixed.
	StateNotReported = "not_reported"
	// StateFixed is a carried finding the checker no longer found when it
	// looked at it again at the head of a review of the commits since (see
	// Recheck). It never means proven fixed.
	StateFixed = "fixed"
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

// Seen is a review that reported a finding, or carried it to its head (see
// Carry): when, the head commit, and the ID of its record in the review
// history, when it was kept.
type Seen struct {
	At     time.Time `json:"at"`
	Commit string    `json:"commit"`
	Record string    `json:"record,omitempty"`
}

// Tracked is a finding the store keeps, as the review that last reported
// it saw it. LinesHash is the hash of the text of its cited lines, as
// LinesHash works it out, when that review could read them.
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
	LinesHash   string       `json:"lines_hash,omitempty"`
	// PreExisting is set when the review that first tracked the finding, or
	// the last review of the whole branch that reported it, proved it
	// pre-existing, so that it never blocks when it is carried.
	PreExisting bool `json:"pre_existing,omitempty"`
	// Finders are the routes whose models reported the finding in every
	// review that reported it, sorted and each once, or none when a review
	// did not say: a finding without finders is never rechecked.
	Finders   []reviewapp.Route `json:"finders,omitempty"`
	FirstSeen Seen              `json:"first_seen"`
	LastSeen  Seen              `json:"last_seen"`
	// Ignore is set exactly when State is StateIgnored.
	Ignore *Ignore `json:"ignore,omitempty"`
}

// Ignore is when and why you ignored a finding, and the severity and the
// hash of the cited lines it had then.
type Ignore struct {
	At        time.Time `json:"at"`
	Reason    string    `json:"reason"`
	Severity  string    `json:"severity"`
	LinesHash string    `json:"lines_hash"`
}

// LinesHash is the hash of the cited lines of a finding: each line without
// the white space around it, so that code moved to another place or another
// depth keeps its hash.
func LinesHash(lines []string) string {
	trimmed := make([]string, len(lines))
	for index, line := range lines {
		trimmed[index] = strings.TrimSpace(line)
	}
	encoded, _ := json.Marshal(append([]string{"da-yu/finding-lines/v1"}, trimmed...))
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

// IgnoreFinding ignores the tracked finding with key, at at, for reason, up
// to the severity it was last reported at and while its cited lines keep
// their text. Ignoring it again replaces the reason. It fails with
// reviewapp.ErrUnknownFinding when no finding has key, and with
// reviewapp.ErrLinesUnknown when its last review did not record its lines.
func IgnoreFinding(findings []Tracked, key, reason string, at time.Time) error {
	index := slices.IndexFunc(findings, func(value Tracked) bool { return value.Key == key })
	switch {
	case index < 0:
		return reviewapp.ErrUnknownFinding
	case findings[index].LinesHash == "":
		return reviewapp.ErrLinesUnknown
	}
	text, err := reviewapp.IgnoreReason(reason)
	if err != nil {
		return err
	}
	findings[index].State, findings[index].Ignore = StateIgnored, &Ignore{At: at, Reason: text, Severity: findings[index].Severity, LinesHash: findings[index].LinesHash}
	return nil
}

// ReopenFinding lifts the ignore of the tracked finding with key, which is
// open again. It fails with reviewapp.ErrUnknownFinding when no finding has
// key and reviewapp.ErrNotIgnored when it is not ignored.
func ReopenFinding(findings []Tracked, key string) error {
	index := slices.IndexFunc(findings, func(value Tracked) bool { return value.Key == key })
	switch {
	case index < 0:
		return reviewapp.ErrUnknownFinding
	case findings[index].State != StateIgnored:
		return reviewapp.ErrNotIgnored
	}
	findings[index].State, findings[index].Ignore = StateOpen, nil
	return nil
}

// Holds reports whether the ignore covers a finding reported at severity: one
// no higher than the severity it was ignored at. An unknown severity counts
// as higher.
func (i Ignore) Holds(severity string) bool {
	at := slices.Index(severities, severity)
	return at >= 0 && at >= slices.Index(severities, i.Severity)
}

// Ignores compares the tracked findings before a review with those Track
// returned for it at at, with keys by identity. held maps each finding of the
// review that matched an ignored finding at no higher severity to its
// ignore; lifted maps each one whose higher severity lifted an ignore to the
// ignore it lifted.
func Ignores(before, after []Tracked, keys map[string]string, at time.Time) (held, lifted map[string]Ignore) {
	held, lifted = map[string]Ignore{}, map[string]Ignore{}
	previous, current := map[string]Tracked{}, map[string]Tracked{}
	for _, value := range before {
		previous[value.Key] = value
	}
	for _, value := range after {
		if value.LastSeen.At.Equal(at) {
			current[value.Key] = value
		}
	}
	for identity, key := range keys {
		now, ok := current[key]
		switch {
		case !ok:
		case now.State == StateIgnored && now.Ignore != nil:
			held[identity] = *now.Ignore
		case previous[key].State == StateIgnored && previous[key].Ignore != nil:
			lifted[identity] = *previous[key].Ignore
		}
	}
	return held, lifted
}

// Finding is a confirmed finding of the review being tracked. Identity is
// the review's own finding identity, LinesHash the hash of its cited lines in
// the head, empty when they could not be read, PreExisting whether the review
// proved it pre-existing, and Finders the routes whose models reported it,
// none when they are not known.
type Finding struct {
	Identity    string
	Severity    string
	Category    string
	Title       string
	Claim       string
	Path        string
	Side        string
	StartLine   uint32
	EndLine     uint32
	LinesHash   string
	PreExisting bool
	Finders     []reviewapp.Route
}

// Location is where a tracked finding's lines are in the new head: Path
// after a rename, and the lines that hold what is left of them. Gone is set,
// and the lines are 0, when every line was deleted. Touched is set when a
// line was edited or deleted.
type Location struct {
	Path      string
	StartLine uint32
	EndLine   uint32
	Gone      bool
	Touched   bool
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
	// LinesHash is the hash of the head's lines start to end of a file, or
	// empty when they cannot be read.
	LinesHash func(path string, start, end uint32) string
	// WholeBranch is set for a review of the branch against its merge base
	// with the default branch, the only review that changes whether a
	// tracked finding is pre-existing.
	WholeBranch bool
}

// candidate is a tracked finding and a new finding that may be one defect.
type candidate struct {
	tracked, found  int
	overlap, shared int
}

// Track matches the review's findings to the tracked ones. It returns each
// finding's key by identity, and the tracked findings after the review:
// matched ones updated and open, or still ignored when their ignore holds,
// new ones added, and open ones the review covered but did not report
// closed. A finding the store could not read back keeps its key for this
// review and is not tracked. resembles maps the identity of each finding
// that matches an ignored finding only by the looser rule to that finding's
// key.
func Track(tracked []Tracked, review Review) (keys map[string]string, updated []Tracked, resembles map[string]string) {
	updated = append([]Tracked(nil), tracked...)
	resembles = map[string]string{}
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
			if !(samePlace && localreview.RelatedStatements(statements[index], statement) || localreview.NearIdentical(statements[index], statement)) {
				continue
			}
			if value.State == StateIgnored && !sameIgnored(value, finding, statements[index], statement) {
				if resembles[finding.Identity] == "" || value.Key < resembles[finding.Identity] {
					resembles[finding.Identity] = value.Key
				}
				continue
			}
			candidates = append(candidates, candidate{tracked: index, found: found, overlap: int(overlap), shared: localreview.SharedWords(statements[index], statement)})
		}
	}
	matches := pairUp(candidates)
	keys = map[string]string{}
	matched := map[int]bool{}
	for found, finding := range review.Findings {
		next := Tracked{State: StateOpen, Severity: finding.Severity, Category: finding.Category, Title: finding.Title, Claim: finding.Claim, Path: finding.Path, Side: finding.Side, StartLine: finding.StartLine, EndLine: finding.EndLine, Declaration: declarations[found], LinesHash: finding.LinesHash, PreExisting: finding.PreExisting, LastSeen: Seen{At: review.At, Commit: review.Head}}
		if index, ok := matches[found]; ok {
			previous := updated[index]
			next.Key, next.FirstSeen = previous.Key, previous.FirstSeen
			if !review.WholeBranch {
				next.PreExisting = previous.PreExisting
			}
			// A finding tracked without its finders never gets them back, as
			// the models of the reviews that reported it are not known.
			next.Finders = nil
			if len(previous.Finders) > 0 {
				next.Finders = unionFinders(previous.Finders, finding.Finders)
			}
			if previous.State == StateIgnored && previous.Ignore != nil && previous.Ignore.Holds(finding.Severity) {
				// The wording you ignored stays the one later reviews match.
				next.State, next.Ignore = StateIgnored, previous.Ignore
				next.Category, next.Title, next.Claim = previous.Category, previous.Title, previous.Claim
				delete(resembles, finding.Identity)
			}
			keys[finding.Identity], matched[index] = next.Key, true
			if next.valid() == nil {
				updated[index] = next
			}
			continue
		}
		next.Key, next.FirstSeen = newKey(review.Repository, finding.Identity, used), next.LastSeen
		next.Finders = unionFinders(nil, finding.Finders)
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
	return keys, updated, resembles
}

// NotRechecked is the status of a carried open finding whose lines the
// commits since its review changed or deleted, that could not be followed, or
// that a review of another kind closed, and that the checker did not confirm
// or rule out: it stays open.
const NotRechecked = "not_rechecked"

// Carried is a finding of the branch's last review that a review of the
// commits since did not report: Status is StateOpen for an open one whose
// lines those commits left as they were, StateIgnored for an ignored one,
// and NotRechecked for any other open one. After Recheck it is StateOpen for
// one the checker confirmed and StateFixed for one it no longer found. Gone
// is set for an open finding whose lines were all deleted; it stays at its
// lines in the commit it was last seen at.
type Carried struct {
	Tracked
	Status string
	Gone   bool
}

// Carry carries, after Track, the findings open lists from the branch's last
// review to the review's head; keys are the review's keys by identity, as
// Track returns them. Every listed finding the review did not report is
// carried. One another review closed (not reported, gone or no longer found)
// is open again. One that can be followed to the head moves to its lines
// there and counts as seen at the head, with the hash of its new lines when
// they were edited. An ignored one stays ignored, unless its lines were all
// deleted, when it is gone and not carried. An open one is NotRechecked when
// its lines were edited or all deleted (then Gone, staying where it was), when
// it cannot be followed, or when it was open again; otherwise it keeps its
// state. updated is changed in place. Base-side findings are never tracked
// (see SideHead), so never carried.
func Carry(updated []Tracked, open []string, keys map[string]string, review Review) []Carried {
	reported := map[string]bool{}
	for _, key := range keys {
		reported[key] = true
	}
	carried := []Carried{}
	for _, key := range open {
		index := slices.IndexFunc(updated, func(value Tracked) bool { return value.Key == key })
		if index < 0 || reported[key] {
			continue
		}
		value := &updated[index]
		reopened := value.State != StateOpen && value.State != StateIgnored
		if reopened {
			value.State = StateOpen
		}
		// stale is the status of an open finding the checker should look at
		// again; an ignored one stays ignored.
		stale := value.State
		if stale == StateOpen {
			stale = NotRechecked
		}
		var location Location
		located := false
		if review.Locate != nil {
			location, located = review.Locate(*value)
		}
		switch {
		case located && location.Gone && value.State == StateIgnored:
			value.State, value.Ignore = StateGone, nil
			continue
		case located && location.Gone:
			carried = append(carried, Carried{Tracked: *value, Status: NotRechecked, Gone: true})
			continue
		case located:
			next := *value
			next.Path, next.StartLine, next.EndLine = location.Path, location.StartLine, location.EndLine
			next.LastSeen = Seen{At: review.At, Commit: review.Head}
			status := next.State
			if location.Touched || reopened {
				status = stale
			}
			if location.Touched {
				next.LinesHash = ""
				if review.LinesHash != nil {
					next.LinesHash = review.LinesHash(next.Path, next.StartLine, next.EndLine)
				}
			}
			if next.valid() == nil {
				*value = next
				carried = append(carried, Carried{Tracked: next, Status: status})
				continue
			}
		}
		carried = append(carried, Carried{Tracked: *value, Status: stale})
	}
	return carried
}

// Recheck records, after Carry, the checker's verdicts on carried findings by
// key: true for one it confirmed, which is StateOpen, and false for one it no
// longer found, which is StateFixed in carried and in updated. A carried
// finding without a verdict, or that is not open, is unchanged. updated may
// be nil.
func Recheck(updated []Tracked, carried []Carried, verdicts map[string]bool) {
	for index := range carried {
		value := &carried[index]
		confirmed, ok := verdicts[value.Key]
		switch {
		case !ok || value.State != StateOpen:
		case confirmed:
			value.Status = StateOpen
		default:
			value.Status, value.State = StateFixed, StateFixed
			if stored := slices.IndexFunc(updated, func(tracked Tracked) bool { return tracked.Key == value.Key }); stored >= 0 {
				updated[stored].State = StateFixed
			}
		}
	}
}

// unionFinders is the sorted union of finders and added, each route once, or
// none when added is empty, a route is not valid or the union is longer than
// maxFinders.
func unionFinders(finders, added []reviewapp.Route) []reviewapp.Route {
	if len(added) == 0 {
		return nil
	}
	union := append(slices.Clone(finders), added...)
	slices.SortFunc(union, compareRoutes)
	union = slices.Compact(union)
	if len(union) > maxFinders || slices.ContainsFunc(union, func(route reviewapp.Route) bool { return !validRoute(route) }) {
		return nil
	}
	return union
}

// compareRoutes orders routes by each field in turn.
func compareRoutes(a, b reviewapp.Route) int {
	return cmp.Or(strings.Compare(a.Record, b.Record), strings.Compare(a.Zone, b.Zone), strings.Compare(a.Provider, b.Provider), strings.Compare(a.Adapter, b.Adapter), strings.Compare(a.Connection, b.Connection), strings.Compare(a.Model, b.Model), strings.Compare(a.ModelVersion, b.ModelVersion))
}

// sameIgnored reports whether a finding matches an ignored finding by the
// stricter rule an ignore needs: the same category, a near-identical
// statement, and cited lines whose text is the text you ignored.
func sameIgnored(ignored Tracked, finding Finding, ignoredStatement, statement localreview.DefectStatement) bool {
	return ignored.Ignore != nil && ignored.Category == finding.Category && localreview.NearIdentical(ignoredStatement, statement) && finding.LinesHash != "" && finding.LinesHash == ignored.Ignore.LinesHash
}

// pairUp keeps the pairs in which each side is the other's single best:
// the largest overlap, then the most shared words. A tracked finding with
// two best candidates, or a new finding with two, matches nothing. It maps
// a new finding to its tracked finding.
func pairUp(candidates []candidate) map[int]int {
	byTracked := singleBest(candidates, func(value candidate) int { return value.tracked })
	matches := map[int]int{}
	for found, value := range singleBest(candidates, func(value candidate) int { return value.found }) {
		if best, ok := byTracked[value.tracked]; ok && best.found == found {
			matches[found] = value.tracked
		}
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
		values := []any{"da-yu/finding-key/v1", repository, identity}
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
