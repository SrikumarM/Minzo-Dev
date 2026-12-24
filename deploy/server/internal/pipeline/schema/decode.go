// SPDX-License-Identifier: Apache-2.0

// Package schema turns an expanded pipeline tree into a Plan: it decodes every documented
// key, rejects unknown and unsupported keys, rewrites shorthand steps to tasks
// (ADR 0008), and validates names, dependencies, pools, tasks and runtime expressions.
package schema

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/minzo/internal/pipeline/diag"
	"minzo.dev/minzo/internal/pipeline/expr"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/pipeline/ytree"
	"minzo.dev/minzo/internal/protocol"
)

// Checker answers what the YAML alone cannot. The server implements it with the task
// catalogue and its pool list.
type Checker interface {
	// Task resolves a task reference, checks its inputs, and fills in Name, Major, Version and
	// the inputs under their canonical names. It reports problems to l and returns false.
	Task(t *TaskStep, l *diag.List) bool
	// PoolExists reports whether an agent pool of that name exists.
	PoolExists(name string) bool
	// EnvironmentExists reports whether the pipeline's project has an environment of that name.
	EnvironmentExists(name string) bool
}

// TaskStep is one task step, as written or as a shorthand compiles to it.
type TaskStep struct {
	Ref             string   // Name@Major as written
	RefPos          diag.Pos // the task key, or the shorthand key
	At              diag.Pos // the step
	Server          bool     // the step runs in a pool: server job
	PipelineAliases []string // resources.pipelines aliases, which buildType accepts
	Inputs          []Input
	// Filled in by Checker.Task. TaskID is set for a plugin task only (ADR 0029).
	Name    string
	Major   int
	Version string
	TaskID  string
}

// Input is one task input.
type Input struct {
	Name, Value      string
	KeyPos, ValuePos diag.Pos
}

// Result is what Build makes of an expanded tree. Plan is nil when there were errors; the
// triggers are filled in as far as decoding got, so the server can read them from a failed
// compile.
type Result struct {
	Plan     *plan.Plan
	Triggers Triggers
}

// Defaults the docs state and the Plan writes out.
const (
	DefaultCondition           = "succeeded()"
	DefaultJobTimeout          = 60
	DefaultCancelTimeout       = 5
	MaxJobTimeout              = 360   // and what 0 means for a job on an agent
	MaxServerJobTimeout        = 43200 // and what 0 means for a pool: server job (R53)
	MaxCancelTimeout           = 60
	MaxRetryCountOnTaskFailure = protocol.MaxRetryCount
	DefaultName                = "__default" // the implicit stage and job of the jobs and steps shapes
	MaxJobsPerStage            = 256
)

type builder struct {
	c         Checker
	l         *diag.List
	repos     []string                   // repository aliases, for checkout
	libraries []string                   // aliases of repository resources of type library, which checkout refuses
	pipelines []string                   // pipeline resource aliases, for download
	ctrs      map[string]*plan.Container // resources.containers by alias
	targetAt  *ytree.Node                // the first step target of the job being decoded that names a container
	raw       bool                       // ReadTriggers: the tree is not expanded, so containers are skipped
	trig      Triggers
	at        map[any]where
}

// Build decodes, normalizes and validates tree, reporting every problem to l.
func Build(tree *ytree.Node, c Checker, l *diag.List) Result {
	b := &builder{c: c, l: l}
	p := b.root(tree)
	if l.HasErrors() {
		p = nil
	}
	return Result{Plan: p, Triggers: b.trig}
}

func (b *builder) errorf(at diag.Pos, format string, args ...any) { b.l.Errorf(at, format, args...) }

// fields returns the keys of a mapping, reporting the keys its level does not accept. what
// names the mapping in messages, such as "job 'Release'".
func (b *builder) fields(n *ytree.Node, level string, allowed []string, what string) map[string]*ytree.Node {
	out := map[string]*ytree.Node{}
	if n.Kind != ytree.Map {
		b.errorf(n.Pos, "%s must be a mapping, not %s", what, ytree.Describe(n))
		return out
	}
	for _, p := range n.Pairs {
		k := p.Key.Value
		switch {
		case slices.Contains(allowed, k):
			out[k] = p.Value
		case rejected[level+"."+k] != "":
			b.errorf(p.Key.Pos, "'%s.%s' is not supported: %s", level, k, rejected[level+"."+k])
		case k == "uses" && (level == "job" || level == "deployment" || level == "root"):
			b.l.Warnf(p.Key.Pos, "'uses' is ignored")
		default:
			msg := "unknown key '" + k + "' in " + what
			if s := diag.Suggest(k, allowed); s != "" {
				msg += "; did you mean '" + s + "'?"
			}
			b.errorf(p.Key.Pos, "%s", msg)
		}
	}
	return out
}

func (b *builder) root(n *ytree.Node) *plan.Plan {
	if n.Kind != ytree.Map {
		b.errorf(n.Pos, "a pipeline file must be a mapping")
		return nil
	}
	var shape *ytree.Pair
	for i, p := range n.Pairs {
		if !slices.Contains([]string{"stages", "jobs", "steps"}, p.Key.Value) {
			continue
		}
		if shape != nil {
			b.errorf(p.Key.Pos, "a pipeline has one of stages, jobs or steps, not both '%s' and '%s'", shape.Key.Value, p.Key.Value)
			return nil
		}
		shape = &n.Pairs[i]
	}
	if shape == nil {
		b.errorf(n.Pos, "a pipeline needs stages, jobs or steps")
		return nil
	}
	allowed := rootKeys
	if shape.Key.Value == "steps" {
		allowed = append(append([]string{}, rootKeys...), stepsRootKeys...)
	}
	f := b.fields(n, "root", allowed, "the pipeline")
	for _, k := range []string{"trigger", "pr", "schedules", "name"} {
		if v := f[k]; v != nil {
			b.noTemplateExpr(v, k)
		}
	}

	p := &plan.Plan{
		AppendCommitMessageToRunName: b.boolean(f["appendCommitMessageToRunName"], true),
		LockBehavior:                 b.oneOf(f["lockBehavior"], "sequential", "sequential", "runLatest"),
		Variables:                    b.variables(f["variables"]),
	}
	if v := f["name"]; v != nil {
		p.Name = b.text(v, "name")
	}
	p.Resources.Repositories = []plan.Repository{}
	p.Resources.Pipelines, p.Resources.Containers = b.resources(f["resources"])
	b.triggers(f)

	switch shape.Key.Value {
	case "stages":
		p.Stages = b.stages(shape.Value, f["pool"], p.LockBehavior)
	case "jobs":
		st := b.stage(nil, "", f["pool"], p.LockBehavior)
		st.Jobs = b.jobs(shape.Value, nil, f["pool"])
		p.Stages = []*plan.Stage{st}
	case "steps":
		st := b.stage(nil, "", f["pool"], p.LockBehavior)
		st.Jobs = []*plan.Job{b.job(n, f, f["pool"], true)}
		p.Stages = []*plan.Stage{st}
	}
	b.validateStages(p.Stages)
	return p
}

// stages decodes the stages list. A stage without dependsOn depends on the one before it.
func (b *builder) stages(n *ytree.Node, rootPool *ytree.Node, lock string) []*plan.Stage {
	out := []*plan.Stage{}
	if n.Kind != ytree.List {
		b.errorf(n.Pos, "stages must be a list")
		return out
	}
	prev := ""
	for _, item := range n.Items {
		st := b.stage(item, prev, rootPool, lock)
		out = append(out, st)
		prev = st.Name
	}
	return out
}

// stage decodes one stage; n is nil for the implicit stage of the jobs and steps shapes.
func (b *builder) stage(n *ytree.Node, prev string, rootPool *ytree.Node, lock string) *plan.Stage {
	st := &plan.Stage{Name: DefaultName, DisplayName: DefaultName, DependsOn: []string{}, Condition: DefaultCondition,
		LockBehavior: lock, Trigger: "automatic", Variables: []plan.Variable{}, Jobs: []*plan.Job{}}
	if n == nil {
		return st
	}
	what := "a stage"
	if v := n.Get("stage"); v != nil && v.Kind == ytree.Scalar {
		what = "stage '" + v.Value + "'"
	}
	f := b.fields(n, "stage", stageKeys, what)
	if f["stage"] == nil {
		b.errorf(n.Pos, "a stage needs 'stage', its name")
	} else {
		st.Name = b.name(f["stage"], "stage")
	}
	b.record(st, f["stage"], f["dependsOn"], n.Pos)
	st.DisplayName = b.textOr(f["displayName"], st.Name)
	if prev != "" {
		st.DependsOn = []string{prev}
	}
	if v := f["dependsOn"]; v != nil {
		st.DependsOn = b.stringList(v, "dependsOn")
	}
	st.Condition = b.condition(f["condition"])
	st.LockBehavior = b.oneOf(f["lockBehavior"], lock, "sequential", "runLatest")
	st.Trigger = b.oneOf(f["trigger"], "automatic", "automatic", "manual")
	st.IsSkippable = b.boolean(f["isSkippable"], false)
	st.TemplateContext = data(f["templateContext"])
	st.Variables = b.variables(f["variables"])
	pool := rootPool
	if v := f["pool"]; v != nil {
		pool = v
	}
	if v := f["jobs"]; v == nil {
		b.errorf(n.Pos, "%s needs 'jobs'", what)
	} else {
		st.Jobs = b.jobs(v, pool, rootPool)
	}
	return st
}

func (b *builder) jobs(n *ytree.Node, stagePool, rootPool *ytree.Node) []*plan.Job {
	out := []*plan.Job{}
	if n.Kind != ytree.List {
		b.errorf(n.Pos, "jobs must be a list")
		return out
	}
	if len(n.Items) > MaxJobsPerStage {
		b.errorf(n.Items[MaxJobsPerStage].Pos, "a stage holds at most %d jobs", MaxJobsPerStage)
	}
	for _, item := range n.Items {
		if item.Kind != ytree.Map {
			b.errorf(item.Pos, "a job must be a mapping with 'job' or 'deployment'")
			continue
		}
		var f map[string]*ytree.Node
		switch {
		case item.Get("deployment") != nil:
			f = b.fields(item, "deployment", deploymentKeys, "deployment '"+item.Get("deployment").Value+"'")
			if item.Get("steps") != nil {
				b.errorf(item.Get("steps").Pos, "a deployment has no 'steps'; put them in the strategy hooks")
			}
		case item.Get("job") != nil:
			f = b.fields(item, "job", jobKeys, "job '"+item.Get("job").Value+"'")
		default:
			b.errorf(item.Pos, "a job needs 'job' or 'deployment', its name")
			continue
		}
		pool := stagePool
		if pool == nil {
			pool = rootPool
		}
		out = append(out, b.job(item, f, pool, false))
	}
	return out
}

// job decodes a job or deployment. inherited is the stage's or root's pool node. For the steps
// shape, n is the root, f its keys, and implicit is true.
func (b *builder) job(n *ytree.Node, f map[string]*ytree.Node, inherited *ytree.Node, implicit bool) *plan.Job {
	j := &plan.Job{Name: DefaultName, Kind: plan.KindJob, DependsOn: []string{}, Condition: DefaultCondition,
		TimeoutInMinutes: DefaultJobTimeout, CancelTimeoutInMinutes: DefaultCancelTimeout}
	b.targetAt = nil
	nameKey := "job"
	if f["deployment"] != nil {
		nameKey, j.Kind = "deployment", plan.KindDeployment
	}
	if !implicit {
		j.Name = b.name(f[nameKey], nameKey)
		b.record(j, f[nameKey], f["dependsOn"], n.Pos)
	} else {
		b.record(j, nil, nil, n.Pos)
	}
	j.DisplayName = b.textOr(f["displayName"], j.Name)
	if v := f["dependsOn"]; v != nil {
		j.DependsOn = b.stringList(v, "dependsOn")
	}
	j.Condition = b.condition(f["condition"])
	j.ContinueOnError = b.boolean(f["continueOnError"], false)
	j.TimeoutInMinutes = b.number(f["timeoutInMinutes"], DefaultJobTimeout)
	j.CancelTimeoutInMinutes = b.number(f["cancelTimeoutInMinutes"], DefaultCancelTimeout)
	if !implicit {
		j.Variables = b.variables(f["variables"])
	} else {
		j.Variables = []plan.Variable{}
	}
	j.TemplateContext = data(f["templateContext"])
	if v := f["workspace"]; v != nil {
		w := b.fields(v, "workspace", workspaceKeys, "workspace")
		j.Workspace = &plan.Workspace{Clean: b.oneOf(w["clean"], "", "outputs", "resources", "all")}
	}

	poolNode := inherited
	if v := f["pool"]; v != nil && !implicit {
		poolNode = v
	}
	if j.Kind == plan.KindDeployment {
		b.deployment(j, f, poolNode)
		b.timeouts(j, f)
		b.containerJob(j, n, f)
		return j
	}
	j.Pool = b.resolvePool(poolNode, n, j.Name)
	b.timeouts(j, f)
	server := j.Pool != nil && j.Pool.Server
	if v := f["strategy"]; v != nil {
		j.Strategy = b.matrix(v)
	}
	steps := f["steps"]
	if steps == nil {
		b.errorf(n.Pos, "job '%s' needs 'steps'", j.Name)
		return j
	}
	j.Steps, _ = b.steps(steps, server, false)
	if !server && !hasCheckout(steps) {
		self := &plan.Step{Kind: plan.StepCheckout, Repository: "self", DisplayName: "Checkout self", Condition: DefaultCondition, Enabled: true}
		j.Steps = append([]*plan.Step{self}, j.Steps...)
	}
	b.containerJob(j, n, f)
	return j
}

// containerJob decodes a job's container and services. A container job, which has either or a
// step that targets a container, demands an agent that runs container jobs; in pool: server or on
// VM targets it is an error (ADR 0030).
func (b *builder) containerJob(j *plan.Job, n *ytree.Node, f map[string]*ytree.Node) {
	if v := f["container"]; v != nil {
		if c := b.ctrs[v.Value]; v.Kind == ytree.Scalar && c != nil {
			cp := *c
			j.Container = &cp
		} else if v.Kind == ytree.Scalar { // not an alias: an image reference
			j.Container = &plan.Container{Image: b.text(v, "container"), MountReadOnly: defaultMounts}
		} else {
			j.Container = b.container(v, true)
		}
	}
	if v := f["services"]; v != nil {
		if v.Kind != ytree.Map {
			b.errorf(v.Pos, "services must be a mapping of service names to resources.containers aliases")
		} else {
			j.Services = map[string]string{}
			for _, p := range v.Pairs {
				name, alias := p.Key.Value, b.text(p.Value, "service")
				switch {
				// The job container is named mz_<install>_<dispatch>_job and a target's mz_<install>_<dispatch>_job.<alias>.
				case !serviceName.MatchString(name) || strings.EqualFold(name, "job"):
					b.errorf(p.Key.Pos, "service name '%s' may use only letters, digits, '_' and '-', must start with a letter or digit, and must not be 'job'", name)
				case alias == "":
					b.errorf(p.Key.Pos, "service '%s' names no container: give it a resources.containers alias", name)
				case b.ctrs[alias] == nil:
					b.errorf(p.Value.Pos, "service '%s' names container '%s', which resources.containers does not declare", name, alias)
				}
				j.Services[name] = alias
			}
		}
	}
	at := keyOf(n, "container")
	if at == nil {
		at = keyOf(n, "services")
	}
	if at == nil {
		at = b.targetAt
	}
	switch {
	case at == nil:
	case j.Pool != nil && j.Pool.Server:
		b.errorf(at.Pos, "job '%s' runs in pool: server, which has no agent to run containers", j.Name)
	case j.Environment != nil && j.Environment.ResourceType == "virtualMachine":
		// shortcut: a deployment to VM or pool resources runs no containers, start them on each target agent when teams need it (TD-223)
		b.errorf(at.Pos, "deployment '%s' targets VM resources, whose agents do not run container jobs; deploy from a pool instead", j.Name)
	case j.Environment != nil && j.Environment.ResourceType == "pool":
		b.errorf(at.Pos, "deployment '%s' targets pool resources, whose agents do not run container jobs; deploy from the job's pool without resourceType instead", j.Name)
	case j.Pool != nil && !slices.ContainsFunc(j.Pool.Demands, func(x string) bool { return strings.EqualFold(x, protocol.CapabilityContainerJobs) }):
		// An agent from before container jobs lacks the capability, so it never takes the job.
		j.Pool.Demands = append(j.Pool.Demands, protocol.CapabilityContainerJobs)
	}
}

// defaultMounts are the mountReadOnly defaults: the tools and tasks folders read-only.
var defaultMounts = plan.MountReadOnly{Externals: true, Tools: true, Tasks: true}

var (
	containerAlias = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	serviceName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$`)
)

// container decodes a resources.containers item, or with inline a job's container mapping, which
// has no alias.
func (b *builder) container(n *ytree.Node, inline bool) *plan.Container {
	keys, what := containerKeys, "a container resource"
	if inline {
		keys, what = containerKeys[1:], "an inline container"
	}
	f := b.fields(n, "container", keys, what)
	c := &plan.Container{MountReadOnly: defaultMounts}
	if v := f["container"]; v != nil {
		if c.Alias = b.text(v, "container"); c.Alias != "" && !containerAlias.MatchString(c.Alias) {
			b.errorf(v.Pos, "container alias '%s' may use only letters, digits, '_', '.' and '-', and must start with a letter or digit", c.Alias)
		}
	} else if !inline && n.Kind == ytree.Map {
		b.errorf(n.Pos, "a container resource needs 'container', its alias")
	}
	if v := f["image"]; v != nil {
		c.Image = b.text(v, "image")
	} else if n.Kind == ytree.Map {
		b.errorf(n.Pos, "%s needs 'image'", what)
	}
	if v := f["endpoint"]; v != nil {
		c.Endpoint = b.text(v, "endpoint")
		// A $(macro) names its connection at run time; the claim checks it then.
		if cc, ok := b.c.(interface{ CheckConnection(name, kind string) error }); ok && c.Endpoint != "" && !strings.Contains(c.Endpoint, "$(") {
			if err := cc.CheckConnection(c.Endpoint, "registry"); err != nil {
				b.errorf(v.Pos, "endpoint: %v", err)
			}
		}
	}
	if v := f["env"]; v != nil {
		c.Env = b.stringMap(v, "env")
	}
	if v := f["ports"]; v != nil {
		c.Ports = b.stringList(v, "ports")
	}
	if v := f["volumes"]; v != nil {
		c.Volumes = b.stringList(v, "volumes")
	}
	c.Options = b.textOr(f["options"], "")
	c.MapDockerSocket = b.boolean(f["mapDockerSocket"], false)
	if v := f["mountReadOnly"]; v != nil {
		m := b.fields(v, "mountReadOnly", mountKeys, "mountReadOnly")
		c.MountReadOnly = plan.MountReadOnly{Work: b.boolean(m["work"], false), Externals: b.boolean(m["externals"], true),
			Tools: b.boolean(m["tools"], true), Tasks: b.boolean(m["tasks"], true)}
	}
	return c
}

// timeouts checks the bounds of R53 once the job's pool is known: a pool: server job may wait
// up to 30 days, a job on an agent up to 6 hours, and a canceled job gets at most an hour.
func (b *builder) timeouts(j *plan.Job, f map[string]*ytree.Node) {
	limit, what := MaxJobTimeout, "a job on an agent"
	if j.Pool != nil && j.Pool.Server {
		limit, what = MaxServerJobTimeout, "a pool: server job"
	}
	if v := f["timeoutInMinutes"]; v != nil && j.TimeoutInMinutes > limit {
		b.errorf(v.Pos, "timeoutInMinutes must be at most %d for %s, not %d", limit, what, j.TimeoutInMinutes)
	}
	if v := f["cancelTimeoutInMinutes"]; v != nil && j.CancelTimeoutInMinutes > MaxCancelTimeout {
		b.errorf(v.Pos, "cancelTimeoutInMinutes must be at most %d, not %d", MaxCancelTimeout, j.CancelTimeoutInMinutes)
	}
}

// resolvePool decodes the pool a job uses and checks that it exists. A pool name that uses a
// $(var) macro is checked when the job is dispatched.
func (b *builder) resolvePool(n *ytree.Node, job *ytree.Node, name string) *plan.Pool {
	if n == nil {
		b.errorf(job.Pos, "job '%s' has no pool; set pool on the job, its stage or the pipeline", name)
		return nil
	}
	p := b.pool(n)
	if p != nil && !p.Server && !strings.Contains(p.Name, "$(") && p.Name != "" && !b.c.PoolExists(p.Name) {
		b.errorf(n.Pos, "pool '%s' does not exist", p.Name)
	}
	return p
}

func (b *builder) pool(n *ytree.Node) *plan.Pool {
	if n.Kind == ytree.Scalar {
		if n.Value == "server" {
			return &plan.Pool{Server: true}
		}
		return &plan.Pool{Name: b.text(n, "pool")}
	}
	f := b.fields(n, "pool", poolKeys, "pool")
	p := &plan.Pool{}
	if f["name"] == nil {
		if n.Kind == ytree.Map && len(f) == len(n.Pairs) { // a rejected key has its own error
			b.errorf(n.Pos, "pool needs 'name'")
		}
		return nil
	}
	p.Name = b.text(f["name"], "pool name")
	if p.Name == "server" {
		return &plan.Pool{Server: true}
	}
	if v := f["demands"]; v != nil {
		p.Demands = b.stringList(v, "demands")
	}
	return p
}

// matrix decodes a regular job's strategy: matrix legs or parallel slots.
func (b *builder) matrix(n *ytree.Node) *plan.Strategy {
	f := b.fields(n, "strategy", matrixKeys, "strategy")
	s := &plan.Strategy{}
	if v := f["matrix"]; v != nil {
		if f["parallel"] != nil {
			b.errorf(f["parallel"].Pos, "a strategy has matrix or parallel, not both")
		}
		if v.Kind != ytree.Map {
			b.errorf(v.Pos, "matrix must be a mapping of leg names to variables")
		} else {
			for _, p := range v.Pairs {
				leg := plan.Leg{Name: b.name(p.Key, "matrix leg"), Variables: []plan.Variable{}}
				if p.Value.Kind != ytree.Map {
					b.errorf(p.Value.Pos, "matrix leg '%s' must be a mapping of variable names to values", p.Key.Value)
					continue
				}
				for _, vp := range p.Value.Pairs {
					if vp.Value.Kind != ytree.Scalar {
						b.errorf(vp.Value.Pos, "matrix variable '%s' must be text, not %s", vp.Key.Value, ytree.Describe(vp.Value))
						continue
					}
					b.checkVarName(vp.Key)
					val := vp.Value.Value
					leg.Variables = append(leg.Variables, plan.Variable{Name: vp.Key.Value, Value: &val})
				}
				s.Matrix = append(s.Matrix, leg)
			}
			if len(s.Matrix) > MaxJobsPerStage {
				b.errorf(v.Pos, "a matrix makes at most %d jobs", MaxJobsPerStage)
			}
		}
		s.MaxParallel = b.number(f["maxParallel"], len(s.Matrix))
	} else if v := f["parallel"]; v != nil {
		s.Parallel = b.number(v, 1)
		if s.Parallel > MaxJobsPerStage { // each slot is a job: an unbounded number would exhaust the scheduler
			b.errorf(v.Pos, "parallel makes at most %d jobs", MaxJobsPerStage)
			s.Parallel = 1
		}
		if f["maxParallel"] != nil {
			s.MaxParallel = b.number(f["maxParallel"], s.Parallel)
		}
	} else {
		b.errorf(n.Pos, "strategy needs matrix or parallel")
	}
	return s
}

// deployment decodes a deployment job's environment, strategy and hooks.
func (b *builder) deployment(j *plan.Job, f map[string]*ytree.Node, poolNode *ytree.Node) {
	env := f["environment"]
	if env == nil {
		b.errorf(f["deployment"].Pos, "deployment '%s' needs 'environment'", j.Name)
	} else {
		j.Environment = b.environment(env)
		// A resource selector without resourceType targets VM resources, in both forms (R44).
		if e := j.Environment; e.ResourceType == "" && (e.ResourceName != "" || e.ResourceID != 0 || e.Tags != "") {
			e.ResourceType = "virtualMachine"
		}
		if e := j.Environment; e.OfflineTargets != "" && e.ResourceType == "" {
			b.errorf(keyOf(env, "offlineTargets").Pos, "offlineTargets needs resources to target: set resourceType, resourceName, resourceId or tags")
		}
	}
	// A VM or pool deployment has targets, each run on its own agent.
	targeted := j.Environment != nil && j.Environment.ResourceType != ""
	if !targeted {
		j.Pool = b.resolvePool(poolNode, f["deployment"], j.Name)
	} else if poolNode != nil {
		j.Pool = b.pool(poolNode) // targets run on their own agents; the pool is kept for reference
	}
	if j.Pool != nil && j.Pool.Server {
		b.errorf(poolNode.Pos, "deployment '%s' cannot run in pool: server; its hooks run on agents", j.Name)
	}
	st := f["strategy"]
	if st == nil {
		b.errorf(f["deployment"].Pos, "deployment '%s' needs 'strategy': runOnce or rolling", j.Name)
		return
	}
	if st.Kind != ytree.Map {
		b.errorf(st.Pos, "strategy must be a mapping with runOnce or rolling")
		return
	}
	d := &plan.Deployment{Hooks: map[string]*plan.Hook{}}
	j.Deployment = d
	for _, p := range st.Pairs {
		switch k := p.Key.Value; k {
		case "runOnce", "rolling":
			if d.Strategy != "" {
				b.errorf(p.Key.Pos, "a deployment has one strategy, not both '%s' and '%s'", d.Strategy, k)
				continue
			}
			d.Strategy = k
			keys := runOnceKeys
			if k == "rolling" {
				keys = rollingKeys
			}
			hf := b.fields(p.Value, "strategy."+k, keys, "strategy '"+k+"'")
			if k == "rolling" {
				if j.Environment != nil && !targeted {
					b.l.Warnf(p.Key.Pos, "rolling without VM resources runs as one lifecycle dispatch on an agent of the deployment's pool")
				}
				d.MaxParallel = "1"
				if v := hf["maxParallel"]; v != nil {
					d.MaxParallel = b.text(v, "maxParallel")
					if !maxParallelForm.MatchString(d.MaxParallel) {
						b.errorf(v.Pos, "maxParallel must be a number of targets or a percentage such as '25%%', not '%s'", d.MaxParallel)
					}
				}
			}
			for _, name := range []string{"preDeploy", "deploy", "routeTraffic", "postRouteTraffic"} {
				if v := hf[name]; v != nil {
					d.Hooks[name] = b.hook(v, name)
				}
			}
			if on := hf["on"]; on != nil {
				of := b.fields(on, "on", onKeys, "on")
				for _, name := range onKeys {
					if v := of[name]; v != nil {
						d.Hooks[outcomeHooks[name]] = b.hook(v, "on."+name)
					}
				}
			}
		case "canary":
			b.errorf(p.Key.Pos, "'strategy.canary' is not supported: %s", rejected["strategy.canary"])
		case "matrix", "parallel":
			b.errorf(p.Key.Pos, "'strategy.%s' is not allowed on a deployment", k)
		default:
			b.errorf(p.Key.Pos, "unknown deployment strategy '%s'%s", k, diag.DidYouMean(k, []string{"runOnce", "rolling"}))
		}
	}
	if d.Strategy == "" {
		b.errorf(st.Pos, "deployment '%s' needs strategy runOnce or rolling", j.Name)
		j.Deployment = nil
	}
}

var maxParallelForm = regexp.MustCompile(`^([1-9][0-9]*|[1-9][0-9]?%|100%)$`)

// hook decodes a lifecycle or outcome hook. It has no pool of its own (R20), and a deployment
// never runs in pool: server (R44), so its steps run on an agent.
func (b *builder) hook(n *ytree.Node, name string) *plan.Hook {
	f := b.fields(n, "hook", hookKeys, "hook '"+name+"'")
	h := &plan.Hook{Steps: []*plan.Step{}}
	steps := f["steps"]
	if steps == nil {
		b.errorf(n.Pos, "hook '%s' needs 'steps'", name)
		return h
	}
	var optOut bool
	h.Steps, optOut = b.steps(steps, false, name == "deploy")
	h.AutoDownload = name == "deploy" && !optOut
	return h
}

func (b *builder) environment(n *ytree.Node) *plan.Environment {
	if n.Kind == ytree.Scalar {
		name, resource, _ := strings.Cut(b.text(n, "environment"), ".")
		b.checkEnvironment(n, name)
		return &plan.Environment{Name: name, ResourceName: resource}
	}
	f := b.fields(n, "environment", envKeys, "environment")
	e := &plan.Environment{}
	if f["name"] == nil {
		b.errorf(n.Pos, "environment needs 'name'")
	} else {
		e.Name = b.text(f["name"], "environment name")
		b.checkEnvironment(f["name"], e.Name)
	}
	e.ResourceName = b.textOr(f["resourceName"], "")
	if v := f["resourceId"]; v != nil {
		e.ResourceID = b.number(v, 0)
	}
	if v := f["resourceType"]; v != nil {
		switch t := b.text(v, "resourceType"); {
		case t == "virtualMachine", t == "pool":
			e.ResourceType = t
		case strings.EqualFold(t, "Kubernetes"):
			b.errorf(v.Pos, "resourceType 'Kubernetes' is not supported: only virtualMachine and pool resources exist")
		default:
			b.errorf(v.Pos, "resourceType must be virtualMachine or pool, not '%s'", t)
		}
	}
	e.Tags = b.textOr(f["tags"], "")
	if _, err := plan.ParseTags(e.Tags); err != nil {
		b.errorf(f["tags"].Pos, "%s", err)
	}
	if v := f["offlineTargets"]; v != nil {
		if t := b.text(v, "offlineTargets"); t == "fail" || t == "skip" {
			e.OfflineTargets = t
		} else {
			b.errorf(v.Pos, "offlineTargets must be fail or skip, not '%s'", t)
		}
	}
	return e
}

func (b *builder) checkEnvironment(at *ytree.Node, name string) {
	if name != "" && !b.c.EnvironmentExists(name) {
		b.errorf(at.Pos, "environment '%s' does not exist", name)
	}
}

func hasCheckout(steps *ytree.Node) bool {
	for _, s := range steps.Items {
		if s.Kind == ytree.Map && s.Get("checkout") != nil {
			return true
		}
	}
	return false
}

// steps decodes a steps list. optOut reports a `download: none` step, which only matters in
// a deploy hook.
func (b *builder) steps(n *ytree.Node, server, deployHook bool) (out []*plan.Step, optOut bool) {
	out = []*plan.Step{}
	if n.Kind != ytree.List {
		b.errorf(n.Pos, "steps must be a list")
		return out, false
	}
	for _, item := range n.Items {
		s, none := b.step(item, server)
		optOut = optOut || none
		if s != nil {
			out = append(out, s)
		}
	}
	return out, optOut
}

// step decodes one step. It returns nil for `download: none` and `checkout: none`, which add
// no step; downloadNone reports the first.
func (b *builder) step(n *ytree.Node, server bool) (s *plan.Step, downloadNone bool) {
	if n.Kind != ytree.Map {
		b.errorf(n.Pos, "a step must be a mapping such as '- script: make'")
		return nil, false
	}
	var kind *ytree.Pair
	for i, p := range n.Pairs {
		if !slices.Contains(stepKinds, p.Key.Value) {
			continue
		}
		if kind != nil {
			b.errorf(p.Key.Pos, "a step has one of %s, not both '%s' and '%s'", strings.Join(stepKinds, ", "), kind.Key.Value, p.Key.Value)
			return nil, false
		}
		kind = &n.Pairs[i]
	}
	if kind == nil {
		if n.Get("template") != nil {
			b.errorf(n.Get("template").Pos, "a template reference holds only 'template' and 'parameters'")
			return nil, false
		}
		b.errorf(n.Pos, "a step needs one of %s", strings.Join(stepKinds, ", "))
		return nil, false
	}
	k := kind.Key.Value
	allowed := append(append([]string{}, commonStepKeys...), k)
	switch k {
	case "script", "bash":
		allowed = append(allowed, scriptKeys...)
	case "pwsh", "powershell":
		allowed = append(allowed, psKeys...)
	case "publish":
		allowed = append(allowed, "artifact")
	case "download":
		allowed = append(allowed, "artifact", "patterns")
	case "task":
		allowed = append(allowed, "inputs")
	case "checkout":
		allowed = append(allowed, checkoutKeys...)
	}
	if k != "checkout" { // checkout always runs on the host
		allowed = append(allowed, "target")
	}
	level := "step"
	if k == "checkout" {
		level = "checkout"
	}
	f := b.fields(n, level, allowed, "a '"+k+"' step")

	s = &plan.Step{
		Condition:               b.condition(f["condition"]),
		ContinueOnError:         b.boolean(f["continueOnError"], false),
		Enabled:                 b.boolean(f["enabled"], true),
		TimeoutInMinutes:        b.number(f["timeoutInMinutes"], 0),
		RetryCountOnTaskFailure: b.number(f["retryCountOnTaskFailure"], 0),
	}
	if v := f["retryCountOnTaskFailure"]; v != nil && s.RetryCountOnTaskFailure > MaxRetryCountOnTaskFailure {
		b.errorf(v.Pos, "retryCountOnTaskFailure must be at most %d, not %d", MaxRetryCountOnTaskFailure, s.RetryCountOnTaskFailure)
	}
	if v := f["name"]; v != nil {
		s.Name = b.name(v, "step")
		b.record(s, v, nil, n.Pos)
	}
	if v := f["env"]; v != nil {
		s.Env = b.stringMap(v, "env")
	}
	if v := f["target"]; v != nil {
		switch s.Target = b.text(v, "target"); {
		case server:
			b.errorf(keyOf(n, "target").Pos, "'target' cannot be used in a pool: server job, which has no agent")
		case s.Target == "host":
		case b.ctrs[s.Target] == nil:
			b.errorf(v.Pos, "target '%s' must be host or a resources.containers alias", s.Target)
		case b.targetAt == nil:
			b.targetAt = keyOf(n, "target")
		}
	}
	value := kind.Value
	if k == "checkout" {
		if server && value.Kind == ytree.Scalar && value.Value != "none" {
			b.errorf(kind.Key.Pos, "a pool: server job has no workspace, so it cannot check out a repository; remove the step or use checkout: none")
			return nil, false
		}
		return b.checkout(s, f, value), false
	}
	if value.Kind != ytree.Scalar {
		b.errorf(value.Pos, "'%s' must be text, not %s", k, ytree.Describe(value))
		return nil, false
	}
	ts := &TaskStep{RefPos: kind.Key.Pos, At: n.Pos, Server: server, PipelineAliases: b.pipelines}
	in := func(name string, v *ytree.Node, key *ytree.Node) {
		if v == nil {
			return
		}
		if v.Kind != ytree.Scalar {
			b.errorf(v.Pos, "'%s' must be text, not %s", name, ytree.Describe(v))
			return
		}
		at := v.Pos
		if key != nil {
			at = key.Pos
		}
		ts.Inputs = append(ts.Inputs, Input{Name: name, Value: v.Value, KeyPos: at, ValuePos: v.Pos})
	}
	lit := func(name, value string) {
		ts.Inputs = append(ts.Inputs, Input{Name: name, Value: value, KeyPos: kind.Key.Pos, ValuePos: kind.Key.Pos})
	}
	display := ""
	switch k {
	case "script", "bash", "pwsh", "powershell":
		ts.Ref = map[string]string{"script": "CommandLine@1", "bash": "BashScript@1", "pwsh": "PowerShellScript@1", "powershell": "PowerShellScript@1"}[k]
		if k != "script" {
			lit("targetType", "inline")
		}
		in("script", value, kind.Key)
		if k == "pwsh" {
			lit("pwsh", "true")
		}
		for _, opt := range psKeys {
			in(opt, f[opt], keyOf(n, opt))
		}
		display = firstLine(value.Value)
	case "publish":
		ts.Ref = "ArtifactPublish@1"
		in("targetPath", value, kind.Key)
		if f["artifact"] == nil {
			b.errorf(kind.Key.Pos, "publish needs 'artifact', the artifact name")
		}
		in("artifact", f["artifact"], keyOf(n, "artifact"))
		display = "Publish " + b.textOr(f["artifact"], "")
	case "download":
		if value.Value == "none" {
			return nil, true
		}
		ts.Ref = "ArtifactDownload@1"
		if value.Value != "current" && !slices.Contains(b.pipelines, value.Value) {
			b.errorf(value.Pos, "download '%s' needs a pipeline resource named '%s', or 'current' or 'none'", value.Value, value.Value)
		}
		in("buildType", value, kind.Key)
		in("artifactName", f["artifact"], keyOf(n, "artifact"))
		in("itemPattern", f["patterns"], keyOf(n, "patterns"))
		display = "Download " + b.textOr(f["artifact"], "all artifacts")
	case "task":
		ts.Ref = value.Value
		if v := f["inputs"]; v != nil {
			if v.Kind != ytree.Map {
				if !v.IsNull() {
					b.errorf(v.Pos, "inputs must be a mapping of input names to values")
				}
			} else {
				for _, p := range v.Pairs {
					in(p.Key.Value, p.Value, p.Key)
				}
			}
		}
		display = value.Value
	}
	s.Kind = plan.StepTask
	if !b.c.Task(ts, b.l) {
		return nil, false
	}
	s.Task, s.Major, s.Version, s.TaskID = ts.Name, ts.Major, ts.Version, ts.TaskID
	s.Inputs = map[string]string{}
	for _, i := range ts.Inputs {
		s.Inputs[i.Name] = i.Value
	}
	if _, set := s.Inputs["buildType"]; !set && (ts.Name == "ArtifactDownload" || ts.Name == "BuildArtifactDownload") {
		s.Inputs["buildType"] = "current" // the redeploy rewrite of ADR 0005 looks for it
	}
	s.DisplayName = b.textOr(f["displayName"], display)
	if s.DisplayName == "" {
		s.DisplayName = ts.Name
	}
	return s, false
}

// checkout decodes a checkout step. `checkout: none` adds no step.
func (b *builder) checkout(s *plan.Step, f map[string]*ytree.Node, value *ytree.Node) *plan.Step {
	alias := b.text(value, "checkout")
	switch {
	case alias == "none":
		return nil
	case alias != "self" && !slices.Contains(b.repos, alias):
		b.errorf(value.Pos, "checkout '%s' needs a repository resource named '%s', or 'self' or 'none'", alias, alias)
	case slices.Contains(b.libraries, alias):
		b.errorf(value.Pos, "checkout '%s' names a template library, which has no files to check out; use it only in template references", alias)
	}
	s.Kind, s.Repository = plan.StepCheckout, alias
	for _, k := range checkoutKeys {
		if v := f[k]; v != nil {
			if s.Checkout == nil {
				s.Checkout = map[string]string{}
			}
			s.Checkout[k] = b.text(v, k)
			if strings.Contains(s.Checkout[k], "$(") {
				continue // a runtime variable; the agent checks the value it expands to
			}
			switch k {
			case "clean", "persistCredentials", "workspaceRepo":
				b.boolean(v, false)
			case "fetchDepth":
				b.number(v, 0)
			}
		}
	}
	if v := f["fetchTags"]; v != nil && strings.EqualFold(s.Checkout["fetchTags"], "true") {
		b.errorf(v.Pos, "'fetchTags: true' is not supported: the git proxy sends no tags; remove it or set it to false")
	}
	// shortcut: submodules cannot be fetched through the proxy, pin and serve each submodule commit when teams need them (TD-54)
	if v := f["submodules"]; v != nil && v.Kind == ytree.Scalar && !strings.EqualFold(s.Checkout["submodules"], "false") {
		b.errorf(v.Pos, "'submodules: %s' is not supported: the git proxy serves only the pinned commit; remove it or set it to false", v.Value)
	}
	s.DisplayName = b.textOr(f["displayName"], "Checkout "+alias)
	return s
}

func keyOf(n *ytree.Node, key string) *ytree.Node {
	for _, p := range n.Pairs {
		if p.Key.Value == key {
			return p.Key
		}
	}
	return nil
}

// firstLine names a script step that has no displayName: its first line, cut at 60 characters.
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	line = strings.TrimSpace(line)
	if r := []rune(line); len(r) > 60 {
		line = string(r[:60]) + "..."
	}
	return line
}

// condition parse-checks a runtime condition. counter() is not allowed in one.
func (b *builder) condition(n *ytree.Node) string {
	if n == nil {
		return DefaultCondition
	}
	text := b.text(n, "condition")
	b.runtimeExpr(n, text, "condition", false)
	return text
}

// runtimeExpr checks a runtime expression: syntax, function names and arity. counter() is
// allowed only as the whole expression of a variable's $[ ] value.
func (b *builder) runtimeExpr(at *ytree.Node, src, what string, counterOK bool) {
	ast, err := expr.Parse(src)
	if err == nil {
		err = expr.Check(ast, expr.Runtime)
	}
	if err != nil {
		var msg string
		if xe, ok := err.(*expr.Error); ok {
			msg = xe.Msg
		} else {
			msg = err.Error()
		}
		b.errorf(at.Pos, "%s: %s", what, msg)
		return
	}
	whole, _ := ast.(*expr.Call)
	if c := findCall(ast, "counter"); c != nil && !(counterOK && whole == c) {
		b.errorf(at.Pos, "%s: counter() is allowed only as the whole $[ ] value of a variable", what)
	}
}

func findCall(n expr.Node, name string) *expr.Call {
	switch n := n.(type) {
	case *expr.Call:
		if strings.EqualFold(n.Name, name) {
			return n
		}
		for _, a := range n.Args {
			if c := findCall(a, name); c != nil {
				return c
			}
		}
	case *expr.Member:
		return findCall(n.Target, name)
	case *expr.Wildcard:
		return findCall(n.Target, name)
	case *expr.Index:
		if c := findCall(n.Target, name); c != nil {
			return c
		}
		return findCall(n.Index, name)
	}
	return nil
}

var reservedPrefixes = []string{"BUILD.", "SYSTEM.", "AGENT.", "ENVIRONMENT.", "STRATEGY.", "PIPELINE.", "RESOURCES."}

// checkVarName rejects names that would shadow predefined variables, which approved templates
// trust for branch checks, and names that start with secret.
func (b *builder) checkVarName(k *ytree.Node) {
	name := expr.Fold(k.Value)
	if name == "SYSTEM.DEBUG" {
		return
	}
	for _, p := range reservedPrefixes {
		if strings.HasPrefix(name, p) {
			b.errorf(k.Pos, "variable '%s' uses the reserved prefix '%s'; predefined variables cannot be set in YAML", k.Value, k.Value[:len(p)])
			return
		}
	}
	if strings.HasPrefix(name, "SECRET") {
		b.errorf(k.Pos, "variable '%s' starts with 'secret', which is reserved", k.Value)
	}
}

// variables decodes a map-form or list-form variables block into Plan entries.
func (b *builder) variables(n *ytree.Node) []plan.Variable {
	out := []plan.Variable{}
	if n == nil || n.IsNull() {
		return out
	}
	add := func(k, v *ytree.Node, readonly bool) {
		b.checkVarName(k)
		if v == nil {
			empty := ""
			out = append(out, plan.Variable{Name: k.Value, Value: &empty, Readonly: readonly})
			return
		}
		if v.Kind != ytree.Scalar {
			b.errorf(v.Pos, "variable '%s' must be text, not %s", k.Value, ytree.Describe(v))
			return
		}
		val, runtime := v.Value, false
		switch t := strings.TrimSpace(val); {
		case strings.HasPrefix(t, "$$["):
			val = strings.Replace(val, "$$[", "$[", 1)
		case strings.HasPrefix(t, "$[") && strings.HasSuffix(t, "]"):
			runtime = true
			b.runtimeExpr(v, t[2:len(t)-1], "variable '"+k.Value+"'", true)
		case strings.Contains(val, "$["):
			b.errorf(v.Pos, "variable '%s': a runtime expression $[ ] must be the whole value", k.Value)
		}
		out = append(out, plan.Variable{Name: k.Value, Value: &val, Readonly: readonly, Runtime: runtime})
	}
	switch n.Kind {
	case ytree.Map:
		for _, p := range n.Pairs {
			add(p.Key, p.Value, false)
		}
	case ytree.List:
		for _, item := range n.Items {
			f := b.fields(item, "variable", varItemKeys, "a variables entry")
			switch {
			case f["group"] != nil:
				if f["name"] != nil || f["value"] != nil {
					b.errorf(item.Pos, "a variables entry has either 'group' or 'name' and 'value'")
				}
				out = append(out, plan.Variable{Group: b.text(f["group"], "group")})
			case f["name"] != nil:
				add(f["name"], f["value"], b.boolean(f["readonly"], false))
			default:
				b.errorf(item.Pos, "a variables entry needs 'name' and 'value', or 'group'")
			}
		}
	default:
		b.errorf(n.Pos, "variables must be a mapping or a list")
	}
	return out
}

// resources decodes resources.repositories (pinned before expansion; checked here for keys),
// resources.pipelines and resources.containers.
func (b *builder) resources(n *ytree.Node) ([]plan.Pipeline, []plan.Container) {
	out := []plan.Pipeline{}
	if n == nil {
		return out, nil
	}
	f := b.fields(n, "resources", resourceKeys, "resources")
	var ctrs []plan.Container
	if v := f["containers"]; v != nil && !b.raw { // may hold template expressions before expansion
		if v.Kind != ytree.List && !v.IsNull() {
			b.errorf(v.Pos, "resources.containers must be a list")
		}
		b.ctrs = map[string]*plan.Container{}
		for _, item := range v.Items {
			c := b.container(item, false)
			if c.Alias == "" {
				continue
			}
			if b.ctrs[c.Alias] != nil {
				b.errorf(item.Pos, "container resource '%s' is declared twice", c.Alias)
				continue
			}
			b.ctrs[c.Alias] = c
			ctrs = append(ctrs, *c)
		}
	}
	if v := f["repositories"]; v != nil && v.Kind == ytree.List {
		for _, item := range v.Items {
			rf := b.fields(item, "repository", repoKeys, "a repository resource")
			if a := rf["repository"]; a != nil {
				b.repos = append(b.repos, a.Value)
			}
			if t := rf["type"]; t != nil && b.oneOf(t, "git", "git", "github", "gitlab", "library") == "library" {
				if a := rf["repository"]; a != nil {
					b.libraries = append(b.libraries, a.Value)
				}
				for _, k := range []string{"endpoint", "trigger"} {
					if v := rf[k]; v != nil {
						b.errorf(v.Pos, "a repository resource of type library has no '%s': the library is kept on this server", k)
					}
				}
				continue
			}
			if t := rf["trigger"]; t != nil && rf["repository"] != nil {
				for _, k := range []string{"name", "endpoint", "trigger"} {
					if v := rf[k]; v != nil {
						b.noTemplateExpr(v, k)
					}
				}
				b.trig.Repositories = append(b.trig.Repositories, RepositoryTrigger{Alias: rf["repository"].Value,
					Name: b.textOr(rf["name"], ""), Endpoint: b.textOr(rf["endpoint"], ""), Trigger: b.trigger(t, "trigger")})
			}
		}
	}
	if v := f["pipelines"]; v != nil {
		b.noTemplateExpr(v, "resources.pipelines")
		if v.Kind != ytree.List {
			b.errorf(v.Pos, "resources.pipelines must be a list")
			return out, ctrs
		}
		for _, item := range v.Items {
			pf := b.fields(item, "pipeline", pipelineKeys, "a pipeline resource")
			if pf["pipeline"] == nil || pf["source"] == nil {
				b.errorf(item.Pos, "a pipeline resource needs 'pipeline', its alias, and 'source'")
				continue
			}
			p := plan.Pipeline{Alias: b.text(pf["pipeline"], "pipeline"), Source: b.text(pf["source"], "source"),
				Project: b.textOr(pf["project"], ""), Version: b.textOr(pf["version"], ""), Branch: b.textOr(pf["branch"], "")}
			if t := pf["tags"]; t != nil {
				p.Tags = b.stringList(t, "tags")
			}
			if slices.Contains(b.pipelines, p.Alias) {
				b.errorf(pf["pipeline"].Pos, "pipeline resource '%s' is declared twice", p.Alias)
			}
			b.pipelines = append(b.pipelines, p.Alias)
			out = append(out, p)
			if t := pf["trigger"]; t != nil {
				b.trig.Pipelines = append(b.trig.Pipelines, b.pipelineTrigger(p, t))
			}
		}
	}
	return out, ctrs
}

// noTemplateExpr rejects ${{ }} in keys the server reads before it has a trigger context.
func (b *builder) noTemplateExpr(n *ytree.Node, key string) {
	if n.Kind == ytree.Scalar && strings.Contains(n.Value, "${{") {
		b.errorf(n.Pos, "'${{ }}' is not allowed in '%s': the server reads it before it has a trigger context", key)
		return
	}
	for _, p := range n.Pairs {
		b.noTemplateExpr(p.Key, key)
		b.noTemplateExpr(p.Value, key)
	}
	for _, it := range n.Items {
		b.noTemplateExpr(it, key)
	}
}

var namePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// name reads a stage, job, step or matrix leg name: letters, digits and _, not starting with
// a digit.
func (b *builder) name(n *ytree.Node, what string) string {
	s := b.text(n, what+" name")
	if s != "" && !namePattern.MatchString(s) {
		b.errorf(n.Pos, "%s name '%s' may use only letters, digits and '_', and must not start with a digit", what, s)
	}
	return s
}

func (b *builder) text(n *ytree.Node, what string) string {
	if n.Kind != ytree.Scalar {
		b.errorf(n.Pos, "%s must be text, not %s", what, ytree.Describe(n))
		return ""
	}
	return n.Value
}

func (b *builder) textOr(n *ytree.Node, def string) string {
	if n == nil || n.IsNull() {
		return def
	}
	return b.text(n, "this value")
}

func (b *builder) boolean(n *ytree.Node, def bool) bool {
	if n == nil {
		return def
	}
	switch {
	case n.Kind == ytree.Scalar && strings.EqualFold(n.Value, "true"):
		return true
	case n.Kind == ytree.Scalar && strings.EqualFold(n.Value, "false"):
		return false
	}
	b.errorf(n.Pos, "must be true or false, not %s", ytree.Describe(n))
	return def
}

func (b *builder) number(n *ytree.Node, def int) int {
	if n == nil {
		return def
	}
	if n.Kind == ytree.Scalar {
		if v, err := strconv.Atoi(strings.TrimSpace(n.Value)); err == nil && v >= 0 {
			return v
		}
	}
	b.errorf(n.Pos, "must be a whole number, not %s", ytree.Describe(n))
	return def
}

func (b *builder) oneOf(n *ytree.Node, def string, allowed ...string) string {
	if n == nil {
		return def
	}
	if n.Kind == ytree.Scalar && slices.Contains(allowed, n.Value) {
		return n.Value
	}
	b.errorf(n.Pos, "must be %s, not %s", strings.Join(allowed, " or "), ytree.Describe(n))
	return def
}

// stringList reads a string, or a list of strings.
func (b *builder) stringList(n *ytree.Node, what string) []string {
	out := []string{}
	switch {
	case n.IsNull():
	case n.Kind == ytree.Scalar:
		out = append(out, n.Value)
	case n.Kind == ytree.List:
		for _, it := range n.Items {
			out = append(out, b.text(it, what+" entry"))
		}
	default:
		b.errorf(n.Pos, "%s must be text or a list, not %s", what, ytree.Describe(n))
	}
	return out
}

func (b *builder) stringMap(n *ytree.Node, what string) map[string]string {
	out := map[string]string{}
	if n.Kind != ytree.Map {
		b.errorf(n.Pos, "%s must be a mapping", what)
		return out
	}
	for _, p := range n.Pairs {
		out[p.Key.Value] = b.text(p.Value, what+" value")
	}
	return out
}

// data converts free-form YAML, such as templateContext, for the Plan.
func data(n *ytree.Node) any {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case ytree.Map:
		m := map[string]any{}
		for _, p := range n.Pairs {
			m[p.Key.Value] = data(p.Value)
		}
		return m
	case ytree.List:
		l := make([]any, len(n.Items))
		for i, it := range n.Items {
			l[i] = data(it)
		}
		return l
	}
	return n.Value
}
