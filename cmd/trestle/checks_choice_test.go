package main

import (
	"slices"
	"testing"

	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/localreview"
)

// A review, alone or a set, asks for at most review.MaxAuthoredChecks
// checks in all: the highest-ranked findings whose language has a framework
// that ran, each from the member whose checker verified it. Pre-existing
// findings, findings of another language and findings of a member that
// cannot be asked are passed over.
func TestModelChecksAreChosenFromTheRankedFindings(t *testing.T) {
	finding := func(id, path string) localreview.ReportFinding {
		return localreview.ReportFinding{Identity: "finding-" + id, SourceIdentity: "verified-" + id, Path: path}
	}
	group := func(value localreview.ReportFinding, preExisting bool) localreview.MergedFinding {
		return localreview.MergedFinding{Finding: value, Contributors: []localreview.FindingContributor{{Identity: value.Identity, PreExisting: preExisting}}}
	}
	general := []localreview.ReportFinding{finding("a", "a/a.go"), finding("b", "b/b.py"), finding("c", "c/notes.md")}
	specialist := []localreview.ReportFinding{finding("d", "d/d.go"), finding("e", "e/e.go"), finding("f", "f/f.go")}
	closed := []localreview.ReportFinding{finding("g", "g/g.go")}
	groups := []localreview.MergedFinding{
		group(closed[0], false), group(general[2], false), group(specialist[0], true), group(specialist[1], false),
		group(general[1], false), group(general[0], false), group(specialist[2], false), group(finding("h", "h/h.go"), false),
	}
	chosen := chooseModelChecks([][]localreview.ReportFinding{general, specialist, nil}, groups, []string{review.TestFrameworkGo})
	want := []modelCheckChoice{{member: 1, finding: "finding-e", verified: "verified-e"}, {member: 0, finding: "finding-a", verified: "verified-a"}, {member: 1, finding: "finding-f", verified: "verified-f"}}
	if !slices.Equal(chosen, want) {
		t.Fatalf("chosen = %+v, want %+v", chosen, want)
	}
	if python := chooseModelChecks([][]localreview.ReportFinding{general, specialist}, groups, []string{review.TestFrameworkPytest}); !slices.Equal(python, []modelCheckChoice{{member: 0, finding: "finding-b", verified: "verified-b"}}) {
		t.Fatalf("python checks = %+v", python)
	}
	if none := chooseModelChecks([][]localreview.ReportFinding{general, specialist}, nil, []string{review.TestFrameworkGo}); none != nil {
		t.Fatalf("checks without findings = %+v", none)
	}
}
