//go:build !unix && !windows

package checksandbox

import "errors"

// identify cannot tell files apart on this system, so every folder is
// refused.
func identify(string) (fileID, string, error) {
	return fileID{}, "", errors.New("file identities are not available on this system")
}
