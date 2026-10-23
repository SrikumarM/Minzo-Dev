// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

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
// base64url of {"s":stepSeq,"l":lineNo}, the line the next page continues after.
func (s *Server) dispatchLogs(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("dispatch")
	}
	limit := 1000
	if v := c.r.URL.Query().Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 {
			return badRequest("limit must be a whole number from 1")
		}
		limit = min(limit, 5000)
	}
	var cur logCursor
	if v := c.r.URL.Query().Get("cursor"); v != "" {
		b, err := base64.RawURLEncoding.DecodeString(v)
		if err != nil || json.Unmarshal(b, &cur) != nil || cur.S < 1 || cur.L < 1 {
			return badRequest("invalid cursor")
		}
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
	if c.r.URL.Query().Get("stream") == "1" {
		return s.streamLogs(c, id)
	}
	lines, err := store.LogPage(c.ctx(), s.pool, id, cur.S, cur.L, limit)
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
