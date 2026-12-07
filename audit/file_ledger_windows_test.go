//go:build windows

package audit

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/georgejieh/open-trestle/internal/ownersonly/ownersonlytest"
)

func TestFileLedgerCreatesOwnerOnlyRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ledger")
	ledger, err := NewFileLedger(root)
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	ownersonlytest.RequireOwnerOnly(t, root)
}

func TestFileLedgerRefusesExistingRootOthersCanRead(t *testing.T) {
	root := filepath.Join(privateTempDir(t), "ledger")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	exposeToOthers(t, root)
	if ledger, err := NewFileLedger(root); !errors.Is(err, ErrInvalidAuditLedgerRoot) || ledger != nil {
		t.Fatalf("ledger=(%v,%v)", ledger, err)
	}
}
