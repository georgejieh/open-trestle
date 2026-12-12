package repoindex

import "github.com/georgejieh/da-yu/syntaxanalysis"

type graphEntry struct {
	file         int32
	kind         syntaxanalysis.EntryKind
	framework    string
	method, name int32
	dynamic      bool
	line         int32
}

// FileEntryPoint is an entry point of a file of a graph, at the first line
// of its range, as syntaxanalysis.EntryPoint describes it. Method and Name
// are repository text.
type FileEntryPoint struct {
	Path      string
	Line      int
	Kind      syntaxanalysis.EntryKind
	Framework string
	Method    syntaxanalysis.Text
	Name      syntaxanalysis.Text
	Dynamic   bool
}

// EachEntryPoint calls visit with every entry point of the graph, in tree
// order and in file order within a file, until visit returns false.
func (g *Graph) EachEntryPoint(visit func(FileEntryPoint) bool) {
	for _, e := range g.entries {
		point := FileEntryPoint{Path: g.files[e.file].entry.Path, Line: int(e.line), Kind: e.kind, Framework: e.framework,
			Method: g.names[e.method], Name: g.names[e.name], Dynamic: e.dynamic}
		if !visit(point) {
			return
		}
	}
}

// EachTopLevelDefinition calls visit with every definition of the graph
// that no definition holds other than modules, such as a package or a
// namespace, in tree order, until visit returns false.
func (g *Graph) EachTopLevelDefinition(visit func(Symbol) bool) {
	for i := range g.defs {
		if g.topLevel(int32(i)) && !visit(g.symbol(int32(i))) {
			return
		}
	}
}

// EachDefinition calls visit with every definition of the graph, in tree
// order and in file order within a file, until visit returns false.
func (g *Graph) EachDefinition(visit func(Symbol) bool) {
	for i := range g.defs {
		if !visit(g.symbol(int32(i))) {
			return
		}
	}
}

// QualifiedReference is a reference written with a qualifier, such as the
// package of a Go call, at the first line of its range. Qualifier and Name
// are repository text.
type QualifiedReference struct {
	Path      string
	Line      int
	Kind      syntaxanalysis.ReferenceKind
	Qualifier syntaxanalysis.Text
	Name      syntaxanalysis.Text
}

// EachQualifiedReference calls visit with every reference of the graph
// that has a qualifier, in tree order and in file order within a file,
// until visit returns false.
func (g *Graph) EachQualifiedReference(visit func(QualifiedReference) bool) {
	for _, r := range g.refs {
		if r.qualifier == 0 {
			continue
		}
		ref := QualifiedReference{Path: g.files[r.file].entry.Path, Line: int(r.rng.startLine), Kind: r.kind, Qualifier: g.names[r.qualifier], Name: g.names[r.name]}
		if !visit(ref) {
			return
		}
	}
}

func (g *Graph) topLevel(i int32) bool {
	for p, depth := g.defs[i].parent, 0; p >= 0; p, depth = g.defs[p].parent, depth+1 {
		if depth == 256 || g.defs[p].kind != syntaxanalysis.KindModule {
			return false
		}
	}
	return true
}

// ReferencingFiles returns the files with a reference of exactly this name,
// each once, in tree order. A reference is a syntactic candidate: the file
// may name another definition of the same name.
func (g *Graph) ReferencingFiles(name string) []string {
	out := []string{}
	id, ok := g.nameIDs[name]
	if !ok {
		return out
	}
	last := int32(-1)
	for _, r := range g.refsByName.get(id) {
		if file := g.refs[r].file; file != last {
			last = file
			out = append(out, g.files[file].entry.Path)
		}
	}
	return out
}
