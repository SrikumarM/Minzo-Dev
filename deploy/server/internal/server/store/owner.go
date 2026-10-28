// SPDX-License-Identifier: Apache-2.0

package store

import "fmt"

// Ownership by plan R18 (ADR 0022, Grants). An area's item is judged in Go over the owner
// columns of its loaded row, and in a list by the area's Owned*SQL predicate over the same
// columns; owner_test.go runs both over one fixture set. Each Owned*SQL returns a boolean
// fragment over the row aliased alias, comparing with the user id expression user, such as $3.
// Approval ownership is in api/approvals.go: it reads the caller's role in each project and the
// approval's snapshot.

// Owns reports whether owner, the item's owner column, is user: the creator of a pipeline,
// environment, connection, variable group, token or robot, the uploader of a secure file, the
// actor of an audit row, the id of an account, or for an agent the creator of the token or robot
// that registered it.
func Owns(owner *int64, user int64) bool { return owner != nil && *owner == user }

// OwnsRun reports whether user requested the run or created its pipeline.
func OwnsRun(requestedBy, pipelineCreatedBy *int64, user int64) bool {
	return Owns(requestedBy, user) || Owns(pipelineCreatedBy, user)
}

// OwnedPipelineSQL is Owns over pipelines.created_by_user_id.
func OwnedPipelineSQL(alias, user string) string { return alias + ".created_by_user_id = " + user }

// OwnedRunSQL is OwnsRun over a runs row.
func OwnedRunSQL(alias, user string) string {
	return fmt.Sprintf("(%[1]s.requested_by_user_id = %[2]s OR EXISTS (SELECT FROM pipelines op WHERE op.id = %[1]s.pipeline_id AND op.created_by_user_id = %[2]s))",
		alias, user)
}

// OwnedEnvironmentSQL is Owns over environments.created_by_user_id.
func OwnedEnvironmentSQL(alias, user string) string { return alias + ".created_by_user_id = " + user }

// OwnedConnectionSQL is Owns over connections.created_by_user_id.
func OwnedConnectionSQL(alias, user string) string { return alias + ".created_by_user_id = " + user }

// OwnedFolderSQL is Owns over pipeline_folders.created_by_user_id.
func OwnedFolderSQL(alias, user string) string { return alias + ".created_by_user_id = " + user }

// OwnedVariableGroupSQL is Owns over variable_groups.created_by_user_id.
func OwnedVariableGroupSQL(alias, user string) string { return alias + ".created_by_user_id = " + user }

// OwnedTemplateLibrarySQL is Owns over template_libraries.created_by_user_id.
func OwnedTemplateLibrarySQL(alias, user string) string {
	return alias + ".created_by_user_id = " + user
}

// OwnedSecureFileSQL is Owns over secure_files.uploaded_by_user_id.
func OwnedSecureFileSQL(alias, user string) string { return alias + ".uploaded_by_user_id = " + user }

// OwnedAgentSQL is Owns over the creator of the token or robot that registered an agents row.
func OwnedAgentSQL(alias, user string) string {
	return fmt.Sprintf("EXISTS (SELECT FROM registration_tokens ot WHERE ot.id = %s.registration_token_id AND ot.created_by = %s)", alias, user)
}

// OwnedRegTokenSQL is Owns over registration_tokens.created_by, for tokens and robots.
func OwnedRegTokenSQL(alias, user string) string { return alias + ".created_by = " + user }

// OwnedUserSQL is Owns over users.id: the caller's own account.
func OwnedUserSQL(alias, user string) string { return alias + ".id = " + user }

// OwnedAuditSQL is Owns over audit_log.actor_user_id.
func OwnedAuditSQL(alias, user string) string { return alias + ".actor_user_id = " + user }

// Visibility is how far a caller sees one area's items, for a list: Global is the scope outside
// the projects in Projects, Projects the scope in each project where the caller holds a role, and
// User the caller's id. A scope is "none", "own" or "all".
type Visibility struct {
	Global   string
	Projects map[string]string
	User     int64
}

// Where returns a boolean SQL fragment that keeps a row of the project named by the expression
// project when the caller sees it: every row at All, and at Own a row that owned, an Owned*SQL
// function, says the caller owns over alias. It uses the placeholders $n to $n+2, whose values
// are args.
func (v Visibility) Where(project, alias string, owned func(alias, user string) string, n int) (string, []any) {
	return fmt.Sprintf("CASE coalesce($%d::jsonb ->> %s, $%d::text) WHEN 'all' THEN true WHEN 'own' THEN %s ELSE false END",
		n, project, n+1, owned(alias, fmt.Sprintf("$%d::bigint", n+2))), []any{v.Projects, v.Global, v.User}
}
