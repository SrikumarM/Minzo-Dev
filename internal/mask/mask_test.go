// SPDX-License-Identifier: Apache-2.0

package mask

import (
	"encoding/base64"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func TestMaskerForms(t *testing.T) {
	m := New("job-token", "")
	m.Add("a b/c?d")
	for _, s := range []string{"a b/c?d", base64.StdEncoding.EncodeToString([]byte("a b/c?d")), url.QueryEscape("a b/c?d"), url.PathEscape("a b/c?d")} {
		if got := m.Mask("x=" + s + ";"); got != "x=***;" {
			t.Errorf("%q masked as %q", s, got)
		}
	}
	if got := m.Mask("Bearer job-token"); got != "Bearer ***" {
		t.Fatalf("seeded value: %q", got)
	}
	if got := m.Mask("nothing here"); got != "nothing here" {
		t.Fatalf("plain text changed: %q", got)
	}
}

func TestMaskerLongestFirst(t *testing.T) {
	m := New("abc")
	m.Add("abcdef")
	if got := m.Mask("abcdefg abc"); got != "***g ***" {
		t.Fatalf("masked %q", got)
	}
	if m.MaxLen() != len(base64.StdEncoding.EncodeToString([]byte("abcdef"))) {
		t.Fatalf("maxLen %d", m.MaxLen())
	}
}

func TestMaskerMultiLine(t *testing.T) {
	m := New("line-one\r\n  \nline-two")
	if got := m.Mask("x line-two y"); got != "x *** y" {
		t.Fatalf("second line: %q", got)
	}
	if got := m.Mask("a  \n b"); got != "a  \n b" {
		t.Fatalf("a blank line of a secret masked text: %q", got)
	}
}

func TestMaskLogLineBeforeCut(t *testing.T) {
	secret := strings.Repeat("s", 100)
	m := New(secret)
	line := strings.Repeat("x", LineMax-50) + secret + "tail"
	got := m.MaskLine(line, false)
	if strings.Contains(got, "s") || !strings.HasSuffix(got, "***tail") {
		t.Fatalf("secret spanning the cut leaked or was lost: ...%q", got[len(got)-20:])
	}
	long := "x" + strings.Repeat("é", LineMax) // byte LineMax falls inside an é
	if got := m.MaskLine(long, false); len(got) != LineMax-1 || !strings.HasSuffix(got, "é") {
		t.Fatalf("cut to %d bytes, ends %q", len(got), got[len(got)-2:])
	}
}

func TestMaskerConcurrent(t *testing.T) {
	m := New()
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(2)
		go func() { defer wg.Done(); m.Add(strings.Repeat("k", i+3)) }()
		go func() { defer wg.Done(); _ = m.Mask("kkkkkk") }()
	}
	wg.Wait()
	if got := m.Mask("kkkkkk"); got != "***" {
		t.Fatalf("masked %q", got)
	}
}

// A secret across the line splitter's cut leaves its start unmatched at the end of the line.
// Masking earlier secrets shortens the line, which must not pull that start inside the kept
// 32 KiB; a held value shorter than *** lengthens what follows it.
func TestMaskLogLineCutLine(t *testing.T) {
	for _, tc := range []struct {
		name    string
		secrets []string
		tail    int    // bytes of the first secret at the end of the cut line
		leak    string // a byte of the first secret that is not in the filler
	}{
		{"secret twice", []string{strings.Repeat("s", 40)}, 20, "s"},
		{"one-byte secret", []string{strings.Repeat("ab", 20), "a"}, 30, "b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(tc.secrets...)
			s := tc.secrets[0]
			limit := LineMax + m.MaxLen() // where the splitter cuts
			line := s + strings.Repeat("x", limit-len(s)-tc.tail) + s[:tc.tail]
			got := m.MaskLine(line, true)
			if strings.Contains(got, tc.leak) || !strings.HasPrefix(got, "***xxx") {
				t.Fatalf("cut line ends %q", got[max(len(got)-20, 0):])
			}
		})
	}
}
