// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// taskJSON is a task as GET /api/tasks lists it (R40, KTD15). Its inputs are in the Guide
// (plan R53).
type taskJSON struct {
	Name     string   `json:"name"`
	Versions []string `json:"versions"`
	BuiltIn  bool     `json:"builtIn"`
}

// listTasks lists the built-in tasks that ship, in catalogue order, on one page. No plugin
// tasks exist yet, so every task is built in.
func (s *Server) listTasks(c *call) error {
	ts := s.opts.Tasks.List()
	items := make([]taskJSON, len(ts))
	for i, t := range ts {
		items[i] = taskJSON{Name: t.Name, Versions: []string{t.Version}, BuiltIn: true}
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}
