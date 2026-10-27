// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/batikair/pipelines/internal/server/auditchain"
	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
)

type eventJSON struct {
	ID         int64          `json:"id"`
	At         string         `json:"at"`
	Actor      *string        `json:"actor"`
	Action     string         `json:"action"`
	TargetType string         `json:"targetType"`
	TargetID   string         `json:"targetId"`
	Data       map[string]any `json:"data"`
}

// audit lists audit rows newest first. Filters: actor (username), action, targetType with
// targetId, since (inclusive) and until (exclusive) as RFC 3339 times. At Own scope it lists only
// the caller's own rows (plan R18).
func (s *Server) audit(c *call) error {
	limit, before, err := page(c)
	if err != nil {
		return err
	}
	q := c.r.URL.Query()
	f := store.AuditFilter{Actor: q.Get("actor"), Action: q.Get("action"), TargetType: q.Get("targetType"),
		TargetID: q.Get("targetId"), Before: before, Limit: limit}
	if c.p.Scope(rbac.AuditView, "") == rbac.Own {
		f.Owner = c.p.User.ID
	}
	if f.TargetID != "" && f.TargetType == "" {
		return badRequest("targetId needs targetType")
	}
	for name, dst := range map[string]*time.Time{"since": &f.Since, "until": &f.Until} {
		if v := q.Get(name); v != "" {
			if *dst, err = time.Parse(time.RFC3339, v); err != nil {
				return badRequest("%s must be an RFC 3339 time", name)
			}
		}
	}
	es, err := store.ListAudit(c.ctx(), s.pool, f)
	if err != nil {
		return err
	}
	items := make([]eventJSON, len(es))
	for i, e := range es {
		items[i] = eventJSON{ID: e.ID, At: e.At.UTC().Format(time.RFC3339Nano), Action: e.Action,
			TargetType: e.TargetType, TargetID: e.TargetID, Data: e.Data}
		if e.ActorID != 0 {
			items[i].Actor = &es[i].Actor
		}
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(e eventJSON) int64 { return e.ID }))
	return nil
}

// auditRoutes declares the audit chain routes (plan R45, R48); table appends them (plan KTD3).
func (s *Server) auditRoutes() []route {
	return []route{
		{Route: rbac.Route{Method: "POST", Pattern: "/api/audit/verify", Perm: rbac.AuditVerify}, h: s.verifyAudit},
		{Route: rbac.Route{Method: "GET", Pattern: "/api/audit/chain", Perm: rbac.AuditView}, h: s.auditChain},
	}
}

// chainJSON is the audit chain state for the Audit log header (plan R45, R48). state is verified,
// broken or unchecked (no verify has run yet); unsealed and oldestUnsealedAt describe the rows
// the sealer has not reached.
type chainJSON struct {
	State            string     `json:"state"`
	CheckedAt        *time.Time `json:"checkedAt"`
	Count            int64      `json:"count"`
	Head             *linkJSON  `json:"head"`
	Break            *breakJSON `json:"break"`
	Unsealed         int64      `json:"unsealed"`
	OldestUnsealedAt *time.Time `json:"oldestUnsealedAt"`
}

// linkJSON is a sealed row of the chain; "<seq>:<hash>" is the anchor form verify accepts.
type linkJSON struct {
	Seq  int64     `json:"seq"`
	Hash string    `json:"hash"`
	At   time.Time `json:"at"`
}

// breakJSON is the first break: its kind, and its sequence and row id, null when not known.
type breakJSON struct {
	Kind  string `json:"kind"`
	Seq   *int64 `json:"seq"`
	RowID *int64 `json:"rowId"`
}

func chainOut(r auditchain.Report, checked bool) chainJSON {
	out := chainJSON{State: "unchecked", Unsealed: r.Unsealed, OldestUnsealedAt: r.OldestUnsealed}
	if !checked {
		return out
	}
	out.State, out.CheckedAt, out.Count = "verified", &r.CheckedAt, r.Count
	nonZero := func(v int64) *int64 {
		if v == 0 {
			return nil
		}
		return &v
	}
	switch {
	case !r.OK():
		out.State, out.Break = "broken", &breakJSON{Kind: r.BreakKind, Seq: nonZero(r.BreakSeq), RowID: nonZero(r.BreakRowID)}
	case r.Head.Seq != 0:
		out.Head = &linkJSON{Seq: r.Head.Seq, Hash: hex.EncodeToString(r.Head.Hash), At: r.Head.At}
	}
	return out
}

// verifying keeps verify to one at a time in this process: a full walk is long (TD-93).
var verifying sync.Mutex

// verifyAudit walks the whole chain, against the anchor when the body names one, and returns the
// result, which it stores only without an anchor (plan R45, R46). The body is optional.
func (s *Server) verifyAudit(c *call) error {
	var in struct {
		Anchor string `json:"anchor"`
	}
	if c.r.ContentLength != 0 {
		if err := decode(c, &in); err != nil {
			return err
		}
	}
	var anchor *auditchain.Anchor
	if in.Anchor != "" {
		a, err := auditchain.ParseAnchor(in.Anchor)
		if err != nil {
			return badRequest("%v", err)
		}
		anchor = &a
	}
	if !verifying.TryLock() {
		return refusal(http.StatusConflict, "busy", "a verify is already running")
	}
	defer verifying.Unlock()
	r, err := auditchain.Verify(c.ctx(), s.pool, anchor)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, chainOut(r, true))
	return nil
}

// auditChain returns the result of the last verify and the unsealed rows now.
func (s *Server) auditChain(c *call) error {
	st, err := store.LoadChainState(c.ctx(), s.pool)
	checked := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	r := auditchain.Report{ChainState: st}
	if r.Unsealed, r.OldestUnsealed, err = store.UnsealedAuditStats(c.ctx(), s.pool); err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, chainOut(r, checked))
	return nil
}
