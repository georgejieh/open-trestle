package checksandbox

import (
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
)

// fileID identifies one file or folder on this machine: its volume and its
// number on that volume. Every spelling of a path to it, through links,
// junctions, mounts or short names, has the same fileID.
type fileID struct {
	Volume uint64
	File   [16]byte
}

var (
	errRelativeHome = errors.New("the home folder is set to a relative path")
	errNoHome       = errors.New("the home folder is unknown")
	errShowsHome    = errors.New("the folder is a home folder or holds one")
)

// HomeFolders lists the folders that the sandbox never shows whole: the
// home folder the environment names (HOME, or USERPROFILE on Windows), the
// account's home folder when it differs, and on Linux the other places a
// mount shows either of them. It fails when the environment names a
// relative path, and when neither home folder is known.
func HomeFolders() ([]string, error) {
	var homes []string
	if home, err := os.UserHomeDir(); err == nil {
		if !filepath.IsAbs(home) {
			return nil, errRelativeHome
		}
		homes = append(homes, filepath.Clean(home))
	}
	if account, err := user.Current(); err == nil && filepath.IsAbs(account.HomeDir) {
		if home := filepath.Clean(account.HomeDir); !slices.Contains(homes, home) {
			homes = append(homes, home)
		}
	}
	if len(homes) == 0 {
		return nil, errNoHome
	}
	for _, home := range slices.Clone(homes) {
		locations, err := otherLocations(home)
		if err != nil {
			return nil, err
		}
		for _, location := range locations {
			if !slices.Contains(homes, location) {
				homes = append(homes, location)
			}
		}
	}
	return homes, nil
}

// Encloses reports whether folder is path or one of the folders above it.
// Besides the spellings, it compares file identities along every spelling
// of path that Spellings gives. Where path does not exist, its nearest
// existing ancestor stands in for it; where folder does not exist, only the
// spellings count. An error means an existing folder could not be
// identified.
func Encloses(folder, path string) (bool, error) {
	if within(folder, path) {
		return true, nil
	}
	outer, _, err := identify(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	above, err := ancestry(path)
	if err != nil {
		return false, err
	}
	return slices.Contains(above, outer), nil
}

// Spellings returns path as written, with its symbolic links resolved, and
// as the system names the folder it opens, without repeats. On Windows only
// the last resolves junctions and substituted drives.
func Spellings(path string) ([]string, error) {
	path = filepath.Clean(path)
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	_, final, err := identify(path)
	if err != nil {
		return nil, err
	}
	spellings := []string{path}
	for _, spelling := range []string{resolved, final} {
		if !slices.Contains(spellings, spelling) {
			spellings = append(spellings, spelling)
		}
	}
	return spellings, nil
}

// ancestry returns the identities of path and of every folder above it,
// along each of its spellings. A path that does not exist is replaced by
// its nearest existing ancestor.
func ancestry(path string) ([]fileID, error) {
	path = filepath.Clean(path)
	for {
		_, _, err := identify(path)
		if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(path) == path {
			break
		}
		path = filepath.Dir(path)
	}
	spellings, err := Spellings(path)
	if err != nil {
		return nil, err
	}
	var above []fileID
	for _, spelling := range spellings {
		for folder := spelling; ; folder = filepath.Dir(folder) {
			id, _, err := identify(folder)
			if err != nil {
				return nil, err
			}
			above = append(above, id)
			if filepath.Dir(folder) == folder {
				break
			}
		}
	}
	return above, nil
}

// homeGuard tells whether a folder would show a home folder whole.
type homeGuard struct {
	homes []string
	// above holds the identities of each home folder and of every folder
	// above it.
	above map[fileID]bool
}

func newHomeGuard() (homeGuard, error) {
	homes, err := HomeFolders()
	if err != nil {
		return homeGuard{}, err
	}
	guard := homeGuard{homes: homes, above: map[fileID]bool{}}
	for _, home := range homes {
		above, err := ancestry(home)
		if err != nil {
			return homeGuard{}, err
		}
		for _, id := range above {
			guard.above[id] = true
		}
	}
	return guard, nil
}

// check returns the identity of the folder at path. It fails with
// errShowsHome when that folder is a home folder or holds one, and with
// the lookup's error when it cannot be identified.
func (guard homeGuard) check(path string) (fileID, error) {
	if slices.ContainsFunc(guard.homes, func(home string) bool { return within(path, home) }) {
		return fileID{}, errShowsHome
	}
	id, _, err := identify(path)
	if err != nil {
		return fileID{}, err
	}
	if guard.above[id] {
		return fileID{}, errShowsHome
	}
	return id, nil
}

// checkGrants refuses a run when a read-only folder, or a folder that every
// sandbox reads, would show a home folder whole, or when either cannot be
// compared with the home folders. It returns the identities of readOnly,
// which the run grants only while they still match.
func checkGrants(readOnly []string) ([]fileID, error) {
	guard, err := newHomeGuard()
	switch {
	case errors.Is(err, errRelativeHome) || errors.Is(err, errNoHome):
		return nil, unavailable("%v, so the folders the sandbox reads cannot be checked against it", err)
	case err != nil:
		return nil, unavailable("the home folder could not be identified (%v)", withoutPath(err))
	}
	for _, path := range fixedGrants() {
		_, err := guard.check(path)
		switch {
		case errors.Is(err, errShowsHome):
			return nil, unavailable("a system folder that every sandbox reads holds the home folder")
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return nil, unavailable("a system folder that every sandbox reads could not be compared with the home folder (%v)", withoutPath(err))
		}
	}
	ids := make([]fileID, len(readOnly))
	for index, path := range readOnly {
		id, err := guard.check(path)
		switch {
		case errors.Is(err, errShowsHome):
			return nil, unavailable("a toolchain folder would show the whole home folder")
		case err != nil:
			return nil, unavailable("a toolchain folder could not be compared with the home folder (%v)", withoutPath(err))
		}
		ids[index] = id
	}
	return ids, nil
}

// withoutPath is err without the path it names, so a message cannot carry
// a spelling of the home folder.
func withoutPath(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}
