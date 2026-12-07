package lspserver

import (
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/audit"
	"github.com/georgejieh/open-trestle/diagnostics"
)

// A critical finding goes out as the protocol's Error, like a high one.
func TestCriticalFindingSendsTheProtocolSeverity(t *testing.T) {
	scope, _ := audit.NewReviewScope("tenant-a", "repo-a", "run-a")
	plain, err := diagnostics.NewFinding(strings.Repeat("a", 64), strings.Repeat("b", 64), "Nil access", "The value may be nil.", diagnostics.SeverityError, "internal/example.go", 3, 4, []string{"evidence-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, level := range []diagnostics.ReviewSeverity{diagnostics.ReviewSeverityCritical, diagnostics.ReviewSeverityHigh} {
		finding, err := plain.WithReviewSeverity(level)
		if err != nil {
			t.Fatal(err)
		}
		check, _ := diagnostics.NewDeterministicCheck("3f01f93e51003eb3a0deca04719a3957d6e367c97c33bdfea105174d95698092", strings.Repeat("8", 64), strings.Repeat("7", 64), diagnostics.CheckPassed, 1, 2, 1, 2, 0)
		set, err := diagnostics.NewSetWithDeterministicChecks(scope, strings.Repeat("d", 64), strings.Repeat("1", 40), strings.Repeat("e", 64), strings.Repeat("f", 64), 1, 0, 0, 1, 1, 0, nil, []diagnostics.DeterministicCheck{check}, []diagnostics.Finding{finding})
		if err != nil || set.SchemaVersion() != 9 {
			t.Fatalf("%s: %v", level, err)
		}
		if diagnostic := toLSPDiagnostic(set, set.Findings()[0]); diagnostic.Severity != 1 {
			t.Fatalf("%s: severity %d", level, diagnostic.Severity)
		}
	}
}

// A finding whose level the host lowered goes out at the reported level, and
// its message says why.
func TestBoundedFindingSendsTheReportedSeverity(t *testing.T) {
	scope, _ := audit.NewReviewScope("tenant-a", "repo-a", "run-a")
	plain, err := diagnostics.NewFinding(strings.Repeat("a", 64), strings.Repeat("b", 64), "Nil access", "The value may be nil.", diagnostics.SeverityError, "internal/example_test.go", 3, 4, []string{"evidence-1"})
	if err != nil {
		t.Fatal(err)
	}
	finding, err := plain.WithReviewSeverity(diagnostics.ReviewSeverityHigh)
	if err == nil {
		finding, err = finding.WithSeverityBound(diagnostics.SeverityBoundTestFiles)
	}
	if err != nil {
		t.Fatal(err)
	}
	check, _ := diagnostics.NewDeterministicCheck("3f01f93e51003eb3a0deca04719a3957d6e367c97c33bdfea105174d95698092", strings.Repeat("8", 64), strings.Repeat("7", 64), diagnostics.CheckPassed, 1, 2, 1, 2, 0)
	set, err := diagnostics.NewSetWithDeterministicChecks(scope, strings.Repeat("d", 64), strings.Repeat("1", 40), strings.Repeat("e", 64), strings.Repeat("f", 64), 1, 0, 0, 1, 1, 0, nil, []diagnostics.DeterministicCheck{check}, []diagnostics.Finding{finding})
	if err != nil {
		t.Fatal(err)
	}
	diagnostic := toLSPDiagnostic(set, set.Findings()[0])
	if diagnostic.Severity != int(diagnostics.SeverityWarning) || !strings.Contains(diagnostic.Message, "\nSeverity: the host lowered the level from high to medium: the finding is in a test file.\n") {
		t.Fatalf("diagnostic = %d %q", diagnostic.Severity, diagnostic.Message)
	}
}
