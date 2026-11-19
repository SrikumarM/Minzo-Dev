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
	"github.com/batikair/pipelines/internal/server/rbac"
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
	return regTokenJSON{ID: t.ID, Name: t.Name, AllowedPools: t.AllowedPools, AllowedEnvironments: t.AllowedEnvironments,
		AutoCreate: t.AutoCreate, StartDisabled: t.StartDisabled, ExpiresAt: ts(t.ExpiresAt), MaxUses: t.MaxUses,
		Uses: t.Uses, RevokedAt: optTS(t.RevokedAt), CreatedAt: ts(t.CreatedAt)}
}

// globalListOwner returns nil when the caller holds the Global-judged perm at All, else their
// id: at Own, a global list keeps only the caller's items (plan R18, ADR 0022 Grants).
func globalListOwner(c *call, perm rbac.Permission) *int64 {
	if c.p.Scope(perm, "") == rbac.All {
		return nil
	}
	return &c.p.User.ID
}

// listRegTokens returns one page of the tokens or robots of kind the caller may see under perm.
func (s *Server) listRegTokens(c *call, kind string, perm rbac.Permission) ([]store.RegToken, int, error) {
	limit, after, err := page(c)
	if err != nil {
		return nil, 0, err
	}
	ts, err := store.ListRegTokens(c.ctx(), s.pool, kind, globalListOwner(c, perm), after, limit)
	return ts, limit, err
}

func (s *Server) regTokens(c *call) error {
	ts, limit, err := s.listRegTokens(c, store.KindToken, rbac.RegTokensView)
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
	t, value, err := s.newRegToken(c, store.KindToken)
	if err != nil {
		return err
	}
	out := toRegToken(t)
	out.Token = value
	writeJSON(c.w, http.StatusCreated, out)
	return nil
}

// newRegToken checks the create body of a token or robot of kind, stores it and audits
// regtoken.create or robot.create (plan R33-R36). It returns the stored row and its value.
func (s *Server) newRegToken(c *call, kind string) (store.RegToken, string, error) {
	t, err := regTokenBody(c, kind)
	if err != nil {
		return store.RegToken{}, "", err
	}
	value, hash := auth.NewRegToken()
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if err := c.hold(tx); err != nil {
			return err
		}
		if err := checkTargets(c, tx, &t); err != nil {
			return err
		}
		if t, err = store.CreateRegToken(c.ctx(), tx, t, hash); err != nil {
			return err
		}
		data := map[string]any{"name": t.Name, "allowedPools": t.AllowedPools, "allowedEnvironments": t.AllowedEnvironments,
			"startDisabled": t.StartDisabled, "maxUses": t.MaxUses}
		if kind == store.KindRobot {
			return c.audit(tx, "robot.create", "robot", itoa(t.ID), data)
		}
		data["autoCreate"], data["expiresAt"] = t.AutoCreate, ts(t.ExpiresAt)
		return c.audit(tx, "regtoken.create", "regtoken", itoa(t.ID), data)
	})
	return t, value, err
}

// regTokenBody reads and checks the body of a token or robot of kind: the create body, which a
// robot edit also takes. The caller still runs checkTargets inside its transaction.
func regTokenBody(c *call, kind string) (store.RegToken, error) {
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
		return store.RegToken{}, err
	}
	if n := utf8.RuneCountInString(b.Name); n < 1 || n > 100 {
		return store.RegToken{}, badRequest("name must be 1 to 100 characters")
	}
	if len(b.AllowedPools) == 0 {
		return store.RegToken{}, badRequest("allowedPools must name at least one pool")
	}
	for _, p := range b.AllowedPools {
		if !nameRule.MatchString(p) {
			return store.RegToken{}, badName(fmt.Sprintf("pool %q", p))
		}
	}
	for _, e := range b.AllowedEnvironments {
		project, name, ok := strings.Cut(e, "/")
		if !ok || !nameRule.MatchString(project) || !nameRule.MatchString(name) {
			return store.RegToken{}, badRequest("environment %q must be written project/environment", e)
		}
	}
	now := time.Now()
	switch {
	case kind == store.KindRobot && b.AutoCreate: // plan R34: a robot never creates pools
		return store.RegToken{}, badRequest("a robot cannot auto-create pools")
	case kind == store.KindRobot && b.ExpiresAt != nil: // plan R36
		return store.RegToken{}, badRequest("a robot never expires; leave expiresAt out")
	case kind == store.KindToken && (b.ExpiresAt == nil || !b.ExpiresAt.After(now) || b.ExpiresAt.After(now.AddDate(0, 0, 365))):
		return store.RegToken{}, badRequest("expiresAt must be a time in the next 365 days")
	}
	if b.MaxUses != nil && *b.MaxUses < 1 {
		return store.RegToken{}, badRequest("maxUses must be at least 1, or left out for no limit")
	}
	t := store.RegToken{Kind: kind, Name: b.Name, AllowedPools: dedupe(b.AllowedPools), AllowedEnvironments: dedupe(b.AllowedEnvironments),
		AutoCreate: b.AutoCreate, StartDisabled: b.StartDisabled, MaxUses: b.MaxUses, CreatedBy: &c.p.User.ID}
	if b.ExpiresAt != nil {
		t.ExpiresAt = *b.ExpiresAt
	}
	return t, nil
}

// checkTargets spells t's pools and environments as stored and refuses one that does not exist
// (ADR 0022), except the pools of a token that may create them (plan Outstanding Questions
// default).
func checkTargets(c *call, tx pgx.Tx, t *store.RegToken) error {
	ps, es, err := store.CanonicalTargets(c.ctx(), tx, t.AllowedPools, t.AllowedEnvironments)
	if err != nil {
		return err
	}
	t.AllowedPools, t.AllowedEnvironments = dedupe(ps), dedupe(es)
	pools := t.AllowedPools
	if t.AutoCreate {
		pools = nil
	}
	missing, err := store.MissingTarget(c.ctx(), tx, pools, t.AllowedEnvironments)
	if err != nil {
		return err
	}
	if missing != "" {
		return badRequest("%s does not exist", missing)
	}
	return nil
}

// revokeRegToken refuses the token from now on. Revoking it again succeeds and keeps the first
// revocation time.
func (s *Server) revokeRegToken(c *call) error {
	return s.revokeKind(c, store.KindToken, rbac.RegTokensRevoke, "registration token", "regtoken")
}

// revokeKind revokes the token or robot of kind in the path, audited as <target>.revoke with its
// name. An item outside the caller's view scope of perm's area is not found (plan R20).
func (s *Server) revokeKind(c *call, kind string, perm rbac.Permission, what, target string) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound(what)
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		t, err := store.RegTokenByID(c.ctx(), tx, id, kind)
		if errors.Is(err, store.ErrNotFound) {
			return notFound(what)
		}
		if err != nil {
			return err
		}
		if err := access(c, perm, "", store.Owns(t.CreatedBy, c.p.User.ID), what); err != nil {
			return err
		}
		if err := store.RevokeRegToken(c.ctx(), tx, id); err != nil {
			return err
		}
		return c.audit(tx, target+".revoke", target, itoa(id), map[string]any{"name": t.Name})
	})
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
