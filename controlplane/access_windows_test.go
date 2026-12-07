//go:build windows

package controlplane

import (
	"os"
	"os/exec"
	"testing"

	"github.com/georgejieh/open-trestle/internal/ownersonly/ownersonlytest"
)

// exposeToOthers lets the Users group read path, and list it when it is a
// directory.
func exposeToOthers(t *testing.T, path string) {
	t.Helper()
	ace := ownersonlytest.Users + ":(R)"
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		ace = ownersonlytest.Users + ":(RX)"
	}
	ownersonlytest.Grant(t, path, ace)
}

// restoreOwnerOnly undoes exposeToOthers.
func restoreOwnerOnly(t *testing.T, path string) {
	t.Helper()
	if output, err := exec.Command("icacls", path, "/remove", ownersonlytest.Users).CombinedOutput(); err != nil {
		t.Fatalf("icacls %s /remove: %v\n%s", path, err, output)
	}
}

// denyWrites does nothing here: no attribute stops the owner from adding
// entries to a directory.
func denyWrites(t *testing.T, directory string) func() {
	t.Helper()
	return func() {}
}

// requirePrivateDirectory fails the test unless only this account, SYSTEM and
// Administrators can access path.
func requirePrivateDirectory(t *testing.T, path string) {
	t.Helper()
	ownersonlytest.RequireOwnerOnly(t, path)
}

// requirePrivateFile fails the test unless only this account, SYSTEM and
// Administrators can access path.
func requirePrivateFile(t *testing.T, path string) {
	t.Helper()
	ownersonlytest.RequireOwnerOnly(t, path)
}
