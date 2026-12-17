// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

// BackupDestination is an S3 bucket (ADR 0047) or a folder under MZ_BACKUP_DIR (ADR 0050) that
// backups go to. It holds no credential.
type BackupDestination struct {
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	Type     string    `json:"type"` // s3 or local
	Path     string    `json:"path"` // local: the folder under MZ_BACKUP_DIR
	Bucket   string    `json:"bucket"`
	Prefix   string    `json:"prefix"`
	Region   string    `json:"region"`
	Endpoint string    `json:"endpoint"`
	Jobs     int       `json:"jobs"` // jobs that use it
	Updated  time.Time `json:"updatedAt"`
}

const backupDestCols = `d.id, d.name, d.type, d.path, d.bucket, d.prefix, d.region, d.endpoint,
	(SELECT count(*) FROM backup_jobs j WHERE j.destination_id = d.id), d.updated_at`

func scanBackupDest(r pgx.Row) (d BackupDestination, err error) {
	err = r.Scan(&d.ID, &d.Name, &d.Type, &d.Path, &d.Bucket, &d.Prefix, &d.Region, &d.Endpoint, &d.Jobs, &d.Updated)
	return d, err
}

// ListBackupDestinations returns every destination by name.
func ListBackupDestinations(ctx context.Context, db DB) ([]BackupDestination, error) {
	rows, err := db.Query(ctx, "SELECT "+backupDestCols+" FROM backup_destinations d ORDER BY lower(d.name)")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (BackupDestination, error) { return scanBackupDest(r) })
}

// GetBackupDestination returns destination id or ErrNotFound.
func GetBackupDestination(ctx context.Context, db DB, id int64) (BackupDestination, error) {
	d, err := scanBackupDest(db.QueryRow(ctx, "SELECT "+backupDestCols+" FROM backup_destinations d WHERE d.id = $1", id))
	return d, one(err)
}

// LockBackupDestination is GetBackupDestination with the row locked, so no job can start to use it meanwhile.
func LockBackupDestination(ctx context.Context, tx pgx.Tx, id int64) (BackupDestination, error) {
	if err := affected(tx.Exec(ctx, "SELECT FROM backup_destinations WHERE id = $1 FOR UPDATE", id)); err != nil {
		return BackupDestination{}, err
	}
	return GetBackupDestination(ctx, tx, id)
}

// SaveBackupDestination inserts d when d.ID is 0, else updates it, and returns its id.
// ErrConflict: the name is taken; ErrNotFound: no destination d.ID.
func SaveBackupDestination(ctx context.Context, db DB, d BackupDestination) (int64, error) {
	if d.Type == "" {
		d.Type = "s3"
	}
	if d.ID == 0 {
		err := db.QueryRow(ctx, `INSERT INTO backup_destinations (name, bucket, prefix, region, endpoint, type, path)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, d.Name, d.Bucket, d.Prefix, d.Region, d.Endpoint, d.Type, d.Path).Scan(&d.ID)
		return d.ID, conflict(err)
	}
	tag, err := db.Exec(ctx, `UPDATE backup_destinations SET name = $2, bucket = $3, prefix = $4, region = $5, endpoint = $6,
		type = $7, path = $8, updated_at = now() WHERE id = $1`, d.ID, d.Name, d.Bucket, d.Prefix, d.Region, d.Endpoint, d.Type, d.Path)
	if err != nil {
		return 0, conflict(err)
	}
	if tag.RowsAffected() == 0 {
		return 0, ErrNotFound
	}
	return d.ID, nil
}

// DeleteBackupDestination deletes destination id. ErrConflict: a job uses it.
func DeleteBackupDestination(ctx context.Context, db DB, id int64) error {
	var used bool
	if err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM backup_jobs WHERE destination_id = $1)", id).Scan(&used); err != nil {
		return err
	}
	if used {
		return ErrConflict
	}
	return affected(db.Exec(ctx, "DELETE FROM backup_destinations WHERE id = $1", id))
}

// BackupJob is a scheduled backup to one destination.
type BackupJob struct {
	ID            int64      `json:"id"`
	Name          string     `json:"name"`
	Kind          string     `json:"kind"` // database or audit; fixed when the job is created
	DestinationID int64      `json:"destinationId"`
	Destination   string     `json:"destination"`
	Cron          string     `json:"cron"`
	KeepLast      int        `json:"keepLast"`
	Enabled       bool       `json:"enabled"`
	PublicKey     string     `json:"publicKey"`
	Updated       time.Time  `json:"updatedAt"`
	Last          *BackupRun `json:"lastRun"`
}

const backupJobCols = `j.id, j.name, j.kind, j.destination_id, d.name, j.cron, j.keep_last, j.enabled, j.public_key, j.updated_at`

func scanBackupJob(r pgx.Row) (j BackupJob, err error) {
	err = r.Scan(&j.ID, &j.Name, &j.Kind, &j.DestinationID, &j.Destination, &j.Cron, &j.KeepLast, &j.Enabled, &j.PublicKey, &j.Updated)
	return j, err
}

// ListBackupJobs returns every job by name, each with its newest run.
func ListBackupJobs(ctx context.Context, db DB) ([]BackupJob, error) {
	rows, err := db.Query(ctx, "SELECT "+backupJobCols+" FROM backup_jobs j JOIN backup_destinations d ON d.id = j.destination_id ORDER BY lower(j.name)")
	if err != nil {
		return nil, err
	}
	jobs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (BackupJob, error) { return scanBackupJob(r) })
	if err != nil {
		return nil, err
	}
	for i := range jobs {
		runs, err := ListBackupRuns(ctx, db, jobs[i].ID, 1)
		if err != nil {
			return nil, err
		}
		if len(runs) > 0 {
			jobs[i].Last = &runs[0]
		}
	}
	return jobs, nil
}

// GetBackupJob returns job id or ErrNotFound.
func GetBackupJob(ctx context.Context, db DB, id int64) (BackupJob, error) {
	j, err := scanBackupJob(db.QueryRow(ctx, "SELECT "+backupJobCols+" FROM backup_jobs j JOIN backup_destinations d ON d.id = j.destination_id WHERE j.id = $1", id))
	return j, one(err)
}

// SaveBackupJob inserts j when j.ID is 0, else updates it, and returns its id. ErrConflict: the
// name is taken; ErrNotFound: no job j.ID or no destination j.DestinationID. An update keeps the
// job's kind: an audit job's history is its export watermark, so it cannot become a database job.
func SaveBackupJob(ctx context.Context, db DB, j BackupJob) (int64, error) {
	var ok bool
	if err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM backup_destinations WHERE id = $1)", j.DestinationID).Scan(&ok); err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrNotFound
	}
	if j.ID == 0 {
		err := db.QueryRow(ctx, `INSERT INTO backup_jobs (name, destination_id, cron, keep_last, enabled, public_key, kind)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, j.Name, j.DestinationID, j.Cron, j.KeepLast, j.Enabled, j.PublicKey, cmp.Or(j.Kind, "database")).Scan(&j.ID)
		return j.ID, conflict(err)
	}
	tag, err := db.Exec(ctx, `UPDATE backup_jobs SET name = $2, destination_id = $3, cron = $4, keep_last = $5, enabled = $6,
		public_key = $7, updated_at = now() WHERE id = $1`, j.ID, j.Name, j.DestinationID, j.Cron, j.KeepLast, j.Enabled, j.PublicKey)
	if err != nil {
		return 0, conflict(err)
	}
	if tag.RowsAffected() == 0 {
		return 0, ErrNotFound
	}
	return j.ID, nil
}

// DeleteBackupJob deletes job id with its history; the objects stay in the bucket.
// shortcut: a deleted job's backups stay in the bucket unlisted, offer to delete them when operators ask (TD-275)
func DeleteBackupJob(ctx context.Context, db DB, id int64) error {
	return affected(db.Exec(ctx, "DELETE FROM backup_jobs WHERE id = $1", id))
}

// BackupRun is one backup of a job, queued, running or finished.
type BackupRun struct {
	ID         int64      `json:"id"`
	JobID      int64      `json:"jobId"`
	Trigger    string     `json:"trigger"` // schedule, manual or safety
	Status     string     `json:"status"`  // queued, running, succeeded or failed
	QueuedAt   time.Time  `json:"queuedAt"`
	StartedAt  *time.Time `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	Size       *int64     `json:"sizeBytes"`
	ObjectKey  *string    `json:"objectKey"`
	Error      *string    `json:"error"`
	// AuditFrom and AuditTo are the chain sequences an audit run's file holds; nil on a database run
	// and on an audit run that found no new rows.
	AuditFrom *int64 `json:"auditFromSeq"`
	AuditTo   *int64 `json:"auditToSeq"`
}

const backupRunCols = `id, job_id, trigger, status, queued_at, started_at, finished_at, size_bytes, object_key, error, audit_from_seq, audit_to_seq`

func scanBackupRun(r pgx.Row) (b BackupRun, err error) {
	err = r.Scan(&b.ID, &b.JobID, &b.Trigger, &b.Status, &b.QueuedAt, &b.StartedAt, &b.FinishedAt, &b.Size, &b.ObjectKey, &b.Error, &b.AuditFrom, &b.AuditTo)
	return b, err
}

// ListBackupRuns returns the newest limit runs of job, newest first.
func ListBackupRuns(ctx context.Context, db DB, job int64, limit int) ([]BackupRun, error) {
	rows, err := db.Query(ctx, "SELECT "+backupRunCols+" FROM backup_runs WHERE job_id = $1 ORDER BY id DESC LIMIT $2", job, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (BackupRun, error) { return scanBackupRun(r) })
}

// GetBackupRun returns run id or ErrNotFound.
func GetBackupRun(ctx context.Context, db DB, id int64) (BackupRun, error) {
	b, err := scanBackupRun(db.QueryRow(ctx, "SELECT "+backupRunCols+" FROM backup_runs WHERE id = $1", id))
	return b, one(err)
}

// QueueBackup queues a run of job and returns its id. A scheduled run names its cron minute, and a
// minute already queued returns ErrConflict.
func QueueBackup(ctx context.Context, db DB, job int64, trigger string, minute *time.Time, user *int64) (int64, error) {
	var id int64
	err := db.QueryRow(ctx, `INSERT INTO backup_runs (job_id, trigger, status, scheduled_for, requested_by_user_id)
		VALUES ($1, $2, 'queued', $3, $4) RETURNING id`, job, trigger, minute, user).Scan(&id)
	return id, conflict(err)
}

// ClaimBackup marks the oldest queued run running and returns it, or ErrNotFound. The caller holds
// LockBackup, so no other claim races it.
func ClaimBackup(ctx context.Context, db DB) (BackupRun, error) {
	b, err := scanBackupRun(db.QueryRow(ctx, `UPDATE backup_runs SET status = 'running', started_at = now()
		WHERE id = (SELECT id FROM backup_runs WHERE status = 'queued' ORDER BY id LIMIT 1) RETURNING `+backupRunCols))
	return b, one(err)
}

// StartBackup inserts a running run of job, for a backup the caller runs at once (the safety backup).
func StartBackup(ctx context.Context, db DB, job int64, trigger string) (BackupRun, error) {
	b, err := scanBackupRun(db.QueryRow(ctx, `INSERT INTO backup_runs (job_id, trigger, status, started_at)
		VALUES ($1, $2, 'running', now()) RETURNING `+backupRunCols, job, trigger))
	return b, err
}

// FinishBackup records the end of run id: succeeded with its object and size, or failed with msg.
// key "" on success is an audit run that found no new rows, so wrote no object.
func FinishBackup(ctx context.Context, db DB, id int64, key string, size int64, msg string) error {
	status, k, s, e := "succeeded", &key, &size, (*string)(nil)
	if key == "" {
		k = nil
	}
	if msg != "" {
		status, k, s, e = "failed", nil, nil, &msg
	}
	return affected(db.Exec(ctx, `UPDATE backup_runs SET status = $2, finished_at = now(), object_key = $3, size_bytes = $4, error = $5
		WHERE id = $1`, id, status, k, s, e))
}

// FailInterruptedBackups fails the runs a stopped server left running. The caller holds LockBackup.
func FailInterruptedBackups(ctx context.Context, db DB) error {
	_, err := db.Exec(ctx, `UPDATE backup_runs SET status = 'failed', finished_at = now(),
		error = 'the server stopped during the backup' WHERE status = 'running'`)
	return err
}

// ExpiredBackups returns the succeeded runs of job beyond its newest keep, newest first.
// shortcut: failed runs are never pruned, keep the newest few hundred when a history grows long (TD-274)
func ExpiredBackups(ctx context.Context, db DB, job int64, keep int) ([]BackupRun, error) {
	rows, err := db.Query(ctx, "SELECT "+backupRunCols+` FROM backup_runs WHERE job_id = $1 AND status = 'succeeded'
		ORDER BY id DESC OFFSET $2`, job, keep)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (BackupRun, error) { return scanBackupRun(r) })
}

// HasBackups reports whether job has a stored backup, or one that may still be stored.
func HasBackups(ctx context.Context, db DB, job int64) (bool, error) {
	var has bool
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM backup_runs WHERE job_id = $1 AND (object_key IS NOT NULL OR finished_at IS NULL))", job).Scan(&has)
	return has, err
}

// AuditWatermark returns the highest chain sequence audit job has stored in a succeeded run, 0 when
// none: its next run exports the sealed rows after it. Taken over every succeeded run, not the last,
// so a failed run or one that found nothing does not move it back.
func AuditWatermark(ctx context.Context, db DB, job int64) (int64, error) {
	var seq int64
	err := db.QueryRow(ctx, `SELECT coalesce(max(audit_to_seq), 0) FROM backup_runs WHERE job_id = $1 AND status = 'succeeded'`, job).Scan(&seq)
	return seq, err
}

// SetBackupAuditRange records the chain sequences from..to that audit run id's file holds.
func SetBackupAuditRange(ctx context.Context, db DB, id, from, to int64) error {
	return affected(db.Exec(ctx, `UPDATE backup_runs SET audit_from_seq = $2, audit_to_seq = $3 WHERE id = $1`, id, from, to))
}

// AuditExport is a succeeded audit run with a file, as the Audit log's Load lists it.
type AuditExport struct {
	RunID      int64     `json:"runId,string"`
	Job        string    `json:"job"`
	FinishedAt time.Time `json:"finishedAt"`
	Size       int64     `json:"sizeBytes"`
	ObjectKey  string    `json:"objectKey"`
	From       int64     `json:"fromSeq"`
	To         int64     `json:"toSeq"`
}

// ListAuditExports returns the newest limit audit runs that stored a file, newest first.
func ListAuditExports(ctx context.Context, db DB, limit int) ([]AuditExport, error) {
	rows, err := db.Query(ctx, `SELECT r.id, j.name, r.finished_at, r.size_bytes, r.object_key, r.audit_from_seq, r.audit_to_seq
		FROM backup_runs r JOIN backup_jobs j ON j.id = r.job_id
		WHERE j.kind = 'audit' AND r.status = 'succeeded' AND r.object_key IS NOT NULL AND r.audit_from_seq IS NOT NULL
		ORDER BY r.id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (AuditExport, error) {
		var e AuditExport
		err := r.Scan(&e.RunID, &e.Job, &e.FinishedAt, &e.Size, &e.ObjectKey, &e.From, &e.To)
		return e, err
	})
}

// DeleteBackupRun deletes the history row of run id.
func DeleteBackupRun(ctx context.Context, db DB, id int64) error {
	_, err := db.Exec(ctx, "DELETE FROM backup_runs WHERE id = $1", id)
	return err
}

// SchemaVersion returns the newest applied migration's number and file name.
func SchemaVersion(ctx context.Context, db DB) (int, string, error) {
	var v int
	var name string
	err := db.QueryRow(ctx, "SELECT version, name FROM schema_migrations ORDER BY version DESC LIMIT 1").Scan(&v, &name)
	return v, name, err
}

// RecordSafetyBackup adds the safety backup a live restore took to the restored history, when the
// restored database still has its job.
func RecordSafetyBackup(ctx context.Context, db DB, job int64, started time.Time, key string, size int64) error {
	_, err := db.Exec(ctx, `INSERT INTO backup_runs (job_id, trigger, status, started_at, finished_at, size_bytes, object_key)
		SELECT $1, 'safety', 'succeeded', $2, now(), $3, $4 WHERE EXISTS (SELECT 1 FROM backup_jobs WHERE id = $1)`, job, started, size, key)
	return err
}

// TableSize is the size of one table of the server's schema (ADR 0049).
type TableSize struct {
	Name       string `json:"name"`
	TotalBytes int64  `json:"totalBytes"` // table, indexes and TOAST
	TableBytes int64  `json:"tableBytes"`
	IndexBytes int64  `json:"indexBytes"`
	Rows       int64  `json:"estimatedRows"`
}

// DatabaseSize is the database's size, its server version and its tables by total size.
type DatabaseSize struct {
	Name       string      `json:"database"`
	TotalBytes int64       `json:"totalBytes"`
	Version    string      `json:"postgresVersion"`
	Tables     []TableSize `json:"tables"`
}

// shortcut: estimated rows come from the planner statistics and only the current schema is listed, so a
// table never analysed shows its live-tuple count and other schemas are left out; count exactly or list
// every schema when an operator needs it (TD-282)
// ReadDatabaseSize reads the sizes from the catalogue in one query; it reads no table data.
func ReadDatabaseSize(ctx context.Context, db DB) (DatabaseSize, error) {
	var d DatabaseSize
	var raw []byte
	err := db.QueryRow(ctx, `SELECT current_database(), pg_database_size(current_database()), current_setting('server_version'),
		coalesce((SELECT json_agg(t ORDER BY t."totalBytes" DESC, t.name) FROM (
			SELECT c.relname AS name, pg_total_relation_size(c.oid) AS "totalBytes", pg_relation_size(c.oid) AS "tableBytes",
				pg_indexes_size(c.oid) AS "indexBytes",
				CASE WHEN c.reltuples >= 0 THEN c.reltuples::bigint ELSE coalesce(s.n_live_tup, 0) END AS "estimatedRows"
			FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
			LEFT JOIN pg_stat_user_tables s ON s.relid = c.oid
			WHERE n.nspname = current_schema() AND c.relkind IN ('r', 'p')) t), '[]')`).
		Scan(&d.Name, &d.TotalBytes, &d.Version, &raw)
	if err != nil {
		return d, err
	}
	return d, json.Unmarshal(raw, &d.Tables)
}
