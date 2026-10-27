// SPDX-License-Identifier: Apache-2.0

// Package ytree turns pipeline and template files into a tree of maps, lists and scalars
// where every node keeps the file, line and column it came from. Template expansion works on
// this tree, so every later error can still point at the text that caused it.
package ytree

import "github.com/batikair/pipelines/internal/pipeline/diag"

// Kind is the shape of a Node.
type Kind uint8

const (
	Scalar Kind = iota
	Map
	List
)

func (k Kind) String() string { return [...]string{"scalar", "mapping", "list"}[k] }

// Scalar tags. Every other YAML tag, such as a timestamp, is read as a string.
const (
	TagStr   = "!!str"
	TagBool  = "!!bool"
	TagInt   = "!!int"
	TagFloat = "!!float"
	TagNull  = "!!null"
)

// Node is one value of a file.
type Node struct {
	Kind Kind
	Pos  diag.Pos
	// Value and Tag hold a scalar's text and resolved type.
	Value string
	Tag   string
	// Pairs hold a mapping's entries in file order.
	Pairs []Pair
	// Items hold a list's elements.
	Items []*Node
}

// Pair is one mapping entry. The key is always a scalar.
type Pair struct {
	Key, Value *Node
}

// Get returns the value of key, compared exactly, or nil.
func (n *Node) Get(key string) *Node {
	for _, p := range n.Pairs {
		if p.Key.Value == key {
			return p.Value
		}
	}
	return nil
}

// IsNull reports whether n is an empty or null scalar, as in `key:` with no value.
func (n *Node) IsNull() bool { return n.Kind == Scalar && n.Tag == TagNull }
