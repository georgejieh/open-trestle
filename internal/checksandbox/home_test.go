package checksandbox

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	refusal          = "the check sandbox could not run the command: "
	showsHome        = "a toolchain folder would show the whole home folder"
	cannotCompare    = "a toolchain folder could not be compared with the home folder ("
	systemShowsHome  = "a system folder that every sandbox reads holds the home folder"
	relativeHomeText = "the home folder is set to a relative path, so the folders the sandbox reads cannot be checked against it"
)

// requireRefused fails unless err refuses the run for exactly reason.
func requireRefused(t *testing.T, err error, reason string) {
	t.Helper()
	if want := refusal + reason; err == nil || err.Error() != want {
		t.Fatalf("error %v, want %q", err, want)
	}
}

// setHome makes folder the home folder that os.UserHomeDir reports.
func setHome(t *testing.T, folder string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", folder)
	} else {
		t.Setenv("HOME", folder)
	}
}

// accountHome is the account's home folder, or skips when it is unknown.
func accountHome(t *testing.T) string {
	t.Helper()
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		t.Skip("the account's home folder is unknown here")
	}
	return filepath.Clean(account.HomeDir)
}

// linkedFolder returns a new folder, target, and a link to it in another
// folder: a junction on Windows, which needs no privilege, and a symbolic
// link elsewhere.
func linkedFolder(t *testing.T) (string, string) {
	t.Helper()
	target, link := filepath.Join(resolvedTempDir(t), "target"), filepath.Join(resolvedTempDir(t), "link")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if output, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v\n%s", err, output)
		}
	} else if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	return link, target
}

// shortAndLongNames returns the short and long names of a new folder, and
// skips where there is no short name: outside Windows, or on a volume or
// temporary folder without one.
func shortAndLongNames(t *testing.T) (string, string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("short names are a Windows feature")
	}
	folder := t.TempDir()
	long, err := filepath.EvalSymlinks(folder)
	if err != nil {
		t.Fatal(err)
	}
	if long == folder {
		t.Skip("the temporary folder has no short name here")
	}
	return folder, long
}

func resolvedTempDir(t *testing.T) string {
	t.Helper()
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

// The home folder, named as a link or as its target, is refused under the
// other name, and so is the folder above the target, which only the
// target's own path or the system's name for it shows.
func TestCheckGrantsRefusesTheHomeFolderThroughALink(t *testing.T) {
	link, target := linkedFolder(t)
	if err := os.Mkdir(filepath.Join(target, "sdk"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, spellings := range [][2]string{{link, target}, {target, link}} {
		home, alias := spellings[0], spellings[1]
		setHome(t, home)
		for _, path := range []string{alias, filepath.Dir(target)} {
			_, err := checkGrants([]string{path})
			requireRefused(t, err, showsHome)
		}
		if _, err := checkGrants([]string{filepath.Join(alias, "sdk")}); err != nil {
			t.Errorf("home %s: a folder inside it was refused: %v", home, err)
		}
	}
}

func TestCheckGrantsRefusesTheHomeFolderUnderItsShortName(t *testing.T) {
	short, long := shortAndLongNames(t)
	for _, spellings := range [][2]string{{short, long}, {long, short}} {
		home, alias := spellings[0], spellings[1]
		setHome(t, home)
		for _, path := range []string{alias, filepath.Dir(alias)} {
			_, err := checkGrants([]string{path})
			requireRefused(t, err, showsHome)
		}
	}
}

func TestCheckGrantsRefusesARelativeHomeFolder(t *testing.T) {
	setHome(t, "relative")
	_, err := checkGrants(nil)
	requireRefused(t, err, relativeHomeText)
}

func TestCheckGrantsProtectsTheAccountHomeWhenHomeIsElsewhere(t *testing.T) {
	account := accountHome(t)
	setHome(t, t.TempDir())
	_, err := checkGrants([]string{account})
	requireRefused(t, err, showsHome)
}

func TestCheckGrantsUsesTheAccountHomeWithoutOne(t *testing.T) {
	account := accountHome(t)
	setHome(t, "")
	_, err := checkGrants([]string{account})
	requireRefused(t, err, showsHome)
	if _, err := checkGrants([]string{t.TempDir()}); err != nil {
		t.Fatalf("a folder that is not the account's home was refused: %v", err)
	}
}

func TestCheckGrantsRefusesWhatItCannotIdentify(t *testing.T) {
	setHome(t, t.TempDir())
	_, err := checkGrants([]string{filepath.Join(t.TempDir(), "bad\x00name")})
	if !IsUnavailable(err) || !strings.HasPrefix(err.Error(), refusal+cannotCompare) {
		t.Fatalf("error %v, want could not be compared", err)
	}
}

func TestCheckGrantsRefusesALinkLoop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need a privilege on Windows")
	}
	setHome(t, t.TempDir())
	base := t.TempDir()
	first, second := filepath.Join(base, "first"), filepath.Join(base, "second")
	if err := os.Symlink(second, first); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(first, second); err != nil {
		t.Fatal(err)
	}
	_, err := checkGrants([]string{first})
	if !IsUnavailable(err) || !strings.HasPrefix(err.Error(), refusal+cannotCompare) {
		t.Fatalf("error %v, want could not be compared", err)
	}
}

func TestCheckGrantsRefusesASystemFolderHoldingTheHomeFolder(t *testing.T) {
	fixed := fixedGrants()
	if len(fixed) == 0 {
		t.Skip("no folder is read by every sandbox here")
	}
	setHome(t, filepath.Join(fixed[0], "open-trestle-home"))
	_, err := checkGrants(nil)
	requireRefused(t, err, systemShowsHome)
}

func TestEnclosesComparesFolders(t *testing.T) {
	link, target := linkedFolder(t)
	for _, test := range []struct {
		folder, path string
		want         bool
	}{
		{link, target, true},
		{target, link, true},
		{filepath.Dir(target), link, true},
		{filepath.Dir(link), target, false},
		{target, filepath.Join(link, "missing", "deeper"), true},
		{filepath.Join(target, "missing"), link, false},
		{t.TempDir(), link, false},
	} {
		if got, err := Encloses(test.folder, test.path); err != nil || got != test.want {
			t.Errorf("Encloses(%s, %s) = %v, %v; want %v", test.folder, test.path, got, err, test.want)
		}
	}
}

// TestSandboxCannotReadTheHomeFolderThroughAToolInIt runs a program from
// the home folder's bin folder, reached through the link's target while
// the home folder is named as the link, and tries to read a marker file in
// the home folder under both names.
func TestSandboxCannotReadTheHomeFolderThroughAToolInIt(t *testing.T) {
	home, alias := linkedFolder(t)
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
	_, err = Run(context.Background(), spec)
	requireRefused(t, err, showsHome)
	for _, target := range []string{marker, filepath.Join(alias, "marker")} {
		spec := probeSpec(t, "read", target)
		spec.Path, spec.ReadOnly = []string{bin}, []string{bin}
		requireBlocked(t, runProbe(t, spec))
	}
}
