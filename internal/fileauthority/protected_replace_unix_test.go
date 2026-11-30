//go:build unix

package fileauthority

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReplaceProtectedFileReplacesAndRefusesALink(t *testing.T) {
	dir := protectedWriteDir(t)
	path := filepath.Join(dir, "record.json")
	for _, content := range []string{"first\n", "second\n"} {
		if err := ReplaceProtectedFile(context.Background(), path, []byte(content), 64, nil); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != content {
			t.Fatalf("read %q, %v; want %q", got, err, content)
		}
		info, err := os.Lstat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v, %v", info.Mode(), err)
		}
	}
	stop := errors.New("stop")
	if err := ReplaceProtectedFile(context.Background(), path, []byte("third\n"), 64, func() error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("a failed check replaced the file: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "second\n" {
		t.Fatalf("content after a failed check: %q", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("a temporary file was left: %v", entries)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceProtectedFile(context.Background(), link, []byte("x\n"), 64, nil); !errors.Is(err, ErrProtectedWriteRefused) {
		t.Fatalf("a symbolic link was replaced: %v", err)
	}
}
