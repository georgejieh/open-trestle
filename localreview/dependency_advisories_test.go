package localreview

import (
	"fmt"
	"strings"
	"testing"
)

func lodashAdvisory() DependencyAdvisory {
	return DependencyAdvisory{File: "package-lock.json", Ecosystem: "npm", Package: "lodash", Version: "4.17.20", IDs: []string{"GHSA-35jh-r3h4-6jhm"}, FixedVersions: []string{"4.17.21"}}
}

// Advisories are shown in JSON, text and Markdown, leave the result's
// standing as it was, and import only as they were written.
func TestDependencyAdvisoriesLeaveTheResultStandingAndRoundTrip(t *testing.T) {
	plain, _ := checkRegressionRun(t, "advisories", rmModelFixtureOptions{generationMode: "empty"})
	result := WithDependencyAdvisories(plain, NewDependencyAdvisories([]DependencyAdvisory{lodashAdvisory()}, 9, true, ""))
	if result.wire.Status != plain.wire.Status || result.CIDisposition() != plain.CIDisposition() || result.ExitCode() != plain.ExitCode() {
		t.Fatal("dependency advisories changed the result's standing")
	}
	encoded, text, markdown := renderedResult(t, result)
	if !strings.Contains(encoded, `"dependency_advisories":{"source":"osv_scanner","state":"ran","database_age_days":9,"database_stale":true,"count":1,"introduced":[{"file":"package-lock.json","ecosystem":"npm","package":"lodash","version":"4.17.20","ids":["GHSA-35jh-r3h4-6jhm"],"fixed_versions":["4.17.21"]}]}`) {
		t.Fatalf("JSON lacks the advisories:\n%s", encoded)
	}
	for _, want := range []string{
		"dependency advisories: 1 known advisory in the package versions this change brings in (osv-scanner, offline, database 9 days old)\n",
		"dependency advisory: package-lock.json: lodash 4.17.20 (npm): GHSA-35jh-r3h4-6jhm; fixed in 4.17.21\n",
		"dependency advisories: the advisory database is more than 7 days old, so newer advisories are missing; run trestle checks advisories update\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("text lacks %q:\n%s", want, text)
		}
	}
	if !strings.Contains(markdown, "### Dependency advisories") || !strings.Contains(markdown, "- `package-lock.json`: `lodash` `4.17.20` (npm): `GHSA-35jh-r3h4-6jhm`; fixed in `4.17.21`\n") {
		t.Fatalf("Markdown:\n%s", markdown)
	}
	if got, err := result.Report(); err != nil || got.DependencyAdvisories == nil || got.DependencyAdvisories.Count != 1 {
		t.Fatalf("report %+v %v", got.DependencyAdvisories, err)
	}
	parsed, err := ParseCompletedResult([]byte(encoded))
	if err != nil || parsed.CIDisposition() != plain.CIDisposition() {
		t.Fatalf("parse: %v", err)
	}
	for name, change := range map[string][2]string{
		"source":            {`"source":"osv_scanner"`, `"source":"model"`},
		"state":             {`"state":"ran"`, `"state":"maybe"`},
		"miscounted":        {`"count":1,"introduced"`, `"count":2,"introduced"`},
		"not stale":         {`"database_stale":true,`, ``},
		"ID":                {`"ids":["GHSA-35jh-r3h4-6jhm"]`, `"ids":["GHSA 35jh"]`},
		"no IDs":            {`"ids":["GHSA-35jh-r3h4-6jhm"]`, `"ids":[]`},
		"control character": {`"package":"lodash"`, `"package":"lodash\u001b"`},
		"too many fixed":    {`"fixed_versions":["4.17.21"]`, `"fixed_versions":["1","2","3","4"]`},
	} {
		if _, err := ParseCompletedResult([]byte(strings.Replace(encoded, change[0], change[1], 1))); err == nil {
			t.Errorf("%s: imported", name)
		}
	}
	if WithDependencyAdvisories(plain, nil).wire.DependencyAdvisories != nil {
		t.Fatal("no advisories added a block")
	}
}

// A check that could not run says why, and one that found nothing says so
// with the database's age.
func TestDependencyAdvisoriesCouldNotRunOrFoundNone(t *testing.T) {
	plain, _ := checkRegressionRun(t, "advisories-none", rmModelFixtureOptions{generationMode: "empty"})
	reason := "the advisory database for npm is missing; run trestle checks advisories update"
	_, text, markdown := renderedResult(t, WithDependencyAdvisories(plain, NewDependencyAdvisories(nil, 0, false, reason)))
	if !strings.Contains(text, "dependency advisories: could not run: "+reason+"\n") || !strings.Contains(markdown, "Could not run: "+reason) {
		t.Fatalf("text:\n%s\nMarkdown:\n%s", text, markdown)
	}
	encoded, text, _ := renderedResult(t, WithDependencyAdvisories(plain, NewDependencyAdvisories(nil, 0, false, "")))
	if !strings.Contains(text, "dependency advisories: no known advisory in the package versions this change brings in (osv-scanner, offline, database updated today)\n") || strings.Contains(text, "more than 7 days") {
		t.Fatalf("text:\n%s", text)
	}
	if _, err := ParseCompletedResult([]byte(encoded)); err != nil {
		t.Fatalf("parse: %v", err)
	}
}

// At most 16 advisories are listed and every one is counted; an advisory
// without a valid ID is left out, and repository text is shown as the
// walkthrough shows it.
func TestDependencyAdvisoriesAreBounded(t *testing.T) {
	var advisories []DependencyAdvisory
	for index := range 20 {
		advisory := lodashAdvisory()
		advisory.Package = fmt.Sprintf("package-%d\x1b[2J", index)
		advisory.FixedVersions = []string{"1", "2", "3", "4"}
		advisories = append(advisories, advisory)
	}
	invalid := lodashAdvisory()
	invalid.IDs = []string{"not an ID"}
	value := NewDependencyAdvisories(append(advisories, invalid), 2, false, "")
	if value.Count != 20 || len(value.Introduced) != maxDependencyAdvisories || value.NotListed != 4 || !value.valid() {
		t.Fatalf("value %+v", value)
	}
	if first := value.Introduced[0]; strings.ContainsRune(first.Package, '\x1b') || len(first.FixedVersions) != maxDependencyAdvisoryFixed {
		t.Fatalf("first %+v", first)
	}
}
