//go:build unix

package diagnostics

import (
	"os"
	"testing"
)

// privateTempDir returns a new directory of mode 0700.
func privateTempDir(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	return directory
}

// exposeToOthers lets other accounts read and list path.
func exposeToOthers(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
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
