package review

import (
	"slices"
	"strings"
	"testing"
)

func TestRepositoryInstructionPathsMatchFilesAndRuleFolders(t *testing.T) {
	tree := []string{
		"README.md", ".claude/rules/go.md", ".cursor/rules/b.mdc", ".cursor/rules/a.mdc", "GEMINI.md", "AGENTS.md",
		".trestle/review-instructions.md", ".windsurfrules", ".cursorrules", "CLAUDE.md", ".github/copilot-instructions.md",
		".clinerules/z.md", ".clinerules/a.md", "AGENTS.md",
	}
	want := []string{
		".trestle/review-instructions.md", "AGENTS.md", "CLAUDE.md", ".github/copilot-instructions.md", "GEMINI.md", ".cursorrules", ".windsurfrules",
		".clinerules/a.md", ".clinerules/z.md", ".cursor/rules/a.mdc", ".cursor/rules/b.mdc", ".claude/rules/go.md",
	}
	if got := RepositoryInstructionPaths(tree); !slices.Equal(got, want) {
		t.Fatalf("paths=%q", got)
	}
	if got := RepositoryInstructionPaths([]string{".clinerules", "AGENTS.md"}); !slices.Equal(got, []string{"AGENTS.md", ".clinerules"}) {
		t.Fatalf("paths=%q", got)
	}
	for _, path := range []string{
		"docs/AGENTS.md", "pkg/CLAUDE.md", "agents.md", "README.md", ".github/workflows/copilot-instructions.md", "copilot-instructions.md", "",
		".cursor/rules/go.md", ".cursor/rules/nested/go.mdc", ".cursor/rules/.mdc", ".claude/rules/go.mdc", ".claude/settings.json",
		".clinerules/nested/a.md", ".clinerules/a.txt", "docs/.cursorrules", "pkg/GEMINI.md",
	} {
		if RepositoryInstructionPath(path) {
			t.Fatalf("%q accepted as an instruction path", path)
		}
	}
	dirs := RepositoryInstructionDirs()
	for _, path := range want {
		dir := ""
		if slash := strings.LastIndexByte(path, '/'); slash >= 0 {
			dir = path[:slash]
		}
		if !slices.Contains(dirs, dir) {
			t.Fatalf("dirs=%q leave out %s", dirs, path)
		}
	}
}

func TestDeclaredIntentPathsAreFixedAndDistinctFromInstructions(t *testing.T) {
	want := []string{".trestle/scope.md", ".specify/memory/constitution.md", ".kiro/steering/product.md", "openspec/project.md",
		"agent-os/product/mission.md", ".taskmaster/docs/prd.txt", "memory-bank/projectbrief.md", "PRD.md", "docs/PRD.md", "docs/prd.md"}
	got := DeclaredIntentPaths()
	if !slices.Equal(got, want) || MaxDeclaredIntentDocuments != 3 {
		t.Fatalf("paths=%q max=%d", got, MaxDeclaredIntentDocuments)
	}
	got[0] = "README.md"
	if !slices.Equal(DeclaredIntentPaths(), want) {
		t.Fatal("caller mutated the fixed intent path list")
	}
	for _, path := range want {
		if RepositoryInstructionPath(path) {
			t.Fatalf("%s is also an instruction path", path)
		}
	}
}
