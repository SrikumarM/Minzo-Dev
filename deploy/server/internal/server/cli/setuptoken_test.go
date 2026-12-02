// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"crypto/subtle"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// TestSetupTokenCommand covers minzo-server setup-token on a fresh database: it mints and prints a
// token, prints the same one again from the file, replaces it with --rotate, and refuses once an
// administrator exists.
func TestSetupTokenCommand(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"MZ_DATABASE_URL": storetest.Database(t, false), "MZ_STATE_DIR": dir}
	code, out, errs := run(t, env, "setup-token")
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
	token := strings.TrimSpace(out)
	if token == "" {
		t.Fatal("no token on stdout")
	}
	file, err := os.ReadFile(filepath.Join(dir, setupTokenName))
	if err != nil || strings.TrimSpace(string(file)) != token {
		t.Fatalf("token file %q: %v", file, err)
	}
	// A second call prints the same token, so an operator who scrolled past the log line is not
	// handed a value the one in their browser no longer matches.
	if code, out, errs := run(t, env, "setup-token"); code != 0 || strings.TrimSpace(out) != token {
		t.Fatalf("second call: code %d, stdout %q, stderr %q", code, out, errs)
	}
	code, out, errs = run(t, env, "setup-token", "--rotate")
	rotated := strings.TrimSpace(out)
	if code != 0 || rotated == token || rotated == "" {
		t.Fatalf("rotate: code %d, stdout %q, stderr %q", code, out, errs)
	}
	pool := connect(t, env["MZ_DATABASE_URL"])
	live, err := store.LiveSetupToken(ctx, pool)
	if err != nil || subtle.ConstantTimeCompare(auth.Hash(rotated), live.Hash) != 1 {
		t.Fatalf("live token %+v: %v", live, err)
	}
	// Once an administrator exists the token is no use and the command says so, rather than minting
	// a credential that would claim nothing.
	if _, err := bootstrap(ctx, pool, "admin", false); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := run(t, env, "setup-token"); code != 1 || out != "" || !strings.Contains(errs, "bootstrap-admin") {
		t.Fatalf("after bootstrap: code %d, stdout %q, stderr %q", code, out, errs)
	}
	if code, _, _ := run(t, env, "setup-token", "--nope"); code != 2 {
		t.Error("an unknown flag is a usage error")
	}
}

// TestSetupTokenLostFile covers the one case the value cannot be recovered in: only the hash is
// stored, so a host without the file is told to rotate rather than left guessing.
func TestSetupTokenLostFile(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"MZ_DATABASE_URL": storetest.Database(t, false), "MZ_STATE_DIR": dir}
	if code, _, errs := run(t, env, "setup-token"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
	if err := os.Remove(filepath.Join(dir, setupTokenName)); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := run(t, env, "setup-token"); code != 1 || out != "" || !strings.Contains(errs, "--rotate") {
		t.Fatalf("lost file: code %d, stdout %q, stderr %q", code, out, errs)
	}
	if code, out, _ := run(t, env, "setup-token", "--rotate"); code != 0 || strings.TrimSpace(out) == "" {
		t.Fatalf("rotate after the loss: code %d, stdout %q", code, out)
	}
}

// TestEnsureSetupToken covers what serve does at start: mint once, reuse on the next start, log the
// value exactly once, and do nothing at all on an install that has an administrator.
func TestEnsureSetupToken(t *testing.T) {
	pool := storetest.New(t)
	dir := t.TempDir()
	var logged strings.Builder
	log := slog.New(slog.NewTextHandler(&logged, nil))
	if err := ensureSetupToken(ctx, pool, dir, log); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, setupTokenName))
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(string(b))
	if !strings.Contains(logged.String(), token) {
		t.Fatalf("the token was not logged: %q", logged.String())
	}
	live, err := store.LiveSetupToken(ctx, pool)
	if err != nil || subtle.ConstantTimeCompare(auth.Hash(token), live.Hash) != 1 {
		t.Fatalf("live token %+v: %v", live, err)
	}
	logged.Reset()
	if err := ensureSetupToken(ctx, pool, dir, log); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logged.String(), token) {
		t.Errorf("a restart logged the token again: %q", logged.String())
	}
	again, err := store.LiveSetupToken(ctx, pool)
	if err != nil || again.ID != live.ID {
		t.Fatalf("a restart replaced the token: %+v, %v", again, err)
	}

	if _, err := bootstrap(ctx, pool, "admin", false); err != nil {
		t.Fatal(err)
	}
	if err := store.ExpireSetupTokens(ctx, pool); err != nil {
		t.Fatal(err)
	}
	logged.Reset()
	if err := ensureSetupToken(ctx, pool, dir, log); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LiveSetupToken(ctx, pool); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a set-up install minted a token: %v", err)
	}
	if logged.String() != "" {
		t.Errorf("a set-up install logged %q", logged.String())
	}
}

// TestWriteSetupTokenMode covers the mode of the token file, including over a file left wider by an
// earlier version or a careless operator (A6).
func TestWriteSetupTokenMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes are not POSIX here")
	}
	path := filepath.Join(t.TempDir(), setupTokenName)
	if err := os.WriteFile(path, []byte("wide open"), 0o644); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	writeSetupToken(path, "mzt_value", log)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", info.Mode().Perm())
	}
	// A folder that is not there is not a reason to refuse to start: the log line carries the token.
	var warned strings.Builder
	writeSetupToken(filepath.Join(path, "missing", setupTokenName), "mzt_value", slog.New(slog.NewTextHandler(&warned, nil)))
	if !strings.Contains(warned.String(), "level=WARN") || strings.Contains(warned.String(), "mzt_value") {
		t.Errorf("warning %q", warned.String())
	}
}
