// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// TestParseAndRequest covers the argument rules and the one place an argument reaches a path or a
// query key: a name cannot add a segment, and an id is a number or nothing.
func TestParseAndRequest(t *testing.T) {
	for _, c := range []struct {
		tool, args    string
		wantPath      string
		wantQuery     string
		wantBody      string
		wantErrSubstr string
	}{
		{tool: "list_projects", args: `{}`, wantPath: "/api/projects", wantQuery: "limit=20"},
		{tool: "list_projects", args: `{"limit":500}`, wantPath: "/api/projects", wantQuery: "limit=100"},
		{tool: "list_projects", args: `{"limit":0}`, wantErrSubstr: "whole number from 1"},
		{tool: "list_projects", args: `{"limit":1.5}`, wantErrSubstr: "whole number"},
		{tool: "list_projects", args: `{"format":"raw"}`, wantErrSubstr: `unknown argument "format"`},
		{tool: "get_run", args: `{}`, wantErrSubstr: "runId is required"},
		{tool: "get_run", args: `{"runId":"7"}`, wantErrSubstr: "runId must be a whole number"},
		{tool: "get_run", args: `{"runId":7}`, wantPath: "/api/runs/7"},
		{tool: "get_job_logs", args: `{"dispatchId":9}`, wantPath: "/api/dispatches/9/logs", wantQuery: "limit=200"},
		{tool: "get_job_logs", args: `{"dispatchId":9,"limit":9000,"step":0}`,
			wantPath: "/api/dispatches/9/logs", wantQuery: "limit=1000&step=0"},
		{tool: "get_job_logs", args: `{"dispatchId":9,"step":-1}`, wantErrSubstr: "step must be a whole number from 0"},
		{tool: "search_job_logs", args: `{"dispatchId":9,"step":2,"q":"a b&c"}`,
			wantPath: "/api/dispatches/9/logs", wantQuery: "q=a+b%26c&step=2"},
		{tool: "list_runs", args: `{"project":"Pay Ments","state":"failed"}`, wantPath: "/api/runs",
			wantQuery: "limit=20&project=Pay+Ments&state=failed"},
		{tool: "list_runs", args: `{"project":"p","state":"broken"}`, wantErrSubstr: "state must be one of"},
		{tool: "list_pipelines", args: `{"project":"a/b?c"}`, wantPath: "/api/projects/a%2Fb%3Fc/pipelines",
			wantQuery: "limit=20"},
		{tool: "queue_run", args: `{"project":"pay","pipelineId":3,"branch":"main"}`,
			wantPath: "/api/projects/pay/pipelines/3/runs", wantBody: `{"branch":"main"}`},
		{tool: "cancel_run", args: `{"runId":4}`, wantPath: "/api/runs/4/cancel"},
		{tool: "rerun_stage", args: `{"runId":4,"stage":"deploy prod","mode":"failed"}`,
			wantPath: "/api/runs/4/stages/deploy%20prod/rerun", wantBody: `{"mode":"failed"}`},
		{tool: "rerun_stage", args: `{"runId":4,"stage":"deploy"}`, wantPath: "/api/runs/4/stages/deploy/rerun"},
	} {
		name := c.tool + " " + c.args
		var found bool
		for _, tl := range tools {
			if tl.name != c.tool {
				continue
			}
			found = true
			args, err := tl.parse(json.RawMessage(c.args))
			path, q, body, err2 := "", url.Values(nil), []byte(nil), error(nil)
			if err == nil {
				path, q, body, err2 = tl.request(args)
			}
			if c.wantErrSubstr != "" {
				switch {
				case err == nil && err2 == nil:
					t.Errorf("%s: no error, want %q", name, c.wantErrSubstr)
				case err != nil && !strings.Contains(err.Error(), c.wantErrSubstr):
					t.Errorf("%s: error %q, want %q", name, err, c.wantErrSubstr)
				}
				continue
			}
			if err != nil || err2 != nil {
				t.Errorf("%s: %v %v", name, err, err2)
				continue
			}
			if path != c.wantPath {
				t.Errorf("%s: path %q, want %q", name, path, c.wantPath)
			}
			if q.Encode() != c.wantQuery {
				t.Errorf("%s: query %q, want %q", name, q.Encode(), c.wantQuery)
			}
			if string(body) != c.wantBody {
				t.Errorf("%s: body %q, want %q", name, body, c.wantBody)
			}
		}
		if !found {
			t.Errorf("no tool named %s", c.tool)
		}
	}
}

// TestSchemaAndNames checks what a client is shown: snake_case names, no duplicate, a schema for
// every argument, and the injection warning on both log tools.
func TestSchemaAndNames(t *testing.T) {
	if len(tools) != 16 {
		t.Errorf("%d tools, want 16", len(tools))
	}
	seen := map[string]bool{}
	for _, tl := range tools {
		if seen[tl.name] {
			t.Errorf("two tools named %s", tl.name)
		}
		seen[tl.name] = true
		if strings.ToLower(tl.name) != tl.name || strings.Contains(tl.name, "-") {
			t.Errorf("tool %s is not snake_case", tl.name)
		}
		props, _ := tl.schema()["properties"].(map[string]any)
		if len(props) != len(tl.params) {
			t.Errorf("tool %s: %d schema properties, %d params", tl.name, len(props), len(tl.params))
		}
		for _, name := range append(append([]string{}, tl.query...), tl.body...) {
			if _, ok := props[name]; !ok {
				t.Errorf("tool %s sends %s, which is not an argument", tl.name, name)
			}
		}
	}
	for _, name := range []string{"get_job_logs", "search_job_logs"} {
		for _, tl := range tools {
			if tl.name == name && !strings.Contains(tl.desc, injectionWarning) {
				t.Errorf("tool %s does not carry the injection warning", name)
			}
		}
	}
	// Only queue, cancel and rerun change anything: no approve, no reject, no delete.
	var actions []string
	for _, tl := range tools {
		if tl.action {
			actions = append(actions, tl.name)
		}
	}
	if want := "queue_run cancel_run rerun_stage"; strings.Join(actions, " ") != want {
		t.Errorf("action tools %v, want %s", actions, want)
	}
}

// TestCapResult: a log page loses whole lines and comes back with the cursor of the last line
// kept, in the format the logs route reads; anything else over the cap becomes the notice.
func TestCapResult(t *testing.T) {
	var items []string
	for i := 1; len(strings.Join(items, ",")) < maxResult*2; i++ {
		items = append(items, fmt.Sprintf(`{"stepSeq":2,"lineNo":%d,"ts":"t","text":%q}`, i, strings.Repeat("x", 200)))
	}
	body := []byte(`{"items":[` + strings.Join(items, ",") + `],"nextCursor":null}`)
	out := capResult(body, true)
	if len(out) > maxResult {
		t.Fatalf("trimmed page is %d bytes, over the %d cap", len(out), maxResult)
	}
	var page struct {
		Items      []logLine `json:"items"`
		NextCursor string    `json:"nextCursor"`
		Truncated  bool      `json:"truncated"`
	}
	if err := json.Unmarshal(out, &page); err != nil {
		t.Fatal(err)
	}
	if !page.Truncated || len(page.Items) == 0 || len(page.Items) >= len(items) {
		t.Fatalf("kept %d of %d lines, truncated %v", len(page.Items), len(items), page.Truncated)
	}
	raw, err := base64.RawURLEncoding.DecodeString(page.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	var cur struct{ S, L int }
	if err := json.Unmarshal(raw, &cur); err != nil {
		t.Fatal(err)
	}
	last := page.Items[len(page.Items)-1]
	if cur.S != last.StepSeq || cur.L != last.LineNo {
		t.Errorf("cursor %+v, want the last line kept %+v", cur, last)
	}

	notice := capResult([]byte(`{"items":[`+strings.Repeat(`"x",`, maxResult)+`"x"]}`), false)
	if !strings.Contains(string(notice), `"truncated":true`) || len(notice) > 1000 {
		t.Errorf("notice %.200q", notice)
	}
	if plain := []byte(`{"ok":true}`); string(capResult(plain, true)) != string(plain) {
		t.Error("a small answer must come back unchanged")
	}
}

// TestLoopbackCopiesCredentialOnly: the inner request carries the token and the client address,
// and never the cookie or a header the MCP client chose.
func TestLoopbackCopiesCredentialOnly(t *testing.T) {
	var got *http.Request
	var body []byte
	rest := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusTeapot)
		w.Write([]byte(`{"ok":true}`)) //nolint:errcheck // the recorder cannot fail
	})
	src := httptest.NewRequest("POST", "/api/mcp", nil)
	src.Header.Set("Authorization", "Bearer mzt_secret")
	src.Header.Set("Cookie", "ci_session=abc")
	src.Header.Set("X-Forwarded-For", "203.0.113.7")
	src.Header.Set("Mcp-Session-Id", "s1")
	src.RemoteAddr = "10.0.0.2:1234"

	status, answer := loopback(rest, src, "POST", "/api/runs/4/cancel", url.Values{"a": {"b"}}, []byte(`{"m":1}`))
	if status != http.StatusTeapot || string(answer) != `{"ok":true}` {
		t.Fatalf("status %d body %q", status, answer)
	}
	if got.Header.Get("Authorization") != "Bearer mzt_secret" {
		t.Error("the token was not copied")
	}
	if got.Header.Get("Cookie") != "" || got.Header.Get("Mcp-Session-Id") != "" {
		t.Errorf("headers leaked through: %v", got.Header)
	}
	if got.Header.Get("X-Forwarded-For") != "203.0.113.7" || got.RemoteAddr != "10.0.0.2:1234" {
		t.Error("the client address was not copied")
	}
	if got.URL.String() != "/api/runs/4/cancel?a=b" || string(body) != `{"m":1}` || got.ContentLength != 7 {
		t.Errorf("inner request %s body %q length %d", got.URL, body, got.ContentLength)
	}
}

// TestToolsBuildSampleCalls: the helper the api package's route test uses works for every tool.
func TestToolsBuildSampleCalls(t *testing.T) {
	list, err := Tools()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != len(tools) {
		t.Fatalf("%d calls for %d tools", len(list), len(tools))
	}
	for _, tl := range list {
		if !strings.HasPrefix(tl.Path, "/api/") || strings.Contains(tl.Path, "{") {
			t.Errorf("tool %s builds path %q", tl.Name, tl.Path)
		}
	}
}
