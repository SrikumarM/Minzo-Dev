// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"maps"
	"slices"

	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/mcp"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// mcpRoutes declares the Model Context Protocol endpoint (ADR 0059); table appends it. It is
// mounted under /api/ because cli/serve.go hands only /api/ to this package, and anything else
// returns the single-page app.
//
// Only POST is registered. The transport is stateless, where the SDK answers GET and DELETE with
// 405; both reach the /api/ 404 instead, which costs no matrix row and no documented route for an
// answer no client needs.
func (s *Server) mcpRoutes() []route {
	return []route{
		{Route: rbac.Route{Method: "POST", Pattern: "/api/mcp", Perm: rbac.Authenticated}, h: s.mcpCall},
	}
}

// mcpCall hands one MCP request to the tool server, after the only check this route adds of its
// own: the caller must hold an API token.
//
// There is no mcp.use permission and no MCP token kind. A tool is dispatched through the same
// route and the same rbac.Require as the REST call it mirrors, so a permission of its own would
// restrict MCP while leaving identical curl access open with the same token -- a boundary its own
// subject can step around, which reads as safety it does not give (ADR 0059).
func (s *Server) mcpCall(c *call) error {
	// Turned off in Organization preferences: the route stays in the table, so it stays
	// documented and gated, and answers 404.
	if on, err := store.MCPEnabled(c.ctx(), s.pool); err != nil {
		return err
	} else if !on {
		return notFound("route")
	}
	if c.caller.Via != auth.ViaToken {
		return forbidden("token_only", "this call needs an API token, not a signed-in browser session")
	}
	s.mcp.ServeHTTP(c.w, c.r.WithContext(mcp.WithAudit(c.ctx(), s.auditTool(c))))
	return nil
}

// auditTool writes the mcp.tool row of one action call, beside the row the REST handler the tool
// loops back through writes for itself. A refused call is recorded too, with its status. Read
// tools write nothing: the REST route they reach records what it has to.
//
// The row is not a via field on the handlers' own rows: run.queue is written inside runs.Create,
// so threading one through would cover some actions and not others.
func (s *Server) auditTool(c *call) mcp.AuditFunc {
	return func(tool, route string, args map[string]any, status int) {
		ev := store.Event{ActorID: c.p.User.ID, Action: "mcp.tool", TargetType: "tool", TargetID: tool,
			Data: map[string]any{"route": route, "arguments": auditArgs(args), "status": status}}
		// WithoutCancel: the row must survive a client that hung up on a call it already made.
		if err := store.Audit(context.WithoutCancel(c.ctx()), s.pool, ev); err != nil {
			s.log.Error("audit mcp.tool", "tool", tool, "err", err)
		}
	}
}

// auditArgs records an object-valued argument as its sorted keys and never its values.
// queue_run's variables and parameters are the only such arguments, and a run variable may hold a
// secret; run.queue itself records neither, and the audit log is a hash chain, so a value written
// here could never be taken out again.
func auditArgs(args map[string]any) map[string]any {
	out := make(map[string]any, len(args))
	for k, v := range args {
		if m, ok := v.(map[string]any); ok {
			keys := slices.Sorted(maps.Keys(m))
			if keys == nil {
				keys = []string{}
			}
			out[k] = keys
			continue
		}
		out[k] = v
	}
	return out
}
