// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
)

type logLineJSON struct {
	StepSeq int    `json:"stepSeq"`
	LineNo  int    `json:"lineNo"`
	TS      string `json:"ts"`
	Text    string `json:"text"`
}

func toLogLine(l store.StoredLine) logLineJSON {
	return logLineJSON{StepSeq: l.StepSeq, LineNo: l.LineNo, TS: l.TS.UTC().Format("2006-01-02T15:04:05.000Z07:00"), Text: l.Text}
}

// logCursor is the position a page of log lines continues after.
type logCursor struct {
	S int `json:"s"`
	L int `json:"l"`
}

// dispatchLogs returns a page of a dispatch's stored log lines, or streams them, to a caller who
// sees its run (R28, plan R18). ?limit= defaults to 1,000 and is clamped to 5,000; the cursor is
// base64url of {"s":stepSeq,"l":lineNo}, the line the next page continues after, and step 0 is the
// job's init step. ?step=N keeps one step's lines. ?step=N&q=text answers instead with the numbers
// of the first 200 lines of that step that hold the text, ignoring case. ?format=raw downloads the
// lines as plain text, one per line, with ?ts=1 each behind its timestamp (ADR 0026).
func (s *Server) dispatchLogs(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("dispatch")
	}
	qs := c.r.URL.Query()
	limit := 1000
	if v := qs.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 {
			return badRequest("limit must be a whole number from 1")
		}
		limit = min(limit, 5000)
	}
	var cur logCursor
	if v := qs.Get("cursor"); v != "" {
		b, err := base64.RawURLEncoding.DecodeString(v)
		if err != nil || json.Unmarshal(b, &cur) != nil || cur.S < 0 || cur.L < 1 {
			return badRequest("invalid cursor")
		}
	}
	step := -1 // every step
	if v := qs.Get("step"); v != "" {
		if step, err = strconv.Atoi(v); err != nil || step < 0 {
			return badRequest("step must be a whole number from 0")
		}
	}
	search := qs.Get("q")
	switch {
	case qs.Get("format") != "" && qs.Get("format") != "raw":
		return badRequest("format must be raw")
	case search != "" && step < 0:
		return badRequest("q needs step")
	case len(search) > 200:
		return badRequest("q must be at most 200 bytes")
	case !utf8.ValidString(search) || strings.ContainsRune(search, 0): // PostgreSQL text holds neither
		return badRequest("q must be valid UTF-8 text without NUL")
	}
	r, err := store.RunOfDispatch(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) { // a dispatch without a run is hidden alike
		return notFound("dispatch")
	}
	if err != nil {
		return err
	}
	if err := access(c, rbac.RunsView, r.Project, c.ownsRun(r), "dispatch"); err != nil {
		return err
	}
	switch {
	case qs.Get("stream") == "1":
		return s.streamLogs(c, id)
	case qs.Get("format") == "raw":
		return s.rawLog(c, id, step, qs.Get("ts") == "1")
	case search != "":
		lines, more, err := store.SearchLog(c.ctx(), s.pool, id, step, search)
		if errors.Is(err, store.ErrSearchTimeout) {
			return unprocessable(nil, "the search took too long; search a shorter step or a longer text")
		}
		if errors.Is(err, store.ErrInvalid) {
			return badRequest("q cannot be searched for")
		}
		if err != nil {
			return err
		}
		writeJSON(c.w, http.StatusOK, struct {
			Step  int   `json:"step"`
			Lines []int `json:"lines"`
			More  bool  `json:"more"`
		}{step, append([]int{}, lines...), more})
		return nil
	}
	lines, err := pageLines(c, id, step, cur, limit)
	if err != nil {
		return err
	}
	items := make([]logLineJSON, len(lines))
	for i, l := range lines {
		items[i] = toLogLine(l)
	}
	out := list{Items: items}
	if len(lines) == limit {
		b, _ := json.Marshal(logCursor{S: lines[limit-1].StepSeq, L: lines[limit-1].LineNo})
		next := base64.RawURLEncoding.EncodeToString(b)
		out.NextCursor = &next
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// pageLines reads one page of dispatch id's lines after cur, of step when step is not -1.
func pageLines(c *call, id int64, step int, cur logCursor, limit int) ([]store.StoredLine, error) {
	if step >= 0 {
		return store.LogStepPage(c.ctx(), c.s.pool, id, step, cur.L, limit)
	}
	return store.LogPage(c.ctx(), c.s.pool, id, cur.S, cur.L, limit)
}

// rawLog writes dispatch id's lines, of step when step is not -1, as a plain text download, one
// page at a time, so the server never holds more than one page. Once the first byte is written an
// error ends the download instead of writing a JSON body.
func (s *Server) rawLog(c *call, id int64, step int, withTime bool) error {
	name := "dispatch-" + strconv.FormatInt(id, 10)
	if step >= 0 {
		name += "-step-" + strconv.Itoa(step)
	}
	h := c.w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="`+name+`.log"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	c.w.WriteHeader(http.StatusOK)
	var buf bytes.Buffer
	var cur logCursor
	for {
		lines, err := pageLines(c, id, step, cur, rawPage)
		if err != nil {
			if c.ctx().Err() == nil {
				s.log.Error("raw log", "dispatch", id, "err", err)
			}
			return nil
		}
		buf.Reset()
		for _, l := range lines {
			if withTime {
				buf.WriteString(l.TS.UTC().Format(time.RFC3339Nano))
				buf.WriteByte(' ')
			}
			buf.WriteString(l.Text)
			buf.WriteByte('\n')
		}
		if _, err := c.w.Write(buf.Bytes()); err != nil || len(lines) < rawPage {
			return nil
		}
		cur = logCursor{S: lines[len(lines)-1].StepSeq, L: lines[len(lines)-1].LineNo}
	}
}

// rawPage is how many lines a raw download reads at a time.
const rawPage = 1000
