// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
)

type eventJSON struct {
	ID         int64          `json:"id"`
	At         string         `json:"at"`
	Actor      *string        `json:"actor"`
	Action     string         `json:"action"`
	TargetType string         `json:"targetType"`
	TargetID   string         `json:"targetId"`
	Data       map[string]any `json:"data"`
}

// audit lists audit rows newest first. Filters: actor (username), action, targetType with
// targetId, since (inclusive) and until (exclusive) as RFC 3339 times.
func (s *Server) audit(c *call) error {
	limit, before, err := page(c)
	if err != nil {
		return err
	}
	q := c.r.URL.Query()
	f := store.AuditFilter{Actor: q.Get("actor"), Action: q.Get("action"), TargetType: q.Get("targetType"),
		TargetID: q.Get("targetId"), Before: before, Limit: limit}
	if f.TargetID != "" && f.TargetType == "" {
		return badRequest("targetId needs targetType")
	}
	for name, dst := range map[string]*time.Time{"since": &f.Since, "until": &f.Until} {
		if v := q.Get(name); v != "" {
			if *dst, err = time.Parse(time.RFC3339, v); err != nil {
				return badRequest("%s must be an RFC 3339 time", name)
			}
		}
	}
	es, err := store.ListAudit(c.ctx(), s.pool, f)
	if err != nil {
		return err
	}
	items := make([]eventJSON, len(es))
	for i, e := range es {
		items[i] = eventJSON{ID: e.ID, At: e.At.UTC().Format(time.RFC3339Nano), Action: e.Action,
			TargetType: e.TargetType, TargetID: e.TargetID, Data: e.Data}
		if e.ActorID != 0 {
			items[i].Actor = &es[i].Actor
		}
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(e eventJSON) int64 { return e.ID }))
	return nil
}
