package repoprofile

import (
	"bytes"
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/georgejieh/da-yu/repoindex"
)

// Statuses of a linter configuration file.
const (
	LinterRead = "read"
	// LinterNotRead is a file that is too large, could not be read or is
	// not valid.
	LinterNotRead = "not_read"
	// LinterNotParsed is a JavaScript or TypeScript configuration, which
	// only running it would read.
	LinterNotParsed = "not_parsed"
)

const (
	maxLinterRules = 128
	maxRuleBytes   = 128
)

// LinterConfig is a linter configuration file at the root of a commit and
// the rules it selects and does not exclude by the same name, as
// "tool:rule" tokens in name order.
type LinterConfig struct {
	Path           string   `json:"path"`
	Tool           string   `json:"tool"`
	Status         string   `json:"status"`
	Rules          []string `json:"rules"`
	RulesNotListed int      `json:"rules_not_listed"`
}

var (
	// linterFiles maps the root files whose rules are read to the tool
	// each configures. A shared file is listed only when it holds the
	// tool's section, and not when it cannot be read.
	linterFiles = map[string]string{
		".flake8": "flake8", "setup.cfg": "flake8", "tox.ini": "flake8",
		"pyproject.toml": "ruff", "ruff.toml": "ruff", ".ruff.toml": "ruff", "staticcheck.conf": "staticcheck",
		".eslintrc": "eslint", ".eslintrc.json": "eslint", ".eslintrc.yaml": "eslint", ".eslintrc.yml": "eslint",
		".eslintrc.js": "eslint", ".eslintrc.cjs": "eslint",
		"eslint.config.js": "eslint", "eslint.config.mjs": "eslint", "eslint.config.cjs": "eslint",
		"eslint.config.ts": "eslint", "eslint.config.mts": "eslint", "eslint.config.cts": "eslint",
	}
	sharedLinterFiles = map[string]bool{"setup.cfg": true, "tox.ini": true, "pyproject.toml": true}
	scriptExtensions  = map[string]bool{".js": true, ".cjs": true, ".mjs": true, ".ts": true, ".mts": true, ".cts": true}

	// ruffOptions are the ruff options read, each at the top of the
	// configuration and in its lint table.
	ruffOptions = []string{"select", "extend-select", "ignore", "extend-ignore"}

	ruleName = regexp.MustCompile(`^[A-Za-z0-9@*][A-Za-z0-9@*/_.-]*$`)
)

// LinterConfigPaths returns, in path order, the files of a snapshot whose
// linter rules DetectConventions reads.
func LinterConfigPaths(files []repoindex.FileEntry) []string {
	var paths []string
	for _, f := range files {
		if _, ok := linterFiles[f.Path]; ok && f.Object != "" && f.Status != repoindex.StatusSymlink && f.Status != repoindex.StatusSubmodule {
			paths = append(paths, f.Path)
		}
	}
	slices.Sort(paths)
	return paths
}

// readLinters reads the linter configuration files of a commit. A file
// missing from contents could not be read.
func readLinters(files []repoindex.FileEntry, contents map[string][]byte) []LinterConfig {
	out := []LinterConfig{}
	for _, p := range LinterConfigPaths(files) {
		config := LinterConfig{Path: p, Tool: linterFiles[p], Status: LinterNotRead, Rules: []string{}}
		data, ok := contents[p]
		switch {
		case scriptExtensions[path.Ext(p)]:
			config.Status = LinterNotParsed
		case !ok || len(data) > MaxFileBytes || bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data):
			if sharedLinterFiles[p] {
				continue
			}
		default:
			selected, excluded, found, valid := linterRules(p, string(data))
			if !found {
				continue
			}
			if valid {
				config.Status = LinterRead
				config.Rules, config.RulesNotListed = ruleTokens(config.Tool, selected, excluded)
			}
		}
		out = append(out, config)
	}
	return out
}

// linterRules returns the rules a configuration file selects and those it
// excludes, whether it configures its tool, and whether its rule lists
// could be read.
func linterRules(p, text string) (selected, excluded []string, found, valid bool) {
	switch p {
	case ".flake8", "setup.cfg", "tox.ini":
		var values map[string][]string
		values, found, valid = iniValues(text, "flake8")
		return slices.Concat(values["select"], values["extend-select"]), slices.Concat(values["ignore"], values["extend-ignore"]), found || p == ".flake8", valid
	case "pyproject.toml":
		return ruffRules(text, "tool.ruff")
	case "ruff.toml", ".ruff.toml":
		selected, excluded, _, valid = ruffRules(text, "")
		return selected, excluded, true, valid
	case "staticcheck.conf":
		var values map[string][]string
		values, _, valid = tomlValues(text, "", map[string]bool{"checks": true})
		for _, check := range values["checks"] {
			switch {
			case strings.HasPrefix(check, "-"):
				excluded = append(excluded, check[1:])
			case check != "inherit":
				selected = append(selected, check)
			}
		}
		return selected, excluded, true, valid
	case ".eslintrc", ".eslintrc.json":
		if p == ".eslintrc.json" || strings.HasPrefix(strings.TrimSpace(text), "{") {
			selected, valid = eslintJSON(text)
			return selected, nil, true, valid
		}
	}
	selected, valid = eslintYAML(text)
	return selected, nil, true, valid
}

// ruffRules reads the rule lists of a ruff configuration whose options lie
// in table, "" for ruff.toml. An option in the lint table takes the place
// of the same option at the top.
func ruffRules(text, table string) (selected, excluded []string, found, valid bool) {
	top := ""
	if table != "" {
		top = table + "."
	}
	keys := map[string]bool{}
	for _, option := range ruffOptions {
		keys[top+option], keys[top+"lint."+option] = true, true
	}
	var values map[string][]string
	values, found, valid = tomlValues(text, table, keys)
	pick := func(option string) []string {
		if v, ok := values[top+"lint."+option]; ok {
			return v
		}
		return values[top+option]
	}
	return slices.Concat(pick("select"), pick("extend-select")), slices.Concat(pick("ignore"), pick("extend-ignore")), found, valid
}

// ruleTokens returns the selected rule names that are not excluded by the
// same name, written as "tool:rule" tokens, each once and in order, at most
// maxLinterRules, and the number left out.
func ruleTokens(tool string, selected, excluded []string) ([]string, int) {
	tokens := []string{}
	for _, rule := range selected {
		if len(rule) <= maxRuleBytes && ruleName.MatchString(rule) && !slices.Contains(excluded, rule) {
			tokens = append(tokens, tool+":"+rule)
		}
	}
	slices.Sort(tokens)
	tokens = slices.Compact(tokens)
	if len(tokens) > maxLinterRules {
		return tokens[:maxLinterRules], len(tokens) - maxLinterRules
	}
	return tokens, 0
}

// ruleWords splits a list of rules at commas and white space. flake8 has no
// comments within a value, so a "#" stays part of its word.
func ruleWords(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
}

// iniValues returns the words of each key of one section of an INI file,
// with "_" in a key read as "-", and whether the section is present. It is
// not valid when a line lies outside any section or is neither a key nor a
// continuation, as Python's configparser rejects them.
func iniValues(text, section string) (values map[string][]string, found, valid bool) {
	values = map[string][]string{}
	current, key := "", ""
	valid = true
	scanLines(text, func(line string) {
		trimmed := strings.TrimSpace(line)
		switch {
		case !valid || trimmed == "" || trimmed[0] == '#' || trimmed[0] == ';':
		case trimmed[0] == '[':
			current, _, _ = strings.Cut(trimmed[1:], "]")
			current, key = strings.TrimSpace(current), ""
			found = found || current == section
		case current == "":
			valid = false
		case line[0] == ' ' || line[0] == '\t':
			if key != "" {
				values[key] = append(values[key], ruleWords(trimmed)...)
			}
		default:
			at := strings.IndexAny(trimmed, "=:")
			if at < 0 {
				valid = false
				return
			}
			key = ""
			if current == section {
				key = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(trimmed[:at])), "_", "-")
				values[key] = append(values[key], ruleWords(trimmed[at+1:])...)
			}
		}
	})
	return values, found, valid
}

// tomlArray reads a TOML array of strings one line at a time.
type tomlArray struct {
	values    []string
	done, bad bool
	// comma is whether a comma or the closing bracket must come next.
	comma bool
}

// feed reads the next line of the array, which starts after the opening
// bracket on its first line. Strings do not span lines in an array of
// rule names, and anything other than strings separated by commas and
// comments, such as a nested array, makes it bad.
func (a *tomlArray) feed(line string) {
	for i := 0; i < len(line) && !a.done && !a.bad; i++ {
		switch c := line[i]; {
		case c == ']':
			a.done = true
		case c == ' ' || c == '\t' || c == '\r':
		case c == ',':
			a.bad = !a.comma
			a.comma = false
		case c == '#':
			return
		case (c == '"' || c == '\'') && !a.comma:
			end := strings.IndexByte(line[i+1:], c)
			if end < 0 {
				a.bad = true
				return
			}
			a.values = append(a.values, line[i+1:i+1+end])
			a.comma = true
			i += end + 1
		default:
			a.bad = true
		}
	}
}

// tomlValues returns the strings of the arrays assigned to the keys present,
// each key written with its table as "table.key", and whether a table
// starting with prefix is present. It is not valid when one of those values
// is not a closed array of strings. Tables are read as headers only, so a
// header inside a multi-line string is taken as one.
func tomlValues(text, prefix string, keys map[string]bool) (values map[string][]string, found, valid bool) {
	values = map[string][]string{}
	table, arrayKey := "", ""
	var array *tomlArray
	valid = true
	scanLines(text, func(line string) {
		if !valid {
			return
		}
		if array != nil {
			array.feed(line)
		} else {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "[") {
				header, _, _ := strings.Cut(trimmed, "#")
				table = strings.Trim(header, "[] \t")
				found = found || prefix != "" && (table == prefix || strings.HasPrefix(table, prefix+"."))
				return
			}
			key, value, ok := strings.Cut(trimmed, "=")
			full := strings.TrimSpace(key)
			if table != "" {
				full = table + "." + full
			}
			if !ok || !keys[full] {
				return
			}
			value = strings.TrimSpace(value)
			if !strings.HasPrefix(value, "[") {
				valid = false
				return
			}
			array, arrayKey = &tomlArray{}, full
			array.feed(value[1:])
		}
		if array.bad {
			valid = false
		} else if array.done {
			values[arrayKey] = append(values[arrayKey], array.values...)
			array = nil
		}
	})
	if array != nil {
		valid = false
	}
	return values, found, valid
}

// eslintJSON returns the rules an ESLint JSON configuration turns on, and
// whether it is valid. ESLint allows comments in it, so they are removed
// first.
func eslintJSON(text string) ([]string, bool) {
	var config struct {
		Rules map[string]json.RawMessage `json:"rules"`
	}
	if json.Unmarshal([]byte(withoutJSONComments(text)), &config) != nil {
		return nil, false
	}
	var rules []string
	for name, value := range config.Rules {
		var options []json.RawMessage
		if json.Unmarshal(value, &options) == nil {
			if len(options) == 0 {
				continue
			}
			value = options[0]
		}
		var level string
		var number float64
		if json.Unmarshal(value, &level) == nil && eslintOn(level) || json.Unmarshal(value, &number) == nil && (number == 1 || number == 2) {
			rules = append(rules, name)
		}
	}
	return rules, true
}

// eslintYAML returns the rules an ESLint YAML configuration turns on, and
// whether it is valid: empty, or a mapping.
func eslintYAML(text string) ([]string, bool) {
	root := parseYAML(text)
	if root == nil {
		return nil, true
	}
	if root.kind != yamlMapping {
		return nil, false
	}
	rules := root.get("rules")
	if rules == nil || rules.kind != yamlMapping {
		return nil, true
	}
	var out []string
	for i, name := range rules.keys {
		level := rules.items[i]
		if options := level.seq(); len(options) > 0 {
			level = options[0]
		}
		if s := level.str(); s == "1" || s == "2" || eslintOn(s) {
			out = append(out, name)
		}
	}
	return out, true
}

func eslintOn(level string) bool { return level == "warn" || level == "error" }

// withoutJSONComments replaces the // and /* */ comments of JSON text,
// outside strings, with spaces. Text with an unclosed block comment is
// returned as it is.
func withoutJSONComments(text string) string {
	out := []byte(text)
	inString := false
	for i := 0; i < len(out); i++ {
		switch {
		case inString:
			if out[i] == '\\' {
				i++
			} else if out[i] == '"' {
				inString = false
			}
		case out[i] == '"':
			inString = true
		case out[i] == '/' && i+1 < len(out) && out[i+1] == '/':
			for ; i < len(out) && out[i] != '\n'; i++ {
				out[i] = ' '
			}
		case out[i] == '/' && i+1 < len(out) && out[i+1] == '*':
			end := strings.Index(text[i+2:], "*/")
			if end < 0 {
				return text
			}
			for stop := i + end + 4; i < stop; i++ {
				out[i] = ' '
			}
			i--
		}
	}
	return string(out)
}
