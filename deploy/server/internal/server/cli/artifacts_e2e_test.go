// SPDX-License-Identifier: Apache-2.0

//go:build integration

package cli

import (
	"fmt"
	"strings"
)

// timelineText lists run's stages, jobs and steps, one per line.
func (e *gitE2E) timelineText(run int64) string {
	e.t.Helper()
	var tl struct {
		Stages []struct {
			Name string
			Jobs []struct {
				Name       string
				Dispatches []timelineDispatchE2E
			}
		}
	}
	e.call("GET", fmt.Sprintf("/api/runs/%d/timeline", run), nil, &tl)
	var b strings.Builder
	for _, st := range tl.Stages {
		for _, j := range st.Jobs {
			for _, d := range j.Dispatches {
				for _, s := range d.Steps {
					fmt.Fprintf(&b, "%s/%s: %s %s %v\n", st.Name, j.Name, s.Name, s.Result, s.Issues)
				}
			}
		}
	}
	return b.String()
}

// runLogs joins the stored lines of every dispatch of run.
func (e *gitE2E) runLogs(run int64) string {
	e.t.Helper()
	var tl struct {
		Stages []struct {
			Jobs []struct{ Dispatches []timelineDispatchE2E }
		}
	}
	e.call("GET", fmt.Sprintf("/api/runs/%d/timeline", run), nil, &tl)
	var b strings.Builder
	for _, st := range tl.Stages {
		for _, j := range st.Jobs {
			for _, d := range j.Dispatches {
				b.WriteString(stepText(e.logs(d.ID), 0))
			}
		}
	}
	return b.String()
}
