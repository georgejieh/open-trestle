//go:build unix

package checksandbox

import (
	"encoding/binary"
	"io/fs"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// identify returns the identity of the file or folder at path, following
// links, and path with its links resolved.
func identify(path string) (fileID, string, error) {
	var stat unix.Stat_t
	if err := unix.Stat(path, &stat); err != nil {
		return fileID{}, "", &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	final, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fileID{}, "", err
	}
	return statID(&stat), final, nil
}

// statID is the identity that stat describes: its device and inode.
func statID(stat *unix.Stat_t) fileID {
	id := fileID{Volume: uint64(stat.Dev)}
	binary.LittleEndian.PutUint64(id.File[:], uint64(stat.Ino))
	return id
}
