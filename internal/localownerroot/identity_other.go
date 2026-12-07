//go:build !linux && !windows

package localownerroot

import (
	"fmt"
	"os"
)

func IdentityFromInfo(os.FileInfo) (DirectoryIdentity, error) {
	return DirectoryIdentity{}, fmt.Errorf("%w: directory identity needs Linux", ErrUnsupported)
}

func directoryIdentity(_ string, info os.FileInfo) (DirectoryIdentity, error) {
	return IdentityFromInfo(info)
}
