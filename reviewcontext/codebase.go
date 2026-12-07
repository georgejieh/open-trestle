package reviewcontext

import (
	"slices"

	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/repoarch"
	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// maxBoundaryEvidence bounds the boundary evidence the facts list; the
// review lists fewer and counts the rest.
const maxBoundaryEvidence = 64

// maxTouchedFeatures bounds the touched features the facts list; the review
// lists fewer and counts the rest.
const maxTouchedFeatures = 64

// Codebase returns the codebase facts of a change from the maps of its base
// and head, headInput being the input of the head map. The overview comes
// from the base map alone. The first review.MaxCodebaseFiles changed files
// are placed in their head module, or their base module when the change
// deletes them, with their owners under the base CODEOWNERS rules; the rest
// are counted. The boundary evidence is that of the imports on the changed
// head lines; a file whose changed lines are approximate is counted as not
// examined, and makes the change incomplete. The touched features are those
// of the changed files in either map; a reason either map's features may be
// incomplete, other than its public API limit, is named and makes the change
// incomplete. Repository text leaves its Text wrapper here, as data for the
// packet.
func Codebase(base, head repoarch.Map, headInput repoarch.Input, changes []repoindex.Change) *review.CodebaseFacts {
	facts := &review.CodebaseFacts{BaseCommit: base.Commit, Complete: base.Complete, Incomplete: slices.Clone(base.Incomplete), Rules: slices.Clone(base.Rules),
		Change: review.CodebaseChange{Complete: head.Complete}}
	owners := map[string]int{}
	for _, rule := range base.Owners.Rules {
		for _, owner := range rule.Owners {
			owners[owner.Untrusted()] = 0
		}
	}
	for name := range owners {
		facts.Owners = append(facts.Owners, name)
	}
	slices.Sort(facts.Owners)
	for i, name := range facts.Owners {
		owners[name] = i
	}
	ownerIndexes := func(values []syntaxanalysis.Text) []int {
		var out []int
		for _, v := range values {
			out = append(out, owners[v.Untrusted()])
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	modules := map[string]int{}
	for i, m := range base.Modules {
		modules[m.Root] = i
		facts.Modules = append(facts.Modules, review.CodebaseModule{Root: m.Root, Level: m.Level, Languages: slices.Clone(m.Languages), Files: m.Files, Owners: ownerIndexes(m.Owners)})
	}
	for _, e := range base.Edges {
		facts.Edges = append(facts.Edges, review.CodebaseEdge{From: modules[e.From], To: modules[e.To], Imports: e.Imports})
	}
	// moduleIndex names a head module the base lacks after the base modules.
	moduleIndex := func(root string) int {
		if i, ok := modules[root]; ok {
			return i
		}
		i := len(base.Modules) + len(facts.Change.NewModules)
		modules[root] = i
		facts.Change.NewModules = append(facts.Change.NewModules, root)
		return i
	}
	added := map[string][]repoindex.LineRange{}
	for _, c := range changes {
		if c.Approximation != "" {
			facts.Change.FilesNotExamined++
			facts.Change.Complete = false
		} else if c.Path != "" {
			added[c.Path] = append(added[c.Path], c.HeadLines...)
		}
		if len(facts.Change.Files) == review.MaxCodebaseFiles {
			facts.Change.FilesNotListed++
			continue
		}
		path, m := c.Path, head
		if path == "" {
			path, m = c.BasePath, base
		}
		file := review.CodebaseFile{Path: path, Module: -1, Owners: ownerIndexes(base.Owners.Of(path))}
		if root, ok := m.ModuleOf(path); ok {
			file.Module = moduleIndex(root)
		}
		facts.Change.Files = append(facts.Change.Files, file)
	}
	evidence, omitted := repoarch.AddedBoundaries(base, head, headInput, func(path string, line int) bool {
		return slices.ContainsFunc(added[path], func(r repoindex.LineRange) bool { return r.Start <= line && line <= r.End })
	}, maxBoundaryEvidence)
	for _, e := range evidence {
		facts.Change.Boundaries = append(facts.Change.Boundaries, review.CodebaseBoundary{Path: e.At.Path, Line: e.At.Line, Import: e.Import.Untrusted(),
			From: moduleIndex(e.From), To: moduleIndex(e.To), Kind: e.Kind, Rule: e.Rule})
	}
	facts.Change.BoundariesNotListed = omitted
	touched, notListed := repoarch.TouchedFeatures(base, head, changes, maxTouchedFeatures)
	for _, t := range touched {
		f := t.Feature
		facts.Change.Features = append(facts.Change.Features, review.CodebaseFeature{Change: t.Change, Kind: string(f.Kind), Framework: f.Framework,
			Method: f.Method.Untrusted(), Name: f.Name.Untrusted(), Dynamic: f.Dynamic, FromPath: f.FromPath, Path: f.At.Path, Line: f.At.Line, Module: moduleIndex(f.Module)})
	}
	facts.Change.FeaturesNotListed = notListed
	reasons := slices.DeleteFunc(slices.Concat(base.FeaturesIncomplete, head.FeaturesIncomplete), func(reason string) bool { return reason == repoarch.ReasonPublicAPI })
	slices.Sort(reasons)
	facts.Change.FeaturesIncomplete = slices.Compact(reasons)
	facts.Change.Complete = facts.Change.Complete && len(facts.Change.FeaturesIncomplete) == 0
	return facts
}
