// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// NpmCli@1 and NpmFeedAuth@1 (docs/tasks/NpmCli.md and NpmFeedAuth.md, ADR 0028). Feed
// credentials go into a user config file of the agent's own in Agent.TempDirectory, which npm
// reads through NPM_CONFIG_USERCONFIG; the project's .npmrc is never written.
func init() {
	taskRunners["NpmCli@1"] = runNpmCli
	taskRunners["NpmFeedAuth@1"] = runNpmFeedAuth
}

// runNpmCli runs npm <command> in workingDir with a temporary user config that holds the
// credentials of the command's feeds, and deletes it when npm ends.
func runNpmCli(_ context.Context, s *stepRun) (string, error) {
	cmd := pick(inputOr(s, "command", "install"), "ci", "install", "publish", "custom")
	argv := []string{cmd}
	if cmd == "custom" {
		var err error
		if argv, err = splitArgs(s.inputs["customCommand"]); err != nil {
			return "", err
		} else if len(argv) == 0 {
			return "", errors.New("the input customCommand is required when command = custom")
		}
	} else if boolInput(s, "verbose", false) {
		argv = append(argv, "--verbose")
	}
	// registry is the one registry a feed chosen here makes the command use, "" for the project's.
	var feeds []*protocol.Connection
	registry := ""
	one := func(input string) error {
		c, err := s.connection(input, "package-feed")
		if err == nil && c == nil {
			err = fmt.Errorf("the input %s is required", input)
		}
		if err == nil {
			feeds, registry = []*protocol.Connection{c}, c.URL
		}
		return err
	}
	var err error
	switch {
	case cmd == "publish" && strings.EqualFold(inputOr(s, "publishRegistry", "useExternalRegistry"), "useFeed"):
		err = one("publishFeed")
	case cmd == "publish":
		err = one("publishEndpoint")
	case strings.EqualFold(inputOr(s, "customRegistry", "useNpmrc"), "useFeed"):
		err = one("customFeed")
	default:
		feeds, err = s.connections("customEndpoint", "package-feed")
	}
	if err != nil {
		return "", err
	}
	npm, err := stepLookPath(s, "npm")
	if err != nil {
		return "", fmt.Errorf("%w: run InstallNode@1 first", err)
	}
	var auth []string
	for _, c := range feeds {
		lines, err := npmAuth(c, c.URL)
		if err != nil {
			return "", err
		}
		auth = append(auth, lines...)
	}
	file, err := writeUserNpmrc(s, auth)
	if err != nil {
		return "", err
	}
	defer os.Remove(file)
	env := append(slices.Clip(s.env), "NPM_CONFIG_USERCONFIG="+file)
	if registry != "" {
		// The environment outranks the project .npmrc, a user config does not.
		env = append(env, "NPM_CONFIG_REGISTRY="+registry)
	}
	dir := s.workDir
	if d := s.inputs["workingDir"]; d != "" {
		dir = s.underWorkDir(d)
	}
	return runCLI(s, append([]string{npm}, argv...), dir, env)
}

// runNpmFeedAuth writes the credentials of its feeds into a new user config for the later steps
// of the job. workingFile only has to exist: npm sends an entry to a registry whose URL it
// matches, wherever that registry is named.
func runNpmFeedAuth(_ context.Context, s *stepRun) (string, error) {
	file, err := inputPath(s, "workingFile")
	if err != nil {
		return "", err
	}
	npmrc, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("read workingFile: %w", err)
	}
	one, err := s.connection("feedConnection", "package-feed")
	if err != nil {
		return "", err
	}
	var auth []string
	switch feedURL := s.inputs["feedUrl"]; {
	case one != nil || feedURL != "":
		if one == nil || feedURL == "" {
			return "", errors.New("the inputs feedConnection and feedUrl are set together")
		}
		if s.inputs["customEndpoint"] != "" {
			return "", errors.New("the input feedConnection cannot be combined with customEndpoint")
		}
		if auth, err = npmAuth(one, feedURL); err != nil {
			return "", err
		}
	default:
		feeds, err := s.connections("customEndpoint", "package-feed")
		if err != nil {
			return "", err
		}
		registries := npmrcRegistries(string(npmrc))
		for i, c := range feeds {
			lines, err := npmAuth(c, c.URL)
			if err != nil {
				return "", err
			}
			if key, _ := nerfDart(c.URL); !slices.Contains(registries, key) {
				s.warn(fmt.Sprintf("connection '%s' is not a registry of %s, so npm uses its credentials only where another file names %s",
					connectionNames(s.inputs["customEndpoint"])[i], file, c.URL))
			}
			auth = append(auth, lines...)
		}
	}
	if len(auth) == 0 {
		s.warn("no feed connection was given, so no credentials were written")
		return protocol.Succeeded, nil
	}
	f, err := writeUserNpmrc(s, auth)
	if err != nil {
		return "", err
	}
	s.setVariable("NPM_CONFIG_USERCONFIG", f)
	s.log("Wrote the feed credentials to " + f + " for the later steps of the job; the agent deletes it when the job ends")
	return protocol.Succeeded, nil
}

// writeUserNpmrc writes the user config npm had, from NPM_CONFIG_USERCONFIG or ~/.npmrc, plus
// lines to a new file in Agent.TempDirectory. A user config of an earlier NpmFeedAuth@1 step is
// read the same way, so its entries carry on.
func writeUserNpmrc(s *stepRun, lines []string) (string, error) {
	prev := envValue(s.env, "NPM_CONFIG_USERCONFIG")
	if prev == "" {
		if home, err := os.UserHomeDir(); err == nil {
			prev = filepath.Join(home, ".npmrc")
		}
	}
	var text string
	if b, err := os.ReadFile(prev); err == nil {
		text = strings.TrimRight(string(b), "\r\n") + "\n"
	}
	f, err := writeTemp(s.temp, "npmrc-*", []byte(text+strings.Join(lines, "\n")+"\n"))
	if err != nil {
		return "", fmt.Errorf("write the npm user config: %w", err)
	}
	return f, nil
}

// npmAuth is the config lines that give registry the credentials of c: its token, or its user
// name and base64 password.
func npmAuth(c *protocol.Connection, registry string) ([]string, error) {
	key, err := nerfDart(registry)
	if err != nil {
		return nil, err
	}
	if c.Auth.Token != "" {
		return []string{key + ":_authToken=" + c.Auth.Token}, nil
	}
	return []string{key + ":username=" + c.Auth.Username,
		key + ":_password=" + base64.StdEncoding.EncodeToString([]byte(c.Auth.Password))}, nil
}

// nerfDart is the key npm files a registry's credentials under: //host/path/, without scheme.
func nerfDart(registry string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(registry))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("'%s' is not a registry URL", registry)
	}
	return "//" + u.Host + strings.TrimSuffix(u.Path, "/") + "/", nil
}

// npmrcRegistries is the registries an .npmrc names, registry= and @scope:registry=, as nerf darts.
func npmrcRegistries(text string) []string {
	var out []string
	for line := range strings.Lines(text) {
		k, v, ok := strings.Cut(line, "=")
		if k = strings.TrimSpace(k); ok && (k == "registry" || strings.HasSuffix(k, ":registry")) {
			if key, err := nerfDart(v); err == nil {
				out = append(out, key)
			}
		}
	}
	return out
}
