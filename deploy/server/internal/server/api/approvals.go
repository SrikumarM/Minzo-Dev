// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/checks"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/servertasks"
	"minzo.dev/minzo/internal/server/store"
)

type decisionJSON struct {
	User     string `json:"user"`
	Decision string `json:"decision"`
	Comment  string `json:"comment"`
	At       string `json:"at"`
}

type approvalJSON struct {
	ID                  int64          `json:"id"`
	Kind                string         `json:"kind"`
	Task                string         `json:"task,omitempty"` // a manual approval's step task: ManualApproval or ManualPause
	Project             string         `json:"project"`
	RunID               int64          `json:"runId"`
	BuildNumber         string         `json:"buildNumber"`
	Pipeline            string         `json:"pipeline"`
	Stage               string         `json:"stage"`
	StageAttempt        int            `json:"stageAttempt"` // the attempt of the stage the approval was asked for
	Environment         string         `json:"environment,omitempty"`
	SecureFile          string         `json:"secureFile,omitempty"`
	Job                 string         `json:"job,omitempty"`
	Status              string         `json:"status"`
	IsRedeploy          bool           `json:"isRedeploy"`
	SourceBranch        string         `json:"sourceBranch"`
	RequestedBy         *string        `json:"requestedBy"`
	RequestedAt         string         `json:"requestedAt"`
	ExpiresAt           string         `json:"expiresAt"`
	MinApprovals        int            `json:"minApprovals"`
	Approvals           int            `json:"approvals"`
	Instructions        string         `json:"instructions"`
	NotifyUsers         *string        `json:"notifyUsers,omitempty"`
	Decisions           []decisionJSON `json:"decisions,omitempty"`
	CanApprove          bool           `json:"canApprove"`
	CannotApproveReason string         `json:"cannotApproveReason,omitempty"` // omitted when CanApprove
}

// rules are what an approval's snapshot says about who may decide it.
type rules struct {
	roles          []string
	users          []string
	min            int
	allowRequester bool
	instructions   string
	notifyUsers    *string // manual only
	task           string  // manual only: ManualApproval or ManualPause
}

// rulesOf reads the snapshot of a. A manual approval needs one decision.
func rulesOf(a store.Approval) (rules, error) {
	if a.Kind == "manual" {
		var m servertasks.ManualApproval
		err := json.Unmarshal(a.Config, &m)
		return rules{users: m.Approvers, min: 1, allowRequester: m.AllowApproversToApproveTheirOwnRuns,
			instructions: m.Instructions, notifyUsers: &m.NotifyUsers, task: cmp.Or(m.Task, "ManualApproval")}, err
	}
	c, err := checks.DecodeApproval(a.Config)
	return rules{roles: c.ApproverRoles, users: c.ApproverUsers, min: c.MinApprovals, allowRequester: c.AllowRequester,
		instructions: c.Instructions}, err
}

// toApproval shapes a for p, who has decided it when decided says so.
func toApproval(p *rbac.Principal, a store.Approval, ds []store.Decision, decided bool) (approvalJSON, error) {
	r, err := rulesOf(a)
	why, _ := eligibility(p, a, r, decided)
	out := approvalJSON{ID: a.ID, Kind: a.Kind, Task: r.task, Project: a.Project, RunID: a.RunID, BuildNumber: a.BuildNumber,
		Pipeline: a.Pipeline, Stage: a.Stage, StageAttempt: a.StageAttempt, Environment: a.Environment, SecureFile: a.SecureFile, Job: a.Job, Status: a.Status,
		IsRedeploy: a.Redeploy, SourceBranch: a.SourceBranch, RequestedAt: ts(a.CreatedAt), ExpiresAt: ts(a.ExpiresAt),
		MinApprovals: r.min, Approvals: a.Approvals, Instructions: r.instructions, NotifyUsers: r.notifyUsers,
		CanApprove: why == "", CannotApproveReason: why}
	if a.RequestedBy != "" {
		out.RequestedBy = &a.RequestedBy
	}
	for _, d := range ds {
		out.Decisions = append(out.Decisions, decisionJSON{User: d.User, Decision: d.Decision, Comment: d.Comment, At: ts(d.At)})
	}
	return out, err
}

var approvalStatuses = []string{"pending", "approved", "rejected", "expired", "canceled"}

// approvals lists the approvals of runs in the projects the caller can read, newest first,
// filtered by ?status=; ?runId= lists one run's approvals with their decisions (plan R84), and
// ?decidable=true the pending approvals the caller can decide, oldest first (plan R85). At
// approvals.view Own only the approvals the caller owns are listed (plan R18).
func (s *Server) approvals(c *call) error {
	// shortcut: no server-side project approval filter and no GET /api/approvals/{id} (rest of A8), the browser filters on item fields; add them when one page no longer holds a project's pending approvals (TD-81)
	// shortcut: approvals Own filter and decidable=true run in Go after the SQL project filter, so a page can come back short, move it into SQL when pending approvals across visible projects pass about 500 (TD-92)
	q := c.r.URL.Query()
	f := store.ApprovalFilter{Visible: c.p.Visibility(rbac.ApprovalsView), Status: q.Get("status"), Oldest: q.Get("decidable") == "true"}
	if f.Status != "" && !slices.Contains(approvalStatuses, f.Status) {
		return badRequest("status must be one of %s", strings.Join(approvalStatuses, ", "))
	}
	if f.Oldest {
		f.Status = "pending"
	}
	if q.Has("runId") {
		run, err := strconv.ParseInt(q.Get("runId"), 10, 64)
		if err != nil {
			return notFound("run")
		}
		project, requestedBy, pipelineCreatedBy, err := store.RunOwners(c.ctx(), s.pool, run)
		if errors.Is(err, store.ErrNotFound) {
			return notFound("run")
		}
		if err != nil {
			return err
		}
		if err := access(c, rbac.RunsView, project, store.OwnsRun(requestedBy, pipelineCreatedBy, c.p.User.ID), "run"); err != nil {
			return err
		}
		f.RunID = run
	}
	limit, cursor, err := page(c)
	if err != nil {
		return err
	}
	as, err := store.ListApprovals(c.ctx(), s.pool, f, cursor, limit)
	if err != nil {
		return err
	}
	ids := make([]int64, len(as))
	for i, a := range as {
		ids[i] = a.ID
	}
	// A decision made after this read only turns a true into the approve call's 409.
	decided, err := store.DecidedBy(c.ctx(), s.pool, c.p.User.ID, ids)
	if err != nil {
		return err
	}
	items := []approvalJSON{}
	for _, a := range as {
		r, err := rulesOf(a)
		if err != nil {
			return err
		}
		if c.p.Scope(rbac.ApprovalsView, a.Project) == rbac.Own && !ownsApproval(c.p, a, r) {
			continue
		}
		var ds []store.Decision
		if f.RunID != 0 {
			if ds, err = store.ApprovalDecisions(c.ctx(), s.pool, a.ID); err != nil {
				return err
			}
		}
		item, err := toApproval(c.p, a, ds, decided[a.ID])
		if err != nil {
			return err
		}
		if f.Oldest && !item.CanApprove {
			continue
		}
		items = append(items, item)
	}
	// The cursor follows the rows read, so an approval left out here does not end the paging.
	l := paged(as, limit, func(a store.Approval) int64 { return a.ID })
	l.Items = items
	writeJSON(c.w, http.StatusOK, l)
	return nil
}

// listed reports whether r names p as an approver of a: by username, or by a role p holds globally or
// in a's project.
func listed(p *rbac.Principal, a store.Approval, r rules) bool {
	return slices.ContainsFunc(r.roles, func(role string) bool { return p.Holds(role, a.Project) }) ||
		slices.ContainsFunc(r.users, func(u string) bool { return strings.EqualFold(u, p.User.Username) })
}

// ownsApproval is plan R18's rule for approvals: p requested a's run or is listed as its approver.
func ownsApproval(p *rbac.Principal, a store.Approval, r rules) bool {
	return store.Owns(a.RequesterID, p.User.ID) || listed(p, a, r)
}

// eligibility returns "" when p may decide approval a now, else the reason with the error the
// approve call answers, in decide's order (KTD13). decided: p has decided a already.
func eligibility(p *rbac.Principal, a store.Approval, r rules, decided bool) (string, error) {
	switch {
	case a.Status != "pending":
		return "not_pending", conflictErr("approval %d is %s", a.ID, a.Status)
	case a.Due:
		return "not_pending", conflictErr("approval %d has expired", a.ID)
	case a.Canceling:
		return "not_pending", conflictErr("run %d was asked to cancel, so approval %d can no longer be decided", a.RunID, a.ID)
	}
	approver := p.Can(rbac.ApprovalsDecide, a.Project)
	switch {
	case (a.Kind != "manual" || r.task == "ManualPause") && !approver: // a pause lists nobody
		return "no_permission", missing(rbac.ApprovalsDecide)
	case !listed(p, a, r) && (a.Kind != "manual" || !approver):
		return "not_approver", forbidden("approver", "you are not an approver of approval %d", a.ID)
	case !r.allowRequester && store.Owns(a.RequesterID, p.User.ID):
		if a.Kind == "manual" {
			return "requester", conflictErr("self-approval is not allowed for this step")
		}
		return "requester", conflictErr("self-approval is not allowed for this environment")
	case decided:
		return "already_decided", conflictErr("you already decided approval %d", a.ID)
	}
	return "", nil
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
	if errors.Is(err, store.ErrNotFound) {
		return notFound("approval")
	}
	if err != nil {
		return err
	}
	r, err := rulesOf(a)
	if err != nil {
		return err
	}
	if err := access(c, rbac.ApprovalsView, a.Project, ownsApproval(c.p, a, r), "approval"); err != nil {
		return err
	}
	if decision == "reject" && strings.TrimSpace(b.Comment) == "" {
		return badRequest("send a comment that says why you reject approval %d", id)
	}
	var ds []store.Decision
	err = s.tx(c, func(tx pgx.Tx) error {
		if _, err := store.LockRun(c.ctx(), tx, a.RunID); err != nil {
			return err
		}
		if a, err = store.LockApproval(c.ctx(), tx, id); err != nil {
			return err
		}
		r, err := rulesOf(a)
		if err != nil {
			return err
		}
		if _, err := eligibility(c.p, a, r, false); err != nil {
			return err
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
		switch a.Kind {
		case "manual":
			data["job"] = a.Job
		case "secureFile":
			data["secureFile"] = a.SecureFile
		default:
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
	// The caller's decision is among ds, so the answer never says canApprove.
	out, err := toApproval(c.p, a, ds, true)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}
