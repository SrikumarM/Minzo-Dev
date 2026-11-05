// SPDX-License-Identifier: Apache-2.0

// Package store holds the PostgreSQL connection pool, the migrations runner and every SQL
// statement the server runs. Each query function takes the DB it runs on, so a handler can run
// several of them, and its audit row, in one transaction.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Advisory lock keys. Every process using the database takes these and only these as one-key
// locks; LockStatus uses the separate two-key space, so its keys never collide with them.
const (
	// LockScheduler is held by the scheduler leader (M7).
	LockScheduler = 1
	// lockMigrate is held while migrations run.
	lockMigrate = 2
	// LockBootstrap is held by bootstrap-admin for its transaction.
	LockBootstrap = 3
	// LockAuditChain is held by each audit sealer pass for its transaction (ADR 0022).
	LockAuditChain = 4
	// LockBackup is held, on a connection of its own, while a database backup or restore runs (ADR 0047).
	LockBackup = 5
)

// XactLock takes advisory lock key until tx ends.
func XactLock(ctx context.Context, tx pgx.Tx, key int64) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", key)
	return err
}

// Classes of the two-key advisory locks that serialize a count and the insert it guards, in the
// two-key space that never meets the one-key locks above. Class 4 is lockStatusClass.
const (
	lockPinsClass       = 5 // the pins of one pipeline (PinRun)
	lockFavouritesClass = 6 // the stars of one user (Favourite)
)

// capLock runs fn under the advisory lock (class, key) of its transaction: db's own when it is a
// transaction, else one begun on the pool, so two callers cannot both pass a cap they count.
func capLock(ctx context.Context, db DB, class int, key int64, fn func(DB) error) error {
	if pool, ok := db.(*pgxpool.Pool); ok {
		return InTx(ctx, pool, func(tx pgx.Tx) error { return capLock(ctx, tx, class, key, fn) })
	}
	if _, err := db.Exec(ctx, "SELECT pg_advisory_xact_lock($1, hashtext($2::bigint::text))", class, key); err != nil {
		return err
	}
	return fn(db)
}

// DB is what a query needs: a pool, a connection or a transaction.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

var (
	// ErrNotFound is returned when a looked-up row does not exist.
	ErrNotFound = errors.New("not found")
	// ErrConflict is returned when a row would break a unique rule, such as a username taken
	// in another case.
	ErrConflict = errors.New("conflict")
	// ErrPipelineDisabled is returned when a run would start on a disabled pipeline.
	ErrPipelineDisabled = errors.New("pipeline disabled")
)

// Open connects to url and waits up to wait for the database to answer, so a server started
// together with its database does not exit at once.
func Open(ctx context.Context, url string, wait time.Duration) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	deadline := time.Now().Add(wait)
	for {
		err = pool.Ping(ctx)
		if err == nil {
			return pool, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			pool.Close()
			return nil, fmt.Errorf("database: %w", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

// InTx runs fn in a transaction and commits it when fn returns nil.
func InTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, pool, fn)
}

// conflict turns a unique violation into ErrConflict and leaves other errors alone.
func conflict(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return ErrConflict
	}
	return err
}

// affected returns ErrNotFound when a statement changed no row.
func affected(tag pgconn.CommandTag, err error) error {
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// one returns ErrNotFound for a missing row.
func one(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
