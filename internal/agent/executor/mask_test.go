// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/base64"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func TestMaskerForms(t *testing.T) {
	m := newMasker("job-token", "")
	m.add("a b/c?d")
	for _, s := range []string{"a b/c?d", base64.StdEncoding.EncodeToString([]byte("a b/c?d")), url.QueryEscape("a b/c?d"), url.PathEscape("a b/c?d")} {
		if got := m.mask("x=" + s + ";"); got != "x=***;" {
			t.Errorf("%q masked as %q", s, got)
		}
	}
	if got := m.mask("Bearer job-token"); got != "Bearer ***" {
		t.Fatalf("seeded value: %q", got)
	}
	if got := m.mask("nothing here"); got != "nothing here" {
		t.Fatalf("plain text changed: %q", got)
	}
}

func TestMaskerLongestFirst(t *testing.T) {
	m := newMasker("abc")
	m.add("abcdef")
	if got := m.mask("abcdefg abc"); got != "***g ***" {
		t.Fatalf("masked %q", got)
	}
	if m.maxLen() != len(base64.StdEncoding.EncodeToString([]byte("abcdef"))) {
		t.Fatalf("maxLen %d", m.maxLen())
	}
}

func TestMaskerMultiLine(t *testing.T) {
	m := newMasker("line-one\r\n  \nline-two")
	if got := m.mask("x line-two y"); got != "x *** y" {
		t.Fatalf("second line: %q", got)
	}
	if got := m.mask("a  \n b"); got != "a  \n b" {
		t.Fatalf("a blank line of a secret masked text: %q", got)
	}
}

func TestMaskLogLineBeforeCut(t *testing.T) {
	secret := strings.Repeat("s", 100)
	m := newMasker(secret)
	line := strings.Repeat("x", maskedLogLineMax-50) + secret + "tail"
	got := m.maskLogLine(line, false)
	if strings.Contains(got, "s") || !strings.HasSuffix(got, "***tail") {
		t.Fatalf("secret spanning the cut leaked or was lost: ...%q", got[len(got)-20:])
	}
	long := "x" + strings.Repeat("é", maskedLogLineMax) // byte maskedLogLineMax falls inside an é
	if got := m.maskLogLine(long, false); len(got) != maskedLogLineMax-1 || !strings.HasSuffix(got, "é") {
		t.Fatalf("cut to %d bytes, ends %q", len(got), got[len(got)-2:])
	}
}

func TestMaskerConcurrent(t *testing.T) {
	m := newMasker()
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(2)
		go func() { defer wg.Done(); m.add(strings.Repeat("k", i+3)) }()
		go func() { defer wg.Done(); _ = m.mask("kkkkkk") }()
	}
	wg.Wait()
	if got := m.mask("kkkkkk"); got != "***" {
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
			m := newMasker(tc.secrets...)
			s := tc.secrets[0]
			limit := maskedLogLineMax + m.maxLen() // where the splitter cuts
			line := s + strings.Repeat("x", limit-len(s)-tc.tail) + s[:tc.tail]
			got := m.maskLogLine(line, true)
			if strings.Contains(got, tc.leak) || !strings.HasPrefix(got, "***xxx") {
				t.Fatalf("cut line ends %q", got[max(len(got)-20, 0):])
			}
		})
	}
}
