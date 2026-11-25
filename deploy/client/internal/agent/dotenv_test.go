// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestParseDotEnv(t *testing.T) {
	text := "\xef\xbb\xbf# tools\r\nPATH=/opt/tools/bin:/usr/bin\r\n\r\nLANG=\"en_US.UTF-8\"\nNAME='it''s'\nEMPTY=\nSPACED = a b \nNOEQUALS\n1BAD=x\nMZ_AGENT_CONFIG_DIR=/x\nmz_url=https://evil\nHOME2=$HOME/x\nLANG=C\n"
	keys, env, problems := ParseDotEnv(text)
	if want := []string{"PATH", "LANG", "NAME", "EMPTY", "SPACED", "HOME2"}; !slices.Equal(keys, want) {
		t.Errorf("keys %v, want %v", keys, want)
	}
	for k, want := range map[string]string{"PATH": "/opt/tools/bin:/usr/bin", "LANG": "C", "NAME": "it''s", "EMPTY": "", "SPACED": "a b", "HOME2": "$HOME/x"} {
		if env[k] != want {
			t.Errorf("%s = %q, want %q", k, env[k], want)
		}
	}
	if len(problems) != 4 {
		t.Fatalf("problems %q, want the line with no =, the bad name and the two MZ_ lines", problems)
	}
	for _, p := range problems {
		if strings.Contains(p, "evil") || strings.Contains(p, "/x") {
			t.Errorf("a problem names a value: %q", p)
		}
	}
	if _, ok := env["MZ_AGENT_CONFIG_DIR"]; ok {
		t.Error("MZ_ setting was loaded")
	}
}

func TestCreateDotEnvIsEmptyAndNeverOverwritten(t *testing.T) {
	// An existing .env is never overwritten. Pre-create it with a plain writable file so the check
	// does not write through the private permissions CreateDotEnv now sets (F30).
	dir := t.TempDir()
	path := filepath.Join(dir, DotEnvFile)
	if err := os.WriteFile(path, []byte("LANG=C\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CreateDotEnv(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "LANG=C\n" {
		t.Errorf("an existing .env was changed to %q", b)
	}

	// A fresh config dir gets an empty, private .env, so operator secrets in it are not world-readable.
	fresh := t.TempDir()
	if err := CreateDotEnv(fresh); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(fresh, DotEnvFile))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != 0 {
		t.Fatalf("size %d; want an empty file", fi.Size())
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v; want 0600", fi.Mode().Perm())
	}
}

func TestApplyDotEnvTightensWorldReadableFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix file modes only")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, DotEnvFile)
	if err := os.WriteFile(path, []byte("LANG=C\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ApplyDotEnv(dir, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, %v; want 0600", fi.Mode().Perm(), err)
	}
}

func TestApplyDotEnvOverridesLogsNamesAndNotValues(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOTENV_TEST_A", "service")
	t.Setenv("DOTENV_TEST_PATH", "service")
	os.WriteFile(filepath.Join(dir, DotEnvFile), []byte("DOTENV_TEST_A=\"from-dotenv\"\nDOTENV_TEST_B=secret-value\nMZ_URL=https://other\n"), 0o644)
	var logs bytes.Buffer
	if err := ApplyDotEnv(dir, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("DOTENV_TEST_A") != "from-dotenv" || os.Getenv("DOTENV_TEST_B") != "secret-value" {
		t.Errorf("environment A=%q B=%q", os.Getenv("DOTENV_TEST_A"), os.Getenv("DOTENV_TEST_B"))
	}
	if os.Getenv("MZ_URL") != "" {
		t.Error("MZ_URL was set")
	}
	out := logs.String()
	if !strings.Contains(out, "DOTENV_TEST_A,DOTENV_TEST_B") || strings.Contains(out, "secret-value") || strings.Contains(out, "from-dotenv") {
		t.Errorf("log %s", out)
	}
	os.Unsetenv("DOTENV_TEST_B")
	// a missing file is fine
	if err := ApplyDotEnv(t.TempDir(), slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Error(err)
	}
}
