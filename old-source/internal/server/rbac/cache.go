// SPDX-License-Identifier: Apache-2.0

package rbac

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/batikair/pipelines/internal/server/store"
)

// Cache holds the role matrix of this replica. Every role create, update or delete increments
// rbac_state.version, and the user read each request makes carries the version, so a request that
// sees a newer one reloads the matrix before it is judged: a role change applies from the next
// request on every replica (plan R25, ADR 0022).
type Cache struct {
	db store.DB
	m  atomic.Pointer[Matrix]
	mu sync.Mutex // one reload at a time
}

// NewCache loads the matrix from db.
func NewCache(ctx context.Context, db store.DB) (*Cache, error) {
	m, err := LoadMatrix(ctx, db)
	if err != nil {
		return nil, err
	}
	c := &Cache{db: db}
	c.m.Store(m)
	return c, nil
}

// Matrix returns the newest matrix this replica has loaded.
func (c *Cache) Matrix() *Matrix { return c.m.Load() }

// Principal returns u, read with its rbac_state version, as judged by a matrix at least that new.
func (c *Cache) Principal(ctx context.Context, u store.User) (*Principal, error) {
	m := c.m.Load()
	if m.version < u.RBACVersion {
		c.mu.Lock()
		defer c.mu.Unlock()
		if m = c.m.Load(); m.version < u.RBACVersion {
			var err error
			if m, err = LoadMatrix(ctx, c.db); err != nil {
				return nil, err
			}
			c.m.Store(m)
		}
	}
	return m.Principal(u), nil
}
