package brand

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Every line is Width single-column characters, so text can sit beside the
// mark and it centers by its width.
func TestMarkLinesShareOneWidth(t *testing.T) {
	for _, asciiOnly := range []bool{false, true} {
		for index, line := range Lines(asciiOnly, nil) {
			if count := utf8.RuneCountInString(line); count != Width {
				t.Fatalf("ascii %t: line %d is %d columns, want %d: %q", asciiOnly, index+1, count, Width, line)
			}
			for _, r := range line {
				if !strings.ContainsRune(" █▀▄#'.", r) {
					t.Fatalf("ascii %t: line %d has %q, which may not be one column wide", asciiOnly, index+1, r)
				}
				if asciiOnly && r > 127 {
					t.Fatalf("line %d is not ASCII: %q", index+1, line)
				}
			}
		}
	}
}

// The grid keeps the vector mark's width to height of about 1.53 to 1: a row
// is two half-block rows, each about as tall as a column is wide.
func TestMarkKeepsItsProportions(t *testing.T) {
	ratio := float64(Width) / float64(2*len(Mark))
	if ratio < 1.4 || ratio > 1.65 {
		t.Fatalf("width to height %.2f, want about 1.53", ratio)
	}
	// The span covers the top, the piers stand apart below it, and the T
	// between them is open: the middle of the row under the span and the
	// columns between the piers are blank.
	if strings.TrimSpace(Mark[0]) != Mark[0] {
		t.Fatalf("the span does not reach both edges: %q", Mark[0])
	}
	for row := spanRows - 1; row < len(Mark); row++ {
		if middle := string([]rune(Mark[row])[4:8]); middle != "    " {
			t.Fatalf("row %d closes the T: %q", row+1, Mark[row])
		}
	}
	for row := spanRows; row < len(Mark); row++ {
		cells := []rune(Mark[row])
		for column := range Width / 2 {
			if (cells[column] == ' ') != (cells[Width-1-column] == ' ') {
				t.Fatalf("row %d is not symmetric: %q", row+1, Mark[row])
			}
		}
	}
}

// Without color the mark is its characters alone; with color each part is
// painted on its own and blanks never are.
func TestMarkPaintsEachPart(t *testing.T) {
	plain := Lines(false, nil)
	for index, line := range plain {
		if line != Mark[index] {
			t.Fatalf("line %d without color is %q, want %q", index+1, line, Mark[index])
		}
	}
	names := map[Part]string{Span: "S", LeftPier: "L", RightPier: "R"}
	painted := Lines(false, func(part Part, text string) string { return "<" + names[part] + ">" + text + "</>" })
	want := []string{
		"<S>▄██████████▄</>",
		" <S>▀▀</>      <S>▀▀</> ",
		" <L>▄██</>    <R>██▄</> ",
		"<L>▄██▀</>    <R>▀██▄</>",
	}
	for index := range want {
		if painted[index] != want[index] {
			t.Fatalf("line %d painted %q, want %q", index+1, painted[index], want[index])
		}
	}
	ascii := Lines(true, nil)
	for index, line := range ascii {
		for column, r := range []rune(Mark[index]) {
			if (r == ' ') != ([]rune(line)[column] == ' ') {
				t.Fatalf("the ASCII mark changes the shape on line %d: %q", index+1, line)
			}
		}
	}
}
