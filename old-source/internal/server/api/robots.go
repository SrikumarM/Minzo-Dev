// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"

	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// robotRoutes declares the robot routes (plan R33-R39); table appends them (plan KTD3). Create
// and rotate mint a value that never expires, so they need a signed-in session (ADR 0022).
func (s *Server) robotRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm}, h: h}
	}
	sessionOnly := func(rt route) route { rt.SessionOnly = true; return rt }
	return []route{
		r("GET", "/api/robots", rbac.RobotsView, s.robots),
		sessionOnly(r("POST", "/api/robots", rbac.RobotsCreate, s.createRobot)),
		sessionOnly(r("POST", "/api/robots/{id}/rotate", rbac.RobotsRotate, s.rotateRobot)),
		r("POST", "/api/robots/{id}/revoke", rbac.RobotsRevoke, s.revokeRobot),
	}
}

// robotJSON is a robot: a registration token that never expires and never creates pools (plan
// R36, R38). Its agents are listed by GET /api/agents?registeredBy={id}.
type robotJSON struct {
	ID                  int64    `json:"id"`
	Name                string   `json:"name"`
	AllowedPools        []string `json:"allowedPools"`
	AllowedEnvironments []string `json:"allowedEnvironments"`
	StartDisabled       bool     `json:"startDisabled"`
	MaxUses             *int     `json:"maxUses"`
	Uses                int      `json:"uses"`
	LastUsedAt          *string  `json:"lastUsedAt"`
	RotatedAt           *string  `json:"rotatedAt"`
	RevokedAt           *string  `json:"revokedAt"`
	CreatedBy           string   `json:"createdBy"` // username, "" once the user is gone
	CreatedAt           string   `json:"createdAt"`
	// Token is the value, returned once by create and rotate.
	Token string `json:"token,omitempty"`
}

func toRobot(t store.RegToken) robotJSON {
	return robotJSON{ID: t.ID, Name: t.Name, AllowedPools: t.AllowedPools, AllowedEnvironments: t.AllowedEnvironments,
		StartDisabled: t.StartDisabled, MaxUses: t.MaxUses, Uses: t.Uses, LastUsedAt: optTS(t.LastUsedAt),
		RotatedAt: optTS(t.RotatedAt), RevokedAt: optTS(t.RevokedAt), CreatedBy: t.CreatedByName, CreatedAt: ts(t.CreatedAt)}
}

func (s *Server) robots(c *call) error {
	ts, limit, err := s.listRegTokens(c, store.KindRobot, rbac.RobotsView)
	if err != nil {
		return err
	}
	items := make([]robotJSON, len(ts))
	for i, t := range ts {
		items[i] = toRobot(t)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(t robotJSON) int64 { return t.ID }))
	return nil
}

func (s *Server) createRobot(c *call) error {
	t, value, err := s.newRegToken(c, store.KindRobot)
	if err != nil {
		return err
	}
	out := toRobot(t)
	out.Token = value
	writeJSON(c.w, http.StatusCreated, out)
	return nil
}

// rotateRobot gives the robot a new value; the old one stops at once, and the agents it
// registered keep their own secrets (plan R36). A revoked robot stays revoked.
func (s *Server) rotateRobot(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("robot")
	}
	value, hash := auth.NewRegToken()
	var t store.RegToken
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := c.hold(tx); err != nil {
			return err
		}
		t, err = store.RegTokenByID(c.ctx(), tx, id, store.KindRobot)
		if errors.Is(err, store.ErrNotFound) {
			return notFound("robot")
		}
		if err != nil {
			return err
		}
		if err := access(c, rbac.RobotsRotate, "", store.Owns(t.CreatedBy, c.p.User.ID), "robot"); err != nil {
			return err
		}
		if t.RevokedAt != nil {
			return conflictErr("robot %q is revoked; create a new robot instead", t.Name)
		}
		if t, err = store.RotateRobot(c.ctx(), tx, id, hash); err != nil {
			return err
		}
		return c.audit(tx, "robot.rotate", "robot", itoa(id), map[string]any{"name": t.Name})
	})
	if err != nil {
		return err
	}
	out := toRobot(t)
	out.Token = value
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// revokeRobot refuses the robot from now on, for good. Revoking it again succeeds and keeps the
// first revocation time.
func (s *Server) revokeRobot(c *call) error {
	return s.revokeKind(c, store.KindRobot, rbac.RobotsRevoke, "robot", "robot")
}
