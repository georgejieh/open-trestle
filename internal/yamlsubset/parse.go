package yamlsubset

import (
	"bytes"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxDepth bounds the nesting of collections.
const MaxDepth = 8

var deepReason = fmt.Sprintf("nesting is deeper than %d levels", MaxDepth)

type line struct {
	num    int
	indent int
	text   string // after the indentation, without trailing white space
	raw    string // the whole line without its line ending
	blank  bool
	tab    bool // a tab in the indentation of a line that is not blank
}

type parser struct {
	lines []line
	pos   int
}

// Parse parses data of at most maxBytes. The root is a block mapping or
// sequence, or a Null node when the input has no content.
func Parse(data []byte, maxBytes int) (*Node, error) {
	if len(data) > maxBytes {
		return nil, refuse(0, fmt.Sprintf("the input is over %d bytes", maxBytes))
	}
	if err := checkBytes(data); err != nil {
		return nil, err
	}
	p := &parser{}
	for index, raw := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		p.lines = append(p.lines, scan(index+1, raw))
	}
	first, err := p.peek()
	if err != nil {
		return nil, err
	}
	if first == nil {
		return &Node{Kind: Null}, nil
	}
	root, err := p.block(first, 1)
	if err != nil {
		return nil, err
	}
	rest, err := p.peek()
	if err != nil {
		return nil, err
	}
	if rest != nil {
		return nil, refuse(rest.num, "inconsistent indentation")
	}
	return root, nil
}

// checkBytes refuses a byte order mark, invalid UTF-8 and control characters
// other than newline, tab and the CR of a CRLF line ending.
func checkBytes(data []byte) error {
	if bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) {
		return refuse(1, "a byte order mark is not allowed")
	}
	num := 1
	for index := 0; index < len(data); {
		character, size := utf8.DecodeRune(data[index:])
		switch {
		case character == utf8.RuneError && size == 1:
			return refuse(num, "invalid UTF-8")
		case character == '\n':
			num++
		case character == '\r':
			if index+1 == len(data) || data[index+1] != '\n' {
				return refuse(num, "a carriage return outside a CRLF line ending")
			}
		case character != '\t' && unicode.IsControl(character):
			return refuse(num, fmt.Sprintf("control character U+%04X", character))
		}
		index += size
	}
	return nil
}

func scan(num int, raw string) line {
	body := strings.TrimLeft(raw, " ")
	l := line{num: num, indent: len(raw) - len(body), text: strings.TrimRight(body, " \t"), raw: raw}
	switch {
	case strings.TrimLeft(body, " \t") == "":
		l.blank = true
	case body[0] == '\t':
		l.tab = true
	}
	return l
}

// peek skips blank and comment lines and returns the next line, or nil at
// the end of the input.
func (p *parser) peek() (*line, error) {
	for ; p.pos < len(p.lines); p.pos++ {
		l := &p.lines[p.pos]
		switch {
		case l.blank:
		case l.tab:
			return nil, refuse(l.num, "a tab in indentation")
		case l.text[0] == '#':
		case l.indent == 0 && isMarker(l.text):
			return nil, refuse(l.num, "document markers are not supported")
		default:
			return l, nil
		}
	}
	return nil, nil
}

func isMarker(text string) bool {
	return (strings.HasPrefix(text, "---") || strings.HasPrefix(text, "...")) && (len(text) == 3 || text[3] == ' ' || text[3] == '\t')
}

func isItem(text string) bool { return text == "-" || strings.HasPrefix(text, "- ") }

// block parses the collection that starts at l.
func (p *parser) block(l *line, depth int) (*Node, error) {
	if isItem(l.text) {
		return p.sequence(l.indent, depth, false)
	}
	_, _, ok, reason := splitKey(l.text)
	switch {
	case reason != "":
		return nil, refuse(l.num, reason)
	case ok:
		return p.mapping(l.indent, depth)
	}
	if reason := startReason(l.text); reason != "" {
		return nil, refuse(l.num, reason)
	}
	return nil, refuse(l.num, "expected a key or a list item")
}

func (p *parser) mapping(indent, depth int) (*Node, error) {
	n := &Node{Kind: Mapping}
	seen := map[string]bool{}
	for {
		l, err := p.peek()
		if err != nil {
			return nil, err
		}
		if l == nil || l.indent < indent {
			return n, nil
		}
		if n.Line == 0 {
			if depth > MaxDepth {
				return nil, refuse(l.num, deepReason)
			}
			n.Line = l.num
		}
		if l.indent > indent {
			return nil, refuse(l.num, "inconsistent indentation")
		}
		if isItem(l.text) {
			return nil, refuse(l.num, "a list item where a key was expected")
		}
		key, rest, ok, reason := splitKey(l.text)
		if !ok {
			if reason == "" {
				reason = startReason(l.text)
			}
			if reason == "" {
				reason = "expected a key"
			}
			return nil, refuse(l.num, reason)
		}
		if seen[key] {
			return nil, refuse(l.num, fmt.Sprintf("duplicate key %q", key))
		}
		seen[key] = true
		num := l.num
		p.pos++
		value, err := p.value(rest, num, indent, depth, true)
		if err != nil {
			return nil, err
		}
		n.Pairs = append(n.Pairs, Pair{Key: key, Line: num, Value: value})
	}
}

// sequence parses the items at indent. When underKey is set, the sequence is
// the value of a key at the same column and ends at the next key.
func (p *parser) sequence(indent, depth int, underKey bool) (*Node, error) {
	n := &Node{Kind: Sequence}
	for {
		l, err := p.peek()
		if err != nil {
			return nil, err
		}
		if l == nil || l.indent < indent {
			return n, nil
		}
		if n.Line == 0 {
			if depth > MaxDepth {
				return nil, refuse(l.num, deepReason)
			}
			n.Line = l.num
		}
		if l.indent > indent {
			return nil, refuse(l.num, "inconsistent indentation")
		}
		if !isItem(l.text) {
			if underKey {
				return n, nil
			}
			return nil, refuse(l.num, "expected a list item")
		}
		rest := strings.TrimLeft(l.text[1:], " ")
		_, _, isKey, reason := splitKey(rest)
		var item *Node
		switch {
		case isItem(rest) || isKey:
			// The item is a collection that starts after the dash.
			l.indent, l.text = indent+len(l.text)-len(rest), rest
			item, err = p.block(l, depth+1)
		case reason != "":
			return nil, refuse(l.num, reason)
		default:
			num := l.num
			p.pos++
			item, err = p.value(rest, num, indent, depth, false)
		}
		if err != nil {
			return nil, err
		}
		n.Items = append(n.Items, item)
	}
}

// value parses what follows "key:" or "-" on line num, where indent is the
// column of the key or dash and depth that of the enclosing collection. A
// list may sit at the key's own column when sameColumnList is set.
func (p *parser) value(rest string, num, indent, depth int, sameColumnList bool) (*Node, error) {
	if rest == "" || rest[0] == '#' {
		l, err := p.peek()
		switch {
		case err != nil:
			return nil, err
		case l != nil && l.indent > indent:
			return p.block(l, depth+1)
		case l != nil && sameColumnList && l.indent == indent && isItem(l.text):
			return p.sequence(indent, depth+1, true)
		}
		return &Node{Kind: Null, Line: num}, nil
	}
	var n *Node
	switch rest[0] {
	case '|':
		return p.literal(rest, num, indent)
	case '[':
		var err error
		if n, err = flow(rest, num, depth+1); err != nil {
			return nil, err
		}
	case '"', '\'':
		value, after, reason := quoted(rest)
		if reason == "" && !onlyComment(after) {
			reason = "unexpected text after a quoted scalar"
		}
		if reason != "" {
			return nil, refuse(num, reason)
		}
		n = &Node{Kind: Scalar, Line: num, Value: value, Quoted: true}
	default:
		value := stripComment(rest)
		if reason := plainReason(value); reason != "" {
			return nil, refuse(num, reason)
		}
		n = &Node{Kind: Scalar, Line: num, Value: value}
	}
	l, err := p.peek()
	if err != nil {
		return nil, err
	}
	if l != nil && l.indent > indent {
		reason := "a value cannot continue on the next line"
		if _, _, ok, _ := splitKey(l.text); ok || isItem(l.text) {
			reason = "inconsistent indentation"
		}
		return nil, refuse(l.num, reason)
	}
	return n, nil
}

// literal reads a "|" or "|-" block scalar whose lines are indented deeper
// than indent. "|" keeps one final newline and "|-" none.
func (p *parser) literal(header string, num, indent int) (*Node, error) {
	chomp := stripComment(header)
	if chomp != "|" && chomp != "|-" {
		return nil, refuse(num, "block scalars take only | or |-")
	}
	var lines []string
	column := -1
	for ; p.pos < len(p.lines); p.pos++ {
		raw := p.lines[p.pos].raw
		spaces := len(raw) - len(strings.TrimLeft(raw, " "))
		if spaces == len(raw) {
			lines = append(lines, "")
			continue
		}
		if column < 0 {
			if spaces <= indent {
				break
			}
			column = spaces
		}
		if spaces < column {
			break
		}
		lines = append(lines, raw[column:])
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	value := strings.Join(lines, "\n")
	if chomp == "|" && value != "" {
		value += "\n"
	}
	return &Node{Kind: Scalar, Line: num, Value: value, Quoted: true}, nil
}
