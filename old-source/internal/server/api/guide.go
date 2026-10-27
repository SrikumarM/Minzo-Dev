// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"

	"github.com/batikair/pipelines/internal/server/guide"
	"github.com/batikair/pipelines/internal/server/rbac"
)

// guideRoutes declares the Guide routes (plan R49-R58); table appends them (plan KTD3). The Guide
// needs no project (R58): guide.view is judged on Any assignment.
func (s *Server) guideRoutes() []route {
	return []route{
		{Route: rbac.Route{Method: "GET", Pattern: "/api/guide", Perm: rbac.GuideView}, h: s.guideIndex},
		{Route: rbac.Route{Method: "GET", Pattern: "/api/guide/{page}", Perm: rbac.GuideView}, h: s.guidePage},
	}
}

// guideTaskJSON is a catalogue row with whether this server has the task's manifest (R51).
type guideTaskJSON struct {
	guide.Task
	Available bool `json:"available"`
}

// guideIndex answers GET /api/guide: every task page in catalogue order, and the references. A
// page set that does not parse answers 500 here and on guidePage only (plan KTD15).
func (s *Server) guideIndex(c *call) error {
	ix, err := guide.Load()
	if err != nil {
		return err
	}
	available := map[string]bool{}
	for _, t := range s.opts.Tasks.List() {
		available[fmt.Sprintf("%s@%d", t.Name, t.Major)] = true
	}
	tasks := make([]guideTaskJSON, len(ix.Tasks))
	for i, t := range ix.Tasks {
		tasks[i] = guideTaskJSON{Task: t, Available: available[t.Name]}
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"tasks": tasks, "references": ix.References})
	return nil
}

// guidePage answers GET /api/guide/{page} with one page's title and blocks.
func (s *Server) guidePage(c *call) error {
	ix, err := guide.Load()
	if err != nil {
		return err
	}
	p := ix.Pages[c.r.PathValue("page")]
	if p == nil {
		return notFound("guide page")
	}
	writeJSON(c.w, http.StatusOK, p)
	return nil
}
