// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/store"
)

type tokenJSON struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	CreatedAt  string  `json:"createdAt"`
	ExpiresAt  string  `json:"expiresAt"`
	LastUsedAt *string `json:"lastUsedAt"`
	// Token is the value, returned once at creation.
	Token string `json:"token,omitempty"`
}

func toToken(t store.Token) tokenJSON {
	out := tokenJSON{ID: t.ID, Name: t.Name, CreatedAt: ts(t.CreatedAt), ExpiresAt: ts(t.ExpiresAt)}
	if t.LastUsedAt != nil {
		s := ts(*t.LastUsedAt)
		out.LastUsedAt = &s
	}
	return out
}

func (s *Server) listTokens(c *call, userID int64) error {
	ts, err := store.ListTokens(c.ctx(), s.pool, userID)
	if err != nil {
		return err
	}
	items := []tokenJSON{}
	for _, t := range ts {
		items = append(items, toToken(t))
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}

func (s *Server) myTokens(c *call) error { return s.listTokens(c, c.p.User.ID) }

// createToken makes an API token for the caller. Only a session may do this, so a token cannot
// mint another.
func (s *Server) createToken(c *call) error {
	b := struct {
		Name          string
		ExpiresInDays *int
	}{}
	if err := decode(c, &b); err != nil {
		return err
	}
	if n := utf8.RuneCountInString(b.Name); n < 1 || n > 100 {
		return badRequest("name must be 1 to 100 characters")
	}
	st, err := s.policy(c.ctx())
	if err != nil {
		return err
	}
	days := st.TokenDefaultDays
	if b.ExpiresInDays != nil {
		days = *b.ExpiresInDays
	}
	if days < 1 || days > st.TokenMaxDays {
		return badRequest("expiresInDays must be 1 to %d", st.TokenMaxDays)
	}
	value, hash := auth.NewToken()
	var t store.Token
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if err := c.hold(tx); err != nil {
			return err
		}
		if t, err = store.CreateToken(c.ctx(), tx, c.p.User.ID, b.Name, hash, days); err != nil {
			return err
		}
		return c.audit(tx, "apitoken.create", "apitoken", strconv.FormatInt(t.ID, 10),
			map[string]any{"name": t.Name, "expiresAt": ts(t.ExpiresAt), "owner": c.p.User.Username})
	})
	if err != nil {
		return err
	}
	out := toToken(t)
	out.Token = value
	writeJSON(c.w, http.StatusCreated, out)
	return nil
}

func (s *Server) revokeToken(c *call, userID int64, idName string) error {
	id, err := pathID(c, idName)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.DeleteToken(c.ctx(), tx, userID, id); err != nil {
			return err
		}
		return c.audit(tx, "apitoken.revoke", "apitoken", strconv.FormatInt(id, 10), map[string]any{"owner": userID})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("token")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) revokeMyToken(c *call) error { return s.revokeToken(c, c.p.User.ID, "id") }

func (s *Server) userTokens(c *call) error {
	u, err := s.pathUser(c)
	if err != nil {
		return err
	}
	return s.listTokens(c, u.ID)
}

func (s *Server) revokeUserToken(c *call) error {
	u, err := s.pathUser(c)
	if err != nil {
		return err
	}
	return s.revokeToken(c, u.ID, "tokenId")
}
