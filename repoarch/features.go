package repoarch

import (
	"cmp"
	"slices"

	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// Feature is an entry point of the commit in the file and module that hold
// it: a route, a command, a UI entry or a program main. Kind, Framework,
// Method, Name and Dynamic are as syntaxanalysis.EntryPoint gives them.
// FromPath marks a route or page that its framework derives from the
// file's path; its framework is one of the Framework constants of this
// package, and At is the file's first line, or the line of the exported
// handler that gives the method. An empty method is not known, and
// MethodFallback stands for the methods without a handler of their own.
type Feature struct {
	Kind      syntaxanalysis.EntryKind `json:"kind"`
	Framework string                   `json:"framework"`
	Method    syntaxanalysis.Text      `json:"method,omitzero"`
	Name      syntaxanalysis.Text      `json:"name,omitzero"`
	Dynamic   bool                     `json:"dynamic,omitempty"`
	FromPath  bool                     `json:"from_path,omitempty"`
	At        Location                 `json:"at"`
	Module    string                   `json:"module"`
}

var entryOrder = syntaxanalysis.EntryKinds()

func compareFeatures(a, c Feature) int {
	return cmp.Or(cmp.Compare(slices.Index(entryOrder, a.Kind), slices.Index(entryOrder, c.Kind)),
		cmp.Compare(a.At.Path, c.At.Path), cmp.Compare(a.At.Line, c.At.Line),
		cmp.Compare(a.Method.Untrusted(), c.Method.Untrusted()), cmp.Compare(a.Name.Untrusted(), c.Name.Untrusted()),
		cmp.Compare(a.Framework, c.Framework))
}

// fileModule is a file and a module it imports; nameModule is a name and
// the module it is imported from.
type (
	fileModule struct {
		file   string
		module int
	}
	nameModule struct {
		name   string
		module int
	}
)

// noteImport records the other modules an import of a file of the map
// reaches, and the module of the file under the name the import names.
func (b *builder) noteImport(i repoindex.ResolvedImport, from member, members map[string]member) {
	name := i.Name.Untrusted()
	var reached []int
	for _, target := range i.Files {
		to, ok := members[target]
		if !ok || to.module == from.module || slices.Contains(reached, to.module) {
			continue
		}
		reached = append(reached, to.module)
		b.imported[fileModule{i.Path, to.module}] = true
		if name != "" {
			key := nameModule{name, to.module}
			b.named[key] = append(b.named[key], from.module)
		}
	}
}

// featureMap adds the features and the public API of the commit.
func (b *builder) featureMap() {
	packages := b.readPackages()
	routes := b.npmRoutes(packages)
	b.razorRoutes(routes)
	entryFiles := map[string]bool{}
	for _, p := range packages {
		for _, f := range p.entries {
			entryFiles[f] = true
		}
	}
	handlerFiles := map[string]string{}
	for p, r := range routes {
		if r.methods {
			handlerFiles[p] = r.framework
		}
	}
	candidates, handlers := b.definitions(entryFiles, handlerFiles)

	features := b.indexedFeatures()
	for p, r := range routes {
		f := Feature{Kind: r.kind, Framework: r.framework, Method: syntaxanalysis.NewText(r.method), Name: syntaxanalysis.NewText(r.name), FromPath: true,
			At: Location{Path: p, Line: 1}, Module: b.m.Modules[b.members[p].module].Root}
		if !r.methods || len(handlers[p]) == 0 {
			features = append(features, f)
			continue
		}
		for _, h := range handlers[p] {
			f.Method, f.At.Line = syntaxanalysis.NewText(h.method), h.line
			features = append(features, f)
		}
	}
	slices.SortStableFunc(features, compareFeatures)
	if len(features) > b.limits.MaxFeatures {
		b.cut(ReasonFeatures)
		features = features[:b.limits.MaxFeatures]
	}
	b.m.Features = features
	b.m.PublicAPI = b.publicAPI(candidates)
}

// indexedFeatures returns the entry points the index recorded in the
// files of the map, leaving out those of tests.
func (b *builder) indexedFeatures() []Feature {
	out := []Feature{}
	if b.in.EntryPoints == nil {
		return out
	}
	b.in.EntryPoints(func(e repoindex.FileEntryPoint) bool {
		m, ok := b.members[e.Path]
		if !ok || m.role == repoindex.RoleTest {
			return true
		}
		out = append(out, Feature{Kind: e.Kind, Framework: e.Framework, Method: e.Method, Name: e.Name, Dynamic: e.Dynamic,
			At: Location{Path: e.Path, Line: e.Line}, Module: b.m.Modules[m.module].Root})
		return true
	})
	return out
}
