package findingtrack

import (
	"maps"
	"strings"
	"testing"
	"time"
)

var (
	firstHead  = strings.Repeat("1", 40)
	secondHead = strings.Repeat("2", 40)
	firstAt    = time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	secondAt   = firstAt.Add(time.Hour)
	divide     = Declaration{Kind: "function", Name: "Divide"}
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
	return Tracked{Key: "F-aaaaaaaaaaaa", State: StateOpen, Severity: "high", Category: "correctness", Title: divideTitle, Claim: divideClaim, Path: "calc.go", Side: SideHead, StartLine: 10, EndLine: 12, Declaration: &divide, FirstSeen: Seen{At: firstAt, Commit: firstHead}, LastSeen: Seen{At: firstAt, Commit: firstHead}}
}

func reported(identity, title, claim string, start, end uint32) Finding {
	return Finding{Identity: identity, Severity: "high", Category: "correctness", Title: title, Claim: claim, Path: "calc.go", Side: SideHead, StartLine: start, EndLine: end}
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
			keys, updated := Track([]Tracked{stored}, Review{Repository: "app-0123456789abcdef", Head: secondHead, At: secondAt, Findings: test.findings, Locate: test.locate, Declaration: test.declared, Covered: func(Tracked, string) bool { return true }})
			if len(keys) != len(test.findings) {
				t.Fatalf("keys %v for %d findings", keys, len(test.findings))
			}
			for _, finding := range test.findings {
				key := keys[finding.Identity]
				if (key == stored.Key) != (finding.Identity == test.matched) || !keyPattern.MatchString(key) {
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
	_, updated := Track([]Tracked{stored}, Review{Repository: "app", Head: secondHead, At: secondAt, Covered: func(Tracked, string) bool { return false }})
	if updated[0].State != StateOpen {
		t.Fatalf("not covered: %+v", updated[0])
	}
	stored.State = StateNotReported
	keys, updated := Track([]Tracked{stored}, Review{Repository: "app", Head: secondHead, At: secondAt, Findings: []Finding{reported("n1", divideTitle, divideClaim, 10, 12)}})
	if keys["n1"] != stored.Key || updated[0].State != StateOpen || len(updated) != 1 {
		t.Fatalf("reported again: %v %+v", keys, updated)
	}
}

// Two reviews of the same code give their findings the same keys, though
// each review names its findings with its own identities.
func TestKeysStayTheSameAcrossTwoReviewsOfTheSameCode(t *testing.T) {
	first := []Finding{reported("run1-a", divideTitle, divideClaim, 10, 12), reported("run1-b", overflowTitle, overflowClaim, 20, 22)}
	keys, tracked := Track(nil, Review{Repository: "app", Head: firstHead, At: firstAt, Findings: first})
	if len(tracked) != 2 || keys["run1-a"] == keys["run1-b"] {
		t.Fatalf("first review: %v %+v", keys, tracked)
	}
	same := func(value Tracked) (Location, bool) {
		return Location{Path: value.Path, StartLine: value.StartLine, EndLine: value.EndLine}, true
	}
	second := []Finding{reported("run2-b", overflowTitle, overflowClaim, 20, 22), reported("run2-a", divideTitle, divideClaim, 10, 12)}
	again, retracked := Track(tracked, Review{Repository: "app", Head: firstHead, At: secondAt, Findings: second, Locate: same})
	if again["run2-a"] != keys["run1-a"] || again["run2-b"] != keys["run1-b"] || len(retracked) != 2 {
		t.Fatalf("second review: %v, first %v, tracked %+v", again, keys, retracked)
	}
}

// A key is never derived from wording, and no two tracked findings share
// one.
func TestNewKeysAreUniqueAndFollowTheFirstIdentity(t *testing.T) {
	used := map[string]bool{}
	first := newKey("app", "identity", used)
	if !keyPattern.MatchString(first) || newKey("app", "identity", map[string]bool{}) != first {
		t.Fatalf("key %q is not stable", first)
	}
	if again := newKey("app", "identity", used); again == first || !keyPattern.MatchString(again) {
		t.Fatalf("a used key was given again: %q", again)
	}
	if newKey("other", "identity", map[string]bool{}) == first {
		t.Fatal("two repositories share a key")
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
