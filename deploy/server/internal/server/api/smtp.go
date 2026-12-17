// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/mail"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/notify"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
)

// smtpIn is the editable outgoing-email config. Password is write-only: empty keeps the stored one,
// a value replaces it, and clearPassword removes it (so the server authenticates with none).
type smtpIn struct {
	Host          string `json:"host"`
	Port          int    `json:"port"`
	TLS           string `json:"tls"`
	From          string `json:"from"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	ClearPassword bool   `json:"clearPassword"`
}

// orgSMTP returns the outgoing-email settings without the password, plus whether one is stored.
func (s *Server) orgSMTP(c *call) error {
	es, err := store.GetEmailSettings(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{
		"host": es.Host, "port": es.Port, "tls": es.TLS, "from": es.From,
		"username": es.Username, "hasPassword": len(es.PasswordEnc) > 0,
	})
	return nil
}

// setOrgSMTP writes the outgoing-email settings. The password is sealed before it is stored.
func (s *Server) setOrgSMTP(c *call) error {
	var in smtpIn
	if err := decode(c, &in); err != nil {
		return err
	}
	if in.Host != "" {
		if in.Port < 1 || in.Port > 65535 {
			return badRequest("port must be an integer from 1 to 65535")
		}
		if in.TLS != "starttls" && in.TLS != "tls" && in.TLS != "none" {
			return badRequest("tls must be starttls, tls or none")
		}
		if a, err := mail.ParseAddress(in.From); err != nil || a.Address == "" {
			return badRequest("from must be an email address such as minzo@example.internal")
		}
	} else if in.Port == 0 {
		in.Port = 587 // keep the column's check happy while email is off
	}
	es := store.EmailSettings{Host: in.Host, Port: in.Port, TLS: in.TLS, From: in.From, Username: in.Username}
	if es.TLS == "" {
		es.TLS = "starttls"
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		old, err := store.GetEmailSettings(c.ctx(), tx)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := store.UpdateEmailSettings(c.ctx(), tx, es, c.p.User.ID); err != nil {
			return err
		}
		if in.ClearPassword {
			if err := store.SetEmailPassword(c.ctx(), tx, nil, c.p.User.ID); err != nil {
				return err
			}
		} else if in.Password != "" {
			sealed := s.opts.Sealer.Seal(secrets.SMTPPasswordPurpose, []byte(in.Password))
			if err := store.SetEmailPassword(c.ctx(), tx, sealed, c.p.User.ID); err != nil {
				return err
			}
		}
		return c.audit(tx, "org.smtp_update", "org", "smtp", changed(map[string]any{"host": in.Host,
			"passwordChanged": in.ClearPassword || in.Password != ""}, old, es))
	})
	if err != nil {
		return err
	}
	return s.orgSMTP(c)
}

// testOrgSMTP sends a test email to one address and answers 200 {"ok": true} or {"ok": false, "error": why}.
func (s *Server) testOrgSMTP(c *call) error {
	var in struct {
		To string `json:"to"`
	}
	if err := decode(c, &in); err != nil {
		return err
	}
	if a, err := mail.ParseAddress(in.To); err != nil || a.Address == "" {
		return badRequest("to must be an email address")
	}
	ctx, cancel := context.WithTimeout(c.ctx(), 30*time.Second)
	defer cancel()
	sendErr := s.opts.Notifier.SendTest(ctx, in.To)
	out := map[string]any{"ok": sendErr == nil}
	if sendErr != nil {
		var se *notify.SendError
		if errors.As(sendErr, &se) {
			out["error"] = se.Msg
		} else {
			out["error"] = "the test message could not be sent"
		}
	}
	data := maps.Clone(out)
	data["to"] = in.To
	if err := c.audit(s.pool, "org.smtp_test", "org", "smtp", data); err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}
