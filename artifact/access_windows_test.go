//go:build windows

package artifact

import (
	"os/exec"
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

// changeRootAccess lets the Users group modify the directory path, which a
// pinned directory chain refuses; read access alone it accepts.
func changeRootAccess(t *testing.T, path string) {
	t.Helper()
	ownersonlytest.Grant(t, path, ownersonlytest.Users+":(M)")
}

// makePrivate removes the access that exposeToOthers and changeRootAccess
// granted.
func makePrivate(t *testing.T, path string) {
	t.Helper()
	if output, err := exec.Command("icacls", path, "/remove:g", ownersonlytest.Users).CombinedOutput(); err != nil {
		t.Fatalf("icacls %s /remove:g: %v\n%s", path, err, output)
	}
}

// requirePrivateFile fails the test unless only this account, SYSTEM and
// Administrators can access path.
func requirePrivateFile(t *testing.T, path string) {
	t.Helper()
	ownersonlytest.RequireOwnerOnly(t, path)
}
