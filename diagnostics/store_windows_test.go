//go:build windows

package diagnostics

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/georgejieh/open-trestle/internal/ownersonly/ownersonlytest"
)

func TestFileStoreCreatesOwnerOnlyRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "diagnostics")
	store, err := NewFileStore(root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ownersonlytest.RequireOwnerOnly(t, root)
}

func TestFileStoreRefusesExistingRootOthersCanRead(t *testing.T) {
	root := filepath.Join(privateTempDir(t), "diagnostics")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	exposeToOthers(t, root)
	if store, err := NewFileStore(root); !errors.Is(err, ErrInvalidStoreRoot) || store != nil {
		t.Fatalf("store=(%v,%v)", store, err)
	}
}
