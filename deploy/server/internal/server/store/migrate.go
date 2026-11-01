// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"
)

var migrationName = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)

type migration struct {
	version int
	name    string
}

// Migrate applies the migrations in files that the database has not applied yet, in order, each
// in its own transaction with its schema_migrations row. It holds an advisory lock on one
// connection throughout, so processes starting together apply each migration once. It returns
// the names it applied.
// shortcut: forward-only, no down-migrations or checksums of applied files, add them if
// migrations ever need to be rolled back (TD-14).
func Migrate(ctx context.Context, pool *pgxpool.Pool, files fs.FS) (applied []string, err error) {
	ms, err := list(files)
	if err != nil {
		return nil, err
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	defer func() {
		if err != nil {
			// Close rather than return the connection: it may still hold the session lock.
			_ = conn.Hijack().Close(context.WithoutCancel(ctx))
			return
		}
		conn.Release()
	}()
	if _, err = conn.Exec(ctx, "SELECT pg_advisory_lock($1)", lockMigrate); err != nil {
		return nil, fmt.Errorf("migrate: lock: %w", err)
	}
	if _, err = conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    integer     PRIMARY KEY,
		name       text        NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	rows, err := conn.Query(ctx, "SELECT version FROM schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	done := map[int]bool{}
	for rows.Next() {
		var v int
		if err = rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("migrate: %w", err)
		}
		done[v] = true
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	for v := range done {
		if v > len(ms) {
			return nil, fmt.Errorf("migrate: the database has migration %04d, which this binary does not have; run a newer agenthall-server", v)
		}
	}
	for _, m := range ms {
		if done[m.version] {
			continue
		}
		sql, err := fs.ReadFile(files, m.name)
		if err != nil {
			return applied, fmt.Errorf("migrate: %w", err)
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return applied, fmt.Errorf("migrate %s: %w", m.name, err)
		}
		// No arguments: pgx sends the file with the simple protocol, so it may hold many
		// statements.
		if _, err = tx.Exec(ctx, string(sql)); err == nil {
			_, err = tx.Exec(ctx, "INSERT INTO schema_migrations (version, name) VALUES ($1, $2)", m.version, m.name)
		}
		if err == nil {
			err = tx.Commit(ctx)
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			return applied, fmt.Errorf("migrate %s: %w", m.name, err)
		}
		applied = append(applied, m.name)
	}
	if _, err = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", lockMigrate); err != nil {
		return applied, fmt.Errorf("migrate: unlock: %w", err)
	}
	return applied, nil
}

// list returns the migration files in order and checks that they are numbered 1, 2, 3 ... with
// no gap or duplicate.
func list(files fs.FS) ([]migration, error) {
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return nil, err
	}
	var ms []migration
	for _, n := range names {
		g := migrationName.FindStringSubmatch(n)
		if g == nil {
			return nil, fmt.Errorf("migrate: %s: name must be NNNN_lowercase_words.sql", n)
		}
		v, _ := strconv.Atoi(g[1])
		ms = append(ms, migration{v, n})
	}
	slices.SortFunc(ms, func(a, b migration) int { return a.version - b.version })
	for i, m := range ms {
		if m.version != i+1 {
			return nil, fmt.Errorf("migrate: %s: expected migration number %04d", m.name, i+1)
		}
	}
	return ms, nil
}
