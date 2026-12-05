package repochecks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/internal/checksandbox"
)

// runAdvisoriesOn runs the check on base and head trees with the given files
// and changed paths, answering each side with its report and exit status.
func runAdvisoriesOn(t *testing.T, baseFiles, headFiles map[string]string, changed []string, base, head checksandbox.Result) Result {
	t.Helper()
	baseTree, headTree := writeTree(t, baseFiles), writeTree(t, headFiles)
	runner := func(_ context.Context, spec checksandbox.Spec) (checksandbox.Result, error) {
		answer := head
		if spec.Tree == baseTree {
			answer = base
		}
		answer.Work = sandboxWork
		return answer, nil
	}
	report, err := runWith(context.Background(), Input{BaseTree: baseTree, HeadTree: headTree, Scope: Scope{Changed: changed}, Limits: checksandbox.DefaultLimits(), Runner: runner},
		advisoryHost(t, advisoryDatabase(t, time.Hour, "npm")))
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(report.Results, func(result Result) bool { return result.Stack == AdvisoryStack })
	if index < 0 || !report.Results[index].Ran {
		t.Fatalf("results %+v", report.Results)
	}
	return report.Results[index]
}

// headAddsLodash runs a change that adds the fixture's vulnerable versions
// to package-lock.json, with osv-scanner.toml files from base and head.
func headAddsLodash(t *testing.T, baseConfig, headConfig string, changed ...string) Result {
	t.Helper()
	files := func(config string) map[string]string {
		tree := map[string]string{"package-lock.json": "{}"}
		if config != "" {
			tree["osv-scanner.toml"] = config
		}
		return tree
	}
	return runAdvisoriesOn(t, files(baseConfig), files(headConfig), append([]string{"package-lock.json"}, changed...),
		checksandbox.Result{Stdout: noAdvisories}, checksandbox.Result{ExitCode: 1, Stdout: osvFixture(t)})
}

func newFailureIDs(result Result) []string {
	var ids []string
	for _, advisory := range result.Advisories {
		ids = append(ids, advisory.IDs...)
	}
	return ids
}

func ignoredIDs(result Result) []string {
	var ids []string
	for _, advisory := range result.IgnoredAdvisories {
		ids = append(ids, advisory.IDs...)
	}
	return ids
}

// An ignore entry at base keeps the advisory out of the failures and lists
// it as ignored, by its ID, by an alias, or by a package override.
func TestBaseConfigIgnoresTheAdvisoriesItNames(t *testing.T) {
	for name, test := range map[string]struct {
		config  string
		ignored []string
	}{
		"ID":               {"[[IgnoredVulns]]\nid = \"GHSA-35jh-r3h4-6jhm\"\neffectiveUntil = 2099-01-31\nreason = \"template is never called\"\n", []string{"GHSA-35jh-r3h4-6jhm"}},
		"alias":            {"[[IgnoredVulns]]\nid = \"CVE-2021-23337\" # the CVE\n", []string{"GHSA-35jh-r3h4-6jhm"}},
		"older expiry key": {"[[IgnoredVulns]]\nid = \"CVE-2021-23337\"\nignoreUntil = 2099-01-31T00:00:00Z\n", []string{"GHSA-35jh-r3h4-6jhm"}},
		"package vulnerabilities": {"[[PackageOverrides]]\nname = \"minimist\"\necosystem = \"npm\"\nvulnerability.ignore = true\nlicense.override = [\"MIT\", \"0BSD\"]\n",
			[]string{"GHSA-xvch-5gv4-984h"}},
		"whole package":  {"[[PackageOverrides]]\nname = \"lodash\"\nversion = \"4.17.20\"\nignore = true\n", []string{"GHSA-29mw-wpgm-hmr9", "GHSA-35jh-r3h4-6jhm"}},
		"group":          {"[[PackageOverrides]]\nname = \"lodash\"\ngroup = \"dev\"\nignore = true\n", nil},
		"name pattern":   {"[[PackageOverrides]]\nname = \"lo.*\"\nnameIsRegex = true\nignore = true\n", nil},
		"other version":  {"[[PackageOverrides]]\nname = \"lodash\"\nversion = \"4.17.21\"\nignore = true\n", nil},
		"license only":   {"[[PackageOverrides]]\nname = \"lodash\"\nlicense.ignore = true\n", nil},
		"expired":        {"[[IgnoredVulns]]\nid = \"GHSA-35jh-r3h4-6jhm\"\neffectiveUntil = 2020-01-01\n", nil},
		"expired first":  {"[[IgnoredVulns]]\nid = \"GHSA-35jh-r3h4-6jhm\"\neffectiveUntil = 2020-01-01\n\n[[IgnoredVulns]]\nid = \"GHSA-35jh-r3h4-6jhm\"\n", nil},
		"top-level keys": {"GoVersionOverride = \"1.22.0\"\nScanGoModVersion = true\n\n[[IgnoredVulns]]\nid = \"GHSA-29mw-wpgm-hmr9\"\n", []string{"GHSA-29mw-wpgm-hmr9"}},
		"off then on": {"[[PackageOverrides]]\nname = \"lodash\"\nignore = false\n\n[[PackageOverrides]]\nname = \"lodash\"\nignore = true\n",
			[]string{"GHSA-29mw-wpgm-hmr9", "GHSA-35jh-r3h4-6jhm"}},
		"expired override first": {"[[PackageOverrides]]\nname = \"lodash\"\nvulnerability.ignore = true\neffectiveUntil = 2020-01-01\n\n[[PackageOverrides]]\nname = \"lodash\"\nvulnerability.ignore = true\n",
			nil},
		"expired override, other action": {"[[PackageOverrides]]\nname = \"lodash\"\nvulnerability.ignore = true\neffectiveUntil = 2020-01-01\n\n[[PackageOverrides]]\nname = \"lodash\"\nignore = true\n",
			[]string{"GHSA-29mw-wpgm-hmr9", "GHSA-35jh-r3h4-6jhm"}},
	} {
		t.Run(name, func(t *testing.T) {
			result := headAddsLodash(t, test.config, test.config)
			all := []string{"GHSA-29mw-wpgm-hmr9", "GHSA-35jh-r3h4-6jhm", "GHSA-xvch-5gv4-984h"}
			reported := slices.DeleteFunc(slices.Clone(all), func(id string) bool { return slices.Contains(test.ignored, id) })
			if got := newFailureIDs(result); !slices.Equal(got, reported) || len(result.NewFailures) != len(reported) {
				t.Fatalf("new failures %q %q", got, result.NewFailures)
			}
			if got := ignoredIDs(result); !slices.Equal(got, test.ignored) || len(result.AdvisoryConfigs) != 0 {
				t.Fatalf("ignored %q, configs %+v", got, result.AdvisoryConfigs)
			}
		})
	}
	result := headAddsLodash(t, "[[IgnoredVulns]]\nid = \"GHSA-35jh-r3h4-6jhm\"\neffectiveUntil = 2099-01-31\nreason = \"template is never called\"\n", "")
	if ignored := result.IgnoredAdvisories; len(ignored) != 1 || ignored[0].Until.Format(time.DateOnly) != "2099-01-31" || ignored[0].Reason != "template is never called" || ignored[0].Package != "lodash" {
		t.Fatalf("ignored %+v", ignored)
	}
}

// An entry applies only while its expiry is strictly after now.
func TestInEffect(t *testing.T) {
	now := time.Now()
	if !inEffect(time.Time{}, now) || !inEffect(now.Add(time.Nanosecond), now) || inEffect(now, now) || inEffect(now.Add(-time.Nanosecond), now) {
		t.Fatal("expiry is not strictly after now")
	}
}

// An ignore line the change adds with the vulnerable version is not read,
// and the result says the change edits the file.
func TestHeadConfigIsNeverRead(t *testing.T) {
	result := headAddsLodash(t, "", "[[IgnoredVulns]]\nid = \"GHSA-35jh-r3h4-6jhm\"\n", "osv-scanner.toml")
	if len(result.Advisories) != 3 || len(result.IgnoredAdvisories) != 0 {
		t.Fatalf("result %+v", result)
	}
	if want := []AdvisoryConfig{{File: "osv-scanner.toml", Edited: true}}; !slices.Equal(result.AdvisoryConfigs, want) {
		t.Fatalf("configs %+v", result.AdvisoryConfigs)
	}
}

// A base file that cannot be read whole ignores nothing, and the result says
// why.
func TestBaseConfigThatCannotBeReadIgnoresNothing(t *testing.T) {
	for name, test := range map[string]struct {
		config, reason string
	}{
		"inline table": {"[[IgnoredVulns]]\nid = \"GHSA-35jh-r3h4-6jhm\"\nvulnerability = { ignore = true }\n", "line 3 has a value this check does not read"},
		"oversized":    {"[[IgnoredVulns]]\nid = \"GHSA-35jh-r3h4-6jhm\"\n" + strings.Repeat("# filler\n", maxOSVConfigBytes/9+1), "it is larger than 64 KiB"},
		"bad ID":       {"[[IgnoredVulns]]\nid = \"GHSA 35jh\"\n", "the last entry has no id shaped like an advisory ID"},
	} {
		t.Run(name, func(t *testing.T) {
			result := headAddsLodash(t, test.config, test.config)
			if len(result.Advisories) != 3 || len(result.IgnoredAdvisories) != 0 {
				t.Fatalf("result %+v", result)
			}
			if want := []AdvisoryConfig{{File: "osv-scanner.toml", NotUsed: test.reason}}; !slices.Equal(result.AdvisoryConfigs, want) {
				t.Fatalf("configs %+v", result.AdvisoryConfigs)
			}
		})
	}
}

// A file applies only to the lock file beside it.
func TestConfigAppliesOnlyBesideItsLockFile(t *testing.T) {
	entry := `{"package":{"name":"lodash","version":"4.17.20","ecosystem":"npm"},"vulnerabilities":[{"id":"GHSA-35jh-r3h4-6jhm","aliases":["CVE-2021-23337"]}]}`
	report := fmt.Sprintf(`{"results":[{"source":{"path":%q},"packages":[%s]},{"source":{"path":%q},"packages":[%s]}]}`, sandboxWork+"/package-lock.json", entry, sandboxWork+"/web/package-lock.json", entry)
	files := map[string]string{"package-lock.json": "{}", "web/package-lock.json": "{}", "web/osv-scanner.toml": "[[IgnoredVulns]]\nid = \"CVE-2021-23337\"\n"}
	result := runAdvisoriesOn(t, files, files, []string{"package-lock.json", "web/package-lock.json"}, checksandbox.Result{Stdout: noAdvisories}, checksandbox.Result{ExitCode: 1, Stdout: []byte(report)})
	if len(result.Advisories) != 1 || result.Advisories[0].File != "package-lock.json" || len(result.IgnoredAdvisories) != 1 || result.IgnoredAdvisories[0].File != "web/package-lock.json" {
		t.Fatalf("result %+v", result)
	}
}

// A base file reached through a link is not read.
func TestBaseConfigThroughALinkIsNotRead(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "osv-scanner.toml")
	if err := os.WriteFile(outside, []byte("[[IgnoredVulns]]\nid = \"GHSA-35jh-r3h4-6jhm\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := writeTree(t, map[string]string{"package-lock.json": "{}"})
	if err := os.Symlink(outside, filepath.Join(root, "osv-scanner.toml")); err != nil {
		t.Skipf("links cannot be made here: %v", err)
	}
	if config, problem := readOSVConfig(root, "osv-scanner.toml"); len(config.ignored) != 0 || problem != "it or a folder above it is a link" {
		t.Fatalf("config %+v, problem %q", config, problem)
	}
}

func TestParseOSVConfig(t *testing.T) {
	config, err := parseOSVConfig([]byte(`# osv-scanner configuration
GoVersionOverride = "1.22.0"

[[IgnoredVulns]]
id = "GO-2022-0968"
effectiveUntil = 2022-11-09 # Optional exception expiry date
reason = 'No ssh servers are connected to or hosted in Go lang'

[[PackageOverrides]]
name = "lib"
version = "1.0.0"
ecosystem = "Go"
vulnerability.ignore = true
license.override = ["MIT", "0BSD"]
reason = "abc\u00e9\ttab"

[[PackageOverrides]]
name = "internal-.*"
nameIsRegex = true
ignore = true
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(config.ignored) != 1 || config.ignored[0].id != "GO-2022-0968" || config.ignored[0].until.Format(time.DateOnly) != "2022-11-09" || config.ignored[0].reason != "No ssh servers are connected to or hosted in Go lang" {
		t.Fatalf("ignored %+v", config.ignored)
	}
	if len(config.overrides) != 1 || config.overrides[0] != (osvOverride{name: "lib", version: "1.0.0", ecosystem: "Go", ignoreVulns: true, reason: "abc\u00e9\ttab"}) {
		t.Fatalf("overrides %+v", config.overrides)
	}
	for name, text := range map[string]string{
		"table":             "[IgnoredVulns]\nid = \"GHSA-1\"\n",
		"dotted header":     "[[IgnoredVulns.x]]\n",
		"multi-line string": "[[IgnoredVulns]]\nid = \"GHSA-1\"\nreason = \"\"\"\nlong\n\"\"\"\n",
		"multi-line array":  "[[PackageOverrides]]\nlicense.override = [\n\"MIT\"\n]\n",
		"duplicate key":     "[[IgnoredVulns]]\nid = \"GHSA-1\"\nid = \"GHSA-2\"\n",
		"no id":             "[[IgnoredVulns]]\nreason = \"x\"\n",
		"wrong type":        "[[IgnoredVulns]]\nid = true\n",
		"quoted date":       "[[IgnoredVulns]]\nid = \"GHSA-1\"\neffectiveUntil = \"2022-11-09\"\n",
		"number":            "[[PackageOverrides]]\nversion = 1\n",
		"quoted key":        "[[IgnoredVulns]]\n\"id\" = \"GHSA-1\"\n",
		"trailing text":     "[[IgnoredVulns]]\nid = \"GHSA-1\" x\n",
		"bad escape":        "[[IgnoredVulns]]\nid = \"GHSA-1\"\nreason = \"\\q\"\n",
		"control character": "[[IgnoredVulns]]\nid = \"GHSA-1\"\nreason = \"a\x1bb\"\n",
		"not UTF-8":         "[[IgnoredVulns]]\nid = \"GHSA-1\"\nreason = \"\xff\"\n",
		"control in name":   "[[PackageOverrides]]\nname = \"a\\u001b\"\nignore = true\n",
		"too many entries":  strings.Repeat("[[IgnoredVulns]]\nid = \"GHSA-1\"\n", maxOSVConfigEntries+1),
		"long string":       "[[IgnoredVulns]]\nid = \"GHSA-1\"\nreason = \"" + strings.Repeat("x", maxOSVConfigString+1) + "\"\n",
	} {
		if _, err := parseOSVConfig([]byte(text)); err == nil {
			t.Errorf("%s: read", name)
		}
	}
	// An escape may put a control character in a reason, which is shown
	// bounded; a name may not hold one.
	if config, err := parseOSVConfig([]byte("[[IgnoredVulns]]\nid = \"GHSA-1\"\nreason = \"a\\u001b[2Jb\\nc\"\n")); err != nil || config.ignored[0].reason != "a\x1b[2Jb\nc" {
		t.Fatalf("config %+v, %v", config, err)
	}
}
