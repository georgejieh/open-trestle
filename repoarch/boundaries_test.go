package repoarch

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/repoindex"
)

func breachLines(m Map) []string {
	out := []string{}
	for _, b := range m.Breaches {
		out = append(out, fmt.Sprintf("%s %s:%d %s->%s %s: %s", b.Rule, b.At.Path, b.At.Line, b.From, b.To, b.Package, b.Reason))
	}
	return out
}

// goModulesInput is a commit of five Go modules. tools declares a path
// under lib's, so Go lets it import lib's internal packages.
func goModulesInput() Input {
	in := newInput([]string{
		"app/go.mod", "app/main.go", "app/main_test.go",
		"lib/cmd/tool/tool.go", "lib/go.mod", "lib/internal/x/internal/y/y.go", "lib/internal/x/x.go", "lib/internals/z/z.go", "lib/lib.go",
		"lib/sub/go.mod", "lib/sub/s.go",
		"tools/go.mod", "tools/t.go",
	}, []repoindex.ResolvedImport{
		imp("app/main.go", 3, "lib/internal/x/x.go"),
		imp("app/main.go", 4, "lib/internals/z/z.go"),
		imp("app/main_test.go", 5, "lib/internal/x/x.go"),
		imp("lib/cmd/tool/tool.go", 3, "lib/internal/x/x.go"),
		imp("lib/internal/x/x.go", 3, "lib/internal/x/internal/y/y.go"),
		imp("lib/lib.go", 3, "lib/internal/x/internal/y/y.go"),
		imp("lib/sub/s.go", 3, "lib/internal/x/x.go"),
		imp("tools/t.go", 3, "lib/internal/x/x.go"),
	}, nil)
	in.GoModules = []repoindex.GoModule{
		{Dir: "tools", Path: "example.com/lib/tools"}, {Dir: "lib/sub", Path: "example.com/lib/sub"},
		{Dir: "app", Path: "example.com/app"}, {Dir: "lib", Path: "example.com/lib"},
	}
	return in
}

func TestGoInternalPackagesAcrossModules(t *testing.T) {
	m := Build(goModulesInput(), Limits{})
	assertLines(t, breachLines(m), []string{
		"go_internal app/main.go:3 app->lib example.com/lib/internal/x: package example.com/lib/internal/x is internal to example.com/lib",
		"go_internal app/main_test.go:5 app->lib example.com/lib/internal/x: package example.com/lib/internal/x is internal to example.com/lib",
		"go_internal lib/lib.go:3 lib->lib example.com/lib/internal/x/internal/y: package example.com/lib/internal/x/internal/y is internal to example.com/lib/internal/x",
	})
	if !m.Complete {
		t.Fatalf("incomplete: %v", m.Incomplete)
	}
	// Without the Go modules, directories stand for import paths.
	in := goModulesInput()
	in.GoModules = nil
	if got := Build(in, Limits{}).Breaches; len(got) != 4 || got[0].Reason != "package lib/internal/x is internal to lib" || got[3].At.Path != "tools/t.go" {
		t.Fatalf("breaches without modules: %+v", got)
	}
}

func TestGoImportPath(t *testing.T) {
	modules := []repoindex.GoModule{{Dir: "a/b", Path: "example.com/ab"}, {Dir: ".", Path: "example.com/root"}}
	for _, test := range []struct{ dir, want string }{
		{".", "example.com/root"},
		{"x/y", "example.com/root/x/y"},
		{"a/b", "example.com/ab"},
		{"a/b/c", "example.com/ab/c"},
		{"a/bc", "example.com/root/a/bc"},
	} {
		if got := goImportPath(modules, test.dir); got != test.want {
			t.Errorf("%s: %s, want %s", test.dir, got, test.want)
		}
	}
	if got := goImportPath(nil, "a/b"); got != "a/b" {
		t.Errorf("outside every module: %s", got)
	}
}

const coreModuleInfo = `/* exports com.acme.core.impl; */
@SuppressWarnings("}") @Deprecated(since = "1")
open   module com . acme .core{
  requires java.base; // exports com.acme.core.impl;
  exports com.acme.core ;
  exports com.acme.core.spi to com.acme.app,
      com.acme.other;
  exports com.acme.core.hidden to com.acme.other;
}
`

const (
	javaRoot   = "core/src/main/java/com/acme/core/"
	javaAPI    = javaRoot + "Api.java"
	javaImpl   = javaRoot + "impl/Impl.java"
	javaSPI    = javaRoot + "spi/Spi.java"
	javaHidden = javaRoot + "hidden/Hidden.java"
	javaMain   = "app/src/main/java/com/acme/app/Main.java"
	javaTest   = "app/src/test/java/com/acme/app/MainTest.java"
	javaWeb    = "web/src/main/java/com/acme/web/Web.java"
)

func javaInput(imports ...repoindex.ResolvedImport) Input {
	return newInput([]string{
		"app/pom.xml", "app/src/main/java/module-info.java", javaMain, javaTest,
		"core/pom.xml", "core/src/main/java/module-info.java", javaAPI, javaHidden, javaImpl, javaSPI,
		"web/pom.xml", javaWeb,
	}, imports, map[string]string{
		"core/src/main/java/module-info.java": coreModuleInfo,
		"app/src/main/java/module-info.java":  "module com.acme.app { requires com.acme.core; }\n",
	})
}

func TestJavaModuleExports(t *testing.T) {
	for _, test := range []struct {
		name string
		i    repoindex.ResolvedImport
		want string
	}{
		{"exported", imp(javaMain, 3, javaAPI), ""},
		{"not exported", imp(javaMain, 4, javaImpl), "module com.acme.core does not export com.acme.core.impl to com.acme.app"},
		{"exported to the importer", imp(javaMain, 5, javaSPI), ""},
		{"exported to another module", imp(javaMain, 6, javaHidden), "module com.acme.core does not export com.acme.core.hidden to com.acme.app"},
		{"from a module without a declaration", imp(javaWeb, 3, javaSPI), "module com.acme.core does not export com.acme.core.spi"},
		{"to a module without a declaration", imp(javaAPI, 3, javaWeb), ""},
		{"within the module", imp(javaAPI, 4, javaImpl), ""},
		{"from a test", imp(javaTest, 3, javaImpl), ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := Build(javaInput(test.i), Limits{})
			if !m.Complete {
				t.Fatalf("incomplete: %v", m.Incomplete)
			}
			switch {
			case test.want == "" && len(m.Breaches) != 0:
				t.Fatalf("breaches: %v", breachLines(m))
			case test.want != "" && (len(m.Breaches) != 1 || m.Breaches[0].Reason != test.want):
				t.Fatalf("breaches: %v, want %q", breachLines(m), test.want)
			}
		})
	}
	m := Build(javaInput(imp(javaMain, 4, javaImpl)), Limits{})
	assertLines(t, breachLines(m), []string{
		"java_module_exports " + javaMain + ":4 app->core com.acme.core.impl: module com.acme.core does not export com.acme.core.impl to com.acme.app",
	})
}

func TestParseModuleInfo(t *testing.T) {
	for _, test := range []struct {
		name, content string
		ok            bool
		module        string
		all, to       []string
	}{
		{"no module", "package a;\n", false, "", nil, nil},
		{"no end", "module a { exports b;", false, "", nil, nil},
		{"long name", "module " + strings.Repeat("a.", maxJavaName/2+1) + "a {}", false, "", nil, nil},
		{"comments", "// module x {}\nmodule /* y */ m { exports /* c */ p; exports q to/**/r , s; }", true, "m", []string{"p"}, []string{"q:r", "q:s"}},
		{"empty", "module m {}", true, "m", nil, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			j, ok := parseModuleInfo([]byte(test.content))
			if ok != test.ok {
				t.Fatalf("ok = %t", ok)
			}
			if !ok {
				return
			}
			var all, to []string
			for p := range j.all {
				all = append(all, p)
			}
			for p, names := range j.to {
				for _, n := range names {
					to = append(to, p+":"+n)
				}
			}
			slices.Sort(all)
			slices.Sort(to)
			if j.name != test.module || !slices.Equal(all, test.all) || !slices.Equal(to, test.to) {
				t.Fatalf("module %s, all %v, to %v", j.name, all, to)
			}
		})
	}
}

func TestBoundaryLimitsAndUnreadDeclarations(t *testing.T) {
	m := Build(goModulesInput(), Limits{MaxBreaches: 1})
	if len(m.Breaches) != 1 || m.Complete || !slices.Contains(m.Incomplete, ReasonBreaches) {
		t.Fatalf("breaches %v, incomplete %v", breachLines(m), m.Incomplete)
	}
	for name, change := range map[string]func(*Input){
		"missing":   func(in *Input) { delete(in.Contents, "core/src/main/java/module-info.java") },
		"malformed": func(in *Input) { in.Contents["core/src/main/java/module-info.java"] = []byte("module {") },
	} {
		in := javaInput(imp(javaMain, 4, javaImpl))
		change(&in)
		m := Build(in, Limits{})
		if len(m.Breaches) != 0 || m.Complete || !slices.Contains(m.Incomplete, ReasonModuleInfo) {
			t.Errorf("%s: breaches %v, incomplete %v", name, breachLines(m), m.Incomplete)
		}
	}
	got := ContentPaths(javaInput().Files)
	if want := []string{"app/src/main/java/module-info.java", "core/src/main/java/module-info.java"}; !slices.Equal(got, want) {
		t.Fatalf("content paths %v", got)
	}
}

func TestDirectionChanges(t *testing.T) {
	edges := func(pairs ...string) []Edge {
		out := []Edge{}
		for i, p := range pairs {
			from, to, _ := strings.Cut(p, ">")
			out = append(out, Edge{From: from, To: to, Imports: 1, Example: Location{Path: from + "/x.go", Line: i + 1}})
		}
		return out
	}
	base := Map{
		Edges:  edges("a>b", "c>d", "d>e", "f>g", "g>h", "h>i", "i>f"),
		Cycles: [][]string{{"f", "g", "h", "i"}},
	}
	head := Map{
		Edges:  edges("a>b", "b>a", "c>d", "d>e", "e>c", "f>g", "f>h", "g>h", "h>i", "i>f", "x>y"),
		Cycles: [][]string{{"a", "b"}, {"c", "d", "e"}, {"f", "g", "h", "i"}},
	}
	var got []string
	for _, c := range DirectionChanges(base, head) {
		got = append(got, fmt.Sprintf("%s %s>%s %s:%d %v", c.Kind, c.Edge.From, c.Edge.To, c.Edge.Example.Path, c.Edge.Example.Line, c.Cycle))
	}
	assertLines(t, got, []string{
		"reversed b>a b/x.go:2 []",
		"closes_cycle e>c e/x.go:5 [c d e]",
	})
	if len(DirectionChanges(head, head)) != 0 {
		t.Fatal("a map changed direction against itself")
	}
}
