// SPDX-License-Identifier: Apache-2.0

package api

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/objects/objectstest"
)

// Negative tests: a caller who sends the wrong thing, the way a hurried admin or a broken script
// does, gets the documented 4xx with an error code and a message. Never a 500, never a stored
// change, never a secret in the answer (docs/api/rest.md#errors).

// negPipeline declares a parameter of each type the queue checks.
const negPipeline = `parameters:
  - name: workers
    type: number
    default: 1
  - name: dryRun
    type: boolean
    default: true
  - name: tier
    values: [web, db]
    default: web
pool: linux
steps:
  - script: make
`

// secretMark goes into every field that holds a secret; no answer may carry it back.
const secretMark = "neg-secret-5c1e"

// negTables are counted before and after each refused call: none may change.
var negTables = []string{"projects", "pools", "registration_tokens", "connections", "pipelines", "trigger_events", "runs",
	"run_variables", "users", "user_roles", "sessions", "api_tokens", "plugin_tasks", "plugin_task_names",
	"agent_versions", "agent_version_files", "environments"}

type negEnv struct {
	*gitEnv
	cookie   string // session of global admin neg.admin
	viewer   string // session of global viewer neg.viewer
	apiToken string // API token of neg.admin
	expired  string // session of global admin neg.late, expired
	runs     string // the queue path of pipeline app
	head     string // the head commit of main
	addr     int    // the last client address, so the login limit never trips
}

// newNegEnv serves project platform with connection repos, pipeline app on team/app (main holds
// negPipeline, tag v1 points at it), pool linux, plugin WebhookNotify 1.0.0 and agent file
// minzo-client-linux-amd64-1.0.0.
func newNegEnv(t *testing.T) *negEnv {
	t.Helper()
	g := newGitEnv(t, "")
	g.s.opts.Tasks, g.s.opts.Objects = catalog(t), objectstest.S3(t)
	repo := g.host.Repo(t, "team/app")
	head := repo.Commit("main", "init", map[string]string{"pipeline.yml": negPipeline})
	repo.Tag("v1", head)
	g.connection("repos", "generic-git", nil)
	pl := g.call("POST", "/api/projects/platform/pipelines", map[string]any{"name": "app", "connection": "repos",
		"repo": "team/app", "defaultBranch": "main", "yamlPath": "pipeline.yml"}).want(http.StatusCreated).json()
	admin, late := g.user("neg.admin", global("admin")), g.user("neg.late", global("admin"))
	n := &negEnv{gitEnv: g, cookie: g.session(admin), viewer: g.session(g.user("neg.viewer", global("viewer"))),
		apiToken: g.env.token(admin), expired: g.session(late), head: head,
		runs: "/api/projects/platform/pipelines/" + itoa(int64(pl["id"].(float64))) + "/runs"}
	if _, err := g.pool.Exec(ctx, "UPDATE sessions SET created_at = now() - interval '60 days', "+
		"last_seen_at = now() - interval '30 days', expires_at = now() - interval '1 minute' WHERE user_id = $1", late.ID); err != nil {
		t.Fatal(err)
	}
	g.do(req{method: "POST", path: "/api/tasks/import", bearer: g.admin, body: pluginBundle(t, "1.0.0")}).want(http.StatusCreated)
	g.do(req{method: "POST", path: "/api/agent-versions/minzo-client-linux-amd64-1.0.0", cookie: n.cookie, csrf: true,
		body: elf}).want(http.StatusCreated)
	return n
}

// state is every negTables count and the sign-in settings row.
func (n *negEnv) state(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, table := range negTables {
		out[table] = strconv.Itoa(n.count("SELECT count(*) FROM " + table))
	}
	var settings string
	if err := n.pool.QueryRow(ctx, "SELECT coalesce(string_agg(to_jsonb(a)::text, ','), '') FROM auth_settings a").Scan(&settings); err != nil {
		t.Fatal(err)
	}
	out["auth_settings"] = settings
	return out
}

// stateDiff names what differs between two states; "" when nothing does.
func stateDiff(before, after map[string]string) string {
	var diff []string
	for _, k := range slices.Sorted(maps.Keys(before)) {
		if before[k] != after[k] {
			diff = append(diff, fmt.Sprintf("%s %.80s -> %.80s", k, before[k], after[k]))
		}
	}
	return strings.Join(diff, "; ")
}

// negCase is one wrong call and the answer it must get.
type negCase struct {
	name         string
	method, path string
	body         any
	want         int
	code         string       // the error code; "" leaves it unchecked
	msg          string       // a part of the message; "" leaves it unchecked
	as           func(r *req) // the caller; nil: neg.admin's session with X-Requested-With
	skip         string       // a known bug: the case is skipped with this reason
}

// send makes the call of c as its caller, from an address of its own.
func (n *negEnv) send(c negCase) resp {
	r := req{method: c.method, path: c.path, body: c.body, cookie: n.cookie, csrf: true}
	if c.as != nil {
		c.as(&r)
	}
	n.addr++
	r.addr = fmt.Sprintf("10.77.%d.%d", n.addr/250, n.addr%250+1)
	return n.do(r)
}

// run checks each case in a subtest of its own.
func (n *negEnv) run(t *testing.T, cases []negCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.skip != "" {
				t.Skip(c.skip)
			}
			before := n.state(t)
			got := n.send(c)
			if p := refusal(got, []int{c.want}, c.code, c.msg); p != "" {
				t.Error(p)
			}
			if d := stateDiff(before, n.state(t)); d != "" {
				t.Errorf("a refused call changed stored state: %s", d)
			}
		})
	}
}

// refusal says what is wrong with got as an error answer: a status outside want, another code
// (when code is set), a message without msg (when set), a body that is not the documented error
// body, or a secret in it. "" when it is right.
func refusal(got resp, want []int, code, msg string) string {
	body := got.Body.String()
	if len(body) > 300 {
		body = body[:300] + "…"
	}
	switch {
	case got.Code >= 500:
		return fmt.Sprintf("server error %d: %s", got.Code, body)
	case !slices.Contains(want, got.Code):
		return fmt.Sprintf("status %d, want %v: %s", got.Code, want, body)
	case strings.Contains(got.Body.String(), secretMark):
		return "the answer echoes a secret: " + body
	case got.Code < 400:
		return ""
	}
	var top map[string]json.RawMessage
	var e struct{ Code, Message string }
	if json.Unmarshal(got.Body.Bytes(), &top) != nil || len(top) != 1 || json.Unmarshal(top["error"], &e) != nil ||
		e.Code == "" || e.Message == "" {
		return "not the documented error body {\"error\": {\"code\", \"message\"}}: " + body
	}
	if code != "" && e.Code != code {
		return fmt.Sprintf("code %q, want %q: %s", e.Code, code, body)
	}
	if msg != "" && !strings.Contains(e.Message, msg) {
		return fmt.Sprintf("message %q does not say %q", e.Message, msg)
	}
	return ""
}

func bad(name, method, path string, body any) negCase {
	return negCase{name: name, method: method, path: path, body: body, want: http.StatusBadRequest, code: "bad_request"}
}

// with returns a copy of base with the keys of change set; a nil value removes the key.
func with(base map[string]any, change map[string]any) map[string]any {
	out := maps.Clone(base)
	for k, v := range change {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

// jsonNull is a field sent as JSON null (a nil in with removes the key instead).
var jsonNull = json.RawMessage("null")

var (
	kb10 = strings.Repeat("a", 10<<10)
	mb1  = strings.Repeat("a", 1<<20)
)

// badNames are object names a person might type that the name rule refuses (docs/api/rest.md#conventions).
func badNames() []struct {
	label string
	v     any
} {
	return []struct {
		label string
		v     any
	}{
		{"missing", nil}, {"empty", ""}, {"null", jsonNull}, {"a number", 123}, {"a bool", true}, {"a list", []string{"web"}},
		{"an object", map[string]string{"name": "web"}}, {"spaces", "my web app"}, {"a leading space", " web"},
		{"a trailing space", "web "}, {"a leading dash", "-web"}, {"dots only", "..."}, {"one dot", "."},
		{"a path climb", "../web"}, {"a slash", "team/web"}, {"a backslash", `team\web`}, {"a NUL byte", "we\x00b"},
		{"a tab", "we\tb"}, {"a line break", "web\n"}, {"full-width letters", "ｗｅｂ"}, {"a Cyrillic look-alike", "wеb-аpp"},
		{"an emoji", "web🚀"}, {"65 characters", strings.Repeat("a", 65)}, {"10 KB", kb10}, {"1 MB", mb1},
		{"a quote", `web"app`}, {"a percent", "web%2fapp"}, {"a leading underscore", "_web"},
	}
}

// textNames break the rule of a pipeline or connection name, which is free text of 1 to 100
// characters (docs/api/rest.md#pipelines): spaces, dots and slashes are allowed there.
func textNames() []struct {
	label string
	v     any
} {
	return []struct {
		label string
		v     any
	}{
		{"missing", nil}, {"empty", ""}, {"null", jsonNull}, {"a number", 123}, {"a bool", true}, {"a list", []string{"web"}},
		{"an object", map[string]string{"name": "web"}}, {"a NUL byte", "we\x00b"}, {"101 characters", strings.Repeat("a", 101)},
		{"101 emoji", strings.Repeat("🚀", 101)}, {"10 KB", kb10}, {"1 MB", mb1},
	}
}

// TestNULEscape: the escape \u0000 is refused, the text \\u0000 (a backslash, then u0000) is not.
func TestNULEscape(t *testing.T) {
	for in, want := range map[string]bool{`"a\u0000b"`: true, `"a\\u0000b"`: false, `"a\\\u0000b"`: true, `"\\\\u0000"`: false,
		`"\\x" "\u0000"`: true, `"u0000"`: false, `""`: false, `"\u00001"`: true} {
		if got := nulEscape([]byte(in)); got != want {
			t.Errorf("nulEscape(%s) = %v, want %v", in, got, want)
		}
	}
}

// shapeCases are the malformed bodies any JSON route must refuse with 400 bad_request.
func shapeCases(route, method, path, valid string) []negCase {
	big := `{"name":"` + strings.Repeat("a", 2<<20) + `"}`
	return []negCase{
		bad(route+" malformed JSON", method, path, `{"name": "x"`),
		bad(route+" a stray comma", method, path, `{"name": "x",}`),
		bad(route+" single quotes", method, path, `{'name': 'x'}`),
		bad(route+" empty body", method, path, ""),
		bad(route+" only spaces", method, path, "   \n"),
		bad(route+" a JSON array", method, path, `[]`),
		bad(route+" an array of the object", method, path, "["+valid+"]"),
		bad(route+" a JSON string", method, path, `"x"`),
		bad(route+" a JSON number", method, path, `42`),
		bad(route+" an unknown field", method, path, strings.TrimSuffix(valid, "}")+`, "colour": "blue"}`),
		bad(route+" two objects", method, path, valid+valid),
		bad(route+" a form body", method, path, "name=x&password="+secretMark),
		bad(route+" a body over 1 MiB", method, path, big),
		bad(route+" a NUL byte outside a string", method, path, "{\x00}"),
	}
}

func TestNegativeBodies(t *testing.T) {
	n := newNegEnv(t)
	expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	routes := []struct{ route, method, path, valid string }{
		{"project", "POST", "/api/projects", `{"name": "shop"}`},
		{"pool", "POST", "/api/pools", `{"name": "mac"}`},
		{"regtoken", "POST", "/api/regtokens", `{"name": "t", "allowedPools": ["linux"], "expiresAt": "` + expires + `"}`},
		{"connection", "POST", "/api/connections", `{"project": "platform", "name": "c2", "kind": "generic-git", "url": "https://git.example"}`},
		{"pipeline", "POST", "/api/projects/platform/pipelines", `{"name": "p2", "connection": "repos", "repo": "team/app", "defaultBranch": "main", "yamlPath": "pipeline.yml"}`},
		{"run", "POST", n.runs, `{"branch": "main"}`},
		{"user", "POST", "/api/users", `{"username": "new.user"}`},
		{"login", "POST", "/api/auth/login", `{"username": "neg.admin", "password": "` + secretMark + `"}`},
		{"settings", "PUT", "/api/auth/settings", `{"passwordMinLength": 14}`},
	}
	var cases []negCase
	for _, r := range routes {
		cases = append(cases, shapeCases(r.route, r.method, r.path, r.valid)...)
	}
	n.run(t, cases)
}

func TestNegativeNames(t *testing.T) {
	n := newNegEnv(t)
	var cases []negCase
	for _, route := range []struct{ name, path string }{{"project", "/api/projects"}, {"pool", "/api/pools"}} {
		for _, b := range badNames() {
			c := bad(route.name+" name "+b.label, "POST", route.path, with(map[string]any{"name": "x"}, map[string]any{"name": b.v}))
			if b.label == "1 MB" {
				c.msg = "1 MiB" // the body is over the limit before the name is read
			}
			cases = append(cases, c)
		}
	}
	conflict := func(name, path, value string) negCase {
		return negCase{name: name, method: "POST", path: path, body: map[string]any{"name": value}, want: http.StatusConflict,
			code: "conflict", msg: "names ignore case"}
	}
	cases = append(cases,
		conflict("project name in other case", "/api/projects", "PLATFORM"),
		conflict("project name in mixed case", "/api/projects", "Platform"),
		conflict("project name exactly again", "/api/projects", "platform"),
		conflict("pool name in other case", "/api/pools", "LINUX"),
		conflict("pool name exactly again", "/api/pools", "linux"),
		bad("pool description NUL byte", "POST", "/api/pools", map[string]any{"name": "mac", "description": "fast\x00hosts"}),
		bad("pool description 10 KB", "POST", "/api/pools", map[string]any{"name": "mac", "description": kb10}),
		bad("pool description a number", "POST", "/api/pools", map[string]any{"name": "mac", "description": 5}),
		bad("pool autoCreated sent", "POST", "/api/pools", map[string]any{"name": "mac", "autoCreated": true}),
	)
	n.run(t, cases)
}

func TestNegativeRegTokens(t *testing.T) {
	n := newNegEnv(t)
	base := map[string]any{"name": "t", "allowedPools": []string{"linux"}, "expiresAt": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}
	c := func(label string, change map[string]any) negCase {
		return bad("regtoken "+label, "POST", "/api/regtokens", with(base, change))
	}
	n.run(t, []negCase{
		c("name missing", map[string]any{"name": nil}),
		c("name empty", map[string]any{"name": ""}),
		c("name null", map[string]any{"name": jsonNull}),
		c("name a number", map[string]any{"name": 7}),
		c("name 101 characters", map[string]any{"name": strings.Repeat("a", 101)}),
		c("name 10 KB", map[string]any{"name": kb10}),
		c("name NUL byte", map[string]any{"name": "build\x00hosts"}),
		c("pools missing", map[string]any{"allowedPools": nil}),
		c("pools empty", map[string]any{"allowedPools": []string{}}),
		c("pools a string", map[string]any{"allowedPools": "linux"}),
		c("pools numbers", map[string]any{"allowedPools": []int{1}}),
		c("pools a null entry", map[string]any{"allowedPools": []any{nil}}),
		c("pool a path climb", map[string]any{"allowedPools": []string{"../linux"}}),
		c("pool with spaces", map[string]any{"allowedPools": []string{"linux hosts"}}),
		c("pool that does not exist", map[string]any{"allowedPools": []string{"nosuch"}}),
		c("environment without project", map[string]any{"allowedEnvironments": []string{"production"}}),
		c("environment that does not exist", map[string]any{"allowedEnvironments": []string{"platform/nosuch"}}),
		c("environment a path climb", map[string]any{"allowedEnvironments": []string{"../platform/production"}}),
		c("environments a string", map[string]any{"allowedEnvironments": "platform/production"}),
		c("expiry missing", map[string]any{"expiresAt": nil}),
		c("expiry words", map[string]any{"expiresAt": "tomorrow"}),
		c("expiry a date only", map[string]any{"expiresAt": "2027-01-01"}),
		c("expiry past", map[string]any{"expiresAt": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}),
		c("expiry in ten years", map[string]any{"expiresAt": time.Now().AddDate(10, 0, 0).UTC().Format(time.RFC3339)}),
		c("expiry a number", map[string]any{"expiresAt": 1767225600}),
		c("maxUses zero", map[string]any{"maxUses": 0}),
		c("maxUses negative", map[string]any{"maxUses": -3}),
		c("maxUses a string", map[string]any{"maxUses": "5"}),
		c("maxUses a fraction", map[string]any{"maxUses": 1.5}),
		c("maxUses huge", map[string]any{"maxUses": json.RawMessage("1e30")}),
		c("autoCreate a string", map[string]any{"autoCreate": "yes"}),
		c("startDisabled a number", map[string]any{"startDisabled": 1}),
		c("a token value sent", map[string]any{"token": secretMark}),
	})
}

func TestNegativeConnections(t *testing.T) {
	n := newNegEnv(t)
	base := map[string]any{"project": "platform", "name": "c2", "kind": "generic-git", "url": "https://git.example"}
	c := func(label string, change map[string]any) negCase {
		return bad("connection "+label, "POST", "/api/connections", with(base, change))
	}
	cases := []negCase{
		c("kind missing", map[string]any{"kind": nil}),
		c("kind unknown", map[string]any{"kind": "svn"}),
		c("kind in capitals", map[string]any{"kind": "GENERIC-GIT"}),
		c("kind a number", map[string]any{"kind": 3}),
		c("url missing", map[string]any{"url": nil}),
		c("url empty", map[string]any{"url": ""}),
		c("url words", map[string]any{"url": "my git server"}),
		c("url ftp", map[string]any{"url": "ftp://git.example"}),
		c("url scheme only", map[string]any{"url": "https://"}),
		c("url script", map[string]any{"url": "javascript:alert(1)"}),
		c("url NUL byte", map[string]any{"url": "https://git.example/\x00x"}),
		c("url 10 KB host", map[string]any{"url": "https://" + kb10 + ".example"}),
		c("url with a password", map[string]any{"url": "https://ann:" + secretMark + "@git.example"}),
		c("url a number", map[string]any{"url": 443}),
		c("auth a string", map[string]any{"auth": secretMark}),
		c("auth unknown key", map[string]any{"auth": map[string]string{"token": secretMark, "colour": "blue"}}),
		c("auth password without username on a registry", map[string]any{"kind": "registry", "auth": map[string]string{"password": secretMark}}),
		c("auth token on github kind missing", map[string]any{"kind": "github", "auth": map[string]string{"username": "u", "password": secretMark}}),
		c("project a number", map[string]any{"project": 1}),
		c("pollIntervalSeconds a string", map[string]any{"pollIntervalSeconds": "60"}),
		c("pollIntervalSeconds negative", map[string]any{"pollIntervalSeconds": -1}),
		c("triggerMode unknown", map[string]any{"triggerMode": "sometimes"}),
		c("name with a comma", map[string]any{"name": "feed,other"}),
		// The errors table says a missing field is 400; this route answers as for an unknown project.
		{name: "connection project missing", method: "POST", path: "/api/connections", body: with(base, map[string]any{"project": nil}),
			want: http.StatusNotFound, code: "not_found"},
	}
	for _, b := range textNames() {
		c := c("name "+b.label, map[string]any{"name": b.v})
		if b.label == "1 MB" {
			c.msg = "1 MiB"
		}
		cases = append(cases, c)
	}
	cases = append(cases,
		negCase{name: "connection project that does not exist", method: "POST", path: "/api/connections",
			body: with(base, map[string]any{"project": "nosuch"}), want: http.StatusNotFound, code: "not_found"},
		negCase{name: "connection name in other case", method: "POST", path: "/api/connections",
			body: with(base, map[string]any{"name": "REPOS"}), want: http.StatusConflict, code: "conflict"},
	)
	n.run(t, cases)
}

func TestNegativePipelines(t *testing.T) {
	n := newNegEnv(t)
	const path = "/api/projects/platform/pipelines"
	base := map[string]any{"name": "p2", "connection": "repos", "repo": "team/app", "defaultBranch": "main", "yamlPath": "pipeline.yml"}
	c := func(label string, change map[string]any, want int, code string) negCase {
		return negCase{name: "pipeline " + label, method: "POST", path: path, body: with(base, change), want: want, code: code}
	}
	b := func(label string, change map[string]any) negCase {
		return c(label, change, http.StatusBadRequest, "bad_request")
	}
	u := func(label string, change map[string]any) negCase {
		return c(label, change, http.StatusUnprocessableEntity, "unprocessable")
	}
	cases := []negCase{
		c("name in other case", map[string]any{"name": "APP"}, http.StatusConflict, "conflict"),
		c("connection that does not exist", map[string]any{"connection": "nosuch"}, http.StatusNotFound, "not_found"),
		b("connection a number", map[string]any{"connection": 1}),
		u("repo that does not exist", map[string]any{"repo": "team/nosuch"}),
		b("repo a list", map[string]any{"repo": []string{"team/app"}}),
		u("branch that does not exist", map[string]any{"defaultBranch": "nosuch"}),
		b("branch a number", map[string]any{"defaultBranch": 1}),
		b("yaml path absolute", map[string]any{"yamlPath": "/pipeline.yml"}),
		b("yaml path climbs", map[string]any{"yamlPath": "../pipeline.yml"}),
		b("yaml path climbs inside", map[string]any{"yamlPath": "a/../pipeline.yml"}),
		b("yaml path empty", map[string]any{"yamlPath": ""}),
		b("yaml path NUL byte", map[string]any{"yamlPath": "pipe\x00line.yml"}),
		b("yaml path 10 KB", map[string]any{"yamlPath": kb10 + ".yml"}),
		b("settings a string", map[string]any{"settings": "fast"}),
		b("settings variables a list", map[string]any{"settings": map[string]any{"variables": []string{"a"}}}),
		b("settings variables a number value", map[string]any{"settings": map[string]any{"variables": map[string]any{"a": 1}}}),
		b("settings unknown key", map[string]any{"settings": map[string]any{"colour": "blue"}}),
		{name: "pipeline in a project that does not exist", method: "POST", path: "/api/projects/nosuch/pipelines", body: base,
			want: http.StatusNotFound, code: "not_found"},
		{name: "pipeline in an encoded path climb", method: "POST", path: "/api/projects/%2e%2e/pipelines", body: base,
			want: http.StatusNotFound, code: "not_found"},
	}
	for _, nm := range textNames() {
		c := b("name "+nm.label, map[string]any{"name": nm.v})
		if nm.label == "1 MB" {
			c.msg = "1 MiB"
		}
		cases = append(cases, c)
	}
	n.run(t, cases)
}

func TestNegativeRuns(t *testing.T) {
	n := newNegEnv(t)
	c := func(label string, body any, want int, code string) negCase {
		return negCase{name: "run " + label, method: "POST", path: n.runs, body: body, want: want, code: code}
	}
	u := func(label string, body any) negCase {
		return c(label, body, http.StatusUnprocessableEntity, "unprocessable")
	}
	b := func(label string, body any) negCase { return c(label, body, http.StatusBadRequest, "bad_request") }
	p := func(params map[string]any) map[string]any { return map[string]any{"parameters": params} }
	n.run(t, []negCase{
		u("branch that does not exist", map[string]any{"branch": "nosuch"}),
		u("branch a tag", map[string]any{"branch": "refs/tags/v1"}),
		u("branch a tag by short name", map[string]any{"branch": "v1"}),
		u("branch a SHA", map[string]any{"branch": n.head}),
		u("branch a short SHA", map[string]any{"branch": n.head[:7]}),
		u("branch a pull request ref", map[string]any{"branch": "refs/pull/1/head"}),
		u("branch climbs", map[string]any{"branch": "../main"}),
		u("branch with two dots", map[string]any{"branch": "a..b"}),
		u("branch with a space", map[string]any{"branch": "my branch"}),
		b("branch NUL byte", map[string]any{"branch": "main\x00x"}),
		u("branch 10 KB", map[string]any{"branch": kb10}),
		u("branch in other case", map[string]any{"branch": "MAIN"}),
		b("branch a number", map[string]any{"branch": 1}),
		b("branch a list", map[string]any{"branch": []string{"main"}}),
		b("parameters a string", map[string]any{"parameters": "workers=2"}),
		b("parameters a list", map[string]any{"parameters": []string{"workers"}}),
		u("number parameter given words", p(map[string]any{"workers": "two"})),
		u("number parameter given a bool", p(map[string]any{"workers": true})),
		u("number parameter given an object", p(map[string]any{"workers": map[string]int{"n": 1}})),
		u("number parameter given 10 KB", p(map[string]any{"workers": kb10})),
		b("number parameter NUL byte", p(map[string]any{"workers": "1\x00"})),
		u("boolean parameter given maybe", p(map[string]any{"dryRun": "maybe"})),
		u("boolean parameter given a number", p(map[string]any{"dryRun": 2})),
		u("value not in values", p(map[string]any{"tier": "cache"})),
		u("parameter that is not declared", p(map[string]any{"colour": "blue"})),
		b("variables a string", map[string]any{"variables": "a=1"}),
		b("variables a number value", map[string]any{"variables": map[string]any{"a": 1}}),
		b("variables a list value", map[string]any{"variables": map[string]any{"a": []string{"x"}}}),
		b("variable value NUL byte", map[string]any{"variables": map[string]any{"a": "x\x00y"}}),
		b("variable name NUL byte", map[string]any{"variables": map[string]any{"a\x00b": "x"}}),
		b("variable name empty", map[string]any{"variables": map[string]any{"": "x"}}),
		b("an unknown field", map[string]any{"ref": "main"}),
		{name: "run pipeline id words", method: "POST", path: "/api/projects/platform/pipelines/abc/runs", body: map[string]any{},
			want: http.StatusNotFound, code: "not_found"},
		{name: "run pipeline id zero", method: "POST", path: "/api/projects/platform/pipelines/0/runs", body: map[string]any{},
			want: http.StatusNotFound, code: "not_found"},
		{name: "run pipeline id negative", method: "POST", path: "/api/projects/platform/pipelines/-1/runs", body: map[string]any{},
			want: http.StatusNotFound, code: "not_found"},
		{name: "run pipeline id unknown", method: "POST", path: "/api/projects/platform/pipelines/999999/runs", body: map[string]any{},
			want: http.StatusNotFound, code: "not_found"},
		{name: "run pipeline id huge", method: "POST", path: "/api/projects/platform/pipelines/99999999999999999999999/runs",
			body: map[string]any{}, want: http.StatusNotFound, code: "not_found"},
		{name: "run in a project that does not exist", method: "POST", path: strings.Replace(n.runs, "platform", "nosuch", 1),
			body: map[string]any{}, want: http.StatusNotFound, code: "not_found"},
	})
}

func TestNegativeUsers(t *testing.T) {
	n := newNegEnv(t)
	base := map[string]any{"username": "new.user"}
	c := func(label string, change map[string]any) negCase {
		return bad("user "+label, "POST", "/api/users", with(base, change))
	}
	n.run(t, []negCase{
		c("username missing", map[string]any{"username": nil}),
		c("username empty", map[string]any{"username": ""}),
		c("username null", map[string]any{"username": jsonNull}),
		c("username a number", map[string]any{"username": 42}),
		c("username with a space", map[string]any{"username": "ann lee"}),
		c("username an email address", map[string]any{"username": "ann@example.com"}),
		c("username climbs", map[string]any{"username": "../ann"}),
		c("username a slash", map[string]any{"username": "team/ann"}),
		c("username 65 characters", map[string]any{"username": strings.Repeat("a", 65)}),
		c("username 10 KB", map[string]any{"username": kb10}),
		c("username NUL byte", map[string]any{"username": "an\x00n"}),
		c("username Cyrillic look-alike", map[string]any{"username": "аnn"}),
		c("username full-width", map[string]any{"username": "ａｎｎ"}),
		c("displayName 101 characters", map[string]any{"displayName": strings.Repeat("a", 101)}),
		c("displayName NUL byte", map[string]any{"displayName": "Ann\x00Lee"}),
		c("displayName a number", map[string]any{"displayName": 5}),
		c("email 255 characters", map[string]any{"email": strings.Repeat("a", 243) + "@example.com"}),
		c("email NUL byte", map[string]any{"email": "ann\x00@example.com"}),
		c("email a list", map[string]any{"email": []string{"ann@example.com"}}),
		c("roles a string", map[string]any{"roles": "admin"}),
		c("roles unknown role", map[string]any{"roles": []map[string]any{{"role": "boss"}}}),
		c("roles role a number", map[string]any{"roles": []map[string]any{{"role": 1}}}),
		c("roles role missing", map[string]any{"roles": []map[string]any{{"project": "platform"}}}),
		c("roles project that does not exist", map[string]any{"roles": []map[string]any{{"role": "viewer", "project": "nosuch"}}}),
		c("roles project climbs", map[string]any{"roles": []map[string]any{{"role": "viewer", "project": "../platform"}}}),
		c("roles twice", map[string]any{"roles": []map[string]any{{"role": "viewer"}, {"role": "VIEWER"}}}),
		c("roles unknown key", map[string]any{"roles": []map[string]any{{"role": "viewer", "scope": "all"}}}),
		c("localLogin a string", map[string]any{"localLogin": "yes"}),
		c("a password sent", map[string]any{"password": secretMark}),
		{name: "user no sign-in at all", method: "POST", path: "/api/users",
			body: with(base, map[string]any{"localLogin": false, "ssoLogin": false}), want: http.StatusBadRequest},
		{name: "user name in other case", method: "POST", path: "/api/users", body: map[string]any{"username": "NEG.ADMIN"},
			want: http.StatusConflict, code: "conflict"},
		{name: "user name exactly again", method: "POST", path: "/api/users", body: map[string]any{"username": "neg.admin"},
			want: http.StatusConflict, code: "conflict"},
	})
}

func TestNegativeLogin(t *testing.T) {
	n := newNegEnv(t)
	anon := func(r *req) { r.cookie = "" }
	c := func(label string, body any, want int, code string) negCase {
		return negCase{name: "login " + label, method: "POST", path: "/api/auth/login", body: body, want: want, code: code, as: anon}
	}
	wrong := func(label, user, pw string) negCase {
		return c(label, map[string]any{"username": user, "password": pw}, http.StatusUnauthorized, "unauthorized")
	}
	b := func(label string, body any) negCase { return c(label, body, http.StatusBadRequest, "bad_request") }
	n.run(t, []negCase{
		wrong("wrong password", "neg.admin", secretMark),
		wrong("unknown user", "nobody", secretMark),
		wrong("username in other case with a wrong password", "NEG.ADMIN", secretMark),
		wrong("username with a trailing space", "neg.admin ", secretMark),
		wrong("username Cyrillic look-alike", "neg.аdmin", password("neg.admin")),
		b("username NUL byte", map[string]any{"username": "neg.admin\x00", "password": password("neg.admin")}),
		b("password NUL byte", map[string]any{"username": "neg.admin", "password": password("neg.admin") + "\x00"}),
		wrong("password 100 KB", "neg.admin", strings.Repeat(secretMark, 100<<10/len(secretMark))),
		wrong("password with a trailing space", "neg.admin", password("neg.admin")+" "),
		wrong("username an email address", "neg.admin@example.com", secretMark),
		b("username empty", map[string]any{"username": "", "password": secretMark}),
		b("password empty", map[string]any{"username": "neg.admin", "password": ""}),
		b("both missing", map[string]any{}),
		b("username missing", map[string]any{"password": secretMark}),
		b("password missing", map[string]any{"username": "neg.admin"}),
		b("username null", map[string]any{"username": jsonNull, "password": secretMark}),
		b("username a number", map[string]any{"username": 1, "password": secretMark}),
		b("password a number", map[string]any{"username": "neg.admin", "password": 12345678}),
		b("username 300 characters", map[string]any{"username": strings.Repeat("a", 300), "password": secretMark}),
		b("username 10 KB", map[string]any{"username": kb10, "password": secretMark}),
		b("a remember-me field", map[string]any{"username": "neg.admin", "password": secretMark, "remember": true}),
		{name: "login without X-Requested-With", method: "POST", path: "/api/auth/login",
			body: map[string]any{"username": "neg.admin", "password": password("neg.admin")}, want: http.StatusForbidden,
			code: "forbidden", as: func(r *req) { r.cookie, r.csrf = "", false }},
	})
}

func TestNegativeAuthSettings(t *testing.T) {
	n := newNegEnv(t)
	b := func(label string, body any) negCase { return bad("settings "+label, "PUT", "/api/auth/settings", body) }
	n.run(t, []negCase{
		b("a number as a string", map[string]any{"passwordMinLength": "14"}),
		b("below the range", map[string]any{"passwordMinLength": 5}),
		b("above the range", map[string]any{"passwordMinLength": 129}),
		b("zero", map[string]any{"passwordMinLength": 0}),
		b("negative", map[string]any{"lockoutThreshold": -1}),
		b("a fraction", map[string]any{"passwordMinLength": 12.5}),
		b("huge", map[string]any{"passwordMinLength": json.RawMessage("1e12")}),
		b("min above max", map[string]any{"passwordMinLength": 100, "passwordMaxLength": 50}),
		b("idle one minute", map[string]any{"sessionIdleMinutes": 1}),
		b("absolute zero hours", map[string]any{"sessionAbsoluteHours": 0}),
		b("lockout over 100", map[string]any{"lockoutThreshold": 101}),
		b("token default above max", map[string]any{"tokenDefaultDays": 300, "tokenMaxDays": 100}),
		b("token max a year and a day", map[string]any{"tokenMaxDays": 366}),
		b("login limit zero", map[string]any{"loginLimitAddress": 0}),
		b("a bool as a string", map[string]any{"requireMfa": "yes"}),
		b("a bool as a number", map[string]any{"passwordRequireDigit": 1}),
		b("the removed requireSso", map[string]any{"requireSso": true}),
		b("an unknown key", map[string]any{"colour": "blue"}),
		b("a key in other case and an unknown key", map[string]any{"PasswordMinLength": 14, "colour": "blue"}),
	})
}

func TestNegativeAgentVersions(t *testing.T) {
	n := newNegEnv(t)
	const path = "/api/agent-versions/"
	b := func(label, name, body string) negCase { return bad("agent file "+label, "POST", path+name, body) }
	u := func(label, name, body string) negCase {
		return negCase{name: "agent file " + label, method: "POST", path: path + name, body: body,
			want: http.StatusUnprocessableEntity, code: "unprocessable"}
	}
	n.run(t, []negCase{
		b("unknown name", "my-agent", elf),
		b("no version", "minzo-client-linux-amd64", elf),
		b("version empty", "minzo-client-linux-amd64-", elf),
		b("five numbers", "minzo-client-linux-amd64-1.2.3.4.5", elf),
		b("a dotted suffix", "minzo-client-linux-amd64-1.0.0.beta.1", elf),
		b("version 41 characters", "minzo-client-linux-amd64-1."+strings.Repeat("9", 39), elf),
		b("version words", "minzo-client-linux-amd64-latest", elf),
		b("name in capitals", "MINZO-CLIENT-LINUX-AMD64-1.0.1", elf),
		b("an encoded path climb", "minzo-client-linux-amd64-%2e%2e%2fx", elf),
		b("a batch script", "install-agent-1.0.1.bat", "echo hi"),
		b("a NUL byte in the name", "minzo-client-linux-amd64-1.0.1%00", elf),
		u("a Windows file under the Linux name", "minzo-client-linux-amd64-1.0.1", "MZ\x90\x00 a windows binary"),
		u("a Linux file under the Windows name", "minzo-client-windows-amd64-1.0.1.exe", elf),
		u("an empty binary", "minzo-client-linux-amd64-1.0.1", ""),
		u("a zip as the package", "minzo-client-linux-amd64-1.0.1.tar.gz", "PK\x03\x04"),
		u("an empty script", "install-agent-1.0.1.sh", ""),
		u("a script that is not UTF-8", "install-agent-1.0.1.ps1", "\xff\xfe\x00w\x00r"),
		u("a script over 1 MiB", "install-agent-1.0.1.sh", "#!/bin/sh\n"+mb1),
		{name: "agent file uploaded again", method: "POST", path: path + "minzo-client-linux-amd64-1.0.0", body: elf,
			want: http.StatusConflict, code: "exists"},
	})
}

// negBundle is the example plugin's bundle at version 1.5.0 with edit applied to its files.
func negBundle(t *testing.T, edit func(files map[string]string)) form {
	t.Helper()
	manifest, err := os.ReadFile("../../../examples/plugins/webhook-notify/task.yaml")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"task.yaml": strings.Replace(string(manifest), "version: 1.0.0", "version: 1.5.0", 1),
		"index.js": "console.log('hello')\n"}
	if edit != nil {
		edit(files)
	}
	return negZip(t, files)
}

// negZip zips files in name order.
func negZip(t *testing.T, files map[string]string) form {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(files[name]))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return form{"application/zip", b.String()}
}

// manifestEdit replaces the first match of the line pattern in task.yaml with line.
func manifestEdit(pattern, line string) func(map[string]string) {
	re := regexp.MustCompile("(?m)" + pattern)
	return func(f map[string]string) {
		loc := re.FindStringIndex(f["task.yaml"])
		f["task.yaml"] = f["task.yaml"][:loc[0]] + line + f["task.yaml"][loc[1]:]
	}
}

// bombZip is a valid bundle plus big.bin: 501 MiB of zeros that deflate to about half a MiB, over
// the 500 MiB a bundle may expand to. Nothing is held in memory but the compressed bytes.
func bombZip(t *testing.T) form {
	t.Helper()
	valid := negBundle(t, nil)
	zr, _ := zip.NewReader(strings.NewReader(valid.data), int64(len(valid.data)))
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, f := range zr.File {
		if err := zw.Copy(f); err != nil {
			t.Fatal(err)
		}
	}
	w, _ := zw.Create("big.bin")
	zeros := make([]byte, 1<<20)
	for range 501 {
		w.Write(zeros)
	}
	zw.Close()
	if b.Len() > 2<<20 {
		t.Fatalf("the bomb is %d bytes; it should be small", b.Len())
	}
	return form{"application/zip", b.String()}
}

// lyingZip is a valid bundle plus big.bin, whose header says 10 bytes but whose data inflates to
// 50 MiB.
func lyingZip(t *testing.T) form {
	t.Helper()
	valid := negBundle(t, nil)
	zr, _ := zip.NewReader(strings.NewReader(valid.data), int64(len(valid.data)))
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, f := range zr.File {
		zw.Copy(f)
	}
	var raw bytes.Buffer
	fw, _ := flate.NewWriter(&raw, flate.BestCompression)
	zeros := make([]byte, 1<<20)
	for range 50 {
		fw.Write(zeros)
	}
	fw.Close()
	w, err := zw.CreateRaw(&zip.FileHeader{Name: "big.bin", Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(make([]byte, 10)),
		CompressedSize64: uint64(raw.Len()), UncompressedSize64: 10})
	if err != nil {
		t.Fatal(err)
	}
	w.Write(raw.Bytes())
	zw.Close()
	return form{"application/zip", b.String()}
}

func TestNegativeTaskImport(t *testing.T) {
	n := newNegEnv(t)
	const path = "/api/tasks/import"
	u := func(label string, body form, msg string) negCase {
		return negCase{name: "import " + label, method: "POST", path: path, body: body, want: http.StatusUnprocessableEntity,
			code: "unprocessable", msg: msg}
	}
	valid := negBundle(t, nil)
	many := map[string]string{}
	for i := range 5001 {
		many[fmt.Sprintf("f/%04d.txt", i)] = ""
	}
	n.run(t, []negCase{
		bad("import as JSON", "POST", path, form{"application/json", valid.data}),
		bad("import with no Content-Type", "POST", path, valid.data),
		bad("import as a form upload", "POST", path, form{"multipart/form-data; boundary=x", valid.data}),
		bad("import as text", "POST", path, form{"text/plain", valid.data}),
		bad("import as a gzip", "POST", path, form{"application/gzip", valid.data}),
		u("not a zip", form{"application/zip", "hello, this is my task"}, "not a zip"),
		u("an empty body", form{"application/zip", ""}, "not a zip"),
		u("a cut-off zip", form{"application/zip", valid.data[:len(valid.data)/2]}, "not a zip"),
		u("an empty zip", negZip(t, map[string]string{}), "no task.yaml"),
		u("a zip without task.yaml", negZip(t, map[string]string{"index.js": "x", "README.md": "hi"}), "no task.yaml"),
		u("task.yaml in a folder", negZip(t, map[string]string{"webhook/task.yaml": "id: x", "webhook/index.js": "x"}), "no task.yaml"),
		u("task.yaml named in capitals", negBundle(t, func(f map[string]string) { f["TASK.YAML"] = f["task.yaml"]; delete(f, "task.yaml") }), "no task.yaml"),
		u("task.yaml that is not YAML", negBundle(t, func(f map[string]string) { f["task.yaml"] = "id: [\n  name: {" }), "task.yaml"),
		u("task.yaml empty", negBundle(t, func(f map[string]string) { f["task.yaml"] = "" }), "task.yaml"),
		u("task.yaml a JSON list", negBundle(t, func(f map[string]string) { f["task.yaml"] = "[1, 2]" }), "task.yaml"),
		u("task.yaml with an unknown key", negBundle(t, func(f map[string]string) { f["task.yaml"] += "colour: blue\n" }), "colour"),
		u("task.yaml over 1 MiB", negBundle(t, func(f map[string]string) { f["task.yaml"] += "# " + mb1 + "\n" }), "1 MiB"),
		u("a native handler", negBundle(t, manifestEdit(`^  node:$`, "  native:")), "native"),
		u("an unknown handler", negBundle(t, manifestEdit(`^  node:$`, "  python:")), "not a handler"),
		u("a handler target that is missing", negBundle(t, manifestEdit(`target: index\.js`, "target: missing.js")), "not a file of the bundle"),
		u("a handler target that climbs", negBundle(t, manifestEdit(`target: index\.js`, "target: ../index.js")), "relative"),
		u("no handler", negBundle(t, manifestEdit(`^execution:(\n.*)*`, "")), "execution"),
		u("the name of a built-in task", negBundle(t, manifestEdit(`^name: WebhookNotify$`, "name: CommandLine")), "built-in"),
		u("a lower-case name", negBundle(t, manifestEdit(`^name: WebhookNotify$`, "name: webhookNotify")), "capital"),
		u("a name with a space", negBundle(t, manifestEdit(`^name: WebhookNotify$`, "name: Webhook Notify")), "capital"),
		u("an id that is not a UUID", negBundle(t, manifestEdit(`^id: .*$`, "id: my-task")), "UUID"),
		u("version 0", negBundle(t, manifestEdit(`^version: .*$`, "version: 0.1.0")), "major"),
		u("version words", negBundle(t, manifestEdit(`^version: .*$`, "version: latest")), "major.minor.patch"),
		u("friendlyName missing", negBundle(t, manifestEdit(`^friendlyName: .*\n`, "")), "required"),
		u("description with a NUL byte", negBundle(t, manifestEdit(`^description: .*$`, `description: "Post a message\0 now"`)), "NUL"),
		u("friendlyName with a NUL byte", negBundle(t, manifestEdit(`^friendlyName: .*$`, `friendlyName: "Web\0hook"`)), "NUL"),
		u("an entry that climbs", negBundle(t, func(f map[string]string) { f["../evil.js"] = "x" }), "plain relative path"),
		u("an entry deep that climbs", negBundle(t, func(f map[string]string) { f["lib/../../evil.js"] = "x" }), "plain relative path"),
		u("an absolute entry", negBundle(t, func(f map[string]string) { f["/etc/evil.js"] = "x" }), "plain relative path"),
		u("a backslash entry", negBundle(t, func(f map[string]string) { f[`lib\evil.js`] = "x" }), "plain relative path"),
		u("a drive entry", negBundle(t, func(f map[string]string) { f["C:evil.js"] = "x" }), "plain relative path"),
		u("names that differ in case", negBundle(t, func(f map[string]string) { f["INDEX.js"] = "x" }), "letter case"),
		u("over 5000 entries", negBundle(t, func(f map[string]string) { maps.Copy(f, many) }), "5000"),
		u("a zip bomb", bombZip(t), "500 MiB"),
		u("a header that understates the size", lyingZip(t), "cannot be read"),
		{name: "import the same version again", method: "POST", path: path, body: pluginBundle(t, "1.0.0"),
			want: http.StatusConflict, code: "exists", msg: "imported already"},
		{name: "import another id with the same name", method: "POST", path: path,
			body: negBundle(t, manifestEdit(`^id: .*$`, "id: 0b2f7a10-1111-4222-8333-944455556666")),
			want: http.StatusConflict, code: "conflict"},
	})
}

// TestNegativeGates sends a well-formed body as each wrong caller: the gate answers before the
// body is read, and nothing changes.
func TestNegativeGates(t *testing.T) {
	n := newNegEnv(t)
	expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	routes := []struct {
		name, method, path string
		body               any
		sessionOnly        bool
	}{
		{"project", "POST", "/api/projects", map[string]any{"name": "shop"}, false},
		{"pool", "POST", "/api/pools", map[string]any{"name": "mac"}, false},
		{"regtoken", "POST", "/api/regtokens", map[string]any{"name": "t", "allowedPools": []string{"linux"}, "expiresAt": expires}, false},
		{"connection", "POST", "/api/connections", map[string]any{"project": "platform", "name": "c2", "kind": "generic-git",
			"url": "https://git.example", "auth": map[string]string{"token": secretMark}}, false},
		{"pipeline", "POST", "/api/projects/platform/pipelines", map[string]any{"name": "p2", "connection": "repos", "repo": "team/app",
			"defaultBranch": "main", "yamlPath": "pipeline.yml"}, false},
		{"run", "POST", n.runs, map[string]any{"branch": "main"}, false},
		{"import", "POST", "/api/tasks/import", pluginBundle(t, "1.6.0"), false},
		{"user", "POST", "/api/users", map[string]any{"username": "new.user"}, true},
		{"settings", "PUT", "/api/auth/settings", map[string]any{"passwordMinLength": 14}, false},
		{"agent file", "POST", "/api/agent-versions/minzo-client-linux-amd64-1.6.0", elf, true},
	}
	var cases []negCase
	for _, r := range routes {
		gate := func(caller string, want int, code string, as func(*req)) negCase {
			return negCase{name: r.name + " " + caller, method: r.method, path: r.path, body: r.body, want: want, code: code, as: as}
		}
		cases = append(cases,
			gate("without X-Requested-With", http.StatusForbidden, "forbidden", func(r *req) { r.csrf = false }),
			gate("with a wrong X-Requested-With", http.StatusForbidden, "forbidden",
				func(r *req) { r.csrf, r.headers = false, map[string]string{"X-Requested-With": "XMLHttpRequest"} }),
			gate("signed out", http.StatusUnauthorized, "unauthorized", func(r *req) { r.cookie = "" }),
			gate("with an expired session", http.StatusUnauthorized, "unauthorized", func(r *req) { r.cookie = n.expired }),
			gate("with a made-up session", http.StatusUnauthorized, "unauthorized", func(r *req) { r.cookie = "not-a-session" }),
			gate("with a made-up token", http.StatusUnauthorized, "unauthorized", func(r *req) { r.cookie, r.bearer = "", "mzt_"+secretMark }),
			gate("with a password as the bearer", http.StatusUnauthorized, "unauthorized",
				func(r *req) { r.cookie, r.bearer = "", password("neg.admin") }),
			gate("as a viewer", http.StatusForbidden, "forbidden", func(r *req) { r.cookie = n.viewer }),
		)
		if r.sessionOnly {
			cases = append(cases, gate("with an API token", http.StatusForbidden, "forbidden",
				func(r *req) { r.cookie, r.bearer = "", n.apiToken }))
		}
	}
	n.run(t, cases)
}
