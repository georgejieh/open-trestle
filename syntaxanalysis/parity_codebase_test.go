package syntaxanalysis_test

import (
	"path"
	"slices"
	"testing"

	"github.com/georgejieh/open-trestle/repoarch"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// TestParityCodebaseMaps builds the codebase map of each launch language's
// fixture from its index: the module holding main is rooted at the
// fixture's manifest (a top-level directory group for a language without
// one), lists the language, and keeps main's import of other as a package
// edge when they are in different directories.
func TestParityCodebaseMaps(t *testing.T) {
	for _, language := range syntaxanalysis.LaunchLanguages() {
		t.Run(string(language), func(t *testing.T) {
			c := newParityCase(t, language)
			m := repoarch.Build(repoarch.GraphInput(c.headGraph(t), nil), repoarch.Limits{})
			f := c.fixture
			root := "."
			if f.manifest != "" {
				root = path.Dir(f.manifest)
			}
			from, to := path.Dir(f.main), path.Dir(f.other)
			i := slices.IndexFunc(m.Modules, func(module repoarch.Module) bool { return module.Root == root })
			if i < 0 {
				t.Fatalf("no module at %s: %+v", root, m.Modules)
			}
			module := m.Modules[i]
			if f.manifest != "" && !slices.Contains(module.Manifests, f.manifest) {
				t.Errorf("manifests %v lack %s", module.Manifests, f.manifest)
			}
			if !slices.Contains(module.Languages, string(language)) {
				t.Errorf("languages %v lack %s", module.Languages, language)
			}
			for _, p := range []string{from, to} {
				if !slices.ContainsFunc(module.Packages, func(pkg repoarch.Package) bool { return pkg.Path == p }) {
					t.Errorf("no package %s in %+v", p, module.Packages)
				}
			}
			if from != to && !slices.ContainsFunc(module.Edges, func(e repoarch.Edge) bool { return e.From == from && e.To == to && e.Example.Path == f.main }) {
				t.Errorf("no edge %s -> %s in %+v", from, to, module.Edges)
			}
			if len(m.Cycles) != 0 || len(module.Cycles) != 0 {
				t.Errorf("cycles %v %v", m.Cycles, module.Cycles)
			}
		})
	}
}
