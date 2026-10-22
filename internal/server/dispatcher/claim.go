// SPDX-License-Identifier: Apache-2.0

package dispatcher

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// maxCandidates is how many queued dispatches one claim attempt reads.
// shortcut: a pool with more than 100 queued dispatches this agent cannot run hides a matching one
// behind them until older ones clear; page through candidates when pools hold that much unmatched
// work (TD-38).
const maxCandidates = 100

// Dispatcher claims dispatches for agents.
type Dispatcher struct {
	pool *pgxpool.Pool
	hub  *Hub
	log  *slog.Logger
	bad  sync.Map // dispatch ids whose invalid demands were already logged
}

// New returns a dispatcher that claims from pool and waits on hub.
func New(pool *pgxpool.Pool, hub *Hub, log *slog.Logger) *Dispatcher {
	return &Dispatcher{pool: pool, hub: hub, log: log}
}

// Claim claims the oldest queued dispatch the agent may run and returns its job message, or nil
// when there is none. Demands are matched before any lock is taken, so the agent never holds a
// row it cannot run.
func (d *Dispatcher) Claim(ctx context.Context, a store.AgentKey, secretHash []byte) (json.RawMessage, error) {
	cands, err := store.QueuedCandidates(ctx, d.pool, a.PoolID, a.ID, maxCandidates)
	if err != nil || len(cands) == 0 {
		return nil, err
	}
	caps := Effective(a.SystemCapabilities, a.UserCapabilities)
	var ids []int64
	for _, c := range cands {
		ok, err := Matches(c.Demands, caps)
		if err != nil {
			if _, seen := d.bad.LoadOrStore(c.ID, true); !seen {
				d.log.Warn("dispatch has an invalid demand; no agent can claim it", "dispatch", c.ID, "err", err)
			}
			continue
		}
		if ok {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	token, hash := auth.NewJobToken()
	var msg json.RawMessage
	err = store.InTx(ctx, d.pool, func(tx pgx.Tx) error {
		var err error
		msg, err = store.Claim(ctx, tx, a.ID, secretHash, ids, hash, token)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return msg, err
}

// Next waits up to wait for a dispatch for the agent and returns its job message, or nil when
// none came. It ends early, with nil, when ctx or stop ends.
func (d *Dispatcher) Next(ctx, stop context.Context, a store.AgentKey, secretHash []byte, wait time.Duration) (json.RawMessage, error) {
	sub := d.hub.Subscribe(a.PoolID)
	defer sub.Close()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		msg, err := d.Claim(ctx, a, secretHash)
		if err != nil || msg != nil {
			return msg, err
		}
		select {
		case <-sub.C:
		case <-timer.C:
			return nil, nil
		case <-ctx.Done():
			return nil, nil
		case <-stop.Done():
			return nil, nil
		}
	}
}
