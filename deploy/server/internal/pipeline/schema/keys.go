// SPDX-License-Identifier: Apache-2.0

package schema

// The keys each level accepts (docs/yaml-reference.md). A key outside its list is an unknown
// key with a did-you-mean suggestion, unless rejected below with a reason.
var (
	rootKeys       = []string{"name", "appendCommitMessageToRunName", "trigger", "pr", "schedules", "parameters", "resources", "variables", "pool", "lockBehavior", "stages", "jobs", "steps"}
	stepsRootKeys  = []string{"condition", "continueOnError", "timeoutInMinutes", "cancelTimeoutInMinutes", "strategy", "workspace", "templateContext"}
	stageKeys      = []string{"stage", "displayName", "dependsOn", "condition", "variables", "pool", "jobs", "lockBehavior", "trigger", "isSkippable", "templateContext"}
	jobKeys        = []string{"job", "displayName", "dependsOn", "condition", "continueOnError", "timeoutInMinutes", "cancelTimeoutInMinutes", "variables", "pool", "strategy", "workspace", "steps", "templateContext"}
	deploymentKeys = []string{"deployment", "environment", "strategy", "displayName", "dependsOn", "condition", "continueOnError", "timeoutInMinutes", "cancelTimeoutInMinutes", "variables", "pool", "workspace", "templateContext"}
	matrixKeys     = []string{"matrix", "maxParallel", "parallel"}
	runOnceKeys    = []string{"preDeploy", "deploy", "routeTraffic", "postRouteTraffic", "on"}
	rollingKeys    = []string{"maxParallel", "preDeploy", "deploy", "routeTraffic", "postRouteTraffic", "on"}
	onKeys         = []string{"failure", "success"}
	hookKeys       = []string{"steps"}
	poolKeys       = []string{"name", "demands"}
	envKeys        = []string{"name", "resourceName", "resourceId", "resourceType", "tags"}
	workspaceKeys  = []string{"clean"}
	varItemKeys    = []string{"name", "value", "readonly", "group"}
	resourceKeys   = []string{"repositories", "pipelines"}
	repoKeys       = []string{"repository", "type", "name", "ref", "endpoint", "trigger"}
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

// postV1 lists keys that v1 rejects as "not supported yet" (docs/roadmap.md, post-v1).
var postV1 = map[string]bool{
	"job.container": true, "job.services": true, "deployment.container": true, "deployment.services": true,
	"root.container": true, "root.services": true, "resources.containers": true, "step.target": true,
}
