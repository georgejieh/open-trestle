package repochecks

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/georgejieh/open-trestle/internal/checksandbox"
)

// toolchain is what a check needs from the host: where its programs are,
// the read-only folders, and the environment that keeps it offline.
type toolchain struct {
	path     []string
	readOnly []string
	env      []string
}

// host abstracts the host lookups so tests can fake them.
type host struct {
	lookPath func(string) (string, error)
	getenv   func(string) string
	// homes are the home folders, the environment's first; see
	// checksandbox.HomeFolders. A toolchain folder never shows one whole.
	homes []string
	// advisories is the advisory database folder, or "" when it cannot be
	// found.
	advisories string
}

func realHost() host {
	homes, _ := checksandbox.HomeFolders()
	advisories, _ := AdvisoryDatabaseFolder(os.Getenv)
	return host{lookPath: exec.LookPath, getenv: os.Getenv, homes: homes, advisories: advisories}
}

// home is the home folder the toolchains' default folders are under, or "".
func (h host) home() string {
	if len(h.homes) == 0 {
		return ""
	}
	return h.homes[0]
}

var errNotInstalled = errors.New("not installed")

// resolve finds the tool for check on the host. The program is run from
// the folder it was found in, which may hold a link to the real program, as
// npm's does. The toolchain of that folder and of the link's target are
// shown read-only.
func (h host) resolve(check Check) (string, toolchain, error) {
	program, located, target, err := h.find(check.Tool)
	if err != nil {
		return "", toolchain{}, err
	}
	chain := toolchain{}
	// Go linters load packages through the go command, which comes first on
	// the path.
	if check.Stack == "go" && check.Tool != "go" {
		_, goLocated, goTarget, err := h.find("go")
		if err != nil {
			return "", toolchain{}, err
		}
		chain.add(h, goLocated, goTarget)
	}
	chain.add(h, located, target)
	switch check.Stack {
	case "go":
		chain.env = []string{"GOCACHE=$HOME/.cache/go-build", "GOPATH=$HOME/go", "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local",
			"GOTELEMETRY=off", "GOWORK=off", "CGO_ENABLED=0"}
		// A vendored module builds from its vendor folder, the go command's
		// default when vendor/modules.txt exists.
		if !check.Vendored {
			chain.env = append(chain.env, "GOFLAGS=-mod=mod")
		}
		if cache := h.goModuleCache(); cache != "" {
			chain.show(cache)
			chain.env = append(chain.env, "GOMODCACHE="+cache)
		}
	case "node":
		chain.env = []string{"npm_config_cache=$HOME/.npm", "npm_config_offline=true", "npm_config_update_notifier=false",
			"npm_config_audit=false", "npm_config_fund=false", "NO_UPDATE_NOTIFIER=1", "CI=1"}
	case "python":
		chain.env = []string{"PYTHONDONTWRITEBYTECODE=1", "PIP_NO_INDEX=1", "PYTHONUTF8=1"}
	case "rust":
		chain.env = []string{"CARGO_HOME=$HOME/.cargo", "CARGO_TARGET_DIR=$TMPDIR/target", "CARGO_NET_OFFLINE=true"}
		if rustup := h.getenv("RUSTUP_HOME"); rustup != "" {
			chain.show(rustup)
			chain.env = append(chain.env, "RUSTUP_HOME="+rustup)
		} else if rustup := filepath.Join(h.home(), ".rustup"); h.home() != "" && isDir(rustup) {
			chain.show(rustup)
			chain.env = append(chain.env, "RUSTUP_HOME="+rustup)
		}
	case "csharp":
		chain.env = []string{"DOTNET_CLI_HOME=$HOME", "NUGET_PACKAGES=$HOME/.nuget/packages", "DOTNET_CLI_TELEMETRY_OPTOUT=1",
			"DOTNET_NOLOGO=1", "DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1"}
	case "java":
		// Java reads its home folder from the account, not $HOME.
		chain.env = []string{"JAVA_TOOL_OPTIONS=-Duser.home=$HOME", "GRADLE_USER_HOME=$HOME/.gradle"}
		if java := h.getenv("JAVA_HOME"); filepath.IsAbs(java) && isDir(java) {
			chain.path = append(chain.path, filepath.Join(java, "bin"))
			chain.show(java)
			chain.env = append(chain.env, "JAVA_HOME="+java)
		}
	case "php":
		chain.env = []string{"COMPOSER_HOME=$HOME/.composer", "COMPOSER_DISABLE_NETWORK=1", "COMPOSER_NO_INTERACTION=1"}
	}
	return program, chain, nil
}

// add puts the folder of the program found at located on the path and
// shows its toolchain, and that of the file it links to, read-only.
func (chain *toolchain) add(h host, located, target string) {
	bin := filepath.Dir(located)
	chain.path = append(chain.path, bin)
	chain.show(h.toolchainRoot(bin))
	chain.show(h.toolchainRoot(filepath.Dir(target)))
}

// show adds folder to the read-only folders unless it is already there.
// Linux and macOS show each folder at the path it is written with, which a
// link inside the toolchain may name, so there only the same path is the
// same folder. Windows grants the folder itself, so there it is the same
// folder under any spelling.
func (chain *toolchain) show(folder string) {
	if !slices.ContainsFunc(chain.readOnly, func(shown string) bool { return sameFolder(shown, folder) }) {
		chain.readOnly = append(chain.readOnly, folder)
	}
}

func sameFolder(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	if runtime.GOOS != "windows" {
		return false
	}
	forward, err := checksandbox.Encloses(a, b)
	if err != nil || !forward {
		return false
	}
	back, err := checksandbox.Encloses(b, a)
	return err == nil && back
}

// toolchainRoot is the folder above a bin folder, unless that would be the
// home folder or a folder directly inside it, which can hold credentials;
// then it is the folder itself.
func (h host) toolchainRoot(folder string) string {
	if filepath.Base(folder) == "bin" && h.safeRoot(filepath.Dir(folder)) {
		return filepath.Dir(folder)
	}
	return folder
}

// find looks the tool up on the host and returns its name, where it was
// found, and the file that path leads to through any links. Python is
// python3 on most Unix systems and python on Windows.
func (h host) find(tool string) (string, string, string, error) {
	names := []string{tool}
	if tool == "python" {
		names = []string{"python3", "python"}
		if runtime.GOOS == "windows" {
			names = []string{"python", "python3"}
		}
	}
	for _, name := range names {
		located, err := h.lookPath(name)
		if err != nil {
			continue
		}
		if located, err = filepath.Abs(located); err != nil {
			continue
		}
		target, err := filepath.EvalSymlinks(located)
		if err != nil {
			target = located
		}
		return name, located, target, nil
	}
	return "", "", "", errNotInstalled
}

// safeRoot reports whether folder is neither a home folder, a folder that
// holds one, nor a folder directly inside one. It compares file identities
// along each spelling of folder that checksandbox.Spellings gives, and the
// folder directly above each spelling. When that cannot be told, it is not
// safe.
func (h host) safeRoot(folder string) bool {
	spellings, err := checksandbox.Spellings(folder)
	if err != nil || len(h.homes) == 0 {
		return false
	}
	encloses := func(outer, inner string) bool {
		holds, err := checksandbox.Encloses(outer, inner)
		return holds || err != nil
	}
	for _, home := range h.homes {
		for _, each := range spellings {
			if encloses(each, home) || encloses(home, each) && encloses(filepath.Dir(each), home) {
				return false
			}
		}
	}
	return true
}

// goModuleCache is the host's existing module cache, or "".
func (h host) goModuleCache() string {
	cache := h.getenv("GOMODCACHE")
	if cache == "" {
		gopath := filepath.SplitList(h.getenv("GOPATH"))
		switch {
		case len(gopath) > 0 && gopath[0] != "":
			cache = filepath.Join(gopath[0], "pkg", "mod")
		case h.home() != "":
			cache = filepath.Join(h.home(), "go", "pkg", "mod")
		}
	}
	if cache == "" || !isDir(cache) {
		return ""
	}
	return cache
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
