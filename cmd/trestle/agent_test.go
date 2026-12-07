package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/agentskill"
)

// agentFixture points the home folder and the repository at temporary folders
// and makes stdin a terminal.
func agentFixture(t *testing.T) (home, project string) {
	t.Helper()
	home, project = t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root, terminal := agentProjectRoot, updateTerminal
	agentProjectRoot = func(context.Context) (string, error) { return project, nil }
	updateTerminal = func(io.Reader) bool { return true }
	t.Cleanup(func() { agentProjectRoot, updateTerminal = root, terminal })
	return home, project
}

func runAgentWith(stdin string, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := runAgent(context.Background(), args, strings.NewReader(stdin), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func agentRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func agentWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAgentInstallClaudeWritesTheSkillIntoTheHome(t *testing.T) {
	home, _ := agentFixture(t)
	path := filepath.Join(home, ".claude", "skills", "open-trestle-review", "SKILL.md")
	code, out, errOut := runAgentWith("y\n", "install", "claude")
	want, _ := agentskill.Text("claude")
	if code != 0 || errOut != "" || agentRead(t, path) != want {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, initDisplayPath(path)) || !strings.Contains(out, "    # Open Trestle review") || !strings.Contains(out, "Wrote "+initDisplayPath(path)) {
		t.Fatalf("the output lacks the path, the text or the result:\n%s", out)
	}
	if strings.Contains(out, "agent rule file") {
		t.Fatalf("a user-level install warns about repository rule files:\n%s", out)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o644 {
		t.Fatalf("mode: %v %v", info, err)
	}
	if matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".open-trestle-*")); len(matches) != 0 {
		t.Fatalf("temporary files are left: %v", matches)
	}
}

func TestAgentInstallAgainChangesNothing(t *testing.T) {
	home, _ := agentFixture(t)
	path := filepath.Join(home, ".claude", "skills", "open-trestle-review", "SKILL.md")
	if code, out, _ := runAgentWith("y\n", "install", "claude"); code != 0 {
		t.Fatalf("first install: exit=%d %s", code, out)
	}
	code, out, errOut := runAgentWith("", "install", "claude")
	if code != 0 || errOut != "" || !strings.Contains(out, "already holds this text; nothing was changed.") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if _, err := os.Stat(path + ".new"); err == nil {
		t.Fatal("a .new file was written")
	}
}

func TestAgentInstallNeverReplacesADifferentFile(t *testing.T) {
	home, _ := agentFixture(t)
	path := filepath.Join(home, ".claude", "skills", "open-trestle-review", "SKILL.md")
	agentWrite(t, path, "my own skill\n")
	code, out, errOut := runAgentWith("y\n", "install", "claude")
	want, _ := agentskill.Text("claude")
	if code != 0 || errOut != "" || agentRead(t, path) != "my own skill\n" || agentRead(t, path+".new") != want {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "exists with other content") || !strings.Contains(out, initDisplayPath(path+".new")) {
		t.Fatalf("the output does not say where the text went:\n%s", out)
	}
}

func TestAgentInstallNeverReplacesAnExistingNewFile(t *testing.T) {
	home, _ := agentFixture(t)
	path := filepath.Join(home, ".claude", "skills", "open-trestle-review", "SKILL.md")
	agentWrite(t, path, "my own skill\n")
	agentWrite(t, path+".new", "my pending edits\n")
	code, out, errOut := runAgentWith("y\n", "install", "claude", "--yes")
	if code != 1 || agentRead(t, path) != "my own skill\n" || agentRead(t, path+".new") != "my pending edits\n" {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(errOut, "both exist with other content") || !strings.Contains(errOut, "Nothing was written.") {
		t.Fatalf("the error does not say why nothing was written:\n%s", errOut)
	}
}

func TestAgentInstallTwiceBesideADifferentFileChangesNothing(t *testing.T) {
	home, _ := agentFixture(t)
	path := filepath.Join(home, ".claude", "skills", "open-trestle-review", "SKILL.md")
	agentWrite(t, path, "my own skill\n")
	want, _ := agentskill.Text("claude")
	for range 2 {
		code, out, errOut := runAgentWith("", "install", "claude", "--yes")
		if code != 0 || errOut != "" || agentRead(t, path) != "my own skill\n" || agentRead(t, path+".new") != want {
			t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errOut)
		}
	}
}

func TestWriteAgentFileNeverReplaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKILL.md")
	agentWrite(t, path, "already here\n")
	if err := writeAgentFile(path, "new text\n"); !errors.Is(err, fs.ErrExist) || agentRead(t, path) != "already here\n" {
		t.Fatalf("err=%v content=%q", err, agentRead(t, path))
	}
}

func TestAgentInstallProjectScopeWarnsAboutRuleFiles(t *testing.T) {
	home, project := agentFixture(t)
	path := filepath.Join(project, ".claude", "skills", "open-trestle-review", "SKILL.md")
	code, out, errOut := runAgentWith("y\n", "install", "claude", "--project")
	want, _ := agentskill.Text("claude")
	if code != 0 || errOut != "" || agentRead(t, path) != want {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "agent rule file. Later reviews read it and review it as code.") {
		t.Fatalf("no warning about rule files:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
		t.Fatal("the project scope wrote into the home folder")
	}
}

func TestAgentInstallCursorWritesTheProjectRule(t *testing.T) {
	home, project := agentFixture(t)
	path := filepath.Join(project, ".cursor", "rules", "open-trestle.mdc")
	code, out, errOut := runAgentWith("y\n", "install", "cursor")
	want, _ := agentskill.Text("cursor")
	if code != 0 || errOut != "" || agentRead(t, path) != want {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "agent rule file") {
		t.Fatalf("no warning about rule files:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".cursor")); err == nil {
		t.Fatal("cursor wrote into the home folder")
	}
}

func TestAgentInstallPrintsTheBlockForCodexAndGemini(t *testing.T) {
	home, project := agentFixture(t)
	for _, agent := range []string{"codex", "gemini"} {
		golden, err := os.ReadFile(filepath.Join("testdata", "agent-"+agent+".golden"))
		if err != nil {
			t.Fatal(err)
		}
		code, out, errOut := runAgentWith("", "install", agent)
		if code != 0 || errOut != "" || out != string(golden) {
			t.Fatalf("%s: exit=%d stderr=%q\n%s\nwant\n%s", agent, code, errOut, out, golden)
		}
	}
	for _, folder := range []string{home, project} {
		if entries, _ := os.ReadDir(folder); len(entries) != 0 {
			t.Fatalf("%s holds %d entries after printing", folder, len(entries))
		}
	}
}

func TestAgentInstallDeclinedWritesNothing(t *testing.T) {
	home, _ := agentFixture(t)
	for _, answer := range []string{"n\n", "\n", ""} {
		code, out, errOut := runAgentWith(answer, "install", "claude")
		if code != 0 || errOut != "" || !strings.Contains(out, "Nothing was written.") {
			t.Fatalf("answer %q: exit=%d stdout=%q stderr=%q", answer, code, out, errOut)
		}
		if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
			t.Fatalf("answer %q wrote a folder", answer)
		}
	}
}

func TestAgentInstallWithoutATerminalNeedsYes(t *testing.T) {
	home, _ := agentFixture(t)
	updateTerminal = func(io.Reader) bool { return false }
	code, out, errOut := runAgentWith("y\n", "install", "claude")
	if code != 2 || out != "" || !strings.Contains(errOut, "pass --yes. Nothing was written.") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if code, out, errOut := runAgentWith("", "install", "claude", "--yes"); code != 0 {
		t.Fatalf("--yes: exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "open-trestle-review", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}

func TestAgentRemoveDeletesOnlyOurText(t *testing.T) {
	home, project := agentFixture(t)
	if code, out, _ := runAgentWith("", "install", "claude", "--yes"); code != 0 {
		t.Fatalf("install: %d %s", code, out)
	}
	folder := filepath.Join(home, ".claude", "skills", "open-trestle-review")
	code, out, errOut := runAgentWith("", "remove", "claude")
	if code != 0 || errOut != "" || !strings.Contains(out, "Removed ") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if _, err := os.Stat(folder); err == nil {
		t.Fatal("the empty skill folder is left")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills")); err != nil {
		t.Fatalf("the skills folder was removed: %v", err)
	}
	// Cursor's rules folder is shared, so it stays.
	if code, out, _ := runAgentWith("", "install", "cursor", "--yes"); code != 0 {
		t.Fatalf("install cursor: %d %s", code, out)
	}
	other := filepath.Join(project, ".cursor", "rules", "mine.mdc")
	agentWrite(t, other, "mine\n")
	if code, out, _ := runAgentWith("", "remove", "cursor"); code != 0 || !strings.Contains(out, "Removed ") {
		t.Fatalf("remove cursor: %d %s", code, out)
	}
	if agentRead(t, other) != "mine\n" {
		t.Fatal("another rule was changed")
	}
	if _, err := os.Stat(filepath.Join(project, ".cursor", "rules", "open-trestle.mdc")); err == nil {
		t.Fatal("the cursor rule is left")
	}
}

func TestAgentRemoveLeavesAChangedFile(t *testing.T) {
	home, _ := agentFixture(t)
	path := filepath.Join(home, ".claude", "skills", "open-trestle-review", "SKILL.md")
	text, _ := agentskill.Text("claude")
	agentWrite(t, path, text+"my addition\n")
	code, out, errOut := runAgentWith("", "remove", "claude")
	if code != 0 || errOut != "" || !strings.Contains(out, "was changed since trestle wrote it, so it was left in place") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if agentRead(t, path) != text+"my addition\n" {
		t.Fatal("the changed file was touched")
	}
}

func TestAgentRemoveWithNoFileChangesNothing(t *testing.T) {
	agentFixture(t)
	code, out, errOut := runAgentWith("", "remove", "claude", "--project")
	if code != 0 || errOut != "" || !strings.Contains(out, "nothing was changed.") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestAgentUsageErrors(t *testing.T) {
	agentFixture(t)
	for _, args := range [][]string{
		{},
		{"update", "claude"},
		{"install"},
		{"install", "emacs"},
		{"install", "claude", "cursor"},
		{"install", "codex", "--project"},
		{"install", "claude", "--bogus"},
		{"remove", "codex"},
		{"remove", "claude", "--yes"},
	} {
		code, out, errOut := runAgentWith("", args...)
		if code != 2 || out != "" || !strings.HasPrefix(errOut, "trestle agent: ") || !strings.Contains(errOut, "usage: trestle agent install") {
			t.Fatalf("%v: exit=%d stdout=%q stderr=%q", args, code, out, errOut)
		}
	}
}

func TestAgentHelpIsOnStandardOutput(t *testing.T) {
	var usage bytes.Buffer
	writeAgentUsage(&usage)
	for _, args := range [][]string{{"agent", "--help"}, {"agent", "install", "--help"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 0 || stderr.Len() != 0 || stdout.String() != usage.String() {
			t.Fatalf("%v: exit=%d stdout=%q stderr=%q", args, code, stdout.String(), stderr.String())
		}
	}
}
