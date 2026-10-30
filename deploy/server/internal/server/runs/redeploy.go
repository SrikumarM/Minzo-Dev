// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// NotRedeployable is a source run that breaks a redeploy rule (R19, R25); the API answers 409
// with its message.
type NotRedeployable struct{ msg string }

func (e *NotRedeployable) Error() string { return e.msg }

func refuse(src store.Run, format string, args ...any) error {
	return &NotRedeployable{fmt.Sprintf("run %d cannot be redeployed: ", src.ID) + fmt.Sprintf(format, args...)}
}

// RewriteForRedeploy returns a copy of p that runs only what a redeploy deploys (R22, ADR 0005):
// deployment jobs, without checkout of self in any hook, in the stages that still hold a job. A
// dependsOn on a stage or job that is gone is replaced by what that one depended on, so the order
// the remaining ones ran in stays. p is not changed. It fails when no deployment job remains.
func RewriteForRedeploy(p *plan.Plan) (*plan.Plan, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	var out plan.Plan
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	stageDeps := map[string][]string{}
	for _, st := range out.Stages {
		stageDeps[st.Name] = st.DependsOn
	}
	stages := out.Stages[:0]
	for _, st := range out.Stages {
		jobDeps := map[string][]string{}
		for _, j := range st.Jobs {
			jobDeps[j.Name] = j.DependsOn
		}
		jobs := st.Jobs[:0]
		for _, j := range st.Jobs {
			if j.Kind != plan.KindDeployment {
				continue
			}
			if j.Deployment != nil {
				for _, h := range j.Deployment.Hooks {
					h.Steps = slices.DeleteFunc(h.Steps, func(s *plan.Step) bool {
						return s.Kind == plan.StepCheckout && s.Repository == "self"
					})
				}
			}
			jobs = append(jobs, j)
		}
		if len(jobs) == 0 {
			continue
		}
		names := map[string]bool{}
		for _, j := range jobs {
			names[j.Name] = true
		}
		for _, j := range jobs {
			j.DependsOn = reach(j.DependsOn, jobDeps, names)
		}
		st.Jobs = jobs
		stages = append(stages, st)
	}
	if len(stages) == 0 {
		return nil, errors.New("it has no deployment job")
	}
	names := map[string]bool{}
	for _, st := range stages {
		names[st.Name] = true
	}
	for _, st := range stages {
		st.DependsOn = reach(st.DependsOn, stageDeps, names)
	}
	out.Stages = stages
	return &out, nil
}

// reach returns the names in names that deps reach: each dep in names, and for a dep that is not,
// what it depended on in orig, transitively. Never nil.
func reach(deps []string, orig map[string][]string, names map[string]bool) []string {
	out := []string{}
	seen := map[string]bool{}
	var walk func([]string)
	walk = func(ds []string) {
		for _, d := range ds {
			if seen[d] {
				continue
			}
			seen[d] = true
			if names[d] {
				out = append(out, d)
			} else {
				walk(orig[d])
			}
		}
	}
	walk(deps)
	return out
}

// Redeploy is a redeploy run ready for CreateRedeploy.
type Redeploy struct {
	src          store.Run
	user         *store.User
	plan         *plan.Plan
	name         Name
	requestedFor string
	locks        []int64 // the source and the runs its pipeline resources pinned, in id order
}

// PrepareRedeploy checks the source run's preconditions on a snapshot, rewrites its Plan, and makes
// sure each repository the remaining checkouts name still has its pinned commit on the mirror,
// fetching it when needed (R25). Git work runs here, outside any transaction. A *NotRedeployable
// names a broken rule.
func (c *Creator) PrepareRedeploy(ctx context.Context, src store.Run, user *store.User) (*Redeploy, error) {
	pins := pinnedRuns(src)
	if err := redeployable(ctx, c.DB, src, pins); err != nil {
		return nil, err
	}
	var p plan.Plan
	if err := json.Unmarshal(src.Plan, &p); err != nil {
		return nil, err
	}
	rewritten, err := RewriteForRedeploy(&p)
	if err != nil {
		return nil, refuse(src, "%v", err)
	}
	if err := c.ensureCheckouts(ctx, src, rewritten); err != nil {
		return nil, err
	}
	pl, err := store.PipelineByID(ctx, c.DB, src.PipelineID)
	if err != nil {
		return nil, err
	}
	conn, err := store.ConnectionByID(ctx, c.DB, pl.ConnectionID)
	if err != nil {
		return nil, err
	}
	run := src
	run.Reason, run.RedeployOfRunID = "Redeploy", &src.ID
	if user != nil {
		run.RequestedFor = cmp.Or(user.DisplayName, user.Username)
	}
	// The build number is the stored name format evaluated again, as for a new run (R28).
	name, err := ExpandName(rewritten.Name, c.clock(), Predefined(run, pl, conn, c.PublicURL))
	if err != nil {
		return nil, refuse(src, "name: %v", err)
	}
	ids := append([]int64{src.ID}, pins...)
	slices.Sort(ids)
	return &Redeploy{src: src, user: user, plan: rewritten, name: name, requestedFor: run.RequestedFor, locks: slices.Compact(ids)}, nil
}

// ensureCheckouts fetches, when the mirror lacks it, the commit the source run pinned for each
// repository a checkout of p names.
func (c *Creator) ensureCheckouts(ctx context.Context, src store.Run, p *plan.Plan) error {
	var res map[string]repoEntry
	if err := json.Unmarshal(src.Resources, &res); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, st := range p.Stages {
		for _, j := range st.Jobs {
			if j.Deployment == nil {
				continue
			}
			for _, h := range j.Deployment.Hooks {
				for _, s := range h.Steps {
					if s.Kind != plan.StepCheckout || s.Repository == "none" || seen[s.Repository] {
						continue
					}
					seen[s.Repository] = true
					e, ok := res[s.Repository]
					if !ok || e.Repository == 0 {
						return refuse(src, "repository '%s' was not pinned by the run", s.Repository)
					}
					if err := c.ensureCommit(ctx, e); err != nil {
						return refuse(src, "the commit %s of repository '%s' can no longer be fetched: %v", e.SHA, s.Repository, err)
					}
				}
			}
		}
	}
	return nil
}

func (c *Creator) ensureCommit(ctx context.Context, e repoEntry) error {
	repo, err := store.RepositoryByID(ctx, c.DB, e.Repository)
	if err != nil {
		return err
	}
	conn, err := store.ConnectionByID(ctx, c.DB, repo.ConnectionID)
	if err != nil {
		return err
	}
	remote, err := gitprovider.RemoteOf(c.Sealer, conn, repo.Path)
	if err != nil {
		return err
	}
	return c.Mirrors.Mirror(repo.ID, remote).EnsureCommit(ctx, e.SHA, nil)
}

// pinnedRuns returns the runs src's pipeline resources pinned.
func pinnedRuns(src store.Run) []int64 {
	var out []int64
	for _, e := range PipelineEntries(src.Resources) {
		if e.Run != 0 {
			out = append(out, e.Run)
		}
	}
	return out
}

// redeployable checks the rules of R19 that the database decides, reading src and the artifacts of
// src and of the pinned runs.
func redeployable(ctx context.Context, db store.DB, src store.Run, pins []int64) error {
	switch {
	case src.RedeployOfRunID != nil:
		return refuse(src, "it is a redeploy of run %d; redeploy run %d", *src.RedeployOfRunID, *src.RedeployOfRunID)
	case src.Status != "completed":
		return refuse(src, "it has not finished (Succeeded required)")
	case src.Result == nil || *src.Result != "Succeeded":
		return refuse(src, "result is %s (Succeeded required)", cmp.Or(deref(src.Result), "none"))
	case src.PullRequest != nil:
		return refuse(src, "it is a pull request run")
	}
	var v struct {
		PlanVersion int `json:"planVersion"`
	}
	if err := json.Unmarshal(src.Plan, &v); err != nil || v.PlanVersion != plan.Version {
		return refuse(src, "its Plan has version %d, which this server cannot rewrite", v.PlanVersion)
	}
	for _, id := range pins {
		if _, err := store.RunByID(ctx, db, id); errors.Is(err, store.ErrNotFound) {
			return refuse(src, "run %d, which its pipeline resources pinned, was deleted with its pipeline", id)
		} else if err != nil {
			return err
		}
	}
	n := 0
	for _, id := range append([]int64{src.ID}, pins...) {
		arts, err := store.RunArtifacts(ctx, db, id)
		if err != nil {
			return err
		}
		for _, a := range arts {
			if a.PrunedAt != nil {
				return refuse(src, "artifact '%s' of run %d was pruned by retention", a.Name, id)
			}
		}
		n += len(arts)
	}
	if n == 0 {
		return refuse(src, "it has no artifacts, and neither have the runs its pipeline resources pinned")
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// CreateRedeploy creates r's run in tx (KTD9). It locks the source run and the runs its pipeline
// resources pinned, the rows retention locks before it prunes, checks the rules again in statements
// after those locks, then names and inserts the run like Create, and writes the run.redeploy audit
// row. The run takes no part in its commit's git status (R29).
func CreateRedeploy(ctx context.Context, tx pgx.Tx, r *Redeploy) (store.Run, error) {
	var src store.Run
	for _, id := range r.locks {
		locked, err := store.LockRun(ctx, tx, id)
		if errors.Is(err, store.ErrNotFound) && id != r.src.ID {
			return store.Run{}, refuse(r.src, "run %d, which its pipeline resources pinned, was deleted with its pipeline", id)
		}
		if err != nil {
			return store.Run{}, err
		}
		if id == r.src.ID {
			src = locked
		}
	}
	if err := redeployable(ctx, tx, src, pinnedRuns(src)); err != nil {
		return store.Run{}, err
	}
	id := src.PipelineID
	number, err := nextBuildNumber(ctx, tx, id, r.name)
	if err != nil {
		return store.Run{}, err
	}
	nr := store.NewRun{PipelineID: id, BuildNumber: number, Name: displayName(number, strings.TrimPrefix(src.Name, src.BuildNumber)),
		Reason: "Redeploy", SourceBranch: src.SourceBranch, SourceSHA: src.SourceSHA, Resources: src.Resources,
		Parameters: src.Parameters, Variables: src.Variables, Plan: r.plan, RequestedFor: r.requestedFor,
		RedeployOfRunID: src.ID}
	if r.user != nil {
		nr.RequestedByUserID = r.user.ID
	}
	run, err := store.CreateRun(ctx, tx, nr)
	if err != nil || r.user == nil {
		return run, err
	}
	return run, store.Audit(ctx, tx, store.Event{ActorID: r.user.ID, Action: "run.redeploy", TargetType: "run",
		TargetID: strconv.FormatInt(run.ID, 10), Data: map[string]any{"project": run.Project, "pipeline": run.Pipeline,
			"number": run.Number, "buildNumber": run.BuildNumber, "redeployOfRunId": src.ID}})
}
