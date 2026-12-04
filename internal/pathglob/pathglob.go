// Package pathglob matches repository paths against slash-separated globs
// whose segments use path.Match syntax, where a "**" segment matches zero or
// more whole path segments.
package pathglob

import (
	"errors"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxBytes bounds the length of a glob.
const MaxBytes = 256

// ErrInvalid identifies a malformed glob.
var ErrInvalid = errors.New("invalid path glob")

// Valid checks that a glob is relative, at most MaxBytes long, has no
// backslash and no empty segment, and that its segments use path.Match
// syntax with at most one "**" segment.
func Valid(pattern string) error {
	if pattern == "" || len(pattern) > MaxBytes || strings.HasPrefix(pattern, "/") || strings.Contains(pattern, "\\") {
		return ErrInvalid
	}
	recursive := 0
	for _, segment := range strings.Split(pattern, "/") {
		if segment == "" {
			return ErrInvalid
		}
		if segment == "**" {
			recursive++
			if recursive > 1 {
				return ErrInvalid
			}
			continue
		}
		if strings.Contains(segment, "**") {
			return ErrInvalid
		}
		if _, err := path.Match(segment, ""); err != nil {
			return ErrInvalid
		}
	}
	return nil
}

// ValidStrict is Valid that also refuses invalid UTF-8, control characters
// and "." or ".." segments.
func ValidStrict(pattern string) error {
	if err := Valid(pattern); err != nil {
		return err
	}
	if !utf8.ValidString(pattern) {
		return ErrInvalid
	}
	for _, character := range pattern {
		if unicode.IsControl(character) {
			return ErrInvalid
		}
	}
	for _, segment := range strings.Split(pattern, "/") {
		if segment == "." || segment == ".." {
			return ErrInvalid
		}
	}
	return nil
}

// Match matches a valid glob against a repository path.
func Match(pattern, filePath string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(filePath, "/"))
}

func matchSegments(pattern, segments []string) bool {
	for len(pattern) > 0 {
		if pattern[0] == "**" {
			rest := pattern[1:]
			for index := 0; index <= len(segments); index++ {
				if matchSegments(rest, segments[index:]) {
					return true
				}
			}
			return false
		}
		if len(segments) == 0 {
			return false
		}
		matched, err := path.Match(pattern[0], segments[0])
		if err != nil || !matched {
			return false
		}
		pattern, segments = pattern[1:], segments[1:]
	}
	return len(segments) == 0
}
