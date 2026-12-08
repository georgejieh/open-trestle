//go:build windows

package syntaxanalysis_test

import (
	"testing"

	"github.com/georgejieh/da-yu/internal/ownersonly/ownersonlytest"
)

// indexDir returns a new owner-only directory for a repository index.
func indexDir(t *testing.T) string { return ownersonlytest.TempDir(t) }
