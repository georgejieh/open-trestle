//go:build unix

package fileauthority

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

type ownedInfo struct {
	os.FileInfo
	owner uint32
}

func (i ownedInfo) Sys() any { return &syscall.Stat_t{Uid: i.owner} }

func TestTrustedOwnerRejectsForeignOwner(t *testing.T) {
	foreign := uint32(os.Geteuid()) + 1
	if TrustedOwner(ownedInfo{owner: foreign}) || TrustedOwner(nil) {
		t.Fatal("foreign or missing ownership accepted")
	}
	if !TrustedOwner(ownedInfo{owner: 0}) || !TrustedOwner(ownedInfo{owner: uint32(os.Geteuid())}) {
		t.Fatal("trusted ownership rejected")
	}
}

func TestOwnedPrivateDirectoryRequiresTrustedOwner(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(directory)
	if err != nil {
		t.Fatal(err)
	}
	if !OwnedPrivateDirectory(directory, info) {
		t.Fatal("private directory of this account refused")
	}
	if OwnedPrivateDirectory(directory, ownedInfo{FileInfo: info, owner: uint32(os.Geteuid()) + 1}) {
		t.Fatal("directory of another account accepted")
	}
	if err := os.Chmod(directory, 0o750); err != nil {
		t.Fatal(err)
	}
	if info, err = os.Lstat(directory); err != nil || OwnedPrivateDirectory(directory, info) {
		t.Fatalf("directory of mode 0750 accepted: %v", err)
	}
}

type modeInfo struct {
	os.FileInfo
	mode os.FileMode
}

func (i modeInfo) Mode() os.FileMode { return i.mode }

func TestExactPrivateEntriesRefuseSpecialBitsAndForeignOwner(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(directory, "file")
	if err := os.WriteFile(file, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	directoryInfo, err := os.Lstat(directory)
	if err != nil {
		t.Fatal(err)
	}
	fileInfo, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	if !ExactPrivateDirectory(directory, directoryInfo) || !ExactPrivateFile(file, fileInfo) {
		t.Fatal("private entries of this account refused")
	}
	if ExactPrivateDirectory(directory, modeInfo{directoryInfo, os.ModeDir | os.ModeSticky | 0o700}) || ExactPrivateDirectory(directory, modeInfo{directoryInfo, os.ModeDir | os.ModeSetgid | 0o700}) {
		t.Fatal("directory with a special mode bit accepted")
	}
	if ExactPrivateFile(file, modeInfo{fileInfo, os.ModeSetuid | 0o600}) || ExactPrivateFile(file, modeInfo{fileInfo, 0o400}) {
		t.Fatal("file with a special bit or another mode accepted")
	}
	foreign := uint32(os.Geteuid()) + 1
	if ExactPrivateDirectory(directory, ownedInfo{FileInfo: directoryInfo, owner: foreign}) || ExactPrivateFile(file, ownedInfo{FileInfo: fileInfo, owner: foreign}) {
		t.Fatal("entries of another account accepted")
	}
}

func TestUnsharedAndUnwritableDirectoryReadModeBits(t *testing.T) {
	directory := t.TempDir()
	for _, test := range []struct {
		mode                 os.FileMode
		unshared, unwritable bool
	}{
		{0o700, true, true},
		{0o500, true, true},
		{0o750, false, true},
		{0o755, false, true},
		{0o770, false, false},
		{0o703, false, false},
	} {
		if err := os.Chmod(directory, test.mode); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(directory)
		if err != nil {
			t.Fatal(err)
		}
		if Unshared(directory, info) != test.unshared || UnwritableDirectory(directory, info) != test.unwritable {
			t.Fatalf("mode %04o: unshared=%v unwritable=%v", test.mode, Unshared(directory, info), UnwritableDirectory(directory, info))
		}
	}
	if err := os.Chmod(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(directory)
	if err != nil {
		t.Fatal(err)
	}
	if UnwritableDirectory(directory, ownedInfo{FileInfo: info, owner: uint32(os.Geteuid()) + 1}) {
		t.Fatal("directory of another account accepted")
	}
	file := filepath.Join(directory, "file")
	if err := os.WriteFile(file, []byte("content"), 0o400); err != nil {
		t.Fatal(err)
	}
	if info, err = os.Lstat(file); err != nil || !Unshared(file, info) || UnwritableDirectory(file, info) {
		t.Fatalf("file of mode 0400: %v", err)
	}
}

func TestProtectedFileRejectsUnsafeAncestryAndSymlinks(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "shared")
	directory := filepath.Join(parent, "private")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "policy.json")
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	if err := os.Chmod(parent, 0777); err != nil {
		t.Fatal(err)
	}
	if file, err := OpenReadOnly(path); err == nil || file != nil {
		if file != nil {
			file.Close()
		}
		t.Fatal("replaceable ancestor accepted")
	}
	if err := CheckDirectory(directory); err == nil {
		t.Fatal("replaceable directory accepted")
	}
	if err := os.Chmod(parent, 0777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	file, err = OpenReadOnly(path)
	if err != nil {
		t.Fatalf("protected sticky parent rejected: %v", err)
	}
	file.Close()
	link := filepath.Join(directory, "link.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if file, err := OpenReadOnly(link); err == nil || file != nil {
		if file != nil {
			file.Close()
		}
		t.Fatal("symlink accepted")
	}
	if err := os.Chmod(path, 0622); err != nil {
		t.Fatal(err)
	}
	if file, err := OpenReadOnly(path); err == nil || file != nil {
		if file != nil {
			file.Close()
		}
		t.Fatal("writable policy accepted")
	}
}
