// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// leaseRoutes declares the retention lease routes (ADR 0026); table appends them.
func (s *Server) leaseRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: rbac.Project}, h: h}
	}
	return []route{
		r("GET", "/api/runs/{id}/leases", rbac.RunsView, s.leases),
		r("POST", "/api/runs/{id}/leases", rbac.RunsRetain, s.retainRun),
		r("DELETE", "/api/runs/{id}/leases/{leaseId}", rbac.RunsRetain, s.releaseLease),
	}
}

// maxPinNote is the longest note of a pin, in characters.
const maxPinNote = 200

// leaseJSON is one reason a run keeps its artifacts and logs. ID is null for a derived lease.
type leaseJSON struct {
	ID          *int64  `json:"id"`
	Kind        string  `json:"kind"` // pin, recent, environment, environment_keep, redeploy_source or pinned_resource
	Holder      string  `json:"holder"`
	HolderRunID *int64  `json:"holderRunId"` // the run that holds a redeploy_source or pinned_resource lease
	Label       string  `json:"label"`
	Note        string  `json:"note,omitempty"`
	CreatedAt   *string `json:"createdAt"`
	CreatedBy   *string `json:"createdBy"`
	// CreatedByUserID is a pin's creator, so the SPA finds the caller's own pin by id, not by name.
	CreatedByUserID *int64 `json:"createdByUserId"`
	Releasable      bool   `json:"releasable"` // the caller may release it
}

// leaseLabel words lease l of run r, which keep newest runs of the pipeline hold. A redeploy_source
// or pinned_resource lease names the holding run only when seen is true: the caller may view it.
func leaseLabel(l store.Lease, r store.Run, keep int, seen bool) (holder, label string) {
	switch l.Kind {
	case store.LeasePin:
		return l.User, "Retained by " + l.User
	case store.LeaseRecent:
		if keep == 1 {
			return r.Pipeline, "The newest successful run of " + r.Pipeline
		}
		return r.Pipeline, fmt.Sprintf("One of the %d newest successful runs of %s", keep, r.Pipeline)
	case store.LeaseEnvironment:
		return l.Ref, "Deployed to " + l.Ref
	case store.LeaseEnvironmentKeep:
		return l.Ref, fmt.Sprintf("One of the %d newest releases to %s", l.Keep, l.Ref)
	case store.LeaseRedeploySource:
		if !seen {
			return "", "Source of a redeploy"
		}
		return fmt.Sprintf("#%d", l.ByNumber), fmt.Sprintf("Source of redeploy #%d", l.ByNumber)
	}
	if !seen {
		return "", "Pinned as a resource by another run"
	}
	return fmt.Sprintf("#%d", l.ByNumber), fmt.Sprintf("Pinned as a resource by run #%d", l.ByNumber)
}

// canSeeRun reports whether the caller may view run id, which a lease names as its holder: a run in
// a project the caller cannot read, or at Own scope one that is not theirs, is not named.
func (s *Server) canSeeRun(c *call, id int64) bool {
	h, err := store.RunByID(c.ctx(), s.pool, id)
	return err == nil && access(c, rbac.RunsView, h.Project, c.ownsRun(h), "run") == nil
}

// canRelease reports whether the caller may release pin l of r: a holder of runs.retain at All may
// release any pin, one at Own only their own pin on a run they own.
func (c *call) canRelease(l store.Lease, r store.Run) bool {
	switch c.p.Scope(rbac.RunsRetain, r.Project) {
	case rbac.All:
		return true
	case rbac.Own:
		return c.ownsRun(r) && l.UserID == c.p.User.ID
	}
	return false
}

// leases lists why run {id} keeps its artifacts and logs: its pins, then the derived leases the
// pruner honours too (store.RunLeases), with the retention settings.
func (s *Server) leases(c *call) error {
	r, err := s.pathRun(c, rbac.RunsView)
	if err != nil {
		return err
	}
	artDays, keep, err := store.ArtifactRetention(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	ls, err := store.RunLeases(c.ctx(), s.pool, r.ID, keep)
	if err != nil {
		return err
	}
	items := make([]leaseJSON, len(ls))
	for i, l := range ls {
		seen := l.ByRunID != 0 && s.canSeeRun(c, l.ByRunID)
		holder, label := leaseLabel(l, r, keep, seen)
		items[i] = leaseJSON{ID: l.ID, Kind: l.Kind, Holder: holder, Label: label, Note: l.Note, CreatedAt: optTS(l.CreatedAt)}
		if seen {
			items[i].HolderRunID = &l.ByRunID
		}
		if l.Kind == store.LeasePin {
			items[i].CreatedBy, items[i].CreatedByUserID, items[i].Releasable = &l.User, &l.UserID, c.canRelease(l, r)
		}
	}
	writeJSON(c.w, http.StatusOK, struct {
		Items         []leaseJSON `json:"items"`
		Retained      bool        `json:"retained"`
		Keep          int         `json:"keep"`
		RetentionDays int         `json:"retentionDays"`
	}{items, len(items) > 0, keep, artDays})
	return nil
}

// retainRun pins a completed run for the caller, once: a repeat answers 200 with the pin they
// have (ADR 0026). At most store.MaxPinsPerPipeline pins per pipeline.
func (s *Server) retainRun(c *call) error {
	var b struct{ Note string }
	if c.r.ContentLength != 0 {
		if err := decode(c, &b); err != nil {
			return err
		}
	}
	if utf8.RuneCountInString(b.Note) > maxPinNote {
		return badRequest("note must be at most %d characters", maxPinNote)
	}
	var pin store.Lease
	var created bool
	r, err := s.changeRun(c, rbac.RunsRetain, func(tx pgx.Tx, r store.Run) (err error) {
		pin, created, err = store.PinRun(c.ctx(), tx, r.ID, c.p.User.ID, b.Note)
		switch {
		case errors.Is(err, store.ErrConflict):
			return conflictErr("run %d is not completed; only a finished run can be retained", r.ID)
		case errors.Is(err, store.ErrTooMany):
			return &apiError{status: http.StatusConflict, code: "too_many_pins",
				msg: fmt.Sprintf("pipeline %s holds %d retained runs already; release one first", r.Pipeline, store.MaxPinsPerPipeline)}
		case err != nil || !created:
			return err
		}
		data := runAudit(r)
		data["leaseId"], data["note"] = *pin.ID, b.Note
		return c.audit(tx, "run.retain", "run", itoa(r.ID), data)
	})
	if err != nil {
		return err
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	_, keep, err := store.ArtifactRetention(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	holder, label := leaseLabel(pin, r, keep, false)
	writeJSON(c.w, status, leaseJSON{ID: pin.ID, Kind: pin.Kind, Holder: holder, Label: label, Note: pin.Note,
		CreatedAt: optTS(pin.CreatedAt), CreatedBy: &pin.User, CreatedByUserID: &pin.UserID, Releasable: true})
	return nil
}

// releaseLease deletes a pin: its creator may, and so may a holder of runs.retain at All.
func (s *Server) releaseLease(c *call) error {
	leaseID, err := pathID(c, "leaseId")
	if err != nil {
		return notFound("lease")
	}
	_, err = s.changeRun(c, rbac.RunsRetain, func(tx pgx.Tx, r store.Run) error {
		pin, err := store.PinByID(c.ctx(), tx, r.ID, leaseID)
		if errors.Is(err, store.ErrNotFound) {
			return notFound("lease")
		}
		if err != nil {
			return err
		}
		if !c.canRelease(pin, r) {
			return &apiError{status: http.StatusForbidden, code: "own_scope", msg: "only the creator of a pin, or a holder of runs.retain for all runs, releases it",
				reason: "own_scope", perm: string(rbac.RunsRetain)}
		}
		if err := store.ReleasePin(c.ctx(), tx, r.ID, leaseID); err != nil {
			return err
		}
		data := runAudit(r)
		data["leaseId"], data["kind"] = leaseID, pin.Kind
		return c.audit(tx, "run.release", "run", itoa(r.ID), data)
	})
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
