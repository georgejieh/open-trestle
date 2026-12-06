package localreview

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
)

// Dependency advisories are the known advisories of the package versions a
// change brings into its lock files: osv-scanner, run offline in the sandbox
// on base and head, found them on head and not on base. They come from the
// host's runs, never from a model answer, and never change a result's
// status, CI disposition or exit code.

// DependencyAdvisoriesSource labels every dependency advisory block.
const DependencyAdvisoriesSource = "osv_scanner"

// States of the advisory check.
const (
	DependencyAdvisoriesRan         = "ran"
	DependencyAdvisoriesCouldNotRun = "could_not_run"
)

// DependencyAdvisoryDatabaseMaxDays is the age in days past which the
// result asks for a database update.
const DependencyAdvisoryDatabaseMaxDays = 7

const (
	maxDependencyAdvisories           = 16
	maxDependencyAdvisoryIDs          = 16
	maxDependencyAdvisoryFixed        = 3
	maxDependencyAdvisoryTextRunes    = 120
	maxDependencyAdvisoryReason       = 300
	maxDependencyAdvisoryIgnoreReason = 200
)

var dependencyAdvisoryID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// DependencyAdvisories is the advisory check's outcome. When it ran, Count is
// every advisory the change introduces, Introduced the first ones and
// NotListed the rest, and DatabaseAgeDays is the age in whole days of the
// oldest database it read; DatabaseStale is set past
// DependencyAdvisoryDatabaseMaxDays. Ignored are the first advisories the
// change introduces that an osv-scanner.toml at the base commit ignores, and
// IgnoredNotListed the rest; Configs are the osv-scanner.toml files the
// change edits or whose base version was not used. When it could not run,
// Reason says why. File, package and version names and reasons are
// repository text, cut and with control and format characters replaced as
// the walkthrough shows them.
type DependencyAdvisories struct {
	Source           string                      `json:"source"`
	State            string                      `json:"state"`
	Reason           string                      `json:"reason,omitempty"`
	DatabaseAgeDays  *int                        `json:"database_age_days,omitempty"`
	DatabaseStale    bool                        `json:"database_stale,omitempty"`
	Count            int                         `json:"count"`
	Introduced       []DependencyAdvisory        `json:"introduced"`
	NotListed        int                         `json:"not_listed,omitempty"`
	Ignored          []IgnoredDependencyAdvisory `json:"ignored,omitempty"`
	IgnoredNotListed int                         `json:"ignored_not_listed,omitempty"`
	Configs          []DependencyAdvisoryConfig  `json:"configs,omitempty"`
}

// DependencyAdvisory is one advisory of a package version in a lock file:
// the IDs that name it, which alias each other, and up to three versions
// that fix it.
type DependencyAdvisory struct {
	File          string   `json:"file"`
	Ecosystem     string   `json:"ecosystem"`
	Package       string   `json:"package"`
	Version       string   `json:"version,omitempty"`
	IDs           []string `json:"ids"`
	FixedVersions []string `json:"fixed_versions"`
}

// IgnoredDependencyAdvisory is an advisory that the osv-scanner.toml beside
// its lock file ignores at the base commit: until when (YYYY-MM-DD, empty
// for always) and the reason the file gives, on one line.
type IgnoredDependencyAdvisory struct {
	DependencyAdvisory
	Until  string `json:"until,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// DependencyAdvisoryConfig is an osv-scanner.toml beside a scanned lock file
// that the change edits, or whose base version was not used, and why.
type DependencyAdvisoryConfig struct {
	File           string `json:"file"`
	EditedByChange bool   `json:"edited_by_change,omitempty"`
	NotUsed        string `json:"not_used,omitempty"`
}

// NewDependencyAdvisories bounds the check's outcome for a result: the
// advisories it found and those the base configuration ignores, with the
// configuration files to mention, or why it could not run when reason is
// set. An advisory without a valid ID is left out.
func NewDependencyAdvisories(advisories []DependencyAdvisory, ignored []IgnoredDependencyAdvisory, configs []DependencyAdvisoryConfig, databaseAgeDays int, stale bool, reason string) *DependencyAdvisories {
	if reason != "" {
		return &DependencyAdvisories{Source: DependencyAdvisoriesSource, State: DependencyAdvisoriesCouldNotRun, Reason: displayText(reason, maxDependencyAdvisoryReason), Introduced: []DependencyAdvisory{}}
	}
	days := max(databaseAgeDays, 0)
	value := &DependencyAdvisories{Source: DependencyAdvisoriesSource, State: DependencyAdvisoriesRan, DatabaseAgeDays: &days, DatabaseStale: stale, Introduced: []DependencyAdvisory{}}
	for _, advisory := range advisories {
		bounded, ok := boundedAdvisory(advisory)
		if !ok {
			continue
		}
		value.Count++
		if len(value.Introduced) < maxDependencyAdvisories {
			value.Introduced = append(value.Introduced, bounded)
		}
	}
	value.NotListed = value.Count - len(value.Introduced)
	for _, advisory := range ignored {
		bounded, ok := boundedAdvisory(advisory.DependencyAdvisory)
		if _, err := time.Parse(time.DateOnly, advisory.Until); !ok || advisory.Until != "" && err != nil {
			continue
		}
		if len(value.Ignored) == maxDependencyAdvisories {
			value.IgnoredNotListed++
			continue
		}
		value.Ignored = append(value.Ignored, IgnoredDependencyAdvisory{DependencyAdvisory: bounded, Until: advisory.Until, Reason: ignoreReason(advisory.Reason)})
	}
	for _, config := range configs[:min(len(configs), maxDependencyAdvisories)] {
		file, notUsed := displayText(config.File, maxDependencyAdvisoryTextRunes), displayText(config.NotUsed, maxDependencyAdvisoryReason)
		if file != "" && (config.EditedByChange || notUsed != "") {
			value.Configs = append(value.Configs, DependencyAdvisoryConfig{File: file, EditedByChange: config.EditedByChange, NotUsed: notUsed})
		}
	}
	return value
}

// boundedAdvisory is advisory as a result shows it, and false when it has
// no valid ID.
func boundedAdvisory(advisory DependencyAdvisory) (DependencyAdvisory, bool) {
	var ids []string
	for _, id := range advisory.IDs[:min(len(advisory.IDs), maxDependencyAdvisoryIDs)] {
		if dependencyAdvisoryID.MatchString(id) {
			ids = append(ids, id)
		}
	}
	fixed := []string{}
	for _, version := range advisory.FixedVersions[:min(len(advisory.FixedVersions), maxDependencyAdvisoryFixed)] {
		if version = displayText(version, maxDependencyAdvisoryTextRunes); version != "" {
			fixed = append(fixed, version)
		}
	}
	return DependencyAdvisory{
		File: displayText(advisory.File, maxDependencyAdvisoryTextRunes), Ecosystem: displayText(advisory.Ecosystem, maxDependencyAdvisoryTextRunes),
		Package: displayText(advisory.Package, maxDependencyAdvisoryTextRunes), Version: displayText(advisory.Version, maxDependencyAdvisoryTextRunes),
		IDs: ids, FixedVersions: fixed,
	}, len(ids) > 0
}

// ignoreReason is a reason from an osv-scanner.toml on one line, cut and
// with control and format characters replaced.
func ignoreReason(reason string) string {
	return displayText(strings.Join(strings.Fields(reason), " "), maxDependencyAdvisoryIgnoreReason)
}

func (d *DependencyAdvisories) clone() *DependencyAdvisories {
	if d == nil {
		return nil
	}
	value := *d
	if d.DatabaseAgeDays != nil {
		days := *d.DatabaseAgeDays
		value.DatabaseAgeDays = &days
	}
	value.Introduced = make([]DependencyAdvisory, len(d.Introduced))
	for index, advisory := range d.Introduced {
		value.Introduced[index] = advisory.clone()
	}
	if d.Ignored != nil {
		value.Ignored = make([]IgnoredDependencyAdvisory, len(d.Ignored))
		for index, advisory := range d.Ignored {
			advisory.DependencyAdvisory = advisory.DependencyAdvisory.clone()
			value.Ignored[index] = advisory
		}
	}
	value.Configs = append([]DependencyAdvisoryConfig(nil), d.Configs...)
	return &value
}

func (a DependencyAdvisory) clone() DependencyAdvisory {
	a.IDs = append([]string{}, a.IDs...)
	a.FixedVersions = append([]string{}, a.FixedVersions...)
	return a
}

func (d *DependencyAdvisories) valid() bool {
	if d == nil {
		return true
	}
	if d.Source != DependencyAdvisoriesSource || d.Introduced == nil || len(d.Introduced) > maxDependencyAdvisories || d.NotListed < 0 || d.Count != len(d.Introduced)+d.NotListed ||
		len(d.Ignored) > maxDependencyAdvisories || d.IgnoredNotListed < 0 || d.IgnoredNotListed > 1<<16 || len(d.Configs) > maxDependencyAdvisories {
		return false
	}
	switch d.State {
	case DependencyAdvisoriesCouldNotRun:
		return d.Reason != "" && displayText(d.Reason, maxDependencyAdvisoryReason) == d.Reason && d.DatabaseAgeDays == nil && !d.DatabaseStale && d.Count == 0 &&
			d.Ignored == nil && d.IgnoredNotListed == 0 && d.Configs == nil
	case DependencyAdvisoriesRan:
		// A database of exactly DependencyAdvisoryDatabaseMaxDays whole days
		// may be stale or not.
		if d.Reason != "" || d.DatabaseAgeDays == nil || *d.DatabaseAgeDays < 0 || *d.DatabaseAgeDays > 1<<16 ||
			d.DatabaseStale && *d.DatabaseAgeDays < DependencyAdvisoryDatabaseMaxDays || !d.DatabaseStale && *d.DatabaseAgeDays > DependencyAdvisoryDatabaseMaxDays {
			return false
		}
	default:
		return false
	}
	for _, advisory := range d.Introduced {
		if !advisory.valid() {
			return false
		}
	}
	for _, advisory := range d.Ignored {
		if _, err := time.Parse(time.DateOnly, advisory.Until); !advisory.DependencyAdvisory.valid() || advisory.Until != "" && err != nil || ignoreReason(advisory.Reason) != advisory.Reason {
			return false
		}
	}
	for _, config := range d.Configs {
		if !dependencyAdvisoryName(config.File) || !config.EditedByChange && config.NotUsed == "" || displayText(config.NotUsed, maxDependencyAdvisoryReason) != config.NotUsed {
			return false
		}
	}
	return true
}

func (a DependencyAdvisory) valid() bool {
	if !dependencyAdvisoryName(a.File) || !dependencyAdvisoryName(a.Ecosystem) || !dependencyAdvisoryName(a.Package) || a.Version != "" && !dependencyAdvisoryName(a.Version) ||
		len(a.IDs) == 0 || len(a.IDs) > maxDependencyAdvisoryIDs || a.FixedVersions == nil || len(a.FixedVersions) > maxDependencyAdvisoryFixed {
		return false
	}
	for _, id := range a.IDs {
		if !dependencyAdvisoryID.MatchString(id) {
			return false
		}
	}
	for _, version := range a.FixedVersions {
		if !dependencyAdvisoryName(version) {
			return false
		}
	}
	return true
}

func dependencyAdvisoryName(text string) bool {
	return text != "" && displayText(text, maxDependencyAdvisoryTextRunes) == text
}

// WithDependencyAdvisories adds the advisory check's outcome to a result
// without changing its status, CI disposition or exit code. When the result
// would pass its output bounds, listed ignored advisories, then listed
// advisories, move to their not-listed counts; nil adds nothing.
func WithDependencyAdvisories(result Result, advisories *DependencyAdvisories) Result {
	if !result.valid || advisories == nil || !advisories.valid() {
		return result
	}
	result.sealedJSON, result.sealedText = nil, nil
	value := advisories.clone()
	for {
		with := result
		with.wire.DependencyAdvisories = value
		var text, markdown bytes.Buffer
		if _, err := EncodeResult(with); err == nil && RenderResultWithOptions(&text, with, maximalText) == nil && RenderResultMarkdown(&markdown, with, maximalText) == nil ||
			len(value.Introduced) == 0 && len(value.Ignored) == 0 {
			return with
		}
		value = value.clone()
		if len(value.Ignored) > 0 {
			value.Ignored, value.IgnoredNotListed = value.Ignored[:len(value.Ignored)-1], value.IgnoredNotListed+1
			if len(value.Ignored) == 0 {
				value.Ignored = nil
			}
			continue
		}
		value.Introduced, value.NotListed = value.Introduced[:len(value.Introduced)-1], value.NotListed+1
	}
}

// DependencyAdvisorySentence words one advisory: where the version is, its
// IDs and the versions that fix it.
func DependencyAdvisorySentence(advisory DependencyAdvisory) string {
	text := advisory.File + ": " + advisory.Package
	if advisory.Version != "" {
		text += " " + advisory.Version
	}
	text += " (" + advisory.Ecosystem + "): " + strings.Join(advisory.IDs, ", ")
	if len(advisory.FixedVersions) == 0 {
		return text + "; no fixed version listed"
	}
	return text + "; fixed in " + strings.Join(advisory.FixedVersions, ", ")
}

// IgnoredDependencyAdvisorySentence says which file ignores an advisory, until
// when and why.
func IgnoredDependencyAdvisorySentence(advisory IgnoredDependencyAdvisory) string {
	text := "ignored by " + path.Join(path.Dir(advisory.File), "osv-scanner.toml") + " at the base commit"
	if advisory.Until != "" {
		text += " until " + advisory.Until
	}
	if advisory.Reason != "" {
		text += ", reason: " + advisory.Reason
	}
	return text
}

// DependencyAdvisoryConfigSentence says how the check used an
// osv-scanner.toml.
func DependencyAdvisoryConfigSentence(config DependencyAdvisoryConfig) string {
	switch {
	case config.EditedByChange && config.NotUsed != "":
		return "this change edits " + config.File + ", and the version at the base commit was not used: " + config.NotUsed
	case config.EditedByChange:
		return "this change edits " + config.File + "; the version at the base commit was used"
	}
	return config.File + " at the base commit was not used: " + config.NotUsed
}

// dependencyAdvisoriesSummary says what the check found, or why it did not
// run.
func dependencyAdvisoriesSummary(d *DependencyAdvisories) string {
	switch {
	case d.State == DependencyAdvisoriesCouldNotRun:
		return "could not run: " + d.Reason
	case d.Count == 0:
		return fmt.Sprintf("no known advisory in the package versions this change brings in (osv-scanner, offline, database %s)", dependencyAdvisoryDatabaseAge(d))
	}
	noun := "advisories"
	if d.Count == 1 {
		noun = "advisory"
	}
	return fmt.Sprintf("%d known %s in the package versions this change brings in (osv-scanner, offline, database %s)", d.Count, noun, dependencyAdvisoryDatabaseAge(d))
}

func dependencyAdvisoryDatabaseAge(d *DependencyAdvisories) string {
	switch days := *d.DatabaseAgeDays; days {
	case 0:
		return "updated today"
	case 1:
		return "1 day old"
	default:
		return fmt.Sprintf("%d days old", days)
	}
}

// dependencyAdvisoriesStale asks for an update of an old database.
const dependencyAdvisoriesStale = "the advisory database is more than 7 days old, so newer advisories are missing; run trestle checks advisories update"

// DependencyAdvisoriesText words the check's outcome as text lines.
func DependencyAdvisoriesText(d *DependencyAdvisories) []string {
	if d == nil {
		return nil
	}
	lines := []string{"dependency advisories: " + dependencyAdvisoriesSummary(d) + "\n"}
	for _, advisory := range d.Introduced {
		lines = append(lines, "dependency advisory: "+DependencyAdvisorySentence(advisory)+"\n")
	}
	if d.NotListed > 0 {
		lines = append(lines, fmt.Sprintf("dependency advisory: %d more not listed\n", d.NotListed))
	}
	for _, advisory := range d.Ignored {
		lines = append(lines, "dependency advisory ignored: "+DependencyAdvisorySentence(advisory.DependencyAdvisory)+"; "+IgnoredDependencyAdvisorySentence(advisory)+"\n")
	}
	if d.IgnoredNotListed > 0 {
		lines = append(lines, fmt.Sprintf("dependency advisory ignored: %d more not listed\n", d.IgnoredNotListed))
	}
	for _, config := range d.Configs {
		lines = append(lines, "dependency advisories: "+DependencyAdvisoryConfigSentence(config)+"\n")
	}
	if d.DatabaseStale {
		lines = append(lines, "dependency advisories: "+dependencyAdvisoriesStale+"\n")
	}
	return lines
}

// DependencyAdvisoriesMarkdown renders the check's outcome as a Markdown
// section.
func DependencyAdvisoriesMarkdown(d *DependencyAdvisories) string {
	if d == nil {
		return ""
	}
	var buffer strings.Builder
	buffer.WriteString("### Dependency advisories\n\nSource: osv-scanner. " + MarkdownText(capitalized(dependencyAdvisoriesSummary(d))) + ".\n")
	if len(d.Introduced) > 0 || d.NotListed > 0 {
		buffer.WriteString("\n")
	}
	for _, advisory := range d.Introduced {
		buffer.WriteString("- " + dependencyAdvisoryMarkdown(advisory) + "\n")
	}
	if d.NotListed > 0 {
		fmt.Fprintf(&buffer, "- %d more, not listed.\n", d.NotListed)
	}
	if len(d.Ignored) > 0 || d.IgnoredNotListed > 0 {
		buffer.WriteString("\nIgnored by an osv-scanner.toml at the base commit, so not counted:\n\n")
	}
	for _, advisory := range d.Ignored {
		buffer.WriteString("- " + dependencyAdvisoryMarkdown(advisory.DependencyAdvisory) + "; " + MarkdownText(IgnoredDependencyAdvisorySentence(advisory)) + "\n")
	}
	if d.IgnoredNotListed > 0 {
		fmt.Fprintf(&buffer, "- %d more, not listed.\n", d.IgnoredNotListed)
	}
	for _, config := range d.Configs {
		buffer.WriteString("\n" + MarkdownText(capitalized(DependencyAdvisoryConfigSentence(config))) + ".\n")
	}
	if d.DatabaseStale {
		buffer.WriteString("\n" + MarkdownText(capitalized(dependencyAdvisoriesStale)) + ".\n")
	}
	return buffer.String()
}

// dependencyAdvisoryMarkdown is one advisory as a Markdown list item's text.
func dependencyAdvisoryMarkdown(advisory DependencyAdvisory) string {
	version := ""
	if advisory.Version != "" {
		version = " " + MarkdownCode(advisory.Version)
	}
	fixed := "no fixed version listed"
	if len(advisory.FixedVersions) > 0 {
		fixed = "fixed in " + MarkdownCode(strings.Join(advisory.FixedVersions, ", "))
	}
	return fmt.Sprintf("%s: %s%s (%s): %s; %s", MarkdownCode(advisory.File), MarkdownCode(advisory.Package), version, MarkdownText(advisory.Ecosystem), MarkdownCode(strings.Join(advisory.IDs, ", ")), fixed)
}

func capitalized(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}
