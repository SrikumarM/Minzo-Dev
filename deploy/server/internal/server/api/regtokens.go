// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// regTokenRoutes declares the routes that change one token (ADR 0056); table appends them. Edit
// and rotate need a signed-in session: an edit widens what an existing value reaches, and a rotate
// mints a value, so neither may be done with a stolen API token. Renew and revoke may, because
// neither hands out a new credential.
func (s *Server) regTokenRoutes() []route {
	sessionOnly := func(method, pattern string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, SessionOnly: true}, h: h}
	}
	return []route{
		critical("regtoken.save", sessionOnly("PUT", "/api/regtokens/{id}", rbac.RegTokensCreate, s.editRegToken)),
		critical("regtoken.save", sessionOnly("POST", "/api/regtokens/{id}/rotate", rbac.RegTokensRotate, s.rotateRegToken)),
	}
}

type regTokenJSON struct {
	ID                  int64    `json:"id"`
	Name                string   `json:"name"`
	AllowedPools        []string `json:"allowedPools"`
	AllowedEnvironments []string `json:"allowedEnvironments"`
	AutoCreate          bool     `json:"autoCreate"`
	StartDisabled       bool     `json:"startDisabled"`
	OwnAgentsOnly       bool     `json:"ownAgentsOnly"`
	ExpiresAt           string   `json:"expiresAt"`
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

func toRegToken(t store.RegToken) regTokenJSON {
	return regTokenJSON{ID: t.ID, Name: t.Name, AllowedPools: t.AllowedPools, AllowedEnvironments: t.AllowedEnvironments,
		AutoCreate: t.AutoCreate, StartDisabled: t.StartDisabled, OwnAgentsOnly: t.OwnAgentsOnly, ExpiresAt: ts(t.ExpiresAt),
		MaxUses: t.MaxUses, Uses: t.Uses, LastUsedAt: optTS(t.LastUsedAt), RotatedAt: optTS(t.RotatedAt),
		RevokedAt: optTS(t.RevokedAt), CreatedBy: t.CreatedByName, CreatedAt: ts(t.CreatedAt)}
}

// globalListOwner returns nil when the caller holds the Global-judged perm at All, else their
// id: at Own, a global list keeps only the caller's items (plan R18, ADR 0022 Grants).
func globalListOwner(c *call, perm rbac.Permission) *int64 {
	if c.p.Scope(perm, "") == rbac.All {
		return nil
	}
	return &c.p.User.ID
}

func (s *Server) regTokens(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	ts, err := store.ListRegTokens(c.ctx(), s.pool, globalListOwner(c, rbac.RegTokensView), after, limit)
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
// createRegToken checks the create body, stores the token and audits regtoken.create (plan
// R33-R36). API tokens may call it, so fleet rollouts can be scripted.
func (s *Server) createRegToken(c *call) error {
	var b struct {
		Name                string
		AllowedPools        []string
		AllowedEnvironments []string
		AutoCreate          bool
		StartDisabled       bool
		OwnAgentsOnly       bool
		ExpiresAt           *time.Time
		MaxUses             *int
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	t, err := regTokenFields(b.Name, b.AllowedPools, b.AllowedEnvironments, b.StartDisabled, b.OwnAgentsOnly, b.MaxUses, c)
	if err != nil {
		return err
	}
	st, err := s.policy(c.ctx())
	if err != nil {
		return err
	}
	now := time.Now()
	if b.ExpiresAt == nil || !b.ExpiresAt.After(now) || b.ExpiresAt.After(now.AddDate(0, 0, st.TokenMaxDays)) {
		return badRequest("expiresAt must be a time in the next %d days", st.TokenMaxDays)
	}
	t.AutoCreate, t.ExpiresAt = b.AutoCreate, *b.ExpiresAt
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
		return c.audit(tx, "regtoken.create", "regtoken", itoa(t.ID), map[string]any{"name": t.Name,
			"allowedPools": t.AllowedPools, "allowedEnvironments": t.AllowedEnvironments, "startDisabled": t.StartDisabled,
			"ownAgentsOnly": t.OwnAgentsOnly, "maxUses": t.MaxUses, "autoCreate": t.AutoCreate, "expiresAt": ts(t.ExpiresAt)})
	})
	if err != nil {
		return err
	}
	out := toRegToken(t)
	out.Token = value
	writeJSON(c.w, http.StatusCreated, out)
	return nil
}

// editRegToken replaces a token's name, pools, environments, startDisabled, ownAgentsOnly and
// maxUses; the value stays, and so does the expiry, which moves only through /renew. Agents it
// already registered keep their pool and environments: the change applies to registrations from
// now on. A revoked token answers 409.
func (s *Server) editRegToken(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("registration token")
	}
	var b struct {
		Name                string
		AllowedPools        []string
		AllowedEnvironments []string
		StartDisabled       bool
		OwnAgentsOnly       bool
		MaxUses             *int
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	t, err := regTokenFields(b.Name, b.AllowedPools, b.AllowedEnvironments, b.StartDisabled, b.OwnAgentsOnly, b.MaxUses, c)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := c.hold(tx); err != nil {
			return err
		}
		old, err := store.RegTokenByID(c.ctx(), tx, id)
		if errors.Is(err, store.ErrNotFound) {
			return notFound("registration token")
		}
		if err != nil {
			return err
		}
		// Gate the edit on the area's view scope, as rotate, revoke and renew do: without this a role
		// holding regtokens.create (which is never Own) but no view in the token's area could walk ids,
		// read a token it may not see, and widen its pools and environments (F4).
		if err := access(c, rbac.RegTokensCreate, "", store.Owns(old.CreatedBy, c.p.User.ID), "registration token"); err != nil {
			return err
		}
		if old.RevokedAt != nil {
			return conflictErr("registration token %q is revoked; create a new token instead", old.Name)
		}
		// checkTargets judges the stored row's auto-create, not the body's: the edit body has no
		// autoCreate field, and without this an auto-create token could not be edited at all,
		// because its pools include one that does not exist yet.
		t.AutoCreate = old.AutoCreate
		if err := checkTargets(c, tx, &t); err != nil {
			return err
		}
		if t, err = store.EditRegToken(c.ctx(), tx, id, t); err != nil {
			return err
		}
		return c.audit(tx, "regtoken.edit", "regtoken", itoa(id), map[string]any{"name": t.Name, "allowedPools": t.AllowedPools,
			"allowedEnvironments": t.AllowedEnvironments, "startDisabled": t.StartDisabled, "ownAgentsOnly": t.OwnAgentsOnly,
			"maxUses": t.MaxUses,
			"before": map[string]any{"name": old.Name, "allowedPools": old.AllowedPools, "allowedEnvironments": old.AllowedEnvironments,
				"startDisabled": old.StartDisabled, "ownAgentsOnly": old.OwnAgentsOnly, "maxUses": old.MaxUses}})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toRegToken(t))
	return nil
}

// rotateRegToken gives the token a new value and a fresh expiry, the sign-in policy's maximum
// token lifetime; the old value stops at once, and the agents it registered keep their own
// secrets (plan R36). A revoked token stays revoked.
func (s *Server) rotateRegToken(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("registration token")
	}
	st, err := s.policy(c.ctx())
	if err != nil {
		return err
	}
	value, hash := auth.NewRegToken()
	expires := time.Now().AddDate(0, 0, st.TokenMaxDays)
	var t store.RegToken
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := c.hold(tx); err != nil {
			return err
		}
		t, err = store.RegTokenByID(c.ctx(), tx, id)
		if errors.Is(err, store.ErrNotFound) {
			return notFound("registration token")
		}
		if err != nil {
			return err
		}
		if err := access(c, rbac.RegTokensRotate, "", store.Owns(t.CreatedBy, c.p.User.ID), "registration token"); err != nil {
			return err
		}
		if t.RevokedAt != nil {
			return conflictErr("registration token %q is revoked; create a new token instead", t.Name)
		}
		was := ts(t.ExpiresAt)
		if t, err = store.RotateRegToken(c.ctx(), tx, id, hash, expires); err != nil {
			return err
		}
		return c.audit(tx, "regtoken.rotate", "regtoken", itoa(id), map[string]any{"name": t.Name,
			"expiresAt": ts(t.ExpiresAt), "before": map[string]any{"expiresAt": was}})
	})
	if err != nil {
		return err
	}
	out := toRegToken(t)
	out.Token = value
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// regTokenFields checks the name, pools, environments and use limit that create and edit share.
// The caller still runs checkTargets inside its transaction.
func regTokenFields(name string, pools, environments []string, startDisabled, ownAgentsOnly bool, maxUses *int,
	c *call) (store.RegToken, error) {
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		return store.RegToken{}, badRequest("name must be 1 to 100 characters")
	}
	if len(pools) == 0 {
		return store.RegToken{}, badRequest("allowedPools must name at least one pool")
	}
	for _, p := range pools {
		if !nameRule.MatchString(p) {
			return store.RegToken{}, badName(fmt.Sprintf("pool %q", p))
		}
	}
	for _, e := range environments {
		project, env, ok := strings.Cut(e, "/")
		if !ok || !nameRule.MatchString(project) || !nameRule.MatchString(env) {
			return store.RegToken{}, badRequest("environment %q must be written project/environment", e)
		}
	}
	if maxUses != nil && *maxUses < 1 {
		return store.RegToken{}, badRequest("maxUses must be at least 1, or left out for no limit")
	}
	return store.RegToken{Name: name, AllowedPools: dedupe(pools), AllowedEnvironments: dedupe(environments),
		StartDisabled: startDisabled, OwnAgentsOnly: ownAgentsOnly, MaxUses: maxUses, CreatedBy: &c.p.User.ID}, nil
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

// revokeRegToken refuses the token from now on, for good. Revoking it again succeeds and keeps
// the first revocation time. A token outside the caller's view scope is not found (plan R20).
func (s *Server) revokeRegToken(c *call) error {
	const what = "registration token"
	id, err := pathID(c, "id")
	if err != nil {
		return notFound(what)
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		t, err := store.RegTokenByID(c.ctx(), tx, id)
		if errors.Is(err, store.ErrNotFound) {
			return notFound(what)
		}
		if err != nil {
			return err
		}
		if err := access(c, rbac.RegTokensRevoke, "", store.Owns(t.CreatedBy, c.p.User.ID), what); err != nil {
			return err
		}
		if err := store.RevokeRegToken(c.ctx(), tx, id); err != nil {
			return err
		}
		return c.audit(tx, "regtoken.revoke", "regtoken", itoa(id), map[string]any{"name": t.Name})
	})
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// deleteRegToken removes a revoked token that registered no agent still here. A token that did
// stays: it names those agents' owner (R18), as when a pool delete empties it.
func (s *Server) deleteRegToken(c *call) error {
	const what = "registration token"
	id, err := pathID(c, "id")
	if err != nil {
		return notFound(what)
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		t, err := store.RegTokenByID(c.ctx(), tx, id)
		if errors.Is(err, store.ErrNotFound) {
			return notFound(what)
		}
		if err != nil {
			return err
		}
		if err := access(c, rbac.RegTokensRevoke, "", store.Owns(t.CreatedBy, c.p.User.ID), what); err != nil {
			return err
		}
		if t.RevokedAt == nil {
			return refused(http.StatusConflict, "conflict", "revoke the token before deleting it")
		}
		n, err := store.DeleteRevokedRegToken(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		if n > 0 {
			return refused(http.StatusConflict, "in_use", "%d agents registered with this token are still here and it names their owner; delete those agents first", n)
		}
		return c.audit(tx, "regtoken.delete", "regtoken", itoa(id), map[string]any{"name": t.Name})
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
