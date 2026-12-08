package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"

	"github.com/georgejieh/open-trestle/diagnostics"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/localreview"
)

const (
	sarifSchemaURI             = "https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/schemas/sarif-schema-2.1.0.json"
	staticDebugOutputSARIFRule = "static-debug-output"
	verifiedFindingSARIFRule   = "open-trestle-verified-finding"
	maxDiagnosticSARIFBytes    = 4 << 20
)

type sarifLog struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool        sarifTool          `json:"tool"`
	Invocations []sarifInvocation  `json:"invocations,omitempty"`
	Results     []sarifResult      `json:"results"`
	Properties  sarifRunProperties `json:"properties"`
}

// sarifInvocation records whether the tool ran to completion. A refused or
// incomplete model review reports executionSuccessful=false with a notification
// instead of a silent empty result list.
type sarifInvocation struct {
	ExecutionSuccessful        bool                `json:"executionSuccessful"`
	ToolExecutionNotifications []sarifNotification `json:"toolExecutionNotifications,omitempty"`
}

type sarifNotification struct {
	Level   string       `json:"level"`
	Message sarifMessage `json:"message"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name  string      `json:"name"`
	Rules []sarifRule `json:"rules"`
}

type sarifRule struct {
	ID                   string             `json:"id"`
	ShortDescription     sarifMessage       `json:"shortDescription"`
	DefaultConfiguration sarifConfiguration `json:"defaultConfiguration"`
}

type sarifConfiguration struct {
	Level string `json:"level"`
}

type sarifResult struct {
	RuleID    string          `json:"ruleId"`
	Level     string          `json:"level"`
	Message   sarifMessage    `json:"message"`
	Locations []sarifLocation `json:"locations"`
	// RelatedLocations are the regions of the findings merged into this result.
	RelatedLocations []sarifLocation   `json:"relatedLocations,omitempty"`
	Fingerprints     map[string]string `json:"fingerprints,omitempty"`
	// PartialFingerprints carry cross-run dedup keys (GitHub code scanning reads
	// this property); omitted for results that do not define any.
	PartialFingerprints map[string]string `json:"partialFingerprints,omitempty"`
	// Suppressions mark a finding you ignored, with your reason.
	Suppressions []sarifSuppression    `json:"suppressions,omitempty"`
	Properties   sarifResultProperties `json:"properties"`
}

// sarifSuppression is a SARIF suppression; kind external says it is kept
// outside the source, in the review state.
type sarifSuppression struct {
	Kind          string `json:"kind"`
	Justification string `json:"justification"`
}

type sarifMessage struct {
	Text string `json:"text"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysicalLocation `json:"physicalLocation"`
}

type sarifPhysicalLocation struct {
	ArtifactLocation sarifArtifactLocation `json:"artifactLocation"`
	Region           sarifRegion           `json:"region"`
}

type sarifArtifactLocation struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
	EndLine   int `json:"endLine"`
}

type sarifRunProperties struct {
	Status                review.Outcome           `json:"trestleStatus"`
	FinalOutcome          diagnostics.FinalOutcome `json:"trestleFinalOutcome,omitempty"`
	EvidenceExpired       bool                     `json:"trestleEvidenceExpired,omitempty"`
	Reason                string                   `json:"trestleReason,omitempty"`
	FixtureID             string                   `json:"trestleFixtureId,omitempty"`
	RequestID             string                   `json:"trestleRequestId,omitempty"`
	SnapshotID            string                   `json:"trestleSnapshotId,omitempty"`
	SourceSnapshotID      string                   `json:"trestleSourceSnapshotId,omitempty"`
	ReviewSnapshotID      string                   `json:"trestleReviewSnapshotId,omitempty"`
	Revision              string                   `json:"trestleRevision,omitempty"`
	DiagnosticSetID       string                   `json:"trestleDiagnosticSetId,omitempty"`
	AnalysisResultID      string                   `json:"trestleAnalysisResultId,omitempty"`
	ChangeID              string                   `json:"trestleChangeId,omitempty"`
	CheckID               string                   `json:"trestleCheckId,omitempty"`
	CheckState            string                   `json:"trestleCheckState,omitempty"`
	VerifiedSetID         string                   `json:"trestleVerifiedSetId,omitempty"`
	VerificationContextID string                   `json:"trestleVerificationContextId,omitempty"`
	SourceCheckID         string                   `json:"trestleSourceCheckId,omitempty"`
	CheckAnalysisResultID string                   `json:"trestleCheckAnalysisResultId,omitempty"`
	CheckKey              string                   `json:"trestleCheckKey,omitempty"`
	CheckRuleVersion      *uint16                  `json:"trestleCheckRuleVersion,omitempty"`
	ApplicableFiles       *uint32                  `json:"trestleApplicableFiles,omitempty"`
	ApplicableRanges      *uint32                  `json:"trestleApplicableRanges,omitempty"`
	CheckedFiles          *uint32                  `json:"trestleCheckedFiles,omitempty"`
	CheckedRanges         *uint32                  `json:"trestleCheckedRanges,omitempty"`
	MatchCount            *uint32                  `json:"trestleMatchCount,omitempty"`
	CandidateCount        *uint16                  `json:"trestleCandidateCount,omitempty"`
	VerifiedCount         *uint16                  `json:"trestleVerifiedCount,omitempty"`
	RejectedCount         *uint16                  `json:"trestleRejectedCount,omitempty"`
	InconclusiveCount     *uint16                  `json:"trestleInconclusiveCount,omitempty"`
	SourceAnalyzedCount   *uint32                  `json:"trestleSourceAnalyzedCount,omitempty"`
	SourceSelectedCount   *uint32                  `json:"trestleSourceSelectedCount,omitempty"`
	SourceOmittedCount    *uint32                  `json:"trestleSourceOmittedCount,omitempty"`
	Omissions             []sarifOmission          `json:"trestleOmissions,omitempty"`
	// Model-review run properties; omitted by every other SARIF producer.
	// InstructionContextOmittedCount counts advisory repository instruction
	// files that were not supplied; it is never part of SourceOmittedCount.
	InstructionContextOmittedCount *uint32 `json:"trestleInstructionContextOmittedCount,omitempty"`
	// AgentConfigurationSourceCount and InstructionLikeSourceCount count review
	// sources flagged as repository AI material or instruction-like text; such
	// sources were reviewed as code, never followed.
	AgentConfigurationSourceCount *int     `json:"trestleAgentConfigurationSourceCount,omitempty"`
	InstructionLikeSourceCount    *int     `json:"trestleInstructionLikeSourceCount,omitempty"`
	ModelReviewStatus             string   `json:"trestleModelReviewStatus,omitempty"`
	CIDisposition                 string   `json:"trestleCiDisposition,omitempty"`
	RunStatus                     string   `json:"trestleRunStatus,omitempty"`
	Failure                       string   `json:"trestleFailure,omitempty"`
	VerifierIndependence          string   `json:"trestleVerificationIndependence,omitempty"`
	Limitations                   []string `json:"trestleLimitations,omitempty"`
	ComprehensiveClearance        *bool    `json:"trestleComprehensiveClearance,omitempty"`
	// StyleAdvice is the model review's fixed style advice; it is never a result.
	StyleAdvice *sarifStyleAdvice `json:"trestleStyleAdvice,omitempty"`
	// CheckRegressions are the tests the repository's own checks proved
	// broken. They name no source line, so each is also an error
	// notification, never a result.
	CheckRegressions *localreview.CheckRegressions `json:"trestleCheckRegressions,omitempty"`
}

type sarifStyleAdvice struct {
	Recommendations     []sarifStyleLanguage `json:"recommendations,omitempty"`
	Withheld            []sarifStyleLanguage `json:"withheld,omitempty"`
	ConfigurationUnread int                  `json:"configurationUnread,omitempty"`
	Unavailable         bool                 `json:"unavailable,omitempty"`
}

type sarifStyleLanguage struct {
	Language       string `json:"language"`
	ChangedFiles   int    `json:"changedFiles"`
	Recommendation string `json:"recommendation,omitempty"`
}

type sarifOmission struct {
	Reason string `json:"reason"`
	Count  uint32 `json:"count"`
}

type sarifResultProperties struct {
	EvidenceID          string   `json:"trestleEvidenceId,omitempty"`
	EvidenceIDs         []string `json:"trestleEvidenceIds,omitempty"`
	EvidenceDigest      string   `json:"trestleEvidenceDigest,omitempty"`
	ObservationIdentity string   `json:"trestleObservationId,omitempty"`
	AnalysisResultID    string   `json:"trestleAnalysisResultId,omitempty"`
	CheckID             string   `json:"trestleCheckId,omitempty"`
	// Model-review result properties. Fix text is unverified model guidance.
	// Severity is the diagnostic severity (error, warning, information or
	// hint) and ReviewSeverity the review's own level (low, medium, high or
	// critical).
	Category             string `json:"trestleCategory,omitempty"`
	Severity             string `json:"trestleSeverity,omitempty"`
	ReviewSeverity       string `json:"trestleReviewSeverity,omitempty"`
	VerifierIndependence string `json:"trestleVerificationIndependence,omitempty"`
	FixGuidance          string `json:"trestleFixGuidance,omitempty"`
	FixAuthority         string `json:"trestleFixAuthority,omitempty"`
	// Contributors names the review set members (general, or a specialist
	// profile ID) whose verified findings were merged into this result.
	Contributors []string `json:"trestleContributors,omitempty"`
	// MergedRuleIDs are the rule IDs that the findings merged into this result
	// were reported under, when they differ from the result's own.
	MergedRuleIDs []string `json:"trestleMergedRuleIds,omitempty"`
	// Rank is the finding's 1-based rank (results are listed in rank order);
	// PreExisting marks a finding on unchanged lines that never blocks CI, and
	// UnprovenOrigin a finding on unchanged lines that the change may have
	// caused, which blocks like an introduced one.
	Rank           int  `json:"trestleRank,omitempty"`
	PreExisting    bool `json:"trestlePreExisting,omitempty"`
	UnprovenOrigin bool `json:"trestleUnprovenOrigin,omitempty"`
	// Side is "base" for a finding on removed base lines. Its region is then
	// the head line beside the deletion, and BaseStartLine and BaseEndLine
	// name the removed base lines.
	Side          string  `json:"trestleSide,omitempty"`
	BaseStartLine *uint32 `json:"trestleBaseStartLine,omitempty"`
	BaseEndLine   *uint32 `json:"trestleBaseEndLine,omitempty"`
	// SeverityNote is set when the host changed the checker's level: from
	// what, to what and why. ReviewSeverity is then the host's level.
	SeverityNote *localreview.SeverityNote `json:"trestleSeverityNote,omitempty"`
}

// placeVerifiedFinding places one verified finding for SARIF, whose regions
// are head-revision regions. A head finding keeps its region. A finding on
// removed base lines is placed at the head line beside its deletion point, and
// its message and properties name the removed base lines. One with no head
// line beside it, such as a finding in a removed file, cannot be a result: it
// returns a run-level notification instead, so it is never silently lost.
func placeVerifiedFinding(path string, side diagnostics.LineSide, startLine, endLine, headLine uint32, message string, result sarifResult) (*sarifResult, *sarifNotification) {
	region := sarifRegion{StartLine: int(startLine), EndLine: int(endLine)}
	if side != diagnostics.LineSideHead {
		base := fmt.Sprintf("removed base lines %d-%d", startLine, endLine)
		if headLine == 0 {
			return nil, &sarifNotification{Level: "warning", Message: sarifMessage{Text: "Verified finding on " + base + " of " + path + " is not a SARIF result because no head line remains beside it, for example in a removed file: " + message}}
		}
		region = sarifRegion{StartLine: int(headLine), EndLine: int(headLine)}
		message += " (" + base + ")"
		result.Properties.Side = "base"
		result.Properties.BaseStartLine, result.Properties.BaseEndLine = sarifPointer(startLine), sarifPointer(endLine)
	}
	result.Message = sarifMessage{Text: message}
	result.Locations = []sarifLocation{{PhysicalLocation: sarifPhysicalLocation{
		ArtifactLocation: sarifArtifactLocation{URI: sarifArtifactURI(path)},
		Region:           region,
	}}}
	return &result, nil
}

// verifiedDiagnosticSARIFResults places the verified findings of a diagnostic
// set, returning their results and the notifications for findings that cannot
// be placed.
func verifiedDiagnosticSARIFResults(findings []diagnostics.Finding) ([]sarifResult, []sarifNotification, error) {
	results := make([]sarifResult, 0, len(findings))
	var notifications []sarifNotification
	for _, finding := range findings {
		level, err := diagnosticSARIFLevel(finding.ReportedSeverity())
		if err != nil {
			return nil, nil, err
		}
		// The reported level: the recorded one, the one a bound lowered it
		// to, or for an earlier set the derived one.
		properties := sarifResultProperties{EvidenceIDs: finding.EvidenceIDs(), ReviewSeverity: string(finding.ReportedReviewSeverity()), SeverityNote: localreview.SeverityNoteOf(finding)}
		result, notification := placeVerifiedFinding(finding.Path(), finding.Side(), finding.StartLine(), finding.EndLine(), finding.HeadLine(), finding.Title()+": "+finding.Message(), sarifResult{
			RuleID: verifiedFindingSARIFRule, Level: level,
			Fingerprints: map[string]string{
				"openTrestleVerifiedFindingId/v1":  finding.Identity(),
				"openTrestleFindingFingerprint/v1": finding.Fingerprint(),
			},
			Properties: properties,
		})
		if notification != nil {
			notifications = append(notifications, *notification)
			continue
		}
		results = append(results, *result)
	}
	return results, notifications, nil
}

// unplacedFindingInvocations reports findings that could not be placed. A log
// whose findings all have a region keeps its historical bytes.
func unplacedFindingInvocations(notifications []sarifNotification) []sarifInvocation {
	if len(notifications) == 0 {
		return nil
	}
	return []sarifInvocation{{ExecutionSuccessful: true, ToolExecutionNotifications: notifications}}
}

func runSARIF(fixturePath string, stdout, stderr io.Writer) int {
	evaluation := evaluateLocalCI(fixturePath)
	log, err := buildSARIFLog(evaluation)
	if err != nil {
		fmt.Fprintf(stderr, "build SARIF result: %v\n", err)
		return 1
	}
	return writeJSONResult(log, stdout, stderr, evaluation.exitCode)
}

func buildSARIFLog(evaluation ciEvaluation) (sarifLog, error) {
	result := evaluation.result
	properties := sarifRunProperties{
		Status:     evaluation.outcome,
		Reason:     evaluation.reason,
		FixtureID:  result.FixtureIdentity(),
		RequestID:  result.RequestID(),
		SnapshotID: result.SnapshotIdentity(),
		Revision:   result.Revision(),
	}
	results := make([]sarifResult, 0)
	if evaluation.outcome == review.OutcomeVerified {
		findings := result.Findings()
		items := result.EvidenceItems()
		if len(findings) != len(items) {
			return sarifLog{}, fmt.Errorf("finding and evidence counts differ")
		}
		results = make([]sarifResult, len(findings))
		for i, finding := range findings {
			level, err := sarifLevel(finding.Severity())
			if err != nil {
				return sarifLog{}, err
			}
			sourceRange := finding.SourceRange()
			item := items[i]
			results[i] = sarifResult{
				RuleID:  staticDebugOutputSARIFRule,
				Level:   level,
				Message: sarifMessage{Text: finding.Title()},
				Locations: []sarifLocation{{
					PhysicalLocation: sarifPhysicalLocation{
						ArtifactLocation: sarifArtifactLocation{URI: sarifArtifactURI(sourceRange.Path())},
						Region: sarifRegion{
							StartLine: sourceRange.StartLine(),
							EndLine:   sourceRange.EndLine(),
						},
					},
				}},
				Fingerprints: map[string]string{"openTrestleFindingId/v1": finding.ID()},
				Properties: sarifResultProperties{
					EvidenceID:     item.ID(),
					EvidenceDigest: item.Digest(),
				},
			}
		}
	}
	return sarifLog{
		Schema:  sarifSchemaURI,
		Version: "2.1.0",
		Runs: []sarifRun{{
			Tool: sarifTool{Driver: sarifDriver{
				Name: "Open Trestle",
				Rules: []sarifRule{{
					ID:                   staticDebugOutputSARIFRule,
					ShortDescription:     sarifMessage{Text: "Debug output left in source"},
					DefaultConfiguration: sarifConfiguration{Level: "warning"},
				}},
			}},
			Results:    results,
			Properties: properties,
		}},
	}, nil
}

func buildDiagnosticSetSARIF(set diagnostics.Set) (sarifLog, error) {
	version := set.SchemaVersion()
	if version < 5 || version > 9 {
		return sarifLog{}, fmt.Errorf("unsupported diagnostic SARIF schema version %d", version)
	}
	if err := set.Validate(); err != nil {
		return sarifLog{}, fmt.Errorf("diagnostic set is invalid: %w", err)
	}
	if version == 5 || version == 8 || version == 9 {
		return buildVerifiedDiagnosticSetSARIF(set)
	}
	if version == 7 {
		return buildFinalDiagnosticSetSARIF(set)
	}
	return buildDeterministicDiagnosticSetSARIF(set)
}

func buildDeterministicDiagnosticSetSARIF(set diagnostics.Set) (sarifLog, error) {
	if len(set.DeterministicChecks()) != 1 {
		return sarifLog{}, fmt.Errorf("deterministic diagnostic set is invalid")
	}
	check := set.DeterministicChecks()[0]
	observations := set.DeterministicObservations()
	if uint32(len(observations)) != check.MatchCount() {
		return sarifLog{}, fmt.Errorf("deterministic observation count differs")
	}
	results := make([]sarifResult, len(observations))
	for index, observation := range observations {
		level, err := diagnosticSARIFLevel(observation.Severity())
		if err != nil {
			return sarifLog{}, err
		}
		evidence := observation.EvidenceIDs()
		if len(evidence) == 0 || len(evidence) > 16 {
			return sarifLog{}, fmt.Errorf("deterministic observation evidence differs")
		}
		results[index] = sarifResult{RuleID: staticDebugOutputSARIFRule, Level: level, Message: sarifMessage{Text: observation.Title() + ": " + observation.Message()}, Locations: []sarifLocation{{PhysicalLocation: sarifPhysicalLocation{ArtifactLocation: sarifArtifactLocation{URI: sarifArtifactURI(observation.Path())}, Region: sarifRegion{StartLine: int(observation.StartLine()), EndLine: int(observation.EndLine())}}}}, Fingerprints: map[string]string{"openTrestleObservationId/v1": observation.Identity()}, Properties: sarifResultProperties{EvidenceIDs: evidence, ObservationIdentity: observation.Identity(), AnalysisResultID: set.AnalysisResultIdentity(), CheckID: check.Identity()}}
	}
	return sarifLog{Schema: sarifSchemaURI, Version: "2.1.0", Runs: []sarifRun{{Tool: sarifTool{Driver: sarifDriver{Name: "Open Trestle", Rules: []sarifRule{{ID: staticDebugOutputSARIFRule, ShortDescription: sarifMessage{Text: "Debug output left in source"}, DefaultConfiguration: sarifConfiguration{Level: "warning"}}}}}, Results: results, Properties: sarifRunProperties{Status: review.OutcomeInconclusive, Reason: "deterministic_check_" + check.State().String(), SnapshotID: set.SnapshotIdentity(), Revision: set.HeadRevision(), DiagnosticSetID: set.Identity(), AnalysisResultID: set.AnalysisResultIdentity(), ChangeID: check.ChangeIdentity(), CheckID: check.Identity(), CheckState: check.State().String()}}}}, nil
}

// Version 5 findings are independently verified diagnostics, not deterministic observations.
// A check match has no location in this schema and must not generate a result.
func buildVerifiedDiagnosticSetSARIF(set diagnostics.Set) (sarifLog, error) {
	checks := set.DeterministicChecks()
	if len(checks) != 1 {
		return sarifLog{}, fmt.Errorf("version %d diagnostic check is invalid", set.SchemaVersion())
	}
	check := checks[0]
	findings := set.Findings()
	results, notifications, err := verifiedDiagnosticSARIFResults(findings)
	if err != nil {
		return sarifLog{}, err
	}
	omissions := make([]sarifOmission, 0, len(set.OmissionSummaries()))
	for _, summary := range set.OmissionSummaries() {
		omissions = append(omissions, sarifOmission{Reason: summary.Reason().String(), Count: summary.Count()})
	}
	// Whole-log status does not approve a run, even when all recorded axes are complete.
	reason := "review status is advisory; no approval asserted"
	if set.InconclusiveCount() > 0 {
		reason += "; candidate verification inconclusive"
	}
	if set.RejectedCount() > 0 {
		reason += "; rejected candidates"
	}
	if set.SourceOmittedCount() > 0 {
		reason += "; source omission"
	}
	if check.State() != diagnostics.CheckPassed {
		reason += "; deterministic check " + check.State().String()
	}
	if !check.Complete() {
		reason += "; deterministic scan coverage incomplete"
	}
	properties := sarifRunProperties{
		Status: review.OutcomeInconclusive, Reason: reason,
		SnapshotID: set.SnapshotIdentity(), Revision: set.HeadRevision(), DiagnosticSetID: set.Identity(),
		VerifiedSetID: set.VerifiedSetIdentity(), VerificationContextID: set.VerificationContextIdentity(),
		ChangeID: check.ChangeIdentity(), CheckID: check.Identity(), CheckState: check.State().String(),
		SourceCheckID: check.SourceCheckIdentity(), CheckAnalysisResultID: check.AnalysisResultIdentity(),
		CheckKey: check.Key(), CheckRuleVersion: sarifPointer(check.RuleVersion()),
		ApplicableFiles: sarifPointer(check.ApplicableFiles()), ApplicableRanges: sarifPointer(check.ApplicableRanges()),
		CheckedFiles: sarifPointer(check.CheckedFiles()), CheckedRanges: sarifPointer(check.CheckedRanges()),
		MatchCount: sarifPointer(check.MatchCount()), CandidateCount: sarifPointer(set.CandidateCount()),
		VerifiedCount: sarifPointer(set.VerifiedCount()), RejectedCount: sarifPointer(set.RejectedCount()),
		InconclusiveCount:   sarifPointer(set.InconclusiveCount()),
		SourceAnalyzedCount: sarifPointer(set.SourceAnalyzedCount()),
		SourceSelectedCount: sarifPointer(set.SourceSelectedCount()),
		SourceOmittedCount:  sarifPointer(set.SourceOmittedCount()), Omissions: omissions,
	}
	rules := make([]sarifRule, 0, 1)
	if len(findings) != 0 {
		rules = append(rules, sarifRule{
			ID:                   verifiedFindingSARIFRule,
			ShortDescription:     sarifMessage{Text: "Independently verified finding"},
			DefaultConfiguration: sarifConfiguration{Level: "warning"},
		})
	}
	log := sarifLog{Schema: sarifSchemaURI, Version: "2.1.0", Runs: []sarifRun{{
		Tool:        sarifTool{Driver: sarifDriver{Name: "Open Trestle", Rules: rules}},
		Invocations: unplacedFindingInvocations(notifications),
		Results:     results, Properties: properties,
	}}}
	// writeJSONResult marshals this unchanged log and appends one newline.
	// Do not truncate results: failure is safer than a partial finding set.
	encoded, err := json.Marshal(log)
	if err != nil {
		return sarifLog{}, fmt.Errorf("encode version %d SARIF: %w", set.SchemaVersion(), err)
	}
	if len(encoded)+1 > maxDiagnosticSARIFBytes {
		return sarifLog{}, fmt.Errorf("version %d SARIF exceeds %d-byte limit", set.SchemaVersion(), maxDiagnosticSARIFBytes)
	}
	return log, nil
}

func sarifPointer[T any](value T) *T { return &value }

func diagnosticSARIFLevel(severity diagnostics.Severity) (string, error) {
	switch severity {
	case diagnostics.SeverityError:
		return "error", nil
	case diagnostics.SeverityWarning:
		return "warning", nil
	case diagnostics.SeverityInformation, diagnostics.SeverityHint:
		return "note", nil
	default:
		return "", fmt.Errorf("unsupported diagnostic severity")
	}
}

func buildLocalGitReviewSARIF(result localGitReviewResult) (sarifLog, error) {
	if result.Contract != "open-trestle/local-git-review-result" || result.SchemaVersion != 2 {
		return sarifLog{}, fmt.Errorf("local Git review result contract is invalid")
	}
	if err := validateLocalGitReviewWireEvidence(result.Findings, result.Evidence); err != nil {
		return sarifLog{}, err
	}
	results := make([]sarifResult, len(result.Findings))
	for index, finding := range result.Findings {
		item := result.Evidence[index]
		if len(finding.EvidenceIDs) != 1 || finding.EvidenceIDs[0] != item.ID || finding.Path != item.Path || finding.StartLine != item.StartLine || finding.EndLine != item.EndLine {
			return sarifLog{}, fmt.Errorf("finding and evidence binding differs")
		}
		level, err := sarifLevel(review.Severity(finding.Severity))
		if err != nil {
			return sarifLog{}, err
		}
		results[index] = sarifResult{
			RuleID:  staticDebugOutputSARIFRule,
			Level:   level,
			Message: sarifMessage{Text: finding.Title},
			Locations: []sarifLocation{{
				PhysicalLocation: sarifPhysicalLocation{
					ArtifactLocation: sarifArtifactLocation{URI: sarifArtifactURI(finding.Path)},
					Region:           sarifRegion{StartLine: finding.StartLine, EndLine: finding.EndLine},
				},
			}},
			Fingerprints: map[string]string{"openTrestleFindingId/v1": finding.ID},
			Properties:   sarifResultProperties{EvidenceID: item.ID, EvidenceDigest: item.Digest},
		}
	}
	outcome := review.OutcomeInconclusive
	reason := string(result.Status)
	if result.Status == localGitReviewStatusFindings {
		outcome = review.OutcomeVerified
		reason = ""
	}
	return sarifLog{
		Schema:  sarifSchemaURI,
		Version: "2.1.0",
		Runs: []sarifRun{{
			Tool: sarifTool{Driver: sarifDriver{
				Name: "Open Trestle",
				Rules: []sarifRule{{
					ID:                   staticDebugOutputSARIFRule,
					ShortDescription:     sarifMessage{Text: "Debug output left in source"},
					DefaultConfiguration: sarifConfiguration{Level: "warning"},
				}},
			}},
			Results:    results,
			Properties: sarifRunProperties{Status: outcome, Reason: reason},
		}},
	}, nil
}

func validateLocalGitReviewWireEvidence(findings []localGitReviewFindingResult, items []localGitReviewEvidenceResult) error {
	if len(findings) != len(items) {
		return fmt.Errorf("finding and evidence counts differ")
	}
	findingIDs := make(map[string]struct{}, len(findings))
	evidenceIDs := make(map[string]struct{}, len(items))
	for index, finding := range findings {
		item := items[index]
		if _, exists := findingIDs[finding.ID]; exists {
			return fmt.Errorf("duplicate finding identity")
		}
		if _, exists := evidenceIDs[item.ID]; exists {
			return fmt.Errorf("duplicate evidence identity")
		}
		if len(finding.EvidenceIDs) != 1 || finding.EvidenceIDs[0] != item.ID || finding.Path != item.Path || finding.StartLine != item.StartLine || finding.EndLine != item.EndLine {
			return fmt.Errorf("finding and evidence binding differs")
		}
		findingIDs[finding.ID] = struct{}{}
		evidenceIDs[item.ID] = struct{}{}
	}
	return nil
}

func sarifLevel(severity review.Severity) (string, error) {
	switch severity {
	case review.SeverityLow:
		return "note", nil
	case review.SeverityMedium:
		return "warning", nil
	case review.SeverityHigh, review.SeverityCritical:
		return "error", nil
	default:
		return "", fmt.Errorf("unsupported finding severity: %q", severity)
	}
}

func sarifArtifactURI(sourcePath string) string {
	return (&url.URL{Path: sourcePath}).String()
}
