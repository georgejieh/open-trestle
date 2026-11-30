// Package brand draws the Open Trestle mark in a terminal: a span resting on
// two piers, with the gap under the span and between the piers forming a T.
package brand

import "strings"

// Part is the piece of the mark a cell belongs to.
type Part int

const (
	// Span is the span across the top, drawn in the accent color.
	Span Part = iota
	// LeftPier keeps the terminal's own text color.
	LeftPier
	// RightPier is drawn in the color of work in progress.
	RightPier
)

// Width is the number of columns of every line of the mark.
const Width = 12

// Mark is the mark in block characters, four rows of twelve columns. A
// terminal cell is about twice as tall as it is wide and each row holds two
// half-block rows, so the grid is 12 by 8 square units: the 1.5 to 1 width
// to height of the vector mark.
var Mark = [4]string{
	"▄██████████▄",
	" ▀▀      ▀▀ ",
	" ▄██    ██▄ ",
	"▄██▀    ▀██▄",
}

// spanRows is the number of rows of Mark that belong to the span.
const spanRows = 2

// ascii maps each block character to its ASCII form.
var ascii = strings.NewReplacer("█", "#", "▀", "'", "▄", ".")

// Lines returns the mark's lines, in ASCII characters when asciiOnly is set. Each
// run of cells of one part goes through paint, which may color it; spaces do
// not. paint may be nil for the mark without color.
func Lines(asciiOnly bool, paint func(Part, string) string) []string {
	lines := make([]string, len(Mark))
	for row, line := range Mark {
		var out strings.Builder
		cells := []rune(line)
		for start := 0; start < len(cells); {
			part, blank := partAt(row, start), cells[start] == ' '
			end := start + 1
			for end < len(cells) && (cells[end] == ' ') == blank && (blank || partAt(row, end) == part) {
				end++
			}
			text := string(cells[start:end])
			if asciiOnly {
				text = ascii.Replace(text)
			}
			if !blank && paint != nil {
				text = paint(part, text)
			}
			out.WriteString(text)
			start = end
		}
		lines[row] = out.String()
	}
	return lines
}

// partAt is the part of the cell at row and column.
func partAt(row, column int) Part {
	switch {
	case row < spanRows:
		return Span
	case column < Width/2:
		return LeftPier
	}
	return RightPier
}
