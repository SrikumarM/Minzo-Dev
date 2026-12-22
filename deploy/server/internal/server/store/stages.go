// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// RunStage is the scheduler's row of one stage of a run.
type RunStage struct {
	ID                   int64
	RunID                int64
	Name                 string
	Position             int    // the stage's place in the Plan, from 0
	Status               string // pending, waiting, running or completed
	WaitingReason        string // "": none; manual, approval or lock
	WaitingEnvironmentID *int64 // the environment a stage that waits for an approval or a lock waits on
	WaitingSecureFileID  *int64 // else the secure file a stage that waits for an approval waits on
	Result               *string
	StartedByUserID      *int64 // the user who started a manual stage
	StartedAt            *time.Time
	FinishedAt           *time.Time
	Attempt              int        // 1, then one more per rerun of the stage (ADR 0026)
	SupersededAt         *time.Time // set when a rerun replaced this row; nil: the stage's current row
}

const stageCols = `id, run_id, name, position, status, coalesce(waiting_reason, ''), waiting_environment_id, waiting_secure_file_id, result,
	started_by_user_id, started_at, finished_at, attempt, superseded_at`

func scanStage(row pgx.Row) (RunStage, error) {
	var s RunStage
	err := row.Scan(&s.ID, &s.RunID, &s.Name, &s.Position, &s.Status, &s.WaitingReason, &s.WaitingEnvironmentID, &s.WaitingSecureFileID, &s.Result, &s.StartedByUserID,
		&s.StartedAt, &s.FinishedAt, &s.Attempt, &s.SupersededAt)
	return s, err
}

// CreateStages inserts a pending row for each stage of run, named names in Plan order.
// ErrConflict: the run already has one of them; the transaction is then aborted.
func CreateStages(ctx context.Context, db DB, run int64, names []string) error {
	_, err := db.Exec(ctx, `INSERT INTO run_stages (run_id, name, position)
		SELECT $1, n, o - 1 FROM unnest($2::text[]) WITH ORDINALITY AS t(n, o)`, run, names)
	return conflict(err)
}

// StagesOfRun returns the current stage rows of run in Plan order: a rerun's superseded rows are
// left out (ADR 0026).
func StagesOfRun(ctx context.Context, db DB, run int64) ([]RunStage, error) {
	return stagesOfRun(ctx, db, run, "AND superseded_at IS NULL")
}

// StagesOfRunAll returns every attempt of every stage of run, in Plan order and then attempt
// order; the timeline uses it for ?attempts=all.
func StagesOfRunAll(ctx context.Context, db DB, run int64) ([]RunStage, error) {
	return stagesOfRun(ctx, db, run, "")
}

func stagesOfRun(ctx context.Context, db DB, run int64, filter string) ([]RunStage, error) {
	rows, err := db.Query(ctx, "SELECT "+stageCols+" FROM run_stages WHERE run_id = $1 "+filter+" ORDER BY position, attempt", run)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (RunStage, error) { return scanStage(row) })
}

// SetStage writes the status, waiting reason, environment and secure file, result and times of stage s.ID.
// ErrNotFound: no such stage.
func SetStage(ctx context.Context, db DB, s RunStage) error {
	return affected(db.Exec(ctx, `UPDATE run_stages SET status = $2, waiting_reason = nullif($3, ''), result = $4,
		started_at = $5, finished_at = $6, waiting_environment_id = $7, waiting_secure_file_id = $8 WHERE id = $1`, s.ID, s.Status,
		s.WaitingReason, s.Result, s.StartedAt, s.FinishedAt, s.WaitingEnvironmentID, s.WaitingSecureFileID))
}

// StartManualStage records that user started the stage name of run that waits for a user, which
// wakes the scheduler, and returns the stage. ErrNotFound: the run has no such stage. ErrConflict:
// the stage does not wait for a user (KTD13), or someone already started it.
func StartManualStage(ctx context.Context, db DB, run int64, name string, user int64) (RunStage, error) {
	s, err := scanStage(db.QueryRow(ctx, `UPDATE run_stages SET started_by_user_id = $3
		WHERE run_id = $1 AND name = $2 AND superseded_at IS NULL AND status = 'waiting' AND waiting_reason = 'manual'
			AND started_by_user_id IS NULL
		RETURNING `+stageCols, run, name, user))
	if err = one(err); !errors.Is(err, ErrNotFound) {
		return s, err
	}
	var exists bool
	if err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM run_stages WHERE run_id = $1 AND name = $2 AND superseded_at IS NULL)", run, name).
		Scan(&exists); err != nil {
		return s, err
	}
	if exists {
		return s, ErrConflict
	}
	return s, ErrNotFound
}
