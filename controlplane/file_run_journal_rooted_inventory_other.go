//go:build !linux && !windows

package controlplane

import "os"

func rootedScannerSupported() bool      { return false }
func rootedSingleLink(os.FileInfo) bool { return false }

func markerSingleLink(string, os.FileInfo) bool { return false }
