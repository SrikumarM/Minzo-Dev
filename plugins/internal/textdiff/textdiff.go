// SPDX-License-Identifier: Apache-2.0

// Package textdiff makes a unified diff of two texts, for the diff input of tasks that change files.
package textdiff

import (
	"fmt"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// maxCells bounds the line-matching table, so a huge file cannot use much memory or time.
// shortcut: above it the diff only says the texts differ; use a linear-space algorithm if users need more.
const maxCells = 4_000_000

const context = 3

// Unified is the diff of old and new as unified diff text with 3 lines of context, labelled with name.
// It is empty when they are equal.
func Unified(name string, old, new []byte) string {
	if string(old) == string(new) {
		return ""
	}
	a, b := lines(string(old)), lines(string(new))
	head := fmt.Sprintf("--- %s (before)\n+++ %s (after)\n", name, name)
	if (len(a)+1)*(len(b)+1) > maxCells {
		return head + fmt.Sprintf("@@ the texts differ (%d and %d lines, too large to compare) @@\n", len(a), len(b))
	}
	ops := script(a, b)
	var out strings.Builder
	out.WriteString(head)
	for i := 0; i < len(ops); {
		if ops[i].kind == ' ' {
			i++
			continue
		}
		// A hunk: from context lines before the change to context lines after the last change near it.
		start := max(i-context, 0)
		end := i
		for j := i; j < len(ops); j++ {
			if ops[j].kind != ' ' {
				end = j
			} else if j-end > 2*context {
				break
			}
		}
		end = min(end+context+1, len(ops))
		var oa, ob, na, nb int
		oa, ob = ops[start].ai+1, ops[start].bi+1
		for _, o := range ops[start:end] {
			if o.kind != '+' {
				na++
			}
			if o.kind != '-' {
				nb++
			}
		}
		if na == 0 {
			oa--
		}
		if nb == 0 {
			ob--
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", oa, na, ob, nb)
		for _, o := range ops[start:end] {
			out.WriteByte(o.kind)
			out.WriteString(o.text)
			out.WriteByte('\n')
		}
		i = end
	}
	return out.String()
}

// Log writes Unified(name, old, new) to the step log, line by line, when they differ.
func Log(name string, old, new []byte) {
	if d := Unified(name, old, new); d != "" {
		for l := range strings.Lines(strings.TrimSuffix(d, "\n")) {
			task.Log("%s", strings.TrimSuffix(l, "\n"))
		}
	}
}

type op struct {
	kind   byte // ' ', '-' or '+'
	text   string
	ai, bi int // index in a and b where this op starts
}

func lines(s string) []string {
	if s == "" {
		return nil
	}
	l := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	if !strings.HasSuffix(s, "\n") {
		l[len(l)-1] += " (no newline at end)"
	}
	return l
}

// script is the edit script from a to b through a longest common subsequence table.
func script(a, b []string) []op {
	n, m := len(a), len(b)
	lcs := make([][]int32, n+1)
	for i := range lcs {
		lcs[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var ops []op
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			ops = append(ops, op{' ', a[i], i, j})
			i, j = i+1, j+1
		case i < n && (j == m || lcs[i+1][j] >= lcs[i][j+1]):
			ops = append(ops, op{'-', a[i], i, j})
			i++
		default:
			ops = append(ops, op{'+', b[j], i, j})
			j++
		}
	}
	return ops
}
