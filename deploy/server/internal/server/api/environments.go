// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/checks"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// maxKeepReleases caps a per-environment keep_releases (ADR 0061).
const maxKeepReleases = 1000

type environmentJSON struct {
	ID      int64  `json:"id"`
	Project string `json:"project"`
	Name    string `json:"name"`
	// Position is the environment's place in its project's delivery path, from 1. The list stays
	// in id order, so a client that draws the path sorts by (position, id): two environments of a
	// project may share a position.
	Position int `json:"position"`
	// Production marks an environment a deploy to which is a production deploy. A project may have
	// several, for regional production environments.
	Production bool   `json:"production"`
	Resources  int    `json:"resources"`
	CreatedAt  string `json:"createdAt"`
	// KeepReleases is how many of the newest passing releases to this environment are kept (ADR
	// 0061); null inherits, 0 is off.
	KeepReleases *int `json:"keepReleases"`
	// LastDeployment is the newest deployment to it of a run the caller may see; nil: never
	// deployed (plan R87).
	LastDeployment *deploymentJSON `json:"lastDeployment"`
}

func toEnvironment(e store.Environment) environmentJSON {
	return environmentJSON{ID: e.ID, Project: e.Project, Name: e.Name, Position: e.Position, Production: e.Production,
		Resources: e.Resources, CreatedAt: ts(e.CreatedAt), KeepReleases: e.KeepReleases}
}

// deploymentJSON is one deployment job to an environment (plan R89).
type deploymentJSON struct {
	ID            int64   `json:"id"`
	RunID         int64   `json:"runId"`
	BuildNumber   string  `json:"buildNumber"`
	SourceMessage string  `json:"sourceMessage"`
	Pipeline      string  `json:"pipeline"`
	Stage         string  `json:"stage"`
	Job           string  `json:"job"`
	Status        string  `json:"status"` // running or completed
	Result        *string `json:"result"` // the worst over the job's instances; nil until completed
	RequestedBy   *string `json:"requestedBy"`
	StartedAt     *string `json:"startedAt"`
	FinishedAt    *string `json:"finishedAt"`
	Attempt       int     `json:"attempt"` // the attempt of its stage: a rerun is a new deployment
	SourceBranch  string  `json:"sourceBranch"`
	SourceSha     string  `json:"sourceSha"`
	// RedeployOfRunID is the source run of a redeploy run, whose artifacts and commit were deployed; nil: not a redeploy.
	RedeployOfRunID *int64   `json:"redeployOfRunId"`
	Approvers       []string `json:"approvers"` // who approved the environment's approval check of the stage
	Artifacts       []string `json:"artifacts"` // the names of the artifacts deployed
}

func toDeployment(d store.Deployment) *deploymentJSON {
	out := &deploymentJSON{ID: d.ID, RunID: d.RunID, BuildNumber: d.BuildNumber, SourceMessage: d.Message, Pipeline: d.Pipeline,
		Stage: d.Stage, Job: d.Job, Status: d.Status, Result: d.Result, StartedAt: optTS(d.StartedAt), FinishedAt: optTS(d.FinishedAt),
		Attempt: d.Attempt, SourceBranch: d.SourceBranch, SourceSha: d.SourceSHA, RedeployOfRunID: d.RedeployOfRunID,
		Approvers: nonNilStrings(d.Approvers), Artifacts: nonNilStrings(d.Artifacts)}
	if d.RequestedBy != "" {
		out.RequestedBy = &d.RequestedBy
	}
	return out
}

type resourceJSON struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	AgentID     int64    `json:"agentId"`
	AgentStatus string   `json:"agentStatus"`
	Enabled     bool     `json:"enabled"`
	Tags        []string `json:"tags"`
	Kind        string   `json:"kind"` // agent or pool (ADR 0067)
	// A pool resource's pool and its agent counts; pointers so an agent item has none of these
	// keys while a pool with no agents still says 0.
	PoolID       *int64  `json:"poolId,omitempty"`
	Pool         *string `json:"pool,omitempty"`
	Agents       *int    `json:"agents,omitempty"`
	OnlineAgents *int    `json:"onlineAgents,omitempty"`
}

func toResource(r store.Resource) resourceJSON {
	out := resourceJSON{ID: r.ID, Name: r.Name, AgentID: r.AgentID, AgentStatus: r.AgentState, Enabled: r.Enabled, Tags: r.Tags,
		Kind: r.Kind}
	if r.Kind == "pool" {
		out.PoolID, out.Pool, out.Agents, out.OnlineAgents = &r.PoolID, &r.Pool, &r.Agents, &r.OnlineAgents
	}
	return out
}

// resourceAudit is the audit data naming resource r of environment e: its agent, or its pool.
func resourceAudit(e store.Environment, r store.Resource) map[string]any {
	data := map[string]any{"project": e.Project, "environment": e.Name, "name": r.Name}
	if r.Kind == "pool" {
		data["poolId"] = r.PoolID
	} else {
		data["agentId"] = r.AgentID
	}
	return data
}

// poolAgentJSON is an agent of a pool resource with its own tags in that environment.
type poolAgentJSON struct {
	AgentID int64    `json:"agentId"`
	Name    string   `json:"name"`
	State   string   `json:"state"`
	Enabled bool     `json:"enabled"`
	Tags    []string `json:"tags"`
}

func toPoolAgent(a store.PoolAgent) poolAgentJSON {
	return poolAgentJSON{AgentID: a.AgentID, Name: a.Name, State: a.State, Enabled: a.Enabled, Tags: nonNilStrings(a.Tags)}
}

// environments lists the environments the caller can see, of ?project= when given, each with its
// latest deployment (plan R18, R87).
func (s *Server) environments(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	project := c.r.URL.Query().Get("project")
	if err := c.project(&project); err != nil {
		return err
	}
	es, err := store.ListEnvironments(c.ctx(), s.pool, c.p.Visibility(rbac.EnvironmentsView), project, after, limit)
	if err != nil {
		return err
	}
	ids := make([]int64, len(es))
	for i, e := range es {
		ids[i] = e.ID
	}
	ds, err := store.Deployments(c.ctx(), s.pool, ids, c.p.Visibility(rbac.RunsView), 0, 1)
	if err != nil {
		return err
	}
	last := map[int64]store.Deployment{}
	for _, d := range ds {
		last[d.Environment] = d
	}
	items := make([]environmentJSON, len(es))
	for i, e := range es {
		items[i] = toEnvironment(e)
		if d, ok := last[e.ID]; ok {
			items[i].LastDeployment = toDeployment(d)
		}
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(e environmentJSON) int64 { return e.ID }))
	return nil
}

// environmentDeployments lists the deployments to an environment of the runs the caller may see,
// newest first (plan R89).
func (s *Server) environmentDeployments(c *call) error {
	e, err := s.pathEnvironment(c, rbac.EnvironmentsView)
	if err != nil {
		return err
	}
	limit, before, err := page(c)
	if err != nil {
		return err
	}
	ds, err := store.Deployments(c.ctx(), s.pool, []int64{e.ID}, c.p.Visibility(rbac.RunsView), before, limit)
	if err != nil {
		return err
	}
	items := make([]*deploymentJSON, len(ds))
	for i, d := range ds {
		items[i] = toDeployment(d)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(d *deploymentJSON) int64 { return d.ID }))
	return nil
}

func (s *Server) createEnvironment(c *call) error {
	// production is the only new field a client may send. A position is not accepted: the server
	// appends the environment to the project's delivery path, since at creation there is nothing to
	// place it against, and decode rejects an unknown field, so a client that sends one gets 400.
	var b struct {
		Project, Name string
		Production    bool
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if !nameRule.MatchString(b.Name) {
		return badName("name")
	}
	if err := c.project(&b.Project); err != nil {
		return err
	}
	// The caller will own what they create (plan R18).
	if err := access(c, rbac.EnvironmentsCreate, b.Project, true, "project"); err != nil {
		return err
	}
	var e store.Environment
	err := s.tx(c, func(tx pgx.Tx) (err error) {
		e, err = store.CreateEnvironmentBy(c.ctx(), tx, b.Project, b.Name, &c.p.User.ID, b.Production)
		switch {
		case errors.Is(err, store.ErrNotFound):
			return notFound("project")
		case errors.Is(err, store.ErrConflict):
			return conflictErr("environment %q exists in project %q; names ignore case", b.Name, b.Project)
		case err != nil:
			return err
		}
		return c.audit(tx, "environment.create", "environment", itoa(e.ID), map[string]any{"project": e.Project, "name": e.Name,
			"position": e.Position, "production": e.Production})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, toEnvironment(e))
	return nil
}

// updateEnvironment sets an environment's production flag and its keep_releases (ADR 0061), each
// optional; the body must carry at least one. production, not the environment's name, is what the
// dashboard counts production deploys by, and migration 0039 could only guess it from the name: a
// project whose production environment answers to none of the four names it knows came out of the
// upgrade with the flag nowhere, and before this route only SQL could say so. keepReleases is a
// raw message so an absent key (leave it alone) is told apart from null (inherit) and a number.
// The name stays as created, and the position moves through the order route, which takes the whole
// path at once.
func (s *Server) updateEnvironment(c *call) error {
	var b struct {
		Production   *bool            `json:"production"`
		KeepReleases *json.RawMessage `json:"keepReleases"`
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	var keep *int
	keepSet := b.KeepReleases != nil
	if keepSet && strings.TrimSpace(string(*b.KeepReleases)) != "null" {
		var n int
		if err := json.Unmarshal(*b.KeepReleases, &n); err != nil {
			return badRequest("keepReleases must be a whole number or null")
		}
		if n < 0 || n > maxKeepReleases {
			return badRequest("keepReleases must be an integer from 0 to %d, or null to inherit", maxKeepReleases)
		}
		keep = &n
	}
	if b.Production == nil && !keepSet {
		return badRequest("send production or keepReleases")
	}
	e, err := s.pathEnvironment(c, rbac.EnvironmentsEdit)
	if err != nil {
		return err
	}
	var out store.Environment
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if b.Production != nil {
			if _, err = store.SetEnvironmentProduction(c.ctx(), tx, e.ID, *b.Production); err != nil {
				return err
			}
		}
		if keepSet {
			if err = store.SetEnvironmentKeepReleases(c.ctx(), tx, e.ID, keep); err != nil {
				return err
			}
		}
		if out, err = store.EnvironmentByID(c.ctx(), tx, e.ID); err != nil {
			return err
		}
		return c.audit(tx, "environment.update", "environment", itoa(out.ID), map[string]any{"project": out.Project,
			"name": out.Name, "production": out.Production, "keepReleases": out.KeepReleases})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("environment")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toEnvironment(out))
	return nil
}

// setEnvironmentOrder renumbers a project's delivery path from the posted ids, from 1 in the order
// they are listed. The whole path travels in one request and one UPDATE applies it, so no reader
// ever sees half a reorder.
//
// The list must name each of the project's environments exactly once. A partial list is refused
// rather than renumbered, because the environments it leaves out would keep positions that mean
// nothing next to the new ones; a duplicate id and an id of another project are refused for the
// same reason, and an empty list has nothing to say. All four are 400: the ids are the caller's
// own project's, so naming what is wrong with them tells them nothing they could not list.
func (s *Server) setEnvironmentOrder(c *call) error {
	var b struct{ IDs []int64 }
	if err := decode(c, &b); err != nil {
		return err
	}
	project := c.r.PathValue("p")
	// The whole path moves at once, so there is no one item to own: a caller who holds
	// environments.edit only at Own is refused rather than reordering a path they half own.
	if err := access(c, rbac.EnvironmentsEdit, project, false, "project"); err != nil {
		return err
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		// Read inside the transaction the UPDATE runs in, so the list is checked against the rows
		// it will renumber.
		ids, err := store.EnvironmentIDs(c.ctx(), tx, project)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return badRequest("project %q has no environment to order", project)
		}
		// ids comes back in id order, so a sorted copy of the body equals it only when the body
		// names every environment once.
		if !slices.Equal(ids, slices.Sorted(slices.Values(b.IDs))) {
			return badRequest("ids must name each of the %d environments of project %q exactly once", len(ids), project)
		}
		if err := store.SetEnvironmentOrder(c.ctx(), tx, project, b.IDs); err != nil {
			return err
		}
		// The row's target is the project, by its id as project.create records it, so the audit
		// log's target filter finds both.
		id, err := store.ProjectID(c.ctx(), tx, project)
		if err != nil {
			return err
		}
		return c.audit(tx, "environment.reorder", "project", itoa(id), map[string]any{"project": project, "ids": b.IDs})
	})
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// pathEnvironment loads the {id} environment and checks perm in its project.
func (s *Server) pathEnvironment(c *call, perm rbac.Permission) (store.Environment, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.Environment{}, notFound("environment")
	}
	e, err := store.EnvironmentByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return e, notFound("environment")
	}
	if err != nil {
		return e, err
	}
	return e, access(c, perm, e.Project, store.Owns(e.CreatedBy, c.p.User.ID), "environment")
}

func (s *Server) resources(c *call) error {
	e, err := s.pathEnvironment(c, rbac.EnvironmentsView)
	if err != nil {
		return err
	}
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	rs, err := store.ListResources(c.ctx(), s.pool, e.ID, after, limit)
	if err != nil {
		return err
	}
	items := make([]resourceJSON, len(rs))
	for i, r := range rs {
		items[i] = toResource(r)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(r resourceJSON) int64 { return r.ID }))
	return nil
}

// updateResource replaces a resource's tags.
func (s *Server) updateResource(c *call) error {
	var b struct{ Tags *[]string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Tags == nil {
		return badRequest("send tags")
	}
	e, err := s.pathEnvironment(c, rbac.EnvironmentsResourcesEdit)
	if err != nil {
		return err
	}
	id, err := pathID(c, "resourceId")
	if err != nil {
		return notFound("resource")
	}
	var r store.Resource
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if r, err = store.SetResourceTags(c.ctx(), tx, e.ID, id, cleanTags(*b.Tags)); err != nil {
			return err
		}
		data := resourceAudit(e, r)
		data["tags"] = r.Tags
		return c.audit(tx, "environment.resource.update", "environment_resource", itoa(r.ID), data)
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("resource")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toResource(r))
	return nil
}

// deleteResource removes a resource from its environment; the agent stays in its pool.
func (s *Server) deleteResource(c *call) error {
	e, err := s.pathEnvironment(c, rbac.EnvironmentsResourcesEdit)
	if err != nil {
		return err
	}
	id, err := pathID(c, "resourceId")
	if err != nil {
		return notFound("resource")
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		r, err := store.DeleteResource(c.ctx(), tx, e.ID, id)
		if err != nil {
			return err
		}
		return c.audit(tx, "environment.resource.remove", "environment_resource", itoa(r.ID), resourceAudit(e, r))
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("resource")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// addPoolResource adds a pool to an environment as a resource (ADR 0067). Besides
// environments.resources.edit on the project it needs pools.create, because the pool is
// organization-wide: adding it bars its agents from other environments' fork runs in every project.
func (s *Server) addPoolResource(c *call) error {
	var b struct {
		PoolID int64
		Tags   []string
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.PoolID == 0 {
		return badRequest("send poolId")
	}
	e, err := s.pathEnvironment(c, rbac.EnvironmentsResourcesEdit)
	if err != nil {
		return err
	}
	if !c.p.Can(rbac.PoolsCreate, "") {
		return missing(rbac.PoolsCreate)
	}
	var r store.Resource
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if r, err = store.AddPoolResource(c.ctx(), tx, e.ID, b.PoolID, cleanTags(b.Tags)); err != nil {
			return err
		}
		data := resourceAudit(e, r)
		data["pool"], data["tags"] = r.Pool, r.Tags
		return c.audit(tx, "environment.resource.add", "environment_resource", itoa(r.ID), data)
	})
	var refusal *store.Refusal
	switch {
	case errors.As(err, &refusal):
		return refusalError(refusal)
	case errors.Is(err, store.ErrNotFound):
		return notFound("pool")
	case err != nil:
		return err
	}
	writeJSON(c.w, http.StatusCreated, toResource(r))
	return nil
}

// poolResourceAgents lists the agents of a pool resource with their own tags there.
func (s *Server) poolResourceAgents(c *call) error {
	e, err := s.pathEnvironment(c, rbac.EnvironmentsView)
	if err != nil {
		return err
	}
	id, err := pathID(c, "resourceId")
	if err != nil {
		return notFound("pool resource")
	}
	as, err := store.PoolResourceAgents(c.ctx(), s.pool, e.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		return notFound("pool resource")
	}
	if err != nil {
		return err
	}
	items := make([]poolAgentJSON, len(as))
	for i, a := range as {
		items[i] = toPoolAgent(a)
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}

// setPoolAgentTags replaces one agent's own tags in a pool resource.
func (s *Server) setPoolAgentTags(c *call) error {
	var b struct{ Tags *[]string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Tags == nil {
		return badRequest("send tags")
	}
	e, err := s.pathEnvironment(c, rbac.EnvironmentsResourcesEdit)
	if err != nil {
		return err
	}
	id, err := pathID(c, "resourceId")
	if err != nil {
		return notFound("pool agent")
	}
	agent, err := pathID(c, "agentId")
	if err != nil {
		return notFound("pool agent")
	}
	var out poolAgentJSON
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.SetPoolAgentTags(c.ctx(), tx, e.ID, id, agent, cleanTags(*b.Tags)); err != nil {
			return err
		}
		// Re-read for the agent's name and state: the store call answers only whether it matched.
		as, err := store.PoolResourceAgents(c.ctx(), tx, e.ID, id)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(as, func(a store.PoolAgent) bool { return a.AgentID == agent })
		if i < 0 {
			return store.ErrNotFound
		}
		out = toPoolAgent(as[i])
		return c.audit(tx, "environment.resource.agent.update", "environment_resource", itoa(id), map[string]any{
			"project": e.Project, "environment": e.Name, "agentId": agent, "agent": out.Name, "tags": out.Tags})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("pool agent")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// deleteEnvironment removes an environment. A plain delete is refused while resources are attached;
// a force delete (confirm = the environment name) detaches them, keeping their agents, and removes
// the environment's checks. Neither may remove an environment with a live deployment -- a queued or
// running deployment job, a held lock, or a stage waiting on it -- or with approval history, which
// its past deployments keep; deployment history itself survives, kept by environment name as text.
func (s *Server) deleteEnvironment(c *call) error {
	e, err := s.pathEnvironment(c, rbac.EnvironmentsDelete)
	if err != nil {
		return err
	}
	force := c.r.URL.Query().Get("force") == "true"
	var b struct{ Confirm string }
	if force {
		if err := decode(c, &b); err != nil {
			return err
		}
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		env, err := store.LockEnvironment(c.ctx(), tx, e.ID)
		if err != nil {
			return err
		}
		if force && b.Confirm != env.Name {
			return refused(http.StatusBadRequest, "confirm_mismatch", "confirm must be the environment name %q exactly", env.Name)
		}
		// shortcut: the row lock does not stop a deployment job that begins by this name between the
		// use count and the delete; the environments screen is not a hot path, so the window is left
		// unguarded rather than locking the project's runs.
		u, err := store.EnvironmentUseOf(c.ctx(), tx, env.ID, env.Name)
		if err != nil {
			return err
		}
		switch {
		case u.ActiveDeployments > 0:
			return refused(http.StatusConflict, "active_deployment",
				"environment %q has %d queued or running deployments; cancel them or wait until they finish, then delete it", env.Name, u.ActiveDeployments)
		case u.Locked || u.WaitingStages > 0:
			return refused(http.StatusConflict, "environment_locked",
				"environment %q has a deployment holding its lock or waiting on it; wait until it finishes, then delete it", env.Name)
		case u.Approvals > 0:
			return refused(http.StatusConflict, "approval_history",
				"environment %q has approval history from past deployments, so it cannot be deleted", env.Name)
		case !force && u.Resources > 0:
			return refused(http.StatusConflict, "environment_in_use",
				"environment %q has %d resources; delete it with force to detach them", env.Name, u.Resources)
		}
		if err := store.DeleteEnvironment(c.ctx(), tx, env.ID); err != nil {
			return err
		}
		return c.audit(tx, "environment.delete", "environment", itoa(env.ID), map[string]any{
			"project": env.Project, "name": env.Name, "force": force, "resources": u.Resources, "checks": u.Checks})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("environment")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// checks returns an environment's checks in order (R1).
func (s *Server) checks(c *call) error {
	e, err := s.pathEnvironment(c, rbac.EnvironmentsView)
	if err != nil {
		return err
	}
	cs, err := store.ChecksOfEnvironment(c.ctx(), s.pool, e.ID)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, cs)
	return nil
}

// replaceChecks replaces an environment's checks with the posted list, whose order becomes theirs
// (R1, R2, R4). A list that breaks a rule, or names an approver user who does not exist, leaves the
// stored list as it was.
func (s *Server) replaceChecks(c *call) error {
	var b []checks.Check
	if err := decode(c, &b); err != nil {
		return err
	}
	e, err := s.pathEnvironment(c, rbac.EnvironmentsChecksEdit)
	if err != nil {
		return err
	}
	list, err := checks.Validate(b, s.rbac.Matrix().Known)
	if err != nil {
		return unprocessable(nil, "%v", err)
	}
	kinds, configs := make([]string, len(list)), make([]string, len(list))
	for i, ch := range list {
		kinds[i], configs[i] = ch.Kind, string(ch.Config)
	}
	var stored []store.Check
	err = s.tx(c, func(tx pgx.Tx) error {
		for i, ch := range list {
			if ch.Kind != checks.ApprovalKind {
				continue
			}
			a, _ := checks.DecodeApproval(ch.Config)
			for _, name := range a.ApproverUsers {
				_, err := store.UserByName(c.ctx(), tx, name)
				if errors.Is(err, store.ErrNotFound) {
					return unprocessable(nil, "check %d (approval): approverUsers: no user %q", i, name)
				}
				if err != nil {
					return err
				}
			}
		}
		old, cs, err := store.ReplaceChecks(c.ctx(), tx, e.ID, kinds, configs)
		if err != nil {
			return err
		}
		stored = cs
		return c.audit(tx, "environment.checks.update", "environment", itoa(e.ID), map[string]any{
			"project": e.Project, "environment": e.Name, "old": old, "new": cs})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("environment")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, stored)
	return nil
}

// environmentRoutes declares the environment page routes (plan R87-R92); table appends them (plan
// KTD3).
func (s *Server) environmentRoutes() []route {
	return []route{{Route: rbac.Route{Method: "GET", Pattern: "/api/environments/{id}/deployments", Perm: rbac.EnvironmentsView,
		Judged: rbac.Project}, h: s.environmentDeployments},
		{Route: rbac.Route{Method: "GET", Pattern: "/api/environments/{id}/current", Perm: rbac.EnvironmentsView,
			Judged: rbac.Project}, h: s.environmentCurrent},
		{Route: rbac.Route{Method: "GET", Pattern: "/api/environments/{id}/resources/{resourceId}/deployments", Perm: rbac.EnvironmentsView,
			Judged: rbac.Project}, h: s.resourceDeployments}}
}
