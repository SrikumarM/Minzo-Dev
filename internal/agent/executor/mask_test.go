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
	got := m.maskLogLine(line)
	if strings.Contains(got, "s") || !strings.HasSuffix(got, "***tail") {
		t.Fatalf("secret spanning the cut leaked or was lost: ...%q", got[len(got)-20:])
	}
	long := "x" + strings.Repeat("é", maskedLogLineMax) // byte maskedLogLineMax falls inside an é
	if got := m.maskLogLine(long); len(got) != maskedLogLineMax-1 || !strings.HasSuffix(got, "é") {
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
