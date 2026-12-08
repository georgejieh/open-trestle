// Package pathrole says what a repository file is for, from fixed rules on
// its path.
package pathrole

import (
	"path"
	"strings"

	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// Role says what a file is for.
type Role string

const (
	Source    Role = "source"
	Test      Role = "test"
	Config    Role = "config"
	Docs      Role = "docs"
	Generated Role = "generated"
	Vendored  Role = "vendored"
	Other     Role = "other"
)

var (
	vendoredDirectories = map[string]bool{"vendor": true, "third_party": true, "third-party": true, "thirdparty": true, "node_modules": true, "bower_components": true, "Pods": true, "Carthage": true}
	testDirectories     = map[string]bool{"test": true, "tests": true, "__tests__": true, "spec": true, "specs": true, "testdata": true, "fixtures": true, "__fixtures__": true, "__mocks__": true}
	docsDirectories     = map[string]bool{"doc": true, "docs": true, "documentation": true}

	generatedNames = map[string]bool{
		"package-lock.json": true, "yarn.lock": true, "pnpm-lock.yaml": true, "npm-shrinkwrap.json": true,
		"Cargo.lock": true, "go.sum": true, "poetry.lock": true, "Pipfile.lock": true, "composer.lock": true,
		"Gemfile.lock": true, "Podfile.lock": true, "Package.resolved": true, "uv.lock": true,
	}
	generatedSuffixes = []string{
		".pb.go", ".pb.gw.go", "_pb2.py", "_pb2_grpc.py", "_pb2.pyi", ".pb.h", ".pb.cc", ".pb.c",
		"_grpc.pb.go", ".min.js", ".min.css", ".designer.cs", ".g.cs", ".g.i.cs", ".g.dart",
		".freezed.dart", "_generated.go", ".generated.ts", ".generated.js", ".gen.go",
	}
	generatedPrefixes = []string{"zz_generated."}

	docsExtensions   = map[string]bool{".md": true, ".markdown": true, ".rst": true, ".adoc": true, ".asciidoc": true, ".txt": true, ".rtf": true}
	docsNames        = []string{"README", "CHANGELOG", "CHANGES", "LICENSE", "LICENCE", "NOTICE", "AUTHORS", "CONTRIBUTING", "CODE_OF_CONDUCT", "SECURITY", "SUPPORT", "GOVERNANCE", "HISTORY"}
	configExtensions = map[string]bool{
		".json": true, ".jsonc": true, ".json5": true, ".yaml": true, ".yml": true, ".toml": true, ".ini": true,
		".cfg": true, ".conf": true, ".properties": true, ".xml": true, ".plist": true, ".gradle": true,
		".cmake": true, ".mk": true, ".bazel": true, ".bzl": true, ".csproj": true, ".fsproj": true,
		".vbproj": true, ".sln": true, ".props": true, ".targets": true, ".gemspec": true, ".editorconfig": true,
		".env": true, ".mod": true, ".work": true,
	}
	configNames = map[string]bool{
		"Makefile": true, "makefile": true, "GNUmakefile": true, "Dockerfile": true, "Containerfile": true,
		"CMakeLists.txt": true, "BUILD": true, "WORKSPACE": true, "Gemfile": true, "Rakefile": true,
		"Podfile": true, "Package.swift": true, "Pipfile": true, "requirements.txt": true, "Jenkinsfile": true,
		"Procfile": true, "Vagrantfile": true, "Justfile": true, "justfile": true, "Taskfile": true,
		".gitignore": true, ".gitattributes": true, ".gitmodules": true, ".dockerignore": true,
		".npmrc": true, ".nvmrc": true, ".prettierrc": true, ".eslintrc": true, ".babelrc": true,
		"CODEOWNERS": true, "setup.py": true,
	}
	configDirectories = map[string]bool{".github": true, ".circleci": true, ".gitlab": true, ".buildkite": true, ".devcontainer": true}
)

// Classify returns the role a path implies, checked in this order: vendored
// (a vendor, third_party, node_modules or similar directory), generated (lock
// files and the names code generators give their output), test (a test
// directory or a test file name of the file's language), docs (documentation
// extensions, documentation names such as README or LICENSE with no
// extension or a documentation one, and files under a top-level docs
// directory that are not code, HTML included), config, source (a language
// with an analyzer) and other.
func Classify(filePath string) Role {
	directories := strings.Split(path.Dir(filePath), "/")
	base := path.Base(filePath)
	extension := strings.ToLower(path.Ext(base))
	for _, d := range directories {
		if vendoredDirectories[d] {
			return Vendored
		}
	}
	if generatedNames[base] || extension == ".lock" || hasAnySuffix(base, generatedSuffixes) || hasAnyPrefix(base, generatedPrefixes) {
		return Generated
	}
	language, analysable := syntaxanalysis.LanguageForPath(base)
	if syntaxanalysis.IsTestFile(base) {
		return Test
	}
	for _, d := range directories {
		if testDirectories[d] {
			return Test
		}
	}
	if docsExtensions[extension] && !configNames[base] || isDocsName(base) {
		return Docs
	}
	if configNames[base] || configExtensions[extension] || strings.HasPrefix(base, "tsconfig") && extension == ".json" {
		return Config
	}
	for _, d := range directories {
		if configDirectories[d] {
			return Config
		}
	}
	inDocs := docsDirectories[directories[0]]
	switch {
	case analysable && !(inDocs && language == syntaxanalysis.LanguageHTML):
		return Source
	case inDocs:
		return Docs
	}
	return Other
}

// isDocsName reports a documentation name, such as README, LICENSE or
// HISTORY, with no extension or a documentation one, so history.go stays
// code.
func isDocsName(base string) bool {
	extension := path.Ext(base)
	if extension != "" && !docsExtensions[strings.ToLower(extension)] {
		return false
	}
	upper := strings.ToUpper(strings.TrimSuffix(base, extension))
	for _, name := range docsNames {
		if upper == name {
			return true
		}
	}
	return false
}

func hasAnySuffix(s string, suffixes []string) bool {
	for _, suffix := range suffixes {
		if strings.HasSuffix(s, suffix) {
			return true
		}
	}
	return false
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}
