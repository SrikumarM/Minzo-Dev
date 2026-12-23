// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"

	"minzo.dev/minzo/internal/server/guide"
	"minzo.dev/minzo/internal/server/rbac"
)

// guideRoutes declares the Guide routes (plan R49-R58); table appends them (plan KTD3). The Guide
// needs no project (R58): guide.view is judged on Any assignment.
func (s *Server) guideRoutes() []route {
	return []route{
		{Route: rbac.Route{Method: "GET", Pattern: "/api/guide", Perm: rbac.GuideView}, h: s.guideIndex},
		{Route: rbac.Route{Method: "GET", Pattern: "/api/guide/{page}", Perm: rbac.GuideView}, h: s.guidePage},
		{Route: rbac.Route{Method: "GET", Pattern: "/api/guide/charts/{file}", Perm: rbac.GuideView}, h: s.guideChart},
	}
}

// available names each task this server has a manifest for, as a step names it.
func (s *Server) available() map[string]bool {
	m := map[string]bool{}
	for _, t := range s.opts.Tasks.List() {
		m[fmt.Sprintf("%s@%d", t.Name, t.Major)] = true
	}
	return m
}

// guideIndex answers GET /api/guide: the tasks this server has, in catalogue order, and the
// references; a task not in this build is left out rather than listed as unavailable. A
// page set that does not parse answers 500 here and on guidePage only (plan KTD15).
func (s *Server) guideIndex(c *call) error {
	ix, err := guide.Load()
	if err != nil {
		return err
	}
	available := s.available()
	tasks := []guide.Task{}
	for _, t := range ix.Tasks {
		if available[t.Name] {
			tasks = append(tasks, t)
		}
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"tasks": tasks, "references": ix.References, "sections": ix.Sections})
	return nil
}

// guidePage answers GET /api/guide/{page} with one page's title and blocks; the page of a task
// this server does not have is not found.
func (s *Server) guidePage(c *call) error {
	ix, err := guide.Load()
	if err != nil {
		return err
	}
	p := ix.Pages[c.r.PathValue("page")]
	if p != nil {
		available := s.available()
		for _, t := range ix.Tasks {
			if t.Page == p.ID && !available[t.Name] {
				p = nil
				break
			}
		}
	}
	if p == nil {
		return notFound("guide page")
	}
	writeJSON(c.w, http.StatusOK, p)
	return nil
}

// guideChart answers GET /api/guide/charts/{file} with a chart a page's "chart" block names, an SVG
// file drawn ahead (guide.Chart). Opened on its own, the SVG may style itself but runs no script.
func (s *Server) guideChart(c *call) error {
	b, ok := guide.Chart(c.r.PathValue("file"))
	if !ok {
		return notFound("chart")
	}
	c.w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	c.w.Header().Set("X-Content-Type-Options", "nosniff")
	return serveImage(c, b, "image/svg+xml")
}
