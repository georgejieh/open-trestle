package repochecks

import (
	"slices"
	"strings"
	"testing"
)

// Each linter of a file kind runs for real on a change that adds one defect
// of its kind, and reports that defect as new.
func TestEndToEndFileKindLinters(t *testing.T) {
	for _, c := range []struct {
		name, check, file string
		shared            map[string]string
		base, head, want  string
	}{
		{name: "actionlint", check: "actionlint", file: ".github/workflows/ci.yml",
			base: "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n",
			head: "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    needs: absent\n    steps:\n      - run: echo ok\n",
			want: "absent"},
		{name: "hadolint", check: "hadolint", file: "Dockerfile",
			base: "FROM alpine:3.20\nCMD [\"true\"]\n",
			head: "FROM alpine:latest\nCMD [\"true\"]\n",
			want: "DL3007"},
		{name: "shellcheck", check: "shellcheck", file: "scripts/clean.sh",
			base: "#!/bin/sh\necho clean\n",
			head: "#!/bin/sh\nrm -rf \"$1\"/*\n",
			want: "SC2115"},
		{name: "sqlfluff", check: "sqlfluff lint", file: "queries/report.sql",
			shared: map[string]string{".sqlfluff": "[sqlfluff]\ndialect = ansi\n"},
			base:   "SELECT a FROM t;\n",
			head:   "SELECT a from t;\n",
			want:   "CP01"},
		{name: "tflint", check: "tflint (in infra)", file: "infra/main.tf",
			base: "terraform {\n  required_version = \">= 1.0\"\n}\n",
			head: "terraform {\n  required_version = \">= 1.0\"\n}\n\nvariable \"unused\" {\n  type = string\n}\n",
			want: "unused"},
	} {
		t.Run(c.name, func(t *testing.T) {
			base, head := map[string]string{c.file: c.base}, map[string]string{c.file: c.head}
			for name, content := range c.shared {
				base[name], head[name] = content, content
			}
			results := endToEnd(t, base, head, []string{c.file})
			index := slices.IndexFunc(results, func(result Result) bool { return result.Name == c.check })
			if index < 0 {
				t.Fatalf("no %s check among %+v", c.check, results)
			}
			result := results[index]
			if !result.Ran && cannotRunHere(result.Reason) {
				t.Skipf("the check could not run here: %s", result.Reason)
			}
			if !result.Ran || !slices.ContainsFunc(result.NewFailures, func(failure string) bool { return strings.Contains(failure, c.want) }) {
				t.Fatalf("result %+v", result)
			}
		})
	}
}
