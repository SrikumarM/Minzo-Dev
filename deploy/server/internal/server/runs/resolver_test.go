// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
)

// TestPinRepositoryResources: a tag pins to its commit, a SHA the mirror lacks is fetched first,
// and an override pins the triggering ref and commit, which the Plan records too (R11, KTD14).
func TestPinRepositoryResources(t *testing.T) {
	f := newFixture(t)
	lib := f.host.Repo(t, "team/lib")
	v1 := lib.Commit("main", "v1", map[string]string{"a.txt": "1"})
	lib.Tag("v1", v1)
	hidden := lib.Commit("tmp", "hidden", map[string]string{"a.txt": "2"})
	lib.SetRef("refs/keep/hidden", hidden) // on no branch or tag, so only a fetch by SHA brings it
	lib.SetRef("refs/heads/tmp", "")
	next := lib.Commit("main", "next", map[string]string{"a.txt": "3"})
	head := f.host.Repo(t, "team/app").Commit("main", "add", map[string]string{"pipeline.yml": `resources:
  repositories:
    - repository: tagged
      name: team/lib.git
      ref: refs/tags/v1
    - repository: bysha
      name: team/lib.git
      ref: ` + hidden + `
    - repository: triggered
      name: team/lib.git
      ref: refs/tags/v1
      endpoint: repos
` + minimal})
	run, p := f.create(Request{Pipeline: f.pipeline(f.conn, "app", "team/app.git"), Reason: "ResourceTrigger", SHA: head,
		Repositories: map[string]Override{"triggered": {Ref: "refs/heads/main", SHA: next}}})
	libRepo, err := store.RepositoryByPath(ctx, f.pool, f.conn.ID, "team/lib.git")
	if err != nil {
		t.Fatal(err)
	}
	res := resourcesOf(t, run)
	for alias, want := range map[string]entry{
		"tagged":    {Repository: libRepo.ID, SHA: v1, Ref: "refs/tags/v1"},
		"bysha":     {Repository: libRepo.ID, SHA: hidden},
		"triggered": {Repository: libRepo.ID, SHA: next, Ref: "refs/heads/main"},
	} {
		if res[alias] != want {
			t.Errorf("%s pinned %+v, want %+v", alias, res[alias], want)
		}
	}
	if r := p.Plan.Resources.Repositories[2]; r.Alias != "triggered" || r.Ref != "refs/heads/main" || r.SHA != next {
		t.Fatalf("plan records %+v", r)
	}
}

// TestForkPins: a pull request from a fork pins no repository resource, so its run fails with that
// diagnostic and the server neither records nor fetches the repository its file names. Self still
// resolves. M7 sets the full fork policy.
func TestForkPins(t *testing.T) {
	f := newFixture(t)
	f.host.Repo(t, "team/lib").Commit("main", "v1", map[string]string{"a.txt": "1"})
	head := f.host.Repo(t, "team/app").Commit("feature", "fork", map[string]string{"pipeline.yml": `resources:
  repositories:
    - repository: lib
      name: team/lib
` + minimal})
	pl := f.pipeline(f.conn, "app", "team/app.git")
	pr := &gitprovider.PullRequest{Number: 7, Head: head, Source: "refs/heads/feature", Target: "refs/heads/main", Fork: true}
	run, _ := f.create(Request{Pipeline: pl, Reason: "PullRequest", SHA: head, PullRequest: pr})
	if ds := diagnostics(t, run); run.Result == nil || *run.Result != "Failed" || len(ds) != 1 ||
		!strings.Contains(ds[0], "a pull request from a fork cannot pin repository resources") {
		t.Fatalf("run %+v, diagnostics %q", run, ds)
	}
	if res := resourcesOf(t, run); len(res) != 1 || res["self"].SHA != head {
		t.Fatalf("resources %+v", res)
	}
	if _, err := store.RepositoryByPath(ctx, f.pool, f.conn.ID, "team/lib"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the fork's repository was recorded: %v", err)
	}
	for _, r := range f.host.Requests() {
		if strings.Contains(r.Path, "team/lib") {
			t.Fatalf("the server fetched %s", r.Path)
		}
	}
}

// TestCheckConnection: a step may name a registry connection or a quiet git connection, but not a
// git connection that polls or reports status, a missing one or one of another kind (R12). A
// missing environment is reported missing.
func TestCheckConnection(t *testing.T) {
	f := newFixture(t)
	f.connection(store.Connection{Name: "both", Kind: gitprovider.GitHub, URL: "https://git.example", TriggerMode: "both"})
	f.connection(store.Connection{Name: "reporting", Kind: gitprovider.GitHub, URL: "https://git.example", ReportStatus: true})
	f.connection(store.Connection{Name: "quiet", Kind: gitprovider.GitHub, URL: "https://git.example"})
	f.connection(store.Connection{Name: "registry", Kind: "registry", URL: "https://registry.example"})
	s := &session{ctx: ctx, c: f.c, req: Request{Pipeline: store.Pipeline{Project: "platform"}}}
	for _, tc := range []struct{ name, kind, want string }{
		{"registry", "registry", "<nil>"},
		{"quiet", "github", "<nil>"},
		{"both", "github", "connection 'both' polls its host or reports status, so a step cannot use it"},
		{"reporting", "github", "connection 'reporting' polls its host or reports status, so a step cannot use it"},
		{"registry", "generic", "connection 'registry' is a registry connection, not generic"},
		{"nosuch", "registry", "connection 'nosuch' does not exist in project 'platform'"},
	} {
		if got := fmt.Sprint(s.CheckConnection(tc.name, tc.kind)); got != tc.want {
			t.Errorf("%s as %s: %s, want %s", tc.name, tc.kind, got, tc.want)
		}
	}
	if _, err := store.CreateEnvironment(ctx, f.pool, "platform", "staging"); err != nil {
		t.Fatal(err)
	}
	if !s.EnvironmentExists("staging") || s.EnvironmentExists("production") || s.err != nil {
		t.Fatalf("environments: staging %v, production %v, err %v", s.EnvironmentExists("staging"), s.EnvironmentExists("production"), s.err)
	}
}
