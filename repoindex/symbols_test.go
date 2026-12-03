package repoindex

import (
	"context"
	"strings"
	"testing"
)

// A line names the innermost definition that holds it, in any language the
// analyzers read, and no definition outside every one.
func TestDefinitionAtFindsTheInnermostDefinition(t *testing.T) {
	files := map[string][]byte{
		"app.py":  []byte("import os\n\nclass Server:\n    def run(self):\n        return 1\n\n    def stop(self):\n        return 2\n"),
		"calc.go": []byte("package calc\n\nfunc Divide(a, b int) int {\n\treturn a / b\n}\n"),
	}
	g, err := MemoryGraph(context.Background(), strings.Repeat("a", 40), files, realAnalyzer(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		path string
		line int
		want string
	}{
		{"app.py", 5, "Server.run"},
		{"app.py", 8, "Server.stop"},
		{"app.py", 3, "Server"},
		{"calc.go", 4, "Divide"},
	} {
		got, ok := g.DefinitionAt(test.path, test.line)
		if !ok || got.QualifiedName.Untrusted() != test.want {
			t.Errorf("%s:%d: %q %v, want %q", test.path, test.line, got.QualifiedName.Untrusted(), ok, test.want)
		}
	}
	for _, missing := range []struct {
		path string
		line int
	}{{"app.py", 2}, {"other.go", 1}} {
		if got, ok := g.DefinitionAt(missing.path, missing.line); ok {
			t.Errorf("%s:%d: %q, want none", missing.path, missing.line, got.QualifiedName.Untrusted())
		}
	}
}
