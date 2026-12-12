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

	"github.com/georgejieh/da-yu/internal/fileauthority"
	"github.com/georgejieh/da-yu/internal/filelock"
	"github.com/georgejieh/da-yu/internal/gateway"
	"github.com/georgejieh/da-yu/internal/learning"
	"github.com/georgejieh/da-yu/internal/provider"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/internal/reviewapp"
	"github.com/georgejieh/da-yu/localreview"
	"github.com/georgejieh/da-yu/spending"
)

// A discussion turn asks the checker about one confirmed finding of a saved
// review. The turn rebuilds the review's context for the record's two
// commits with the setup's saved review command, as a review does, narrowed
// to the finding, and sends the checker one verification request with the
// finding as its only candidate and the person's message with the earlier
// turns. It is secret-scanned, routed, budgeted and recorded in the usage
// ledger as a review's checker request is. Each turn is kept beside the
// review's record, in reviews/<record ID>.discussion.json; the record itself
// never changes.
//
// A turn holds the reviews folder's discussion lock from its admission until
// it is kept, so turns run one at a time, the room for a turn that was sent
// is never taken, and pruning never removes the review it is about.

const (
	reviewDiscussionContract = "da-yu/review-discussion"
	discussionAnswerContract = "da-yu/discussion-answer"
	discussionSuffix         = ".discussion.json"
	// maxDiscussionTurnBytes bounds one kept turn as JSON, escaping included,
	// so a turn is refused before it is sent when the file has no room for it.
	maxDiscussionTurnBytes = 32 << 10
	discussionLockName     = ".discussion.lock"
)

// discussionLockWait is how long a turn waits for the one before it, and a
// prune for a turn. Tests shorten it.
var discussionLockWait = 2 * time.Second

// errDiscussionBusy is another turn or prune holding the discussion lock.
var errDiscussionBusy = errors.New("the checker is already answering another message")

type reviewDiscussionFile struct {
	Contract    string                 `json:"contract"`
	Version     int                    `json:"schema_version"`
	Discussions []reviewapp.Discussion `json:"discussions"`
}

func reviewDiscussionPath(dir, id string) string {
	return filepath.Join(dir, "reviews", id+discussionSuffix)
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
// id and returns that discussion. The caller holds the discussion lock.
func appendDiscussionTurn(ctx context.Context, dir, id, finding string, turn reviewapp.DiscussionTurn) (reviewapp.Discussion, error) {
	if _, ok := findReviewRecord(dir, id); !ok {
		return reviewapp.Discussion{}, errors.New("the review is no longer in the history")
	}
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
	if err := fileauthority.ReplaceProtectedFile(context.WithoutCancel(ctx), reviewDiscussionPath(dir, id), append(encoded, '\n'), maxReviewRecordBytes, nil); err != nil {
		return reviewapp.Discussion{}, err
	}
	return discussions[index], nil
}

// acquireDiscussionLock takes the discussion lock of a setup's reviews
// folder, waiting up to discussionLockWait; errDiscussionBusy means another
// turn or prune still holds it.
func acquireDiscussionLock(ctx context.Context, dir string) (*filelock.Lock, error) {
	deadline := time.Now().Add(discussionLockWait)
	for {
		lock, err := filelock.Acquire(filepath.Join(dir, "reviews", discussionLockName))
		if !errors.Is(err, filelock.ErrLocked) {
			return lock, err
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return nil, errDiscussionBusy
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

// recordedFinding is a saved finding as the checker receives it again. Any
// severity other than critical, high or medium, such as "hint", gives low.
func recordedFinding(finding reviewapp.Finding) review.RecordedFinding {
	severity := review.SeverityLow
	switch finding.Severity {
	case "critical":
		severity = review.SeverityCritical
	case "high":
		severity = review.SeverityHigh
	case "medium":
		severity = review.SeverityMedium
	}
	side := review.LineSideHead
	if finding.Side == "base" {
		side = review.LineSideBase
	}
	return review.RecordedFinding{Title: finding.Title, Claim: finding.Claim, Category: finding.Category, Fix: finding.Fix, Severity: severity, Path: finding.Path, Side: side, StartLine: int(finding.StartLine), EndLine: int(finding.EndLine), Evidence: finding.Evidence}
}

// recordedFinders are the routes whose models proposed a saved finding, or
// none when the record does not hold them as valid routes.
func recordedFinders(finding reviewapp.Finding) []gateway.RecordedRoute {
	var finders []gateway.RecordedRoute
	for _, value := range finding.Finders {
		zone, err := provider.ParseProviderZone(value.Zone)
		if err != nil {
			return nil
		}
		route, err := provider.NewRouteReference(zone, value.Provider, value.Adapter, value.Connection, value.Model, value.ModelVersion)
		finder := gateway.RecordedRoute{RecordIdentity: value.Record, Route: route}
		if err != nil || finder.Validate() != nil {
			return nil
		}
		finders = append(finders, finder)
	}
	return finders
}

// discussFinding runs one turn of the discussion of request.Finding, a
// confirmed finding of the saved review request.RecordID, with the setup in
// dir for checkout. The lines `yu discuss` prints on standard error go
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
	missing := fmt.Sprintf("no saved review %q is in this repository's review history. Nothing was sent.", request.RecordID)
	if _, ok := findReviewRecord(dir, request.RecordID); !ok {
		return refuse(2, missing)
	}
	lock, err := acquireDiscussionLock(ctx, dir)
	if errors.Is(err, errDiscussionBusy) {
		return refuse(3, "the checker is already answering another message in this repository. Nothing was sent; try again when that answer arrives.")
	}
	if err != nil {
		return refuse(1, fmt.Sprintf("the review history cannot be locked (%v). Nothing was sent.", err))
	}
	defer lock.Close()
	// A review that finished while this turn held the lock could not prune.
	defer pruneLockedReviewHistory(filepath.Join(dir, "reviews"))
	record, ok := findReviewRecord(dir, request.RecordID)
	if !ok {
		return refuse(2, missing)
	}
	index := slices.IndexFunc(record.Review.Findings, func(finding reviewapp.Finding) bool { return finding.Identity == request.Finding })
	if index < 0 {
		return refuse(2, fmt.Sprintf("review %s has no finding %q. Nothing was sent.", record.ID, request.Finding))
	}
	finding := record.Review.Findings[index]
	// Without the finder's route the checker could be the model that proposed
	// the finding, so an older record is refused rather than answered with a
	// verdict nobody can call independent.
	finders := recordedFinders(finding)
	if len(finders) == 0 {
		return refuse(3, fmt.Sprintf("review %s does not record which model found this finding, so Da Yu cannot make sure that a different model checks it. Nothing was sent. Run the review again to discuss its findings.", record.ID), "yu review")
	}
	_, size, err := readReviewDiscussions(dir, record.ID)
	if err != nil {
		return refuse(1, fmt.Sprintf("the discussion of review %s cannot be read (%v). Nothing was sent.", record.ID, err))
	}
	if size+maxDiscussionTurnBytes > maxReviewRecordBytes {
		return refuse(3, fmt.Sprintf("the discussion of review %s has no room for another message. Nothing was sent.", record.ID))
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
		return refuse(1, fmt.Sprintf("the earlier messages about this finding cannot be sent (%v). Nothing was sent.", err))
	}
	if missing := missingReviewKeys(repo.setup); len(missing) != 0 {
		return refuse(3, fmt.Sprintf("no API key for %s: it is not set in this shell and no key is saved for it. Nothing was sent.", missing[0]), "yu keys set "+missing[0])
	}
	// A review of uncommitted changes is discussed while its files are as
	// they were: the commit built from them again is the same commit.
	change, changed := reopenUncommittedReview(ctx, checkout, dir, record.Review)
	if changed != "" {
		return refuse(3, changed, reviewAgainCommand(record.Review.Kind))
	}
	defer change.remove()
	ctx = change.context(ctx)
	config, err := discussionReviewConfig(ctx, checkout, record.Review.Base, record.Review.Head)
	if err != nil {
		return refuse(1, fmt.Sprintf("%s cannot be read (%v). Nothing was sent.", localreview.ReviewConfigPath, err))
	}
	// The linked issues are sent as the review recorded them, never read
	// again.
	ctx = withReviewLinkedIssues(withReviewConfig(ctx, config), linkedIssuesOfRecord(record.Review.LinkedIssues), 0)
	options, repository, base, head, err := parseLocalModelReview(latestReviewCommand(repo.template, record.Review.Base, record.Review.Head, latestReviewOptions{format: "json", note: record.Review.Note})[3:])
	if err != nil || options.investigation != "" {
		return refuse(3, "this setup's review cannot discuss a finding: it does not run as a direct review. Nothing was sent.", "yu doctor")
	}
	fmt.Fprintf(notices, "Each message sends the review's selected source, the finding and your message to %s.\n", repo.setup.destination())
	execution, cancel := context.WithTimeout(ctx, options.timeout)
	defer cancel()
	inputs, status := prepareLocalModelReview(execution, &options, repository, base, head, notices)
	defer inputs.index.close()
	defer saveTokenRatios(ctx, inputs.tokensPath, inputs.tokens)
	switch status {
	case "":
	case "canceled":
		return refuse(1, "the message was stopped before it was sent.")
	case "incomplete":
		return refuse(3, fmt.Sprintf("the commits of review %s cannot be read in this checkout. Nothing was sent.", record.ID))
	default:
		return refuse(3, "the setup or the secret scanner refused to send the message; the notes above say why. Nothing was sent.", "yu doctor")
	}
	inputs.spending = newReviewSpending(inputs, options, notices)
	if inputs.spending != nil {
		inputs.spending.worst, inputs.spending.runs, inputs.spending.turn = inputs.policy.Budget().MaxCostMicroUSD(), 1, true
	}
	if inputs.spending.refuse() {
		return refuse(3, "an API key of this setup is at its spending limit. Nothing was sent.", "yu usage")
	}
	if newPlanReview(inputs, notices).refuse(execution) {
		return refuse(3, "the ChatGPT plan's usage limit is reached. Nothing was sent.", "yu doctor")
	}
	turn, observed, runID := runFindingDiscussion(execution, options, inputs, recordedFinding(finding), finders, discussion)
	inputs.spending.recordCost(runID, observed, observed.UpperBoundMicroUSD, observed.AllKnown)
	switch turn.Status {
	case localreview.DiscussionAnswered:
	case localreview.DiscussionUnavailable:
		return refuse(3, "Da Yu cannot rebuild the code of this finding exactly as the review sent it, for example because the setup's models or the repository index changed since. Without that code the checker cannot check the finding. Nothing was sent.", "yu review")
	case localreview.DiscussionCanceled:
		return refuse(1, "the answer was stopped. A request already sent still counts toward spending.")
	case localreview.DiscussionRefused:
		return refuse(3, "the checker request was refused"+discussionDetail(turn.Detail)+".", "yu doctor")
	default:
		return refuse(1, "the checker request failed"+discussionDetail(turn.Detail)+".")
	}
	kept := reviewapp.DiscussionTurn{At: spendingNow().UTC().Truncate(time.Second), Message: message, Recheck: request.Recheck, Answer: appText(turn.Answer), Verdict: discussionVerdict(turn.Outcome), CostMicroUSD: observed.UpperBoundMicroUSD, CostKnown: observed.AllKnown, TokensKnown: turn.Tokens.Known}
	if turn.Tokens.Known {
		kept.InputTokens, kept.OutputTokens, kept.CachedInputTokens = *turn.Tokens.InputTokens, *turn.Tokens.OutputTokens, *turn.Tokens.CachedInputTokens
	}
	if turn.Tokens.EstimatedInputTokens != nil {
		kept.EstimatedInputTokens = *turn.Tokens.EstimatedInputTokens
	}
	saved, err := appendDiscussionTurn(ctx, dir, record.ID, finding.Identity, kept)
	if err != nil {
		result := refuse(1, fmt.Sprintf("the checker answered, but the answer could not be saved in the review history (%v), so it is not part of the discussion. Its cost still counts toward spending.", err))
		result.Turn = &kept
		return result
	}
	return reviewapp.DiscussionResult{Turn: &kept, Discussion: &saved}
}

// discussionDetail says why a turn was refused or failed, when it is known.
func discussionDetail(detail string) string {
	switch detail {
	case localreview.FailureDetailRouteContextInsufficient:
		return ": the request does not fit the checker model's context window"
	case localreview.FailureDetailCheckerProposedFinding:
		return ": the checker model this setup allows is not independent of the model that proposed the finding"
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
func runFindingDiscussion(execution context.Context, options localModelReviewOptions, inputs localModelReviewInputs, finding review.RecordedFinding, finders []gateway.RecordedRoute, discussion review.Discussion) (localreview.DiscussionResult, localreview.SpendObservation, string) {
	unstarted := func(status string) (localreview.DiscussionResult, localreview.SpendObservation, string) {
		switch status {
		case "canceled":
			return localreview.DiscussionResult{Status: localreview.DiscussionCanceled}, localreview.SpendObservation{}, ""
		case "refused":
			return localreview.DiscussionResult{Status: localreview.DiscussionRefused}, localreview.SpendObservation{}, ""
		}
		return localreview.DiscussionResult{Status: localreview.DiscussionFailed}, localreview.SpendObservation{}, ""
	}
	// The checker never receives learnings.
	inputs.learnings = nil
	sessionOptions, closeScan, status := memberSessionOptions(execution, options, inputs)
	if status != "" {
		return unstarted(status)
	}
	session, closeSession, scope, prepared, status := prepareMemberSession(execution, options, inputs, sessionOptions, closeScan, func(o localreview.SessionOptions) (*localreview.Session, error) {
		return localreview.NewDiscussionSession(o, finding, finders, discussion)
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
// local web UI: the same path as `yu discuss`, with the same setup
// checks, spending limits and history. It blocks until the turn ends, since a
// turn sends one request and has no stages worth reporting; the lines
// `yu discuss` prints on standard error come back as notices.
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
	fmt.Fprintln(w, "usage: yu discuss [--review RECORD_ID] --finding RANK [--recheck] [--learn [--learn-paths GLOB]...] [--format text|json] [--directory PATH] MESSAGE")
	fmt.Fprintln(w, "       ask the checker about a confirmed finding of a saved review (default: the newest), or give it context and ask it to check the finding again (--recheck)")
	fmt.Fprintln(w, "       MESSAGE is at most 2 KiB; it is unverified context and never evidence, and it is secret-scanned before it is sent")
	fmt.Fprintln(w, "       --learn saves MESSAGE as a learning once it is answered, for the finding's file or the --learn-paths globs; see docs/learnings.md")
}

// keepDiscussedLearning keeps message, which a discussion turn sent about
// finding of the saved review recordID, as a learning for paths, for yu
// discuss --learn. It prints the learning to out, or in one line to stderr
// why it was not kept.
func keepDiscussedLearning(ctx context.Context, checkout, recordID string, finding reviewapp.Finding, message string, paths []string, out, stderr io.Writer) {
	fail := func(problem, next string) {
		fmt.Fprintf(stderr, "yu discuss: your message was not saved as a learning: %s Next: %s\n", problem, next)
	}
	folder, problem := findingsFolder(ctx, checkout)
	if problem != nil {
		fail(problem.text, "yu doctor")
		return
	}
	saved, masked, err := saveLearning(ctx, folder, message, paths, findingFrom(recordID, finding), stderr)
	switch {
	case errors.Is(err, errScannerMissing):
		fail("the secret scanner is not installed, so the text cannot be checked for secrets.", "yu doctor")
	case errors.Is(err, learning.ErrFull):
		fail(fmt.Sprintf("%d learnings are kept already, the most a repository keeps.", learning.MaxLearnings), "yu learn remove ID")
	case errors.Is(err, learning.ErrTextLong):
		fail(fmt.Sprintf("the message is longer than %d bytes, the most a learning holds.", learning.MaxTextBytes), `yu learn add "SHORTER TEXT"`)
	case err != nil:
		fail(fmt.Sprintf("the learnings could not be changed (%v).", err), "yu learn list")
	default:
		if masked {
			fmt.Fprintln(out, learningMaskedLine)
		}
		fmt.Fprintf(out, "Saved your message as learning %s. Later reviews give it to the finder for %s. To change it: yu learn edit %s\n", saved.ID, learningScope(saved.Paths), saved.ID)
	}
}

// discussionAnswerDocument is what `yu discuss --format json` prints.
// Finding is the finding's identity as the review's JSON names it; Rank is
// its place in the review's result.
type discussionAnswerDocument struct {
	Contract     string `json:"contract"`
	Version      int    `json:"schema_version"`
	Review       string `json:"review_id"`
	Finding      string `json:"finding_identity"`
	Rank         int    `json:"rank"`
	Question     string `json:"question"`
	Recheck      bool   `json:"recheck"`
	Answer       string `json:"answer"`
	Verdict      string `json:"verdict"`
	CostMicroUSD uint64 `json:"cost_micro_usd"`
	CostKnown    bool   `json:"cost_known"`
}

// runDiscuss is `yu discuss`: one turn of a finding's discussion. It
// prints the checker's answer, its verdict and the turn's cost, as text or
// as one JSON document.
func runDiscuss(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var recordID, directory string
	format := "text"
	var rank int
	var recheck, learn bool
	var learnPaths []string
	flags := flag.NewFlagSet("yu discuss", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&recordID, "review", "", "review")
	flags.IntVar(&rank, "finding", 0, "finding")
	flags.BoolVar(&recheck, "recheck", false, "recheck")
	flags.BoolVar(&learn, "learn", false, "learn")
	flags.Func("learn-paths", "glob", func(value string) error {
		learnPaths = append(learnPaths, value)
		return nil
	})
	flags.StringVar(&format, "format", "text", "format")
	flags.StringVar(&directory, "directory", "", "directory")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeDiscussUsage(stdout)
			return 0
		}
		fmt.Fprintln(stderr, "yu discuss: "+err.Error())
		writeDiscussUsage(stderr)
		return 2
	}
	if rank < 1 || flags.NArg() != 1 {
		fmt.Fprintln(stderr, "yu discuss: give --finding RANK and one message.")
		writeDiscussUsage(stderr)
		return 2
	}
	if format != "text" && format != "json" {
		fmt.Fprintln(stderr, "yu discuss: --format must be text or json.")
		return 2
	}
	if learnPaths != nil && !learn {
		fmt.Fprintln(stderr, "yu discuss: --learn-paths needs --learn.")
		return 2
	}
	if learning.Paths(learnPaths) != nil {
		fmt.Fprintln(stderr, "yu discuss: --learn-paths: "+learning.ErrPaths.Error()+".")
		return 2
	}
	checkout, err := findRepositoryCheckout(ctx)
	if err != nil {
		return commandFail(stderr, 2, "discuss", "this folder is not inside a Git checkout, or git is not installed. Nothing was sent.", "cd REPOSITORY && yu discuss ...")
	}
	dir := discoverSetupDirectory(ctx, checkout)
	if directory != "" {
		if dir, err = initValidateDirectory(directory); err != nil {
			fmt.Fprintln(stderr, "yu discuss: --directory: "+err.Error())
			return 2
		}
	}
	if _, problem := reviewSetup(ctx, checkout, dir); problem != nil {
		return commandFail(stderr, problem.code, "discuss", problem.text, problem.next...)
	}
	if recordID == "" {
		history := readReviewHistory(dir)
		if len(history) == 0 {
			return commandFail(stderr, 3, "discuss", "this repository has no saved review yet. Nothing was sent.", "yu review")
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
	if result.Turn != nil && format == "json" {
		turn := result.Turn
		encoded, err := json.Marshal(discussionAnswerDocument{Contract: discussionAnswerContract, Version: 1, Review: record.ID, Finding: finding.Identity, Rank: rank, Question: turn.Message, Recheck: turn.Recheck, Answer: turn.Answer, Verdict: turn.Verdict, CostMicroUSD: turn.CostMicroUSD, CostKnown: turn.CostKnown})
		if err != nil {
			return commandFail(stderr, 1, "discuss", fmt.Sprintf("the answer could not be written (%v).", err))
		}
		fmt.Fprintf(stdout, "%s\n", encoded)
	} else if result.Turn != nil {
		fmt.Fprintf(stdout, "%s\n\n%s\n%s\n", result.Turn.Answer, discussionVerdictLine(result.Turn.Verdict), discussionCostLine(*result.Turn))
	}
	if learn && result.Turn != nil {
		paths, out := learnPaths, stdout
		if paths == nil {
			paths = []string{learning.FileGlob(finding.Path)}
		}
		if format == "json" {
			out = stderr
		}
		keepDiscussedLearning(ctx, checkout, record.ID, finding, result.Turn.Message, paths, out, stderr)
	}
	if result.Code != 0 {
		var next []string
		if result.Hint != "" {
			next = strings.Split(result.Hint, "\n")
		}
		return commandFail(stderr, result.Code, "discuss", result.Problem, next...)
	}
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
