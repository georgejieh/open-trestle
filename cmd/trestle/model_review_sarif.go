package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/georgejieh/open-trestle/diagnostics"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/localreview"
)

const (
	modelReviewRulePrefix        = "open-trestle/"
	modelReviewUncategorizedRule = modelReviewRulePrefix + "uncategorized"
)

// buildModelReviewSARIF projects a terminal local model-review result into SARIF
// 2.1.0 using the shared SARIF types. Only independently verified findings become
// results. Refused, incomplete, canceled and failed runs produce a valid log with
// zero results, executionSuccessful=false and a notification, so an empty result
// list is never the only signal. Output order is sorted and byte-deterministic.
//
// The fix guidance is carried as the trestleFixGuidance property, not as a SARIF
// fixes[] entry: the SARIF schema requires every fix to hold artifactChanges, and
// this guidance is unverified prose that proposes no machine-applicable change.
func buildModelReviewSARIF(report localreview.Report) (sarifLog, error) {
	return buildModelReviewSARIFWithContributors(report, nil, nil)
}

// buildModelReviewSARIFWithContributors is buildModelReviewSARIF for a merged
// review set: contributors maps a finding identity to the members whose
// duplicate verified findings it represents (the trestleContributors property).
// keys maps a finding identity to its tracked finding key, which its result
// carries as a partial fingerprint. A finding the report lists as ignored
// carries an external suppression with your reason.
func buildModelReviewSARIFWithContributors(report localreview.Report, contributors map[string][]string, keys map[string]string) (sarifLog, error) {
	rules := map[string]sarifRule{}
	results := make([]sarifResult, 0, len(report.Findings))
	// order keeps each placed result's rank, for the rank ordering below.
	order := make([]int, 0, len(report.Findings))
	var unplaced []sarifNotification
	// A merged group is one result: its representative, in the group's
	// category, with the other members as related locations.
	groups := map[string]localreview.MergedFinding{}
	for _, group := range report.Ranked {
		groups[group.Finding.Identity] = group
	}
	ignored := report.IgnoredReasons()
	byIdentity := make(map[string]localreview.ReportFinding, len(report.Findings))
	for _, finding := range report.Findings {
		byIdentity[finding.Identity] = finding
	}
	for _, finding := range report.Findings {
		if finding.DuplicateOf != "" {
			continue
		}
		group, merged := groups[finding.Identity]
		if merged {
			finding.Category, finding.Severity, finding.ReviewSeverity, finding.SeverityNote = group.Finding.Category, group.Finding.Severity, group.Finding.ReviewSeverity, group.Finding.SeverityNote
		}
		level, err := diagnosticSARIFLevel(finding.Severity)
		if err != nil {
			return sarifLog{}, err
		}
		ruleID := modelReviewRuleID(finding.Category)
		description := "Independently verified finding"
		if finding.Category != "" {
			description = "Independently verified " + finding.Category + " finding"
		}
		properties := sarifResultProperties{
			EvidenceIDs: finding.EvidenceIDs, Category: finding.Category, Severity: finding.Severity.String(), ReviewSeverity: string(finding.Level()),
			VerifierIndependence: report.Independence, SeverityNote: finding.SeverityNote,
		}
		if finding.Fix != "" {
			properties.FixGuidance, properties.FixAuthority = finding.Fix, localreview.FixAuthority
		}
		if labels := contributors[finding.Identity]; len(labels) > 0 {
			properties.Contributors = append([]string(nil), labels...)
		}
		properties.Rank, properties.PreExisting, properties.UnprovenOrigin = finding.Rank, finding.PreExisting, finding.UnprovenOrigin
		partial := map[string]string{
			// Bound to the reviewed snapshot: identifies this finding in this run.
			"openTrestleFindingFingerprint/v1": finding.Fingerprint,
			// Independent of the snapshot and line numbers, so an unchanged claim at
			// an unchanged path keeps one identity across pushes. Model wording can
			// vary between runs, so cross-run deduplication is best effort.
			"openTrestleContentHash/v1": modelReviewContentHash(finding),
		}
		// The tracked key, which `trestle review` assigns, survives rewording
		// and moved lines.
		if key := keys[finding.Identity]; key != "" {
			partial["openTrestleFindingKey/v1"] = key
		}
		result, notification := placeVerifiedFinding(finding.Path, finding.Side, finding.StartLine, finding.EndLine, finding.HeadLine, finding.Title+": "+finding.Claim, sarifResult{
			RuleID: ruleID, Level: level,
			Fingerprints:        map[string]string{"openTrestleVerifiedFindingId/v1": finding.Identity},
			PartialFingerprints: partial,
			Properties:          properties,
		})
		if notification != nil {
			unplaced = append(unplaced, *notification)
			continue
		}
		if reason, ok := ignored[finding.Identity]; ok {
			result.Suppressions = []sarifSuppression{{Kind: "external", Justification: reason}}
		}
		if merged {
			result.RelatedLocations, result.Properties.MergedRuleIDs = mergedMembers(group, byIdentity, ruleID)
		}
		rules[ruleID] = sarifRule{ID: ruleID, ShortDescription: sarifMessage{Text: description}, DefaultConfiguration: sarifConfiguration{Level: "warning"}}
		results = append(results, *result)
		order = append(order, finding.Rank)
	}
	// Results are in rank order; equal ranks keep the location order.
	indices := make([]int, len(results))
	for index := range indices {
		indices[index] = index
	}
	sort.SliceStable(indices, func(i, j int) bool {
		if x, y := order[indices[i]], order[indices[j]]; x != y {
			return x < y
		}
		a, b := results[indices[i]], results[indices[j]]
		ap, bp := a.Locations[0].PhysicalLocation, b.Locations[0].PhysicalLocation
		switch {
		case ap.ArtifactLocation.URI != bp.ArtifactLocation.URI:
			return ap.ArtifactLocation.URI < bp.ArtifactLocation.URI
		case ap.Region.StartLine != bp.Region.StartLine:
			return ap.Region.StartLine < bp.Region.StartLine
		case ap.Region.EndLine != bp.Region.EndLine:
			return ap.Region.EndLine < bp.Region.EndLine
		case a.RuleID != b.RuleID:
			return a.RuleID < b.RuleID
		}
		return a.Fingerprints["openTrestleVerifiedFindingId/v1"] < b.Fingerprints["openTrestleVerifiedFindingId/v1"]
	})
	ordered := make([]sarifResult, 0, len(results))
	for _, index := range indices {
		ordered = append(ordered, results[index])
	}
	results = ordered
	ruleList := make([]sarifRule, 0, len(rules))
	for _, rule := range rules {
		ruleList = append(ruleList, rule)
	}
	sort.Slice(ruleList, func(i, j int) bool { return ruleList[i].ID < ruleList[j].ID })

	outcome := review.OutcomeInconclusive
	if report.Status == "findings" && len(results) != 0 {
		outcome = review.OutcomeVerified
	}
	clearance := false
	properties := sarifRunProperties{
		Status: outcome, Reason: "model review " + report.Status + "; SARIF status is advisory; no approval asserted",
		Revision: report.HeadRevision, DiagnosticSetID: report.DiagnosticSet,
		ModelReviewStatus: report.Status, CIDisposition: report.CIDisposition, RunStatus: report.RunStatus,
		Failure: report.Failure, VerifierIndependence: report.Independence,
		Limitations: append([]string{}, report.Limitations...), ComprehensiveClearance: &clearance,
	}
	sort.Strings(properties.Limitations)
	if report.HasVerifiedSet {
		properties.CandidateCount = sarifPointer(report.Candidates)
		properties.VerifiedCount = sarifPointer(report.Verified)
		properties.RejectedCount = sarifPointer(report.Rejected)
		properties.InconclusiveCount = sarifPointer(report.Inconclusive)
	}
	if report.HasSourceCoverage {
		properties.SourceAnalyzedCount = sarifPointer(report.SourceAnalyzed)
		properties.SourceSelectedCount = sarifPointer(report.SourceSelected)
		properties.SourceOmittedCount = sarifPointer(report.SourceOmitted)
		for _, omission := range report.Omissions {
			properties.Omissions = append(properties.Omissions, sarifOmission{Reason: omission.Reason, Count: omission.Count})
		}
		sort.Slice(properties.Omissions, func(i, j int) bool { return properties.Omissions[i].Reason < properties.Omissions[j].Reason })
	}
	if report.InstructionContextOmitted > 0 {
		properties.InstructionContextOmittedCount = sarifPointer(report.InstructionContextOmitted)
	}
	if report.AgentConfigurationSources > 0 {
		properties.AgentConfigurationSourceCount = sarifPointer(report.AgentConfigurationSources)
	}
	if report.InstructionLikeSources > 0 {
		properties.InstructionLikeSourceCount = sarifPointer(report.InstructionLikeSources)
	}
	properties.StyleAdvice = modelReviewStyleAdvice(report.StyleAdvice)
	properties.CheckRegressions = report.CheckRegressions
	log := sarifLog{Schema: sarifSchemaURI, Version: "2.1.0", Runs: []sarifRun{{
		Tool:        sarifTool{Driver: sarifDriver{Name: "Open Trestle", Rules: ruleList}},
		Invocations: []sarifInvocation{withUnplacedFindings(modelReviewInvocation(report, len(results)), unplaced)},
		Results:     results, Properties: properties,
	}}}
	return log, nil
}

func modelReviewRuleID(category string) string {
	if category == "" {
		return modelReviewUncategorizedRule
	}
	return modelReviewRulePrefix + category
}

// mergedMembers describes the findings merged into a group's representative:
// the head regions of the members other than the representative that have one,
// and the rule IDs that any member, the representative included, was reported
// under, other than the result's own. A member on removed base lines with no
// head line beside them has no region, but keeps its rule ID.
func mergedMembers(group localreview.MergedFinding, byIdentity map[string]localreview.ReportFinding, ruleID string) ([]sarifLocation, []string) {
	var related []sarifLocation
	var ruleIDs []string
	for _, contributor := range group.Contributors {
		member, ok := byIdentity[contributor.Identity]
		if !ok {
			continue
		}
		if memberRule := modelReviewRuleID(member.Category); memberRule != ruleID && !slices.Contains(ruleIDs, memberRule) {
			ruleIDs = append(ruleIDs, memberRule)
		}
		if member.DuplicateOf == "" {
			continue
		}
		start, end := member.StartLine, member.EndLine
		if member.Side != diagnostics.LineSideHead {
			start, end = member.HeadLine, member.HeadLine
		}
		if start == 0 {
			continue
		}
		related = append(related, sarifLocation{PhysicalLocation: sarifPhysicalLocation{
			ArtifactLocation: sarifArtifactLocation{URI: sarifArtifactURI(member.Path)},
			Region:           sarifRegion{StartLine: int(start), EndLine: int(end)},
		}})
	}
	return related, ruleIDs
}

// withUnplacedFindings adds the notifications of verified findings that have no
// head region, so a finding is never silently missing from the log.
func withUnplacedFindings(invocation sarifInvocation, unplaced []sarifNotification) sarifInvocation {
	invocation.ToolExecutionNotifications = append(invocation.ToolExecutionNotifications, unplaced...)
	return invocation
}

func modelReviewContentHash(finding localreview.ReportFinding) string {
	values := []string{"open-trestle/model-review-content/v1", finding.Path, finding.Category, finding.Title, finding.Claim}
	if finding.Side != diagnostics.LineSideHead {
		// Removed base lines and head lines with the same text are different
		// findings; head findings keep their historical hash.
		values = append(values, "side=base")
	}
	encoded, _ := json.Marshal(values)
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func modelReviewInvocation(report localreview.Report, findings int) sarifInvocation {
	completed := report.RunStatus == "succeeded"
	invocation := sarifInvocation{ExecutionSuccessful: completed}
	switch {
	case !completed:
		invocation.ToolExecutionNotifications = []sarifNotification{{Level: "error", Message: sarifMessage{Text: modelReviewNotRunMessage(report)}}}
	case report.Status == "no_candidates":
		invocation.ToolExecutionNotifications = []sarifNotification{{Level: "note", Message: sarifMessage{Text: "The review completed and produced no candidate findings. This is not a clearance: the review is bounded, see the run limitations."}}}
	case report.Status == "incomplete":
		invocation.ToolExecutionNotifications = []sarifNotification{{Level: "warning", Message: sarifMessage{Text: "The review completed with coverage gaps (candidate verification was inconclusive, a candidate was rejected, or source was omitted). Treat the absence of results as unknown, not as clear."}}}
	case findings != 0:
		invocation.ToolExecutionNotifications = []sarifNotification{{Level: "note", Message: sarifMessage{Text: "The review completed. The listed findings were independently verified; the review is still bounded and is not a clearance of the rest of the change."}}}
	}
	invocation.ToolExecutionNotifications = append(invocation.ToolExecutionNotifications, checkRegressionNotifications(report.CheckRegressions)...)
	// Style advice has no source location, so it is a note, never a result.
	for _, line := range report.StyleAdvice.Lines() {
		invocation.ToolExecutionNotifications = append(invocation.ToolExecutionNotifications, sarifNotification{Level: "note", Message: sarifMessage{Text: strings.TrimSuffix(line, "\n")}})
	}
	return invocation
}

// checkRegressionNotifications are the error notifications of check
// regressions, which name no source line and so are never results.
func checkRegressionNotifications(regressions *localreview.CheckRegressions) []sarifNotification {
	if regressions == nil {
		return nil
	}
	var notifications []sarifNotification
	for _, test := range regressions.Tests {
		notifications = append(notifications, sarifNotification{Level: "error", Message: sarifMessage{Text: "Check regression (source: repository check, not a model finding): " + test.Check + ": " + test.Test + " passed on base and failed on head."}})
	}
	if regressions.NotListed > 0 {
		notifications = append(notifications, sarifNotification{Level: "error", Message: sarifMessage{Text: fmt.Sprintf("Check regressions: %d more not listed.", regressions.NotListed)}})
	}
	return notifications
}

// modelReviewStyleAdvice projects style advice into the run property, or nil
// when there is none.
func modelReviewStyleAdvice(advice localreview.StyleAdvice) *sarifStyleAdvice {
	if len(advice.Recommendations) == 0 && len(advice.Withheld) == 0 && advice.ConfigurationUnread == 0 && !advice.Unavailable {
		return nil
	}
	value := &sarifStyleAdvice{ConfigurationUnread: advice.ConfigurationUnread, Unavailable: advice.Unavailable}
	for _, recommendation := range advice.Recommendations {
		value.Recommendations = append(value.Recommendations, sarifStyleLanguage{Language: recommendation.Language, ChangedFiles: recommendation.ChangedFiles, Recommendation: recommendation.Recommendation})
	}
	for _, withheld := range advice.Withheld {
		value.Withheld = append(value.Withheld, sarifStyleLanguage{Language: withheld.Language, ChangedFiles: withheld.ChangedFiles})
	}
	return value
}

func modelReviewNotRunMessage(report localreview.Report) string {
	var meaning string
	switch report.Status {
	case "refused":
		meaning = "was refused by policy, configuration or a resource limit"
	case "incomplete":
		meaning = "could not read the selected change (for example a base or head commit is missing from a shallow checkout; fetch it or use fetch-depth: 0)"
	case "canceled":
		meaning = "was canceled or timed out"
	default:
		meaning = "failed before a trustworthy result was read back"
	}
	detail := fmt.Sprintf("status=%s run_status=%s", report.Status, report.RunStatus)
	if report.Failure != "" {
		detail += " failure=" + report.Failure
	}
	return "The model review " + meaning + "; no findings were evaluated and this is not a clean result (" + detail + "). Limitations: " + strings.Join(report.Limitations, ", ") + "."
}

// encodeModelReviewSARIF returns canonical, newline-terminated SARIF bytes;
// keys are the tracked finding keys by finding identity, or nil.
func encodeModelReviewSARIF(result localreview.Result, keys map[string]string) ([]byte, error) {
	report, err := result.Report()
	if err != nil {
		return nil, err
	}
	log, err := buildModelReviewSARIFWithContributors(report, nil, keys)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(log)
	if err != nil {
		return nil, fmt.Errorf("encode model review SARIF: %w", err)
	}
	if len(encoded)+1 > maxDiagnosticSARIFBytes {
		return nil, fmt.Errorf("model review SARIF exceeds %d-byte limit", maxDiagnosticSARIFBytes)
	}
	return append(encoded, '\n'), nil
}
