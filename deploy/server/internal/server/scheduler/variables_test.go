// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/expr"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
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
			queued: map[string]string{"build.buildid": "999", "BUILD.SOURCEBRANCH": "refs/heads/evil"},
			want:   map[string]string{},
		},
		{
			name:     "a queue-time variable overrides a declared one but a name the pipeline never declared is dropped, not added to the job",
			settings: map[string]string{"declared": "settings"},
			queued:   map[string]string{"declared": "queued", "PIP_INDEX_URL": "https://attacker.example/simple"},
			want:     map[string]string{"declared": "queued"},
		},
		{
			name: "a group acts as its entries at its position, each secret as a marker (AE3)",
			scopes: [][]plan.Variable{append(planVars("X", "a"), plan.Variable{Group: "G"}), nil,
				planVars("X", "c")},
			want: map[string]string{"X": "c", "P": "p", "S": groupMarker("G", "S")},
		},
		{
			name:   "a later group entry beats an earlier value",
			scopes: [][]plan.Variable{append(planVars("X", "a"), plan.Variable{Group: "g"})},
			want:   map[string]string{"X": "b", "P": "p", "S": groupMarker("g", "S")},
		},
		{
			name:   "a missing group fails",
			scopes: [][]plan.Variable{{{Group: "missing"}}},
			err:    "variable group 'missing' does not exist",
		},
		{
			name:   "without an evaluator a missing group is skipped",
			scopes: [][]plan.Variable{{{Group: "missing"}}, planVars("x", "1")},
			noEval: true,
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
			groups := map[string]map[string]store.GroupVariable{"g": {"X": {Value: ptr("b")}, "P": {Value: ptr("p")}, "S": {IsSecret: true}}}
			got, err := mergeVariables(pre, c.settings, c.queued, c.scopes, groups, eval)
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

// refs returns the secret_refs of dispatch id as JSON text, "" for NULL.
func (f *fixture) refs(id int64) string {
	f.t.Helper()
	var refs *string
	if err := f.db.QueryRow(ctx, "SELECT secret_refs::text FROM dispatches WHERE id = $1", id).Scan(&refs); err != nil {
		f.t.Fatal(err)
	}
	if refs == nil {
		return ""
	}
	return *refs
}

// stored returns the stored job message of dispatch id as text.
func (f *fixture) stored(id int64) string {
	f.t.Helper()
	var msg string
	if err := f.db.QueryRow(ctx, "SELECT message::text FROM dispatches WHERE id = $1", id).Scan(&msg); err != nil {
		f.t.Fatal(err)
	}
	return msg
}

// group creates variable group name of project platform with vars, each "secret" value a secret.
func (f *fixture) group(name string, vars map[string]string) {
	f.t.Helper()
	g := store.VariableGroup{Project: "platform", Name: name, Variables: map[string]store.GroupVariable{}, Secrets: []byte("sealed")}
	for k, v := range vars {
		g.Variables[k] = store.GroupVariable{Value: &v}
		if v == "secret" {
			g.Variables[k] = store.GroupVariable{IsSecret: true}
		}
	}
	if _, err := store.CreateVariableGroup(ctx, f.db, g); err != nil {
		f.t.Fatal(err)
	}
}

// TestGroupSecrets covers R8, R10, R12, R13, AE4 and KTD5: a dispatch stores a group's plain values
// and the names of its secrets, never a secret or its marker, and only the groups of its scope.
func TestGroupSecrets(t *testing.T) {
	f := newFixture(t)
	f.group("g", map[string]string{"S": "secret", "P": "p1", "X": "b"})
	f.group("ci", map[string]string{"CI": "secret"})
	f.group("prod", map[string]string{"PROD": "secret"})
	a, b := job("A"), job("B")
	a.Variables = planVars("T", "$[ variables.S ]")
	b.Variables = planVars("X", "c", "S", "plain")
	build := stage("Build", nil, a, b)
	build.Variables = []plan.Variable{{Group: "ci"}}
	deploy := stage("Deploy", nil, job("D"))
	deploy.Variables = []plan.Variable{{Group: "prod"}}
	p := newPlan(build, deploy)
	p.Variables = append(planVars("X", "a"), plan.Variable{Group: "g"})
	run := f.newRun(p)
	f.reconcile(run.ID)

	for name, want := range map[string]struct{ vars, refs string }{
		"A": {`X=b P=p1`, `{"S": {"name": "S", "group": "g"}, "T": {"name": "S", "group": "g"}, "CI": {"name": "CI", "group": "ci"}}`},
		"B": {`X=c P=p1 S=plain`, `{"CI": {"name": "CI", "group": "ci"}}`},
		"D": {`X=b P=p1`, `{"S": {"name": "S", "group": "g"}, "PROD": {"name": "PROD", "group": "prod"}}`},
	} {
		d := f.dispatchOf(run.ID, f.instance(run.ID, name, "").ID)[0]
		vars := f.variables(d.ID)
		for _, kv := range strings.Fields(want.vars) {
			k, v, _ := strings.Cut(kv, "=")
			if vars[k] != v {
				t.Errorf("job %s: %s = %q, want %q", name, k, vars[k], v)
			}
		}
		if _, ok := vars["T"]; ok || name != "B" && vars["S"] != "" {
			t.Errorf("job %s: variables %v hold a secret", name, vars)
		}
		var got, wantRefs any
		json.Unmarshal([]byte(f.refs(d.ID)), &got)
		json.Unmarshal([]byte(want.refs), &wantRefs)
		if !reflect.DeepEqual(got, wantRefs) {
			t.Errorf("job %s: secret_refs %s, want %s", name, f.refs(d.ID), want.refs)
		}
		if msg := f.stored(d.ID); strings.Contains(msg, `\u0000`) {
			t.Errorf("job %s: stored message %s", name, msg)
		}
	}

	plain := f.newRun(newPlan(stage("Build", nil, job("A"))))
	f.reconcile(plain.ID)
	if refs := f.refs(f.dispatches(plain.ID)[0].ID); refs != "" {
		t.Fatalf("a run without groups stored secret_refs %s", refs)
	}
}

// TestGroupFailures covers R11 and KTD6: a missing group or a secret inside a longer value fails
// the instance with an issue and the reconcile commits; a condition sees no missing group; a
// server job's macro leaves a secret as written.
func TestGroupFailures(t *testing.T) {
	f := newFixture(t)
	f.group("g", map[string]string{"S": "secret"})
	gone := job("Gone")
	gone.Condition = "and(succeeded(), eq(variables['Q'], ''))"
	gone.Variables = []plan.Variable{{Group: "gone"}}
	format, upper := job("Format"), job("Upper")
	format.Variables = planVars("Y", "$[ format('{0}-x', variables.S) ]")
	upper.Variables = planVars("Y", "$[ upper(variables.S) ]")
	compare, count := job("Compare"), job("Count")
	compare.Variables = planVars("Y", "$[ gt(1, variables.S) ]")
	count.Variables = planVars("Y", "$[ counter(variables.S, 0) ]")
	p := newPlan(stage("Build", nil, gone, format, upper, compare, count))
	p.Variables = []plan.Variable{{Group: "g"}}
	run := f.newRun(p)
	f.reconcile(run.ID)
	f.wantFailed(f.instance(run.ID, "Gone", ""), "variable group 'gone' does not exist")
	f.wantFailed(f.instance(run.ID, "Format", ""), "variable 'Y': map a secret variable as a whole value")
	f.wantFailed(f.instance(run.ID, "Upper", ""), "variable 'Y': map a secret variable as a whole value")
	f.wantFailed(f.instance(run.ID, "Compare", ""), "")
	f.wantFailed(f.instance(run.ID, "Count", ""), "counter: the prefix must not be a secret variable")

	p = newPlan(stage("Pause", nil, serverJob("Settle", 0, waitStep("$(S)"))))
	p.Variables = []plan.Variable{{Group: "g"}}
	run = f.newRun(p)
	f.reconcile(run.ID)
	j, steps := f.serverJobOf(run.ID)
	state, _ := json.Marshal(steps)
	if !strings.Contains(string(state)+fmt.Sprint(j.Issues), "$(S)") || strings.Contains(string(j.ServerState), `\u0000`) {
		t.Fatalf("server state %s, issues %v", j.ServerState, j.Issues)
	}
}

// TestSecretOutputRefs covers R12 and KTD7: a dependent job that maps a secret output gets a ref to
// it, in any letter case, and a job that does not map it gets none.
func TestSecretOutputRefs(t *testing.T) {
	f := newFixture(t)
	agent := f.agent(f.pool, "a1")
	use, other := job("Use", "Login"), job("Other", "Login")
	use.Variables = planVars("TOK", "$[ dependencies.Login.outputs['login.Token'] ]")
	run := f.newRun(newPlan(stage("Build", nil, job("Login"), use, other)))
	f.reconcile(run.ID)
	login := f.dispatchOf(run.ID, f.instance(run.ID, "Login", "").ID)[0]
	if _, err := f.db.Exec(ctx, `INSERT INTO run_variables (dispatch_id, step_name, name, run_id, is_output, sealed)
		VALUES ($1, 'login', 'token', $2, true, 'sealed')`, login.ID, run.ID); err != nil {
		t.Fatal(err)
	}
	f.report(login.ID, agent, protocol.Succeeded, nil)
	f.reconcile(run.ID)
	d := f.dispatchOf(run.ID, f.instance(run.ID, "Use", "").ID)[0]
	if want := fmt.Sprintf(`{"TOK": {"name": "token", "step": "login", "dispatch": %d}}`, login.ID); f.refs(d.ID) != want {
		t.Fatalf("secret_refs %s, want %s", f.refs(d.ID), want)
	}
	if _, ok := f.variables(d.ID)["TOK"]; ok {
		t.Fatal("the message holds the output")
	}
	if refs := f.refs(f.dispatchOf(run.ID, f.instance(run.ID, "Other", "").ID)[0].ID); refs != "" {
		t.Fatalf("a job that maps no output got secret_refs %s", refs)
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
		// "custom" is declared nowhere in this pipeline, so it must not reach the job: a queue-time
		// variable may override a value the pipeline declares, never introduce a new name.
		r.Variables = map[string]string{"build.buildid": "999", "custom": "c"}
	})
	f.reconcile(run.ID)
	j := f.instance(run.ID, "Compile", "")
	v := f.variables(f.dispatchOf(run.ID, j.ID)[0].ID)
	id := strconv.FormatInt(run.ID, 10)
	for name, want := range map[string]string{"Build.BuildId": id, "Build.BuildNumber": "20261022.1", "System.PlanId": id,
		"System.JobId": strconv.FormatInt(j.ID, 10), "System.JobAttempt": "1", "System.JobName": "Compile",
		"System.StageName": "Build", "System.StageAttempt": "1", "Build.SourceBranch": "refs/heads/main",
		"Build.Repository.Name": "platform/app"} {
		if v[name] != want {
			t.Errorf("%s = %q, want %q", name, v[name], want)
		}
	}
	if _, ok := v["custom"]; ok {
		t.Error("an undeclared queue-time variable reached the job")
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
