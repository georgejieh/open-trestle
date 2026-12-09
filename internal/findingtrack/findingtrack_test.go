package findingtrack

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/internal/reviewapp"
)

var (
	firstHead  = strings.Repeat("1", 40)
	secondHead = strings.Repeat("2", 40)
	firstAt    = time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	secondAt   = firstAt.Add(time.Hour)
	divide     = Declaration{Kind: "function", Name: "Divide"}
	// divideLines is the hash of the lines the Divide findings cite.
	divideLines = LinesHash([]string{"\treturn a / b"})
)

// The statements: the original, a paraphrase that shares more than half of
// its words but less than four fifths, and another defect in one function.
const (
	divideTitle     = "Division by zero in Divide"
	divideClaim     = "Divide returns the quotient without checking the divisor, so a zero divisor panics."
	paraphraseTitle = "Divide panics on a zero divisor"
	paraphraseClaim = "Divide returns the quotient without checking the divisor first."
	overflowTitle   = "Divide ignores overflow"
	overflowClaim   = "Divide does not handle integer overflow when the dividend is the minimum value."
)

func trackedDivide() Tracked {
	return Tracked{Key: "F-aaaaaaaaaaaa", State: StateOpen, Severity: "high", Category: "correctness", Title: divideTitle, Claim: divideClaim, Path: "calc.go", Side: SideHead, StartLine: 10, EndLine: 12, Declaration: &divide, LinesHash: divideLines, FirstSeen: Seen{At: firstAt, Commit: firstHead}, LastSeen: Seen{At: firstAt, Commit: firstHead}}
}

func reported(identity, title, claim string, start, end uint32) Finding {
	return Finding{Identity: identity, Severity: "high", Category: "correctness", Title: title, Claim: claim, Path: "calc.go", Side: SideHead, StartLine: start, EndLine: end, LinesHash: divideLines}
}

func TestTrackMatchesAFindingOnlyWhenItIsTheSameDefect(t *testing.T) {
	located := func(path string, start, end uint32) func(Tracked) (Location, bool) {
		return func(Tracked) (Location, bool) { return Location{Path: path, StartLine: start, EndLine: end}, true }
	}
	gone := func(Tracked) (Location, bool) { return Location{Path: "calc.go", Gone: true}, true }
	unavailable := func(Tracked) (Location, bool) { return Location{}, false }
	inDivide := func(string, uint32) (Declaration, bool) { return divide, true }
	for _, test := range []struct {
		name     string
		locate   func(Tracked) (Location, bool)
		declared func(string, uint32) (Declaration, bool)
		findings []Finding
		// matched names the finding that keeps the tracked key, or none.
		matched string
		// state is the tracked finding's state after the review.
		state string
	}{
		{"untouched lines", located("calc.go", 10, 12), nil, []Finding{reported("n1", divideTitle, divideClaim, 10, 12)}, "n1", StateOpen},
		{"lines moved within the file", gone, inDivide, []Finding{reported("n1", paraphraseTitle, paraphraseClaim, 40, 42)}, "n1", StateOpen},
		{"declaration changed in its body only", located("calc.go", 10, 11), inDivide, []Finding{reported("n1", paraphraseTitle, paraphraseClaim, 20, 21)}, "n1", StateOpen},
		{"file renamed without edits", located("math/calc.go", 10, 12), nil, []Finding{func() Finding {
			value := reported("n1", divideTitle, divideClaim, 10, 12)
			value.Path = "math/calc.go"
			return value
		}()}, "n1", StateOpen},
		{"lines deleted", gone, nil, nil, "", StateGone},
		{"same function, another defect", located("calc.go", 10, 12), inDivide, []Finding{reported("n1", overflowTitle, overflowClaim, 10, 12)}, "", StateNotReported},
		{"two candidates tie", located("calc.go", 10, 12), nil, []Finding{reported("n1", divideTitle, divideClaim, 10, 12), reported("n2", divideTitle, divideClaim, 10, 12)}, "", StateNotReported},
		{"category incompatible", located("calc.go", 10, 12), nil, []Finding{func() Finding {
			value := reported("n1", divideTitle, divideClaim, 10, 12)
			value.Category = "style"
			return value
		}()}, "", StateNotReported},
		{"base side never matched", located("calc.go", 10, 12), nil, []Finding{func() Finding {
			value := reported("n1", divideTitle, divideClaim, 10, 12)
			value.Side = "base"
			return value
		}()}, "", StateNotReported},
		{"mapping unavailable, same declaration", unavailable, inDivide, []Finding{reported("n1", paraphraseTitle, paraphraseClaim, 50, 52)}, "n1", StateOpen},
		{"mapping unavailable, no declaration, related wording", unavailable, nil, []Finding{reported("n1", paraphraseTitle, paraphraseClaim, 50, 52)}, "", StateNotReported},
		{"mapping unavailable, near-identical wording", unavailable, nil, []Finding{reported("n1", divideTitle, divideClaim, 50, 52)}, "n1", StateOpen},
		{"related wording elsewhere in the file", located("calc.go", 10, 12), nil, []Finding{reported("n1", paraphraseTitle, paraphraseClaim, 50, 52)}, "", StateNotReported},
	} {
		t.Run(test.name, func(t *testing.T) {
			stored := trackedDivide()
			keys, updated, _ := Track([]Tracked{stored}, Review{Repository: "app-0123456789abcdef", Head: secondHead, At: secondAt, Findings: test.findings, Locate: test.locate, Declaration: test.declared, Covered: func(Tracked, string) bool { return true }})
			if len(keys) != len(test.findings) {
				t.Fatalf("keys %v for %d findings", keys, len(test.findings))
			}
			for _, finding := range test.findings {
				key := keys[finding.Identity]
				if (key == stored.Key) != (finding.Identity == test.matched) || !reviewapp.ValidFindingKey(key) {
					t.Fatalf("%s has key %q; the tracked key %s goes to %q", finding.Identity, key, stored.Key, test.matched)
				}
			}
			if updated[0].Key != stored.Key || updated[0].State != test.state {
				t.Fatalf("tracked after the review: %+v, want state %s", updated[0], test.state)
			}
			if test.matched != "" && (updated[0].LastSeen != Seen{At: secondAt, Commit: secondHead} || updated[0].FirstSeen != stored.FirstSeen) {
				t.Fatalf("a match did not move last_seen: %+v", updated[0])
			}
			for _, value := range updated[1:] {
				if value.Side != SideHead || value.State != StateOpen || value.FirstSeen != value.LastSeen {
					t.Fatalf("a new finding was tracked as %+v", value)
				}
			}
		})
	}
}

// A tracked finding whose file the review did not cover stays open, and a
// closed one that is reported again opens.
func TestTrackClosesOnlyWhatTheReviewCovered(t *testing.T) {
	stored := trackedDivide()
	_, updated, _ := Track([]Tracked{stored}, Review{Repository: "app", Head: secondHead, At: secondAt, Covered: func(Tracked, string) bool { return false }})
	if updated[0].State != StateOpen {
		t.Fatalf("not covered: %+v", updated[0])
	}
	stored.State = StateNotReported
	keys, updated, _ := Track([]Tracked{stored}, Review{Repository: "app", Head: secondHead, At: secondAt, Findings: []Finding{reported("n1", divideTitle, divideClaim, 10, 12)}})
	if keys["n1"] != stored.Key || updated[0].State != StateOpen || len(updated) != 1 {
		t.Fatalf("reported again: %v %+v", keys, updated)
	}
}

// Two reviews of the same code give their findings the same keys, though
// each review names its findings with its own identities.
func TestKeysStayTheSameAcrossTwoReviewsOfTheSameCode(t *testing.T) {
	first := []Finding{reported("run1-a", divideTitle, divideClaim, 10, 12), reported("run1-b", overflowTitle, overflowClaim, 20, 22)}
	keys, tracked, _ := Track(nil, Review{Repository: "app", Head: firstHead, At: firstAt, Findings: first})
	if len(tracked) != 2 || keys["run1-a"] == keys["run1-b"] {
		t.Fatalf("first review: %v %+v", keys, tracked)
	}
	same := func(value Tracked) (Location, bool) {
		return Location{Path: value.Path, StartLine: value.StartLine, EndLine: value.EndLine}, true
	}
	second := []Finding{reported("run2-b", overflowTitle, overflowClaim, 20, 22), reported("run2-a", divideTitle, divideClaim, 10, 12)}
	again, retracked, _ := Track(tracked, Review{Repository: "app", Head: firstHead, At: secondAt, Findings: second, Locate: same})
	if again["run2-a"] != keys["run1-a"] || again["run2-b"] != keys["run1-b"] || len(retracked) != 2 {
		t.Fatalf("second review: %v, first %v, tracked %+v", again, keys, retracked)
	}
}

// A key is never derived from wording, and no two tracked findings share
// one.
func TestNewKeysAreUniqueAndFollowTheFirstIdentity(t *testing.T) {
	used := map[string]bool{}
	first := newKey("app", "identity", used)
	if !reviewapp.ValidFindingKey(first) || newKey("app", "identity", map[string]bool{}) != first {
		t.Fatalf("key %q is not stable", first)
	}
	if again := newKey("app", "identity", used); again == first || !reviewapp.ValidFindingKey(again) {
		t.Fatalf("a used key was given again: %q", again)
	}
	if newKey("other", "identity", map[string]bool{}) == first {
		t.Fatal("two repositories share a key")
	}
}

func ignoredDivide(severity string) Tracked {
	value := trackedDivide()
	value.State, value.Ignore = StateIgnored, &Ignore{At: firstAt, Reason: "Divide is only called with a checked divisor", Severity: severity, LinesHash: divideLines}
	return value
}

// An ignore holds through moved code and a lower severity; a higher
// severity lifts it, and Ignores tells the two apart.
func TestAnIgnoreHoldsUpToItsSeverity(t *testing.T) {
	moved := func(Tracked) (Location, bool) { return Location{Path: "calc.go", Gone: true}, true }
	for _, test := range []struct {
		name, ignoredAt, reportedAt string
		held                        bool
	}{
		{"same severity, moved code", "high", "high", true},
		{"lower severity", "high", "medium", true},
		{"higher severity", "medium", "high", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			before := []Tracked{ignoredDivide(test.ignoredAt)}
			finding := reported("n1", divideTitle, divideClaim, 40, 42)
			finding.Severity = test.reportedAt
			keys, after, resembles := Track(before, Review{Repository: "app", Head: secondHead, At: secondAt, Findings: []Finding{finding}, Locate: moved})
			if keys["n1"] != before[0].Key || len(resembles) != 0 {
				t.Fatalf("keys %v resembles %v", keys, resembles)
			}
			held, lifted := Ignores(before, after, keys, secondAt)
			if test.held {
				if after[0].State != StateIgnored || *after[0].Ignore != *before[0].Ignore || held["n1"] != *before[0].Ignore || len(lifted) != 0 {
					t.Fatalf("the ignore did not hold: %+v held %v lifted %v", after[0], held, lifted)
				}
				return
			}
			if after[0].State != StateOpen || after[0].Ignore != nil || len(held) != 0 || lifted["n1"] != *before[0].Ignore {
				t.Fatalf("the ignore was not lifted: %+v held %v lifted %v", after[0], held, lifted)
			}
		})
	}
}

// An ignore never follows the looser key match alone: a finding at the
// ignored finding's place that differs in category, wording or cited lines
// is reported under a new key and said to resemble it, and the ignore stays.
func TestAnIgnoreNeedsTheSameDefect(t *testing.T) {
	untouched := func(Tracked) (Location, bool) { return Location{Path: "calc.go", StartLine: 10, EndLine: 12}, true }
	inDivide := func(string, uint32) (Declaration, bool) { return divide, true }
	for _, test := range []struct {
		name   string
		change func(*Finding)
	}{
		{"cited lines changed", func(value *Finding) { value.LinesHash = LinesHash([]string{"return a / c"}) }},
		{"cited lines unread", func(value *Finding) { value.LinesHash = "" }},
		{"another category", func(value *Finding) { value.Category = "security" }},
		{"related wording only", func(value *Finding) { value.Title, value.Claim = paraphraseTitle, paraphraseClaim }},
	} {
		t.Run(test.name, func(t *testing.T) {
			before := []Tracked{ignoredDivide("high")}
			finding := reported("n1", divideTitle, divideClaim, 10, 12)
			test.change(&finding)
			keys, after, resembles := Track(before, Review{Repository: "app", Head: secondHead, At: secondAt, Findings: []Finding{finding}, Locate: untouched, Declaration: inDivide, Covered: func(Tracked, string) bool { return true }})
			if keys["n1"] == before[0].Key || !reviewapp.ValidFindingKey(keys["n1"]) || resembles["n1"] != before[0].Key {
				t.Fatalf("keys %v resembles %v", keys, resembles)
			}
			if len(after) != 2 || after[0].State != StateIgnored || after[0].Title != divideTitle || after[0].LastSeen != before[0].LastSeen || after[1].State != StateOpen {
				t.Fatalf("after the review: %+v", after)
			}
			if held, lifted := Ignores(before, after, keys, secondAt); len(held) != 0 || len(lifted) != 0 {
				t.Fatalf("held %v lifted %v", held, lifted)
			}
		})
	}
}

// The hash of cited lines ignores the white space around each line, so code
// moved to another depth keeps it.
func TestLinesHashFollowsMovedCode(t *testing.T) {
	if LinesHash([]string{"\treturn a / b"}) != LinesHash([]string{"        return a / b  "}) || LinesHash([]string{"return a / b"}) == LinesHash([]string{"return a / c"}) || LinesHash([]string{"a", "b"}) == LinesHash([]string{"a b"}) {
		t.Fatal("LinesHash does not follow the text of the lines")
	}
}

// An ignored finding the review covered but did not report stays ignored.
func TestAnIgnoredFindingIsNotClosed(t *testing.T) {
	_, after, _ := Track([]Tracked{ignoredDivide("high")}, Review{Repository: "app", Head: secondHead, At: secondAt, Covered: func(Tracked, string) bool { return true }})
	if after[0].State != StateIgnored {
		t.Fatalf("after the review: %+v", after[0])
	}
}

func TestIgnoreAndReopenAFinding(t *testing.T) {
	findings := []Tracked{trackedDivide()}
	if err := IgnoreFinding(findings, "F-000000000000", "a reason", secondAt); !errors.Is(err, reviewapp.ErrUnknownFinding) {
		t.Fatalf("an unknown key: %v", err)
	}
	for _, reason := range []string{"", " \t ", "a\x00b", "a\u200eb", strings.Repeat("a", reviewapp.MaxIgnoreReasonBytes+1)} {
		if err := IgnoreFinding(findings, findings[0].Key, reason, secondAt); err == nil || findings[0].State != StateOpen {
			t.Fatalf("the reason %q was taken", reason)
		}
	}
	unread := []Tracked{trackedDivide()}
	unread[0].LinesHash = ""
	if err := IgnoreFinding(unread, unread[0].Key, "a reason", secondAt); !errors.Is(err, reviewapp.ErrLinesUnknown) || unread[0].State != StateOpen {
		t.Fatalf("a finding without its lines: %v", err)
	}
	if err := ReopenFinding(findings, findings[0].Key); !errors.Is(err, reviewapp.ErrNotIgnored) {
		t.Fatalf("reopening an open finding: %v", err)
	}
	if err := IgnoreFinding(findings, findings[0].Key, "  checked\n by  the caller ", secondAt); err != nil {
		t.Fatal(err)
	}
	if findings[0].State != StateIgnored || *findings[0].Ignore != (Ignore{At: secondAt, Reason: "checked by the caller", Severity: "high", LinesHash: divideLines}) || findings[0].valid() != nil {
		t.Fatalf("ignored: %+v", findings[0])
	}
	if err := ReopenFinding(findings, findings[0].Key); err != nil || findings[0].State != StateOpen || findings[0].Ignore != nil {
		t.Fatalf("reopened: %+v %v", findings[0], err)
	}
}

// A since-last review carries the findings of the branch's last review that
// it did not report: unchanged lines move with their state, changed lines
// move and an open finding on them is not rechecked, deleted lines of an open
// finding are not rechecked where they were and those of an ignored one are
// gone, an open finding on unmapped lines is not rechecked, an ignored
// finding stays ignored however its lines changed, one another review closed
// is open again and not rechecked, and a reported finding is not carried.
func TestCarryFollowsTheLinesOfTheCommitsSince(t *testing.T) {
	moved := func(Tracked) (Location, bool) { return Location{Path: "calc.go", StartLine: 20, EndLine: 22}, true }
	deleted := func(Tracked) (Location, bool) { return Location{Path: "calc.go", Gone: true}, true }
	for _, test := range []struct {
		name     string
		stored   Tracked
		locate   func(Tracked) (Location, bool)
		findings []Finding
		// status is the carried status, empty when it is not carried, and
		// state the tracked state after the review. relocated is set when
		// the finding counts as seen at the head.
		status, state string
		start         uint32
		relocated     bool
	}{
		{"unchanged lines move", trackedDivide(), moved, nil, StateOpen, StateOpen, 20, true},
		{"an ignored finding stays ignored", ignoredDivide("high"), moved, nil, StateIgnored, StateIgnored, 20, true},
		{"deleted lines of an ignored finding are gone", ignoredDivide("high"), deleted, nil, "", StateGone, 10, false},
		{"deleted lines of an open finding are not rechecked", trackedDivide(), deleted, nil, NotRechecked, StateOpen, 10, false},
		{"changed lines move and are not rechecked", trackedDivide(), func(Tracked) (Location, bool) {
			return Location{Path: "calc.go", StartLine: 11, EndLine: 14, Touched: true}, true
		}, nil, NotRechecked, StateOpen, 11, true},
		{"unmapped lines are not rechecked", trackedDivide(), func(Tracked) (Location, bool) { return Location{}, false }, nil, NotRechecked, StateOpen, 10, false},
		{"changed lines of an ignored finding stay ignored", ignoredDivide("high"), func(Tracked) (Location, bool) {
			return Location{Path: "calc.go", StartLine: 11, EndLine: 14, Touched: true}, true
		}, nil, StateIgnored, StateIgnored, 11, true},
		{"unmapped lines of an ignored finding stay ignored", ignoredDivide("high"), func(Tracked) (Location, bool) { return Location{}, false }, nil, StateIgnored, StateIgnored, 10, false},
		{"a finding reported again is not carried", trackedDivide(), moved, []Finding{reported("n1", divideTitle, divideClaim, 20, 22)}, "", StateOpen, 20, true},
		{"a finding last seen in the same second is carried", func() Tracked {
			value := trackedDivide()
			value.LastSeen.At = secondAt
			return value
		}(), moved, nil, StateOpen, StateOpen, 20, true},
		{"a finding another review did not report is open again", func() Tracked {
			value := trackedDivide()
			value.State = StateNotReported
			return value
		}(), moved, nil, NotRechecked, StateOpen, 20, true},
		{"a finding another review no longer found is open again", func() Tracked {
			value := trackedDivide()
			value.State = StateFixed
			return value
		}(), func(Tracked) (Location, bool) { return Location{}, false }, nil, NotRechecked, StateOpen, 10, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			review := Review{Repository: "app", Head: secondHead, At: secondAt, Findings: test.findings, Locate: test.locate}
			keys, updated, _ := Track([]Tracked{test.stored}, review)
			carried := Carry(updated, []string{test.stored.Key, "F-000000000000"}, keys, review)
			if test.status == "" && len(carried) != 0 || test.status != "" && (len(carried) != 1 || carried[0].Status != test.status || carried[0].Key != test.stored.Key) {
				t.Fatalf("carried %+v, want status %q", carried, test.status)
			}
			if len(carried) == 1 && carried[0].Gone != (test.name == "deleted lines of an open finding are not rechecked") {
				t.Fatalf("gone = %v", carried[0].Gone)
			}
			if updated[0].State != test.state || updated[0].StartLine != test.start || updated[0].valid() != nil {
				t.Fatalf("tracked after the review: %+v", updated[0])
			}
			if test.relocated != (updated[0].LastSeen == Seen{At: secondAt, Commit: secondHead}) {
				t.Fatalf("last_seen %+v for status %q", updated[0].LastSeen, test.status)
			}
		})
	}
}

// A finding whose lines were edited is carried to the head with the hash of
// its new lines, so a later review maps it from there and never needs the
// tree of the commit it was first carried from.
func TestCarryMovesChangedLinesToTheHead(t *testing.T) {
	newLines := LinesHash([]string{"\tif b == 0 {", "\t\treturn 0", "\t}", "\treturn a / b"})
	review := Review{Repository: "app", Head: secondHead, At: secondAt, Locate: func(Tracked) (Location, bool) {
		return Location{Path: "calc.go", StartLine: 11, EndLine: 14, Touched: true}, true
	}, LinesHash: func(path string, start, end uint32) string {
		if path != "calc.go" || start != 11 || end != 14 {
			return ""
		}
		return newLines
	}}
	keys, updated, _ := Track([]Tracked{trackedDivide()}, review)
	carried := Carry(updated, []string{"F-aaaaaaaaaaaa"}, keys, review)
	if len(carried) != 1 || carried[0].Status != NotRechecked || carried[0].LinesHash != newLines || updated[0].LinesHash != newLines || updated[0].EndLine != 14 || updated[0].LastSeen.Commit != secondHead {
		t.Fatalf("carried %+v, tracked %+v", carried, updated[0])
	}
	third := strings.Repeat("3", 40)
	later := Review{Repository: "app", Head: third, At: secondAt.Add(time.Hour), Locate: func(value Tracked) (Location, bool) {
		if value.LastSeen.Commit != secondHead {
			return Location{}, false
		}
		return Location{Path: "calc.go", StartLine: 21, EndLine: 24}, true
	}}
	keys, updated, _ = Track(updated, later)
	carried = Carry(updated, []string{"F-aaaaaaaaaaaa"}, keys, later)
	if len(carried) != 1 || carried[0].Status != StateOpen || updated[0].StartLine != 21 {
		t.Fatalf("a later review: carried %+v", carried)
	}
}

// The checker's verdicts close the findings it no longer found as fixed and
// confirm the ones it found; the rest stay as they were carried.
func TestRecheckRecordsTheCheckersVerdicts(t *testing.T) {
	confirmed, rejected, unanswered, ignored := trackedDivide(), trackedDivide(), trackedDivide(), ignoredDivide("high")
	rejected.Key, unanswered.Key, ignored.Key = "F-bbbbbbbbbbbb", "F-cccccccccccc", "F-dddddddddddd"
	updated := []Tracked{confirmed, rejected, unanswered, ignored}
	carried := []Carried{{Tracked: confirmed, Status: NotRechecked}, {Tracked: rejected, Status: NotRechecked}, {Tracked: unanswered, Status: NotRechecked}, {Tracked: ignored, Status: NotRechecked}}
	Recheck(updated, carried, map[string]bool{confirmed.Key: true, rejected.Key: false, ignored.Key: false})
	if carried[0].Status != StateOpen || carried[1].Status != StateFixed || carried[1].State != StateFixed || carried[2].Status != NotRechecked || carried[3].Status != NotRechecked {
		t.Fatalf("carried %+v", carried)
	}
	if updated[0].State != StateOpen || updated[1].State != StateFixed || updated[2].State != StateOpen || updated[3].State != StateIgnored || updated[1].valid() != nil {
		t.Fatalf("tracked %+v", updated)
	}
	encoded, err := Encode(updated, secondAt)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(encoded)
	if err != nil || decoded[1].State != StateFixed {
		t.Fatalf("a fixed finding does not read back: %v", err)
	}
	Recheck(nil, carried[2:3], map[string]bool{unanswered.Key: false})
	if carried[2].Status != StateFixed {
		t.Fatal("a recheck without the store changed nothing")
	}
	// A fixed finding reported again is open again.
	keys, reopened, _ := Track(updated[1:2], Review{Repository: "app", Head: secondHead, At: secondAt, Findings: []Finding{reported("n1", divideTitle, divideClaim, 10, 12)}, Locate: func(value Tracked) (Location, bool) {
		return Location{Path: value.Path, StartLine: value.StartLine, EndLine: value.EndLine}, true
	}})
	if keys["n1"] != rejected.Key || len(reopened) != 1 || reopened[0].State != StateOpen {
		t.Fatalf("keys %v, tracked %+v", keys, reopened)
	}
}

// A tracked finding keeps the pre-existing class of the review that first
// tracked it; only a review of the whole branch changes it. A file without
// the class still reads.
func TestTrackKeepsThePreExistingClass(t *testing.T) {
	finding := reported("n1", divideTitle, divideClaim, 10, 12)
	finding.PreExisting = true
	_, updated, _ := Track([]Tracked{}, Review{Repository: "app", Head: firstHead, At: firstAt, Findings: []Finding{finding}})
	if len(updated) != 1 || !updated[0].PreExisting {
		t.Fatalf("tracked %+v", updated)
	}
	unchanged := func(value Tracked) (Location, bool) {
		return Location{Path: value.Path, StartLine: value.StartLine, EndLine: value.EndLine}, true
	}
	introduced := reported("n2", divideTitle, divideClaim, 10, 12)
	for _, test := range []struct {
		name        string
		stored      bool
		finding     Finding
		wholeBranch bool
		want        bool
	}{
		{"another review does not make it introduced", true, introduced, false, true},
		{"another review does not make it pre-existing", false, finding, false, false},
		{"a review of the whole branch makes it introduced", true, introduced, true, false},
		{"a review of the whole branch makes it pre-existing", false, finding, true, true},
	} {
		stored := trackedDivide()
		stored.PreExisting = test.stored
		keys, later, _ := Track([]Tracked{stored}, Review{Repository: "app", Head: secondHead, At: secondAt, Findings: []Finding{test.finding}, Locate: unchanged, WholeBranch: test.wholeBranch})
		if keys[test.finding.Identity] != stored.Key || later[0].PreExisting != test.want {
			t.Errorf("%s: keys %v, tracked %+v", test.name, keys, later[0])
		}
	}
	encoded, err := Encode(updated, firstAt)
	if err != nil || !strings.Contains(string(encoded), `"pre_existing": true`) {
		t.Fatalf("encoded %s %v", encoded, err)
	}
	if decoded, err := Decode(encoded); err != nil || !decoded[0].PreExisting {
		t.Fatalf("decoded %+v %v", decoded, err)
	}
	old := mustEncode(t, trackedDivide())
	if decoded, err := Decode(old); strings.Contains(string(old), "pre_existing") || err != nil || decoded[0].PreExisting {
		t.Fatalf("an introduced finding: %s %v", old, err)
	}
}

// A tracked finding keeps the routes of every model that reported it,
// sorted and each once. A report that does not say, a route that is not
// complete or too many routes leave it with none, and it never gets them
// back. The store reads only such a list.
func TestTrackKeepsTheFindersOfEveryReport(t *testing.T) {
	route := func(record, model string) reviewapp.Route {
		return reviewapp.Route{Record: strings.Repeat(record, 64), Zone: "remote", Provider: "ollama-cloud", Adapter: "chat-completions", Connection: "default", Model: model}
	}
	a, b, c := route("a", "gemma4:31b"), route("b", "qwen3.5:397b"), route("c", "glm-5")
	unchanged := func(value Tracked) (Location, bool) {
		return Location{Path: value.Path, StartLine: value.StartLine, EndLine: value.EndLine}, true
	}
	report := func(finders ...reviewapp.Route) []Finding {
		finding := reported("n1", divideTitle, divideClaim, 10, 12)
		finding.Finders = finders
		return []Finding{finding}
	}
	_, tracked, _ := Track([]Tracked{}, Review{Repository: "app", Head: firstHead, At: firstAt, Findings: report(b, a, b)})
	if len(tracked) != 1 || !slices.Equal(tracked[0].Finders, []reviewapp.Route{a, b}) {
		t.Fatalf("first report: %+v", tracked)
	}
	for _, test := range []struct {
		name    string
		finders []reviewapp.Route
		want    []reviewapp.Route
	}{
		{"another model", []reviewapp.Route{c}, []reviewapp.Route{a, b, c}},
		{"unknown models", nil, nil},
		{"known again", []reviewapp.Route{a}, nil},
	} {
		_, tracked, _ = Track(tracked, Review{Repository: "app", Head: secondHead, At: secondAt, Findings: report(test.finders...), Locate: unchanged})
		if len(tracked) != 1 || !slices.Equal(tracked[0].Finders, test.want) {
			t.Fatalf("%s: %+v", test.name, tracked)
		}
	}
	incomplete := a
	incomplete.Record = "a"
	many := make([]reviewapp.Route, 0, maxFinders+1)
	for index := range maxFinders + 1 {
		many = append(many, route("d", fmt.Sprintf("model-%02d", index)))
	}
	for name, finders := range map[string][]reviewapp.Route{"incomplete": {a, incomplete}, "too many": many} {
		if _, tracked, _ := Track([]Tracked{}, Review{Repository: "app", Head: firstHead, At: firstAt, Findings: report(finders...)}); len(tracked) != 1 || tracked[0].Finders != nil {
			t.Fatalf("%s: %+v", name, tracked)
		}
	}
	stored := trackedDivide()
	stored.Finders = []reviewapp.Route{a, b}
	encoded := mustEncode(t, stored)
	if decoded, err := Decode(encoded); err != nil || !slices.Equal(decoded[0].Finders, stored.Finders) {
		t.Fatalf("finders do not read back: %v", err)
	}
	for name, finders := range map[string][]reviewapp.Route{"out of order": {b, a}, "twice": {a, a}, "incomplete": {incomplete}, "too many": many} {
		stored.Finders = finders
		if stored.valid() == nil {
			t.Errorf("%s: finders were valid", name)
		}
	}
}

// A pair is kept only when each side's best choice among all candidates is
// the other.
func TestPairUpKeepsOnlyPairsThatChooseEachOther(t *testing.T) {
	for _, test := range []struct {
		name       string
		candidates []candidate
		want       map[int]int
	}{
		{"each prefers the other", []candidate{{0, 0, 10, 1}, {1, 1, 8, 1}}, map[int]int{0: 0, 1: 1}},
		{"a new finding that prefers a taken tracked finding", []candidate{{0, 0, 10, 1}, {0, 1, 9, 1}, {1, 1, 8, 1}}, map[int]int{0: 0}},
		{"a tracked finding that prefers a taken new finding", []candidate{{0, 0, 10, 1}, {1, 0, 9, 1}, {1, 1, 8, 1}}, map[int]int{0: 0}},
		{"a tracked finding with two equal best", []candidate{{0, 0, 10, 1}, {0, 1, 10, 1}, {1, 1, 8, 1}}, map[int]int{}},
		{"a new finding with two equal best", []candidate{{0, 0, 10, 1}, {1, 0, 10, 1}, {1, 1, 8, 1}}, map[int]int{}},
		{"shared words break an equal overlap", []candidate{{0, 0, 10, 2}, {0, 1, 10, 1}, {1, 1, 8, 1}}, map[int]int{0: 0}},
	} {
		if got := pairUp(test.candidates); !maps.Equal(got, test.want) {
			t.Errorf("%s: pairs %v, want %v", test.name, got, test.want)
		}
	}
}
