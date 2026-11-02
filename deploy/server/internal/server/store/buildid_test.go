// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"strconv"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// The insert writes the run's id in place of the mark, in the build number, the name and the
// subject that follows the build number.
func TestCreateRunFillsBuildID(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	run, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, BuildNumber: "app-" + store.BuildIDMark,
		Name: "app-" + store.BuildIDMark + " Fix " + store.BuildIDMark, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(run.ID, 10)
	if run.BuildNumber != "app-"+id || run.Name != "app-"+id+" Fix "+id {
		t.Fatalf("build number %q, name %q, want the id %s in place of the mark", run.BuildNumber, run.Name, id)
	}
	plain, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, BuildNumber: "20261022.1", Name: "20261022.1", Reason: "Manual",
		SourceBranch: "refs/heads/dev"})
	if err != nil || plain.BuildNumber != "20261022.1" {
		t.Fatalf("a name without the mark: %q, %v", plain.BuildNumber, err)
	}
}
