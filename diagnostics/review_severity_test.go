package diagnostics

import (
	"bytes"
	"strings"
	"testing"
)

func leveledFinding(t *testing.T, side LineSide, path string, start uint32, title string, level ReviewSeverity) Finding {
	t.Helper()
	finding, err := NewFindingOnSide(strings.Repeat("a", 64), hashValue(title+side.String()), title, "Verified by an independent route.", level.Severity(), path, side, start, start+1, []string{strings.Repeat("c", 64)})
	if err != nil {
		t.Fatal(err)
	}
	finding, err = finding.WithReviewSeverity(level)
	if err != nil {
		t.Fatal(err)
	}
	return finding
}

func TestReviewSeverityMapsToDiagnosticSeverity(t *testing.T) {
	for _, test := range []struct {
		level    ReviewSeverity
		severity Severity
		derived  ReviewSeverity
		rank     int
	}{
		{ReviewSeverityCritical, SeverityError, ReviewSeverityHigh, 4},
		{ReviewSeverityHigh, SeverityError, ReviewSeverityHigh, 3},
		{ReviewSeverityMedium, SeverityWarning, ReviewSeverityMedium, 2},
		{ReviewSeverityLow, SeverityInformation, ReviewSeverityLow, 1},
	} {
		parsed, ok := ParseReviewSeverity(string(test.level))
		if !ok || parsed != test.level || test.level.Severity() != test.severity || ReviewSeverityOf(test.severity) != test.derived || test.level.Rank() != test.rank {
			t.Fatalf("level %s", test.level)
		}
	}
	if ReviewSeverityOf(SeverityHint) != ReviewSeverityLow || ReviewSeverityOf(0) != "" {
		t.Fatal("hint or unknown severity derived another level")
	}
	for _, value := range []string{"", "error", "Critical", "hint"} {
		if _, ok := ParseReviewSeverity(value); ok || ReviewSeverity(value).Rank() != 0 {
			t.Fatalf("%q accepted", value)
		}
	}
}

func TestFindingRecordsReviewSeverityUnderNewIdentity(t *testing.T) {
	plain := sidedFinding(t, LineSideHead, "calc.go", 4, "Head issue")
	if plain.RecordsReviewSeverity() || plain.ReviewSeverity() != ReviewSeverityHigh {
		t.Fatal("a finding without a recorded level does not derive high from error")
	}
	critical, err := plain.WithReviewSeverity(ReviewSeverityCritical)
	if err != nil || !critical.RecordsReviewSeverity() || critical.ReviewSeverity() != ReviewSeverityCritical || critical.Severity() != SeverityError || critical.Identity() == plain.Identity() || critical.Validate() != nil {
		t.Fatalf("critical=%v", err)
	}
	high, err := plain.WithReviewSeverity(ReviewSeverityHigh)
	if err != nil || high.Identity() == critical.Identity() || high.Identity() == plain.Identity() {
		t.Fatalf("high and critical findings share an identity: %v", err)
	}
	for name, level := range map[string]ReviewSeverity{"another scale": ReviewSeverityMedium, "unknown": "severe", "empty": ""} {
		if _, err := plain.WithReviewSeverity(level); err == nil {
			t.Fatalf("%s level accepted", name)
		}
	}
	if _, err := critical.WithReviewSeverity(ReviewSeverityHigh); err == nil {
		t.Fatal("a recorded level was replaced")
	}
}

// A hint finding records low and stays a hint; no other level takes a hint.
func TestLowAllowsAHint(t *testing.T) {
	for _, test := range []struct {
		level    ReviewSeverity
		severity Severity
		allows   bool
	}{
		{ReviewSeverityLow, SeverityInformation, true},
		{ReviewSeverityLow, SeverityHint, true},
		{ReviewSeverityLow, SeverityWarning, false},
		{ReviewSeverityMedium, SeverityHint, false},
		{ReviewSeverityHigh, SeverityHint, false},
		{ReviewSeverityCritical, SeverityHint, false},
		{ReviewSeverityCritical, SeverityError, true},
		{"severe", SeverityHint, false},
		{ReviewSeverityLow, 0, false},
	} {
		if test.level.Allows(test.severity) != test.allows {
			t.Fatalf("%s allows %d: %t", test.level, test.severity, !test.allows)
		}
	}
	hint, err := NewFinding(strings.Repeat("a", 64), hashValue("hint"), "Naming", "Verified by an independent route.", SeverityHint, "calc.go", 4, 4, []string{strings.Repeat("c", 64)})
	if err != nil {
		t.Fatal(err)
	}
	low, err := hint.WithReviewSeverity(ReviewSeverityLow)
	if err != nil || low.Severity() != SeverityHint || low.ReviewSeverity() != ReviewSeverityLow {
		t.Fatalf("hint at low: %v", err)
	}
	for _, level := range []ReviewSeverity{ReviewSeverityMedium, ReviewSeverityHigh, ReviewSeverityCritical} {
		if _, err := hint.WithReviewSeverity(level); err == nil {
			t.Fatalf("hint at %s accepted", level)
		}
	}
	set, err := verifiedSetWith(t, low)
	if err != nil || set.SchemaVersion() != 9 {
		t.Fatalf("set=%v", err)
	}
	encoded := mustEncodeSet(t, set)
	if !bytes.Contains(encoded, []byte(`"severity":"hint","review_severity":"low"`)) {
		t.Fatalf("encoded=%s", encoded)
	}
	if parsed, err := ParseSet(encoded); err != nil || parsed.Identity() != set.Identity() || parsed.Findings()[0].Severity() != SeverityHint {
		t.Fatalf("hint at low does not read back: %v", err)
	}
	for _, level := range []string{"medium", "high", "critical"} {
		tampered := bytes.Replace(encoded, []byte(`"review_severity":"low"`), []byte(`"review_severity":"`+level+`"`), 1)
		if _, err := ParseSet(tampered); err == nil {
			t.Fatalf("hint at %s read back", level)
		}
	}
}

// Findings that differ only by their recorded level share no identity, and a
// set holding one identity twice is refused wherever the copies sort.
func TestSetRefusesARepeatedIdentityAnywhere(t *testing.T) {
	plain := sidedFinding(t, LineSideHead, "calc.go", 4, "Head issue")
	high, err := plain.WithReviewSeverity(ReviewSeverityHigh)
	if err != nil {
		t.Fatal(err)
	}
	critical, err := plain.WithReviewSeverity(ReviewSeverityCritical)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifiedSetWith(t, high, critical); err != nil {
		t.Fatalf("distinct levels refused: %v", err)
	}
	if _, err := verifiedSetWith(t, high, critical, high); err == nil {
		t.Fatal("a set holding one identity twice apart was accepted")
	}
}

func TestReviewSeverityUsesVersion9(t *testing.T) {
	critical := leveledFinding(t, LineSideHead, "calc.go", 4, "Unchecked divisor", ReviewSeverityCritical)
	high := leveledFinding(t, LineSideHead, "calc.go", 9, "Lost error", ReviewSeverityHigh)
	set, err := verifiedSetWith(t, critical, high)
	if err != nil || set.SchemaVersion() != 9 {
		t.Fatalf("recorded levels did not select version 9: %v", err)
	}
	encoded := mustEncodeSet(t, set)
	if !bytes.Contains(encoded, []byte(`"schema_version":9`)) || !bytes.Contains(encoded, []byte(`"severity":"error","review_severity":"critical"`)) || !bytes.Contains(encoded, []byte(`"severity":"error","review_severity":"high"`)) {
		t.Fatalf("encoded=%s", encoded)
	}
	parsed, err := ParseSet(encoded)
	if err != nil || parsed.Identity() != set.Identity() || parsed.SchemaVersion() != 9 || !bytes.Equal(encoded, mustEncodeSet(t, parsed)) {
		t.Fatalf("version 9 does not read back: %v", err)
	}
	if findings := parsed.Findings(); findings[0].ReviewSeverity() != ReviewSeverityCritical || findings[1].ReviewSeverity() != ReviewSeverityHigh {
		t.Fatal("review severities did not read back")
	}
	if _, err := verifiedSetWith(t, critical, sidedFinding(t, LineSideHead, "calc.go", 12, "Unleveled")); err == nil {
		t.Fatal("a set with a level on some findings only was accepted")
	}
	for name, tampered := range map[string][]byte{
		"version 5 with levels":     bytes.Replace(encoded, []byte(`"schema_version":9`), []byte(`"schema_version":5`), 1),
		"version 8 with levels":     bytes.Replace(encoded, []byte(`"schema_version":9`), []byte(`"schema_version":8`), 1),
		"critical relabeled high":   bytes.Replace(encoded, []byte(`"review_severity":"critical"`), []byte(`"review_severity":"high"`), 1),
		"level of another scale":    bytes.Replace(encoded, []byte(`"review_severity":"critical"`), []byte(`"review_severity":"medium"`), 1),
		"unknown level":             bytes.Replace(encoded, []byte(`"review_severity":"critical"`), []byte(`"review_severity":"severe"`), 1),
		"one finding without level": bytes.Replace(encoded, []byte(`,"review_severity":"high"`), nil, 1),
	} {
		if _, err := ParseSet(tampered); err == nil {
			t.Fatalf("%s read back", name)
		}
	}
}

func TestVersion9CarriesBaseSideFindings(t *testing.T) {
	base := leveledFinding(t, LineSideBase, "calc.go", 2, "Removed guard", ReviewSeverityCritical)
	set, err := verifiedSetWith(t, base)
	if err != nil || set.SchemaVersion() != 9 {
		t.Fatalf("set=%v", err)
	}
	encoded := mustEncodeSet(t, set)
	parsed, err := ParseSet(encoded)
	if err != nil || parsed.Findings()[0].Side() != LineSideBase || parsed.Findings()[0].ReviewSeverity() != ReviewSeverityCritical {
		t.Fatalf("base-side version 9 does not read back: %v", err)
	}
}

func TestEarlierVersionsDeriveTheReviewSeverity(t *testing.T) {
	head, err := verifiedSetWith(t, sidedFinding(t, LineSideHead, "calc.go", 4, "Head issue"))
	if err != nil || head.SchemaVersion() != 5 {
		t.Fatalf("head=%v", err)
	}
	base, err := verifiedSetWith(t, sidedFinding(t, LineSideBase, "calc.go", 2, "Removed guard"))
	if err != nil || base.SchemaVersion() != 8 {
		t.Fatalf("base=%v", err)
	}
	for _, set := range []Set{head, base} {
		encoded := mustEncodeSet(t, set)
		if bytes.Contains(encoded, []byte(`"review_severity"`)) {
			t.Fatalf("version %d records a review severity", set.SchemaVersion())
		}
		parsed, err := ParseSet(encoded)
		if err != nil || parsed.Findings()[0].RecordsReviewSeverity() || parsed.Findings()[0].ReviewSeverity() != ReviewSeverityHigh {
			t.Fatalf("version %d does not show high: %v", set.SchemaVersion(), err)
		}
	}
	if _, err := ParseSet(mustEncodeSetVersion(t, head, 9)); err == nil {
		t.Fatal("version 9 without review severities read back")
	}
}

func TestFinalSetCarriesVersion9Verification(t *testing.T) {
	deterministic, err := deterministicSetAtCount(t, "run-sides", 1)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := verifiedSetWith(t, leveledFinding(t, LineSideHead, "calc.go", 4, "Unchecked divisor", ReviewSeverityCritical))
	if err != nil || verified.SchemaVersion() != 9 {
		t.Fatalf("verified=%v", err)
	}
	final, err := NewFinalReviewSet(deterministic.Scope(), deterministic.SnapshotIdentity(), deterministic.HeadRevision(), FinalOutcomeCompleted, deterministic, verified)
	if err != nil || final.SchemaVersion() != 7 || final.Findings()[0].ReviewSeverity() != ReviewSeverityCritical {
		t.Fatalf("final=%v", err)
	}
	encoded := mustEncodeSet(t, final)
	if !bytes.Contains(encoded, []byte(`"verified":{"contract":"open-trestle/review-diagnostic-set","schema_version":9`)) {
		t.Fatalf("final set does not embed version 9: %s", encoded)
	}
	parsed, err := ParseSet(encoded)
	if err != nil || parsed.Identity() != final.Identity() || !bytes.Equal(encoded, mustEncodeSet(t, parsed)) || parsed.Findings()[0].ReviewSeverity() != ReviewSeverityCritical {
		t.Fatalf("final set does not read back: %v", err)
	}
}

// A bound records the reported level beside the checker's under a new
// identity, reads back, and is refused where it would not lower the level.
func TestSeverityBoundRecordsTheReportedLevel(t *testing.T) {
	critical := leveledFinding(t, LineSideHead, "calc_test.go", 4, "Unchecked divisor", ReviewSeverityCritical)
	bounded, err := critical.WithSeverityBound(SeverityBoundTestFiles)
	if err != nil || bounded.Identity() == critical.Identity() || bounded.ReviewSeverity() != ReviewSeverityCritical || bounded.Severity() != SeverityError ||
		bounded.ReportedReviewSeverity() != ReviewSeverityMedium || bounded.ReportedSeverity() != SeverityWarning || bounded.SeverityBound() != SeverityBoundTestFiles {
		t.Fatalf("bounded finding: %v", err)
	}
	if note := bounded.SeverityNote(); note != "the host lowered the level from critical to medium: the finding is in a test file" {
		t.Fatalf("note = %q", note)
	}
	if critical.ReportedReviewSeverity() != ReviewSeverityCritical || critical.ReportedSeverity() != SeverityError || critical.SeverityNote() != "" {
		t.Fatal("an unbounded finding does not report its own level")
	}
	high := leveledFinding(t, LineSideHead, "calc.go", 9, "Lost error", ReviewSeverityHigh)
	set, err := verifiedSetWith(t, bounded, high)
	if err != nil || set.SchemaVersion() != 9 {
		t.Fatalf("set: %v", err)
	}
	encoded := mustEncodeSet(t, set)
	if !bytes.Contains(encoded, []byte(`"review_severity":"critical","reported_severity":"medium","severity_bound":"test_files"`)) || bytes.Count(encoded, []byte(`"severity_bound"`)) != 1 {
		t.Fatalf("encoded=%s", encoded)
	}
	parsed, err := ParseSet(encoded)
	if err != nil || parsed.Identity() != set.Identity() {
		t.Fatalf("the bound does not read back: %v", err)
	}
	for _, finding := range parsed.Findings() {
		if finding.Identity() == bounded.Identity() && finding.SeverityBound() != SeverityBoundTestFiles {
			t.Fatal("the bound does not read back")
		}
	}
	for name, tampered := range map[string][]byte{
		"reported level not the ceiling": bytes.Replace(encoded, []byte(`"reported_severity":"medium"`), []byte(`"reported_severity":"low"`), 1),
		"no reported level":              bytes.Replace(encoded, []byte(`"reported_severity":"medium",`), nil, 1),
		"unknown bound":                  bytes.Replace(encoded, []byte(`"severity_bound":"test_files"`), []byte(`"severity_bound":"style"`), 1),
		"bound the identity omits":       bytes.Replace(encoded, []byte(`"review_severity":"high"`), []byte(`"review_severity":"high","reported_severity":"medium","severity_bound":"test_files"`), 1),
	} {
		if _, err := ParseSet(tampered); err == nil {
			t.Fatalf("%s read back", name)
		}
	}
	medium := leveledFinding(t, LineSideHead, "calc.go", 12, "Slow loop", ReviewSeverityMedium)
	if _, err := medium.WithSeverityBound(SeverityBoundTestFiles); err == nil {
		t.Fatal("a bound that does not lower the level was accepted")
	}
	if _, err := sidedFinding(t, LineSideHead, "calc.go", 4, "Head issue").WithSeverityBound(SeverityBoundDocumentationFiles); err == nil {
		t.Fatal("a bound on a finding without a review severity was accepted")
	}
	if _, err := bounded.WithSeverityBound(SeverityBoundDocumentationFiles); err == nil {
		t.Fatal("a second bound was accepted")
	}
}
