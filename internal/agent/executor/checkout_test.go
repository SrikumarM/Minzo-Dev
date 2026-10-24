// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
)

const checkoutToken = "cjt_checkout_token_1"

// checkoutHost starts a git host that wants the header of token and trusts it for checkout.
func checkoutHost(t *testing.T, token string) *gittest.Server {
	t.Helper()
	srv := gittest.New(t, "bearer "+token)
	saved := checkoutCAFile
	checkoutCAFile = srv.CAFile
	t.Cleanup(func() { checkoutCAFile = saved })
	return srv
}

// appRepo creates team/app with three commits and returns their SHAs, oldest first.
func appRepo(t *testing.T, srv *gittest.Server) []string {
	t.Helper()
	r := srv.Repo(t, "team/app")
	return []string{
		r.Commit("main", "one", map[string]string{"README.md": "one\n"}),
		r.Commit("main", "two", map[string]string{"src/main.go": "package main\n", "docs/guide.md": "guide\n"}),
		r.Commit("main", "three", map[string]string{"README.md": "three\n"}),
	}
}

func repoPin(srv *gittest.Server, alias, name, sha string) repository {
	return repository{Alias: alias, URL: srv.URL + "/" + name + ".git", SHA: sha, Name: name}
}

// checkoutStep is a checkout of alias with the options kv (name, value pairs).
func checkoutStep(alias string, kv ...string) map[string]any {
	s := map[string]any{"kind": "checkout", "alias": alias, "displayName": "Checkout " + alias, "condition": "succeeded()"}
	for i := 0; i+1 < len(kv); i += 2 {
		s[kv[i]] = kv[i+1]
	}
	return s
}

// runCheckout runs a job of steps with repos and token in the work folder work.
func runCheckout(t *testing.T, work, token string, repos []repository, steps ...map[string]any) (*fakeReports, protocol.CompleteRequest) {
	t.Helper()
	return runCheckoutVars(t, work, token, repos, nil, steps...)
}

// runCheckoutVars is runCheckout with the job variables vars.
func runCheckoutVars(t *testing.T, work, token string, repos []repository, vars map[string]string, steps ...map[string]any) (*fakeReports, protocol.CompleteRequest) {
	t.Helper()
	msg := fakeMessage(steps...)
	msg["jobToken"], msg["repositories"] = token, repos
	for k, v := range vars {
		msg["variables"].(map[string]string)[k] = v
	}
	f := &fakeReports{}
	return f, runInWork(t, f, work, msg)
}

func wantSucceeded(t *testing.T, f *fakeReports, req protocol.CompleteRequest) {
	t.Helper()
	if req.Result != protocol.Succeeded {
		t.Fatalf("job %s, step issues %q, log %q", req.Result, issueTexts(f.record(1).Issues), f.stepOutput(t, 1))
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// fakeGit makes checkout run a wrapper of git that appends its arguments and environment to the
// returned file and, when version is set, answers `git version` with it.
func fakeGit(t *testing.T, version string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the git wrapper is a sh script")
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not on PATH; run the tests through scripts/dev.sh")
	}
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	script := "#!/bin/sh\n{ echo \"ARGS $*\"; env; } >> '" + calls + "'\n" +
		"if [ \"$1\" = version ] && [ -n '" + version + "' ]; then echo 'git version " + version + "'; exit 0; fi\n" +
		"exec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	saved := gitPath
	gitPath = filepath.Join(dir, "git")
	t.Cleanup(func() { gitPath = saved })
	return calls
}

func TestCheckoutSelf(t *testing.T) {
	srv := checkoutHost(t, checkoutToken)
	shas := appRepo(t, srv)
	calls := fakeGit(t, "")
	t.Setenv("GIT_CONFIG_KEY_98", "core.hooksPath")
	work := t.TempDir()
	f, req := runCheckoutVars(t, work, checkoutToken, []repository{repoPin(srv, "self", "team/app", shas[2])},
		map[string]string{"GIT_CONFIG_COUNT": "99"}, checkoutStep("self"))
	if req.Result != protocol.Succeeded {
		t.Fatalf("job %s, step issues %q", req.Result, issueTexts(f.record(1).Issues))
	}
	src := filepath.Join(work, "12", "s")
	if got := gitOut(t, src, "rev-parse", "HEAD"); got != shas[2] {
		t.Fatalf("HEAD %s, want %s", got, shas[2])
	}
	if got := gitOut(t, src, "rev-list", "--count", "HEAD"); got != "1" {
		t.Fatalf("%s commits, want 1", got)
	}
	if got := strings.Join(f.stepOutput(t, 1), "\n"); strings.Contains(got, checkoutToken) {
		t.Fatalf("the log holds the token: %s", got)
	}
	b, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(b), "\n") {
		switch {
		case strings.HasPrefix(l, "ARGS ") && strings.Contains(l, checkoutToken):
			t.Fatalf("git got the token as an argument: %s", l)
		case l == "GIT_CONFIG_COUNT=99" || strings.HasPrefix(l, "GIT_CONFIG_KEY_98="):
			t.Fatalf("checkout's git got %s", l)
		}
	}
	if cfg, _ := os.ReadFile(filepath.Join(src, ".git", "config")); strings.Contains(string(cfg), checkoutToken) {
		t.Fatalf("the token was persisted: %s", cfg)
	}
}

func TestCheckoutReuse(t *testing.T) {
	srv := checkoutHost(t, checkoutToken)
	shas := appRepo(t, srv)
	repos := []repository{repoPin(srv, "self", "team/app", shas[2])}
	work := t.TempDir()
	f, req := runCheckout(t, work, checkoutToken, repos, checkoutStep("self"))
	wantSucceeded(t, f, req)
	src := filepath.Join(work, "12", "s")
	ran := filepath.Join(t.TempDir(), "hook-ran")
	hook := "#!/bin/sh\ntouch '" + ran + "'\n"
	if err := os.WriteFile(filepath.Join(src, ".git", "hooks", "post-checkout"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{".git/index.lock", "untracked.txt"} {
		if err := os.WriteFile(filepath.Join(src, p), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	f, req = runCheckout(t, work, checkoutToken, repos, checkoutStep("self", "clean", "false", "fetchDepth", "0"))
	wantSucceeded(t, f, req)
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("the planted post-checkout hook ran")
	}
	if _, err := os.Stat(filepath.Join(src, "untracked.txt")); err != nil {
		t.Fatalf("clean: false removed an untracked file: %v", err)
	}
	if got := gitOut(t, src, "rev-list", "--count", "HEAD"); got != "3" {
		t.Fatalf("fetchDepth 0 after a shallow run gives %s commits, want 3", got)
	}

	f, req = runCheckout(t, work, checkoutToken, repos, checkoutStep("self", "clean", "true"))
	wantSucceeded(t, f, req)
	if _, err := os.Stat(filepath.Join(src, "untracked.txt")); err == nil {
		t.Fatal("clean: true kept an untracked file")
	}
}

func TestCheckoutPersistCredentials(t *testing.T) { // AE17
	// Two hosts with the same commits, each wanting its own job's token.
	first, second := checkoutHost(t, "cjt_first"), checkoutHost(t, "cjt_second")
	sha := appRepo(t, first)[2]
	appRepo(t, second)
	work := t.TempDir()
	f, req := runCheckout(t, work, "cjt_first", []repository{repoPin(first, "self", "team/app", sha)},
		checkoutStep("self", "persistCredentials", "true"))
	wantSucceeded(t, f, req)
	src := filepath.Join(work, "12", "s")
	key := "http." + first.URL + "/team/app.git.extraheader"
	if got := gitOut(t, src, "config", "--get-all", key); got != "AUTHORIZATION: bearer cjt_first" {
		t.Fatalf("persisted header %q", got)
	}
	// Later git commands send the header to the proxy URL, and to no other host.
	lsRemote := func(srv *gittest.Server) error {
		cmd := exec.Command("git", "-C", src, "-c", "http.sslCAInfo="+srv.CAFile, "ls-remote", srv.URL+"/team/app.git")
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		return cmd.Run()
	}
	if err := lsRemote(first); err != nil {
		t.Fatalf("git with the persisted header against the proxy: %v", err)
	}
	if err := lsRemote(second); err == nil {
		t.Fatal("the other host served git without its token")
	}
	for _, r := range second.Requests() {
		if strings.Contains(r.Header.Get("Authorization"), "cjt_first") {
			t.Fatalf("the job token went to another host: %s %s", r.Method, r.Path)
		}
	}
	f, req = runCheckout(t, work, "cjt_second", []repository{repoPin(second, "self", "team/app", sha)}, checkoutStep("self"))
	wantSucceeded(t, f, req)
	if cfg, _ := os.ReadFile(filepath.Join(src, ".git", "config")); strings.Contains(string(cfg), "extraheader") {
		t.Fatalf("the earlier header stayed: %s", cfg)
	}
}

func TestCheckoutGitVersion(t *testing.T) {
	srv := checkoutHost(t, checkoutToken)
	sha := appRepo(t, srv)[2]
	repos := []repository{repoPin(srv, "self", "team/app", sha)}
	for _, c := range []struct {
		version, sparse, want string
	}{
		{"2.30.9", "", "error: checkout needs git 2.31 or later; this agent has git 2.30.9"},
		{"2.34.1", "", ""},
		{"2.34.1", "src", "error: a sparse checkout needs git 2.35 or later; this agent has git 2.34.1"},
	} {
		fakeGit(t, c.version)
		step := checkoutStep("self")
		if c.sparse != "" {
			step["sparseCheckoutDirectories"] = c.sparse
		}
		f, req := runCheckout(t, t.TempDir(), checkoutToken, repos, step)
		got := issueTexts(f.record(1).Issues)
		if c.want == "" && (req.Result != protocol.Succeeded || len(got) != 0) || c.want != "" && !slices.Equal(got, []string{c.want}) {
			t.Fatalf("git %s, sparse %q: job %s, issues %q", c.version, c.sparse, req.Result, got)
		}
	}
}

func TestCheckoutSparse(t *testing.T) {
	srv := checkoutHost(t, checkoutToken)
	sha := appRepo(t, srv)[2]
	repos := []repository{repoPin(srv, "self", "team/app", sha)}
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	exists := func(p string) bool { _, err := os.Stat(filepath.Join(src, p)); return err == nil }

	f, req := runCheckout(t, work, checkoutToken, repos, checkoutStep("self", "sparseCheckoutDirectories", "src"))
	wantSucceeded(t, f, req)
	if !exists("src/main.go") || !exists("README.md") || exists("docs") {
		t.Fatal("sparseCheckoutDirectories: src did not leave only src and the root files")
	}
	f, req = runCheckout(t, work, checkoutToken, repos, checkoutStep("self", "sparseCheckoutPatterns", "/docs/\n/README.md"))
	wantSucceeded(t, f, req)
	if !exists("docs/guide.md") || !exists("README.md") || exists("src") {
		t.Fatal("sparseCheckoutPatterns did not leave only docs and README.md")
	}
	f, req = runCheckout(t, work, checkoutToken, repos, checkoutStep("self"))
	wantSucceeded(t, f, req)
	if !exists("docs/guide.md") || !exists("src/main.go") {
		t.Fatal("a checkout without sparse keys did not turn the sparse checkout off")
	}
}

func TestCheckoutSeveralRepositories(t *testing.T) {
	srv := checkoutHost(t, checkoutToken)
	app := appRepo(t, srv)[2]
	tools := srv.Repo(t, "team/tools").Commit("main", "tools", map[string]string{"tool.sh": "echo\n"})
	newFakeTask(t)
	work := t.TempDir()
	f, req := runCheckout(t, work, checkoutToken,
		[]repository{repoPin(srv, "self", "team/app", app), repoPin(srv, "tools", "team/tools", tools)},
		checkoutStep("self"), checkoutStep("tools", "workspaceRepo", "true"),
		fakeStep(map[string]string{"out": "$(System.DefaultWorkingDirectory)"}))
	if req.Result != protocol.Succeeded {
		t.Fatalf("job %s, issues %q %q", req.Result, issueTexts(f.record(1).Issues), issueTexts(f.record(2).Issues))
	}
	s := filepath.Join(work, "12", "s")
	if got := gitOut(t, filepath.Join(s, "self"), "rev-parse", "HEAD"); got != app {
		t.Fatalf("s/self at %s, want %s", got, app)
	}
	if got := gitOut(t, filepath.Join(s, "tools"), "rev-parse", "HEAD"); got != tools {
		t.Fatalf("s/tools at %s, want %s", got, tools)
	}
	if got := f.stepOutput(t, 3); !slices.Equal(got, []string{filepath.Join(s, "tools")}) {
		t.Fatalf("System.DefaultWorkingDirectory %q", got)
	}
}

func TestCheckoutRefused(t *testing.T) {
	pin := []repository{{Alias: "self", URL: "https://127.0.0.1:1/team/app.git", SHA: strings.Repeat("a", 40)}}
	for _, c := range []struct {
		step map[string]any
		want string
	}{
		{checkoutStep("other"), "error: repository other is not available to this run"},
		{checkoutStep("self", "path", "../x"), "error: the checkout path ../x must name a folder inside Pipeline.Workspace"},
		{checkoutStep("self", "path", "a"), "error: the checkout path a is inside a folder the agent manages"},
		{checkoutStep("self", "fetchDepth", "-1"), `error: fetchDepth must be 0 or a positive whole number, not "-1"`},
	} {
		f, req := runCheckout(t, t.TempDir(), checkoutToken, pin, c.step)
		if got := issueTexts(f.record(1).Issues); req.Result != protocol.Failed || !slices.Equal(got, []string{c.want}) {
			t.Fatalf("%v: job %s, issues %q", c.step, req.Result, got)
		}
	}
}

func TestCheckoutDir(t *testing.T) {
	ws := filepath.Join(string(filepath.Separator)+"w", "12")
	step := func(alias, path string) *messageStep {
		s := &messageStep{Kind: stepCheckout, Alias: alias, Options: map[string]any{}}
		if path != "" {
			s.Options["path"] = path
		}
		return s
	}
	task := &messageStep{Kind: stepTask}
	for _, c := range []struct {
		steps []*messageStep
		want  string // the folder under ws, or the error
	}{
		{[]*messageStep{step("self", ""), task, step("self", "")}, "s"},
		{[]*messageStep{step("self", ""), step("tools", "")}, filepath.Join("s", "self")},
		{[]*messageStep{step("self", "templates/x")}, filepath.Join("templates", "x")},
		{[]*messageStep{step("self", "./s/../app")}, "app"},
		{[]*messageStep{step("self", "/abs")}, "the checkout path /abs must be relative to Pipeline.Workspace"},
		{[]*messageStep{step("self", ".")}, "the checkout path . must name a folder inside Pipeline.Workspace"},
		{[]*messageStep{step("self", "x/../..")}, "the checkout path x/../.. must name a folder inside Pipeline.Workspace"},
		{[]*messageStep{step("self", "b/x")}, "the checkout path b/x is inside a folder the agent manages"},
		{[]*messageStep{step("self", "TestResults")}, "the checkout path TestResults is inside a folder the agent manages"},
		{[]*messageStep{step("self", "s/tools/x"), step("tools", "")},
			"the checkout folder " + filepath.Join(ws, "s", "tools", "x") + " overlaps the checkout of tools"},
		{[]*messageStep{step("self", "s"), step("tools", "")},
			"the checkout folder " + filepath.Join(ws, "s") + " overlaps the checkout of tools"},
	} {
		got, err := checkoutDir(c.steps, c.steps[0], ws)
		if err != nil {
			got = err.Error()
		} else {
			got, _ = filepath.Rel(ws, got)
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", option(c.steps[0], "path"), got, c.want)
		}
	}
}
