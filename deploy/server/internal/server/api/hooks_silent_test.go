// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
)

// A webhook-only connection whose pipeline is older than 15 minutes and that no host has called is
// flagged webhookSilent, so the screen can suggest poll mode; a verified delivery clears it, a
// refused one does not, and a poll or both connection is never flagged.
func TestConnectionWebhookSilent(t *testing.T) {
	e := newHookEnv(t)
	admin := e.token(e.user("admin", global("admin")))
	flags := func(c store.Connection) (silent bool, last any) {
		t.Helper()
		got := e.do(req{method: "GET", path: "/api/connections", bearer: admin}).want(http.StatusOK).json()
		for _, it := range got["items"].([]any) {
			m := it.(map[string]any)
			if int64(m["id"].(float64)) == c.ID {
				s, _ := m["webhookSilent"].(bool)
				return s, m["webhookLastAt"]
			}
		}
		t.Fatalf("connection %d not listed", c.ID)
		return
	}
	age := func(c store.Connection, interval string) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, `UPDATE pipelines SET created_at = now() - $2::interval WHERE repository_id IN
			(SELECT id FROM repositories WHERE connection_id = $1)`, c.ID, interval); err != nil {
			t.Fatal(err)
		}
	}
	pipeline := func(c store.Connection) {
		t.Helper()
		r := e.repository(c, "team/app")
		if _, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: c.Project, Name: "app-" + c.Name, RepositoryID: r.ID,
			DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app-" + c.Name}); err != nil {
			t.Fatal(err)
		}
	}

	hook := e.connection("a", gitprovider.GenericGit, "webhook", "s3cret")
	both := e.connection("a", gitprovider.GenericGit, "both", "s3cret")
	polled := e.connection("a", gitprovider.GenericGit, "poll", "")
	for _, c := range []store.Connection{hook, both, polled} {
		pipeline(c)
	}
	if s, _ := flags(hook); s {
		t.Fatal("flagged right after the pipeline was registered")
	}
	for _, c := range []store.Connection{hook, both, polled} {
		age(c, "1 hour")
	}
	if s, last := flags(hook); !s || last != nil {
		t.Fatalf("webhook connection silent %v, last %v; want silent", s, last)
	}
	for _, c := range []store.Connection{both, polled} {
		if s, _ := flags(c); s {
			t.Errorf("a %s connection was flagged", c.TriggerMode)
		}
	}
	e.deliver(hook, "wrong", genericPush(hookA, hookB), "").want(http.StatusUnauthorized)
	if s, _ := flags(hook); !s {
		t.Fatal("a refused delivery cleared the flag")
	}
	e.deliver(hook, "s3cret", genericPush(hookA, hookB), "").want(http.StatusAccepted)
	if s, last := flags(hook); s || last == nil {
		t.Fatalf("after a delivery silent %v, last %v", s, last)
	}
}
