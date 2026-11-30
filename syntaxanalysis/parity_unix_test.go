//go:build unix

package syntaxanalysis_test

import "testing"

// indexDir returns a new directory for a repository index.
func indexDir(t *testing.T) string { return t.TempDir() }
