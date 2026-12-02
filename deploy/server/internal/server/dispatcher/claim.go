// SPDX-License-Identifier: Apache-2.0

package dispatcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
)

// maxCandidates is how many queued dispatches one claim attempt reads.
// shortcut: a pool with more than 100 queued dispatches this agent cannot run hides a matching one
// behind them until older ones clear; page through candidates when pools hold that much unmatched
// work (TD-38).
const maxCandidates = 100

// Dispatcher claims dispatches for agents.
type Dispatcher struct {
	pool   *pgxpool.Pool
	hub    *Hub
	log    *slog.Logger
	sealer *secrets.Sealer // opens the secrets a claimed job's message carries
	bad    sync.Map        // dispatch ids whose invalid demands were already logged
}

// New returns a dispatcher that claims from pool, waits on hub, and opens secrets with sealer.
func New(pool *pgxpool.Pool, hub *Hub, log *slog.Logger, sealer *secrets.Sealer) *Dispatcher {
	return &Dispatcher{pool: pool, hub: hub, log: log, sealer: sealer}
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
	var c store.Claimed
	err = store.InTx(ctx, d.pool, func(tx pgx.Tx) (err error) {
		if c, err = store.Claim(ctx, tx, a.ID, secretHash, ids, hash, token); err != nil || c.SecretRefs == nil && c.ConnectionRefs == nil {
			return err
		}
		if err = d.addSecrets(ctx, tx, &c); err != nil || c.Message == nil {
			return err
		}
		return d.addConnections(ctx, tx, &c)
	})
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, nil
	case err == nil && c.Message == nil: // addSecrets or addConnections failed the dispatch; try the next one now
		return d.Claim(ctx, a, secretHash)
	}
	return c.Message, err
}

// addSecrets sets the secrets of c's message to the values its secret refs name, opened in tx;
// they exist only in the claim's answer (R12, R13). A source that is gone or does not open fails
// the dispatch with an issue that names it and no value, and leaves c.Message nil, so Claim moves
// on to the agent's next dispatch (R2, R11, KTD8).
func (d *Dispatcher) addSecrets(ctx context.Context, tx pgx.Tx, c *store.Claimed) error {
	if c.SecretRefs == nil {
		return nil
	}
	src, err := store.SecretSources(ctx, tx, c.ID, c.SecretRefs)
	if err != nil {
		return err
	}
	groups := map[string]map[string]string{} // opened, by lower-case name
	values := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(c.SecretRefs)) {
		r := c.SecretRefs[name]
		var problem string
		if r.Group == "" {
			plain, err := d.sealer.Open(secrets.RunVariablePurpose, src.Vars[r])
			values[name] = string(plain)
			if err != nil {
				problem = fmt.Sprintf("the secret output %s.%s of this run cannot be found or read", r.Step, r.Name)
			}
		} else {
			key := strings.ToLower(r.Group)
			sealed, exists := src.Groups[key]
			if _, opened := groups[key]; !opened && exists {
				g, err := d.sealer.OpenGroup(sealed)
				if err != nil {
					problem = fmt.Sprintf("the secrets of variable group '%s' cannot be read with this server's master key", r.Group)
				}
				groups[key] = g
			}
			v, ok := groups[key][r.Name]
			values[name] = v
			switch {
			case problem != "":
			case !exists:
				problem = fmt.Sprintf("variable group '%s' does not exist in the project", r.Group)
			case !ok:
				problem = fmt.Sprintf("variable group '%s' has no secret variable '%s'", r.Group, r.Name)
			}
		}
		if problem != "" {
			c.Message = nil
			return store.FailClaimed(ctx, tx, c.ID, protocol.IssueSecretMissing, fmt.Sprintf("secret variable '%s': %s", name, problem))
		}
	}
	return setField(c, "secrets", values)
}

// addConnections sets the connections of c's message to the connections its connection refs
// name, each with its kind, URL and opened auth; they exist only in the claim's answer (R25). A
// connection that is gone, now of another kind (a git connection recreated under the name, say),
// a git connection that now polls or reports status, or one that does not open fails the dispatch
// with an issue that names it, and leaves c.Message nil, so Claim moves on to the agent's next
// dispatch (R27, KTD5). Only a ref of kind git takes a git connection (ADR 0028, T3-4).
func (d *Dispatcher) addConnections(ctx context.Context, tx pgx.Tx, c *store.Claimed) error {
	if c.ConnectionRefs == nil {
		return nil
	}
	found, err := store.DispatchConnections(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	out := map[string]protocol.Connection{}
	for _, name := range slices.Sorted(maps.Keys(c.ConnectionRefs)) {
		kind := c.ConnectionRefs[name]
		conn, ok := found[name]
		ok = ok && gitprovider.InputTakes(kind, conn.Kind) && (kind == "git" || !gitprovider.IsGit(conn.Kind))
		problem := fmt.Sprintf("no %s connection of that name exists in the project", kind)
		var a gitprovider.Auth
		// The connection may have changed since the job started: a polling or status-reporting git
		// connection's token stays on the server (docs/git-hosts.md section 7.1).
		if ok && gitprovider.IsGit(conn.Kind) && (conn.ReportStatus || conn.TriggerMode == "poll" || conn.TriggerMode == "both") {
			ok, problem = false, "it polls its host or reports status, so a step cannot use it"
		}
		if ok {
			if a, err = gitprovider.OpenAuth(d.sealer, conn); err != nil {
				ok, problem = false, "its auth cannot be read with this server's master key"
			}
		}
		if !ok {
			c.Message = nil
			return store.FailClaimed(ctx, tx, c.ID, protocol.IssueConnectionMissing, fmt.Sprintf("connection '%s': %s", name, problem))
		}
		pc := protocol.Connection{Kind: conn.Kind, URL: conn.URL, Auth: protocol.ConnectionAuth(a)}
		if conn.Provider != nil {
			pc.Provider = *conn.Provider
		}
		if conn.DefaultRegion != nil {
			pc.Region = *conn.DefaultRegion
		}
		out[name] = pc
	}
	return setField(c, "connections", out)
}

// setField sets field of c's message to v.
func setField(c *store.Claimed, field string, v any) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(c.Message, &m); err != nil {
		return err
	}
	var err error
	if m[field], err = json.Marshal(v); err != nil {
		return err
	}
	c.Message, err = json.Marshal(m)
	return err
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
