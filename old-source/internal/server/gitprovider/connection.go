// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
)

// The sealing purposes of a connection's secrets (ADR 0014). A value sealed for one never opens as
// the other.
const (
	AuthPurpose          = "connection.auth"
	WebhookSecretPurpose = "connection.webhookSecret"
)

// SealAuth seals a for storing in a connection.
func SealAuth(s *secrets.Sealer, a Auth) []byte {
	plain, _ := json.Marshal(a) // a struct of strings always marshals
	return s.Seal(AuthPurpose, plain)
}

// OpenAuth opens the auth of connection c.
func OpenAuth(s *secrets.Sealer, c store.Connection) (Auth, error) {
	plain, err := s.Open(AuthPurpose, c.Auth)
	if err != nil {
		return Auth{}, fmt.Errorf("connection %s/%s: open auth: %w", c.Project, c.Name, err)
	}
	var a Auth
	if err := json.Unmarshal(plain, &a); err != nil {
		return Auth{}, fmt.Errorf("connection %s/%s: decode auth: %w", c.Project, c.Name, err)
	}
	return a, nil
}

// MirrorOf returns the mirror of repository id, reached with its connection's credentials.
func MirrorOf(ctx context.Context, db store.DB, ms *Mirrors, s *secrets.Sealer, id int64) (*Mirror, store.Repository, error) {
	repo, err := store.RepositoryByID(ctx, db, id)
	if err != nil {
		return nil, repo, err
	}
	conn, err := store.ConnectionByID(ctx, db, repo.ConnectionID)
	if err != nil {
		return nil, repo, err
	}
	remote, err := RemoteOf(s, conn, repo.Path)
	if err != nil {
		return nil, repo, err
	}
	return ms.Mirror(repo.ID, remote), repo, nil
}

// RemoteOf returns the remote of repository path on connection c, with c's auth.
func RemoteOf(s *secrets.Sealer, c store.Connection, path string) (Remote, error) {
	a, err := OpenAuth(s, c)
	if err != nil {
		return Remote{}, err
	}
	return NewRemote(c.Kind, c.URL, path, a)
}
