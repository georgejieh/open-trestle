package repochecks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/georgejieh/open-trestle/internal/checksandbox"
)

// The dependency advisory check runs osv-scanner in the sandbox, without
// network, on the changed lock files of each tree, against the databases `trestle checks advisories
// update` downloads, and reports the package versions with a known advisory
// that only head has.

// AdvisoryStack is the stack of the dependency advisory check.
const AdvisoryStack = "dependencies"

// AdvisoryDatabaseMaxAge is the age past which a review asks for a database
// update.
const AdvisoryDatabaseMaxAge = 7 * 24 * time.Hour

const (
	advisoryTool = "osv-scanner"
	// advisoryDatabaseVariable names the folder osv-scanner reads its offline
	// databases from.
	advisoryDatabaseVariable = "OSV_SCANNER_LOCAL_DB_CACHE_DIRECTORY"
	// maxAdvisoryOutputBytes bounds the report osv-scanner prints.
	maxAdvisoryOutputBytes = 8 << 20
	// maxAdvisoryIDs and maxAdvisoryFixed bound the IDs and the fixed versions
	// kept for one advisory.
	maxAdvisoryIDs   = 16
	maxAdvisoryFixed = 3
	// maxAdvisoryAliases bounds the IDs an advisory is matched by when the
	// repository's configuration ignores it.
	maxAdvisoryAliases = 64
	// osvNoPackages is the status osv-scanner exits with when the lock files
	// list no package.
	osvNoPackages = 128
)

// advisoryArgs scan the lock files given after them against the local
// databases, without call analysis, and print a JSON report.
var advisoryArgs = []string{"scan", "source", "--offline", "--no-call-analysis=all", "--format=json"}

// AdvisoryEcosystems are the OSV ecosystems whose lock files the check reads.
var AdvisoryEcosystems = []string{"Go", "npm", "PyPI", "Maven", "NuGet", "Packagist", "RubyGems", "crates.io", "SwiftURL"}

// advisoryLockFiles maps the name of each lock file or manifest osv-scanner
// reads to its ecosystem.
var advisoryLockFiles = map[string]string{
	"go.mod":                      "Go",
	"package-lock.json":           "npm",
	"yarn.lock":                   "npm",
	"pnpm-lock.yaml":              "npm",
	"bun.lock":                    "npm",
	"requirements.txt":            "PyPI",
	"Pipfile.lock":                "PyPI",
	"poetry.lock":                 "PyPI",
	"pdm.lock":                    "PyPI",
	"uv.lock":                     "PyPI",
	"pylock.toml":                 "PyPI",
	"pom.xml":                     "Maven",
	"gradle.lockfile":             "Maven",
	"buildscript-gradle.lockfile": "Maven",
	"packages.lock.json":          "NuGet",
	"packages.config":             "NuGet",
	"composer.lock":               "Packagist",
	"Gemfile.lock":                "RubyGems",
	"gems.locked":                 "RubyGems",
	"Cargo.lock":                  "crates.io",
	"Package.resolved":            "SwiftURL",
}

// AdvisoryEcosystem is the ecosystem of a slash-separated lock file path, and
// false for a file the check does not read.
func AdvisoryEcosystem(file string) (string, bool) {
	base := path.Base(file)
	switch {
	case strings.HasSuffix(base, ".deps.json"):
		return "NuGet", true
	case base == "verification-metadata.xml" && path.Base(path.Dir(file)) == "gradle":
		return "Maven", true
	}
	ecosystem, ok := advisoryLockFiles[base]
	return ecosystem, ok
}

// advisoryEcosystemsOf are the ecosystems of files, in AdvisoryEcosystems
// order.
func advisoryEcosystemsOf(files []string) []string {
	found := map[string]bool{}
	for _, file := range files {
		if ecosystem, ok := AdvisoryEcosystem(file); ok {
			found[ecosystem] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(AdvisoryEcosystems), func(ecosystem string) bool { return !found[ecosystem] })
}

// RepositoryAdvisoryEcosystems are the ecosystems of the lock files in the
// tree at root, leaving out folders that never hold the repository's own
// files.
func RepositoryAdvisoryEcosystems(root string) ([]string, error) {
	files, err := listFiles(root)
	if err != nil {
		return nil, err
	}
	return advisoryEcosystemsOf(files), nil
}

// AdvisoryDatabaseFolder is $XDG_STATE_HOME/open-trestle/advisories when
// XDG_STATE_HOME is absolute, and otherwise
// ~/.local/state/open-trestle/advisories.
func AdvisoryDatabaseFolder(getenv func(string) string) (string, error) {
	if state := getenv("XDG_STATE_HOME"); filepath.IsAbs(state) {
		return filepath.Join(filepath.Clean(state), "open-trestle", "advisories"), nil
	}
	home := getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if !filepath.IsAbs(home) {
		return "", errors.New("the home folder is unknown")
	}
	return filepath.Join(filepath.Clean(home), ".local", "state", "open-trestle", "advisories"), nil
}

// AdvisoryDatabaseFile is where osv-scanner reads the database of ecosystem
// in folder.
func AdvisoryDatabaseFile(folder, ecosystem string) string {
	return filepath.Join(folder, "osv-scalibr", ecosystem, "all.zip")
}

// detectAdvisories checks the changed and dependent lock files. It names no
// source file, so the check is never reported as removed.
func detectAdvisories(r repo, scope Scope) []detected {
	files := selectFiles(scope, func(file string) bool {
		_, ok := AdvisoryEcosystem(file)
		return ok
	})
	if len(files) == 0 {
		return nil
	}
	return r.found(AdvisoryStack, advisoryTool, []Check{{Name: advisoryTool, Stack: AdvisoryStack, Tool: advisoryTool, Dir: ".", Args: advisoryArgs, Packages: files, FileFlag: "--lockfile=:",
		Format: FormatAdvisories, Install: "install it from https://google.github.io/osv-scanner/installation/"}}, r.mark(), nil)
}

// advisoryDatabase is the database folder for the ecosystems of files and
// when its oldest database among them was written, or why the check cannot
// run.
func (h host) advisoryDatabase(files []string) (string, time.Time, string) {
	if h.advisories == "" {
		return "", time.Time{}, "the advisory database folder cannot be found (set HOME or XDG_STATE_HOME)"
	}
	var missing []string
	var oldest time.Time
	for _, ecosystem := range advisoryEcosystemsOf(files) {
		info, err := os.Stat(AdvisoryDatabaseFile(h.advisories, ecosystem))
		switch {
		case err != nil || !info.Mode().IsRegular():
			missing = append(missing, ecosystem)
		case oldest.IsZero() || info.ModTime().Before(oldest):
			oldest = info.ModTime()
		}
	}
	if len(missing) > 0 {
		return "", time.Time{}, "the advisory database for " + strings.Join(missing, ", ") + " is missing; run trestle checks advisories update"
	}
	return h.advisories, oldest, ""
}

// advisoryConfig is an empty osv-scanner configuration kept beside the
// databases. The check gives it to osv-scanner in place of the repository's
// osv-scanner.toml files, whose ignore entries it applies itself from the
// base tree only, so a change cannot hide the advisories it brings in.
const advisoryConfig = "empty-config.toml"

// withAdvisoryDatabase grants spec the database folder read-only, points
// osv-scanner at it and at the empty configuration, and records the age of
// the database on result, or returns why the check cannot run.
func withAdvisoryDatabase(machine host, check *Check, spec *checksandbox.Spec, result *Result) string {
	folder, written, reason := machine.advisoryDatabase(check.Packages)
	if reason != "" {
		return reason
	}
	config := filepath.Join(folder, advisoryConfig)
	if info, err := os.Stat(config); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		if err := os.WriteFile(config, nil, 0o600); err != nil {
			return "the advisory check's empty configuration could not be written in the advisory database folder"
		}
	}
	check.Args = append(slices.Clip(check.Args), "--config="+config)
	spec.ReadOnly = append(slices.Clip(spec.ReadOnly), folder)
	spec.Env = append(slices.Clip(spec.Env), advisoryDatabaseVariable+"="+folder)
	result.DatabaseAge = max(time.Since(written), 0)
	return ""
}

// Advisory is a package version in a lock file with a known advisory: the
// IDs that name it, which alias each other, and the versions that fix it.
// Aliases are those IDs and every alias osv-scanner reports for them.
type Advisory struct {
	File, Ecosystem, Package, Version string
	IDs, Fixed, Aliases               []string
}

// id names the advisory as a check result.
func (a Advisory) id() string {
	text := a.File + ": " + a.Package
	if a.Version != "" {
		text += " " + a.Version
	}
	text += ": " + strings.Join(a.IDs, ", ")
	if len(a.Fixed) == 0 {
		return text + " (no fixed version listed)"
	}
	return text + " (fixed in " + strings.Join(a.Fixed, ", ") + ")"
}

// advisoryRun reads one osv-scanner run. With advisoryArgs and the empty
// configuration, which turn on no licence scanning, the check reads status 0
// with a report of no advisory, 1 with a report of some, and osvNoPackages
// as lock files that list no package; anything else is a problem.
func advisoryRun(outcome checksandbox.Result, check Check) (*parsed, *problem) {
	switch outcome.ExitCode {
	case osvNoPackages:
		return newParsed(), nil
	case 0, 1:
	default:
		return nil, &problem{text: fmt.Sprintf("osv-scanner exited with status %d", outcome.ExitCode), sided: true}
	}
	result, ok := parseAdvisories(outcome.Stdout, check.Packages, check.Dir, outcome.Work)
	switch {
	case !ok:
		return nil, &problem{text: "its report could not be read", sided: true}
	case result.overflow:
		return nil, &problem{text: fmt.Sprintf("it reported more than %d advisories", maxRunResults), sided: true}
	case (len(result.tests) > 0) != (outcome.ExitCode == 1):
		return nil, &problem{text: fmt.Sprintf("it exited with status %d and reported %d advisories", outcome.ExitCode, len(result.tests)), sided: true}
	}
	return result, nil
}

// osvReport is the part of osv-scanner's JSON report the check reads.
type osvReport struct {
	Results []struct {
		Source struct {
			Path string `json:"path"`
		} `json:"source"`
		Packages []struct {
			Package struct {
				Name      string `json:"name"`
				Version   string `json:"version"`
				Ecosystem string `json:"ecosystem"`
			} `json:"package"`
			Vulnerabilities []osvVulnerability `json:"vulnerabilities"`
			Groups          []osvGroup         `json:"groups"`
		} `json:"packages"`
	} `json:"results"`
}

// osvGroup is a set of vulnerabilities that alias each other; Aliases holds
// their IDs and all their aliases.
type osvGroup struct {
	IDs     []string `json:"ids"`
	Aliases []string `json:"aliases"`
}

type osvVulnerability struct {
	ID       string   `json:"id"`
	Aliases  []string `json:"aliases"`
	Affected []struct {
		Package struct {
			Name      string `json:"name"`
			Ecosystem string `json:"ecosystem"`
		} `json:"package"`
		Ranges []struct {
			Type   string `json:"type"`
			Events []struct {
				Fixed string `json:"fixed"`
			} `json:"events"`
		} `json:"ranges"`
	} `json:"affected"`
}

var advisoryID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// parseAdvisories reads osv-scanner's report. Each group of IDs that alias
// each other is one advisory of its package and is a failure. The whole
// report is refused when it is larger than maxAdvisoryOutputBytes, is not
// one JSON value of the expected shape, names a lock file the check did not
// give, or holds an ID, name or version that is empty where it must not be,
// too long or not printable. Each advisory keeps its first maxAdvisoryIDs IDs.
func parseAdvisories(stdout []byte, files []string, dir, work string) (*parsed, bool) {
	if len(stdout) > maxAdvisoryOutputBytes {
		return nil, false
	}
	var report osvReport
	decoder := json.NewDecoder(bytes.NewReader(stdout))
	if decoder.Decode(&report) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return nil, false
	}
	result := newParsed()
	result.advisories = map[string]Advisory{}
	for _, source := range report.Results {
		file := treePath(source.Source.Path, dir, work)
		if !slices.Contains(files, file) {
			return nil, false
		}
		for _, entry := range source.Packages {
			name, version, ecosystem := entry.Package.Name, entry.Package.Version, entry.Package.Ecosystem
			if !advisoryText(name) || !advisoryText(ecosystem) || version != "" && !advisoryText(version) {
				return nil, false
			}
			vulnerabilities := map[string]osvVulnerability{}
			for _, vulnerability := range entry.Vulnerabilities {
				if !advisoryID.MatchString(vulnerability.ID) {
					return nil, false
				}
				vulnerabilities[vulnerability.ID] = vulnerability
			}
			for _, group := range advisoryGroups(entry.Groups, vulnerabilities) {
				ids := group.IDs
				if len(ids) == 0 || slices.ContainsFunc(ids, func(id string) bool { return !advisoryID.MatchString(id) }) {
					return nil, false
				}
				fixed, ok := fixedVersions(name, ecosystem, ids, vulnerabilities)
				if !ok {
					return nil, false
				}
				advisory := Advisory{File: file, Ecosystem: ecosystem, Package: name, Version: version, IDs: ids[:min(len(ids), maxAdvisoryIDs)], Fixed: fixed,
					Aliases: advisoryAliases(group, vulnerabilities)}
				id := cut(advisory.id(), maxTestIDBytes)
				if result.record(id, Fail); result.overflow {
					return result, true
				}
				result.advisories[id] = advisory
			}
		}
	}
	return result, true
}

// advisoryText reports whether a name or version from the report can be
// shown as it is.
func advisoryText(text string) bool {
	return text != "" && len(text) <= maxNameBytes && utf8.ValidString(text) && printable(text)
}

// advisoryGroups are the advisories of a package, each with its sorted IDs:
// the groups osv-scanner reports, and each vulnerability no group names on
// its own.
func advisoryGroups(groups []osvGroup, vulnerabilities map[string]osvVulnerability) []osvGroup {
	grouped := map[string]bool{}
	var advisories []osvGroup
	for _, group := range groups {
		ids := slices.Clone(group.IDs)
		slices.Sort(ids)
		ids = slices.Compact(ids)
		for _, id := range ids {
			grouped[id] = true
		}
		advisories = append(advisories, osvGroup{IDs: ids, Aliases: group.Aliases})
	}
	var alone []string
	for id := range vulnerabilities {
		if !grouped[id] {
			alone = append(alone, id)
		}
	}
	slices.Sort(alone)
	for _, id := range alone {
		advisories = append(advisories, osvGroup{IDs: []string{id}})
	}
	return advisories
}

// advisoryAliases are the sorted IDs of group, the aliases osv-scanner
// reports for the group and for each of its vulnerabilities, leaving out any
// that is not shaped like an ID, and at most maxAdvisoryAliases of them.
func advisoryAliases(group osvGroup, vulnerabilities map[string]osvVulnerability) []string {
	aliases := slices.Concat(group.IDs, group.Aliases)
	for _, id := range group.IDs {
		aliases = append(aliases, vulnerabilities[id].Aliases...)
	}
	aliases = slices.DeleteFunc(aliases, func(alias string) bool { return !advisoryID.MatchString(alias) })
	slices.Sort(aliases)
	aliases = slices.Compact(aliases)
	return aliases[:min(len(aliases), maxAdvisoryAliases)]
}

// fixedVersions are the first maxAdvisoryFixed versions, in report order,
// that fix the package in the affected entries of the vulnerabilities ids
// name. Commit ranges are left out. It is false for a version that cannot be
// shown.
func fixedVersions(name, ecosystem string, ids []string, vulnerabilities map[string]osvVulnerability) ([]string, bool) {
	var fixed []string
	for _, id := range ids {
		for _, affected := range vulnerabilities[id].Affected {
			if affected.Package.Ecosystem != ecosystem || !samePackage(affected.Package.Name, name, ecosystem) {
				continue
			}
			for _, versions := range affected.Ranges {
				if versions.Type == "GIT" {
					continue
				}
				for _, event := range versions.Events {
					if event.Fixed == "" || slices.Contains(fixed, event.Fixed) {
						continue
					}
					if !advisoryText(event.Fixed) {
						return nil, false
					}
					if len(fixed) < maxAdvisoryFixed {
						fixed = append(fixed, event.Fixed)
					}
				}
			}
		}
	}
	return fixed, true
}

var pythonNameSeparators = regexp.MustCompile(`[-_.]+`)

// samePackage compares package names as their ecosystem does: without case,
// and for PyPI with runs of -, _ and . alike.
func samePackage(a, b, ecosystem string) bool {
	if ecosystem == "PyPI" {
		a, b = pythonNameSeparators.ReplaceAllString(a, "-"), pythonNameSeparators.ReplaceAllString(b, "-")
	}
	return strings.EqualFold(a, b)
}
