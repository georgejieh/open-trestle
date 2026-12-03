package fileauthority

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

// ReplaceProtectedFile installs content at path through a new protected
// temporary file in the same folder and a rename, then syncs the folder, so a
// reader sees the old content or the new, never part of either. An existing
// entry that is not a regular file private to this account, such as a
// symbolic link, is refused. check, when set, runs just before the rename,
// and its error stops the replace.
func ReplaceProtectedFile(ctx context.Context, path string, content []byte, limit int, check func() error) error {
	if info, err := os.Lstat(path); err == nil && (info.Mode()&os.ModeSymlink != 0 || !PrivateFile(path, info)) {
		return ErrProtectedWriteRefused
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	temporary := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+"."+hex.EncodeToString(suffix)+".tmp")
	defer func() { _ = os.Remove(temporary) }()
	if err := WriteNewProtectedFile(ctx, temporary, content, limit); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	if err := os.Rename(temporary, path); err != nil {
		return err
	}
	return SyncDirectory(filepath.Dir(path))
}

// RemoveReplaceLeftovers removes the temporary files that a
// ReplaceProtectedFile of path left in its folder when it was interrupted:
// the entries named as ReplaceProtectedFile names them that are regular files
// private to this account. Any other entry stays. The caller holds the lock
// that serializes the replaces of path, so no replace is under way.
func RemoveReplaceLeftovers(path string) error {
	dir, base := filepath.Dir(path), filepath.Base(path)
	leftover := regexp.MustCompile(`^\.` + regexp.QuoteMeta(base) + `\.[0-9a-f]{16}\.tmp$`)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var failed error
	for _, entry := range entries {
		if !leftover.MatchString(entry.Name()) {
			continue
		}
		name := filepath.Join(dir, entry.Name())
		info, err := os.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || !PrivateFile(name, info) {
			continue
		}
		if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}
