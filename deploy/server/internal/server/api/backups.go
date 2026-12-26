// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/safedial"
	"minzo.dev/minzo/internal/server/backup"
	"minzo.dev/minzo/internal/server/cronrunner"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// backupRoutes declares the database backup routes (ADR 0047); table appends them.
func (s *Server) backupRoutes() []route {
	sessionOnly := func(rt route) route { rt.SessionOnly = true; return rt }
	r := func(method, pattern string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: rbac.Global}, h: h}
	}
	const dest, job = "/api/backups/destinations", "/api/backups/jobs"
	return []route{
		r("GET", dest, rbac.BackupsView, s.backupDestinations),
		critical("backup.save", r("POST", dest, rbac.BackupsManage, s.saveBackupDestination)),
		critical("backup.save", r("PUT", dest+"/{id}", rbac.BackupsManage, s.saveBackupDestination)),
		critical("backup.delete", r("DELETE", dest+"/{id}", rbac.BackupsManage, s.deleteBackupDestination)),
		r("POST", dest+"/{id}/test", rbac.BackupsManage, s.testBackupDestination),
		r("GET", job, rbac.BackupsView, s.backupJobs),
		critical("backup.save", r("POST", job, rbac.BackupsManage, s.saveBackupJob)),
		critical("backup.save", r("PUT", job+"/{id}", rbac.BackupsManage, s.saveBackupJob)),
		critical("backup.delete", r("DELETE", job+"/{id}", rbac.BackupsManage, s.deleteBackupJob)),
		r("POST", job+"/{id}/run", rbac.BackupsManage, s.runBackupJob),
		r("GET", job+"/{id}/runs", rbac.BackupsView, s.backupRuns),
		// A restore replaces every user and role, so it is a browser action of someone who already holds
		// every permission of the Admin role (checked in restoreBackup).
		sessionOnly(r("POST", "/api/backups/runs/{id}/restore", rbac.BackupsRestore, s.restoreBackup)),
		r("GET", "/api/backups/database", rbac.BackupsView, s.backupDatabase),
	}
}

func (s *Server) backupDestinations(c *call) error {
	ds, err := store.ListBackupDestinations(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"items": ds})
	return nil
}

var (
	bucketRule = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionRule = regexp.MustCompile(`^[a-z0-9-]{0,50}$`)
)

// saveBackupDestination creates a destination (POST) or replaces one (PUT). The artifact bucket is
// refused: backups must not share its lifecycle rules or its pruner.
func (s *Server) saveBackupDestination(c *call) error {
	var b struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Path     string `json:"path"`
		Bucket   string `json:"bucket"`
		Prefix   string `json:"prefix"`
		Region   string `json:"region"`
		Endpoint string `json:"endpoint"`
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Type == "local" {
		// A local destination is only its folder; the S3 fields stay empty.
		d := store.BackupDestination{Name: strings.TrimSpace(b.Name), Type: "local", Path: strings.TrimSpace(b.Path)}
		if d.Name == "" || len(d.Name) > 100 {
			return badRequest("name must be 1 to 100 characters")
		}
		if err := backup.CheckLocalPath(d.Path); err != nil {
			return badRequest("%v", err)
		}
		return s.storeBackupDestination(c, d)
	}
	if b.Type != "" && b.Type != "s3" {
		return badRequest("type must be s3 or local")
	}
	d := store.BackupDestination{Name: strings.TrimSpace(b.Name), Type: "s3", Bucket: strings.TrimSpace(b.Bucket), Prefix: strings.Trim(strings.TrimSpace(b.Prefix), "/"),
		Region: strings.TrimSpace(b.Region), Endpoint: strings.TrimSpace(b.Endpoint)}
	switch {
	case d.Name == "" || len(d.Name) > 100:
		return badRequest("name must be 1 to 100 characters")
	case !bucketRule.MatchString(d.Bucket):
		return badRequest("bucket must be an S3 bucket name: 3 to 63 lowercase letters, digits, '.' and '-'")
	case d.Bucket == s.opts.Backups.S3.Bucket:
		return badRequest("bucket %s is the artifact bucket (MZ_S3_BUCKET); give backups a bucket of their own", d.Bucket)
	case len(d.Prefix) > 200:
		return badRequest("prefix must be at most 200 characters")
	case !regionRule.MatchString(d.Region):
		return badRequest("region must be a region name such as eu-west-1, or empty for MZ_S3_REGION")
	}
	if d.Endpoint != "" {
		u, err := url.Parse(d.Endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(d.Endpoint) > 300 {
			return badRequest("endpoint must be an absolute http or https URL, or empty for MZ_S3_ENDPOINT")
		}
		// Refuse an endpoint that points at the loopback, link-local, multicast or unspecified
		// address: the S3 probe dials it with the host's ambient credentials, so an unchecked endpoint
		// such as http://169.254.169.254/ turns the test into an SSRF probe of the server's own host
		// (finding 3). A private endpoint is allowed, because an on-prem object store lives on one.
		if addrs, _ := net.LookupHost(u.Hostname()); len(addrs) > 0 {
			for _, a := range addrs {
				if ip, err := netip.ParseAddr(a); err == nil && safedial.Forbidden(ip) {
					return badRequest("endpoint must not point at a loopback or link-local address")
				}
			}
		}
	}
	return s.storeBackupDestination(c, d)
}

// storeBackupDestination saves the checked destination d and answers it.
func (s *Server) storeBackupDestination(c *call, d store.BackupDestination) error {
	action := "backup.destination.create"
	var old store.BackupDestination
	if c.r.Method == http.MethodPut {
		id, err := pathID(c, "id")
		if err != nil {
			return err
		}
		d.ID, action = id, "backup.destination.update"
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		if d.ID != 0 {
			var err error
			if old, err = store.LockBackupDestination(c.ctx(), tx, d.ID); err != nil {
				return err
			}
			// A destination's jobs have backups in it: moving it would orphan them and let pruning drop their history.
			if old.Jobs > 0 && (old.Type != d.Type || old.Path != d.Path || old.Bucket != d.Bucket || old.Prefix != d.Prefix) {
				return refused(http.StatusConflict, "in_use", "a backup job uses this destination; its type, folder, bucket and prefix cannot change while jobs keep backups there")
			}
		}
		id, err := store.SaveBackupDestination(c.ctx(), tx, d)
		if err != nil {
			return err
		}
		d.ID = id
		view := func(d store.BackupDestination) map[string]any {
			return map[string]any{"name": d.Name, "type": d.Type, "path": d.Path, "bucket": d.Bucket,
				"prefix": d.Prefix, "region": d.Region, "endpoint": d.Endpoint}
		}
		data := view(d)
		if old.ID != 0 {
			changed(data, view(old), view(d))
		}
		return c.audit(tx, action, "backup_destination", itoa(id), data)
	})
	switch {
	case errors.Is(err, store.ErrConflict):
		return conflictErr("a destination named %s exists", d.Name)
	case errors.Is(err, store.ErrNotFound):
		return notFound("destination")
	case err != nil:
		return err
	}
	saved, err := store.GetBackupDestination(c.ctx(), c.db(), d.ID)
	if err != nil {
		return err
	}
	writeJSON(c.w, map[bool]int{true: http.StatusCreated, false: http.StatusOK}[c.r.Method == http.MethodPost], saved)
	return nil
}

func (s *Server) deleteBackupDestination(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		d, err := store.GetBackupDestination(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		if err := store.DeleteBackupDestination(c.ctx(), tx, id); err != nil {
			return err
		}
		return c.audit(tx, "backup.destination.delete", "backup_destination", itoa(id), map[string]any{"name": d.Name, "type": d.Type, "path": d.Path, "bucket": d.Bucket})
	})
	switch {
	case errors.Is(err, store.ErrConflict):
		return refused(http.StatusConflict, "in_use", "a backup job uses this destination; delete the job first")
	case errors.Is(err, store.ErrNotFound):
		return notFound("destination")
	case err != nil:
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// testBackupDestination writes and deletes a probe object and answers {ok, error}.
func (s *Server) testBackupDestination(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return err
	}
	d, err := store.GetBackupDestination(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return notFound("destination")
	}
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.ctx(), 30*time.Second)
	defer cancel()
	probe := s.opts.Backups.Probe(ctx, d)
	out := map[string]any{"ok": probe == nil}
	if probe != nil {
		out["error"] = probe.Error()
	}
	if err := c.audit(s.pool, "backup.destination.test", "backup_destination", itoa(id), out); err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// backupJobJSON is a job with its key's fingerprint, which the history and the restore dialog show.
type backupJobJSON struct {
	store.BackupJob
	KeyFingerprint string  `json:"keyFingerprint"`
	NextRun        *string `json:"nextRun"` // when the schedule next fires (UTC); null when disabled or never within a year
}

func jobJSON(j store.BackupJob) backupJobJSON {
	out := backupJobJSON{BackupJob: j}
	if k, err := backup.ParsePublic(j.PublicKey); err == nil {
		out.KeyFingerprint = backup.Fingerprint(k)
	}
	if spec, err := cronrunner.Parse(j.Cron); err == nil && j.Enabled {
		if t, ok := nextMatch(spec, time.Now()); ok {
			out.NextRun = optTS(&t)
		}
	}
	return out
}

// shortcut: the next run is found by testing each minute of the coming year, up to 527,040 tests per job on
// each list; give cronrunner a Next that skips by field when jobs or lists grow (TD-283)
// nextMatch returns the first minute after from that spec fires in, within a year.
func nextMatch(spec cronrunner.Spec, from time.Time) (time.Time, bool) {
	t := from.UTC().Truncate(time.Minute).Add(time.Minute)
	for end := t.AddDate(1, 0, 1); t.Before(end); t = t.Add(time.Minute) {
		if spec.Matches(t) {
			return t, true
		}
	}
	return time.Time{}, false
}

// backupDatabase answers the database's size, version and table sizes (ADR 0049); it reads the
// catalogue only, never table data.
func (s *Server) backupDatabase(c *call) error {
	d, err := store.ReadDatabaseSize(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, d)
	return nil
}

func (s *Server) backupJobs(c *call) error {
	jobs, err := store.ListBackupJobs(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	items := make([]backupJobJSON, len(jobs))
	for i, j := range jobs {
		items[i] = jobJSON(j)
	}
	var db string
	if err := s.pool.QueryRow(c.ctx(), "SELECT current_database()").Scan(&db); err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"items": items, "database": db})
	return nil
}

// saveBackupJob creates a job (POST) or replaces one (PUT). The cron is read in UTC.
func (s *Server) saveBackupJob(c *call) error {
	var b struct {
		Name          string `json:"name"`
		Kind          string `json:"kind"`
		DestinationID int64  `json:"destinationId"`
		Cron          string `json:"cron"`
		KeepLast      int    `json:"keepLast"`
		Enabled       *bool  `json:"enabled"`
		PublicKey     string `json:"publicKey"`
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	j := store.BackupJob{Name: strings.TrimSpace(b.Name), Kind: cmp.Or(b.Kind, "database"), DestinationID: b.DestinationID, Cron: strings.TrimSpace(b.Cron),
		KeepLast: b.KeepLast, Enabled: b.Enabled == nil || *b.Enabled, PublicKey: strings.TrimSpace(b.PublicKey)}
	if j.Name == "" || len(j.Name) > 100 {
		return badRequest("name must be 1 to 100 characters")
	}
	// An update keeps the stored kind (store.SaveBackupJob), so kind matters only on create.
	if j.Kind != "database" && j.Kind != backup.KindAudit {
		return badRequest("kind must be database or audit")
	}
	if _, err := cronrunner.Parse(j.Cron); err != nil {
		return badRequest("cron: %v", err)
	}
	if j.KeepLast < 1 || j.KeepLast > 1000 {
		return badRequest("keepLast must be an integer from 1 to 1000")
	}
	if _, err := backup.ParsePublic(j.PublicKey); err != nil {
		return badRequest("publicKey: %v", err)
	}
	action := "backup.job.create"
	if c.r.Method == http.MethodPut {
		id, err := pathID(c, "id")
		if err != nil {
			return err
		}
		j.ID, action = id, "backup.job.update"
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		var old store.BackupJob
		if j.ID != 0 {
			var err error
			if old, err = store.GetBackupJob(c.ctx(), tx, j.ID); err != nil {
				return err
			}
			j.Kind = old.Kind // an update keeps it
			// A restore and the pruning look a job's backups up in its destination, so moving the job would lose them.
			if j.DestinationID != old.DestinationID {
				if stored, err := store.HasBackups(c.ctx(), tx, j.ID); err != nil {
					return err
				} else if stored {
					return refused(http.StatusConflict, "in_use", "this job keeps backups at its destination; create a new job for the other destination")
				}
			}
		}
		id, err := store.SaveBackupJob(c.ctx(), tx, j)
		if err != nil {
			return err
		}
		j.ID = id
		view := func(j store.BackupJob) map[string]any {
			return map[string]any{"name": j.Name, "kind": j.Kind, "destinationId": j.DestinationID,
				"cron": j.Cron, "keepLast": j.KeepLast, "enabled": j.Enabled, "keyFingerprint": jobJSON(j).KeyFingerprint}
		}
		data := view(j)
		if old.ID != 0 {
			changed(data, view(old), view(j))
		}
		return c.audit(tx, action, "backup_job", itoa(id), data)
	})
	switch {
	case errors.Is(err, store.ErrConflict):
		return conflictErr("a backup job named %s exists", j.Name)
	case errors.Is(err, store.ErrNotFound):
		return notFound("backup job or destination")
	case err != nil:
		return err
	}
	saved, err := store.GetBackupJob(c.ctx(), c.db(), j.ID)
	if err != nil {
		return err
	}
	writeJSON(c.w, map[bool]int{true: http.StatusCreated, false: http.StatusOK}[c.r.Method == http.MethodPost], jobJSON(saved))
	return nil
}

func (s *Server) pathBackupJob(c *call, db store.DB) (store.BackupJob, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.BackupJob{}, err
	}
	j, err := store.GetBackupJob(c.ctx(), db, id)
	if errors.Is(err, store.ErrNotFound) {
		return j, notFound("backup job")
	}
	return j, err
}

func (s *Server) deleteBackupJob(c *call) error {
	err := s.tx(c, func(tx pgx.Tx) error {
		j, err := s.pathBackupJob(c, tx)
		if err != nil {
			return err
		}
		if err := store.DeleteBackupJob(c.ctx(), tx, j.ID); err != nil {
			return err
		}
		return c.audit(tx, "backup.job.delete", "backup_job", itoa(j.ID), map[string]any{"name": j.Name})
	})
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// runBackupJob queues a run of the job; the leader's backup loop takes it.
func (s *Server) runBackupJob(c *call) error {
	var id int64
	err := s.tx(c, func(tx pgx.Tx) error {
		j, err := s.pathBackupJob(c, tx)
		if err != nil {
			return err
		}
		if id, err = store.QueueBackup(c.ctx(), tx, j.ID, "manual", nil, &c.p.User.ID); err != nil {
			return err
		}
		return c.audit(tx, "backup.job.run", "backup_job", itoa(j.ID), map[string]any{"name": j.Name, "run": id})
	})
	if err != nil {
		return err
	}
	s.opts.Backups.Wake()
	run, err := store.GetBackupRun(c.ctx(), s.pool, id)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusAccepted, run)
	return nil
}

// backupRuns lists the newest 100 runs of a job.
// shortcut: one page of 100, no cursor, add one if a job's history needs paging (TD-276)
func (s *Server) backupRuns(c *call) error {
	j, err := s.pathBackupJob(c, s.pool)
	if err != nil {
		return err
	}
	runs, err := store.ListBackupRuns(c.ctx(), s.pool, j.ID, 100)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"items": runs})
	return nil
}

// restoreBackup checks the key, the schema and the master key, then restores in the background in
// maintenance mode and restarts the server (ADR 0047). The private key stays in this request's
// memory and the restore's; it is never stored or logged.
func (s *Server) restoreBackup(c *call) error {
	var b struct {
		Confirm    string `json:"confirm"`
		PrivateKey string `json:"privateKey"`
		// Still decoded, so an older page's body is accepted, but it accepts nothing: see LiveRestore.
		AcknowledgeMasterKey bool `json:"acknowledgeMasterKey"`
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	// The restored users and roles replace today's, so a caller who could not give the Admin role
	// could take it back from an older backup.
	if err := s.coversRoles(c, []store.Assignment{globalAdmin}); err != nil {
		return err
	}
	id, err := pathID(c, "id")
	if err != nil {
		return err
	}
	run, err := store.GetBackupRun(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return notFound("backup")
	}
	if err != nil {
		return err
	}
	var db string
	if err := s.pool.QueryRow(c.ctx(), "SELECT current_database()").Scan(&db); err != nil {
		return err
	}
	if b.Confirm != db {
		return refused(http.StatusBadRequest, "confirm_mismatch", "type the database name %s to confirm the restore", db)
	}
	if run.Status != "succeeded" || run.ObjectKey == nil {
		return refused(http.StatusConflict, "not_restorable", "only a succeeded backup can be restored")
	}
	// Refused before Prepare reads the file, and before Start would take a safety backup.
	if j, err := store.GetBackupJob(c.ctx(), s.pool, run.JobID); err != nil {
		return err
	} else if j.Kind == backup.KindAudit {
		return refused(http.StatusConflict, "not_restorable", "an audit log backup cannot be restored; view it with Load on the Audit log")
	}
	key, err := backup.ParsePrivate(b.PrivateKey)
	if err != nil {
		return badRequest("privateKey: %v", err)
	}
	r := backup.LiveRestore{Run: run, Key: key, By: c.p.User.Username, Stop: s.opts.StopLoops, Restart: s.opts.Restart}
	ctx, cancel := context.WithTimeout(c.ctx(), time.Minute)
	defer cancel()
	h, err := s.opts.Backups.Prepare(ctx, r)
	if errors.Is(err, backup.ErrMasterKey) { // also ErrUnsigned
		return refused(http.StatusConflict, "not_verifiable", "%v; restore it on the server host with minzo-server restore "+
			"--accept-master-key-mismatch, or restore a backup this server made", err)
	}
	if err != nil {
		return badRequest("%v", err)
	}
	// Written to the current database: a successful restore replaces it and writes backup.restore.
	if err := c.audit(s.pool, "backup.restore_start", "backup_run", itoa(run.ID), map[string]any{"objectKey": *run.ObjectKey,
		"schemaVersion": h.SchemaVersion, "serverVersion": h.ServerVersion}); err != nil {
		return err
	}
	s.opts.Backups.Start(r)
	writeJSON(c.w, http.StatusAccepted, map[string]any{"status": "restoring", "backup": h})
	return nil
}
