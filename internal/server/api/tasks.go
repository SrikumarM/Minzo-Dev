// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// taskJSON is a task as GET /api/tasks lists it (R40, KTD15).
type taskJSON struct {
	Name     string          `json:"name"`
	Versions []string        `json:"versions"`
	BuiltIn  bool            `json:"builtIn"`
	Inputs   []taskInputJSON `json:"inputs"`
}

// taskInputJSON is one manifest input of a task.
type taskInputJSON struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Required bool     `json:"required"`
	Default  string   `json:"default"`
	Options  []string `json:"options"`
}

// listTasks lists the built-in tasks that ship, in catalogue order, on one page. No plugin
// tasks exist yet, so every task is built in.
func (s *Server) listTasks(c *call) error {
	ts := s.opts.Tasks.List()
	items := make([]taskJSON, len(ts))
	for i, t := range ts {
		ins := make([]taskInputJSON, len(t.Inputs))
		for j, in := range t.Inputs {
			ins[j] = taskInputJSON{Name: in.Name, Type: in.Type, Required: in.Required, Default: in.Default, Options: in.Options}
		}
		items[i] = taskJSON{Name: t.Name, Versions: []string{t.Version}, BuiltIn: true, Inputs: ins}
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}
