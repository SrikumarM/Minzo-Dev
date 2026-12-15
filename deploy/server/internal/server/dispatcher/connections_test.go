// SPDX-License-Identifier: Apache-2.0

package dispatcher_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/dispatcher"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
)

// TestClaimConnections covers R25, R27, AE7 and KTD5: the claim answers with the connections the
// dispatch's refs name, auth opened, even with no secret refs, while the stored message keeps
// connections empty; a fork run's job gets none; a connection deleted, or recreated as a git
// connection under the name, fails the dispatch with ConnectionMissing naming it.
func TestClaimConnections(t *testing.T) {
	f := newFleet(t)
	sealer, _ := secrets.New(bytes.Repeat([]byte{5}, 32))
	d := dispatcher.New(f.db, dispatcher.NewHub(quiet), quiet, sealer)
	a := f.agent("a1", nil)

	store.CreateProject(ctx, f.db, "platform")
	conn := func(name, kind string, auth gitprovider.Auth) store.Connection {
		t.Helper()
		c, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: name, Kind: kind,
			URL: "https://" + name + ".example", Auth: gitprovider.SealAuth(sealer, auth), TriggerMode: "webhook", PollIntervalSeconds: 60})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	repos := conn("repos", "generic-git", gitprovider.Auth{Token: "git-token"})
	acr := conn("ACR", "registry", gitprovider.Auth{Username: "puller", Password: "registry-pass"})
	conn("api", "generic", gitprovider.Auth{Token: "api-token"})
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

	// claim queues a dispatch of run with connection refs, claims it, and returns the answer (nil:
	// no job), the dispatch's stored row and its stored message.
	claim := func(refs map[string]string, fork bool) (map[string]json.RawMessage, store.Dispatch, string) {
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
		var answer map[string]json.RawMessage
		json.Unmarshal(msg, &answer)
		var stored string
		f.db.QueryRow(ctx, "SELECT message::text FROM dispatches WHERE id = $1", id).Scan(&stored)
		f.db.Exec(ctx, "UPDATE dispatches SET status = 'finished', finished_at = now() WHERE id = $1", id)
		row, err := store.DispatchByID(ctx, f.db, id)
		if err != nil {
			t.Fatal(err)
		}
		return answer, row, stored
	}
	connections := func(answer map[string]json.RawMessage) map[string]protocol.Connection {
		t.Helper()
		var cs map[string]protocol.Connection
		if err := json.Unmarshal(answer["connections"], &cs); err != nil {
			t.Fatalf("connections %s: %v", answer["connections"], err)
		}
		return cs
	}

	refs := map[string]string{"acr": "registry", "api": "generic"}
	answer, _, stored := claim(refs, false)
	want := map[string]protocol.Connection{
		"acr": {Kind: "registry", URL: "https://ACR.example", Auth: protocol.ConnectionAuth{Username: "puller", Password: "registry-pass"}},
		"api": {Kind: "generic", URL: "https://api.example", Auth: protocol.ConnectionAuth{Token: "api-token"}},
	}
	if got := connections(answer); len(got) != 2 || got["acr"] != want["acr"] || got["api"] != want["api"] {
		t.Fatalf("connections %+v", got)
	}
	if !strings.Contains(stored, `"connections": {}`) || strings.Contains(stored, "registry-pass") || strings.Contains(stored, "api-token") {
		t.Fatalf("the stored message holds auth: %s", stored)
	}

	// A cloud connection comes with its provider, default region and credentials, and the stored
	// message keeps none of them.
	aws, region := "aws", "ap-southeast-1"
	if _, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: "prod-aws", Kind: "cloud", Provider: &aws, DefaultRegion: &region,
		Auth:        gitprovider.SealAuth(sealer, gitprovider.Auth{Cloud: &protocol.CloudAuth{AccessKeyID: "AKIA1", SecretAccessKey: "cloud-secret"}}),
		TriggerMode: "webhook", PollIntervalSeconds: 60}); err != nil {
		t.Fatal(err)
	}
	answer, _, stored = claim(map[string]string{"prod-aws": "cloud"}, false)
	if c := connections(answer)["prod-aws"]; c.Kind != "cloud" || c.Provider != aws || c.Region != region || c.Auth.Cloud == nil ||
		c.Auth.Cloud.AccessKeyID != "AKIA1" || c.Auth.Cloud.SecretAccessKey != "cloud-secret" {
		t.Fatalf("cloud connection %+v", c)
	}
	if strings.Contains(stored, "cloud-secret") {
		t.Fatalf("the stored message holds auth: %s", stored)
	}

	// AE7: a fork run's job gets no connection.
	if answer, _, _ = claim(refs, true); len(connections(answer)) != 0 {
		t.Fatalf("a fork run's job got connections %s", answer["connections"])
	}

	// gone fails the next dispatch naming acr, after it was deleted or recreated as a git connection.
	gone := func(why string) {
		t.Helper()
		answer, row, _ := claim(map[string]string{"acr": "registry"}, false)
		if answer != nil || row.Result == nil || *row.Result != protocol.Failed || len(row.Issues) != 1 ||
			row.Issues[0].Code != protocol.IssueConnectionMissing || !strings.HasPrefix(row.Issues[0].Message, "connection 'acr': ") {
			t.Errorf("%s: answer %v, dispatch %v %+v", why, answer, row.Result, row.Issues)
		}
	}
	if err := store.DeleteConnection(ctx, f.db, acr.ID); err != nil {
		t.Fatal(err)
	}
	gone("deleted")
	conn("acr", "generic-git", gitprovider.Auth{Token: "git-token-2"})
	gone("recreated as git")
}
