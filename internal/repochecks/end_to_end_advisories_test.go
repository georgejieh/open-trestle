package repochecks

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/internal/checksandbox"
)

// userAdvisories is the user's advisory database folder, read before
// TestMain moves the state folder.
var userAdvisories string

func packageLock(version string) string {
	return `{
  "name": "app",
  "version": "1.0.0",
  "lockfileVersion": 3,
  "requires": true,
  "packages": {
    "": {"name": "app", "version": "1.0.0", "dependencies": {"lodash": "` + version + `"}},
    "node_modules/lodash": {"version": "` + version + `", "resolved": "https://registry.npmjs.org/lodash/-/lodash-` + version + `.tgz"}
  }
}
`
}

// The real osv-scanner, offline in the real sandbox against the user's npm
// database, reports the advisory a downgrade of lodash brings back. It skips
// when the tool, the database or the sandbox is missing here.
func TestEndToEndDependencyAdvisories(t *testing.T) {
	if userAdvisories == "" || !isFile(AdvisoryDatabaseFile(userAdvisories, "npm")) {
		t.Skip("no npm advisory database here; run trestle checks advisories update in a checkout with a package-lock.json")
	}
	machine := realHost()
	machine.advisories = userAdvisories
	limits := checksandbox.DefaultLimits()
	limits.Time = 5 * time.Minute
	report, err := runWith(context.Background(), Input{
		BaseTree: writeTree(t, map[string]string{"package-lock.json": packageLock("4.17.21")}), HeadTree: writeTree(t, map[string]string{"package-lock.json": packageLock("4.17.20")}),
		Scope: Scope{Changed: []string{"package-lock.json"}}, Limits: limits, Budget: 15 * time.Minute,
	}, machine)
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(report.Results, func(result Result) bool { return result.Stack == AdvisoryStack })
	if index < 0 {
		t.Fatalf("no advisory check: %+v", report.Results)
	}
	result := report.Results[index]
	if !result.Ran && cannotRunHere(result.Reason) {
		t.Skipf("the check could not run here: %s", result.Reason)
	}
	t.Log(report.Summary())
	if !result.Ran {
		t.Fatalf("the check did not run: %s", result.Reason)
	}
	if !slices.ContainsFunc(result.NewFailures, func(id string) bool {
		return strings.HasPrefix(id, "package-lock.json: lodash 4.17.20: ") && strings.Contains(id, "GHSA-35jh-r3h4-6jhm") && strings.Contains(id, "4.17.21")
	}) {
		t.Fatalf("new failures %q", result.NewFailures)
	}
	if slices.ContainsFunc(result.NewFailures, func(id string) bool { return strings.Contains(id, "lodash 4.17.21:") }) {
		t.Fatalf("an advisory of base's version is new: %q", result.NewFailures)
	}
}
