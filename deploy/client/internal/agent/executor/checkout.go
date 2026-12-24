// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"minzo.dev/minzo/internal/protocol"
)

func init() { taskRunners[stepCheckout] = checkout }

// gitPath is the git checkout runs.
var gitPath = "git"

// checkoutCAFile, when set, is the CA file git trusts for the proxy; tests point it at their git
// server's certificate.
var checkoutCAFile string

// checkout fetches the pinned commit of the step's repository through the git proxy with the job
// token and checks it out (R13-R17, KTD13).
func checkout(ctx context.Context, s *stepRun) (string, error) {
	i := slices.IndexFunc(s.repositories, func(r repository) bool { return r.Alias == s.step.Alias })
	if i < 0 {
		return "", fmt.Errorf("repository %s is not available to this run", s.step.Alias)
	}
	repo := s.repositories[i]
	dir, err := checkoutDir(s.j.msg.Steps, s.step, s.workspace)
	if err != nil {
		return "", err
	}
	depth := 1
	if v := option(s.step, "fetchDepth"); v != "" {
		if depth, err = strconv.Atoi(v); err != nil || depth < 0 {
			return "", fmt.Errorf("fetchDepth must be 0 or a positive whole number, not %q", v)
		}
	}
	// The server keeps these as text; a typo must not read as false.
	for _, k := range []string{"clean", "persistCredentials", "workspaceRepo"} {
		if v := option(s.step, k); v != "" && !strings.EqualFold(v, "true") && !strings.EqualFold(v, "false") {
			return "", fmt.Errorf("%s must be true or false, not %q", k, v)
		}
	}
	clean := strings.EqualFold(option(s.step, "clean"), "true")
	dirs := strings.Fields(option(s.step, "sparseCheckoutDirectories"))
	var patterns []string
	for _, l := range strings.Split(option(s.step, "sparseCheckoutPatterns"), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			patterns = append(patterns, l)
		}
	}
	hooks, err := os.MkdirTemp(s.temp, "hooks")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(hooks)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	g := &gitRun{ctx: ctx, s: s, dir: dir, hooks: hooks}

	if err := g.checkVersion(len(dirs)+len(patterns) > 0); err != nil {
		return "", err
	}
	s.log(fmt.Sprintf("Checking out %s at %s", repo.Alias, repo.SHA))
	s.stat("Destination", dir)
	if repo.Ref != "" {
		s.stat("Ref", repo.Ref)
	}
	if depth == 0 {
		s.stat("Fetch depth", "full history")
	} else {
		s.stat("Fetch depth", strconv.Itoa(depth))
	}
	gitDir := filepath.Join(dir, ".git")
	_, err = os.Stat(gitDir)
	existed := err == nil
	if existed {
		locks, _ := filepath.Glob(filepath.Join(gitDir, "*.lock"))
		for _, l := range locks {
			if err := os.Remove(l); err != nil {
				return "", err
			}
		}
	} else {
		if clean {
			if err := emptyDir(dir); err != nil {
				return "", err
			}
		}
		if err := g.must("init", "--quiet"); err != nil {
			return "", err
		}
	}
	if clean && existed {
		// A killed first checkout leaves no HEAD, which reset cannot go back to.
		if _, code, err := g.run(true, "", "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
			return "", err
		} else if code == 0 {
			if err := g.must("reset", "--hard", "--quiet"); err != nil {
				return "", err
			}
		}
		if err := g.must("clean", "-ffdx", "--quiet"); err != nil {
			return "", err
		}
	}
	// An earlier persistCredentials run left its expired header, scoped to its proxy URL or, before
	// that, to every URL; git would send both (exit 1: none).
	keys, code, err := g.run(true, "", "config", "--name-only", "--get-regexp", `^http\.(.+\.)?extraheader$`)
	if err != nil {
		return "", err
	} else if code != 0 && code != 1 {
		return "", fmt.Errorf("git config failed with exit code %d", code)
	}
	for _, key := range strings.Fields(keys) {
		if _, code, err := g.run(false, "", "config", "--unset-all", key); err != nil {
			return "", err
		} else if code != 0 && code != 5 {
			return "", fmt.Errorf("git config failed with exit code %d", code)
		}
	}
	fetch := []string{"fetch", "--no-tags", "--no-recurse-submodules"}
	if depth > 0 {
		fetch = append(fetch, "--depth="+strconv.Itoa(depth))
	} else if _, err := os.Stat(filepath.Join(gitDir, "shallow")); err == nil {
		fetch = append(fetch, "--depth=99999999") // the proxy refuses --unshallow's deepen 2147483647
	}
	header := "AUTHORIZATION: bearer " + s.jobToken
	if err := g.mustWith(header, append(fetch, repo.URL, repo.SHA)...); err != nil {
		return "", err
	}
	switch {
	case len(patterns) > 0:
		err = g.must(append([]string{"sparse-checkout", "set", "--no-cone", "--"}, patterns...)...)
	case len(dirs) > 0:
		err = g.must(append([]string{"sparse-checkout", "set", "--cone", "--"}, dirs...)...)
	default:
		var out string
		if out, _, err = g.run(true, "", "config", "--get", "core.sparseCheckout"); err == nil && strings.TrimSpace(out) == "true" {
			err = g.must("sparse-checkout", "disable")
		}
	}
	if err != nil {
		return "", err
	}
	if err := g.must("checkout", "--force", "--detach", repo.SHA); err != nil {
		return "", err
	}
	if out, code, err := g.run(true, "", "log", "-1", "--format=%h %s"); err == nil && code == 0 {
		s.log("HEAD is now at " + strings.TrimSpace(out))
	}
	if strings.EqualFold(option(s.step, "persistCredentials"), "true") {
		if err := persistHeader(filepath.Join(gitDir, "config"), repo.URL, header); err != nil {
			return "", err
		}
	}
	if strings.EqualFold(option(s.step, "workspaceRepo"), "true") {
		s.setVariable("System.DefaultWorkingDirectory", dir)
	}
	return protocol.Succeeded, nil
}

// option returns checkout option name of step s, which the server sends as a string.
func option(s *messageStep, name string) string {
	v, _ := s.Options[name].(string)
	return v
}

// checkoutDir returns the folder step checks out into: s/ when the job's steps check out one
// repository, s/<alias> when they check out several, or path under workspace (R16).
func checkoutDir(steps []*messageStep, step *messageStep, workspace string) (string, error) {
	aliases := map[string]bool{}
	for _, o := range steps {
		if o.Kind == stepCheckout {
			aliases[o.Alias] = true
		}
	}
	several := len(aliases) > 1
	dir, err := checkoutPath(step, workspace, several)
	if err != nil {
		return "", err
	}
	for _, o := range steps {
		if o.Kind != stepCheckout || o.Alias == step.Alias {
			continue
		}
		if od, err := checkoutPath(o, workspace, several); err == nil && (within(dir, od) || within(od, dir)) {
			return "", fmt.Errorf("the checkout folder %s overlaps the checkout of %s", dir, o.Alias)
		}
	}
	return dir, nil
}

func checkoutPath(s *messageStep, workspace string, several bool) (string, error) {
	p := option(s, "path")
	switch {
	case p == "" && several:
		return filepath.Join(workspace, "s", s.Alias), nil
	case p == "":
		return filepath.Join(workspace, "s"), nil
	case filepath.IsAbs(p) || filepath.VolumeName(p) != "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`):
		return "", fmt.Errorf("the checkout path %s must be relative to Pipeline.Workspace", p)
	}
	rel := filepath.Clean(filepath.FromSlash(p))
	first, _, _ := strings.Cut(rel, string(filepath.Separator))
	switch {
	case rel == "." || first == "..":
		return "", fmt.Errorf("the checkout path %s must name a folder inside Pipeline.Workspace", p)
	case strings.EqualFold(first, "a") || strings.EqualFold(first, "b") || strings.EqualFold(first, "TestResults"):
		return "", fmt.Errorf("the checkout path %s is inside a folder the agent manages", p)
	}
	return filepath.Join(workspace, rel), nil
}

// within reports whether dir is parent or inside it.
func within(dir, parent string) bool {
	rel, err := filepath.Rel(parent, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// persistHeader appends header to the repository's config as http.<url>.extraheader, so later
// steps' git commands send it to the proxy URL url and to no other host (persistCredentials).
// Written by hand: git config would take the token as an argument.
func persistHeader(config, url, header string) error {
	if strings.ContainsAny(url, "\n\x00") {
		return fmt.Errorf("the repository URL %q cannot be written to the git config", url)
	}
	f, err := os.OpenFile(config, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	_, err = fmt.Fprintf(f, "[http \"%s\"]\n\textraheader = \"%s\"\n", esc.Replace(url), esc.Replace(header))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// gitRun runs checkout's git commands in dir.
type gitRun struct {
	ctx   context.Context
	s     *stepRun
	dir   string
	hooks string // an empty folder for core.hooksPath
}

// checkVersion fails when git is too old for GIT_CONFIG_COUNT (2.31) or, for a sparse checkout,
// for sparse-checkout set --cone and --no-cone (2.35) (KTD13).
func (g *gitRun) checkVersion(sparse bool) error {
	out, code, err := g.run(true, "", "version")
	if err != nil {
		return err
	}
	f := strings.Fields(out) // git version 2.43.0, or 2.45.1.windows.1
	var v []string
	if len(f) >= 3 {
		v = strings.SplitN(f[2], ".", 3)
	}
	if code != 0 || len(v) < 2 {
		return fmt.Errorf("the git version could not be read: %q", strings.TrimSpace(out))
	}
	major, _ := strconv.Atoi(v[0])
	minor, _ := strconv.Atoi(v[1])
	need, what := 31, "checkout"
	if sparse {
		need, what = 35, "a sparse checkout"
	}
	if major < 2 || major == 2 && minor < need {
		return fmt.Errorf("%s needs git 2.%d or later; this agent has git %s", what, need, f[2])
	}
	return nil
}

func (g *gitRun) must(args ...string) error { return g.mustWith("", args...) }

// mustWith runs git with args, sending header to the proxy, and fails on a non-zero exit.
func (g *gitRun) mustWith(header string, args ...string) error {
	_, code, err := g.run(false, header, args...)
	if err == nil && code != 0 {
		err = fmt.Errorf("git %s failed with exit code %d", args[0], code)
	}
	return err
}

// run runs git with args and returns its output and exit code. Its lines go to the step's log
// unless quiet, masked and never parsed as logging commands.
func (g *gitRun) run(quiet bool, header string, args ...string) (string, int, error) {
	if err := g.ctx.Err(); err != nil {
		return "", -1, err
	}
	var mu sync.Mutex
	var out strings.Builder
	if !quiet {
		g.s.command(append([]string{"git"}, args...))
	}
	onLine := func(l string, cut bool) {
		mu.Lock()
		out.WriteString(l + "\n")
		mu.Unlock()
		if !quiet {
			g.s.logLine(l, cut)
		}
	}
	p, err := g.s.procs.start(append([]string{gitPath}, args...), g.dir, g.env(header), onLine, g.s.lineLimit)
	if err != nil {
		return "", -1, err
	}
	r := g.s.wait(p)
	mu.Lock()
	defer mu.Unlock()
	return out.String(), r.exitCode, r.err
}

// env is the agent's environment without git's own variables, plus checkout's settings. The token
// reaches git only here, never in an argument, and no pipeline variable, host configuration,
// credential helper, hook or prompt takes part (KTD13, as gitprovider's mirror env).
func (g *gitRun) env(header string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "GIT_") && !strings.HasPrefix(kv, "SSH_ASKPASS=") {
			env = append(env, kv)
		}
	}
	config := [][2]string{{"credential.helper", ""}, {"protocol.version", "2"}, {"core.hooksPath", g.hooks},
		{"core.fsmonitor", "false"}, {"advice.detachedHead", "false"}, {"init.defaultBranch", "main"}}
	if header != "" {
		config = append(config, [2]string{"http.extraheader", header})
	}
	if checkoutCAFile != "" {
		config = append(config, [2]string{"http.sslCAInfo", checkoutCAFile})
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_COUNT="+strconv.Itoa(len(config)))
	for i, kv := range config {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]))
	}
	return env
}
