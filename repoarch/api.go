package repoarch

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// Rules that make a definition public API by where it is declared.
const (
	// DeclaredGoPackage: a package outside any internal or testdata
	// directory, other than package main.
	DeclaredGoPackage = "go_package"
	// DeclaredPackageJSON: a file that the main or exports field of its
	// package.json names.
	DeclaredPackageJSON = "package_json"
	// DeclaredRustLib: src/lib.rs next to a Cargo.toml.
	DeclaredRustLib = "rust_lib"
	// DeclaredPythonInit: the __init__.py of a package.
	DeclaredPythonInit = "python_init"
	// DeclaredPublicType: a public Java or C# type.
	DeclaredPublicType = "public_type"
)

// maxAPIUsers bounds the modules an APISymbol lists.
const maxAPIUsers = 16

// APISymbol is an exported top-level definition of a source file that
// other code can use: one its language or package declares public, or one
// that files of other modules reference. Declared names the rule that
// declares it, if any. UsedBy lists, in root order, up to maxAPIUsers
// other modules with a file that imports its module and references its
// name or imports it by name; Users counts them all. References are
// matched by name, not resolved, so a use is a candidate. Name is the
// qualified name, with the receiver type of a method.
type APISymbol struct {
	Name     syntaxanalysis.Text           `json:"name"`
	Kind     syntaxanalysis.DefinitionKind `json:"kind"`
	At       Location                      `json:"at"`
	Module   string                        `json:"module"`
	Declared string                        `json:"declared,omitempty"`
	UsedBy   []string                      `json:"used_by"`
	Users    int                           `json:"users"`
}

// apiCandidate is an exported top-level definition of a source file of a
// module, with the name a use writes.
type apiCandidate struct {
	symbol APISymbol
	name   string
	module int
}

// handler is an exported function of a route file named for the HTTP
// method it serves, or MethodFallback.
type handler struct {
	method string
	line   int
}

var publicTypeKinds = []syntaxanalysis.DefinitionKind{syntaxanalysis.KindClass, syntaxanalysis.KindStruct, syntaxanalysis.KindInterface,
	syntaxanalysis.KindEnum, syntaxanalysis.KindType}

// definitions reads the top-level definitions of the commit: the exported
// ones of source files as public API candidates, and the handlers of the
// route files, which map each to its framework.
func (b *builder) definitions(entryFiles map[string]bool, routeFiles map[string]string) ([]apiCandidate, map[string][]handler) {
	var candidates []apiCandidate
	handlers := map[string][]handler{}
	if b.in.Definitions == nil {
		return candidates, handlers
	}
	goPackages := map[string]string{}
	b.in.Definitions(func(s repoindex.Symbol) bool {
		m, ok := b.members[s.Path]
		if !ok || !m.source {
			return true
		}
		if s.Kind == syntaxanalysis.KindModule {
			if s.Language == syntaxanalysis.LanguageGo {
				goPackages[s.Path] = s.Name.Untrusted()
			}
			return true
		}
		if !s.Exported {
			return true
		}
		line, name := s.NameRange.Start.Line, s.Name.Untrusted()
		if framework, ok := routeFiles[s.Path]; ok {
			if method, ok := syntaxanalysis.HTTPMethod(name); ok && method == name {
				handlers[s.Path] = append(handlers[s.Path], handler{method, line})
			} else if framework == FrameworkSvelteKit && name == "fallback" {
				handlers[s.Path] = append(handlers[s.Path], handler{MethodFallback, line})
			}
		}
		qualified := s.QualifiedName.Untrusted()
		if !s.Container.Empty() {
			qualified = s.Container.Untrusted() + "." + name
		}
		candidates = append(candidates, apiCandidate{name: name, module: m.module, symbol: APISymbol{Name: syntaxanalysis.NewText(qualified), Kind: s.Kind,
			At: Location{Path: s.Path, Line: line}, Module: b.m.Modules[m.module].Root, Declared: b.declared(s, entryFiles, goPackages)}})
		return true
	})
	return candidates, handlers
}

// declared returns the rule that declares a definition public API, or "".
// goPackages holds the package each Go file declares, read before its
// other definitions.
func (b *builder) declared(s repoindex.Symbol, entryFiles map[string]bool, goPackages map[string]string) string {
	dir := path.Dir(s.Path)
	switch {
	case entryFiles[s.Path]:
		return DeclaredPackageJSON
	case s.Language == syntaxanalysis.LanguageGo:
		pkg := goPackages[s.Path]
		if pkg != "" && pkg != "main" && !slices.ContainsFunc(strings.Split(dir, "/"), func(d string) bool { return d == "internal" || d == "testdata" }) {
			return DeclaredGoPackage
		}
	case s.Language == syntaxanalysis.LanguageRust:
		if path.Base(s.Path) == "lib.rs" && path.Base(dir) == "src" && b.present[path.Join(path.Dir(dir), "Cargo.toml")] {
			return DeclaredRustLib
		}
	case s.Language == syntaxanalysis.LanguagePython:
		if path.Base(s.Path) == "__init__.py" {
			return DeclaredPythonInit
		}
	case s.Language == syntaxanalysis.LanguageJava || s.Language == syntaxanalysis.LanguageCSharp:
		if slices.Contains(publicTypeKinds, s.Kind) {
			return DeclaredPublicType
		}
	}
	return ""
}

// publicAPI returns the candidates that a rule declares public or that
// other modules use, in module and tree order, at most MaxPublicAPI.
func (b *builder) publicAPI(candidates []apiCandidate) []APISymbol {
	byName := map[string][]int{}
	for i, c := range candidates {
		byName[c.name] = append(byName[c.name], i)
	}
	out := []APISymbol{}
	for name, indexes := range byName {
		var files []string
		if b.in.ReferencingFiles != nil {
			files = b.in.ReferencingFiles(name)
		}
		for _, i := range indexes {
			c := candidates[i]
			users := map[int]bool{}
			for _, f := range files {
				if m, ok := b.members[f]; ok && m.module != c.module && b.imported[fileModule{f, c.module}] {
					users[m.module] = true
				}
			}
			for _, m := range b.named[nameModule{name, c.module}] {
				users[m] = true
			}
			if c.symbol.Declared == "" && len(users) == 0 {
				continue
			}
			modules := slices.Sorted(maps.Keys(users))
			s := c.symbol
			s.Users, s.UsedBy = len(modules), []string{}
			for _, m := range modules[:min(len(modules), maxAPIUsers)] {
				s.UsedBy = append(s.UsedBy, b.m.Modules[m].Root)
			}
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(x, y APISymbol) int {
		return cmp.Or(cmp.Compare(x.Module, y.Module), cmp.Compare(x.At.Path, y.At.Path), cmp.Compare(x.At.Line, y.At.Line),
			cmp.Compare(x.Name.Untrusted(), y.Name.Untrusted()), cmp.Compare(x.Kind, y.Kind))
	})
	if len(out) > b.limits.MaxPublicAPI {
		b.cut(ReasonPublicAPI)
		out = out[:b.limits.MaxPublicAPI]
	}
	return out
}
