//go:build windows

package webhook

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/georgejieh/open-trestle/internal/ownersonly/ownersonlytest"
)

func TestFileStoreCreatesOwnerOnlyRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "inbox")
	store, err := NewFileStore(root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ownersonlytest.RequireOwnerOnly(t, root)
}

func TestFileStoreRefusesExistingRootOthersCanRead(t *testing.T) {
	root := filepath.Join(ownersonlytest.TempDir(t), "inbox")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	ownersonlytest.Grant(t, root, ownersonlytest.Users+":(RX)")
	if store, err := NewFileStore(root); !errors.Is(err, ErrInvalidInboxStoreRoot) || store != nil {
		t.Fatalf("store=(%v,%v)", store, err)
	}
}
