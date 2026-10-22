// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/store"
)

// runVariablePurpose seals the values of run_variables.
const runVariablePurpose = "runVariable.value"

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
		case r.Seq < 1:
			return badRequest("seq must be at least 1")
		case r.Status == protocol.StepRunning:
			recs[i].Result = ""
		case r.Status != protocol.StepCompleted:
			return badRequest("status must be running or completed")
		case r.Result != protocol.Succeeded && r.Result != protocol.SucceededWithIssues && r.Result != protocol.Failed &&
			r.Result != protocol.Canceled && r.Result != protocol.Skipped:
			return badRequest("the result of a completed record must be Succeeded, SucceededWithIssues, Failed, Canceled or Skipped")
		}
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
	case b.StepSeq < 1:
		return badRequest("stepSeq must be at least 1")
	case b.FromLine < 1:
		return badRequest("fromLine must be at least 1")
	case b.FromLine-1 > protocol.MaxDispatchLines-len(b.Lines):
		return badRequest("line numbers end at %d", protocol.MaxDispatchLines)
	}
	return noContent(c, store.AddLogLines(c.r.Context(), s.pool, k, b.StepSeq, b.FromLine, b.Lines))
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
			Sealed: s.opts.Sealer.Seal(runVariablePurpose, []byte(v.Value))}
	}
	return noContent(c, store.SetRunVariables(c.r.Context(), s.pool, k, out))
}
