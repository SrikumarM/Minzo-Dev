// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"fmt"
	"strings"
	"testing"
)

// show prints a parse tree compactly.
func show(n Node) string {
	switch n := n.(type) {
	case *Literal:
		return render(n.Value)
	case *Name:
		return n.Name
	case *Call:
		args := make([]string, len(n.Args))
		for i, a := range n.Args {
			args[i] = show(a)
		}
		return n.Name + "(" + strings.Join(args, ", ") + ")"
	case *Member:
		return show(n.Target) + "." + n.Key
	case *Index:
		return show(n.Target) + "[" + show(n.Index) + "]"
	case *Wildcard:
		return show(n.Target) + ".*"
	}
	return fmt.Sprintf("%T", n)
}

func TestParse(t *testing.T) {
	tests := []struct{ src, want string }{
		{"eq(variables['Build.SourceBranch'], 'refs/heads/main')", "eq(variables['Build.SourceBranch'], 'refs/heads/main')"},
		{"parameters.envs.*.name", "parameters.envs.*.name"},
		{"parameters.environments[0].name", "parameters.environments[n:0].name"},
		{"dependencies.Version.outputs['calc.semver']", "dependencies.Version.outputs['calc.semver']"},
		{"stageDependencies.Build.Compile.outputs['meta.packageName']", "stageDependencies.Build.Compile.outputs['meta.packageName']"},
		{"succeeded()", "succeeded()"},
		{"and(succeeded(), not(canceled()))", "and(succeeded(), not(canceled()))"},
		{"TRUE", "true"},
		{"Null", "null"},
		{"1.2.3", "v1.2.3"},
		{"-2.5", "n:-2.5"},
		{"a[b[0]]", "a[b[n:0]]"},
		{"format('{0}', x)['y']", "format('{0}', x)['y']"},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			n, err := Parse(tt.src)
			if err != nil {
				t.Fatal(err)
			}
			if got := show(n); got != tt.want {
				t.Fatalf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		src  string
		pos  int
		want string
	}{
		{"eq(a, b", 7, "expected ',' or ')'"},
		{"eq(a b)", 5, "expected ',' or ')'"},
		{"a.", 2, "expected a property name"},
		{"a[0", 3, "expected ']'"},
		{"", 0, "expression is empty"},
		{"   ", 0, "expression is empty"},
		{"eq(a, b))", 8, "unexpected ')'"},
		{"a b", 2, "unexpected 'b'"},
		{",", 0, "unexpected ','"},
		{"eq(,)", 3, "unexpected ','"},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			_, err := Parse(tt.src)
			e, ok := err.(*Error)
			if !ok {
				t.Fatalf("got %v, want *Error", err)
			}
			if e.Pos != tt.pos || !strings.Contains(e.Msg, tt.want) {
				t.Fatalf("got %d %q, want %d %q", e.Pos, e.Msg, tt.pos, tt.want)
			}
		})
	}
}

func TestParseLengthCap(t *testing.T) {
	long := "'" + strings.Repeat("x", MaxLength-2) + "'"
	if _, err := Parse(long); err != nil {
		t.Fatalf("an expression of exactly %d characters must parse: %v", MaxLength, err)
	}
	if _, err := Parse(long + " "); err == nil || !strings.Contains(err.Error(), "the limit is 10000") {
		t.Fatalf("got %v, want the length limit error", err)
	}
	// The cap counts characters, not bytes.
	if _, err := Parse("'" + strings.Repeat("é", MaxLength-2) + "'"); err != nil {
		t.Fatalf("%d two-byte characters must parse: %v", MaxLength, err)
	}
}

// TestNodePositions pins the character offset each node kind reports errors at.
func TestNodePositions(t *testing.T) {
	n, err := Parse("f('é', a.b, c.*, d[1], 'x')")
	if err != nil {
		t.Fatal(err)
	}
	call := n.(*Call)
	got := []int{call.At}
	for _, a := range call.Args {
		switch a := a.(type) {
		case *Member:
			got = append(got, a.At) // the key
		case *Wildcard:
			got = append(got, a.At) // the dot
		case *Index:
			got = append(got, a.At, a.Index.(*Literal).At) // the bracket, then the index
		case *Literal:
			got = append(got, a.At)
		}
	}
	if want := []int{0, 2, 9, 13, 18, 19, 23}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("positions %v, want %v", got, want)
	}
}
