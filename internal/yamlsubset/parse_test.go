package yamlsubset

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func scalar(line int, value string) *Node { return &Node{Kind: Scalar, Line: line, Value: value} }

func quotedScalar(line int, value string) *Node {
	return &Node{Kind: Scalar, Line: line, Value: value, Quoted: true}
}

func null(line int) *Node { return &Node{Kind: Null, Line: line} }

func seq(line int, items ...*Node) *Node { return &Node{Kind: Sequence, Line: line, Items: items} }

func mapping(line int, pairs ...Pair) *Node { return &Node{Kind: Mapping, Line: line, Pairs: pairs} }

func pair(key string, line int, value *Node) Pair { return Pair{Key: key, Line: line, Value: value} }

// nested returns levels mappings, each one key deeper than the last.
func nested(levels int) string {
	var b strings.Builder
	for level := 0; level < levels; level++ {
		b.WriteString(strings.Repeat(" ", level) + "k:")
		if level == levels-1 {
			b.WriteString(" x")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func TestParseAccepts(t *testing.T) {
	for _, test := range []struct {
		name, input string
		want        *Node
	}{
		{"empty", "", &Node{Kind: Null}},
		{"only comments", "# a\n  # b\n\n", &Node{Kind: Null}},
		{"scalars", "a: 1\nb: 'it''s'\nc: \"q\\\"\\\\\\n\\t\"\nd: http://x\n", mapping(1,
			pair("a", 1, scalar(1, "1")),
			pair("b", 2, quotedScalar(2, "it's")),
			pair("c", 3, quotedScalar(3, "q\"\\\n\t")),
			pair("d", 4, scalar(4, "http://x")),
		)},
		{"empty value then nested block", "a:\n  b: 1\nc:\n", mapping(1,
			pair("a", 1, mapping(2, pair("b", 2, scalar(2, "1")))),
			pair("c", 3, null(3)),
		)},
		{"comment after key", "a: # note\n  b: 1\n", mapping(1,
			pair("a", 1, mapping(2, pair("b", 2, scalar(2, "1")))),
		)},
		{"sequence at the key's column", "key:\n- a\n- b\nx: 1\n", mapping(1,
			pair("key", 1, seq(2, scalar(2, "a"), scalar(3, "b"))),
			pair("x", 4, scalar(4, "1")),
		)},
		{"crlf", "a: 1\r\nb:\r\n  - x\r\n", mapping(1,
			pair("a", 1, scalar(1, "1")),
			pair("b", 2, seq(3, scalar(3, "x"))),
		)},
		{"trailing spaces", "a: 1   \nb:   \n  c: d  \t\n", mapping(1,
			pair("a", 1, scalar(1, "1")),
			pair("b", 2, mapping(3, pair("c", 3, scalar(3, "d")))),
		)},
		{"hash inside quotes and words", "a: \"x # y\"\nb: 'p#q' # c\nc: u#v # w\n", mapping(1,
			pair("a", 1, quotedScalar(1, "x # y")),
			pair("b", 2, quotedScalar(2, "p#q")),
			pair("c", 3, scalar(3, "u#v")),
		)},
		{"block scalar then dedented key", "a: |\n  one\n  two\nb: 2\n", mapping(1,
			pair("a", 1, quotedScalar(1, "one\ntwo\n")),
			pair("b", 4, scalar(4, "2")),
		)},
		{"block scalar strip with blank lines", "a: |-\n  one\n\n  two\n\n\nb: x\n", mapping(1,
			pair("a", 1, quotedScalar(1, "one\n\ntwo")),
			pair("b", 7, scalar(7, "x")),
		)},
		{"block scalar keep one newline", "a: |  # c\n  x\n\n   y\n\t\n\n", mapping(1,
			pair("a", 1, quotedScalar(1, "x\n\n y\n")),
		)},
		{"block scalar content", "a: |\n  # not a comment\n    deeper\ttab\n", mapping(1,
			pair("a", 1, quotedScalar(1, "# not a comment\n  deeper\ttab\n")),
		)},
		{"empty block scalar", "a: |\nb: 1\n", mapping(1,
			pair("a", 1, quotedScalar(1, "")),
			pair("b", 2, scalar(2, "1")),
		)},
		{"flow sequences", "a: [\"x\", 'y', z, 3] # c\nb: []\n", mapping(1,
			pair("a", 1, seq(1, quotedScalar(1, "x"), quotedScalar(1, "y"), scalar(1, "z"), scalar(1, "3"))),
			pair("b", 2, seq(2)),
		)},
		{"sequence of mappings", "- name: a\n  mode: b\n- name: c\n", seq(1,
			mapping(1, pair("name", 1, scalar(1, "a")), pair("mode", 2, scalar(2, "b"))),
			mapping(3, pair("name", 3, scalar(3, "c"))),
		)},
		{"mapping item with list at its column", "- paths:\n  - a\n  text: |\n    t\n", seq(1,
			mapping(1,
				pair("paths", 1, seq(2, scalar(2, "a"))),
				pair("text", 3, quotedScalar(3, "t\n")),
			),
		)},
		{"nested sequences", "- - a\n  - b\n- c\n", seq(1,
			seq(1, scalar(1, "a"), scalar(2, "b")),
			scalar(3, "c"),
		)},
		{"empty items", "-\n- a\n", seq(1, null(1), scalar(2, "a"))},
		{"eight levels", nested(8), nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := Parse([]byte(test.input), 1<<16)
			if err != nil {
				t.Fatalf("Parse = %v", err)
			}
			if test.want != nil && !reflect.DeepEqual(got, test.want) {
				t.Fatalf("Parse = %s\nwant %s", dump(got), dump(test.want))
			}
		})
	}
}

func TestParseRefuses(t *testing.T) {
	for _, test := range []struct {
		name, input string
		line        int
		reason      string
	}{
		{"tab in indentation", "a:\n\tb: 1\n", 2, "tab"},
		{"tab before a block scalar line", "a: |\n  x\n\ty\n", 3, "tab"},
		{"anchor", "a: &x 1\n", 1, "anchors"},
		{"alias", "a: 1\nb: *x\n", 2, "aliases"},
		{"tag", "a: !!str 1\n", 1, "tags"},
		{"document start", "---\na: 1\n", 1, "document markers"},
		{"document end", "a: 1\n...\n", 2, "document markers"},
		{"duplicate key", "a: 1\nb: 2\na: 3\n", 3, `duplicate key "a"`},
		{"duplicate nested key", "a:\n  b: 1\n  b: 2\n", 3, "duplicate key"},
		{"flow mapping", "a: {b: 1}\n", 1, "flow mappings"},
		{"flow mapping in flow sequence", "a: [{b: 1}]\n", 1, "flow mappings"},
		{"nested flow sequence", "a: [x, [y]]\n", 1, "nested flow"},
		{"folded scalar", "a: >\n  x\n", 1, "folded"},
		{"block scalar indicator", "a: |+\n  x\n", 1, "block scalars"},
		{"block scalar indentation indicator", "a: |2\n  x\n", 1, "block scalars"},
		{"multi-line plain scalar", "a: x\n  y\n", 2, "continue"},
		{"plain scalar on the next line", "a:\n  x\n", 2, "expected a key"},
		{"multi-line quoted scalar", "a: \"x\n  y\"\n", 1, "end on its line"},
		{"unsupported escape", `a: "\x41"` + "\n", 1, "unsupported escape"},
		{"text after quoted scalar", "a: \"x\" y\n", 1, "unexpected text"},
		{"complex key", "? a\n: b\n", 1, "complex keys"},
		{"complex key in a mapping", "a: 1\n? b\n", 2, "complex keys"},
		{"merge key", "a:\n  <<: *base\n", 2, "merge keys"},
		{"no space after colon", "a:1\n", 1, "space must follow"},
		{"no space after colon in an item", "- a:b\n", 1, "space must follow"},
		{"quoted key", "\"a\": 1\n", 1, "keys must be plain"},
		{"key with a space", "a b: 1\n", 1, "keys must be plain"},
		{"sibling dedented", "a:\n  b: 1\n c: 2\n", 3, "inconsistent indentation"},
		{"sibling indented", "a:\n  b: 1\n   c: 2\n", 3, "inconsistent indentation"},
		{"item indented", "- a\n - b\n", 2, "inconsistent indentation"},
		{"leftover line", "  a: 1\nb: 2\n", 2, "inconsistent indentation"},
		{"nine levels", nested(9), 9, "deeper than 8"},
		{"nine levels with a flow sequence", strings.TrimSuffix(nested(8), " x\n") + " [x]\n", 8, "deeper than 8"},
		{"invalid UTF-8", "a: 1\nb: \xff\n", 2, "UTF-8"},
		{"NUL", "a: 1\x00\n", 1, "U+0000"},
		{"escape character", "a: 1\nb: \x1b\n", 2, "U+001B"},
		{"C1 control", "a: \u0085\n", 1, "U+0085"},
		{"lone carriage return", "a: 1\rb: 2\n", 1, "carriage return"},
		{"carriage return at the end", "a: 1\r", 1, "carriage return"},
		{"byte order mark", "\xef\xbb\xbfa: 1\n", 1, "byte order mark"},
		{"scalar document", "hello\n", 1, "expected a key"},
		{"list item among keys", "a: 1\n- b\n", 2, "list item"},
		{"key among list items", "- a\nb: 1\n", 2, "expected a list item"},
		{"unclosed flow sequence", "a: [x, y\n", 1, "end on its line"},
		{"comment inside flow sequence", "a: [x # y]\n", 1, "end on its line"},
		{"empty flow item", "a: [x, ]\n", 1, "empty item"},
		{"text after flow sequence", "a: [x] y\n", 1, "unexpected text"},
		{"list on the line of a key", "a: - b\n", 1, "list cannot start"},
		{"mapping inside a value", "a: b: c\n", 1, "mapping cannot start"},
		{"reserved start", "a: @x\n", 1, "cannot start with"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := Parse([]byte(test.input), 1<<16)
			var refusal *Error
			if !errors.As(err, &refusal) {
				t.Fatalf("Parse = %v, want a refusal", err)
			}
			if refusal.Line != test.line || !strings.Contains(refusal.Reason, test.reason) {
				t.Fatalf("Parse = %v, want line %d and %q", err, test.line, test.reason)
			}
		})
	}
}

func TestParseRefusesOverTheLimit(t *testing.T) {
	_, err := Parse([]byte("a: 12345\n"), 8)
	var refusal *Error
	if !errors.As(err, &refusal) || refusal.Line != 0 || err.Error() != "the input is over 8 bytes" {
		t.Fatalf("Parse = %v", err)
	}
	if _, err := Parse([]byte("a: 1234\n"), 8); err != nil {
		t.Fatalf("Parse at the limit = %v", err)
	}
}

func TestErrorText(t *testing.T) {
	if got := (&Error{Line: 14, Reason: `unknown key "exlude"`}).Error(); got != `line 14: unknown key "exlude"` {
		t.Fatalf("Error = %q", got)
	}
}

func dump(n *Node) string {
	if n == nil {
		return "nil"
	}
	switch n.Kind {
	case Scalar:
		if n.Quoted {
			return strings.ReplaceAll(`"`+n.Value+`"`, "\n", `\n`)
		}
		return n.Value
	case Sequence:
		parts := make([]string, len(n.Items))
		for index, item := range n.Items {
			parts[index] = dump(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case Mapping:
		parts := make([]string, len(n.Pairs))
		for index, entry := range n.Pairs {
			parts[index] = entry.Key + ": " + dump(entry.Value)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return "null"
}
