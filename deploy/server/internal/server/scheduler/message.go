// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/batikair/pipelines/internal/pipeline/expr"
	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

// jobMessage is the stored part of the JobMessage of docs/api/agent-protocol.md (KTD7); the claim
// adds the envelope and fills secrets from the dispatch's secret refs, and connections from its
// connection refs, never for a fork run's (R12, R14, R25, R27); the stored connections stay empty.
type jobMessage struct {
	Run          messageRun        `json:"run"`
	Job          messageJob        `json:"job"`
	Variables    map[string]string `json:"variables"`
	ReadOnly     []string          `json:"readOnlyVariables,omitempty"` // names task.setvariable refuses (R44)
	Secrets      map[string]string `json:"secrets"`
	Repositories []repository      `json:"repositories"`
	Container    any               `json:"container"`
	Services     map[string]any    `json:"services"`
	Connections  map[string]any    `json:"connections"`
	Steps        []map[string]any  `json:"steps"`

	// PipelineResources are the run's pipeline resource aliases, whose folders a download refuses
	// as an artifact's destination (R40).
	PipelineResources []string `json:"pipelineResources"`

	// Targets are the containers step targets name besides the job container, by alias (ADR 0030).
	Targets map[string]*protocol.Container `json:"targets,omitempty"`
}

type messageRun struct {
	ID          int64  `json:"id"`
	BuildNumber string `json:"buildNumber"`
	IsRedeploy  bool   `json:"isRedeploy"`
	Reason      string `json:"reason"`
	Attempt     int    `json:"attempt"` // 1, then one more per rerun of the run (ADR 0026)
}

// messageJob names the job. job.cycle is not sent: the agent derives Strategy.CycleName from each
// step's hook (R21).
type messageJob struct {
	Name        string              `json:"name"`
	Kind        string              `json:"kind"`
	DisplayName string              `json:"displayName"`
	Pool        string              `json:"pool"` // the name of the pool the job runs in, for the agent's Initialize job log
	Hooks       []string            `json:"hooks,omitempty"`
	Strategy    string              `json:"strategy,omitempty"`
	Environment *messageEnvironment `json:"environment,omitempty"`
	Workspace   *plan.Workspace     `json:"workspace,omitempty"`
}

type messageEnvironment struct {
	Name         string `json:"name"`
	ResourceName string `json:"resourceName,omitempty"`
}

// repository is a repository the job may check out through the git proxy (ADR 0002).
type repository struct {
	Alias string `json:"alias"`
	URL   string `json:"url"`
	SHA   string `json:"sha"`
	Ref   string `json:"ref"`
	Name  string `json:"name"`
}

// dispatch queues d for instance in and stores its job message in the same transaction (KTD7). d
// is inserted first, because the message's repository URLs carry its id. vars are the instance's
// variables; each secret marker among them moves to d.SecretRefs, so neither a secret nor its
// marker is stored in the message (KTD5, R13). The connections the steps it runs name go to
// d.ConnectionRefs (R25). hooks and d.TargetName are as for jobMessage. A fork run's dispatch
// carries its stage's environments for the claim's fork rule (KTD10).
// ErrConflict as store.CreateDispatch.
func (rc *runCtx) dispatch(ctx context.Context, in *instance, d store.NewDispatch, vars map[string]string, hooks []string) (int64, error) {
	run := rc.run.ID
	d.RunID, d.JobID = &run, &in.ID
	vars = maps.Clone(vars)
	for k, v := range vars {
		if ref, ok := secretRefOf(v); ok {
			if d.SecretRefs == nil {
				d.SecretRefs = map[string]store.SecretRef{}
			}
			d.SecretRefs[k] = ref
			delete(vars, k)
		}
	}
	steps := jobSteps(in.job, hooks)
	d.ConnectionRefs = rc.connectionRefs(steps, vars)
	// The registry connections of the containers the job starts reach the claim like step inputs.
	ctrs := rc.containers(in.job, steps, vars)
	for _, c := range append(append(slices.Collect(maps.Values(ctrs.services)), slices.Collect(maps.Values(ctrs.targets))...), ctrs.job) {
		if c != nil && c.Endpoint != "" && !strings.Contains(c.Endpoint, "$(") {
			if d.ConnectionRefs == nil {
				d.ConnectionRefs = map[string]string{}
			}
			d.ConnectionRefs[c.Endpoint] = "registry"
		}
	}
	var err error
	if d.ForkEnvironments, err = rc.forkEnvironments(ctx, in); err != nil {
		return 0, err
	}
	id, err := store.CreateDispatch(ctx, rc.tx, d)
	if err != nil {
		return 0, err
	}
	msg := rc.message(in, id, vars, hooks, d.TargetName, ctrs)
	if msg.Job.Pool, err = store.PoolNameByID(ctx, rc.tx, d.PoolID); err != nil {
		return 0, err
	}
	return id, store.SetDispatchMessage(ctx, rc.tx, id, msg)
}

// jobSteps are the steps a dispatch of j runs: the job's, or for a deployment those of hooks.
func jobSteps(j *plan.Job, hooks []string) []*plan.Step {
	if j.Deployment == nil {
		return j.Steps
	}
	var steps []*plan.Step
	for _, h := range hooks {
		if hk := j.Deployment.Hooks[h]; hk != nil {
			steps = append(steps, hk.Steps...)
		}
	}
	return steps
}

// dispatchContainers are the containers a dispatch starts (ADR 0030): the job container, the
// services by name and the other containers the enabled steps target, by alias.
type dispatchContainers struct {
	job               *protocol.Container
	services, targets map[string]*protocol.Container
}

// containers returns the containers a dispatch of j running steps starts, each with its
// endpoint's $(macros) expanded with vars; all nil for a job without containers.
func (rc *runCtx) containers(j *plan.Job, steps []*plan.Step, vars map[string]string) dispatchContainers {
	var job *protocol.Container
	var services, targets map[string]*protocol.Container
	byAlias := func(alias string) *protocol.Container {
		for _, c := range rc.plan.Resources.Containers {
			if c.Alias == alias {
				c.Endpoint = expr.ExpandMacros(c.Endpoint, lookup(vars))
				return &c
			}
		}
		return nil
	}
	if j.Container != nil {
		c := *j.Container
		c.Endpoint = expr.ExpandMacros(c.Endpoint, lookup(vars))
		job = &c
	}
	for name, alias := range j.Services {
		if c := byAlias(alias); c != nil {
			if services == nil {
				services = map[string]*protocol.Container{}
			}
			services[name] = c
		}
	}
	for _, s := range steps {
		if !s.Enabled || s.Target == "" || s.Target == "host" || job != nil && s.Target == job.Alias || targets[s.Target] != nil {
			continue
		}
		if c := byAlias(s.Target); c != nil {
			if targets == nil {
				targets = map[string]*protocol.Container{}
			}
			targets[s.Target] = c
		}
	}
	return dispatchContainers{job, services, targets}
}

// jobMessage builds the job message of dispatch id of instance in, with variables vars. A plain job
// runs its steps. A deployment dispatch runs the steps of hooks, the Plan's hook names in order,
// each step naming its hook (R21); hooks the job does not define are left out. target is a VM
// deployment's resource name, "" for none. Disabled steps are left out and the others numbered
// from 1. A container job's first step is the agent's Initialize containers step (ADR 0030).
func (rc *runCtx) jobMessage(in *instance, id int64, vars map[string]string, hooks []string, target string) jobMessage {
	return rc.message(in, id, vars, hooks, target, rc.containers(in.job, jobSteps(in.job, hooks), vars))
}

// message is jobMessage with the containers ctrs the dispatch starts, which dispatch has already
// worked out for the claim's connections.
func (rc *runCtx) message(in *instance, id int64, vars map[string]string, hooks []string, target string, ctrs dispatchContainers) jobMessage {
	j := in.job
	m := jobMessage{
		Run: messageRun{ID: rc.run.ID, BuildNumber: rc.run.BuildNumber, IsRedeploy: rc.run.Reason == "Redeploy",
			Reason: rc.run.Reason, Attempt: max(rc.run.Attempt, 1)},
		Job:       messageJob{Name: j.Name, Kind: j.Kind, DisplayName: j.DisplayName, Workspace: j.Workspace},
		Variables: vars, Secrets: map[string]string{}, Services: map[string]any{},
		Connections:       map[string]any{},
		Repositories:      rc.repositories(id, vars["Build.Repository.Name"]),
		PipelineResources: []string{},
		Steps:             []map[string]any{},
	}
	for _, r := range rc.plan.Resources.Pipelines {
		m.PipelineResources = append(m.PipelineResources, r.Alias)
	}
	slices.Sort(m.PipelineResources)
	if m.Variables == nil {
		m.Variables = map[string]string{}
	}
	for _, scope := range [][]plan.Variable{rc.plan.Variables, in.stage.Variables, j.Variables, legVariables(in)} {
		for _, v := range scope {
			if v.Readonly && v.Name != "" && !slices.ContainsFunc(m.ReadOnly, func(n string) bool { return strings.EqualFold(n, v.Name) }) {
				m.ReadOnly = append(m.ReadOnly, v.Name)
			}
		}
	}
	if e := j.Environment; e != nil {
		m.Job.Environment = &messageEnvironment{Name: e.Name, ResourceName: target}
	}
	if ctrs.job != nil {
		m.Container = ctrs.job
	}
	for name, c := range ctrs.services {
		m.Services[name] = c
	}
	m.Targets = ctrs.targets
	if ctrs.job != nil || ctrs.services != nil || ctrs.targets != nil {
		task := map[string]string{"name": "InitializeContainers", "version": "1.0.0", "handler": "native"}
		m.Steps = append(m.Steps, map[string]any{"seq": 1, "kind": plan.StepTask, "initContainers": true, "task": task,
			"displayName": "Initialize containers", "condition": "succeeded()", "continueOnError": false, "timeoutInMinutes": 0,
			"inputs": map[string]string{}, "env": map[string]string{}, "retryCountOnTaskFailure": 0})
	}
	type restore struct {
		seq  int
		hook string
		s    *plan.Step
	}
	var caches []restore
	add := func(hook string, steps []*plan.Step) {
		for _, s := range steps {
			if s.Enabled {
				seq := len(m.Steps) + 1
				step := messageStep(seq, hook, s)
				if s.TaskID != "" {
					rc.pluginStep(step, s)
				}
				m.Steps = append(m.Steps, step)
				if s.Kind == plan.StepTask && s.Task == "PipelineCache" {
					caches = append(caches, restore{seq, hook, s})
				}
			}
		}
	}
	if j.Deployment == nil {
		add("", j.Steps)
	} else {
		m.Job.Strategy = j.Deployment.Strategy
		for _, h := range hooks {
			if hk := j.Deployment.Hooks[h]; hk != nil {
				m.Job.Hooks = append(m.Job.Hooks, h)
				if h == "deploy" && hk.AutoDownload { // the run's artifacts first, as a visible step (R14, KTD8)
					step := messageStep(len(m.Steps)+1, h, &plan.Step{Kind: plan.StepTask, DisplayName: "Download artifacts",
						Condition: "succeeded()", Task: "ArtifactDownload", Version: rc.taskVersion("ArtifactDownload@1"),
						Inputs: map[string]string{"buildType": "current"}})
					step["autoDownload"] = true
					m.Steps = append(m.Steps, step)
				}
				add(h, hk.Steps)
			}
		}
	}
	// Each cache is saved by a step of its own after the job's last step, newest first, while the
	// job succeeds; the agent saves under the key its restore step resolved (R13, KTD7).
	for _, c := range slices.Backward(caches) {
		step := messageStep(len(m.Steps)+1, c.hook, &plan.Step{Kind: plan.StepTask,
			DisplayName: "Post-job: " + cmp.Or(c.s.DisplayName, c.s.Task), Condition: "succeeded()", Task: c.s.Task, Version: c.s.Version})
		step["postCache"] = c.seq
		m.Steps = append(m.Steps, step)
	}
	return m
}

// messageStep is step s of a job message at seq; hook is set on deployments. A checkout step
// carries its alias and options as written; a task step its pinned task, which the agent runs
// natively. pluginStep completes the step of a plugin task.
func messageStep(seq int, hook string, s *plan.Step) map[string]any {
	m := map[string]any{}
	if s.Kind == plan.StepCheckout {
		for k, v := range s.Checkout {
			m[k] = v
		}
		m["alias"] = s.Repository
	} else {
		m["task"] = map[string]string{"name": s.Task, "version": s.Version, "handler": "native"}
		m["inputs"], m["env"] = orEmpty(s.Inputs), orEmpty(s.Env)
		m["retryCountOnTaskFailure"] = s.RetryCountOnTaskFailure
	}
	m["seq"], m["kind"], m["displayName"], m["condition"] = seq, s.Kind, s.DisplayName, s.Condition
	m["continueOnError"], m["timeoutInMinutes"] = s.ContinueOnError, s.TimeoutInMinutes
	if s.Name != "" { // the agent keys the step's output variables by it (R22)
		m["name"] = s.Name
	}
	if hook != "" {
		m["hook"] = hook
	}
	if s.Target != "" {
		m["target"] = s.Target
	}
	return m
}

// taskVersion is the catalogue version of task ref, "1.0.0" without a catalogue.
func (rc *runCtx) taskVersion(ref string) string {
	if rc.o.Tasks != nil {
		if t, err := rc.o.Tasks.Resolve(ref); err == nil {
			return t.Version
		}
	}
	return "1.0.0"
}

func orEmpty(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// repositories lists the repositories the run pinned, self first and then the Plan's repository
// resources in order, each with its git proxy URL for dispatch id (ADR 0002). self is the
// pipeline's repository path.
func (rc *runCtx) repositories(id int64, self string) []repository {
	var pins map[string]struct {
		Repository int64  `json:"repository"`
		SHA        string `json:"sha"`
		Ref        string `json:"ref"`
	}
	_ = json.Unmarshal(rc.run.Resources, &pins) // runs stores an object by alias; pipeline entries have no repository
	base := strings.TrimSuffix(rc.o.PublicURL, "/") + protocol.BasePath + "/git/" + strconv.FormatInt(id, 10) + "/"
	out := []repository{}
	add := func(alias, name string) {
		if p, ok := pins[alias]; ok && p.Repository != 0 {
			out = append(out, repository{Alias: alias, URL: base + alias + ".git", SHA: p.SHA, Ref: p.Ref, Name: name})
		}
	}
	add("self", self)
	for _, r := range rc.plan.Resources.Repositories {
		add(r.Alias, r.Name)
	}
	return out
}
