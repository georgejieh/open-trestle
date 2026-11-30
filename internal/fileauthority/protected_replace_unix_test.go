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

// Only the private temporary files of the named file that a replace left go.
func TestRemoveReplaceLeftovers(t *testing.T) {
	dir := protectedWriteDir(t)
	path := filepath.Join(dir, "record.json")
	plant := func(name string, mode os.FileMode) string {
		planted := filepath.Join(dir, name)
		if err := os.WriteFile(planted, []byte("partial"), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(planted, mode); err != nil {
			t.Fatal(err)
		}
		return planted
	}
	leftover := plant(".record.json.0123456789abcdef.tmp", 0o600)
	kept := []string{
		plant(".record.json.0123456789abcdef.tmp.x", 0o600),
		plant(".other.json.0123456789abcdef.tmp", 0o600),
		plant(".record.json.0123456789ABCDEF.tmp", 0o600),
		plant(".record.json.fedcba9876543210.tmp", 0o644),
		plant("record.json", 0o600),
	}
	link := filepath.Join(dir, ".record.json.00112233445566aa.tmp")
	if err := os.Symlink(kept[0], link); err != nil {
		t.Fatal(err)
	}
	kept = append(kept, link)
	if err := RemoveReplaceLeftovers(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(leftover); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the leftover stays: %v", err)
	}
	for _, name := range kept {
		if _, err := os.Lstat(name); err != nil {
			t.Fatalf("%s was removed: %v", filepath.Base(name), err)
		}
	}
}
