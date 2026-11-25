// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// DotEnvFile is the file next to agent.json that the operator edits to give every job an environment
// variable, such as a PATH with custom tool folders or a LANG. env.json is different: configure writes
// it once, as a snapshot of the PATH and the variables the operator named with --env.
const DotEnvFile = ".env"

var envKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// CreateDotEnv creates an empty .env in dir for the operator to fill. An existing one is never
// touched, and nothing is ever written into it.
func CreateDotEnv(dir string) error {
	path := filepath.Join(dir, DotEnvFile)
	// Private like env.json: an operator may put job credentials here, and a 0644 file let any local
	// user on a shared host read them (F30).
	f, err := createPrivate(path)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return giveToServiceUser(path)
}

// ParseDotEnv reads KEY=VALUE lines. Blank lines and lines that start with # are skipped, one pair of
// surrounding quotes is stripped from a value, and nothing is expanded. A line it refuses is named in
// problems by its number and key, never by its value. A key that starts with MZ_ is refused: those
// are the agent's own settings, such as its server and its credentials.
func ParseDotEnv(text string) (keys []string, env map[string]string, problems []string) {
	env = map[string]string{}
	for i, line := range strings.Split(strings.TrimPrefix(text, "\xef\xbb\xbf"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		k = strings.TrimSpace(k)
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("line %d has no =", i+1))
			continue
		case !envKey.MatchString(k):
			problems = append(problems, fmt.Sprintf("line %d: %q is not a variable name", i+1, k))
			continue
		case strings.HasPrefix(strings.ToUpper(k), "MZ_"):
			problems = append(problems, fmt.Sprintf("line %d: %s is an agent setting and cannot be set here", i+1, k))
			continue
		}
		v = strings.TrimSpace(v)
		if n := len(v); n >= 2 && (v[0] == '"' || v[0] == '\'') && v[n-1] == v[0] {
			v = v[1 : n-1]
		}
		if _, dup := env[k]; !dup {
			keys = append(keys, k)
		}
		env[k] = v
	}
	return keys, env, problems
}

// ApplyDotEnv sets the variables of dir's .env in the agent's environment, over the service's own,
// which every job inherits. PATH here replaces PATH. It logs the names it loaded and each line it
// refused, never a value. A missing file is fine. The file is read at start, so a change takes effect
// when the agent restarts.
func ApplyDotEnv(dir string, log *slog.Logger) error {
	path := filepath.Join(dir, DotEnvFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// Tighten a .env an older agent created world-readable, so existing installs stop leaking the
	// operator's job credentials to other local users (F30). The service owns the file.
	if runtime.GOOS != "windows" {
		if fi, serr := os.Stat(path); serr == nil && fi.Mode().Perm()&0o077 != 0 {
			if cerr := os.Chmod(path, 0o600); cerr != nil {
				log.Warn(".env could not be made private", "err", cerr.Error())
			}
		}
	}
	keys, env, problems := ParseDotEnv(string(b))
	for _, p := range problems {
		log.Warn("ignored a line of .env", "problem", p)
	}
	for _, k := range keys {
		if err := os.Setenv(k, env[k]); err != nil {
			return err
		}
	}
	if len(keys) > 0 {
		log.Info("loaded .env", "variables", strings.Join(keys, ","))
	}
	return nil
}
