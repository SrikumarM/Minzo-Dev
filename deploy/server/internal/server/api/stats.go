// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// statsWindows are the windows the dashboard offers, in days.
var statsWindows = []int{7, 30}

// statsWindowJSON says which window the answer covers. from and to are local dates in timeZone,
// the first and last day of the window; the day series reaches back one window further.
type statsWindowJSON struct {
	Days     int    `json:"days"`
	From     string `json:"from"`
	To       string `json:"to"`
	TimeZone string `json:"timeZone"`
}

// statsBucketJSON sums the runs of one local day, or of a whole window, when it carries no date.
// A rate or a percentile is null when nothing it is measured over happened, so an empty day reads
// as "nothing ran", never as a perfect rate or an instant run.
type statsBucketJSON struct {
	Date             string   `json:"date,omitempty"`
	Runs             int      `json:"runs"`
	Succeeded        int      `json:"succeeded"`
	Failed           int      `json:"failed"`
	Canceled         int      `json:"canceled"`
	Completed        int      `json:"completed"`
	SuccessRate      *float64 `json:"successRate"`
	MedianSeconds    *float64 `json:"medianSeconds"`
	P95Seconds       *float64 `json:"p95Seconds"`
	Deploys          int      `json:"deploys"`
	TimeToFixSeconds *float64 `json:"timeToFixSeconds"`
}

// statsRunJSON is one run of a pipeline health row, with the three fields its lamp is drawn from.
type statsRunJSON struct {
	Status        string  `json:"status"`
	Result        *string `json:"result"`
	WaitingReason string  `json:"waitingReason,omitempty"`
}

// statsPipelineJSON is one pipeline's health row over its newest runs, not over the window.
type statsPipelineJSON struct {
	ID            int64          `json:"id"`
	Name          string         `json:"name"`
	Folder        string         `json:"folder"`
	Runs          []statsRunJSON `json:"runs"`
	SuccessRate   *float64       `json:"successRate"`
	Judged        int            `json:"judged"`
	MedianSeconds *float64       `json:"medianSeconds"`
	LastRunAt     string         `json:"lastRunAt"`
}

// statsProjectJSON is one project's row over the window.
type statsProjectJSON struct {
	Project       string   `json:"project"`
	Runs          int      `json:"runs"`
	Succeeded     int      `json:"succeeded"`
	Canceled      int      `json:"canceled"`
	Completed     int      `json:"completed"`
	SuccessRate   *float64 `json:"successRate"`
	MedianSeconds *float64 `json:"medianSeconds"`
}

// statsFailureJSON is one stage that failed over the window, which the dashboard draws as a named
// row and a bar: the bar's width is the count against the worst row's, so it is the caller's to
// work out and is not sent. reason is the commonest error the stage's failures recorded, whether
// the server recorded it on the job or an agent reported it, and null when none of them recorded
// one: no reason recorded is not a reason that is empty.
type statsFailureJSON struct {
	Pipeline   string  `json:"pipeline"`
	PipelineID int64   `json:"pipelineId"`
	Stage      string  `json:"stage"`
	Failures   int     `json:"failures"`
	Reason     *string `json:"reason"`
}

// runStatsJSON is the whole answer: one call feeds a dashboard screen.
type runStatsJSON struct {
	Window    statsWindowJSON     `json:"window"`
	Current   statsBucketJSON     `json:"current"`
	Previous  statsBucketJSON     `json:"previous"`
	Days      []statsBucketJSON   `json:"days"`
	Pipelines []statsPipelineJSON `json:"pipelines"`
	Projects  []statsProjectJSON  `json:"projects"`
	Failures  []statsFailureJSON  `json:"failures"`
}

// runStats answers the dashboard's run statistics: the window's totals, the totals of the window
// before it, one bucket per local day over both windows, the stages that failed most over the
// window, and then either the project's pipeline health rows or, over every project, one row per
// project.
//
// The production deploys a bucket carries are the deploys to an environment flagged production
// (migration 0039), so there is no environment parameter: the flag is the answer the route used to
// take a name for, a name override would re-open the bug that a project calling production prod,
// live or anything in another language counted nought, and one name could not express a project
// that flags several.
func (s *Server) runStats(c *call) error {
	q := c.r.URL.Query()
	w := store.StatsWindow{Project: q.Get("project"), Days: statsWindows[0], TimeZone: "UTC"}
	if err := c.project(&w.Project); err != nil {
		return err
	}
	if v := q.Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || !slices.Contains(statsWindows, n) {
			return badRequest("days must be one of 7, 30")
		}
		w.Days = n
	}
	if v := q.Get("tz"); v != "" {
		if len(v) > 64 {
			return badRequest("tz must be at most 64 bytes")
		}
		w.TimeZone = v
	}
	// Without a project the caller reads every project they hold runs.view in, which the
	// visibility map already decides; with one, a project they cannot read does not exist.
	if w.Project != "" && !c.p.Can(rbac.RunsView, w.Project) {
		return notFound("project")
	}
	vis := c.p.Visibility(rbac.RunsView)
	// The stage failures name a pipeline, so RunStats is handed pipelines.view as well; the day
	// sums are unaffected by it.
	st, err := store.RunStats(c.ctx(), s.pool, w, vis, c.p.Visibility(rbac.PipelinesView))
	if errors.Is(err, store.ErrUnknownTimeZone) {
		return badRequest("tz must be a time zone the server knows, such as UTC or Asia/Kuala_Lumpur")
	}
	if err != nil {
		return err
	}
	out := runStatsJSON{Window: statsWindowJSON{Days: w.Days, TimeZone: w.TimeZone},
		Current: statsBucket(st.Current), Previous: statsBucket(st.Previous),
		Days: make([]statsBucketJSON, len(st.Days)), Pipelines: []statsPipelineJSON{}, Projects: []statsProjectJSON{},
		Failures: []statsFailureJSON{}}
	for i, b := range st.Days {
		out.Days[i] = statsBucket(b)
	}
	// Where runs fail is drawn with or without a project, so it is filled before either branch.
	for _, f := range st.Failures {
		out.Failures = append(out.Failures, statsFailureJSON{Pipeline: f.Pipeline, PipelineID: f.PipelineID,
			Stage: f.Stage, Failures: f.Failures, Reason: f.Reason})
	}
	// The series covers both windows, so the current one starts halfway along it.
	if n := len(out.Days); n > 0 {
		out.Window.From, out.Window.To = out.Days[n/2].Date, out.Days[n-1].Date
	}
	if w.Project == "" {
		ps, err := store.ProjectStats(c.ctx(), s.pool, w, vis)
		if err != nil {
			return err
		}
		for _, p := range ps {
			out.Projects = append(out.Projects, statsProjectJSON{Project: p.Project, Runs: p.Runs, Succeeded: p.Succeeded,
				Canceled: p.Canceled, Completed: p.Completed, SuccessRate: statsRate(p.Succeeded, p.Completed-p.Canceled),
				MedianSeconds: p.MedianSeconds})
		}
		writeJSON(c.w, http.StatusOK, out)
		return nil
	}
	// A health row names a pipeline, so it is also held to pipelines.view, as the analytics route is.
	ps, err := store.PipelineStats(c.ctx(), s.pool, w.Project, c.p.Visibility(rbac.PipelinesView), vis)
	if err != nil {
		return err
	}
	for _, p := range ps {
		row := statsPipelineJSON{ID: p.ID, Name: p.Name, Folder: p.Folder, Runs: make([]statsRunJSON, len(p.Runs)),
			SuccessRate: statsRate(p.Passed, p.Judged), Judged: p.Judged, MedianSeconds: p.MedianSeconds,
			LastRunAt: ts(p.LastRunAt)}
		for i, r := range p.Runs {
			row.Runs[i] = statsRunJSON{Status: r.Status, WaitingReason: r.WaitingReason}
			if r.Result != "" {
				row.Runs[i].Result = &p.Runs[i].Result
			}
		}
		out.Pipelines = append(out.Pipelines, row)
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

func statsBucket(b store.StatsBucket) statsBucketJSON {
	// A canceled run is nobody's failure, so it is out of the rate's denominator, as it is out of
	// a pipeline health row's and of the failure streaks the Pipelines screen counts.
	j := statsBucketJSON{Runs: b.Runs, Succeeded: b.Succeeded, Failed: b.Failed, Canceled: b.Canceled,
		Completed: b.Completed, SuccessRate: statsRate(b.Succeeded, b.Completed-b.Canceled),
		MedianSeconds: b.MedianSeconds, P95Seconds: b.P95Seconds, Deploys: b.Deploys, TimeToFixSeconds: b.FixSeconds}
	if b.Day != nil {
		j.Date = b.Day.Format(time.DateOnly)
	}
	return j
}

// statsRate is passed out of judged as a percentage; nil when nothing was judged, so no caller
// reads an empty day as a clean one.
func statsRate(passed, judged int) *float64 {
	if judged == 0 {
		return nil
	}
	v := float64(passed) * 100 / float64(judged)
	return &v
}
