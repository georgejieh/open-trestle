package tui

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// textBox is a multi-line text field of at most limit bytes. cursor is a byte
// offset into text, always between two characters as they show on the screen.
type textBox struct {
	text   string
	cursor int
	limit  int
}

// insert adds typed or pasted text at the cursor. It leaves out control
// characters and invisible format characters, and reports false when the
// limit cut the text.
func (b *textBox) insert(text string) bool {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	var added strings.Builder
	whole := true
	for _, character := range text {
		joiner := character == '‌' || character == '‍'
		if character != '\n' && character != '\t' && !joiner && (unicode.IsControl(character) || unicode.In(character, unicode.Cf)) {
			continue
		}
		if len(b.text)+added.Len()+len(string(character)) > b.limit {
			whole = false
			break
		}
		added.WriteRune(character)
	}
	b.text = b.text[:b.cursor] + added.String() + b.text[b.cursor:]
	b.cursor += added.Len()
	// A combining mark joins the character before it, so the cursor may have
	// to move past the rest of that character.
	b.cursor = b.boundary(b.cursor)
	return whole
}

func (b *textBox) set(text string) {
	b.text, b.cursor = "", 0
	b.insert(text)
}

// key handles an editing key in a box width cells wide and reports whether
// it was one.
func (b *textBox) key(msg tea.KeyPressMsg, width int) bool {
	switch msg.String() {
	case "left":
		b.cursor = b.before(b.cursor)
	case "right":
		b.cursor = b.boundary(b.cursor + 1)
	case "up":
		b.vertical(-1, width)
	case "down":
		b.vertical(1, width)
	case "home", "ctrl+a":
		b.cursor = strings.LastIndex(b.text[:b.cursor], "\n") + 1
	case "end", "ctrl+e":
		if next := strings.Index(b.text[b.cursor:], "\n"); next >= 0 {
			b.cursor += next
		} else {
			b.cursor = len(b.text)
		}
	case "backspace":
		b.remove(b.before(b.cursor), b.cursor)
	case "delete":
		b.remove(b.cursor, b.boundary(b.cursor+1))
	case "ctrl+w":
		before := strings.TrimRightFunc(b.text[:b.cursor], unicode.IsSpace)
		b.remove(b.boundary(strings.LastIndexFunc(before, unicode.IsSpace)+1), b.cursor)
	case "ctrl+u":
		b.text, b.cursor = "", 0
	default:
		return false
	}
	return true
}

func (b *textBox) remove(from, to int) {
	b.text = b.text[:from] + b.text[to:]
	b.cursor = b.boundary(from)
}

// boundary is the first place between two characters at or after offset.
func (b *textBox) boundary(offset int) int {
	at := 0
	for at < offset && at < len(b.text) {
		cluster, _ := ansi.FirstGraphemeCluster(b.text[at:], ansi.GraphemeWidth)
		at += len(cluster)
	}
	return at
}

// before is the last place between two characters before offset.
func (b *textBox) before(offset int) int {
	at, last := 0, 0
	for at < offset && at < len(b.text) {
		last = at
		cluster, _ := ansi.FirstGraphemeCluster(b.text[at:], ansi.GraphemeWidth)
		at += len(cluster)
	}
	return last
}

// boxCell is one character of a line: what shows, its width and its offset.
type boxCell struct {
	text      string
	width, at int
}

type boxLine struct {
	start int
	cells []boxCell
}

func (l boxLine) width() int {
	total := 0
	for _, cell := range l.cells {
		total += cell.width
	}
	return total
}

// lines wraps the text at width cells, at a space where there is one, and
// leaves one cell for the cursor at the end of a line.
func (b *textBox) lines(width int) []boxLine {
	room := max(width-1, 2)
	lines := []boxLine{{}}
	for at := 0; at < len(b.text); {
		cluster, cells := ansi.FirstGraphemeCluster(b.text[at:], ansi.GraphemeWidth)
		next := at + len(cluster)
		line := &lines[len(lines)-1]
		if cluster == "\n" {
			lines = append(lines, boxLine{start: next})
			at = next
			continue
		}
		if cluster == "\t" {
			cluster, cells = "    ", 4
		}
		if line.width()+cells > room && len(line.cells) > 0 {
			split := len(line.cells)
			for cluster != " " && split > 0 && line.cells[split-1].text != " " {
				split--
			}
			if split == 0 {
				split = len(line.cells)
			}
			moved := append([]boxCell(nil), line.cells[split:]...)
			line.cells = line.cells[:split]
			start := at
			if len(moved) > 0 {
				start = moved[0].at
			}
			lines = append(lines, boxLine{start: start, cells: moved})
			line = &lines[len(lines)-1]
		}
		line.cells = append(line.cells, boxCell{text: cluster, width: cells, at: at})
		at = next
	}
	return lines
}

// view is the wrapped text and the cursor's row and column in it.
func (b *textBox) view(width int) (out []string, row, column int) {
	for index, line := range b.lines(width) {
		var text strings.Builder
		if line.start <= b.cursor {
			row, column = index, 0
		}
		for _, cell := range line.cells {
			text.WriteString(cell.text)
			if row == index && cell.at < b.cursor {
				column += cell.width
			}
		}
		out = append(out, text.String())
	}
	return out, row, min(column, max(width-1, 0))
}

// vertical moves the cursor by a line, to the nearest column.
func (b *textBox) vertical(step, width int) {
	lines := b.lines(width)
	_, row, column := b.view(width)
	target := row + step
	if target < 0 || target >= len(lines) {
		return
	}
	line := lines[target]
	b.cursor = line.start
	passed := 0
	for _, cell := range line.cells {
		if passed+cell.width > column {
			return
		}
		passed += cell.width
		b.cursor = cell.at
		b.cursor = b.boundary(cell.at + 1)
	}
	// The place after a wrapped line's last character belongs to the next
	// line.
	if target+1 < len(lines) && b.cursor == lines[target+1].start {
		b.cursor = b.before(b.cursor)
	}
}
