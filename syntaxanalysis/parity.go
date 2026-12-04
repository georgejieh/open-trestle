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
		{capability: CapabilityDependencyAdvisories, supported: withoutNoEcosystem(), notApplicable: noEcosystem},
	}
)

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
