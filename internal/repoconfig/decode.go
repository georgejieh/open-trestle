package repoconfig

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/georgejieh/open-trestle/internal/pathglob"
	"github.com/georgejieh/open-trestle/internal/yamlsubset"
)

type node = yamlsubset.Node

var namePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func refuse(line int, format string, args ...any) error {
	return &Error{Line: line, Reason: fmt.Sprintf(format, args...)}
}

// Parse decodes a config file of at most MaxBytes and applies defaults.
func Parse(data []byte) (Config, error) {
	root, err := yamlsubset.Parse(data, MaxBytes)
	if err != nil {
		var refusal *yamlsubset.Error
		if errors.As(err, &refusal) {
			return Config{}, &Error{Line: refusal.Line, Reason: refusal.Reason}
		}
		return Config{}, err
	}
	if root.Kind == yamlsubset.Null {
		return Config{}, refuse(0, "version is missing")
	}
	if root.Kind != yamlsubset.Mapping {
		return Config{}, refuse(root.Line, "the file must be a mapping of settings")
	}
	if err := checkVersion(root); err != nil {
		return Config{}, err
	}
	c := Default()
	for _, entry := range root.Pairs {
		var err error
		switch entry.Key {
		case "version":
		case "review":
			err = decodeReview(entry.Value, &c.Review)
		case "paths":
			err = decodePaths(entry.Value, &c.Paths)
		case "instructions":
			c.Instructions, err = decodeInstructions(entry.Value)
		case "checks":
			c.Checks, err = decodeChecks(entry.Value)
		case "intent":
			err = decodeIntent(entry.Value, &c.Intent)
		default:
			err = unknown(entry)
		}
		if err != nil {
			return Config{}, err
		}
	}
	return c, nil
}

func checkVersion(root *node) error {
	for _, entry := range root.Pairs {
		if entry.Key != "version" {
			continue
		}
		n := entry.Value
		if n.Kind != yamlsubset.Scalar || n.Quoted || !isInteger(n.Value) {
			return refuse(entry.Line, "version must be an integer")
		}
		// Atoi clamps a value out of range, which keeps its sign.
		version, _ := strconv.Atoi(n.Value)
		switch {
		case version > 1:
			return refuse(entry.Line, "this config needs a newer Open Trestle")
		case version < 1:
			return refuse(entry.Line, "version must be 1")
		}
		return nil
	}
	return refuse(0, "version is missing")
}

func isInteger(value string) bool {
	digits := strings.TrimPrefix(value, "-")
	if digits == "" {
		return false
	}
	for index := 0; index < len(digits); index++ {
		if digits[index] < '0' || digits[index] > '9' {
			return false
		}
	}
	return true
}

func decodeReview(n *node, review *Review) error {
	entries, err := pairs(n, "review")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Key != "strictness" {
			return unknown(entry)
		}
		value, err := oneOf(entry.Value, entry.Key, string(StrictnessSerious), string(StrictnessStandard), string(StrictnessAll))
		if err != nil {
			return err
		}
		review.Strictness = Strictness(value)
	}
	return nil
}

func decodePaths(n *node, paths *Paths) error {
	entries, err := pairs(n, "paths")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Key != "exclude" {
			return unknown(entry)
		}
		if paths.Exclude, err = globs(entry.Value, entry.Key, 0, MaxExclude); err != nil {
			return err
		}
		for index, glob := range paths.Exclude {
			if covered := coveredProtected(glob); covered != "" {
				return refuse(entry.Value.Items[index].Line, "exclude glob %q covers %s, which reviews always read; narrow the glob to the files to leave out", glob, covered)
			}
		}
	}
	return nil
}

func decodeIntent(n *node, intent *Intent) error {
	entries, err := pairs(n, "intent")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Key != "linked_issues" {
			return unknown(entry)
		}
		value, err := oneOf(entry.Value, entry.Key, string(LinkedIssuesAuto), string(LinkedIssuesOff))
		if err != nil {
			return err
		}
		intent.LinkedIssues = LinkedIssues(value)
	}
	return nil
}

func decodeInstructions(n *node) ([]Instruction, error) {
	list, err := items(n, "instructions", maxInstructions)
	if err != nil {
		return nil, err
	}
	var instructions []Instruction
	for _, item := range list {
		if item.Kind != yamlsubset.Mapping {
			return nil, refuse(item.Line, "an instruction must be a mapping with paths and text")
		}
		instruction := Instruction{Line: item.Line}
		for _, entry := range item.Pairs {
			var err error
			switch entry.Key {
			case "paths":
				instruction.Paths, err = globs(entry.Value, entry.Key, 1, maxGlobs)
			case "text":
				instruction.Text, err = text(entry.Value, entry.Key, maxInstructionBytes)
			default:
				err = unknown(entry)
			}
			if err != nil {
				return nil, err
			}
		}
		switch {
		case instruction.Paths == nil:
			return nil, refuse(item.Line, "the instruction needs paths")
		case instruction.Text == "":
			return nil, refuse(item.Line, "the instruction needs text")
		}
		instructions = append(instructions, instruction)
	}
	return instructions, nil
}

func decodeChecks(n *node) ([]Check, error) {
	list, err := items(n, "checks", maxChecks)
	if err != nil {
		return nil, err
	}
	var checks []Check
	names := map[string]bool{}
	for _, item := range list {
		if item.Kind != yamlsubset.Mapping {
			return nil, refuse(item.Line, "a check must be a mapping with name, paths, mode and text")
		}
		check := Check{Line: item.Line}
		for _, entry := range item.Pairs {
			var err error
			switch entry.Key {
			case "name":
				check.Name, err = name(entry.Value)
				if err == nil && names[check.Name] {
					err = refuse(entry.Line, "duplicate check name %q", check.Name)
				}
				names[check.Name] = true
			case "paths":
				check.Paths, err = globs(entry.Value, entry.Key, 1, maxGlobs)
			case "mode":
				var mode string
				mode, err = oneOf(entry.Value, entry.Key, string(ModeError), string(ModeWarning))
				check.Mode = Mode(mode)
			case "text":
				check.Text, err = text(entry.Value, entry.Key, maxCheckBytes)
			default:
				err = unknown(entry)
			}
			if err != nil {
				return nil, err
			}
		}
		switch {
		case check.Name == "":
			return nil, refuse(item.Line, "the check needs a name")
		case check.Paths == nil:
			return nil, refuse(item.Line, "the check needs paths")
		case check.Mode == "":
			return nil, refuse(item.Line, "the check needs a mode")
		case check.Text == "":
			return nil, refuse(item.Line, "the check needs text")
		}
		checks = append(checks, check)
	}
	return checks, nil
}

func unknown(entry yamlsubset.Pair) error {
	return refuse(entry.Line, "unknown key %q", entry.Key)
}

// pairs returns the entries of a mapping; a key without a value has none.
func pairs(n *node, key string) ([]yamlsubset.Pair, error) {
	switch n.Kind {
	case yamlsubset.Null:
		return nil, nil
	case yamlsubset.Mapping:
		return n.Pairs, nil
	}
	return nil, refuse(n.Line, "%s must be a mapping", key)
}

// items returns a list's items and refuses more than most; a key without a
// value has none.
func items(n *node, key string, most int) ([]*node, error) {
	switch n.Kind {
	case yamlsubset.Null:
		return nil, nil
	case yamlsubset.Sequence:
		if len(n.Items) > most {
			return nil, refuse(n.Items[most].Line, "%s has more than %d items", key, most)
		}
		return n.Items, nil
	}
	return nil, refuse(n.Line, "%s must be a list", key)
}

func scalar(n *node, key string) (string, error) {
	switch n.Kind {
	case yamlsubset.Scalar:
		return n.Value, nil
	case yamlsubset.Null:
		return "", refuse(n.Line, "%s needs a value", key)
	}
	return "", refuse(n.Line, "%s must be a single value", key)
}

func oneOf(n *node, key string, allowed ...string) (string, error) {
	value, err := scalar(n, key)
	if err != nil {
		return "", err
	}
	for _, candidate := range allowed {
		if value == candidate {
			return value, nil
		}
	}
	return "", refuse(n.Line, "%s must be one of: %s", key, strings.Join(allowed, ", "))
}

func globs(n *node, key string, least, most int) ([]string, error) {
	list, err := items(n, key, most)
	if err != nil {
		return nil, err
	}
	if len(list) < least {
		return nil, refuse(n.Line, "%s needs at least %d glob", key, least)
	}
	var out []string
	for _, item := range list {
		glob, err := scalar(item, key)
		if err != nil {
			return nil, err
		}
		if pathglob.ValidStrict(glob) != nil {
			return nil, refuse(item.Line, "invalid glob %q", glob)
		}
		out = append(out, glob)
	}
	return out, nil
}

func name(n *node) (string, error) {
	value, err := scalar(n, "name")
	switch {
	case err != nil:
		return "", err
	case len(value) > maxNameBytes:
		return "", refuse(n.Line, "name is over %d bytes", maxNameBytes)
	case !namePattern.MatchString(value):
		return "", refuse(n.Line, "name must be lowercase letters and digits in words joined by '-'")
	}
	return value, nil
}

// text returns a text field without its final newline: 1 to most bytes of
// UTF-8 whose only control characters are newline and tab.
func text(n *node, key string, most int) (string, error) {
	value, err := scalar(n, key)
	if err != nil {
		return "", err
	}
	value = strings.TrimSuffix(value, "\n")
	switch {
	case strings.TrimSpace(value) == "":
		return "", refuse(n.Line, "%s is empty", key)
	case len(value) > most:
		return "", refuse(n.Line, "%s is over %d bytes", key, most)
	case !isText(value):
		return "", refuse(n.Line, "%s has control characters other than newline and tab", key)
	}
	return value, nil
}

// isText follows the reviewer note rule in internal/review.
func isText(value string) bool {
	if !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if character != '\n' && character != '\t' && unicode.IsControl(character) {
			return false
		}
	}
	return true
}
