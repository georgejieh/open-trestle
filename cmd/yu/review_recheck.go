package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/georgejieh/da-yu/diagnostics"
	"github.com/georgejieh/da-yu/internal/findingtrack"
	"github.com/georgejieh/da-yu/internal/gateway"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/internal/reviewapp"
	"github.com/georgejieh/da-yu/localreview"
	"github.com/georgejieh/da-yu/spending"
)

// A review since your last review of a branch that finished asks the checker
// once more about the carried open findings whose lines the commits since
// changed or deleted: one ordinary verification request, in a session of its
// own, with up to review.MaxRecordedCandidates of them as its candidates,
// highest severity first, then by key. It is secret-scanned, routed, budgeted
// and recorded in the usage ledger as a review's checker request is, under a
// run ID of its own, and its checker is independent of every model the review
// history records as a finder of any of them. A finding the checker confirms
// is open at its new lines; one it does not find is no longer found
// (findingtrack.StateFixed) and does not count; every other stays not
// rechecked. A recheck that does not happen never fails the review: the
// result says in one line why.

// recheckRunner sends the recheck of findings, whose models are finders, and
// returns how it ended and the requests it sent.
type recheckRunner func(findings []review.RecordedFinding, finders []gateway.RecordedRoute) (localreview.RecheckResult, localreview.SpendObservation)

// The details of a recheck refused before anything was sent: a key at its
// spending limit or whose limit cannot be read, or the ChatGPT plan at its
// usage limit.
const (
	recheckDetailSpendingLimit = "spending_limit"
	recheckDetailPlanLimit     = "plan_limit"
)

// newRecheckRunner is the recheck of a review since your last review of the
// branch, run under execution with the review's setup and commits, or nil for
// any other review.
func newRecheckRunner(execution context.Context, options localModelReviewOptions, inputs localModelReviewInputs) recheckRunner {
	if !inputs.sinceLast || options.investigation != "" {
		return nil
	}
	return func(findings []review.RecordedFinding, finders []gateway.RecordedRoute) (localreview.RecheckResult, localreview.SpendObservation) {
		unstarted := func(status, detail string) (localreview.RecheckResult, localreview.SpendObservation) {
			result := localreview.RecheckResult{Status: localreview.DiscussionFailed, Detail: detail}
			switch status {
			case "canceled":
				result.Status = localreview.DiscussionCanceled
			case "refused":
				result.Status = localreview.DiscussionRefused
			}
			return result, localreview.SpendObservation{}
		}
		// The review has already said what its spending check found, so the
		// recheck refuses without a line of its own.
		if inputs.spending.limitReached() {
			return unstarted("refused", recheckDetailSpendingLimit)
		}
		if inputs.chatGPT.refuse(execution) {
			return unstarted("refused", recheckDetailPlanLimit)
		}
		sessionOptions, closeScan, status := memberSessionOptions(execution, options, inputs)
		if status != "" {
			return unstarted(status, "")
		}
		// Only a review run reads the repository's checks.
		sessionOptions.CheckRuns, sessionOptions.ModelCheckFrameworks = nil, nil
		session, closeSession, scope, prepared, status := prepareMemberSession(execution, options, inputs, sessionOptions, closeScan, func(o localreview.SessionOptions) (*localreview.Session, error) {
			return localreview.NewRecheckSession(o, findings, finders)
		})
		if status != "" {
			return unstarted(status, "")
		}
		result, err := session.Recheck(execution, prepared)
		if closeErr := closeSession(); err != nil || closeErr != nil {
			result = localreview.RecheckResult{Status: localreview.DiscussionFailed}
		}
		observed := session.SpendObservation()
		inputs.spending.recordCost(scope.ReviewRunID(), observed, observed.UpperBoundMicroUSD, observed.AllKnown)
		inputs.chatGPT.finish(execution)
		return result, observed
	}
}

// recheckCandidate is a carried finding the checker can look at again: its
// key and severity, the finding as the checker receives it, and the routes
// whose models reported it.
type recheckCandidate struct {
	key, severity string
	finding       review.RecordedFinding
	finders       []reviewapp.Route
}

// recheck asks the checker, through run, about the carried open findings
// whose lines the commits since changed or deleted, records its verdicts
// (see findingtrack.Recheck) and keeps the line that says what came of it.
// Nothing is asked without run or when no finding is due.
func (t *findingTracker) recheck(run recheckRunner) {
	if t.since == nil || run == nil {
		return
	}
	history := readReviewHistory(t.setup)
	due := 0
	var candidates []recheckCandidate
	for _, value := range t.carried {
		if value.Status != findingtrack.NotRechecked || value.State != findingtrack.StateOpen {
			continue
		}
		due++
		if candidate, ok := t.recheckCandidate(value, history); ok {
			candidates = append(candidates, candidate)
		}
	}
	if due == 0 {
		return
	}
	if len(candidates) == 0 {
		t.recheckLine = fmt.Sprintf("The recheck of %d earlier finding%s whose lines changed did not happen: Da Yu could not follow their lines to the new code, or the review history no longer says which models found them. They count as not rechecked.", due, initPlural(due))
		return
	}
	slices.SortFunc(candidates, func(a, b recheckCandidate) int {
		return cmp.Or(cmp.Compare(diagnostics.ReviewSeverity(b.severity).Rank(), diagnostics.ReviewSeverity(a.severity).Rank()), cmp.Compare(a.key, b.key))
	})
	sent := candidates[:min(len(candidates), review.MaxRecordedCandidates)]
	findings := make([]review.RecordedFinding, len(sent))
	var routes []reviewapp.Route
	for index, candidate := range sent {
		findings[index] = candidate.finding
		for _, route := range candidate.finders {
			if !slices.Contains(routes, route) {
				routes = append(routes, route)
			}
		}
	}
	result, observed := run(findings, recordedFinders(reviewapp.Finding{Finders: routes}))
	if result.Status != localreview.DiscussionAnswered {
		t.recheckLine = fmt.Sprintf("The recheck of %d earlier finding%s whose lines changed did not happen: %s. They count as not rechecked.%s", len(sent), initPlural(len(sent)), recheckReason(result), recheckCost(observed))
		return
	}
	verdicts := map[string]bool{}
	confirmed, rejected := 0, 0
	for index, outcome := range result.Outcomes {
		if index < 0 || index >= len(sent) {
			continue
		}
		switch outcome {
		case review.VerificationVerified:
			verdicts[sent[index].key] = true
			confirmed++
		case review.VerificationRejected:
			verdicts[sent[index].key] = false
			rejected++
		}
	}
	findingtrack.Recheck(t.updated, t.carried, verdicts)
	of := ""
	if len(sent) < due {
		of = fmt.Sprintf(" of %d", due)
	}
	t.recheckLine = fmt.Sprintf("Rechecked %d%s earlier finding%s whose lines changed: %d still open, %d no longer found, %d not rechecked.", len(sent), of, initPlural(max(len(sent), due)), confirmed, rejected, due-confirmed-rejected)
	if len(candidates) > len(sent) {
		t.recheckLine += fmt.Sprintf(" At most %d are rechecked in one review.", review.MaxRecordedCandidates)
	}
	t.recheckLine += recheckCost(observed)
}

// recheckCandidate is a carried finding as the checker can look at it again,
// or false. One the commits since moved to new lines is sent at those lines of
// the head. One whose lines they deleted is sent at its removed lines when it
// was last seen at the base of this review, as the base's lines, and is not
// sent otherwise. The finding's text, and every route whose model reported
// it, come from the review history; one whose first review is no longer
// there, or any of whose reports does not record its finders, is not sent.
func (t *findingTracker) recheckCandidate(value findingtrack.Carried, history []reviewapp.Record) (recheckCandidate, bool) {
	side := review.LineSideHead
	switch {
	case value.Gone && value.LastSeen.Commit == t.since.entry.Head:
		side = review.LineSideBase
	case value.Gone || value.LastSeen.Commit != t.head:
		return recheckCandidate{}, false
	}
	var reported *reviewapp.Finding
	var finders []reviewapp.Route
	first := false
	for _, record := range history {
		first = first || record.ID == value.FirstSeen.Record
		for _, finding := range record.Review.Findings {
			if finding.Key != value.Key {
				continue
			}
			if len(finding.Finders) == 0 {
				return recheckCandidate{}, false
			}
			if reported == nil {
				newest := finding
				reported = &newest
			}
			for _, route := range finding.Finders {
				if !slices.Contains(finders, route) {
					finders = append(finders, route)
				}
			}
		}
	}
	if reported == nil || !first || len(recordedFinders(reviewapp.Finding{Finders: finders})) == 0 {
		return recheckCandidate{}, false
	}
	finding := recordedFinding(*reported)
	finding.Path, finding.Side, finding.StartLine, finding.EndLine, finding.Evidence = value.Path, side, int(value.StartLine), int(value.EndLine), nil
	return recheckCandidate{key: value.Key, severity: value.Severity, finding: finding, finders: finders}, true
}

// recheckReason says why a recheck did not happen.
func recheckReason(result localreview.RecheckResult) string {
	switch {
	case result.Detail == recheckDetailSpendingLimit:
		return "an API key of this setup is at its spending limit, or its limit could not be read"
	case result.Detail == recheckDetailPlanLimit:
		return "the ChatGPT plan's usage limit is reached, or its pause could not be read"
	case result.Status == localreview.DiscussionUnavailable:
		return "the review's source does not hold their lines"
	case result.Status == localreview.DiscussionCanceled:
		return "it was stopped"
	case result.Status == localreview.DiscussionRefused:
		return "the checker request was refused" + discussionDetail(result.Detail)
	}
	return "the checker request failed" + discussionDetail(result.Detail)
}

// recheckCost says what the recheck's requests cost, or is empty when it sent
// none through a key.
func recheckCost(observed localreview.SpendObservation) string {
	switch {
	case observed.RequestsSent == 0:
		return ""
	case observed.AllKnown:
		return " The recheck cost " + spending.FormatUSD(observed.UpperBoundMicroUSD) + "."
	}
	return " The recheck's cost is unknown; up to " + spending.FormatUSD(observed.UpperBoundMicroUSD) + " is counted."
}
