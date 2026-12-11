package review

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/georgejieh/da-yu/internal/provider"
	"github.com/georgejieh/da-yu/internal/secretscan"
)

// The sanitizable wire shapes are frozen: a field added to either context wire
// must be classified for scanning first. A removed_lines source's head_line is
// a number, not text, and an index source's not_reviewed is a host-derived
// boolean, so neither carries anything to scan. Each stated_intent commit
// text, the reviewer note text and each linked issue's title and text are
// scanned as stated_intent_text; commit IDs, authorities, issue repositories,
// numbers and states, sizes and markers are host-derived. pattern_hygiene carries only kinds, curated rule IDs,
// host-issued source IDs and numbers, and context_manifest and
// repository_checks carry only host-issued source IDs, closed tokens and
// numbers, so they add no scanned field. Each check_runs run name, reason,
// regression ID, new-failure ID and stopped-running ID is repository text,
// scanned as check_run_text; its source, authority, commit IDs, scope,
// states and counts are host-derived. Each codebase module root, owner
// name, changed file path, root of a module the base lacks, boundary path
// and import, and feature path and name is repository text, scanned as
// codebase_text; its IDs, commit ID, levels, languages, counts, rules,
// kinds, feature changes, frameworks, methods, flags, reasons and lines are
// host-derived. Each path_instructions glob and text is repository text,
// scanned as path_instruction_text; path_instructions_not_listed is a
// host-derived count. Each learnings item text is the user's own text,
// scanned as learning_text; its authority, IDs, risk flags and not_listed
// count are host-derived. A discussion's message and each
// earlier message and answer are scanned as discussion_text; its authority,
// request, verdicts, risk flags and count are host-derived. A check
// authoring request's sources are scanned as the context's sources are, and
// its finding's title, claim and path as a candidate's; its test object,
// severity, source IDs, line numbers, authorities and identities are
// host-derived.
const (
	generationSanitizableWireShapeIdentity     = "d78a1ffe3157a8b4ca8be13a19a7344be59c5f30223cd36b1d879204ebd1379a"
	verificationSanitizableWireShapeIdentity   = "79e3d22ac9712d2a5439e1852d50d4b78bcdf7dde60f9d63799f75c1736c797b"
	checkAuthoringSanitizableWireShapeIdentity = "e7071340dafd887136101e2c9a1ed9c36703cab349bb3cd6e89e7e83eda03e5d"
)

func wireShapeIdentity(root reflect.Type) string {
	var describe func(reflect.Type) string
	describe = func(value reflect.Type) string {
		switch value.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			return value.Kind().String() + "(" + describe(value.Elem()) + ")"
		case reflect.Struct:
			parts := make([]string, value.NumField())
			for index := 0; index < value.NumField(); index++ {
				field := value.Field(index)
				parts[index] = field.Name + ":" + field.Tag.Get("json") + ":" + describe(field.Type)
			}
			return value.Name() + "{" + strings.Join(parts, ",") + "}"
		default:
			return value.Kind().String()
		}
	}
	digest := sha256.Sum256([]byte(describe(root)))
	return hex.EncodeToString(digest[:])
}

func sanitizedWireShapeIdentity() string {
	return wireShapeIdentity(reflect.TypeOf(contextPacketWire{}))
}
func verificationWireShapeIdentity() string {
	return wireShapeIdentity(reflect.TypeOf(verificationContextWire{}))
}
func checkAuthoringWireShapeIdentity() string {
	return wireShapeIdentity(reflect.TypeOf(checkAuthoringContextWire{}))
}

type sanitizedFieldReference struct {
	role  FieldRole
	value *string
}

// sanitizedRequestDocument is one decoded request: exactly one of
// generation, verification and checkAuthoring is set.
type sanitizedRequestDocument struct {
	generation     *contextPacketWire
	verification   *verificationContextWire
	checkAuthoring *checkAuthoringContextWire
	fields         []sanitizedFieldReference
}

func parseSanitizableRequest(request provider.Request, reviewScopeIdentity string) (sanitizedRequestDocument, error) {
	if request.Validate() != nil || request.MediaType() != "application/json" {
		return sanitizedRequestDocument{}, ErrInvalidSanitizedModelRequest
	}
	var header struct {
		Contract      string `json:"contract"`
		SchemaVersion int    `json:"schema_version"`
	}
	// Each contract is checked against its own version below too.
	if json.Unmarshal(request.Payload(), &header) != nil ||
		header.Contract == "da-yu/review-context-packet" && header.SchemaVersion != modelGenerationContextVersion ||
		header.Contract == "da-yu/verification-context-packet" && header.SchemaVersion != modelVerificationContextVersion {
		return sanitizedRequestDocument{}, ErrInvalidSanitizedModelRequest
	}
	switch header.Contract {
	case "da-yu/review-context-packet":
		if sanitizedWireShapeIdentity() != generationSanitizableWireShapeIdentity || ValidateCandidateModelRequest(request, reviewScopeIdentity) != nil {
			return sanitizedRequestDocument{}, ErrInvalidSanitizedModelRequest
		}
		wire, err := decodeGenerationContextWire(request.Payload())
		// The specialist block carries only packaged profile identity fields, not
		// repository data, so it adds no scanned field; it is carried through the
		// projection unchanged. That exemption holds only for a block that
		// re-derives exactly from the embedded catalog, so any other block is
		// refused before egress.
		if err != nil || wire.Contract != header.Contract || wire.SchemaVersion != header.SchemaVersion || wire.Task != ContextTaskCandidateGeneration.String() || !validGenerationContextSpecialist(wire) {
			return sanitizedRequestDocument{}, ErrInvalidSanitizedModelRequest
		}
		document := sanitizedRequestDocument{generation: &wire}
		document.fields = appendContextFieldReferences(document.fields, &wire.Sources, &wire.SourceOmissions, &wire.Memory, wire.AdditionalMemory)
		document.fields = appendStatedIntentFieldReferences(document.fields, wire.StatedIntent)
		document.fields = appendPathInstructionFieldReferences(document.fields, wire.PathInstructions)
		document.fields = appendLearningFieldReferences(document.fields, wire.Learnings)
		document.fields = appendCheckRunsFieldReferences(document.fields, wire.CheckRuns)
		document.fields = appendCodebaseFieldReferences(document.fields, wire.Codebase)
		return document, nil
	case "da-yu/verification-context-packet":
		if checkAuthoringPayload(request.Payload()) {
			if checkAuthoringWireShapeIdentity() != checkAuthoringSanitizableWireShapeIdentity || ValidateVerificationModelRequest(request, reviewScopeIdentity) != nil {
				return sanitizedRequestDocument{}, ErrInvalidSanitizedModelRequest
			}
			wire, err := decodeCheckAuthoringContextWire(request.Payload())
			if err != nil {
				return sanitizedRequestDocument{}, ErrInvalidSanitizedModelRequest
			}
			document := sanitizedRequestDocument{checkAuthoring: &wire}
			for index := range wire.Sources {
				source := &wire.Sources[index]
				document.fields = append(document.fields, sanitizedFieldReference{FieldRoleSourcePath, &source.Path}, sanitizedFieldReference{FieldRoleSourceContent, &source.Content})
			}
			document.fields = append(document.fields,
				sanitizedFieldReference{FieldRoleCandidateTitle, &wire.Finding.Title},
				sanitizedFieldReference{FieldRoleCandidateClaim, &wire.Finding.Claim},
				sanitizedFieldReference{FieldRoleCandidatePath, &wire.Finding.Path},
			)
			return document, nil
		}
		if verificationWireShapeIdentity() != verificationSanitizableWireShapeIdentity || ValidateVerificationModelRequest(request, reviewScopeIdentity) != nil {
			return sanitizedRequestDocument{}, ErrInvalidSanitizedModelRequest
		}
		wire, err := decodeVerificationContextWire(request.Payload())
		if err != nil || wire.SchemaVersion != modelVerificationContextVersion || !validVerificationTask(wire) {
			return sanitizedRequestDocument{}, ErrInvalidSanitizedModelRequest
		}
		document := sanitizedRequestDocument{verification: &wire}
		document.fields = appendContextFieldReferences(document.fields, &wire.Sources, &wire.SourceOmissions, &wire.Memory, wire.AdditionalMemory)
		document.fields = appendStatedIntentFieldReferences(document.fields, wire.StatedIntent)
		document.fields = appendPathInstructionFieldReferences(document.fields, wire.PathInstructions)
		document.fields = appendCheckRunsFieldReferences(document.fields, wire.CheckRuns)
		document.fields = appendCodebaseFieldReferences(document.fields, wire.Codebase)
		for index := range wire.Candidates {
			candidate := &wire.Candidates[index]
			document.fields = append(document.fields,
				sanitizedFieldReference{FieldRoleCandidateTitle, &candidate.Title},
				sanitizedFieldReference{FieldRoleCandidateClaim, &candidate.Claim},
				sanitizedFieldReference{FieldRoleCandidatePath, &candidate.Path},
			)
		}
		document.fields = appendDiscussionFieldReferences(document.fields, wire.Discussion)
		return document, nil
	default:
		return sanitizedRequestDocument{}, ErrInvalidSanitizedModelRequest
	}
}

func appendContextFieldReferences(fields []sanitizedFieldReference, sources *[]contextSourceWire, omissions *[]contextSourceOmissionWire, memoryValue *contextMemoryWire, additional []contextMemoryWire) []sanitizedFieldReference {
	for index := range *sources {
		source := &(*sources)[index]
		fields = append(fields,
			sanitizedFieldReference{FieldRoleSourcePath, &source.Path},
			sanitizedFieldReference{FieldRoleSourceContent, &source.Content},
		)
	}
	for index := range *omissions {
		fields = append(fields, sanitizedFieldReference{FieldRoleSourceOmissionPath, &(*omissions)[index].Path})
	}
	fields = appendMemoryFieldReferences(fields, memoryValue)
	for index := range additional {
		fields = appendMemoryFieldReferences(fields, &additional[index])
	}
	return fields
}

// appendStatedIntentFieldReferences adds one field per commit that has text,
// then one for the reviewer note when it has text, then the title and the
// text of each linked issue that has them. Scanning can redact part of a
// text; the redacted text then no longer matches its recorded risk flags,
// which name what the host saw before egress.
func appendStatedIntentFieldReferences(fields []sanitizedFieldReference, intent *statedIntentWire) []sanitizedFieldReference {
	if intent == nil {
		return fields
	}
	for index := range intent.Commits {
		if intent.Commits[index].Text != "" {
			fields = append(fields, sanitizedFieldReference{FieldRoleStatedIntentText, &intent.Commits[index].Text})
		}
	}
	if intent.ReviewerNote != nil && intent.ReviewerNote.Text != "" {
		fields = append(fields, sanitizedFieldReference{FieldRoleStatedIntentText, &intent.ReviewerNote.Text})
	}
	for index := range intent.LinkedIssues {
		if intent.LinkedIssues[index].Title != "" {
			fields = append(fields, sanitizedFieldReference{FieldRoleStatedIntentText, &intent.LinkedIssues[index].Title})
		}
		if intent.LinkedIssues[index].Text != "" {
			fields = append(fields, sanitizedFieldReference{FieldRoleStatedIntentText, &intent.LinkedIssues[index].Text})
		}
	}
	return fields
}

// appendPathInstructionFieldReferences adds, for each entry in order, its
// globs, then its text. Masking keeps every value's length.
func appendPathInstructionFieldReferences(fields []sanitizedFieldReference, items []pathInstructionWire) []sanitizedFieldReference {
	for index := range items {
		item := &items[index]
		for globIndex := range item.Paths {
			fields = append(fields, sanitizedFieldReference{FieldRolePathInstructionText, &item.Paths[globIndex]})
		}
		fields = append(fields, sanitizedFieldReference{FieldRolePathInstructionText, &item.Text})
	}
	return fields
}

// appendLearningFieldReferences adds each learning's text, in order. Masking
// keeps every value's length; the redacted text then no longer matches its
// recorded risk flags, which name what the host saw before egress.
func appendLearningFieldReferences(fields []sanitizedFieldReference, learnings *learningsWire) []sanitizedFieldReference {
	if learnings == nil {
		return fields
	}
	for index := range learnings.Items {
		fields = append(fields, sanitizedFieldReference{FieldRoleLearningText, &learnings.Items[index].Text})
	}
	return fields
}

// appendCheckRunsFieldReferences adds, for each run in order, its name, its
// reason when it has one, then each regression, new-failure and
// stopped-running test ID.
// Masking keeps every value's length, so the object stays within its bounds
// after scanning.
func appendCheckRunsFieldReferences(fields []sanitizedFieldReference, runs *checkRunsWire) []sanitizedFieldReference {
	if runs == nil {
		return fields
	}
	for index := range runs.Runs {
		run := &runs.Runs[index]
		fields = append(fields, sanitizedFieldReference{FieldRoleCheckRunText, &run.Name})
		if run.Reason != "" {
			fields = append(fields, sanitizedFieldReference{FieldRoleCheckRunText, &run.Reason})
		}
		for _, ids := range [][]string{run.Regressions, run.NewFailures, run.StoppedRunning} {
			for idIndex := range ids {
				fields = append(fields, sanitizedFieldReference{FieldRoleCheckRunText, &ids[idIndex]})
			}
		}
	}
	return fields
}

// appendDiscussionFieldReferences adds the message, then each earlier turn's
// message and answer, oldest first.
func appendDiscussionFieldReferences(fields []sanitizedFieldReference, discussion *discussionWire) []sanitizedFieldReference {
	if discussion == nil {
		return fields
	}
	fields = append(fields, sanitizedFieldReference{FieldRoleDiscussionText, &discussion.Message})
	for index := range discussion.EarlierTurns {
		turn := &discussion.EarlierTurns[index]
		fields = append(fields, sanitizedFieldReference{FieldRoleDiscussionText, &turn.Message}, sanitizedFieldReference{FieldRoleDiscussionText, &turn.Answer})
	}
	return fields
}

func appendMemoryFieldReferences(fields []sanitizedFieldReference, memoryValue *contextMemoryWire) []sanitizedFieldReference {
	for itemIndex := range memoryValue.Items {
		item := &memoryValue.Items[itemIndex]
		fields = append(fields, sanitizedFieldReference{FieldRoleMemoryPath, &item.Path})
		for symbolIndex := range item.Symbols {
			fields = append(fields, sanitizedFieldReference{FieldRoleMemorySymbol, &item.Symbols[symbolIndex]})
		}
		fields = append(fields, sanitizedFieldReference{FieldRoleMemoryText, &item.Text})
	}
	return fields
}

func (document sanitizedRequestDocument) encode() ([]byte, error) {
	switch {
	case document.generation != nil && document.verification == nil && document.checkAuthoring == nil:
		return json.Marshal(document.generation)
	case document.verification != nil && document.generation == nil && document.checkAuthoring == nil:
		return json.Marshal(document.verification)
	case document.checkAuthoring != nil && document.generation == nil && document.verification == nil:
		return json.Marshal(document.checkAuthoring)
	}
	return nil, ErrInvalidSanitizedModelRequest
}

func projectSanitizedRequestPayload(raw provider.Request, reviewScopeIdentity string, fields []SanitizedField) ([]byte, error) {
	document, err := parseSanitizableRequest(raw, reviewScopeIdentity)
	if err != nil || len(document.fields) != len(fields) || len(document.fields) < 1 || len(document.fields) > maximumSanitizedFields {
		return nil, ErrInvalidSanitizedEgressArtifacts
	}
	for index, reference := range document.fields {
		field := fields[index]
		original := []byte(*reference.value)
		if field.Ordinal != index || field.Role != reference.role || field.ScannedByteCount != len(original) {
			return nil, ErrInvalidSanitizedEgressArtifacts
		}
		sanitized, redacted, ok := sanitizeReceiptField(original, field.Matches)
		if !ok || redacted != field.RedactedByteCount {
			return nil, ErrInvalidSanitizedEgressArtifacts
		}
		*reference.value = string(sanitized)
	}
	encoded, err := document.encode()
	if err != nil {
		return nil, ErrInvalidSanitizedEgressArtifacts
	}
	return encoded, nil
}

func validateSanitizedRequestProjection(raw provider.Request, request SanitizedModelRequest, receipt SanitizedEgressReceipt) error {
	expected, err := projectSanitizedRequestPayload(raw, request.ReviewScopeIdentity(), receipt.fields)
	if err != nil || !bytes.Equal(expected, request.request.Payload()) {
		return ErrInvalidSanitizedEgressArtifacts
	}
	return nil
}

func sanitizeReceiptField(original []byte, matches []secretscan.Match) ([]byte, int, bool) {
	if !utf8.Valid(original) || matches == nil {
		return nil, 0, false
	}
	sanitized := append([]byte(nil), original...)
	type interval struct{ start, end int }
	intervals := make([]interval, 0, len(matches))
	for _, match := range matches {
		if match.StartByte < 0 || match.EndByteExclusive <= match.StartByte || match.EndByteExclusive > len(original) || !sanitizedUTF8Boundary(original, match.StartByte) || !sanitizedUTF8Boundary(original, match.EndByteExclusive) {
			return nil, 0, false
		}
		next := interval{match.StartByte, match.EndByteExclusive}
		if len(intervals) == 0 || next.start > intervals[len(intervals)-1].end {
			intervals = append(intervals, next)
		} else if next.end > intervals[len(intervals)-1].end {
			intervals[len(intervals)-1].end = next.end
		}
	}
	redacted := 0
	for _, span := range intervals {
		for offset := span.start; offset < span.end; offset++ {
			if sanitized[offset] == '\r' || sanitized[offset] == '\n' {
				continue
			}
			sanitized[offset] = '*'
			redacted++
		}
	}
	return sanitized, redacted, utf8.Valid(sanitized)
}

func sanitizedUTF8Boundary(value []byte, offset int) bool {
	return offset == 0 || offset == len(value) || utf8.RuneStart(value[offset])
}
