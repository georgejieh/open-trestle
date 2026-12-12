package testsupport

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/georgejieh/da-yu/internal/provider"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/internal/secretscan"
)

type CleanGenerationSanitizer struct{}
type CleanVerificationSanitizer struct{}

func NewCleanGenerationSanitizer() CleanGenerationSanitizer     { return CleanGenerationSanitizer{} }
func NewCleanVerificationSanitizer() CleanVerificationSanitizer { return CleanVerificationSanitizer{} }
func (CleanVerificationSanitizer) Identity() string             { return strings.Repeat("9", 64) }
func (CleanVerificationSanitizer) ExpectedBinaryDigests() review.ScannerBinaryDigests {
	return review.ScannerBinaryDigests{HelperSHA256: strings.Repeat("b", 64)}
}
func (value CleanVerificationSanitizer) SanitizeVerification(_ context.Context, raw provider.Request, scopeIdentity string) (review.SanitizedModelRequest, review.SanitizedEgressReceipt, error) {
	return cleanSanitizedRequest(raw, scopeIdentity, value.ExpectedBinaryDigests())
}
func (CleanGenerationSanitizer) PublicationContentScanner() review.PublicationContentScanner {
	return NewCleanPublicationScanner()
}
func (CleanGenerationSanitizer) Identity() string { return strings.Repeat("8", 64) }
func (CleanGenerationSanitizer) ExpectedBinaryDigests() review.ScannerBinaryDigests {
	return review.ScannerBinaryDigests{HelperSHA256: strings.Repeat("b", 64)}
}
func (value CleanGenerationSanitizer) SanitizeGeneration(_ context.Context, raw provider.Request, scopeIdentity string) (review.SanitizedModelRequest, review.SanitizedEgressReceipt, error) {
	return cleanSanitizedRequest(raw, scopeIdentity, value.ExpectedBinaryDigests())
}

func cleanSanitizedRequest(raw provider.Request, scopeIdentity string, expected review.ScannerBinaryDigests) (review.SanitizedModelRequest, review.SanitizedEgressReceipt, error) {
	type item struct {
		Path    string   `json:"path"`
		Symbols []string `json:"symbols"`
		Text    string   `json:"text"`
	}
	type memoryWire struct {
		Items []item `json:"items"`
	}
	var wire struct {
		Sources []struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		} `json:"sources"`
		SourceOmissions []struct {
			Path string `json:"path"`
		} `json:"source_omissions"`
		Memory           memoryWire   `json:"memory"`
		AdditionalMemory []memoryWire `json:"additional_memory"`
		StatedIntent     *struct {
			Commits []struct {
				Text string `json:"text"`
			} `json:"commits"`
			ReviewerNote *struct {
				Text string `json:"text"`
			} `json:"reviewer_note"`
			LinkedIssues []struct {
				Title string `json:"title"`
				Text  string `json:"text"`
			} `json:"linked_issues"`
		} `json:"stated_intent"`
		PathInstructions []struct {
			Paths []string `json:"paths"`
			Text  string   `json:"text"`
		} `json:"path_instructions"`
		Learnings *struct {
			Items []struct {
				Text string `json:"text"`
			} `json:"items"`
		} `json:"learnings"`
		CheckRuns *struct {
			Runs []struct {
				Name           string   `json:"name"`
				Reason         string   `json:"reason"`
				Regressions    []string `json:"regressions"`
				NewFailures    []string `json:"new_failures"`
				StoppedRunning []string `json:"stopped_running"`
			} `json:"runs"`
		} `json:"check_runs"`
		Codebase *struct {
			Overview struct {
				Modules []struct {
					Root string `json:"root"`
				} `json:"modules"`
				Owners []struct {
					Name string `json:"name"`
				} `json:"owners"`
			} `json:"overview"`
			Change struct {
				Files []struct {
					Path string `json:"path"`
				} `json:"files"`
				NewModules []struct {
					Root string `json:"root"`
				} `json:"new_modules"`
				Boundaries []struct {
					Path   string `json:"path"`
					Import string `json:"import"`
				} `json:"boundaries"`
				Features []struct {
					Path string `json:"path"`
					Name string `json:"name"`
				} `json:"features"`
			} `json:"change"`
		} `json:"codebase"`
		Candidates []struct {
			Title string `json:"title"`
			Claim string `json:"claim"`
			Path  string `json:"path"`
		} `json:"candidates"`
		Discussion *struct {
			Message      string `json:"message"`
			EarlierTurns []struct {
				Message string `json:"message"`
				Answer  string `json:"answer"`
			} `json:"earlier_turns"`
		} `json:"discussion"`
		Finding *struct {
			Title string `json:"title"`
			Claim string `json:"claim"`
			Path  string `json:"path"`
		} `json:"finding"`
	}
	if err := json.Unmarshal(raw.Payload(), &wire); err != nil {
		return review.SanitizedModelRequest{}, review.SanitizedEgressReceipt{}, err
	}
	fields := make([]review.SanitizedField, 0)
	appendField := func(role review.FieldRole, text string) {
		fields = append(fields, review.SanitizedField{Role: role, Ordinal: len(fields), ScannedByteCount: len(text), Matches: []secretscan.Match{}})
	}
	appendMemory := func(memoryValue memoryWire) {
		for _, item := range memoryValue.Items {
			appendField(review.FieldRoleMemoryPath, item.Path)
			for _, symbol := range item.Symbols {
				appendField(review.FieldRoleMemorySymbol, symbol)
			}
			appendField(review.FieldRoleMemoryText, item.Text)
		}
	}
	for _, source := range wire.Sources {
		appendField(review.FieldRoleSourcePath, source.Path)
		appendField(review.FieldRoleSourceContent, source.Content)
	}
	for _, omission := range wire.SourceOmissions {
		appendField(review.FieldRoleSourceOmissionPath, omission.Path)
	}
	appendMemory(wire.Memory)
	for _, memoryValue := range wire.AdditionalMemory {
		appendMemory(memoryValue)
	}
	if wire.StatedIntent != nil {
		for _, commit := range wire.StatedIntent.Commits {
			if commit.Text != "" {
				appendField(review.FieldRoleStatedIntentText, commit.Text)
			}
		}
		if note := wire.StatedIntent.ReviewerNote; note != nil && note.Text != "" {
			appendField(review.FieldRoleStatedIntentText, note.Text)
		}
		for _, issue := range wire.StatedIntent.LinkedIssues {
			if issue.Title != "" {
				appendField(review.FieldRoleStatedIntentText, issue.Title)
			}
			if issue.Text != "" {
				appendField(review.FieldRoleStatedIntentText, issue.Text)
			}
		}
	}
	for _, instruction := range wire.PathInstructions {
		for _, glob := range instruction.Paths {
			appendField(review.FieldRolePathInstructionText, glob)
		}
		appendField(review.FieldRolePathInstructionText, instruction.Text)
	}
	if wire.Learnings != nil {
		for _, item := range wire.Learnings.Items {
			appendField(review.FieldRoleLearningText, item.Text)
		}
	}
	if wire.CheckRuns != nil {
		for _, run := range wire.CheckRuns.Runs {
			appendField(review.FieldRoleCheckRunText, run.Name)
			if run.Reason != "" {
				appendField(review.FieldRoleCheckRunText, run.Reason)
			}
			for _, id := range slices.Concat(run.Regressions, run.NewFailures, run.StoppedRunning) {
				appendField(review.FieldRoleCheckRunText, id)
			}
		}
	}
	if codebase := wire.Codebase; codebase != nil {
		for _, module := range codebase.Overview.Modules {
			appendField(review.FieldRoleCodebaseText, module.Root)
		}
		for _, owner := range codebase.Overview.Owners {
			appendField(review.FieldRoleCodebaseText, owner.Name)
		}
		for _, file := range codebase.Change.Files {
			appendField(review.FieldRoleCodebaseText, file.Path)
		}
		for _, module := range codebase.Change.NewModules {
			appendField(review.FieldRoleCodebaseText, module.Root)
		}
		for _, boundary := range codebase.Change.Boundaries {
			appendField(review.FieldRoleCodebaseText, boundary.Path)
			appendField(review.FieldRoleCodebaseText, boundary.Import)
		}
		for _, feature := range codebase.Change.Features {
			appendField(review.FieldRoleCodebaseText, feature.Path)
			if feature.Name != "" {
				appendField(review.FieldRoleCodebaseText, feature.Name)
			}
		}
	}
	for _, candidate := range wire.Candidates {
		appendField(review.FieldRoleCandidateTitle, candidate.Title)
		appendField(review.FieldRoleCandidateClaim, candidate.Claim)
		appendField(review.FieldRoleCandidatePath, candidate.Path)
	}
	if wire.Discussion != nil {
		appendField(review.FieldRoleDiscussionText, wire.Discussion.Message)
		for _, turn := range wire.Discussion.EarlierTurns {
			appendField(review.FieldRoleDiscussionText, turn.Message)
			appendField(review.FieldRoleDiscussionText, turn.Answer)
		}
	}
	if wire.Finding != nil {
		appendField(review.FieldRoleCandidateTitle, wire.Finding.Title)
		appendField(review.FieldRoleCandidateClaim, wire.Finding.Claim)
		appendField(review.FieldRoleCandidatePath, wire.Finding.Path)
	}
	inner, err := provider.NewRequest(raw.Capability(), raw.MediaType(), raw.Payload())
	if err != nil {
		return review.SanitizedModelRequest{}, review.SanitizedEgressReceipt{}, err
	}
	request, err := review.NewSanitizedModelRequest(scopeIdentity, raw, inner)
	if err != nil {
		return review.SanitizedModelRequest{}, review.SanitizedEgressReceipt{}, err
	}
	total := 0
	for _, field := range fields {
		total += field.ScannedByteCount
	}
	receipt, err := review.NewSanitizedEgressReceipt(review.SanitizedEgressReceiptInput{
		ReviewScopeIdentity: scopeIdentity, RawRequestIdentity: raw.Identity(), SanitizedRequestIdentity: request.SanitizedRequestIdentity(),
		Scanner: review.ScannerProfile{WorkerProtocol: 1, Scanner: secretscan.ScannerName, ScannerVersion: secretscan.ScannerVersion, ScannerCommit: secretscan.ScannerCommit, RulesetIdentity: secretscan.RulesetIdentity, RulesetRuleCount: secretscan.RulesetRuleCount, BuildProfile: secretscan.BuildProfile, HelperSHA256: expected.HelperSHA256},
		Initial: review.ScanCompletion{Complete: true, FieldCount: len(fields), ScannedByteCount: total}, Residual: review.ScanCompletion{Complete: true, FieldCount: len(fields), ScannedByteCount: total}, Fields: fields,
	})
	return request, receipt, err
}
