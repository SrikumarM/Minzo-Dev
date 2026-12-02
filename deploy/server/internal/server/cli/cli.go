// SPDX-License-Identifier: Apache-2.0

// Package cli runs the minzo-server commands: serve, migrate, bootstrap-admin, setup-token, audit
// verify, seed-demo, task import, backup keygen, restore and version (docs/configuration.md).
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/auditchain"
	"minzo.dev/minzo/internal/server/config"
	"minzo.dev/minzo/internal/server/objects"
	"minzo.dev/minzo/internal/server/plugins"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/tasks"
	"minzo.dev/minzo/internal/version"
	"minzo.dev/minzo/migrations"
)

const usage = `usage: minzo-server <command>

commands:
  serve                                 run the server; applies pending migrations first
  migrate                               apply pending database migrations
  bootstrap-admin --username <name>     create the first global Admin, or re-enable one,
                  [--force]             and print a one-time password; --force also works
                                        while an enabled Admin exists
  setup-token [--rotate]                print the first-run setup token of an install that has
                                        no administrator yet, for /signup; --rotate expires it
                                        and mints a new one. Both are refused once an enabled
                                        Admin exists
  audit verify [--anchor <seq>:<hash>]  verify the audit hash chain, against a head line kept
                                        outside the database when given; exits 0 when
                                        verified, 1 when broken and 2 on error
  seed-demo --i-understand-this-is-demo-data
                                        fill a development database with sample data;
                                        refuses, with status 2, a database that holds real
                                        work (docs/configuration.md)
  task import <folder|zip>              import a plugin task bundle (docs/plugin-sdk.md);
                                        exits 1 when refused, also for a version
                                        imported already
  backup keygen --out <file>            write a new backup private key to <file> (mode 0600)
                                        and print its public key for a backup job
  restore --key <file> (--destination-url s3://<bucket>/<key> | --file <path>)
          [--endpoint <url>] [--region <name>] [--force]
          [--accept-master-key-mismatch]
                                        replace the database with a backup, then migrate;
                                        run it before serve; refuses a database with
                                        tables unless --force (docs/backup-and-restore.md)
  version                               print the version
`

// dbWait is how long a command waits for the database to answer at start.
const dbWait = 30 * time.Second

// Run runs the command in args and returns the exit code: 0 for success, 1 for a failure and
// 2 for a usage error; audit verify answers 1 for a broken chain and 2 for any error (plan R45).
// Settings are read with getenv.
func Run(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(stderr, nil))
	switch cmd, rest := args[0], args[1:]; {
	case cmd == "version" && len(rest) == 0:
		fmt.Fprintf(stdout, "minzo-server %s\n", version.Version)
		return 0
	case cmd == "serve" && len(rest) == 0:
		return exit(log, serve(ctx, getenv, log, nil))
	case cmd == "migrate" && len(rest) == 0:
		return exit(log, migrate(ctx, getenv, stdout))
	case cmd == "bootstrap-admin":
		return bootstrapAdmin(ctx, rest, getenv, stdout, stderr, log)
	case cmd == "setup-token":
		return setupToken(ctx, rest, getenv, stdout, stderr, log)
	case cmd == "seed-demo":
		return seedDemo(ctx, rest, getenv, stdout, stderr, log)
	case cmd == "audit" && len(rest) > 0 && rest[0] == "verify":
		return auditVerify(ctx, rest[1:], getenv, stdout, stderr, log)
	case cmd == "backup" && len(rest) > 0 && rest[0] == "keygen":
		return backupKeygen(rest[1:], stdout, stderr)
	case cmd == "restore":
		return restore(ctx, rest, getenv, stdout, stderr, log)
	case cmd == "task" && len(rest) == 2 && rest[0] == "import":
		return exit(log, taskImport(ctx, getenv, rest[1], stdout))
	}
	fmt.Fprint(stderr, usage)
	return 2
}

func exit(log *slog.Logger, err error) int {
	if err != nil {
		log.Error(err.Error())
		return 1
	}
	return 0
}

// open connects to the database and applies pending migrations.
func open(ctx context.Context, cfg config.Config) (*pgxpool.Pool, []string, error) {
	pool, err := store.Open(ctx, cfg.DatabaseURL, dbWait)
	if err != nil {
		return nil, nil, err
	}
	applied, err := store.Migrate(ctx, pool, migrations.FS)
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	return pool, applied, nil
}

// auditVerify runs minzo-server audit verify (plan R45, R46): it prints the head of a verified chain
// or its first break, and the unsealed rows, and stores the result as POST /api/audit/verify does.
func auditVerify(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer, log *slog.Logger) int {
	fs := flag.NewFlagSet("audit verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	anchorFlag := fs.String("anchor", "", "<seq>:<hash> from an audit head log line or an earlier verify")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var anchor *auditchain.Anchor
	if *anchorFlag != "" {
		a, err := auditchain.ParseAnchor(*anchorFlag)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		anchor = &a
	}
	fail := func(err error) int { log.Error(err.Error()); return 2 }
	cfg, err := config.Load(getenv)
	if err != nil {
		return fail(err)
	}
	pool, _, err := open(ctx, cfg)
	if err != nil {
		return fail(err)
	}
	defer pool.Close()
	r, err := auditchain.Verify(ctx, pool, anchor)
	if err != nil {
		return fail(err)
	}
	code := 0
	switch {
	case !r.OK():
		fmt.Fprintf(stdout, "broken: %s at sequence %d", r.BreakKind, r.BreakSeq)
		if r.BreakRowID != 0 {
			fmt.Fprintf(stdout, " (row %d)", r.BreakRowID)
		}
		fmt.Fprintf(stdout, ", %d rows verified before it\n", r.Count)
		code = 1
	case r.Head.Seq == 0:
		fmt.Fprintln(stdout, "verified: 0 rows")
	default:
		fmt.Fprintf(stdout, "verified: %d rows, head %d:%x at %s\n", r.Count, r.Head.Seq, r.Head.Hash, r.Head.At.UTC().Format(time.RFC3339Nano))
	}
	fmt.Fprintf(stdout, "unsealed: %d rows", r.Unsealed)
	if r.OldestUnsealed != nil {
		fmt.Fprintf(stdout, ", oldest %s ago", time.Since(*r.OldestUnsealed).Round(time.Second))
	}
	fmt.Fprintln(stdout)
	return code
}

// taskImport runs minzo-server task import: it imports the bundle folder or zip at path as
// POST /api/tasks/import does, with a CLI audit row (ADR 0029).
func taskImport(ctx context.Context, getenv func(string) string, path string, stdout io.Writer) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	if cfg.S3Bucket == "" {
		return errors.New("MZ_S3_BUCKET is required: bundles are kept in the object store")
	}
	data, err := plugins.Read(path)
	if err != nil {
		return err
	}
	cat, err := tasks.Load()
	if err != nil {
		return err
	}
	objs := objectStore
	if objs == nil {
		if objs, err = objects.NewS3(ctx, objects.S3Options{Endpoint: cfg.S3Endpoint, PublicEndpoint: cfg.S3PublicEndpoint,
			Bucket: cfg.S3Bucket, Region: cfg.S3Region}); err != nil {
			return err
		}
	}
	pool, _, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	p, err := plugins.Import(ctx, pool, objs, cat, data, 0)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "imported %s %s (%s@%d)\n", p.Name, p.Version, p.Name, p.Task("").Major)
	return nil
}

func migrate(ctx context.Context, getenv func(string) string, stdout io.Writer) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	pool, applied, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	pool.Close()
	if len(applied) == 0 {
		fmt.Fprintln(stdout, "no pending migrations")
	}
	for _, name := range applied {
		fmt.Fprintln(stdout, "applied", name)
	}
	return nil
}
