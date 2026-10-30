// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// pollWait is the longest a job poll is held (docs/api/agent-protocol.md).
const pollWait = 30 * time.Second

// agentRoute is a route of the agent API. Its gate reads only the Authorization header: no
// cookie, CSRF header or role applies, and only an agent secret is accepted.
type agentRoute struct {
	method, pattern string
	public          bool // POST /register carries its registration token in the body
	h               func(*agentCall) error
}

// agentCall is one agent API request.
type agentCall struct {
	w          http.ResponseWriter
	r          *http.Request
	key        store.AgentKey // the calling agent; zero on a public route
	secretHash []byte
}

func (s *Server) agentTable() []agentRoute {
	p := protocol.BasePath
	return []agentRoute{
		{"POST", p + "/register", true, s.register},
		{"POST", p + "/heartbeat", false, s.heartbeat},
		{"GET", p + "/jobs/next", false, s.nextJob},
		{"POST", p + "/dispatches/{id}/timeline", false, s.timelineRecords},
		{"POST", p + "/dispatches/{id}/logs", false, s.logLines},
		{"POST", p + "/dispatches/{id}/variables", false, s.runVariables},
		{"POST", p + "/dispatches/{id}/complete", false, s.complete},
		{"POST", p + "/dispatches/{id}/secure-file", false, s.secureFile},
		{"POST", p + "/dispatches/{id}/tests", false, s.testReport},
		{"POST", p + "/artifacts/presign", false, s.presignArtifact},
		{"POST", p + "/artifacts/commit", false, s.commitArtifact},
		{"POST", p + "/artifacts/resolve", false, s.resolveArtifacts},
		{"POST", p + "/cache/restore", false, s.restoreCache},
		{"POST", p + "/cache/save", false, s.saveCache},
		{"POST", p + "/cache/commit", false, s.commitCache},
		// {file} is <version>.zip: a pattern wildcard takes a whole segment.
		{"GET", p + "/tasks/{id}/{file}", false, s.taskBundle},
	}
}

func (s *Server) handleAgent(rt agentRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := &agentCall{w: w, r: r}
		err := s.agentGate(c, rt)
		if err == nil {
			return
		}
		var e *apiError
		if !errors.As(err, &e) {
			s.log.Error("agent request failed", "method", r.Method, "path", r.URL.Path, "err", err)
			e = errInternal
		}
		writeError(w, e)
	}
}

func (s *Server) agentGate(c *agentCall, rt agentRoute) error {
	if !rt.public {
		v, ok := strings.CutPrefix(c.r.Header.Get("Authorization"), "Bearer ")
		if !ok || !strings.HasPrefix(v, auth.AgentSecretPrefix) {
			return errAgentUnauthorized
		}
		c.secretHash = auth.Hash(v)
		k, err := store.AgentBySecret(c.r.Context(), s.pool, c.secretHash)
		if errors.Is(err, store.ErrNotFound) {
			return errAgentUnauthorized
		}
		if err != nil {
			return err
		}
		c.key = k
	}
	return rt.h(c)
}

var (
	errAgentUnauthorized = &apiError{status: http.StatusUnauthorized, code: protocol.CodeUnauthorized,
		msg: "the server refused this agent's secret; run Agenthall configure again"}
	errJobToken = &apiError{status: http.StatusUnauthorized, code: protocol.CodeJobTokenInvalid,
		msg: "the job token is not valid for a running dispatch of this agent"}
)

func (s *Server) register(c *agentCall) error {
	var b protocol.RegisterRequest
	if err := readJSON(c.w, c.r, &b); err != nil {
		return err
	}
	if !strings.HasPrefix(b.Token, auth.RegTokenPrefix) {
		return &apiError{status: http.StatusUnauthorized, code: "unauthorized", msg: "the registration token is unknown, revoked, expired or used up"}
	}
	if !protocol.AgentNameRule.MatchString(b.Name) {
		return badRequest("name must be 1 to 64 characters from A-Z, a-z, 0-9, '.', '_' and '-'")
	}
	if !nameRule.MatchString(b.Pool) {
		return badName("pool")
	}
	for i, e := range b.Environments {
		if e.Name == "" {
			return badRequest("environment name is empty")
		}
		b.Environments[i].Tags = cleanTags(e.Tags)
	}
	secret, hash := auth.NewAgentSecret()
	addr := auth.ClientAddr(c.r, s.proxies)
	var reg store.Registered
	err := store.InTx(c.r.Context(), s.pool, func(tx pgx.Tx) error {
		var err error
		reg, err = store.Register(c.r.Context(), tx, store.Registration{TokenHash: auth.Hash(b.Token), Name: b.Name, Pool: b.Pool,
			Environments: b.Environments, Hostname: b.Capabilities[protocol.CapabilityComputerName], OS: b.OS, Arch: b.Arch,
			Version: b.Version, Capabilities: b.Capabilities, SecretHash: hash})
		if err != nil {
			return err
		}
		if reg.PoolCreated {
			if err := store.Audit(c.r.Context(), tx, store.Event{Action: "pool.create", TargetType: "pool", TargetID: itoa(reg.PoolID),
				Data: map[string]any{"name": reg.Pool, "autoCreated": true, "registrationTokenId": reg.TokenID}}); err != nil {
				return err
			}
		}
		action := "agent.register"
		if reg.Again {
			action = "agent.reregister"
		}
		data := map[string]any{"name": reg.Name, "pool": reg.Pool, "environments": reg.Environments, "clientAddress": addr}
		if reg.Robot { // plan R39
			data["robotId"], data["robotName"] = reg.TokenID, reg.TokenName
		} else {
			data["registrationTokenId"], data["registrationTokenName"] = reg.TokenID, reg.TokenName
		}
		return store.Audit(c.r.Context(), tx, store.Event{Action: action, TargetType: "agent", TargetID: itoa(reg.AgentID), Data: data})
	})
	var refused *store.Refusal
	if errors.As(err, &refused) {
		reason := refused.Msg
		if errors.Is(refused, store.ErrTakeover) { // the agent sees the unknown-token message (plan R37)
			reason = store.ErrTakeover.Error()
		}
		s.log.Warn("agent registration refused", "name", b.Name, "pool", b.Pool, "client", addr, "reason", reason)
		return refusalError(refused)
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, protocol.RegisterResponse{AgentID: reg.AgentID, Secret: secret,
		HeartbeatSeconds: int(s.opts.Heartbeat / time.Second), PollWaitSeconds: int(pollWait / time.Second)})
	return nil
}

func refusalError(r *store.Refusal) error {
	switch {
	case errors.Is(r, store.ErrRefused):
		return &apiError{status: http.StatusUnauthorized, code: "unauthorized", msg: r.Msg}
	case errors.Is(r, store.ErrOutOfScope):
		return &apiError{status: http.StatusForbidden, code: "forbidden", msg: r.Msg}
	case errors.Is(r, store.ErrNotFound):
		return &apiError{status: http.StatusNotFound, code: "not_found", msg: r.Msg}
	case errors.Is(r, store.ErrConflict):
		return conflictErr("%s", r.Msg)
	}
	return badRequest("%s", r.Msg)
}

// cleanTags trims tags and drops empty ones and repeats, ignoring case.
func cleanTags(tags []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if k := strings.ToLower(t); t != "" && !seen[k] {
			seen[k] = true
			out = append(out, t)
		}
	}
	return out
}

func (s *Server) heartbeat(c *agentCall) error {
	var b protocol.HeartbeatRequest
	if err := readJSON(c.w, c.r, &b); err != nil {
		return err
	}
	if b.Status != protocol.StatusIdle && b.Status != protocol.StatusBusy {
		return badRequest("status must be idle or busy")
	}
	var res store.BeatResult
	err := store.InTx(c.r.Context(), s.pool, func(tx pgx.Tx) error {
		var err error
		res, err = store.Heartbeat(c.r.Context(), tx, store.Beat{SecretHash: c.secretHash, Status: b.Status,
			DispatchID: b.DispatchID, Capabilities: b.Capabilities, LostAfter: s.opts.LostClaim})
		return err
	})
	if errors.Is(err, store.ErrNotFound) { // deleted or re-registered since the gate
		return errAgentUnauthorized
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, protocol.HeartbeatResponse{Cancel: res.Cancel, Drain: !res.Enabled})
	return nil
}

// nextJob holds the poll for up to ?wait= seconds (1 to 30, default 30) and answers the claimed
// job message, or 204 when none came.
func (s *Server) nextJob(c *agentCall) error {
	wait := pollWait
	if n, err := strconv.Atoi(c.r.URL.Query().Get("wait")); err == nil {
		wait = min(max(time.Duration(n)*time.Second, time.Second), pollWait)
	}
	msg, err := s.disp.Next(c.r.Context(), s.opts.PollStop, c.key, c.secretHash, wait)
	if err != nil && c.r.Context().Err() == nil {
		return err
	}
	if msg == nil {
		c.w.WriteHeader(http.StatusNoContent)
		return nil
	}
	c.w.Header().Set("Content-Type", "application/json")
	c.w.Header().Set("Cache-Control", "no-store")
	c.w.Write(msg) //nolint:errcheck // the agent went away; its heartbeat requeues the claim
	return nil
}

func (s *Server) complete(c *agentCall) error {
	k, err := jobKey(c)
	if err != nil {
		return err
	}
	var b protocol.CompleteRequest
	if err := readJSON(c.w, c.r, &b); err != nil {
		return err
	}
	switch b.Result {
	case protocol.Succeeded, protocol.SucceededWithIssues, protocol.Failed, protocol.Canceled:
	default:
		return badRequest("result must be Succeeded, SucceededWithIssues, Failed or Canceled")
	}
	for i, is := range b.Issues {
		if slices.Contains(protocol.ServerIssueCodes, is.Code) {
			b.Issues[i].Code = "" // only the server sets these; deploy.go acts on them
		}
	}
	var outputs map[string]string
	if n := len(b.Outputs); n > protocol.MaxOutputsBytes || n > 0 && json.Unmarshal(b.Outputs, &outputs) != nil {
		outputs = nil // complete never refuses a result because of its outputs (R48)
		b.Issues = append(b.Issues, protocol.Issue{Type: protocol.IssueWarning, Code: protocol.IssueOutputsDropped,
			Message: "the job's outputs were dropped: they must be a JSON object of strings of at most 64 KiB"})
	}
	m, err := s.masker(c, k.Dispatch)
	if err != nil {
		return err
	}
	maskIssues(m, b.Issues)
	for key, v := range outputs {
		outputs[key] = m.Mask(v)
	}
	return noContent(c, store.Complete(c.r.Context(), s.pool, k.Dispatch, k.Agent, k.TokenHash, b.Result, b.Issues, outputs))
}
