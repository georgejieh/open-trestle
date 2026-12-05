package repochecks

import (
	"path/filepath"
	"slices"
	"strings"
)

// removedPrefix starts the reason of a check that the change removes.
const removedPrefix = "the change removes this check by "

// removedChecks are the checks detected on base that head does not have,
// when the change edits, adds or deletes a file the base check is detected
// from. Each is a result that did not run: head has nothing to run, and a
// run on base alone has nothing to compare with.
func removedChecks(base, head []detected, input Input) []Result {
	seen := map[string]bool{}
	for _, value := range head {
		seen[value.key] = true
	}
	var results []Result
	for _, value := range base {
		if seen[value.key] {
			continue
		}
		sources := slices.Clone(value.sources)
		slices.Sort(sources)
		var edits []string
		for _, file := range slices.Compact(sources) {
			if slices.Contains(input.Scope.Changed, file) {
				edits = append(edits, editOf(file, input))
			}
		}
		if len(edits) == 0 {
			continue
		}
		seen[value.key] = true
		results = append(results, Result{Name: value.check.Name, Stack: value.check.Stack, Reason: removedPrefix + strings.Join(edits, ", ")})
	}
	return results
}

// editOf words what the change does to file.
func editOf(file string, input Input) string {
	onBase := isFile(filepath.Join(input.BaseTree, filepath.FromSlash(file)))
	onHead := isFile(filepath.Join(input.HeadTree, filepath.FromSlash(file)))
	switch {
	case onBase && !onHead:
		return "deleting " + file
	case onHead && !onBase:
		return "adding " + file
	}
	return "editing " + file
}
