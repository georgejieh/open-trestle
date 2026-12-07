//go:build windows

package controlplane

import (
	"os"
	"syscall"

	"github.com/georgejieh/open-trestle/internal/ownersonly"
)

func rootedScannerSupported() bool      { return false }
func rootedSingleLink(os.FileInfo) bool { return false }

// markerSingleLink opens the file at path without following a reparse point,
// requires it to be the one info describes and reads its link count.
func markerSingleLink(path string, info os.FileInfo) bool {
	file, err := ownersonly.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	opened, err := file.Stat()
	var data syscall.ByHandleFileInformation
	return err == nil && info != nil && os.SameFile(info, opened) &&
		syscall.GetFileInformationByHandle(syscall.Handle(file.Fd()), &data) == nil && data.NumberOfLinks == 1
}
