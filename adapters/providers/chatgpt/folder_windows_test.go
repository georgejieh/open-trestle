//go:build windows

package chatgpt

import (
	"path/filepath"
	"testing"

	"github.com/georgejieh/open-trestle/internal/ownersonly/ownersonlytest"
)

// testFolder returns a credential folder path under an owner-only parent.
func testFolder(t *testing.T) string {
	t.Helper()
	parent := ownersonlytest.TempDir(t)
	// Files created in the parent without a descriptor of their own would
	// inherit read access for Users.
	ownersonlytest.Grant(t, parent, ownersonlytest.Users+":(OI)(CI)(RX)")
	return filepath.Join(parent, "chatgpt")
}

func requireOwnerOnly(t *testing.T, path string) {
	t.Helper()
	ownersonlytest.RequireOwnerOnly(t, path)
}
