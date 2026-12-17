// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"minzo.dev/minzo/internal/server/auditchain"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

type eventJSON struct {
	ID         int64          `json:"id"`
	At         string         `json:"at"`
	Actor      *string        `json:"actor"`
	ActorName  string         `json:"actorName"` // the display name now; "" when not set
	Action     string         `json:"action"`
	TargetType string         `json:"targetType"`
	TargetID   string         `json:"targetId"`
	Failed     bool           `json:"failed"` // it did not work or was refused
	Data       map[string]any `json:"data"`
}

// auditPage is the numbered-page body the Audit log uses: a page of items, the total matching rows
// within the anchor (capped, see store.AuditCountCap), how many of them failed or were refused (capped
// too), how many newer rows arrived above the anchor
// since paging began, and which page this is. The CSV export uses the cursor body (paged) instead.
type auditPage struct {
	Items    []eventJSON `json:"items"`
	Total    int64       `json:"total"`
	Capped   bool        `json:"capped"`
	Failed   int64       `json:"failed"`
	Newer    int64       `json:"newer"`
	Anchor   int64       `json:"anchor"`
	Page     int         `json:"page"`
	PageSize int         `json:"pageSize"`
}

// audit lists audit rows newest first. Filters: actor (username or display name), action, targetType
// with targetId, address, only (changes or failed), q (free-text search over those columns and the
// address), since (inclusive) and until (exclusive) as RFC 3339 times. At Own scope it lists only the caller's own rows (plan R18). With ?page (numbered pages) or
// ?row (open at a row) it returns auditPage, stabilised by ?anchor (the newest id when paging began);
// otherwise it returns a cursor page for the CSV export.
func (s *Server) audit(c *call) error {
	limit, before, err := page(c)
	if err != nil {
		return err
	}
	q := c.r.URL.Query()
	f := store.AuditFilter{Actor: q.Get("actor"), Action: q.Get("action"), TargetType: q.Get("targetType"),
		TargetID: q.Get("targetId"), Address: q.Get("address"), Only: q.Get("only"), Query: q.Get("q"), Before: before, Limit: limit}
	if !slices.Contains([]string{"", "changes", "failed"}, f.Only) {
		return badRequest("only must be changes or failed")
	}
	if c.p.Scope(rbac.AuditView, "") == rbac.Own {
		f.Owner = c.p.User.ID
	}
	for name, dst := range map[string]*time.Time{"since": &f.Since, "until": &f.Until} {
		if v := q.Get(name); v != "" {
			if *dst, err = time.Parse(time.RFC3339, v); err != nil {
				return badRequest("%s must be an RFC 3339 time", name)
			}
		}
	}
	paging := q.Get("page") != "" || q.Get("row") != ""
	if paging {
		return s.auditPaged(c, f, q)
	}
	es, err := store.ListAudit(c.ctx(), s.pool, f)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, paged(auditItems(es), limit, func(e eventJSON) int64 { return e.ID }))
	return nil
}

// auditPaged serves the numbered-page body. The anchor fixes the top of the set (id <= anchor) so
// new events do not shift rows between pages; when the caller sends none, the server pins the current
// head and returns it. ?row lands on the page that holds that row. base keeps the filters without any
// paging, so the anchor, newer and row-offset counts all read the same filtered set.
func (s *Server) auditPaged(c *call, f store.AuditFilter, q url.Values) error {
	base := f // filters only, no Before/After/Offset
	anchor, err := intParam(q.Get("anchor"))
	if err != nil {
		return badRequest("anchor must be a whole number")
	}
	if anchor == 0 {
		if anchor, err = store.AuditMaxID(c.ctx(), s.pool, base); err != nil {
			return err
		}
	}
	if anchor > 0 {
		f.Before = anchor + 1 // id < anchor+1 keeps the anchor row itself
	}
	page64, err := intParam(q.Get("page"))
	if err != nil || page64 < 0 {
		return badRequest("page must be a whole number from 1")
	}
	pageNum := int(page64)
	if pageNum == 0 {
		pageNum = 1
	}
	if row, err := intParam(q.Get("row")); err != nil {
		return badRequest("row must be a whole number")
	} else if row > 0 {
		above := base
		above.Before, above.After = f.Before, row // rows between the anchor and the one asked for
		n, _, err := store.CountAudit(c.ctx(), s.pool, above)
		if err != nil {
			return err
		}
		pageNum = int(n)/f.Limit + 1
	}
	f.Offset = (pageNum - 1) * f.Limit
	total, capped, err := store.CountAudit(c.ctx(), s.pool, f)
	if err != nil {
		return err
	}
	var failed int64
	if f.Only != "changes" { // a change is never one
		bad := f
		bad.Only = "failed"
		if failed, _, err = store.CountAudit(c.ctx(), s.pool, bad); err != nil {
			return err
		}
	}
	var newer int64
	if anchor > 0 {
		above := base
		above.After = anchor
		if newer, _, err = store.CountAudit(c.ctx(), s.pool, above); err != nil {
			return err
		}
	}
	es, err := store.ListAudit(c.ctx(), s.pool, f)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, auditPage{Items: auditItems(es), Total: total, Capped: capped, Failed: failed,
		Newer: newer, Anchor: anchor, Page: pageNum, PageSize: f.Limit})
	return nil
}

// auditItems maps store rows to the JSON shape, the actor pointer nil for a system action.
func auditItems(es []store.Event) []eventJSON {
	items := make([]eventJSON, len(es))
	for i, e := range es {
		items[i] = eventJSON{ID: e.ID, At: e.At.UTC().Format(time.RFC3339Nano), ActorName: e.ActorName, Action: e.Action,
			TargetType: e.TargetType, TargetID: e.TargetID, Failed: slices.Contains(store.FailedActions, e.Action), Data: e.Data}
		if e.ActorID != 0 {
			items[i].Actor = &es[i].Actor
		}
	}
	return items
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
		return refused(http.StatusConflict, "busy", "a verify is already running")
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
