// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
)

// TestPackageFeedConnection: a package-feed connection takes a token or a user name and
// password, has no git fields, and no connection name may hold a comma, which the feed task
// inputs use to list names.
func TestPackageFeedConnection(t *testing.T) {
	e := newGitEnv(t, "")
	store.CreateProject(ctx, e.pool, "platform")
	for i, c := range []struct {
		auth any
		want int
	}{
		{map[string]string{"token": "t"}, http.StatusCreated},
		{map[string]string{"username": "u", "password": "p"}, http.StatusCreated},
		{map[string]string{"username": "u"}, http.StatusBadRequest},
		{nil, http.StatusBadRequest},
	} {
		b := map[string]any{"project": "platform", "name": "feed" + itoa(int64(i)), "kind": "package-feed", "url": "https://feeds.example/npm/"}
		if c.auth != nil {
			b["auth"] = c.auth
		}
		if got := e.call("POST", "/api/connections", b); got.Code != c.want {
			t.Errorf("auth %v: status %d, want %d: %s", c.auth, got.Code, c.want, got.Body.String())
		}
	}
	e.call("POST", "/api/connections", map[string]any{"project": "platform", "name": "a,b", "kind": "package-feed",
		"url": "https://feeds.example/", "auth": map[string]string{"token": "t"}}).want(http.StatusBadRequest)
	e.call("POST", "/api/connections", map[string]any{"project": "platform", "name": "git,feed", "kind": "github",
		"url": "https://git.example", "auth": map[string]string{"token": "t"}}).want(http.StatusBadRequest)
	e.call("POST", "/api/connections", map[string]any{"project": "platform", "name": "polled", "kind": "package-feed",
		"url": "https://feeds.example/", "auth": map[string]string{"token": "t"}, "triggerMode": "poll"}).want(http.StatusBadRequest)

	c, err := store.ConnectionByName(ctx, e.pool, "platform", "feed0")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/connections/" + itoa(c.ID)
	e.call("PATCH", path, map[string]any{"name": "feed,0"}).want(http.StatusBadRequest)
	if got := e.call("PATCH", path, map[string]any{"name": "npm-internal"}).want(http.StatusOK).json(); got["name"] != "npm-internal" || got["kind"] != "package-feed" {
		t.Errorf("renamed %v", got)
	}
}
