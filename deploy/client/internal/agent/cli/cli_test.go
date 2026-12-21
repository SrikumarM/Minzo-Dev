// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"minzo.dev/minzo/internal/agent"
	"minzo.dev/minzo/internal/protocol"
)

func init() { retryDelay = time.Millisecond }

func run(env map[string]string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(args, &out, &errb, func(k string) string { return env[k] })
	return code, out.String(), errb.String()
}

// fakeRegister answers POST /register with the statuses in order, then 200; got receives each
// request body.
func fakeRegister(t *testing.T, statuses ...int) (url string, calls *atomic.Int32, got *protocol.RegisterRequest) {
	t.Helper()
	calls = &atomic.Int32{}
	got = &protocol.RegisterRequest{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1))
		json.NewDecoder(r.Body).Decode(got)
		if n <= len(statuses) {
			w.WriteHeader(statuses[n-1])
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "forbidden", "message": "pool \"x\" is not allowed by this token"}})
			return
		}
		json.NewEncoder(w).Encode(protocol.RegisterResponse{AgentID: 57, Secret: "mzs_secret", HeartbeatSeconds: 10, PollWaitSeconds: 30})
	}))
	t.Cleanup(s.Close)
	return s.URL, calls, got
}

func dirs(t *testing.T) (map[string]string, []string) {
	root := t.TempDir()
	env := map[string]string{"MZ_AGENT_CONFIG_DIR": filepath.Join(root, "etc")}
	return env, []string{"--work", filepath.Join(root, "work"), "--insecure-dev", "--token", "mz_x", "--pool", "linux"}
}

func TestConfigure(t *testing.T) {
	url, calls, got := fakeRegister(t)
	env, args := dirs(t)
	code, out, errs := run(env, append([]string{"configure", "--url", url, "--name", "web-01", "--environment", "production",
		"--tags", "iis, web", "--capability", "docker=no"}, args...)...)
	if code != 0 || !strings.Contains(out, "id 57") {
		t.Fatalf("code %d, out %q, stderr %q", code, out, errs)
	}
	if calls.Load() != 1 || got.Name != "web-01" || got.Capabilities["docker"] != "no" || got.Capabilities["Agent.Name"] != "web-01" ||
		len(got.Environments) != 1 || strings.Join(got.Environments[0].Tags, ",") != "iis,web" || got.Tags != nil {
		t.Fatalf("request %+v", got)
	}
	c, cr, err := agent.Load(env["MZ_AGENT_CONFIG_DIR"])
	if err != nil || c.URL != url || c.AgentID != 57 || c.Pool != "linux" || len(cr.PrivateKey) == 0 || c.Capabilities["docker"] != "no" {
		t.Fatalf("files %+v %+v, %v", c, cr, err)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(filepath.Join(env["MZ_AGENT_CONFIG_DIR"], agent.KeyFile)); st.Mode().Perm() != 0o600 {
			t.Fatalf("agent.key mode %v", st.Mode().Perm())
		}
	}
}

// --tags needs no environment: alone, the tags go as the agent's own.
func TestConfigureTags(t *testing.T) {
	url, _, got := fakeRegister(t)
	env, args := dirs(t)
	if code, _, errs := run(env, append([]string{"configure", "--url", url, "--name", "a", "--tags", "iis, web, Web,"}, args...)...); code != 0 ||
		strings.Join(got.Tags, ",") != "iis,web" || got.Capabilities["Agent.Tags"] != "iis,web" || len(got.Environments) != 0 {
		t.Fatalf("code %d, request %+v, stderr %q", code, got, errs)
	}
	// run reports them again from agent.json: a heartbeat replaces the capabilities.
	if c, _, err := agent.Load(env["MZ_AGENT_CONFIG_DIR"]); err != nil || strings.Join(c.Tags, ",") != "iis,web" {
		t.Fatalf("saved tags %q, %v", c.Tags, err)
	}
}

func TestConfigureRefusals(t *testing.T) {
	for _, c := range []struct {
		name     string
		statuses []int
		extra    []string
		calls    int32
		stderr   string
	}{
		{"http without --insecure-dev", nil, []string{"--insecure-dev=false"}, 0, "must be https://"},
		{"forbidden", []int{403}, nil, 1, `pool "x" is not allowed`},
		{"two outages", []int{503, 503}, nil, 3, ""},
		{"five outages", []int{503, 503, 503, 503, 503}, nil, 5, "503"},
	} {
		url, calls, _ := fakeRegister(t, c.statuses...)
		env, args := dirs(t)
		code, _, errs := run(env, append(append([]string{"configure", "--url", url, "--name", "a"}, args...), c.extra...)...)
		wantCode := 1
		if c.stderr == "" {
			wantCode = 0
		}
		if code != wantCode || calls.Load() != c.calls || !strings.Contains(errs, c.stderr) {
			t.Errorf("%s: code %d, %d calls, stderr %q", c.name, code, calls.Load(), errs)
		}
		if _, err := os.Stat(filepath.Join(env["MZ_AGENT_CONFIG_DIR"], agent.KeyFile)); (err == nil) != (wantCode == 0) {
			t.Errorf("%s: agent.key present: %v", c.name, err == nil)
		}
	}
}

// TestConfigureUnwritable covers AS10: no token use is spent when the files cannot be written.
func TestConfigureUnwritable(t *testing.T) {
	url, calls, _ := fakeRegister(t)
	env, args := dirs(t)
	os.WriteFile(env["MZ_AGENT_CONFIG_DIR"], nil, 0o644) // a file where the folder should be
	if code, _, errs := run(env, append([]string{"configure", "--url", url, "--name", "a"}, args...)...); code != 1 || calls.Load() != 0 {
		t.Fatalf("code %d, %d calls, stderr %q", code, calls.Load(), errs)
	}
}

func TestConfigureHostName(t *testing.T) {
	defer func(h func() (string, error)) { hostname = h }(hostname)
	hostname = func() (string, error) { return "bad/name", nil }
	url, calls, _ := fakeRegister(t)
	env, args := dirs(t)
	code, _, errs := run(env, append([]string{"configure", "--url", url}, args...)...)
	if code != 1 || calls.Load() != 0 || !strings.Contains(errs, "pass --name") {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
}

// TestConfigureTokenSources covers F15 and F31: the token is taken from --token, then --token-file,
// then MINZO_TOKEN, and a missing or unreadable source is a usage error that spends no token use.
func TestConfigureTokenSources(t *testing.T) {
	base := func(t *testing.T) (string, *atomic.Int32, *protocol.RegisterRequest, map[string]string, string) {
		url, calls, got := fakeRegister(t)
		root := t.TempDir()
		return url, calls, got, map[string]string{"MZ_AGENT_CONFIG_DIR": filepath.Join(root, "etc")}, filepath.Join(root, "work")
	}
	common := func(url, work string, rest ...string) []string {
		return append([]string{"configure", "--url", url, "--name", "a", "--insecure-dev", "--pool", "linux", "--work", work}, rest...)
	}
	writeTok := func(t *testing.T, body string) string {
		p := filepath.Join(t.TempDir(), "tok")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("file", func(t *testing.T) {
		url, calls, got, env, work := base(t)
		if code, _, errs := run(env, common(url, work, "--token-file", writeTok(t, "  mz_fromfile\n"))...); code != 0 {
			t.Fatalf("code %d, stderr %q", code, errs)
		}
		if calls.Load() != 1 || got.Token != "mz_fromfile" {
			t.Fatalf("token %q", got.Token)
		}
	})
	t.Run("env", func(t *testing.T) {
		url, calls, got, env, work := base(t)
		env["MINZO_TOKEN"] = "mz_fromenv"
		if code, _, errs := run(env, common(url, work)...); code != 0 {
			t.Fatalf("code %d, stderr %q", code, errs)
		}
		if calls.Load() != 1 || got.Token != "mz_fromenv" {
			t.Fatalf("token %q", got.Token)
		}
	})
	t.Run("flag beats file and env", func(t *testing.T) {
		url, _, got, env, work := base(t)
		env["MINZO_TOKEN"] = "mz_fromenv"
		if code, _, errs := run(env, common(url, work, "--token", "mz_flag", "--token-file", writeTok(t, "mz_fromfile"))...); code != 0 {
			t.Fatalf("code %d, stderr %q", code, errs)
		}
		if got.Token != "mz_flag" {
			t.Fatalf("token %q", got.Token)
		}
	})
	t.Run("unreadable file", func(t *testing.T) {
		url, calls, _, env, work := base(t)
		code, _, errs := run(env, common(url, work, "--token-file", filepath.Join(t.TempDir(), "nope"))...)
		if code != 2 || calls.Load() != 0 || !strings.Contains(errs, "token-file") {
			t.Fatalf("code %d, %d calls, stderr %q", code, calls.Load(), errs)
		}
	})
	t.Run("no token", func(t *testing.T) {
		url, calls, _, env, work := base(t)
		code, _, errs := run(env, common(url, work)...)
		if code != 2 || calls.Load() != 0 || !strings.Contains(errs, "token") {
			t.Fatalf("code %d, %d calls, stderr %q", code, calls.Load(), errs)
		}
	})
}

func TestUsage(t *testing.T) {
	if code, out, _ := run(nil, "version"); code != 0 || out != "minzo-client 1.0.0\n" {
		t.Fatalf("version: %d %q", code, out)
	}
	for _, args := range [][]string{nil, {"nope"}, {"version", "x"}, {"service"}, {"service", "bogus"}, {"configure"},
		{"configure", "--capability", "nokey"}} {
		if code, _, errs := run(nil, args...); code != 2 || errs == "" {
			t.Errorf("%q: code %d, stderr %q", args, code, errs)
		}
	}
	if code, _, errs := run(map[string]string{"MZ_AGENT_CONFIG_DIR": t.TempDir()}, "run"); code != 1 || !strings.Contains(errs, "configure first") {
		t.Fatalf("run without files: %d %q", code, errs)
	}
}

// The install scripts put agent.json beside the program, so a command typed there finds its agent
// without MZ_AGENT_CONFIG_DIR.
func TestServiceNameFromProgramFolder(t *testing.T) {
	if _, out, _ := run(nil, "service", "name"); out != "minzo\n" {
		t.Fatalf("default install: %q", out)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(exe) // go test's own temporary folder
	url, _, _ := fakeRegister(t)
	_, args := dirs(t)
	if code, _, errs := run(map[string]string{"MZ_AGENT_CONFIG_DIR": dir}, append([]string{"configure", "--url", url, "--name", "web-01"}, args...)...); code != 0 {
		t.Fatalf("configure: %s", errs)
	}
	t.Cleanup(func() {
		for _, f := range []string{agent.ConfigFile, agent.KeyFile, agent.EnvFile} {
			os.Remove(filepath.Join(dir, f))
		}
	})
	if _, out, _ := run(nil, "service", "name"); out != "minzo.linux.web-01\n" {
		t.Fatalf("self-contained install: %q", out)
	}
	// the default service runs plain `run`, whose jobs may write this folder: it keeps the default
	if d, _ := runDir(nil, func(string) string { return "" }); d == dir {
		t.Fatal("run took the program's folder")
	}
	// another user of the host cannot read the key, and the name needs none
	if err := os.Remove(filepath.Join(dir, agent.KeyFile)); err != nil {
		t.Fatal(err)
	}
	if _, out, _ := run(nil, "service", "name"); out != "minzo.linux.web-01\n" {
		t.Fatalf("without the key: %q", out)
	}
}
