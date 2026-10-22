// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"maps"
	"strconv"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/expr"
	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

// planVars returns the plan variables of name-value pairs; a value "$[ x ]" is a runtime one.
func planVars(pairs ...string) []plan.Variable {
	var out []plan.Variable
	for i := 0; i < len(pairs); i += 2 {
		v := pairs[i+1]
		out = append(out, plan.Variable{Name: pairs[i], Value: &v, Runtime: strings.HasPrefix(v, "$[")})
	}
	return out
}

// flat returns vars as a map.
func flat(o *expr.Object) map[string]string {
	out := map[string]string{}
	for i, k := range o.Keys() {
		out[k], _ = expr.ToString(o.Values()[i])
	}
	return out
}

func TestMergeVariables(t *testing.T) {
	pre := map[string]string{"Build.BuildId": "1", "Build.SourceBranch": "refs/heads/main"}
	for _, c := range []struct {
		name     string
		settings map[string]string
		queued   map[string]string
		scopes   [][]plan.Variable // root, stage, job, leg
		noEval   bool
		want     map[string]string
		err      string
	}{
		{
			name:     "each scope beats the one below it",
			settings: map[string]string{"a": "settings", "b": "settings", "c": "settings", "d": "settings", "e": "settings", "f": "settings"},
			queued:   map[string]string{"b": "queued", "c": "queued", "d": "queued", "e": "queued", "f": "queued"},
			scopes: [][]plan.Variable{planVars("c", "root", "d", "root", "e", "root", "f", "root"), planVars("d", "stage", "e", "stage", "f", "stage"),
				planVars("e", "job", "f", "job"), planVars("f", "leg")},
			want: map[string]string{"a": "settings", "b": "queued", "c": "root", "d": "stage", "e": "job", "f": "leg"},
		},
		{
			name:   "a user value never replaces a predefined one, in any letter case",
			queued: map[string]string{"build.buildid": "999", "BUILD.SOURCEBRANCH": "refs/heads/evil", "custom": "c"},
			want:   map[string]string{"custom": "c"},
		},
		{
			name:   "group entries wait for variable groups",
			scopes: [][]plan.Variable{{{Group: "secrets"}}, planVars("x", "1")},
			want:   map[string]string{"x": "1"},
		},
		{
			name: "a $[ ] value is evaluated where it is declared, with the variables so far",
			scopes: [][]plan.Variable{planVars("c", "root", "rt", "$[ format('{0}!', variables.c) ]", "id", "$[ variables['build.buildid'] ]"),
				planVars("c", "job")},
			want: map[string]string{"c": "job", "rt": "root!", "id": "1"},
		},
		{
			name:   "without an evaluator a $[ ] value is left out",
			scopes: [][]plan.Variable{planVars("x", "1", "rt", "$[ variables.x ]")},
			noEval: true,
			want:   map[string]string{"x": "1"},
		},
		{
			name:   "a $[ ] value that cannot be evaluated fails",
			scopes: [][]plan.Variable{planVars("bad", "$[ eq(1) ]")},
			err:    "variable 'bad' cannot be evaluated",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			eval := (&condition{}).text
			if c.noEval {
				eval = nil
			}
			got, err := mergeVariables(pre, []map[string]string{c.settings, c.queued}, c.scopes, eval)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("err = %v, want %q", err, c.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := maps.Clone(pre)
			maps.Copy(want, c.want)
			if g := flat(got); !maps.Equal(g, want) {
				t.Fatalf("variables %v, want %v", g, want)
			}
		})
	}
}

func TestDependencyOutputsInVariables(t *testing.T) {
	f := newFixture(t)
	agent := f.agent(f.pool, "a1")
	release := job("Release", "Version")
	release.Variables = planVars("semver", "$[ dependencies.Version.outputs['calc.semver'] ]")
	deploy := stage("Deploy", []string{"Build"}, job("Show"))
	deploy.Variables = planVars("pkg", "$[ stageDependencies.Build.Version.outputs['calc.semver'] ]")
	run := f.newRun(newPlan(stage("Build", nil, job("Version"), release), deploy))

	f.reconcile(run.ID)
	version := f.dispatchOf(run.ID, f.instance(run.ID, "Version", "").ID)
	f.report(version[0].ID, agent, protocol.Succeeded, map[string]string{"calc.semver": "1.4.2"})
	f.reconcile(run.ID)
	ds := f.dispatchOf(run.ID, f.instance(run.ID, "Release", "").ID)
	if len(ds) != 1 {
		t.Fatalf("Release has %d dispatches", len(ds))
	}
	if got := f.variables(ds[0].ID)["semver"]; got != "1.4.2" {
		t.Fatalf("semver = %q, want the output of Version", got)
	}
	f.report(ds[0].ID, agent, protocol.Succeeded, nil)
	f.reconcile(run.ID)
	ds = f.dispatchOf(run.ID, f.instance(run.ID, "Show", "").ID)
	if len(ds) != 1 {
		t.Fatalf("Show has %d dispatches", len(ds))
	}
	if got := f.variables(ds[0].ID)["pkg"]; got != "1.4.2" {
		t.Fatalf("pkg = %q, want the output of Build.Version", got)
	}
}

func TestPredefinedVariables(t *testing.T) {
	f := newFixture(t)
	run := f.newRun(newPlan(stage("Build", nil, job("Compile"))), func(r *store.NewRun) {
		r.Variables = map[string]string{"build.buildid": "999", "custom": "c"}
	})
	f.reconcile(run.ID)
	j := f.instance(run.ID, "Compile", "")
	v := f.variables(f.dispatchOf(run.ID, j.ID)[0].ID)
	id := strconv.FormatInt(run.ID, 10)
	for name, want := range map[string]string{"Build.BuildId": id, "Build.BuildNumber": "20261022.1", "System.PlanId": id,
		"System.JobId": strconv.FormatInt(j.ID, 10), "System.JobAttempt": "1", "System.JobName": "Compile",
		"System.StageName": "Build", "System.StageAttempt": "1", "Build.SourceBranch": "refs/heads/main",
		"Build.Repository.Name": "platform/app", "custom": "c"} {
		if v[name] != want {
			t.Errorf("%s = %q, want %q", name, v[name], want)
		}
	}
	for name := range v {
		if strings.EqualFold(name, "Build.BuildId") && name != "Build.BuildId" {
			t.Errorf("the queue-time %s reached the job", name)
		}
	}
	if _, ok := v["System.JobPositionInPhase"]; ok {
		t.Error("a plain job has System.JobPositionInPhase")
	}
}

// A condition sees the pipeline-settings variables and the predefined values that need the
// pipeline's repository and connection rows (R4), not only the run's own row.
func TestConditionSeesRunVariables(t *testing.T) {
	f := newFixture(t)
	if _, err := f.db.Exec(ctx, `UPDATE pipelines SET variables = '{"deploy": "yes"}' WHERE id = $1`, f.pipeline.ID); err != nil {
		t.Fatal(err)
	}
	gated := job("Gated")
	gated.Condition = "and(eq(variables['deploy'], 'yes'), eq(variables['Build.Repository.Name'], 'platform/app'))"
	off := job("Off")
	off.Condition = "eq(variables['deploy'], 'no')"
	run := f.newRun(newPlan(stage("Build", nil, gated, off)))
	f.reconcile(run.ID)
	if j := f.instance(run.ID, "Gated", ""); j.Status != "running" {
		t.Fatalf("Gated is %s %v, want running", j.Status, j.Result)
	}
	if j := f.instance(run.ID, "Off", ""); j.Result == nil || *j.Result != protocol.Skipped {
		t.Fatalf("Off is %s %v, want Skipped", j.Status, j.Result)
	}
}

func TestCounter(t *testing.T) {
	f := newFixture(t)
	m := job("Matrix")
	m.Strategy = &plan.Strategy{Matrix: []plan.Leg{{Name: "a"}, {Name: "b"}}}
	p := newPlan(stage("Build", nil, job("Plain"), m))
	p.Variables = planVars("v", "$[ counter('v', 100) ]")
	for _, want := range []string{"100", "101"} {
		run := f.newRun(p)
		f.reconcile(run.ID)
		ds := f.dispatches(run.ID)
		if len(ds) != 3 {
			t.Fatalf("%d dispatches, want 3", len(ds))
		}
		for _, d := range ds {
			if got := f.variables(d.ID)["v"]; got != want {
				t.Errorf("run %d dispatch %d: v = %q, want %s", run.Number, d.ID, got, want)
			}
		}
	}
}
