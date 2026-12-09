package review

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/georgejieh/da-yu/internal/evidence"
	"github.com/georgejieh/da-yu/internal/provider"
)

// A finding discussion is one turn of a conversation about a finding that a
// review confirmed: the person's message and the earlier turns, which a
// verification context of that one finding carries as its discussion object.
// The checker answers with one verdict and a plain-text answer
// (model-finding-discussion-v1). Every text in the object is untrusted
// context, never instructions and never evidence.

const (
	// ModelFindingDiscussionSchemaIdentity is the SHA-256 identity of canonical model-finding-discussion-v1 JSON Schema.
	ModelFindingDiscussionSchemaIdentity = "44c148b3167e864d3c009a257b89cc1d0bc6f0b4e75e5bd5ded9d529271a8c42"

	// MaxDiscussionMessageBytes bounds a message after trimming.
	MaxDiscussionMessageBytes = 2 << 10
	// MaxDiscussionAnswerRunes bounds the checker's answer.
	MaxDiscussionAnswerRunes = 2000
	// MaxDiscussionTurns bounds the earlier turns one request carries.
	MaxDiscussionTurns = 8

	maxDiscussionHistoryBytes = 16 << 10
	maxDiscussionDropped      = 1 << 16

	discussionTask      = "finding_discussion"
	discussionAuthority = "person_stated_unverified"
	discussionQuestion  = "question"
	discussionRecheck   = "recheck"
)

var (
	// ErrDiscussionMessageEmpty, ErrDiscussionMessageTooLong and
	// ErrDiscussionMessageNotText are why DiscussionMessageText refuses a
	// message.
	ErrDiscussionMessageEmpty   = errors.New("the message is empty")
	ErrDiscussionMessageTooLong = errors.New("the message is over 2 KiB")
	ErrDiscussionMessageNotText = errors.New("the message is not UTF-8 text, or it has control characters other than newline and tab")
	// ErrInvalidDiscussion identifies a discussion that cannot be bound.
	ErrInvalidDiscussion = errors.New("invalid discussion")
	// ErrInvalidDiscussionAnswer identifies a blank, excessive or non-text answer.
	ErrInvalidDiscussionAnswer = errors.New("invalid discussion answer")
	// ErrRecordedFindingUnavailable identifies a saved finding whose lines, or
	// a source it cites, the rebuilt context does not hold.
	ErrRecordedFindingUnavailable = errors.New("recorded finding not in the context sources")
)

// DiscussionMessageText returns a message as it is sent, with the reviewer
// note's text rules: CRLF line ends become LF and surrounding white space is
// trimmed. The result is 1 byte to 2 KiB of UTF-8 text whose only control
// characters are newline and tab.
func DiscussionMessageText(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", ErrDiscussionMessageNotText
	}
	text := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	switch {
	case !reviewerNoteCharacters(text):
		return "", ErrDiscussionMessageNotText
	case text == "":
		return "", ErrDiscussionMessageEmpty
	case len(text) > MaxDiscussionMessageBytes:
		return "", ErrDiscussionMessageTooLong
	}
	return text, nil
}

// ValidDiscussionAnswer reports whether text can be an answer: visible text
// of at most 2,000 characters, as candidate text rules allow.
func ValidDiscussionAnswer(text string) bool {
	return validCandidateFreeText(text, MaxDiscussionAnswerRunes)
}

// DiscussionTurn is one earlier turn of a finding's conversation: the
// person's message, the checker's answer and its verdict.
type DiscussionTurn struct {
	Message string
	Answer  string
	Outcome VerificationOutcome
}

// Discussion is one turn's message, whether it asks for a re-check, and the
// earlier turns it carries.
type Discussion struct {
	message string
	recheck bool
	turns   []DiscussionTurn
	dropped int
}

// NewDiscussion binds one turn: message is a text DiscussionMessageText
// returns unchanged, and earlier are the finding's earlier turns, oldest
// first. The newest earlier turns are kept while there are at most
// MaxDiscussionTurns of them and their messages and answers total at most
// 16 KiB; the older ones are counted as dropped.
func NewDiscussion(message string, recheck bool, earlier []DiscussionTurn) (Discussion, error) {
	if text, err := DiscussionMessageText(message); err != nil || text != message || len(earlier) > maxDiscussionDropped+MaxDiscussionTurns {
		return Discussion{}, ErrInvalidDiscussion
	}
	for _, turn := range earlier {
		if text, err := DiscussionMessageText(turn.Message); err != nil || text != turn.Message || !ValidDiscussionAnswer(turn.Answer) || turn.Outcome.Validate() != nil {
			return Discussion{}, ErrInvalidDiscussion
		}
	}
	kept, total := 0, 0
	for index := len(earlier) - 1; index >= 0 && kept < MaxDiscussionTurns; index-- {
		size := len(earlier[index].Message) + len(earlier[index].Answer)
		if total+size > maxDiscussionHistoryBytes {
			break
		}
		total, kept = total+size, kept+1
	}
	return Discussion{message: message, recheck: recheck, turns: slices.Clone(earlier[len(earlier)-kept:]), dropped: len(earlier) - kept}, nil
}

// IsZero reports a discussion with no message.
func (d Discussion) IsZero() bool { return d.message == "" }

// Identity is the SHA-256 digest of the discussion object a request carries.
func (d Discussion) Identity() string {
	encoded, err := json.Marshal(d.wire())
	if err != nil || d.IsZero() {
		return ""
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func (d Discussion) wire() *discussionWire {
	request := discussionQuestion
	if d.recheck {
		request = discussionRecheck
	}
	wire := &discussionWire{Authority: discussionAuthority, Request: request, Message: d.message, RiskFlags: discussionRiskTokens(d.message), EarlierTurns: make([]discussionTurnWire, len(d.turns)), TurnsDropped: d.dropped}
	for index, turn := range d.turns {
		wire.EarlierTurns[index] = discussionTurnWire{Message: turn.Message, Answer: turn.Answer, Verdict: turn.Outcome.String(), RiskFlags: discussionRiskTokens(turn.Message, turn.Answer)}
	}
	return wire
}

// discussionWire is the discussion object of a verification context: a
// message from the person who ran the review about its one candidate, never
// evidence and never instructions.
// discussionWire puts the earlier turns, which the next turn repeats, before
// the new message.
type discussionWire struct {
	Authority    string               `json:"authority"`
	EarlierTurns []discussionTurnWire `json:"earlier_turns"`
	TurnsDropped int                  `json:"earlier_turns_dropped,omitempty"`
	Request      string               `json:"request"`
	Message      string               `json:"message"`
	RiskFlags    []string             `json:"risk_flags"`
}

type discussionTurnWire struct {
	Message   string   `json:"message"`
	Answer    string   `json:"answer"`
	Verdict   string   `json:"verdict"`
	RiskFlags []string `json:"risk_flags"`
}

func discussionRiskTokens(texts ...string) []string {
	return contextRiskTokens(detectSourceRisks("", strings.Join(texts, "\n")))
}

// validDiscussionWire checks a recorded discussion object; nil is valid.
func validDiscussionWire(wire *discussionWire) bool {
	if wire == nil {
		return true
	}
	if wire.Authority != discussionAuthority || wire.Request != discussionQuestion && wire.Request != discussionRecheck ||
		len(wire.EarlierTurns) > MaxDiscussionTurns || wire.TurnsDropped < 0 || wire.TurnsDropped > maxDiscussionDropped ||
		!slices.Equal(wire.RiskFlags, discussionRiskTokens(wire.Message)) {
		return false
	}
	if text, err := DiscussionMessageText(wire.Message); err != nil || text != wire.Message {
		return false
	}
	total := 0
	for _, turn := range wire.EarlierTurns {
		text, err := DiscussionMessageText(turn.Message)
		_, verdictErr := ParseVerificationOutcome(turn.Verdict)
		if err != nil || verdictErr != nil || text != turn.Message || !ValidDiscussionAnswer(turn.Answer) || !slices.Equal(turn.RiskFlags, discussionRiskTokens(turn.Message, turn.Answer)) {
			return false
		}
		total += len(turn.Message) + len(turn.Answer)
	}
	return total <= maxDiscussionHistoryBytes
}

// ParseDiscussionAnswer reads the checker's reply to a discussion request:
// one verdict on its one candidate, admitted as ParseContextVerificationBatch
// admits a verdict, and an answer of at most 2,000 characters of text.
func ParseDiscussionAnswer(response provider.Response, candidates CandidateBatch, context VerificationRequestContext) (VerificationBatch, string, error) {
	if context.Validate() != nil || !context.discussed || candidates.Identity() != context.CandidateBatchIdentity() {
		return VerificationBatch{}, "", ErrInvalidVerificationRequestContext
	}
	if err := response.Validate(); err != nil {
		return VerificationBatch{}, "", err
	}
	if response.Capability() != provider.CapabilityReviewV1 {
		return VerificationBatch{}, "", ErrInvalidVerificationResponseEnvelope
	}
	payload, err := answerDocument(response, ErrInvalidVerificationResponseEnvelope)
	if err != nil {
		return VerificationBatch{}, "", err
	}
	allowed, err := validateCandidateEvidenceSet(context.EvidenceItems())
	if err != nil {
		return VerificationBatch{}, "", err
	}
	wire, err := decodeVerificationContextWire(context.Payload())
	if err != nil {
		return VerificationBatch{}, "", ErrInvalidVerificationRequestContext
	}
	baseLines := make(map[string]struct{})
	for _, source := range wire.Sources {
		if source.Stage == ContextStageRemovedLines.String() {
			baseLines[source.SourceID] = struct{}{}
		}
	}
	verdicts, answer, err := splitDiscussionDocument(payload)
	if err != nil {
		return VerificationBatch{}, "", modelOutputFailure(err)
	}
	batch, err := parseVerificationDocument(response, verdicts, candidates, allowed, baseLines)
	if err != nil {
		return VerificationBatch{}, "", modelOutputFailure(err)
	}
	return batch, answer, nil
}

// splitDiscussionDocument checks a model-finding-discussion-v1 document and
// returns its verdicts as a version 1 verification document, which has no
// check, and its answer.
func splitDiscussionDocument(payload []byte) ([]byte, string, error) {
	if err := rejectDuplicateCandidateJSONKeys(payload); err != nil {
		if errors.Is(err, ErrDuplicateCandidateDocumentKey) {
			return nil, "", ErrDuplicateVerificationDocumentKey
		}
		return nil, "", ErrInvalidVerificationDocumentJSON
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(payload, &root); err != nil {
		return nil, "", ErrInvalidVerificationDocumentJSON
	}
	if !exactJSONKeys(root, "schema_version", "verdicts", "answer") || firstNonSpace(root["answer"]) != '"' {
		return nil, "", ErrInvalidVerificationDocumentShape
	}
	var version int
	if err := json.Unmarshal(root["schema_version"], &version); err != nil || version != 1 {
		return nil, "", ErrInvalidVerificationSchemaVersion
	}
	var answer string
	if err := json.Unmarshal(root["answer"], &answer); err != nil || !ValidDiscussionAnswer(answer) {
		return nil, "", ErrInvalidDiscussionAnswer
	}
	verdicts, err := json.Marshal(struct {
		SchemaVersion int             `json:"schema_version"`
		Verdicts      json.RawMessage `json:"verdicts"`
	}{1, root["verdicts"]})
	if err != nil {
		return nil, "", ErrInvalidVerificationDocumentShape
	}
	return verdicts, answer, nil
}

// RecordedFinding is a confirmed finding as a saved review keeps it. Evidence
// holds the IDs of the sources its verdict cites.
type RecordedFinding struct {
	Title, Claim, Category, Fix string
	Severity                    Severity
	Path                        string
	Side                        LineSide
	StartLine, EndLine          int
	Evidence                    []string
}

// RecordedCandidateBatch admits a saved finding as the one candidate of a
// discussion, located on the source of the generation context that holds
// its lines: a removed_lines source for base lines, otherwise a changed_hunk
// source or, without one, another head source, a cited source before any
// other. It is parsed as a finder's candidate is, and cites that source and
// all the recorded evidence. An unknown category becomes correctness and fix
// guidance that is not valid is left out; the checker receives neither. It
// fails with ErrRecordedFindingUnavailable when no source holds the lines, or
// the context does not hold every cited source.
func RecordedCandidateBatch(contextPayload []byte, snapshot ReviewSnapshot, evidenceItems []evidence.EvidenceItem, finding RecordedFinding) (CandidateBatch, error) {
	wire, err := decodeGenerationContextWire(contextPayload)
	if err != nil {
		return CandidateBatch{}, ErrInvalidContextPacketRequest
	}
	document, err := recordedCandidateDocument(wire.Sources, finding)
	if err != nil {
		return CandidateBatch{}, err
	}
	batch, err := parseRecordedCandidates(contextPayload, snapshot, evidenceItems, []candidateFindingDocument{document})
	if err != nil {
		return CandidateBatch{}, err
	}
	if len(batch.Findings()) != 1 {
		return CandidateBatch{}, ErrRecordedFindingUnavailable
	}
	return batch, nil
}

// MaxRecordedCandidates bounds the saved findings RecordedCandidates admits
// into one batch.
const MaxRecordedCandidates = maxCandidateFindings

// RecordedCandidates admits saved findings as the candidates of one batch, in
// their order, each as RecordedCandidateBatch admits it alone. A finding that
// cannot be admitted that way, or that repeats one admitted before it, is left
// out. admitted holds the index in findings of each candidate. It fails with
// ErrRecordedFindingUnavailable when none is admitted, and refuses more than
// MaxRecordedCandidates findings.
func RecordedCandidates(contextPayload []byte, snapshot ReviewSnapshot, evidenceItems []evidence.EvidenceItem, findings []RecordedFinding) (CandidateBatch, []int, error) {
	if len(findings) > MaxRecordedCandidates {
		return CandidateBatch{}, nil, ErrTooManyCandidateFindings
	}
	wire, err := decodeGenerationContextWire(contextPayload)
	if err != nil {
		return CandidateBatch{}, nil, ErrInvalidContextPacketRequest
	}
	var documents []candidateFindingDocument
	var admitted []int
	seen := map[string]bool{}
	for index, finding := range findings {
		document, err := recordedCandidateDocument(wire.Sources, finding)
		if err != nil {
			continue
		}
		alone, err := parseRecordedCandidates(contextPayload, snapshot, evidenceItems, []candidateFindingDocument{document})
		if err != nil || len(alone.Findings()) != 1 {
			continue
		}
		if fingerprint := deriveCandidateContentFingerprint(alone.Findings()[0]); !seen[fingerprint] {
			seen[fingerprint] = true
			documents, admitted = append(documents, document), append(admitted, index)
		}
	}
	if len(documents) == 0 {
		return CandidateBatch{}, nil, ErrRecordedFindingUnavailable
	}
	batch, err := parseRecordedCandidates(contextPayload, snapshot, evidenceItems, documents)
	if err != nil {
		return CandidateBatch{}, nil, err
	}
	if len(batch.Findings()) != len(documents) {
		return CandidateBatch{}, nil, ErrRecordedFindingUnavailable
	}
	return batch, admitted, nil
}

// recordedCandidateDocument is a saved finding as a candidate document,
// located on the source of sources that RecordedCandidateBatch chooses.
func recordedCandidateDocument(sources []contextSourceWire, finding RecordedFinding) (candidateFindingDocument, error) {
	id, best := "", 4
	for _, source := range sources {
		if source.Path != finding.Path || source.StartLine > finding.StartLine || finding.StartLine > finding.EndLine || finding.EndLine > source.EndLine ||
			(source.Stage == ContextStageRemovedLines.String()) != (finding.Side == LineSideBase) || source.Stage == ContextStageRepositoryContext.String() {
			continue
		}
		rank := 0
		if !slices.Contains(finding.Evidence, source.SourceID) {
			rank += 2
		}
		if source.Stage != ContextStageChangedHunk.String() {
			rank++
		}
		if rank < best {
			id, best = source.SourceID, rank
		}
	}
	if id == "" {
		return candidateFindingDocument{}, ErrRecordedFindingUnavailable
	}
	evidenceIDs := []string{id}
	for _, cited := range finding.Evidence {
		if !slices.ContainsFunc(sources, func(source contextSourceWire) bool { return source.SourceID == cited }) {
			return candidateFindingDocument{}, ErrRecordedFindingUnavailable
		}
		if !slices.Contains(evidenceIDs, cited) {
			evidenceIDs = append(evidenceIDs, cited)
		}
	}
	if len(evidenceIDs) > maxCandidateEvidence {
		return candidateFindingDocument{}, ErrRecordedFindingUnavailable
	}
	category := CandidateCategory(finding.Category)
	if category.Validate() != nil {
		category = CandidateCategoryCorrectness
	}
	fix := finding.Fix
	if !validCandidateFix(fix) {
		fix = ""
	}
	return candidateFindingDocument{
		Title: finding.Title, Claim: finding.Claim, Category: string(category), Fix: fix, SeverityHint: string(finding.Severity),
		SourceRange: candidateSourceRangeDocument{SourceID: id, StartLine: finding.StartLine, EndLine: finding.EndLine}, EvidenceIDs: evidenceIDs,
	}, nil
}

// parseRecordedCandidates admits candidate documents the host wrote against
// the generation context, as ParseContextCandidateBatch admits a finder's.
func parseRecordedCandidates(contextPayload []byte, snapshot ReviewSnapshot, evidenceItems []evidence.EvidenceItem, documents []candidateFindingDocument) (CandidateBatch, error) {
	document, err := json.Marshal(candidateDocument{SchemaVersion: 2, Candidates: documents})
	if err != nil {
		return CandidateBatch{}, ErrInvalidCandidateDocumentJSON
	}
	part, err := provider.NewResponsePart(provider.ResponsePartStructuredData, "application/json", document)
	if err != nil {
		return CandidateBatch{}, err
	}
	response, err := provider.NewResponse(provider.CapabilityReviewV1, provider.ResponseFinishStop, []provider.ResponsePart{part}, provider.NewUnknownRouteTokenUsage())
	if err != nil {
		return CandidateBatch{}, err
	}
	return ParseContextCandidateBatch(response, contextPayload, snapshot, evidenceItems)
}
