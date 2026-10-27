// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"slices"

	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// rerunRoutes declares the rerun route (ADR 0026); table appends it.
func (s *Server) rerunRoutes() []route {
	return []route{
		{Route: rbac.Route{Method: "POST", Pattern: "/api/runs/{id}/stages/{name}/rerun", Perm: rbac.RunsRerun, Judged: rbac.Project}, h: s.rerunStage},
	}
}

// rerunJSON is the answer of a rerun: the reopened run, the new attempt of the stage and the
// Skipped dependents that were re-attempted with it.
type rerunJSON struct {
	runItemJSON
	Stage    rerunStageJSON `json:"stage"`
	Cascaded []string       `json:"cascaded"`
}

type rerunStageJSON struct {
	Name    string `json:"name"`
	Attempt int    `json:"attempt"`
}

// rerunStage gives a stage of a completed run a new attempt and reopens the run (ADR 0026): body
// {"mode": "stage" | "failed" | "all"}, default stage. A refused rule answers 409 with its code.
func (s *Server) rerunStage(c *call) error {
	var b struct{ Mode string }
	if c.r.ContentLength != 0 {
		if err := decode(c, &b); err != nil {
			return err
		}
	}
	name := c.r.PathValue("name")
	var res store.RerunResult
	r, err := s.changeRun(c, rbac.RunsRerun, func(tx pgx.Tx, r store.Run) (err error) {
		if b.Mode == "" {
			b.Mode = store.RerunStageMode
		}
		if !slices.Contains([]string{store.RerunStageMode, store.RerunFailedMode, store.RerunAllMode}, b.Mode) {
			return badRequest("mode must be stage, failed or all")
		}
		if res, err = store.RerunStage(c.ctx(), tx, r.ID, name, b.Mode); errors.Is(err, store.ErrNotFound) {
			return notFound("stage")
		} else if err != nil {
			return err
		}
		data := runAudit(r)
		data["stage"], data["mode"], data["attempt"], data["cascaded"] = name, b.Mode, res.StageAttempt, nonNilStrings(res.Cascaded)
		return c.audit(tx, "run.rerun", "run", itoa(r.ID), data)
	})
	var re *store.RerunError
	switch {
	case errors.As(err, &re):
		return &apiError{status: http.StatusConflict, code: re.Code, msg: re.Msg, reason: "conflict"}
	case err != nil:
		return err
	}
	writeJSON(c.w, http.StatusAccepted, rerunJSON{runItemJSON: toRunItem(r), Stage: rerunStageJSON{Name: name, Attempt: res.StageAttempt},
		Cascaded: nonNilStrings(res.Cascaded)})
	return nil
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
