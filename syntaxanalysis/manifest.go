package syntaxanalysis

import (
	"path"
	"slices"
	"strings"
)

// Dependency manifests, by lowercase base name or extension, and the lock
// files package managers generate from them.
var (
	dependencyManifestNames = map[string]bool{
		"go.mod": true, "package.json": true, "requirements.txt": true, "pipfile": true, "pyproject.toml": true,
		"cargo.toml": true, "gemfile": true, "gems.rb": true, "pom.xml": true, "build.gradle": true, "build.gradle.kts": true,
		"composer.json": true, "cmakelists.txt": true, "vcpkg.json": true, "conanfile.txt": true,
		"packages.config": true, "directory.packages.props": true, "package.swift": true,
	}
	dependencyManifestExtensions = []string{".csproj", ".gemspec"}
	dependencyLockNames          = map[string]bool{
		"go.sum": true, "package-lock.json": true, "npm-shrinkwrap.json": true, "yarn.lock": true, "pnpm-lock.yaml": true,
		"bun.lock": true, "pipfile.lock": true, "poetry.lock": true, "uv.lock": true, "cargo.lock": true,
		"gemfile.lock": true, "composer.lock": true, "packages.lock.json": true, "conan.lock": true, "package.resolved": true,
		"pdm.lock": true, "pylock.toml": true, "gradle.lockfile": true, "buildscript-gradle.lockfile": true, "gems.locked": true,
	}
)

// IsDependencyManifest reports whether a path names a dependency manifest
// that people edit, such as go.mod, package.json or a .csproj file. Lock
// files are not manifests.
func IsDependencyManifest(filePath string) bool {
	base := strings.ToLower(path.Base(filePath))
	if dependencyManifestNames[base] || strings.HasPrefix(base, "requirements") && strings.HasSuffix(base, ".txt") {
		return true
	}
	return slices.Contains(dependencyManifestExtensions, path.Ext(base))
}

// IsDependencyLockFile reports whether a path names a file that a package
// manager generates to record resolved dependencies: a lock file, a .NET
// .deps.json file or Gradle's verification metadata.
func IsDependencyLockFile(filePath string) bool {
	lower := strings.ToLower(filePath)
	base := path.Base(lower)
	return dependencyLockNames[base] || strings.HasSuffix(base, ".deps.json") ||
		base == "verification-metadata.xml" && path.Base(path.Dir(lower)) == "gradle"
}
