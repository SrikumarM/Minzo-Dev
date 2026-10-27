// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"
)

// Pool is a named group of agents.
type Pool struct {
	ID          int64
	Name        string
	Description string
	AutoCreated bool
	CreatedAt   time.Time
	Agents      AgentCounts
}

// AgentCounts counts a pool's agents by state.
type AgentCounts struct {
	Idle, Busy, Offline, Disabled int
}

// agentState is the SQL for an agent's state as users see it (agent alias a): offline, disabled,
// busy or idle, in that order of precedence.
const agentState = `CASE WHEN NOT a.online THEN 'offline' WHEN NOT a.enabled THEN 'disabled'
	WHEN EXISTS (SELECT 1 FROM dispatches d WHERE d.agent_id = a.id AND d.status = 'running') THEN 'busy'
	ELSE 'idle' END`

// CreatePool inserts a pool; an existing name returns ErrConflict.
func CreatePool(ctx context.Context, db DB, name, description string, autoCreated bool) (Pool, error) {
	p := Pool{Name: name, Description: description, AutoCreated: autoCreated}
	err := db.QueryRow(ctx, `INSERT INTO pools (name, description, auto_created) VALUES ($1, $2, $3)
		RETURNING id, created_at`, name, description, autoCreated).Scan(&p.ID, &p.CreatedAt)
	return p, conflict(err)
}

// PoolExists reports whether pool name exists, ignoring case.
func PoolExists(ctx context.Context, db DB, name string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pools WHERE lower(name) = lower($1))", name).Scan(&ok)
	return ok, err
}

// PoolIDByName returns the id of pool name, ignoring case. ErrNotFound: no such pool.
func PoolIDByName(ctx context.Context, db DB, name string) (int64, error) {
	var id int64
	err := db.QueryRow(ctx, "SELECT id FROM pools WHERE lower(name) = lower($1)", name).Scan(&id)
	return id, one(err)
}

// ListPools returns up to limit pools with an id above after, in id order, with their agent counts.
func ListPools(ctx context.Context, db DB, after int64, limit int) ([]Pool, error) {
	rows, err := db.Query(ctx, `SELECT p.id, p.name, p.description, p.auto_created, p.created_at,
			count(*) FILTER (WHERE s.state = 'idle'), count(*) FILTER (WHERE s.state = 'busy'),
			count(*) FILTER (WHERE s.state = 'offline'), count(*) FILTER (WHERE s.state = 'disabled')
		FROM pools p LEFT JOIN (SELECT a.pool_id, `+agentState+` AS state FROM agents a) s ON s.pool_id = p.id
		WHERE p.id > $1 GROUP BY p.id ORDER BY p.id LIMIT $2`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ps []Pool
	for rows.Next() {
		var p Pool
		c := &p.Agents
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.AutoCreated, &p.CreatedAt, &c.Idle, &c.Busy, &c.Offline, &c.Disabled); err != nil {
			return nil, err
		}
		ps = append(ps, p)
	}
	return ps, rows.Err()
}
