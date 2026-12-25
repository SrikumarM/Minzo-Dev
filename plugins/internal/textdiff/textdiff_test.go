// SPDX-License-Identifier: Apache-2.0

package textdiff

import (
	"strings"
	"testing"
)

func TestUnified(t *testing.T) {
	for _, c := range []struct{ name, old, new, want string }{
		{"equal", "a\nb\n", "a\nb\n", ""},
		{"change", "a\nb\nc\n", "a\nB\nc\n", "--- f (before)\n+++ f (after)\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n"},
		{"new file", "", "x\n", "--- f (before)\n+++ f (after)\n@@ -0,0 +1,1 @@\n+x\n"},
		{"emptied", "x\n", "", "--- f (before)\n+++ f (after)\n@@ -1,1 +0,0 @@\n-x\n"},
		{"no final newline", "a\n", "a", "--- f (before)\n+++ f (after)\n@@ -1,1 +1,1 @@\n-a\n+a (no newline at end)\n"},
	} {
		if got := Unified("f", []byte(c.old), []byte(c.new)); got != c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got, c.want)
		}
	}
}

func TestHunks(t *testing.T) {
	var a, b []string
	for i := range 30 {
		a = append(a, "l"+string(rune('a'+i%26)))
	}
	b = append(b, a...)
	b[2], b[25] = "X", "Y"
	got := Unified("f", []byte(strings.Join(a, "\n")+"\n"), []byte(strings.Join(b, "\n")+"\n"))
	if n := strings.Count(got, "@@ -"); n != 2 {
		t.Errorf("%d hunks, want 2:\n%s", n, got)
	}
	if !strings.Contains(got, "@@ -1,6 +1,6 @@") || !strings.Contains(got, "@@ -23,7 +23,7 @@") {
		t.Errorf("hunk headers:\n%s", got)
	}
}

func TestTooLarge(t *testing.T) {
	big := strings.Repeat("x\n", 3000)
	if got := Unified("f", []byte(big), []byte(big+"y\n")); !strings.Contains(got, "too large") {
		t.Errorf("%q", got)
	}
}

func FuzzUnified(f *testing.F) {
	f.Add("a\nb\n", "a\nc\n")
	f.Add("", "x")
	f.Fuzz(func(t *testing.T, a, b string) {
		d := Unified("f", []byte(a), []byte(b))
		if (a == b) != (d == "") {
			t.Fatalf("equal %v but diff %q", a == b, d)
		}
	})
}
