//go:build windows

package diagnostics

import (
	"testing"

	"github.com/georgejieh/open-trestle/internal/ownersonly/ownersonlytest"
)

// privateTempDir returns a new owner-only directory.
func privateTempDir(t *testing.T) string { return ownersonlytest.TempDir(t) }

// exposeToOthers lets the Users group read and list path.
func exposeToOthers(t *testing.T, path string) {
	t.Helper()
	ownersonlytest.Grant(t, path, ownersonlytest.Users+":(RX)")
}

// requirePrivateFile fails the test unless only this account, SYSTEM and
// Administrators can access path.
func requirePrivateFile(t *testing.T, path string) {
	t.Helper()
	ownersonlytest.RequireOwnerOnly(t, path)
}
