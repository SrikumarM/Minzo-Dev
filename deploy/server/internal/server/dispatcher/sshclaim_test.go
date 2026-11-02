// SPDX-License-Identifier: Apache-2.0

package dispatcher_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/dispatcher"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// TestClaimSSHConnections: the claim delivers an ssh connection's key with its passphrase and
// known hosts, or its password, as sealed, and Secrets names the key, passphrase and password.
func TestClaimSSHConnections(t *testing.T) {
	f := newFleet(t)
	sealer, _ := secrets.New(bytes.Repeat([]byte{5}, 32))
	d := dispatcher.New(f.db, dispatcher.NewHub(quiet), quiet, sealer)
	a := f.agent("a1", nil)
	store.CreateProject(ctx, f.db, "platform")
	auths := map[string]gitprovider.Auth{
		"repos": {Token: "git-token"},
		"web1": {Username: "deploy", PrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaA\n-----END OPENSSH PRIVATE KEY-----\n",
			Passphrase: "pass-phrase", KnownHosts: "web1.example ssh-ed25519 AAAAC3Nz"},
		"web2": {Username: "deploy", Password: "pass-word"},
	}
	var repos store.Connection
	for _, name := range []string{"repos", "web1", "web2"} {
		kind, url := "ssh", "ssh://"+name+".example:2222"
		if name == "repos" {
			kind, url = "generic-git", "https://repos.example"
		}
		c, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: name, Kind: kind,
			URL: url, Auth: gitprovider.SealAuth(sealer, auths[name]), TriggerMode: "webhook", PollIntervalSeconds: 60})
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
	f.dispatch(store.NewDispatch{RunID: &run, ConnectionRefs: map[string]string{"web1": "ssh", "web2": "ssh"},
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
	for _, name := range []string{"web1", "web2"} {
		got := answer.Connections[name]
		if got.Kind != "ssh" || got.URL != "ssh://"+name+".example:2222" || got.Auth != protocol.ConnectionAuth(auths[name]) {
			t.Errorf("%s delivered as %+v", name, got)
		}
	}
	s := answer.Connections["web1"].Auth.Secrets()
	if !slices.Contains(s, auths["web1"].PrivateKey) || !slices.Contains(s, "pass-phrase") || slices.Contains(s, auths["web1"].KnownHosts) {
		t.Errorf("web1 secrets %q", s)
	}
	if s := answer.Connections["web2"].Auth.Secrets(); !slices.Contains(s, "pass-word") {
		t.Errorf("web2 secrets %q", s)
	}
}
