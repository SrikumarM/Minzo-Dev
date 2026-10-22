// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

type regTokenJSON struct {
	ID                  int64    `json:"id"`
	Name                string   `json:"name"`
	AllowedPools        []string `json:"allowedPools"`
	AllowedEnvironments []string `json:"allowedEnvironments"`
	AutoCreate          bool     `json:"autoCreate"`
	StartDisabled       bool     `json:"startDisabled"`
	ExpiresAt           string   `json:"expiresAt"`
	MaxUses             *int     `json:"maxUses"`
	Uses                int      `json:"uses"`
	RevokedAt           *string  `json:"revokedAt"`
	CreatedAt           string   `json:"createdAt"`
	// Token is the value, returned once at creation.
	Token string `json:"token,omitempty"`
}

func toRegToken(t store.RegToken) regTokenJSON {
	out := regTokenJSON{ID: t.ID, Name: t.Name, AllowedPools: t.AllowedPools, AllowedEnvironments: t.AllowedEnvironments,
		AutoCreate: t.AutoCreate, StartDisabled: t.StartDisabled, ExpiresAt: ts(t.ExpiresAt), MaxUses: t.MaxUses,
		Uses: t.Uses, CreatedAt: ts(t.CreatedAt)}
	if t.RevokedAt != nil {
		s := ts(*t.RevokedAt)
		out.RevokedAt = &s
	}
	return out
}

func (s *Server) regTokens(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	ts, err := store.ListRegTokens(c.ctx(), s.pool, after, limit)
	if err != nil {
		return err
	}
	items := make([]regTokenJSON, len(ts))
	for i, t := range ts {
		items[i] = toRegToken(t)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(t regTokenJSON) int64 { return t.ID }))
	return nil
}

// createRegToken makes a registration token. API tokens may call it, so fleet rollouts can be
// scripted (docs/runbooks/rotate-registration-token-and-agent-secret.md).
func (s *Server) createRegToken(c *call) error {
	var b struct {
		Name                string
		AllowedPools        []string
		AllowedEnvironments []string
		AutoCreate          bool
		StartDisabled       bool
		ExpiresAt           *time.Time
		MaxUses             *int
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if n := utf8.RuneCountInString(b.Name); n < 1 || n > 100 {
		return badRequest("name must be 1 to 100 characters")
	}
	if len(b.AllowedPools) == 0 {
		return badRequest("allowedPools must name at least one pool")
	}
	for _, p := range b.AllowedPools {
		if !projectRule.MatchString(p) {
			return badName(fmt.Sprintf("pool %q", p))
		}
	}
	for _, e := range b.AllowedEnvironments {
		project, name, ok := strings.Cut(e, "/")
		if !ok || !projectRule.MatchString(project) || !projectRule.MatchString(name) {
			return badRequest("environment %q must be written project/environment", e)
		}
	}
	now := time.Now()
	if b.ExpiresAt == nil || !b.ExpiresAt.After(now) || b.ExpiresAt.After(now.AddDate(0, 0, 365)) {
		return badRequest("expiresAt must be a time in the next 365 days")
	}
	if b.MaxUses != nil && *b.MaxUses < 1 {
		return badRequest("maxUses must be at least 1, or left out for no limit")
	}
	value, hash := auth.NewRegToken()
	t := store.RegToken{Name: b.Name, AllowedPools: dedupe(b.AllowedPools), AllowedEnvironments: dedupe(b.AllowedEnvironments),
		AutoCreate: b.AutoCreate, StartDisabled: b.StartDisabled, ExpiresAt: *b.ExpiresAt, MaxUses: b.MaxUses, CreatedBy: &c.p.User.ID}
	err := s.tx(c, func(tx pgx.Tx) (err error) {
		if err := c.hold(tx); err != nil {
			return err
		}
		if t, err = store.CreateRegToken(c.ctx(), tx, t, hash); err != nil {
			return err
		}
		return c.audit(tx, "regtoken.create", "regtoken", itoa(t.ID), map[string]any{"name": t.Name,
			"allowedPools": t.AllowedPools, "allowedEnvironments": t.AllowedEnvironments, "autoCreate": t.AutoCreate,
			"startDisabled": t.StartDisabled, "expiresAt": ts(t.ExpiresAt), "maxUses": t.MaxUses})
	})
	if err != nil {
		return err
	}
	out := toRegToken(t)
	out.Token = value
	writeJSON(c.w, http.StatusCreated, out)
	return nil
}

// revokeRegToken refuses the token from now on. Revoking it again succeeds and keeps the first
// revocation time.
func (s *Server) revokeRegToken(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.RevokeRegToken(c.ctx(), tx, id); err != nil {
			return err
		}
		return c.audit(tx, "regtoken.revoke", "regtoken", itoa(id), nil)
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("registration token")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// dedupe drops repeated values, keeping the first of each.
func dedupe(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
