package text

import "strings"

// Clean trims spaces from s.
func Clean(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "guest"
	}
	return s
}
