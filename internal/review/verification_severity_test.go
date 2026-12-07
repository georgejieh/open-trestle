package review

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/georgejieh/open-trestle/internal/schemacheck"
)

func severityVerdictDocument(version int, outcome, severity, extra string) string {
	return fmt.Sprintf(`{"schema_version":%d,"verdicts":[{"candidate_id":"c1","outcome":%q,"severity":%q,"rationale":"The cited span confirms the discarded error.","evidence_ids":["evidence-1"]%s}]}`, version, outcome, severity, extra)
}

// A version 3 verdict sets the checker's own level, which replaces the
// finder's hint, with its reason, and says whether the cited sources show a
// path to impact. The result keeps both through encoding.
func TestVersion3VerdictCarriesTheCheckersLevel(t *testing.T) {
	for _, test := range []struct {
		name, extra  string
		noImpactPath bool
	}{
		{"impact shown", `,"severity_reason":"Every write path drops the error.","impact_shown":true`, false},
		{"no impact path", `,"severity_reason":"No cited caller reaches the write.","impact_shown":false`, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, candidates, items := verificationFixture(t, severityVerdictDocument(3, "verified", "medium", test.extra))
			if candidates.Findings()[0].SeverityHint() != SeverityHigh {
				t.Fatal("the fixture's finder does not propose high")
			}
			batch, err := ParseVerificationBatch(response, candidates, items)
			if err != nil {
				t.Fatal(err)
			}
			result := batch.Results()[0]
			if result.FinalSeverity() != SeverityMedium || result.SeverityReason() == "" || result.NoImpactPath() != test.noImpactPath || result.Validate() != nil {
				t.Fatalf("result = %#v", result)
			}
			encoded, err := EncodeVerificationBatch(batch)
			if err != nil {
				t.Fatal(err)
			}
			schemas, err := schemacheck.Load("../../schemas")
			if err != nil {
				t.Fatal(err)
			}
			if err := schemas.Validate("urn:open-trestle:schema:artifact:verification-batch:v1", encoded); err != nil {
				t.Fatalf("the stored batch schema refuses a reason: %v", err)
			}
			decoded, err := ParseEncodedVerificationBatch(encoded)
			if err != nil {
				t.Fatal(err)
			}
			again := decoded.Results()[0]
			if again.Identity() != result.Identity() || again.SeverityReason() != result.SeverityReason() || again.NoImpactPath() != test.noImpactPath {
				t.Fatalf("decoded result = %#v", again)
			}
		})
	}
}

// A version 1 verdict has no reason and claims no path to impact either way,
// and its identity is the one it had before reasons existed.
func TestVersion1VerdictHasNoSeverityReason(t *testing.T) {
	response, candidates, items := verificationFixture(t, validVerificationDocument("c1"))
	batch, err := ParseVerificationBatch(response, candidates, items)
	if err != nil {
		t.Fatal(err)
	}
	result := batch.Results()[0]
	if result.FinalSeverity() != SeverityHigh || result.SeverityReason() != "" || result.NoImpactPath() {
		t.Fatalf("result = %#v", result)
	}
	// Its identity is the one of the preimage before version 3, which has no
	// severity reason or impact flag.
	type evidenceRecord struct {
		Identity string `json:"identity"`
		Digest   string `json:"digest"`
		Path     string `json:"path"`
		Start    int    `json:"start"`
		End      int    `json:"end"`
		Side     string `json:"side,omitempty"`
	}
	evidence := make([]evidenceRecord, 0, len(result.evidenceBindings))
	for _, binding := range result.evidenceBindings {
		evidence = append(evidence, evidenceRecord{Identity: binding.identity, Digest: binding.digest, Path: binding.sourceRange.Path(), Start: binding.sourceRange.StartLine(), End: binding.sourceRange.EndLine(), Side: recordedLineSide(binding.side)})
	}
	rationale := sha256.Sum256([]byte(result.rationale))
	encoded, err := json.Marshal(struct {
		Contract        string           `json:"contract"`
		Version         int              `json:"version"`
		Response        string           `json:"response"`
		Snapshot        string           `json:"snapshot"`
		Candidate       string           `json:"candidate"`
		Outcome         string           `json:"outcome"`
		Severity        string           `json:"severity"`
		RationaleDigest string           `json:"rationale_digest"`
		RationaleBytes  int              `json:"rationale_bytes"`
		Evidence        []evidenceRecord `json:"evidence"`
	}{"open-trestle/verification-result", 1, result.responseIdentity, result.snapshotIdentity, result.candidateIdentity, result.outcome.String(), string(result.finalSeverity), hex.EncodeToString(rationale[:]), len(result.rationale), evidence})
	if err != nil {
		t.Fatal(err)
	}
	if digest := sha256.Sum256(encoded); result.Identity() != hex.EncodeToString(digest[:]) {
		t.Fatal("a version 1 verdict changed its identity")
	}
}

func TestVerificationSeverityReasonRules(t *testing.T) {
	for _, test := range []struct {
		name     string
		document string
		valid    bool
	}{
		{"v3 rejected", severityVerdictDocument(3, "rejected", "none", `,"severity_reason":"","impact_shown":false`), true},
		{"v3 verified without reason", severityVerdictDocument(3, "verified", "high", `,"impact_shown":true`), false},
		{"v3 verified with blank reason", severityVerdictDocument(3, "verified", "high", `,"severity_reason":"  ","impact_shown":true`), false},
		{"v3 verified without impact_shown", severityVerdictDocument(3, "verified", "high", `,"severity_reason":"Reached."`), false},
		{"v3 impact_shown not boolean", severityVerdictDocument(3, "verified", "high", `,"severity_reason":"Reached.","impact_shown":"yes"`), false},
		{"v3 impact_shown null", severityVerdictDocument(3, "verified", "high", `,"severity_reason":"Reached.","impact_shown":null`), false},
		{"v3 severity_reason null", severityVerdictDocument(3, "rejected", "none", `,"severity_reason":null,"impact_shown":false`), false},
		{"v3 reason with a format character", severityVerdictDocument(3, "verified", "high", `,"severity_reason":"Reached​.","impact_shown":true`), false},
		{"v1 with reason", severityVerdictDocument(1, "verified", "high", `,"severity_reason":"Reached.","impact_shown":true`), false},
		{"v3 without new fields", severityVerdictDocument(3, "verified", "high", ""), false},
		{"v4", severityVerdictDocument(4, "verified", "high", `,"severity_reason":"Reached.","impact_shown":true`), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := ValidateVerificationDocumentSyntax([]byte(test.document)); (err == nil) != test.valid {
				t.Fatalf("ValidateVerificationDocumentSyntax() = %v, want valid=%t", err, test.valid)
			}
		})
	}
}
