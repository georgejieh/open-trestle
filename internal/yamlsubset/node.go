// Package yamlsubset reads a small YAML subset and refuses everything else
// with a line number: block mappings with plain keys, block sequences, plain,
// quoted and literal block scalars, and one-line flow sequences of scalars.
package yamlsubset

import "fmt"

// Kind is the kind of a node.
type Kind uint8

const (
	// Null is a key or list item with no value, or an empty document.
	Null Kind = iota
	Scalar
	Sequence
	Mapping
)

// Node is one parsed node. Line is where it starts, 1-based.
type Node struct {
	Kind  Kind
	Line  int
	Pairs []Pair  // mapping entries in file order
	Items []*Node // sequence items
	Value string  // scalar text
	// Quoted reports a quoted or block scalar, which is always a string.
	Quoted bool
}

// Pair is one mapping entry.
type Pair struct {
	Key   string
	Line  int
	Value *Node
}

// Error is a refusal at a line. Line is 0 when it concerns the whole input.
type Error struct {
	Line   int
	Reason string
}

func (e *Error) Error() string {
	if e.Line == 0 {
		return e.Reason
	}
	return fmt.Sprintf("line %d: %s", e.Line, e.Reason)
}

func refuse(line int, reason string) error {
	return &Error{Line: line, Reason: reason}
}
