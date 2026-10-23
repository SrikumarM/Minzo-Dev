// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"errors"
	"reflect"
	"testing"

	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
)

// TestParameters covers KTD12: the declarations at the head of a branch, required ones included,
// a missing branch as Prepare reports it, a bad declaration by its line, and ErrHost.
func TestParameters(t *testing.T) {
	f := newFixture(t)
	repo := f.host.Repo(t, "team/app")
	head := repo.Commit("main", "add", map[string]string{"pipeline.yml": `parameters:
  - name: target
    displayName: Target host
  - name: workers
    type: number
    values: [1, 2]
    default: 1
  - name: dryRun
    type: boolean
    default: true
pool: linux
steps:
  - script: echo ${{ parameters.target }}
`})
	repo.Commit("bad", "add", map[string]string{"pipeline.yml": "parameters:\n  - name: x\n    type: text\nsteps: []\n"})
	pl := f.pipeline(f.conn, "app", "team/app.git")

	got, err := f.c.Parameters(ctx, Request{Pipeline: pl, Branch: "main"})
	want := &Params{Branch: "refs/heads/main", SHA: head, Parameters: []Param{
		{Name: "target", DisplayName: "Target host", Type: "string", Values: []any{}, Required: true},
		{Name: "workers", DisplayName: "workers", Type: "number", Default: "1", Values: []any{"1", "2"}},
		{Name: "dryRun", DisplayName: "dryRun", Type: "boolean", Default: "true", Values: []any{}},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}

	missing, err := f.c.Parameters(ctx, Request{Pipeline: pl, Branch: "nosuch"})
	queued, _ := f.c.Prepare(ctx, Request{Pipeline: pl, Reason: "Manual", Branch: "nosuch"})
	if err != nil || len(missing.Diagnostics) != 1 || !reflect.DeepEqual(missing.Diagnostics, queued.Diagnostics) {
		t.Fatalf("missing branch: %+v, %v; queue says %v", missing, err, queued.Diagnostics)
	}

	bad, err := f.c.Parameters(ctx, Request{Pipeline: pl, Branch: "bad"})
	if err != nil || len(bad.Diagnostics) != 1 || bad.Diagnostics[0].File != "pipeline.yml" || bad.Diagnostics[0].Line != 3 {
		t.Fatalf("bad declaration: %+v, %v", bad, err)
	}

	down := f.pipeline(f.connection(store.Connection{Name: "down", Kind: gitprovider.GenericGit, URL: "https://127.0.0.1:1"}), "down", "team/app.git")
	if _, err := f.c.Parameters(ctx, Request{Pipeline: down}); !errors.Is(err, ErrHost) {
		t.Fatalf("unreachable host: err = %v", err)
	}
}
