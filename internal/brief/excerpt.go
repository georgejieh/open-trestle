package brief

import (
	"bytes"
	"context"
	"strings"
	"unicode/utf8"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

const (
	// excerptContext is the lines an excerpt shows before and after a
	// finding's lines.
	excerptContext = 5
	// maxExcerptLines and maxExcerptLineBytes bound one excerpt.
	maxExcerptLines     = 40
	maxExcerptLineBytes = 400
	// maxExcerpts bounds the excerpts of one brief, which are masked in one
	// call.
	maxExcerpts = 256
)

// The notes a brief prints once at the top when it has no excerpts.
const (
	scannerMissingNote = "Source excerpts are left out: the secret scanner is not available."
	scanFailedNote     = "Source excerpts are left out: the secret scan did not finish."
)

// excerpt is the code around a finding's lines at the reviewed commit:
// lines from to to, or missing when they are not in that commit.
type excerpt struct {
	from, to int
	text     []byte
	missing  bool
}

// readExcerpts reads and masks the excerpt of each finding, in order. A nil
// excerpt is left out of the brief; note says once why none is shown.
func readExcerpts(ctx context.Context, head string, findings []reviewapp.Finding, options Options) ([]*excerpt, string) {
	excerpts := make([]*excerpt, len(findings))
	if options.Source == nil {
		return excerpts, ""
	}
	if options.Masker == nil && !options.Unmasked {
		return excerpts, scannerMissingNote
	}
	files := map[string][]string{}
	unreadable := map[string]bool{}
	var shown []*excerpt
	total := 0
	for index, finding := range findings {
		if finding.Side != "head" {
			excerpts[index] = &excerpt{missing: true}
			continue
		}
		lines, ok := files[finding.Path]
		if !ok && !unreadable[finding.Path] {
			read, err := options.Source.Lines(ctx, head, finding.Path)
			if err != nil {
				unreadable[finding.Path] = true
			} else {
				files[finding.Path], lines, ok = read, read, true
			}
		}
		if !ok || finding.StartLine < 1 || int(finding.StartLine) > len(lines) {
			excerpts[index] = &excerpt{missing: true}
			continue
		}
		// Past MaxBytes of excerpts the findings are listed without detail.
		if total > MaxBytes || len(shown) == maxExcerpts {
			continue
		}
		value := cut(lines, int(finding.StartLine), int(max(finding.EndLine, finding.StartLine)))
		if len(value.text) == 0 {
			continue
		}
		excerpts[index] = value
		shown = append(shown, value)
		total += len(value.text)
	}
	if options.Unmasked || len(shown) == 0 {
		return excerpts, ""
	}
	texts := make([][]byte, len(shown))
	for index, value := range shown {
		texts[index] = value.text
	}
	masked, err := options.Masker.Mask(ctx, texts)
	if err != nil || len(masked) != len(shown) {
		return make([]*excerpt, len(findings)), scanFailedNote
	}
	for index, value := range shown {
		if len(masked[index]) != len(value.text) {
			return make([]*excerpt, len(findings)), scanFailedNote
		}
		value.text = masked[index]
	}
	return excerpts, ""
}

// cut is the excerpt of lines start to end of a file: from excerptContext
// lines before to excerptContext after, at most maxExcerptLines. A line that
// is not valid UTF-8 is left out, and a line is cut at maxExcerptLineBytes.
func cut(lines []string, start, end int) *excerpt {
	from := max(1, start-excerptContext)
	to := min(len(lines), end+excerptContext, from+maxExcerptLines-1)
	var text bytes.Buffer
	for _, line := range lines[from-1 : to] {
		line = strings.TrimSuffix(line, "\r")
		if !utf8.ValidString(line) {
			continue
		}
		line = visible(line)
		if len(line) > maxExcerptLineBytes {
			end := maxExcerptLineBytes
			for !utf8.RuneStart(line[end]) {
				end--
			}
			line = line[:end]
		}
		text.WriteString(line + "\n")
	}
	return &excerpt{from: from, to: to, text: text.Bytes()}
}
