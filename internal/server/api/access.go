// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/batikair/pipelines/internal/server/rbac"
)

// access checks perm on an item of project, called what, which the caller owns when owned (plan
// R18, R20, ADR 0022). Outside the scope of the area's view permission, or at Own view scope on an
// item the caller does not own, the item does not exist for the caller: 404. A visible item whose
// perm the caller lacks is 403; one they hold perm on only at Own, and do not own, is 403
// own_scope.
func access(c *call, perm rbac.Permission, project string, owned bool, what string) error {
	if s := c.p.Scope(rbac.View(perm), project); s == rbac.None || s == rbac.Own && !owned {
		return notFound(what)
	}
	return allowed(c, perm, project, owned)
}

// allowed judges perm on an item the caller already sees: 403 without perm, 403 own_scope when
// they hold it only at Own and do not own the item. A handler whose item belongs to another
// area than perm, such as the pipeline runs.queue acts on, checks the item's view first.
func allowed(c *call, perm rbac.Permission, project string, owned bool) error {
	switch c.p.Scope(perm, project) {
	case rbac.None:
		return missing(perm)
	case rbac.Own:
		if !owned {
			return &apiError{status: http.StatusForbidden, code: "own_scope", msg: "you hold " + string(perm) + " only for your own items",
				reason: "own_scope", perm: string(perm)}
		}
	}
	return nil
}

// permissions lists the permission catalogue in menu order, for the role editor and the menus
// (plan R12, R15).
func (s *Server) permissions(c *call) error {
	writeJSON(c.w, http.StatusOK, list{Items: rbac.Catalogue})
	return nil
}
