// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"minzo.dev/minzo/internal/protocol"
)

// SetSealKey gives the server the agent's seal key, for an agent registered without one. The
// server keeps the first key it gets: the same key again is a no-op, another one a 409.
func (c *Client) SetSealKey(ctx context.Context, key *ecdh.PublicKey) error {
	_, err := c.do(ctx, "POST", "/seal-key", requestTimeout, nil,
		protocol.SealKeyRequest{SealKey: base64.RawStdEncoding.EncodeToString(key.Bytes())}, nil)
	return err
}

// EnsureSealKey returns the agent's seal key at start: key, or for an agent configured before seal
// keys a new one kept in seal.key, and sends its public half to the server. Without a key it
// could keep, or a server that takes none, the agent runs on and the server sends its secrets
// unsealed; nil is that.
func EnsureSealKey(ctx context.Context, dir string, key *ecdh.PrivateKey, c *Client, log *slog.Logger) *ecdh.PrivateKey {
	if key == nil {
		k, err := NewSealKey()
		if err == nil {
			err = SaveSealKey(dir, k) // first: a key the server holds and the agent lost fails every job with secrets
		}
		if err != nil {
			log.Warn("no seal key could be kept in the config folder, so the server sends this agent's secrets unsealed; run configure again to make one", "err", err)
			return nil
		}
		key = k
	}
	var e *APIError
	switch err := c.SetSealKey(ctx, key.PublicKey()); {
	case err == nil:
	case errors.As(err, &e) && e.Status == http.StatusNotFound:
		log.Info("the server is older than seal keys, so it sends this agent's secrets unsealed")
	case errors.As(err, &e) && e.Status == http.StatusConflict:
		log.Error("the server holds another seal key for this agent, so every job with secrets fails until configure runs again", "err", err)
	default:
		log.Warn("the seal key could not be sent; the next start sends it again", "err", err)
	}
	return key
}

// openSealed opens a job message's sealed field and puts its secrets and connection auth back
// where an unsealed message carries them, so the executor reads the same message either way. A
// message without the field is returned as it is.
func openSealed(msg json.RawMessage, job protocol.JobMessage, key *ecdh.PrivateKey, agentID int64) (json.RawMessage, error) {
	if job.Sealed == "" {
		return msg, nil
	}
	if key == nil {
		return nil, fmt.Errorf("the job's secrets are sealed and this agent has no %s", SealKeyFile)
	}
	plain, err := protocol.OpenSecrets(key, job.DispatchID, agentID, job.Sealed)
	if err != nil {
		return nil, err
	}
	var p protocol.Sealed
	var m map[string]json.RawMessage
	if err := json.Unmarshal(plain, &p); err != nil {
		return nil, fmt.Errorf("the sealed secrets: %w", err)
	}
	if err := json.Unmarshal(msg, &m); err != nil {
		return nil, err
	}
	if len(p.Secrets) > 0 {
		m["secrets"] = p.Secrets
	}
	if len(p.Auth) > 0 {
		var conns map[string]map[string]json.RawMessage
		if err := json.Unmarshal(m["connections"], &conns); err != nil {
			return nil, fmt.Errorf("the job's connections: %w", err)
		}
		for name, a := range p.Auth {
			conn, ok := conns[name]
			if !ok || conn == nil {
				return nil, fmt.Errorf("the sealed secrets name connection %q, which the job does not have", name)
			}
			conn["auth"] = a
		}
		if m["connections"], err = json.Marshal(conns); err != nil {
			return nil, err
		}
	}
	delete(m, "sealed")
	return json.Marshal(m)
}
