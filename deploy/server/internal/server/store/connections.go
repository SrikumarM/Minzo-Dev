// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Connection is a service connection of a project. Auth and WebhookSecret are sealed (ADR 0014);
// the store never sees them in plain text.
type Connection struct {
	ID                  int64
	Project             string
	Name                string
	Kind                string
	Provider            *string // a cloud connection's provider (aws|azure|oci); nil for every other kind
	DefaultRegion       *string // a cloud connection's optional default region; nil when none
	URL                 string
	Auth                []byte
	WebhookSecret       []byte // nil: none
	TriggerMode         string
	PollIntervalSeconds int
	ReportStatus        bool
	RateLimitedUntil    *time.Time
	Poll                PollState  // read only
	WebhookLastAt       *time.Time // the last verified webhook delivery; nil: none yet
	FirstPipelineAt     *time.Time // when the oldest pipeline on its repositories was registered; nil: none; read only
	CreatedBy           *int64     // its owner by plan R18; nil: none
	CreatedAt           time.Time
}

// PollState sums up the polls of a connection's repositories. Each field is nil until one of them
// has a value.
type PollState struct {
	LastPollAt *time.Time // the oldest last poll
	NextPollAt *time.Time // the earliest next poll
	LastResult *string    // the worst: error, rate_limited, baseline, changed, then unchanged
	LastError  *string    // the newest, prefixed with the repository path
}

const connectionCols = `c.id, p.name, c.name, c.kind, c.provider, c.default_region, c.url, c.auth_enc, c.webhook_secret_enc, c.trigger_mode,
	c.poll_interval_seconds, c.report_status, c.rate_limited_until, s.last_poll_at, s.next_poll_at, s.last_result,
	s.last_error, c.webhook_last_at, (SELECT min(pl.created_at) FROM pipelines pl JOIN repositories r ON r.id = pl.repository_id
		WHERE r.connection_id = c.id), c.created_by_user_id, c.created_at
	FROM connections c JOIN projects p ON p.id = c.project_id
	LEFT JOIN LATERAL (SELECT min(s.last_poll_at) last_poll_at, min(s.next_poll_at) next_poll_at,
		(array_agg(s.last_result ORDER BY array_position(ARRAY['error', 'rate_limited', 'baseline', 'changed', 'unchanged'],
			s.last_result)))[1] last_result,
		(array_agg(r.path || ': ' || s.last_error ORDER BY s.last_poll_at DESC NULLS LAST)
			FILTER (WHERE s.last_error IS NOT NULL))[1] last_error
		FROM repo_poll_state s JOIN repositories r ON r.id = s.repository_id WHERE r.connection_id = c.id) s ON true`

func scanConnection(row pgx.Row) (Connection, error) {
	var c Connection
	err := row.Scan(&c.ID, &c.Project, &c.Name, &c.Kind, &c.Provider, &c.DefaultRegion, &c.URL, &c.Auth, &c.WebhookSecret, &c.TriggerMode,
		&c.PollIntervalSeconds, &c.ReportStatus, &c.RateLimitedUntil, &c.Poll.LastPollAt, &c.Poll.NextPollAt,
		&c.Poll.LastResult, &c.Poll.LastError, &c.WebhookLastAt, &c.FirstPipelineAt, &c.CreatedBy, &c.CreatedAt)
	return c, err
}

// CreateConnection inserts c in project c.Project, created by c.CreatedBy. A missing project returns ErrNotFound and a
// name taken in it, in any case, ErrConflict.
func CreateConnection(ctx context.Context, db DB, c Connection) (Connection, error) {
	err := db.QueryRow(ctx, `INSERT INTO connections (project_id, name, kind, provider, default_region, url, auth_enc, webhook_secret_enc,
			trigger_mode, poll_interval_seconds, report_status, created_by_user_id)
		SELECT id, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12 FROM projects WHERE name = $1 RETURNING id, created_at`,
		c.Project, c.Name, c.Kind, c.Provider, c.DefaultRegion, c.URL, c.Auth, c.WebhookSecret, c.TriggerMode, c.PollIntervalSeconds,
		c.ReportStatus, c.CreatedBy).Scan(&c.ID, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, conflict(err)
}

// TouchWebhook records that a verified delivery reached connection id, at most once a minute.
func TouchWebhook(ctx context.Context, db DB, id int64) error {
	_, err := db.Exec(ctx, `UPDATE connections SET webhook_last_at = now() WHERE id = $1
		AND (webhook_last_at IS NULL OR webhook_last_at < now() - interval '1 minute')`, id)
	return err
}

// ConnectionByID returns connection id.
func ConnectionByID(ctx context.Context, db DB, id int64) (Connection, error) {
	c, err := scanConnection(db.QueryRow(ctx, "SELECT "+connectionCols+" WHERE c.id = $1", id))
	return c, one(err)
}

// ConnectionByName returns the connection of project named name, in any case.
func ConnectionByName(ctx context.Context, db DB, project, name string) (Connection, error) {
	c, err := scanConnection(db.QueryRow(ctx, "SELECT "+connectionCols+" WHERE p.name = $1 AND lower(c.name) = lower($2)",
		project, name))
	return c, one(err)
}

// DispatchConnections returns, by ref name, the connections the connection refs of dispatch name:
// for each ref, the connection of the project of the dispatch's run with that name, in any case,
// and the ref's kind, or for a ref of kind git any git kind but generic-git (ADR 0028, T3-4). Only ID, Project,
// Name, Kind, URL, Auth, TriggerMode and ReportStatus are set; the claim re-checks the last two
// for a git connection. A ref whose connection is gone, or now has another kind, is left out
// (R25, KTD5).
func DispatchConnections(ctx context.Context, db DB, dispatch int64) (map[string]Connection, error) {
	rows, err := db.Query(ctx, `SELECT e.name, c.id, pr.name, c.name, c.kind, c.provider, c.default_region, c.url, c.auth_enc, c.trigger_mode, c.report_status
		FROM dispatches d JOIN runs r ON r.id = d.run_id JOIN pipelines p ON p.id = r.pipeline_id
			JOIN projects pr ON pr.id = p.project_id
			CROSS JOIN jsonb_each_text(d.connection_refs) e(name, kind)
			JOIN connections c ON c.project_id = p.project_id AND lower(c.name) = lower(e.name)
				AND (c.kind = e.kind OR e.kind = 'git' AND c.kind IN ('github', 'gitlab', 'ms-git-repos'))
		WHERE d.id = $1`, dispatch) // the kinds gitprovider.InputTakes allows for git; it imports this package
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Connection{}
	for rows.Next() {
		var ref string
		var c Connection
		if err := rows.Scan(&ref, &c.ID, &c.Project, &c.Name, &c.Kind, &c.Provider, &c.DefaultRegion, &c.URL, &c.Auth, &c.TriggerMode, &c.ReportStatus); err != nil {
			return nil, err
		}
		out[ref] = c
	}
	return out, rows.Err()
}

// LockConnection returns connection id and locks its row until tx ends, so an edit made from it
// cannot undo another edit that committed meanwhile.
func LockConnection(ctx context.Context, tx pgx.Tx, id int64) (Connection, error) {
	c, err := scanConnection(tx.QueryRow(ctx, "SELECT "+connectionCols+" WHERE c.id = $1 FOR UPDATE OF c", id))
	return c, one(err)
}

// ListConnections returns up to limit connections that v shows with an id above after, in id
// order.
func ListConnections(ctx context.Context, db DB, v Visibility, after int64, limit int) ([]Connection, error) {
	where, args := v.Where("p.name", "c", OwnedConnectionSQL, 3)
	rows, err := db.Query(ctx, "SELECT "+connectionCols+` WHERE c.id > $1 AND `+where+` ORDER BY c.id LIMIT $2`,
		append([]any{after, limit}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cs []Connection
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, err
		}
		cs = append(cs, c)
	}
	return cs, rows.Err()
}

// UpdateConnection writes the name, URL, auth, webhook secret, trigger mode, poll interval and
// report flag of connection c.ID. A URL change marks its repositories unbaselined, so the next
// poll takes a new baseline, and recomputes the status keys of their pipelines. ErrConflict: the
// name or a status key is taken; the transaction is then aborted. Sync the poll set afterwards.
func UpdateConnection(ctx context.Context, tx pgx.Tx, c Connection) error {
	var moved bool
	// provider is immutable (design D8) and is not in the SET; default_region is editable.
	err := tx.QueryRow(ctx, `UPDATE connections c SET name = $2, url = $3, auth_enc = $4, webhook_secret_enc = $5,
			trigger_mode = $6, poll_interval_seconds = $7, report_status = $8, default_region = $9
		FROM (SELECT url FROM connections WHERE id = $1 FOR UPDATE) old WHERE c.id = $1
		RETURNING old.url <> c.url`, c.ID, c.Name, c.URL, c.Auth, c.WebhookSecret, c.TriggerMode, c.PollIntervalSeconds,
		c.ReportStatus, c.DefaultRegion).Scan(&moved)
	if err = conflict(one(err)); err != nil || !moved {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE repo_poll_state SET baselined = false, pulls_baselined = false
		WHERE repository_id IN (SELECT id FROM repositories WHERE connection_id = $1)`, c.ID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE pipelines p SET status_key = `+statusKey("p.status_name")+`
		FROM repositories r JOIN connections c ON c.id = r.connection_id WHERE p.repository_id = r.id AND c.id = $1`, c.ID)
	return conflict(err)
}

// DeleteConnection deletes connection id with its repositories. ErrConflict: a pipeline is
// registered on one of its repositories, or names one in a repository trigger.
func DeleteConnection(ctx context.Context, db DB, id int64) error {
	var used bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM repositories r WHERE r.connection_id = c.id AND (
			EXISTS (SELECT 1 FROM pipelines p WHERE p.repository_id = r.id)
			OR EXISTS (SELECT 1 FROM pipeline_rules pr WHERE r.id = ANY(pr.repository_ids))))
		FROM connections c WHERE c.id = $1`, id).Scan(&used); err != nil {
		return one(err)
	}
	if used {
		return ErrConflict
	}
	return affected(db.Exec(ctx, "DELETE FROM connections WHERE id = $1", id))
}

// RateLimitConnection holds back every poll of connection id for wait, or longer when it is
// already held back longer.
func RateLimitConnection(ctx context.Context, db DB, id int64, wait time.Duration) error {
	return affected(db.Exec(ctx, `UPDATE connections SET rate_limited_until = greatest(rate_limited_until,
		now() + make_interval(secs => $2)) WHERE id = $1`, id, wait.Seconds()))
}
