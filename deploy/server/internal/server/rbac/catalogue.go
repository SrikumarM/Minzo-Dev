// SPDX-License-Identifier: Apache-2.0

package rbac

import "strings"

// Permission is a permission id from the catalogue, or a route marker.
type Permission string

// The catalogue permissions (docs/rbac.md, plan R16).
const (
	DashboardView             Permission = "dashboard.view"
	PipelinesView             Permission = "pipelines.view"
	PipelinesCreate           Permission = "pipelines.create"
	PipelinesMove             Permission = "pipelines.move"
	PipelinesEdit             Permission = "pipelines.edit"
	PipelinesDelete           Permission = "pipelines.delete"
	PipelinesFoldersCreate    Permission = "pipelines.folders.create"
	PipelinesFoldersDelete    Permission = "pipelines.folders.delete"
	RunsView                  Permission = "runs.view"
	RunsQueue                 Permission = "runs.queue"
	RunsCancel                Permission = "runs.cancel"
	RunsAuthorize             Permission = "runs.authorize"
	RunsStageStart            Permission = "runs.stage.start"
	RunsRerun                 Permission = "runs.rerun"
	RunsRetain                Permission = "runs.retain"
	RunsDelete                Permission = "runs.delete"
	ApprovalsView             Permission = "approvals.view"
	ApprovalsDecide           Permission = "approvals.decide"
	EnvironmentsView          Permission = "environments.view"
	EnvironmentsCreate        Permission = "environments.create"
	EnvironmentsEdit          Permission = "environments.edit"
	EnvironmentsChecksEdit    Permission = "environments.checks.edit"
	EnvironmentsResourcesEdit Permission = "environments.resources.edit"
	EnvironmentsPoolsAdd      Permission = "environments.pools.add"
	EnvironmentsDelete        Permission = "environments.delete"
	TemplatesView             Permission = "templates.view"
	TemplatesCreate           Permission = "templates.create"
	TemplatesEdit             Permission = "templates.edit"
	TemplatesDelete           Permission = "templates.delete"
	PoolsView                 Permission = "pools.view"
	PoolsCreate               Permission = "pools.create"
	PoolsDelete               Permission = "pools.delete"
	AgentsView                Permission = "agents.view"
	AgentsEdit                Permission = "agents.edit"
	AgentsUpdate              Permission = "agents.update"
	AgentsDelete              Permission = "agents.delete"
	BinariesView              Permission = "binaries.view"
	BinariesManage            Permission = "binaries.manage"
	RegTokensView             Permission = "regtokens.view"
	RegTokensCreate           Permission = "regtokens.create"
	RegTokensRevoke           Permission = "regtokens.revoke"
	RegTokensRenew            Permission = "regtokens.renew"
	RegTokensRotate           Permission = "regtokens.rotate"
	ConnectionsView           Permission = "connections.view"
	ConnectionsCreate         Permission = "connections.create"
	ConnectionsEdit           Permission = "connections.edit"
	ConnectionsDelete         Permission = "connections.delete"
	NotificationsView         Permission = "notifications.view"
	NotificationsEdit         Permission = "notifications.edit"
	VariableGroupsView        Permission = "variablegroups.view"
	VariableGroupsCreate      Permission = "variablegroups.create"
	VariableGroupsEdit        Permission = "variablegroups.edit"
	VariableGroupsDelete      Permission = "variablegroups.delete"
	SecureFilesView           Permission = "securefiles.view"
	SecureFilesUpload         Permission = "securefiles.upload"
	SecureFilesDelete         Permission = "securefiles.delete"
	SecureFilesEdit           Permission = "securefiles.edit"
	SecureFilesChecksEdit     Permission = "securefiles.checks.edit"
	UsersView                 Permission = "users.view"
	UsersCreate               Permission = "users.create"
	UsersEdit                 Permission = "users.edit"
	UsersDisable              Permission = "users.disable"
	UsersResetPassword        Permission = "users.resetpassword"
	UsersTokens               Permission = "users.tokens"
	RolesView                 Permission = "roles.view"
	RolesCreate               Permission = "roles.create"
	RolesEdit                 Permission = "roles.edit"
	RolesDelete               Permission = "roles.delete"
	ProjectsView              Permission = "projects.view"
	ProjectsCreate            Permission = "projects.create"
	ProjectsDelete            Permission = "projects.delete"
	RequestsView              Permission = "requests.view"
	RequestsApprove           Permission = "requests.approve"
	RequestsManage            Permission = "requests.manage"
	AuditView                 Permission = "audit.view"
	AuditVerify               Permission = "audit.verify"
	TasksView                 Permission = "tasks.view"
	TasksImport               Permission = "tasks.import"
	TasksDelete               Permission = "tasks.delete"
	RetentionView             Permission = "retention.view"
	RetentionEdit             Permission = "retention.edit"
	RetentionDefaultsView     Permission = "retentiondefaults.view"
	RetentionDefaultsEdit     Permission = "retentiondefaults.edit"
	BackupsView               Permission = "backups.view"
	BackupsManage             Permission = "backups.manage"
	BackupsRestore            Permission = "backups.restore"
	AuthView                  Permission = "auth.view"
	AuthManage                Permission = "auth.manage"
	SecurityView              Permission = "security.view"
	SecurityManage            Permission = "security.manage"
	MfaView                   Permission = "mfa.view"
	MfaManage                 Permission = "mfa.manage"
	OrgView                   Permission = "org.view"
	OrgSettingsManage         Permission = "org.settings.manage"
	BrandingView              Permission = "branding.view"
	BrandingManage            Permission = "branding.manage"
	GuideView                 Permission = "guide.view"
)

// Route markers that are not permissions: Authenticated needs only a signed-in caller, Public
// needs no credential at all.
const (
	Authenticated Permission = "(authenticated)"
	Public        Permission = "(public)"
)

// Judged says which of a caller's role assignments a permission, or a route, is judged on.
type Judged int

const (
	// Global is judged on the global assignment only, wherever it is asked: the objects it guards
	// have no project. It is the zero value, so a route that forgets its scope is judged strictly.
	Global Judged = iota
	// Project is judged on the caller's assignment in the project, else their global one. A route
	// judged in a project reads the {p} path value, or, without one, passes a caller who holds the
	// permission anywhere; the handler then checks the loaded object's project with access.
	Project
	// Any takes the widest scope over every assignment.
	Any
)

func (j Judged) MarshalText() ([]byte, error) {
	return []byte([...]string{"global", "project", "any"}[j]), nil
}

// Scope is how far a grant reaches: None, Own (the caller's own items, plan R18) or All.
type Scope int

const (
	None Scope = iota
	Own
	All
)

// String returns none, own or all; own and all are the role_grants.scope values.
func (s Scope) String() string { return [...]string{"none", "own", "all"}[s] }

// ParseScope reads a role_grants.scope value: own is Own, anything else All.
func ParseScope(s string) Scope {
	if s == "own" {
		return Own
	}
	return All
}

func (s Scope) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// Entry is one catalogue permission: Area is the plan R16 area it belongs to, Screen the sidebar
// screen it is shown on, Label what it allows. Ownable entries can be granted at Own.
// regtokens.create is not: a token takes over any agent name in its pools, whoever registered it,
// so Own could not confine what the token does, and an edit reuses it for the same reason.
type Entry struct {
	ID      Permission `json:"id"`
	Area    string     `json:"area"`
	Screen  string     `json:"screen"`
	Label   string     `json:"label"`
	Judged  Judged     `json:"judged"`
	Ownable bool       `json:"ownable"`
}

// Catalogue is every permission, in sidebar menu order (plan R10, R16). It changes only with a
// release; GET /api/permissions serves it.
var Catalogue = []Entry{
	{DashboardView, "Dashboard", "Dashboard", "View the dashboard", Project, true},
	{PipelinesView, "Pipelines", "Pipelines", "View pipelines", Project, true},
	{PipelinesCreate, "Pipelines", "Pipelines", "Create pipelines", Project, true},
	{PipelinesMove, "Pipelines", "Pipelines", "Move pipelines to a folder", Project, true},
	{PipelinesEdit, "Pipelines", "Pipelines", "Rename pipelines and change their YAML path and default branch", Project, true},
	{PipelinesDelete, "Pipelines", "Pipelines", "Delete pipelines that have no runs", Project, true},
	{PipelinesFoldersCreate, "Pipelines", "Pipelines", "Create pipeline folders", Project, true},
	{PipelinesFoldersDelete, "Pipelines", "Pipelines", "Delete empty pipeline folders", Project, true},
	{RunsView, "Runs", "Pipelines", "View runs, their timeline, logs and current deployments", Project, true},
	{RunsQueue, "Runs", "Pipelines", "Queue runs and read their parameters", Project, true},
	{RunsCancel, "Runs", "Pipelines", "Cancel runs", Project, true},
	{RunsAuthorize, "Runs", "Pipelines", "Authorize runs from forks", Project, true},
	{RunsStageStart, "Runs", "Pipelines", "Start manual stages", Project, true},
	{RunsRerun, "Runs", "Pipelines", "Rerun stages and jobs of finished runs", Project, true},
	{RunsRetain, "Runs", "Pipelines", "Retain runs and release leases", Project, true},
	{RunsDelete, "Runs", "Pipelines", "Delete finished runs that hold no pin; at All, also a pipeline with all its runs", Project, true},
	{ApprovalsView, "Approvals", "Pipelines", "View approvals", Project, true},
	{ApprovalsDecide, "Approvals", "Pipelines", "Approve or reject releases", Project, false},
	{EnvironmentsView, "Environments", "Environments", "View environments", Project, true},
	{EnvironmentsCreate, "Environments", "Environments", "Create environments", Project, true},
	{EnvironmentsEdit, "Environments", "Environments", "Reorder the delivery path, set the production flag, and remove environments with a project", Project, true},
	{EnvironmentsChecksEdit, "Environments", "Environments", "Edit approvals and checks", Project, true},
	{EnvironmentsResourcesEdit, "Environments", "Environments", "Edit and remove resources", Project, true},
	{EnvironmentsPoolsAdd, "Environments", "Environments", "Add a pool to an environment as a deployment target; also needs Edit and remove resources", Global, false},
	{EnvironmentsDelete, "Environments", "Environments", "Delete an environment, and with force detach its resources", Project, true},
	{TemplatesView, "Templates", "Templates", "View template libraries and their history", Global, true},
	{TemplatesCreate, "Templates", "Templates", "Create template libraries", Global, true},
	{TemplatesEdit, "Templates", "Templates", "Change template files, tags and the projects a library applies to, restore versions, and sync with git", Global, true},
	{TemplatesDelete, "Templates", "Templates", "Delete template libraries", Global, true},
	{PoolsView, "Pools", "Pools and agents", "View pools", Global, false},
	{PoolsCreate, "Pools", "Pools and agents", "Create pools and change their settings", Global, false},
	{PoolsDelete, "Pools", "Pools and agents", "Delete pools, and with force their agents", Global, false},
	{AgentsView, "Agents", "Pools and agents", "View agents", Global, true},
	{AgentsEdit, "Agents", "Pools and agents", "Enable, disable and edit agents", Global, true},
	{AgentsUpdate, "Agents", "Pools and agents", "Update agents to the build the server offers", Global, true},
	{AgentsDelete, "Agents", "Pools and agents", "Delete agents", Global, true},
	{BinariesView, "Binaries", "Agent binaries", "View agent packages, install commands and uploaded versions", Global, false},
	{BinariesManage, "Binaries", "Agent binaries", "Upload and delete agent versions", Global, false},
	{RegTokensView, "Tokens", "Tokens", "View registration tokens", Global, true},
	{RegTokensCreate, "Tokens", "Tokens", "Create and edit registration tokens", Global, false},
	{RegTokensRevoke, "Tokens", "Tokens", "Revoke registration tokens", Global, true},
	{RegTokensRenew, "Tokens", "Tokens", "Extend the expiry of registration tokens", Global, true},
	{RegTokensRotate, "Tokens", "Tokens", "Rotate the value of registration tokens", Global, true},
	{ConnectionsView, "Connections", "Connections", "View connections", Project, true},
	{ConnectionsCreate, "Connections", "Connections", "Create connections. A kubernetes connection's kubeconfig can run a command on the agent (exec plugin)", Project, true},
	{ConnectionsEdit, "Connections", "Connections", "Edit connections. A kubernetes connection's kubeconfig can run a command on the agent (exec plugin)", Project, true},
	{ConnectionsDelete, "Connections", "Connections", "Delete connections", Project, true},
	{NotificationsView, "Notifications", "Notifications", "View notification channels and subscriptions", Project, false},
	{NotificationsEdit, "Notifications", "Notifications", "Create, change, delete and test notification channels and subscriptions", Project, false},
	{VariableGroupsView, "Library", "Library", "View variable groups", Project, true},
	{VariableGroupsCreate, "Library", "Library", "Create variable groups", Project, true},
	{VariableGroupsEdit, "Library", "Library", "Edit variable groups", Project, true},
	{VariableGroupsDelete, "Library", "Library", "Delete variable groups", Project, true},
	{SecureFilesView, "Library", "Library", "View secure files", Project, true},
	{SecureFilesUpload, "Library", "Library", "Upload secure files", Project, true},
	{SecureFilesDelete, "Library", "Library", "Delete secure files", Project, true},
	{SecureFilesEdit, "Library", "Library", "Rename secure files, edit their properties and pipeline permissions, and replace their content", Project, true},
	{SecureFilesChecksEdit, "Library", "Library", "Edit the approvals and checks of secure files", Project, true},
	{UsersView, "Users", "Users", "View users", Global, true},
	{UsersCreate, "Users", "Users", "Create users", Global, true},
	{UsersEdit, "Users", "Users", "Edit profiles and role assignments", Global, true},
	{UsersDisable, "Users", "Users", "Disable and enable users", Global, true},
	{UsersResetPassword, "Users", "Users", "Reset passwords", Global, true},
	{UsersTokens, "Users", "Users", "List and revoke other users' API tokens", Global, true},
	{RolesView, "Roles", "Roles", "View roles", Global, false},
	{RolesCreate, "Roles", "Roles", "Create roles", Global, false},
	{RolesEdit, "Roles", "Roles", "Edit roles", Global, false},
	{RolesDelete, "Roles", "Roles", "Delete roles", Global, false},
	{ProjectsView, "Projects", "Projects", "View projects", Global, false},
	{ProjectsCreate, "Projects", "Projects", "Create projects", Global, false},
	{ProjectsDelete, "Projects", "Projects", "Delete projects, and with force everything inside them", Global, false},
	{RequestsView, "Approval requests", "Approval requests", "View approval requests; at Own, the ones the user made", Global, true},
	{RequestsApprove, "Approval requests", "Approval requests", "Approve or reject other people's approval requests", Global, false},
	{RequestsManage, "Approval requests", "Approval settings", "Choose which changes need approval, and how many", Global, false},
	{AuditView, "Audit log", "Audit log", "View the audit log", Global, true},
	{AuditVerify, "Audit log", "Audit log", "Verify the audit chain", Global, true},
	{TasksView, "Tasks", "Tasks", "View installed tasks", Global, false},
	{TasksImport, "Tasks", "Tasks", "Import task bundles", Global, false},
	{TasksDelete, "Tasks", "Tasks", "Delete imported tasks and their versions", Global, false},
	{RetentionView, "Retention", "Retention", "View retention policies, storage usage and the dry run", Project, false},
	{RetentionEdit, "Retention", "Retention", "Change a project or pipeline retention policy", Project, false},
	{RetentionDefaultsView, "Retention defaults", "Retention defaults", "View the global default retention policy", Global, false},
	{RetentionDefaultsEdit, "Retention defaults", "Retention defaults", "Change the global default retention policy", Global, false},
	{BackupsView, "Backups", "Backups", "View backup destinations, backup jobs and their history", Global, false},
	{BackupsManage, "Backups", "Backups", "Create, change, delete and test backup destinations, and create, change, delete and run backup jobs", Global, false},
	{BackupsRestore, "Backups", "Backups", "Restore the database from a backup, replacing all current data", Global, false},
	{AuthView, "Sign-in", "Sign-in", "View the single sign-on providers", Global, false},
	{AuthManage, "Sign-in", "Sign-in", "Add, change, delete and test single sign-on providers", Global, false},
	{SecurityView, "Security", "Sign-in", "View the sign-in policy (password, session and API limits) and the MFA requirement", Global, false},
	{SecurityManage, "Security", "Sign-in", "Change the sign-in policy", Global, false},
	{MfaView, "MFA", "Sign-in", "View each user's two-step sign-in status and the MFA requirement", Global, false},
	{MfaManage, "MFA", "Sign-in", "Reset and resync other users' two-step sign-in", Global, false},
	{OrgView, "Organization", "Organization preferences", "View the organization identity and appearance defaults", Global, false},
	{OrgSettingsManage, "Organization", "Organization preferences", "Change the application name and logo, and the appearance and regional defaults and their locks", Global, false},
	{BrandingView, "Branding", "Organization preferences", "View brandings", Global, false},
	{BrandingManage, "Branding", "Organization preferences", "Create, edit, apply and delete brandings, and set the organization default", Global, false},
	{GuideView, "Guide", "Guide", "Read the Guide", Any, false},
}

var byID = func() map[Permission]Entry {
	m := map[Permission]Entry{}
	for _, e := range Catalogue {
		m[e.ID] = e
	}
	return m
}()

// Lookup returns the catalogue entry of perm.
func Lookup(perm Permission) (Entry, bool) {
	e, ok := byID[perm]
	return e, ok
}

// View returns the view permission of perm's area, such as runs.view for runs.cancel: an item
// outside its scope does not exist for the caller (plan R20).
func View(perm Permission) Permission {
	area, _, _ := strings.Cut(string(perm), ".")
	return Permission(area + ".view")
}
