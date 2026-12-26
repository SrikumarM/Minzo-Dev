// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/backup"
	"minzo.dev/minzo/internal/server/cronrunner"
	"minzo.dev/minzo/internal/server/store"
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
			d, err := store.SaveBackupDestination(ctx, f.e.pool, store.BackupDestination{Name: "p" + f.next(), Bucket: "unused"})
			if err != nil {
				f.e.t.Fatal(err)
			}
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
		{"GET", "/api/backups/database", "ynnnnnnn", static("/api/backups/database", nil)},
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
	e.s.opts.Backups.S3.Bucket = "minzo-artifacts"
	adminUser := e.user("ba", global("admin"))
	admin := e.token(adminUser)
	viewer := e.token(e.user("bv", global("viewer")))
	do := func(method, path string, body any) resp {
		return e.do(req{method: method, path: path, bearer: admin, body: body})
	}
	pub := testPublicKey(t)

	// destinations: validation, the artifact bucket, a taken name
	do("POST", "/api/backups/destinations", map[string]any{"name": "", "bucket": "b-ok"}).want(http.StatusBadRequest)
	do("POST", "/api/backups/destinations", map[string]any{"name": "s3", "bucket": "Bad_Bucket"}).want(http.StatusBadRequest)
	do("POST", "/api/backups/destinations", map[string]any{"name": "s3", "bucket": "minzo-artifacts"}).want(http.StatusBadRequest)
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

	// a destination in use cannot go, nor move
	do("PUT", "/api/backups/destinations/"+itoa(dest), map[string]any{"name": "s3", "type": "local", "path": "x"}).want(http.StatusConflict)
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

	// a job with backups keeps its destination, where they are
	d2 := do("POST", "/api/backups/destinations", map[string]any{"name": "s3b", "bucket": "b-two"}).want(http.StatusCreated).json()
	if do("PUT", "/api/backups/jobs/"+id, bad("destinationId", int64(d2["id"].(float64)))).want(http.StatusConflict).code() != "in_use" {
		t.Fatal("a job with a backup was moved")
	}

	// restore: the confirmation, then only a succeeded backup
	list := do("GET", "/api/backups/jobs", nil).want(http.StatusOK).json()
	db := list["database"].(string)
	restore := func(cookie string, body any) resp {
		return e.do(req{method: "POST", path: "/api/backups/runs/" + run + "/restore", cookie: cookie, csrf: true, body: body})
	}
	ac := e.session(adminUser)
	if restore(ac, map[string]any{"confirm": "x"}).want(http.StatusBadRequest).code() != "confirm_mismatch" {
		t.Fatal("confirm")
	}
	if restore(ac, map[string]any{"confirm": db}).want(http.StatusConflict).code() != "not_restorable" {
		t.Fatal("queued run restored")
	}
	// A restore replaces every user and role: never from an API token, and only by someone who
	// already holds all of the Admin role.
	do("POST", "/api/backups/runs/"+run+"/restore", map[string]any{"confirm": db}).want(http.StatusForbidden)
	e.role("restorer", map[string]string{"backups.view": "all", "backups.restore": "all"})
	if restore(e.session(e.user("br", global("restorer"))), map[string]any{"confirm": db}).want(http.StatusForbidden).code() != "escalation" {
		t.Fatal("a restorer without the Admin role's permissions got past the guard")
	}

	// audit rows for every change
	var n int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM audit_log WHERE action LIKE 'backup.%'").Scan(&n); err != nil || n != 4 {
		t.Fatalf("audit rows %d %v", n, err)
	}
	do("DELETE", "/api/backups/jobs/"+id, nil).want(http.StatusNoContent)
	do("DELETE", "/api/backups/destinations/"+itoa(dest), nil).want(http.StatusNoContent)

	// local destinations (ADR 0050): a folder under MZ_BACKUP_DIR, never outside it
	for _, p := range []string{"", "/etc", "../x", "a/../../x", "a/./b"} {
		do("POST", "/api/backups/destinations", map[string]any{"name": "loc", "type": "local", "path": p}).want(http.StatusBadRequest)
	}
	do("POST", "/api/backups/destinations", map[string]any{"name": "loc", "type": "ftp", "bucket": "b-ok"}).want(http.StatusBadRequest)
	e.s.opts.Backups.Dir = t.TempDir()
	l := do("POST", "/api/backups/destinations", map[string]any{"name": "loc", "type": "local", "path": "prod", "bucket": "ignored"}).
		want(http.StatusCreated).json()
	if l["type"] != "local" || l["path"] != "prod" || l["bucket"] != "" {
		t.Fatalf("local destination %v", l)
	}
	if probe := do("POST", "/api/backups/destinations/"+itoa(int64(l["id"].(float64)))+"/test", nil).want(http.StatusOK).json(); probe["ok"] != true {
		t.Fatalf("test %v", probe)
	}
	// switching it to S3 clears the folder
	s3 := do("PUT", "/api/backups/destinations/"+itoa(int64(l["id"].(float64))), map[string]any{"name": "loc", "bucket": "b-loc"}).want(http.StatusOK).json()
	if s3["type"] != "s3" || s3["path"] != "" {
		t.Fatalf("switched destination %v", s3)
	}
}

// TestMaintenance: while a restore runs, every API call answers 503 maintenance.
func TestMaintenance(t *testing.T) {
	e := newEnv(t)
	e.s.opts.Backups.Start(backup.LiveRestore{Stop: func() { select {} }})
	if got := e.do(req{method: "GET", path: "/api/me"}); got.Code != http.StatusServiceUnavailable || got.code() != "maintenance" {
		t.Fatalf("status %d %s", got.Code, got.Body.String())
	}
}

// TestBackupDatabase: the Overview's sizes come from the catalogue, every table of the schema by
// total size, with the parts adding up and no row of any table.
func TestBackupDatabase(t *testing.T) {
	e := newEnv(t)
	tok := e.token(e.user("bd", global("admin")))
	if _, err := e.pool.Exec(ctx, "ANALYZE users"); err != nil {
		t.Fatal(err)
	}
	r := e.do(req{method: "GET", path: "/api/backups/database", bearer: tok}).want(http.StatusOK)
	var d store.DatabaseSize
	if err := json.Unmarshal(r.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if d.Name == "" || d.TotalBytes <= 0 || d.Version == "" || len(d.Tables) < 20 {
		t.Fatalf("database %+v", d)
	}
	var users *store.TableSize
	for i, x := range d.Tables {
		if i > 0 && x.TotalBytes > d.Tables[i-1].TotalBytes {
			t.Errorf("%s (%d) after %s (%d): not sorted by total size", x.Name, x.TotalBytes, d.Tables[i-1].Name, d.Tables[i-1].TotalBytes)
		}
		if x.TotalBytes < x.TableBytes+x.IndexBytes {
			t.Errorf("%s: total %d below table %d + indexes %d", x.Name, x.TotalBytes, x.TableBytes, x.IndexBytes)
		}
		if x.Name == "users" {
			users = &d.Tables[i]
		}
	}
	if users == nil || users.Rows < 1 {
		t.Errorf("users %+v", users)
	}
	if strings.Contains(r.Body.String(), "password_hash") || strings.Contains(r.Body.String(), "argon2") {
		t.Error("the answer holds table data")
	}
}

func TestNextMatch(t *testing.T) {
	from := time.Date(2026, 11, 10, 3, 0, 30, 0, time.UTC)
	for cron, want := range map[string]string{"0 3 * * *": "2026-11-11T03:00:00Z", "*/15 * * * *": "2026-11-10T03:15:00Z",
		"30 4 * * 1": "2026-11-16T04:30:00Z",
		"0 0 29 2 *": "", // the next 29 February is over a year away
	} {
		spec, err := cronrunner.Parse(cron)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := nextMatch(spec, from)
		if cron == "0 0 29 2 *" {
			if ok {
				t.Errorf("%s: %v, want none within a year", cron, got)
			}
			continue
		}
		if !ok || got.Format(time.RFC3339) != want {
			t.Errorf("%s: %v %v, want %s", cron, got, ok, want)
		}
	}
}
