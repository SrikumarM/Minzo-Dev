// SPDX-License-Identifier: Apache-2.0

package dispatcher_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/dispatcher"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// TestClaimKubernetesConnections: the claim delivers a kubernetes connection's kubeconfig, or
// its token with the CA certificate or insecure, as sealed.
func TestClaimKubernetesConnections(t *testing.T) {
	f := newFleet(t)
	sealer, _ := secrets.New(bytes.Repeat([]byte{5}, 32))
	d := dispatcher.New(f.db, dispatcher.NewHub(quiet), quiet, sealer)
	a := f.agent("a1", nil)
	store.CreateProject(ctx, f.db, "platform")
	auths := map[string]gitprovider.Auth{
		"repos": {Token: "git-token"},
		"prod":  {Kubeconfig: "apiVersion: v1\nkind: Config\n"},
		"stage": {Token: "cluster-tok", CACert: "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"},
		"lab":   {Token: "lab-tok", Insecure: true},
	}
	var repos store.Connection
	for _, name := range []string{"repos", "prod", "stage", "lab"} {
		kind := "kubernetes"
		if name == "repos" {
			kind = "generic-git"
		}
		c, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: name, Kind: kind,
			URL: "https://" + name + ".example", Auth: gitprovider.SealAuth(sealer, auths[name]), TriggerMode: "webhook", PollIntervalSeconds: 60})
		if err != nil {
			t.Fatal(err)
		}
		if name == "repos" {
			repos = c
		}
	}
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
	f.dispatch(store.NewDispatch{RunID: &run, ConnectionRefs: map[string]string{"prod": "kubernetes", "stage": "kubernetes", "lab": "kubernetes"},
		Message: map[string]any{"secrets": map[string]string{}, "connections": map[string]any{}}})
	msg, err := d.Claim(ctx, a.key, auth.Hash(a.secret))
	if err != nil {
		t.Fatal(err)
	}
	var answer struct {
		Connections map[string]protocol.Connection `json:"connections"`
	}
	if err := json.Unmarshal(msg, &answer); err != nil {
		t.Fatalf("answer %s: %v", msg, err)
	}
	for _, name := range []string{"prod", "stage", "lab"} {
		got := answer.Connections[name]
		if got.Kind != "kubernetes" || got.URL != "https://"+name+".example" || got.Auth != protocol.ConnectionAuth(auths[name]) {
			t.Errorf("%s delivered as %+v", name, got)
		}
	}
}
