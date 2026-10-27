// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
)

// TestConnectionAuthShapes covers R2.
func TestConnectionAuthShapes(t *testing.T) {
	e := newGitEnv(t, "")
	store.CreateProject(ctx, e.pool, "platform")
	for i, c := range []struct {
		kind string
		auth any
		want int
	}{
		{"github", map[string]string{"username": "u", "password": "p"}, http.StatusBadRequest},
		{"github", nil, http.StatusBadRequest},
		{"github", map[string]string{"token": "t", "scope": "x"}, http.StatusBadRequest},
		{"github", map[string]string{"token": "t"}, http.StatusCreated},
		{"generic-git", nil, http.StatusCreated},
		{"generic-git", map[string]string{"username": "u", "password": "p"}, http.StatusCreated},
		{"registry", map[string]string{"username": "u"}, http.StatusBadRequest},
		{"registry", map[string]string{"username": "u", "password": "p"}, http.StatusCreated},
		{"generic", map[string]string{"token": "t"}, http.StatusCreated},
		{"svn", map[string]string{"token": "t"}, http.StatusBadRequest},
	} {
		b := map[string]any{"project": "platform", "name": "c" + itoa(int64(i)), "kind": c.kind, "url": "https://git.example"}
		if c.auth != nil {
			b["auth"] = c.auth
		}
		if got := e.call("POST", "/api/connections", b); got.Code != c.want {
			t.Errorf("%s with auth %v: status %d, want %d: %s", c.kind, c.auth, got.Code, c.want, got.Body.String())
		}
	}
}

// TestConnectionSecrets covers R3 and R4: auth and webhookSecret are sealed, never returned and
// audited as ***; readers see the connections of the projects they can read.
func TestConnectionSecrets(t *testing.T) {
	e := newGitEnv(t, "")
	got := e.connection("repos", "github", map[string]any{"auth": map[string]string{"token": "tok-123"},
		"webhookSecret": "hook-456", "triggerMode": "both"})
	id := int64(got["id"].(float64))
	if got["webhookUrl"] != "https://ci.example.internal/api/hooks/"+itoa(id) || got["triggerMode"] != "both" ||
		got["pollIntervalSeconds"] != float64(60) || got["reportStatus"] != true || got["project"] != "platform" {
		t.Fatalf("connection %v", got)
	}
	if ps, ok := got["pollState"].(map[string]any); !ok || len(ps) != 4 || ps["lastPollAt"] != nil || ps["lastResult"] != nil {
		t.Fatalf("pollState %v", got["pollState"])
	}
	list := e.call("GET", "/api/connections", nil).want(http.StatusOK)
	for _, body := range []string{list.Body.String(), e.call("PATCH", "/api/connections/"+itoa(id), map[string]any{}).Body.String()} {
		for _, leak := range []string{"tok-123", "hook-456", `"auth"`, `"webhookSecret"`} {
			if strings.Contains(body, leak) {
				t.Errorf("response shows %s: %s", leak, body)
			}
		}
	}
	c, err := store.ConnectionByID(ctx, e.pool, id)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(c.Auth, []byte("tok-123")) || bytes.Contains(c.WebhookSecret, []byte("hook-456")) {
		t.Fatal("a secret is stored in plain text")
	}
	if a, err := gitprovider.OpenAuth(e.sealer, c); err != nil || a.Token != "tok-123" {
		t.Fatalf("auth %+v, %v", a, err)
	}
	if s, err := e.sealer.Open(gitprovider.WebhookSecretPurpose, c.WebhookSecret); err != nil || string(s) != "hook-456" {
		t.Fatalf("webhook secret %q, %v", s, err)
	}
	if a := e.audits("connection.create"); len(a) != 1 || a[0].Data["auth"] != "***" || a[0].Data["webhookSecret"] != "***" {
		t.Fatalf("audit %+v", a)
	}

	store.CreateProject(ctx, e.pool, "payments")
	e.call("POST", "/api/connections", map[string]any{"project": "payments", "name": "repos", "kind": "generic-git",
		"url": "https://git.example"}).want(http.StatusCreated)
	viewer := e.token(e.user("viewer", store.Assignment{Role: "viewer", Project: "payments"}))
	items := e.do(req{method: "GET", path: "/api/connections", bearer: viewer}).want(http.StatusOK).json()["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["project"] != "payments" {
		t.Fatalf("viewer of payments lists %v", items)
	}
}

// TestConnectionGitFields covers the git fields' defaults and limits in docs/api/rest.md.
func TestConnectionGitFields(t *testing.T) {
	e := newGitEnv(t, "")
	if got := e.connection("gg", "generic-git", nil); got["reportStatus"] != false || got["triggerMode"] != "webhook" {
		t.Fatalf("generic-git defaults %v", got)
	}
	if got := e.connection("reg", "registry", map[string]any{"auth": map[string]string{"username": "u", "password": "p"}}); got["triggerMode"] != nil || got["webhookUrl"] != nil || got["pollState"] != nil {
		t.Fatalf("registry shows git fields: %v", got)
	}
	for _, b := range []map[string]any{
		{"kind": "github", "auth": map[string]string{"token": "t"}, "pollIntervalSeconds": 29},
		{"kind": "generic-git", "reportStatus": true},
		{"kind": "github", "auth": map[string]string{"token": "t"}, "triggerMode": "sometimes"},
		{"kind": "registry", "auth": map[string]string{"username": "u", "password": "p"}, "triggerMode": "poll"},
		{"kind": "generic-git", "url": "http://git.example"},
		{"kind": "generic-git", "url": "https://user@git.example"},
	} {
		b["project"], b["name"] = "platform", "bad"
		if _, ok := b["url"]; !ok {
			b["url"] = "https://git.example"
		}
		if got := e.call("POST", "/api/connections", b); got.Code != http.StatusBadRequest {
			t.Errorf("%v: status %d, want 400", b, got.Code)
		}
	}
	e.call("POST", "/api/connections", map[string]any{"project": "platform", "name": "GG", "kind": "generic-git",
		"url": "https://git.example"}).want(http.StatusConflict)
	e.call("POST", "/api/connections", map[string]any{"project": "nope", "name": "x", "kind": "generic-git",
		"url": "https://git.example"}).want(http.StatusNotFound)
}

// TestUpdateConnection covers KTD17: an omitted secret is kept, null clears it, a URL change needs
// new auth, and kind cannot change. Each change syncs the poll set.
func TestUpdateConnection(t *testing.T) {
	e := newGitEnv(t, "Bearer s3cret")
	e.host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline})
	conn := e.connection("repos", "generic-git", map[string]any{"auth": map[string]string{"token": "s3cret"}, "webhookSecret": "w1"})
	path := "/api/connections/" + itoa(int64(conn["id"].(float64)))
	stored := func() store.Connection {
		c, err := store.ConnectionByName(ctx, e.pool, "platform", "repos")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	polled := func() int { return e.count("SELECT count(*) FROM repo_poll_state") }

	if got := e.call("PATCH", path, map[string]any{"triggerMode": "both"}).want(http.StatusOK).json(); got["triggerMode"] != "both" {
		t.Fatalf("patched %v", got)
	}
	// The kept token still authenticates: registering asks the host.
	e.call("POST", "/api/projects/platform/pipelines", map[string]any{"name": "app", "connection": "repos",
		"repo": "team/app", "defaultBranch": "main", "yamlPath": "pipeline.yml"}).want(http.StatusCreated)
	if polled() != 1 || stored().WebhookSecret == nil {
		t.Fatalf("%d repositories polled, secret %v", polled(), stored().WebhookSecret)
	}

	e.call("PATCH", path, map[string]any{"webhookSecret": nil, "triggerMode": "webhook"}).want(http.StatusOK)
	if polled() != 0 || stored().WebhookSecret != nil {
		t.Fatalf("%d repositories polled, secret %v", polled(), stored().WebhookSecret)
	}

	before := stored()
	e.call("PATCH", path, map[string]any{"url": "https://other.example"}).want(http.StatusBadRequest)
	e.call("PATCH", path, map[string]any{"kind": "github"}).want(http.StatusBadRequest)
	e.call("PATCH", path, map[string]any{"project": "payments"}).want(http.StatusBadRequest)
	if after := stored(); after.URL != before.URL || !bytes.Equal(after.Auth, before.Auth) {
		t.Fatalf("refused patches changed the connection: %+v", after)
	}
	e.call("PATCH", path, map[string]any{"url": "https://other.example/", "auth": map[string]string{"token": "new"}}).want(http.StatusOK)
	if a, err := gitprovider.OpenAuth(e.sealer, stored()); err != nil || a.Token != "new" || stored().URL != "https://other.example/" {
		t.Fatalf("auth %+v, %v, url %q", a, err, stored().URL)
	}
	a := e.audits("connection.update")
	if len(a) != 3 || a[1].Data["webhookSecret"] != "***" || a[2].Data["auth"] != "***" || a[0].Data["triggerMode"] != "both" {
		t.Fatalf("audit %+v", a)
	}
	e.call("PATCH", "/api/connections/999999", map[string]any{}).want(http.StatusNotFound)
}

// TestDeleteConnection covers R5 and AS6.
func TestDeleteConnection(t *testing.T) {
	e := newGitEnv(t, "")
	e.host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": minimalPipeline})
	used := e.connection("used", "generic-git", nil)
	unused := e.connection("unused", "generic-git", nil)
	e.call("POST", "/api/projects/platform/pipelines", map[string]any{"name": "app", "connection": "used",
		"repo": "team/app", "defaultBranch": "main", "yamlPath": "pipeline.yml"}).want(http.StatusCreated)

	if got := e.call("DELETE", "/api/connections/"+itoa(int64(used["id"].(float64))), nil).want(http.StatusConflict); got.code() != "conflict" {
		t.Fatalf("code %q", got.code())
	}
	e.call("DELETE", "/api/connections/"+itoa(int64(unused["id"].(float64))), nil).want(http.StatusNoContent)
	if _, err := store.ConnectionByName(ctx, e.pool, "platform", "unused"); err != store.ErrNotFound {
		t.Fatalf("deleted connection: %v", err)
	}
	if _, err := store.ConnectionByName(ctx, e.pool, "platform", "used"); err != nil {
		t.Fatalf("used connection: %v", err)
	}
	if a := e.audits("connection.delete"); len(a) != 1 || a[0].Data["name"] != "unused" {
		t.Fatalf("audit %+v", a)
	}
}

// TestConnectionStatusState covers R34, R35 and R36: a connection shows its stopped deliveries
// and newest error; new credentials make stopped rows due again, and switching reportStatus off
// drops the undelivered rows.
func TestConnectionStatusState(t *testing.T) {
	e := newGitEnv(t, "")
	conn := e.connection("gh", "github", map[string]any{"auth": map[string]string{"token": "t1"}})
	id := int64(conn["id"].(float64))
	path := "/api/connections/" + itoa(id)
	if st, ok := conn["statusState"].(map[string]any); !ok || st["stopped"] != float64(0) || st["lastError"] != nil ||
		st["lastErrorAt"] != nil {
		t.Fatalf("new connection's statusState %v", conn["statusState"])
	}
	repo, err := store.UpsertRepository(ctx, e.pool, id, "team/app")
	if err != nil {
		t.Fatal(err)
	}
	pl, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	status := func(sha string) int64 {
		k := store.StatusKey{ConnectionID: id, RepositoryID: repo.ID, PipelineID: pl.ID, SHA: sha, StatusName: "app"}
		if _, err := store.UpsertStatus(ctx, e.pool, k, store.StatusValue{State: "failed", Description: "Failed: Build"}); err != nil {
			t.Fatal(err)
		}
		row, err := store.ClaimStatus(ctx, e.pool, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return row.ID
	}
	const refused = "POST https://git.example/api/v3/repos/team/app/statuses/a: 401 Unauthorized"
	stopped := status("a")
	if err := store.StopStatus(ctx, e.pool, stopped, 1, refused); err != nil {
		t.Fatal(err)
	}
	delivered := status("b")
	if err := store.DeliveredStatus(ctx, e.pool, delivered, 1, "failure", "Failed: Build"); err != nil {
		t.Fatal(err)
	}
	const missing = "POST https://git.example/api/v3/repos/team/app/statuses/c: 404 Not Found"
	if err := store.StopStatus(ctx, e.pool, status("c"), 1, missing); err != nil { // the newest error
		t.Fatal(err)
	}

	items := e.call("GET", "/api/connections", nil).want(http.StatusOK).json()["items"].([]any)
	st := items[0].(map[string]any)["statusState"].(map[string]any)
	if st["stopped"] != float64(2) || st["lastError"] != missing || st["lastErrorAt"] == nil {
		t.Fatalf("statusState %v", st)
	}

	e.call("PATCH", path, map[string]any{"pollIntervalSeconds": 90}).want(http.StatusOK)
	if n := e.count("SELECT count(*) FROM git_status_outbox WHERE stopped_at IS NOT NULL"); n != 2 {
		t.Fatalf("a patch without auth requeued: %d stopped", n)
	}
	got := e.call("PATCH", path, map[string]any{"auth": map[string]string{"token": "t2"}}).want(http.StatusOK).json()
	if st := got["statusState"].(map[string]any); st["stopped"] != float64(0) || st["lastError"] != missing {
		t.Fatalf("statusState after new auth %v", st)
	}
	if n := e.count(`SELECT count(*) FROM git_status_outbox
		WHERE stopped_at IS NULL AND due_at <= now() AND delivered_version < state_version`); n != 2 {
		t.Fatalf("%d rows due after new auth, want 2", n)
	}

	e.call("PATCH", path, map[string]any{"reportStatus": false}).want(http.StatusOK)
	if n := e.count("SELECT count(*) FROM git_status_outbox"); n != 1 ||
		e.count("SELECT count(*) FROM git_status_outbox WHERE id = $1", delivered) != 1 {
		t.Fatalf("%d rows after reportStatus off, want the delivered one", n)
	}
}

// TestConnectionOwnScope covers plan R18 and R20 for connections: create records the creator; at
// connections.view Own another user's connection is not listed and not found; at view All and
// edit Own its PATCH is refused own_scope while the caller's own connection is edited.
func TestConnectionOwnScope(t *testing.T) {
	e := newGitEnv(t, "")
	theirs := int64(e.connection("repos", "generic-git", nil)["id"].(float64))
	if by := e.creator("connections", theirs); by != e.userID("admin") {
		t.Fatalf("created by %d", by)
	}
	e.scopedRole("viewown", "connections.view own", "connections.edit own")
	e.scopedRole("editown", "connections.view all", "connections.create all", "connections.edit own")
	viewer := e.token(e.user("ops.lim", global("viewown")))
	editor := e.user("ops.ng", global("editown"))
	editorTok := e.token(editor)

	if items := e.do(req{method: "GET", path: "/api/connections", bearer: viewer}).want(http.StatusOK).json()["items"].([]any); len(items) != 0 {
		t.Fatalf("ops.lim lists %v", items)
	}
	e.do(req{method: "PATCH", path: "/api/connections/" + itoa(theirs), body: map[string]any{}, bearer: viewer}).want(http.StatusNotFound)
	if got := e.do(req{method: "PATCH", path: "/api/connections/" + itoa(theirs), body: map[string]any{}, bearer: editorTok}).
		want(http.StatusForbidden).code(); got != "own_scope" {
		t.Fatalf("code %q, want own_scope", got)
	}
	mine := e.do(req{method: "POST", path: "/api/connections", body: map[string]any{"project": "platform", "name": "mine",
		"kind": "generic-git", "url": e.host.URL}, bearer: editorTok}).want(http.StatusCreated).json()
	id := int64(mine["id"].(float64))
	if by := e.creator("connections", id); by != editor.ID {
		t.Fatalf("mine created by %d, want %d", by, editor.ID)
	}
	e.do(req{method: "PATCH", path: "/api/connections/" + itoa(id), body: map[string]any{}, bearer: editorTok}).want(http.StatusOK)
}
