// SPDX-License-Identifier: Apache-2.0

// Package mcp serves the Model Context Protocol endpoint of minzo-server, so an assistant can
// read this CI server and queue, cancel or rerun work (ADR 0059).
//
// Every tool is a loopback: it builds an internal request for one fixed REST route and runs it
// through the REST handler it was given, so a tool can do exactly what the same token could do
// with curl, and nothing more. This package never imports the api package.
//
// Everything a tool returns -- build logs, branch and pipeline names, commit messages, approval
// comments -- was written by anyone who can push to a repository. The server cannot tell that
// text apart from the answer the user asked for, so it is untrusted input to whatever reads it.
package mcp

import (
	"context"
	"net/http"
	"net/url"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// AuditFunc writes the mcp.tool row of one action call, beside the REST handler's own row. Read
// tools do not call it.
type AuditFunc func(tool, route string, args map[string]any, status int)

type auditKey struct{}

// WithAudit carries the audit hook of one MCP request. api/mcp.go sets it per request, because
// the row needs the caller the gates authenticated.
func WithAudit(ctx context.Context, f AuditFunc) context.Context {
	return context.WithValue(ctx, auditKey{}, f)
}

func auditOf(ctx context.Context) AuditFunc {
	f, _ := ctx.Value(auditKey{}).(AuditFunc)
	return f
}

// New returns the handler of POST /api/mcp. rest is the REST handler every tool loops back
// through, and version is reported to the client as the server's version.
//
// The transport is streamable HTTP, stateless and answering JSON: replicas run behind a load
// balancer, so a session held in one replica's memory would need sticky routing. In stateless
// mode the SDK answers GET and DELETE with 405, but neither is registered on the mux, so both
// reach the /api/ 404 instead.
func New(rest http.Handler, version string) http.Handler {
	return sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server {
		return toolServer(rest, version, r)
		// 1 MiB is the REST routes' own body limit; the SDK would allow 4 MiB.
	}, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 1 << 20})
}

// toolServer builds the tool set bound to one inbound request. It is built per request rather
// than once, because every tool acts as that request's caller; the cost is 16 appends, against
// the database read the call is about to make.
func toolServer(rest http.Handler, version string, src *http.Request) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "minzo-dev", Title: "Minzo Dev", Version: version}, nil)
	for _, t := range tools {
		s.AddTool(&sdk.Tool{
			Name:        t.name,
			Description: t.desc,
			InputSchema: t.schema(),
			Annotations: &sdk.ToolAnnotations{ReadOnlyHint: !t.action},
		}, handler(rest, src, t))
	}
	return s
}

// handler runs one tool call. A refusal by the REST route comes back as a tool result with
// IsError set, carrying the route's own message, never as a JSON-RPC protocol error: a protocol
// error is not shown to the model, so it could not correct itself.
func handler(rest http.Handler, src *http.Request, t tool) sdk.ToolHandler {
	return func(_ context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		args, err := t.parse(req.Params.Arguments)
		if err != nil {
			return errorResult(err.Error()), nil
		}
		path, q, body, err := t.request(args)
		if err != nil {
			return errorResult(err.Error()), nil
		}
		status, answer := loopback(rest, src, t.method, path, q, body)
		if t.action {
			if f := auditOf(src.Context()); f != nil {
				f(t.name, t.method+" "+t.pattern, args, status)
			}
		}
		if status < 200 || status >= 300 {
			return errorResult(string(answer)), nil
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(capResult(answer, t.logPage))}}}, nil
	}
}

func errorResult(msg string) *sdk.CallToolResult {
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: msg}}}
}

// Tool is one tool as a test outside this package sees it: its name, the route it loops back to,
// and the path and query a call with placeholder arguments sends.
type Tool struct {
	Name, Method, Pattern, Path string
	Query                       url.Values
	Action                      bool
}

// Tools builds every tool's REST call from placeholder arguments, so a test in the api package
// can check that each one resolves to a route that package's table declares and gates. That test
// is what stops a tool reaching a route nobody gated.
func Tools() ([]Tool, error) {
	out := make([]Tool, len(tools))
	for i, t := range tools {
		path, q, _, err := t.request(t.sample())
		if err != nil {
			return nil, err
		}
		out[i] = Tool{Name: t.name, Method: t.method, Pattern: t.pattern, Path: path, Query: q, Action: t.action}
	}
	return out, nil
}
