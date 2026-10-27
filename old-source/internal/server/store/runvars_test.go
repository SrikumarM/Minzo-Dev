// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// TestSetRunVariables covers R30: case variants of one name are one row with the dispatch's run,
// and the name and count limits are refusals, not database errors.
func TestSetRunVariables(t *testing.T) {
	pool := storetest.New(t)
	run, _ := runWithJob(t, pool, "job")
	k := reporting(t, pool, &run.ID, 1)
	if err := store.SetRunVariables(ctx, pool, k, []store.RunVariable{{StepName: "login", Name: "Token", Sealed: []byte("a")}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetRunVariables(ctx, pool, k, []store.RunVariable{{StepName: "login", Name: "TOKEN", IsOutput: true, Sealed: []byte("b")},
		{StepName: "login", Name: "token", IsOutput: true, Sealed: []byte("c")}}); err != nil {
		t.Fatal(err)
	}
	var n int
	var name, sealed string
	var runID int64
	var output bool
	if err := pool.QueryRow(ctx, `SELECT count(*) OVER (), name, convert_from(sealed, 'UTF8'), run_id, is_output FROM run_variables WHERE dispatch_id = $1`,
		k.Dispatch).Scan(&n, &name, &sealed, &runID, &output); err != nil {
		t.Fatal(err)
	}
	if n != 1 || name != "token" || sealed != "c" || runID != run.ID || !output {
		t.Fatalf("rows %d, %q %q run %d output %v", n, name, sealed, runID, output)
	}

	for _, v := range []store.RunVariable{{Name: strings.Repeat("x", 257)}, {StepName: strings.Repeat("s", 257), Name: "x"}, {Name: ""}} {
		if err := store.SetRunVariables(ctx, pool, k, []store.RunVariable{v}); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("name %d, step %d: err = %v", len(v.Name), len(v.StepName), err)
		}
	}

	var many []store.RunVariable
	for i := range protocol.MaxVariables - 1 {
		many = append(many, store.RunVariable{StepName: "s", Name: fmt.Sprint("v", i), Sealed: []byte{1}})
	}
	if err := store.SetRunVariables(ctx, pool, k, many); err != nil {
		t.Fatalf("up to the cap: %v", err)
	}
	if err := store.SetRunVariables(ctx, pool, k, []store.RunVariable{{StepName: "s", Name: "one-more", Sealed: []byte{1}}}); !errors.Is(err, store.ErrTooLarge) {
		t.Fatalf("variable %d: %v", protocol.MaxVariables+1, err)
	}
	if err := store.SetRunVariables(ctx, pool, k, many[:1]); err != nil {
		t.Fatalf("set again at the cap: %v", err)
	}
}
