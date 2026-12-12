package localreview

import (
	"bytes"
	"context"
	"errors"
	"path"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/georgejieh/da-yu/audit"
	analysishandler "github.com/georgejieh/da-yu/handlers/analysis"
	"github.com/georgejieh/da-yu/internal/evidence"
	"github.com/georgejieh/da-yu/internal/pathglob"
	"github.com/georgejieh/da-yu/internal/patternhygiene"
	"github.com/georgejieh/da-yu/internal/repoconfig"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/semanticimpact"
)

// The walkthrough is a verification-led summary of a direct review, built
// deterministically from the run's own recorded artifacts: what was verified
// (the deterministic checks that ran and what the independent verifier
// confirmed or rejected), a per-file change summary from the diff and the
// semantic-impact profile, and missing verification (changed functions no
// test file references). No model writes any of it.

// Walkthrough bounds keep the result within its output limits.
const (
	maxWalkthroughFiles               = 64
	maxWalkthroughDeclarationsPerFile = 16
	maxWalkthroughDeclarations        = 128
	maxWalkthroughMissing             = 32
	maxWalkthroughNameBytes           = 256
	maxWalkthroughPathBytes           = 4096
)

// Secret-scan states: every prepared model request was scanned (with the
// receipts' totals), no model request was prepared, or a receipt could not be
// read. Local-only requests are scanned as well as remote ones.
const (
	SecretScanScanned    = "scanned"
	SecretScanNotRun     = "not_run"
	SecretScanUnreadable = "unavailable"
)

// Walkthrough is the result's walkthrough (schema version 6, direct runs).
type Walkthrough struct {
	Verified WalkthroughVerified `json:"verified"`
	Files    []WalkthroughFile   `json:"files"`
	// FilesNotListed counts changed files past the listing bound.
	FilesNotListed int `json:"files_not_listed,omitempty"`
	// FilesExcluded counts the changed files the review config left out of
	// the review, listed or not.
	FilesExcluded int `json:"files_excluded,omitempty"`
	// CandidatesExcluded counts the model's candidate findings dropped
	// because they were located in a file the review config excludes.
	CandidatesExcluded int `json:"candidates_excluded,omitempty"`
	// MissingVerification lists changed functions and methods that no test
	// file references. It is an informational class, never a defect, and
	// never changes the result's status or CI disposition.
	MissingVerification []MissingVerification `json:"missing_verification"`
	// MissingVerificationNotListed counts notes past the listing bound.
	MissingVerificationNotListed int `json:"missing_verification_not_listed,omitempty"`
	// MissingVerificationIncomplete is set when the repository index did not
	// cover every changed function, so a test it did not see may reference a
	// listed one.
	MissingVerificationIncomplete bool `json:"missing_verification_incomplete,omitempty"`
	// StatedIntent is what the change's author says it does: the subjects of
	// its commit messages. It is author-stated and unverified, never evidence;
	// absent when the run recorded no stated intent.
	StatedIntent *WalkthroughStatedIntent `json:"stated_intent,omitempty"`
	// LinkedIssues are the GitHub issues the change names or the person
	// running the review named: those read, a third party's description of
	// what was asked, and those not read with why. Absent when there were
	// none.
	LinkedIssues []WalkthroughLinkedIssue `json:"linked_issues,omitempty"`
	// LinkedIssuesNotListed counts the issues named past the listed ones.
	LinkedIssuesNotListed int `json:"linked_issues_not_listed,omitempty"`
	// Risk rates how carefully a person should read the change, and
	// ReadingOrder lists the listed files in the order to read them. Both
	// are absent in walkthroughs recorded before they existed.
	Risk         *WalkthroughRisk `json:"risk,omitempty"`
	ReadingOrder []string         `json:"reading_order,omitempty"`
}

// Stated-intent and pattern-hygiene listing bounds.
const (
	maxWalkthroughIntentSubjects   = 8
	maxWalkthroughIntentSubjectRun = 120
	maxWalkthroughHygieneItems     = 16
)

// WalkthroughStatedIntent lists commit subjects, oldest first. Subjects are
// untrusted text: control and format characters are replaced, each is cut
// at 120 characters, and renderers escape them.
type WalkthroughStatedIntent struct {
	Source    string   `json:"source"`
	Authority string   `json:"authority"`
	Subjects  []string `json:"subjects"`
	// Commits counts every commit of the range the context carried or
	// counted; SubjectsNotListed is the part of it the subjects omit.
	Commits           int `json:"commits"`
	SubjectsNotListed int `json:"subjects_not_listed,omitempty"`
	// Truncated counts messages the context carried cut, InstructionLike
	// those flagged instruction_like_text, and RangeIncomplete marks a range
	// the host could not read completely.
	Truncated       int  `json:"truncated,omitempty"`
	InstructionLike int  `json:"instruction_like,omitempty"`
	RangeIncomplete bool `json:"range_incomplete,omitempty"`
	// Note is the reviewer's note as the context carried it, on one line;
	// NoteTruncated marks a note cut to fit the source budget.
	Note          string `json:"note,omitempty"`
	NoteTruncated bool   `json:"note_truncated,omitempty"`
}

// WalkthroughPatternHygiene is the deterministic pattern-hygiene evidence of
// the run's generation context: complete counts and the items placed on its
// changed sources. A root_cause_not_fixed item is a deterministic low-severity
// note, labelled as such; it never changes status or CI disposition.
type WalkthroughPatternHygiene struct {
	State                 string                   `json:"state"`
	IncreasedAntiPatterns int                      `json:"increased_anti_patterns"`
	SpreadingAntiPatterns int                      `json:"spreading_anti_patterns"`
	Suppressions          int                      `json:"suppressions"`
	WorkaroundComments    int                      `json:"workaround_comments"`
	UnreferencedTODOs     int                      `json:"unreferenced_todos"`
	AbsoluteDirectives    int                      `json:"absolute_directives"`
	RootCauseNotes        int                      `json:"root_cause_notes"`
	UnreadDirectories     int                      `json:"unread_directories,omitempty"`
	Items                 []WalkthroughPatternItem `json:"items"`
	ItemsNotListed        int                      `json:"items_not_listed,omitempty"`
}

// WalkthroughPatternItem is one placed pattern-hygiene item.
type WalkthroughPatternItem struct {
	Kind      string `json:"kind"`
	Rule      string `json:"rule,omitempty"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	BaseCount int    `json:"base_count,omitempty"`
	HeadCount int    `json:"head_count,omitempty"`
	// Origin is always deterministic; Severity is low for a root-cause note
	// and absent for evidence.
	Origin   string `json:"origin"`
	Severity string `json:"severity,omitempty"`
}

// WalkthroughVerified is what the review verified.
type WalkthroughVerified struct {
	SecretScan     WalkthroughSecretScan     `json:"secret_scan"`
	StaticChecks   []WalkthroughStaticCheck  `json:"static_checks"`
	StyleDetection WalkthroughStyleDetection `json:"style_detection"`
	SemanticImpact WalkthroughSemanticImpact `json:"semantic_impact"`
	// PatternHygiene is absent only in walkthroughs recorded before it
	// existed; a run without a version 9 context reports it unavailable.
	PatternHygiene *WalkthroughPatternHygiene `json:"pattern_hygiene,omitempty"`
	// Context is the context manifest of the run's generation context: what
	// the repository index proposed and what the packet included or left
	// out. It is absent in walkthroughs recorded before it existed.
	Context *WalkthroughContext `json:"context,omitempty"`
	// CheckRuns is absent when the run's generation context carried no check
	// run outcomes.
	CheckRuns *WalkthroughCheckRuns `json:"check_runs,omitempty"`
	// Verifier is the independent verifier's account; absent when the run
	// recorded no verified set.
	Verifier *WalkthroughVerifier `json:"verifier,omitempty"`
	// Tokens is each model request's share of the token budget and whether
	// the checker's request carried the sources each confirmed finding cites;
	// absent when the result reports no token usage.
	Tokens *WalkthroughTokens `json:"tokens,omitempty"`
}

// WalkthroughSecretScan reports the secret scan of the run's model requests
// (see the secret-scan states). Requests counts the scan receipts: one per
// prepared request, whether or not it was then sent.
type WalkthroughSecretScan struct {
	State         string `json:"state"`
	Requests      int    `json:"requests,omitempty"`
	ScannedBytes  int    `json:"scanned_bytes,omitempty"`
	Matches       int    `json:"matches,omitempty"`
	RedactedBytes int    `json:"redacted_bytes,omitempty"`
}

// WalkthroughStaticCheck is one deterministic check of the analysis task.
type WalkthroughStaticCheck struct {
	Key          string `json:"key"`
	State        string `json:"state"`
	CheckedFiles uint32 `json:"checked_files"`
	Matches      uint32 `json:"matches"`
}

// WalkthroughStyleDetection reports declared-style detection.
type WalkthroughStyleDetection struct {
	State           string `json:"state"`
	Recommendations int    `json:"recommendations"`
	Withheld        int    `json:"withheld"`
}

// WalkthroughSemanticImpact summarizes the Go semantic-impact profile.
// References and TestReferences count the direct dependents of the changed
// definitions, and the tests among them, from the context manifest.
type WalkthroughSemanticImpact struct {
	State            string `json:"state"`
	Declarations     int    `json:"declarations"`
	PublicAPIChanges int    `json:"public_api_changes"`
	References       int    `json:"references"`
	TestReferences   int    `json:"test_references"`
	Gaps             int    `json:"gaps"`
}

// WalkthroughVerifier is the independent verifier's account of the candidates.
type WalkthroughVerifier struct {
	Candidates   uint16 `json:"candidates"`
	Verified     uint16 `json:"verified"`
	Rejected     uint16 `json:"rejected"`
	Inconclusive uint16 `json:"inconclusive"`
	Independence string `json:"independence"`
}

// WalkthroughFile is one changed file. Line counts are absent when the diff
// could not count them (binary or non-UTF-8 content, or past its bounds).
type WalkthroughFile struct {
	Path                  string                   `json:"path"`
	Change                string                   `json:"change"`
	RenamedFrom           string                   `json:"renamed_from,omitempty"`
	AddedLines            *uint32                  `json:"added_lines,omitempty"`
	RemovedLines          *uint32                  `json:"removed_lines,omitempty"`
	Declarations          []WalkthroughDeclaration `json:"declarations,omitempty"`
	DeclarationsNotListed int                      `json:"declarations_not_listed,omitempty"`
	// SemanticGap names why a Go file has no structural summary.
	SemanticGap string `json:"semantic_gap,omitempty"`
	// ExcludedBy is the paths.exclude glob of the review config that left
	// the file out of the review.
	ExcludedBy string `json:"excluded_by,omitempty"`
}

// WalkthroughDeclaration is one added, removed or changed Go declaration.
type WalkthroughDeclaration struct {
	Change          string `json:"change"`
	Kind            string `json:"kind"`
	Name            string `json:"name"`
	PublicAPIChange bool   `json:"public_api_change,omitempty"`
}

// MissingVerification is one changed function or method that no test file
// references.
type MissingVerification struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Change string `json:"change"`
}

// walkthroughInputs is what readResult recorded for the walkthrough.
type walkthroughInputs struct {
	recorded     recordedChange
	analysis     *analysishandler.Result
	lines        changeLines
	style        StyleAdvice
	receipts     []string // sanitized egress receipt artifact identities
	verifier     *WalkthroughVerifier
	receiptError bool
	// filters are the run's paths.exclude globs; excludedCandidates counts
	// the candidate findings dropped for being located in a file they match.
	filters            []string
	excludedCandidates int
	// intent, hygiene, manifest, checkRuns, the path instruction counts and
	// the learnings are read from the recorded generation context.
	intent    review.StatedIntentSummary
	hygiene   review.PatternHygieneSummary
	manifest  review.ContextManifestSummary
	checkRuns review.CheckRuns

	pathInstructions, pathInstructionsNotListed int

	learnings          []string
	learningsNotListed int
	// linkedIssues and linkedIssuesNotListed come from the session's options.
	linkedIssues          []WalkthroughLinkedIssue
	linkedIssuesNotListed int
	// tokens and specialist come from the result; confirmed counts its
	// confirmed findings and evidenceNotSent those whose verdict cites a
	// source the checker's request did not carry.
	tokens                     *TokenUsage
	specialist                 string
	confirmed, evidenceNotSent int
	// ranked, finished and sourceOmitted come from the judged result, and
	// imports from the session's index, for the risk rating and the reading
	// order.
	ranked                  []MergedFinding
	finished, sourceOmitted bool
	imports                 map[string][]string
}

// statedIntentWalkthrough lists a recorded stated intent's subjects.
func statedIntentWalkthrough(summary review.StatedIntentSummary) *WalkthroughStatedIntent {
	if !summary.Present {
		return nil
	}
	value := &WalkthroughStatedIntent{Source: "commit_messages", Authority: "author_stated_unverified", Subjects: []string{},
		Commits: summary.Commits + summary.CommitsOmitted, Truncated: summary.Truncated, InstructionLike: summary.InstructionLike, RangeIncomplete: summary.RangeIncomplete}
	for _, subject := range summary.Subjects {
		if len(value.Subjects) == maxWalkthroughIntentSubjects {
			break
		}
		if subject = displaySubject(subject); subject != "" {
			value.Subjects = append(value.Subjects, subject)
		}
	}
	value.SubjectsNotListed = value.Commits - len(value.Subjects)
	value.Note, value.NoteTruncated = displayNote(summary.Note), summary.NoteTruncated
	return value
}

// displaySubject is displayText for a commit subject: at most 120
// characters.
func displaySubject(subject string) string {
	return displayText(subject, maxWalkthroughIntentSubjectRun)
}

// displayNote is displayText for a reviewer note, with its line breaks and
// runs of white space shown as single spaces.
func displayNote(note string) string {
	return displayText(strings.Join(strings.Fields(note), " "), review.MaxReviewerNoteBytes)
}

// displayText replaces control and format characters, which could move a
// terminal cursor or hide text, and cuts the text at limit characters.
func displayText(value string, limit int) string {
	var builder strings.Builder
	runes := 0
	for _, character := range value {
		if runes == limit {
			builder.WriteString("…")
			break
		}
		if unicode.IsControl(character) || unicode.In(character, unicode.Cf) {
			character = utf8.RuneError
		}
		builder.WriteRune(character)
		runes++
	}
	return strings.TrimSpace(builder.String())
}

// patternHygieneWalkthrough reports a recorded context's pattern hygiene.
func patternHygieneWalkthrough(summary review.PatternHygieneSummary) *WalkthroughPatternHygiene {
	if !summary.Present {
		return &WalkthroughPatternHygiene{State: "unavailable", Items: []WalkthroughPatternItem{}}
	}
	counts := summary.Counts
	value := &WalkthroughPatternHygiene{State: "ran", IncreasedAntiPatterns: counts.IncreasedAntiPatterns, SpreadingAntiPatterns: counts.SpreadingAntiPatterns,
		Suppressions: counts.Suppressions, WorkaroundComments: counts.WorkaroundComments, UnreferencedTODOs: counts.UnreferencedTODOs,
		AbsoluteDirectives: counts.AbsoluteDirectives, RootCauseNotes: counts.RootCauseNotes, UnreadDirectories: summary.Unread,
		Items: []WalkthroughPatternItem{}, ItemsNotListed: summary.ItemsNotListed}
	for _, item := range summary.Items {
		if len(value.Items) == maxWalkthroughHygieneItems {
			value.ItemsNotListed++
			continue
		}
		entry := WalkthroughPatternItem{Kind: item.Kind, Rule: item.Rule, Path: item.Path, Line: item.Line, BaseCount: item.BaseCount, HeadCount: item.HeadCount, Origin: "deterministic"}
		if item.Kind == string(patternhygiene.KindRootCauseNotFixed) {
			entry.Severity = "low"
		}
		value.Items = append(value.Items, entry)
	}
	return value
}

// buildWalkthrough assembles the walkthrough from recorded artifacts. readReceipt
// reads one sanitized egress receipt's scan totals.
func buildWalkthrough(in walkthroughInputs, readReceipt func(string) (review.ScanCompletion, int, error)) *Walkthrough {
	w := &Walkthrough{Files: []WalkthroughFile{}, MissingVerification: []MissingVerification{}}
	w.Verified.StaticChecks = []WalkthroughStaticCheck{}
	w.Verified.SecretScan = secretScanSummary(in, readReceipt)
	w.Verified.StyleDetection = WalkthroughStyleDetection{State: "ran", Recommendations: len(in.style.Recommendations), Withheld: len(in.style.Withheld)}
	if in.style.Unavailable {
		w.Verified.StyleDetection = WalkthroughStyleDetection{State: "unavailable"}
	}
	w.Verified.Verifier = in.verifier
	w.Verified.SemanticImpact.State = "unavailable"
	var profile semanticimpact.Profile
	if in.analysis != nil {
		for _, check := range in.analysis.Checks() {
			w.Verified.StaticChecks = append(w.Verified.StaticChecks, WalkthroughStaticCheck{Key: check.Key(), State: check.State().String(), CheckedFiles: check.CheckedFiles(), Matches: check.MatchCount()})
		}
		profile = in.analysis.SemanticImpact()
		tests := 0
		for _, changed := range in.manifest.Changed {
			tests += changed.Tests
		}
		w.Verified.SemanticImpact = WalkthroughSemanticImpact{State: "ran", Declarations: len(profile.Declarations()), PublicAPIChanges: len(profile.PublicAPIChanges()), References: in.manifest.Dependents, TestReferences: tests, Gaps: len(profile.Gaps())}
	}
	w.Verified.Context = contextWalkthrough(in.manifest)
	if w.Verified.Context != nil {
		w.Verified.Context.PathInstructions, w.Verified.Context.PathInstructionsNotListed = in.pathInstructions, in.pathInstructionsNotListed
		w.Verified.Context.Learnings, w.Verified.Context.LearningsNotListed = in.learnings, in.learningsNotListed
	}
	w.Verified.Tokens = tokensWalkthrough(in)
	w.Files, w.FilesNotListed, w.FilesExcluded = walkthroughFiles(in.recorded, in.lines, profile, in.analysis != nil, in.filters)
	w.CandidatesExcluded = in.excludedCandidates
	if in.analysis != nil {
		w.MissingVerification, w.MissingVerificationNotListed, w.MissingVerificationIncomplete = missingVerification(profile, in.manifest)
	}
	w.Verified.PatternHygiene = patternHygieneWalkthrough(in.hygiene)
	w.Verified.CheckRuns = checkRunsWalkthrough(in.checkRuns)
	w.StatedIntent = statedIntentWalkthrough(in.intent)
	w.LinkedIssues, w.LinkedIssuesNotListed = in.linkedIssues, in.linkedIssuesNotListed
	w.Risk = walkthroughRisk(in, w)
	paths := make([]string, 0, len(w.Files))
	for _, file := range w.Files {
		paths = append(paths, file.Path)
	}
	w.ReadingOrder = readingOrder(paths, in.imports)
	return w
}

func secretScanSummary(in walkthroughInputs, readReceipt func(string) (review.ScanCompletion, int, error)) WalkthroughSecretScan {
	if in.receiptError {
		return WalkthroughSecretScan{State: SecretScanUnreadable}
	}
	if len(in.receipts) == 0 {
		// No model request was prepared, so none was scanned or sent.
		return WalkthroughSecretScan{State: SecretScanNotRun}
	}
	summary := WalkthroughSecretScan{State: SecretScanScanned}
	for _, id := range in.receipts {
		scan, redacted, err := readReceipt(id)
		if err != nil || !scan.Complete {
			return WalkthroughSecretScan{State: SecretScanUnreadable}
		}
		summary.Requests++
		summary.ScannedBytes += scan.ScannedByteCount
		summary.Matches += scan.MatchCount
		summary.RedactedBytes += redacted
	}
	return summary
}

// walkthroughFiles lists the changed files in path order: renames (a removed
// file whose exact content is an added file) as one entry, line counts from
// the change-line accounting, for Go files their changed declarations, and
// the exclude glob of each file the review config left out, which excluded
// counts.
func walkthroughFiles(recorded recordedChange, lines changeLines, profile semanticimpact.Profile, hasProfile bool, filters []string) (files []WalkthroughFile, notListed, excluded int) {
	entries := recorded.change.Entries()
	addedByDigest := map[string]string{}
	for _, entry := range entries {
		if entry.Kind() == string(evidence.RepositoryFileDeltaAdded) && entry.HeadDigest() != "" {
			if _, seen := addedByDigest[entry.HeadDigest()]; seen {
				addedByDigest[entry.HeadDigest()] = ""
			} else {
				addedByDigest[entry.HeadDigest()] = entry.Path()
			}
		}
	}
	renamedTo, renamedFrom := map[string]string{}, map[string]string{}
	for _, entry := range entries {
		if entry.Kind() != string(evidence.RepositoryFileDeltaRemoved) || entry.BaseDigest() == "" {
			continue
		}
		if target := addedByDigest[entry.BaseDigest()]; target != "" && renamedFrom[target] == "" {
			renamedTo[entry.Path()], renamedFrom[target] = target, entry.Path()
		}
	}
	declarations := map[string][]semanticimpact.Declaration{}
	gaps := map[string]string{}
	if hasProfile {
		for _, declaration := range profile.Declarations() {
			declarations[declaration.Path()] = append(declarations[declaration.Path()], declaration)
		}
		for _, gap := range profile.Gaps() {
			if path.Ext(gap.Path()) == ".go" && gaps[gap.Path()] == "" {
				gaps[gap.Path()] = string(gap.Reason())
			}
		}
	}
	files = []WalkthroughFile{}
	listedDeclarations := 0
	for _, entry := range entries {
		if renamedTo[entry.Path()] != "" {
			continue
		}
		glob, filtered := repoconfig.ExcludedBy(filters, entry.Path())
		if filtered {
			excluded++
		}
		if len(files) == maxWalkthroughFiles || len(entry.Path()) > maxWalkthroughPathBytes {
			notListed++
			continue
		}
		file := WalkthroughFile{Path: entry.Path(), Change: entry.Kind(), ExcludedBy: glob}
		if from := renamedFrom[entry.Path()]; from != "" {
			zero := uint32(0)
			file.Change, file.RenamedFrom, file.AddedLines, file.RemovedLines = "renamed", from, &zero, &zero
		} else if accounting, ok := lines.paths[entry.Path()]; ok && accounting.known {
			added, removed := accounting.added, accounting.removed
			file.AddedLines, file.RemovedLines = &added, &removed
		}
		if path.Ext(entry.Path()) == ".go" && file.Change != "renamed" {
			file.SemanticGap = gaps[entry.Path()]
			for _, declaration := range declarations[entry.Path()] {
				name := declarationName(declaration)
				if len(file.Declarations) == maxWalkthroughDeclarationsPerFile || listedDeclarations == maxWalkthroughDeclarations || len(name) > maxWalkthroughNameBytes {
					file.DeclarationsNotListed++
					continue
				}
				listedDeclarations++
				file.Declarations = append(file.Declarations, WalkthroughDeclaration{Change: string(declaration.Change()), Kind: declaration.Kind(), Name: name, PublicAPIChange: declaration.PublicAPIChange()})
			}
		}
		files = append(files, file)
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, notListed, excluded
}

// missingVerification lists added or changed functions and methods outside
// test files that no test references, in path and name order. A
// declaration is tested when a changed definition the context manifest
// places in it has a test among its dependents. Dependents are matched by
// name, so a listed function has no test reference at all, while an
// unlisted one may be referenced by a test of another definition with the
// same name. Without a complete index, or when a declaration has no placed
// definition, the list is incomplete.
func missingVerification(profile semanticimpact.Profile, manifest review.ContextManifestSummary) ([]MissingVerification, int, bool) {
	notes := []MissingVerification{}
	notListed := 0
	incomplete := !manifest.Present || manifest.State != review.ContextIndexUsed || !manifest.Complete || manifest.ChangedNotListed > 0
	if !manifest.Present || manifest.State != review.ContextIndexUsed {
		return notes, notListed, true
	}
	for _, declaration := range profile.Declarations() {
		if declaration.Kind() != "function" && declaration.Kind() != "method" || declaration.Change() == semanticimpact.ChangeRemoved || strings.HasSuffix(declaration.Path(), "_test.go") {
			continue
		}
		placed, tested := false, false
		for _, changed := range manifest.Changed {
			if changed.Path == declaration.Path() && declaration.StartLine() <= changed.Line && changed.Line <= declaration.EndLine() {
				placed, tested = true, tested || changed.Tests > 0
			}
		}
		if !placed {
			incomplete = true
			continue
		}
		if tested {
			continue
		}
		name := declarationName(declaration)
		if len(notes) == maxWalkthroughMissing || len(name) > maxWalkthroughNameBytes {
			notListed++
			continue
		}
		notes = append(notes, MissingVerification{Path: declaration.Path(), Kind: declaration.Kind(), Name: name, Change: string(declaration.Change())})
	}
	return notes, notListed, incomplete
}

// declarationName renders a declaration: a method with its receiver, such as
// "(*Calc).Divide", and anything else by its name.
func declarationName(declaration semanticimpact.Declaration) string {
	if declaration.Kind() == "method" {
		if rest, ok := strings.CutPrefix(declaration.Key(), "method:"); ok {
			if dot := strings.LastIndex(rest, "."); dot > 0 {
				return "(" + rest[:dot] + ")." + rest[dot+1:]
			}
		}
	}
	return declaration.Name()
}

// walkthroughOmittedLimitation records a walkthrough dropped because the
// result would not fit its output bound with it.
const walkthroughOmittedLimitation = "walkthrough_omitted_output_limit"

// readAnalysis reads a recorded deterministic analysis for a recorded change.
func (s *Session) readAnalysis(ctx context.Context, scope audit.ReviewScope, recorded recordedChange, analysisID string, at time.Time) (analysishandler.Result, error) {
	value, err := s.store.Get(ctx, scope, analysisID, at)
	if err != nil {
		return analysishandler.Result{}, err
	}
	analysis, err := analysishandler.ParseResultArtifact(value, recorded.artifact, recorded.base, recorded.head)
	if err != nil || analysis.ChangeIdentity() != recorded.change.Identity() {
		return analysishandler.Result{}, errInvalidWalkthrough
	}
	return analysis, nil
}

// withWalkthrough adds a direct run's walkthrough. When the result would
// exceed its JSON or text bound with it, the walkthrough is left out and the
// result records walkthrough_omitted_output_limit; it is never truncated.
func (s *Session) withWalkthrough(ctx context.Context, scope audit.ReviewScope, result Result, walk walkthroughInputs, lines changeLines) Result {
	walk.lines = lines
	if set := result.diagnostics; set.VerifiedSetIdentity() != "" {
		walk.verifier = &WalkthroughVerifier{Candidates: set.CandidateCount(), Verified: set.VerifiedCount(), Rejected: set.RejectedCount(), Inconclusive: set.InconclusiveCount(), Independence: result.wire.Independence}
	}
	readReceipt := func(id string) (review.ScanCompletion, int, error) {
		value, err := s.store.Get(ctx, scope, id, s.options.Clock.Now())
		if err != nil {
			return review.ScanCompletion{}, 0, err
		}
		receipt, err := review.ParseSanitizedEgressReceipt(value.Payload())
		if err != nil {
			return review.ScanCompletion{}, 0, err
		}
		return receipt.Initial(), receipt.RedactedByteCount(), nil
	}
	walk.tokens = result.wire.TokenUsage
	walk.linkedIssues, walk.linkedIssuesNotListed = linkedIssuesWalkthrough(s.options.LinkedIssues), s.options.LinkedIssuesNotListed
	if result.wire.Specialist != nil {
		walk.specialist = result.wire.Specialist.ProfileID
	}
	walk.finished = result.wire.RunStatus == "succeeded"
	if report, err := result.Report(); err == nil {
		walk.ranked = report.Ranked
		walk.sourceOmitted = report.HasSourceCoverage && report.SourceOmitted > 0
	}
	if source, ok := s.options.IndexContext.(ChangedFileImports); ok {
		paths := make([]string, 0, len(walk.recorded.change.Entries()))
		for _, entry := range walk.recorded.change.Entries() {
			paths = append(paths, entry.Path())
		}
		walk.imports = source.ChangedFileImports(ctx, paths)
	}
	with := result
	with.wire.Walkthrough = buildWalkthrough(walk, readReceipt)
	var text bytes.Buffer
	if _, err := EncodeResult(with); err == nil && RenderResultWithOptions(&text, with, maximalText) == nil {
		return with
	}
	result.wire.Limitations = append(append([]string{}, result.wire.Limitations...), walkthroughOmittedLimitation)
	return result
}

var errInvalidWalkthrough = errors.New("invalid walkthrough")

// clone copies the walkthrough so a report never aliases a sealed result.
func (w *Walkthrough) clone() *Walkthrough {
	if w == nil {
		return nil
	}
	value := *w
	value.Verified.StaticChecks = append([]WalkthroughStaticCheck{}, w.Verified.StaticChecks...)
	if w.Verified.Verifier != nil {
		verifier := *w.Verified.Verifier
		value.Verified.Verifier = &verifier
	}
	value.Files = make([]WalkthroughFile, 0, len(w.Files))
	for _, file := range w.Files {
		file.Declarations = append([]WalkthroughDeclaration(nil), file.Declarations...)
		if file.AddedLines != nil {
			added := *file.AddedLines
			file.AddedLines = &added
		}
		if file.RemovedLines != nil {
			removed := *file.RemovedLines
			file.RemovedLines = &removed
		}
		value.Files = append(value.Files, file)
	}
	value.MissingVerification = append([]MissingVerification{}, w.MissingVerification...)
	if w.Verified.PatternHygiene != nil {
		hygiene := *w.Verified.PatternHygiene
		hygiene.Items = append([]WalkthroughPatternItem{}, hygiene.Items...)
		value.Verified.PatternHygiene = &hygiene
	}
	if w.StatedIntent != nil {
		intent := *w.StatedIntent
		intent.Subjects = append([]string{}, intent.Subjects...)
		value.StatedIntent = &intent
	}
	value.LinkedIssues = slices.Clone(w.LinkedIssues)
	value.Verified.Context = w.Verified.Context.clone()
	value.Verified.CheckRuns = w.Verified.CheckRuns.clone()
	value.Verified.Tokens = w.Verified.Tokens.clone()
	value.Risk = w.Risk.clone()
	value.ReadingOrder = slices.Clone(w.ReadingOrder)
	return &value
}

// validate checks a parsed walkthrough's closed values and bounds.
func (w *Walkthrough) validate() error {
	if w == nil {
		return nil
	}
	if w.Files == nil || w.MissingVerification == nil || w.Verified.StaticChecks == nil || len(w.Files) > maxWalkthroughFiles || len(w.MissingVerification) > maxWalkthroughMissing || w.FilesNotListed < 0 || w.FilesExcluded < 0 || w.CandidatesExcluded < 0 || w.MissingVerificationNotListed < 0 {
		return errInvalidWalkthrough
	}
	switch w.Verified.SecretScan.State {
	case SecretScanScanned, SecretScanNotRun, SecretScanUnreadable:
	default:
		return errInvalidWalkthrough
	}
	if w.Verified.StyleDetection.State != "ran" && w.Verified.StyleDetection.State != "unavailable" || w.Verified.SemanticImpact.State != "ran" && w.Verified.SemanticImpact.State != "unavailable" || !w.Verified.Context.valid() || !w.Verified.CheckRuns.valid() || !w.Verified.Tokens.valid() {
		return errInvalidWalkthrough
	}
	text := func(value string, limit int) bool {
		return value != "" && len(value) <= limit && utf8.ValidString(value)
	}
	declarations, excluded := 0, 0
	for _, file := range w.Files {
		if file.ExcludedBy != "" {
			excluded++
		}
		switch file.Change {
		case "added", "modified", "removed", "renamed":
		default:
			return errInvalidWalkthrough
		}
		if !text(file.Path, maxWalkthroughPathBytes) || file.RenamedFrom != "" && !text(file.RenamedFrom, maxWalkthroughPathBytes) || (file.Change == "renamed") != (file.RenamedFrom != "") || len(file.Declarations) > maxWalkthroughDeclarationsPerFile || file.DeclarationsNotListed < 0 || file.ExcludedBy != "" && pathglob.ValidStrict(file.ExcludedBy) != nil {
			return errInvalidWalkthrough
		}
		for _, declaration := range file.Declarations {
			if !text(declaration.Name, maxWalkthroughNameBytes) || declaration.Change != "added" && declaration.Change != "modified" && declaration.Change != "removed" || !validDeclarationKind(declaration.Kind) {
				return errInvalidWalkthrough
			}
			declarations++
		}
	}
	for _, note := range w.MissingVerification {
		if !text(note.Path, maxWalkthroughPathBytes) || !text(note.Name, maxWalkthroughNameBytes) || note.Kind != "function" && note.Kind != "method" || note.Change != "added" && note.Change != "modified" {
			return errInvalidWalkthrough
		}
	}
	if declarations > maxWalkthroughDeclarations || excluded > w.FilesExcluded || !validHygieneWalkthrough(w.Verified.PatternHygiene, text) || !validIntentWalkthrough(w.StatedIntent) || !validLinkedIssuesWalkthrough(w.LinkedIssues, w.LinkedIssuesNotListed) || !w.Risk.valid() || !validReadingOrder(w.ReadingOrder, w.Files) {
		return errInvalidWalkthrough
	}
	return nil
}

func validHygieneWalkthrough(value *WalkthroughPatternHygiene, text func(string, int) bool) bool {
	if value == nil {
		return true
	}
	if value.State != "ran" && value.State != "unavailable" || value.Items == nil || len(value.Items) > maxWalkthroughHygieneItems || value.ItemsNotListed < 0 || value.UnreadDirectories < 0 {
		return false
	}
	for _, count := range []int{value.IncreasedAntiPatterns, value.SpreadingAntiPatterns, value.Suppressions, value.WorkaroundComments, value.UnreferencedTODOs, value.AbsoluteDirectives, value.RootCauseNotes} {
		if count < 0 || value.State == "unavailable" && count != 0 {
			return false
		}
	}
	for _, item := range value.Items {
		note := item.Kind == string(patternhygiene.KindRootCauseNotFixed)
		if !text(item.Path, maxWalkthroughPathBytes) || item.Line < 1 || item.Origin != "deterministic" || note != (item.Severity == "low") || !note && item.Severity != "" {
			return false
		}
		switch patternhygiene.Kind(item.Kind) {
		case patternhygiene.KindAntiPattern, patternhygiene.KindSuppression, patternhygiene.KindWorkaroundComment, patternhygiene.KindUnreferencedTODO, patternhygiene.KindAbsoluteDirective, patternhygiene.KindRootCauseNotFixed:
		default:
			return false
		}
	}
	return true
}

func validIntentWalkthrough(value *WalkthroughStatedIntent) bool {
	if value == nil {
		return true
	}
	if value.Source != "commit_messages" || value.Authority != "author_stated_unverified" || value.Subjects == nil || len(value.Subjects) > maxWalkthroughIntentSubjects ||
		value.Commits < len(value.Subjects) || value.SubjectsNotListed != value.Commits-len(value.Subjects) || value.Truncated < 0 || value.InstructionLike < 0 {
		return false
	}
	for _, subject := range value.Subjects {
		if subject == "" || !utf8.ValidString(subject) || utf8.RuneCountInString(subject) > maxWalkthroughIntentSubjectRun+1 || displaySubject(subject) != subject {
			return false
		}
	}
	return utf8.ValidString(value.Note) && utf8.RuneCountInString(value.Note) <= review.MaxReviewerNoteBytes && displayNote(value.Note) == value.Note
}

func validDeclarationKind(kind string) bool {
	switch kind {
	case "function", "method", "type", "var", "const":
		return true
	}
	return false
}
