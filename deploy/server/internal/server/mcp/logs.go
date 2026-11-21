// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"encoding/base64"
	"encoding/json"
)

// maxResult caps one tool answer. An assistant pays for every token it reads, and a job can hold
// far more log than any answer should carry (ADR 0059).
const maxResult = 128 << 10

// capResult trims a REST answer to maxResult bytes. A page of log lines loses whole lines from the end
// and carries the cursor of the last line kept, so the next call continues exactly there; any
// other answer is replaced by the notice, because dropping items out of a JSON body nothing here
// understands would hand the model something that is not what it asked for.
func capResult(body []byte, logPage bool) []byte {
	if len(body) <= maxResult {
		return body
	}
	if logPage {
		if out, ok := trimLogPage(body); ok {
			return out
		}
	}
	// shortcut: a non-log answer over the cap loses its cursor and has to be asked for again with
	// a smaller limit, model the list envelopes here once a list of 100 items regularly overflows
	notice, _ := json.Marshal(map[string]any{
		"truncated": true,
		"bytes":     len(body),
		"cap":       maxResult,
		"message":   "the answer is larger than the cap; ask again with a smaller limit",
	})
	return notice
}

// logLine is the part of a log line this package reads: enough to rebuild the route's cursor.
type logLine struct {
	StepSeq int `json:"stepSeq"`
	LineNo  int `json:"lineNo"`
}

// trimLogPage drops lines from the end of a log page until it fits, and re-encodes nextCursor as
// the logs route encodes it: base64url of {"s":stepSeq,"l":lineNo} of the last line kept. It
// reports false when the body is not a page of log lines, or when even one line does not fit.
//
// The cursor format is the one api.logCursor writes; a change there has to change this.
func trimLogPage(body []byte) ([]byte, bool) {
	var page struct {
		Items []json.RawMessage `json:"items"`
	}
	if json.Unmarshal(body, &page) != nil || len(page.Items) == 0 {
		return nil, false
	}
	// Each line costs its own bytes plus the comma between them; the envelope is the rest.
	room := maxResult - len(overhead)
	keep := 0
	for _, it := range page.Items {
		room -= len(it) + 1
		if room < 0 {
			break
		}
		keep++
	}
	if keep == 0 {
		return nil, false
	}
	var last logLine
	if json.Unmarshal(page.Items[keep-1], &last) != nil {
		return nil, false
	}
	cur, err := json.Marshal(struct {
		S int `json:"s"`
		L int `json:"l"`
	}{last.StepSeq, last.LineNo})
	if err != nil {
		return nil, false
	}
	out, err := json.Marshal(struct {
		Items      []json.RawMessage `json:"items"`
		NextCursor string            `json:"nextCursor"`
		Truncated  bool              `json:"truncated"`
	}{page.Items[:keep], base64.RawURLEncoding.EncodeToString(cur), true})
	if err != nil {
		return nil, false
	}
	return out, true
}

// overhead stands for the envelope trimLogPage writes around the lines it keeps: the field names
// and the longest cursor the logs route can produce.
var overhead = `{"items":[],"nextCursor":"` + base64.RawURLEncoding.EncodeToString(
	[]byte(`{"s":2147483647,"l":2147483647}`)) + `","truncated":true}`
