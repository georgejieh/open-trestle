//go:build !linux

package main

import (
	"os"

	"github.com/georgejieh/da-yu/internal/localownerroot"
)

func localSourceDirectoryIdentityFromInfo(info os.FileInfo) (localSourceDirectoryIdentity, error) {
	return localownerroot.IdentityFromInfo(info)
}
