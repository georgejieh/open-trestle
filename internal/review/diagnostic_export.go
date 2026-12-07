package review

import (
	"context"
	"errors"
	"reflect"

	"github.com/georgejieh/open-trestle/audit"
	"github.com/georgejieh/open-trestle/diagnostics"
)

// MaterializeDiagnosticSetWithDeterministicChecks exports and idempotently
// persists version 5 or 9 diagnostics. When the run's slot already holds a set
// an earlier attempt of the run stored from the same evidence (earlierAttempt),
// that set is kept and returned.
func MaterializeDiagnosticSetWithDeterministicChecks(
	ctx context.Context,
	store diagnostics.Store,
	scope audit.ReviewScope,
	headRevision string,
	receipt IndependentVerificationReceipt,
	set VerifiedFindingSet,
	coverage ContextSourceCoverage,
	checks []diagnostics.DeterministicCheck,
) (diagnostics.Set, bool, error) {
	if ctx == nil {
		return diagnostics.Set{}, false, diagnostics.ErrInvalidStoreContext
	}
	if store == nil || reflect.ValueOf(store).Kind() == reflect.Pointer && reflect.ValueOf(store).IsNil() {
		return diagnostics.Set{}, false, diagnostics.ErrInvalidStore
	}
	exported, err := ExportDiagnosticSetWithDeterministicChecks(scope, headRevision, receipt, set, coverage, checks)
	if err != nil {
		return diagnostics.Set{}, false, err
	}
	created, err := store.PutDiagnosticSet(ctx, exported)
	if errors.Is(err, diagnostics.ErrSetConflict) && exported.SchemaVersion() == 9 {
		if stored, getErr := store.GetDiagnosticSet(ctx, scope); getErr == nil && earlierAttempt(stored, scope, headRevision, receipt, set, coverage, checks) {
			return stored, false, nil
		}
	}
	if err != nil {
		return diagnostics.Set{}, false, err
	}
	return exported, created, nil
}

// earlierAttempt reports a stored set an earlier attempt of the run exported
// from the same evidence: without review severities (version 5 or 8), or with
// other bounds or none, as file rules of another version give.
func earlierAttempt(stored diagnostics.Set, scope audit.ReviewScope, headRevision string, receipt IndependentVerificationReceipt, set VerifiedFindingSet, coverage ContextSourceCoverage, checks []diagnostics.DeterministicCheck) bool {
	unleveled, err := exportDiagnosticSet(scope, headRevision, receipt, set, coverage, checks, unleveledDiagnostics)
	if err == nil && unleveled.Identity() == stored.Identity() {
		return true
	}
	rebound, err := set.WithSeverityBounds(stored.SeverityBounds())
	if err != nil {
		return false
	}
	leveled, err := exportDiagnosticSet(scope, headRevision, receipt, rebound, coverage, checks, boundedDiagnostics)
	return err == nil && leveled.Identity() == stored.Identity()
}

// ExportDiagnosticSetWithDeterministicChecks adds exact content-free checks to
// the verified diagnostics: version 9, whose findings record the review's own
// severity and, where a bound lowered it, the level the host reports
// (VerifiedFinding.ReportedSeverity), or version 5 when there is no verified
// finding.
func ExportDiagnosticSetWithDeterministicChecks(scope audit.ReviewScope, headRevision string, receipt IndependentVerificationReceipt, set VerifiedFindingSet, coverage ContextSourceCoverage, checks []diagnostics.DeterministicCheck) (diagnostics.Set, error) {
	return exportDiagnosticSet(scope, headRevision, receipt, set, coverage, checks, boundedDiagnostics)
}

// diagnosticForm is what an exported finding records beyond its diagnostic
// severity. Only boundedDiagnostics is exported now; an earlier attempt of a
// run may have stored unleveledDiagnostics.
type diagnosticForm int

const (
	// unleveledDiagnostics records nothing more: version 5 or 8.
	unleveledDiagnostics diagnosticForm = iota
	// boundedDiagnostics is version 9: the review severity, and the bound
	// that lowered a level.
	boundedDiagnostics
)

// exportDiagnosticSet exports the set in the given form.
func exportDiagnosticSet(scope audit.ReviewScope, headRevision string, receipt IndependentVerificationReceipt, set VerifiedFindingSet, coverage ContextSourceCoverage, checks []diagnostics.DeterministicCheck, form diagnosticForm) (diagnostics.Set, error) {
	findings, summaries, err := exportDiagnosticFindingsWithOmissions(scope, receipt, set, coverage, form)
	if err != nil {
		return diagnostics.Set{}, err
	}
	return diagnostics.NewSetWithDeterministicChecks(scope, set.SnapshotIdentity(), headRevision, set.Identity(), coverage.VerificationContextIdentity(), uint16(set.CandidateCount()), uint16(set.RejectedCount()), uint16(set.InconclusiveCount()), coverage.AnalyzedCount(), coverage.SelectedCount(), coverage.OmittedCount(), summaries, checks, findings)
}

// exportDiagnosticFindingsWithOmissions exports verified findings and the
// exact aggregate omission reasons of a coverage bound to the same receipt.
func exportDiagnosticFindingsWithOmissions(scope audit.ReviewScope, receipt IndependentVerificationReceipt, set VerifiedFindingSet, coverage ContextSourceCoverage, form diagnosticForm) ([]diagnostics.Finding, []diagnostics.OmissionSummary, error) {
	findings, err := exportDiagnosticFindings(scope, receipt, set, form)
	if err != nil {
		return nil, nil, err
	}
	validCoverage := coverage.Validate() == nil && coverage.VerificationContextIdentity() == receipt.VerificationContextIdentity() && coverage.ReviewScopeIdentity() == scope.Identity() && coverage.SnapshotIdentity() == receipt.SnapshotIdentity() && coverage.CandidateBatchIdentity() == receipt.CandidateBatchIdentity()
	contextSummaries := coverage.OmissionSummaries()
	summaryTotal := uint64(0)
	summaries := make([]diagnostics.OmissionSummary, len(contextSummaries))
	for index, value := range contextSummaries {
		summaryTotal += uint64(value.Count())
		reason, reasonErr := diagnosticOmissionReason(value.Reason())
		if reasonErr != nil {
			return nil, nil, ErrVerifiedFindingBindingMismatch
		}
		summaries[index], err = diagnostics.NewOmissionSummary(reason, value.Count())
		if err != nil {
			return nil, nil, err
		}
	}
	if !validCoverage || summaryTotal != uint64(coverage.OmittedCount()) || (coverage.OmittedCount() == 0) != (len(summaries) == 0) {
		return nil, nil, ErrVerifiedFindingBindingMismatch
	}
	return findings, summaries, nil
}

func diagnosticOmissionReason(value ContextSourceOmissionCategory) (diagnostics.OmissionReason, error) {
	switch value {
	case ContextOmissionAuthorization:
		return diagnostics.OmissionAuthorization, nil
	case ContextOmissionResourceLimit:
		return diagnostics.OmissionResourceLimit, nil
	case ContextOmissionUnsupported:
		return diagnostics.OmissionUnsupported, nil
	case ContextOmissionAnalysisFailure:
		return diagnostics.OmissionAnalysisFailure, nil
	case ContextOmissionDuplicate:
		return diagnostics.OmissionDuplicate, nil
	case ContextOmissionSelectionLimit:
		return diagnostics.OmissionSelectionLimit, nil
	case ContextOmissionConfigured:
		return diagnostics.OmissionConfigured, nil
	default:
		return 0, ErrVerifiedFindingBindingMismatch
	}
}

func exportDiagnosticFindings(scope audit.ReviewScope, receipt IndependentVerificationReceipt, set VerifiedFindingSet, form diagnosticForm) ([]diagnostics.Finding, error) {
	if scope.Validate() != nil || receipt.Validate() != nil || set.Validate() != nil || receipt.ReviewScopeIdentity() != scope.Identity() || set.IndependentReceiptIdentity() != receipt.Identity() || set.SnapshotIdentity() != receipt.SnapshotIdentity() {
		return nil, ErrVerifiedFindingBindingMismatch
	}
	findings := make([]diagnostics.Finding, 0, set.VerifiedCount())
	for _, finding := range set.Findings() {
		sourceRange := finding.SourceRange()
		// A base-side finding keeps its base lines and records its side.
		value, err := diagnostics.NewFinding(finding.Identity(), finding.Fingerprint(), finding.Title(), finding.Claim(), diagnosticSeverity(finding.Severity()), sourceRange.Path(), uint32(sourceRange.StartLine()), uint32(sourceRange.EndLine()), finding.EvidenceIDs())
		if finding.Side() == LineSideBase {
			value, err = diagnostics.NewBaseSideFinding(finding.Identity(), finding.Fingerprint(), finding.Title(), finding.Claim(), diagnosticSeverity(finding.Severity()), sourceRange.Path(), uint32(sourceRange.StartLine()), uint32(sourceRange.EndLine()), uint32(finding.HeadLine()), finding.EvidenceIDs())
		}
		if err == nil && form == boundedDiagnostics {
			value, err = value.WithReviewSeverity(diagnostics.ReviewSeverity(finding.Severity()))
		}
		if _, bound := finding.ReportedSeverity(); err == nil && form == boundedDiagnostics && bound != "" {
			value, err = value.WithSeverityBound(bound)
		}
		if err != nil {
			return nil, err
		}
		findings = append(findings, value)
	}
	return findings, nil
}
func diagnosticSeverity(severity Severity) diagnostics.Severity {
	switch severity {
	case SeverityCritical, SeverityHigh:
		return diagnostics.SeverityError
	case SeverityMedium:
		return diagnostics.SeverityWarning
	default:
		return diagnostics.SeverityInformation
	}
}
