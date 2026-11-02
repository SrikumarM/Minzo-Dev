// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"slices"
	"strings"
	"testing"
)

func TestLineWriter(t *testing.T) {
	long := strings.Repeat("x", 20)
	for _, tc := range []struct {
		name   string
		writes []string
		want   []string
	}{
		{"lines", []string{"a\nb\n"}, []string{"a", "b"}},
		{"crlf", []string{"a\r\n", "b\r", "\nc\r\n"}, []string{"a", "b", "c"}},
		{"blank lines kept", []string{"\n\na\n"}, []string{"", "", "a"}},
		{"split across writes", []string{"ab", "c", "\nd"}, []string{"abc", "d"}},
		{"trailing partial line", []string{"a\nb"}, []string{"a", "b"}},
		{"long line cut", []string{long + "\nnext\n"}, []string{"cut " + long[:8], "next"}},
		{"long line across writes", []string{long[:5], long[5:], long, "\nnext"}, []string{"cut " + long[:8], "next"}},
		{"long line without newline", []string{long}, []string{"cut " + long[:8]}},
		{"exactly the limit", []string{long[:8] + "\n" + long[:9] + "\n"}, []string{long[:8], "cut " + long[:8]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			w := &lineWriter{emit: func(s string, cut bool) {
				if cut {
					s = "cut " + s
				}
				got = append(got, s)
			}, limit: func() int { return 8 }}
			for _, s := range tc.writes {
				if n, err := w.Write([]byte(s)); n != len(s) || err != nil {
					t.Fatalf("Write(%q) = %d, %v", s, n, err)
				}
			}
			w.flush()
			if !slices.Equal(got, tc.want) {
				t.Fatalf("lines %q, want %q", got, tc.want)
			}
		})
	}
}
