// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
)

// favouriteRoutes declares the star routes (ADR 0026); table appends them.
func (s *Server) favouriteRoutes() []route {
	r := func(method string, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: "/api/projects/{p}/pipelines/{id}/favourite", Perm: rbac.PipelinesView, Judged: rbac.Project}, h: h}
	}
	return []route{r("PUT", s.favourite), r("DELETE", s.unfavourite)}
}

// favourite stars the pipeline for the caller; starring twice changes nothing. A star is a
// personal preference: no audit row and no Own rule, only that the caller sees the pipeline.
func (s *Server) favourite(c *call) error {
	p, err := s.projectPipeline(c, rbac.PipelinesView)
	if err != nil {
		return err
	}
	err = store.Favourite(c.ctx(), s.pool, c.p.User.ID, p.ID)
	if errors.Is(err, store.ErrTooMany) {
		return &apiError{status: http.StatusConflict, code: "too_many_favourites",
			msg: fmt.Sprintf("you star %d pipelines already; remove a star first", store.MaxFavourites)}
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// unfavourite removes the caller's star from the pipeline; removing none changes nothing.
func (s *Server) unfavourite(c *call) error {
	p, err := s.projectPipeline(c, rbac.PipelinesView)
	if err != nil {
		return err
	}
	if err := store.Unfavourite(c.ctx(), s.pool, c.p.User.ID, p.ID); err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
