package repoconfig

import (
	"slices"
	"testing"

	"github.com/georgejieh/open-trestle/agentprofile"
)

func TestProtectedPaths(t *testing.T) {
	for _, example := range protectedExamples {
		if !Protected(example) {
			t.Errorf("Protected(%q) = false", example)
		}
	}
	for path, want := range map[string]bool{
		".github/dependabot.yml":                   true,
		".GitHub/CODEOWNERS":                       true,
		".trestle/review-instructions.md":          true,
		"docs/AGENTS.md":                           true,
		"web/package.json":                         true,
		"services/api/pdm.lock":                    true,
		"android/gradle.lockfile":                  true,
		"android/gradle/verification-metadata.xml": true,
		"bin/Release/App.deps.json":                true,
		"docs/verification-metadata.xml":           false,
		"services/api/Dockerfile":                  true,
		"deploy/dockerfile.prod":                   true,
		"certs/dev/server.pem":                     true,
		"app/.env.production":                      true,
		"docs/generated/api.md":                    false,
		"web/__snapshots__/a.snap":                 false,
		"internal/api/handler.go":                  false,
		"docs/github.md":                           false,
	} {
		if got := Protected(path); got != want {
			t.Errorf("Protected(%q) = %t", path, got)
		}
	}
}

// The security globs are the security reviewer's own.
func TestSecurityGlobsAreTheSecurityProfiles(t *testing.T) {
	catalog, err := agentprofile.DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	profile, ok := catalog.Profile(agentprofile.ProfileSecurityProbe)
	if !ok || !slices.Equal(profile.Activation().PathGlobs, securityGlobs) {
		t.Fatalf("security profile globs %v, want %v", profile.Activation().PathGlobs, securityGlobs)
	}
}

func TestExcludeRefusesProtectedPaths(t *testing.T) {
	for glob, covered := range map[string]string{
		".github/**":             ".github/",
		".GitHub/dependabot.yml": ".GitHub/",
		".trestle/*":             ".trestle/",
		"**":                     ".github/workflows/ci.yml",
		"*":                      ".gitlab-ci.yml",
		"*.md":                   "AGENTS.md",
		"**/*.json":              "package.json",
		"**/*.lock":              "yarn.lock",
		"dockerfile*":            "Dockerfile",
		"**/*.pem":               "server.pem",
		"**/.env.*":              ".env.local",
		"requirements*.txt":      "requirements.txt",
	} {
		refused(t, "version: 1\npaths:\n  exclude:\n    - \"docs/generated/**\"\n    - \""+glob+"\"\n", 5, `exclude glob "`+glob+`" covers `+covered+",")
	}
	for _, glob := range []string{"docs/generated/**", "**/*.snap", "**/__snapshots__/*", "**/*.pb.go", "*/generated/**", "docs/**/*.md", "fixtures/**/*.json"} {
		if _, err := Parse([]byte("version: 1\npaths:\n  exclude: [\"" + glob + "\"]\n")); err != nil {
			t.Errorf("%s: Parse = %v", glob, err)
		}
	}
}
