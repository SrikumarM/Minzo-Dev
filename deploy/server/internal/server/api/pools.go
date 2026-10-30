// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/batikair/pipelines/internal/server/rbac"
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

// poolUseJSON is what refers to a pool, for its delete dialog.
type poolUseJSON struct {
	Agents           int                `json:"agents"`
	Resources        []poolResourceJSON `json:"resources"` // its agents' environment resources, deleted with them
	Tokens           []string           `json:"tokens"`    // live tokens naming it
	Robots           []string           `json:"robots"`    // live robots naming it
	DeletedTokens    []string           `json:"deletedTokens"`
	DeletedRobots    []string           `json:"deletedRobots"`
	ActiveDispatches int                `json:"activeDispatches"`
}

type poolResourceJSON struct {
	Project     string `json:"project"`
	Environment string `json:"environment"`
	Name        string `json:"name"`
}

func toPoolUse(u store.PoolUse) poolUseJSON {
	out := poolUseJSON{Agents: u.Agents, Resources: []poolResourceJSON{}, Tokens: u.Tokens, Robots: u.Robots,
		DeletedTokens: u.DeletedTokens, DeletedRobots: u.DeletedRobots, ActiveDispatches: u.ActiveDispatches}
	for _, r := range u.Resources {
		out.Resources = append(out.Resources, poolResourceJSON(r))
	}
	return out
}

// poolDeleteAllowed refuses a pool delete that would remove agents, tokens or robots the caller
// may not delete everywhere: agents.delete, regtokens.revoke and robots.revoke at All.
func poolDeleteAllowed(c *call, u store.PoolUse) error {
	for _, need := range []struct {
		perm rbac.Permission
		n    int
	}{{rbac.AgentsDelete, u.Agents}, {rbac.RegTokensRevoke, len(u.DeletedTokens)}, {rbac.RobotsRevoke, len(u.DeletedRobots)}} {
		if need.n > 0 && c.p.Scope(need.perm, "") != rbac.All {
			return &apiError{status: http.StatusForbidden, code: "forbidden", reason: "permission", perm: string(need.perm),
				msg: "deleting this pool deletes what " + string(need.perm) + " guards; it needs that permission for all of them"}
		}
	}
	return nil
}

// poolDeletePreview answers what refers to a pool, so the dialog can say what a delete removes.
func (s *Server) poolDeletePreview(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("pool")
	}
	name, err := store.PoolNameByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return notFound("pool")
	}
	if err != nil {
		return err
	}
	u, err := store.PoolUseOf(c.ctx(), s.pool, id, name)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toPoolUse(u))
	return nil
}

// deletePool deletes a pool nothing refers to. With ?force=true and the pool's exact name in the
// body's confirm, it also deletes the pool's agents and takes the pool out of every token and
// robot; queued or running dispatches for it still block the delete. Either way a token or robot
// left with no pool is deleted, and the caller needs the permissions that delete what goes.
func (s *Server) deletePool(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("pool")
	}
	force := c.r.URL.Query().Get("force") == "true"
	var b struct{ Confirm string }
	if force {
		if err := decode(c, &b); err != nil {
			return err
		}
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		name, err := store.LockPool(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		if force && b.Confirm != name {
			return refused(http.StatusBadRequest, "confirm_mismatch", "confirm must be the pool name %q exactly", name)
		}
		u, err := store.PoolUseOf(c.ctx(), tx, id, name)
		if err != nil {
			return err
		}
		if force && u.ActiveDispatches > 0 {
			return refused(http.StatusConflict, "active_dispatches",
				"pool %q has %d queued or running jobs; cancel them or wait until they finish, then delete it", name, u.ActiveDispatches)
		}
		if !force && u.InUse() {
			return refused(http.StatusConflict, "pool_in_use", "pool %q is in use: %s", name, poolUses(u))
		}
		if err := poolDeleteAllowed(c, u); err != nil {
			return err
		}
		if err := store.DeletePool(c.ctx(), tx, id, name); err != nil {
			return err
		}
		return c.audit(tx, "pool.delete", "pool", itoa(id), map[string]any{"name": name, "force": force, "agents": u.Agents,
			"tokens": u.Tokens, "robots": u.Robots, "deletedTokens": u.DeletedTokens, "deletedRobots": u.DeletedRobots,
			"resources": len(u.Resources)})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("pool")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// poolUses lists what refers to a pool, for the pool_in_use message.
func poolUses(u store.PoolUse) string {
	var parts []string
	if u.Agents > 0 {
		parts = append(parts, fmt.Sprintf("%d agents", u.Agents))
	}
	if len(u.Tokens) > 0 {
		parts = append(parts, "registration tokens "+strings.Join(u.Tokens, ", "))
	}
	if len(u.Robots) > 0 {
		parts = append(parts, "robots "+strings.Join(u.Robots, ", "))
	}
	if u.ActiveDispatches > 0 {
		parts = append(parts, fmt.Sprintf("%d queued or running jobs", u.ActiveDispatches))
	}
	return strings.Join(parts, "; ") + "; delete it with force=true to delete its agents and take it out of those tokens and robots"
}
