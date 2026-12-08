//go:build windows

package localownerroot

import (
	"testing"

	"github.com/georgejieh/da-yu/internal/ownersonly/ownersonlytest"
)

// exposeToOthers lets the Users group read and list path.
func exposeToOthers(t *testing.T, path string) {
	t.Helper()
	ownersonlytest.Grant(t, path, ownersonlytest.Users+":(RX)")
}
