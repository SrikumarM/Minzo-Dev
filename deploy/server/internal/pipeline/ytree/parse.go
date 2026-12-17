// SPDX-License-Identifier: Apache-2.0

package ytree

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
	"minzo.dev/minzo/internal/pipeline/diag"
)

// Per-run limits (docs/yaml-reference.md). A Budget carries the running totals across every
// file of one run.
const (
	MaxBytes   = 20 << 20 // YAML read across all files
	MaxAliased = 10_000   // nodes produced by alias expansion
)

// Budget counts what the files of one run have used so far.
type Budget struct {
	Bytes   int
	Aliased int
}

// Parse turns one file into a tree. file is the label diagnostics show, such as
// "stages/deploy-iis.yml@templates". It reports every problem it finds to l and returns nil
// when the file has any error.
func Parse(file string, data []byte, b *Budget, l *diag.List) *Node {
	start := diag.Pos{File: file, Line: 1, Col: 1}
	b.Bytes += len(data)
	if b.Bytes > MaxBytes {
		l.Errorf(start, "the YAML of this run is over the %d MB limit", MaxBytes>>20)
		return nil
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) {
		l.Errorf(start, "file is not valid UTF-8")
		return nil
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc, extra yaml.Node
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		syntaxError(file, data, err, l)
		return nil
	}
	if err := dec.Decode(&extra); err == nil {
		l.Errorf(diag.Pos{File: file, Line: extra.Line, Col: extra.Column}, "a file holds one YAML document; remove the second '---'")
		return nil
	} else if !errors.Is(err, io.EOF) {
		syntaxError(file, data, err, l)
		return nil
	}
	if len(doc.Content) == 0 || doc.Content[0].ShortTag() == TagNull && doc.Content[0].Value == "" {
		l.Errorf(start, "file is empty")
		return nil
	}

	c := converter{file: file, budget: b, l: l}
	root := c.convert(doc.Content[0], false)
	if c.failed {
		return nil
	}
	return root
}

var errLine = regexp.MustCompile(`^yaml: line (\d+): (.*)$`)

// parserProblems are the yaml library's parser (not scanner) errors. It reports their line
// counted from 0, and every other error's counted from 1.
var parserProblems = regexp.MustCompile(`^(did not find expected (',' or '[\]}]'|'-' indicator|<document start>|key|node content)|found (duplicate %(TAG|YAML)|undefined tag handle|incompatible YAML document))`)

// syntaxError reports a YAML syntax error at its line, column 1, with a hint for tabs.
func syntaxError(file string, data []byte, err error, l *diag.List) {
	line, msg := 1, strings.TrimPrefix(err.Error(), "yaml: ")
	if m := errLine.FindStringSubmatch(err.Error()); m != nil {
		line, _ = strconv.Atoi(m[1])
		msg = m[2]
		if parserProblems.MatchString(msg) {
			line++
		}
	} else if parserProblems.MatchString(msg) {
		line = 1 // the library leaves out "line 0"
	}
	col := 1
	if lines := strings.Split(string(data), "\n"); line <= len(lines) {
		text := lines[line-1]
		indent := text[:len(text)-len(strings.TrimLeft(text, " \t"))]
		if i := strings.IndexByte(indent, '\t'); i >= 0 {
			col = i + 1
			msg = "tab in indentation; indent with spaces only (" + msg + ")"
		}
	}
	l.Errorf(diag.Pos{File: file, Line: line, Col: col}, "YAML syntax error: %s", msg)
}

type converter struct {
	file       string
	budget     *Budget
	l          *diag.List
	failed     bool
	aliasDepth int
}

func (c *converter) errorf(n *yaml.Node, format string, args ...any) {
	c.failed = true
	c.l.Errorf(c.pos(n), format, args...)
}

func (c *converter) pos(n *yaml.Node) diag.Pos {
	return diag.Pos{File: c.file, Line: n.Line, Col: n.Column}
}

// convert copies n into the tree. It returns nil once the alias cap is passed. Below an alias,
// every node counts against that cap and keeps the position of the anchored text.
func (c *converter) convert(n *yaml.Node, aliased bool) *Node {
	if aliased {
		if c.budget.Aliased++; c.budget.Aliased > MaxAliased {
			return nil
		}
	}
	if n.Style&yaml.TaggedStyle != 0 {
		c.errorf(n, "explicit tags such as '%s' are not supported", n.Tag)
	}
	out := &Node{Pos: c.pos(n)}
	switch n.Kind {
	case yaml.AliasNode:
		c.aliasDepth++
		t := c.convert(n.Alias, true)
		c.aliasDepth--
		if t == nil && c.aliasDepth == 0 {
			c.errorf(n, "alias '*%s' passes the limit of %d nodes made by aliases in one run", n.Value, MaxAliased)
		}
		return t
	case yaml.ScalarNode:
		out.Kind, out.Value = Scalar, n.Value
		switch tag := n.ShortTag(); tag {
		case TagBool, TagInt, TagFloat, TagNull:
			out.Tag = tag
		default:
			out.Tag = TagStr
		}
	case yaml.SequenceNode:
		out.Kind = List
		for _, item := range n.Content {
			v := c.convert(item, aliased)
			if v == nil {
				return nil
			}
			out.Items = append(out.Items, v)
		}
	case yaml.MappingNode:
		out.Kind = Map
		seen := map[string]int{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			kn, vn := n.Content[i], n.Content[i+1]
			if kn.ShortTag() == "!!merge" {
				c.errorf(kn, "merge keys ('<<') are not supported; repeat the keys or use a template")
				continue
			}
			k := c.convert(kn, aliased)
			if k == nil {
				return nil
			}
			if k.Kind != Scalar {
				c.errorf(kn, "a mapping key must be a scalar, not a %s", k.Kind)
				continue
			}
			if line, dup := seen[k.Value]; dup {
				c.errorf(kn, "duplicate key '%s'; it is already set on line %d", k.Value, line)
				continue
			}
			seen[k.Value] = kn.Line
			v := c.convert(vn, aliased)
			if v == nil {
				return nil
			}
			out.Pairs = append(out.Pairs, Pair{Key: k, Value: v})
		}
	}
	return out
}

// Describe names n in an error message: "a mapping", "a list", "an empty value" or its quoted text.
func Describe(n *Node) string {
	switch {
	case n.Kind == Map:
		return "a mapping"
	case n.Kind == List:
		return "a list"
	case n.IsNull():
		return "an empty value"
	}
	return "'" + n.Value + "'"
}
