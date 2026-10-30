// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"log/slog"

	"github.com/batikair/pipelines/internal/server/config"
	"github.com/batikair/pipelines/internal/server/demoseed"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/migrations"
)

// seedDemo runs Agenthall-server seed-demo (plan R25 to R28): it refuses with status 2, before writing,
// unless every guard holds, and otherwise fills the database with demo data.
func seedDemo(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer, log *slog.Logger) int {
	fs := flag.NewFlagSet("seed-demo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	long := fs.Bool("i-understand-this-is-demo-data", false, "confirm that the database is for development only")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	refuse := func(reasons []string) int {
		for _, r := range reasons {
			fmt.Fprintln(stderr, "refused:", r)
		}
		return 2
	}
	if !*long { // before any setting is read or any connection made
		return refuse(demoseed.Refusals(demoseed.Facts{}))
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return exit(log, err)
	}
	key, err := base64.StdEncoding.DecodeString(getenv("CI_MASTER_KEY"))
	if err != nil || len(key) != 32 {
		return exit(log, fmt.Errorf("CI_MASTER_KEY must be 32 random bytes in base64, such as the output of openssl rand -base64 32"))
	}
	pool, err := store.Open(ctx, cfg.DatabaseURL, dbWait)
	if err != nil {
		return exit(log, err)
	}
	defer pool.Close()
	reasons, err := demoseed.Check(ctx, pool, *long, getenv("CI_PUBLIC_URL"))
	if err != nil {
		return exit(log, fmt.Errorf("check the database: %w (run Agenthall-server migrate and bootstrap-admin first)", err))
	}
	if len(reasons) > 0 {
		return refuse(reasons)
	}
	// The seed needs the current schema; a refused run above has changed nothing.
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		return exit(log, err)
	}
	res, err := demoseed.Seed(ctx, pool, demoseed.Options{MasterKey: key, Password: getenv("CI_DEMO_PASSWORD")})
	if err != nil {
		return exit(log, err)
	}
	if res.Created == 0 {
		fmt.Fprintln(stdout, "already seeded")
		return 0
	}
	fmt.Fprintf(stdout, "seeded the demo data: %d records\n", res.Created)
	if res.Password != "" {
		fmt.Fprintf(stdout, "password of every demo user, shown once: %s\n", res.Password)
	}
	return 0
}
