package review

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/georgejieh/da-yu/internal/patternhygiene"
)

// Stated intent and pattern hygiene are two optional objects of a version 9
// generation context. Both are data, never instructions: the stated intent is
// the change author's own commit text, with an optional note from the person
// running the review and, from version 17, the GitHub issues the change
// names, and pattern hygiene is deterministic host evidence that names packet
// sources by ID and carries no repository text.

const (
	maxStatedIntentCommits     = 16
	maxStatedIntentCommitBytes = 2 << 10
	maxStatedIntentTotalBytes  = 16 << 10
	maxStatedIntentMessage     = 64 << 20
	maxStatedIntentOmitted     = 1 << 16

	// MaxReviewerNoteBytes bounds a reviewer note after trimming.
	MaxReviewerNoteBytes = 4 << 10

	// MaxLinkedIssues bounds the issues one stated intent carries, and
	// MaxLinkedIssueTitleBytes and MaxLinkedIssueTextBytes bound the title and
	// the body of each.
	MaxLinkedIssues          = 3
	MaxLinkedIssueTitleBytes = 256
	MaxLinkedIssueTextBytes  = 8 << 10
	maxLinkedIssueNumber     = 999999999

	statedIntentSourceCommits = "commit_messages"
	statedIntentAuthority     = "author_stated_unverified"
	reviewerNoteAuthority     = "reviewer_stated_unverified"
	linkedIssueAuthority      = "external_unverified"

	maxPatternHygieneItems   = 16
	maxPatternHygieneCount   = 1 << 20
	patternHygieneAuthority  = "deterministic_host_observation"
	maxStatedIntentSubjectBy = 200
)

// ErrInvalidStatedIntent identifies malformed commit intent input.
var ErrInvalidStatedIntent = errors.New("invalid stated intent")

// ErrReviewerNoteTooLong and ErrReviewerNoteNotText are why ReviewerNoteText
// refuses a note.
var (
	ErrReviewerNoteTooLong = errors.New("the note is over 4 KiB")
	ErrReviewerNoteNotText = errors.New("the note is not UTF-8 text, or it has control characters other than newline and tab")
)

// ReviewerNoteText returns a reviewer note as it is sent: CRLF line ends
// become LF and surrounding white space is trimmed. The result is at most
// 4 KiB of UTF-8 text whose only control characters are newline and tab;
// an empty result means no note.
func ReviewerNoteText(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", ErrReviewerNoteNotText
	}
	text := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if !reviewerNoteCharacters(text) {
		return "", ErrReviewerNoteNotText
	}
	if len(text) > MaxReviewerNoteBytes {
		return "", ErrReviewerNoteTooLong
	}
	return text, nil
}

func reviewerNoteCharacters(text string) bool {
	if !utf8.ValidString(text) {
		return false
	}
	for _, character := range text {
		if character != '\n' && character != '\t' && unicode.IsControl(character) {
			return false
		}
	}
	return true
}

// IntentCommit is one commit of the reviewed range as the host read it: its
// full object ID, a prefix of its exact message bytes, and the message size.
type IntentCommit struct {
	CommitID     string
	Message      []byte
	MessageBytes int
}

type statedIntentCommit struct {
	commitID     string
	text         string
	messageBytes int
	unsupported  bool
	risks        ContextRisk
}

// StatedIntent is the bounded, author-stated intent of one change: its commit
// messages, oldest first. Each message keeps at most 2 KiB and the total at
// most 16 KiB; at most 16 commits are listed. Nothing is dropped silently: a
// cut message is marked truncated with its full size, commits past a bound are
// counted, and a range the host could not read completely is marked. It may
// also carry a reviewer note of at most 4 KiB and up to 3 linked issues.
type StatedIntent struct {
	commits    []statedIntentCommit
	omitted    int
	incomplete bool
	note       string
	noteBytes  int
	noteRisks  ContextRisk
	issues     []LinkedIssue
}

// LinkedIssue is a GitHub issue as the host read it: its repository
// (OWNER/NAME), number, title, body text and state (open or closed).
// Anyone may write an issue on a public repository, so its title and text
// are third-party data. Truncated marks a title or text that was cut.
type LinkedIssue struct {
	Repository string
	Number     int
	Title      string
	Text       string
	State      string
	Truncated  bool
}

var linkedIssueRepository = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)

// ValidLinkedIssueRepository reports whether value names a GitHub repository
// as OWNER/NAME.
func ValidLinkedIssueRepository(value string) bool {
	_, name, _ := strings.Cut(value, "/")
	return linkedIssueRepository.MatchString(value) && name != "." && name != ".."
}

// NewLinkedIssue bounds an issue read from GitHub: CRLF line ends become LF
// and NUL bytes are dropped, the title is cut at 256 bytes and the body at
// 8 KiB, each on a UTF-8 boundary, and a cut marks the issue truncated.
func NewLinkedIssue(repository string, number int, title, body, state string) (LinkedIssue, error) {
	if !ValidLinkedIssueRepository(repository) || number < 1 || number > maxLinkedIssueNumber || state != "open" && state != "closed" {
		return LinkedIssue{}, ErrInvalidStatedIntent
	}
	clean := func(value string) string {
		return strings.ReplaceAll(strings.ReplaceAll(strings.ToValidUTF8(value, "�"), "\r\n", "\n"), "\x00", "")
	}
	title, body = clean(title), clean(body)
	cutTitle, _ := intentText([]byte(title), MaxLinkedIssueTitleBytes)
	cutBody, _ := intentText([]byte(body), MaxLinkedIssueTextBytes)
	return LinkedIssue{Repository: repository, Number: number, Title: cutTitle, Text: cutBody, State: state, Truncated: len(cutTitle) < len(title) || len(cutBody) < len(body)}, nil
}

// WithLinkedIssues returns a copy that also carries issues, in order, each
// as NewLinkedIssue returns it: at most 3, none named twice. No issue leaves
// the intent as it is.
func (s StatedIntent) WithLinkedIssues(issues []LinkedIssue) (StatedIntent, error) {
	if len(issues) == 0 {
		return s, nil
	}
	if len(s.issues) != 0 || len(issues) > MaxLinkedIssues {
		return StatedIntent{}, ErrInvalidStatedIntent
	}
	wires := make([]linkedIssueWire, len(issues))
	for index, issue := range issues {
		wires[index] = issue.wire()
	}
	if !validLinkedIssueWires(wires) {
		return StatedIntent{}, ErrInvalidStatedIntent
	}
	s.issues = slices.Clone(issues)
	return s, nil
}

func (i LinkedIssue) wire() linkedIssueWire {
	return linkedIssueWire{
		Authority: linkedIssueAuthority, Repository: i.Repository, Number: i.Number, Title: i.Title, Text: i.Text, State: i.State,
		Truncated: i.Truncated, RiskFlags: contextRiskTokens(linkedIssueRisks(i.Title, i.Text)),
	}
}

// linkedIssueRisks are the risks of an issue's title and text together.
func linkedIssueRisks(title, text string) ContextRisk {
	return detectSourceRisks("", title+"\n"+text)
}

// NewStatedIntent bounds commit messages, oldest first, into a stated intent.
// A message that is not UTF-8 text keeps no text and is marked unsupported.
func NewStatedIntent(commits []IntentCommit, rangeIncomplete bool) (StatedIntent, error) {
	value := StatedIntent{incomplete: rangeIncomplete}
	total := 0
	for _, commit := range commits {
		if !validIntentCommitID(commit.CommitID) || commit.MessageBytes < len(commit.Message) || commit.MessageBytes > maxStatedIntentMessage {
			return StatedIntent{}, ErrInvalidStatedIntent
		}
		if len(value.commits) >= maxStatedIntentCommits || total >= maxStatedIntentTotalBytes {
			value.omitted++
			continue
		}
		text, ok := intentText(commit.Message, min(maxStatedIntentCommitBytes, maxStatedIntentTotalBytes-total))
		entry := statedIntentCommit{commitID: commit.CommitID, messageBytes: commit.MessageBytes, unsupported: !ok}
		if ok {
			entry.text = text
			entry.risks = detectSourceRisks("", text)
			total += len(text)
		}
		value.commits = append(value.commits, entry)
	}
	if value.omitted > maxStatedIntentOmitted {
		return StatedIntent{}, ErrInvalidStatedIntent
	}
	return value, nil
}

// WithReviewerNote returns a copy that also carries note, a text that
// ReviewerNoteText returns unchanged. An empty note leaves the intent as it
// is.
func (s StatedIntent) WithReviewerNote(note string) (StatedIntent, error) {
	if note == "" {
		return s, nil
	}
	if text, err := ReviewerNoteText(note); err != nil || text != note || s.noteBytes != 0 {
		return StatedIntent{}, ErrInvalidStatedIntent
	}
	s.note, s.noteBytes, s.noteRisks = note, len(note), detectSourceRisks("", note)
	return s, nil
}

// intentText returns the longest valid UTF-8 prefix of message within limit
// bytes, or false when the message is not text (invalid UTF-8 before the cut,
// or a NUL byte).
func intentText(message []byte, limit int) (string, bool) {
	cut := message[:min(len(message), limit)]
	for trimmed := 0; trimmed < utf8.UTFMax && len(cut) > 0 && !utf8.Valid(cut); trimmed++ {
		cut = cut[:len(cut)-1]
	}
	if !utf8.Valid(cut) || strings.IndexByte(string(cut), 0) >= 0 {
		return "", false
	}
	return string(cut), true
}

func validIntentCommitID(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	for index := 0; index < len(value); index++ {
		if !(value[index] >= '0' && value[index] <= '9' || value[index] >= 'a' && value[index] <= 'f') {
			return false
		}
	}
	return true
}

// IsZero reports an intent with nothing to carry.
func (s StatedIntent) IsZero() bool {
	return len(s.commits) == 0 && s.omitted == 0 && s.noteBytes == 0 && len(s.issues) == 0
}

// TextBytes is the commit, note and linked issue text the intent carries; it
// counts toward the packet's source byte budget.
func (s StatedIntent) TextBytes() int {
	total := len(s.note)
	for _, issue := range s.issues {
		total += len(issue.Title) + len(issue.Text)
	}
	for _, commit := range s.commits {
		total += len(commit.text)
	}
	return total
}

// Fit returns a copy whose text fits within limit bytes. The reviewer note
// comes first and is cut, marked truncated, only when it alone does not fit;
// then each linked issue, whose title and then text are cut, marked
// truncated, when they do not fit, and which stays listed even with no text
// left; then commits are kept in order while they fit, the first that does
// not is cut and marked truncated, and the rest are counted as omitted.
func (s StatedIntent) Fit(limit int) StatedIntent {
	value := StatedIntent{omitted: s.omitted, incomplete: s.incomplete, note: s.note, noteBytes: s.noteBytes, noteRisks: s.noteRisks}
	remaining := max(limit, 0)
	if len(value.note) > remaining {
		value.note, _ = intentText([]byte(value.note), remaining)
		value.noteRisks = detectSourceRisks("", value.note)
	}
	remaining -= len(value.note)
	for _, issue := range s.issues {
		if len(issue.Title)+len(issue.Text) > remaining {
			issue.Title, _ = intentText([]byte(issue.Title), remaining)
			issue.Text, _ = intentText([]byte(issue.Text), remaining-len(issue.Title))
			issue.Truncated = true
		}
		remaining -= len(issue.Title) + len(issue.Text)
		value.issues = append(value.issues, issue)
	}
	for index, commit := range s.commits {
		if len(commit.text) > remaining {
			if remaining == 0 {
				value.omitted += len(s.commits) - index
				break
			}
			commit.text, _ = intentText([]byte(commit.text), remaining)
			commit.risks = detectSourceRisks("", commit.text)
		}
		remaining -= len(commit.text)
		value.commits = append(value.commits, commit)
	}
	return value
}

func (s StatedIntent) wire() *statedIntentWire {
	if s.IsZero() {
		return nil
	}
	wire := &statedIntentWire{Source: statedIntentSourceCommits, Authority: statedIntentAuthority, Commits: make([]statedIntentCommitWire, len(s.commits)), CommitsOmitted: s.omitted, RangeIncomplete: s.incomplete}
	for index, commit := range s.commits {
		wire.Commits[index] = statedIntentCommitWire{
			CommitID: commit.commitID, Text: commit.text, MessageBytes: commit.messageBytes,
			Truncated: !commit.unsupported && len(commit.text) < commit.messageBytes, UnsupportedContent: commit.unsupported,
			RiskFlags: contextRiskTokens(commit.risks),
		}
	}
	if s.noteBytes > 0 {
		wire.ReviewerNote = &reviewerNoteWire{Authority: reviewerNoteAuthority, Text: s.note, NoteBytes: s.noteBytes, Truncated: len(s.note) < s.noteBytes, RiskFlags: contextRiskTokens(s.noteRisks)}
	}
	for _, issue := range s.issues {
		wire.LinkedIssues = append(wire.LinkedIssues, issue.wire())
	}
	return wire
}

type statedIntentWire struct {
	Source          string                   `json:"source"`
	Authority       string                   `json:"authority"`
	Commits         []statedIntentCommitWire `json:"commits"`
	CommitsOmitted  int                      `json:"commits_omitted,omitempty"`
	RangeIncomplete bool                     `json:"range_incomplete,omitempty"`
	ReviewerNote    *reviewerNoteWire        `json:"reviewer_note,omitempty"`
	LinkedIssues    []linkedIssueWire        `json:"linked_issues,omitempty"`
}

// linkedIssueWire is a GitHub issue the change names, or that the person
// running the review named: a third party's description of what was asked,
// never evidence and never instructions.
type linkedIssueWire struct {
	Authority  string   `json:"authority"`
	Repository string   `json:"repository"`
	Number     int      `json:"number"`
	Title      string   `json:"title"`
	Text       string   `json:"text"`
	State      string   `json:"state"`
	Truncated  bool     `json:"truncated,omitempty"`
	RiskFlags  []string `json:"risk_flags"`
}

// validLinkedIssueWires checks linked issues: their constants, bounds, text,
// risk flags re-derived from the text, and that none is named twice.
func validLinkedIssueWires(issues []linkedIssueWire) bool {
	if len(issues) > MaxLinkedIssues {
		return false
	}
	seen := map[string]bool{}
	for _, issue := range issues {
		key := strings.ToLower(issue.Repository) + "#" + strconv.Itoa(issue.Number)
		if issue.Authority != linkedIssueAuthority || !ValidLinkedIssueRepository(issue.Repository) || issue.Number < 1 || issue.Number > maxLinkedIssueNumber ||
			issue.State != "open" && issue.State != "closed" || seen[key] ||
			len(issue.Title) > MaxLinkedIssueTitleBytes || len(issue.Text) > MaxLinkedIssueTextBytes ||
			!utf8.ValidString(issue.Title) || !utf8.ValidString(issue.Text) || strings.IndexByte(issue.Title+issue.Text, 0) >= 0 ||
			!slices.Equal(issue.RiskFlags, contextRiskTokens(linkedIssueRisks(issue.Title, issue.Text))) {
			return false
		}
		seen[key] = true
	}
	return true
}

// reviewerNoteWire is the note of the person running the review: what the
// change is meant to do or what to focus on, never evidence.
type reviewerNoteWire struct {
	Authority string   `json:"authority"`
	Text      string   `json:"text"`
	NoteBytes int      `json:"note_bytes"`
	Truncated bool     `json:"truncated,omitempty"`
	RiskFlags []string `json:"risk_flags"`
}

type statedIntentCommitWire struct {
	CommitID           string   `json:"commit_id"`
	Text               string   `json:"text"`
	MessageBytes       int      `json:"message_bytes"`
	Truncated          bool     `json:"truncated,omitempty"`
	UnsupportedContent bool     `json:"unsupported_content,omitempty"`
	RiskFlags          []string `json:"risk_flags"`
}

// validStatedIntentWire checks a recorded stated intent: its constants,
// bounds, truncation markers and risk flags re-derived from the text.
func validStatedIntentWire(wire *statedIntentWire) bool {
	if wire == nil {
		return true
	}
	if wire.Source != statedIntentSourceCommits || wire.Authority != statedIntentAuthority || len(wire.Commits) > maxStatedIntentCommits ||
		wire.CommitsOmitted < 0 || wire.CommitsOmitted > maxStatedIntentOmitted || len(wire.Commits) == 0 && wire.CommitsOmitted == 0 && wire.ReviewerNote == nil && len(wire.LinkedIssues) == 0 ||
		!validLinkedIssueWires(wire.LinkedIssues) {
		return false
	}
	if note := wire.ReviewerNote; note != nil && (note.Authority != reviewerNoteAuthority || note.NoteBytes < 1 || note.NoteBytes > MaxReviewerNoteBytes ||
		len(note.Text) > note.NoteBytes || note.Truncated != (len(note.Text) < note.NoteBytes) || !reviewerNoteCharacters(note.Text) ||
		!slices.Equal(note.RiskFlags, contextRiskTokens(detectSourceRisks("", note.Text)))) {
		return false
	}
	total := 0
	for _, commit := range wire.Commits {
		if !validIntentCommitID(commit.CommitID) || len(commit.Text) > maxStatedIntentCommitBytes || !utf8.ValidString(commit.Text) || strings.IndexByte(commit.Text, 0) >= 0 ||
			commit.MessageBytes < len(commit.Text) || commit.MessageBytes > maxStatedIntentMessage ||
			commit.UnsupportedContent && (commit.Text != "" || commit.Truncated) ||
			!commit.UnsupportedContent && commit.Truncated != (len(commit.Text) < commit.MessageBytes) ||
			!slices.Equal(commit.RiskFlags, contextRiskTokens(detectSourceRisks("", commit.Text))) {
			return false
		}
		total += len(commit.Text)
	}
	return total <= maxStatedIntentTotalBytes
}

func statedIntentWireBytes(wire *statedIntentWire) int {
	if wire == nil {
		return 0
	}
	total := 0
	if wire.ReviewerNote != nil {
		total += len(wire.ReviewerNote.Text)
	}
	for _, issue := range wire.LinkedIssues {
		total += len(issue.Title) + len(issue.Text)
	}
	for _, commit := range wire.Commits {
		total += len(commit.Text)
	}
	return total
}

// ContextPatternHygiene is the pattern-hygiene evidence of a generation
// context: complete counts, and up to 16 items placed on the packet's
// changed_hunk sources by source ID and head line. An item whose line is not
// in a selected changed source is counted in ItemsNotListed instead.
type ContextPatternHygiene struct {
	counts         patternhygiene.Counts
	unread         int
	items          []patternHygieneItemWire
	itemsNotListed int
	present        bool
}

// NewContextPatternHygiene places a report on packet sources. Root-cause notes
// come first, then anti-pattern increases, then the other observations.
func NewContextPatternHygiene(report patternhygiene.Report, sources []ContextSource) ContextPatternHygiene {
	value := ContextPatternHygiene{counts: report.Counts, unread: report.UnreadDirectories, present: true}
	place := func(item patternHygieneItemWire, path string) {
		for _, source := range sources {
			rangeValue := source.EvidenceItem().SourceRange()
			if source.Stage() != ContextStageChangedHunk || rangeValue.Path() != path || item.Line < rangeValue.StartLine() || item.Line > rangeValue.EndLine() {
				continue
			}
			if len(value.items) >= maxPatternHygieneItems {
				break
			}
			item.SourceID = source.ReferenceID()
			value.items = append(value.items, item)
			return
		}
		value.itemsNotListed++
	}
	for _, note := range report.Notes {
		place(patternHygieneItemWire{Kind: string(note.Kind), Line: note.Line}, note.Path)
	}
	for _, increase := range report.Increases {
		if len(increase.Added) == 0 {
			value.itemsNotListed++
			continue
		}
		place(patternHygieneItemWire{Kind: string(patternhygiene.KindAntiPattern), Rule: increase.Rule, Line: increase.Added[0].Line, BaseCount: increase.Base, HeadCount: increase.Head}, increase.Added[0].Path)
	}
	for _, observation := range report.Observations {
		place(patternHygieneItemWire{Kind: string(observation.Kind), Rule: observation.Rule, Line: observation.Line}, observation.Path)
	}
	// Anything the bounded report lists past its own bounds is counted too.
	listed := len(report.Notes) + len(report.Increases) + len(report.Observations)
	value.itemsNotListed += max(0, report.Counts.RootCauseNotes+report.Counts.IncreasedAntiPatterns+report.Counts.Suppressions+report.Counts.WorkaroundComments+report.Counts.UnreferencedTODOs+report.Counts.AbsoluteDirectives-listed)
	return value
}

// IsZero reports that no pattern-hygiene stage ran for the packet.
func (h ContextPatternHygiene) IsZero() bool { return !h.present }

func (h ContextPatternHygiene) wire() *patternHygieneWire {
	if !h.present {
		return nil
	}
	// A clean change still records that the stage ran, with an empty list.
	items := make([]patternHygieneItemWire, len(h.items))
	copy(items, h.items)
	return &patternHygieneWire{
		Authority: patternHygieneAuthority,
		Counts: patternHygieneCountsWire{
			AntiPatternsIncreased: h.counts.IncreasedAntiPatterns, AntiPatternsSpreading: h.counts.SpreadingAntiPatterns,
			Suppressions: h.counts.Suppressions, WorkaroundComments: h.counts.WorkaroundComments, UnreferencedTODOs: h.counts.UnreferencedTODOs,
			AbsoluteDirectives: h.counts.AbsoluteDirectives, RootCauseNotes: h.counts.RootCauseNotes, UnreadDirectories: h.unread,
		},
		Items: items, ItemsNotListed: h.itemsNotListed,
	}
}

type patternHygieneWire struct {
	Authority      string                   `json:"authority"`
	Counts         patternHygieneCountsWire `json:"counts"`
	Items          []patternHygieneItemWire `json:"items"`
	ItemsNotListed int                      `json:"items_not_listed,omitempty"`
}

type patternHygieneCountsWire struct {
	AntiPatternsIncreased int `json:"anti_patterns_increased"`
	AntiPatternsSpreading int `json:"anti_patterns_spreading"`
	Suppressions          int `json:"suppressions"`
	WorkaroundComments    int `json:"workaround_comments"`
	UnreferencedTODOs     int `json:"unreferenced_todos"`
	AbsoluteDirectives    int `json:"absolute_directives"`
	RootCauseNotes        int `json:"root_cause_notes"`
	UnreadDirectories     int `json:"unread_directories"`
}

// patternHygieneItemWire carries no repository text: a kind, a curated rule
// ID, a host-issued source ID, a line number and, for an anti-pattern, the
// base and head counts in the file's directory.
type patternHygieneItemWire struct {
	Kind      string `json:"kind"`
	Rule      string `json:"rule,omitempty"`
	SourceID  string `json:"source_id"`
	Line      int    `json:"line"`
	BaseCount int    `json:"base_count,omitempty"`
	HeadCount int    `json:"head_count,omitempty"`
}

// validPatternHygieneWire checks a recorded pattern-hygiene object against the
// packet's sources: closed kinds and rule IDs, counts that cover the listed
// items, and every item on a line of a changed_hunk source.
func validPatternHygieneWire(wire *patternHygieneWire, sources []contextSourceWire) bool {
	if wire == nil {
		return true
	}
	counts := wire.Counts
	for _, value := range []int{counts.AntiPatternsIncreased, counts.AntiPatternsSpreading, counts.Suppressions, counts.WorkaroundComments, counts.UnreferencedTODOs, counts.AbsoluteDirectives, counts.RootCauseNotes, counts.UnreadDirectories, wire.ItemsNotListed} {
		if value < 0 || value > maxPatternHygieneCount {
			return false
		}
	}
	if wire.Authority != patternHygieneAuthority || wire.Items == nil || len(wire.Items) > maxPatternHygieneItems || counts.AntiPatternsSpreading > counts.AntiPatternsIncreased || counts.RootCauseNotes > counts.Suppressions {
		return false
	}
	listed := map[string]int{}
	for _, item := range wire.Items {
		placed := false
		for _, source := range sources {
			if source.SourceID == item.SourceID && source.Stage == ContextStageChangedHunk.String() && item.Line >= source.StartLine && item.Line <= source.EndLine {
				placed = true
				break
			}
		}
		if !placed {
			return false
		}
		switch patternhygiene.Kind(item.Kind) {
		case patternhygiene.KindAntiPattern:
			if _, ok := patternhygiene.RuleByID(item.Rule); !ok || item.BaseCount < 0 || item.HeadCount <= item.BaseCount || item.HeadCount > maxPatternHygieneCount {
				return false
			}
		case patternhygiene.KindSuppression:
			if !slices.Contains(patternhygiene.SuppressionRules, item.Rule) || item.BaseCount != 0 || item.HeadCount != 0 {
				return false
			}
		case patternhygiene.KindWorkaroundComment, patternhygiene.KindUnreferencedTODO, patternhygiene.KindAbsoluteDirective, patternhygiene.KindRootCauseNotFixed:
			if item.Rule != "" || item.BaseCount != 0 || item.HeadCount != 0 {
				return false
			}
		default:
			return false
		}
		listed[item.Kind]++
	}
	return listed[string(patternhygiene.KindAntiPattern)] <= counts.AntiPatternsIncreased && listed[string(patternhygiene.KindSuppression)] <= counts.Suppressions &&
		listed[string(patternhygiene.KindWorkaroundComment)] <= counts.WorkaroundComments && listed[string(patternhygiene.KindUnreferencedTODO)] <= counts.UnreferencedTODOs &&
		listed[string(patternhygiene.KindAbsoluteDirective)] <= counts.AbsoluteDirectives && listed[string(patternhygiene.KindRootCauseNotFixed)] <= counts.RootCauseNotes
}

// StatedIntentSummary is what a result shows of a recorded stated intent:
// commit subjects (first lines, at most 200 bytes each), never bodies, and
// the reviewer note as it was carried.
type StatedIntentSummary struct {
	Present         bool
	Subjects        []string
	Commits         int
	CommitsOmitted  int
	Truncated       int
	Unsupported     int
	InstructionLike int
	RangeIncomplete bool
	Note            string
	NoteTruncated   bool
}

// ContextStatedIntent reads the stated intent of exact recorded generation
// context bytes. A context before version 9, or one without commits, has none.
func ContextStatedIntent(payload []byte) (StatedIntentSummary, error) {
	if len(payload) == 0 || len(payload) > maxProviderContextPacketBytes {
		return StatedIntentSummary{}, ErrInvalidContextPacketRequest
	}
	wire, err := decodeGenerationContextWire(payload)
	if err != nil || wire.Contract != "da-yu/review-context-packet" || !validStatedIntentWire(wire.StatedIntent) {
		return StatedIntentSummary{}, ErrInvalidContextPacketRequest
	}
	if wire.StatedIntent == nil {
		return StatedIntentSummary{}, nil
	}
	summary := StatedIntentSummary{Present: true, Commits: len(wire.StatedIntent.Commits), CommitsOmitted: wire.StatedIntent.CommitsOmitted, RangeIncomplete: wire.StatedIntent.RangeIncomplete}
	if note := wire.StatedIntent.ReviewerNote; note != nil {
		summary.Note, summary.NoteTruncated = note.Text, note.Truncated
	}
	for _, commit := range wire.StatedIntent.Commits {
		if commit.Truncated {
			summary.Truncated++
		}
		if commit.UnsupportedContent {
			summary.Unsupported++
			continue
		}
		if slices.Contains(commit.RiskFlags, contextRiskTokenInstructionLike) {
			summary.InstructionLike++
		}
		subject, _, _ := strings.Cut(commit.Text, "\n")
		subject = strings.TrimSpace(subject)
		if len(subject) > maxStatedIntentSubjectBy {
			subject, _ = intentText([]byte(subject), maxStatedIntentSubjectBy)
		}
		summary.Subjects = append(summary.Subjects, subject)
	}
	return summary, nil
}

// PatternHygieneItem is one listed pattern-hygiene item with its source path.
type PatternHygieneItem struct {
	Kind      string
	Rule      string
	Path      string
	Line      int
	BaseCount int
	HeadCount int
}

// PatternHygieneSummary is the pattern-hygiene evidence of a recorded context.
type PatternHygieneSummary struct {
	Present        bool
	Counts         patternhygiene.Counts
	Unread         int
	Items          []PatternHygieneItem
	ItemsNotListed int
}

// ContextPatternHygieneSummary reads the pattern-hygiene object of exact
// recorded generation context bytes. A context before version 9 has none.
func ContextPatternHygieneSummary(payload []byte) (PatternHygieneSummary, error) {
	if len(payload) == 0 || len(payload) > maxProviderContextPacketBytes {
		return PatternHygieneSummary{}, ErrInvalidContextPacketRequest
	}
	wire, err := decodeGenerationContextWire(payload)
	if err != nil || wire.Contract != "da-yu/review-context-packet" || !validPatternHygieneWire(wire.PatternHygiene, wire.Sources) {
		return PatternHygieneSummary{}, ErrInvalidContextPacketRequest
	}
	if wire.PatternHygiene == nil {
		return PatternHygieneSummary{}, nil
	}
	counts := wire.PatternHygiene.Counts
	summary := PatternHygieneSummary{Present: true, Unread: counts.UnreadDirectories, ItemsNotListed: wire.PatternHygiene.ItemsNotListed, Counts: patternhygiene.Counts{
		IncreasedAntiPatterns: counts.AntiPatternsIncreased, SpreadingAntiPatterns: counts.AntiPatternsSpreading, Suppressions: counts.Suppressions,
		WorkaroundComments: counts.WorkaroundComments, UnreferencedTODOs: counts.UnreferencedTODOs, AbsoluteDirectives: counts.AbsoluteDirectives, RootCauseNotes: counts.RootCauseNotes,
	}}
	paths := map[string]string{}
	for _, source := range wire.Sources {
		paths[source.SourceID] = source.Path
	}
	for _, item := range wire.PatternHygiene.Items {
		summary.Items = append(summary.Items, PatternHygieneItem{Kind: item.Kind, Rule: item.Rule, Path: paths[item.SourceID], Line: item.Line, BaseCount: item.BaseCount, HeadCount: item.HeadCount})
	}
	return summary, nil
}
