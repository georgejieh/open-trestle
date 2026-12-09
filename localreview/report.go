package localreview

import (
	"fmt"
	"slices"

	"github.com/georgejieh/da-yu/diagnostics"
)

// ExitPolicy selects how a terminal result maps to the process exit status. The
// default policy preserves the historical mapping (see ExitCode). The other
// policies exist for headless CI steps and never change the result itself: the
// result still reports comprehensive_clearance=false, its limitations and its
// coverage, so exit 0 is a decision about the CI step and never a repository clearance.
type ExitPolicy string

const (
	// ExitPolicyDefault is the historical mapping: 4 blocked, 3 inconclusive, 1 error.
	ExitPolicyDefault ExitPolicy = "default"
	// ExitPolicyFindings exits 0 when the review ran to completion and no
	// verified high/critical finding or check regression exists; it keeps the
	// historical code when one exists or the review could not run to completion.
	ExitPolicyFindings ExitPolicy = "findings"
	// ExitPolicyStrict exits 0 only when the review ran to completion as
	// no_candidates (nothing proposed, or every proposal rejected), with no
	// check regression.
	ExitPolicyStrict ExitPolicy = "strict"
	// ExitPolicyAlwaysZero exits 0 whenever a valid terminal result was produced,
	// including refused and failed runs. It is for advisory-only steps.
	ExitPolicyAlwaysZero ExitPolicy = "always-zero"
)

// ParseExitPolicy accepts exactly the documented policy names.
func ParseExitPolicy(value string) (ExitPolicy, bool) {
	switch policy := ExitPolicy(value); policy {
	case ExitPolicyDefault, ExitPolicyFindings, ExitPolicyStrict, ExitPolicyAlwaysZero:
		return policy, true
	}
	return "", false
}

// ExitCodeFor maps the result through policy. An invalid result is always 1.
// The open and not rechecked findings this process carried from your last
// review of the branch count under every policy as if the review had found
// them (see WithCarriedFindings).
func (r Result) ExitCodeFor(policy ExitPolicy) int {
	if !r.valid {
		return 1
	}
	completed := r.wire.RunStatus == "succeeded"
	switch policy {
	case ExitPolicyAlwaysZero:
		return 0
	case ExitPolicyFindings:
		if completed && !r.hasBlockingFinding() && r.wire.CheckRegressions == nil && !r.carried.High {
			return 0
		}
	case ExitPolicyStrict:
		if completed && (r.wire.Status == "no_candidates" || r.onlyIgnored()) && r.wire.CheckRegressions == nil && !r.carried.Any {
			return 0
		}
	}
	return r.ExitCode()
}

// hasBlockingFinding reports a merged finding at high or critical that the
// change introduced, as the review set's exit reads it. Both have the error
// diagnostic severity. A finding this process classified pre-existing never
// blocks; a parsed result's pre_existing list is untrusted and never relaxes
// this, and neither does its ignored_findings list; a finding this process
// marked ignored never blocks. A findings status whose diagnostics or
// judgement are unavailable is treated as blocking rather than guessed to be
// minor.
func (r Result) hasBlockingFinding() bool {
	if r.wire.Status != "findings" {
		return false
	}
	report, err := r.Report()
	if err != nil || len(report.Ranked) == 0 {
		return true
	}
	ignored := r.ignoredIdentities()
	return slices.ContainsFunc(report.Ranked, func(group MergedFinding) bool {
		return group.Finding.Severity == diagnostics.SeverityError && !group.PreExisting() && !ignored[group.Finding.Identity]
	})
}

// onlyIgnored reports a findings result whose every finding this process
// marked ignored.
func (r Result) onlyIgnored() bool {
	if r.wire.Status != "findings" {
		return false
	}
	findings := r.diagnostics.Findings()
	ignored := r.ignoredIdentities()
	return len(findings) > 0 && !slices.ContainsFunc(findings, func(finding diagnostics.Finding) bool { return !ignored[finding.Identity()] })
}

// ReportFinding is one independently verified finding. Title, Claim, location and
// severity were checked by the verifier. Category and Fix are the generator's
// advisory label and unverified model text: the verifier did not check them and
// nothing applies them.
type ReportFinding struct {
	Identity       string
	SourceIdentity string
	Fingerprint    string
	Title          string
	Claim          string
	Severity       diagnostics.Severity
	// ReviewSeverity is the review's own level, derived from Severity for a
	// diagnostic set that records none (see Level). Blocking and exit codes
	// read Severity, which the level determines.
	ReviewSeverity diagnostics.ReviewSeverity
	Path           string
	StartLine      uint32
	EndLine        uint32
	EvidenceIDs    []string
	Category       string
	Fix            string
	// ProposedSeverity is the finder's proposed level and SeverityReason the
	// checker's reason for its level; each is empty when the result records
	// none. SeverityNote is set when the host changed the checker's level,
	// and ReviewSeverity and Severity are then the host's.
	ProposedSeverity string
	SeverityReason   string
	SeverityNote     *SeverityNote
	// noImpactPath records that the checker showed no path to impact, which
	// bounds the level again when a merge relabels the finding security.
	noImpactPath bool
	// Side tells whether Path, StartLine and EndLine are head lines or removed
	// lines of the base revision. HeadLine is, for a base-side finding at a
	// deletion point, the head line beside which the lines were removed; 0
	// when none remains, such as for a removed file.
	Side     diagnostics.LineSide
	HeadLine uint32
	// PreExisting marks a finding on unchanged lines whose pre-existing
	// origin the run proved (see the result's pre_existing list). It never
	// blocks CI. UnprovenOrigin marks a finding on unchanged lines that the
	// change may still have caused (the result's unproven_origin list); it
	// blocks like an introduced finding.
	PreExisting    bool
	UnprovenOrigin bool
	// Anchor is the changed declaration of the run's semantic-impact profile
	// that holds the finding (the result's declaration_anchors), or zero. It
	// only lets DeduplicateFindings merge paraphrases of one defect.
	Anchor FindingAnchor
	// Rank is the 1-based rank of the distinct finding this finding is or was
	// merged into. DuplicateOf names that finding's representative when this
	// finding was merged into it, and is empty for a representative.
	Rank        int
	DuplicateOf string
}

// Level is the finding's review severity: the recorded level, or high for
// error, medium for warning and low for information or hint when none is
// recorded.
func (f ReportFinding) Level() diagnostics.ReviewSeverity {
	return reviewLevel(f.ReviewSeverity, f.Severity)
}

// SourceText renders a finding location for text output. Removed base lines
// are named as such, with the head line beside them when one remains, so their
// numbers are never read as head lines.
func SourceText(path string, side diagnostics.LineSide, startLine, endLine, headLine uint32) string {
	if side == diagnostics.LineSideHead {
		return fmt.Sprintf("%s:%d-%d", path, startLine, endLine)
	}
	text := fmt.Sprintf("%s removed base lines %d-%d", path, startLine, endLine)
	if headLine != 0 {
		text += fmt.Sprintf(" (beside head line %d)", headLine)
	}
	return text
}

// ReportOmission counts bounded source omissions by reason.
type ReportOmission struct {
	Reason string
	Count  uint32
}

// Report is a read-only projection of a terminal result for exporters. It carries
// no prompt, source text, credential or configuration path.
type Report struct {
	Status        string
	CIDisposition string
	RunStatus     string
	Failure       string
	Independence  string
	Limitations   []string
	HeadRevision  string
	DiagnosticSet string

	// Run identities and usage, for exporters that summarize several runs. They
	// are opaque content identities, never paths, prompts or credentials.
	ReviewRunID, ScopeIdentity, PlanIdentity, ContextIdentity string
	GenerationRoute, VerificationRoute                        string
	SpecialistProfileID, SpecialistProfileIdentity            string
	UsageKnown                                                bool
	ActualCostMicroUSD                                        uint64
	// TokenUsage is a version 6 result's token usage, and nil for a result
	// that reports none.
	TokenUsage *TokenUsage

	// FailureTask, FailureDetail and FailureHint explain a run that did not
	// succeed: the first failed task key, an observed refinement such as
	// model_output_exhausted, and a one-line plain-language hint.
	FailureTask, FailureDetail, FailureHint string
	// ContextShortfall carries the counts of a route_context_insufficient
	// failure; it is nil otherwise.
	ContextShortfall *ReportContextShortfall
	// ModelOutputProblem is the class of a model_output_invalid answer, or "".
	ModelOutputProblem string

	Findings []ReportFinding
	// Ranked holds the distinct findings in rank order, each with the
	// duplicates merged into it.
	Ranked []MergedFinding

	HasVerifiedSet                                bool
	Candidates, Verified, Rejected, Inconclusive  uint16
	HasSourceCoverage                             bool
	SourceAnalyzed, SourceSelected, SourceOmitted uint32
	Omissions                                     []ReportOmission
	// InstructionContextOmitted counts repository instruction files not supplied
	// as advisory context. It is not part of SourceOmitted and never makes a
	// review incomplete.
	InstructionContextOmitted uint32
	// AgentConfigurationSources and InstructionLikeSources count generation
	// sources flagged as repository AI material or instruction-like text. They
	// are attention signals; flagged sources are reviewed as code.
	AgentConfigurationSources, InstructionLikeSources int
	// StyleAdvice is the result's style advice; it is never a finding.
	StyleAdvice StyleAdvice
	// Walkthrough is a direct run's walkthrough, or nil.
	Walkthrough *Walkthrough
	// CheckRegressions are the tests the repository's own checks proved
	// broken, or nil. They are not findings, and they block CI.
	CheckRegressions *CheckRegressions
	// ModelWrittenChecks are the checker's kept tests, or nil. They never
	// change the status or the CI disposition.
	ModelWrittenChecks *ModelWrittenChecks
	// Ignored lists, in rank order, the distinct findings that match
	// findings you ignored. They never block.
	Ignored []IgnoredFinding
	// Incremental is what a review of the commits since your last review of
	// the branch carried from it, or nil.
	Incremental *Incremental
	// DependencyAdvisories are the known advisories of the package versions
	// the change brings in, or nil. They never change the status or the CI
	// disposition.
	DependencyAdvisories *DependencyAdvisories
}

// Report projects the result for an exporter such as SARIF. It fails for an
// invalid result or a guidance entry that does not bind a diagnostic finding.
func (r Result) Report() (Report, error) {
	if !r.valid || r.wire.ComprehensiveClearance {
		return Report{}, ErrInvalidResult
	}
	report := Report{
		Status: r.wire.Status, CIDisposition: r.wire.CI, RunStatus: r.wire.RunStatus, Failure: r.wire.Failure,
		Independence: r.wire.Independence, Limitations: append([]string{}, r.wire.Limitations...),
		Findings: []ReportFinding{}, Omissions: []ReportOmission{},
		ReviewRunID: r.wire.Run, ScopeIdentity: r.wire.Scope, PlanIdentity: r.wire.Plan, ContextIdentity: r.wire.Context,
		GenerationRoute: r.wire.GenerationRoute, VerificationRoute: r.wire.VerificationRoute,
		UsageKnown: r.wire.UsageKnown, ActualCostMicroUSD: r.wire.ActualCostMicroUSD,
		InstructionContextOmitted: r.wire.InstructionContextOmitted,
		AgentConfigurationSources: r.wire.AgentConfigurationSources, InstructionLikeSources: r.wire.InstructionLikeSources,
		StyleAdvice: r.StyleAdvice(),
	}
	if class, task, detail, hint := r.failureSummary(); class != "" {
		report.FailureTask, report.FailureDetail, report.FailureHint = task, detail, hint
		if detail == FailureDetailModelOutputInvalid {
			report.ModelOutputProblem = r.wire.ModelOutputProblem
		}
		if detail == FailureDetailRouteContextInsufficient && r.wire.ContextShortfall != nil {
			s := *r.wire.ContextShortfall
			report.ContextShortfall = &ReportContextShortfall{RequiredTokens: s.RequiredTokens, EstimatedInputTokens: s.EstimatedInputTokens, MaxOutputTokens: s.MaxOutputTokens, DeclaredContextTokens: s.DeclaredContextTokens}
		}
	}
	if r.wire.Specialist != nil {
		report.SpecialistProfileID, report.SpecialistProfileIdentity = r.wire.Specialist.ProfileID, r.wire.Specialist.ProfileIdentity
	}
	if r.wire.TokenUsage != nil {
		usage := r.wire.TokenUsage.clone()
		report.TokenUsage = &usage
	}
	if r.wire.Walkthrough != nil {
		report.Walkthrough = r.wire.Walkthrough.clone()
	}
	report.CheckRegressions = r.wire.CheckRegressions.clone()
	report.ModelWrittenChecks = r.wire.ModelWrittenChecks.clone()
	if r.wire.Ignored != nil {
		report.Ignored = append([]IgnoredFinding{}, r.wire.Ignored.Findings...)
	}
	report.DependencyAdvisories = r.wire.DependencyAdvisories.clone()
	report.Incremental = r.wire.Incremental.clone()
	set := r.diagnostics
	if set.Identity() != "" {
		report.HeadRevision, report.DiagnosticSet = set.HeadRevision(), set.Identity()
	}
	guidance := make(map[string]findingGuidanceWire, len(r.wire.Guidance))
	for _, value := range r.wire.Guidance {
		guidance[value.FindingIdentity] = value
	}
	severities := make(map[string]findingSeverityWire, len(r.wire.FindingSeverity))
	for _, value := range r.wire.FindingSeverity {
		severities[value.FindingIdentity] = value
	}
	for _, finding := range set.Findings() {
		item := ReportFinding{
			Identity: finding.Identity(), SourceIdentity: finding.SourceIdentity(), Fingerprint: finding.Fingerprint(),
			Title: finding.Title(), Claim: finding.Message(), Severity: finding.ReportedSeverity(), ReviewSeverity: finding.ReportedReviewSeverity(), Path: finding.Path(),
			StartLine: finding.StartLine(), EndLine: finding.EndLine(), EvidenceIDs: finding.EvidenceIDs(),
			Side: finding.Side(), HeadLine: finding.HeadLine(), SeverityNote: SeverityNoteOf(finding),
		}
		if value, ok := guidance[finding.SourceIdentity()]; ok {
			item.Category = value.Category
			if value.FixAuthority == FixAuthority {
				item.Fix = value.Fix
			}
			delete(guidance, finding.SourceIdentity())
		}
		if value, ok := severities[finding.SourceIdentity()]; ok {
			item.ProposedSeverity, item.SeverityReason, item.noImpactPath = value.Proposed, value.Reason, value.NoImpactPath
			delete(severities, finding.SourceIdentity())
		}
		report.Findings = append(report.Findings, item)
	}
	if len(guidance) != 0 || len(severities) != 0 {
		return Report{}, fmt.Errorf("%w: guidance or a severity record does not bind a diagnostic finding", ErrInvalidResult)
	}
	if err := report.applyJudgement(r.wire, r.judged); err != nil {
		return Report{}, fmt.Errorf("%w: rank or pre_existing does not cover the diagnostic findings", ErrInvalidResult)
	}
	if set.VerifiedSetIdentity() != "" {
		report.HasVerifiedSet = true
		report.Candidates, report.Verified = set.CandidateCount(), set.VerifiedCount()
		report.Rejected, report.Inconclusive = set.RejectedCount(), set.InconclusiveCount()
	}
	if set.VerificationContextIdentity() != "" {
		report.HasSourceCoverage = true
		report.SourceAnalyzed, report.SourceSelected, report.SourceOmitted = set.SourceAnalyzedCount(), set.SourceSelectedCount(), set.SourceOmittedCount()
		for _, omission := range set.OmissionSummaries() {
			report.Omissions = append(report.Omissions, ReportOmission{Reason: omission.Reason().String(), Count: omission.Count()})
		}
	}
	return report, nil
}

// IncompleteSourceRead reports an incomplete result whose run did not succeed,
// that is, the selected source could not be read to the end. It is not true for a
// completed run with coverage gaps.
func (r Result) IncompleteSourceRead() bool {
	return r.valid && r.wire.Status == "incomplete" && r.wire.RunStatus != "succeeded"
}
