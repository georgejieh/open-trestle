package repoconfig

import (
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/internal/pathglob"
	"github.com/georgejieh/open-trestle/internal/patternhygiene"
	"github.com/georgejieh/open-trestle/repoprofile"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// protectedFolders are the folders, in lowercase, whose files are protected.
var protectedFolders = []string{".github", ".trestle", ".circleci", ".buildkite", ".husky"}

// securityGlobs are the path globs of the security reviewer's profile.
var securityGlobs = []string{"**/*.key", "**/*.pem", "**/.env", "**/.env.*"}

// protectedExamples are paths of each kind of protected file. An exclude
// glob that matches one, or that starts with a protected folder, is refused.
var protectedExamples = []string{
	".github/workflows/ci.yml", ".trestle/config.yaml", ".circleci/config.yml", ".buildkite/pipeline.yml", ".husky/pre-commit",
	".gitlab-ci.yml", "azure-pipelines.yml", "Jenkinsfile", ".pre-commit-config.yaml", "lefthook.yml",
	"AGENTS.md", "CLAUDE.md", "GEMINI.md", "SKILL.md", ".cursorrules", ".cursor/rules/review.mdc", "skills/review.md",
	".windsurfrules", ".clinerules", ".clinerules/review.md", ".claude/rules/review.md",
	"go.mod", "package.json", "requirements.txt", "requirements-dev.txt", "Pipfile", "pyproject.toml", "Cargo.toml",
	"Gemfile", "gems.rb", "pom.xml", "build.gradle", "build.gradle.kts", "composer.json", "CMakeLists.txt", "vcpkg.json",
	"conanfile.txt", "packages.config", "Directory.Packages.props", "Package.swift", "app.csproj", "app.gemspec",
	"go.sum", "package-lock.json", "npm-shrinkwrap.json", "yarn.lock", "pnpm-lock.yaml", "bun.lock", "Pipfile.lock",
	"poetry.lock", "uv.lock", "Cargo.lock", "Gemfile.lock", "composer.lock", "packages.lock.json", "conan.lock",
	"Package.resolved", "pdm.lock", "pylock.toml", "gradle.lockfile", "buildscript-gradle.lockfile", "gems.locked",
	"app.deps.json", "gradle/verification-metadata.xml",
	"Dockerfile", "Dockerfile.dev",
	"server.key", "server.pem", ".env", ".env.local",
}

// Protected reports whether a review always reads a changed file, whatever
// paths.exclude says: CI and pre-commit configuration, the files under
// .github and .trestle, instruction and agent rule files, dependency
// manifests and lock files, Dockerfiles, and the files the security
// reviewer's path globs match.
func Protected(filePath string) bool {
	lower := strings.ToLower(filePath)
	first, _, _ := strings.Cut(lower, "/")
	base := lower[strings.LastIndex(lower, "/")+1:]
	if slices.Contains(protectedFolders, first) || repoprofile.CIFile(filePath) || patternhygiene.RuleFile(filePath) ||
		syntaxanalysis.IsDependencyManifest(filePath) || syntaxanalysis.IsDependencyLockFile(filePath) || strings.HasPrefix(base, "dockerfile") {
		return true
	}
	for _, glob := range securityGlobs {
		if pathglob.Match(glob, filePath) {
			return true
		}
	}
	return false
}

// ExcludedBy returns the first of globs that leaves a changed file out of a
// review. A protected file is never left out.
func ExcludedBy(globs []string, filePath string) (string, bool) {
	if Protected(filePath) {
		return "", false
	}
	for _, glob := range globs {
		if pathglob.Match(glob, filePath) {
			return glob, true
		}
	}
	return "", false
}

// coveredProtected returns a protected path that an exclude glob names, or
// "" when it names none. Case is ignored, as Protected ignores it for names.
func coveredProtected(glob string) string {
	first, _, _ := strings.Cut(glob, "/")
	if !strings.ContainsAny(first, "*?[") && slices.Contains(protectedFolders, strings.ToLower(first)) {
		return first + "/"
	}
	for _, example := range protectedExamples {
		if pathglob.Match(glob, example) || pathglob.Match(strings.ToLower(glob), strings.ToLower(example)) {
			return example
		}
	}
	return ""
}
