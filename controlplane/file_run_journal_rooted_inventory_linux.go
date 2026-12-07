//go:build linux

package controlplane

import (
	"os"
	"syscall"
)

func rootedScannerSupported() bool { return true }
func rootedSingleLink(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}

// markerSingleLink reads the link count of the file at path from info.
func markerSingleLink(_ string, info os.FileInfo) bool { return rootedSingleLink(info) }
