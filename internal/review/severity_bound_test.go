package review

import (
	"context"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/audit"
	"github.com/georgejieh/open-trestle/diagnostics"
	"github.com/georgejieh/open-trestle/internal/gateway"
)

func TestBoundedSeverity(t *testing.T) {
	for _, test := range []struct {
		name, path   string
		category     CandidateCategory
		level        Severity
		noImpactPath bool
		want         Severity
		bound        diagnostics.SeverityBound
	}{
		{"source stands", "calc.go", CandidateCategoryCorrectness, SeverityCritical, false, SeverityCritical, ""},
		{"no impact path", "calc.go", CandidateCategoryCorrectness, SeverityCritical, true, SeverityMedium, diagnostics.SeverityBoundNoImpactPath},
		{"no impact path at medium", "calc.go", CandidateCategoryCorrectness, SeverityMedium, true, SeverityMedium, ""},
		{"go test file", "calc_test.go", CandidateCategoryCorrectness, SeverityHigh, false, SeverityMedium, diagnostics.SeverityBoundTestFiles},
		{"typescript test file", "web/app.test.ts", CandidateCategoryCorrectness, SeverityCritical, false, SeverityMedium, diagnostics.SeverityBoundTestFiles},
		{"javascript spec file", "web/src/cart.spec.mjs", CandidateCategoryCorrectness, SeverityHigh, false, SeverityMedium, diagnostics.SeverityBoundTestFiles},
		{"pytest configuration", "tests/conftest.py", CandidateCategoryCorrectness, SeverityHigh, false, SeverityMedium, diagnostics.SeverityBoundTestFiles},
		{"test file at low", "calc_test.go", CandidateCategoryCorrectness, SeverityLow, false, SeverityLow, ""},
		{"documentation in docs", "docs/guide.md", CandidateCategoryCorrectness, SeverityHigh, false, SeverityLow, diagnostics.SeverityBoundDocumentationFiles},
		{"text in docs", "docs/notes.txt", CandidateCategoryCorrectness, SeverityHigh, false, SeverityLow, diagnostics.SeverityBoundDocumentationFiles},
		{"mdx in docs", "docs/start/intro.mdx", CandidateCategoryCorrectness, SeverityHigh, false, SeverityLow, diagnostics.SeverityBoundDocumentationFiles},
		{"readme", "README.md", CandidateCategoryDocumentation, SeverityMedium, false, SeverityLow, diagnostics.SeverityBoundDocumentationFiles},
		{"changelog without extension", "pkg/api/CHANGELOG", CandidateCategoryDocumentation, SeverityMedium, false, SeverityLow, diagnostics.SeverityBoundDocumentationFiles},
		{"contributing in lower case", "contributing.rst", CandidateCategoryDocumentation, SeverityMedium, false, SeverityLow, diagnostics.SeverityBoundDocumentationFiles},
		{"documentation without impact path", "docs/guide.md", CandidateCategoryCorrectness, SeverityCritical, true, SeverityLow, diagnostics.SeverityBoundDocumentationFiles},
		{"generated file", "api/service.pb.go", CandidateCategoryCorrectness, SeverityHigh, false, SeverityLow, diagnostics.SeverityBoundGeneratedFiles},
		{"kubernetes generated file", "pkg/apis/v1/zz_generated.deepcopy.go", CandidateCategoryCorrectness, SeverityHigh, false, SeverityLow, diagnostics.SeverityBoundGeneratedFiles},
		{"lock file", "web/package-lock.json", CandidateCategoryReliability, SeverityHigh, false, SeverityLow, diagnostics.SeverityBoundGeneratedFiles},
		{"vendor at the root", "vendor/example.com/lib/lib.go", CandidateCategoryReliability, SeverityCritical, false, SeverityLow, diagnostics.SeverityBoundGeneratedFiles},
		{"root vendor of another language", "vendor/assets/lib.js", CandidateCategoryReliability, SeverityHigh, false, SeverityLow, diagnostics.SeverityBoundGeneratedFiles},
		{"go vendor in a module", "tools/vendor/example.com/lib/lib.go", CandidateCategoryCorrectness, SeverityHigh, false, SeverityLow, diagnostics.SeverityBoundGeneratedFiles},
		{"node modules", "web/node_modules/lib/index.js", CandidateCategoryCorrectness, SeverityHigh, false, SeverityLow, diagnostics.SeverityBoundGeneratedFiles},
		{"test file in node modules", "web/node_modules/lib/index.test.js", CandidateCategoryCorrectness, SeverityHigh, false, SeverityLow, diagnostics.SeverityBoundGeneratedFiles},
		// Any other name keeps the checker's level.
		{"history in code", "store/history.go", CandidateCategoryCorrectness, SeverityCritical, false, SeverityCritical, ""},
		{"readme in code", "README.go", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"license", "LICENSE", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"source in a spec directory", "internal/spec/validate.go", CandidateCategoryCorrectness, SeverityCritical, false, SeverityCritical, ""},
		{"source in a tests directory", "tests/helpers.py", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"python test module", "tests/test_api.py", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"python test prefix in a command", "myapp/management/commands/test_email.py", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"python test prefix in code", "src/bitops/test_and_set.py", CandidateCategoryCorrectness, SeverityCritical, false, SeverityCritical, ""},
		{"java test name in a test directory", "src/test/java/com/acme/PodTest.java", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"java spec in a spec directory", "src/main/java/com/acme/repository/spec/UserSpec.java", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"clojure in a spec directory", "src/acme/spec/validation.cljc", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"data in a spec directory", "api/spec/openapi.yaml", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"data in a fixtures directory", "myapp/fixtures/initial_data.json", CandidateCategoryReliability, SeverityHigh, false, SeverityHigh, ""},
		{"data in a test directory", "testdata/input.json", CandidateCategoryReliability, SeverityHigh, false, SeverityHigh, ""},
		{"text outside docs", "internal/update/release_keys.txt", CandidateCategoryCorrectness, SeverityCritical, false, SeverityCritical, ""},
		{"markdown outside docs", "agentprofile/skills/review.md", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"code in docs", "docs/serve.fsx", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"data in docs", "docs/openapi.yaml", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"requirements in docs", "docs/requirements.txt", CandidateCategoryReliability, SeverityHigh, false, SeverityHigh, ""},
		{"requirements file", "requirements-dev.txt", CandidateCategoryReliability, SeverityHigh, false, SeverityHigh, ""},
		{"requirements directory", "docs/requirements/prod.txt", CandidateCategoryReliability, SeverityHigh, false, SeverityHigh, ""},
		{"constraints file", "docs/constraints.txt", CandidateCategoryReliability, SeverityHigh, false, SeverityHigh, ""},
		{"pods in an application", "web/src/components/Pods/PodList.tsx", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"third party in an application", "app/integrations/third_party/stripe_client.py", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"vendor inside an application", "app/services/vendor/payout.rb", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"designer file", "Forms/Main.Designer.cs", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"lock extension", "run/worker.lock", CandidateCategoryCorrectness, SeverityHigh, false, SeverityHigh, ""},
		{"unknown category in a test file", "calc_test.go", "", SeverityHigh, false, SeverityHigh, ""},
		{"unknown category in a documentation file", "docs/guide.md", "", SeverityCritical, false, SeverityCritical, ""},
		{"unknown category without impact path", "calc_test.go", "", SeverityCritical, true, SeverityMedium, diagnostics.SeverityBoundNoImpactPath},
		{"security in a test file", "calc_test.go", CandidateCategorySecurity, SeverityCritical, false, SeverityCritical, ""},
		{"security in a documentation file", "docs/guide.md", CandidateCategorySecurity, SeverityHigh, false, SeverityHigh, ""},
		{"security without impact path", "calc_test.go", CandidateCategorySecurity, SeverityCritical, true, SeverityMedium, diagnostics.SeverityBoundNoImpactPath},
	} {
		t.Run(test.name, func(t *testing.T) {
			level, bound := BoundedSeverity(test.level, test.path, test.category, test.noImpactPath)
			if level != test.want || bound != test.bound {
				t.Fatalf("BoundedSeverity() = %s, %q, want %s, %q", level, bound, test.want, test.bound)
			}
		})
	}
}

// withoutImpactPath is the verified set with each finding lowered as one
// whose checker showed no path to impact.
func withoutImpactPath(t *testing.T, set VerifiedFindingSet) VerifiedFindingSet {
	t.Helper()
	bounds := map[string]diagnostics.SeverityBound{}
	for _, finding := range set.Findings() {
		bounds[finding.Identity()] = diagnostics.SeverityBoundNoImpactPath
	}
	lowered, err := set.WithSeverityBounds(bounds)
	if err != nil {
		t.Fatal(err)
	}
	return lowered
}

// The exported set records the bound beside the checker's level, and a retry
// keeps the set an earlier attempt stored with other bounds or none, as file
// rules of another version give.
func TestExportDiagnosticSetRecordsTheHostBound(t *testing.T) {
	receipt, verified := verifiedSetFixture(t, "verified", gateway.RouteIndependenceDistinctProvider)
	scope, _ := audit.NewReviewScope("tenant", "repository", "review-run")
	coverage := exportTestCoverage(t, scope, receipt)
	checks := []diagnostics.DeterministicCheck{exportTestCheck(t)}
	plain, err := ExportDiagnosticSetWithDeterministicChecks(scope, strings.Repeat("1", 40), receipt, verified, coverage, checks)
	if err != nil || plain.Findings()[0].SeverityBound() != "" || plain.Findings()[0].ReportedReviewSeverity() != diagnostics.ReviewSeverityHigh {
		t.Fatalf("plain=%v", err)
	}
	lowered := withoutImpactPath(t, verified)
	if lowered.Validate() != nil || lowered.Identity() != verified.Identity() {
		t.Fatal("the no-impact flag changed the verified set")
	}
	bounded, err := ExportDiagnosticSetWithDeterministicChecks(scope, strings.Repeat("1", 40), receipt, lowered, coverage, checks)
	finding := bounded.Findings()[0]
	if err != nil || bounded.SchemaVersion() != 9 || finding.ReviewSeverity() != diagnostics.ReviewSeverityHigh || finding.SeverityBound() != diagnostics.SeverityBoundNoImpactPath || finding.ReportedReviewSeverity() != diagnostics.ReviewSeverityMedium {
		t.Fatalf("bounded=%v", err)
	}
	for _, retry := range []struct {
		name            string
		earlier, latest VerifiedFindingSet
	}{
		{"stored without the bound", verified, lowered},
		{"stored with a bound the rules no longer give", lowered, verified},
	} {
		t.Run(retry.name, func(t *testing.T) {
			earlier, err := ExportDiagnosticSetWithDeterministicChecks(scope, strings.Repeat("1", 40), receipt, retry.earlier, coverage, checks)
			if err != nil {
				t.Fatal(err)
			}
			store := diagnostics.NewMemoryStore()
			if _, err := store.PutDiagnosticSet(context.Background(), earlier); err != nil {
				t.Fatal(err)
			}
			kept, created, err := MaterializeDiagnosticSetWithDeterministicChecks(context.Background(), store, scope, strings.Repeat("1", 40), receipt, retry.latest, coverage, checks)
			if err != nil || created || kept.Identity() != earlier.Identity() {
				t.Fatalf("retry=(%t,%v)", created, err)
			}
		})
	}
}

// The minimum severity of publication reads the reported level.
func TestPublicationSelectionReadsTheReportedLevel(t *testing.T) {
	receipt, verified := verifiedSetFixture(t, "verified", gateway.RouteIndependenceDistinctProvider)
	policy, err := NewPublicationPolicy(SeverityHigh, 10, gateway.RouteIndependenceDistinctProvider, true)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := SelectPublicationFindings(policy, receipt, verified)
	if err != nil || selection.BelowThresholdCount() != 0 || len(selection.InlineFindings()) != 1 {
		t.Fatalf("high: %v", err)
	}
	selection, err = SelectPublicationFindings(policy, receipt, withoutImpactPath(t, verified))
	if err != nil || selection.BelowThresholdCount() != 1 || len(selection.InlineFindings()) != 0 || selection.Validate() != nil {
		t.Fatalf("lowered to medium: %v", err)
	}
	lowered := withoutImpactPath(t, verified)
	if level, bound := lowered.Findings()[0].ReportedSeverity(); level != SeverityMedium || bound != diagnostics.SeverityBoundNoImpactPath || len(lowered.SeverityBounds()) != 1 {
		t.Fatalf("reported %s %s", level, bound)
	}
	// A stored readiness without bounds selects at the checker's level again.
	stored, err := lowered.WithSeverityBounds(nil)
	if err != nil || len(stored.SeverityBounds()) != 0 {
		t.Fatalf("stored without bounds: %v", err)
	}
	if selection, err = SelectPublicationFindings(policy, receipt, stored); err != nil || len(selection.InlineFindings()) != 1 {
		t.Fatalf("checker's level: %v", err)
	}
	identity := verified.Findings()[0].Identity()
	for _, bounds := range []map[string]diagnostics.SeverityBound{
		{identity: "style"},
		{identity: ""},
		{strings.Repeat("f", 64): diagnostics.SeverityBoundTestFiles},
	} {
		if _, err := verified.WithSeverityBounds(bounds); err == nil {
			t.Fatalf("bounds %v were accepted", bounds)
		}
	}
	medium := verified
	medium.findings = []VerifiedFinding{verified.findings[0]}
	medium.findings[0].severity = SeverityMedium
	if _, err := medium.WithSeverityBounds(map[string]diagnostics.SeverityBound{identity: diagnostics.SeverityBoundTestFiles}); err == nil {
		t.Fatal("a bound that does not lower the level was accepted")
	}
}
