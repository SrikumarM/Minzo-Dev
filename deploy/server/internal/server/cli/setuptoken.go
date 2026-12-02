// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/config"
	"minzo.dev/minzo/internal/server/store"
)

// setupTokenName is the file under MZ_STATE_DIR that carries the first-run setup token, for an
// operator who cannot read the startup log line (ADR 0062).
const setupTokenName = "setup-token"

// errSetupClaimed refuses to mint a setup token for an install that already has an administrator.
var errSetupClaimed = errors.New("an enabled global Admin exists, so this install is set up; sign in, or run bootstrap-admin --force to recover access")

// mintSetupToken mints the first-run setup token and returns its value, or "" when an unexpired,
// unclaimed one exists and rotate is false. It refuses with errSetupClaimed once an enabled global
// Admin exists.
//
// Reuse, rather than a new token per start, is what makes the printed value stable: a restart loop
// or a second replica that rotated would print a different token every few seconds and the operator
// would chase it. LockBootstrap is the same lock bootstrap-admin takes, so two servers starting
// together mint one token between them.
func mintSetupToken(ctx context.Context, pool *pgxpool.Pool, rotate bool) (string, error) {
	value, hash := auth.NewToken()
	err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		if err := store.XactLock(ctx, tx, store.LockBootstrap); err != nil {
			return err
		}
		n, err := store.CountEnabledGlobalAdmins(ctx, tx)
		if err != nil {
			return err
		}
		if n > 0 {
			return errSetupClaimed
		}
		if rotate {
			if err := store.ExpireSetupTokens(ctx, tx); err != nil {
				return err
			}
		} else {
			switch _, err := store.LiveSetupToken(ctx, tx); {
			case err == nil:
				value = "" // one is live; only its hash is stored, so its value stays where it was printed
				return nil
			case !errors.Is(err, store.ErrNotFound):
				return err
			}
		}
		_, err = store.CreateSetupToken(ctx, tx, hash, time.Now().Add(auth.SetupTokenTTL))
		return err
	})
	if err != nil {
		return "", err
	}
	return value, nil
}

// ensureSetupToken gives an install with no administrator a way in through the browser: it mints or
// reuses the setup token and tells the operator where to use it. It is called once at start, and an
// install that has an administrator - every install past its first minutes - does nothing at all.
func ensureSetupToken(ctx context.Context, pool *pgxpool.Pool, stateDir string, log *slog.Logger) error {
	value, err := mintSetupToken(ctx, pool, false)
	if errors.Is(err, errSetupClaimed) {
		return nil
	}
	if err != nil {
		return err
	}
	if value == "" {
		// The value was logged on the start that minted it and is never logged twice: an extra copy
		// in the logs is an extra place it can be read from.
		log.Info("this install has no administrator yet: open /signup with the setup token, or run minzo-server setup-token --rotate for a new one")
		return nil
	}
	// Alone on the line, so it survives log shipping.
	log.Info("first-run setup token: " + value + " - open /signup to create the first administrator")
	writeSetupToken(filepath.Join(stateDir, setupTokenName), value, log)
	return nil
}

// writeSetupToken leaves the token where an operator who cannot reach the logs can read it. A host
// without the state directory is not an error: the log line above and setup-token --rotate are the
// other ways to the value, and neither is worth refusing to start the server for.
func writeSetupToken(path, value string, log *slog.Logger) {
	// os.WriteFile does not narrow the mode of a file that exists, and this one must not be readable
	// by anyone but the server user.
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warn("could not replace the setup token file", "path", path, "err", err)
		return
	}
	if err := os.WriteFile(path, []byte(value+"\n"), 0o600); err != nil {
		log.Warn("could not write the setup token file; read the token from the log line above, or run minzo-server setup-token --rotate", "path", path, "err", err)
	}
}

// setupToken runs minzo-server setup-token: it prints the current first-run setup token, or with
// --rotate expires it and prints a new one. Both refuse once an install has an administrator.
func setupToken(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer, log *slog.Logger) int {
	fs := flag.NewFlagSet("setup-token", flag.ContinueOnError)
	fs.SetOutput(stderr)
	rotate := fs.Bool("rotate", false, "expire the current token and mint a new one")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return exit(log, err)
	}
	pool, _, err := open(ctx, cfg)
	if err != nil {
		return exit(log, err)
	}
	defer pool.Close()
	path := filepath.Join(cfg.StateDir, setupTokenName)
	value, err := mintSetupToken(ctx, pool, *rotate)
	if err != nil {
		return exit(log, err)
	}
	if value == "" {
		if value, err = readSetupToken(ctx, pool, path); err != nil {
			return exit(log, err)
		}
	} else {
		writeSetupToken(path, value, log)
	}
	// Only the token goes to stdout, so a script can capture it.
	fmt.Fprintln(stdout, value)
	return 0
}

// readSetupToken returns the live token from the file the server wrote. Only the hash is in the
// database, so a host that lost the file - a container with no persistent volume, or one that never
// minted this token - cannot be told the value, and --rotate is the way on.
func readSetupToken(ctx context.Context, db store.DB, path string) (string, error) {
	live, err := store.LiveSetupToken(ctx, db)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("the current setup token is not readable on this host (%w); run minzo-server setup-token --rotate to replace it", err)
	}
	value := strings.TrimSpace(string(b))
	if subtle.ConstantTimeCompare(auth.Hash(value), live.Hash) != 1 {
		return "", fmt.Errorf("%s does not hold the current setup token; run minzo-server setup-token --rotate to replace it", path)
	}
	return value, nil
}
