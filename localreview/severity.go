package localreview

import (
	"slices"

	"github.com/georgejieh/open-trestle/diagnostics"
	modelhandler "github.com/georgejieh/open-trestle/handlers/model"
	"github.com/georgejieh/open-trestle/internal/review"
)

// The checker sets each finding's level. Where the host knows better, the
// diagnostic set bounds it (review.BoundedSeverity) and records the bound
// beside the checker's level. The reported level is the bounded one:
// ranking, merging, blocking, the risk rating and ignores read it.

// SeverityNote says that the host changed the checker's level: From is the
// checker's level, To the reported one and Reason the bound, a
// diagnostics.SeverityBound value.
type SeverityNote struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Reason string `json:"reason"`
}

// SeverityNoteText words a note, such as "the host lowered the level from
// high to medium: the finding is in a test file", or "" for none.
func SeverityNoteText(note *SeverityNote) string {
	if note == nil {
		return ""
	}
	return diagnostics.SeverityNoteText(diagnostics.ReviewSeverity(note.From), diagnostics.SeverityBound(note.Reason))
}

// SeverityNoteOf is the note of a diagnostic finding whose level a bound
// lowered, or nil.
func SeverityNoteOf(finding diagnostics.Finding) *SeverityNote {
	return severityNote(finding.ReviewSeverity(), finding.SeverityBound())
}

func severityNote(checker diagnostics.ReviewSeverity, bound diagnostics.SeverityBound) *SeverityNote {
	if bound == "" {
		return nil
	}
	return &SeverityNote{From: string(checker), To: string(bound.Ceiling()), Reason: string(bound)}
}

// findingSeverityWire is what one verified finding's level was judged by,
// keyed by the diagnostic finding's source identity (the verified finding
// identity), in diagnostic order: the finder's proposed level, the checker's
// reason for its level and whether the checker showed no path to impact.
// Reason and NoImpactPath come only from a model-verification-batch-v3
// answer. The diagnostic set records the bound these, the finding's path and
// its category give, which an import checks against them (admissibleBound).
type findingSeverityWire struct {
	FindingIdentity string `json:"finding_identity"`
	Proposed        string `json:"proposed,omitempty"`
	Reason          string `json:"reason,omitempty"`
	NoImpactPath    bool   `json:"no_impact_path,omitempty"`
}

// withFindingSeverity records, for every verified finding in diagnostic
// order, the finder's proposed level and the checker's reason from the
// verification. A retry can keep the set an earlier attempt stored before
// bounds were recorded; when the verification bounds a finding and that set
// records no bound, the result records nothing, as that attempt's result
// would, and reports the checker's levels the set holds. An import accepts a
// result without records only when its set records no bound, which is the
// shape of every result written before records existed.
func withFindingSeverity(result Result, verification modelhandler.VerificationResult) (Result, error) {
	proposed := map[string]review.Severity{}
	for _, candidate := range verification.VerificationContext().Candidates().Findings() {
		proposed[candidate.Identity()] = candidate.SeverityHint()
	}
	verdicts := map[string]review.VerificationResult{}
	for _, verdict := range verification.Verification().Results() {
		verdicts[verdict.Identity()] = verdict
	}
	verified := map[string]review.VerifiedFinding{}
	for _, finding := range verification.VerifiedFindings().Findings() {
		verified[finding.Identity()] = finding
	}
	var records []findingSeverityWire
	lowered, recorded := false, false
	for _, diagnostic := range result.diagnostics.Findings() {
		finding, ok := verified[diagnostic.SourceIdentity()]
		if !ok {
			return Result{}, ErrInvalidResult
		}
		_, bound := finding.ReportedSeverity()
		lowered, recorded = lowered || bound != "", recorded || diagnostic.SeverityBound() != ""
		verdict := verdicts[finding.VerificationIdentity()]
		records = append(records, findingSeverityWire{
			FindingIdentity: finding.Identity(), Proposed: string(proposed[finding.CandidateIdentity()]),
			Reason: verdict.SeverityReason(), NoImpactPath: verdict.NoImpactPath(),
		})
	}
	if lowered && !recorded {
		return result, nil
	}
	result.wire.FindingSeverity = records
	return result, nil
}

// validFindingSeverity checks a result's severity records against its
// diagnostics and guidance: one for every diagnostic finding in diagnostic
// order, each with a known proposed level and an admissible reason, and a
// bound the set records that the record and the guidance's category admit
// (admissibleBound). A result without records is valid only when no finding
// records a bound.
func validFindingSeverity(records []findingSeverityWire, set diagnostics.Set, guidance []findingGuidanceWire) bool {
	findings := set.Findings()
	if len(records) == 0 {
		return records == nil && !slices.ContainsFunc(findings, func(finding diagnostics.Finding) bool { return finding.SeverityBound() != "" })
	}
	if len(records) != len(findings) {
		return false
	}
	categories := guidanceCategories(guidance)
	for index, record := range records {
		finding := findings[index]
		if record.FindingIdentity != finding.SourceIdentity() ||
			record.Proposed != "" && !knownLevel(record.Proposed) ||
			record.Reason != "" && !review.ValidSeverityReason(record.Reason) || record.NoImpactPath && record.Reason == "" {
			return false
		}
		if !admissibleBound(finding.ReviewSeverity(), finding.SeverityBound(), review.CandidateCategory(categories[record.FindingIdentity]), record.NoImpactPath) {
			return false
		}
	}
	return true
}

// admissibleBound reports a recorded bound that is valid in itself, whatever
// file rules the host that wrote it applied: no_impact_path only where the
// checker showed no path to impact, a file bound only for a known category
// other than security, and no bound only where the no-impact rule leaves the
// level standing. The set already holds the reported level at the bound's
// ceiling, below the checker's level.
func admissibleBound(level diagnostics.ReviewSeverity, bound diagnostics.SeverityBound, category review.CandidateCategory, noImpactPath bool) bool {
	switch bound {
	case "":
		return !noImpactPath || level.Rank() <= diagnostics.ReviewSeverityMedium.Rank()
	case diagnostics.SeverityBoundNoImpactPath:
		return noImpactPath
	}
	return category != "" && category != review.CandidateCategorySecurity
}

func guidanceCategories(guidance []findingGuidanceWire) map[string]string {
	categories := make(map[string]string, len(guidance))
	for _, value := range guidance {
		categories[value.FindingIdentity] = value.Category
	}
	return categories
}

func knownLevel(value string) bool {
	_, ok := diagnostics.ParseReviewSeverity(value)
	return ok
}
