// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// renewRoutes declares the route that renews a registration token (ADR 0025); table appends it.
func (s *Server) renewRoutes() []route {
	return []route{critical("regtoken.save", route{Route: rbac.Route{Method: "POST", Pattern: "/api/regtokens/{id}/renew", Perm: rbac.RegTokensRenew}, h: s.renewRegToken})}
}

// renewRegToken sets the expiry of a token that is not revoked to now plus days, keeping its value
// and everything else (plan R8-R10). Audited as regtoken.renew with the old and new expiry.
func (s *Server) renewRegToken(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("registration token")
	}
	var b struct{ Days int }
	if err := decode(c, &b); err != nil {
		return err
	}
	st, err := s.policy(c.ctx())
	if err != nil {
		return err
	}
	if b.Days < 1 || b.Days > st.TokenMaxDays {
		return badRequest("days must be from 1 to %d", st.TokenMaxDays)
	}
	expires := time.Now().AddDate(0, 0, b.Days)
	var out store.RegToken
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
		if err := access(c, rbac.RegTokensRenew, "", store.Owns(old.CreatedBy, c.p.User.ID), "registration token"); err != nil {
			return err
		}
		if old.RevokedAt != nil {
			return conflictErr("registration token is revoked")
		}
		if !expires.After(old.ExpiresAt) {
			return badRequest("renewal must extend the token")
		}
		if out, err = store.RenewRegToken(c.ctx(), tx, id, expires); errors.Is(err, store.ErrNotFound) {
			return conflictErr("registration token is revoked") // a revoke committed after the read
		} else if errors.Is(err, store.ErrNotExtended) {
			return badRequest("renewal must extend the token") // a longer renewal committed after the read
		} else if err != nil {
			return err
		}
		return c.audit(tx, "regtoken.renew", "regtoken", itoa(id), map[string]any{"name": old.Name, "days": b.Days,
			"oldExpiresAt": ts(old.ExpiresAt), "expiresAt": ts(out.ExpiresAt)})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toRegToken(out))
	return nil
}
