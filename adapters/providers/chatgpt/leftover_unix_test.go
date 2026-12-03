//go:build unix

package chatgpt

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A temporary file that an interrupted replace of a record left may hold
// tokens; loading the record and signing out remove it.
func TestLeftoversOfARecordAreRemoved(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	plant := func() string {
		leftover := filepath.Join(c.dir, "."+recordName(f.issuedID)+".0123456789abcdef.tmp")
		if err := os.WriteFile(leftover, []byte(`{"refresh_token":"refresh-left-`+canary+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		return leftover
	}
	other := filepath.Join(c.dir, ".account-00000000000000000000000000000000.json.0123456789abcdef.tmp")
	if err := os.WriteFile(other, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The load runs first: the sign-out ends the sign-in.
	for _, step := range []struct {
		name string
		use  func() error
	}{
		{"load", func() error { _, err := c.AccessToken(context.Background(), f.issuedID); return err }},
		{"sign-out", func() error { _, err := c.SignOut(context.Background(), f.issuedID); return err }},
	} {
		leftover := plant()
		if err := step.use(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if _, err := os.Lstat(leftover); !os.IsNotExist(err) {
			t.Fatalf("%s kept the leftover: %v", step.name, err)
		}
	}
	if _, err := os.Lstat(other); err != nil {
		t.Fatalf("the leftover of another record was removed: %v", err)
	}
}
