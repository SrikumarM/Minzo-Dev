// SPDX-License-Identifier: Apache-2.0

package rbac

import "net/http"

// Scope says which role a route's permission is judged on.
type Scope int

const (
	// Global routes are judged on the global role only. It is the zero value, so a route that
	// forgets its scope is judged strictly.
	Global Scope = iota
	// Project routes are judged in the project named by the {p} path value, or, without one, on
	// whether the caller holds the permission anywhere; the handler then checks the loaded
	// object's project with Principal.Can.
	Project
)

// Route declares one /api route and what a caller needs to reach it. The server registers its
// routes from a table of these, so every route states its permission.
type Route struct {
	Method  string
	Pattern string
	Perm    Permission
	Scope   Scope
	// SessionOnly routes refuse bearer-token callers, so a stolen token cannot mint new
	// credentials.
	SessionOnly bool
}

// Require reports whether p may call rt with request r. Public and Authenticated routes admit any
// signed-in caller; authentication itself is checked before Require.
func Require(p *Principal, rt Route, r *http.Request) bool {
	switch {
	case rt.Perm == Public || rt.Perm == Authenticated:
		return true
	case rt.Scope == Global:
		return p.Can(rt.Perm, "")
	case r.PathValue("p") != "":
		return p.Can(rt.Perm, r.PathValue("p"))
	default:
		return p.CanSomewhere(rt.Perm)
	}
}
