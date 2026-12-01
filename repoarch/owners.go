package repoarch

import (
	"strings"

	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// ownersPaths are where GitHub looks for a CODEOWNERS file, in the order it
// looks; the first one found is used.
var ownersPaths = []string{".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS"}

// OwnerRule is one rule of a CODEOWNERS file: its line, and its pattern and
// owners as written. A rule without owners leaves the paths it matches
// without one.
type OwnerRule struct {
	Line    int                   `json:"line"`
	Pattern syntaxanalysis.Text   `json:"pattern"`
	Owners  []syntaxanalysis.Text `json:"owners"`
	pattern pattern
}

// parseOwners reads the rules of a CODEOWNERS file. Its patterns use the
// syntax of pattern without negation. It reports whether it skipped a line
// it does not support or rules past the limit.
func parseOwners(content []byte, maxRules int) ([]OwnerRule, bool, bool) {
	rules := []OwnerRule{}
	skipped, cut := false, false
	for i, line := range strings.Split(string(content), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		p, ok := parsePattern(fields[0])
		if !ok || p.negate {
			skipped = true
			continue
		}
		if len(rules) == maxRules {
			cut = true
			continue
		}
		rule := OwnerRule{Line: i + 1, Pattern: syntaxanalysis.NewText(fields[0]), Owners: []syntaxanalysis.Text{}, pattern: p}
		for _, owner := range fields[1:] {
			if strings.HasPrefix(owner, "#") {
				break
			}
			rule.Owners = append(rule.Owners, syntaxanalysis.NewText(owner))
		}
		rules = append(rules, rule)
	}
	return rules, skipped, cut
}

// covers reports whether a rule matches a file, given as its segments: the
// file itself or a directory above it. As GitHub documents, a pattern
// ending in "/*" covers only the files directly in its directory.
func (r OwnerRule) covers(segments []string) bool {
	if r.pattern.match(segments, false) {
		return true
	}
	if r.pattern.segments[len(r.pattern.segments)-1] == "*" {
		return false
	}
	for n := len(segments) - 1; n >= 1; n-- {
		if r.pattern.match(segments[:n], true) {
			return true
		}
	}
	return false
}

// ownersOf returns the owners of a file: those of the last rule that
// covers it, or none.
func ownersOf(rules []OwnerRule, filePath string, w *work) []syntaxanalysis.Text {
	segments := strings.Split(filePath, "/")
	for i := len(rules) - 1; i >= 0; i-- {
		if !w.spend(1) {
			return nil
		}
		if rules[i].covers(segments) {
			return rules[i].Owners
		}
	}
	return nil
}
