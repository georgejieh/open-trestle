package review

import (
	"path"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/diagnostics"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// BoundedSeverity is the level the host reports for a finding the checker
// verified at level, with the bound that lowered it, or "" when the level
// stands. The level is at most medium when the checker showed no path to
// impact. When the category is known and is not security, the file's name
// bounds it too (fileBound). A finding of unknown category may be a security
// finding, so it gets no file bound.
func BoundedSeverity(level Severity, path string, category CandidateCategory, noImpactPath bool) (Severity, diagnostics.SeverityBound) {
	reported, bound := diagnostics.ReviewSeverity(level), diagnostics.SeverityBound("")
	lower := func(candidate diagnostics.SeverityBound) {
		if ceiling := candidate.Ceiling(); candidate != "" && reported.Rank() > ceiling.Rank() {
			reported, bound = ceiling, candidate
		}
	}
	if noImpactPath {
		lower(diagnostics.SeverityBoundNoImpactPath)
	}
	if category != "" && category != CandidateCategorySecurity {
		lower(fileBound(path))
	}
	return Severity(reported), bound
}

var (
	// lockFiles are the files package managers write to pin dependencies.
	lockFiles = map[string]bool{
		"package-lock.json": true, "yarn.lock": true, "pnpm-lock.yaml": true, "npm-shrinkwrap.json": true,
		"Cargo.lock": true, "go.sum": true, "poetry.lock": true, "Pipfile.lock": true, "composer.lock": true,
		"Gemfile.lock": true, "Podfile.lock": true, "Package.resolved": true, "uv.lock": true,
	}
	// generatedSuffixes end the names code generators and minifiers give
	// their output.
	generatedSuffixes = []string{
		".pb.go", ".pb.gw.go", "_pb2.py", "_pb2_grpc.py", "_pb2.pyi", ".pb.h", ".pb.cc", ".pb.c",
		".min.js", ".min.css", ".g.cs", ".g.i.cs", ".g.dart", ".freezed.dart", ".generated.ts", ".generated.js",
	}
	scriptExtensions        = map[string]bool{".js": true, ".mjs": true, ".cjs": true, ".jsx": true, ".ts": true, ".mts": true, ".cts": true, ".tsx": true}
	documentationExtensions = map[string]bool{".md": true, ".mdx": true, ".rst": true, ".adoc": true, ".txt": true}
	documentationNames      = map[string]bool{"README": true, "CHANGELOG": true, "CHANGES": true, "HISTORY": true, "CONTRIBUTING": true, "AUTHORS": true, "NOTICE": true}
)

// fileBound is the bound of a file whose name no hand-written production
// file uses; any other file keeps the checker's level:
//   - at most low for a generated or vendored file: a lock file, a name a
//     code generator or minifier gives its output, zz_generated.*, a path
//     in a node_modules directory, under vendor at the repository root, or a
//     Go file under any vendor directory;
//   - at most medium for a test file: a Go file ending _test.go, a
//     JavaScript or TypeScript file with .test. or .spec. in its name, or
//     conftest.py;
//   - at most low for a documentation file: a file with a documentation
//     extension under the top-level docs directory, or a README, CHANGELOG,
//     CHANGES, HISTORY, CONTRIBUTING, AUTHORS or NOTICE file with no
//     extension or a documentation one, but never a dependency manifest
//     (syntaxanalysis.IsDependencyManifest), a pip constraints*.txt file or a
//     file in a requirements directory.
func fileBound(filePath string) diagnostics.SeverityBound {
	base := path.Base(filePath)
	directories := strings.Split(path.Dir(filePath), "/")
	switch {
	case generated(base) || vendored(directories, base):
		return diagnostics.SeverityBoundGeneratedFiles
	case testName(base):
		return diagnostics.SeverityBoundTestFiles
	case documentation(filePath, directories, base):
		return diagnostics.SeverityBoundDocumentationFiles
	}
	return ""
}

func generated(base string) bool {
	return lockFiles[base] || strings.HasPrefix(base, "zz_generated.") || slices.ContainsFunc(generatedSuffixes, func(suffix string) bool { return strings.HasSuffix(base, suffix) })
}

func vendored(directories []string, base string) bool {
	for index, directory := range directories {
		if directory == "node_modules" || directory == "vendor" && (index == 0 || path.Ext(base) == ".go") {
			return true
		}
	}
	return false
}

func testName(base string) bool {
	return strings.HasSuffix(base, "_test.go") || base == "conftest.py" ||
		scriptExtensions[path.Ext(base)] && (strings.Contains(base, ".test.") || strings.Contains(base, ".spec."))
}

func documentation(filePath string, directories []string, base string) bool {
	extension := path.Ext(base)
	if extension != "" && !documentationExtensions[strings.ToLower(extension)] {
		return false
	}
	named := documentationNames[strings.ToUpper(strings.TrimSuffix(base, extension))]
	inDocs := directories[0] == "docs" && extension != ""
	return (named || inDocs) && !syntaxanalysis.IsDependencyManifest(filePath) && !pipConstraints(base) && !slices.Contains(directories, "requirements")
}

// pipConstraints reports a pip constraints file, which pins versions the way
// a requirements file does.
func pipConstraints(base string) bool {
	base = strings.ToLower(base)
	return strings.HasPrefix(base, "constraints") && strings.HasSuffix(base, ".txt")
}
