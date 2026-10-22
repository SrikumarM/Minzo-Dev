// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/batikair/pipelines/internal/server/checks"
	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/servertasks"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

type decisionJSON struct {
	User     string `json:"user"`
	Decision string `json:"decision"`
	Comment  string `json:"comment"`
	At       string `json:"at"`
}

type approvalJSON struct {
	ID           int64          `json:"id"`
	Kind         string         `json:"kind"`
	Project      string         `json:"project"`
	RunID        int64          `json:"runId"`
	BuildNumber  string         `json:"buildNumber"`
	Pipeline     string         `json:"pipeline"`
	Stage        string         `json:"stage"`
	Environment  string         `json:"environment,omitempty"`
	Job          string         `json:"job,omitempty"`
	Status       string         `json:"status"`
	IsRedeploy   bool           `json:"isRedeploy"`
	SourceBranch string         `json:"sourceBranch"`
	RequestedBy  *string        `json:"requestedBy"`
	RequestedAt  string         `json:"requestedAt"`
	ExpiresAt    string         `json:"expiresAt"`
	MinApprovals int            `json:"minApprovals"`
	Approvals    int            `json:"approvals"`
	Instructions string         `json:"instructions"`
	NotifyUsers  *string        `json:"notifyUsers,omitempty"`
	Decisions    []decisionJSON `json:"decisions,omitempty"`
}

// rules are what an approval's snapshot says about who may decide it.
type rules struct {
	roles          []string
	users          []string
	min            int
	allowRequester bool
	instructions   string
	notifyUsers    *string // manual only
}

// rulesOf reads the snapshot of a. A manual approval needs one decision.
func rulesOf(a store.Approval) (rules, error) {
	if a.Kind == "manual" {
		var m servertasks.ManualApproval
		err := json.Unmarshal(a.Config, &m)
		return rules{users: m.Approvers, min: 1, allowRequester: m.AllowApproversToApproveTheirOwnRuns,
			instructions: m.Instructions, notifyUsers: &m.NotifyUsers}, err
	}
	c, err := checks.DecodeApproval(a.Config)
	return rules{roles: c.ApproverRoles, users: c.ApproverUsers, min: c.MinApprovals, allowRequester: c.AllowRequester,
		instructions: c.Instructions}, err
}

func toApproval(a store.Approval, ds []store.Decision) (approvalJSON, error) {
	r, err := rulesOf(a)
	out := approvalJSON{ID: a.ID, Kind: a.Kind, Project: a.Project, RunID: a.RunID, BuildNumber: a.BuildNumber,
		Pipeline: a.Pipeline, Stage: a.Stage, Environment: a.Environment, Job: a.Job, Status: a.Status,
		IsRedeploy: a.Redeploy, SourceBranch: a.SourceBranch, RequestedAt: ts(a.CreatedAt), ExpiresAt: ts(a.ExpiresAt),
		MinApprovals: r.min, Approvals: a.Approvals, Instructions: r.instructions, NotifyUsers: r.notifyUsers}
	if a.RequestedBy != "" {
		out.RequestedBy = &a.RequestedBy
	}
	for _, d := range ds {
		out.Decisions = append(out.Decisions, decisionJSON{User: d.User, Decision: d.Decision, Comment: d.Comment, At: ts(d.At)})
	}
	return out, err
}

var approvalStatuses = []string{"pending", "approved", "rejected", "expired", "canceled"}

// approvals is the inbox (R20): the approvals of runs in the projects the caller can read, newest
// first, filtered by ?status=.
func (s *Server) approvals(c *call) error {
	status := c.r.URL.Query().Get("status")
	if status != "" && !slices.Contains(approvalStatuses, status) {
		return badRequest("status must be one of %s", strings.Join(approvalStatuses, ", "))
	}
	limit, before, err := page(c)
	if err != nil {
		return err
	}
	var only []string
	if !c.p.HasGlobalRole() {
		only = c.p.Projects()
	}
	as, err := store.ListApprovals(c.ctx(), s.pool, only, status, before, limit)
	if err != nil {
		return err
	}
	items := make([]approvalJSON, len(as))
	for i, a := range as {
		if items[i], err = toApproval(a, nil); err != nil {
			return err
		}
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(a approvalJSON) int64 { return a.ID }))
	return nil
}

func (s *Server) approve(c *call) error { return s.decide(c, "approve") }
func (s *Server) reject(c *call) error  { return s.decide(c, "reject") }

// decide records the caller's decision on an approval (R21 to R25, R28, R29, KTD8). Under the
// run's lock, then the approval's: a closed approval or a run asked to cancel is a 409 for every
// caller; then the rules of its kind; then one decision per user.
func (s *Server) decide(c *call, decision string) error {
	var b struct{ Comment string }
	if err := decode(c, &b); err != nil {
		return err
	}
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("approval")
	}
	a, err := store.ApprovalByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) || err == nil && !c.p.Can(rbac.Read, a.Project) {
		return notFound("approval")
	}
	if err != nil {
		return err
	}
	if decision == "reject" && strings.TrimSpace(b.Comment) == "" {
		return badRequest("send a comment that says why you reject approval %d", id)
	}
	var ds []store.Decision
	err = s.tx(c, func(tx pgx.Tx) error {
		run, err := store.LockRun(c.ctx(), tx, a.RunID)
		if err != nil {
			return err
		}
		if a, err = store.LockApproval(c.ctx(), tx, id); err != nil {
			return err
		}
		switch {
		case a.Status != "pending":
			return conflictErr("approval %d is %s", id, a.Status)
		case a.Due:
			return conflictErr("approval %d has expired", id)
		case run.CancelRequestedAt != nil:
			return conflictErr("run %d was asked to cancel, so approval %d can no longer be decided", run.ID, id)
		}
		r, err := rulesOf(a)
		if err != nil {
			return err
		}
		listed := slices.Contains(r.roles, c.p.RoleIn(a.Project)) ||
			slices.ContainsFunc(r.users, func(u string) bool { return strings.EqualFold(u, c.p.User.Username) })
		approver := c.p.Can(rbac.ReleasesApprove, a.Project)
		switch {
		case a.Kind == "environment" && !approver:
			return missing(rbac.ReleasesApprove)
		case !listed && (a.Kind == "environment" || !approver):
			return forbidden("approver", "you are not an approver of approval %d", id)
		case !r.allowRequester && run.RequestedByUserID != nil && *run.RequestedByUserID == c.p.User.ID:
			if a.Kind == "manual" {
				return conflictErr("self-approval is not allowed for this step")
			}
			return conflictErr("self-approval is not allowed for this environment")
		}
		err = store.DecideApproval(c.ctx(), tx, id, c.p.User.ID, decision, b.Comment, r.min)
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("you already decided approval %d", id)
		}
		if err != nil {
			return err
		}
		data := map[string]any{"runId": a.RunID, "project": a.Project, "pipeline": a.Pipeline, "stage": a.Stage,
			"decision": decision, "comment": b.Comment}
		if a.Kind == "manual" {
			data["job"] = a.Job
		} else {
			data["environment"] = a.Environment
		}
		if err := c.audit(tx, "approval."+decision, "approval", itoa(id), data); err != nil {
			return err
		}
		if a, err = store.ApprovalByID(c.ctx(), tx, id); err != nil {
			return err
		}
		ds, err = store.ApprovalDecisions(c.ctx(), tx, id)
		return err
	})
	if err != nil {
		return err
	}
	out, err := toApproval(a, ds)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}
