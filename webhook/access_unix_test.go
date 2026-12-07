//go:build unix

package webhook

import (
	"os"
	"testing"
)

// linkToDirectory makes link refer to the directory target.
func linkToDirectory(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// requirePrivateDirectory fails the test unless path is a directory of mode 0700.
func requirePrivateDirectory(t *testing.T, path string) {
	t.Helper()
	information, err := os.Stat(path)
	if err != nil || information.Mode().Perm() != 0o700 {
		t.Fatalf("directory=(%v,%v)", information, err)
	}
}

// requireUnshared fails the test unless path is closed to group and others.
func requireUnshared(t *testing.T, path string) {
	t.Helper()
	information, err := os.Stat(path)
	if err != nil || information.Mode().Perm()&0o077 != 0 {
		t.Fatalf("path=%s info=%v err=%v", path, information, err)
	}
}
