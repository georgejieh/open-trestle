package repoarch

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/repoindex"
)

// moduleInfoFile declares a Java module.
const moduleInfoFile = "module-info.java"

// maxModuleInfos bounds the module declarations a map reads, and
// maxJavaName the length of a name in one, in bytes.
const (
	maxModuleInfos = 1_000
	maxJavaName    = 1_024
)

// javaModule is a Java module declaration: its name, the directory of its
// module-info.java, which is its source root, and the packages it exports
// to every module (all) or to the modules it names (to).
type javaModule struct {
	name, dir string
	all       map[string]bool
	to        map[string][]string
}

// moduleInfoPaths returns the module declarations among the source files
// of a commit, at most maxModuleInfos, and whether there were more.
func moduleInfoPaths(files []repoindex.FileEntry, present map[string]bool) ([]string, bool) {
	var out []string
	for _, f := range files {
		if f.Role != repoindex.RoleSource || !present[f.Path] || path.Base(f.Path) != moduleInfoFile {
			continue
		}
		if len(out) == maxModuleInfos {
			return out, true
		}
		out = append(out, f.Path)
	}
	return out, false
}

// javaModules reads the declaration of each module that has one among its
// source files, the one nearest the module root when there are several.
func (b *builder) javaModules(members map[string]member, present map[string]bool) map[int]*javaModule {
	out := map[int]*javaModule{}
	paths, cut := moduleInfoPaths(b.in.Files, present)
	if cut {
		b.cut(ReasonModuleInfo)
	}
	for _, p := range paths {
		m, ok := members[p]
		if !ok || !m.source {
			continue
		}
		if known := out[m.module]; known != nil && strings.Count(known.dir, "/") <= strings.Count(path.Dir(p), "/") {
			continue
		}
		data, ok := b.content(p, ReasonModuleInfo)
		if !ok {
			continue
		}
		j, ok := parseModuleInfo(data)
		if !ok {
			b.cut(ReasonModuleInfo)
			continue
		}
		j.dir = path.Dir(p)
		out[m.module] = j
	}
	return out
}

// refuses returns the package of a directory of the module and the reason
// importer may not import it, or "" when the module exports the package to
// importer or the directory is not a package under the source root.
// importer is nil for a module without a declaration.
func (j *javaModule) refuses(importer *javaModule, dir string) (string, string) {
	if j == nil {
		return "", ""
	}
	rel, ok := strings.CutPrefix(dir, j.dir+"/")
	if j.dir == "." {
		rel, ok = dir, dir != "."
	}
	if !ok {
		return "", ""
	}
	pkg := strings.ReplaceAll(rel, "/", ".")
	switch {
	case j.all[pkg]:
		return pkg, ""
	case importer == nil:
		return pkg, fmt.Sprintf("module %s does not export %s", clip(j.name), clip(pkg))
	case slices.Contains(j.to[pkg], importer.name):
		return pkg, ""
	}
	return pkg, fmt.Sprintf("module %s does not export %s to %s", clip(j.name), clip(pkg), clip(importer.name))
}

// parseModuleInfo reads the name and the exports statements of a module
// declaration. It returns false when the content declares no module, its
// body has no end, or a name is longer than maxJavaName.
func parseModuleInfo(content []byte) (*javaModule, bool) {
	tokens, ok := javaNames(javaTokens(string(content)))
	if !ok {
		return nil, false
	}
	start := slices.Index(tokens, "module")
	if start < 0 || start+2 >= len(tokens) || !javaIdentifier(tokens[start+1]) || tokens[start+2] != "{" {
		return nil, false
	}
	j := &javaModule{name: tokens[start+1], all: map[string]bool{}, to: map[string][]string{}}
	var statement []string
	for _, t := range tokens[start+3:] {
		switch t {
		case "}":
			return j, true
		case ";":
			if len(statement) >= 2 && statement[0] == "exports" {
				j.export(statement[1:])
			}
			statement = statement[:0]
		default:
			statement = append(statement, t)
		}
	}
	return nil, false
}

// export records "pkg" or "pkg to a, b", the rest of an exports statement.
func (j *javaModule) export(rest []string) {
	pkg := rest[0]
	if len(rest) < 3 || rest[1] != "to" {
		j.all[pkg] = true
		return
	}
	for _, name := range rest[2:] {
		if name != "," {
			j.to[pkg] = append(j.to[pkg], name)
		}
	}
}

// javaTokens splits Java source into identifiers and single punctuation
// characters. It skips white space and comments, and gives each string or
// character literal as one token `"`.
func javaTokens(src string) []string {
	var out []string
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			i++
		case strings.HasPrefix(src[i:], "//"):
			end := strings.IndexByte(src[i:], '\n')
			if end < 0 {
				return out
			}
			i += end
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return out
			}
			i += end + 4
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(src) && src[j] != c && src[j] != '\n' {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			out = append(out, `"`)
			i = j + 1
		case javaIdentifierByte(c):
			j := i
			for j < len(src) && javaIdentifierByte(src[j]) {
				j++
			}
			out = append(out, src[i:j])
			i = j
		default:
			out = append(out, src[i:i+1])
			i++
		}
	}
	return out
}

// javaNames joins the qualified names of a token list, "a" "." "b" into
// "a.b". It returns false when a name is longer than maxJavaName.
func javaNames(tokens []string) ([]string, bool) {
	out := []string{}
	for i := 0; i < len(tokens); i++ {
		name := tokens[i]
		if javaIdentifier(name) {
			var parts strings.Builder
			parts.WriteString(name)
			for i+2 < len(tokens) && tokens[i+1] == "." && javaIdentifier(tokens[i+2]) && parts.Len() <= maxJavaName {
				parts.WriteString("." + tokens[i+2])
				i += 2
			}
			name = parts.String()
		}
		if len(name) > maxJavaName {
			return nil, false
		}
		out = append(out, name)
	}
	return out, true
}

func javaIdentifier(token string) bool { return token != "" && javaIdentifierByte(token[0]) }

// javaIdentifierByte reports a byte of an identifier; any byte of a
// character outside ASCII counts.
func javaIdentifierByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}
