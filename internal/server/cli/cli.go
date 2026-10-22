// SPDX-License-Identifier: Apache-2.0

// Package cli runs the ci-server commands: serve, migrate, bootstrap-admin and version
// (docs/configuration.md).
package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os/signal"
	"syscall"
	"time"

	"github.com/batikair/pipelines/internal/server/config"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/version"
	"github.com/batikair/pipelines/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

const usage = `usage: ci-server <command>

commands:
  serve                                 run the server; applies pending migrations first
  migrate                               apply pending database migrations
  bootstrap-admin --username <name>     create the first global Admin, or re-enable one,
                  [--force]             and print a one-time password; --force also works
                                        while an enabled Admin exists
  version                               print the version
`

// dbWait is how long a command waits for the database to answer at start.
const dbWait = 30 * time.Second

// Run runs the command in args and returns the exit code: 0 for success, 1 for a failure and
// 2 for a usage error. Settings are read with getenv.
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
		fmt.Fprintf(stdout, "ci-server %s\n", version.Version)
		return 0
	case cmd == "serve" && len(rest) == 0:
		return exit(log, serve(ctx, getenv, log, nil))
	case cmd == "migrate" && len(rest) == 0:
		return exit(log, migrate(ctx, getenv, stdout))
	case cmd == "bootstrap-admin":
		return bootstrapAdmin(ctx, rest, getenv, stdout, stderr, log)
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
