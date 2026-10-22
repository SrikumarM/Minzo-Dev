// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"encoding/base64"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/batikair/pipelines/internal/protocol"
)

// maskedLogLineMax is the length a log line is cut to after masking.
const maskedLogLineMax = protocol.MaxLineBytes

// masker replaces every secret value, and the encoded forms a step is likely to print, with ***.
// It only grows: a value once added stays masked for the rest of the job. It is safe for
// concurrent use, because the line reader adds values while the reporter masks records.
type masker struct {
	mu      sync.RWMutex
	values  map[string]struct{}
	r       *strings.Replacer
	longest int
	short   bool // a held value is shorter than ***, so masking can lengthen text
}

// newMasker returns a masker holding values, such as the job token and the agent's own secret.
func newMasker(values ...string) *masker {
	m := &masker{values: map[string]struct{}{}}
	m.add(values...)
	return m
}

// add masks each non-empty value from now on, with its standard base64, query-escaped and
// path-escaped forms; a multi-line value also masks each of its lines that is not blank.
func (m *masker) add(values ...string) {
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

// mask returns s with every held value replaced by ***.
func (m *masker) mask(s string) string {
	m.mu.RLock()
	r := m.r
	m.mu.RUnlock()
	if r == nil {
		return s
	}
	return r.Replace(s)
}

// maxLen is the byte length of the longest held value, so a line splitter can cut long lines
// with room for a secret that spans the cut.
func (m *masker) maxLen() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.longest
}

// maskLogLine masks s and then cuts it to maskedLogLineMax bytes on a character boundary, so a
// secret that spans the cut is never half shown. cut says the line splitter cut s: a secret that
// spans that cut leaves its start unmatched in the last maxLen()-1 bytes of s, which become at
// most as many masked bytes, or three times as many while a held value is shorter than ***. Those
// are dropped, as masking earlier secrets may have pulled them inside maskedLogLineMax.
func (m *masker) maskLogLine(s string, cut bool) string {
	t := m.mask(s)
	if cut {
		m.mu.RLock()
		n := max(m.longest-1, 0)
		if m.short {
			n *= 3
		}
		m.mu.RUnlock()
		t = reportCut(t, max(len(t)-n, 0))
	}
	return reportCut(t, maskedLogLineMax)
}
