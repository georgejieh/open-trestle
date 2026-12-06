package syntaxanalysis

import "slices"

// Capability is a review capability whose depth depends on the language.
type Capability string

// Capabilities in table order.
const (
	CapabilitySyntax               Capability = "syntax_and_symbols"
	CapabilityReferenceGraph       Capability = "reference_graph"
	CapabilityValueUses            Capability = "value_use_references"
	CapabilitySemanticImpact       Capability = "semantic_impact"
	CapabilityTestRun              Capability = "repository_test_run"
	CapabilityLinters              Capability = "linters"
	CapabilityTestFrameworks       Capability = "test_framework_detection"
	CapabilityModelWrittenTests    Capability = "model_written_tests"
	CapabilityRemovedLines         Capability = "removed_lines_context"
	CapabilityPatternHygiene       Capability = "pattern_hygiene"
	CapabilityStyleGuidance        Capability = "style_guidance"
	CapabilitySpecialistRouting    Capability = "specialist_routing"
	CapabilityDependencyManifests  Capability = "dependency_manifests"
	CapabilityTestFileNaming       Capability = "test_file_naming"
	CapabilityEntryPoints          Capability = "entry_points"
	CapabilityDependencyAdvisories Capability = "dependency_advisories"
)

// Support says whether a capability works for a language.
type Support string

const (
	Supported     Support = "supported"
	NotApplicable Support = "not_applicable"
	NotYet        Support = "not_yet"
)

// Parity is the declared support of one capability for one language. Reason
// says why a capability does not apply, and Step names the step of the
// language parity plan that fills a not-yet cell.
type Parity struct {
	Support Support
	Reason  string
	Step    int
}

// parityRow declares one capability: the languages it supports, those it
// does not apply to, and the plan step that brings every other launch
// language up to it.
type parityRow struct {
	capability    Capability
	supported     []Language
	notApplicable map[Language]string
	step          int
}

var (
	allLaunch     = LaunchLanguages()
	htmlNoTests   = map[Language]string{LanguageHTML: "HTML has no tests"}
	htmlNoRunner  = map[Language]string{LanguageHTML: "HTML has no test runner"}
	htmlNoValues  = map[Language]string{LanguageHTML: "HTML declares no values to read"}
	htmlNoManager = map[Language]string{LanguageHTML: "HTML has no package manager"}
	noEcosystem   = map[Language]string{LanguageC: "no ecosystem data", LanguageCPP: "no ecosystem data", LanguageHTML: "HTML has no package manager"}

	parityRows = []parityRow{
		{capability: CapabilitySyntax, supported: allLaunch},
		{capability: CapabilityReferenceGraph, supported: allLaunch},
		{capability: CapabilityValueUses, supported: []Language{LanguageGo}, notApplicable: htmlNoValues, step: 6},
		{capability: CapabilitySemanticImpact, supported: []Language{LanguageGo}, step: 5},
		{capability: CapabilityTestRun, supported: withoutHTML(), notApplicable: htmlNoRunner},
		{capability: CapabilityLinters, supported: allLaunch},
		{capability: CapabilityTestFrameworks, supported: withoutHTML(), notApplicable: htmlNoTests},
		{capability: CapabilityModelWrittenTests, supported: []Language{LanguageGo, LanguagePython}, notApplicable: htmlNoTests, step: 4},
		{capability: CapabilityRemovedLines, supported: allLaunch},
		{capability: CapabilityPatternHygiene, supported: []Language{LanguageGo, LanguageJavaScript, LanguagePython, LanguageTypeScript}, step: 7},
		{capability: CapabilityStyleGuidance, supported: []Language{LanguageGo, LanguageHTML, LanguageJavaScript, LanguagePython, LanguageTypeScript}, step: 8},
		{capability: CapabilitySpecialistRouting, supported: allLaunch},
		{capability: CapabilityDependencyManifests, supported: withoutHTML(), notApplicable: htmlNoManager},
		{capability: CapabilityTestFileNaming, supported: withoutHTML(), notApplicable: htmlNoTests},
		{capability: CapabilityEntryPoints, supported: allLaunch},
		{capability: CapabilityDependencyAdvisories, supported: withoutNoEcosystem(), notApplicable: noEcosystem},
	}
)

// EntrySupport is the declared recognition of one kind of entry point in
// one language: the framework tokens recognised, or, when there are none,
// None says why.
type EntrySupport struct {
	Frameworks []string
	None       string
}

var (
	noRoutes   = EntrySupport{None: "no web framework is recognised"}
	noCommands = EntrySupport{None: "no command-line framework is recognised"}
	noUI       = EntrySupport{None: "no UI framework is recognised"}
	noMain     = EntrySupport{None: "a program starts at its first statement"}
	mainOnly   = EntrySupport{Frameworks: []string{FrameworkLanguage}}
	ecmaScript = map[EntryKind]EntrySupport{
		EntryHTTPRoute:   {Frameworks: []string{"express", "koa", "fastify"}},
		EntryCLICommand:  {Frameworks: []string{"commander", "yargs"}},
		EntryUI:          {Frameworks: []string{"react_router"}},
		EntryProgramMain: noMain,
	}
	cFamily = map[EntryKind]EntrySupport{
		EntryHTTPRoute: noRoutes, EntryCLICommand: {Frameworks: []string{"getopt"}}, EntryUI: noUI, EntryProgramMain: mainOnly,
	}

	// entryTable lists, per launch language and kind, the frameworks whose
	// entry points the analyzers record. Every framework has a fixture under
	// testdata/langparity/<language>/entry.
	entryTable = map[Language]map[EntryKind]EntrySupport{
		LanguageC:   cFamily,
		LanguageCPP: cFamily,
		LanguageCSharp: {
			EntryHTTPRoute:   {Frameworks: []string{"aspnet"}},
			EntryCLICommand:  {Frameworks: []string{"system_commandline"}},
			EntryUI:          {None: "ASP.NET pages are routed by file path, which a file's own records do not show"},
			EntryProgramMain: mainOnly,
		},
		LanguageGo: {
			EntryHTTPRoute:   {Frameworks: []string{"net_http", "chi", "gin", "echo"}},
			EntryCLICommand:  {Frameworks: []string{"cobra", "flag"}},
			EntryUI:          noUI,
			EntryProgramMain: mainOnly,
		},
		LanguageHTML: {
			EntryHTTPRoute:   {Frameworks: []string{FrameworkLanguage}},
			EntryCLICommand:  {None: "HTML has no commands"},
			EntryUI:          {Frameworks: []string{FrameworkLanguage}},
			EntryProgramMain: {None: "HTML has no program"},
		},
		LanguageJava: {
			EntryHTTPRoute:   {Frameworks: []string{"spring", "jax_rs"}},
			EntryCLICommand:  {Frameworks: []string{"picocli"}},
			EntryUI:          noUI,
			EntryProgramMain: mainOnly,
		},
		LanguageJavaScript: ecmaScript,
		LanguagePHP: {
			EntryHTTPRoute:   {Frameworks: []string{"laravel", "symfony"}},
			EntryCLICommand:  {Frameworks: []string{"symfony"}},
			EntryUI:          noUI,
			EntryProgramMain: noMain,
		},
		LanguagePython: {
			EntryHTTPRoute:   {Frameworks: []string{"flask", "fastapi", "django"}},
			EntryCLICommand:  {Frameworks: []string{"click", "typer", "argparse"}},
			EntryUI:          noUI,
			EntryProgramMain: mainOnly,
		},
		LanguageRuby: {
			EntryHTTPRoute:   {Frameworks: []string{"rails", "sinatra"}},
			EntryCLICommand:  {Frameworks: []string{"thor"}},
			EntryUI:          noUI,
			EntryProgramMain: noMain,
		},
		LanguageRust: {
			EntryHTTPRoute:   {Frameworks: []string{"axum", "actix"}},
			EntryCLICommand:  {Frameworks: []string{"clap"}},
			EntryUI:          noUI,
			EntryProgramMain: mainOnly,
		},
		LanguageSwift: {
			EntryHTTPRoute:   {Frameworks: []string{"vapor"}},
			EntryCLICommand:  {Frameworks: []string{"argument_parser"}},
			EntryUI:          {Frameworks: []string{"swiftui"}},
			EntryProgramMain: mainOnly,
		},
		LanguageTypeScript: ecmaScript,
	}
)

// EntryPointTable returns, for every launch language and entry point kind,
// the frameworks recognised or why there are none. TSX counts as
// TypeScript.
func EntryPointTable() map[Language]map[EntryKind]EntrySupport {
	table := map[Language]map[EntryKind]EntrySupport{}
	for language, kinds := range entryTable {
		cells := map[EntryKind]EntrySupport{}
		for kind, cell := range kinds {
			cells[kind] = EntrySupport{Frameworks: slices.Clone(cell.Frameworks), None: cell.None}
		}
		table[language] = cells
	}
	return table
}

// knownFramework reports whether the table declares the framework for the
// kind in the language.
func knownFramework(language Language, kind EntryKind, framework string) bool {
	if language == LanguageTSX {
		language = LanguageTypeScript
	}
	return slices.Contains(entryTable[language][kind].Frameworks, framework)
}

// LaunchLanguages returns the launch languages in name order. TSX is part
// of TypeScript.
func LaunchLanguages() []Language {
	var languages []Language
	for _, language := range extensionLanguages {
		if language != LanguageTSX && !slices.Contains(languages, language) {
			languages = append(languages, language)
		}
	}
	slices.Sort(languages)
	return languages
}

func withoutHTML() []Language {
	return slices.DeleteFunc(LaunchLanguages(), func(l Language) bool { return l == LanguageHTML })
}

// withoutNoEcosystem are the launch languages whose packages have
// advisory data.
func withoutNoEcosystem() []Language {
	return slices.DeleteFunc(LaunchLanguages(), func(l Language) bool { return l == LanguageC || l == LanguageCPP || l == LanguageHTML })
}

// Capabilities returns the capabilities in table order.
func Capabilities() []Capability {
	capabilities := make([]Capability, len(parityRows))
	for i, row := range parityRows {
		capabilities[i] = row.capability
	}
	return capabilities
}

// ParityTable returns the declared support of every capability for every
// launch language. A language a row neither supports nor exempts is not yet
// supported.
func ParityTable() map[Capability]map[Language]Parity {
	table := map[Capability]map[Language]Parity{}
	for _, row := range parityRows {
		cells := map[Language]Parity{}
		for _, language := range allLaunch {
			switch reason, exempt := row.notApplicable[language]; {
			case slices.Contains(row.supported, language):
				cells[language] = Parity{Support: Supported}
			case exempt:
				cells[language] = Parity{Support: NotApplicable, Reason: reason}
			default:
				cells[language] = Parity{Support: NotYet, Step: row.step}
			}
		}
		table[row.capability] = cells
	}
	return table
}
