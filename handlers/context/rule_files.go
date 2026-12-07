package context

import (
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/internal/pathglob"
	"github.com/georgejieh/open-trestle/internal/yamlsubset"
)

// ruleFileGlobKeys are the front matter keys that hold the globs of a rule
// file in each folder whose files may have front matter.
var ruleFileGlobKeys = map[string]string{".cursor/rules/": "globs", ".claude/rules/": "paths"}

// Rule file front matter bounds: globs per file, counted after brace
// expansion, and alternatives in one brace.
const (
	maximumRuleFileGlobs     = 64
	maximumBraceAlternatives = 16
)

// ruleFileApplies reports whether an instruction file applies to a change
// whose reviewed files are reviewed. Only files in .cursor/rules and
// .claude/rules read front matter: a file without it always applies, and one
// with it applies when alwaysApply is true or one of its globs (globs for
// .cursor/rules, paths for .claude/rules) matches a reviewed file. The one
// exception to the strict YAML subset is an unquoted top-level globs line in
// .cursor/rules (see quotePlainGlobs). readable is false when the front
// matter is larger than one instruction file, is not in the strict subset,
// has keys of the wrong form, or has globs of which none is valid; such a
// file never applies.
func ruleFileApplies(filePath string, content []byte, reviewed []string) (applies, readable bool) {
	key := ""
	for folder, globKey := range ruleFileGlobKeys {
		if strings.HasPrefix(filePath, folder) {
			key = globKey
		}
	}
	if key == "" {
		return true, true
	}
	header, present, ok := frontMatter(strings.TrimPrefix(string(content), "\ufeff"))
	if !present {
		return true, true
	}
	if !ok || len(header) > maximumInstructionFileBytes {
		return false, false
	}
	header = strings.ReplaceAll(header, "\r\n", "\n")
	if key == "globs" {
		if header, ok = quotePlainGlobs(header); !ok {
			return false, false
		}
	}
	node, err := yamlsubset.Parse([]byte(header), maximumInstructionFileBytes)
	if err != nil || node.Kind != yamlsubset.Mapping && node.Kind != yamlsubset.Null {
		return false, false
	}
	always := false
	var globs []string
	for _, pair := range node.Pairs {
		value := pair.Value
		switch pair.Key {
		case "alwaysApply":
			if value == nil || value.Kind != yamlsubset.Scalar || value.Quoted || value.Value != "true" && value.Value != "false" {
				return false, false
			}
			always = value.Value == "true"
		case key:
			if globs, ok = frontMatterGlobs(value); !ok {
				return false, false
			}
		}
	}
	if always {
		return true, true
	}
	return slices.ContainsFunc(globs, func(glob string) bool {
		return slices.ContainsFunc(reviewed, func(filePath string) bool { return pathglob.Match(glob, filePath) })
	}), true
}

// frontMatter returns the lines between an opening "---" line, the first
// line of text, and the next "---" line. present is false when the text does
// not open with one, and ok is false when the front matter is not closed.
func frontMatter(text string) (header string, present, ok bool) {
	first, rest, _ := strings.Cut(text, "\n")
	if strings.TrimSuffix(first, "\r") != "---" {
		return "", false, false
	}
	offset := 0
	for _, line := range strings.SplitAfter(rest, "\n") {
		if strings.TrimRight(line, "\r\n") == "---" {
			return rest[:offset], true, true
		}
		offset += len(line)
	}
	return "", true, false
}

// quotePlainGlobs rewrites in place each top-level globs line of Cursor front
// matter whose value is unquoted, such as "globs: *.ts,*.tsx", which Cursor
// writes but the strict YAML subset refuses (a leading * is an alias), as a
// single-quoted scalar. The whole header is then parsed, so the rest of its
// structure is checked as before. ok is false when such a value holds a
// quote or backslash.
func quotePlainGlobs(header string) (string, bool) {
	lines := strings.SplitAfter(header, "\n")
	for index, line := range lines {
		body := strings.TrimSuffix(line, "\n")
		value, isGlobs := strings.CutPrefix(body, "globs: ")
		value = strings.TrimSpace(value)
		if !isGlobs || value == "" || strings.ContainsRune(`"'[-|>#`, rune(value[0])) {
			continue
		}
		comment := ""
		if at := strings.Index(value, " #"); at >= 0 {
			value, comment = strings.TrimSpace(value[:at]), value[at:]
		}
		if strings.ContainsAny(value, `"'\`) {
			return "", false
		}
		lines[index] = "globs: '" + value + "'" + comment + line[len(body):]
	}
	return strings.Join(lines, ""), true
}

// frontMatterGlobs reads globs given as a list of strings, each one glob, or
// as one string of comma-separated globs, and returns the valid ones,
// expanded and ready to match (see ruleGlobs). No value gives none.
func frontMatterGlobs(value *yamlsubset.Node) ([]string, bool) {
	var written []string
	switch {
	case value == nil || value.Kind == yamlsubset.Null:
		return nil, true
	case value.Kind == yamlsubset.Scalar:
		written = splitGlobs(value.Value)
	case value.Kind == yamlsubset.Sequence:
		for _, item := range value.Items {
			if item == nil || item.Kind != yamlsubset.Scalar {
				return nil, false
			}
			if glob := strings.TrimSpace(item.Value); glob != "" {
				written = append(written, glob)
			}
		}
	default:
		return nil, false
	}
	return ruleGlobs(written)
}

// splitGlobs splits text at the commas outside braces and drops empty globs.
func splitGlobs(text string) []string {
	var globs []string
	depth, start := 0, 0
	for index := 0; index <= len(text); index++ {
		if index < len(text) {
			switch text[index] {
			case '{':
				depth++
			case '}':
				depth--
			}
			if text[index] != ',' || depth > 0 {
				continue
			}
		}
		if glob := strings.TrimSpace(text[start:index]); glob != "" {
			globs = append(globs, glob)
		}
		start = index + 1
	}
	return globs
}

// ruleGlobs expands the braces of written globs and returns those valid for
// pathglob, each checked once. A glob without a slash matches a file of that
// name in any folder, so it gets a "**/" prefix. ok is false when the globs
// expand to more than maximumRuleFileGlobs, or when there are globs and none
// is valid.
func ruleGlobs(written []string) (globs []string, ok bool) {
	if len(written) > maximumRuleFileGlobs {
		return nil, false
	}
	count := 0
	for _, glob := range written {
		expanded, expandable := expandBraces(glob)
		if count += len(expanded); count > maximumRuleFileGlobs {
			return nil, false
		}
		for _, glob := range expanded {
			if !strings.Contains(glob, "/") && glob != "**" {
				glob = "**/" + glob
			}
			if expandable && pathglob.Valid(glob) == nil {
				globs = append(globs, glob)
			}
		}
	}
	return globs, len(written) == 0 || len(globs) > 0
}

// expandBraces expands the one brace of a glob, such as "*.{ts,tsx}", into
// at most maximumBraceAlternatives globs. ok is false for nested, unclosed or
// repeated braces and for more alternatives.
func expandBraces(glob string) (globs []string, ok bool) {
	open := strings.IndexByte(glob, '{')
	if open < 0 {
		return []string{glob}, !strings.Contains(glob, "}")
	}
	length := strings.IndexByte(glob[open:], '}')
	if length < 0 || strings.Contains(glob[:open], "}") {
		return nil, false
	}
	inner, suffix := glob[open+1:open+length], glob[open+length+1:]
	alternatives := strings.Split(inner, ",")
	if strings.Contains(inner, "{") || strings.ContainsAny(suffix, "{}") || len(alternatives) > maximumBraceAlternatives {
		return nil, false
	}
	for _, alternative := range alternatives {
		globs = append(globs, glob[:open]+alternative+suffix)
	}
	return globs, true
}
