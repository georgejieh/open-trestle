package repoprofile

import (
	"path"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// Test layouts.
const (
	LayoutColocated     = "colocated"
	LayoutTestDirectory = "test_directory"
)

// Tests describes how a repository tests itself.
type Tests struct {
	Frameworks []string `json:"frameworks"` // closed tokens, sorted
	Layouts    []string `json:"layouts"`    // closed tokens, sorted
	Files      int      `json:"files"`      // analysed test files
}

type frameworkRule struct {
	languages []syntaxanalysis.Language
	source    string
	framework string
}

var (
	scriptLanguages = []syntaxanalysis.Language{syntaxanalysis.LanguageJavaScript, syntaxanalysis.LanguageTypeScript, syntaxanalysis.LanguageTSX}
	cLanguages      = []syntaxanalysis.Language{syntaxanalysis.LanguageC}
	cppLanguages    = []syntaxanalysis.Language{syntaxanalysis.LanguageCPP}
	goLanguages     = []syntaxanalysis.Language{syntaxanalysis.LanguageGo}
	pythonLanguages = []syntaxanalysis.Language{syntaxanalysis.LanguagePython}
	javaLanguages   = []syntaxanalysis.Language{syntaxanalysis.LanguageJava}
	csharpLanguages = []syntaxanalysis.Language{syntaxanalysis.LanguageCSharp}
	phpLanguages    = []syntaxanalysis.Language{syntaxanalysis.LanguagePHP}
	rubyLanguages   = []syntaxanalysis.Language{syntaxanalysis.LanguageRuby}
	rustLanguages   = []syntaxanalysis.Language{syntaxanalysis.LanguageRust}
	swiftLanguages  = []syntaxanalysis.Language{syntaxanalysis.LanguageSwift}

	// frameworkRules name a test framework from an import source: the source,
	// without the angle brackets of a system include, equals the rule's or
	// continues it after a slash, a dot or a backslash. A rule without a
	// source names the built-in framework of its languages, which every test
	// file of those languages uses.
	frameworkRules = []frameworkRule{
		{goLanguages, "testing", "go_testing"},
		{goLanguages, "github.com/stretchr/testify", "testify"},
		{goLanguages, "github.com/onsi/ginkgo", "ginkgo"},
		{pythonLanguages, "pytest", "pytest"},
		{pythonLanguages, "unittest", "unittest"},
		{scriptLanguages, "vitest", "vitest"},
		{scriptLanguages, "jest", "jest"},
		{scriptLanguages, "@jest/globals", "jest"},
		{scriptLanguages, "mocha", "mocha"},
		{scriptLanguages, "@playwright/test", "playwright"},
		{scriptLanguages, "node:test", "node_test"},
		{javaLanguages, "org.junit", "junit"},
		{javaLanguages, "org.testng", "testng"},
		{csharpLanguages, "Xunit", "xunit"},
		{csharpLanguages, "NUnit", "nunit"},
		{csharpLanguages, "Microsoft.VisualStudio.TestTools.UnitTesting", "mstest"},
		{phpLanguages, "PHPUnit", "phpunit"},
		{phpLanguages, "Pest", "pest"},
		{swiftLanguages, "XCTest", "xctest"},
		{swiftLanguages, "Testing", "swift_testing"},
		{cLanguages, "unity", "unity"},
		{cppLanguages, "gtest", "googletest"},
		{cppLanguages, "gmock", "googletest"},
		{cppLanguages, "catch2", "catch2"},
		{cppLanguages, "catch", "catch2"},
		{cppLanguages, "doctest", "doctest"},
		{rustLanguages, "", "rust_test"},
		{rubyLanguages, "rspec", "rspec"},
		{rubyLanguages, "spec_helper", "rspec"},
		{rubyLanguages, "rails_helper", "rspec"},
		{rubyLanguages, "minitest", "minitest"},
		{rubyLanguages, "test/unit", "test_unit"},
	}

	testDirectories = map[string]bool{"test": true, "tests": true, "__tests__": true, "spec": true, "specs": true}
)

func (r frameworkRule) matches(language syntaxanalysis.Language, source string) bool {
	source = strings.TrimSuffix(strings.TrimPrefix(source, "<"), ">")
	return r.source != "" && slices.Contains(r.languages, language) &&
		(source == r.source || strings.HasPrefix(source, r.source+"/") || strings.HasPrefix(source, r.source+".") || strings.HasPrefix(source, r.source+"\\"))
}

func detectTests(files []repoindex.FileEntry, imports func(path string) []string) Tests {
	tests := Tests{Frameworks: []string{}, Layouts: []string{}}
	sourceDirectories := map[string]bool{}
	for _, f := range files {
		if f.Role == repoindex.RoleSource && f.Status == repoindex.StatusIndexed && f.Language != "" {
			sourceDirectories[path.Dir(f.Path)+"\x00"+string(f.Language)] = true
		}
	}
	frameworks, layouts := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		if !isAnalysedTest(f) {
			continue
		}
		tests.Files++
		dir := path.Dir(f.Path)
		if sourceDirectories[dir+"\x00"+string(f.Language)] {
			layouts[LayoutColocated] = true
		}
		for _, element := range strings.Split(dir, "/") {
			if testDirectories[element] {
				layouts[LayoutTestDirectory] = true
			}
		}
		for _, rule := range frameworkRules {
			if rule.source == "" && slices.Contains(rule.languages, f.Language) {
				frameworks[rule.framework] = true
			}
		}
		if imports == nil {
			continue
		}
		for _, source := range imports(f.Path) {
			for _, rule := range frameworkRules {
				if rule.matches(f.Language, source) {
					frameworks[rule.framework] = true
				}
			}
		}
	}
	for name := range frameworks {
		tests.Frameworks = append(tests.Frameworks, name)
	}
	for name := range layouts {
		tests.Layouts = append(tests.Layouts, name)
	}
	slices.Sort(tests.Frameworks)
	slices.Sort(tests.Layouts)
	return tests
}
