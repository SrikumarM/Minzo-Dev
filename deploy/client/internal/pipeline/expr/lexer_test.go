// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"strings"
	"testing"
)

func TestLex(t *testing.T) {
	tests := []struct {
		src  string
		want string // kind:text per token, space-separated, without EOF
	}{
		{"1.2", "num:1.2"},
		{"1.2.3", "ver:1.2.3"},
		{"1.2.3.4", "ver:1.2.3.4"},
		{"-3", "num:-3"},
		{"42", "num:42"},
		{"'it''s'", "str:it's"},
		{"''", "str:"},
		{"'a b'", "str:a b"},
		{"True", "id:True"},
		{"variables['Build.SourceBranch']", "id:variables [ str:Build.SourceBranch ]"},
		{"parameters.envs.*.name", "id:parameters . id:envs . * . id:name"},
		{"eq(a, 'b')", "id:eq ( id:a , str:b )"},
		{"  a  ", "id:a"},
		{"deploy_web-01", "id:deploy_web-01"},
		{"x[0]", "id:x [ num:0 ]"},
	}
	names := map[tokKind]string{tString: "str", tNumber: "num", tVersion: "ver", tIdent: "id"}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			toks, err := lex(tt.src)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, tok := range toks[:len(toks)-1] {
				if n, ok := names[tok.kind]; ok {
					got = append(got, n+":"+tok.text)
				} else {
					got = append(got, tok.text)
				}
			}
			if s := strings.Join(got, " "); s != tt.want {
				t.Fatalf("got %q, want %q", s, tt.want)
			}
		})
	}
}

func TestLexErrors(t *testing.T) {
	tests := []struct {
		src  string
		pos  int
		want string
	}{
		{"eq('abc, 1)", 3, "string is not closed"},
		{"eq(a, 1) + 2", 9, "unexpected character '+'"},
		{"1e5", 0, "invalid number"},
		{"0x1F", 0, "invalid number"},
		{"1.", 0, "invalid number"},
		{"1.2.3.4.5", 0, "invalid version"},
		{"a == b", 2, "unexpected character '='"},
		{"\"double\"", 0, "unexpected character '\"'"},
		{"eq('héllo', +)", 12, "unexpected character '+'"}, // characters, not bytes
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			_, err := lex(tt.src)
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
