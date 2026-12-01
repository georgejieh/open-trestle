package repoarch

import (
	"path"
	"strings"
)

// pattern is one line of an ignore file or CODEOWNERS file in gitignore
// syntax. The supported subset:
//
//   - "#" starts a comment line and blank lines are skipped; "\#" and "\!"
//     start a pattern with that character;
//   - trailing spaces are dropped unless the last one follows a backslash;
//   - "!" negates (ignore file only);
//   - a trailing "/" matches directories only;
//   - a "/" at the start or in the middle anchors the pattern to the root;
//     without one the pattern matches a name at any depth;
//   - "*" and "?" match within one path segment, "[a-z]" and "[!a-z]"
//     match one character of a class, and "\" escapes the next character;
//   - "**" as a whole segment matches any number of segments, and at the
//     end one or more.
//
// A pattern with more than maxPatternSegments segments, more than two "**"
// segments or a malformed class is not supported and is skipped.
type pattern struct {
	segments []string
	anchored bool
	dirOnly  bool
	negate   bool
}

const maxPatternSegments = 64

// parsePattern reads the pattern of a line whose comments and spaces are
// already removed. It reports false for a pattern it does not support.
func parsePattern(text string) (pattern, bool) {
	var p pattern
	switch {
	case strings.HasPrefix(text, "!"):
		p.negate, text = true, text[1:]
	case strings.HasPrefix(text, `\!`), strings.HasPrefix(text, `\#`):
		text = text[1:]
	}
	if strings.HasSuffix(text, "/") {
		p.dirOnly, text = true, strings.TrimSuffix(text, "/")
	}
	if strings.Contains(text, "/") {
		p.anchored, text = true, strings.TrimPrefix(text, "/")
	}
	if text == "" {
		return p, false
	}
	p.segments = strings.Split(text, "/")
	recursive := 0
	for i, s := range p.segments {
		if s == "**" {
			recursive++
			continue
		}
		s = classNegation(s)
		if _, err := path.Match(s, ""); s == "" || err != nil {
			return p, false
		}
		p.segments[i] = s
	}
	return p, len(p.segments) <= maxPatternSegments && recursive <= 2
}

// classNegation rewrites a class opened with "[!" as "[^", the form
// path.Match reads.
func classNegation(s string) string {
	if !strings.Contains(s, "[!") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		b.WriteByte(s[i])
		switch {
		case s[i] == '\\' && i+1 < len(s):
			i++
			b.WriteByte(s[i])
		case s[i] == '[' && i+1 < len(s) && s[i+1] == '!':
			b.WriteByte('^')
			i++
		}
	}
	return b.String()
}

// patternLine strips a line's carriage return and trailing spaces, keeping
// a last space that a backslash escapes. It returns "" for a blank line or
// a comment.
func patternLine(line string) string {
	line = strings.TrimSuffix(line, "\r")
	trimmed := strings.TrimRight(line, " ")
	if len(trimmed) < len(line) && strings.HasSuffix(trimmed, `\`) {
		trimmed += " "
	}
	if strings.HasPrefix(trimmed, "#") {
		return ""
	}
	return trimmed
}

// match reports whether the pattern matches a path, given as its segments,
// that is a directory when dir is set.
func (p pattern) match(segments []string, dir bool) bool {
	if p.dirOnly && !dir || len(segments) == 0 {
		return false
	}
	if !p.anchored {
		ok, _ := path.Match(p.segments[0], segments[len(segments)-1])
		return ok
	}
	return matchSegments(p.segments, segments)
}

func matchSegments(pattern, segments []string) bool {
	for len(pattern) > 0 {
		if pattern[0] == "**" {
			rest := pattern[1:]
			if len(rest) == 0 {
				return len(segments) > 0
			}
			for i := 0; i <= len(segments); i++ {
				if matchSegments(rest, segments[i:]) {
					return true
				}
			}
			return false
		}
		if len(segments) == 0 {
			return false
		}
		if ok, _ := path.Match(pattern[0], segments[0]); !ok {
			return false
		}
		pattern, segments = pattern[1:], segments[1:]
	}
	return len(segments) == 0
}
