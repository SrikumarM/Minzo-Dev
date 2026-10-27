// SPDX-License-Identifier: Apache-2.0

// Package mask replaces secret values in text with ***. The agent masks a job's output with it
// (pass 1), and the server masks every text an agent sends before storing it (pass 2, ADR 0019).
package mask

import (
	"cmp"
	"encoding/base64"
	"net/url"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/batikair/pipelines/internal/protocol"
)

// LineMax is the length a log line is cut to after masking.
const LineMax = protocol.MaxLineBytes

// Masker replaces every secret value, and the encoded forms a step is likely to print, with ***.
// It only grows: a value once added stays masked for the rest of the job. It is safe for
// concurrent use, because the line reader adds values while the reporter masks records.
type Masker struct {
	mu      sync.RWMutex
	values  map[string]struct{}
	r       *strings.Replacer
	longest int
	short   bool // a held value is shorter than ***, so masking can lengthen text
}

// New returns a Masker holding values, such as the job token and the agent's own secret.
func New(values ...string) *Masker {
	m := &Masker{values: map[string]struct{}{}}
	m.Add(values...)
	return m
}

// Add masks each non-empty value from now on, with its standard base64, query-escaped and
// path-escaped forms; a multi-line value also masks each of its lines that is not blank.
func (m *Masker) Add(values ...string) {
	var forms []string
	for _, v := range values {
		if v == "" {
			continue
		}
		forms = append(forms, v, base64.StdEncoding.EncodeToString([]byte(v)), url.QueryEscape(v), url.PathEscape(v))
		if strings.ContainsAny(v, "\r\n") {
			for _, l := range strings.FieldsFunc(v, func(r rune) bool { return r == '\n' || r == '\r' }) {
				if strings.TrimSpace(l) != "" {
					forms = append(forms, l)
				}
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	grew := false
	for _, f := range forms {
		if _, ok := m.values[f]; !ok {
			m.values[f] = struct{}{}
			grew = true
		}
	}
	if !grew {
		return
	}
	// The replacer tries its pairs in order at each position, so the longest value goes first and
	// a secret that contains another is masked whole.
	keys := make([]string, 0, len(m.values))
	for k := range m.values {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int {
		if c := cmp.Compare(len(b), len(a)); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	pairs := make([]string, 0, 2*len(keys))
	for _, k := range keys {
		pairs = append(pairs, k, "***")
	}
	m.r = strings.NewReplacer(pairs...)
	m.longest = len(keys[0])
	m.short = len(keys[len(keys)-1]) < len("***")
}

// Mask returns s with every held value replaced by ***.
func (m *Masker) Mask(s string) string {
	m.mu.RLock()
	r := m.r
	m.mu.RUnlock()
	if r == nil {
		return s
	}
	return r.Replace(s)
}

// MaxLen is the byte length of the longest held value, so a line splitter can cut long lines
// with room for a secret that spans the cut.
func (m *Masker) MaxLen() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.longest
}

// MaskLine masks s and then cuts it to LineMax bytes on a character boundary, so a
// secret that spans the cut is never half shown. cut says the line splitter cut s: a secret that
// spans that cut leaves its start unmatched in the last MaxLen()-1 bytes of s, which become at
// most as many masked bytes, or three times as many while a held value is shorter than ***. Those
// are dropped, as masking earlier secrets may have pulled them inside LineMax.
func (m *Masker) MaskLine(s string, cut bool) string {
	t := m.Mask(s)
	if cut {
		m.mu.RLock()
		n := max(m.longest-1, 0)
		if m.short {
			n *= 3
		}
		m.mu.RUnlock()
		t = Cut(t, max(len(t)-n, 0))
	}
	return Cut(t, LineMax)
}

// Cut cuts s to at most n bytes on a character boundary.
func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
