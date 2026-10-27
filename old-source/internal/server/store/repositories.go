// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Repository is a repository reached through one connection.
type Repository struct {
	ID           int64
	ConnectionID int64
	Path         string // as first written, for URLs
	PathKey      string // identifies the repository within its connection
}

// pathKey is the SQL for the path_key of path $2 on connection c: the path without .git or
// slashes at either end, lowercase except on generic-git, whose servers may tell case apart.
const pathKey = `btrim(regexp_replace(btrim(CASE WHEN c.kind = 'generic-git' THEN $2::text ELSE lower($2) END, '/'),
	'\.git$', ''), '/')`

const repositoryCols = "r.id, r.connection_id, r.path, r.path_key"

func scanRepository(row pgx.Row) (Repository, error) {
	var r Repository
	err := row.Scan(&r.ID, &r.ConnectionID, &r.Path, &r.PathKey)
	return r, err
}

// UpsertRepository returns the repository of connection conn at path, creating it when the
// connection has none with that path key. A missing connection returns ErrNotFound.
func UpsertRepository(ctx context.Context, db DB, conn int64, path string) (Repository, error) {
	r, err := scanRepository(db.QueryRow(ctx, `INSERT INTO repositories AS r (connection_id, path, path_key)
		SELECT c.id, $2, `+pathKey+` FROM connections c WHERE c.id = $1
		ON CONFLICT (connection_id, path_key) DO UPDATE SET path = r.path RETURNING `+repositoryCols, conn, path))
	return r, one(err)
}

// RepositoryByPath returns the repository of connection conn whose path key path has, or
// ErrNotFound; a webhook delivery reaches only its own connection's repositories.
func RepositoryByPath(ctx context.Context, db DB, conn int64, path string) (Repository, error) {
	r, err := scanRepository(db.QueryRow(ctx, "SELECT "+repositoryCols+` FROM repositories r
		JOIN connections c ON c.id = r.connection_id WHERE c.id = $1 AND r.path_key = `+pathKey, conn, path))
	return r, one(err)
}

// RepositoryByID returns repository id.
func RepositoryByID(ctx context.Context, db DB, id int64) (Repository, error) {
	r, err := scanRepository(db.QueryRow(ctx, "SELECT "+repositoryCols+" FROM repositories r WHERE r.id = $1", id))
	return r, one(err)
}

// SyncPollSet makes repo_poll_state hold exactly the poll set (docs/git-hosts.md section 3.1): the
// repositories of poll and both connections that a pipeline is registered on or names in a
// repository trigger. A repository that enters the set starts unbaselined; one that stays keeps
// its state. Run it after every change to connections, pipelines or rules.
func SyncPollSet(ctx context.Context, db DB) error {
	_, err := db.Exec(ctx, `WITH want AS (
			SELECT r.id FROM repositories r JOIN connections c ON c.id = r.connection_id
			WHERE c.trigger_mode IN ('poll', 'both') AND (EXISTS (SELECT 1 FROM pipelines p WHERE p.repository_id = r.id)
				OR EXISTS (SELECT 1 FROM pipeline_rules pr WHERE r.id = ANY(pr.repository_ids)))),
		gone AS (DELETE FROM repo_poll_state s WHERE NOT EXISTS (SELECT 1 FROM want WHERE want.id = s.repository_id))
		INSERT INTO repo_poll_state (repository_id) SELECT id FROM want ON CONFLICT DO NOTHING`)
	return err
}

// PollJob is a repository a poller claimed.
type PollJob struct {
	Repository     Repository
	Baselined      bool   // its branches and tags
	PullsBaselined bool   // its pull requests
	ETag           string // of the last pull request list
}

// ClaimPoll claims, for lease, the repository whose poll is most overdue, skipping those another
// poller holds and those whose connection is rate limited. ErrNotFound: none is due.
func ClaimPoll(ctx context.Context, db DB, lease time.Duration) (PollJob, error) {
	var j PollJob
	r := &j.Repository
	err := db.QueryRow(ctx, `WITH next AS (
			SELECT s.repository_id FROM repo_poll_state s JOIN repositories r ON r.id = s.repository_id
				JOIN connections c ON c.id = r.connection_id
			WHERE s.next_poll_at <= now() AND (s.claimed_until IS NULL OR s.claimed_until < now())
				AND (c.rate_limited_until IS NULL OR c.rate_limited_until <= now())
			ORDER BY s.next_poll_at LIMIT 1 FOR UPDATE OF s SKIP LOCKED)
		UPDATE repo_poll_state s SET claimed_until = now() + make_interval(secs => $1)
		FROM next, repositories r WHERE s.repository_id = next.repository_id AND r.id = s.repository_id
		RETURNING `+repositoryCols+", s.baselined, s.pulls_baselined, s.etag", lease.Seconds()).Scan(&r.ID,
		&r.ConnectionID, &r.Path, &r.PathKey, &j.Baselined, &j.PullsBaselined, &j.ETag)
	return j, one(err)
}

// PollResult is the outcome of one poll.
type PollResult struct {
	Result string        // changed, unchanged, baseline, rate_limited or error
	Error  string        // "": none
	Next   time.Duration // until the next poll
	ETag   string
	// Baselined and PullsBaselined mark the poll that recorded the baseline of the branches and
	// tags, or of the pull requests.
	Baselined, PullsBaselined bool
}

// FinishPoll records the poll of repository id and releases it. ErrNotFound: the repository left
// the poll set meanwhile.
func FinishPoll(ctx context.Context, db DB, id int64, p PollResult) error {
	return affected(db.Exec(ctx, `UPDATE repo_poll_state SET last_poll_at = now(), claimed_until = NULL,
			next_poll_at = now() + make_interval(secs => $2), last_result = $3, last_error = nullif($4, ''), etag = $5,
			baselined = baselined OR $6, pulls_baselined = pulls_baselined OR $7
		WHERE repository_id = $1`, id, p.Next.Seconds(), p.Result, p.Error, p.ETag, p.Baselined, p.PullsBaselined))
}
