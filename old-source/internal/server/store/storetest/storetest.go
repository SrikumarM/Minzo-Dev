// SPDX-License-Identifier: Apache-2.0

// Package storetest gives each test its own PostgreSQL database on the server named by
// CI_TEST_DATABASE_URL (scripts/testdb.sh starts one). Without that variable the test is skipped,
// unless CI_REQUIRE_DB=1, which scripts/dev.sh sets while the test database runs.
package storetest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// templateLock serializes template creation across test processes; it is not one of the
// server's advisory lock keys.
const templateLock = 4242

var (
	mu       sync.Mutex // CREATE DATABASE from one template, one at a time
	tmplOnce sync.Once
	tmplName string
	tmplErr  error
)

// New returns a pool on a new database with every migration applied. The database is dropped
// when the test ends.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	u := Database(t, true)
	pool, err := pgxpool.New(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Database creates a database, migrated or empty, and returns its URL. It is dropped when the
// test ends; register later cleanups that use it after this call, so they run first.
func Database(t testing.TB, migrated bool) string {
	t.Helper()
	base := os.Getenv("CI_TEST_DATABASE_URL")
	if base == "" {
		if os.Getenv("CI_REQUIRE_DB") == "1" {
			t.Fatal("CI_REQUIRE_DB=1 but CI_TEST_DATABASE_URL is not set")
		}
		t.Skip("CI_TEST_DATABASE_URL is not set; run scripts/testdb.sh start, then the tests through scripts/dev.sh")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("test database: %v", err)
	}
	defer admin.Close(ctx)

	name := "t_" + random()
	sql := "CREATE DATABASE " + name
	if migrated {
		tmplOnce.Do(func() { tmplName, tmplErr = template(ctx, base) })
		if tmplErr != nil {
			t.Fatalf("test database template: %v", tmplErr)
		}
		sql += " TEMPLATE " + tmplName
	}
	// PostgreSQL refuses to copy a template another session is copying at the same moment.
	mu.Lock()
	_, err = admin.Exec(ctx, sql)
	mu.Unlock()
	if err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(ctx, base)
		if err != nil {
			t.Errorf("drop test database: %v", err)
			return
		}
		defer c.Close(ctx)
		if _, err := c.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})
	return withDB(base, name)
}

// template returns a migrated template database, named after a hash of the migrations so test
// runs with the same migrations share it, and creates it when missing.
func template(ctx context.Context, base string) (string, error) {
	h := sha256.New()
	err := fs.WalkDir(migrations.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(migrations.FS, p)
		h.Write([]byte(p))
		h.Write(b)
		return err
	})
	if err != nil {
		return "", err
	}
	name := "tmpl_" + hex.EncodeToString(h.Sum(nil))[:16]

	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		return "", err
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, "SELECT pg_advisory_lock($1)", templateLock); err != nil {
		return "", err
	}
	defer admin.Exec(ctx, "SELECT pg_advisory_unlock($1)", templateLock) //nolint:errcheck
	var exists bool
	if err := admin.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)", name).Scan(&exists); err != nil {
		return "", err
	}
	if exists {
		return name, nil
	}
	// Build under a temporary name and rename, so a crash never leaves a half-migrated template.
	build := name + "_build"
	if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+build+" WITH (FORCE)"); err != nil {
		return "", err
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+build); err != nil {
		return "", err
	}
	pool, err := store.Open(ctx, withDB(base, build), 10*time.Second)
	if err != nil {
		return "", err
	}
	_, err = store.Migrate(ctx, pool, migrations.FS)
	pool.Close()
	if err != nil {
		return "", err
	}
	if _, err := admin.Exec(ctx, "ALTER DATABASE "+build+" RENAME TO "+name); err != nil {
		return "", err
	}
	return name, nil
}

// withDB returns base with its database name replaced.
func withDB(base, db string) string {
	u, err := url.Parse(base)
	if err != nil {
		panic(err)
	}
	u.Path = "/" + db
	return u.String()
}

func random() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}
