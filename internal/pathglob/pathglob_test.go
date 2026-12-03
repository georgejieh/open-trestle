package pathglob

import (
	"errors"
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	for _, test := range []struct {
		pattern, path string
		want          bool
	}{
		{"**/.env", ".env", true},
		{"**/.env", "deploy/prod/.env", true},
		{"**/.env.*", "deploy/.env.local", true},
		{"**/*.pem", "certs/server.pem", true},
		{"web/**", "web/src/app.ts", true},
		{"web/**", "web", true},
		{"web/**", "website/x", false},
		{"src/*.go", "src/a/b.go", false},
		{"src/**/b.go", "src/b.go", true},
		{"src/**/b.go", "src/x/y/b.go", true},
		{"docs/generated/**", "docs/guide.md", false},
	} {
		if err := Valid(test.pattern); err != nil {
			t.Fatalf("Valid(%q) = %v", test.pattern, err)
		}
		if got := Match(test.pattern, test.path); got != test.want {
			t.Fatalf("Match(%q, %q) = %t", test.pattern, test.path, got)
		}
	}
}

func TestValidRefuses(t *testing.T) {
	for _, pattern := range []string{
		"",
		"/abs",
		"a\\b",
		"a//b",
		"a/",
		"**/**/secret",
		"src/**/**",
		"**/src/**/secret",
		"a**/b",
		"a/[",
		strings.Repeat("a", MaxBytes+1),
	} {
		if !errors.Is(Valid(pattern), ErrInvalid) {
			t.Errorf("Valid(%q) accepted", pattern)
		}
	}
	if err := Valid(strings.Repeat("a", MaxBytes)); err != nil {
		t.Errorf("Valid at the bound = %v", err)
	}
}

// Valid accepts these patterns; ValidStrict refuses them.
func TestValidStrict(t *testing.T) {
	for _, pattern := range []string{"../x", "a/../b", "a/..", "./a", "a/./b", "a\x00b", "a\x1fb", "a\x7fb", "a\xffb"} {
		if err := Valid(pattern); err != nil {
			t.Errorf("Valid(%q) = %v", pattern, err)
		}
		if !errors.Is(ValidStrict(pattern), ErrInvalid) {
			t.Errorf("ValidStrict(%q) accepted", pattern)
		}
	}
	for _, pattern := range []string{"docs/generated/**", "**/*.go", "a/..b/c", ".github/**"} {
		if err := ValidStrict(pattern); err != nil {
			t.Errorf("ValidStrict(%q) = %v", pattern, err)
		}
	}
}
