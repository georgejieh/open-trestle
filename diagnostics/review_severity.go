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
	return newFinding(f.sourceIdentity, f.fingerprint, f.title, f.message, f.severity, level, "", f.path, f.side, f.startLine, f.endLine, f.headLine, f.evidenceIDs)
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

// SeverityBound names the host rule that lowered a finding's review severity
// below the checker's. The host then reports the bound's ceiling.
type SeverityBound string

const (
	// SeverityBoundNoImpactPath: the checker showed no path to impact.
	SeverityBoundNoImpactPath SeverityBound = "no_impact_path"
	// SeverityBoundTestFiles: the finding is in a test file.
	SeverityBoundTestFiles SeverityBound = "test_files"
	// SeverityBoundDocumentationFiles: the finding is in a documentation file.
	SeverityBoundDocumentationFiles SeverityBound = "documentation_files"
	// SeverityBoundGeneratedFiles: the finding is in a generated or vendored
	// file.
	SeverityBoundGeneratedFiles SeverityBound = "generated_or_vendored_files"
)

// Ceiling is the highest level the bound allows: medium without a path to
// impact or in a test file, low in a documentation, generated or vendored
// file, and "" for any other value.
func (b SeverityBound) Ceiling() ReviewSeverity {
	switch b {
	case SeverityBoundNoImpactPath, SeverityBoundTestFiles:
		return ReviewSeverityMedium
	case SeverityBoundDocumentationFiles, SeverityBoundGeneratedFiles:
		return ReviewSeverityLow
	}
	return ""
}

var severityBoundText = map[SeverityBound]string{
	SeverityBoundNoImpactPath:       "the checker showed no path to impact",
	SeverityBoundTestFiles:          "the finding is in a test file",
	SeverityBoundDocumentationFiles: "the finding is in a documentation file",
	SeverityBoundGeneratedFiles:     "the finding is in a generated or vendored file",
}

// SeverityNoteText words a level a bound lowered, such as "the host lowered
// the level from high to medium: the finding is in a test file".
func SeverityNoteText(from ReviewSeverity, bound SeverityBound) string {
	return "the host lowered the level from " + string(from) + " to " + string(bound.Ceiling()) + ": " + severityBoundText[bound]
}

// WithSeverityBound returns the finding, which records the checker's review
// severity, reported at the bound's ceiling under a new identity. The
// ceiling must be below the checker's level.
func (f Finding) WithSeverityBound(bound SeverityBound) (Finding, error) {
	if f.Validate() != nil || f.severityBound != "" || bound == "" {
		return Finding{}, ErrInvalidFinding
	}
	return newFinding(f.sourceIdentity, f.fingerprint, f.title, f.message, f.severity, f.reviewSeverity, bound, f.path, f.side, f.startLine, f.endLine, f.headLine, f.evidenceIDs)
}

// SeverityBound returns the bound that lowered the checker's level, or "".
func (f Finding) SeverityBound() SeverityBound { return f.severityBound }

// SeverityBounds maps the source identity of each finding a bound lowered to
// that bound.
func (s Set) SeverityBounds() map[string]SeverityBound {
	bounds := map[string]SeverityBound{}
	for _, finding := range s.findings {
		if finding.severityBound != "" {
			bounds[finding.sourceIdentity] = finding.severityBound
		}
	}
	return bounds
}

// ReportedReviewSeverity is the level the host reports: the bound's ceiling
// when a bound lowered the checker's level, otherwise ReviewSeverity.
func (f Finding) ReportedReviewSeverity() ReviewSeverity {
	if f.severityBound != "" {
		return f.severityBound.Ceiling()
	}
	return f.ReviewSeverity()
}

// ReportedSeverity is the diagnostic severity of the reported level, which
// is Severity unless a bound lowered the level.
func (f Finding) ReportedSeverity() Severity {
	if f.severityBound != "" {
		return f.severityBound.Ceiling().Severity()
	}
	return f.severity
}

// SeverityNote words the bound that lowered the checker's level
// (SeverityNoteText), or is "" when the checker's level stands.
func (f Finding) SeverityNote() string {
	if f.severityBound == "" {
		return ""
	}
	return SeverityNoteText(f.reviewSeverity, f.severityBound)
}
