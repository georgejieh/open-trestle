// Package agentskill holds the text that `trestle agent install` puts into a
// coding agent: a skill for Claude Code, a rule for Cursor, and a block to
// paste into the instruction file of Codex or Gemini CLI.
package agentskill

import _ "embed"

const description = "Review uncommitted changes with Open Trestle and act on the findings. Use when a coding task is finished or the user asks for a code review."

//go:embed review.md
var review string

// Text is the text installed for agent ("claude", "cursor", "codex" or
// "gemini"), or false for another name.
func Text(agent string) (string, bool) {
	switch agent {
	case "claude":
		return "---\nname: open-trestle-review\ndescription: " + description + "\n---\n\n" + review, true
	case "cursor":
		return "---\ndescription: " + description + "\nalwaysApply: false\n---\n\n" + review, true
	case "codex", "gemini":
		return review, true
	}
	return "", false
}

// Shipped lists every text any release has installed for agent, so a file
// written by an older release is still recognised as ours.
func Shipped(agent string) []string {
	text, ok := Text(agent)
	if !ok {
		return nil
	}
	return []string{text}
}
