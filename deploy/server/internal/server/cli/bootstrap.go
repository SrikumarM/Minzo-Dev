// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/config"
	"minzo.dev/minzo/internal/server/store"
)

// errAdminExists refuses a bootstrap while an enabled global Admin exists.
var errAdminExists = errors.New("an enabled global Admin exists; sign in as that Admin, or run bootstrap-admin with --force to recover access")

func bootstrapAdmin(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer, log *slog.Logger) int {
	fs := flag.NewFlagSet("bootstrap-admin", flag.ContinueOnError)
	fs.SetOutput(stderr)
	username := fs.String("username", "", "name of the admin account")
	force := fs.Bool("force", false, "also when an enabled global Admin exists")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 || *username == "" {
		fmt.Fprint(stderr, usage)
		return 2
	}
	if !auth.UsernameRule.MatchString(*username) {
		fmt.Fprintln(stderr, auth.UsernameHelp)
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
	otp, err := bootstrap(ctx, pool, *username, *force)
	if err != nil {
		return exit(log, err)
	}
	// Only the password goes to stdout, so a script can capture it.
	fmt.Fprintln(stdout, otp)
	return 0
}

// bootstrap makes username an enabled global Admin with a new one-time password, which it
// returns. An existing user keeps their roles, can sign in locally again, and loses their
// sessions and API tokens.
// Unless force is set, it refuses while an enabled global Admin exists.
func bootstrap(ctx context.Context, pool *pgxpool.Pool, username string, force bool) (string, error) {
	otp := auth.OneTimePassword()
	hash, err := auth.HashPassword(ctx, otp)
	if err != nil {
		return "", err
	}
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		if err := store.XactLock(ctx, tx, store.LockBootstrap); err != nil {
			return err
		}
		n, err := store.CountEnabledGlobalAdmins(ctx, tx)
		if err != nil {
			return err
		}
		if n > 0 && !force {
			return errAdminExists
		}
		u, err := store.AnyUserByName(ctx, tx, username)
		switch {
		case errors.Is(err, store.ErrNotFound):
			u, err = store.CreateUser(ctx, tx, username, "", "", hash, true)
			if err != nil {
				return err
			}
		case err != nil:
			return err
		default:
			if err := store.SetDisabled(ctx, tx, u.ID, false); err != nil {
				return err
			}
			if err := store.SetSignIn(ctx, tx, u.ID, true, u.SSOLogin, hash); err != nil {
				return err
			}
			if err := store.SetPassword(ctx, tx, u.ID, hash, true); err != nil {
				return err
			}
		}
		roles := u.Roles
		if admin := (store.Assignment{Role: "admin"}); !slices.Contains(roles, admin) {
			roles = append(roles, admin)
		}
		if _, _, err := store.ReplaceRoles(ctx, tx, u.ID, roles); err != nil {
			return err
		}
		return store.Audit(ctx, tx, store.Event{Action: "auth.bootstrap_admin", TargetType: "user",
			TargetID: strconv.FormatInt(u.ID, 10), Data: map[string]any{"username": u.Username, "forced": force}})
	})
	return otp, err
}
