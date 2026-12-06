package checksandbox

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var errChanged = errors.New("the folder changed after it was checked")

// identify returns the identity of the file or folder at path, following
// links and junctions, and the path the system gives the object it opened,
// which resolves junctions, substituted drives and short names.
func identify(path string) (fileID, string, error) {
	handle, err := openObject(path, 0)
	if err != nil {
		return fileID{}, "", err
	}
	defer windows.CloseHandle(handle)
	id, err := handleID(handle)
	if err != nil {
		return fileID{}, "", err
	}
	final, err := finalPath(handle)
	if err != nil {
		return fileID{}, "", err
	}
	return id, final, nil
}

// openObject opens the file or folder at path with access, besides reading
// its attributes, sharing it fully.
func openObject(path string, access uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	handle, err := windows.CreateFile(name, access|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	return handle, nil
}

// openChecked opens the folder at path with access and fails with
// errChanged unless it is the object whose identity was checked as want.
func openChecked(path string, access uint32, want fileID) (windows.Handle, error) {
	handle, err := openObject(path, access)
	if err != nil {
		return 0, err
	}
	id, err := handleID(handle)
	if err == nil && id != want {
		err = errChanged
	}
	if err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	return handle, nil
}

// handleID reads the volume serial number and file ID of an open object:
// the 128-bit ID where the file system has one, the 64-bit index otherwise.
func handleID(handle windows.Handle) (fileID, error) {
	var info struct {
		VolumeSerialNumber uint64
		FileID             [16]byte
	}
	if windows.GetFileInformationByHandleEx(handle, windows.FileIdInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))) == nil {
		return fileID{Volume: info.VolumeSerialNumber, File: info.FileID}, nil
	}
	var basic windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &basic); err != nil {
		return fileID{}, err
	}
	id := fileID{Volume: uint64(basic.VolumeSerialNumber)}
	binary.LittleEndian.PutUint32(id.File[0:], basic.FileIndexLow)
	binary.LittleEndian.PutUint32(id.File[4:], basic.FileIndexHigh)
	return id, nil
}

// finalPath is the path the system gives an open object, with its drive
// letter and without the \\?\ prefix.
func finalPath(handle windows.Handle) (string, error) {
	buffer := make([]uint16, windows.MAX_PATH)
	for {
		size, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0)
		if err != nil {
			return "", err
		}
		if int(size) < len(buffer) {
			buffer = buffer[:size]
			break
		}
		buffer = make([]uint16, size)
	}
	path := windows.UTF16ToString(buffer)
	if rest, ok := strings.CutPrefix(path, `\\?\UNC\`); ok {
		return `\\` + rest, nil
	}
	return strings.TrimPrefix(path, `\\?\`), nil
}
