package review

import (
	"strings"
	"testing"
)

// The finder, the checker and a discussion all receive the one rubric, and
// only the checker's contract asks for a severity reason.
func TestContractsShareTheSeverityRubric(t *testing.T) {
	for name, instructions := range map[string]string{
		"generation":   candidateOutputInstructions,
		"verification": verificationOutputInstructions,
		"discussion":   discussionOutputInstructions,
	} {
		if strings.Count(instructions, severityRubric) != 1 {
			t.Fatalf("the %s contract does not carry the rubric once", name)
		}
	}
	if !strings.Contains(verificationOutputInstructions, verificationSeveritySentence) || strings.Contains(discussionOutputInstructions, "severity_reason") || strings.Contains(candidateOutputInstructions, "severity_reason") {
		t.Fatal("the severity reason is not asked of the checker alone")
	}
}
