//go:build windows

package localownerroot

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/georgejieh/open-trestle/internal/fileauthority"
	"github.com/georgejieh/open-trestle/internal/ownersonly/ownersonlytest"
)

func TestValidPathAcceptsOnlyCleanDriveLetterPaths(t *testing.T) {
	for _, test := range []struct {
		path  string
		valid bool
	}{
		{`C:\state`, true},
		{`d:\state\daemon`, true},
		{`C:\state\..\other`, false},
		{`C:\state\`, false},
		{`C:state`, false},
		{`\state`, false},
		{`/state`, false},
		{`\\server\share\state`, false},
		{`\\?\C:\state`, false},
		{`C:\state/daemon`, false},
		{"", false},
	} {
		if ValidPath(test.path) != test.valid {
			t.Errorf("ValidPath(%q) = %v", test.path, !test.valid)
		}
	}
}

func TestObserveDirectoryReadsTheHandleIdentity(t *testing.T) {
	state := filepath.Join(ownersonlytest.TempDir(t), "state")
	if err := fileauthority.MkdirPrivate(state); err != nil {
		t.Fatal(err)
	}
	if err := fileauthority.MkdirPrivate(filepath.Join(state, "artifacts")); err != nil {
		t.Fatal(err)
	}
	stateRoot, err := ExistingRoot(state, nil)
	if err != nil || stateRoot == nil {
		t.Fatalf("state root: %v, %v", stateRoot, err)
	}
	defer stateRoot.Close()
	artifactRoot, err := ExistingRoot(filepath.Join(state, "artifacts"), nil)
	if err != nil || artifactRoot == nil {
		t.Fatalf("artifact root: %v, %v", artifactRoot, err)
	}
	defer artifactRoot.Close()
	first, err := ObserveDirectory(state, stateRoot, nil)
	if err != nil || first.Device == 0 || first.Inode == 0 {
		t.Fatalf("identity=%+v err=%v", first, err)
	}
	again, err := ObserveDirectory(state, stateRoot, nil)
	if err != nil || again != first {
		t.Fatalf("identity changed: %+v %+v %v", first, again, err)
	}
	artifact, err := ObserveArtifactDirectory(stateRoot, artifactRoot, state, nil)
	if err != nil || artifact == first {
		t.Fatalf("artifact identity=%+v err=%v", artifact, err)
	}
	if _, err := IdentityFromInfo(nil); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("identity from metadata alone: %v", err)
	}
	ownersonlytest.Grant(t, state, ownersonlytest.Users+":(RX)")
	if _, err := ObserveDirectory(state, stateRoot, nil); err == nil {
		t.Fatal("a directory others can read was observed as private")
	}
	other := filepath.Join(filepath.Dir(state), "other")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ObserveDirectory(other, artifactRoot, nil); err == nil {
		t.Fatal("a root observed under the path of another directory")
	}
}
