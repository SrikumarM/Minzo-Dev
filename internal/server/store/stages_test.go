// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"slices"
	"strconv"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

func TestStages(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "dev.tan")
	run, err := createRun(t, pool, store.NewRun{PipelineID: runPipeline(t, pool).ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateStages(ctx, pool, run.ID, []string{"Build", "Deploy", "Smoke"}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateStages(ctx, pool, run.ID, []string{"Build"}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second create of a stage: err = %v", err)
	}
	stages, err := store.StagesOfRun(ctx, pool, run.ID)
	names := []string{}
	for i, s := range stages {
		if s.Position != i || s.Status != "pending" || s.Result != nil || s.WaitingReason != "" {
			t.Errorf("stage %+v", s)
		}
		names = append(names, s.Name)
	}
	if err != nil || !slices.Equal(names, []string{"Build", "Deploy", "Smoke"}) {
		t.Fatalf("stages %v, %v", names, err)
	}

	now, _ := store.Now(ctx, pool)
	build, deploy, smoke := stages[0], stages[1], stages[2]
	build.Status, build.Result, build.StartedAt, build.FinishedAt = "completed", ptr(protocol.Succeeded), &now, &now
	deploy.Status, deploy.WaitingReason = "waiting", "manual"
	smoke.Status, smoke.StartedAt = "running", &now
	for _, s := range []store.RunStage{build, deploy, smoke} {
		if err := store.SetStage(ctx, pool, s); err != nil {
			t.Fatal(err)
		}
	}
	stages, _ = store.StagesOfRun(ctx, pool, run.ID)
	if s := stages[0]; s.Status != "completed" || *s.Result != protocol.Succeeded || !s.FinishedAt.Equal(now) {
		t.Fatalf("build %+v", s)
	}
	if s := stages[1]; s.Status != "waiting" || s.WaitingReason != "manual" {
		t.Fatalf("deploy %+v", s)
	}
	if err := store.SetStage(ctx, pool, store.RunStage{ID: 999, Status: "pending"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing stage: err = %v", err)
	}

	// Only a waiting stage starts; starting it wakes the scheduler.
	l := listenRuns(t, pool)
	for name, want := range map[string]error{"Smoke": store.ErrConflict, "Missing": store.ErrNotFound} {
		if _, err := store.StartManualStage(ctx, pool, run.ID, name, u.ID); !errors.Is(err, want) {
			t.Errorf("start %s: err = %v, want %v", name, err, want)
		}
	}
	s, err := store.StartManualStage(ctx, pool, run.ID, "Deploy", u.ID)
	if err != nil || s.ID != deploy.ID || s.StartedByUserID == nil || *s.StartedByUserID != u.ID || s.Status != "waiting" {
		t.Fatalf("started %+v, %v", s, err)
	}
	expectWake(t, l, "manual stage start", strconv.FormatInt(run.ID, 10))
	if _, err := store.StartManualStage(ctx, pool, run.ID, "Deploy", u.ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second start: err = %v", err)
	}

	// A stage that waits for an approval names its environment, and no user can start it (KTD13).
	env := mustEnvironment(t, pool, "platform", "production").ID
	smoke.Status, smoke.WaitingReason, smoke.WaitingEnvironmentID, smoke.StartedAt = "waiting", "approval", &env, nil
	if err := store.SetStage(ctx, pool, smoke); err != nil {
		t.Fatal(err)
	}
	if stages, _ = store.StagesOfRun(ctx, pool, run.ID); stages[2].WaitingEnvironmentID == nil || *stages[2].WaitingEnvironmentID != env {
		t.Fatalf("smoke %+v", stages[2])
	}
	if _, err := store.StartManualStage(ctx, pool, run.ID, "Smoke", u.ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("start of a stage waiting for approval: err = %v", err)
	}
}
