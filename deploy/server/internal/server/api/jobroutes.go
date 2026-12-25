// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/minzo/internal/mask"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/checks"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
)

// jobKey reads the dispatch id and the job token of a job route. Each store write then checks
// them in its own statement (KTD14).
func jobKey(c *agentCall) (store.JobKey, error) {
	id, err := strconv.ParseInt(c.r.PathValue("id"), 10, 64)
	if err != nil {
		return store.JobKey{}, notFound("dispatch")
	}
	return tokenKey(c, id)
}

// tokenKey is jobKey for dispatch id, which the artifact routes carry in the body.
func tokenKey(c *agentCall, id int64) (store.JobKey, error) {
	token := c.r.Header.Get(protocol.JobTokenHeader)
	if !strings.HasPrefix(token, auth.JobTokenPrefix) {
		return store.JobKey{}, errJobToken
	}
	return store.JobKey{Dispatch: id, Agent: c.key.ID, TokenHash: auth.Hash(token)}, nil
}

// jobError answers a refused job route write: 401 when the job token is not valid for a running
// dispatch of the agent, 400 or 413 for a body the agent must drop rather than retry (R46).
func jobError(err error) error {
	var r *store.Refusal
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errJobToken
	case errors.As(err, &r) && errors.Is(r, store.ErrTooLarge):
		return &apiError{status: http.StatusRequestEntityTooLarge, code: "too_large", msg: r.Msg}
	case errors.As(err, &r) && errors.Is(r, store.ErrInvalid):
		return badRequest("%s", r.Msg)
	}
	return err
}

// masker returns the pass-2 masker of dispatch id (R19, KTD9): the secrets of the groups of its
// run's project, the secret variables of its run, the auth of the connections its connection refs
// name (R26), and the job token the request presents, the only plain copy of it the server sees.
// A sealed value that does not open is logged without its bytes and skipped, because failing the
// write would only lose the agent's report.
// shortcut: rebuilt on every agent write, cache it per dispatch when agent writes show up in
// database load (TD-68).
func (s *Server) masker(c *agentCall, k store.JobKey) (*mask.Masker, error) {
	// Authorize the job token against the dispatch before opening any secret: the store write below
	// gates under lock, but the masker opens the dispatch's project's secrets first, so without this
	// check an agent could make the server decrypt another dispatch's secrets by presenting any token
	// for any id. It gets no value back - the write still fails - but the decryption must not run (AP4).
	if err := store.VerifyJobKey(c.r.Context(), s.pool, k); err != nil {
		return nil, jobError(err)
	}
	id := k.Dispatch
	src, err := store.SecretSources(c.r.Context(), s.pool, id, nil)
	if err != nil {
		return nil, err
	}
	values := []string{c.r.Header.Get(protocol.JobTokenHeader)}
	for name, sealed := range src.Groups {
		vs, err := s.opts.Sealer.OpenGroup(sealed)
		if err != nil {
			s.log.Error("masking skips a variable group whose secrets do not open", "dispatch", id, "group", name, "err", err)
		}
		values = slices.AppendSeq(values, maps.Values(vs))
	}
	for v, sealed := range src.Vars {
		plain, err := s.opts.Sealer.Open(secrets.RunVariablePurpose, sealed)
		if err != nil {
			s.log.Error("masking skips a run variable that does not open", "dispatch", v.Dispatch, "variable", v.Name, "err", err)
		}
		values = append(values, string(plain))
	}
	conns, err := store.DispatchConnections(c.r.Context(), s.pool, id)
	if err != nil {
		return nil, err
	}
	for name, conn := range conns {
		a, err := gitprovider.OpenAuth(s.opts.Sealer, conn)
		if err != nil {
			s.log.Error("masking skips a connection whose auth does not open", "dispatch", id, "connection", name, "err", err)
		}
		values = append(values, protocol.ConnectionAuth(a).Secrets()...)
	}
	return mask.New(values...), nil
}

// maskIssues masks the texts of issues with m, as the agent does.
func maskIssues(m *mask.Masker, issues []protocol.Issue) {
	for i, is := range issues {
		issues[i].Message, issues[i].SourcePath, issues[i].Code = m.Mask(is.Message), m.Mask(is.SourcePath), m.Mask(is.Code)
	}
}

// maskInputs returns the first protocol.MaxRecordInputs inputs by name with their values masked by m,
// as the agent masks them; the store cuts each value after this, so a cut never splits a secret.
func maskInputs(m *mask.Masker, in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, min(len(in), protocol.MaxRecordInputs))
	for _, k := range slices.Sorted(maps.Keys(in)) {
		if len(out) == protocol.MaxRecordInputs {
			break
		}
		out[k] = m.Mask(in[k])
	}
	return out
}

func noContent(c *agentCall, err error) error {
	if err != nil {
		return jobError(err)
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// timelineRecords stores the step records the agent reports.
func (s *Server) timelineRecords(c *agentCall) error {
	k, err := jobKey(c)
	if err != nil {
		return err
	}
	var recs []protocol.TimelineRecord
	if err := readJSON(c.w, c.r, &recs); err != nil {
		return err
	}
	if len(recs) > protocol.MaxRecords {
		return badRequest("send at most %d records at once", protocol.MaxRecords)
	}
	for i, r := range recs {
		switch {
		case r.Seq < 0:
			return badRequest("seq must be at least 0")
		case !protocol.KindValid(r.Kind):
			return badRequest("kind must be init, checkout, task, post or finalize")
		case r.Status == protocol.StepRunning:
			recs[i].Result = ""
		case r.Status != protocol.StepCompleted:
			return badRequest("status must be running or completed")
		case r.Result != protocol.Succeeded && r.Result != protocol.SucceededWithIssues && r.Result != protocol.Failed &&
			r.Result != protocol.Canceled && r.Result != protocol.Skipped:
			return badRequest("the result of a completed record must be Succeeded, SucceededWithIssues, Failed, Canceled or Skipped")
		}
	}
	m, err := s.masker(c, k)
	if err != nil {
		return err
	}
	for i := range recs {
		recs[i].Name = m.Mask(recs[i].Name)
		maskIssues(m, recs[i].Issues)
		recs[i].Inputs = maskInputs(m, recs[i].Inputs)
	}
	return noContent(c, store.UpsertTimeline(c.r.Context(), s.pool, k, recs))
}

// logLines stores a batch of one step's log lines.
func (s *Server) logLines(c *agentCall) error {
	k, err := jobKey(c)
	if err != nil {
		return err
	}
	var b protocol.LogBatch
	if err := readJSON(c.w, c.r, &b); err != nil {
		return err
	}
	switch {
	case len(b.Lines) > protocol.MaxBatchLines:
		return badRequest("send at most %d lines at once", protocol.MaxBatchLines)
	case b.StepSeq < 0:
		return badRequest("stepSeq must be at least 0")
	case b.FromLine < 1:
		return badRequest("fromLine must be at least 1")
	case b.FromLine-1 > protocol.MaxDispatchLines-len(b.Lines):
		return badRequest("line numbers end at %d", protocol.MaxDispatchLines)
	}
	m, err := s.masker(c, k)
	if err != nil {
		return err
	}
	for i := range b.Lines {
		b.Lines[i].Text = m.Mask(b.Lines[i].Text) // before the store cuts it, so a cut never splits a secret
	}
	return noContent(c, store.AddLogLines(c.r.Context(), s.pool, k, b.StepSeq, b.FromLine, b.Lines))
}

// secureFile answers a SecureFileDownload@1, SshKeySetup@1, ApkSign@1, InstallSigningCertificate@1
// or InstallProvisioningProfile@1 step with the file it names (R18, KTD10). Any file the job may
// not have is the same 404, so a job cannot probe for others.
func (s *Server) secureFile(c *agentCall) error {
	k, err := jobKey(c)
	if err != nil {
		return err
	}
	var b protocol.SecureFileRequest
	if err := readJSON(c.w, c.r, &b); err != nil {
		return err
	}
	f, err := store.JobSecureFile(c.r.Context(), s.pool, k, b.SecureFile)
	switch {
	case err != nil:
		return jobError(err)
	case f.Content == nil:
		return &apiError{status: http.StatusNotFound, code: "not_found", msg: fmt.Sprintf("secure file '%s' is not available to this job", b.SecureFile)}
	}
	if err := s.fileAllowed(c.r.Context(), f); err != nil {
		return err
	}
	content, err := s.opts.Sealer.Open(secrets.SecureFilePurpose, f.Content)
	if err != nil {
		return unprocessable(nil, "secure file '%s' cannot be read with this server's master key", f.Name)
	}
	out := protocol.SecureFileResponse{Name: f.Name, Content: content}
	switch {
	case b.Seal && c.key.SealKey != nil:
		if out.Sealed, err = protocol.SealSecrets(c.key.SealKey, k.Dispatch, c.key.ID, content); err != nil {
			return err
		}
		out.Content = nil
	case s.opts.RequireSealedSecrets:
		return &apiError{status: http.StatusForbidden, code: "forbidden", msg: fmt.Sprintf("secure file '%s' was not sent: this agent cannot take it sealed, "+
			"and the server requires sealed secrets (MZ_REQUIRE_SEALED_SECRETS); update the agent and restart it, or run configure again", f.Name)}
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// fileAllowed judges secure file f for its job again, as the stage gate did (ADR 0076): the file
// must permit the run's pipeline, the run's branch must pass its branch control, and its approval
// check needs an approved approval of the job's stage. A file named by a variable reaches no
// stage gate, so it has none: a 403 then says so.
func (s *Server) fileAllowed(ctx context.Context, f store.JobFile) error {
	r, err := store.FileRulesByID(ctx, s.pool, f.Pipeline, f.ID)
	if err != nil {
		return err
	}
	what := fmt.Sprintf("secure file '%s'", f.Name)
	refuse := func(format string, a ...any) error {
		return &apiError{status: http.StatusForbidden, code: "forbidden", msg: what + ": " + fmt.Sprintf(format, a...)}
	}
	if !r.Allowed {
		return refuse("this pipeline may not use it; allow the pipeline on the file's Pipeline permissions tab")
	}
	for _, ch := range r.Checks {
		switch ch.Kind {
		case checks.BranchControlKind:
			if err := checks.Branch(what, ch.Config, f.Branch); err != nil {
				return &apiError{status: http.StatusForbidden, code: "forbidden", msg: err.Error()}
			}
		case checks.ApprovalKind:
			a, err := store.StageFileApproval(ctx, s.pool, f.Stage, f.ID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			if err != nil || a.Status != "approved" {
				return refuse("it needs an approval that this stage did not get; name the file in the pipeline without a variable, so the stage waits for its approval")
			}
		}
	}
	return nil
}

// runVariables stores, sealed, the secret variables the agent reports. Non-secret outputs travel
// only in complete, so one source holds each value.
func (s *Server) runVariables(c *agentCall) error {
	k, err := jobKey(c)
	if err != nil {
		return err
	}
	var vars []protocol.Variable
	if err := readJSON(c.w, c.r, &vars); err != nil {
		return err
	}
	if len(vars) > protocol.MaxVariables {
		return badRequest("send at most %d variables at once", protocol.MaxVariables)
	}
	if s.opts.Sealer == nil {
		return errors.New("the variables route needs a sealer")
	}
	out := make([]store.RunVariable, len(vars))
	for i, v := range vars {
		if !v.IsSecret {
			return badRequest("only secret variables are reported here; non-secret outputs go in complete")
		}
		if len(v.Value) > protocol.MaxVariableValue {
			return badRequest("a variable value must be at most %d bytes", protocol.MaxVariableValue)
		}
		out[i] = store.RunVariable{StepName: v.StepName, Name: v.Name, IsOutput: v.IsOutput,
			Sealed: s.opts.Sealer.Seal(secrets.RunVariablePurpose, []byte(v.Value))}
	}
	return noContent(c, store.SetRunVariables(c.r.Context(), s.pool, k, out))
}
