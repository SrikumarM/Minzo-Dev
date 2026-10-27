// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

type agentJSON struct {
	ID                int64              `json:"id"`
	Pool              string             `json:"pool"`
	Name              string             `json:"name"`
	Hostname          string             `json:"hostname"`
	OS                string             `json:"os"`
	Arch              string             `json:"arch"`
	Version           string             `json:"version"`
	Status            string             `json:"status"`
	Enabled           bool               `json:"enabled"`
	LastHeartbeatAt   *string            `json:"lastHeartbeatAt"`
	CurrentDispatchID *int64             `json:"currentDispatchId"`
	Capabilities      map[string]string  `json:"capabilities"`
	UserCapabilities  map[string]string  `json:"userCapabilities"`
	Environments      []store.Membership `json:"environments"`
	RegisteredAt      string             `json:"registeredAt"`
}

func toAgent(a store.Agent) agentJSON {
	out := agentJSON{ID: a.ID, Pool: a.Pool, Name: a.Name, Hostname: a.Hostname, OS: a.OS, Arch: a.Arch, Version: a.Version,
		Status: a.State, Enabled: a.Enabled, CurrentDispatchID: a.CurrentDispatchID, Capabilities: a.SystemCapabilities,
		UserCapabilities: a.UserCapabilities, Environments: a.Environments, RegisteredAt: ts(a.RegisteredAt)}
	if a.LastHeartbeatAt != nil {
		s := ts(*a.LastHeartbeatAt)
		out.LastHeartbeatAt = &s
	}
	return out
}

// agentStates are the values of an agent's status and of the ?status= filter.
var agentStates = map[string]bool{"idle": true, "busy": true, "offline": true, "disabled": true}

// agents lists agents, filtered by ?pool=, ?status= and ?registeredBy= (the id of the token or
// robot that last registered them, plan R38). At Own, only agents that the caller's tokens and
// robots registered are listed (plan R18).
func (s *Server) agents(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	q := c.r.URL.Query()
	f := store.AgentFilter{Pool: q.Get("pool"), State: q.Get("status"), Owner: globalListOwner(c, rbac.AgentsView)}
	if f.State != "" && !agentStates[f.State] {
		return badRequest("status must be idle, busy, offline or disabled")
	}
	if v := q.Get("registeredBy"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return badRequest("registeredBy must be the id of a registration token or robot")
		}
		f.RegisteredBy = &id
	}
	as, err := store.ListAgents(c.ctx(), s.pool, f, after, limit)
	if err != nil {
		return err
	}
	items := make([]agentJSON, len(as))
	for i, a := range as {
		items[i] = toAgent(a)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(a agentJSON) int64 { return a.ID }))
	return nil
}

// updateAgent enables or disables an agent and replaces its user capabilities as a whole; an
// empty map clears them.
func (s *Server) updateAgent(c *call) error {
	var b struct {
		Enabled          *bool
		UserCapabilities map[string]string
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Enabled == nil && b.UserCapabilities == nil {
		return badRequest("send enabled, userCapabilities or both")
	}
	if err := checkCapabilities(b.UserCapabilities); err != nil {
		return err
	}
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("agent")
	}
	var a store.Agent
	err = s.tx(c, func(tx pgx.Tx) error {
		cur, err := store.AgentByID(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		if err := access(c, rbac.AgentsEdit, "", store.Owns(cur.Owner, c.p.User.ID), "agent"); err != nil {
			return err
		}
		if err := store.UpdateAgent(c.ctx(), tx, id, b.Enabled, b.UserCapabilities); err != nil {
			return err
		}
		data := map[string]any{}
		if b.Enabled != nil {
			data["enabled"] = *b.Enabled
		}
		if b.UserCapabilities != nil {
			data["userCapabilities"] = b.UserCapabilities
		}
		if err := c.audit(tx, "agent.update", "agent", itoa(id), data); err != nil {
			return err
		}
		a, err = store.AgentByID(c.ctx(), tx, id)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("agent")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toAgent(a))
	return nil
}

// checkCapabilities checks user capabilities. Demands match names ignoring case, so two names
// that differ only in case are refused.
func checkCapabilities(caps map[string]string) error {
	seen := map[string]bool{}
	for k, v := range caps {
		if n := utf8.RuneCountInString(k); n < 1 || n > 100 || strings.ContainsAny(k, " \t\r\n") {
			return badRequest("capability name %q must be 1 to 100 characters without spaces", k)
		}
		if utf8.RuneCountInString(v) > 1000 {
			return badRequest("capability %q: value must be at most 1000 characters", k)
		}
		if seen[strings.ToLower(k)] {
			return badRequest("capability %q is given twice; names ignore case", k)
		}
		seen[strings.ToLower(k)] = true
	}
	return nil
}

// deleteAgent removes an agent and its environment resources. Its secret stops working at once,
// and the dispatches it ran or was pinned to fail with AgentLost.
func (s *Server) deleteAgent(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("agent")
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		a, err := store.AgentByID(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		if err := access(c, rbac.AgentsDelete, "", store.Owns(a.Owner, c.p.User.ID), "agent"); err != nil {
			return err
		}
		if err := store.DeleteAgent(c.ctx(), tx, id); err != nil {
			return err
		}
		return c.audit(tx, "agent.delete", "agent", itoa(id), map[string]any{"name": a.Name, "pool": a.Pool})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("agent")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
