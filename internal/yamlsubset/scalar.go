package yamlsubset

import (
	"fmt"
	"strings"
)

const unclosedFlow = "a flow sequence must end on its line"

func isKeyByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// splitKey splits a "key: rest" or "key:" line. ok is false when text is not
// a key line; reason is set when text is a key form the subset refuses.
func splitKey(text string) (key, rest string, ok bool, reason string) {
	i := 0
	for i < len(text) && isKeyByte(text[i]) {
		i++
	}
	if i > 0 && i < len(text) && text[i] == ':' {
		if i+1 < len(text) && text[i+1] != ' ' {
			return "", "", false, "a space must follow ':' after a key"
		}
		return text[:i], strings.TrimLeft(text[i+1:], " "), true, ""
	}
	if text == "" || text[0] == '[' {
		return "", "", false, ""
	}
	if strings.HasPrefix(text, "<<") && strings.HasPrefix(strings.TrimLeft(text[2:], " "), ":") {
		return "", "", false, "merge keys are not supported"
	}
	if text[0] == '"' || text[0] == '\'' {
		if _, after, r := quoted(text); r == "" && strings.HasPrefix(strings.TrimLeft(after, " "), ":") {
			return "", "", false, "keys must be plain: letters, digits, '_' and '-'"
		}
		return "", "", false, ""
	}
	plain := stripComment(text)
	if strings.Contains(plain, ": ") || strings.HasSuffix(plain, ":") {
		if r := startReason(text); r != "" {
			return "", "", false, r
		}
		return "", "", false, "keys must be plain: letters, digits, '_' and '-'"
	}
	return "", "", false, ""
}

// startReason explains why a node cannot start with the first byte of text,
// or returns "".
func startReason(text string) string {
	if text == "" {
		return ""
	}
	switch text[0] {
	case '&':
		return "anchors are not supported"
	case '*':
		return "aliases are not supported"
	case '!':
		return "tags are not supported"
	case '{':
		return "flow mappings are not supported"
	case '>':
		return "folded scalars are not supported"
	case '?':
		if text == "?" || text[1] == ' ' || text[1] == '\t' {
			return "complex keys are not supported"
		}
	case '%', '@', '`', ',', ']', '}':
		return fmt.Sprintf("a value cannot start with %q", text[0])
	}
	return ""
}

// plainReason explains why the subset refuses a plain scalar, or returns "".
func plainReason(value string) string {
	if reason := startReason(value); reason != "" {
		return reason
	}
	switch {
	case isItem(value):
		return "a list cannot start on the line of a key"
	case strings.Contains(value, ": ") || strings.Contains(value, ":\t") || strings.HasSuffix(value, ":"):
		return "a mapping cannot start inside a value"
	}
	return ""
}

// stripComment cuts a comment: a '#' at the start or after a space or tab.
func stripComment(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t') {
			return strings.TrimRight(s[:i], " \t")
		}
	}
	return s
}

// onlyComment reports whether s is empty or white space and a comment.
func onlyComment(s string) bool {
	t := strings.TrimLeft(s, " \t")
	return t == "" || t[0] == '#' && len(t) < len(s)
}

// quoted reads the quoted scalar at the start of s. It returns the value, the
// text after the closing quote, and a reason when the subset refuses it.
func quoted(s string) (value, after, reason string) {
	quote := s[0]
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'' && quote == '\'' && i+1 < len(s) && s[i+1] == '\'':
			b.WriteByte('\'')
			i++
		case c == quote:
			return b.String(), s[i+1:], ""
		case c == '\\' && quote == '"':
			if i+1 == len(s) {
				return "", "", "a quoted scalar must end on its line"
			}
			switch s[i+1] {
			case '\\', '"':
				b.WriteByte(s[i+1])
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				return "", "", fmt.Sprintf("unsupported escape %q", s[i:i+2])
			}
			i++
		default:
			b.WriteByte(c)
		}
	}
	return "", "", "a quoted scalar must end on its line"
}

// flow parses a one-line flow sequence of scalars at the start of s.
func flow(s string, num, depth int) (*Node, error) {
	if depth > MaxDepth {
		return nil, refuse(num, deepReason)
	}
	n := &Node{Kind: Sequence, Line: num}
	i := 1
	for {
		i = skipSpaces(s, i)
		if i < len(s) && s[i] == ']' && len(n.Items) == 0 {
			i++
			break
		}
		item, next, reason := flowItem(s, i, num)
		if reason != "" {
			return nil, refuse(num, reason)
		}
		n.Items = append(n.Items, item)
		i = skipSpaces(s, next)
		if i == len(s) {
			return nil, refuse(num, unclosedFlow)
		}
		if s[i] == ']' {
			i++
			break
		}
		if s[i] != ',' {
			return nil, refuse(num, "expected ',' or ']' in a flow sequence")
		}
		i++
	}
	if !onlyComment(s[i:]) {
		return nil, refuse(num, "unexpected text after a flow sequence")
	}
	return n, nil
}

// flowItem reads the scalar at s[i:] and returns it with the index after it.
func flowItem(s string, i, num int) (*Node, int, string) {
	if i == len(s) {
		return nil, i, unclosedFlow
	}
	switch s[i] {
	case '"', '\'':
		value, after, reason := quoted(s[i:])
		if reason != "" {
			return nil, i, reason
		}
		return &Node{Kind: Scalar, Line: num, Value: value, Quoted: true}, len(s) - len(after), ""
	case '[':
		return nil, i, "nested flow sequences are not supported"
	}
	j := i
	for j < len(s) && s[j] != ',' && s[j] != ']' {
		if s[j] == '#' && (s[j-1] == ' ' || s[j-1] == '\t') {
			return nil, i, unclosedFlow
		}
		j++
	}
	value := strings.TrimRight(s[i:j], " \t")
	if value == "" {
		return nil, i, "an empty item in a flow sequence"
	}
	if reason := plainReason(value); reason != "" {
		return nil, i, reason
	}
	if strings.ContainsAny(value, "[{}") {
		return nil, i, "flow sequence items must be scalars"
	}
	return &Node{Kind: Scalar, Line: num, Value: value}, j, ""
}

func skipSpaces(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}
