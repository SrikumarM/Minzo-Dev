// SPDX-License-Identifier: Apache-2.0

package expr

import "fmt"

// Node is a parsed expression. Pos is the 0-based character offset of the node in the
// expression text.
type Node interface {
	Pos() int
}

// Literal is a string, number, boolean, null or version literal.
type Literal struct {
	At    int
	Value Value
}

// Name is a named value such as variables, parameters or an each-loop variable.
type Name struct {
	At   int
	Name string
}

// Call is a function call.
type Call struct {
	At   int
	Name string
	Args []Node
}

// Member is property access with a dot: Target.Key.
type Member struct {
	At     int
	Target Node
	Key    string
}

// Index is access with brackets: Target[Index].
type Index struct {
	At     int
	Target Node
	Index  Node
}

// Wildcard is the filter Target.*, which yields every element of an array or every value of
// an object; later property access applies to each of them.
type Wildcard struct {
	At     int
	Target Node
}

func (n *Literal) Pos() int  { return n.At }
func (n *Name) Pos() int     { return n.At }
func (n *Call) Pos() int     { return n.At }
func (n *Member) Pos() int   { return n.At }
func (n *Index) Pos() int    { return n.At }
func (n *Wildcard) Pos() int { return n.At }

// Error is an expression error at a character offset in the expression text.
type Error struct {
	Pos int
	Msg string
}

func (e *Error) Error() string { return fmt.Sprintf("column %d: %s", e.Pos+1, e.Msg) }

func errorf(pos int, format string, args ...any) *Error {
	return &Error{Pos: pos, Msg: fmt.Sprintf(format, args...)}
}
