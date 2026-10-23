// SPDX-License-Identifier: Apache-2.0
//
// Effective permissions under docs/rbac.md's override rule: inside a project the project role
// replaces the global role; global screens and global-only permissions use the global role.

// GET /api/roles does not say which permissions are global-only; this is migration 0001's list.
const GLOBAL_ONLY = new Set(['users.manage', 'projects.manage', 'tasks.import', 'pools.manage', 'agents.manage', 'regtokens.manage']);

// roleIn is the user's role in project, else the global role; project null asks for the global role.
export function roleIn(me, project) {
  const global = me.roles.find((r) => r.project == null)?.role ?? null;
  if (project == null) return global;
  return me.roles.find((r) => r.project === project)?.role ?? global;
}

// can tells whether me holds perm in project (null: on a global screen). roles is GET /api/roles items.
export function can(me, roles, perm, project = null) {
  const role = roleIn(me, GLOBAL_ONLY.has(perm) ? null : project);
  return Boolean(roles.find((r) => r.id === role)?.permissions.includes(perm));
}
