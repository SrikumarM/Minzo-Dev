// SPDX-License-Identifier: Apache-2.0

package cli

// Negative tests: what a first-time user types wrong when installing an agent. Every case must
// end with the documented exit code, a message that says what to fix, no half-written config and
// never the token in the output. Only temporary folders and fake servers are used; no service is
// installed, started or stopped.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"minzo.dev/minzo/internal/agent"
	"minzo.dev/minzo/internal/agent/service"
	"minzo.dev/minzo/internal/protocol"
)

// negToken is the good registration token; negSecret is the part that must never be printed.
const (
	negToken  = "mz_NEGsecret0123456789"
	negSecret = "NEGsecret0123456789"
)

// negServer is a fake server that answers register by token and pool the way the real one does,
// and the rest of the agent API well enough for run to go online. Unknown paths get an HTML 404.
type negServer struct {
	url     string
	calls   atomic.Int32 // register calls on the right path
	other   atomic.Int32 // calls on any other path
	refuse  atomic.Bool  // heartbeats answer 401 unauthorized, so run exits 3
	idCount atomic.Int64
}

func newNegServer(t testing.TB) *negServer {
	t.Helper()
	ns := &negServer{}
	apiErr := func(w http.ResponseWriter, status int, code, msg string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": msg}})
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case protocol.BasePath + "/register":
			ns.calls.Add(1)
			var b protocol.RegisterRequest
			if json.NewDecoder(r.Body).Decode(&b) != nil {
				apiErr(w, 400, "bad_request", "the body is not JSON")
				return
			}
			switch {
			case !strings.HasPrefix(b.Token, "mz_") || b.Token == "mz_expired":
				apiErr(w, 401, "unauthorized", "the registration token is unknown, revoked, expired or used up")
			case b.Token == "mz_scope":
				apiErr(w, 403, "forbidden", `pool "`+b.Pool+`" is not allowed by this token`)
			case b.Token == "mz_conflict":
				apiErr(w, 409, "conflict", "the environment already has a resource with this name")
			case b.Token == "mz_outage":
				apiErr(w, 503, "unavailable", "the server is starting")
			case b.Pool == "nope":
				apiErr(w, 404, "not_found", `pool "nope" does not exist`)
			default:
				json.NewEncoder(w).Encode(protocol.RegisterResponse{AgentID: 57 + ns.idCount.Add(1), PoolID: 3, HeartbeatSeconds: 10, PollWaitSeconds: 1})
			}
		case protocol.BasePath + "/token":
			ns.other.Add(1)
			json.NewEncoder(w).Encode(protocol.AgentTokenResponse{Token: "mza_access", ExpiresAt: time.Now().Add(time.Hour).Unix()})
		case protocol.BasePath + "/heartbeat":
			ns.other.Add(1)
			if ns.refuse.Load() {
				apiErr(w, 401, protocol.CodeUnauthorized, "the server refused this agent's credential")
				return
			}
			w.Write([]byte("{}"))
		case protocol.BasePath + "/jobs/next":
			ns.other.Add(1)
			select {
			case <-r.Context().Done():
			case <-time.After(200 * time.Millisecond):
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			ns.other.Add(1)
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(404)
			w.Write([]byte("<html><body>Not Found</body></html>"))
		}
	}))
	t.Cleanup(s.Close)
	ns.url = s.URL
	return ns
}

// oddServer answers every request with h, counting calls.
func oddServer(t testing.TB, h http.HandlerFunc) (string, *atomic.Int32) {
	calls := &atomic.Int32{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); h(w, r) }))
	t.Cleanup(s.Close)
	return s.URL, calls
}

// canConfigure reports whether configure can protect a folder here: on Windows it makes the
// Administrators group the owner, which needs an elevated shell.
var canConfigure = sync.OnceValue(func() error {
	d, err := os.MkdirTemp("", "mz-negcheck-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(d)
	return agent.PrepareDir(filepath.Join(d, "etc"))
})

func needConfigure(t testing.TB) {
	t.Helper()
	if err := canConfigure(); err != nil {
		t.Skipf("configure cannot write a protected folder in this shell (run elevated on Windows): %v", err)
	}
}

// negEnv is one user's machine: a config folder, a work folder and the servers.
type negEnv struct {
	root, cfg, work string
	env             map[string]string
	repl            map[string]string
}

func newNegEnv(t testing.TB, ns *negServer, extra map[string]string) *negEnv {
	root := t.TempDir()
	e := &negEnv{root: root, cfg: filepath.Join(root, "etc"), work: filepath.Join(root, "work")}
	e.env = map[string]string{"MZ_AGENT_CONFIG_DIR": e.cfg, "PATH": os.Getenv("PATH")}
	e.repl = map[string]string{"{url}": ns.url, "{tok}": negToken, "{work}": e.work, "{root}": root, "{host}": strings.TrimPrefix(ns.url, "http://")}
	for k, v := range extra {
		e.repl[k] = v
	}
	return e
}

func (e *negEnv) args(in []string) []string {
	out := make([]string, len(in))
	for i, a := range in {
		for k, v := range e.repl {
			a = strings.ReplaceAll(a, k, v)
		}
		out[i] = a
	}
	return out
}

// run runs a command against this machine only: the config folder is always its own temporary one.
func (e *negEnv) run(t testing.TB, args ...string) (int, string, string) {
	t.Helper()
	if !strings.HasPrefix(e.env["MZ_AGENT_CONFIG_DIR"], e.root) {
		t.Fatalf("config folder %q is not a test folder", e.env["MZ_AGENT_CONFIG_DIR"])
	}
	if len(args) > 0 && args[0] == "service" && len(args) == 2 && isServiceAction(args[1]) && !slices.Contains([]string{"status", "name"}, args[1]) {
		t.Fatalf("the tests never run service %s", args[1])
	}
	return run(e.env, args...)
}

// snapshot is the config folder's files and their bytes; nil when it is missing or not a folder.
func snapshot(dir string) map[string]string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	m := map[string]string{}
	for _, en := range entries {
		b, _ := os.ReadFile(filepath.Join(dir, en.Name()))
		m[en.Name()] = string(b)
	}
	return m
}

func sameSnapshot(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func putFile(t testing.TB, path, body string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// negCase is one mistake. args may hold {url}, {tok}, {work}, {root}, {host} and the odd servers'
// placeholders. calls is the register calls it may spend: -1 for any.
type negCase struct {
	name   string
	args   []string
	env    map[string]string
	setup  func(t *testing.T, e *negEnv)
	code   int
	stderr string
	calls  int32
	write  bool // reaches the point where configure needs a protected folder
	alone  bool // changes the machine beyond its config, so the random sequences leave it out
}

// good is a correct configure command line; bad cases change one thing in it.
func good(change ...string) []string {
	base := []string{"configure", "--url", "{url}", "--token", "{tok}", "--pool", "linux", "--name", "web-01", "--work", "{work}", "--insecure-dev"}
	for i := 0; i+1 < len(change); i += 2 {
		if j := slices.Index(base, change[i]); j >= 0 {
			if change[i+1] == "<drop>" {
				base = slices.Delete(base, j, j+2)
			} else {
				base[j+1] = change[i+1]
			}
		} else {
			base = append(base, change[i], change[i+1])
		}
	}
	return base
}

func without(args []string, flag string) []string {
	if j := slices.Index(args, flag); j >= 0 {
		return slices.Delete(slices.Clone(args), j, j+1)
	}
	return args
}

func negCases() []negCase {
	long := strings.Repeat("a", 65)
	return []negCase{
		// wrong commands and wrong order
		{name: "nothing typed", args: nil, code: 2, stderr: "usage:"},
		{name: "configure misspelt", args: []string{"configur", "--url", "{url}"}, code: 2, stderr: "usage:"},
		{name: "Configure capitalised", args: []string{"Configure"}, code: 2, stderr: "usage:"},
		{name: "command as a flag", args: []string{"--configure"}, code: 2, stderr: "usage:"},
		{name: "help asked the Windows way", args: []string{"/?"}, code: 2, stderr: "usage:"},
		{name: "run before configure", args: []string{"run"}, code: 1, stderr: "configure first"},
		{name: "run with a stray word", args: []string{"run", "now"}, code: 2, stderr: "usage:"},
		{name: "run --config-dir without a folder", args: []string{"run", "--config-dir"}, code: 2, stderr: "usage:"},
		{name: "service alone", args: []string{"service"}, code: 2, stderr: "usage:"},
		{name: "service install misspelt", args: []string{"service", "instal"}, code: 2, stderr: "usage:"},
		{name: "service misspelt", args: []string{"servce", "status"}, code: 2, stderr: "usage:"},
		{name: "service start with a word after it", args: []string{"service", "start", "now"}, code: 2, stderr: "usage:"},
		{name: "version with a flag", args: []string{"version", "--verbose"}, code: 2, stderr: "usage:"},

		// misspelt and missing flags
		{name: "--url misspelt", args: good("--url", "<drop>", "--urll", "{url}"), code: 2, stderr: "flag provided but not defined: -urll"},
		{name: "--URL in capitals", args: good("--url", "<drop>", "--URL", "{url}"), code: 2, stderr: "not defined: -URL"},
		{name: "--token misspelt", args: good("--token", "<drop>", "--tokne", "{tok}"), code: 2, stderr: "not defined: -tokne"},
		{name: "--pool misspelt", args: good("--pool", "<drop>", "--pol", "linux"), code: 2, stderr: "not defined: -pol"},
		{name: "three dashes", args: good("--url", "<drop>", "---url", "{url}"), code: 2, stderr: "bad flag syntax"},
		{name: "no --url", args: good("--url", "<drop>"), code: 2, stderr: "--url, a token"},
		{name: "no token anywhere", args: good("--token", "<drop>"), code: 2, stderr: "a token (--token, --token-file or MINZO_TOKEN)"},
		{name: "no --pool", args: good("--pool", "<drop>"), code: 2, stderr: "--pool are required"},
		{name: "--insecure-dev with a word", args: good("--insecure-dev=maybe", "x"), code: 2, stderr: "invalid boolean"},

		// flags with empty or missing values
		{name: "--url empty", args: good("--url", ""), code: 2, stderr: "are required"},
		{name: "--token empty", args: good("--token", ""), code: 2, stderr: "are required"},
		{name: "--pool empty", args: good("--pool", ""), code: 2, stderr: "are required"},
		{name: "--work empty", args: good("--work", ""), code: 2, stderr: "--work is empty"},
		{name: "--work only spaces", args: good("--work", "   "), code: 2, stderr: "--work is empty"},
		{name: "--pool last with no value", args: append(good("--pool", "<drop>"), "--pool"), code: 2, stderr: "flag needs an argument: -pool"},
		{name: "--url value forgotten, the token after it", args: []string{"configure", "--url", "--token", "{tok}", "--pool", "linux", "--work", "{work}"},
			code: 2, stderr: "every value needs its flag"},
		{name: "token pasted twice", args: good("--token", "{tok} {tok}"), code: 2, stderr: "quotes, spaces or line breaks"},
		{name: "token as a stray argument", args: append(good(), "{tok}"), code: 2, stderr: "unexpected argument"},

		// the server address
		{name: "http without --insecure-dev", args: without(good(), "--insecure-dev"), code: 1, stderr: "--insecure-dev allows http://"},
		{name: "url with a trailing space", args: good("--url", "{url} "), code: 1, stderr: "space before or after"},
		{name: "url with a leading space", args: good("--url", " {url}"), code: 1, stderr: "space before or after"},
		{name: "url with a user and password", args: good("--url", "http://admin:hunter2@{host}"), code: 1, stderr: "user name or password"},
		{name: "ftp url", args: good("--url", "ftp://{host}"), code: 1, stderr: "must be an https:// URL"},
		{name: "url without a scheme", args: good("--url", "ci.example.com"), code: 1, stderr: "must be an https:// URL"},
		{name: "ip:port without a scheme", args: good("--url", "10.0.0.5:8443"), code: 1, stderr: "must be an https:// URL"},
		{name: "scheme only", args: good("--url", "https://"), code: 1, stderr: "must be an https:// URL"},
		{name: "port without a host", args: good("--url", "https://:8443"), code: 1, stderr: "must be an https:// URL"},
		{name: "port too big", args: good("--url", "https://10.0.0.5:99999"), code: 1, stderr: "not a port"},
		{name: "port zero", args: good("--url", "https://10.0.0.5:0"), code: 1, stderr: "not a port"},
		{name: "port with a letter", args: good("--url", "https://10.0.0.5:84a3"), code: 1, stderr: "must be an https:// URL"},
		{name: "url with a query", args: good("--url", "{url}/?pool=linux"), code: 1, stderr: "? or #"},
		{name: "url with a fragment", args: good("--url", "{url}/#/pools"), code: 1, stderr: "? or #"},
		{name: "the token given as the url", args: good("--url", "{tok}"), code: 1, stderr: "must be an https:// URL"},
		{name: "url of a web page on the server", args: good("--url", "{url}/login"), code: 1, stderr: "check that --url is the server's address", calls: -1, write: true},

		// the token
		{name: "token in double quotes", args: good("--token", `"{tok}"`), code: 2, stderr: "quotes, spaces or line breaks"},
		{name: "token in single quotes", args: good("--token", `'{tok}'`), code: 2, stderr: "quotes, spaces or line breaks"},
		{name: "token with a space inside", args: good("--token", "mz_NEG secret0123456789"), code: 2, stderr: "quotes, spaces or line breaks"},
		{name: "token with a tab inside", args: good("--token", "mz_NEG\tsecret0123456789"), code: 2, stderr: "quotes, spaces or line breaks"},
		{name: "MINZO_TOKEN in quotes", args: good("--token", "<drop>"), env: map[string]string{"MINZO_TOKEN": `"` + negToken + `"`}, code: 2, stderr: "quotes"},
		{name: "token file of two lines", args: good("--token", "<drop>", "--token-file", "{root}/tok2"), code: 2, stderr: "line breaks",
			setup: func(t *testing.T, e *negEnv) { putFile(t, filepath.Join(e.root, "tok2"), negToken+"\nmz_other\n") }},
		{name: "token file missing", args: good("--token", "<drop>", "--token-file", "{root}/nope.txt"), code: 2, stderr: "cannot read --token-file"},
		{name: "token file empty", args: good("--token", "<drop>", "--token-file", "{root}/empty"), code: 2, stderr: "is empty",
			setup: func(t *testing.T, e *negEnv) { putFile(t, filepath.Join(e.root, "empty"), "") }},
		{name: "token file only a line break", args: good("--token", "<drop>", "--token-file", "{root}/nl"), code: 2, stderr: "is empty",
			env:   map[string]string{"MINZO_TOKEN": negToken}, // an empty file is not passed over silently
			setup: func(t *testing.T, e *negEnv) { putFile(t, filepath.Join(e.root, "nl"), "\r\n") }},
		{name: "token file is a folder", args: good("--token", "<drop>", "--token-file", "{root}"), code: 2, stderr: "cannot read --token-file"},
		{name: "token without its prefix", args: good("--token", "NEGsecret0123456789"), code: 1, stderr: "unknown, revoked, expired", calls: 1, write: true},
		{name: "expired token", args: good("--token", "mz_expired"), code: 1, stderr: "unknown, revoked, expired", calls: 1, write: true},
		{name: "token of another pool", args: good("--token", "mz_scope"), code: 1, stderr: `pool "linux" is not allowed`, calls: 1, write: true},
		{name: "name taken in the environment", args: good("--token", "mz_conflict"), code: 1, stderr: "409 conflict", calls: 1, write: true},
		{name: "pool that does not exist", args: good("--pool", "nope"), code: 1, stderr: `pool "nope" does not exist`, calls: 1, write: true},
		{name: "server keeps failing", args: good("--token", "mz_outage"), code: 1, stderr: "503", calls: 5, write: true},

		// the agent name
		{name: "name with a space", args: good("--name", "web 01"), code: 1, stderr: "--name must be 1 to 64 characters"},
		{name: "name with a slash", args: good("--name", "web/01"), code: 1, stderr: "--name must be"},
		{name: "name with a backslash", args: good("--name", `web\01`), code: 1, stderr: "--name must be"},
		{name: "name with an accent", args: good("--name", "wéb-01"), code: 1, stderr: "--name must be"},
		{name: "name with an emoji", args: good("--name", "web-🚀"), code: 1, stderr: "--name must be"},
		{name: "name of 65 characters", args: good("--name", long), code: 1, stderr: "--name must be"},
		{name: "name with a trailing space", args: good("--name", "web-01 "), code: 1, stderr: "--name must be"},

		// folders
		{name: "--work is a file", args: good("--work", "{root}/afile"), code: 1, stderr: "cannot write",
			setup: func(t *testing.T, e *negEnv) { putFile(t, filepath.Join(e.root, "afile"), "x") }},
		{name: "config folder is a file", args: good(), code: 1, stderr: "cannot write", alone: true,
			setup: func(t *testing.T, e *negEnv) { putFile(t, e.cfg, "x") }},
		{name: "--work under a file", args: good("--work", "{root}/afile/work"), code: 1, stderr: "cannot write",
			setup: func(t *testing.T, e *negEnv) { putFile(t, filepath.Join(e.root, "afile"), "x") }},
		{name: "read-only work folder", args: good("--work", "{root}/ro"), code: 1, stderr: "cannot write", alone: true, setup: readOnly("ro")},
		{name: "read-only config folder", args: good(), code: 1, stderr: "cannot write", alone: true, setup: readOnly("etc")},

		// tags, saved variables and capabilities
		{name: "--env with a value", args: good("--env", "HTTP_PROXY=http://proxy:3128"), code: 2, stderr: "want a variable name"},
		{name: "--env empty", args: good("--env", " "), code: 2, stderr: "want a variable name"},
		{name: "--env and --no-env", args: append(good("--env", "JAVA_HOME"), "--no-env"), code: 2, stderr: "--no-env cannot be combined"},
		{name: "--capability without =", args: good("--capability", "docker"), code: 2, stderr: "want key=value"},
		{name: "--capability without a key", args: good("--capability", "=yes"), code: 2, stderr: "want key=value"},
		{name: "--capability given the token", args: good("--capability", "{tok}"), code: 2, stderr: "want key=value"},

		// the server
		{name: "server is down", args: good("--url", "{down}"), code: 1, stderr: "registration failed", calls: -1, write: true},
		{name: "server too slow", args: good("--url", "{slow}"), code: 1, stderr: "deadline exceeded", calls: -1, write: true,
			setup: func(t *testing.T, e *negEnv) {
				a, d := registerAttempts, registerTimeout
				registerAttempts, registerTimeout = 2, 100*time.Millisecond
				t.Cleanup(func() { registerAttempts, registerTimeout = a, d })
			}},
		{name: "server answers HTML", args: good("--url", "{html}"), code: 1, stderr: "check that --url is the server's address", calls: -1, write: true},
		{name: "server answers an empty object", args: good("--url", "{empty}"), code: 1, stderr: "no agent id", calls: -1, write: true},
		{name: "server answers 401 without a body", args: good("--url", "{bare}"), code: 1, stderr: "server answered 401", calls: -1, write: true},
	}
}

func readOnly(sub string) func(t *testing.T, e *negEnv) {
	return func(t *testing.T, e *negEnv) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("a read-only folder needs Linux or macOS and a user that is not root")
		}
		d := filepath.Join(e.root, sub)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		os.Chmod(d, 0o555)
		t.Cleanup(func() { os.Chmod(d, 0o755) })
	}
}

// oddServers are the placeholders of servers that answer wrong: down, slow, HTML, {} and a bare 401.
func oddServers(t testing.TB) (map[string]string, map[string]*atomic.Int32) {
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	slow, sc := oddServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	html, hc := oddServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<!DOCTYPE html><html><body>Sign in</body></html>"))
	})
	empty, ec := oddServer(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("{}")) })
	bare, bc := oddServer(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) })
	return map[string]string{"{down}": down.URL, "{slow}": slow, "{html}": html, "{empty}": empty, "{bare}": bare},
		map[string]*atomic.Int32{"{slow}": sc, "{html}": hc, "{empty}": ec, "{bare}": bc}
}

// checkClean holds for every failed command: no token printed and the config folder as it was.
func checkClean(t testing.TB, what string, before map[string]string, cfg, out, errs string) {
	t.Helper()
	if strings.Contains(out+errs, negSecret) || strings.Contains(out+errs, "hunter2") {
		t.Errorf("%s: printed a credential: stdout %q stderr %q", what, out, errs)
	}
	if after := snapshot(cfg); !sameSnapshot(before, after) {
		t.Errorf("%s: the config folder changed: before %v, after %v", what, keys(before), keys(after))
	}
}

func keys(m map[string]string) []string {
	var k []string
	for n := range m {
		k = append(k, n)
	}
	slices.Sort(k)
	return k
}

func TestConfigureMistakes(t *testing.T) {
	ns := newNegServer(t)
	odd, oddCalls := oddServers(t)
	for _, c := range negCases() {
		t.Run(c.name, func(t *testing.T) {
			if c.write {
				needConfigure(t)
			}
			e := newNegEnv(t, ns, odd)
			for k, v := range c.env {
				e.env[k] = v
			}
			if c.setup != nil {
				c.setup(t, e)
			}
			before := snapshot(e.cfg)
			calls := ns.calls.Load()
			code, out, errs := e.run(t, e.args(c.args)...)
			if code != c.code || !strings.Contains(errs, c.stderr) {
				t.Errorf("code %d (want %d), stderr %q (want %q)", code, c.code, errs, c.stderr)
			}
			if c.calls >= 0 && ns.calls.Load()-calls != c.calls {
				t.Errorf("%d register calls, want %d: a mistake found on this machine must not spend a token use", ns.calls.Load()-calls, c.calls)
			}
			checkClean(t, c.name, before, e.cfg, out, errs)
		})
	}
	// A page that is not the server's API is not retried as if the server were starting.
	if n := oddCalls["{html}"].Load(); canConfigure() == nil && n != 1 {
		t.Errorf("an HTML answer was sent %d times, want 1", n)
	}
}

// TestConfigureAccepted covers what looks wrong but is documented as fine.
func TestConfigureAccepted(t *testing.T) {
	needConfigure(t)
	defer func(h func() (string, error)) { hostname = h }(hostname)
	hostname = func() (string, error) { return "host-01", nil }
	ns := newNegServer(t)
	for _, c := range []struct {
		name  string
		args  []string
		env   map[string]string
		setup func(t *testing.T, e *negEnv)
		check func(t *testing.T, c agent.Config)
	}{
		{name: "token with spaces around it", args: good("--token", "  {tok}  ")},
		{name: "token file ending in a Windows line break", args: good("--token", "<drop>", "--token-file", "{root}/tok"),
			setup: func(t *testing.T, e *negEnv) { putFile(t, filepath.Join(e.root, "tok"), negToken+"\r\n") }},
		{name: "--token and --token-file both: the flag wins", args: good("--token-file", "{root}/tok"),
			setup: func(t *testing.T, e *negEnv) { putFile(t, filepath.Join(e.root, "tok"), "mz_expired") }},
		{name: "--tags only commas: no tags", args: good("--tags", ",, ,"),
			check: func(t *testing.T, c agent.Config) {
				if len(c.Tags) != 0 {
					t.Errorf("tags %q", c.Tags)
				}
			}},
		{name: "--name empty: the host name", args: good("--name", ""),
			check: func(t *testing.T, c agent.Config) {
				if c.Name != "host-01" {
					t.Errorf("name %q", c.Name)
				}
			}},
		{name: "--environment empty: none", args: good("--environment", "")},
		{name: "url with a trailing slash", args: good("--url", "{url}/")},
		{name: "config folder missing several levels down", env: map[string]string{"MZ_AGENT_CONFIG_DIR": "{root}/a/b/c"}, args: good()},
		{name: "--capability with an empty value", args: good("--capability", "gpu=")},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newNegEnv(t, ns, nil)
			for k, v := range c.env {
				e.env[k] = e.args([]string{v})[0]
			}
			if c.setup != nil {
				c.setup(t, e)
			}
			code, out, errs := e.run(t, e.args(c.args)...)
			if code != 0 || strings.Contains(out+errs, negSecret) {
				t.Fatalf("code %d, stdout %q, stderr %q", code, out, errs)
			}
			cfg, _, err := agent.Load(e.env["MZ_AGENT_CONFIG_DIR"])
			if err != nil {
				t.Fatal(err)
			}
			if c.check != nil {
				c.check(t, cfg)
			}
		})
	}
}

// TestConfigureTwice: configuring again re-registers and keeps the install id; a failed second
// configure leaves the first one whole.
func TestConfigureTwice(t *testing.T) {
	needConfigure(t)
	ns := newNegServer(t)
	e := newNegEnv(t, ns, nil)
	if code, _, errs := e.run(t, e.args(good())...); code != 0 {
		t.Fatalf("first: %d %s", code, errs)
	}
	first, _, _ := agent.Load(e.cfg)
	if code, _, errs := e.run(t, e.args(good("--name", "web-02"))...); code != 0 {
		t.Fatalf("second: %d %s", code, errs)
	}
	second, _, _ := agent.Load(e.cfg)
	if second.Name != "web-02" || second.InstallID != first.InstallID || second.AgentID == first.AgentID {
		t.Fatalf("first %+v, second %+v", first, second)
	}
	before := snapshot(e.cfg)
	for _, bad := range [][]string{good("--token", "mz_expired"), good("--name", "web 03"), good("--url", "{url}/login"), good("--token", `"{tok}"`)} {
		code, out, errs := e.run(t, e.args(bad)...)
		if code == 0 {
			t.Fatalf("%q accepted", bad)
		}
		checkClean(t, strings.Join(bad, " "), before, e.cfg, out, errs)
	}
}

// TestServiceStartBeforeInstall: start and status of a service that was never installed fail with
// the service manager's message. The name is unique, so no real service can answer to it.
func TestServiceStartBeforeInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("never asks this Windows PC's service manager to start anything")
	}
	needConfigure(t)
	ns := newNegServer(t)
	e := newNegEnv(t, ns, nil)
	pool := fmt.Sprintf("negpool%d", time.Now().UnixNano())
	if code, _, errs := e.run(t, e.args(good("--pool", pool, "--name", "never-installed"))...); code != 0 {
		t.Fatalf("configure: %d %s", code, errs)
	}
	want := service.InstanceName(pool, "never-installed")
	if code, out, _ := e.run(t, "service", "name"); code != 0 || out != want+"\n" {
		t.Fatalf("service name %q, want %q", out, want)
	}
	code, _, errs := run(e.env, "service", "start")
	if code != 1 || !strings.Contains(errs, "service start:") {
		t.Fatalf("service start: code %d, stderr %q", code, errs)
	}
}

// runStopped runs the configured agent in dir, as `run` does, and stops it after wait.
func runStopped(dir string, wait time.Duration) (int, string) {
	var log bytes.Buffer
	sig := make(chan service.Signal, 1)
	t := time.AfterFunc(wait, func() { sig <- service.SignalStop })
	defer t.Stop()
	code := runAgent(dir, sig, slog.New(slog.NewTextHandler(&log, nil)))
	return code, log.String()
}

// TestRandomSequences runs random command sequences, as a user who tries things until they work,
// and checks after every step that nothing panics, the exit code is a documented one, the token is
// never printed, a config exists only after a configure that succeeded, and a failed configure
// leaves the config as it was. Replay a failure with CLI_DYN_SEED=<seed>.
func TestRandomSequences(t *testing.T) {
	seed := uint64(time.Now().UnixNano())
	if s := os.Getenv("CLI_DYN_SEED"); s != "" {
		var err error
		if seed, err = strconv.ParseUint(s, 10, 64); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("seed %d (replay with CLI_DYN_SEED=%d)", seed, seed)
	rng := rand.New(rand.NewPCG(seed, seed^0x5eed))
	configureOK := canConfigure() == nil
	ns := newNegServer(t)
	odd, _ := oddServers(t)
	defer func(a int, d time.Duration) { registerAttempts, registerTimeout = a, d }(registerAttempts, registerTimeout)
	registerAttempts, registerTimeout = 2, 200*time.Millisecond

	var bad []negCase
	for _, c := range negCases() {
		if len(c.args) > 0 && c.args[0] == "configure" && !c.alone && c.setup == nil && c.env == nil && !strings.Contains(c.name, "slow") {
			bad = append(bad, c)
		}
	}
	names := []string{"web-01", "build.02", "A_b-c", strings.Repeat("z", 64)}
	typos := [][]string{{"confgure"}, {"rn"}, {"service", "strat"}, {"servic", "status"}, {"-h"}, {"run", "--now"}, {"version", "1"}, {"status"}, {"install"}}

	seen := map[string]int{}
	defer func() { t.Logf("steps by kind and exit code: %v", seen) }()
	for seq := range 200 {
		e := newNegEnv(t, ns, odd)
		tokFile := putFile(t, filepath.Join(e.root, "good-token"), negToken+"\n")
		configured, lastName := false, ""
		var steps []string
		fail := func(format string, a ...any) {
			t.Helper()
			t.Fatalf("seed %d, sequence %d, steps %q: %s", seed, seq, steps, fmt.Sprintf(format, a...))
		}
		for range 3 + rng.IntN(6) {
			before := snapshot(e.cfg)
			var code int
			var out, errs, step string
			wantCodes := []int{0, 1, 2, 3, 4}
			func() {
				defer func() {
					if p := recover(); p != nil {
						fail("panic in %s: %v", step, p)
					}
				}()
				switch k := rng.IntN(10); {
				case k < 3: // configure with good flags, the token from any of its sources
					name := names[rng.IntN(len(names))]
					args := good("--name", name)
					delete(e.env, "MINZO_TOKEN")
					switch rng.IntN(3) {
					case 1:
						args = good("--name", name, "--token", "<drop>", "--token-file", tokFile)
					case 2:
						args = good("--name", name, "--token", "<drop>")
						e.env["MINZO_TOKEN"] = negToken
					}
					if rng.IntN(2) == 0 {
						args = append(args, "--tags", "iis, web", "--capability", "docker=no")
					}
					step = "good " + strings.Join(args[1:], " ")
					code, out, errs = e.run(t, e.args(args)...)
					delete(e.env, "MINZO_TOKEN")
					if configureOK {
						wantCodes = []int{0}
					}
					if code == 0 {
						configured, lastName = true, name
					}
				case k < 6: // configure with one mistake
					c := bad[rng.IntN(len(bad))]
					step = "bad: " + c.name
					code, out, errs = e.run(t, e.args(c.args)...)
					if code == 0 {
						fail("%s: accepted", step)
					}
					if after := snapshot(e.cfg); !sameSnapshot(before, after) {
						fail("%s: the config folder changed from %v to %v", step, keys(before), keys(after))
					}
				case k < 7: // run, stopped shortly after it starts; sometimes the server refuses it
					refuse := rng.IntN(4) == 0
					step = fmt.Sprintf("run (refused %v)", refuse)
					if !configured {
						code, out, errs = e.run(t, "run")
						wantCodes = []int{1}
						break
					}
					ns.refuse.Store(refuse)
					wait := time.Duration(20+rng.IntN(60)) * time.Millisecond
					if refuse { // a stop before the refusal would end it with 0
						wait = 10 * time.Second
					}
					code, errs = runStopped(e.cfg, wait)
					ns.refuse.Store(false)
					wantCodes = []int{0}
					if refuse {
						wantCodes = []int{3}
					}
				case k < 8:
					step = "service status"
					code, out, errs = e.run(t, "service", "status")
					wantCodes = []int{0, 1}
				case k < 9:
					step = "service name"
					code, out, errs = e.run(t, "service", "name")
					want := service.Name + "\n"
					if configured {
						want = service.InstanceName("linux", lastName) + "\n"
					}
					if out != want {
						fail("service name %q, want %q", out, want)
					}
					wantCodes = []int{0}
				default:
					args := typos[rng.IntN(len(typos))]
					step = "typo " + strings.Join(args, " ")
					code, out, errs = e.run(t, args...)
					wantCodes = []int{2}
				}
			}()
			steps = append(steps, fmt.Sprintf("%s => %d", step, code))
			kind := strings.Fields(step)[0]
			if kind == "service" {
				kind = step
			}
			seen[fmt.Sprintf("%s %d", strings.TrimSuffix(kind, ":"), code)]++
			if !slices.Contains(wantCodes, code) {
				fail("%s: exit %d, want one of %v; stderr %q", step, code, wantCodes, errs)
			}
			if strings.Contains(out+errs, negSecret) {
				fail("%s printed the token: %q %q", step, out, errs)
			}
			if _, _, err := agent.Load(e.cfg); (err == nil) != configured {
				fail("config loads: %v, but configured: %v", err == nil, configured)
			}
		}
	}
}

// FuzzConfigureArgs feeds configure any arguments, split at spaces. The work folder, the URL and
// the token file are always the test's own, as the last flag of a name wins; a stray argument
// before them makes the run a usage error before anything is touched.
func FuzzConfigureArgs(f *testing.F) {
	for _, s := range []string{
		"--token mz_NEGsecret0123456789 --pool linux --name web-01",
		"--token mz_NEGsecret0123456789 --pool linux --tags a,,b --capability k=v --env X",
		"--pool linux --token \"mz_NEGsecret0123456789\"",
		"--url --token mz_NEGsecret0123456789 --pool linux",
		"--capability mz_NEGsecret0123456789 --pool p --token mz_a",
		"--name  --pool  --token mz_x --no-env --env PATH",
		"--token=mz_NEGsecret0123456789 --pool=linux --insecure-dev=false",
		"-token mz_scope -pool nope --environment prod/x",
		"--tags ,,, --name a.b_c --token mz_expired --pool linux",
		"-- --token mz_x",
	} {
		f.Add(s)
	}
	ns := newNegServer(f)
	defer func(a int) { registerAttempts = a }(registerAttempts)
	registerAttempts = 2
	f.Fuzz(func(t *testing.T, s string) {
		hang := time.AfterFunc(30*time.Second, func() {
			buf := make([]byte, 1<<20)
			panic(fmt.Sprintf("configure hangs for %q\n%s", s, buf[:runtime.Stack(buf, true)]))
		})
		defer hang.Stop()
		root := t.TempDir()
		cfg := filepath.Join(root, "etc")
		args := append([]string{"configure"}, strings.Split(s, " ")...)
		args = append(args, "--work", filepath.Join(root, "work"), "--url", ns.url, "--insecure-dev", "--token-file=")
		code, _, errs := run(map[string]string{"MZ_AGENT_CONFIG_DIR": cfg, "PATH": os.Getenv("PATH")}, args...)
		if code < 0 || code > 2 {
			t.Fatalf("exit %d for %q", code, s)
		}
		// A value without the token prefix is not a token, so a stray one may be echoed.
		if m := tokenLike.FindString(errs); m != "" {
			t.Fatalf("printed %q for %q: %q", m, s, errs)
		}
		if _, _, err := agent.Load(cfg); (err == nil) != (code == 0) {
			t.Fatalf("exit %d but config loads: %v, for %q; stderr %q", code, err == nil, s, errs)
		}
		if code != 0 && len(snapshot(cfg)) != 0 {
			t.Fatalf("exit %d left files %v for %q", code, keys(snapshot(cfg)), s)
		}
	})
}
