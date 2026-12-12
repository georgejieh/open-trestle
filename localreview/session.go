// Package localreview owns explicitly requested, process-private local model reviews.
// It has no forge publisher, head resolver, effect authority, or resume service.
package localreview

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/georgejieh/da-yu/artifact"
	"github.com/georgejieh/da-yu/audit"
	"github.com/georgejieh/da-yu/controlplane"
	"github.com/georgejieh/da-yu/diagnostics"
	analysishandler "github.com/georgejieh/da-yu/handlers/analysis"
	changehandler "github.com/georgejieh/da-yu/handlers/change"
	contexthandler "github.com/georgejieh/da-yu/handlers/context"
	memoryhandler "github.com/georgejieh/da-yu/handlers/memory"
	modelhandler "github.com/georgejieh/da-yu/handlers/model"
	publicationhandler "github.com/georgejieh/da-yu/handlers/publication"
	sourcehandler "github.com/georgejieh/da-yu/handlers/source"
	"github.com/georgejieh/da-yu/internal/evidence"
	"github.com/georgejieh/da-yu/internal/gateway"
	"github.com/georgejieh/da-yu/internal/learning"
	memorycore "github.com/georgejieh/da-yu/internal/memory"
	"github.com/georgejieh/da-yu/internal/provider"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/internal/scm"
	"github.com/georgejieh/da-yu/internal/secretscan"
	"github.com/georgejieh/da-yu/runtimecatalog"
	"github.com/georgejieh/da-yu/runtimeconfig"
	"github.com/georgejieh/da-yu/worker"
	"io"
	"net/http"
	"os"
	"reflect"
	"slices"
	"sync"
	"time"
)

type Egress string

const (
	EgressLocalOnly      Egress = "local-only"
	EgressPolicyApproved Egress = "policy-approved"
)

var (
	// ErrUnsupportedSource identifies unsupported or unsafe local object storage.
	ErrUnsupportedSource      = errors.New("unsupported local Git object storage")
	ErrInvalidSession         = errors.New("invalid local review session")
	ErrReviewRunAlreadyExists = errors.New("local review scope already admitted")
	ErrSessionBusy            = errors.New("local review session busy")
	ErrPreparedReviewMismatch = errors.New("prepared review does not belong to this session")
	ErrSessionClosed          = errors.New("local review session closed")
)

type SessionOptions struct {
	TenantID, RepositoryID              string
	Repository                          evidence.RepositoryIdentity
	ObjectsRoot                         *os.Root
	ObjectStoreProfile                  scm.LocalGitObjectStoreProfile
	ObjectAlgorithm                     evidence.RevisionAlgorithm
	Inventory                           runtimeconfig.RouteInventory
	Policy                              runtimeconfig.RuntimePolicy
	Egress                              Egress
	Credentials                         runtimecatalog.OpenAICredentialResolver
	Clock                               artifact.Clock
	Timeout, RenewalInterval, Retention time.Duration
	ArtifactCapacity                    int
	RetainedMemoryInput                 *runtimeconfig.RetainedMemoryInput
	// Scanner is the review's secret scan session. The generation and
	// verification sanitizers and the publication scanner scan through it
	// unless GenerationSanitizer or VerificationSanitizer replace them. The
	// caller owns it and closes it after Close. Without it every request
	// that needs a scan is refused.
	Scanner               secretscan.Sanitizer
	GenerationSanitizer   review.GenerationRequestSanitizer
	VerificationSanitizer review.VerificationRequestSanitizer
	// ModelHTTPClient optionally replaces the policy-approved adapter transport
	// (for example an offline test transport). It is refused with local-only
	// egress, which always uses the numeric-loopback client.
	ModelHTTPClient         *http.Client
	ModelHTTPClientIdentity string
	// IndexContext optionally supplies context from a repository index. A
	// session without one records the index as unavailable.
	IndexContext contexthandler.IndexContextSource
	// CheckRuns are the outcomes of the repository's own checks for the
	// reviewed change; the finder and the verifier receive them as the
	// context's check_runs object. Nil means the checks did not run. An
	// investigation session refuses them: it has its own context
	// contract.
	CheckRuns *review.CheckRuns
	// ModelCheckFrameworks, when set, lets WriteChecks ask the checker for
	// model-written checks in these frameworks, the test frameworks whose
	// checks ran on head (see review.CheckFrameworks). It needs CheckRuns.
	ModelCheckFrameworks []string
	// ReviewerNote is the note of the person running the review, as
	// review.ReviewerNoteText returns it; the finder and the verifier receive
	// it in the context's stated_intent object. Empty means none. An
	// investigation session refuses it.
	ReviewerNote string
	// LinkedIssues are the GitHub issues the change names or the person
	// running the review named, read or not; the finder and the verifier
	// receive the ones read in the context's stated_intent object, and the
	// walkthrough lists them all. The session never reads an issue itself.
	// An investigation session refuses them.
	LinkedIssues []LinkedIssue
	// LinkedIssuesNotListed counts the issues named past the
	// MaxLinkedIssueMentions listed, which the walkthrough counts.
	LinkedIssuesNotListed int
	// AnswerRetry, when set, lets the finder and the verifier send their
	// request once more after an answer that was not usable, when it allows
	// the retry's reservation. Nil sends no such retry. An investigation
	// session ignores it.
	AnswerRetry func(reservedMicroUSD uint64) bool
	// Progress, when set, is called before each model request is sent. It runs
	// on the dispatching goroutine and must return quickly.
	Progress func(ProgressEvent)
	// Tokens estimates each request's input tokens for the context ceiling and
	// is corrected from the usage each dispatch reports. It may be shared by
	// the sessions of one review and kept between reviews; nil gives the
	// session an estimator of its own.
	Tokens *gateway.TokenEstimator
	// BudgetTokens holds the ratios the generation context's token budget is
	// sized with, so that the sessions of one review set, which share it, get
	// the same budget while Tokens keeps learning. Nil sizes it with Tokens.
	BudgetTokens *gateway.TokenEstimator
	// PolicyTree, when set, is the commit the review reads its repository
	// instruction files, intent documents and style configuration from in
	// place of the base: the merge base of the head with the default branch
	// when the base is a commit on the author's branch. The zero value reads
	// them from the base. An investigation session refuses it.
	PolicyTree evidence.RevisionIdentity
	// PathFilters are the paths.exclude globs of the repository's review
	// config, read from the policy tree. The changed files they match, other
	// than protected ones, are left out of the review with the omission
	// reason path_filter. An investigation session refuses them.
	PathFilters []string
	// PathInstructions are the instructions of the repository's review
	// config, read from the policy tree. Those whose globs match a reviewed
	// changed file reach both models as path_instructions. An investigation
	// session refuses them.
	PathInstructions []review.PathInstruction
	// NoPreExisting classifies no finding as pre-existing. A review of the
	// commits since an earlier review sets it: its base is that review's
	// head, so its unchanged lines can still be new on the branch.
	NoPreExisting bool
	// Learnings are the learnings of the repository. Those that apply to a
	// reviewed changed file reach the finder alone as learnings, never the
	// checker. An investigation session and a discussion refuse them.
	Learnings []learning.Learning
	// OverlayObjectsRoot, when set, is a folder of loose objects read before
	// ObjectsRoot: the objects of a head commit built from uncommitted
	// changes. The caller owns it and closes it after Close.
	OverlayObjectsRoot *os.Root
	// UncommittedHead, when set, is that built head commit. Its message is
	// not the author's, so it is left out of the stated intent.
	UncommittedHead evidence.RevisionIdentity
}
type Session struct {
	mu                               sync.Mutex
	options                          SessionOptions
	rootID                           string
	adapter                          evidence.SourceAdapterIdentity
	objectStore                      *scm.LocalGitObjectStore
	classification                   artifact.Classification
	catalog                          runtimecatalog.PipelineCatalog
	store                            artifact.Store
	diagnostics                      diagnostics.Store
	ledger                           audit.Ledger
	journal                          controlplane.RunJournal
	coordinator                      *controlplane.Coordinator
	finalizer                        *controlplane.RunFinalizer
	issued                           map[string]bool
	admitted                         map[string]bool
	cancel                           context.CancelFunc
	done                             chan struct{}
	runner                           *worker.Runner
	active, blocked, closing, closed bool
	closeErr                         error
	investigation                    *investigationSession
	specialist                       review.ContextSpecialist
	activeInvestigation              *modelhandler.InvestigationPipeline
	lastInvestigationResult          Result
	routeFailures                    *routeFailureObserver
	// checkWriter, set with ModelCheckFrameworks, sends WriteChecks's
	// requests.
	checkWriter *modelhandler.CheckWriter
	// discussing marks a finding discussion session, whose runs Discuss
	// reads, and rechecking a recheck session, whose runs Recheck reads.
	discussing, rechecking bool
}

// NewSession transfers root ownership only on success and never starts work.
func NewSession(o SessionOptions) (*Session, error) {
	return newSession(o, nil, review.ContextSpecialist{}, nil)
}

// NewSpecialistSession is NewSession with one packaged specialist profile. Its
// instructions are placed only into the candidate-generation request, as the
// optional specialist block of a version 7 generation context. Route selection
// and independent verification are unchanged, and the verifier request does not
// carry the instructions.
func NewSpecialistSession(o SessionOptions, specialist review.ContextSpecialist) (*Session, error) {
	if specialist.IsZero() {
		return nil, ErrInvalidSession
	}
	return newSession(o, nil, specialist, nil)
}

// discussionTurn is the saved finding and the discussion of a finding
// discussion session, or the saved findings of a recheck session in recheck.
type discussionTurn struct {
	finding    review.RecordedFinding
	finders    []gateway.RecordedRoute
	discussion review.Discussion
	recheck    []review.RecordedFinding
}

// NewDiscussionSession is NewSession for one turn of a finding's discussion.
// Its run rebuilds the review's context for the prepared commits as a review
// run does, narrowed to the finding (see WithFindingFocus), admits finding as
// the one candidate, and sends the checker one verification request of it
// that carries discussion. The checker's route is the one a review would use,
// independent of the setup's finder and of each route in finders, the routes
// whose models proposed the finding. The generation request is never sent.
// Read the turn with Discuss. It refuses check runs and a finding without
// finders.
func NewDiscussionSession(o SessionOptions, finding review.RecordedFinding, finders []gateway.RecordedRoute, discussion review.Discussion) (*Session, error) {
	if discussion.IsZero() || len(finders) == 0 || o.CheckRuns != nil {
		return nil, ErrInvalidSession
	}
	return newSession(o, nil, review.ContextSpecialist{}, &discussionTurn{finding: finding, finders: finders, discussion: discussion})
}

// NewRecheckSession is NewSession for the recheck of saved findings after a
// review of the commits since an earlier review. Its run rebuilds the
// review's whole context for the prepared commits as a review run does,
// admits each finding that a source of that context holds as a candidate
// (see review.RecordedCandidates), and sends the checker one ordinary
// verification request of them. The checker's route is the one a review
// would use, independent of the setup's finder and of each route in finders,
// the routes whose models proposed the findings. The generation request is
// never sent. Read the run with Recheck. It refuses check runs, no finding,
// more than review.MaxRecordedCandidates, and findings without finders.
func NewRecheckSession(o SessionOptions, findings []review.RecordedFinding, finders []gateway.RecordedRoute) (*Session, error) {
	if len(findings) == 0 || len(findings) > review.MaxRecordedCandidates || len(finders) == 0 || o.CheckRuns != nil {
		return nil, ErrInvalidSession
	}
	return newSession(o, nil, review.ContextSpecialist{}, &discussionTurn{finders: finders, recheck: slices.Clone(findings)})
}

func newSession(o SessionOptions, investigationPolicy *review.InvestigationPolicy, specialist review.ContextSpecialist, turn *discussionTurn) (*Session, error) {
	if o.RetainedMemoryInput != nil && (investigationPolicy != nil || o.Egress != EgressLocalOnly) {
		return nil, ErrInvalidSession
	}
	// Investigation requests are not secret-scanned, so they stay on this
	// machine.
	if investigationPolicy != nil && o.Egress != EgressLocalOnly {
		return nil, ErrInvalidSession
	}
	if !specialist.IsZero() && (investigationPolicy != nil || specialist.Validate() != nil) {
		return nil, ErrInvalidSession
	}
	if o.CheckRuns != nil {
		// The value is immutable; the caller's pointer is not Session authority.
		runs := *o.CheckRuns
		if investigationPolicy != nil || runs.IsZero() {
			return nil, ErrInvalidSession
		}
		o.CheckRuns = &runs
	}
	if o.ReviewerNote != "" {
		if text, err := review.ReviewerNoteText(o.ReviewerNote); err != nil || text != o.ReviewerNote || investigationPolicy != nil {
			return nil, ErrInvalidSession
		}
	}
	if o.LinkedIssues != nil || o.LinkedIssuesNotListed != 0 {
		if investigationPolicy != nil || !validLinkedIssues(o.LinkedIssues, o.LinkedIssuesNotListed) {
			return nil, ErrInvalidSession
		}
		o.LinkedIssues = slices.Clone(o.LinkedIssues)
	}
	if o.ModelCheckFrameworks != nil {
		frameworks, err := review.CheckFrameworks(o.ModelCheckFrameworks)
		if err != nil || o.CheckRuns == nil || investigationPolicy != nil || turn != nil {
			return nil, ErrInvalidSession
		}
		o.ModelCheckFrameworks = frameworks
	}
	if o.PolicyTree != (evidence.RevisionIdentity{}) {
		if canonical, err := evidence.NewRevisionIdentity(o.PolicyTree.Kind(), o.PolicyTree.Algorithm(), o.PolicyTree.Digest()); err != nil || canonical != o.PolicyTree || canonical.Kind() != evidence.RevisionKindGitCommit || investigationPolicy != nil {
			return nil, ErrInvalidSession
		}
	}
	if o.PathFilters != nil {
		if investigationPolicy != nil {
			return nil, ErrInvalidSession
		}
		o.PathFilters = slices.Clone(o.PathFilters)
	}
	if o.PathInstructions != nil {
		if investigationPolicy != nil {
			return nil, ErrInvalidSession
		}
		instructions := make([]review.PathInstruction, len(o.PathInstructions))
		for index, instruction := range o.PathInstructions {
			instructions[index] = review.PathInstruction{Paths: slices.Clone(instruction.Paths), Text: instruction.Text}
		}
		o.PathInstructions = instructions
	}
	// Learnings are for the finder alone; a discussion turn only asks the
	// checker.
	if o.Learnings != nil {
		if investigationPolicy != nil || turn != nil {
			return nil, ErrInvalidSession
		}
		learnings := make([]learning.Learning, len(o.Learnings))
		for index, value := range o.Learnings {
			value.Paths = slices.Clone(value.Paths)
			learnings[index] = value
		}
		o.Learnings = learnings
	}
	if _, err := audit.NewReviewScope(o.TenantID, o.RepositoryID, "session-validation"); err != nil {
		return nil, ErrInvalidSession
	}
	if o.ObjectsRoot == nil || nilValue(o.Clock) || nilValue(o.Credentials) || o.Timeout < time.Second || o.Timeout > 15*time.Minute || o.Inventory.Validate() != nil || o.Policy.ValidateAgainstInventory(o.Inventory) != nil || (o.Egress != EgressLocalOnly && o.Egress != EgressPolicyApproved) {
		return nil, ErrInvalidSession
	}
	if o.ObjectStoreProfile == "" {
		o.ObjectStoreProfile = scm.LocalGitObjectStoreProfileLooseOnly
	}
	if o.ObjectStoreProfile == scm.LocalGitObjectStoreProfileLooseAndPackIndexV1 {
		if o.ObjectAlgorithm != evidence.RevisionAlgorithmSHA1 && o.ObjectAlgorithm != evidence.RevisionAlgorithmSHA256 {
			return nil, ErrInvalidSession
		}
	} else if o.ObjectStoreProfile != scm.LocalGitObjectStoreProfileLooseOnly {
		return nil, ErrInvalidSession
	}
	if o.RenewalInterval == 0 {
		o.RenewalInterval = 10 * time.Second
	}
	if o.RenewalInterval < 10*time.Millisecond || o.RenewalInterval > 10*time.Second {
		return nil, ErrInvalidSession
	}
	if o.Retention == 0 {
		o.Retention = time.Hour
	}
	if o.Retention < time.Minute || o.Retention > 24*time.Hour || o.Retention <= o.Timeout {
		return nil, ErrInvalidSession
	}
	if o.ArtifactCapacity == 0 {
		o.ArtifactCapacity = 4096
	}
	if o.ArtifactCapacity < 1 || o.ArtifactCapacity > 16384 {
		return nil, ErrInvalidSession
	}
	classification := artifact.Classification(0)
	for _, candidate := range []artifact.Classification{artifact.ClassificationPublic, artifact.ClassificationInternal, artifact.ClassificationConfidential, artifact.ClassificationRestricted} {
		if candidate.String() == string(o.Policy.Constraints().Classification()) {
			classification = candidate
		}
	}
	if classification == 0 || o.Clock.Now().UnixMilli() <= 0 {
		return nil, ErrInvalidSession
	}
	if investigationPolicy != nil && validateInvestigationSessionPolicy(o, *investigationPolicy) != nil {
		return nil, ErrInvalidSession
	}
	var objects *scm.LocalGitObjectStore
	var err error
	if o.ObjectStoreProfile == scm.LocalGitObjectStoreProfileLooseAndPackIndexV1 {
		if err := scm.ValidateLocalGitPackedLayout(o.ObjectsRoot); err != nil {
			return nil, ErrUnsupportedSource
		}
		objects, err = scm.NewLocalGitObjectStoreWithOptions(scm.LocalGitObjectStoreOptions{ObjectsRoot: o.ObjectsRoot, Repository: o.Repository, Profile: o.ObjectStoreProfile, ObjectAlgorithm: o.ObjectAlgorithm, OverlayRoot: o.OverlayObjectsRoot})
		if err != nil {
			return nil, ErrInvalidSession
		}
	} else {
		objects, err = scm.NewLocalGitObjectStoreWithOptions(scm.LocalGitObjectStoreOptions{ObjectsRoot: o.ObjectsRoot, Repository: o.Repository, Profile: scm.LocalGitObjectStoreProfileLooseOnly, OverlayRoot: o.OverlayObjectsRoot})
		if err != nil {
			return nil, ErrInvalidSession
		}
		if err := validateLocalObjectLayout(o.ObjectsRoot); err != nil {
			return nil, err
		}
	}
	constructed := false
	defer func() {
		if !constructed {
			_ = objects.Close(context.Background())
		}
	}()
	var source *scm.LocalGitSourceAdapter
	if o.ObjectStoreProfile == scm.LocalGitObjectStoreProfileLooseAndPackIndexV1 {
		source, err = scm.NewLocalGitPackedSourceAdapter(objects)
	} else {
		source, err = scm.NewLocalGitSourceAdapter(objects)
	}
	if err != nil {
		return nil, ErrInvalidSession
	}
	// Validate the complete local egress posture before resolving any credentials.
	if o.Egress == EgressLocalOnly {
		for _, candidate := range o.Inventory.Candidates() {
			if candidate.ResolvedRecord().RouteRegistryRecord().RouteCandidateDeclaration().RouteCapabilityDeclaration().RouteReference().Zone() != provider.ProviderZoneLocal {
				return nil, ErrInvalidSession
			}
		}
		for _, connection := range o.Policy.Connections() {
			locality, err := provider.ClassifyServiceEndpoint(connection.Endpoint())
			if err != nil || locality != provider.ServiceEndpointLoopback {
				return nil, ErrInvalidSession
			}
		}
	}
	var retainedRetriever *retainedMemoryRetriever
	if o.RetainedMemoryInput != nil {
		// The loader value is immutable; the caller's pointer is not Session authority.
		input := *o.RetainedMemoryInput
		o.RetainedMemoryInput = &input
		if validateRetainedMemory(o, input.Scope().RefSetIdentity(), o.Clock.Now()) != nil {
			return nil, ErrInvalidSession
		}
		retainedRetriever, err = newRetainedMemoryRetriever(input)
		if err != nil {
			return nil, ErrInvalidSession
		}
	}
	if o.Egress == EgressLocalOnly && (o.ModelHTTPClient != nil || o.ModelHTTPClientIdentity != "") {
		return nil, ErrInvalidSession
	}
	tokens := o.Tokens
	if tokens == nil {
		tokens = gateway.NewTokenEstimator()
	}
	routeFailures := &routeFailureObserver{progress: o.Progress, tokens: tokens}
	var dispatchers gateway.RouteDispatcherCatalog
	if o.Egress == EgressPolicyApproved {
		dispatchers, err = runtimecatalog.NewOpenAIRouteDispatcherCatalogWithOptions(o.Inventory, o.Policy, observePlanResolver(o.Credentials, routeFailures), runtimecatalog.OpenAICatalogOptions{Clock: o.Clock, HTTPClient: o.ModelHTTPClient, HTTPClientIdentity: o.ModelHTTPClientIdentity})
	} else {
		dispatchers, err = runtimecatalog.NewLocalOpenAIRouteDispatcherCatalogFromRuntimePolicy(o.Inventory, o.Policy, o.Credentials)
	}
	if err != nil {
		return nil, ErrInvalidSession
	}
	if dispatchers, err = observeRouteDispatchers(dispatchers, routeFailures); err != nil {
		return nil, ErrInvalidSession
	}
	store, err := artifact.NewMemoryStore(artifact.ProtectionProcessPrivate, o.ArtifactCapacity)
	if err != nil {
		return nil, ErrInvalidSession
	}
	ledger := audit.NewMemoryLedger()
	diagnosticStore := diagnostics.NewMemoryStore()
	publicationScanner := review.PublicationContentScanner(review.NewFixedPublicationContentScanner(o.Scanner))
	if provider, ok := o.GenerationSanitizer.(interface {
		PublicationContentScanner() review.PublicationContentScanner
	}); ok {
		publicationScanner = provider.PublicationContentScanner()
	}
	var catalog runtimecatalog.PipelineCatalog
	var checkWriter *modelhandler.CheckWriter
	if investigationPolicy == nil {
		policyGenerationAuthority, err := runtimecatalog.NewGenerationPolicyAuthorizerFromRuntimePolicy(o.Policy, o.Inventory, ledger)
		if err != nil {
			return nil, ErrInvalidSession
		}
		policyGenerationAuthority = policyGenerationAuthority.WithTokenEstimator(routeFailures.tokens)
		generationAuthority := observedGenerationAuthorizer{policyGenerationAuthority, routeFailures}
		verificationInventory, err := runtimecatalog.NewStaticVerificationRouteInventory(o.Inventory)
		if err != nil {
			return nil, ErrInvalidSession
		}
		policyVerificationAuthority, err := runtimecatalog.NewVerificationPolicyAuthorizerFromRuntimePolicy(o.Policy, verificationInventory, ledger, o.Clock)
		if err != nil {
			return nil, ErrInvalidSession
		}
		policyVerificationAuthority = policyVerificationAuthority.WithTokenEstimator(routeFailures.tokens)
		verificationAuthority := observedVerificationAuthorizer{policyVerificationAuthority, routeFailures}
		sourceHandler, err := sourcehandler.NewHandler(store, source, o.Clock)
		if err != nil {
			return nil, ErrInvalidSession
		}
		change, err := changehandler.NewHandler(store, o.Clock)
		if err != nil {
			return nil, ErrInvalidSession
		}
		analysis, err := analysishandler.NewHandler(store, o.Clock)
		if err != nil {
			return nil, ErrInvalidSession
		}
		var retriever memoryhandler.Retriever
		retrieverIdentity := digest("empty-memory-index-v1")
		if retainedRetriever == nil {
			retriever = memorycore.NewLexicalIndex()
		} else {
			retriever = retainedRetriever
			retrieverIdentity = o.RetainedMemoryInput.Identity()
		}
		memory, err := memoryhandler.NewHandler(store, o.Clock, retriever, retrieverIdentity, o.Policy.ReviewPolicyIdentity(), "local-reviewer", []string{"."}, 10, 20)
		if err != nil {
			return nil, ErrInvalidSession
		}
		sanitizer := o.GenerationSanitizer
		if sanitizer == nil {
			sanitizer = review.NewFixedGenerationRequestSanitizer(o.Scanner)
		}
		var assembly *contexthandler.Handler
		if specialist.IsZero() {
			assembly, err = contexthandler.NewHandler(store, o.Clock, generationAuthority, sanitizer)
		} else {
			// The verifier still checks candidates against evidence on the
			// independent route below; it never receives the specialist text.
			assembly, err = contexthandler.NewSpecialistHandler(store, o.Clock, generationAuthority, sanitizer, specialist)
		}
		if err != nil {
			return nil, ErrInvalidSession
		}
		// The finder and the verifier see the range's commit messages as
		// untrusted stated intent, read from the same verified objects, and
		// the reviewer's note and the linked issues read with them.
		assembly, err = assembly.WithChangeIntent(commitIntentSource{objects: objects, repository: o.Repository, note: o.ReviewerNote, issues: readLinkedIssues(o.LinkedIssues), uncommitted: o.UncommittedHead})
		if err != nil {
			return nil, ErrInvalidSession
		}
		// Instruction files and intent documents come from the policy tree
		// when there is one, so commits on the reviewed branch never steer
		// their own review.
		if o.PolicyTree != (evidence.RevisionIdentity{}) {
			if assembly, err = assembly.WithPolicyTree(policyTreeSource{objects: objects, repository: o.Repository, tree: o.PolicyTree}); err != nil {
				return nil, ErrInvalidSession
			}
		}
		if o.PathFilters != nil {
			if assembly, err = assembly.WithPathFilters(o.PathFilters); err != nil {
				return nil, ErrInvalidSession
			}
		}
		if o.PathInstructions != nil {
			if assembly, err = assembly.WithPathInstructions(o.PathInstructions); err != nil {
				return nil, ErrInvalidSession
			}
		}
		if len(o.Learnings) > 0 {
			if assembly, err = assembly.WithLearnings(o.Learnings); err != nil {
				return nil, ErrInvalidSession
			}
		}
		budgetTokens := o.BudgetTokens
		if budgetTokens == nil {
			budgetTokens = routeFailures.tokens
		}
		assembly, err = assembly.WithRepositoryContext(o.IndexContext, routeContextBudget(o.Inventory, o.Policy.Budget().MaxOutputTokens(), budgetTokens))
		if err != nil {
			return nil, ErrInvalidSession
		}
		// A discussion's context is narrowed to its finding.
		if turn != nil && turn.recheck == nil {
			if assembly, err = assembly.WithFindingFocus(turn.finding.Path, turn.finding.Evidence); err != nil {
				return nil, ErrInvalidSession
			}
		}
		// They also see the repository's own check outcomes, bound to the
		// exact base and head the checks ran on.
		if o.CheckRuns != nil {
			if assembly, err = assembly.WithCheckRuns(*o.CheckRuns); err != nil {
				return nil, ErrInvalidSession
			}
		}
		var retry modelhandler.AnswerRetryGate
		if o.AnswerRetry != nil {
			retry = func(reserved uint64) bool {
				if !o.AnswerRetry(reserved) {
					return false
				}
				routeFailures.recordAnswerRetry()
				return true
			}
		}
		verificationSanitizer := o.VerificationSanitizer
		if verificationSanitizer == nil {
			verificationSanitizer = review.NewFixedVerificationRequestSanitizer(o.Scanner)
		}
		if turn != nil {
			// The saved finding, or a recheck's saved findings, stand in for
			// the finder's answer, so the generation request is never sent;
			// the checker's route is chosen independent of the route the
			// context stage authorized for it.
			authorizer := observedDiscussionAuthorizer{policyVerificationAuthority, routeFailures}
			var candidates *modelhandler.RecordedCandidateHandler
			var discussion *modelhandler.DiscussionHandler
			if turn.recheck != nil {
				candidates, err = modelhandler.NewRecordedCandidatesHandler(store, o.Clock, turn.recheck)
				if err == nil {
					discussion, err = modelhandler.NewRecheckHandler(store, dispatchers, ledger, authorizer, o.Clock, verificationSanitizer, turn.finders)
				}
			} else {
				candidates, err = modelhandler.NewRecordedCandidateHandler(store, o.Clock, turn.finding)
				if err == nil {
					discussion, err = modelhandler.NewDiscussionHandler(store, dispatchers, ledger, authorizer, o.Clock, verificationSanitizer, turn.finders, turn.discussion)
				}
			}
			if err != nil {
				return nil, ErrInvalidSession
			}
			discussion = discussion.WithAnswerRejectionObserver(routeFailures.recordAnswerProblem)
			if retry != nil {
				discussion = discussion.WithAnswerRetry(retry)
			}
			catalog, err = runtimecatalog.NewPipelineCatalog(controlplane.ReviewRunLocal, []controlplane.TaskHandler{sourceHandler, change, analysis, memory, assembly, candidates, discussion})
			if err != nil {
				return nil, ErrInvalidSession
			}
		} else {
			generation, err := modelhandler.NewGenerationHandler(store, dispatchers, ledger, o.Clock, sanitizer.ExpectedBinaryDigests())
			if err != nil {
				return nil, ErrInvalidSession
			}
			generation = generation.WithAnswerRejectionObserver(routeFailures.recordAnswerProblem)
			if retry != nil {
				generation = generation.WithAnswerRetry(retry)
			}
			verification, err := modelhandler.NewVerificationHandler(store, dispatchers, ledger, verificationAuthority, o.Clock, verificationSanitizer)
			if err != nil {
				return nil, ErrInvalidSession
			}
			verification = verification.WithAnswerRejectionObserver(routeFailures.recordAnswerProblem)
			if retry != nil {
				verification = verification.WithAnswerRetry(retry)
			}
			if o.ModelCheckFrameworks != nil {
				if checkWriter, err = modelhandler.NewCheckWriter(store, dispatchers, ledger, observedCheckAuthoringAuthorizer{policyVerificationAuthority, routeFailures}, o.Clock, verificationSanitizer, o.ModelCheckFrameworks); err != nil {
					return nil, ErrInvalidSession
				}
			}
			readiness, err := publicationhandler.NewReadinessHandler(store, diagnosticStore, o.Clock, o.Policy.ReviewPolicyIdentity(), o.Policy.Publication(), publicationScanner)
			if err != nil {
				return nil, ErrInvalidSession
			}
			catalog, err = runtimecatalog.NewPipelineCatalog(controlplane.ReviewRunLocal, []controlplane.TaskHandler{sourceHandler, change, analysis, memory, assembly, generation, verification, readiness})
			if err != nil {
				return nil, ErrInvalidSession
			}
		}
	}
	journal := controlplane.NewMemoryRunJournal()
	coordinator, err := controlplane.NewCoordinator(journal)
	if err != nil {
		return nil, ErrInvalidSession
	}
	finalizer, err := controlplane.NewRunFinalizer(journal)
	if err != nil {
		return nil, ErrInvalidSession
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return nil, ErrInvalidSession
	}
	// This nonce binds a live opened root capability, not a pathname or Git origin.
	rootID := digest("da-yu/local-root-session/v1:" + hex.EncodeToString(nonce))
	session := &Session{options: o, rootID: rootID, adapter: source.Identity(), objectStore: objects, classification: classification, catalog: catalog, store: store, diagnostics: diagnosticStore, ledger: ledger, journal: journal, coordinator: coordinator, finalizer: finalizer, issued: map[string]bool{}, admitted: map[string]bool{}, specialist: specialist, routeFailures: routeFailures, checkWriter: checkWriter, discussing: turn != nil && turn.recheck == nil, rechecking: turn != nil && turn.recheck != nil}
	if investigationPolicy != nil {
		profile, err := runtimecatalog.NewInvestigationProfileFromRuntimePolicy(o.Policy, o.Inventory, *investigationPolicy, dispatchers.Identity())
		if err != nil {
			return nil, ErrInvalidSession
		}
		configuration := runtimecatalog.InvestigationCatalogOptions{Store: store, Diagnostics: diagnosticStore, Ledger: ledger, Journal: journal, Clock: o.Clock, Dispatchers: dispatchers, Source: source, PublicationScanner: publicationScanner, PlanningRefusals: routeFailures.refused, Tokens: routeFailures.tokens}
		catalog, prototype, err := runtimecatalog.NewInvestigationPipelineCatalog(profile, configuration)
		if err != nil {
			return nil, ErrInvalidSession
		}
		session.catalog = catalog
		session.investigation = &investigationSession{profile: profile, configuration: configuration, prototype: prototype}
	}
	constructed = true
	return session, nil
}

// SpendObservation reports the model requests the session's latest run sent
// and what they may have cost, for the local usage ledger. It reads only the
// dispatch results the session already observed and carries no content.
func (s *Session) SpendObservation() SpendObservation {
	if s == nil {
		return SpendObservation{}
	}
	return s.routeFailures.spent()
}

func (s *Session) RenewalInterval() time.Duration {
	if s == nil {
		return 0
	}
	return s.options.RenewalInterval
}
func (s *Session) Prepare(ctx context.Context, scope audit.ReviewScope, hostID string, base, head evidence.RevisionIdentity) (runtimecatalog.PreparedReviewRun, error) {
	if s == nil || ctx == nil || ctx.Err() != nil {
		return runtimecatalog.PreparedReviewRun{}, ErrInvalidSession
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || s.closed {
		return runtimecatalog.PreparedReviewRun{}, ErrSessionClosed
	}
	if scope.TenantID() != s.options.TenantID || scope.RepositoryID() != s.options.RepositoryID || len(s.issued) >= 1024 {
		return runtimecatalog.PreparedReviewRun{}, ErrPreparedReviewMismatch
	}
	if s.options.ObjectStoreProfile == scm.LocalGitObjectStoreProfileLooseAndPackIndexV1 && (base.Algorithm() != s.options.ObjectAlgorithm || head.Algorithm() != s.options.ObjectAlgorithm) {
		return runtimecatalog.PreparedReviewRun{}, ErrPreparedReviewMismatch
	}
	at := s.options.Clock.Now()
	if s.options.RetainedMemoryInput != nil && validateRetainedMemory(s.options, head.Identity(), at) != nil {
		return runtimecatalog.PreparedReviewRun{}, ErrPreparedReviewMismatch
	}
	request, err := runtimecatalog.NewPreparedReviewRequest(runtimecatalog.PreparedReviewRequestOptions{Scope: scope, HostRequestIdentity: hostID, Repository: s.options.Repository, BaseRevision: base, HeadRevision: head, SourceAdapter: s.adapter, SourceRootIdentity: s.rootID, InventoryIdentity: s.options.Inventory.Identity(), RuntimePolicyIdentity: s.options.Policy.Identity(), ReviewPolicyIdentity: s.options.Policy.ReviewPolicyIdentity(), Classification: s.classification, Protection: artifact.ProtectionProcessPrivate, CreatedAt: at, Retention: s.options.Retention, Catalog: s.catalog})
	if err != nil {
		return runtimecatalog.PreparedReviewRun{}, err
	}
	prepared, err := runtimecatalog.PrepareReviewRun(ctx, request)
	if err != nil {
		return runtimecatalog.PreparedReviewRun{}, err
	}
	s.issued[prepared.RequestIdentity()] = true
	return prepared, nil
}
func (s *Session) Run(ctx context.Context, prepared runtimecatalog.PreparedReviewRun) (result Result, resultErr error) {
	if s == nil || ctx == nil || prepared.Validate() != nil {
		return Result{}, ErrPreparedReviewMismatch
	}
	s.mu.Lock()
	if s.closed || s.closing {
		s.mu.Unlock()
		return Result{}, ErrSessionClosed
	}
	if !s.issued[prepared.RequestIdentity()] {
		s.mu.Unlock()
		return Result{}, ErrPreparedReviewMismatch
	}
	scope := prepared.Plan().Scope()
	if s.admitted[scope.Identity()] {
		s.mu.Unlock()
		return Result{}, ErrReviewRunAlreadyExists
	}
	if s.active {
		s.mu.Unlock()
		return Result{}, ErrSessionBusy
	}
	if s.blocked {
		s.mu.Unlock()
		return Result{}, worker.ErrWorkerDrain
	}
	s.routeFailures.reset()
	if input := s.options.RetainedMemoryInput; input != nil && ctx.Err() == nil {
		at := s.options.Clock.Now()
		// Prepare checked the actual head; validated issued membership binds it here.
		if validateRetainedMemory(s.options, input.Scope().RefSetIdentity(), at) != nil {
			s.mu.Unlock()
			return Result{}, ErrPreparedReviewMismatch
		}
		through := at.Add(s.options.Timeout)
		for _, record := range input.Records() {
			if !time.UnixMilli(record.ValidUntilUnixMilliseconds()).After(through) {
				s.mu.Unlock()
				return Result{}, ErrPreparedReviewMismatch
			}
		}
	}
	timeout := s.options.Timeout
	if s.investigation != nil {
		timeout = min(timeout, time.Duration(s.investigation.profile.Policy().TimeoutMilliseconds())*time.Millisecond)
	}
	execution, cancel := context.WithTimeout(ctx, timeout)
	done := make(chan struct{})
	s.cancel = cancel
	s.done = done
	s.active = true
	s.admitted[scope.Identity()] = true
	if s.investigation != nil {
		s.lastInvestigationResult = Result{}
	}
	s.mu.Unlock()
	defer func() { cancel(); s.mu.Lock(); s.active = false; close(done); s.mu.Unlock() }()
	if s.investigation != nil {
		diagnostic := s.unstarted(prepared, "failed")
		diagnostic.wire.RunStatus = "unknown"
		diagnostic.wire.Limitations = append(diagnostic.wire.Limitations, "execution_state_unavailable", "unknown_final_usage")
		s.rememberInvestigationResult(diagnostic)
		defer func() { s.finishInvestigationRun(&result, &resultErr) }()
	}
	if execution.Err() != nil {
		return s.unstarted(prepared, "canceled"), nil
	}
	catalog := s.catalog
	if s.investigation != nil {
		var err error
		catalog, err = s.newInvestigationRuntime(prepared)
		if err != nil {
			return s.unstarted(prepared, "failed"), err
		}
	}
	for _, input := range prepared.Inputs() {
		if _, err := s.store.Put(execution, input, s.options.Clock.Now()); err != nil {
			if execution.Err() != nil {
				return s.unstarted(prepared, "canceled"), nil
			}
			result := s.unstarted(prepared, "failed")
			result.wire.Failure = "internal"
			if errors.Is(err, artifact.ErrStoreCapacity) {
				result = s.unstarted(prepared, "refused")
				result.wire.Failure = "resource_limit"
			}
			return result, nil
		}
	}
	if _, err := s.coordinator.Open(execution, prepared.Plan(), s.options.Clock.Now()); err != nil {
		if s.investigation != nil {
			wasCanceled := execution.Err() != nil
			cancel()
			return s.readFailedInvestigationRun(prepared, wasCanceled)
		}
		if execution.Err() != nil {
			return s.unstarted(prepared, "canceled"), nil
		}
		return Result{}, ErrInvalidSession
	}
	var runnerErr error
	if s.investigation != nil {
		runnerErr = s.activeInvestigation.StartRun(execution, prepared.Plan())
		if runnerErr != nil {
			cancel()
		}
	}
	if runnerErr == nil {
		setupFailed := false
		runnerErr = func() error {
			control, err := worker.NewLocalControl(s.journal, s.options.Clock, "local-review-worker")
			if err != nil {
				setupFailed = true
				return ErrInvalidSession
			}
			renewal := s.options.RenewalInterval
			if renewal > s.options.Timeout/2 {
				renewal = s.options.Timeout / 2
			}
			runner, err := worker.New(control, catalog.Catalog(), worker.Options{Scope: scope, PollInterval: 250 * time.Millisecond, RenewalInterval: renewal, ExecutionTimeout: s.options.Timeout})
			if err != nil {
				setupFailed = true
				return ErrInvalidSession
			}
			s.mu.Lock()
			s.runner = runner
			s.mu.Unlock()
			return runner.Run(execution)
		}()
		if setupFailed && s.investigation == nil {
			return Result{}, ErrInvalidSession
		}
		if s.investigation != nil && runnerErr != nil {
			cancel()
		}
		if errors.Is(runnerErr, worker.ErrWorkerDrain) {
			s.mu.Lock()
			s.blocked = true
			s.mu.Unlock()
			// Seal leases without touching or closing resources still held by a handler.
			// Failure to seal cannot become a success claim; callers receive ErrWorkerDrain.
			cleanup, stop := context.WithTimeout(context.Background(), time.Second)
			state, err := s.coordinator.CancelRun(cleanup, prepared.Plan(), s.options.Clock.Now())
			if s.investigation != nil && err == nil {
				result, _ = s.readResult(cleanup, prepared, state)
			}
			stop()
			return result, runnerErr
		}
	}
	// Detached context is cleanup/readback only. No handler or model receives it.
	cleanup, stop := context.WithTimeout(context.Background(), localReadbackTimeout(s.options.Timeout))
	defer stop()
	var state controlplane.ReviewRunState
	var err error
	if execution.Err() != nil {
		state, err = s.coordinator.CancelRun(cleanup, prepared.Plan(), s.options.Clock.Now())
	} else {
		state, _, err = s.finalizer.ReconcileRun(cleanup, scope, s.options.Clock.Now())
		if err == nil && state.Status() == controlplane.ReviewRunActive {
			state, err = s.coordinator.CancelRun(cleanup, prepared.Plan(), s.options.Clock.Now())
			if runnerErr == nil {
				runnerErr = ErrInvalidSession
			}
		}
	}
	if err != nil {
		if s.investigation != nil {
			wasCanceled := execution.Err() != nil
			cancel()
			return s.readFailedInvestigationRun(prepared, wasCanceled)
		}
		return Result{}, ErrInvalidSession
	}
	result, err = s.readResult(cleanup, prepared, state)
	if err != nil {
		return Result{}, err
	}
	if runnerErr != nil && (s.investigation != nil || execution.Err() == nil) {
		result.wire.Status = "failed"
		result.wire.CI = "error"
	}
	return result, nil
}

// Close never abandons a live handler's root. A failed drain requires an explicit
// later Close after the handler exits; there is no background reaper.
func (s *Session) Close(ctx context.Context) error {
	if s == nil || ctx == nil {
		return ErrInvalidSession
	}
	s.mu.Lock()
	if s.closed {
		err := s.closeErr
		s.mu.Unlock()
		return err
	}
	s.closing = true
	cancel := s.cancel
	done := s.done
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return worker.ErrWorkerDrain
		}
	}
	s.mu.Lock()
	runner := s.runner
	objectStore := s.objectStore
	s.mu.Unlock()
	if runner != nil {
		if err := runner.Wait(ctx); err != nil {
			return err
		}
	}
	if err := s.closeInvestigationResources(ctx); err != nil {
		return err
	}
	if objectStore != nil {
		if err := objectStore.Close(ctx); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.closeErr
	}
	if err := s.options.ObjectsRoot.Close(); err != nil {
		s.closeErr = ErrSessionClosed
	}
	s.closed = true
	return s.closeErr
}
func localReadbackTimeout(configured time.Duration) time.Duration {
	if configured < 2*time.Second {
		return 2 * time.Second
	}
	if configured > 30*time.Second {
		return 30 * time.Second
	}
	return configured
}
func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
func nilValue(value any) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return v.IsNil()
	}
	return false
}

func (s *Session) String() string   { return "local review session" }
func (s *Session) GoString() string { return "localreview.Session{<redacted>}" }

// validateLocalObjectLayout refuses storage formats this entrypoint cannot review.
// It never opens an alternate/indirection file or an unpinned format node.
func validateLocalObjectLayout(objects *os.Root) error {
	for _, name := range []string{"alternates", "http-alternates", "commondir", "gitdir", ".git", "objects", "HEAD", "config"} {
		if _, err := objects.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			return ErrUnsupportedSource
		}
	}
	for _, name := range []string{"pack", "info"} {
		if err := validateLocalFormatDirectory(objects, name); err != nil {
			return ErrUnsupportedSource
		}
	}
	return nil
}

func validateLocalFormatDirectory(objects *os.Root, name string) (resultErr error) {
	before, err := objects.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !before.IsDir() {
		return ErrUnsupportedSource
	}
	// Keep "/." literal: on Go 1.24 Unix, a bare OpenRoot(name) can open
	// a replaced FIFO before checking its type. A nonterminal name is opened
	// by the directory-only traversal; the final "." belongs to that pin.
	directory, err := objects.OpenRoot(name + "/.")
	if err != nil {
		return ErrUnsupportedSource
	}
	defer func() {
		if directory.Close() != nil {
			resultErr = ErrUnsupportedSource
		}
	}()
	pinned, err := directory.Stat(".")
	if err != nil || !pinned.IsDir() || !os.SameFile(before, pinned) {
		return ErrUnsupportedSource
	}
	if name == "pack" {
		// Open only the pinned directory itself, never the replaceable name.
		file, err := directory.Open(".")
		if err != nil {
			return ErrUnsupportedSource
		}
		entries, readErr := file.ReadDir(1)
		closeErr := file.Close()
		if len(entries) != 0 || !errors.Is(readErr, io.EOF) || closeErr != nil {
			return ErrUnsupportedSource
		}
	} else {
		for _, marker := range []string{"alternates", "http-alternates"} {
			if _, err := directory.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
				return ErrUnsupportedSource
			}
		}
	}
	after, err := objects.Lstat(name)
	if err != nil || !after.IsDir() || !os.SameFile(pinned, after) || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
		return ErrUnsupportedSource
	}
	return nil
}
