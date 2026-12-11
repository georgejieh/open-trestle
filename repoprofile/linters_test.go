package repoprofile

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/georgejieh/da-yu/repoindex"
)

// linters reads one commit of configuration files at the root; a nil
// content is a file that could not be read.
func linters(files map[string]*string) []string {
	var entries []repoindex.FileEntry
	contents := map[string][]byte{}
	for p, text := range files {
		entries = append(entries, entry(p, repoindex.RoleConfig, ""))
		if text != nil {
			contents[p] = []byte(*text)
		}
	}
	out := []string{}
	for _, l := range DetectConventions(ConventionInput{Files: entries, Contents: contents}).Linters {
		out = append(out, fmt.Sprintf("%s %s %s %v %d", l.Path, l.Tool, l.Status, l.Rules, l.RulesNotListed))
	}
	return out
}

func text(s string) *string { return &s }

func TestLinterRulesOfNormalFiles(t *testing.T) {
	got := linters(map[string]*string{
		".flake8":          text("[flake8]\nmax-line-length = 100\nselect = E,W\nextend_select =\n    # bugbear\n    B950,\n    C4\nignore = E501\n"),
		"setup.cfg":        text("[metadata]\nname = app\n\n[flake8]\nselect = E9, F63\n"),
		"tox.ini":          text("[tox]\nenvlist = py312\n"),
		"ruff.toml":        text("line-length = 100\n\n[lint]\nselect = [\"E\", \"F\"]  # base\nextend-select = [\n  \"B\",\n  # bugbear\n  'UP',\n]\nignore = [\"E501\"]\n"),
		"pyproject.toml":   text("[project]\nname = \"app\"\ndependencies = [\"requests\"]\n\n[tool.ruff]\nextend-select = [\"I\"]\n\n[tool.ruff.lint]\nselect = [\"S\"]\n"),
		"staticcheck.conf": text("checks = [\"all\", \"-ST1000\", \"inherit\", \"ST1*\"]\ninitialisms = [\"ID\"]\n"),
		".eslintrc.json": text("{\n  // comments are allowed\n  \"extends\": \"eslint:recommended\",\n  \"settings\": {\"url\": \"http://example.test/*x*/\"},\n" +
			"  /* block */\n  \"rules\": {\n    \"no-console\": \"warn\",\n    \"eqeqeq\": [\"error\", \"always\"],\n    \"no-var\": 2,\n    \"semi\": \"off\",\n" +
			"    \"quotes\": [0, \"double\"],\n    \"curly\": [],\n    \"evil\\u001b[31m\": \"error\"\n  }\n}\n"),
		".eslintrc.yml":    text("extends: eslint:recommended\nrules:\n  no-console: warn\n  eqeqeq: [error, always]\n  semi: off\n  '@typescript-eslint/no-unused-vars': 2\n"),
		"eslint.config.js": text("export default [{ rules: { semi: 'error' } }]\n"),
	})
	want := []string{
		".eslintrc.json eslint read [eslint:eqeqeq eslint:no-console eslint:no-var] 0",
		".eslintrc.yml eslint read [eslint:@typescript-eslint/no-unused-vars eslint:eqeqeq eslint:no-console] 0",
		".flake8 flake8 read [flake8:B950 flake8:C4 flake8:E flake8:W] 0",
		"eslint.config.js eslint not_parsed [] 0",
		"pyproject.toml ruff read [ruff:I ruff:S] 0",
		"ruff.toml ruff read [ruff:B ruff:E ruff:F ruff:UP] 0",
		"setup.cfg flake8 read [flake8:E9 flake8:F63] 0",
		"staticcheck.conf staticcheck read [staticcheck:ST1* staticcheck:all] 0",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("linters =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// dedicatedLinterFiles are the configuration files that are listed
// whatever they hold, one of each format.
var dedicatedLinterFiles = []string{".flake8", "ruff.toml", "staticcheck.conf", ".eslintrc", ".eslintrc.json", ".eslintrc.yaml"}

func TestLinterFilesEmptyOrUnreadable(t *testing.T) {
	oversized := strings.Repeat("#", MaxFileBytes+1)
	for _, name := range dedicatedLinterFiles {
		// An empty file is an empty configuration, except that it is not
		// JSON.
		empty := "read"
		if name == ".eslintrc.json" {
			empty = "not_read"
		}
		for content, status := range map[*string]string{text(""): empty, nil: "not_read", &oversized: "not_read"} {
			if got, want := linters(map[string]*string{name: content}), []string{fmt.Sprintf("%s %s %s [] 0", name, linterFiles[name], status)}; !reflect.DeepEqual(got, want) {
				t.Errorf("%s: linters = %v, want %v", name, got, want)
			}
		}
	}
	for _, name := range []string{"setup.cfg", "tox.ini", "pyproject.toml"} {
		for _, content := range []*string{text(""), nil, &oversized, text("[other]\nselect = E\n")} {
			if got := linters(map[string]*string{name: content}); len(got) != 0 {
				t.Errorf("%s without its linter section is listed: %v", name, got)
			}
		}
	}
	if got := linters(map[string]*string{".eslintrc.cjs": nil}); !reflect.DeepEqual(got, []string{".eslintrc.cjs eslint not_parsed [] 0"}) {
		t.Errorf("an unreadable JavaScript configuration = %v", got)
	}
}

func TestLinterFilesDeeplyNested(t *testing.T) {
	var yaml strings.Builder
	yaml.WriteString("rules:\n")
	for depth := 1; depth <= 500; depth++ {
		yaml.WriteString(strings.Repeat(" ", depth) + "a:\n")
	}
	for name, c := range map[string]struct{ content, status string }{
		".flake8":          {strings.Repeat("[", 900) + "\n", "read"},
		"ruff.toml":        {"select = " + strings.Repeat("[", 900) + "\n", "not_read"},
		"staticcheck.conf": {"checks = [\n" + strings.Repeat("[", 900) + "\n", "not_read"},
		".eslintrc.json":   {`{"rules": {"semi": ` + strings.Repeat("[", 20_000) + strings.Repeat("]", 20_000) + `}}`, "not_read"},
		".eslintrc":        {`{"rules": {"semi": ` + strings.Repeat(`{"a":`, 5_000) + "1" + strings.Repeat("}", 5_000) + `}}`, "read"},
		".eslintrc.yaml":   {yaml.String(), "read"},
		".eslintrc.yml":    {"rules: " + strings.Repeat("[", 50_000) + strings.Repeat("]", 50_000) + "\n", "read"},
	} {
		if got, want := linters(map[string]*string{name: &c.content}), []string{fmt.Sprintf("%s %s %s [] 0", name, linterFiles[name], c.status)}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: linters = %v, want %v", name, got, want)
		}
	}
}

func TestLinterFilesGarbage(t *testing.T) {
	binary := "\x00\xff\xfe garbage"
	for _, name := range dedicatedLinterFiles {
		if got, want := linters(map[string]*string{name: &binary}), []string{fmt.Sprintf("%s %s not_read [] 0", name, linterFiles[name])}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: linters = %v, want %v", name, got, want)
		}
	}
	for name, content := range map[string]string{
		".flake8":          "just some words\n[flake8]\nselect = E\n",
		"setup.cfg":        "[flake8]\nselect = E\nnot a key\n",
		"tox.ini":          "[flake8]\n  E501\nselect\n",
		"ruff.toml":        "select = \"E\"\n",
		"pyproject.toml":   "[tool.ruff]\nselect = [\"E\", 501]\n",
		"staticcheck.conf": "checks = [\"all\"\n",
		".ruff.toml":       "select = [\"E\" \"F\"]\n",
		".eslintrc":        "{ \"rules\": ",
		".eslintrc.json":   "[\"rules\"]",
		".eslintrc.yaml":   "just some words\n",
	} {
		if got, want := linters(map[string]*string{name: &content}), []string{fmt.Sprintf("%s %s not_read [] 0", name, linterFiles[name])}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: linters = %v, want %v", name, got, want)
		}
	}
}

// A rule a file selects and excludes by the same name is not listed; an
// exclusion by prefix or wildcard is not resolved. The ruff lint table
// takes the place of the same option at the top.
func TestLinterExclusionsAndRuffPrecedence(t *testing.T) {
	for name, c := range map[string]struct{ content, want string }{
		".flake8":          {"[flake8]\nselect = E,W,F401\nextend_ignore = F401,W5\n", "[flake8:E flake8:W]"},
		"setup.cfg":        {"[flake8]\nselect = E9,F63#syntax\nignore = E\n", "[flake8:E9]"},
		"ruff.toml":        {"select = [\"E\"]\nextend-select = [\"UP\"]\n\n[lint]\nselect = [\"F401\", \"F\"]\nignore = [\"F401\", \"F8\"]\n", "[ruff:F ruff:UP]"},
		"pyproject.toml":   {"[tool.ruff]\nselect = [\"E\"]\n\n[tool.ruff.lint]\nselect = []\nextend-select = [\"B\"]\n", "[ruff:B]"},
		"staticcheck.conf": {"checks = [\"all\", \"ST1000\", \"-ST1000\", \"-ST1*\"]\n", "[staticcheck:all]"},
	} {
		got := linters(map[string]*string{name: &c.content})
		if want := []string{fmt.Sprintf("%s %s read %s 0", name, linterFiles[name], c.want)}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: linters = %v, want %v", name, got, want)
		}
	}
}
