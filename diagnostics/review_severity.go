package diagnostics

// ReviewSeverity is the review's own level of a verified finding. Severity is
// the editor-facing scale derived from it, on which high and critical are
// both SeverityError.
type ReviewSeverity string

const (
	ReviewSeverityLow      ReviewSeverity = "low"
	ReviewSeverityMedium   ReviewSeverity = "medium"
	ReviewSeverityHigh     ReviewSeverity = "high"
	ReviewSeverityCritical ReviewSeverity = "critical"
)

// ParseReviewSeverity reads one of the four level names.
func ParseReviewSeverity(value string) (ReviewSeverity, bool) {
	level := ReviewSeverity(value)
	return level, level.Severity() != 0
}

// Severity is the diagnostic severity a producer gives a level: error for
// high and critical, warning for medium and information for low. It is 0 for
// any other value.
func (s ReviewSeverity) Severity() Severity {
	switch s {
	case ReviewSeverityCritical, ReviewSeverityHigh:
		return SeverityError
	case ReviewSeverityMedium:
		return SeverityWarning
	case ReviewSeverityLow:
		return SeverityInformation
	}
	return 0
}

// Allows reports whether a finding at this level may carry the diagnostic
// severity: the level's own severity, or hint for low.
func (s ReviewSeverity) Allows(severity Severity) bool {
	return severity != 0 && (s.Severity() == severity || s == ReviewSeverityLow && severity == SeverityHint)
}

// Rank orders the levels from 1 for low to 4 for critical, and is 0 for any
// other value.
func (s ReviewSeverity) Rank() int {
	switch s {
	case ReviewSeverityCritical:
		return 4
	case ReviewSeverityHigh:
		return 3
	case ReviewSeverityMedium:
		return 2
	case ReviewSeverityLow:
		return 1
	}
	return 0
}

// ReviewSeverityOf is the level shown for a finding recorded without one:
// high for error, medium for warning, and low for information and hint.
func ReviewSeverityOf(severity Severity) ReviewSeverity {
	switch severity {
	case SeverityError:
		return ReviewSeverityHigh
	case SeverityWarning:
		return ReviewSeverityMedium
	case SeverityInformation, SeverityHint:
		return ReviewSeverityLow
	}
	return ""
}

// WithReviewSeverity returns the finding with the review's own level
// recorded, under a new identity. The level must allow the finding's
// diagnostic severity (Allows), so a hint stays a hint at low. A verified set
// of such findings is version 9.
func (f Finding) WithReviewSeverity(level ReviewSeverity) (Finding, error) {
	if f.Validate() != nil || f.reviewSeverity != "" || level == "" {
		return Finding{}, ErrInvalidFinding
	}
	return newFinding(f.sourceIdentity, f.fingerprint, f.title, f.message, f.severity, level, f.path, f.side, f.startLine, f.endLine, f.headLine, f.evidenceIDs)
}

// ReviewSeverity returns the recorded level, or for a finding recorded
// without one the level its severity derives (ReviewSeverityOf).
func (f Finding) ReviewSeverity() ReviewSeverity {
	if f.reviewSeverity != "" {
		return f.reviewSeverity
	}
	return ReviewSeverityOf(f.severity)
}

// RecordsReviewSeverity reports a finding that records the review's own
// level.
func (f Finding) RecordsReviewSeverity() bool { return f.reviewSeverity != "" }
