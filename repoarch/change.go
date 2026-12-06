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

// How a change touches a feature.
const (
	FeatureAdded   = "added"
	FeatureChanged = "changed"
	FeatureRemoved = "removed"
)

// TouchedFeature is a feature of a file a change adds, edits, moves or
// deletes. Feature is the head's feature, or the base's for a removed one.
type TouchedFeature struct {
	Change  string  `json:"change"`
	Feature Feature `json:"feature"`
}

// featureKey identifies a feature within its file.
type featureKey struct {
	kind         syntaxanalysis.EntryKind
	framework    string
	method, name string
	dynamic      bool
}

func keyOf(f Feature) featureKey {
	return featureKey{f.Kind, f.Framework, f.Method.Untrusted(), f.Name.Untrusted(), f.Dynamic}
}

// TouchedFeatures returns the features of the files a change touches, from
// the maps of its base and head. Each head feature of a changed head file is
// added when the file's base version has no feature of the same kind,
// framework, method and name, and changed when it has one; then each
// feature of a changed base file that the head version lacks is removed,
// as is every feature of a file the change deletes. Added and changed
// features are in the head map's order, removed ones in the base map's. At
// most limit are returned; the second result counts the rest. A map whose
// FeaturesIncomplete is not empty may lack features a change touches.
func TouchedFeatures(base, head Map, changes []repoindex.Change, limit int) ([]TouchedFeature, int) {
	basePathOf, headPathOf := map[string]string{}, map[string]string{}
	for _, c := range changes {
		if c.Path != "" {
			basePathOf[c.Path] = c.BasePath
		}
		if c.BasePath != "" {
			headPathOf[c.BasePath] = c.Path
		}
	}
	keys := func(m Map, files map[string]string) map[string]map[featureKey]bool {
		out := map[string]map[featureKey]bool{}
		for _, f := range m.Features {
			if _, ok := files[f.At.Path]; ok {
				if out[f.At.Path] == nil {
					out[f.At.Path] = map[featureKey]bool{}
				}
				out[f.At.Path][keyOf(f)] = true
			}
		}
		return out
	}
	baseKeys, headKeys := keys(base, headPathOf), keys(head, basePathOf)
	out := []TouchedFeature{}
	for _, f := range head.Features {
		basePath, ok := basePathOf[f.At.Path]
		if !ok {
			continue
		}
		change := FeatureAdded
		if baseKeys[basePath][keyOf(f)] {
			change = FeatureChanged
		}
		out = append(out, TouchedFeature{Change: change, Feature: f})
	}
	for _, f := range base.Features {
		headPath, ok := headPathOf[f.At.Path]
		if ok && !headKeys[headPath][keyOf(f)] {
			out = append(out, TouchedFeature{Change: FeatureRemoved, Feature: f})
		}
	}
	limit = max(limit, 0)
	if len(out) <= limit {
		return out, 0
	}
	return out[:limit], len(out) - limit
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
