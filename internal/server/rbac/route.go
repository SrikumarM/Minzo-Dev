// SPDX-License-Identifier: Apache-2.0

package rbac

import "net/http"

// Route declares one /api route and what a caller needs to reach it. The server registers its
// routes from a table of these, so every route states its permission.
type Route struct {
	Method  string
	Pattern string
	Perm    Permission
	// Judged is Global or Project; see their comments.
	Judged Judged
	// SessionOnly routes refuse bearer-token callers, so a stolen token cannot mint new
	// credentials.
	SessionOnly bool
}

// Require reports whether p may call rt with request r. Public and Authenticated routes admit any
// signed-in caller; authentication itself is checked before Require. A grant at Own scope passes:
// the handler applies ownership.
func Require(p *Principal, rt Route, r *http.Request) bool {
	switch {
	case rt.Perm == Public || rt.Perm == Authenticated:
		return true
	case rt.Judged == Global:
		return p.Can(rt.Perm, "")
	case r.PathValue("p") != "":
		return p.Can(rt.Perm, r.PathValue("p"))
	default:
		return p.CanSomewhere(rt.Perm)
	}
}
