package repoarch

import (
	"path"
	"strings"
)

// IgnorePath is the file whose patterns remove paths from the map. It is
// read from the commit the map describes, at the repository root only.
const IgnorePath = ".trestle/ignore"

// ignoreFile holds the rules of an ignore file and remembers which
// directories they remove.
type ignoreFile struct {
	rules []pattern
	dirs  map[string]bool
	work  *work
}

// parseIgnore reads an ignore file. It reports whether it skipped a line it
// does not support or rules past the limit.
func parseIgnore(content []byte, maxRules int, w *work) (*ignoreFile, bool, bool) {
	f := &ignoreFile{dirs: map[string]bool{}, work: w}
	skipped, cut := false, false
	for _, line := range strings.Split(string(content), "\n") {
		text := patternLine(line)
		if text == "" {
			continue
		}
		p, ok := parsePattern(text)
		switch {
		case !ok:
			skipped = true
		case len(f.rules) == maxRules:
			cut = true
		default:
			f.rules = append(f.rules, p)
		}
	}
	return f, skipped, cut
}

// ignored reports whether a file is removed: a directory above it is, or
// the last rule that matches it does not negate. As in Git, a file under a
// removed directory cannot be put back.
func (f *ignoreFile) ignored(filePath string) bool {
	if f == nil || len(f.rules) == 0 {
		return false
	}
	if dir := path.Dir(filePath); dir != "." && f.dirIgnored(dir) {
		return true
	}
	return f.excluded(filePath, false)
}

func (f *ignoreFile) dirIgnored(dir string) bool {
	if v, ok := f.dirs[dir]; ok {
		return v
	}
	parent := path.Dir(dir)
	v := parent != "." && f.dirIgnored(parent) || f.excluded(dir, true)
	f.dirs[dir] = v
	return v
}

func (f *ignoreFile) excluded(p string, dir bool) bool {
	if !f.work.spend(len(f.rules)) {
		return false
	}
	segments := strings.Split(p, "/")
	out := false
	for _, r := range f.rules {
		if r.match(segments, dir) {
			out = !r.negate
		}
	}
	return out
}
