// SPDX-License-Identifier: Apache-2.0

package dispatcher_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/dispatcher"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// TestClaimGitConnections: a ref of kind git delivers a quiet git connection with its real kind,
// URL and token; a fork run's job gets none; the claim fails the dispatch when the connection now
// reports status or polls, a git ref never takes a generic-git connection and a ref of another
// kind never takes a git connection (ADR 0028, T3-4).
func TestClaimGitConnections(t *testing.T) {
	f := newFleet(t)
	sealer, _ := secrets.New(bytes.Repeat([]byte{5}, 32))
	d := dispatcher.New(f.db, dispatcher.NewHub(quiet), quiet, sealer)
	a := f.agent("a1", nil)
	store.CreateProject(ctx, f.db, "platform")
	conn := func(name, kind string) store.Connection {
		t.Helper()
		c, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: name, Kind: kind,
			URL: "https://" + name + ".example", Auth: gitprovider.SealAuth(sealer, gitprovider.Auth{Token: name + "-token"}),
			TriggerMode: "webhook", PollIntervalSeconds: 60})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	repos := conn("repos", gitprovider.GenericGit)
	conn("gh", gitprovider.GitHub)
	conn("lab", gitprovider.GitLab)
	repo, _ := store.UpsertRepository(ctx, f.db, repos.ID, "platform/app")
	pl, err := store.CreatePipeline(ctx, f.db, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	var run int64
	if err := store.InTx(ctx, f.db, func(tx pgx.Tx) error {
		if _, err := store.LockPipeline(ctx, tx, pl.ID); err != nil {
			return err
		}
		r, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
		run = r.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// claim queues a dispatch of run with refs, claims it, and returns the connections answered,
	// the dispatch's stored row and whether the claim answered with a job.
	claim := func(refs map[string]string, fork bool) (map[string]protocol.Connection, store.Dispatch, bool) {
		t.Helper()
		nd := store.NewDispatch{RunID: &run, ConnectionRefs: refs, Message: map[string]any{"secrets": map[string]string{},
			"connections": map[string]any{}}}
		if fork {
			nd.ForkEnvironments = []int64{}
		}
		id := f.dispatch(nd)
		msg, err := d.Claim(ctx, a.key, auth.Hash(a.secret))
		if err != nil {
			t.Fatal(err)
		}
		var answer struct {
			Connections map[string]protocol.Connection `json:"connections"`
		}
		if msg != nil {
			if err := json.Unmarshal(msg, &answer); err != nil {
				t.Fatalf("answer %s: %v", msg, err)
			}
		}
		f.db.Exec(ctx, "UPDATE dispatches SET status = 'finished', finished_at = now() WHERE id = $1", id)
		row, err := store.DispatchByID(ctx, f.db, id)
		if err != nil {
			t.Fatal(err)
		}
		return answer.Connections, row, msg != nil
	}

	got, _, _ := claim(map[string]string{"gh": "git", "lab": "git"}, false)
	for _, c := range []struct{ name, kind string }{{"gh", gitprovider.GitHub}, {"lab", gitprovider.GitLab}} {
		want := protocol.Connection{Kind: c.kind, URL: "https://" + c.name + ".example", Auth: protocol.ConnectionAuth{Token: c.name + "-token"}}
		if got[c.name] != want {
			t.Errorf("%s delivered as %+v, want %+v", c.name, got[c.name], want)
		}
	}
	if got, _, _ := claim(map[string]string{"gh": "git"}, true); len(got) != 0 {
		t.Errorf("a fork run's job got connections %+v", got)
	}

	refused := func(why string, refs map[string]string, want string) {
		t.Helper()
		_, row, answered := claim(refs, false)
		if answered || row.Result == nil || *row.Result != protocol.Failed || len(row.Issues) != 1 ||
			row.Issues[0].Code != protocol.IssueConnectionMissing || !strings.Contains(row.Issues[0].Message, want) {
			t.Errorf("%s: answered %v, dispatch %v %+v", why, answered, row.Result, row.Issues)
		}
	}
	refused("registry ref", map[string]string{"gh": "registry"}, "connection 'gh': no registry connection of that name exists in the project")
	refused("stale github ref", map[string]string{"gh": "github"}, "connection 'gh': no github connection")
	refused("generic-git", map[string]string{"repos": "git"}, "connection 'repos': no git connection of that name exists in the project")
	if _, err := f.db.Exec(ctx, "UPDATE connections SET report_status = true WHERE name = 'gh'"); err != nil {
		t.Fatal(err)
	}
	refused("reports status", map[string]string{"gh": "git"}, "connection 'gh': it polls its host or reports status, so a step cannot use it")
	if _, err := f.db.Exec(ctx, "UPDATE connections SET trigger_mode = 'poll' WHERE name = 'lab'"); err != nil {
		t.Fatal(err)
	}
	refused("polls", map[string]string{"lab": "git"}, "connection 'lab': it polls its host or reports status, so a step cannot use it")
}
