// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// maxDelivery is the largest webhook body, the largest payload any supported host sends (AS12).
const maxDelivery = 25 << 20

var (
	errHookUnauthorized = &apiError{status: http.StatusUnauthorized, code: "unauthorized",
		msg: "the delivery failed verification, or the connection takes no webhooks"}
	errHookTooLarge = &apiError{status: http.StatusRequestEntityTooLarge, code: "too_large",
		msg: "the delivery is over 25 MiB"}
	// errHookUnavailable stands in for 500: one host suspends a subscription after other errors.
	errHookUnavailable = &apiError{status: http.StatusServiceUnavailable, code: "unavailable",
		msg: "the server could not record the delivery; deliver it again"}
)

// hook receives a webhook delivery for a connection (R15, R16, R17, KTD17). It answers 202 for a
// recorded or ignored delivery, 401 for a failed check or a connection that takes no webhooks
// (AS11), 413 for a body over 25 MiB and 503 for an internal error.
func (s *Server) hook(w http.ResponseWriter, r *http.Request) {
	queued, err := s.receive(w, r)
	if queued {
		s.opts.Wake()
	}
	if err == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var e *apiError
	if !errors.As(err, &e) {
		s.log.Error("webhook delivery failed", "path", r.URL.Path, "err", err)
		e = errHookUnavailable
	}
	writeError(w, e)
}

// receive verifies and records one delivery, and reports whether it queued an event.
func (s *Server) receive(w http.ResponseWriter, r *http.Request) (bool, error) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return false, errHookUnauthorized
	}
	c, err := store.ConnectionByID(ctx, s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return false, errHookUnauthorized
	}
	if err != nil {
		return false, err
	}
	if !gitprovider.IsGit(c.Kind) || c.TriggerMode == "poll" || c.WebhookSecret == nil {
		return false, errHookUnauthorized
	}
	secret, err := s.opts.Sealer.Open(gitprovider.WebhookSecretPurpose, c.WebhookSecret)
	if err != nil {
		return false, err
	}
	signed := gitprovider.BodySigned(c.Kind)
	if !signed && !gitprovider.Verify(c.Kind, r.Header, nil, secret) {
		return false, errHookUnauthorized
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxDelivery))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return false, errHookTooLarge
	}
	if err != nil {
		return false, err
	}
	if signed && !gitprovider.Verify(c.Kind, r.Header, body, secret) {
		return false, errHookUnauthorized
	}
	if err := store.TouchWebhook(ctx, s.pool, c.ID); err != nil {
		s.log.Warn("webhook time not recorded", "connection", c.ID, "err", err)
	}
	d, err := gitprovider.Parse(c.Kind, r.Header, body)
	if err != nil {
		s.log.Warn("webhook delivery ignored", "connection", c.ID, "err", err)
		return false, nil
	}
	return s.record(ctx, c, d)
}

// record records the changes of delivery d in one transaction with its id, so a delivery that
// failed can be delivered again (KTD9). Each change is looked up among c's repositories only
// (KTD8); one naming another path records nothing.
func (s *Server) record(ctx context.Context, c store.Connection, d gitprovider.Delivery) (bool, error) {
	var queued bool
	err := store.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		queued = false
		if d.ID != "" {
			fresh, err := store.RecordDelivery(ctx, tx, c.ID, d.ID)
			if err != nil || !fresh {
				return err
			}
		}
		for _, ch := range d.Changes {
			repo, err := store.RepositoryByPath(ctx, tx, c.ID, ch.Repository)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			o, err := gitprovider.Record(ctx, tx, repo.ID, gitprovider.Sighting{Change: ch})
			if err != nil {
				return err
			}
			queued = queued || o == gitprovider.Recorded || o == gitprovider.Ambiguous
		}
		return nil
	})
	return queued && err == nil, err
}
