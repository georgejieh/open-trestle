package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"

	"github.com/georgejieh/da-yu/repoarch"
	"github.com/georgejieh/da-yu/repoindex"
	"github.com/georgejieh/da-yu/repoprofile"
	"github.com/georgejieh/da-yu/syntaxanalysis"
)

// `yu codebase` describes the structure of a commit of the checkout in
// the current directory: its modules and their packages, the imports
// between them with levels and cycles, the imports that cross a boundary
// their language defines, its generated, vendored and ignored areas, its
// owners, its features, its public API and its conventions. It reads the
// commit through the repository index from the Git object store, never from
// the working tree, and runs nothing.

const codebaseContract = "da-yu/codebase"

// codebaseReport is the JSON document of `yu codebase --format json`.
type codebaseReport struct {
	Contract      string `json:"contract"`
	SchemaVersion int    `json:"schema_version"`
	repoarch.Map
	Conventions repoprofile.Conventions `json:"conventions"`
}

func writeCodebaseUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: yu codebase [--commit REF] [--format text|json] [--directory PATH]   (modules, the imports between them, generated, vendored and ignored areas, owners, features, public API and conventions; see docs/codebase.md)")
}

func runCodebase(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var f indexFlags
	format := "text"
	flags := flag.NewFlagSet("yu codebase", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&f.directory, "directory", "", "")
	flags.StringVar(&f.commit, "commit", "HEAD", "")
	flags.StringVar(&format, "format", "text", "")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		if errors.Is(err, flag.ErrHelp) {
			writeCodebaseUsage(stdout)
			return 0
		}
		writeCodebaseUsage(stderr)
		return 2
	}
	if format != "text" && format != "json" {
		return codebaseFail(stderr, 2, "--format must be text or json")
	}
	s, err := openIndexSession(ctx, f)
	if err != nil {
		return codebaseFail(stderr, 1, "%v", err)
	}
	defer s.close()
	revision, err := s.commit(ctx, f.commit)
	if err != nil {
		return codebaseFail(stderr, 2, "--commit: %v", err)
	}
	graph, err := s.ensureIndexed(ctx, revision, stderr)
	if err != nil {
		return codebaseFail(stderr, 1, "%v", err)
	}
	m, err := commitMap(ctx, s, graph)
	if err != nil {
		return codebaseFail(stderr, 1, "a file of the commit could not be read: %v", err)
	}
	conventions, err := commitConventions(ctx, s, graph)
	if err != nil {
		return codebaseFail(stderr, 1, "a file of the commit could not be read: %v", err)
	}
	if format == "json" {
		return writeIndexJSON(stdout, stderr, codebaseReport{Contract: codebaseContract, SchemaVersion: 1, Map: m, Conventions: conventions})
	}
	writeCodebaseText(newOutPrinter(ctx, stdout), m, conventions)
	return 0
}

// commitMap builds the map of an indexed commit, reading the files it
// needs from the commit.
func commitMap(ctx context.Context, s *indexSession, graph *repoindex.Graph) (repoarch.Map, error) {
	limits := repoarch.DefaultLimits()
	contents, err := readCommitFiles(ctx, s, graph, repoarch.ContentPaths(graph.Files()), limits.MaxFileBytes)
	if err != nil {
		return repoarch.Map{}, err
	}
	return repoarch.Build(repoarch.GraphInput(graph, contents), limits), nil
}

// commitConventions measures the conventions of an indexed commit,
// reading its linter configuration files from the commit.
func commitConventions(ctx context.Context, s *indexSession, graph *repoindex.Graph) (repoprofile.Conventions, error) {
	files := graph.Files()
	contents, err := readCommitFiles(ctx, s, graph, repoprofile.LinterConfigPaths(files), repoprofile.MaxFileBytes)
	if err != nil {
		return repoprofile.Conventions{}, err
	}
	return repoprofile.DetectConventions(repoprofile.ConventionInput{Files: files, Imports: graph.EachImport, Definitions: graph.EachDefinition,
		References: graph.EachQualifiedReference, Contents: contents}), nil
}

func codebaseFail(stderr io.Writer, code int, format string, values ...any) int {
	fmt.Fprintf(stderr, "yu codebase: "+format+"\n", values...)
	return code
}

func writeCodebaseText(p outPrinter, m repoarch.Map, c repoprofile.Conventions) {
	line := func(text string) { p.say("%s", text) }
	count := func(n int, noun string) string { return fmt.Sprintf("%d %s%s", n, noun, initPlural(n)) }
	edge := func(e repoarch.Edge) string {
		return fmt.Sprintf("%s -> %s: %s, first at %s:%d", codebaseText(e.From), codebaseText(e.To), count(e.Imports, "import"), codebaseText(e.Example.Path), e.Example.Line)
	}
	p.heading("Codebase at " + shortCommit(m.Commit))
	p.aside("From the repository index; nothing was run.")
	if !m.Complete {
		p.note(p.style.markOf(healthAttention), "Incomplete: "+strings.Join(m.Incomplete, ", ")+". See docs/codebase.md.")
	}
	if len(m.FeaturesIncomplete) > 0 {
		p.note(p.style.markOf(healthAttention), "Features incomplete: "+strings.Join(m.FeaturesIncomplete, ", ")+". See docs/codebase.md.")
	}

	p.sayVerbatim("")
	p.heading(fmt.Sprintf("Modules (%d)", len(m.Modules)))
	for _, module := range m.Modules {
		manifests := "no manifest"
		if len(module.Manifests) > 0 {
			manifests = codebaseList(module.Manifests)
		}
		line("  " + codebaseText(module.Root) + " (" + manifests + ")")
		facts := fmt.Sprintf("level %d, %s", module.Level, count(module.Files, "file"))
		if len(module.Languages) > 0 {
			facts += ": " + strings.Join(module.Languages, ", ")
		}
		line("    " + facts)
		if len(module.Owners) > 0 {
			line("    owners: " + codebaseOwners(module.Owners))
		}
		if module.Unresolved > 0 {
			line(fmt.Sprintf("    imports from outside the repository: %d", module.Unresolved))
		}
		if len(module.Packages) > 0 {
			packages := make([]string, len(module.Packages))
			for i, pkg := range module.Packages {
				packages[i] = fmt.Sprintf("%s (level %d)", codebaseText(pkg.Path), pkg.Level)
			}
			line("    packages: " + strings.Join(packages, ", "))
		}
		for _, e := range module.Edges {
			line("    " + edge(e))
		}
		for _, cycle := range module.Cycles {
			line("    cycle: " + codebaseList(cycle))
		}
	}

	p.sayVerbatim("")
	p.heading(fmt.Sprintf("Imports between modules (%d)", len(m.Edges)))
	for _, e := range m.Edges {
		line("  " + edge(e))
	}
	if len(m.Edges) == 0 {
		line("  none")
	}

	p.sayVerbatim("")
	p.heading("Cycles between modules")
	for _, cycle := range m.Cycles {
		line("  " + codebaseList(cycle) + " import each other")
	}
	if len(m.Cycles) == 0 {
		line("  none")
	}

	p.sayVerbatim("")
	p.heading(fmt.Sprintf("Boundary breaches (%d)", len(m.Breaches)))
	for _, b := range m.Breaches {
		line(fmt.Sprintf("  %s:%d: %s (%s)", codebaseText(b.At.Path), b.At.Line, codebaseText(b.Reason), b.Rule))
	}
	if len(m.Breaches) == 0 {
		line("  none")
	}

	p.sayVerbatim("")
	p.heading(fmt.Sprintf("Areas (%d)", len(m.Areas)))
	for _, a := range m.Areas {
		line(fmt.Sprintf("  %s %s: %s", a.Kind, codebaseText(a.Path), count(a.Files, "file")))
	}
	if len(m.Areas) == 0 {
		line("  none")
	}

	p.sayVerbatim("")
	p.heading(fmt.Sprintf("Features (%d)", len(m.Features)))
	for _, f := range m.Features {
		line("  " + codebaseFeature(f))
	}
	if len(m.Features) == 0 {
		line("  none")
	}

	p.sayVerbatim("")
	p.heading(fmt.Sprintf("Public API (%d)", len(m.PublicAPI)))
	for _, s := range m.PublicAPI {
		line(fmt.Sprintf("  %s (%s) at %s:%d, %s", codebaseText(s.Name.Untrusted()), s.Kind, codebaseText(s.At.Path), s.At.Line, codebaseAPIReason(s)))
	}
	if len(m.PublicAPI) == 0 {
		line("  none")
	}

	p.sayVerbatim("")
	writeConventionsText(p, c)

	p.sayVerbatim("")
	p.heading("Owners")
	if m.Owners.File == "" {
		line("  no CODEOWNERS file")
		return
	}
	line(fmt.Sprintf("  from %s, %s", codebaseText(m.Owners.File), count(len(m.Owners.Rules), "rule")))
	for _, rule := range m.Owners.Rules {
		owners := "no owner"
		if len(rule.Owners) > 0 {
			owners = codebaseOwners(rule.Owners)
		}
		line(fmt.Sprintf("  line %d: %s %s", rule.Line, codebaseText(rule.Pattern.Untrusted()), owners))
	}
}

// writeConventionsText prints the conventions section: naming styles,
// libraries, call markers and linter rules, each with what a bound left
// out.
func writeConventionsText(p outPrinter, c repoprofile.Conventions) {
	line := func(text string) { p.say("%s", text) }
	group := func(title string, lines []string, notListed int) {
		line("  " + title)
		for _, l := range lines {
			line("    " + l)
		}
		if len(lines) == 0 {
			line("    none")
		}
		if notListed > 0 {
			line(fmt.Sprintf("    and %d more not listed", notListed))
		}
	}
	p.heading("Conventions")
	var naming []string
	for _, n := range c.Naming {
		naming = append(naming, fmt.Sprintf("%s %s: %s, %d of %d, at %s", n.Language, n.Kind, n.Style, n.Count, n.Of, codebaseAt(n.Examples)))
	}
	group("Naming", naming, c.NamingNotListed)
	var libraries []string
	for _, u := range c.Libraries {
		libraries = append(libraries, fmt.Sprintf("%s %s %s: %d file%s, at %s", u.Language, u.Purpose, u.Name, u.Count, initPlural(u.Count), codebaseAt(u.Examples)))
	}
	group("Libraries", libraries, c.LibrariesNotListed)
	var markers []string
	for _, u := range c.Markers {
		markers = append(markers, fmt.Sprintf("%s %s %s: %d call%s, at %s", u.Language, u.Purpose, u.Name, u.Count, initPlural(u.Count), codebaseAt(u.Examples)))
	}
	group("Call markers", markers, c.MarkersNotListed)
	var linters []string
	for _, l := range c.Linters {
		rules := "no rules enabled"
		switch {
		case l.Status == repoprofile.LinterNotRead:
			rules = "could not read"
		case l.Status == repoprofile.LinterNotParsed:
			rules = "present, not read: it is code"
		case len(l.Rules) > 0:
			rules = codebaseList(l.Rules)
		}
		if l.RulesNotListed > 0 {
			rules += fmt.Sprintf(" and %d more", l.RulesNotListed)
		}
		linters = append(linters, fmt.Sprintf("%s (%s): %s", codebaseText(l.Path), l.Tool, rules))
	}
	group("Linter rules", linters, 0)
}

// codebaseAt lists example locations as path:line.
func codebaseAt(examples []repoprofile.Location) string {
	at := make([]string, len(examples))
	for i, e := range examples {
		at[i] = fmt.Sprintf("%s:%d", codebaseText(e.Path), e.Line)
	}
	return strings.Join(at, ", ")
}

// codebaseFeature is a feature as one line: its kind, method and name, its
// framework and where it is.
func codebaseFeature(f repoarch.Feature) string {
	parts := []string{string(f.Kind)}
	if !f.Method.Empty() {
		parts = append(parts, codebaseText(f.Method.Untrusted()))
	}
	switch {
	case f.Dynamic:
		parts = append(parts, "(name built at run time)")
	case !f.Name.Empty():
		parts = append(parts, codebaseText(f.Name.Untrusted()))
	}
	framework := f.Framework
	if f.FromPath {
		framework += " by path"
	}
	return fmt.Sprintf("%s: %s, %s:%d", strings.Join(parts, " "), framework, codebaseText(f.At.Path), f.At.Line)
}

// codebaseAPIReason says why a definition is public API: the rule that
// declares it and the modules that use it.
func codebaseAPIReason(s repoarch.APISymbol) string {
	var reasons []string
	if s.Declared != "" {
		reasons = append(reasons, s.Declared)
	}
	if s.Users > 0 {
		used := "used from " + codebaseList(s.UsedBy)
		if s.Users > len(s.UsedBy) {
			used += fmt.Sprintf(" and %d more", s.Users-len(s.UsedBy))
		}
		reasons = append(reasons, used)
	}
	return strings.Join(reasons, "; ")
}

// codebaseText is repository text as a terminal may show it: as written
// when every character is graphic, quoted otherwise.
func codebaseText(text string) string {
	if strings.IndexFunc(text, func(r rune) bool { return !unicode.IsGraphic(r) }) < 0 {
		return text
	}
	return strconv.QuoteToGraphic(text)
}

func codebaseList(values []string) string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = codebaseText(v)
	}
	return strings.Join(out, ", ")
}

func codebaseOwners(owners []syntaxanalysis.Text) string {
	out := make([]string, len(owners))
	for i, owner := range owners {
		out[i] = codebaseText(owner.Untrusted())
	}
	return strings.Join(out, " ")
}
