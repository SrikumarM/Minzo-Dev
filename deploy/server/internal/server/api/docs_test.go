// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/gitproxy"
)

// routeMention is a "METHOD /path" mention in a docs page.
var routeMention = regexp.MustCompile("\\b(GET|POST|PUT|PATCH|DELETE|HEAD) +(/[^\\s`|)'\"<>]*)")

// TestRoutesDocumented checks the routes in docs/api/rest.md and docs/api/agent-protocol.md
// against the served patterns, in both directions (plan KTD8, ADR 0023).
func TestRoutesDocumented(t *testing.T) {
	s := &Server{}
	var patterns []string
	for _, rt := range s.table() {
		patterns = append(patterns, rt.Method+" "+rt.Pattern)
	}
	for _, rt := range s.agentTable() {
		patterns = append(patterns, rt.method+" "+rt.pattern)
	}
	// GET /download/{name} is served by this package but mounted by cli/serve.go, so it is not in
	// the route table: it needs no sign-in, and a row there would have to carry a permission.
	patterns = append(patterns, "POST /api/hooks/{id}", "GET "+callbackPath, gitproxy.Pattern, "GET /download/{name}")
	mux := http.NewServeMux()
	for _, p := range patterns {
		mux.HandleFunc(p, func(http.ResponseWriter, *http.Request) {})
	}

	seen := map[string]bool{} // page + " " + pattern
	for _, page := range []string{"rest.md", "agent-protocol.md"} {
		doc, err := os.ReadFile("../../../docs/api/" + page)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(doc), "\n") {
			if strings.Contains(line, "post-v1") {
				continue
			}
			for _, m := range routeMention.FindAllStringSubmatch(line, -1) {
				path := m[2]
				if j := strings.IndexAny(path, "]?#"); j >= 0 {
					path = path[:j]
				}
				path = strings.TrimRight(path, ".,;:")
				if strings.ContainsAny(path, "*â€¦") {
					continue // a family of paths
				}
				if page == "agent-protocol.md" && !strings.HasPrefix(path, "/api/") && !strings.HasPrefix(path, "/download/") {
					path = protocol.BasePath + path
				}
				_, pattern := mux.Handler(&http.Request{Method: m[1], URL: &url.URL{Path: path}})
				if pattern == "" {
					t.Errorf("docs/api/%s:%d documents %s %s, which no route serves", page, i+1, m[1], path)
				}
				seen[page+" "+pattern] = true
			}
		}
	}
	for _, p := range patterns {
		page := "rest.md"
		if strings.Contains(p, protocol.BasePath+"/") {
			page = "agent-protocol.md"
		}
		if !seen[page+" "+p] {
			t.Errorf("route %s is not documented in docs/api/%s", p, page)
		}
	}
}
