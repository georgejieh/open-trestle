//go:build windows

package webhook

import (
	"testing"

	"github.com/georgejieh/open-trestle/internal/ownersonly/ownersonlytest"
)

// linkToDirectory makes link a junction to the directory target.
func linkToDirectory(t *testing.T, link, target string) {
	t.Helper()
	ownersonlytest.Junction(t, link, target)
}

// requirePrivateDirectory fails the test unless only this account, SYSTEM and
// Administrators can access path.
func requirePrivateDirectory(t *testing.T, path string) {
	t.Helper()
	ownersonlytest.RequireOwnerOnly(t, path)
}

// requireUnshared fails the test unless only this account, SYSTEM and
// Administrators can access path.
func requireUnshared(t *testing.T, path string) {
	t.Helper()
	ownersonlytest.RequireOwnerOnly(t, path)
}
