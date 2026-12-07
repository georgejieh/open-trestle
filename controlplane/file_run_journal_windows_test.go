//go:build windows

package controlplane

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/georgejieh/open-trestle/internal/ownersonly/ownersonlytest"
)

func TestNewFileRunJournalCreatesOwnerOnlyRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "journal")
	journal, err := NewFileRunJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	ownersonlytest.RequireOwnerOnly(t, root)
}

func TestNewFileRunJournalRefusesExistingRootOthersCanRead(t *testing.T) {
	root := filepath.Join(t.TempDir(), "journal")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	exposeToOthers(t, root)
	if journal, err := NewFileRunJournal(root); !errors.Is(err, ErrInvalidRunJournalRoot) || journal != nil {
		t.Fatalf("journal=(%v,%v)", journal, err)
	}
}
