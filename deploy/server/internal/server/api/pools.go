// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"unicode/utf8"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

type poolJSON struct {
	ID          int64           `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	AutoCreated bool            `json:"autoCreated"`
	Agents      agentCountsJSON `json:"agents"`
	CreatedAt   string          `json:"createdAt"`
}

type agentCountsJSON struct {
	Idle     int `json:"idle"`
	Busy     int `json:"busy"`
	Offline  int `json:"offline"`
	Disabled int `json:"disabled"`
}

func toPool(p store.Pool) poolJSON {
	a := p.Agents
	return poolJSON{ID: p.ID, Name: p.Name, Description: p.Description, AutoCreated: p.AutoCreated,
		Agents: agentCountsJSON{a.Idle, a.Busy, a.Offline, a.Disabled}, CreatedAt: ts(p.CreatedAt)}
}

func (s *Server) pools(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	ps, err := store.ListPools(c.ctx(), s.pool, after, limit)
	if err != nil {
		return err
	}
	items := make([]poolJSON, len(ps))
	for i, p := range ps {
		items[i] = toPool(p)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(p poolJSON) int64 { return p.ID }))
	return nil
}

func (s *Server) createPool(c *call) error {
	var b struct{ Name, Description string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if !nameRule.MatchString(b.Name) {
		return badName("name")
	}
	if utf8.RuneCountInString(b.Description) > 500 {
		return badRequest("description must be at most 500 characters")
	}
	var p store.Pool
	err := s.tx(c, func(tx pgx.Tx) (err error) {
		p, err = store.CreatePool(c.ctx(), tx, b.Name, b.Description, false)
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("pool %q exists; names ignore case", b.Name)
		}
		if err != nil {
			return err
		}
		return c.audit(tx, "pool.create", "pool", itoa(p.ID), map[string]any{"name": p.Name, "autoCreated": false})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, toPool(p))
	return nil
}
