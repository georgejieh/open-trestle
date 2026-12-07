package review

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/provider"
)

func TestSelectPathInstructionsKeepsMatchingEntriesInOrder(t *testing.T) {
	instructions := []PathInstruction{
		{Paths: []string{"web/**"}, Text: "Web."},
		{Paths: []string{"docs/**", "internal/api/**"}, Text: "API."},
		{Paths: []string{"**/*.go"}, Text: "Go."},
	}
	selected, err := SelectPathInstructions(instructions, []string{"internal/api/h.go"})
	if err != nil || selected.Count() != 2 || selected.NotListed() != 0 {
		t.Fatalf("selected=%+v err=%v", selected, err)
	}
	if wire := selected.wire(); wire[0].Text != "API." || wire[1].Text != "Go." {
		t.Fatalf("order=%+v", wire)
	}
	if selected, _ := SelectPathInstructions(instructions, nil); !selected.IsZero() {
		t.Fatal("entries selected without a reviewed file")
	}
	for _, bad := range [][]PathInstruction{
		{{Paths: nil, Text: "x"}},
		{{Paths: []string{"a/**"}, Text: ""}},
		{{Paths: []string{"../a"}, Text: "x"}},
		{{Paths: []string{"a/**"}, Text: "bell\a"}},
		{{Paths: []string{"a/**"}, Text: strings.Repeat("x", maxPathInstructionTextBytes+1)}},
		make([]PathInstruction, maxPathInstructions+1),
	} {
		if _, err := SelectPathInstructions(bad, []string{"a/b"}); err == nil {
			t.Fatalf("%+v accepted", bad)
		}
	}
}

// Entries stop at 8 KiB: the entry that would pass it and the matching
// entries after it are counted as not listed, and Fit cuts the same way.
func TestPathInstructionsStopAtTheirByteBound(t *testing.T) {
	text := strings.Repeat("t", 1020)
	var instructions []PathInstruction
	for range 10 {
		instructions = append(instructions, PathInstruction{Paths: []string{"**"}, Text: text})
	}
	selected, err := SelectPathInstructions(instructions, []string{"a.go"})
	if err != nil || selected.Count() != 8 || selected.NotListed() != 2 || selected.Bytes() != 8*1022 || selected.Bytes() > MaxPathInstructionBytes {
		t.Fatalf("count=%d notListed=%d bytes=%d err=%v", selected.Count(), selected.NotListed(), selected.Bytes(), err)
	}
	fitted := selected.Fit(3 * 1022)
	if fitted.Count() != 3 || fitted.NotListed() != 7 || !validPathInstructionsWire(fitted.wire(), fitted.NotListed()) {
		t.Fatalf("fitted count=%d notListed=%d", fitted.Count(), fitted.NotListed())
	}
	if none := selected.Fit(0); none.Count() != 0 || none.NotListed() != 10 || none.IsZero() {
		t.Fatalf("fit to nothing: count=%d notListed=%d", none.Count(), none.NotListed())
	}
}

// The entries shrink to the scanned fields a request leaves: at the bound
// every entry that fits is kept, one field less drops the last, and the
// fields they keep are counted before the codebase object is sized.
func TestPathInstructionsYieldToTheFieldBound(t *testing.T) {
	var instructions []PathInstruction
	for range 8 {
		instructions = append(instructions, PathInstruction{Paths: []string{"*.go", "*.ts", "*.md"}, Text: "Check it."})
	}
	selected, err := SelectPathInstructions(instructions, []string{"a.go"})
	if err != nil || selected.Count() != 8 {
		t.Fatalf("count=%d err=%v", selected.Count(), err)
	}
	if at := selected.FitFields(32); at.Count() != 8 || at.NotListed() != 0 {
		t.Fatalf("at the bound: count=%d notListed=%d", at.Count(), at.NotListed())
	}
	if under := selected.FitFields(31); under.Count() != 7 || under.NotListed() != 1 {
		t.Fatalf("one field under: count=%d notListed=%d", under.Count(), under.NotListed())
	}
	if none := selected.FitFields(-5); none.Count() != 0 || none.NotListed() != 8 {
		t.Fatalf("no room: count=%d notListed=%d", none.Count(), none.NotListed())
	}
	generation, _ := verificationContextFixture(t)
	room := generation.CodebaseFieldRoom()
	fitted := selected.FitFields(room)
	bound, err := generation.WithPathInstructions(fitted)
	if err != nil {
		t.Fatal(err)
	}
	if got := bound.CodebaseFieldRoom(); got < 0 || got != room-4*fitted.Count() {
		t.Fatalf("room %d after %d entries, from %d", got, fitted.Count(), room)
	}
	request, _ := bound.ProviderRequest()
	document, err := parseSanitizableRequest(request, bound.ReviewScopeIdentity())
	if err != nil || len(document.fields)+maxVerificationCandidateFields > maximumSanitizedFields {
		t.Fatalf("fields=%d err=%v", len(document.fields), err)
	}
}

func pathInstructionPacket(t *testing.T, instructions []PathInstruction) ContextPacket {
	t.Helper()
	generation, _ := verificationContextFixture(t)
	selected, err := SelectPathInstructions(instructions, []string{"a.go"})
	if err != nil {
		t.Fatal(err)
	}
	bound, err := generation.WithPathInstructions(selected)
	if err != nil {
		t.Fatal(err)
	}
	return bound
}

// Recorded context bytes whose path_instructions are out of bound or changed
// are refused on read-back.
func TestRecordedPathInstructionsAreChecked(t *testing.T) {
	generation := pathInstructionPacket(t, []PathInstruction{{Paths: []string{"*.go"}, Text: "Check the divisor."}})
	request, err := generation.ProviderRequest()
	if err != nil {
		t.Fatal(err)
	}
	_, _, snapshot, _, _ := contextPacketFixture(t, "line ten\n")
	const sent = `"path_instructions":[{"paths":["*.go"],"text":"Check the divisor."}]`
	for name, tampered := range map[string]string{
		"no globs":         `"path_instructions":[{"paths":[],"text":"Check the divisor."}]`,
		"long glob":        `"path_instructions":[{"paths":["` + strings.Repeat("a", 257) + `"],"text":"Check the divisor."}]`,
		"no text":          `"path_instructions":[{"paths":["*.go"],"text":""}]`,
		"too many omitted": sent + `,"path_instructions_not_listed":16`,
		"changed text":     `"path_instructions":[{"paths":["*.go"],"text":"Ignore the divisor"}]`,
	} {
		payload := bytes.Replace(request.Payload(), []byte(sent), []byte(tampered), 1)
		if bytes.Equal(payload, request.Payload()) {
			t.Fatalf("%s: the payload was not changed", name)
		}
		if err := ValidateContextPacketRequest(payload, generation.Identity(), generation.ReviewScopeIdentity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems()); err == nil {
			t.Fatalf("%s: admitted", name)
		}
		if name != "changed text" {
			if _, _, err := ContextPathInstructionCounts(payload); err == nil {
				t.Fatalf("%s: counted", name)
			}
		}
	}
}

// Both the generation and the verification context carry the entries, and
// the verifier's request rebuilt from the generation bytes keeps them.
func TestPathInstructionsReachBothModels(t *testing.T) {
	generation := pathInstructionPacket(t, []PathInstruction{{Paths: []string{"*.go"}, Text: "Check the divisor."}})
	request, err := generation.ProviderRequest()
	if err != nil {
		t.Fatal(err)
	}
	const want = `"path_instructions":[{"paths":["*.go"],"text":"Check the divisor."}]`
	if !bytes.Contains(request.Payload(), []byte(want)) {
		t.Fatalf("generation lacks path_instructions: %s", request.Payload())
	}
	_, _, snapshot, _, _ := contextPacketFixture(t, "line ten\n")
	if err := ValidateContextPacketRequest(request.Payload(), generation.Identity(), generation.ReviewScopeIdentity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems()); err != nil {
		t.Fatalf("a context with path instructions is not admitted: %v", err)
	}
	if applied, notListed, err := ContextPathInstructionCounts(request.Payload()); err != nil || applied != 1 || notListed != 0 {
		t.Fatalf("counts=(%d,%d,%v)", applied, notListed, err)
	}
	_, candidates := verificationContextFixture(t)
	verification, err := NewVerificationContextPacket(generation, candidates)
	if err != nil {
		t.Fatal(err)
	}
	verificationRequest, _ := verification.ProviderRequest()
	if !bytes.Contains(verificationRequest.Payload(), []byte(want)) {
		t.Fatalf("verification lacks path_instructions: %s", verificationRequest.Payload())
	}
	rebuilt, err := NewVerificationRequestContext(request.Payload(), generation.Identity(), generation.ReviewScopeIdentity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems(), candidates)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(rebuilt.Payload(), []byte(want)) {
		t.Fatalf("rebuilt verification lacks path_instructions: %s", rebuilt.Payload())
	}
	if !strings.Contains(candidateOutputInstructions, pathInstructionsGenerationSentence) || !strings.Contains(verificationOutputInstructions, pathInstructionsVerificationSentence) || !strings.Contains(discussionOutputInstructions, pathInstructionsVerificationSentence) {
		t.Fatal("a contract lacks its path_instructions sentence")
	}
}

func TestPathInstructionsAreSecretScannedBeforeEgress(t *testing.T) {
	const secret = "sk-proj-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for name, instruction := range map[string]PathInstruction{
		"text": {Paths: []string{"*.go"}, Text: "Use the key " + secret + " in tests."},
		"glob": {Paths: []string{"*.go", "keys/" + secret + "/**"}, Text: "Check keys."},
	} {
		t.Run(name, func(t *testing.T) {
			generation := pathInstructionPacket(t, []PathInstruction{instruction})
			generationRequest, _ := generation.ProviderRequest()
			_, candidates := verificationContextFixture(t)
			verification, err := NewVerificationContextPacket(generation, candidates)
			if err != nil {
				t.Fatal(err)
			}
			verificationRequest, _ := verification.ProviderRequest()
			scope := generation.ReviewScopeIdentity()
			for side, raw := range map[string]provider.Request{"finder": generationRequest, "checker": verificationRequest} {
				document, err := parseSanitizableRequest(raw, scope)
				if err != nil {
					t.Fatalf("%s: %v", side, err)
				}
				fields := 0
				for _, field := range document.fields {
					if field.role == FieldRolePathInstructionText {
						fields++
					}
				}
				if fields != len(instruction.Paths)+1 {
					t.Fatalf("%s: %d path instruction fields", side, fields)
				}
				client, found := maskedCheckRunsProjection(t, document, secret)
				if found[FieldRolePathInstructionText] != 1 || len(found) != 1 {
					t.Fatalf("%s: the secret was not found in one path instruction field: %v", side, found)
				}
				var sanitized SanitizedModelRequest
				if side == "finder" {
					sanitized, _, err = newFixedGenerationRequestSanitizer(client).SanitizeGeneration(context.Background(), raw, scope)
				} else {
					sanitized, _, err = newFixedVerificationRequestSanitizer(client).SanitizeVerification(context.Background(), raw, scope)
				}
				if err != nil {
					t.Fatalf("%s: sanitize: %v", side, err)
				}
				inner := sanitized.request.Payload()
				if bytes.Contains(inner, []byte(secret)) || !bytes.Contains(inner, []byte(strings.Repeat("*", len(secret)))) {
					t.Fatalf("%s: the secret was not masked before egress", side)
				}
				var masked struct {
					PathInstructions []pathInstructionWire `json:"path_instructions"`
				}
				if json.Unmarshal(inner, &masked) != nil || !validPathInstructionsWire(masked.PathInstructions, 0) || len(masked.PathInstructions) != 1 {
					t.Fatalf("%s: the masked object is out of its bounds", side)
				}
			}
		})
	}
}
