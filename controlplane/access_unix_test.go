//go:build unix

package controlplane

import (
	"os"
	"testing"
)

// exposeToOthers lets other accounts read path, and list it when it is a
// directory.
func exposeToOthers(t *testing.T, path string) {
	t.Helper()
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		mode = 0o755
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// restoreOwnerOnly undoes exposeToOthers.
func restoreOwnerOnly(t *testing.T, path string) {
	t.Helper()
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		mode = 0o700
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// denyWrites stops the owner from adding entries to directory until the
// returned function runs.
func denyWrites(t *testing.T, directory string) func() {
	t.Helper()
	if err := os.Chmod(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	return func() { _ = os.Chmod(directory, 0o700) }
}

// requirePrivateDirectory fails the test unless path is a directory of mode
// 0700.
func requirePrivateDirectory(t *testing.T, path string) {
	t.Helper()
	information, err := os.Stat(path)
	if err != nil || information.Mode() != os.ModeDir|0o700 {
		t.Fatalf("directory=(%v,%v)", information, err)
	}
}

// requirePrivateFile fails the test unless path is a file of mode 0600.
func requirePrivateFile(t *testing.T, path string) {
	t.Helper()
	information, err := os.Stat(path)
	if err != nil || information.Mode().Perm() != 0o600 {
		t.Fatalf("file=(%v,%v)", information, err)
	}
}
