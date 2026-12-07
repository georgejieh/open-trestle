//go:build unix

package localownerroot

import (
	"os"
	"testing"
)

// exposeToOthers lets other accounts read and list path.
func exposeToOthers(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}
