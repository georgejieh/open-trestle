//go:build unix

package chatgpt

import (
	"os"
	"path/filepath"
	"testing"
)

// testFolder returns a credential folder path under a parent only this
// account can write.
func testFolder(t *testing.T) string {
	t.Helper()
	parent := t.TempDir()
	if err := os.Chmod(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(parent, "chatgpt")
}

func requireOwnerOnly(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	want := os.FileMode(0o600)
	if info.IsDir() {
		want = 0o700
	}
	if info.Mode().Perm() != want {
		t.Fatalf("%s has mode %v, want %v", filepath.Base(path), info.Mode().Perm(), want)
	}
}
