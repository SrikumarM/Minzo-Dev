// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// Delete approval (ADR 0069). A DELETE route declared critical does not delete at once: it keeps the
// call as a request, and the last approval makes the same call again, as the person who asked.

// critical marks rt, a DELETE route by {id}, as the delete of a kind of object that can need approval.
// Its handler must delete inside s.tx and audit the object's "name" and, when it has one, "project".
func critical(kind string, rt route) route { rt.critical = kind; return rt }

// deleteRequestRoutes declares the delete requests and their settings; table appends it.
func (s *Server) deleteRequestRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, judged rbac.Judged, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: judged}, h: h}
	}
	return []route{
		r("GET", "/api/delete-requests", rbac.DeletionsView, rbac.Project, s.deleteRequests),
		r("POST", "/api/delete-requests/{id}/approve", rbac.DeletionsApprove, rbac.Project, s.approveDelete),
		r("POST", "/api/delete-requests/{id}/reject", rbac.DeletionsApprove, rbac.Project, s.rejectDelete),
		r("POST", "/api/delete-requests/{id}/cancel", rbac.DeletionsView, rbac.Project, s.cancelDelete),
		r("GET", "/api/delete-requests/settings", rbac.DeletionsView, rbac.Project, s.deleteApproval),
		r("PUT", "/api/delete-requests/settings", rbac.DeletionsManage, rbac.Global, s.setDeleteApproval),
	}
}

type deleteRequestJSON struct {
	ID                  int64          `json:"id"`
	Kind                string         `json:"kind"`
	Name                string         `json:"name"`
	Project             string         `json:"project,omitempty"`
	Details             map[string]any `json:"details"` // what the delete removes, as counted when it was asked for
	Status              string         `json:"status"`
	RequestedBy         string         `json:"requestedBy"`
	RequestedAt         string         `json:"requestedAt"`
	ExpiresAt           string         `json:"expiresAt"`
	ClosedAt            string         `json:"closedAt,omitempty"`
	MinApprovals        int            `json:"minApprovals"`
	Approvals           int            `json:"approvals"`
	Decisions           []decisionJSON `json:"decisions"`
	CanApprove          bool           `json:"canApprove"`
	CannotApproveReason string         `json:"cannotApproveReason,omitempty"` // omitted when CanApprove
	CanCancel           bool           `json:"canCancel"`
}

func toDeleteRequest(p *rbac.Principal, d store.DeleteRequest) deleteRequestJSON {
	why, _ := deleteEligibility(p, d)
	out := deleteRequestJSON{ID: d.ID, Kind: d.Kind, Name: d.Name, Project: d.Project, Details: d.Details, Status: d.Status,
		RequestedBy: d.Requester, RequestedAt: ts(d.CreatedAt), ExpiresAt: ts(d.ExpiresAt), MinApprovals: d.MinApprovals,
		Approvals: d.Approvals(), Decisions: []decisionJSON{}, CanApprove: why == "", CannotApproveReason: why,
		CanCancel: d.Status == "pending" && d.RequesterID == p.User.ID}
	if d.ClosedAt != nil {
		out.ClosedAt = ts(*d.ClosedAt)
	}
	for _, x := range d.Decisions {
		out.Decisions = append(out.Decisions, decisionJSON{User: x.User, Decision: x.Decision, Comment: x.Comment, At: ts(x.At)})
	}
	return out
}

// deleteEligibility returns "" when p may decide d now, else the reason with the error the approve
// call answers. The person who asked never decides, whatever their role.
func deleteEligibility(p *rbac.Principal, d store.DeleteRequest) (string, error) {
	switch {
	case d.Status != "pending":
		return "not_pending", conflictErr("delete request %d is %s", d.ID, d.Status)
	case d.RequesterID == p.User.ID:
		return "requester", conflictErr("you asked for this delete, so another person must decide it")
	case !p.Can(rbac.DeletionsApprove, d.Project):
		return "no_permission", missing(rbac.DeletionsApprove)
	case d.DecidedBy(p.User.ID):
		return "already_decided", conflictErr("you already decided delete request %d", d.ID)
	}
	return "", nil
}

func (s *Server) deleteRequests(c *call) error {
	status := c.r.URL.Query().Get("status")
	if !slices.Contains([]string{"", "pending", "closed"}, status) {
		return badRequest("status must be pending or closed")
	}
	limit, cursor, err := page(c)
	if err != nil {
		return err
	}
	ds, err := store.ListDeleteRequests(c.ctx(), s.pool, c.p.Visibility(rbac.DeletionsView), status, cursor, limit)
	if err != nil {
		return err
	}
	items := make([]deleteRequestJSON, len(ds))
	for i, d := range ds {
		items[i] = toDeleteRequest(c.p, d)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(d deleteRequestJSON) int64 { return d.ID }))
	return nil
}

func (s *Server) approveDelete(c *call) error { return s.closeDelete(c, "approve") }
func (s *Server) rejectDelete(c *call) error  { return s.closeDelete(c, "reject") }
func (s *Server) cancelDelete(c *call) error  { return s.closeDelete(c, "cancel") }

// closeDelete approves, rejects or cancels a request. The approval that completes it deletes the
// object in the same transaction, so a delete that cannot run now, such as one of a project with
// unfinished runs, leaves the request waiting and tells the approver why.
func (s *Server) closeDelete(c *call, action string) error {
	var b struct{ Comment string }
	if action != "cancel" {
		if err := decode(c, &b); err != nil {
			return err
		}
	}
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("delete request")
	}
	var d store.DeleteRequest
	err = s.tx(c, func(tx pgx.Tx) error {
		if d, err = store.LockDeleteRequest(c.ctx(), tx, id); err != nil {
			return err
		}
		mine := d.RequesterID == c.p.User.ID
		if !mine && c.p.Scope(rbac.DeletionsView, d.Project) != rbac.All && !c.p.Can(rbac.DeletionsApprove, d.Project) {
			return store.ErrNotFound
		}
		status := ""
		switch action {
		case "cancel":
			if d.Status != "pending" {
				return conflictErr("delete request %d is %s", id, d.Status)
			}
			if !mine {
				return forbidden("requester", "only %s can cancel this request; reject it instead", d.Requester)
			}
			status = "canceled"
		default:
			if _, err := deleteEligibility(c.p, d); err != nil {
				return err
			}
			if action == "reject" {
				if strings.TrimSpace(b.Comment) == "" {
					return badRequest("send a comment that says why you reject delete request %d", id)
				}
				status = "rejected"
			}
			if err := store.DecideDeleteRequest(c.ctx(), tx, id, c.p.User.ID, action, b.Comment); err != nil {
				return err
			}
			if action == "approve" && d.Approvals()+1 >= d.MinApprovals {
				if err := s.deleteApproved(c.ctx(), tx, d); err != nil {
					return err
				}
				status = "deleted"
			}
		}
		if status != "" {
			if err := store.CloseDeleteRequest(c.ctx(), tx, id, status); err != nil {
				return err
			}
		}
		if err := c.audit(tx, "deletion."+action, "deleterequest", itoa(id), map[string]any{"kind": d.Kind, "name": d.Name,
			"project": d.Project, "requestedBy": d.Requester, "comment": b.Comment}); err != nil {
			return err
		}
		d, err = store.DeleteRequestByID(c.ctx(), tx, id)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("delete request")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toDeleteRequest(c.p, d))
	return nil
}

// deleteApproved makes the DELETE call of d inside tx, as the person who asked for it: they must
// still be allowed to delete the object, and every check the call makes is made again now.
func (s *Server) deleteApproved(ctx context.Context, tx pgx.Tx, d store.DeleteRequest) error {
	cannot := func(code, format string, args ...any) error {
		return refused(http.StatusConflict, code, "the delete cannot run: "+format, args...)
	}
	u, err := store.UserByID(ctx, tx, d.RequesterID)
	if errors.Is(err, store.ErrNotFound) || err == nil && u.Disabled {
		return cannot("requester_gone", "the account of %s is disabled or deleted; reject the request", d.Requester)
	}
	if err != nil {
		return err
	}
	p, err := s.rbac.Principal(ctx, u)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(s.routes, func(rt route) bool { return rt.critical == d.Kind })
	if i < 0 {
		return cannot("conflict", "this server has no delete for %s", d.Kind)
	}
	rt := s.routes[i]
	r := deleteCall(ctx, d.TargetID, d.Project, d.Force, []byte(d.Body))
	if !rbac.Require(p, rt.Route, r) {
		return cannot("requester_permission", "%s no longer holds %s; reject the request", d.Requester, rt.Perm)
	}
	err = rt.h(&call{s: s, w: discard{}, r: r, rt: rt, caller: auth.Caller{User: u}, p: p, txn: tx, request: d.ID})
	var e *apiError
	if errors.As(err, &e) {
		return cannot(e.code, "%s", e.msg)
	}
	return err
}

// deleteCall builds the request a critical DELETE handler reads.
func deleteCall(ctx context.Context, id int64, project string, force bool, body []byte) *http.Request {
	r, _ := http.NewRequestWithContext(ctx, http.MethodDelete, "/?force="+strconv.FormatBool(force), bytes.NewReader(body))
	r.SetPathValue("id", itoa(id))
	r.SetPathValue("p", project)
	return r
}

// discard is the answer of a delete nobody waits for: its status is the handler's nil error.
type discard struct{}

func (discard) Header() http.Header         { return http.Header{} }
func (discard) Write(b []byte) (int, error) { return len(b), nil }
func (discard) WriteHeader(int)             {}

// trial is a delete made only to learn whether it would succeed, and of what. The handler's own audit
// call fills data, and its transaction is rolled back.
type trial struct{ data map[string]any }

var errTrial = errors.New("trial delete")

// holdDelete runs a critical DELETE route: the delete itself when nobody has to approve it, else it
// keeps it as a request and answers 202. It first tries the delete and rolls it back, so a request is
// refused for the same reasons as the delete, and is of exactly what the delete removes.
// shortcut: the trial costs as much as the delete, and locks the same rows while it runs; count
// instead of deleting once a force delete of a project takes more than a few seconds (TD-302).
func (s *Server) holdDelete(c *call) error {
	needed, kinds, err := store.DeleteApproval(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	if needed == 0 || !slices.Contains(kinds, c.rt.critical) {
		return c.rt.h(c)
	}
	// Nobody else can approve, as on a server with one administrator: the delete runs at once.
	if n, err := store.OtherDeleteApprovers(c.ctx(), s.pool, c.p.User.ID, "", true); err != nil {
		return err
	} else if n == 0 {
		return c.rt.h(c)
	}
	id, err := pathID(c, "id")
	if err != nil {
		return c.rt.h(c)
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.w, c.r.Body, maxBody))
	if err != nil {
		return badRequest("invalid body: %v", err)
	}
	force := c.r.URL.Query().Get("force") == "true"
	again := func() *call {
		x := *c
		x.r = deleteCall(c.ctx(), id, c.r.PathValue("p"), force, body)
		return &x
	}
	t := &trial{}
	err = s.tx(c, func(tx pgx.Tx) error {
		x := again()
		x.w, x.txn, x.trial = discard{}, tx, t
		if err := c.rt.h(x); err != nil {
			return err
		}
		return errTrial
	})
	if !errors.Is(err, errTrial) {
		return err
	}
	name, _ := t.data["name"].(string)
	project, _ := t.data["project"].(string)
	others, err := store.OtherDeleteApprovers(c.ctx(), s.pool, c.p.User.ID, project, false)
	if err != nil {
		return err
	}
	if others == 0 {
		return c.rt.h(again())
	}
	var d store.DeleteRequest
	err = s.tx(c, func(tx pgx.Tx) error {
		rid, err := store.CreateDeleteRequest(c.ctx(), tx, store.DeleteRequest{Kind: c.rt.critical, TargetID: id, Name: name,
			Project: project, Force: force, Body: string(body), Details: t.data, MinApprovals: min(needed, others), RequesterID: c.p.User.ID})
		if errors.Is(err, store.ErrConflict) {
			return refused(http.StatusConflict, "delete_requested", "the delete of %q already waits for approval", name)
		}
		if err != nil {
			return err
		}
		if err := c.audit(tx, "deletion.request", "deleterequest", itoa(rid), map[string]any{"kind": c.rt.critical, "name": name,
			"project": project, "approvals": min(needed, others)}); err != nil {
			return err
		}
		d, err = store.DeleteRequestByID(c.ctx(), tx, rid)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusAccepted, map[string]any{"deleteRequest": toDeleteRequest(c.p, d)})
	return nil
}

type deleteApprovalJSON struct {
	Approvals *int     `json:"approvals"` // 0: off
	Kinds     []string `json:"kinds"`
	// Available and OtherApprovers are read-only: the kinds that can need approval, and how many other
	// people can approve a delete for the caller.
	Available      []string `json:"available,omitempty"`
	OtherApprovers int      `json:"otherApprovers"`
}

// deleteKinds lists the kinds of the critical routes, in table order.
func (s *Server) deleteKinds() (kinds []string) {
	for _, rt := range s.routes {
		if rt.critical != "" {
			kinds = append(kinds, rt.critical)
		}
	}
	return kinds
}

func (s *Server) deleteApproval(c *call) error {
	n, kinds, err := store.DeleteApproval(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	// With ?project= the count is for an object of that project, where a project role can decide.
	others, err := store.OtherDeleteApprovers(c.ctx(), s.pool, c.p.User.ID, c.r.URL.Query().Get("project"), false)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, deleteApprovalJSON{Approvals: &n, Kinds: kinds, Available: s.deleteKinds(), OtherApprovers: others})
	return nil
}

func (s *Server) setDeleteApproval(c *call) error {
	var in struct {
		Approvals *int
		Kinds     []string
	}
	if err := decode(c, &in); err != nil {
		return err
	}
	if in.Approvals == nil || *in.Approvals < 0 || *in.Approvals > 3 {
		return badRequest("approvals must be 0 (off) to 3")
	}
	available := s.deleteKinds()
	for _, k := range in.Kinds {
		if !slices.Contains(available, k) {
			return badRequest("kinds must be of %s", strings.Join(available, ", "))
		}
	}
	slices.Sort(in.Kinds)
	kinds := append([]string{}, slices.Compact(in.Kinds)...)
	err := s.tx(c, func(tx pgx.Tx) error {
		was, wasKinds, err := store.DeleteApproval(c.ctx(), tx)
		if err != nil {
			return err
		}
		if err := store.SetDeleteApproval(c.ctx(), tx, *in.Approvals, kinds, c.p.User.ID); err != nil {
			return err
		}
		return c.audit(tx, "deletion.settings_update", "org", "deletions", changed(map[string]any{"approvals": *in.Approvals, "kinds": kinds},
			map[string]any{"approvals": was, "kinds": append([]string{}, wasKinds...)}, map[string]any{"approvals": *in.Approvals, "kinds": kinds}))
	})
	if err != nil {
		return err
	}
	return s.deleteApproval(c)
}
