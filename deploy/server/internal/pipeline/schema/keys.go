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
	envKeys        = []string{"name", "resourceName", "resourceId", "resourceType", "tags"}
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

// StepKinds are the kinds a step may take, offered after "- " in a steps list.
func StepKinds() []string { return stepKinds }

// Rejected maps "<level>.<key>" to the reason the validator rejects it, for the editor's hover
// docs, so a user sees why a key is refused.
func Rejected() map[string]string { return rejected }
