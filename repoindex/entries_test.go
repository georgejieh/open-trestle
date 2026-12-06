package repoindex

import (
	"fmt"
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
