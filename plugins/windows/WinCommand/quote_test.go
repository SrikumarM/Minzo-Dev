// SPDX-License-Identifier: Apache-2.0

package main

import (
	"slices"
	"strings"
	"testing"
)

// parseLine splits a command line as CommandLineToArgvW does, written from its documented rules, as the
// test oracle. The program ends at the closing quote when it starts with one, else at a blank, with no
// escapes. In the other arguments, 2n backslashes and a quote give n backslashes and open or close quoting,
// 2n+1 backslashes and a quote give n backslashes and a quote, and other backslashes are kept; inside
// quoting, "" gives a quote and stays inside.
func parseLine(line string) []string {
	var argv []string
	i := 0
	if strings.HasPrefix(line, `"`) {
		end := strings.IndexByte(line[1:], '"')
		if end < 0 {
			return []string{line[1:]}
		}
		argv, i = append(argv, line[1:1+end]), end+2
	} else {
		end := strings.IndexAny(line, " \t")
		if end < 0 {
			return []string{line}
		}
		argv, i = append(argv, line[:end]), end
	}
	for {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i == len(line) {
			return argv
		}
		var b strings.Builder
		quoted := false
		for i < len(line) {
			c := line[i]
			if !quoted && (c == ' ' || c == '\t') {
				break
			}
			switch c {
			case '\\':
				n := 0
				for i < len(line) && line[i] == '\\' {
					n++
					i++
				}
				if i < len(line) && line[i] == '"' {
					b.WriteString(strings.Repeat(`\`, n/2))
					if n%2 == 1 {
						b.WriteByte('"')
						i++
					}
				} else {
					b.WriteString(strings.Repeat(`\`, n))
				}
				continue
			case '"':
				if quoted && i+1 < len(line) && line[i+1] == '"' {
					b.WriteByte('"')
					i += 2
					continue
				}
				quoted = !quoted
			default:
				b.WriteByte(c)
			}
			i++
		}
		argv = append(argv, b.String())
	}
}

func TestQuoteArgv(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		want string
	}{
		{[]string{"whoami"}, "whoami"},
		{[]string{"whoami", "/groups"}, "whoami /groups"},
		{[]string{`C:\Program Files\x.exe`, "a b"}, `"C:\Program Files\x.exe" "a b"`},
		{[]string{"x", ""}, `x ""`},
		{[]string{"x", `a"b`}, `x "a\"b"`},
		{[]string{"x", `a\"b`}, `x "a\\\"b"`},
		{[]string{"x", `C:\dir\`}, `x C:\dir\`},
		{[]string{"x", `C:\my dir\`}, `x "C:\my dir\\"`},
		{[]string{"x", `\\server\share`}, `x \\server\share`},
		{[]string{"x", `a\\b c`}, `x "a\\b c"`},
		{[]string{"x", "tab\there"}, "x \"tab\there\""},
		{[]string{"x", "x;echo INJECTED", "$(echo INJECTED)", "a&b", "a|b", "`x`", "%PATH%"},
			"x \"x;echo INJECTED\" \"$(echo INJECTED)\" a&b a|b `x` %PATH%"},
	} {
		got, err := quoteArgv(tc.argv)
		if err != nil || got != tc.want {
			t.Errorf("quoteArgv(%q) = %s, %v, want %s", tc.argv, got, err, tc.want)
		}
		if back := parseLine(got); !slices.Equal(back, tc.argv) {
			t.Errorf("parseLine(%s) = %q, want %q", got, back, tc.argv)
		}
	}
	for _, bad := range [][]string{nil, {`a"b`}, {"x", "a\nb"}, {"x", "a\x00"}, {"x\r"}} {
		if got, err := quoteArgv(bad); err == nil {
			t.Errorf("quoteArgv(%q) = %s, want an error", bad, got)
		}
	}
}

// TestParseLine checks the oracle against lines whose split the Windows documentation gives.
func TestParseLine(t *testing.T) {
	for line, want := range map[string][]string{
		`x "abc" d e`:      {"x", "abc", "d", "e"},
		`x a\\b d"e f"g h`: {"x", `a\\b`, "de fg", "h"},
		`x a\\\"b c d`:     {"x", `a\"b`, "c", "d"},
		`x a\\\\"b c" d e`: {"x", `a\\b c`, "d", "e"},
		`x "a""b"`:         {"x", `a"b`},
		`"C:\a b\x" y`:     {`C:\a b\x`, "y"},
	} {
		if got := parseLine(line); !slices.Equal(got, want) {
			t.Errorf("parseLine(%s) = %q, want %q", line, got, want)
		}
	}
}

// FuzzQuote: any argv quoteArgv takes comes back whole from the Windows split.
func FuzzQuote(f *testing.F) {
	for _, s := range [][3]string{{"x", "", `a"b`}, {`C:\a b\p.exe`, `c:\d\`, `\\"`}, {"p", "a\tb", `"\"`}, {"p", `\`, `\\ \"`}} {
		f.Add(s[0], s[1], s[2])
	}
	f.Fuzz(func(t *testing.T, prog, a, b string) {
		argv := []string{prog, a, b}
		line, err := quoteArgv(argv)
		if err != nil {
			return
		}
		// A program that starts with a blank, or is empty, cannot come back: the task refuses it as naming no program.
		if prog == "" || strings.TrimLeft(prog, " \t") != prog {
			return
		}
		if back := parseLine(line); !slices.Equal(back, argv) {
			t.Fatalf("quoteArgv(%q) = %s, which splits to %q", argv, line, back)
		}
	})
}
