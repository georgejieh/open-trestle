//go:build windows

package audit

import (
	"testing"

	"github.com/georgejieh/open-trestle/internal/ownersonly/ownersonlytest"
)

// privateTempDir returns a new owner-only directory.
func privateTempDir(t *testing.T) string { return ownersonlytest.TempDir(t) }

// exposeToOthers lets the Users group read path.
func exposeToOthers(t *testing.T, path string) {
	t.Helper()
	ownersonlytest.Grant(t, path, ownersonlytest.Users+":(RX)")
}

// linkDirectory makes link lead to the directory target with a junction,
// which needs no privilege.
func linkDirectory(t *testing.T, link, target string) {
	t.Helper()
	ownersonlytest.Junction(t, link, target)
}
