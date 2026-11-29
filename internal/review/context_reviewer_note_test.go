package review

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/provider"
)

const reviewerNote = "Totals must match the bank's export; negative amounts are refunds.\nSkip the generated CSV writer."

func TestReviewerNoteTextTrimsAndRefusesWhatIsNotANote(t *testing.T) {
	if text, err := ReviewerNoteText("  \r\n" + strings.ReplaceAll(reviewerNote, "\n", "\r\n") + "\t\n "); err != nil || text != reviewerNote {
		t.Fatalf("text = %q, %v", text, err)
	}
	if text, err := ReviewerNoteText(" \n\t "); err != nil || text != "" {
		t.Fatalf("a blank note is not empty: %q, %v", text, err)
	}
	if text, err := ReviewerNoteText(strings.Repeat("é", MaxReviewerNoteBytes/2) + "\n\n"); err != nil || len(text) != MaxReviewerNoteBytes {
		t.Fatalf("a 4 KiB note after trimming was refused: %d bytes, %v", len(text), err)
	}
	if _, err := ReviewerNoteText(strings.Repeat("x", MaxReviewerNoteBytes+1)); !errors.Is(err, ErrReviewerNoteTooLong) {
		t.Fatalf("a note over 4 KiB: %v", err)
	}
	for name, raw := range map[string]string{"invalid UTF-8": "bad \xff byte", "NUL": "a\x00b", "escape": "a\x1b[2Jb", "bare carriage return": "a\rb", "C1 control": "a" + string(rune(0x85)) + "b"} {
		if _, err := ReviewerNoteText(raw); !errors.Is(err, ErrReviewerNoteNotText) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	intent := mustStatedIntent(t, "fix: totals\n")
	if _, err := intent.WithReviewerNote(" untrimmed "); err == nil {
		t.Fatal("an untrimmed note was bound")
	}
	if same, err := intent.WithReviewerNote(""); err != nil || same.TextBytes() != intent.TextBytes() {
		t.Fatal("an empty note changed the intent")
	}
	noted, _ := intent.WithReviewerNote(reviewerNote)
	if _, err := noted.WithReviewerNote(reviewerNote); err == nil {
		t.Fatal("a second note was bound")
	}
}

func TestReviewerNoteTravelsInTheStatedIntent(t *testing.T) {
	withCommits, err := mustStatedIntent(t, "fix: totals\n").WithReviewerNote(reviewerNote)
	if err != nil {
		t.Fatal(err)
	}
	alone, err := StatedIntent{}.WithReviewerNote(strings.TrimSpace(commitInjection))
	if err != nil || alone.IsZero() {
		t.Fatalf("a note without commits: %v", err)
	}
	_, snapshot, _ := v7InstructionFixture(t)
	for name, intent := range map[string]StatedIntent{"with commits": withCommits, "alone": alone} {
		packet, payload := statedIntentPacket(t, intent)
		if err := ValidateContextPacketRequest(payload, packet.Identity(), packet.ReviewScopeIdentity(), packet.MemoryScopeIdentity(), packet.MemoryIdentity(), snapshot, packet.EvidenceItems()); err != nil {
			t.Fatalf("%s: context with a note does not read back: %v", name, err)
		}
		if system, err := TrustedModelRequestInstructions(payload); err != nil || system != candidateOutputInstructions || !strings.Contains(system, reviewerNoteGenerationSentence) {
			t.Fatalf("%s: the note changed the system channel", name)
		}
		summary, err := ContextStatedIntent(payload)
		if err != nil || !summary.Present || summary.Note != intent.note || summary.NoteTruncated {
			t.Fatalf("%s: summary = %+v, %v", name, summary, err)
		}
	}
	var wire statedIntentWire
	_, payload := statedIntentPacket(t, alone)
	if err := json.Unmarshal(modelContractFields(t, payload)["stated_intent"], &wire); err != nil || wire.ReviewerNote == nil ||
		wire.ReviewerNote.Authority != "reviewer_stated_unverified" || len(wire.Commits) != 0 || strings.Join(wire.ReviewerNote.RiskFlags, ",") != "instruction_like_text" {
		t.Fatalf("an injected note is not flagged data: %s", modelContractFields(t, payload)["stated_intent"])
	}
	// The note comes first in the budget, then the commits.
	fitted := withCommits.Fit(len(reviewerNote) + 4).wire()
	if fitted.ReviewerNote.Text != reviewerNote || fitted.ReviewerNote.Truncated || len(fitted.Commits) != 1 || fitted.Commits[0].Text != "fix:" || !validStatedIntentWire(fitted) {
		t.Fatalf("fitted = %+v", fitted)
	}
	cut := withCommits.Fit(10).wire()
	if cut.ReviewerNote.Text != reviewerNote[:10] || !cut.ReviewerNote.Truncated || cut.ReviewerNote.NoteBytes != len(reviewerNote) || len(cut.Commits) != 0 || cut.CommitsOmitted != 1 || !validStatedIntentWire(cut) {
		t.Fatalf("cut = %+v", cut)
	}
}

func TestRecordedReviewerNoteIsCheckedOnReadback(t *testing.T) {
	intent, _ := mustStatedIntent(t, "fix: totals\n").WithReviewerNote(reviewerNote)
	packet, payload := statedIntentPacket(t, intent)
	_, snapshot, _ := v7InstructionFixture(t)
	wire, _ := decodeGenerationContextWire(payload)
	for name, mutate := range map[string]func(*reviewerNoteWire){
		"authority relabelled": func(note *reviewerNoteWire) { note.Authority = "operator_instructions" },
		"flags removed": func(note *reviewerNoteWire) {
			note.Text = strings.TrimSpace(commitInjection)
			note.NoteBytes, note.RiskFlags = len(note.Text), []string{}
		},
		"truncation marker forged": func(note *reviewerNoteWire) { note.Truncated = true },
		"control character":        func(note *reviewerNoteWire) { note.Text = "a\x1bb"; note.NoteBytes = 3 },
		"oversized":                func(note *reviewerNoteWire) { note.NoteBytes = MaxReviewerNoteBytes + 1; note.Truncated = true },
	} {
		value := wire
		copied := *wire.StatedIntent
		note := *copied.ReviewerNote
		mutate(&note)
		copied.ReviewerNote = &note
		value.StatedIntent = &copied
		encoded, _ := json.Marshal(value)
		if ValidateContextPacketRequest(encoded, modelContractDigest(encoded), packet.ReviewScopeIdentity(), packet.MemoryScopeIdentity(), packet.MemoryIdentity(), snapshot, packet.EvidenceItems()) == nil {
			t.Fatalf("%s: tampered note read back", name)
		}
	}
}

// A secret in the note is masked like any commit text, so it never reaches
// the finder's or the checker's request.
func TestReviewerNoteSecretNeverReachesAModelRequest(t *testing.T) {
	const secret = "sk-proj-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	generation, candidates := verificationContextFixture(t)
	intent, err := mustStatedIntent(t, "fix: totals\n").WithReviewerNote("Use the staging key " + secret + " when you read the client.")
	if err != nil {
		t.Fatal(err)
	}
	if generation, err = generation.WithStatedIntent(intent); err != nil {
		t.Fatal(err)
	}
	generationRequest, _ := generation.ProviderRequest()
	verification, err := NewVerificationContextPacket(generation, candidates)
	if err != nil {
		t.Fatal(err)
	}
	verificationRequest, _ := verification.ProviderRequest()
	if !bytes.Equal(modelContractFields(t, verificationRequest.Payload())["stated_intent"], modelContractFields(t, generationRequest.Payload())["stated_intent"]) {
		t.Fatal("the checker does not receive the finder's note unchanged")
	}
	if system, err := TrustedModelRequestInstructions(verificationRequest.Payload()); err != nil || !strings.Contains(system, reviewerNoteVerificationSentence) {
		t.Fatal("the checker's contract does not explain the note")
	}
	scope := generation.ReviewScopeIdentity()
	for name, raw := range map[string]provider.Request{"generation": generationRequest, "verification": verificationRequest} {
		document, err := parseSanitizableRequest(raw, scope)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		client, found := maskedCheckRunsProjection(t, document, secret)
		if found[FieldRoleStatedIntentText] != 1 || len(found) != 1 {
			t.Fatalf("%s: the secret was not found in the note field: %v", name, found)
		}
		var sanitized SanitizedModelRequest
		if name == "generation" {
			sanitized, _, err = newFixedGenerationRequestSanitizer(client).SanitizeGeneration(context.Background(), raw, scope)
		} else {
			sanitized, _, err = newFixedVerificationRequestSanitizer(client).SanitizeVerification(context.Background(), raw, scope)
		}
		if err != nil {
			t.Fatalf("%s: sanitize: %v", name, err)
		}
		dispatch, err := sanitized.ProviderRequest()
		if err != nil {
			t.Fatal(err)
		}
		inner := sanitized.request.Payload()
		if bytes.Contains(dispatch.Payload(), []byte(secret)) || bytes.Contains(inner, []byte(secret)) || !bytes.Contains(inner, []byte("staging key "+strings.Repeat("*", len(secret)))) {
			t.Fatalf("%s: the secret in the note was not masked before egress", name)
		}
	}
}
