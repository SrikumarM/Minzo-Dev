// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// Approval requests (ADR 0069, 0071). A route declared critical does not act at once when its kind
// needs approval: it keeps the call as a request, and the last approval makes the same call again, as
// the person who asked.

// The sealing purposes of a request's body and of the one-time secret its change answered.
const (
	requestBodyPurpose   = "approvalRequest.body"
	requestResultPurpose = "approvalRequest.result"
)

// critical marks rt as a change of kind, which can need approval. A route whose body decides what it
// changes has several kinds, and touches says which of them a call is. The handler must make every
// change inside s.tx, change nothing in another system, and audit what it does through c.audit: the
// approvers decide by those events.
func critical(kind string, rt route) route {
	rt.critical = append([]string{kind}, rt.critical...)
	return rt
}

// touches reports whether a call that wrote events is a change of kind.
func touches(kind string, events []store.RequestEvent) bool {
	return slices.ContainsFunc(events, func(e store.RequestEvent) bool {
		switch kind {
		case "user.roles":
			return e.Action == "role.assign" || e.Action == "role.revoke"
		case "user.signin":
			_, email := e.Data["email"]
			_, local := e.Data["localLogin"]
			_, sso := e.Data["ssoLogin"]
			return e.Action == "user.update" && (email || local || sso)
		}
		return true
	})
}

// approvalRequestRoutes declares the approval requests and their settings; table appends it. Everyone
// may follow, withdraw and read the secret of their own requests, so the handlers of those judge whose
// a request is. Everyone may read the settings, so a popup can say before the click that a change waits.
func (s *Server) approvalRequestRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, judged rbac.Judged, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: judged}, h: h}
	}
	secret := r("POST", "/api/approval-requests/{id}/secret", rbac.Authenticated, rbac.Global, s.requestSecret)
	secret.SessionOnly = true
	return []route{
		r("GET", "/api/approval-requests", rbac.Authenticated, rbac.Global, s.approvalRequests),
		r("POST", "/api/approval-requests/{id}/approve", rbac.RequestsApprove, rbac.Global, s.approveRequest),
		r("POST", "/api/approval-requests/{id}/reject", rbac.RequestsApprove, rbac.Global, s.rejectRequest),
		r("POST", "/api/approval-requests/{id}/cancel", rbac.Authenticated, rbac.Global, s.cancelRequest),
		secret,
		r("GET", "/api/approval-requests/settings", rbac.Authenticated, rbac.Global, s.approvalSettings),
		critical("approval.settings", r("PUT", "/api/approval-requests/settings", rbac.RequestsManage, rbac.Global, s.setApprovalSettings)),
	}
}

type approvalRequestJSON struct {
	ID                  int64                `json:"id"`
	Kind                string               `json:"kind"`
	Name                string               `json:"name"`
	Project             string               `json:"project,omitempty"`
	Events              []store.RequestEvent `json:"events"` // what the change does, as found when it was asked for
	Status              string               `json:"status"`
	RequestedBy         string               `json:"requestedBy"`
	RequestedAt         string               `json:"requestedAt"`
	ExpiresAt           string               `json:"expiresAt"`
	ClosedAt            string               `json:"closedAt,omitempty"`
	MinApprovals        int                  `json:"minApprovals"`
	Approvals           int                  `json:"approvals"`
	Decisions           []decisionJSON       `json:"decisions"`
	CanApprove          bool                 `json:"canApprove"`
	CannotApproveReason string               `json:"cannotApproveReason,omitempty"` // omitted when CanApprove
	CanCancel           bool                 `json:"canCancel"`
	HasSecret           bool                 `json:"hasSecret"` // the caller can read the one-time secret it made, once
}

func toApprovalRequest(p *rbac.Principal, d store.ApprovalRequest) approvalRequestJSON {
	why, _ := requestEligibility(p, d)
	mine := d.RequesterID == p.User.ID
	out := approvalRequestJSON{ID: d.ID, Kind: d.Kind, Name: d.Name, Project: d.Project, Events: d.Events, Status: d.Status,
		RequestedBy: d.Requester, RequestedAt: ts(d.CreatedAt), ExpiresAt: ts(d.ExpiresAt), MinApprovals: d.MinApprovals,
		Approvals: d.Approvals(), Decisions: []decisionJSON{}, CanApprove: why == "", CannotApproveReason: why,
		CanCancel: d.Status == "pending" && mine, HasSecret: d.HasResult && mine}
	if d.ClosedAt != nil {
		out.ClosedAt = ts(*d.ClosedAt)
	}
	for _, x := range d.Decisions {
		out.Decisions = append(out.Decisions, decisionJSON{User: x.User, Decision: x.Decision, Comment: x.Comment, At: ts(x.At)})
	}
	return out
}

// requestEligibility returns "" when p may decide d now, else the reason with the error the approve
// call answers. The person who asked never decides, whatever their role.
func requestEligibility(p *rbac.Principal, d store.ApprovalRequest) (string, error) {
	switch {
	case d.Status != "pending":
		return "not_pending", conflictErr("approval request %d is %s", d.ID, d.Status)
	case d.RequesterID == p.User.ID:
		return "requester", conflictErr("you asked for this change, so another person must decide it")
	case !p.Can(rbac.RequestsApprove, ""):
		return "no_permission", missing(rbac.RequestsApprove)
	case d.DecidedBy(p.User.ID):
		return "already_decided", conflictErr("you already decided approval request %d", d.ID)
	}
	return "", nil
}

func (s *Server) approvalRequests(c *call) error {
	status := c.r.URL.Query().Get("status")
	if !slices.Contains([]string{"", "pending", "closed"}, status) {
		return badRequest("status must be pending or closed")
	}
	limit, cursor, err := page(c)
	if err != nil {
		return err
	}
	ds, err := store.ListApprovalRequests(c.ctx(), s.pool, c.p.Scope(rbac.RequestsView, "").String(), c.p.User.ID, status, cursor, limit)
	if err != nil {
		return err
	}
	items := make([]approvalRequestJSON, len(ds))
	for i, d := range ds {
		items[i] = toApprovalRequest(c.p, d)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(d approvalRequestJSON) int64 { return d.ID }))
	return nil
}

func (s *Server) approveRequest(c *call) error { return s.closeRequest(c, "approve") }
func (s *Server) rejectRequest(c *call) error  { return s.closeRequest(c, "reject") }
func (s *Server) cancelRequest(c *call) error  { return s.closeRequest(c, "cancel") }

// closeRequest approves, rejects or cancels a request. The approval that completes it makes the
// change in the same transaction, so one that cannot run now, such as the delete of a project with
// unfinished runs, leaves the request waiting and tells the approver why.
func (s *Server) closeRequest(c *call, action string) error {
	var b struct{ Comment string }
	if action != "cancel" {
		if err := decode(c, &b); err != nil {
			return err
		}
	}
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("approval request")
	}
	if action == "approve" { // the last approval runs the change in this transaction
		release, err := trialSlot(c.ctx())
		if err != nil {
			return err
		}
		defer release()
	}
	var d store.ApprovalRequest
	err = s.tx(c, func(tx pgx.Tx) error {
		if d, err = store.LockApprovalRequest(c.ctx(), tx, id); err != nil {
			return err
		}
		mine := d.RequesterID == c.p.User.ID
		if !mine && c.p.Scope(rbac.RequestsView, "") != rbac.All && !c.p.Can(rbac.RequestsApprove, "") {
			return store.ErrNotFound
		}
		status, result := "", []byte(nil)
		switch action {
		case "cancel":
			if d.Status != "pending" {
				return conflictErr("approval request %d is %s", id, d.Status)
			}
			if !mine {
				return forbidden("requester", "only %s can cancel this request; reject it instead", d.Requester)
			}
			status = "canceled"
		default:
			if _, err := requestEligibility(c.p, d); err != nil {
				return err
			}
			if action == "reject" {
				if strings.TrimSpace(b.Comment) == "" {
					return badRequest("send a comment that says why you reject approval request %d", id)
				}
				status = "rejected"
			}
			if err := store.DecideApprovalRequest(c.ctx(), tx, id, c.p.User.ID, action, b.Comment); err != nil {
				return err
			}
			if action == "approve" && d.Approvals()+1 >= d.MinApprovals {
				if result, err = s.makeApproved(c.ctx(), tx, d); err != nil {
					return err
				}
				status = "done"
			}
		}
		if status != "" {
			if err := store.CloseApprovalRequest(c.ctx(), tx, id, status, result); err != nil {
				return err
			}
		}
		if err := c.audit(tx, "request."+action, "approvalrequest", itoa(id), map[string]any{"kind": d.Kind, "name": d.Name,
			"project": d.Project, "requestedBy": d.Requester, "comment": b.Comment}); err != nil {
			return err
		}
		d, err = store.ApprovalRequestByID(c.ctx(), tx, id)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("approval request")
	}
	if err != nil {
		return err
	}
	if d.Status == "done" {
		// The handler did both before the change was committed, when nobody else could see it.
		s.authPolicy.Store(nil)
		s.opts.Wake()
	}
	writeJSON(c.w, http.StatusOK, toApprovalRequest(c.p, d))
	return nil
}

// makeApproved makes the call of d inside tx, as the person who asked for it: they must still be
// allowed to make it, and every check the call makes is made again now. Anything but a delete must
// also do exactly what the approvers saw. It returns the sealed answer when that holds a secret.
func (s *Server) makeApproved(ctx context.Context, tx pgx.Tx, d store.ApprovalRequest) ([]byte, error) {
	cannot := func(code, format string, args ...any) error {
		return refused(http.StatusConflict, code, "the change cannot be made: "+format, args...)
	}
	u, err := store.UserByID(ctx, tx, d.RequesterID)
	if errors.Is(err, store.ErrNotFound) || err == nil && u.Disabled {
		return nil, cannot("requester_gone", "the account of %s is disabled or deleted; reject the request", d.Requester)
	}
	if err != nil {
		return nil, err
	}
	p, err := s.rbac.Principal(ctx, u)
	if err != nil {
		return nil, err
	}
	body, err := s.opts.Sealer.Open(requestBodyPurpose, d.Body)
	if err != nil {
		return nil, err
	}
	r, err := http.NewRequestWithContext(ctx, d.Method, d.Path, bytes.NewReader(body))
	if err == nil && d.ContentType != "" {
		r.Header.Set("Content-Type", d.ContentType)
	}
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(s.routes, func(rt route) bool {
		return rt.Method == d.Method && slices.Contains(rt.critical, d.Kind) && setPathValues(r, rt.Pattern)
	})
	if i < 0 {
		return nil, cannot("conflict", "this server no longer has the call %s %s", d.Method, r.URL.Path)
	}
	rt, w, events := s.routes[i], &answer{}, []store.RequestEvent{}
	c := &call{s: s, w: w, r: r, rt: rt, caller: auth.Caller{User: u, Via: auth.ViaSession}, p: p, txn: tx, request: d.ID, events: &events}
	if name := r.PathValue("p"); name != "" { // as gates does
		if err := c.project(&name); err != nil {
			return nil, err
		}
		r.SetPathValue("p", name)
	}
	if !rbac.Require(p, rt.Route, r) {
		return nil, cannot("requester_permission", "%s no longer holds %s; reject the request", d.Requester, rt.Perm)
	}
	err = rt.h(c)
	var e *apiError
	if errors.As(err, &e) {
		return nil, cannot(e.code, "%s", e.msg)
	}
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(d.Kind, ".delete") && !sameEvents(events, d.Events) {
		return nil, cannot("request_outdated", "it would no longer do what this request says, because something changed since %s asked; "+
			"reject it, and let them ask again", d.Requester)
	}
	var secret struct{ OneTimePassword, Token string }
	if json.Unmarshal(w.Bytes(), &secret) == nil && secret.OneTimePassword+secret.Token != "" {
		return s.opts.Sealer.Seal(requestResultPurpose, w.Bytes()), nil
	}
	return nil, nil
}

// sameEvents reports whether a and b say the same was done. An expiry is left out: one counted from
// now differs each time, and one that was typed is in the body, which is kept.
func sameEvents(a, b []store.RequestEvent) bool {
	keep := func(m map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range m {
			if k != "expiresAt" {
				out[k] = v
			}
		}
		return out
	}
	return slices.EqualFunc(a, b, func(x, y store.RequestEvent) bool {
		return x.Action == y.Action && reflect.DeepEqual(keep(x.Data), keep(y.Data))
	})
}

// setPathValues sets the {name} values of pattern on r, and reports whether r's path fits it.
func setPathValues(r *http.Request, pattern string) bool {
	want, got := strings.Split(pattern, "/"), strings.Split(r.URL.EscapedPath(), "/")
	if len(want) != len(got) {
		return false
	}
	for i, w := range want {
		v, err := url.PathUnescape(got[i])
		if err != nil {
			return false
		}
		if name, ok := strings.CutPrefix(w, "{"); ok {
			r.SetPathValue(strings.TrimSuffix(name, "}"), v)
		} else if v != w {
			return false
		}
	}
	return true
}

// answer keeps what a handler wrote when no client waits for it; its status is the nil error.
type answer struct{ bytes.Buffer }

func (*answer) Header() http.Header { return http.Header{} }
func (*answer) WriteHeader(int)     {}

var errTrial = errors.New("trial")

// trials bounds the trials and approvals that run at once on this server. Each holds a transaction's
// connection while the handler runs.
// shortcut: a handler that still reads through s.pool there takes a second connection; with at most
// two such calls, a pool of at least 4 (pgxpool's smallest default) always has one free, so they
// cannot all wait on each other. Drop it once every critical handler reads through c.db().
var trials = make(chan struct{}, 2)

// trialSlot waits for a place among trials, or for the caller to leave. release may be called more
// than once, so a deferred call also frees the place after a panic.
func trialSlot(ctx context.Context) (release func(), err error) {
	select {
	case trials <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-trials }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// holdChange runs a critical route: the change itself when nobody has to approve it, else it keeps it
// as a request and answers 202. It first tries the change and rolls it back, so a request is refused
// for the same reasons as the change, and says exactly what the change does.
// shortcut: the trial costs as much as the change, and locks the same rows while it runs; count
// instead of deleting once a force delete of a project takes more than a few seconds (TD-302).
func (s *Server) holdChange(c *call) error {
	needed, on, err := store.ApprovalSettings(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	if needed == 0 || !slices.ContainsFunc(c.rt.critical, func(k string) bool { return slices.Contains(on, k) }) {
		return c.rt.h(c)
	}
	others, err := store.OtherRequestApprovers(c.ctx(), s.pool, c.p.User.ID)
	if err != nil {
		return err
	}
	if others == 0 { // nobody else can approve, as on a server with one administrator
		return c.rt.h(c)
	}
	// room for a secure file of maxSecureFile and its multipart framing; the handler checks its own limit again
	body, err := io.ReadAll(http.MaxBytesReader(c.w, c.r.Body, max(maxBody, maxSecureFile)+64<<10))
	if err != nil {
		return badRequest("invalid body: %v", err)
	}
	again := func() *call {
		x := *c
		x.r = c.r.Clone(c.ctx())
		x.r.Body, x.r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		return &x
	}
	d := store.ApprovalRequest{Method: c.r.Method, Path: c.r.URL.RequestURI(), ContentType: c.r.Header.Get("Content-Type"),
		RequesterID: c.p.User.ID, Events: []store.RequestEvent{}}
	release, err := trialSlot(c.ctx())
	if err != nil {
		return err
	}
	defer release()
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		x := again()
		x.w, x.txn, x.trial, x.events = &answer{}, tx, true, &d.Events
		if err := c.rt.h(x); err != nil {
			return err
		}
		if d.Name, err = changedName(c.ctx(), tx, d.Events); err != nil {
			return err
		}
		return errTrial
	})
	release()
	if !errors.Is(err, errTrial) {
		return err
	}
	i := slices.IndexFunc(c.rt.critical, func(k string) bool { return slices.Contains(on, k) && touches(k, d.Events) })
	if i < 0 { // such as a new display name, or a save that changes nothing
		return c.rt.h(again())
	}
	d.Kind = c.rt.critical[i]
	// An object without a project shows none, whatever project its events name.
	if c.rt.Judged != rbac.Global {
		if d.Project = c.r.PathValue("p"); d.Project == "" {
			d.Project, _ = d.Events[0].Data["project"].(string)
		}
	}
	d.MinApprovals, d.Body = min(needed, others), s.opts.Sealer.Seal(requestBodyPurpose, body)
	err = s.tx(c, func(tx pgx.Tx) error {
		id, err := store.CreateApprovalRequest(c.ctx(), tx, d)
		if errors.Is(err, store.ErrConflict) {
			return refused(http.StatusConflict, "already_requested", "a change like this already waits for approval")
		}
		if err != nil {
			return err
		}
		if err := c.audit(tx, "request.create", "approvalrequest", itoa(id), map[string]any{"kind": d.Kind, "name": d.Name,
			"project": d.Project, "approvals": d.MinApprovals}); err != nil {
			return err
		}
		d, err = store.ApprovalRequestByID(c.ctx(), tx, id)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusAccepted, map[string]any{"approvalRequest": toApprovalRequest(c.p, d)})
	return nil
}

// changedName names the object that events changed, as a person would; "" for one without a name.
func changedName(ctx context.Context, tx pgx.Tx, events []store.RequestEvent) (string, error) {
	if len(events) == 0 {
		return "", nil
	}
	e := events[0]
	text := func(k string) string { v, _ := e.Data[k].(string); return v }
	if e.TargetType == "user" {
		if name := text("username"); name != "" {
			return name, nil
		}
		id, err := strconv.ParseInt(e.TargetID, 10, 64)
		if err != nil {
			return "", err
		}
		u, err := store.UserByID(ctx, tx, id)
		return u.Username, err
	}
	if n, ok := e.Data["number"].(float64); ok {
		return text("pipeline") + " #" + strconv.Itoa(int(n)), nil
	}
	if e.TargetType == "agentVersion" {
		return e.TargetID, nil
	}
	for _, k := range []string{"name", "environment", "path", "channel", "pipeline", "project"} {
		if name := text(k); name != "" {
			return name, nil
		}
	}
	return "", nil
}

// requestSecret answers what the approved change answered, such as a new user's one-time password, to
// the person who asked for it, once.
func (s *Server) requestSecret(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("secret")
	}
	var plain []byte
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := c.hold(tx); err != nil {
			return err
		}
		d, err := store.LockApprovalRequest(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		if d.RequesterID != c.p.User.ID {
			return store.ErrNotFound
		}
		sealed, err := store.TakeRequestResult(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		if plain, err = s.opts.Sealer.Open(requestResultPurpose, sealed); err != nil {
			return err
		}
		return c.audit(tx, "request.secret", "approvalrequest", itoa(id), map[string]any{"kind": d.Kind, "name": d.Name})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("secret")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, json.RawMessage(plain))
	return nil
}

type approvalSettingsJSON struct {
	Approvals *int     `json:"approvals"` // 0: off
	Kinds     []string `json:"kinds"`
	// Available and OtherApprovers are read-only: the kinds that can need approval, each with its
	// calls, and how many other people can approve a change for the caller.
	Available      map[string][]string `json:"available"`
	OtherApprovers int                 `json:"otherApprovers"`
}

// criticalKinds maps each kind of the critical routes to its routes, such as "DELETE /api/users/{id}".
func (s *Server) criticalKinds() map[string][]string {
	kinds := map[string][]string{}
	for _, rt := range s.routes {
		for _, k := range rt.critical {
			kinds[k] = append(kinds[k], rt.Method+" "+rt.Pattern)
		}
	}
	return kinds
}

func (s *Server) approvalSettings(c *call) error {
	n, kinds, err := store.ApprovalSettings(c.ctx(), c.db()) // c.db(): the settings save answers with this inside its trial
	if err != nil {
		return err
	}
	others, err := store.OtherRequestApprovers(c.ctx(), c.db(), c.p.User.ID)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, approvalSettingsJSON{Approvals: &n, Kinds: kinds, Available: s.criticalKinds(), OtherApprovers: others})
	return nil
}

func (s *Server) setApprovalSettings(c *call) error {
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
	available := s.criticalKinds()
	for _, k := range in.Kinds {
		if available[k] == nil {
			return badRequest("%q is not a kind of change that can need approval", k)
		}
	}
	slices.Sort(in.Kinds)
	kinds := append([]string{}, slices.Compact(in.Kinds)...)
	err := s.tx(c, func(tx pgx.Tx) error {
		was, wasKinds, err := store.ApprovalSettings(c.ctx(), tx)
		if err != nil {
			return err
		}
		slices.Sort(wasKinds)
		if was == *in.Approvals && slices.Equal(wasKinds, kinds) {
			return nil
		}
		if err := store.SetApprovalSettings(c.ctx(), tx, *in.Approvals, kinds, c.p.User.ID); err != nil {
			return err
		}
		return c.audit(tx, "request.settings_update", "org", "approvals", changed(map[string]any{},
			map[string]any{"approvals": was, "kinds": wasKinds}, map[string]any{"approvals": *in.Approvals, "kinds": kinds}))
	})
	if err != nil {
		return err
	}
	return s.approvalSettings(c)
}
