package checksandbox

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// setHome makes folder the home folder that os.UserHomeDir reports.
func setHome(t *testing.T, folder string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", folder)
	} else {
		t.Setenv("HOME", folder)
	}
}

// sameFolderTwice returns two spellings of one new folder: on Windows the
// temporary folder's short and long names, skipping when it has only one,
// and elsewhere a symbolic link and its target.
func sameFolderTwice(t *testing.T) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		folder := t.TempDir()
		long, err := filepath.EvalSymlinks(folder)
		if err != nil {
			t.Fatal(err)
		}
		if long == folder {
			t.Skip("the temporary folder has only one spelling here")
		}
		return folder, long
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target, link := filepath.Join(base, "target"), filepath.Join(base, "link")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	return link, target
}

func TestRefuseHomeUnderAnotherSpelling(t *testing.T) {
	one, other := sameFolderTwice(t)
	if err := os.Mkdir(filepath.Join(one, "sdk"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, spellings := range [][2]string{{one, other}, {other, one}} {
		home, alias := spellings[0], spellings[1]
		setHome(t, home)
		for _, path := range []string{alias, filepath.Dir(alias)} {
			if err := refuseHome([]string{path}); err == nil {
				t.Errorf("home %s: %s was accepted", home, path)
			}
		}
		if err := refuseHome([]string{filepath.Join(alias, "sdk")}); err != nil {
			t.Errorf("home %s: a folder inside it was refused: %v", home, err)
		}
	}
}

func TestRefuseHomeWhenTheHomeFolderIsUnknown(t *testing.T) {
	setHome(t, "")
	if err := refuseHome([]string{t.TempDir()}); !IsUnavailable(err) {
		t.Fatalf("error %v, want could not run", err)
	}
	if err := refuseHome(nil); err != nil {
		t.Fatalf("no read-only folder, error %v", err)
	}
}

func TestEnclosesComparesFolders(t *testing.T) {
	one, other := sameFolderTwice(t)
	for _, test := range []struct {
		folder, path string
		want         bool
	}{
		{one, other, true},
		{other, one, true},
		{filepath.Dir(other), one, true},
		{other, filepath.Join(one, "missing", "deeper"), true},
		{filepath.Join(other, "missing"), one, false},
		{t.TempDir(), one, false},
	} {
		if got, err := Encloses(test.folder, test.path); err != nil || got != test.want {
			t.Errorf("Encloses(%s, %s) = %v, %v; want %v", test.folder, test.path, got, err, test.want)
		}
	}
}

// TestSandboxCannotReadTheHomeFolderThroughAToolInIt runs a program from
// the home folder's bin folder, reached under another spelling of the home
// folder, and tries to read a marker file in the home folder under both
// spellings.
func TestSandboxCannotReadTheHomeFolderThroughAToolInIt(t *testing.T) {
	home, alias := sameFolderTwice(t)
	setHome(t, home)
	marker := filepath.Join(home, "marker")
	if err := os.WriteFile(marker, []byte("marker"), 0o600); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(alias, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, filepath.Base(executable)), program, 0o755); err != nil {
		t.Fatal(err)
	}

	spec := probeSpec(t, "read", marker)
	spec.Path, spec.ReadOnly = []string{bin}, []string{alias}
	if _, err := Run(context.Background(), spec); !IsUnavailable(err) || !strings.Contains(err.Error(), "home folder") {
		t.Fatalf("granting the home folder as %s: error %v, want refused", alias, err)
	}
	for _, target := range []string{marker, filepath.Join(alias, "marker")} {
		spec := probeSpec(t, "read", target)
		spec.Path, spec.ReadOnly = []string{bin}, []string{bin}
		requireBlocked(t, runProbe(t, spec))
	}
}
