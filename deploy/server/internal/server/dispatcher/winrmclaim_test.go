// SPDX-License-Identifier: Apache-2.0

package dispatcher_test

import (
	"bytes"
	"encoding/json"
	"slices"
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

// TestClaimWinRMConnections: the claim delivers a winrm connection that the job names with its
// URL, username, password, authentication, protocol and thumbprint as sealed, and no winrm
// connection the job does not name; Secrets names the password.
func TestClaimWinRMConnections(t *testing.T) {
	f := newFleet(t)
	sealer, _ := secrets.New(bytes.Repeat([]byte{5}, 32))
	d := dispatcher.New(f.db, dispatcher.NewHub(quiet), quiet, sealer)
	a := f.agent("a1", nil)
	store.CreateProject(ctx, f.db, "platform")
	off := false
	auths := map[string]gitprovider.Auth{
		"repos": {Token: "git-token"},
		"app01": {Username: `.\deploy`, Password: "win-pass-1", Authentication: "Kerberos", Thumbprint: strings.Repeat("AB", 20)},
		"app02": {Username: "ops", Password: "win-pass-2", UseHTTPS: &off},
	}
	var repos store.Connection
	for _, name := range []string{"repos", "app01", "app02"} {
		kind, url := "winrm", "winrm://"+name+".example:5986"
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
	f.dispatch(store.NewDispatch{RunID: &run, ConnectionRefs: map[string]string{"app01": "winrm"},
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
	got, ok := answer.Connections["app01"]
	if !ok || got.Kind != "winrm" || got.URL != "winrm://app01.example:5986" || got.Auth != protocol.ConnectionAuth(auths["app01"]) {
		t.Errorf("app01 delivered as %+v", got)
	}
	if _, ok := answer.Connections["app02"]; ok || len(answer.Connections) != 1 {
		t.Errorf("the job received %v", answer.Connections)
	}
	if s := got.Auth.Secrets(); !slices.Contains(s, "win-pass-1") || slices.Contains(s, auths["app01"].Thumbprint) {
		t.Errorf("app01 secrets %q", s)
	}
}
