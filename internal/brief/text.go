package brief

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// inline makes model or repository text one line of at most limit
// characters that cannot start a Markdown heading, list, quote, code span,
// link or HTML tag: line breaks and tabs become spaces, control characters
// and the characters # ` > [ ] < are removed, and a leading list marker is
// dropped.
func inline(text string, limit int) string {
	var out strings.Builder
	for _, character := range text {
		switch {
		case character == '\n' || character == '\r' || character == '\t':
			character = ' '
		case strings.ContainsRune("#`>[]<", character), unicode.IsControl(character), unicode.In(character, unicode.Cf):
			continue
		}
		out.WriteRune(character)
	}
	value := strings.Join(strings.Fields(out.String()), " ")
	for {
		trimmed := strings.TrimLeft(value, "-*+ ")
		if digits := strings.TrimLeft(trimmed, "0123456789"); len(digits) < len(trimmed) && (strings.HasPrefix(digits, ".") || strings.HasPrefix(digits, ")")) {
			trimmed = strings.TrimLeft(digits[1:], " ")
		}
		if trimmed == value {
			break
		}
		value = trimmed
	}
	if utf8.RuneCountInString(value) > limit {
		value = strings.TrimSpace(string([]rune(value)[:limit-3])) + "..."
	}
	return value
}

// quoted quotes text as a Markdown block quote, "> " before every line, so
// that no line of it can read as a heading, a list item or the brief's own
// text. Control characters other than tab become "?".
func quoted(text string) string {
	text = strings.Trim(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	var out strings.Builder
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(visible(line), " \t")
		if line == "" {
			out.WriteString(">\n")
			continue
		}
		out.WriteString("> " + line + "\n")
	}
	return out.String()
}

// codeSpan puts repository text on one line in a Markdown code span, fenced
// by more backticks than the text holds in a row.
func codeSpan(text string) string {
	text = strings.Map(func(character rune) rune {
		if unicode.IsControl(character) || unicode.In(character, unicode.Cf) {
			return '?'
		}
		return character
	}, text)
	longest, run := 0, 0
	for _, character := range text {
		if character == '`' {
			run++
			longest = max(longest, run)
			continue
		}
		run = 0
	}
	fence := strings.Repeat("`", longest+1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		text = " " + text + " "
	}
	return fence + text + fence
}

// visible replaces control characters other than tab with "?", so that a
// line cannot drive the terminal that shows the brief.
func visible(line string) string {
	return strings.Map(func(character rune) rune {
		if character != '\t' && (unicode.IsControl(character) || unicode.In(character, unicode.Cf)) {
			return '?'
		}
		return character
	}, line)
}

// indented indents every line of text by four spaces, as a Markdown code
// block.
func indented(text []byte) string {
	var out strings.Builder
	for _, line := range strings.Split(strings.TrimSuffix(string(text), "\n"), "\n") {
		if line != "" {
			out.WriteString("    " + line)
		}
		out.WriteString("\n")
	}
	return out.String()
}
