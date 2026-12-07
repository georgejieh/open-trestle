//go:build windows

package localownerroot

import (
	"fmt"
	"os"
	"syscall"

	"github.com/georgejieh/open-trestle/internal/ownersonly"
)

// IdentityFromInfo refuses on Windows, where os.FileInfo carries no volume
// serial number or file index; directoryIdentity reads them from a handle.
func IdentityFromInfo(os.FileInfo) (DirectoryIdentity, error) {
	return DirectoryIdentity{}, fmt.Errorf("%w: directory identity needs an open handle on Windows", ErrUnsupported)
}

// directoryIdentity opens the directory at path without following a reparse
// point, requires it to be the one info describes, and returns its volume
// serial number and file index.
func directoryIdentity(path string, info os.FileInfo) (DirectoryIdentity, error) {
	file, err := ownersonly.Open(path)
	if err != nil {
		return DirectoryIdentity{}, fmt.Errorf("%w: open directory: %w", ErrUnsupported, err)
	}
	defer file.Close()
	opened, err := file.Stat()
	var data syscall.ByHandleFileInformation
	if err != nil || info == nil || !opened.IsDir() || !os.SameFile(info, opened) || syscall.GetFileInformationByHandle(syscall.Handle(file.Fd()), &data) != nil {
		return DirectoryIdentity{}, fmt.Errorf("%w: opened directory volume/index", ErrUnsupported)
	}
	identity := DirectoryIdentity{Device: uint64(data.VolumeSerialNumber), Inode: uint64(data.FileIndexHigh)<<32 | uint64(data.FileIndexLow)}
	if identity.Device == 0 || identity.Inode == 0 {
		return DirectoryIdentity{}, fmt.Errorf("%w: opened directory volume/index", ErrUnsupported)
	}
	return identity, nil
}
