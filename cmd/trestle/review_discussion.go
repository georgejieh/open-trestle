package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/georgejieh/open-trestle/internal/fileauthority"
	"github.com/georgejieh/open-trestle/internal/filelock"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/internal/reviewapp"
	"github.com/georgejieh/open-trestle/localreview"
	"github.com/georgejieh/open-trestle/spending"
)

// A discussion turn asks the checker about one confirmed finding of a saved
// review. The turn rebuilds the review's context for the record's two
// commits with the setup's saved review command, as a review does, and sends
// the checker one verification request with the finding as its only
// candidate and the person's message with the earlier turns. It is
// secret-scanned, routed, budgeted and recorded in the usage ledger as a
// review's checker request is. Each turn is kept beside the review's record,
// in reviews/<record ID>.discussion.json; the record itself never changes.

const (
	reviewDiscussionContract = "open-trestle/review-discussion"
	// maxDiscussionTurnBytes bounds one kept turn as JSON, escaping included,
	// so a turn is refused before it is sent when the file has no room for it.
	maxDiscussionTurnBytes = 32 << 10
	discussionLockName     = ".discussion.lock"
	discussionLockWait     = 2 * time.Second
)

type reviewDiscussionFile struct {
	Contract    string                 `json:"contract"`
	Version     int                    `json:"schema_version"`
	Discussions []reviewapp.Discussion `json:"discussions"`
}

func reviewDiscussionPath(dir, id string) string {
	return filepath.Join(dir, "reviews", id+".discussion.json")
}

// findReviewRecord reads the saved review id of the setup in dir.
func findReviewRecord(dir, id string) (reviewapp.Record, bool) {
	if !reviewRecordName.MatchString(id + ".json") {
		return reviewapp.Record{}, false
	}
	folder := filepath.Join(dir, "reviews")
	if info, err := os.Lstat(folder); err != nil || !fileauthority.PrivateDirectory(folder, info) {
		return reviewapp.Record{}, false
	}
	record, ok := readReviewRecord(filepath.Join(folder, id+".json"))
	if !ok || record.ID != id {
		return reviewapp.Record{}, false
	}
	record.Discussions, _, _ = readReviewDiscussions(dir, id)
	return record, true
}

// readReviewDiscussions returns the discussions kept for the review id and
// the size of their file; none when there is no file.
func readReviewDiscussions(dir, id string) ([]reviewapp.Discussion, int, error) {
	path := reviewDiscussionPath(dir, id)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	content, err := readProtectedFile(path, maxReviewRecordBytes)
	if err != nil {
		return nil, 0, errors.New("the discussion file is not a protected file")
	}
	var file reviewDiscussionFile
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&file) != nil || decoder.Decode(&struct{}{}) != io.EOF || file.Contract != reviewDiscussionContract || file.Version != 1 {
		return nil, 0, errors.New("the discussion file cannot be read")
	}
	return file.Discussions, len(content), nil
}

// appendDiscussionTurn adds turn to the discussion of finding in the review
// id and returns that discussion. Concurrent turns wait for each other's
// write, so none is lost.
func appendDiscussionTurn(ctx context.Context, dir, id, finding string, turn reviewapp.DiscussionTurn) (reviewapp.Discussion, error) {
	lock, err := acquireDiscussionLock(ctx, filepath.Join(dir, "reviews", discussionLockName))
	if err != nil {
		return reviewapp.Discussion{}, err
	}
	defer lock.Close()
	discussions, _, err := readReviewDiscussions(dir, id)
	if err != nil {
		return reviewapp.Discussion{}, err
	}
	index := slices.IndexFunc(discussions, func(discussion reviewapp.Discussion) bool { return discussion.Finding == finding })
	if index < 0 {
		discussions, index = append(discussions, reviewapp.Discussion{Finding: finding}), len(discussions)
	}
	discussions[index].Turns = append(discussions[index].Turns, turn)
	discussions[index].Withdrawn = turn.Verdict == "withdrawn"
	encoded, err := json.Marshal(reviewDiscussionFile{Contract: reviewDiscussionContract, Version: 1, Discussions: discussions})
	if err != nil {
		return reviewapp.Discussion{}, err
	}
	if len(encoded)+1 > maxReviewRecordBytes {
		return reviewapp.Discussion{}, errors.New("the discussion file is full")
	}
	if err := replaceProtectedFileLimit(context.WithoutCancel(ctx), reviewDiscussionPath(dir, id), append(encoded, '\n'), maxReviewRecordBytes); err != nil {
		return reviewapp.Discussion{}, err
	}
	return discussions[index], nil
}

// acquireDiscussionLock takes the reviews folder's discussion lock, waiting
// up to discussionLockWait for another turn's write.
func acquireDiscussionLock(ctx context.Context, path string) (*filelock.Lock, error) {
	deadline := time.Now().Add(discussionLockWait)
	for {
		lock, err := filelock.Acquire(path)
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, filelock.ErrLocked) || time.Now().After(deadline) || ctx.Err() != nil {
			return nil, errors.New("the discussion file is locked by another turn")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// discussionVerdict names a checker verdict for a person.
func discussionVerdict(outcome review.VerificationOutcome) string {
	switch outcome {
	case review.VerificationVerified:
		return "stands"
	case review.VerificationRejected:
		return "withdrawn"
	}
	return "unclear"
}

func discussionOutcome(verdict string) review.VerificationOutcome {
	switch verdict {
	case "stands":
		return review.VerificationVerified
	case "withdrawn":
		return review.VerificationRejected
	}
	return review.VerificationInconclusive
}

// recordedFinding is a saved finding as the checker receives it again.
// Diagnostics keep high and critical as one level, so "high" stays high.
func recordedFinding(finding reviewapp.Finding) review.RecordedFinding {
	severity := review.SeverityLow
	switch finding.Severity {
	case "high":
		severity = review.SeverityHigh
	case "medium":
		severity = review.SeverityMedium
	}
	side := review.LineSideHead
	if finding.Side == "base" {
		side = review.LineSideBase
	}
	return review.RecordedFinding{Title: finding.Title, Claim: finding.Claim, Category: finding.Category, Fix: finding.Fix, Severity: severity, Path: finding.Path, Side: side, StartLine: int(finding.StartLine), EndLine: int(finding.EndLine)}
}

// discussFinding runs one turn of the discussion of request.Finding, a
// confirmed finding of the saved review request.RecordID, with the setup in
// dir for checkout. The lines `trestle discuss` prints on standard error go
// to notices. It blocks until the turn ends.
func discussFinding(ctx context.Context, checkout, dir string, request reviewapp.DiscussionRequest, notices io.Writer) reviewapp.DiscussionResult {
	refuse := func(code int, problem string, next ...string) reviewapp.DiscussionResult {
		return reviewapp.DiscussionResult{Code: code, Problem: problem, Hint: strings.Join(next, "\n")}
	}
	message, err := review.DiscussionMessageText(request.Message)
	if err != nil {
		return refuse(2, err.Error()+". Nothing was sent.")
	}
	repo, problem := reviewSetup(ctx, checkout, dir)
	if problem != nil {
		return refuse(problem.code, problem.text, problem.next...)
	}
	record, ok := findReviewRecord(dir, request.RecordID)
	if !ok {
		return refuse(2, fmt.Sprintf("no saved review %q is in this repository's review history. Nothing was sent.", request.RecordID))
	}
	index := slices.IndexFunc(record.Review.Findings, func(finding reviewapp.Finding) bool { return finding.Identity == request.Finding })
	if index < 0 {
		return refuse(2, fmt.Sprintf("review %s has no finding %q. Nothing was sent.", record.ID, request.Finding))
	}
	finding := record.Review.Findings[index]
	_, size, err := readReviewDiscussions(dir, record.ID)
	if err != nil {
		return refuse(1, fmt.Sprintf("the discussion of review %s cannot be read (%v). Nothing was sent.", record.ID, err))
	}
	if size+maxDiscussionTurnBytes > maxReviewRecordBytes {
		return refuse(3, fmt.Sprintf("the discussion of review %s has no room for another turn. Nothing was sent.", record.ID))
	}
	var earlier []review.DiscussionTurn
	for _, discussion := range record.Discussions {
		if discussion.Finding != finding.Identity {
			continue
		}
		for _, turn := range discussion.Turns {
			earlier = append(earlier, review.DiscussionTurn{Message: turn.Message, Answer: turn.Answer, Outcome: discussionOutcome(turn.Verdict)})
		}
	}
	discussion, err := review.NewDiscussion(message, request.Recheck, earlier)
	if err != nil {
		return refuse(1, fmt.Sprintf("the earlier turns of this finding's discussion cannot be sent (%v). Nothing was sent.", err))
	}
	if missing := missingReviewKeys(repo.setup); len(missing) != 0 {
		return refuse(3, fmt.Sprintf("no API key for %s: it is not set in this shell and no key is saved for it. Nothing was sent.", missing[0]), "trestle keys set "+missing[0])
	}
	options, repository, base, head, err := parseLocalModelReview(latestReviewCommand(repo.template, record.Review.Base, record.Review.Head, latestReviewOptions{format: "json", note: record.Review.Note})[3:])
	if err != nil || options.investigation != "" {
		return refuse(3, "this setup's review cannot discuss a finding: it does not run as a direct review. Nothing was sent.", "trestle doctor")
	}
	fmt.Fprintf(notices, "A turn sends the review's selected source, the finding and your message to %s.\n", repo.setup.destination())
	execution, cancel := context.WithTimeout(ctx, options.timeout)
	defer cancel()
	inputs, status := prepareLocalModelReview(execution, &options, repository, base, head, notices)
	defer inputs.index.close()
	switch status {
	case "":
	case "canceled":
		return refuse(1, "the turn was stopped before it was sent.")
	case "incomplete":
		return refuse(3, fmt.Sprintf("the commits of review %s cannot be read in this checkout. Nothing was sent.", record.ID))
	default:
		return refuse(3, "the setup or the secret scanner refused the turn; the lines above say why. Nothing was sent.", "trestle doctor")
	}
	inputs.spending = newReviewSpending(inputs, options, notices)
	if inputs.spending != nil {
		inputs.spending.worst, inputs.spending.runs = inputs.policy.Budget().MaxCostMicroUSD(), 1
	}
	if inputs.spending.refuse() {
		return refuse(3, "an API key of this setup is at its spending limit. Nothing was sent.", "trestle usage")
	}
	turn, observed, runID := runFindingDiscussion(execution, options, inputs, recordedFinding(finding), discussion)
	inputs.spending.recordCost(runID, observed, observed.UpperBoundMicroUSD, observed.AllKnown)
	switch turn.Status {
	case localreview.DiscussionAnswered:
	case localreview.DiscussionUnavailable:
		return refuse(3, "the finding's lines are not in the source the review selects for its commits now, for example after the setup's models or the repository index changed, so the checker cannot check it. Nothing was sent.")
	case localreview.DiscussionCanceled:
		return refuse(1, "the turn was stopped; a request already sent is still counted.")
	case localreview.DiscussionRefused:
		return refuse(3, "the checker request was refused"+discussionDetail(turn.Detail)+".", "trestle doctor")
	default:
		return refuse(1, "the checker request failed"+discussionDetail(turn.Detail)+".")
	}
	kept := reviewapp.DiscussionTurn{At: spendingNow().UTC().Truncate(time.Second), Message: message, Recheck: request.Recheck, Answer: appText(turn.Answer), Verdict: discussionVerdict(turn.Outcome), CostMicroUSD: observed.UpperBoundMicroUSD, CostKnown: observed.AllKnown}
	result := reviewapp.DiscussionResult{Turn: &kept}
	if saved, err := appendDiscussionTurn(ctx, dir, record.ID, finding.Identity, kept); err != nil {
		fmt.Fprintf(notices, "The turn could not be kept in this repository's review history (%v).\n", err)
	} else {
		result.Discussion = &saved
	}
	return result
}

// discussionDetail says why a turn was refused or failed, when it is known.
func discussionDetail(detail string) string {
	switch detail {
	case localreview.FailureDetailRouteContextInsufficient:
		return ": the request does not fit the checker model's context window"
	case localreview.FailureDetailModelOutputInvalid:
		return ": the checker's answer was not a valid reply"
	case "":
		return ""
	}
	return " (" + detail + ")"
}

// runFindingDiscussion runs one discussion turn's session under execution,
// as runLocalModelReviewMember runs a review's, and returns the turn, the
// requests it sent and its run ID for the usage ledger.
func runFindingDiscussion(execution context.Context, options localModelReviewOptions, inputs localModelReviewInputs, finding review.RecordedFinding, discussion review.Discussion) (localreview.DiscussionResult, localreview.SpendObservation, string) {
	unstarted := func(status string) (localreview.DiscussionResult, localreview.SpendObservation, string) {
		switch status {
		case "canceled":
			return localreview.DiscussionResult{Status: localreview.DiscussionCanceled}, localreview.SpendObservation{}, ""
		case "refused":
			return localreview.DiscussionResult{Status: localreview.DiscussionRefused}, localreview.SpendObservation{}, ""
		}
		return localreview.DiscussionResult{Status: localreview.DiscussionFailed}, localreview.SpendObservation{}, ""
	}
	sessionOptions, closeScan, status := memberSessionOptions(execution, options, inputs)
	if status != "" {
		return unstarted(status)
	}
	session, closeSession, scope, prepared, status := prepareMemberSession(execution, options, inputs, sessionOptions, closeScan, func(o localreview.SessionOptions) (*localreview.Session, error) {
		return localreview.NewDiscussionSession(o, finding, discussion)
	})
	if status != "" {
		return unstarted(status)
	}
	turn, err := session.Discuss(execution, prepared)
	if closeErr := closeSession(); err != nil || closeErr != nil {
		turn = localreview.DiscussionResult{Status: localreview.DiscussionFailed}
	}
	return turn, session.SpendObservation(), scope.ReviewRunID()
}

// serviceDiscussion runs one discussion turn for the terminal app and the
// local web UI: the same path as `trestle discuss`, with the same setup
// checks, spending limits and history. It blocks until the turn ends, since a
// turn sends one request and has no stages worth reporting; the lines
// `trestle discuss` prints on standard error come back as notices.
func serviceDiscussion(ctx context.Context, checkout string, request reviewapp.DiscussionRequest) reviewapp.DiscussionResult {
	var notices bytes.Buffer
	result := discussFinding(ctx, checkout, discoverSetupDirectory(ctx, checkout), request, &notices)
	for _, line := range strings.Split(notices.String(), "\n") {
		if line = strings.TrimSpace(terminalText(line, 2000)); line != "" {
			result.Notices = append(result.Notices, line)
		}
	}
	return result
}

func writeDiscussUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: trestle discuss [--review RECORD_ID] --finding RANK [--recheck] [--directory PATH] MESSAGE")
	fmt.Fprintln(w, "       ask the checker about a confirmed finding of a saved review (default: the newest), or give it context and ask it to check the finding again (--recheck)")
	fmt.Fprintln(w, "       MESSAGE is at most 2 KiB; it is unverified context and never evidence, and it is secret-scanned before it is sent")
}

// runDiscuss is `trestle discuss`: one turn of a finding's discussion. It
// prints the checker's answer, its verdict and the turn's cost.
func runDiscuss(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var recordID, directory string
	var rank int
	var recheck bool
	flags := flag.NewFlagSet("trestle discuss", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&recordID, "review", "", "review")
	flags.IntVar(&rank, "finding", 0, "finding")
	flags.BoolVar(&recheck, "recheck", false, "recheck")
	flags.StringVar(&directory, "directory", "", "directory")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeDiscussUsage(stdout)
			return 0
		}
		fmt.Fprintln(stderr, "trestle discuss: "+err.Error())
		writeDiscussUsage(stderr)
		return 2
	}
	if rank < 1 || flags.NArg() != 1 {
		fmt.Fprintln(stderr, "trestle discuss: give --finding RANK and one message.")
		writeDiscussUsage(stderr)
		return 2
	}
	checkout, err := findRepositoryCheckout(ctx)
	if err != nil {
		return commandFail(stderr, 2, "discuss", "this folder is not inside a Git checkout, or git is not installed. Nothing was sent.", "cd REPOSITORY && trestle discuss ...")
	}
	dir := discoverSetupDirectory(ctx, checkout)
	if directory != "" {
		if dir, err = initValidateDirectory(directory); err != nil {
			fmt.Fprintln(stderr, "trestle discuss: --directory: "+err.Error())
			return 2
		}
	}
	if _, problem := reviewSetup(ctx, checkout, dir); problem != nil {
		return commandFail(stderr, problem.code, "discuss", problem.text, problem.next...)
	}
	if recordID == "" {
		history := readReviewHistory(dir)
		if len(history) == 0 {
			return commandFail(stderr, 3, "discuss", "this repository has no saved review yet. Nothing was sent.", "trestle review")
		}
		recordID = history[0].ID
	}
	record, ok := findReviewRecord(dir, recordID)
	if !ok {
		return commandFail(stderr, 2, "discuss", fmt.Sprintf("no saved review %q is in this repository's review history; leave out --review for the newest one. Nothing was sent.", recordID))
	}
	index := slices.IndexFunc(record.Review.Findings, func(finding reviewapp.Finding) bool { return finding.Rank == rank })
	if index < 0 {
		return commandFail(stderr, 2, "discuss", fmt.Sprintf("review %s has no finding %d; it has %d. Nothing was sent.", record.ID, rank, len(record.Review.Findings)))
	}
	finding := record.Review.Findings[index]
	fmt.Fprintf(stderr, "Finding %d of review %s: %s\n", rank, record.ID, terminalText(finding.Title, 200))
	result := discussFinding(ctx, checkout, dir, reviewapp.DiscussionRequest{RecordID: record.ID, Finding: finding.Identity, Message: flags.Arg(0), Recheck: recheck}, stderr)
	if result.Turn == nil {
		var next []string
		if result.Hint != "" {
			next = strings.Split(result.Hint, "\n")
		}
		return commandFail(stderr, result.Code, "discuss", result.Problem, next...)
	}
	fmt.Fprintf(stdout, "%s\n\n%s\n%s\n", result.Turn.Answer, discussionVerdictLine(result.Turn.Verdict), discussionCostLine(*result.Turn))
	return 0
}

func discussionVerdictLine(verdict string) string {
	switch verdict {
	case "stands":
		return "Verdict: the finding stands. The checker still confirms it from the source."
	case "withdrawn":
		return "Verdict: withdrawn. The checker no longer confirms the finding; the review's status and exit code stay as they were."
	}
	return "Verdict: unclear. The checker could not tell from the source whether the finding holds."
}

func discussionCostLine(turn reviewapp.DiscussionTurn) string {
	if turn.CostKnown {
		return "Cost: " + spending.FormatUSD(turn.CostMicroUSD) + "."
	}
	return "Cost: unknown; the provider did not report the usage, so up to " + spending.FormatUSD(turn.CostMicroUSD) + " is counted."
}
