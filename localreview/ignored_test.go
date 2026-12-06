package localreview

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/diagnostics"
)

// blockedFindingsResult is a completed review with one verified high
// finding, so it is blocked.
func blockedFindingsResult(t *testing.T) (Result, string) {
	t.Helper()
	f := newRmModelFixture(t, rmModelFixtureOptions{})
	s := rmSession(t, rmOptions(t, f, rmNewClock()))
	result, err := s.Run(context.Background(), rmPrepare(t, s, f, "ignored"))
	if err != nil || result.wire.Status != "findings" || result.CIDisposition() != "blocked" {
		t.Fatalf("review: %v status=%s ci=%s", err, result.wire.Status, result.CIDisposition())
	}
	report, err := result.Report()
	if err != nil || len(report.Ranked) != 1 {
		t.Fatalf("report: %v %+v", err, report.Ranked)
	}
	return result, report.Ranked[0].Finding.Identity
}

// An ignored finding never blocks under any exit policy, is counted apart
// and listed with its reason at the all level.
func TestAnIgnoredFindingNeverBlocks(t *testing.T) {
	plain, identity := blockedFindingsResult(t)
	keys := map[string]string{identity: "F-3f9a2c71b0d4"}
	result := WithIgnoredFindings(plain, keys, map[string]string{identity: "test fixture, never deployed"})
	if result.CIDisposition() != "inconclusive" {
		t.Fatalf("ci=%s", result.CIDisposition())
	}
	// The ignored finding raises the risk rating of the plain result only.
	for _, test := range []struct {
		result Result
		level  string
		counts bool
	}{{plain, RiskHigh, true}, {result, RiskLow, false}} {
		report, err := test.result.Report()
		if err != nil || report.Walkthrough == nil || report.Walkthrough.Risk == nil {
			t.Fatalf("report: %v", err)
		}
		risk := report.Walkthrough.Risk
		counted := len(risk.Reasons) > 0 && risk.Reasons[0].Kind == RiskBlockingFinding
		if risk.Level != test.level || counted != test.counts {
			t.Fatalf("risk %+v, want level %s", risk, test.level)
		}
	}
	for policy, want := range map[ExitPolicy]int{ExitPolicyDefault: 3, ExitPolicyFindings: 0, ExitPolicyStrict: 0, ExitPolicyAlwaysZero: 0} {
		if code := result.ExitCodeFor(policy); code != want {
			t.Errorf("ignored, %s: exit %d, want %d", policy, code, want)
		}
		if code := plain.ExitCodeFor(policy); policy != ExitPolicyAlwaysZero && code != 4 {
			t.Errorf("not ignored, %s: exit %d, want 4", policy, code)
		}
	}
	encoded, text, markdown := renderedResult(t, result)
	if !strings.Contains(encoded, `"ignored_findings":{"count":1,"findings":[{"finding_identity":"`+identity+`","key":"F-3f9a2c71b0d4","reason":"test fixture, never deployed"}]}`) {
		t.Fatalf("JSON lacks the ignore:\n%s", encoded)
	}
	if !strings.Contains(text, "ignored by you: 1 (add --all to list them; they never block CI)\n") || strings.Contains(text, "confirmed findings (ranked)") {
		t.Fatalf("text:\n%s", text)
	}
	if !strings.Contains(markdown, "Ignored by you: 1") || !strings.Contains(markdown, "### Confirmed findings\n\nNone listed.\n") {
		t.Fatalf("Markdown:\n%s", markdown)
	}
	var all, allMarkdown bytes.Buffer
	options := RenderOptions{Strictness: diagnostics.StrictnessAll, Keys: keys}
	if RenderResultWithOptions(&all, result, options) != nil || RenderResultMarkdown(&allMarkdown, result, options) != nil {
		t.Fatal("render failed")
	}
	if !strings.Contains(all.String(), "ignored by you: 1\nfinding: high Zero-valued caller now panics\n") || !strings.Contains(all.String(), "key: F-3f9a2c71b0d4\n") || !strings.Contains(all.String(), "ignore reason: test fixture, never deployed\n") {
		t.Fatalf("text with --all:\n%s", all.String())
	}
	if !strings.Contains(allMarkdown.String(), "### Ignored by you") || !strings.Contains(allMarkdown.String(), "Ignored: test fixture, never deployed") {
		t.Fatalf("Markdown with --all:\n%s", allMarkdown.String())
	}
	if report, err := result.Report(); err != nil || report.IgnoredReasons()[identity] != "test fixture, never deployed" {
		t.Fatalf("report: %+v %v", report.Ignored, err)
	}
}

// Only a key and a valid reason mark a finding ignored.
func TestAnIgnoreNeedsAKeyAndAReason(t *testing.T) {
	plain, identity := blockedFindingsResult(t)
	for name, test := range map[string]struct{ keys, reasons map[string]string }{
		"no key":         {nil, map[string]string{identity: "a reason"}},
		"bad key":        {map[string]string{identity: "F-XYZ"}, map[string]string{identity: "a reason"}},
		"empty reason":   {map[string]string{identity: "F-3f9a2c71b0d4"}, map[string]string{identity: " "}},
		"control reason": {map[string]string{identity: "F-3f9a2c71b0d4"}, map[string]string{identity: "a\x1bb"}},
		"another":        {map[string]string{"other": "F-3f9a2c71b0d4"}, map[string]string{"other": "a reason"}},
	} {
		if result := WithIgnoredFindings(plain, test.keys, test.reasons); result.wire.Ignored != nil || result.CIDisposition() != "blocked" || result.ExitCodeFor(ExitPolicyFindings) != 4 {
			t.Errorf("%s: marked ignored", name)
		}
	}
}

// A parsed result's ignored list is never applied: a result whose
// disposition it relaxed is refused, and one that kept it blocks.
func TestAParsedIgnoredListRelaxesNothing(t *testing.T) {
	plain, identity := blockedFindingsResult(t)
	encoded, err := EncodeResult(WithIgnoredFindings(plain, map[string]string{identity: "F-3f9a2c71b0d4"}, map[string]string{identity: "test fixture"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseCompletedResult(encoded); err == nil {
		t.Fatal("a relaxed disposition imported")
	}
	blocked := bytes.Replace(encoded, []byte(`"ci_disposition":"inconclusive"`), []byte(`"ci_disposition":"blocked"`), 1)
	parsed, err := ParseCompletedResult(blocked)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.ExitCodeFor(ExitPolicyFindings) != 4 || parsed.ExitCodeFor(ExitPolicyStrict) != 4 {
		t.Fatal("a parsed ignored list relaxed an exit policy")
	}
	for name, change := range map[string][2]string{
		"count":    {`"ignored_findings":{"count":1`, `"ignored_findings":{"count":2`},
		"key":      {`"key":"F-3f9a2c71b0d4"`, `"key":"F-3F9A2C71B0D4"`},
		"identity": {`"finding_identity":"` + identity + `","key"`, `"finding_identity":"` + strings.Repeat("0", len(identity)) + `","key"`},
	} {
		if _, err := ParseCompletedResult(bytes.Replace(blocked, []byte(change[0]), []byte(change[1]), 1)); err == nil {
			t.Errorf("%s: a broken list imported", name)
		}
	}
}
