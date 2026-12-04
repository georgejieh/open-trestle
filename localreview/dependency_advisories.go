package localreview

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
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
	maxDependencyAdvisories        = 16
	maxDependencyAdvisoryIDs       = 16
	maxDependencyAdvisoryFixed     = 3
	maxDependencyAdvisoryTextRunes = 120
	maxDependencyAdvisoryReason    = 300
)

var dependencyAdvisoryID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// DependencyAdvisories is the advisory check's outcome. When it ran, Count is
// every advisory the change introduces, Introduced the first ones and
// NotListed the rest, and DatabaseAgeDays is the age in whole days of the
// oldest database it read; DatabaseStale is set past
// DependencyAdvisoryDatabaseMaxDays. When it could not run, Reason says why.
// File, package and version names are repository text, cut and with control
// and format characters replaced as the walkthrough shows them.
type DependencyAdvisories struct {
	Source          string               `json:"source"`
	State           string               `json:"state"`
	Reason          string               `json:"reason,omitempty"`
	DatabaseAgeDays *int                 `json:"database_age_days,omitempty"`
	DatabaseStale   bool                 `json:"database_stale,omitempty"`
	Count           int                  `json:"count"`
	Introduced      []DependencyAdvisory `json:"introduced"`
	NotListed       int                  `json:"not_listed,omitempty"`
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

// NewDependencyAdvisories bounds the check's outcome for a result: the
// advisories it found, or why it could not run when reason is set. An
// advisory without a valid ID is left out.
func NewDependencyAdvisories(advisories []DependencyAdvisory, databaseAgeDays int, stale bool, reason string) *DependencyAdvisories {
	if reason != "" {
		return &DependencyAdvisories{Source: DependencyAdvisoriesSource, State: DependencyAdvisoriesCouldNotRun, Reason: displayText(reason, maxDependencyAdvisoryReason), Introduced: []DependencyAdvisory{}}
	}
	days := max(databaseAgeDays, 0)
	value := &DependencyAdvisories{Source: DependencyAdvisoriesSource, State: DependencyAdvisoriesRan, DatabaseAgeDays: &days, DatabaseStale: stale, Introduced: []DependencyAdvisory{}}
	for _, advisory := range advisories {
		var ids []string
		for _, id := range advisory.IDs[:min(len(advisory.IDs), maxDependencyAdvisoryIDs)] {
			if dependencyAdvisoryID.MatchString(id) {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		value.Count++
		if len(value.Introduced) == maxDependencyAdvisories {
			continue
		}
		fixed := []string{}
		for _, version := range advisory.FixedVersions[:min(len(advisory.FixedVersions), maxDependencyAdvisoryFixed)] {
			if version = displayText(version, maxDependencyAdvisoryTextRunes); version != "" {
				fixed = append(fixed, version)
			}
		}
		value.Introduced = append(value.Introduced, DependencyAdvisory{
			File: displayText(advisory.File, maxDependencyAdvisoryTextRunes), Ecosystem: displayText(advisory.Ecosystem, maxDependencyAdvisoryTextRunes),
			Package: displayText(advisory.Package, maxDependencyAdvisoryTextRunes), Version: displayText(advisory.Version, maxDependencyAdvisoryTextRunes),
			IDs: ids, FixedVersions: fixed,
		})
	}
	value.NotListed = value.Count - len(value.Introduced)
	return value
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
		advisory.IDs = append([]string{}, advisory.IDs...)
		advisory.FixedVersions = append([]string{}, advisory.FixedVersions...)
		value.Introduced[index] = advisory
	}
	return &value
}

func (d *DependencyAdvisories) valid() bool {
	if d == nil {
		return true
	}
	if d.Source != DependencyAdvisoriesSource || d.Introduced == nil || len(d.Introduced) > maxDependencyAdvisories || d.NotListed < 0 || d.Count != len(d.Introduced)+d.NotListed {
		return false
	}
	switch d.State {
	case DependencyAdvisoriesCouldNotRun:
		return d.Reason != "" && displayText(d.Reason, maxDependencyAdvisoryReason) == d.Reason && d.DatabaseAgeDays == nil && !d.DatabaseStale && d.Count == 0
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
		if !dependencyAdvisoryName(advisory.File) || !dependencyAdvisoryName(advisory.Ecosystem) || !dependencyAdvisoryName(advisory.Package) ||
			advisory.Version != "" && !dependencyAdvisoryName(advisory.Version) ||
			len(advisory.IDs) == 0 || len(advisory.IDs) > maxDependencyAdvisoryIDs || advisory.FixedVersions == nil || len(advisory.FixedVersions) > maxDependencyAdvisoryFixed {
			return false
		}
		for _, id := range advisory.IDs {
			if !dependencyAdvisoryID.MatchString(id) {
				return false
			}
		}
		for _, version := range advisory.FixedVersions {
			if !dependencyAdvisoryName(version) {
				return false
			}
		}
	}
	return true
}

func dependencyAdvisoryName(text string) bool {
	return text != "" && displayText(text, maxDependencyAdvisoryTextRunes) == text
}

// WithDependencyAdvisories adds the advisory check's outcome to a result
// without changing its status, CI disposition or exit code. When the result
// would pass its output bounds, listed advisories move to NotListed; nil adds
// nothing.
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
		if _, err := EncodeResult(with); err == nil && RenderResultWithOptions(&text, with, maximalText) == nil && RenderResultMarkdown(&markdown, with, maximalText) == nil || len(value.Introduced) == 0 {
			return with
		}
		value = value.clone()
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
		version := ""
		if advisory.Version != "" {
			version = " " + MarkdownCode(advisory.Version)
		}
		fixed := "no fixed version listed"
		if len(advisory.FixedVersions) > 0 {
			fixed = "fixed in " + MarkdownCode(strings.Join(advisory.FixedVersions, ", "))
		}
		fmt.Fprintf(&buffer, "- %s: %s%s (%s): %s; %s\n", MarkdownCode(advisory.File), MarkdownCode(advisory.Package), version, MarkdownText(advisory.Ecosystem), MarkdownCode(strings.Join(advisory.IDs, ", ")), fixed)
	}
	if d.NotListed > 0 {
		fmt.Fprintf(&buffer, "- %d more, not listed.\n", d.NotListed)
	}
	if d.DatabaseStale {
		buffer.WriteString("\n" + MarkdownText(capitalized(dependencyAdvisoriesStale)) + ".\n")
	}
	return buffer.String()
}

func capitalized(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}
