// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/auditchain"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

var ctx = context.Background()

// The settings only serve needs. masterKey is the bytes 0 to 31 in base64.
const (
	publicURL = "https://ci.example.internal"
	masterKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
)

func getenv(kv map[string]string) func(string) string {
	return func(k string) string { return kv[k] }
}

func run(t *testing.T, env map[string]string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = Run(args, &out, &errb, getenv(env))
	return code, out.String(), errb.String()
}

func TestUsageAndVersion(t *testing.T) {
	if code, out, _ := run(t, nil, "version"); code != 0 || out != "minzo-server 1.0.0\n" {
		t.Fatalf("version: %d %q", code, out)
	}
	for _, args := range [][]string{nil, {"nope"}, {"version", "x"}, {"bootstrap-admin"}, {"bootstrap-admin", "--username", "bad name"}} {
		if code, _, errs := run(t, nil, args...); code != 2 || errs == "" {
			t.Errorf("%v: code %d, stderr %q", args, code, errs)
		}
	}
}

func TestConfigErrorStopsBeforeConnecting(t *testing.T) {
	start := time.Now()
	code, _, errs := run(t, map[string]string{"MZ_DATABASE_URL": "postgres://ci:pw@192.0.2.1:5432/ci", "MZ_TLS_CERT": "/x.crt"}, "serve")
	if code != 1 || !strings.Contains(errs, "MZ_TLS") || !strings.Contains(errs, "MZ_PUBLIC_URL is required") ||
		!strings.Contains(errs, "MZ_MASTER_KEY is required") || time.Since(start) > 5*time.Second {
		t.Fatalf("code %d after %v, stderr %q", code, time.Since(start), errs)
	}
}

// TestBootstrap covers the command half of AE3.
func TestBootstrap(t *testing.T) {
	env := map[string]string{"MZ_DATABASE_URL": storetest.Database(t, false)}
	code, out, errs := run(t, env, "bootstrap-admin", "--username", "admin")
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
	otp := strings.TrimSpace(out)
	pool := connect(t, env["MZ_DATABASE_URL"])
	u, err := store.UserByName(ctx, pool, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := auth.CheckPassword(ctx, u.PasswordHash, otp); !ok || !u.MustChangePassword || len(u.Roles) != 1 || u.Roles[0].Role != "admin" {
		t.Fatalf("admin %+v, password ok %v", u, ok)
	}
	code, out, errs = run(t, env, "bootstrap-admin", "--username", "second")
	if code != 1 || out != "" || !strings.Contains(errs, "--force") {
		t.Fatalf("second run: code %d, stdout %q, stderr %q", code, out, errs)
	}
	if code, out, _ := run(t, env, "migrate"); code != 0 || out != "no pending migrations\n" {
		t.Fatalf("migrate: %d %q", code, out)
	}
}

// TestAuditVerify covers the CLI of R45, R46: on a migrated database it exits 0 and prints the
// head, against that head as anchor too; a bad anchor is a usage error; on a broken chain it
// exits 1.
func TestAuditVerify(t *testing.T) {
	env := map[string]string{"MZ_DATABASE_URL": storetest.Database(t, true)}
	pool := connect(t, env["MZ_DATABASE_URL"])
	for range 3 {
		if err := store.Audit(ctx, pool, store.Event{Action: "user.create", TargetType: "user", TargetID: "1"}); err != nil {
			t.Fatal(err)
		}
	}
	if code, out, errs := run(t, env, "audit", "verify"); code != 0 || !strings.HasPrefix(out, "verified: 0 rows\nunsealed: 3 rows, oldest ") ||
		!strings.HasSuffix(out, " ago\n") {
		t.Fatalf("before sealing: code %d, stdout %q, stderr %q", code, out, errs)
	}
	if _, err := auditchain.NewSealer(pool, slog.New(slog.NewTextHandler(io.Discard, nil)), auditchain.Options{}).Pass(ctx); err != nil {
		t.Fatal(err)
	}
	head, _ := store.AuditHead(ctx, pool)
	anchor := fmt.Sprintf("3:%x", head.Hash)
	want := "verified: 3 rows, head " + anchor + " at " + head.At.UTC().Format(time.RFC3339Nano) + "\nunsealed: 0 rows\n"
	for _, args := range [][]string{{"audit", "verify"}, {"audit", "verify", "--anchor", anchor}} {
		if code, out, errs := run(t, env, args...); code != 0 || out != want {
			t.Fatalf("%v: code %d, stdout %q, stderr %q", args, code, out, errs)
		}
	}
	for _, args := range [][]string{{"audit"}, {"audit", "verify", "--anchor", "3:zz"}, {"audit", "verify", "x"}} {
		if code, _, errs := run(t, env, args...); code != 2 || errs == "" {
			t.Errorf("%v: code %d, stderr %q", args, code, errs)
		}
	}

	var id int64
	pool.Exec(ctx, "ALTER TABLE audit_log DISABLE TRIGGER audit_log_append_only")
	if err := pool.QueryRow(ctx, `UPDATE audit_log SET action = 'user.delete' WHERE seq = 2 RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := run(t, env, "audit", "verify"); code != 1 ||
		out != fmt.Sprintf("broken: hash mismatch at sequence 2 (row %d), 1 rows verified before it\nunsealed: 0 rows\n", id) {
		t.Fatalf("broken: code %d, stdout %q, stderr %q", code, out, errs)
	}
}

func connect(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestBootstrapExistingUser(t *testing.T) {
	pool := storetest.New(t)
	store.CreateProject(ctx, pool, "platform")
	u, _ := store.CreateUser(ctx, pool, "dev.tan", "", "", "", false) // single sign-on only
	pool.Exec(ctx, `INSERT INTO user_roles (user_id, role_id, project_id) VALUES
		($1, 'developer', NULL), ($1, 'release_manager', (SELECT id FROM projects WHERE name = 'platform'))`, u.ID)
	store.CreateSession(ctx, pool, u.ID, []byte("s"))
	store.CreateToken(ctx, pool, u.ID, "t", []byte("t"), 90)
	store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.SetDisabled(ctx, tx, u.ID, true) })
	store.CreateSession(ctx, pool, u.ID, []byte("s2"))

	if _, err := bootstrap(ctx, pool, "DEV.TAN", false); err != nil {
		t.Fatal(err)
	}
	got, _ := store.UserByID(ctx, pool, u.ID)
	want := []store.Assignment{{Role: "admin"}, {Role: "release_manager", Project: "platform"}}
	if got.Disabled || !got.MustChangePassword || !got.LocalLogin || !got.SSOLogin || got.PasswordHash == "" || len(got.Roles) != 2 || got.Roles[0] != want[0] || got.Roles[1] != want[1] {
		t.Fatalf("user %+v", got)
	}
	var creds int
	pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM sessions) + (SELECT count(*) FROM api_tokens)").Scan(&creds)
	if creds != 0 {
		t.Fatalf("%d credentials survived", creds)
	}
}

func TestBootstrapConcurrent(t *testing.T) {
	pool := storetest.New(t)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() { _, errs[i] = bootstrap(ctx, pool, []string{"a", "b"}[i], false) })
	}
	wg.Wait()
	if n, _ := store.CountEnabledGlobalAdmins(ctx, pool); n != 1 || (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("%d admins, errors %v", n, errs)
	}
	for _, err := range errs {
		if err != nil && !errors.Is(err, errAdminExists) {
			t.Fatal(err)
		}
	}
}

func TestBootstrapForce(t *testing.T) {
	pool := storetest.New(t)
	first, err := bootstrap(ctx, pool, "admin", false)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := store.UserByName(ctx, pool, "admin")
	store.CreateSession(ctx, pool, u.ID, []byte("s"))
	store.CreateToken(ctx, pool, u.ID, "t", []byte("t"), 90)
	second, err := bootstrap(ctx, pool, "admin", true)
	if err != nil || second == first {
		t.Fatalf("forced bootstrap: %v", err)
	}
	u, _ = store.UserByName(ctx, pool, "admin")
	if ok, _ := auth.CheckPassword(ctx, u.PasswordHash, second); !ok {
		t.Fatal("the new one-time password does not match")
	}
	var creds int
	pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM sessions) + (SELECT count(*) FROM api_tokens)").Scan(&creds)
	es, _ := store.ListAudit(ctx, pool, store.AuditFilter{Action: "auth.bootstrap_admin", Limit: 10})
	if creds != 0 || len(es) != 2 || es[0].Data["forced"] != true || es[1].Data["forced"] != false {
		t.Fatalf("credentials %d, audit %+v", creds, es)
	}
}

func TestServe(t *testing.T) {
	env := map[string]string{"MZ_DATABASE_URL": storetest.Database(t, false), "MZ_LISTEN": "127.0.0.1:0",
		"MZ_PUBLIC_URL": publicURL, "MZ_MASTER_KEY": masterKey, "MZ_S3_BUCKET": "minzo-artifacts"}
	serveAndGet(t, env, "http", http.DefaultClient)
}

func TestServeTLS(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
	selfSigned(t, cert, key)
	env := map[string]string{"MZ_DATABASE_URL": storetest.Database(t, true), "MZ_LISTEN": "127.0.0.1:0",
		"MZ_TLS_CERT": cert, "MZ_TLS_KEY": key, "MZ_PUBLIC_URL": publicURL, "MZ_MASTER_KEY": masterKey, "MZ_S3_BUCKET": "minzo-artifacts"}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, ForceAttemptHTTP2: true}}
	serveAndGet(t, env, "https", client)
}

// serveAndGet starts serve, checks GET /api/me answers 401 without a CSP and GET / answers the
// SPA with one, over HTTP/2 when the scheme is https, and stops it.
func serveAndGet(t *testing.T, env map[string]string, scheme string, client *http.Client) {
	t.Helper()
	sctx, stop := context.WithCancel(ctx)
	addr := make(chan string, 1)
	done := make(chan error, 1)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() { done <- serve(sctx, getenv(env), log, func(a string) { addr <- a }) }()
	select {
	case a := <-addr:
		resp, err := client.Get(scheme + "://" + a + "/api/me")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("Content-Security-Policy") != "" ||
			!strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
			t.Errorf("GET /api/me: %d %v, want a JSON 401 without a CSP", resp.StatusCode, resp.Header)
		}
		if scheme == "https" && resp.ProtoMajor != 2 {
			t.Errorf("GET /api/me over %s, want HTTP/2", resp.Proto)
		}
		resp, err = client.Get(scheme + "://" + a + "/runs/7")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("GET /runs/7: %d %v, want the SPA", resp.StatusCode, resp.Header)
		}
	case err := <-done:
		t.Fatalf("serve stopped: %v", err)
	}
	stop()
	if err := <-done; err != nil {
		t.Fatalf("serve returned %v", err)
	}
}

func selfSigned(t *testing.T, certPath, keyPath string) {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{"localhost"}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalPKCS8PrivateKey(k)
	os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), 0o600)
}
