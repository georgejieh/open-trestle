// Package diagnostics defines secret-free review diagnostics and their evidence authority.
package diagnostics

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/georgejieh/open-trestle/audit"
	"io"
	"path"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxDiagnostics             = 100
	maxDiagnosticTextBytes     = 4096
	maxDiagnosticPathBytes     = 1024
	maxDiagnosticLine          = 10000000
	maxDiagnosticSourceCount   = 65664
	maxDiagnosticSelectedCount = 32
	maxEncodedSetBytes         = MaxEncodedSetBytes
)

// MaxEncodedSetBytes is the complete canonical diagnostic payload budget.
const MaxEncodedSetBytes = 1 << 20

// MaxDeterministicObservations is the bounded location count in one deterministic-only set.
const MaxDeterministicObservations = 8192

var (
	// ErrInvalidFinding identifies malformed or unbound diagnostic data.
	ErrInvalidFinding = errors.New("invalid review diagnostic")
	// ErrInvalidFindingIdentity identifies content inconsistent with its diagnostic identity.
	ErrInvalidFindingIdentity = errors.New("invalid review diagnostic identity")
	// ErrInvalidSet identifies malformed, duplicate, unsorted, or cross-scope diagnostics.
	ErrInvalidSet = errors.New("invalid review diagnostic set")
	// ErrInvalidSetIdentity identifies set content inconsistent with its identity.
	ErrInvalidSetIdentity = errors.New("invalid review diagnostic set identity")
	// ErrInvalidSetEncoding identifies noncanonical, unknown, or excessive JSON.
	ErrInvalidSetEncoding = errors.New("invalid review diagnostic set encoding")
	// ErrSetResourceLimit identifies a canonical deterministic set beyond the durable payload budget.
	ErrSetResourceLimit = errors.New("review diagnostic set resource limit")
)

// Severity is a closed editor-neutral diagnostic level.
type Severity uint8

const (
	SeverityError Severity = iota + 1
	SeverityWarning
	SeverityInformation
	SeverityHint
)

func (s Severity) String() string {
	switch s {
	case SeverityError:
		return "error"
	case SeverityWarning:
		return "warning"
	case SeverityInformation:
		return "information"
	case SeverityHint:
		return "hint"
	default:
		return ""
	}
}

// LineSide names the coordinate space of a finding's lines. Head lines are
// lines of the reviewed head revision; base lines are removed lines of the
// base revision, on the base path. The two spaces never compare equal.
type LineSide uint8

const (
	// LineSideHead is the zero value: lines of the reviewed head revision.
	LineSideHead LineSide = iota
	// LineSideBase is removed lines of the base revision.
	LineSideBase
)

// String returns "head" or "base".
func (s LineSide) String() string {
	switch s {
	case LineSideHead:
		return "head"
	case LineSideBase:
		return "base"
	default:
		return ""
	}
}

// recordedSide is the omitempty record token: head is absent.
func recordedSide(side LineSide) string {
	if side == LineSideBase {
		return "base"
	}
	return ""
}

func parseRecordedSide(value string) (LineSide, error) {
	switch value {
	case "":
		return LineSideHead, nil
	case "base":
		return LineSideBase, nil
	default:
		return 0, ErrInvalidFinding
	}
}

// Finding is one independently verified source-range diagnostic.
type Finding struct {
	identity, sourceIdentity, fingerprint, title, message, path string
	severity                                                    Severity
	startLine, endLine                                          uint32
	evidenceIDs                                                 []string
	side                                                        LineSide
	// headLine is, for a base-side finding at a deletion point, the head line
	// beside which its base lines were removed; 0 otherwise.
	headLine uint32
	// reviewSeverity is the review's own level, or empty for a finding
	// recorded without one. severityBound is the bound that lowered it for
	// reporting, or empty.
	reviewSeverity ReviewSeverity
	severityBound  SeverityBound
}

// NewFinding creates a verified diagnostic on head lines.
func NewFinding(sourceIdentity, fingerprint, title, message string, severity Severity, sourcePath string, startLine, endLine uint32, evidenceIDs []string) (Finding, error) {
	return NewFindingOnSide(sourceIdentity, fingerprint, title, message, severity, sourcePath, LineSideHead, startLine, endLine, evidenceIDs)
}

// NewFindingOnSide creates a verified diagnostic whose lines are on the given
// side. A base-side diagnostic's path and lines name removed base lines; only
// set versions 8 and 9, and a final set that carries one, can record one.
func NewFindingOnSide(sourceIdentity, fingerprint, title, message string, severity Severity, sourcePath string, side LineSide, startLine, endLine uint32, evidenceIDs []string) (Finding, error) {
	return newFinding(sourceIdentity, fingerprint, title, message, severity, "", "", sourcePath, side, startLine, endLine, 0, evidenceIDs)
}

// NewBaseSideFinding creates a verified diagnostic on removed base lines.
// headLine is the head line beside which they were removed, or 0 when no head
// line remains beside them, such as for a removed file.
func NewBaseSideFinding(sourceIdentity, fingerprint, title, message string, severity Severity, sourcePath string, startLine, endLine, headLine uint32, evidenceIDs []string) (Finding, error) {
	return newFinding(sourceIdentity, fingerprint, title, message, severity, "", "", sourcePath, LineSideBase, startLine, endLine, headLine, evidenceIDs)
}

func newFinding(sourceIdentity, fingerprint, title, message string, severity Severity, reviewSeverity ReviewSeverity, bound SeverityBound, sourcePath string, side LineSide, startLine, endLine, headLine uint32, evidenceIDs []string) (Finding, error) {
	evidence := append([]string(nil), evidenceIDs...)
	sort.Strings(evidence)
	validIdentity := validDigest(sourceIdentity) && validDigest(fingerprint)
	validContent := validText(title, 256) && validText(message, maxDiagnosticTextBytes)
	validBound := bound == "" || reviewSeverity != "" && bound.Ceiling() != "" && reviewSeverity.Rank() > bound.Ceiling().Rank()
	validSeverity := severity.String() != "" && (reviewSeverity == "" || reviewSeverity.Allows(severity)) && validBound
	validLocation := validSeverity && side.String() != "" && validPath(sourcePath) && startLine > 0 && endLine >= startLine && endLine <= maxDiagnosticLine &&
		headLine <= maxDiagnosticLine && (headLine == 0 || side == LineSideBase)
	validEvidence := len(evidence) > 0 && len(evidence) <= 16
	if !validIdentity || !validContent || !validLocation || !validEvidence {
		return Finding{}, ErrInvalidFinding
	}
	for index, identity := range evidence {
		if !validEvidenceID(identity) || index > 0 && identity == evidence[index-1] {
			return Finding{}, ErrInvalidFinding
		}
	}
	finding := Finding{
		sourceIdentity: sourceIdentity, fingerprint: fingerprint,
		title: strings.Clone(title), message: strings.Clone(message), severity: severity, reviewSeverity: reviewSeverity, severityBound: bound,
		path: strings.Clone(sourcePath), startLine: startLine, endLine: endLine, evidenceIDs: evidence, side: side, headLine: headLine,
	}
	finding.identity = hashValue(struct {
		SourceIdentity string   `json:"source_identity"`
		Fingerprint    string   `json:"fingerprint"`
		Title          string   `json:"title"`
		Message        string   `json:"message"`
		Severity       string   `json:"severity"`
		Path           string   `json:"path"`
		StartLine      uint32   `json:"start_line"`
		EndLine        uint32   `json:"end_line"`
		Evidence       []string `json:"evidence"`
		// Side and HeadLine are present only for base lines, ReviewSeverity
		// only when recorded and SeverityBound only when a bound lowered it,
		// so other diagnostics keep their historical identities.
		Side           string `json:"side,omitempty"`
		HeadLine       uint32 `json:"head_line,omitempty"`
		ReviewSeverity string `json:"review_severity,omitempty"`
		SeverityBound  string `json:"severity_bound,omitempty"`
	}{sourceIdentity, fingerprint, title, message, severity.String(), sourcePath, startLine, endLine, evidence, recordedSide(side), headLine, string(reviewSeverity), string(bound)})
	return finding, nil
}
func (f Finding) Identity() string       { return f.identity }
func (f Finding) SourceIdentity() string { return f.sourceIdentity }
func (f Finding) Fingerprint() string    { return f.fingerprint }
func (f Finding) Title() string          { return f.title }
func (f Finding) Message() string        { return f.message }
func (f Finding) Severity() Severity     { return f.severity }
func (f Finding) Path() string           { return f.path }
func (f Finding) StartLine() uint32      { return f.startLine }
func (f Finding) EndLine() uint32        { return f.endLine }

// Side reports whether Path, StartLine and EndLine name head lines or removed
// base lines.
func (f Finding) Side() LineSide { return f.side }

// HeadLine returns, for a base-side finding at a deletion point, the head line
// beside which its base lines were removed; 0 otherwise.
func (f Finding) HeadLine() uint32      { return f.headLine }
func (f Finding) EvidenceIDs() []string { return append([]string(nil), f.evidenceIDs...) }
func (f Finding) Validate() error {
	rebuilt, err := newFinding(f.sourceIdentity, f.fingerprint, f.title, f.message, f.severity, f.reviewSeverity, f.severityBound, f.path, f.side, f.startLine, f.endLine, f.headLine, f.evidenceIDs)
	if err != nil {
		return err
	}
	if rebuilt.identity != f.identity {
		return ErrInvalidFindingIdentity
	}
	return nil
}

func (f Finding) String() string   { return "verified review diagnostic" }
func (f Finding) GoString() string { return "diagnostics.Finding{<redacted>}" }
func (f Finding) Format(state fmt.State, verb rune) {
	writeFormat(state, verb, "verified review diagnostic", "diagnostics.Finding{<redacted>}")
}

// OmissionReason is a closed content-free source omission category.
type OmissionReason uint8

const (
	OmissionAuthorization OmissionReason = iota + 1
	OmissionResourceLimit
	OmissionUnsupported
	OmissionAnalysisFailure
	OmissionDuplicate
	OmissionSelectionLimit
	// OmissionConfigured counts changed files the repository's review
	// config leaves out.
	OmissionConfigured
)

func (r OmissionReason) String() string {
	switch r {
	case OmissionAuthorization:
		return "authorization"
	case OmissionResourceLimit:
		return "resource_limit"
	case OmissionUnsupported:
		return "unsupported"
	case OmissionAnalysisFailure:
		return "analysis_failure"
	case OmissionDuplicate:
		return "duplicate"
	case OmissionSelectionLimit:
		return "selection_limit"
	case OmissionConfigured:
		return "configured"
	default:
		return ""
	}
}

// OmissionSummary contains no source path or content.
type OmissionSummary struct {
	reason OmissionReason
	count  uint32
}

// NewOmissionSummary creates one bounded aggregate source-omission count.
func NewOmissionSummary(reason OmissionReason, count uint32) (OmissionSummary, error) {
	if reason.String() == "" || count == 0 || count > maxDiagnosticSourceCount {
		return OmissionSummary{}, ErrInvalidSet
	}
	return OmissionSummary{reason: reason, count: count}, nil
}

func (s OmissionSummary) Reason() OmissionReason { return s.reason }
func (s OmissionSummary) Count() uint32          { return s.count }
func (s OmissionSummary) Validate() error {
	rebuilt, err := NewOmissionSummary(s.reason, s.count)
	if err != nil || rebuilt != s {
		return ErrInvalidSet
	}
	return nil
}

// Set is a content-addressed snapshot of diagnostics and optional verification coverage for one review run.
type Set struct {
	identity, snapshotIdentity, headRevision, verifiedSetIdentity, sourceContextIdentity string
	scope                                                                                audit.ReviewScope
	analysisResultIdentity, reviewSnapshotIdentity                                       string
	findings                                                                             []Finding
	omissionSummaries                                                                    []OmissionSummary
	deterministicChecks                                                                  []DeterministicCheck
	deterministicObservations                                                            []DeterministicObservation
	schemaVersion                                                                        int
	finalOutcome                                                                         FinalOutcome
	candidateCount, rejectedCount, inconclusiveCount                                     uint16
	sourceAnalyzedCount, sourceSelectedCount, sourceOmittedCount                         uint32

	contextRefusal  ContextRefusal
	evidenceExpired bool
}

// NewSetWithDeterministicChecks constructs a verified set with one exact
// content-free check: version 9 exactly when the findings record the review's
// own severity, which then every finding must; otherwise version 8 exactly
// when at least one finding is on base lines; otherwise version 5. Version 8
// is version 5 plus a recorded side on such findings, and version 9 is
// version 8 plus a review severity on every finding, so a set without them
// keeps its earlier bytes and identity.
func NewSetWithDeterministicChecks(scope audit.ReviewScope, snapshotIdentity, headRevision, verifiedSetIdentity, sourceContextIdentity string, candidateCount, rejectedCount, inconclusiveCount uint16, sourceAnalyzedCount, sourceSelectedCount, sourceOmittedCount uint32, omissionSummaries []OmissionSummary, deterministicChecks []DeterministicCheck, findings []Finding) (Set, error) {
	schemaVersion, validLevels := verifiedSchemaVersion(findings)
	verifiedCount := uint16(len(findings))
	totalCount := uint32(verifiedCount) + uint32(rejectedCount) + uint32(inconclusiveCount)
	validCandidateCoverage := candidateCount <= maxDiagnostics && totalCount == uint32(candidateCount)
	validSourceCoverage := sourceAnalyzedCount > 0 && sourceAnalyzedCount <= maxDiagnosticSourceCount && sourceSelectedCount > 0 && sourceSelectedCount <= maxDiagnosticSelectedCount && sourceOmittedCount <= maxDiagnosticSourceCount && uint64(sourceSelectedCount)+uint64(sourceOmittedCount) == uint64(sourceAnalyzedCount)
	canonicalOmissions := append([]OmissionSummary(nil), omissionSummaries...)
	sort.Slice(canonicalOmissions, func(i, j int) bool {
		return canonicalOmissions[i].Reason().String() < canonicalOmissions[j].Reason().String()
	})
	omissionTotal := uint64(0)
	validOmissions := len(canonicalOmissions) <= 6
	for index, summary := range canonicalOmissions {
		if summary.Validate() != nil || index > 0 && canonicalOmissions[index-1].Reason() == summary.Reason() {
			validOmissions = false
		}
		omissionTotal += uint64(summary.Count())
	}
	validOmissions = validOmissions && omissionTotal == uint64(sourceOmittedCount) && (sourceOmittedCount == 0) == (len(canonicalOmissions) == 0)
	canonicalChecks := append([]DeterministicCheck(nil), deterministicChecks...)
	validChecks := len(canonicalChecks) == 1 && canonicalChecks[0].Validate() == nil
	validCoverage := validCandidateCoverage && validDigest(sourceContextIdentity) && validSourceCoverage && validOmissions && validChecks && validLevels
	if scope.Validate() != nil || !validDigest(snapshotIdentity) || !validRevision(headRevision) || !validDigest(verifiedSetIdentity) || len(findings) > maxDiagnostics || !validCoverage {
		return Set{}, ErrInvalidSet
	}
	canonical := append([]Finding(nil), findings...)
	sort.SliceStable(canonical, func(i, j int) bool { return findingLess(canonical[i], canonical[j]) })
	identities := make(map[string]bool, len(canonical))
	for _, finding := range canonical {
		if finding.Validate() != nil || identities[finding.Identity()] {
			return Set{}, ErrInvalidSet
		}
		identities[finding.Identity()] = true
	}
	set := Set{scope: scope, snapshotIdentity: snapshotIdentity, headRevision: headRevision, verifiedSetIdentity: verifiedSetIdentity, findings: canonical, schemaVersion: schemaVersion, candidateCount: candidateCount, rejectedCount: rejectedCount, inconclusiveCount: inconclusiveCount, sourceAnalyzedCount: sourceAnalyzedCount, sourceSelectedCount: sourceSelectedCount, sourceContextIdentity: sourceContextIdentity, sourceOmittedCount: sourceOmittedCount, omissionSummaries: canonicalOmissions, deterministicChecks: canonicalChecks}
	set.identity = deriveSetIdentity(set)
	return set, nil
}

// verifiedVersion reports a verified set version that carries one
// deterministic check: 5, 8 with base-side findings, or 9 with review
// severities.
func verifiedVersion(version int) bool {
	return version == 5 || version == 8 || version == 9
}

// verifiedSchemaVersion selects the version of a verified set and reports
// whether the findings record a review severity on all of them or on none.
func verifiedSchemaVersion(findings []Finding) (int, bool) {
	recorded, base := 0, false
	for _, finding := range findings {
		if finding.reviewSeverity != "" {
			recorded++
		}
		base = base || finding.side == LineSideBase
	}
	switch {
	case recorded > 0:
		return 9, recorded == len(findings)
	case base:
		return 8, true
	}
	return 5, true
}

// NewSetWithDeterministicObservations constructs version 6 without implying independent verification.
func NewSetWithDeterministicObservations(scope audit.ReviewScope, snapshotIdentity, headRevision, analysisResultIdentity string, deterministicChecks []DeterministicCheck, observations []DeterministicObservation) (Set, error) {
	checks := append([]DeterministicCheck(nil), deterministicChecks...)
	canonical := append([]DeterministicObservation(nil), observations...)
	sort.Slice(canonical, func(i, j int) bool { return deterministicObservationLess(canonical[i], canonical[j]) })
	valid := scope.Validate() == nil && validDigest(snapshotIdentity) && validRevision(headRevision) && validDigest(analysisResultIdentity) && len(checks) == 1 && checks[0].Validate() == nil && checks[0].AnalysisResultIdentity() == analysisResultIdentity && len(canonical) <= MaxDeterministicObservations && uint32(len(canonical)) == checks[0].MatchCount()
	for index, observation := range canonical {
		if observation.Validate() != nil || observation.AnalysisResultIdentity() != analysisResultIdentity || observation.CheckIdentity() != checks[0].Identity() || index > 0 && canonical[index-1].Identity() == observation.Identity() {
			valid = false
		}
	}
	if !valid {
		return Set{}, ErrInvalidSet
	}
	set := Set{scope: scope, snapshotIdentity: snapshotIdentity, headRevision: headRevision, analysisResultIdentity: analysisResultIdentity, deterministicChecks: checks, deterministicObservations: canonical, schemaVersion: 6}
	set.identity = deriveSetIdentity(set)
	encoded, encodeErr := json.Marshal(setToRecordV6(set))
	if encodeErr != nil || len(encoded) > MaxEncodedSetBytes {
		return Set{}, ErrSetResourceLimit
	}
	return set, nil
}

func (s Set) Identity() string         { return s.identity }
func (s Set) Scope() audit.ReviewScope { return s.scope }
func (s Set) SnapshotIdentity() string { return s.snapshotIdentity }

// ReviewSnapshotIdentity is the selected model review snapshot for V7 only.
func (s Set) ReviewSnapshotIdentity() string      { return s.reviewSnapshotIdentity }
func (s Set) HeadRevision() string                { return s.headRevision }
func (s Set) VerifiedSetIdentity() string         { return s.verifiedSetIdentity }
func (s Set) AnalysisResultIdentity() string      { return s.analysisResultIdentity }
func (s Set) SchemaVersion() int                  { return s.schemaVersion }
func (s Set) Outcome() FinalOutcome               { return s.finalOutcome }
func (s Set) CandidateCount() uint16              { return s.candidateCount }
func (s Set) VerifiedCount() uint16               { return uint16(len(s.findings)) }
func (s Set) RejectedCount() uint16               { return s.rejectedCount }
func (s Set) InconclusiveCount() uint16           { return s.inconclusiveCount }
func (s Set) VerificationContextIdentity() string { return s.sourceContextIdentity }
func (s Set) SourceAnalyzedCount() uint32         { return s.sourceAnalyzedCount }
func (s Set) SourceSelectedCount() uint32         { return s.sourceSelectedCount }
func (s Set) SourceOmittedCount() uint32          { return s.sourceOmittedCount }
func (s Set) OmissionSummaries() []OmissionSummary {
	return append([]OmissionSummary(nil), s.omissionSummaries...)
}
func (s Set) DeterministicChecks() []DeterministicCheck {
	return append([]DeterministicCheck(nil), s.deterministicChecks...)
}
func (s Set) Findings() []Finding { return append([]Finding(nil), s.findings...) }
func (s Set) DeterministicObservations() []DeterministicObservation {
	return append([]DeterministicObservation(nil), s.deterministicObservations...)
}
func (s Set) Validate() error {
	var rebuilt Set
	var err error
	if verifiedVersion(s.schemaVersion) {
		rebuilt, err = NewSetWithDeterministicChecks(s.scope, s.snapshotIdentity, s.headRevision, s.verifiedSetIdentity, s.sourceContextIdentity, s.candidateCount, s.rejectedCount, s.inconclusiveCount, s.sourceAnalyzedCount, s.sourceSelectedCount, s.sourceOmittedCount, s.omissionSummaries, s.deterministicChecks, s.findings)
	} else if s.schemaVersion == 6 {
		rebuilt, err = NewSetWithDeterministicObservations(s.scope, s.snapshotIdentity, s.headRevision, s.analysisResultIdentity, s.deterministicChecks, s.deterministicObservations)
	} else if s.schemaVersion == 7 {
		deterministic, verified := s.finalParts()
		rebuilt, err = NewFinalReviewSet(s.scope, s.snapshotIdentity, s.headRevision, s.finalOutcome, deterministic, verified)
		if err == nil && s.contextRefusal.Reason != "" {
			rebuilt, err = rebuilt.WithContextRefusal(s.contextRefusal)
		}
		if err == nil && s.evidenceExpired {
			rebuilt, err = rebuilt.WithEvidenceExpired()
		}
	} else {
		return ErrInvalidSet
	}
	if err != nil {
		return err
	}
	if rebuilt.identity != s.identity || rebuilt.finalOutcome != s.finalOutcome || rebuilt.candidateCount != s.candidateCount || rebuilt.rejectedCount != s.rejectedCount || rebuilt.inconclusiveCount != s.inconclusiveCount || rebuilt.analysisResultIdentity != s.analysisResultIdentity || rebuilt.reviewSnapshotIdentity != s.reviewSnapshotIdentity || rebuilt.sourceContextIdentity != s.sourceContextIdentity || rebuilt.sourceAnalyzedCount != s.sourceAnalyzedCount || rebuilt.sourceSelectedCount != s.sourceSelectedCount || rebuilt.sourceOmittedCount != s.sourceOmittedCount {
		return ErrInvalidSetIdentity
	}
	if len(rebuilt.omissionSummaries) != len(s.omissionSummaries) {
		return ErrInvalidSetIdentity
	}
	for index := range rebuilt.omissionSummaries {
		if rebuilt.omissionSummaries[index] != s.omissionSummaries[index] {
			return ErrInvalidSetIdentity
		}
	}
	if len(rebuilt.deterministicChecks) != len(s.deterministicChecks) {
		return ErrInvalidSetIdentity
	}
	for index := range rebuilt.deterministicChecks {
		if rebuilt.deterministicChecks[index] != s.deterministicChecks[index] {
			return ErrInvalidSetIdentity
		}
	}
	if len(rebuilt.deterministicObservations) != len(s.deterministicObservations) {
		return ErrInvalidSetIdentity
	}
	for index := range rebuilt.deterministicObservations {
		if rebuilt.deterministicObservations[index].Identity() != s.deterministicObservations[index].Identity() {
			return ErrInvalidSetIdentity
		}
	}
	for index := range rebuilt.findings {
		if rebuilt.findings[index].Identity() != s.findings[index].Identity() {
			return ErrInvalidSet
		}
	}
	return nil
}
func (s Set) String() string   { return "review diagnostic set" }
func (s Set) GoString() string { return "diagnostics.Set{<redacted>}" }

type findingRecord struct {
	Identity       string `json:"identity"`
	SourceIdentity string `json:"source_identity"`
	Fingerprint    string `json:"fingerprint"`
	Title          string `json:"title"`
	Message        string `json:"message"`
	Severity       string `json:"severity"`
	// ReviewSeverity is the review's own level, present on every finding of
	// version 9 and on none of an earlier version. ReportedSeverity and
	// SeverityBound are present together, only in version 9, when a bound
	// lowered that level: the reported level and the bound.
	ReviewSeverity   string `json:"review_severity,omitempty"`
	ReportedSeverity string `json:"reported_severity,omitempty"`
	SeverityBound    string `json:"severity_bound,omitempty"`
	Path             string `json:"path"`
	StartLine        uint32 `json:"start_line"`
	EndLine          uint32 `json:"end_line"`
	// Side is "base" only in versions 8 and 9, for a finding on removed base
	// lines, and HeadLine is then the head line of its deletion point, if any.
	Side        string   `json:"side,omitempty"`
	HeadLine    uint32   `json:"head_line,omitempty"`
	EvidenceIDs []string `json:"evidence_ids"`
}
type coverageRecord struct {
	CandidateCount    uint16 `json:"candidate_count"`
	VerifiedCount     uint16 `json:"verified_count"`
	RejectedCount     uint16 `json:"rejected_count"`
	InconclusiveCount uint16 `json:"inconclusive_count"`
}
type omissionSummaryRecord struct {
	Reason string `json:"reason"`
	Count  uint32 `json:"count"`
}
type sourceCoverageRecord struct {
	VerificationContextIdentity string                  `json:"verification_context_identity"`
	AnalyzedCount               uint32                  `json:"analyzed_count"`
	SelectedCount               uint32                  `json:"selected_count"`
	OmittedCount                uint32                  `json:"omitted_count"`
	Omissions                   []omissionSummaryRecord `json:"omissions"`
}
type deterministicCheckRecord struct {
	Identity               string `json:"identity"`
	SourceCheckIdentity    string `json:"source_check_identity"`
	AnalysisResultIdentity string `json:"analysis_result_identity"`
	ChangeIdentity         string `json:"change_identity"`
	Key                    string `json:"key"`
	RuleVersion            uint16 `json:"rule_version"`
	State                  string `json:"state"`
	ApplicableFiles        uint32 `json:"applicable_files"`
	ApplicableRanges       uint32 `json:"applicable_ranges"`
	CheckedFiles           uint32 `json:"checked_files"`
	CheckedRanges          uint32 `json:"checked_ranges"`
	Matches                uint32 `json:"matches"`
}
type setRecordV5 struct {
	Contract            string                     `json:"contract"`
	SchemaVersion       int                        `json:"schema_version"`
	Identity            string                     `json:"identity"`
	TenantID            string                     `json:"tenant_id"`
	RepositoryID        string                     `json:"repository_id"`
	ReviewRunID         string                     `json:"review_run_id"`
	SnapshotIdentity    string                     `json:"snapshot_identity"`
	HeadRevision        string                     `json:"head_revision"`
	VerifiedSetIdentity string                     `json:"verified_set_identity"`
	Coverage            coverageRecord             `json:"coverage"`
	SourceCoverage      sourceCoverageRecord       `json:"source_coverage"`
	Checks              []deterministicCheckRecord `json:"checks"`
	Findings            []findingRecord            `json:"findings"`
}

type deterministicObservationRecord struct {
	Identity               string   `json:"identity"`
	SourceIdentity         string   `json:"source_identity"`
	Fingerprint            string   `json:"fingerprint"`
	AnalysisResultIdentity string   `json:"analysis_result_identity"`
	CheckIdentity          string   `json:"check_identity"`
	Title                  string   `json:"title"`
	Message                string   `json:"message"`
	Severity               string   `json:"severity"`
	Path                   string   `json:"path"`
	StartLine              uint32   `json:"start_line"`
	EndLine                uint32   `json:"end_line"`
	EvidenceIDs            []string `json:"evidence_ids"`
}
type setRecordV6 struct {
	Contract               string                           `json:"contract"`
	SchemaVersion          int                              `json:"schema_version"`
	Identity               string                           `json:"identity"`
	TenantID               string                           `json:"tenant_id"`
	RepositoryID           string                           `json:"repository_id"`
	ReviewRunID            string                           `json:"review_run_id"`
	SnapshotIdentity       string                           `json:"snapshot_identity"`
	HeadRevision           string                           `json:"head_revision"`
	AnalysisResultIdentity string                           `json:"analysis_result_identity"`
	Checks                 []deterministicCheckRecord       `json:"checks"`
	Observations           []deterministicObservationRecord `json:"observations"`
}

func EncodeSet(set Set) ([]byte, error) {
	if err := set.Validate(); err != nil {
		return nil, err
	}
	var encoded []byte
	var err error
	switch set.schemaVersion {
	case 5, 8, 9:
		encoded, err = json.Marshal(setToRecordV5(set))
	case 6:
		encoded, err = json.Marshal(setToRecordV6(set))
	case 7:
		encoded, err = json.Marshal(setToRecordV7(set))
	}
	if err != nil {
		return nil, ErrInvalidSetEncoding
	}
	if len(encoded) > maxEncodedSetBytes {
		return nil, ErrSetResourceLimit
	}
	return encoded, nil
}
func ParseSet(encoded []byte) (Set, error) {
	if len(encoded) == 0 || len(encoded) > maxEncodedSetBytes {
		return Set{}, ErrInvalidSetEncoding
	}
	var header struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := json.Unmarshal(encoded, &header); err != nil {
		return Set{}, ErrInvalidSetEncoding
	}
	switch header.SchemaVersion {
	case 5, 8, 9:
		return parseSetV5(encoded)
	case 6:
		return parseSetV6(encoded)
	case 7:
		return parseSetV7(encoded)
	default:
		return Set{}, ErrInvalidSetEncoding
	}
}

func parseSetV5(encoded []byte) (Set, error) {
	var record setRecordV5
	if err := decodeCanonicalSetRecord(encoded, &record); err != nil || record.Contract != "open-trestle/review-diagnostic-set" || !verifiedVersion(record.SchemaVersion) || record.Coverage.VerifiedCount != uint16(len(record.Findings)) || len(record.Checks) != 1 {
		return Set{}, ErrInvalidSetEncoding
	}
	scope, findings, err := parseSetContents(record.TenantID, record.RepositoryID, record.ReviewRunID, record.Findings)
	if err != nil {
		return Set{}, err
	}
	summaries := make([]OmissionSummary, len(record.SourceCoverage.Omissions))
	for index, value := range record.SourceCoverage.Omissions {
		reason, reasonErr := parseOmissionReason(value.Reason)
		if reasonErr != nil {
			return Set{}, reasonErr
		}
		summaries[index], err = NewOmissionSummary(reason, value.Count)
		if err != nil {
			return Set{}, err
		}
	}
	checks := make([]DeterministicCheck, len(record.Checks))
	for index, value := range record.Checks {
		state, stateErr := parseDeterministicCheckState(value.State)
		if stateErr != nil || value.Key != deterministicCheckKey || value.RuleVersion != deterministicCheckRuleVersion {
			return Set{}, ErrInvalidSet
		}
		checks[index], err = NewDeterministicCheck(value.SourceCheckIdentity, value.AnalysisResultIdentity, value.ChangeIdentity, state, value.ApplicableFiles, value.ApplicableRanges, value.CheckedFiles, value.CheckedRanges, value.Matches)
		if err != nil || checks[index].Identity() != value.Identity {
			return Set{}, ErrInvalidSetIdentity
		}
	}
	set, err := NewSetWithDeterministicChecks(scope, record.SnapshotIdentity, record.HeadRevision, record.VerifiedSetIdentity, record.SourceCoverage.VerificationContextIdentity, record.Coverage.CandidateCount, record.Coverage.RejectedCount, record.Coverage.InconclusiveCount, record.SourceCoverage.AnalyzedCount, record.SourceCoverage.SelectedCount, record.SourceCoverage.OmittedCount, summaries, checks, findings)
	if err != nil || set.schemaVersion != record.SchemaVersion || set.identity != record.Identity {
		return Set{}, ErrInvalidSetIdentity
	}
	return verifyParsedSetEncoding(set, encoded)
}

func parseSetV6(encoded []byte) (Set, error) {
	var record setRecordV6
	if err := decodeCanonicalSetRecord(encoded, &record); err != nil || record.Contract != "open-trestle/review-diagnostic-set" || record.SchemaVersion != 6 || len(record.Checks) != 1 {
		return Set{}, ErrInvalidSetEncoding
	}
	scope, err := audit.NewReviewScope(record.TenantID, record.RepositoryID, record.ReviewRunID)
	if err != nil {
		return Set{}, ErrInvalidSetEncoding
	}
	checks := make([]DeterministicCheck, len(record.Checks))
	for index, value := range record.Checks {
		state, stateErr := parseDeterministicCheckState(value.State)
		if stateErr != nil || value.Key != deterministicCheckKey || value.RuleVersion != deterministicCheckRuleVersion {
			return Set{}, ErrInvalidSet
		}
		checks[index], err = NewDeterministicCheck(value.SourceCheckIdentity, value.AnalysisResultIdentity, value.ChangeIdentity, state, value.ApplicableFiles, value.ApplicableRanges, value.CheckedFiles, value.CheckedRanges, value.Matches)
		if err != nil || checks[index].Identity() != value.Identity {
			return Set{}, ErrInvalidSetIdentity
		}
	}
	observations := make([]DeterministicObservation, len(record.Observations))
	for index, value := range record.Observations {
		severity, severityErr := parseSeverity(value.Severity)
		if severityErr != nil {
			return Set{}, severityErr
		}
		observations[index], err = NewDeterministicObservation(value.SourceIdentity, value.Fingerprint, value.AnalysisResultIdentity, value.CheckIdentity, value.Title, value.Message, severity, value.Path, value.StartLine, value.EndLine, value.EvidenceIDs)
		if err != nil || observations[index].Identity() != value.Identity {
			return Set{}, ErrInvalidSetIdentity
		}
	}
	set, err := NewSetWithDeterministicObservations(scope, record.SnapshotIdentity, record.HeadRevision, record.AnalysisResultIdentity, checks, observations)
	if err != nil || set.identity != record.Identity {
		return Set{}, ErrInvalidSetIdentity
	}
	return verifyParsedSetEncoding(set, encoded)
}

func decodeCanonicalSetRecord(encoded []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return ErrInvalidSetEncoding
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrInvalidSetEncoding
	}
	canonical, err := json.Marshal(target)
	if err != nil || !bytes.Equal(canonical, encoded) {
		return ErrInvalidSetEncoding
	}
	return nil
}
func parseSetContents(tenantID, repositoryID, reviewRunID string, records []findingRecord) (audit.ReviewScope, []Finding, error) {
	scope, err := audit.NewReviewScope(tenantID, repositoryID, reviewRunID)
	if err != nil {
		return audit.ReviewScope{}, nil, ErrInvalidSetEncoding
	}
	findings := make([]Finding, len(records))
	for index, value := range records {
		severity, parseErr := parseSeverity(value.Severity)
		if parseErr != nil {
			return audit.ReviewScope{}, nil, parseErr
		}
		side, sideErr := parseRecordedSide(value.Side)
		if sideErr != nil {
			return audit.ReviewScope{}, nil, sideErr
		}
		level, known := ParseReviewSeverity(value.ReviewSeverity)
		if value.ReviewSeverity != "" && !known {
			return audit.ReviewScope{}, nil, ErrInvalidFinding
		}
		// The encoding check refuses a reported level that is not the bound's.
		finding, createErr := newFinding(value.SourceIdentity, value.Fingerprint, value.Title, value.Message, severity, level, SeverityBound(value.SeverityBound), value.Path, side, value.StartLine, value.EndLine, value.HeadLine, value.EvidenceIDs)
		if createErr != nil {
			return audit.ReviewScope{}, nil, createErr
		}
		finding.identity = value.Identity
		findings[index] = finding
	}
	return scope, findings, nil
}
func verifyParsedSetEncoding(set Set, encoded []byte) (Set, error) {
	reencoded, err := EncodeSet(set)
	if err != nil || !bytes.Equal(reencoded, encoded) {
		return Set{}, ErrInvalidSetEncoding
	}
	return set, nil
}
func setToFindingRecords(set Set) []findingRecord {
	findings := make([]findingRecord, len(set.findings))
	for index, value := range set.findings {
		findings[index] = findingRecord{
			Identity: value.identity, SourceIdentity: value.sourceIdentity, Fingerprint: value.fingerprint,
			Title: value.title, Message: value.message, Severity: value.severity.String(), ReviewSeverity: string(value.reviewSeverity), Path: value.path,
			SeverityBound: string(value.severityBound),
			StartLine:     value.startLine, EndLine: value.endLine, Side: recordedSide(value.side), HeadLine: value.headLine, EvidenceIDs: value.EvidenceIDs(),
		}
		if value.severityBound != "" {
			findings[index].ReportedSeverity = string(value.severityBound.Ceiling())
		}
	}
	return findings
}

func setToRecordV5(set Set) setRecordV5 {
	summaries := make([]omissionSummaryRecord, len(set.omissionSummaries))
	for index, summary := range set.omissionSummaries {
		summaries[index] = omissionSummaryRecord{Reason: summary.Reason().String(), Count: summary.Count()}
	}
	checks := make([]deterministicCheckRecord, len(set.deterministicChecks))
	for index, check := range set.deterministicChecks {
		checks[index] = deterministicCheckRecord{Identity: check.Identity(), SourceCheckIdentity: check.SourceCheckIdentity(), AnalysisResultIdentity: check.AnalysisResultIdentity(), ChangeIdentity: check.ChangeIdentity(), Key: check.Key(), RuleVersion: check.RuleVersion(), State: check.State().String(), ApplicableFiles: check.ApplicableFiles(), ApplicableRanges: check.ApplicableRanges(), CheckedFiles: check.CheckedFiles(), CheckedRanges: check.CheckedRanges(), Matches: check.MatchCount()}
	}
	return setRecordV5{
		Contract: "open-trestle/review-diagnostic-set", SchemaVersion: set.schemaVersion,
		Identity: set.identity, TenantID: set.scope.TenantID(), RepositoryID: set.scope.RepositoryID(), ReviewRunID: set.scope.ReviewRunID(),
		SnapshotIdentity: set.snapshotIdentity, HeadRevision: set.headRevision, VerifiedSetIdentity: set.verifiedSetIdentity,
		Coverage:       coverageRecord{CandidateCount: set.candidateCount, VerifiedCount: set.VerifiedCount(), RejectedCount: set.rejectedCount, InconclusiveCount: set.inconclusiveCount},
		SourceCoverage: sourceCoverageRecord{VerificationContextIdentity: set.sourceContextIdentity, AnalyzedCount: set.sourceAnalyzedCount, SelectedCount: set.sourceSelectedCount, OmittedCount: set.sourceOmittedCount, Omissions: summaries},
		Checks:         checks, Findings: setToFindingRecords(set),
	}
}

func setToRecordV6(set Set) setRecordV6 {
	checks := make([]deterministicCheckRecord, len(set.deterministicChecks))
	for index, check := range set.deterministicChecks {
		checks[index] = deterministicCheckRecord{Identity: check.Identity(), SourceCheckIdentity: check.SourceCheckIdentity(), AnalysisResultIdentity: check.AnalysisResultIdentity(), ChangeIdentity: check.ChangeIdentity(), Key: check.Key(), RuleVersion: check.RuleVersion(), State: check.State().String(), ApplicableFiles: check.ApplicableFiles(), ApplicableRanges: check.ApplicableRanges(), CheckedFiles: check.CheckedFiles(), CheckedRanges: check.CheckedRanges(), Matches: check.MatchCount()}
	}
	observations := make([]deterministicObservationRecord, len(set.deterministicObservations))
	for index, observation := range set.deterministicObservations {
		observations[index] = deterministicObservationRecord{Identity: observation.Identity(), SourceIdentity: observation.SourceIdentity(), Fingerprint: observation.Fingerprint(), AnalysisResultIdentity: observation.AnalysisResultIdentity(), CheckIdentity: observation.CheckIdentity(), Title: observation.Title(), Message: observation.Message(), Severity: observation.Severity().String(), Path: observation.Path(), StartLine: observation.StartLine(), EndLine: observation.EndLine(), EvidenceIDs: observation.EvidenceIDs()}
	}
	return setRecordV6{Contract: "open-trestle/review-diagnostic-set", SchemaVersion: 6, Identity: set.identity, TenantID: set.scope.TenantID(), RepositoryID: set.scope.RepositoryID(), ReviewRunID: set.scope.ReviewRunID(), SnapshotIdentity: set.snapshotIdentity, HeadRevision: set.headRevision, AnalysisResultIdentity: set.analysisResultIdentity, Checks: checks, Observations: observations}
}
func deterministicObservationLess(a, b DeterministicObservation) bool {
	if a.Path() != b.Path() {
		return a.Path() < b.Path()
	}
	if a.StartLine() != b.StartLine() {
		return a.StartLine() < b.StartLine()
	}
	if a.EndLine() != b.EndLine() {
		return a.EndLine() < b.EndLine()
	}
	if a.Fingerprint() != b.Fingerprint() {
		return a.Fingerprint() < b.Fingerprint()
	}
	return a.Identity() < b.Identity()
}

func deriveSetIdentity(set Set) string {
	if set.schemaVersion == 7 {
		record := setToRecordV7(set)
		record.Identity = ""
		return hashValue(record)
	}
	if set.schemaVersion == 6 {
		record := setToRecordV6(set)
		record.Identity = ""
		return hashValue(record)
	}
	record := setToRecordV5(set)
	record.Identity = ""
	return hashValue(record)
}

// findingLess orders by path, then head lines before removed base lines of the
// same path, so a set of head findings keeps its historical order.
func findingLess(a, b Finding) bool {
	if a.path != b.path {
		return a.path < b.path
	}
	if a.side != b.side {
		return a.side < b.side
	}
	if a.startLine != b.startLine {
		return a.startLine < b.startLine
	}
	if a.endLine != b.endLine {
		return a.endLine < b.endLine
	}
	return a.fingerprint < b.fingerprint
}
func parseOmissionReason(value string) (OmissionReason, error) {
	for reason := OmissionAuthorization; reason <= OmissionConfigured; reason++ {
		if reason.String() == value {
			return reason, nil
		}
	}
	return 0, ErrInvalidSet
}
func parseSeverity(value string) (Severity, error) {
	for severity := SeverityError; severity <= SeverityHint; severity++ {
		if severity.String() == value {
			return severity, nil
		}
	}
	return 0, ErrInvalidFinding
}
func validText(value string, limit int) bool {
	if len(value) == 0 || len(value) > limit || !utf8.ValidString(value) {
		return false
	}
	for _, candidate := range value {
		if !unicode.IsPrint(candidate) && candidate != '\n' && candidate != '\t' {
			return false
		}
	}
	return true
}
func validPath(value string) bool {
	validShape := len(value) > 0 && len(value) <= maxDiagnosticPathBytes && utf8.ValidString(value)
	validRelative := !path.IsAbs(value) && path.Clean(value) == value && value != "." && value != ".."
	return validShape && validRelative && !strings.HasPrefix(value, "../") && !strings.ContainsRune(value, '\\')
}
func validEvidenceID(value string) bool {
	if len(value) == 0 || len(value) > 128 || !utf8.ValidString(value) {
		return false
	}
	for index, candidate := range value {
		alphaNumeric := candidate >= 'a' && candidate <= 'z' || candidate >= '0' && candidate <= '9'
		separator := candidate == '-' || candidate == '_' || candidate == '.' || candidate == ':'
		if !alphaNumeric && !(separator && index > 0 && index < len(value)-1) {
			return false
		}
	}
	return true
}

func validRevision(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && hex.EncodeToString(decoded) == value && strings.Trim(value, "0") != ""
}
func validDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && strings.Trim(value, "0") != "" && hex.EncodeToString(decoded) == value
}
func hashValue(value any) string {
	encoded, _ := json.Marshal(value)
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}
func writeFormat(state fmt.State, verb rune, plain, syntax string) {
	value := plain
	if verb == 'q' {
		value = fmt.Sprintf("%q", plain)
	} else if verb == 'v' && state.Flag('#') {
		value = syntax
	}
	_, _ = state.Write([]byte(value))
}
