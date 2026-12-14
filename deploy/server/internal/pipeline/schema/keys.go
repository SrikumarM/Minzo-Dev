// SPDX-License-Identifier: Apache-2.0

package schema

// The keys each level accepts (docs/yaml-reference.md). A key outside its list is an unknown
// key with a did-you-mean suggestion, unless rejected below with a reason.
var (
	rootKeys       = []string{"name", "appendCommitMessageToRunName", "trigger", "pr", "schedules", "parameters", "resources", "variables", "pool", "lockBehavior", "stages", "jobs", "steps"}
	stepsRootKeys  = []string{"condition", "continueOnError", "timeoutInMinutes", "cancelTimeoutInMinutes", "strategy", "workspace", "templateContext", "container", "services"}
	stageKeys      = []string{"stage", "displayName", "dependsOn", "condition", "variables", "pool", "jobs", "lockBehavior", "trigger", "isSkippable", "templateContext"}
	jobKeys        = []string{"job", "displayName", "dependsOn", "condition", "continueOnError", "timeoutInMinutes", "cancelTimeoutInMinutes", "variables", "pool", "strategy", "workspace", "steps", "templateContext", "container", "services"}
	deploymentKeys = []string{"deployment", "environment", "strategy", "displayName", "dependsOn", "condition", "continueOnError", "timeoutInMinutes", "cancelTimeoutInMinutes", "variables", "pool", "workspace", "templateContext", "container", "services"}
	matrixKeys     = []string{"matrix", "maxParallel", "parallel"}
	runOnceKeys    = []string{"preDeploy", "deploy", "routeTraffic", "postRouteTraffic", "on"}
	rollingKeys    = []string{"maxParallel", "preDeploy", "deploy", "routeTraffic", "postRouteTraffic", "on"}
	onKeys         = []string{"failure", "success"}
	hookKeys       = []string{"steps"}
	poolKeys       = []string{"name", "demands"}
	envKeys        = []string{"name", "resourceName", "resourceId", "resourceType", "tags", "offlineTargets"}
	workspaceKeys  = []string{"clean"}
	varItemKeys    = []string{"name", "value", "readonly", "group"}
	resourceKeys   = []string{"repositories", "pipelines", "containers"}
	repoKeys       = []string{"repository", "type", "name", "ref", "endpoint", "trigger"}
	containerKeys  = []string{"container", "image", "endpoint", "env", "ports", "volumes", "options", "mapDockerSocket", "mountReadOnly"}
	mountKeys      = []string{"work", "externals", "tools", "tasks"}
	pipelineKeys   = []string{"pipeline", "source", "project", "version", "branch", "tags", "trigger"}
	pipeTrigKeys   = []string{"enabled", "branches", "stages", "tags"}
	triggerKeys    = []string{"batch", "branches", "paths", "tags"}
	prKeys         = []string{"autoCancel", "drafts", "branches", "paths"}
	scheduleKeys   = []string{"cron", "displayName", "branches", "batch", "always"}
	filterKeys     = []string{"include", "exclude"}
	stepKinds      = []string{"script", "bash", "pwsh", "powershell", "publish", "download", "checkout", "task"}
	commonStepKeys = []string{"displayName", "name", "condition", "continueOnError", "enabled", "env", "timeoutInMinutes", "retryCountOnTaskFailure"}
	scriptKeys     = []string{"workingDirectory", "failOnStderr"}
	psKeys         = []string{"workingDirectory", "failOnStderr", "errorActionPreference", "ignoreLASTEXITCODE"}
	checkoutKeys   = []string{"clean", "fetchDepth", "fetchTags", "persistCredentials", "submodules", "path", "sparseCheckoutDirectories", "sparseCheckoutPatterns", "workspaceRepo"}
	hookNames      = map[string]string{"preDeploy": "preDeploy", "deploy": "deploy", "routeTraffic": "routeTraffic", "postRouteTraffic": "postRouteTraffic", "failure": "onFailure", "success": "onSuccess"}
)

// rejected maps "level.key" to the reason docs/yaml-reference.md gives for rejecting it.
var rejected = map[string]string{
	"pool.vmImage":         "there are no hosted agents; use 'pool.name'",
	"strategy.canary":      "only runOnce and rolling exist",
	"resources.builds":     "build resources are not supported",
	"resources.packages":   "package resources are not supported",
	"resources.webhooks":   "webhook resources are not supported",
	"checkout.lfs":         "git LFS is not shipped",
	"checkout.fetchFilter": "the git proxy serves only the pinned commit, not a partial clone",
	"hook.pool":            "all hooks of a target run on one agent; set 'pool' on the deployment",
}

// Keys returns the keys each editor context accepts, for the YAML editor's schema completion
// (plan A0, GET /api/pipeline-schema). The context names are what the web completion source derives
// from the YAML tree. The step kinds fold in the common step keys and "target" the way decode.go's
// step() composes them, so completion never offers a key the validator would reject.
func Keys() map[string][]string {
	step := func(extra ...string) []string {
		return append(append(append([]string{}, commonStepKeys...), extra...), "target")
	}
	return map[string][]string{
		"root":       rootKeys,
		"stepsRoot":  stepsRootKeys,
		"stage":      stageKeys,
		"job":        jobKeys,
		"deployment": deploymentKeys,
		"matrix":     matrixKeys,
		"runOnce":    runOnceKeys,
		"rolling":    rollingKeys,
		"on":         onKeys,
		"hook":       hookKeys,
		"pool":       poolKeys,
		"env":        envKeys,
		"workspace":  workspaceKeys,
		"variable":   varItemKeys,
		"resources":  resourceKeys,
		"repository": repoKeys,
		"container":  containerKeys,
		"mount":      mountKeys,
		"pipeline":   pipelineKeys,
		"pipeTrig":   pipeTrigKeys,
		"trigger":    triggerKeys,
		"pr":         prKeys,
		"schedule":   scheduleKeys,
		"filter":     filterKeys,
		"script":     step(scriptKeys...),
		"bash":       step(scriptKeys...),
		"pwsh":       step(psKeys...),
		"powershell": step(psKeys...),
		"publish":    step("artifact"),
		"download":   step("artifact", "patterns"),
		"task":       step("inputs"),
		// checkout always runs on the host, so it takes no 'target'.
		"checkout": append(append([]string{}, commonStepKeys...), checkoutKeys...),
	}
}

// keyDocs is one short line per key for the editor's hover docs (docs/yaml-reference.md). A key that
// means the same wherever it is reachable is listed bare; a key whose meaning depends on where it
// sits is listed only as "<context>.<key>", because a bare line would misexplain it somewhere. The
// web hover looks up "<context>.<key>" first, then the bare key, so a context line always wins. Only
// contexts the editor's completion can reach are worth an entry; the rest is never shown.
var keyDocs = map[string]string{
	// Universal keys (same meaning in every context that accepts them).
	"displayName":             "A human-readable name shown in the UI instead of the identifier.",
	"dependsOn":               "The stages or jobs that must finish before this one starts. An empty list removes the default order.",
	"condition":               "An expression that decides whether this runs. The default is succeeded(), so it runs only when what it depends on passed.",
	"continueOnError":         "When true, a failure here does not fail the pipeline; the result is shown as succeeded with issues.",
	"timeoutInMinutes":        "How long this may run before it is cancelled. 0 means the maximum (360 minutes).",
	"cancelTimeoutInMinutes":  "How long steps that run after a cancel are given before they are killed.",
	"variables":               "Name/value variables available as $(name) in this scope and the scopes inside it.",
	"stages":                  "The stages of the pipeline, run in dependsOn order, by default one after another.",
	"jobs":                    "The jobs of this scope. Jobs with no dependsOn run in parallel.",
	"steps":                   "The steps run in order on one agent.",
	"demands":                 "Capabilities an agent must have to run this, such as 'docker' or 'Agent.OS -equals Linux'.",
	"parameters":              "Runtime parameters the pipeline asks for when it is queued.",
	"resources":               "External repositories, pipelines and container images this pipeline uses.",
	"schedules":               "Cron schedules that start the pipeline automatically.",
	"pr":                      "Which pull-request branches and paths trigger the pipeline.",
	"matrix":                  "Run the job once per named set of variables.",
	"maxParallel":             "The most instances to run at the same time.",
	"env":                     "Environment variables for this step's process.",
	"inputs":                  "The task's inputs, by name.",
	"workingDirectory":        "The directory the script runs in.",
	"failOnStderr":            "When true, any output on stderr fails the step.",
	"artifact":                "The name of the pipeline artifact to publish or download.",
	"retryCountOnTaskFailure": "How many times to retry the task if it fails, up to 10.",
	// pool: a block in root/stage/job, naming the agent pool and its demands.
	"pool":         "The agent pool this runs on, with optional demands. Use pool.name; there are no hosted agents.",
	"lockBehavior": "How this competes for the pipeline's exclusive lock: 'sequential' waits, 'runLatest' keeps only the newest.",
	// Context-specific keys (ambiguous, so never listed bare).
	"stage.stage":            "The stage's identifier, unique in the pipeline.",
	"job.job":                "The job's identifier, unique in its stage.",
	"deployment.deployment":  "The deployment job's identifier, unique in its stage.",
	"deployment.environment": "The environment this deploys to; its approvals and checks gate the job.",
	"deployment.strategy":    "How the deployment runs: runOnce or rolling.",
	"job.strategy":           "How the job runs: a matrix or a parallel count.",
	"root.trigger":           "Which branches, paths and tags start the pipeline on a push. 'none' disables CI triggers.",
	"stage.trigger":          "Set to manual to make the stage wait to be started by hand.",
	"repository.trigger":     "Whether a change in this repository triggers the pipeline.",
	"pipeline.trigger":       "Whether a run of the source pipeline triggers this one.",
	"workspace.clean":        "What to delete before the job: outputs, resources or all.",
	"checkout.clean":         "When true, undo changes and remove untracked files before fetching.",
	"pool.name":              "The name of the agent pool.",
	"variable.name":          "The variable's name, used as $(name).",
	"variable.value":         "The variable's value.",
	"variable.group":         "A variable group to import, instead of name/value.",
	"repository.repository":  "The alias this repository is referred to by, such as in checkout.",
	"pipeline.pipeline":      "The alias this pipeline resource is referred to by.",
	"container.container":    "The alias this container resource is referred to by.",
	"container.image":        "The container image, such as 'node:20'.",
	"pipeline.tags":          "Only consume runs of the source pipeline that carry all these tags.",
	// Step kinds.
	"task":       "Run a task by name and version, such as 'task: Docker@1', with its inputs.",
	"script":     "Run a command line (cmd on Windows, bash on Linux and macOS).",
	"bash":       "Run a script with bash.",
	"pwsh":       "Run a script with PowerShell Core.",
	"powershell": "Run a script with Windows PowerShell.",
	"publish":    "Publish a path as a pipeline artifact.",
	"download":   "Download a pipeline artifact.",
	"checkout":   "Check out a repository. 'self' is the pipeline's own repository.",
}

// Docs maps a key, or "<context>.<key>", to its one-line hover description, for the YAML editor's
// hover docs (GET /api/pipeline-schema). Static per build.
func Docs() map[string]string { return keyDocs }

// StepKinds are the kinds a step may take, offered after "- " in a steps list.
func StepKinds() []string { return stepKinds }

// Rejected maps "<level>.<key>" to the reason the validator rejects it, for the editor's hover
// docs, so a user sees why a key is refused.
func Rejected() map[string]string { return rejected }
