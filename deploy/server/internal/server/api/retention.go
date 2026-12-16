// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// retentionRoutes declares the retention policy routes (ADR 0037); table appends them.
func (s *Server) retentionRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, j rbac.Judged, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: j}, h: h}
	}
	const proj, pipe = "/api/projects/{p}/retention", "/api/projects/{p}/pipelines/{id}/retention"
	return []route{
		r("GET", "/api/retention/default", rbac.RetentionDefaultsView, rbac.Global, s.retentionDefault),
		critical("retention.save", r("PUT", "/api/retention/default", rbac.RetentionDefaultsEdit, rbac.Global, s.setRetentionDefault)),
		critical("retention.save", r("PUT", "/api/retention/logs", rbac.RetentionDefaultsEdit, rbac.Global, s.setLogRetentionDefault)),
		critical("retention.save", r("PUT", "/api/retention/artifacts", rbac.RetentionDefaultsEdit, rbac.Global, s.setArtifactRetentionDefault)),
		r("POST", "/api/retention/default/preview", rbac.RetentionDefaultsEdit, rbac.Global, s.previewRetentionDefault),
		r("GET", proj, rbac.RetentionView, rbac.Project, s.retentionProject),
		critical("retention.save", r("PUT", proj, rbac.RetentionEdit, rbac.Project, s.setRetentionProject)),
		r("POST", proj+"/preview", rbac.RetentionView, rbac.Project, s.previewRetentionProject),
		r("GET", pipe, rbac.RetentionView, rbac.Project, s.retentionPipeline),
		critical("retention.save", r("PUT", pipe, rbac.RetentionEdit, rbac.Project, s.setRetentionPipeline)),
		r("POST", pipe+"/preview", rbac.RetentionView, rbac.Project, s.previewRetentionPipeline),
	}
}

// Limits of a policy field.
const (
	maxKeepRuns       = 100_000
	maxDays           = 3650
	maxCacheMaxMB     = 10_000_000
	maxKeepProdReleas = 1000
	// previewMax is the most candidates the dry run counts; previewItems the most it lists.
	previewMax   = 10_000
	previewItems = 100
)

// policyJSON is a policy level: null inherits, 0 is no limit (keepProdReleases: 0 is off).
type policyJSON struct {
	KeepRuns   *int `json:"keepRuns"`
	KeepDays   *int `json:"keepDays"`
	CacheDays  *int `json:"cacheDays"`
	CacheMaxMB *int `json:"cacheMaxMb"`
	// KeepProdReleases is the default newest passing releases a production environment keeps (ADR
	// 0061). It lives on the project and global levels only; a pipeline body may not set it.
	KeepProdReleases *int `json:"keepProdReleases"`
}

func (p policyJSON) store() store.Policy { return store.Policy(p) }

func toPolicy(p store.Policy) policyJSON { return policyJSON(p) }

func (p policyJSON) validate() error {
	for _, f := range []struct {
		name string
		v    *int
		max  int
	}{{"keepRuns", p.KeepRuns, maxKeepRuns}, {"keepDays", p.KeepDays, maxDays}, {"cacheDays", p.CacheDays, maxDays},
		{"cacheMaxMb", p.CacheMaxMB, maxCacheMaxMB}, {"keepProdReleases", p.KeepProdReleases, maxKeepProdReleas}} {
		if f.v != nil && (*f.v < 0 || *f.v > f.max) {
			return badRequest("%s must be an integer from 0 to %d; leave it out to inherit", f.name, f.max)
		}
	}
	return nil
}

// retentionJSON is one level of the policy with what it inherits and what applies.
type retentionJSON struct {
	Policy    policyJSON `json:"policy"`
	Inherited policyJSON `json:"inherited"` // what clearing the level's own fields gives
	Effective policyJSON `json:"effective"`
}

func (s *Server) retentionLevel(c *call, scope store.RetentionScope) (retentionJSON, error) {
	eff, inh, err := store.EffectivePolicy(c.ctx(), s.pool, scope)
	if err != nil {
		return retentionJSON{}, err
	}
	own, err := store.PolicyAt(c.ctx(), s.pool, scope)
	return retentionJSON{toPolicy(own), toPolicy(inh), toPolicy(eff)}, err
}

// retentionDefault returns the global default with the housekeeping settings that also shape
// retention: the log-retention window (the admin setting when set, else the MZ_LOG_RETENTION_DAYS
// fallback) and the artifact window and kept-runs count (admin settings with a built-in default,
// no env var). All three are editable here (PUT /api/retention/logs and /api/retention/artifacts).
func (s *Server) retentionDefault(c *call) error {
	lv, err := s.retentionLevel(c, store.RetentionScope{})
	if err != nil {
		return err
	}
	logDays := s.opts.LogRetentionDays
	if d, set, err := store.LogRetentionDays(c.ctx(), s.pool); err != nil {
		return err
	} else if set {
		logDays = d
	}
	artDays, keep, err := store.ArtifactRetention(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, struct {
		retentionJSON
		Settings struct {
			LogRetentionDays      int `json:"logRetentionDays"`
			ArtifactRetentionDays int `json:"artifactRetentionDays"`
			ArtifactKeepRuns      int `json:"artifactKeepRuns"`
		} `json:"settings"`
	}{lv, struct {
		LogRetentionDays      int `json:"logRetentionDays"`
		ArtifactRetentionDays int `json:"artifactRetentionDays"`
		ArtifactKeepRuns      int `json:"artifactKeepRuns"`
	}{logDays, artDays, keep}})
	return nil
}

// setLogRetentionDefault stores the admin log-retention window (days 0..3650; 0 keeps log lines
// for ever). The log retention purger reads it each pass, so a change takes effect within a tick.
func (s *Server) setLogRetentionDefault(c *call) error {
	var b struct {
		Days *int `json:"logRetentionDays"`
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Days == nil || *b.Days < 0 || *b.Days > 3650 {
		return badRequest("logRetentionDays must be an integer from 0 to 3650; 0 keeps log lines for ever")
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		old := map[string]any{"logRetentionDays": nil} // null: the server's own setting applied
		days, set, err := store.LogRetentionDays(c.ctx(), tx)
		if err != nil {
			return err
		}
		if set {
			old["logRetentionDays"] = days
		}
		if err := store.SetLogRetentionDays(c.ctx(), tx, *b.Days, c.p.User.ID); err != nil {
			return err
		}
		return c.audit(tx, "retention.update", "retention", "logs", changed(map[string]any{"logRetentionDays": *b.Days}, old, b))
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, b)
	return nil
}

// setArtifactRetentionDefault stores the admin artifact-retention window (days 0..3650; 0 keeps
// artifacts for ever) and the newest successful runs per pipeline that keep their artifacts
// (0..maxKeepRuns). The artifact pruner reads them each pass, so a change takes effect within a tick.
func (s *Server) setArtifactRetentionDefault(c *call) error {
	var b struct {
		Days *int `json:"artifactRetentionDays"`
		Keep *int `json:"artifactKeepRuns"`
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Days == nil || *b.Days < 0 || *b.Days > maxDays {
		return badRequest("artifactRetentionDays must be an integer from 0 to %d; 0 keeps artifacts for ever", maxDays)
	}
	if b.Keep == nil || *b.Keep < 0 || *b.Keep > maxKeepRuns {
		return badRequest("artifactKeepRuns must be an integer from 0 to %d", maxKeepRuns)
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		days, keep, err := store.ArtifactRetention(c.ctx(), tx)
		if err != nil {
			return err
		}
		if err := store.SetArtifactRetention(c.ctx(), tx, *b.Days, *b.Keep, c.p.User.ID); err != nil {
			return err
		}
		return c.audit(tx, "retention.update", "retention", "artifacts",
			changed(map[string]any{"artifactRetentionDays": *b.Days, "artifactKeepRuns": *b.Keep},
				map[string]any{"artifactRetentionDays": days, "artifactKeepRuns": keep}, b))
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, b)
	return nil
}

type usageJSON struct {
	Runs                 int64 `json:"runs"`
	ArtifactBytes        int64 `json:"artifactBytes"`
	CacheBytes           int64 `json:"cacheBytes"`
	LogBytesEstimate     int64 `json:"logBytesEstimate"` // stored log lines times store.LogLineBytes
	LogBytesIsAnEstimate bool  `json:"logBytesIsEstimate"`
}

type pipelineUsageJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	usageJSON
}

func usageOf(u store.PipelineStorage) usageJSON {
	return usageJSON{u.Runs, u.ArtifactBytes, u.CacheBytes, u.LogLines * store.LogLineBytes, true}
}

// retentionProject returns the project's override, what applies and the storage the project uses.
func (s *Server) retentionProject(c *call) error {
	id, err := s.retentionProjectID(c)
	if err != nil {
		return err
	}
	lv, err := s.retentionLevel(c, store.RetentionScope{Project: id})
	if err != nil {
		return err
	}
	rows, err := store.ProjectStorage(c.ctx(), s.pool, id, c.p.Visibility(rbac.RunsView))
	if err != nil {
		return err
	}
	total := usageJSON{LogBytesIsAnEstimate: true}
	pipelines := make([]pipelineUsageJSON, len(rows))
	for i, r := range rows {
		u := usageOf(r)
		pipelines[i] = pipelineUsageJSON{r.ID, r.Name, u}
		total.Runs += u.Runs
		total.ArtifactBytes += u.ArtifactBytes
		total.CacheBytes += u.CacheBytes
		total.LogBytesEstimate += u.LogBytesEstimate
	}
	writeJSON(c.w, http.StatusOK, struct {
		retentionJSON
		Usage     usageJSON           `json:"usage"`
		Pipelines []pipelineUsageJSON `json:"pipelines"`
	}{lv, total, pipelines})
	return nil
}

func (s *Server) retentionProjectID(c *call) (int64, error) {
	id, err := store.ProjectID(c.ctx(), s.pool, c.r.PathValue("p"))
	if errors.Is(err, store.ErrNotFound) {
		return 0, notFound("project")
	}
	return id, err
}

func (s *Server) retentionPipeline(c *call) error {
	p, err := s.projectPipeline(c, rbac.RetentionView)
	if err != nil {
		return err
	}
	scope, err := s.pipelineScope(c, p)
	if err != nil {
		return err
	}
	lv, err := s.retentionLevel(c, scope)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, lv)
	return nil
}

func (s *Server) setRetentionDefault(c *call) error {
	return s.setRetention(c, store.RetentionScope{}, "global", map[string]any{})
}

func (s *Server) setRetentionProject(c *call) error {
	id, err := s.retentionProjectID(c)
	if err != nil {
		return err
	}
	return s.setRetention(c, store.RetentionScope{Project: id}, "project:"+c.r.PathValue("p"), map[string]any{"project": c.r.PathValue("p")})
}

func (s *Server) setRetentionPipeline(c *call) error {
	p, err := s.projectPipeline(c, rbac.RetentionEdit)
	if err != nil {
		return err
	}
	scope, err := s.pipelineScope(c, p)
	if err != nil {
		return err
	}
	return s.setRetention(c, scope, "pipeline:"+itoa(p.ID),
		map[string]any{"project": p.Project, "pipeline": p.Name})
}

// setRetention replaces the policy at scope with the body, which is a policyJSON; null fields
// inherit, and at a project or pipeline an all-null body removes the override. Audit row
// retention.update records the policy before and after.
func (s *Server) setRetention(c *call, scope store.RetentionScope, target string, data map[string]any) error {
	var b policyJSON
	if err := decode(c, &b); err != nil {
		return err
	}
	if err := b.validate(); err != nil {
		return err
	}
	// keepProdReleases is a production-environment default; a pipeline has no such setting.
	if scope.Pipeline != 0 && b.KeepProdReleases != nil {
		return badRequest("keepProdReleases is set on the project or the default policy, not a pipeline")
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		before, err := store.PolicyAt(c.ctx(), tx, scope)
		if err != nil {
			return err
		}
		if err := store.SetPolicy(c.ctx(), tx, scope, b.store(), c.p.User.ID); err != nil {
			return err
		}
		data["before"], data["after"] = toPolicy(before), b
		return c.audit(tx, "retention.update", "retention", target, data)
	})
	if err != nil {
		return err
	}
	lv, err := s.retentionLevel(c, scope)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, lv)
	return nil
}

func (s *Server) previewRetentionDefault(c *call) error {
	return s.previewRetention(c, store.RetentionScope{})
}

func (s *Server) previewRetentionProject(c *call) error {
	id, err := s.retentionProjectID(c)
	if err != nil {
		return err
	}
	return s.previewRetention(c, store.RetentionScope{Project: id})
}

func (s *Server) previewRetentionPipeline(c *call) error {
	p, err := s.projectPipeline(c, rbac.RetentionView)
	if err != nil {
		return err
	}
	scope, err := s.pipelineScope(c, p)
	if err != nil {
		return err
	}
	return s.previewRetention(c, scope)
}

type candidateJSON struct {
	ID            int64   `json:"id"`
	Project       string  `json:"project"`
	Pipeline      string  `json:"pipeline"`
	Number        int64   `json:"number"`
	BuildNumber   string  `json:"buildNumber"`
	Result        string  `json:"result"`
	FinishedAt    *string `json:"finishedAt"`
	ArtifactBytes int64   `json:"artifactBytes"`
}

// previewRetention is the dry run: the runs the policy at scope deletes now. A body {"policy": {...}}
// asks what that policy would delete before it is saved; without a body the stored policy is read.
// It lists the oldest previewItems runs of at most previewMax counted.
// shortcut: one page and a capped count, no cursor and no reason per kept run, add both when a large policy needs an audit (TD-254)
func (s *Server) previewRetention(c *call, scope store.RetentionScope) error {
	var b struct {
		Policy *policyJSON `json:"policy"`
	}
	if c.r.ContentLength != 0 {
		if err := decode(c, &b); err != nil {
			return err
		}
	}
	var proposed *store.Policy
	if b.Policy != nil {
		if err := b.Policy.validate(); err != nil {
			return err
		}
		p := b.Policy.store()
		proposed = &p
	}
	ids, err := store.PreviewCandidates(c.ctx(), s.pool, scope, proposed, previewMax)
	if err != nil {
		return err
	}
	list := ids[:min(len(ids), previewItems)]
	runs, bytes, count, err := store.CandidateRuns(c.ctx(), s.pool, ids, list, c.p.Visibility(rbac.RunsView))
	if err != nil {
		return err
	}
	items := make([]candidateJSON, len(runs))
	for i, r := range runs {
		items[i] = candidateJSON{r.ID, r.Project, r.Pipeline, r.Number, r.BuildNumber, r.Result, optTS(r.FinishedAt), r.ArtifactBytes}
	}
	writeJSON(c.w, http.StatusOK, struct {
		Count         int             `json:"count"`
		Capped        bool            `json:"capped"` // more than previewMax runs match; count is previewMax
		ArtifactBytes int64           `json:"artifactBytes"`
		Items         []candidateJSON `json:"items"`
	}{count, len(ids) >= previewMax, bytes, items})
	return nil
}

// pipelineScope is the policy level of pipeline p.
func (s *Server) pipelineScope(c *call, p store.Pipeline) (store.RetentionScope, error) {
	id, err := store.ProjectID(c.ctx(), s.pool, p.Project)
	return store.RetentionScope{Project: id, Pipeline: p.ID}, err
}
