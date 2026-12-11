package repoindex

import (
	"fmt"
	"slices"
	"testing"
)

func TestEntryPointsTopLevelDefinitionsAndReferencingFiles(t *testing.T) {
	g := indexRepository(t, map[string]string{
		"go.mod":     "module example.com/app\n",
		"lib/lib.go": "package lib\n\ntype Server struct{ Name string }\n\nfunc (s Server) Run() {}\n\nfunc New() Server {\n\tlocal := func() {}\n\tlocal()\n\treturn Server{}\n}\n",
		"main.go":    "package main\n\nimport (\n\t\"net/http\"\n\n\t\"example.com/app/lib\"\n)\n\nfunc main() {\n\tlib.New().Run()\n\thttp.HandleFunc(\"GET /users\", nil)\n}\n",
		"other.go":   "package main\n\nfunc helper() { New() }\n",
	})
	var entries []string
	g.EachEntryPoint(func(e FileEntryPoint) bool {
		entries = append(entries, fmt.Sprintf("%s:%d %s %s %s %s", e.Path, e.Line, e.Kind, e.Framework, e.Method.Untrusted(), e.Name.Untrusted()))
		return true
	})
	if want := "[main.go:9 program_main language   main.go:11 http_route net_http GET /users]"; fmt.Sprint(entries) != want {
		t.Fatalf("entry points = %v, want %s", entries, want)
	}
	var definitions []string
	g.EachTopLevelDefinition(func(s Symbol) bool {
		definitions = append(definitions, fmt.Sprintf("%s %s %s %t", s.Path, s.Kind, s.Name.Untrusted(), s.Exported))
		return true
	})
	want := "[lib/lib.go module lib true lib/lib.go struct Server true lib/lib.go method Run true lib/lib.go function New true " +
		"main.go module main true main.go function main false other.go module main true other.go function helper false]"
	if fmt.Sprint(definitions) != want {
		t.Fatalf("top-level definitions = %v\nwant %s", definitions, want)
	}
	if got := fmt.Sprint(g.ReferencingFiles("New")); got != "[main.go other.go]" {
		t.Fatalf("files referencing New = %s", got)
	}
	if got := g.ReferencingFiles("Missing"); len(got) != 0 {
		t.Fatalf("files referencing Missing = %v", got)
	}
}

func TestEachDefinitionAndEachQualifiedReference(t *testing.T) {
	g := indexRepository(t, map[string]string{
		"go.mod":  "module example.com/app\n",
		"main.go": "package main\n\nimport (\n\t\"errors\"\n\t\"fmt\"\n)\n\ntype server struct{}\n\nfunc (s server) run() error {\n\treturn fmt.Errorf(\"run: %w\", errors.New(\"x\"))\n}\n\nfunc main() { helper() }\n\nfunc helper() {}\n",
	})
	var definitions []string
	g.EachDefinition(func(s Symbol) bool {
		definitions = append(definitions, fmt.Sprintf("%s %s %s", s.Path, s.Kind, s.Name.Untrusted()))
		return true
	})
	for _, want := range []string{"main.go module main", "main.go struct server", "main.go method run", "main.go function main", "main.go function helper"} {
		if !slices.Contains(definitions, want) {
			t.Errorf("definitions = %v, lack %q", definitions, want)
		}
	}
	var references []string
	g.EachQualifiedReference(func(r QualifiedReference) bool {
		references = append(references, fmt.Sprintf("%s:%d %s %s.%s", r.Path, r.Line, r.Kind, r.Qualifier.Untrusted(), r.Name.Untrusted()))
		return true
	})
	slices.Sort(references)
	if want := "[main.go:11 call errors.New main.go:11 call fmt.Errorf]"; fmt.Sprint(references) != want {
		t.Fatalf("qualified references = %v, want %s", references, want)
	}
	visited := 0
	g.EachDefinition(func(Symbol) bool { visited++; return false })
	g.EachQualifiedReference(func(QualifiedReference) bool { visited++; return false })
	if visited != 2 {
		t.Fatalf("visits after false = %d, want 2", visited)
	}
}
