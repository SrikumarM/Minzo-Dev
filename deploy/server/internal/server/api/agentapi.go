// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/store"
)

// pollWait is the longest a job poll is held (docs/api/agent-protocol.md).
const pollWait = 30 * time.Second

// agentRoute is a route of the agent API. Its gate reads only the Authorization header: no
// cookie, CSRF header or role applies, and only an agent credential is accepted.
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
	legacy     bool
}

func (s *Server) agentTable() []agentRoute {
	p := protocol.BasePath
	return []agentRoute{
		{"POST", p + "/register", true, s.register},
		{"POST", p + "/token", true, s.agentToken},
		{"POST", p + "/key", false, s.agentKey},
		{"POST", p + "/seal-key", false, s.agentSealKey},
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
		if !ok || !(strings.HasPrefix(v, auth.AgentSecretPrefix) || strings.HasPrefix(v, auth.AgentAccessPrefix)) {
			return errAgentUnauthorized
		}
		c.secretHash = auth.Hash(v)
		c.legacy = strings.HasPrefix(v, auth.AgentSecretPrefix)
		var k store.AgentKey
		var err error
		if c.legacy {
			k, err = store.AgentBySecret(c.r.Context(), s.pool, c.secretHash)
		} else {
			k, err = store.AgentByAccess(c.r.Context(), s.pool, c.secretHash)
		}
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
		msg: "the server refused this agent's credential; run minzo-client configure again"}
	errJobToken = &apiError{status: http.StatusUnauthorized, code: protocol.CodeJobTokenInvalid,
		msg: "the job token is not valid for a running dispatch of this agent"}
)

func (s *Server) register(c *agentCall) error {
	var b protocol.RegisterRequest
	if err := readJSON(c.w, c.r, &b); err != nil {
		return err
	}
	if !auth.IsRegToken(b.Token) {
		return &apiError{status: http.StatusUnauthorized, code: "unauthorized", msg: "the registration token is unknown, revoked, expired or used up"}
	}
	if !protocol.AgentNameRule.MatchString(b.Name) {
		return badRequest("name must be 1 to 64 characters from A-Z, a-z, 0-9, '.', '_' and '-'")
	}
	if !nameRule.MatchString(b.Pool) {
		return badName("pool")
	}
	// The tags of an environment are the agent's too: an agent older than Tags sends only those.
	tags := b.Tags
	for i, e := range b.Environments {
		if e.Name == "" {
			return badRequest("environment name is empty")
		}
		tags = append(tags, e.Tags...)
		var err error
		if b.Environments[i].Tags, err = cleanTags(e.Tags); err != nil {
			return err
		}
	}
	tags, err := cleanTags(tags)
	if err != nil {
		return err
	}
	var secret string
	var hash, public []byte
	if b.PublicKey != "" {
		decoded, decodeErr := base64.RawStdEncoding.DecodeString(b.PublicKey)
		if decodeErr != nil || len(decoded) != 32 {
			return badRequest("publicKey must be a base64 Ed25519 public key")
		}
		public = decoded
	} else {
		secret, hash = auth.NewAgentSecret()
	}
	var seal []byte
	if b.SealKey != "" {
		k, err := protocol.ParseSealKey(b.SealKey)
		if err != nil {
			return badRequest("%s", err)
		}
		seal = k.Bytes()
	}
	addr := auth.ClientAddr(c.r, s.proxies)
	var reg store.Registered
	err = store.InTx(c.r.Context(), s.pool, func(tx pgx.Tx) error {
		var err error
		reg, err = store.Register(c.r.Context(), tx, store.Registration{TokenHash: auth.Hash(b.Token), Name: b.Name, Pool: b.Pool,
			Environments: b.Environments, Hostname: b.Capabilities[protocol.CapabilityComputerName], OS: b.OS, Arch: b.Arch,
			Version: b.Version, Capabilities: b.Capabilities, SecretHash: hash, PublicKey: public,
			SealKey: seal, Tags: tags})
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
		// Always registrationTokenId and registrationTokenName: robots are tokens now (ADR 0056).
		// Audit rows written before the merge keep their robotId and robotName fields, because the
		// log is a hash chain and is never rewritten.
		data := map[string]any{"name": reg.Name, "pool": reg.Pool, "environments": reg.Environments, "tags": tags, "clientAddress": addr,
			"registrationTokenId": reg.TokenID, "registrationTokenName": reg.TokenName}
		if seal != nil {
			data["sealKeyFingerprint"] = sealFingerprint(seal)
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
	writeJSON(c.w, http.StatusOK, protocol.RegisterResponse{AgentID: reg.AgentID, PoolID: reg.PoolID, Secret: secret,
		HeartbeatSeconds: int(s.opts.Heartbeat / time.Second), PollWaitSeconds: int(pollWait / time.Second), Brand: s.brand(c.r.Context())})
	return nil
}

// brand is the active branding's application name, which the agent puts in its service's display
// name; "" when it cannot be read, so registration never fails over it and the agent keeps its own.
func (s *Server) brand(ctx context.Context) string {
	set, err := store.GetOrgSettings(ctx, s.pool)
	if err != nil {
		return ""
	}
	b, err := store.GetBranding(ctx, s.pool, set.ActiveBrandingID)
	if err != nil {
		return ""
	}
	return b.AppName
}

func (s *Server) agentToken(c *agentCall) error {
	var b protocol.AgentTokenRequest
	if err := readJSON(c.w, c.r, &b); err != nil {
		return err
	}
	sig, err := base64.RawStdEncoding.DecodeString(b.Signature)
	if err != nil {
		return errAgentUnauthorized
	}
	token, hash := auth.NewAgentAccess()
	now := time.Now()
	err = store.InTx(c.r.Context(), s.pool, func(tx pgx.Tx) error {
		return store.IssueAgentAccess(c.r.Context(), tx, b.AgentTokenClaims, sig, hash, now)
	})
	if errors.Is(err, store.ErrRefused) || errors.Is(err, store.ErrNotFound) {
		return errAgentUnauthorized
	}
	if err != nil {
		return err
	}
	expires := now.Add(time.Hour).Unix()
	writeJSON(c.w, http.StatusOK, protocol.AgentTokenResponse{Token: token, ExpiresAt: expires})
	return nil
}

func (s *Server) agentKey(c *agentCall) error {
	if !c.legacy {
		return badRequest("this agent already uses key authentication")
	}
	var b protocol.AgentKeyRequest
	if err := readJSON(c.w, c.r, &b); err != nil {
		return err
	}
	public, err := base64.RawStdEncoding.DecodeString(b.PublicKey)
	if err != nil || len(public) != 32 {
		return badRequest("publicKey must be a base64 Ed25519 public key")
	}
	if err := store.SetAgentKey(c.r.Context(), s.pool, c.key.ID, c.secretHash, public); err != nil {
		return errAgentUnauthorized
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// agentSealKey stores the seal key of an agent registered without one. The agent sends it at every
// start; only the first one is stored and audited, and another key is a 409, so a stolen bearer
// cannot redirect the sealed secrets to a key of its own (store.SetSealKey).
func (s *Server) agentSealKey(c *agentCall) error {
	var b protocol.SealKeyRequest
	if err := readJSON(c.w, c.r, &b); err != nil {
		return err
	}
	k, err := protocol.ParseSealKey(b.SealKey)
	if err != nil {
		return badRequest("%s", err)
	}
	err = store.InTx(c.r.Context(), s.pool, func(tx pgx.Tx) error {
		changed, err := store.SetSealKey(c.r.Context(), tx, c.key.ID, k.Bytes())
		if err != nil || !changed {
			return err
		}
		return store.Audit(c.r.Context(), tx, store.Event{Action: "agent.sealkey.set", TargetType: "agent", TargetID: itoa(c.key.ID),
			Data: map[string]any{"sealKeyFingerprint": sealFingerprint(k.Bytes()), "clientAddress": auth.ClientAddr(c.r, s.proxies)}})
	})
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errAgentUnauthorized
	case errors.Is(err, store.ErrConflict):
		return conflictErr("this agent already has another seal key; run configure again to give it a new one")
	case err != nil:
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// sealFingerprint names a seal key in the audit log: 16 hex digits of its SHA-256.
func sealFingerprint(key []byte) string {
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:8])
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

// cleanTags trims tags and drops empty ones and repeats, ignoring case. A tag no deployment could
// select is a 400 (ADR 0068).
func cleanTags(tags []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if err := plan.CheckTag(t); err != nil {
			return nil, badRequest("%s", err)
		}
		if k := strings.ToLower(t); t != "" && !seen[k] {
			seen[k] = true
			out = append(out, t)
		}
	}
	return out, nil
}

func (s *Server) heartbeat(c *agentCall) error {
	var b protocol.HeartbeatRequest
	if err := readJSON(c.w, c.r, &b); err != nil {
		return err
	}
	if b.Status != protocol.StatusIdle && b.Status != protocol.StatusBusy {
		return badRequest("status must be idle or busy")
	}
	if b.UpdateStatus != "" && b.UpdateStatus != "done" && b.UpdateStatus != "failed" {
		return badRequest("updateStatus must be done or failed")
	}
	if b.UpdateStatus != "" && (b.UpdateVersion == "" || len(b.UpdateVersion) > 100) {
		return badRequest("updateVersion is required with updateStatus and must be at most 100 bytes")
	}
	if len(b.UpdateError) > 2000 {
		return badRequest("updateError must be at most 2000 bytes")
	}
	var res store.BeatResult
	err := store.InTx(c.r.Context(), s.pool, func(tx pgx.Tx) error {
		var err error
		res, err = store.Heartbeat(c.r.Context(), tx, store.Beat{AgentID: c.key.ID, SecretHash: c.secretHash, Status: b.Status,
			DispatchID: b.DispatchID, Capabilities: b.Capabilities, LostAfter: s.opts.LostClaim,
			Version: b.Version, UpdateVersion: b.UpdateVersion, UpdateStatus: b.UpdateStatus, UpdateError: b.UpdateError})
		return err
	})
	if errors.Is(err, store.ErrNotFound) { // deleted or re-registered since the gate
		return errAgentUnauthorized
	}
	if err != nil {
		return err
	}
	out := protocol.HeartbeatResponse{Cancel: res.Cancel, Drain: !res.Enabled}
	// Only an idle agent is told to update; a busy one gets it on the first heartbeat after its job.
	if b.Status == protocol.StatusIdle && res.UpdateVersion != "" && res.UpdateVersion != b.Version && (res.UpdateStatus == "pending" || res.UpdateStatus == "updating") {
		// The version asked for, not the newest: an agent handed a build it was not asked for
		// never matches update_requested_version and stays drained for ever (ADR 0058).
		rel, err := s.agentRelease(c.r.Context(), c.key.OS, c.key.Arch, res.UpdateVersion)
		var gone *apiError
		switch {
		case err == nil:
			out.Update = &rel
		case errors.As(err, &gone) && gone.code == "no_such_version":
			// A server upgrade or an upload took the version away: end the request, or no job ever reaches this agent.
			if err := store.FailAgentUpdate(c.r.Context(), s.pool, c.key.ID, res.UpdateVersion, gone.msg); err != nil {
				return err
			}
		default:
			s.log.Warn("an agent update could not be offered; the next heartbeat tries again", "agent", c.key.ID, "err", err)
		}
	}
	writeJSON(c.w, http.StatusOK, out)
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
	if msg != nil {
		if msg, err = s.sealClaim(c, msg); err != nil {
			return err
		}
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

// sealClaim seals the secrets and every connection's auth of a claimed job message to the agent's
// seal key, bound to the dispatch and the agent, so a proxy or a log that sees the answer in clear
// sees no secret (protocol.Sealed). A message with neither goes as it is. For an agent without a
// seal key the message goes in plain, unless MZ_REQUIRE_SEALED_SECRETS is on: then the dispatch
// fails with an issue that names the reason, and the answer is nil.
func (s *Server) sealClaim(c *agentCall, msg json.RawMessage) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(msg, &m); err != nil {
		return nil, err
	}
	var secrets map[string]json.RawMessage
	var conns map[string]map[string]json.RawMessage
	json.Unmarshal(m["secrets"], &secrets)   //nolint:errcheck // absent or null: none
	json.Unmarshal(m["connections"], &conns) //nolint:errcheck // absent or null: none
	if len(secrets) == 0 && len(conns) == 0 {
		return msg, nil
	}
	var job protocol.JobMessage
	if err := json.Unmarshal(msg, &job); err != nil {
		return nil, err
	}
	if c.key.SealKey == nil {
		if !s.opts.RequireSealedSecrets {
			return msg, nil
		}
		return nil, store.InTx(c.r.Context(), s.pool, func(tx pgx.Tx) error {
			return store.FailClaimed(c.r.Context(), tx, job.DispatchID, protocol.IssueSecretMissing,
				"the job's secrets were not sent: this agent has no seal key, and the server requires sealed secrets (MZ_REQUIRE_SEALED_SECRETS); update the agent and restart it, or run configure again")
		})
	}
	p := protocol.Sealed{Secrets: m["secrets"], Auth: map[string]json.RawMessage{}}
	if p.Secrets == nil {
		p.Secrets = json.RawMessage("{}")
	}
	for name, conn := range conns {
		if a, ok := conn["auth"]; ok {
			p.Auth[name] = a
			conn["auth"] = json.RawMessage("{}")
		}
	}
	plain, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	blob, err := protocol.SealSecrets(c.key.SealKey, job.DispatchID, c.key.ID, plain)
	if err != nil {
		return nil, err
	}
	m["secrets"] = json.RawMessage("{}")
	if conns != nil {
		if m["connections"], err = json.Marshal(conns); err != nil {
			return nil, err
		}
	}
	if m["sealed"], err = json.Marshal(blob); err != nil {
		return nil, err
	}
	return json.Marshal(m)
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
	m, err := s.masker(c, k)
	if err != nil {
		return err
	}
	maskIssues(m, b.Issues)
	for key, v := range outputs {
		outputs[key] = m.Mask(v)
	}
	return noContent(c, store.Complete(c.r.Context(), s.pool, k.Dispatch, k.Agent, k.TokenHash, b.Result, b.Issues, outputs))
}
