package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/internal/agentskill"
)

// `trestle agent install` puts a skill into a coding agent that tells it when
// and how to run `trestle review --uncommitted --format brief` and act on the
// brief. It shows the file and asks before writing, never replaces a file
// that has other content (the new text goes beside it as NAME.new), and
// `trestle agent remove` deletes only a file with exactly the text it wrote.

const (
	agentSkillFolder = "open-trestle-review"
	agentCursorRule  = "open-trestle.mdc"
)

// agentProjectRoot is the repository the project scope writes into. Tests
// replace it.
var agentProjectRoot = findRepositoryCheckout

// agentInstructionFiles are the instruction file of Codex and Gemini CLI and
// the user-level path of each.
var agentInstructionFiles = map[string][2]string{
	"codex":  {"AGENTS.md", "~/.codex/AGENTS.md"},
	"gemini": {"GEMINI.md", "~/.gemini/GEMINI.md"},
}

func writeAgentUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: trestle agent install claude|cursor|codex|gemini [--project] [--yes]")
	fmt.Fprintln(w, "       trestle agent remove claude|cursor [--project]")
	fmt.Fprintln(w, "       install a skill that has your coding agent run trestle review and act on the brief; see docs/agent-skill.md")
	fmt.Fprintln(w, "       claude: ~/.claude/skills, or --project for .claude/skills in this repository; cursor: .cursor/rules in this repository")
	fmt.Fprintln(w, "       codex, gemini: print a block to paste into AGENTS.md or GEMINI.md; nothing is written")
	fmt.Fprintln(w, "       --yes: write without asking")
}

func agentUsageError(stderr io.Writer, message string) int {
	fmt.Fprintln(stderr, "trestle agent: "+message)
	writeAgentUsage(stderr)
	return 2
}

// runAgent is `trestle agent`.
func runAgent(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "install" && args[0] != "remove" {
		return agentUsageError(stderr, "give install or remove.")
	}
	verb := args[0]
	var project, yes bool
	flags := flag.NewFlagSet("trestle agent "+verb, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&project, "project", false, "project")
	if verb == "install" {
		flags.BoolVar(&yes, "yes", false, "yes")
	}
	var names []string
	rest := args[1:]
	for {
		if err := flags.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				writeAgentUsage(stdout)
				return 0
			}
			return agentUsageError(stderr, err.Error())
		}
		if flags.NArg() == 0 {
			break
		}
		names = append(names, flags.Arg(0))
		rest = flags.Args()[1:]
	}
	if len(names) != 1 {
		return agentUsageError(stderr, "give one agent name.")
	}
	agent := names[0]
	if _, ok := agentskill.Text(agent); !ok || verb == "remove" && agent != "claude" && agent != "cursor" {
		return agentUsageError(stderr, fmt.Sprintf("%q is not an agent that trestle agent %s supports.", agent, verb))
	}
	if project && agent != "claude" && agent != "cursor" {
		return agentUsageError(stderr, "--project applies to claude and cursor only.")
	}
	if verb == "remove" {
		return agentRemove(ctx, agent, project, stdout, stderr)
	}
	if files, ok := agentInstructionFiles[agent]; ok {
		return agentPrintBlock(agent, files, stdout)
	}
	return agentInstall(ctx, agent, project, yes, stdin, stdout, stderr)
}

// agentPrintBlock prints the text to paste into the agent's instruction file.
func agentPrintBlock(agent string, files [2]string, stdout io.Writer) int {
	text, _ := agentskill.Text(agent)
	fmt.Fprintf(stdout, "Add this to %s in your repository, or to %s for all your repositories. Nothing was written.\n\n%s", files[0], files[1], text)
	return 0
}

// agentTarget is the file the skill or rule lives in.
func agentTarget(ctx context.Context, agent string, project bool) (string, error) {
	if agent == "claude" && !project {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", errors.New("the home folder cannot be found (set HOME).")
		}
		return filepath.Join(home, ".claude", "skills", agentSkillFolder, "SKILL.md"), nil
	}
	root, err := agentProjectRoot(ctx)
	if err != nil {
		return "", errors.New("this folder is not inside a Git checkout, or git is not installed.")
	}
	if agent == "claude" {
		return filepath.Join(root, ".claude", "skills", agentSkillFolder, "SKILL.md"), nil
	}
	return filepath.Join(root, ".cursor", "rules", agentCursorRule), nil
}

// agentInProject reports a target that lives in the repository.
func agentInProject(agent string, project bool) bool {
	return agent == "cursor" || project
}

// readAgentFile returns the content of the file at path and whether anything
// is there. Something that is not a regular file counts as present with
// other content.
func readAgentFile(path string) (string, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !info.Mode().IsRegular() {
		return "", true, nil
	}
	data, err := os.ReadFile(path)
	return string(data), true, err
}

// writeAgentFile creates path with text. It fails when something is already
// at path, so it never replaces a file that appeared after the caller looked.
func writeAgentFile(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = file.WriteString(text)
	if err == nil {
		err = file.Chmod(0o644)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

func agentInstall(ctx context.Context, agent string, project, yes bool, stdin io.Reader, stdout, stderr io.Writer) int {
	path, err := agentTarget(ctx, agent, project)
	if err != nil {
		return commandFail(stderr, 2, "agent", err.Error()+" Nothing was written.")
	}
	text, _ := agentskill.Text(agent)
	existing, present, err := readAgentFile(path)
	if err != nil {
		return commandFail(stderr, 1, "agent", fmt.Sprintf("%s cannot be read (%v). Nothing was written.", initDisplayPath(path), err))
	}
	p := newOutPrinter(ctx, stdout)
	if present && existing == text {
		p.note(p.ok, initDisplayPath(path)+" already holds this text; nothing was changed.")
		return 0
	}
	if !yes && !updateTerminal(stdin) {
		return commandFail(stderr, 2, "agent", "installing needs your confirmation: run trestle agent install in a terminal, or pass --yes. Nothing was written.")
	}
	target := path
	if present {
		target = path + ".new"
		pending, taken, err := readAgentFile(target)
		if err != nil {
			return commandFail(stderr, 1, "agent", fmt.Sprintf("%s cannot be read (%v). Nothing was written.", initDisplayPath(target), err))
		}
		if taken && pending == text {
			p.note(p.ok, initDisplayPath(path)+" exists with other content, and "+initDisplayPath(target)+" already holds this text; nothing was changed.")
			p.note(p.optional, "Compare the two and keep the one you want.")
			return 0
		}
		if taken {
			return commandFail(stderr, 1, "agent", fmt.Sprintf("%s and %s both exist with other content, and trestle never replaces them. Move or delete %s, then run the command again. Nothing was written.", initDisplayPath(path), initDisplayPath(target), initDisplayPath(target)))
		}
		p.note(p.wait, initDisplayPath(path)+" exists with other content, and trestle never replaces it. The new text goes beside it in "+initDisplayPath(target)+".")
	}
	p.note(p.optional, "File: "+initDisplayPath(target))
	if agentInProject(agent, project) {
		p.note(p.wait, "A file under .claude/ or .cursor/rules/ in the repository is an agent rule file. Later reviews read it and review it as code.")
	}
	fmt.Fprintln(stdout)
	for _, line := range strings.SplitAfter(strings.TrimSuffix(text, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			fmt.Fprintln(stdout)
		} else {
			fmt.Fprint(stdout, "    "+line)
		}
	}
	fmt.Fprintln(stdout)
	if !yes && !agentConfirm(ctx, stdin, stdout) {
		p.note(p.optional, "Nothing was written.")
		return 0
	}
	if err := writeAgentFile(target, text); err != nil {
		return commandFail(stderr, 1, "agent", fmt.Sprintf("%s could not be written (%v).", initDisplayPath(target), err))
	}
	p.note(p.ok, "Wrote "+initDisplayPath(target)+".")
	if present {
		p.note(p.optional, "Compare it with "+initDisplayPath(path)+" and keep the one you want.")
	}
	return 0
}

// agentConfirm asks before writing. Only y or yes writes.
func agentConfirm(ctx context.Context, stdin io.Reader, stdout io.Writer) bool {
	style := newInitStyle(stdout, false)
	for range initMaxTries {
		fmt.Fprint(stdout, style.paint(initTonePrompt, "  Write this file? (y/N): "))
		answer := strings.ToLower(homeReadChoice(ctx, stdin))
		fmt.Fprintln(stdout)
		switch answer {
		case "y", "yes":
			return true
		case "", "n", "no", "q":
			return false
		}
		fmt.Fprintln(stdout, "    Please answer y or n.")
	}
	return false
}

func agentRemove(ctx context.Context, agent string, project bool, stdout, stderr io.Writer) int {
	path, err := agentTarget(ctx, agent, project)
	if err != nil {
		return commandFail(stderr, 2, "agent", err.Error()+" Nothing was changed.")
	}
	existing, present, err := readAgentFile(path)
	if err != nil {
		return commandFail(stderr, 1, "agent", fmt.Sprintf("%s cannot be read (%v). Nothing was changed.", initDisplayPath(path), err))
	}
	p := newOutPrinter(ctx, stdout)
	switch {
	case !present:
		p.note(p.optional, "There is no file at "+initDisplayPath(path)+"; nothing was changed.")
		return 0
	case !slices.Contains(agentskill.Shipped(agent), existing):
		p.note(p.wait, initDisplayPath(path)+" was changed since trestle wrote it, so it was left in place. Delete it yourself if you no longer want it.")
		return 0
	}
	if err := os.Remove(path); err != nil {
		return commandFail(stderr, 1, "agent", fmt.Sprintf("%s could not be removed (%v).", initDisplayPath(path), err))
	}
	if dir := filepath.Dir(path); filepath.Base(dir) == agentSkillFolder {
		_ = os.Remove(dir)
	}
	p.note(p.ok, "Removed "+initDisplayPath(path)+".")
	return 0
}
