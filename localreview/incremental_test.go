package localreview

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

var carriedSince = strings.Repeat("3f", 20)

// cleanResult is a completed review whose every candidate the checker
// rejected: no_candidates, inconclusive.
func cleanResult(t *testing.T) Result {
	t.Helper()
	f := newRmModelFixture(t, rmModelFixtureOptions{verificationMode: "rejected"})
	s := rmSession(t, rmOptions(t, f, rmNewClock()))
	result, err := s.Run(context.Background(), rmPrepare(t, s, f, "carried"))
	if err != nil || result.wire.Status != "no_candidates" || result.CIDisposition() != "inconclusive" {
		t.Fatalf("review: %v status=%s ci=%s", err, result.wire.Status, result.CIDisposition())
	}
	return result
}

func carried(key, severity, state string, preExisting bool) CarriedFinding {
	return CarriedFinding{Key: key, Severity: severity, Category: "correctness", Title: "Division by zero in Divide", Path: "carried/calc.go", StartLine: 3, EndLine: 4, PreExisting: preExisting, State: state}
}

// Carried open and not rechecked findings count under every exit policy as
// if the review had found them; ignored and pre-existing ones block nothing.
func TestCarriedFindingsCountUnderEveryExitPolicy(t *testing.T) {
	plain := cleanResult(t)
	for _, test := range []struct {
		name    string
		finding CarriedFinding
		ci      string
		// codes are the exit codes under default, findings, strict and
		// always-zero.
		codes [4]int
	}{
		{"nothing carried", carried("F-000000000001", "high", CarriedIgnored, false), "inconclusive", [4]int{3, 0, 0, 0}},
		{"open high", carried("F-000000000002", "high", CarriedOpen, false), "blocked", [4]int{4, 4, 4, 0}},
		{"not rechecked critical", carried("F-000000000003", "critical", CarriedNotRechecked, false), "blocked", [4]int{4, 4, 4, 0}},
		{"open medium", carried("F-000000000004", "medium", CarriedOpen, false), "blocked", [4]int{4, 0, 4, 0}},
		{"open low", carried("F-000000000005", "low", CarriedOpen, false), "inconclusive", [4]int{3, 0, 3, 0}},
		{"pre-existing high", carried("F-000000000006", "high", CarriedOpen, true), "inconclusive", [4]int{3, 0, 3, 0}},
		{"no longer found critical", carried("F-000000000008", "critical", CarriedNoLongerFound, false), "inconclusive", [4]int{3, 0, 0, 0}},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := WithCarriedFindings(plain, NewIncremental(carriedSince, []CarriedFinding{test.finding}))
			if result.CIDisposition() != test.ci || result.wire.Status != "no_candidates" {
				t.Fatalf("status %s ci %s, want ci %s", result.wire.Status, result.CIDisposition(), test.ci)
			}
			for index, policy := range []ExitPolicy{ExitPolicyDefault, ExitPolicyFindings, ExitPolicyStrict, ExitPolicyAlwaysZero} {
				if code := result.ExitCodeFor(policy); code != test.codes[index] {
					t.Errorf("%s: exit %d, want %d", policy, code, test.codes[index])
				}
			}
		})
	}
	// Carried findings never lower a blocked review.
	blocked, _ := blockedFindingsResult(t)
	if result := WithCarriedFindings(blocked, NewIncremental(carriedSince, []CarriedFinding{carried("F-000000000007", "low", CarriedIgnored, false)})); result.CIDisposition() != "blocked" || result.ExitCodeFor(ExitPolicyFindings) != 4 {
		t.Fatalf("a blocked review was relaxed: ci %s", result.CIDisposition())
	}
}

// Text, Markdown and JSON list the carried findings in their two sections,
// each with its key.
func TestCarriedFindingsAreListedWithTheirKeys(t *testing.T) {
	result := WithCarriedFindings(cleanResult(t), NewIncremental(carriedSince, []CarriedFinding{
		carried("F-00000000000c", "low", CarriedIgnored, false),
		carried("F-00000000000a", "high", CarriedOpen, false),
		carried("F-00000000000b", "medium", CarriedNotRechecked, false),
	}))
	encoded, text, markdown := renderedResult(t, result)
	if !strings.Contains(encoded, `"incremental":{"since":"`+carriedSince+`","carried":[{"key":"F-00000000000a","severity":"high","category":"correctness","title":"Division by zero in Divide","path":"carried/calc.go","start_line":3,"end_line":4,"pre_existing":false,"state":"open"},{"key":"F-00000000000b",`) {
		t.Fatalf("JSON:\n%s", encoded)
	}
	for _, want := range []string{"still open since 3f3f3f3f3f3f: 2\n", "carried: high Division by zero in Divide\nsource: carried/calc.go:3-4\nkey: F-00000000000a\n", "key: F-00000000000c\ncategory: correctness\nstate: ignored by you; it never blocks CI\n", "not rechecked: 1\n", "key: F-00000000000b\n"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text lacks %q:\n%s", want, text)
		}
	}
	for _, want := range []string{"### Still open since `3f3f3f3f3f3f`", "### Not rechecked", "`F-00000000000a`", "Ignored by you; it never blocks CI."} {
		if !strings.Contains(markdown, want) {
			t.Fatalf("Markdown lacks %q:\n%s", want, markdown)
		}
	}
	if report, err := result.Report(); err != nil || report.Incremental == nil || len(report.Incremental.Carried) != 3 {
		t.Fatalf("report: %+v %v", report.Incremental, err)
	}
}

// Findings the checker no longer found are listed in a section of their own
// after the counted ones, with the recheck line, in every output.
func TestNoLongerFoundFindingsAreListedApart(t *testing.T) {
	incremental := NewIncremental(carriedSince, []CarriedFinding{
		carried("F-00000000000d", "critical", CarriedNoLongerFound, false),
		carried("F-00000000000e", "low", CarriedNotRechecked, false),
	})
	incremental.Recheck = "Rechecked 2 earlier findings: 1 still open, 1 no longer found."
	if incremental.Carried[0].Key != "F-00000000000e" {
		t.Fatalf("a finding no longer found is listed before a counted one: %+v", incremental.Carried)
	}
	result := WithCarriedFindings(cleanResult(t), incremental)
	encoded, text, markdown := renderedResult(t, result)
	if !strings.Contains(encoded, `"state":"no_longer_found"}],"recheck":"Rechecked 2 earlier findings: 1 still open, 1 no longer found."}`) {
		t.Fatalf("JSON:\n%s", encoded)
	}
	for _, want := range []string{"no longer found: 1\nnote: " + CarriedNoLongerFoundNote + "\n", "key: F-00000000000d\n", "recheck: Rechecked 2 earlier findings"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text lacks %q:\n%s", want, text)
		}
	}
	if !strings.Contains(markdown, "### No longer found") || !strings.Contains(markdown, "Rechecked 2 earlier findings") {
		t.Fatalf("Markdown:\n%s", markdown)
	}
	if _, _, gone := result.wire.Incremental.Sections(); len(gone) != 1 || gone[0].Key != "F-00000000000d" {
		t.Fatalf("sections: %+v", gone)
	}
	raised, err := EncodeResult(result)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseCompletedResult(raised); err != nil {
		t.Fatalf("a result with a finding no longer found was refused: %v", err)
	}
	if _, err := ParseCompletedResult(bytes.Replace(raised, []byte("1 no longer found."), []byte("1 no longer found.\\n"), 1)); err == nil {
		t.Fatal("a recheck line of two lines was imported")
	}
}

// A list too long for the result's bounds is shortened, never dropped from
// the exit status.
func TestTooManyCarriedFindingsAreCounted(t *testing.T) {
	var many []CarriedFinding
	for index := range 400 {
		value := carried(fmt.Sprintf("F-%012x", index), "high", CarriedOpen, false)
		value.Title = strings.Repeat("t", 4000)
		many = append(many, value)
	}
	result := WithCarriedFindings(cleanResult(t), NewIncremental(carriedSince, many))
	listed := result.wire.Incremental
	if listed == nil || listed.Unlisted == 0 || len(listed.Carried)+listed.Unlisted != 400 || result.CIDisposition() != "blocked" || result.ExitCodeFor(ExitPolicyFindings) != 4 {
		t.Fatalf("listed %v, ci %s", listed != nil, result.CIDisposition())
	}
	if _, text, _ := renderedResult(t, result); !strings.Contains(text, "carried, not listed: ") {
		t.Fatalf("text does not count the unlisted findings")
	}
}

// A parsed incremental record may only have raised the disposition, and it
// is never applied to exit policies.
func TestAParsedIncrementalRecordRaisesOnly(t *testing.T) {
	plain := cleanResult(t)
	raised, err := EncodeResult(WithCarriedFindings(plain, NewIncremental(carriedSince, []CarriedFinding{carried("F-000000000001", "high", CarriedOpen, false)})))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseCompletedResult(raised)
	if err != nil {
		t.Fatalf("a raised result was refused: %v", err)
	}
	if parsed.ExitCodeFor(ExitPolicyDefault) != 4 || parsed.ExitCodeFor(ExitPolicyStrict) != 0 || parsed.ExitCodeFor(ExitPolicyFindings) != 0 {
		t.Fatal("a parsed incremental list was applied to an exit policy")
	}
	ignored, err := EncodeResult(WithCarriedFindings(plain, NewIncremental(carriedSince, []CarriedFinding{carried("F-000000000001", "high", CarriedIgnored, false)})))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseCompletedResult(ignored); err != nil {
		t.Fatalf("a result with an ignored carried finding was refused: %v", err)
	}
	for name, value := range map[string][]byte{
		"lowered":           bytes.Replace(raised, []byte(`"ci_disposition":"blocked"`), []byte(`"ci_disposition":"inconclusive"`), 1),
		"raised by nothing": bytes.Replace(ignored, []byte(`"ci_disposition":"inconclusive"`), []byte(`"ci_disposition":"blocked"`), 1),
		"unknown field":     bytes.Replace(raised, []byte(`"state":"open"`), []byte(`"state":"open","muted":true`), 1),
		"key":               bytes.Replace(raised, []byte(`"key":"F-000000000001"`), []byte(`"key":"F-1"`), 1),
		"state":             bytes.Replace(raised, []byte(`"state":"open"`), []byte(`"state":"closed"`), 1),
		"since":             bytes.Replace(raised, []byte(carriedSince), []byte("HEAD"), 1),
		"path":              bytes.Replace(raised, []byte(`"path":"carried/calc.go"`), []byte(`"path":"../carried/calc.go"`), 1),
	} {
		if _, err := ParseCompletedResult(value); err == nil {
			t.Errorf("%s: imported", name)
		}
	}
}
