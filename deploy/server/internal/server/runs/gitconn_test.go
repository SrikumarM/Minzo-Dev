// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"fmt"
	"testing"

	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
)

// TestCheckGitConnectionInput: a connection:git input takes a quiet github, gitlab or
// ms-git-repos connection, never one that polls or reports status, a generic-git one (no host
// API) or one of another kind, and a registry input never takes a git connection (ADR 0028, T3-4).
func TestCheckGitConnectionInput(t *testing.T) {
	f := newFixture(t)
	f.connection(store.Connection{Name: "gh", Kind: gitprovider.GitHub, URL: "https://git.example"})
	f.connection(store.Connection{Name: "lab", Kind: gitprovider.GitLab, URL: "https://lab.example"})
	f.connection(store.Connection{Name: "status", Kind: gitprovider.GitHub, URL: "https://git.example", ReportStatus: true})
	f.connection(store.Connection{Name: "poller", Kind: gitprovider.GitLab, URL: "https://lab.example", TriggerMode: "poll"})
	f.connection(store.Connection{Name: "acr", Kind: "registry", URL: "https://registry.example"})
	s := &session{ctx: ctx, c: f.c, req: Request{Pipeline: store.Pipeline{Project: "platform"}}}
	for _, tc := range []struct{ name, kind, want string }{
		{"gh", "git", "<nil>"},
		{"lab", "git", "<nil>"},
		{"repos", "git", "connection 'repos' is a generic-git connection, not git"},
		{"status", "git", "connection 'status' polls its host or reports status, so a step cannot use it"},
		{"poller", "git", "connection 'poller' polls its host or reports status, so a step cannot use it"},
		{"acr", "git", "connection 'acr' is a registry connection, not git"},
		{"gh", "registry", "connection 'gh' is a github connection, not registry"},
	} {
		if got := fmt.Sprint(s.CheckConnection(tc.name, tc.kind)); got != tc.want {
			t.Errorf("%s as %s: %s, want %s", tc.name, tc.kind, got, tc.want)
		}
	}
}
