package repoarch

import (
	"path"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// Kinds of boundary evidence, in the order AddedBoundaries lists them.
const (
	EvidenceViolatesRule      = "violates_rule"
	EvidenceCreatesCycle      = "creates_cycle"
	EvidenceReversesDirection = "reverses_direction"
	EvidenceNewModuleEdge     = "new_module_edge"
)

var evidenceOrder = []string{EvidenceViolatesRule, EvidenceCreatesCycle, EvidenceReversesDirection, EvidenceNewModuleEdge}

// BoundaryEvidence is an import a change adds that crosses a module
// boundary: it breaks a boundary rule, or it imports a module the importing
// module did not import in the base, reversing an import of the base,
// putting the two modules in a cycle, or adding a new edge. From and To are
// module roots of the head; Rule names the rule a violates_rule import
// breaks. Import is the import as written.
type BoundaryEvidence struct {
	Kind   string              `json:"kind"`
	At     Location            `json:"at"`
	Import syntaxanalysis.Text `json:"import"`
	From   string              `json:"from"`
	To     string              `json:"to"`
	Rule   string              `json:"rule,omitempty"`
}

// AddedBoundaries returns the boundary evidence of the imports on head lines
// a change added or replaced, as added reports them: rule violations first,
// then cycles, reversed directions and new edges, each kind in tree order.
// head is the map Build made from in. At most limit are returned; the
// second result counts the rest. Imports of tests add evidence only of
// rules, as tests add no module edges.
func AddedBoundaries(base, head Map, in Input, added func(path string, line int) bool, limit int) ([]BoundaryEvidence, int) {
	out := []BoundaryEvidence{}
	if in.Imports == nil {
		return out, 0
	}
	known := map[[2]string]bool{}
	for _, e := range base.Edges {
		known[[2]string{e.From, e.To}] = true
	}
	turned := map[[2]string]string{}
	for _, c := range DirectionChanges(base, head) {
		kind := EvidenceReversesDirection
		if c.Kind == DirectionCycle {
			kind = EvidenceCreatesCycle
		}
		turned[[2]string{c.Edge.From, c.Edge.To}] = kind
	}
	breaches := map[Location][]Breach{}
	for _, b := range head.Breaches {
		if added(b.At.Path, b.At.Line) {
			breaches[b.At] = append(breaches[b.At], b)
		}
	}
	source := map[string]bool{}
	for _, f := range in.Files {
		source[f.Path] = f.Language != "" && (f.Role == repoindex.RoleSource || f.Role == repoindex.RoleGenerated)
	}
	in.Imports(func(i repoindex.ResolvedImport) bool {
		if !added(i.Path, i.Line) {
			return true
		}
		at := Location{Path: i.Path, Line: i.Line}
		// A line can hold more imports than one; each takes the breaches of
		// the packages it reaches.
		var left []Breach
		for _, b := range breaches[at] {
			if reaches(i, b, in.GoModules) {
				out = append(out, BoundaryEvidence{Kind: EvidenceViolatesRule, At: at, Import: i.Source, From: b.From, To: b.To, Rule: b.Rule})
			} else {
				left = append(left, b)
			}
		}
		breaches[at] = left
		from, ok := head.ModuleOf(i.Path)
		if !ok || !source[i.Path] {
			return true
		}
		reached := map[string]bool{}
		for _, target := range i.Files {
			to, ok := head.ModuleOf(target)
			if !ok || to == from || reached[to] || known[[2]string{from, to}] {
				continue
			}
			reached[to] = true
			kind, ok := turned[[2]string{from, to}]
			if !ok {
				kind = EvidenceNewModuleEdge
			}
			out = append(out, BoundaryEvidence{Kind: kind, At: at, Import: i.Source, From: from, To: to})
		}
		return true
	})
	slices.SortStableFunc(out, func(a, b BoundaryEvidence) int {
		return slices.Index(evidenceOrder, a.Kind) - slices.Index(evidenceOrder, b.Kind)
	})
	if len(out) <= limit {
		return out, 0
	}
	return out[:limit], len(out) - limit
}

// reaches reports whether an import reaches the package a breach names: for
// a Go rule, the import path of a directory it reaches; for a Java rule, a
// directory whose path ends with the package's.
func reaches(i repoindex.ResolvedImport, b Breach, modules []repoindex.GoModule) bool {
	for _, target := range i.Files {
		dir := path.Dir(target)
		switch b.Rule {
		case RuleGoInternal:
			if goImportPath(modules, dir) == b.Package {
				return true
			}
		case RuleJavaModuleExports:
			if dotted := strings.ReplaceAll(dir, "/", "."); dotted == b.Package || strings.HasSuffix(dotted, "."+b.Package) {
				return true
			}
		}
	}
	return false
}

// ModuleOf returns the root of the module of the map that holds a file, or
// false for a file of a vendored or ignored area or of no listed module.
func (m Map) ModuleOf(filePath string) (string, bool) {
	for _, a := range m.Areas {
		if a.Kind != AreaGenerated && (a.Path == filePath || strings.HasSuffix(a.Path, "/") && strings.HasPrefix(filePath, a.Path)) {
			return "", false
		}
	}
	best, depth := -1, -1
	for i, module := range m.Modules {
		holds, d := strings.HasPrefix(filePath, module.Root+"/"), len(module.Root)
		if module.Root == "." {
			holds, d = len(module.Manifests) > 0 || !strings.Contains(filePath, "/"), 0
		}
		if holds && d > depth {
			best, depth = i, d
		}
	}
	if best < 0 {
		return "", false
	}
	return m.Modules[best].Root, true
}

// Of returns the owners of a file under the rules of a map Build made: those
// of the last rule that covers it, none when no rule does.
func (o Owners) Of(filePath string) []syntaxanalysis.Text {
	return ownersOf(o.Rules, filePath, &work{left: len(o.Rules)})
}
