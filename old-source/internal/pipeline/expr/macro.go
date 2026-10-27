// SPDX-License-Identifier: Apache-2.0

package expr

import "strings"

// ExpandMacros replaces each $(name) that lookup knows with its value. A name lookup does not
// know, and text that is not a name such as shell substitution $(date -u +%FT%TZ), stays as
// written. $$( is the escape for a literal $( and loses one $. The agent and the server run
// this; the compiler never does, so an escaped $$( reaches the Plan unchanged.
func ExpandMacros(s string, lookup func(name string) (string, bool)) string {
	if !strings.Contains(s, "$(") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], "$$(") {
			b.WriteString("$(")
			i += 3
			continue
		}
		if strings.HasPrefix(s[i:], "$(") {
			// Scan only name characters, so the work stays linear however many '$(' there are.
			j := i + 2
			for j < len(s) && isMacroChar(s[j], j == i+2) {
				j++
			}
			if j > i+2 && j < len(s) && s[j] == ')' {
				if v, ok := lookup(s[i+2 : j]); ok {
					b.WriteString(v)
					i = j + 1
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// isMacroChar: a macro name is a letter or '_', then letters, digits, '_', '.' and '-'.
func isMacroChar(c byte, first bool) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', c == '_':
		return true
	case first:
		return false
	}
	return '0' <= c && c <= '9' || c == '.' || c == '-'
}
