// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/server/backup"
	"github.com/batikair/pipelines/internal/server/store"
)

func testPublicKey(t testing.TB) string {
	_, pub, err := backup.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

// backupFixture makes a destination and a job on it and returns their ids.
func backupFixture(f *fixtures) (dest, job int64) {
	n := f.next()
	dest, err := store.SaveBackupDestination(ctx, f.e.pool, store.BackupDestination{Name: "d" + n, Bucket: "backups-" + n})
	if err != nil {
		f.e.t.Fatal(err)
	}
	job, err = store.SaveBackupJob(ctx, f.e.pool, store.BackupJob{Name: "j" + n, DestinationID: dest, Cron: "0 3 * * *", KeepLast: 3,
		Enabled: true, PublicKey: testPublicKey(f.e.t)})
	if err != nil {
		f.e.t.Fatal(err)
	}
	return dest, job
}

// backupMatrixRows are the matrix rows of the backup routes; matrixRows appends them. The restore
// is sent with a wrong confirmation, so the admin gets past the gates to the 400.
func backupMatrixRows() []matrixRow {
	dest := func(f *fixtures) map[string]any {
		return map[string]any{"name": "m" + f.next(), "bucket": "matrix-backups"}
	}
	jobBody := func(f *fixtures) map[string]any {
		d, _ := backupFixture(f)
		return map[string]any{"name": "m" + f.next(), "destinationId": d, "cron": "0 3 * * *", "keepLast": 2, "publicKey": testPublicKey(f.e.t)}
	}
	return []matrixRow{
		{"GET", "/api/backups/destinations", "ynnnnnnn", static("/api/backups/destinations", nil)},
		{"POST", "/api/backups/destinations", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) { return "/api/backups/destinations", dest(f) }},
		{"PUT", "/api/backups/destinations/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			d, _ := backupFixture(f)
			return "/api/backups/destinations/" + itoa(d), dest(f)
		}},
		{"DELETE", "/api/backups/destinations/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			d, err := store.SaveBackupDestination(ctx, f.e.pool, store.BackupDestination{Name: "x" + f.next(), Bucket: "unused"})
			if err != nil {
				f.e.t.Fatal(err)
			}
			return "/api/backups/destinations/" + itoa(d), nil
		}},
		{"POST", "/api/backups/destinations/{id}/test", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			d, _ := backupFixture(f)
			return "/api/backups/destinations/" + itoa(d) + "/test", nil
		}},
		{"GET", "/api/backups/jobs", "ynnnnnnn", static("/api/backups/jobs", nil)},
		{"POST", "/api/backups/jobs", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) { return "/api/backups/jobs", jobBody(f) }},
		{"PUT", "/api/backups/jobs/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			_, j := backupFixture(f)
			return "/api/backups/jobs/" + itoa(j), jobBody(f)
		}},
		{"DELETE", "/api/backups/jobs/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			_, j := backupFixture(f)
			return "/api/backups/jobs/" + itoa(j), nil
		}},
		{"POST", "/api/backups/jobs/{id}/run", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			_, j := backupFixture(f)
			return "/api/backups/jobs/" + itoa(j) + "/run", nil
		}},
		{"GET", "/api/backups/jobs/{id}/runs", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			_, j := backupFixture(f)
			return "/api/backups/jobs/" + itoa(j) + "/runs", nil
		}},
		{"POST", "/api/backups/runs/{id}/restore", "vnnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			_, j := backupFixture(f)
			id, err := store.QueueBackup(ctx, f.e.pool, j, "manual", nil, nil)
			if err != nil {
				f.e.t.Fatal(err)
			}
			return "/api/backups/runs/" + itoa(id) + "/restore", map[string]any{"confirm": "not the database"}
		}},
	}
}

func TestBackupRoutes(t *testing.T) {
	e := newEnv(t)
	e.s.opts.Backups.S3.Bucket = "ci-artifacts"
	admin := e.token(e.user("ba", global("admin")))
	viewer := e.token(e.user("bv", global("viewer")))
	do := func(method, path string, body any) resp {
		return e.do(req{method: method, path: path, bearer: admin, body: body})
	}
	pub := testPublicKey(t)

	// destinations: validation, the artifact bucket, a taken name
	do("POST", "/api/backups/destinations", map[string]any{"name": "", "bucket": "b-ok"}).want(http.StatusBadRequest)
	do("POST", "/api/backups/destinations", map[string]any{"name": "s3", "bucket": "Bad_Bucket"}).want(http.StatusBadRequest)
	do("POST", "/api/backups/destinations", map[string]any{"name": "s3", "bucket": "ci-artifacts"}).want(http.StatusBadRequest)
	do("POST", "/api/backups/destinations", map[string]any{"name": "s3", "bucket": "b-ok", "endpoint": "ftp://x"}).want(http.StatusBadRequest)
	d := do("POST", "/api/backups/destinations", map[string]any{"name": "s3", "bucket": "b-ok", "prefix": "/db/"}).want(http.StatusCreated).json()
	if d["prefix"] != "db" {
		t.Fatalf("destination %v", d)
	}
	dest := int64(d["id"].(float64))
	do("POST", "/api/backups/destinations", map[string]any{"name": "s3", "bucket": "b-two"}).want(http.StatusConflict)
	e.do(req{method: "POST", path: "/api/backups/destinations", bearer: viewer, body: map[string]any{"name": "v", "bucket": "b-v"}}).want(http.StatusForbidden)

	// jobs: cron, keep and key checks
	job := map[string]any{"name": "nightly", "destinationId": dest, "cron": "0 3 * * *", "keepLast": 7, "publicKey": pub}
	bad := func(k string, v any) map[string]any {
		b := map[string]any{}
		for kk, vv := range job {
			b[kk] = vv
		}
		b[k] = v
		return b
	}
	do("POST", "/api/backups/jobs", bad("cron", "0 3 * *")).want(http.StatusBadRequest)
	do("POST", "/api/backups/jobs", bad("keepLast", 0)).want(http.StatusBadRequest)
	do("POST", "/api/backups/jobs", bad("publicKey", "nope")).want(http.StatusBadRequest)
	do("POST", "/api/backups/jobs", bad("destinationId", 999999)).want(http.StatusNotFound)
	j := do("POST", "/api/backups/jobs", job).want(http.StatusCreated).json()
	id := itoa(int64(j["id"].(float64)))
	if j["enabled"] != true || j["keyFingerprint"] == "" || j["destination"] != "s3" {
		t.Fatalf("job %v", j)
	}

	// a destination in use cannot go
	if do("DELETE", "/api/backups/destinations/"+itoa(dest), nil).want(http.StatusConflict).code() != "in_use" {
		t.Fatal("in use")
	}

	// run now queues a run, which the history lists
	r := do("POST", "/api/backups/jobs/"+id+"/run", nil).want(http.StatusAccepted).json()
	if r["status"] != "queued" || r["trigger"] != "manual" {
		t.Fatalf("run %v", r)
	}
	runs := do("GET", "/api/backups/jobs/"+id+"/runs", nil).want(http.StatusOK).json()["items"].([]any)
	if len(runs) != 1 {
		t.Fatalf("runs %v", runs)
	}
	run := itoa(int64(runs[0].(map[string]any)["id"].(float64)))

	// restore: the confirmation, then only a succeeded backup
	list := do("GET", "/api/backups/jobs", nil).want(http.StatusOK).json()
	db := list["database"].(string)
	if do("POST", "/api/backups/runs/"+run+"/restore", map[string]any{"confirm": "x"}).want(http.StatusBadRequest).code() != "confirm_mismatch" {
		t.Fatal("confirm")
	}
	if do("POST", "/api/backups/runs/"+run+"/restore", map[string]any{"confirm": db}).want(http.StatusConflict).code() != "not_restorable" {
		t.Fatal("queued run restored")
	}

	// audit rows for every change
	var n int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM audit_log WHERE action LIKE 'backup.%'").Scan(&n); err != nil || n != 3 {
		t.Fatalf("audit rows %d %v", n, err)
	}
	do("DELETE", "/api/backups/jobs/"+id, nil).want(http.StatusNoContent)
	do("DELETE", "/api/backups/destinations/"+itoa(dest), nil).want(http.StatusNoContent)
}

// TestMaintenance: while a restore runs, every API call answers 503 maintenance.
func TestMaintenance(t *testing.T) {
	e := newEnv(t)
	e.s.opts.Backups.Start(backup.LiveRestore{Stop: func() { select {} }})
	if got := e.do(req{method: "GET", path: "/api/me"}); got.Code != http.StatusServiceUnavailable || got.code() != "maintenance" {
		t.Fatalf("status %d %s", got.Code, got.Body.String())
	}
}
