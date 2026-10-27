// SPDX-License-Identifier: Apache-2.0

package store

import "context"

// ServerResult is the result of one attempt of a pool: server HttpRequest@1 step (KTD10).
type ServerResult struct {
	// Status is the HTTP status, 0 when no response came.
	Status int
	// Passed is the verdict on the status and successCriteria.
	Passed bool
	// Message is the masked status line and body excerpt, or the masked error.
	Message string
}

// AddServerResult stores r as the result of attempt of step of job instance runJob. The first
// result of an attempt wins: an attempt sent again after a failover may answer twice.
func AddServerResult(ctx context.Context, db DB, runJob int64, step, attempt int, r ServerResult) error {
	_, err := db.Exec(ctx, `INSERT INTO run_server_results (run_job_id, step, attempt, status, passed, message)
		VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`, runJob, step, attempt, r.Status, r.Passed, r.Message)
	return err
}

// ServerResultOf returns the result of attempt of step of job instance runJob, ErrNotFound while
// there is none.
func ServerResultOf(ctx context.Context, db DB, runJob int64, step, attempt int) (ServerResult, error) {
	var r ServerResult
	err := db.QueryRow(ctx, `SELECT status, passed, message FROM run_server_results
		WHERE run_job_id = $1 AND step = $2 AND attempt = $3`, runJob, step, attempt).Scan(&r.Status, &r.Passed, &r.Message)
	return r, one(err)
}
