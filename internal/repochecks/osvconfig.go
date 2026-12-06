package repochecks

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The dependency advisory check honours the ignore entries of the
// osv-scanner.toml beside each lock file, read from the base tree only, so a
// change cannot hide the advisories it brings in. osv-scanner itself runs
// with an empty configuration; the check applies the entries to its report.

// advisoryConfigName is the file osv-scanner reads beside each scanned file.
const advisoryConfigName = "osv-scanner.toml"

const (
	maxOSVConfigBytes   = 64 << 10
	maxOSVConfigEntries = 256
	maxOSVConfigString  = 1024
)

// osvConfig is what the check honours from one osv-scanner.toml.
type osvConfig struct {
	ignored   []osvIgnore
	overrides []osvOverride
}

// osvIgnore is an [[IgnoredVulns]] entry. until is effectiveUntil, or the
// older ignoreUntil when effectiveUntil is not set; zero never expires.
type osvIgnore struct {
	id     string
	until  time.Time
	reason string
}

// osvOverride is a [[PackageOverrides]] entry: ignore ignores the package,
// ignoreVulns its vulnerabilities. until is effectiveUntil; zero never
// expires.
type osvOverride struct {
	name, version, ecosystem string
	ignore, ignoreVulns      bool
	until                    time.Time
	reason                   string
}

// matches reports whether the entry applies to a package: every field it
// sets equals the package's, and the ecosystem may also equal the part
// before a ":".
func (o osvOverride) matches(advisory Advisory) bool {
	base, _, _ := strings.Cut(advisory.Ecosystem, ":")
	return (o.name == "" || o.name == advisory.Package) && (o.version == "" || o.version == advisory.Version) &&
		(o.ecosystem == "" || o.ecosystem == advisory.Ecosystem || o.ecosystem == base)
}

// inEffect reports whether an entry that expires at until applies at now:
// never expiring, or expiring strictly after now.
func inEffect(until, now time.Time) bool {
	return until.IsZero() || until.After(now)
}

// ignores returns the entry that ignores advisory at now, as osv-scanner
// looks it up: for each action, ignoring the package and ignoring its
// vulnerabilities, the first override that matches the package and turns
// that action on; then for each of the advisory's IDs and aliases the first
// [[IgnoredVulns]] entry with that ID. An expired first match ignores
// nothing for its action or ID.
func (c osvConfig) ignores(advisory Advisory, now time.Time) (time.Time, string, bool) {
	for _, vulnerabilities := range []bool{false, true} {
		index := slices.IndexFunc(c.overrides, func(o osvOverride) bool {
			return o.matches(advisory) && (vulnerabilities && o.ignoreVulns || !vulnerabilities && o.ignore)
		})
		if index >= 0 && inEffect(c.overrides[index].until, now) {
			return c.overrides[index].until, c.overrides[index].reason, true
		}
	}
	for _, alias := range advisory.Aliases {
		index := slices.IndexFunc(c.ignored, func(entry osvIgnore) bool { return entry.id == alias })
		if index >= 0 && inEffect(c.ignored[index].until, now) {
			return c.ignored[index].until, c.ignored[index].reason, true
		}
	}
	return time.Time{}, "", false
}

// advisoryConfigFile is the osv-scanner.toml of one lock file folder: its
// path, whether the change edits it, and what the base version ignores, or
// why that version is not used.
type advisoryConfigFile struct {
	path    string
	edited  bool
	config  osvConfig
	problem string
}

// advisoryConfigs reads the osv-scanner.toml of each folder of files from
// the base tree, keyed by folder.
func advisoryConfigs(files []string, scope Scope, base string) map[string]advisoryConfigFile {
	configs := map[string]advisoryConfigFile{}
	for _, file := range files {
		folder := path.Dir(file)
		if _, ok := configs[folder]; ok {
			continue
		}
		name := path.Join(folder, advisoryConfigName)
		config, problem := readOSVConfig(base, name)
		configs[folder] = advisoryConfigFile{path: name, edited: slices.Contains(scope.Changed, name), config: config, problem: problem}
	}
	return configs
}

// readOSVConfig reads name from the tree at root. A missing file ignores
// nothing; a file reached through a link, or that cannot be read or parsed,
// ignores nothing and the problem says why.
func readOSVConfig(root, name string) (osvConfig, string) {
	file := filepath.Join(root, filepath.FromSlash(name))
	if _, err := os.Lstat(file); errors.Is(err, os.ErrNotExist) {
		return osvConfig{}, ""
	}
	resolvedRoot, rootErr := filepath.EvalSymlinks(root)
	resolved, err := filepath.EvalSymlinks(file)
	switch {
	case rootErr != nil || err != nil:
		return osvConfig{}, "it cannot be read"
	case resolved != filepath.Join(resolvedRoot, filepath.FromSlash(name)):
		return osvConfig{}, "it or a folder above it is a link"
	}
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
		return osvConfig{}, "it is not a file"
	}
	data, err := readBounded(file, maxOSVConfigBytes)
	if err != nil {
		return osvConfig{}, "it cannot be read"
	}
	config, err := parseOSVConfig(data)
	if err != nil {
		return osvConfig{}, err.Error()
	}
	return config, ""
}

// tomlValue is a value the reader understands: a string, a boolean, a date
// or date-time, or a one-line array of strings.
type tomlValue struct {
	kind    byte // 's', 'b', 't' or 'a'
	text    string
	boolean bool
	time    time.Time
}

var tomlKey = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)?$`)

// parseOSVConfig reads the subset of TOML osv-scanner configurations use:
// comments, top-level keys, [[table]] headers and key = value lines with
// bare or dotted keys, whose values are one-line strings, booleans, dates or
// one-line arrays of strings. It refuses everything else, a file larger than
// maxOSVConfigBytes or with more than maxOSVConfigEntries tables, text that
// is not UTF-8 or holds control characters, and entries it honours whose
// fields are missing, of the wrong type or not plain text.
func parseOSVConfig(data []byte) (osvConfig, error) {
	if len(data) > maxOSVConfigBytes {
		return osvConfig{}, fmt.Errorf("it is larger than %d KiB", maxOSVConfigBytes>>10)
	}
	if !utf8.Valid(data) {
		return osvConfig{}, errors.New("it is not UTF-8")
	}
	var config osvConfig
	table, entries := "", 0
	values := map[string]tomlValue{}
	for index, line := range strings.Split(string(data), "\n") {
		number := index + 1
		line = strings.TrimSuffix(line, "\r")
		if strings.ContainsFunc(line, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }) {
			return osvConfig{}, fmt.Errorf("line %d holds a control character", number)
		}
		text := strings.TrimSpace(line)
		switch {
		case text == "" || text[0] == '#':
		case strings.HasPrefix(text, "[["):
			name, rest, ok := strings.Cut(text[2:], "]]")
			name = strings.TrimSpace(name)
			if !ok || !tomlKey.MatchString(name) || strings.Contains(name, ".") || !tomlEnd(rest) {
				return osvConfig{}, fmt.Errorf("line %d is not a table header this check reads", number)
			}
			if err := config.add(table, values); err != nil {
				return osvConfig{}, fmt.Errorf("the entry before line %d %v", number, err)
			}
			if entries++; entries > maxOSVConfigEntries {
				return osvConfig{}, fmt.Errorf("it has more than %d entries", maxOSVConfigEntries)
			}
			table, values = name, map[string]tomlValue{}
		case text[0] == '[':
			return osvConfig{}, fmt.Errorf("line %d is a table this check does not read", number)
		default:
			key, rest, ok := strings.Cut(text, "=")
			key = strings.TrimSpace(key)
			if !ok || !tomlKey.MatchString(key) {
				return osvConfig{}, fmt.Errorf("line %d is not a key and value this check reads", number)
			}
			value, rest, err := tomlParseValue(strings.TrimSpace(rest))
			if err != nil || !tomlEnd(rest) {
				return osvConfig{}, fmt.Errorf("line %d has a value this check does not read", number)
			}
			if _, ok := values[key]; ok {
				return osvConfig{}, fmt.Errorf("line %d sets a key twice", number)
			}
			values[key] = value
		}
	}
	if err := config.add(table, values); err != nil {
		return osvConfig{}, fmt.Errorf("the last entry %v", err)
	}
	return config, nil
}

// add keeps the entry of table with values when it is one the check reads.
// Keys it does not read are left alone. An override that matches by
// dependency group or by a name pattern is not honoured.
func (c *osvConfig) add(table string, values map[string]tomlValue) error {
	kinds := map[string]map[string]byte{
		"IgnoredVulns":     {"id": 's', "effectiveUntil": 't', "ignoreUntil": 't', "reason": 's'},
		"PackageOverrides": {"name": 's', "version": 's', "ecosystem": 's', "group": 's', "nameIsRegex": 'b', "ignore": 'b', "vulnerability.ignore": 'b', "effectiveUntil": 't', "reason": 's'},
	}[table]
	for key, kind := range kinds {
		if value, ok := values[key]; ok && value.kind != kind {
			return fmt.Errorf("has a %s of the wrong type", key)
		}
	}
	switch table {
	case "IgnoredVulns":
		if !advisoryID.MatchString(values["id"].text) {
			return errors.New("has no id shaped like an advisory ID")
		}
		until := values["effectiveUntil"].time
		if until.IsZero() {
			until = values["ignoreUntil"].time
		}
		c.ignored = append(c.ignored, osvIgnore{id: values["id"].text, until: until, reason: values["reason"].text})
	case "PackageOverrides":
		name, version, ecosystem := values["name"].text, values["version"].text, values["ecosystem"].text
		for _, text := range []string{name, version, ecosystem} {
			if text != "" && !advisoryText(text) {
				return errors.New("has a name, version or ecosystem that is not plain text")
			}
		}
		if values["group"].text != "" || values["nameIsRegex"].boolean {
			return nil
		}
		c.overrides = append(c.overrides, osvOverride{name: name, version: version, ecosystem: ecosystem, ignore: values["ignore"].boolean,
			ignoreVulns: values["vulnerability.ignore"].boolean, until: values["effectiveUntil"].time, reason: values["reason"].text})
	}
	return nil
}

// tomlEnd reports whether rest after a value or header is empty or a
// comment.
func tomlEnd(rest string) bool {
	rest = strings.TrimSpace(rest)
	return rest == "" || rest[0] == '#'
}

var tomlDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}([T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})?)?`)

// tomlParseValue reads the value at the start of text and returns the rest
// of the line.
func tomlParseValue(text string) (tomlValue, string, error) {
	switch {
	case strings.HasPrefix(text, `"""`) || strings.HasPrefix(text, "'''"):
		return tomlValue{}, "", errors.New("multi-line string")
	case strings.HasPrefix(text, `"`) || strings.HasPrefix(text, "'"):
		value, rest, err := tomlParseString(text)
		return tomlValue{kind: 's', text: value}, rest, err
	case strings.HasPrefix(text, "["):
		return tomlParseArray(text[1:])
	}
	for _, word := range []string{"true", "false"} {
		if rest, ok := strings.CutPrefix(text, word); ok && (rest == "" || strings.ContainsRune(" \t#", rune(rest[0]))) {
			return tomlValue{kind: 'b', boolean: word == "true"}, rest, nil
		}
	}
	if date := tomlDate.FindString(text); date != "" {
		if value, err := tomlParseTime(date); err == nil {
			return tomlValue{kind: 't', time: value}, text[len(date):], nil
		}
	}
	return tomlValue{}, "", errors.New("unknown value")
}

// tomlParseTime reads a local date, a local date-time, or a date-time with
// an offset. Local ones are in this machine's time zone.
func tomlParseTime(text string) (time.Time, error) {
	text = strings.Replace(text, " ", "T", 1)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02"} {
		if value, err := time.ParseInLocation(layout, text, time.Local); err == nil {
			return value, nil
		}
	}
	return time.Time{}, errors.New("not a date")
}

// tomlParseString reads a one-line basic or literal string, at most
// maxOSVConfigString bytes.
func tomlParseString(text string) (string, string, error) {
	quote := text[0]
	var value strings.Builder
	for index := 1; index < len(text); index++ {
		character := text[index]
		switch {
		case character == quote:
			if value.Len() > maxOSVConfigString {
				return "", "", errors.New("string too long")
			}
			return value.String(), text[index+1:], nil
		case character == '\\' && quote == '"':
			index++
			if index == len(text) {
				return "", "", errors.New("unfinished escape")
			}
			if simple, ok := map[byte]byte{'b': '\b', 't': '\t', 'n': '\n', 'f': '\f', 'r': '\r', '"': '"', '\\': '\\'}[text[index]]; ok {
				value.WriteByte(simple)
				continue
			}
			width := map[byte]int{'u': 4, 'U': 8}[text[index]]
			if width == 0 || index+width >= len(text) {
				return "", "", errors.New("unknown escape")
			}
			code, err := strconv.ParseUint(text[index+1:index+1+width], 16, 32)
			if err != nil || !utf8.ValidRune(rune(code)) {
				return "", "", errors.New("bad escape")
			}
			value.WriteRune(rune(code))
			index += width
		default:
			value.WriteByte(character)
		}
	}
	return "", "", errors.New("unfinished string")
}

// tomlParseArray reads the rest of a one-line array of strings after its
// "[".
func tomlParseArray(text string) (tomlValue, string, error) {
	for {
		text = strings.TrimSpace(text)
		if rest, ok := strings.CutPrefix(text, "]"); ok {
			return tomlValue{kind: 'a'}, rest, nil
		}
		if text == "" || text[0] != '"' && text[0] != '\'' {
			return tomlValue{}, "", errors.New("not an array of strings")
		}
		_, rest, err := tomlParseString(text)
		if err != nil {
			return tomlValue{}, "", err
		}
		text = strings.TrimSpace(rest)
		if rest, ok := strings.CutPrefix(text, ","); ok {
			text = rest
		} else if !strings.HasPrefix(text, "]") {
			return tomlValue{}, "", errors.New("not an array of strings")
		}
	}
}

// IgnoredAdvisory is an advisory a base osv-scanner.toml ignores: until
// when, zero for always, and the reason the file gives.
type IgnoredAdvisory struct {
	Advisory
	Until  time.Time
	Reason string
}

// AdvisoryConfig is an osv-scanner.toml beside a scanned lock file that the
// change edits, or whose base version could not be used, and why.
type AdvisoryConfig struct {
	File    string
	Edited  bool
	NotUsed string
}

// sideRun is one side's runs and what its last run's output says.
type sideRun struct {
	runs [2]map[string]Outcome
	last *parsed
}

// withAdvisoryConfigs removes from both sides the advisories that the base
// osv-scanner.toml beside their lock file ignores, so they are never
// failures, and records on result those only head has and the files to
// mention.
func withAdvisoryConfigs(result *Result, check Check, scope Scope, base string, sides [2]sideRun) {
	files := make([]string, 0, len(check.Packages))
	for _, file := range check.Packages {
		files = append(files, path.Join(check.Dir, file))
	}
	configs := advisoryConfigs(files, scope, base)
	now := time.Now()
	var ignored [2]map[string]IgnoredAdvisory
	for index, side := range sides {
		ignored[index] = map[string]IgnoredAdvisory{}
		for id, advisory := range side.last.advisories {
			if until, reason, ok := configs[path.Dir(advisory.File)].config.ignores(advisory, now); ok {
				delete(side.runs[0], id)
				delete(side.runs[1], id)
				ignored[index][id] = IgnoredAdvisory{Advisory: advisory, Until: until, Reason: reason}
			}
		}
	}
	for id, advisory := range ignored[1] {
		if _, ok := ignored[0][id]; !ok {
			result.IgnoredAdvisories = append(result.IgnoredAdvisories, advisory)
		}
	}
	slices.SortFunc(result.IgnoredAdvisories, func(a, b IgnoredAdvisory) int { return strings.Compare(a.id(), b.id()) })
	for _, config := range configs {
		if config.edited || config.problem != "" {
			result.AdvisoryConfigs = append(result.AdvisoryConfigs, AdvisoryConfig{File: config.path, Edited: config.edited, NotUsed: config.problem})
		}
	}
	slices.SortFunc(result.AdvisoryConfigs, func(a, b AdvisoryConfig) int { return strings.Compare(a.File, b.File) })
}
