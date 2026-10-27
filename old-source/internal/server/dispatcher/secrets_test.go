// SPDX-License-Identifier: Apache-2.0

package dispatcher_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/dispatcher"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// TestClaimSecrets covers R2, R11 to R14, AE2 and AE5: the claim answers with the secrets the
// dispatch's refs name, opened, while the stored message keeps none; a fork run's job gets none;
// a source that is gone, not secret, of another run or sealed under another key fails the
// dispatch by name, and the claim gives no job.
func TestClaimSecrets(t *testing.T) {
	f := newFleet(t)
	sealer, _ := secrets.New(bytes.Repeat([]byte{5}, 32))
	other, _ := secrets.New(bytes.Repeat([]byte{6}, 32))
	d := dispatcher.New(f.db, dispatcher.NewHub(quiet), quiet, sealer)
	a := f.agent("a1", nil)

	store.CreateProject(ctx, f.db, "platform")
	conn, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: "repos", Kind: "generic-git",
		URL: "https://git.example", Auth: []byte("sealed"), TriggerMode: "webhook", PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	repo, _ := store.UpsertRepository(ctx, f.db, conn.ID, "platform/app")
	pl, err := store.CreatePipeline(ctx, f.db, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	newRun := func() int64 {
		var run store.Run
		if err := store.InTx(ctx, f.db, func(tx pgx.Tx) (err error) {
			if _, err = store.LockPipeline(ctx, tx, pl.ID); err == nil {
				run, err = store.CreateRun(ctx, tx, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return run.ID
	}
	run, otherRun := newRun(), newRun()
	group := func(name string, s *secrets.Sealer, plain string) {
		if _, err := store.CreateVariableGroup(ctx, f.db, store.VariableGroup{Project: "platform", Name: name,
			Variables: map[string]store.GroupVariable{"S": {IsSecret: true}}, Secrets: s.Seal(secrets.VariableGroupPurpose, []byte(plain))}); err != nil {
			t.Fatal(err)
		}
	}
	group("g", sealer, `{"S": "value-of-s"}`)
	group("bad", other, `{"S": "x"}`)
	// output stores secret output login.token of a finished dispatch of run r.
	output := func(r int64, value string) store.SecretRef {
		id := f.dispatch(store.NewDispatch{RunID: &r})
		f.db.Exec(ctx, "UPDATE dispatches SET status = 'finished', result = 'Succeeded', finished_at = now() WHERE id = $1", id)
		if _, err := f.db.Exec(ctx, `INSERT INTO run_variables (dispatch_id, step_name, name, run_id, is_output, sealed)
			VALUES ($1, 'login', 'token', $2, true, $3)`, id, r, sealer.Seal(secrets.RunVariablePurpose, []byte(value))); err != nil {
			t.Fatal(err)
		}
		return store.SecretRef{Dispatch: id, Step: "login", Name: "token"}
	}
	own, foreign := output(run, "value-of-token"), output(otherRun, "other-token")

	// claim queues a dispatch of run with refs and message variables vars, claims it, and returns
	// the answer's secrets and variables (nil: no job) and the dispatch's stored row.
	claim := func(refs map[string]store.SecretRef, fork bool) (map[string]any, store.Dispatch, string) {
		t.Helper()
		nd := store.NewDispatch{RunID: &run, SecretRefs: refs, Message: map[string]any{"variables": map[string]string{"P": "p"},
			"secrets": map[string]string{}}}
		if fork {
			nd.ForkEnvironments = []int64{}
		}
		id := f.dispatch(nd)
		msg, err := d.Claim(ctx, a.key, auth.Hash(a.secret))
		if err != nil {
			t.Fatal(err)
		}
		var answer map[string]any
		json.Unmarshal(msg, &answer)
		var stored string
		f.db.QueryRow(ctx, "SELECT message::text FROM dispatches WHERE id = $1", id).Scan(&stored)
		f.db.Exec(ctx, "UPDATE dispatches SET status = 'finished', finished_at = now() WHERE id = $1", id)
		ds, _ := store.DispatchesOfRun(ctx, f.db, run)
		return answer, ds[len(ds)-1], stored
	}

	answer, _, stored := claim(map[string]store.SecretRef{"S": {Group: "G", Name: "S"}, "TOK": own}, false)
	if s := answer["secrets"].(map[string]any); s["S"] != "value-of-s" || s["TOK"] != "value-of-token" || len(s) != 2 {
		t.Fatalf("secrets %v", s)
	}
	if strings.Contains(stored, "value-of") {
		t.Fatalf("the stored message holds a secret: %s", stored)
	}
	answer, _, _ = claim(map[string]store.SecretRef{"S": {Group: "g", Name: "S"}}, true)
	if s := answer["secrets"].(map[string]any); len(s) != 0 || answer["variables"].(map[string]any)["P"] != "p" {
		t.Fatalf("a fork run's job got secrets %v, variables %v", s, answer["variables"])
	}

	for ref, want := range map[store.SecretRef]string{
		{Group: "gone", Name: "S"}: "secret variable 'X': variable group 'gone' does not exist",
		{Group: "g", Name: "Q"}:    "secret variable 'X': variable group 'g' has no secret variable 'Q'",
		{Group: "bad", Name: "S"}:  "secret variable 'X': the secrets of variable group 'bad' cannot be read",
		foreign:                    "secret variable 'X': the secret output login.token of this run cannot be found",
	} {
		answer, row, _ := claim(map[string]store.SecretRef{"X": ref}, false)
		if answer != nil || row.Result == nil || *row.Result != "Failed" || len(row.Issues) != 1 ||
			!strings.HasPrefix(row.Issues[0].Message, want) || strings.Contains(row.Issues[0].Message, "other-token") {
			t.Errorf("ref %+v: answer %v, dispatch %v %+v", ref, answer, row.Result, row.Issues)
		}
	}

	// A failed secret does not cost the agent the next queued job.
	f.dispatch(store.NewDispatch{RunID: &run, SecretRefs: map[string]store.SecretRef{"X": {Group: "gone", Name: "S"}},
		Message: map[string]any{"secrets": map[string]string{}}})
	next := f.dispatch(store.NewDispatch{RunID: &run, Message: map[string]any{"next": true}})
	msg, err := d.Claim(ctx, a.key, auth.Hash(a.secret))
	var got map[string]any
	if json.Unmarshal(msg, &got); err != nil || got["next"] != true {
		t.Fatalf("after a failed secret, claim %d gave %s, %v", next, msg, err)
	}
}
